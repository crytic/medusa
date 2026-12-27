package cmd

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

func TestFuzzMCPPort(t *testing.T) {
	t.Parallel()
	busy, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = busy.Close() }()
	port := strconv.Itoa(busy.Addr().(*net.TCPAddr).Port)

	// A missing configuration file keeps this check independent of the compiler.
	missing := filepath.Join(t.TempDir(), "missing.json")
	for _, value := range []string{"", "-1", "0", "65536", port} {
		cmd := &cobra.Command{}
		cmd.Flags().Int("mcp-port", 0, "")
		cmd.Flags().String("config", "", "")
		require.NoError(t, cmd.Flags().Set("config", missing))
		if value != "" {
			require.NoError(t, cmd.Flags().Set("mcp-port", value))
		}
		err := cmdRunFuzz(cmd, nil)
		if value == "" {
			require.ErrorIs(t, err, os.ErrNotExist)
		} else {
			require.ErrorContains(t, err, "--mcp-port "+value)
		}
	}
}
