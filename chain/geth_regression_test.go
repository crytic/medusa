package chain

import (
	"bytes"
	"context"
	"math/big"
	"testing"

	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa-geth/core"
	gethtypes "github.com/crytic/medusa-geth/core/types"
	"github.com/crytic/medusa-geth/core/vm"
	"github.com/crytic/medusa-geth/params"
	"github.com/crytic/medusa/chain/config"
	"github.com/crytic/medusa/chain/state"
	"github.com/crytic/medusa/chain/types"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"
)

func newGethRegressionChain(t *testing.T, alloc gethtypes.GenesisAlloc, cfg *config.TestChainConfig, factory state.MedusaStateFactory) (*TestChain, common.Address) {
	t.Helper()
	sender := common.HexToAddress("0x1234")
	alloc[sender] = gethtypes.Account{Balance: big.NewInt(1_000_000_000)}
	if cfg == nil {
		var err error
		cfg, err = config.DefaultTestChainConfig()
		require.NoError(t, err)
	}
	var testChain *TestChain
	var err error
	if factory == nil {
		testChain, err = NewTestChain(context.Background(), alloc, cfg)
	} else {
		testChain, err = newTestChainWithStateFactory(alloc, cfg, factory)
	}
	require.NoError(t, err)
	t.Cleanup(testChain.Close)
	testChain.BlockGasLimit = 30_000_000
	_, err = testChain.PendingBlockCreate()
	require.NoError(t, err)
	return testChain, sender
}

func runGethRegressionTx(t *testing.T, testChain *TestChain, sender, to common.Address, data []byte, gas uint64) *types.MessageResults {
	t.Helper()
	msg := &core.Message{
		From: sender, To: &to, Nonce: testChain.State().GetNonce(sender), Data: data, GasLimit: gas,
		Value: new(uint256.Int), GasPrice: new(uint256.Int), GasFeeCap: new(uint256.Int), GasTipCap: new(uint256.Int),
	}
	require.NoError(t, testChain.PendingBlockAddTx(msg))
	results := testChain.PendingBlock().MessageResults
	result := results[len(results)-1]
	require.NoError(t, result.ExecutionResult.Err)
	require.Equal(t, uint64(gethtypes.ReceiptStatusSuccessful), result.Receipt.Status)
	return result
}

// Only slot zero of address is remote; contract code and sender funds remain in genesis.
type gethRegressionBackend struct {
	state.EmptyBackend
	address common.Address
}

func (b gethRegressionBackend) GetStorageAt(address common.Address, slot common.Hash) (common.Hash, error) {
	if address == b.address && slot == (common.Hash{}) {
		return common.HexToHash("0x01"), nil
	}
	return common.Hash{}, nil
}

func TestGethPragueCalldataFloor(t *testing.T) {
	address := common.HexToAddress("0x1000")
	for _, backend := range []string{"vanilla", "forked"} {
		for _, test := range []struct {
			name string
			data []byte
			gas  uint64
		}{
			// 21,000 intrinsic + 5,000 cold clear + 2*2 PUSH0 - 4,800 refund.
			{"refund", nil, 21_204},
			// Before refund: 21,000 + 100*4 + 100*16 + 5,000 + 2*2 = 28,004.
			// After refund: 23,204. Prague floor wins: 21,000 + 10*(100 + 4*100) = 26,000.
			{"calldata floor", append(make([]byte, 100), bytes.Repeat([]byte{1}, 100)...), 26_000},
		} {
			t.Run(backend+"/"+test.name, func(t *testing.T) {
				account := gethtypes.Account{
					// Yul: sstore(0, 0); stop(). No SLOAD before the first write.
					Code: []byte{byte(vm.PUSH0), byte(vm.PUSH0), byte(vm.SSTORE), byte(vm.STOP)},
				}
				var factory state.MedusaStateFactory
				if backend == "forked" {
					factory = state.NewForkedStateFactory(gethRegressionBackend{address: address})
				} else {
					account.Storage = map[common.Hash]common.Hash{{}: common.HexToHash("0x01")}
				}
				testChain, sender := newGethRegressionChain(t, gethtypes.GenesisAlloc{address: account}, nil, factory)
				// Above 2^24: Osaka's transaction gas cap must remain disabled.
				result := runGethRegressionTx(t, testChain, sender, address, test.data, 16_777_217)
				require.Equal(t, test.gas, result.ExecutionResult.UsedGas)
				require.Equal(t, test.gas, result.Receipt.GasUsed)
				require.Equal(t, test.gas, result.Receipt.CumulativeGasUsed)
				require.Equal(t, test.gas, testChain.PendingBlock().Header.GasUsed)
				require.Equal(t, common.Hash{}, testChain.State().GetState(address, common.Hash{}))
				// A second transaction sees the locally cleared slot and a fresh access list.
				// Zero-to-zero has no refund: 21,000 + 2,100 cold + 100 warm + 2*2 = 23,204.
				result = runGethRegressionTx(t, testChain, sender, address, nil, 100_000)
				require.Equal(t, uint64(23_204), result.ExecutionResult.UsedGas)
				require.Equal(t, uint64(23_204), result.Receipt.GasUsed)
				require.Equal(t, test.gas+23_204, testChain.PendingBlock().Header.GasUsed)
				require.Equal(t, common.Hash{}, testChain.State().GetState(address, common.Hash{}))
			})
		}
	}
}

