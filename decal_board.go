package task

import (
	"errors"
	"sort"
	"sync"
)

// Errors reported by the decal projection board.
var (
	ErrInvalidArgument   = errors.New("invalid argument")
	ErrInvalidLimits     = errors.New("invalid limits")
	ErrBadBoard          = errors.New("malformed board ledger")
	ErrSurfaceMissing    = errors.New("surface not mounted")
	ErrSurfaceExists     = errors.New("surface already mounted")
	ErrSurfaceCap        = errors.New("surface capacity exhausted")
	ErrSlotRange         = errors.New("slot index outside the surface")
	ErrCellCount         = errors.New("decal cell count out of range")
	ErrDecalExists       = errors.New("decal already queued")
	ErrDecalMissing      = errors.New("decal not found")
	ErrDecalBound        = errors.New("decal already bound")
	ErrDecalUnbound      = errors.New("decal not bound to a slot")
	ErrDecalNotProjected = errors.New("decal not projected")
	ErrQueueFull         = errors.New("surface queue capacity exhausted")
	ErrCellBudget        = errors.New("decal cell budget exceeded")
	ErrSlotLeased        = errors.New("decal slot already leased")
	ErrTickWentBack      = errors.New("tick moved backwards")
)

// Decal lifecycle states.
const (
	DecalQueued    = "queued"
	DecalBound     = "bound"
	DecalProjected = "projected"
	DecalFaded     = "faded"
)

// BoardLimits bounds one decal projection board. MaxScanPerQueue is the number
// of same-surface decal records one enqueue may inspect.
type BoardLimits struct {
	MaxSurfaces     int
	MaxSlots        int
	MaxCells        int
	MaxPending      int
	MaxScanPerQueue int
}

// SurfaceView is the externally visible state of one mounted surface.
type SurfaceView struct {
	ID    string
	Slots int
	Live  int
	Cells int
}

// DecalView is the externally visible state of one decal.
type DecalView struct {
	Surface    string
	Decal      string
	Cells      int
	Slot       int
	State      string
	QueuedTick uint64
	Expires    uint64
}

// BoardCounters counts the activity of one board.
type BoardCounters struct {
	Mounts    int64 `json:"mounts"`
	Queues    int64 `json:"queues"`
	Binds     int64 `json:"binds"`
	Projects  int64 `json:"projects"`
	Fades     int64 `json:"fades"`
	Expires   int64 `json:"expires"`
	Moves     int64 `json:"moves"`
	Unmounts  int64 `json:"unmounts"`
	Rejected  int64 `json:"rejected"`
	Stale     int64 `json:"stale"`
	CellsUsed int   `json:"cells_used"`
	Live      int   `json:"live"`
	Scans     int64 `json:"scans"`
}

type decalRecord struct {
	view DecalView
}

// surfaceRow keeps the live decals of one mounted surface. slots is the slot
// lease ledger; every non-nil entry is the same record stored in decals.
type surfaceRow struct {
	view   SurfaceView
	decals map[string]*decalRecord
	slots  []*decalRecord
}

// DecalBoard queues decals on mounted surfaces, leases one slot per decal and
// tracks the cell budget of the whole board.
type DecalBoard struct {
	limits BoardLimits

	mu       sync.Mutex
	tick     uint64
	surfaces map[string]*surfaceRow
	counters BoardCounters
}

// NewDecalBoard builds an empty board with the given bounds.
func NewDecalBoard(limits BoardLimits) *DecalBoard {
	return &DecalBoard{
		limits:   limits,
		surfaces: make(map[string]*surfaceRow),
	}
}

func validBoardLimits(limits BoardLimits) bool {
	return limits.MaxSurfaces > 0 &&
		limits.MaxSlots > 0 &&
		limits.MaxCells > 0 &&
		limits.MaxPending > 0 &&
		limits.MaxScanPerQueue > 0
}

func addTTL(tick uint64, ttl int) uint64 {
	expires := tick + uint64(ttl)
	if expires < tick {
		return ^uint64(0)
	}
	return expires
}

func (b *DecalBoard) rejectLocked(err error) error {
	b.counters.Rejected++
	return err
}

func (b *DecalBoard) cellsUsedLocked() int {
	return b.counters.CellsUsed
}

func (b *DecalBoard) removeDecalLocked(row *surfaceRow, name string) *decalRecord {
	record := row.decals[name]
	if record == nil {
		return nil
	}
	if record.view.Slot >= 0 &&
		record.view.Slot < len(row.slots) &&
		row.slots[record.view.Slot] == record {
		row.slots[record.view.Slot] = nil
	}
	delete(row.decals, name)
	row.view.Live--
	row.view.Cells -= record.view.Cells
	b.counters.Live--
	b.counters.CellsUsed -= record.view.Cells
	return record
}

