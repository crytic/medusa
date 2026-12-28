package fuzzing

import (
	"errors"
	"maps"

	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa/chain"
	"github.com/crytic/medusa/events"
)

// FuzzerEvents defines event emitters for a Fuzzer.
type FuzzerEvents struct {
	// FuzzerStarting emits events when the Fuzzer has initialized state and is about to begin the main
	// execution loop for the fuzzing campaign.
	FuzzerStarting events.EventEmitter[FuzzerStartingEvent]

	// FuzzerStopping emits events when the Fuzzer is exiting its main fuzzing loop.
	FuzzerStopping events.EventEmitter[FuzzerStoppingEvent]

	// WorkerCreated emits events when the Fuzzer creates a new FuzzerWorker during the fuzzing campaign.
	WorkerCreated events.EventEmitter[FuzzerWorkerCreatedEvent]

	// WorkerDestroyed emits events when the Fuzzer destroys an existing FuzzerWorker during the fuzzing
	// campaign. This can occur even if a fuzzing campaign is not stopping, if a worker has reached resource limits.
	WorkerDestroyed events.EventEmitter[FuzzerWorkerDestroyedEvent]
}

// FuzzerStartingEvent describes an event where a fuzzing.Fuzzer has initialized all state variables and is about to
// begin spinning up instances of FuzzerWorker to start the fuzzing campaign.
type FuzzerStartingEvent struct {
	// Fuzzer represents the instance of the fuzzing.Fuzzer for which the event occurred.
	Fuzzer *Fuzzer

	baseTestChain *chain.TestChain
}

// StopRequested reports cancellation or timeout, which can precede the
// FuzzerStopping event while workers finish shrinking and the corpus flushes.
func (e FuzzerStartingEvent) StopRequested() bool {
	return e.Fuzzer != nil && e.Fuzzer.ctx != nil && e.Fuzzer.ctx.Err() != nil
}

// CloneChain replays the committed setup blocks into a private chain, as workers
// do. Callers must close the clone and finish using it before the campaign ends.
func (e FuzzerStartingEvent) CloneChain() (*chain.TestChain, error) {
	if e.baseTestChain == nil {
		return nil, errors.New("campaign setup chain is unavailable")
	}
	var created *chain.TestChain
	clone, err := e.baseTestChain.Clone(func(c *chain.TestChain) error {
		created = c
		return nil
	})
	// Clone returns nil if replay fails after creating the chain.
	if err != nil && created != nil {
		created.Close()
	}
	return clone, err
}

// DeployedContracts returns a copy of the addresses recorded by the standard
// chain setup. It excludes contracts already present in the genesis state.
func (e FuzzerStartingEvent) DeployedContracts() map[string]common.Address {
	if e.Fuzzer == nil {
		return nil
	}
	return maps.Clone(e.Fuzzer.deployedLibraries)
}

// FuzzerStoppingEvent describes an event where a fuzzing.Fuzzer is exiting the main fuzzing loop.
type FuzzerStoppingEvent struct {
	// Fuzzer represents the instance of the fuzzing.Fuzzer for which the event occurred.
	Fuzzer *Fuzzer

	// err describes a potential error returned by the fuzzer run.
	err error
}

// FuzzerWorkerCreatedEvent describes an event where a fuzzing.FuzzerWorker is created by a fuzzing.Fuzzer.
type FuzzerWorkerCreatedEvent struct {
	// Worker represents the instance of the fuzzing.FuzzerWorker for which the event occurred.
	Worker *FuzzerWorker
}

// FuzzerWorkerDestroyedEvent describes an event where a fuzzing.FuzzerWorker is destroyed by a fuzzing.Fuzzer.
type FuzzerWorkerDestroyedEvent struct {
	// Worker represents the instance of the fuzzing.FuzzerWorker for which the event occurred.
	Worker *FuzzerWorker
}
