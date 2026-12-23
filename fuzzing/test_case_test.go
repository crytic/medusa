package fuzzing

import (
	"reflect"
	"testing"

	"github.com/crytic/medusa/fuzzing/contracts"
	"github.com/crytic/medusa/logging/colors"
	"github.com/stretchr/testify/assert"
)

// TestNotStartedStatusColor ensures that test cases which never started are not logged in the same color as passing ones.
func TestNotStartedStatusColor(t *testing.T) {
	contract := contracts.NewContract("TestContract", "", nil, nil)
	tests := []struct {
		testCase TestCase
		color    colors.ColorFunc
	}{
		{&PropertyTestCase{status: TestCaseStatusNotStarted, targetContract: contract}, colors.YellowBold},
		{&PropertyTestCase{status: TestCaseStatusPassed, targetContract: contract}, colors.GreenBold},
		{&AssertionTestCase{status: TestCaseStatusNotStarted, targetContract: contract}, colors.YellowBold},
		{&AssertionTestCase{status: TestCaseStatusPassed, targetContract: contract}, colors.GreenBold},
		{&OptimizationTestCase{status: TestCaseStatusNotStarted, targetContract: contract}, colors.YellowBold},
	}

	for _, test := range tests {
		// Compare the color function itself, as colorized strings are identical when the terminal does not support colors.
		statusColor := test.testCase.LogMessage().Elements()[0]
		assert.Equal(t, reflect.ValueOf(test.color).Pointer(), reflect.ValueOf(statusColor).Pointer(),
			"unexpected color for %s", test.testCase.Message())
	}
}
