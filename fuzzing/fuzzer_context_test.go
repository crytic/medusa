package fuzzing

import (
	"context"
	"testing"

	"github.com/crytic/medusa/chain"
	"github.com/crytic/medusa/fuzzing/config"
	"github.com/crytic/medusa/fuzzing/executiontracer"
	"github.com/stretchr/testify/require"
)

// TestInterruptDuringSetup checks cancellation before FuzzerStarting is published.
func TestInterruptDuringSetup(t *testing.T) {
	for _, timeout := range []int{0, 60} {
		cfg, err := config.GetDefaultProjectConfig("")
		require.NoError(t, err)
		cfg.Fuzzing.Timeout = timeout
		f, err := NewFuzzer(*cfg)
		require.NoError(t, err)
		ctx, cancel := context.WithCancel(t.Context())
		f.Hooks.ChainSetupFunc = func(f *Fuzzer, testChain *chain.TestChain) (*executiontracer.ExecutionTrace, error) {
			defer testChain.Close()
			cancel()
			require.ErrorIs(t, f.ctx.Err(), context.Canceled)
			require.ErrorIs(t, f.emergencyCtx.Err(), context.Canceled)
			return nil, f.ctx.Err()
		}
		err = f.StartWithContext(ctx)
		cancel()
		require.ErrorIs(t, err, context.Canceled)
	}
}
