package task

import (
	"bytes"
	"container/heap"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"sort"
)

var ledgerMagic = [4]byte{'F', 'C', 'L', '1'}

const ledgerVersion = 1

// ExportLedger serializes the lanes, windows, modes and counters as an opaque
// byte string. The encoding is not part of the API contract.
func (c *FrameCadence) ExportLedger() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	ids := make([]string, 0, len(c.lanes))
	for id := range c.lanes {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	state := cadenceLedgerState{
		Version: ledgerVersion,
		Config:  c.cfg,
		Stats:   c.stats,
		Lanes:   make([]cadenceLaneState, 0, len(ids)),
	}
	state.Stats.Lanes = len(ids)
	for _, id := range ids {
		lane := c.lanes[id]
		windows := make([]WindowView, len(lane.order))
		for i, node := range lane.order {
			windows[i] = node.view
		}
		state.Lanes = append(state.Lanes, cadenceLaneState{
			View:           lane.view,
			Windows:        windows,
			PresentedFrame: lane.presentedTo,
			HasPresented:   lane.hasPresented,
		})
	}
	return marshalCadenceLedger(state)
}

// LoadLedger replaces the whole ledger with an exported payload after
// validating all of it. A malformed payload leaves the ledger untouched.
func (c *FrameCadence) LoadLedger(data []byte) error {
	state, err := unmarshalCadenceLedger(data)
	if err != nil {
		return ErrBadLedger
	}
	lanes, err := buildLanesFromState(state)
	if err != nil {
		return ErrBadLedger
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg = state.Config
	c.lanes = lanes
	c.stats = state.Stats
	c.stats.Lanes = len(lanes)
	return nil
}

// cadenceLedgerState is the serialized form sealed inside an export payload.
type cadenceLedgerState struct {
	Version int
	Config  CadenceConfig
	Lanes   []cadenceLaneState
	Stats   CadenceStats
}

// cadenceLaneState is the serialized state of one display lane.
type cadenceLaneState struct {
	View           LaneView
	Windows        []WindowView
	PresentedFrame uint64
	HasPresented   bool
}

// marshalCadenceLedger encodes the payload that ExportLedger seals.
func marshalCadenceLedger(state cadenceLedgerState) ([]byte, error) {
	body, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(body)
	payload := make([]byte, 0, len(ledgerMagic)+len(sum)+len(body))
	payload = append(payload, ledgerMagic[:]...)
	payload = append(payload, sum[:]...)
	payload = append(payload, body...)
	return payload, nil
}

func unmarshalCadenceLedger(data []byte) (cadenceLedgerState, error) {
	var state cadenceLedgerState
	header := len(ledgerMagic) + sha256.Size
	if len(data) <= header {
		return state, ErrBadLedger
	}
	if subtle.ConstantTimeCompare(data[:len(ledgerMagic)], ledgerMagic[:]) != 1 {
		return state, ErrBadLedger
	}
	body := data[header:]
	sum := sha256.Sum256(body)
	if subtle.ConstantTimeCompare(data[len(ledgerMagic):header], sum[:]) != 1 {
		return state, ErrBadLedger
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&state); err != nil {
		return cadenceLedgerState{}, ErrBadLedger
	}
	if decoder.More() {
		return cadenceLedgerState{}, ErrBadLedger
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return cadenceLedgerState{}, ErrBadLedger
	}
	if state.Version != ledgerVersion {
		return cadenceLedgerState{}, ErrBadLedger
	}
	return state, nil
}

func buildLanesFromState(state cadenceLedgerState) (map[string]*laneEntry, error) {
	if !validLimits(state.Config) || len(state.Lanes) > state.Config.MaxLanes {
		return nil, ErrBadLedger
	}
	if !validStats(state.Stats) {
		return nil, ErrBadLedger
	}

	lanes := make(map[string]*laneEntry, len(state.Lanes))
	for _, serialized := range state.Lanes {
		lane, err := buildLaneFromState(state.Config, serialized)
		if err != nil {
			return nil, err
		}
		if _, duplicate := lanes[lane.view.LaneID]; duplicate {
			return nil, ErrBadLedger
		}
		lanes[lane.view.LaneID] = lane
	}
	return lanes, nil
}

func validStats(stats CadenceStats) bool {
	return stats.Lanes >= 0 &&
		stats.Opens >= 0 &&
		stats.Closes >= 0 &&
		stats.Submits >= 0 &&
		stats.Advances >= 0 &&
		stats.Presents >= 0 &&
		stats.Repeats >= 0 &&
		stats.Holds >= 0 &&
		stats.Voids >= 0 &&
		stats.Rejected >= 0 &&
		stats.Compares >= 0
}

func buildLaneFromState(cfg CadenceConfig, serialized cadenceLaneState) (*laneEntry, error) {
	view := serialized.View
	if view.LaneID == "" || view.Mode == 0 ||
		view.Slots <= 0 || view.Slots > cfg.WindowsPerLane ||
		view.Vsync < 0 ||
		view.HoldBudget <= 0 || view.HoldBudget > cfg.MaxHoldVsyncs ||
		view.Windows != len(serialized.Windows) || view.Windows > cfg.WindowsPerLane ||
		view.Filled < 0 || view.Presented < 0 || view.Repeated < 0 {
		return nil, ErrBadLedger
	}

	lane := &laneEntry{
		view:         view,
		presentedTo:  serialized.PresentedFrame,
		hasPresented: serialized.HasPresented,
		order:        make([]*windowNode, 0, len(serialized.Windows)),
		windows:      make(map[int64]*windowNode, len(serialized.Windows)),
		frames:       make(map[uint64]*windowNode, len(serialized.Windows)),
		pending:      make(windowHeap, 0, len(serialized.Windows)),
	}

	var lastTarget int64
	for index, window := range serialized.Windows {
		if window.LaneID != view.LaneID || window.Mode == 0 ||
			window.Index != index || window.TargetVsync <= 0 ||
			window.Holds < 0 || window.PresentedAt < 0 {
			return nil, ErrBadLedger
		}
		if index > 0 && window.TargetVsync <= lastTarget {
			return nil, ErrBadLedger
		}
		lastTarget = window.TargetVsync
		if !validWindowState(window.State) {
			return nil, ErrBadLedger
		}
		if window.State == WindowVoided {
			if window.PresentedAt != 0 {
				return nil, ErrBadLedger
			}
		}
		if isPendingState(window.State) {
			if window.TargetVsync <= view.Vsync || window.Mode != view.Mode ||
				window.PresentedAt != 0 || window.Holds > view.HoldBudget {
				return nil, ErrBadLedger
			}
		} else if window.State == WindowPresented || window.State == WindowRepeated {
			if window.PresentedAt < window.TargetVsync || window.PresentedAt > view.Vsync {
				return nil, ErrBadLedger
			}
		}

		node := &windowNode{view: window, heapIndex: -1}
		lane.order = append(lane.order, node)
		if _, duplicate := lane.windows[window.TargetVsync]; duplicate {
			return nil, ErrBadLedger
		}
		lane.windows[window.TargetVsync] = node
		lane.frames[window.Frame] = node
		if window.State == WindowFilled {
			lane.filled++
		}
		if isPendingState(window.State) {
			lane.pending = append(lane.pending, node)
		}
	}
	if lane.view.Filled != lane.filled {
		return nil, ErrBadLedger
	}
	heap.Init(&lane.pending)

	if !lane.hasPresented {
		// A valid exported ledger always carries this bit. For compatibility
		// with payloads that predate it, recover it from committed history.
		for _, node := range lane.order {
			if (node.view.State == WindowPresented || node.view.State == WindowRepeated) &&
				node.view.PresentedAt != 0 {
				lane.presentedTo = node.view.Frame
				lane.hasPresented = true
			}
		}
	}
	return lane, nil
}

func validWindowState(state string) bool {
	switch state {
	case WindowOpen, WindowFilled, WindowPresented, WindowRepeated, WindowVoided:
		return true
	default:
		return false
	}
}
