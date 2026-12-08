package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while balancing heat, wetness and cold stages.
var (
	ErrInvalidConfig  = errors.New("invalid thermoregulation config")
	ErrInvalidRequest = errors.New("invalid thermoregulation request")
	ErrAlreadyInWater = errors.New("body already in water")
	ErrNotInWater     = errors.New("body not in water")
	ErrNotFound       = errors.New("heat source not found")
	ErrDead           = errors.New("body is dead")
	ErrBadSnapshot    = errors.New("bad thermoregulation snapshot")
)

// ThermoStage is the cold-exposure stage of the body.
type ThermoStage int

const (
	// StageNormal is the safe stage above the shiver threshold.
	StageNormal ThermoStage = iota
	// StageShiver is the first cold stage.
	StageShiver
	// StageHypo is the second cold stage.
	StageHypo
	// StageCritical is the terminal cold stage before death.
	StageCritical
	// StageDead is reached when health runs out.
	StageDead
)

// String renders the cold stage for diagnostics.
func (s ThermoStage) String() string {
	switch s {
	case StageNormal:
		return "normal"
	case StageShiver:
		return "shiver"
	case StageHypo:
		return "hypo"
	case StageCritical:
		return "critical"
	case StageDead:
		return "dead"
	default:
		return "unknown"
	}
}

// ThermoConfig carries temperature thresholds, heat capacity, wetness rates,
// insulation, heat-source range and critical damage of one body.
type ThermoConfig struct {
	BaseTemp               int
	MinTemp                int
	MaxTemp                int
	ShiverTemp             int
	HypoTemp               int
	CriticalTemp           int
	Hysteresis             int
	HeatCapacity           int
	MaxStep                int
	Evaporation            int
	WetLoss                int
	WaterInsulationPercent int
	Insulation             int
	HeatRange              int
	MaxHeatGain            int
	CriticalDamageInterval int
	CriticalDamage         int
	StartHealth            int
	MaxWind                int
	WindChill              int
}

// EnvSample is one logical frame of weather around the body.
type EnvSample struct {
	Ambient int
	Wind    int
}

// HeatSource is one registered heat emitter.
type HeatSource struct {
	ID       string
	Power    int
	Distance int
}

// ThermoState is the observable body state.
type ThermoState struct {
	Frame               int
	Temp                int
	FeelsLike           int
	Ambient             int
	Insulation          int
	EffectiveInsulation int
	Wetness             int
	Wind                int
	InWater             bool
	Stage               ThermoStage
	Health              int
	HeatSources         int
	CriticalTimer       int
}

// ThermoReport reports one thermoregulation frame.
type ThermoReport struct {
	Frame         int
	Temp          int
	FeelsLike     int
	Stage         ThermoStage
	PreviousStage ThermoStage
	StageChanged  bool
	Wetness       int
	HeatGain      int
	Health        int
	Damage        int
}

// ThermoStats reports cumulative counters.
type ThermoStats struct {
	Frames          int
	WaterEntries    int
	StageChanges    int
	DamageTaken     int
	HeatSourceTicks int
}

// ThermoregulationWarden owns feels-like temperature, heat-capacity drift,
// wetness evaporation, staged cold progression and righting recovery.
type ThermoregulationWarden struct {
	mu sync.Mutex

	cfg ThermoConfig

	frame         int
	temp          int
	feelsLike     int
	ambient       int
	wind          int
	wetness       int
	inWater       bool
	stage         ThermoStage
	health        int
	criticalTimer int

	sources map[string]HeatSource

	stats ThermoStats
}

// NewThermoregulationWarden validates the thresholds and builds a warm body.
func NewThermoregulationWarden(cfg ThermoConfig) (*ThermoregulationWarden, error) {
	return nil, errNotImplemented
}

// Config returns the bounds the body was built with.
func (w *ThermoregulationWarden) Config() ThermoConfig {
	return ThermoConfig{}
}

// Tick advances one frame of heat balance and stage progression.
func (w *ThermoregulationWarden) Tick(env EnvSample) (ThermoReport, error) {
	return ThermoReport{}, errNotImplemented
}

// EnterWater soaks the body and halves the effective insulation.
func (w *ThermoregulationWarden) EnterWater() (ThermoState, error) {
	return ThermoState{}, errNotImplemented
}

// ExitWater leaves the water and lets wetness evaporate.
func (w *ThermoregulationWarden) ExitWater() (ThermoState, error) {
	return ThermoState{}, errNotImplemented
}

// AddHeatSource registers or replaces one heat emitter.
func (w *ThermoregulationWarden) AddHeatSource(src HeatSource) error {
	return errNotImplemented
}

// RemoveHeatSource drops one heat emitter.
func (w *ThermoregulationWarden) RemoveHeatSource(id string) error {
	return errNotImplemented
}

// Temp returns the body temperature in thousandths of a degree.
func (w *ThermoregulationWarden) Temp() int {
	return 0
}

// Stage returns the current cold stage.
func (w *ThermoregulationWarden) Stage() ThermoStage {
	return StageNormal
}

// Health returns the remaining health.
func (w *ThermoregulationWarden) Health() int {
	return 0
}

// State reports the current body state.
func (w *ThermoregulationWarden) State() ThermoState {
	return ThermoState{}
}

// Snapshot exports the full body state.
func (w *ThermoregulationWarden) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the full body state from a snapshot.
func (w *ThermoregulationWarden) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports cumulative counters.
func (w *ThermoregulationWarden) Stats() ThermoStats {
	return ThermoStats{}
}
