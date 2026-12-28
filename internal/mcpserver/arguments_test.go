package mcpserver

import (
	"context"
	"encoding/json"
	"math/big"
	"strings"
	"testing"

	"github.com/crytic/medusa-geth/accounts/abi"
	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa/fuzzing"
	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const argumentABI = `[
	{"type":"function","name":"write","inputs":[{"type":"uint8"},{"type":"int8"},{"type":"uint256"}]},
	{"type":"function","name":"owner","inputs":[{"type":"address"}]},
	{"type":"function","name":"note","inputs":[{"type":"string"}]},
	{"type":"function","name":"matrix","inputs":[{"type":"uint8[][]"}]},
	{"type":"function","name":"items","inputs":[{"type":"tuple[]","components":[{"name":"n","type":"int16[2]"},{"name":"v","type":"bytes2"}]}]},
	{"type":"function","name":"unsupported","inputs":[{"type":"function"}]}
]`

func TestArgumentValidation(t *testing.T) {
	c := testCampaign(t, argumentABI)
	maxUint256 := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))
	ok, err := c.decode([]transaction{
		{Function: "write", Args: []any{"255", "-128", maxUint256.String()}},
		{Function: "owner", Args: []any{"DeployedContract:Counter"}},
		{Function: "items", Args: []any{[]any{map[string]any{"n": []any{"-32768", "0x7fff"}, "v": "0xabcd"}}}},
	}, false)
	require.NoError(t, err)
	require.Equal(t, []any{uint8(255), int8(-128), maxUint256}, ok[0].args)
	require.Equal(t, common.HexToAddress("0x1234"), ok[1].args[0])
	fixed, err := c.decode([]transaction{{Function: "write", Args: []any{"010", nil, "1"}}}, true)
	require.NoError(t, err)
	require.Equal(t, []any{uint8(10), nil, big.NewInt(1)}, fixed[0].args)

	for _, input := range []transaction{
		{Function: "write"},
		{Function: "write", Args: []any{"-1", "0", "0"}},
		{Function: "write", Args: []any{"256", "0", "0"}},
		{Function: "write", Args: []any{"0", "-129", "0"}},
		{Function: "write", Args: []any{"0", "128", "0"}},
		{Function: "write", Args: []any{"0", "0", new(big.Int).Add(maxUint256, big.NewInt(1)).String()}},
		{Function: "owner", Args: []any{"0x1234"}},
		{Function: "owner", Args: []any{strings.Repeat("z", 40)}},
		{Function: "owner", Args: []any{"DeployedContract:Missing"}},
		{Function: "owner", Args: []any{"prefixDeployedContract:Counter"}},
		{Function: "unsupported", Args: []any{nil}},
		{Function: "items", Args: []any{[]any{nil}}},
		{Function: "items", Args: []any{[]any{map[string]any{"n": []any{"0", "32768"}, "v": "0000"}}}},
		{Function: "items", Args: []any{[]any{map[string]any{"n": []any{"0", "1"}, "v": "0000", "extra": true}}}},
	} {
		_, err := c.decode([]transaction{input}, true)
		require.Error(t, err, "%+v", input)
	}
	_, err = c.decode([]transaction{{Function: "owner", Args: []any{nil}}}, false)
	require.ErrorContains(t, err, "null")
}

func TestArgumentLimits(t *testing.T) {
	c := testCampaign(t, argumentABI)
	txs := make([]transaction, 33)
	for i := range txs {
		txs[i] = transaction{Function: "note", Args: []any{"ok"}}
	}
	for _, priority := range []bool{true, false} {
		limit := 32
		if priority {
			limit = c.f.Config().Fuzzing.CallSequenceLength
		}
		_, err := c.decode(nil, priority)
		require.Error(t, err)
		_, err = c.decode(txs[:limit], priority)
		require.NoError(t, err)
		_, err = c.decode(txs[:limit+1], priority)
		require.Error(t, err)
	}
	large := transaction{Function: "note", Args: []any{strings.Repeat("x", 32<<10)}}
	_, err := c.decode([]transaction{large, large}, false)
	require.ErrorContains(t, err, "64 KiB")
	// Concrete values have a known size. A wildcard can expand to 100 x 100.
	matrix := transaction{Function: "matrix", Args: []any{[]any{[]any{"1"}}}}
	_, err = c.decode([]transaction{matrix}, true)
	require.NoError(t, err)
	matrix.Args[0] = nil
	_, err = c.decode([]transaction{matrix}, true)
	require.ErrorContains(t, err, "2048")
}

