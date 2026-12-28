# MCP comparison with Echidna

This table compares [Echidna's nine tools at `0e79952`](https://github.com/crytic/echidna/blob/0e799526ec9815675b1ee7dfc53d360945f33450/lib/Echidna/MCP.hs#L207-L312)
with Medusa's eleven tools at implementation commit `b29e18221b9cb2ad67cd6ab917244c916a33ec0e`, based on
[Medusa `35ff7d9`](https://github.com/crytic/medusa/commit/35ff7d9f77d2977bf4d80f68bb36e1eb759d3c87).
**Supported** means the action is available. Use [Medusa's schemas and limits](./mcp.md) when calling
the tools. In particular, fork mode and FFI disable injection, isolated replay and corpus reload.

| Echidna tool               | Medusa equivalent          | Status    | Limitation                                                                                       | Reason                                                                      | Workaround                                                                      |
| -------------------------- | -------------------------- | --------- | ------------------------------------------------------------------------------------------------ | --------------------------------------------------------------------------- | ------------------------------------------------------------------------------- |
| `status`                   | `status`, `tests`          | Partial   | No corpus size, coverage age, recent functions or optimization values.                           | Medusa reports counters, failures, priorities and active samples.           | Check CLI logs and final results. Use `sample` to watch specific methods.       |
| `target`                   | `target`                   | Supported | Selection differs from Echidna's first runtime match.                                            | Medusa lists compiled ABIs in configuration order.                          | Select the desired entry by `name` in `targets`.                                |
| `show_coverage`            | `show_coverage`            | Partial   | No annotated source or separate revert markers.                                                  | Medusa lists executable lines by file and counts reverts as covered.        | Open the local source or final HTML report.                                     |
| `dump_lcov`                | `dump_lcov`                | Partial   | Returns LCOV text without a server-side path.                                                    | Live export reads an in-memory report.                                      | Save `lcov` locally or use the final LCOV file.                                 |
| `reload_corpus`            | `reload_corpus`            | Supported | Only compatible native sequences from the configured disk corpus.                                | Medusa adds mutation seeds without replaying them.                          | Use fresh filenames in `call_sequences/` with coverage enabled.                 |
| `inject_fuzz_transactions` | `inject_fuzz_transactions` | Supported | One ordered prefix of fuzzable calls, shared by all workers.                                     | Workers alternate priorities with ordinary generation after startup replay. | Use `null` for bounded wildcards. Specify dynamic `bytes` and `string` values.  |
| `clear_fuzz_priorities`    | `clear_fuzz_priorities`    | Supported | Selected calls may finish. The selection count persists.                                         | Clearing affects future scheduling.                                         | Check `priorityActive` and watch `sequences` advance.                           |
| `execute_sequence`         | `execute_sequence`         | Supported | Concrete calls only, first sender, zero value and bounded traces.                                | Replay starts from a fresh copy of the local setup chain.                   | Use a local test for different senders, value or block timing.                  |
| `sample`                   | `sample`                   | Supported | Eight functions, five recent reverts each and ranges for single integers, booleans or addresses. | Medusa summarizes top-level worker calls.                                   | Read `status.samples` before clearing all selections with `{"function":"off"}`. |

Medusa also offers `tests` for individual results and `stop` for graceful cancellation.
Neither has a standalone counterpart in this Echidna revision.
