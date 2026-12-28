package fuzzing

import (
	"errors"
	"testing"

	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa/fuzzing/config"
	"github.com/stretchr/testify/require"
)

func TestDeployedContracts(t *testing.T) {
	for _, all := range []bool{false, true} {
		runFuzzerTest(t, &fuzzerSolcFileTest{
			filePath: "testdata/contracts/deployments/testing_scope.sol",
			configUpdates: func(cfg *config.ProjectConfig) {
				cfg.Fuzzing.TargetContracts = []string{"TestContract"}
				cfg.Fuzzing.Testing.TestAllContracts = all
				cfg.Slither.UseSlither = false
			},
			method: func(fc *fuzzerTestContext) {
				t, runner := fc.t, fc.fuzzer
				_, err := runner.DeployedContracts()
				require.ErrorIs(t, err, ErrNoCampaignRunning)
				stop := errors.New("finished inspecting deployments")
				runner.Events.FuzzerStarting.Subscribe(func(FuzzerStartingEvent) error {
					contracts, err := runner.DeployedContracts()
					require.NoError(t, err)
					if all {
						require.Len(t, contracts, 2)
						require.Equal(t, "TestContractChild", contracts[1].Name)
					} else {
						require.Len(t, contracts, 1)
					}
					require.Equal(t, "TestContract", contracts[0].Name)
					require.True(t, common.IsHexAddress(contracts[0].Address))
					require.Equal(t, []DeployedContractMethod{
						{Signature: "failing_assertion_method(uint256)", StateMutability: "nonpayable"},
						{Signature: "property_failing_property_test_method()", StateMutability: "view"},
					}, contracts[0].Methods)

					contracts[0].Methods[0].Signature = "edited"
					again, err := runner.DeployedContracts()
					require.NoError(t, err)
					require.Equal(t, "failing_assertion_method(uint256)", again[0].Methods[0].Signature)
					runner.Stop()
					_, err = runner.DeployedContracts()
					require.ErrorIs(t, err, ErrNoCampaignRunning)
					return stop
				})
				require.ErrorIs(t, runner.Start(), stop)
				_, err = runner.DeployedContracts()
				require.ErrorIs(t, err, ErrNoCampaignRunning)
			},
		})
	}
}

func TestDeployedContractsDestroyedDuringSetup(t *testing.T) {
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/deployments/selfdestruct_init.sol",
		configUpdates: func(cfg *config.ProjectConfig) {
			cfg.Fuzzing.TargetContracts = []string{"InnerDeploymentFactory"}
			cfg.Fuzzing.Testing.TestAllContracts = true
			cfg.Slither.UseSlither = false
		},
		method: func(fc *fuzzerTestContext) {
			t, runner := fc.t, fc.fuzzer
			stop := errors.New("finished inspecting deployments")
			runner.Events.FuzzerStarting.Subscribe(func(FuzzerStartingEvent) error {
				contracts, err := runner.DeployedContracts()
				require.NoError(t, err)
				require.Len(t, contracts, 1)
				require.Equal(t, "InnerDeploymentFactory", contracts[0].Name)
				return stop
			})
			require.ErrorIs(t, runner.Start(), stop)
		},
	})
}
