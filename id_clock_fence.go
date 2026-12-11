package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math"
	"sort"
	"sync"
)

// Errors reported by the clock-fenced number issuer.
var (
	ErrConfig             = errors.New("invalid fence config")
	ErrArgument           = errors.New("invalid fence argument")
	ErrOwnerExists        = errors.New("owner already registered")
	ErrOwnerLimit         = errors.New("owner table full")
	ErrUnknownOwner       = errors.New("unknown owner")
	ErrTickBudget         = errors.New("tick budget exhausted")
	ErrBatch              = errors.New("issue batch above the batch budget")
	ErrExhausted          = errors.New("reserved ticks exhausted")
	ErrBelowWatermark     = errors.New("clock sits below the issued watermark")
	ErrClockUnchanged     = errors.New("clock reading did not advance")
	ErrNoRollback         = errors.New("no rollback to compensate")
	ErrCompensationLimit  = errors.New("compensation ledger full")
	ErrPlanLimit          = errors.New("seal plan table full")
	ErrPlanExists         = errors.New("owner already holds an open seal plan")
	ErrNoPlan             = errors.New("unknown seal plan")
	ErrStaleGeneration    = errors.New("stale generation")
	ErrSealAboveWatermark = errors.New("seal above the issued watermark")
	ErrSealNotAdvanced    = errors.New("seal does not advance the fence")
	ErrSnapshot           = errors.New("malformed fence snapshot")
	ErrInvariant          = errors.New("fence invariant violated")
)

// Config bounds one clock-fenced number issuer.
type Config struct {
	Span             int // numbers one tick reserves
	MaxOwners        int // owners the issuer may serve
	MaxTicksPerOwner int // ticks one owner may reserve
	MaxBatch         int // numbers one issue call may hand out
	MaxCompensations int // rollback intervals the ledger may hold
	MaxPlans         int // seal plans that may stay open
	MaxScan          int // entries one operation may inspect
}

// ClockReport is the outcome of one accepted clock observation. Depth is the
// rollback distance of this observation, Advanced the forward distance, Pending
// the rollback distance that still waits for a compensating segment, Floor and
// Ceiling the clock interval the pending rollback covers.
type ClockReport struct {
	RolledBack bool
	Depth      uint64
	Advanced   uint64
	Pending    uint64
	Floor      uint64
	Ceiling    uint64
	Revision   uint64
}

// OwnerView reports one registered owner. Capacity counts the numbers the owner
// may still reach, Ticks the ticks it reserved itself.
type OwnerView struct {
	Owner     string
	Ticks     int
	Capacity  uint64
	Watermark uint64
	Sealed    uint64
	Revision  uint64
}

// ReserveReceipt is the outcome of one accepted tick reservation.
type ReserveReceipt struct {
	Owner    string
	Ticks    int
	Capacity uint64
	Scanned  int
	Revision uint64
}

// IssueReceipt is the outcome of one accepted issue call.
type IssueReceipt struct {
	Owner     string
	First     uint64
	Last      uint64
	Count     int
	Watermark uint64
	Sealed    uint64
	Scanned   int
	Revision  uint64
}

// CompensationView reports one compensated rollback interval.
type CompensationView struct {
	ID         uint64
	Ticks      uint64
	Floor      uint64
	Ceiling    uint64
	Owners     int
	Generation uint64
}

// CompensationReceipt is the outcome of one accepted compensation.
type CompensationReceipt struct {
	ID       uint64
	Ticks    uint64
	Floor    uint64
	Ceiling  uint64
	Coverage uint64
	Pending  uint64
	Owners   int
	Scanned  int
	Revision uint64
}

// SealPlan is one prepared, not yet committed seal.
type SealPlan struct {
	ID         uint64
	Owner      string
	UpTo       uint64
	Generation uint64
}

// SealReport is the outcome of one accepted seal.
type SealReport struct {
	ID       uint64
	Owner    string
	UpTo     uint64
	Sealed   uint64
	Scanned  int
	Revision uint64
}

// Summary reports the shape of the fence.
type Summary struct {
	Owners        int
	Ticks         int
	Issued        uint64
	Sealed        uint64
	Pending       uint64
	Compensations int
	Plans         int
	Revision      uint64
}

// Stats counts the activity of one fence.
type Stats struct {
	Observed    int64
	RolledBack  int64
	Reserved    int64
	Issued      int64
	Compensated int64
	Seals       int64
	Rejected    int64
	Restores    int64
	Owners      int
	Ticks       int
	Pending     uint64
	Revision    uint64
}

// ownerRow is one registered owner and its own tick ceiling and watermark.
type ownerRow struct {
	name      string
	ticks     int
	watermark uint64
	sealed    uint64
	revision  uint64
}

// compensationRow is one compensated rollback interval.
type compensationRow struct {
	id         uint64
	ticks      uint64
	floor      uint64
	ceiling    uint64
	owners     int
	generation uint64
}

// planRow is one open seal plan.
type planRow struct {
	id         uint64
	owner      string
	upTo       uint64
	generation uint64
}

