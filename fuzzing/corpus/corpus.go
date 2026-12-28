package corpus

import (
	"encoding/json"
	"math/rand"

	"bytes"
	"context"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/crytic/medusa-geth/accounts/abi"
	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa-geth/crypto"
	"github.com/crytic/medusa/chain"
	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/fuzzing/contracts"
	"github.com/crytic/medusa/fuzzing/coverage"
	"github.com/crytic/medusa/logging"
	"github.com/crytic/medusa/utils"
	"github.com/crytic/medusa/utils/randomutils"
	"github.com/google/uuid"
)

// Corpus describes an archive of fuzzer-generated artifacts used to further fuzzing efforts. These artifacts are
// reusable across fuzzer runs. Changes to the fuzzer/chain configuration or definitions within smart contracts
// may create incompatibilities with corpus items.
type Corpus struct {
	// storageDirectory describes the directory to save corpus callSequenceFiles within.
	storageDirectory string

	// coverageMaps describes the total code coverage known to be achieved across all corpus call sequences.
	coverageMaps *coverage.CoverageMaps

	// runtimeBytecodeResolver is shared by corpus initialization and pruning tracers.
	runtimeBytecodeResolver *coverage.RuntimeBytecodeResolver

	// callSequenceFiles represents a corpus directory with files that should be used for mutations.
	callSequenceFiles *corpusDirectory[calls.CallSequence]

	// testResultSequenceFiles represents a corpus directory with files which describe call sequences that were flagged
	// to be saved by a test case provider. These are not used in mutations.
	testResultSequenceFiles *corpusDirectory[calls.CallSequence]

	// unexecutedCallSequences defines the callSequences which have not yet been executed by the fuzzer. As each item
	// is selected for execution by the fuzzer on startup, it is removed. This way, all call sequences loaded from disk
	// are executed to check for test failures.
	unexecutedCallSequences []calls.CallSequence

	// unexecutedCallSequenceCount mirrors len(unexecutedCallSequences), so workers can check whether any are left
	// without taking callSequencesLock.
	unexecutedCallSequenceCount atomic.Int64

	// remainingTestResults counts the saved failures at the front of the replay queue.
	// Access it under callSequencesLock alongside the queue.
	remainingTestResults int

	// queuedExternal counts live submissions at the tail of the queue under callSequencesLock.
	queuedExternal int

	// mutationTargetSequenceChooser is a provider that allows for weighted random selection of callSequences. If a
	// call sequence was not found to be compatible with this run, it is not added to the chooser.
	mutationTargetSequenceChooser *randomutils.WeightedRandomChooser[calls.CallSequence]

	// callSequencesLock provides thread synchronization to prevent concurrent access errors into
	// callSequences.
	callSequencesLock sync.Mutex

	// validCallSequences tracks how many call sequences in the corpus are valid when the corpus is re-run.
	validCallSequences atomic.Uint64

	// lastCoverageIncrease stores the most recent coverage increase as Unix nanoseconds.
	lastCoverageIncrease atomic.Int64

	// logger describes the Corpus's log object that can be used to log important events
	logger *logging.Logger
}

// NewCorpus initializes a new Corpus object, reading artifacts from the provided directory and preparing in-memory
// state required for fuzzing. If the directory refers to an empty path, artifacts will not be persistently stored.
func NewCorpus(corpusDirectory string) (*Corpus, error) {
	var err error
	corpus := &Corpus{
		storageDirectory:        corpusDirectory,
		coverageMaps:            coverage.NewCoverageMaps(),
		callSequenceFiles:       newCorpusDirectory[calls.CallSequence](""),
		testResultSequenceFiles: newCorpusDirectory[calls.CallSequence](""),
		unexecutedCallSequences: make([]calls.CallSequence, 0),
		logger:                  logging.GlobalLogger.NewSubLogger("module", "corpus"),
	}

	// If we have a corpus directory set, parse our call sequences.
	if corpus.storageDirectory != "" {
		// Migrate the legacy corpus structure
		// Note that it is important to call this first since we want to move all the call sequence files before reading
		// them into the corpus
		err = corpus.migrateLegacyCorpus()
		if err != nil {
			return nil, err
		}

		// Read call sequences.
		corpus.callSequenceFiles.path = filepath.Join(corpus.storageDirectory, "call_sequences")
		err = corpus.callSequenceFiles.readFiles("*.json")
		if err != nil {
			return nil, err
		}

		// Read test case provider related call sequences (test failures, etc).
		corpus.testResultSequenceFiles.path = filepath.Join(corpus.storageDirectory, "test_results")
		err = corpus.testResultSequenceFiles.readFiles("*.json")
		if err != nil {
			return nil, err
		}
	}

	return corpus, nil
}

