package utils

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestDirectoryConflictPath checks the diagnostic when an existing file blocks directory creation.
func TestDirectoryConflictPath(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "occupied")
	require.NoError(t, os.WriteFile(path, nil, 0600))
	require.ErrorContains(t, MakeDirectory(path), path)
}
