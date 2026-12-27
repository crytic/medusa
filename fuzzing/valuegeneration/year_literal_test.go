package valuegeneration

import (
	"math/big"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestYearLiteralSeeds checks the legacy Solidity time unit through the AST seeder.
func TestYearLiteralSeeds(t *testing.T) {
	t.Parallel()
	values := NewValueSet()
	values.SeedFromAst(map[string]any{"id": 1, "nodeType": "Literal", "kind": "number", "value": "2", "subdenomination": "years"})
	const seconds = 2 * 365 * 24 * 60 * 60
	require.True(t, values.ContainsInteger(big.NewInt(seconds)))
	require.True(t, values.ContainsInteger(big.NewInt(-seconds)))
	require.False(t, values.ContainsInteger(big.NewInt(seconds*7)))
}