// migrateLegacyCorpus is used to read in the legacy corpus standard where call sequences were stored in two separate
// directories (mutable/immutable).
func (c *Corpus) migrateLegacyCorpus() error {
	// Check to see if the mutable and/or the immutable directories exist
	callSequencePath := filepath.Join(c.storageDirectory, "call_sequences")
	mutablePath := filepath.Join(c.storageDirectory, "call_sequences", "mutable")
	immutablePath := filepath.Join(c.storageDirectory, "call_sequences", "immutable")

	// Only return an error if the error is something other than "filepath does not exist"
	mutableDirInfo, err := os.Stat(mutablePath)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	immutableDirInfo, err := os.Stat(immutablePath)
	if err != nil && !os.IsNotExist(err) {
		return err
	}

	// Return early if these directories do not exist
	if mutableDirInfo == nil && immutableDirInfo == nil {
		return nil
	}

	// Now, we need to notify the user that we have detected a legacy structure
	c.logger.Info("Migrating legacy corpus")

	// If the mutable directory exists, read in all the files and add them to the call sequence files
	if mutableDirInfo != nil {
		// Discover all corpus files in the given directory.
		filePaths, err := filepath.Glob(filepath.Join(mutablePath, "*.json"))
		if err != nil {
			return err
		}

		// Move each file from the mutable directory to the parent call_sequences directory
		for _, filePath := range filePaths {
			err = utils.MoveFile(filePath, filepath.Join(callSequencePath, filepath.Base(filePath)))
			if err != nil {
				return err
			}
		}

		// Delete the mutable directory
		err = utils.DeleteDirectory(mutablePath)
		if err != nil {
			return err
		}
	}

	// If the immutable directory exists, read in all the files and add them to the call sequence files
	if immutableDirInfo != nil {
		// Discover all corpus files in the given directory.
		filePaths, err := filepath.Glob(filepath.Join(immutablePath, "*.json"))
		if err != nil {
			return err
		}

		// Move each file from the immutable directory to the parent call_sequences directory
		for _, filePath := range filePaths {
			err = utils.MoveFile(filePath, filepath.Join(callSequencePath, filepath.Base(filePath)))
			if err != nil {
				return err
			}
		}

		// Delete the immutable directory
		err = utils.DeleteDirectory(immutablePath)
		if err != nil {
			return err
		}
	}

	return nil
}

// Initialize initializes the in-memory corpus state but does not actually replay any of the sequences stored in the corpus.
// It seeds coverage information from the post-setup chain while enqueueing all persisted sequences for execution. The fuzzer workers
// will concurrently execute all the sequences stored in the corpus before actually starting the fuzzing campaign.
func (c *Corpus) Initialize(baseTestChain *chain.TestChain, contractDefinitions contracts.Contracts) error {
	return c.InitializeWithRuntimeBytecodeResolver(baseTestChain, contractDefinitions, nil)
}

