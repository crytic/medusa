package fuzzing

import (
	"encoding/json"
	"errors"
	"math"
	"math/big"
	"strings"
	"testing"

	"github.com/crytic/medusa-geth/accounts/abi"
	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/fuzzing/config"
	"github.com/crytic/medusa/fuzzing/executiontracer"
	"github.com/stretchr/testify/require"
)

func TestExecuteSequence(t *testing.T) {
	for _, withCoverage := range []bool{false, true} {
		runFuzzerTest(t, &fuzzerSolcFileTest{
			filePath: "testdata/contracts/chain/sequence_preview.sol",
			configUpdates: func(cfg *config.ProjectConfig) {
				cfg.Fuzzing.TargetContracts = []string{"Preview"}
				cfg.Fuzzing.CoverageEnabled = withCoverage
				cfg.Slither.UseSlither = false
			},
			method: func(fc *fuzzerTestContext) {
				t, f := fc.t, fc.fuzzer
				_, err := f.ExecuteSequence(nil)
				require.ErrorIs(t, err, ErrNoCampaignRunning)
				stop := errors.New("finished preview")
				f.Events.FuzzerStarting.Subscribe(func(FuzzerStartingEvent) error {
					targets, err := f.DeployedContracts()
					require.NoError(t, err)
					require.Len(t, targets, 1)
					input := []CallInput{
						{Contract: "Preview", Method: "add(uint8)", Arguments: []any{"010"}, Value: "0x2"},
						{Contract: targets[0].Address, Method: "total"},
						{Contract: "Preview", Method: "readPair", Arguments: []any{map[string]any{
							"target": "DeployedContract:Preview", "offsets": []any{float64(-128), json.Number("127")},
						}}},
						{Contract: "Preview", Method: "timestamp"},
						{Contract: "Preview", Method: "timestamp", BlockTimestampDelay: 27},
					}
					// A transaction subscriber can inspect deployments during a preview.
					pinned, err := f.acquireSession()
					require.NoError(t, err)
					_, err = f.DeployedContracts()
					pinned.active.Done()
					require.NoError(t, err)

					before := f.corpus.LastCoverageIncrease()
					preview, err := f.ExecuteSequence(input)
					require.NoError(t, err)
					require.Len(t, preview.Calls, len(input))
					require.Len(t, preview.NewCoverage, len(input))
					require.Equal(t, withCoverage, preview.NewCoverage[0])
					for _, item := range preview.Calls {
						require.NotNil(t, item.Trace)
						require.Equal(t, executiontracer.TraceCallStatusSuccess, item.Trace.Status)
						require.Equal(t, f.senders[0], item.Trace.From)
					}
					read := func(i int) uint64 {
						return new(big.Int).SetBytes(preview.Calls[i].Trace.Output).Uint64()
					}
					require.Equal(t, uint64(12), read(0))
					require.Equal(t, read(0), read(1))
					require.Equal(t, uint64(1), read(2))
					require.Equal(t, uint64(27), read(4)-read(3))
					encoded, err := json.Marshal(preview.Calls)
					require.NoError(t, err)
					var sequence calls.CallSequence
					require.NoError(t, json.Unmarshal(encoded, &sequence))
					require.Equal(t, sequence[0].Call.Nonce+1, sequence[1].Call.Nonce)

					again, err := f.ExecuteSequence(input[:1])
					require.NoError(t, err)
					require.Equal(t, preview.Calls[0], again.Calls[0])
					require.Equal(t, withCoverage, again.NewCoverage[0])
					require.Equal(t, before, f.corpus.LastCoverageIncrease())
					count, tests := f.corpus.CallSequenceEntryCount()
					require.Zero(t, count+tests)

					for _, bad := range []CallInput{
						{Contract: "Missing", Method: "total"},
						{Contract: "Preview", Method: "add"},
						{Contract: "Preview", Method: "total", Value: "1"},
						{Contract: "Preview", Method: "total", Sender: "0x"},
						{Contract: "Preview", Method: "total", BlockTimestampDelay: math.MaxUint64},
						{Contract: "Preview", Method: "add(uint8)", Arguments: []any{256}},
						{Contract: "Preview", Method: "add(uint8)", Arguments: []any{float64(1.5)}},
						{Contract: "Preview", Method: "add(uint8)", Arguments: []any{float64(1 << 53)}},
					} {
						_, err = f.ExecuteSequence([]CallInput{input[0], bad})
						require.ErrorContains(t, err, "call 2")
					}
					_, err = f.ExecuteSequence(nil)
					require.Error(t, err)
					return stop
				})
				require.ErrorIs(t, f.Start(), stop)
				_, err = f.ExecuteSequence(nil)
				require.ErrorIs(t, err, ErrNoCampaignRunning)
			},
		})
	}
}

func TestSequenceInputs(t *testing.T) {
	session := new(sequenceSession)
	_, err := session.normalizeArgument(&abi.Type{T: abi.StringTy}, "a\xffb")
	require.ErrorContains(t, err, "UTF-8")
	var decoded CallInput
	require.ErrorContains(t, json.Unmarshal([]byte("{\"arguments\":[\"a\xffb\"]}"), &decoded), "UTF-8")
	require.NoError(t, json.Unmarshal([]byte(`{"arguments":["a\ufffdb"]}`), &decoded))
	require.Equal(t, []any{"a\ufffdb"}, decoded.Arguments)
	for _, text := range []string{"1.000000000000000001", "1e-400", "9007199254740990.75", "18446744073709551617"} {
		var input CallInput
		require.NoError(t, json.Unmarshal([]byte(`{"arguments":[`+text+`]}`), &input))
		require.Equal(t, json.Number(text), input.Arguments[0])
		got, err := session.normalizeArgument(&abi.Type{T: abi.UintTy, Size: 256}, input.Arguments[0])
		if text == "18446744073709551617" {
			require.NoError(t, err)
			require.Equal(t, text, got)
		} else {
			require.Error(t, err)
		}
	}

	for _, bad := range []string{"-1", "1.0", "0b10", "+2", "0x", "0x-1", "0x1" + strings.Repeat("0", 64)} {
		_, err := sequenceInteger(bad, 256, false)
		require.Error(t, err, bad)
	}
	for _, bad := range []string{"-129", "128", "0x80", "--1"} {
		_, err := sequenceInteger(bad, 8, true)
		require.Error(t, err, bad)
	}
	for _, bad := range []string{"0x", "0x0x1", "0xgg", strings.Repeat("f", 41)} {
		_, err := sequenceAddress(bad)
		require.Error(t, err, bad)
	}
}
