package task

import "encoding/json"

// DrainPeer moves one peer into the draining state so no new work is bound to
// it while its current links finish.
func (p *ProbeLedger) DrainPeer(peerID string) (PeerView, error) {
	return PeerView{}, errNotImplemented
}

// FinishDrain closes one draining peer once its links are gone.
func (p *ProbeLedger) FinishDrain(peerID string) (PeerView, error) {
	return PeerView{}, errNotImplemented
}

// DrainingCount reports how many peers are draining.
func (p *ProbeLedger) DrainingCount() int {
	return 0
}

// RetiredCount reports how many peers are retired.
func (p *ProbeLedger) RetiredCount() int {
	return 0
}

// Stats reports the counters of the ledger.
func (p *ProbeLedger) Stats() ProbeStats {
	return ProbeStats{}
}

// ExportProbeLedger exports peers, heartbeat sequence, missed probes, rounds
// and counters as an opaque byte string.
func (p *ProbeLedger) ExportProbeLedger() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadProbeLedger replaces the whole ledger state with an export after
// validating the complete payload. A malformed payload leaves the ledger
// untouched.
func (p *ProbeLedger) LoadProbeLedger(data []byte) error {
	return errNotImplemented
}

// probeLedgerSnapshot is the internal form sealed inside the opaque export. It
// carries the scan cursor, every miss count and the round ledger so a loaded
// ledger keeps probing the same peers.
type probeLedgerSnapshot struct {
	Limits ProbeConfig
	Ticket uint64
	Peers  []PeerView
	Rounds []ProbeRound
	Order  []string
	Cursor int
	Stats  ProbeStats
}

// marshalProbeLedgerSnapshot encodes the payload that ExportProbeLedger seals
// into its opaque envelope.
func marshalProbeLedgerSnapshot(snap probeLedgerSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}
