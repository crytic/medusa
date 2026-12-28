package executiontracer

import (
	"maps"
	"math/big"
	"slices"

	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa-geth/core"
	"github.com/crytic/medusa-geth/core/tracing"
	coretypes "github.com/crytic/medusa-geth/core/types"
	"github.com/crytic/medusa-geth/core/vm"
	"github.com/crytic/medusa-geth/eth/tracers"
	"github.com/crytic/medusa/chain"
	"github.com/crytic/medusa/chain/types"
	"github.com/crytic/medusa/fuzzing/config"
	"github.com/crytic/medusa/fuzzing/contracts"
	"github.com/crytic/medusa/utils"
)

// CallWithExecutionTrace obtains an execution trace for a given call, on the provided chain, using the state
// provided. If a nil state is provided, the current chain state will be used.
// Returns the ExecutionTrace for the call or an error if one occurs.
func CallWithExecutionTrace(testChain *chain.TestChain, contractDefinitions contracts.Contracts, msg *core.Message, state types.MedusaStateDB, verbosity config.VerbosityLevel) (*core.ExecutionResult, *ExecutionTrace, error) {
	// Create an execution tracer
	executionTracer := NewExecutionTracer(contractDefinitions, testChain, verbosity)
	defer executionTracer.Close()

	// Call the contract on our chain with the provided state.
	executionResult, err := testChain.CallContract(msg, state, executionTracer.NativeTracer())
	if err != nil {
		return nil, nil, err
	}

	// Obtain our trace
	hash := utils.MessageToTransaction(msg).Hash()
	trace := executionTracer.GetTrace(hash)

	// Return the trace
	return executionResult, trace, nil
}

// ExecutionTracer records execution information into an ExecutionTrace, containing information about each call
// scope entered and exited.
type ExecutionTracer struct {
	// evm refers to the EVM instance last captured.
	evmContext *tracing.VMContext

	// executionState provides transaction logs that are absent from the EVM's
	// read-only tracer view. It is supplied by TestChain for each execution.
	executionState types.LogReader

	// trace represents the current execution trace captured by this tracer.
	trace *ExecutionTrace

	// testChain represents the underlying chain that the execution tracer runs on
	testChain *chain.TestChain

	// traceMap describes a mapping that allows someone to retrieve the execution trace for a common transaction
	// hash.
	traceMap map[common.Hash]*ExecutionTrace

	// currentCallFrame references the current call frame being traced.
	currentCallFrame *CallFrame

	// contractDefinitions represents the contract definitions to match for execution traces.
	contractDefinitions contracts.Contracts

	// onNextCaptureState refers to methods which should be executed the next time OnOpcode executes.
	// OnOpcode is called prior to execution of an instruction. This allows actions to be performed
	// after some state is captured, on the next state capture (e.g. detecting a log instruction, but
	// using this structure to execute code later once the log is committed).
	onNextCaptureState []func()

	// nativeTracer is the underlying tracer interface that the execution tracer follows
	nativeTracer *chain.TestChainTracer

	// verbosity describes the verbosity level that will be used for the execution trace
	verbosity config.VerbosityLevel

	// currentTxHash stores the hash of the current transaction being traced
	currentTxHash common.Hash
}

// NewExecutionTracer creates a ExecutionTracer and returns it.
func NewExecutionTracer(contractDefinitions contracts.Contracts, testChain *chain.TestChain, verbosity config.VerbosityLevel) *ExecutionTracer {
	tracer := &ExecutionTracer{
		contractDefinitions: contractDefinitions,
		testChain:           testChain,
		traceMap:            make(map[common.Hash]*ExecutionTrace),
		verbosity:           verbosity,
	}
	innerTracer := &tracers.Tracer{
		Hooks: &tracing.Hooks{
			OnTxStart: tracer.OnTxStart,
			OnEnter:   tracer.OnEnter,
			OnTxEnd:   tracer.OnTxEnd,
			OnExit:    tracer.OnExit,
			OnOpcode:  tracer.OnOpcode,
		},
	}
	tracer.nativeTracer = &chain.TestChainTracer{
		Tracer: innerTracer,
		CaptureLogReader: func(state types.LogReader) {
			tracer.executionState = state
		},
	}

	return tracer
}

