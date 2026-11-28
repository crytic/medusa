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
