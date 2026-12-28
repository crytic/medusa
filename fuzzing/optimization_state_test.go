package fuzzing

import (
	"math/big"
	"strconv"
	"sync"
	"testing"

	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/fuzzing/contracts"
	"github.com/stretchr/testify/require"
)

func TestOptimizationResultState(t *testing.T) {
	require.Nil(t, new(OptimizationTestCase).Value())
	tc := &OptimizationTestCase{
		testCaseState:  testCaseState{status: TestCaseStatusRunning},
		targetContract: contracts.NewContract("Example", "", nil, nil),
		value:          big.NewInt(0),
	}
	var workers sync.WaitGroup
	for i := 1; i <= 64; i++ {
		workers.Go(func() {
			value := big.NewInt(int64(i))
			request := &ShrinkCallSequenceRequest{TestName: strconv.Itoa(i)}
			tc.recordHigherValue(value, make(calls.CallSequence, i), request)
			value.SetInt64(-1)
			tc.Value().SetInt64(-1)
			_ = tc.CallSequence()
		})
	}
	workers.Wait()
	require.Equal(t, big.NewInt(64), tc.Value())
	require.Len(t, *tc.CallSequence(), 64)
	require.False(t, tc.recordHigherValue(big.NewInt(63), nil, nil))
	request := tc.takeShrinkRequest()
	require.NotNil(t, request)
	require.Equal(t, "64", request.TestName)
	require.Nil(t, tc.takeShrinkRequest())
}

func TestOptimizationResultSequence(t *testing.T) {
	tc := &OptimizationTestCase{value: new(big.Int)}
	sequence := calls.CallSequence{{BlockNumberDelay: 2}}
	tc.recordHigherValue(big.NewInt(1), sequence, &ShrinkCallSequenceRequest{CallSequenceToShrink: sequence})
	request := tc.takeShrinkRequest()
	require.NotNil(t, request)
	request.CallSequenceToShrink[0].BlockNumberDelay = 5
	require.EqualValues(t, 2, sequence[0].BlockNumberDelay)
	first := tc.CallSequence()
	sequence[0].BlockNumberDelay = 1
	tc.recordShrunkSequence(sequence, nil, big.NewInt(1))
	sequence[0].BlockNumberDelay = 0
	require.EqualValues(t, 2, (*first)[0].BlockNumberDelay)
	require.EqualValues(t, 1, (*tc.CallSequence())[0].BlockNumberDelay)
}
