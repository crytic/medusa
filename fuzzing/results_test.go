package fuzzing

import (
	"strconv"
	"sync"
	"testing"

	"github.com/crytic/medusa-geth/accounts/abi"
	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa/fuzzing/contracts"
	"github.com/crytic/medusa/fuzzing/corpus"
	"github.com/crytic/medusa/logging"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

func TestFinishedTestCases(t *testing.T) {
	t.Parallel()
	f := &Fuzzer{testCasesFinished: make(map[string]TestCase)}
	f.config.Fuzzing.Testing.StopOnFailedTest = true
	contract := contracts.NewContract("Example", "", nil, nil)

	var wg sync.WaitGroup
	for i := range 32 {
		wg.Go(func() {
			tc := &PropertyTestCase{
				targetContract: contract,
				targetMethod:   abi.Method{Sig: "property_" + strconv.Itoa(i) + "()"},
				status:         TestCaseStatusFailed,
			}
			f.ReportTestCaseFinished(tc)
			f.ReportTestCaseFinished(tc)
			// Mutating a snapshot must never affect this or another reporter.
			clear(f.FinishedTestCases())
		})
	}
	wg.Wait()
	require.Len(t, f.FinishedTestCases(), 32)
}

func TestFuzzerBranchesHit(t *testing.T) {
	prev := logging.GlobalLogger
	t.Cleanup(func() { logging.GlobalLogger = prev })
	logging.GlobalLogger = logging.NewLogger(zerolog.Disabled)
	c, err := corpus.NewCorpus("")
	require.NoError(t, err)
	f := &Fuzzer{corpus: c}

	// The same marker reached by two deployments of the same code counts once.
	for i := range 2 {
		_, err := c.CoverageMaps().UpdateAt(common.Address{byte(i)}, common.Hash{1}, 42)
		require.NoError(t, err)
	}
	require.Zero(t, f.BranchesHit(), "ignore setup hits when coverage is disabled")
	f.config.Fuzzing.CoverageEnabled = true
	require.Equal(t, uint64(1), f.BranchesHit())
}
