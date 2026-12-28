package fuzzing

import (
	"context"
	"encoding/json"
	"math/big"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"github.com/crytic/medusa-geth/common"
	coreTypes "github.com/crytic/medusa-geth/core/types"
	"github.com/crytic/medusa/chain"
	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/fuzzing/config"
	"github.com/crytic/medusa/fuzzing/corpus"
	"github.com/stretchr/testify/require"
)

func newReplayWorkerForTest(t *testing.T, seq calls.CallSequence) *FuzzerWorker {
	t.Helper()
	cfg, err := config.GetDefaultProjectConfig("")
	require.NoError(t, err)
	f, err := NewFuzzer(*cfg)
	require.NoError(t, err)
	f.ctx, f.ctxCancelFunc = context.WithCancel(t.Context())
	f.emergencyCtx, f.emergencyCtxCancelFunc = context.WithCancel(t.Context())
	t.Cleanup(f.Terminate)
	f.metrics = newFuzzerMetrics(1, nil)
	f.config.Fuzzing.CallSequenceLength = 0
	f.Hooks.CallSequenceTestFuncs = nil
	f.corpus, err = corpus.NewCorpus("")
	require.NoError(t, err)
	if seq != nil {
		require.NoError(t, f.corpus.AddTestResultCallSequence(seq, nil, false))
	}
	base, err := chain.NewTestChain(f.ctx, coreTypes.GenesisAlloc{}, nil)
	require.NoError(t, err)
	t.Cleanup(base.Close)
	require.NoError(t, f.corpus.Initialize(base, nil))
	worker, err := newFuzzerWorker(f, 0, rand.New(rand.NewSource(1)))
	require.NoError(t, err)
	worker.chain = base
	worker.testingBaseBlockIndex = uint64(len(base.CommittedBlocks()))
	return worker
}

// TestReplaySkipsSavingShrinkResults exercises multiple requests with an empty pending queue.
func TestReplaySkipsSavingShrinkResults(t *testing.T) {
	call := calls.NewCallMessage(common.Address{1}, nil, 0, new(big.Int), 100000, big.NewInt(1), new(big.Int), new(big.Int), []byte{0})
	worker := newReplayWorkerForTest(t, calls.CallSequence{{Call: call}})
	worker.fuzzer.Hooks.CallSequenceTestFuncs = []CallSequenceTestFunc{func(*FuzzerWorker, calls.CallSequence) ([]ShrinkCallSequenceRequest, error) {
		return []ShrinkCallSequenceRequest{{RecordResultInCorpus: true}, {RecordResultInCorpus: true}}, nil
	}}
	requests, err := worker.testNextCallSequence()
	require.NoError(t, err)
	require.Len(t, requests, 2)
	for _, request := range requests {
		require.False(t, request.RecordResultInCorpus)
	}
}

func TestReplayPersistsNewFailures(t *testing.T) {
	for _, kind := range []string{"call_sequences", "test_results"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			call := calls.NewCallMessage(common.Address{1}, nil, 0, new(big.Int), 100000, big.NewInt(1), new(big.Int), new(big.Int), []byte{0})
			contents, err := json.Marshal(calls.CallSequence{{Call: call}})
			require.NoError(t, err)
			require.NoError(t, os.MkdirAll(filepath.Join(root, kind), 0755))
			require.NoError(t, os.WriteFile(filepath.Join(root, kind, "existing.json"), contents, 0600))
			w := newReplayWorkerForTest(t, nil)
			w.fuzzer.corpus, err = corpus.NewCorpus(root)
			require.NoError(t, err)
			require.NoError(t, w.fuzzer.corpus.Initialize(w.chain, nil))
			w.fuzzer.config.Fuzzing.ShrinkLimit = 0
			completed := 0
			w.fuzzer.Hooks.CallSequenceTestFuncs = []CallSequenceTestFunc{func(_ *FuzzerWorker, seq calls.CallSequence) ([]ShrinkCallSequenceRequest, error) {
				return []ShrinkCallSequenceRequest{{
					TestName:             "new failure",
					CallSequenceToShrink: seq,
					RecordResultInCorpus: true,
					FinishedCallback:     func(*FuzzerWorker, calls.CallSequence, config.VerbosityLevel) error { completed++; return nil },
				}}, nil
			}}
			requests, err := w.testNextCallSequence()
			require.NoError(t, err)
			require.Len(t, requests, 1)
			_, err = w.shrinkCallSequence(requests[0])
			require.NoError(t, err)
			require.EqualValues(t, 1, completed)
			saved, err := filepath.Glob(filepath.Join(root, "test_results", "*.json"))
			require.NoError(t, err)
			require.Equal(t, kind == "call_sequences", requests[0].RecordResultInCorpus)
			require.Len(t, saved, 1, "a first-time failure from coverage must be persisted, and replay of an existing result must not duplicate it")
		})
	}
}