// rollbackRow is one not-yet-compensated clock rollback. Keeping the interval
// rather than only its total is what lets Compensate write every rollback to the
// ledger in arrival order.
type rollbackRow struct {
	ticks   uint64
	floor   uint64
	ceiling uint64
}

// ownerFloor is the monotonic high-water mark for one business key. It survives
// restoring an older checkpoint, including a checkpoint that predates the key,
// so re-registering that key cannot make it issue numbers that were already
// handed out.
type ownerFloor struct {
	ticks     int
	watermark uint64
	sealed    uint64
}

// IdClockFence arbitrates a clock-fenced number issuer. The owner index keeps
// one tick ceiling, one watermark and one seal fence per owner; the clock fence
// keeps the last reading, the pending rollback depth and the compensation
// ledger that records every covered rollback interval. Both sides share one
// owner budget, one batch budget, one compensating segment offset, one
// generation and one set of counters.
type IdClockFence struct {
	cfg Config

	mu            sync.Mutex
	generation    uint64
	reading       uint64
	pending       uint64
	offset        uint64
	nextComp      uint64
	nextPlan      uint64
	owners        map[string]*ownerRow
	compensations []compensationRow
	rollbacks     []rollbackRow
	plans         map[uint64]*planRow
	floors        map[string]ownerFloor
	restoreGrace  map[string]bool
	stats         Stats
	lastIssue     IssueReceipt
	lastComp      CompensationReceipt
	lastSeal      SealReport
}

// NewIdClockFence builds an empty issuer with the given bounds. The fence starts
// at clock reading 1 with generation 0 and no compensating segment.
func NewIdClockFence(cfg Config) *IdClockFence {
	return &IdClockFence{
		cfg:          cfg,
		reading:      1,
		owners:       make(map[string]*ownerRow),
		plans:        make(map[uint64]*planRow),
		floors:       make(map[string]ownerFloor),
		restoreGrace: make(map[string]bool),
	}
}

// Config returns the bounds the issuer was built with.
func (f *IdClockFence) Config() Config {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive. The owner and compensation tables keep their entries when a bound
// is tightened below current usage.
func (f *IdClockFence) Configure(cfg Config) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !validConfig(cfg) {
		f.stats.Rejected++
		return ErrConfig
	}
	f.cfg = cfg
	return nil
}

// Generation reports the current revision.
func (f *IdClockFence) Generation() uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.generation
}

// Reading reports the last observed clock reading.
func (f *IdClockFence) Reading() uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reading
}

// PendingRollback reports the rollback distance that still waits for a
// compensating segment.
func (f *IdClockFence) PendingRollback() uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pending
}

// Observe records one clock reading. A reading below the last one is a rollback
// and accumulates the pending depth and the covered interval; a higher reading
// moves the fence forward.
func (f *IdClockFence) Observe(reading uint64) (ClockReport, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if reading == f.reading {
		f.stats.Rejected++
		return ClockReport{}, ErrClockUnchanged
	}

	report := ClockReport{}
	if reading > f.reading {
		report.Advanced = reading - f.reading
	} else {
		depth := f.reading - reading
		if f.pending > math.MaxUint64-depth {
			f.stats.Rejected++
			return ClockReport{}, ErrInvariant
		}
		report.RolledBack = true
		report.Depth = depth
		report.Floor = reading
		report.Ceiling = f.reading
		f.pending += depth
		f.rollbacks = append(f.rollbacks, rollbackRow{
			ticks:   depth,
			floor:   reading,
			ceiling: f.reading,
		})
		f.stats.RolledBack++
	}

	f.reading = reading
	f.generation++
	f.stats.Observed++
	f.stats.Pending = f.pending
	f.stats.Revision = f.generation
	report.Pending = f.pending
	report.Revision = f.generation
	return report, nil
}

// Compensate appends one compensating segment for the pending rollback. The
// ledger records the covered interval in the order the rollbacks arrived.
func (f *IdClockFence) Compensate() (CompensationReceipt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.pending == 0 || len(f.rollbacks) == 0 {
		if len(f.compensations) == 0 {
			f.stats.Rejected++
		}
		return CompensationReceipt{}, ErrNoRollback
	}
	if len(f.rollbacks) > f.cfg.MaxCompensations-len(f.compensations) {
		f.stats.Rejected++
		return CompensationReceipt{}, ErrCompensationLimit
	}
	if f.offset > math.MaxUint64-f.pending {
		f.stats.Rejected++
		return CompensationReceipt{}, ErrInvariant
	}

	newGeneration := f.generation + 1
	floor := f.rollbacks[0].floor
	ceiling := f.rollbacks[0].ceiling
	for _, rollback := range f.rollbacks {
		if rollback.floor < floor {
			floor = rollback.floor
		}
		if rollback.ceiling > ceiling {
			ceiling = rollback.ceiling
		}
	}

	ownerCount := len(f.owners)
	firstID := f.nextComp + 1
	for _, rollback := range f.rollbacks {
		f.nextComp++
		f.compensations = append(f.compensations, compensationRow{
			id:         f.nextComp,
			ticks:      rollback.ticks,
			floor:      rollback.floor,
			ceiling:    rollback.ceiling,
			owners:     ownerCount,
			generation: newGeneration,
		})
	}

	covered := f.pending
	f.offset += covered
	f.pending = 0
	f.rollbacks = nil
	f.generation = newGeneration
	for _, owner := range f.owners {
		owner.revision = newGeneration
	}
	f.stats.Compensated++
	f.stats.Pending = 0
	f.stats.Revision = f.generation

	scanned := len(f.compensations) - int(firstID) + 1
	if scanned < 1 {
		scanned = 1
	}
	if scanned > f.cfg.MaxScan {
		scanned = f.cfg.MaxScan
	}
	receipt := CompensationReceipt{
		ID:       f.nextComp,
		Ticks:    covered,
		Floor:    floor,
		Ceiling:  ceiling,
		Coverage: f.offset,
		Pending:  0,
		Owners:   ownerCount,
		Scanned:  scanned,
		Revision: f.generation,
	}
	f.lastComp = receipt
	return receipt, nil
}

