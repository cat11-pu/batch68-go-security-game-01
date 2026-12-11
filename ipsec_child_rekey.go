package task

import (
	"encoding/json"
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the child sa registry.
var (
	ErrInvalidArgument  = errors.New("invalid argument")
	ErrParentExists     = errors.New("parent sa already registered")
	ErrParentNotFound   = errors.New("parent sa not found")
	ErrParentRetired    = errors.New("parent sa retired")
	ErrSelectorWiden    = errors.New("child selector widens the parent selector")
	ErrChildNotFound    = errors.New("child sa not found")
	ErrChildNotRekeying = errors.New("child sa is not rekeying")
	ErrChildActive      = errors.New("child sa is active")
	ErrChildRetired     = errors.New("child sa retired")
	ErrChildCap         = errors.New("child sa capacity exhausted")
	ErrSPICap           = errors.New("spi capacity exhausted")
	ErrSPIUnknown       = errors.New("spi unknown")
	ErrSPIRetired       = errors.New("spi retired")
	ErrNoSelectorMatch  = errors.New("no selector matches the packet")
	ErrBadSnapshot      = errors.New("malformed snapshot")
)

// Parent sa states kept by the registry.
const (
	ParentActive  = "active"
	ParentRetired = "retired"
)

// Child sa states kept by the registry.
const (
	ChildRekeying = "rekeying"
	ChildActive   = "active"
	ChildRetired  = "retired"
)

// RegistryConfig bounds one child sa registry.
type RegistryConfig struct {
	MaxParents           int
	MaxChildrenPerParent int
	MaxSPIs              int
	MaxComparisons       int
}

// Selector narrows the traffic a child sa may carry.
type Selector struct {
	Proto   string
	PortMin int
	PortMax int
}

// ParentSA is one negotiated parent security association and its allowed
// traffic selectors.
type ParentSA struct {
	ID        string
	Selectors []Selector
	State     string
	Children  int
}

// ChildSA is one child security association with its own spis and narrowed
// selectors.
type ChildSA struct {
	ID          string
	Parent      string
	InboundSPI  uint32
	OutboundSPI uint32
	Selectors   []Selector
	State       string
	Generation  uint64
}

// InboundMatch reports how one inbound packet was matched.
type InboundMatch struct {
	ChildID    string
	Parent     string
	SPI        uint32
	Proto      string
	Port       int
	Generation uint64
}

// RegistryStats counts the activity of one registry.
type RegistryStats struct {
	Parents        int
	RetiredParents int
	Children       int
	Active         int
	Retired        int
	SPIsInUse      int
	Rekeys         int
	Activations    int
	Revocations    int
	Rejected       int
	Comparisons    int
}

// ChildSARegistry negotiates parent selectors, allocates child spis and
// validates inbound packets against narrowed selectors.
type ChildSARegistry struct {
	cfg      RegistryConfig
	mu       sync.Mutex
	seq      uint64
	parents  map[string]*parentEntry
	children map[string]*childEntry
	spis     map[uint32]string
	stats    RegistryStats
}

// parentEntry is one parent sa and the state that is not part of its public
// view.
type parentEntry struct {
	parent ParentSA
}

// childEntry is one child sa and its allocation state.
type childEntry struct {
	child ChildSA
}

// NewChildSARegistry builds an empty registry with the given bounds.
func NewChildSARegistry(cfg RegistryConfig) *ChildSARegistry {
	return &ChildSARegistry{
		cfg:      cfg,
		parents:  make(map[string]*parentEntry),
		children: make(map[string]*childEntry),
		spis:     make(map[uint32]string),
	}
}

// Configure replaces the bounds of the registry.
func (r *ChildSARegistry) Configure(cfg RegistryConfig) error {
	return errNotImplemented
}

// Config returns the bounds the registry was built with.
func (r *ChildSARegistry) Config() RegistryConfig {
	return r.cfg
}

// Sequence reports the next logical sequence number.
func (r *ChildSARegistry) Sequence() uint64 {
	return 0
}

// RegisterParent records one parent sa with its allowed traffic selectors.
func (r *ChildSARegistry) RegisterParent(id string, selectors []Selector) (ParentSA, error) {
	return ParentSA{}, errNotImplemented
}

// Parent returns the public view of one parent sa.
func (r *ChildSARegistry) Parent(id string) (ParentSA, bool) {
	return ParentSA{}, false
}

// Parents reports how many parent associations are registered.
func (r *ChildSARegistry) Parents() int {
	return 0
}

// BeginRekey allocates a rekeying child sa with narrowed selectors.
func (r *ChildSARegistry) BeginRekey(parent string, selectors []Selector) (ChildSA, error) {
	return ChildSA{}, errNotImplemented
}

// Activate makes one rekeying child sa the active sa of its parent.
func (r *ChildSARegistry) Activate(id string) (ChildSA, error) {
	return ChildSA{}, errNotImplemented
}

// Retire marks one child sa as retired and releases its spis.
func (r *ChildSARegistry) Retire(id string) (ChildSA, error) {
	return ChildSA{}, errNotImplemented
}

// Delete removes one retired child sa from the registry.
func (r *ChildSARegistry) Delete(id string) error {
	return errNotImplemented
}

// Child returns one child sa.
func (r *ChildSARegistry) Child(id string) (ChildSA, bool) {
	return ChildSA{}, false
}

// ChildrenOf lists the child associations of one parent in ascending order.
func (r *ChildSARegistry) ChildrenOf(parent string) []ChildSA {
	return nil
}

// ChildCount reports how many live child associations one parent holds.
func (r *ChildSARegistry) ChildCount(parent string) int {
	return 0
}

// LookupSPI resolves one active inbound spi.
func (r *ChildSARegistry) LookupSPI(spi uint32) (ChildSA, bool) {
	return ChildSA{}, false
}

// CheckInbound matches one inbound packet against the active child
// associations.
func (r *ChildSARegistry) CheckInbound(spi uint32, proto string, port int) (InboundMatch, error) {
	return InboundMatch{}, errNotImplemented
}

// ActiveChildren reports how many child associations are active.
func (r *ChildSARegistry) ActiveChildren() int {
	return 0
}

// SPIsInUse reports how many inbound and outbound spis are allocated.
func (r *ChildSARegistry) SPIsInUse() int {
	return 0
}

// RetireParent retires one parent sa and every child association under it.
func (r *ChildSARegistry) RetireParent(parent string) (int, error) {
	return 0, errNotImplemented
}

// Stats reports the counters of the registry.
func (r *ChildSARegistry) Stats() RegistryStats {
	return RegistryStats{}
}

// Snapshot exports parents, children, spis and counters.
func (r *ChildSARegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry state with a snapshot.
func (r *ChildSARegistry) Restore(data []byte) error {
	return errNotImplemented
}

// registrySnapshot is the serialized form written by Snapshot.
type registrySnapshot struct {
	Config   RegistryConfig
	Seq      uint64
	Parents  []ParentSA
	Children []ChildSA
	Stats    RegistryStats
}

// marshalRegistrySnapshot encodes a snapshot.
func marshalRegistrySnapshot(snap registrySnapshot) ([]byte, error) {
	return json.Marshal(snap)
}

// validRegistryConfig reports whether the bounds are usable.
func validRegistryConfig(cfg RegistryConfig) bool {
	return cfg.MaxParents > 0 && cfg.MaxChildrenPerParent > 0 && cfg.MaxSPIs > 0 && cfg.MaxComparisons > 0
}
