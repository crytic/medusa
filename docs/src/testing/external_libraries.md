# Using External Libraries

Medusa automatically discovers, deploys, and links Solidity external libraries. You do not need to list library contracts in [`fuzzing.targetContracts`](../project_configuration/fuzzing_config.md#targetcontracts), `predeployedContracts`, or [`chainConfig.genesisContractMappings`](../project_configuration/chain_config.md#genesiscontractmappings).

## Internal vs. External Libraries

In Solidity, libraries behave differently depending on function visibility:

- **Internal library functions** (`internal`) are inlined directly into the calling contract's bytecode by `solc` at compile time. They do not require separate deployment or linking.
- **External library functions** (`public` or `external`) are deployed as separate contracts on-chain and invoked via `DELEGATECALL`. The Solidity compiler emits placeholder patterns (`__$<34-hex-chars>$__`) in the dependent contract's bytecode, which must be replaced with the deployed library's address before deployment.

## Example

Suppose you have two external libraries—where `MathWrapper` depends on `MathLib`—and a target contract `TestContract` that calls `MathWrapper`:

```solidity
// SPDX-License-Identifier: MIT
pragma solidity ^0.8.20;

library MathLib {
    function add(uint256 a, uint256 b) public pure returns (uint256) {
        return a + b;
    }
}

library MathWrapper {
    function addOne(uint256 a) public pure returns (uint256) {
        return MathLib.add(a, 1);
    }
}

contract TestContract {
    function fuzz_addOne(uint256 a) public pure returns (bool) {
        assert(MathWrapper.addOne(a) > a);
        return true;
    }
}
```

In your `medusa.json`, only `TestContract` needs to be listed in `targetContracts`:

```json
{
  "fuzzing": {
    "targetContracts": ["TestContract"]
  }
}
```

When you run `medusa fuzz`, Medusa will:

1. Scan compiled init bytecode for Solidity library placeholders (`__$<hash>$__`).
2. Resolve each placeholder by computing `keccak256("<absolutePath>:<LibraryName>")[:34]` against all compiled libraries.
3. Build a dependency graph and topologically sort deployment order so `MathLib` is deployed before `MathWrapper`, and `MathWrapper` is deployed before `TestContract`.
4. Deploy every compiled library with a `0` ETH balance (unless overridden in `targetContracts` and `targetContractsBalances`).
5. Link the deployed library addresses into both the init bytecode and runtime bytecode of dependent contracts before deploying them and collecting coverage.

In execution traces, calls to external libraries appear as `[proxy call]` entries (for example, `[proxy call] TestContract -> MathWrapper.addOne(...)`).

## Edge Cases and Limitations

Keep the following edge cases in mind when working with external libraries:

- **Duplicate library names across files**: Medusa tracks library dependencies and deployed addresses by short library name (for example, `MathLib`) rather than the fully qualified path (`src/a/MathLib.sol:MathLib`). If two different files define libraries with the same name, they will collide and Medusa may link the wrong library. Give each external library a unique name.
- **Solidity `< 0.5.0` legacy placeholders**: Medusa only resolves and links Solidity `>= 0.5.0` keccak256-hashed placeholders (`__$<34-hex-chars>$__`). Legacy unhashed placeholders (`__LibraryName__`) emitted by Solidity `< 0.5.0` are not linked and will cause bytecode decoding to fail.
- **Libraries must be compiled in the project**: All external libraries referenced by your contracts must be present in the compilation artifacts produced by `solc` or `crytic-compile`. If a contract contains a placeholder for an uncompiled or external-only library address, Medusa cannot resolve it and bytecode decoding will fail.
- **Circular library dependencies**: If libraries form a circular dependency, topological sorting fails. Medusa logs a warning (`Could not get a deployment order`) and falls back to deploying only `targetContracts` without library linking.
- **Genesis state snapshots**: When using [`chainConfig.genesisStateFile`](../project_configuration/chain_config.md#genesisstatefile), libraries do not need to be listed in `genesisContractMappings` or `targetContracts`. If a library is mapped in `genesisContractMappings`, Medusa skips re-deploying it.
- **Init bytecode vs. runtime-only placeholders**: Medusa scans init bytecode (`Bin` / `Code`) for library placeholders. Standard `solc` output embeds runtime bytecode inside init bytecode, so this works automatically; however, custom bytecode where a placeholder appears only in runtime bytecode will not be detected.
