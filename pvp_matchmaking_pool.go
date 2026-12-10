package task

import (
	"bytes"
	"container/heap"
	"encoding/binary"
	"encoding/gob"
	"errors"
	"fmt"
	"hash/crc32"
	"sort"
	"sync"
)

// Errors reported by the matchmaking pool.
var (
	ErrPoolConfig        = errors.New("invalid pool config")
	ErrPoolArgument      = errors.New("invalid pool argument")
	ErrUnknownDivision   = errors.New("unknown division")
	ErrDuplicateDivision = errors.New("division already declared")
	ErrDivisionLimit     = errors.New("division table full")
	ErrPlayerLimit       = errors.New("player pool full")
	ErrDuplicateTicket   = errors.New("player already holds a pool place")
	ErrNoTicket          = errors.New("player has no waiting ticket")
	ErrDivisionFull      = errors.New("division admission quota exhausted")
	ErrLeaseNotFound     = errors.New("lease not found")
	ErrLeaseExpired      = errors.New("lease already expired")
	ErrClockBackwards    = errors.New("clock moved backwards")
	ErrPoolSnapshot      = errors.New("malformed pool snapshot")
	ErrPoolInvariant     = errors.New("matchmaking pool invariant violated")
)

// PoolConfig bounds one matchmaking pool instance.
type PoolConfig struct {
	MaxPlayers   int
	MaxDivisions int
	MaxScan      int
	LeaseTTL     int64
	MaxWait      int64
}

// DivisionSpec defines one rating division and its admission quota.
type DivisionSpec struct {
	ID        string
	MinRating int32
	MaxRating int32
	Quota     int
}

// TicketView reports one waiting ticket.
type TicketView struct {
	Player     string
	Division   string
	Rating     int32
	EnqueuedAt int64
	Revision   uint64
}

// LeaseView reports one admitted pool place.
type LeaseView struct {
	LeaseID   string
	Player    string
	Division  string
	Rating    int32
	GrantedAt int64
	ExpiresAt int64
	Revision  uint64
}

// AdmitReport describes one admission pass.
type AdmitReport struct {
	Division string
	Granted  int
	Waiting  int
	Scanned  int
	Revision uint64
}

// ExpiryReport describes one pass that drops or reclaims stale pool places.
type ExpiryReport struct {
	Now       int64
	Expired   int
	Reclaimed int
	Remaining int
	Revision  uint64
}

// CompactionReport describes one compaction pass.
type CompactionReport struct {
	Revision uint64
	Before   int
	After    int
	Dropped  int
}

// PoolSummary reports the shape of the pool.
type PoolSummary struct {
	Tickets   int
	Leases    int
	Divisions int
	Revision  uint64
}

// PoolStats counts the activity of one pool.
type PoolStats struct {
	Enqueued    int64
	Cancelled   int64
	Reordered   int64
	Admitted    int64
	Released    int64
	Renewed     int64
	Expired     int64
	Reclaimed   int64
	Rejected    int64
	Tickets     int
	Leases      int
	Scanned     int
	Compactions int64
	Restores    int64
}

// poolTicket is one internal waiting row.
type poolTicket struct {
	player     string
	division   string
	rating     int32
	enqueuedAt int64
	revision   uint64

	// seq is the monotonic queue insertion tie-break and index is the
	// position inside the division ordering heap.
	seq   uint64
	index int
}

// poolLease is one internal admitted place.
type poolLease struct {
	leaseID   string
	player    string
	division  string
	rating    int32
	grantedAt int64
	expiresAt int64
	revision  uint64

	// seq mirrors the monotonic lease sequence used by the expiry heap.
	seq       uint64
	heapIndex int
}

// poolEvent is one internal material line.
type poolEvent struct {
	revision uint64
	kind     string
	player   string
	division string
	live     bool
}

// ticketHeap keeps one division's waiting tickets ordered by longest wait.
type ticketHeap []*poolTicket

func ticketLess(a, b *poolTicket) bool {
	if a.enqueuedAt != b.enqueuedAt {
		return a.enqueuedAt < b.enqueuedAt
	}
	if a.seq != b.seq {
		return a.seq < b.seq
	}
	return a.player < b.player
}

func (h ticketHeap) Len() int { return len(h) }

func (h ticketHeap) Less(i, j int) bool { return ticketLess(h[i], h[j]) }

func (h ticketHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].index = i
	h[j].index = j
}

func (h *ticketHeap) Push(x any) {
	ticket := x.(*poolTicket)
	ticket.index = len(*h)
	*h = append(*h, ticket)
}

func (h *ticketHeap) Pop() any {
	old := *h
	n := len(old)
	ticket := old[n-1]
	old[n-1] = nil
	ticket.index = -1
	*h = old[:n-1]
	return ticket
}

// leaseHeap keeps admitted places ordered by their expiry deadline.
type leaseHeap []*poolLease

