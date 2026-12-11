package task

import "encoding/json"

// DrainPeer moves one peer into the draining state so no new work is bound to
// it while its current links finish.
func (p *ProbeLedger) DrainPeer(peerID string) (PeerView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.peers[peerID]
	if !ok {
		return PeerView{}, ErrPeerNotFound
	}
	switch entry.state {
	case stateRetired, stateClosed:
		return PeerView{}, ErrPeerRetired
	case stateDraining:
		return PeerView{}, ErrPeerDraining
	}
	p.transition(entry, stateDraining)
	p.removeFromRing(entry)
	return entry.view(), nil
}

// FinishDrain closes one draining peer once its links are gone.
func (p *ProbeLedger) FinishDrain(peerID string) (PeerView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.peers[peerID]
	if !ok {
		return PeerView{}, ErrPeerNotFound
	}
	if entry.state != stateDraining {
		return PeerView{}, ErrNotDraining
	}
	p.transition(entry, stateClosed)
	p.stats.ClosedTotal++
	return entry.view(), nil
}

// DrainingCount reports how many peers are draining.
func (p *ProbeLedger) DrainingCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stats.Draining
}

// RetiredCount reports how many peers are retired.
func (p *ProbeLedger) RetiredCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stats.Retired
}

// Stats reports the counters of the ledger.
func (p *ProbeLedger) Stats() ProbeStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stats
}

// ExportProbeLedger exports peers, heartbeat sequence, missed probes, rounds
// and counters as an opaque byte string.
func (p *ProbeLedger) ExportProbeLedger() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	snap := probeLedgerSnapshot{
		Limits: p.limits,
		Ticket: p.ticket,
		Peers:  make([]PeerView, 0, len(p.order)),
		Rounds: make([]ProbeRound, 0, len(p.rounds)),
		Order:  make([]string, len(p.order)),
		Cursor: p.cursor,
		Stats:  p.stats,
	}
	for i, entry := range p.order {
		snap.Peers = append(snap.Peers, entry.view())
		snap.Order[i] = entry.peerID
	}
	for _, round := range p.rounds {
		snap.Rounds = append(snap.Rounds, *round)
	}
	return marshalProbeLedgerSnapshot(snap)
}

// LoadProbeLedger replaces the whole ledger state with an export after
// validating the complete payload. A malformed payload leaves the ledger
// untouched.
func (p *ProbeLedger) LoadProbeLedger(data []byte) error {
	var snap probeLedgerSnapshot
	if len(data) == 0 || json.Unmarshal(data, &snap) != nil {
		return ErrBadLedger
	}
	if err := validateSnapshot(snap); err != nil {
		return err
	}

	peers := make(map[string]*peerEntry, len(snap.Peers))
	order := make([]*peerEntry, 0, len(snap.Peers))
	var ring []*peerEntry
	for _, view := range snap.Peers {
		code, _ := stateCode(view.State)
		entry := &peerEntry{
			peerID:   view.PeerID,
			remote:   view.Remote,
			state:    code,
			lastBeat: view.LastBeat,
			missed:   view.Missed,
			seq:      view.Seq,
			ringPos:  -1,
		}
		peers[entry.peerID] = entry
		order = append(order, entry)
		if probeable(code) {
			entry.ringPos = len(ring)
			ring = append(ring, entry)
		}
	}
	rounds := make(map[string]*ProbeRound, len(snap.Rounds))
	for _, round := range snap.Rounds {
		rounds[round.RoundID] = &round
	}
	cursor := snap.Cursor
	if len(ring) == 0 {
		cursor = 0
	} else if cursor >= len(ring) {
		cursor = cursor % len(ring)
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.limits = snap.Limits
	p.ticket = snap.Ticket
	p.peers = peers
	p.rounds = rounds
	p.order = order
	p.ring = ring
	p.cursor = cursor
	p.stats = snap.Stats
	return nil
}

// validateSnapshot checks every field of an export before it can replace the
// live ledger, including recomputing the per-state tallies from the peer
// table so counts and peers always stay on one ledger.
func validateSnapshot(snap probeLedgerSnapshot) error {
	if !validProbeConfig(snap.Limits) {
		return ErrBadLedger
	}
	if snap.Ticket == 0 {
		return ErrBadLedger
	}
	if len(snap.Peers) != len(snap.Order) {
		return ErrBadLedger
	}
	if snap.Cursor < 0 || snap.Cursor > len(snap.Order) {
		return ErrBadLedger
	}
	if len(snap.Peers) > snap.Limits.MaxPeers {
		return ErrBadLedger
	}

	seen := make(map[string]struct{}, len(snap.Peers))
	var counts ProbeStats
	probeablePeers := 0
	for i, peer := range snap.Peers {
		if peer.PeerID == "" || peer.Remote == "" || peer.LastBeat < 0 {
			return ErrBadLedger
		}
		if _, dup := seen[peer.PeerID]; dup {
			return ErrBadLedger
		}
		seen[peer.PeerID] = struct{}{}
		if snap.Order[i] != peer.PeerID {
			return ErrBadLedger
		}
		if peer.Missed < 0 {
			return ErrBadLedger
		}
		code, ok := stateCode(peer.State)
		if !ok {
			return ErrBadLedger
		}
		if probeable(code) {
			probeablePeers++
		}
		switch code {
		case stateLive:
			counts.Live++
		case stateSuspect:
			counts.Suspect++
		case stateHalfOpen:
			counts.HalfOpen++
		case stateDraining:
			counts.Draining++
		case stateRetired:
			counts.Retired++
		case stateClosed:
			counts.Closed++
		}
	}
	counts.Peers = len(snap.Peers)
	if probeablePeers > 0 && snap.Cursor > probeablePeers {
		return ErrBadLedger
	}

	roundIDs := make(map[string]struct{}, len(snap.Rounds))
	for _, round := range snap.Rounds {
		if round.RoundID == "" {
			return ErrBadLedger
		}
		if _, dup := roundIDs[round.RoundID]; dup {
			return ErrBadLedger
		}
		roundIDs[round.RoundID] = struct{}{}
		if round.AtMillis < 0 || round.Scanned < 0 || round.Fresh < 0 ||
			round.Scanned > snap.Limits.MaxProbePerRound {
			return ErrBadLedger
		}
		// Every non-fresh inspection is listed; a retirement is also a miss,
		// so retired ids are a subset of the suspect list.
		if round.Fresh+len(round.Suspect) != round.Scanned {
			return ErrBadLedger
		}
		if len(round.Retired) > len(round.Suspect) {
			return ErrBadLedger
		}
	}
	if int64(len(snap.Rounds)) != snap.Stats.Rounds {
		return ErrBadLedger
	}

	if snap.Stats.Peers != counts.Peers ||
		snap.Stats.Live != counts.Live ||
		snap.Stats.Suspect != counts.Suspect ||
		snap.Stats.HalfOpen != counts.HalfOpen ||
		snap.Stats.Draining != counts.Draining ||
		snap.Stats.Retired != counts.Retired ||
		snap.Stats.Closed != counts.Closed ||
		snap.Stats.Beats < 0 || snap.Stats.StaleBeats < 0 ||
		snap.Stats.Scanned < 0 || snap.Stats.RetiredTotal < 0 ||
		snap.Stats.ClosedTotal < 0 || snap.Stats.Rejected < 0 {
		return ErrBadLedger
	}
	return nil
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
