package task

import (
	"errors"
	"sort"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the fold board.
var (
	ErrInvalidArgument   = errors.New("invalid argument")
	ErrPresetExists      = errors.New("preset already open")
	ErrPresetMissing     = errors.New("preset not open")
	ErrChannelOutOfRange = errors.New("channel outside the preset")
	ErrTapDuplicate      = errors.New("tap already staged for the channel pair")
	ErrTapMissing        = errors.New("tap not staged for the channel pair")
	ErrTapLimit          = errors.New("tap capacity exhausted")
	ErrPresetCap         = errors.New("preset capacity exhausted")
	ErrPresetSealed      = errors.New("preset is sealed")
	ErrPresetDraft       = errors.New("preset is not sealed")
	ErrEmptyDraft        = errors.New("no staged taps to seal")
	ErrStaleGeneration   = errors.New("render generation is stale")
	ErrBadLedger         = errors.New("malformed ledger")
)

// MatrixLimits bounds one fold board. MaxChannels is the largest source or
// target channel count one preset may declare, MaxTaps the staged tap capacity
// of one preset, and MaxComparePerRender the number of tap records one render
// may inspect.
type MatrixLimits struct {
	MaxPresets          int
	MaxChannels         int
	MaxTaps             int
	MaxComparePerRender int
}

// PresetView is the externally visible state of one downmix preset. Inherited
// counts the taps carried over from generations sealed before Generation.
type PresetView struct {
	PresetID       string
	Generation     uint64
	SourceChannels int
	TargetChannels int
	Sealed         bool
	Taps           int
	Inherited      int
	MasterGainPPM  int
	TrimTargets    int
}

// TapView is one staged source-to-target gain.
type TapView struct {
	PresetID      string
	Generation    uint64
	SourceChannel int
	TargetChannel int
	GainPPM       int
	Inherited     bool
}

// RenderView is the outcome of one matrix render.
type RenderView struct {
	PresetID       string
	Generation     uint64
	SourceChannels int
	TargetChannels int
	Taps           int
	TrimTargets    int
	Frames         int
}

// FoldStats counts the activity of one board.
type FoldStats struct {
	Presets  int
	Opens    int64
	Retires  int64
	Stages   int64
	Clears   int64
	Seals    int64
	Reopens  int64
	Renders  int64
	Rejected int64
	Compares int64
}

// FoldBoard compiles staged channel taps into sealed downmix matrices.
type FoldBoard struct {
	limits       MatrixLimits
	mu           sync.Mutex
	seq          uint64
	presets      map[string]*presetEntry
	stats        FoldStats
	lastCompares int64
}

// presetEntry keeps the staging state and the last sealed trims of one preset.
type presetEntry struct {
	view      PresetView
	taps      map[[2]int]*TapView
	order     [][2]int
	trims     map[int]int
	clamps    map[int]int
	inherited map[[2]int]bool
}

const defaultMasterGainPPM = 1000000

// NewFoldBoard builds an empty board with the given limits.
func NewFoldBoard(limits MatrixLimits) *FoldBoard {
	return &FoldBoard{
		limits:  limits,
		presets: make(map[string]*presetEntry),
	}
}

// validLimits reports whether every bound is a positive integer.
func validLimits(limits MatrixLimits) bool {
	return limits.MaxPresets > 0 &&
		limits.MaxChannels > 0 &&
		limits.MaxTaps > 0 &&
		limits.MaxComparePerRender > 0
}

// snapshotView returns a copy of the preset's public view with its counters
// recomputed from the single source of truth, the tap ledger.
func (p *presetEntry) snapshotView() PresetView {
	view := p.view
	view.Taps = len(p.taps)
	view.Inherited = len(p.inherited)
	view.TrimTargets = len(p.trims)
	return view
}

// Config returns the limits the board was built with.
func (b *FoldBoard) Config() MatrixLimits {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.limits
}

// ApplyLimits replaces the bounds of the board.
func (b *FoldBoard) ApplyLimits(limits MatrixLimits) error {
	if !validLimits(limits) {
		return ErrInvalidArgument
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.limits = limits
	return nil
}

// OpenPreset opens one draft preset with the given channel span.
func (b *FoldBoard) OpenPreset(id string, sourceChannels, targetChannels int) (PresetView, error) {
	if id == "" || sourceChannels <= 0 || targetChannels <= 0 {
		return PresetView{}, ErrInvalidArgument
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if sourceChannels > b.limits.MaxChannels || targetChannels > b.limits.MaxChannels {
		return PresetView{}, ErrInvalidArgument
	}
	if _, exists := b.presets[id]; exists {
		b.stats.Rejected++
		return PresetView{}, ErrPresetExists
	}
	if len(b.presets) >= b.limits.MaxPresets {
		b.stats.Rejected++
		return PresetView{}, ErrPresetCap
	}
	entry := &presetEntry{
		view: PresetView{
			PresetID:       id,
			Generation:     1,
			SourceChannels: sourceChannels,
			TargetChannels: targetChannels,
			MasterGainPPM:  defaultMasterGainPPM,
		},
		taps:      make(map[[2]int]*TapView),
		trims:     make(map[int]int),
		clamps:    make(map[int]int),
		inherited: make(map[[2]int]bool),
	}
	b.presets[id] = entry
	b.seq++
	b.stats.Presets = len(b.presets)
	b.stats.Opens++
	return entry.snapshotView(), nil
}

// RetirePreset drops one preset and its matrix.
func (b *FoldBoard) RetirePreset(id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.presets[id]; !ok {
		return ErrPresetMissing
	}
	delete(b.presets, id)
	b.seq++
	b.stats.Presets = len(b.presets)
	b.stats.Retires++
	return nil
}

// PresetInfo returns the public view of one preset.
func (b *FoldBoard) PresetInfo(id string) (PresetView, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	entry, ok := b.presets[id]
	if !ok {
		return PresetView{}, false
	}
	return entry.snapshotView(), true
}

// ListPresets returns every preset in identifier order.
func (b *FoldBoard) ListPresets() []PresetView {
	b.mu.Lock()
	defer b.mu.Unlock()
	ids := make([]string, 0, len(b.presets))
	for id := range b.presets {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	views := make([]PresetView, 0, len(ids))
	for _, id := range ids {
		views = append(views, b.presets[id].snapshotView())
	}
	return views
}
