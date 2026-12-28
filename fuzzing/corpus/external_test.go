package corpus

import (
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/crytic/medusa-geth/accounts/abi"
	"github.com/crytic/medusa-geth/common"
	coreTypes "github.com/crytic/medusa-geth/core/types"
	"github.com/crytic/medusa/chain"
	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/stretchr/testify/require"
)

func TestExternalSequenceReplay(t *testing.T) {
	root := t.TempDir()
	c, err := NewCorpus(root)
	require.NoError(t, err)
	seq := getMockCallSequence(2)
	seq[0].Call.Nonce = 3
	seq[0].ChainReference = &calls.CallSequenceElementChainReference{}

	var wg sync.WaitGroup
	var accepted atomic.Int32
	for range 16 {
		wg.Go(func() {
			added, err := c.AddExternalCallSequence(seq)
			if err != nil {
				t.Error(err)
			}
			if added {
				accepted.Add(1)
			}
		})
	}
	wg.Wait()
	require.EqualValues(t, 1, accepted.Load())
	seq[0].Call.Nonce++
	queued, origin := c.NextReplay()
	require.NotNil(t, queued)
	require.Equal(t, ReplayExternal, origin)
	require.Nil(t, (*queued)[0].ChainReference)
	require.EqualValues(t, 3, (*queued)[0].Call.Nonce)
	(*queued)[0].Call.Nonce++
	require.EqualValues(t, 3, c.callSequenceFiles.files[0].data[0].Call.Nonce)
	require.Nil(t, c.UnexecutedCallSequence())
	require.False(t, c.InitializingCorpus())
	require.Zero(t, c.ActiveMutableSequenceCount())
	saved, err := NewCorpus(root)
	require.NoError(t, err)
	require.Len(t, saved.callSequenceFiles.files, 1)
	require.EqualValues(t, 3, saved.callSequenceFiles.files[0].data[0].Call.Nonce)
}

func TestExternalInvalidSequence(t *testing.T) {
	c, err := NewCorpus("")
	require.NoError(t, err)
	missingABI := getMockCallSequence(1)
	missingABI[0].Call.DataAbiValues = &calls.CallMessageDataAbiValues{}
	overflow := getMockCallSequence(1)
	overflow[0].Call.Value = new(big.Int).Lsh(big.NewInt(1), 256)
	for _, seq := range []calls.CallSequence{nil, {nil}, {{}}, {{Call: &calls.CallMessage{}}}, missingABI, overflow} {
		added, err := c.AddExternalCallSequence(seq)
		require.Error(t, err)
		require.False(t, added)
	}
	require.Empty(t, c.callSequenceFiles.files)
	require.Nil(t, c.UnexecutedCallSequence())
}

func TestExternalFlushFailure(t *testing.T) {
	c, err := NewCorpus(t.TempDir())
	require.NoError(t, err)
	c.callSequenceFiles.path = filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(c.callSequenceFiles.path, []byte("busy"), 0600))
	added, err := c.AddExternalCallSequence(getMockCallSequence(1))
	require.True(t, added)
	require.Error(t, err)
	require.NotNil(t, c.UnexecutedCallSequence())
	c.callSequenceFiles.path = t.TempDir()
	require.NoError(t, c.Flush())
}

func TestExternalABI(t *testing.T) {
	contract, err := abi.JSON(strings.NewReader(`[{"type":"function","name":"put","inputs":[{"type":"uint256"}]}]`))
	require.NoError(t, err)
	method := contract.Methods["put"]
	value := big.NewInt(42)
	values := &calls.CallMessageDataAbiValues{Method: &method, InputValues: []any{value}}
	to := common.Address{1}
	seq := calls.CallSequence{{Call: calls.NewCallMessageWithAbiValueData(common.Address{2}, &to, 0, new(big.Int), 100000, big.NewInt(1), new(big.Int), new(big.Int), values)}}
	root := t.TempDir()
	c, err := NewCorpus(root)
	require.NoError(t, err)
	seq[0].Call.To = nil
	_, err = c.AddExternalCallSequence(seq)
	require.Error(t, err)
	seq[0].Call.To = &to
	for _, invalid := range []string{"", "other()"} {
		method.Sig = invalid
		_, err = c.AddExternalCallSequence(seq)
		require.Error(t, err)
	}
	method.Sig = "put(uint256)"
	values.InputValues[0] = (*big.Int)(nil)
	_, err = c.AddExternalCallSequence(seq)
	require.Error(t, err)
	require.Empty(t, c.callSequenceFiles.files)
	values.InputValues[0] = value
	added, err := c.AddExternalCallSequence(seq)
	require.NoError(t, err)
	require.True(t, added)
	value.SetInt64(100)
	method.Sig = "other()"
	base, err := chain.NewTestChain(t.Context(), coreTypes.GenesisAlloc{}, nil)
	require.NoError(t, err)
	defer base.Close()
	check := func(c *Corpus, expect ReplayOrigin) {
		queued, origin := c.NextReplay()
		require.NotNil(t, queued)
		require.Equal(t, expect, origin)
		input := (*queued)[0].Call.DataAbiValues
		require.NoError(t, input.Resolve(contract))
		require.Equal(t, "put(uint256)", input.Method.Sig)
		require.Equal(t, big.NewInt(42), input.InputValues[0])
	}
	check(c, ReplayExternal)
	require.NoError(t, c.Initialize(base, nil))
	check(c, ReplaySeed)
	reloaded, err := NewCorpus(root)
	require.NoError(t, err)
	require.NoError(t, reloaded.Initialize(base, nil))
	check(reloaded, ReplaySeed)
}

func TestExternalABIStrings(t *testing.T) {
	contract, err := abi.JSON(strings.NewReader(`[{"type":"function","name":"put","inputs":[{"type":"string[]"}]}]`))
	require.NoError(t, err)
	method := contract.Methods["put"]
	c, err := NewCorpus("")
	require.NoError(t, err)
	submit := func(text string) (bool, error) {
		args := &calls.CallMessageDataAbiValues{Method: &method, InputValues: []any{[]string{text}}}
		call := calls.NewCallMessageWithAbiValueData(common.Address{2}, &common.Address{1}, 0, new(big.Int), 100000, big.NewInt(1), new(big.Int), new(big.Int), args)
		return c.AddExternalCallSequence(calls.CallSequence{{Call: call}})
	}
	added, err := submit("a\xffb")
	require.ErrorContains(t, err, "JSON serialization")
	require.False(t, added)
	require.Empty(t, c.callSequenceFiles.files)
	require.Nil(t, c.UnexecutedCallSequence())
	added, err = submit("a\x00b")
	require.NoError(t, err)
	require.True(t, added)
	queued, _ := c.NextReplay()
	require.NotNil(t, queued)
	call := (*queued)[0].Call
	require.NoError(t, call.DataAbiValues.Resolve(contract))
	packed, err := call.DataAbiValues.Pack()
	require.NoError(t, err)
	require.Equal(t, call.Data, packed)
}
