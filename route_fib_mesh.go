package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the route FIB mesh.
var (
	ErrInvalidArgument      = errors.New("invalid argument")
	ErrAdjacencyExists      = errors.New("adjacency already open")
	ErrAdjacencyMissing     = errors.New("adjacency not found")
	ErrAdjacencyCap         = errors.New("adjacency capacity exhausted")
	ErrAdjacencyBusy        = errors.New("adjacency still carries origins")
	ErrOriginExists         = errors.New("origin already open")
	ErrOriginMissing        = errors.New("origin not found")
	ErrOriginClosed         = errors.New("origin session is closed")
	ErrOriginCap            = errors.New("origin capacity exhausted")
	ErrStaleSession         = errors.New("origin session is stale")
	ErrStaleSequence        = errors.New("advertisement sequence is stale")
	ErrAdvertisementCap     = errors.New("advertisement capacity exhausted")
	ErrPrefixCap            = errors.New("prefix capacity exhausted")
	ErrAdvertisementMissing = errors.New("advertisement not found")
	ErrNoRoute              = errors.New("no route for the packet address")
	ErrBadExport            = errors.New("malformed fib export")
)

// Adjacency states kept by the mesh.
const (
	AdjacencyUp   = "up"
	AdjacencyDown = "down"
)

// Origin states kept by the mesh.
const (
	OriginActive = "active"
	OriginClosed = "closed"
)

// Advertisement states kept by the mesh.
const (
	RouteSelected  = "selected"
	RouteShadowed  = "shadowed"
	RouteWithdrawn = "withdrawn"
)

// FibLimits bounds one route FIB mesh.
type FibLimits struct {
	MaxAdjacencies    int
	MaxOrigins        int
	MaxPrefixes       int
	MaxAdvertisements int
	MaxPrefixLength   int
}

// AdjacencyView is the externally visible state of one adjacency.
type AdjacencyView struct {
	ID      string
	Address string
	State   string
	Origins int
}

// OriginView is the externally visible state of one routing origin session.
type OriginView struct {
	ID        string
	Adjacency string
	State     string
	Session   uint64
	Prefixes  int
}

// Advertisement is one prefix advertisement carried by an origin session.
type Advertisement struct {
	Origin    string
	Session   uint64
	Prefix    string
	PrefixLen int
	Metric    int
	Seq       uint64
	State     string
}

// InstalledRoute is the selected advertisement for one prefix.
type InstalledRoute struct {
	Prefix    string
	PrefixLen int
	Origin    string
	Session   uint64
	Metric    int
	Seq       uint64
	State     string
}

// ForwardDecision is the outcome of resolving one packet address.
type ForwardDecision struct {
	Address   string
	Prefix    string
	PrefixLen int
	Origin    string
	Adjacency string
	Metric    int
	Session   uint64
	Seq       uint64
}

// FibStats counts the activity of one mesh.
type FibStats struct {
	Adjacencies    int
	Origins        int
	Advertisements int
	Prefixes       int
	Active         int
	Shadowed       int
	Withdrawn      int
	Resolves       int
	Hits           int
	Misses         int
	Forwards       int
	Rejected       int
	Epoch          uint64
}

// RouteFibMesh keeps adjacencies, origin sessions and prefix advertisements,
// elects one route per prefix and resolves packets against the same facts.
type RouteFibMesh struct {
	limits      FibLimits
	mu          sync.Mutex
	seq         uint64
	epoch       uint64
	adjacencies map[string]*adjacencyEntry
	origins     map[string]*originEntry
	prefixes    map[string]*prefixEntry
	stats       FibStats
}

// adjacencyEntry is one adjacency and the state that is not part of its
// public view.
type adjacencyEntry struct {
	view AdjacencyView
}

// originEntry is one origin session and the state that is not part of its
// public view.
type originEntry struct {
	view    OriginView
	lastSeq map[string]uint64
}

// prefixEntry is one prefix and its advertisements by origin.
type prefixEntry struct {
	prefix    string
	prefixLen int
	routes    map[string]*advertEntry
}

// advertEntry is one advertisement and the state that is not part of its
// public view.
type advertEntry struct {
	view Advertisement
}

// NewRouteFibMesh builds an empty mesh with the given bounds.
func NewRouteFibMesh(limits FibLimits) *RouteFibMesh {
	return &RouteFibMesh{
		limits:      limits,
		seq:         1,
		epoch:       1,
		adjacencies: make(map[string]*adjacencyEntry),
		origins:     make(map[string]*originEntry),
		prefixes:    make(map[string]*prefixEntry),
	}
}

// ApplyLimits replaces the bounds of the mesh.
func (m *RouteFibMesh) ApplyLimits(limits FibLimits) error {
	return errNotImplemented
}

// Limits returns the bounds the mesh was built with.
func (m *RouteFibMesh) Limits() FibLimits {
	return FibLimits{}
}

// Epoch reports the current forwarding epoch.
func (m *RouteFibMesh) Epoch() uint64 {
	return 0
}

// OpenAdjacency opens one adjacency that origin sessions may attach to.
func (m *RouteFibMesh) OpenAdjacency(id, address string) (AdjacencyView, error) {
	return AdjacencyView{}, errNotImplemented
}

// SetAdjacencyState marks one adjacency as up or down.
func (m *RouteFibMesh) SetAdjacencyState(id, state string) (AdjacencyView, error) {
	return AdjacencyView{}, errNotImplemented
}

// CloseAdjacency removes one idle adjacency.
func (m *RouteFibMesh) CloseAdjacency(id string) (AdjacencyView, error) {
	return AdjacencyView{}, errNotImplemented
}

// AdjacencyOf reports the public view of one adjacency.
func (m *RouteFibMesh) AdjacencyOf(id string) (AdjacencyView, bool) {
	return AdjacencyView{}, false
}

// OpenOrigin opens one origin session on an existing adjacency.
func (m *RouteFibMesh) OpenOrigin(id, adjacency string) (OriginView, error) {
	return OriginView{}, errNotImplemented
}

// CloseOrigin closes one origin session and purges its advertisements.
func (m *RouteFibMesh) CloseOrigin(id string) (OriginView, error) {
	return OriginView{}, errNotImplemented
}

// OriginOf reports the public view of one origin session.
func (m *RouteFibMesh) OriginOf(id string) (OriginView, bool) {
	return OriginView{}, false
}

// validFibLimits reports whether the bounds are usable.
func validFibLimits(limits FibLimits) bool {
	return limits.MaxAdjacencies > 0 && limits.MaxOrigins > 0 &&
		limits.MaxPrefixes > 0 && limits.MaxAdvertisements > 0 &&
		limits.MaxPrefixLength > 0
}
