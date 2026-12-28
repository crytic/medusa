package report

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestResultsFileReplacement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "results.json")
	r := Campaign{Outcome: OutcomePassed}
	require.NoError(t, r.WriteFile(path))
	r.Outcome = OutcomeFailed
	require.NoError(t, r.WriteFile(path))
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var got Campaign
	require.NoError(t, json.Unmarshal(data, &got))
	require.Equal(t, OutcomeFailed, got.Outcome)
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		require.NoError(t, err)
		require.Zero(t, info.Mode().Perm()&0077)
	}

	// Invalid data must not replace the last good report.
	r.Tests = []Test{{CallSequence: []Call{{Call: json.RawMessage("invalid")}}}}
	require.Error(t, r.WriteFile(path))
	previous, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, data, previous)
}

func TestResultsFileRenameError(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "target")
	require.NoError(t, os.Mkdir(dir, 0700))
	require.Error(t, (&Campaign{}).WriteFile(dir))
	items, err := os.ReadDir(root)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.True(t, items[0].IsDir())
}