// NativeTracer returns the underlying TestChainTracer.
func (t *ExecutionTracer) NativeTracer() *chain.TestChainTracer {
	return t.nativeTracer

}

// Close sets the traceMap to nil and should be called after the execution tracer is finished being used.
func (t *ExecutionTracer) Close() {
	t.traceMap = nil
	t.executionState = nil
	t.evmContext = nil
}

// GetTrace returns the currently recording or last recorded execution trace by the tracer.
func (t *ExecutionTracer) GetTrace(txHash common.Hash) *ExecutionTrace {
	if trace, ok := t.traceMap[txHash]; ok {
		return trace
	}
	return nil
}

// OnTxEnd is called upon the end of transaction execution, as defined by tracers.Tracer.
func (t *ExecutionTracer) OnTxEnd(receipt *coretypes.Receipt, err error) {
	defer func() {
		t.executionState = nil
		t.evmContext = nil
	}()
	// We avoid storing the trace for this transaction. An error should realistically only occur if we hit a block gas
	// limit error. In this case, the transaction will be retried in the next block and we can retrieve the trace at
	// that time.
	if err != nil || receipt == nil {
		return
	}
	// Keep labels added during this transaction and freeze the trace before later calls can rename them.
	if t.trace != nil {
		t.trace.labels = maps.Clone(t.trace.labels)
	}
	t.traceMap[receipt.TxHash] = t.trace
}

// OnTxStart is called upon the start of transaction execution, as defined by tracers.Tracer.
func (t *ExecutionTracer) OnTxStart(vm *tracing.VMContext, tx *coretypes.Transaction, from common.Address) {
	// Reset our capture state
	t.trace = newExecutionTrace(t.contractDefinitions, t.testChain.Labels, t.verbosity)
	t.currentCallFrame = nil
	t.onNextCaptureState = nil

	// Store our evm reference
	t.evmContext = vm

	// Store the current transaction hash
	t.currentTxHash = tx.Hash()
}

// resolveCallFrameConstructorArgs resolves previously unresolved constructor argument ABI data from the call data, if
// the call frame provided represents a contract deployment.
func (t *ExecutionTracer) resolveCallFrameConstructorArgs(callFrame *CallFrame, contract *contracts.Contract) {
	// If this is a contract creation and the constructor ABI argument data has not yet been resolved, do so now.
	if callFrame.ConstructorArgsData == nil && callFrame.IsContractCreation() {
		// We simply slice the compiled bytecode leading the input data off, and we are left with the constructor
		// arguments ABI data.
		compiledInitBytecode := contract.CompiledContract().InitBytecode
		if len(compiledInitBytecode) <= len(callFrame.InputData) {
			callFrame.ConstructorArgsData = callFrame.InputData[len(compiledInitBytecode):]
		}
	}
}