// InitializeWithRuntimeBytecodeResolver initializes the corpus using the same
// resolver as the campaign workers. A nil resolver is rebuilt from the current
// definitions on every call, even when this corpus was initialized before.
func (c *Corpus) InitializeWithRuntimeBytecodeResolver(baseTestChain *chain.TestChain, contractDefinitions contracts.Contracts, resolver *coverage.RuntimeBytecodeResolver) error {
	// Acquire our call sequences lock during the duration of this method.
	c.callSequencesLock.Lock()
	defer c.callSequencesLock.Unlock()

	// Initialize our call sequence structures.
	c.mutationTargetSequenceChooser = randomutils.NewWeightedRandomChooser[calls.CallSequence]()
	c.unexecutedCallSequences = make([]calls.CallSequence, 0)
	c.unexecutedCallSequenceCount.Store(0)

	// Create a coverage tracer to track coverage across all blocks.
	c.coverageMaps = coverage.NewCoverageMaps()
	if resolver == nil {
		var err error
		resolver, err = coverage.NewRuntimeBytecodeResolver(contractDefinitions)
		if err != nil {
			return fmt.Errorf("could not create immutable-aware coverage resolver: %w", err)
		}
	}
	c.runtimeBytecodeResolver = resolver
	coverageTracer := coverage.NewCoverageTracerWithRuntimeBytecodeResolver(resolver)

	// Create our structure and event listeners to track deployed contracts
	deployedContracts := make(map[common.Address]*contracts.Contract, 0)

	// Clone our test chain, adding listeners for contract deployment events from genesis.
	testChain, err := baseTestChain.Clone(func(newChain *chain.TestChain) error {
		// After genesis, prior to adding other blocks, we attach our coverage tracer
		newChain.AddTracer(coverageTracer.NativeTracer(), true, false)

		// We also track any contract deployments, so we can resolve contract/method definitions for corpus call
		// sequences.
		newChain.Events.ContractDeploymentAddedEventEmitter.Subscribe(func(event chain.ContractDeploymentsAddedEvent) error {
			if contractDefinitions != nil {
				matchedContract := contractDefinitions.MatchBytecode(event.Contract.InitBytecode, event.Contract.RuntimeBytecode)
				if matchedContract != nil {
					deployedContracts[event.Contract.Address] = matchedContract
				}
			}
			return nil
		})
		newChain.Events.ContractDeploymentRemovedEventEmitter.Subscribe(func(event chain.ContractDeploymentsRemovedEvent) error {
			delete(deployedContracts, event.Contract.Address)
			return nil
		})
		return nil
	})
	if err != nil {
		return fmt.Errorf("failed to initialize coverage maps, base test chain cloning encountered error: %v", err)
	}
	defer testChain.Close()

	// Freeze a set of deployedContracts's keys so that we have a set of addresses present in baseTestChain.
	// Feed this set to the coverage tracer.
	initialContractsSet := make(map[common.Address]struct{}, len(deployedContracts))
	for addr := range deployedContracts {
		initialContractsSet[addr] = struct{}{}
	}
	coverageTracer.SetInitialContractsSet(&initialContractsSet)

	// Set our coverage maps to those collected when replaying all blocks when cloning.
	c.coverageMaps = coverage.NewCoverageMaps()
	for _, block := range testChain.CommittedBlocks() {
		for _, messageResults := range block.MessageResults {
			// Grab the coverage maps
			covMaps := coverage.GetCoverageTracerResults(messageResults)

			// Memory optimization: Remove the coverage maps from the message results
			coverage.RemoveCoverageTracerResults(messageResults)

			// Update the global coverage maps
			_, covErr := c.coverageMaps.Update(covMaps)
			if covErr != nil {
				return covErr
			}
		}
	}

	// Add all test results and call sequences to the unexecuted call sequences list
	totalSequences := len(c.callSequenceFiles.files) + len(c.testResultSequenceFiles.files)
	c.unexecutedCallSequences = make([]calls.CallSequence, 0, totalSequences)
	c.remainingTestResults = len(c.testResultSequenceFiles.files)
	c.queuedExternal = 0
	for _, sequenceFileData := range c.testResultSequenceFiles.files {
		sequence, err := corpusOwnedCopy(sequenceFileData.data)
		if err != nil {
			return err
		}
		c.unexecutedCallSequences = append(c.unexecutedCallSequences, sequence)
	}
	for _, sequenceFileData := range c.callSequenceFiles.files {
		sequence, err := corpusOwnedCopy(sequenceFileData.data)
		if err != nil {
			return err
		}
		c.unexecutedCallSequences = append(c.unexecutedCallSequences, sequence)
	}

	c.unexecutedCallSequenceCount.Store(int64(len(c.unexecutedCallSequences)))

	// This value will increment as call sequences in the corpus are executed and marked as valid.
	c.validCallSequences.Store(0)
	c.lastCoverageIncrease.Store(0)

	return nil
}

// LastCoverageIncrease returns the time coverage last increased, or the zero time if it has not increased since the
// corpus was initialized.
func (c *Corpus) LastCoverageIncrease() time.Time {
	nanoseconds := c.lastCoverageIncrease.Load()
	if nanoseconds == 0 {
		return time.Time{}
	}
	return time.Unix(0, nanoseconds).UTC()
}

// CoverageMaps exposes coverage details for all call sequences known to the corpus.
func (c *Corpus) CoverageMaps() *coverage.CoverageMaps {
	return c.coverageMaps
}

// CallSequenceEntryCount returns the total number of call sequences that increased coverage and also any test results
// that led to a failure.
func (c *Corpus) CallSequenceEntryCount() (int, int) {
	return c.callSequenceFiles.count(), c.testResultSequenceFiles.count()
}

// InitializingCorpus returns true if the corpus is still initializing, false otherwise.
func (c *Corpus) InitializingCorpus() bool {
	return c.unexecutedCallSequenceCount.Load() > 0
}

// ActiveMutableSequenceCount returns the count of call sequences recorded in the corpus which have been validated
// after Corpus initialization and are ready for use in mutations.
func (c *Corpus) ActiveMutableSequenceCount() int {
	if c.mutationTargetSequenceChooser == nil {
		return 0
	}
	return c.mutationTargetSequenceChooser.ChoiceCount()
}

