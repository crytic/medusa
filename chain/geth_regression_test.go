package chain

import (
	"bytes"
	"context"
	"math/big"
	"reflect"
	"strings"
	"testing"

	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa-geth/core"
	"github.com/crytic/medusa-geth/core/tracing"
	gethtypes "github.com/crytic/medusa-geth/core/types"
	"github.com/crytic/medusa-geth/core/vm"
	"github.com/crytic/medusa-geth/eth/tracers"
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

// GetStorageAt supplies a nonzero value for the remote slot cleared by SSTORE.
func (b gethRegressionBackend) GetStorageAt(address common.Address, slot common.Hash) (common.Hash, error) {
	if address == b.address && slot == (common.Hash{}) {
		return common.HexToHash("0x01"), nil
	}
	return common.Hash{}, nil
}

// TestGethLatestForkGasAccounting checks receipt refunds and block gas limits across transactions.
func TestGethLatestForkGasAccounting(t *testing.T) {
	address, writer := common.HexToAddress("0x1000"), common.HexToAddress("0x2000")
	for _, backend := range []string{"vanilla", "forked"} {
		for _, test := range []struct {
			name          string
			data          []byte
			gas, blockGas uint64
		}{
			// Amsterdam: 12,000 base + 3,000 recipient + 2,100 cold + 10,000 write + 2*2 PUSH0.
			// The 11,616 clearing refund is capped at 27,104/5 = 5,420; block execution gas is not refunded.
			{"refund", nil, 21_684, 27_104},
			// Calldata adds 2,000 intrinsic gas. The floor wins after refund: 15,000 + 200*64 = 27,800.
			{"calldata floor", append(make([]byte, 100), bytes.Repeat([]byte{1}, 100)...), 27_800, 29_104},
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
				testChain, sender := newGethRegressionChain(t, gethtypes.GenesisAlloc{
					address: account,
					// Yul: sstore(0, 1); stop(). This creates state, unlike the clearing transaction.
					writer: {Code: []byte{0x60, 1, 0x5f, 0x55, 0x00}},
				}, nil, factory)
				// Amsterdam accepts total gas above Osaka's 2^24 execution-gas cap.
				result := runGethRegressionTx(t, testChain, sender, address, test.data, 16_777_217)
				require.Equal(t, test.gas, result.ExecutionResult.UsedGas)
				require.Equal(t, test.gas, result.Receipt.GasUsed)
				require.Equal(t, test.gas, result.Receipt.CumulativeGasUsed)
				require.Equal(t, test.blockGas, testChain.PendingBlock().Header.GasUsed)
				require.Equal(t, common.Hash{}, testChain.State().GetState(address, common.Hash{}))
				// A second transaction sees the locally cleared slot and a fresh access list.
				// Zero-to-zero has no refund: 15,000 + 2,100 cold + 2*2 = 17,104.
				result = runGethRegressionTx(t, testChain, sender, address, nil, 100_000)
				require.Equal(t, uint64(17_104), result.ExecutionResult.UsedGas)
				require.Equal(t, uint64(17_104), result.Receipt.GasUsed)
				require.Equal(t, test.gas+17_104, result.Receipt.CumulativeGasUsed)
				require.Equal(t, test.blockGas+17_104, testChain.PendingBlock().Header.GasUsed)
				require.Equal(t, common.Hash{}, testChain.State().GetState(address, common.Hash{}))
				// Creating a slot costs 64*1,530 = 97,920 state gas plus 27,105 execution gas.
				result = runGethRegressionTx(t, testChain, sender, writer, nil, 200_000)
				require.Equal(t, uint64(125_025), result.ExecutionResult.UsedGas)
				require.Equal(t, uint64(125_025), result.Receipt.GasUsed)
				require.Equal(t, test.gas+17_104+125_025, result.Receipt.CumulativeGasUsed)
				// Block gas is max(total execution, total state), not the sum of receipt gas.
				require.Equal(t, uint64(97_920), testChain.PendingBlock().Header.GasUsed)
				require.Equal(t, common.HexToHash("0x01"), testChain.State().GetState(writer, common.Hash{}))
			})
		}
	}
	for _, test := range []struct {
		name               string
		call               bool
		gasLimit, gasPrice uint64
		wantErr            error
	}{
		{"transaction gas cap", false, params.MaxTxTotalGas + 1, 0, core.ErrGasLimitTooHigh},
		{"call gas cap", true, params.MaxTxTotalGas + 1, 0, core.ErrGasLimitTooHigh},
		// Intrinsic-gas rejection occurs after buying gas, so the sender's debit must roll back.
		{"transaction intrinsic gas", false, 1, 1, core.ErrIntrinsicGas},
		{"call intrinsic gas", true, 1, 1, core.ErrIntrinsicGas},
	} {
		t.Run(test.name, func(t *testing.T) {
			testChain, sender := newGethRegressionChain(t, gethtypes.GenesisAlloc{
				writer: {Code: []byte{0x60, 1, 0x5f, 0x55, 0x00}},
			}, nil, nil)
			balance := new(uint256.Int).Set(testChain.State().GetBalance(sender))
			msg := &core.Message{
				From: sender, To: &writer, GasLimit: test.gasLimit,
				Value: new(uint256.Int), GasPrice: uint256.NewInt(test.gasPrice),
				GasFeeCap: uint256.NewInt(test.gasPrice), GasTipCap: uint256.NewInt(test.gasPrice),
			}
			var err error
			if test.call {
				var result *core.ExecutionResult
				require.NotPanics(t, func() { result, err = testChain.CallContract(msg, nil) })
				require.Nil(t, result)
			} else {
				err = testChain.PendingBlockAddTx(msg)
			}
			require.ErrorContains(t, err, test.wantErr.Error())
			require.Empty(t, testChain.PendingBlock().Messages)
			require.Zero(t, testChain.PendingBlock().Header.GasUsed)
			require.Zero(t, testChain.State().GetNonce(sender))
			require.Equal(t, balance, testChain.State().GetBalance(sender))
			require.Equal(t, common.Hash{}, testChain.State().GetState(writer, common.Hash{}))
			// Rejection must leave enough state and block gas for a following valid transaction.
			result := runGethRegressionTx(t, testChain, sender, writer, nil, 200_000)
			require.Equal(t, uint64(125_025), result.Receipt.GasUsed)
			require.Equal(t, uint64(97_920), testChain.PendingBlock().Header.GasUsed)
		})
	}
}

