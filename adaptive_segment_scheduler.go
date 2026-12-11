package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

// Errors reported by the segment lease planner.
var (
	ErrInvalidArgument  = errors.New("invalid argument")
	ErrInvalidLimits    = errors.New("invalid planner limits")
	ErrSectorExists     = errors.New("sector already registered")
	ErrSectorMissing    = errors.New("sector not registered")
	ErrWeightInvalid    = errors.New("sector weight invalid")
	ErrClassInvalid     = errors.New("sector class invalid")
	ErrSectorCapacity   = errors.New("sector capacity exhausted")
	ErrWeightBudget     = errors.New("weight budget exhausted")
	ErrEpochStale       = errors.New("sector epoch is stale")
	ErrEpochRewind      = errors.New("sector epoch must advance")
	ErrLeaseMissing     = errors.New("lease is not outstanding")
	ErrLeaseSpent       = errors.New("lease already committed")
	ErrSegmentsInvalid  = errors.New("segment count invalid")
	ErrBudgetOutOfRange = errors.New("frame segment budget out of range")
	ErrBadLedger        = errors.New("malformed segment ledger")
)

const (
	// maxSectorClass is the largest accepted scheduling class; classes are
	// 0..maxSectorClass (six tiers).
	maxSectorClass = 5

	ledgerFormat  = "gsb-batch69-segment-ledger"
	ledgerVersion = 1
)

// PlanLimits bounds one segment lease planner. MaxGrantSegments is the largest
// budget one frame may hand out, MaxLeaseBlocks how many frames a grant stays
// valid, and MaxComparePerPlan the number of sector records one planning pass
// may inspect.
type PlanLimits struct {
	MaxSectors        int
	MaxWeight         int
	MaxGrantSegments  int
	MaxLeaseBlocks    int
	MaxComparePerPlan int
}

// SectorView is the externally visible state of one terrain sector.
type SectorView struct {
	SectorID   string
	Class      int
	Weight     int
	Epoch      uint64
	Segments   int
	Resident   bool
	LeaseToken uint64
	GrantFrame int
}

// LeaseView is one outstanding segment lease. Expiry is the first frame at
// which the lease is no longer honoured.
type LeaseView struct {
	SectorID string
	Token    uint64
	Segments int
	Frame    int
	Expiry   int
	Epoch    uint64
}

// GrantView is the outcome of one planning pass for a single sector.
type GrantView struct {
	SectorID string
	Token    uint64
	Segments int
	Frame    int
	Expiry   int
	Epoch    uint64
}

// PlanStats counts the activity of one lease planner.
type PlanStats struct {
	Registered    int   `json:"registered"`
	Retired       int   `json:"retired"`
	Grants        int64 `json:"grants"`
	Commits       int64 `json:"commits"`
	Expiries      int64 `json:"expiries"`
	Released      int64 `json:"released"`
	Rejected      int64 `json:"rejected"`
	EpochAdvances int64 `json:"epoch_advances"`
	Segments      int64 `json:"segments"`
	Leases        int   `json:"leases"`
	Resident      int   `json:"resident"`
	Active        int   `json:"active"`
	Compares      int64 `json:"compares"`
}

type leaseTerminalKind int

const (
	terminalNone leaseTerminalKind = iota
	terminalCommitted
	terminalExpired
	terminalDropped
	terminalSuperseded
	terminalReplaced
)

// sectorRow keeps the lease bookkeeping of one sector. All fields are guarded
// by SegmentLeasePlanner.mu.
type sectorRow struct {
	id        string
	class     int
	weight    int
	epoch     uint64
	segments  int
	resident  bool
	lease     *LeaseView
	ringIndex int

	// lastToken/lastKind/lastEpoch retain the most recent terminal lease so
	// that a late commit of an old token can be classified precisely
	// (spent/expired/dropped/superseded) after the live lease is gone.
	lastToken uint64
	lastKind  leaseTerminalKind
	lastEpoch uint64
}

func (r *sectorRow) snapshot() SectorView {
	view := SectorView{
		SectorID: r.id,
		Class:    r.class,
		Weight:   r.weight,
		Epoch:    r.epoch,
		Segments: r.segments,
		Resident: r.resident,
	}
	if r.lease != nil {
		view.LeaseToken = r.lease.Token
		view.GrantFrame = r.lease.Frame
	}
	return view
}

