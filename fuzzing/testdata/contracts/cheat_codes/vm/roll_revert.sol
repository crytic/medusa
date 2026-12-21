// This test ensures that a block number set with the roll cheatcode is restored if the call which set it reverts
interface CheatCodes {
    function roll(uint256) external;
}

contract TestContract {
    function rollAndRevert(uint256 x) public {
        // Obtain our cheat code contract reference.
        CheatCodes cheats = CheatCodes(0x7109709ECfa91a80626fF3989D68f67F5b1DD12D);

        // Change the block number, then revert.
        cheats.roll(x);
        revert();
    }

    function test(uint64 x) public {
        uint256 original = block.number;
        try this.rollAndRevert(original + 1 + uint256(x)) {
            assert(false);
        } catch {
            assert(block.number == original);
        }
    }
}
