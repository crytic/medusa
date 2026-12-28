package mcpserver

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/fuzzing/corpus"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	maxReloadEntries = 4096
	maxSeedBytes     = 1 << 20
	maxReloadBytes   = 8 << 20
)

type reloadResult struct {
	Added   int `json:"added" jsonschema:"New sequences made available for mutation"`
	Total   int `json:"total" jsonschema:"Known call sequence files including ordinary discoveries, excluding test results"`
	Skipped int `json:"skipped" jsonschema:"Known filenames, duplicate sequences and non-seed entries"`
	Invalid int `json:"invalid" jsonschema:"Unreadable, oversized or incompatible sequence files"`
}

type reloadTool struct {
	campaign *campaign
	importer *corpus.SequenceImporter
	setupErr error
	nonces   map[common.Address]uint64
	dir      string
	mu       sync.Mutex
}

func registerReload(server *mcp.Server, c *campaign) {
	cfg := c.f.Config().Fuzzing
	tool := &reloadTool{campaign: c, dir: cfg.CorpusDirectory}
	// Capture the original identities before startup workers bind persisted messages.
	if cfg.CoverageEnabled && tool.dir != "" {
		if release, err := c.begin(); err == nil {
			tool.importer, tool.nonces, tool.setupErr = c.event.CorpusImporter()
			release()
		}
	}
	mcp.AddTool(server, &mcp.Tool{
		Name:        "reload_corpus",
		Description: "Import new native call_sequences/*.json files from the configured local corpus for mutation. Does not replay or rewrite files.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false), IdempotentHint: true, OpenWorldHint: new(false)},
	}, tool.reload)
}

func (r *reloadTool) reload(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, reloadResult, error) {
	var result reloadResult
	if !r.mu.TryLock() {
		return nil, result, errors.New("another corpus reload is in progress")
	}
	defer r.mu.Unlock()
	release, err := r.campaign.begin()
	if err != nil {
		return nil, result, err
	}
	defer release()
	if !r.campaign.f.Config().Fuzzing.CoverageEnabled || r.dir == "" {
		return nil, result, errors.New("reload requires coverage and a configured corpus directory")
	}
	if r.setupErr != nil {
		return nil, result, r.setupErr
	}
	seeds, err := r.scan(ctx, &result)
	if err != nil {
		return nil, reloadResult{}, err
	}
	result.Added, result.Total, err = r.importer.Merge(ctx, seeds)
	result.Skipped += len(seeds) - result.Added
	return nil, result, err
}

func (r *reloadTool) scan(ctx context.Context, result *reloadResult) (map[string]calls.CallSequence, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(r.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New("could not open configured corpus directory")
	}
	defer func() { _ = root.Close() }()
	info, err := root.Lstat("call_sequences")
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.IsDir() {
		return nil, errors.New("call_sequences must be a regular directory")
	}
	dir, err := root.OpenRoot("call_sequences")
	if err != nil {
		return nil, errors.New("could not open call_sequences directory")
	}
	defer func() { _ = dir.Close() }()
	listing, err := dir.Open(".")
	if err != nil {
		return nil, errors.New("could not list call_sequences directory")
	}
	defer func() { _ = listing.Close() }()
	if opened, err := listing.Stat(); err != nil || !os.SameFile(info, opened) {
		return nil, errors.New("call_sequences directory changed during reload")
	}
	entries, err := listing.ReadDir(maxReloadEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, errors.New("could not read call_sequences directory")
	}
	if len(entries) > maxReloadEntries {
		return nil, errors.New("call_sequences exceeds 4096 entries")
	}

	seeds := make(map[string]calls.CallSequence)
	remaining := int64(maxReloadBytes)
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".json") || !entry.Type().IsRegular() || r.importer.Known(name) {
			result.Skipped++
			continue
		}
		data, err := readSeed(dir, name, remaining)
		remaining -= int64(len(data))
		if remaining < 0 {
			return nil, errors.New("new corpus files exceed 8 MiB")
		}
		if err != nil {
			result.Invalid++
			continue
		}
		seq := r.decodeSeed(data)
		if seq == nil {
			result.Invalid++
			continue
		}
		seeds[name] = seq
	}
	return seeds, nil
}

func readSeed(dir *os.Root, name string, remaining int64) ([]byte, error) {
	info, err := dir.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxSeedBytes {
		return nil, errors.New("invalid corpus file")
	}
	file, err := dir.OpenFile(name, seedReadFlags, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	if opened, err := file.Stat(); err != nil || !os.SameFile(info, opened) {
		return nil, errors.New("corpus file changed during reload")
	}
	data, err := io.ReadAll(io.LimitReader(file, min(maxSeedBytes, remaining)+1))
	if err != nil || int64(len(data)) != info.Size() {
		return data, errors.New("could not read complete corpus file")
	}
	return data, nil
}
