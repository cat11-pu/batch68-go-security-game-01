package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-game-dev-13"
)

var lockCfg = impl.LockConfig{
	MaxCandidates:        4,
	SwitchMargin:         15,
	GraceFrames:          3,
	SwitchCooldownFrames: 5,
	MaxAngleDegrees:      60,
	DistanceWeight:       1,
	AngleWeight:          2,
	ThreatWeight:         10,
	VisibleBonus:         5,
	MaxScreenDistance:    100,
}

func mustNewLock(t *testing.T, cfg impl.LockConfig) *impl.SoftLockTargeting {
	t.Helper()
	lock, err := impl.NewSoftLockTargeting(cfg)
	if err != nil {
		t.Fatalf("NewSoftLockTargeting: %v", err)
	}
	return lock
}

func mustEvaluate(t *testing.T, lock *impl.SoftLockTargeting, snap impl.WorldSnapshot) impl.LockState {
	t.Helper()
	state, err := lock.Evaluate(snap)
	if err != nil {
		t.Fatalf("Evaluate(frame %d): %v", snap.Frame, err)
	}
	return state
}

func candidate(id string, x, y, angle, threat int, visible bool) impl.Candidate {
	return impl.Candidate{
		ID:           id,
		ScreenX:      x,
		ScreenY:      y,
		AngleDegrees: angle,
		Threat:       threat,
		Visible:      visible,
		Alive:        true,
	}
}

func TestNewLockStartsUnlocked(t *testing.T) {
	lock := mustNewLock(t, lockCfg)
	if got := lock.Config(); got.SwitchMargin != 15 || got.GraceFrames != 3 || got.MaxCandidates != 4 {
		t.Fatalf("Config() = %+v, want the configured bounds", got)
	}
	state := lock.State()
	if state.Locked || state.GraceRemaining != 0 || state.CooldownRemaining != 0 {
		t.Fatalf("initial state = %+v, want unlocked with empty windows", state)
	}
	if state.DamageModified {
		t.Fatalf("DamageModified = true, want the lock to leave damage untouched")
	}
	if _, ok := lock.Target(); ok {
		t.Fatalf("Target() ok = true, want no target")
	}
}

func TestInvalidLockConfigRejected(t *testing.T) {
	bad := lockCfg
	bad.SwitchMargin = 0
	if _, err := impl.NewSoftLockTargeting(bad); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero margin error = %v, want ErrInvalidConfig", err)
	}
	bad = lockCfg
	bad.GraceFrames = 0
	if _, err := impl.NewSoftLockTargeting(bad); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero grace error = %v, want ErrInvalidConfig", err)
	}
}

func TestEvaluateRejectsFrameRegression(t *testing.T) {
	lock := mustNewLock(t, lockCfg)
	snap := impl.WorldSnapshot{Frame: 1, Candidates: []impl.Candidate{candidate("a", 0, 0, 0, 5, true)}}
	mustEvaluate(t, lock, snap)
	if _, err := lock.Evaluate(snap); !errors.Is(err, impl.ErrFrameRegression) {
		t.Fatalf("repeated frame error = %v, want ErrFrameRegression", err)
	}
}

func TestLocksHighestScoringCandidate(t *testing.T) {
	lock := mustNewLock(t, lockCfg)
	state := mustEvaluate(t, lock, impl.WorldSnapshot{
		Frame: 1,
		Candidates: []impl.Candidate{
			candidate("near", 0, 0, 0, 5, true),
			candidate("far", 50, 0, 10, 3, true),
		},
	})
	if !state.Locked || state.TargetID != "near" {
		t.Fatalf("state = %+v, want a lock on near", state)
	}
	target, ok := lock.Target()
	if !ok || target.ID != "near" || target.Score <= 0 {
		t.Fatalf("target = %+v ok=%v, want a positive score on near", target, ok)
	}
}

func TestSwitchMarginPreventsBoundaryFlip(t *testing.T) {
	lock := mustNewLock(t, lockCfg)
	mustEvaluate(t, lock, impl.WorldSnapshot{
		Frame:      1,
		Candidates: []impl.Candidate{candidate("a", 0, 0, 0, 5, true)},
	})
	closeState := mustEvaluate(t, lock, impl.WorldSnapshot{
		Frame: 2,
		Candidates: []impl.Candidate{
			candidate("a", 0, 0, 0, 5, true),
			candidate("b", 0, 0, 0, 6, true),
		},
	})
	if closeState.TargetID != "a" {
		t.Fatalf("target with a 10 point lead = %q, want a because the margin is 15", closeState.TargetID)
	}
	farState := mustEvaluate(t, lock, impl.WorldSnapshot{
		Frame: 3,
		Candidates: []impl.Candidate{
			candidate("a", 0, 0, 0, 5, true),
			candidate("c", 0, 0, 0, 9, true),
		},
	})
	if farState.TargetID != "c" {
		t.Fatalf("target with a 20 point lead = %q, want c to pass the margin", farState.TargetID)
	}
}