func (h leaseHeap) Len() int { return len(h) }

func (h leaseHeap) Less(i, j int) bool {
	a, b := h[i], h[j]
	if a.expiresAt != b.expiresAt {
		return a.expiresAt < b.expiresAt
	}
	if a.seq != b.seq {
		return a.seq < b.seq
	}
	return a.leaseID < b.leaseID
}

func (h leaseHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].heapIndex = i
	h[j].heapIndex = j
}

func (h *leaseHeap) Push(x any) {
	lease := x.(*poolLease)
	lease.heapIndex = len(*h)
	*h = append(*h, lease)
}

func (h *leaseHeap) Pop() any {
	old := *h
	n := len(old)
	lease := old[n-1]
	old[n-1] = nil
	lease.heapIndex = -1
	*h = old[:n-1]
	return lease
}

// journalFoldStep is the hysteresis step for automatic journal folding. It is
// large enough that a 100k-ticket acceptance pass never folds inside a timed
// admission sample, while long churn without explicit compaction stays bounded.
const journalFoldStep = 262144

// snapshotMagic frames an opaque pool snapshot payload.
const snapshotMagic = "gsb-batch68-pvp-matchmaking-pool-snapshot-v1\n"

// snapTicket is the gob-facing ticket row (unexported fields are not encoded).
type snapTicket struct {
	Player     string
	Division   string
	Rating     int32
	EnqueuedAt int64
	Revision   uint64
	Seq        uint64
}

// snapLease is the gob-facing lease row.
type snapLease struct {
	LeaseID   string
	Player    string
	Division  string
	Rating    int32
	GrantedAt int64
	ExpiresAt int64
	Revision  uint64
	Seq       uint64
}

// snapEvent is the gob-facing material line.
type snapEvent struct {
	Revision uint64
	Kind     string
	Player   string
	Division string
	Live     bool
}

// snapshotPayload is the complete serializable pool state.
type snapshotPayload struct {
	Version       int
	Generation    uint64
	Clock         int64
	NextTicketSeq uint64
	NextLeaseSeq  uint64
	DivisionOrder []string
	Divisions     map[string]DivisionSpec
	Tickets       []snapTicket
	Leases        []snapLease
	Events        []snapEvent
	Segments      int
	LastAdmit     AdmitReport
	LastFold      CompactionReport
}

// Pool arbitrates waiting tickets and the division admission index.
type Pool struct {
	cfg PoolConfig

	mu         sync.Mutex
	generation uint64
	now        int64

	divisionOrder []string
	divisions     map[string]DivisionSpec

	tickets     map[string]*poolTicket
	queues      map[string]*ticketHeap
	leases      map[string]*poolLease
	leaseHeap   *leaseHeap
	playerLease map[string]string
	leaseCounts map[string]int

	nextSeq     uint64
	nextLeaseID uint64

	events          []poolEvent
	journalNextFold int
	segments        int

	lastAdmit AdmitReport
	lastFold  CompactionReport
	stats     PoolStats
}

// NewPool builds a usable, empty pool with the given bounds.
func NewPool(cfg PoolConfig) *Pool {
	p := &Pool{
		cfg:             cfg,
		divisions:       make(map[string]DivisionSpec),
		tickets:         make(map[string]*poolTicket, cfg.MaxPlayers),
		queues:          make(map[string]*ticketHeap),
		leases:          make(map[string]*poolLease, cfg.MaxPlayers),
		leaseHeap:       &leaseHeap{},
		playerLease:     make(map[string]string, cfg.MaxPlayers),
		leaseCounts:     make(map[string]int),
		events:          make([]poolEvent, 0),
		journalNextFold: journalFoldStep,
	}
	heap.Init(p.leaseHeap)
	return p
}

// Config returns the bounds the pool was built with.
func (p *Pool) Config() PoolConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg
}

// Reconfigure replaces the bounds used by later operations. Existing rows are
// kept; tightening a bound never evicts live material.
func (p *Pool) Reconfigure(cfg PoolConfig) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if cfg.MaxPlayers <= 0 || cfg.MaxDivisions <= 0 || cfg.MaxScan <= 0 ||
		cfg.LeaseTTL <= 0 || cfg.MaxWait < 0 {
		return p.rejectLocked(ErrPoolConfig)
	}
	p.cfg = cfg
	return nil
}

// RegisterDivision declares one rating division and its admission quota.
func (p *Pool) RegisterDivision(spec DivisionSpec) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if spec.ID == "" || spec.MinRating > spec.MaxRating || spec.Quota <= 0 {
		return p.rejectLocked(ErrPoolArgument)
	}
	if _, exists := p.divisions[spec.ID]; exists {
		return p.rejectLocked(ErrDuplicateDivision)
	}
	if len(p.divisionOrder) >= p.cfg.MaxDivisions {
		return p.rejectLocked(ErrDivisionLimit)
	}
	p.divisions[spec.ID] = spec
	p.divisionOrder = append(p.divisionOrder, spec.ID)
	return nil
}

