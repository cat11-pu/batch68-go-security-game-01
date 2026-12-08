package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-game-dev-06"
)

var glideCfg = impl.GlideConfig{
	LiftCurve: []impl.LiftPoint{
		{Angle: 0, Coef: 600},
		{Angle: 6, Coef: 1300},
		{Angle: 12, Coef: 1600},
		{Angle: 20, Coef: 900},
	},
	StallAngle:           18,
	LiftScale:            80,
	Gravity:              40,
	MaxLiftPerFrame:      90,
	MaxClimbSpeed:        60,
	TerminalFall:         200,
	MaxStamina:           600,
	StaminaDrainPerFrame: 15,
	RedeployCooldown:     8,
	HardLandingSpeed:     150,
	HardLandingDamage:    20,
	MaxThermalLift:       40,
}

func mustGlide(t *testing.T, cfg impl.GlideConfig) *impl.GlideLiftWarden {
	t.Helper()
	w, err := impl.NewGlideLiftWarden(cfg)
	if err != nil {
		t.Fatalf("NewGlideLiftWarden failed: %v", err)
	}
	if w == nil {
		t.Fatal("NewGlideLiftWarden returned nil")
	}
	return w
}

func mustLaunch(t *testing.T, w *impl.GlideLiftWarden, altitude, vertical, heading int) impl.GlideState {
	t.Helper()
	state, err := w.Launch(impl.LaunchRequest{Altitude: altitude, VerticalSpeed: vertical, Heading: heading})
	if err != nil {
		t.Fatalf("Launch(%d, %d, %d) failed: %v", altitude, vertical, heading, err)
	}
	return state
}

func mustDeploy(t *testing.T, w *impl.GlideLiftWarden) impl.GlideState {
	t.Helper()
	state, err := w.Deploy()
	if err != nil {
		t.Fatalf("Deploy failed: %v", err)
	}
	return state
}

func mustGlideTick(t *testing.T, w *impl.GlideLiftWarden, angle, clearance int) impl.GlideReport {
	t.Helper()
	report, err := w.Tick(impl.GlideTick{Angle: angle, Clearance: clearance})
	if err != nil {
		t.Fatalf("Tick(angle=%d, clearance=%d) failed: %v", angle, clearance, err)
	}
	return report
}

func TestGlideInitialConfigAndState(t *testing.T) {
	w := mustGlide(t, glideCfg)
	cfg := w.Config()
	if cfg.StallAngle != 18 || cfg.MaxStamina != 600 || cfg.RedeployCooldown != 8 || len(cfg.LiftCurve) != 4 {
		t.Fatalf("Config() = %+v, want the configured curve and bounds", cfg)
	}
	state := w.State()
	if state.Phase != impl.PhaseGrounded || state.Stamina != 600 || state.Cooldown != 0 {
		t.Fatalf("initial state = %+v, want grounded with full stamina and no cooldown", state)
	}
	if state.Altitude != 0 || state.Thermals != 0 || state.Deployed {
		t.Fatalf("initial altitude/thermals/deployed = %d/%d/%v, want 0/0/false",
			state.Altitude, state.Thermals, state.Deployed)
	}
}

func TestGlideLaunchValidatesRequestAndRejectsSecondLaunch(t *testing.T) {
	w := mustGlide(t, glideCfg)
	if _, err := w.Launch(impl.LaunchRequest{Altitude: 0, Heading: 0}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero altitude launch error = %v, want ErrInvalidRequest", err)
	}
	if _, err := w.Launch(impl.LaunchRequest{Altitude: 100, Heading: 400}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("bad heading launch error = %v, want ErrInvalidRequest", err)
	}
	state := mustLaunch(t, w, 100, 5, 90)
	if state.Phase != impl.PhaseAirborne || state.Altitude != 100 || state.VerticalSpeed != 5 {
		t.Fatalf("launch state = %+v, want airborne at 100 with vertical 5", state)
	}
	if _, err := w.Launch(impl.LaunchRequest{Altitude: 200, Heading: 0}); !errors.Is(err, impl.ErrAlreadyAirborne) {
		t.Fatalf("second launch error = %v, want ErrAlreadyAirborne", err)
	}
}

