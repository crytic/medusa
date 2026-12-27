package cmd

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/crytic/medusa/logging"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

// TestMissingConfigDiagnostic checks the log seen by a CLI user when the explicit config is absent.
func TestMissingConfigDiagnostic(t *testing.T) {
	cmd := &cobra.Command{}
	cmd.Flags().String("config", "", "")
	path := filepath.Join(t.TempDir(), "missing.json")
	require.NoError(t, cmd.Flags().Set("config", path))
	var output bytes.Buffer
	cmdLogger.AddWriter(&output, logging.UNSTRUCTURED, false)
	defer cmdLogger.RemoveWriter(&output, logging.UNSTRUCTURED, false)
	err := cmdRunFuzz(cmd, nil)
	require.Error(t, err)
	require.Contains(t, output.String(), path)
	require.NotContains(t, output.String(), "<nil>")
}
