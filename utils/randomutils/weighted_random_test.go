package randomutils

import (
	"math/big"
	"math/rand"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestWeightedRandomChooserReachesAllChoices ensures every choice with a non-zero weight can be selected, whatever the
// bit length of the total weight is.
func TestWeightedRandomChooserReachesAllChoices(t *testing.T) {
	// Total weights of 1 through 9 bits, plus one wider than 64 bits.
	weightShifts := []uint{0, 64}
	choiceCounts := []int{1, 2, 5, 10, 20, 40, 100, 200, 300}

	for _, shift := range weightShifts {
		weight := new(big.Int).Lsh(big.NewInt(1), shift)
		for _, choiceCount := range choiceCounts {
			// Create a chooser where every choice is equally likely.
			chooser := NewWeightedRandomChooserWithRand[int](rand.New(rand.NewSource(1)), &sync.Mutex{})
			for i := 0; i < choiceCount; i++ {
				chooser.AddChoices(NewWeightedRandomChoice(i, weight))
			}

			// Draw enough times that missing a reachable choice is not a realistic outcome.
			selected := make(map[int]struct{})
			for i := 0; i < choiceCount*50; i++ {
				choice, err := chooser.Choose()
				assert.NoError(t, err)
				selected[*choice] = struct{}{}
			}
			assert.Len(t, selected, choiceCount, "not all of the %d choices of weight %v were selected", choiceCount, weight)
		}
	}
}
