package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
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
	seq  uint64
}

// DownstreamGate admits requests against per-lane concurrency quotas, keeps
// excess requests in bounded wait queues and lets idle lanes lend quota to
// busy lanes.
type DownstreamGate struct {
	cfg GateLimits

	mu            sync.Mutex
	generation    uint64
	targetLatency int64
	lanes         map[string]*laneState
	tickets       map[string]*ticketEntry
	loans         map[string]*loanEntry
	loanSeq       uint64
	stats         GateStats
}

// laneState is the single ledger row for one downstream shard. Every count
// exposed through LaneView is derived from this struct together with the
// ticket and loan tables, so quota, in-flight tickets, queue positions and
// loan generations always share one set of books.
type laneState struct {
	id       string
	quota    int
	inFlight int
	queue    []string
	head     int
	borrowed int
	lent     int
}

func (l *laneState) queuedCount() int { return len(l.queue) - l.head }

func (l *laneState) effectiveQuota() int { return l.quota + l.borrowed - l.lent }

func (l *laneState) frontID() string { return l.queue[l.head] }

func (l *laneState) popFront() {
	l.head++
	if l.head >= 64 && l.head*2 >= len(l.queue) {
		rest := make([]string, len(l.queue)-l.head)
		copy(rest, l.queue[l.head:])
		l.queue = rest
		l.head = 0
	}
}

func loanPairKey(from, to string) string { return from + "\x00" + to }

func loanRecordKey(from, to string, generation, seq uint64) string {
	return fmt.Sprintf("%s\x00%s\x00%d\x00%012d", from, to, generation, seq)
}

// NewDownstreamGate builds an empty gate with the given bounds.
func NewDownstreamGate(cfg GateLimits) *DownstreamGate {
	return &DownstreamGate{
		cfg:           cfg,
		generation:    1,
		targetLatency: cfg.TargetLatencyMicros,
		lanes:         make(map[string]*laneState),
		tickets:       make(map[string]*ticketEntry),
		loans:         make(map[string]*loanEntry),
	}
}

// ApplyQuotas replaces the bounds of the gate.
func (g *DownstreamGate) ApplyQuotas(cfg GateLimits) error {
	if !validGateLimits(cfg) {
		return ErrInvalidArgument
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = cfg
	g.targetLatency = cfg.TargetLatencyMicros
	return nil
}

// Limits returns the bounds the gate was built with.
func (g *DownstreamGate) Limits() GateLimits {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// BindLane registers one downstream lane with its initial concurrency quota.
func (g *DownstreamGate) BindLane(id string, initial int) (LaneView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if id == "" {
		return LaneView{}, ErrInvalidArgument
	}
	if _, exists := g.lanes[id]; exists {
		return LaneView{}, ErrLaneExists
	}
	if len(g.lanes) >= g.cfg.MaxLanes {
		return LaneView{}, ErrLaneCap
	}
	if initial < g.cfg.MinQuota || initial > g.cfg.MaxQuota {
		return LaneView{}, ErrQuotaRange
	}
	lane := &laneState{id: id, quota: initial}
	g.lanes[id] = lane
	return g.laneViewLocked(lane), nil
}

// UnbindLane removes an idle lane and returns its public view.
func (g *DownstreamGate) UnbindLane(id string) (LaneView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	lane := g.lanes[id]
	if lane == nil {
		return LaneView{}, ErrLaneMissing
	}
	if lane.inFlight != 0 || lane.queuedCount() != 0 || lane.borrowed != 0 || lane.lent != 0 {
		return LaneView{}, ErrLaneBusy
	}
	view := g.laneViewLocked(lane)
	delete(g.lanes, id)
	return view, nil
}

// LaneInfo reports the public view of one lane.
func (g *DownstreamGate) LaneInfo(id string) (LaneView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	lane := g.lanes[id]
	if lane == nil {
		return LaneView{}, false
	}
	return g.laneViewLocked(lane), true
}

// ListLanes reports every bound lane ordered by identifier.
func (g *DownstreamGate) ListLanes() []LaneView {
	g.mu.Lock()
	defer g.mu.Unlock()
	ids := make([]string, 0, len(g.lanes))
	for id := range g.lanes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	views := make([]LaneView, 0, len(ids))
	for _, id := range ids {
		views = append(views, g.laneViewLocked(g.lanes[id]))
	}
	return views
}

// LaneCount reports how many lanes are bound.
func (g *DownstreamGate) LaneCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.lanes)
}

