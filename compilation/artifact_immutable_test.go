package compilation

import (
	"slices"
	"testing"

	"github.com/crytic/medusa/compilation/types"
	"github.com/stretchr/testify/require"
)

func TestComputeArtifactHash_DifferentImmutableReferences(t *testing.T) {
	t.Parallel()

	compilations1 := createTestCompilations()
	compilations2 := createTestCompilations()
	contract := compilations2[0].SourcePathToArtifact["TestContract.sol"].Contracts["TestContract"]
	contract.RuntimeBytecode[1] = 0
	contract.RuntimeBytecodeImmutableReferences = []types.ImmutableReference{{Start: 1, Length: 1}}
	compilations2[0].SourcePathToArtifact["TestContract.sol"].Contracts["TestContract"] = contract

	contractWithoutReferences := compilations1[0].SourcePathToArtifact["TestContract.sol"].Contracts["TestContract"]
	contractWithoutReferences.RuntimeBytecode[1] = 0
	compilations1[0].SourcePathToArtifact["TestContract.sol"].Contracts["TestContract"] = contractWithoutReferences

	require.NotEqual(t, ComputeArtifactHash(compilations1), ComputeArtifactHash(compilations2))
}

func TestComputeArtifactHash_ImmutableOrder(t *testing.T) {
	record := types.CompiledContract{RuntimeBytecode: make([]byte, 7),
		RuntimeBytecodeImmutableReferences: []types.ImmutableReference{{Start: 1, Length: 2}, {Start: 4, Length: 1}},
	}
	original := runtimeCacheRecord(record)
	slices.Reverse(record.RuntimeBytecodeImmutableReferences)
	require.Equal(t, original, runtimeCacheRecord(record))
	record.RuntimeBytecodeImmutableReferences[0].Start++
	require.NotEqual(t, original, runtimeCacheRecord(record))
}