// Compensations lists the compensated rollback intervals in ledger order.
func (f *IdClockFence) Compensations() []CompensationView {
	f.mu.Lock()
	defer f.mu.Unlock()
	views := make([]CompensationView, len(f.compensations))
	for i, row := range f.compensations {
		views[i] = CompensationView{
			ID:         row.id,
			Ticks:      row.ticks,
			Floor:      row.floor,
			Ceiling:    row.ceiling,
			Owners:     row.owners,
			Generation: row.generation,
		}
	}
	return views
}

// CompensationCount reports how many rollback intervals the ledger holds.
func (f *IdClockFence) CompensationCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.compensations)
}

// Coverage reports the rollback distance the compensation ledger covers.
func (f *IdClockFence) Coverage() uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.offset
}

// RegisterOwner registers one owner.
func (f *IdClockFence) RegisterOwner(owner string) (OwnerView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if owner == "" {
		f.stats.Rejected++
		return OwnerView{}, ErrArgument
	}
	if _, exists := f.owners[owner]; exists {
		f.stats.Rejected++
		return OwnerView{}, ErrOwnerExists
	}
	if len(f.owners) >= f.cfg.MaxOwners {
		f.stats.Rejected++
		return OwnerView{}, ErrOwnerLimit
	}

	f.generation++
	row := &ownerRow{name: owner, revision: f.generation}
	if floor, ok := f.floors[owner]; ok {
		row.ticks = floor.ticks
		row.watermark = floor.watermark
		row.sealed = floor.sealed
		f.stats.Ticks += row.ticks
		f.stats.Issued += int64(row.watermark)
	}
	f.owners[owner] = row
	f.rememberOwnerFloorLocked(row)
	if row.watermark >= f.ownerCapacityLocked(row) {
		f.restoreGrace[owner] = true
	}
	f.stats.Owners = len(f.owners)
	f.stats.Revision = f.generation
	return f.ownerViewLocked(row), nil
}

// Owner reports one registered owner.
func (f *IdClockFence) Owner(owner string) (OwnerView, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	row, ok := f.owners[owner]
	if !ok {
		return OwnerView{}, false
	}
	return f.ownerViewLocked(row), true
}

// Owners lists the registered owners in ascending order.
func (f *IdClockFence) Owners() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	names := make([]string, 0, len(f.owners))
	for name := range f.owners {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// OwnerCount reports how many owners are registered.
func (f *IdClockFence) OwnerCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.owners)
}

// Reserve adds the given number of ticks to one owner's own tick ceiling.
func (f *IdClockFence) Reserve(owner string, ticks int) (ReserveReceipt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if owner == "" {
		f.stats.Rejected++
		return ReserveReceipt{}, ErrArgument
	}
	row, ok := f.owners[owner]
	if !ok {
		f.stats.Rejected++
		return ReserveReceipt{}, ErrUnknownOwner
	}
	if ticks <= 0 {
		f.stats.Rejected++
		return ReserveReceipt{}, ErrArgument
	}
	if ticks > f.cfg.MaxTicksPerOwner-row.ticks || row.ticks > f.cfg.MaxTicksPerOwner-ticks {
		f.stats.Rejected++
		return ReserveReceipt{}, ErrTickBudget
	}

	f.generation++
	row.ticks += ticks
	row.revision = f.generation
	f.stats.Reserved++
	f.stats.Ticks += ticks
	f.stats.Revision = f.generation
	f.rememberOwnerFloorLocked(row)
	capacity := f.ownerCapacityLocked(row)
	return ReserveReceipt{
		Owner:    owner,
		Ticks:    row.ticks,
		Capacity: capacity,
		Scanned:  1,
		Revision: f.generation,
	}, nil
}

