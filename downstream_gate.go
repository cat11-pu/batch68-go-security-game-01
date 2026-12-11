package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the downstream gate.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrLaneExists      = errors.New("downstream lane already bound")
	ErrLaneMissing     = errors.New("downstream lane not bound")
	ErrLaneCap         = errors.New("downstream lane capacity exhausted")
	ErrLaneBusy        = errors.New("downstream lane still holds tickets")
	ErrQuotaRange      = errors.New("quota outside the allowed range")
	ErrQuotaInUse      = errors.New("quota below the tickets in flight")
	ErrTicketExists    = errors.New("ticket already reserved")
	ErrTicketMissing   = errors.New("ticket not reserved")
	ErrTicketState     = errors.New("ticket is not in a usable state")
	ErrDeadlinePassed  = errors.New("ticket deadline already passed")
	ErrQueueFull       = errors.New("wait queue capacity exhausted")
	ErrLoanMissing     = errors.New("quota loan not outstanding")
	ErrLoanCap         = errors.New("quota loan ceiling exhausted")
	ErrStaleGeneration = errors.New("stale gate generation")
	ErrBadGate         = errors.New("malformed gate payload")
)

// Ticket states kept by the gate.
const (
	TicketQueued   = "queued"
	TicketAdmitted = "admitted"
	TicketSettled  = "settled"
	TicketExpired  = "expired"
)

// Reasons recorded when a lane quota shifts.
const (
	ReasonSettleSlow = "settle-slow"
	ReasonSettleFast = "settle-fast"
	ReasonManual     = "manual"
)

// GateLimits bounds one downstream gate. MinQuota and MaxQuota bound every
// lane, QueueCapacity bounds the wait queue of one lane, MaxLoanTotal bounds
// the quota lent between lanes and MaxComparePerAdmit bounds the queue records
// one admission may inspect.
type GateLimits struct {
	MinQuota            int
	MaxQuota            int
	QueueCapacity       int
	MaxLanes            int
	MaxLoanTotal        int
	TargetLatencyMicros int64
	MaxComparePerAdmit  int
}

// LaneView is the externally visible state of one downstream lane.
type LaneView struct {
	LaneID     string
	Quota      int
	InFlight   int
	Queued     int
	Borrowed   int
	Lent       int
	Generation uint64
}

// TicketView is the externally visible state of one admission ticket.
type TicketView struct {
	TicketID      string
	Lane          string
	State         string
	Deadline      int64
	Position      int
	Generation    uint64
	LatencyMicros int64
}

// QuotaView is the outcome of one manual quota shift.
type QuotaView struct {
	Lane   string
	From   int
	To     int
	Reason string
}

// LoanView is one outstanding or reclaimed quota loan between two lanes.
type LoanView struct {
	From        string
	To          string
	Amount      int
	Generation  uint64
	Outstanding int
}

// GateStats counts the activity of one downstream gate.
type GateStats struct {
	Lanes         int
	Queued        int
	InFlight      int
	Admitted      int
	Rejected      int
	Settled       int
	Expired       int
	Loans         int
	Reclaimed     int
	Shifted       int
	Compared      int64
	QuotaTotal    int
	BorrowedTotal int
}

// laneEntry keeps one downstream lane and its wait queue.
type laneEntry struct {
	view     LaneView
	queue    []string
	borrowed int
	lent     int
}

// ticketEntry keeps one admission ticket.
type ticketEntry struct {
	view TicketView
}

// loanEntry keeps one outstanding quota loan.
type loanEntry struct {
	view LoanView
}

// DownstreamGate admits requests against per-lane concurrency quotas, keeps
// excess requests in bounded wait queues and lets idle lanes lend quota to
// busy lanes.
type DownstreamGate struct {
	cfg GateLimits

	mu            sync.Mutex
	generation    uint64
	targetLatency int64
	lanes         map[string]*laneEntry
	tickets       map[string]*ticketEntry
	loans         map[string]*loanEntry
	stats         GateStats
}

// NewDownstreamGate builds an empty gate with the given bounds.
func NewDownstreamGate(cfg GateLimits) *DownstreamGate {
	return &DownstreamGate{
		cfg:           cfg,
		generation:    1,
		targetLatency: cfg.TargetLatencyMicros,
		lanes:         make(map[string]*laneEntry),
		tickets:       make(map[string]*ticketEntry),
		loans:         make(map[string]*loanEntry),
	}
}

// ApplyQuotas replaces the bounds of the gate.
func (g *DownstreamGate) ApplyQuotas(cfg GateLimits) error {
	return errNotImplemented
}

