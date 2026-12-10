package task

import (
	"errors"
	"sort"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the BGP flap-damping ledger.
var (
	ErrConfig         = errors.New("invalid bgp config")
	ErrArgument       = errors.New("invalid bgp argument")
	ErrUnknownPeer    = errors.New("unknown bgp peer")
	ErrDuplicatePeer  = errors.New("bgp peer already registered")
	ErrPeerLimit      = errors.New("bgp peer table full")
	ErrUnknownPrefix  = errors.New("unknown bgp prefix")
	ErrPrefixOwned    = errors.New("prefix is held by another peer")
	ErrPrefixLimit    = errors.New("prefix table full")
	ErrPeerGeneration = errors.New("peer generation does not match")
	ErrNotAnnounced   = errors.New("prefix is not announced")
	ErrPenaltyLimit   = errors.New("penalty ledger full of suppressed records")
	ErrSuppressed     = errors.New("prefix is still damped")
	ErrNotSuppressed  = errors.New("prefix is not damped")
	ErrStillDamped    = errors.New("prefix penalty is above the reuse threshold")
	ErrSnapshot       = errors.New("malformed bgp snapshot")
	ErrInvariant      = errors.New("bgp damping ledger invariant violated")
)

// Config bounds one BGP flap-damping ledger. Every bound must be positive and
// the suppression threshold must exceed the reuse threshold.
type Config struct {
	MaxPeers           int   // peers that may be registered at once
	MaxPrefixesPerPeer int   // prefixes one peer may hold
	MaxPenaltyRows     int   // penalty records one peer may hold
	FlapPenalty        int64 // penalty added by one observed flap
	SuppressThreshold  int64 // penalty at which a prefix becomes damped
	ReuseThreshold     int64 // penalty below which a damped prefix may be reused
	MaxScan            int   // entries one operation may inspect
}

// PeerView reports one registered peer.
type PeerView struct {
	Peer       string
	Generation uint64
	Routes     int
	Suppressed int
	Penalties  int
}

// RouteView reports one prefix held by one peer.
type RouteView struct {
	Prefix  string
	Peer    string
	Path    string
	State   string
	Penalty int64
}

// PenaltyView reports the damping record of one prefix.
type PenaltyView struct {
	Prefix     string
	Peer       string
	Penalty    int64
	Suppressed bool
}

// RouteReceipt is the outcome of one accepted announcement.
type RouteReceipt struct {
	Peer     string
	Prefix   string
	Path     string
	State    string
	Penalty  int64
	Scanned  int
	Revision uint64
}

// FlapReceipt is the outcome of one observed flap.
type FlapReceipt struct {
	Peer       string
	Prefix     string
	Penalty    int64
	Suppressed bool
	Scanned    int
	Revision   uint64
}

// ResetReport describes one accepted peer reset.
type ResetReport struct {
	Peer       string
	Generation uint64
	Routes     int
	Penalties  int
	Released   int
	Scanned    int
	Revision   uint64
}

// DecayReport describes one accepted penalty decay pass.
type DecayReport struct {
	Peer       string
	Rounds     int
	Reduced    int64
	Suppressed int
	Scanned    int
	Revision   uint64
}

// PruneReport describes one accepted penalty compaction.
type PruneReport struct {
	Peer       string
	Dropped    int
	Suppressed int
	Scanned    int
	Revision   uint64
}

// ReuseReport describes one released prefix.
type ReuseReport struct {
	Prefix   string
	Peer     string
	Penalty  int64
	Released bool
	Revision uint64
}

// Summary reports the shape of the ledger.
type Summary struct {
	Peers      int
	Routes     int
	Announced  int
	Withdrawn  int
	Suppressed int
	Penalties  int
	Revision   uint64
}

// Stats counts the activity of one ledger.
type Stats struct {
	Peers          int64
	Routes         int64
	Flaps          int64
	Resets         int64
	Decays         int64
	Pruned         int64
	Reused         int64
	Rejected       int64
	Restores       int64
	Scanned        int
	PeersHeld      int
	RoutesHeld     int
	PenaltiesHeld  int
	SuppressedHeld int
	Revision       uint64
}

// routeRow keeps one prefix of one peer.
type routeRow struct {
	prefix string
	peer   string
	path   string
	state  string
}

// penaltyRow keeps one damping record.
type penaltyRow struct {
	prefix  string
	penalty int64
	order   uint64
}

// peerRow keeps one peer, its routes, its penalty records and its generation.
type peerRow struct {
	peer       string
	generation uint64
	routes     map[string]*routeRow
	penalties  map[string]*penaltyRow
}

// suppressionRow keeps one damped prefix. It is a separate index so that an
// announcement never walks the penalty records.
type suppressionRow struct {
	prefix string
	peer   string
}

// BGPFlapDampingLedger arbitrates the peer route table and the suppression
// table. The route side keeps, per peer, the current generation and the held
// prefixes with their announcement state; the damping side keeps the per-peer
// penalty records and the global index of damped prefixes. Both sides share one
// peer cap, one prefix cap, one penalty-row cap, one damping policy, one ledger
// revision and one set of counters.
type BGPFlapDampingLedger struct {
	cfg Config

	mu         sync.Mutex
	revision   uint64
	peers      map[string]*peerRow
	owners     map[string]string
	suppressed map[string]*suppressionRow
	nextOrder  uint64
	lastFlap   FlapReceipt
	lastReset  ResetReport
	lastPrune  PruneReport
	stats      Stats
}

// NewBGPFlapDampingLedger builds an empty ledger with the given bounds.
func NewBGPFlapDampingLedger(cfg Config) *BGPFlapDampingLedger {
	return &BGPFlapDampingLedger{
		cfg:        cfg,
		peers:      make(map[string]*peerRow),
		owners:     make(map[string]string),
		suppressed: make(map[string]*suppressionRow),
	}
}

// Config returns the bounds the ledger was built with.
func (l *BGPFlapDampingLedger) Config() Config {
	return l.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and must not fall below the peers, prefixes or penalty records the
// ledger already holds. A rejected configuration leaves the previous bounds
// untouched.
func (l *BGPFlapDampingLedger) Configure(cfg Config) error {
	return errNotImplemented
}

// Generation reports the current revision of the whole ledger.
func (l *BGPFlapDampingLedger) Generation() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.revision
}

// PeerCount reports how many peers are registered.
func (l *BGPFlapDampingLedger) PeerCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.peers)
}

