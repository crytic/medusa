package corpus

import (
	"testing"
	"time"

	"github.com/crytic/medusa-geth/common"
	coretypes "github.com/crytic/medusa-geth/core/types"
	"github.com/crytic/medusa/chain"
	"github.com/crytic/medusa/chain/types"
	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/fuzzing/coverage"
	"github.com/stretchr/testify/require"
)

func TestLastCoverageIncrease(t *testing.T) {
	c, err := NewCorpus("")
	require.NoError(t, err)
	base, err := chain.NewTestChain(t.Context(), make(coretypes.GenesisAlloc), nil)
	require.NoError(t, err)
	defer base.Close()
	require.NoError(t, c.Initialize(base, nil))
	require.True(t, c.LastCoverageIncrease().IsZero())

	hit := func(marker uint64) {
		maps := coverage.NewCoverageMaps()
		_, err := maps.UpdateAt(common.Address{1}, common.Hash{2}, marker)
		require.NoError(t, err)
		result := &types.MessageResults{AdditionalResults: map[string]any{"CoverageTracerResults": maps}}
		seq := getMockCallSequence(1)
		seq[0].ChainReference = &calls.CallSequenceElementChainReference{
			Block: &types.Block{MessageResults: []*types.MessageResults{result}},
		}
		require.NoError(t, c.CheckSequenceCoverageAndUpdate(seq, nil, false))
	}

	before := time.Now()
	hit(1)
	first := c.LastCoverageIncrease()
	require.False(t, first.Before(before))
	require.False(t, first.After(time.Now()))
	hit(1)
	require.NoError(t, c.CheckSequenceCoverageAndUpdate(nil, nil, false))
	require.Equal(t, first, c.LastCoverageIncrease())
	c.lastCoverageIncrease.Store(1) // Distinguish a new time from a timestamp recorded only once.
	hit(2)
	require.Greater(t, c.LastCoverageIncrease().UnixNano(), int64(1))

	require.NoError(t, c.Initialize(base, nil))
	require.True(t, c.LastCoverageIncrease().IsZero())
}
