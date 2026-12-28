package fuzzing

import (
	"errors"
	"math/big"
	"testing"

	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/utils/randomutils"
	"github.com/stretchr/testify/require"
)

func TestCorpusPrunedDuringMutation(t *testing.T) {
	g := prefixGenerator(t, "")
	g.config.NewSequenceProbability = 0
	c := g.worker.fuzzer.corpus
	seed, err := g.generateNewElement()
	require.NoError(t, err)
	seed.Call.FillFromTestChainProperties(g.worker.chain)

	// Force the pruner to run after the count check but before the strategy
	// chooses a sequence. The test chain has no coverage tracer, so it drops the seed.
	mutate := func(generate CallSequenceGeneratorFunc) error {
		t.Helper()
		require.NoError(t, c.MarkCallSequenceForMutation(calls.CallSequence{seed}, nil))
		strategy := CallSequenceGeneratorMutationStrategy{
			CallSequenceGeneratorFunc: func(g *CallSequenceGenerator, seq calls.CallSequence) error {
				removed, err := c.PruneSequences(t.Context(), g.worker.chain)
				require.NoError(t, err)
				require.Equal(t, 1, removed)
				seq[0] = seed // A failed strategy may have written a partial result.
				return generate(g, seq)
			},
			PrefetchModifyCallFunc: prefetchModifyCallFuncMutate,
		}
		g.mutationStrategyChooser = randomutils.NewWeightedRandomChooser[CallSequenceGeneratorMutationStrategy]()
		g.mutationStrategyChooser.AddChoices(randomutils.NewWeightedRandomChoice(strategy, big.NewInt(1)))
		fresh, err := g.InitializeNextSequence()
		require.True(t, fresh)
		require.Zero(t, c.ActiveMutableSequenceCount())
		return err
	}

	for _, generate := range []CallSequenceGeneratorFunc{
		callSeqGenFuncCorpusHead, callSeqGenFuncCorpusTail, callSeqGenFuncSpliceAtRandom, callSeqGenFuncInterleaveAtRandom,
	} {
		require.NoError(t, mutate(generate))
		require.Equal(t, make(calls.CallSequence, g.worker.fuzzer.config.Fuzzing.CallSequenceLength), g.baseSequence)
		require.Nil(t, g.prefetchModifyCallFunc)
		first, err := g.PopSequenceElement()
		require.NoError(t, err)
		require.NotNil(t, first)
		require.NotSame(t, seed, first)
	}

	// Identical text without the sentinel must still fail.
	other := errors.New(randomutils.ErrNoChoices.Error())
	err = mutate(func(*CallSequenceGenerator, calls.CallSequence) error { return other })
	require.ErrorIs(t, err, other)
}
