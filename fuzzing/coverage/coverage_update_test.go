package coverage

import (
	"testing"

	"github.com/crytic/medusa-geth/common"
	"github.com/stretchr/testify/require"
)

// TestCoverageMergeFlag checks mixed merges and a merge with only empty entries.
func TestCoverageMergeFlag(t *testing.T) {
	t.Parallel()
	hash := common.Hash{1}
	incoming := NewCoverageMaps()
	_, err := incoming.UpdateAt(common.Address{1}, hash, 42)
	require.NoError(t, err)
	// Exercise a defensive case by constructing entries that UpdateAt normally
	// populates immediately. They may be visited before or after the hit.
	for i := 2; i <= 16; i++ {
		incoming.maps[hash][common.Address{byte(i)}] = newContractCoverageMap()
	}
	for range 32 {
		target := NewCoverageMaps()
		changed, err := target.Update(incoming)
		require.NoError(t, err)
		require.True(t, changed)
	}
	empty := NewCoverageMaps()
	empty.maps[hash] = map[common.Address]*ContractCoverageMap{{2}: newContractCoverageMap()}
	empty.maps[hash][common.Address{3}] = &ContractCoverageMap{executedMarkers: make(map[uint64]uint64)}
	changed, err := NewCoverageMaps().Update(empty)
	require.NoError(t, err)
	require.False(t, changed)
}
