package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/crytic/medusa-geth/accounts/abi"
	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa-geth/core"
	"github.com/crytic/medusa-geth/core/vm"
	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/fuzzing/contracts"
	"github.com/holiman/uint256"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	maxSampleFunctions = 8
	maxSampleReverts   = 5
	maxSampleReason    = 256
)

type sampleArgs struct {
	Contract string `json:"contract,omitempty" jsonschema:"Configured target name to disambiguate functions"`
	Function string `json:"function" jsonschema:"Canonical signature or unambiguous name. Use off without a contract to clear all samples."`
}

type sampleResult struct {
	Enabled  bool   `json:"enabled"`
	Workers  int    `json:"workers" jsonschema:"Configured worker count"`
	Contract string `json:"contract,omitempty"`
	Function string `json:"function,omitempty"`
}

type sampleSummary struct {
	Contract      string       `json:"contract"`
	Function      string       `json:"function" jsonschema:"Canonical ABI method signature"`
	Calls         uint64       `json:"calls" jsonschema:"Completed top-level campaign calls since sampling began"`
	Returns       uint64       `json:"returns" jsonschema:"Successful calls, including false and empty returns"`
	Reverts       uint64       `json:"reverts" jsonschema:"Calls that reverted in the EVM"`
	ReturnRange   *sampleRange `json:"returnRange,omitempty" jsonschema:"Observed range of a single integer, boolean or address output"`
	RecentReverts []string     `json:"recentReverts" jsonschema:"Up to five recent revert reasons, newest first"`
}

type sampleRange struct {
	Min string `json:"min"`
	Max string `json:"max"`
}

// Controls publish an immutable list. Clearing detaches even an in-flight
// worker's entry, so it cannot update a later sample of the same function.
type sampler struct {
	mu     sync.Mutex
	active atomic.Pointer[[]*sampledFunction]
}

type sampledFunction struct {
	target contracts.DeployedContractMethod

	mu                      sync.Mutex
	calls, returns, reverts uint64
	recent                  [maxSampleReverts]string
	hasRange                bool
	low, high               uint256.Int
}

func registerSampling(server *mcp.Server, c *campaign) *sampler {
	s := &sampler{}
	workers := c.f.Config().Fuzzing.Workers
	mcp.AddTool(server, &mcp.Tool{
		Name:        "sample",
		Description: "Observe up to eight functions in status.samples without making calls. Selecting a function again preserves counts. Use off to clear all samples.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false), IdempotentHint: true, OpenWorldHint: new(false)},
	}, func(_ context.Context, _ *mcp.CallToolRequest, args sampleArgs) (*mcp.CallToolResult, sampleResult, error) {
		result := sampleResult{Workers: workers}
		s.mu.Lock()
		defer s.mu.Unlock()

		if args.Function == "off" {
			if args.Contract != "" {
				return nil, result, errors.New("omit contract to stop sampling all functions")
			}
			s.active.Store(nil)
			return nil, result, nil
		}

		target, err := c.resolve(args.Contract, args.Function, false)
		if err != nil {
			return nil, result, err
		}
		result.Enabled = true
		result.Contract = target.Contract.Name()
		result.Function = target.Method.Sig
		entries := s.entries()
		for _, entry := range entries {
			if entry.target.Address == target.Address && entry.target.Method.Sig == target.Method.Sig {
				return nil, result, nil
			}
		}
		if len(entries) >= maxSampleFunctions {
			return nil, sampleResult{}, fmt.Errorf("already sampling %d functions, use off to clear them", maxSampleFunctions)
		}
		next := append(slices.Clone(entries), &sampledFunction{target: target})
		s.active.Store(&next)
		return nil, result, nil
	})
	return s
}

func (s *sampler) entries() []*sampledFunction {
	if entries := s.active.Load(); entries != nil {
		return *entries
	}
	return nil
}