// resolveCallFrameContractDefinitions resolves previously unresolved contract definitions for the To and Code addresses
// used within the provided call frame.
func (t *ExecutionTracer) resolveCallFrameContractDefinitions(callFrame *CallFrame) {
	// Try to resolve contract definitions for "to" address
	if callFrame.ToContractAbi == nil {
		// Try to resolve definitions from cheat code contracts
		if cheatCodeContract, ok := t.testChain.CheatCodeContracts()[callFrame.ToAddress]; ok {
			callFrame.ToContractName = cheatCodeContract.Name()
			callFrame.ToContractAbi = cheatCodeContract.Abi()
			callFrame.ExecutedCode = true
		} else {
			// Try to resolve definitions from compiled contracts
			toContract := t.contractDefinitions.MatchBytecode(callFrame.ToInitBytecode, callFrame.ToRuntimeBytecode)
			if toContract != nil {
				callFrame.ToContractName = toContract.Name()
				callFrame.ToContractAbi = &toContract.CompiledContract().Abi
				t.resolveCallFrameConstructorArgs(callFrame, toContract)

				// If this is a contract creation, set the code address to the address of the contract we just deployed.
				if callFrame.IsContractCreation() {
					callFrame.CodeContractName = toContract.Name()
					callFrame.CodeContractAbi = &toContract.CompiledContract().Abi
				}
			}
		}
	}

	// Try to resolve contract definitions for "code" address
	if callFrame.CodeContractAbi == nil {
		// Try to resolve definitions from cheat code contracts
		if cheatCodeContract, ok := t.testChain.CheatCodeContracts()[callFrame.CodeAddress]; ok {
			callFrame.CodeContractName = cheatCodeContract.Name()
			callFrame.CodeContractAbi = cheatCodeContract.Abi()
			callFrame.ExecutedCode = true
		} else {
			// Try to resolve definitions from compiled contracts
			codeContract := t.contractDefinitions.MatchBytecode(nil, callFrame.CodeRuntimeBytecode)
			if codeContract != nil {
				callFrame.CodeContractName = codeContract.Name()
				callFrame.CodeContractAbi = &codeContract.CompiledContract().Abi
				callFrame.ExecutedCode = true
			}
		}
	}
}

// captureEnteredCallFrame is a helper method used when a new call frame is entered to record information about it.
func (t *ExecutionTracer) captureEnteredCallFrame(fromAddress common.Address, toAddress common.Address, inputData []byte, isContractCreation bool, value *big.Int) {
	// Create our call frame struct to track data for this call frame we entered.
	callFrameData := &CallFrame{
		SenderAddress:       fromAddress,
		ToAddress:           toAddress, // Note: Set temporarily, overwritten if code executes (in OnOpcode) and the contract's address is overridden by delegatecall.
		ToContractName:      "",
		ToContractAbi:       nil,
		ToInitBytecode:      nil,
		ToRuntimeBytecode:   nil,
		CodeAddress:         toAddress,
		CodeContractName:    "",
		CodeContractAbi:     nil,
		CodeRuntimeBytecode: nil,
		Operations:          make([]any, 0),
		SelfDestructed:      false,
		InputData:           slices.Clone(inputData),
		ConstructorArgsData: nil,
		ReturnData:          nil,
		ExecutedCode:        false,
		CallValue:           value,
		ReturnError:         nil,
		ParentCallFrame:     t.currentCallFrame,
	}

	// If this is a contract creation, set the init bytecode for this call frame to the input data.
	if isContractCreation {
		callFrameData.ToInitBytecode = inputData
	}

	// Set our current call frame in our trace
	if t.trace.TopLevelCallFrame == nil {
		t.trace.TopLevelCallFrame = callFrameData
	} else {
		t.currentCallFrame.Operations = append(t.currentCallFrame.Operations, callFrameData)
	}
	t.currentCallFrame = callFrameData
}

// captureExitedCallFrame is a helper method used when a call frame is exited, to record information about it.
func (t *ExecutionTracer) captureExitedCallFrame(output []byte, err error) {
	// If this was an initial deployment, now that we're exiting, we'll want to record the finally deployed bytecodes.
	if t.currentCallFrame.ToRuntimeBytecode == nil {
		// As long as this isn't a failed contract creation, we should be able to fetch "to" byte code on exit.
		if !t.currentCallFrame.IsContractCreation() || err == nil {
			t.currentCallFrame.ToRuntimeBytecode = t.evmContext.StateDB.GetCode(t.currentCallFrame.ToAddress)
		}
	}
	if t.currentCallFrame.CodeRuntimeBytecode == nil {
		// Optimization: If the "to" and "code" addresses match, we can simply set our "code" already fetched "to"
		// runtime bytecode.
		if t.currentCallFrame.CodeAddress == t.currentCallFrame.ToAddress {
			t.currentCallFrame.CodeRuntimeBytecode = t.currentCallFrame.ToRuntimeBytecode
		} else {
			t.currentCallFrame.CodeRuntimeBytecode = t.evmContext.StateDB.GetCode(t.currentCallFrame.CodeAddress)
		}
	}

	// Resolve our contract definitions on the call frame data, if they have not been.
	t.resolveCallFrameContractDefinitions(t.currentCallFrame)

	// Set our information for this call frame
	t.currentCallFrame.ReturnData = slices.Clone(output)
	t.currentCallFrame.ReturnError = err

	// We're exiting the current frame, so set our current call frame to the parent
	t.currentCallFrame = t.currentCallFrame.ParentCallFrame
}

