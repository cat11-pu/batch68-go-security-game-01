package task

import (
	"errors"
	"sync"
)

// Errors reported by the lock admission ledger.
var (
	ErrInvalidArgument   = errors.New("invalid argument")
	ErrTicketExists      = errors.New("owner already has an open ticket")
	ErrTicketNotFound    = errors.New("ticket not found")
	ErrTicketNotOpen     = errors.New("ticket does not accept a wait edge")
	ErrTicketNotTerminal = errors.New("ticket is not terminal")
	ErrAlreadyQueued     = errors.New("ticket already has a wait edge")
	ErrNotQueued         = errors.New("ticket has no wait edge")
	ErrSelfHold          = errors.New("ticket would wait on a lock it already holds")
	ErrCycleRefused      = errors.New("wait edge would close a cycle")
	ErrQueueDepth        = errors.New("lock wait queue is full")
	ErrTicketCap         = errors.New("ticket capacity exhausted")
	ErrLockCap           = errors.New("lock capacity exhausted")
	ErrNoWaiter          = errors.New("lock has no waiting ticket")
	ErrLockBusy          = errors.New("lock is already held")
	ErrLockFree          = errors.New("lock is not held")
	ErrLockNotFound      = errors.New("lock not found")
	ErrStillHeld         = errors.New("ticket still holds a lock")
	ErrStaleEpoch        = errors.New("lock epoch is stale")
	ErrBadLedger         = errors.New("malformed admission ledger")
)

// Ticket states kept by the ledger.
const (
	TicketOpen     = "open"
	TicketWaiting  = "waiting"
	TicketGranted  = "granted"
	TicketReleased = "released"
	TicketExpired  = "expired"
	TicketClosed   = "closed"
)

// Lock states kept by the ledger.
const (
	LockIdle = "idle"
	LockHeld = "held"
)

// Wait edge states kept by the ledger.
const (
	EdgeAdmitted = "admitted"
	EdgeCleared  = "cleared"
)

// AdmissionConfig bounds one admission ledger.
type AdmissionConfig struct {
	MaxTickets    int
	MaxLocks      int
	MaxQueueDepth int
}

// Ticket is the externally visible state of one waiting ticket.
type Ticket struct {
	TicketID string
	Owner    string
	State    string
	HeldLock string
	Epoch    uint64
	Sequence uint64
}

// WaitEdge is one admitted wait edge from a ticket to a lock.
type WaitEdge struct {
	TicketID string
	LockID   string
	Owner    string
	Epoch    uint64
	State    string
	Sequence uint64
}

// Grant is one lock handover to a waiting ticket.
type Grant struct {
	TicketID string
	LockID   string
	Owner    string
	Epoch    uint64
	Sequence uint64
}

// LockView is the externally visible state of one lock.
type LockView struct {
	LockID     string
	State      string
	Holder     string
	QueueDepth int
	Epoch      uint64
}

// LedgerStats counts the activity of one admission ledger.
type LedgerStats struct {
	Tickets        int
	Open           int
	Waiting        int
	Granted        int
	Released       int
	Expired        int
	Closed         int
	Locks          int
	HeldLocks      int
	WaitEdges      int
	Grants         int
	Expirations    int
	Rejections     int
	CycleRefusals  int
	QueueOverflows int
}

// AdmissionLedger admits wait edges into a lock wait graph. An edge that
// would close a directed cycle is refused as a whole; no transaction is
// selected as a victim and the graph is kept acyclic at admission time.
type AdmissionLedger struct {
	cfg AdmissionConfig
	mu  sync.Mutex

	epoch     uint64
	ticketSeq uint64
	edgeSeq   uint64
	grantSeq  uint64

	tickets     map[string]*ticketRecord
	edges       map[string]*edgeRecord
	locks       map[string]*lockRecord
	ownerActive map[string]string

	index *waitGraphIndex
	stats LedgerStats
}

// ticketRecord is one ticket and the state that is not part of its public
// view.
type ticketRecord struct {
	ticket Ticket

	held      map[string]struct{}
	heldOrder []string
	queue     *queueNode
	node      int
}

// edgeRecord is one wait edge and the state that is not part of its public
// view.
type edgeRecord struct {
	edge WaitEdge
}

// lockRecord is one lock and its admission queue.
type lockRecord struct {
	view LockView
	head *queueNode
	tail *queueNode
	node int
}

// queueNode keeps the wait queue of one lock in admission order. Tickets are
// linked so withdrawing an arbitrary waiter is constant time.
type queueNode struct {
	ticketID string
	lock     *lockRecord
	prev     *queueNode
	next     *queueNode
}

// NewAdmissionLedger builds an empty ledger with the given bounds.
func NewAdmissionLedger(cfg AdmissionConfig) *AdmissionLedger {
	ticketHint, lockHint := cfg.MaxTickets, cfg.MaxLocks
	if ticketHint < 0 {
		ticketHint = 0
	}
	if lockHint < 0 {
		lockHint = 0
	}
	return &AdmissionLedger{
		cfg:         cfg,
		epoch:       1,
		ticketSeq:   1,
		edgeSeq:     1,
		grantSeq:    1,
		tickets:     make(map[string]*ticketRecord, ticketHint),
		edges:       make(map[string]*edgeRecord, ticketHint),
		locks:       make(map[string]*lockRecord, lockHint),
		ownerActive: make(map[string]string),
		index:       newWaitGraphIndex(ticketHint + lockHint + 1),
	}
}

// ApplyLimits replaces the bounds of the ledger.
func (l *AdmissionLedger) ApplyLimits(cfg AdmissionConfig) error {
	if !validAdmissionConfig(cfg) {
		return ErrInvalidArgument
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if cfg.MaxTickets < len(l.tickets) || cfg.MaxLocks < len(l.locks) {
		return ErrInvalidArgument
	}
	for _, lock := range l.locks {
		if lock.view.QueueDepth > cfg.MaxQueueDepth {
			return ErrInvalidArgument
		}
	}

	l.cfg = cfg
	return nil
}

// Limits returns the bounds the ledger was built with.
func (l *AdmissionLedger) Limits() AdmissionConfig {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

// Epoch reports the current admission epoch.
func (l *AdmissionLedger) Epoch() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.epoch
}

// validAdmissionConfig reports whether the bounds are usable.
func validAdmissionConfig(cfg AdmissionConfig) bool {
	return cfg.MaxTickets > 0 && cfg.MaxLocks > 0 && cfg.MaxQueueDepth > 0
}
