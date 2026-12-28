package fuzzing

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/crytic/medusa/utils"

	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa/chain"
	"github.com/crytic/medusa/events"
	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/fuzzing/executiontracer"
	"github.com/crytic/medusa/fuzzing/valuegeneration"

	"github.com/crytic/medusa/fuzzing/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestFuzzerHooks runs tests to ensure that fuzzer hooks can be modified externally on an API level.
func TestFuzzerHooks(t *testing.T) {
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/assertions/assert_immediate.sol",
		configUpdates: func(config *config.ProjectConfig) {
			config.Fuzzing.TargetContracts = []string{"TestContract"}
			config.Fuzzing.Testing.PropertyTesting.Enabled = false
			config.Fuzzing.Testing.OptimizationTesting.Enabled = false
			config.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			// Attach to fuzzer hooks which simply set a success state.
			var valueGenOk, chainSetupOk, callSeqTestFuncOk bool
			existingSeqGenConfigFunc := f.fuzzer.Hooks.NewCallSequenceGeneratorConfigFunc
			f.fuzzer.Hooks.NewCallSequenceGeneratorConfigFunc = func(fuzzer *Fuzzer, valueSet *valuegeneration.ValueSet, randomProvider *rand.Rand) (*CallSequenceGeneratorConfig, error) {
				valueGenOk = true
				return existingSeqGenConfigFunc(fuzzer, valueSet, randomProvider)
			}
			existingChainSetupFunc := f.fuzzer.Hooks.ChainSetupFunc
			f.fuzzer.Hooks.ChainSetupFunc = func(fuzzer *Fuzzer, testChain *chain.TestChain) (*executiontracer.ExecutionTrace, error) {
				chainSetupOk = true
				return existingChainSetupFunc(fuzzer, testChain)
			}
			f.fuzzer.Hooks.CallSequenceTestFuncs = append(f.fuzzer.Hooks.CallSequenceTestFuncs, func(worker *FuzzerWorker, callSequence calls.CallSequence) ([]ShrinkCallSequenceRequest, error) {
				callSeqTestFuncOk = true
				return make([]ShrinkCallSequenceRequest, 0), nil
			})

			// Start the fuzzer
			err := f.fuzzer.Start()
			assert.NoError(t, err)

			// Check for failed assertion tests.
			assertFailedTestsExpected(f, true)

			// Assert that our hooks worked
			assert.True(t, valueGenOk, "could not hook value generator func")
			assert.True(t, chainSetupOk, "could not hook chain setup func")
			assert.True(t, callSeqTestFuncOk, "could not hook call sequence test func")
		},
	})
}

// TestFuzzerCoverageDisabled ensures a fuzzing campaign can run without coverage tracing.
func TestFuzzerCoverageDisabled(t *testing.T) {
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/assertions/assert_immediate.sol",
		configUpdates: func(config *config.ProjectConfig) {
			config.Fuzzing.TargetContracts = []string{"TestContract"}
			config.Fuzzing.Workers = 1
			config.Fuzzing.TestLimit = 1
			config.Fuzzing.ShrinkLimit = 0
			config.Fuzzing.CallSequenceLength = 1
			config.Fuzzing.CoverageEnabled = false
			config.Fuzzing.CoverageFormats = nil
			config.Fuzzing.Testing.PropertyTesting.Enabled = false
			config.Fuzzing.Testing.OptimizationTesting.Enabled = false
			config.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			err := f.fuzzer.Start()
			require.NoError(t, err)
			assertFailedTestsExpected(f, true)
		},
	})
}

// TestSlitherPrinter runs slither and ensures that the constants are correctly added to the value set
func TestSlitherPrinter(t *testing.T) {
	expectedInts := []int64{
		123,  // value of `x`
		12,   // constant in testFuzz
		135,  // sum of 123 + 12
		456,  // value of `y`
		-123, // negative of 123
		-12,  // negative of 12
		-135, // negative of 135
		-456, // negative of 456
		0,    // the false in testFuzz is added as zero in the value set
		1,    // true is evaluated as 1
	}
	expectedAddrs := []common.Address{
		common.HexToAddress("0"),
	}
	expectedStrings := []string{
		"Hello World!",
	}
	// We actually don't need to start the fuzzer and only care about the instantiation of the fuzzer
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/slither/slither.sol",
		configUpdates: func(config *config.ProjectConfig) {
			config.Fuzzing.TargetContracts = []string{"TestContract"}
		},
		method: func(f *fuzzerTestContext) {
			// Look through the value set to make sure all the ints, addrs, and strings are in there

			// Check for ints
			for _, x := range expectedInts {
				assert.True(t, f.fuzzer.baseValueSet.ContainsInteger(new(big.Int).SetInt64(x)))
			}
			// Check for addresses
			for _, addr := range expectedAddrs {
				assert.True(t, f.fuzzer.baseValueSet.ContainsAddress(addr))
			}
			// Check for strings
			for _, str := range expectedStrings {
				assert.True(t, f.fuzzer.baseValueSet.ContainsString(str))
			}
		},
	})
}

// TestFuzzerReturnsWorkerErrors ensures an error which aborts the fuzzing campaign is returned to the caller.
func TestFuzzerReturnsWorkerErrors(t *testing.T) {
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/optimizations/optimize.sol",
		configUpdates: func(config *config.ProjectConfig) {
			config.Fuzzing.TargetContracts = []string{"TestContract"}
			config.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			workerErr := errors.New("worker error")
			f.fuzzer.Hooks.CallSequenceTestFuncs = append(f.fuzzer.Hooks.CallSequenceTestFuncs, func(worker *FuzzerWorker, callSequence calls.CallSequence) ([]ShrinkCallSequenceRequest, error) {
				return nil, workerErr
			})
			assert.ErrorIs(t, f.fuzzer.Start(), workerErr)
		},
	})
}

// TestAssertionMode runs tests to ensure that assertion testing behaves as expected.
func TestAssertionMode(t *testing.T) {
	filePaths := []string{
		"testdata/contracts/assertions/assert_immediate.sol",
		"testdata/contracts/assertions/assert_even_number.sol",
		"testdata/contracts/assertions/assert_arithmetic_underflow.sol",
		"testdata/contracts/assertions/assert_divide_by_zero.sol",
		"testdata/contracts/assertions/assert_enum_type_conversion_outofbounds.sol",
		"testdata/contracts/assertions/assert_incorrect_storage_access.sol",
		"testdata/contracts/assertions/assert_pop_empty_array.sol",
		"testdata/contracts/assertions/assert_outofbounds_array_access.sol",
		"testdata/contracts/assertions/assert_allocate_too_much_memory.sol",
		"testdata/contracts/assertions/assert_call_uninitialized_variable.sol",
		"testdata/contracts/assertions/assert_constant_method.sol",
		"testdata/contracts/assertions/assert_fallback_receive.sol",
	}
	for _, filePath := range filePaths {
		runFuzzerTest(t, &fuzzerSolcFileTest{
			filePath: filePath,
			configUpdates: func(config *config.ProjectConfig) {
				config.Fuzzing.TargetContracts = []string{"TestContract"}
				config.Fuzzing.Testing.AssertionTesting.PanicCodeConfig.FailOnAssertion = true
				config.Fuzzing.Testing.AssertionTesting.PanicCodeConfig.FailOnAllocateTooMuchMemory = true
				config.Fuzzing.Testing.AssertionTesting.PanicCodeConfig.FailOnArithmeticUnderflow = true
				config.Fuzzing.Testing.AssertionTesting.PanicCodeConfig.FailOnCallUninitializedVariable = true
				config.Fuzzing.Testing.AssertionTesting.PanicCodeConfig.FailOnEnumTypeConversionOutOfBounds = true
				config.Fuzzing.Testing.AssertionTesting.PanicCodeConfig.FailOnDivideByZero = true
				config.Fuzzing.Testing.AssertionTesting.PanicCodeConfig.FailOnIncorrectStorageAccess = true
				config.Fuzzing.Testing.AssertionTesting.PanicCodeConfig.FailOnOutOfBoundsArrayAccess = true
				config.Fuzzing.Testing.AssertionTesting.PanicCodeConfig.FailOnPopEmptyArray = true
				config.Fuzzing.Testing.PropertyTesting.Enabled = false
				config.Fuzzing.Testing.TestViewMethods = true
				config.Fuzzing.Testing.OptimizationTesting.Enabled = false
				config.Slither.UseSlither = false
			},
			method: func(f *fuzzerTestContext) {
				// Start the fuzzer
				err := f.fuzzer.Start()
				assert.NoError(t, err)
				// Check for failed assertion tests.
				assertFailedTestsExpected(f, true)
			},
		})
	}
}

// TestAssertionsNotRequire runs a test to ensure require and revert statements are not mistaken for assert statements.
// It runs tests against a contract which immediately makes these statements and expects to find no errors before
// timing out.
func TestAssertionsNotRequire(t *testing.T) {
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/assertions/assert_not_require.sol",
		configUpdates: func(config *config.ProjectConfig) {
			config.Fuzzing.TargetContracts = []string{"TestContract"}
			config.Fuzzing.TestLimit = 500
			config.Fuzzing.Testing.PropertyTesting.Enabled = false
			config.Fuzzing.Testing.OptimizationTesting.Enabled = false
			config.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			// Start the fuzzer
			err := f.fuzzer.Start()
			assert.NoError(t, err)

			// Check for failed assertion tests. We expect none.
			assertFailedTestsExpected(f, false)
		},
	})
}

