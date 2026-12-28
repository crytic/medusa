package fuzzing

import (
	"sync"
	"testing"

	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/fuzzing/contracts"
	"github.com/crytic/medusa/fuzzing/executiontracer"
	"github.com/stretchr/testify/require"
)

func TestPropertyResultState(t *testing.T) {
	tc := &PropertyTestCase{
		testCaseState:  testCaseState{status: TestCaseStatusNotStarted},
		targetContract: contracts.NewContract("Example", "", nil, nil),
	}
	var workers sync.WaitGroup
	for range 8 {
		workers.Go(func() {
			for range 32 {
				tc.transitionStatus(TestCaseStatusNotStarted, TestCaseStatusRunning)
				if tc.Status() == TestCaseStatusFailed && tc.CallSequence() == nil {
					t.Error("failure visible before its sequence")
				}
				_ = tc.Message()
			}
		})
	}
	workers.Go(func() {
		for range 32 {
			tc.setFailed(calls.CallSequence{}, nil)
		}
	})
	workers.Wait()
	require.False(t, tc.transitionStatus(TestCaseStatusRunning, TestCaseStatusPassed))
	require.Equal(t, TestCaseStatusFailed, tc.Status())
	require.Contains(t, tc.Message(), "[FAILED]")
	trace := new(executiontracer.ExecutionTrace)
	tc.setFailed(calls.CallSequence{}, trace)
	status, sequence, captured := tc.snapshot()
	require.Equal(t, TestCaseStatusFailed, status)
	require.NotNil(t, sequence)
	require.Same(t, trace, captured)
}