// Reserve submits one admission ticket to a lane. A free quota slot admits the
// ticket immediately; otherwise the ticket waits in the lane queue until its
// deadline.
func (g *DownstreamGate) Reserve(ticketID, laneID string, deadline, now int64) (TicketView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	reject := func(err error) (TicketView, error) {
		g.stats.Rejected++
		return TicketView{}, err
	}

	if ticketID == "" {
		return reject(ErrInvalidArgument)
	}
	if _, exists := g.tickets[ticketID]; exists {
		return reject(ErrTicketExists)
	}
	lane := g.lanes[laneID]
	if lane == nil {
		return reject(ErrLaneMissing)
	}
	if deadline <= now {
		return reject(ErrDeadlinePassed)
	}

	if lane.inFlight >= lane.effectiveQuota() {
		if lane.queuedCount() >= g.cfg.QueueCapacity {
			return reject(ErrQueueFull)
		}
		position := lane.queuedCount()
		lane.queue = append(lane.queue, ticketID)
		view := TicketView{
			TicketID:      ticketID,
			Lane:          laneID,
			State:         TicketQueued,
			Deadline:      deadline,
			Position:      position,
			Generation:    g.generation,
			LatencyMicros: 0,
		}
		g.tickets[ticketID] = &ticketEntry{view: view}
		return view, nil
	}

	view := TicketView{
		TicketID:      ticketID,
		Lane:          laneID,
		State:         TicketAdmitted,
		Deadline:      deadline,
		Position:      -1,
		Generation:    g.generation,
		LatencyMicros: 0,
	}
	g.tickets[ticketID] = &ticketEntry{view: view}
	lane.inFlight++
	g.stats.Admitted++
	return view, nil
}

// Pump admits queued tickets of one lane while free quota slots remain and at
// most capacity tickets are released. Expired tickets are never admitted.
func (g *DownstreamGate) Pump(laneID string, now int64, capacity int) ([]TicketView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	lane := g.lanes[laneID]
	if lane == nil {
		return nil, ErrLaneMissing
	}
	if capacity < 0 {
		return nil, ErrInvalidArgument
	}
	admitted := make([]TicketView, 0)
	if capacity == 0 {
		return admitted, nil
	}

	inspected := 0
	budget := g.cfg.MaxComparePerAdmit
	if budget <= 0 {
		budget = int(^uint(0) >> 1)
	}
	for len(admitted) < capacity &&
		lane.inFlight < lane.effectiveQuota() &&
		lane.queuedCount() > 0 &&
		inspected < budget {
		id := lane.frontID()
		inspected++
		g.stats.Compared++

		entry := g.tickets[id]
		if entry == nil || entry.view.State != TicketQueued {
			lane.popFront()
			continue
		}
		if entry.view.Deadline <= now {
			lane.popFront()
			entry.view.State = TicketExpired
			entry.view.Position = -1
			g.stats.Expired++
			continue
		}

		lane.popFront()
		entry.view.State = TicketAdmitted
		entry.view.Position = -1
		lane.inFlight++
		g.stats.Admitted++
		admitted = append(admitted, entry.view)
	}
	return admitted, nil
}

// Settle finishes one admitted ticket and feeds its latency into the lane
// quota. Slow samples lower the quota and fast samples raise it.
func (g *DownstreamGate) Settle(ticketID string, latencyMicros int64) (TicketView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	entry := g.tickets[ticketID]
	if entry == nil {
		return TicketView{}, ErrTicketMissing
	}
	if latencyMicros <= 0 {
		return TicketView{}, ErrInvalidArgument
	}
	if entry.view.State != TicketAdmitted {
		return TicketView{}, ErrTicketState
	}
	lane := g.lanes[entry.view.Lane]
	if lane == nil {
		return TicketView{}, ErrLaneMissing
	}

	entry.view.State = TicketSettled
	entry.view.Position = -1
	entry.view.LatencyMicros = latencyMicros
	lane.inFlight--
	g.stats.Settled++
	g.adaptQuotaLocked(lane, latencyMicros)
	return entry.view, nil
}

