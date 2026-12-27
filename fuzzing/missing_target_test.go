package fuzzing

import (
	"testing"

	"github.com/crytic/medusa/compilation/types"
	"github.com/stretchr/testify/require"

	"github.com/crytic/medusa/fuzzing/config"
	"github.com/stretchr/testify/assert"
)

// TestUnknownTargetContractFails verifies that a target contract which is not in the compilation artifacts (e.g. a
// misspelled name) stops the fuzzer with an error instead of being skipped silently.
func TestUnknownTargetContractFails(t *testing.T) {
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/vm_tests/block_number_increasing.sol",
		configUpdates: func(config *config.ProjectConfig) {
			config.Fuzzing.TargetContracts = []string{"TestContract", "MisspelledContract"}
			config.Fuzzing.TestLimit = 1
			config.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			err := f.fuzzer.Start()
			assert.ErrorContains(f.t, err, "MisspelledContract was specified in the target contracts")
		},
	})
}

// TestDeploymentOrderAcrossCompilations keeps the resolvable targets and predeployments
// when a later compilation includes an unrelated contract with a missing dependency.
func TestDeploymentOrderAcrossCompilations(t *testing.T) {
	cfg, err := config.GetDefaultProjectConfig("")
	require.NoError(t, err)
	cfg.Fuzzing.TargetContracts = []string{"Target"}
	cfg.Fuzzing.PredeployedContracts = map[string]string{"Setup": "0x1234"}
	cfg.Slither.UseSlither = false
	f, err := NewFuzzer(*cfg)
	require.NoError(t, err)
	defaults, err := config.GetDefaultProjectConfig("crytic-compile")
	require.NoError(t, err)
	f.config.Compilation = defaults.Compilation
	add := func(contracts map[string]types.CompiledContract) {
		c := types.NewCompilation()
		c.SourcePathToArtifact["Target.sol"] = types.SourceArtifact{Contracts: contracts}
		c.SourceCode["Target.sol"] = []byte("contract Target {}")
		f.AddCompilationTargets([]types.Compilation{*c})
	}
	add(map[string]types.CompiledContract{
		"Target": {Kind: types.ContractKindContract},
		"Setup":  {Kind: types.ContractKindContract},
	})
	add(map[string]types.CompiledContract{
		"Unrelated": {Kind: types.ContractKindContract, LibraryPlaceholders: types.ParseBytecodeForPlaceholders("__$0123456789012345678901234567890123$__")},
	})
	assert.Equal(t, []string{"Setup", "Target"}, f.deploymentOrder)
}
