// This contract returns values which are not present in its source, so they can only be learned at runtime.
contract TestContract {
    uint256 counter;

    function next() public returns (uint256) {
        counter++;
        return uint256(keccak256(abi.encode(counter)));
    }
}
