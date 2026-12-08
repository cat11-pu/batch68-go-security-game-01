package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering density maps, registering fur instances
// and evaluating shell coverage.
var (
	ErrInvalidConfig    = errors.New("invalid fur configuration")
	ErrInvalidDensity   = errors.New("invalid density map")
	ErrDensityExists    = errors.New("density map already registered")
	ErrDensityNotFound  = errors.New("density map not registered")
	ErrDensityMissing   = errors.New("density map unavailable")
	ErrVersionRegress   = errors.New("density version does not advance")
	ErrInvalidInstance  = errors.New("invalid fur instance")
	ErrInstanceExists   = errors.New("fur instance already registered")
	ErrInstanceFull     = errors.New("fur instance capacity reached")
	ErrInstanceNotFound = errors.New("fur instance not registered")
	ErrCacheStale       = errors.New("fur shell cache is stale")
	ErrLayerOutOfRange  = errors.New("shell layer out of range")
	ErrInvalidBudget    = errors.New("invalid rebuild budget")
	ErrBadSnapshot      = errors.New("malformed fur snapshot")
)

// FurVec3 is a direction or offset in object space.
type FurVec3 struct {
	X float64
	Y float64
	Z float64
}

// FurConfig bounds shell counts, instance registration and per frame work.
type FurConfig struct {
	MaxShellsPerInstance int
	MaxInstances         int
	MaxFrameFragments    int
	DitherSteps          int
	FadeBand             float64
	NearDistance         float64
	FarDistance          float64
}

// DensityMap is a registered density texture with a monotonically growing
// version.
type DensityMap struct {
	ID      string
	Version int
	Width   int
	Height  int
	Samples []float64
}

// FurDescriptor describes one fur instance.
type FurDescriptor struct {
	ID           string
	Shells       int
	HairLength   float64
	DensityMapID string
	Gravity      FurVec3
	Wind         FurVec3
}

// ShellState is the evaluated state of one shell layer.
type ShellState struct {
	Layer    int
	Offset   float64
	Coverage float64
	Dither   int
}

// LODChoice reports the distance band, the target shell count and the survival
// probability of the shells the tighter band would drop.
type LODChoice struct {
	Band     int
	Shells   int
	Fade     float64
	Distance float64
}

// CoverageSample reports the dither decision of one shell at one pixel.
type CoverageSample struct {
	Layer     int
	Density   float64
	Coverage  float64
	Threshold float64
	Kept      bool
	Culled    bool
}

// FurView is one instance request inside a frame plan.
type FurView struct {
	InstanceID string
	Distance   float64
	Pixels     int
}

// InstancePlan reports the shell count and fragments granted to one instance.
type InstancePlan struct {
	InstanceID string
	Shells     int
	Fragments  int
	BaseOnly   bool
	Degraded   bool
}

// FramePlan reports one complete frame budget allocation.
type FramePlan struct {
	Frame     int
	Fragments int
	Instances []InstancePlan
}

// FurStats summarises registration, cache and frame state.
type FurStats struct {
	Instances         int
	DensityMaps       int
	Stale             int
	Frame             int
	Fragments         int
	Degraded          int
	Rebuilt           int
	RejectedMaps      int
	RejectedInstances int
}

// FurShellCoverage owns the registered density maps, the registered fur
// instances, the shell cache and the per frame fragment allocation.
type FurShellCoverage struct {
	cfg FurConfig
}

// NewFurShellCoverage builds an empty fur evaluator with the given limits.
func NewFurShellCoverage(cfg FurConfig) *FurShellCoverage {
	return &FurShellCoverage{cfg: cfg}
}

// Config returns the limits the evaluator was built with.
func (f *FurShellCoverage) Config() FurConfig {
	return f.cfg
}

// RegisterDensityMap validates and registers one density map.
func (f *FurShellCoverage) RegisterDensityMap(m DensityMap) error {
	return errNotImplemented
}

// DensityMap returns the registered density map.
func (f *FurShellCoverage) DensityMap(id string) (DensityMap, bool) {
	return DensityMap{}, false
}

// RemoveDensityMap removes a density map and invalidates every instance that
// referenced it.
func (f *FurShellCoverage) RemoveDensityMap(id string) error {
	return errNotImplemented
}

// SetDensityVersion advances the version of a registered density map and
// invalidates the shell cache of every referencing instance.
func (f *FurShellCoverage) SetDensityVersion(id string, version int) error {
	return errNotImplemented
}

// RegisterInstance validates and registers one fur instance.
func (f *FurShellCoverage) RegisterInstance(desc FurDescriptor) error {
	return errNotImplemented
}

// Instance returns the registered fur descriptor.
func (f *FurShellCoverage) Instance(id string) (FurDescriptor, bool) {
	return FurDescriptor{}, false
}

// Shells returns the cached shell table of one instance.
func (f *FurShellCoverage) Shells(id string) ([]ShellState, error) {
	return nil, errNotImplemented
}

// LOD classifies one distance and reports the target shell count.
func (f *FurShellCoverage) LOD(id string, distance float64) (LODChoice, error) {
	return LODChoice{}, errNotImplemented
}

// Coverage evaluates the dither decision of one shell at one pixel.
func (f *FurShellCoverage) Coverage(id string, layer, pixelX, pixelY int, distance float64) (CoverageSample, error) {
	return CoverageSample{}, errNotImplemented
}

// PlanFrame allocates shells and fragments to every requested instance under
// the frame fragment cap.
func (f *FurShellCoverage) PlanFrame(views []FurView) (FramePlan, error) {
	return FramePlan{}, errNotImplemented
}

// Rebuild rebuilds at most budget stale instances.
func (f *FurShellCoverage) Rebuild(budget int) (int, error) {
	return 0, errNotImplemented
}

// Stats reports registration, cache and frame counters.
func (f *FurShellCoverage) Stats() FurStats {
	return FurStats{}
}

// Snapshot exports density maps, instances, cache state and counters.
func (f *FurShellCoverage) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole evaluator state from a snapshot.
func (f *FurShellCoverage) Restore(data []byte) error {
	return errNotImplemented
}
