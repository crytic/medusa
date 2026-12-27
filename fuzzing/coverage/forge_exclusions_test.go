package coverage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crytic/medusa/fuzzing/config"
)

// TestFilterExcludedFiles verifies the report denominator and the opt-out.
func TestFilterExcludedFiles(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("could not obtain the working directory: %v", err)
	}

	forgeStdPath := filepath.Join(cwd, "lib", "forge-std", "src", "Vm.sol")
	protocolPath := filepath.Join(cwd, "src", "Protocol.sol")
	newSourceAnalysis := func() *SourceAnalysis {
		return &SourceAnalysis{
			Files: map[string]*SourceFileAnalysis{
				forgeStdPath: {
					Path:  forgeStdPath,
					Lines: []*SourceLineAnalysis{{}},
				},
				protocolPath: {
					Path:  protocolPath,
					Lines: []*SourceLineAnalysis{{}},
				},
			},
		}
	}

	t.Run("default removes forge standard library from reports", func(t *testing.T) {
		sourceAnalysis := newSourceAnalysis()
		cfg, err := config.GetDefaultProjectConfig("")
		if err != nil {
			t.Fatal(err)
		}
		sourceAnalysis.filterExcludedFiles(cfg.Fuzzing.CoverageExclusions)

		if _, exists := sourceAnalysis.Files[forgeStdPath]; exists {
			t.Fatalf("forge standard library source %q was not excluded", forgeStdPath)
		}
		if _, exists := sourceAnalysis.Files[protocolPath]; !exists {
			t.Fatalf("protocol source %q was unexpectedly excluded", protocolPath)
		}
		if sourceAnalysis.LineCount() != 1 {
			t.Fatalf("line count = %d, expected 1", sourceAnalysis.LineCount())
		}

		lcovReport := sourceAnalysis.GenerateLCOVReport()
		if strings.Contains(lcovReport, forgeStdPath) {
			t.Fatalf("LCOV report unexpectedly contains %q", forgeStdPath)
		}
		if !strings.Contains(lcovReport, protocolPath) {
			t.Fatalf("LCOV report does not contain %q", protocolPath)
		}
	})

	t.Run("empty exclusions retain forge standard library coverage", func(t *testing.T) {
		sourceAnalysis := newSourceAnalysis()
		sourceAnalysis.filterExcludedFiles([]string{})

		if _, exists := sourceAnalysis.Files[forgeStdPath]; !exists {
			t.Fatalf("forge standard library source %q was unexpectedly excluded", forgeStdPath)
		}
	})
}
