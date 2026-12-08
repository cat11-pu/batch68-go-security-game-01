package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-game-dev-10"
)

var thermoCfg = impl.ThermoConfig{
	BaseTemp:               37000,
	MinTemp:                30000,
	MaxTemp:                42000,
	ShiverTemp:             36500,
	HypoTemp:               35800,
	CriticalTemp:           35000,
	Hysteresis:             60,
	HeatCapacity:           200,
	MaxStep:                400,
	Evaporation:            10,
	WetLoss:                200,
	WaterInsulationPercent: 50,
	Insulation:             8000,
	HeatRange:              40,
	MaxHeatGain:            600,
	CriticalDamageInterval: 2,
	CriticalDamage:         5,
	StartHealth:            20,
	MaxWind:                200,
	WindChill:              100,
}

func mustThermo(t *testing.T, cfg impl.ThermoConfig) *impl.ThermoregulationWarden {
	t.Helper()
	w, err := impl.NewThermoregulationWarden(cfg)
	if err != nil {
		t.Fatalf("NewThermoregulationWarden failed: %v", err)
	}
	if w == nil {
		t.Fatal("NewThermoregulationWarden returned nil")
	}
	return w
}

func mustThermoTick(t *testing.T, w *impl.ThermoregulationWarden, ambient, wind int) impl.ThermoReport {
	t.Helper()
	report, err := w.Tick(impl.EnvSample{Ambient: ambient, Wind: wind})
	if err != nil {
		t.Fatalf("Tick(ambient=%d, wind=%d) failed: %v", ambient, wind, err)
	}
	return report
}

func TestThermoInitialWarmBody(t *testing.T) {
	w := mustThermo(t, thermoCfg)
	cfg := w.Config()
	if cfg.BaseTemp != 37000 || cfg.ShiverTemp != 36500 || cfg.MaxStep != 400 || cfg.HeatRange != 40 {
		t.Fatalf("Config() = %+v, want the configured thresholds and rates", cfg)
	}
	state := w.State()
	if state.Temp != 37000 || state.Stage != impl.StageNormal || state.Health != 20 {
		t.Fatalf("initial body = %+v, want 37000 at normal with 20 health", state)
	}
	if state.Wetness != 0 || state.InWater || state.HeatSources != 0 || state.Frame != 0 {
		t.Fatalf("initial exposure = %+v, want a dry body without heat sources", state)
	}
	if w.Temp() != 37000 || w.Stage() != impl.StageNormal || w.Health() != 20 {
		t.Fatalf("accessors = %d/%v/%d, want 37000/normal/20", w.Temp(), w.Stage(), w.Health())
	}
}

func TestThermoRejectsInvalidThresholds(t *testing.T) {
	bad := thermoCfg
	bad.BaseTemp = 36500
	if _, err := impl.NewThermoregulationWarden(bad); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("base at shiver error = %v, want ErrInvalidConfig", err)
	}
	bad = thermoCfg
	bad.WaterInsulationPercent = 0
	if _, err := impl.NewThermoregulationWarden(bad); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero insulation percent error = %v, want ErrInvalidConfig", err)
	}
	bad = thermoCfg
	bad.HeatCapacity = 0
	if _, err := impl.NewThermoregulationWarden(bad); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero heat capacity error = %v, want ErrInvalidConfig", err)
	}
	bad = thermoCfg
	bad.Hysteresis = -1
	if _, err := impl.NewThermoregulationWarden(bad); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("negative hysteresis error = %v, want ErrInvalidConfig", err)
	}
	bad = thermoCfg
	bad.MaxTemp = 36000
	if _, err := impl.NewThermoregulationWarden(bad); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("max below base error = %v, want ErrInvalidConfig", err)
	}
}

func TestThermoComfortableEnvironmentHoldsTemperature(t *testing.T) {
	w := mustThermo(t, thermoCfg)
	report := mustThermoTick(t, w, 29000, 0)
	if report.FeelsLike != 37000 || report.Temp != 37000 || report.Stage != impl.StageNormal {
		t.Fatalf("comfortable report = %+v, want feel 37000 and an unchanged body", report)
	}
	if report.StageChanged || report.Damage != 0 || report.Health != 20 {
		t.Fatalf("comfortable stage/damage = %+v, want no change and no damage", report)
	}
}

