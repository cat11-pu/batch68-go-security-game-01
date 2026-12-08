package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while advancing the drift and nitro ledger.
var (
	ErrInvalidConfig   = errors.New("invalid drift config")
	ErrInvalidInput    = errors.New("invalid vehicle input")
	ErrFrameRegression = errors.New("frame regression")
	ErrBoostNotReady   = errors.New("boost not ready")
	ErrBadSnapshot     = errors.New("bad drift snapshot")
)

// DriftBand is the grip phase derived from the slip angle.
type DriftBand int

const (
	BandGrip DriftBand = iota
	BandDrift
	BandSpin
)

// String renders the drift band for diagnostics.
func (b DriftBand) String() string {
	switch b {
	case BandGrip:
		return "grip"
	case BandDrift:
		return "drift"
	case BandSpin:
		return "spin"
	default:
		return "unknown"
	}
}

// DriftConfig bounds one drift and nitro ledger.
type DriftConfig struct {
	GripMax             int
	GripRecoverPerFrame int
	SlipDriftMilli      int
	SlipSpinMilli       int
	MinDriftSpeed       int
	NitroMax            int
	ChargeBase          int
	ChargeDivisor       int
	MaxChargePerFrame   int
	NitroBurnPerFrame   int
	NitroThrust         int
	OverheatFrames      int
	SpinGripDrain       int
}

// VehicleInput is one logical frame of driver input.
type VehicleInput struct {
	Frame            int
	Speed            int
	HeadingMilli     int
	VelocityDirMilli int
	CollisionImpact  int
}

// VehicleState is the observable vehicle snapshot.
type VehicleState struct {
	Frame        int
	Speed        int
	HeadingMilli int
	SlipMilli    int
	Grip         int
	Band         DriftBand
	Nitro        int
	Boost        bool
	Overheated   bool
	Collisions   int
}

// StepResult reports one adjudicated frame.
type StepResult struct {
	State         VehicleState
	NitroGained   int
	NitroSpent    int
	GripRecovered int
	ChargeDropped int
}

// DriftStats reports cumulative ledger counters.
type DriftStats struct {
	Frames        int
	DriftFrames   int
	SpinFrames    int
	ChargeGained  int
	ChargeDropped int
	NitroBurned   int
	Collisions    int
	Overheats     int
}

// DriftNitroLedger owns the grip, drift band, nitro charge and boost state.
type DriftNitroLedger struct {
	mu          sync.Mutex
	cfg         DriftConfig
	frame       int
	speed       int
	heading     int
	slip        int
	grip        int
	band        DriftBand
	nitro       int
	boost       bool
	overheat    int
	chargeCarry int
	collisions  int
	stats       DriftStats
}

// NewDriftNitroLedger validates the bounds and starts a fresh gripped vehicle.
func NewDriftNitroLedger(cfg DriftConfig) (*DriftNitroLedger, error) {
	return nil, errNotImplemented
}

// Config returns the bounds this ledger was built with.
func (d *DriftNitroLedger) Config() DriftConfig {
	return DriftConfig{}
}

// Frame returns the current logical frame.
func (d *DriftNitroLedger) Frame() int {
	return 0
}

// Nitro returns the current nitro stock.
func (d *DriftNitroLedger) Nitro() int {
	return 0
}

// Band returns the current drift band.
func (d *DriftNitroLedger) Band() DriftBand {
	return BandGrip
}

// State returns the observable vehicle state.
func (d *DriftNitroLedger) State() VehicleState {
	return VehicleState{}
}

// SetBoost toggles nitro release, refusing to start while overheated.
func (d *DriftNitroLedger) SetBoost(on bool) (VehicleState, error) {
	return VehicleState{}, errNotImplemented
}

// Step adjudicates one frame: collision first, then boost, then charge.
func (d *DriftNitroLedger) Step(input VehicleInput) (StepResult, error) {
	return StepResult{}, errNotImplemented
}

// Replay runs one input sequence and returns every adjudicated frame.
func (d *DriftNitroLedger) Replay(inputs []VehicleInput) ([]StepResult, error) {
	return nil, errNotImplemented
}

// Stats reports cumulative ledger counters.
func (d *DriftNitroLedger) Stats() DriftStats {
	return DriftStats{}
}

// Snapshot exports the full ledger state including the charge remainder.
func (d *DriftNitroLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the full ledger state from a snapshot.
func (d *DriftNitroLedger) Restore(data []byte) error {
	return errNotImplemented
}
