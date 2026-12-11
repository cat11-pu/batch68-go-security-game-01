package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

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
	order  []string
	cursor int
	stats  ProbeStats
}

// peerEntry is one peer and the state that is not part of its public view.
type peerEntry struct {
	peer PeerView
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
	return errNotImplemented
}

// Limits returns the bounds the ledger was built with.
func (p *ProbeLedger) Limits() ProbeConfig {
	return p.limits
}

// Ticket reports the next logical ticket handed to rounds.
func (p *ProbeLedger) Ticket() uint64 {
	return 0
}

// RegisterPeer records one long-lived connection that became receivable at the
// given time and starts it live with no served heartbeats.
func (p *ProbeLedger) RegisterPeer(peerID, remote string, now int64) (PeerView, error) {
	return PeerView{}, errNotImplemented
}

// UnregisterPeer removes one peer from the ledger regardless of its state.
func (p *ProbeLedger) UnregisterPeer(peerID string) (PeerView, error) {
	return PeerView{}, errNotImplemented
}

// Beat records one heartbeat. The sequence must move strictly forward, the
// timestamp must not move backwards, and the peer must still accept beats.
func (p *ProbeLedger) Beat(peerID string, now int64, seq uint64) (PeerView, error) {
	return PeerView{}, errNotImplemented
}

// PeerOf reports the public view of one peer.
func (p *ProbeLedger) PeerOf(peerID string) (PeerView, bool) {
	return PeerView{}, false
}

// PeerIDs lists every peer in registration order.
func (p *ProbeLedger) PeerIDs() []string {
	return nil
}

// validProbeConfig reports whether the bounds are usable.
func validProbeConfig(limits ProbeConfig) bool {
	return limits.MaxPeers > 0 &&
		limits.MaxProbePerRound > 0 &&
		limits.IdleTimeoutMillis > 0 &&
		limits.MaxMissedProbes > 0
}
