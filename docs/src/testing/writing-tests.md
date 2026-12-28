# Testing with Medusa

Choose a guide based on the behavior you want to check.

- [Function-level invariants](./writing-function-level-invariants.md) check individual calls.
- [System-level invariants](./writing-system-level-invariants.md) check properties across call sequences.

The [testing configuration](../project_configuration/testing_config.md) describes assertion, property and optimization tests.

## Optimization tests

Medusa maximizes the `int256` returned by a no-argument optimization function. Its name starts with
`optimize_` by default. In this example, calling `set(-4241)` yields the highest result, `4241`.

```solidity
contract TestContract {
    int256 input;

    function set(int256 _input) public {
        input = _input;
    }

    function optimize_opt_linear() public view returns (int256) {
        if (input > -4242) return -input;
        else return 0;
    }
}
```