// Expire marks every queued ticket whose deadline has passed as expired and
// releases its queue position. It reports how many tickets expired.
func (g *DownstreamGate) Expire(now int64) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	expired := 0
	for _, lane := range g.lanes {
		write := 0
		for _, id := range lane.queue[lane.head:] {
			entry := g.tickets[id]
			if entry != nil && entry.view.State == TicketQueued && entry.view.Deadline <= now {
				entry.view.State = TicketExpired
				entry.view.Position = -1
				g.stats.Expired++
				expired++
				continue
			}
			lane.queue[write] = id
			write++
		}
		lane.queue = lane.queue[:write]
		lane.head = 0
	}
	return expired, nil
}

// TicketInfo reports the public view of one ticket.
func (g *DownstreamGate) TicketInfo(ticketID string) (TicketView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry := g.tickets[ticketID]
	if entry == nil {
		return TicketView{}, false
	}
	view := entry.view
	if view.State == TicketQueued {
		if lane := g.lanes[view.Lane]; lane != nil {
			for position, id := range lane.queue[lane.head:] {
				if id == ticketID {
					view.Position = position
					break
				}
			}
		}
	}
	return view, true
}

// Queued reports the waiting tickets of one lane in queue order.
func (g *DownstreamGate) Queued(laneID string) []TicketView {
	g.mu.Lock()
	defer g.mu.Unlock()
	lane := g.lanes[laneID]
	if lane == nil {
		return nil
	}
	ids := lane.queue[lane.head:]
	views := make([]TicketView, 0, len(ids))
	for position, id := range ids {
		entry := g.tickets[id]
		if entry == nil {
			continue
		}
		view := entry.view
		view.State = TicketQueued
		view.Position = position
		views = append(views, view)
	}
	return views
}

// InFlight reports how many tickets of one lane are admitted.
func (g *DownstreamGate) InFlight(laneID string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	lane := g.lanes[laneID]
	if lane == nil {
		return 0
	}
	return lane.inFlight
}

// SetTargetLatency replaces the latency target used to shift lane quotas.
func (g *DownstreamGate) SetTargetLatency(micros int64) error {
	if micros <= 0 {
		return ErrInvalidArgument
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.targetLatency = micros
	return nil
}

// TargetLatency reports the latency target used to shift lane quotas.
func (g *DownstreamGate) TargetLatency() int64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.targetLatency
}

// LaneLimit reports the concurrency quota currently enforced on one lane.
func (g *DownstreamGate) LaneLimit(laneID string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	lane := g.lanes[laneID]
	if lane == nil {
		return 0
	}
	return lane.effectiveQuota()
}

// ShiftQuota moves the quota of one lane within the configured bounds. The new
// quota may not drop below the tickets already in flight.
func (g *DownstreamGate) ShiftQuota(laneID string, limit int) (QuotaView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	lane := g.lanes[laneID]
	if lane == nil {
		return QuotaView{}, ErrLaneMissing
	}
	if limit < g.cfg.MinQuota || limit > g.cfg.MaxQuota {
		return QuotaView{}, ErrQuotaRange
	}
	if limit < lane.inFlight {
		return QuotaView{}, ErrQuotaInUse
	}
	from := lane.quota
	lane.quota = limit
	g.stats.Shifted++
	return QuotaView{Lane: laneID, From: from, To: limit, Reason: ReasonManual}, nil
}

