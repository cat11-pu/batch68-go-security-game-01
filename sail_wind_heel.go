package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while handling wind, sheets, tacks, capsizes and snapshots.
var (
	ErrInvalidConfig   = errors.New("invalid sail config")
	ErrInvalidRequest  = errors.New("invalid sail request")
	ErrNotMoored       = errors.New("vessel not moored")
	ErrNotSailing      = errors.New("vessel not sailing")
	ErrAlreadySailing  = errors.New("vessel already sailing")
	ErrWindSampled     = errors.New("wind already sampled for the frame")
	ErrFrameRegression = errors.New("frame regression")
	ErrNoWind          = errors.New("wind sample missing")
	ErrHardLag         = errors.New("tack hard lag active")
	ErrCapsized        = errors.New("vessel capsized")
	ErrNotCapsized     = errors.New("vessel not capsized")
	ErrTooMuchCargo    = errors.New("cargo exceeds the hold limit")
	ErrBadSnapshot     = errors.New("bad sail snapshot")
)

// SailPhase is the phase of one voyage session.
type SailPhase int

const (
	// PhaseMoored is the docked phase before casting off.
	PhaseMoored SailPhase = iota
	// PhaseSailing is a live voyage.
	PhaseSailing
	// PhaseTacking is the forced hard lag after a large heading change.
	PhaseTacking
	// PhaseCapsized is the knocked-down phase after excessive heel.
	PhaseCapsized
)

// String renders the sail phase for diagnostics.
func (p SailPhase) String() string {
	switch p {
	case PhaseMoored:
		return "moored"
	case PhaseSailing:
		return "sailing"
	case PhaseTacking:
		return "tacking"
	case PhaseCapsized:
		return "capsized"
	default:
		return "unknown"
	}
}

// SailConfig carries wind scaling, heel bounds, cargo limit and righting
// frames of one vessel.
type SailConfig struct {
	WindScale       int
	MaxSpeed        int
	WaterDrag       int
	DeadZoneDegrees int
	HeelPerWind     int
	HeelLimit       int
	CapsizeHeel     int
	ScatterPercent  int
	MaxCargo        int
	RightFrames     int
	HardTurnFrames  int
	TackAngle       int
	MaxWind         int
}

// SailState is the observable snapshot of one vessel.
type SailState struct {
	Frame         int
	Phase         SailPhase
	Heading       int
	Sheet         int
	WindDir       int
	WindSpeed     int
	WindSampled   bool
	Speed         int
	Heel          int
	Capsized      bool
	RightProgress int
	RightRequired int
	HardFrames    int
	CargoCount    int
	DropCount     int
}

// SailReport reports the outcome of one voyage frame.
type SailReport struct {
	Frame      int
	Phase      SailPhase
	Angle      int
	Thrust     int
	Speed      int
	Heel       int
	Capsized   bool
	HardFrames int
	DropCount  int
}

// WindReport reports one accepted wind sample.
type WindReport struct {
	Frame   int
	Dir     int
	Speed   int
	Sampled bool
}

// RightReport reports progress toward righting the vessel.
type RightReport struct {
	Progress int
	Required int
	Complete bool
	Phase    SailPhase
}

// SailStats reports cumulative counters.
type SailStats struct {
	Frames         int
	Samples        int
	CastOffs       int
	Tacks          int
	Capsizes       int
	RightCompleted int
	Scattered      int
	ThrustTotal    int
}

// SailWindHeel owns wind sampling, apparent-angle thrust, sheet-driven heel,
// tack hard lag, capsize scattering and righting progress.
type SailWindHeel struct {
	mu sync.Mutex

	cfg SailConfig

	frame         int
	phase         SailPhase
	heading       int
	sheet         int
	windDir       int
	windSpeed     int
	windSampled   bool
	speed         int
	heel          int
	capsized      bool
	rightProgress int
	hardLeft      int
	cargo         []string
	drops         []string

	stats SailStats
}

// NewSailWindHeel validates the bounds and builds a moored vessel.
func NewSailWindHeel(cfg SailConfig) (*SailWindHeel, error) {
	return nil, errNotImplemented
}

// Config returns the bounds the vessel was built with.
func (v *SailWindHeel) Config() SailConfig {
	return SailConfig{}
}

// LoadCargo fills the hold while the vessel is moored.
func (v *SailWindHeel) LoadCargo(items []string) error {
	return errNotImplemented
}

// CastOff leaves the dock and starts the voyage.
func (v *SailWindHeel) CastOff() (SailState, error) {
	return SailState{}, errNotImplemented
}

// SampleWind records the single wind sample of one logical frame.
func (v *SailWindHeel) SampleWind(frame, dir, speed int) (WindReport, error) {
	return WindReport{}, errNotImplemented
}

// SetHeading turns the bow; large changes trigger the tack hard lag.
func (v *SailWindHeel) SetHeading(deg int) (SailState, error) {
	return SailState{}, errNotImplemented
}

// SetSheet changes the sail opening between closed and full.
func (v *SailWindHeel) SetSheet(open int) (SailState, error) {
	return SailState{}, errNotImplemented
}

// Tick integrates one frame of thrust, drag, heel and capsize resolution.
func (v *SailWindHeel) Tick() (SailReport, error) {
	return SailReport{}, errNotImplemented
}

// Right accumulates righting frames while the vessel is capsized.
func (v *SailWindHeel) Right(ticks int) (RightReport, error) {
	return RightReport{}, errNotImplemented
}

// Cargo returns the items still in the hold.
func (v *SailWindHeel) Cargo() []string {
	return nil
}

// Drops returns the items scattered by capsize.
func (v *SailWindHeel) Drops() []string {
	return nil
}

// State reports the current observable values.
func (v *SailWindHeel) State() SailState {
	return SailState{}
}

// Snapshot exports the full vessel state.
func (v *SailWindHeel) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the full vessel state from a snapshot.
func (v *SailWindHeel) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports cumulative counters.
func (v *SailWindHeel) Stats() SailStats {
	return SailStats{}
}
