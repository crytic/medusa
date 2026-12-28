package fuzzing

import (
	"testing"

	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/fuzzing/config"
	"github.com/stretchr/testify/assert"
)

// TestWorkerGetCode requires a successful call. An ordinary revert alone would not fail an assertion campaign.
func TestWorkerGetCode(t *testing.T) {
	for _, fixture := range []string{"get_code.sol", "get_code_linked.sol"} {
		runFuzzerTest(t, &fuzzerSolcFileTest{
			filePath: "testdata/contracts/cheat_codes/vm/" + fixture,
			configUpdates: func(cfg *config.ProjectConfig) {
				cfg.Fuzzing.Workers = 1
				cfg.Fuzzing.TestLimit = 5
				cfg.Fuzzing.TargetContracts = []string{"TestContract"}
				cfg.Fuzzing.Testing.TargetFunctionSignatures = []string{"TestContract.testGetCode()"}
				cfg.Fuzzing.TestChainConfig.CheatCodeConfig.CheatCodesEnabled = true
				cfg.Slither.UseSlither = false
			},
			method: func(f *fuzzerTestContext) {
				var executed bool
				f.fuzzer.Hooks.CallSequenceTestFuncs = append(f.fuzzer.Hooks.CallSequenceTestFuncs, func(_ *FuzzerWorker, seq calls.CallSequence) ([]ShrinkCallSequenceRequest, error) {
					if len(seq) > 0 && seq[len(seq)-1].ChainReference != nil {
						executed = true
						assert.NoError(f.t, seq[len(seq)-1].ChainReference.MessageResults().ExecutionResult.Err)
						f.fuzzer.Stop()
					}
					return nil, nil
				})
				assert.NoError(f.t, f.fuzzer.Start())
				assert.True(f.t, executed)
			},
		})
	}
}
