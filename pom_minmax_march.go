package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering materials, building min max pyramids and
// marching rays through the height field.
var (
	ErrInvalidMaterial  = errors.New("invalid pom material")
	ErrMaterialExists   = errors.New("pom material already registered")
	ErrMaterialFull     = errors.New("pom material capacity reached")
	ErrMaterialNotFound = errors.New("pom material not registered")
	ErrVersionRegress   = errors.New("height version does not advance")
	ErrPyramidNotBuilt  = errors.New("height pyramid not built")
	ErrPyramidStale     = errors.New("height pyramid is stale")
	ErrInvalidRay       = errors.New("invalid pom ray")
	ErrInvalidBudget    = errors.New("invalid step budget")
	ErrBadSnapshot      = errors.New("malformed pom snapshot")
)

// PomVec2 is a texture space coordinate or direction.
type PomVec2 struct {
	U float64
	V float64
}

// PomConfig bounds registration, pyramid depth and march work.
type PomConfig struct {
	MaxMaterials     int
	MaxMipLevels     int
	MaxStepsPerPixel int
	MaxFrameSteps    int
	BisectSteps      int
}

// PomMaterial is one registered height field with its shading parameters.
type PomMaterial struct {
	ID          string
	Width       int
	Height      int
	Heights     []float64
	HeightScale float64
	Version     int
	Silhouette  float64
	Wrap        bool
}

// PomPyramidLevel is one level of the min max pyramid ordered from the finest
// level zero to the coarsest level.
type PomPyramidLevel struct {
	Level  int
	Width  int
	Height int
	Min    []float64
	Max    []float64
}

// PomPyramid is the published pyramid of one material version.
type PomPyramid struct {
	MaterialID string
	Version    int
	Generation int
	Levels     []PomPyramidLevel
}

// PomRay is one tangent space march request.
type PomRay struct {
	Origin      PomVec2
	Direction   PomVec2
	StartHeight float64
	MaxDistance float64
}

// PomResult reports one march outcome.
type PomResult struct {
	UV          PomVec2
	Height      float64
	Steps       int
	Bisections  int
	Hit         bool
	Culled      bool
	Approximate bool
}

// PomStats summarises registration, pyramid and march counters.
type PomStats struct {
	Materials   int
	Pyramids    int
	Generation  int
	Frame       int
	FrameSteps  int
	Marches     int
	Hits        int
	Misses      int
	Approximate int
	Rejected    int
}

// PomMinmaxMarch owns the registered materials, the published min max
// pyramids and the per frame step budget.
type PomMinmaxMarch struct {
	cfg PomConfig
}

// NewPomMinmaxMarch builds an empty march evaluator with the given limits.
func NewPomMinmaxMarch(cfg PomConfig) *PomMinmaxMarch {
	return &PomMinmaxMarch{cfg: cfg}
}

// Config returns the limits the evaluator was built with.
func (p *PomMinmaxMarch) Config() PomConfig {
	return p.cfg
}

// RegisterMaterial validates and registers one height field material.
func (p *PomMinmaxMarch) RegisterMaterial(m PomMaterial) error {
	return errNotImplemented
}

// Material returns the registered material.
func (p *PomMinmaxMarch) Material(id string) (PomMaterial, bool) {
	return PomMaterial{}, false
}

// SetHeightVersion advances the height version of a registered material and
// marks its pyramid stale.
func (p *PomMinmaxMarch) SetHeightVersion(id string, version int) error {
	return errNotImplemented
}

// BuildPyramid builds and publishes the min max pyramid of one material.
func (p *PomMinmaxMarch) BuildPyramid(id string) (PomPyramid, error) {
	return PomPyramid{}, errNotImplemented
}

// Pyramid returns the published pyramid levels of one material.
func (p *PomMinmaxMarch) Pyramid(id string) ([]PomPyramidLevel, error) {
	return nil, errNotImplemented
}

// March walks one tangent space ray against the min max pyramid.
func (p *PomMinmaxMarch) March(id string, ray PomRay) (PomResult, error) {
	return PomResult{}, errNotImplemented
}

// BeginFrame starts a new frame with the given step budget and returns the
// frame number.
func (p *PomMinmaxMarch) BeginFrame(steps int) int {
	return 0
}

// FrameSteps returns the marching steps consumed in the current frame.
func (p *PomMinmaxMarch) FrameSteps() int {
	return 0
}

// Stats reports registration, pyramid and march counters.
func (p *PomMinmaxMarch) Stats() PomStats {
	return PomStats{}
}

// Snapshot exports materials, pyramids, versions and counters.
func (p *PomMinmaxMarch) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole evaluator state from a snapshot.
func (p *PomMinmaxMarch) Restore(data []byte) error {
	return errNotImplemented
}