// SegmentLeasePlanner schedules terrain sectors by handing out one-shot
// segment leases and only making segment residency permanent when the current
// epoch commits the lease.
type SegmentLeasePlanner struct {
	limits PlanLimits

	mu        sync.Mutex
	token     uint64
	cursor    int
	weightSum int

	sectors map[string]*sectorRow
	ring    []*sectorRow
	stats   PlanStats
}

// NewSegmentLeasePlanner builds an empty planner with the given bounds.
func NewSegmentLeasePlanner(limits PlanLimits) *SegmentLeasePlanner {
	return &SegmentLeasePlanner{
		limits:  limits,
		sectors: make(map[string]*sectorRow),
	}
}

// reject records one rejected request and returns the sentinel error. The
// caller must hold p.mu.
func (p *SegmentLeasePlanner) reject(err error) error {
	p.stats.Rejected++
	return err
}

func validLimits(limits PlanLimits) bool {
	return limits.MaxSectors > 0 &&
		limits.MaxWeight > 0 &&
		limits.MaxGrantSegments > 0 &&
		limits.MaxLeaseBlocks > 0 &&
		limits.MaxComparePerPlan > 0
}

// ApplyLimits replaces the bounds without discarding registered sectors.
func (p *SegmentLeasePlanner) ApplyLimits(limits PlanLimits) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !validLimits(limits) {
		return p.reject(ErrInvalidLimits)
	}
	p.limits = limits
	return nil
}

// Limits returns the bounds the planner was built with.
func (p *SegmentLeasePlanner) Limits() PlanLimits {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.limits
}

func (p *SegmentLeasePlanner) appendRing(row *sectorRow) {
	row.ringIndex = len(p.ring)
	p.ring = append(p.ring, row)
}

func (p *SegmentLeasePlanner) removeRing(row *sectorRow) {
	idx := row.ringIndex
	last := len(p.ring) - 1
	if idx < 0 || idx > last {
		return
	}
	if idx != last {
		moved := p.ring[last]
		p.ring[idx] = moved
		moved.ringIndex = idx
	}
	p.ring[last] = nil
	p.ring = p.ring[:last]
	row.ringIndex = -1
}

// RegisterSector records one terrain sector at the given class and weight.
func (p *SegmentLeasePlanner) RegisterSector(id string, class, weight int) (SectorView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if id == "" {
		return SectorView{}, p.reject(ErrInvalidArgument)
	}
	if _, exists := p.sectors[id]; exists {
		return SectorView{}, p.reject(ErrSectorExists)
	}
	if class < 0 || class > maxSectorClass {
		return SectorView{}, p.reject(ErrClassInvalid)
	}
	if weight <= 0 || weight > p.limits.MaxWeight {
		return SectorView{}, p.reject(ErrWeightInvalid)
	}
	if len(p.sectors) >= p.limits.MaxSectors {
		return SectorView{}, p.reject(ErrSectorCapacity)
	}
	if p.weightSum+weight > p.limits.MaxWeight {
		return SectorView{}, p.reject(ErrWeightBudget)
	}

	row := &sectorRow{
		id:        id,
		class:     class,
		weight:    weight,
		epoch:     1,
		ringIndex: len(p.ring),
	}
	p.sectors[id] = row
	p.appendRing(row)
	p.weightSum += weight
	p.stats.Registered++
	p.stats.Active++
	return row.snapshot(), nil
}

// RetireSector removes one sector and releases any outstanding lease.
func (p *SegmentLeasePlanner) RetireSector(id string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	row, ok := p.sectors[id]
	if !ok {
		return p.reject(ErrSectorMissing)
	}

	if row.lease != nil {
		p.markTerminal(row, terminalDropped)
		p.stats.Leases--
	}
	p.weightSum -= row.weight
	delete(p.sectors, id)
	p.removeRing(row)
	p.stats.Active--
	if row.resident {
		p.stats.Resident--
		p.stats.Segments -= int64(row.segments)
	}
	p.stats.Retired++
	return nil
}

// SectorInfo reports the public view of one sector.
func (p *SegmentLeasePlanner) SectorInfo(id string) (SectorView, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	row, ok := p.sectors[id]
	if !ok {
		return SectorView{}, false
	}
	return row.snapshot(), true
}

