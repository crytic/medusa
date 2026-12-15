package fuzzing

import (
	"errors"
	"math"
	"math/big"
	"sync"
	"testing"

	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa/chain"
	"github.com/crytic/medusa/fuzzing/config"
	"github.com/crytic/medusa/fuzzing/coverage"
	"github.com/crytic/medusa/fuzzing/executiontracer"
)

// TestFuzzerMetricsZero checks that an uninitialized fuzzer and a zero-value
// snapshot report zero counters and unavailable coverage.
func TestFuzzerMetricsZero(t *testing.T) {
	assertZeroFuzzerMetrics(t, new(Fuzzer).Metrics())
	assertZeroFuzzerMetrics(t, FuzzerMetricsSnapshot{})
}

// assertZeroFuzzerMetrics checks the counters and coverage of an uninitialized sample.
func assertZeroFuzzerMetrics(t *testing.T, snapshot FuzzerMetricsSnapshot) {
	t.Helper()
	if snapshot.CallsTested().Sign() != 0 || snapshot.SequencesTested().Sign() != 0 ||
		snapshot.GasUsed().Sign() != 0 || snapshot.WorkerStartupCount().Sign() != 0 {
		t.Fatal("expected zero counters")
	}
	assertCoverageMarkers(t, snapshot, 0, false)
}

// assertCoverageMarkers checks the marker count and its separate availability flag.
func assertCoverageMarkers(t *testing.T, snapshot FuzzerMetricsSnapshot, want uint64, available bool) {
	t.Helper()
	if got, ok := snapshot.CoverageMarkersHit(); got != want || ok != available {
		t.Fatalf("coverage = (%d, %t), want (%d, %t)", got, ok, want, available)
	}
}

// TestFuzzerMetricsSnapshotDetached verifies that a saved snapshot retains large
// counter values as the worker advances and the caller modifies returned values.
func TestFuzzerMetricsSnapshotDetached(t *testing.T) {
	f := &Fuzzer{metrics: newFuzzerMetrics(1, nil)}
	worker := &f.metrics.workerMetrics[0]
	worker.callsTested.SetUint64(math.MaxUint64)
	worker.sequencesTested.SetUint64(math.MaxUint64)
	worker.workerStartupCount.SetUint64(math.MaxUint64)
	worker.recordCall(math.MaxUint64)
	worker.recordCall(math.MaxUint64)
	worker.recordSequence()
	worker.recordStartup()

	snapshot := f.Metrics()
	worker.recordCall(1)
	worker.recordSequence()
	worker.recordStartup()
	for _, metric := range []struct {
		name string
		get  func() *big.Int
		want string
	}{
		{"calls", snapshot.CallsTested, "18446744073709551617"},
		{"sequences", snapshot.SequencesTested, "18446744073709551616"},
		{"gas", snapshot.GasUsed, "36893488147419103230"},
		{"startups", snapshot.WorkerStartupCount, "18446744073709551616"},
	} {
		metric.get().SetInt64(0)
		if got := metric.get().String(); got != metric.want {
			t.Errorf("%s = %s, want %s", metric.name, got, metric.want)
		}
	}
}