// TestAssertionsAndProperties runs a test to property testing and assertion testing can both run in parallel.
// This test does not stop on first failure and expects a failure from each after timeout.
func TestAssertionsAndProperties(t *testing.T) {
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/assertions/assert_and_property_test.sol",
		configUpdates: func(config *config.ProjectConfig) {
			config.Fuzzing.TargetContracts = []string{"TestContract"}
			config.Fuzzing.TestLimit = 500
			config.Fuzzing.Testing.StopOnFailedTest = false
			config.Fuzzing.Testing.OptimizationTesting.Enabled = false
			config.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			// Start the fuzzer
			err := f.fuzzer.Start()
			assert.NoError(t, err)

			// Check for failed assertion tests. We expect none.
			assert.EqualValues(f.t, 2, len(f.fuzzer.TestCasesWithStatus(TestCaseStatusFailed)), "Expected one failure from a property test, and one failure from an assertion test.")
		},
	})
}

// TestOptimizationMode runs a test to ensure that optimization mode works as expected
func TestOptimizationMode(t *testing.T) {
	filePaths := []string{
		"testdata/contracts/optimizations/optimize.sol",
	}
	for _, filePath := range filePaths {
		runFuzzerTest(t, &fuzzerSolcFileTest{
			filePath: filePath,
			configUpdates: func(config *config.ProjectConfig) {
				config.Fuzzing.TargetContracts = []string{"TestContract"}
				config.Fuzzing.TestLimit = 10_000 // this test should expose a failure quickly.
				config.Fuzzing.Testing.PropertyTesting.Enabled = false
				config.Fuzzing.Testing.AssertionTesting.Enabled = false
				config.Slither.UseSlither = false
			},
			method: func(f *fuzzerTestContext) {
				// Start the fuzzer
				err := f.fuzzer.Start()
				assert.NoError(t, err)

				// Check the value found for optimization test
				var testCases = f.fuzzer.TestCasesWithStatus(TestCaseStatusPassed)
				for _, testCase := range testCases {
					if optimizationTestCase, ok := testCase.(*OptimizationTestCase); ok {
						assert.EqualValues(t, optimizationTestCase.Value().Cmp(big.NewInt(4241)), 0)
					}
				}
			},
		})
	}
}

// TestChainBehaviour runs tests to ensure the chain behaves as expected.
func TestChainBehaviour(t *testing.T) {
	// Run a test to simulate out of gas errors to make sure its handled well by the Chain and does not panic.
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/chain/tx_out_of_gas.sol",
		configUpdates: func(config *config.ProjectConfig) {
			config.Fuzzing.TargetContracts = []string{"TestContract"}
			config.Fuzzing.Workers = 1
			config.Fuzzing.TestLimit = uint64(config.Fuzzing.CallSequenceLength) // we just need a few oog txs to test
			config.Fuzzing.Timeout = 10                                          // to be safe, we set a 10s timeout
			config.Fuzzing.TransactionGasLimit = 500000                          // we set this low, so contract execution runs out of gas earlier.
			config.Fuzzing.Testing.AssertionTesting.Enabled = false
			config.Fuzzing.Testing.OptimizationTesting.Enabled = false
			config.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			// Start the fuzzer
			err := f.fuzzer.Start()
			assert.NoError(t, err)

			// Assert that we should not have failures.
			assertFailedTestsExpected(f, false)
		},
	})
}

// TestCheatCodes runs tests to ensure that vm extensions ("cheat codes") are working as intended.
func TestCheatCodes(t *testing.T) {
	filePaths := []string{
		"testdata/contracts/cheat_codes/utils/addr.sol",
		"testdata/contracts/cheat_codes/utils/to_string.sol",
		"testdata/contracts/cheat_codes/utils/sign.sol",
		"testdata/contracts/cheat_codes/utils/parse.sol",
		"testdata/contracts/cheat_codes/vm/snapshot_and_revert_to.sol",
		"testdata/contracts/cheat_codes/vm/coinbase.sol",
		"testdata/contracts/cheat_codes/vm/coinbase_permanent.sol",
		"testdata/contracts/cheat_codes/vm/chain_id.sol",
		"testdata/contracts/cheat_codes/vm/deal.sol",
		"testdata/contracts/cheat_codes/vm/difficulty.sol",
		"testdata/contracts/cheat_codes/vm/etch.sol",
		"testdata/contracts/cheat_codes/vm/fee.sol",
		"testdata/contracts/cheat_codes/vm/fee_permanent.sol",
		"testdata/contracts/cheat_codes/vm/prank.sol",
		"testdata/contracts/cheat_codes/vm/roll.sol",
		"testdata/contracts/cheat_codes/vm/roll_permanent.sol",
		"testdata/contracts/cheat_codes/vm/roll_revert.sol",
		"testdata/contracts/cheat_codes/vm/start_prank.sol",
		//"testdata/contracts/cheat_codes/vm/start_prank_delegate.sol", // TODO: Enable when startPrank `delegateCall` flag supported.
		"testdata/contracts/cheat_codes/vm/store_load.sol",
		"testdata/contracts/cheat_codes/vm/warp.sol",
		"testdata/contracts/cheat_codes/vm/warp_permanent.sol",
		"testdata/contracts/cheat_codes/vm/prevrandao.sol",
		"testdata/contracts/cheat_codes/vm/get_code.sol",
		"testdata/contracts/cheat_codes/vm/assume.sol",
	}

	// FFI test will fail on Windows because "echo" is a shell command, not a system command, so we diverge these
	// tests.
	if utils.IsWindowsEnvironment() {
		filePaths = append(filePaths,
			"testdata/contracts/cheat_codes/utils/ffi_windows.sol",
		)
	} else {
		filePaths = append(filePaths,
			"testdata/contracts/cheat_codes/utils/ffi_unix.sol",
		)
	}

	for _, filePath := range filePaths {
		runFuzzerTest(t, &fuzzerSolcFileTest{
			filePath: filePath,
			configUpdates: func(config *config.ProjectConfig) {
				config.Fuzzing.TargetContracts = []string{"TestContract"}

				// some tests require full sequence + revert to test fully
				config.Fuzzing.Workers = 3
				config.Fuzzing.TestLimit = uint64(config.Fuzzing.CallSequenceLength*config.Fuzzing.Workers) * 3

				// enable assertion testing only
				config.Fuzzing.Testing.PropertyTesting.Enabled = false
				config.Fuzzing.Testing.OptimizationTesting.Enabled = false
				config.Fuzzing.Testing.AssertionTesting.Enabled = true

				config.Fuzzing.TestChainConfig.CheatCodeConfig.CheatCodesEnabled = true
				config.Fuzzing.TestChainConfig.CheatCodeConfig.EnableFFI = true
				config.Slither.UseSlither = false
			},
			method: func(f *fuzzerTestContext) {
				// Start the fuzzer
				err := f.fuzzer.Start()
				assert.NoError(t, err)

				// Check for failed assertion tests.
				assertFailedTestsExpected(f, false)
			},
		})
	}
}

type scriptedBoolValueGenerator struct {
	valuegeneration.ValueGenerator
	values []bool
	index  int
}

func (g *scriptedBoolValueGenerator) GenerateBool() bool {
	if g.index >= len(g.values) {
		return true
	}
	value := g.values[g.index]
	g.index++
	return value
}

func (g *scriptedBoolValueGenerator) GenerateInteger(bool, int) *big.Int {
	return big.NewInt(0)
}

