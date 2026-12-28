package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"sync"

	"github.com/crytic/medusa-geth/accounts/abi"
	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa-geth/common/hexutil"
	"github.com/crytic/medusa-geth/core/tracing"
	"github.com/crytic/medusa-geth/core/vm"
	"github.com/crytic/medusa-geth/eth/tracers"
	"github.com/crytic/medusa/chain"
	"github.com/crytic/medusa/chain/types"
	"github.com/crytic/medusa/fuzzing/calls"
	"github.com/crytic/medusa/fuzzing/contracts"
	"github.com/crytic/medusa/fuzzing/valuegeneration"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Per transaction. Apply byte limits before hex encoding and while collecting frames.
const (
	maxReplayFrames = 64
	maxReplayLogs   = 32
	maxReplayBytes  = 4096
	maxReplayReason = 512
)

type replayArgs struct {
	Transactions []transaction `json:"transactions" jsonschema:"Concrete calls in execution order, with all ABI arguments specified"`
	Trace        bool          `json:"trace,omitempty" jsonschema:"Include up to 64 call frames per transaction in entry order"`
}

type replayResult struct {
	Results     []replayCall `json:"results"`
	FailedIndex *int         `json:"failedIndex,omitempty" jsonschema:"Zero-based index of the first failed transaction. Absent on success."`
}

type replayCall struct {
	Contract     string        `json:"contract"`
	Function     string        `json:"function"`
	Success      bool          `json:"success"`
	GasUsed      uint64        `json:"gasUsed"`
	Logs         []replayLog   `json:"logs"`
	ReturnData   string        `json:"returnData,omitempty" jsonschema:"Successful return bytes in hexadecimal"`
	ReturnValues []any         `json:"returnValues,omitempty" jsonschema:"Decoded scalar outputs in Medusa ABI JSON format, when available"`
	RevertReason string        `json:"revertReason,omitempty"`
	Trace        []replayFrame `json:"trace,omitempty"`
	Truncated    bool          `json:"truncated,omitempty" jsonschema:"At least one per-call output limit was reached"`
}

type replayLog struct {
	Address string   `json:"address"`
	Topics  []string `json:"topics"`
	Data    string   `json:"data"`
	Event   string   `json:"event,omitempty"`
}

type replayFrame struct {
	Depth    int    `json:"depth"`
	From     string `json:"from"`
	To       string `json:"to"`
	Selector string `json:"selector,omitempty"`
}

type replayTool struct {
	campaign *campaign
	clone    func() (*chain.TestChain, error)
	mu       sync.Mutex
}

func registerReplay(server *mcp.Server, c *campaign) {
	tool := &replayTool{campaign: c, clone: c.event.CloneChain}
	mcp.AddTool(server, &mcp.Tool{
		Name:        "execute_sequence",
		Description: "Replay concrete calls on a private copy of the initial local chain. Uses the first configured sender and zero value. Stops at the first failure.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)},
	}, tool.execute)
}

func (r *replayTool) execute(ctx context.Context, _ *mcp.CallToolRequest, args replayArgs) (*mcp.CallToolResult, replayResult, error) {
	if !r.mu.TryLock() {
		return nil, replayResult{}, errors.New("another sequence is executing")
	}
	defer r.mu.Unlock()
	release, err := r.campaign.begin()
	if err != nil {
		return nil, replayResult{}, err
	}
	defer release()
	seq, err := r.campaign.decode(args.Transactions, false)
	if err != nil {
		return nil, replayResult{}, err
	}
	senders := r.campaign.f.SenderAddresses()
	if len(senders) == 0 {
		return nil, replayResult{}, errors.New("replay requires a configured sender")
	}
	if err := ctx.Err(); err != nil {
		return nil, replayResult{}, err
	}
	testChain, err := r.clone()
	if err != nil {
		return nil, replayResult{}, err
	}
	defer testChain.Close()

	// Zero delays place all transactions in one pending block. Each observes
	// the previous transaction's state, including the current sender nonce.
	block, err := testChain.PendingBlockCreate()
	if err != nil {
		return nil, replayResult{}, err
	}
	cfg := r.campaign.f.Config().Fuzzing
	result := replayResult{Results: make([]replayCall, 0, len(seq))}
	for i, call := range seq {
		if err := ctx.Err(); err != nil {
			return nil, replayResult{}, err
		}
		target := call.target
		if len(target.Contract.Name())+len(target.Method.Sig) > maxReplayBytes {
			return nil, replayResult{}, fmt.Errorf("transaction %d has an oversized function signature", i)
		}
		if len(testChain.State().GetCode(target.Address)) == 0 {
			return nil, replayResult{}, fmt.Errorf("transaction %d has no deployed target", i)
		}
		abiData := calls.CallMessageDataAbiValues{Method: &target.Method, InputValues: call.args}
		data, err := abiData.Pack()
		if err != nil {
			return nil, replayResult{}, fmt.Errorf("transaction %d: %w", i, err)
		}
		msg := calls.NewCallMessage(senders[0], &target.Address, 0, new(big.Int), cfg.TransactionGasLimit, nil, nil, nil, data)
		msg.SkipNonceChecks = cfg.TestChainConfig.SkipAccountChecks
		msg.SkipFromEOACheck = cfg.TestChainConfig.SkipAccountChecks
		msg.FillFromTestChainProperties(testChain)

		row := replayCall{Contract: target.Contract.Name(), Function: target.Method.Sig, Logs: []replayLog{}}
		var extra []*chain.TestChainTracer
		if args.Trace {
			hooks := &tracing.Hooks{OnEnter: row.enter}
			extra = []*chain.TestChainTracer{{Tracer: &tracers.Tracer{Hooks: hooks}}}
		}
		if err := testChain.PendingBlockAddTx(msg.ToCoreMessage(), extra...); err != nil {
			return nil, replayResult{}, fmt.Errorf("transaction %d: %w", i, err)
		}
		row.record(target, block.MessageResults[i])
		result.Results = append(result.Results, row)
		if !row.Success {
			result.FailedIndex = &i
			break
		}
	}
	return nil, result, ctx.Err()
}

