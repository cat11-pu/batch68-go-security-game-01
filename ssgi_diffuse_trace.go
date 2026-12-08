package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering buffers, tracing rays and resolving
// temporal history.
var (
	ErrInvalidScene    = errors.New("invalid depth normal scene")
	ErrSceneExists     = errors.New("depth normal scene already registered")
	ErrSceneNotReady   = errors.New("depth normal scene not registered")
	ErrVersionRegress  = errors.New("buffer version does not advance")
	ErrPixelOutOfRange = errors.New("pixel out of range")
	ErrPixelMismatch   = errors.New("trace pixel does not match the resolve pixel")
	ErrRayMismatch     = errors.New("ray and radiance counts differ")
	ErrInvalidRay      = errors.New("invalid ssgi ray")
	ErrInvalidTile     = errors.New("invalid resolve tile")
	ErrBadSnapshot     = errors.New("malformed ssgi snapshot")
)

// SsgiConfig bounds ray counts, frame work and history behaviour.
type SsgiConfig struct {
	RaysPerPixel    int
	MaxFrameRays    int
	MaxPixels       int
	MaxSamples      int
	Thickness       float64
	DepthTolerance  float64
	NormalTolerance float64
	HistoryWeight   float64
}

// SsgiPixel is one integer screen pixel.
type SsgiPixel struct {
	X int
	Y int
}

// SsgiScene is the registered depth and normal buffer.
type SsgiScene struct {
	Width   int
	Height  int
	Depth   []float64
	NormalZ []float64
}

// SsgiRay is one screen space diffuse ray.
type SsgiRay struct {
	DirX       float64
	DirY       float64
	Length     float64
	DepthSlope float64
}

// SsgiTrace reports one per pixel trace.
type SsgiTrace struct {
	Pixel       SsgiPixel
	Rays        int
	Hits        int
	Rejected    int
	OutOfBounds int
	Radiance    float64
	Approximate bool
}

// SsgiNeighbors is the current pixel neighbourhood radiance interval.
type SsgiNeighbors struct {
	Min float64
	Max float64
}

// SsgiReproject carries the previous frame position and surface attributes.
type SsgiReproject struct {
	Pixel   SsgiPixel
	Depth   float64
	NormalZ float64
}

// SsgiHistory is the accumulated history of one pixel.
type SsgiHistory struct {
	Pixel    SsgiPixel
	Radiance float64
	Samples  int
	Version  int
	Valid    bool
}

// SsgiResolved reports one resolved pixel.
type SsgiResolved struct {
	Pixel           SsgiPixel
	Radiance        float64
	HistoryRadiance float64
	Samples         int
	HistoryUsed     bool
	Clamped         bool
	HistoryWeight   float64
}

// SsgiTile is one half resolution quad used for upsampling.
type SsgiTile struct {
	Pixels   [4]SsgiPixel
	Radiance [4]float64
	Depth    [4]float64
	NormalZ  [4]float64
}

// SsgiUpsampled reports one upsampled full resolution pixel.
type SsgiUpsampled struct {
	Pixel     SsgiPixel
	Radiance  float64
	WeightSum float64
}

// SsgiStats summarises buffer, frame and history counters.
type SsgiStats struct {
	Width       int
	Height      int
	Version     int
	Frame       int
	FrameRays   int
	TraceCalls  int
	Hits        int
	Rejected    int
	OutOfBounds int
	Resolves    int
	HistoryHits int
	Pixels      int
}

// SsgiDiffuseTrace owns the depth normal buffer, the per pixel history table
// and the per frame ray budget.
type SsgiDiffuseTrace struct {
	cfg SsgiConfig
}

// NewSsgiDiffuseTrace builds an empty tracer with the given limits.
func NewSsgiDiffuseTrace(cfg SsgiConfig) *SsgiDiffuseTrace {
	return &SsgiDiffuseTrace{cfg: cfg}
}

// Config returns the limits the tracer was built with.
func (s *SsgiDiffuseTrace) Config() SsgiConfig {
	return s.cfg
}

// RegisterScene validates and registers the depth normal buffer.
func (s *SsgiDiffuseTrace) RegisterScene(scene SsgiScene) error {
	return errNotImplemented
}

// Scene returns the registered depth normal buffer.
func (s *SsgiDiffuseTrace) Scene() (SsgiScene, bool) {
	return SsgiScene{}, false
}

// SetBufferVersion advances the buffer version and invalidates every history
// entry.
func (s *SsgiDiffuseTrace) SetBufferVersion(version int) error {
	return errNotImplemented
}

// CameraCut invalidates every history entry without touching the buffer.
func (s *SsgiDiffuseTrace) CameraCut() {
}

// BeginFrame starts a new frame and returns its number.
func (s *SsgiDiffuseTrace) BeginFrame() int {
	return 0
}

// TracePixel walks the requested cosine rays and accumulates accepted
// radiance.
func (s *SsgiDiffuseTrace) TracePixel(pixel SsgiPixel, rays []SsgiRay, radiance []float64) (SsgiTrace, error) {
	return SsgiTrace{}, errNotImplemented
}

// Resolve clamps the history to the current neighbourhood and blends it with
// the current trace.
func (s *SsgiDiffuseTrace) Resolve(pixel SsgiPixel, trace SsgiTrace, neighbors SsgiNeighbors, reproject SsgiReproject) (SsgiResolved, error) {
	return SsgiResolved{}, errNotImplemented
}

// History returns the accumulated history of one pixel.
func (s *SsgiDiffuseTrace) History(pixel SsgiPixel) (SsgiHistory, bool) {
	return SsgiHistory{}, false
}

// Upsample resolves one half resolution tile into one full resolution pixel.
func (s *SsgiDiffuseTrace) Upsample(tile SsgiTile) (SsgiUpsampled, error) {
	return SsgiUpsampled{}, errNotImplemented
}

// Stats reports buffer, frame and history counters.
func (s *SsgiDiffuseTrace) Stats() SsgiStats {
	return SsgiStats{}
}

// Snapshot exports the buffer, the history table, the version and counters.
func (s *SsgiDiffuseTrace) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole tracer state from a snapshot.
func (s *SsgiDiffuseTrace) Restore(data []byte) error {
	return errNotImplemented
}
