package fuzzing

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/crytic/medusa-geth/accounts/abi"
	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa/fuzzing/calls"
	fuzzerTypes "github.com/crytic/medusa/fuzzing/contracts"
	"github.com/crytic/medusa/fuzzing/valuegeneration"
	"github.com/crytic/medusa/utils"
)

// CallInput describes one call of a call sequence to preview on a running campaign. The fuzzer resolves addresses, encodes
// arguments and fills in gas and nonces.
type CallInput struct {
	// Contract is the name of a deployed contract, or its address if several contracts with that name are deployed.
	Contract string `json:"contract"`

	// Method is the name of the method to call, or its full signature if the name is overloaded.
	Method string `json:"method"`

	// Arguments are the arguments in ABI order. Integers of any size are decimal or 0x-prefixed strings,
	// addresses and bytes are hex strings, arrays are []any and structs are map[string]any
	// keyed by field name, as when decoding a JSON array of arguments.
	// JSON and Go integers are accepted too. Strings must be valid UTF-8 for JSON replay.
	// An address can also be "DeployedContract:<name>" to refer to a deployed contract.
	Arguments []any `json:"arguments,omitempty"`

	// Sender is the address which makes the call. If empty, the first configured sender is used.
	Sender string `json:"sender,omitempty"`

	// Value is the amount of wei to send with the call, as a decimal or 0x-prefixed string. If empty, none is sent.
	Value string `json:"value,omitempty"`

	// BlockNumberDelay is the requested block advance. It is capped by the timestamp advance as in corpus replay.
	BlockNumberDelay uint64 `json:"blockNumberDelay,omitempty"`

	// BlockTimestampDelay is the number of seconds to advance the block timestamp by before the call.
	BlockTimestampDelay uint64 `json:"blockTimestampDelay,omitempty"`
}

// UnmarshalJSON preserves the exact spelling of integer arguments, including those
// nested in arrays or structs. Decoding through float64 could silently round a fraction.
func (input *CallInput) UnmarshalJSON(data []byte) error {
	// encoding/json would replace malformed bytes before normalizeArgument
	// could detect them, silently changing the calldata being previewed.
	if !utf8.Valid(data) {
		return errors.New("call input must be valid UTF-8")
	}
	type plain CallInput
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	return decoder.Decode((*plain)(input))
}

// buildElement builds the call sequence element described by the provided input.
func (s *sequenceSession) buildElement(f *Fuzzer, input CallInput) (*calls.CallSequenceElement, error) {
	// Resolve the contract, then the method within it.
	address, contract, err := s.resolveContract(input.Contract)
	if err != nil {
		return nil, err
	}
	method, err := resolveMethod(contract, input.Method)
	if err != nil {
		return nil, err
	}

	if len(input.Arguments) != len(method.Inputs) {
		return nil, fmt.Errorf("%s expects %d arguments, got %d", method.Sig, len(method.Inputs), len(input.Arguments))
	}
	normalized := make([]any, len(input.Arguments))
	for i, arg := range input.Arguments {
		normalized[i], err = s.normalizeArgument(&method.Inputs[i].Type, arg)
		if err != nil {
			return nil, fmt.Errorf("%s argument %d: %w", method.Sig, i+1, err)
		}
	}
	arguments, err := valuegeneration.DecodeJSONArgumentsFromSlice(method.Inputs, normalized, nil)
	if err != nil {
		return nil, fmt.Errorf("invalid arguments for %s.%s: %w", contract.Name(), method.Sig, err)
	}

	var sender common.Address
	switch {
	case input.Sender != "":
		sender, err = sequenceAddress(input.Sender)
		if err != nil {
			return nil, fmt.Errorf("invalid sender: %w", err)
		}
	case len(f.senders) == 0:
		return nil, errors.New("no sender provided or configured")
	default:
		sender = f.senders[0]
	}
	value := new(big.Int)
	if input.Value != "" {
		value, err = sequenceInteger(input.Value, 256, false)
		if err != nil {
			return nil, fmt.Errorf("invalid value: %w", err)
		}
	}
	if value.Sign() > 0 && !method.IsPayable() {
		return nil, fmt.Errorf("%s.%s is not payable", contract.Name(), method.Sig)
	}
	abiData := &calls.CallMessageDataAbiValues{Method: method, InputValues: arguments}
	data, err := abiData.Pack()
	if err != nil {
		return nil, err
	}
	message := calls.NewCallMessage(sender, &address, 0, value, f.config.Fuzzing.TransactionGasLimit, nil, nil, nil, data)
	message.DataAbiValues = abiData
	if f.config.Fuzzing.TestChainConfig.SkipAccountChecks {
		message.SkipFromEOACheck = true
		message.SkipNonceChecks = true
	}
	return calls.NewCallSequenceElement(contract, message, input.BlockNumberDelay, input.BlockTimestampDelay), nil
}

