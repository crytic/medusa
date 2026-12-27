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
		{"\"1e23\"", ContractBalance{*new(big.Int).Exp(big.NewInt(10), big.NewInt(23), nil)}},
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

// TestFractionalWei checks that exponents do not round non-integral amounts into wei.
func TestFractionalWei(t *testing.T) {
	t.Parallel()
	var balance ContractBalance
	for _, input := range []string{`"1e-1"`, `"10.1E0"`, `"1e2147483647"`, `"1e-2147483648"`, `".+1e2"`, `".-0e3"`, `"1__0e2"`} {
		require.Error(t, json.Unmarshal([]byte(input), &balance), input)
	}
	require.NoError(t, json.Unmarshal([]byte(`"1.234567890123456789e18"`), &balance))
	require.Equal(t, "1234567890123456789", balance.String())
	require.NoError(t, json.Unmarshal([]byte(`"1_000e18"`), &balance))
	require.Equal(t, "1000000000000000000000", balance.String())
}
