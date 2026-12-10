package task

import (
	"errors"
	"sort"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the verifiable random beacon ledger.
var (
	ErrConfig          = errors.New("invalid beacon config")
	ErrArgument        = errors.New("invalid beacon argument")
	ErrUnknownClient   = errors.New("unknown beacon client")
	ErrDuplicateClient = errors.New("beacon client already registered")
	ErrClientLimit     = errors.New("beacon client table full")
	ErrWatchLimit      = errors.New("beacon watch table full")
	ErrWatchPast       = errors.New("round is not a future round")
	ErrDuplicateWatch  = errors.New("round is already watched by the client")
	ErrUnknownKey      = errors.New("unknown beacon key generation")
	ErrKeyOrder        = errors.New("beacon key generation must advance one step")
	ErrKeyHistory      = errors.New("beacon key history full")
	ErrUnknownRound    = errors.New("unknown beacon round")
	ErrRoundOrder      = errors.New("round must follow the current chain head")
	ErrRoundLimit      = errors.New("beacon round table full")
	ErrDuplicateRound  = errors.New("beacon round already committed")
	ErrUnknownTicket   = errors.New("unknown append ticket")
	ErrDuplicateTicket = errors.New("beacon round already has an open ticket")
	ErrTicketClosed    = errors.New("append ticket already closed")
	ErrKeyStale        = errors.New("append ticket is bound to an older key generation")
	ErrChainMismatch   = errors.New("append ticket chain head changed")
	ErrSnapshot        = errors.New("malformed beacon snapshot")
	ErrInvariant       = errors.New("beacon ledger invariant violated")
)

// Config bounds one verifiable random beacon ledger. Every bound must be
// positive.
type Config struct {
	MaxRounds     int // committed round records the ledger may hold
	MaxClients    int // clients that may be registered at once
	MaxWatches    int // future rounds one client may watch
	MaxKeyHistory int // beacon key generations the ledger may hold
	MaxScan       int // entries one operation may inspect
}

// KeyView reports one beacon key generation.
type KeyView struct {
	KeyGen uint64
	Rounds int
	Active bool
}

// RoundView reports one committed beacon round.
type RoundView struct {
	Round     uint64
	Prev      uint64
	KeyGen    uint64
	Signature int
	Verified  bool
}

// AppendTicket is one prepared chain append.
type AppendTicket struct {
	Ticket string
	Round  uint64
	KeyGen uint64
	Prev   uint64
}

// AppendReceipt is the outcome of one committed append.
type AppendReceipt struct {
	Round    uint64
	Prev     uint64
	KeyGen   uint64
	Head     uint64
	Scanned  int
	Revision uint64
}

// WatchView reports one client watch on a future round.
type WatchView struct {
	Client    string
	Round     uint64
	KeyGen    uint64
	Delivered bool
}

// ClientView reports one registered beacon client and its cache.
type ClientView struct {
	Client    string
	Watches   int
	Stale     int
	Delivered int64
}

// VerifyReport is the outcome of one chain check.
type VerifyReport struct {
	Round   uint64
	KeyGen  uint64
	Rounds  int
	Valid   bool
	Scanned int
}

// DeliveryReport is the outcome of one round delivery pass.
type DeliveryReport struct {
	Round     uint64
	Delivered int
	Dropped   int
	Scanned   int
	Revision  uint64
}

// Summary reports the shape of the ledger.
type Summary struct {
	Rounds   int
	Clients  int
	Watches  int
	Keys     int
	Head     uint64
	Revision uint64
}

// Stats counts the activity of one ledger.
type Stats struct {
	Rotations   int64
	Appends     int64
	Verifies    int64
	Delivered   int64
	Clients     int64
	Rejected    int64
	Restores    int64
	RoundsHeld  int
	ClientsHeld int
	WatchesHeld int
	KeysHeld    int
	Scanned     int
	Revision    uint64
}

// keyRow keeps one beacon key generation and the rounds it signed.
type keyRow struct {
	keyGen uint64
	rounds int
	active bool
}

// roundRow keeps one committed round of the signature chain.
type roundRow struct {
	round     uint64
	prev      uint64
	keyGen    uint64
	signature int
}

// ticketRow keeps one prepared but not yet committed append.
type ticketRow struct {
	ticket string
	round  uint64
	keyGen uint64
	prev   uint64
	open   bool
}

// watchRow keeps one client's interest in one future round.
type watchRow struct {
	round     uint64
	keyGen    uint64
	delivered bool
}

// clientRow keeps one client and its future-round cache.
type clientRow struct {
	client    string
	watches   map[uint64]*watchRow
	delivered int64
}

// BeaconLedger arbitrates the round chain and the client cache. The chain side
// keeps the committed rounds, the current chain head, the signing key
// generations and the open append tickets; the cache side keeps the registered
// clients and their watches on future rounds. Both sides share one round cap,
// one client cap, one watch cap, one key-history cap, one revision and one set
// of counters.
type BeaconLedger struct {
	cfg Config

	mu           sync.Mutex
	revision     uint64
	keyGen       uint64
	head         uint64
	keys         map[uint64]*keyRow
	rounds       map[uint64]*roundRow
	clients      map[string]*clientRow
	tickets      map[string]*ticketRow
	pendingRound map[uint64]string
	nextTicket   uint64
	lastAppend   AppendReceipt
	lastRotate   KeyView
	lastVerify   VerifyReport
	lastDelivery DeliveryReport
	stats        Stats
}

// NewBeaconLedger builds an empty, usable ledger with the given bounds. The
// ledger starts without a signing key and without a committed round.
func NewBeaconLedger(cfg Config) *BeaconLedger {
	return &BeaconLedger{
		cfg:          cfg,
		keys:         make(map[uint64]*keyRow),
		rounds:       make(map[uint64]*roundRow),
		clients:      make(map[string]*clientRow),
		tickets:      make(map[string]*ticketRow),
		pendingRound: make(map[uint64]string),
	}
}

// Config returns the bounds the ledger was built with.
func (l *BeaconLedger) Config() Config {
	return l.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and must not fall below the rounds, clients, watches or key
// generations already held. A rejected configuration leaves the previous
// bounds untouched.
func (l *BeaconLedger) Configure(cfg Config) error {
	return errNotImplemented
}

// Generation reports the current revision of the whole ledger.
func (l *BeaconLedger) Generation() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.revision
}

// SigningGeneration reports the key generation that signs new rounds.
func (l *BeaconLedger) SigningGeneration() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.keyGen
}

