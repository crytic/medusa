package fuzzing

import (
	"encoding/json"
	"testing"

	"github.com/crytic/medusa/fuzzing/config"
	"github.com/stretchr/testify/require"
)

func TestReportCoverageIncrease(t *testing.T) {
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/assertions/assert_not_require.sol",
		configUpdates: func(cfg *config.ProjectConfig) {
			cfg.Fuzzing.TargetContracts = []string{"TestContract"}
			cfg.Fuzzing.TestLimit = 100
			cfg.Fuzzing.Testing.OptimizationTesting.Enabled = false
			cfg.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			initial, err := f.fuzzer.Report()
			require.NoError(t, err)
			data, err := json.Marshal(initial.Metrics)
			require.NoError(t, err)
			require.NotContains(t, string(data), "lastNewCoverageAt")
			require.NoError(t, f.fuzzer.Start())
			result, err := f.fuzzer.Report()
			require.NoError(t, err)
			last := result.Metrics.LastNewCoverageAt
			require.NotNil(t, last)
			require.Equal(t, f.fuzzer.corpus.LastCoverageIncrease(), *last)
			require.False(t, last.Before(result.StartedAt))
			require.False(t, last.After(*result.EndedAt))
			data, err = json.Marshal(result.Metrics)
			require.NoError(t, err)
			require.Contains(t, string(data), "lastNewCoverageAt")
		},
	})
}