// ListSectors reports every sector ordered by identifier.
func (p *SegmentLeasePlanner) ListSectors() []SectorView {
	p.mu.Lock()
	defer p.mu.Unlock()

	ids := make([]string, 0, len(p.sectors))
	for id := range p.sectors {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	views := make([]SectorView, 0, len(ids))
	for _, id := range ids {
		views = append(views, p.sectors[id].snapshot())
	}
	return views
}

// SetClass moves one sector to another scheduling class.
func (p *SegmentLeasePlanner) SetClass(id string, class int) (SectorView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if class < 0 || class > maxSectorClass {
		return SectorView{}, p.reject(ErrClassInvalid)
	}
	row, ok := p.sectors[id]
	if !ok {
		return SectorView{}, p.reject(ErrSectorMissing)
	}
	row.class = class
	return row.snapshot(), nil
}

// SetWeight changes the scheduling weight of one sector within the overall
// weight budget.
func (p *SegmentLeasePlanner) SetWeight(id string, weight int) (SectorView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if weight <= 0 || weight > p.limits.MaxWeight {
		return SectorView{}, p.reject(ErrWeightInvalid)
	}
	row, ok := p.sectors[id]
	if !ok {
		return SectorView{}, p.reject(ErrSectorMissing)
	}
	if p.weightSum-row.weight+weight > p.limits.MaxWeight {
		return SectorView{}, p.reject(ErrWeightBudget)
	}
	p.weightSum += weight - row.weight
	row.weight = weight
	return row.snapshot(), nil
}

// Rebalance assigns one weight to every sector of a class and reports how
// many sectors moved.
func (p *SegmentLeasePlanner) Rebalance(class, weight int) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if class < 0 || class > maxSectorClass {
		return 0, p.reject(ErrClassInvalid)
	}
	if weight <= 0 || weight > p.limits.MaxWeight {
		return 0, p.reject(ErrWeightInvalid)
	}

	classWeightSum := 0
	moved := 0
	for _, row := range p.ring {
		if row.class == class {
			classWeightSum += row.weight
			moved++
		}
	}
	newWeightSum := p.weightSum - classWeightSum + moved*weight
	if newWeightSum > p.limits.MaxWeight {
		return 0, p.reject(ErrWeightBudget)
	}

	for _, row := range p.ring {
		if row.class == class {
			row.weight = weight
		}
	}
	p.weightSum = newWeightSum
	return moved, nil
}

// AdvanceEpoch moves one sector to a newer epoch and invalidates its
// outstanding lease.
func (p *SegmentLeasePlanner) AdvanceEpoch(id string, epoch uint64) (SectorView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	row, ok := p.sectors[id]
	if !ok {
		return SectorView{}, p.reject(ErrSectorMissing)
	}
	if epoch <= row.epoch {
		return SectorView{}, p.reject(ErrEpochRewind)
	}

	if row.lease != nil {
		p.markTerminal(row, terminalSuperseded)
		p.stats.Leases--
	}
	row.epoch = epoch
	p.stats.EpochAdvances++
	return row.snapshot(), nil
}

// markTerminal records the outcome of a lease that is leaving the outstanding
// book. The caller must hold p.mu and has already detached row.lease.
func (p *SegmentLeasePlanner) markTerminal(row *sectorRow, kind leaseTerminalKind) {
	if row.lease == nil {
		return
	}
	row.lastToken = row.lease.Token
	row.lastKind = kind
	row.lastEpoch = row.lease.Epoch
	row.lease = nil
}

// expireRow withdraws one lease whose expiry frame has been reached.
func (p *SegmentLeasePlanner) expireRow(row *sectorRow) {
	if row.lease == nil {
		return
	}
	p.markTerminal(row, terminalExpired)
	p.stats.Leases--
	p.stats.Expiries++
}

