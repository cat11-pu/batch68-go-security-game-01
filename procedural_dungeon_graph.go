package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while generating and committing a dungeon layout.
var (
	ErrInvalidConfig      = errors.New("invalid dungeon config")
	ErrGenerationRejected = errors.New("dungeon generation rejected")
	ErrNotGenerated       = errors.New("dungeon not generated")
	ErrBadSnapshot        = errors.New("bad dungeon snapshot")
)

// RoomKind classifies one room of the generated graph.
type RoomKind int

const (
	RoomEntry RoomKind = iota
	RoomBoss
	RoomKey
	RoomLock
	RoomNormal
	RoomBranch
	roomKindCount
)

// String renders the room kind for diagnostics.
func (k RoomKind) String() string {
	switch k {
	case RoomEntry:
		return "entry"
	case RoomBoss:
		return "boss"
	case RoomKey:
		return "key"
	case RoomLock:
		return "lock"
	case RoomNormal:
		return "normal"
	case RoomBranch:
		return "branch"
	default:
		return "unknown"
	}
}

// Cell is one grid coordinate.
type Cell struct {
	X int
	Y int
}

// Room is one generated room. Lock rooms record the key room that opens them.
type Room struct {
	ID     int
	Kind   RoomKind
	At     Cell
	KeyFor int
}

// Edge is one undirected adjacency between two rooms.
type Edge struct {
	From int
	To   int
}

// DungeonLayout is one complete, verified layout.
type DungeonLayout struct {
	Seed     int64
	Version  int
	Rooms    []Room
	Edges    []Edge
	Path     []int
	Degraded bool
	Digest   string
}

// DungeonConfig bounds one generator instance.
type DungeonConfig struct {
	Seed          int64
	Version       int
	Width         int
	Height        int
	RoomCount     int
	BranchCount   int
	KeyCount      int
	AttemptBudget int
}

// DungeonStats reports cumulative generator counters.
type DungeonStats struct {
	Generations int
	Attempts    int
	Rollbacks   int
	Degrades    int
	Rejections  int
}

// ProceduralDungeonGraph owns the deterministic room graph generator.
type ProceduralDungeonGraph struct {
	mu        sync.Mutex
	cfg       DungeonConfig
	layout    DungeonLayout
	committed bool
	attempts  int
	stats     DungeonStats
}

// NewProceduralDungeonGraph validates the bounds and returns an empty ledger.
func NewProceduralDungeonGraph(cfg DungeonConfig) (*ProceduralDungeonGraph, error) {
	return nil, errNotImplemented
}

// Config returns the bounds this ledger was built with.
func (d *ProceduralDungeonGraph) Config() DungeonConfig {
	return DungeonConfig{}
}

// Generate builds, verifies and atomically commits one layout.
func (d *ProceduralDungeonGraph) Generate() (DungeonLayout, error) {
	return DungeonLayout{}, errNotImplemented
}

// Layout returns a copy of the committed layout, if any.
func (d *ProceduralDungeonGraph) Layout() (DungeonLayout, bool) {
	return DungeonLayout{}, false
}

// Room returns one room of the committed layout by identifier.
func (d *ProceduralDungeonGraph) Room(id int) (Room, bool) {
	return Room{}, false
}

// Edges returns the committed adjacency in canonical order.
func (d *ProceduralDungeonGraph) Edges() []Edge {
	return nil
}

// CriticalPath returns the ordered room identifiers of the main path.
func (d *ProceduralDungeonGraph) CriticalPath() []int {
	return nil
}

// QuotaRemaining reports the unfilled room quota per kind.
func (d *ProceduralDungeonGraph) QuotaRemaining() []int {
	return nil
}

// AttemptsUsed returns the placement attempts spent by the last generation.
func (d *ProceduralDungeonGraph) AttemptsUsed() int {
	return 0
}

// Digest returns the committed layout digest, or the empty string.
func (d *ProceduralDungeonGraph) Digest() string {
	return ""
}

// Verify re-checks the committed layout invariants.
func (d *ProceduralDungeonGraph) Verify() error {
	return errNotImplemented
}

// Stats reports cumulative generator counters.
func (d *ProceduralDungeonGraph) Stats() DungeonStats {
	return DungeonStats{}
}

// Snapshot exports the full generator state.
func (d *ProceduralDungeonGraph) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the full generator state from a snapshot.
func (d *ProceduralDungeonGraph) Restore(data []byte) error {
	return errNotImplemented
}