func TestGlideDeployRequiresAirborneAndIsNotRepeatable(t *testing.T) {
	w := mustGlide(t, glideCfg)
	if _, err := w.Deploy(); !errors.Is(err, impl.ErrNotAirborne) {
		t.Fatalf("grounded deploy error = %v, want ErrNotAirborne", err)
	}
	mustLaunch(t, w, 200, 0, 0)
	state := mustDeploy(t, w)
	if state.Phase != impl.PhaseGliding || !state.Deployed {
		t.Fatalf("deploy state = %+v, want gliding and deployed", state)
	}
	if _, err := w.Deploy(); !errors.Is(err, impl.ErrAlreadyAirborne) {
		t.Fatalf("repeat deploy error = %v, want ErrAlreadyAirborne", err)
	}
	if _, err := w.Fold(); err != nil {
		t.Fatalf("Fold after deploy failed: %v", err)
	}
	if _, err := w.Fold(); !errors.Is(err, impl.ErrNotGliding) {
		t.Fatalf("second fold error = %v, want ErrNotGliding", err)
	}
}

func TestGlideLiftCurveInterpolatesWithinSegment(t *testing.T) {
	w := mustGlide(t, glideCfg)
	mustLaunch(t, w, 200, 0, 90)
	mustDeploy(t, w)
	report := mustGlideTick(t, w, 3, 500)
	if report.LiftCoef != 950 || report.Lift != 76 || report.VerticalSpeed != 36 {
		t.Fatalf("angle 3 report = %+v, want coefficient 950, lift 76 and vertical 36", report)
	}
	if report.Stamina != 585 {
		t.Fatalf("stamina after first glide frame = %d, want 585", report.Stamina)
	}
	if report.Phase != impl.PhaseGliding || report.Stalled {
		t.Fatalf("phase after in-range angle = %v stalled=%v, want gliding", report.Phase, report.Stalled)
	}
}

func TestGlideStallDropsLiftAndMarksPhase(t *testing.T) {
	w := mustGlide(t, glideCfg)
	mustLaunch(t, w, 300, 0, 0)
	mustDeploy(t, w)
	report := mustGlideTick(t, w, 20, 500)
	if report.LiftCoef != 225 || report.Lift != 18 {
		t.Fatalf("stalled report = %+v, want coefficient 225 and lift 18", report)
	}
	if report.VerticalSpeed != -22 || !report.Stalled || report.Phase != impl.PhaseStalled {
		t.Fatalf("stalled vertical/phase = %d/%v, want -22 and stalled", report.VerticalSpeed, report.Phase)
	}
	recovered := mustGlideTick(t, w, 6, 500)
	if recovered.Phase != impl.PhaseGliding || recovered.Stalled {
		t.Fatalf("recovery report = %+v, want gliding after angle returns below the stall angle", recovered)
	}
}

func TestGlideStaminaDrainsEveryGlidingFrame(t *testing.T) {
	w := mustGlide(t, glideCfg)
	mustLaunch(t, w, 400, 0, 0)
	mustDeploy(t, w)
	for i, want := range []int{585, 570, 555} {
		report := mustGlideTick(t, w, 0, 500)
		if report.Stamina != want {
			t.Fatalf("frame %d stamina = %d, want %d", i+1, report.Stamina, want)
		}
	}
}

func TestGlideStaminaExhaustionForcesFoldAndBlocksDeploy(t *testing.T) {
	cfg := glideCfg
	cfg.MaxStamina = 30
	cfg.StaminaDrainPerFrame = 10
	w := mustGlide(t, cfg)
	mustLaunch(t, w, 300, 0, 0)
	mustDeploy(t, w)
	mustGlideTick(t, w, 0, 500)
	mustGlideTick(t, w, 0, 500)
	report := mustGlideTick(t, w, 0, 500)
	if !report.ForcedFold || report.Phase != impl.PhaseFalling {
		t.Fatalf("exhaustion report = %+v, want a forced fold into falling", report)
	}
	if report.Lift != 0 || report.Stamina != 0 {
		t.Fatalf("exhaustion lift/stamina = %d/%d, want no lift and zero stamina", report.Lift, report.Stamina)
	}
	if _, err := w.Deploy(); !errors.Is(err, impl.ErrExhausted) {
		t.Fatalf("deploy after exhaustion error = %v, want ErrExhausted", err)
	}
}

