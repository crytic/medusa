package fuzzing

import "maps"

// FinishedTestCases returns a shallow copy of the reports keyed by test ID.
// During a campaign, use the built-in test pointers only for identity checks.
// Their fields may still be changing.
func (f *Fuzzer) FinishedTestCases() map[string]TestCase {
	f.testCasesLock.Lock()
	defer f.testCasesLock.Unlock()
	return maps.Clone(f.testCasesFinished)
}

// BranchesHit counts unique coverage markers during a campaign. It returns zero
// when coverage is disabled, even if corpus initialization recorded setup hits.
func (f *Fuzzer) BranchesHit() uint64 {
	if !f.config.Fuzzing.CoverageEnabled || f.corpus == nil {
		return 0
	}
	return f.corpus.CoverageMaps().BranchesHit()
}
