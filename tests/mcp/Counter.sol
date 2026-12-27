// SPDX-License-Identifier: MIT
pragma solidity 0.8.28;

contract Counter {
    uint256 private value;

    function set(uint256 next) external {
        value = next;
    }

    // The fixture excludes ordinary view methods from generated calls.
    function untouched() external view returns (uint256) {
        return value + 1;
    }

    function property_true() external pure returns (bool) {
        return true;
    }

    // Give the shared campaign a deterministic failure to report.
    function property_false() external pure returns (bool) {
        return false;
    }
}