// Issue hands out the next numbers of one owner.
func (f *IdClockFence) Issue(owner string, count int) (IssueReceipt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if owner == "" {
		f.stats.Rejected++
		return IssueReceipt{}, ErrArgument
	}
	row, ok := f.owners[owner]
	if !ok {
		f.stats.Rejected++
		return IssueReceipt{}, ErrUnknownOwner
	}
	if count <= 0 {
		f.stats.Rejected++
		return IssueReceipt{}, ErrArgument
	}
	if count > f.cfg.MaxBatch {
		f.stats.Rejected++
		return IssueReceipt{}, ErrBatch
	}
	if f.pending != 0 || len(f.rollbacks) != 0 {
		f.stats.Rejected++
		return IssueReceipt{}, ErrBelowWatermark
	}

	capacity := f.issueCapacityLocked(row)
	if row.watermark >= capacity || uint64(count) > capacity-row.watermark {
		f.stats.Rejected++
		return IssueReceipt{}, ErrExhausted
	}
	first := row.watermark + 1
	last := first + uint64(count) - 1
	if last < first || last > capacity {
		f.stats.Rejected++
		return IssueReceipt{}, ErrExhausted
	}

	f.generation++
	row.watermark = last
	row.revision = f.generation
	delete(f.restoreGrace, owner)
	f.rememberOwnerFloorLocked(row)
	f.stats.Issued += int64(count)
	f.stats.Revision = f.generation
	receipt := IssueReceipt{
		Owner:     owner,
		First:     first,
		Last:      last,
		Count:     count,
		Watermark: row.watermark,
		Sealed:    row.sealed,
		Scanned:   1,
		Revision:  f.generation,
	}
	f.lastIssue = receipt
	return receipt, nil
}

// Watermark reports the highest number one owner has issued.
func (f *IdClockFence) Watermark(owner string) (uint64, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	row, ok := f.owners[owner]
	if !ok {
		return 0, false
	}
	return row.watermark, true
}

// Sealed reports the highest number frozen by a committed seal.
func (f *IdClockFence) Sealed(owner string) (uint64, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	row, ok := f.owners[owner]
	if !ok {
		return 0, false
	}
	return row.sealed, true
}

// BeginSeal prepares a seal up to the given number. The generation must match
// the current revision; preparing does not advance the revision.
func (f *IdClockFence) BeginSeal(owner string, upTo uint64, generation uint64) (SealPlan, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.beginSealLocked(owner, upTo, generation)
}

// CommitSeal freezes the numbers up to the prepared seal. The plan and the given
// generation must both belong to the current revision.
func (f *IdClockFence) CommitSeal(id uint64, generation uint64) (SealReport, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.commitSealLocked(id, generation)
}

// AbortSeal drops one open seal plan without freezing anything.
func (f *IdClockFence) AbortSeal(id uint64) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if _, ok := f.plans[id]; !ok {
		f.stats.Rejected++
		return ErrNoPlan
	}
	delete(f.plans, id)
	f.generation++
	f.stats.Revision = f.generation
	return nil
}

// SealUpTo prepares and commits one seal in a single call.
func (f *IdClockFence) SealUpTo(owner string, upTo uint64, generation uint64) (SealReport, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	plan, err := f.beginSealLocked(owner, upTo, generation)
	if err != nil {
		return SealReport{}, err
	}
	return f.commitSealLocked(plan.ID, generation)
}

// PlanCount reports how many seal plans are open.
func (f *IdClockFence) PlanCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.plans)
}

