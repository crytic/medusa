package fuzzing

import (
	"testing"

	"github.com/crytic/medusa/fuzzing/config"
	"github.com/stretchr/testify/assert"
)

// TestCheatCodesInPropertyTestsDoNotLeak verifies that block environment cheat codes called by a property test are
// discarded after the property test returns, rather than changing the chain for later transactions.
func TestCheatCodesInPropertyTestsDoNotLeak(t *testing.T) {
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/cheat_codes/vm/property_no_leak.sol",
		configUpdates: func(config *config.ProjectConfig) {
			config.Fuzzing.TargetContracts = []string{"TestContract"}
			config.Fuzzing.Workers = 2
			config.Fuzzing.TestLimit = 100
			config.Fuzzing.Testing.PropertyTesting.Enabled = true
			config.Fuzzing.Testing.AssertionTesting.Enabled = true
			config.Fuzzing.Testing.OptimizationTesting.Enabled = false
			config.Fuzzing.TestChainConfig.CheatCodeConfig.CheatCodesEnabled = true
			config.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			// Start the fuzzer
			err := f.fuzzer.Start()
			assert.NoError(f.t, err)

			// No transaction should have observed the property test's changes.
			assertFailedTestsExpected(f, false)
		},
	})
}
