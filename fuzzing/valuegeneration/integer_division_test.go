package valuegeneration

import (
	"math/big"
	"math/rand"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestDivideByZeroMutation checks the division mutation with a single possible divisor.
func TestDivideByZeroMutation(t *testing.T) {
	t.Parallel()
	generator := NewMutationalValueGenerator(&MutationalValueGeneratorConfig{}, NewValueSet(), rand.New(rand.NewSource(1)))
	dividend := big.NewInt(-42)
	divide := integerMutationMethods[3]
	result := divide(generator, dividend, big.NewInt(0))
	require.Equal(t, dividend, result)
	result.SetInt64(0)
	require.Equal(t, int64(-42), dividend.Int64())
	require.Equal(t, big.NewInt(-21), divide(generator, dividend, big.NewInt(2)))
}
