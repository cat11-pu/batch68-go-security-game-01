package task

import (
	"bytes"
	"container/heap"
	"encoding/binary"
	"encoding/gob"
	"errors"
	"fmt"
	"hash/crc32"
	"sync"
)

// Errors reported by the trade queue.
var (
	ErrInvalidConfig   = errors.New("invalid trade config")
	ErrInvalidArgument = errors.New("invalid trade argument")
	ErrSelfTrade       = errors.New("trade with oneself")
	ErrQueueFull       = errors.New("trade queue full")
	ErrPlayerBusy      = errors.New("player already holds a pending trade")
	ErrPairPending     = errors.New("pair already holds a trade")
	ErrRequestMissing  = errors.New("trade request not found")
	ErrNotCounterparty = errors.New("actor is not the requested counterparty")
	ErrRequestExpired  = errors.New("trade request expired")
	ErrSessionLimit    = errors.New("open trade session limit reached")
	ErrSessionMissing  = errors.New("trade session not found")
	ErrClockBackwards  = errors.New("clock moved backwards")
	ErrBadSnapshot     = errors.New("malformed trade snapshot")
	ErrInvariant       = errors.New("trade queue invariant violated")
)

// Ticket status values.
const (
	TradePending   = "pending"
	TradeAccepted  = "accepted"
	TradeCompleted = "completed"
	TradeAborted   = "aborted"
	TradeWithdrawn = "withdrawn"
	TradeDeclined  = "declined"
	TradeExpired   = "expired"
)

// TradeConfig bounds one trade queue instance.
type TradeConfig struct {
	MaxRequests int
	MaxSessions int
	MaxScan     int
	RequestTTL  int64
}

// TradeRequest asks to open a trade with another player.
type TradeRequest struct {
	ID   string
	From string
	To   string
}

// TradeTicket reports one queued or accepted request.
type TradeTicket struct {
	ID        string
	From      string
	To        string
	Position  int
	Submitted int64
	ExpiresAt int64
	Status    string
	Revision  uint64
}

// TradeSession reports one open trade.
type TradeSession struct {
	RequestID string
	From      string
	To        string
	OpenedAt  int64
	Revision  uint64
}

// TradeSettlement reports one closed trade.
type TradeSettlement struct {
	RequestID string
	From      string
	To        string
	OpenedAt  int64
	ClosedAt  int64
	Outcome   string
	Revision  uint64
}

// SweepReport describes one expiry pass over the queue.
type SweepReport struct {
	Now        int64
	Expired    int
	Remaining  int
	Generation uint64
}

// CompactionReport describes one compaction pass.
type CompactionReport struct {
	Generation uint64
	Before     int
	After      int
	Dropped    int
}

// QueueSummary reports the shape of the retained materials.
type QueueSummary struct {
	Requests   int
	Sessions   int
	Segments   int
	Generation uint64
}

// TradeStats counts the activity of one queue.
type TradeStats struct {
	Submitted    int64
	Withdrawn    int64
	Declined     int64
	Expired      int64
	Accepted     int64
	Completed    int64
	Aborted      int64
	Rejected     int64
	Pending      int
	OpenSessions int
	Entries      int
	Segments     int
	Compacted    int64
	Compactions  int64
	Scanned      int
	Restores     int64
}

// requestRow is one internal pending queue record.
type requestRow struct {
	id         string
	from       string
	to         string
	submitted  int64
	expiresAt  int64
	status     string
	revision   uint64
	queueIndex int
}

// sessionRow is one internal open trade.
type sessionRow struct {
	requestID string
	from      string
	to        string
	submitted int64
	expiresAt int64
	openedAt  int64
	revision  uint64
}

// queueNote is one internal material line.
type queueNote struct {
	revision uint64
	kind     string
	request  string
	from     string
	to       string
	live     bool
}

type pairKey struct {
	left  string
	right string
}

type expiryHeap []int64

func (h expiryHeap) Len() int           { return len(h) }
func (h expiryHeap) Less(i, j int) bool { return h[i] < h[j] }
func (h expiryHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }

func (h *expiryHeap) Push(value any) {
	*h = append(*h, value.(int64))
}

func (h *expiryHeap) Pop() any {
	old := *h
	last := len(old) - 1
	value := old[last]
	*h = old[:last]
	return value
}