// TestAssumeCheatCode verifies accepted inputs, rejected inputs, and same-depth replacement.
func TestAssumeCheatCode(t *testing.T) {
	const filePath = "testdata/contracts/cheat_codes/vm/assume.sol"

	t.Run("true condition continues", func(t *testing.T) {
		runFuzzerTest(t, &fuzzerSolcFileTest{
			filePath: filePath,
			configUpdates: func(config *config.ProjectConfig) {
				config.Fuzzing.TargetContracts = []string{"TestContract"}
				config.Fuzzing.Workers = 1
				config.Fuzzing.CallSequenceLength = 1
				config.Fuzzing.Testing.TargetFunctionSignatures = []string{"TestContract.assumeTrue()"}
				config.Fuzzing.Testing.OptimizationTesting.Enabled = false
				config.Fuzzing.TestChainConfig.CheatCodeConfig.CheatCodesEnabled = true
				config.Slither.UseSlither = false
			},
			method: func(f *fuzzerTestContext) {
				f.fuzzer.Hooks.CallSequenceTestFuncs = append(
					f.fuzzer.Hooks.CallSequenceTestFuncs,
					func(_ *FuzzerWorker, _ calls.CallSequence) ([]ShrinkCallSequenceRequest, error) {
						f.fuzzer.Stop()
						return nil, nil
					},
				)

				err := f.fuzzer.Start()
				assert.NoError(f.t, err)
				assertFailedTestsExpected(f, false)
				assert.Positive(f.t, f.fuzzer.metrics.CallsTested().Uint64())
				assert.Zero(f.t, f.fuzzer.metrics.AssumeRejects().Uint64())
			},
		})
	})

	t.Run("retries rejected depth and preserves prefix", func(t *testing.T) {
		runFuzzerTest(t, &fuzzerSolcFileTest{
			filePath: filePath,
			configUpdates: func(config *config.ProjectConfig) {
				config.Fuzzing.TargetContracts = []string{"TestContract"}
				config.Fuzzing.Workers = 1
				config.Fuzzing.Timeout = 5
				config.Fuzzing.CallSequenceLength = 3
				config.Fuzzing.MaxAssumeRejects = 3
				config.Fuzzing.Testing.TargetFunctionSignatures = []string{"TestContract.step(bool)"}
				config.Fuzzing.Testing.OptimizationTesting.Enabled = false
				config.Fuzzing.TestChainConfig.CheatCodeConfig.CheatCodesEnabled = true
				config.Slither.UseSlither = false
			},
			method: func(f *fuzzerTestContext) {
				newGeneratorConfig := f.fuzzer.Hooks.NewCallSequenceGeneratorConfigFunc
				f.fuzzer.Hooks.NewCallSequenceGeneratorConfigFunc = func(
					fuzzer *Fuzzer,
					valueSet *valuegeneration.ValueSet,
					randomProvider *rand.Rand,
				) (*CallSequenceGeneratorConfig, error) {
					generatorConfig, err := newGeneratorConfig(fuzzer, valueSet, randomProvider)
					if err != nil {
						return nil, err
					}
					generatorConfig.ValueGenerator = &scriptedBoolValueGenerator{
						ValueGenerator: generatorConfig.ValueGenerator,
						values:         []bool{true, true, false, false, true},
					}
					return generatorConfig, nil
				}

				acceptedReturnValues := make([]uint64, 0, 3)
				pendingMessageCounts := make([]int, 0, 3)
				f.fuzzer.Hooks.CallSequenceTestFuncs = append(
					f.fuzzer.Hooks.CallSequenceTestFuncs,
					func(worker *FuzzerWorker, sequence calls.CallSequence) ([]ShrinkCallSequenceRequest, error) {
						decoded, err := sequence[len(sequence)-1].DecodedReturnValues()
						assert.NoError(f.t, err)
						if len(decoded) == 1 {
							acceptedReturnValues = append(
								acceptedReturnValues,
								decoded[0].(*big.Int).Uint64(),
							)
						}
						pendingMessageCounts = append(
							pendingMessageCounts,
							len(worker.chain.PendingBlock().MessageResults),
						)
						if len(sequence) == 3 {
							f.fuzzer.Stop()
						}
						return nil, nil
					},
				)

				err := f.fuzzer.Start()
				assert.NoError(f.t, err)
				assert.Equal(f.t, []uint64{1, 2, 3}, acceptedReturnValues)
				assert.Equal(f.t, []int{1, 2, 3}, pendingMessageCounts)
				assert.EqualValues(f.t, 3, f.fuzzer.metrics.CallsTested().Uint64())
				assert.EqualValues(f.t, 2, f.fuzzer.metrics.AssumeRejects().Uint64())
				assertFailedTestsExpected(f, false)
			},
		})
	})

	t.Run("false condition rejects", func(t *testing.T) {
		runFuzzerTest(t, &fuzzerSolcFileTest{
			filePath: filePath,
			configUpdates: func(config *config.ProjectConfig) {
				config.Fuzzing.TargetContracts = []string{"TestContract"}
				config.Fuzzing.Workers = 1
				config.Fuzzing.Timeout = 5
				config.Fuzzing.TestLimit = 1
				config.Fuzzing.CallSequenceLength = 1
				config.Fuzzing.MaxAssumeRejects = 3
				config.Fuzzing.Testing.TargetFunctionSignatures = []string{"TestContract.assumeFalse()"}
				config.Fuzzing.Testing.OptimizationTesting.Enabled = false
				config.Fuzzing.TestChainConfig.CheatCodeConfig.CheatCodesEnabled = true
				config.Slither.UseSlither = false
			},
			method: func(f *fuzzerTestContext) {
				callSequenceTestCount := 0
				f.fuzzer.Hooks.CallSequenceTestFuncs = append(
					f.fuzzer.Hooks.CallSequenceTestFuncs,
					func(_ *FuzzerWorker, _ calls.CallSequence) ([]ShrinkCallSequenceRequest, error) {
						callSequenceTestCount++
						return nil, nil
					},
				)

				err := f.fuzzer.Start()
				assert.ErrorContains(
					f.t,
					err,
					"vm.assume rejected too many inputs while generating one call sequence (3 allowed)",
				)
				assert.Zero(f.t, f.fuzzer.metrics.CallsTested().Uint64())
				assert.EqualValues(f.t, 4, f.fuzzer.metrics.AssumeRejects().Uint64())
				assert.Zero(f.t, callSequenceTestCount)
				assertFailedTestsExpected(f, false)
				assertCorpusCallSequencesCollected(f, false)
			},
		})
	})

	t.Run("disabled reject limit still respects timeout", func(t *testing.T) {
		runFuzzerTest(t, &fuzzerSolcFileTest{
			filePath: filePath,
			configUpdates: func(config *config.ProjectConfig) {
				config.Fuzzing.TargetContracts = []string{"TestContract"}
				config.Fuzzing.Workers = 1
				config.Fuzzing.Timeout = 1
				config.Fuzzing.CallSequenceLength = 1
				config.Fuzzing.MaxAssumeRejects = 0
				config.Fuzzing.Testing.TargetFunctionSignatures = []string{"TestContract.assumeFalse()"}
				config.Fuzzing.Testing.OptimizationTesting.Enabled = false
				config.Fuzzing.TestChainConfig.CheatCodeConfig.CheatCodesEnabled = true
				config.Slither.UseSlither = false
			},
			method: func(f *fuzzerTestContext) {
				err := f.fuzzer.Start()
				assert.NoError(f.t, err)
				assert.Zero(f.t, f.fuzzer.metrics.CallsTested().Uint64())
				assert.Positive(f.t, f.fuzzer.metrics.AssumeRejects().Uint64())
				assertFailedTestsExpected(f, false)
			},
		})
	})

	t.Run("rejected shrink candidate skips verification and corpus", func(t *testing.T) {
		runFuzzerTest(t, &fuzzerSolcFileTest{
			filePath: filePath,
			configUpdates: func(config *config.ProjectConfig) {
				config.Fuzzing.TargetContracts = []string{"TestContract"}
				config.Fuzzing.Workers = 1
				config.Fuzzing.Timeout = 5
				config.Fuzzing.CallSequenceLength = 1
				config.Fuzzing.Testing.TargetFunctionSignatures = []string{"TestContract.step(bool)"}
				config.Fuzzing.Testing.OptimizationTesting.Enabled = false
				config.Fuzzing.TestChainConfig.CheatCodeConfig.CheatCodesEnabled = true
				config.Slither.UseSlither = false
			},
			method: func(f *fuzzerTestContext) {
				newGeneratorConfig := f.fuzzer.Hooks.NewCallSequenceGeneratorConfigFunc
				f.fuzzer.Hooks.NewCallSequenceGeneratorConfigFunc = func(
					fuzzer *Fuzzer,
					valueSet *valuegeneration.ValueSet,
					randomProvider *rand.Rand,
				) (*CallSequenceGeneratorConfig, error) {
					generatorConfig, err := newGeneratorConfig(fuzzer, valueSet, randomProvider)
					if err != nil {
						return nil, err
					}
					generatorConfig.ValueGenerator = &scriptedBoolValueGenerator{
						ValueGenerator: generatorConfig.ValueGenerator,
						values:         []bool{true},
					}
					return generatorConfig, nil
				}

				shrinkTestRan := false
				verifierCalls := 0
				f.fuzzer.Events.WorkerCreated.Subscribe(func(event FuzzerWorkerCreatedEvent) error {
					event.Worker.Events.CallSequenceTested.Subscribe(
						func(event FuzzerWorkerCallSequenceTestedEvent) error {
							if shrinkTestRan {
								return nil
							}
							shrinkTestRan = true

							candidate, err := event.Worker.sequenceGenerator.baseSequence[0].Clone()
							if err != nil {
								return err
							}
							candidate.Call.DataAbiValues.InputValues[0] = false
							candidate.Call.WithDataAbiValues(candidate.Call.DataAbiValues)

							corpusBefore, testResultsBefore := f.fuzzer.corpus.CallSequenceEntryCount()
							rejectsBefore := f.fuzzer.metrics.AssumeRejects().Uint64()
							valid, err := event.Worker.testShrunkenCallSequence(
								calls.CallSequence{candidate},
								ShrinkCallSequenceRequest{
									VerifierFunction: func(*FuzzerWorker, calls.CallSequence) (bool, error) {
										verifierCalls++
										return true, nil
									},
								},
							)
							if err != nil {
								return err
							}
							corpusAfter, testResultsAfter := f.fuzzer.corpus.CallSequenceEntryCount()

							assert.False(f.t, valid)
							assert.Equal(f.t, corpusBefore, corpusAfter)
							assert.Equal(f.t, testResultsBefore, testResultsAfter)
							assert.Equal(f.t, rejectsBefore, f.fuzzer.metrics.AssumeRejects().Uint64())
							f.fuzzer.Stop()
							return nil
						},
					)
					return nil
				})

				err := f.fuzzer.Start()
				assert.NoError(f.t, err)
				assert.True(f.t, shrinkTestRan)
				assert.Zero(f.t, verifierCalls)
				assertFailedTestsExpected(f, false)
			},
		})
	})
}

