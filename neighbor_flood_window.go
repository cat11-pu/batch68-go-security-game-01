package task

import (
	"errors"
	"sync"
)

// Errors reported by the flood window table.
var (
	ErrInvalidArgument  = errors.New("invalid argument")
	ErrNeighborExists   = errors.New("neighbor already registered")
	ErrNeighborNotFound = errors.New("neighbor not registered")
	ErrNeighborCap      = errors.New("neighbor capacity exhausted")
	ErrStaleSequence    = errors.New("database description sequence is not newer")
	ErrSlotExists       = errors.New("flood slot already queued")
	ErrSlotNotFound     = errors.New("flood slot not found")
	ErrSlotCap          = errors.New("flood slot capacity exhausted")
	ErrAckCap           = errors.New("pending acknowledgement capacity exhausted")
	ErrNoAdjacency      = errors.New("neighbor is not in loading or full state")
	ErrSlotNotInFlight  = errors.New("flood slot is not in flight")
	ErrStaleEpoch       = errors.New("flood epoch is stale")
	ErrBadArchive       = errors.New("malformed adjacency archive")
)

// errInconsistent reports a broken adjacency ledger during validation.
var errInconsistent = errors.New("adjacency state is inconsistent")

// Neighbor adjacency states kept by the table.
const (
	NeighborDown     = "down"
	NeighborInit     = "init"
	NeighborExStart  = "ex-start"
	NeighborExchange = "exchange"
	NeighborLoading  = "loading"
	NeighborFull     = "full"
)

// Flood slot states kept by the table.
const (
	SlotQueued   = "queued"
	SlotInFlight = "in-flight"
	SlotAcked    = "acked"
	SlotDropped  = "dropped"
)

// FloodLimits bounds one adjacency flood window. MaxNeighbors caps the
// adjacency table, MaxSlots caps queued and in-flight updates, MaxAcks caps
// the outstanding acknowledgements of one neighbor, MaxWindow caps one
// SendWindow call, MaxKeysPerPacket caps one database description packet,
// DeadInterval is the silence after which a neighbor goes down,
// RetransmitInterval is the age after which an in-flight slot is resent and
// MaxComparePerSend caps the slots one dispatch call may inspect.
type FloodLimits struct {
	MaxNeighbors       int
	MaxSlots           int
	MaxAcks            int
	MaxWindow          int
	MaxKeysPerPacket   int
	DeadInterval       int64
	RetransmitInterval int64
	MaxComparePerSend  int
}

// NeighborView is the externally visible state of one adjacency.
type NeighborView struct {
	NeighborID  string
	InterfaceID string
	State       string
	Epoch       uint64
	LastSeen    int64
	Exchanged   uint32
}

// FloodSlot is one link state update waiting for acknowledgement.
type FloodSlot struct {
	SlotID      string
	NeighborID  string
	Seq         int64
	InterfaceID string
	State       string
	SentAt      int64
	Attempts    int
	Epoch       uint64
}

// FloodStats counts the activity of one flood window table.
type FloodStats struct {
	Neighbors   int
	Full        int
	Loading     int
	Down        int
	Slots       int
	Queued      int
	InFlight    int
	Acked       int
	Sent        int64
	Retransmits int64
	Expired     int64
	Rejected    int64
	Compares    int64
}

// FloodWindowTable tracks neighbor adjacencies, their database description
// exchange and the per-neighbor window of link state updates waiting for
// acknowledgement.
type FloodWindowTable struct {
	cfg       FloodLimits
	mu        sync.Mutex
	epoch     uint64
	seq       uint64
	neighbors map[string]*neighborEntry
	slots     map[string]*FloodSlot
	order     []string
	head      int
	stats     FloodStats
}

// neighborEntry keeps one adjacency and its acknowledgement ledger.
type neighborEntry struct {
	view    NeighborView
	acks    map[string]bool
	pending int
}

// NewFloodWindowTable builds an empty table at epoch one.
func NewFloodWindowTable(cfg FloodLimits) *FloodWindowTable {
	return &FloodWindowTable{
		cfg:       cfg,
		epoch:     1,
		neighbors: make(map[string]*neighborEntry),
		slots:     make(map[string]*FloodSlot),
	}
}

// Rebind replaces the bounds of the flood window table.
func (d *FloodWindowTable) Rebind(cfg FloodLimits) error {
	if !validFloodLimits(cfg) {
		return ErrInvalidArgument
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.cfg = cfg
	return nil
}

// Limits returns the bounds the table was built with.
func (d *FloodWindowTable) Limits() FloodLimits {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cfg
}

// Epoch reports the current flood epoch.
func (d *FloodWindowTable) Epoch() uint64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.epoch
}