const (
	snapshotMagic   = "GSBTRADEQ1"
	snapshotVersion = byte(1)
)

type snapshotRequestRow struct {
	ID         string
	From       string
	To         string
	Submitted  int64
	ExpiresAt  int64
	Status     string
	Revision   uint64
	QueueIndex int
}

type snapshotSessionRow struct {
	RequestID string
	From      string
	To        string
	Submitted int64
	ExpiresAt int64
	OpenedAt  int64
	Revision  uint64
}

type snapshotNoteRow struct {
	Revision uint64
	Kind     string
	Request  string
	From     string
	To       string
	Live     bool
}

type snapshotPairEntry struct {
	Left      string
	Right     string
	RequestID string
}

type tradeSnapshot struct {
	Version        byte
	Generation     uint64
	Now            int64
	Requests       map[string]snapshotRequestRow
	Order          []string
	Sessions       map[string]snapshotSessionRow
	PairIndex      []snapshotPairEntry
	PlayerIndex    map[string]string
	ExpiryBuckets  map[int64][]string
	Notes          []snapshotNoteRow
	Segments       int
	LastCompaction CompactionReport
	Stats          TradeStats
}

// TradeQueue arbitrates trade requests and their pair index.
type TradeQueue struct {
	cfg TradeConfig

	mu            sync.Mutex
	generation    uint64
	now           int64
	requests      map[string]*requestRow
	order         []string
	sessions      map[string]*sessionRow
	pairIndex     map[pairKey]string
	playerIndex   map[string]string
	expiryBuckets map[int64][]string
	expiryTimes   expiryHeap
	notes         []queueNote
	segments      int
	lastFold      CompactionReport
	stats         TradeStats
}

// NewTradeQueue builds a usable, empty trade queue with the given bounds.
func NewTradeQueue(cfg TradeConfig) *TradeQueue {
	return &TradeQueue{
		cfg:           cfg,
		requests:      make(map[string]*requestRow),
		sessions:      make(map[string]*sessionRow),
		pairIndex:     make(map[pairKey]string),
		playerIndex:   make(map[string]string),
		expiryBuckets: make(map[int64][]string),
		expiryTimes:   make(expiryHeap, 0),
	}
}

// Config returns the bounds the queue was built with.
func (q *TradeQueue) Config() TradeConfig {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.cfg
}

// Reconfigure replaces the bounds used by later operations.
func (q *TradeQueue) Reconfigure(cfg TradeConfig) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !validTradeConfig(cfg) {
		return ErrInvalidConfig
	}
	q.cfg = cfg
	return nil
}

func validTradeConfig(cfg TradeConfig) bool {
	return cfg.MaxRequests > 0 && cfg.MaxSessions > 0 && cfg.MaxScan > 0 && cfg.RequestTTL > 0
}

func pairKeyFor(playerA, playerB string) pairKey {
	if playerA > playerB {
		playerA, playerB = playerB, playerA
	}
	return pairKey{left: playerA, right: playerB}
}

func (q *TradeQueue) rejectLocked(err error) error {
	q.stats.Rejected++
	return err
}

func (q *TradeQueue) bindActiveLocked(requestID, from, to string) {
	q.pairIndex[pairKeyFor(from, to)] = requestID
	q.playerIndex[from] = requestID
	q.playerIndex[to] = requestID
}

func (q *TradeQueue) unbindActiveLocked(requestID, from, to string) {
	key := pairKeyFor(from, to)
	if q.pairIndex[key] == requestID {
		delete(q.pairIndex, key)
	}
	if q.playerIndex[from] == requestID {
		delete(q.playerIndex, from)
	}
	if q.playerIndex[to] == requestID {
		delete(q.playerIndex, to)
	}
}

func (q *TradeQueue) appendNoteLocked(kind, requestID, from, to string, live bool) {
	q.notes = append(q.notes, queueNote{
		revision: q.generation,
		kind:     kind,
		request:  requestID,
		from:     from,
		to:       to,
		live:     live,
	})
	q.stats.Entries = len(q.notes)
	if q.segments == 0 {
		q.segments = 1
	}
	q.stats.Segments = q.segments
	q.stats.Scanned = 1
}

func (q *TradeQueue) addExpiryLocked(row *requestRow) {
	if _, exists := q.expiryBuckets[row.expiresAt]; !exists {
		heap.Push(&q.expiryTimes, row.expiresAt)
	}
	q.expiryBuckets[row.expiresAt] = append(q.expiryBuckets[row.expiresAt], row.id)
}

