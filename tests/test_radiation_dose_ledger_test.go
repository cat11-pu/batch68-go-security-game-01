package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-game-dev-11"
)

var doseCfg = impl.DoseConfig{
	SafeRate:        2,
	MaxRate:         200,
	MaxDose:         1000,
	MildDose:        100,
	ModerateDose:    300,
	SevereDose:      600,
	HalfLifeFrames:  10,
	TreatmentFrames: 6,
	StageDrop:       1,
	DrugRatePercent: 50,
	DrugFrames:      4,
	MaxSources:      3,
	MaxShieldPermil: 1000,
}

func mustNewDose(t *testing.T, cfg impl.DoseConfig) *impl.RadiationDoseLedger {
	t.Helper()
	ledger, err := impl.NewRadiationDoseLedger(cfg)
	if err != nil {
		t.Fatalf("NewRadiationDoseLedger: %v", err)
	}
	return ledger
}

func mustAddSource(t *testing.T, ledger *impl.RadiationDoseLedger, src impl.RadiationSource) {
	t.Helper()
	if err := ledger.AddSource(src); err != nil {
		t.Fatalf("AddSource(%q): %v", src.ID, err)
	}
}

func mustTick(t *testing.T, ledger *impl.RadiationDoseLedger, frame int) impl.DoseTick {
	t.Helper()
	tick, err := ledger.Tick(frame)
	if err != nil {
		t.Fatalf("Tick(%d): %v", frame, err)
	}
	return tick
}

func TestNewLedgerStartsSafeAndEmpty(t *testing.T) {
	ledger := mustNewDose(t, doseCfg)
	if got := ledger.Config(); got.MaxRate != 200 || got.MildDose != 100 || got.MaxSources != 3 {
		t.Fatalf("Config() = %+v, want the configured bounds", got)
	}
	state := ledger.State()
	if state.Frame != 0 || state.Rate != 0 || state.Accumulated != 0 {
		t.Fatalf("initial frame/rate/dose = %d/%d/%d, want 0/0/0",
			state.Frame, state.Rate, state.Accumulated)
	}
	if state.Stage != impl.StageSafe || state.Sources != 0 || state.ShieldPermille != 1000 {
		t.Fatalf("initial stage/sources/shield = %v/%d/%d, want safe/0/1000",
			state.Stage, state.Sources, state.ShieldPermille)
	}
	if ledger.Stats().Ticks != 0 || ledger.Stats().DrugsTaken != 0 {
		t.Fatalf("initial stats = %+v, want zero counters", ledger.Stats())
	}
}

func TestInvalidConfigRejected(t *testing.T) {
	bad := doseCfg
	bad.MildDose = 0
	if _, err := impl.NewRadiationDoseLedger(bad); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("NewRadiationDoseLedger(bad mild threshold) error = %v, want ErrInvalidConfig", err)
	}
	bad = doseCfg
	bad.HalfLifeFrames = 0
	if _, err := impl.NewRadiationDoseLedger(bad); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("NewRadiationDoseLedger(bad half life) error = %v, want ErrInvalidConfig", err)
	}
}

func TestAddSourceValidatesAndDeduplicates(t *testing.T) {
	ledger := mustNewDose(t, doseCfg)
	mustAddSource(t, ledger, impl.RadiationSource{ID: "core", Intensity: 100, Distance: 10, ShieldPermille: 1000})
	if err := ledger.AddSource(impl.RadiationSource{ID: "core", Intensity: 50, Distance: 5, ShieldPermille: 1000}); !errors.Is(err, impl.ErrDuplicateSource) {
		t.Fatalf("duplicate AddSource error = %v, want ErrDuplicateSource", err)
	}
	if err := ledger.AddSource(impl.RadiationSource{ID: "bad", Intensity: 10, Distance: 0, ShieldPermille: 1000}); !errors.Is(err, impl.ErrInvalidSource) {
		t.Fatalf("zero distance AddSource error = %v, want ErrInvalidSource", err)
	}
	if got := ledger.State().Sources; got != 1 {
		t.Fatalf("source count = %d, want 1", got)
	}
}

