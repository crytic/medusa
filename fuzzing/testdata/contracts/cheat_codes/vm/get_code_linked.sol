// SPDX-License-Identifier: MIT
pragma solidity ^0.8.20;

interface CheatCodes {
    function getCode(string calldata) external returns (bytes memory);
}

library ExternalLibrary {
    function read() public pure returns (uint256) {
        return 42;
    }
}

contract SimpleStorage {
    function get() public pure returns (uint256) {
        return ExternalLibrary.read();
    }
}

contract TestContract {
    CheatCodes private constant cheats = CheatCodes(0x7109709ECfa91a80626fF3989D68f67F5b1DD12D);
    uint256 private codeSizeAtSetup;

    // The harness has no direct library dependency. It can be deployed before the
    // library. Replaying this constructor on a clone must give the same state root.
    constructor() {
        try cheats.getCode("SimpleStorage") returns (bytes memory code) {
            codeSizeAtSetup = code.length;
        } catch {
            codeSizeAtSetup = 0;
        }
    }

    function testGetCode() public {
        bytes memory code = cheats.getCode("SimpleStorage");
        assert(codeSizeAtSetup == 0 || codeSizeAtSetup == code.length);
        address deployed;
        assembly {
            deployed := create(0, add(code, 32), mload(code))
        }
        assert(deployed != address(0));
        assert(SimpleStorage(deployed).get() == 42);
    }
}