func (q *TradeQueue) removeOrderLocked(requestID string) {
	row := q.requests[requestID]
	if row == nil {
		return
	}
	index := row.queueIndex
	if index < 0 || index >= len(q.order) || q.order[index] != requestID {
		return
	}
	q.order = append(q.order[:index], q.order[index+1:]...)
	for next := index; next < len(q.order); next++ {
		if nextRow := q.requests[q.order[next]]; nextRow != nil {
			nextRow.queueIndex = next
		}
	}
}

func (q *TradeQueue) rebuildOrderLocked() {
	kept := q.order[:0]
	for _, requestID := range q.order {
		row := q.requests[requestID]
		if row == nil || row.status != TradePending {
			continue
		}
		row.queueIndex = len(kept)
		kept = append(kept, requestID)
	}
	q.order = kept
}

func (q *TradeQueue) closePendingLocked(row *requestRow, kind string) {
	q.unbindActiveLocked(row.id, row.from, row.to)
	q.appendNoteLocked(kind, row.id, row.from, row.to, false)
	delete(q.requests, row.id)
}

// sweepScanBudgetLocked returns the maximum number of expiry entries one
// Sweep call may inspect. A non-positive configured bound is treated as
// unlimited so a zero-value config still makes progress.
func (q *TradeQueue) sweepScanBudgetLocked() int {
	if q.cfg.MaxScan > 0 {
		return q.cfg.MaxScan
	}
	return int(^uint(0) >> 1)
}

// rebuildIndexesLocked reconstructs the pair and player indexes from the
// requests and sessions that are still active. A bulk expiry uses one map
// replacement instead of one map removal per ended request, so draining
// fifty thousand due rows stays a linear scan with constant index work when
// nothing survives.
func (q *TradeQueue) rebuildIndexesLocked() {
	active := len(q.requests) + len(q.sessions)
	pairIndex := make(map[pairKey]string, active)
	playerIndex := make(map[string]string, 2*active)
	for requestID, row := range q.requests {
		if row == nil || row.status != TradePending {
			continue
		}
		pairIndex[pairKeyFor(row.from, row.to)] = requestID
		playerIndex[row.from] = requestID
		playerIndex[row.to] = requestID
	}
	for requestID, session := range q.sessions {
		if session == nil {
			continue
		}
		pairIndex[pairKeyFor(session.from, session.to)] = requestID
		playerIndex[session.from] = requestID
		playerIndex[session.to] = requestID
	}
	q.pairIndex = pairIndex
	q.playerIndex = playerIndex
}

// appendBatchNoteLocked records one whole sweep pass as a single material
// line. The ended rows it covers are folded into live baselines by Compact.
func (q *TradeQueue) appendBatchNoteLocked(kind string) {
	q.notes = append(q.notes, queueNote{
		revision: q.generation,
		kind:     kind,
		live:     false,
	})
	q.stats.Entries = len(q.notes)
	if q.segments == 0 {
		q.segments = 1
	}
	q.stats.Segments = q.segments
}

func ticketForPendingRow(row *requestRow) TradeTicket {
	return TradeTicket{
		ID:        row.id,
		From:      row.from,
		To:        row.to,
		Position:  row.queueIndex + 1,
		Submitted: row.submitted,
		ExpiresAt: row.expiresAt,
		Status:    row.status,
		Revision:  row.revision,
	}
}

func ticketForSessionRow(session *sessionRow) TradeTicket {
	return TradeTicket{
		ID:        session.requestID,
		From:      session.from,
		To:        session.to,
		Position:  0,
		Submitted: session.submitted,
		ExpiresAt: session.expiresAt,
		Status:    TradeAccepted,
		Revision:  session.revision,
	}
}

func sessionView(session *sessionRow) TradeSession {
	return TradeSession{
		RequestID: session.requestID,
		From:      session.from,
		To:        session.to,
		OpenedAt:  session.openedAt,
		Revision:  session.revision,
	}
}

