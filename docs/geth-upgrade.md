# Geth v1.17.10 integration

This companion change adapts Medusa to the v1.17.10 `medusa-geth` candidate and
executes the newest named fork implemented by that release: Bogota, whose
execution behavior currently inherits Amsterdam. Configuration follows upstream
`AllDevChainProtocolChanges`, completes its missing Amsterdam prerequisite, and
preserves Medusa's chain ID. UBT's alternate state backend is not enabled.

The adapter supplies state-byte pricing, blob base fee and synthetic consensus
slots. It retains execution/state gas budgets across transactions, separates
receipt gas from block gas, preserves slots during clone/replay, and handles
rejected transactions without retaining their state or gas reservations.
Automatic deployment budgets respect the protocol's total transaction cap.
Execution tracers still receive the actual call state for log capture.

## Coordinated activation

Medusa pins the generated candidate module
`v0.0.0-20261202165241-9d2877b086e5` from the isolated
`dev/geth-v1.17.10-module` branch in `crytic/medusa-geth`. It is an exact module-path
normalization of source commit `3be3ad91c30db6a29bed8e3b3d7ab6c3e95948f1`.
Ordinary CI downloads that immutable module through the Go proxy; it needs no
local replacement. The previous pin was
`v0.0.0-20260420202548-b162a9edb4bb`.

For coordinated upgrades that need Medusa API changes:

1. Publish the source and companion branches without merging either one.
2. Generate an isolated candidate module commit from the reviewed source and
   pin that published commit in the companion. Preserve the security minimum
   requirements documented at the end of `go.mod` after tidying dependencies.
3. Refresh `flake.nix`'s `vendorHash` and require the ordinary Medusa Linux,
   macOS, Windows and Nix checks against the real dependency pin.
4. Set the `medusa-geth` automation's `medusa_sha` to the published companion
   commit. Its compatibility jobs also test the source under review using a
   temporary candidate replacement, including future source changes.
5. After review and successful source checks, merge the source integration and
   let the trusted publisher advance `eth-latest`. Update the companion pin to
   that stable publication and rerun Medusa CI before merging the companion.

A preview module makes both PRs independently testable before stable publication;
it does not advance `eth-latest` or substitute for its publication gates.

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

## Solidity and execution changes

Moving from the previously enabled Prague rules to the latest bundled rules
changes contract execution, not only Go APIs:

- Osaka enables CLZ, P256VERIFY, and stricter/repriced MODEXP.
- Amsterdam adds SLOTNUM and extended stack instructions, changes intrinsic,
  calldata and storage gas pricing, and meters state creation separately from
  execution. Receipts contain charged gas after refunds; a block consumes the
  maximum of accumulated execution gas and accumulated state gas.
- Enforced runtime/initcode size limits rise to 65,536/131,072 bytes. Medusa's
  explicit code-size override continues to bypass these limits.
- ETH transfers produce protocol receipt logs in addition to Solidity events.
- Bogota currently inherits Amsterdam's instructions and Osaka's precompiles;
  it has no additional distinct opcode in this pinned release.

These rules also apply when the test chain fetches historical state in RPC fork
mode. The state source does not select older execution rules. Synthetic blocks
use consecutive slots independent of timestamp and block-number jumps; this
preserves Medusa's existing ability to spoof those two values. This remains an
execution harness, not a full consensus block producer.

## Minimal execution regressions

Four tests in [`chain/geth_regression_test.go`](../chain/geth_regression_test.go)
exercise real `TestChain` transactions with short, documented bytecode. They need
no Solidity compiler, RPC endpoint or randomized fuzzing campaign.

