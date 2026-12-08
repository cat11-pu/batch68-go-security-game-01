package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-game-dev-19"
)

var scopeCfg = impl.ScopeConfig{
	MaxZeroDistance:      800,
	ZeroStep:             100,
	MaxWindageClicks:     5,
	ClickValueMM:         10,
	StabilityFrames:      10,
	MaxBreathSwayMM:      40,
	MaxShots:             4,
	BallisticCoefficient: 500,
	DropFactorMM:         2,
	HitRadiusMM:          20,
}

func newScope(cfg impl.ScopeConfig) *impl.ScopeZeroWindage {
	return impl.NewScopeZeroWindage(cfg)
}

func mustAim(t *testing.T, s *impl.ScopeZeroWindage) {
	t.Helper()
	if err := s.Aim(); err != nil {
		t.Fatalf("Aim failed: %v", err)
	}
}

func mustAdvanceScope(t *testing.T, s *impl.ScopeZeroWindage, frame int) {
	t.Helper()
	if err := s.AdvanceFrame(frame); err != nil {
		t.Fatalf("AdvanceFrame(%d) failed: %v", frame, err)
	}
}

func mustFireScope(t *testing.T, s *impl.ScopeZeroWindage, id string, frame, distance, wind int) impl.ShotResult {
	t.Helper()
	result, err := s.Fire(impl.ShotRequest{ShotID: id, Frame: frame, TargetDistance: distance, CrossWind: wind})
	if err != nil {
		t.Fatalf("Fire(%q, %d, %d, %d) failed: %v", id, frame, distance, wind, err)
	}
	return result
}

func TestNewScopeInitialState(t *testing.T) {
	s := newScope(scopeCfg)
	if got := s.Config(); got.StabilityFrames != 10 || got.MaxWindageClicks != 5 || got.BallisticCoefficient != 500 {
		t.Fatalf("Config() = %+v, want the configured bounds", got)
	}
	if s.ZeroDistance() != 100 || s.WindageClicks() != 0 {
		t.Fatalf("initial zero/windage = %d/%d, want 100/0", s.ZeroDistance(), s.WindageClicks())
	}
	if s.Frame() != 0 || s.Stability() != 0 || s.Aimed() {
		t.Fatalf("initial frame/stability/aimed = %d/%d/%v, want 0/0/false", s.Frame(), s.Stability(), s.Aimed())
	}
	if _, ok := s.LastShot(); ok {
		t.Fatalf("LastShot on a fresh scope reported a shot")
	}
	if s.PendingShots() != 0 {
		t.Fatalf("PendingShots = %d, want 0", s.PendingShots())
	}
}

func TestAimStowAndReloadResetStability(t *testing.T) {
	s := newScope(scopeCfg)
	mustAim(t, s)
	if !s.Aimed() {
		t.Fatalf("Aimed = false after Aim, want true")
	}
	mustAdvanceScope(t, s, 4)
	if s.Stability() != 4 {
		t.Fatalf("stability = %d, want 4", s.Stability())
	}
	if err := s.Reload(); err != nil {
		t.Fatalf("Reload failed: %v", err)
	}
	if s.Stability() != 0 {
		t.Fatalf("stability after reload = %d, want 0", s.Stability())
	}
	mustAdvanceScope(t, s, 8)
	if s.Stability() != 4 {
		t.Fatalf("stability after four more frames = %d, want 4", s.Stability())
	}
	if err := s.Stow(); err != nil {
		t.Fatalf("Stow failed: %v", err)
	}
	if s.Aimed() || s.Stability() != 0 {
		t.Fatalf("after stow aimed/stability = %v/%d, want false/0", s.Aimed(), s.Stability())
	}
	if err := s.Stow(); !errors.Is(err, impl.ErrNotAimed) {
		t.Fatalf("second stow error = %v, want ErrNotAimed", err)
	}
}

