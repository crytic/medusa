package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"strings"
	"testing"

	"github.com/crytic/medusa-geth/accounts/abi"
	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa-geth/core"
	gethtypes "github.com/crytic/medusa-geth/core/types"
	"github.com/crytic/medusa-geth/core/vm"
	"github.com/crytic/medusa/chain"
	"github.com/crytic/medusa/chain/types"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
)

const replayABI = `[
  {"type":"function","name":"set","inputs":[{"type":"uint256"}]},
  {"type":"function","name":"get","stateMutability":"view","outputs":[{"type":"uint256"}]},
  {"type":"event","name":"Changed","inputs":[{"type":"uint256"}]},
  {"type":"error","name":"InvalidCount","inputs":[]}
]`

func TestReplaySequence(t *testing.T) {
	c := testCampaign(t, replayABI)
	addr, sender := c.addresses["Counter"], c.f.SenderAddresses()[0]
	// A minimal Counter. Four-byte calls read slot zero. A nonzero argument
	// writes and logs its value. Zero reverts. No Solidity compiler is needed.
	code := common.FromHex("36600414601a57" + // get() jumps to 0x1a
		"6004358015602357" + // set(0) jumps to 0x23
		"5f555f545f5260205fa000" + // sstore(0, arg), log0(0, 32)
		"5b5f545f5260205ff3" + // return sload(0)
		"5b5f5ffd") // revert(0, 0)
	base, err := chain.NewTestChain(t.Context(), gethtypes.GenesisAlloc{
		sender: {Balance: big.NewInt(1_000_000_000)},
		addr:   {Code: code},
	}, nil)
	require.NoError(t, err)
	defer base.Close()
	base.BlockGasLimit = 100_000_000
	tool := replayTool{campaign: c, clone: func() (*chain.TestChain, error) { return base.Clone(nil) }}
	get := transaction{Function: "get"}
	set := transaction{Function: "set(uint256)", Args: []any{"9007199254740993"}}
	fail := transaction{Function: "set", Args: []any{"0"}}
	_, result, err := tool.execute(t.Context(), nil, replayArgs{Transactions: []transaction{set, get, fail, get}, Trace: true})
	require.NoError(t, err)
	require.Equal(t, new(2), result.FailedIndex)
	require.Len(t, result.Results, 3)
	write, read, failure := result.Results[0], result.Results[1], result.Results[2]
	require.True(t, write.Success)
	require.Equal(t, "Counter", write.Contract)
	require.Equal(t, "set(uint256)", write.Function)
	require.Len(t, write.Logs, 1)
	require.Equal(t, addr.Hex(), write.Logs[0].Address)
	require.True(t, read.Success)
	require.Equal(t, "get()", read.Function)
	require.Equal(t, set.Args, read.ReturnValues)
	require.Equal(t, write.Logs[0].Data, read.ReturnData)
	require.Empty(t, read.Logs)
	require.False(t, failure.Success)
	require.Equal(t, vm.ErrExecutionReverted.Error(), failure.RevertReason)
	for _, call := range result.Results {
		require.Positive(t, call.GasUsed)
		require.Len(t, call.Trace, 1)
		require.Equal(t, sender.Hex(), call.Trace[0].From)
		require.Equal(t, addr.Hex(), call.Trace[0].To)
		require.Len(t, call.Trace[0].Selector, 10)
	}

	_, fresh, err := tool.execute(t.Context(), nil, replayArgs{Transactions: []transaction{get}})
	require.NoError(t, err)
	require.Nil(t, fresh.FailedIndex)
	require.Equal(t, []any{"0"}, fresh.Results[0].ReturnValues)
	require.Nil(t, fresh.Results[0].Trace)
	require.Zero(t, base.State().GetNonce(sender))
	require.Nil(t, base.PendingBlock())

	// Exercise output schema validation and zero-valued indices over the SDK.
	server := mcp.NewServer(&mcp.Implementation{Name: "replay-test"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "execute_sequence"}, tool.execute)
	client := testCampaignClient(t, server)
	reply, err := client.CallTool(t.Context(), &mcp.CallToolParams{
		Name: "execute_sequence", Arguments: replayArgs{Transactions: []transaction{fail, get}},
	})
	require.NoError(t, err)
	require.False(t, reply.IsError, "%v", reply.Content)
	data, err := json.Marshal(reply.StructuredContent)
	require.NoError(t, err)
	require.JSONEq(t, string(data), reply.Content[0].(*mcp.TextContent).Text)
	require.Contains(t, string(data), `"failedIndex":0`)
	require.NotContains(t, string(data), `"trace"`)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var added int
	tool.clone = func() (*chain.TestChain, error) {
		return base.Clone(func(clone *chain.TestChain) error {
			clone.Events.PendingBlockAddedTx.Subscribe(func(chain.PendingBlockAddedTxEvent) error {
				added++
				cancel()
				return nil
			})
			return nil
		})
	}
	_, _, err = tool.execute(ctx, nil, replayArgs{Transactions: []transaction{set, get}})
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, 1, added)
}

