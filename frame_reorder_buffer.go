package task

import (
	"bytes"
	"container/heap"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"sync"
)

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
	hasWater   bool
	frames     map[uint64]*frameRecord
	pending    []uint64
	pendingN   int
	sealed     frameIDHeap
	stats      AssembleStats
}

// frameRecord keeps the slices of one frame.
type frameRecord struct {
	view   FrameView
	slices []SliceView
}

// frameIDHeap orders sealed frame numbers so promotion always hands out the
// lowest display frame without scanning the whole pending queue.
type frameIDHeap []uint64

func (h frameIDHeap) Len() int           { return len(h) }
func (h frameIDHeap) Less(i, j int) bool { return h[i] < h[j] }
func (h frameIDHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *frameIDHeap) Push(x any)        { *h = append(*h, x.(uint64)) }
func (h *frameIDHeap) Pop() any {
	old := *h
	n := len(old)
	frame := old[n-1]
	*h = old[:n-1]
	return frame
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
	if !validFrameLimits(limits) {
		return ErrInvalidArgument
	}
	a.mu.Lock()
	a.limits = limits
	a.mu.Unlock()
	return nil
}

// Limits returns the bounds the assembler was built with.
func (a *SliceFrameAssembler) Limits() FrameLimits {
	a.mu.Lock()
	limits := a.limits
	a.mu.Unlock()
	return limits
}

// OpenFrame starts collecting the slices of one frame.
func (a *SliceFrameAssembler) OpenFrame(frame uint64, Slices int) (FrameView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if Slices <= 0 {
		a.stats.Rejected++
		return FrameView{}, ErrInvalidArgument
	}
	if Slices > a.limits.MaxSlicesPerFrame {
		a.stats.Rejected++
		return FrameView{}, ErrSliceCap
	}
	if a.isRetiredLocked(frame) {
		a.stats.Rejected++
		return FrameView{}, ErrFrameRetired
	}
	if _, ok := a.frames[frame]; ok {
		a.stats.Rejected++
		return FrameView{}, ErrFrameExists
	}
	if len(a.frames) >= a.limits.MaxFrames {
		a.stats.Rejected++
		return FrameView{}, ErrFrameCap
	}

	view := FrameView{
		Frame:      frame,
		Generation: a.generation,
		Slices:     Slices,
		Attached:   0,
		Stage:      FrameCollecting,
	}
	a.frames[frame] = &frameRecord{view: view}
	a.stats.Frames++
	a.stats.Opens++
	return view, nil
}

// FrameInfo returns the public view of one buffered frame.
func (a *SliceFrameAssembler) FrameInfo(frame uint64) (FrameView, bool) {
	a.mu.Lock()
	rec, ok := a.frames[frame]
	if !ok {
		a.mu.Unlock()
		return FrameView{}, false
	}
	view := rec.view
	a.mu.Unlock()
	return view, true
}

// ListFrames returns every buffered frame ordered by frame number.
func (a *SliceFrameAssembler) ListFrames() []FrameView {
	a.mu.Lock()
	views := make([]FrameView, 0, len(a.frames))
	for _, rec := range a.frames {
		views = append(views, rec.view)
	}
	a.mu.Unlock()
	sort.Slice(views, func(i, j int) bool { return views[i].Frame < views[j].Frame })
	return views
}

// Watermark reports the newest presented frame.
func (a *SliceFrameAssembler) Watermark() uint64 {
	a.mu.Lock()
	watermark := a.watermark
	a.mu.Unlock()
	return watermark
}

// SetWatermark moves the presentation watermark forward, retiring every frame
// at or below the new watermark.
func (a *SliceFrameAssembler) SetWatermark(frame uint64) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.hasWater && frame <= a.watermark {
		a.stats.Rejected++
		return 0, ErrInvalidArgument
	}
	a.watermark = frame
	a.hasWater = true
	retired := 0
	for id, rec := range a.frames {
		if id > frame {
			continue
		}
		if rec.view.Stage == FrameSealed || rec.view.Stage == FrameQueued {
			a.pendingN--
		}
		delete(a.frames, id)
		retired++
	}
	if retired > 0 {
		a.stats.Frames -= retired
		a.stats.Abandons += retired
		a.compactPendingLocked()
	}
	return retired, nil
}

