package executiontracer

import (
	"context"
	"testing"

	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa-geth/core"
	gethstate "github.com/crytic/medusa-geth/core/state"
	"github.com/crytic/medusa-geth/core/tracing"
	coretypes "github.com/crytic/medusa-geth/core/types"
	"github.com/crytic/medusa/chain"
	"github.com/crytic/medusa/fuzzing/config"
	"github.com/crytic/medusa/utils"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"
)

func TestLogsFromSuppliedCallState(t *testing.T) {
	testChain, err := chain.NewTestChain(context.Background(), make(coretypes.GenesisAlloc), nil)
	require.NoError(t, err)
	defer testChain.Close()
	tracer := NewExecutionTracer(nil, testChain, config.Verbose)
	defer tracer.Close()
	// Registered tracers are reached through nested routers during CallContract.
	testChain.AddTracer(tracer.NativeTracer(), false, true)
	address := common.HexToAddress("0x1234")
	msg := &core.Message{
		From: common.HexToAddress("0x5678"), To: &address,
		Value: new(uint256.Int), GasLimit: 100_000,
		GasPrice: new(uint256.Int), GasFeeCap: new(uint256.Int), GasTipCap: new(uint256.Int),
	}
	hash := utils.MessageToTransaction(msg).Hash()
	for _, value := range []byte{42, 43} {
		state, err := gethstate.New(coretypes.EmptyRootHash, gethstate.NewDatabaseForTesting())
		require.NoError(t, err)
		// Store a word, emit LOG0, then stop. The chain's own state has no code.
		state.SetCode(address, []byte{0x60, value, 0x60, 0, 0x52, 0x60, 32, 0x60, 0, 0xa0, 0}, tracing.CodeChangeUnspecified)
		state.SetTxContext(hash, 0, 1)
		result, err := testChain.CallContract(msg, state)
		require.NoError(t, err)
		require.NoError(t, result.Err)
		trace := tracer.GetTrace(hash)
		require.NotNil(t, trace)
		require.Len(t, trace.TopLevelCallFrame.Operations, 1)
		log, ok := trace.TopLevelCallFrame.Operations[0].(*coretypes.Log)
		require.True(t, ok)
		require.Equal(t, address, log.Address)
		require.Equal(t, common.LeftPadBytes([]byte{value}, 32), log.Data)
	}
}
