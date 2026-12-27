package cmd

import (
	"testing"

	"github.com/crytic/medusa/fuzzing/config"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

// TestVerbosityShorthand verifies how both spellings update the trace setting.
func TestVerbosityShorthand(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		args []string
		want config.VerbosityLevel
	}{
		{nil, config.VeryVerbose},
		{[]string{"-v"}, config.Verbose},
		{[]string{"--verbosity"}, config.Verbose},
		{[]string{"-vvv"}, config.VeryVeryVerbose},
	} {
		cfg, err := config.GetDefaultProjectConfig("")
		require.NoError(t, err)
		cfg.Fuzzing.Testing.Verbosity = config.VeryVerbose
		cmd := &cobra.Command{}
		cmd.Flags().CountP("verbosity", "v", "")
		require.NoError(t, cmd.Flags().Parse(tc.args))
		require.NoError(t, updateProjectConfigWithFuzzFlags(cmd, cfg))
		require.Equal(t, tc.want, cfg.Fuzzing.Testing.Verbosity, tc.args)
	}
}
