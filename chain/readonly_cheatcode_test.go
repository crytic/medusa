package chain

import (
	"math/big"
	"testing"

	"github.com/crytic/medusa-geth/core/tracing"
	"github.com/crytic/medusa-geth/eth/tracers"
	"github.com/crytic/medusa/chain/types"

	"github.com/crytic/medusa-geth/core"
	"github.com/crytic/medusa-geth/core/vm"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"
)

// TestReadOnlyCheatCodes verifies context restoration when no block is pending.
func TestReadOnlyCheatCodes(t *testing.T) {
	t.Parallel()
	chain, senders := createChain(t)
	t.Cleanup(chain.Close)
	address := StandardCheatcodeContractAddress
	original := &vm.BlockContext{}
	chain.pendingBlockContext = original
	chain.pendingBlockChainConfig = chain.chainConfig
	oldID := new(big.Int).Set(chain.chainConfig.ChainID)
	chain.AddTracer(&TestChainTracer{
		Tracer:                           &tracers.Tracer{Hooks: &tracing.Hooks{}},
		CaptureTxEndSetAdditionalResults: func(*types.MessageResults) { t.Error("read-only calls must not publish a partial transaction result") },
	}, false, true)
	for _, name := range []string{"warp(uint256)", "roll(uint256)", "fee(uint256)", "chainId(uint256)", "coinbase(address)"} {
		method := chain.CheatCodeContracts()[address].Abi().Methods[name]
		var arg any = big.NewInt(42)
		if name == "coinbase(address)" {
			arg = senders[0]
		}
		args, err := method.Inputs.Pack(arg)
		require.NoError(t, err)
		result, err := chain.CallContract(&core.Message{
			From: senders[0], To: &address, GasLimit: 200000, Value: new(uint256.Int),
			GasPrice: new(uint256.Int), GasFeeCap: new(uint256.Int), GasTipCap: new(uint256.Int),
			Data: append(method.ID, args...),
		}, nil)
		require.NoError(t, err)
		require.NoError(t, result.Err)
		require.Same(t, original, chain.pendingBlockContext)
		require.Same(t, chain.chainConfig, chain.pendingBlockChainConfig)
		require.Equal(t, oldID, chain.chainConfig.ChainID)
	}
}