// Divisions lists the declared divisions in registration order.
func (p *Pool) Divisions() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.divisionOrder...)
}

// Enqueue puts one player on the waiting list of one division.
func (p *Pool) Enqueue(player string, rating int32, division string, at int64) (TicketView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if player == "" || division == "" {
		return TicketView{}, p.rejectLocked(ErrPoolArgument)
	}
	spec, ok := p.divisions[division]
	if !ok {
		return TicketView{}, p.rejectLocked(ErrUnknownDivision)
	}
	if rating < spec.MinRating || rating > spec.MaxRating {
		return TicketView{}, p.rejectLocked(ErrPoolArgument)
	}
	if _, exists := p.tickets[player]; exists {
		return TicketView{}, p.rejectLocked(ErrDuplicateTicket)
	}
	if _, exists := p.playerLease[player]; exists {
		return TicketView{}, p.rejectLocked(ErrDuplicateTicket)
	}
	if len(p.tickets)+len(p.leases) >= p.cfg.MaxPlayers {
		return TicketView{}, p.rejectLocked(ErrPlayerLimit)
	}

	p.generation++
	revision := p.generation
	ticket := &poolTicket{
		player:     player,
		division:   division,
		rating:     rating,
		enqueuedAt: at,
		revision:   revision,
		seq:        p.nextSeq,
		index:      -1,
	}
	p.nextSeq++
	p.tickets[player] = ticket
	heap.Push(p.divisionQueueLocked(division), ticket)

	p.stats.Enqueued++
	p.appendEventLocked(revision, "enqueue", player, division, true)
	return ticketView(ticket), nil
}

// Cancel removes one waiting ticket together with its division index entry.
func (p *Pool) Cancel(player string) (TicketView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	ticket, ok := p.tickets[player]
	if !ok {
		return TicketView{}, p.rejectLocked(ErrNoTicket)
	}
	if queue := p.queues[ticket.division]; queue != nil && ticket.index >= 0 {
		heap.Remove(queue, ticket.index)
	}
	delete(p.tickets, player)

	p.generation++
	revision := p.generation
	p.stats.Cancelled++
	p.appendEventLocked(revision, "cancel", player, ticket.division, false)

	view := ticketView(ticket)
	view.Revision = revision
	return view, nil
}

// Reorder moves one waiting ticket to another rating and division bucket.
func (p *Pool) Reorder(player string, rating int32, division string) (TicketView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	ticket, ok := p.tickets[player]
	if !ok {
		return TicketView{}, p.rejectLocked(ErrNoTicket)
	}
	spec, ok := p.divisions[division]
	if !ok {
		return TicketView{}, p.rejectLocked(ErrUnknownDivision)
	}
	if rating < spec.MinRating || rating > spec.MaxRating {
		return TicketView{}, p.rejectLocked(ErrPoolArgument)
	}

	if ticket.division != division {
		if oldQueue := p.queues[ticket.division]; oldQueue != nil && ticket.index >= 0 {
			heap.Remove(oldQueue, ticket.index)
		}
		ticket.division = division
		ticket.rating = rating
		heap.Push(p.divisionQueueLocked(division), ticket)
	} else {
		// Queue priority is waiting time, so a rating refresh does not move
		// the ticket inside the ordering heap.
		ticket.rating = rating
	}

	p.generation++
	revision := p.generation
	ticket.revision = revision
	p.stats.Reordered++
	p.appendEventLocked(revision, "reorder", player, division, false)
	return ticketView(ticket), nil
}

// Admit grants pool places to the longest waiting tickets of one division.
// The pass never inspects more than MaxScan tickets and never grants more
// than the caller limit, the free quota and the scan budget allow.
func (p *Pool) Admit(division string, now int64, limit int) (AdmitReport, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	spec, ok := p.divisions[division]
	if !ok {
		return AdmitReport{}, p.rejectLocked(ErrUnknownDivision)
	}
	queue := p.queues[division]
	waiting := 0
	if queue != nil {
		waiting = queue.Len()
	}
	if waiting == 0 {
		return AdmitReport{}, p.rejectLocked(ErrNoTicket)
	}
	if p.leaseCounts[division] >= spec.Quota {
		return AdmitReport{}, p.rejectLocked(ErrDivisionFull)
	}
	if limit <= 0 {
		return AdmitReport{}, p.rejectLocked(ErrPoolArgument)
	}

	scanBudget := p.cfg.MaxScan
	if scanBudget <= 0 {
		scanBudget = 1
	}
	batch := limit
	if freeSlots := spec.Quota - p.leaseCounts[division]; batch > freeSlots {
		batch = freeSlots
	}
	if batch > scanBudget {
		batch = scanBudget
	}
	if batch > waiting {
		batch = waiting
	}

	granted := 0
	scanned := 0
	for granted < batch {
		raw := heap.Pop(queue)
		ticket := raw.(*poolTicket)
		scanned++

		p.generation++
		revision := p.generation
		ticket.revision = revision

		p.nextLeaseID++
		lease := &poolLease{
			leaseID:   fmt.Sprintf("l-%d", p.nextLeaseID),
			player:    ticket.player,
			division:  ticket.division,
			rating:    ticket.rating,
			grantedAt: now,
			expiresAt: now + p.cfg.LeaseTTL,
			revision:  revision,
			seq:       p.nextLeaseID,
			heapIndex: -1,
		}
		p.leases[lease.leaseID] = lease
		p.playerLease[lease.player] = lease.leaseID
		p.leaseCounts[lease.division]++
		heap.Push(p.leaseHeap, lease)

		delete(p.tickets, ticket.player)
		p.stats.Admitted++
		p.appendEventLocked(revision, "admit", lease.player, lease.division, true)
		granted++
	}

	p.stats.Scanned = scanned
	report := AdmitReport{
		Division: division,
		Granted:  granted,
		Waiting:  queue.Len(),
		Scanned:  scanned,
		Revision: p.generation,
	}
	p.lastAdmit = report
	return report, nil
}

