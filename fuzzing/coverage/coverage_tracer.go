package coverage

import (
	"math/big"
	"math/bits"

	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa-geth/core/tracing"
	coretypes "github.com/crytic/medusa-geth/core/types"
	"github.com/crytic/medusa-geth/core/vm"
	"github.com/crytic/medusa-geth/eth/tracers"
	"github.com/crytic/medusa/chain"
	"github.com/crytic/medusa/chain/types"
	"github.com/crytic/medusa/fuzzing/contracts"
	"github.com/crytic/medusa/logging"
)

// coverageTracerResultsKey describes the key to use when storing tracer results in call message results, or when
// querying them.
const coverageTracerResultsKey = "CoverageTracerResults"

// GetCoverageTracerResults obtains CoverageMaps stored by a CoverageTracer from message results. This is nil if
// no CoverageMaps were recorded by a tracer (e.g. CoverageTracer was not attached during this message execution).
func GetCoverageTracerResults(messageResults *types.MessageResults) *CoverageMaps {
	// Try to obtain the results the tracer should've stored.
	if genericResult, ok := messageResults.AdditionalResults[coverageTracerResultsKey]; ok {
		if castedResult, ok := genericResult.(*CoverageMaps); ok {
			return castedResult
		}
	}

	// If we could not obtain them, return nil.
	return nil
}

// RemoveCoverageTracerResults removes CoverageMaps stored by a CoverageTracer from message results.
func RemoveCoverageTracerResults(messageResults *types.MessageResults) {
	delete(messageResults.AdditionalResults, coverageTracerResultsKey)
}

// CoverageTracer implements tracers.Tracer to collect information such as coverage maps
// for fuzzing campaigns from EVM execution traces.
type CoverageTracer struct {
	// coverageMaps describes the execution coverage recorded. Call frames which errored are not recorded.
	coverageMaps *CoverageMaps

	// callFrameStates describes the state tracked by the tracer per call frame.
	callFrameStates []*coverageTracerCallFrameState

	// callDepth refers to the current EVM depth during tracing.
	callDepth int

	evmContext *tracing.VMContext

	// nativeTracer is the underlying tracer used to capture EVM execution.
	nativeTracer *chain.TestChainTracer

	// codeHashCache maps runtime code hashes to coverage identifiers. Creation
	// frames and foreign scopes may lack a usable code hash and bypass it.
	codeHashCache map[common.Hash]common.Hash

	// initialContractsSet records the set of contract addresses present in the base chain,
	// before any contracts are added by test sequences. Only these addresses will be recorded
	// in coverage; others will be replaced with the zero address to prevent infinitely growing corpus.
	initialContractsSet *map[common.Address]struct{}

	// runtimeBytecodeResolver identifies contracts by their declared immutable ranges.
	runtimeBytecodeResolver *RuntimeBytecodeResolver
}

// coverageTracerCallFrameState tracks state across call frames in the tracer.
type coverageTracerCallFrameState struct {
	// Some fields, such as address, are not initialized until OnOpcode is called.
	// initialized tracks whether or not this has happened yet.
	initialized bool

	// create indicates whether the current call frame is executing on init bytecode (deploying a contract).
	create bool

	// pendingCoverageMap describes the coverage maps recorded for this call frame.
	pendingCoverageMap *CoverageMaps

	// lookupHash describes the hash used to look up the ContractCoverageMap being updated in this frame.
	lookupHash *common.Hash

	// lastPC is the most recent PC that has been executed. Used for coverage tracking.
	lastPC uint64

	// address is used by OnOpcode to cache the result of scope.Address(), which is slow.
	// It records the address of the current contract.
	address common.Address

	// justJumped indicates whether or not the most recent instruction (the one indicated by lastPC) was JUMP/JUMPI.
	justJumped bool
}

// NewCoverageTracer returns a new CoverageTracer.
func NewCoverageTracer() *CoverageTracer {
	return newCoverageTracer(nil)
}

// NewCoverageTracerWithContractDefinitions returns a coverage tracer that can resolve compiler-declared immutable
// runtime ranges. NewCoverageTracer remains unchanged for callers that do not have compilation definitions.
func NewCoverageTracerWithContractDefinitions(contractDefinitions contracts.Contracts) (*CoverageTracer, error) {
	resolver, err := NewRuntimeBytecodeResolver(contractDefinitions)
	if err != nil {
		return nil, err
	}
	return newCoverageTracer(resolver), nil
}

