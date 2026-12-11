package utils

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCopyFilePreservesSource(t *testing.T) {
	t.Parallel()
	for _, alias := range []bool{false, true} {
		name := "same path"
		if alias {
			name = "hard link"
		}
		t.Run(name, func(t *testing.T) {
			src := filepath.Join(t.TempDir(), "source")
			require.NoError(t, os.WriteFile(src, []byte("original"), 0600))
			dst := src
			if alias {
				dst = src + ".link"
				if err := os.Link(src, dst); err != nil {
					t.Skipf("hard links unavailable: %v", err)
				}
			}
			err := CopyFile(src, dst)
			data, readErr := os.ReadFile(src)
			require.NoError(t, readErr)
			require.Equal(t, "original", string(data))
			require.Error(t, err)
		})
	}
}

func TestCopyFileReplacesLongerFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "source"), filepath.Join(dir, "destination")
	require.NoError(t, os.WriteFile(src, []byte("new"), 0600))
	require.NoError(t, os.WriteFile(dst, []byte("longer contents"), 0666))
	require.NoError(t, CopyFile(src, dst))
	data, err := os.ReadFile(dst)
	require.NoError(t, err)
	require.Equal(t, "new", string(data))
	srcInfo, err := os.Stat(src)
	require.NoError(t, err)
	dstInfo, err := os.Stat(dst)
	require.NoError(t, err)
	require.Equal(t, srcInfo.Mode().Perm(), dstInfo.Mode().Perm())
}
