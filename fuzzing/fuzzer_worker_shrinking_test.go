package fuzzing

import (
	"testing"

	"github.com/crytic/medusa-geth/core"
	"github.com/crytic/medusa-geth/core/vm"
	"github.com/crytic/medusa/chain/types"
	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/fuzzing/config"
	"github.com/stretchr/testify/assert"
)

// TestRemoveRevertsPreservesDelays ensures that the delays of removed calls are added to the next call which is kept, as
// they are applied during execution, and that the provided call sequence is not modified.
func TestRemoveRevertsPreservesDelays(t *testing.T) {
	// callInfo describes the delays of a call, and whether it reverted.
	type callInfo struct {
		number, timestamp uint64
		reverted          bool
	}
	tests := []struct {
		name     string
		sequence []callInfo
		expected []callInfo
	}{
		{"no reverts", []callInfo{{0, 5, false}, {1, 2, false}}, []callInfo{{0, 5, false}, {1, 2, false}}},
		{"consecutive reverts", []callInfo{{1, 1, false}, {2, 10, true}, {3, 20, true}, {4, 30, false}, {1, 1, false}}, []callInfo{{1, 1, false}, {9, 60, false}, {1, 1, false}}},
		{"revert before last call", []callInfo{{1, 1, false}, {2, 10, true}, {3, 20, true}}, []callInfo{{1, 1, false}, {5, 30, true}}},
		{"timestamp-only delays", []callInfo{{1, 1, false}, {0, 10, true}, {2, 20, true}, {0, 30, false}}, []callInfo{{1, 1, false}, {4, 60, false}}},
		{"timestamp-only revert before an undelayed failure", []callInfo{{0, 0, false}, {0, 37, true}, {0, 0, true}}, []callInfo{{0, 0, false}, {1, 37, true}}},
		{"revert in the same block", []callInfo{{1, 1, false}, {0, 0, true}, {0, 0, false}}, []callInfo{{1, 1, false}, {0, 0, false}}},
		{"limited number delay", []callInfo{{1, 1, false}, {50, 10, true}, {1, 20, false}}, []callInfo{{1, 1, false}, {11, 30, false}}},
		{"first call without delays", []callInfo{{0, 0, true}, {2, 10, false}}, []callInfo{{3, 11, false}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Create a call sequence with execution results.
			sequence := make(calls.CallSequence, len(test.sequence))
			for i, call := range test.sequence {
				executionResult := &core.ExecutionResult{}
				if call.reverted {
					executionResult.Err = vm.ErrExecutionReverted
				}
				block := &types.Block{MessageResults: []*types.MessageResults{{ExecutionResult: executionResult}}}
				sequence[i] = calls.NewCallSequenceElement(nil, nil, call.number, call.timestamp)
				sequence[i].ChainReference = &calls.CallSequenceElementChainReference{Block: block}
			}

			// getInfo obtains the information describing each call in a sequence.
			getInfo := func(sequence calls.CallSequence) []callInfo {
				info := make([]callInfo, len(sequence))
				for i, element := range sequence {
					reverted := element.ChainReference.MessageResults().ExecutionResult.Err != nil
					info[i] = callInfo{element.BlockNumberDelay, element.BlockTimestampDelay, reverted}
				}
				return info
			}

			assert.Equal(t, test.expected, getInfo(removeReverts(sequence)))
			assert.Equal(t, test.sequence, getInfo(sequence))
		})
	}
}

// TestShrinkingCallOrder ensures that failed shrink attempts do not affect later ones, by verifying that a call sequence
// where each call depends on the previous one is always shrunk to its minimum length.
func TestShrinkingCallOrder(t *testing.T) {
	for _, skipAccountChecks := range []bool{true, false} {
		runFuzzerTest(t, &fuzzerSolcFileTest{
			filePath: "testdata/contracts/shrinking/call_order.sol",
			configUpdates: func(config *config.ProjectConfig) {
				config.Fuzzing.TargetContracts = []string{"TestContract"}
				config.Fuzzing.TestChainConfig.SkipAccountChecks = skipAccountChecks
				config.Slither.UseSlither = false
			},
			method: func(f *fuzzerTestContext) {
				// Start the fuzzer
				err := f.fuzzer.Start()
				assert.NoError(t, err)

				// Verify the failing call sequence has no unneeded calls
				assertFailedTestsExpected(f, true)
				for _, testCase := range f.fuzzer.TestCasesWithStatus(TestCaseStatusFailed) {
					assert.Len(t, *testCase.CallSequence(), 5)
				}
			},
		})
	}
}

// TestShrinkingTimeDelay ensures that a call sequence which depends on time passing during reverted calls can be shrunk.
func TestShrinkingTimeDelay(t *testing.T) {
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/shrinking/time_delay.sol",
		configUpdates: func(config *config.ProjectConfig) {
			config.Fuzzing.TargetContracts = []string{"TestContract"}
			config.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			// Start the fuzzer
			err := f.fuzzer.Start()
			assert.NoError(t, err)

			// Verify only the calls to open and claim remain
			assertFailedTestsExpected(f, true)
			for _, testCase := range f.fuzzer.TestCasesWithStatus(TestCaseStatusFailed) {
				assert.Len(t, *testCase.CallSequence(), 2)
			}
		},
	})
}