func sortedSurfaceIDs(surfaces map[string]*surfaceRow) []string {
	ids := make([]string, 0, len(surfaces))
	for id := range surfaces {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func sortedDecalNames(row *surfaceRow) []string {
	names := make([]string, 0, len(row.decals))
	for name := range row.decals {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Limits returns the bounds the board was built with.
func (b *DecalBoard) Limits() BoardLimits {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.limits
}

// Rebind replaces the board bounds without discarding live decals.
func (b *DecalBoard) Rebind(limits BoardLimits) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !validBoardLimits(limits) {
		return b.rejectLocked(ErrInvalidLimits)
	}
	if len(b.surfaces) > limits.MaxSurfaces {
		return b.rejectLocked(ErrSurfaceCap)
	}
	for _, row := range b.surfaces {
		if row.view.Slots > limits.MaxSlots {
			return b.rejectLocked(ErrSlotRange)
		}
		if len(row.decals) > limits.MaxPending {
			return b.rejectLocked(ErrQueueFull)
		}
	}
	if used := b.cellsUsedLocked(); used > limits.MaxCells {
		return b.rejectLocked(ErrCellBudget)
	}

	b.limits = limits
	return nil
}

// MountSurface registers one surface with a fixed number of slots.
func (b *DecalBoard) MountSurface(id string, slots int) (SurfaceView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if id == "" {
		return SurfaceView{}, b.rejectLocked(ErrInvalidArgument)
	}
	if slots <= 0 || slots > b.limits.MaxSlots {
		return SurfaceView{}, b.rejectLocked(ErrSlotRange)
	}
	if _, exists := b.surfaces[id]; exists {
		return SurfaceView{}, b.rejectLocked(ErrSurfaceExists)
	}
	if len(b.surfaces) >= b.limits.MaxSurfaces {
		return SurfaceView{}, b.rejectLocked(ErrSurfaceCap)
	}

	row := &surfaceRow{
		view: SurfaceView{
			ID:    id,
			Slots: slots,
		},
		decals: make(map[string]*decalRecord),
		slots:  make([]*decalRecord, slots),
	}
	b.surfaces[id] = row
	b.counters.Mounts++
	return row.view, nil
}

// UnmountSurface drops a surface together with every decal queued on it.
func (b *DecalBoard) UnmountSurface(id string) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	row, exists := b.surfaces[id]
	if !exists {
		return 0, b.rejectLocked(ErrSurfaceMissing)
	}
	removed := len(row.decals)
	b.counters.Live -= removed
	b.counters.CellsUsed -= row.view.Cells
	delete(b.surfaces, id)
	b.counters.Unmounts++
	return removed, nil
}

// QueueDecal queues one decal on a surface and reserves its cell credit.
func (b *DecalBoard) QueueDecal(surfaceID, decalID string, cells, ttl int) (DecalView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	row, exists := b.surfaces[surfaceID]
	if !exists {
		return DecalView{}, b.rejectLocked(ErrSurfaceMissing)
	}
	if decalID == "" {
		return DecalView{}, b.rejectLocked(ErrInvalidArgument)
	}
	if cells <= 0 {
		return DecalView{}, b.rejectLocked(ErrCellCount)
	}
	if ttl < 0 {
		return DecalView{}, b.rejectLocked(ErrInvalidArgument)
	}

	if _, exists := row.decals[decalID]; exists {
		b.counters.Scans++
		return DecalView{}, b.rejectLocked(ErrDecalExists)
	}
	b.counters.Scans++

	if len(row.decals) >= b.limits.MaxPending {
		return DecalView{}, b.rejectLocked(ErrQueueFull)
	}
	if used := b.cellsUsedLocked(); used+cells > b.limits.MaxCells {
		return DecalView{}, b.rejectLocked(ErrCellBudget)
	}

	view := DecalView{
		Surface:    surfaceID,
		Decal:      decalID,
		Cells:      cells,
		Slot:       -1,
		State:      DecalQueued,
		QueuedTick: b.tick,
		Expires:    addTTL(b.tick, ttl),
	}
	row.decals[decalID] = &decalRecord{view: view}
	row.view.Live++
	row.view.Cells += cells
	b.counters.Live++
	b.counters.CellsUsed += cells
	b.counters.Queues++
	return view, nil
}

// BindSlot leases one slot of the surface to a queued decal.
func (b *DecalBoard) BindSlot(surfaceID, decalID string, slot int) (DecalView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	row, exists := b.surfaces[surfaceID]
	if !exists {
		return DecalView{}, b.rejectLocked(ErrSurfaceMissing)
	}
	record := row.decals[decalID]
	if record == nil {
		return DecalView{}, b.rejectLocked(ErrDecalMissing)
	}
	if record.view.State != DecalQueued {
		return DecalView{}, b.rejectLocked(ErrDecalBound)
	}
	if slot < 0 || slot >= row.view.Slots {
		return DecalView{}, b.rejectLocked(ErrSlotRange)
	}
	if row.slots[slot] != nil {
		return DecalView{}, b.rejectLocked(ErrSlotLeased)
	}

	record.view.Slot = slot
	record.view.State = DecalBound
	row.slots[slot] = record
	b.counters.Binds++
	return record.view, nil
}

// MoveDecal moves one bound or projected decal to another free slot.
func (b *DecalBoard) MoveDecal(surfaceID, decalID string, slot int) (DecalView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	row, exists := b.surfaces[surfaceID]
	if !exists {
		return DecalView{}, b.rejectLocked(ErrSurfaceMissing)
	}
	record := row.decals[decalID]
	if record == nil {
		return DecalView{}, b.rejectLocked(ErrDecalMissing)
	}
	if record.view.State == DecalQueued || record.view.Slot < 0 {
		return DecalView{}, b.rejectLocked(ErrDecalUnbound)
	}
	if slot < 0 || slot >= row.view.Slots {
		return DecalView{}, b.rejectLocked(ErrSlotRange)
	}
	if occupant := row.slots[slot]; occupant != nil && occupant != record {
		return DecalView{}, b.rejectLocked(ErrSlotLeased)
	}

	if record.view.Slot != slot {
		row.slots[record.view.Slot] = nil
		row.slots[slot] = record
		record.view.Slot = slot
	}
	b.counters.Moves++
	return record.view, nil
}

// Project commits every currently bound decal of a surface in one step.
func (b *DecalBoard) Project(surfaceID string) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	row, exists := b.surfaces[surfaceID]
	if !exists {
		return 0, b.rejectLocked(ErrSurfaceMissing)
	}

	for _, record := range row.decals {
		if record.view.State == DecalQueued {
			return 0, b.rejectLocked(ErrDecalUnbound)
		}
	}

	committed := 0
	for _, record := range row.decals {
		if record.view.State == DecalBound {
			record.view.State = DecalProjected
			committed++
		}
	}
	b.counters.Projects += int64(committed)
	return committed, nil
}

// Fade removes one projected decal and releases its slot and cells.
func (b *DecalBoard) Fade(surfaceID, decalID string) (DecalView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	row, exists := b.surfaces[surfaceID]
	if !exists {
		return DecalView{}, b.rejectLocked(ErrSurfaceMissing)
	}
	record := row.decals[decalID]
	if record == nil {
		return DecalView{}, b.rejectLocked(ErrDecalMissing)
	}
	if record.view.State != DecalProjected {
		return DecalView{}, b.rejectLocked(ErrDecalNotProjected)
	}

	result := record.view
	result.State = DecalFaded
	b.removeDecalLocked(row, decalID)
	b.counters.Fades++
	return result, nil
}

// AdvanceTick moves the board clock and expires decals whose lifetime ended.
func (b *DecalBoard) AdvanceTick(tick uint64) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if tick < b.tick {
		b.counters.Stale++
		return 0, b.rejectLocked(ErrTickWentBack)
	}
	b.tick = tick

	expired := 0
	for _, row := range b.surfaces {
		for name, record := range row.decals {
			if record.view.Expires <= tick {
				b.removeDecalLocked(row, name)
				expired++
			}
		}
	}
	b.counters.Expires += int64(expired)
	return expired, nil
}

