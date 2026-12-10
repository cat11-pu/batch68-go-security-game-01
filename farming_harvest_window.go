package task

import (
	"container/heap"
	"errors"
	"fmt"
	"math"
	"sync"
)

// errNotImplemented marks every behaviour that still has to be supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the harvest board.
var (
	ErrFarmConfig      = errors.New("invalid farm config")
	ErrFarmArgument    = errors.New("invalid farm argument")
	ErrUnknownRegion   = errors.New("unknown region")
	ErrDuplicateRegion = errors.New("region already declared")
	ErrRegionLimit     = errors.New("region table full")
	ErrUnknownCrop     = errors.New("unknown crop")
	ErrDuplicateCrop   = errors.New("crop already declared")
	ErrCropLimit       = errors.New("crop table full")
	ErrUnknownPlot     = errors.New("unknown plot")
	ErrPlotLimit       = errors.New("plot table full")
	ErrRegionFull      = errors.New("region capacity exhausted")
	ErrPlotBusy        = errors.New("plot already holds a crop")
	ErrPlotEmpty       = errors.New("plot holds no crop")
	ErrNotGrowing      = errors.New("plot is not growing")
	ErrNotReady        = errors.New("harvest window has not opened")
	ErrWindowClosed    = errors.New("harvest window has closed")
	ErrClockBackwards  = errors.New("clock moved backwards")
	ErrFarmSnapshot    = errors.New("malformed farm snapshot")
	ErrFarmInvariant   = errors.New("harvest board invariant violated")
)

// PlotStage reports where one plot is in its crop cycle.
type PlotStage string

// Stages of one plot.
const (
	StageEmpty    PlotStage = "empty"
	StageGrowing  PlotStage = "growing"
	StageReady    PlotStage = "ready"
	StageWithered PlotStage = "withered"
)

// FarmConfig bounds one harvest board instance.
type FarmConfig struct {
	MaxPlots   int
	MaxRegions int
	MaxCrops   int
	MaxScan    int
	TendStep   int64
}

// RegionSpec defines one farming region.
type RegionSpec struct {
	ID       string
	Capacity int
}

// CropSpec defines one crop.
type CropSpec struct {
	ID       string
	GrowTime int64
	Window   int64
	Yield    int32
}

// PlotView reports one plot.
type PlotView struct {
	Plot      string
	Region    string
	Crop      string
	Stage     PlotStage
	ReadyAt   int64
	ExpiresAt int64
	Harvested int32
	Revision  uint64
}

// WindowView reports the harvest window of one plot.
type WindowView struct {
	Plot      string
	Crop      string
	Stage     PlotStage
	ReadyAt   int64
	ExpiresAt int64
	Revision  uint64
}

// HarvestView reports one harvest.
type HarvestView struct {
	Plot      string
	Player    string
	Crop      string
	Gain      int32
	Harvested int32
	Revision  uint64
}

// WindowReport describes one pass of the clock.
type WindowReport struct {
	Now      int64
	Opened   int
	Closed   int
	Revision uint64
}

// RegionView reports the index of one region.
type RegionView struct {
	Region   string
	Plots    int
	Growing  int
	Ready    int
	Withered int
	Capacity int
	Revision uint64
}

// CompactionReport describes one compaction pass.
type CompactionReport struct {
	Revision uint64
	Before   int
	After    int
	Dropped  int
}

// FarmSummary reports the shape of the board.
type FarmSummary struct {
	Plots    int
	Regions  int
	Growing  int
	Ready    int
	Withered int
	Revision uint64
}

// FarmStats counts the activity of one board.
type FarmStats struct {
	Planted     int64
	Tended      int64
	Harvested   int64
	Cleared     int64
	Opened      int64
	Closed      int64
	Rejected    int64
	Growing     int
	Ready       int
	Withered    int
	Scanned     int
	Compactions int64
	Restores    int64
}

