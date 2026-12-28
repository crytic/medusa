package fuzzing

import (
	"math/big"
	"testing"

	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/fuzzing/contracts"
	"github.com/stretchr/testify/require"
)

func TestOptimizationFinalization(t *testing.T) {
	minInt, _ := new(big.Int).SetString(MIN_INT, 16)
	contract := contracts.NewContract("Example", "", nil, nil)
	create := func(status TestCaseStatus) *OptimizationTestCase {
		return &OptimizationTestCase{testCaseState: testCaseState{status: status}, targetContract: contract, value: minInt}
	}
	pending, missed, found := create(TestCaseStatusNotStarted), create(TestCaseStatusRunning), create(TestCaseStatusRunning)
	found.recordHigherValue(big.NewInt(10), calls.CallSequence{}, nil)
	provider := &OptimizationTestCaseProvider{testCases: map[contracts.ContractMethodID]*OptimizationTestCase{
		"pending": pending, "missed": missed, "found": found,
	}}

	require.Contains(t, missed.Message(), "[RUNNING]")
	require.Equal(t, TestCaseStatusRunning, missed.Status())
	require.NoError(t, provider.onFuzzerStopping(FuzzerStoppingEvent{}))
	require.Equal(t, TestCaseStatusNotStarted, pending.Status())
	require.Equal(t, TestCaseStatusFailed, missed.Status())
	require.Equal(t, TestCaseStatusPassed, found.Status())
	require.Contains(t, missed.Message(), "[FAILED]")
	require.Contains(t, found.Message(), "[PASSED]")
}
