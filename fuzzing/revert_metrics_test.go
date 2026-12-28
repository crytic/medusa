package fuzzing

import (
	"testing"

	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/fuzzing/contracts"
	"github.com/crytic/medusa/fuzzing/reverts"
	"github.com/stretchr/testify/require"
)

// TestUnresolvedRevertMetrics checks that anonymous calls do not produce a named method update.
func TestUnresolvedRevertMetrics(t *testing.T) {
	t.Parallel()
	metrics := &fuzzerWorkerMetrics{revertMetricsChan: make(chan reverts.RevertMetricsUpdate, 4)}
	element := &calls.CallSequenceElement{Call: &calls.CallMessage{}}
	metrics.updateRevertMetrics(element)
	element.Contract = contracts.NewContract("Example", "example.sol", nil, nil)
	metrics.updateRevertMetrics(element)
	element.Call.DataAbiValues = &calls.CallMessageDataAbiValues{}
	metrics.updateRevertMetrics(element)
	require.Empty(t, metrics.revertMetricsChan)
}