// TestAssertCheatCodes runs tests to ensure that vm extensions ("cheat codes") that perform assertions are working as intended.
func TestAssertCheatCodes(t *testing.T) {
	filePath := "testdata/contracts/cheat_codes/vm/assertions.sol"

	configUpdates := func(config *config.ProjectConfig) {
		config.Fuzzing.TargetContracts = []string{"TestContract"}

		config.Fuzzing.Workers = 1
		config.Fuzzing.TestLimit = 100 // this test should expose a failure quickly.

		// enable assertion testing only
		config.Fuzzing.Testing.PropertyTesting.Enabled = false
		config.Fuzzing.Testing.OptimizationTesting.Enabled = false
		config.Fuzzing.Testing.AssertionTesting.Enabled = true

		config.Fuzzing.TestChainConfig.CheatCodeConfig.CheatCodesEnabled = true
		config.Fuzzing.TestChainConfig.CheatCodeConfig.EnableFFI = true
		config.Slither.UseSlither = false
	}

	// test() exercises all passing cheatcode assertions and should not trigger any failures.
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: filePath,
		configUpdates: func(config *config.ProjectConfig) {
			configUpdates(config)
			config.Fuzzing.Testing.TargetFunctionSignatures = []string{"TestContract.test()"}
		},
		method: func(f *fuzzerTestContext) {
			err := f.fuzzer.Start()
			assert.NoError(t, err)

			assertFailedTestsExpected(f, false)
		},
	})

	// assertions.sol contains testFail* methods that are expected to trigger assertion failures.
	// Run one test per failing method to verify each cheatcode assertion fails as expected.
	for _, targetMethod := range []string{"testFailAsserttrue()", "testFailAssertEq()", "testFailAssertLt()"} {
		targetMethod := targetMethod
		runFuzzerTest(t, &fuzzerSolcFileTest{
			filePath: filePath,
			configUpdates: func(config *config.ProjectConfig) {
				configUpdates(config)
				config.Fuzzing.Testing.TargetFunctionSignatures = []string{"TestContract." + targetMethod}
			},
			method: func(f *fuzzerTestContext) {
				err := f.fuzzer.Start()
				assert.NoError(t, err)

				assertFailedTestsExpected(f, true)
			},
		})
	}
}

// TestConsoleLog tests the console.log precompile contract by logging a variety of different primitive types and
// then failing. The execution trace for the failing call sequence should hold the various logs.
func TestConsoleLog(t *testing.T) {
	// These are the logs that should show up in the execution trace
	expectedLogs := []string{
		"2",
		"68656c6c6f20776f726c64", // This is "hello world" in hex
		"62797465",               // This is "byte" in hex
		"i is 2",
		"% bool is true, addr is 0x0000000000000000000000000000000000000000, u is 100",
	}

	filePaths := []string{
		"testdata/contracts/cheat_codes/console_log/console_log.sol",
	}
	for _, filePath := range filePaths {
		runFuzzerTest(t, &fuzzerSolcFileTest{
			filePath: filePath,
			configUpdates: func(config *config.ProjectConfig) {
				config.Fuzzing.TargetContracts = []string{"TestContract"}
				config.Fuzzing.TestLimit = 10000
				config.Fuzzing.Testing.PropertyTesting.Enabled = false
				config.Fuzzing.Testing.OptimizationTesting.Enabled = false
				config.Slither.UseSlither = false
			},
			method: func(f *fuzzerTestContext) {
				// Start the fuzzer
				err := f.fuzzer.Start()
				assert.NoError(t, err)

				// Check for failed assertion tests.
				failedTestCase := f.fuzzer.TestCasesWithStatus(TestCaseStatusFailed)
				assert.NotEmpty(t, failedTestCase, "expected to have failed test cases")

				// Obtain our first failed test case, get the message, and verify it contains our assertion failed.
				failingSequence := *failedTestCase[0].CallSequence()
				assert.NotEmpty(t, failingSequence, "expected to have calls in the call sequence failing an assertion test")

				// Obtain the last call
				lastCall := failingSequence[len(failingSequence)-1]
				assert.NotNilf(t, lastCall.ExecutionTrace, "expected to have an execution trace attached to call sequence for this test")

				// Get the execution trace message
				executionTraceMsg := lastCall.ExecutionTrace.Log().String()

				// Verify it contains all expected logs
				for _, expectedLog := range expectedLogs {
					assert.Contains(t, executionTraceMsg, expectedLog)
				}
			},
		})
	}
}

// TestDeploymentsInnerDeployments runs tests to ensure dynamically deployed contracts are detected by the Fuzzer and
// their properties are tested appropriately.
func TestDeploymentsInnerDeployments(t *testing.T) {
	// These contracts provide functions to deploy inner contracts which have properties that will produce a failure.
	filePaths := []string{
		"testdata/contracts/deployments/inner_deployment.sol",
		"testdata/contracts/deployments/inner_inner_deployment.sol",
	}
	for _, filePath := range filePaths {
		runFuzzerTest(t, &fuzzerSolcFileTest{
			filePath: filePath,
			configUpdates: func(config *config.ProjectConfig) {
				config.Fuzzing.TargetContracts = []string{"InnerDeploymentFactory"}
				config.Fuzzing.TestLimit = 1_000 // this test should expose a failure quickly.
				config.Fuzzing.Testing.StopOnFailedContractMatching = true
				config.Fuzzing.Testing.TestAllContracts = true // test dynamically deployed contracts
				config.Fuzzing.Testing.AssertionTesting.Enabled = false
				config.Fuzzing.Testing.OptimizationTesting.Enabled = false
				config.Slither.UseSlither = false
			},
			method: func(f *fuzzerTestContext) {
				// Start the fuzzer
				err := f.fuzzer.Start()
				assert.NoError(t, err)

				// Check for any failed tests and verify coverage was captured
				assertFailedTestsExpected(f, true)
				assertCorpusCallSequencesCollected(f, true)
			},
		})
	}

	// This contract deploys an inner contract upon construction, which contains properties that will produce a failure.
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/deployments/inner_deployment_on_construction.sol",
		configUpdates: func(config *config.ProjectConfig) {
			config.Fuzzing.TargetContracts = []string{"InnerDeploymentFactory"}
			config.Fuzzing.TestLimit = 1_000 // this test should expose a failure quickly.
			config.Fuzzing.Testing.StopOnFailedContractMatching = true
			config.Fuzzing.Testing.TestAllContracts = true // test dynamically deployed contracts
			config.Fuzzing.Testing.AssertionTesting.Enabled = false
			config.Fuzzing.Testing.OptimizationTesting.Enabled = false
			config.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			// Start the fuzzer
			err := f.fuzzer.Start()
			assert.NoError(t, err)

			// Check to see if there are any failures
			assertFailedTestsExpected(f, true)
		},
	})
}

// TestDeploymentsInternalLibrary runs a test to ensure internal libraries behave correctly.
func TestDeploymentsInternalLibrary(t *testing.T) {
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/deployments/internal_library.sol",
		configUpdates: func(config *config.ProjectConfig) {
			config.Fuzzing.TargetContracts = []string{"TestInternalLibrary"}
			config.Fuzzing.TestLimit = 100 // this test should expose a failure quickly.
			config.Fuzzing.Testing.AssertionTesting.Enabled = false
			config.Fuzzing.Testing.OptimizationTesting.Enabled = false
			config.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			// Start the fuzzer
			err := f.fuzzer.Start()
			assert.NoError(t, err)

			// Check for any failed tests and verify coverage was captured
			assertFailedTestsExpected(f, false)
			assertCorpusCallSequencesCollected(f, true)
		},
	})
}

// TestDeploymentsWithPredeploy runs a test to ensure that predeployed contracts are instantiated correctly.
func TestDeploymentsWithPredeploy(t *testing.T) {
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/deployments/predeploy_contract.sol",
		configUpdates: func(pkgConfig *config.ProjectConfig) {
			pkgConfig.Fuzzing.TargetContracts = []string{"TestContract"}
			pkgConfig.Fuzzing.TargetContractsBalances = []*config.ContractBalance{{Int: *big.NewInt(1)}}
			pkgConfig.Fuzzing.TestLimit = 1000 // this test should expose a failure immediately
			pkgConfig.Fuzzing.Testing.PropertyTesting.Enabled = false
			pkgConfig.Fuzzing.Testing.OptimizationTesting.Enabled = false
			pkgConfig.Fuzzing.PredeployedContracts = map[string]string{"PredeployContract": "0x1234"}
			pkgConfig.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			// Start the fuzzer
			err := f.fuzzer.Start()
			assert.NoError(t, err)

			// Check for any failed tests and verify coverage was captured
			assertFailedTestsExpected(f, true)
			assertCorpusCallSequencesCollected(f, true)
		},
	})
}

