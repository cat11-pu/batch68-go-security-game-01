package task

import (
	"errors"
	"sort"
	"strings"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the duck graph.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrInvalidLimits   = errors.New("invalid duck limits")
	ErrTargetExists    = errors.New("target bus already registered")
	ErrTargetMissing   = errors.New("target bus not registered")
	ErrTargetBusy      = errors.New("target bus still used by duck lanes")
	ErrTargetCapacity  = errors.New("target capacity exhausted")
	ErrLaneExists      = errors.New("duck lane already registered")
	ErrLaneMissing     = errors.New("duck lane not registered")
	ErrLaneCapacity    = errors.New("duck lane capacity exhausted")
	ErrDepthInvalid    = errors.New("duck depth invalid")
	ErrWindowInvalid   = errors.New("hold or release window invalid")
	ErrTriggerCycle    = errors.New("duck trigger cycle")
	ErrBlockRewind     = errors.New("block must not move backwards")
	ErrEpochStale      = errors.New("duck graph epoch is stale")
	ErrBadGraph        = errors.New("malformed duck graph")
)

// Duck lane phases.
const (
	PhaseIdle      = "idle"
	PhaseArmed     = "armed"
	PhaseHeld      = "held"
	PhaseReleasing = "releasing"
)

// DuckLimits bounds one duck graph. MaxDepthDB is the largest attenuation one
// lane may apply, MaxHoldBlocks the longest hold window and MaxReleaseBlocks
// the longest release window.
type DuckLimits struct {
	MaxTargets        int
	MaxLanes          int
	MaxDepthDB        int
	MaxHoldBlocks     int
	MaxReleaseBlocks  int
	MaxComparePerTick int
}

// TargetView is the externally visible state of one bus that receives ducking.
type TargetView struct {
	BusID        string
	Lanes        int
	Armed        int
	DuckDB       int
	UpdatedBlock int
	GraphEpoch   uint64
}

// LaneView is the externally visible state of one sidechain duck lane.
type LaneView struct {
	LaneID        string
	Source        string
	Target        string
	DepthDB       int
	HoldBlocks    int
	ReleaseBlocks int
	Armed         bool
	Phase         string
	Remaining     int
}

// DuckView is the attenuation one target bus receives in one block.
type DuckView struct {
	Target     string
	DuckDB     int
	Lanes      int
	Triggered  int
	Block      int
	GraphEpoch uint64
}

// DuckStats counts the activity of one duck graph.
type DuckStats struct {
	Targets  int   `json:"targets"`
	Lanes    int   `json:"lanes"`
	Added    int64 `json:"added"`
	Removed  int64 `json:"removed"`
	Arms     int64 `json:"arms"`
	Disarms  int64 `json:"disarms"`
	Triggers int64 `json:"triggers"`
	Ticks    int64 `json:"ticks"`
	Epochs   int64 `json:"epochs"`
	Rejected int64 `json:"rejected"`
	Cleared  int64 `json:"cleared"`
	Active   int   `json:"active"`
	Ducking  int   `json:"ducking"`
	Compares int64 `json:"compares"`
}

// targetRow keeps the lane membership of one target bus.
type targetRow struct {
	view          TargetView
	incoming      []string
	outgoing      []string
	armed         int
	active        int
	duck          int
	contributions map[int]int
}

// DuckGraph applies sidechain attenuation to target buses. Lanes are armed,
// triggered per block, held for their hold window and released over their
// release window.
type DuckGraph struct {
	limits DuckLimits

	mu           sync.Mutex
	epoch        uint64
	block        int
	targets      map[string]*targetRow
	lanes        map[string]*laneState
	active       map[string]struct{}
	sourceBlocks map[string]int
	stats        DuckStats
}

// NewDuckGraph builds an empty graph with the given bounds.
func NewDuckGraph(limits DuckLimits) *DuckGraph {
	return &DuckGraph{
		limits:       limits,
		epoch:        1,
		targets:      make(map[string]*targetRow),
		lanes:        make(map[string]*laneState),
		active:       make(map[string]struct{}),
		sourceBlocks: make(map[string]int),
	}
}

// ApplyLimits replaces the bounds without discarding the registered graph.
func (g *DuckGraph) ApplyLimits(limits DuckLimits) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validDuckLimits(limits) {
		g.stats.Rejected++
		return ErrInvalidLimits
	}
	g.limits = limits
	return nil
}

// Limits returns the bounds the graph was built with.
func (g *DuckGraph) Limits() DuckLimits {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.limits
}

// RegisterTarget records one bus that duck lanes may attenuate or use as a
// trigger source.
func (g *DuckGraph) RegisterTarget(bus string) (TargetView, error) {
	if strings.TrimSpace(bus) == "" {
		return TargetView{}, ErrInvalidArgument
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, exists := g.targets[bus]; exists {
		g.stats.Rejected++
		return TargetView{}, ErrTargetExists
	}
	if len(g.targets) >= g.limits.MaxTargets {
		g.stats.Rejected++
		return TargetView{}, ErrTargetCapacity
	}

	row := &targetRow{view: TargetView{BusID: bus, GraphEpoch: g.epoch}}
	g.targets[bus] = row
	return row.view, nil
}

// RemoveTarget removes one bus that is not used by any duck lane.
func (g *DuckGraph) RemoveTarget(bus string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	row, exists := g.targets[bus]
	if !exists {
		g.stats.Rejected++
		return ErrTargetMissing
	}
	if len(row.incoming) != 0 || len(row.outgoing) != 0 {
		g.stats.Rejected++
		return ErrTargetBusy
	}

	delete(g.targets, bus)
	delete(g.sourceBlocks, bus)
	g.stats.Removed++
	return nil
}

// TargetInfo reports the public view of one target bus.
func (g *DuckGraph) TargetInfo(bus string) (TargetView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	row, exists := g.targets[bus]
	if !exists {
		return TargetView{}, false
	}
	syncTargetViewLocked(g, row, -1)
	return row.view, true
}

// ListTargets reports every target bus ordered by identifier.
func (g *DuckGraph) ListTargets() []TargetView {
	g.mu.Lock()
	defer g.mu.Unlock()

	ids := make([]string, 0, len(g.targets))
	for bus := range g.targets {
		ids = append(ids, bus)
	}
	sort.Strings(ids)

	views := make([]TargetView, 0, len(ids))
	for _, bus := range ids {
		row := g.targets[bus]
		syncTargetViewLocked(g, row, -1)
		views = append(views, row.view)
	}
	return views
}