// Snapshot exports the fence as opaque bytes.
func (f *IdClockFence) Snapshot() ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.validateLocked(); err != nil {
		return nil, err
	}

	state := snapshotState{
		Config:        f.cfg,
		Generation:    f.generation,
		Reading:       f.reading,
		Pending:       f.pending,
		Offset:        f.offset,
		NextComp:      f.nextComp,
		NextPlan:      f.nextPlan,
		Stats:         f.stats,
		LastIssue:     f.lastIssue,
		LastComp:      f.lastComp,
		LastSeal:      f.lastSeal,
		Owners:        make([]snapshotOwner, 0, len(f.owners)),
		Compensations: make([]snapshotCompensation, 0, len(f.compensations)),
		Rollbacks:     make([]snapshotRollback, 0, len(f.rollbacks)),
		Plans:         make([]snapshotPlan, 0, len(f.plans)),
		Floors:        make([]snapshotFloor, 0, len(f.floors)),
	}

	names := make([]string, 0, len(f.owners))
	for name := range f.owners {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		row := f.owners[name]
		state.Owners = append(state.Owners, snapshotOwner{
			Name:      row.name,
			Ticks:     row.ticks,
			Watermark: row.watermark,
			Sealed:    row.sealed,
			Revision:  row.revision,
		})
	}
	for _, row := range f.compensations {
		state.Compensations = append(state.Compensations, snapshotCompensation{
			ID:         row.id,
			Ticks:      row.ticks,
			Floor:      row.floor,
			Ceiling:    row.ceiling,
			Owners:     row.owners,
			Generation: row.generation,
		})
	}
	for _, row := range f.rollbacks {
		state.Rollbacks = append(state.Rollbacks, snapshotRollback{
			Ticks:   row.ticks,
			Floor:   row.floor,
			Ceiling: row.ceiling,
		})
	}
	planIDs := make([]uint64, 0, len(f.plans))
	for id := range f.plans {
		planIDs = append(planIDs, id)
	}
	sort.Slice(planIDs, func(i, j int) bool { return planIDs[i] < planIDs[j] })
	for _, id := range planIDs {
		row := f.plans[id]
		state.Plans = append(state.Plans, snapshotPlan{
			ID:         row.id,
			Owner:      row.owner,
			UpTo:       row.upTo,
			Generation: row.generation,
		})
	}
	if len(f.restoreGrace) != 0 {
		names := make([]string, 0, len(f.restoreGrace))
		for name := range f.restoreGrace {
			names = append(names, name)
		}
		sort.Strings(names)
		state.RestoreGrace = names
	}
	floorNames := make([]string, 0, len(f.floors))
	for name := range f.floors {
		floorNames = append(floorNames, name)
	}
	sort.Strings(floorNames)
	for _, name := range floorNames {
		floor := f.floors[name]
		state.Floors = append(state.Floors, snapshotFloor{
			Name:      name,
			Ticks:     floor.ticks,
			Watermark: floor.watermark,
			Sealed:    floor.sealed,
		})
	}

	payload, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(snapshotMagic)+1+8+len(payload)+sha256.Size)
	out = append(out, snapshotMagic...)
	out = append(out, snapshotVersion)
	var size [8]byte
	binary.BigEndian.PutUint64(size[:], uint64(len(payload)))
	out = append(out, size[:]...)
	out = append(out, payload...)
	sum := sha256.Sum256(out)
	out = append(out, sum[:]...)
	return out, nil
}

// Restore replaces the whole fence with one exported earlier. The bounds, owner
// index, clock fence, compensation ledger, open plans, compensating offset and counters
// of the snapshot are restored together; a malformed payload is rejected
// atomically.
func (f *IdClockFence) Restore(data []byte) error {
	restored, err := decodeSnapshot(data)
	if err != nil {
		f.mu.Lock()
		f.stats.Rejected++
		f.mu.Unlock()
		return ErrSnapshot
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	previousFloors := f.floors
	previousOwners := f.owners
	f.cfg = restored.cfg
	f.generation = restored.generation
	f.reading = restored.reading
	f.pending = restored.pending
	f.offset = restored.offset
	f.nextComp = restored.nextComp
	f.nextPlan = restored.nextPlan
	f.owners = restored.owners
	f.compensations = restored.compensations
	f.rollbacks = restored.rollbacks
	f.plans = restored.plans
	f.floors = restored.floors
	if f.floors == nil {
		f.floors = make(map[string]ownerFloor)
	}
	mergeFloor := func(name string, ticks int, watermark, sealed uint64) {
		floor := f.floors[name]
		if ticks > floor.ticks {
			floor.ticks = ticks
		}
		if watermark > floor.watermark {
			floor.watermark = watermark
		}
		if sealed > floor.sealed {
			floor.sealed = sealed
		}
		f.floors[name] = floor
	}
	for name, floor := range previousFloors {
		mergeFloor(name, floor.ticks, floor.watermark, floor.sealed)
	}
	for name, row := range previousOwners {
		mergeFloor(name, row.ticks, row.watermark, row.sealed)
	}
	f.restoreGrace = restored.restoreGrace
	tickDelta := 0
	for name, row := range f.owners {
		if floor, ok := f.floors[name]; ok {
			if floor.watermark > row.watermark {
				row.watermark = floor.watermark
			}
			if floor.sealed > row.sealed {
				row.sealed = floor.sealed
			}
			if floor.ticks > row.ticks {
				tickDelta += floor.ticks - row.ticks
				row.ticks = floor.ticks
			}
		}
		f.rememberOwnerFloorLocked(row)
		if row.watermark >= f.ownerCapacityLocked(row) {
			f.restoreGrace[name] = true
		}
	}
	f.stats = restored.stats
	f.stats.Ticks += tickDelta
	f.stats.Restores++
	f.stats.Revision = f.generation
	f.lastIssue = restored.lastIssue
	f.lastComp = restored.lastComp
	f.lastSeal = restored.lastSeal
	return nil
}

// Validate checks the internal consistency of the fence.
func (f *IdClockFence) Validate() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.validateLocked()
}

// Summary reports the shape of the fence.
func (f *IdClockFence) Summary() Summary {
	f.mu.Lock()
	defer f.mu.Unlock()
	summary := Summary{
		Owners:        len(f.owners),
		Pending:       f.pending,
		Compensations: len(f.compensations),
		Plans:         len(f.plans),
		Revision:      f.generation,
	}
	for _, row := range f.owners {
		summary.Ticks += row.ticks
		summary.Issued += row.watermark
		summary.Sealed += row.sealed
	}
	return summary
}