func TestThermoColdDriftIsCappedPerFrame(t *testing.T) {
	w := mustThermo(t, thermoCfg)
	report := mustThermoTick(t, w, 0, 0)
	if report.FeelsLike != 8000 {
		t.Fatalf("cold feels-like = %d, want 8000", report.FeelsLike)
	}
	if report.Temp != 36855 || report.Stage != impl.StageNormal {
		t.Fatalf("first cold frame = %+v, want 36855 and still normal", report)
	}
	second := mustThermoTick(t, w, 0, 0)
	if second.Temp >= report.Temp {
		t.Fatalf("second cold frame temp = %d, want a further drop from %d", second.Temp, report.Temp)
	}
}

func TestThermoStageAdvancesOneStepPerFrame(t *testing.T) {
	cfg := thermoCfg
	cfg.HeatCapacity = 20
	cfg.MaxStep = 2000
	cfg.Insulation = 0
	w := mustThermo(t, cfg)
	first := mustThermoTick(t, w, -2000, 0)
	if first.Temp != 35050 {
		t.Fatalf("first plunge temp = %d, want 35050", first.Temp)
	}
	if first.Stage != impl.StageShiver {
		t.Fatalf("first plunge stage = %v, want only one step to shiver", first.Stage)
	}
	second := mustThermoTick(t, w, -2000, 0)
	if second.Temp != 33198 || second.Stage != impl.StageHypo {
		t.Fatalf("second plunge = %+v, want 33198 and one step to hypo", second)
	}
	third := mustThermoTick(t, w, -2000, 0)
	if third.Temp != 31439 || third.Stage != impl.StageCritical {
		t.Fatalf("third plunge = %+v, want 31439 and one step to critical", third)
	}
}

func TestThermoWaterSoaksBodyAndHalvesInsulation(t *testing.T) {
	dry := mustThermo(t, thermoCfg)
	wet := mustThermo(t, thermoCfg)
	if _, err := wet.EnterWater(); err != nil {
		t.Fatalf("EnterWater failed: %v", err)
	}
	if wet.State().Wetness != 100 || wet.State().EffectiveInsulation != 4000 {
		t.Fatalf("wet state = %+v, want wetness 100 and insulation 4000", wet.State())
	}
	for i := 0; i < 10; i++ {
		mustThermoTick(t, dry, 20000, 0)
		mustThermoTick(t, wet, 20000, 0)
	}
	if wet.Temp() >= dry.Temp() {
		t.Fatalf("wet temp %d vs dry temp %d, want the wet body colder", wet.Temp(), dry.Temp())
	}
	if dry.Temp()-wet.Temp() < 100 {
		t.Fatalf("wet/dry gap = %d, want at least 100 thousandths", dry.Temp()-wet.Temp())
	}
	if dry.State().Wetness != 0 || dry.State().EffectiveInsulation != 8000 {
		t.Fatalf("dry state = %+v, want dry with full insulation", dry.State())
	}
}

func TestThermoWetnessEvaporatesAfterLeavingWater(t *testing.T) {
	w := mustThermo(t, thermoCfg)
	if _, err := w.EnterWater(); err != nil {
		t.Fatalf("EnterWater failed: %v", err)
	}
	if _, err := w.EnterWater(); !errors.Is(err, impl.ErrAlreadyInWater) {
		t.Fatalf("second EnterWater error = %v, want ErrAlreadyInWater", err)
	}
	if _, err := w.ExitWater(); err != nil {
		t.Fatalf("ExitWater failed: %v", err)
	}
	if _, err := w.ExitWater(); !errors.Is(err, impl.ErrNotInWater) {
		t.Fatalf("second ExitWater error = %v, want ErrNotInWater", err)
	}
	for i := 0; i < 3; i++ {
		mustThermoTick(t, w, 29000, 0)
	}
	if w.State().Wetness != 70 {
		t.Fatalf("wetness after 3 dry frames = %d, want 70", w.State().Wetness)
	}
	if w.State().InWater || w.State().EffectiveInsulation != 8000 {
		t.Fatalf("state after drying = %+v, want dry with full insulation", w.State())
	}
}

