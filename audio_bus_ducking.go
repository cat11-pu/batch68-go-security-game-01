package task

import (
	"errors"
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
	view  TargetView
	lanes map[string]bool
}

// DuckGraph applies sidechain attenuation to target buses. Lanes are armed,
// triggered per block, held for their hold window and released over their
// release window.
type DuckGraph struct {
	limits DuckLimits

	mu      sync.Mutex
	epoch   uint64
	block   int
	targets map[string]*targetRow
	lanes   map[string]*LaneView
	stats   DuckStats
}

// NewDuckGraph builds an empty graph with the given bounds.
func NewDuckGraph(limits DuckLimits) *DuckGraph {
	return &DuckGraph{
		limits:  limits,
		epoch:   1,
		targets: make(map[string]*targetRow),
		lanes:   make(map[string]*LaneView),
	}
}

// ApplyLimits replaces the bounds without discarding the registered graph.
func (g *DuckGraph) ApplyLimits(limits DuckLimits) error {
	return errNotImplemented
}

// Limits returns the bounds the graph was built with.
func (g *DuckGraph) Limits() DuckLimits {
	return DuckLimits{}
}

// RegisterTarget records one bus that duck lanes may attenuate or use as a
// trigger source.
func (g *DuckGraph) RegisterTarget(bus string) (TargetView, error) {
	return TargetView{}, errNotImplemented
}

// RemoveTarget removes one bus that is not used by any duck lane.
func (g *DuckGraph) RemoveTarget(bus string) error {
	return errNotImplemented
}

// TargetInfo reports the public view of one target bus.
func (g *DuckGraph) TargetInfo(bus string) (TargetView, bool) {
	return TargetView{}, false
}

// ListTargets reports every target bus ordered by identifier.
func (g *DuckGraph) ListTargets() []TargetView {
	return nil
}
