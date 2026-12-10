package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the fair lock queue.
var (
	ErrConfig          = errors.New("invalid lock config")
	ErrArgument        = errors.New("invalid lock argument")
	ErrDuplicateWaiter = errors.New("waiter already holds or waits for the lock")
	ErrWaitLimit       = errors.New("wait queue budget exhausted")
	ErrPlanLimit       = errors.New("wake plan budget exhausted")
	ErrStaleGeneration = errors.New("stale generation")
	ErrNotHolder       = errors.New("waiter does not hold the lock")
	ErrNotQueued       = errors.New("waiter is not queued")
	ErrNoWaiter        = errors.New("wait queue is empty")
	ErrNoPlan          = errors.New("unknown wake plan")
	ErrPlanStale       = errors.New("wake plan no longer names a queued waiter")
	ErrNomineeExpired  = errors.New("the planned waiter has already timed out")
	ErrSnapshot        = errors.New("malformed lock snapshot")
	ErrInvariant       = errors.New("lock queue invariant violated")
)

// Config bounds one fair lock queue.
type Config struct {
	MaxWaiters int // waiters the queue may hold
	MaxPlans   int // wake plans that may stay open
	MaxScan    int // entries one wake decision may inspect
}

// HolderView reports the current holder.
type HolderView struct {
	Waiter   string
	Ticket   uint64
	Since    uint64
	Revision uint64
}

// WaiterView reports one queued waiter.
type WaiterView struct {
	Waiter   string
	Ticket   uint64
	Deadline uint64
	Revision uint64
}

// AcquireReceipt is the outcome of one accepted acquisition attempt.
type AcquireReceipt struct {
	Waiter   string
	Holder   bool
	Ticket   uint64
	Deadline uint64
	Depth    int
	Scanned  int
	Revision uint64
}

// WakePlan is one prepared, not yet committed release.
type WakePlan struct {
	ID         uint64
	Holder     string
	Nominee    string
	Ticket     uint64
	Deadline   uint64
	Generation uint64
}

// GrantReceipt is the outcome of one accepted grant.
type GrantReceipt struct {
	Holder   string
	Waiter   string
	Ticket   uint64
	Depth    int
	Freed    bool
	Scanned  int
	Revision uint64
}

// ClockReport describes one accepted clock advance.
type ClockReport struct {
	Now      uint64
	Depth    int
	Revision uint64
}

// ExpireReport describes one accepted expiry sweep.
type ExpireReport struct {
	Now        uint64
	Removed    int
	Depth      int
	NextTicket uint64
	Revision   uint64
}

// Summary reports the shape of the lock queue.
type Summary struct {
	Held       bool
	Depth      int
	Plans      int
	NextTicket uint64
	Revision   uint64
}

// Stats counts the activity of one lock queue.
type Stats struct {
	Acquired   int64
	Granted    int64
	Expired    int64
	Canceled   int64
	Rejected   int64
	Restores   int64
	Depth      int
	Plans      int
	Held       bool
	NextTicket uint64
	Revision   uint64
}

// waiterRow is one queued waiter.
type waiterRow struct {
	waiter   string
	ticket   uint64
	deadline uint64
	revision uint64
}

// planRow is one open wake plan.
type planRow struct {
	id         uint64
	holder     string
	nominee    string
	ticket     uint64
	deadline   uint64
	generation uint64
}

// LockQueueFairness arbitrates the holder and the wait queue. The holder side
// keeps the current owner and the revision at which it acquired the lock; the
// wait side keeps every waiter's ticket, deadline and revision plus the open
// wake plans. Both sides share one wait budget, one plan budget, one logical
// clock, one ticket sequence, one generation and one set of counters.
type LockQueueFairness struct {
	cfg Config

	mu         sync.Mutex
	now        uint64
	generation uint64
	nextTicket uint64
	nextPlan   uint64
	holder     string
	since      uint64
	queue      []*waiterRow
	plans      map[uint64]*planRow
	stats      Stats
	lastAcq    AcquireReceipt
	lastGrant  GrantReceipt
	lastExpire ExpireReport
}

// NewLockQueueFairness builds an empty lock queue with the given bounds. The
// queue starts with its clock at one thousand and its first ticket at one.
func NewLockQueueFairness(cfg Config) *LockQueueFairness {
	return &LockQueueFairness{
		cfg:        cfg,
		now:        1000,
		nextTicket: 1,
		plans:      make(map[uint64]*planRow),
	}
}

// Config returns the bounds the queue was built with.
func (l *LockQueueFairness) Config() Config {
	return l.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and must not fall below the waiters or plans already held.
func (l *LockQueueFairness) Configure(cfg Config) error {
	return errNotImplemented
}

// Generation reports the current revision.
func (l *LockQueueFairness) Generation() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return 0
}

