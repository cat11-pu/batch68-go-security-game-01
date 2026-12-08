package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-game-dev-17"
)

var burnBodies = []impl.CenterBody{
	{Name: "earth", SOIRadius: 20000000},
	{Name: "moon", SOIRadius: 5000000},
}

var burnCfg = impl.BurnConfig{
	StepSeconds:        60,
	MaxSteps:           20,
	DeltaVBudget:       500,
	FuelMass:           5000,
	FuelPerDeltaV:      10,
	MaxCorrections:     3,
	InsertionTolerance: 5000,
	WindowWidth:        600,
	WindowPeriod:       500,
	MaxTelemetry:       32,
}

var burnInitial = impl.OrbitSnapshot{
	Body:     "earth",
	Elements: impl.OrbitElements{A: 7000000, E: 0, Inc: 0, RAAN: 0, ArgP: 0},
	Time:     0,
}

func newPlanner(cfg impl.BurnConfig) *impl.OrbitalBurnPlanner {
	return impl.NewOrbitalBurnPlanner(cfg, burnBodies, burnInitial)
}

func burnTarget() impl.OrbitElements {
	return impl.OrbitElements{A: 7100000, E: 0, Inc: 0, RAAN: 0, ArgP: 0}
}

func mustPlan(t *testing.T, p *impl.OrbitalBurnPlanner, target impl.OrbitElements, earliest, latest int64) impl.BurnPlan {
	t.Helper()
	plan, err := p.PlanTransfer("moon", target, earliest, latest)
	if err != nil {
		t.Fatalf("PlanTransfer(earliest %d, latest %d) failed: %v", earliest, latest, err)
	}
	return plan
}

func TestNewPlannerInitialState(t *testing.T) {
	p := newPlanner(burnCfg)
	if got := p.Config(); got.FuelMass != 5000 || got.StepSeconds != 60 || got.MaxSteps != 20 {
		t.Fatalf("Config() = %+v, want the configured bounds", got)
	}
	if len(p.Bodies()) != 2 || p.Bodies()[0].Name != "earth" || p.Bodies()[1].Name != "moon" {
		t.Fatalf("Bodies() = %+v, want earth then moon", p.Bodies())
	}
	state := p.State()
	if state.Body != "earth" || state.Elements.A != 7000000 || state.Time != 0 {
		t.Fatalf("initial state = %+v, want the initial earth orbit", state)
	}
	if p.Fuel() != 5000 || p.DeltaVUsed() != 0 || p.Corrections() != 0 {
		t.Fatalf("initial fuel/used/corrections = %d/%d/%d, want 5000/0/0",
			p.Fuel(), p.DeltaVUsed(), p.Corrections())
	}
	if p.Phase() != impl.PhaseIdle {
		t.Fatalf("initial phase = %v, want idle", p.Phase())
	}
	if len(p.Telemetry()) != 0 {
		t.Fatalf("initial telemetry = %+v, want empty", p.Telemetry())
	}
}

func TestPlanRejectsUnknownBodyAndBadWindow(t *testing.T) {
	p := newPlanner(burnCfg)
	if _, err := p.PlanTransfer("mars", burnTarget(), 1000, 5000); !errors.Is(err, impl.ErrUnknownBody) {
		t.Fatalf("unknown body error = %v, want ErrUnknownBody", err)
	}
	if _, err := p.PlanTransfer("moon", burnTarget(), -1, 5000); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative earliest error = %v, want ErrInvalidRequest", err)
	}
	if _, err := p.PlanTransfer("moon", burnTarget(), 2000, 1000); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("latest before earliest error = %v, want ErrInvalidRequest", err)
	}
	if p.Phase() != impl.PhaseIdle {
		t.Fatalf("phase after rejected plans = %v, want idle", p.Phase())
	}
	if stats := p.Stats(); stats.Plans != 0 || stats.Rejected != 3 {
		t.Fatalf("stats after rejected plans = %+v, want three rejections", stats)
	}
}

