package config

import (
	"encoding/json"
	"math/big"
	"strings"
	"testing"

	"github.com/crytic/medusa-geth/params"
	"github.com/stretchr/testify/require"
)

// TestDeploymentBalanceLimits checks the conversion boundary for configured ETH values.
func TestDeploymentBalanceLimits(t *testing.T) {
	cfg, err := GetDefaultProjectConfig("")
	require.NoError(t, err)
	for _, tc := range []struct {
		name    string
		balance string
		valid   bool
	}{
		{"zero", `"0"`, true},
		{"maximum", `"0x` + strings.Repeat("f", 64) + `"`, true},
		{"overflow", `"0x1` + strings.Repeat("0", 64) + `"`, false},
		{"scientific overflow", `"1e80"`, false},
		{"negative", `"-1"`, false},
		{"null", `null`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, json.Unmarshal([]byte(`["1",`+tc.balance+`]`), &cfg.Fuzzing.TargetContractsBalances))
			if tc.valid {
				require.NoError(t, cfg.Validate())
			} else {
				require.ErrorContains(t, cfg.Validate(), "targetContractsBalances[1]")
			}
		})
	}
}

// TestTransactionGasLimit checks the total budget, which can exceed the execution cap.
func TestTransactionGasLimit(t *testing.T) {
	cfg, err := GetDefaultProjectConfig("")
	require.NoError(t, err)
	cfg.Fuzzing.TransactionGasLimit = params.MaxTxTotalGas
	require.NoError(t, cfg.Validate())
	cfg.Fuzzing.TransactionGasLimit++
	require.ErrorContains(t, cfg.Validate(), "transactionGasLimit")
}

// TestUnmarshalBalances will test the unmarshalling of a ContractBalance from a string
func TestUnmarshalBalances(t *testing.T) {
	// Create the list of test cases
	testCases := []struct {
		input           string
		expectedBalance ContractBalance
	}{
		{"\"\"", ContractBalance{*big.NewInt(0)}},
		{"\"1\"", ContractBalance{*big.NewInt(1)}},
		{"\"100\"", ContractBalance{*big.NewInt(100)}},
		{"\"0\"", ContractBalance{*big.NewInt(0)}},
		{"\"1e5\"", ContractBalance{*big.NewInt(100000)}},
		{"\"10E-1\"", ContractBalance{*big.NewInt(1)}},
		{"\"0x1337\"", ContractBalance{*big.NewInt(4919)}},
		{"\"0X10\"", ContractBalance{*big.NewInt(16)}},
	}

	// Iterate over the test cases and unmarshal the input string into a ContractBalance
	for _, tc := range testCases {
		var b ContractBalance
		if err := json.Unmarshal([]byte(tc.input), &b); err != nil {
			t.Errorf("Unmarshal(%q): unexpected error: %v", tc.input, err)
		}
		if b.Cmp(&tc.expectedBalance.Int) != 0 {
			t.Errorf("Unmarshal(%q) = %v, want %v", tc.input, b, tc.expectedBalance)
		}
	}
}

// TestMarshalBalances will test the marshalling of a ContractBalance to a string
func TestMarshalBalances(t *testing.T) {
	// Create the list of test cases
	testCases := []struct {
		input           ContractBalance
		expectedBalance string
	}{
		{ContractBalance{*big.NewInt(0)}, "\"0\""},
		{ContractBalance{*big.NewInt(1)}, "\"1\""},
		{ContractBalance{*big.NewInt(0).Mul(big.NewInt(1000000000000000000), big.NewInt(1000000000000000000))}, "\"1000000000000000000000000000000000000\""},
	}

	// Iterate over the test cases and marshal the ContractBalance to a string
	for _, tc := range testCases {
		out, err := json.Marshal(tc.input)
		if err != nil {
			t.Errorf("Marshal(%v): unexpected error: %v", tc.input, err)
		}
		if string(out) != tc.expectedBalance {
			t.Errorf("Marshal(%v) = %v, want %v", tc.input, out, tc.expectedBalance)
		}
	}
}

func TestMaxAssumeRejectsDefaultsAndExplicitZero(t *testing.T) {
	testCases := []struct {
		name     string
		input    string
		expected uint64
	}{
		{
			name:     "omitted value keeps the default",
			input:    `{"fuzzing":{}}`,
			expected: 65_536,
		},
		{
			name:     "explicit zero disables the limit",
			input:    `{"fuzzing":{"maxAssumeRejects":0}}`,
			expected: 0,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			projectConfig, err := GetDefaultProjectConfig("crytic-compile")
			if err != nil {
				t.Fatalf("could not create the default project config: %v", err)
			}
			if err := json.Unmarshal([]byte(testCase.input), projectConfig); err != nil {
				t.Fatalf("could not decode the project config: %v", err)
			}
			if projectConfig.Fuzzing.MaxAssumeRejects != testCase.expected {
				t.Fatalf(
					"maxAssumeRejects = %d, expected %d",
					projectConfig.Fuzzing.MaxAssumeRejects,
					testCase.expected,
				)
			}
		})
	}
}