// RandomMutationTargetSequence returns a weighted random call sequence from the Corpus, or an error if one occurs.
func (c *Corpus) RandomMutationTargetSequence() (calls.CallSequence, error) {
	// If we didn't initialize a chooser, return an error
	if c.mutationTargetSequenceChooser == nil {
		return nil, fmt.Errorf("corpus could not return a random call sequence because the corpus was not initialized")
	}

	// Pick a random call sequence, then clone it before returning it, so the original is untainted.
	seq, err := c.mutationTargetSequenceChooser.Choose()
	if seq == nil || err != nil {
		return nil, err
	}
	return seq.Clone()
}

// corpusOwnedCopy returns a copy of the provided call sequence for the corpus to keep. The caller keeps using and
// changing its own sequence (e.g. shrinking rewrites its nonces), so the corpus must not share elements with it. The
// copy also drops execution results, which the corpus never reads and which would keep executed blocks in memory.
func corpusOwnedCopy(sequence calls.CallSequence) (calls.CallSequence, error) {
	clonedSequence, err := sequence.Clone()
	if err != nil {
		return nil, err
	}
	for _, element := range clonedSequence {
		element.ChainReference = nil
		element.ExecutionTrace = nil
	}
	return clonedSequence, nil
}

// addCallSequence adds a copy of a call sequence to the corpus in a given corpus directory.
// Returns an error, if one occurs.
func (c *Corpus) addCallSequence(sequenceFiles *corpusDirectory[calls.CallSequence], sequence calls.CallSequence, useInMutations bool, mutationChooserWeight *big.Int, flushImmediately bool) error {
	added, err := c.addCallSequenceLocked(sequenceFiles, sequence, useInMutations, mutationChooserWeight, nil)
	if err != nil || !added {
		return err
	}

	// Flush changes to disk if requested. This is done after unlocking, as flushing will lock on its own.
	if flushImmediately {
		return c.Flush()
	}
	return nil
}

// addCallSequenceLocked performs the part of addCallSequence which modifies the call sequence lists.
// Returns a boolean indicating whether the sequence was added (false if it was a duplicate), and an error if one occurs.
func (c *Corpus) addCallSequenceLocked(sequenceFiles *corpusDirectory[calls.CallSequence], sequence calls.CallSequence, useInMutations bool, mutationChooserWeight *big.Int, replay calls.CallSequence) (bool, error) {
	// Acquire a thread lock during modification of call sequence lists.
	c.callSequencesLock.Lock()
	defer c.callSequencesLock.Unlock()

	// Check if call sequence has been added before, if so, exit without any action.
	seqHash, err := sequence.Hash()
	if err != nil {
		return false, err
	}

	// Verify no existing corpus item hash this same hash.
	for _, existingSeq := range sequenceFiles.files {
		// Calculate the existing sequence hash
		existingSeqHash, err := existingSeq.data.Hash()
		if err != nil {
			return false, err
		}

		// Verify it is unique, if it is not, we quit immediately to avoid duplicate sequences being added.
		if bytes.Equal(existingSeqHash[:], seqHash[:]) {
			return false, nil
		}
	}

	// Keep our own copy of the sequence, so later changes by the caller do not affect the corpus.
	sequence, err = corpusOwnedCopy(sequence)
	if err != nil {
		return false, err
	}

	// Update our corpus directory with the new entry.
	fileName := fmt.Sprintf("%v-%v.json", time.Now().UnixNano(), uuid.New().String())
	err = sequenceFiles.addFile(fileName, sequence)
	if err != nil {
		return false, err
	}

	// If we want to use this sequence in mutations and initialized a chooser, add our call sequence item to it.
	if useInMutations && c.mutationTargetSequenceChooser != nil {
		if mutationChooserWeight == nil {
			mutationChooserWeight = big.NewInt(1)
		}
		c.mutationTargetSequenceChooser.AddChoices(randomutils.NewWeightedRandomChoice(sequence, mutationChooserWeight))
	}
	// Publish the worker copy together with the corpus entry, before a duplicate can be observed.
	if replay != nil {
		c.unexecutedCallSequences = append(c.unexecutedCallSequences, replay)
		c.queuedExternal++
		c.unexecutedCallSequenceCount.Store(int64(len(c.unexecutedCallSequences)))
	}
	return true, nil
}

