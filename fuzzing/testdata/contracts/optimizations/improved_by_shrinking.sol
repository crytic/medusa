// This contract has an optimization test whose value is improved by shrinking the inputs of the call sequence.
contract TestContract {
    int256 value;

    function set(uint64[12] calldata inputs) public {
        uint256 sum;
        for (uint256 i = 0; i < inputs.length; i++) {
            sum += inputs[i];
        }
        value = 1e24 - int256(sum);
    }

    function optimize_value() public view returns (int256) {
        return value;
    }
}
