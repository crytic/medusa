package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/crytic/medusa-geth/common"
	gethtypes "github.com/crytic/medusa-geth/core/types"
	"github.com/crytic/medusa/chain"
	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/fuzzing/corpus"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testReloadTool(t *testing.T) (*reloadTool, *corpus.Corpus) {
	t.Helper()
	c := testCampaign(t, `[
		{"type":"function","name":"set","inputs":[{"type":"uint8"}]},
		{"type":"function","name":"get","stateMutability":"view"},
		{"type":"function","name":"reset"}
	]`)
	dir := t.TempDir()
	base, err := chain.NewTestChain(t.Context(), gethtypes.GenesisAlloc{}, nil)
	require.NoError(t, err)
	defer base.Close()
	seeds, err := corpus.NewCorpus(dir)
	require.NoError(t, err)
	require.NoError(t, seeds.Initialize(base, nil))
	importer, err := seeds.NewSequenceImporter(t.Context())
	require.NoError(t, err)
	sender := c.f.SenderAddresses()[0]
	return &reloadTool{campaign: c, dir: dir, importer: importer, nonces: map[common.Address]uint64{sender: 7}}, seeds
}

func nativeSeed(t *testing.T, r *reloadTool, n int) []byte {
	t.Helper()
	c := r.campaign
	cfg := c.f.Config().Fuzzing
	sender := c.f.SenderAddresses()[0]
	target, err := c.resolve("Counter", "set", true)
	require.NoError(t, err)
	seq := make(calls.CallSequence, n)
	for j := range seq {
		input := &calls.CallMessageDataAbiValues{Method: &target.Method, InputValues: []any{uint8(37)}}
		msg := calls.NewCallMessageWithAbiValueData(sender, &target.Address, r.nonces[sender]+uint64(j),
			new(big.Int), cfg.TransactionGasLimit, big.NewInt(1), new(big.Int), new(big.Int), input)
		msg.SkipNonceChecks = cfg.TestChainConfig.SkipAccountChecks
		msg.SkipFromEOACheck = msg.SkipNonceChecks
		seq[j] = calls.NewCallSequenceElement(target.Contract, msg, 1, 2)
	}
	data, err := json.Marshal(seq)
	require.NoError(t, err)
	return data
}

func TestReloadValidation(t *testing.T) {
	r, _ := testReloadTool(t)
	require.Len(t, r.decodeSeed(nativeSeed(t, r, 4)), 4)
	require.Nil(t, r.decodeSeed(nativeSeed(t, r, 5)))
	for _, data := range []string{`null`, `[]`, `[null]`, `[{}]`, `[{"call":null}]`, `[]{}`, `[`} {
		require.Nil(t, r.decodeSeed([]byte(data)))
	}
	good := string(nativeSeed(t, r, 2))
	for _, change := range [][2]string{
		{`"nonce":7`, `"nonce":0`},
		{`"nonce":8`, `"nonce":7`},
		{`"nonce":7,`, ``},
		{`"gasLimit":12500000`, `"gasLimit":12500001`},
		{`"gasPrice":"0x1"`, `"gasPrice":null`},
		{`"gasFeeCap":"0x0"`, `"gasFeeCap":"0x1"`},
		{`"gasTipCap":"0x0"`, `"gasTipCap":null`},
		{`"value":"0x0"`, `"value":"0x1"`},
		{`"SkipNonceChecks":true`, `"SkipNonceChecks":false`},
		{`"SkipFromEOACheck":true`, `"SkipFromEOACheck":null`},
		{`"AccessList":null`, `"AccessList":[{"address":"0x0000000000000000000000000000000000001234","storageKeys":[]}]`},
		{`"blockNumberDelay":1`, `"blockNumberDelay":3`},
		{`"blockTimestampDelay":2`, `"blockTimestampDelay":99999999`},
		{`"dataAbiValues"`, `"noAbiValues"`},
		{`"data":"0x`, `"data":"0x01`},
		{`"set(uint8)"`, `"get()"`},
		{`"set(uint8)"`, `"set"`},
		{`["37"]`, `[null]`},
		{`["37"]`, `["293"]`}, // Would truncate to 37 without range checking.
		{`["37"]`, `["38"]`},
		{r.campaign.addresses["Counter"].Hex(), common.HexToAddress("0x4242").Hex()},
		{r.campaign.f.SenderAddresses()[0].Hex(), common.HexToAddress("0x4242").Hex()},
	} {
		data := strings.Replace(good, change[0], change[1], 1)
		require.NotEqual(t, good, data, change[0])
		require.Nil(t, r.decodeSeed([]byte(data)), change[1])
	}
}

