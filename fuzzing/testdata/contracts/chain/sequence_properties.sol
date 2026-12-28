// SPDX-License-Identifier: MIT
pragma solidity ^0.8.0;

interface Labels {
    function label(address target, string calldata name) external;
}

contract PreviewChild {
    function property_child() external pure returns (bool) {
        return false;
    }
}

contract PreviewParent {
    uint256 public value;

    function set(uint256 x) external {
        value = x;
    }

    function self() external view returns (address) {
        return address(this);
    }

    function spawn() external {
        new PreviewChild();
    }

    function property_limit() external returns (bool) {
        // Property calls must not modify the state seen by the next check.
        Labels(0x7109709ECfa91a80626fF3989D68f67F5b1DD12D).label(address(this), "only-in-property");
        uint256 previous = value;
        value = 0;
        return previous < 10;
    }

    function property_revert() external view returns (bool) {
        require(value < 10, "too large");
        return true;
    }
}