// plotRow is one internal plot.
type plotRow struct {
	plot      string
	region    string
	crop      string
	stage     PlotStage
	plantedAt int64
	readyAt   int64
	expiresAt int64
	yield     int32
	harvested int32
	revision  uint64
	timerSeq  uint64
}

// farmEvent is one internal material line.
type farmEvent struct {
	revision uint64
	kind     string
	plot     string
	region   string
	live     bool
}

// regionIndex is the maintained three-state region index.
type regionIndex struct {
	spec     RegionSpec
	order    []string
	growing  int
	ready    int
	withered int
	revision uint64
}

// timingEvent is a lazy heap entry for a window transition.
type timingEvent struct {
	at   int64
	plot string
	seq  uint64
}

type timingHeap []timingEvent

func (h timingHeap) Len() int { return len(h) }

func (h timingHeap) Less(i, j int) bool {
	if h[i].at != h[j].at {
		return h[i].at < h[j].at
	}
	if h[i].plot != h[j].plot {
		return h[i].plot < h[j].plot
	}
	return h[i].seq < h[j].seq
}

func (h timingHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }

func (h *timingHeap) Push(value any) {
	*h = append(*h, value.(timingEvent))
}

func (h *timingHeap) Pop() any {
	old := *h
	last := len(old) - 1
	value := old[last]
	old[last] = timingEvent{}
	*h = old[:last]
	return value
}

const (
	farmEventPlant    = "plant"
	farmEventTend     = "tend"
	farmEventOpen     = "open"
	farmEventClose    = "close"
	farmEventHarvest  = "harvest"
	farmEventClear    = "clear"
	farmEventBaseline = "baseline"
)

// HarvestBoard arbitrates plots and their region index.
type HarvestBoard struct {
	cfg FarmConfig

	mu          sync.Mutex
	generation  uint64
	now         int64
	regionOrder []string
	cropOrder   []string
	regions     map[string]*regionIndex
	crops       map[string]CropSpec
	plots       map[string]*plotRow
	openHeap    timingHeap
	expireHeap  timingHeap
	events      []farmEvent
	segments    int
	lastFold    CompactionReport
	stats       FarmStats
}

// NewHarvestBoard builds a usable, empty board with the given bounds.
func NewHarvestBoard(cfg FarmConfig) *HarvestBoard {
	return &HarvestBoard{
		cfg:        cfg,
		regions:    make(map[string]*regionIndex),
		crops:      make(map[string]CropSpec),
		plots:      make(map[string]*plotRow),
		openHeap:   make(timingHeap, 0),
		expireHeap: make(timingHeap, 0),
	}
}

func validFarmConfig(cfg FarmConfig) bool {
	return cfg.MaxPlots > 0 &&
		cfg.MaxRegions > 0 &&
		cfg.MaxCrops > 0 &&
		cfg.MaxScan > 0 &&
		cfg.TendStep >= 0
}

func validCropSpec(spec CropSpec) bool {
	return spec.ID != "" && spec.GrowTime > 0 && spec.Window > 0 && spec.Yield > 0
}

func addTimed(base, delta int64) (int64, bool) {
	if delta > 0 && base > math.MaxInt64-delta {
		return 0, false
	}
	if delta < 0 && base < math.MinInt64-delta {
		return 0, false
	}
	return base + delta, true
}

func cloneStringList(values []string) []string {
	return append([]string(nil), values...)
}

func (h *HarvestBoard) noteRejectedLocked() {
	h.stats.Rejected++
}

func (h *HarvestBoard) appendMaterialLocked(revision uint64, kind, plot, region string, live bool) {
	h.events = append(h.events, farmEvent{
		revision: revision,
		kind:     kind,
		plot:     plot,
		region:   region,
		live:     live,
	})
	h.segments = 1
}

