package fuzzing

import (
	"maps"
	"slices"
	"strings"

	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa/chain"
	"github.com/crytic/medusa/chain/types"
	"github.com/crytic/medusa/fuzzing/contracts"
	"github.com/crytic/medusa/fuzzing/report"
)

// previewProperties belongs to one preview. New deployments affect only this copy.
type previewProperties struct {
	tests    []*PropertyTestCase
	deployed map[common.Address]*contracts.Contract
	failed   map[*PropertyTestCase]bool
}

func (s *sequenceSession) previewProperties(tests []TestCase) *previewProperties {
	p := &previewProperties{deployed: maps.Clone(s.deployedContracts), failed: make(map[*PropertyTestCase]bool)}
	for _, test := range tests {
		if property, ok := test.(*PropertyTestCase); ok {
			p.tests = append(p.tests, property)
		}
	}
	slices.SortFunc(p.tests, func(a, b *PropertyTestCase) int {
		return strings.Compare(
			string(contracts.GetContractMethodID(a.targetContract, &a.targetMethod)),
			string(contracts.GetContractMethodID(b.targetContract, &b.targetMethod)),
		)
	})
	return p
}

func (p *previewProperties) check(f *Fuzzer, clone *chain.TestChain, message *types.MessageResults, afterCall int, result *SequenceResult) error {
	if len(p.tests) == 0 {
		return nil
	}
	for _, change := range message.ContractDeploymentChanges {
		contract := change.Contract
		if change.Destroyed || len(clone.State().GetCode(contract.Address)) == 0 {
			delete(p.deployed, contract.Address)
		} else if change.Creation && (!change.DynamicCreation || f.config.Fuzzing.Testing.TestAllContracts) {
			if match := f.contractDefinitions.MatchBytecode(contract.InitBytecode, contract.RuntimeBytecode); match != nil {
				p.deployed[contract.Address] = match
			}
		}
	}
	addresses := slices.SortedFunc(maps.Keys(p.deployed), common.Address.Cmp)
	for _, test := range p.tests {
		if p.failed[test] {
			continue
		}
		for _, address := range addresses {
			if f.ctx.Err() != nil {
				return ErrNoCampaignRunning
			}
			if p.deployed[address] != test.targetContract {
				continue
			}
			method := contracts.DeployedContractMethod{Address: address, Contract: test.targetContract, Method: test.targetMethod}
			// Capture the trace on the same execution that determines the result.
			// Labels are tracer metadata outside StateDB. Keep private labels for
			// this trace without changing those used by the next previewed call.
			labels := clone.Labels
			clone.Labels = maps.Clone(labels)
			failed, trace, err := propertyTestFailed(f, clone, &method, true)
			clone.Labels = labels
			if err != nil {
				return err
			}
			if failed {
				p.failed[test] = true
				result.FailedTests = append(result.FailedTests, SequenceTestFailure{
					ID: test.ID(), Type: report.TestTypeProperty, Name: test.Name(), AfterCall: afterCall, Trace: trace.Call(),
				})
				break
			}
		}
	}
	return nil
}
