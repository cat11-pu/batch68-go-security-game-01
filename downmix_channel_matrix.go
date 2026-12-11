package task

import (
	"errors"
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
	limits  MatrixLimits
	mu      sync.Mutex
	seq     uint64
	presets map[string]*presetEntry
	stats   FoldStats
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

// NewFoldBoard builds an empty board with the given limits.
func NewFoldBoard(limits MatrixLimits) *FoldBoard {
	return &FoldBoard{
		limits:  limits,
		presets: make(map[string]*presetEntry),
	}
}

// Config returns the limits the board was built with.
func (b *FoldBoard) Config() MatrixLimits {
	return b.limits
}

// ApplyLimits replaces the bounds of the board.
func (b *FoldBoard) ApplyLimits(limits MatrixLimits) error {
	return errNotImplemented
}

// OpenPreset opens one draft preset with the given channel span.
func (b *FoldBoard) OpenPreset(id string, sourceChannels, targetChannels int) (PresetView, error) {
	return PresetView{}, errNotImplemented
}

// RetirePreset drops one preset and its matrix.
func (b *FoldBoard) RetirePreset(id string) error {
	return errNotImplemented
}

// PresetInfo returns the public view of one preset.
func (b *FoldBoard) PresetInfo(id string) (PresetView, bool) {
	return PresetView{}, false
}

// ListPresets returns every preset in identifier order.
func (b *FoldBoard) ListPresets() []PresetView {
	return nil
}