// Submit queues one trade request.
func (q *TradeQueue) Submit(req TradeRequest, now int64) (TradeTicket, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if req.ID == "" || req.From == "" || req.To == "" {
		return TradeTicket{}, q.rejectLocked(ErrInvalidArgument)
	}
	if req.From == req.To {
		return TradeTicket{}, q.rejectLocked(ErrSelfTrade)
	}
	if len(q.order) >= q.cfg.MaxRequests {
		return TradeTicket{}, q.rejectLocked(ErrQueueFull)
	}
	if _, exists := q.requests[req.ID]; exists {
		return TradeTicket{}, q.rejectLocked(ErrInvalidArgument)
	}

	pair := pairKeyFor(req.From, req.To)
	if _, exists := q.pairIndex[pair]; exists {
		return TradeTicket{}, q.rejectLocked(ErrPairPending)
	}
	if _, exists := q.playerIndex[req.From]; exists {
		return TradeTicket{}, q.rejectLocked(ErrPlayerBusy)
	}
	if _, exists := q.playerIndex[req.To]; exists {
		return TradeTicket{}, q.rejectLocked(ErrPlayerBusy)
	}

	q.generation++
	row := &requestRow{
		id:         req.ID,
		from:       req.From,
		to:         req.To,
		submitted:  now,
		expiresAt:  now + q.cfg.RequestTTL,
		status:     TradePending,
		revision:   q.generation,
		queueIndex: len(q.order),
	}
	q.requests[row.id] = row
	q.order = append(q.order, row.id)
	q.bindActiveLocked(row.id, row.from, row.to)
	q.addExpiryLocked(row)

	q.stats.Submitted++
	q.stats.Pending = len(q.order)
	q.appendNoteLocked(TradePending, row.id, row.from, row.to, true)
	return ticketForPendingRow(row), nil
}

// Withdraw removes one pending request at the requester's wish.
func (q *TradeQueue) Withdraw(id string) error {
	q.mu.Lock()
	defer q.mu.Unlock()

	row, exists := q.requests[id]
	if !exists || row.status != TradePending {
		return q.rejectLocked(ErrRequestMissing)
	}

	q.generation++
	row.status = TradeWithdrawn
	row.revision = q.generation
	q.removeOrderLocked(id)
	q.closePendingLocked(row, TradeWithdrawn)

	q.stats.Withdrawn++
	q.stats.Pending = len(q.order)
	return nil
}

// Accept is called by the requested player to open a trade session.
func (q *TradeQueue) Accept(id, actor string, now int64) (TradeSession, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	row, exists := q.requests[id]
	if !exists || row.status != TradePending {
		return TradeSession{}, q.rejectLocked(ErrRequestMissing)
	}
	if actor != row.to {
		return TradeSession{}, q.rejectLocked(ErrNotCounterparty)
	}
	if now >= row.expiresAt {
		q.generation++
		q.removeOrderLocked(id)
		q.closePendingLocked(row, TradeExpired)
		q.stats.Expired++
		q.stats.Pending = len(q.order)
		return TradeSession{}, ErrRequestExpired
	}
	if len(q.sessions) >= q.cfg.MaxSessions {
		return TradeSession{}, q.rejectLocked(ErrSessionLimit)
	}

	q.generation++
	session := &sessionRow{
		requestID: id,
		from:      row.from,
		to:        row.to,
		submitted: row.submitted,
		expiresAt: row.expiresAt,
		openedAt:  now,
		revision:  q.generation,
	}
	q.sessions[id] = session

	q.appendNoteLocked(TradeAccepted, id, row.from, row.to, true)
	q.removeOrderLocked(id)
	delete(q.requests, id)

	q.stats.Accepted++
	q.stats.Pending = len(q.order)
	q.stats.OpenSessions = len(q.sessions)
	return sessionView(session), nil
}

// Decline is called by the requested player to refuse a pending request.
func (q *TradeQueue) Decline(id, actor string) error {
	q.mu.Lock()
	defer q.mu.Unlock()

	row, exists := q.requests[id]
	if !exists || row.status != TradePending {
		return q.rejectLocked(ErrRequestMissing)
	}
	if actor != row.to {
		return q.rejectLocked(ErrNotCounterparty)
	}

	q.generation++
	row.status = TradeDeclined
	row.revision = q.generation
	q.removeOrderLocked(id)
	q.closePendingLocked(row, TradeDeclined)

	q.stats.Declined++
	q.stats.Pending = len(q.order)
	return nil
}