func TestReloadDiskImport(t *testing.T) {
	r, seeds := testReloadTool(t)
	load := func() reloadResult {
		t.Helper()
		_, result, err := r.reload(t.Context(), nil, struct{}{})
		require.NoError(t, err)
		return result
	}
	require.Equal(t, reloadResult{}, load())
	dir := filepath.Join(r.dir, "call_sequences")
	require.NoDirExists(t, dir)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "nested.json"), 0o700))
	good := nativeSeed(t, r, 1)
	write := func(name string, data []byte) {
		t.Helper()
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), data, 0o600))
	}
	write("1.json", good)
	write("2.json", good)
	write("bad.json", []byte("broken"))
	write("oversized.json", make([]byte, maxSeedBytes+1))
	write("pending.tmp", good)
	write(filepath.Join("nested.json", "nested.json"), nativeSeed(t, r, 2))
	skipped := 3
	if runtime.GOOS != "windows" {
		outside := filepath.Join(t.TempDir(), "outside.json")
		require.NoError(t, os.WriteFile(outside, nativeSeed(t, r, 2), 0o600))
		require.NoError(t, os.Symlink(outside, filepath.Join(dir, "link.json")))
		skipped++
	}
	require.Equal(t, reloadResult{Added: 1, Total: 1, Skipped: skipped, Invalid: 2}, load())
	require.Equal(t, reloadResult{Total: 1, Skipped: skipped + 1, Invalid: 2}, load())
	require.Nil(t, seeds.UnexecutedCallSequence())
	require.Equal(t, 1, seeds.ActiveMutableSequenceCount())
	selected, err := seeds.RandomMutationTargetSequence()
	require.NoError(t, err)
	require.Same(t, r.campaign.targets["Counter"], selected[0].Contract)
	require.Equal(t, "set(uint8)", selected[0].Call.DataAbiValues.Method.Sig)
	selected[0].Call.DataAbiValues.InputValues[0] = uint8(99)
	selected[0].Call.Data[0]++
	again, err := seeds.RandomMutationTargetSequence()
	require.NoError(t, err)
	got, err := json.Marshal(again)
	require.NoError(t, err)
	require.JSONEq(t, string(good), string(got))
	require.NoError(t, seeds.Flush())
	original, err := os.ReadFile(filepath.Join(dir, "1.json"))
	require.NoError(t, err)
	require.Equal(t, good, original)

	// Repairing an invalid file makes it eligible on the next reload.
	write("bad.json", nativeSeed(t, r, 2))
	require.Equal(t, reloadResult{Added: 1, Total: 2, Skipped: skipped + 1, Invalid: 1}, load())
	write("1.json", nativeSeed(t, r, 3))
	require.Equal(t, reloadResult{Total: 2, Skipped: skipped + 2, Invalid: 1}, load())
}

func TestReloadDisabled(t *testing.T) {
	c := testCampaign(t, "[]")
	server := mcp.NewServer(&mcp.Implementation{Name: "reload-test"}, nil)
	registerReload(server, c)
	client := testCampaignClient(t, server)
	reply, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: "reload_corpus", Arguments: struct{}{}})
	require.NoError(t, err)
	require.True(t, reply.IsError)
	require.Contains(t, reply.Content[0].(*mcp.TextContent).Text, "configured corpus directory")
	reply, err = client.CallTool(t.Context(), &mcp.CallToolParams{Name: "reload_corpus", Arguments: map[string]string{"path": "other"}})
	require.NoError(t, err)
	require.True(t, reply.IsError)
	require.Contains(t, reply.Content[0].(*mcp.TextContent).Text, "path")
}

func TestReloadLimits(t *testing.T) {
	r, seeds := testReloadTool(t)
	dir := filepath.Join(r.dir, "call_sequences")
	require.NoError(t, os.Mkdir(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "seed.json"), nativeSeed(t, r, 1), 0o600))
	data := make([]byte, maxSeedBytes)
	for i := range maxReloadBytes / maxSeedBytes {
		require.NoError(t, os.WriteFile(filepath.Join(dir, fmt.Sprintf("%d.json", i)), data, 0o600))
	}
	_, _, err := r.reload(t.Context(), nil, struct{}{})
	require.ErrorContains(t, err, "8 MiB")
	require.Zero(t, seeds.ActiveMutableSequenceCount())

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, err = r.reload(ctx, nil, struct{}{})
	require.ErrorIs(t, err, context.Canceled)
	r.mu.Lock()
	_, _, err = r.reload(t.Context(), nil, struct{}{})
	r.mu.Unlock()
	require.ErrorContains(t, err, "in progress")
}

func TestReloadConcurrentStop(t *testing.T) {
	r, seeds := testReloadTool(t)
	dir := filepath.Join(r.dir, "call_sequences")
	require.NoError(t, os.Mkdir(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "seed.json"), nativeSeed(t, r, 1), 0o600))
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			_, result, err := r.reload(t.Context(), nil, struct{}{})
			if err == nil {
				assert.Equal(t, 1, result.Total)
			} else {
				assert.Regexp(t, "in progress|stopping", err)
			}
		})
	}
	r.campaign.stop()
	wg.Wait()
	require.LessOrEqual(t, seeds.ActiveMutableSequenceCount(), 1)
	_, _, err := r.reload(t.Context(), nil, struct{}{})
	require.ErrorContains(t, err, "stopping")
}

func TestReloadDirectoryBounds(t *testing.T) {
	r, seeds := testReloadTool(t)
	dir := filepath.Join(r.dir, "call_sequences")
	if runtime.GOOS != "windows" {
		require.NoError(t, os.Symlink(t.TempDir(), dir))
		_, _, err := r.reload(t.Context(), nil, struct{}{})
		require.ErrorContains(t, err, "directory")
		require.NoError(t, os.Remove(dir))
	}
	require.NoError(t, os.Mkdir(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "seed.json"), nativeSeed(t, r, 1), 0o600))
	for j := range maxReloadEntries {
		require.NoError(t, os.WriteFile(filepath.Join(dir, fmt.Sprintf("file%d", j)), nil, 0o600))
	}
	_, _, err := r.reload(t.Context(), nil, struct{}{})
	require.ErrorContains(t, err, "4096")
	require.Zero(t, seeds.ActiveMutableSequenceCount())
}