func TestLockOnlyTouchesAimAndCamera(t *testing.T) {
	lock := mustNewLock(t, lockCfg)
	state := mustEvaluate(t, lock, impl.WorldSnapshot{
		Frame:      1,
		Candidates: []impl.Candidate{candidate("a", 0, 0, 0, 5, true)},
	})
	if !state.Locked || !state.AimAssist || !state.CameraFollow {
		t.Fatalf("state = %+v, want aim assist and camera follow on a locked target", state)
	}
	if state.DamageModified {
		t.Fatalf("DamageModified = true, want damage adjudication unchanged")
	}
}

func TestOcclusionGraceKeepsLockThenExpires(t *testing.T) {
	lock := mustNewLock(t, lockCfg)
	mustEvaluate(t, lock, impl.WorldSnapshot{
		Frame:      1,
		Candidates: []impl.Candidate{candidate("a", 0, 0, 0, 5, true)},
	})
	hidden := impl.WorldSnapshot{
		Frame:      2,
		Candidates: []impl.Candidate{candidate("a", 0, 0, 0, 5, false)},
	}
	state := mustEvaluate(t, lock, hidden)
	if !state.Locked || state.GraceRemaining != 3 {
		t.Fatalf("first hidden frame = %+v, want the lock kept with a full grace", state)
	}
	for frame := 3; frame <= 5; frame++ {
		hidden.Frame = frame
		state = mustEvaluate(t, lock, hidden)
	}
	if state.Locked || state.GraceRemaining != 0 {
		t.Fatalf("state after grace expiry = %+v, want unlocked", state)
	}
}

func TestReappearingTargetResetsGrace(t *testing.T) {
	lock := mustNewLock(t, lockCfg)
	mustEvaluate(t, lock, impl.WorldSnapshot{
		Frame:      1,
		Candidates: []impl.Candidate{candidate("a", 0, 0, 0, 5, true)},
	})
	mustEvaluate(t, lock, impl.WorldSnapshot{
		Frame:      2,
		Candidates: []impl.Candidate{candidate("a", 0, 0, 0, 5, false)},
	})
	state := mustEvaluate(t, lock, impl.WorldSnapshot{
		Frame:      3,
		Candidates: []impl.Candidate{candidate("a", 7, 0, 0, 5, true)},
	})
	if !state.Locked || state.GraceRemaining != 0 {
		t.Fatalf("state after reappearing = %+v, want the grace cleared", state)
	}
	target, ok := lock.Target()
	if !ok || target.LastVisibleX != 7 {
		t.Fatalf("target = %+v ok=%v, want the last visible position 7", target, ok)
	}
}

func TestDeadTargetUnlocksImmediately(t *testing.T) {
	lock := mustNewLock(t, lockCfg)
	mustEvaluate(t, lock, impl.WorldSnapshot{
		Frame:      1,
		Candidates: []impl.Candidate{candidate("a", 0, 0, 0, 5, true)},
	})
	dead := candidate("a", 0, 0, 0, 5, true)
	dead.Alive = false
	state := mustEvaluate(t, lock, impl.WorldSnapshot{Frame: 2, Candidates: []impl.Candidate{dead}})
	if state.Locked || state.TargetID != "" || state.GraceRemaining != 0 {
		t.Fatalf("state after target death = %+v, want an immediate unlock without grace", state)
	}
}

func TestManualSwitchSetsCooldownAndRejectsDuringIt(t *testing.T) {
	lock := mustNewLock(t, lockCfg)
	mustEvaluate(t, lock, impl.WorldSnapshot{
		Frame: 1,
		Candidates: []impl.Candidate{
			candidate("a", 0, 0, 0, 5, true),
			candidate("b", 0, 0, 90, 9, true),
		},
	})
	result, err := lock.ManualSwitch(impl.ManualSwitchRequest{Frame: 1, DirectionDegrees: 90, SectorWidthDegrees: 60})
	if err != nil {
		t.Fatalf("ManualSwitch: %v", err)
	}
	if !result.Switched || result.TargetID != "b" || result.CooldownRemaining != 5 {
		t.Fatalf("manual switch = %+v, want b locked with a 5 frame cooldown", result)
	}
	if _, err := lock.ManualSwitch(impl.ManualSwitchRequest{Frame: 1, DirectionDegrees: 90, SectorWidthDegrees: 60}); !errors.Is(err, impl.ErrSwitchCoolingDown) {
		t.Fatalf("second manual switch error = %v, want ErrSwitchCoolingDown", err)
	}
}