// Complete settles one open session.
func (q *TradeQueue) Complete(id string, now int64) (TradeSettlement, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	session, exists := q.sessions[id]
	if !exists {
		return TradeSettlement{}, q.rejectLocked(ErrSessionMissing)
	}

	q.generation++
	q.unbindActiveLocked(id, session.from, session.to)
	q.appendNoteLocked(TradeCompleted, id, session.from, session.to, false)
	delete(q.sessions, id)

	q.stats.Completed++
	q.stats.OpenSessions = len(q.sessions)
	return TradeSettlement{
		RequestID: session.requestID,
		From:      session.from,
		To:        session.to,
		OpenedAt:  session.openedAt,
		ClosedAt:  now,
		Outcome:   TradeCompleted,
		Revision:  q.generation,
	}, nil
}

// Abort closes one open session without a settlement.
func (q *TradeQueue) Abort(id string) error {
	q.mu.Lock()
	defer q.mu.Unlock()

	session, exists := q.sessions[id]
	if !exists {
		return q.rejectLocked(ErrSessionMissing)
	}

	q.generation++
	q.unbindActiveLocked(id, session.from, session.to)
	q.appendNoteLocked(TradeAborted, id, session.from, session.to, false)
	delete(q.sessions, id)

	q.stats.Aborted++
	q.stats.OpenSessions = len(q.sessions)
	return nil
}

// Session reports the open session of one request.
func (q *TradeQueue) Session(id string) (TradeSession, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()

	session, exists := q.sessions[id]
	if !exists {
		return TradeSession{}, false
	}
	return sessionView(session), true
}

// LookupRequest reports one queued or accepted request.
func (q *TradeQueue) LookupRequest(id string) (TradeTicket, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if row, exists := q.requests[id]; exists {
		return ticketForPendingRow(row), true
	}
	if session, exists := q.sessions[id]; exists {
		return ticketForSessionRow(session), true
	}
	return TradeTicket{}, false
}

// PendingFor reports the pending request the player submitted.
func (q *TradeQueue) PendingFor(player string) (TradeTicket, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()

	requestID, exists := q.playerIndex[player]
	if !exists {
		return TradeTicket{}, false
	}
	row, exists := q.requests[requestID]
	if !exists || row.from != player {
		return TradeTicket{}, false
	}
	return ticketForPendingRow(row), true
}

// PairLookup reports the trade a pair of players already holds.
func (q *TradeQueue) PairLookup(a, b string) (TradeTicket, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()

	requestID, exists := q.pairIndex[pairKeyFor(a, b)]
	if !exists {
		return TradeTicket{}, false
	}
	if row, exists := q.requests[requestID]; exists {
		return ticketForPendingRow(row), true
	}
	if session, exists := q.sessions[requestID]; exists {
		return ticketForSessionRow(session), true
	}
	return TradeTicket{}, false
}

// Position reports the one-based queue position of a pending request.
func (q *TradeQueue) Position(id string) int {
	q.mu.Lock()
	defer q.mu.Unlock()

	row, exists := q.requests[id]
	if !exists || row.status != TradePending {
		return 0
	}
	return row.queueIndex + 1
}

// Depth reports how many requests are pending.
func (q *TradeQueue) Depth() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.order)
}

