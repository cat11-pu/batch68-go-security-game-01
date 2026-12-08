package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while reserving items, confirming offers and settling one
// direct player trade.
var (
	ErrInvalidConfig    = errors.New("invalid trade config")
	ErrInvalidParty     = errors.New("invalid trade party")
	ErrDuplicateItem    = errors.New("duplicate item instance")
	ErrQuantityLimit    = errors.New("item quantity limit")
	ErrValueLimit       = errors.New("trade value limit")
	ErrSlotLimit        = errors.New("trade slot limit")
	ErrNotTradable      = errors.New("item is not tradable")
	ErrUnknownSession   = errors.New("unknown trade session")
	ErrDuplicateSession = errors.New("duplicate trade session")
	ErrSessionLimit     = errors.New("trade session limit")
	ErrNotParty         = errors.New("party does not belong to the session")
	ErrNoOffer          = errors.New("party has no offer")
	ErrStaleDigest      = errors.New("confirmation digest is stale")
	ErrLocked           = errors.New("session is locked")
	ErrStaleGeneration  = errors.New("stale session generation")
	ErrSwapMismatch     = errors.New("reserved item verification failed")
	ErrSessionClosed    = errors.New("session is already closed")
	ErrBadSnapshot      = errors.New("bad trade snapshot")
)

// SessionState is the lifecycle phase of one trade session.
type SessionState int

const (
	TradeOffering SessionState = iota
	TradeLocked
	TradeCompleted
	TradeRolledBack
)

// String renders the session state for diagnostics.
func (s SessionState) String() string {
	switch s {
	case TradeOffering:
		return "offering"
	case TradeLocked:
		return "locked"
	case TradeCompleted:
		return "completed"
	case TradeRolledBack:
		return "rolled-back"
	default:
		return "unknown"
	}
}

// TradeConfig carries the slot, quantity, value, lock and session bounds of
// one escrow.
type TradeConfig struct {
	MaxSlots    int
	MaxQuantity int
	MaxValue    int
	LockFrames  int
	MaxSessions int
}

// TradeItem is one item instance owned by a player.
type TradeItem struct {
	InstanceID string
	OwnerID    string
	Quantity   int
	UnitValue  int
	Tradable   bool
}

// TradeSession is the observable snapshot of one trade.
type TradeSession struct {
	ID            string
	PartyA        string
	PartyB        string
	State         SessionState
	OfferA        []TradeItem
	OfferB        []TradeItem
	ConfirmedA    bool
	ConfirmedB    bool
	Digest        string
	LockRemaining int
	Generation    int
}

// OfferResult reports one accepted offer.
type OfferResult struct {
	Accepted   bool
	Digest     string
	Generation int
	ConfirmedA bool
	ConfirmedB bool
	SlotCount  int
	TotalValue int
}

// ConfirmResult reports one confirmation.
type ConfirmResult struct {
	Confirmed     bool
	BothConfirmed bool
	LockRemaining int
	Digest        string
}

// RollbackResult reports one rollback.
type RollbackResult struct {
	SessionID  string
	Returned   []TradeItem
	Deduped    int
	Generation int
	State      SessionState
}

// TradeFinal reports one session settled by Advance.
type TradeFinal struct {
	SessionID  string
	State      SessionState
	Swapped    bool
	RolledBack bool
	Digest     string
	Generation int
}

// TradeStats reports cumulative counters.
type TradeStats struct {
	SessionsOpened   int
	OffersAccepted   int
	Confirmations    int
	Completed        int
	RolledBack       int
	RejectedOffers   int
	RejectedConfirms int
}

// DirectTradeEscrow owns the backpacks, the trade sessions, the reservation
// ledger and the confirmation digests of one shard.
type DirectTradeEscrow struct {
	cfg       TradeConfig
	backpacks map[string][]TradeItem
	sessions  map[string]*TradeSession
	reserved  map[string][]TradeItem
	stats     TradeStats
}

// NewDirectTradeEscrow builds an escrow with empty backpacks and sessions.
func NewDirectTradeEscrow(cfg TradeConfig) (*DirectTradeEscrow, error) {
	return &DirectTradeEscrow{cfg: cfg}, errNotImplemented
}

// Config returns the bounds the escrow was built with.
func (e *DirectTradeEscrow) Config() TradeConfig {
	return e.cfg
}

// Deposit seeds one backpack with item instances.
func (e *DirectTradeEscrow) Deposit(ownerID string, items []TradeItem) error {
	return errNotImplemented
}

// OpenSession creates a trade session between two distinct parties.
func (e *DirectTradeEscrow) OpenSession(sessionID, partyA, partyB string) (TradeSession, error) {
	return TradeSession{}, errNotImplemented
}

// Offer replaces the offer of one party and reserves the matching instances.
func (e *DirectTradeEscrow) Offer(sessionID, partyID string, items []TradeItem, generation int) (OfferResult, error) {
	return OfferResult{}, errNotImplemented
}

// Confirm records one party confirmation for the current digest.
func (e *DirectTradeEscrow) Confirm(sessionID, partyID, digest string) (ConfirmResult, error) {
	return ConfirmResult{}, errNotImplemented
}

// Cancel rolls one session back to both original owners.
func (e *DirectTradeEscrow) Cancel(sessionID, partyID string) (RollbackResult, error) {
	return RollbackResult{}, errNotImplemented
}

// Disconnect rolls one session back because a party left.
func (e *DirectTradeEscrow) Disconnect(sessionID, partyID string) (RollbackResult, error) {
	return RollbackResult{}, errNotImplemented
}

// Advance advances all locked sessions by the given frame count.
func (e *DirectTradeEscrow) Advance(ticks int) ([]TradeFinal, error) {
	return nil, errNotImplemented
}

// Session returns the observable snapshot of one session.
func (e *DirectTradeEscrow) Session(sessionID string) (TradeSession, error) {
	return TradeSession{}, errNotImplemented
}

// Backpack returns the current backpack of one owner.
func (e *DirectTradeEscrow) Backpack(ownerID string) ([]TradeItem, error) {
	return nil, errNotImplemented
}

// Snapshot exports the full escrow state.
func (e *DirectTradeEscrow) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the full escrow state from a snapshot.
func (e *DirectTradeEscrow) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports cumulative counters.
func (e *DirectTradeEscrow) Stats() TradeStats {
	return TradeStats{}
}
