package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while flying, folding, landing and moving glide snapshots.
var (
	ErrInvalidConfig   = errors.New("invalid glide config")
	ErrInvalidRequest  = errors.New("invalid glide request")
	ErrNotAirborne     = errors.New("not airborne")
	ErrAlreadyAirborne = errors.New("already airborne")
	ErrExhausted       = errors.New("stamina exhausted")
	ErrCooldown        = errors.New("redeploy cooldown active")
	ErrNotGliding      = errors.New("not gliding")
	ErrBadSnapshot     = errors.New("bad glide snapshot")
)

// GlidePhase is the phase of one airborne session.
type GlidePhase int

const (
	// PhaseGrounded is the on-foot phase before a launch and after a landing.
	PhaseGrounded GlidePhase = iota
	// PhaseAirborne is a ballistic fall without an open wing.
	PhaseAirborne
	// PhaseGliding is an open wing driven by the lift curve.
	PhaseGliding
	// PhaseStalled is an open wing past the stall angle.
	PhaseStalled
	// PhaseFalling is the forced fall after the wing folded.
	PhaseFalling
)

// String renders the glide phase for diagnostics.
func (p GlidePhase) String() string {
	switch p {
	case PhaseGrounded:
		return "grounded"
	case PhaseAirborne:
		return "airborne"
	case PhaseGliding:
		return "gliding"
	case PhaseStalled:
		return "stalled"
	case PhaseFalling:
		return "falling"
	default:
		return "unknown"
	}
}

// LiftPoint is one sample of the lift curve.
type LiftPoint struct {
	Angle int
	Coef  int
}

// GlideConfig carries the lift curve, stamina bounds, thermal cap and landing
// thresholds of one glide warden.
type GlideConfig struct {
	LiftCurve            []LiftPoint
	StallAngle           int
	LiftScale            int
	Gravity              int
	MaxLiftPerFrame      int
	MaxClimbSpeed        int
	TerminalFall         int
	MaxStamina           int
	StaminaDrainPerFrame int
	RedeployCooldown     int
	HardLandingSpeed     int
	HardLandingDamage    int
	MaxThermalLift       int
}

// ThermalZone is one registered rising-air column.
type ThermalZone struct {
	ID      string
	Gain    int
	Floor   int
	Ceiling int
}

// LaunchRequest starts one airborne session from the ground.
type LaunchRequest struct {
	Altitude      int
	VerticalSpeed int
	Heading       int
}

// GlideTick is one logical frame of glide motion.
type GlideTick struct {
	Angle     int
	Clearance int
}

// LandingResult reports how a touchdown was resolved.
type LandingResult struct {
	Landed          bool
	Hard            bool
	Damage          int
	Speed           int
	ClearedCooldown bool
}

// GlideState is the observable snapshot of one warden.
type GlideState struct {
	Frame         int
	Phase         GlidePhase
	Deployed      bool
	Stamina       int
	MaxStamina    int
	VerticalSpeed int
	Altitude      int
	Heading       int
	Angle         int
	LiftCoef      int
	ThermalLift   int
	Cooldown      int
	HealthLost    int
	Thermals      int
}

// GlideReport reports the outcome of one glide frame.
type GlideReport struct {
	Frame         int
	Phase         GlidePhase
	Stamina       int
	VerticalSpeed int
	LiftCoef      int
	Lift          int
	ThermalLift   int
	Altitude      int
	Cooldown      int
	ForcedFold    bool
	Stalled       bool
	Landed        bool
	Landing       LandingResult
}

// GlideStats reports cumulative counters.
type GlideStats struct {
	Frames        int
	Deploys       int
	Folds         int
	ForcedFolds   int
	Stalls        int
	Landings      int
	HardLandings  int
	HealthLost    int
	PeakClimb     int
	ThermalFrames int
}

// GlideLiftWarden owns wing deployment, lift integration, stamina drain,
// thermal lift, stall entry, landing resolution and redeploy cooldown.
type GlideLiftWarden struct {
	mu sync.Mutex

	cfg GlideConfig

	frame      int
	phase      GlidePhase
	deployed   bool
	stamina    int
	vertical   int
	altitude   int
	heading    int
	angle      int
	liftCoef   int
	thermal    int
	cooldown   int
	healthLost int

	thermals map[string]ThermalZone

	stats GlideStats
}

// NewGlideLiftWarden validates the bounds and builds an idle warden.
func NewGlideLiftWarden(cfg GlideConfig) (*GlideLiftWarden, error) {
	return nil, errNotImplemented
}

// Config returns the bounds the warden was built with.
func (w *GlideLiftWarden) Config() GlideConfig {
	return GlideConfig{}
}

// Launch starts one airborne session from the ground.
func (w *GlideLiftWarden) Launch(req LaunchRequest) (GlideState, error) {
	return GlideState{}, errNotImplemented
}

// Deploy opens the wing on the current airborne session.
func (w *GlideLiftWarden) Deploy() (GlideState, error) {
	return GlideState{}, errNotImplemented
}

// Fold closes the wing and starts the redeploy cooldown.
func (w *GlideLiftWarden) Fold() (GlideState, error) {
	return GlideState{}, errNotImplemented
}

// SetHeading applies horizontal intent without moving the body.
func (w *GlideLiftWarden) SetHeading(deg int) (GlideState, error) {
	return GlideState{}, errNotImplemented
}

// RegisterThermal adds one rising-air column under the current configuration.
func (w *GlideLiftWarden) RegisterThermal(zone ThermalZone) error {
	return errNotImplemented
}

// ClearThermals removes every registered rising-air column.
func (w *GlideLiftWarden) ClearThermals() error {
	return errNotImplemented
}

// Tick integrates one logical frame of lift, stamina, altitude and landing.
func (w *GlideLiftWarden) Tick(tick GlideTick) (GlideReport, error) {
	return GlideReport{}, errNotImplemented
}

// State reports the current observable values.
func (w *GlideLiftWarden) State() GlideState {
	return GlideState{}
}

// Snapshot exports the full warden state.
func (w *GlideLiftWarden) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the full warden state from a snapshot.
func (w *GlideLiftWarden) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports cumulative counters.
func (w *GlideLiftWarden) Stats() GlideStats {
	return GlideStats{}
}
