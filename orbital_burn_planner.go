package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while planning, executing and correcting an orbital burn.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrUnknownBody     = errors.New("unknown center body")
	ErrNoWindow        = errors.New("no transfer window")
	ErrBudgetExceeded  = errors.New("delta-v budget exceeded")
	ErrFuelShortage    = errors.New("insufficient fuel")
	ErrStepBudget      = errors.New("integration step budget exceeded")
	ErrPlanState       = errors.New("plan state does not allow the operation")
	ErrWindowMissed    = errors.New("transfer window missed")
	ErrCorrectionLimit = errors.New("correction limit reached")
	ErrBadSnapshot     = errors.New("bad orbit snapshot")
)

// BurnPhase is the phase of one planned or executed burn.
type BurnPhase int

// Burn phases.
const (
	PhaseIdle BurnPhase = iota
	PhasePlanned
	PhaseExecuting
	PhaseCorrecting
	PhaseInserted
	PhaseEscape
	PhaseImpact
	PhaseFailed
)

// String renders the burn phase for diagnostics.
func (p BurnPhase) String() string {
	switch p {
	case PhaseIdle:
		return "idle"
	case PhasePlanned:
		return "planned"
	case PhaseExecuting:
		return "executing"
	case PhaseCorrecting:
		return "correcting"
	case PhaseInserted:
		return "inserted"
	case PhaseEscape:
		return "escape"
	case PhaseImpact:
		return "impact"
	case PhaseFailed:
		return "failed"
	default:
		return "unknown"
	}
}

// OrbitElements carries the scaled orbital elements of one snapshot.
type OrbitElements struct {
	A    int64 `json:"a"`
	E    int64 `json:"e"`
	Inc  int64 `json:"inc"`
	RAAN int64 `json:"raan"`
	ArgP int64 `json:"argp"`
}

// CenterBody is one center of attraction with its sphere-of-influence radius.
type CenterBody struct {
	Name      string `json:"name"`
	SOIRadius int64  `json:"soi_radius"`
}

// OrbitSnapshot is the state of one craft at one instant.
type OrbitSnapshot struct {
	Body         string        `json:"body"`
	Elements     OrbitElements `json:"elements"`
	Time         int64         `json:"time"`
	Fuel         int64         `json:"fuel"`
	DeltaVUsed   int64         `json:"delta_v_used"`
	DeltaVBudget int64         `json:"delta_v_budget"`
	Corrections  int           `json:"corrections"`
	Phase        BurnPhase     `json:"phase"`
}

// BurnConfig carries the integration step, the resource budgets and the
// correction limits of one planner.
type BurnConfig struct {
	StepSeconds        int64
	MaxSteps           int
	DeltaVBudget       int64
	FuelMass           int64
	FuelPerDeltaV      int64
	MaxCorrections     int
	InsertionTolerance int64
	WindowWidth        int64
	WindowPeriod       int64
	MaxTelemetry       int
}

// BurnPlan is one accepted transfer plan.
type BurnPlan struct {
	ID             int
	WindowStart    int64
	WindowEnd      int64
	TargetBody     string
	Target         OrbitElements
	RequiredDeltaV int64
	RequiredFuel   int64
	Steps          int
	IssuedAt       int64
}

// BurnResult is the outcome of one execution or correction step.
type BurnResult struct {
	Phase       BurnPhase
	Body        string
	Elements    OrbitElements
	Time        int64
	Fuel        int64
	DeltaVUsed  int64
	Corrections int
	Error       int64
	Steps       int
}

// TelemetryEntry is one recorded integration checkpoint.
type TelemetryEntry struct {
	Time int64
	Body string
	A    int64
	Fuel int64
	Note string
}

// BurnStats reports cumulative counters of one planner.
type BurnStats struct {
	Plans       int
	Planned     int
	Rejected    int
	Executions  int
	Corrections int
	StepTotal   int
	Telemetry   int
	FuelUsed    int64
}

// OrbitalBurnPlanner owns the orbit snapshot, the active plan, the fuel budget
// and the telemetry ring of one craft.
type OrbitalBurnPlanner struct {
	mu        sync.Mutex
	cfg       BurnConfig
	bodies    []CenterBody
	state     OrbitSnapshot
	plan      BurnPlan
	hasPlan   bool
	nextID    int
	telemetry []TelemetryEntry
	stats     BurnStats
}

// NewOrbitalBurnPlanner builds a planner from the initial position and the
// configured fuel and delta-v budgets.
func NewOrbitalBurnPlanner(cfg BurnConfig, bodies []CenterBody, initial OrbitSnapshot) *OrbitalBurnPlanner {
	return &OrbitalBurnPlanner{cfg: cfg, bodies: append([]CenterBody(nil), bodies...), state: initial}
}

// Config returns the limits the planner was built with.
func (p *OrbitalBurnPlanner) Config() BurnConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg
}

// Bodies returns the registered center bodies in registration order.
func (p *OrbitalBurnPlanner) Bodies() []CenterBody {
	p.mu.Lock()
	defer p.mu.Unlock()
	return nil
}

// State returns the current orbit snapshot.
func (p *OrbitalBurnPlanner) State() OrbitSnapshot {
	p.mu.Lock()
	defer p.mu.Unlock()
	return OrbitSnapshot{}
}

// Phase returns the current burn phase.
func (p *OrbitalBurnPlanner) Phase() BurnPhase {
	p.mu.Lock()
	defer p.mu.Unlock()
	return PhaseIdle
}

// Fuel returns the remaining fuel mass.
func (p *OrbitalBurnPlanner) Fuel() int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return 0
}

// DeltaVUsed returns the delta-v consumed so far.
func (p *OrbitalBurnPlanner) DeltaVUsed() int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return 0
}

// Corrections returns the number of executed corrections.
func (p *OrbitalBurnPlanner) Corrections() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return 0
}

// PlanTransfer selects the earliest candidate window and checks the resource
// budgets without consuming anything.
func (p *OrbitalBurnPlanner) PlanTransfer(targetBody string, target OrbitElements, earliest int64, latest int64) (BurnPlan, error) {
	return BurnPlan{}, errNotImplemented
}

// Execute consumes the planned delta-v and fuel and integrates the transfer in
// fixed steps inside the selected window.
func (p *OrbitalBurnPlanner) Execute(now int64) (BurnResult, error) {
	return BurnResult{}, errNotImplemented
}

// ApplyCorrection spends fuel and delta-v on one insertion correction.
func (p *OrbitalBurnPlanner) ApplyCorrection(deltaV int64) (BurnResult, error) {
	return BurnResult{}, errNotImplemented
}

// Abort fails the active plan while keeping the last telemetry snapshot.
func (p *OrbitalBurnPlanner) Abort(reason string) error {
	return errNotImplemented
}

// Telemetry returns the recorded checkpoints in order.
func (p *OrbitalBurnPlanner) Telemetry() []TelemetryEntry {
	p.mu.Lock()
	defer p.mu.Unlock()
	return nil
}

// Snapshot exports the phase, elements, resources, plan and telemetry.
func (p *OrbitalBurnPlanner) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the planner state from a snapshot.
func (p *OrbitalBurnPlanner) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports cumulative counters of the planner.
func (p *OrbitalBurnPlanner) Stats() BurnStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	return BurnStats{}
}