func TestSetZeroValidatesStepAndRange(t *testing.T) {
	s := newScope(scopeCfg)
	cases := []int{0, -100, 900, 250}
	for _, distance := range cases {
		if err := s.SetZero(distance); !errors.Is(err, impl.ErrInvalidZero) {
			t.Fatalf("SetZero(%d) error = %v, want ErrInvalidZero", distance, err)
		}
	}
	if s.ZeroDistance() != 100 {
		t.Fatalf("zero after rejected changes = %d, want 100", s.ZeroDistance())
	}
	if err := s.SetZero(300); err != nil {
		t.Fatalf("SetZero(300) failed: %v", err)
	}
	if s.ZeroDistance() != 300 {
		t.Fatalf("zero = %d, want 300", s.ZeroDistance())
	}
}

func TestSetZeroClearsStability(t *testing.T) {
	s := newScope(scopeCfg)
	mustAim(t, s)
	mustAdvanceScope(t, s, 6)
	if s.Stability() != 6 {
		t.Fatalf("stability before zeroing = %d, want 6", s.Stability())
	}
	if err := s.SetZero(200); err != nil {
		t.Fatalf("SetZero(200) failed: %v", err)
	}
	if s.Stability() != 0 {
		t.Fatalf("stability after zeroing = %d, want 0", s.Stability())
	}
	mustAdvanceScope(t, s, 10)
	if s.Stability() != 4 {
		t.Fatalf("stability after four frames = %d, want 4", s.Stability())
	}
}

func TestAdjustWindageClampsAtScale(t *testing.T) {
	s := newScope(scopeCfg)
	mustAim(t, s)
	if got, err := s.AdjustWindage(3); err != nil || got != 3 {
		t.Fatalf("AdjustWindage(3) = %d/%v, want 3/nil", got, err)
	}
	mustAdvanceScope(t, s, 5)
	if got, err := s.AdjustWindage(5); err != nil || got != 5 {
		t.Fatalf("AdjustWindage(5) = %d/%v, want the clamp at 5", got, err)
	}
	if s.Stability() != 0 {
		t.Fatalf("stability after a windage change = %d, want 0", s.Stability())
	}
	if got, err := s.AdjustWindage(-9); err != nil || got != -5 {
		t.Fatalf("AdjustWindage(-9) = %d/%v, want the clamp at -5", got, err)
	}
	if stats := s.Stats(); stats.Clamps != 2 {
		t.Fatalf("clamp counter = %d, want 2", stats.Clamps)
	}
}

func TestStableShotAtZeroHits(t *testing.T) {
	s := newScope(scopeCfg)
	mustAim(t, s)
	mustAdvanceScope(t, s, 10)
	result := mustFireScope(t, s, "s1", 10, 100, 0)
	if !result.Snapshot.Stable || result.Snapshot.Stability != 10 {
		t.Fatalf("snapshot = %+v, want ten stable frames", result.Snapshot)
	}
	if result.VerticalMM != 0 || result.HorizontalMM != 0 || !result.Hit {
		t.Fatalf("result = %+v, want a zero deviation hit at the zero distance", result)
	}
	if result.ResolvedFrame != 12 {
		t.Fatalf("resolved frame = %d, want 12 after the two-frame flight", result.ResolvedFrame)
	}
	if stats := s.Stats(); stats.StableShots != 1 || stats.Hits != 1 {
		t.Fatalf("stats = %+v, want one stable shot and one hit", stats)
	}
}

func TestDropGrowsBeyondZero(t *testing.T) {
	s := newScope(scopeCfg)
	mustAim(t, s)
	mustAdvanceScope(t, s, 10)
	result := mustFireScope(t, s, "s1", 10, 300, 0)
	if result.VerticalMM != 160 {
		t.Fatalf("vertical deviation = %d, want 160 mm of residual drop", result.VerticalMM)
	}
	if result.Hit {
		t.Fatalf("300 metre shot with a 100 metre zero was reported as a hit")
	}
	if result.Snapshot.ZeroDistance != 100 || result.Snapshot.TargetDistance != 300 {
		t.Fatalf("snapshot = %+v, want the zero and target frozen at fire time", result.Snapshot)
	}
}