func TestSourceLimitEnforced(t *testing.T) {
	ledger := mustNewDose(t, doseCfg)
	for i := 0; i < 3; i++ {
		mustAddSource(t, ledger, impl.RadiationSource{
			ID:             string(rune('a' + i)),
			Intensity:      100,
			Distance:       10,
			ShieldPermille: 1000,
		})
	}
	err := ledger.AddSource(impl.RadiationSource{ID: "over", Intensity: 100, Distance: 10, ShieldPermille: 1000})
	if !errors.Is(err, impl.ErrSourceLimit) {
		t.Fatalf("fourth AddSource error = %v, want ErrSourceLimit", err)
	}
	if got := ledger.State().Sources; got != 3 {
		t.Fatalf("source count = %d, want 3", got)
	}
}

func TestRateUsesInverseSquareAndSourceShield(t *testing.T) {
	ledger := mustNewDose(t, doseCfg)
	mustAddSource(t, ledger, impl.RadiationSource{ID: "core", Intensity: 1000, Distance: 10, ShieldPermille: 500})
	tick := mustTick(t, ledger, 1)
	if tick.Rate != 5 {
		t.Fatalf("rate = %d, want 5 from intensity/(distance*distance)*shield", tick.Rate)
	}
	if tick.Accumulated != 5 {
		t.Fatalf("accumulated = %d, want 5 after one frame", tick.Accumulated)
	}
}

func TestShieldLayersMultiplyAndClamp(t *testing.T) {
	ledger := mustNewDose(t, doseCfg)
	effective, err := ledger.SetShieldLayers([]impl.ShieldLayer{
		{ID: "suit", Permille: 500},
		{ID: "lead", Permille: 500},
	})
	if err != nil {
		t.Fatalf("SetShieldLayers: %v", err)
	}
	if effective != 250 {
		t.Fatalf("effective shield = %d, want 250 for two half layers", effective)
	}
	clamped, err := ledger.SetShieldLayers([]impl.ShieldLayer{{ID: "over", Permille: 2000}})
	if err != nil {
		t.Fatalf("SetShieldLayers(over): %v", err)
	}
	if clamped != 1000 {
		t.Fatalf("clamped shield = %d, want 1000", clamped)
	}
	mustAddSource(t, ledger, impl.RadiationSource{ID: "core", Intensity: 1000, Distance: 10, ShieldPermille: 1000})
	if tick := mustTick(t, ledger, 1); tick.Rate != 10 {
		t.Fatalf("rate with full shield = %d, want 10", tick.Rate)
	}
}

func TestMultipleSourcesSumComponentRates(t *testing.T) {
	ledger := mustNewDose(t, doseCfg)
	mustAddSource(t, ledger, impl.RadiationSource{ID: "left", Intensity: 1000, Distance: 10, ShieldPermille: 1000})
	mustAddSource(t, ledger, impl.RadiationSource{ID: "right", Intensity: 2000, Distance: 20, ShieldPermille: 1000})
	tick := mustTick(t, ledger, 1)
	if tick.Rate != 15 {
		t.Fatalf("summed rate = %d, want 15 from 10 plus 5", tick.Rate)
	}
}

func TestRateCappedAtMaxRate(t *testing.T) {
	ledger := mustNewDose(t, doseCfg)
	mustAddSource(t, ledger, impl.RadiationSource{ID: "hot", Intensity: 500000, Distance: 1, ShieldPermille: 1000})
	tick := mustTick(t, ledger, 1)
	if tick.Rate != 200 || !tick.RateCapped {
		t.Fatalf("rate/capped = %d/%v, want 200/true", tick.Rate, tick.RateCapped)
	}
	if ledger.Stats().RateCapped != 1 {
		t.Fatalf("rate capped counter = %d, want 1", ledger.Stats().RateCapped)
	}
}

