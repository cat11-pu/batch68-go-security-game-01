package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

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
	LSAKey      string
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
	stats     FloodStats
}

// neighborEntry keeps one adjacency and its acknowledgement ledger.
type neighborEntry struct {
	view NeighborView
	acks map[string]bool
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
	return errNotImplemented
}

// Limits returns the bounds the table was built with.
func (d *FloodWindowTable) Limits() FloodLimits {
	return d.cfg
}

// Epoch reports the current flood epoch.
func (d *FloodWindowTable) Epoch() uint64 {
	return 0
}

// Discover registers one neighbor on an interface in the init state.
func (d *FloodWindowTable) Discover(neighborID, interfaceID string, now int64) (NeighborView, error) {
	return NeighborView{}, errNotImplemented
}

// Hello refreshes the dead interval of one neighbor.
func (d *FloodWindowTable) Hello(neighborID string, now int64) (NeighborView, error) {
	return NeighborView{}, errNotImplemented
}

// Exchange accepts one database description packet and advances the
// adjacency sequence.
func (d *FloodWindowTable) Exchange(neighborID string, sequence uint32, lsaKeys []string, now int64) (NeighborView, error) {
	return NeighborView{}, errNotImplemented
}

// CompleteLoading promotes a neighbor whose database description exchange
// finished to the full state.
func (d *FloodWindowTable) CompleteLoading(neighborID string, now int64) (NeighborView, error) {
	return NeighborView{}, errNotImplemented
}

// NeighborOf returns one adjacency.
func (d *FloodWindowTable) NeighborOf(neighborID string) (NeighborView, bool) {
	return NeighborView{}, false
}

// NeighborCount reports how many adjacencies the table tracks.
func (d *FloodWindowTable) NeighborCount() int {
	return 0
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