func TestWindDriftUsesFlightTimeAndClicks(t *testing.T) {
	s := newScope(scopeCfg)
	mustAim(t, s)
	mustAdvanceScope(t, s, 10)
	near := mustFireScope(t, s, "s1", 10, 100, 5)
	far := mustFireScope(t, s, "s2", 10, 300, 5)
	if near.HorizontalMM != 100 || far.HorizontalMM != 900 {
		t.Fatalf("drifts = %d/%d, want 100 at 100 m and 900 at 300 m", near.HorizontalMM, far.HorizontalMM)
	}
	if got, err := s.AdjustWindage(3); err != nil || got != 3 {
		t.Fatalf("AdjustWindage(3) = %d/%v, want 3/nil", got, err)
	}
	mustAdvanceScope(t, s, 20)
	compensated := mustFireScope(t, s, "s3", 20, 300, 5)
	if compensated.HorizontalMM != 810 {
		t.Fatalf("compensated drift = %d, want 900 minus the 90 mm click correction", compensated.HorizontalMM)
	}
}

func TestUnstableShotRecordsSway(t *testing.T) {
	s := newScope(scopeCfg)
	mustAim(t, s)
	result := mustFireScope(t, s, "s1", 0, 100, 0)
	if result.Snapshot.Stable || result.Snapshot.Stability != 0 {
		t.Fatalf("snapshot = %+v, want an unstable shot", result.Snapshot)
	}
	if result.Snapshot.SwayMM != 40 || result.HorizontalMM != 40 {
		t.Fatalf("sway/horizontal = %d/%d, want the full 40 mm breath sway", result.Snapshot.SwayMM, result.HorizontalMM)
	}
	if result.Hit {
		t.Fatalf("unstable shot at the zero distance was reported as a hit")
	}
	if stats := s.Stats(); stats.UnstableShots != 1 {
		t.Fatalf("unstable shot counter = %d, want 1", stats.UnstableShots)
	}
}

func TestPostFireAdjustmentsDoNotRewriteResult(t *testing.T) {
	s := newScope(scopeCfg)
	mustAim(t, s)
	mustAdvanceScope(t, s, 10)
	original := mustFireScope(t, s, "s1", 10, 300, 5)
	if err := s.SetZero(300); err != nil {
		t.Fatalf("SetZero(300) failed: %v", err)
	}
	if got, err := s.AdjustWindage(5); err != nil || got != 5 {
		t.Fatalf("AdjustWindage(5) = %d/%v, want 5/nil", got, err)
	}
	mustAdvanceScope(t, s, 20)
	resolved, err := s.Resolve("s1")
	if err != nil {
		t.Fatalf("Resolve(s1) failed: %v", err)
	}
	if resolved.HorizontalMM != original.HorizontalMM || resolved.VerticalMM != original.VerticalMM {
		t.Fatalf("resolved deviations = %d/%d, want the original %d/%d",
			resolved.VerticalMM, resolved.HorizontalMM, original.VerticalMM, original.HorizontalMM)
	}
	if resolved.Snapshot.ZeroDistance != 100 || resolved.Snapshot.WindageClicks != 0 {
		t.Fatalf("resolved snapshot = %+v, want the fire-time zero and windage", resolved.Snapshot)
	}
	second := mustFireScope(t, s, "s2", 20, 300, 5)
	if second.VerticalMM != 0 || second.HorizontalMM != 750 {
		t.Fatalf("second shot = %+v, want the new zero and windage applied", second)
	}
	if _, err := s.Resolve("missing"); !errors.Is(err, impl.ErrShotUnknown) {
		t.Fatalf("unknown resolve error = %v, want ErrShotUnknown", err)
	}
}

func TestDuplicateShotIsRejected(t *testing.T) {
	s := newScope(scopeCfg)
	mustAim(t, s)
	mustFireScope(t, s, "s1", 0, 100, 0)
	if _, err := s.Fire(impl.ShotRequest{ShotID: "s1", Frame: 0, TargetDistance: 100}); !errors.Is(err, impl.ErrDuplicateShot) {
		t.Fatalf("duplicate shot error = %v, want ErrDuplicateShot", err)
	}
	if s.PendingShots() != 1 {
		t.Fatalf("pending shots = %d, want 1", s.PendingShots())
	}
}

func TestShotRecordLimitRejectsNewShots(t *testing.T) {
	cfg := scopeCfg
	cfg.MaxShots = 2
	s := newScope(cfg)
	mustAim(t, s)
	mustFireScope(t, s, "s1", 0, 100, 0)
	mustFireScope(t, s, "s2", 0, 100, 0)
	if _, err := s.Fire(impl.ShotRequest{ShotID: "s3", Frame: 0, TargetDistance: 100}); !errors.Is(err, impl.ErrShotCap) {
		t.Fatalf("shot cap error = %v, want ErrShotCap", err)
	}
	if s.PendingShots() != 2 {
		t.Fatalf("pending shots = %d, want 2", s.PendingShots())
	}
}

