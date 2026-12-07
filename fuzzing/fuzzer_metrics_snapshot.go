package fuzzing

import "math/big"

// FuzzerMetricsSnapshot is a read-only sample of a fuzzing campaign's metrics.
// The zero value contains zero counters and unavailable coverage.
type FuzzerMetricsSnapshot struct {
	callsTested        big.Int
	sequencesTested    big.Int
	gasUsed            big.Int
	workerStartupCount big.Int
	coverageMarkersHit uint64
	coverageAvailable  bool
}

// CallsTested returns an independent copy of the number of tested calls.
func (s FuzzerMetricsSnapshot) CallsTested() *big.Int {
	return new(big.Int).Set(&s.callsTested)
}

// SequencesTested returns an independent copy of the number of tested sequences.
func (s FuzzerMetricsSnapshot) SequencesTested() *big.Int {
	return new(big.Int).Set(&s.sequencesTested)
}

// GasUsed returns an independent copy of the total gas used by tested calls.
func (s FuzzerMetricsSnapshot) GasUsed() *big.Int {
	return new(big.Int).Set(&s.gasUsed)
}

// WorkerStartupCount returns an independent copy of the number of successful
// worker setups, including setups after resets.
func (s FuzzerMetricsSnapshot) WorkerStartupCount() *big.Int {
	return new(big.Int).Set(&s.workerStartupCount)
}

// CoverageMarkersHit returns the number of unique markers recorded in the
// campaign's coverage maps. Coverage is available once the corpus has been
// initialized with coverage enabled, even if the marker count is zero.
func (s FuzzerMetricsSnapshot) CoverageMarkersHit() (uint64, bool) {
	return s.coverageMarkersHit, s.coverageAvailable
}

// Metrics returns a detached snapshot of the current or most recent campaign.
// It is safe to call before, during, and after Start, including from hooks.
// During a campaign, worker totals and coverage may be sampled at different
// instants. A new Start resets the published campaign metrics during setup.
func (f *Fuzzer) Metrics() FuzzerMetricsSnapshot {
	f.metricsLock.RLock()
	metrics, coverageMaps := f.metrics, f.metricsCoverage
	f.metricsLock.RUnlock()

	var snapshot FuzzerMetricsSnapshot
	if metrics != nil {
		for i := range metrics.workerMetrics {
			worker := &metrics.workerMetrics[i]
			worker.mu.Lock()
			snapshot.callsTested.Add(&snapshot.callsTested, &worker.callsTested)
			snapshot.sequencesTested.Add(&snapshot.sequencesTested, &worker.sequencesTested)
			snapshot.gasUsed.Add(&snapshot.gasUsed, &worker.gasUsed)
			snapshot.workerStartupCount.Add(&snapshot.workerStartupCount, &worker.workerStartupCount)
			worker.mu.Unlock()
		}
	}
	if coverageMaps != nil {
		snapshot.coverageMarkersHit = coverageMaps.BranchesHit()
		snapshot.coverageAvailable = true
	}
	return snapshot
}
