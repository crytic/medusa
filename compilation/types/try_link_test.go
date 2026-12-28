package types

import (
	"testing"

	"github.com/crytic/medusa-geth/common"
	"github.com/stretchr/testify/require"
)

// TestTryLinkBytecodes leaves an unresolved artifact usable by a later compilation.
func TestTryLinkBytecodes(t *testing.T) {
	placeholder := "0123456789012345678901234567890123"
	code := []byte("__$" + placeholder + "$__")
	contract := CompiledContract{LibraryPlaceholders: map[string]any{placeholder: "Lib"}, InitBytecode: []byte("6000"), RuntimeBytecode: code}
	require.Error(t, contract.TryLinkBytecodes("Consumer", nil))
	require.Equal(t, []byte("6000"), contract.InitBytecode)
	require.Equal(t, code, contract.RuntimeBytecode)
	require.Len(t, contract.LibraryPlaceholders, 1)
	address := common.Address{10}
	require.NoError(t, contract.TryLinkBytecodes("Consumer", map[string]common.Address{"Lib": address}))
	require.Equal(t, []byte{0x60, 0}, contract.InitBytecode)
	require.Equal(t, address.Bytes(), contract.RuntimeBytecode)
	require.Empty(t, contract.LibraryPlaceholders)
}