func TestGlideFoldStartsCooldownAndTickExpiresIt(t *testing.T) {
	w := mustGlide(t, glideCfg)
	mustLaunch(t, w, 300, 0, 0)
	mustDeploy(t, w)
	state, err := w.Fold()
	if err != nil {
		t.Fatalf("Fold failed: %v", err)
	}
	if state.Phase != impl.PhaseFalling || state.Cooldown != 8 {
		t.Fatalf("fold state = %+v, want falling with cooldown 8", state)
	}
	if _, err := w.Deploy(); !errors.Is(err, impl.ErrCooldown) {
		t.Fatalf("deploy during cooldown error = %v, want ErrCooldown", err)
	}
	for i := 0; i < 8; i++ {
		mustGlideTick(t, w, 0, 500)
	}
	if w.State().Cooldown != 0 {
		t.Fatalf("cooldown after 8 falling frames = %d, want 0", w.State().Cooldown)
	}
	state = mustDeploy(t, w)
	if state.Phase != impl.PhaseGliding || state.Stamina != 600 {
		t.Fatalf("deploy after cooldown = %+v, want gliding with untouched stamina", state)
	}
}

func TestGlideThermalLiftFallsOffWithAltitude(t *testing.T) {
	w := mustGlide(t, glideCfg)
	mustLaunch(t, w, 50, 0, 0)
	mustDeploy(t, w)
	if err := w.RegisterThermal(impl.ThermalZone{ID: "ridge", Gain: 30, Floor: 0, Ceiling: 100}); err != nil {
		t.Fatalf("RegisterThermal failed: %v", err)
	}
	report := mustGlideTick(t, w, 0, 500)
	if report.ThermalLift != 15 {
		t.Fatalf("thermal lift at half height = %d, want 15", report.ThermalLift)
	}
	if report.VerticalSpeed != 23 {
		t.Fatalf("vertical with thermal = %d, want 23", report.VerticalSpeed)
	}
}

func TestGlideThermalColumnsAreSummedUnderCap(t *testing.T) {
	w := mustGlide(t, glideCfg)
	mustLaunch(t, w, 10, 0, 0)
	mustDeploy(t, w)
	if err := w.RegisterThermal(impl.ThermalZone{ID: "a", Gain: 30, Floor: 0, Ceiling: 100}); err != nil {
		t.Fatalf("RegisterThermal a failed: %v", err)
	}
	if err := w.RegisterThermal(impl.ThermalZone{ID: "b", Gain: 40, Floor: 0, Ceiling: 100}); err != nil {
		t.Fatalf("RegisterThermal b failed: %v", err)
	}
	report := mustGlideTick(t, w, 0, 500)
	if report.ThermalLift != 40 {
		t.Fatalf("summed thermal lift = %d, want the configured cap 40", report.ThermalLift)
	}
	if report.VerticalSpeed != 48 {
		t.Fatalf("vertical with capped thermal = %d, want 48", report.VerticalSpeed)
	}
	if err := w.ClearThermals(); err != nil {
		t.Fatalf("ClearThermals failed: %v", err)
	}
	if w.State().Thermals != 0 {
		t.Fatalf("thermal count after clear = %d, want 0", w.State().Thermals)
	}
}

func TestGlideClimbSpeedIsCappedAcrossFrames(t *testing.T) {
	w := mustGlide(t, glideCfg)
	mustLaunch(t, w, 300, 0, 0)
	mustDeploy(t, w)
	first := mustGlideTick(t, w, 12, 500)
	if first.VerticalSpeed != 50 {
		t.Fatalf("first climb = %d, want 50", first.VerticalSpeed)
	}
	second := mustGlideTick(t, w, 12, 500)
	if second.VerticalSpeed != 60 {
		t.Fatalf("second climb = %d, want the 60 cap", second.VerticalSpeed)
	}
	third := mustGlideTick(t, w, 12, 500)
	if third.VerticalSpeed != 60 {
		t.Fatalf("third climb = %d, want the climb cap held", third.VerticalSpeed)
	}
}

