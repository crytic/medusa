package fuzzing

import (
	"math/big"
	"testing"

	coreTypes "github.com/crytic/medusa-geth/core/types"

	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa/chain"
	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/fuzzing/corpus"
	"github.com/stretchr/testify/require"
)

// TestLastSequenceKeepsSavedFields verifies that draining the queue does not change the current sequence.
func TestLastSequenceKeepsSavedFields(t *testing.T) {
	c, err := corpus.NewCorpus("")
	require.NoError(t, err)
	base, err := chain.NewTestChain(t.Context(), coreTypes.GenesisAlloc{}, nil)
	require.NoError(t, err)
	t.Cleanup(base.Close)
	call := calls.NewCallMessage(common.Address{1}, nil, 91, new(big.Int), 100000, big.NewInt(1), big.NewInt(7), big.NewInt(3), nil)
	require.NoError(t, c.AddTestResultCallSequence(calls.CallSequence{{Call: call}}, nil, false))
	require.NoError(t, c.Initialize(base, nil))
	f := &Fuzzer{corpus: c}
	f.config.Fuzzing.CallSequenceLength = 1
	generator := NewCallSequenceGenerator(&FuzzerWorker{chain: base, fuzzer: f}, &CallSequenceGeneratorConfig{})
	isNew, err := generator.InitializeNextSequence()
	require.NoError(t, err)
	require.False(t, isNew)
	require.False(t, c.InitializingCorpus())
	replay, err := generator.PopSequenceElement()
	require.NoError(t, err)
	require.EqualValues(t, 91, replay.Call.Nonce)
	require.Equal(t, big.NewInt(7), replay.Call.GasFeeCap)
	isNew, err = generator.InitializeNextSequence()
	require.NoError(t, err)
	require.True(t, isNew)
	generator.baseSequence[0] = replay
	generated, err := generator.PopSequenceElement()
	require.NoError(t, err)
	require.Zero(t, generated.Call.Nonce)
	require.Zero(t, generated.Call.GasFeeCap.Sign())
}
