package fuzzing

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/crytic/medusa/chain"
	"github.com/crytic/medusa/compilation/types"
	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/fuzzing/config"
	"github.com/crytic/medusa/fuzzing/corpus"
	"github.com/crytic/medusa/fuzzing/executiontracer"
	"github.com/crytic/medusa/fuzzing/report"
	"github.com/crytic/medusa/logging"
	"github.com/stretchr/testify/require"
)

func TestCampaignReport(t *testing.T) {
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/assertions/assert_and_property_test.sol",
		configUpdates: func(cfg *config.ProjectConfig) {
			cfg.Fuzzing.TargetContracts = []string{"TestContract"}
			cfg.Fuzzing.Testing.StopOnFailedTest = false
			cfg.Fuzzing.TestLimit = 2000
			cfg.Fuzzing.Testing.OptimizationTesting.Enabled = false
			cfg.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			runner := f.fuzzer
			initial, err := runner.Report()
			require.NoError(t, err)
			require.Equal(t, report.OutcomeNotStarted, initial.Outcome)
			require.Nil(t, initial.Coverage)

			// Check that reporting from an event cannot overlap another campaign.
			runner.Events.FuzzerStarting.Subscribe(func(FuzzerStartingEvent) error {
				live, err := runner.Report()
				if err != nil {
					return err
				}
				if live.Outcome != report.OutcomeRunning || live.EndedAt != nil || runner.Start() == nil {
					return errors.New("unexpected campaign state")
				}
				return nil
			})
			finished := make(chan error, 1)
			go func() { finished <- runner.StartWithContext(t.Context()) }()
			ticker := time.NewTicker(time.Millisecond)
			defer ticker.Stop()
		running:
			for {
				select {
				case err := <-finished:
					require.NoError(t, err)
					break running
				case <-ticker.C:
					snapshot, err := runner.Report()
					require.NoError(t, err)
					_, err = json.Marshal(snapshot)
					require.NoError(t, err)
				}
			}
			result, err := runner.Report()
			require.NoError(t, err)
			require.Equal(t, report.OutcomeFailed, result.Outcome)
			require.Equal(t, report.SchemaVersion, result.SchemaVersion)
			require.NotNil(t, result.EndedAt)
			require.Positive(t, result.DurationSeconds)
			require.Positive(t, result.Metrics.CallsTested)
			require.NotNil(t, result.Coverage)
			require.Positive(t, result.Coverage.LinesCovered)
			failures := map[report.TestType]bool{}
			for _, test := range result.Tests {
				if test.Status != report.TestStatusFailed {
					continue
				}
				failures[test.Type] = true
				require.NotEmpty(t, test.CallSequence)
				require.NotEmpty(t, test.Message)
				data, err := json.Marshal(test.CallSequence)
				require.NoError(t, err)
				var replay calls.CallSequence
				require.NoError(t, json.Unmarshal(data, &replay))
				require.Len(t, replay, len(test.CallSequence))
				last := test.CallSequence[len(test.CallSequence)-1]
				require.NotNil(t, last.Trace)
				last.Trace.Method = "modified"
				last.Call[0] = '!'
			}
			require.True(t, failures[report.TestTypeAssertion])
			require.True(t, failures[report.TestTypeProperty])
			*result.EndedAt = time.Time{}
			fresh, err := runner.Report()
			require.NoError(t, err)
			require.False(t, fresh.EndedAt.IsZero())
			data, err := json.Marshal(fresh)
			require.NoError(t, err)
			require.NotContains(t, string(data), `"method":"modified"`)
		},
	})
}

func TestCampaignReportRestart(t *testing.T) {
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/assertions/assert_not_require.sol",
		configUpdates: func(cfg *config.ProjectConfig) {
			cfg.Fuzzing.TargetContracts = []string{"TestContract"}
			cfg.Fuzzing.TestLimit = 100
			cfg.Fuzzing.CoverageEnabled = false
			cfg.Fuzzing.CoverageFormats = nil
			cfg.Fuzzing.Testing.OptimizationTesting.Enabled = false
			cfg.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			runner := f.fuzzer
			require.NoError(t, runner.Start())
			passed, err := runner.Report()
			require.NoError(t, err)
			require.Equal(t, report.OutcomePassed, passed.Outcome)
			require.NotEmpty(t, passed.Tests)
			require.Nil(t, passed.Coverage)
			runner.config.Fuzzing.TargetContracts = []string{"Missing"}
			require.Error(t, runner.Start())
			failed, err := runner.Report()
			require.NoError(t, err)
			require.Equal(t, report.OutcomeError, failed.Outcome)
			require.Contains(t, failed.Error, "Missing")
			require.Empty(t, failed.Tests)
			require.Zero(t, failed.Metrics.CallsTested)
			require.Nil(t, failed.Coverage)
		},
	})
}

type countingTest struct{ f *Fuzzer }

func (c countingTest) ID() string                        { return "count" }
func (c countingTest) Name() string                      { return "registered tests" }
func (c countingTest) Status() TestCaseStatus            { return TestCaseStatusRunning }
func (c countingTest) CallSequence() *calls.CallSequence { return nil }
func (c countingTest) Message() string                   { return c.LogMessage().String() }
func (c countingTest) LogMessage() *logging.LogBuffer {
	b := logging.NewLogBuffer()
	b.Append(len(c.f.TestCases()))
	return b
}

func TestCampaignReportCustomTest(t *testing.T) {
	cfg, err := config.GetDefaultProjectConfig("")
	require.NoError(t, err)
	cfg.Fuzzing.Testing.StopOnFailedTest = false
	f, err := NewFuzzer(*cfg)
	require.NoError(t, err)
	f.beginCampaign()
	test := countingTest{f}
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.RegisterTestCase(test)
		f.ReportTestCaseFinished(test)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a test inspecting the registry must not block registration")
	}
	r, err := f.Report()
	require.NoError(t, err)
	require.Len(t, r.Tests, 1)
	require.Equal(t, report.TestTypeCustom, r.Tests[0].Type)
	require.Equal(t, "1", r.Tests[0].Message)
}

func TestCampaignReportWithoutAST(t *testing.T) {
	cfg, err := config.GetDefaultProjectConfig("")
	require.NoError(t, err)
	f, err := NewFuzzer(*cfg)
	require.NoError(t, err)
	f.beginCampaign()
	f.corpus, err = corpus.NewCorpus("")
	require.NoError(t, err)
	target := types.NewCompilation()
	target.SourcePathToArtifact["example.sol"] = types.SourceArtifact{}
	target.SourceCode["example.sol"] = []byte("contract Example {}")
	f.compilations = []types.Compilation{*target}
	r, err := f.Report()
	require.NoError(t, err)
	require.NotNil(t, r.Coverage)
	require.Len(t, r.Coverage.Files, 1)
	require.Equal(t, "example.sol", r.Coverage.Files[0].Path)
	require.Empty(t, r.Coverage.Files[0].Functions)
}

func TestCampaignReportPanickingHook(t *testing.T) {
	cfg, err := config.GetDefaultProjectConfig("")
	require.NoError(t, err)
	f, err := NewFuzzer(*cfg)
	require.NoError(t, err)
	f.Hooks.ChainSetupFunc = func(_ *Fuzzer, c *chain.TestChain) (*executiontracer.ExecutionTrace, error) {
		defer c.Close()
		panic("setup interrupted")
	}
	require.PanicsWithValue(t, "setup interrupted", func() { _ = f.Start() })
	r, err := f.Report()
	require.NoError(t, err)
	require.Equal(t, report.OutcomeError, r.Outcome)
	require.Contains(t, r.Error, "panicked")
}