func TestGethTransientStorageRollback(t *testing.T) {
	parent, child := common.HexToAddress("0x1000"), common.HexToAddress("0x2000")
	testChain, sender := newGethRegressionChain(t, gethtypes.GenesisAlloc{
		parent: {Code: []byte{
			// Yul: mstore(0, tload(0)); tstore(0, 42).
			0x5f, 0x5c, 0x5f, 0x52, 0x60, 42, 0x5f, 0x5d,
			// mstore(32, delegatecall(gas(), 0x2000, 0, 0, 96, 32)).
			0x60, 32, 0x60, 96, 0x5f, 0x5f, 0x61, 0x20, 0x00, 0x5a, 0xf4, 0x60, 32, 0x52,
			// mstore(64, tload(0)); return(0, 128).
			0x5f, 0x5c, 0x60, 64, 0x52, 0x60, 128, 0x5f, 0xf3,
		}},
		// The delegate shares the parent's transient storage, but its write must roll back.
		// Yul: tstore(0, 99); mstore(0, tload(0)); revert(0, 32).
		child: {Code: []byte{0x60, 99, 0x5f, 0x5d, 0x5f, 0x5c, 0x5f, 0x52, 0x60, 32, 0x5f, 0xfd}},
	}, nil, nil)
	want := make([]byte, 128) // Initial transient value = 0; delegatecall success = 0; restored value = 42.
	want[95] = 42
	want[127] = 99 // Revert data proves the child executed its write before reverting.
	for range 2 {
		result := runGethRegressionTx(t, testChain, sender, parent, nil, 100_000)
		require.Equal(t, want, result.ExecutionResult.ReturnData)
	}
	// Both transactions see zero initially, even though the first transaction ended with 42.
}

func TestGethTopLevelInitcodeOverride(t *testing.T) {
	for _, enforce := range []bool{false, true} {
		name := "default override"
		if enforce {
			name = "enforced limit"
		}
		t.Run(name, func(t *testing.T) {
			cfg, err := config.DefaultTestChainConfig()
			require.NoError(t, err)
			if enforce {
				cfg.CodeSizeCheckDisabled = false
			}
			testChain, sender := newGethRegressionChain(t, make(gethtypes.GenesisAlloc), cfg, nil)
			msg := &core.Message{
				From: sender, GasLimit: 1_000_000,
				// STOP followed by unreachable zero padding; only initcode size can reject it.
				Data:  make([]byte, params.MaxInitCodeSize+1),
				Value: new(uint256.Int), GasPrice: new(uint256.Int), GasFeeCap: new(uint256.Int), GasTipCap: new(uint256.Int),
			}
			err = testChain.PendingBlockAddTx(msg)
			if enforce {
				require.ErrorContains(t, err, vm.ErrMaxInitCodeSizeExceeded.Error())
				require.Empty(t, testChain.PendingBlock().Messages)
				require.Zero(t, testChain.State().GetNonce(sender))
			} else {
				require.NoError(t, err)
				result := testChain.PendingBlock().MessageResults[0]
				require.NoError(t, result.ExecutionResult.Err)
				require.Equal(t, uint64(gethtypes.ReceiptStatusSuccessful), result.Receipt.Status)
				require.Equal(t, uint64(1), testChain.State().GetNonce(result.Receipt.ContractAddress))
			}
		})
	}
}