// Peers lists the registered peers in ascending identifier order.
func (l *BGPFlapDampingLedger) Peers() []PeerView {
	l.mu.Lock()
	defer l.mu.Unlock()
	ids := make([]string, 0, len(l.peers))
	for id := range l.peers {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	views := make([]PeerView, 0, len(ids))
	for _, id := range ids {
		views = append(views, l.peerView(l.peers[id]))
	}
	return views
}

// Peer reports one registered peer.
func (l *BGPFlapDampingLedger) Peer(peer string) (PeerView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.peers[peer]
	if !ok {
		return PeerView{}, false
	}
	return l.peerView(row), true
}

// RouteCount reports how many prefixes one peer holds.
func (l *BGPFlapDampingLedger) RouteCount(peer string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.peers[peer]
	if !ok {
		return 0
	}
	return len(row.routes)
}

// Routes lists the prefixes held by one peer in ascending prefix order.
func (l *BGPFlapDampingLedger) Routes(peer string) []RouteView {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.peers[peer]
	if !ok {
		return nil
	}
	return l.routeViews(row)
}

// Prefix reports one held prefix.
func (l *BGPFlapDampingLedger) Prefix(prefix string) (RouteView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	peer, ok := l.owners[prefix]
	if !ok {
		return RouteView{}, false
	}
	return l.routeView(l.peers[peer].routes[prefix]), true
}

// Penalty reports the damping record of one prefix.
func (l *BGPFlapDampingLedger) Penalty(peer string, prefix string) (PenaltyView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.peers[peer]
	if !ok {
		return PenaltyView{}, false
	}
	record, ok := row.penalties[prefix]
	if !ok {
		return PenaltyView{}, false
	}
	_, damped := l.suppressed[prefix]
	return PenaltyView{Prefix: prefix, Peer: peer, Penalty: record.penalty, Suppressed: damped}, true
}

// Suppressed lists the damped prefixes in ascending order.
func (l *BGPFlapDampingLedger) Suppressed() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	ids := make([]string, 0, len(l.suppressed))
	for prefix := range l.suppressed {
		ids = append(ids, prefix)
	}
	sort.Strings(ids)
	return ids
}

// PendingReuse lists the damped prefixes whose penalty has fallen to the reuse
// threshold, in ascending order.
func (l *BGPFlapDampingLedger) PendingReuse() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	ids := make([]string, 0, len(l.suppressed))
	for prefix := range l.suppressed {
		if l.penaltyOf(prefix) <= l.cfg.ReuseThreshold {
			ids = append(ids, prefix)
		}
	}
	sort.Strings(ids)
	return ids
}

// AddPeer registers one peer. The identifier must be non-empty, must be unique
// and the peer table must still have room. A new peer starts at generation one
// with no routes and no penalty records.
func (l *BGPFlapDampingLedger) AddPeer(peer string) (PeerView, error) {
	return PeerView{}, errNotImplemented
}

// Announce accepts one announcement. The peer must exist, the generation must
// equal the peer's current generation, the path and the prefix must be
// non-empty, the prefix must not be damped and must not be held by another peer,
// and the prefix table must still have room. An accepted announcement marks the
// route announced.
func (l *BGPFlapDampingLedger) Announce(peer string, prefix string, path string, generation uint64) (RouteReceipt, error) {
	return RouteReceipt{}, errNotImplemented
}

// Withdraw accepts one withdrawal. The peer must exist, the generation must
// equal the peer's current generation and the prefix must be held by the peer in
// the announced state.
func (l *BGPFlapDampingLedger) Withdraw(peer string, prefix string, generation uint64) (RouteReceipt, error) {
	return RouteReceipt{}, errNotImplemented
}

