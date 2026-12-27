package mcpserver

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/crytic/medusa/fuzzing"
	"github.com/crytic/medusa/fuzzing/coverage"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type showCoverageArgs struct {
	File *string `json:"file,omitempty" jsonschema:"Exact path returned by show_coverage. Omit to list all files."`
}

type fileCoverage struct {
	Path           string `json:"path" jsonschema:"Compiled source path"`
	CoveredLines   []int  `json:"coveredLines" jsonschema:"One-based executable lines reached, including reverts"`
	UncoveredLines []int  `json:"uncoveredLines" jsonschema:"One-based executable lines never reached"`
}

type showCoverageResult struct {
	Files []fileCoverage `json:"files"`
}

type dumpLCOVResult struct {
	LCOV string `json:"lcov"`
}

type coverageTools struct {
	analyze  func() (*coverage.SourceAnalysis, error)
	stopping atomic.Bool
	mu       sync.Mutex
	cached   *coverage.SourceAnalysis
	expires  time.Time
}

func registerCoverage(server *mcp.Server, f *fuzzing.Fuzzer) {
	tools := &coverageTools{analyze: f.LiveCoverage}
	f.Events.FuzzerStopping.Subscribe(tools.stop)
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)}
	mcp.AddTool(server, &mcp.Tool{
		Name:        "show_coverage",
		Description: "List executable lines by file. Reverted executions count as covered. Requires coverage to be enabled.",
		Annotations: readOnly,
	}, tools.show)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "dump_lcov",
		Description: "Return Medusa's LCOV report as text. Counts include successful hits only. Requires coverage to be enabled.",
		Annotations: readOnly,
	}, tools.dumpLCOV)
}

// Close admission before waiting for the current analysis. Formatting the
// resulting snapshot and sending responses never hold the lock.
func (c *coverageTools) stop(fuzzing.FuzzerStoppingEvent) error {
	c.stopping.Store(true)
	c.mu.Lock()
	c.cached = nil
	c.mu.Unlock()
	return nil
}

// Both tools share a short-lived snapshot to avoid repeatedly parsing all
// source maps and ASTs during a burst of requests.
func (c *coverageTools) snapshot(ctx context.Context) (*coverage.SourceAnalysis, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopping.Load() {
		return nil, errors.New("campaign is stopping")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if time.Now().Before(c.expires) {
		return c.cached, nil
	}
	analysis, err := c.analyze()
	if err != nil {
		return nil, err
	}
	c.cached = analysis
	c.expires = time.Now().Add(time.Second)
	return analysis, nil
}

func (c *coverageTools) show(ctx context.Context, _ *mcp.CallToolRequest, args showCoverageArgs) (*mcp.CallToolResult, showCoverageResult, error) {
	analysis, err := c.snapshot(ctx)
	if err != nil {
		return nil, showCoverageResult{}, err
	}
	result := showCoverageResult{Files: []fileCoverage{}}
	for _, file := range analysis.SortedFiles() {
		if args.File != nil && file.Path != *args.File {
			continue
		}
		row := fileCoverage{Path: file.Path, CoveredLines: []int{}, UncoveredLines: []int{}}
		for i, line := range file.Lines {
			if !line.IsActive {
				continue
			}
			// Match SourceFileAnalysis.CoveredLineCount, including reverts.
			if line.IsCovered || line.IsCoveredReverted {
				row.CoveredLines = append(row.CoveredLines, i+1)
			} else {
				row.UncoveredLines = append(row.UncoveredLines, i+1)
			}
		}
		result.Files = append(result.Files, row)
	}
	if args.File != nil && len(result.Files) == 0 {
		return nil, result, errors.New("unknown coverage file: use an exact path returned by show_coverage")
	}
	return nil, result, nil
}

func (c *coverageTools) dumpLCOV(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, dumpLCOVResult, error) {
	analysis, err := c.snapshot(ctx)
	if err != nil {
		return nil, dumpLCOVResult{}, err
	}
	return nil, dumpLCOVResult{LCOV: analysis.GenerateLCOVReport()}, nil
}