// Sweep expires every pending request that is due.
func (q *TradeQueue) Sweep(now int64) (SweepReport, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if now < q.now {
		return SweepReport{}, q.rejectLocked(ErrClockBackwards)
	}
	q.now = now

	budget := q.sweepScanBudgetLocked()
	examined := 0
	expired := 0
	expiredRows := make([]*requestRow, 0)

	// Pop due deadline buckets in deadline order, but inspect at most the
	// configured scan budget of entries per pass. A bucket cut by the budget
	// is pushed back with its unprocessed tail for the next sweep.
	for examined < budget && len(q.expiryTimes) > 0 && q.expiryTimes[0] <= now {
		expiresAt := heap.Pop(&q.expiryTimes).(int64)
		requestIDs := q.expiryBuckets[expiresAt]
		delete(q.expiryBuckets, expiresAt)

		take := len(requestIDs)
		if remaining := budget - examined; take > remaining {
			take = remaining
		}
		for i := 0; i < take; i++ {
			requestID := requestIDs[i]
			examined++
			row := q.requests[requestID]
			if row == nil || row.status != TradePending || row.expiresAt > now {
				continue
			}
			delete(q.requests, requestID)
			expiredRows = append(expiredRows, row)
			expired++
		}

		if take < len(requestIDs) {
			q.expiryBuckets[expiresAt] = requestIDs[take:]
			heap.Push(&q.expiryTimes, expiresAt)
		}
	}

	if expired > 0 {
		q.generation++
		q.rebuildOrderLocked()
		// Small batches release their indexes one row at a time so a
		// budget-bounded pass stays proportional to the scan budget; a
		// drain that removes at least as many rows as survive rebuilds the
		// indexes in one map replacement.
		survivors := len(q.requests) + len(q.sessions)
		if len(expiredRows) >= survivors {
			q.rebuildIndexesLocked()
		} else {
			for _, row := range expiredRows {
				q.unbindActiveLocked(row.id, row.from, row.to)
			}
		}
		q.appendBatchNoteLocked(TradeExpired)
		q.stats.Expired += int64(expired)
		q.stats.Pending = len(q.order)
	}
	q.stats.Scanned = examined

	return SweepReport{
		Now:        now,
		Expired:    expired,
		Remaining:  len(q.order),
		Generation: q.generation,
	}, nil
}

// Compact folds ended queue slots into live baselines.
func (q *TradeQueue) Compact() (CompactionReport, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	before := len(q.notes)
	q.generation++

	baselines := make([]queueNote, 0, len(q.order))
	for _, requestID := range q.order {
		row := q.requests[requestID]
		if row == nil {
			continue
		}
		baselines = append(baselines, queueNote{
			revision: q.generation,
			kind:     "baseline",
			request:  requestID,
			from:     row.from,
			to:       row.to,
			live:     true,
		})
	}

	q.notes = baselines
	q.segments = 0
	if len(baselines) > 0 {
		q.segments = 1
	}

	after := len(baselines)
	dropped := before - after
	if dropped < 0 {
		dropped = 0
	}
	report := CompactionReport{
		Generation: q.generation,
		Before:     before,
		After:      after,
		Dropped:    dropped,
	}
	q.lastFold = report
	q.stats.Entries = after
	q.stats.Segments = q.segments
	q.stats.Compactions++
	q.stats.Compacted += int64(dropped)
	q.stats.Scanned = before
	return report, nil
}

// LastCompaction reports the most recent compaction pass.
func (q *TradeQueue) LastCompaction() CompactionReport {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.lastFold
}

// QueueSummary reports the shape of the retained materials.
func (q *TradeQueue) QueueSummary() QueueSummary {
	q.mu.Lock()
	defer q.mu.Unlock()
	return QueueSummary{
		Requests:   len(q.requests),
		Sessions:   len(q.sessions),
		Segments:   q.segments,
		Generation: q.generation,
	}
}

// Stats reports the counters of the queue.
func (q *TradeQueue) Stats() TradeStats {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.stats
}

// Generation reports the current revision.
func (q *TradeQueue) Generation() uint64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.generation
}

// Validate checks the internal consistency of the queue.
func (q *TradeQueue) Validate() error {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.validateLocked()
}

func (q *TradeQueue) validateLocked() error {
	if q.stats.Pending != len(q.order) || q.stats.Pending != len(q.requests) {
		return ErrInvariant
	}
	if q.stats.OpenSessions != len(q.sessions) {
		return ErrInvariant
	}
	if q.stats.Entries != len(q.notes) || q.stats.Segments != q.segments {
		return ErrInvariant
	}

	orderPositions := make(map[string]int, len(q.order))
	for position, requestID := range q.order {
		if _, duplicate := orderPositions[requestID]; duplicate {
			return ErrInvariant
		}
		orderPositions[requestID] = position
		row := q.requests[requestID]
		if row == nil || row.id != requestID || row.status != TradePending || row.queueIndex != position {
			return ErrInvariant
		}
	}

	activeCount := len(q.requests) + len(q.sessions)
	if len(q.pairIndex) != activeCount {
		return ErrInvariant
	}

	owners := make(map[string]string, 2*activeCount)
	checkActive := func(requestID, from, to string) error {
		key := pairKeyFor(from, to)
		if q.pairIndex[key] != requestID {
			return ErrInvariant
		}
		for _, player := range []string{from, to} {
			if q.playerIndex[player] != requestID {
				return ErrInvariant
			}
			if previous, exists := owners[player]; exists && previous != requestID {
				return ErrInvariant
			}
			owners[player] = requestID
		}
		return nil
	}

	for requestID, row := range q.requests {
		if row.id != requestID {
			return ErrInvariant
		}
		position, exists := orderPositions[requestID]
		if !exists || row.queueIndex != position {
			return ErrInvariant
		}
		if _, hasSession := q.sessions[requestID]; hasSession {
			return ErrInvariant
		}
		if err := checkActive(requestID, row.from, row.to); err != nil {
			return err
		}
	}

	for requestID, session := range q.sessions {
		if session.requestID != requestID {
			return ErrInvariant
		}
		if _, hasRequest := q.requests[requestID]; hasRequest {
			return ErrInvariant
		}
		if err := checkActive(requestID, session.from, session.to); err != nil {
			return err
		}
	}

	if len(q.playerIndex) != len(owners) {
		return ErrInvariant
	}
	for player, requestID := range q.playerIndex {
		if owners[player] != requestID {
			return ErrInvariant
		}
	}

	return nil
}

