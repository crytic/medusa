package mcpserver

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/crytic/medusa-geth/accounts/abi"
	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa-geth/core"
	"github.com/crytic/medusa-geth/core/vm"
	"github.com/crytic/medusa/chain/types"
	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/fuzzing/contracts"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const samplingABI = `[
	{"type":"function","name":"choose","inputs":[{"type":"bool"}],"outputs":[{"type":"uint256"}]},
	{"type":"function","name":"fail"},
	{"type":"function","name":"off"},
	{"type":"function","name":"get","stateMutability":"view"},
	{"type":"function","name":"set","inputs":[{"type":"uint8"}]},
	{"type":"function","name":"set","inputs":[{"type":"uint256"}]},
	{"type":"function","name":"f"},
	{"type":"function","name":"g"},
	{"type":"function","name":"h"},
	{"type":"error","name":"Refused"}
]`

func sampleCall(target contracts.DeployedContractMethod, data []byte, err error) *calls.CallSequenceElement {
	return &calls.CallSequenceElement{
		Contract: target.Contract,
		Call: &calls.CallMessage{
			To: &target.Address, DataAbiValues: &calls.CallMessageDataAbiValues{Method: &target.Method},
		},
		ChainReference: &calls.CallSequenceElementChainReference{
			Block: &types.Block{MessageResults: []*types.MessageResults{nil, {
				ExecutionResult: &core.ExecutionResult{ReturnData: data, Err: err},
			}}},
			TransactionIndex: 1,
		},
	}
}

func samplingClient(t *testing.T, c *campaign) (*sampler, func(sampleArgs) sampleResult, *mcp.ClientSession) {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	s := registerSampling(server, c)
	client := testCampaignClient(t, server)
	call := func(args sampleArgs) sampleResult {
		t.Helper()
		result, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: "sample", Arguments: args})
		require.NoError(t, err)
		require.False(t, result.IsError, "%v", result.Content)
		data, err := json.Marshal(result.StructuredContent)
		require.NoError(t, err)
		require.JSONEq(t, string(data), result.Content[0].(*mcp.TextContent).Text)
		var got sampleResult
		require.NoError(t, json.Unmarshal(data, &got))
		return got
	}
	return s, call, client
}

func TestSamplingTool(t *testing.T) {
	c := testCampaign(t, samplingABI)
	s, call, client := samplingClient(t, c)
	require.Equal(t, []sampleSummary{}, s.snapshot())
	workers := c.f.Config().Fuzzing.Workers
	want := sampleResult{Enabled: true, Workers: workers, Contract: "Counter", Function: "choose(bool)"}
	require.Equal(t, want, call(sampleArgs{Function: "choose"}))
	require.Equal(t, []sampleSummary{{Contract: want.Contract, Function: want.Function, RecentReverts: []string{}}}, s.snapshot())

	target, err := c.resolve("", "choose", false)
	require.NoError(t, err)
	first := sampleCall(target, common.LeftPadBytes([]byte{11}, 32), nil)
	second := sampleCall(target, common.LeftPadBytes([]byte{3}, 32), nil)
	s.observe(calls.CallSequence{first})
	s.observe(calls.CallSequence{first, second})
	require.Equal(t, want, call(sampleArgs{Contract: "Counter", Function: "choose(bool)"}))
	require.Equal(t, "set(uint8)", call(sampleArgs{Function: "set(uint8)"}).Function)
	for _, name := range []string{"fail", "get", "off()", "set(uint256)", "f", "g"} {
		call(sampleArgs{Function: name})
	}
	before := s.snapshot()
	require.Len(t, before, maxSampleFunctions)
	require.Equal(t, uint64(2), before[0].Calls)
	require.Equal(t, uint64(2), before[0].Returns)
	require.Equal(t, &sampleRange{Min: "3", Max: "11"}, before[0].ReturnRange)
	require.Equal(t, want, call(sampleArgs{Function: "choose"}))

	for _, args := range []any{
		map[string]any{}, map[string]any{"function": 42}, map[string]any{"function": "off", "extra": true},
		sampleArgs{Function: "unknown"}, sampleArgs{Function: "set"}, sampleArgs{Function: "off", Contract: "Counter"},
		sampleArgs{Function: "choose", Contract: "Missing"}, sampleArgs{Function: "h"},
	} {
		result, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: "sample", Arguments: args})
		require.NoError(t, err)
		require.True(t, result.IsError, "%v", args)
	}
	require.Equal(t, before, s.snapshot())

	// A worker that captured the previous list can finish after off and re-enable.
	stale := s.entries()[0]
	for range 2 {
		require.Equal(t, sampleResult{Workers: workers}, call(sampleArgs{Function: "off"}))
		s.observe(calls.CallSequence{first})
		require.Equal(t, []sampleSummary{}, s.snapshot())
	}
	require.Equal(t, want, call(sampleArgs{Function: "choose"}))
	stale.record(first.ChainReference.MessageResults().ExecutionResult)
	require.Zero(t, s.snapshot()[0].Calls)
	// Successful scalar observations should retain only fixed-size range values.
	seq := calls.CallSequence{first}
	require.Zero(t, testing.AllocsPerRun(100, func() { s.observe(seq) }))
	require.Equal(t, &sampleRange{"11", "11"}, s.snapshot()[0].ReturnRange)
}

func TestSamplingScalarRanges(t *testing.T) {
	t.Parallel()
	high := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))
	low := new(big.Int).Neg(new(big.Int).Lsh(big.NewInt(1), 255))
	a, b := common.HexToAddress("0x1234"), common.HexToAddress("0x5678")
	for _, tc := range []struct {
		typ    string
		values []any
		want   sampleRange
	}{
		{"uint256", []any{big.NewInt(12), high, big.NewInt(0)}, sampleRange{"0", high.String()}},
		{"int256", []any{big.NewInt(11), low, big.NewInt(-1)}, sampleRange{low.String(), "11"}},
		{"int8", []any{int8(-7), int8(-1), int8(-3)}, sampleRange{"-7", "-1"}},
		{"bool", []any{false, true, false}, sampleRange{"false", "true"}},
		{"address", []any{b, a}, sampleRange{a.Hex(), b.Hex()}},
	} {
		t.Run(tc.typ, func(t *testing.T) {
			typ, err := abi.NewType(tc.typ, "", nil)
			require.NoError(t, err)
			e := &sampledFunction{}
			e.target.Method.Outputs = abi.Arguments{{Type: typ}}
			for _, value := range tc.values {
				data, err := e.target.Method.Outputs.Pack(value)
				require.NoError(t, err)
				e.record(&core.ExecutionResult{ReturnData: data})
				clear(data)
			}
			require.True(t, e.hasRange)
			require.Equal(t, tc.want.Min, sampleValue(typ.T, e.low))
			require.Equal(t, tc.want.Max, sampleValue(typ.T, e.high))
			require.Equal(t, uint64(len(tc.values)), e.returns)
		})
	}

	// Noncanonical padding, compound and incomplete outputs count as successes
	// without a range. Never follow dynamic offsets from worker return data.
	for _, name := range []string{"uint8", "int8", "bool", "address", "uint256[]", "bytes32"} {
		typ, err := abi.NewType(name, "", nil)
		require.NoError(t, err)
		e := &sampledFunction{}
		e.target.Method.Outputs = abi.Arguments{{Type: typ}}
		e.record(&core.ExecutionResult{ReturnData: bytes.Repeat([]byte{2}, 32)})
		e.record(&core.ExecutionResult{ReturnData: []byte{3}})
		require.False(t, e.hasRange)
		require.Equal(t, uint64(2), e.returns)
	}
}

func TestSamplingReverts(t *testing.T) {
	c := testCampaign(t, samplingABI)
	s, call, _ := samplingClient(t, c)
	call(sampleArgs{Function: "choose"})
	target, err := c.resolve("", "choose", false)
	require.NoError(t, err)
	typ, err := abi.NewType("string", "", nil)
	require.NoError(t, err)
	revert := func(reason string) {
		data, err := (abi.Arguments{{Type: typ}}).Pack(reason)
		require.NoError(t, err)
		data = append(common.FromHex("08c379a0"), data...)
		s.observe(calls.CallSequence{sampleCall(target, data, fmt.Errorf("wrapped: %w", vm.ErrExecutionReverted))})
	}
	for i := range 7 {
		revert(fmt.Sprint(i))
	}
	s.observe(calls.CallSequence{sampleCall(target, make([]byte, 32), vm.ErrOutOfGas)})
	row := s.snapshot()[0]
	require.Equal(t, []string{"6", "5", "4", "3", "2"}, row.RecentReverts)
	require.Equal(t, uint64(8), row.Calls)
	require.Equal(t, uint64(7), row.Reverts)
	require.Zero(t, row.Returns)
	require.Nil(t, row.ReturnRange)

	row.RecentReverts[0] = "changed snapshot"
	require.Equal(t, "6", s.snapshot()[0].RecentReverts[0])
	revert(strings.Repeat("€", 100))
	summary := s.snapshot()[0].RecentReverts[0]
	require.True(t, utf8.ValidString(summary))
	require.Equal(t, strings.Repeat("€", maxSampleReason/3), summary)
	contract := &target.Contract.CompiledContract().Abi
	require.Equal(t, "Refused()", sampleReason(contract, contract.Errors["Refused"].ID.Bytes()[:4]))
	require.Equal(t, "revert 0x08080808", sampleReason(contract, bytes.Repeat([]byte{8}, 8192)))
	require.Equal(t, "execution reverted", sampleReason(contract, nil))
}

func TestSamplingFilters(t *testing.T) {
	c := testCampaign(t, samplingABI)
	s, call, _ := samplingClient(t, c)
	target, err := c.resolve("", "set(uint8)", false)
	require.NoError(t, err)
	seq := calls.CallSequence{sampleCall(target, nil, nil)}
	require.Zero(t, testing.AllocsPerRun(100, func() { s.observe(seq) }))
	call(sampleArgs{Function: target.Method.Sig})
	other, err := c.resolve("", "set(uint256)", false)
	require.NoError(t, err)
	s.observe(calls.CallSequence{sampleCall(other, nil, nil)})
	other = target
	other.Address[0]++
	s.observe(calls.CallSequence{sampleCall(other, nil, nil)})

	s.observe(nil)
	s.observe(calls.CallSequence{nil})
	last := seq[0]
	ref := last.ChainReference
	for _, index := range []int{-1, 0, 2} {
		ref.TransactionIndex = index
		s.observe(seq)
	}
	ref.TransactionIndex = 1
	ref.Block.MessageResults[1].ExecutionResult = nil
	s.observe(seq)
	ref.Block = nil
	s.observe(seq)
	last.ChainReference = nil
	s.observe(seq)
	last.Call = nil
	s.observe(seq)
	require.Zero(t, s.snapshot()[0].Calls)

	// A raw corpus message may have no attached ABI values.
	last = sampleCall(target, nil, nil)
	last.Call.DataAbiValues = nil
	s.observe(calls.CallSequence{last})
	require.Zero(t, s.snapshot()[0].Calls)
	last.Call.Data = target.Method.ID
	s.observe(calls.CallSequence{last})
	row := s.snapshot()[0]
	require.Equal(t, uint64(1), row.Calls)
	require.Equal(t, uint64(1), row.Returns)
	require.Nil(t, row.ReturnRange)
}

func TestSamplingConcurrent(t *testing.T) {
	c := testCampaign(t, samplingABI)
	s, call, _ := samplingClient(t, c)
	target, err := c.resolve("", "choose", false)
	require.NoError(t, err)
	call(sampleArgs{Function: "choose"})
	var wg sync.WaitGroup
	const workers = 4
	// Recreate the workers while retaining one campaign observer.
	for round := 1; round <= 2; round++ {
		for i := range workers {
			wg.Go(func() {
				seq := calls.CallSequence{sampleCall(target, common.LeftPadBytes([]byte{byte(i)}, 32), nil)}
				for range 100 {
					s.observe(seq)
					row := s.snapshot()[0]
					assert.Equal(t, row.Calls, row.Returns)
				}
			})
		}
		wg.Wait()
		row := s.snapshot()[0]
		require.Equal(t, uint64(workers*100*round), row.Calls)
		require.Equal(t, &sampleRange{"0", "3"}, row.ReturnRange)
	}

	// While workers are active, exercise publication and removal through the SDK.
	stop := make(chan struct{})
	defer func() {
		close(stop)
		wg.Wait()
	}()
	for range workers {
		wg.Go(func() {
			seq := calls.CallSequence{sampleCall(target, nil, vm.ErrExecutionReverted)}
			for {
				select {
				case <-stop:
					return
				default:
					s.observe(seq)
					for _, row := range s.snapshot() {
						assert.Equal(t, row.Calls, row.Returns+row.Reverts)
						assert.LessOrEqual(t, len(row.RecentReverts), maxSampleReverts)
					}
				}
			}
		})
	}
	for range 4 {
		call(sampleArgs{Function: "fail"})
		call(sampleArgs{Function: "off"})
		require.Equal(t, []sampleSummary{}, s.snapshot())
		call(sampleArgs{Function: "choose"})
	}
}
