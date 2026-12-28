package fuzzing

import (
	"errors"
	"fmt"

	"github.com/crytic/medusa/fuzzing/coverage"
)

// LiveCoverage analyzes cached sources against the campaign's aggregate coverage.
// Callers must finish the analysis between FuzzerStarting and FuzzerStopping,
// before final reporting relinks the compilation artifacts.
func (f *Fuzzer) LiveCoverage() (*coverage.SourceAnalysis, error) {
	if !f.config.Fuzzing.CoverageEnabled {
		return nil, errors.New("coverage is disabled for this campaign")
	}
	if f.corpus == nil {
		return nil, errors.New("coverage is unavailable before campaign setup")
	}
	// CacheSourceCode leaves a nil entry when a source file could not be read.
	for _, compilation := range f.compilations {
		for path, artifact := range compilation.SourcePathToArtifact {
			if compilation.SourceCode[path] == nil {
				return nil, fmt.Errorf("coverage unavailable for %q: source was not cached", path)
			}
			if artifact.Ast == nil {
				return nil, fmt.Errorf("coverage unavailable for %q: missing source AST", path)
			}
		}
	}
	return coverage.AnalyzeSourceCoverage(f.compilations, f.corpus.CoverageMaps(), f.config.Fuzzing.CoverageExclusions, f.logger)
}