// allocateGrantSegments splits budget across the inspected candidates. Every
// candidate receives at least one segment when the budget covers the batch;
// shares are proportional to weight with largest-remainder style rounding so
// the total never exceeds budget. If the budget is smaller than the batch, the
// rotating scan order decides the one-segment grants.
func allocateGrantSegments(candidates []*sectorRow, budget int) []int {
	count := len(candidates)
	segments := make([]int, count)
	if budget < count {
		for i := 0; i < budget; i++ {
			segments[i] = 1
		}
		return segments
	}

	weightSum := 0
	for _, row := range candidates {
		weightSum += row.weight
	}

	extra := int64(budget - count)
	weightTotal := int64(weightSum)
	allocExtra := make([]int, count)
	floorSum := int64(0)
	for i, row := range candidates {
		value := extra * int64(row.weight) / weightTotal
		if value < 0 {
			value = 0
		}
		allocExtra[i] = int(value)
		floorSum += value
	}
	leftover := extra - floorSum
	for i := 0; i < count; i++ {
		bonus := int64(0)
		if int64(i) < leftover {
			bonus = 1
		}
		segments[i] = 1 + allocExtra[i] + int(bonus)
	}
	return segments
}

// GrantFrame plans one frame of leases within the given segment budget. A
// sector already holding a lease issued for the same frame is skipped (the
// same-frame duplicate rule); a lease that reached its expiry frame is reaped
// first. A newer planning frame may re-issue a lease for the same sector: the
// previous outstanding reservation is replaced and can never become resident.
// Each pass inspects at most MaxComparePerPlan ring records starting at a
// rotating cursor, so a full table is never rescanned inside one frame and
// every sector reaches the candidate window over successive frames.
func (p *SegmentLeasePlanner) GrantFrame(frame, budget int) ([]GrantView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if budget <= 0 || budget > p.limits.MaxGrantSegments {
		return nil, p.reject(ErrBudgetOutOfRange)
	}

	recordCount := len(p.ring)
	if recordCount == 0 {
		return []GrantView{}, nil
	}

	compareCap := p.limits.MaxComparePerPlan
	if compareCap <= 0 || compareCap > recordCount {
		compareCap = recordCount
	}
	if p.cursor < 0 || p.cursor >= recordCount {
		p.cursor = 0
	}

	candidates := make([]*sectorRow, 0, compareCap)
	for offset := 0; offset < compareCap; offset++ {
		row := p.ring[(p.cursor+offset)%recordCount]
		p.stats.Compares++

		if row.resident {
			continue
		}
		switch {
		case row.lease == nil:
			candidates = append(candidates, row)
		case row.lease.Expiry <= frame:
			p.expireRow(row)
			candidates = append(candidates, row)
		case row.lease.Frame == frame:
			// Same-frame duplicate: the sector already holds this frame's lease.
		default:
			// A later frame re-plans the sector; replace its prior reservation.
			p.markTerminal(row, terminalReplaced)
			p.stats.Leases--
			candidates = append(candidates, row)
		}
	}
	p.cursor = (p.cursor + compareCap) % recordCount

	if len(candidates) == 0 {
		return []GrantView{}, nil
	}

	allocations := allocateGrantSegments(candidates, budget)
	grants := make([]GrantView, 0, len(candidates))
	for i, row := range candidates {
		segmentCount := allocations[i]
		p.token++
		lease := &LeaseView{
			SectorID: row.id,
			Token:    p.token,
			Segments: segmentCount,
			Frame:    frame,
			Expiry:   frame + p.limits.MaxLeaseBlocks,
			Epoch:    row.epoch,
		}
		row.lease = lease
		p.stats.Leases++
		grants = append(grants, GrantView{
			SectorID: row.id,
			Token:    lease.Token,
			Segments: segmentCount,
			Frame:    lease.Frame,
			Expiry:   lease.Expiry,
			Epoch:    lease.Epoch,
		})
	}
	p.stats.Grants++
	return grants, nil
}