// TestGenesisStateContractFuzzing verifies that a contract loaded from a genesis state file is correctly
// registered and fuzzed. It simulates the workflow where a contract was deployed outside of Medusa (e.g.,
// via a Foundry script) and its state was captured with `cast rpc anvil_dumpState`. The test confirms
// that the fuzzer finds the same assertion failure it would find when deploying the contract normally.
func TestGenesisStateContractFuzzing(t *testing.T) {
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/assertions/assert_immediate.sol",
		configUpdates: func(cfg *config.ProjectConfig) {
			cfg.Fuzzing.TargetContracts = []string{"TestContract"}
			cfg.Fuzzing.Testing.PropertyTesting.Enabled = false
			cfg.Fuzzing.Testing.OptimizationTesting.Enabled = false
			cfg.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			// Pull the compiled runtime bytecode for TestContract so we can inject it into a
			// genesis state file, simulating the bytecode an anvil_dumpState snapshot would contain.
			// RuntimeBytecode is already raw bytes after compilation (no library placeholders), so
			// we encode it as a 0x-prefixed hex string that hexutil.Bytes (used by the genesis loader) accepts.
			var codeHex string
			for _, contract := range f.fuzzer.contractDefinitions {
				if contract.Name() == "TestContract" {
					codeHex = "0x" + hex.EncodeToString(contract.CompiledContract().RuntimeBytecode)
					break
				}
			}
			require.NotEmpty(t, codeHex, "TestContract runtime bytecode not found in compiled artifacts")

			// Build a plain-accounts genesis state JSON with TestContract pre-deployed at a
			// deterministic address. This is the format that LoadGenesisAllocFromFile accepts.
			const genesisAddr = "0x5FbDB2315678afecb367f032d93F642f64180aa3"
			genesisState := map[string]any{
				genesisAddr: map[string]any{
					"balance": "0x0",
					"nonce":   "0x1",
					"code":    codeHex,
				},
			}
			genesisJSON, err := json.Marshal(genesisState)
			require.NoError(t, err)

			genesisFile := filepath.Join(t.TempDir(), "genesis_state.json")
			err = os.WriteFile(genesisFile, genesisJSON, 0o644)
			require.NoError(t, err)

			// Wire up the genesis config. TestContract is in TargetContracts so the test providers
			// register it; GenesisContractMappings binds its ABI to the pre-deployed address and
			// prevents a second deployment.
			f.fuzzer.config.Fuzzing.TestChainConfig.GenesisStateFile = genesisFile
			f.fuzzer.config.Fuzzing.TestChainConfig.GenesisContractMappings = map[string]string{
				genesisAddr: "TestContract",
			}

			err = f.fuzzer.Start()
			assert.NoError(t, err)

			// The genesis-loaded contract contains assert(false), so the fuzzer must find the failure.
			assertFailedTestsExpected(f, true)
		},
	})
}

// TestDeploymentsWithPayableConstructors runs a test to ensure that we can send ether to payable constructors
func TestDeploymentsWithPayableConstructors(t *testing.T) {
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/deployments/deploy_payable_constructors.sol",
		configUpdates: func(pkgConfig *config.ProjectConfig) {
			pkgConfig.Fuzzing.TargetContracts = []string{"FirstContract", "SecondContract", "ThirdContract"}
			pkgConfig.Fuzzing.TargetContractsBalances = []*config.ContractBalance{
				{Int: *big.NewInt(0)},
				{Int: *big.NewInt(1e18)},
				{Int: *big.NewInt(0x1234)},
			}
			pkgConfig.Fuzzing.TestLimit = 1 // this should happen immediately
			pkgConfig.Fuzzing.Testing.AssertionTesting.Enabled = false
			pkgConfig.Fuzzing.Testing.OptimizationTesting.Enabled = false
			pkgConfig.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			// Start the fuzzer
			err := f.fuzzer.Start()
			assert.NoError(t, err)

			// Check for any failed tests and verify coverage was captured
			assertFailedTestsExpected(f, false)
			assertCorpusCallSequencesCollected(f, true)
		},
	})
}

// TestDeploymentsSelfDestruct runs a test to ensure dynamically deployed contracts are detected by the Fuzzer and
// their properties are tested appropriately.
func TestDeploymentsSelfDestruct(t *testing.T) {
	// These contracts provide functions to deploy inner contracts which have properties that will produce a failure.
	filePaths := []string{
		"testdata/contracts/deployments/selfdestruct_init.sol",
		"testdata/contracts/deployments/selfdestruct_runtime.sol",
	}
	for _, filePath := range filePaths {
		runFuzzerTest(t, &fuzzerSolcFileTest{
			filePath: filePath,
			configUpdates: func(config *config.ProjectConfig) {
				config.Fuzzing.TargetContracts = []string{"InnerDeploymentFactory"}
				config.Fuzzing.TestLimit = 500 // this test should expose a failure quickly.
				config.Fuzzing.Testing.StopOnNoTests = false
				config.Fuzzing.Testing.AssertionTesting.Enabled = false
				config.Fuzzing.Testing.OptimizationTesting.Enabled = false
				config.Fuzzing.Testing.TestAllContracts = true
				config.Slither.UseSlither = false
			},
			method: func(f *fuzzerTestContext) {
				// Subscribe to any mined block events globally. When receiving them, check contract changes for a
				// self-destruct.
				selfDestructCount := 0
				events.SubscribeAny(func(event chain.PendingBlockCommittedEvent) error {
					for _, messageResults := range event.Block.MessageResults {
						for _, contractDeploymentChange := range messageResults.ContractDeploymentChanges {
							if contractDeploymentChange.SelfDestructed {
								selfDestructCount++
							}
						}
					}
					return nil
				})

				// Start the fuzzer
				err := f.fuzzer.Start()
				assert.NoError(t, err)

				// When it's done, we should've had at least one self-destruction.
				assert.Greater(t, selfDestructCount, 0, "no SELFDESTRUCT operations were detected, when they should have been.")
			},
		})
	}
}

// TestExecutionTraces runs tests to ensure that execution traces capture information
// regarding assertion failures, revert reasons, etc.
func TestExecutionTraces(t *testing.T) {
	expectedMessagesPerTest := map[string][]string{
		"testdata/contracts/execution_tracing/call_and_deployment_args.sol": {"Hello from deployment args!", "Hello from call args!"},
		"testdata/contracts/execution_tracing/cheatcodes.sol":               {"StdCheats.toString(bool)(true)"},
		"testdata/contracts/execution_tracing/event_emission.sol":           {"TestEvent", "TestIndexedEvent", "TestMixedEvent", "Hello from event args!", "Hello from library event args!"},
		"testdata/contracts/execution_tracing/proxy_call.sol":               {"TestContract -> InnerDeploymentContract.setXY", "Hello from proxy call args!"},
		"testdata/contracts/execution_tracing/revert_custom_error.sol":      {"CustomError", "Hello from a custom error!"},
		"testdata/contracts/execution_tracing/revert_reasons.sol":           {"RevertingContract was called and reverted."},
		"testdata/contracts/execution_tracing/self_destruct.sol":            {"[selfdestruct]", "[panic: assertion failed]"},
	}
	for filePath, expectedTraceMessages := range expectedMessagesPerTest {
		runFuzzerTest(t, &fuzzerSolcFileTest{
			filePath: filePath,
			configUpdates: func(config *config.ProjectConfig) {
				config.Fuzzing.TargetContracts = []string{"TestContract"}
				config.Fuzzing.Testing.PropertyTesting.Enabled = false
				config.Fuzzing.Testing.OptimizationTesting.Enabled = false
				config.Slither.UseSlither = false
			},
			method: func(f *fuzzerTestContext) {
				// Start the fuzzer
				err := f.fuzzer.Start()
				assert.NoError(t, err)

				// Check for failed assertion tests.
				failedTestCase := f.fuzzer.TestCasesWithStatus(TestCaseStatusFailed)
				assert.NotEmpty(t, failedTestCase, "expected to have failed test cases")

				// Obtain our first failed test case, get the message, and verify it contains our assertion failed.
				failingSequence := *failedTestCase[0].CallSequence()
				assert.NotEmpty(t, failingSequence, "expected to have calls in the call sequence failing an assertion test")

				// Obtain the last call
				lastCall := failingSequence[len(failingSequence)-1]
				assert.NotNilf(t, lastCall.ExecutionTrace, "expected to have an execution trace attached to call sequence for this test")

				// Get the execution trace message
				executionTraceMsg := lastCall.ExecutionTrace.Log().String()

				// Verify it contains all expected strings
				for _, expectedTraceMessage := range expectedTraceMessages {
					assert.Contains(t, executionTraceMsg, expectedTraceMessage)
				}
			},
		})
	}
}

