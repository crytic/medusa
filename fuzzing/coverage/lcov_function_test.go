package coverage

import (
	"fmt"
	"testing"

	"github.com/crytic/medusa/compilation/types"
	"github.com/stretchr/testify/require"
)

// TestLCOVFunctionHits checks single-line functions and the exclusive end offset of a source span.
func TestLCOVFunctionHits(t *testing.T) {
	t.Parallel()
	for _, sep := range []string{"\n", "\r\n"} {
		first := "function a() {}" + sep
		second := "function b() {}"
		lines, offsets := parseSourceLines([]byte(first + second))
		lines[0].IsActive = true
		lines[1].IsActive, lines[1].IsCovered = true, true
		file := &SourceFileAnalysis{Path: "Test.sol", Lines: lines, CumulativeOffsetByLine: offsets, Functions: []*types.FunctionDefinition{
			{Name: "a", Src: fmt.Sprintf("0:%d:0", len(first))},
			{Name: "b", Src: fmt.Sprintf("%d:%d:0", len(first), len(second))},
		}}
		analysis := SourceAnalysis{Files: map[string]*SourceFileAnalysis{file.Path: file}}
		report := analysis.GenerateLCOVReport()
		require.Contains(t, report, "FNDA:0,a\n")
		require.Contains(t, report, "FNDA:1,b\n")
	}
}