// TestFuzzerMetricsCoverageLifecycle checks coverage availability and retention
// across campaign starts, including setup failure and disabled coverage.
func TestFuzzerMetricsCoverageLifecycle(t *testing.T) {
	cfg, err := config.GetDefaultProjectConfig("")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Fuzzing.CoverageFormats = nil
	cfg.Fuzzing.PruneFrequency = 0
	f, err := NewFuzzer(*cfg)
	if err != nil {
		t.Fatal(err)
	}
	assertZeroFuzzerMetrics(t, f.Metrics())

	startingError := errors.New("stop at fuzzer starting event")
	setupError := errors.New("base chain setup failed")
	var failSetup bool
	f.Hooks.ChainSetupFunc = func(f *Fuzzer, c *chain.TestChain) (*executiontracer.ExecutionTrace, error) {
		t.Cleanup(c.Close)
		assertZeroFuzzerMetrics(t, f.Metrics())
		if failSetup {
			return nil, setupError
		}
		return nil, nil
	}
	f.Events.FuzzerStarting.Subscribe(func(event FuzzerStartingEvent) error {
		empty := event.Fuzzer.Metrics()
		assertCoverageMarkers(t, empty, 0, cfg.Fuzzing.CoverageEnabled)

		// Merge one marker through the same map used by corpus coverage.
		markers := coverage.NewCoverageMaps()
		if _, err := markers.UpdateAt(common.Address{1}, common.Hash{1}, 7); err != nil {
			t.Fatal(err)
		}
		if _, err := event.Fuzzer.corpus.CoverageMaps().Update(markers); err != nil {
			t.Fatal(err)
		}
		assertCoverageMarkers(t, empty, 0, cfg.Fuzzing.CoverageEnabled)
		return startingError
	})
	if err := f.Start(); !errors.Is(err, startingError) {
		t.Fatalf("first start returned %v, want %v", err, startingError)
	}
	first := f.Metrics()
	assertCoverageMarkers(t, first, 1, true)

	failSetup = true
	if err := f.Start(); !errors.Is(err, setupError) {
		t.Fatalf("second start returned %v, want %v", err, setupError)
	}
	assertZeroFuzzerMetrics(t, f.Metrics())
	assertCoverageMarkers(t, first, 1, true)

	cfg.Fuzzing.CoverageEnabled = false
	cfg.Fuzzing.Testing.StopOnNoTests = false
	f, err = NewFuzzer(*cfg)
	if err != nil {
		t.Fatal(err)
	}
	f.Hooks.ChainSetupFunc = func(_ *Fuzzer, c *chain.TestChain) (*executiontracer.ExecutionTrace, error) {
		t.Cleanup(c.Close)
		return nil, nil
	}
	f.Events.FuzzerStarting.Subscribe(func(event FuzzerStartingEvent) error {
		assertZeroFuzzerMetrics(t, event.Fuzzer.Metrics())
		event.Fuzzer.Stop()
		return nil
	})
	if err := f.Start(); err != nil {
		t.Fatal(err)
	}
	assertZeroFuzzerMetrics(t, f.Metrics())
}

// TestFuzzerMetricsConcurrentSampling checks that call and gas totals agree
// during concurrent updates and that final totals include every worker.
func TestFuzzerMetricsConcurrentSampling(t *testing.T) {
	const workers, updates, gasPerCall = 3, 500, 101
	f := &Fuzzer{metrics: newFuzzerMetrics(workers, nil)}
	ready := make(chan struct{}, workers)
	resume := make(chan struct{})
	var writers sync.WaitGroup
	for i := range f.metrics.workerMetrics {
		worker := &f.metrics.workerMetrics[i]
		writers.Go(func() {
			worker.recordStartup()
			worker.recordCall(gasPerCall)
			ready <- struct{}{}
			<-resume
			for i := 1; i < updates; i++ {
				worker.recordCall(gasPerCall)
				worker.recordSequence()
				worker.recordFailure()
				worker.setShrinking(true)
				worker.setShrinking(false)
			}
		})
	}
	for range workers {
		<-ready
	}
	during := f.Metrics()
	close(resume)
	done := make(chan struct{})
	go func() {
		writers.Wait()
		close(done)
	}()
	defer func() { <-done }()
	if got := during.CallsTested().Int64(); got != workers {
		t.Fatalf("calls during updates = %d, want %d", got, workers)
	}
	for {
		sample := f.Metrics()
		if calls, gas := sample.CallsTested().Int64(), sample.GasUsed().Int64(); gas != gasPerCall*calls {
			t.Fatalf("sampled %d calls and %d gas, want %d gas per call", calls, gas, gasPerCall)
		}
		_ = f.metrics.FailedSequences()
		_ = f.metrics.WorkersShrinkingCount()
		select {
		case <-done:
			final := f.Metrics()
			if got := final.CallsTested().Int64(); got != workers*updates {
				t.Errorf("calls = %d, want %d", got, workers*updates)
			}
			if got := final.SequencesTested().Int64(); got != workers*(updates-1) {
				t.Errorf("sequences = %d, want %d", got, workers*(updates-1))
			}
			if got := final.GasUsed().Int64(); got != gasPerCall*workers*updates {
				t.Errorf("gas = %d, want %d", got, gasPerCall*workers*updates)
			}
			if got := final.WorkerStartupCount().Int64(); got != workers {
				t.Errorf("startups = %d, want %d", got, workers)
			}
			return
		default:
		}
	}
}
