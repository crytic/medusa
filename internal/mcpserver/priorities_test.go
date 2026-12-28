package mcpserver

import (
	"encoding/json"
	"math/big"
	"sync"
	"testing"

	"github.com/crytic/medusa/fuzzing"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPriorityTools(t *testing.T) {
	c := testCampaign(t, `[
		{"type":"function","name":"set","inputs":[{"type":"uint256"}]},
		{"type":"function","name":"reset"},
		{"type":"function","name":"untouched","stateMutability":"view"}
	]`)
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	p := registerPriorities(server, c)
	client := testCampaignClient(t, server)

	inject := func(wantError bool, txs ...transaction) priorityResult {
		t.Helper()
		result, err := client.CallTool(t.Context(), &mcp.CallToolParams{
			Name: "inject_fuzz_transactions", Arguments: priorityArgs{Transactions: txs},
		})
		require.NoError(t, err)
		require.Equal(t, wantError, result.IsError, "%v", result.Content)
		var got priorityResult
		if !wantError {
			data, err := json.Marshal(result.StructuredContent)
			require.NoError(t, err)
			require.JSONEq(t, string(data), result.Content[0].(*mcp.TextContent).Text)
			require.NoError(t, json.Unmarshal(data, &got))
		}
		return got
	}

	next := c.f.Hooks.CallSequencePrefix
	require.Nil(t, next(0))
	fixed := transaction{Function: "set(uint256)", Args: []any{"37"}}
	wildcard := transaction{Function: "set", Args: []any{nil}}
	reset := transaction{Contract: "Counter", Function: "reset"}
	want := priorityResult{Workers: c.f.Config().Fuzzing.Workers, PriorityActive: true}
	require.Equal(t, want, inject(false, fixed, wildcard))
	selected := next(0)
	require.Len(t, selected, 2)
	require.Equal(t, []any{big.NewInt(37)}, selected[0].Arguments)
	require.Equal(t, []any{nil}, selected[1].Arguments)
	require.Equal(t, c.addresses["Counter"], selected[0].Target.Address)

	// Invalid replacements cannot discard the active plan or reset the worker's turn.
	inject(true, reset, transaction{Function: "unknown"})
	inject(true, transaction{Function: "untouched"})
	inject(true, transaction{Function: "set"})
	inject(true, fixed, fixed, fixed, fixed, fixed)
	require.Nil(t, next(0))
	require.Equal(t, selected, next(0))
	require.Equal(t, selected, next(1))
	active, selections := p.snapshot()
	require.True(t, active)
	require.Equal(t, uint64(3), selections)

	want.PrioritySelections = 3
	require.Equal(t, want, inject(false, reset))
	require.Equal(t, "reset()", next(0)[0].Target.Method.Sig)
	require.Equal(t, "set(uint256)", selected[1].Target.Method.Sig)
	want.PrioritySelections++
	want.PriorityActive = false
	for range 2 {
		require.Equal(t, want, callProgress[priorityResult](t, client, "clear_fuzz_priorities"))
		require.Nil(t, next(0))
	}
	c.stop()
	inject(true, fixed)
	active, selections = p.snapshot()
	require.False(t, active)
	require.Equal(t, want.PrioritySelections, selections)
}

func TestPrioritySelectionConcurrent(t *testing.T) {
	t.Parallel()
	p := &priorities{skip: make([]bool, 4)}
	plan := []fuzzing.CallTemplate{{Arguments: []any{big.NewInt(37)}}}
	var wg sync.WaitGroup
	counts := make([]uint64, len(p.skip))
	p.replace(plan)
	require.Equal(t, plan, p.next(0))
	counts[0]++
	for slot := range counts {
		wg.Go(func() {
			var last uint64
			for range 200 {
				if prefix := p.next(slot); prefix != nil {
					assert.Equal(t, plan, prefix)
					counts[slot]++
				}
				_, current := p.snapshot()
				assert.GreaterOrEqual(t, current, last)
				last = current
			}
		})
	}
	for range 100 {
		p.replace(nil)
		p.replace(plan)
	}
	wg.Wait()
	var total uint64
	for _, count := range counts {
		total += count
	}
	require.Equal(t, total, p.replace(nil).PrioritySelections)
}
