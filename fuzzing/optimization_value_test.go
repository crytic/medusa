package fuzzing

import (
	"math/big"
	"testing"

	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/fuzzing/executiontracer"
	"github.com/stretchr/testify/require"
)

func TestOptimizationShrunkValue(t *testing.T) {
	tc := &OptimizationTestCase{value: big.NewInt(10)}
	best := big.NewInt(12)
	trace := new(executiontracer.ExecutionTrace)
	tc.recordShrunkSequence(make(calls.CallSequence, 2), trace, best)
	best.SetInt64(0)
	require.Equal(t, big.NewInt(12), tc.Value())

	// A stale completion cannot associate a worse sequence with the winning value.
	tc.recordShrunkSequence(nil, nil, big.NewInt(11))
	_, sequence, savedTrace := tc.snapshot()
	require.Len(t, *sequence, 2)
	require.Same(t, trace, savedTrace)
	tc.recordShrunkSequence(make(calls.CallSequence, 1), trace, big.NewInt(12))
	require.Len(t, *tc.CallSequence(), 1)
}