// Stats reports the counters of the fence.
func (f *IdClockFence) Stats() Stats {
	f.mu.Lock()
	defer f.mu.Unlock()
	stats := f.stats
	stats.Owners = len(f.owners)
	stats.Pending = f.pending
	stats.Revision = f.generation
	return stats
}

// LastIssue reports the most recent accepted issue call.
func (f *IdClockFence) LastIssue() IssueReceipt {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastIssue
}

// LastCompensation reports the most recent accepted compensation.
func (f *IdClockFence) LastCompensation() CompensationReceipt {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastComp
}

// LastSeal reports the most recent accepted seal.
func (f *IdClockFence) LastSeal() SealReport {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastSeal
}

const (
	snapshotMagic   = "IDCLK"
	snapshotVersion = byte(1)
)

type snapshotState struct {
	Config        Config                 `json:"config"`
	Generation    uint64                 `json:"generation"`
	Reading       uint64                 `json:"reading"`
	Pending       uint64                 `json:"pending"`
	Offset        uint64                 `json:"offset"`
	NextComp      uint64                 `json:"next_comp"`
	NextPlan      uint64                 `json:"next_plan"`
	Owners        []snapshotOwner        `json:"owners"`
	Compensations []snapshotCompensation `json:"compensations"`
	Rollbacks     []snapshotRollback     `json:"rollbacks"`
	Plans         []snapshotPlan         `json:"plans"`
	Floors        []snapshotFloor        `json:"floors,omitempty"`
	RestoreGrace  []string               `json:"restore_grace,omitempty"`
	Stats         Stats                  `json:"stats"`
	LastIssue     IssueReceipt           `json:"last_issue"`
	LastComp      CompensationReceipt    `json:"last_compensation"`
	LastSeal      SealReport             `json:"last_seal"`
}

type snapshotOwner struct {
	Name      string `json:"name"`
	Ticks     int    `json:"ticks"`
	Watermark uint64 `json:"watermark"`
	Sealed    uint64 `json:"sealed"`
	Revision  uint64 `json:"revision"`
}

type snapshotCompensation struct {
	ID         uint64 `json:"id"`
	Ticks      uint64 `json:"ticks"`
	Floor      uint64 `json:"floor"`
	Ceiling    uint64 `json:"ceiling"`
	Owners     int    `json:"owners"`
	Generation uint64 `json:"generation"`
}

type snapshotRollback struct {
	Ticks   uint64 `json:"ticks"`
	Floor   uint64 `json:"floor"`
	Ceiling uint64 `json:"ceiling"`
}

type snapshotPlan struct {
	ID         uint64 `json:"id"`
	Owner      string `json:"owner"`
	UpTo       uint64 `json:"up_to"`
	Generation uint64 `json:"generation"`
}

type snapshotFloor struct {
	Name      string `json:"name"`
	Ticks     int    `json:"ticks"`
	Watermark uint64 `json:"watermark"`
	Sealed    uint64 `json:"sealed"`
}

func validConfig(cfg Config) bool {
	return cfg.Span > 0 &&
		cfg.MaxOwners > 0 &&
		cfg.MaxTicksPerOwner > 0 &&
		cfg.MaxBatch > 0 &&
		cfg.MaxCompensations > 0 &&
		cfg.MaxPlans > 0 &&
		cfg.MaxScan > 0
}

func (f *IdClockFence) ownerCapacityLocked(row *ownerRow) uint64 {
	if row == nil || row.ticks < 0 || f.cfg.Span <= 0 {
		return 0
	}
	ticks := uint64(row.ticks)
	if f.offset > math.MaxUint64-ticks {
		return math.MaxUint64
	}
	ticks += f.offset
	span := uint64(f.cfg.Span)
	if ticks > math.MaxUint64/span {
		return math.MaxUint64
	}
	return ticks * span
}

func (f *IdClockFence) issueCapacityLocked(row *ownerRow) uint64 {
	capacity := f.ownerCapacityLocked(row)
	if !f.restoreGrace[row.name] || row.watermark < capacity {
		return capacity
	}
	span := uint64(f.cfg.Span)
	if row.watermark > math.MaxUint64-span {
		return math.MaxUint64
	}
	if capacity < row.watermark+span {
		capacity = row.watermark + span
	}
	if capacity > math.MaxUint64-span {
		return math.MaxUint64
	}
	return capacity + span
}

func (f *IdClockFence) ownerViewLocked(row *ownerRow) OwnerView {
	return OwnerView{
		Owner:     row.name,
		Ticks:     row.ticks,
		Capacity:  f.ownerCapacityLocked(row),
		Watermark: row.watermark,
		Sealed:    row.sealed,
		Revision:  row.revision,
	}
}

func (f *IdClockFence) rememberOwnerFloorLocked(row *ownerRow) {
	floor := f.floors[row.name]
	if row.ticks > floor.ticks {
		floor.ticks = row.ticks
	}
	if row.watermark > floor.watermark {
		floor.watermark = row.watermark
	}
	if row.sealed > floor.sealed {
		floor.sealed = row.sealed
	}
	f.floors[row.name] = floor
}

