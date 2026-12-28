package fuzzing

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/fuzzing/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// readResultsFile reads the results file at the provided path into a generic JSON object, the way a tool that does
// not use this module's types would.
func readResultsFile(t *testing.T, path string) map[string]any {
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var results map[string]any
	require.NoError(t, json.Unmarshal(data, &results))
	return results
}

// TestResultsFileForFailedTests verifies the results file of a campaign with failing tests: the outcome, the failed
// tests with a replayable call sequence and a structured execution trace, the metrics, and the coverage.
func TestResultsFileForFailedTests(t *testing.T) {
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/assertions/assert_and_property_test.sol",
		configUpdates: func(config *config.ProjectConfig) {
			config.Fuzzing.TargetContracts = []string{"TestContract"}
			config.Fuzzing.ResultsFile = filepath.Join("results", "medusa.json")
			config.Fuzzing.Testing.StopOnFailedTest = false
			config.Fuzzing.TestLimit = 2_000
			config.Fuzzing.Testing.OptimizationTesting.Enabled = false
			config.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			require.NoError(t, f.fuzzer.Start())
			results := readResultsFile(t, f.fuzzer.config.Fuzzing.ResultsFile)

			// The campaign ended with failed tests.
			assert.EqualValues(t, 1, results["schemaVersion"])
			assert.Equal(t, "failed", results["outcome"])
			assert.NotContains(t, results, "error")
			assert.Contains(t, results, "endedAt")
			metrics := results["metrics"].(map[string]any)
			assert.Positive(t, metrics["callsTested"])
			assert.Positive(t, metrics["branchesHit"])

			// Both the assertion and the property test failed, each with a call sequence and traces.
			failedTypes := make(map[string]bool)
			for _, test := range results["tests"].([]any) {
				test := test.(map[string]any)
				if test["status"] != "failed" {
					continue
				}
				failedTypes[test["type"].(string)] = true
				assert.Equal(t, "TestContract", test["contract"])
				assert.NotEmpty(t, test["method"])
				assert.NotEmpty(t, test["message"])

				// The call sequence can be loaded as a corpus call sequence, to replay it.
				callSequence := test["callSequence"].([]any)
				require.NotEmpty(t, callSequence)
				callSequenceData, err := json.Marshal(callSequence)
				require.NoError(t, err)
				var corpusCallSequence calls.CallSequence
				require.NoError(t, json.Unmarshal(callSequenceData, &corpusCallSequence))
				assert.Len(t, corpusCallSequence, len(callSequence))

				// The last call is traced. For an assertion test, that call is the one which panicked.
				lastCallTrace := callSequence[len(callSequence)-1].(map[string]any)["trace"].(map[string]any)
				assert.Equal(t, "TestContract", lastCallTrace["contract"])
				assert.NotEmpty(t, lastCallTrace["method"])
				if test["type"] == "assertion" {
					assert.Equal(t, "panic", lastCallTrace["status"])
					assert.NotEmpty(t, lastCallTrace["error"])
				}

				// A property test also has the trace of the property method itself.
				if test["type"] == "property" {
					propertyTrace := test["trace"].(map[string]any)
					assert.Equal(t, test["method"], propertyTrace["method"])
				}
			}
			assert.True(t, failedTypes["assertion"], "the assertion test should have failed")
			assert.True(t, failedTypes["property"], "the property test should have failed")

			// Coverage lists the source file and its functions.
			coverage := results["coverage"].(map[string]any)
			assert.Positive(t, coverage["linesCovered"])
			files := coverage["files"].([]any)
			require.Len(t, files, 1)
			functions := files[0].(map[string]any)["functions"].([]any)
			assert.NotEmpty(t, functions)
			for _, function := range functions {
				function := function.(map[string]any)
				assert.NotEmpty(t, function["name"])
				assert.Positive(t, function["lines"].(map[string]any)["start"])
			}

			// The report is also available through the API, and agrees with the file.
			campaignReport, err := f.fuzzer.Report()
			require.NoError(t, err)
			assert.EqualValues(t, results["outcome"], campaignReport.Outcome)
			assert.Len(t, campaignReport.Tests, len(results["tests"].([]any)))
		},
	})
}

// TestResultsFileForCampaignError verifies the results file is still written when the campaign ends with an error
// before any fuzzing happens, and reports that error.
func TestResultsFileForCampaignError(t *testing.T) {
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/assertions/assert_immediate.sol",
		configUpdates: func(config *config.ProjectConfig) {
			config.Fuzzing.TargetContracts = []string{"MisspelledContract"}
			config.Fuzzing.ResultsFile = "medusa.json"
			config.Fuzzing.TestLimit = 1
			config.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			require.Error(t, f.fuzzer.Start())
			results := readResultsFile(t, f.fuzzer.config.Fuzzing.ResultsFile)

			assert.Equal(t, "error", results["outcome"])
			assert.Contains(t, results["error"], "MisspelledContract")
			assert.Empty(t, results["tests"])
			assert.NotContains(t, results, "coverage")
		},
	})
}

// TestResultsFileForPassedTests verifies the results file of a campaign in which no test fails.
func TestResultsFileForPassedTests(t *testing.T) {
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/assertions/assert_not_require.sol",
		configUpdates: func(config *config.ProjectConfig) {
			config.Fuzzing.TargetContracts = []string{"TestContract"}
			config.Fuzzing.ResultsFile = "medusa.json"
			config.Fuzzing.TestLimit = 500
			config.Fuzzing.Testing.OptimizationTesting.Enabled = false
			config.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			require.NoError(t, f.fuzzer.Start())
			results := readResultsFile(t, f.fuzzer.config.Fuzzing.ResultsFile)

			// Every test passed, so none has a call sequence.
			assert.Equal(t, "passed", results["outcome"])
			tests := results["tests"].([]any)
			require.NotEmpty(t, tests)
			for _, test := range tests {
				test := test.(map[string]any)
				assert.Equal(t, "passed", test["status"])
				assert.NotContains(t, test, "callSequence")
				assert.NotContains(t, test, "trace")
			}
		},
	})
}

// A coverage writer failure should be logged without changing the underlying campaign outcome.
func TestResultsFileCoverageWriterError(t *testing.T) {
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/assertions/assert_not_require.sol",
		configUpdates: func(cfg *config.ProjectConfig) {
			cfg.Fuzzing.TargetContracts = []string{"TestContract"}
			cfg.Fuzzing.CorpusDirectory = t.TempDir()
			cfg.Fuzzing.CoverageFormats = []string{"lcov"}
			cfg.Fuzzing.TestLimit = 50
			cfg.Fuzzing.Testing.OptimizationTesting.Enabled = false
			cfg.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			blocked := filepath.Join(f.fuzzer.config.Fuzzing.CorpusDirectory, "coverage")
			require.NoError(t, os.WriteFile(blocked, []byte("occupied"), 0600))
			require.NoError(t, f.fuzzer.Start())
			f.fuzzer.config.Fuzzing.ResultsFile = filepath.Join(t.TempDir(), "result.json")
			require.NoError(t, f.fuzzer.Start())
			results := readResultsFile(t, f.fuzzer.config.Fuzzing.ResultsFile)
			require.Equal(t, "passed", results["outcome"])
			require.Contains(t, results, "coverage")
		},
	})
}
