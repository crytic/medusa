package randomutils

import (
	"fmt"
	"math/big"
	"math/rand"
	"slices"
	"sync"
	"time"
)

// WeightedRandomChoice describes a weighted, randomly selectable object for use with a WeightedRandomChooser.
type WeightedRandomChoice[T any] struct {
	// Data describes the wrapped data that a WeightedRandomChooser should return when making a random WeightedRandomChoice selection.
	Data T

	// weight describes a value indicating the likelihood of this WeightedRandomChoice to appear in a random selection.
	// Its probability is calculated as current weight / all weights in a WeightedRandomChooser.
	weight *big.Int
}

// NewWeightedRandomChoice creates a WeightedRandomChoice with the given underlying data and weight to use when added to a WeightedRandomChooser.
func NewWeightedRandomChoice[T any](data T, weight *big.Int) *WeightedRandomChoice[T] {
	return &WeightedRandomChoice[T]{
		Data:   data,
		weight: new(big.Int).Set(weight),
	}
}

// WeightedRandomChooser takes a series of WeightedRandomChoice objects which wrap underlying data, and returns one
// of the weighted options randomly.
type WeightedRandomChooser[T any] struct {
	// Choices describes the weighted choices from which the chooser will randomly select.
	Choices []*WeightedRandomChoice[T]

	// totalWeight describes the sum of all weights in choices. This is stored here so it does not need to be
	// recomputed.
	totalWeight *big.Int

	// randomProvider offers a source of random data.
	randomProvider *rand.Rand
	// randomProviderLock is a lock to offer thread safety to the random number generator.
	randomProviderLock *sync.Mutex
}

// NewWeightedRandomChooser creates a WeightedRandomChooser with a new random provider and mutex lock.
func NewWeightedRandomChooser[T any]() *WeightedRandomChooser[T] {
	return NewWeightedRandomChooserWithRand[T](rand.New(rand.NewSource(time.Now().Unix())), &sync.Mutex{})
}

// NewWeightedRandomChooserWithRand creates a WeightedRandomChooser with the provided random provider and mutex lock to be acquired when using it.
func NewWeightedRandomChooserWithRand[T any](randomProvider *rand.Rand, randomProviderLock *sync.Mutex) *WeightedRandomChooser[T] {
	return &WeightedRandomChooser[T]{
		Choices:            make([]*WeightedRandomChoice[T], 0),
		randomProvider:     randomProvider,
		randomProviderLock: randomProviderLock,
		totalWeight:        big.NewInt(0),
	}
}

// ChoiceCount returns the count of choices added to this provider.
func (c *WeightedRandomChooser[T]) ChoiceCount() int {
	return len(c.Choices)
}

// AddChoices adds weighted choices to the WeightedRandomChooser, allowing for future random selection.
func (c *WeightedRandomChooser[T]) AddChoices(choices ...*WeightedRandomChoice[T]) {
	// Acquire our lock during the duration of this method.
	c.randomProviderLock.Lock()
	defer c.randomProviderLock.Unlock()

	// Loop for each choice to add to sum all weights
	for _, choice := range choices {
		c.totalWeight = new(big.Int).Add(c.totalWeight, choice.weight)
	}

	// Add to choices to our array
	c.Choices = append(c.Choices, choices...)
}

// RemoveChoices removes weighted choices from the WeightedRandomChooser.
// Choices to remove are indicated by the `indices` parameter.
// `indices` should be the same length as c.Choices; a true value represents that we want to remove this choice.
func (c *WeightedRandomChooser[T]) RemoveChoices(indices map[int]bool) {
	c.randomProviderLock.Lock()
	defer c.randomProviderLock.Unlock()

	// Work backwards so we don't mess up later indices when we remove one
	for i := len(c.Choices) - 1; i >= 0; i-- {
		if indices[i] {
			c.totalWeight = new(big.Int).Sub(c.totalWeight, c.Choices[i].weight)
			c.Choices = slices.Delete(c.Choices, i, i+1)
		}
	}
}

// Choose selects a random weighted item from the WeightedRandomChooser, or returns an error if one occurs.
func (c *WeightedRandomChooser[T]) Choose() (*T, error) {
	// If we have no choices or 0 total weight, return nil.
	if len(c.Choices) == 0 || c.totalWeight.Cmp(big.NewInt(0)) == 0 {
		return nil, fmt.Errorf("could not return a weighted random choice because no choices exist with non-zero weights")
	}

	// Acquire our lock during the duration of this method.
	c.randomProviderLock.Lock()
	defer c.randomProviderLock.Unlock()

	// Randomly select a position in [0, total weight), which will determine which item to return.
	var position big.Int
	var selectedWeightPosition *big.Int
	if c.totalWeight.IsInt64() && c.totalWeight.Sign() > 0 {
		selectedWeightPosition = position.SetInt64(c.randomProvider.Int63n(c.totalWeight.Int64()))
	} else {
		selectedWeightPosition = position.Rand(c.randomProvider, c.totalWeight)
	}

	// Loop for each item
	for _, choice := range c.Choices {
		// If our selected weight position is in range for this item, return it
		if selectedWeightPosition.Cmp(choice.weight) < 0 {
			return &choice.Data, nil
		}

		// Subtract the choice weight from the current position, and go to the next item to see if it's in range.
		selectedWeightPosition = new(big.Int).Sub(selectedWeightPosition, choice.weight)
	}

	return nil, fmt.Errorf("could not obtain a weighted random choice, selected position does not exist")
}