| Test boundary                            | Checks                                                                                                                                                                                                                                                                                                                                                          |
| ---------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Gas/refunds and forked storage           | Clearing a nonzero slot costs 21,684 receipt gas, or a 27,800 calldata floor for 100 zero plus 100 nonzero bytes. The corresponding execution dimension is 27,104/29,104. Both vanilla and offline forked backends are tested, followed by another transaction and a new storage slot charged 97,920 state gas. Rejected gas limits preserve the pending block. |
| Transient storage                        | A delegated call proves it wrote 99 before reverting; the parent observes its prior 42, and the next transaction starts at zero.                                                                                                                                                                                                                                |
| Top-level deployment limits              | Enforced creation accepts the new initcode boundary and rejects one byte above it; Medusa's default override accepts the oversized creation.                                                                                                                                                                                                                    |
| Latest-fork activation and block context | The effective rules include Bogota and Amsterdam; CLZ, SLOTNUM and BLOBBASEFEE execute; slots survive jumps and cloning; a valid P256VERIFY vector succeeds. New execution timestamp fields omitted from the upstream dev configuration fail the policy check for review.                                                                                       |

Expected gas values are derived from the pinned Geth rules, not copied from the
observed execution result. The combined storage getter, block context and gas
pool are particularly important because Medusa wraps those upstream interfaces.
Existing tests cover message uint256 conversion, corpus round trips, actual
supplied-state log capture, cheatcodes, deployment tracking and self-destruct.
The full Geth suite supplies detailed opcode/precompile conformance coverage.

Relevant specifications and implementation references:

- [EIP-2780: intrinsic gas](https://eips.ethereum.org/EIPS/eip-2780),
  [EIP-7976: calldata floor](https://eips.ethereum.org/EIPS/eip-7976),
  [EIP-8037: state gas](https://eips.ethereum.org/EIPS/eip-8037), and
  [EIP-8038: state access pricing](https://eips.ethereum.org/EIPS/eip-8038).
- [EIP-1153: transient storage](https://eips.ethereum.org/EIPS/eip-1153),
  [EIP-7843: SLOTNUM](https://eips.ethereum.org/EIPS/eip-7843), and
  [EIP-7954: code-size limits](https://eips.ethereum.org/EIPS/eip-7954).
- Geth v1.17.10 [configuration](https://github.com/ethereum/go-ethereum/blob/v1.17.10/params/config.go),
  [block context](https://github.com/ethereum/go-ethereum/blob/v1.17.10/core/evm.go),
  [gas pool](https://github.com/ethereum/go-ethereum/blob/v1.17.10/core/gaspool.go), and
  [transaction settlement](https://github.com/ethereum/go-ethereum/blob/v1.17.10/core/state_transition.go).

Run the small group against the published dependency pin:

```sh
GOWORK=off go test -mod=readonly -count=1 -run '^TestGeth' ./chain
```

Local verification on 2026-12-02 passed the complete Medusa suite, the final chain
suite, and race checks for chain, events and execution tracing against the
normalized candidate. The four-test group passed in 0.131 seconds. Seven
disposable mutations failed at the intended assertions, covering state pricing,
block/receipt gas separation, slot context, code limits, transaction caps and
rejection rollback. Lint, formatting and documentation checks also passed.
Local execution used Go 1.27.4; lint used Go 1.27.1 because its importer cannot
read newer export data. Hosted platform verification remains separate.

## Known baseline defects and remaining activation

The fork-backed test exposed a pre-existing persistence defect: clearing a
remote nonzero slot, committing the block, and reading it again can resurrect
the remote value. The same offline reproduction fails on unchanged Medusa
`b86c3bbafb9e80f7dcb09533006ecb15dbbbdc98` with its published geth dependency
`b162a9edb4bb`. The new regression covers successive transactions within a block;
repairing zero-slot persistence across block commits is separate work.

Bounded worker race diagnostics also fail on that unchanged baseline, in shared
corpus selection, call-sequence handling, worker shutdown and test status. Keep
those failures visible as diagnostics rather than claiming the entire race suite
passes. Hosted platform and Nix checks against the published dependency pin
remain required before merging this companion.
