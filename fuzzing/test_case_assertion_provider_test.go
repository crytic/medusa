package fuzzing

import (
	"testing"

	"github.com/crytic/medusa-geth/accounts/abi"
	"github.com/crytic/medusa-geth/core"
	"github.com/crytic/medusa-geth/core/vm"
	"github.com/crytic/medusa-geth/crypto"
	"github.com/crytic/medusa/chain/types"
	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/fuzzing/config"
	"github.com/crytic/medusa/fuzzing/contracts"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestAssertionShrinkingPreservesCustomError ensures that a call sequence which failed an assertion test by reverting
// with a configured custom error is only shrunk to call sequences which revert with the same custom error, and that a
// call sequence which failed due to a panic is not shrunk to one which reverts with a custom error.
func TestAssertionShrinkingPreservesCustomError(t *testing.T) {
	// Create a provider which treats two custom errors as assertion failures for a single tested method.
	projectConfig, err := config.GetDefaultProjectConfig("")
	require.NoError(t, err)
	contract := contracts.NewContract("TestContract", "", nil, nil)
	method := abi.NewMethod("check", "check", abi.Function, "nonpayable", false, false, nil, nil)
	insolvent := [4]byte(crypto.Keccak256([]byte("Insolvent(uint256)"))[:4])
	unauthorized := [4]byte(crypto.Keccak256([]byte("Unauthorized()"))[:4])
	provider := &AssertionTestCaseProvider{
		fuzzer: &Fuzzer{config: *projectConfig},
		testCases: map[contracts.ContractMethodID]*AssertionTestCase{
			contracts.GetContractMethodID(contract, &method): {status: TestCaseStatusRunning, targetContract: contract, targetMethod: method},
		},
		customErrorSelectors: map[[4]byte]struct{}{insolvent: {}, unauthorized: {}},
	}

	// sequenceWithResult creates a call sequence of a single call to the tested method with the provided result.
	sequenceWithResult := func(executionErr error, returnData []byte) calls.CallSequence {
		element := calls.NewCallSequenceElement(contract, &calls.CallMessage{DataAbiValues: &calls.CallMessageDataAbiValues{Method: &method}}, 0, 0)
		executionResult := &core.ExecutionResult{Err: executionErr, ReturnData: returnData}
		element.ChainReference = &calls.CallSequenceElementChainReference{Block: &types.Block{MessageResults: []*types.MessageResults{{ExecutionResult: executionResult}}}}
		return calls.CallSequence{element}
	}
	sequenceRevertingWith := func(returnData []byte) calls.CallSequence {
		return sequenceWithResult(vm.ErrExecutionReverted, returnData)
	}

	// A call which does not revert should not fail the test, even if its return data starts with a configured selector.
	shrinkRequests, err := provider.callSequencePostCallTest(nil, sequenceWithResult(nil, insolvent[:]))
	require.NoError(t, err)
	assert.Empty(t, shrinkRequests)

	// assertPanic is the return data of a failed assertion, which is treated as an assertion failure by default.
	assertPanic := append(crypto.Keccak256([]byte("Panic(uint256)"))[:4], make([]byte, 32)...)
	assertPanic[len(assertPanic)-1] = 1

	// verifierFor obtains the shrink verifier for a call sequence which fails the test with the provided return data.
	verifierFor := func(returnData []byte) func(*FuzzerWorker, calls.CallSequence) (bool, error) {
		shrinkRequests, err := provider.callSequencePostCallTest(nil, sequenceRevertingWith(returnData))
		require.NoError(t, err)
		require.Len(t, shrinkRequests, 1)
		return shrinkRequests[0].VerifierFunction
	}

	tests := []struct {
		name               string
		original, shrunken []byte
		expected           bool
	}{
		{"same custom error", append(insolvent[:], make([]byte, 32)...), insolvent[:], true},
		{"different custom error", insolvent[:], unauthorized[:], false},
		{"custom error to panic", insolvent[:], assertPanic, false},
		{"panic to custom error", assertPanic, insolvent[:], false},
		{"same panic", assertPanic, assertPanic, true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			valid, err := verifierFor(test.original)(nil, sequenceRevertingWith(test.shrunken))
			require.NoError(t, err)
			assert.Equal(t, test.expected, valid)
		})
	}
}