// SetGeneration advances the assembler generation and abandons frames opened
// under older generations.
func (a *SliceFrameAssembler) SetGeneration(generation uint64) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if generation <= a.generation {
		a.stats.Rejected++
		return 0, ErrInvalidArgument
	}
	a.generation = generation
	retired := 0
	for id, rec := range a.frames {
		if rec.view.Generation >= generation {
			continue
		}
		delete(a.frames, id)
		retired++
	}
	a.pending = nil
	a.pendingN = 0
	a.sealed = nil
	if retired > 0 {
		a.stats.Frames -= retired
		a.stats.Abandons += retired
	}
	return retired, nil
}

// Generation reports the current assembler generation.
func (a *SliceFrameAssembler) Generation() uint64 {
	a.mu.Lock()
	generation := a.generation
	a.mu.Unlock()
	return generation
}

// Stats reports the counters of the assembler.
func (a *SliceFrameAssembler) Stats() AssembleStats {
	a.mu.Lock()
	stats := a.stats
	a.mu.Unlock()
	return stats
}

// ledgerSnapshot is the internal form sealed inside the frozen payload.
type ledgerSnapshot struct {
	Limits     FrameLimits
	Generation uint64
	Watermark  uint64
	HasWater   bool
	Frames     []frameSnapshot
	Pending    []uint64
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
	payload, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(payload)
	return json.Marshal(frameLedgerEnvelope{
		Version:  frameLedgerVersion,
		Snapshot: json.RawMessage(payload),
		Checksum: hex.EncodeToString(sum[:]),
	})
}

const frameLedgerVersion = 1

type frameLedgerEnvelope struct {
	Version  int             `json:"version"`
	Snapshot json.RawMessage `json:"snapshot"`
	Checksum string          `json:"checksum"`
}

func unmarshalFrameLedger(data []byte) (ledgerSnapshot, error) {
	var snap ledgerSnapshot
	if len(data) == 0 {
		return snap, ErrBadLedger
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var env frameLedgerEnvelope
	if err := dec.Decode(&env); err != nil {
		return snap, ErrBadLedger
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return snap, ErrBadLedger
	}
	if env.Version != frameLedgerVersion || len(env.Snapshot) == 0 {
		return snap, ErrBadLedger
	}
	got, err := hex.DecodeString(env.Checksum)
	if err != nil || len(got) != sha256.Size {
		return snap, ErrBadLedger
	}
	want := sha256.Sum256(env.Snapshot)
	if !bytes.Equal(got, want[:]) {
		return snap, ErrBadLedger
	}
	payloadDec := json.NewDecoder(bytes.NewReader(env.Snapshot))
	payloadDec.DisallowUnknownFields()
	if err := payloadDec.Decode(&snap); err != nil {
		return ledgerSnapshot{}, ErrBadLedger
	}
	var payloadTrailing any
	if err := payloadDec.Decode(&payloadTrailing); err != io.EOF {
		return ledgerSnapshot{}, ErrBadLedger
	}
	return snap, nil
}

func (a *SliceFrameAssembler) compactPendingLocked() {
	if len(a.pending) <= a.pendingN*2+64 {
		return
	}
	kept := a.pending[:0]
	for _, frame := range a.pending {
		rec, ok := a.frames[frame]
		if ok && (rec.view.Stage == FrameSealed || rec.view.Stage == FrameQueued) {
			kept = append(kept, frame)
		}
	}
	a.pending = kept
}

func (a *SliceFrameAssembler) pushSealedLocked(frame uint64) {
	a.pending = append(a.pending, frame)
	a.pendingN++
	heap.Push(&a.sealed, frame)
}

func (a *SliceFrameAssembler) popSealedLocked() (uint64, bool) {
	for len(a.sealed) > 0 {
		frame := heap.Pop(&a.sealed).(uint64)
		rec, ok := a.frames[frame]
		if ok && rec.view.Stage == FrameSealed {
			return frame, true
		}
	}
	return 0, false
}

func (a *SliceFrameAssembler) isRetiredLocked(frame uint64) bool {
	return a.hasWater && frame <= a.watermark
}

// validFrameLimits reports whether the bounds are usable.
func validFrameLimits(limits FrameLimits) bool {
	return limits.MaxFrames > 0 &&
		limits.MaxSlicesPerFrame > 0 &&
		limits.MaxPendingFrames > 0 &&
		limits.MaxComparePerAttach > 0
}
