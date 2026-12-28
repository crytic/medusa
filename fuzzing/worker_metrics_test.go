package fuzzing

import (
	"math"
	"math/big"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestConcurrentWorkerMetrics reads all totals while individual workers increment them.
func TestConcurrentWorkerMetrics(t *testing.T) {
	const n = 4
	m := newFuzzerMetrics(n, nil)
	var wg sync.WaitGroup
	for i := range m.workerMetrics {
		w := &m.workerMetrics[i]
		wg.Go(func() {
			w.workerStartupCount.Add(1)
			for range 1000 {
				w.sequencesTested.Add(1)
				w.failedTests.Add(1)
				w.callsTested.Add(3)
				w.shrinking.Store(true)
				w.shrinking.Store(false)
			}
			w.gasUsed.Add(math.MaxUint64)
		})
	}
	for range 100 {
		m.SequencesTested()
		m.FailedTests()
		m.CallsTested()
		m.WorkerStartupCount()
		m.GasUsed()
		m.WorkersShrinkingCount()
	}
	wg.Wait()
	require.Equal(t, big.NewInt(n*1000), m.SequencesTested())
	require.Equal(t, big.NewInt(n*3000), m.CallsTested())
	require.Equal(t, big.NewInt(n*1000), m.FailedSequences())
	require.Equal(t, m.FailedTests(), m.FailedSequences())
	require.Equal(t, big.NewInt(n), m.WorkerStartupCount())
	require.Zero(t, m.WorkersShrinkingCount())
	require.Equal(t, new(big.Int).Mul(big.NewInt(n), new(big.Int).SetUint64(math.MaxUint64)), m.GasUsed())
}