// SurfaceInfo reports one mounted surface.
func (b *DecalBoard) SurfaceInfo(id string) (SurfaceView, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	row, exists := b.surfaces[id]
	if !exists {
		return SurfaceView{}, false
	}
	return row.view, true
}

// DecalInfo reports one decal of one surface.
func (b *DecalBoard) DecalInfo(surfaceID, decalID string) (DecalView, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	row, exists := b.surfaces[surfaceID]
	if !exists {
		return DecalView{}, false
	}
	record, exists := row.decals[decalID]
	if !exists {
		return DecalView{}, false
	}
	return record.view, true
}

// ListSurface reports every live decal of one surface by decal name.
func (b *DecalBoard) ListSurface(surfaceID string) []DecalView {
	b.mu.Lock()
	defer b.mu.Unlock()

	row, exists := b.surfaces[surfaceID]
	if !exists {
		return []DecalView{}
	}
	names := sortedDecalNames(row)
	views := make([]DecalView, 0, len(names))
	for _, name := range names {
		views = append(views, row.decals[name].view)
	}
	return views
}

// ListSurfaces reports every mounted surface by identifier.
func (b *DecalBoard) ListSurfaces() []SurfaceView {
	b.mu.Lock()
	defer b.mu.Unlock()

	ids := sortedSurfaceIDs(b.surfaces)
	views := make([]SurfaceView, 0, len(ids))
	for _, id := range ids {
		views = append(views, b.surfaces[id].view)
	}
	return views
}

// Counters reports the counters of the board.
func (b *DecalBoard) Counters() BoardCounters {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.counters
}
