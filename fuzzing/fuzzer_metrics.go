package fuzzing

import (
	"math/big"
	"sync"

	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/fuzzing/reverts"
)

// FuzzerMetrics represents a struct tracking metrics for a Fuzzer run.
type FuzzerMetrics struct {
	// Each worker slot keeps its metrics across worker resets.
	workerMetrics []fuzzerWorkerMetrics
}

// fuzzerWorkerMetrics represents metrics for a single FuzzerWorker instance.
type fuzzerWorkerMetrics struct {
	mu sync.Mutex

	// sequencesTested is the amount of sequences of transactions which tests were run against.
	sequencesTested big.Int

	// failedSequences is the amount of sequences of transactions which tests failed.
	failedSequences big.Int

	// callsTested is the amount of transactions/calls the fuzzer executed and ran tests against.
	callsTested big.Int

	// revertMetricsChan is the channel for sending revert metrics updates to the revert reporter.
	// Note that the channel can be nil here if revert metrics are not enabled
	revertMetricsChan chan reverts.RevertMetricsUpdate

	// gasUsed is the amount of gas the fuzzer executed and ran tests against.
	gasUsed big.Int

	// workerStartupCount is the amount of times the worker was generated, or re-generated for this index.
	workerStartupCount big.Int

	// shrinking indicates whether the fuzzer worker is currently shrinking.
	shrinking bool
}

// newFuzzerMetrics obtains a new FuzzerMetrics struct for a given number of workers specified by workerCount.
// An optional channel for sending revert metrics updates to the revert reporter is also provided.
// Returns the new FuzzerMetrics object.
func newFuzzerMetrics(workerCount int, revertMetricsCh chan reverts.RevertMetricsUpdate) *FuzzerMetrics {
	// Create a new metrics struct and return it with as many slots as required.
	metrics := FuzzerMetrics{
		workerMetrics: make([]fuzzerWorkerMetrics, workerCount),
	}
	for i := range metrics.workerMetrics {
		metrics.workerMetrics[i].revertMetricsChan = revertMetricsCh
	}
	return &metrics
}

// sum reads the requested counter from each worker slot under its own lock.
func (m *FuzzerMetrics) sum(counter func(*fuzzerWorkerMetrics) *big.Int) *big.Int {
	total := new(big.Int)
	for i := range m.workerMetrics {
		worker := &m.workerMetrics[i]
		worker.mu.Lock()
		total.Add(total, counter(worker))
		worker.mu.Unlock()
	}
	return total
}

// FailedSequences returns the number of sequences that led to failures across all workers.
func (m *FuzzerMetrics) FailedSequences() *big.Int {
	return m.sum(func(worker *fuzzerWorkerMetrics) *big.Int { return &worker.failedSequences })
}

// SequencesTested returns the amount of sequences of transactions the fuzzer executed and ran tests against.
func (m *FuzzerMetrics) SequencesTested() *big.Int {
	return m.sum(func(worker *fuzzerWorkerMetrics) *big.Int { return &worker.sequencesTested })
}

// CallsTested returns the amount of transactions/calls the fuzzer executed and ran tests against.
func (m *FuzzerMetrics) CallsTested() *big.Int {
	return m.sum(func(worker *fuzzerWorkerMetrics) *big.Int { return &worker.callsTested })
}

// GasUsed returns the gas used by tested calls across all workers.
func (m *FuzzerMetrics) GasUsed() *big.Int {
	return m.sum(func(worker *fuzzerWorkerMetrics) *big.Int { return &worker.gasUsed })
}

// WorkerStartupCount returns the number of successful worker setups across all slots, including after resets.
func (m *FuzzerMetrics) WorkerStartupCount() *big.Int {
	return m.sum(func(worker *fuzzerWorkerMetrics) *big.Int { return &worker.workerStartupCount })
}

// WorkersShrinkingCount returns the amount of workers currently performing shrinking operations.
func (m *FuzzerMetrics) WorkersShrinkingCount() uint64 {
	shrinkingCount := uint64(0)
	for i := range m.workerMetrics {
		worker := &m.workerMetrics[i]
		worker.mu.Lock()
		if worker.shrinking {
			shrinkingCount++
		}
		worker.mu.Unlock()
	}
	return shrinkingCount
}

// recordCall updates the call count and its gas together for metrics readers.
func (m *fuzzerWorkerMetrics) recordCall(gasUsed uint64) {
	m.mu.Lock()
	m.callsTested.Add(&m.callsTested, big.NewInt(1))
	m.gasUsed.Add(&m.gasUsed, new(big.Int).SetUint64(gasUsed))
	m.mu.Unlock()
}

// recordSequence counts a completed round of sequence testing.
func (m *fuzzerWorkerMetrics) recordSequence() {
	m.mu.Lock()
	m.sequencesTested.Add(&m.sequencesTested, big.NewInt(1))
	m.mu.Unlock()
}

// recordFailure counts a failure identified by a test case provider.
func (m *fuzzerWorkerMetrics) recordFailure() {
	m.mu.Lock()
	m.failedSequences.Add(&m.failedSequences, big.NewInt(1))
	m.mu.Unlock()
}

// recordStartup counts a successful worker setup in this slot.
func (m *fuzzerWorkerMetrics) recordStartup() {
	m.mu.Lock()
	m.workerStartupCount.Add(&m.workerStartupCount, big.NewInt(1))
	m.mu.Unlock()
}

// setShrinking publishes whether this worker slot is shrinking a sequence.
func (m *fuzzerWorkerMetrics) setShrinking(shrinking bool) {
	m.mu.Lock()
	m.shrinking = shrinking
	m.mu.Unlock()
}

// sequenceWeight returns one plus the number of tested sequences for corpus insertion.
func (m *fuzzerWorkerMetrics) sequenceWeight() *big.Int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return new(big.Int).Add(&m.sequencesTested, big.NewInt(1))
}

// updateRevertMetrics updates the revert metrics for the fuzzer worker based on the call sequence element.
func (m *fuzzerWorkerMetrics) updateRevertMetrics(callSequenceElement *calls.CallSequenceElement) {
	// The channel will be nil if revert metrics are not enabled
	if callSequenceElement == nil || m.revertMetricsChan == nil {
		return
	}

	// Send the revert metrics update to the revert reporter
	m.revertMetricsChan <- reverts.RevertMetricsUpdate{
		ContractName:    callSequenceElement.Contract.Name(),
		FunctionName:    callSequenceElement.Call.DataAbiValues.Method.Name,
		ExecutionResult: callSequenceElement.ChainReference.MessageResults().ExecutionResult,
	}
}
