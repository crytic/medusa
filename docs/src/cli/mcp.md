# Local MCP server

Use a Model Context Protocol (MCP) client to inspect a running campaign and request a graceful stop.
Medusa opens no MCP listener unless you pass `--mcp-port` to [`medusa fuzz`](./fuzz.md).

> **Use a trusted machine.** The server binds to IPv4 loopback and has no authentication. Other local
> processes, including those of other users on a shared host, can read campaign details and stop the
> run. Keep the port private.

## Connect to a campaign

In a [configured project](../project_configuration/overview.md) where `medusa fuzz` works, choose a
free port from 1 to 65535 and start Medusa.

```shell
medusa fuzz --mcp-port 8765
```

Medusa reserves the port before compilation. An invalid port (including 0) or an occupied port
causes startup to fail before workers start.
Wait for `MCP server listening at http://127.0.0.1:8765/mcp` after setup, then configure your client
to use **Streamable HTTP** at `http://127.0.0.1:8765/mcp`. The endpoint lasts for this run only.

To list the tools and read progress from a second terminal, run this example with `uv` and the
official Python MCP SDK.

```shell
uv run --no-project --python 3.11 --with mcp==1.30.0 python - <<'PY'
import asyncio
from mcp import ClientSession
from mcp.client.streamable_http import streamable_http_client

async def main():
    url = "http://127.0.0.1:8765/mcp"
    async with streamable_http_client(url) as (read, write, _):
        async with ClientSession(read, write) as session:
            await session.initialize()
            print([tool.name for tool in (await session.list_tools()).tools])
            result = await session.call_tool("status", {})
            print(result.structuredContent if not result.isError else result.content)

asyncio.run(main())
PY
```

## Inspect the campaign

Pass `{}` to each tool unless filtering `show_coverage`. Successful results include a JSON object in
`structuredContent` and the same JSON as text in `content`. Check `isError` for tool errors such as
invalid arguments. The five tools below are read-only.

### `status`

| Field                            | Meaning                                                                                         |
| -------------------------------- | ----------------------------------------------------------------------------------------------- |
| `elapsedSeconds`                 | Fractional seconds since campaign startup, excluding compilation and setup.                     |
| `calls`, `sequences`             | Completed fuzz calls and call sequences across workers.                                         |
| `workers`, `testLimit`           | Configured worker count and call limit. Zero means unlimited calls.                             |
| `coverageEnabled`, `branchesHit` | Coverage setting and unique jump, entry, return and revert markers. Zero markers when disabled. |
| `registeredTests`, `failedTests` | Tests registered at startup and confirmed assertion or property failures.                       |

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
  To filter the list, pass an exact returned path, for example `{"file":"Counter.sol"}`. An unknown
  path gives a tool error. The server only selects from compiled files and returns no source text.
- `dump_lcov` returns the report as a string in `lcov`. Save it on the client if you need a file.
  LCOV line counts include only successful hits, so a line reached only by reverts has a zero count.

Both tools honor `coverageExclusions` and share a snapshot cached for one second. They return a tool
error if [`fuzzing.coverageEnabled`](../project_configuration/fuzzing_config.md#coverageenabled) is
false, cached sources or syntax trees are missing, or final reporting has begun. Check the
[final report](../testing/reporting.md) for indirectly deployed contracts that require library linking
at shutdown.

## Stop a campaign

`stop` is the only tool that changes the campaign. It requests graceful cancellation and returns
`{"stopRequested":true}`. Pending shrinking, corpus writes and reporting can continue after the
acknowledgement. Wait for the process to exit. Normal exit codes still apply, including 7 for a
failed test. To resume work, start another campaign.

See the [Echidna comparison](./mcp_parity.md) for limits on live controls and reporting.

## HTTP behavior

The endpoint accepts stateless JSON POSTs up to 1 MiB. Use `Content-Type: application/json` and
`Accept: application/json, text/event-stream`. Use `127.0.0.1` or `localhost` with the bound port as
`Host`. Omit `Origin` or send a single matching HTTP origin. For the 2025-11-25 handshake, send the
negotiated `MCP-Protocol-Version` after initialization. Accepted notifications return HTTP 202 with
an empty body. A stream GET returns HTTP 405.

The Go SDK rejects unknown methods with HTTP 400 and an unsupported-method message under
`2025-11-25`. Under `2026-07-28` it returns HTTP 404 with JSON-RPC error `-32601`.

## Run the acceptance suite

From the repository root, use Bash, Go 1.26.10 or later, `solc` **0.8.28** on `PATH` and `uv`
with access to Python 3.11. The first run may download the interpreter and dependencies.

```shell
bash tests/mcp/run.sh
```

The runner builds Medusa, installs pinned test dependencies in a temporary environment and launches
local campaigns with a Solidity fixture and temporary corpora. The shared campaign includes an
intentionally failing property. The suite uses the direct `solc` backend and needs no running server,
model calls or API keys. Check that both `test_codex_rmcp_handshake_replay` and
`test_python_mcp_sdk_session` pass. Each initializes, lists tools and checks advancing campaign status.
