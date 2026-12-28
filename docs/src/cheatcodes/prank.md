# `prank`

## Description

The `prank` cheatcode sets `msg.sender` for the next external call. Calls to the cheatcode contract leave
the prank active. Use `this.transferOwnership(...)` in the example below because an internal call keeps
the current sender and leaves the prank unused.

For a `CALL` that sends ETH, Medusa deducts the value from the pranked sender's balance. The sender needs
enough ETH for the transfer. Calls to the cheatcode and console addresses do not consume a one-shot prank.

## Example

```solidity
contract TestContract {
    address owner = address(123);
    function transferOwnership(address _newOwner) public {
        require(msg.sender == owner);

        // Change ownership
        owner = _newOwner;
    }

    function test() public {
        // Obtain our cheat code contract reference.
        IStdCheats cheats = IStdCheats(0x7109709ECfa91a80626fF3989D68f67F5b1DD12D);

        // Prank, change ownership, and verify
        address newOwner = address(456);
        cheats.prank(owner);
        this.transferOwnership(newOwner);
        assert(owner == newOwner);
    }
}
```

## Function Signature

```solidity
function prank(address) external;
```
