package mcpserver

import (
	"bytes"
	"encoding/json"
	"maps"

	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa/fuzzing/calls"
)

// The native decoder keeps unbound ABI values private. Read those fields
// separately so we can validate exact arguments before any narrowing or
// selector lookup. Pointers distinguish missing fields from valid zeroes.
type seedFields struct {
	BlockNumberDelay    *uint64 `json:"blockNumberDelay"`
	BlockTimestampDelay *uint64 `json:"blockTimestampDelay"`
	Call                struct {
		From             *common.Address `json:"from"`
		Nonce            *uint64         `json:"nonce"`
		SkipNonceChecks  *bool
		SkipFromEOACheck *bool
		Data             struct {
			Signature string `json:"methodSignature"`
			Args      []any  `json:"inputValues"`
		} `json:"dataAbiValues"`
	} `json:"call"`
}

// decodeSeed admits only complete native calls the campaign can generate.
// Neither replay nor a live worker is needed to bind a mutation seed.
func (r *reloadTool) decodeSeed(data []byte) calls.CallSequence {
	cfg := r.campaign.f.Config().Fuzzing
	d := json.NewDecoder(bytes.NewReader(data))
	start, err := d.Token()
	if err != nil || start != json.Delim('[') || !json.Valid(data) {
		return nil
	}
	var seq calls.CallSequence
	var budget argumentBudget
	nonces := maps.Clone(r.nonces)
	for d.More() {
		if len(seq) >= min(32, cfg.CallSequenceLength) {
			return nil
		}
		var raw json.RawMessage
		var fields seedFields
		var elem calls.CallSequenceElement
		if d.Decode(&raw) != nil || json.Unmarshal(raw, &fields) != nil || json.Unmarshal(raw, &elem) != nil {
			return nil
		}
		msg := elem.Call
		skip := cfg.TestChainConfig.SkipAccountChecks
		if msg == nil || msg.To == nil || msg.DataAbiValues == nil || fields.Call.Data.Args == nil ||
			fields.Call.From == nil || fields.Call.Nonce == nil || len(msg.AccessList) != 0 ||
			fields.Call.SkipNonceChecks == nil || fields.Call.SkipFromEOACheck == nil ||
			msg.SkipNonceChecks != skip || msg.SkipFromEOACheck != skip ||
			msg.GasLimit != cfg.TransactionGasLimit || msg.GasPrice == nil || !msg.GasPrice.IsUint64() || msg.GasPrice.Uint64() != 1 ||
			msg.GasFeeCap == nil || msg.GasFeeCap.Sign() != 0 || msg.GasTipCap == nil || msg.GasTipCap.Sign() != 0 ||
			msg.Value == nil || !msg.Value.IsUint64() ||
			fields.BlockNumberDelay == nil || fields.BlockTimestampDelay == nil ||
			elem.BlockNumberDelay > cfg.MaxBlockNumberDelay || elem.BlockTimestampDelay > cfg.MaxBlockTimestampDelay ||
			elem.BlockNumberDelay > elem.BlockTimestampDelay {
			return nil
		}
		// The pruner executes a clone directly, without the worker's nonce refresh.
		if next, ok := nonces[msg.From]; !ok || msg.Nonce != next {
			return nil
		}
		nonces[msg.From]++

		var name string
		for target := range r.campaign.targets {
			if r.campaign.addresses[target] == *msg.To {
				if name != "" {
					return nil
				}
				name = target
			}
		}
		if name == "" {
			return nil
		}
		abi := fields.Call.Data
		target, err := r.campaign.resolve(name, abi.Signature, true)
		if err != nil || target.Method.Sig != abi.Signature || msg.Value.Sign() != 0 && !target.Method.IsPayable() {
			return nil
		}
		budget.packed += 4
		args, err := budget.decode(target.Method.Inputs, abi.Args, nil, false)
		if err != nil || budget.packed > maxPackedInput {
			return nil
		}
		elem.Contract = target.Contract
		msg.DataAbiValues = &calls.CallMessageDataAbiValues{Method: &target.Method, InputValues: args}
		packed, err := msg.DataAbiValues.Pack()
		if err != nil || !bytes.Equal(packed, msg.Data) || checkCallGas(packed, msg.GasLimit, msg.Value.Sign() != 0) != nil {
			return nil
		}
		seq = append(seq, &elem)
	}
	if _, err := seq.Clone(); err != nil {
		return nil
	}
	return seq
}
