package utils

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestMoveDirectoryError identifies the failed operation and both paths.
func TestMoveDirectoryError(t *testing.T) {
	t.Parallel()
	source := t.TempDir()
	target := filepath.Join(t.TempDir(), "target")
	err := MoveFile(source, target)
	require.ErrorContains(t, err, "move file")
	require.ErrorContains(t, err, source)
	require.ErrorContains(t, err, target)
}
