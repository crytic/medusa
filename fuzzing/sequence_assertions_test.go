package fuzzing

import (
	"bytes"
	"errors"
	"sync"
	"testing"

	"github.com/crytic/medusa/logging"

	"github.com/crytic/medusa/fuzzing/config"
	"github.com/crytic/medusa/fuzzing/executiontracer"
	"github.com/crytic/medusa/fuzzing/report"
	"github.com/stretchr/testify/require"
)

// registrationObserver attempts a preview while the first test is still being registered.
type registrationObserver struct {
	once sync.Once
	f    *Fuzzer
	err  error
}

func (o *registrationObserver) Write(data []byte) (int, error) {
	if bytes.Contains(data, []byte("Assertion Test: TestContract.")) {
		o.once.Do(func() {
			_, o.err = o.f.ExecuteSequence([]CallInput{{Contract: "TestContract", Method: "failing_assert_method", Arguments: []any{1}}})
		})
	}
	return len(data), nil
}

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
				observer := &registrationObserver{f: f}
				f.logger.AddWriter(observer, logging.STRUCTURED, false)
				defer f.logger.RemoveWriter(observer, logging.STRUCTURED, false)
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
				require.ErrorIs(t, observer.err, ErrNoCampaignRunning)
			},
		})
	}
}