// KeyCount reports how many beacon key generations the ledger holds.
func (l *BeaconLedger) KeyCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.keys)
}

// Keys lists the held key generations in ascending generation order.
func (l *BeaconLedger) Keys() []KeyView {
	l.mu.Lock()
	defer l.mu.Unlock()
	gens := make([]uint64, 0, len(l.keys))
	for gen := range l.keys {
		gens = append(gens, gen)
	}
	sort.Slice(gens, func(i, j int) bool { return gens[i] < gens[j] })
	views := make([]KeyView, 0, len(gens))
	for _, gen := range gens {
		views = append(views, l.keyView(l.keys[gen]))
	}
	return views
}

// Key reports one held key generation.
func (l *BeaconLedger) Key(keyGen uint64) (KeyView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.keys[keyGen]
	if !ok {
		return KeyView{}, false
	}
	return l.keyView(row), true
}

// CurrentRound reports the chain head, which is also the last committed round.
func (l *BeaconLedger) CurrentRound() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.head
}

// RoundCount reports how many rounds the ledger retains.
func (l *BeaconLedger) RoundCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.rounds)
}

// Rounds lists the committed rounds in ascending round order.
func (l *BeaconLedger) Rounds() []RoundView {
	l.mu.Lock()
	defer l.mu.Unlock()
	numbers := make([]uint64, 0, len(l.rounds))
	for round := range l.rounds {
		numbers = append(numbers, round)
	}
	sort.Slice(numbers, func(i, j int) bool { return numbers[i] < numbers[j] })
	views := make([]RoundView, 0, len(numbers))
	for _, round := range numbers {
		views = append(views, roundView(l.rounds[round]))
	}
	return views
}

// Round reports one committed round.
func (l *BeaconLedger) Round(round uint64) (RoundView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.rounds[round]
	if !ok {
		return RoundView{}, false
	}
	return roundView(row), true
}

// RegisterClient registers one consumer of future rounds. The identifier must
// be non-empty, must be unique and the client table must still have room.
func (l *BeaconLedger) RegisterClient(client string) (ClientView, error) {
	return ClientView{}, errNotImplemented
}

// Client reports one registered client and the state of its watch cache.
func (l *BeaconLedger) Client(client string) (ClientView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.clients[client]
	if !ok {
		return ClientView{}, false
	}
	return l.clientView(row), true
}

// Clients lists the registered clients in ascending identifier order.
func (l *BeaconLedger) Clients() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	ids := make([]string, 0, len(l.clients))
	for id := range l.clients {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// WatchRound pins one client's interest in one future round to the signing key
// generation current at watch time. The round must be beyond the chain head and
// the per-client watch budget must still have room.
func (l *BeaconLedger) WatchRound(client string, round uint64) (WatchView, error) {
	return WatchView{}, errNotImplemented
}

// Watches lists the future rounds one client watches in ascending order.
func (l *BeaconLedger) Watches(client string) []uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.clients[client]
	if !ok {
		return nil
	}
	rounds := make([]uint64, 0, len(row.watches))
	for round := range row.watches {
		rounds = append(rounds, round)
	}
	sort.Slice(rounds, func(i, j int) bool { return rounds[i] < rounds[j] })
	return rounds
}