// ObserveFlap records one flap. The peer must exist, the generation must equal
// the peer's current generation and the prefix must be held by the peer. The
// recorded penalty grows by the configured flap penalty; crossing the
// suppression threshold adds the prefix to the damping index. A new penalty
// record may evict the oldest record that is not damped; if every record of the
// peer is damped the flap is rejected.
func (l *BGPFlapDampingLedger) ObserveFlap(peer string, prefix string, generation uint64) (FlapReceipt, error) {
	return FlapReceipt{}, errNotImplemented
}

// ResetPeer restarts one peer at the next generation. The requested generation
// must be exactly one step above the current one. An accepted reset marks every
// route of the peer withdrawn, drops every penalty record of the peer and
// releases every damped prefix of the peer.
func (l *BGPFlapDampingLedger) ResetPeer(peer string, generation uint64) (ResetReport, error) {
	return ResetReport{}, errNotImplemented
}

// DecayPenalties halves every penalty record of one peer once per round. Rounds
// must be positive. The report's Reduced is the total penalty removed and
// Suppressed is the number of damped prefixes of the peer.
func (l *BGPFlapDampingLedger) DecayPenalties(peer string, rounds int) (DecayReport, error) {
	return DecayReport{}, errNotImplemented
}

// MarkReusable releases one damped prefix. The prefix must be damped and its
// penalty must have fallen to the reuse threshold; a prefix whose penalty record
// has been compacted away counts as fully decayed.
func (l *BGPFlapDampingLedger) MarkReusable(prefix string) (ReuseReport, error) {
	return ReuseReport{}, errNotImplemented
}

// Prune drops the penalty records of one peer that have decayed to zero and are
// not damped. A pass that drops nothing leaves the revision untouched.
func (l *BGPFlapDampingLedger) Prune(peer string) (PruneReport, error) {
	return PruneReport{}, errNotImplemented
}

// Snapshot exports the whole ledger as opaque bytes.
func (l *BGPFlapDampingLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger with one exported earlier. Bounds, revision,
// peers, generations, routes, penalty records and the damping index are restored
// together; a malformed payload is rejected without changing the current ledger.
func (l *BGPFlapDampingLedger) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the ledger.
func (l *BGPFlapDampingLedger) Validate() error {
	return errNotImplemented
}

// Summary reports the shape of the ledger.
func (l *BGPFlapDampingLedger) Summary() Summary {
	l.mu.Lock()
	defer l.mu.Unlock()
	summary := Summary{
		Peers:      len(l.peers),
		Suppressed: len(l.suppressed),
		Revision:   l.revision,
	}
	for _, row := range l.peers {
		summary.Routes += len(row.routes)
		summary.Penalties += len(row.penalties)
		for _, route := range row.routes {
			if route.state == "announced" {
				summary.Announced++
			} else {
				summary.Withdrawn++
			}
		}
	}
	return summary
}

// Stats reports the counters of the ledger.
func (l *BGPFlapDampingLedger) Stats() Stats {
	l.mu.Lock()
	defer l.mu.Unlock()
	stats := l.stats
	stats.PeersHeld = len(l.peers)
	stats.RoutesHeld = 0
	stats.PenaltiesHeld = 0
	for _, row := range l.peers {
		stats.RoutesHeld += len(row.routes)
		stats.PenaltiesHeld += len(row.penalties)
	}
	stats.SuppressedHeld = len(l.suppressed)
	stats.Revision = l.revision
	return stats
}

// LastFlap reports the most recent accepted flap.
func (l *BGPFlapDampingLedger) LastFlap() FlapReceipt {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastFlap
}

// LastReset reports the most recent accepted reset.
func (l *BGPFlapDampingLedger) LastReset() ResetReport {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastReset
}

// LastPrune reports the most recent penalty compaction.
func (l *BGPFlapDampingLedger) LastPrune() PruneReport {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastPrune
}

func (l *BGPFlapDampingLedger) peerView(row *peerRow) PeerView {
	view := PeerView{Peer: row.peer, Generation: row.generation, Routes: len(row.routes), Penalties: len(row.penalties)}
	for prefix := range row.routes {
		if _, ok := l.suppressed[prefix]; ok {
			view.Suppressed++
		}
	}
	return view
}

func (l *BGPFlapDampingLedger) routeView(row *routeRow) RouteView {
	return RouteView{
		Prefix:  row.prefix,
		Peer:    row.peer,
		Path:    row.path,
		State:   row.state,
		Penalty: l.penaltyOf(row.prefix),
	}
}

func (l *BGPFlapDampingLedger) routeViews(row *peerRow) []RouteView {
	prefixes := make([]string, 0, len(row.routes))
	for prefix := range row.routes {
		prefixes = append(prefixes, prefix)
	}
	sort.Strings(prefixes)
	views := make([]RouteView, 0, len(prefixes))
	for _, prefix := range prefixes {
		views = append(views, l.routeView(row.routes[prefix]))
	}
	return views
}

func (l *BGPFlapDampingLedger) penaltyOf(prefix string) int64 {
	peer, ok := l.owners[prefix]
	if !ok {
		return 0
	}
	row, ok := l.peers[peer]
	if !ok {
		return 0
	}
	record, ok := row.penalties[prefix]
	if !ok {
		return 0
	}
	return record.penalty
}