// TestLabelCheatCode tests the vm.label cheatcode.
func TestLabelCheatCode(t *testing.T) {
	// These are the expected messages in the execution trace
	expectedTraceMessages := []string{
		"ProxyContract.testVMLabel()()",
		"addr=ProxyContract [0xA647ff3c36cFab592509E13860ab8c4F28781a66]",
		"sender=MySender [0x10000]",
		"ProxyContract -> ImplementationContract.emitEvent(address)(ProxyContract [0xA647ff3c36cFab592509E13860ab8c4F28781a66])",
		"code=ImplementationContract [0x54919A19522Ce7c842E25735a9cFEcef1c0a06dA]",
		"[event] TestEvent(RandomAddress [0x20000])",
		"[return (ProxyContract [0xA647ff3c36cFab592509E13860ab8c4F28781a66])]",
	}
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/cheat_codes/utils/label.sol",
		configUpdates: func(config *config.ProjectConfig) {
			config.Fuzzing.TargetContracts = []string{"TestContract"}
			// Only allow for one sender for proper testing of this unit test
			config.Fuzzing.SenderAddresses = []string{"0x10000"}
			config.Fuzzing.Testing.PropertyTesting.Enabled = false
			config.Fuzzing.Testing.OptimizationTesting.Enabled = false
			config.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			// Start the fuzzer
			err := f.fuzzer.Start()
			assert.NoError(t, err)

			// Check for failed assertion tests.
			failedTestCase := f.fuzzer.TestCasesWithStatus(TestCaseStatusFailed)
			assert.NotEmpty(t, failedTestCase, "expected to have failed test cases")

			// Obtain our first failed test case, get the message, and verify it contains our assertion failed.
			failingSequence := *failedTestCase[0].CallSequence()
			assert.NotEmpty(t, failingSequence, "expected to have calls in the call sequence failing an assertion test")

			// Obtain the last call
			lastCall := failingSequence[len(failingSequence)-1]
			assert.NotNilf(t, lastCall.ExecutionTrace, "expected to have an execution trace attached to call sequence for this test")

			// Get the execution trace message
			executionTraceMsg := lastCall.ExecutionTrace.Log().String()

			// Verify it contains all expected strings
			for _, expectedTraceMessage := range expectedTraceMessages {
				assert.Contains(t, executionTraceMsg, expectedTraceMessage)
			}
		},
	})
}

// TestTestingScope runs tests to ensure dynamically deployed contracts are tested when the "test all contracts"
// config option is specified. It also runs the fuzzer without the option enabled to ensure they are not tested.
func TestTestingScope(t *testing.T) {
	for _, testingAllContracts := range []bool{false, true} {
		runFuzzerTest(t, &fuzzerSolcFileTest{
			filePath: "testdata/contracts/deployments/testing_scope.sol",
			configUpdates: func(config *config.ProjectConfig) {
				config.Fuzzing.TargetContracts = []string{"TestContract"}
				config.Fuzzing.TestLimit = 1_000 // this test should expose a failure quickly.
				config.Fuzzing.Testing.TestAllContracts = testingAllContracts
				config.Fuzzing.Testing.StopOnFailedTest = false
				config.Fuzzing.Testing.OptimizationTesting.Enabled = false
				config.Slither.UseSlither = false
			},
			method: func(f *fuzzerTestContext) {
				// Start the fuzzer
				err := f.fuzzer.Start()
				assert.NoError(t, err)

				// Define our expected failure count
				var expectedFailureCount int
				if testingAllContracts {
					expectedFailureCount = 4
				} else {
					expectedFailureCount = 2
				}

				// Check for any failed tests and verify coverage was captured
				assert.EqualValues(t, len(f.fuzzer.TestCasesWithStatus(TestCaseStatusFailed)), expectedFailureCount)
			},
		})
	}
}

// TestDeploymentsWithArgs runs tests to ensure contracts deployed with config provided constructor arguments are
// deployed as expected. It expects all properties should fail (indicating values provided were set accordingly).
func TestDeploymentsWithArgs(t *testing.T) {
	// This contract deploys a contract with specific constructor arguments. Property tests will fail if they are
	// set correctly.
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/deployments/deployment_with_args.sol",
		configUpdates: func(config *config.ProjectConfig) {
			config.Fuzzing.TargetContracts = []string{"DeploymentWithArgs", "Dependent"}
			config.Fuzzing.ConstructorArgs = map[string]map[string]any{
				"DeploymentWithArgs": {
					"_x": "123456789",
					"_y": "0x5465",
					"_z": map[string]any{
						"a": "0x4d2",
						"b": "0x54657374206465706c6f796d656e74207769746820617267756d656e7473",
					},
				},
				"Dependent": {
					"_deployed": "DeployedContract:DeploymentWithArgs",
				},
			}
			config.Fuzzing.Testing.StopOnFailedTest = false
			config.Fuzzing.TestLimit = 500 // this test should expose a failure quickly.
			config.Fuzzing.Testing.AssertionTesting.Enabled = false
			config.Fuzzing.Testing.OptimizationTesting.Enabled = false
			config.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			// Start the fuzzer
			err := f.fuzzer.Start()
			assert.NoError(t, err)

			// Check to see if there are any failures
			assert.EqualValues(t, len(f.fuzzer.TestCasesWithStatus(TestCaseStatusFailed)), 4)
		},
	})
}

// TestValueGenerationGenerateAllTypes runs a test to ensure various types of fuzzer inputs can be generated.
func TestValueGenerationGenerateAllTypes(t *testing.T) {
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/value_generation/generate_all_types.sol",
		configUpdates: func(config *config.ProjectConfig) {
			config.Fuzzing.TargetContracts = []string{"GenerateAllTypes"}
			config.Fuzzing.TestLimit = 10_000
			config.Fuzzing.Testing.AssertionTesting.Enabled = false
			config.Fuzzing.Testing.OptimizationTesting.Enabled = false
			config.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			// Start the fuzzer
			err := f.fuzzer.Start()
			assert.NoError(t, err)

			// Check for any failed tests and verify coverage was captured
			assertFailedTestsExpected(f, false)
			assertCorpusCallSequencesCollected(f, true)
		},
	})
}

// TestValueGenerationSolving runs a series of tests to test the value generator can solve expected problems.
func TestValueGenerationSolving(t *testing.T) {
	filePaths := []string{
		"testdata/contracts/value_generation/match_addr_contract.sol",
		"testdata/contracts/value_generation/match_addr_exact.sol",
		"testdata/contracts/value_generation/match_addr_sender.sol",
		"testdata/contracts/value_generation/match_string_exact.sol",
		"testdata/contracts/value_generation/match_structs_xy.sol",
		"testdata/contracts/value_generation/match_payable_xy.sol",
	}
	for _, filePath := range filePaths {
		runFuzzerTest(t, &fuzzerSolcFileTest{
			filePath: filePath,
			configUpdates: func(config *config.ProjectConfig) {
				config.Fuzzing.TargetContracts = []string{"TestContract"}
				config.Fuzzing.Testing.AssertionTesting.Enabled = false
				config.Fuzzing.Testing.OptimizationTesting.Enabled = false
				config.Slither.UseSlither = true
			},
			method: func(f *fuzzerTestContext) {
				// Start the fuzzer
				err := f.fuzzer.Start()
				assert.NoError(t, err)

				// Check for any failed tests and verify coverage was captured
				assertFailedTestsExpected(f, true)
				assertCorpusCallSequencesCollected(f, true)
			},
		})
	}
}

// TestComplexValueGenerationSolving runs a series of tests to test the value generator can solve expected problems.
// Specifically, this test provides a much larger test limit since some of these tests fail to get solved in the CI fast enough.
func TestComplexValueGenerationSolving(t *testing.T) {
	filePaths := []string{
		"testdata/contracts/value_generation/match_ints_xy.sol",
		"testdata/contracts/value_generation/match_uints_xy.sol",
	}
	for _, filePath := range filePaths {
		runFuzzerTest(t, &fuzzerSolcFileTest{
			filePath: filePath,
			configUpdates: func(config *config.ProjectConfig) {
				config.Fuzzing.TargetContracts = []string{"TestContract"}
				config.Fuzzing.Testing.AssertionTesting.Enabled = false
				config.Fuzzing.Testing.OptimizationTesting.Enabled = false
				config.Fuzzing.TestLimit = 15_000_000
				config.Slither.UseSlither = true
			},
			method: func(f *fuzzerTestContext) {
				// Start the fuzzer
				err := f.fuzzer.Start()
				assert.NoError(t, err)

				// Check for any failed tests and verify coverage was captured
				assertFailedTestsExpected(f, true)
				assertCorpusCallSequencesCollected(f, true)
			},
		})
	}
}

