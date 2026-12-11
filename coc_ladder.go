package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"sync"
)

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

// A sweep never inspects more than this many tile records, even when a larger
// budget is supplied. This keeps one render-thread step bounded.
const maxSweepInspect = 24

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

// tileRecord keeps the public tile view together with the intrusive links used
// by its lens's stale-tile queue. The links make grade, drop and sweep O(1)
// without retaining a separate copy of the tile table.
type tileRecord struct {
	view        TileView
	stalePrev   *tileRecord
	staleNext   *tileRecord
	staleQueued bool
}

// lensRow keeps the marks, stops and graded tiles of one lens.
type lensRow struct {
	view LensView

	stops     []int
	marks     map[int]*MarkView
	markOrder []int
	tiles     map[int]*tileRecord

	staleHead   *tileRecord
	staleTail   *tileRecord
	staleDebt   int
	gradedTiles int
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

func validSpec(spec LadderSpec) bool {
	return spec.MaxLenses > 0 &&
		spec.MaxStops > 0 &&
		spec.MaxTilesPerLens > 0 &&
		spec.MaxMarks > 0 &&
		spec.MaxSweepStep > 0 &&
		spec.MaxDepth > 0 &&
		spec.MaxCoC > 0
}

func (c *CocLadder) reject() {
	c.counters.Rejected++
}

// Spec returns the spec the ladder was built with.
func (c *CocLadder) Spec() LadderSpec {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.spec
}

// RebindSpec replaces the ladder spec without discarding attached lenses.
func (c *CocLadder) RebindSpec(spec LadderSpec) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !validSpec(spec) {
		c.reject()
		return ErrInvalidSpec
	}
	c.spec = spec
	return nil
}

// AttachLens registers one lens with the given number of stops.
func (c *CocLadder) AttachLens(id string, stops int) (LensView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !validSpec(c.spec) {
		c.reject()
		return LensView{}, ErrInvalidSpec
	}
	if id == "" {
		c.reject()
		return LensView{}, ErrInvalidArgument
	}
	if _, exists := c.lenses[id]; exists {
		c.reject()
		return LensView{}, ErrLensExists
	}
	if stops <= 0 || stops > c.spec.MaxStops {
		c.reject()
		return LensView{}, ErrStopMissing
	}
	if len(c.lenses) >= c.spec.MaxLenses {
		c.reject()
		return LensView{}, ErrLensCap
	}

	row := &lensRow{
		view:  LensView{ID: id, Stops: stops, Cursor: -1},
		stops: make([]int, stops),
		marks: make(map[int]*MarkView),
		tiles: make(map[int]*tileRecord),
	}
	for stop := range row.stops {
		row.stops[stop] = 4 * (stop + 1)
	}
	c.lenses[id] = row
	c.counters.Attaches++
	return row.view, nil
}

// DetachLens drops one lens and returns how many tiles it held.
func (c *CocLadder) DetachLens(id string) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	row, exists := c.lenses[id]
	if !exists {
		c.reject()
		return 0, ErrLensMissing
	}
	tiles := len(row.tiles)
	delete(c.lenses, id)
	c.counters.Detaches++
	c.counters.Tiles -= tiles
	c.counters.MarksLive -= len(row.marks)
	return tiles, nil
}

// AddFocusMark records one focus depth at a timeline frame.
func (c *CocLadder) AddFocusMark(lens string, atFrame, depth int) (MarkView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	row, exists := c.lenses[lens]
	if !exists {
		c.reject()
		return MarkView{}, ErrLensMissing
	}
	if atFrame < 0 {
		c.reject()
		return MarkView{}, ErrInvalidArgument
	}
	if depth < 0 || depth > c.spec.MaxDepth {
		c.reject()
		return MarkView{}, ErrDepthRange
	}
	if len(row.marks) >= c.spec.MaxMarks {
		c.reject()
		return MarkView{}, ErrMarkCap
	}
	if len(row.markOrder) > 0 && atFrame <= row.markOrder[len(row.markOrder)-1] {
		c.reject()
		return MarkView{}, ErrMarkOrder
	}

	mark := &MarkView{Lens: lens, AtFrame: atFrame, Depth: depth}
	row.marks[atFrame] = mark
	row.markOrder = append(row.markOrder, atFrame)
	row.view.Marks = len(row.marks)
	c.counters.Marks++
	c.counters.MarksLive++
	return *mark, nil
}

