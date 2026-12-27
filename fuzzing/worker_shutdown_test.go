package fuzzing

import (
	"context"
	"errors"
	"math/rand"
	"sync/atomic"
	"testing"

	"github.com/crytic/medusa/fuzzing/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestConcurrentWorkerShutdown releases several failing callbacks at once.
// The original failure must survive cleanup, and every callback must finish.
func TestConcurrentWorkerShutdown(t *testing.T) {
	const workers = 4
	cfg, err := config.GetDefaultProjectConfig("")
	require.NoError(t, err)
	cfg.Fuzzing.Workers = workers
	cfg.Fuzzing.Testing.PropertyTesting.Enabled = false
	cfg.Fuzzing.Testing.OptimizationTesting.Enabled = false
	f, err := NewFuzzer(*cfg)
	require.NoError(t, err)
	f.ctx, f.ctxCancelFunc = context.WithCancel(t.Context())
	f.emergencyCtx, f.emergencyCtxCancelFunc = context.WithCancel(t.Context())
	defer f.Terminate()
	f.randomProvider = rand.New(rand.NewSource(7))
	var created, destroyed atomic.Int32
	ready := make(chan struct{})
	failure := errors.New("creation rejected")
	f.Events.WorkerCreated.Subscribe(func(FuzzerWorkerCreatedEvent) error {
		if created.Add(1) == workers {
			close(ready)
		}
		<-ready
		return failure
	})
	f.Events.WorkerDestroyed.Subscribe(func(FuzzerWorkerDestroyedEvent) error {
		destroyed.Add(1)
		return errors.New("cleanup failure")
	})
	require.ErrorIs(t, f.spawnWorkersLoop(nil), failure)
	require.EqualValues(t, workers, created.Load())
	require.EqualValues(t, workers, destroyed.Load())
	require.ErrorIs(t, f.emergencyCtx.Err(), context.Canceled)
}

// TestWorkerShutdownAtReset covers a graceful stop at the last sequence of a worker's lifetime.
func TestWorkerShutdownAtReset(t *testing.T) {
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/optimizations/optimize.sol",
		configUpdates: func(cfg *config.ProjectConfig) {
			cfg.Fuzzing.Workers = 1
			cfg.Fuzzing.WorkerResetLimit = 1
			cfg.Fuzzing.CallSequenceLength = 1
			cfg.Fuzzing.TargetContracts = []string{"TestContract"}
			cfg.Fuzzing.Testing.PropertyTesting.Enabled = false
			cfg.Fuzzing.Testing.OptimizationTesting.Enabled = false
			cfg.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			var tested, completed atomic.Int32
			f.fuzzer.Events.WorkerCreated.Subscribe(func(e FuzzerWorkerCreatedEvent) error {
				e.Worker.Events.CallSequenceTested.Subscribe(func(FuzzerWorkerCallSequenceTestedEvent) error {
					if tested.Add(1) == 2 {
						f.fuzzer.Stop()
					}
					return nil
				})
				e.Worker.Events.TestingComplete.Subscribe(func(FuzzerWorkerTestingCompleteEvent) error {
					completed.Add(1)
					return nil
				})
				return nil
			})
			assert.NoError(f.t, f.fuzzer.Start())
			assert.EqualValues(f.t, 2, tested.Load())
			assert.EqualValues(f.t, 1, completed.Load())
		},
	})
}