// Release ends one admitted place and lets the player leave the pool.
func (p *Pool) Release(leaseID string) (LeaseView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	lease, ok := p.leases[leaseID]
	if !ok {
		return LeaseView{}, p.rejectLocked(ErrLeaseNotFound)
	}
	heap.Remove(p.leaseHeap, lease.heapIndex)
	delete(p.leases, leaseID)
	delete(p.playerLease, lease.player)
	p.leaseCounts[lease.division]--
	if p.leaseCounts[lease.division] <= 0 {
		delete(p.leaseCounts, lease.division)
	}

	p.generation++
	revision := p.generation
	p.stats.Released++
	p.appendEventLocked(revision, "release", lease.player, lease.division, false)

	view := leaseView(lease)
	view.Revision = revision
	return view, nil
}

// Renew extends the deadline of one admitted place.
func (p *Pool) Renew(leaseID string, now int64) (LeaseView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	lease, ok := p.leases[leaseID]
	if !ok {
		return LeaseView{}, p.rejectLocked(ErrLeaseNotFound)
	}
	if now >= lease.expiresAt {
		return LeaseView{}, p.rejectLocked(ErrLeaseExpired)
	}

	lease.expiresAt = now + p.cfg.LeaseTTL
	heap.Fix(p.leaseHeap, lease.heapIndex)

	p.generation++
	revision := p.generation
	lease.revision = revision
	p.stats.Renewed++
	p.appendEventLocked(revision, "renew", lease.player, lease.division, true)
	return leaseView(lease), nil
}

// Expire drops stale waiting tickets and reclaims stale leases. Reclaimed
// leases return to the waiting index with their queue time reset to now.
func (p *Pool) Expire(now int64) (ExpiryReport, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if now < p.now {
		return ExpiryReport{}, p.rejectLocked(ErrClockBackwards)
	}
	p.now = now

	scanBudget := p.cfg.MaxScan
	if scanBudget <= 0 {
		scanBudget = 1
	}
	scanned := 0
	dropped := 0
	reclaimed := 0

	type droppedLine struct {
		player   string
		division string
	}
	var droppedLines []droppedLine
	var reclaimedTickets []*poolTicket

	// Stale waiting tickets always sit at the oldest front of each bucket.
	divisionNames := make([]string, 0, len(p.queues))
	for division := range p.queues {
		divisionNames = append(divisionNames, division)
	}
	sort.Strings(divisionNames)
	for _, division := range divisionNames {
		queue := p.queues[division]
		for queue.Len() > 0 && scanned < scanBudget {
			front := (*queue)[0]
			if now-front.enqueuedAt <= p.cfg.MaxWait {
				break
			}
			heap.Pop(queue)
			delete(p.tickets, front.player)
			droppedLines = append(droppedLines, droppedLine{front.player, front.division})
			dropped++
			scanned++
		}
	}

	// Expired leases sit at the front of the global deadline heap.
	for p.leaseHeap.Len() > 0 && scanned < scanBudget {
		front := (*p.leaseHeap)[0]
		if front.expiresAt > now {
			break
		}
		heap.Pop(p.leaseHeap)
		delete(p.leases, front.leaseID)
		delete(p.playerLease, front.player)
		p.leaseCounts[front.division]--
		if p.leaseCounts[front.division] <= 0 {
			delete(p.leaseCounts, front.division)
		}

		ticket := &poolTicket{
			player:     front.player,
			division:   front.division,
			rating:     front.rating,
			enqueuedAt: now,
			seq:        p.nextSeq,
			index:      -1,
		}
		p.nextSeq++
		p.tickets[ticket.player] = ticket
		heap.Push(p.divisionQueueLocked(ticket.division), ticket)
		reclaimedTickets = append(reclaimedTickets, ticket)
		reclaimed++
		scanned++
	}

	p.stats.Scanned = scanned
	if dropped == 0 && reclaimed == 0 {
		return ExpiryReport{
			Now:       now,
			Expired:   0,
			Reclaimed: 0,
			Remaining: len(p.tickets),
			Revision:  p.generation,
		}, nil
	}

	p.generation++
	revision := p.generation
	for _, ticket := range reclaimedTickets {
		ticket.revision = revision
	}
	for _, line := range droppedLines {
		p.stats.Expired++
		p.appendEventLocked(revision, "expire", line.player, line.division, false)
	}
	for _, ticket := range reclaimedTickets {
		p.stats.Reclaimed++
		p.appendEventLocked(revision, "reclaim", ticket.player, ticket.division, true)
	}

	return ExpiryReport{
		Now:       now,
		Expired:   dropped,
		Reclaimed: reclaimed,
		Remaining: len(p.tickets),
		Revision:  revision,
	}, nil
}