// Discover registers one neighbor on an interface in the init state.
func (d *FloodWindowTable) Discover(neighborID, interfaceID string, now int64) (NeighborView, error) {
	if neighborID == "" || interfaceID == "" {
		return NeighborView{}, ErrInvalidArgument
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.neighbors[neighborID]; ok {
		d.stats.Rejected++
		return NeighborView{}, ErrNeighborExists
	}
	if len(d.neighbors) >= d.cfg.MaxNeighbors {
		d.stats.Rejected++
		return NeighborView{}, ErrNeighborCap
	}
	entry := &neighborEntry{
		view: NeighborView{
			NeighborID:  neighborID,
			InterfaceID: interfaceID,
			State:       NeighborInit,
			Epoch:       d.epoch,
			LastSeen:    now,
		},
		acks: make(map[string]bool),
	}
	d.neighbors[neighborID] = entry
	d.stats.Neighbors++
	return entry.view, nil
}

// Hello refreshes the dead interval of one neighbor.
func (d *FloodWindowTable) Hello(neighborID string, now int64) (NeighborView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	entry, ok := d.neighbors[neighborID]
	if !ok {
		return NeighborView{}, ErrNeighborNotFound
	}
	if entry.view.State == NeighborDown {
		d.trackNeighborState(NeighborDown, NeighborInit)
		entry.view.State = NeighborInit
	}
	entry.view.LastSeen = now
	return entry.view, nil
}

// Exchange accepts one database description packet and advances the
// adjacency sequence.
func (d *FloodWindowTable) Exchange(neighborID string, sequence uint32, lsaKeys []string, now int64) (NeighborView, error) {
	if len(lsaKeys) > d.cfg.MaxKeysPerPacket {
		return NeighborView{}, ErrInvalidArgument
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	entry, ok := d.neighbors[neighborID]
	if !ok {
		return NeighborView{}, ErrNeighborNotFound
	}
	if entry.view.State == NeighborDown {
		return NeighborView{}, ErrNoAdjacency
	}
	if sequence <= entry.view.Exchanged {
		d.stats.Rejected++
		return NeighborView{}, ErrStaleSequence
	}
	entry.view.Exchanged = sequence
	entry.view.LastSeen = now
	if entry.view.State == NeighborInit || entry.view.State == NeighborExStart {
		d.trackNeighborState(entry.view.State, NeighborExchange)
		entry.view.State = NeighborExchange
	}
	return entry.view, nil
}

// CompleteLoading promotes a neighbor whose database description exchange
// finished to the full state.
func (d *FloodWindowTable) CompleteLoading(neighborID string, now int64) (NeighborView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	entry, ok := d.neighbors[neighborID]
	if !ok {
		return NeighborView{}, ErrNeighborNotFound
	}
	if entry.view.State != NeighborExchange && entry.view.State != NeighborLoading {
		return NeighborView{}, ErrNoAdjacency
	}
	d.trackNeighborState(entry.view.State, NeighborFull)
	entry.view.State = NeighborFull
	entry.view.LastSeen = now
	return entry.view, nil
}

// NeighborOf returns one adjacency.
func (d *FloodWindowTable) NeighborOf(neighborID string) (NeighborView, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	entry, ok := d.neighbors[neighborID]
	if !ok {
		return NeighborView{}, false
	}
	return entry.view, true
}

// NeighborCount reports how many adjacencies the table tracks.
func (d *FloodWindowTable) NeighborCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.neighbors)
}

// trackNeighborState moves the neighbor gauges from one state to another.
// Callers must hold the mutex.
func (d *FloodWindowTable) trackNeighborState(oldState, newState string) {
	switch oldState {
	case NeighborLoading:
		d.stats.Loading--
	case NeighborFull:
		d.stats.Full--
	case NeighborDown:
		d.stats.Down--
	}
	switch newState {
	case NeighborLoading:
		d.stats.Loading++
	case NeighborFull:
		d.stats.Full++
	case NeighborDown:
		d.stats.Down++
	}
}

// trackSlotState moves the slot gauges from one state to another. Callers
// must hold the mutex.
func (d *FloodWindowTable) trackSlotState(oldState, newState string) {
	switch oldState {
	case SlotQueued:
		d.stats.Queued--
	case SlotInFlight:
		d.stats.InFlight--
	case SlotAcked:
		d.stats.Acked--
	}
	switch newState {
	case SlotQueued:
		d.stats.Queued++
	case SlotInFlight:
		d.stats.InFlight++
	case SlotAcked:
		d.stats.Acked++
	}
}

// validFloodLimits reports whether the bounds are usable.
func validFloodLimits(cfg FloodLimits) bool {
	return cfg.MaxNeighbors > 0 &&
		cfg.MaxSlots > 0 &&
		cfg.MaxAcks > 0 &&
		cfg.MaxWindow > 0 &&
		cfg.MaxKeysPerPacket > 0 &&
		cfg.DeadInterval > 0 &&
		cfg.RetransmitInterval > 0 &&
		cfg.MaxComparePerSend > 0
}
