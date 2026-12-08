package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering charts, lights and publishing pages.
var (
	ErrInvalidConfig = errors.New("invalid bake config")
	ErrInvalidChart  = errors.New("invalid chart spec")
	ErrChartExists   = errors.New("chart already registered")
	ErrUnknownChart  = errors.New("unknown chart")
	ErrInvalidLight  = errors.New("invalid light spec")
	ErrUnknownLight  = errors.New("unknown light")
	ErrNoSuchTile    = errors.New("tile index out of range")
	ErrBadSnapshot   = errors.New("malformed bake snapshot")
)

// BakeConfig carries the per-frame budgets and convergence thresholds.
type BakeConfig struct {
	TileSize          int
	MaxTilesPerFrame  int
	MaxRaysPerFrame   int
	MaxSamplesPerTile int
	VarianceThreshold float64
	MaxPages          int
	MaxCharts         int
}

// ChartSpec describes one lightmap chart.
type ChartSpec struct {
	ID       string
	Width    int
	Height   int
	Page     int
	Priority int
}

// LightSpec describes one light and the charts it influences.
type LightSpec struct {
	ID      string
	Version uint32
	Charts  []string
}

// TileState is one lightmap tile of a chart.
type TileState struct {
	Chart     string
	Index     int
	Samples   int
	Radiance  float64
	Variance  float64
	Converged bool
	Dirty     bool
}

// ChartState summarises one chart.
type ChartState struct {
	ID        string
	Page      int
	Version   uint32
	Dirty     bool
	Samples   int
	Converged bool
}

// PageState is one published lightmap page.
type PageState struct {
	Page      int
	Version   uint32
	Published bool
	Tiles     int
	Charts    int
}

// BakeReport summarises one bake frame.
type BakeReport struct {
	FrameID         uint64
	TilesBaked      int
	RaysUsed        int
	Samples         int
	PublishedPages  []int
	BudgetExhausted bool
	DirtyRemaining  int
}

// BakeStats reports lifetime counters.
type BakeStats struct {
	Charts       int
	DirtyMarks   int
	Resets       int
	TilesBaked   int
	RaysUsed     int
	PublishCount int
	BudgetHits   int
}

// LightmapProgressiveBake owns chart tiles, light versions, the dirty set and
// the published pages.
type LightmapProgressiveBake struct {
	cfg BakeConfig
	mu  sync.Mutex
}

// NewLightmapProgressiveBake builds a binder with the given budgets.
func NewLightmapProgressiveBake(cfg BakeConfig) *LightmapProgressiveBake {
	return &LightmapProgressiveBake{cfg: cfg}
}

// Config returns the budgets the binder was built with.
func (b *LightmapProgressiveBake) Config() BakeConfig {
	return b.cfg
}

// RegisterChart validates and installs one chart.
func (b *LightmapProgressiveBake) RegisterChart(spec ChartSpec) error {
	return errNotImplemented
}

// Chart returns one registered chart.
func (b *LightmapProgressiveBake) Chart(id string) (ChartState, bool) {
	return ChartState{}, false
}

// TileCount returns the number of tiles of one chart.
func (b *LightmapProgressiveBake) TileCount(chartID string) (int, error) {
	return 0, errNotImplemented
}

// RegisterLight installs or updates one light and marks its charts dirty.
func (b *LightmapProgressiveBake) RegisterLight(spec LightSpec) error {
	return errNotImplemented
}

// Light returns one registered light.
func (b *LightmapProgressiveBake) Light(id string) (LightSpec, bool) {
	return LightSpec{}, false
}

// TouchLight bumps the version of one light and re-dirties its influence set.
func (b *LightmapProgressiveBake) TouchLight(lightID string) error {
	return errNotImplemented
}

// MarkDirty clears every accumulated sample of one chart and queues it again.
func (b *LightmapProgressiveBake) MarkDirty(chartID string) error {
	return errNotImplemented
}

// DirtyCharts returns the charts waiting for a bake in scheduling order.
func (b *LightmapProgressiveBake) DirtyCharts() []string {
	return nil
}

// BakeFrame bakes within the frame budgets and publishes every page whose
// charts have all converged.
func (b *LightmapProgressiveBake) BakeFrame(frameID uint64) (BakeReport, error) {
	return BakeReport{}, errNotImplemented
}

// Tile returns one tile of one chart.
func (b *LightmapProgressiveBake) Tile(chartID string, index int) (TileState, bool) {
	return TileState{}, false
}

// Page returns the published state of one page.
func (b *LightmapProgressiveBake) Page(page int) (PageState, bool) {
	return PageState{}, false
}

// Stats reports lifetime counters.
func (b *LightmapProgressiveBake) Stats() BakeStats {
	return BakeStats{}
}

// Snapshot exports charts, lights, tiles and pages.
func (b *LightmapProgressiveBake) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole binder state from a snapshot.
func (b *LightmapProgressiveBake) Restore(data []byte) error {
	return errNotImplemented
}