func plotViewLocked(row *plotRow) PlotView {
	return PlotView{
		Plot:      row.plot,
		Region:    row.region,
		Crop:      row.crop,
		Stage:     row.stage,
		ReadyAt:   row.readyAt,
		ExpiresAt: row.expiresAt,
		Harvested: row.harvested,
		Revision:  row.revision,
	}
}

func windowViewLocked(row *plotRow) WindowView {
	return WindowView{
		Plot:      row.plot,
		Crop:      row.crop,
		Stage:     row.stage,
		ReadyAt:   row.readyAt,
		ExpiresAt: row.expiresAt,
		Revision:  row.revision,
	}
}

func regionViewLocked(index *regionIndex) RegionView {
	return RegionView{
		Region:   index.spec.ID,
		Plots:    len(index.order),
		Growing:  index.growing,
		Ready:    index.ready,
		Withered: index.withered,
		Capacity: index.spec.Capacity,
		Revision: index.revision,
	}
}

func removePlotIDLocked(index *regionIndex, plot string) {
	for i, id := range index.order {
		if id == plot {
			index.order = append(index.order[:i], index.order[i+1:]...)
			return
		}
	}
}

// changeStageLocked updates both the plot row and its region/global counters.
func (h *HarvestBoard) changeStageLocked(row *plotRow, next PlotStage, revision uint64) {
	index := h.regions[row.region]
	switch row.stage {
	case StageGrowing:
		index.growing--
		h.stats.Growing--
	case StageReady:
		index.ready--
		h.stats.Ready--
	case StageWithered:
		index.withered--
		h.stats.Withered--
	}

	switch next {
	case StageGrowing:
		index.growing++
		h.stats.Growing++
	case StageReady:
		index.ready++
		h.stats.Ready++
	case StageWithered:
		index.withered++
		h.stats.Withered++
	}

	row.stage = next
	row.revision = revision
	index.revision = revision
}

func (h *HarvestBoard) rebuildTimersLocked() {
	h.openHeap = make(timingHeap, 0, len(h.plots))
	h.expireHeap = make(timingHeap, 0, len(h.plots))
	for _, row := range h.plots {
		switch row.stage {
		case StageGrowing:
			heap.Push(&h.openHeap, timingEvent{at: row.readyAt, plot: row.plot, seq: row.timerSeq})
		case StageReady:
			heap.Push(&h.expireHeap, timingEvent{at: row.expiresAt, plot: row.plot, seq: row.timerSeq})
		}
	}
	heap.Init(&h.openHeap)
	heap.Init(&h.expireHeap)
}

// Config returns the bounds the board was built with.
func (h *HarvestBoard) Config() FarmConfig {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cfg
}

// Reconfigure replaces the bounds used by later operations.
func (h *HarvestBoard) Reconfigure(cfg FarmConfig) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !validFarmConfig(cfg) {
		h.noteRejectedLocked()
		return ErrFarmConfig
	}
	h.cfg = cfg
	return nil
}

// RegisterRegion declares one farming region.
func (h *HarvestBoard) RegisterRegion(spec RegionSpec) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	if !validFarmConfig(h.cfg) {
		h.noteRejectedLocked()
		return ErrFarmConfig
	}
	if spec.ID == "" || spec.Capacity <= 0 {
		h.noteRejectedLocked()
		return ErrFarmArgument
	}
	if _, exists := h.regions[spec.ID]; exists {
		h.noteRejectedLocked()
		return ErrDuplicateRegion
	}
	if len(h.regionOrder) >= h.cfg.MaxRegions {
		h.noteRejectedLocked()
		return ErrRegionLimit
	}

	h.regions[spec.ID] = &regionIndex{spec: spec}
	h.regionOrder = append(h.regionOrder, spec.ID)
	return nil
}

