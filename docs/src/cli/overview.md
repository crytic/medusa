# CLI Overview

The `medusa` CLI is used to perform parallelized fuzz testing of smart contracts. After you have `medusa`
[installed](../getting_started/installation.md), you can run `medusa help` in your terminal to view the available commands.

The CLI supports four main commands with each command having a variety of flags:

- [`medusa init`](./init.md)
- [`medusa fuzz`](./fuzz.md)
- [`medusa corpus clean`](./corpus.md)
- [`medusa completion`](./completion.md)

## Exit codes

Use the process exit code to decide how a CI job should handle the result.

| Code | Meaning                                                                 |
| ---- | ----------------------------------------------------------------------- |
| `0`  | The command completed without reporting an error or a failed test.      |
| `1`  | A general error occurred, such as an invalid argument.                  |
| `6`  | Medusa already logged an error while preparing or running the campaign. |
| `7`  | At least one fuzz test failed.                                          |

A zero exit code does not guarantee that every test ran. For example, a campaign can reach its time limit first.
