# `startPrank`

## Description

The `startPrank` cheatcode sets `msg.sender` for subsequent external calls until you call `stopPrank`.
Use [`prank`](./prank.md) to change the sender for a single call.

For a `CALL` that sends ETH, Medusa deducts the value from the pranked sender's balance. The sender needs
enough ETH for the transfer. Calls to the cheatcode and console addresses do not consume a one-shot prank.

## Example

```solidity
contract TestContract {
    address owner = address(123);
    ImportantContract ic;
    AnotherImportantContract aic;

    function deployImportantContract() public {
        require(msg.sender == owner);

        // Deploy important contract
        ic = new ImportantContract(msg.sender);
    }

    function deployAnotherImportantContract() public {
        require(msg.sender == owner);

        // Deploy another important contract
        aic = new AnotherImportantContract(msg.sender);
    }

    function test() public {
        // Obtain our cheat code contract reference.
        IStdCheats cheats = IStdCheats(0x7109709ECfa91a80626fF3989D68f67F5b1DD12D);

        // Prank and deploy important contracts
        cheats.startPrank(owner);
        this.deployImportantContract();
        this.deployAnotherImportantContract();
        cheats.stopPrank();

        assert(ic.owner() == owner);
        assert(aic.owner() == owner);
    }
}
```

## Function Signature

```solidity
function startPrank(address) external;
```
