package corpus

import (
	"strconv"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestConcurrentFileCounts reads counts while both corpus directories change.
func TestConcurrentFileCounts(t *testing.T) {
	c, err := NewCorpus("")
	require.NoError(t, err)
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := range 100 {
			name := strconv.Itoa(i)
			assert.NoError(t, c.callSequenceFiles.addFile(name, nil))
			assert.NoError(t, c.testResultSequenceFiles.addFile(name, nil))
			if i%2 == 0 {
				c.testResultSequenceFiles.removeFile(name)
			}
		}
	})
	for range 100 {
		c.CallSequenceEntryCount()
	}
	wg.Wait()
	sequences, results := c.CallSequenceEntryCount()
	require.Equal(t, 100, sequences)
	require.Equal(t, 50, results)
}
