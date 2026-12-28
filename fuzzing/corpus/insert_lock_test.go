package corpus

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestInsertionUnlocks verifies lock ownership after a write and a duplicate.
func TestInsertionUnlocks(t *testing.T) {
	c, err := NewCorpus(t.TempDir())
	require.NoError(t, err)
	seq := getMockCallSequence(1)
	for range 2 {
		require.NoError(t, c.AddTestResultCallSequence(seq, nil, true))
		require.True(t, c.callSequencesLock.TryLock())
		c.callSequencesLock.Unlock()
	}
	_, results := c.CallSequenceEntryCount()
	require.Equal(t, 1, results)
	require.True(t, c.testResultSequenceFiles.files[0].writtenToDisk)
}
