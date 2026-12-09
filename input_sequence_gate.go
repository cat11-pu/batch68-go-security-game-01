package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"sync"
)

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
	if streamID == "" {
		return StreamStatus{}, ErrInvalidArgument
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, exists := g.streams[streamID]; exists {
		return StreamStatus{}, ErrStreamExists
	}
	if len(g.streams) >= g.cfg.MaxStreams {
		return StreamStatus{}, ErrStreamBudget
	}

	stream := &inputStream{
		streamID: streamID,
		pending:  make(map[uint64]string),
	}
	g.streams[streamID] = stream
	g.stats.Epoch = g.epoch
	g.stats.Streams = len(g.streams)

	return g.statusFor(stream), nil
}

// SubmitInput admits, buffers or rejects one input frame.
func (g *InputSequenceGate) SubmitInput(frame InputFrame) (InputVerdict, error) {
	if frame.StreamID == "" {
		return InputVerdict{}, ErrInvalidArgument
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	stream, ok := g.streams[frame.StreamID]
	if !ok {
		return InputVerdict{}, ErrUnknownStream
	}
	if stream.retired {
		return InputVerdict{}, ErrStreamRetired
	}

	verdict := InputVerdict{
		Reason:       ReasonStale,
		Lookups:      1,
		LastSequence: stream.highest,
		Epoch:        g.epoch,
	}

	sequence := frame.Sequence
	if sequence <= stream.floor {
		g.stats.Stale++
		g.stats.Rejected++
		return verdict, nil
	}

	if sequence-stream.floor > g.cfg.ReorderWindow {
		verdict.Reason = ReasonWindow
		verdict.LastSequence = stream.highest
		g.stats.Window++
		g.stats.Rejected++
		return verdict, nil
	}

	if sequence == stream.floor+1 {
		stream.floor = sequence
		if sequence > stream.highest {
			stream.highest = sequence
		}
		g.stats.Applied++
		g.applyPending(stream)
		verdict.Accepted = true
		verdict.Applied = true
		verdict.Reason = ReasonApplied
		verdict.LastSequence = stream.highest
		return verdict, nil
	}

	if _, duplicate := stream.pending[sequence]; duplicate {
		verdict.Reason = ReasonDuplicate
		verdict.LastSequence = stream.highest
		g.stats.Duplicates++
		g.stats.Rejected++
		return verdict, nil
	}
	if len(stream.pending) >= g.cfg.MaxBuffered {
		verdict.Reason = ReasonBufferCap
		verdict.LastSequence = stream.highest
		g.stats.Rejected++
		return verdict, nil
	}

	stream.pending[sequence] = frame.Action
	if sequence > stream.highest {
		stream.highest = sequence
	}
	verdict.Accepted = true
	verdict.Buffered = true
	verdict.Reason = ReasonBuffered
	verdict.LastSequence = stream.highest
	return verdict, nil
}

// InspectStream reports the public view of one input stream.
func (g *InputSequenceGate) InspectStream(streamID string) (StreamStatus, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	stream, ok := g.streams[streamID]
	if !ok {
		return StreamStatus{}, false
	}
	return g.statusFor(stream), true
}

// RetireStream closes one input stream for further input.
func (g *InputSequenceGate) RetireStream(streamID string) error {
	if streamID == "" {
		return ErrInvalidArgument
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	stream, ok := g.streams[streamID]
	if !ok {
		return ErrUnknownStream
	}
	if stream.retired {
		return ErrStreamRetired
	}

	stream.retired = true
	g.stats.Retired++
	return nil
}

// PendingActions reports how many buffered actions are waiting for their gap.
func (g *InputSequenceGate) PendingActions(streamID string) int {
	g.mu.Lock()
	defer g.mu.Unlock()

	stream, ok := g.streams[streamID]
	if !ok {
		return 0
	}
	return len(stream.pending)
}

// StreamCount returns how many streams are registered.
func (g *InputSequenceGate) StreamCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.streams)
}

// NodeEpoch returns the current serving epoch.
func (g *InputSequenceGate) NodeEpoch() uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.epoch
}

// GateStats reports the counters of the gate.
func (g *InputSequenceGate) GateStats() InputGateStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.stats.Epoch = g.epoch
	g.stats.Streams = len(g.streams)
	return g.stats
}

