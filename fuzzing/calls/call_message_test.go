package calls

import (
	"math/big"
	"testing"

	"github.com/stretchr/testify/require"
)

// The corpus keeps arbitrary-precision JSON values; the EVM receives independent
// uint256 values. Values larger than uint64 must survive that boundary intact.
func TestToCoreMessagePreservesLargeValues(t *testing.T) {
	value := new(big.Int).Lsh(big.NewInt(1), 255)
	gasPrice := new(big.Int).Lsh(big.NewInt(1), 128)
	call := &CallMessage{
		Value: value, GasPrice: gasPrice,
		GasFeeCap: new(big.Int).Set(gasPrice), GasTipCap: big.NewInt(7),
	}
	msg := call.ToCoreMessage()
	require.Equal(t, value, msg.Value.ToBig())
	require.Equal(t, gasPrice, msg.GasPrice.ToBig())
	require.Equal(t, gasPrice, msg.GasFeeCap.ToBig())
	require.Equal(t, big.NewInt(7), msg.GasTipCap.ToBig())
	msg.Value.SetUint64(1)
	msg.GasPrice.SetUint64(2)
	require.Equal(t, 256, call.Value.BitLen())
	require.Equal(t, 129, call.GasPrice.BitLen())
}