func TestTickAccumulatesDoseAndEscalatesStage(t *testing.T) {
	ledger := mustNewDose(t, doseCfg)
	mustAddSource(t, ledger, impl.RadiationSource{ID: "core", Intensity: 1000, Distance: 10, ShieldPermille: 1000})
	for frame := 1; frame <= 11; frame++ {
		mustTick(t, ledger, frame)
	}
	state := ledger.State()
	if state.Accumulated != 110 {
		t.Fatalf("accumulated = %d, want 110", state.Accumulated)
	}
	if state.Stage != impl.StageMild {
		t.Fatalf("stage = %v, want mild after crossing the mild threshold", state.Stage)
	}
	for frame := 12; frame <= 61; frame++ {
		mustTick(t, ledger, frame)
	}
	if got := ledger.State().Stage; got != impl.StageSevere {
		t.Fatalf("stage = %v, want severe after 610 accumulated dose", got)
	}
}

func TestRemoveSourceKeepsAccumulatedDose(t *testing.T) {
	ledger := mustNewDose(t, doseCfg)
	mustAddSource(t, ledger, impl.RadiationSource{ID: "core", Intensity: 1000, Distance: 10, ShieldPermille: 1000})
	for frame := 1; frame <= 5; frame++ {
		mustTick(t, ledger, frame)
	}
	if err := ledger.RemoveSource("core"); err != nil {
		t.Fatalf("RemoveSource: %v", err)
	}
	if err := ledger.RemoveSource("missing"); !errors.Is(err, impl.ErrUnknownSource) {
		t.Fatalf("RemoveSource(missing) error = %v, want ErrUnknownSource", err)
	}
	tick := mustTick(t, ledger, 6)
	if tick.Rate != 0 {
		t.Fatalf("rate after leaving the area = %d, want 0", tick.Rate)
	}
	if tick.Accumulated < 50 {
		t.Fatalf("accumulated after leaving the area = %d, want at least 50", tick.Accumulated)
	}
}

func TestBelowSafeLineHalvesEveryHalfLife(t *testing.T) {
	ledger := mustNewDose(t, doseCfg)
	mustAddSource(t, ledger, impl.RadiationSource{ID: "core", Intensity: 1000, Distance: 10, ShieldPermille: 1000})
	for frame := 1; frame <= 10; frame++ {
		mustTick(t, ledger, frame)
	}
	if got := ledger.State().Accumulated; got != 100 {
		t.Fatalf("accumulated = %d, want 100", got)
	}
	if err := ledger.RemoveSource("core"); err != nil {
		t.Fatalf("RemoveSource: %v", err)
	}
	var tick impl.DoseTick
	for frame := 11; frame <= 20; frame++ {
		tick = mustTick(t, ledger, frame)
	}
	if tick.Accumulated != 50 || tick.Decayed != 50 {
		t.Fatalf("after one half life accumulated/decayed = %d/%d, want 50/50",
			tick.Accumulated, tick.Decayed)
	}
}

func TestStageNeverFallsWithoutTreatment(t *testing.T) {
	ledger := mustNewDose(t, doseCfg)
	mustAddSource(t, ledger, impl.RadiationSource{ID: "core", Intensity: 1000, Distance: 10, ShieldPermille: 1000})
	for frame := 1; frame <= 61; frame++ {
		mustTick(t, ledger, frame)
	}
	if got := ledger.State().Stage; got != impl.StageSevere {
		t.Fatalf("stage before removing the source = %v, want severe", got)
	}
	if err := ledger.RemoveSource("core"); err != nil {
		t.Fatalf("RemoveSource: %v", err)
	}
	for frame := 62; frame <= 161; frame++ {
		mustTick(t, ledger, frame)
	}
	if got := ledger.State().Stage; got != impl.StageSevere {
		t.Fatalf("stage after long decay = %v, want severe until treatment", got)
	}
}

