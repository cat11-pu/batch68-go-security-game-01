package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the metric cardinality table.
var (
	ErrConfig          = errors.New("invalid cardinality config")
	ErrArgument        = errors.New("invalid cardinality argument")
	ErrSeriesLimit     = errors.New("series table full")
	ErrDuplicateSeries = errors.New("series already registered")
	ErrUnknownSeries   = errors.New("unknown series")
	ErrLabelLimit      = errors.New("series carries too many labels")
	ErrSweepOrder      = errors.New("sweep watermark does not move forward")
	ErrSnapshot        = errors.New("malformed cardinality snapshot")
	ErrInvariant       = errors.New("cardinality table invariant violated")
)

// Config bounds one metric cardinality table. MaxSeries may be tightened below
// the number of series already held; the held series are kept.
type Config struct {
	MaxSeries  int // series the table may hold
	MaxLabels  int // label pairs one series may carry
	EvictBatch int // series one sweep may drop
	MaxScan    int // entries one operation may inspect
}

// Label is one label pair of a series.
type Label struct {
	Name  string
	Value string
}

// SeriesSpec declares one metric series.
type SeriesSpec struct {
	Name   string
	Labels []Label
}

// SeriesView reports one registered series. Labels are sorted by label name.
type SeriesView struct {
	ID       string
	Name     string
	Labels   []Label
	Ordinal  int
	LastSeen uint64
	Revision uint64
}

// TouchReceipt is the outcome of one accepted touch.
type TouchReceipt struct {
	ID       string
	LastSeen uint64
	Revision uint64
}

// SweepReport describes one accepted sweep over cold series.
type SweepReport struct {
	Watermark uint64
	Before    int
	After     int
	Dropped   int
	Scanned   int
	Revision  uint64
}

// CardinalitySummary reports the shape of the series table.
type CardinalitySummary struct {
	Series      int
	Capacity    int
	Headroom    int
	LabelNames  int
	LabelValues int
	Revision    uint64
}

// Summary reports the shape of the label index.
type Summary struct {
	Series      int
	LabelNames  int
	LabelValues int
	LabelPairs  int
	Revision    uint64
}

// Stats counts the activity of one table.
type Stats struct {
	Registers int64
	Touches   int64
	Sweeps    int64
	Retires   int64
	Rejected  int64
	Restores  int64
	Evicted   int64
	Series    int
	Labels    int
	Scanned   int
	Revision  uint64
}

// seriesRow is one registered series.
type seriesRow struct {
	id       string
	name     string
	labels   []Label
	ordinal  int
	lastSeen uint64
	revision uint64
}

// MetricCardinalityCap arbitrates the series table and the label index. The
// table keeps one label combination, its registration ordinal and its last-seen
// tick per series; the index keeps every label name and every value seen in the
// table. Both subsystems share one series quota, one sweep watermark and one set
// of counters.
type MetricCardinalityCap struct {
	cfg Config

	mu           sync.Mutex
	tick         uint64
	watermark    uint64
	revision     uint64
	nextOrdinal  int
	series       map[string]*seriesRow
	labelIndex   map[string]map[string]struct{}
	stats        Stats
	lastRegister SeriesView
	lastTouch    TouchReceipt
	lastSweep    SweepReport
}

// NewMetricCardinalityCap builds a usable, empty table with the given bounds.
func NewMetricCardinalityCap(cfg Config) *MetricCardinalityCap {
	return &MetricCardinalityCap{
		cfg:        cfg,
		series:     make(map[string]*seriesRow),
		labelIndex: make(map[string]map[string]struct{}),
	}
}

// Config returns the bounds the table was built with.
func (s *MetricCardinalityCap) Config() Config {
	return s.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive. The series capacity may be tightened below the number of series
// already held and the held series are kept as they are.
func (s *MetricCardinalityCap) Configure(cfg Config) error {
	return errNotImplemented
}

// Generation reports the current revision.
func (s *MetricCardinalityCap) Generation() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return 0
}

// Tick reports the newest registration or touch tick.
func (s *MetricCardinalityCap) Tick() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return 0
}

// RegisterSeries registers one label combination as a time series. The name and
// every label name and value must be non-empty, a label name may appear once,
// and the combination must not already be held.
func (s *MetricCardinalityCap) RegisterSeries(spec SeriesSpec) (SeriesView, error) {
	return SeriesView{}, errNotImplemented
}

// Series reports one registered series by identifier.
func (s *MetricCardinalityCap) Series(id string) (SeriesView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return SeriesView{}, false
}

// SeriesIDs lists the registered series identifiers in ascending order.
func (s *MetricCardinalityCap) SeriesIDs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return nil
}

// Lookup reports the series with the given name and label combination.
func (s *MetricCardinalityCap) Lookup(name string, labels []Label) (SeriesView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return SeriesView{}, false
}

// Touch marks one series as seen at the next tick.
func (s *MetricCardinalityCap) Touch(id string) (TouchReceipt, error) {
	return TouchReceipt{}, errNotImplemented
}

// Sweep drops up to the configured batch of series whose last-seen tick is
// older than the watermark. The watermark must move forward and must not lie
// beyond the newest tick.
func (s *MetricCardinalityCap) Sweep(watermark uint64) (SweepReport, error) {
	return SweepReport{}, errNotImplemented
}

// Retire removes one series and releases the quota and the label values it
// alone held.
func (s *MetricCardinalityCap) Retire(id string) error {
	return errNotImplemented
}

// LabelNames lists the label names held by the table in ascending order.
func (s *MetricCardinalityCap) LabelNames() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return nil
}

// LabelValues lists the values held for one label name in ascending order.
func (s *MetricCardinalityCap) LabelValues(name string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return nil
}

// SeriesByLabel lists, in ascending identifier order, the series carrying one
// label value.
func (s *MetricCardinalityCap) SeriesByLabel(name, value string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return nil
}

// Cardinality reports the size of the series table and the label index.
func (s *MetricCardinalityCap) Cardinality() CardinalitySummary {
	s.mu.Lock()
	defer s.mu.Unlock()
	return CardinalitySummary{}
}

// Headroom reports how many series may still be registered. It never goes
// below zero when the capacity was tightened below the held series.
func (s *MetricCardinalityCap) Headroom() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return 0
}

// Snapshot exports the table as opaque bytes.
func (s *MetricCardinalityCap) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole table with one exported earlier. The bounds, ticks,
// series, label index, sweep watermark and counters of the snapshot are
// restored together. A snapshot the table produced itself must be accepted even
// when the series capacity was tightened below the number of held series; a
// malformed payload is rejected atomically.
func (s *MetricCardinalityCap) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the table.
func (s *MetricCardinalityCap) Validate() error {
	return errNotImplemented
}

// Summary reports the shape of the table.
func (s *MetricCardinalityCap) Summary() Summary {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Summary{}
}

// Stats reports the counters of the table.
func (s *MetricCardinalityCap) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Stats{}
}

// LastRegister reports the most recent accepted registration.
func (s *MetricCardinalityCap) LastRegister() SeriesView {
	s.mu.Lock()
	defer s.mu.Unlock()
	return SeriesView{}
}

// LastTouch reports the most recent accepted touch.
func (s *MetricCardinalityCap) LastTouch() TouchReceipt {
	s.mu.Lock()
	defer s.mu.Unlock()
	return TouchReceipt{}
}

// LastSweep reports the most recent accepted sweep.
func (s *MetricCardinalityCap) LastSweep() SweepReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	return SweepReport{}
}
