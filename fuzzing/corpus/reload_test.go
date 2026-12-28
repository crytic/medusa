package corpus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/crytic/medusa-geth/common"
	gethtypes "github.com/crytic/medusa-geth/core/types"
	"github.com/crytic/medusa/chain"
	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/utils/randomutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func reloadSequence(delay uint64) calls.CallSequence {
	to := common.HexToAddress("0x1234")
	msg := calls.NewCallMessage(common.HexToAddress("0x10000"), &to, 0, new(big.Int), 100_000, big.NewInt(1), new(big.Int), new(big.Int), nil)
	return calls.CallSequence{calls.NewCallSequenceElement(nil, msg, 1, delay)}
}

func reloadCorpus(t *testing.T, dir string) (*Corpus, *chain.TestChain) {
	t.Helper()
	ch, err := chain.NewTestChain(t.Context(), gethtypes.GenesisAlloc{
		common.HexToAddress("0x10000"): {Balance: big.NewInt(1_000_000_000)},
		common.HexToAddress("0x1234"):  {Code: []byte{0}},
	}, nil)
	require.NoError(t, err)
	t.Cleanup(ch.Close)
	ch.BlockGasLimit = 100_000_000
	c, err := NewCorpus(dir)
	require.NoError(t, err)
	require.NoError(t, c.Initialize(ch, nil))
	return c, ch
}

func TestReloadStartupIdentities(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, sub := range []string{"call_sequences", "test_results"} {
		data, err := json.Marshal(reloadSequence(1))
		require.NoError(t, err)
		require.NoError(t, os.Mkdir(filepath.Join(dir, sub), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, sub, "Seed.json"), data, 0o600))
	}
	c, _ := reloadCorpus(t, dir)
	i, err := c.NewSequenceImporter(t.Context())
	require.NoError(t, err)
	require.True(t, i.Known("seed.JSON"))
	require.NotNil(t, c.UnexecutedCallSequence()) // test result
	original := c.UnexecutedCallSequence()
	require.NotNil(t, original)
	(*original)[0].Call.Nonce++ // Startup binding may change the message.

	cov := c.CoverageMaps()
	added, total, err := i.Merge(t.Context(), map[string]calls.CallSequence{
		"seed.json": reloadSequence(3),
		"copy.json": reloadSequence(1),
		"new.json":  reloadSequence(2),
		"same.json": reloadSequence(2),
	})
	require.NoError(t, err)
	require.Equal(t, 1, added)
	require.Equal(t, 2, total)
	require.True(t, i.Known("new.json"))
	require.False(t, i.Known("same.json"))
	require.Same(t, cov, c.CoverageMaps())
	require.Nil(t, c.UnexecutedCallSequence())
	require.Zero(t, c.ValidCallSequences())
	require.Equal(t, 1, c.ActiveMutableSequenceCount())

	// Ordinary discoveries see the same identities in both directions.
	require.NoError(t, c.addCallSequence(c.callSequenceFiles, reloadSequence(1), true, nil, false))
	require.NoError(t, c.addCallSequence(c.callSequenceFiles, reloadSequence(2), true, nil, false))
	require.NoError(t, c.addCallSequence(c.callSequenceFiles, reloadSequence(4), true, nil, false))
	added, total, err = i.Merge(t.Context(), map[string]calls.CallSequence{"discovery.json": reloadSequence(4)})
	require.NoError(t, err)
	require.Equal(t, 0, added)
	require.Equal(t, 3, total)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, err = i.Merge(ctx, map[string]calls.CallSequence{"cancel.json": reloadSequence(5)})
	require.ErrorIs(t, err, context.Canceled)
	require.False(t, i.Known("cancel.json"))
}

func TestReloadConcurrentMutationAndPruning(t *testing.T) {
	t.Parallel()
	c, ch := reloadCorpus(t, t.TempDir())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	i, err := c.NewSequenceImporter(ctx)
	require.NoError(t, err)
	_, _, err = i.Merge(ctx, map[string]calls.CallSequence{"seed.json": reloadSequence(1)})
	require.NoError(t, err)
	// No tracer on this chain, so the pruner removes every snapshot entry.
	removed, err := c.PruneSequences(ctx, ch)
	require.NoError(t, err)
	require.Equal(t, 1, removed)
	_, err = c.RandomMutationTargetSequence()
	require.ErrorIs(t, err, randomutils.ErrNoChoices)

	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			for j := range 32 {
				name := fmt.Sprintf("seed%d.json", j)
				_, _, err := i.Merge(ctx, map[string]calls.CallSequence{name: reloadSequence(uint64(j + 2))})
				assert.NoError(t, err)
				assert.True(t, i.Known(name))
			}
		})
	}
	wg.Go(func() {
		for j := range 16 {
			assert.NoError(t, c.addCallSequence(c.callSequenceFiles, reloadSequence(uint64(100+j)), true, nil, true))
			_, err := c.PruneSequences(ctx, ch)
			assert.NoError(t, err)
		}
	})
	wg.Go(func() {
		for range 500 {
			c.CallSequenceEntryCount()
			if c.ActiveMutableSequenceCount() > 0 {
				seq, err := c.RandomMutationTargetSequence()
				if !errors.Is(err, randomutils.ErrNoChoices) && assert.NoError(t, err) {
					seq[0].Call.Nonce++
				}
			}
		}
	})
	wg.Wait()
	n, _ := c.CallSequenceEntryCount()
	require.Equal(t, 1+32+16, n)
	cancel()
	_, _, err = i.Merge(t.Context(), map[string]calls.CallSequence{"late.json": reloadSequence(99)})
	require.ErrorIs(t, err, context.Canceled)
	require.False(t, i.Known("late.json"))
}
