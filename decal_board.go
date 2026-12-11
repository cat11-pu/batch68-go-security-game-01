package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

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

// surfaceRow keeps the live decals of one mounted surface.
type surfaceRow struct {
	view   SurfaceView
	decals map[string]*DecalView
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

// Limits returns the bounds the board was built with.
func (b *DecalBoard) Limits() BoardLimits {
	return BoardLimits{}
}

// Rebind replaces the board bounds without discarding live decals.
func (b *DecalBoard) Rebind(limits BoardLimits) error {
	return errNotImplemented
}

// MountSurface registers one surface with a fixed number of slots.
func (b *DecalBoard) MountSurface(id string, slots int) (SurfaceView, error) {
	return SurfaceView{}, errNotImplemented
}

// UnmountSurface drops a surface together with every decal queued on it.
func (b *DecalBoard) UnmountSurface(id string) (int, error) {
	return 0, errNotImplemented
}

// QueueDecal queues one decal on a surface and reserves its cell credit.
func (b *DecalBoard) QueueDecal(surface, decal string, cells, ttl int) (DecalView, error) {
	return DecalView{}, errNotImplemented
}

// BindSlot leases one slot of the surface to a queued decal.
func (b *DecalBoard) BindSlot(surface, decal string, slot int) (DecalView, error) {
	return DecalView{}, errNotImplemented
}

// MoveDecal moves one bound or projected decal to another free slot.
func (b *DecalBoard) MoveDecal(surface, decal string, slot int) (DecalView, error) {
	return DecalView{}, errNotImplemented
}

// Project commits every bound decal of a surface in one step.
func (b *DecalBoard) Project(surface string) (int, error) {
	return 0, errNotImplemented
}

// Fade removes one projected decal and releases its slot and cells.
func (b *DecalBoard) Fade(surface, decal string) (DecalView, error) {
	return DecalView{}, errNotImplemented
}

// AdvanceTick moves the board clock and expires decals whose lifetime ended.
func (b *DecalBoard) AdvanceTick(tick uint64) (int, error) {
	return 0, errNotImplemented
}

// SurfaceInfo reports one mounted surface.
func (b *DecalBoard) SurfaceInfo(id string) (SurfaceView, bool) {
	return SurfaceView{}, false
}

// DecalInfo reports one decal of one surface.
func (b *DecalBoard) DecalInfo(surface, decal string) (DecalView, bool) {
	return DecalView{}, false
}

// ListSurface reports every live decal of one surface by decal name.
func (b *DecalBoard) ListSurface(surface string) []DecalView {
	return nil
}

// ListSurfaces reports every mounted surface by identifier.
func (b *DecalBoard) ListSurfaces() []SurfaceView {
	return nil
}

// Counters reports the counters of the board.
func (b *DecalBoard) Counters() BoardCounters {
	return BoardCounters{}
}
