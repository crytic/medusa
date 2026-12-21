// This contract fails an assertion 30 days after it is opened. This exceeds the largest delay a generated call has, so
// the delays of the calls between open and claim are needed. Most of those calls revert.
pragma solidity ^0.8.0;

contract TestContract {
    uint256 start;

    function open() public {
        require(start == 0);
        start = block.timestamp;
    }

    function revertAlways(uint256) public pure {
        revert();
    }

    function claim() public view {
        require(start != 0 && block.timestamp >= start + 30 days);
        assert(false);
    }
}
