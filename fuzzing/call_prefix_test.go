package fuzzing

import (
	"math/big"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crytic/medusa-geth/accounts/abi"
	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa-geth/core/tracing"
	"github.com/crytic/medusa/compilation/types"
	"github.com/crytic/medusa/fuzzing/config"
	"github.com/crytic/medusa/fuzzing/contracts"
	"github.com/crytic/medusa/fuzzing/corpus"
	"github.com/crytic/medusa/fuzzing/valuegeneration"
	"github.com/stretchr/testify/require"
)

func prefixGenerator(t *testing.T, dir string) *CallSequenceGenerator {
	t.Helper()
	cfg, err := config.GetDefaultProjectConfig("")
	require.NoError(t, err)
	cfg.Fuzzing.CallSequenceLength = 3
	f := &Fuzzer{
		ctx:          t.Context(),
		config:       *cfg,
		senders:      []common.Address{common.HexToAddress("0x10000")},
		baseValueSet: valuegeneration.NewValueSet(),
		Hooks: FuzzerHooks{
			NewCallSequenceGeneratorConfigFunc: defaultCallSequenceGeneratorConfigFunc,
			NewShrinkingValueMutatorFunc:       defaultShrinkingValueMutatorFunc,
		},
	}
	ch, err := f.createTestChain()
	require.NoError(t, err)
	t.Cleanup(ch.Close)
	f.corpus, err = corpus.NewCorpus(dir)
	require.NoError(t, err)
	require.NoError(t, f.corpus.Initialize(ch, nil))

	counter, err := abi.JSON(strings.NewReader(`[
		{"type":"function","name":"set","inputs":[{"type":"uint256"}]},
		{"type":"function","name":"mix","stateMutability":"payable","inputs":[{"type":"bytes"},{"type":"uint256[]"},{"type":"uint256"}]}
	]`))
	require.NoError(t, err)
	def := contracts.NewContract("Counter", "", &types.CompiledContract{Abi: counter}, nil)
	worker, err := newFuzzerWorker(f, 1, rand.New(rand.NewSource(42)))
	require.NoError(t, err)
	worker.chain = ch
	worker.stateChangingMethods = []contracts.DeployedContractMethod{
		{Address: common.HexToAddress("0x1234"), Contract: def, Method: counter.Methods["set"]},
	}
	// Keep generation deterministic across workers, independent of value-set map iteration.
	worker.sequenceGenerator.config.ValueGenerator = valuegeneration.NewRandomValueGenerator(&valuegeneration.RandomValueGeneratorConfig{}, worker.randomProvider)
	return worker.sequenceGenerator
}