// CommitLease turns one outstanding lease into resident segments. A lease can
// be committed once and only under the epoch that issued it. The epoch/token
// check and the residency update happen inside one critical section, which
// makes the same-token concurrent commit spend the lease exactly once.
func (p *SegmentLeasePlanner) CommitLease(id string, token uint64, segments int) (GrantView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if segments <= 0 {
		return GrantView{}, p.reject(ErrSegmentsInvalid)
	}
	row, ok := p.sectors[id]
	if !ok {
		return GrantView{}, p.reject(ErrSectorMissing)
	}

	if row.lease != nil {
		if row.lease.Token == token {
			lease := row.lease
			if lease.Epoch != row.epoch {
				return GrantView{}, p.reject(ErrEpochStale)
			}

			if !row.resident {
				p.stats.Resident++
			}
			p.stats.Segments += int64(segments - row.segments)
			row.segments = segments
			row.resident = true

			row.lastToken = lease.Token
			row.lastKind = terminalCommitted
			row.lastEpoch = lease.Epoch
			row.lease = nil

			p.stats.Leases--
			p.stats.Commits++
			return GrantView{
				SectorID: id,
				Token:    lease.Token,
				Segments: segments,
				Frame:    lease.Frame,
				Expiry:   lease.Expiry,
				Epoch:    lease.Epoch,
			}, nil
		}

		switch {
		case row.lastToken == token && row.lastKind == terminalSuperseded:
			return GrantView{}, p.reject(ErrEpochStale)
		case row.lastToken == token && row.lastKind == terminalCommitted:
			return GrantView{}, p.reject(ErrLeaseSpent)
		default:
			return GrantView{}, p.reject(ErrLeaseMissing)
		}
	}

	switch {
	case row.lastToken == token && row.lastKind == terminalSuperseded:
		return GrantView{}, p.reject(ErrEpochStale)
	case row.lastToken == token && row.lastKind == terminalCommitted:
		return GrantView{}, p.reject(ErrLeaseSpent)
	default:
		return GrantView{}, p.reject(ErrLeaseMissing)
	}
}

// DropLease withdraws one outstanding lease without committing segments.
func (p *SegmentLeasePlanner) DropLease(id string, token uint64) (LeaseView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	row, ok := p.sectors[id]
	if !ok {
		return LeaseView{}, p.reject(ErrSectorMissing)
	}
	if row.lease == nil || row.lease.Token != token {
		return LeaseView{}, p.reject(ErrLeaseMissing)
	}

	lease := *row.lease
	p.markTerminal(row, terminalDropped)
	p.stats.Leases--
	return lease, nil
}

// ExpireLeases withdraws every lease whose expiry is not later than the given
// frame and reports how many were withdrawn. The expiry frame itself is
// included.
func (p *SegmentLeasePlanner) ExpireLeases(frame int) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	expired := 0
	for _, row := range p.ring {
		if row.lease != nil && row.lease.Expiry <= frame {
			p.expireRow(row)
			expired++
		}
	}
	return expired, nil
}

// LeaseInfo reports the outstanding lease of one sector.
func (p *SegmentLeasePlanner) LeaseInfo(id string) (LeaseView, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	row, ok := p.sectors[id]
	if !ok || row.lease == nil {
		return LeaseView{}, false
	}
	return *row.lease, true
}

// OutstandingLeases reports how many leases have not been committed, dropped
// or expired.
func (p *SegmentLeasePlanner) OutstandingLeases() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stats.Leases
}

// ResidentTotal reports the resident segments across all sectors.
func (p *SegmentLeasePlanner) ResidentTotal() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return int(p.stats.Segments)
}

// ResidentSectors reports how many sectors hold resident segments.
func (p *SegmentLeasePlanner) ResidentSectors() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stats.Resident
}

// ReleaseResident drops the resident segments of one sector and reports how
// many were released.
func (p *SegmentLeasePlanner) ReleaseResident(id string) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	row, ok := p.sectors[id]
	if !ok {
		return 0, p.reject(ErrSectorMissing)
	}
	released := row.segments
	if row.resident {
		row.resident = false
		row.segments = 0
		p.stats.Resident--
		p.stats.Segments -= int64(released)
		p.stats.Released += int64(released)
	}
	return released, nil
}

// ClearLeases withdraws every outstanding lease and reports how many were
// withdrawn.
func (p *SegmentLeasePlanner) ClearLeases() (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	cleared := 0
	for _, row := range p.ring {
		if row.lease != nil {
			p.markTerminal(row, terminalDropped)
			cleared++
		}
	}
	p.stats.Leases = 0
	return cleared, nil
}

// PendingSectors reports how many sectors hold no resident segments.
func (p *SegmentLeasePlanner) PendingSectors() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stats.Active - p.stats.Resident
}

// Stats reports the counters of the planner.
func (p *SegmentLeasePlanner) Stats() PlanStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stats
}