// RemoveFocusMark drops one focus mark from the timeline.
func (c *CocLadder) RemoveFocusMark(lens string, atFrame int) (MarkView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	row, exists := c.lenses[lens]
	if !exists {
		c.reject()
		return MarkView{}, ErrLensMissing
	}
	mark, exists := row.marks[atFrame]
	if !exists {
		c.reject()
		return MarkView{}, ErrMarkMissing
	}

	delete(row.marks, atFrame)
	for i, frame := range row.markOrder {
		if frame == atFrame {
			row.markOrder = append(row.markOrder[:i], row.markOrder[i+1:]...)
			break
		}
	}
	row.view.Marks = len(row.marks)
	c.counters.MarksLive--
	return *mark, nil
}

// ListMarks reports the focus marks of one lens in frame order.
func (c *CocLadder) ListMarks(lens string) []MarkView {
	c.mu.Lock()
	defer c.mu.Unlock()

	row, exists := c.lenses[lens]
	if !exists {
		return nil
	}
	marks := make([]MarkView, 0, len(row.markOrder))
	for _, frame := range row.markOrder {
		marks = append(marks, *row.marks[frame])
	}
	return marks
}

// MarkAt reports the focus mark at one exact frame.
func (c *CocLadder) MarkAt(lens string, atFrame int) (MarkView, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	row, exists := c.lenses[lens]
	if !exists {
		return MarkView{}, false
	}
	mark, exists := row.marks[atFrame]
	if !exists {
		return MarkView{}, false
	}
	return *mark, true
}

// rebuildStaleLinks rebuilds a lens's stale queue and derived live counts from
// the tile table. It does not change which records are graded or stale.
func rebuildStaleLinks(row *lensRow) {
	row.staleHead = nil
	row.staleTail = nil
	row.staleDebt = 0
	row.gradedTiles = 0
	numbers := make([]int, 0, len(row.tiles))
	for number, tile := range row.tiles {
		tile.stalePrev = nil
		tile.staleNext = nil
		tile.staleQueued = false
		switch tile.view.State {
		case TileGraded:
			row.gradedTiles++
		case TileStale:
			row.staleDebt++
			numbers = append(numbers, number)
		}
	}
	sort.Ints(numbers)
	for _, number := range numbers {
		tile := row.tiles[number]
		if row.staleHead == nil {
			row.staleHead = tile
		} else {
			row.staleTail.staleNext = tile
			tile.stalePrev = row.staleTail
		}
		row.staleTail = tile
		tile.staleQueued = true
	}
}

func (row *lensRow) unlinkStale(tile *tileRecord) {
	if !tile.staleQueued {
		return
	}
	if tile.stalePrev == nil {
		row.staleHead = tile.staleNext
	} else {
		tile.stalePrev.staleNext = tile.staleNext
	}
	if tile.staleNext == nil {
		row.staleTail = tile.stalePrev
	} else {
		tile.staleNext.stalePrev = tile.stalePrev
	}
	tile.stalePrev = nil
	tile.staleNext = nil
	tile.staleQueued = false
}

// PullFocus moves the focus cursor to the latest mark at or before a frame.
func (c *CocLadder) PullFocus(lens string, toFrame int) (FocusView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	row, exists := c.lenses[lens]
	if !exists {
		c.reject()
		return FocusView{}, ErrLensMissing
	}
	index := sort.Search(len(row.markOrder), func(i int) bool {
		return row.markOrder[i] > toFrame
	})
	if index == 0 {
		c.reject()
		return FocusView{}, ErrMarkMissing
	}
	target := row.markOrder[index-1]
	if row.view.Cursor >= 0 && target < row.view.Cursor {
		c.reject()
		return FocusView{}, ErrFocusRewind
	}

	c.counters.Pulls++
	if target == row.view.Cursor {
		return FocusView{
			Lens:     lens,
			Cursor:   row.view.Cursor,
			Depth:    row.view.Focus,
			Revision: row.view.Revision,
		}, nil
	}

	row.view.Cursor = target
	row.view.Focus = row.marks[target].Depth
	row.view.Revision++
	for _, tile := range row.tiles {
		if tile.view.State == TileGraded {
			tile.view.State = TileStale
			c.counters.Stale++
		}
	}
	rebuildStaleLinks(row)

	return FocusView{
		Lens:     lens,
		Cursor:   row.view.Cursor,
		Depth:    row.view.Focus,
		Revision: row.view.Revision,
	}, nil
}