// normalizeArgument validates addresses and integer widths before the JSON decoder can
// truncate them. Walk the ABI shape so a number cannot silently become a string argument.
func (s *sequenceSession) normalizeArgument(typ *abi.Type, value any) (any, error) {
	switch typ.T {
	case abi.StringTy:
		text, ok := value.(string)
		if !ok || !utf8.ValidString(text) {
			return nil, errors.New("expected a valid UTF-8 string for JSON replay")
		}
		return text, nil
	case abi.AddressTy:
		text, ok := value.(string)
		if !ok {
			return nil, errors.New("expected an address")
		}
		if name, found := strings.CutPrefix(text, "DeployedContract:"); found {
			address, _, err := s.resolveContract(name)
			return address.Hex(), err
		}
		address, err := sequenceAddress(text)
		return address.Hex(), err
	case abi.IntTy, abi.UintTy:
		var text string
		switch x := value.(type) {
		case float64:
			if x != math.Trunc(x) || math.Abs(x) >= 1<<53 {
				return nil, errors.New("expected an exact integer, use a string for large integers")
			}
			text = strconv.FormatInt(int64(x), 10)
		case string, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, json.Number:
			text = fmt.Sprint(x)
		default:
			return nil, errors.New("expected an integer or integer string")
		}
		n, err := sequenceInteger(text, typ.Size, typ.T == abi.IntTy)
		if err != nil {
			return nil, err
		}
		return n.String(), nil
	case abi.ArrayTy, abi.SliceTy:
		items, ok := value.([]any)
		if !ok {
			return nil, errors.New("expected an array")
		}
		result := make([]any, len(items))
		for i, item := range items {
			element, err := s.normalizeArgument(typ.Elem, item)
			if err != nil {
				return nil, fmt.Errorf("element %d: %w", i, err)
			}
			result[i] = element
		}
		return result, nil
	case abi.TupleTy:
		fields, ok := value.(map[string]any)
		if !ok || len(fields) != len(typ.TupleElems) {
			return nil, fmt.Errorf("expected an object with fields %v", typ.TupleRawNames)
		}
		result := make(map[string]any, len(fields))
		for i, name := range typ.TupleRawNames {
			item, err := s.normalizeArgument(typ.TupleElems[i], fields[name])
			if err != nil {
				return nil, fmt.Errorf("field %s: %w", name, err)
			}
			result[name] = item
		}
		return result, nil
	default:
		return value, nil
	}
}