func TestFrameRegressionAndAimGuards(t *testing.T) {
	s := newScope(scopeCfg)
	if _, err := s.Fire(impl.ShotRequest{ShotID: "s1", Frame: 0, TargetDistance: 100}); !errors.Is(err, impl.ErrNotAimed) {
		t.Fatalf("fire while lowered error = %v, want ErrNotAimed", err)
	}
	mustAim(t, s)
	mustAdvanceScope(t, s, 5)
	if err := s.AdvanceFrame(4); !errors.Is(err, impl.ErrFrameRegression) {
		t.Fatalf("backward frame error = %v, want ErrFrameRegression", err)
	}
	if _, err := s.Fire(impl.ShotRequest{ShotID: "s1", Frame: 4, TargetDistance: 100}); !errors.Is(err, impl.ErrFrameRegression) {
		t.Fatalf("old fire frame error = %v, want ErrFrameRegression", err)
	}
	if _, err := s.Fire(impl.ShotRequest{ShotID: "s1", Frame: 6, TargetDistance: 100}); !errors.Is(err, impl.ErrFrameRegression) {
		t.Fatalf("future fire frame error = %v, want ErrFrameRegression", err)
	}
	if _, err := s.Fire(impl.ShotRequest{ShotID: "s1", Frame: 5, TargetDistance: 0}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero distance fire error = %v, want ErrInvalidRequest", err)
	}
	if s.Frame() != 5 {
		t.Fatalf("frame after rejected operations = %d, want 5", s.Frame())
	}
}

func TestSnapshotRestoreKeepsAimAndShots(t *testing.T) {
	s := newScope(scopeCfg)
	mustAim(t, s)
	mustAdvanceScope(t, s, 10)
	mustFireScope(t, s, "s1", 10, 300, 5)
	if err := s.SetZero(200); err != nil {
		t.Fatalf("SetZero(200) failed: %v", err)
	}
	if got, err := s.AdjustWindage(3); err != nil || got != 3 {
		t.Fatalf("AdjustWindage(3) = %d/%v, want 3/nil", got, err)
	}
	mustAdvanceScope(t, s, 20)
	data, err := s.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want data", len(data), err)
	}
	restored := newScope(scopeCfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Frame() != 20 || restored.ZeroDistance() != 200 || restored.WindageClicks() != 3 {
		t.Fatalf("restored frame/zero/windage = %d/%d/%d, want 20/200/3",
			restored.Frame(), restored.ZeroDistance(), restored.WindageClicks())
	}
	if !restored.Aimed() || restored.Stability() != 10 || restored.PendingShots() != 1 {
		t.Fatalf("restored aim/stability/shots = %v/%d/%d, want true/10/1",
			restored.Aimed(), restored.Stability(), restored.PendingShots())
	}
	old, err := restored.Resolve("s1")
	if err != nil {
		t.Fatalf("Resolve(s1) after restore failed: %v", err)
	}
	if old.Snapshot.ZeroDistance != 100 || old.HorizontalMM != 900 {
		t.Fatalf("restored historical shot = %+v, want the original zero and drift", old)
	}
	next := mustFireScope(t, restored, "s2", 20, 300, 5)
	if next.VerticalMM != 100 || next.HorizontalMM != 810 {
		t.Fatalf("shot after restore = %+v, want the restored zero and windage applied", next)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	s := newScope(scopeCfg)
	mustAim(t, s)
	mustFireScope(t, s, "s1", 0, 100, 0)
	if err := s.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore([]byte(`{"version":99}`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("wrong version restore error = %v, want ErrBadSnapshot", err)
	}
	if !s.Aimed() || s.PendingShots() != 1 || s.ZeroDistance() != 100 {
		t.Fatalf("state after bad restores = aimed %v, shots %d, zero %d, want true/1/100",
			s.Aimed(), s.PendingShots(), s.ZeroDistance())
	}
}