// FocusCursor reports the current focus frame.
func (c *CocLadder) FocusCursor(lens string) (int, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	row, exists := c.lenses[lens]
	if !exists {
		return 0, false
	}
	return row.view.Cursor, true
}

func coCAt(depth, focus, stopMax int) int {
	distance := int64(depth) - int64(focus)
	if distance < 0 {
		distance = -distance
	}
	if distance > int64(stopMax) {
		return stopMax
	}
	return int(distance)
}

// GradeTile grades one tile at a depth and stop.
func (c *CocLadder) GradeTile(lens string, tile, depth, stop int) (TileView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	row, exists := c.lenses[lens]
	if !exists {
		c.reject()
		return TileView{}, ErrLensMissing
	}
	if tile < 0 {
		c.reject()
		return TileView{}, ErrInvalidArgument
	}
	if stop < 0 || stop >= len(row.stops) {
		c.reject()
		return TileView{}, ErrStopMissing
	}
	if depth < 0 || depth > c.spec.MaxDepth {
		c.reject()
		return TileView{}, ErrDepthRange
	}

	record, exists := row.tiles[tile]
	if exists && record.view.State == TileGraded {
		c.reject()
		return TileView{}, ErrGradeRepeat
	}
	if !exists && len(row.tiles) >= c.spec.MaxTilesPerLens {
		c.reject()
		return TileView{}, ErrTileCap
	}

	if exists {
		row.unlinkStale(record)
		row.staleDebt--
	} else {
		record = &tileRecord{}
		row.tiles[tile] = record
		row.view.Tiles = len(row.tiles)
		c.counters.Tiles++
	}

	record.view = TileView{
		Lens:     lens,
		Tile:     tile,
		Depth:    depth,
		Stop:     stop,
		CoC:      coCAt(depth, row.view.Focus, row.stops[stop]),
		Revision: row.view.Revision,
		State:    TileGraded,
	}
	row.gradedTiles++
	c.counters.Grades++
	return record.view, nil
}

// DropTile retires one graded tile.
func (c *CocLadder) DropTile(lens string, tile int) (TileView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	row, exists := c.lenses[lens]
	if !exists {
		c.reject()
		return TileView{}, ErrLensMissing
	}
	if tile < 0 {
		c.reject()
		return TileView{}, ErrInvalidArgument
	}
	record, exists := row.tiles[tile]
	if !exists {
		c.reject()
		return TileView{}, ErrTileMissing
	}

	view := record.view
	if view.State == TileStale {
		row.unlinkStale(record)
		row.staleDebt--
	} else if view.State == TileGraded {
		row.gradedTiles--
	}
	delete(row.tiles, tile)
	row.view.Tiles = len(row.tiles)
	view.State = TileRetired
	c.counters.Drops++
	c.counters.Tiles--
	return view, nil
}

// Sweep re-grades stale tiles within one step budget.
func (c *CocLadder) Sweep(lens string, budget int) (SweepView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	row, exists := c.lenses[lens]
	if !exists {
		c.reject()
		return SweepView{}, ErrLensMissing
	}
	if budget < 1 || budget > c.spec.MaxSweepStep {
		c.reject()
		return SweepView{}, ErrSweepBudget
	}
	if budget > maxSweepInspect {
		budget = maxSweepInspect
	}

	examined := 0
	grades := 0
	for examined < budget && row.staleHead != nil {
		tile := row.staleHead
		row.unlinkStale(tile)
		examined++

		tile.view.CoC = coCAt(tile.view.Depth, row.view.Focus, row.stops[tile.view.Stop])
		tile.view.Revision = row.view.Revision
		tile.view.State = TileGraded
		row.staleDebt--
		row.gradedTiles++
		grades++
		c.counters.Grades++
	}

	c.counters.Sweeps++
	c.counters.Scans += int64(examined)
	return SweepView{
		Lens:      lens,
		Examined:  examined,
		Graded:    grades,
		Remaining: row.staleDebt,
		Done:      row.staleDebt == 0,
	}, nil
}