// Snapshot exports the queue as opaque bytes.
func (q *TradeQueue) Snapshot() ([]byte, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	snapshot := tradeSnapshot{
		Version:        snapshotVersion,
		Generation:     q.generation,
		Now:            q.now,
		Requests:       make(map[string]snapshotRequestRow, len(q.requests)),
		Order:          append([]string(nil), q.order...),
		Sessions:       make(map[string]snapshotSessionRow, len(q.sessions)),
		PairIndex:      make([]snapshotPairEntry, 0, len(q.pairIndex)),
		PlayerIndex:    make(map[string]string, len(q.playerIndex)),
		ExpiryBuckets:  make(map[int64][]string, len(q.expiryBuckets)),
		Notes:          make([]snapshotNoteRow, 0, len(q.notes)),
		Segments:       q.segments,
		LastCompaction: q.lastFold,
		Stats:          q.stats,
	}

	for id, row := range q.requests {
		snapshot.Requests[id] = snapshotRequestRow{
			ID:         row.id,
			From:       row.from,
			To:         row.to,
			Submitted:  row.submitted,
			ExpiresAt:  row.expiresAt,
			Status:     row.status,
			Revision:   row.revision,
			QueueIndex: row.queueIndex,
		}
	}
	for id, session := range q.sessions {
		snapshot.Sessions[id] = snapshotSessionRow{
			RequestID: session.requestID,
			From:      session.from,
			To:        session.to,
			Submitted: session.submitted,
			ExpiresAt: session.expiresAt,
			OpenedAt:  session.openedAt,
			Revision:  session.revision,
		}
	}
	for key, requestID := range q.pairIndex {
		snapshot.PairIndex = append(snapshot.PairIndex, snapshotPairEntry{
			Left:      key.left,
			Right:     key.right,
			RequestID: requestID,
		})
	}
	for player, requestID := range q.playerIndex {
		snapshot.PlayerIndex[player] = requestID
	}
	for expiresAt, ids := range q.expiryBuckets {
		snapshot.ExpiryBuckets[expiresAt] = append([]string(nil), ids...)
	}
	for note := range q.notes {
		line := q.notes[note]
		snapshot.Notes = append(snapshot.Notes, snapshotNoteRow{
			Revision: line.revision,
			Kind:     line.kind,
			Request:  line.request,
			From:     line.from,
			To:       line.to,
			Live:     line.live,
		})
	}

	var payload bytes.Buffer
	if err := gob.NewEncoder(&payload).Encode(&snapshot); err != nil {
		return nil, fmt.Errorf("%w: encode snapshot: %v", ErrBadSnapshot, err)
	}

	output := make([]byte, 0, len(snapshotMagic)+1+4+payload.Len()+4)
	output = append(output, snapshotMagic...)
	output = append(output, snapshotVersion)
	var lengthBytes [4]byte
	binary.BigEndian.PutUint32(lengthBytes[:], uint32(payload.Len()))
	output = append(output, lengthBytes[:]...)
	output = append(output, payload.Bytes()...)

	var checksumBytes [4]byte
	binary.BigEndian.PutUint32(checksumBytes[:], crc32.ChecksumIEEE(output))
	output = append(output, checksumBytes[:]...)
	return output, nil
}