type ledgerLease struct {
	Token    uint64 `json:"token"`
	Segments int    `json:"segments"`
	Frame    int    `json:"frame"`
	Expiry   int    `json:"expiry"`
	Epoch    uint64 `json:"epoch"`
}

type ledgerSector struct {
	ID        string       `json:"id"`
	Class     int          `json:"class"`
	Weight    int          `json:"weight"`
	Epoch     uint64       `json:"epoch"`
	Segments  int          `json:"segments"`
	Resident  bool         `json:"resident"`
	Lease     *ledgerLease `json:"lease,omitempty"`
	LastToken uint64       `json:"last_token,omitempty"`
	LastKind  int          `json:"last_kind,omitempty"`
	LastEpoch uint64       `json:"last_epoch,omitempty"`
}

type ledgerEnvelope struct {
	Format    string         `json:"format"`
	Version   int            `json:"version"`
	Limits    PlanLimits     `json:"limits"`
	Token     uint64         `json:"token"`
	Cursor    int            `json:"cursor"`
	WeightSum int            `json:"weight_sum"`
	Stats     PlanStats      `json:"stats"`
	Sectors   []ledgerSector `json:"sectors"`
}

// ExportLedger serializes the sectors, epochs, leases and counters as an
// opaque byte string. The encoding is not part of the API contract.
func (p *SegmentLeasePlanner) ExportLedger() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	envelope := ledgerEnvelope{
		Format:    ledgerFormat,
		Version:   ledgerVersion,
		Limits:    p.limits,
		Token:     p.token,
		Cursor:    p.cursor,
		WeightSum: p.weightSum,
		Stats:     p.stats,
		Sectors:   make([]ledgerSector, 0, len(p.ring)),
	}
	for _, row := range p.ring {
		entry := ledgerSector{
			ID:        row.id,
			Class:     row.class,
			Weight:    row.weight,
			Epoch:     row.epoch,
			Segments:  row.segments,
			Resident:  row.resident,
			LastToken: row.lastToken,
			LastKind:  int(row.lastKind),
			LastEpoch: row.lastEpoch,
		}
		if row.lease != nil {
			entry.Lease = &ledgerLease{
				Token:    row.lease.Token,
				Segments: row.lease.Segments,
				Frame:    row.lease.Frame,
				Expiry:   row.lease.Expiry,
				Epoch:    row.lease.Epoch,
			}
		}
		envelope.Sectors = append(envelope.Sectors, entry)
	}

	data, err := json.Marshal(&envelope)
	if err != nil {
		return nil, fmt.Errorf("export segment ledger: %w", err)
	}
	return data, nil
}

type preparedLedger struct {
	sectors   map[string]*sectorRow
	ring      []*sectorRow
	token     uint64
	cursor    int
	weightSum int
	stats     PlanStats
}

func badLedger(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrBadLedger, fmt.Sprintf(format, args...))
}