func (r *replayCall) enter(depth int, typ byte, from, to common.Address, input []byte, _ uint64, _ *big.Int) {
	if len(r.Trace) >= maxReplayFrames {
		r.Truncated = true
		return
	}
	frame := replayFrame{Depth: depth, From: from.Hex(), To: to.Hex()}
	if len(input) >= 4 && typ != byte(vm.CREATE) && typ != byte(vm.CREATE2) {
		frame.Selector = hexutil.Encode(input[:4])
	}
	r.Trace = append(r.Trace, frame)
}

func (r *replayCall) record(target contracts.DeployedContractMethod, result *types.MessageResults) {
	contractABI := &target.Contract.CompiledContract().Abi
	r.GasUsed = result.Receipt.GasUsed
	remaining := maxReplayBytes
	for _, log := range result.Receipt.Logs {
		if len(r.Logs) >= maxReplayLogs || len(log.Data) > remaining {
			r.Truncated = true
			break
		}
		remaining -= len(log.Data)
		entry := replayLog{Address: log.Address.Hex(), Topics: []string{}, Data: hexutil.Encode(log.Data)}
		for _, topic := range log.Topics {
			entry.Topics = append(entry.Topics, topic.Hex())
		}
		if log.Address == target.Address && len(log.Topics) > 0 {
			if event, err := contractABI.EventByID(log.Topics[0]); err == nil && !event.Anonymous {
				if len(event.RawName) <= maxReplayReason {
					entry.Event = event.RawName
				} else {
					r.Truncated = true
				}
			}
		}
		r.Logs = append(r.Logs, entry)
	}

	execution := result.ExecutionResult
	data := execution.ReturnData
	r.Success = !execution.Failed()
	if !r.Success {
		reason := execution.Err.Error()
		if len(data) > maxReplayBytes {
			r.Truncated = true
		} else if errors.Is(execution.Err, vm.ErrExecutionReverted) && len(data) >= 4 {
			if decoded, err := abi.UnpackRevert(data); err == nil && decoded != "" {
				reason = decoded
			} else if custom, err := contractABI.ErrorByID([4]byte(data)); err == nil {
				reason = custom.Sig
			}
		}
		if len(reason) > maxReplayReason {
			r.Truncated = true
			reason = reason[:maxReplayReason]
		}
		r.RevertReason = strings.ToValidUTF8(reason, "")
		if r.RevertReason == "" {
			r.RevertReason = vm.ErrExecutionReverted.Error()
		}
		return
	}
	r.recordReturn(target.Method.Outputs, data)
}

func (r *replayCall) recordReturn(outputs abi.Arguments, data []byte) {
	if len(data) > maxReplayBytes {
		r.Truncated = true
		r.ReturnData = hexutil.Encode(data[:maxReplayBytes])
		return
	}
	r.ReturnData = hexutil.Encode(data)
	if len(outputs) == 0 || len(outputs) > len(data)/32 {
		return
	}
	// Nested ABI offsets can expand into much more data than the byte limit.
	// Keep the raw bytes for compound types and decode only scalar outputs.
	for _, output := range outputs {
		switch output.Type.T {
		case abi.ArrayTy, abi.SliceTy, abi.TupleTy:
			return
		}
	}
	values, err := outputs.Unpack(data)
	if err != nil || len(values) != len(outputs) {
		return
	}
	encoded, err := valuegeneration.EncodeJSONArgumentsToSlice(outputs, values)
	if err != nil {
		return
	}
	if raw, err := json.Marshal(encoded); err != nil || len(raw) > maxReplayBytes {
		r.Truncated = true
		return
	}
	r.ReturnValues = encoded
}
