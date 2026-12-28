package fuzzing

import (
	"testing"

	"github.com/crytic/medusa/compilation/types"
	"github.com/crytic/medusa/fuzzing/config"
	"github.com/crytic/medusa/fuzzing/corpus"
	"github.com/stretchr/testify/require"
)

func TestCampaignSourceCoverage(t *testing.T) {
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

	_, err = f.SourceCoverage()
	require.ErrorContains(t, err, "code was not cached")
	target.SourceCode["example.sol"] = []byte("contract Example {}")
	first, err := f.SourceCoverage()
	require.NoError(t, err)
	require.Contains(t, first.Files, "example.sol")
	first.Files["example.sol"].Lines[0].Contents[0] = 'X'
	f.endCampaign(nil)
	second, err := f.SourceCoverage()
	require.NoError(t, err)
	require.Equal(t, "contract Example {}", string(second.Files["example.sol"].Lines[0].Contents))
	f.config.Fuzzing.CoverageEnabled = false
	disabled, err := f.SourceCoverage()
	require.NoError(t, err)
	require.Nil(t, disabled)
}
