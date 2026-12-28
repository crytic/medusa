package fuzzing

import (
	"encoding/json"
	"testing"

	"github.com/crytic/medusa/fuzzing/config"
	"github.com/crytic/medusa/fuzzing/executiontracer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// collectTraceCalls returns the provided trace call and every call nested within it, and the name of every event
// emitted within them.
func collectTraceCalls(call *executiontracer.TraceCall) ([]*executiontracer.TraceCall, []string) {
	traceCalls := []*executiontracer.TraceCall{call}
	eventNames := make([]string, 0)
	for _, step := range call.Steps {
		if step.Event != nil {
			eventNames = append(eventNames, step.Event.Name)
		}
		if step.Call != nil {
			nestedCalls, nestedEventNames := collectTraceCalls(step.Call)
			traceCalls = append(traceCalls, nestedCalls...)
			eventNames = append(eventNames, nestedEventNames...)
		}
	}
	return traceCalls, eventNames
}

// TestStructuredExecutionTraces verifies the machine-readable form of execution traces describes nested calls,
// proxy calls, contract creations, events, revert reasons, custom errors, panics and self-destructs.
func TestStructuredExecutionTraces(t *testing.T) {
	checksPerTest := map[string]func(t *testing.T, traceCalls []*executiontracer.TraceCall, eventNames []string){
		"testdata/contracts/execution_tracing/call_and_deployment_args.sol": func(t *testing.T, traceCalls []*executiontracer.TraceCall, eventNames []string) {
			// The deployment and the call both have their arguments decoded.
			arguments := make(map[string]string)
			for _, traceCall := range traceCalls {
				if traceCall.Arguments != nil {
					arguments[traceCall.Kind] += *traceCall.Arguments
				}
			}
			assert.Contains(t, arguments[executiontracer.TraceCallKindCreation], "Hello from deployment args!")
			assert.Contains(t, arguments[executiontracer.TraceCallKindCall], "Hello from call args!")
		},
		"testdata/contracts/execution_tracing/event_emission.sol": func(t *testing.T, traceCalls []*executiontracer.TraceCall, eventNames []string) {
			assert.Contains(t, eventNames, "TestEvent")
			assert.Contains(t, eventNames, "TestIndexedEvent")
			assert.Contains(t, eventNames, "TestMixedEvent")
		},
		"testdata/contracts/execution_tracing/proxy_call.sol": func(t *testing.T, traceCalls []*executiontracer.TraceCall, eventNames []string) {
			// The delegate call runs another contract's code, at the address of the calling contract.
			proxyCalls := 0
			for _, traceCall := range traceCalls {
				if traceCall.Kind == executiontracer.TraceCallKindProxyCall {
					proxyCalls++
					assert.Equal(t, "InnerDeploymentContract", traceCall.Contract)
					require.NotNil(t, traceCall.CodeAddress)
					assert.NotEqual(t, traceCall.To, *traceCall.CodeAddress)
					require.NotNil(t, traceCall.Arguments)
					assert.Contains(t, *traceCall.Arguments, "Hello from proxy call args!")
				}
			}
			assert.Positive(t, proxyCalls)
		},
		"testdata/contracts/execution_tracing/revert_custom_error.sol": func(t *testing.T, traceCalls []*executiontracer.TraceCall, eventNames []string) {
			errors := make([]string, 0)
			for _, traceCall := range traceCalls {
				if traceCall.Status == executiontracer.TraceCallStatusRevert {
					errors = append(errors, traceCall.Error)
				}
			}
			require.NotEmpty(t, errors)
			assert.Contains(t, errors[0], "CustomError(")
			assert.Contains(t, errors[0], "Hello from a custom error!")
		},
		"testdata/contracts/execution_tracing/revert_reasons.sol": func(t *testing.T, traceCalls []*executiontracer.TraceCall, eventNames []string) {
			errors := make([]string, 0)
			for _, traceCall := range traceCalls {
				if traceCall.Status == executiontracer.TraceCallStatusRevert {
					errors = append(errors, traceCall.Error)
				}
			}
			assert.Contains(t, errors, "RevertingContract was called and reverted.")
		},
		"testdata/contracts/execution_tracing/self_destruct.sol": func(t *testing.T, traceCalls []*executiontracer.TraceCall, eventNames []string) {
			selfDestructed := false
			for _, traceCall := range traceCalls {
				selfDestructed = selfDestructed || traceCall.SelfDestructed
			}
			assert.True(t, selfDestructed)
		},
	}
	for filePath, check := range checksPerTest {
		runFuzzerTest(t, &fuzzerSolcFileTest{
			filePath: filePath,
			configUpdates: func(config *config.ProjectConfig) {
				config.Fuzzing.TargetContracts = []string{"TestContract"}
				config.Fuzzing.Testing.PropertyTesting.Enabled = false
				config.Fuzzing.Testing.OptimizationTesting.Enabled = false
				config.Slither.UseSlither = false
			},
			method: func(f *fuzzerTestContext) {
				require.NoError(t, f.fuzzer.Start())

				// Inspect the failed sequence directly so tracing does not depend on reporting.
				failed := f.fuzzer.TestCasesWithStatus(TestCaseStatusFailed)
				require.NotEmpty(t, failed)
				sequence := failed[0].CallSequence()
				require.NotNil(t, sequence)
				require.NotEmpty(t, *sequence)
				trace := (*sequence)[len(*sequence)-1].ExecutionTrace
				traceCall := trace.Call()
				require.NotNil(t, traceCall, "expected a failed test with a traced call sequence")

				// The top level call is the assertion test's method, which panicked.
				assert.Equal(t, executiontracer.TraceCallKindCall, traceCall.Kind)
				assert.Equal(t, "TestContract", traceCall.Contract)
				assert.Equal(t, executiontracer.TraceCallStatusPanic, traceCall.Status)
				assert.Equal(t, "panic: assertion failed", traceCall.Error)

				// Verify what happened within the call.
				traceCalls, eventNames := collectTraceCalls(traceCall)
				check(t, traceCalls, eventNames)

				// The trace encodes to JSON.
				encoded, err := json.Marshal(trace)
				require.NoError(t, err)
				var decoded executiontracer.TraceCall
				require.NoError(t, json.Unmarshal(encoded, &decoded))
				require.Equal(t, traceCall.Status, decoded.Status)
				require.Equal(t, traceCall.Contract, decoded.Contract)
				require.Len(t, decoded.Steps, len(traceCall.Steps))
			},
		})
	}
}
