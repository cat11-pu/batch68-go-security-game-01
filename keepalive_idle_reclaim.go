package task

import (
	"errors"
	"sync"
)

// Errors reported by the probe ledger.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrPeerExists      = errors.New("peer already registered")
	ErrPeerNotFound    = errors.New("peer not found")
	ErrPeerCap         = errors.New("peer capacity exhausted")
	ErrPeerRetired     = errors.New("peer is retired")
	ErrPeerClosed      = errors.New("peer is closed")
	ErrPeerDraining    = errors.New("peer is draining")
	ErrNotDraining     = errors.New("peer is not draining")
	ErrStaleBeat       = errors.New("heartbeat is stale")
	ErrBadLedger       = errors.New("malformed ledger")
)

// Peer states kept by the ledger.
const (
	PeerLive     = "live"
	PeerSuspect  = "suspect"
	PeerHalfOpen = "half-open"
	PeerDraining = "draining"
	PeerRetired  = "retired"
	PeerClosed   = "closed"
)

// state codes are the compact internal form of the public Peer* state names.
// Only live, suspect and half-open peers stay probeable; draining, retired and
// closed peers leave the probe ring and never return to it.
const (
	stateLive int8 = iota + 1
	stateSuspect
	stateHalfOpen
	stateDraining
	stateRetired
	stateClosed
)

func stateName(state int8) string {
	switch state {
	case stateLive:
		return PeerLive
	case stateSuspect:
		return PeerSuspect
	case stateHalfOpen:
		return PeerHalfOpen
	case stateDraining:
		return PeerDraining
	case stateRetired:
		return PeerRetired
	case stateClosed:
		return PeerClosed
	default:
		return ""
	}
}

func stateCode(state string) (int8, bool) {
	switch state {
	case PeerLive:
		return stateLive, true
	case PeerSuspect:
		return stateSuspect, true
	case PeerHalfOpen:
		return stateHalfOpen, true
	case PeerDraining:
		return stateDraining, true
	case PeerRetired:
		return stateRetired, true
	case PeerClosed:
		return stateClosed, true
	default:
		return 0, false
	}
}

// probeable reports whether a probe round may inspect the state.
func probeable(state int8) bool {
	return state == stateLive || state == stateSuspect || state == stateHalfOpen
}

// ProbeConfig bounds one probe ledger. MaxProbePerRound is the number of
// peers one round may inspect, IdleTimeoutMillis the silence after which a
// peer starts losing probes, and MaxMissedProbes the miss count that retires
// it.
type ProbeConfig struct {
	MaxPeers          int
	MaxProbePerRound  int
	IdleTimeoutMillis int64
	MaxMissedProbes   int
}

// PeerView is the externally visible state of one long-lived connection.
type PeerView struct {
	PeerID   string
	Remote   string
	State    string
	LastBeat int64
	Missed   int
	Seq      uint64
}

// ProbeRound is the outcome of one probe pass. Fresh counts the peers that
// beat recently enough to stay untouched.
type ProbeRound struct {
	RoundID  string
	Scanned  int
	Fresh    int
	Suspect  []string
	Retired  []string
	AtMillis int64
}

// ProbeStats counts the activity of one ledger.
type ProbeStats struct {
	Peers        int
	Live         int
	Suspect      int
	HalfOpen     int
	Draining     int
	Retired      int
	Closed       int
	Beats        int64
	StaleBeats   int64
	Rounds       int64
	Scanned      int64
	RetiredTotal int64
	ClosedTotal  int64
	Rejected     int64
}

// ProbeLedger tracks long-lived connections, their heartbeat sequence and the
// missed-probe count that drives retirement.
type ProbeLedger struct {
	limits ProbeConfig
	mu     sync.Mutex
	ticket uint64
	peers  map[string]*peerEntry
	rounds map[string]*ProbeRound
	order  []*peerEntry
	ring   []*peerEntry
	cursor int
	stats  ProbeStats
}

// peerEntry is one peer and the state that is not part of its public view.
// ringPos is the index inside the probe ring, or -1 once the peer leaves it.
type peerEntry struct {
	peerID   string
	remote   string
	state    int8
	ringPos  int
	lastBeat int64
	missed   int
	seq      uint64
}

func (e *peerEntry) view() PeerView {
	return PeerView{
		PeerID:   e.peerID,
		Remote:   e.remote,
		State:    stateName(e.state),
		LastBeat: e.lastBeat,
		Missed:   e.missed,
		Seq:      e.seq,
	}
}

// NewProbeLedger builds an empty ledger with the given bounds.
func NewProbeLedger(limits ProbeConfig) *ProbeLedger {
	return &ProbeLedger{
		limits: limits,
		ticket: 1,
		peers:  make(map[string]*peerEntry),
		rounds: make(map[string]*ProbeRound),
	}
}

// ApplyLimits replaces the bounds of the ledger. Every bound must be positive;
// a rejected update leaves the previous bounds in place.
func (p *ProbeLedger) ApplyLimits(limits ProbeConfig) error {
	if !validProbeConfig(limits) {
		return ErrInvalidArgument
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.limits = limits
	return nil
}

// Limits returns the bounds the ledger was built with.
func (p *ProbeLedger) Limits() ProbeConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.limits
}