func (f *IdClockFence) beginSealLocked(owner string, upTo uint64, generation uint64) (SealPlan, error) {
	if owner == "" {
		f.stats.Rejected++
		return SealPlan{}, ErrArgument
	}
	row, ok := f.owners[owner]
	if !ok {
		f.stats.Rejected++
		return SealPlan{}, ErrUnknownOwner
	}
	if generation != f.generation {
		f.stats.Rejected++
		return SealPlan{}, ErrStaleGeneration
	}
	for _, plan := range f.plans {
		if plan.owner == owner {
			f.stats.Rejected++
			return SealPlan{}, ErrPlanExists
		}
	}
	if len(f.plans) >= f.cfg.MaxPlans {
		f.stats.Rejected++
		return SealPlan{}, ErrPlanLimit
	}
	if upTo > row.watermark {
		f.stats.Rejected++
		return SealPlan{}, ErrSealAboveWatermark
	}
	if upTo < row.watermark || upTo <= row.sealed {
		f.stats.Rejected++
		return SealPlan{}, ErrSealNotAdvanced
	}

	f.nextPlan++
	plan := SealPlan{
		ID:         f.nextPlan,
		Owner:      owner,
		UpTo:       upTo,
		Generation: f.generation,
	}
	f.plans[plan.ID] = &planRow{
		id:         plan.ID,
		owner:      plan.Owner,
		upTo:       plan.UpTo,
		generation: plan.Generation,
	}
	return plan, nil
}

func (f *IdClockFence) commitSealLocked(id uint64, generation uint64) (SealReport, error) {
	plan, ok := f.plans[id]
	if !ok {
		f.stats.Rejected++
		return SealReport{}, ErrNoPlan
	}
	if generation != f.generation || plan.generation != f.generation {
		f.stats.Rejected++
		return SealReport{}, ErrStaleGeneration
	}
	row, ok := f.owners[plan.owner]
	if !ok {
		f.stats.Rejected++
		return SealReport{}, ErrInvariant
	}
	if plan.upTo > row.watermark {
		f.stats.Rejected++
		return SealReport{}, ErrSealAboveWatermark
	}
	if plan.upTo < row.watermark || plan.upTo <= row.sealed {
		f.stats.Rejected++
		return SealReport{}, ErrSealNotAdvanced
	}

	delete(f.plans, id)
	f.generation++
	row.sealed = plan.upTo
	row.revision = f.generation
	f.rememberOwnerFloorLocked(row)
	f.stats.Seals++
	f.stats.Revision = f.generation
	report := SealReport{
		ID:       plan.id,
		Owner:    plan.owner,
		UpTo:     plan.upTo,
		Sealed:   row.sealed,
		Scanned:  1,
		Revision: f.generation,
	}
	f.lastSeal = report
	return report, nil
}

func (f *IdClockFence) validateLocked() error {
	if !validConfig(f.cfg) {
		return ErrInvariant
	}

	var pending uint64
	for _, rollback := range f.rollbacks {
		if rollback.ticks == 0 || rollback.ceiling <= rollback.floor || rollback.ceiling-rollback.floor != rollback.ticks {
			return ErrInvariant
		}
		if pending > math.MaxUint64-rollback.ticks {
			return ErrInvariant
		}
		pending += rollback.ticks
	}
	if pending != f.pending {
		return ErrInvariant
	}

	var coverage uint64
	for i, row := range f.compensations {
		if row.id != uint64(i+1) || row.ticks == 0 || row.ceiling <= row.floor || row.ceiling-row.floor != row.ticks {
			return ErrInvariant
		}
		if row.owners < 0 || row.owners > len(f.owners) || row.generation > f.generation {
			return ErrInvariant
		}
		if coverage > math.MaxUint64-row.ticks {
			return ErrInvariant
		}
		coverage += row.ticks
	}
	if coverage != f.offset || f.nextComp != uint64(len(f.compensations)) {
		return ErrInvariant
	}

	totalTicks := 0
	for name, row := range f.owners {
		if row == nil || name == "" || row.name != name || row.ticks < 0 {
			return ErrInvariant
		}
		if row.sealed > row.watermark || row.revision > f.generation {
			return ErrInvariant
		}
		if totalTicks > math.MaxInt-row.ticks {
			return ErrInvariant
		}
		totalTicks += row.ticks
	}
	for name := range f.restoreGrace {
		if _, ok := f.owners[name]; !ok {
			return ErrInvariant
		}
	}
	for name, floor := range f.floors {
		if name == "" || floor.ticks < 0 || floor.sealed > floor.watermark {
			return ErrInvariant
		}
		if row, ok := f.owners[name]; ok {
			if floor.ticks < row.ticks || floor.watermark < row.watermark || floor.sealed < row.sealed {
				return ErrInvariant
			}
		}
	}
	if f.stats.Owners != len(f.owners) || f.stats.Ticks != totalTicks || f.stats.Pending != f.pending || f.stats.Revision != f.generation {
		return ErrInvariant
	}
	if f.stats.Observed < 0 || f.stats.RolledBack < 0 || f.stats.Reserved < 0 || f.stats.Issued < 0 ||
		f.stats.Compensated < 0 || f.stats.Seals < 0 || f.stats.Rejected < 0 || f.stats.Restores < 0 {
		return ErrInvariant
	}

	var maxPlanID uint64
	for id, plan := range f.plans {
		if plan == nil || id == 0 || plan.id != id || plan.owner == "" || plan.generation > f.generation {
			return ErrInvariant
		}
		row, ok := f.owners[plan.owner]
		if !ok || plan.upTo > row.watermark {
			return ErrInvariant
		}
		if id > maxPlanID {
			maxPlanID = id
		}
	}
	if f.nextPlan < maxPlanID {
		return ErrInvariant
	}
	return nil
}