// Snapshot exports streams, sequence progress, buffered actions and counters.
func (g *InputSequenceGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snapshot := gateSnapshot{
		Version: snapshotVersion,
		Epoch:   g.epoch,
		Stats: &gateSnapshotStats{
			Applied:    g.stats.Applied,
			Stale:      g.stats.Stale,
			Duplicates: g.stats.Duplicates,
			Window:     g.stats.Window,
			Retired:    g.stats.Retired,
			Rejected:   g.stats.Rejected,
		},
		Streams: make([]gateSnapshotStream, 0, len(g.streams)),
	}

	streamIDs := make([]string, 0, len(g.streams))
	for streamID := range g.streams {
		streamIDs = append(streamIDs, streamID)
	}
	sort.Strings(streamIDs)

	for _, streamID := range streamIDs {
		stream := g.streams[streamID]
		pendingSequences := make([]uint64, 0, len(stream.pending))
		for sequence := range stream.pending {
			pendingSequences = append(pendingSequences, sequence)
		}
		sort.Slice(pendingSequences, func(i, j int) bool {
			return pendingSequences[i] < pendingSequences[j]
		})

		pending := make([]gateSnapshotPending, 0, len(pendingSequences))
		for _, sequence := range pendingSequences {
			pending = append(pending, gateSnapshotPending{
				Sequence: sequence,
				Action:   stream.pending[sequence],
			})
		}
		snapshot.Streams = append(snapshot.Streams, gateSnapshotStream{
			StreamID: stream.streamID,
			Floor:    stream.floor,
			Highest:  stream.highest,
			Retired:  stream.retired,
			Pending:  pending,
		})
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

// Restore replaces the whole gate state with a snapshot.
func (g *InputSequenceGate) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var snapshot gateSnapshot
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrBadSnapshot
	}
	if err := g.validateSnapshot(snapshot); err != nil {
		return err
	}

	streams := make(map[string]*inputStream, len(snapshot.Streams))
	for _, rawStream := range snapshot.Streams {
		stream := &inputStream{
			streamID: rawStream.StreamID,
			floor:    rawStream.Floor,
			highest:  rawStream.Highest,
			pending:  make(map[uint64]string, len(rawStream.Pending)),
			retired:  rawStream.Retired,
		}
		for _, rawPending := range rawStream.Pending {
			stream.pending[rawPending.Sequence] = rawPending.Action
		}
		streams[stream.streamID] = stream
	}

	stats := InputGateStats{
		Epoch:      snapshot.Epoch,
		Streams:    len(streams),
		Applied:    snapshot.Stats.Applied,
		Stale:      snapshot.Stats.Stale,
		Duplicates: snapshot.Stats.Duplicates,
		Window:     snapshot.Stats.Window,
		Retired:    snapshot.Stats.Retired,
		Rejected:   snapshot.Stats.Rejected,
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.epoch = snapshot.Epoch
	g.streams = streams
	g.stats = stats
	return nil
}

const snapshotVersion = 1

type gateSnapshot struct {
	Version int                  `json:"version"`
	Epoch   uint64               `json:"epoch"`
	Stats   *gateSnapshotStats   `json:"stats"`
	Streams []gateSnapshotStream `json:"streams"`
}

type gateSnapshotStats struct {
	Applied    int `json:"applied"`
	Stale      int `json:"stale"`
	Duplicates int `json:"duplicates"`
	Window     int `json:"window"`
	Retired    int `json:"retired"`
	Rejected   int `json:"rejected"`
}

type gateSnapshotStream struct {
	StreamID string                `json:"stream_id"`
	Floor    uint64                `json:"floor"`
	Highest  uint64                `json:"highest"`
	Retired  bool                  `json:"retired"`
	Pending  []gateSnapshotPending `json:"pending"`
}

type gateSnapshotPending struct {
	Sequence uint64 `json:"sequence"`
	Action   string `json:"action"`
}

func (g *InputSequenceGate) statusFor(stream *inputStream) StreamStatus {
	return StreamStatus{
		StreamID:     stream.streamID,
		LastSequence: stream.highest,
		Buffered:     len(stream.pending),
		Retired:      stream.retired,
		Epoch:        g.epoch,
	}
}

func (g *InputSequenceGate) applyPending(stream *inputStream) {
	for stream.floor != ^uint64(0) {
		sequence := stream.floor + 1
		_, ok := stream.pending[sequence]
		if !ok {
			return
		}
		delete(stream.pending, sequence)
		stream.floor = sequence
		g.stats.Applied++
	}
}

func (g *InputSequenceGate) validateSnapshot(snapshot gateSnapshot) error {
	if snapshot.Version != snapshotVersion || snapshot.Epoch == 0 || snapshot.Stats == nil || snapshot.Streams == nil {
		return ErrBadSnapshot
	}
	if len(snapshot.Streams) > g.cfg.MaxStreams {
		return ErrBadSnapshot
	}
	if snapshot.Stats.Applied < 0 || snapshot.Stats.Stale < 0 || snapshot.Stats.Duplicates < 0 ||
		snapshot.Stats.Window < 0 || snapshot.Stats.Retired < 0 || snapshot.Stats.Rejected < 0 {
		return ErrBadSnapshot
	}
	if !counterFits(snapshot.Stats.Rejected, snapshot.Stats.Stale, snapshot.Stats.Duplicates, snapshot.Stats.Window) {
		return ErrBadSnapshot
	}

	streamIDs := make(map[string]struct{}, len(snapshot.Streams))
	retired := 0
	for _, stream := range snapshot.Streams {
		if stream.StreamID == "" || stream.Floor > stream.Highest || stream.Pending == nil {
			return ErrBadSnapshot
		}
		if _, duplicate := streamIDs[stream.StreamID]; duplicate {
			return ErrBadSnapshot
		}
		streamIDs[stream.StreamID] = struct{}{}
		if len(stream.Pending) > g.cfg.MaxBuffered {
			return ErrBadSnapshot
		}

		var maxPending uint64
		pendingSequences := make(map[uint64]struct{}, len(stream.Pending))
		for _, pending := range stream.Pending {
			if pending.Sequence <= stream.Floor || pending.Sequence-stream.Floor > g.cfg.ReorderWindow {
				return ErrBadSnapshot
			}
			if _, duplicate := pendingSequences[pending.Sequence]; duplicate {
				return ErrBadSnapshot
			}
			pendingSequences[pending.Sequence] = struct{}{}
			if pending.Sequence > maxPending {
				maxPending = pending.Sequence
			}
		}

		expectedHighest := stream.Floor
		if maxPending > expectedHighest {
			expectedHighest = maxPending
		}
		if stream.Highest != expectedHighest {
			return ErrBadSnapshot
		}
		if stream.Retired {
			retired++
		}
	}

	if snapshot.Stats.Retired != retired {
		return ErrBadSnapshot
	}
	return nil
}

func counterFits(total int, parts ...int) bool {
	remaining := total
	for _, part := range parts {
		if part > remaining {
			return false
		}
		remaining -= part
	}
	return true
}
