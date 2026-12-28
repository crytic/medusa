package mcpserver

import (
	"testing"
	"time"

	"github.com/crytic/medusa/fuzzing"
	"github.com/crytic/medusa/fuzzing/coverage"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
)

func TestCoverageTools(t *testing.T) {
	t.Parallel()
	report := &coverage.SourceAnalysis{Files: map[string]*coverage.SourceFileAnalysis{
		"B.sol": {Path: "B.sol"},
		"src/A.sol": {Path: "src/A.sol", Lines: []*coverage.SourceLineAnalysis{
			{Contents: []byte("private source")},
			{IsActive: true, IsCovered: true, SuccessHitCount: 3},
			{IsActive: true},
			{IsActive: true, IsCoveredReverted: true, RevertHitCount: 1},
		}},
	}}
	calls := 0
	tools := &coverageTools{analyze: func() (*coverage.SourceAnalysis, error) {
		calls++
		return report, nil
	}}
	ctx := t.Context()
	_, all, err := tools.show(ctx, nil, showCoverageArgs{})
	require.NoError(t, err)
	require.Equal(t, []fileCoverage{
		{Path: "B.sol", CoveredLines: []int{}, UncoveredLines: []int{}},
		{Path: "src/A.sol", CoveredLines: []int{2, 4}, UncoveredLines: []int{3}},
	}, all.Files)
	_, single, err := tools.show(ctx, nil, showCoverageArgs{File: new("src/A.sol")})
	require.NoError(t, err)
	require.Equal(t, all.Files[1:], single.Files)
	for _, path := range []string{"A.sol", "../src/A.sol", ""} {
		_, _, err = tools.show(ctx, nil, showCoverageArgs{File: &path})
		require.ErrorContains(t, err, "unknown coverage file")
	}
	_, lcov, err := tools.dumpLCOV(ctx, nil, struct{}{})
	require.NoError(t, err)
	require.Equal(t, report.GenerateLCOVReport(), lcov.LCOV)
	require.Contains(t, lcov.LCOV, "DA:2,3\nDA:3,0\nDA:4,0\n")
	require.Equal(t, 1, calls)
	tools.expires = time.Time{}
	_, err = tools.snapshot(ctx)
	require.NoError(t, err)
	require.Equal(t, 2, calls)
}

func TestCoverageToolsStopDrainsAnalysis(t *testing.T) {
	t.Parallel()
	started, release := make(chan struct{}), make(chan struct{})
	tools := &coverageTools{analyze: func() (*coverage.SourceAnalysis, error) {
		close(started)
		<-release
		return &coverage.SourceAnalysis{}, nil
	}}
	readDone, stopped := make(chan error, 1), make(chan error, 1)
	go func() {
		_, err := tools.snapshot(t.Context())
		readDone <- err
	}()
	<-started
	go func() { stopped <- tools.stop(fuzzing.FuzzerStoppingEvent{}) }()
	require.Eventually(t, tools.stopping.Load, time.Second, time.Millisecond)
	require.Empty(t, stopped, "shutdown must drain the in-flight engine read")
	close(release)
	require.NoError(t, <-readDone)
	require.NoError(t, <-stopped)
	_, err := tools.snapshot(t.Context())
	require.ErrorContains(t, err, "stopping")
}

func TestCoverageToolsUnavailable(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	f := new(fuzzing.Fuzzer)
	impl := &mcp.Implementation{Name: "test", Version: "1"}
	server := mcp.NewServer(impl, nil)
	registerCoverage(server, f)
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, st, nil)
	require.NoError(t, err)
	defer func() { _ = ss.Close() }()
	client, err := mcp.NewClient(impl, nil).Connect(ctx, ct, nil)
	require.NoError(t, err)
	defer func() { _ = client.Close() }()

	check := func(message string) {
		t.Helper()
		for _, name := range []string{"show_coverage", "dump_lcov"} {
			result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: name})
			require.NoError(t, err)
			require.True(t, result.IsError)
			require.Contains(t, result.Content[0].(*mcp.TextContent).Text, message)
		}
	}
	check("coverage is disabled")
	require.NoError(t, f.Events.FuzzerStopping.Publish(fuzzing.FuzzerStoppingEvent{Fuzzer: f}))
	check("stopping")
}