// LendQuota transfers quota from one lane to another under the current gate
// generation. The loan is tracked until it is reclaimed.
func (g *DownstreamGate) LendQuota(from, to string, amount int, generation uint64) (LoanView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if from == "" || to == "" || from == to {
		return LoanView{}, ErrInvalidArgument
	}
	lender := g.lanes[from]
	if lender == nil {
		return LoanView{}, ErrLaneMissing
	}
	borrower := g.lanes[to]
	if borrower == nil {
		return LoanView{}, ErrLaneMissing
	}
	if generation != g.generation {
		return LoanView{}, ErrStaleGeneration
	}
	if amount <= 0 {
		return LoanView{}, ErrQuotaRange
	}

	free := lender.quota - lender.lent - lender.inFlight
	if amount > free {
		return LoanView{}, ErrQuotaRange
	}
	outstanding := 0
	for _, loan := range g.loans {
		outstanding += loan.view.Amount
	}
	if outstanding+amount > g.cfg.MaxLoanTotal {
		return LoanView{}, ErrLoanCap
	}

	g.loanSeq++
	seq := g.loanSeq
	key := loanRecordKey(from, to, generation, seq)
	lender.lent += amount
	borrower.borrowed += amount
	entry := &loanEntry{
		seq: seq,
		view: LoanView{
			From:        from,
			To:          to,
			Amount:      amount,
			Generation:  generation,
			Outstanding: amount,
		},
	}
	g.loans[key] = entry
	g.stats.Loans++
	return entry.view, nil
}

// ReclaimLoan returns a lent quota to its original lane under the generation
// that issued the loan.
func (g *DownstreamGate) ReclaimLoan(from, to string, generation uint64) (LoanView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	var targetKey string
	var target *loanEntry
	pairHasLoan := false
	for key, loan := range g.loans {
		if loan.view.From != from || loan.view.To != to {
			continue
		}
		pairHasLoan = true
		if loan.view.Generation != generation {
			continue
		}
		if target == nil || loan.seq < target.seq {
			targetKey = key
			target = loan
		}
	}
	if target == nil {
		if pairHasLoan {
			return LoanView{}, ErrStaleGeneration
		}
		return LoanView{}, ErrLoanMissing
	}

	lender := g.lanes[from]
	borrower := g.lanes[to]
	if lender == nil || borrower == nil {
		delete(g.loans, targetKey)
		return LoanView{}, ErrLoanMissing
	}

	amount := target.view.Amount
	lender.lent -= amount
	borrower.borrowed -= amount
	settled := target.view
	settled.Outstanding = 0
	delete(g.loans, targetKey)
	g.stats.Reclaimed++
	return settled, nil
}

// OutstandingLoans reports how many quota loans are still outstanding.
func (g *DownstreamGate) OutstandingLoans() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.loans)
}

// Stats reports the counters of the gate.
func (g *DownstreamGate) Stats() GateStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.snapshotStatsLocked()
}

// ExportGate serializes lanes, tickets, loans, quotas and counters.
func (g *DownstreamGate) ExportGate() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	payload := persistGate{
		Version:       persistVersion,
		Generation:    g.generation,
		TargetLatency: g.targetLatency,
		Limits:        g.cfg,
		Stats:         g.snapshotStatsLocked(),
	}

	laneIDs := make([]string, 0, len(g.lanes))
	for id := range g.lanes {
		laneIDs = append(laneIDs, id)
	}
	sort.Strings(laneIDs)

	queuePositions := make(map[string]int)
	for _, id := range laneIDs {
		lane := g.lanes[id]
		queue := append([]string(nil), lane.queue[lane.head:]...)
		payload.Lanes = append(payload.Lanes, persistLane{
			ID:       id,
			Quota:    lane.quota,
			InFlight: lane.inFlight,
			Borrowed: lane.borrowed,
			Lent:     lane.lent,
			Queue:    queue,
		})
		for position, ticketID := range queue {
			queuePositions[ticketID] = position
		}
	}

	ticketIDs := make([]string, 0, len(g.tickets))
	for id := range g.tickets {
		ticketIDs = append(ticketIDs, id)
	}
	sort.Strings(ticketIDs)
	for _, id := range ticketIDs {
		view := g.tickets[id].view
		position := -1
		if view.State == TicketQueued {
			if recorded, ok := queuePositions[id]; ok {
				position = recorded
			} else {
				position = view.Position
			}
		}
		payload.Tickets = append(payload.Tickets, persistTicket{
			ID:            view.TicketID,
			Lane:          view.Lane,
			State:         view.State,
			Deadline:      view.Deadline,
			Position:      position,
			Generation:    view.Generation,
			LatencyMicros: view.LatencyMicros,
		})
	}

	loanKeys := make([]string, 0, len(g.loans))
	for key := range g.loans {
		loanKeys = append(loanKeys, key)
	}
	sort.Strings(loanKeys)
	for _, key := range loanKeys {
		view := g.loans[key].view
		payload.Loans = append(payload.Loans, persistLoan{
			From:       view.From,
			To:         view.To,
			Amount:     view.Amount,
			Generation: view.Generation,
		})
	}

	data, err := json.Marshal(&payload)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadGate, err)
	}
	return data, nil
}

