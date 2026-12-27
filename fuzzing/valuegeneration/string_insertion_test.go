package valuegeneration

import (
	"math/rand"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestStringInsertion checks that one printable byte is inserted at any boundary.
func TestStringInsertion(t *testing.T) {
	t.Parallel()
	generator := NewMutationalValueGenerator(&MutationalValueGeneratorConfig{}, NewValueSet(), rand.New(rand.NewSource(1)))
	insert := stringMutationMethods[2]
	for _, input := range []string{"", "\x00", "\x01\xff\x02"} {
		positions := make(map[int]bool)
		for range 100 {
			got := insert(generator, input)
			require.Len(t, got, len(input)+1)
			i := strings.IndexFunc(got, func(r rune) bool { return r >= 32 && r <= 126 })
			require.GreaterOrEqual(t, i, 0)
			require.Equal(t, input, got[:i]+got[i+1:])
			positions[i] = true
		}
		require.Len(t, positions, len(input)+1)
	}
}
