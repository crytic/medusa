package reverts

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestBuildArtifactsCreatesDirectory runs the revert reporter without a coverage report.
func TestBuildArtifactsCreatesDirectory(t *testing.T) {
	t.Parallel()
	corpus := filepath.Join(t.TempDir(), "corpus")
	reporter, err := NewRevertReporter(true, corpus)
	require.NoError(t, err)
	require.NoError(t, reporter.BuildArtifacts())
	for _, ext := range []string{"json", "html"} {
		require.FileExists(t, filepath.Join(corpus, "coverage", "revert_report."+ext))
	}
}
