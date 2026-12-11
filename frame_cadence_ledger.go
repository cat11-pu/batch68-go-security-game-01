package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the frame cadence ledger.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrLaneExists      = errors.New("lane already open")
	ErrLaneMissing     = errors.New("lane not open")
	ErrLaneCap         = errors.New("lane capacity exhausted")
	ErrModeStale       = errors.New("stale display mode")
	ErrVsyncBehind     = errors.New("vsync does not advance the lane")
	ErrWindowClosed    = errors.New("present window already closed")
	ErrSlotOccupied    = errors.New("present slot already occupied")
	ErrWindowCap       = errors.New("present window capacity exhausted")
	ErrHoldBudget      = errors.New("hold budget exhausted")
	ErrBadLedger       = errors.New("malformed cadence ledger")
)

// Present window states.
const (
	WindowOpen      = "open"
	WindowFilled    = "filled"
	WindowPresented = "presented"
	WindowRepeated  = "repeated"
	WindowVoided    = "voided"
)

// CadenceConfig bounds one frame cadence ledger. MaxLanes is the number of
// display lanes, WindowsPerLane the per-lane present window count,
// MaxHoldVsyncs the longest explicit hold and MaxComparePerVsync the window
// records one advance may inspect.
type CadenceConfig struct {
	MaxLanes           int
	WindowsPerLane     int
	MaxHoldVsyncs      int
	MaxComparePerVsync int
}

// LaneView is the externally visible state of one display lane.
type LaneView struct {
	LaneID     string
	Mode       uint64
	Slots      int
	Vsync      int64
	Windows    int
	Filled     int
	Presented  int64
	Repeated   int64
	HoldBudget int
}

// WindowView is one present window on a lane's vsync timeline.
type WindowView struct {
	LaneID      string
	Index       int
	TargetVsync int64
	Frame       uint64
	State       string
	Holds       int
	Mode        uint64
	SubmittedAt int64
	PresentedAt int64
}

// CadenceStats counts the activity of one frame cadence ledger.
type CadenceStats struct {
	Lanes    int
	Opens    int64
	Closes   int64
	Submits  int64
	Advances int64
	Presents int64
	Repeats  int64
	Holds    int64
	Voids    int64
	Rejected int64
	Compares int64
}

// laneEntry keeps one lane and the windows on its vsync timeline.
type laneEntry struct {
	view        LaneView
	presentedTo uint64
	windows     map[int64]*WindowView
}

// FrameCadence keeps per-lane present windows aligned to the vsync timeline.
type FrameCadence struct {
	cfg   CadenceConfig
	mu    sync.Mutex
	lanes map[string]*laneEntry
	stats CadenceStats
}

// NewFrameCadence builds an empty ledger with the given bounds.
func NewFrameCadence(cfg CadenceConfig) *FrameCadence {
	return &FrameCadence{
		cfg:   cfg,
		lanes: make(map[string]*laneEntry),
	}
}

// ApplyLimits replaces the bounds without discarding open lanes.
func (c *FrameCadence) ApplyLimits(cfg CadenceConfig) error {
	return errNotImplemented
}

// Limits returns the bounds the ledger was built with.
func (c *FrameCadence) Limits() CadenceConfig {
	return c.cfg
}

// OpenLane opens one display lane at mode one with the given present slots.
func (c *FrameCadence) OpenLane(id string, slots int) (LaneView, error) {
	return LaneView{}, errNotImplemented
}

// CloseLane drops one lane and every window on it.
func (c *FrameCadence) CloseLane(id string) error {
	return errNotImplemented
}

// RebindDisplay switches one lane to a new display mode and slot count. Every
// pending window from the old mode becomes voided.
func (c *FrameCadence) RebindDisplay(id string, mode uint64, slots int) (LaneView, error) {
	return LaneView{}, errNotImplemented
}

// LaneInfo reports the public view of one lane.
func (c *FrameCadence) LaneInfo(id string) (LaneView, bool) {
	return LaneView{}, false
}

// ListLanes reports every open lane ordered by identifier.
func (c *FrameCadence) ListLanes() []LaneView {
	return nil
}

// WindowAt reports the window at one ordinal of a lane's vsync timeline.
func (c *FrameCadence) WindowAt(id string, index int) (WindowView, bool) {
	return WindowView{}, false
}

// PendingWindows reports how many submitted windows still wait to advance.
func (c *FrameCadence) PendingWindows(id string) int {
	return 0
}

// Stats reports the counters of the ledger.
func (c *FrameCadence) Stats() CadenceStats {
	return CadenceStats{}
}
