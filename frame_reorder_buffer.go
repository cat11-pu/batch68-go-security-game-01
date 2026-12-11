package task

import (
	"encoding/json"
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the slice frame assembler.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrFrameExists     = errors.New("frame already open")
	ErrFrameMissing    = errors.New("frame not buffered")
	ErrFrameRetired    = errors.New("frame already retired")
	ErrFrameState      = errors.New("frame stage does not allow the action")
	ErrSliceIndex      = errors.New("slice index outside the frame plan")
	ErrSliceRepeated   = errors.New("slice index already attached")
	ErrStaleSlice      = errors.New("slice generation is stale")
	ErrFrameIncomplete = errors.New("frame still has missing Slices")
	ErrFrameCap        = errors.New("frame capacity exhausted")
	ErrSliceCap        = errors.New("slice capacity exhausted")
	ErrPendingCap      = errors.New("pending frame queue exhausted")
	ErrBadLedger       = errors.New("malformed frame ledger")
)

// Stages kept by the slice frame assembler.
const (
	FrameCollecting = "collecting"
	FrameSealed     = "sealed"
	FrameQueued     = "queued"
	FramePresented  = "presented"
	FrameAbandoned  = "abandoned"
)

// FrameLimits bounds one assembler. MaxComparePerAttach caps the frame records
// one slice submission may inspect.
type FrameLimits struct {
	MaxFrames           int
	MaxSlicesPerFrame   int
	MaxPendingFrames    int
	MaxComparePerAttach int
}

// FrameView is the externally visible state of one assembled frame.
type FrameView struct {
	Frame      uint64
	Generation uint64
	Slices     int
	Attached   int
	Stage      string
}

// SliceView is one attached slice. Compared is the number of frame records
// inspected by the attaching call and never exceeds MaxComparePerAttach.
type SliceView struct {
	Frame      uint64
	Index      int
	PTSms      int
	Generation uint64
	Compared   int
}

// AssembleStats counts the activity of one assembler.
type AssembleStats struct {
	Frames   int
	Opens    int
	Seals    int
	Abandons int
	Presents int
	Slices   int64
	Promotes int64
	Sweeps   int64
	Rejected int64
	Compares int64
}

// SliceFrameAssembler assembles the video slices of every display frame,
// seals complete frames and hands them to the presenter in frame order.
type SliceFrameAssembler struct {
	limits     FrameLimits
	mu         sync.Mutex
	generation uint64
	watermark  uint64
	frames     map[uint64]*frameRecord
	pending    []uint64
	stats      AssembleStats
}

// frameRecord keeps the slices of one frame.
type frameRecord struct {
	view   FrameView
	Slices map[int]SliceView
}

// NewSliceFrameAssembler builds an empty assembler at generation one.
func NewSliceFrameAssembler(limits FrameLimits) *SliceFrameAssembler {
	return &SliceFrameAssembler{
		limits:     limits,
		generation: 1,
		frames:     make(map[uint64]*frameRecord),
	}
}

// ApplyLimits replaces the bounds of the assembler. Invalid bounds are
// rejected and leave the current bounds untouched.
func (a *SliceFrameAssembler) ApplyLimits(limits FrameLimits) error {
	return errNotImplemented
}

// Limits returns the bounds the assembler was built with.
func (a *SliceFrameAssembler) Limits() FrameLimits {
	return FrameLimits{}
}

// OpenFrame starts collecting the slices of one frame.
func (a *SliceFrameAssembler) OpenFrame(frame uint64, Slices int) (FrameView, error) {
	return FrameView{}, errNotImplemented
}

// FrameInfo returns the public view of one buffered frame.
func (a *SliceFrameAssembler) FrameInfo(frame uint64) (FrameView, bool) {
	return FrameView{}, false
}

// ListFrames returns every buffered frame ordered by frame number.
func (a *SliceFrameAssembler) ListFrames() []FrameView {
	return nil
}

// Watermark reports the newest presented frame.
func (a *SliceFrameAssembler) Watermark() uint64 {
	return 0
}

// SetWatermark moves the presentation watermark forward, retiring every frame
// at or below the new watermark.
func (a *SliceFrameAssembler) SetWatermark(frame uint64) (int, error) {
	return 0, errNotImplemented
}

// SetGeneration advances the assembler generation and abandons frames opened
// under older generations.
func (a *SliceFrameAssembler) SetGeneration(generation uint64) (int, error) {
	return 0, errNotImplemented
}

// Generation reports the current assembler generation.
func (a *SliceFrameAssembler) Generation() uint64 {
	return 0
}

// Stats reports the counters of the assembler.
func (a *SliceFrameAssembler) Stats() AssembleStats {
	return AssembleStats{}
}

// ledgerSnapshot is the internal form sealed inside the frozen payload.
type ledgerSnapshot struct {
	Limits     FrameLimits
	Generation uint64
	Watermark  uint64
	Frames     []frameSnapshot
	Stats      AssembleStats
}

// frameSnapshot is the frozen state of one frame, including its stage and
// attached slices.
type frameSnapshot struct {
	View   FrameView
	Slices []SliceView
}

// marshalFrameLedger encodes the payload that FreezeLedger seals.
func marshalFrameLedger(snap ledgerSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}

// validFrameLimits reports whether the bounds are usable.
func validFrameLimits(limits FrameLimits) bool {
	return limits.MaxFrames > 0 &&
		limits.MaxSlicesPerFrame > 0 &&
		limits.MaxPendingFrames > 0 &&
		limits.MaxComparePerAttach > 0
}