// TestASTValueExtraction runs a test to ensure appropriate AST values can be mined out of a compiled source's AST.
func TestASTValueExtraction(t *testing.T) {
	// Define our expected values to be mined.
	expectedAddresses := []common.Address{
		common.HexToAddress("0x7109709ECfa91a80626fF3989D68f67F5b1DD12D"),
		common.HexToAddress("0x1234567890123456789012345678901234567890"),
	}
	expectedIntegers := []string{
		// Unsigned integer tests
		"111",                 // no denomination
		"1",                   // 1 wei (base unit)
		"2000000000",          // 2 gwei
		"5000000000000000000", // 5 ether
		"6",                   // 6 seconds (base unit)
		"420",                 // 7 minutes
		"28800",               // 8 hours
		"777600",              // 9 days
		"6048000",             // 10 weeks

		// Signed integer tests
		"-111",                 // no denomination
		"-1",                   // 1 wei (base unit)
		"-2000000000",          // 2 gwei
		"-5000000000000000000", // 5 ether
		"-6",                   // 6 seconds (base unit)
		"-420",                 // 7 minutes
		"-28800",               // 8 hours
		"-777600",              // 9 days
		"-6048000",             // 10 weeks
	}
	expectedStrings := []string{
		"testString",
		"testString2",
	}
	expectedByteSequences := make([][]byte, 0) // no tests yet

	// Run the fuzzer test
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/value_generation/ast_value_extraction.sol",
		configUpdates: func(config *config.ProjectConfig) {
			config.Fuzzing.TestLimit = 1 // stop immediately to simply see what values were mined.
			config.Fuzzing.Testing.PropertyTesting.Enabled = false
			config.Fuzzing.Testing.OptimizationTesting.Enabled = false
			config.Fuzzing.TargetContracts = []string{"TestContract"}
			config.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			// Start the fuzzer
			err := f.fuzzer.Start()
			assert.NoError(t, err)

			// Verify all of our expected values exist
			valueSet := f.fuzzer.BaseValueSet()
			for _, expectedAddr := range expectedAddresses {
				assert.True(t, valueSet.ContainsAddress(expectedAddr), "Value set did not contain expected address: %v", expectedAddr.String())
			}
			for _, expectedIntegerStr := range expectedIntegers {
				expectedInteger, ok := new(big.Int).SetString(expectedIntegerStr, 10)
				assert.True(t, ok, "Could not parse provided expected integer string in test: \"%v\"", expectedIntegerStr)
				assert.True(t, valueSet.ContainsInteger(expectedInteger), "Value set did not contain expected integer: %v", expectedInteger.String())
			}
			for _, expectedString := range expectedStrings {
				assert.True(t, valueSet.ContainsString(expectedString), "Value set did not contain expected string: \"%v\"", expectedString)
			}
			for _, expectedByteSequence := range expectedByteSequences {
				assert.True(t, valueSet.ContainsBytes(expectedByteSequence), "Value set did not contain expected bytes: \"%v\"", hex.EncodeToString(expectedByteSequence))
			}
		},
	})
}

// TestVMCorrectness runs tests to ensure block properties are reported consistently within the EVM, as it's configured
// by the chain.TestChain.
func TestVMCorrectness(t *testing.T) {
	// Test block numbers work as expected.
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/vm_tests/block_number_increasing.sol",
		configUpdates: func(config *config.ProjectConfig) {
			config.Fuzzing.TargetContracts = []string{"TestContract"}
			config.Fuzzing.MaxBlockTimestampDelay = 1 // this contract require calls every block
			config.Fuzzing.MaxBlockNumberDelay = 1    // this contract require calls every block
			config.Fuzzing.Testing.AssertionTesting.Enabled = false
			config.Fuzzing.Testing.OptimizationTesting.Enabled = false
			config.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			// Start the fuzzer
			err := f.fuzzer.Start()
			assert.NoError(t, err)

			// Check for any failed tests and verify coverage was captured
			assertFailedTestsExpected(f, true)
			assertCorpusCallSequencesCollected(f, true)
		},
	})

	// Test timestamps behave as expected.
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/vm_tests/block_number_increasing.sol",
		configUpdates: func(config *config.ProjectConfig) {
			config.Fuzzing.TargetContracts = []string{"TestContract"}
			config.Fuzzing.MaxBlockTimestampDelay = 1 // this contract require calls every block
			config.Fuzzing.MaxBlockNumberDelay = 1    // this contract require calls every block
		},
		method: func(f *fuzzerTestContext) {
			// Start the fuzzer
			err := f.fuzzer.Start()
			assert.NoError(t, err)

			// Check for any failed tests and verify coverage was captured
			assertFailedTestsExpected(f, true)
			assertCorpusCallSequencesCollected(f, true)
		},
	})

	// Test block hashes are reported consistently.
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/vm_tests/block_hash_store_check.sol",
		configUpdates: func(config *config.ProjectConfig) {
			config.Fuzzing.TargetContracts = []string{"TestContract"}
			config.Fuzzing.TestLimit = 1_000          // this test should expose a failure quickly.
			config.Fuzzing.MaxBlockTimestampDelay = 1 // this contract require calls every block
			config.Fuzzing.MaxBlockNumberDelay = 1    // this contract require calls every block
			config.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			// Start the fuzzer
			err := f.fuzzer.Start()
			assert.NoError(t, err)

			// Check for any failed tests and verify coverage was captured
			assertFailedTestsExpected(f, false)
			assertCorpusCallSequencesCollected(f, true)
		},
	})
}

// TestCorpusReplayability will test whether the corpus, when replayed, will end up with the same coverage.
// Additionally, check if the second run is solved with sequences executed being less or equal to the total corpus
// call sequences. This should occur as the corpus call sequences should be executed unmodified first (including
// the sequence which previously failed the on-chain test), prior to generating any new fuzzed sequences.
func TestCorpusReplayability(t *testing.T) {
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/value_generation/match_uints_xy.sol",
		configUpdates: func(config *config.ProjectConfig) {
			config.Fuzzing.TargetContracts = []string{"TestContract"}
			config.Fuzzing.CorpusDirectory = "corpus"
			config.Fuzzing.Testing.AssertionTesting.Enabled = false
			config.Fuzzing.Testing.OptimizationTesting.Enabled = false
			config.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			// Setup checks for event emissions
			expectEventEmitted(f, &f.fuzzer.Events.FuzzerStarting)

			// Start the fuzzer
			err := f.fuzzer.Start()
			assert.NoError(t, err)

			// Make sure we have some coverage
			assertCorpusCallSequencesCollected(f, true)

			// Cache current coverage maps
			originalCoverage := f.fuzzer.corpus.CoverageMaps()
			originalTotalCallSequences, originalTotalTestResults := f.fuzzer.corpus.CallSequenceEntryCount()
			originalCorpusSequenceCount := originalTotalCallSequences + originalTotalTestResults

			// Next, set the fuzzer worker count to one, this allows us to count the call sequences executed before
			// solving a problem. We will verify the problem is solved with less or equal sequences tested, than
			// corpus call sequence items (as the failing test corpus items should be replayed by the call sequence
			// generator prior to it generating any new sequences).
			f.fuzzer.config.Fuzzing.Workers = 1
			err = f.fuzzer.Start()
			assert.NoError(t, err)

			// Check to see if we have some coverage
			assertCorpusCallSequencesCollected(f, true)
			newCoverage := f.fuzzer.corpus.CoverageMaps()

			// Check to see if original and new coverage are the same (disregarding hit count)
			covIncreased, err := originalCoverage.Update(newCoverage)
			assert.False(t, covIncreased)
			assert.NoError(t, err)

			covIncreased, err = newCoverage.Update(originalCoverage)
			assert.False(t, covIncreased)
			assert.NoError(t, err)

			// Verify that the fuzzer finished after fewer sequences than there are in the corpus
			assert.LessOrEqual(t, f.fuzzer.metrics.SequencesTested().Uint64(), uint64(originalCorpusSequenceCount))
		},
	})
}

// TestDeploymentOrderWithCoverage will ensure that changing the order of deployment for the target contracts does not
// lead to the same coverage. This is also proof that changing the order changes the addresses of the contracts leading
// to the coverage not being useful.
func TestDeploymentOrderWithCoverage(t *testing.T) {
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/deployments/deployment_order.sol",
		configUpdates: func(config *config.ProjectConfig) {
			config.Fuzzing.TargetContracts = []string{"InheritedFirstContract", "InheritedSecondContract"}
			config.Fuzzing.Testing.AssertionTesting.Enabled = false
			config.Fuzzing.Testing.OptimizationTesting.Enabled = false
			config.Slither.UseSlither = true
		},
		method: func(f *fuzzerTestContext) {
			// Setup checks for event emissions
			expectEventEmitted(f, &f.fuzzer.Events.FuzzerStarting)

			// Start the fuzzer
			err := f.fuzzer.Start()
			assert.NoError(t, err)

			// Make sure we have some coverage
			assertCorpusCallSequencesCollected(f, true)

			// Cache current coverage maps
			originalCoverage := f.fuzzer.corpus.CoverageMaps()

			// Subscribe to the event and stop the fuzzer
			f.fuzzer.Events.FuzzerStarting.Subscribe(func(event FuzzerStartingEvent) error {
				// Simply stop the fuzzer
				event.Fuzzer.Stop()
				return nil
			})

			// Update the order of target contracts
			f.fuzzer.config.Fuzzing.TargetContracts = []string{"InheritedSecondContract", "InheritedFirstContract"}

			// Note that the fuzzer won't spin up any workers or fuzz anything. We just want to test that the coverage
			// maps don't populate due to deployment order changes
			err = f.fuzzer.Start()
			assert.NoError(t, err)

			// Check to see if original and new coverage are the same
			newCoverage := f.fuzzer.corpus.CoverageMaps()
			assert.False(t, originalCoverage.Equal(newCoverage))
		},
	})
}

