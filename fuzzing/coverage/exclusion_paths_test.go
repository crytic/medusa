package coverage

import (
	"testing"
)

// TestShouldExcludeFile checks path and pattern handling across platforms.
func TestShouldExcludeFile(t *testing.T) {
	testCases := []struct {
		name     string
		filePath string
		patterns []string
		expected bool
	}{
		{
			name:     "forge standard library source",
			filePath: "lib/forge-std/src/Vm.sol",
			patterns: []string{"lib/forge-std/**"},
			expected: true,
		},
		{
			name:     "windows path with the default pattern",
			filePath: `lib\forge-std\src\Vm.sol`,
			patterns: []string{"lib/forge-std/**"},
			expected: true,
		},
		{
			name:     "windows pattern with slash path",
			filePath: "lib/forge-std/src/Vm.sol",
			patterns: []string{`lib\forge-std\**`},
			expected: true,
		},
		{
			name:     "unrelated dependency",
			filePath: "lib/openzeppelin-contracts/contracts/token/ERC20/ERC20.sol",
			patterns: []string{"lib/forge-std/**"},
			expected: false,
		},
		{
			name:     "similarly named dependency",
			filePath: "lib/forge-stdlib/src/Vm.sol",
			patterns: []string{"lib/forge-std/**"},
			expected: false,
		},
		{
			name:     "escaped brackets in slash-style glob",
			filePath: "src/Token[1].sol", patterns: []string{`src/Token\[1\].sol`}, expected: true,
		},
		{
			name:     "escaped question mark is not a path separator",
			filePath: "src/Token/A.sol", patterns: []string{`src/Token\?.sol`}, expected: false,
		},
		{
			name:     "escaped wildcard in plain filename",
			filePath: "Token*.sol", patterns: []string{`Token\*.sol`}, expected: true,
		},
		{
			name:     "no exclusions",
			filePath: "lib/forge-std/src/Vm.sol",
			patterns: []string{},
			expected: false,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			if actual := shouldExcludeFile(testCase.filePath, testCase.patterns); actual != testCase.expected {
				t.Fatalf(
					"shouldExcludeFile(%q, %v) = %t, expected %t",
					testCase.filePath,
					testCase.patterns,
					actual,
					testCase.expected,
				)
			}
		})
	}
}