// AddExternalCallSequence submits a fully populated sequence for worker replay. The worker checks the
// sequence before making it available for mutation. Duplicates return false. If flushing fails after
// insertion, this returns true with an error and the caller can retry Flush.
func (c *Corpus) AddExternalCallSequence(sequence calls.CallSequence) (bool, error) {
	// Store the same detached representation as a corpus loaded from disk. The worker resolves
	// its own copy against its deployed contracts and can modify that copy during replay.
	stored, replay, err := externalSequenceCopies(sequence)
	if err != nil {
		return false, err
	}
	added, err := c.addCallSequenceLocked(c.callSequenceFiles, stored, false, nil, replay)
	if err != nil || !added {
		return false, err
	}
	return true, c.Flush()
}

// externalSequenceCopies validates the submitted calls and produces independent copies
// for the corpus and the replay queue. Neither copy retains the caller's ABI pointers.
func externalSequenceCopies(sequence calls.CallSequence) (stored, replay calls.CallSequence, err error) {
	// geth ABI packing uses reflection and can panic for typed nil arguments.
	// Only recover while validating caller input, before acquiring the corpus lock.
	defer func() {
		if recovered := recover(); recovered != nil {
			stored, replay = nil, nil
			err = fmt.Errorf("invalid call sequence: %v", recovered)
		}
	}()
	if len(sequence) == 0 {
		return nil, nil, fmt.Errorf("cannot queue an empty sequence")
	}
	for i, element := range sequence {
		if element == nil || element.Call == nil {
			return nil, nil, fmt.Errorf("call %d is missing", i+1)
		}
		call := element.Call
		for _, value := range []*big.Int{call.Value, call.GasPrice, call.GasFeeCap, call.GasTipCap} {
			if value == nil || value.Sign() < 0 || value.BitLen() > 256 {
				return nil, nil, fmt.Errorf("call %d requires unsigned 256-bit value and gas fields", i+1)
			}
		}
		if call.DataAbiValues != nil {
			if call.To == nil {
				return nil, nil, fmt.Errorf("call %d cannot bind ABI values for contract creation", i+1)
			}
			method := call.DataAbiValues.Method
			if method == nil || method.Sig == "" || !bytes.Equal(method.ID, crypto.Keccak256([]byte(method.Sig))[:4]) {
				return nil, nil, fmt.Errorf("call %d requires a resolvable ABI method signature", i+1)
			}
			data, err := call.DataAbiValues.Pack()
			if err != nil {
				return nil, nil, fmt.Errorf("call %d: %w", i+1, err)
			}
			if !bytes.Equal(data, call.Data) {
				return nil, nil, fmt.Errorf("call %d has inconsistent ABI values and calldata", i+1)
			}
		}
	}

	data, err := json.Marshal(sequence)
	if err != nil {
		return nil, nil, err
	}
	if err := json.Unmarshal(data, &stored); err != nil {
		return nil, nil, err
	}
	if err := json.Unmarshal(data, &replay); err != nil {
		return nil, nil, err
	}

	// JSON can replace invalid UTF-8 in a Solidity string without reporting an error.
	// Resolve a temporary copy and check that replay will still pack the original bytes.
	for i, element := range sequence {
		if element.Call.DataAbiValues == nil {
			continue
		}
		method := element.Call.DataAbiValues.Method
		values := *replay[i].Call.DataAbiValues
		if err := values.Resolve(abi.ABI{Methods: map[string]abi.Method{method.Name: *method}}); err != nil {
			return nil, nil, fmt.Errorf("call %d: %w", i+1, err)
		}
		packed, err := values.Pack()
		if err != nil {
			return nil, nil, fmt.Errorf("call %d: %w", i+1, err)
		}
		if !bytes.Equal(packed, element.Call.Data) {
			return nil, nil, fmt.Errorf("call %d ABI values change during JSON serialization", i+1)
		}
	}
	return stored, replay, nil
}

// AddTestResultCallSequence adds a call sequence recorded to the corpus due to a test case provider flagging it to be
// recorded.
// Returns an error, if one occurs.
func (c *Corpus) AddTestResultCallSequence(callSequence calls.CallSequence, mutationChooserWeight *big.Int, flushImmediately bool) error {
	return c.addCallSequence(c.testResultSequenceFiles, callSequence, false, mutationChooserWeight, flushImmediately)
}

