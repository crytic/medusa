# `expectRevert` and `expectPartialRevert`

Use `expectRevert` before an external call that should revert. A matching revert satisfies the expectation and the call
appears successful to the calling Solidity code.

```solidity
error Unauthorized();

function checkUnauthorized() public {
    vm.expectRevert(Unauthorized.selector);
    target.restrictedCall();
}
```

The expectation selects the next direct child EVM call or contract creation from the frame that set it. Calls to the
cheatcode and console addresses do not count. An internal Solidity call creates no EVM call frame, so it cannot satisfy
an expectation by itself.

```solidity
vm.expectRevert();
_internalFunctionThatReverts(); // Fails: there was no external EVM call.
```

## Revert-data matching

- `expectRevert()` accepts any failed frame, including an exceptional halt such as `INVALID`.
- `expectRevert(bytes4)` requires the complete revert data to equal those four bytes. This works for a custom error with
  no arguments.
- A `bytes` argument requires the complete revert data to match. For a custom error with arguments, pass its full ABI
  encoding.
- A raw UTF-8 reason passed as `bytes`, such as `bytes("denied")`, matches the same reason encoded as `Error(string)` or
  `CheatcodeError(string)`. The two encoded forms also match each other when their reasons are equal.
  A `bytes4` argument never matches a decoded string reason.

For example, `ValueFailure(uint256)` includes an encoded argument, so selector-only exact matching fails. Pass the full encoded error.

```solidity
error ValueFailure(uint256 value);

vm.expectRevert(abi.encodeWithSelector(ValueFailure.selector, 7));
target.failWithValue(7);
```

## Selector-only matching

Use `expectPartialRevert(bytes4)` when a custom error includes arguments and only the selector matters.
The first four bytes must match. Fewer than four bytes or a successful call fails the expectation.
The address overload also checks the reverter.

```solidity
vm.expectPartialRevert(ValueFailure.selector);
target.failWithValue(8);
```

## Reverter and count

Overloads with `address reverter` check the execution address of the deepest failing frame in the selected call tree.
If several frames fail at that depth, the last one wins. A caught inner failure can therefore supply the address even
when the outer call reverts with a different error. If the expectation specifies revert data, Medusa compares it with
the selected call’s final output.

```solidity
vm.expectRevert(TokenError.selector, address(token));
vault.callToken();
```

Overloads with `uint64 count` apply the same expectation to the next `count` direct external calls. Each call must
match. With a count of zero, the next selected call must succeed.

```solidity
vm.expectRevert(TokenError.selector, uint64(2));
token.fail();
token.fail();

vm.expectRevert(uint64(0));
token.succeed();
```

## Rejected inputs

When `vm.assume(false)` rejects an input, the raw rejection passes through a pending expectation to the fuzzer.
It neither satisfies nor fails the expectation. A previous expectation failure still takes precedence.
A regular Solidity `revert("FOUNDRY::ASSUME")` encodes a string and follows the ordinary revert rules.

## Failure behavior

Only one expectation may be pending at a time across the active call tree. Medusa produces `Panic(0x01)` in these cases.

- The selected call succeeds when a revert was required.
- Its revert data or reverter does not match.
- A count finishes early.
- The frame exits without making a selected external call.
- Code sets a second expectation while one is pending.

The failure remains active through nested calls, so Solidity `try`/`catch` cannot hide it. A new top-level transaction
clears the internal expectation state. `snapshot` and `revertTo` cannot cancel a pending or failed expectation.

For a matched revert, `CALL`, `CALLCODE`, `DELEGATECALL`, and `STATICCALL` return success with 8,192 zero bytes.
`CREATE` and `CREATE2` return the nonzero placeholder address `address(1)`. Do not rely on return data from a call whose
revert was expected.

## Function signatures

Medusa implements these 14 overloads.

```solidity
function expectRevert() external;
function expectRevert(bytes4 revertData) external;
function expectRevert(bytes calldata revertData) external;
function expectRevert(address reverter) external;
function expectRevert(bytes4 revertData, address reverter) external;
function expectRevert(bytes calldata revertData, address reverter) external;

function expectRevert(uint64 count) external;
function expectRevert(bytes4 revertData, uint64 count) external;
function expectRevert(bytes calldata revertData, uint64 count) external;
function expectRevert(address reverter, uint64 count) external;
function expectRevert(bytes4 revertData, address reverter, uint64 count) external;
function expectRevert(bytes calldata revertData, address reverter, uint64 count) external;
function expectPartialRevert(bytes4 revertData) external;
function expectPartialRevert(bytes4 revertData, address reverter) external;
```
