package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the CoC ladder.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrInvalidSpec     = errors.New("invalid ladder spec")
	ErrBadTables       = errors.New("malformed ladder tables")
	ErrLensMissing     = errors.New("lens not attached")
	ErrLensExists      = errors.New("lens already attached")
	ErrLensCap         = errors.New("lens capacity exhausted")
	ErrStopMissing     = errors.New("lens stop outside the ladder")
	ErrMarkMissing     = errors.New("focus mark not found")
	ErrMarkOrder       = errors.New("focus mark frame out of order")
	ErrMarkCap         = errors.New("focus mark capacity exhausted")
	ErrDepthRange      = errors.New("depth outside the configured range")
	ErrFocusRewind     = errors.New("focus cursor cannot move backwards")
	ErrTileCap         = errors.New("tile capacity exhausted")
	ErrTileMissing     = errors.New("tile not graded")
	ErrGradeRepeat     = errors.New("tile already graded at this focus revision")
	ErrCocOverflow     = errors.New("circle of confusion exceeds the limit")
	ErrSweepBudget     = errors.New("sweep step budget out of range")
)

// Tile states.
const (
	TileGraded  = "graded"
	TileStale   = "stale"
	TileRetired = "retired"
)

// LadderSpec bounds one CoC ladder. MaxSweepStep is the number of stale tiles
// one sweep call may inspect.
type LadderSpec struct {
	MaxLenses       int
	MaxStops        int
	MaxTilesPerLens int
	MaxMarks        int
	MaxSweepStep    int
	MaxDepth        int
	MaxCoC          int
}

// LensView is the externally visible state of one attached lens.
type LensView struct {
	ID       string
	Stops    int
	Tiles    int
	Marks    int
	Focus    int
	Cursor   int
	Revision uint64
}

// MarkView is one focus mark on a lens timeline.
type MarkView struct {
	Lens    string
	AtFrame int
	Depth   int
}

// FocusView is the focus state after one pull.
type FocusView struct {
	Lens     string
	Cursor   int
	Depth    int
	Revision uint64
}

// TileView is the graded state of one screen tile.
type TileView struct {
	Lens     string
	Tile     int
	Depth    int
	Stop     int
	CoC      int
	Revision uint64
	State    string
}

// SweepView is the outcome of one bounded sweep call.
type SweepView struct {
	Lens      string
	Examined  int
	Graded    int
	Remaining int
	Done      bool
}

// LadderCounters counts the activity of one ladder.
type LadderCounters struct {
	Attaches  int64 `json:"attaches"`
	Detaches  int64 `json:"detaches"`
	Marks     int64 `json:"marks"`
	Pulls     int64 `json:"pulls"`
	Grades    int64 `json:"grades"`
	Drops     int64 `json:"drops"`
	Sweeps    int64 `json:"sweeps"`
	Rejected  int64 `json:"rejected"`
	Stale     int64 `json:"stale"`
	Tiles     int   `json:"tiles"`
	MarksLive int   `json:"marks_live"`
	Scans     int64 `json:"scans"`
}

// lensRow keeps the marks, stops and graded tiles of one lens.
type lensRow struct {
	view        LensView
	stops       []int
	marks       map[int]*MarkView
	markOrder   []int
	tiles       map[int]*TileView
	sweepCursor int
}

// CocLadder maps screen tiles onto circle of confusion radii for a lens, its
// stop ladder and its focus pull timeline.
type CocLadder struct {
	spec LadderSpec

	mu       sync.Mutex
	lenses   map[string]*lensRow
	counters LadderCounters
}

// NewCocLadder builds an empty ladder with the given spec.
func NewCocLadder(spec LadderSpec) *CocLadder {
	return &CocLadder{
		spec:   spec,
		lenses: make(map[string]*lensRow),
	}
}

// Spec returns the spec the ladder was built with.
func (c *CocLadder) Spec() LadderSpec {
	return LadderSpec{}
}

// RebindSpec replaces the ladder spec without discarding attached lenses.
func (c *CocLadder) RebindSpec(spec LadderSpec) error {
	return errNotImplemented
}