// checkSequenceCoverageAndUpdate checks if the most recent call executed in the provided call sequence achieved
// coverage the not already included in coverageMaps. If it did, coverageMaps is updated accordingly.
// Returns a boolean indicating whether any change happened, and an error if one occurs.
func checkSequenceCoverageAndUpdate(callSequence calls.CallSequence, coverageMaps *coverage.CoverageMaps) (bool, error) {
	// If we have coverage-guided fuzzing disabled or no calls in our sequence, there is nothing to do.
	if len(callSequence) == 0 {
		return false, nil
	}

	// Obtain our coverage maps for our last call.
	lastCall := callSequence[len(callSequence)-1]
	lastCallChainReference := lastCall.ChainReference
	lastMessageResult := lastCallChainReference.Block.MessageResults[lastCallChainReference.TransactionIndex]
	lastMessageCoverageMaps := coverage.GetCoverageTracerResults(lastMessageResult)

	// If we have none, because a coverage tracer wasn't attached when processing this call, we can stop.
	if lastMessageCoverageMaps == nil {
		return false, nil
	}

	// Memory optimization: Remove them from the results now that we obtained them, to free memory later.
	coverage.RemoveCoverageTracerResults(lastMessageResult)

	// Merge the coverage maps into our total coverage maps and check if we had an update.
	return coverageMaps.Update(lastMessageCoverageMaps)
}

// CheckSequenceCoverageAndUpdate checks if the most recent call executed in the provided call sequence achieved
// coverage the Corpus did not with any of its call sequences. If it did, the call sequence is added to the corpus
// and the Corpus coverage maps are updated accordingly.
// Returns an error if one occurs.
func (c *Corpus) CheckSequenceCoverageAndUpdate(callSequence calls.CallSequence, mutationChooserWeight *big.Int, flushImmediately bool) error {
	coverageUpdated, err := checkSequenceCoverageAndUpdate(callSequence, c.coverageMaps)
	if err != nil {
		return err
	}

	// If we had an increase in coverage, we save the sequence.
	if coverageUpdated {
		// Concurrent merges may finish in a different order. Never move the timestamp backwards.
		now := time.Now().UnixNano()
		for previous := c.lastCoverageIncrease.Load(); previous < now; previous = c.lastCoverageIncrease.Load() {
			if c.lastCoverageIncrease.CompareAndSwap(previous, now) {
				break
			}
		}

		// If we achieved new coverage, save this sequence for mutation purposes.
		err = c.addCallSequence(c.callSequenceFiles, callSequence, true, mutationChooserWeight, flushImmediately)
		if err != nil {
			return err
		}
	}
	return nil
}

// MarkCallSequenceForMutation records that a call sequence in the corpus has been successfully executed and can be used for mutations.
func (c *Corpus) MarkCallSequenceForMutation(sequence calls.CallSequence, mutationChooserWeight *big.Int) error {
	// If no weight is provided, set it to 1.
	if mutationChooserWeight == nil {
		mutationChooserWeight = big.NewInt(1)
	}

	// Keep our own copy of the sequence, so later changes by the caller do not affect the corpus.
	sequence, err := corpusOwnedCopy(sequence)
	if err != nil {
		return err
	}

	c.callSequencesLock.Lock()
	defer c.callSequencesLock.Unlock()

	// Add the sequence to the mutation chooser
	c.mutationTargetSequenceChooser.AddChoices(randomutils.NewWeightedRandomChoice(sequence, mutationChooserWeight))
	return nil
}

// IncrementValid increments the valid call sequences counter.
func (c *Corpus) IncrementValid() {
	c.validCallSequences.Add(1)
}

// ValidCallSequences returns the number of valid call sequences in the corpus.
// Note that this value is only accurate right after corpus initialization.
func (c *Corpus) ValidCallSequences() uint64 {
	return c.validCallSequences.Load()
}

// UnexecutedCallSequence returns the next saved sequence or nil when replay finishes.
func (c *Corpus) UnexecutedCallSequence() *calls.CallSequence {
	sequence, _ := c.NextReplay()
	return sequence
}

// ReplayOrigin distinguishes startup entries from live submissions.
type ReplayOrigin uint8

const (
	// ReplaySeed is an existing coverage seed.
	ReplaySeed ReplayOrigin = iota
	// ReplayTestResult is a previously recorded failure.
	ReplayTestResult
	// ReplayExternal is a sequence submitted during the current campaign.
	ReplayExternal
)

