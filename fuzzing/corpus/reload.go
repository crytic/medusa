package corpus

import (
	"context"
	"errors"
	"maps"
	"math/big"
	"slices"
	"strings"

	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/utils/randomutils"
)

// SequenceImporter indexes persisted mutation seeds and new discoveries by
// filename and original sequence hash. The corpus lock protects both maps.
type SequenceImporter struct {
	corpus   *Corpus
	campaign context.Context
	names    map[string]bool
	hashes   map[common.Hash]bool
}

// NewSequenceImporter enables live mutation seed imports. Call once after
// initialization, before workers can change nonces in the startup replay queue.
func (c *Corpus) NewSequenceImporter(campaign context.Context) (*SequenceImporter, error) {
	c.callSequencesLock.Lock()
	defer c.callSequencesLock.Unlock()
	if c.mutationTargetSequenceChooser == nil || c.importer != nil {
		return nil, errors.New("corpus is uninitialized or already has an importer")
	}
	i := &SequenceImporter{c, campaign, make(map[string]bool), make(map[common.Hash]bool)}
	for _, file := range c.callSequenceFiles.files {
		if slices.Contains(file.data, nil) {
			return nil, errors.New("nil call sequence element")
		}
		hash, err := file.data.Hash()
		if err != nil {
			return nil, err
		}
		i.remember(file.fileName, hash)
	}
	c.importer = i
	return i, nil
}

func (i *SequenceImporter) remember(name string, hash common.Hash) {
	i.names[strings.ToLower(name)] = true
	i.hashes[hash] = true
}

// Known reports whether a filename is already in the corpus, including unflushed discoveries.
func (i *SequenceImporter) Known(name string) bool {
	i.corpus.callSequencesLock.Lock()
	defer i.corpus.callSequencesLock.Unlock()
	return i.names[strings.ToLower(name)]
}

// Merge takes ownership of already persisted, validated, bound mutation seeds.
// It returns the number added and total known call sequence files, excluding
// test results. Neither startup replay nor recorded coverage changes.
func (i *SequenceImporter) Merge(ctx context.Context, seeds map[string]calls.CallSequence) (added, total int, err error) {
	// Hash outside the lock. Sort so duplicate seeds have a stable winner.
	names := slices.Sorted(maps.Keys(seeds))
	hashes := make([]common.Hash, len(names))
	for j, name := range names {
		hashes[j], err = seeds[name].Hash()
		if err != nil {
			return 0, 0, err
		}
	}

	c := i.corpus
	c.callSequencesLock.Lock()
	defer c.callSequencesLock.Unlock()
	if err := ctx.Err(); err != nil {
		return 0, 0, err
	}
	if err := i.campaign.Err(); err != nil {
		return 0, 0, err
	}

	// Recheck under the lock in case a worker discovered a matching sequence
	// during validation. Publish the entire batch to the chooser at once.
	choices := make([]*randomutils.WeightedRandomChoice[calls.CallSequence], 0, len(names))
	for j, name := range names {
		if i.names[strings.ToLower(name)] || i.hashes[hashes[j]] {
			continue
		}
		i.remember(name, hashes[j])
		seq := seeds[name]
		c.callSequenceFiles.files = append(c.callSequenceFiles.files, &corpusFile[calls.CallSequence]{
			fileName: name, data: seq, writtenToDisk: true,
		})
		choices = append(choices, randomutils.NewWeightedRandomChoice(seq, big.NewInt(1)))
	}
	c.mutationTargetSequenceChooser.AddChoices(choices...)
	return len(choices), len(c.callSequenceFiles.files), nil
}
