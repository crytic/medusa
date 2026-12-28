package mcpserver

import (
	"strings"
	"testing"
	"time"

	"github.com/crytic/medusa-geth/accounts/abi"
	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa/compilation/types"
	"github.com/crytic/medusa/fuzzing"
	"github.com/crytic/medusa/fuzzing/config"
	"github.com/crytic/medusa/fuzzing/contracts"
	"github.com/crytic/medusa/logging"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// NewFuzzer replaces the global logger, so tests using this helper run serially.
func testCampaign(t *testing.T, abiJSON string) *campaign {
	t.Helper()
	prev := logging.GlobalLogger
	t.Cleanup(func() { logging.GlobalLogger = prev })
	cfg, err := config.GetDefaultProjectConfig("")
	require.NoError(t, err)
	cfg.Fuzzing.CallSequenceLength = 4
	cfg.Fuzzing.Testing = config.TestingConfig{}
	cfg.Fuzzing.TargetContracts = []string{"Counter"}
	cfg.Fuzzing.TestChainConfig.GenesisContractMappings = map[string]string{"0x1234": "Counter"}
	f, err := fuzzing.NewFuzzer(*cfg)
	require.NoError(t, err)
	c := newCampaign(fuzzing.FuzzerStartingEvent{Fuzzer: f})
	parsed, err := abi.JSON(strings.NewReader(abiJSON))
	require.NoError(t, err)
	def := contracts.NewContract("Counter", "", &types.CompiledContract{Abi: parsed}, nil)
	for _, method := range parsed.Methods {
		if !method.IsConstant() {
			def.AssertionTestMethods = append(def.AssertionTestMethods, method)
		}
	}
	c.targets["Counter"] = def
	return c
}

func testCampaignClient(t *testing.T, server *mcp.Server) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(t.Context(), st, nil)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, ss.Close()) })
	cs, err := client.Connect(t.Context(), ct, nil)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, cs.Close()) })
	return cs
}

func TestCampaignResolve(t *testing.T) {
	c := testCampaign(t, `[
		{"type":"function","name":"set","inputs":[{"type":"uint8"}]},
		{"type":"function","name":"set","inputs":[{"type":"int8"}]},
		{"type":"function","name":"get","stateMutability":"view"}
	]`)
	def := c.targets["Counter"]
	def.WithExcludedAssertionMethods([]string{"Counter.set(int8)"})
	target, err := c.resolve("", "set(uint8)", true)
	require.NoError(t, err)
	require.Equal(t, common.HexToAddress("0x1234"), target.Address)
	_, err = c.resolve("", "get", false)
	require.NoError(t, err)
	for _, name := range []string{"set", "set0", "get", "set(int8)", "", "missing"} {
		_, err := c.resolve("Counter", name, true)
		require.Error(t, err, name)
	}
	c.targets["Second"] = contracts.NewContract("Second", "", def.CompiledContract(), nil)
	c.addresses["Second"] = common.HexToAddress("0x5678")
	_, err = c.resolve("", "get()", false)
	require.ErrorContains(t, err, "ambiguous")
	second, err := c.resolve("Second", "get", false)
	require.NoError(t, err)
	require.Equal(t, c.addresses["Second"], second.Address)
	_, err = c.resolve("Missing", "get", false)
	require.Error(t, err)
}

func TestCampaignAdmission(t *testing.T) {
	c := testCampaign(t, "[]")
	release, err := c.begin()
	require.NoError(t, err)
	defer func() {
		if release != nil {
			release()
		}
	}()
	done := make(chan error, 1)
	go func() {
		done <- c.f.Events.FuzzerStopping.Publish(fuzzing.FuzzerStoppingEvent{Fuzzer: c.f})
	}()
	require.Eventually(t, func() bool {
		end, err := c.begin()
		if err != nil {
			return true
		}
		end()
		return false
	}, time.Second, time.Millisecond)
	select {
	case <-done:
		t.Fatal("stop returned before in-flight operation drained")
	default:
	}
	release()
	release = nil
	require.NoError(t, <-done)
	_, err = c.begin()
	require.ErrorContains(t, err, "stopping")
	c.stop() // An early HTTP close can also drain the campaign.
}

func TestCampaignStopRequested(t *testing.T) {
	f := progressFuzzer(t)
	// Create a real cancellation context without starting workers or publishing
	// FuzzerStopping. The server can still receive requests while workers shrink.
	setup, _, err := f.CreateTestChainForCleaning()
	require.NoError(t, err)
	defer setup.Close()
	defer f.Stop()
	c := newCampaign(fuzzing.FuzzerStartingEvent{Fuzzer: f})
	release, err := c.begin()
	require.NoError(t, err)
	defer release()

	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	registerStop(server, f.Stop)
	client := testCampaignClient(t, server)
	require.True(t, callProgress[map[string]bool](t, client, "stop")["stopRequested"])
	end, err := c.begin()
	if end != nil {
		end()
	}
	require.ErrorContains(t, err, "stopping")
}

func TestCampaignUnavailable(t *testing.T) {
	prev := logging.GlobalLogger
	t.Cleanup(func() { logging.GlobalLogger = prev })
	for _, fork := range []bool{true, false} {
		cfg, err := config.GetDefaultProjectConfig("")
		require.NoError(t, err)
		cfg.Fuzzing.TestChainConfig.ForkConfig.ForkModeEnabled = fork
		cfg.Fuzzing.TestChainConfig.CheatCodeConfig.EnableFFI = !fork
		cfg.Fuzzing.TestChainConfig.GenesisContractMappings = map[string]string{"0x1234": "Repeated", "0x1235": "Repeated"}
		f, err := fuzzing.NewFuzzer(*cfg)
		require.NoError(t, err)
		c := newCampaign(fuzzing.FuzzerStartingEvent{Fuzzer: f})
		require.NotContains(t, c.addresses, "Repeated")
		_, err = c.begin()
		require.ErrorContains(t, err, "unavailable")
		c.stop()
	}
}
