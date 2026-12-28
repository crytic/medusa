// SPDX-License-Identifier: MIT
pragma solidity ^0.8.0;

contract Preview {
    struct Pair {
        address target;
        int8[] offsets;
    }

    uint256 public total;

    function add(uint8 amount) external payable returns (uint256) {
        total += amount + msg.value;
        return total;
    }

    function add(bool enabled) external {
        if (enabled) total++;
    }

    function readPair(Pair calldata pair) external view returns (bool) {
        return pair.target == address(this) && pair.offsets[0] == -128 && pair.offsets[1] == 127;
    }

    function timestamp() external view returns (uint256) {
        return block.timestamp;
    }
}