func TestPlanWithZeroFuelFails(t *testing.T) {
	cfg := burnCfg
	cfg.FuelMass = 0
	p := newPlanner(cfg)
	if _, err := p.PlanTransfer("moon", burnTarget(), 1000, 5000); !errors.Is(err, impl.ErrFuelShortage) {
		t.Fatalf("zero fuel plan error = %v, want ErrFuelShortage", err)
	}
	if p.State().Elements.A != 7000000 {
		t.Fatalf("orbit after failed plan = %+v, want the unchanged semi-major axis", p.State().Elements)
	}
	if p.Fuel() != 0 || p.Phase() != impl.PhaseIdle {
		t.Fatalf("fuel/phase after failed plan = %d/%v, want 0/idle", p.Fuel(), p.Phase())
	}
}

func TestPlanRejectsBudgetOverrun(t *testing.T) {
	cfg := burnCfg
	cfg.DeltaVBudget = 50
	p := newPlanner(cfg)
	if _, err := p.PlanTransfer("moon", burnTarget(), 1000, 5000); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("budget overrun error = %v, want ErrBudgetExceeded", err)
	}
	if p.Fuel() != 5000 {
		t.Fatalf("fuel after budget rejection = %d, want 5000", p.Fuel())
	}
}

func TestPlanSelectsEarliestWindow(t *testing.T) {
	p := newPlanner(burnCfg)
	plan := mustPlan(t, p, burnTarget(), 1200, 5000)
	if plan.WindowStart != 1500 || plan.WindowEnd != 2100 {
		t.Fatalf("window = [%d,%d), want the first grid-aligned window [1500,2100)", plan.WindowStart, plan.WindowEnd)
	}
	second := newPlanner(burnCfg)
	plan = mustPlan(t, second, burnTarget(), 1000, 5000)
	if plan.WindowStart != 1000 || plan.ID != 1 {
		t.Fatalf("plan = %+v, want the earlier window on a fresh planner", plan)
	}
	if _, err := second.PlanTransfer("moon", burnTarget(), 1200, 2000); !errors.Is(err, impl.ErrNoWindow) {
		t.Fatalf("short range error = %v, want ErrNoWindow", err)
	}
}

func TestPlanTransferBuildsPlan(t *testing.T) {
	p := newPlanner(burnCfg)
	plan := mustPlan(t, p, burnTarget(), 1000, 5000)
	if plan.RequiredDeltaV != 100 || plan.RequiredFuel != 1000 {
		t.Fatalf("required delta-v/fuel = %d/%d, want 100/1000", plan.RequiredDeltaV, plan.RequiredFuel)
	}
	if plan.Steps != 10 || plan.TargetBody != "moon" || plan.IssuedAt != 0 {
		t.Fatalf("plan = %+v, want 10 steps toward moon at time 0", plan)
	}
	if p.Phase() != impl.PhasePlanned {
		t.Fatalf("phase after planning = %v, want planned", p.Phase())
	}
	if p.Fuel() != 5000 || p.DeltaVUsed() != 0 {
		t.Fatalf("fuel/used after planning = %d/%d, want no consumption", p.Fuel(), p.DeltaVUsed())
	}
	if stats := p.Stats(); stats.Planned != 1 || stats.Executions != 0 {
		t.Fatalf("stats after planning = %+v, want one plan", stats)
	}
}

func TestPlanRejectsStepBudget(t *testing.T) {
	cfg := burnCfg
	cfg.MaxSteps = 4
	p := newPlanner(cfg)
	if _, err := p.PlanTransfer("moon", burnTarget(), 1000, 5000); !errors.Is(err, impl.ErrStepBudget) {
		t.Fatalf("step budget error = %v, want ErrStepBudget", err)
	}
	if p.Phase() != impl.PhaseIdle {
		t.Fatalf("phase after step budget rejection = %v, want idle", p.Phase())
	}
}