func TestCallSequencePrefix(t *testing.T) {
	g := prefixGenerator(t, "")
	f := g.worker.fuzzer
	set := g.worker.stateChangingMethods[0]
	mix := set
	mix.Method = set.Contract.CompiledContract().Abi.Methods["mix"]
	plan := []CallTemplate{
		{Target: mix, Arguments: []any{[]byte{2}, []*big.Int{big.NewInt(3)}, nil}},
		{Target: set, Arguments: []any{big.NewInt(37)}},
	}
	active := plan
	f.Hooks.CallSequencePrefix = func(index int) []CallTemplate {
		require.Equal(t, 1, index)
		return active
	}
	fresh, err := g.InitializeNextSequence()
	require.NoError(t, err)
	require.True(t, fresh)
	require.Nil(t, g.baseSequence[2])

	first, err := g.PopSequenceElement()
	require.NoError(t, err)
	require.Equal(t, mix.Method.Sig, first.Call.DataAbiValues.Method.Sig)
	require.Equal(t, mix.Address, *first.Call.To)
	require.Equal(t, f.senders[0], first.Call.From)
	require.Equal(t, f.config.Fuzzing.TransactionGasLimit, first.Call.GasLimit)
	require.True(t, first.Call.SkipNonceChecks)
	require.True(t, first.Call.SkipFromEOACheck)
	decoded, err := mix.Method.Inputs.Unpack(first.Call.Data[4:])
	require.NoError(t, err)
	require.Equal(t, first.Call.DataAbiValues.InputValues, decoded)
	require.IsType(t, new(big.Int), decoded[2])
	first.Call.DataAbiValues.InputValues[0].([]byte)[0] = 9
	first.Call.DataAbiValues.InputValues[1].([]*big.Int)[0].SetInt64(10)
	require.Equal(t, []any{[]byte{2}, []*big.Int{big.NewInt(3)}, nil}, plan[0].Arguments)

	// Clearing the plan after the first call leaves this selection intact. The
	// second call must use the current nonce, even though it was prebuilt.
	active = nil
	g.worker.chain.State().SetNonce(f.senders[0], 11, tracing.NonceChangeUnspecified)
	second, err := g.PopSequenceElement()
	require.NoError(t, err)
	require.Equal(t, uint64(11), second.Call.Nonce)
	require.Equal(t, set.Method.Sig, second.Call.DataAbiValues.Method.Sig)
	require.Equal(t, []any{big.NewInt(37)}, second.Call.DataAbiValues.InputValues)
	tail, err := g.PopSequenceElement()
	require.NoError(t, err)
	require.Equal(t, set.Method.Sig, tail.Call.DataAbiValues.Method.Sig)
	end, err := g.PopSequenceElement()
	require.NoError(t, err)
	require.Nil(t, end)
	_, err = g.InitializeNextSequence()
	require.NoError(t, err)
	require.Nil(t, g.baseSequence[0])

	// A replacement worker in the same slot must use the campaign hook and fresh inputs.
	active = plan
	replacement, err := newFuzzerWorker(f, g.worker.workerIndex, g.worker.randomProvider)
	require.NoError(t, err)
	_, err = replacement.sequenceGenerator.InitializeNextSequence()
	require.NoError(t, err)
	values := replacement.sequenceGenerator.baseSequence[0].Call.DataAbiValues.InputValues
	require.Equal(t, plan[0].Arguments[:2], values[:2])
	require.NotSame(t, first.Call.DataAbiValues.InputValues[2], values[2])
}

func TestCallSequencePrefixInvalid(t *testing.T) {
	g := prefixGenerator(t, "")
	set := g.worker.stateChangingMethods[0]
	for _, prefix := range [][]CallTemplate{
		make([]CallTemplate, 4),
		{{Target: set, Arguments: []any{false, false}}},
		{{Target: set, Arguments: []any{false}}},
	} {
		g.worker.fuzzer.Hooks.CallSequencePrefix = func(int) []CallTemplate { return prefix }
		_, err := g.InitializeNextSequence()
		require.Error(t, err)
	}
}

func TestCallSequencePrefixStartupReplay(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "call_sequences"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "call_sequences", "seed.json"), []byte(`[{"call":{"nonce":17}}]`), 0o600))
	g := prefixGenerator(t, dir)
	invoked := false
	g.worker.fuzzer.Hooks.CallSequencePrefix = func(int) []CallTemplate {
		invoked = true
		return nil
	}
	fresh, err := g.InitializeNextSequence()
	require.NoError(t, err)
	require.False(t, fresh)
	require.False(t, invoked)
	require.Equal(t, uint64(17), g.baseSequence[0].Call.Nonce)
	fresh, err = g.InitializeNextSequence()
	require.NoError(t, err)
	require.True(t, fresh)
	require.True(t, invoked)
}

func TestCallSequencePrefixInactive(t *testing.T) {
	ordinary, inactive := prefixGenerator(t, ""), prefixGenerator(t, "")
	inactive.worker.fuzzer.Hooks.CallSequencePrefix = func(int) []CallTemplate { return nil }
	for _, g := range []*CallSequenceGenerator{ordinary, inactive} {
		_, err := g.InitializeNextSequence()
		require.NoError(t, err)
		for range g.baseSequence {
			_, err := g.PopSequenceElement()
			require.NoError(t, err)
		}
	}
	require.Equal(t, ordinary.baseSequence, inactive.baseSequence)
	require.Equal(t, ordinary.worker.randomProvider.Int63(), inactive.worker.randomProvider.Int63())
}
