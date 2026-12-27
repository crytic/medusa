package fuzzing

import (
	"context"
	"math/big"
	"math/rand"
	"testing"

	coreTypes "github.com/crytic/medusa-geth/core/types"

	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa/chain"
	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/fuzzing/config"
	"github.com/crytic/medusa/fuzzing/corpus"
	"github.com/stretchr/testify/require"
)

func newRollbackWorkerForTest(t *testing.T, seq calls.CallSequence) *FuzzerWorker {
	t.Helper()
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
	if seq != nil {
		require.NoError(t, f.corpus.AddTestResultCallSequence(seq, nil, false))
	}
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

// TestWorkerRollbackErrors forces a bad base index after otherwise successful empty sequences.
func TestWorkerRollbackErrors(t *testing.T) {
	worker := newRollbackWorkerForTest(t, nil)
	worker.testingBaseBlockIndex++
	_, err := worker.testNextCallSequence()
	require.ErrorContains(t, err, "could not revert to block index")
	_, err = worker.testShrunkenCallSequence(nil, ShrinkCallSequenceRequest{})
	require.ErrorContains(t, err, "could not revert to block index")
}

// TestPartialReplayRollback disables a bad second call after the first one executed.
func TestPartialReplayRollback(t *testing.T) {
	first := calls.NewCallMessage(common.Address{1}, nil, 0, new(big.Int), 100000, big.NewInt(1), new(big.Int), new(big.Int), []byte{0})
	missing := common.Address{2}
	second := calls.NewCallMessage(common.Address{1}, &missing, 1, new(big.Int), 100000, big.NewInt(1), new(big.Int), new(big.Int), nil)
	worker := newRollbackWorkerForTest(t, calls.CallSequence{{Call: first}, {Call: second}})
	var executed int
	worker.fuzzer.Hooks.CallSequenceTestFuncs = []CallSequenceTestFunc{func(*FuzzerWorker, calls.CallSequence) ([]ShrinkCallSequenceRequest, error) {
		executed++
		return nil, nil
	}}
	_, err := worker.testNextCallSequence()
	require.NoError(t, err)
	require.Equal(t, 1, executed)
	require.Nil(t, worker.chain.PendingBlock())
	require.Zero(t, worker.chain.State().GetNonce(first.From))
}