// TestTargetingFuncSignatures tests whether functions will be correctly whitelisted for testing
func TestTargetingFuncSignatures(t *testing.T) {
	targets := []string{"TestContract.f(), TestContract.g()"}
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/filtering/target_and_exclude.sol",
		configUpdates: func(config *config.ProjectConfig) {
			config.Fuzzing.TargetContracts = []string{"TestContract"}
			config.Fuzzing.Testing.TargetFunctionSignatures = targets
			config.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			for _, contract := range f.fuzzer.ContractDefinitions() {
				// The targets should be the only functions tested, excluding h and i
				reflect.DeepEqual(contract.AssertionTestMethods, targets)

				// ALL properties and optimizations should be tested
				reflect.DeepEqual(contract.PropertyTestMethods, []string{"TestContract.property_a()"})
				reflect.DeepEqual(contract.OptimizationTestMethods, []string{"TestContract.optimize_b()"})
			}
		}})
}

// TestExcludeFunctionSignatures tests whether functions will be blacklisted/excluded for testing
func TestExcludeFunctionSignatures(t *testing.T) {
	excluded := []string{"TestContract.f(), TestContract.g()"}
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/filtering/target_and_exclude.sol",
		configUpdates: func(config *config.ProjectConfig) {
			config.Fuzzing.TargetContracts = []string{"TestContract"}
			config.Fuzzing.Testing.ExcludeFunctionSignatures = excluded
			config.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			for _, contract := range f.fuzzer.ContractDefinitions() {
				// Only h and i should be test since f and g are excluded
				reflect.DeepEqual(contract.AssertionTestMethods, []string{"TestContract.h()", "TestContract.i()"})

				// ALL properties and optimizations should be tested
				reflect.DeepEqual(contract.PropertyTestMethods, []string{"TestContract.property_a()"})
				reflect.DeepEqual(contract.OptimizationTestMethods, []string{"TestContract.optimize_b()"})
			}
		}})
}

// TestVerbosityLevels tests that the verbosity configuration is properly applied
// and affects the execution traces appropriately
func TestVerbosityLevels(t *testing.T) {
	// Map to store trace messages for each verbosity level
	executedTraceMessages := map[int][]string{
		0: { // Verbose level - should only contain top-level calls
			"[call] TestContract.setYValue(uint256)",
			"[event] settingUpY",
		},
		1: { // VeryVerbose level - should contain nested calls
			"[call] HelperContract.setY(uint256)",
			"[event] setUpY",
			"[return (true)]",
		},
		2: { // VeryVeryVerbose level - should contain all calls with full detail
			"[call] TestContract.setXValue(uint256)",
			"[call] HelperContract.setX(uint256)",
			"[event] setUpX",
			"[return (true)]",
			"[return ()]",
		},
	}
	verbosityTests := []config.VerbosityLevel{config.Verbose, config.VeryVerbose, config.VeryVeryVerbose}
	// Test each verbosity level
	for verbosityLevel := range verbosityTests {
		runFuzzerTest(t, &fuzzerSolcFileTest{
			filePath: "testdata/contracts/execution_tracing/verbosity_levels.sol",
			configUpdates: func(projectConfig *config.ProjectConfig) {
				projectConfig.Fuzzing.TargetContracts = []string{"TestContract", "HelperContract"}
				projectConfig.Fuzzing.Testing.AssertionTesting.Enabled = true
				projectConfig.Fuzzing.Testing.PropertyTesting.Enabled = false
				projectConfig.Fuzzing.Testing.OptimizationTesting.Enabled = false
				projectConfig.Slither.UseSlither = false
				// Start with a default verbosity
				projectConfig.Fuzzing.Testing.Verbosity = config.VerbosityLevel(verbosityLevel)
			},
			method: func(f *fuzzerTestContext) {

				// Start the fuzzer
				err := f.fuzzer.Start()
				assert.NoError(t, err)

				// Check for failed assertion tests.
				failedTestCase := f.fuzzer.TestCasesWithStatus(TestCaseStatusFailed)
				assert.NotEmpty(t, failedTestCase, "expected to have failed test cases")

				// Obtain our first failed test case, get the message, and verify it contains our assertion failed.
				failingSequence := *failedTestCase[0].CallSequence()
				assert.NotEmpty(t, failingSequence, "expected to have calls in the call sequence failing an assertion test")

				// Test for verbosity levels Verbose and VeryVerbose
				if verbosityLevel <= int(config.VeryVerbose) {
					for _, call := range failingSequence[:len(failingSequence)-1] {
						assert.Empty(t, call.ExecutionTrace)
					}
					// Obtain the last call
					lastCall := failingSequence[len(failingSequence)-1]
					assert.NotNilf(t, lastCall.ExecutionTrace, "expected to have an execution trace attached to call sequence for this test")

					// Get the execution trace message
					executionTraceMsg := lastCall.ExecutionTrace.Log().String()
					// Verify it contains all expected strings
					for _, expectedTraceMessage := range executedTraceMessages[verbosityLevel] {
						assert.Contains(t, executionTraceMsg, expectedTraceMessage)
					}
				} else { // Test for Verbosity Level VeryVeryVerbose
					executionTraceMsg := ""
					for _, sequence := range failingSequence {
						executionTraceMsg = executionTraceMsg + sequence.ExecutionTrace.Log().String()
					}
					// Verify it contains all expected strings
					for _, expectedTraceMessage := range executedTraceMessages[verbosityLevel] {
						assert.Contains(t, executionTraceMsg, expectedTraceMessage)
					}
				}
			},
		})
	}
}

func TestExternalLibraryDependency(t *testing.T) {
	// These are the expected messages in the execution trace
	expectedTraceMessages := []string{
		"TestExternalLibrary.fuzz_me()()",
		"[proxy call] TestExternalLibrary -> Library3.getLibrary()()",
		"[proxy call] TestExternalLibrary -> Library2.getLibrary()()",
		"[proxy call] TestExternalLibrary -> Library1.getLibrary()()",
		"[return (\"Library\")]",
		"[return (\"Library\")]",
		"[proxy call] TestExternalLibrary -> Library1.getLibrary()()",
		"[return (\"Library\")]",
	}

	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/external_library/external_library.sol",
		configUpdates: func(projectConfig *config.ProjectConfig) {
			projectConfig.Fuzzing.TargetContracts = []string{"TestExternalLibrary"}
			projectConfig.Fuzzing.Testing.AssertionTesting.Enabled = true
			projectConfig.Fuzzing.Testing.PropertyTesting.Enabled = false
			projectConfig.Fuzzing.Testing.OptimizationTesting.Enabled = false
			projectConfig.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			// Start the fuzzer
			err := f.fuzzer.Start()
			assert.NoError(t, err)

			// Check for failed assertion tests.
			failedTestCase := f.fuzzer.TestCasesWithStatus(TestCaseStatusFailed)
			assert.NotEmpty(t, failedTestCase, "expected to have failed test cases")

			// Obtain our first failed test case, get the message, and verify it contains our assertion failed.
			failingSequence := *failedTestCase[0].CallSequence()
			assert.NotEmpty(t, failingSequence, "expected to have calls in the call sequence failing an assertion test")

			// Obtain the last call
			lastCall := failingSequence[len(failingSequence)-1]
			assert.NotNilf(t, lastCall.ExecutionTrace, "expected to have an execution trace attached to call sequence for this test")

			// Get the execution trace message
			executionTraceMsg := lastCall.ExecutionTrace.Log().String()

			// Verify it contains all expected strings
			for _, expectedTraceMessage := range expectedTraceMessages {
				assert.Contains(t, executionTraceMsg, expectedTraceMessage)
			}
		},
	})
}

// TestExternalProject allows you to debug Medusa on a full external project with Go debugging tools.
//
// Usage:
//  1. Create a medusa.json in your external project directory (or use existing config)
//  2. Set MEDUSA_DEBUG_PROJECT in your IDE's test configuration (GoLand: Run → Edit Configurations → Environment variables)
//  3. Set breakpoints anywhere in Medusa code (e.g., fuzzer.go, coverage_maps.go, fuzzer_worker.go, etc.)
//  4. Debug this test function
//
// The test will:
//   - Load the project's medusa.json configuration
//   - Compile the project using crytic-compile (runs in project directory)
//   - Deploy contracts and start fuzzing
//   - Stop at your breakpoints for inspection
//
// This eliminates the need for print statements and recompilation when debugging issues
// that only reproduce on larger projects.
func TestExternalProject(t *testing.T) {
	projectPath := os.Getenv("MEDUSA_DEBUG_PROJECT")
	if projectPath == "" {
		t.Skip("Skipping external project test. Set MEDUSA_DEBUG_PROJECT=/path/to/project to enable.")
	}

	runFuzzerTest(t, &fuzzerProjectTest{
		projectPath: projectPath,
		configUpdates: func(config *config.ProjectConfig) {
			// Optional: Add any config updates here to override settings from medusa.json
			// Example: config.Fuzzing.TestLimit = 1000
		},
		method: func(ctx *fuzzerTestContext) {
			err := ctx.fuzzer.Start()
			assert.NoError(ctx.t, err)
		},
	})
}
