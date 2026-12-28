package fuzzing

import (
	"errors"
	"fmt"
	"maps"
	"math"

	"github.com/crytic/medusa/chain"
	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/fuzzing/config"
	"github.com/crytic/medusa/fuzzing/contracts"
	"github.com/crytic/medusa/fuzzing/coverage"
	"github.com/crytic/medusa/fuzzing/executiontracer"
	"github.com/crytic/medusa/fuzzing/report"
)

// SequenceResult describes what happened when a call sequence supplied from outside the fuzzer was executed.
type SequenceResult struct {
	// Calls describes each call which was executed, with its execution trace. Each call has the fields of a corpus
	// call sequence element.
	Calls []report.Call `json:"calls"`

	// NewCoverage compares each call with the live corpus at that point. Previous calls in
	// the preview do not update the corpus. All entries are false if coverage is disabled.
	NewCoverage []bool `json:"newCoverage"`

	// FailedTests lists each registered assertion or property test at the first call which fails it.
	// A property is checked on every live deployment of the target. When multiple instances fail,
	// the trace is from the first failure in ascending address order.
	FailedTests []SequenceTestFailure `json:"failedTests"`

	// AddedToCorpus reports whether AddSequence submitted a new entry. Previews and duplicates return false.
	AddedToCorpus bool `json:"addedToCorpus"`
}

// SequenceTestFailure identifies a test from the campaign report. AfterCall is
// one-based. Assertion failures appear in the original call trace.
type SequenceTestFailure struct {
	ID        string          `json:"id"`
	Type      report.TestType `json:"type"`
	Name      string          `json:"name"`
	AfterCall int             `json:"afterCall"`

	// Trace records the separate property check which failed.
	Trace *executiontracer.TraceCall `json:"trace,omitempty"`
}

// ExecuteSequence runs calls on a private clone of the current starting state. It leaves
// worker state, corpus coverage and test results unchanged. Setup transactions are replayed
// on each clone. External effects of enabled cheatcodes are outside the chain snapshot.
// Returns ErrNoCampaignRunning until the built-in tests are registered and after cancellation.
func (f *Fuzzer) ExecuteSequence(inputs []CallInput) (*SequenceResult, error) {
	session, err := f.acquireSession()
	if err != nil {
		return nil, err
	}
	defer session.active.Done()
	result, _, err := session.execute(f, inputs)
	return result, err
}

// AddSequence previews the calls and queues them for worker replay in the same campaign.
// Duplicates return their preview with AddedToCorpus false. If persistence fails after insertion,
// AddedToCorpus is true and the error describes the write failure. Resubmitting an
// identical sequence retries pending writes without queueing it twice. Replay can be interrupted by
// campaign shutdown. Returns ErrNoCampaignRunning if the campaign is unavailable.
func (f *Fuzzer) AddSequence(inputs []CallInput) (*SequenceResult, error) {
	session, err := f.acquireSession()
	if err != nil {
		return nil, err
	}
	defer session.active.Done()
	result, sequence, err := session.execute(f, inputs)
	if err != nil {
		return nil, err
	}
	if f.ctx.Err() != nil {
		return nil, ErrNoCampaignRunning
	}
	result.AddedToCorpus, err = f.corpus.AddExternalCallSequence(sequence)
	if err == nil && !result.AddedToCorpus {
		// A previous insertion may have succeeded in memory but failed to persist.
		err = f.corpus.Flush()
	}
	return result, err
}