// RegisterCrop declares one crop.
func (h *HarvestBoard) RegisterCrop(spec CropSpec) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	if !validFarmConfig(h.cfg) {
		h.noteRejectedLocked()
		return ErrFarmConfig
	}
	if !validCropSpec(spec) {
		h.noteRejectedLocked()
		return ErrFarmArgument
	}
	if _, exists := h.crops[spec.ID]; exists {
		h.noteRejectedLocked()
		return ErrDuplicateCrop
	}
	if len(h.cropOrder) >= h.cfg.MaxCrops {
		h.noteRejectedLocked()
		return ErrCropLimit
	}

	h.crops[spec.ID] = spec
	h.cropOrder = append(h.cropOrder, spec.ID)
	return nil
}

// Crops lists the declared crops.
func (h *HarvestBoard) Crops() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return cloneStringList(h.cropOrder)
}

// Regions lists the declared regions.
func (h *HarvestBoard) Regions() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return cloneStringList(h.regionOrder)
}

// Plant puts one crop on one plot.
func (h *HarvestBoard) Plant(plot, region, crop string, at int64) (PlotView, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stats.Scanned = 0

	if !validFarmConfig(h.cfg) {
		h.noteRejectedLocked()
		return PlotView{}, ErrFarmConfig
	}
	if plot == "" || region == "" || crop == "" {
		h.noteRejectedLocked()
		return PlotView{}, ErrFarmArgument
	}
	regionIndex, exists := h.regions[region]
	if !exists {
		h.noteRejectedLocked()
		return PlotView{}, ErrUnknownRegion
	}
	cropSpec, exists := h.crops[crop]
	if !exists {
		h.noteRejectedLocked()
		return PlotView{}, ErrUnknownCrop
	}

	readyAt, ok := addTimed(at, cropSpec.GrowTime)
	if !ok {
		h.noteRejectedLocked()
		return PlotView{}, ErrFarmArgument
	}
	expiresAt, ok := addTimed(readyAt, cropSpec.Window)
	if !ok {
		h.noteRejectedLocked()
		return PlotView{}, ErrFarmArgument
	}

	row, exists := h.plots[plot]
	if exists && row.stage != StageEmpty {
		h.noteRejectedLocked()
		return PlotView{}, ErrPlotBusy
	}

	if !exists {
		occupied := h.stats.Growing + h.stats.Ready + h.stats.Withered
		if occupied >= h.cfg.MaxPlots {
			h.noteRejectedLocked()
			return PlotView{}, ErrPlotLimit
		}
		if len(regionIndex.order) >= regionIndex.spec.Capacity {
			h.noteRejectedLocked()
			return PlotView{}, ErrRegionFull
		}

		row = &plotRow{plot: plot, region: region}
		h.plots[plot] = row
		regionIndex.order = append(regionIndex.order, plot)
	} else if row.region != region {
		oldRegion := h.regions[row.region]
		if oldRegion == nil {
			return PlotView{}, invariantError("plot %q has missing region", plot)
		}
		if len(regionIndex.order) >= regionIndex.spec.Capacity {
			h.noteRejectedLocked()
			return PlotView{}, ErrRegionFull
		}
		removePlotIDLocked(oldRegion, plot)
		regionIndex.order = append(regionIndex.order, plot)
		row.region = region
		regionIndex = h.regions[region]
	}

	row.crop = crop
	row.stage = StageGrowing
	row.plantedAt = at
	row.readyAt = readyAt
	row.expiresAt = expiresAt
	row.yield = cropSpec.Yield
	row.timerSeq++

	heap.Push(&h.openHeap, timingEvent{at: readyAt, plot: plot, seq: row.timerSeq})
	regionIndex.growing++
	h.stats.Growing++
	h.stats.Planted++

	h.generation++
	row.revision = h.generation
	regionIndex.revision = h.generation
	h.appendMaterialLocked(h.generation, farmEventPlant, plot, region, true)

	return plotViewLocked(row), nil
}

