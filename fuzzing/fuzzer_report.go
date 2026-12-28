package fuzzing

import (
	"fmt"
	"time"

	"github.com/crytic/medusa/fuzzing/corpus"
	"github.com/crytic/medusa/fuzzing/coverage"
	"github.com/crytic/medusa/fuzzing/report"
)

// campaignState tracks when the current fuzzing campaign started and how it ended, for reporting.
type campaignState struct {
	// startedAt is the time the campaign started.
	startedAt time.Time
	// endedAt is the time the campaign ended. It is nil while the campaign is running.
	endedAt *time.Time
	// err is the error the campaign ended with, if any.
	err error
}

// beginCampaign records the start of a new fuzzing campaign.
func (f *Fuzzer) beginCampaign() {
	f.campaignLock.Lock()
	defer f.campaignLock.Unlock()
	f.campaign = campaignState{startedAt: time.Now()}
	f.metrics, f.corpus = nil, nil
	f.testCasesLock.Lock()
	f.testCases = nil
	f.testCasesFinished = make(map[string]TestCase)
	f.testCasesLock.Unlock()
}

// endCampaign records the end of the current fuzzing campaign and the error it ended with, if any.
func (f *Fuzzer) endCampaign(err error) {
	f.campaignLock.Lock()
	defer f.campaignLock.Unlock()
	endedAt := time.Now()
	f.campaign.endedAt = &endedAt
	f.campaign.err = err
}

// Report returns a machine-readable report of the current fuzzing campaign: its outcome, metrics, test results and
// coverage. It can be called while the campaign is running, from any goroutine, to obtain a snapshot.
// Custom test implementations must support concurrent reads. Returns an error if a sequence or coverage cannot be represented.
func (f *Fuzzer) Report() (*report.Campaign, error) {
	return f.buildReport(true)
}

// analyzeSourceCoverage analyzes which source lines the campaign has covered so far.
// Returns nil if coverage is disabled or the campaign has no corpus yet, or an error if the analysis fails.
func (f *Fuzzer) analyzeSourceCoverage() (*coverage.SourceAnalysis, error) {
	campaignCorpus := f.corpus
	if !f.config.Fuzzing.CoverageEnabled || campaignCorpus == nil {
		return nil, nil
	}
	return coverage.AnalyzeSourceCoverage(f.compilations, campaignCorpus.CoverageMaps(), f.config.Fuzzing.CoverageExclusions, f.logger)
}

// buildReport captures the campaign and its tests before calling any user-supplied test methods.
// Keep compilations stable during source analysis if a new run starts on the same fuzzer.
func (f *Fuzzer) buildReport(includeCoverage bool) (*report.Campaign, error) {
	var (
		campaign       campaignState
		metrics        *FuzzerMetrics
		campaignCorpus *corpus.Corpus
		tests          []TestCase
		analysis       *coverage.SourceAnalysis
		err            error
	)
	func() {
		f.campaignLock.RLock()
		defer f.campaignLock.RUnlock()
		campaign, metrics, campaignCorpus = f.campaign, f.metrics, f.corpus
		tests = f.TestCases()
		if includeCoverage {
			analysis, err = f.analyzeSourceCoverage()
		}
	}()
	if err != nil {
		return nil, err
	}

	campaignReport := &report.Campaign{
		SchemaVersion: report.SchemaVersion,
		Outcome:       report.OutcomeRunning,
		StartedAt:     campaign.startedAt,
		Tests:         make([]report.Test, 0, len(tests)),
	}
	if analysis != nil {
		campaignReport.Coverage = analysis.Summary()
	}

	anyTestFailed := false
	for _, testCase := range tests {
		test, err := describeTestCase(testCase)
		if err != nil {
			return nil, fmt.Errorf("describe test %s: %w", testCase.ID(), err)
		}
		anyTestFailed = anyTestFailed || test.Status == report.TestStatusFailed
		campaignReport.Tests = append(campaignReport.Tests, test)
	}

	// Describe how the campaign is going, or how it ended.
	if campaign.startedAt.IsZero() {
		campaignReport.Outcome = report.OutcomeNotStarted
	} else if campaign.endedAt == nil {
		campaignReport.DurationSeconds = time.Since(campaign.startedAt).Seconds()
	} else {
		endedAt := *campaign.endedAt
		campaignReport.EndedAt = &endedAt
		campaignReport.DurationSeconds = campaign.endedAt.Sub(campaign.startedAt).Seconds()
		switch {
		case campaign.err != nil:
			campaignReport.Outcome = report.OutcomeError
			campaignReport.Error = campaign.err.Error()
		case anyTestFailed:
			campaignReport.Outcome = report.OutcomeFailed
		default:
			campaignReport.Outcome = report.OutcomePassed
		}
	}

	// Describe the work done so far. The metrics and corpus do not exist if the campaign ended during setup.
	if metrics != nil {
		campaignReport.Metrics.CallsTested = metrics.CallsTested().Uint64()
		campaignReport.Metrics.SequencesTested = metrics.SequencesTested().Uint64()
		campaignReport.Metrics.FailedTests = metrics.FailedTests().Uint64()
		campaignReport.Metrics.AssumeRejects = metrics.AssumeRejects().Uint64()
		campaignReport.Metrics.GasUsed = metrics.GasUsed().Uint64()
	}
	if campaignCorpus != nil {
		campaignReport.Metrics.CorpusSequences, _ = campaignCorpus.CallSequenceEntryCount()
		campaignReport.Metrics.BranchesHit = campaignCorpus.CoverageMaps().BranchesHit()
	}
	return campaignReport, nil
}