// execute builds the entire sequence before running its first call.
func (s *sequenceSession) execute(f *Fuzzer, inputs []CallInput) (*SequenceResult, calls.CallSequence, error) {
	if len(inputs) == 0 {
		return nil, nil, errors.New("a call sequence needs at least one call")
	}
	sequence := make(calls.CallSequence, len(inputs))
	for i, input := range inputs {
		element, err := s.buildElement(f, input)
		if err != nil {
			return nil, nil, fmt.Errorf("call %d: %w", i+1, err)
		}
		sequence[i] = element
	}

	// Use a fresh chain even if a previous preview exited mid-block or called a cheatcode.
	clone, err := s.base.Clone(func(initial *chain.TestChain) error {
		initial.Labels = maps.Clone(s.base.Labels)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	defer clone.Close()
	if f.config.Fuzzing.CoverageEnabled {
		tracer := coverage.NewCoverageTracerWithRuntimeBytecodeResolver(f.coverageRuntimeBytecodeResolver)
		tracer.SetInitialContractsSet(&s.initialContracts)
		clone.AddTracer(tracer.NativeTracer(), true, false)
	}
	tracer := executiontracer.NewExecutionTracer(f.contractDefinitions, clone, config.VeryVeryVerbose)
	defer tracer.Close()
	result := &SequenceResult{NewCoverage: make([]bool, len(inputs)), FailedTests: []SequenceTestFailure{}}
	assertions := make(map[contracts.ContractMethodID]*AssertionTestCase)
	tests := f.TestCases()
	properties := s.previewProperties(tests)
	for _, test := range tests {
		if assertion, ok := test.(*AssertionTestCase); ok {
			id := contracts.GetContractMethodID(assertion.targetContract, &assertion.targetMethod)
			assertions[id] = assertion
		}
	}
	fetch := func(i int) (*calls.CallSequenceElement, error) {
		if f.ctx.Err() != nil {
			return nil, ErrNoCampaignRunning
		}
		if i == len(sequence) {
			return nil, nil
		}
		if err := validateSequenceDelay(clone, sequence[i]); err != nil {
			return nil, fmt.Errorf("call %d: %w", i+1, err)
		}
		sequence[i].Call.FillFromTestChainProperties(clone)
		return sequence[i], nil
	}
	after := func(executed calls.CallSequence) (bool, error) {
		i := len(executed) - 1
		last := executed[i]
		message := last.ChainReference.MessageResults()
		if chain.IsAssumeResult(message.ExecutionResult) {
			return false, fmt.Errorf("call %d was rejected by vm.assume", i+1)
		}
		last.ExecutionTrace = tracer.GetTrace(message.Receipt.TxHash)
		result.NewCoverage[i] = f.corpus.CoverageMaps().HasNewCoverage(coverage.GetCoverageTracerResults(message))

		id := contracts.GetContractMethodID(last.Contract, last.Call.DataAbiValues.Method)
		if test := assertions[id]; test != nil && callFailedAssertion(last, f.config.Fuzzing.Testing.AssertionTesting.PanicCodeConfig) {
			result.FailedTests = append(result.FailedTests, SequenceTestFailure{
				ID: test.ID(), Type: report.TestTypeAssertion, Name: test.Name(), AfterCall: i + 1,
			})
			delete(assertions, id)
		}
		return false, properties.check(f, clone, message, i+1, result)
	}
	executed, err := calls.ExecuteCallSequenceIteratively(clone, fetch, after, tracer.NativeTracer())
	if err != nil {
		return nil, nil, err
	}
	result.Calls, err = report.NewCalls(executed)
	if err != nil {
		return nil, nil, err
	}
	return result, executed, nil
}

// validateSequenceDelay mirrors the replay rules, including the minimum step for
// a new block and the timestamp cap on block number advances.
func validateSequenceDelay(c *chain.TestChain, call *calls.CallSequenceElement) error {
	number, timestamp := c.HeadBlockNumber(), c.Head().Header.Time
	if pending := c.PendingBlock(); pending != nil {
		if call.BlockNumberDelay == 0 && call.BlockTimestampDelay == 0 {
			return nil
		}
		number, timestamp = pending.Header.Number.Uint64(), pending.Header.Time
	}
	seconds := max(call.BlockTimestampDelay, 1)
	blocks := min(max(call.BlockNumberDelay, 1), seconds)
	if blocks > math.MaxInt64 || blocks > math.MaxUint64-number || seconds > math.MaxUint64-timestamp {
		return errors.New("block number or timestamp would overflow")
	}
	return nil
}
