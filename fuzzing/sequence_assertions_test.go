package fuzzing

import (
	"errors"
	"testing"

	"github.com/crytic/medusa/fuzzing/config"
	"github.com/crytic/medusa/fuzzing/executiontracer"
	"github.com/crytic/medusa/fuzzing/report"
	"github.com/stretchr/testify/require"
)

func TestSequenceAssertions(t *testing.T) {
	for _, failOnAssertion := range []bool{true, false} {
		runFuzzerTest(t, &fuzzerSolcFileTest{
			filePath: "testdata/contracts/assertions/assert_and_property_test.sol",
			configUpdates: func(cfg *config.ProjectConfig) {
				cfg.Fuzzing.TargetContracts = []string{"TestContract"}
				cfg.Fuzzing.Testing.AssertionTesting.PanicCodeConfig.FailOnAssertion = failOnAssertion
				cfg.Fuzzing.Testing.PropertyTesting.Enabled = false
				cfg.Slither.UseSlither = false
			},
			method: func(fc *fuzzerTestContext) {
				t, f := fc.t, fc.fuzzer
				stop := errors.New("finished preview")
				f.Events.FuzzerStarting.Subscribe(func(FuzzerStartingEvent) error {
					assertion := CallInput{Contract: "TestContract", Method: "failing_assert_method", Arguments: []any{1}}
					result, err := f.ExecuteSequence([]CallInput{
						{Contract: "TestContract", Method: "property_failing_property"},
						assertion, assertion,
					})
					require.NoError(t, err)
					require.Len(t, result.Calls, 3)
					require.Equal(t, executiontracer.TraceCallStatusPanic, result.Calls[1].Trace.Status)
					if failOnAssertion {
						require.Len(t, result.FailedTests, 1)
						failed := result.FailedTests[0]
						require.Equal(t, 2, failed.AfterCall)
						require.Equal(t, report.TestTypeAssertion, failed.Type)
						require.Equal(t, "ASSERTION-TestContract-failing-assert-method(uint256)", failed.ID)
						require.Equal(t, "Assertion Test: TestContract.failing_assert_method(uint256)", failed.Name)
					} else {
						require.Empty(t, result.FailedTests)
					}
					for _, test := range f.TestCases() {
						require.Equal(t, TestCaseStatusNotStarted, test.Status())
						require.Nil(t, test.CallSequence())
					}
					return stop
				})
				require.ErrorIs(t, f.Start(), stop)
			},
		})
	}
}
