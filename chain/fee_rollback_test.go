package chain

import (
	"math/big"
	"testing"

	"github.com/crytic/medusa-geth/core/vm"
	"github.com/stretchr/testify/require"
)

// TestFeeRollback covers the EVM context both with and without a pending header.
func TestFeeRollback(t *testing.T) {
	t.Parallel()
	for _, withHeader := range []bool{true, false} {
		name := "no pending block"
		if withHeader {
			name = "distinct header"
		}
		t.Run(name, func(t *testing.T) {
			testChain, _ := createChain(t)
			t.Cleanup(testChain.Close)
			if withHeader {
				block, err := testChain.PendingBlockCreate()
				require.NoError(t, err)
				block.Header.BaseFee = big.NewInt(23)
			}
			testChain.pendingBlockContext = &vm.BlockContext{BaseFee: big.NewInt(11)}
			tracer := newCheatCodeTracer()
			tracer.bindToChain(testChain)
			tracer.callFrames = []*cheatCodeTracerCallFrame{newCheatCodeTracerCallFrame()}
			contract, err := getStandardCheatCodeContract(tracer)
			require.NoError(t, err)
			fee := contract.Abi().Methods["fee(uint256)"]
			args, err := fee.Inputs.Pack(big.NewInt(77))
			require.NoError(t, err)
			_, err = contract.Run(append(fee.ID, args...))
			require.NoError(t, err)
			require.Equal(t, big.NewInt(77), testChain.pendingBlockContext.BaseFee)
			if withHeader {
				require.Equal(t, big.NewInt(77), testChain.pendingBlock.Header.BaseFee)
			}
			tracer.CurrentCallFrame().onChainRevertRestoreHooks.Execute(false, true)
			require.Equal(t, big.NewInt(11), testChain.pendingBlockContext.BaseFee)
			if withHeader {
				require.Equal(t, big.NewInt(23), testChain.pendingBlock.Header.BaseFee)
			}
		})
	}
}
