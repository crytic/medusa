package calls

import (
	"math/big"
	"testing"

	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa-geth/core/types"
	"github.com/crytic/medusa/chain"
	"github.com/stretchr/testify/require"
)

// TestTimestampOnlyDelay executes a delayed call followed by one in the same block.
func TestTimestampOnlyDelay(t *testing.T) {
	t.Parallel()
	testChain, err := chain.NewTestChain(t.Context(), types.GenesisAlloc{}, nil)
	require.NoError(t, err)
	defer testChain.Close()
	from, to := common.Address{1}, common.Address{2}
	var sequence CallSequence
	for nonce, delay := range []uint64{0, 37, 0} {
		msg := NewCallMessage(from, &to, uint64(nonce), big.NewInt(0), 100000, big.NewInt(0), big.NewInt(0), big.NewInt(0), nil)
		sequence = append(sequence, &CallSequenceElement{Call: msg, BlockTimestampDelay: delay})
	}
	executed, err := ExecuteCallSequence(testChain, sequence)
	require.NoError(t, err)
	require.Len(t, executed, 3)
	first, second, third := executed[0].ChainReference, executed[1].ChainReference, executed[2].ChainReference
	require.Equal(t, first.BlockTimestamp+37, second.BlockTimestamp)
	require.Equal(t, first.BlockNumber+1, second.BlockNumber)
	require.Equal(t, second.BlockTimestamp, third.BlockTimestamp)
	require.Equal(t, second.BlockNumber, third.BlockNumber)
}