// OnEnter initializes the tracing operation for the top of a call frame, as defined by tracers.Tracer.
func (t *ExecutionTracer) OnEnter(depth int, typ byte, from common.Address, to common.Address, input []byte, gas uint64, value *big.Int) {
	// Capture that a new call frame was entered.
	t.captureEnteredCallFrame(from, to, input, (typ == byte(vm.CREATE) || typ == byte(vm.CREATE2)), value)
}

// OnExit is called after a call to finalize tracing completes for the top of a call frame, as defined by tracers.Tracer.
func (t *ExecutionTracer) OnExit(depth int, output []byte, gasUsed uint64, err error, reverted bool) {
	// Capture that the call frame was exited.
	t.captureExitedCallFrame(output, err)
}

// OnOpcode records data from an EVM state update, as defined by tracers.Tracer.
func (t *ExecutionTracer) OnOpcode(pc uint64, op byte, gas, cost uint64, scope tracing.OpContext, rData []byte, depth int, err error) {
	// Execute all "on next capture state" events and clear them.
	for _, eventHandler := range t.onNextCaptureState {
		eventHandler()
	}
	t.onNextCaptureState = nil

	// Now that we have executed some code, we have access to the VM scope. From this, we can populate more
	// information about our call frame. If this is a delegate or proxy call, the sender/to/code addresses should
	// be appropriately represented in this structure. The information populated earlier on frame enter represents
	// the raw call data, before delegate transformations are applied, etc.
	if !t.currentCallFrame.ExecutedCode {
		t.currentCallFrame.SenderAddress = scope.Caller()
		// This is not always the "to" address, but the current address e.g. for delegatecall.
		t.currentCallFrame.ToAddress = scope.Address()
		// Mark code as having executed in this scope, so we don't set these values again (as cheat codes may affect it).
		// We also want to know if a given call scope executed code, or simply represented a value transfer call.
		t.currentCallFrame.ExecutedCode = true
	}

	// If we encounter a SELFDESTRUCT operation, record the operation.
	if op == byte(vm.SELFDESTRUCT) {
		t.currentCallFrame.SelfDestructed = true
	}

	// If a log operation occurred, add a deferred operation to capture it.
	// TODO: Move this to OnLog
	if op == byte(vm.LOG0) || op == byte(vm.LOG1) || op == byte(vm.LOG2) || op == byte(vm.LOG3) || op == byte(vm.LOG4) {
		t.onNextCaptureState = append(t.onNextCaptureState, func() {
			logs := t.executionState.GetLogs(t.currentTxHash)
			if len(logs) == 0 {
				return
			}
			// Calls and reverted frames never get a finalized receipt. Annotate
			// a copy so their traces retain metadata without mutating state.
			log := *logs[len(logs)-1]
			log.TxHash = t.currentTxHash
			log.TxIndex = uint(t.executionState.TxIndex())
			log.Index = t.executionState.LogCount() - 1
			log.BlockNumber = t.evmContext.BlockNumber.Uint64()
			// A warp cheat code can change the block time after OnTxStart.
			log.BlockTimestamp = t.evmContext.Time
			if live := t.testChain.PendingBlockContext(); live != nil {
				log.BlockTimestamp = live.Time
			}
			if pending := t.testChain.PendingBlock(); pending != nil {
				log.BlockHash = pending.Hash
			} else {
				log.BlockHash = t.testChain.Head().Hash
			}
			t.currentCallFrame.Operations = append(t.currentCallFrame.Operations, &log)
		})
	}
}