func TestReplayAdmission(t *testing.T) {
	c := testCampaign(t, replayABI)
	args := replayArgs{Transactions: []transaction{{Function: "get"}}}
	tool := replayTool{campaign: c, clone: func() (*chain.TestChain, error) {
		t.Fatal("cancelled or invalid requests must not clone")
		return nil, nil
	}}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, err := tool.execute(ctx, nil, args)
	require.ErrorIs(t, err, context.Canceled)
	_, _, err = tool.execute(t.Context(), nil, replayArgs{Transactions: []transaction{{Function: "set", Args: []any{nil}}}})
	require.Error(t, err)

	ready, resume := make(chan struct{}), make(chan struct{})
	tool.clone = func() (*chain.TestChain, error) {
		close(ready)
		<-resume
		return nil, errors.New("clone failed")
	}
	done := make(chan error, 1)
	go func() {
		_, _, err := tool.execute(t.Context(), nil, args)
		done <- err
	}()
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("expected to start cloning, got %v", err)
	}
	_, _, err = tool.execute(t.Context(), nil, args)
	close(resume)
	require.ErrorContains(t, err, "another sequence")
	require.ErrorContains(t, <-done, "clone failed")
	c.stop()
	_, _, err = tool.execute(t.Context(), nil, args)
	require.ErrorContains(t, err, "stopping")
}

func TestReplayOutputBounds(t *testing.T) {
	c := testCampaign(t, replayABI)
	target, err := c.resolve("", "get", false)
	require.NoError(t, err)
	contractABI := target.Contract.CompiledContract().Abi
	topic := contractABI.Events["Changed"].ID
	log := &gethtypes.Log{Address: target.Address, Topics: []common.Hash{topic}}
	result := &types.MessageResults{ExecutionResult: &core.ExecutionResult{}, Receipt: &gethtypes.Receipt{}}
	for range maxReplayLogs + 1 {
		result.Receipt.Logs = append(result.Receipt.Logs, log)
	}
	var row replayCall
	row.record(target, result)
	require.True(t, row.Truncated)
	require.Len(t, row.Logs, maxReplayLogs)
	require.Equal(t, "Changed", row.Logs[0].Event)
	require.Equal(t, []string{topic.Hex()}, row.Logs[0].Topics)

	row = replayCall{}
	log.Data = make([]byte, maxReplayBytes/2+1)
	row.record(target, result)
	require.True(t, row.Truncated)
	require.Len(t, row.Logs, 1)

	row = replayCall{}
	for i := range maxReplayFrames + 1 {
		row.enter(i, byte(vm.CALL), target.Address, target.Address, nil, 0, nil)
	}
	require.True(t, row.Truncated)
	require.Len(t, row.Trace, maxReplayFrames)
	require.Equal(t, 1, row.Trace[1].Depth)

	row = replayCall{}
	row.recordReturn(target.Method.Outputs, make([]byte, maxReplayBytes+1))
	require.True(t, row.Truncated)
	require.Len(t, row.ReturnData, 2+2*maxReplayBytes)
	require.Empty(t, row.ReturnValues)

	str, err := abi.NewType("string", "", nil)
	require.NoError(t, err)
	outputs := abi.Arguments{{Type: str}}
	data, err := outputs.Pack(strings.Repeat("\n", 2500))
	require.NoError(t, err)
	row = replayCall{}
	row.recordReturn(outputs, data)
	require.True(t, row.Truncated)
	require.Empty(t, row.ReturnValues)

	result.Receipt.Logs = nil
	result.ExecutionResult.Err = vm.ErrExecutionReverted
	result.ExecutionResult.ReturnData = append(common.FromHex("08c379a0"), data...)
	row = replayCall{}
	row.record(target, result)
	require.True(t, row.Truncated)
	require.Equal(t, strings.Repeat("\n", maxReplayReason), row.RevertReason)
	result.ExecutionResult.ReturnData = contractABI.Errors["InvalidCount"].ID.Bytes()[:4]
	row = replayCall{}
	row.record(target, result)
	require.Equal(t, "InvalidCount()", row.RevertReason)
}

func TestReplayRawReturnFallback(t *testing.T) {
	// An incomplete scalar or a compound value must stay available as bytes
	// without attempting to expand malformed or nested return data.
	for _, test := range []struct{ typ, data string }{
		{"uint256", "0x01"},
		{"string", "0x" + strings.Repeat("ff", 32)},
		{"uint256[][]", "0x" + strings.Repeat("00", 64)},
	} {
		typ, err := abi.NewType(test.typ, "", nil)
		require.NoError(t, err)
		row := replayCall{}
		row.recordReturn(abi.Arguments{{Type: typ}}, common.FromHex(test.data))
		require.Equal(t, test.data, row.ReturnData)
		require.Nil(t, row.ReturnValues)
	}
}

func TestReplayToolRegistration(t *testing.T) {
	c := testCampaign(t, replayABI)
	server := mcp.NewServer(&mcp.Implementation{Name: "replay-test"}, nil)
	registerReplay(server, c)
	client := testCampaignClient(t, server)
	list, err := client.ListTools(t.Context(), nil)
	require.NoError(t, err)
	require.Len(t, list.Tools, 1)
	require.Equal(t, "execute_sequence", list.Tools[0].Name)
	require.True(t, list.Tools[0].Annotations.ReadOnlyHint)
	for _, field := range []string{"sender", "gas", "to", "data", "path", "rpc"} {
		args := map[string]any{"transactions": []any{map[string]any{"function": "get", field: "override"}}}
		reply, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: "execute_sequence", Arguments: args})
		require.NoError(t, err)
		require.True(t, reply.IsError)
		require.Contains(t, reply.Content[0].(*mcp.TextContent).Text, field)
	}
}
