package types

import (
	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa-geth/core/state"
	"github.com/crytic/medusa-geth/core/tracing"
	"github.com/crytic/medusa-geth/core/types"
	"github.com/crytic/medusa-geth/core/vm"
	"github.com/crytic/medusa-geth/params"
	"github.com/holiman/uint256"
)

var _ MedusaStateDB = (*state.StateDB)(nil)
var _ MedusaStateDB = (*state.ForkStateDb)(nil)

// MedusaStateDB provides an interface that supersedes the stateDB interface exposed by geth. All of these functions are
// implemented by the vanilla geth statedb.
// This interface allows the TestChain to use a forked statedb and native geth statedb interoperably.
type MedusaStateDB interface {
	vm.StateDB
	IntermediateRoot(params.Rules) common.Hash
	Logs() []*types.Log
	GetLogs(common.Hash, uint64, common.Hash, uint64) []*types.Log
	TxIndex() int
	SetBalance(common.Address, *uint256.Int, tracing.BalanceChangeReason)
	Commit(params.Rules, uint64) (common.Hash, error)
	Error() error
}
