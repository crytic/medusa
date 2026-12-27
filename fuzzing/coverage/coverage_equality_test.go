package coverage

import (
	"testing"

	"github.com/crytic/medusa-geth/common"
	"github.com/stretchr/testify/require"
)

// TestCoverageEquality checks strict subsets at both levels of the map.
func TestCoverageEquality(t *testing.T) {
	t.Parallel()
	a, b := NewCoverageMaps(), NewCoverageMaps()
	hash := common.Hash{1}
	address := common.Address{1}
	_, err := b.UpdateAt(address, hash, 1)
	require.NoError(t, err)
	require.False(t, a.Equal(b))
	require.False(t, b.Equal(a))
	_, err = a.UpdateAt(address, hash, 1)
	require.NoError(t, err)
	require.True(t, a.Equal(b))
	_, err = b.UpdateAt(common.Address{2}, hash, 1)
	require.NoError(t, err)
	require.False(t, a.Equal(b))
	require.False(t, b.Equal(a))
}
