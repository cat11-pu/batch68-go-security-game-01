package task

import (
	"errors"
	"sort"
	"sync"
)

// Errors reported by the light candidate ring.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrLightExists     = errors.New("light already enrolled")
	ErrLightMissing    = errors.New("light not enrolled")
	ErrLightCap        = errors.New("light capacity exhausted")
	ErrNoCut           = errors.New("no camera cut is open")
	ErrClusterMissing  = errors.New("cluster outside the ring table")
	ErrTicketExists    = errors.New("light already holds a ticket for this cluster and cut")
	ErrRingFull        = errors.New("cluster ring depth exhausted")
	ErrTicketMissing   = errors.New("candidate ticket not found")
	ErrStaleCut        = errors.New("drain cut is not the current cut")
	ErrScanBudget      = errors.New("drain scan budget exceeded")
	ErrBadLedger       = errors.New("malformed ledger")
)

// RingConfig bounds one candidate ring. MaxLights is the number of enrolled
// lights, ClusterCount the number of cluster rings, RingDepth the candidate
// capacity of one ring, and MaxScanPerDrain the candidate records one drain may
// inspect.
type RingConfig struct {
	MaxLights       int
	ClusterCount    int
	RingDepth       int
	MaxScanPerDrain int
}

// LightView is the externally visible state of one enrolled light. Tickets is
// the number of its candidates still queued and Publishes the number of tickets
// it has ever issued.
type LightView struct {
	LightID   string
	Radius    int
	Priority  int
	Tickets   int
	Publishes int64
}

// CandidateView is one queued light ticket. Ticket numbers are unique across
// the whole ring and Priority is copied from the light when the ticket is
// published.
type CandidateView struct {
	ClusterID int
	LightID   string
	Cut       uint64
	Ticket    uint64
	Priority  int
}

// CutView is the outcome of opening a camera cut. Dropped counts the candidates
// of earlier cuts that were discarded by the switch.
type CutView struct {
	Cut     uint64
	Dropped int
}

// DrainView is the outcome of one drain. Scanned is the number of candidate
// records inspected by that drain and never exceeds MaxScanPerDrain.
type DrainView struct {
	ClusterID int
	Cut       uint64
	Drained   int
	Remaining int
	Scanned   int
}

// RingStats counts the activity of one ring. Outstanding is the number of
// queued candidates across every cluster.
type RingStats struct {
	Lights      int
	Enrolls     int
	Retires     int
	Cuts        int64
	Publishes   int64
	Drains      int64
	Purged      int64
	Dropped     int64
	Rejected    int64
	Stale       int64
	Issued      int64
	Outstanding int
	Scanned     int64
}

// lightEntry keeps the queue bookkeeping of one enrolled light.
type lightEntry struct {
	view         LightView
	outstanding  int
	firstCluster int
	firstTicket  uint64
	extra        map[int]uint64
}

// candidateBucket keeps the FIFO candidates of one cluster ring.
type candidateBucket struct {
	cut   uint64
	items []CandidateView
	head  int
	size  int
}

// LightCandidateRing hands lights to cluster consumers as numbered candidate
// tickets. A light may hold at most one ticket per cluster per camera cut;
// switching cuts discards tickets from the previous cut before the new cut can
// be drained.
type LightCandidateRing struct {
	cfg RingConfig

	mu     sync.Mutex
	seq    uint64
	cut    uint64
	lights map[string]*lightEntry
	rings  map[int]*candidateBucket
	stats  RingStats

	lastScanned int64
}

// NewLightCandidateRing builds an empty ring with the given bounds.
func NewLightCandidateRing(cfg RingConfig) *LightCandidateRing {
	return &LightCandidateRing{
		cfg:    cfg,
		lights: make(map[string]*lightEntry),
		rings:  make(map[int]*candidateBucket),
	}
}

