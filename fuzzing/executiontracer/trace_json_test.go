package executiontracer

import (
	"encoding/json"
	"testing"

	"github.com/crytic/medusa-geth/common"
	coreTypes "github.com/crytic/medusa-geth/core/types"
	"github.com/stretchr/testify/require"
)

func TestStructuredExecutionTracesOwnBytes(t *testing.T) {
	frame := &CallFrame{InputData: []byte{1}, ReturnData: []byte{2}}
	frame.Operations = []any{&coreTypes.Log{Topics: []common.Hash{{3}}, Data: []byte{4}}}
	trace := &ExecutionTrace{TopLevelCallFrame: frame}
	before, err := json.Marshal(trace)
	require.NoError(t, err)
	typed := trace.Call()
	typed.Input[0]++
	typed.Output[0]++
	typed.Steps[0].Event.Topics[0][0]++
	typed.Steps[0].Event.Data[0]++
	after, err := json.Marshal(trace)
	require.NoError(t, err)
	require.JSONEq(t, string(before), string(after))
}
