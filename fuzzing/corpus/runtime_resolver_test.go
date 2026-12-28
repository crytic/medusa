package corpus

import (
	"math/big"
	"testing"

	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa-geth/core"
	gethTypes "github.com/crytic/medusa-geth/core/types"
	"github.com/crytic/medusa/chain"
	compilationTypes "github.com/crytic/medusa/compilation/types"
	"github.com/crytic/medusa/fuzzing/contracts"
	"github.com/crytic/medusa/fuzzing/coverage"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"
)

func TestCorpusImmutableRuntime(t *testing.T) {
	sender := common.HexToAddress("0xabc123")
	to := common.HexToAddress("0x1000")
	code := []byte{0x60, 0x42, 0x50, 0x00}
	genesis := gethTypes.GenesisAlloc{sender: {Balance: big.NewInt(1000000000)}, to: {Balance: big.NewInt(0), Code: code}}
	ch, err := chain.NewTestChain(t.Context(), genesis, nil)
	require.NoError(t, err)
	defer ch.Close()
	b, err := ch.PendingBlockCreate()
	require.NoError(t, err)
	require.NoError(t, ch.PendingBlockAddTx(&core.Message{From: sender, To: &to, Nonce: 0, Value: uint256.NewInt(0), GasLimit: 100000, GasPrice: uint256.NewInt(1), GasFeeCap: uint256.NewInt(0), GasTipCap: uint256.NewInt(0)}))
	require.NoError(t, ch.PendingBlockCommit())
	require.Equal(t, gethTypes.ReceiptStatusSuccessful, b.MessageResults[0].Receipt.Status)
	ctr := &compilationTypes.CompiledContract{RuntimeBytecode: []byte{0x60, 0, 0x50, 0x00}, RuntimeBytecodeImmutableReferences: []compilationTypes.ImmutableReference{{Start: 1, Length: 1}}}
	defs := contracts.Contracts{contracts.NewContract("Child", "Child.sol", ctr, nil)}
	check := func(t *testing.T, cov *coverage.CoverageMaps, want bool) {
		t.Helper()
		im, err := cov.GetCompiledContractCoverageMap(ctr, false)
		require.NoError(t, err)
		ordinary, err := cov.GetContractCoverageMap(code, false)
		require.NoError(t, err)
		require.Equal(t, want, im != nil, "immutable lookup")
		require.Equal(t, !want, ordinary != nil, "ordinary lookup")
	}
	c, err := NewCorpus("")
	require.NoError(t, err)
	// A second initialization can add or remove immutable definitions.
	require.NoError(t, c.Initialize(ch, nil))
	check(t, c.CoverageMaps(), false)
	require.NoError(t, c.Initialize(ch, defs))
	check(t, c.CoverageMaps(), true)
	require.NoError(t, c.Initialize(ch, nil))
	check(t, c.CoverageMaps(), false)

	shared, err := coverage.NewRuntimeBytecodeResolver(defs)
	require.NoError(t, err)
	require.NoError(t, c.InitializeWithRuntimeBytecodeResolver(ch, defs, shared))
	require.Same(t, shared, c.runtimeBytecodeResolver)
	check(t, c.CoverageMaps(), true)
}
