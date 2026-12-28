package fuzzing

import (
	"math/rand"
	"testing"

	"github.com/crytic/medusa/chain"
	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/fuzzing/config"
	"github.com/crytic/medusa/fuzzing/valuegeneration"
	"github.com/stretchr/testify/assert"
)

// TestAssumeCancellation stops replay immediately, including at the rejection limit.
func TestAssumeCancellation(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		inputs                 []bool
		limit                  uint64
		cancelAt               int
		wantCalls, wantRejects uint64
	}{
		{"replay", []bool{true, true, true, true, false, true}, 0, 6, 4, 1},
		{"unlimited", []bool{false, false, false, false, false}, 0, 4, 0, 4},
		{"reject_boundary", []bool{false, false, false, false}, 3, 4, 0, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runFuzzerTest(t, &fuzzerSolcFileTest{
				filePath: "testdata/contracts/cheat_codes/vm/assume.sol",
				configUpdates: func(c *config.ProjectConfig) {
					c.Fuzzing.TargetContracts = []string{"TestContract"}
					c.Fuzzing.Workers = 1
					c.Fuzzing.CallSequenceLength = 5
					c.Fuzzing.TestLimit = 6
					c.Fuzzing.Timeout = 30
					c.Fuzzing.MaxAssumeRejects = tc.limit
					c.Fuzzing.Testing.TargetFunctionSignatures = []string{"TestContract.step(bool)"}
					c.Fuzzing.Testing.OptimizationTesting.Enabled = false
					c.Fuzzing.TestChainConfig.CheatCodeConfig.CheatCodesEnabled = true
					c.Slither.UseSlither = false
				},
				method: func(f *fuzzerTestContext) {
					orig := f.fuzzer.Hooks.NewCallSequenceGeneratorConfigFunc
					f.fuzzer.Hooks.NewCallSequenceGeneratorConfigFunc = func(fz *Fuzzer, vs *valuegeneration.ValueSet, r *rand.Rand) (*CallSequenceGeneratorConfig, error) {
						cfg, e := orig(fz, vs, r)
						if e != nil {
							return nil, e
						}
						cfg.ValueGenerator = &scriptedBoolValueGenerator{ValueGenerator: cfg.ValueGenerator, values: tc.inputs}
						return cfg, nil
					}
					txs := 0
					tests := 0
					f.fuzzer.Events.WorkerCreated.Subscribe(func(ev FuzzerWorkerCreatedEvent) error {
						ev.Worker.Events.FuzzerWorkerChainSetup.Subscribe(func(setup FuzzerWorkerChainSetupEvent) error {
							setup.Chain.Events.PendingBlockAddedTx.Subscribe(func(evt chain.PendingBlockAddedTxEvent) error {
								txs++
								if txs == tc.cancelAt {
									f.fuzzer.Terminate()
								}
								return nil
							})
							return nil
						})
						return nil
					})
					f.fuzzer.Hooks.CallSequenceTestFuncs = append(f.fuzzer.Hooks.CallSequenceTestFuncs, func(_ *FuzzerWorker, _ calls.CallSequence) ([]ShrinkCallSequenceRequest, error) {
						tests++
						return nil, nil
					})
					err := f.fuzzer.Start()
					assert.NoError(f.t, err)
					assert.Equal(f.t, tc.cancelAt, txs)
					assert.Equal(f.t, tc.wantCalls, f.fuzzer.metrics.CallsTested().Uint64())
					assert.Equal(f.t, tc.wantRejects, f.fuzzer.metrics.AssumeRejects().Uint64())
					assert.EqualValues(f.t, tc.wantCalls, tests)
				},
			})
		})
	}
}