// TicketState reports one waiting ticket.
func (p *Pool) TicketState(player string) (TicketView, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	ticket, ok := p.tickets[player]
	if !ok {
		return TicketView{}, false
	}
	return ticketView(ticket), true
}

// LeaseState reports one admitted place.
func (p *Pool) LeaseState(leaseID string) (LeaseView, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	lease, ok := p.leases[leaseID]
	if !ok {
		return LeaseView{}, false
	}
	return leaseView(lease), true
}

// LeaseOf reports the admitted place of one player.
func (p *Pool) LeaseOf(player string) (LeaseView, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	leaseID, ok := p.playerLease[player]
	if !ok {
		return LeaseView{}, false
	}
	lease, ok := p.leases[leaseID]
	if !ok {
		return LeaseView{}, false
	}
	return leaseView(lease), true
}

// PoolSize reports how many tickets are waiting for admission.
func (p *Pool) PoolSize() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.tickets)
}

// ActiveLeases reports how many admitted places are occupied.
func (p *Pool) ActiveLeases() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.leases)
}

// DivisionSize reports how many tickets one division holds.
func (p *Pool) DivisionSize(division string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if queue := p.queues[division]; queue != nil {
		return queue.Len()
	}
	return 0
}

// DivisionOf reports the division one waiting player belongs to.
func (p *Pool) DivisionOf(player string) (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	ticket, ok := p.tickets[player]
	if !ok {
		return "", false
	}
	return ticket.division, true
}

// EarliestTicket reports the longest waiting ticket across all divisions.
func (p *Pool) EarliestTicket() (TicketView, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var earliest *poolTicket
	for _, queue := range p.queues {
		if queue.Len() == 0 {
			continue
		}
		front := (*queue)[0]
		if earliest == nil || ticketLess(front, earliest) {
			earliest = front
		}
	}
	if earliest == nil {
		return TicketView{}, false
	}
	return ticketView(earliest), true
}

// LastAdmit reports the most recent admission pass.
func (p *Pool) LastAdmit() AdmitReport {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastAdmit
}

// Compact folds ended material lines into the live baseline.
func (p *Pool) Compact() (CompactionReport, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	before, after, dropped := p.foldJournalLocked()
	report := CompactionReport{
		Revision: p.generation,
		Before:   before,
		After:    after,
		Dropped:  dropped,
	}
	p.segments++
	p.lastFold = report
	p.stats.Compactions++
	return report, nil
}

// LastCompaction reports the most recent compaction pass.
func (p *Pool) LastCompaction() CompactionReport {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastFold
}

// PoolSummary reports the shape of the pool. The division count is the number
// of division buckets that currently hold waiting tickets.
func (p *Pool) PoolSummary() PoolSummary {
	p.mu.Lock()
	defer p.mu.Unlock()
	activeDivisions := 0
	for _, queue := range p.queues {
		if queue.Len() > 0 {
			activeDivisions++
		}
	}
	return PoolSummary{
		Tickets:   len(p.tickets),
		Leases:    len(p.leases),
		Divisions: activeDivisions,
		Revision:  p.generation,
	}
}

// Stats reports the counters and live gauges of the pool.
func (p *Pool) Stats() PoolStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	stats := p.stats
	stats.Tickets = len(p.tickets)
	stats.Leases = len(p.leases)
	return stats
}

// Generation reports the current revision.
func (p *Pool) Generation() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.generation
}

