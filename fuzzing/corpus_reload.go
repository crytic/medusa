package fuzzing

import (
	"errors"

	"github.com/crytic/medusa-geth/common"
	"github.com/crytic/medusa/fuzzing/corpus"
)

// CorpusImporter enables live mutation seed imports and captures configured
// sender nonces after setup. Call once from a FuzzerStarting subscriber.
func (e FuzzerStartingEvent) CorpusImporter() (*corpus.SequenceImporter, map[common.Address]uint64, error) {
	if e.baseTestChain == nil || e.Fuzzer.corpus == nil {
		return nil, nil, errors.New("campaign setup is unavailable")
	}
	importer, err := e.Fuzzer.corpus.NewSequenceImporter(e.Fuzzer.ctx)
	if err != nil {
		return nil, nil, err
	}
	nonces := make(map[common.Address]uint64, len(e.Fuzzer.senders))
	for _, sender := range e.Fuzzer.senders {
		nonces[sender] = e.baseTestChain.State().GetNonce(sender)
	}
	return importer, nonces, nil
}
