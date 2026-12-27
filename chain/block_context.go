package chain

import (
	"math/big"

	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa-geth/consensus/misc/eip4844"
	"github.com/crytic/medusa-geth/core"
	"github.com/crytic/medusa-geth/core/types"
	"github.com/crytic/medusa-geth/core/vm"
	"github.com/crytic/medusa-geth/params"
)

// newTestChainBlockContext obtains a new vm.BlockContext that is tailored to provide data from a TestChain.
func newTestChainBlockContext(testChain *TestChain, header *types.Header) vm.BlockContext {
	var slot uint64
	if header.SlotNumber != nil {
		slot = *header.SlotNumber
	}
	// Synthetic blocks carry no blob transactions. Use zero excess blob gas
	// when the header omits it, while honoring an explicitly supplied value.
	blobHeader := *header
	if blobHeader.ExcessBlobGas == nil {
		blobHeader.ExcessBlobGas = new(uint64)
	}
	var blobBaseFee *big.Int
	if testChain.chainConfig.IsCancun(header.Number, header.Time) {
		blobBaseFee = eip4844.CalcBlobFee(testChain.chainConfig, &blobHeader)
	}
	return vm.BlockContext{
		CanTransfer: core.CanTransfer,
		Transfer:    core.Transfer,
		GetHash: func(n uint64) common.Hash {
			// Obtain our block hash from this number. If an error occurs, we ignore it and simply return an empty dummy
			// hash.
			hash, _ := testChain.BlockHashFromNumber(n)
			return hash
		},
		Coinbase:         header.Coinbase,
		BlockNumber:      new(big.Int).Set(header.Number),
		Time:             header.Time,
		Difficulty:       new(big.Int).Set(header.Difficulty),
		BaseFee:          new(big.Int).Set(header.BaseFee),
		BlobBaseFee:      blobBaseFee,
		GasLimit:         header.GasLimit,
		Random:           &header.MixDigest,
		SlotNum:          slot,
		CostPerStateByte: params.CostPerStateByte,
	}
}
