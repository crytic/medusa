package fuzzing

import (
	"math/big"
	"testing"

	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/stretchr/testify/require"
)

func TestExternalReplayAfterStartup(t *testing.T) {
	call := calls.NewCallMessage(common.Address{1}, nil, 0, new(big.Int), 100000, big.NewInt(1), new(big.Int), new(big.Int), []byte{0})
	seq := calls.CallSequence{{Call: call}}
	w := newReplayWorkerForTest(t, seq)
	f := w.fuzzer
	f.replayProgress.start(0, 1)
	added, err := f.corpus.AddExternalCallSequence(seq)
	require.NoError(t, err)
	require.True(t, added)
	_, err = w.testNextCallSequence()
	require.NoError(t, err)
	require.True(t, w.sequenceGenerator.replayingTestResult)
	require.False(t, w.sequenceGenerator.replayingExternal)
	require.Zero(t, f.replayProgress.remaining.Load())
	f.Hooks.CallSequenceTestFuncs = []CallSequenceTestFunc{func(*FuzzerWorker, calls.CallSequence) ([]ShrinkCallSequenceRequest, error) {
		return []ShrinkCallSequenceRequest{{RecordResultInCorpus: true}}, nil
	}}
	requests, err := w.testNextCallSequence()
	require.NoError(t, err)
	require.Len(t, requests, 1)
	require.True(t, requests[0].RecordResultInCorpus)
	require.True(t, w.sequenceGenerator.replayingExternal)
	require.Zero(t, f.replayProgress.remaining.Load())
	require.EqualValues(t, 1, f.corpus.ValidCallSequences())
}