func TestExecuteBeforeWindowKeepsFuel(t *testing.T) {
	p := newPlanner(burnCfg)
	mustPlan(t, p, burnTarget(), 1000, 5000)
	if _, err := p.Execute(999); !errors.Is(err, impl.ErrWindowMissed) {
		t.Fatalf("early execute error = %v, want ErrWindowMissed", err)
	}
	if p.Fuel() != 5000 || p.DeltaVUsed() != 0 {
		t.Fatalf("fuel/used after missed window = %d/%d, want no consumption", p.Fuel(), p.DeltaVUsed())
	}
	if p.Phase() != impl.PhasePlanned {
		t.Fatalf("phase after missed window = %v, want planned", p.Phase())
	}
}

func TestExecuteConsumesBudgetAndIntegrates(t *testing.T) {
	p := newPlanner(burnCfg)
	mustPlan(t, p, burnTarget(), 1000, 5000)
	result, err := p.Execute(1000)
	if err != nil {
		t.Fatalf("Execute(1000) failed: %v", err)
	}
	if result.Steps != 10 || result.Time != 600 {
		t.Fatalf("result steps/time = %d/%d, want 10 steps ending at time 600", result.Steps, result.Time)
	}
	if p.Fuel() != 4000 || p.DeltaVUsed() != 100 {
		t.Fatalf("fuel/used after execute = %d/%d, want 4000/100", p.Fuel(), p.DeltaVUsed())
	}
	if result.Phase != impl.PhaseCorrecting || result.Error != 9100 {
		t.Fatalf("result phase/error = %v/%d, want correcting with a 9100 m residual", result.Phase, result.Error)
	}
	if stats := p.Stats(); stats.Executions != 1 || stats.FuelUsed != 1000 {
		t.Fatalf("stats after execute = %+v, want one execution and 1000 used", stats)
	}
	if _, err := p.Execute(1000); !errors.Is(err, impl.ErrPlanState) {
		t.Fatalf("second execute error = %v, want ErrPlanState", err)
	}
}

func TestExecuteSwitchesCenterBody(t *testing.T) {
	cfg := burnCfg
	cfg.DeltaVBudget = 1000
	cfg.FuelMass = 10000
	bodies := []impl.CenterBody{
		{Name: "earth", SOIRadius: 1000000},
		{Name: "moon", SOIRadius: 5000000},
	}
	initial := impl.OrbitSnapshot{
		Body:     "earth",
		Elements: impl.OrbitElements{A: 900000, E: 0},
	}
	p := impl.NewOrbitalBurnPlanner(cfg, bodies, initial)
	target := impl.OrbitElements{A: 1500000, E: 0}
	mustPlan(t, p, target, 1000, 5000)
	result, err := p.Execute(1000)
	if err != nil {
		t.Fatalf("Execute(1000) failed: %v", err)
	}
	if result.Body != "moon" || p.State().Body != "moon" {
		t.Fatalf("center body = %q/%q, want the switch to moon", result.Body, p.State().Body)
	}
	if result.Elements.A >= 1500000 {
		t.Fatalf("semi-major axis = %d, want the recomputed value below the target", result.Elements.A)
	}
	if len(p.Telemetry()) == 0 {
		t.Fatalf("telemetry after an SOI crossing is empty, want checkpoints")
	}
}

func TestCorrectionReducesResidual(t *testing.T) {
	p := newPlanner(burnCfg)
	mustPlan(t, p, burnTarget(), 1000, 5000)
	if _, err := p.Execute(1000); err != nil {
		t.Fatalf("Execute(1000) failed: %v", err)
	}
	result, err := p.ApplyCorrection(5)
	if err != nil {
		t.Fatalf("ApplyCorrection(5) failed: %v", err)
	}
	if result.Phase != impl.PhaseInserted || result.Error != 4100 {
		t.Fatalf("correction result = %+v, want insertion with a 4100 m residual", result)
	}
	if p.Fuel() != 3950 || p.DeltaVUsed() != 105 || p.Corrections() != 1 {
		t.Fatalf("fuel/used/corrections = %d/%d/%d, want 3950/105/1", p.Fuel(), p.DeltaVUsed(), p.Corrections())
	}
}

