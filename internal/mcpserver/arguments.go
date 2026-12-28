package mcpserver

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strings"

	"github.com/crytic/medusa-geth/accounts/abi"
	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa-geth/core"
	"github.com/crytic/medusa-geth/params"
	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/fuzzing/contracts"
	"github.com/crytic/medusa/fuzzing/valuegeneration"
	"github.com/holiman/uint256"
)

type transaction struct {
	Contract string `json:"contract,omitempty" jsonschema:"Configured target name to disambiguate functions"`
	Function string `json:"function" jsonschema:"Canonical ABI signature or unambiguous function name"`
	Args     []any  `json:"args,omitempty" jsonschema:"Positional ABI arguments. Use decimal strings for integers. Only bounded priority arguments accept null. Dynamic bytes and strings require concrete values. The 64 KiB total includes wildcard reservations."`
}

// Preserve integer literals even in nested tuple and array values. The default
// JSON decoder would round large numbers through float64 before validation.
func (tx *transaction) UnmarshalJSON(data []byte) error {
	type wire transaction
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	d.DisallowUnknownFields()
	return d.Decode((*wire)(tx))
}

type preparedCall struct {
	target contracts.DeployedContractMethod
	args   []any
}

func (c *campaign) decode(txs []transaction, priority bool) ([]preparedCall, error) {
	limit := 32
	if priority {
		limit = min(limit, c.f.Config().Fuzzing.CallSequenceLength)
	}
	if len(txs) == 0 || len(txs) > limit {
		return nil, fmt.Errorf("expected 1 to %d transactions", limit)
	}
	budget := argumentBudget{packed: 4 * len(txs)} // Function selectors.
	out := make([]preparedCall, len(txs))
	for i, tx := range txs {
		target, err := c.resolve(tx.Contract, tx.Function, priority)
		if err != nil {
			return nil, fmt.Errorf("transaction %d: %w", i, err)
		}
		before := budget.packed
		args, err := budget.decode(target.Method.Inputs, tx.Args, c.addresses, priority)
		if err == nil && priority {
			err = checkPriorityGas(target.Method, args, 4+budget.packed-before, c.f.Config().Fuzzing.TransactionGasLimit)
		}
		if err != nil {
			return nil, fmt.Errorf("transaction %d (%s): %w", i, target.Method.Sig, err)
		}
		out[i] = preparedCall{target: target, args: args}
	}
	return out, nil
}

// A worker treats an intrinsic gas failure as an execution error. Reject such
// calls before scheduling, reserving nonzero bytes for unknown argument values.
func checkPriorityGas(method abi.Method, args []any, size int, limit uint64) error {
	var data []byte
	if slices.Contains(args, nil) {
		data = bytes.Repeat([]byte{1}, size)
	} else {
		var err error
		data, err = (&calls.CallMessageDataAbiValues{Method: &method, InputValues: args}).Pack()
		if err != nil {
			return err
		}
	}
	return checkCallGas(data, limit, method.IsPayable())
}

func checkCallGas(data []byte, limit uint64, transfersValue bool) error {
	// TestChain follows the development chain from block zero. Charge distinct
	// accounts and reserve a value transfer when a worker can choose one.
	rules := params.AllDevChainProtocolChanges.Rules(new(big.Int), true, 0)
	var value uint256.Int
	if transfersValue {
		value.SetUint64(1)
	}
	_, _, err := core.CheckIntrinsicGas(data, nil, nil, common.Address{}, &common.Address{1}, &value, limit, rules, false)
	return err
}

const (
	maxPackedInput    = 64 << 10
	maxArgumentValues = 2048
)

type argumentBudget struct {
	values int
	packed int
}

func (b *argumentBudget) decode(inputs abi.Arguments, args []any, addresses map[string]common.Address, priority bool) ([]any, error) {
	if len(inputs) != len(args) {
		return nil, fmt.Errorf("expected %d arguments, got %d", len(inputs), len(args))
	}
	out := make([]any, len(args))
	for i, v := range args {
		wildcard := v == nil && priority
		value, err := b.normalize(&inputs[i].Type, v, wildcard, 1)
		if err != nil {
			return nil, fmt.Errorf("argument %d: %w", i, err)
		}
		if wildcard {
			continue
		}
		// Decode concrete positions separately so wildcards never reach the ABI
		// decoder. Packing also accounts for dynamic offsets and padding.
		single := inputs[i : i+1]
		decoded, err := valuegeneration.DecodeJSONArgumentsFromSlice(single, []any{value}, addresses)
		if err != nil {
			return nil, fmt.Errorf("invalid argument %d for %s", i, inputs[i].Type)
		}
		packed, err := single.Pack(decoded...)
		if err != nil {
			return nil, fmt.Errorf("packing argument %d: %w", i, err)
		}
		b.packed += len(packed)
		out[i] = decoded[0]
	}
	if b.packed > maxPackedInput {
		return nil, errors.New("packed inputs exceed 64 KiB")
	}
	return out, nil
}