// SweepDebt reports how many tiles are stale.
func (c *CocLadder) SweepDebt(lens string) int {
	c.mu.Lock()
	defer c.mu.Unlock()

	row, exists := c.lenses[lens]
	if !exists {
		return 0
	}
	return row.staleDebt
}

// TilesGraded reports how many tiles are currently graded.
func (c *CocLadder) TilesGraded(lens string) int {
	c.mu.Lock()
	defer c.mu.Unlock()

	row, exists := c.lenses[lens]
	if !exists {
		return 0
	}
	return row.gradedTiles
}

// TileInfo reports one graded tile.
func (c *CocLadder) TileInfo(lens string, tile int) (TileView, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	row, exists := c.lenses[lens]
	if !exists {
		return TileView{}, false
	}
	record, exists := row.tiles[tile]
	if !exists {
		return TileView{}, false
	}
	return record.view, true
}

// ListTiles reports every graded tile of one lens by tile number.
func (c *CocLadder) ListTiles(lens string) []TileView {
	c.mu.Lock()
	defer c.mu.Unlock()

	row, exists := c.lenses[lens]
	if !exists {
		return nil
	}
	numbers := make([]int, 0, len(row.tiles))
	for number := range row.tiles {
		numbers = append(numbers, number)
	}
	sort.Ints(numbers)
	tiles := make([]TileView, 0, len(numbers))
	for _, number := range numbers {
		tiles = append(tiles, row.tiles[number].view)
	}
	return tiles
}

// LensInfo reports one attached lens.
func (c *CocLadder) LensInfo(lens string) (LensView, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	row, exists := c.lenses[lens]
	if !exists {
		return LensView{}, false
	}
	return row.view, true
}

// LensCount reports how many lenses are attached.
func (c *CocLadder) LensCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.lenses)
}

// StopCoC reports the maximum circle of confusion of one stop.
func (c *CocLadder) StopCoC(lens string, stop int) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	row, exists := c.lenses[lens]
	if !exists {
		c.reject()
		return 0, ErrLensMissing
	}
	if stop < 0 || stop >= len(row.stops) {
		c.reject()
		return 0, ErrStopMissing
	}
	return row.stops[stop], nil
}

// SetStopCoC replaces the maximum circle of confusion of one stop.
func (c *CocLadder) SetStopCoC(lens string, stop, coc int) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	row, exists := c.lenses[lens]
	if !exists {
		c.reject()
		return ErrLensMissing
	}
	if stop < 0 || stop >= len(row.stops) {
		c.reject()
		return ErrStopMissing
	}
	if coc <= 0 {
		c.reject()
		return ErrInvalidArgument
	}
	if coc > c.spec.MaxCoC {
		c.reject()
		return ErrCocOverflow
	}
	if row.stops[stop] == coc {
		return nil
	}

	row.stops[stop] = coc
	for _, tile := range row.tiles {
		if tile.view.Stop == stop && tile.view.State == TileGraded {
			tile.view.State = TileStale
			c.counters.Stale++
		}
	}
	rebuildStaleLinks(row)
	return nil
}

// CocFor reports the circle of confusion of a depth at one stop.
func (c *CocLadder) CocFor(lens string, depth, stop int) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	row, exists := c.lenses[lens]
	if !exists {
		c.reject()
		return 0, ErrLensMissing
	}
	if stop < 0 || stop >= len(row.stops) {
		c.reject()
		return 0, ErrStopMissing
	}
	if depth < 0 || depth > c.spec.MaxDepth {
		c.reject()
		return 0, ErrDepthRange
	}
	return coCAt(depth, row.view.Focus, row.stops[stop]), nil
}

// Counters reports the counters of the ladder.
func (c *CocLadder) Counters() LadderCounters {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.counters
}

// StopTableView is the serialized stop ladder of one lens.
type StopTableView struct {
	Lens string `json:"lens"`
	CoC  []int  `json:"coc"`
}