// Limits returns the bounds the gate was built with.
func (g *DownstreamGate) Limits() GateLimits {
	return g.cfg
}

// BindLane registers one downstream lane with its initial concurrency quota.
func (g *DownstreamGate) BindLane(id string, initial int) (LaneView, error) {
	return LaneView{}, errNotImplemented
}

// UnbindLane removes an idle lane and returns its public view.
func (g *DownstreamGate) UnbindLane(id string) (LaneView, error) {
	return LaneView{}, errNotImplemented
}

// LaneInfo reports the public view of one lane.
func (g *DownstreamGate) LaneInfo(id string) (LaneView, bool) {
	return LaneView{}, false
}

// ListLanes reports every bound lane ordered by identifier.
func (g *DownstreamGate) ListLanes() []LaneView {
	return nil
}

// LaneCount reports how many lanes are bound.
func (g *DownstreamGate) LaneCount() int {
	return 0
}

// Reserve submits one admission ticket to a lane. A free quota slot admits the
// ticket immediately; otherwise the ticket waits in the lane queue until its
// deadline.
func (g *DownstreamGate) Reserve(ticketID, laneID string, deadline, now int64) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// Pump admits queued tickets of one lane while free quota slots remain and at
// most capacity tickets are released. Expired tickets are never admitted.
func (g *DownstreamGate) Pump(laneID string, now int64, capacity int) ([]TicketView, error) {
	return nil, errNotImplemented
}

// Settle finishes one admitted ticket and feeds its latency into the lane
// quota. Slow samples lower the quota and fast samples raise it.
func (g *DownstreamGate) Settle(ticketID string, latencyMicros int64) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// Expire marks every queued ticket whose deadline has passed as expired and
// releases its queue position. It reports how many tickets expired.
func (g *DownstreamGate) Expire(now int64) (int, error) {
	return 0, errNotImplemented
}

// TicketInfo reports the public view of one ticket.
func (g *DownstreamGate) TicketInfo(ticketID string) (TicketView, bool) {
	return TicketView{}, false
}

// Queued reports the waiting tickets of one lane in queue order.
func (g *DownstreamGate) Queued(laneID string) []TicketView {
	return nil
}

// InFlight reports how many tickets of one lane are admitted.
func (g *DownstreamGate) InFlight(laneID string) int {
	return 0
}

// SetTargetLatency replaces the latency target used to shift lane quotas.
func (g *DownstreamGate) SetTargetLatency(micros int64) error {
	return errNotImplemented
}

// TargetLatency reports the latency target used to shift lane quotas.
func (g *DownstreamGate) TargetLatency() int64 {
	return g.targetLatency
}

// LaneLimit reports the concurrency quota currently enforced on one lane.
func (g *DownstreamGate) LaneLimit(laneID string) int {
	return 0
}

// ShiftQuota moves the quota of one lane within the configured bounds. The new
// quota may not drop below the tickets already in flight.
func (g *DownstreamGate) ShiftQuota(laneID string, limit int) (QuotaView, error) {
	return QuotaView{}, errNotImplemented
}

// LendQuota transfers quota from one lane to another under the current gate
// generation. The loan is tracked until it is reclaimed.
func (g *DownstreamGate) LendQuota(from, to string, amount int, generation uint64) (LoanView, error) {
	return LoanView{}, errNotImplemented
}

// ReclaimLoan returns a lent quota to its original lane under the generation
// that issued the loan.
func (g *DownstreamGate) ReclaimLoan(from, to string, generation uint64) (LoanView, error) {
	return LoanView{}, errNotImplemented
}

// OutstandingLoans reports how many quota loans are still outstanding.
func (g *DownstreamGate) OutstandingLoans() int {
	return 0
}

// Stats reports the counters of the gate.
func (g *DownstreamGate) Stats() GateStats {
	return GateStats{}
}

// ExportGate serializes lanes, tickets, loans, quotas and counters.
func (g *DownstreamGate) ExportGate() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadGate validates an exported payload as a whole and replaces the gate
// state with it. A malformed payload leaves the gate untouched.
func (g *DownstreamGate) LoadGate(data []byte) error {
	return errNotImplemented
}

// validGateLimits reports whether the bounds are usable.
func validGateLimits(cfg GateLimits) bool {
	return cfg.MinQuota > 0 && cfg.MaxQuota >= cfg.MinQuota &&
		cfg.QueueCapacity > 0 && cfg.MaxLanes > 0 &&
		cfg.MaxLoanTotal > 0 && cfg.TargetLatencyMicros > 0 &&
		cfg.MaxComparePerAdmit > 0
}