// LoadGate validates an exported payload as a whole and replaces the gate
// state with it. A malformed payload leaves the gate untouched.
func (g *DownstreamGate) LoadGate(data []byte) error {
	restored, err := gateFromPayload(data)
	if err != nil {
		return err
	}
	g.mu.Lock()
	g.cfg = restored.cfg
	g.generation = restored.generation
	g.targetLatency = restored.targetLatency
	g.lanes = restored.lanes
	g.tickets = restored.tickets
	g.loans = restored.loans
	g.loanSeq = restored.loanSeq
	g.stats = restored.stats
	g.mu.Unlock()
	return nil
}

func (g *DownstreamGate) laneViewLocked(lane *laneState) LaneView {
	return LaneView{
		LaneID:     lane.id,
		Quota:      lane.quota,
		InFlight:   lane.inFlight,
		Queued:     lane.queuedCount(),
		Borrowed:   lane.borrowed,
		Lent:       lane.lent,
		Generation: g.generation,
	}
}

func (g *DownstreamGate) adaptQuotaLocked(lane *laneState, latencyMicros int64) {
	switch {
	case latencyMicros > g.targetLatency:
		if lane.quota > g.cfg.MinQuota {
			lane.quota--
			g.stats.Shifted++
		}
	case latencyMicros < g.targetLatency:
		if lane.quota < g.cfg.MaxQuota {
			lane.quota++
			g.stats.Shifted++
		}
	}
}

func (g *DownstreamGate) snapshotStatsLocked() GateStats {
	stats := g.stats
	stats.Lanes = len(g.lanes)
	stats.Queued = 0
	stats.InFlight = 0
	stats.QuotaTotal = 0
	stats.BorrowedTotal = 0
	for _, lane := range g.lanes {
		stats.Queued += lane.queuedCount()
		stats.InFlight += lane.inFlight
		stats.QuotaTotal += lane.effectiveQuota()
		stats.BorrowedTotal += lane.borrowed
	}
	return stats
}

// validGateLimits reports whether the bounds are usable.
func validGateLimits(cfg GateLimits) bool {
	return cfg.MinQuota > 0 && cfg.MaxQuota >= cfg.MinQuota &&
		cfg.QueueCapacity > 0 && cfg.MaxLanes > 0 &&
		cfg.MaxLoanTotal > 0 && cfg.TargetLatencyMicros > 0 &&
		cfg.MaxComparePerAdmit > 0
}

const persistVersion = 1

type persistGate struct {
	Version       int             `json:"version"`
	Generation    uint64          `json:"generation"`
	TargetLatency int64           `json:"targetLatencyMicros"`
	Limits        GateLimits      `json:"limits"`
	Lanes         []persistLane   `json:"lanes"`
	Tickets       []persistTicket `json:"tickets"`
	Loans         []persistLoan   `json:"loans"`
	Stats         GateStats       `json:"stats"`
}

type persistLane struct {
	ID       string   `json:"id"`
	Quota    int      `json:"quota"`
	InFlight int      `json:"inFlight"`
	Borrowed int      `json:"borrowed"`
	Lent     int      `json:"lent"`
	Queue    []string `json:"queue"`
}

type persistTicket struct {
	ID            string `json:"id"`
	Lane          string `json:"lane"`
	State         string `json:"state"`
	Deadline      int64  `json:"deadline"`
	Position      int    `json:"position"`
	Generation    uint64 `json:"generation"`
	LatencyMicros int64  `json:"latencyMicros"`
}