func TestGlideHeadingChangesOnlyOrientation(t *testing.T) {
	w := mustGlide(t, glideCfg)
	mustLaunch(t, w, 100, 0, 10)
	mustDeploy(t, w)
	state, err := w.SetHeading(270)
	if err != nil {
		t.Fatalf("SetHeading failed: %v", err)
	}
	if state.Heading != 270 || state.VerticalSpeed != 0 || state.Altitude != 100 {
		t.Fatalf("heading state = %+v, want heading 270 and unchanged motion", state)
	}
	if _, err := w.SetHeading(-1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative heading error = %v, want ErrInvalidRequest", err)
	}
	if _, err := w.SetHeading(360); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("heading 360 error = %v, want ErrInvalidRequest", err)
	}
}

func TestGlideHardLandingDamagesAndEndsSession(t *testing.T) {
	w := mustGlide(t, glideCfg)
	mustLaunch(t, w, 20, -200, 0)
	mustDeploy(t, w)
	report := mustGlideTick(t, w, 0, 0)
	if !report.Landed || !report.Landing.Hard {
		t.Fatalf("landing report = %+v, want a hard landing", report)
	}
	if report.Landing.Damage != 20 || report.Landing.Speed != -192 {
		t.Fatalf("landing damage/speed = %d/%d, want 20/-192", report.Landing.Damage, report.Landing.Speed)
	}
	if report.Phase != impl.PhaseGrounded || report.Cooldown != 0 {
		t.Fatalf("post-landing phase/cooldown = %v/%d, want grounded with cleared cooldown", report.Phase, report.Cooldown)
	}
	if report.Stamina != 585 {
		t.Fatalf("post-landing stamina = %d, want 585 retained", report.Stamina)
	}
	if w.Stats().HealthLost != 20 || w.Stats().HardLandings != 1 {
		t.Fatalf("stats = %+v, want one hard landing with 20 health lost", w.Stats())
	}

	soft := mustGlide(t, glideCfg)
	mustLaunch(t, soft, 10, -20, 0)
	mustDeploy(t, soft)
	softReport := mustGlideTick(t, soft, 0, 0)
	if !softReport.Landed || softReport.Landing.Hard || softReport.Landing.Damage != 0 {
		t.Fatalf("soft landing report = %+v, want an undamaged landing", softReport)
	}
	if softReport.Landing.Speed != -12 || softReport.Phase != impl.PhaseGrounded {
		t.Fatalf("soft landing speed/phase = %d/%v, want -12 and grounded", softReport.Landing.Speed, softReport.Phase)
	}
}

func TestGlideSnapshotRestoreKeepsStaminaAndMotion(t *testing.T) {
	w := mustGlide(t, glideCfg)
	mustLaunch(t, w, 400, 0, 90)
	mustDeploy(t, w)
	mustGlideTick(t, w, 6, 500)
	mustGlideTick(t, w, 6, 500)
	data, err := w.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want data", len(data), err)
	}
	restored := mustGlide(t, glideCfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state := restored.State()
	if state.Frame != 2 || state.Stamina != 570 || state.VerticalSpeed != 60 {
		t.Fatalf("restored state = %+v, want frame 2, stamina 570 and vertical 60", state)
	}
	if state.Phase != impl.PhaseGliding || state.Altitude != 510 {
		t.Fatalf("restored phase/altitude = %v/%d, want gliding at 510", state.Phase, state.Altitude)
	}
	next := mustGlideTick(t, restored, 6, 500)
	if next.Stamina != 555 || next.VerticalSpeed != 60 {
		t.Fatalf("post-restore frame = %+v, want stamina 555 and the same climb", next)
	}
}

func TestGlideRestoreRejectsMalformedSnapshot(t *testing.T) {
	w := mustGlide(t, glideCfg)
	mustLaunch(t, w, 300, 0, 0)
	mustDeploy(t, w)
	mustGlideTick(t, w, 0, 500)
	if err := w.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := w.Restore([]byte("{not-a-glide-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	state := w.State()
	if state.Frame != 1 || state.Stamina != 585 || state.Phase != impl.PhaseGliding {
		t.Fatalf("state after bad restore = %+v, want frame 1, stamina 585, gliding", state)
	}
}
