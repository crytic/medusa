package fuzzing

import (
	"math/big"
	"testing"

	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/fuzzing/config"
	"github.com/stretchr/testify/require"
)

func TestAddSequence(t *testing.T) {
	runFuzzerTest(t, &fuzzerSolcFileTest{
		filePath: "testdata/contracts/cheat_codes/vm/assume.sol",
		configUpdates: func(cfg *config.ProjectConfig) {
			cfg.Fuzzing.TargetContracts = []string{"TestContract"}
			cfg.Fuzzing.Workers = 1
			cfg.Fuzzing.TestLimit = 5
			cfg.Fuzzing.CallSequenceLength = 2
			cfg.Slither.UseSlither = false
		},
		method: func(fc *fuzzerTestContext) {
			t, f := fc.t, fc.fuzzer
			input := []CallInput{
				{Contract: "TestContract", Method: "step", Arguments: []any{true}},
				{Contract: "TestContract", Method: "step", Arguments: []any{true}},
			}
			_, err := f.AddSequence(input)
			require.ErrorIs(t, err, ErrNoCampaignRunning)
			f.Events.FuzzerStarting.Subscribe(func(FuzzerStartingEvent) error {
				rejected := []CallInput{input[0], {Contract: "TestContract", Method: "assumeFalse"}}
				_, err := f.AddSequence(rejected)
				require.ErrorContains(t, err, "vm.assume")
				count, _ := f.corpus.CallSequenceEntryCount()
				require.Zero(t, count)

				preview, err := f.ExecuteSequence(input)
				require.NoError(t, err)
				require.False(t, preview.AddedToCorpus)
				result, err := f.AddSequence(input)
				require.NoError(t, err)
				require.True(t, result.AddedToCorpus)
				require.Equal(t, preview.Calls, result.Calls)
				duplicate, err := f.AddSequence(input)
				require.NoError(t, err)
				require.False(t, duplicate.AddedToCorpus)
				count, _ = f.corpus.CallSequenceEntryCount()
				require.Equal(t, 1, count)
				// The queued copy must be independent of both inputs and output.
				input[0].Arguments[0] = false
				result.Calls[0].Call[0] = 0
				return nil
			})

			var replayed []uint64
			f.Hooks.CallSequenceTestFuncs = append(f.Hooks.CallSequenceTestFuncs, func(worker *FuzzerWorker, sequence calls.CallSequence) ([]ShrinkCallSequenceRequest, error) {
				if worker.sequenceGenerator.replayingExternal {
					last := sequence[len(sequence)-1].ChainReference.MessageResults()
					replayed = append(replayed, new(big.Int).SetBytes(last.ExecutionResult.ReturnData).Uint64())
				}
				if len(replayed) >= 2 || !worker.sequenceGenerator.replayingExternal {
					f.Stop()
				}
				return nil, nil
			})
			require.NoError(t, f.Start())
			require.Equal(t, []uint64{1, 2}, replayed)
			_, err = f.AddSequence(input)
			require.ErrorIs(t, err, ErrNoCampaignRunning)
		},
	})
}
