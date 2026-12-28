package mcpserver

import (
	"encoding/json"
	"sync"
	"testing"

	"github.com/crytic/medusa-geth/accounts/abi"
	"github.com/crytic/medusa/compilation/types"
	"github.com/crytic/medusa/fuzzing"
	"github.com/crytic/medusa/fuzzing/config"
	"github.com/crytic/medusa/fuzzing/contracts"
	"github.com/crytic/medusa/logging"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func progressClient(t *testing.T, f *fuzzing.Fuzzer) *mcp.ClientSession {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "medusa", Version: "test"}, nil)
	registerProgress(server, f)
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "test"}, nil)
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(t.Context(), st, nil)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, ss.Close()) })
	cs, err := client.Connect(t.Context(), ct, nil)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, cs.Close()) })
	return cs
}

func callProgress[T any](t *testing.T, client *mcp.ClientSession, name string) T {
	t.Helper()
	result, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: name})
	require.NoError(t, err)
	require.False(t, result.IsError, "%v", result.Content)
	data, err := json.Marshal(result.StructuredContent)
	require.NoError(t, err)
	require.Len(t, result.Content, 1)
	require.JSONEq(t, string(data), result.Content[0].(*mcp.TextContent).Text)
	var out T
	require.NoError(t, json.Unmarshal(data, &out))
	return out
}

func TestProgressEmpty(t *testing.T) {
	t.Parallel()
	client := progressClient(t, &fuzzing.Fuzzer{})
	require.Equal(t, testsResult{Tests: []testSummary{}}, callProgress[testsResult](t, client, "tests"))
	require.Equal(t, targetResult{Targets: []targetSummary{}}, callProgress[targetResult](t, client, "target"))
	for _, name := range []string{"status", "tests", "target"} {
		result, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: map[string]any{"unexpected": true}})
		require.NoError(t, err)
		require.True(t, result.IsError, name)
	}
}

// A provider can see a failure before it reports the final result after shrinking.
type progressTestCase struct {
	fuzzing.TestCase
	id   string
	name string
}

func (tc *progressTestCase) ID() string                     { return tc.id }
func (tc *progressTestCase) Name() string                   { return tc.name }
func (tc *progressTestCase) LogMessage() *logging.LogBuffer { return logging.NewLogBuffer() }
func (tc *progressTestCase) Status() fuzzing.TestCaseStatus { return fuzzing.TestCaseStatusFailed }

func progressFuzzer(t *testing.T) *fuzzing.Fuzzer {
	t.Helper()
	prev := logging.GlobalLogger
	t.Cleanup(func() { logging.GlobalLogger = prev })
	cfg, err := config.GetDefaultProjectConfig("")
	require.NoError(t, err)
	cfg.Fuzzing.CoverageEnabled = false
	cfg.Fuzzing.Workers = 2
	cfg.Fuzzing.TestLimit = 1000
	cfg.Fuzzing.Testing = config.TestingConfig{StopOnFailedTest: true}
	f, err := fuzzing.NewFuzzer(*cfg)
	require.NoError(t, err)
	return f
}

func TestProgressCollidingIDs(t *testing.T) {
	f := progressFuzzer(t)
	const id = "ASSERTION-A-B-C()"
	failed := &progressTestCase{id: id, name: "Assertion Test: A_B.C()"}
	other := &progressTestCase{id: id, name: "Assertion Test: A.B_C()"}
	f.RegisterTestCase(failed)
	f.RegisterTestCase(other)
	client := progressClient(t, f)
	f.ReportTestCaseFinished(failed)

	require.Equal(t, []testSummary{
		{ID: id, Name: other.name},
		{ID: id, Name: failed.name, Failed: true},
	}, callProgress[testsResult](t, client, "tests").Tests)
	require.Equal(t, 1, callProgress[statusResult](t, client, "status").FailedTests)
}

func TestProgressDuringCampaign(t *testing.T) {
	f := progressFuzzer(t)
	tc := &progressTestCase{id: "property-A", name: "Property A"}
	f.RegisterTestCase(tc)
	client := progressClient(t, f)
	tc.name = "changed after startup"

	before := callProgress[statusResult](t, client, "status")
	require.Equal(t, statusResult{ElapsedSeconds: before.ElapsedSeconds, Workers: 2, TestLimit: 1000, RegisteredTests: 1}, before)
	pending := callProgress[testsResult](t, client, "tests")
	require.Equal(t, []testSummary{{ID: "property-A", Name: "Property A"}}, pending.Tests)

	// Recreate each worker to exercise subscription after a worker reset.
	var wg sync.WaitGroup
	for range f.Config().Fuzzing.Workers {
		wg.Go(func() {
			for range 2 {
				worker := &fuzzing.FuzzerWorker{}
				assert.NoError(t, f.Events.WorkerCreated.Publish(fuzzing.FuzzerWorkerCreatedEvent{Worker: worker}))
				for range 50 {
					requests, err := f.Hooks.CallSequenceTestFuncs[0](worker, nil)
					assert.NoError(t, err)
					assert.Empty(t, requests)
				}
				assert.NoError(t, worker.Events.CallSequenceTested.Publish(fuzzing.FuzzerWorkerCallSequenceTestedEvent{Worker: worker}))
			}
			f.ReportTestCaseFinished(tc)
		})
	}
	callProgress[statusResult](t, client, "status")
	callProgress[testsResult](t, client, "tests")
	wg.Wait()

	after := callProgress[statusResult](t, client, "status")
	require.Greater(t, after.ElapsedSeconds, before.ElapsedSeconds)
	require.Equal(t, uint64(200), after.Calls)
	require.Equal(t, uint64(4), after.Sequences)
	require.Equal(t, 1, after.FailedTests)
	require.Equal(t, []testSummary{{ID: "property-A", Name: "Property A", Failed: true}}, callProgress[testsResult](t, client, "tests").Tests)
}

func TestProgressTargets(t *testing.T) {
	t.Parallel()
	compiled := &types.CompiledContract{Abi: abi.ABI{Methods: map[string]abi.Method{
		"set":  {Sig: "set(uint256)"},
		"set0": {Sig: "set(address)"},
	}}}
	definitions := contracts.Contracts{
		contracts.NewContract("Empty", "", &types.CompiledContract{}, nil),
		contracts.NewContract("Ignored", "", compiled, nil),
		contracts.NewContract("Example", "", compiled, nil),
	}
	got := snapshotTargets([]string{"Example", "Empty"}, definitions)
	clear(compiled.Abi.Methods)
	require.Equal(t, []targetSummary{
		{Name: "Example", Signatures: []string{"set(address)", "set(uint256)"}},
		{Name: "Empty", Signatures: []string{}},
	}, got)
}
