# Geth v1.17.10 integration

This companion change adapts Medusa to the v1.17.10 `medusa-geth` candidate.
It preserves Medusa's Prague EVM configuration and corpus JSON representation.
The new geth state APIs receive the active fork rules, transaction messages are
converted to `uint256` at the EVM boundary, and each EVM releases its stack arena.
Execution tracers receive the actual call state explicitly for log capture,
because geth's read-only tracer view no longer exposes the full state database.

## Coordinated activation

The `go.mod` requirement still names the previously published geth revision.
**This branch does not build against that old revision.** Compatibility testing
uses a temporary module replacement pointing at the generated candidate. No local
replacement belongs in the published `go.mod`.

1. Publish this companion branch so its exact commit is available to CI, without
   merging it into Medusa's default branch.
2. Set the `medusa-geth` automation's `medusa_sha` to that companion commit. Its
   compatibility job checks out this source and replaces the geth dependency with
   the exact candidate under review.
3. After the upstream merge and compatibility checks pass, publish the generated
   `github.com/crytic/medusa-geth` module on `eth-latest`.
4. Update this branch with `go get github.com/crytic/medusa-geth@<published-sha>`.
   Keep the security minimum requirements documented at the end of `go.mod`.
5. Run `nix build`, update `flake.nix`'s `vendorHash` from the reported value, and
   rerun the build. Nix validation is pending until this dependency update.
6. Require the ordinary Medusa Linux, macOS, and Windows checks before merging
   the companion branch.

## Local compatibility check

The candidate directory must declare `module github.com/crytic/medusa-geth` and
have all internal imports normalized to that path. The maintained source branch
in `medusa-geth` retains upstream's module path; its publication script generates
the consumer module used here.

From the Medusa checkout, using the same compiler and Solidity tools for the
baseline and candidate:

```bash
candidate=/absolute/path/to/generated/medusa-geth
validation_dir=$(mktemp -d)
cp go.mod "$validation_dir/candidate.mod"
cp go.sum "$validation_dir/candidate.sum"
go mod edit -modfile="$validation_dir/candidate.mod" \
  -replace="github.com/crytic/medusa-geth=$candidate"
go list -mod=mod -modfile="$validation_dir/candidate.mod" \
  -m -json github.com/crytic/medusa-geth
env -u NO_COLOR go test -mod=mod -modfile="$validation_dir/candidate.mod" \
  -count=1 -timeout=30m ./...
```

Install `solc-select` with Solidity 0.8.28, `crytic-compile`, `slither-analyzer`,
and Node/npm as in `.github/workflows/ci.yml`. The Hardhat fixture performs its
own `npm install`. The extended timeout accommodates the complete fuzzing suite;
the logging tests assume that `NO_COLOR` is unset. Record both source commit IDs,
the actual replacement module directory, tool versions, and test results.

## Validation and known baseline failures

The complete candidate suite passed locally on Linux with Go 1.27.4 using the
temporary candidate replacement. Race checks passed for `./chain/...`,
`./events/...`, and `./fuzzing/executiontracer`. The new log-state regression
reproduced the read-only-view panic before the fix and passed afterward.

The bounded worker race tests `TestDeploymentsInnerDeployments`,
`TestDeploymentsWithPredeploy`, and `TestExecutionTraces` fail on both this
candidate and the unchanged Medusa baseline
`b86c3bbafb9e80f7dcb09533006ecb15dbbbdc98`. They expose existing shared corpus,
call-sequence, worker-shutdown, and test-status races. Keep their results visible
as diagnostics; repairing those races is separate from this geth upgrade.

The baseline's complete fuzzing package passed with the extended timeout. Its
Hardhat fixture failed intermittently by returning one compilation unit instead
of two; an unchanged isolated retry passed, as did both complete candidate runs
of that package. Nix and the macOS/Windows checks remain required before merging
the public dependency update.

## Solidity and execution regression scope

The version change does not select a newer Solidity compiler target or activate
every fork implemented by Geth. Medusa already enabled Shanghai, Cancun and
Prague with v1.15.5. It still enables those rules with v1.17.10; Osaka, Amsterdam
and Bogota remain unset in its chain configuration. Consequently CLZ,
P256VERIFY, Osaka MODEXP changes, and Amsterdam's new opcodes and state-gas
pricing are not new behavior in Medusa. They need tests when fork selection is
intentionally expanded, not a duplicate upstream opcode suite in this upgrade.

