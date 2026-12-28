package fuzzing

import (
	"testing"

	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/fuzzing/config"
	"github.com/stretchr/testify/assert"
)

func TestPrankPayableValueCheatCode(t *testing.T) {
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/cheat_codes/vm/prank_value.sol",
		configUpdates: func(config *config.ProjectConfig) {
			config.Fuzzing.TargetContracts = []string{"TestContract"}
			config.Fuzzing.Workers = 1
			config.Fuzzing.CallSequenceLength = 1
			config.Fuzzing.TestLimit = 1
			config.Fuzzing.Testing.PropertyTesting.Enabled = false
			config.Fuzzing.Testing.OptimizationTesting.Enabled = false
			config.Fuzzing.Testing.AssertionTesting.Enabled = true
			config.Fuzzing.TestChainConfig.CheatCodeConfig.CheatCodesEnabled = true
			config.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			// A plain revert can skip the balance assertions without being classified as a failed test.
			observed := false
			f.fuzzer.Hooks.CallSequenceTestFuncs = append(f.fuzzer.Hooks.CallSequenceTestFuncs,
				func(_ *FuzzerWorker, sequence calls.CallSequence) ([]ShrinkCallSequenceRequest, error) {
					if len(sequence) == 0 || sequence[len(sequence)-1].ChainReference == nil {
						return nil, nil
					}
					observed = true
					result := sequence[len(sequence)-1].ChainReference.MessageResults().ExecutionResult
					assert.NoError(f.t, result.Err)
					return nil, nil
				},
			)
			assert.NoError(f.t, f.fuzzer.Start())
			assert.True(f.t, observed, "expected a call to the payable prank fixture")
			assertFailedTestsExpected(f, false)
		},
	})
}