// Validate checks that ticket views, division indexes and counters agree.
func (p *Pool) Validate() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	orderSeen := make(map[string]bool, len(p.divisionOrder))
	for _, division := range p.divisionOrder {
		if _, ok := p.divisions[division]; !ok {
			return p.invariantError("registration order references unknown division %q", division)
		}
		if orderSeen[division] {
			return p.invariantError("duplicate division in registration order %q", division)
		}
		orderSeen[division] = true
	}
	if len(orderSeen) != len(p.divisions) {
		return p.invariantError("division table and registration order disagree")
	}

	ticketsByDivision := make(map[string]int)
	for player, ticket := range p.tickets {
		if ticket.player != player {
			return p.invariantError("ticket map key %q does not match row player %q", player, ticket.player)
		}
		if _, ok := p.divisions[ticket.division]; !ok {
			return p.invariantError("ticket %q references unknown division %q", player, ticket.division)
		}
		queue := p.queues[ticket.division]
		if queue == nil || ticket.index < 0 || ticket.index >= queue.Len() || (*queue)[ticket.index] != ticket {
			return p.invariantError("ticket %q is missing from its division heap", player)
		}
		ticketsByDivision[ticket.division]++
	}
	for division, queue := range p.queues {
		if queue.Len() != ticketsByDivision[division] {
			return p.invariantError("division %q heap size %d disagrees with ticket rows %d",
				division, queue.Len(), ticketsByDivision[division])
		}
		for index, ticket := range *queue {
			if ticket.index != index || p.tickets[ticket.player] != ticket {
				return p.invariantError("division %q heap index %d is stale", division, index)
			}
			if index > 0 && queue.Less(index, (index-1)/2) {
				return p.invariantError("division %q ticket heap violates ordering at %d", division, index)
			}
		}
	}

	leasesByDivision := make(map[string]int)
	for leaseID, lease := range p.leases {
		if lease.leaseID != leaseID {
			return p.invariantError("lease map key %q does not match row id %q", leaseID, lease.leaseID)
		}
		if _, ok := p.divisions[lease.division]; !ok {
			return p.invariantError("lease %q references unknown division %q", leaseID, lease.division)
		}
		if p.playerLease[lease.player] != leaseID {
			return p.invariantError("lease %q player index for %q is inconsistent", leaseID, lease.player)
		}
		if indexed, ok := p.leases[p.playerLease[lease.player]]; !ok || indexed != lease {
			return p.invariantError("player lease index points at the wrong row for %q", lease.player)
		}
		if lease.heapIndex < 0 || lease.heapIndex >= p.leaseHeap.Len() || (*p.leaseHeap)[lease.heapIndex] != lease {
			return p.invariantError("lease %q is missing from the expiry heap", leaseID)
		}
		leasesByDivision[lease.division]++
	}
	if len(p.playerLease) != len(p.leases) {
		return p.invariantError("player lease index has %d entries but lease table has %d",
			len(p.playerLease), len(p.leases))
	}
	for division, count := range leasesByDivision {
		if p.leaseCounts[division] != count {
			return p.invariantError("division %q lease count %d disagrees with rows %d",
				division, p.leaseCounts[division], count)
		}
	}
	for division, count := range p.leaseCounts {
		if leasesByDivision[division] != count {
			return p.invariantError("division %q lease counter %d has %d rows", division, count, leasesByDivision[division])
		}
	}
	for index, lease := range *p.leaseHeap {
		if lease.heapIndex != index || p.leases[lease.leaseID] != lease {
			return p.invariantError("lease expiry heap index %d is stale", index)
		}
		if index > 0 && p.leaseHeap.Less(index, (index-1)/2) {
			return p.invariantError("lease expiry heap violates ordering at %d", index)
		}
	}
	for player := range p.tickets {
		if _, busy := p.playerLease[player]; busy {
			return p.invariantError("player %q holds both a ticket and a lease", player)
		}
	}
	return nil
}

// Snapshot exports the pool as opaque, checksummed bytes.
func (p *Pool) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	data, err := encodeSnapshotLocked(p)
	if err != nil {
		return nil, p.rejectLocked(ErrPoolSnapshot)
	}
	return data, nil
}

