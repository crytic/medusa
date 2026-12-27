package fuzzing

import (
	"context"
	"errors"
	"math/rand"
	"sync/atomic"
	"testing"

	"github.com/crytic/medusa/fuzzing/calls"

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
	for _, stopFromShrink := range []bool{false, true} {
		name := "after test"
		if stopFromShrink {
			name = "after shrink"
		}
		t.Run(name, func(t *testing.T) {
			runFuzzerTest(t, &fuzzerSolcFileTest{
				filePath: "testdata/contracts/optimizations/optimize.sol",
				configUpdates: func(cfg *config.ProjectConfig) {
					cfg.Fuzzing.Workers = 1
					cfg.Fuzzing.WorkerResetLimit = 1
					cfg.Fuzzing.ShrinkLimit = 1
					cfg.Fuzzing.Timeout = 30
					cfg.Fuzzing.CallSequenceLength = 1
					cfg.Fuzzing.TargetContracts = []string{"TestContract"}
					cfg.Fuzzing.Testing.PropertyTesting.Enabled = false
					cfg.Fuzzing.Testing.OptimizationTesting.Enabled = false
					cfg.Slither.UseSlither = false
				},
				method: func(f *fuzzerTestContext) {
					var tested, completed, shrunk atomic.Int32
					if stopFromShrink {
						f.fuzzer.Hooks.CallSequenceTestFuncs = append(f.fuzzer.Hooks.CallSequenceTestFuncs, func(_ *FuzzerWorker, seq calls.CallSequence) ([]ShrinkCallSequenceRequest, error) {
							if tested.Load() != 1 {
								return nil, nil
							}
							return []ShrinkCallSequenceRequest{{
								TestName:             "stop on shrink",
								CallSequenceToShrink: seq,
								VerifierFunction:     func(*FuzzerWorker, calls.CallSequence) (bool, error) { return false, nil },
								FinishedCallback: func(*FuzzerWorker, calls.CallSequence, config.VerbosityLevel) error {
									shrunk.Add(1)
									f.fuzzer.Stop()
									return nil
								},
							}}, nil
						})
					}
					f.fuzzer.Events.WorkerCreated.Subscribe(func(e FuzzerWorkerCreatedEvent) error {
						e.Worker.Events.CallSequenceTested.Subscribe(func(FuzzerWorkerCallSequenceTestedEvent) error {
							if tested.Add(1) == 2 && !stopFromShrink {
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
					if stopFromShrink {
						assert.EqualValues(f.t, 1, shrunk.Load())
					}
				},
			})
		})
	}
}
