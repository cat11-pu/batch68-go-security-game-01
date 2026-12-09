package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the input sequence gate.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrStreamExists    = errors.New("stream already registered")
	ErrStreamBudget    = errors.New("stream budget exhausted")
	ErrUnknownStream   = errors.New("unknown stream")
	ErrStreamRetired   = errors.New("stream already retired")
	ErrBadSnapshot     = errors.New("malformed snapshot")
)

// Reasons recorded on input verdicts.
const (
	ReasonApplied   = "applied"
	ReasonBuffered  = "buffered"
	ReasonStale     = "stale-sequence"
	ReasonDuplicate = "duplicate-sequence"
	ReasonWindow    = "outside-reorder-window"
	ReasonBufferCap = "reorder-buffer-full"
)

// InputGateConfig bounds one gate.
type InputGateConfig struct {
	MaxStreams    int
	ReorderWindow uint64
	MaxBuffered   int
	MaxLookups    int
}

// InputFrame is one player input carrying a per-stream sequence number.
type InputFrame struct {
	StreamID string
	Sequence uint64
	Action   string
}

// InputVerdict is the disposition of one submitted input.
type InputVerdict struct {
	Accepted     bool
	Applied      bool
	Buffered     bool
	Reason       string
	Lookups      int
	LastSequence uint64
	Epoch        uint64
}

// StreamStatus is the externally visible state of one input stream.
type StreamStatus struct {
	StreamID     string
	LastSequence uint64
	Buffered     int
	Retired      bool
	Epoch        uint64
}

// InputGateStats counts the activity of one gate.
type InputGateStats struct {
	Epoch      uint64
	Streams    int
	Applied    int
	Stale      int
	Duplicates int
	Window     int
	Retired    int
	Rejected   int
}

// InputSequenceGate admits each input sequence at most once and applies
// sequences in order within a bounded reorder window.
type InputSequenceGate struct {
	cfg     InputGateConfig
	mu      sync.Mutex
	epoch   uint64
	streams map[string]*inputStream
	stats   InputGateStats
}

// inputStream is one stream and the state that is not part of its public view.
type inputStream struct {
	streamID string
	floor    uint64
	highest  uint64
	pending  map[uint64]string
	retired  bool
}

// NewInputSequenceGate builds an empty gate with the given bounds.
func NewInputSequenceGate(cfg InputGateConfig) *InputSequenceGate {
	return &InputSequenceGate{
		cfg:     cfg,
		epoch:   1,
		streams: make(map[string]*inputStream),
	}
}

// Config returns the bounds the gate was built with.
func (g *InputSequenceGate) Config() InputGateConfig {
	return g.cfg
}

// RegisterStream opens one input stream if the stream budget allows it.
func (g *InputSequenceGate) RegisterStream(streamID string) (StreamStatus, error) {
	return StreamStatus{}, errNotImplemented
}

// SubmitInput admits, buffers or rejects one input frame.
func (g *InputSequenceGate) SubmitInput(frame InputFrame) (InputVerdict, error) {
	return InputVerdict{}, errNotImplemented
}

// InspectStream reports the public view of one input stream.
func (g *InputSequenceGate) InspectStream(streamID string) (StreamStatus, bool) {
	return StreamStatus{}, false
}

// RetireStream closes one input stream for further input.
func (g *InputSequenceGate) RetireStream(streamID string) error {
	return errNotImplemented
}

// PendingActions reports how many buffered actions are waiting for their gap.
func (g *InputSequenceGate) PendingActions(streamID string) int {
	return 0
}

// StreamCount returns how many streams are registered.
func (g *InputSequenceGate) StreamCount() int {
	return 0
}

// NodeEpoch returns the current serving epoch.
func (g *InputSequenceGate) NodeEpoch() uint64 {
	return 0
}

// GateStats reports the counters of the gate.
func (g *InputSequenceGate) GateStats() InputGateStats {
	return InputGateStats{}
}

// Snapshot exports streams, sequence progress, buffered actions and counters.
func (g *InputSequenceGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole gate state with a snapshot.
func (g *InputSequenceGate) Restore(data []byte) error {
	return errNotImplemented
}