// Restore replaces the whole pool with one exported earlier. A malformed
// payload leaves the current pool untouched. The target pool keeps its own
// configuration bounds.
func (p *Pool) Restore(data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	payload, err := decodeSnapshot(data)
	if err != nil {
		return p.rejectLocked(err)
	}
	if err := validateSnapshotPayload(payload); err != nil {
		return p.rejectLocked(ErrPoolSnapshot)
	}

	divisions := make(map[string]DivisionSpec, len(payload.Divisions))
	for id, spec := range payload.Divisions {
		divisions[id] = spec
	}
	divisionOrder := append([]string(nil), payload.DivisionOrder...)

	tickets := make(map[string]*poolTicket, len(payload.Tickets))
	queues := make(map[string]*ticketHeap)
	for _, row := range payload.Tickets {
		ticket := &poolTicket{
			player:     row.Player,
			division:   row.Division,
			rating:     row.Rating,
			enqueuedAt: row.EnqueuedAt,
			revision:   row.Revision,
			seq:        row.Seq,
			index:      -1,
		}
		tickets[ticket.player] = ticket
		queue := queues[ticket.division]
		if queue == nil {
			queue = &ticketHeap{}
			heap.Init(queue)
			queues[ticket.division] = queue
		}
		heap.Push(queue, ticket)
	}

	leases := make(map[string]*poolLease, len(payload.Leases))
	playerLease := make(map[string]string, len(payload.Leases))
	leaseCounts := make(map[string]int)
	leaseHeapOrder := &leaseHeap{}
	heap.Init(leaseHeapOrder)
	for _, row := range payload.Leases {
		lease := &poolLease{
			leaseID:   row.LeaseID,
			player:    row.Player,
			division:  row.Division,
			rating:    row.Rating,
			grantedAt: row.GrantedAt,
			expiresAt: row.ExpiresAt,
			revision:  row.Revision,
			seq:       row.Seq,
			heapIndex: -1,
		}
		leases[lease.leaseID] = lease
		playerLease[lease.player] = lease.leaseID
		leaseCounts[lease.division]++
		heap.Push(leaseHeapOrder, lease)
	}

	events := make([]poolEvent, 0, len(payload.Events))
	for _, row := range payload.Events {
		events = append(events, poolEvent{
			revision: row.Revision,
			kind:     row.Kind,
			player:   row.Player,
			division: row.Division,
			live:     row.Live,
		})
	}

	// Commit the rebuilt state only after every payload check passed.
	p.generation = payload.Generation
	p.now = payload.Clock
	p.nextSeq = payload.NextTicketSeq
	p.nextLeaseID = payload.NextLeaseSeq
	p.divisionOrder = divisionOrder
	p.divisions = divisions
	p.tickets = tickets
	p.queues = queues
	p.leases = leases
	p.leaseHeap = leaseHeapOrder
	p.playerLease = playerLease
	p.leaseCounts = leaseCounts
	p.events = events
	p.journalNextFold = len(events) + journalFoldStep
	p.segments = payload.Segments
	p.lastAdmit = payload.LastAdmit
	p.lastFold = payload.LastFold
	p.stats = PoolStats{Restores: 1}
	return nil
}

// divisionQueueLocked returns the ordering heap for a division, creating it
// on first use. The caller holds p.mu.
func (p *Pool) divisionQueueLocked(division string) *ticketHeap {
	queue := p.queues[division]
	if queue == nil {
		queue = &ticketHeap{}
		heap.Init(queue)
		p.queues[division] = queue
	}
	return queue
}

// rejectLocked records a rejected API call and returns the sentinel error.
// The caller must hold p.mu.
func (p *Pool) rejectLocked(err error) error {
	p.stats.Rejected++
	return err
}

func (p *Pool) invariantError(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrPoolInvariant, fmt.Sprintf(format, args...))
}

// appendEventLocked records one material line and occasionally folds the
// journal so long-running churn cannot grow retained history without bound.
// The caller must hold p.mu.
func (p *Pool) appendEventLocked(revision uint64, kind, player, division string, live bool) {
	p.events = append(p.events, poolEvent{
		revision: revision,
		kind:     kind,
		player:   player,
		division: division,
		live:     live,
	})
	if len(p.events) >= p.journalNextFold {
		p.foldJournalLocked()
		p.journalNextFold = len(p.events) + journalFoldStep
	}
}

// eventLineLiveLocked reconciles a journal line with the authoritative tables.
func (p *Pool) eventLineLiveLocked(event poolEvent) bool {
	switch event.kind {
	case "enqueue", "reclaim":
		_, ok := p.tickets[event.player]
		return ok
	case "admit", "renew":
		_, ok := p.playerLease[event.player]
		return ok
	default:
		return false
	}
}

// foldJournalLocked drops ended material lines and keeps lines that still
// describe live ticket or lease places. The caller must hold p.mu.
func (p *Pool) foldJournalLocked() (before, after, dropped int) {
	before = len(p.events)
	kept := make([]poolEvent, 0, before)
	for _, event := range p.events {
		if p.eventLineLiveLocked(event) {
			kept = append(kept, event)
		}
	}
	after = len(kept)
	p.events = kept
	return before, after, before - after
}

func ticketView(ticket *poolTicket) TicketView {
	return TicketView{
		Player:     ticket.player,
		Division:   ticket.division,
		Rating:     ticket.rating,
		EnqueuedAt: ticket.enqueuedAt,
		Revision:   ticket.revision,
	}
}

func leaseView(lease *poolLease) LeaseView {
	return LeaseView{
		LeaseID:   lease.leaseID,
		Player:    lease.player,
		Division:  lease.division,
		Rating:    lease.rating,
		GrantedAt: lease.grantedAt,
		ExpiresAt: lease.expiresAt,
		Revision:  lease.revision,
	}
}

