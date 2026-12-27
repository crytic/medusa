package executiontracer

import (
	"testing"

	"github.com/crytic/medusa-geth/common"
	coretypes "github.com/crytic/medusa-geth/core/types"
	"github.com/crytic/medusa/chain"
	"github.com/crytic/medusa/fuzzing/config"
	"github.com/stretchr/testify/require"
)

// TestExecutionTraceLabelHistory captures new labels through the end of each transaction.
func TestExecutionTraceLabelHistory(t *testing.T) {
	t.Parallel()
	labels := make(map[common.Address]string)
	address := common.Address{1}
	tracer := NewExecutionTracer(nil, &chain.TestChain{Labels: labels}, config.Verbose)
	defer tracer.Close()
	tx := coretypes.NewTx(&coretypes.LegacyTx{})
	tracer.OnTxStart(nil, tx, common.Address{})
	labels[address] = "during"
	tracer.OnTxEnd(&coretypes.Receipt{TxHash: tx.Hash()}, nil)
	labels[address] = "later"
	require.Equal(t, "during", tracer.GetTrace(tx.Hash()).labels[address])
}
