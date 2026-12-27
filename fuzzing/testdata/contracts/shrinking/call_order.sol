// This contract fails an assertion after four calls are made in order, so the shortest failing sequence is five calls.
pragma solidity ^0.8.0;

contract TestContract {
    uint256 step;
    uint256 noise;

    function first() public {
        require(step == 0);
        step = 1;
    }

    function second() public {
        require(step == 1);
        step = 2;
    }

    function third() public {
        require(step == 2);
        step = 3;
    }

    function fourth() public {
        require(step == 3);
        step = 4;
    }

    function addNoise(uint256 x) public {
        noise += x % 7;
    }

    function fail() public view {
        assert(step != 4);
    }
}
