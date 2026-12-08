package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-game-dev-07"
)

var sailCfg = impl.SailConfig{
	WindScale:       100,
	MaxSpeed:        120,
	WaterDrag:       10,
	DeadZoneDegrees: 30,
	HeelPerWind:     100,
	HeelLimit:       80,
	CapsizeHeel:     50,
	ScatterPercent:  50,
	MaxCargo:        4,
	RightFrames:     5,
	HardTurnFrames:  5,
	TackAngle:       60,
	MaxWind:         120,
}

func mustSail(t *testing.T, cfg impl.SailConfig) *impl.SailWindHeel {
	t.Helper()
	v, err := impl.NewSailWindHeel(cfg)
	if err != nil {
		t.Fatalf("NewSailWindHeel failed: %v", err)
	}
	if v == nil {
		t.Fatal("NewSailWindHeel returned nil")
	}
	return v
}

func mustCastOff(t *testing.T, v *impl.SailWindHeel) impl.SailState {
	t.Helper()
	state, err := v.CastOff()
	if err != nil {
		t.Fatalf("CastOff failed: %v", err)
	}
	return state
}

func sampleAtCurrentFrame(t *testing.T, v *impl.SailWindHeel, dir, speed int) impl.WindReport {
	t.Helper()
	report, err := v.SampleWind(v.State().Frame, dir, speed)
	if err != nil {
		t.Fatalf("SampleWind(frame=%d, dir=%d, speed=%d) failed: %v", v.State().Frame, dir, speed, err)
	}
	return report
}

func mustSailTick(t *testing.T, v *impl.SailWindHeel) impl.SailReport {
	t.Helper()
	report, err := v.Tick()
	if err != nil {
		t.Fatalf("Tick failed: %v", err)
	}
	return report
}

func TestSailInitialConfigAndMooredState(t *testing.T) {
	v := mustSail(t, sailCfg)
	cfg := v.Config()
	if cfg.WindScale != 100 || cfg.MaxCargo != 4 || cfg.RightFrames != 5 || cfg.CapsizeHeel != 50 {
		t.Fatalf("Config() = %+v, want the configured wind and heel bounds", cfg)
	}
	state := v.State()
	if state.Phase != impl.PhaseMoored || state.Frame != 0 || state.Sheet != 0 {
		t.Fatalf("initial state = %+v, want moored at frame 0 with a closed sheet", state)
	}
	if state.Heading != 0 || state.Speed != 0 || state.Heel != 0 || state.Capsized {
		t.Fatalf("initial motion = %+v, want a still upright hull", state)
	}
	if err := v.LoadCargo([]string{"grain", "rope", "barrel", "sail"}); err != nil {
		t.Fatalf("LoadCargo failed: %v", err)
	}
	if len(v.Cargo()) != 4 || v.State().CargoCount != 4 {
		t.Fatalf("cargo after load = %d/%d, want 4", len(v.Cargo()), v.State().CargoCount)
	}
}

func TestSailCargoLimitAndMooringGate(t *testing.T) {
	v := mustSail(t, sailCfg)
	if err := v.LoadCargo([]string{"grain", "rope", "barrel", "sail"}); err != nil {
		t.Fatalf("LoadCargo failed: %v", err)
	}
	if err := v.LoadCargo([]string{"spare"}); !errors.Is(err, impl.ErrTooMuchCargo) {
		t.Fatalf("over-capacity load error = %v, want ErrTooMuchCargo", err)
	}
	if len(v.Cargo()) != 4 {
		t.Fatalf("cargo after rejected load = %d, want 4", len(v.Cargo()))
	}
	if err := v.LoadCargo(nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty load error = %v, want ErrInvalidRequest", err)
	}
	mustCastOff(t, v)
	if err := v.LoadCargo([]string{"spare"}); !errors.Is(err, impl.ErrNotMoored) {
		t.Fatalf("load while sailing error = %v, want ErrNotMoored", err)
	}
}

func TestSailCastOffAndMissingWind(t *testing.T) {
	v := mustSail(t, sailCfg)
	state := mustCastOff(t, v)
	if state.Phase != impl.PhaseSailing {
		t.Fatalf("cast off phase = %v, want sailing", state.Phase)
	}
	if _, err := v.CastOff(); !errors.Is(err, impl.ErrAlreadySailing) {
		t.Fatalf("second cast off error = %v, want ErrAlreadySailing", err)
	}
	if _, err := v.Tick(); !errors.Is(err, impl.ErrNoWind) {
		t.Fatalf("tick without wind error = %v, want ErrNoWind", err)
	}
	if v.State().Frame != 0 {
		t.Fatalf("frame after rejected tick = %d, want 0", v.State().Frame)
	}
}