// RotateBeaconKey installs the next signing key generation. The requested
// generation must follow the current one by exactly one step and the key
// history must still have room. Earlier generations stay readable but stop
// signing, so tickets and watches bound to them no longer apply.
func (l *BeaconLedger) RotateBeaconKey(next uint64) (KeyView, error) {
	return KeyView{}, errNotImplemented
}

// BeginAppend prepares one append of the next round. The signature must be
// non-empty, the round must follow the current chain head, the round and the
// ticket slot must be free and a signing key must be installed. The ticket
// records the key generation and the chain head seen at prepare time.
func (l *BeaconLedger) BeginAppend(round uint64, signature []byte) (AppendTicket, error) {
	return AppendTicket{}, errNotImplemented
}

// CommitAppend completes one prepared append. The ticket must still be open,
// the round must still be uncommitted, the chain head and the signing key
// generation must still equal the values recorded at prepare time. A committed
// append links the round to the recorded head and advances the chain head.
func (l *BeaconLedger) CommitAppend(ticket string) (AppendReceipt, error) {
	return AppendReceipt{}, errNotImplemented
}

// AbortAppend closes one open append ticket without writing the round.
func (l *BeaconLedger) AbortAppend(ticket string) error {
	return errNotImplemented
}

// AppendRound prepares and commits one round in a single call.
func (l *BeaconLedger) AppendRound(round uint64, signature []byte) (AppendReceipt, error) {
	return AppendReceipt{}, errNotImplemented
}

// VerifyRound checks one committed round against its link to the previous
// round and against the held key generations.
func (l *BeaconLedger) VerifyRound(round uint64) (VerifyReport, error) {
	return VerifyReport{}, errNotImplemented
}

// VerifyChain checks every retained round and the links between them.
func (l *BeaconLedger) VerifyChain() (VerifyReport, error) {
	return VerifyReport{}, errNotImplemented
}

// DeliverRound delivers one committed round to the live watches that were
// pinned to the round's key generation. Watches bound to an older generation
// are dropped and counted; they never receive a newer generation's round.
func (l *BeaconLedger) DeliverRound(round uint64) (DeliveryReport, error) {
	return DeliveryReport{}, errNotImplemented
}

// Snapshot exports the whole ledger as opaque bytes.
func (l *BeaconLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger with one exported earlier. Bounds,
// revision, signing generation, chain, tickets, clients, watches and counters
// are restored together; a malformed payload is rejected atomically.
func (l *BeaconLedger) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the ledger.
func (l *BeaconLedger) Validate() error {
	return errNotImplemented
}

// Summary reports the shape of the ledger.
func (l *BeaconLedger) Summary() Summary {
	l.mu.Lock()
	defer l.mu.Unlock()
	summary := Summary{
		Rounds:   len(l.rounds),
		Clients:  len(l.clients),
		Keys:     len(l.keys),
		Head:     l.head,
		Revision: l.revision,
	}
	for _, row := range l.clients {
		summary.Watches += len(row.watches)
	}
	return summary
}

// Stats reports the counters of the ledger.
func (l *BeaconLedger) Stats() Stats {
	l.mu.Lock()
	defer l.mu.Unlock()
	stats := l.stats
	stats.RoundsHeld = len(l.rounds)
	stats.ClientsHeld = len(l.clients)
	stats.WatchesHeld = 0
	for _, row := range l.clients {
		stats.WatchesHeld += len(row.watches)
	}
	stats.KeysHeld = len(l.keys)
	stats.Revision = l.revision
	return stats
}

// LastAppend reports the most recent committed append.
func (l *BeaconLedger) LastAppend() AppendReceipt {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastAppend
}

// LastRotate reports the most recent accepted key rotation.
func (l *BeaconLedger) LastRotate() KeyView {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastRotate
}

// LastVerify reports the most recent accepted chain check.
func (l *BeaconLedger) LastVerify() VerifyReport {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastVerify
}

// LastDelivery reports the most recent delivery pass.
func (l *BeaconLedger) LastDelivery() DeliveryReport {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastDelivery
}

func (l *BeaconLedger) keyView(row *keyRow) KeyView {
	return KeyView{KeyGen: row.keyGen, Rounds: row.rounds, Active: row.active}
}

func roundView(row *roundRow) RoundView {
	return RoundView{
		Round:     row.round,
		Prev:      row.prev,
		KeyGen:    row.keyGen,
		Signature: row.signature,
		Verified:  true,
	}
}

func (l *BeaconLedger) clientView(row *clientRow) ClientView {
	view := ClientView{Client: row.client, Watches: len(row.watches), Delivered: row.delivered}
	for _, watch := range row.watches {
		if watch.keyGen != l.keyGen {
			view.Stale++
		}
	}
	return view
}