// ladderTables is the serialized form written by ExportTables.
type ladderTables struct {
	Version  int             `json:"version"`
	Spec     LadderSpec      `json:"spec"`
	Lenses   []LensView      `json:"lenses"`
	Stops    []StopTableView `json:"stops,omitempty"`
	Marks    []MarkView      `json:"marks"`
	Tiles    []TileView      `json:"tiles"`
	Counters LadderCounters  `json:"counters"`
}

// ExportTables serializes the ladder state for later loading.
func (c *CocLadder) ExportTables() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	ids := make([]string, 0, len(c.lenses))
	for id := range c.lenses {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	tables := ladderTables{
		Version:  1,
		Spec:     c.spec,
		Lenses:   make([]LensView, 0, len(ids)),
		Stops:    make([]StopTableView, 0, len(ids)),
		Marks:    make([]MarkView, 0, c.counters.MarksLive),
		Tiles:    make([]TileView, 0, c.counters.Tiles),
		Counters: c.counters,
	}
	for _, id := range ids {
		row := c.lenses[id]
		tables.Lenses = append(tables.Lenses, row.view)
		tables.Stops = append(tables.Stops, StopTableView{
			Lens: id,
			CoC:  append([]int(nil), row.stops...),
		})
		for _, frame := range row.markOrder {
			tables.Marks = append(tables.Marks, *row.marks[frame])
		}
		numbers := make([]int, 0, len(row.tiles))
		for number := range row.tiles {
			numbers = append(numbers, number)
		}
		sort.Ints(numbers)
		for _, number := range numbers {
			tables.Tiles = append(tables.Tiles, row.tiles[number].view)
		}
	}
	return json.Marshal(tables)
}

