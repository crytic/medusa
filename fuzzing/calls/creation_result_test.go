package calls

import (
	"testing"

	"github.com/crytic/medusa-geth/core"
	"github.com/crytic/medusa/chain/types"
	"github.com/stretchr/testify/require"
)

func TestCreationReturnData(t *testing.T) {
	result := &types.MessageResults{ExecutionResult: &core.ExecutionResult{ReturnData: []byte{0x00}}}
	element := &CallSequenceElement{
		Call: &CallMessage{},
		ChainReference: &CallSequenceElementChainReference{
			Block: &types.Block{MessageResults: []*types.MessageResults{result}},
		},
	}
	values, err := element.DecodedReturnValues()
	require.NoError(t, err)
	require.Nil(t, values)
	require.Equal(t, []byte{0x00}, result.ExecutionResult.ReturnData)
}
