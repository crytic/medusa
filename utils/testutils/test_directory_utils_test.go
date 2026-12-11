package testutils

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestExecuteInDirectoryRestoresAfterPanic(t *testing.T) {
	cwd, err := os.Getwd()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, os.Chdir(cwd)) })
	dir := t.TempDir()
	require.Panics(t, func() {
		ExecuteInDirectory(t, dir, func() { panic("interrupted test") })
	})
	restored, err := os.Getwd()
	require.NoError(t, err)
	require.Equal(t, cwd, restored)
}