// TestGethTransientStorageRollback checks reverted delegate calls and isolation between transactions.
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

// TestGethTopLevelInitcodeOverride checks the configurable Amsterdam creation size limit.
func TestGethTopLevelInitcodeOverride(t *testing.T) {
	for _, test := range []struct {
		name    string
		enforce bool
		size    int
		wantErr bool
	}{
		{"default override", false, params.MaxInitCodeSizeAmsterdam + 1, false},
		{"enforced at limit", true, params.MaxInitCodeSizeAmsterdam, false},
		{"enforced over limit", true, params.MaxInitCodeSizeAmsterdam + 1, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg, err := config.DefaultTestChainConfig()
			require.NoError(t, err)
			if test.enforce {
				cfg.CodeSizeCheckDisabled = false
			}
			testChain, sender := newGethRegressionChain(t, make(gethtypes.GenesisAlloc), cfg, nil)
			msg := &core.Message{
				From: sender, GasLimit: 16_000_000,
				// STOP followed by unreachable zero padding; only initcode size can reject it.
				Data:  make([]byte, test.size),
				Value: new(uint256.Int), GasPrice: new(uint256.Int), GasFeeCap: new(uint256.Int), GasTipCap: new(uint256.Int),
			}
			err = testChain.PendingBlockAddTx(msg)
			if test.wantErr {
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

// TestGethLatestFork checks the active forks, opcodes, precompiles and replay behavior.
func TestGethLatestFork(t *testing.T) {
	address := common.HexToAddress("0x1000")
	testChain, sender := newGethRegressionChain(t, gethtypes.GenesisAlloc{
		// Yul: mstore(0, clz(1)); mstore(32, slotnum()); mstore(64, blobbasefee()); return(0, 96).
		address: {Code: common.FromHex("60011e5f524b6020524a60405260605ff3")},
	}, nil, nil)
	t.Run("fork activation", func(t *testing.T) {
		header := testChain.PendingBlock().Header
		rules := testChain.chainConfig.Rules(header.Number, true, header.Time)
		require.True(t, rules.IsBogota)
		require.True(t, rules.IsAmsterdam)
		// A newly added upstream fork must be reviewed even if AllDevChainProtocolChanges omits it.
		// PBT selects an alternate state backend, BPOs schedule blob limits, and EIP-170
		// is already active by block number. None require timestamp activation.
		require.True(t, rules.IsEIP170)
		require.Nil(t, testChain.chainConfig.PBTTime)
		cfg := reflect.ValueOf(*testChain.chainConfig)
		for i := 0; i < cfg.NumField(); i++ {
			field := cfg.Type().Field(i)
			if field.Type != reflect.TypeOf((*uint64)(nil)) || !strings.HasSuffix(field.Name, "Time") ||
				field.Name == "PBTTime" || field.Name == "EIP170Time" || strings.HasPrefix(field.Name, "BPO") {
				continue
			}
			require.False(t, cfg.Field(i).IsNil(), "%s must activate the latest supported execution rules", field.Name)
			require.Zero(t, cfg.Field(i).Elem().Uint(), field.Name)
		}
	})
	t.Run("opcodes and replay", func(t *testing.T) {
		for _, slot := range []byte{1, 2} {
			want := make([]byte, 96)
			want[31], want[63], want[95] = 255, slot, 1
			result := runGethRegressionTx(t, testChain, sender, address, nil, 100_000)
			require.Equal(t, want, result.ExecutionResult.ReturnData)
			require.NoError(t, testChain.PendingBlockCommit())
			if slot == 1 {
				// Synthetic slots count produced blocks independently of block-number/time jumps.
				_, err := testChain.PendingBlockCreateWithParameters(99, 500, nil)
				require.NoError(t, err)
			}
		}
		clone, err := testChain.Clone(nil)
		require.NoError(t, err)
		t.Cleanup(clone.Close)
		require.Len(t, clone.CommittedBlocks(), 3)
		for i, block := range clone.CommittedBlocks()[1:] {
			want := make([]byte, 96)
			want[31], want[63], want[95] = 255, byte(i+1), 1
			require.Equal(t, want, block.MessageResults[0].ExecutionResult.ReturnData)
		}
	})
	t.Run("SETSELFDELEGATE", func(t *testing.T) {
		authority := common.HexToAddress("0x1000")
		delegate := common.HexToAddress("0x2000")
		target := common.HexToAddress("0x3000")
		testChain, sender := newGethRegressionChain(t, gethtypes.GenesisAlloc{
			authority: {Code: gethtypes.AddressToEIP7702Delegation(delegate)},
			// Switch to the new delegate at the end of the first transaction.
			delegate: {Code: []byte{byte(vm.PUSH2), 0x30, 0x00, byte(vm.SETSELFDELEGATE)}},
			// Yul: mstore(0, 42); return(0, 32).
			target: {Code: common.FromHex("602a5f5260205ff3")},
		}, nil, nil)
		runGethRegressionTx(t, testChain, sender, authority, nil, 100_000)
		require.Equal(t, gethtypes.AddressToEIP7851Delegation(target), testChain.State().GetCode(authority))
		result := runGethRegressionTx(t, testChain, sender, authority, nil, 100_000)
		require.Equal(t, common.LeftPadBytes([]byte{42}, 32), result.ExecutionResult.ReturnData)
	})
	t.Run("P256VERIFY", func(t *testing.T) {
		testChain, sender := newGethRegressionChain(t, make(gethtypes.GenesisAlloc), nil, nil)
		// Geth's core/vm/testdata/precompiles/p256Verify.json, CallP256Verify vector.
		input := common.FromHex("4cee90eb86eaa050036147a12d49004b6b9c72bd725d39d4785011fe190f0b4d" +
			"a73bd4903f0ce3b639bbbf6e8e80d16931ff4bcf5993d58468e8fb19086e8cac" +
			"36dbcd03009df8c59286b162af3bd7fcc0450c9aa81be5d10d312af6c66b1d60" +
			"4aebd3099c618202fcfe16ae7770b0c49ab5eadf74b754204a3bb6060e44eff3" +
			"7618b065f9832de4ca6ca971a7a1adc826d0f7c00181a5fb2ddf79ae00b4e10e")
		result := runGethRegressionTx(t, testChain, sender, common.HexToAddress("0x100"), input, 100_000)
		require.Equal(t, common.LeftPadBytes([]byte{1}, 32), result.ExecutionResult.ReturnData)
	})
}

// TestGethReceiptLogs checks that tracers see derived log fields and Amsterdam gas usage.
func TestGethReceiptLogs(t *testing.T) {
	address := common.HexToAddress("0x1000")
	testChain, sender := newGethRegressionChain(t, gethtypes.GenesisAlloc{
		// Two LOG0 instructions per transaction, both with empty data.
		address: {Code: common.FromHex("5f5fa05f5fa000")},
	}, nil, nil)
	block := testChain.PendingBlock()
	var traces uint
	hooks := &tracing.Hooks{
		OnTxEndV2: func(receipt *gethtypes.Receipt, usage *tracing.TxGasUsage, err error) {
			require.NoError(t, err)
			require.NotNil(t, usage)
			require.Equal(t, receipt.GasUsed, usage.Block.Execution)
			require.Zero(t, usage.Block.State)
			require.Equal(t, traces, receipt.TransactionIndex)
			require.Len(t, receipt.Logs, 2)
			for i, log := range receipt.Logs {
				require.Equal(t, address, log.Address)
				require.Equal(t, receipt.TxHash, log.TxHash)
				require.Equal(t, traces, log.TxIndex)
				require.Equal(t, 2*traces+uint(i), log.Index)
				require.Equal(t, block.Hash, log.BlockHash)
				require.Equal(t, block.Header.Number.Uint64(), log.BlockNumber)
				require.Equal(t, block.Header.Time, log.BlockTimestamp)
			}
			traces++
		},
	}
	testChain.AddTracer(&TestChainTracer{Tracer: &tracers.Tracer{Hooks: hooks}}, true, false)
	for range 2 {
		runGethRegressionTx(t, testChain, sender, address, nil, 100_000)
	}
	require.Equal(t, uint(2), traces)
	receipts := gethtypes.Receipts{block.MessageResults[0].Receipt, block.MessageResults[1].Receipt}
	require.Equal(t, gethtypes.MergeBloom(receipts), block.Header.Bloom)
	// A later cheat code can change these fields before the block is committed.
	block.Header.Number.SetUint64(99)
	block.Header.Time = 500
	require.NoError(t, testChain.PendingBlockCommit())
	for _, receipt := range receipts {
		require.Equal(t, block.Hash, receipt.BlockHash)
		require.Equal(t, block.Header.Number, receipt.BlockNumber)
		for _, log := range receipt.Logs {
			require.Equal(t, block.Hash, log.BlockHash)
			require.Equal(t, block.Header.Number.Uint64(), log.BlockNumber)
			require.Equal(t, block.Header.Time, log.BlockTimestamp)
		}
	}
}

// TestGethOpcodeHooks exercises the real opcode context through nested tracer routers.
func TestGethOpcodeHooks(t *testing.T) {
	address := common.HexToAddress("0x1000")
	testChain, sender := newGethRegressionChain(t, gethtypes.GenesisAlloc{
		// SSTORE(0, 1), then deliberately jump to a non-JUMPDEST.
		address: {Code: common.FromHex("60015f555f56")},
	}, nil, nil)
	var stateCost int64
	var faults int
	hooks := &tracing.Hooks{
		OnOpcodeV2: func(_ uint64, op byte, _ tracing.Gas, cost tracing.OpCost, scope tracing.OpContext, _ []byte, _ int, _ error) {
			if op == byte(vm.SSTORE) {
				require.NotNil(t, vm.ContractFromScope(scope))
				require.Equal(t, sender, vm.ContractFromScope(scope).Caller())
				stateCost = cost.State
			}
		},
		OnFaultV2: func(_ uint64, op byte, _ tracing.Gas, _ tracing.OpCost, scope tracing.OpContext, _ int, err error) {
			require.Equal(t, byte(vm.JUMP), op)
			require.Equal(t, address, scope.Address())
			require.ErrorIs(t, err, vm.ErrInvalidJump)
			faults++
		},
	}
	testChain.AddTracer(&TestChainTracer{Tracer: &tracers.Tracer{Hooks: hooks}}, false, true)
	result, err := testChain.CallContract(&core.Message{
		From: sender, To: &address, GasLimit: 200_000, Value: new(uint256.Int),
		GasPrice: new(uint256.Int), GasFeeCap: new(uint256.Int), GasTipCap: new(uint256.Int),
	}, nil)
	require.NoError(t, err)
	require.ErrorIs(t, result.Err, vm.ErrInvalidJump)
	require.Equal(t, int64(97_920), stateCost)
	require.Equal(t, 1, faults)
}