func (s *sampler) observe(seq calls.CallSequence) {
	entries := s.entries()
	if len(entries) == 0 || len(seq) == 0 {
		return
	}
	// The hook receives the entire prefix after each call.
	last := seq[len(seq)-1]
	if last == nil || last.Contract == nil || last.Contract.CompiledContract() == nil || last.Call == nil || last.Call.To == nil {
		return
	}
	ref := last.ChainReference
	if ref == nil || ref.Block == nil || ref.TransactionIndex < 0 || ref.TransactionIndex >= len(ref.Block.MessageResults) {
		return
	}
	mr := ref.MessageResults()
	if mr == nil || mr.ExecutionResult == nil {
		return
	}
	method, err := last.Method()
	if err != nil || method == nil {
		return
	}
	for _, entry := range entries {
		if entry.target.Address == *last.Call.To && entry.target.Method.Sig == method.Sig {
			entry.record(mr.ExecutionResult)
			return
		}
	}
}

func (e *sampledFunction) record(result *core.ExecutionResult) {
	var reason string
	if errors.Is(result.Err, vm.ErrExecutionReverted) {
		reason = sampleReason(&e.target.Contract.CompiledContract().Abi, result.ReturnData)
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	e.calls++
	if result.Err == nil {
		e.returns++
		if outputs := e.target.Method.Outputs; len(outputs) == 1 && len(result.ReturnData) == 32 {
			e.include(&outputs[0].Type, result.ReturnData)
		}
	} else if reason != "" {
		e.reverts++
		copy(e.recent[1:], e.recent[:])
		e.recent[0] = reason
	}
}

// Only fixed-width, ordered scalar outputs are comparable. Keep the ABI
// words by value and format them only when status is requested.
func (e *sampledFunction) include(t *abi.Type, data []byte) {
	var x uint256.Int
	x.SetBytes32(data)
	switch t.T {
	case abi.UintTy:
		if x.BitLen() > t.Size {
			return
		}
	case abi.IntTy:
		// A narrow signed integer must be sign-extended through the entire word.
		signByte := uint256.NewInt(uint64(t.Size/8 - 1))
		if !new(uint256.Int).ExtendSign(&x, signByte).Eq(&x) {
			return
		}
	case abi.BoolTy:
		if x.BitLen() > 1 {
			return
		}
	case abi.AddressTy:
		if x.BitLen() > 160 {
			return
		}
	default:
		return
	}
	less := func(a, b *uint256.Int) bool {
		if t.T == abi.IntTy {
			return a.Slt(b)
		}
		return a.Lt(b)
	}
	if !e.hasRange || less(&x, &e.low) {
		e.low = x
	}
	if !e.hasRange || less(&e.high, &x) {
		e.high = x
	}
	e.hasRange = true
}

func sampleValue(kind byte, x uint256.Int) string {
	switch kind {
	case abi.BoolTy:
		return strconv.FormatBool(!x.IsZero())
	case abi.AddressTy:
		return common.Address(x.Bytes20()).Hex()
	case abi.IntTy:
		if x.Sign() < 0 {
			return "-" + x.Neg(&x).Dec()
		}
	}
	return x.Dec()
}

func sampleReason(contract *abi.ABI, data []byte) string {
	if len(data) < 4 {
		return vm.ErrExecutionReverted.Error()
	}
	var reason string
	if len(data) <= 4096 {
		reason, _ = abi.UnpackRevert(data)
	}
	if reason == "" {
		if custom, err := contract.ErrorByID([4]byte(data)); err == nil {
			reason = custom.Sig
		}
	}
	reason = strings.ToValidUTF8(reason[:min(len(reason), maxSampleReason)], "")
	if reason == "" {
		return fmt.Sprintf("revert 0x%x", data[:4])
	}
	return strings.Clone(reason)
}

func (s *sampler) snapshot() []sampleSummary {
	entries := s.entries()
	rows := make([]sampleSummary, len(entries))
	for i, e := range entries {
		e.mu.Lock()
		row := sampleSummary{
			Contract:      e.target.Contract.Name(),
			Function:      e.target.Method.Sig,
			Calls:         e.calls,
			Returns:       e.returns,
			Reverts:       e.reverts,
			RecentReverts: slices.Clone(e.recent[:min(e.reverts, maxSampleReverts)]),
		}
		hasRange, low, high := e.hasRange, e.low, e.high
		e.mu.Unlock()
		if hasRange {
			kind := e.target.Method.Outputs[0].Type.T
			row.ReturnRange = &sampleRange{Min: sampleValue(kind, low), Max: sampleValue(kind, high)}
		}
		rows[i] = row
	}
	return rows
}
