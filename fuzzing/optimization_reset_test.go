package fuzzing

import (
	"testing"

	"github.com/crytic/medusa/fuzzing/contracts"
	"github.com/stretchr/testify/require"
)

func TestOptimizationReset(t *testing.T) {
	p := &OptimizationTestCaseProvider{fuzzer: &Fuzzer{}}
	for range 2 {
		require.NoError(t, p.onFuzzerStarting(FuzzerStartingEvent{}))
		tc := &OptimizationTestCase{}
		p.testCases[contracts.ContractMethodID("example")] = tc
		first, last := &FuzzerWorker{}, &FuzzerWorker{}
		tc.shrinkCallSequenceRequest = &ShrinkCallSequenceRequest{}
		require.NoError(t, p.onWorkerTestingComplete(FuzzerWorkerTestingCompleteEvent{Worker: first}))
		require.Len(t, first.shrinkCallSequenceRequests, 1)
		tc.shrinkCallSequenceRequest = &ShrinkCallSequenceRequest{}
		require.NoError(t, p.onWorkerTestingComplete(FuzzerWorkerTestingCompleteEvent{Worker: last}))
		require.Empty(t, last.shrinkCallSequenceRequests)
		require.NoError(t, p.onFuzzerStopping(FuzzerStoppingEvent{}))
	}
}
