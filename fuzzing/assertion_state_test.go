package fuzzing

import (
	"sync"
	"testing"

	chainTypes "github.com/crytic/medusa/chain/types"
	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/fuzzing/contracts"
	"github.com/crytic/medusa/fuzzing/executiontracer"
	"github.com/stretchr/testify/require"
)

func TestAssertionResultState(t *testing.T) {
	tc := &AssertionTestCase{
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
}

func TestAssertionResultSequence(t *testing.T) {
	block := &chainTypes.Block{MessageResults: []*chainTypes.MessageResults{{}}}
	trace := new(executiontracer.ExecutionTrace)
	input := calls.CallSequence{{
		Call:           &calls.CallMessage{Nonce: 3},
		ExecutionTrace: trace,
		ChainReference: &calls.CallSequenceElementChainReference{Block: block},
	}}
	tc := new(AssertionTestCase)
	tc.setFailed(input, nil)
	input[0].Call.Nonce++
	input[0].ExecutionTrace = nil
	input[0].ChainReference.TransactionIndex++
	block.MessageResults = append(block.MessageResults, nil)
	input[0] = nil

	saved := (*tc.CallSequence())[0]
	require.EqualValues(t, 3, saved.Call.Nonce)
	require.Same(t, trace, saved.ExecutionTrace)
	require.Len(t, saved.ChainReference.Block.MessageResults, 1)
	require.Same(t, block.MessageResults[0], saved.ChainReference.MessageResults())
}