func TestCorrectionLimitFailsClosed(t *testing.T) {
	cfg := burnCfg
	cfg.MaxCorrections = 1
	cfg.InsertionTolerance = 100
	p := newPlanner(cfg)
	mustPlan(t, p, burnTarget(), 1000, 5000)
	if _, err := p.Execute(1000); err != nil {
		t.Fatalf("Execute(1000) failed: %v", err)
	}
	result, err := p.ApplyCorrection(1)
	if err != nil {
		t.Fatalf("first ApplyCorrection failed: %v", err)
	}
	if result.Phase != impl.PhaseFailed || result.Corrections != 1 {
		t.Fatalf("result after the last correction = %+v, want failure with one correction", result)
	}
	if _, err := p.ApplyCorrection(1); !errors.Is(err, impl.ErrCorrectionLimit) {
		t.Fatalf("correction past the limit error = %v, want ErrCorrectionLimit", err)
	}
	if p.Phase() != impl.PhaseFailed {
		t.Fatalf("phase after failed corrections = %v, want failed", p.Phase())
	}
}

func TestCorrectionRejectsInsufficientFuel(t *testing.T) {
	cfg := burnCfg
	cfg.FuelMass = 1000
	cfg.MaxCorrections = 3
	p := newPlanner(cfg)
	mustPlan(t, p, burnTarget(), 1000, 5000)
	if _, err := p.Execute(1000); err != nil {
		t.Fatalf("Execute(1000) failed: %v", err)
	}
	if p.Fuel() != 0 {
		t.Fatalf("fuel after execute = %d, want 0", p.Fuel())
	}
	if _, err := p.ApplyCorrection(1); !errors.Is(err, impl.ErrFuelShortage) {
		t.Fatalf("correction without fuel error = %v, want ErrFuelShortage", err)
	}
	if p.Corrections() != 0 || p.Fuel() != 0 {
		t.Fatalf("corrections/fuel after rejection = %d/%d, want 0/0", p.Corrections(), p.Fuel())
	}
}

func TestSnapshotRestoreKeepsResources(t *testing.T) {
	p := newPlanner(burnCfg)
	mustPlan(t, p, burnTarget(), 1000, 5000)
	if _, err := p.Execute(1000); err != nil {
		t.Fatalf("Execute(1000) failed: %v", err)
	}
	data, err := p.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want data", len(data), err)
	}
	restored := newPlanner(burnCfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Fuel() != 4000 || restored.DeltaVUsed() != 100 {
		t.Fatalf("restored fuel/used = %d/%d, want 4000/100", restored.Fuel(), restored.DeltaVUsed())
	}
	if restored.Phase() != impl.PhaseCorrecting || restored.Corrections() != 0 {
		t.Fatalf("restored phase/corrections = %v/%d, want correcting/0", restored.Phase(), restored.Corrections())
	}
	if len(restored.Telemetry()) != len(p.Telemetry()) {
		t.Fatalf("restored telemetry = %d entries, want %d", len(restored.Telemetry()), len(p.Telemetry()))
	}
	result, err := restored.ApplyCorrection(5)
	if err != nil {
		t.Fatalf("correction after restore failed: %v", err)
	}
	if result.Phase != impl.PhaseInserted || restored.Fuel() != 3950 {
		t.Fatalf("correction after restore = %+v with fuel %d, want insertion and 3950", result, restored.Fuel())
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	p := newPlanner(burnCfg)
	if err := p.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := p.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := p.Restore([]byte(`{"version":99}`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("wrong version restore error = %v, want ErrBadSnapshot", err)
	}
	if p.Fuel() != 5000 || p.Phase() != impl.PhaseIdle {
		t.Fatalf("fuel/phase after bad restores = %d/%v, want 5000/idle", p.Fuel(), p.Phase())
	}
}
