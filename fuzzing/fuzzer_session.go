package fuzzing

import (
	"errors"
	"slices"
	"strings"
	"sync"

	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa/chain"
	fuzzerTypes "github.com/crytic/medusa/fuzzing/contracts"
)

// ErrNoCampaignRunning is returned when an operation needs a running fuzzing campaign and there is none.
var ErrNoCampaignRunning = errors.New("no fuzzing campaign is running")

// sequenceSession holds the read-only starting state shared by the campaign's workers.
type sequenceSession struct {
	// testsReady is set after built-in test registration, under sessionLock.
	testsReady bool
	// active counts previews using the campaign's starting state outside sessionLock.
	active            sync.WaitGroup
	base              *chain.TestChain
	deployedContracts map[common.Address]*fuzzerTypes.Contract
	// initialContracts is the coverage address set before adding genesis mappings, as in a worker.
	initialContracts map[common.Address]struct{}
}

// acquireSession pins the campaign until the caller invokes active.Done. Chain events
// can call back into the fuzzer, so sessionLock must be released before cloning or executing.
func (f *Fuzzer) acquireSession() (*sequenceSession, error) {
	f.sessionLock.Lock()
	defer f.sessionLock.Unlock()
	if f.session == nil || !f.session.testsReady {
		return nil, ErrNoCampaignRunning
	}
	s, err := f.currentSessionLocked()
	if err != nil {
		return nil, err
	}
	s.active.Add(1)
	return s, nil
}

// currentSessionLocked resolves the initial targets once per campaign. The caller must hold sessionLock.
func (f *Fuzzer) currentSessionLocked() (*sequenceSession, error) {
	s := f.session
	if s == nil || f.ctx.Err() != nil {
		return nil, ErrNoCampaignRunning
	}
	if s.deployedContracts != nil {
		return s, nil
	}

	// Follow deployment events in commit order using the same target scope as a worker.
	deployed := make(map[common.Address]*fuzzerTypes.Contract)
	for _, block := range s.base.CommittedBlocks() {
		for _, message := range block.MessageResults {
			for _, change := range message.ContractDeploymentChanges {
				contract := change.Contract
				if change.Creation {
					if change.DynamicCreation && !f.config.Fuzzing.Testing.TestAllContracts {
						continue
					}
					match := f.contractDefinitions.MatchBytecode(contract.InitBytecode, contract.RuntimeBytecode)
					if match != nil {
						deployed[contract.Address] = match
					}
				} else if change.Destroyed {
					delete(deployed, contract.Address)
				}
			}
		}
	}
	// A constructor can self-destruct before its creation finishes. Only the
	// committed state tells us whether the target still has runtime code.
	for address := range deployed {
		if len(s.base.State().GetCode(address)) == 0 {
			delete(deployed, address)
		}
	}
	if f.config.Fuzzing.CoverageEnabled {
		s.initialContracts = make(map[common.Address]struct{}, len(deployed))
		for address := range deployed {
			s.initialContracts[address] = struct{}{}
		}
	}
	if err := f.applyGenesisContractMappings(deployed); err != nil {
		return nil, err
	}
	s.deployedContracts = deployed
	return s, nil
}

// DeployedContract describes a contract deployed on the chain every call sequence starts from.
type DeployedContract struct {
	// Name is the name of the contract.
	Name string `json:"name"`

	// Address is the address the contract is deployed at, as a hex string.
	Address string `json:"address"`

	// Methods are the signatures of the methods of the contract, sorted, with their state mutability.
	Methods []DeployedContractMethod `json:"methods"`
}

// DeployedContractMethod describes a method of a DeployedContract.
type DeployedContractMethod struct {
	// Signature is the signature of the method, e.g. "transfer(address,uint256)".
	Signature string `json:"signature"`

	// StateMutability is the state mutability of the method: "pure", "view", "nonpayable" or "payable".
	StateMutability string `json:"stateMutability"`
}

// deployed describes the contracts deployed on the session's chain, sorted by name then address.
func (s *sequenceSession) deployed() []DeployedContract {
	deployedContracts := make([]DeployedContract, 0, len(s.deployedContracts))
	for address, contract := range s.deployedContracts {
		deployedContract := DeployedContract{Name: contract.Name(), Address: address.Hex(), Methods: make([]DeployedContractMethod, 0)}
		for _, method := range contract.CompiledContract().Abi.Methods {
			deployedContract.Methods = append(deployedContract.Methods, DeployedContractMethod{Signature: method.Sig, StateMutability: method.StateMutability})
		}
		slices.SortFunc(deployedContract.Methods, func(a, b DeployedContractMethod) int { return strings.Compare(a.Signature, b.Signature) })
		deployedContracts = append(deployedContracts, deployedContract)
	}
	slices.SortFunc(deployedContracts, func(a, b DeployedContract) int {
		if byName := strings.Compare(a.Name, b.Name); byName != 0 {
			return byName
		}
		return strings.Compare(a.Address, b.Address)
	})
	return deployedContracts
}

// DeployedContracts lists the matched targets in the starting state, sorted by name and address.
// Constructor-created contracts are included when testAllContracts is enabled. Each result is a
// separate snapshot. Returns ErrNoCampaignRunning before setup completes or after cancellation.
func (f *Fuzzer) DeployedContracts() ([]DeployedContract, error) {
	f.sessionLock.Lock()
	defer f.sessionLock.Unlock()
	session, err := f.currentSessionLocked()
	if err != nil {
		return nil, err
	}
	return session.deployed(), nil
}