func TestManualSwitchPicksBestInsideSector(t *testing.T) {
	lock := mustNewLock(t, lockCfg)
	mustEvaluate(t, lock, impl.WorldSnapshot{
		Frame: 1,
		Candidates: []impl.Candidate{
			candidate("a", 0, 0, 0, 5, true),
			candidate("b", 0, 0, 90, 6, true),
			candidate("c", 0, 0, 100, 8, true),
			candidate("d", 0, 0, 200, 20, true),
		},
	})
	result, err := lock.ManualSwitch(impl.ManualSwitchRequest{Frame: 1, DirectionDegrees: 95, SectorWidthDegrees: 40})
	if err != nil {
		t.Fatalf("ManualSwitch: %v", err)
	}
	if !result.Switched || result.TargetID != "c" {
		t.Fatalf("manual switch = %+v, want c as the best candidate inside the sector", result)
	}
}

func TestFailedManualSwitchKeepsCooldownFree(t *testing.T) {
	lock := mustNewLock(t, lockCfg)
	mustEvaluate(t, lock, impl.WorldSnapshot{
		Frame:      1,
		Candidates: []impl.Candidate{candidate("a", 0, 0, 0, 5, true)},
	})
	result, err := lock.ManualSwitch(impl.ManualSwitchRequest{Frame: 1, DirectionDegrees: 180, SectorWidthDegrees: 10})
	if err != nil {
		t.Fatalf("ManualSwitch: %v", err)
	}
	if result.Switched || result.CooldownRemaining != 0 {
		t.Fatalf("failed manual switch = %+v, want no switch and no cooldown", result)
	}
	if lock.State().CooldownRemaining != 0 {
		t.Fatalf("cooldown after failure = %d, want 0", lock.State().CooldownRemaining)
	}
}

func TestCandidateCapTruncatesByScore(t *testing.T) {
	lock := mustNewLock(t, lockCfg)
	mustEvaluate(t, lock, impl.WorldSnapshot{
		Frame: 1,
		Candidates: []impl.Candidate{
			candidate("a", 0, 0, 0, 1, true),
			candidate("b", 0, 0, 0, 2, true),
			candidate("c", 0, 0, 0, 3, true),
			candidate("d", 0, 0, 0, 4, true),
			candidate("e", 0, 0, 0, 5, true),
			candidate("f", 0, 0, 0, 6, true),
		},
	})
	scores := lock.Scores()
	if len(scores) != 4 {
		t.Fatalf("score count = %d, want the configured cap 4", len(scores))
	}
	if scores[0].ID != "f" || scores[0].Rank != 1 {
		t.Fatalf("first score = %+v, want f ranked first", scores[0])
	}
}

func TestCooldownDecrementsPerFrame(t *testing.T) {
	lock := mustNewLock(t, lockCfg)
	snap := impl.WorldSnapshot{
		Frame: 1,
		Candidates: []impl.Candidate{
			candidate("a", 0, 0, 0, 5, true),
			candidate("b", 0, 0, 90, 9, true),
		},
	}
	mustEvaluate(t, lock, snap)
	if _, err := lock.ManualSwitch(impl.ManualSwitchRequest{Frame: 1, DirectionDegrees: 90, SectorWidthDegrees: 60}); err != nil {
		t.Fatalf("ManualSwitch: %v", err)
	}
	for frame := 2; frame <= 6; frame++ {
		state := mustEvaluate(t, lock, impl.WorldSnapshot{Frame: frame, Candidates: snap.Candidates})
		want := 6 - frame
		if state.CooldownRemaining != want {
			t.Fatalf("cooldown at frame %d = %d, want %d", frame, state.CooldownRemaining, want)
		}
	}
	if _, err := lock.ManualSwitch(impl.ManualSwitchRequest{Frame: 6, DirectionDegrees: 0, SectorWidthDegrees: 60}); err != nil {
		t.Fatalf("ManualSwitch after cooldown: %v", err)
	}
}

func TestSnapshotRestoreKeepsGrace(t *testing.T) {
	lock := mustNewLock(t, lockCfg)
	mustEvaluate(t, lock, impl.WorldSnapshot{
		Frame:      1,
		Candidates: []impl.Candidate{candidate("a", 0, 0, 0, 5, true)},
	})
	mustEvaluate(t, lock, impl.WorldSnapshot{
		Frame:      2,
		Candidates: []impl.Candidate{candidate("a", 0, 0, 0, 5, false)},
	})
	data, err := lock.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for frame := 3; frame <= 5; frame++ {
		mustEvaluate(t, lock, impl.WorldSnapshot{Frame: frame, Candidates: []impl.Candidate{candidate("a", 0, 0, 0, 5, false)}})
	}
	if lock.State().Locked {
		t.Fatalf("lock still held after grace expiry, want unlocked before restore")
	}
	if err := lock.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	state := lock.State()
	if !state.Locked || state.TargetID != "a" || state.GraceRemaining != 3 {
		t.Fatalf("restored state = %+v, want the lock with the saved grace of 3", state)
	}
	if err := lock.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(nil) error = %v, want ErrBadSnapshot", err)
	}
}
