package fuzzing

import (
	"errors"
	"math/big"
	"testing"

	"github.com/crytic/medusa/fuzzing/config"
	"github.com/crytic/medusa/fuzzing/executiontracer"
	"github.com/crytic/medusa/fuzzing/report"
	"github.com/stretchr/testify/require"
)

func TestSequenceProperties(t *testing.T) {
	for _, all := range []bool{true, false} {
		runFuzzerTest(t, &fuzzerSolcFileTest{
			filePath: "testdata/contracts/chain/sequence_properties.sol",
			configUpdates: func(cfg *config.ProjectConfig) {
				cfg.Fuzzing.TargetContracts = []string{"PreviewParent"}
				cfg.Fuzzing.Testing.TestAllContracts = all
				cfg.Slither.UseSlither = false
			},
			method: func(fc *fuzzerTestContext) {
				t, f := fc.t, fc.fuzzer
				stop := errors.New("finished preview")
				f.Events.FuzzerStarting.Subscribe(func(FuzzerStartingEvent) error {
					input := []CallInput{
						{Contract: "PreviewParent", Method: "set", Arguments: []any{1}},
						{Contract: "PreviewParent", Method: "set", Arguments: []any{11}},
						{Contract: "PreviewParent", Method: "value"},
						{Contract: "PreviewParent", Method: "spawn"},
						{Contract: "PreviewParent", Method: "self"},
					}
					result, err := f.ExecuteSequence(input)
					require.NoError(t, err)
					require.Len(t, result.Calls, len(input))
					require.Equal(t, uint64(11), new(big.Int).SetBytes(result.Calls[2].Trace.Output).Uint64())
					require.NotNil(t, result.Calls[4].Trace.ReturnValues)
					require.NotContains(t, *result.Calls[4].Trace.ReturnValues, "only-in-property")
					if all {
						require.Len(t, result.FailedTests, 3)
						child := result.FailedTests[2]
						require.Equal(t, "PROPERTY-PreviewChild-property-child()", child.ID)
						require.Equal(t, 4, child.AfterCall)
					} else {
						require.Len(t, result.FailedTests, 2)
					}
					for _, failure := range result.FailedTests[:2] {
						require.Equal(t, report.TestTypeProperty, failure.Type)
						require.Equal(t, 2, failure.AfterCall)
						require.NotNil(t, failure.Trace)
					}
					limit, reverted := result.FailedTests[0].Trace, result.FailedTests[1].Trace
					require.Equal(t, "property_limit()", limit.Method)
					require.Equal(t, executiontracer.TraceCallStatusSuccess, limit.Status)
					require.Equal(t, make([]byte, 32), []byte(limit.Output))
					require.Equal(t, "property_revert()", reverted.Method)
					require.Equal(t, executiontracer.TraceCallStatusRevert, reverted.Status)
					require.Contains(t, reverted.Error, "too large")
					clean, err := f.ExecuteSequence(input[:1])
					require.NoError(t, err)
					require.Empty(t, clean.FailedTests)
					deployments, err := f.DeployedContracts()
					require.NoError(t, err)
					require.Len(t, deployments, 1)
					for _, test := range f.TestCases() {
						require.Equal(t, TestCaseStatusNotStarted, test.Status())
					}
					return stop
				})
				require.ErrorIs(t, f.Start(), stop)
			},
		})
	}
}
