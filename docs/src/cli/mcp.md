# Local MCP server

Use a Model Context Protocol (MCP) client to inspect, steer or stop a running campaign.
Medusa opens no MCP listener unless you pass `--mcp-port` to [`medusa fuzz`](./fuzz.md).

> **Use a trusted machine, project and corpus.** The server binds to IPv4 loopback without
> authentication. Any process that can reach the port can read results, run local contract calls,
> change priorities, import seeds and stop the campaign. Keep the port private. All clients share
> these controls.

## Connect to a campaign

In a [configured project](../project_configuration/overview.md), run `medusa fuzz --mcp-port 8765`.
To try all the examples on the local test fixture, run this from the repository root with `medusa`
and `solc` 0.8.28 on `PATH`. The configuration and corpus stay in a fresh temporary directory.

```shell
(
  set -e
  demo=$(mktemp -d)
  cp tests/mcp/Steering.sol "$demo/"
  cd "$demo"
  medusa init solc --compilation-target Steering.sol
  medusa fuzz --mcp-port 8765 --target-contracts Steering --use-slither=false \
    --workers 2 --seq-len 4 --corpus-dir corpus
)
```

Choose an available port from 1 to 65535. Medusa reserves it before compilation and exits on an
invalid or occupied port. After setup, wait for the message
`MCP server listening at http://127.0.0.1:8765/mcp`, then connect over **Streamable HTTP** at
that URL. The endpoint lasts for this run only.

In a second Bash terminal, use `uv` and the official Python MCP SDK to list the eleven tools and read
progress. Keep this shell open for the remaining examples.

```shell
medusa_mcp_tool() {
  NO_PROXY=127.0.0.1 uv run --no-project --python 3.11 --with mcp==1.30.0 python - "$@" <<'PY'
import asyncio, json, sys
from mcp import ClientSession
from mcp.client.streamable_http import streamable_http_client

async def main():
    url = "http://127.0.0.1:8765/mcp"
    async with streamable_http_client(url) as (read, write, _):
        async with ClientSession(read, write) as session:
            await session.initialize()
            if len(sys.argv) == 1:
                print([tool.name for tool in (await session.list_tools()).tools])
                return
            args = json.loads(sys.argv[2]) if len(sys.argv) > 2 else {}
            result = await session.call_tool(sys.argv[1], args)
            if result.isError:
                raise SystemExit(result.content[0].text)
            print(json.dumps(result.structuredContent, indent=2))

asyncio.run(main())
PY
}
medusa_mcp_tool
medusa_mcp_tool status
```

Successful results include the same JSON object in `structuredContent` and as text in `content`.
Check `isError` for tool errors such as invalid arguments. The helper sends `{}` by default.

## Inspect the campaign

These five tools are read-only. Only `show_coverage` accepts an optional filter.

### `status`

| Field                                  | Meaning                                                                                         |
| -------------------------------------- | ----------------------------------------------------------------------------------------------- |
| `elapsedSeconds`                       | Fractional seconds since campaign startup, excluding compilation and setup.                     |
| `calls`, `sequences`                   | Completed fuzz calls and call sequences across workers.                                         |
| `workers`, `testLimit`                 | Configured worker count and call limit. Zero means unlimited calls.                             |
| `coverageEnabled`, `branchesHit`       | Coverage setting and unique jump, entry, return and revert markers. Zero markers when disabled. |
| `registeredTests`, `failedTests`       | Tests registered at startup and confirmed assertion or property failures.                       |
| `priorityActive`, `prioritySelections` | Whether a prefix is set and how often workers have selected one across all plans.               |
| `samples`                              | Active samples in selection order. Initially empty.                                             |

Medusa samples counters independently while workers run. Elapsed time advances even when coverage
stays flat. Allow time between polls because counting coverage markers scans the campaign's coverage.

### `tests` and `target`

- `tests` returns a `tests` array sorted by `id`, then `name`. Different tests can share a normalized
  `id`. Use `name` to distinguish them. Medusa records only the first reported failure per ID and
  sets `failed` to `true` on that entry after shrinking. A value of `false` leaves the outcome open.
  Read final results in the CLI for optimization values and traces.
- `target` returns a `targets` array in configuration order. Each entry has a contract `name` and
  sorted canonical ABI `signatures`, including methods excluded from fuzzing.

### `show_coverage` and `dump_lcov`