The important changes here are implementation changes underneath existing
Solidity semantics:

| Upstream change                                                                                                                | Medusa boundary to protect                                                                                                                                         | Minimal regression                                                                                                                                                                                                                                                          |
| ------------------------------------------------------------------------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Scalar gas became a gas budget, transaction settlement was rewritten, and SSTORE now reads current/committed storage together. | Gas charged for calldata and storage refunds must agree with the execution result, receipt and block header, including slots loaded through Medusa's fork adapter. | Clear a nonzero slot with both vanilla and offline forked state. Without calldata the charge is 21,204 gas; with 100 zero and 100 nonzero bytes it is the Prague floor of 26,000 gas. A gas limit above 2^24 also detects accidental activation of Osaka's transaction cap. |
| Transient storage changed from nested maps to one account/slot map; state preparation/finalisation APIs now take fork rules.   | Solidity transient variables must survive an inner revert with their previous value, then reset before the next transaction on the same chain.                     | Write a transient slot, overwrite it in a reverting delegated call, and read it again in that transaction and the next.                                                                                                                                                     |
| The top-level initcode-size check moved into transaction prechecks, separate from nested CREATE/CREATE2 checks.                | Medusa's code-size override must still allow large Solidity deployment transactions, while disabling that override restores the EIP-3860 limit.                    | Execute STOP-padded initcode one byte above the limit with the override enabled and disabled.                                                                                                                                                                               |

These are deterministic `TestChain` unit tests using documented bytecode for
small Yul programs. They exercise Medusa's transaction preparation, tracer
routing and receipt path without a Solidity compiler, an RPC endpoint or a
random fuzzing campaign. Their expected outcomes are derived from
[EIP-7623](https://eips.ethereum.org/EIPS/eip-7623),
[EIP-1153](https://eips.ethereum.org/EIPS/eip-1153), and
[EIP-3860](https://eips.ethereum.org/EIPS/eip-3860).

The relevant upstream changes include the
[combined storage getter](https://github.com/ethereum/go-ethereum/commit/34f00a42f8b979f718665bd17f248b37a2935236),
[gas-budget refactor](https://github.com/ethereum/go-ethereum/commit/29e0a6f4042d19f507c6a11c8a468bda3c332f04)
and [transient-storage refactor](https://github.com/ethereum/go-ethereum/commit/2414861d36a23b7ddf91275d7a95bcdac636a0f4).
STATICCALL protection also moved between
[gas handlers](https://github.com/ethereum/go-ethereum/commit/23c3498836f66f2ec4f33efa3917be1968d6518a)
and [opcode handlers](https://github.com/ethereum/go-ethereum/commit/500931bc82808b63c1377d5e5713e23721bf4060).
It remains covered by the full upstream suite; the small downstream set instead
targets the code-size override and remote storage integration specific to Medusa.

Other migration risks already have coverage: uint256 message conversion and
corpus round trips, logs from the actual supplied call state, forked
current/committed storage reads, code ownership, deployment/address/size
overrides, cheatcodes, and self-destruct detection. Geth's generated untraced
interpreter and optional shared precompile cache are not used by Medusa's
current traced execution path. Authorization and blob transaction generation
remain outside the current legacy-message fuzzer interface.

The fork-backed test also exposed a pre-existing persistence defect: clearing a
remote nonzero slot, committing the block, and reading it again can resurrect
the remote value. The same offline reproduction fails on unchanged Medusa
`b86c3bbafb9e80f7dcb09533006ecb15dbbbdc98` with its published geth dependency
`b162a9edb4bb`. The new regression covers successive transactions within a block;
repairing zero-slot persistence across block commits is separate work.

The three tests are in [`chain/geth_regression_test.go`](../chain/geth_regression_test.go).
Using the temporary candidate module described above, run them with
`go test -modfile="$validation_dir/candidate.mod" -count=1 -run '^TestGeth' ./chain`.
The group passes in about 70 ms locally. Seven disposable source mutations
confirm that the assertions detect missing floor/refund accounting, bypassed
forked storage reads, missing transient rollback/reset/write, and a lost
top-level size override. No production code is changed by these tests.
