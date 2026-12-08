package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while matching permission marks and adjudicating events.
var (
	ErrInvalidRequest  = errors.New("invalid permission request")
	ErrMountExists     = errors.New("mount already registered")
	ErrMountNotFound   = errors.New("mount not found")
	ErrObjectExists    = errors.New("object path already exists")
	ErrObjectNotFound  = errors.New("object not found")
	ErrMarkExists      = errors.New("mark already registered")
	ErrMarkBudget      = errors.New("mark budget exhausted")
	ErrQueueFull       = errors.New("pending event depth exceeded")
	ErrEventNotFound   = errors.New("permission event not found")
	ErrEventResolved   = errors.New("permission event already resolved")
	ErrStillPending    = errors.New("permission event still pending")
	ErrStaleGeneration = errors.New("permission event belongs to an old mark generation")
	ErrListenerClosed  = errors.New("listener already closed")
	ErrBadSnapshot     = errors.New("malformed permission snapshot")
)

// PermissionConfig bounds marks, pending events and the answer deadline. A
// non-positive bound means no limit.
type PermissionConfig struct {
	MaxMarks      int
	MaxQueueDepth int
	MaxWaitTicks  int
}

// OpMask is one bit of the operation mask carried by a mark.
type OpMask uint32

const (
	OpRead OpMask = 1 << iota
	OpWrite
	OpExecute
)

// Verdict is the final answer of one permission event.
type Verdict int

const (
	VerdictPending Verdict = iota
	VerdictAllowed
	VerdictDenied
)

// ProcInfo identifies the process that triggered an open.
type ProcInfo struct {
	PID int
	UID uint32
}

// MarkID identifies one permission mark.
type MarkID uint64

// ObjectID identifies one object handle. The handle survives renames.
type ObjectID uint64

// EventID identifies one permission event.
type EventID uint64

// MarkInfo is one registered permission mark.
type MarkInfo struct {
	ID         MarkID
	Mount      string
	Path       string
	Ops        OpMask
	Generation int
}

// ObjectInfo is one registered object handle.
type ObjectInfo struct {
	ID    ObjectID
	Mount string
	Path  string
}

// EventInfo is one permission event and its final verdict.
type EventInfo struct {
	ID             EventID
	Object         ObjectID
	Mount          string
	Path           string
	Proc           ProcInfo
	Op             OpMask
	MarkGeneration int
	CreatedTick    int
	DeadlineTick   int
	Verdict        Verdict
}

// GateStats reports mark, object and verdict counters.
type GateStats struct {
	Marks       int
	ActiveMarks int
	Objects     int
	Pending     int
	Allowed     int
	Denied      int
	Expired     int
	Overflow    int
	Closed      int
	Clock       int
}

// FanotifyPermissionGate owns mounts, permission marks, object handles and the
// pending events whose opens block until the listener answers.
type FanotifyPermissionGate struct {
	cfg PermissionConfig

	mu sync.Mutex
}

// NewFanotifyPermissionGate builds an empty gate with the given bounds.
func NewFanotifyPermissionGate(cfg PermissionConfig) *FanotifyPermissionGate {
	return &FanotifyPermissionGate{cfg: cfg}
}

// Config returns the bounds the gate was built with.
func (g *FanotifyPermissionGate) Config() PermissionConfig {
	return g.cfg
}

// CreateMount registers one mount point.
func (g *FanotifyPermissionGate) CreateMount(mount string) error {
	return errNotImplemented
}

// CreateObject registers one object path inside a mount.
func (g *FanotifyPermissionGate) CreateObject(mount, path string) (ObjectID, error) {
	return 0, errNotImplemented
}

// RenameObject replaces the path of an existing object handle.
func (g *FanotifyPermissionGate) RenameObject(object ObjectID, newPath string) error {
	return errNotImplemented
}

// LookupObject returns one object handle.
func (g *FanotifyPermissionGate) LookupObject(object ObjectID) (ObjectInfo, error) {
	return ObjectInfo{}, errNotImplemented
}

// AddMark registers one permission mark that activates on the next publish.
func (g *FanotifyPermissionGate) AddMark(mount, path string, ops OpMask) (MarkID, error) {
	return 0, errNotImplemented
}

// PublishMarks activates pending marks and advances the mount generation.
func (g *FanotifyPermissionGate) PublishMarks(mount string) (int, error) {
	return 0, errNotImplemented
}

// BeginOpen matches the object against active marks and creates an event when
// a mark matches.
func (g *FanotifyPermissionGate) BeginOpen(object ObjectID, proc ProcInfo, op OpMask) (EventID, error) {
	return 0, errNotImplemented
}

// Respond records the listener answer for one pending event.
func (g *FanotifyPermissionGate) Respond(event EventID, allow bool) error {
	return errNotImplemented
}

// AdvanceClock moves the logical clock and expires overdue events.
func (g *FanotifyPermissionGate) AdvanceClock(ticks int) (int, error) {
	return 0, errNotImplemented
}

// Await returns the final verdict of one event, or ErrStillPending.
func (g *FanotifyPermissionGate) Await(event EventID) (Verdict, error) {
	return VerdictPending, errNotImplemented
}

// CloseListener fails every pending event and refuses further opens.
func (g *FanotifyPermissionGate) CloseListener() error {
	return errNotImplemented
}

// LookupEvent returns one recorded event.
func (g *FanotifyPermissionGate) LookupEvent(event EventID) (EventInfo, error) {
	return EventInfo{}, errNotImplemented
}

// Stats reports mark, object, event and verdict counters.
func (g *FanotifyPermissionGate) Stats() GateStats {
	return GateStats{}
}

// Snapshot exports mounts, marks, objects, events and counters.
func (g *FanotifyPermissionGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole gate state from a snapshot.
func (g *FanotifyPermissionGate) Restore(data []byte) error {
	return errNotImplemented
}
