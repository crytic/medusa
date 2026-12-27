package chain

import (
	"math/big"
	"slices"

	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa-geth/core/tracing"
	coretypes "github.com/crytic/medusa-geth/core/types"
	"github.com/crytic/medusa-geth/eth/tracers"
	"github.com/crytic/medusa/chain/types"
)

// TestChainTracer is an extended tracers.Tracer which can be used with a TestChain to store any captured
// information within call results, recorded in each block produced.
type TestChainTracer struct {
	// tracers.Tracer is extended by this logger.
	*tracers.Tracer

	// CaptureLogReader receives the log reader for this execution before OnTxStart.
	// Upstream's VMContext exposes a read-only state view, which does not provide logs.
	CaptureLogReader func(state types.LogReader)

	// CaptureTxEndSetAdditionalResults can be used to set additional results captured from execution tracing. If this
	// tracer is used during transaction execution (block creation), the results can later be queried from the block.
	// This method will only be called on the added tracer if it implements the extended TestChainTracer interface.
	CaptureTxEndSetAdditionalResults func(results *types.MessageResults)
}

// TestChainTracerRouter acts as a tracers.Tracer, allowing multiple tracers to be used in
// place of one. When this tracer receives callback, it calls upon its underlying tracers.
type TestChainTracerRouter struct {
	// tracers refers to the internally recorded tracers.Tracer instances to route all calls to.
	tracers      []*TestChainTracer
	nativeTracer *TestChainTracer
}

// NewTestChainTracerRouter returns a new TestChainTracerRouter instance with no registered tracers.
func NewTestChainTracerRouter() *TestChainTracerRouter {
	tracer := &TestChainTracerRouter{
		tracers: make([]*TestChainTracer, 0),
	}
	innerTracer := &tracers.Tracer{
		Hooks: &tracing.Hooks{
			OnTxStart:  tracer.OnTxStart,
			OnTxEndV2:  tracer.OnTxEndV2,
			OnEnter:    tracer.OnEnter,
			OnExit:     tracer.OnExit,
			OnOpcodeV2: tracer.OnOpcodeV2,
			OnFaultV2:  tracer.OnFaultV2,
		},
	}
	tracer.nativeTracer = &TestChainTracer{
		Tracer:                           innerTracer,
		CaptureLogReader:                 tracer.CaptureLogReader,
		CaptureTxEndSetAdditionalResults: tracer.CaptureTxEndSetAdditionalResults,
	}

	return tracer

}

// NativeTracer returns the underlying TestChainTracer.
func (t *TestChainTracerRouter) NativeTracer() *TestChainTracer {
	return t.nativeTracer
}

// AddTracer adds a TestChainTracer to the TestChainTracerRouter so that all other tracing.Hooks calls are forwarded to it.
func (t *TestChainTracerRouter) AddTracer(tracer *TestChainTracer) {
	t.AddTracers(tracer)
}

// AddTracers adds TestChainTracers to the TestChainTracerRouter so that all other tracing.Hooks calls are forwarded.
func (t *TestChainTracerRouter) AddTracers(tracers ...*TestChainTracer) {
	t.tracers = append(t.tracers, tracers...)
}

// Tracers returns the tracers.Tracer instances added to the TestChainTracerRouter.
func (t *TestChainTracerRouter) Tracers() []*TestChainTracer {
	return slices.Clone(t.tracers)
}

// CaptureLogReader forwards the log reader through nested tracer routers.
func (t *TestChainTracerRouter) CaptureLogReader(state types.LogReader) {
	for _, tracer := range t.tracers {
		if tracer.CaptureLogReader != nil {
			tracer.CaptureLogReader(state)
		}
	}
}

// OnTxStart is called upon the start of transaction execution, as defined by tracers.Tracer.
func (t *TestChainTracerRouter) OnTxStart(vm *tracing.VMContext, tx *coretypes.Transaction, from common.Address) {
	// Call the underlying method for each registered tracer.
	for _, tracer := range t.tracers {
		if tracer.OnTxStart != nil {
			tracer.OnTxStart(vm, tx, from)
		}
	}
}

