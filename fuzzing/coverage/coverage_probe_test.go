package coverage

import (
	"testing"

	"github.com/crytic/medusa-geth/common"
	"github.com/stretchr/testify/require"
)

func TestHasNewCoverage(t *testing.T) {
	baseline, trace := NewCoverageMaps(), NewCoverageMaps()
	code, address := common.Hash{1}, common.Address{2}
	require.False(t, baseline.HasNewCoverage(nil))
	require.False(t, baseline.HasNewCoverage(trace))
	_, err := trace.UpdateAt(address, code, 10)
	require.NoError(t, err)
	require.True(t, baseline.HasNewCoverage(trace))
	require.Zero(t, baseline.BranchesHit())
	_, err = baseline.UpdateAt(address, code, 10)
	require.NoError(t, err)
	_, err = trace.UpdateAt(address, code, 10)
	require.NoError(t, err)
	require.False(t, baseline.HasNewCoverage(trace))
	require.EqualValues(t, 1, baseline.maps[code][address].HitCount(10))
	require.EqualValues(t, 2, trace.maps[code][address].HitCount(10))
	_, err = trace.UpdateAt(common.Address{3}, code, 10)
	require.NoError(t, err)
	require.True(t, baseline.HasNewCoverage(trace))
	require.False(t, baseline.HasNewCoverage(baseline))
}