// Tend shortens the grow time of one growing plot.
func (h *HarvestBoard) Tend(plot string) (PlotView, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stats.Scanned = 0

	if !validFarmConfig(h.cfg) {
		h.noteRejectedLocked()
		return PlotView{}, ErrFarmConfig
	}
	if plot == "" {
		h.noteRejectedLocked()
		return PlotView{}, ErrFarmArgument
	}
	row, exists := h.plots[plot]
	if !exists {
		h.noteRejectedLocked()
		return PlotView{}, ErrUnknownPlot
	}
	h.stats.Scanned = 1
	if row.stage != StageGrowing {
		h.noteRejectedLocked()
		return PlotView{}, ErrNotGrowing
	}

	readyAt, ok := addTimed(row.readyAt, -h.cfg.TendStep)
	if !ok {
		h.noteRejectedLocked()
		return PlotView{}, ErrFarmArgument
	}
	expiresAt, ok := addTimed(row.expiresAt, -h.cfg.TendStep)
	if !ok {
		h.noteRejectedLocked()
		return PlotView{}, ErrFarmArgument
	}

	row.readyAt = readyAt
	row.expiresAt = expiresAt
	row.timerSeq++
	heap.Push(&h.openHeap, timingEvent{at: readyAt, plot: plot, seq: row.timerSeq})

	h.generation++
	row.revision = h.generation
	h.regions[row.region].revision = h.generation
	h.stats.Tended++
	h.appendMaterialLocked(h.generation, farmEventTend, plot, row.region, true)

	return plotViewLocked(row), nil
}

// Harvest collects one crop inside its window.
func (h *HarvestBoard) Harvest(plot, player string, at int64) (HarvestView, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stats.Scanned = 0

	if !validFarmConfig(h.cfg) {
		h.noteRejectedLocked()
		return HarvestView{}, ErrFarmConfig
	}
	if plot == "" || player == "" {
		h.noteRejectedLocked()
		return HarvestView{}, ErrFarmArgument
	}
	row, exists := h.plots[plot]
	if !exists {
		h.noteRejectedLocked()
		return HarvestView{}, ErrUnknownPlot
	}
	h.stats.Scanned = 1

	switch row.stage {
	case StageEmpty:
		h.noteRejectedLocked()
		return HarvestView{}, ErrPlotEmpty
	case StageWithered:
		h.noteRejectedLocked()
		return HarvestView{}, ErrWindowClosed
	case StageGrowing:
		if at < row.readyAt {
			h.noteRejectedLocked()
			return HarvestView{}, ErrNotReady
		}
		if at > row.expiresAt {
			h.noteRejectedLocked()
			return HarvestView{}, ErrWindowClosed
		}
		h.noteRejectedLocked()
		return HarvestView{}, ErrNotReady
	case StageReady:
		if at < row.readyAt {
			h.noteRejectedLocked()
			return HarvestView{}, ErrNotReady
		}
		if at > row.expiresAt {
			h.noteRejectedLocked()
			return HarvestView{}, ErrWindowClosed
		}
	}

	crop := row.crop
	gain := row.yield
	revision := h.generation + 1
	h.changeStageLocked(row, StageEmpty, revision)

	row.crop = ""
	row.plantedAt = 0
	row.readyAt = 0
	row.expiresAt = 0
	row.yield = 0
	row.harvested++
	row.timerSeq++

	h.generation = revision
	h.stats.Harvested++
	h.appendMaterialLocked(revision, farmEventHarvest, plot, row.region, false)

	return HarvestView{
		Plot:      plot,
		Player:    player,
		Crop:      crop,
		Gain:      gain,
		Harvested: row.harvested,
		Revision:  revision,
	}, nil
}