// Now reports the logical clock.
func (l *LockQueueFairness) Now() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return 0
}

// Advance moves the logical clock forward. The new clock must be strictly
// greater than the current one; moving the clock does not advance the
// generation and does not remove timed out waiters.
func (l *LockQueueFairness) Advance(now uint64) (ClockReport, error) {
	return ClockReport{}, errNotImplemented
}

// Acquire tries to take the lock. A free lock becomes held by the waiter; a
// held lock puts the waiter at the tail of the queue with the next ticket.
// The deadline must be later than the current clock.
func (l *LockQueueFairness) Acquire(waiter string, deadline uint64) (AcquireReceipt, error) {
	return AcquireReceipt{}, errNotImplemented
}

// Holder reports the current holder.
func (l *LockQueueFairness) Holder() (HolderView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return HolderView{}, false
}

// Waiters lists the queued waiters by ascending ticket.
func (l *LockQueueFairness) Waiters() []WaiterView {
	l.mu.Lock()
	defer l.mu.Unlock()
	return nil
}

// Waiter reports one queued waiter.
func (l *LockQueueFairness) Waiter(waiter string) (WaiterView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return WaiterView{}, false
}

// QueueDepth reports how many waiters are queued.
func (l *LockQueueFairness) QueueDepth() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return 0
}

// NextTicket reports the ticket the next queued waiter would receive.
func (l *LockQueueFairness) NextTicket() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return 0
}

// PrepareRelease prepares the hand-off to the lowest-ticket waiter without
// changing the holder. The plan is bound to the generation it was prepared at.
func (l *LockQueueFairness) PrepareRelease(holder string, generation uint64) (WakePlan, error) {
	return WakePlan{}, errNotImplemented
}

// Grant commits one prepared hand-off. The plan and the given generation must
// both belong to the current generation; the planned waiter must still be
// queued and must not have timed out.
func (l *LockQueueFairness) Grant(planID uint64, generation uint64) (GrantReceipt, error) {
	return GrantReceipt{}, errNotImplemented
}

// AbortWake drops one open plan without changing the holder or the queue.
func (l *LockQueueFairness) AbortWake(planID uint64) error {
	return errNotImplemented
}

// Release prepares and commits the hand-off in one call. Waiters whose
// deadline has already passed are swept before the lowest-ticket waiter is
// granted; an empty queue frees the lock.
func (l *LockQueueFairness) Release(holder string, generation uint64) (GrantReceipt, error) {
	return GrantReceipt{}, errNotImplemented
}

// Expire sweeps every queued waiter whose deadline is not later than the given
// clock reading, moves the clock forward to it and advances the generation when
// at least one waiter was removed.
func (l *LockQueueFairness) Expire(now uint64) (ExpireReport, error) {
	return ExpireReport{}, errNotImplemented
}

// Cancel removes one queued waiter without granting the lock.
func (l *LockQueueFairness) Cancel(waiter string) error {
	return errNotImplemented
}

// PlanCount reports how many wake plans are open.
func (l *LockQueueFairness) PlanCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return 0
}

// Snapshot exports the queue as opaque bytes.
func (l *LockQueueFairness) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole lock queue with one exported earlier. The bounds,
// clock, generation, holder, tickets, deadlines, open plans and counters of the
// snapshot are restored together; a malformed payload is rejected atomically.
func (l *LockQueueFairness) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the lock queue.
func (l *LockQueueFairness) Validate() error {
	return errNotImplemented
}

// Summary reports the shape of the lock queue.
func (l *LockQueueFairness) Summary() Summary {
	l.mu.Lock()
	defer l.mu.Unlock()
	return Summary{}
}

// Stats reports the counters of the lock queue.
func (l *LockQueueFairness) Stats() Stats {
	l.mu.Lock()
	defer l.mu.Unlock()
	return Stats{}
}

// LastAcquire reports the most recent accepted acquisition attempt.
func (l *LockQueueFairness) LastAcquire() AcquireReceipt {
	l.mu.Lock()
	defer l.mu.Unlock()
	return AcquireReceipt{}
}

// LastGrant reports the most recent accepted grant, including one produced by
// a one-call release.
func (l *LockQueueFairness) LastGrant() GrantReceipt {
	l.mu.Lock()
	defer l.mu.Unlock()
	return GrantReceipt{}
}

// LastExpire reports the most recent accepted expiry sweep.
func (l *LockQueueFairness) LastExpire() ExpireReport {
	l.mu.Lock()
	defer l.mu.Unlock()
	return ExpireReport{}
}