// describeTestCase freezes each built-in result before formatting its message. In particular the best
// optimization value, sequence and trace must come from the same worker update.
func describeTestCase(tc TestCase) (report.Test, error) {
	test := report.Test{ID: tc.ID(), Type: report.TestTypeCustom, Name: tc.Name()}
	switch t := tc.(type) {
	case *AssertionTestCase:
		test.Type = report.TestTypeAssertion
		test.Contract, test.Method = t.targetContract.Name(), t.targetMethod.Sig
		status, sequence, trace := t.snapshot()
		tc = &AssertionTestCase{
			testCaseState:  testCaseState{status: status, callSequence: sequence, trace: trace},
			targetContract: t.targetContract, targetMethod: t.targetMethod,
		}
	case *PropertyTestCase:
		test.Type = report.TestTypeProperty
		test.Contract, test.Method = t.targetContract.Name(), t.targetMethod.Sig
		status, sequence, trace := t.snapshot()
		tc = &PropertyTestCase{
			testCaseState:  testCaseState{status: status, callSequence: sequence, trace: trace},
			targetContract: t.targetContract, targetMethod: t.targetMethod,
		}
		test.Trace = trace.Call()
	case *OptimizationTestCase:
		test.Type = report.TestTypeOptimization
		test.Contract, test.Method = t.targetContract.Name(), t.targetMethod.Sig
		t.lock.Lock()
		frozen := &OptimizationTestCase{
			testCaseState:  testCaseState{status: t.status, callSequence: t.callSequence, trace: t.trace},
			targetContract: t.targetContract, targetMethod: t.targetMethod, value: t.value,
		}
		t.lock.Unlock()
		if frozen.callSequence != nil && frozen.value != nil {
			value := frozen.value.String()
			test.Value = &value
		}
		test.Trace = frozen.trace.Call()
		tc = frozen
	}

	test.Status = reportTestStatus(tc.Status())
	if sequence := tc.CallSequence(); sequence != nil {
		var err error
		test.CallSequence, err = report.NewCalls(*sequence)
		if err != nil {
			return report.Test{}, err
		}
	} else if test.Status == report.TestStatusFailed && (test.Type == report.TestTypeAssertion || test.Type == report.TestTypeProperty) {
		return report.Test{}, fmt.Errorf("missing failing call sequence")
	}
	test.Message = tc.Message()
	return test, nil
}

// reportTestStatus converts a TestCaseStatus into the status used in reports.
func reportTestStatus(status TestCaseStatus) report.TestStatus {
	switch status {
	case TestCaseStatusRunning:
		return report.TestStatusRunning
	case TestCaseStatusPassed:
		return report.TestStatusPassed
	case TestCaseStatusFailed:
		return report.TestStatusFailed
	default:
		return report.TestStatusNotStarted
	}
}

// writeResultsFile writes the report of the campaign to the configured results file, if one is configured. The
// provided source analysis is used for the coverage section if it is not nil; otherwise coverage is analyzed here.
// Failures are logged rather than returned, as they should not change the outcome of the campaign.
func (f *Fuzzer) writeResultsFile(sourceAnalysis *coverage.SourceAnalysis) {
	path := f.config.Fuzzing.ResultsFile
	if path == "" {
		return
	}

	campaignReport, err := f.buildReport(false)
	if err != nil {
		f.logger.Error("Failed to prepare the results file", err)
		return
	}
	if sourceAnalysis == nil && f.config.Fuzzing.CoverageEnabled {
		sourceAnalysis, err = f.analyzeSourceCoverage()
		if err != nil {
			f.logger.Error("Failed to analyze source coverage for the results file", err)
		}
	}
	if f.config.Fuzzing.CoverageEnabled && sourceAnalysis != nil {
		campaignReport.Coverage = sourceAnalysis.Summary()
	}

	if err := campaignReport.WriteFile(path); err != nil {
		f.logger.Error("Failed to write the results file", err)
		return
	}
	f.logger.Info("Results saved to: ", path)
}
