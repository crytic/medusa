package corpus

import (
	"sync"
	"testing"

	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/stretchr/testify/require"
)

// TestConcurrentCorpusReplay makes every queued item observable exactly once.
func TestConcurrentCorpusReplay(t *testing.T) {
	const entries = 128
	c, err := NewCorpus("")
	require.NoError(t, err)
	for i := range entries {
		c.unexecutedCallSequences = append(c.unexecutedCallSequences, calls.CallSequence{{BlockNumberDelay: uint64(i)}})
	}
	c.unexecutedCallSequenceCount.Store(entries)
	results := make(chan uint64, entries)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for c.InitializingCorpus() {
				if seq := c.UnexecutedCallSequence(); seq != nil {
					results <- (*seq)[0].BlockNumberDelay
				}
			}
		})
	}
	wg.Wait()
	close(results)
	seen := map[uint64]bool{}
	for id := range results {
		require.False(t, seen[id])
		seen[id] = true
	}
	require.Len(t, seen, entries)
	require.False(t, c.InitializingCorpus())
	require.Nil(t, c.UnexecutedCallSequence())
}