// Clear empties one plot.
func (h *HarvestBoard) Clear(plot string) (PlotView, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stats.Scanned = 0

	if !validFarmConfig(h.cfg) {
		h.noteRejectedLocked()
		return PlotView{}, ErrFarmConfig
	}
	if plot == "" {
		h.noteRejectedLocked()
		return PlotView{}, ErrFarmArgument
	}
	row, exists := h.plots[plot]
	if !exists {
		h.noteRejectedLocked()
		return PlotView{}, ErrUnknownPlot
	}
	h.stats.Scanned = 1
	if row.stage == StageEmpty {
		h.noteRejectedLocked()
		return PlotView{}, ErrPlotEmpty
	}

	revision := h.generation + 1
	h.changeStageLocked(row, StageEmpty, revision)
	row.crop = ""
	row.plantedAt = 0
	row.readyAt = 0
	row.expiresAt = 0
	row.yield = 0
	row.timerSeq++

	h.generation = revision
	h.stats.Cleared++
	h.appendMaterialLocked(revision, farmEventClear, plot, row.region, false)

	return plotViewLocked(row), nil
}

// Advance moves the clock and opens or closes harvest windows in batch.
func (h *HarvestBoard) Advance(now int64) (WindowReport, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stats.Scanned = 0

	if !validFarmConfig(h.cfg) {
		h.noteRejectedLocked()
		return WindowReport{}, ErrFarmConfig
	}
	if now < h.now {
		h.noteRejectedLocked()
		return WindowReport{}, ErrClockBackwards
	}
	h.now = now

	revision := h.generation + 1
	opened := 0
	closed := 0
	scanned := 0
	changed := false

	for h.openHeap.Len() > 0 && h.openHeap[0].at <= now {
		event := heap.Pop(&h.openHeap).(timingEvent)
		scanned++
		row := h.plots[event.plot]
		if row == nil || event.seq != row.timerSeq || row.stage != StageGrowing || event.at != row.readyAt {
			continue
		}

		changed = true
		if now > row.expiresAt {
			h.changeStageLocked(row, StageWithered, revision)
			closed++
			h.stats.Closed++
			h.appendMaterialLocked(revision, farmEventClose, row.plot, row.region, false)
			continue
		}

		h.changeStageLocked(row, StageReady, revision)
		opened++
		h.stats.Opened++
		row.timerSeq++
		heap.Push(&h.expireHeap, timingEvent{at: row.expiresAt, plot: row.plot, seq: row.timerSeq})
		h.appendMaterialLocked(revision, farmEventOpen, row.plot, row.region, true)
	}

	for h.expireHeap.Len() > 0 && h.expireHeap[0].at < now {
		event := heap.Pop(&h.expireHeap).(timingEvent)
		scanned++
		row := h.plots[event.plot]
		if row == nil || event.seq != row.timerSeq || row.stage != StageReady || event.at != row.expiresAt {
			continue
		}

		changed = true
		h.changeStageLocked(row, StageWithered, revision)
		closed++
		h.stats.Closed++
		h.appendMaterialLocked(revision, farmEventClose, row.plot, row.region, false)
	}

	h.stats.Scanned = scanned
	if changed {
		h.generation = revision
	}

	return WindowReport{Now: now, Opened: opened, Closed: closed, Revision: h.generation}, nil
}

// PlotState reports one plot.
func (h *HarvestBoard) PlotState(plot string) (PlotView, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	row, exists := h.plots[plot]
	if !exists {
		return PlotView{}, false
	}
	return plotViewLocked(row), true
}

// HarvestWindow reports the harvest window of one plot.
func (h *HarvestBoard) HarvestWindow(plot string) (WindowView, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	row, exists := h.plots[plot]
	if !exists {
		return WindowView{}, false
	}
	return windowViewLocked(row), true
}

// RegionState reports the index of one region.
func (h *HarvestBoard) RegionState(region string) (RegionView, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	index, exists := h.regions[region]
	if !exists {
		return RegionView{}, false
	}
	return regionViewLocked(index), true
}

// RegionPlots lists the plots of one region.
func (h *HarvestBoard) RegionPlots(region string) ([]PlotView, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	index, exists := h.regions[region]
	if !exists {
		return nil, false
	}
	views := make([]PlotView, 0, len(index.order))
	for _, plotID := range index.order {
		row := h.plots[plotID]
		if row == nil {
			continue
		}
		views = append(views, plotViewLocked(row))
	}
	return views, true
}