// ApplyLimits replaces the bounds of the ring. Invalid bounds are rejected with
// ErrInvalidArgument and the previous bounds are kept. Shrinking the cluster
// table or a ring depth evicts candidates that no longer fit and updates the
// per-light ticket ledger in the same critical section.
func (r *LightCandidateRing) ApplyLimits(cfg RingConfig) error {
	if !validRingConfig(cfg) {
		r.mu.Lock()
		r.stats.Rejected++
		r.mu.Unlock()
		return ErrInvalidArgument
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if cfg.RingDepth < r.cfg.RingDepth || cfg.ClusterCount < r.cfg.ClusterCount {
		dropped := 0
		keptRings := make(map[int]*candidateBucket, len(r.rings))
		for clusterID, bucket := range r.rings {
			keepCluster := clusterID >= 0 && clusterID < cfg.ClusterCount
			kept := make([]CandidateView, 0, bucket.size)
			for i := 0; i < bucket.size; i++ {
				candidate := bucket.at(i)
				if !keepCluster || i >= cfg.RingDepth {
					r.removeTicketFromLight(candidate)
					dropped++
					continue
				}
				kept = append(kept, candidate)
			}
			if len(kept) != 0 {
				keptRings[clusterID] = newCandidateBucket(bucket.cut, kept)
			}
		}
		r.rings = keptRings
		if dropped != 0 {
			r.stats.Outstanding -= dropped
			r.stats.Dropped += int64(dropped)
		}
	}

	r.cfg = cfg
	return nil
}

// Limits returns the bounds the ring was built with.
func (r *LightCandidateRing) Limits() RingConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// EnrollLight records a light with a positive radius and a non-negative
// priority. The identifier must be non-empty, unused and within the light
// capacity.
func (r *LightCandidateRing) EnrollLight(id string, radius, priority int) (LightView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if id == "" || radius <= 0 || priority < 0 {
		r.stats.Rejected++
		return LightView{}, ErrInvalidArgument
	}
	if _, exists := r.lights[id]; exists {
		r.stats.Rejected++
		return LightView{}, ErrLightExists
	}
	if len(r.lights) >= r.cfg.MaxLights {
		r.stats.Rejected++
		return LightView{}, ErrLightCap
	}

	entry := &lightEntry{view: LightView{LightID: id, Radius: radius, Priority: priority}}
	r.lights[id] = entry
	r.stats.Lights++
	r.stats.Enrolls++
	return entry.view, nil
}

// RetireLight drops one light together with every candidate ticket it still
// holds.
func (r *LightCandidateRing) RetireLight(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, ok := r.lights[id]
	if !ok {
		r.stats.Rejected++
		return ErrLightMissing
	}

	for _, ref := range entry.ticketRefs() {
		if bucket := r.rings[ref.clusterID]; bucket != nil {
			if index := bucket.index(ref.ticket); index >= 0 {
				bucket.removeAt(index)
				r.stats.Outstanding--
			}
		}
	}

	delete(r.lights, id)
	r.stats.Lights--
	r.stats.Retires++
	return nil
}

// SetPriority replaces the priority of one light. Negative priorities are
// rejected and the previous priority is kept.
func (r *LightCandidateRing) SetPriority(id string, priority int) (LightView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if priority < 0 {
		r.stats.Rejected++
		return LightView{}, ErrInvalidArgument
	}
	entry, ok := r.lights[id]
	if !ok {
		r.stats.Rejected++
		return LightView{}, ErrLightMissing
	}
	entry.view.Priority = priority
	return entry.view, nil
}

// LightInfo reports the public view of one light.
func (r *LightCandidateRing) LightInfo(id string) (LightView, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.lights[id]
	if !ok {
		return LightView{}, false
	}
	return entry.view, true
}

// ListLights reports every enrolled light ordered by identifier.
func (r *LightCandidateRing) ListLights() []LightView {
	r.mu.Lock()
	defer r.mu.Unlock()

	ids := make([]string, 0, len(r.lights))
	for id := range r.lights {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	views := make([]LightView, 0, len(ids))
	for _, id := range ids {
		views = append(views, r.lights[id].view)
	}
	return views
}

type candidateRef struct {
	clusterID int
	ticket    uint64
}

func (l *lightEntry) hasTicket(clusterID int) bool {
	if l.firstTicket != 0 && l.firstCluster == clusterID {
		return true
	}
	if l.extra == nil {
		return false
	}
	_, ok := l.extra[clusterID]
	return ok
}

func (l *lightEntry) addTicket(clusterID int, ticket uint64) {
	if l.firstTicket == 0 {
		l.firstCluster = clusterID
		l.firstTicket = ticket
	} else {
		if l.extra == nil {
			l.extra = make(map[int]uint64)
		}
		l.extra[clusterID] = ticket
	}
	l.outstanding++
	l.view.Tickets = l.outstanding
}

func (l *lightEntry) removeTicket(clusterID int, ticket uint64) bool {
	if l.firstTicket != 0 && l.firstCluster == clusterID && l.firstTicket == ticket {
		if len(l.extra) != 0 {
			for nextCluster, nextTicket := range l.extra {
				l.firstCluster = nextCluster
				l.firstTicket = nextTicket
				delete(l.extra, nextCluster)
				break
			}
			if len(l.extra) == 0 {
				l.extra = nil
			}
		} else {
			l.firstCluster = 0
			l.firstTicket = 0
		}
	} else if l.extra != nil {
		if current, ok := l.extra[clusterID]; !ok || current != ticket {
			return false
		}
		delete(l.extra, clusterID)
		if len(l.extra) == 0 {
			l.extra = nil
		}
	} else {
		return false
	}

	l.outstanding--
	l.view.Tickets = l.outstanding
	return true
}

func (l *lightEntry) clearTickets() {
	l.outstanding = 0
	l.firstCluster = 0
	l.firstTicket = 0
	l.extra = nil
	l.view.Tickets = 0
}

func (l *lightEntry) ticketRefs() []candidateRef {
	if l.outstanding == 0 {
		return nil
	}
	refs := make([]candidateRef, 0, l.outstanding)
	if l.firstTicket != 0 {
		refs = append(refs, candidateRef{clusterID: l.firstCluster, ticket: l.firstTicket})
	}
	for clusterID, ticket := range l.extra {
		refs = append(refs, candidateRef{clusterID: clusterID, ticket: ticket})
	}
	return refs
}

func newCandidateBucket(cut uint64, candidates []CandidateView) *candidateBucket {
	bucket := &candidateBucket{cut: cut, items: make([]CandidateView, len(candidates)), size: len(candidates)}
	copy(bucket.items, candidates)
	return bucket
}

func (b *candidateBucket) at(index int) CandidateView {
	if index < 0 || index >= b.size || len(b.items) == 0 {
		return CandidateView{}
	}
	return b.items[(b.head+index)%len(b.items)]
}

func (b *candidateBucket) push(candidate CandidateView, maxDepth int) bool {
	if maxDepth <= 0 || b.size >= maxDepth {
		return false
	}
	if b.size == len(b.items) {
		b.grow(maxDepth)
	}
	b.items[(b.head+b.size)%len(b.items)] = candidate
	b.size++
	return true
}

func (b *candidateBucket) grow(maxDepth int) {
	capacity := len(b.items) * 2
	if capacity == 0 {
		capacity = 1
	}
	if capacity > maxDepth {
		capacity = maxDepth
	}
	items := make([]CandidateView, capacity)
	for i := 0; i < b.size; i++ {
		items[i] = b.at(i)
	}
	b.items = items
	b.head = 0
}

func (b *candidateBucket) pop() CandidateView {
	if b.size == 0 || len(b.items) == 0 {
		return CandidateView{}
	}
	candidate := b.items[b.head]
	b.items[b.head] = CandidateView{}
	b.head = (b.head + 1) % len(b.items)
	b.size--
	if b.size == 0 {
		b.head = 0
	}
	return candidate
}

func (b *candidateBucket) index(ticket uint64) int {
	for i := 0; i < b.size; i++ {
		if b.at(i).Ticket == ticket {
			return i
		}
	}
	return -1
}

func (b *candidateBucket) removeAt(index int) CandidateView {
	if index < 0 || index >= b.size {
		return CandidateView{}
	}
	if index == 0 {
		return b.pop()
	}

	last := (b.head + b.size - 1) % len(b.items)
	for i := index; i < b.size-1; i++ {
		from := (b.head + i + 1) % len(b.items)
		to := (b.head + i) % len(b.items)
		b.items[to] = b.items[from]
	}
	candidate := b.items[last]
	b.items[last] = CandidateView{}
	b.size--
	if b.size == 0 {
		b.head = 0
	}
	return candidate
}

func (b *candidateBucket) candidates() []CandidateView {
	if b.size == 0 {
		return nil
	}
	candidates := make([]CandidateView, b.size)
	for i := 0; i < b.size; i++ {
		candidates[i] = b.at(i)
	}
	return candidates
}

func validRingConfig(cfg RingConfig) bool {
	return cfg.MaxLights > 0 &&
		cfg.ClusterCount > 0 &&
		cfg.RingDepth >= 0 &&
		cfg.MaxScanPerDrain > 0
}

func (r *LightCandidateRing) validCluster(clusterID int) bool {
	return clusterID >= 0 && clusterID < r.cfg.ClusterCount
}

func (r *LightCandidateRing) removeTicketFromLight(candidate CandidateView) bool {
	entry, ok := r.lights[candidate.LightID]
	if !ok {
		return false
	}
	return entry.removeTicket(candidate.ClusterID, candidate.Ticket)
}