func TestSailWindIsSampledOncePerFrame(t *testing.T) {
	v := mustSail(t, sailCfg)
	mustCastOff(t, v)
	sampleAtCurrentFrame(t, v, 0, 40)
	if _, err := v.SampleWind(0, 0, 40); !errors.Is(err, impl.ErrWindSampled) {
		t.Fatalf("second sample error = %v, want ErrWindSampled", err)
	}
	mustSailTick(t, v)
	if _, err := v.SampleWind(0, 0, 40); !errors.Is(err, impl.ErrFrameRegression) {
		t.Fatalf("stale sample error = %v, want ErrFrameRegression", err)
	}
	if _, err := v.SampleWind(2, 0, 40); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("future sample error = %v, want ErrInvalidRequest", err)
	}
	if _, err := v.SampleWind(1, 360, 40); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("bad wind direction error = %v, want ErrInvalidRequest", err)
	}
	if _, err := v.SampleWind(1, 0, 121); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("bad wind speed error = %v, want ErrInvalidRequest", err)
	}
	report := sampleAtCurrentFrame(t, v, 0, 40)
	if !report.Sampled || report.Frame != 1 {
		t.Fatalf("accepted sample = %+v, want sampled at frame 1", report)
	}
}

func TestSailDeadZoneKillsThrustAndBeamReachPushes(t *testing.T) {
	head := mustSail(t, sailCfg)
	mustCastOff(t, head)
	sampleAtCurrentFrame(t, head, 0, 40)
	report := mustSailTick(t, head)
	if report.Angle != 0 || report.Thrust != 0 || report.Speed != 0 {
		t.Fatalf("head-to-wind report = %+v, want zero thrust and no way", report)
	}
	if report.Heel != 0 {
		t.Fatalf("head-to-wind heel = %d, want 0", report.Heel)
	}

	beam := mustSail(t, sailCfg)
	if _, err := beam.SetHeading(90); err != nil {
		t.Fatalf("moored SetHeading failed: %v", err)
	}
	if _, err := beam.SetSheet(100); err != nil {
		t.Fatalf("moored SetSheet failed: %v", err)
	}
	mustCastOff(t, beam)
	sampleAtCurrentFrame(t, beam, 0, 40)
	beamReport := mustSailTick(t, beam)
	if beamReport.Angle != 90 || beamReport.Thrust != 40 || beamReport.Speed != 30 {
		t.Fatalf("beam reach report = %+v, want angle 90, thrust 40 and speed 30", beamReport)
	}
}

func TestSailSheetScalesThrust(t *testing.T) {
	full := mustSail(t, sailCfg)
	if _, err := full.SetHeading(90); err != nil {
		t.Fatalf("SetHeading failed: %v", err)
	}
	if _, err := full.SetSheet(100); err != nil {
		t.Fatalf("SetSheet failed: %v", err)
	}
	mustCastOff(t, full)
	sampleAtCurrentFrame(t, full, 0, 40)
	fullReport := mustSailTick(t, full)
	if fullReport.Thrust != 40 || fullReport.Speed != 30 {
		t.Fatalf("full sheet report = %+v, want thrust 40 and speed 30", fullReport)
	}

	half := mustSail(t, sailCfg)
	if _, err := half.SetHeading(90); err != nil {
		t.Fatalf("SetHeading failed: %v", err)
	}
	if _, err := half.SetSheet(50); err != nil {
		t.Fatalf("SetSheet failed: %v", err)
	}
	mustCastOff(t, half)
	sampleAtCurrentFrame(t, half, 0, 40)
	halfReport := mustSailTick(t, half)
	if halfReport.Thrust != 20 || halfReport.Speed != 10 {
		t.Fatalf("half sheet report = %+v, want thrust 20 and speed 10", halfReport)
	}
}

func TestSailHeelFollowsSheetAndWind(t *testing.T) {
	full := mustSail(t, sailCfg)
	if _, err := full.SetHeading(90); err != nil {
		t.Fatalf("SetHeading failed: %v", err)
	}
	if _, err := full.SetSheet(100); err != nil {
		t.Fatalf("SetSheet failed: %v", err)
	}
	mustCastOff(t, full)
	sampleAtCurrentFrame(t, full, 0, 30)
	if report := mustSailTick(t, full); report.Heel != 30 || report.Capsized {
		t.Fatalf("full sheet heel = %+v, want 30 and upright", report)
	}

	half := mustSail(t, sailCfg)
	if _, err := half.SetHeading(90); err != nil {
		t.Fatalf("SetHeading failed: %v", err)
	}
	if _, err := half.SetSheet(50); err != nil {
		t.Fatalf("SetSheet failed: %v", err)
	}
	mustCastOff(t, half)
	sampleAtCurrentFrame(t, half, 0, 30)
	if report := mustSailTick(t, half); report.Heel != 15 || report.Capsized {
		t.Fatalf("half sheet heel = %+v, want 15 and upright", report)
	}
}