// Restore replaces the whole queue with one exported earlier.
func (q *TradeQueue) Restore(data []byte) error {
	q.mu.Lock()
	defer q.mu.Unlock()

	headerSize := len(snapshotMagic) + 1 + 4
	if len(data) < headerSize+4 || string(data[:len(snapshotMagic)]) != snapshotMagic {
		return ErrBadSnapshot
	}
	position := len(snapshotMagic)
	if data[position] != snapshotVersion {
		return ErrBadSnapshot
	}
	position++
	payloadLength := int(binary.BigEndian.Uint32(data[position : position+4]))
	position += 4
	checksumPosition := position + payloadLength
	if payloadLength < 0 || checksumPosition+4 != len(data) {
		return ErrBadSnapshot
	}
	expectedChecksum := binary.BigEndian.Uint32(data[checksumPosition:])
	if crc32.ChecksumIEEE(data[:checksumPosition]) != expectedChecksum {
		return ErrBadSnapshot
	}

	var snapshot tradeSnapshot
	if err := gob.NewDecoder(bytes.NewReader(data[position:checksumPosition])).Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}

	candidate := restoredQueueFromSnapshot(q.cfg, &snapshot)
	if err := candidate.validateLocked(); err != nil {
		return ErrBadSnapshot
	}

	q.generation = candidate.generation
	q.now = candidate.now
	q.requests = candidate.requests
	q.order = candidate.order
	q.sessions = candidate.sessions
	q.pairIndex = candidate.pairIndex
	q.playerIndex = candidate.playerIndex
	q.expiryBuckets = candidate.expiryBuckets
	q.expiryTimes = candidate.expiryTimes
	q.notes = candidate.notes
	q.segments = candidate.segments
	q.lastFold = candidate.lastFold
	q.stats = candidate.stats
	q.stats.Restores++
	return nil
}

func restoredQueueFromSnapshot(cfg TradeConfig, snapshot *tradeSnapshot) *TradeQueue {
	q := &TradeQueue{
		cfg:           cfg,
		generation:    snapshot.Generation,
		now:           snapshot.Now,
		requests:      make(map[string]*requestRow, len(snapshot.Requests)),
		order:         append([]string(nil), snapshot.Order...),
		sessions:      make(map[string]*sessionRow, len(snapshot.Sessions)),
		pairIndex:     make(map[pairKey]string, len(snapshot.PairIndex)),
		playerIndex:   make(map[string]string, len(snapshot.PlayerIndex)),
		expiryBuckets: make(map[int64][]string, len(snapshot.ExpiryBuckets)),
		expiryTimes:   make(expiryHeap, 0, len(snapshot.ExpiryBuckets)),
		notes:         make([]queueNote, 0, len(snapshot.Notes)),
		segments:      snapshot.Segments,
		lastFold:      snapshot.LastCompaction,
		stats:         snapshot.Stats,
	}

	for id, row := range snapshot.Requests {
		q.requests[id] = &requestRow{
			id:         row.ID,
			from:       row.From,
			to:         row.To,
			submitted:  row.Submitted,
			expiresAt:  row.ExpiresAt,
			status:     row.Status,
			revision:   row.Revision,
			queueIndex: row.QueueIndex,
		}
	}
	for id, session := range snapshot.Sessions {
		q.sessions[id] = &sessionRow{
			requestID: session.RequestID,
			from:      session.From,
			to:        session.To,
			submitted: session.Submitted,
			expiresAt: session.ExpiresAt,
			openedAt:  session.OpenedAt,
			revision:  session.Revision,
		}
	}
	for _, entry := range snapshot.PairIndex {
		q.pairIndex[pairKey{left: entry.Left, right: entry.Right}] = entry.RequestID
	}
	for player, requestID := range snapshot.PlayerIndex {
		q.playerIndex[player] = requestID
	}
	for expiresAt, ids := range snapshot.ExpiryBuckets {
		q.expiryBuckets[expiresAt] = append([]string(nil), ids...)
		heap.Push(&q.expiryTimes, expiresAt)
	}
	for _, note := range snapshot.Notes {
		q.notes = append(q.notes, queueNote{
			revision: note.Revision,
			kind:     note.Kind,
			request:  note.Request,
			from:     note.From,
			to:       note.To,
			live:     note.Live,
		})
	}
	return q
}