// decodeLedger validates a complete payload and builds the replacement state.
// It never touches the live planner.
func decodeLedger(data []byte) (*preparedLedger, error) {
	var envelope ledgerEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, badLedger("invalid JSON: %v", err)
	}
	if envelope.Format != ledgerFormat || envelope.Version != ledgerVersion {
		return nil, badLedger("unknown ledger format or version")
	}
	if envelope.Cursor < 0 || envelope.Cursor > len(envelope.Sectors) {
		return nil, badLedger("cursor out of range")
	}
	prepared := &preparedLedger{
		sectors:   make(map[string]*sectorRow, len(envelope.Sectors)),
		ring:      make([]*sectorRow, 0, len(envelope.Sectors)),
		token:     envelope.Token,
		cursor:    envelope.Cursor,
		weightSum: 0,
		stats:     envelope.Stats,
	}

	seenIDs := make(map[string]struct{}, len(envelope.Sectors))
	seenTokens := make(map[uint64]struct{})
	leaseCount := 0
	residentCount := 0
	segmentSum := 0

	for i, entry := range envelope.Sectors {
		if entry.ID == "" {
			return nil, badLedger("sector %d has an empty id", i)
		}
		if _, dup := seenIDs[entry.ID]; dup {
			return nil, badLedger("duplicate sector id %q", entry.ID)
		}
		seenIDs[entry.ID] = struct{}{}

		if entry.Class < 0 || entry.Class > maxSectorClass {
			return nil, badLedger("sector %q has invalid class %d", entry.ID, entry.Class)
		}
		if entry.Weight <= 0 || (validLimits(envelope.Limits) && entry.Weight > envelope.Limits.MaxWeight) {
			return nil, badLedger("sector %q has invalid weight %d", entry.ID, entry.Weight)
		}
		if entry.Epoch == 0 {
			return nil, badLedger("sector %q has zero epoch", entry.ID)
		}
		if entry.Segments < 0 {
			return nil, badLedger("sector %q has negative segments", entry.ID)
		}
		if entry.Resident && entry.Segments <= 0 {
			return nil, badLedger("sector %q is resident without segments", entry.ID)
		}
		if !entry.Resident && entry.Segments != 0 {
			return nil, badLedger("sector %q is non-resident with segments", entry.ID)
		}
		if entry.LastKind < int(terminalNone) || entry.LastKind > int(terminalReplaced) {
			return nil, badLedger("sector %q has invalid terminal kind", entry.ID)
		}
		if entry.LastToken != 0 && entry.LastToken > envelope.Token {
			return nil, badLedger("sector %q terminal token exceeds ledger token", entry.ID)
		}

		row := &sectorRow{
			id:        entry.ID,
			class:     entry.Class,
			weight:    entry.Weight,
			epoch:     entry.Epoch,
			segments:  entry.Segments,
			resident:  entry.Resident,
			ringIndex: i,
			lastToken: entry.LastToken,
			lastKind:  leaseTerminalKind(entry.LastKind),
			lastEpoch: entry.LastEpoch,
		}

		if entry.Lease != nil {
			lease := entry.Lease
			if lease.Token == 0 {
				return nil, badLedger("sector %q lease has zero token", entry.ID)
			}
			if _, dup := seenTokens[lease.Token]; dup {
				return nil, badLedger("duplicate lease token %d", lease.Token)
			}
			seenTokens[lease.Token] = struct{}{}
			if lease.Segments <= 0 {
				return nil, badLedger("sector %q lease has invalid segments", entry.ID)
			}
			if lease.Expiry <= lease.Frame {
				return nil, badLedger("sector %q lease expiry must follow frame", entry.ID)
			}
			if lease.Epoch != entry.Epoch {
				return nil, badLedger("sector %q lease epoch does not match sector epoch", entry.ID)
			}
			if lease.Token > envelope.Token {
				return nil, badLedger("sector %q lease token exceeds ledger token", entry.ID)
			}
			row.lease = &LeaseView{
				SectorID: entry.ID,
				Token:    lease.Token,
				Segments: lease.Segments,
				Frame:    lease.Frame,
				Expiry:   lease.Expiry,
				Epoch:    lease.Epoch,
			}
			leaseCount++
		}

		prepared.sectors[entry.ID] = row
		prepared.ring = append(prepared.ring, row)
		prepared.weightSum += entry.Weight
		if entry.Resident {
			residentCount++
			segmentSum += entry.Segments
		}
	}

	if prepared.weightSum != envelope.WeightSum {
		return nil, badLedger("weight sum mismatch: %d != %d", prepared.weightSum, envelope.WeightSum)
	}
	stats := envelope.Stats
	if stats.Active != len(envelope.Sectors) {
		return nil, badLedger("stats.active %d != sectors %d", stats.Active, len(envelope.Sectors))
	}
	if stats.Leases != leaseCount {
		return nil, badLedger("stats.leases %d != outstanding leases %d", stats.Leases, leaseCount)
	}
	if stats.Resident != residentCount {
		return nil, badLedger("stats.resident %d != resident sectors %d", stats.Resident, residentCount)
	}
	if stats.Segments != int64(segmentSum) {
		return nil, badLedger("stats.segments %d != resident total %d", stats.Segments, segmentSum)
	}
	if stats.Registered < 0 || stats.Retired < 0 || stats.Grants < 0 || stats.Commits < 0 ||
		stats.Expiries < 0 || stats.Released < 0 || stats.Rejected < 0 ||
		stats.EpochAdvances < 0 || stats.Compares < 0 {
		return nil, badLedger("stats contain negative counters")
	}
	return prepared, nil
}

