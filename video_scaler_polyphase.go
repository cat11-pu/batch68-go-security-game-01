package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while building the kernel table, mapping output pixels and
// scaling tiles.
var (
	ErrBadConfig   = errors.New("invalid scaler configuration")
	ErrPixelRange  = errors.New("output pixel out of range")
	ErrPhaseRange  = errors.New("phase index out of range")
	ErrTileRange   = errors.New("tile index out of range")
	ErrBadSnapshot = errors.New("malformed scaler snapshot")
)

// ScalerConfig carries the source and destination geometry, the kernel
// description and the per frame limits.
type ScalerConfig struct {
	SrcWidth        int
	SrcHeight       int
	DstWidth        int
	DstHeight       int
	Kernel          string
	Sharpness       float64
	Phases          int
	ChromaSubsample string
	MaxTapsPerFrame int
	MaxTiles        int
	TileHeight      int
}

// ScalePoint is one output pixel mapped back to the input grid.
type ScalePoint struct {
	X      int
	Y      int
	PhaseX int
	PhaseY int
	SrcX   int
	SrcY   int
}

// KernelInfo describes the built polyphase kernel table.
type KernelInfo struct {
	Taps       int
	Phases     int
	Level      int
	Downgraded bool
}

// TileReport summarises one scaled tile.
type TileReport struct {
	Tile     int
	StartRow int
	Rows     int
	Taps     int
	Level    int
	Clamped  int
	Done     bool
}

// ChromaPhase carries the horizontal and vertical chroma sample offsets.
type ChromaPhase struct {
	Horizontal float64
	Vertical   float64
}

// ScaleStats reports the running counters of the scaler.
type ScaleStats struct {
	Tiles      int
	Taps       int
	Clamped    int
	Downgrades int
	Resets     int
	Rows       int
}

// ScaleResult summarises one full frame scaling pass.
type ScaleResult struct {
	Rows  int
	Taps  int
	Level int
	Tiles int
}

// VideoScalerPolyphase owns the kernel table, the phase remainders, the row
// cache and the tile plan.
type VideoScalerPolyphase struct {
	cfg ScalerConfig
	mu  sync.Mutex
}

// NewVideoScalerPolyphase builds a scaler with the given configuration.
func NewVideoScalerPolyphase(cfg ScalerConfig) (*VideoScalerPolyphase, error) {
	return &VideoScalerPolyphase{cfg: cfg}, nil
}

// Config returns the configuration the scaler was built with.
func (v *VideoScalerPolyphase) Config() ScalerConfig {
	return v.cfg
}

// BuildKernel builds the polyphase kernel table for the current ratio.
func (v *VideoScalerPolyphase) BuildKernel() (KernelInfo, error) {
	return KernelInfo{}, errNotImplemented
}

// MapPixel maps one output pixel back to the input grid and its phase.
func (v *VideoScalerPolyphase) MapPixel(x int, y int) (ScalePoint, error) {
	return ScalePoint{}, errNotImplemented
}

// PhaseCoefficients returns the normalised taps of one phase index.
func (v *VideoScalerPolyphase) PhaseCoefficients(phase int) ([]float64, error) {
	return nil, errNotImplemented
}

// ChromaPhase returns the chroma sample offsets for the configured format.
func (v *VideoScalerPolyphase) ChromaPhase() (ChromaPhase, error) {
	return ChromaPhase{}, errNotImplemented
}

// ScaleTile scales one tile of the destination frame.
func (v *VideoScalerPolyphase) ScaleTile(index int) (TileReport, error) {
	return TileReport{}, errNotImplemented
}

// ScaleAll scales the whole destination frame tile by tile.
func (v *VideoScalerPolyphase) ScaleAll() (ScaleResult, error) {
	return ScaleResult{}, errNotImplemented
}

// TilePlan returns the tile plan of the current frame.
func (v *VideoScalerPolyphase) TilePlan() []TileReport {
	return nil
}

// SetKernelLevel selects a kernel level, lowering the tap count when the
// budget is smaller than the current level.
func (v *VideoScalerPolyphase) SetKernelLevel(level int) error {
	return errNotImplemented
}

// Reset clears the phase remainders and row cache after a format change.
func (v *VideoScalerPolyphase) Reset(reason string) error {
	return errNotImplemented
}

// Stats returns the tile, tap, clamp, downgrade and reset counters.
func (v *VideoScalerPolyphase) Stats() ScaleStats {
	return ScaleStats{}
}

// Tiles returns the number of tiles in the current plan.
func (v *VideoScalerPolyphase) Tiles() int {
	return 0
}

// Snapshot exports the kernel level, phase remainders, row cache and stats.
func (v *VideoScalerPolyphase) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole scaler state from a snapshot.
func (v *VideoScalerPolyphase) Restore(data []byte) error {
	return errNotImplemented
}
