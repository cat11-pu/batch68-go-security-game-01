package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering patches, aggregating edges and emitting
// tessellated output.
var (
	ErrInvalidPatch   = errors.New("invalid tessellation patch")
	ErrPatchExists    = errors.New("tessellation patch already registered")
	ErrPatchFull      = errors.New("tessellation patch capacity reached")
	ErrPatchNotFound  = errors.New("tessellation patch not registered")
	ErrVersionRegress = errors.New("displacement version does not advance")
	ErrNoPatches      = errors.New("no tessellation patch registered")
	ErrNotBuilt       = errors.New("edge factors not built")
	ErrPatchStale     = errors.New("patch factors are stale")
	ErrEdgeNotFound   = errors.New("edge factor not found")
	ErrNoFrame        = errors.New("no active tessellation frame")
	ErrBadSnapshot    = errors.New("malformed tessellation snapshot")
)

// TessConfig bounds patch registration and the per frame vertex output.
type TessConfig struct {
	MaxPatches        int
	Levels            []int
	TargetEdgePixels  float64
	CurvatureWeight   float64
	FrameVertexBudget int
}

// TessPatch is one registered triangle patch.
type TessPatch struct {
	ID                  string
	Vertices            [3]string
	Screen              [3]float64
	Curvature           float64
	Neighbors           [3]string
	DisplacementVersion int
}

// TessFactors is the normalized factor group of one patch.
type TessFactors struct {
	PatchID  string
	Outer    [3]int
	Inner    int
	BaseOnly bool
}

// TessOutput reports the emitted geometry of one patch.
type TessOutput struct {
	PatchID  string
	Outer    [3]int
	Inner    int
	Vertices int
	BaseOnly bool
}

// TessBatch reports one frame of tessellated output.
type TessBatch struct {
	Frame    int
	Scale    float64
	Budget   int
	Vertices int
	Outputs  []TessOutput
}

// TessStats summarises registration, edge aggregation and frame counters.
type TessStats struct {
	Patches    int
	Edges      int
	Generation int
	Frame      int
	Budget     int
	Scale      float64
	Vertices   int
	BaseOnly   int
	Degraded   int
	Rejected   int
	Stale      int
}

// PatchTessFactor owns the registered patches, the canonical edge table and
// the per frame vertex budget.
type PatchTessFactor struct {
	cfg TessConfig
}

// NewPatchTessFactor builds an empty tessellation evaluator with the given
// limits.
func NewPatchTessFactor(cfg TessConfig) *PatchTessFactor {
	return &PatchTessFactor{cfg: cfg}
}

// Config returns the limits the evaluator was built with.
func (p *PatchTessFactor) Config() TessConfig {
	return p.cfg
}

// RegisterPatch validates and registers one triangle patch.
func (p *PatchTessFactor) RegisterPatch(patch TessPatch) error {
	return errNotImplemented
}

// Patch returns the registered patch.
func (p *PatchTessFactor) Patch(id string) (TessPatch, bool) {
	return TessPatch{}, false
}

// SetDisplacementVersion advances the displacement version of one patch and
// marks its factors stale.
func (p *PatchTessFactor) SetDisplacementVersion(id string, version int) error {
	return errNotImplemented
}

// BuildEdges aggregates canonical edges, proposes and normalizes every
// factor, and returns the number of unique edges.
func (p *PatchTessFactor) BuildEdges() (int, error) {
	return 0, errNotImplemented
}

// EdgeKey returns the canonical key of one edge.
func (p *PatchTessFactor) EdgeKey(a, b string) string {
	return ""
}

// EdgeFactor returns the normalized factor of one canonical edge.
func (p *PatchTessFactor) EdgeFactor(key string) (int, error) {
	return 0, errNotImplemented
}

// Factors returns the normalized factor group of one patch.
func (p *PatchTessFactor) Factors(id string) (TessFactors, error) {
	return TessFactors{}, errNotImplemented
}

// BeginFrame starts a new frame with the given vertex budget and returns the
// frame number.
func (p *PatchTessFactor) BeginFrame(vertices int) int {
	return 0
}

// BuildFrame emits every patch with one shared scale under the frame vertex
// budget.
func (p *PatchTessFactor) BuildFrame() (TessBatch, error) {
	return TessBatch{}, errNotImplemented
}

// Stats reports registration, edge and frame counters.
func (p *PatchTessFactor) Stats() TessStats {
	return TessStats{}
}

// Snapshot exports patches, edge factors and frame counters.
func (p *PatchTessFactor) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole evaluator state from a snapshot.
func (p *PatchTessFactor) Restore(data []byte) error {
	return errNotImplemented
}