func decodeTables(data []byte) (LadderSpec, map[string]*lensRow, LadderCounters, error) {
	if len(data) == 0 {
		return LadderSpec{}, nil, LadderCounters{}, ErrBadTables
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	var tables ladderTables
	if err := decoder.Decode(&tables); err != nil {
		return LadderSpec{}, nil, LadderCounters{}, ErrBadTables
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return LadderSpec{}, nil, LadderCounters{}, ErrBadTables
	}
	if tables.Version != 1 || !validSpec(tables.Spec) {
		return LadderSpec{}, nil, LadderCounters{}, ErrBadTables
	}

	counters := tables.Counters
	if counters.Attaches < 0 || counters.Detaches < 0 || counters.Marks < 0 ||
		counters.Pulls < 0 || counters.Grades < 0 || counters.Drops < 0 ||
		counters.Sweeps < 0 || counters.Rejected < 0 || counters.Stale < 0 ||
		counters.Scans < 0 {
		return LadderSpec{}, nil, LadderCounters{}, ErrBadTables
	}

	lenses := make(map[string]*lensRow, len(tables.Lenses))
	for _, view := range tables.Lenses {
		if view.ID == "" || view.Stops <= 0 || view.Stops > tables.Spec.MaxStops ||
			view.Marks < 0 || view.Marks > tables.Spec.MaxMarks ||
			view.Tiles < 0 || view.Tiles > tables.Spec.MaxTilesPerLens ||
			view.Cursor < -1 || view.Focus < 0 || view.Focus > tables.Spec.MaxDepth {
			return LadderSpec{}, nil, LadderCounters{}, ErrBadTables
		}
		if _, exists := lenses[view.ID]; exists {
			return LadderSpec{}, nil, LadderCounters{}, ErrBadTables
		}
		if len(lenses) >= tables.Spec.MaxLenses {
			return LadderSpec{}, nil, LadderCounters{}, ErrBadTables
		}
		row := &lensRow{
			view:  view,
			stops: make([]int, view.Stops),
			marks: make(map[int]*MarkView),
			tiles: make(map[int]*tileRecord),
		}
		for stop := range row.stops {
			row.stops[stop] = 4 * (stop + 1)
		}
		lenses[view.ID] = row
	}

	seenStops := make(map[string]bool, len(tables.Stops))
	for _, stopTable := range tables.Stops {
		if seenStops[stopTable.Lens] {
			return LadderSpec{}, nil, LadderCounters{}, ErrBadTables
		}
		seenStops[stopTable.Lens] = true
		row, exists := lenses[stopTable.Lens]
		if !exists || len(stopTable.CoC) != len(row.stops) {
			return LadderSpec{}, nil, LadderCounters{}, ErrBadTables
		}
		for stop, coc := range stopTable.CoC {
			if coc <= 0 {
				return LadderSpec{}, nil, LadderCounters{}, ErrBadTables
			}
			row.stops[stop] = coc
		}
	}

	for _, mark := range tables.Marks {
		row, exists := lenses[mark.Lens]
		if !exists || mark.AtFrame < 0 || mark.Depth < 0 || mark.Depth > tables.Spec.MaxDepth {
			return LadderSpec{}, nil, LadderCounters{}, ErrBadTables
		}
		if len(row.marks) >= tables.Spec.MaxMarks {
			return LadderSpec{}, nil, LadderCounters{}, ErrBadTables
		}
		if _, exists := row.marks[mark.AtFrame]; exists {
			return LadderSpec{}, nil, LadderCounters{}, ErrBadTables
		}
		row.marks[mark.AtFrame] = &MarkView{Lens: mark.Lens, AtFrame: mark.AtFrame, Depth: mark.Depth}
		row.markOrder = append(row.markOrder, mark.AtFrame)
	}
	for _, row := range lenses {
		sort.Ints(row.markOrder)
		if len(row.marks) != row.view.Marks {
			return LadderSpec{}, nil, LadderCounters{}, ErrBadTables
		}
		row.view.Marks = len(row.marks)
		if row.view.Cursor >= 0 {
			mark, exists := row.marks[row.view.Cursor]
			if exists {
				if mark.Depth != row.view.Focus {
					return LadderSpec{}, nil, LadderCounters{}, ErrBadTables
				}
			} else if row.view.Revision == 0 {
				return LadderSpec{}, nil, LadderCounters{}, ErrBadTables
			}
		} else if row.view.Focus != 0 || row.view.Revision != 0 {
			return LadderSpec{}, nil, LadderCounters{}, ErrBadTables
		}
	}

	for _, tile := range tables.Tiles {
		row, exists := lenses[tile.Lens]
		if !exists || tile.Tile < 0 || tile.Depth < 0 || tile.Depth > tables.Spec.MaxDepth ||
			tile.Stop < 0 || tile.Stop >= len(row.stops) || tile.CoC < 0 ||
			tile.Revision > row.view.Revision {
			return LadderSpec{}, nil, LadderCounters{}, ErrBadTables
		}
		if tile.State != TileGraded && tile.State != TileStale {
			return LadderSpec{}, nil, LadderCounters{}, ErrBadTables
		}
		if tile.State == TileGraded && tile.Revision != row.view.Revision {
			return LadderSpec{}, nil, LadderCounters{}, ErrBadTables
		}
		if tile.State == TileGraded && tile.CoC != coCAt(tile.Depth, row.view.Focus, row.stops[tile.Stop]) {
			return LadderSpec{}, nil, LadderCounters{}, ErrBadTables
		}
		if _, exists := row.tiles[tile.Tile]; exists || len(row.tiles) >= tables.Spec.MaxTilesPerLens {
			return LadderSpec{}, nil, LadderCounters{}, ErrBadTables
		}
		row.tiles[tile.Tile] = &tileRecord{view: tile}
	}

	var liveTiles int
	var liveMarks int
	for _, row := range lenses {
		if len(row.tiles) != row.view.Tiles {
			return LadderSpec{}, nil, LadderCounters{}, ErrBadTables
		}
		row.view.Tiles = len(row.tiles)
		liveTiles += len(row.tiles)
		liveMarks += len(row.marks)
		rebuildStaleLinks(row)
	}
	counters.Tiles = liveTiles
	counters.MarksLive = liveMarks
	return tables.Spec, lenses, counters, nil
}

// ImportTables replaces the whole ladder state with serialized tables
// atomically.
func (c *CocLadder) ImportTables(data []byte) error {
	spec, lenses, counters, err := decodeTables(data)
	if err != nil {
		return ErrBadTables
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.spec = spec
	c.lenses = lenses
	c.counters = counters
	return nil
}

// ResetLadder drops every lens, mark and tile while keeping the spec.
func (c *CocLadder) ResetLadder() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lenses = make(map[string]*lensRow)
	c.counters = LadderCounters{}
	return nil
}
