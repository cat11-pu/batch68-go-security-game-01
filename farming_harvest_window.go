package task

import (
	"errors"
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

// RegionView reports the index of one farming region.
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
}

// farmEvent is one internal material line.
type farmEvent struct {
	revision uint64
	kind     string
	plot     string
	region   string
	live     bool
}

// HarvestBoard arbitrates plots and their region index.
type HarvestBoard struct {
	cfg FarmConfig

	mu         sync.Mutex
	generation uint64
	now        int64
	regions    map[string]RegionSpec
	crops      map[string]CropSpec
	plots      map[string]*plotRow
	events     []farmEvent
	segments   int
	lastFold   CompactionReport
	stats      FarmStats
}

// NewHarvestBoard builds a usable, empty board with the given bounds.
func NewHarvestBoard(cfg FarmConfig) *HarvestBoard {
	return &HarvestBoard{
		cfg:     cfg,
		regions: make(map[string]RegionSpec),
		crops:   make(map[string]CropSpec),
		plots:   make(map[string]*plotRow),
	}
}

// Config returns the bounds the board was built with.
func (h *HarvestBoard) Config() FarmConfig {
	return h.cfg
}

// Reconfigure replaces the bounds used by later operations.
func (h *HarvestBoard) Reconfigure(cfg FarmConfig) error {
	return errNotImplemented
}

// RegisterRegion declares one farming region.
func (h *HarvestBoard) RegisterRegion(spec RegionSpec) error {
	return errNotImplemented
}

// RegisterCrop declares one crop.
func (h *HarvestBoard) RegisterCrop(spec CropSpec) error {
	return errNotImplemented
}

// Crops lists the declared crops.
func (h *HarvestBoard) Crops() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return nil
}

// Regions lists the declared regions.
func (h *HarvestBoard) Regions() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return nil
}

// Plant puts one crop on one plot.
func (h *HarvestBoard) Plant(plot, region, crop string, at int64) (PlotView, error) {
	return PlotView{}, errNotImplemented
}

// Tend shortens the grow time of one growing plot.
func (h *HarvestBoard) Tend(plot string) (PlotView, error) {
	return PlotView{}, errNotImplemented
}

// Harvest collects one crop inside its window.
func (h *HarvestBoard) Harvest(plot, player string, at int64) (HarvestView, error) {
	return HarvestView{}, errNotImplemented
}

// Clear empties one plot.
func (h *HarvestBoard) Clear(plot string) (PlotView, error) {
	return PlotView{}, errNotImplemented
}

// Advance moves the clock and opens or closes harvest windows in batch.
func (h *HarvestBoard) Advance(now int64) (WindowReport, error) {
	return WindowReport{}, errNotImplemented
}

// PlotState reports one plot.
func (h *HarvestBoard) PlotState(plot string) (PlotView, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return PlotView{}, false
}

// HarvestWindow reports the harvest window of one plot.
func (h *HarvestBoard) HarvestWindow(plot string) (WindowView, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return WindowView{}, false
}

// RegionState reports the index of one region.
func (h *HarvestBoard) RegionState(region string) (RegionView, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return RegionView{}, false
}

// RegionPlots lists the plots of one region.
func (h *HarvestBoard) RegionPlots(region string) ([]PlotView, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return nil, false
}

// ReadyCount reports how many plots of one region are ready.
func (h *HarvestBoard) ReadyCount(region string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return 0
}

// GrowingCount reports how many plots of one region are growing.
func (h *HarvestBoard) GrowingCount(region string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return 0
}

// WitheredCount reports how many plots of one region have withered.
func (h *HarvestBoard) WitheredCount(region string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return 0
}

// NextWindow reports the next growing plot to open.
func (h *HarvestBoard) NextWindow() (PlotView, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return PlotView{}, false
}

// NextExpiry reports the next ready plot whose window closes.
func (h *HarvestBoard) NextExpiry() (WindowView, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return WindowView{}, false
}

// PlotCount reports how many plots the board holds.
func (h *HarvestBoard) PlotCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return 0
}

// FarmSummary reports the shape of the board.
func (h *HarvestBoard) FarmSummary() FarmSummary {
	h.mu.Lock()
	defer h.mu.Unlock()
	return FarmSummary{}
}

// Stats reports the counters of the board.
func (h *HarvestBoard) Stats() FarmStats {
	h.mu.Lock()
	defer h.mu.Unlock()
	return FarmStats{}
}

// Generation reports the current revision.
func (h *HarvestBoard) Generation() uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.generation
}

// Compact folds ended materials into live baselines.
func (h *HarvestBoard) Compact() (CompactionReport, error) {
	return CompactionReport{}, errNotImplemented
}

// LastCompaction reports the most recent compaction pass.
func (h *HarvestBoard) LastCompaction() CompactionReport {
	h.mu.Lock()
	defer h.mu.Unlock()
	return CompactionReport{}
}

// Validate checks the internal consistency of the board.
func (h *HarvestBoard) Validate() error {
	return errNotImplemented
}

// Snapshot exports the board as opaque bytes.
func (h *HarvestBoard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole board with one exported earlier.
func (h *HarvestBoard) Restore(data []byte) error {
	return errNotImplemented
}
