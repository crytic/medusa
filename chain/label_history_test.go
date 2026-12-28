package chain

import (
	"testing"

	"github.com/crytic/medusa-geth/common"
	chainTypes "github.com/crytic/medusa/chain/types"
	"github.com/stretchr/testify/require"
)

// TestCheatCodeTracerCapturesIndependentLabelHistory checks that later calls cannot rename earlier results.
func TestCheatCodeTracerCapturesIndependentLabelHistory(t *testing.T) {
	t.Parallel()

	testChain, _ := createChain(t)
	t.Cleanup(testChain.Close)
	tracer := newCheatCodeTracer()
	tracer.bindToChain(testChain)
	tracer.results = &cheatCodeTracerResults{}
	address := common.HexToAddress("0x100")
	testChain.Labels[address] = "before"
	results := &chainTypes.MessageResults{AdditionalResults: make(map[string]any)}

	tracer.CaptureTxEndSetAdditionalResults(results)
	testChain.Labels[address] = "after"

	capturedLabels, ok := results.AdditionalResults[labelsKey].(map[common.Address]string)
	require.True(t, ok)
	require.Equal(t, map[common.Address]string{address: "before"}, capturedLabels)
}