// NewCoverageTracerWithRuntimeBytecodeResolver returns a tracer using a shared, read-only runtime resolver.
func NewCoverageTracerWithRuntimeBytecodeResolver(resolver *RuntimeBytecodeResolver) *CoverageTracer {
	return newCoverageTracer(resolver)
}

func newCoverageTracer(runtimeResolver *RuntimeBytecodeResolver) *CoverageTracer {
	tracer := &CoverageTracer{
		coverageMaps:            NewCoverageMaps(),
		callFrameStates:         make([]*coverageTracerCallFrameState, 0),
		codeHashCache:           make(map[common.Hash]common.Hash),
		runtimeBytecodeResolver: runtimeResolver,
	}
	nativeTracer := &tracers.Tracer{
		Hooks: &tracing.Hooks{
			OnTxStart: tracer.OnTxStart,
			OnEnter:   tracer.OnEnter,
			OnExit:    tracer.OnExit,
			OnOpcode:  tracer.OnOpcode,
		},
	}
	tracer.nativeTracer = &chain.TestChainTracer{Tracer: nativeTracer, CaptureTxEndSetAdditionalResults: tracer.CaptureTxEndSetAdditionalResults}

	return tracer
}

// NativeTracer returns the underlying TestChainTracer.
func (t *CoverageTracer) NativeTracer() *chain.TestChainTracer {
	return t.nativeTracer
}

// SetInitialContractsSet sets the initialContractsSet value (see above).
func (t *CoverageTracer) SetInitialContractsSet(initialContractsSet *map[common.Address]struct{}) {
	t.initialContractsSet = initialContractsSet
}

// BLANK_ADDRESS is an all-zero address; it's a global var so that we don't have to recalculate (and reallocate) it every time.
var BLANK_ADDRESS = common.BytesToAddress([]byte{})

// addressForCoverage modifies an address based on the initialContractsSet value.
// This is applied to all addresses before they are recorded in the coverage map.
// If t.initialContractsSet is nil, we preserve all addresses.
// If t.initialContractsSet is defined, we only preserve addresses present in this set.
// Addresses not present in this set are zeroed to prevent issues with infinitely growing corpus.
func (t *CoverageTracer) addressForCoverage(address common.Address) common.Address {
	if t.initialContractsSet == nil {
		return address
	} else if _, ok := (*t.initialContractsSet)[address]; ok {
		return address
	} else {
		return BLANK_ADDRESS
	}
}

// OnTxStart is called upon the start of transaction execution, as defined by tracers.Tracer.
func (t *CoverageTracer) OnTxStart(vm *tracing.VMContext, tx *coretypes.Transaction, from common.Address) {
	// Reset our call frame states
	t.callDepth = 0
	t.coverageMaps = NewCoverageMaps()
	t.callFrameStates = make([]*coverageTracerCallFrameState, 0)
	t.evmContext = vm
}

// OnEnter initializes the tracing operation for the top of a call frame, as defined by tracers.Tracer.
func (t *CoverageTracer) OnEnter(depth int, typ byte, from common.Address, to common.Address, input []byte, gas uint64, value *big.Int) {
	// Check to see if this is the top level call frame
	isTopLevelFrame := depth == 0

	// Increment call frame depth if it is not the top level call frame
	if !isTopLevelFrame {
		t.callDepth++
	}

	// Create our state tracking struct for this frame.
	t.callFrameStates = append(t.callFrameStates, &coverageTracerCallFrameState{
		create:             typ == byte(vm.CREATE) || typ == byte(vm.CREATE2),
		pendingCoverageMap: NewCoverageMaps(),
	})
}

