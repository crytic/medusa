package fuzzing

import (
	"context"
	"math/big"
	"math/rand"
	"testing"

	"github.com/crytic/medusa-geth/common"
	coreTypes "github.com/crytic/medusa-geth/core/types"
	"github.com/crytic/medusa-geth/crypto"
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
	alloc := coreTypes.GenesisAlloc{
		common.Address{1}: {Balance: big.NewInt(1_000_000_000_000_000_000)},
	}
	base, err := chain.NewTestChain(f.ctx, alloc, nil)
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
	// Provide enough gas for account creation, including the state gas charge.
	first := calls.NewCallMessage(common.Address{1}, nil, 0, new(big.Int), 1_000_000, big.NewInt(1), new(big.Int), new(big.Int), []byte{0})
	missing := common.Address{2}
	second := calls.NewCallMessage(common.Address{1}, &missing, 1, new(big.Int), 100000, big.NewInt(1), new(big.Int), new(big.Int), nil)
	worker := newRollbackWorkerForTest(t, calls.CallSequence{{Call: first}, {Call: second}})
	// A temporary deployment can reuse an address already present in the value set.
	seed := crypto.CreateAddress(first.From, 0)
	worker.valueSet.AddAddress(seed)
	worker.fuzzer.config.Fuzzing.Testing.StopOnFailedContractMatching = false
	worker.chain.Events.ContractDeploymentAddedEventEmitter.Subscribe(worker.onChainContractDeploymentAddedEvent)
	var removed bool
	worker.chain.Events.ContractDeploymentRemovedEventEmitter.Subscribe(func(ev chain.ContractDeploymentsRemovedEvent) error {
		removed = ev.Contract.Address == seed
		return worker.onChainContractDeploymentRemovedEvent(ev)
	})
	var executed int
	worker.fuzzer.Hooks.CallSequenceTestFuncs = []CallSequenceTestFunc{func(_ *FuzzerWorker, seq calls.CallSequence) ([]ShrinkCallSequenceRequest, error) {
		require.NoError(t, seq[0].ChainReference.MessageResults().ExecutionResult.Err)
		executed++
		return nil, nil
	}}
	_, err := worker.testNextCallSequence()
	require.NoError(t, err)
	require.Equal(t, 1, executed)
	require.True(t, removed)
	require.True(t, worker.valueSet.ContainsAddress(seed))
	require.Nil(t, worker.chain.PendingBlock())
	require.Zero(t, worker.chain.State().GetNonce(first.From))
}