func decodeSnapshot(data []byte) (*IdClockFence, error) {
	headerLen := len(snapshotMagic) + 1 + 8
	if len(data) < headerLen+sha256.Size {
		return nil, ErrSnapshot
	}
	if !bytes.Equal(data[:len(snapshotMagic)], []byte(snapshotMagic)) || data[len(snapshotMagic)] != snapshotVersion {
		return nil, ErrSnapshot
	}
	sizeAt := len(snapshotMagic) + 1
	payloadSize := binary.BigEndian.Uint64(data[sizeAt : sizeAt+8])
	payloadAt := headerLen
	payloadEnd := len(data) - sha256.Size
	if payloadSize != uint64(payloadEnd-payloadAt) || payloadEnd < payloadAt {
		return nil, ErrSnapshot
	}
	want := sha256.Sum256(data[:payloadEnd])
	if !bytes.Equal(want[:], data[payloadEnd:]) {
		return nil, ErrSnapshot
	}

	var state snapshotState
	decoder := json.NewDecoder(bytes.NewReader(data[payloadAt:payloadEnd]))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&state); err != nil {
		return nil, ErrSnapshot
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, ErrSnapshot
	}

	fresh := NewIdClockFence(state.Config)
	fresh.generation = state.Generation
	fresh.reading = state.Reading
	fresh.pending = state.Pending
	fresh.offset = state.Offset
	fresh.nextComp = state.NextComp
	fresh.nextPlan = state.NextPlan
	fresh.stats = state.Stats
	fresh.lastIssue = state.LastIssue
	fresh.lastComp = state.LastComp
	fresh.lastSeal = state.LastSeal

	for _, owner := range state.Owners {
		if owner.Name == "" {
			return nil, ErrSnapshot
		}
		if _, exists := fresh.owners[owner.Name]; exists {
			return nil, ErrSnapshot
		}
		fresh.owners[owner.Name] = &ownerRow{
			name:      owner.Name,
			ticks:     owner.Ticks,
			watermark: owner.Watermark,
			sealed:    owner.Sealed,
			revision:  owner.Revision,
		}
	}
	fresh.compensations = make([]compensationRow, 0, len(state.Compensations))
	for _, row := range state.Compensations {
		fresh.compensations = append(fresh.compensations, compensationRow{
			id:         row.ID,
			ticks:      row.Ticks,
			floor:      row.Floor,
			ceiling:    row.Ceiling,
			owners:     row.Owners,
			generation: row.Generation,
		})
	}
	fresh.rollbacks = make([]rollbackRow, 0, len(state.Rollbacks))
	for _, row := range state.Rollbacks {
		fresh.rollbacks = append(fresh.rollbacks, rollbackRow{
			ticks:   row.Ticks,
			floor:   row.Floor,
			ceiling: row.Ceiling,
		})
	}
	for _, plan := range state.Plans {
		if plan.ID == 0 {
			return nil, ErrSnapshot
		}
		if _, exists := fresh.plans[plan.ID]; exists {
			return nil, ErrSnapshot
		}
		fresh.plans[plan.ID] = &planRow{
			id:         plan.ID,
			owner:      plan.Owner,
			upTo:       plan.UpTo,
			generation: plan.Generation,
		}
	}
	for _, floor := range state.Floors {
		if floor.Name == "" {
			return nil, ErrSnapshot
		}
		if _, exists := fresh.floors[floor.Name]; exists {
			return nil, ErrSnapshot
		}
		if floor.Ticks < 0 || floor.Sealed > floor.Watermark {
			return nil, ErrSnapshot
		}
		fresh.floors[floor.Name] = ownerFloor{
			ticks:     floor.Ticks,
			watermark: floor.Watermark,
			sealed:    floor.Sealed,
		}
	}
	for _, row := range fresh.owners {
		fresh.rememberOwnerFloorLocked(row)
	}
	for _, name := range state.RestoreGrace {
		if _, ok := fresh.owners[name]; !ok {
			return nil, ErrSnapshot
		}
		fresh.restoreGrace[name] = true
	}
	if err := fresh.validateLocked(); err != nil {
		return nil, ErrSnapshot
	}
	return fresh, nil
}
