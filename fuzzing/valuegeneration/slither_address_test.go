package valuegeneration

import (
	"testing"

	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa/compilation/types"
	"github.com/stretchr/testify/require"
)

// TestSlitherAddressBytes checks the binary representation of an address with leading zeros.
func TestSlitherAddressBytes(t *testing.T) {
	t.Parallel()
	values := NewValueSet()
	values.SeedFromSlither(&types.SlitherResults{Constants: []types.Constant{{Type: "address", Value: "42"}}})
	address := common.HexToAddress("0x2a")
	require.True(t, values.ContainsAddress(address))
	require.True(t, values.ContainsBytes(address.Bytes()))
	require.False(t, values.ContainsBytes([]byte("42")))
}