// NextReplay removes the next sequence and identifies its origin. The origin is meaningful only for a non-nil sequence.
func (c *Corpus) NextReplay() (*calls.CallSequence, ReplayOrigin) {
	// Prior to thread locking, if we have no un-executed call sequences, quit.
	// This is a speed optimization, as thread locking on a central component affects performance.
	if c.unexecutedCallSequenceCount.Load() == 0 {
		return nil, ReplaySeed
	}

	// Acquire a thread lock for the duration of this method.
	c.callSequencesLock.Lock()
	defer c.callSequencesLock.Unlock()

	// Check that we have an item now that the thread is locked. This must be performed again as an item could've
	// been removed between time of check (the prior exit condition) and time of use (thread locked operations).
	if len(c.unexecutedCallSequences) == 0 {
		return nil, ReplaySeed
	}

	// Otherwise obtain the first item and remove it from the slice.
	origin := ReplaySeed
	if c.remainingTestResults > 0 {
		c.remainingTestResults--
		origin = ReplayTestResult
	} else if len(c.unexecutedCallSequences) == c.queuedExternal {
		c.queuedExternal--
		origin = ReplayExternal
	}
	firstSequence := c.unexecutedCallSequences[0]
	c.unexecutedCallSequences[0] = nil // Release the popped copy before the worker attaches execution results.
	c.unexecutedCallSequences = c.unexecutedCallSequences[1:]
	c.unexecutedCallSequenceCount.Store(int64(len(c.unexecutedCallSequences)))

	// Return the first sequence
	return &firstSequence, origin
}

// Flush writes corpus changes to disk. Returns an error if one occurs.
func (c *Corpus) Flush() error {
	// If our corpus directory is empty, it indicates we do not want to write corpus artifacts to persistent storage.
	if c.storageDirectory == "" {
		return nil
	}

	// Lock while flushing the corpus items to avoid concurrent access issues.
	c.callSequencesLock.Lock()
	defer c.callSequencesLock.Unlock()

	// Write all coverage-increasing call sequences.
	err := c.callSequenceFiles.writeFiles()
	if err != nil {
		return err
	}

	// Write test case provider related call sequences (test failures, etc).
	err = c.testResultSequenceFiles.writeFiles()
	if err != nil {
		return err
	}

	return nil
}

// PruneSequences removes unnecessary entries from the corpus. It does this by:
//   - Initialize a blank coverage map tmpMap
//   - Grab all sequences in the corpus
//   - Randomize the order
//   - For each transaction, see whether it adds anything new to tmpMap.
//     If it does, add the new coverage and continue.
//     If it doesn't, remove it from the corpus.
//
// By doing this, we hope to find a smaller set of txn sequences that still preserves our current coverage.
// PruneSequences takes a chain.TestChain parameter used to run transactions.
// It returns an int indicating the number of sequences removed from the corpus, and an error if any occurred.
func (c *Corpus) PruneSequences(ctx context.Context, chain *chain.TestChain) (int, error) {
	if c.mutationTargetSequenceChooser == nil {
		return 0, nil
	}

	chainOriginalIndex := uint64(len(chain.CommittedBlocks()))
	tmpMap := coverage.NewCoverageMaps()

	c.callSequencesLock.Lock()
	seqs := make([]calls.CallSequence, len(c.mutationTargetSequenceChooser.Choices))
	for i, seq := range c.mutationTargetSequenceChooser.Choices {
		seqCloned, err := seq.Data.Clone()
		if err != nil {
			c.callSequencesLock.Unlock()
			return 0, err
		}
		seqs[i] = seqCloned
	}
	c.callSequencesLock.Unlock()
	// We don't need to lock during the next part as long as the ordering of Choices doesn't change.
	// New items could get added in the meantime, but older items won't be touched.

	toRemove := map[int]bool{}

	// Iterate seqs in a random order
	for _, i := range rand.Perm(len(seqs)) {
		if utils.CheckContextDone(ctx) {
			return 0, nil
		}

		seq := seqs[i]
		// Let the clone and its replayed blocks be collected after this iteration.
		seqs[i] = nil

		fetchElementFunc := func(currentIndex int) (*calls.CallSequenceElement, error) {
			if currentIndex >= len(seq) {
				return nil, nil
			}
			return seq[currentIndex], nil
		}

		// Never quit early
		executionCheckFunc := func(currentlyExecutedSequence calls.CallSequence) (bool, error) { return false, nil }

		seq, err := calls.ExecuteCallSequenceIteratively(chain, fetchElementFunc, executionCheckFunc)
		if err != nil {
			return 0, err
		}

		coverageUpdated, err := checkSequenceCoverageAndUpdate(seq, tmpMap)
		if err != nil {
			return 0, err
		}

		// Remove coverage data from all elements to prevent retention
		// via ChainReference.Block pointers until the next iteration.
		for _, elem := range seq {
			if elem.ChainReference == nil {
				continue
			}
			mr := elem.ChainReference.MessageResults()
			if mr != nil {
				coverage.RemoveCoverageTracerResults(mr)
			}
		}

		if !coverageUpdated {
			// No new coverage was added. We can remove this from the corpus.
			toRemove[i] = true
		}

		err = chain.RevertToBlockIndex(chainOriginalIndex)
		if err != nil {
			return 0, err
		}
	}

	c.mutationTargetSequenceChooser.RemoveChoices(toRemove)
	return len(toRemove), nil
}