func TestThermoWindChillAcceleratesCooling(t *testing.T) {
	calm := mustThermo(t, thermoCfg)
	windy := mustThermo(t, thermoCfg)
	for i := 0; i < 10; i++ {
		mustThermoTick(t, calm, 20000, 0)
		mustThermoTick(t, windy, 20000, 30)
	}
	if windy.Temp() >= calm.Temp() {
		t.Fatalf("windy temp %d vs calm %d, want the windy body colder", windy.Temp(), calm.Temp())
	}
	if calm.Temp()-windy.Temp() < 100 {
		t.Fatalf("wind gap = %d, want at least 100 thousandths", calm.Temp()-windy.Temp())
	}
}

func TestThermoHeatSourceWarmsWithinRange(t *testing.T) {
	w := mustThermo(t, thermoCfg)
	if err := w.AddHeatSource(impl.HeatSource{ID: "fire", Power: 800, Distance: 20}); err != nil {
		t.Fatalf("AddHeatSource failed: %v", err)
	}
	report := mustThermoTick(t, w, 20000, 0)
	if report.HeatGain != 400 {
		t.Fatalf("heat gain at half range = %d, want 400", report.HeatGain)
	}
	if report.Temp != 37355 || report.Stage != impl.StageNormal {
		t.Fatalf("warmed body = %+v, want 37355 and normal", report)
	}
	if w.State().HeatSources != 1 {
		t.Fatalf("heat source count = %d, want 1", w.State().HeatSources)
	}
}

func TestThermoHeatSourceOutsideRangeDoesNothing(t *testing.T) {
	w := mustThermo(t, thermoCfg)
	if err := w.AddHeatSource(impl.HeatSource{ID: "far", Power: 800, Distance: 50}); err != nil {
		t.Fatalf("AddHeatSource failed: %v", err)
	}
	report := mustThermoTick(t, w, 20000, 0)
	if report.HeatGain != 0 || report.Temp != 36955 {
		t.Fatalf("out-of-range report = %+v, want no gain and the plain cooling", report)
	}
	if err := w.AddHeatSource(impl.HeatSource{ID: "near", Power: 800, Distance: 20}); err != nil {
		t.Fatalf("AddHeatSource near failed: %v", err)
	}
	warm := mustThermoTick(t, w, 20000, 0)
	if warm.HeatGain != 400 || warm.Temp <= report.Temp {
		t.Fatalf("near source report = %+v, want a warming frame", warm)
	}
	if err := w.RemoveHeatSource("near"); err != nil {
		t.Fatalf("RemoveHeatSource failed: %v", err)
	}
	if err := w.RemoveHeatSource("near"); !errors.Is(err, impl.ErrNotFound) {
		t.Fatalf("second removal error = %v, want ErrNotFound", err)
	}
	cooled := mustThermoTick(t, w, 20000, 0)
	if cooled.HeatGain != 0 || cooled.Temp >= warm.Temp {
		t.Fatalf("post-removal report = %+v, want the bonus gone", cooled)
	}
}

func TestThermoHeatGainAndStepAreCapped(t *testing.T) {
	w := mustThermo(t, thermoCfg)
	if err := w.AddHeatSource(impl.HeatSource{ID: "a", Power: 5000, Distance: 0}); err != nil {
		t.Fatalf("AddHeatSource a failed: %v", err)
	}
	if err := w.AddHeatSource(impl.HeatSource{ID: "b", Power: 5000, Distance: 0}); err != nil {
		t.Fatalf("AddHeatSource b failed: %v", err)
	}
	report := mustThermoTick(t, w, 20000, 0)
	if report.HeatGain != 600 {
		t.Fatalf("summed heat gain = %d, want the 600 cap", report.HeatGain)
	}
	if report.Temp != 37400 {
		t.Fatalf("capped step temp = %d, want 37400 after a 400 step cap", report.Temp)
	}
	second := mustThermoTick(t, w, 20000, 0)
	if second.Temp-report.Temp > 400 {
		t.Fatalf("second step = %d, want no more than 400 thousandths", second.Temp-report.Temp)
	}
}

