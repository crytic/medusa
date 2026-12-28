package fuzzing

import (
	"bytes"
	"fmt"
	"sync"
	"testing"

	"github.com/crytic/medusa/fuzzing/corpus"
	"github.com/crytic/medusa/logging"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

// TestCorpusReplayHealth includes a worker that finishes after the queue was drained.
func TestCorpusReplayHealth(t *testing.T) {
	for _, test := range []struct {
		name                      string
		sequences, results, valid int
		health                    string
	}{
		{"coverage only", 4, 0, 3, "75%"},
		{"failures only", 0, 4, 3, "75%"},
		{"mixed", 2, 2, 3, "75%"},
		{"whole percent", 98, 2, 29, "29%"},
	} {
		t.Run(test.name, func(t *testing.T) {
			c, err := corpus.NewCorpus("")
			require.NoError(t, err)
			var buf bytes.Buffer
			logger := logging.NewLogger(zerolog.InfoLevel)
			logger.AddWriter(&buf, logging.UNSTRUCTURED, false)
			f := &Fuzzer{corpus: c, ctx: t.Context(), logger: logger}
			f.replayProgress.start(test.sequences, test.results)
			var group sync.WaitGroup
			for range test.valid {
				group.Go(func() { c.IncrementValid(); f.finishCorpusReplay() })
			}
			group.Wait()
			total := test.sequences + test.results
			for i := test.valid; i < total-1; i++ {
				f.finishCorpusReplay()
			}
			require.Empty(t, buf.String())
			f.finishCorpusReplay()
			require.Contains(t, buf.String(), "health: "+test.health)
			require.Contains(t, buf.String(), fmt.Sprintf("%d (%d valid, %d invalid)", total, test.valid, total-test.valid))
		})
	}
}
