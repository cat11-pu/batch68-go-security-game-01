package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering eyes, advancing pupil adaptation and
// shading cornea samples.
var (
	ErrInvalidEye      = errors.New("invalid eye descriptor")
	ErrEyeExists       = errors.New("eye already registered")
	ErrEyeFull         = errors.New("eye capacity reached")
	ErrEyeNotFound     = errors.New("eye not registered")
	ErrVersionRegress  = errors.New("iris version does not advance")
	ErrInvalidDelta    = errors.New("invalid pupil time step")
	ErrInvalidIncident = errors.New("invalid eye incident")
	ErrProxyMissing    = errors.New("distant proxy not baked")
	ErrProxyStale      = errors.New("distant proxy is stale")
	ErrBadSnapshot     = errors.New("malformed eye snapshot")
)

// EyeConfig bounds eye registration.
type EyeConfig struct {
	MaxEyes int
}

// EyeVec3 is a point or direction in eye space.
type EyeVec3 struct {
	X float64
	Y float64
	Z float64
}

// EyeDesc describes one eye.
type EyeDesc struct {
	ID              string
	CorneaRadius    float64
	RefractiveIndex float64
	IrisRadius      float64
	IrisPlaneZ      float64
	PupilMin        float64
	PupilMax        float64
	AdaptationTau   float64
	IrisVersion     int
	ProxyDistance   float64
	ProxyHysteresis float64
}

// EyeIncident is one incident ray at the outer cornea surface.
type EyeIncident struct {
	Point     EyeVec3
	Direction EyeVec3
}

// EyeState is the pupil adaptation state of one eye.
type EyeState struct {
	EyeID        string
	PupilRadius  float64
	TargetRadius float64
	IrisVersion  int
	Proxy        bool
}

// EyeUV is the polar iris texture coordinate.
type EyeUV struct {
	Angle  float64
	Radius float64
}

// EyeSample reports one shaded cornea sample.
type EyeSample struct {
	EyeID     string
	TIR       bool
	IrisHit   bool
	IrisUV    EyeUV
	EdgeFade  float64
	Fresnel   float64
	IrisColor EyeVec3
	Highlight EyeVec3
	OutColor  EyeVec3
	Proxy     bool
}

// EyeProxy is the prebaked distant substitute of one eye.
type EyeProxy struct {
	EyeID       string
	PupilRadius float64
	IrisVersion int
	Valid       bool
}

// EyePath selects between full shading and the distant proxy.
type EyePath int

// EyePathFull and EyePathProxy are the two shading paths.
const (
	EyePathFull EyePath = iota
	EyePathProxy
)

// EyeStats summarises registration, adaptation and shading counters.
type EyeStats struct {
	Eyes         int
	Samples      int
	TIR          int
	ProxySamples int
	Advances     int
	Rejected     int
}

// EyeCorneaRefract owns the registered eyes, their pupil states and their
// distant proxies.
type EyeCorneaRefract struct {
	cfg EyeConfig
}

// NewEyeCorneaRefract builds an empty eye evaluator with the given limits.
func NewEyeCorneaRefract(cfg EyeConfig) *EyeCorneaRefract {
	return &EyeCorneaRefract{cfg: cfg}
}

// Config returns the limits the evaluator was built with.
func (e *EyeCorneaRefract) Config() EyeConfig {
	return e.cfg
}

// RegisterEye validates and registers one eye.
func (e *EyeCorneaRefract) RegisterEye(desc EyeDesc) error {
	return errNotImplemented
}

// Eye returns the registered eye descriptor.
func (e *EyeCorneaRefract) Eye(id string) (EyeDesc, bool) {
	return EyeDesc{}, false
}

// SetIrisVersion advances the iris version and invalidates the eye proxy.
func (e *EyeCorneaRefract) SetIrisVersion(id string, version int) error {
	return errNotImplemented
}

// AdvancePupil moves the pupil radius towards the target over one time step.
func (e *EyeCorneaRefract) AdvancePupil(id string, target float64, dt float64) (EyeState, error) {
	return EyeState{}, errNotImplemented
}

// State returns the pupil state of one eye.
func (e *EyeCorneaRefract) State(id string) (EyeState, bool) {
	return EyeState{}, false
}

// SelectPath applies the distance hysteresis and returns the shading path.
func (e *EyeCorneaRefract) SelectPath(id string, distance float64) (EyePath, error) {
	return EyePathFull, errNotImplemented
}

// Shade evaluates one cornea sample with refraction, iris lookup and the
// corneal highlight.
func (e *EyeCorneaRefract) Shade(id string, incident EyeIncident, distance float64) (EyeSample, error) {
	return EyeSample{}, errNotImplemented
}

// Proxy returns the prebaked distant substitute of one eye.
func (e *EyeCorneaRefract) Proxy(id string) (EyeProxy, error) {
	return EyeProxy{}, errNotImplemented
}

// Stats reports registration, adaptation and shading counters.
func (e *EyeCorneaRefract) Stats() EyeStats {
	return EyeStats{}
}

// Snapshot exports eyes, pupil states, proxies and counters.
func (e *EyeCorneaRefract) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole evaluator state from a snapshot.
func (e *EyeCorneaRefract) Restore(data []byte) error {
	return errNotImplemented
}
