package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the contract gate.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrSlotExists      = errors.New("contract slot already open")
	ErrSlotMissing     = errors.New("contract slot is not open")
	ErrSlotFrozen      = errors.New("contract slot is frozen")
	ErrRevisionExists  = errors.New("contract revision already retained")
	ErrRevisionMissing = errors.New("contract revision is not retained")
	ErrTagConflict     = errors.New("field tag conflicts with a retained tag")
	ErrModeViolation   = errors.New("contract violates the slot compatibility mode")
	ErrRingFull        = errors.New("revision ring capacity exhausted")
	ErrSlotCap         = errors.New("contract slot capacity exhausted")
	ErrNotServing      = errors.New("contract revision is not serving")
	ErrBadRingState    = errors.New("malformed ring state payload")
)

// Compatibility modes adopted by a contract slot.
const (
	ModeBackward = "backward"
	ModeForward  = "forward"
	ModeFull     = "full"
)

// Contract states kept inside the revision ring.
const (
	ContractStaged   = "staged"
	ContractServing  = "serving"
	ContractDraining = "draining"
	ContractEvicted  = "evicted"
)

// Slot states kept by the gate.
const (
	SlotOpen   = "open"
	SlotFrozen = "frozen"
)

// GateLimits bounds one contract gate. MaxTagCompares is the number of field
// tag comparisons one admission may inspect.
type GateLimits struct {
	MaxSlots            int
	MaxContractsPerSlot int
	MaxFields           int
	MaxTagCompares      int
}

// Field is one field of a contract revision. Tag is the wire tag and Required
// marks fields a reader cannot omit.
type Field struct {
	Name     string
	Tag      int
	Required bool
}

// SlotView is the externally visible state of one contract slot.
type SlotView struct {
	Topic    string
	Mode     string
	State    string
	Serving  int
	Retained int
	Draining int
	Sealed   bool
}

// ContractView is the externally visible state of one retained revision.
type ContractView struct {
	Topic       string
	Revision    int
	Fields      int
	Tags        int
	Fingerprint string
	State       string
	Admitted    bool
}

// AdmissionReport is the disposition of one compatibility check. Missing holds
// serving tags the candidate dropped, Added holds candidate tags the serving
// revision lacks, and Compared never exceeds the configured tag budget.
type AdmissionReport struct {
	Topic         string
	Revision      int
	Admitted      bool
	Missing       []int
	Added         []int
	RequiredAdded int
	Compared      int
}

// GateStats counts the activity of one contract gate.
type GateStats struct {
	Slots     int
	Contracts int
	Serving   int
	Draining  int
	Frozen    int
	Admitted  int
	Rejected  int
	Evictions int
	Compares  int64
}

// CompatGate admits contract revisions into per-topic revision rings according
// to the compatibility mode of the slot.
type CompatGate struct {
	cfg   GateLimits
	mu    sync.Mutex
	seq   uint64
	slots map[string]*slotEntry
	stats GateStats
}

// slotEntry keeps the revision ring of one contract slot and the state that is
// not part of its public view.
type slotEntry struct {
	view      SlotView
	serving   int
	ring      []int
	contracts map[int]*contractEntry
}

// contractEntry keeps one retained revision and its field list.
type contractEntry struct {
	view   ContractView
	fields []Field
}

// NewCompatGate builds an empty gate with the given bounds.
func NewCompatGate(cfg GateLimits) *CompatGate {
	return &CompatGate{
		cfg:   cfg,
		seq:   1,
		slots: make(map[string]*slotEntry),
	}
}

// ApplyLimits replaces the bounds of the gate without discarding open slots.
func (g *CompatGate) ApplyLimits(cfg GateLimits) error {
	return errNotImplemented
}

// Limits returns the bounds the gate was built with.
func (g *CompatGate) Limits() GateLimits {
	return GateLimits{}
}

// OpenSlot opens one contract slot under a compatibility mode. A fresh slot
// serves no revision and retains no contract.
func (g *CompatGate) OpenSlot(topic, mode string) (SlotView, error) {
	return SlotView{}, errNotImplemented
}

// Slot reports the public view of one contract slot.
func (g *CompatGate) Slot(topic string) (SlotView, bool) {
	return SlotView{}, false
}

// Slots lists every open contract slot in topic order.
func (g *CompatGate) Slots() []string {
	return nil
}

// Mode reports the compatibility mode adopted by one contract slot.
func (g *CompatGate) Mode(topic string) (string, bool) {
	return "", false
}

// FreezeSlot seals one contract slot so that no revision can be submitted,
// promoted, drained or evicted afterwards.
func (g *CompatGate) FreezeSlot(topic string) (SlotView, error) {
	return SlotView{}, errNotImplemented
}

// Stats reports the counters of the gate.
func (g *CompatGate) Stats() GateStats {
	return GateStats{}
}

// ExportRing serializes the slots, compatibility modes, revision rings, field
// tags and counters as an opaque byte string.
func (g *CompatGate) ExportRing() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadRing replaces the whole gate state with an exported payload after
// validating all of it. A malformed payload leaves the gate untouched.
func (g *CompatGate) LoadRing(data []byte) error {
	return errNotImplemented
}

// validGateLimits reports whether the bounds are usable.
func validGateLimits(cfg GateLimits) bool {
	return cfg.MaxSlots > 0 &&
		cfg.MaxContractsPerSlot > 0 &&
		cfg.MaxFields > 0 &&
		cfg.MaxTagCompares > 0
}
