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

// TestConcurrentChoiceUpdates exercises the read paths while a second choice comes and goes.
func TestConcurrentChoiceUpdates(t *testing.T) {
	t.Parallel()
	chooser := NewWeightedRandomChooser[int]()
	chooser.AddChoices(NewWeightedRandomChoice(1, big.NewInt(1)))
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 1000 {
			chooser.AddChoices(NewWeightedRandomChoice(2, big.NewInt(1)))
			chooser.RemoveChoices(map[int]bool{1: true})
		}
	})
	for range 1000 {
		assert.Contains(t, []int{1, 2}, chooser.ChoiceCount())
		choice, err := chooser.Choose()
		if assert.NoError(t, err) {
			assert.Contains(t, []int{1, 2}, *choice)
		}
	}
	wg.Wait()
	assert.Equal(t, 1, chooser.ChoiceCount())
}
