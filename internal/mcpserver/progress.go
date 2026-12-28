package mcpserver

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/crytic/medusa/fuzzing"
	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/fuzzing/contracts"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type statusResult struct {
	ElapsedSeconds     float64         `json:"elapsedSeconds" jsonschema:"Seconds since campaign startup, excluding compilation and setup"`
	Calls              uint64          `json:"calls" jsonschema:"Completed fuzz calls across all workers"`
	Sequences          uint64          `json:"sequences" jsonschema:"Completed call sequences across all workers"`
	Workers            int             `json:"workers" jsonschema:"Configured worker count"`
	TestLimit          uint64          `json:"testLimit" jsonschema:"Configured call limit, zero for unlimited"`
	CoverageEnabled    bool            `json:"coverageEnabled" jsonschema:"Whether coverage tracking is enabled"`
	BranchesHit        uint64          `json:"branchesHit" jsonschema:"Unique jump, entry, return and revert markers, zero when coverage is disabled"`
	RegisteredTests    int             `json:"registeredTests" jsonschema:"Tests registered at campaign startup"`
	FailedTests        int             `json:"failedTests" jsonschema:"Confirmed assertion and property failures"`
	PriorityActive     bool            `json:"priorityActive" jsonschema:"Whether a call order is active"`
	PrioritySelections uint64          `json:"prioritySelections" jsonschema:"Total sequences selected for prioritization across all workers and plans"`
	Samples            []sampleSummary `json:"samples" jsonschema:"Active function samples in activation order"`
}

type testsResult struct {
	Tests []testSummary `json:"tests"`
}

type testSummary struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Failed bool   `json:"failed" jsonschema:"True for a confirmed failure after shrinking. False does not imply a pass."`
}

type targetResult struct {
	Targets []targetSummary `json:"targets"`
}

type targetSummary struct {
	Name       string   `json:"name"`
	Signatures []string `json:"signatures" jsonschema:"Canonical ABI method signatures, including methods excluded from fuzzing"`
}

// registerProgress runs once at FuzzerStarting, after the built-in providers have
// registered their tests and before any worker can update them.
func registerProgress(server *mcp.Server, f *fuzzing.Fuzzer, p *priorities, samples *sampler) {
	started := time.Now()
	cfg := f.Config().Fuzzing
	targets := snapshotTargets(cfg.TargetContracts, f.ContractDefinitions())
	type registeredTest struct {
		testSummary
		original fuzzing.TestCase
	}
	tests := make([]registeredTest, len(f.TestCases()))
	for i, tc := range f.TestCases() {
		tests[i] = registeredTest{testSummary: testSummary{ID: tc.ID(), Name: tc.Name()}, original: tc}
	}
	slices.SortStableFunc(tests, func(a, b registeredTest) int {
		return cmp.Or(strings.Compare(a.ID, b.ID), strings.Compare(a.Name, b.Name))
	})

	// Observe the same events as the worker metrics without reading mutable
	// worker state. Replacement workers get their own sequence subscription.
	var callsTested, sequencesTested atomic.Uint64
	f.Hooks.CallSequenceTestFuncs = append(f.Hooks.CallSequenceTestFuncs, func(_ *fuzzing.FuzzerWorker, seq calls.CallSequence) ([]fuzzing.ShrinkCallSequenceRequest, error) {
		callsTested.Add(1)
		samples.observe(seq)
		return nil, nil
	})
	f.Events.WorkerCreated.Subscribe(func(event fuzzing.FuzzerWorkerCreatedEvent) error {
		event.Worker.Events.CallSequenceTested.Subscribe(func(fuzzing.FuzzerWorkerCallSequenceTestedEvent) error {
			sequencesTested.Add(1)
			return nil
		})
		return nil
	})

	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)}
	mcp.AddTool(server, &mcp.Tool{
		Name:        "status",
		Description: "Show campaign progress, limits, coverage, failures, priorities and active function samples.",
		Annotations: readOnly,
	}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, statusResult, error) {
		active, selections := p.snapshot()
		// Observe sample counts before the campaign total so they cannot exceed it.
		rows := samples.snapshot()
		return nil, statusResult{
			ElapsedSeconds:     time.Since(started).Seconds(),
			Sequences:          sequencesTested.Load(),
			Calls:              callsTested.Load(),
			Workers:            cfg.Workers,
			TestLimit:          cfg.TestLimit,
			CoverageEnabled:    cfg.CoverageEnabled,
			BranchesHit:        f.BranchesHit(),
			RegisteredTests:    len(tests),
			FailedTests:        len(f.FinishedTestCases()),
			PriorityActive:     active,
			PrioritySelections: selections,
			Samples:            rows,
		}, nil
	})
	mcp.AddTool(server, &mcp.Tool{
		Name:        "tests",
		Description: "List registered tests and confirmed failures. A test without a failure may still be pending.",
		Annotations: readOnly,
	}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, testsResult, error) {
		failed := f.FinishedTestCases()
		rows := make([]testSummary, len(tests))
		for i, test := range tests {
			rows[i] = test.testSummary
			// Normalized IDs can collide. Match the pointer the provider
			// reported without reading any mutable test fields.
			rows[i].Failed = failed[test.ID] == test.original
		}
		return nil, testsResult{Tests: rows}, nil
	})
	mcp.AddTool(server, &mcp.Tool{
		Name:        "target",
		Description: "List the campaign's target contracts in configuration order and their compiled ABI method signatures.",
		Annotations: readOnly,
	}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, targetResult, error) {
		return nil, targetResult{Targets: targets}, nil
	})
}

func snapshotTargets(names []string, definitions contracts.Contracts) []targetSummary {
	targets := make([]targetSummary, 0, len(names))
	for _, name := range names {
		for _, contract := range definitions {
			if contract.Name() != name {
				continue
			}
			methods := contract.CompiledContract().Abi.Methods
			signatures := make([]string, 0, len(methods))
			for _, method := range methods {
				signatures = append(signatures, method.Sig)
			}
			slices.Sort(signatures)
			targets = append(targets, targetSummary{Name: name, Signatures: signatures})
			break // Deployment also uses the first definition matching the name.
		}
	}
	return targets
}
