package corpus

import (
	"testing"

	"github.com/crytic/medusa-geth/common"
	coreTypes "github.com/crytic/medusa-geth/core/types"
	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/fuzzing/executiontracer"
	"github.com/crytic/medusa/utils/randomutils"
	"github.com/stretchr/testify/require"
)

// TestCorpusOwnsSavedSequence mutates the caller's copy after insertion and checks the saved data and mutation source.
func TestCorpusOwnsSavedSequence(t *testing.T) {
	c, err := NewCorpus("")
	require.NoError(t, err)
	c.mutationTargetSequenceChooser = randomutils.NewWeightedRandomChooser[calls.CallSequence]()
	seq := getMockCallSequence(1)
	call := seq[0].Call
	call.Nonce = 3
	call.AccessList = coreTypes.AccessList{{StorageKeys: []common.Hash{{4}}}}
	seq[0].ChainReference = &calls.CallSequenceElementChainReference{}
	seq[0].ExecutionTrace = &executiontracer.ExecutionTrace{}
	originalTo := *call.To
	require.NoError(t, c.AddTestResultCallSequence(seq, nil, false))
	require.NoError(t, c.MarkCallSequenceForMutation(seq, nil))
	call.Nonce = 7
	call.To[0] ^= 1
	call.AccessList[0].StorageKeys[0] = common.Hash{5}
	picked, err := c.RandomMutationTargetSequence()
	require.NoError(t, err)
	for _, entry := range []calls.CallSequence{c.testResultSequenceFiles.files[0].data, picked} {
		require.EqualValues(t, 3, entry[0].Call.Nonce)
		require.Equal(t, originalTo, *entry[0].Call.To)
		require.Equal(t, common.Hash{4}, entry[0].Call.AccessList[0].StorageKeys[0])
		require.Nil(t, entry[0].ChainReference)
		require.Nil(t, entry[0].ExecutionTrace)
	}
	require.NotNil(t, seq[0].ChainReference)
	require.NotNil(t, seq[0].ExecutionTrace)
}
