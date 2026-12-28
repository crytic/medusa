package mcpserver

import (
	"errors"
	"slices"
	"sync"

	"github.com/crytic/medusa-geth/accounts/abi"
	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa/fuzzing"
	"github.com/crytic/medusa/fuzzing/contracts"
	"github.com/crytic/medusa/utils"
)

// A campaign resolves calls against the setup deployments, never a live worker.
type campaign struct {
	f         *fuzzing.Fuzzer
	event     fuzzing.FuzzerStartingEvent
	targets   map[string]*contracts.Contract
	addresses map[string]common.Address

	mu      sync.RWMutex
	stopped bool
}

func newCampaign(event fuzzing.FuzzerStartingEvent) *campaign {
	c := &campaign{
		f:         event.Fuzzer,
		event:     event,
		targets:   make(map[string]*contracts.Contract),
		addresses: event.DeployedContracts(),
	}
	cfg := c.f.Config().Fuzzing
	if c.addresses == nil {
		c.addresses = make(map[string]common.Address)
	}
	// Genesis mappings are address -> name. Multiple addresses for the same
	// name cannot be selected unambiguously by a transaction.
	ambiguous := make(map[string]bool)
	for raw, name := range cfg.TestChainConfig.GenesisContractMappings {
		addr, err := utils.HexStringToAddress(raw)
		if prev, ok := c.addresses[name]; err != nil || ok && prev != addr {
			ambiguous[name] = true
		}
		c.addresses[name] = addr
	}
	for name := range ambiguous {
		delete(c.addresses, name)
	}
	definitions := c.f.ContractDefinitions()
	for _, name := range cfg.TargetContracts {
		if _, ok := c.addresses[name]; !ok {
			continue
		}
		for _, def := range definitions {
			if def.Name() == name {
				c.targets[name] = def
				break // Standard setup deploys the first matching definition.
			}
		}
	}

	c.f.Events.FuzzerStopping.Subscribe(func(fuzzing.FuzzerStoppingEvent) error {
		c.stop()
		return nil
	})
	return c
}

// begin admits an operation until release. A pending stop prevents further
// admissions while waiting for active operations to finish before reporting.
func (c *campaign) begin() (release func(), err error) {
	if !c.mu.TryRLock() {
		return nil, errors.New("campaign is stopping")
	}
	if c.stopped || c.event.StopRequested() {
		c.mu.RUnlock()
		return nil, errors.New("campaign is stopping")
	}
	cfg := c.f.Config().Fuzzing.TestChainConfig
	if cfg.ForkConfig.ForkModeEnabled || cfg.CheatCodeConfig.EnableFFI {
		c.mu.RUnlock()
		return nil, errors.New("operation unavailable with fork mode or FFI enabled")
	}
	return c.mu.RUnlock, nil
}

func (c *campaign) stop() {
	c.mu.Lock()
	c.stopped = true
	c.mu.Unlock()
}

func (c *campaign) resolve(contract, function string, fuzzable bool) (contracts.DeployedContractMethod, error) {
	var match contracts.DeployedContractMethod
	for name, def := range c.targets {
		if contract != "" && contract != name {
			continue
		}
		for _, method := range def.CompiledContract().Abi.Methods {
			if function == "" || function != method.Sig && function != method.RawName {
				continue
			}
			if match.Contract != nil {
				return contracts.DeployedContractMethod{}, errors.New("ambiguous function, specify contract and canonical signature")
			}
			match = contracts.DeployedContractMethod{Address: c.addresses[name], Contract: def, Method: method}
		}
	}
	if match.Contract == nil {
		return match, errors.New("unknown function or unavailable deployment, use a configured target and canonical signature")
	}
	if fuzzable && (match.Method.IsConstant() && !c.f.Config().Fuzzing.Testing.TestViewMethods ||
		!slices.ContainsFunc(match.Contract.AssertionTestMethods, func(m abi.Method) bool { return m.Sig == match.Method.Sig })) {
		return contracts.DeployedContractMethod{}, errors.New("function is excluded from fuzzing")
	}
	return match, nil
}