// ReadyCount reports how many plots of one region are ready.
func (h *HarvestBoard) ReadyCount(region string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	index, exists := h.regions[region]
	if !exists {
		return 0
	}
	return index.ready
}

// GrowingCount reports how many plots of one region are growing.
func (h *HarvestBoard) GrowingCount(region string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	index, exists := h.regions[region]
	if !exists {
		return 0
	}
	return index.growing
}

// WitheredCount reports how many plots of one region have withered.
func (h *HarvestBoard) WitheredCount(region string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	index, exists := h.regions[region]
	if !exists {
		return 0
	}
	return index.withered
}

// NextWindow reports the next growing plot to open.
func (h *HarvestBoard) NextWindow() (PlotView, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for h.openHeap.Len() > 0 {
		event := h.openHeap[0]
		row := h.plots[event.plot]
		if row != nil && event.seq == row.timerSeq && row.stage == StageGrowing && event.at == row.readyAt {
			return plotViewLocked(row), true
		}
		heap.Pop(&h.openHeap)
	}
	return PlotView{}, false
}

// NextExpiry reports the next ready plot whose window closes.
func (h *HarvestBoard) NextExpiry() (WindowView, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for h.expireHeap.Len() > 0 {
		event := h.expireHeap[0]
		row := h.plots[event.plot]
		if row != nil && event.seq == row.timerSeq && row.stage == StageReady && event.at == row.expiresAt {
			return windowViewLocked(row), true
		}
		heap.Pop(&h.expireHeap)
	}
	return WindowView{}, false
}

// PlotCount reports how many plots the board holds.
func (h *HarvestBoard) PlotCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.plots)
}

// FarmSummary reports the shape of the board.
func (h *HarvestBoard) FarmSummary() FarmSummary {
	h.mu.Lock()
	defer h.mu.Unlock()
	return FarmSummary{
		Plots:    len(h.plots),
		Regions:  len(h.regionOrder),
		Growing:  h.stats.Growing,
		Ready:    h.stats.Ready,
		Withered: h.stats.Withered,
		Revision: h.generation,
	}
}

// Stats reports the counters of the board.
func (h *HarvestBoard) Stats() FarmStats {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stats
}

// Generation reports the current revision.
func (h *HarvestBoard) Generation() uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.generation
}

// Compact folds ended materials into live baselines.
func (h *HarvestBoard) Compact() (CompactionReport, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if !validFarmConfig(h.cfg) {
		h.noteRejectedLocked()
		return CompactionReport{}, ErrFarmConfig
	}

	before := len(h.events)
	revision := h.generation + 1
	baselines := make([]farmEvent, 0, len(h.plots))
	for _, regionID := range h.regionOrder {
		index := h.regions[regionID]
		for _, plotID := range index.order {
			row := h.plots[plotID]
			if row == nil {
				continue
			}
			baselines = append(baselines, farmEvent{
				revision: revision,
				kind:     farmEventBaseline,
				plot:     row.plot,
				region:   row.region,
				live:     row.stage != StageEmpty,
			})
		}
	}

	h.events = baselines
	h.segments = 0
	if len(baselines) > 0 {
		h.segments = 1
	}
	h.rebuildTimersLocked()

	h.generation = revision
	dropped := before - len(baselines)
	if dropped < 0 {
		dropped = 0
	}
	report := CompactionReport{
		Revision: revision,
		Before:   before,
		After:    len(baselines),
		Dropped:  dropped,
	}
	h.lastFold = report
	h.stats.Compactions++
	h.stats.Scanned = 0
	return report, nil
}

// LastCompaction reports the most recent compaction pass.
func (h *HarvestBoard) LastCompaction() CompactionReport {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.lastFold
}