- `show_coverage` returns a `files` array. Each entry has `path`, `coveredLines` and `uncoveredLines`.
  The sorted lists contain one-based executable line numbers. Reverted executions count as covered.
  To filter the list, pass an exact returned path, for example `{"file":"Steering.sol"}`. An unknown
  path gives a tool error. The server only selects from compiled files and returns no source text.
- `dump_lcov` returns the report as a string in `lcov`. Save it on the client if you need a file.
  LCOV line counts include only successful hits, so a line reached only by reverts has a zero count.

Both tools honor `coverageExclusions` and share a snapshot cached for one second. They return a tool
error if [`fuzzing.coverageEnabled`](../project_configuration/fuzzing_config.md#coverageenabled) is
false, cached sources or syntax trees are missing, or final reporting has begun. Check the
[final report](../testing/reporting.md) for indirectly deployed contracts that require library linking
at shutdown.

## Steer the campaign

Choose a configured `target` with a unique setup deployment. Specify `function` as a canonical
ABI signature or an unambiguous name. Add `contract` to distinguish targets. For overloads use
the full signature, such as `overloaded(bool)`.

`inject_fuzz_transactions` and `execute_sequence` take a `transactions` array of 1–32 calls. Supply
positional `args` for every input. Omit `args` for a zero-argument method. Use decimal strings for
large integers to avoid rounding in clients. Medusa also accepts exact integer literals. Use JSON
booleans, strings, arrays and named tuple objects, hex for bytes, and full hex addresses or
`DeployedContract:Steering` for address arguments. Limits per sequence are 16 nesting levels,
2,048 values and 64 KiB of packed inputs including selectors and space reserved for wildcards.

> **Local calls only.** Injection, replay and `reload_corpus` return tool errors when
> [fork mode](../project_configuration/chain_config.md#forkmodeenabled) or
> [FFI](../project_configuration/chain_config.md#enableffi) is enabled. These tools reject new
> requests as soon as the campaign times out or receives a stop request. Clients cannot override
> the sender, destination address, gas, value, bytecode, RPC URL or corpus path.

Before accepting a priority or importing a seed, Medusa checks each call's intrinsic gas, including
the calldata gas floor, against [`transactionGasLimit`](../project_configuration/fuzzing_config.md#transactiongaslimit).
For payable methods, priority checks reserve gas for a possible value transfer. A contract can
still run out of gas during execution.

### Sample and prioritize worker calls

Observe `check()`, then ask workers to set the value it expects before calling it. Only injection
accepts `null` as a whole argument to request a fresh fuzz value. Supply explicit values for
dynamic `bytes` and `string`, including inside arrays and tuples. Medusa reserves space for
wildcards conservatively, counting 100 elements per dynamic array dimension. A wildcard can
exceed the size or gas limit even when a concrete call would fit.

```shell
medusa_mcp_tool sample '{"contract":"Steering","function":"check"}'
medusa_mcp_tool inject_fuzz_transactions '{"transactions":[
  {"function":"set(uint256)","args":["9007199254740993"]},
  {"function":"check()"},
  {"function":"choose","args":[null]}
]}'
medusa_mcp_tool status
```

Poll `status` until `prioritySelections` increases and the sample's `returnRange` shows
`{"min":"9007199254740993","max":"9007199254740993"}`. Ordinary calls to `check()` can revert
with `wrong order`.

- `sample` returns `enabled`, `workers` and, when enabled, `contract` and canonical `function`. It
  observes completed top-level worker calls, including startup replay. Excluded methods may receive
  no calls. Select up to eight functions. Repeating a selection preserves its statistics.
- Each sample has `contract`, `function`, `calls`, `returns`, `reverts` and `recentReverts` (newest
  first, up to five reasons of 256 bytes each). False and empty results count as successful returns.
  Other VM errors count only toward calls. A single integer, boolean or address output can add
  `returnRange` with string fields `min` and `max`.
- Injection replaces one ordered prefix for all workers. It accepts only fuzzable methods and at
  most [`callSequenceLength`](../project_configuration/fuzzing_config.md#callsequencelength) calls.
  After startup replay, each worker alternates the prefix and ordinary generation across resets.
  Workers build the prefix before executing it, so later wildcards cannot use earlier results.

Clear the prefix and stop **all** samples separately. Both operations are safe to repeat.

```shell
medusa_mcp_tool clear_fuzz_priorities
medusa_mcp_tool sample '{"function":"off"}'
```

Injection and clearing return `workers`, `priorityActive` and cumulative `prioritySelections`.
Rejected changes preserve the current prefix. Selected calls may finish after clearing.
Sampling off takes no `contract`, discards sample data and returns `{"enabled":false,"workers":2}`
for this fixture.

### Replay on an isolated chain

`execute_sequence` runs concrete calls in one block on a fresh copy of the setup chain. It uses
the first configured sender, zero value and campaign gas limits. You can call excluded methods.
Replay leaves workers, tests, samples, coverage and corpus unchanged.

```shell
medusa_mcp_tool execute_sequence '{"trace":true,"transactions":[
  {"contract":"Steering","function":"set","args":["7"]},
  {"function":"nested()"},
  {"function":"fail()"}
]}'
```

The setter emits `Set`, `nested()` returns `["7"]` via `get()`, and `fail()` ends the sequence with
`revertReason` of `steering failure`. A VM failure is a normal result with a zero-based
`failedIndex` (here `2`). Successful sequences omit that field.

Each row of `results` contains `contract`, canonical `function`, `success`, `gasUsed` and `logs`.
Logs contain `address`, `topics`, `data` and, when recognized on the target, `event`. Success adds
raw `returnData` and optional decoded scalar `returnValues` (decimal strings for integers, bare hex
for bytes). Raw bytes use `0x`. Set `trace` to `true` (default `false`) to add frames in entry order
with `depth`, `from`, `to` and optional `selector`.

Per call, Medusa keeps up to 64 frames, 32 logs, 4 KiB each of combined log data, return bytes
and decoded JSON, and 512 bytes per reason or event name. Check `truncated` for shortened results.

### Refresh the mutation corpus

With coverage enabled and a [disk corpus](./fuzz.md#--corpus-dir), run
`medusa_mcp_tool reload_corpus`. To add a seed, atomically rename a complete native Medusa sequence
from a compatible run into `call_sequences/` under a fresh `.json` name before refreshing. Use the
same deployments, senders and gas settings. Each file needs 1–32 eligible calls within the campaign
length limit, with canonical ABI signatures and matching calldata. Avoid editing existing files.

- `added` counts new mutation seeds. `total` counts known sequence files, including pruned entries.
  Reload ignores `test_results` and performs no replay, reset or disk writes.
- `skipped` counts known names, duplicate sequences, links and other non-seed entries.
  `invalid` counts unreadable, incompatible or malformed files and files over 1 MiB. You can retry
  a repaired file. Medusa skips previously imported names even if their contents change.
- A missing directory counts as empty. More than 4,096 directory entries or 8 MiB read aborts the
  batch. Only one reload and one replay can run at a time. Overlapping requests of the same kind
  return a tool error.

## Stop a campaign

`medusa_mcp_tool stop` requests graceful cancellation and returns `{"stopRequested":true}`.
In-flight operations, shrinking, corpus writes and reporting may continue after acknowledgement.
Wait for the process to exit. Normal exit codes still apply, including 7 for a failed test.
To resume work, start another campaign.

See the [Echidna comparison](./mcp_parity.md) for differences in live controls and reporting.

## HTTP behavior

The endpoint accepts stateless JSON POSTs up to 1 MiB. Use `Content-Type: application/json` and
`Accept: application/json, text/event-stream`. Use `127.0.0.1` or `localhost` with the bound port as
`Host`. Omit `Origin` or send a single matching HTTP origin. For the 2025-11-25 handshake, send the
negotiated `MCP-Protocol-Version` after initialization. Accepted notifications return HTTP 202 with
an empty body. A stream GET returns HTTP 405.

The Go SDK rejects unknown methods with HTTP 400 and an unsupported-method message under
`2025-11-25`. Under `2026-07-28` it returns HTTP 404 with JSON-RPC error `-32601`.

## Go API compatibility

If your [Go integration](../api/api_overview.md#events) constructs `fuzzing.FuzzerStartingEvent`
or `fuzzing.FuzzerHooks`, use keyed composite literals. Both structs gained fields for steering.

## Run the acceptance suite

From the repository root, use Bash, Go 1.26.10 or later, `solc` **0.8.28** on `PATH` and `uv`
with access to Python 3.11. The first run may download the interpreter and dependencies.

```shell
bash tests/mcp/run.sh
```

The runner builds Medusa, installs pinned test dependencies in a temporary environment and launches
local campaigns with Solidity fixtures and temporary corpora. The shared campaign includes an
intentionally failing property. The suite uses the direct `solc` backend and needs no running server,
model calls or API keys. Check that both `test_codex_rmcp_handshake_replay` and
`test_python_mcp_sdk_session` pass. Each initializes, lists tools and checks advancing campaign status.
