package fuzzing

import (
	"context"
	"errors"
	"math/rand"
	"os"
	"sync/atomic"
	"testing"

	"github.com/crytic/medusa/chain"
	"github.com/crytic/medusa/fuzzing/config"
	"github.com/crytic/medusa/fuzzing/executiontracer"
	"github.com/stretchr/testify/require"
)

// newTestFuzzerForSpawnLoop creates a minimal multi-worker Fuzzer without Solidity compilation.
func newTestFuzzerForSpawnLoop(t *testing.T) (*Fuzzer, *config.ProjectConfig) {
	t.Helper()

	projectConfig, err := config.GetDefaultProjectConfig("solc")
	require.NoError(t, err)
	projectConfig.Compilation = nil
	projectConfig.Fuzzing.Workers = 4
	projectConfig.Fuzzing.CorpusDirectory = ""
	projectConfig.Fuzzing.CoverageEnabled = false
	projectConfig.Fuzzing.RevertReporterEnabled = false
	projectConfig.Fuzzing.Testing.StopOnNoTests = false
	projectConfig.Fuzzing.Testing.PropertyTesting.Enabled = false
	projectConfig.Fuzzing.Testing.AssertionTesting.Enabled = false
	projectConfig.Fuzzing.Testing.OptimizationTesting.Enabled = false
	projectConfig.Fuzzing.TargetContracts = []string{"Dummy"}

	t.Cleanup(func() {
		_ = os.RemoveAll("crytic-export")
	})

	fuzzer, err := NewFuzzer(*projectConfig)
	require.NoError(t, err)

	// Skip contract deployment so the test exercises spawnWorkersLoop directly.
	fuzzer.Hooks.ChainSetupFunc = func(_ *Fuzzer, _ *chain.TestChain) (*executiontracer.ExecutionTrace, error) {
		return nil, nil
	}
	return fuzzer, projectConfig
}

// TestSpawnWorkersLoopCancellation verifies that concurrent workers in spawnWorkersLoop
// stop cleanly without data races when the fuzzer context is cancelled.
func TestSpawnWorkersLoopCancellation(t *testing.T) {
	fuzzer, projectConfig := newTestFuzzerForSpawnLoop(t)

	// Stop the fuzzer once all workers have started.
	var createdCount atomic.Int32
	fuzzer.Events.WorkerCreated.Subscribe(func(_ FuzzerWorkerCreatedEvent) error {
		if createdCount.Add(1) >= int32(projectConfig.Fuzzing.Workers) {
			fuzzer.Stop()
		}
		return nil
	})

	err := fuzzer.Start()
	require.NoError(t, err)
}

// TestSpawnWorkersLoopWorkerError verifies that concurrent worker errors in spawnWorkersLoop
// are safely recorded and returned without data races.
func TestSpawnWorkersLoopWorkerError(t *testing.T) {
	fuzzer, projectConfig := newTestFuzzerForSpawnLoop(t)

	// Initialize the runtime fields normally set up by Start before invoking spawnWorkersLoop.
	fuzzer.randomProvider = rand.New(rand.NewSource(1))
	fuzzer.ctx, fuzzer.ctxCancelFunc = context.WithCancel(context.Background())
	fuzzer.emergencyCtx, fuzzer.emergencyCtxCancelFunc = context.WithCancel(context.Background())
	fuzzer.metrics = newFuzzerMetrics(projectConfig.Fuzzing.Workers, fuzzer.revertReporter.RevertMetricsCh)

	baseTestChain, err := fuzzer.createTestChain()
	require.NoError(t, err)

	// Trigger concurrent errors from multiple worker goroutines.
	expectedErr := errors.New("worker creation failed")
	fuzzer.Events.WorkerCreated.Subscribe(func(_ FuzzerWorkerCreatedEvent) error {
		return expectedErr
	})

	err = fuzzer.spawnWorkersLoop(baseTestChain)
	require.ErrorIs(t, err, expectedErr)
}