// OnTxEnd is called upon the end of transaction execution, as defined by tracers.Tracer.
func (t *TestChainTracerRouter) OnTxEnd(receipt *coretypes.Receipt, err error) {
	t.OnTxEndV2(receipt, nil, err)
}

// OnTxEndV2 forwards the execution and state gas breakdown to tracers that accept it.
func (t *TestChainTracerRouter) OnTxEndV2(receipt *coretypes.Receipt, usage *tracing.TxGasUsage, err error) {
	for _, tracer := range t.tracers {
		tracer.EmitTxEnd(receipt, usage, err)
	}
}

// OnEnter initializes the tracing operation for the top of a call frame, as defined by tracers.Tracer.
func (t *TestChainTracerRouter) OnEnter(depth int, typ byte, from common.Address, to common.Address, input []byte, gas uint64, value *big.Int) {
	// Call the underlying method for each registered tracer.
	for _, tracer := range t.tracers {
		if tracer.OnEnter != nil {
			tracer.OnEnter(depth, typ, from, to, input, gas, value)
		}
	}
}

// OnExit is called after a call to finalize tracing completes for the top of a call frame, as defined by tracers.Tracer.
func (t *TestChainTracerRouter) OnExit(depth int, output []byte, gasUsed uint64, err error, reverted bool) {
	// Call the underlying method for each registered tracer.
	for _, tracer := range t.tracers {
		if tracer.OnExit != nil {
			tracer.OnExit(depth, output, gasUsed, err, reverted)
		}
	}
}

// OnOpcode records data from an EVM state update, as defined by tracers.Tracer.
func (t *TestChainTracerRouter) OnOpcode(pc uint64, op byte, gas, cost uint64, scope tracing.OpContext, rData []byte, depth int, err error) {
	t.OnOpcodeV2(pc, op, tracing.Gas{Execution: gas}, tracing.OpCost{Execution: cost}, scope, rData, depth, err)
}

// OnOpcodeV2 forwards both gas dimensions and preserves legacy opcode hooks.
func (t *TestChainTracerRouter) OnOpcodeV2(pc uint64, op byte, gas tracing.Gas, cost tracing.OpCost, scope tracing.OpContext, rData []byte, depth int, err error) {
	for _, tracer := range t.tracers {
		tracer.EmitOpcode(pc, op, gas, cost, scope, rData, depth, err)
	}
}

// OnFault records an execution fault, as defined by tracers.Tracer.
func (t *TestChainTracerRouter) OnFault(pc uint64, op byte, gas, cost uint64, scope tracing.OpContext, depth int, err error) {
	t.OnFaultV2(pc, op, tracing.Gas{Execution: gas}, tracing.OpCost{Execution: cost}, scope, depth, err)
}

// OnFaultV2 forwards both gas dimensions and preserves legacy fault hooks.
func (t *TestChainTracerRouter) OnFaultV2(pc uint64, op byte, gas tracing.Gas, cost tracing.OpCost, scope tracing.OpContext, depth int, err error) {
	for _, tracer := range t.tracers {
		tracer.EmitFault(pc, op, gas, cost, scope, depth, err)
	}
}

func (t *TestChainTracerRouter) OnCodeChange(a common.Address, prevCodeHash common.Hash, prev []byte, codeHash common.Hash, code []byte) {
	// Call the underlying method for each registered tracer.

	for _, tracer := range t.tracers {
		if tracer.OnCodeChange != nil {
			tracer.OnCodeChange(a, prevCodeHash, prev, codeHash, code)
		}
	}

}

// CaptureTxEndSetAdditionalResults can be used to set additional results captured from execution tracing. If this
// tracer is used during transaction execution (block creation), the results can later be queried from the block.
// This method will only be called on the added tracer if it implements the extended TestChainTracer interface.
func (t *TestChainTracerRouter) CaptureTxEndSetAdditionalResults(results *types.MessageResults) {
	// Call the underlying method for each registered tracer.
	for _, tracer := range t.tracers {
		if tracer.CaptureTxEndSetAdditionalResults != nil {
			tracer.CaptureTxEndSetAdditionalResults(results)
		}
	}
}
