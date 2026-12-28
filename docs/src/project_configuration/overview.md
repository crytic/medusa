# Configuration Overview

A Medusa project configuration is a JSON file with four top-level sections.

- [`fuzzing`](./fuzzing_config.md) controls campaign execution. It also contains two groups of settings.
  - [`fuzzing.testing`](./testing_config.md) controls test selection and failure handling.
  - [`fuzzing.chainConfig`](./chain_config.md) configures the test blockchain.
- [`compilation`](./compilation_config.md) selects the platform and compilation target.
- [`slither`](./slither_config.md) controls Slither analysis and caching.
- [`logging`](./logging_config.md) controls log output.

To generate a project configuration file, run [`medusa init`](../cli/init.md).

You can also view this [example project configuration file](../static/medusa.json) for visualization.

## Recommended Configuration

A common issue that first-time users face is identifying which configuration options to change. `medusa` provides an
incredible level of flexibility on how the fuzzer should run but this comes with a tradeoff of understanding the nuances
of what configuration options control what feature. Outlined below is a list of configuration options that we recommend
you become familiar with and change before starting to fuzz test.

> **Note:** Having an [example project configuration file](../static/medusa.json) open will aid in visualizing which
> configuration options to change.

### `fuzzing.targetContracts`

Updating this configuration option is **required**! The `targetContracts` configuration option tells `medusa` which contracts
to fuzz test. You can specify one or more contracts for this option which is why it accepts an array
of strings. Let's say you have a fuzz testing contract called `TestStakingContract` that you want to test.
Then, you would set the value of `targetContracts` to `["TestStakingContract"]`.
You can learn more about this option [here](./fuzzing_config.md#targetcontracts).

### `fuzzing.testLimit`

Updating test limit is optional but recommended. Test limit determines how many transactions `medusa` will execute before
stopping the fuzzing campaign. By default, the `testLimit` is set to 0. This means that `medusa` will run indefinitely.
While you iterate over your fuzz tests, it is beneficial to have a non-zero value. Thus, it is recommended to update this
value to `10_000` or `100_000` depending on the use case. You can learn more about this option [here](./fuzzing_config.md#testlimit).

### `fuzzing.corpusDirectory`

Updating the corpus directory is optional but recommended. The corpus directory determines where corpus items should be
stored on disk. A corpus item is a sequence of transactions that increased `medusa`'s coverage of the system. Thus, these
corpus items are valuable to store so that they can be re-used for the next fuzzing campaign. Additionally, the directory
will also hold [coverage reports](../testing/reporting.md) which are valuable tools for debugging and validation. For most cases, you may set
`corpusDirectory`'s value to "corpus". This will create a `corpus/` directory in the same directory as the `medusa.json`
file.
You can learn more about this option [here](./fuzzing_config.md#corpusdirectory).