// sequenceInteger accepts decimal strings (including leading zeroes) and prefixed hex.
func sequenceInteger(text string, bits int, signed bool) (*big.Int, error) {
	base := 10
	digits := text
	if signed {
		digits = strings.TrimPrefix(text, "-")
	}
	if strings.HasPrefix(digits, "0x") || strings.HasPrefix(digits, "0X") {
		digits = digits[2:]
		base = 16
	}
	n, ok := new(big.Int).SetString(digits, base)
	if !ok || strings.HasPrefix(digits, "+") || strings.HasPrefix(digits, "-") {
		return nil, fmt.Errorf("invalid decimal or hexadecimal integer %q", text)
	}
	if signed {
		if strings.HasPrefix(text, "-") {
			n.Neg(n)
		}
		// For negative integers count the bits below the sign extension.
		magnitude := n
		if n.Sign() < 0 {
			magnitude = new(big.Int).Not(n)
		}
		if magnitude.BitLen() >= bits {
			return nil, fmt.Errorf("%q does not fit int%d", text, bits)
		}
	} else if n.BitLen() > bits {
		return nil, fmt.Errorf("%q does not fit uint%d", text, bits)
	}
	return n, nil
}

func sequenceAddress(text string) (common.Address, error) {
	digits := text
	if strings.HasPrefix(text, "0x") || strings.HasPrefix(text, "0X") {
		digits = text[2:]
	}
	if len(digits) == 0 || len(digits) > 2*common.AddressLength || strings.HasPrefix(digits, "0x") {
		return common.Address{}, fmt.Errorf("invalid address length for %q", text)
	}
	return utils.HexStringToAddress(digits)
}

// resolveContract resolves a contract name or address to a deployed contract.
// Returns the address and definition of the contract, or an error if it is not deployed or the name is ambiguous.
func (s *sequenceSession) resolveContract(nameOrAddress string) (common.Address, *fuzzerTypes.Contract, error) {
	// An address refers to the contract deployed there.
	if strings.HasPrefix(nameOrAddress, "0x") || strings.HasPrefix(nameOrAddress, "0X") || common.IsHexAddress(nameOrAddress) {
		address, err := sequenceAddress(nameOrAddress)
		if err != nil {
			return common.Address{}, nil, fmt.Errorf("invalid contract address %q: %w", nameOrAddress, err)
		}
		contract, deployed := s.deployedContracts[address]
		if !deployed {
			return common.Address{}, nil, fmt.Errorf("no known contract is deployed at %s", address.Hex())
		}
		return address, contract, nil
	}

	// A name refers to the one contract deployed with that name.
	addresses := make([]common.Address, 0, 1)
	for address, contract := range s.deployedContracts {
		if contract.Name() == nameOrAddress {
			addresses = append(addresses, address)
		}
	}
	switch len(addresses) {
	case 0:
		names := make([]string, 0, len(s.deployedContracts))
		for _, contract := range s.deployedContracts {
			names = append(names, contract.Name())
		}
		slices.Sort(names)
		return common.Address{}, nil, fmt.Errorf("no contract named %q is deployed; deployed contracts: %s", nameOrAddress, strings.Join(slices.Compact(names), ", "))
	case 1:
		return addresses[0], s.deployedContracts[addresses[0]], nil
	default:
		return common.Address{}, nil, fmt.Errorf("%d contracts named %q are deployed; use the address of the one to call", len(addresses), nameOrAddress)
	}
}

// resolveMethod resolves a method name or signature to a method of the provided contract.
// Returns the method, or an error if the contract has no such method or the name is overloaded.
func resolveMethod(contract *fuzzerTypes.Contract, nameOrSignature string) (*abi.Method, error) {
	matches := make([]*abi.Method, 0, 1)
	for _, method := range contract.CompiledContract().Abi.Methods {
		if method.Sig == nameOrSignature {
			return &method, nil
		}
		if method.RawName == nameOrSignature {
			matches = append(matches, &method)
		}
	}
	switch len(matches) {
	case 0:
		return nil, fmt.Errorf("contract %s has no method %q", contract.Name(), nameOrSignature)
	case 1:
		return matches[0], nil
	default:
		signatures := make([]string, len(matches))
		for i, method := range matches {
			signatures[i] = method.Sig
		}
		slices.Sort(signatures)
		return nil, fmt.Errorf("method %q of contract %s is overloaded; use one of: %s", nameOrSignature, contract.Name(), strings.Join(signatures, ", "))
	}
}