func TestTreatmentProgressPersistsAndDropsStage(t *testing.T) {
	ledger := mustNewDose(t, doseCfg)
	mustAddSource(t, ledger, impl.RadiationSource{ID: "core", Intensity: 1000, Distance: 10, ShieldPermille: 1000})
	for frame := 1; frame <= 11; frame++ {
		mustTick(t, ledger, frame)
	}
	started, err := ledger.StartTreatment()
	if err != nil {
		t.Fatalf("StartTreatment: %v", err)
	}
	if started.Stage != impl.StageTreatment || started.Progress != 0 {
		t.Fatalf("treatment start = %+v, want treatment stage with zero progress", started)
	}
	for frame := 12; frame <= 14; frame++ {
		mustTick(t, ledger, frame)
	}
	stopped, err := ledger.StopTreatment()
	if err != nil {
		t.Fatalf("StopTreatment: %v", err)
	}
	if stopped.Progress != 3 {
		t.Fatalf("interrupted progress = %d, want 3", stopped.Progress)
	}
	if stopped.Stage != impl.StageMild {
		t.Fatalf("stage after interruption = %v, want the pre treatment stage mild", stopped.Stage)
	}
	resumed, err := ledger.StartTreatment()
	if err != nil {
		t.Fatalf("resume StartTreatment: %v", err)
	}
	if resumed.Progress != 3 {
		t.Fatalf("resumed progress = %d, want the retained progress 3", resumed.Progress)
	}
	for frame := 15; frame <= 17; frame++ {
		mustTick(t, ledger, frame)
	}
	state := ledger.State()
	if state.Accumulated < 100 {
		t.Fatalf("accumulated after treatment = %d, want the dose retained", state.Accumulated)
	}
	if state.Stage != impl.StageExposed {
		t.Fatalf("stage after dropping one step = %v, want exposed", state.Stage)
	}
}

func TestDrugRefreshDoesNotStack(t *testing.T) {
	ledger := mustNewDose(t, doseCfg)
	mustAddSource(t, ledger, impl.RadiationSource{ID: "core", Intensity: 1000, Distance: 10, ShieldPermille: 1000})
	drug, err := ledger.TakeDrug()
	if err != nil {
		t.Fatalf("TakeDrug: %v", err)
	}
	if drug.Frames != 4 || drug.RatePercent != 50 {
		t.Fatalf("drug = %+v, want 4 frames at 50 percent", drug)
	}
	tick := mustTick(t, ledger, 1)
	if tick.Rate != 5 {
		t.Fatalf("rate under drug = %d, want 5", tick.Rate)
	}
	refreshed, err := ledger.TakeDrug()
	if err != nil {
		t.Fatalf("second TakeDrug: %v", err)
	}
	if !refreshed.Refreshed || refreshed.Frames != 4 || refreshed.RatePercent != 50 {
		t.Fatalf("refreshed drug = %+v, want 4 frames still at 50 percent", refreshed)
	}
	if tick := mustTick(t, ledger, 2); tick.Rate != 5 {
		t.Fatalf("rate after refresh = %d, want 5 without stacking", tick.Rate)
	}
}

func TestSnapshotRestoreKeepsAccumulatedDose(t *testing.T) {
	ledger := mustNewDose(t, doseCfg)
	mustAddSource(t, ledger, impl.RadiationSource{ID: "core", Intensity: 1000, Distance: 10, ShieldPermille: 1000})
	for frame := 1; frame <= 5; frame++ {
		mustTick(t, ledger, frame)
	}
	before := ledger.State()
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if err := ledger.RemoveSource("core"); err != nil {
		t.Fatalf("RemoveSource: %v", err)
	}
	mustTick(t, ledger, 6)
	if err := ledger.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	after := ledger.State()
	if after.Accumulated != before.Accumulated || after.Stage != before.Stage {
		t.Fatalf("restored dose/stage = %d/%v, want %d/%v",
			after.Accumulated, after.Stage, before.Accumulated, before.Stage)
	}
	if after.Sources != 1 {
		t.Fatalf("restored source count = %d, want 1", after.Sources)
	}
	if err := ledger.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(nil) error = %v, want ErrBadSnapshot", err)
	}
}