// Exercise the SDK's schema and JSON round trip as well as the ABI decoder.
func TestArgumentPrecision(t *testing.T) {
	c := testCampaign(t, argumentABI)
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	type request struct {
		Transactions []transaction `json:"transactions"`
	}
	type result struct {
		Value string `json:"value"`
	}
	mcp.AddTool(server, &mcp.Tool{Name: "decode"}, func(_ context.Context, _ *mcp.CallToolRequest, in request) (*mcp.CallToolResult, result, error) {
		out, err := c.decode(in.Transactions, false)
		if err != nil {
			return nil, result{}, err
		}
		return nil, result{Value: out[0].args[2].(*big.Int).String()}, nil
	})
	cs := testCampaignClient(t, server)

	const exact = "18446744073709551617"
	for _, tc := range []struct{ fields, want string }{
		{`"args":[0,0,` + exact + `]`, exact},
		{`"args":[0,0,9007199254740993.1]`, ""},
		{`"args":[0,0,1],"gas":1`, ""},
	} {
		args := json.RawMessage(`{"transactions":[{"function":"write",` + tc.fields + `}]}`)
		reply, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "decode", Arguments: args})
		require.NoError(t, err)
		require.Equal(t, tc.want == "", reply.IsError, "%s: %v", args, reply.Content)
		if tc.want != "" {
			require.Equal(t, map[string]any{"value": tc.want}, reply.StructuredContent)
		}
	}
}

func TestArgumentSignedBounds(t *testing.T) {
	t.Parallel()
	for _, typ := range []string{"int24", "int64", "int256"} {
		input, err := abi.NewType(typ, "", nil)
		require.NoError(t, err)
		limit := new(big.Int).Lsh(big.NewInt(1), uint(input.Size-1))
		minimum := new(big.Int).Neg(limit)
		maximum := new(big.Int).Sub(limit, big.NewInt(1))
		for _, n := range []*big.Int{minimum, maximum} {
			got, err := integerArgument(&input, json.Number(n.String()))
			require.NoError(t, err)
			require.Equal(t, n.String(), got)
		}
		for _, n := range []*big.Int{limit, new(big.Int).Sub(minimum, big.NewInt(1))} {
			_, err := integerArgument(&input, n.String())
			require.ErrorContains(t, err, "out of range")
		}
	}
}

func TestArgumentGas(t *testing.T) {
	template := testCampaign(t, `[
		{"type":"function","name":"measure","inputs":[{"type":"bytes"}]},
		{"type":"function","name":"mixed","inputs":[{"type":"uint256"},{"type":"bytes"}]},
		{"type":"function","name":"list","inputs":[{"type":"uint256[]"}]},
		{"type":"function","name":"text","inputs":[{"type":"string"}]}
	]`)
	cfg := template.f.Config()
	cfg.Fuzzing.TransactionGasLimit = 100_000
	f, err := fuzzing.NewFuzzer(cfg)
	require.NoError(t, err)
	c := newCampaign(fuzzing.FuzzerStartingEvent{Fuzzer: f})
	c.targets = template.targets
	sender := f.SenderAddresses()[0]
	r := reloadTool{campaign: c, nonces: map[common.Address]uint64{sender: 0}}

	// The large call fits the MCP byte budget but exceeds the EVM calldata floor.
	for _, size := range []int{20, 2048} {
		tx := transaction{Function: "measure", Args: []any{strings.Repeat("ab", size)}}
		decoded, err := c.decode([]transaction{tx}, false)
		require.NoError(t, err)
		target := decoded[0].target
		input := &calls.CallMessageDataAbiValues{Method: &target.Method, InputValues: decoded[0].args}
		msg := calls.NewCallMessageWithAbiValueData(sender, &target.Address, 0, new(big.Int), cfg.Fuzzing.TransactionGasLimit,
			big.NewInt(1), new(big.Int), new(big.Int), input)
		msg.SkipNonceChecks = cfg.Fuzzing.TestChainConfig.SkipAccountChecks
		msg.SkipFromEOACheck = msg.SkipNonceChecks
		data, err := json.Marshal(calls.CallSequence{calls.NewCallSequenceElement(target.Contract, msg, 1, 2)})
		require.NoError(t, err)

		_, err = c.decode([]transaction{tx}, true)
		if size == 20 {
			assert.NoError(t, err)
			assert.Len(t, r.decodeSeed(data), 1)
		} else {
			assert.ErrorContains(t, err, "gas")
			assert.Empty(t, r.decodeSeed(data))
		}
	}

	for _, tx := range []transaction{
		{Function: "mixed", Args: []any{nil, strings.Repeat("ab", 2048)}},
		{Function: "list", Args: []any{nil}},
		{Function: "measure", Args: []any{nil}},
		{Function: "text", Args: []any{nil}},
	} {
		_, err := c.decode([]transaction{tx}, true)
		assert.Error(t, err, tx.Function)
	}
	_, err = c.decode([]transaction{{Function: "mixed", Args: []any{nil, "abcd"}}}, true)
	require.NoError(t, err)
	_, err = template.decode([]transaction{{Function: "list", Args: []any{nil}}}, true)
	require.NoError(t, err)
}

func TestArgumentGasFloor(t *testing.T) {
	t.Parallel()
	// measure(bytes) with a 2 KiB payload adds a selector, offset and length.
	// The development chain charges 150424 gas before executing this call.
	data := make([]byte, 4+32+32+2048)
	require.NoError(t, checkCallGas(data, 150424, false))
	require.Error(t, checkCallGas(data, 150423, false))
	require.Error(t, checkCallGas(data, 150424, true))
	require.Error(t, checkCallGas(data, 0, false))
}
