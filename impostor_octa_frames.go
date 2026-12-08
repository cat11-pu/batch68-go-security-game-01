package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering instances, encoding views and rebuilding
// atlas pages.
var (
	ErrInvalidConfig   = errors.New("invalid atlas config")
	ErrInvalidInstance = errors.New("invalid instance spec")
	ErrInstanceExists  = errors.New("instance already registered")
	ErrInstanceLimit   = errors.New("active instance limit reached")
	ErrUnknownInstance = errors.New("unknown instance")
	ErrInvalidView     = errors.New("invalid view direction")
	ErrInvalidVersion  = errors.New("invalid geometry version")
	ErrInvalidLOD      = errors.New("invalid mesh lod")
	ErrBadSnapshot     = errors.New("malformed impostor snapshot")
)

// AtlasConfig carries the frame grid, page limits and rebuilding budgets.
type AtlasConfig struct {
	FrameCols           int
	FrameRows           int
	MaxFramesPerPage    int
	MaxPages            int
	MaxActive           int
	MaxRebuildsPerFrame int
	BlendBand           float64
}

// Vec3 is a direction in world space.
type Vec3 struct {
	X float64
	Y float64
	Z float64
}

// InstanceSpec describes one impostor instance.
type InstanceSpec struct {
	ID              string
	GeometryVersion uint32
	MeshLOD         int
	Page            int
}

// OctaCoord is a quantized octahedral view coordinate.
type OctaCoord struct {
	U        float64
	V        float64
	Frame    int
	Neighbor int
	Blend    float64
}

// FrameChoice is the selected atlas frame pair of one query.
type FrameChoice struct {
	Instance    string
	FrameIndex  int
	Pair        [2]int
	Weights     [2]float64
	Page        int
	PageVersion uint32
	UsingMesh   bool
	Pending     bool
	FrameReady  bool
}

// InstanceState summarises one instance.
type InstanceState struct {
	ID              string
	GeometryVersion uint32
	Page            int
	FramesReady     int
	Active          bool
	Rebuilding      bool
	MeshLOD         int
}

// PageState is one atlas page.
type PageState struct {
	Page     int
	Version  uint32
	Complete bool
	Frames   int
	Capacity int
}

// RebuildReport summarises one rebuilding frame.
type RebuildReport struct {
	FrameID         uint64
	Rebuilt         int
	Remaining       int
	MeshInstances   int
	BudgetExhausted bool
}

// AtlasStats reports lifetime counters.
type AtlasStats struct {
	Instances          int
	Queries            int
	BlendQueries       int
	MeshFallbacks      int
	FrameInvalidations int
	Rebuilds           int
	BudgetHits         int
}

// ImpostorOctaFrames owns instances, atlas pages, frame validity and the
// rebuilding queue.
type ImpostorOctaFrames struct {
	cfg AtlasConfig
	mu  sync.Mutex
}

// NewImpostorOctaFrames builds an atlas with the given limits.
func NewImpostorOctaFrames(cfg AtlasConfig) *ImpostorOctaFrames {
	return &ImpostorOctaFrames{cfg: cfg}
}

// Config returns the limits the atlas was built with.
func (a *ImpostorOctaFrames) Config() AtlasConfig {
	return a.cfg
}

// RegisterInstance validates and installs one instance.
func (a *ImpostorOctaFrames) RegisterInstance(spec InstanceSpec) error {
	return errNotImplemented
}

// Instance returns one registered instance.
func (a *ImpostorOctaFrames) Instance(id string) (InstanceState, bool) {
	return InstanceState{}, false
}

// SetMeshLOD updates the fallback mesh level of one instance.
func (a *ImpostorOctaFrames) SetMeshLOD(instanceID string, lod int) error {
	return errNotImplemented
}

// SetGeometryVersion bumps the geometry version and invalidates every frame.
func (a *ImpostorOctaFrames) SetGeometryVersion(version uint32) error {
	return errNotImplemented
}

// OctaEncode maps a view direction to octahedral coordinates and frame cells.
func (a *ImpostorOctaFrames) OctaEncode(dir Vec3) (OctaCoord, error) {
	return OctaCoord{}, errNotImplemented
}

// QueryView selects the frame pair of one instance for a view direction.
func (a *ImpostorOctaFrames) QueryView(instanceID string, dir Vec3) (FrameChoice, error) {
	return FrameChoice{}, errNotImplemented
}

// RebuildFrame rebuilds atlas frames within the frame budget.
func (a *ImpostorOctaFrames) RebuildFrame(frameID uint64) RebuildReport {
	return RebuildReport{}
}

// FramesReady returns how many frames of one instance are valid.
func (a *ImpostorOctaFrames) FramesReady(instanceID string) int {
	return 0
}

// Page returns one atlas page.
func (a *ImpostorOctaFrames) Page(page int) (PageState, bool) {
	return PageState{}, false
}

// Stats reports lifetime counters.
func (a *ImpostorOctaFrames) Stats() AtlasStats {
	return AtlasStats{}
}

// Snapshot exports instances, pages and counters.
func (a *ImpostorOctaFrames) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole atlas state from a snapshot.
func (a *ImpostorOctaFrames) Restore(data []byte) error {
	return errNotImplemented
}
