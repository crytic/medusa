# Geth v1.17.12 in Medusa

Medusa consumes the Go module `github.com/crytic/medusa-geth`. Its source is
based on [Geth v1.17.12](https://github.com/ethereum/go-ethereum/releases/tag/v1.17.12)
at `d3ba1c855165511672968a391c4b51dbfc8db3a0`. The fork adds support for
cheat codes, deployment overrides and lazy access to remote state.

## What changes for a fuzzing campaign

Medusa follows Geth's [development chain configuration](https://github.com/ethereum/go-ethereum/blob/v1.17.12/params/config.go)
and preserves chain ID 1. This release activates Osaka, Amsterdam and Bogota
from genesis. A historical RPC block supplies account and storage data. The
test chain still executes the latest bundled rules, so a replay can behave
differently from the original transaction on that historical block.

- Osaka adds `CLZ` and the P256VERIFY precompile.
- Amsterdam adds `SLOTNUM`, changes gas pricing and meters state creation
  separately. Synthetic slots advance once per produced block, even when a
  test jumps ahead in block number or timestamp.
- Bogota adds `SETSELFDELEGATE` and account code checks for `ecrecover`.
  Delegation changes take effect after the top-level call.
- With code size checks enabled, the runtime and initcode limits are 65,536
  and 131,072 bytes. Medusa's explicit override still permits larger contracts.

The maximum `transactionGasLimit` is 4,294,967,295. Medusa caps automatic
deployment budgets at that limit. Each entry in `targetContractsBalances`
must fit an unsigned 256-bit integer in wei.

The [gas pool](https://github.com/ethereum/go-ethereum/blob/v1.17.12/core/gaspool.go)
tracks execution gas and state gas across transactions. The block header
reports the larger accumulated amount. Receipts report the gas charged after
refunds and the calldata floor, so adding receipt gas can give a different
answer. A rejected transaction must leave both budgets and the state intact.

Geth now derives log metadata separately from execution. Medusa populates
transaction hashes, block fields and block-wide log indices before notifying
tracers. ETH transfers may emit protocol logs alongside Solidity events.

## Verify an upgrade

Pin the published fork commit in `go.mod` and refresh `go.sum` and the
`vendorHash` in `flake.nix`. Preserve the explicit transitive minimums at the
end of `go.mod` when tidying. The ordinary build must resolve the pinned
module without a local replacement.

```sh
export GOWORK=off
go list -mod=readonly -m -json github.com/crytic/medusa-geth
go test -mod=readonly -count=1 -run '^TestGeth' ./chain
```

The [focused cases](../chain/geth_regression_test.go) use small bytecode
programs and an offline fork backend. They check storage pricing, refunds,
transaction rejection, transient storage, deployment limits and active fork
rules without requiring a Solidity compiler or an RPC service.

For the complete suite, install the Solidity, Python and Node tools in
[Medusa CI](../.github/workflows/ci.yml) and run the following from the repository root.

```sh
env -u NO_COLOR go test -mod=readonly -count=1 -timeout=30m ./...
nix build
```
