package fuzzing

import (
	"errors"
	"testing"

	"github.com/crytic/medusa/fuzzing/config"
	"github.com/stretchr/testify/assert"
)

// TestWorkerChainSubscriberError checks the error returned by the campaign to its caller.
func TestWorkerChainSubscriberError(t *testing.T) {
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/optimizations/optimize.sol",
		configUpdates: func(cfg *config.ProjectConfig) {
			cfg.Fuzzing.TargetContracts = []string{"TestContract"}
			cfg.Fuzzing.Workers = 1
			cfg.Fuzzing.TestLimit = 1
			cfg.Slither.UseSlither = false
		},
		method: func(f *fuzzerTestContext) {
			rejected := errors.New("chain rejected")
			f.fuzzer.Events.WorkerCreated.Subscribe(func(event FuzzerWorkerCreatedEvent) error {
				event.Worker.Events.FuzzerWorkerChainCreated.Subscribe(func(FuzzerWorkerChainCreatedEvent) error { return rejected })
				return nil
			})
			assert.ErrorIs(f.t, f.fuzzer.Start(), rejected)
		},
	})
}
