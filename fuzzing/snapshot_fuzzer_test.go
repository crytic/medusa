package fuzzing

import (
	"testing"

	"github.com/crytic/medusa/fuzzing/config"

	"github.com/crytic/medusa/chain"
	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSnapshotCheatCodeSafety(t *testing.T) {
	targets := []string{
		"testManagedBlockState()",
		"testSameScopeSnapshotThenOwnerRevert()",
		"testChildSnapshotExpiresOnRevert()",
		"testRollRestoresWhenChildReverts()",
		"testChildSnapshotUsedByParent()",
	}
	for _, target := range targets {
		t.Run(target, func(t *testing.T) {
			runFuzzerTest(t, &fuzzerSolcFileTest{
				filePath:      "testdata/contracts/cheat_codes/vm/snapshot_and_revert_to.sol",
				configUpdates: snapshotTestConfig(target),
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
					assertFailedTestsExpected(f, false)
				},
			})

		})
	}
}

func TestSnapshotCheatCodeRestoresDeploymentMetadata(t *testing.T) {
	tests := []struct {
		target          string
		expectedChanges int
	}{
		{target: "testDeploymentMetadataReverted()", expectedChanges: 0},
		{target: "testChildSnapshotUsedByParent()", expectedChanges: 1},
	}
	for _, test := range tests {
		t.Run(test.target, func(t *testing.T) {
			runSnapshotDeploymentMetadataCase(t, test.target, test.expectedChanges)
		})
	}
}

func runSnapshotDeploymentMetadataCase(t *testing.T, target string, expectedChanges int) {
	t.Helper()

	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath:      "testdata/contracts/cheat_codes/vm/snapshot_and_revert_to.sol",
		configUpdates: snapshotTestConfig(target),
		method: func(f *fuzzerTestContext) {
			addedEvents := 0
			removedEvents := 0
			f.fuzzer.Events.WorkerCreated.Subscribe(func(event FuzzerWorkerCreatedEvent) error {
				event.Worker.Events.FuzzerWorkerChainSetup.Subscribe(
					func(setupEvent FuzzerWorkerChainSetupEvent) error {
						setupEvent.Chain.Events.ContractDeploymentAddedEventEmitter.Subscribe(
							func(chain.ContractDeploymentsAddedEvent) error {
								addedEvents++
								return nil
							},
						)
						setupEvent.Chain.Events.ContractDeploymentRemovedEventEmitter.Subscribe(
							func(chain.ContractDeploymentsRemovedEvent) error {
								removedEvents++
								return nil
							},
						)
						return nil
					},
				)
				return nil
			})

			observedResult := false
			f.fuzzer.Hooks.CallSequenceTestFuncs = append(
				f.fuzzer.Hooks.CallSequenceTestFuncs,
				func(worker *FuzzerWorker, sequence calls.CallSequence) ([]ShrinkCallSequenceRequest, error) {
					if len(sequence) == 0 || sequence[len(sequence)-1].ChainReference == nil {
						return nil, nil
					}
					defer f.fuzzer.Stop()
					observedResult = true
					results := sequence[len(sequence)-1].ChainReference.MessageResults()
					assert.NoError(f.t, results.ExecutionResult.Err)
					assert.Len(f.t, results.ContractDeploymentChanges, expectedChanges)
					assert.Equal(f.t, expectedChanges > 0, worker.chain.HasPendingStateChanges())
					assert.Equal(f.t, expectedChanges, addedEvents)
					assert.Zero(f.t, removedEvents)
					for _, change := range results.ContractDeploymentChanges {
						assert.True(f.t, change.Creation)
						assert.False(f.t, change.SelfDestructed)
					}
					return nil, nil
				},
			)

			require.NoError(f.t, f.fuzzer.Start())
			require.True(f.t, observedResult)
			if expectedChanges == 0 {
				require.Zero(f.t, addedEvents)
				require.Zero(f.t, removedEvents)
			}
			assertFailedTestsExpected(f, false)
		},
	})
}

func snapshotTestConfig(targetMethod string) func(*config.ProjectConfig) {
	return func(projectConfig *config.ProjectConfig) {
		projectConfig.Fuzzing.TargetContracts = []string{"TestContract"}
		projectConfig.Fuzzing.Workers = 1
		projectConfig.Fuzzing.TestLimit = 100
		projectConfig.Fuzzing.CallSequenceLength = 1
		projectConfig.Fuzzing.Testing.TargetFunctionSignatures = []string{
			"TestContract." + targetMethod,
		}
		projectConfig.Fuzzing.Testing.PropertyTesting.Enabled = false
		projectConfig.Fuzzing.Testing.OptimizationTesting.Enabled = false
		projectConfig.Fuzzing.Testing.AssertionTesting.Enabled = true
		projectConfig.Fuzzing.TestChainConfig.CheatCodeConfig.CheatCodesEnabled = true
		projectConfig.Slither.UseSlither = false
	}
}