// Ticket reports the next logical ticket handed to rounds.
func (p *ProbeLedger) Ticket() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ticket
}

// RegisterPeer records one long-lived connection that became receivable at the
// given time and starts it live with no served heartbeats.
func (p *ProbeLedger) RegisterPeer(peerID, remote string, now int64) (PeerView, error) {
	if peerID == "" || remote == "" || now < 0 {
		return PeerView{}, ErrInvalidArgument
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.peers[peerID]; ok {
		return PeerView{}, ErrPeerExists
	}
	if len(p.peers) >= p.limits.MaxPeers {
		return PeerView{}, ErrPeerCap
	}
	entry := &peerEntry{
		peerID:   peerID,
		remote:   remote,
		state:    stateLive,
		lastBeat: now,
		ringPos:  len(p.ring),
	}
	p.peers[peerID] = entry
	p.order = append(p.order, entry)
	p.ring = append(p.ring, entry)
	p.stats.Peers++
	p.stats.Live++
	return entry.view(), nil
}

// UnregisterPeer removes one peer from the ledger regardless of its state.
func (p *ProbeLedger) UnregisterPeer(peerID string) (PeerView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.peers[peerID]
	if !ok {
		return PeerView{}, ErrPeerNotFound
	}
	removed := entry.view()
	delete(p.peers, peerID)
	for i, candidate := range p.order {
		if candidate == entry {
			p.order = append(p.order[:i], p.order[i+1:]...)
			break
		}
	}
	p.removeFromRing(entry)
	p.bumpState(entry.state, -1)
	p.stats.Peers--
	return removed, nil
}

// Beat records one heartbeat. The sequence must move strictly forward, the
// timestamp must not move backwards, and the peer must still accept beats.
func (p *ProbeLedger) Beat(peerID string, now int64, seq uint64) (PeerView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if now < 0 || seq == 0 {
		p.stats.Rejected++
		return PeerView{}, ErrInvalidArgument
	}
	entry, ok := p.peers[peerID]
	if !ok {
		p.stats.Rejected++
		return PeerView{}, ErrPeerNotFound
	}
	switch entry.state {
	case stateRetired:
		p.stats.Rejected++
		return PeerView{}, ErrPeerRetired
	case stateClosed:
		p.stats.Rejected++
		return PeerView{}, ErrPeerClosed
	case stateDraining:
		p.stats.Rejected++
		return PeerView{}, ErrPeerDraining
	}
	if seq <= entry.seq || now < entry.lastBeat {
		p.stats.StaleBeats++
		p.stats.Rejected++
		return PeerView{}, ErrStaleBeat
	}
	entry.seq = seq
	entry.lastBeat = now
	if entry.state != stateLive || entry.missed != 0 {
		p.transition(entry, stateLive)
		entry.missed = 0
	}
	p.stats.Beats++
	return entry.view(), nil
}

// PeerOf reports the public view of one peer.
func (p *ProbeLedger) PeerOf(peerID string) (PeerView, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.peers[peerID]
	if !ok {
		return PeerView{}, false
	}
	return entry.view(), true
}

// PeerIDs lists every peer in registration order.
func (p *ProbeLedger) PeerIDs() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	ids := make([]string, len(p.order))
	for i, entry := range p.order {
		ids[i] = entry.peerID
	}
	return ids
}

// transition moves one peer to another state while keeping the per-state
// tallies aligned with the peer table.
func (p *ProbeLedger) transition(entry *peerEntry, next int8) {
	if entry.state == next {
		return
	}
	p.bumpState(entry.state, -1)
	entry.state = next
	p.bumpState(next, 1)
}

// removeFromRing drops one peer from the probe ring in constant time. Only
// non-probeable peers ever leave, and none of them ever come back, so the
// ring stays the exact set of peers a probe round is allowed to inspect.
func (p *ProbeLedger) removeFromRing(entry *peerEntry) {
	pos := entry.ringPos
	if pos < 0 {
		return
	}
	last := len(p.ring) - 1
	if pos != last {
		swapped := p.ring[last]
		p.ring[pos] = swapped
		swapped.ringPos = pos
	}
	p.ring[last] = nil
	p.ring = p.ring[:last]
	entry.ringPos = -1
	if p.cursor >= len(p.ring) {
		p.cursor = 0
	}
}

// bumpState keeps the per-state tallies and the peer table on one ledger:
// every state transition must pass through it so the counts can never drift.
func (p *ProbeLedger) bumpState(state int8, delta int) {
	switch state {
	case stateLive:
		p.stats.Live += delta
	case stateSuspect:
		p.stats.Suspect += delta
	case stateHalfOpen:
		p.stats.HalfOpen += delta
	case stateDraining:
		p.stats.Draining += delta
	case stateRetired:
		p.stats.Retired += delta
	case stateClosed:
		p.stats.Closed += delta
	}
}

// validProbeConfig reports whether the bounds are usable.
func validProbeConfig(limits ProbeConfig) bool {
	return limits.MaxPeers > 0 &&
		limits.MaxProbePerRound > 0 &&
		limits.IdleTimeoutMillis > 0 &&
		limits.MaxMissedProbes > 0
}
