package task

import (
	"errors"
	"sort"
	"sync"
)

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

// hardMaxComparePerVsync is the absolute comparison budget promised by the
// ledger, even when a more permissive limit is configured.
const hardMaxComparePerVsync = 384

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

// windowNode is one window on the complete timeline. Pending nodes are also
// members of the lane's min-heap, which keeps AdvanceVsync independent of the
// amount of presented history.
type windowNode struct {
	view      WindowView
	heapIndex int
}

// windowHeap orders pending windows by their target vsync. heapIndex lets a
// held or moved window be repaired in place.
type windowHeap []*windowNode

func (h windowHeap) Len() int { return len(h) }

func (h windowHeap) Less(i, j int) bool {
	return h[i].view.TargetVsync < h[j].view.TargetVsync
}

func (h windowHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].heapIndex = i
	h[j].heapIndex = j
}

func (h *windowHeap) Push(value any) {
	node := value.(*windowNode)
	node.heapIndex = len(*h)
	*h = append(*h, node)
}

func (h *windowHeap) Pop() any {
	old := *h
	last := len(old) - 1
	node := old[last]
	old[last] = nil
	*h = old[:last]
	node.heapIndex = -1
	return node
}

// laneEntry keeps one lane and the windows on its vsync timeline.
type laneEntry struct {
	view         LaneView
	presentedTo  uint64
	hasPresented bool

	// order is the complete, target-vsync ordered timeline. windows indexes
	// the same nodes by target, while pending contains only windows that may
	// still be committed by an advance.
	order   []*windowNode
	windows map[int64]*windowNode
	frames  map[uint64]*windowNode
	pending windowHeap
	filled  int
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

func validLimits(cfg CadenceConfig) bool {
	return cfg.MaxLanes > 0 &&
		cfg.WindowsPerLane > 0 &&
		cfg.MaxHoldVsyncs > 0 &&
		cfg.MaxComparePerVsync > 0
}

func (c *FrameCadence) rejectLocked() {
	c.stats.Rejected++
}

func (c *FrameCadence) syncLaneCountLocked() {
	c.stats.Lanes = len(c.lanes)
}

// ApplyLimits replaces the bounds without discarding open lanes.
func (c *FrameCadence) ApplyLimits(cfg CadenceConfig) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !validLimits(cfg) || len(c.lanes) > cfg.MaxLanes {
		c.rejectLocked()
		return ErrInvalidArgument
	}
	for _, lane := range c.lanes {
		if lane.view.Slots > cfg.WindowsPerLane ||
			len(lane.order) > cfg.WindowsPerLane ||
			lane.view.HoldBudget > cfg.MaxHoldVsyncs {
			c.rejectLocked()
			return ErrInvalidArgument
		}
	}
	c.cfg = cfg
	return nil
}

// Limits returns the bounds the ledger was built with.
func (c *FrameCadence) Limits() CadenceConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

func newLaneEntry(id string, slots, holdBudget int) *laneEntry {
	return &laneEntry{
		view: LaneView{
			LaneID:     id,
			Mode:       1,
			Slots:      slots,
			HoldBudget: holdBudget,
		},
		windows: make(map[int64]*windowNode),
		frames:  make(map[uint64]*windowNode),
	}
}

// OpenLane opens one display lane at mode one with the given present slots.
func (c *FrameCadence) OpenLane(id string, slots int) (LaneView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if id == "" || slots <= 0 || slots > c.cfg.WindowsPerLane || !validLimits(c.cfg) {
		c.rejectLocked()
		return LaneView{}, ErrInvalidArgument
	}
	if _, exists := c.lanes[id]; exists {
		c.rejectLocked()
		return LaneView{}, ErrLaneExists
	}
	if len(c.lanes) >= c.cfg.MaxLanes {
		c.rejectLocked()
		return LaneView{}, ErrLaneCap
	}

	lane := newLaneEntry(id, slots, c.cfg.MaxHoldVsyncs)
	c.lanes[id] = lane
	c.stats.Opens++
	c.syncLaneCountLocked()
	return lane.view, nil
}

