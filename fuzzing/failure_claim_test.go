package fuzzing

import (
	"context"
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

func TestFailureClaimDuringStop(t *testing.T) {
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
