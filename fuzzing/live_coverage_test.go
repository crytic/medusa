package fuzzing

import (
	"testing"

	"github.com/crytic/medusa/compilation/types"
	"github.com/crytic/medusa/fuzzing/corpus"
	"github.com/stretchr/testify/require"
)

func TestLiveCoverage(t *testing.T) {
	t.Parallel()
	f := new(Fuzzer)
	_, err := f.LiveCoverage()
	require.ErrorContains(t, err, "coverage is disabled")
	f.config.Fuzzing.CoverageEnabled = true
	_, err = f.LiveCoverage()
	require.ErrorContains(t, err, "before campaign setup")

	f.corpus, err = corpus.NewCorpus("")
	require.NoError(t, err)
	comp := types.NewCompilation()
	for _, path := range []string{"A.sol", "B.sol"} {
		comp.SourcePathToArtifact[path] = types.SourceArtifact{Ast: types.AST{}}
		comp.SourceCode[path] = []byte("contract X {}\n")
	}
	f.compilations = []types.Compilation{*comp}
	f.config.Fuzzing.CoverageExclusions = []string{"B.sol"}
	report, err := f.LiveCoverage()
	require.NoError(t, err)
	require.Equal(t, "TN:\nSF:A.sol\nend_of_record\n", report.GenerateLCOVReport())

	comp.SourceCode["A.sol"] = nil
	_, err = f.LiveCoverage()
	require.ErrorContains(t, err, "source was not cached")
	comp.SourceCode["A.sol"] = []byte("contract X {}\n")
	comp.SourcePathToArtifact["A.sol"] = types.SourceArtifact{}
	_, err = f.LiveCoverage()
	require.ErrorContains(t, err, "missing source AST")
}
