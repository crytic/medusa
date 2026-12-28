// SPDX-License-Identifier: MIT
pragma solidity 0.8.28;

contract Steering {
    uint256 private value;

    event Set(uint256 value);

    function set(uint256 next) external {
        value = next;
        emit Set(next);
    }

    // Keep these methods non-view so the workers can select them.
    function check() external returns (uint256 observed) {
        observed = value;
        require(observed == 9007199254740993, "wrong order");
    }

    function choose(bool high) external returns (uint256) {
        return high ? 11 : 3;
    }

    function fail() external {
        revert("steering failure");
    }

    // Only explicit replays reach the getter and its nested call.
    function get() external view returns (uint256) {
        return value;
    }

    function nested() external view returns (uint256) {
        return this.get();
    }

    function overloaded(uint256 input) external pure returns (uint256) {
        return input;
    }

    function overloaded(bool input) external pure returns (bool) {
        return input;
    }
}
