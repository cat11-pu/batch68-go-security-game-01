package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering fault ranges and resolving events.
var (
	ErrInvalidRequest     = errors.New("invalid userfault registration")
	ErrDescriptorExists   = errors.New("descriptor owner already registered")
	ErrDescriptorNotFound = errors.New("descriptor not found")
	ErrRangeOverlap       = errors.New("range overlaps an existing registration")
	ErrRangeNotFound      = errors.New("range not found")
	ErrNotAuthorized      = errors.New("fault type requires authorization")
	ErrRangeBudget        = errors.New("range budget exhausted")
	ErrNoRegistration     = errors.New("no registration covers the address")
	ErrEventNotFound      = errors.New("fault event not found")
	ErrEventResolved      = errors.New("fault event already resolved or failed")
	ErrQueueFull          = errors.New("fault event queue is full")
	ErrUnresolvedBudget   = errors.New("unresolved event budget exhausted")
	ErrBadSnapshot        = errors.New("malformed registration snapshot")
)

// RegisterConfig bounds registered ranges, queued events and unresolved
// events. A non-positive bound means no limit.
type RegisterConfig struct {
	MaxRanges     int
	MaxEvents     int
	MaxUnresolved int
}

// FaultType distinguishes user, kernel and write-protect missing faults.
type FaultType int

const (
	FaultUser FaultType = iota + 1
	FaultKernel
	FaultWriteProtect
)

// EventState is the lifecycle stage of one fault event.
type EventState int

const (
	EventPending EventState = iota + 1
	EventResolved
	EventFailed
)

// DescriptorID identifies one fault handling descriptor.
type DescriptorID uint64

// RangeID identifies one registered address range.
type RangeID uint64

// EventID identifies one fault event.
type EventID uint64

// DescriptorInfo is the recorded state of one descriptor.
type DescriptorInfo struct {
	ID         DescriptorID
	Owner      string
	Authorized bool
	Generation int
	Ranges     int
	Pending    int
}

// RangeInfo is one registered address range.
type RangeInfo struct {
	ID         RangeID
	Descriptor DescriptorID
	Start      uint64
	End        uint64
	Fault      FaultType
}

// EventInfo is one fault event in the descriptor event queue.
type EventInfo struct {
	ID         EventID
	Descriptor DescriptorID
	Range      RangeID
	Address    uint64
	Fault      FaultType
	State      EventState
	Generation int
}

// RegisterStats reports descriptor, range and event counters.
type RegisterStats struct {
	Descriptors int
	Ranges      int
	Events      int
	Pending     int
	Resolved    int
	Failed      int
	Merged      int
	Rejected    int
}

// UserfaultfdRegistrationGuard owns descriptors, their registered ranges and
// the pending fault events waiting for a resolution.
type UserfaultfdRegistrationGuard struct {
	cfg RegisterConfig

	mu sync.Mutex
}

// NewUserfaultfdRegistrationGuard builds an empty registry with the given
// bounds.
func NewUserfaultfdRegistrationGuard(cfg RegisterConfig) *UserfaultfdRegistrationGuard {
	return &UserfaultfdRegistrationGuard{cfg: cfg}
}

// Config returns the bounds the registry was built with.
func (g *UserfaultfdRegistrationGuard) Config() RegisterConfig {
	return g.cfg
}

// CreateDescriptor registers one fault handling descriptor for an owner.
func (g *UserfaultfdRegistrationGuard) CreateDescriptor(owner string, authorized bool) (DescriptorID, error) {
	return 0, errNotImplemented
}

// Descriptor returns the recorded state of one descriptor.
func (g *UserfaultfdRegistrationGuard) Descriptor(desc DescriptorID) (DescriptorInfo, error) {
	return DescriptorInfo{}, errNotImplemented
}

// RegisterRange claims one aligned address range for a fault type.
func (g *UserfaultfdRegistrationGuard) RegisterRange(desc DescriptorID, start, end uint64, fault FaultType) (RangeID, error) {
	return 0, errNotImplemented
}

// UnregisterRange drops one range and fails its unresolved events.
func (g *UserfaultfdRegistrationGuard) UnregisterRange(rangeID RangeID) error {
	return errNotImplemented
}

// TriggerFault creates or merges one fault event for the address.
func (g *UserfaultfdRegistrationGuard) TriggerFault(desc DescriptorID, addr uint64, fault FaultType) (EventID, error) {
	return 0, errNotImplemented
}

// ResolveCopy answers an event by copying the supplied bytes into the page.
func (g *UserfaultfdRegistrationGuard) ResolveCopy(event EventID, data []byte) error {
	return errNotImplemented
}

// ResolveZero answers an event by zero filling the page.
func (g *UserfaultfdRegistrationGuard) ResolveZero(event EventID) error {
	return errNotImplemented
}

// ResolveContinue answers an event by leaving the page untouched.
func (g *UserfaultfdRegistrationGuard) ResolveContinue(event EventID) error {
	return errNotImplemented
}

// Inherit copies the parent registry into a child descriptor and advances the
// generation.
func (g *UserfaultfdRegistrationGuard) Inherit(parent DescriptorID, owner string) (DescriptorID, error) {
	return 0, errNotImplemented
}

// Ranges lists the ranges registered by one descriptor.
func (g *UserfaultfdRegistrationGuard) Ranges(desc DescriptorID) ([]RangeInfo, error) {
	return nil, errNotImplemented
}

// Events lists the unresolved events of one descriptor.
func (g *UserfaultfdRegistrationGuard) Events(desc DescriptorID) ([]EventInfo, error) {
	return nil, errNotImplemented
}

// Stats reports descriptor, range and event counters.
func (g *UserfaultfdRegistrationGuard) Stats() RegisterStats {
	return RegisterStats{}
}

// Snapshot exports descriptors, ranges, events and counters.
func (g *UserfaultfdRegistrationGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry state from a snapshot.
func (g *UserfaultfdRegistrationGuard) Restore(data []byte) error {
	return errNotImplemented
}