// Validate checks the internal consistency of the board.
func (h *HarvestBoard) Validate() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.validateLocked()
}

func invariantError(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrFarmInvariant, fmt.Sprintf(format, args...))
}

func (h *HarvestBoard) validateLocked() error {
	if !validFarmConfig(h.cfg) {
		return invariantError("invalid config")
	}
	if len(h.regionOrder) != len(h.regions) {
		return invariantError("region order and table differ")
	}
	if len(h.cropOrder) != len(h.crops) {
		return invariantError("crop order and table differ")
	}

	seenRegions := make(map[string]struct{}, len(h.regionOrder))
	listedPlots := make(map[string]struct{}, len(h.plots))
	totalGrowing := 0
	totalReady := 0
	totalWithered := 0

	for _, regionID := range h.regionOrder {
		index := h.regions[regionID]
		if index == nil || index.spec.ID != regionID {
			return invariantError("missing region %q", regionID)
		}
		if _, duplicate := seenRegions[regionID]; duplicate {
			return invariantError("duplicate region %q", regionID)
		}
		seenRegions[regionID] = struct{}{}
		if index.spec.Capacity <= 0 {
			return invariantError("region %q has invalid capacity", regionID)
		}
		if len(index.order) > index.spec.Capacity {
			return invariantError("region %q exceeds capacity", regionID)
		}

		growing := 0
		ready := 0
		withered := 0
		for _, plotID := range index.order {
			row := h.plots[plotID]
			if row == nil {
				return invariantError("region %q lists missing plot %q", regionID, plotID)
			}
			if row.plot != plotID || row.region != regionID {
				return invariantError("plot %q region linkage mismatch", plotID)
			}
			if _, duplicate := listedPlots[plotID]; duplicate {
				return invariantError("plot %q appears in multiple region indexes", plotID)
			}
			listedPlots[plotID] = struct{}{}

			switch row.stage {
			case StageEmpty:
				if row.crop != "" || row.readyAt != 0 || row.expiresAt != 0 || row.yield != 0 {
					return invariantError("empty plot %q still carries crop timing", plotID)
				}
			case StageGrowing, StageReady, StageWithered:
				if err := validateActiveRowLocked(h.crops, row); err != nil {
					return err
				}
				switch row.stage {
				case StageGrowing:
					growing++
					totalGrowing++
				case StageReady:
					ready++
					totalReady++
				case StageWithered:
					withered++
					totalWithered++
				}
			default:
				return invariantError("plot %q has unknown stage %q", plotID, row.stage)
			}
		}

		if growing != index.growing || ready != index.ready || withered != index.withered {
			return invariantError("region %q counts do not match plots", regionID)
		}
	}

	for plotID, row := range h.plots {
		if row == nil || row.plot != plotID {
			return invariantError("plot ledger key mismatch")
		}
		index := h.regions[row.region]
		if index == nil {
			return invariantError("plot %q references missing region", plotID)
		}
		if _, listed := listedPlots[plotID]; !listed {
			return invariantError("plot %q missing from region index", plotID)
		}
	}

	if h.stats.Growing != totalGrowing || h.stats.Ready != totalReady || h.stats.Withered != totalWithered {
		return invariantError("global stage counters do not match plots")
	}
	return nil
}

func validateActiveRowLocked(crops map[string]CropSpec, row *plotRow) error {
	crop, exists := crops[row.crop]
	if !exists {
		return invariantError("plot %q references unknown crop %q", row.plot, row.crop)
	}
	if row.yield != crop.Yield {
		return invariantError("plot %q yield does not match crop", row.plot)
	}
	if row.expiresAt <= row.readyAt {
		return invariantError("plot %q window is non-positive", row.plot)
	}
	if row.expiresAt-row.readyAt != crop.Window {
		return invariantError("plot %q window length does not match crop", row.plot)
	}
	if row.revision == 0 {
		return invariantError("plot %q has zero revision", row.plot)
	}
	return nil
}