// Validate JSON shapes before Medusa uses reflection. For wildcards, check the
// entire ABI type is supported by the worker's generator, including nested types.
func (b *argumentBudget) normalize(t *abi.Type, v any, wildcard bool, depth int) (any, error) {
	b.values++
	if depth > 16 || b.values > maxArgumentValues {
		return nil, fmt.Errorf("arguments exceed 16 levels or %d values", maxArgumentValues)
	}
	if v == nil && !wildcard {
		return nil, errors.New("null is only allowed for a whole priority argument")
	}
	if wildcard {
		// Reserve one word per scalar or container offset, plus each slice's
		// length. A worker's dictionary can supply arbitrarily long strings.
		b.packed += 32
		switch t.T {
		case abi.SliceTy:
			b.packed += 32
		case abi.BytesTy, abi.StringTy:
			return nil, fmt.Errorf("%s requires a concrete value", t)
		}
	}
	switch t.T {
	case abi.ArrayTy, abi.SliceTy:
		if wildcard {
			// Charge the largest array the default fuzzer can generate.
			// Nested wildcards can otherwise multiply the work per sequence.
			count := t.Size
			if t.T == abi.SliceTy {
				count = 100 // GenerateRandomArrayMaxSize in fuzzing/fuzzer.go
			}
			for range count {
				if _, err := b.normalize(t.Elem, nil, true, depth+1); err != nil {
					return nil, err
				}
			}
			return nil, nil
		}
		values, ok := v.([]any)
		if !ok || t.T == abi.ArrayTy && len(values) != t.Size {
			return nil, fmt.Errorf("expected %s array", t)
		}
		if len(values) > maxArgumentValues-b.values {
			return nil, fmt.Errorf("arguments exceed %d values", maxArgumentValues)
		}
		values = slices.Clone(values)
		for i, val := range values {
			item, err := b.normalize(t.Elem, val, false, depth+1)
			if err != nil {
				return nil, fmt.Errorf("element %d: %w", i, err)
			}
			values[i] = item
		}
		return values, nil
	case abi.TupleTy:
		fields, ok := v.(map[string]any)
		if !wildcard && (!ok || len(fields) != len(t.TupleElems)) {
			return nil, errors.New("expected an object matching the tuple fields")
		}
		fields = maps.Clone(fields)
		for i, elem := range t.TupleElems {
			name := t.TupleRawNames[i]
			field, err := b.normalize(elem, fields[name], wildcard, depth+1)
			if err != nil {
				return nil, fmt.Errorf("field %s: %w", name, err)
			}
			if !wildcard {
				fields[name] = field
			}
		}
		return fields, nil
	case abi.UintTy, abi.IntTy:
		if !wildcard {
			return integerArgument(t, v)
		}
	case abi.AddressTy:
		s, ok := v.(string)
		if !wildcard && (!ok || !common.IsHexAddress(s) && !strings.HasPrefix(s, "DeployedContract:")) {
			return nil, errors.New("expected a full hexadecimal address or DeployedContract:name")
		}
	case abi.BoolTy:
		if _, ok := v.(bool); !wildcard && !ok {
			return nil, errors.New("expected a boolean")
		}
	case abi.StringTy, abi.BytesTy, abi.FixedBytesTy:
		if s, ok := v.(string); !wildcard && (!ok || len(s) > 2*maxPackedInput+2) {
			return nil, errors.New("expected a bounded string or hexadecimal bytes")
		}
	default:
		return nil, fmt.Errorf("unsupported ABI type %s", t)
	}
	return v, nil
}

// Medusa parses integer strings and narrows small values to Go integer types.
// Validate first so out-of-range values cannot wrap or silently change sign.
func integerArgument(t *abi.Type, v any) (string, error) {
	s, ok := v.(string)
	if n, number := v.(json.Number); number {
		s, ok = n.String(), true
	}
	if !ok || len(s) > 258 {
		return "", fmt.Errorf("expected an integer or decimal string for %s", t)
	}
	// Leading zeroes in decimal strings must not imply octal. Also accept
	// Medusa's explicit base prefixes, such as 0x for hexadecimal.
	n, ok := new(big.Int).SetString(s, 10)
	if !ok {
		n, ok = new(big.Int).SetString(s, 0)
	}
	if !ok {
		return "", fmt.Errorf("invalid integer for %s", t)
	}
	bits := n.BitLen()
	if t.T == abi.IntTy {
		if n.Sign() < 0 {
			bits = new(big.Int).Not(n).BitLen()
		}
		bits++ // Sign bit.
	}
	if bits > t.Size || t.T == abi.UintTy && n.Sign() < 0 {
		return "", fmt.Errorf("integer out of range for %s", t)
	}
	return n.String(), nil
}