// ImportLedger replaces the whole planner state with a ledger after validating
// the complete payload. A malformed payload leaves the planner untouched.
func (p *SegmentLeasePlanner) ImportLedger(data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	prepared, err := decodeLedger(data)
	if err != nil {
		p.stats.Rejected++
		return err
	}

	p.sectors = prepared.sectors
	p.ring = prepared.ring
	p.token = prepared.token
	p.cursor = prepared.cursor
	p.weightSum = prepared.weightSum
	p.stats = prepared.stats
	return nil
}

// Reset returns the planner to an empty state with the current bounds.
func (p *SegmentLeasePlanner) Reset() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.sectors = make(map[string]*sectorRow)
	p.ring = nil
	p.token = 0
	p.cursor = 0
	p.weightSum = 0
	p.stats = PlanStats{}
	return nil
}

// AuditLedger checks that resident segments, outstanding leases, epochs and
// counters agree with each other.
func (p *SegmentLeasePlanner) AuditLedger() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if len(p.sectors) != len(p.ring) {
		return errors.New("segment ledger audit: sector map and ring sizes disagree")
	}
	if p.cursor < 0 || p.cursor > len(p.ring) {
		return errors.New("segment ledger audit: cursor out of range")
	}

	leaseCount := 0
	residentCount := 0
	segmentSum := 0
	weightSum := 0
	tokens := make(map[uint64]struct{})

	for i, row := range p.ring {
		if row.ringIndex != i {
			return fmt.Errorf("segment ledger audit: ring index mismatch for %q at %d", row.id, i)
		}
		indexed, ok := p.sectors[row.id]
		if !ok || indexed != row {
			return fmt.Errorf("segment ledger audit: sector %q missing from map", row.id)
		}
		if row.id == "" {
			return errors.New("segment ledger audit: empty sector id")
		}
		if row.class < 0 || row.class > maxSectorClass {
			return fmt.Errorf("segment ledger audit: sector %q bad class %d", row.id, row.class)
		}
		if row.weight <= 0 {
			return fmt.Errorf("segment ledger audit: sector %q bad weight %d", row.id, row.weight)
		}
		if row.epoch == 0 {
			return fmt.Errorf("segment ledger audit: sector %q zero epoch", row.id)
		}
		weightSum += row.weight

		if row.resident {
			residentCount++
			if row.segments <= 0 {
				return fmt.Errorf("segment ledger audit: resident sector %q has no segments", row.id)
			}
		} else if row.segments != 0 {
			return fmt.Errorf("segment ledger audit: non-resident sector %q holds segments", row.id)
		}
		segmentSum += row.segments

		if row.lease != nil {
			lease := row.lease
			leaseCount++
			if lease.Token == 0 {
				return fmt.Errorf("segment ledger audit: sector %q lease has zero token", row.id)
			}
			if _, dup := tokens[lease.Token]; dup {
				return fmt.Errorf("segment ledger audit: duplicate lease token %d", lease.Token)
			}
			tokens[lease.Token] = struct{}{}
			if lease.SectorID != row.id {
				return fmt.Errorf("segment ledger audit: lease sector mismatch for token %d", lease.Token)
			}
			if lease.Epoch != row.epoch {
				return fmt.Errorf("segment ledger audit: sector %q lease epoch %d != sector epoch %d",
					row.id, lease.Epoch, row.epoch)
			}
			if lease.Segments <= 0 || lease.Expiry <= lease.Frame {
				return fmt.Errorf("segment ledger audit: sector %q lease has invalid bounds", row.id)
			}
		}
	}

	if p.weightSum != weightSum {
		return fmt.Errorf("segment ledger audit: weight sum %d != %d", p.weightSum, weightSum)
	}
	if p.stats.Active != len(p.sectors) {
		return fmt.Errorf("segment ledger audit: active counter %d != sectors %d", p.stats.Active, len(p.sectors))
	}
	if p.stats.Leases != leaseCount {
		return fmt.Errorf("segment ledger audit: leases counter %d != outstanding %d", p.stats.Leases, leaseCount)
	}
	if p.stats.Resident != residentCount {
		return fmt.Errorf("segment ledger audit: resident counter %d != residents %d", p.stats.Resident, residentCount)
	}
	if p.stats.Segments != int64(segmentSum) {
		return fmt.Errorf("segment ledger audit: segments counter %d != total %d", p.stats.Segments, segmentSum)
	}
	return nil
}