func TestSailCapsizeScattersCargoAndStopsHull(t *testing.T) {
	v := mustSail(t, sailCfg)
	if err := v.LoadCargo([]string{"grain", "rope", "barrel", "sail"}); err != nil {
		t.Fatalf("LoadCargo failed: %v", err)
	}
	if _, err := v.SetHeading(90); err != nil {
		t.Fatalf("SetHeading failed: %v", err)
	}
	if _, err := v.SetSheet(100); err != nil {
		t.Fatalf("SetSheet failed: %v", err)
	}
	mustCastOff(t, v)
	sampleAtCurrentFrame(t, v, 0, 50)
	report := mustSailTick(t, v)
	if !report.Capsized || report.Phase != impl.PhaseCapsized {
		t.Fatalf("capsize report = %+v, want a capsized hull", report)
	}
	if report.Speed != 0 || report.Heel != 50 {
		t.Fatalf("capsize speed/heel = %d/%d, want 0/50", report.Speed, report.Heel)
	}
	if report.DropCount != 2 || len(v.Cargo()) != 2 || len(v.Drops()) != 2 {
		t.Fatalf("cargo after capsize = %d dropped/%d held/%d listed, want 2/2/2",
			report.DropCount, len(v.Cargo()), len(v.Drops()))
	}
	if v.Stats().Capsizes != 1 {
		t.Fatalf("capsize counter = %d, want 1", v.Stats().Capsizes)
	}
}

func TestSailCapsizeScattersOnlyOnce(t *testing.T) {
	v := mustSail(t, sailCfg)
	if err := v.LoadCargo([]string{"grain", "rope", "barrel", "sail"}); err != nil {
		t.Fatalf("LoadCargo failed: %v", err)
	}
	if _, err := v.SetHeading(90); err != nil {
		t.Fatalf("SetHeading failed: %v", err)
	}
	if _, err := v.SetSheet(100); err != nil {
		t.Fatalf("SetSheet failed: %v", err)
	}
	mustCastOff(t, v)
	sampleAtCurrentFrame(t, v, 0, 50)
	mustSailTick(t, v)
	for i := 0; i < 3; i++ {
		if len(v.Drops()) != 2 || len(v.Cargo()) != 2 {
			t.Fatalf("query %d changed the scatter: %d dropped/%d held", i, len(v.Drops()), len(v.Cargo()))
		}
		_ = v.State()
	}
	if _, err := v.Tick(); !errors.Is(err, impl.ErrCapsized) {
		t.Fatalf("tick while capsized error = %v, want ErrCapsized", err)
	}
	if len(v.Drops()) != 2 || v.Stats().Scattered != 2 {
		t.Fatalf("scatter after rejected tick = %d/%d, want 2", len(v.Drops()), v.Stats().Scattered)
	}
}

func TestSailRightingCompletesAfterRequiredFrames(t *testing.T) {
	v := capsizedVessel(t)
	first, err := v.Right(2)
	if err != nil {
		t.Fatalf("Right(2) failed: %v", err)
	}
	if first.Progress != 2 || first.Complete || first.Required != 5 {
		t.Fatalf("first right = %+v, want progress 2 of 5", first)
	}
	second, err := v.Right(1)
	if err != nil {
		t.Fatalf("Right(1) failed: %v", err)
	}
	if second.Progress != 3 || second.Complete {
		t.Fatalf("second right = %+v, want progress 3 of 5", second)
	}
	final, err := v.Right(2)
	if err != nil {
		t.Fatalf("Right(2) failed: %v", err)
	}
	if !final.Complete || final.Phase != impl.PhaseSailing {
		t.Fatalf("final right = %+v, want a complete righting into sailing", final)
	}
	if v.State().Capsized || v.State().RightProgress != 0 {
		t.Fatalf("state after righting = %+v, want upright with cleared progress", v.State())
	}
	if _, err := v.Right(1); !errors.Is(err, impl.ErrNotCapsized) {
		t.Fatalf("right while upright error = %v, want ErrNotCapsized", err)
	}
}

func TestSailRightingInterruptedByTurnOrSheet(t *testing.T) {
	v := capsizedVessel(t)
	if _, err := v.Right(2); err != nil {
		t.Fatalf("Right(2) failed: %v", err)
	}
	if _, err := v.SetHeading(30); !errors.Is(err, impl.ErrCapsized) {
		t.Fatalf("turn while capsized error = %v, want ErrCapsized", err)
	}
	if v.State().RightProgress != 0 {
		t.Fatalf("progress after turn = %d, want 0", v.State().RightProgress)
	}
	if _, err := v.Right(1); err != nil {
		t.Fatalf("Right(1) failed: %v", err)
	}
	if _, err := v.SetSheet(40); !errors.Is(err, impl.ErrCapsized) {
		t.Fatalf("sheet while capsized error = %v, want ErrCapsized", err)
	}
	if v.State().RightProgress != 0 || v.State().Sheet != 100 {
		t.Fatalf("state after sheet attempt = %+v, want cleared progress and locked full sheet", v.State())
	}
}