type persistLoan struct {
	From       string `json:"from"`
	To         string `json:"to"`
	Amount     int    `json:"amount"`
	Generation uint64 `json:"generation"`
}

func gateFromPayload(data []byte) (*DownstreamGate, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: empty payload", ErrBadGate)
	}
	var payload persistGate
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadGate, err)
	}
	if payload.Version != persistVersion {
		return nil, fmt.Errorf("%w: unsupported payload version", ErrBadGate)
	}
	if !validGateLimits(payload.Limits) {
		return nil, fmt.Errorf("%w: invalid gate limits", ErrBadGate)
	}
	if payload.Generation == 0 {
		return nil, fmt.Errorf("%w: missing gate generation", ErrBadGate)
	}
	if payload.TargetLatency <= 0 {
		return nil, fmt.Errorf("%w: invalid target latency", ErrBadGate)
	}
	if len(payload.Lanes) > payload.Limits.MaxLanes {
		return nil, fmt.Errorf("%w: too many lanes", ErrBadGate)
	}

	restored := NewDownstreamGate(payload.Limits)
	restored.generation = payload.Generation
	restored.targetLatency = payload.TargetLatency

	laneIDs := make(map[string]struct{}, len(payload.Lanes))
	for _, lanePayload := range payload.Lanes {
		if lanePayload.ID == "" {
			return nil, fmt.Errorf("%w: empty lane id", ErrBadGate)
		}
		if _, exists := laneIDs[lanePayload.ID]; exists {
			return nil, fmt.Errorf("%w: duplicate lane %q", ErrBadGate, lanePayload.ID)
		}
		laneIDs[lanePayload.ID] = struct{}{}
		if lanePayload.Quota < payload.Limits.MinQuota || lanePayload.Quota > payload.Limits.MaxQuota {
			return nil, fmt.Errorf("%w: lane %q quota out of range", ErrBadGate, lanePayload.ID)
		}
		if lanePayload.InFlight < 0 || lanePayload.Borrowed < 0 || lanePayload.Lent < 0 {
			return nil, fmt.Errorf("%w: lane %q negative counters", ErrBadGate, lanePayload.ID)
		}
		restored.lanes[lanePayload.ID] = &laneState{
			id:       lanePayload.ID,
			quota:    lanePayload.Quota,
			inFlight: lanePayload.InFlight,
			borrowed: lanePayload.Borrowed,
			lent:     lanePayload.Lent,
			queue:    append([]string(nil), lanePayload.Queue...),
		}
	}

	ticketIDs := make(map[string]struct{}, len(payload.Tickets))
	queuedTickets := make(map[string][]string)
	admittedByLane := make(map[string]int)
	for _, ticketPayload := range payload.Tickets {
		if ticketPayload.ID == "" {
			return nil, fmt.Errorf("%w: empty ticket id", ErrBadGate)
		}
		if _, exists := ticketIDs[ticketPayload.ID]; exists {
			return nil, fmt.Errorf("%w: duplicate ticket %q", ErrBadGate, ticketPayload.ID)
		}
		ticketIDs[ticketPayload.ID] = struct{}{}
		lane := restored.lanes[ticketPayload.Lane]
		if lane == nil {
			return nil, fmt.Errorf("%w: ticket %q references missing lane", ErrBadGate, ticketPayload.ID)
		}
		switch ticketPayload.State {
		case TicketQueued:
			queuedTickets[ticketPayload.Lane] = append(queuedTickets[ticketPayload.Lane], ticketPayload.ID)
		case TicketAdmitted:
			admittedByLane[ticketPayload.Lane]++
		case TicketSettled, TicketExpired:
		default:
			return nil, fmt.Errorf("%w: ticket %q has unknown state %q", ErrBadGate, ticketPayload.ID, ticketPayload.State)
		}
		position := -1
		if ticketPayload.State == TicketQueued {
			position = ticketPayload.Position
		}
		restored.tickets[ticketPayload.ID] = &ticketEntry{view: TicketView{
			TicketID:      ticketPayload.ID,
			Lane:          ticketPayload.Lane,
			State:         ticketPayload.State,
			Deadline:      ticketPayload.Deadline,
			Position:      position,
			Generation:    ticketPayload.Generation,
			LatencyMicros: ticketPayload.LatencyMicros,
		}}
	}

	for laneID, lane := range restored.lanes {
		if len(lane.queue) != len(queuedTickets[laneID]) {
			return nil, fmt.Errorf("%w: lane %q queue and ticket books disagree", ErrBadGate, laneID)
		}
		seen := make(map[string]struct{}, len(lane.queue))
		for position, ticketID := range lane.queue {
			entry := restored.tickets[ticketID]
			if entry == nil || entry.view.State != TicketQueued || entry.view.Lane != laneID {
				return nil, fmt.Errorf("%w: lane %q queue entry %q is not a queued ticket", ErrBadGate, laneID, ticketID)
			}
			if _, duplicate := seen[ticketID]; duplicate {
				return nil, fmt.Errorf("%w: lane %q repeats queue entry %q", ErrBadGate, laneID, ticketID)
			}
			seen[ticketID] = struct{}{}
			entry.view.Position = position
		}
		for _, ticketID := range queuedTickets[laneID] {
			if _, ok := seen[ticketID]; !ok {
				return nil, fmt.Errorf("%w: queued ticket %q missing from lane queue", ErrBadGate, ticketID)
			}
		}
		if lane.inFlight != admittedByLane[laneID] {
			return nil, fmt.Errorf("%w: lane %q in-flight count disagrees with admitted tickets", ErrBadGate, laneID)
		}
		if lane.queuedCount() > payload.Limits.QueueCapacity {
			return nil, fmt.Errorf("%w: lane %q queue exceeds capacity", ErrBadGate, laneID)
		}
	}

	lentTotals := make(map[string]int)
	borrowedTotals := make(map[string]int)
	totalLent := 0
	for index, loanPayload := range payload.Loans {
		if loanPayload.From == "" || loanPayload.To == "" || loanPayload.From == loanPayload.To {
			return nil, fmt.Errorf("%w: loan has invalid parties", ErrBadGate)
		}
		lender := restored.lanes[loanPayload.From]
		borrower := restored.lanes[loanPayload.To]
		if lender == nil || borrower == nil {
			return nil, fmt.Errorf("%w: loan references missing lane", ErrBadGate)
		}
		if loanPayload.Amount <= 0 || loanPayload.Generation == 0 {
			return nil, fmt.Errorf("%w: loan has invalid amount or generation", ErrBadGate)
		}
		seq := uint64(index + 1)
		key := loanRecordKey(loanPayload.From, loanPayload.To, loanPayload.Generation, seq)
		restored.loans[key] = &loanEntry{seq: seq, view: LoanView{
			From:        loanPayload.From,
			To:          loanPayload.To,
			Amount:      loanPayload.Amount,
			Generation:  loanPayload.Generation,
			Outstanding: loanPayload.Amount,
		}}
		lentTotals[loanPayload.From] += loanPayload.Amount
		borrowedTotals[loanPayload.To] += loanPayload.Amount
		totalLent += loanPayload.Amount
	}
	restored.loanSeq = uint64(len(payload.Loans))
	if totalLent > payload.Limits.MaxLoanTotal {
		return nil, fmt.Errorf("%w: loan total exceeds ceiling", ErrBadGate)
	}
	for laneID, lane := range restored.lanes {
		if lane.lent != lentTotals[laneID] || lane.borrowed != borrowedTotals[laneID] {
			return nil, fmt.Errorf("%w: lane %q loan totals disagree with loan book", ErrBadGate, laneID)
		}
	}

	restored.stats = payload.Stats
	restored.stats.Lanes = len(restored.lanes)
	restored.stats.Queued = 0
	restored.stats.InFlight = 0
	restored.stats.QuotaTotal = 0
	restored.stats.BorrowedTotal = 0
	for _, lane := range restored.lanes {
		restored.stats.Queued += lane.queuedCount()
		restored.stats.InFlight += lane.inFlight
		restored.stats.QuotaTotal += lane.effectiveQuota()
		restored.stats.BorrowedTotal += lane.borrowed
	}
	return restored, nil
}
