package mcpserver

import (
	"context"
	"sync"

	"github.com/crytic/medusa/fuzzing"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type priorityArgs struct {
	Transactions []transaction `json:"transactions" jsonschema:"Ordered calls to prioritize. Use null for a bounded argument to generate a fresh value."`
}

type priorityResult struct {
	Workers            int    `json:"workers" jsonschema:"Configured worker count"`
	PriorityActive     bool   `json:"priorityActive" jsonschema:"Whether a call order is active"`
	PrioritySelections uint64 `json:"prioritySelections" jsonschema:"Total sequences selected for prioritization across all workers and plans"`
}

// A published prefix is immutable. Workers can finish a selection after replacement
// or clear, without holding the lock while generating or executing calls.
type priorities struct {
	mu         sync.Mutex
	prefix     []fuzzing.CallTemplate
	skip       []bool
	selections uint64
}

func registerPriorities(server *mcp.Server, c *campaign) *priorities {
	p := &priorities{skip: make([]bool, c.f.Config().Fuzzing.Workers)}
	c.f.Hooks.CallSequencePrefix = p.next
	mcp.AddTool(server, &mcp.Tool{
		Name:        "inject_fuzz_transactions",
		Description: "Replace the ordered prefix used on alternating sequences per worker. Use null for a bounded argument to generate a fresh fuzz value.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false), OpenWorldHint: new(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args priorityArgs) (*mcp.CallToolResult, priorityResult, error) {
		release, err := c.begin()
		if err != nil {
			return nil, priorityResult{}, err
		}
		defer release()

		calls, err := c.decode(args.Transactions, true)
		if err != nil {
			return nil, priorityResult{}, err
		}
		prefix := make([]fuzzing.CallTemplate, len(calls))
		for i, call := range calls {
			prefix[i] = fuzzing.CallTemplate{Target: call.target, Arguments: call.args}
		}
		if err := ctx.Err(); err != nil {
			return nil, priorityResult{}, err
		}
		return nil, p.replace(prefix), nil
	})
	mcp.AddTool(server, &mcp.Tool{
		Name:        "clear_fuzz_priorities",
		Description: "Clear call preferences for future sequences. Already selected calls may finish.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false), IdempotentHint: true, OpenWorldHint: new(false)},
	}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, priorityResult, error) {
		return nil, p.replace(nil), nil
	})
	return p
}

func (p *priorities) replace(prefix []fuzzing.CallTemplate) priorityResult {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.prefix = prefix
	clear(p.skip)
	return priorityResult{Workers: len(p.skip), PriorityActive: len(prefix) > 0, PrioritySelections: p.selections}
}

func (p *priorities) next(workerIndex int) []fuzzing.CallTemplate {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.prefix) == 0 {
		return nil
	}
	// Alternate by slot so ordinary generation gets a turn even across worker resets.
	if p.skip[workerIndex] {
		p.skip[workerIndex] = false
		return nil
	}
	p.skip[workerIndex] = true
	p.selections++
	return p.prefix
}

func (p *priorities) snapshot() (active bool, selections uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.prefix) > 0, p.selections
}
