package fuzzing

import (
	"testing"

	"github.com/crytic/medusa/compilation/types"
	"github.com/crytic/medusa/fuzzing/config"
	"github.com/crytic/medusa/fuzzing/corpus"
	"github.com/crytic/medusa/fuzzing/report"
	"github.com/stretchr/testify/require"
)

func TestReportWithoutCoverage(t *testing.T) {
	cfg, err := config.GetDefaultProjectConfig("")
	require.NoError(t, err)
	f, err := NewFuzzer(*cfg)
	require.NoError(t, err)
	f.beginCampaign()
	f.corpus, err = corpus.NewCorpus("")
	require.NoError(t, err)
	target := types.NewCompilation()
	target.SourcePathToArtifact["example.sol"] = types.SourceArtifact{Ast: map[string]any{"nodeType": "SourceUnit", "nodes": []any{}}}
	f.compilations = []types.Compilation{*target}

	_, err = f.Report()
	require.ErrorContains(t, err, "code was not cached")
	live, err := f.ReportWithoutCoverage()
	require.NoError(t, err)
	require.Nil(t, live.Coverage)
	require.Equal(t, report.OutcomeRunning, live.Outcome)

	f.endCampaign(nil)
	target.SourceCode["example.sol"] = []byte("contract Example {}")
	full, err := f.Report()
	require.NoError(t, err)
	require.NotNil(t, full.Coverage)
	fast, err := f.ReportWithoutCoverage()
	require.NoError(t, err)
	full.Coverage = nil
	require.Equal(t, full, fast)
}