func TestSailTackHardLagLocksSheet(t *testing.T) {
	v := mustSail(t, sailCfg)
	if _, err := v.SetSheet(100); err != nil {
		t.Fatalf("SetSheet failed: %v", err)
	}
	mustCastOff(t, v)
	sampleAtCurrentFrame(t, v, 0, 40)
	mustSailTick(t, v)
	state, err := v.SetHeading(90)
	if err != nil {
		t.Fatalf("SetHeading failed: %v", err)
	}
	if state.Phase != impl.PhaseTacking || state.HardFrames != 5 {
		t.Fatalf("tack state = %+v, want tacking with 5 hard frames", state)
	}
	if _, err := v.SetSheet(40); !errors.Is(err, impl.ErrHardLag) {
		t.Fatalf("sheet during hard lag error = %v, want ErrHardLag", err)
	}
	if v.State().Sheet != 100 {
		t.Fatalf("sheet during hard lag = %d, want 100", v.State().Sheet)
	}
	for i := 0; i < 5; i++ {
		sampleAtCurrentFrame(t, v, 0, 40)
		mustSailTick(t, v)
	}
	if v.State().Phase != impl.PhaseSailing {
		t.Fatalf("phase after hard lag = %v, want sailing", v.State().Phase)
	}
	if _, err := v.SetSheet(40); err != nil {
		t.Fatalf("sheet after hard lag failed: %v", err)
	}
	if v.State().Sheet != 40 {
		t.Fatalf("sheet after hard lag = %d, want 40", v.State().Sheet)
	}
}

func TestSailSmallTurnDoesNotTriggerHardLag(t *testing.T) {
	v := mustSail(t, sailCfg)
	mustCastOff(t, v)
	state, err := v.SetHeading(30)
	if err != nil {
		t.Fatalf("SetHeading failed: %v", err)
	}
	if state.Phase != impl.PhaseSailing || state.HardFrames != 0 || state.Heading != 30 {
		t.Fatalf("small turn state = %+v, want sailing at heading 30 without hard lag", state)
	}
}

func TestSailSnapshotRestoreKeepsCapsizeAndDrops(t *testing.T) {
	v := capsizedVessel(t)
	data, err := v.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want data", len(data), err)
	}
	restored := mustSail(t, sailCfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state := restored.State()
	if !state.Capsized || state.Phase != impl.PhaseCapsized || state.Heel != 50 {
		t.Fatalf("restored state = %+v, want the same capsized hull", state)
	}
	if len(restored.Drops()) != 2 || len(restored.Cargo()) != 2 {
		t.Fatalf("restored cargo = %d dropped/%d held, want 2/2", len(restored.Drops()), len(restored.Cargo()))
	}
	if _, err := restored.Tick(); !errors.Is(err, impl.ErrCapsized) {
		t.Fatalf("tick after restore error = %v, want ErrCapsized", err)
	}
	if len(restored.Drops()) != 2 {
		t.Fatalf("drops after restore tick = %d, want no repeat scatter", len(restored.Drops()))
	}
	if _, err := restored.Right(5); err != nil {
		t.Fatalf("Right after restore failed: %v", err)
	}
	if restored.State().Phase != impl.PhaseSailing {
		t.Fatalf("phase after restored righting = %v, want sailing", restored.State().Phase)
	}
}

func TestSailRestoreRejectsMalformedSnapshot(t *testing.T) {
	v := mustSail(t, sailCfg)
	mustCastOff(t, v)
	if err := v.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := v.Restore([]byte("{not-a-sail-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if v.State().Phase != impl.PhaseSailing {
		t.Fatalf("phase after bad restore = %v, want sailing", v.State().Phase)
	}
}

func capsizedVessel(t *testing.T) *impl.SailWindHeel {
	t.Helper()
	v := mustSail(t, sailCfg)
	if err := v.LoadCargo([]string{"grain", "rope", "barrel", "sail"}); err != nil {
		t.Fatalf("LoadCargo failed: %v", err)
	}
	if _, err := v.SetHeading(90); err != nil {
		t.Fatalf("SetHeading failed: %v", err)
	}
	if _, err := v.SetSheet(100); err != nil {
		t.Fatalf("SetSheet failed: %v", err)
	}
	mustCastOff(t, v)
	sampleAtCurrentFrame(t, v, 0, 50)
	report := mustSailTick(t, v)
	if !report.Capsized {
		t.Fatalf("setup did not capsize the vessel: %+v", report)
	}
	return v
}