// OnExit is called after a call to finalize tracing completes for the top of a call frame, as defined by tracers.Tracer.
func (t *CoverageTracer) OnExit(depth int, output []byte, gasUsed uint64, err error, reverted bool) {
	currentCallFrameState := t.callFrameStates[t.callDepth]
	currentCoverageMap := currentCallFrameState.pendingCoverageMap

	// Record the exit in our coverage map
	// We should always be initialized here, but if we aren't then fields like address will be messed up, so we check to be sure
	if currentCallFrameState.initialized && currentCallFrameState.lookupHash != nil {
		var markerXor uint64
		if reverted {
			markerXor = REVERT_MARKER_XOR
		} else {
			markerXor = RETURN_MARKER_XOR
		}
		marker := bits.RotateLeft64(currentCallFrameState.lastPC, 32) ^ markerXor
		_, coverageUpdateErr := currentCoverageMap.UpdateAt(t.addressForCoverage(currentCallFrameState.address), *currentCallFrameState.lookupHash, marker)
		if coverageUpdateErr != nil {
			logging.GlobalLogger.Panic("Coverage tracer failed to update coverage map while tracing state", coverageUpdateErr)
		}
	}

	// Check to see if this is the top level call frame
	isTopLevelFrame := depth == 0

	// Commit all our coverage maps up one call frame.
	var coverageUpdateErr error
	if isTopLevelFrame {
		// Update the final coverage map if this is the top level call frame
		_, coverageUpdateErr = t.coverageMaps.Update(currentCoverageMap)
	} else {
		// Move coverage up one call frame
		_, coverageUpdateErr = t.callFrameStates[t.callDepth-1].pendingCoverageMap.Update(currentCoverageMap)

		// Pop the state tracking struct for this call frame off the stack and decrement the call depth
		t.callFrameStates = t.callFrameStates[:t.callDepth]
		t.callDepth--
	}
	if coverageUpdateErr != nil {
		logging.GlobalLogger.Panic("Coverage tracer failed to update coverage map during capture end", coverageUpdateErr)
	}

}

// OnOpcode records data from an EVM state update, as defined by tracers.Tracer.
func (t *CoverageTracer) OnOpcode(pc uint64, op byte, gas, cost uint64, scope tracing.OpContext, rData []byte, depth int, err error) {
	// Obtain our call frame state tracking struct
	callFrameState := t.callFrameStates[t.callDepth]

	// Back up these values before we overwrite them
	initialized := callFrameState.initialized
	justJumped := callFrameState.justJumped
	lastPC := callFrameState.lastPC

	// Record some info about where we are
	callFrameState.lastPC = pc
	callFrameState.justJumped = vm.OpCode(op) == vm.JUMP || vm.OpCode(op) == vm.JUMPI
	if !initialized {
		callFrameState.initialized = true
		callFrameState.address = scope.Address()
	}

	// Now record coverage, if applicable. Otherwise return

	var marker uint64
	if !initialized { // first opcode
		marker = bits.RotateLeft64(ENTER_MARKER_XOR, 32) ^ pc
	} else if justJumped {
		marker = bits.RotateLeft64(lastPC, 32) ^ pc
	} else {
		return
	}

	// Resolve the contract only on the first coverage update in this frame.
	if callFrameState.lookupHash == nil {
		contract := vm.ContractFromScope(scope)
		var lookupHash common.Hash
		if callFrameState.create {
			lookupHash = getContractCoverageMapHash(scope.ContractCode(), true)
		} else if contract == nil || contract.CodeHash == (common.Hash{}) {
			lookupHash = runtimeCoverageMapHash(scope.ContractCode(), t.runtimeBytecodeResolver)
		} else {
			var cached bool
			lookupHash, cached = t.codeHashCache[contract.CodeHash]
			if !cached {
				lookupHash = runtimeCoverageMapHash(scope.ContractCode(), t.runtimeBytecodeResolver)
				t.codeHashCache[contract.CodeHash] = lookupHash
			}
		}
		callFrameState.lookupHash = &lookupHash
	}

	// Record coverage for this location in our map.
	_, coverageUpdateErr := callFrameState.pendingCoverageMap.UpdateAt(t.addressForCoverage(callFrameState.address), *callFrameState.lookupHash, marker)
	if coverageUpdateErr != nil {
		logging.GlobalLogger.Panic("Coverage tracer failed to update coverage map while tracing state", coverageUpdateErr)
	}
}

// CaptureTxEndSetAdditionalResults can be used to set additional results captured from execution tracing. If this
// tracer is used during transaction execution (block creation), the results can later be queried from the block.
// This method will only be called on the added tracer if it implements the extended TestChainTracer interface.
func (t *CoverageTracer) CaptureTxEndSetAdditionalResults(results *types.MessageResults) {
	// Store our tracer results.
	results.AdditionalResults[coverageTracerResultsKey] = t.coverageMaps
}
