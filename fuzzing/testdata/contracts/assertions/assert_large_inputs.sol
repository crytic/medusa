// This contract has an assertion which fails after a single call with inputs over 1000.
contract TestContract {
    function checkInputs(uint256 x, uint256 y) public {
        assert(x <= 1000 || y <= 1000);
    }
}