// CloseLane drops one lane and every window on it.
func (c *FrameCadence) CloseLane(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if _, exists := c.lanes[id]; !exists {
		c.rejectLocked()
		return ErrLaneMissing
	}
	delete(c.lanes, id)
	c.stats.Closes++
	c.syncLaneCountLocked()
	return nil
}

// RebindDisplay switches one lane to a new display mode and slot count. Every
// pending window from the old mode becomes voided.
func (c *FrameCadence) RebindDisplay(id string, mode uint64, slots int) (LaneView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	lane, exists := c.lanes[id]
	if !exists {
		c.rejectLocked()
		return LaneView{}, ErrLaneMissing
	}
	if mode == 0 || slots <= 0 || slots > c.cfg.WindowsPerLane {
		c.rejectLocked()
		return LaneView{}, ErrInvalidArgument
	}
	if mode == lane.view.Mode {
		lane.view.Slots = slots
		return lane.view, nil
	}

	for _, node := range lane.pending {
		if node.view.State == WindowFilled {
			lane.filled--
		}
		node.view.State = WindowVoided
		node.heapIndex = -1
		c.stats.Voids++
	}
	lane.pending = nil
	lane.filled = 0
	lane.view.Filled = 0
	lane.view.Mode = mode
	lane.view.Slots = slots
	return lane.view, nil
}

// LaneInfo reports the public view of one lane.
func (c *FrameCadence) LaneInfo(id string) (LaneView, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	lane, exists := c.lanes[id]
	if !exists {
		return LaneView{}, false
	}
	return lane.view, true
}

// ListLanes reports every open lane ordered by identifier.
func (c *FrameCadence) ListLanes() []LaneView {
	c.mu.Lock()
	defer c.mu.Unlock()

	ids := make([]string, 0, len(c.lanes))
	for id := range c.lanes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	views := make([]LaneView, 0, len(ids))
	for _, id := range ids {
		views = append(views, c.lanes[id].view)
	}
	return views
}

// WindowAt reports the window at one ordinal of a lane's vsync timeline.
func (c *FrameCadence) WindowAt(id string, index int) (WindowView, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	lane, exists := c.lanes[id]
	if !exists || index < 0 || index >= len(lane.order) {
		return WindowView{}, false
	}
	return lane.order[index].view, true
}

// PendingWindows reports how many submitted windows still wait to advance.
func (c *FrameCadence) PendingWindows(id string) int {
	c.mu.Lock()
	defer c.mu.Unlock()

	lane, exists := c.lanes[id]
	if !exists {
		return 0
	}
	return len(lane.pending)
}

// Stats reports the counters of the ledger.
func (c *FrameCadence) Stats() CadenceStats {
	c.mu.Lock()
	defer c.mu.Unlock()

	stats := c.stats
	stats.Lanes = len(c.lanes)
	return stats
}

// insertOrder inserts a node at its target-vsync position and repairs the
// ordinal indexes that follow it.
func (lane *laneEntry) insertOrder(node *windowNode) {
	index := sort.Search(len(lane.order), func(i int) bool {
		return lane.order[i].view.TargetVsync >= node.view.TargetVsync
	})
	lane.order = append(lane.order, nil)
	copy(lane.order[index+1:], lane.order[index:])
	lane.order[index] = node
	node.view.Index = index
	for i := index + 1; i < len(lane.order); i++ {
		lane.order[i].view.Index = i
	}
	lane.windows[node.view.TargetVsync] = node
	lane.view.Windows = len(lane.order)
}

// removeOrder removes a node from the complete timeline.
func (lane *laneEntry) removeOrder(index int) *windowNode {
	node := lane.order[index]
	copy(lane.order[index:], lane.order[index+1:])
	lane.order[len(lane.order)-1] = nil
	lane.order = lane.order[:len(lane.order)-1]
	for i := index; i < len(lane.order); i++ {
		lane.order[i].view.Index = i
	}
	lane.view.Windows = len(lane.order)
	return node
}

func (lane *laneEntry) samePendingTarget(target int64, except *windowNode) bool {
	node, exists := lane.windows[target]
	return exists && node != except
}
