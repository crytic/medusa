package fuzzing

import (
	"context"
	"errors"
	"math/big"
	"math/rand"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/crytic/medusa-geth/common"
	coreTypes "github.com/crytic/medusa-geth/core/types"
	"github.com/crytic/medusa/chain"
	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/fuzzing/config"
	"github.com/crytic/medusa/fuzzing/corpus"
	"github.com/stretchr/testify/require"
)

func TestFailureClaim(t *testing.T) {
	state := &testCaseState{status: TestCaseStatusRunning}
	var claims atomic.Int32
	var workers sync.WaitGroup
	for range 64 {
		workers.Go(func() {
			if state.claimFailure() {
				claims.Add(1)
			}
		})
	}
	workers.Wait()
	require.EqualValues(t, 1, claims.Load())
	require.True(t, state.failureFound())
	require.Equal(t, TestCaseStatusRunning, state.Status())
	require.Nil(t, state.CallSequence())
	state.setFailed(calls.CallSequence{}, nil)
	require.Equal(t, TestCaseStatusFailed, state.Status())
	require.False(t, state.claimFailure())

	alreadyFailed := &testCaseState{status: TestCaseStatusFailed}
	require.False(t, alreadyFailed.claimFailure())
}

func newFailureClaimReplayWorker(t *testing.T) *FuzzerWorker {
	t.Helper()
	seq := calls.CallSequence{{Call: calls.NewCallMessage(common.Address{1}, nil, 0, new(big.Int), 100000, big.NewInt(1), new(big.Int), new(big.Int), []byte{0})}}

	cfg, err := config.GetDefaultProjectConfig("")
	require.NoError(t, err)
	f, err := NewFuzzer(*cfg)
	require.NoError(t, err)
	f.ctx, f.ctxCancelFunc = context.WithCancel(t.Context())
	f.emergencyCtx, f.emergencyCtxCancelFunc = context.WithCancel(t.Context())
	t.Cleanup(f.Terminate)
	f.metrics = newFuzzerMetrics(1, nil)
	f.config.Fuzzing.CallSequenceLength = 0
	f.Hooks.CallSequenceTestFuncs = nil
	f.corpus, err = corpus.NewCorpus("")
	require.NoError(t, err)
	require.NoError(t, f.corpus.AddTestResultCallSequence(seq, nil, false))
	base, err := chain.NewTestChain(f.ctx, coreTypes.GenesisAlloc{}, nil)
	require.NoError(t, err)
	t.Cleanup(base.Close)
	require.NoError(t, f.corpus.Initialize(base, nil))
	worker, err := newFuzzerWorker(f, 0, rand.New(rand.NewSource(1)))
	require.NoError(t, err)
	worker.chain = base
	worker.testingBaseBlockIndex = uint64(len(base.CommittedBlocks()))
	return worker
}

func TestFailureClaimDuringStop(t *testing.T) {
	worker := newFailureClaimReplayWorker(t)
	f := worker.Fuzzer()
	state := &testCaseState{status: TestCaseStatusRunning}
	f.Hooks.CallSequenceTestFuncs = []CallSequenceTestFunc{func(*FuzzerWorker, calls.CallSequence) ([]ShrinkCallSequenceRequest, error) {
		require.True(t, state.claimFailure())
		f.Stop()
		return []ShrinkCallSequenceRequest{{TestName: "pending failure"}}, nil
	}}
	requests, err := worker.testNextCallSequence()
	require.NoError(t, err)
	require.Len(t, requests, 1)
	require.Equal(t, "pending failure", requests[0].TestName)
}

func TestFailureClaimReplayHookError(t *testing.T) {
	worker := newFailureClaimReplayWorker(t)
	state := &testCaseState{status: TestCaseStatusRunning}
	want := errors.New("test hook failed after another provider claimed the failure")
	worker.Fuzzer().Hooks.CallSequenceTestFuncs = []CallSequenceTestFunc{
		func(*FuzzerWorker, calls.CallSequence) ([]ShrinkCallSequenceRequest, error) {
			require.True(t, state.claimFailure())
			return []ShrinkCallSequenceRequest{{TestName: "pending failure"}}, nil
		},
		func(*FuzzerWorker, calls.CallSequence) ([]ShrinkCallSequenceRequest, error) {
			return nil, want
		},
	}
	requests, err := worker.testNextCallSequence()
	require.ErrorIs(t, err, want)
	require.Empty(t, requests)
	require.True(t, state.failureFound())
}

func TestFailureClaimInterrupted(t *testing.T) {
	// A genesis-mapped contract can fail before the provider sees a deployment.
	state := &testCaseState{status: TestCaseStatusNotStarted}
	require.True(t, state.claimFailure())
	require.Equal(t, TestCaseStatusRunning, state.Status())
	// Providers normally mark running tests as passed when the campaign stops.
	require.False(t, state.transitionStatus(TestCaseStatusRunning, TestCaseStatusPassed))
	require.Equal(t, TestCaseStatusRunning, state.Status())
}

func TestFailureClaimEmergencyStop(t *testing.T) {
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/assertions/assert_immediate.sol",
		configUpdates: func(cfg *config.ProjectConfig) {
			cfg.Fuzzing.TargetContracts = []string{"TestContract"}
			cfg.Fuzzing.Workers = 1
			cfg.Fuzzing.TestLimit = 3
			cfg.Slither.UseSlither = false
		},
		method: func(fc *fuzzerTestContext) {
			f := fc.fuzzer
			// The built-in assertion provider has already claimed this failure.
			f.Hooks.CallSequenceTestFuncs = append(f.Hooks.CallSequenceTestFuncs,
				func(*FuzzerWorker, calls.CallSequence) ([]ShrinkCallSequenceRequest, error) {
					f.Terminate()
					return nil, nil
				})
			require.ErrorContains(fc.t, f.Start(), "stopped while shrinking a failure")
			require.Empty(fc.t, f.TestCasesWithStatus(TestCaseStatusPassed))
		},
	})
}