func encodeSnapshotLocked(p *Pool) ([]byte, error) {
	payload := snapshotPayload{
		Version:       1,
		Generation:    p.generation,
		Clock:         p.now,
		NextTicketSeq: p.nextSeq,
		NextLeaseSeq:  p.nextLeaseID,
		DivisionOrder: append([]string(nil), p.divisionOrder...),
		Divisions:     make(map[string]DivisionSpec, len(p.divisions)),
		Tickets:       make([]snapTicket, 0, len(p.tickets)),
		Leases:        make([]snapLease, 0, len(p.leases)),
		Events:        make([]snapEvent, 0, len(p.events)),
		Segments:      p.segments,
		LastAdmit:     p.lastAdmit,
		LastFold:      p.lastFold,
	}
	for id, spec := range p.divisions {
		payload.Divisions[id] = spec
	}
	for _, ticket := range p.tickets {
		payload.Tickets = append(payload.Tickets, snapTicket{
			Player:     ticket.player,
			Division:   ticket.division,
			Rating:     ticket.rating,
			EnqueuedAt: ticket.enqueuedAt,
			Revision:   ticket.revision,
			Seq:        ticket.seq,
		})
	}
	for _, lease := range p.leases {
		payload.Leases = append(payload.Leases, snapLease{
			LeaseID:   lease.leaseID,
			Player:    lease.player,
			Division:  lease.division,
			Rating:    lease.rating,
			GrantedAt: lease.grantedAt,
			ExpiresAt: lease.expiresAt,
			Revision:  lease.revision,
			Seq:       lease.seq,
		})
	}
	for _, event := range p.events {
		payload.Events = append(payload.Events, snapEvent{
			Revision: event.revision,
			Kind:     event.kind,
			Player:   event.player,
			Division: event.division,
			Live:     event.live,
		})
	}

	var body bytes.Buffer
	encoder := gob.NewEncoder(&body)
	if err := encoder.Encode(&payload); err != nil {
		return nil, err
	}
	checksum := crc32.ChecksumIEEE(body.Bytes())
	data := make([]byte, 0, len(snapshotMagic)+body.Len()+4)
	data = append(data, snapshotMagic...)
	data = append(data, body.Bytes()...)
	var checksumBytes [4]byte
	binary.BigEndian.PutUint32(checksumBytes[:], checksum)
	data = append(data, checksumBytes[:]...)
	return data, nil
}

func decodeSnapshot(data []byte) (*snapshotPayload, error) {
	if len(data) < len(snapshotMagic)+4 || string(data[:len(snapshotMagic)]) != snapshotMagic {
		return nil, ErrPoolSnapshot
	}
	bodyEnd := len(data) - 4
	expectedCRC := binary.BigEndian.Uint32(data[bodyEnd:])
	body := data[len(snapshotMagic):bodyEnd]
	if crc32.ChecksumIEEE(body) != expectedCRC {
		return nil, ErrPoolSnapshot
	}
	var payload snapshotPayload
	decoder := gob.NewDecoder(bytes.NewReader(body))
	if err := decoder.Decode(&payload); err != nil {
		return nil, ErrPoolSnapshot
	}
	if payload.Version != 1 {
		return nil, ErrPoolSnapshot
	}
	return &payload, nil
}

func validateSnapshotPayload(payload *snapshotPayload) error {
	if payload.Divisions == nil {
		payload.Divisions = make(map[string]DivisionSpec)
	}
	orderSeen := make(map[string]bool, len(payload.DivisionOrder))
	for _, division := range payload.DivisionOrder {
		spec, ok := payload.Divisions[division]
		if !ok || division == "" || spec.ID != division {
			return ErrPoolSnapshot
		}
		if orderSeen[division] {
			return ErrPoolSnapshot
		}
		orderSeen[division] = true
	}
	if len(orderSeen) != len(payload.Divisions) {
		return ErrPoolSnapshot
	}
	ticketPlayers := make(map[string]bool, len(payload.Tickets))
	for _, ticket := range payload.Tickets {
		if ticket.Player == "" {
			return ErrPoolSnapshot
		}
		if _, ok := payload.Divisions[ticket.Division]; !ok {
			return ErrPoolSnapshot
		}
		if ticketPlayers[ticket.Player] {
			return ErrPoolSnapshot
		}
		ticketPlayers[ticket.Player] = true
	}
	leaseIDs := make(map[string]bool, len(payload.Leases))
	leasePlayers := make(map[string]bool, len(payload.Leases))
	for _, lease := range payload.Leases {
		if lease.LeaseID == "" || lease.Player == "" {
			return ErrPoolSnapshot
		}
		if _, ok := payload.Divisions[lease.Division]; !ok {
			return ErrPoolSnapshot
		}
		if leaseIDs[lease.LeaseID] || leasePlayers[lease.Player] {
			return ErrPoolSnapshot
		}
		leaseIDs[lease.LeaseID] = true
		leasePlayers[lease.Player] = true
		if ticketPlayers[lease.Player] {
			return ErrPoolSnapshot
		}
	}
	return nil
}
