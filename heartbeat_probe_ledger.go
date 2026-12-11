package task

import "strconv"

// ProbeRound inspects at most MaxProbePerRound peers in registration-rotation
// order, starting at the rotating cursor. The probe ring only carries live,
// suspect and half-open peers, so the round never walks retired, draining or
// closed entries and its cost stays bounded by MaxProbePerRound instead of
// the table size. Peers silent longer than IdleTimeoutMillis lose one probe;
// the miss count moves them through suspect, half-open and retired.
func (p *ProbeLedger) ProbeRound(now int64) (ProbeRound, error) {
	if now < 0 {
		return ProbeRound{}, ErrInvalidArgument
	}
	p.mu.Lock()
	defer p.mu.Unlock()

	budget := p.limits.MaxProbePerRound
	if budget > len(p.ring) {
		budget = len(p.ring)
	}
	round := ProbeRound{
		RoundID:  "round-" + strconv.FormatUint(p.ticket, 10),
		Suspect:  make([]string, 0, budget),
		Retired:  make([]string, 0, budget),
		AtMillis: now,
	}
	// Peers retired during this round are removed from the ring only after
	// the walk, so indices used by the walk stay stable.
	var detached []*peerEntry
	start := p.cursor
	for i := 0; i < budget; i++ {
		entry := p.ring[(start+i)%len(p.ring)]
		round.Scanned++
		p.stats.Scanned++
		if now-entry.lastBeat <= p.limits.IdleTimeoutMillis {
			round.Fresh++
			continue
		}
		entry.missed++
		round.Suspect = append(round.Suspect, entry.peerID)
		switch {
		case entry.missed < p.limits.MaxMissedProbes:
			next := stateSuspect
			if entry.missed > 1 {
				next = stateHalfOpen
			}
			p.transition(entry, next)
		default:
			p.transition(entry, stateRetired)
			p.stats.RetiredTotal++
			round.Retired = append(round.Retired, entry.peerID)
			detached = append(detached, entry)
		}
	}
	for _, entry := range detached {
		p.removeFromRing(entry)
	}
	if len(p.ring) > 0 {
		p.cursor = (start + budget) % len(p.ring)
	} else {
		p.cursor = 0
	}
	p.rounds[round.RoundID] = &round
	p.ticket++
	p.stats.Rounds++
	return round, nil
}

// RetirePeer marks one peer as retired so it accepts no further heartbeats.
func (p *ProbeLedger) RetirePeer(peerID string) (PeerView, error) {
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
	p.transition(entry, stateRetired)
	p.removeFromRing(entry)
	p.stats.RetiredTotal++
	return entry.view(), nil
}

// LastBeatOf reports when one peer last delivered a heartbeat.
func (p *ProbeLedger) LastBeatOf(peerID string) (int64, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.peers[peerID]
	if !ok {
		return 0, false
	}
	return entry.lastBeat, true
}

// MissedOf reports how many probes one peer has missed in a row.
func (p *ProbeLedger) MissedOf(peerID string) (int, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.peers[peerID]
	if !ok {
		return 0, false
	}
	return entry.missed, true
}

// StateOf reports the state of one peer.
func (p *ProbeLedger) StateOf(peerID string) (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.peers[peerID]
	if !ok {
		return "", false
	}
	return stateName(entry.state), true
}

// RoundOf reports one recorded probe round.
func (p *ProbeLedger) RoundOf(roundID string) (ProbeRound, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	round, ok := p.rounds[roundID]
	if !ok {
		return ProbeRound{}, false
	}
	return *round, true
}

// LiveCount reports how many peers are live.
func (p *ProbeLedger) LiveCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stats.Live
}

// SuspectCount reports how many peers are suspect or half-open.
func (p *ProbeLedger) SuspectCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stats.Suspect + p.stats.HalfOpen
}