// AttachLens registers one lens with the given number of stops.
func (c *CocLadder) AttachLens(id string, stops int) (LensView, error) {
	return LensView{}, errNotImplemented
}

// DetachLens drops one lens and returns how many tiles it held.
func (c *CocLadder) DetachLens(id string) (int, error) {
	return 0, errNotImplemented
}

// AddFocusMark records one focus depth at a timeline frame.
func (c *CocLadder) AddFocusMark(lens string, atFrame, depth int) (MarkView, error) {
	return MarkView{}, errNotImplemented
}

// RemoveFocusMark drops one focus mark from the timeline.
func (c *CocLadder) RemoveFocusMark(lens string, atFrame int) (MarkView, error) {
	return MarkView{}, errNotImplemented
}

// ListMarks reports the focus marks of one lens in frame order.
func (c *CocLadder) ListMarks(lens string) []MarkView {
	return nil
}

// MarkAt reports the focus mark at one exact frame.
func (c *CocLadder) MarkAt(lens string, atFrame int) (MarkView, bool) {
	return MarkView{}, false
}

// PullFocus moves the focus cursor to the latest mark at or before a frame.
func (c *CocLadder) PullFocus(lens string, toFrame int) (FocusView, error) {
	return FocusView{}, errNotImplemented
}

// FocusCursor reports the current focus frame.
func (c *CocLadder) FocusCursor(lens string) (int, bool) {
	return 0, false
}

// GradeTile grades one tile at a depth and stop.
func (c *CocLadder) GradeTile(lens string, tile, depth, stop int) (TileView, error) {
	return TileView{}, errNotImplemented
}

// DropTile retires one graded tile.
func (c *CocLadder) DropTile(lens string, tile int) (TileView, error) {
	return TileView{}, errNotImplemented
}

// Sweep re-grades stale tiles within one step budget.
func (c *CocLadder) Sweep(lens string, budget int) (SweepView, error) {
	return SweepView{}, errNotImplemented
}

// SweepDebt reports how many tiles are stale.
func (c *CocLadder) SweepDebt(lens string) int {
	return 0
}

// TilesGraded reports how many tiles are currently graded.
func (c *CocLadder) TilesGraded(lens string) int {
	return 0
}

// TileInfo reports one graded tile.
func (c *CocLadder) TileInfo(lens string, tile int) (TileView, bool) {
	return TileView{}, false
}

// ListTiles reports every graded tile of one lens by tile number.
func (c *CocLadder) ListTiles(lens string) []TileView {
	return nil
}

// LensInfo reports one attached lens.
func (c *CocLadder) LensInfo(lens string) (LensView, bool) {
	return LensView{}, false
}

// LensCount reports how many lenses are attached.
func (c *CocLadder) LensCount() int {
	return 0
}

// StopCoC reports the maximum circle of confusion of one stop.
func (c *CocLadder) StopCoC(lens string, stop int) (int, error) {
	return 0, errNotImplemented
}

// SetStopCoC replaces the maximum circle of confusion of one stop.
func (c *CocLadder) SetStopCoC(lens string, stop, coc int) error {
	return errNotImplemented
}

// CocFor reports the circle of confusion of a depth at one stop.
func (c *CocLadder) CocFor(lens string, depth, stop int) (int, error) {
	return 0, errNotImplemented
}

// Counters reports the counters of the ladder.
func (c *CocLadder) Counters() LadderCounters {
	return LadderCounters{}
}

// ExportTables serializes the ladder state for later loading.
func (c *CocLadder) ExportTables() ([]byte, error) {
	return nil, errNotImplemented
}

// ImportTables replaces the whole ladder state with serialized tables
// atomically.
func (c *CocLadder) ImportTables(data []byte) error {
	return errNotImplemented
}

// ResetLadder drops every lens, mark and tile while keeping the spec.
func (c *CocLadder) ResetLadder() error {
	return errNotImplemented
}

// ladderTables is the serialized form written by ExportTables.
type ladderTables struct {
	Version  int
	Spec     LadderSpec
	Lenses   []LensView
	Marks    []MarkView
	Tiles    []TileView
	Counters LadderCounters
}