func TestThermoCriticalStageDamagesUntilDeath(t *testing.T) {
	cfg := thermoCfg
	cfg.HeatCapacity = 20
	cfg.MaxStep = 2000
	cfg.Insulation = 0
	w := mustThermo(t, cfg)
	mustThermoTick(t, w, -2000, 0)
	mustThermoTick(t, w, -2000, 0)
	third := mustThermoTick(t, w, -2000, 0)
	if third.Stage != impl.StageCritical {
		t.Fatalf("stage before damage = %v, want critical", third.Stage)
	}
	deadline := 0
	for w.Health() > 0 && deadline < 12 {
		mustThermoTick(t, w, -2000, 0)
		deadline++
	}
	if w.Health() > 0 {
		t.Fatalf("health after %d critical frames = %d, want death", deadline, w.Health())
	}
	if w.Stage() != impl.StageDead {
		t.Fatalf("stage at zero health = %v, want dead", w.Stage())
	}
	if _, err := w.Tick(impl.EnvSample{Ambient: -2000}); !errors.Is(err, impl.ErrDead) {
		t.Fatalf("tick after death error = %v, want ErrDead", err)
	}
}

func TestThermoRecoveryReversesStageByStage(t *testing.T) {
	cfg := thermoCfg
	cfg.StartHealth = 100
	w := mustThermo(t, cfg)
	for i := 0; i < 8; i++ {
		mustThermoTick(t, w, -40000, 0)
	}
	if w.Stage() != impl.StageCritical {
		t.Fatalf("stage after cold exposure = %v, want critical", w.Stage())
	}
	mustThermoTick(t, w, 50000, 0)
	if w.Stage() != impl.StageCritical {
		t.Fatalf("stage just below the hysteresis = %v, want critical still", w.Stage())
	}
	previous := w.Stage()
	reachedNormal := false
	for i := 0; i < 40; i++ {
		report := mustThermoTick(t, w, 50000, 0)
		step := int(report.Stage) - int(previous)
		if step < -1 || step > 1 {
			t.Fatalf("stage jumped from %v to %v in one frame", previous, report.Stage)
		}
		previous = report.Stage
		if report.Stage == impl.StageNormal {
			reachedNormal = true
			break
		}
	}
	if !reachedNormal {
		t.Fatalf("stage after warm recovery = %v, want normal", w.Stage())
	}
	if w.Temp() < thermoCfg.ShiverTemp+thermoCfg.Hysteresis {
		t.Fatalf("temp at normal = %d, want above the shiver hysteresis band", w.Temp())
	}
}

func TestThermoSnapshotKeepsStageAndWetness(t *testing.T) {
	w := mustThermo(t, thermoCfg)
	for i := 0; i < 4; i++ {
		mustThermoTick(t, w, -40000, 0)
	}
	if w.Stage() != impl.StageHypo {
		t.Fatalf("stage before snapshot = %v, want hypo", w.Stage())
	}
	if _, err := w.EnterWater(); err != nil {
		t.Fatalf("EnterWater failed: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want data", len(data), err)
	}
	restored := mustThermo(t, thermoCfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state := restored.State()
	if state.Temp != 35632 || state.Stage != impl.StageHypo {
		t.Fatalf("restored body = %+v, want 35632 at hypo", state)
	}
	if state.Wetness != 100 || !state.InWater || state.Health != 20 {
		t.Fatalf("restored exposure = %+v, want the soaked body preserved", state)
	}
	report := mustThermoTick(t, restored, -40000, 0)
	if report.Temp >= 35632 {
		t.Fatalf("post-restore cold frame = %d, want a continued drop", report.Temp)
	}
	if report.Temp != 35273 || report.Stage != impl.StageHypo {
		t.Fatalf("post-restore report = %+v, want 35273 and hypo", report)
	}
}

func TestThermoRestoreRejectsMalformedSnapshot(t *testing.T) {
	w := mustThermo(t, thermoCfg)
	mustThermoTick(t, w, 0, 0)
	if err := w.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := w.Restore([]byte("{not-a-thermo-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	state := w.State()
	if state.Frame != 1 || state.Temp != 36855 || state.Stage != impl.StageNormal {
		t.Fatalf("state after bad restore = %+v, want frame 1 at 36855", state)
	}
}
