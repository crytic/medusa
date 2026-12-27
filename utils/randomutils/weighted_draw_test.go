package randomutils

import (
	"math/big"
	"math/rand"
	"sync"
	"testing"
)

// BenchmarkWeightedDraw compares the common small-weight case to a multi-word total.
func BenchmarkWeightedDraw(b *testing.B) {
	b.Run("mutation weights", func(b *testing.B) {
		chooser := NewWeightedRandomChooserWithRand[int](rand.New(rand.NewSource(1)), &sync.Mutex{})
		for i, w := range []int64{800, 100, 200, 100, 80, 10, 20, 10} {
			chooser.AddChoices(NewWeightedRandomChoice(i, big.NewInt(w)))
		}
		for b.Loop() {
			if _, err := chooser.Choose(); err != nil {
				b.Fatal(err)
			}
		}
	})
	for _, shift := range []uint{0, 64} {
		weight := new(big.Int).Lsh(big.NewInt(1), shift)
		b.Run(weight.String(), func(b *testing.B) {
			chooser := NewWeightedRandomChooserWithRand[int](rand.New(rand.NewSource(1)), &sync.Mutex{})
			chooser.AddChoices(NewWeightedRandomChoice(1, weight))
			for b.Loop() {
				if _, err := chooser.Choose(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