// CleanInvalidSequencesResult contains the results of cleaning invalid sequences from the corpus.
type CleanInvalidSequencesResult struct {
	// TotalSequences is the total number of sequences in the corpus before cleaning.
	TotalSequences int
	// ValidSequences is the number of sequences that were successfully executed.
	ValidSequences int
	// InvalidSequences is the list of filenames that were invalid and removed (or would be removed
	// in dry-run mode).
	InvalidSequences []string
}

// CleanInvalidSequences validates each call sequence in the corpus by attempting to execute it on
// the provided test chain. Sequences that fail to execute (due to contract resolution failures,
// ABI mismatches, or execution errors) are considered invalid and removed from disk.
//
// The deployedContracts map should contain the contracts deployed on the test chain, mapping
// addresses to their contract definitions.
//
// Returns a CleanInvalidSequencesResult containing statistics about the cleaning operation, or an
// error if one occurs.
func (c *Corpus) CleanInvalidSequences(
	ctx context.Context,
	testChain *chain.TestChain,
	deployedContracts map[common.Address]*contracts.Contract,
) (*CleanInvalidSequencesResult, error) {
	result := &CleanInvalidSequencesResult{
		InvalidSequences: make([]string, 0),
	}

	// Get the chain's testing base index for reverting
	chainOriginalIndex := uint64(len(testChain.CommittedBlocks()))

	// Process call sequence files
	c.callSequencesLock.Lock()
	sequenceFiles := make([]*corpusFile[calls.CallSequence], len(c.callSequenceFiles.files))
	copy(sequenceFiles, c.callSequenceFiles.files)
	c.callSequencesLock.Unlock()

	result.TotalSequences = len(sequenceFiles)

	for _, seqFile := range sequenceFiles {
		if utils.CheckContextDone(ctx) {
			return result, nil
		}

		// Clone the sequence for validation
		seq, err := seqFile.data.Clone()
		if err != nil {
			result.InvalidSequences = append(result.InvalidSequences, seqFile.fileName)
			if _, removeErr := c.callSequenceFiles.removeFileFromDisk(seqFile.fileName); removeErr != nil {
				c.logger.Warn("Failed to remove invalid sequence file: ", seqFile.fileName, " error: ", removeErr)
			}
			continue
		}

		// Try to bind and execute each element in the sequence
		valid := true
		for i, element := range seq {
			// Skip contract creation calls or elements with nil Call
			if element.Call == nil || element.Call.To == nil {
				continue
			}

			// Try to resolve the contract
			contractDef, ok := deployedContracts[*element.Call.To]
			if !ok {
				valid = false
				break
			}
			element.Contract = contractDef

			// Try to resolve ABI values if present
			if abiValues := element.Call.DataAbiValues; abiValues != nil {
				if err := abiValues.Resolve(contractDef.CompiledContract().Abi); err != nil {
					valid = false
					break
				}
			}

			// Update the sequence with the bound element
			seq[i] = element
		}

		// If binding succeeded, try to execute the sequence
		if valid {
			fetchElementFunc := func(currentIndex int) (*calls.CallSequenceElement, error) {
				if currentIndex >= len(seq) {
					return nil, nil
				}
				return seq[currentIndex], nil
			}

			// Execute without checking results - we just want to know if it runs without error
			executionCheckFunc := func(_ calls.CallSequence) (bool, error) {
				return false, nil
			}

			_, execErr := calls.ExecuteCallSequenceIteratively(
				testChain,
				fetchElementFunc,
				executionCheckFunc,
			)
			if execErr != nil {
				valid = false
			}

			// Revert chain state
			if revertErr := testChain.RevertToBlockIndex(chainOriginalIndex); revertErr != nil {
				return result, fmt.Errorf("failed to revert chain state: %w", revertErr)
			}
		}

		if valid {
			result.ValidSequences++
		} else {
			result.InvalidSequences = append(result.InvalidSequences, seqFile.fileName)
			if _, removeErr := c.callSequenceFiles.removeFileFromDisk(seqFile.fileName); removeErr != nil {
				c.logger.Warn("Failed to remove invalid sequence file: ", seqFile.fileName, " error: ", removeErr)
			}
		}
	}

	return result, nil
}
