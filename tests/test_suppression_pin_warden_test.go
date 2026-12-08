package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-game-dev-20"
)

var suppressCfg = impl.SuppressConfig{
	MaxSuppression:      100,
	NearMissRadius:      500,
	NearMissGain:        10,
	CoverHitGain:        15,
	DirectHitGain:       20,
	DecayPerSecond:      5,
	PinThreshold:        40,
	UnpinThreshold:      20,
	CoverRetainPercent:  40,
	SupportRadius:       800,
	SupportBonusPercent: 25,
	MaxSupportPercent:   50,
	MaxGainPerShot:      30,
	MaxSources:          3,
}

var suppressCovers = []impl.CoverState{
	{ID: "rock", Active: true},
	{ID: "crate", Active: true},
}

func newWarden(cfg impl.SuppressConfig) *impl.SuppressionPinWarden {
	return impl.NewSuppressionPinWarden(cfg, suppressCovers)
}

func directShot(id string, sequence int, cover string) impl.ShotEvent {
	return impl.ShotEvent{ShotID: id, ShooterID: "alpha", Sequence: sequence, CoverID: cover, AngleDeg: 30, DirectHit: true}
}

func nearShot(id string, sequence int, cover string, distance, angle int) impl.ShotEvent {
	return impl.ShotEvent{ShotID: id, ShooterID: "alpha", Sequence: sequence, CoverID: cover, DistanceMM: distance, AngleDeg: angle}
}

func mustEnter(t *testing.T, w *impl.SuppressionPinWarden, cover string) {
	t.Helper()
	if err := w.EnterCover(cover); err != nil {
		t.Fatalf("EnterCover(%q) failed: %v", cover, err)
	}
}

func mustApplyShot(t *testing.T, w *impl.SuppressionPinWarden, event impl.ShotEvent) impl.SuppressionResult {
	t.Helper()
	result, err := w.ApplyShot(event)
	if err != nil {
		t.Fatalf("ApplyShot(%+v) failed: %v", event, err)
	}
	return result
}

func TestNewWardenStartsStable(t *testing.T) {
	w := newWarden(suppressCfg)
	if got := w.Config(); got.PinThreshold != 40 || got.NearMissRadius != 500 || got.MaxSources != 3 {
		t.Fatalf("Config() = %+v, want the configured bounds", got)
	}
	covers := w.Covers()
	if len(covers) != 2 || covers[0].ID != "rock" || covers[1].ID != "crate" {
		t.Fatalf("Covers() = %+v, want rock then crate", covers)
	}
	if w.Suppression() != 0 || w.Pinned() {
		t.Fatalf("initial suppression/pinned = %d/%v, want 0/false", w.Suppression(), w.Pinned())
	}
	if cover, ok := w.CurrentCover(); ok || cover != "" {
		t.Fatalf("CurrentCover = %q/%v, want none", cover, ok)
	}
	if len(w.SourceTotals()) != 0 {
		t.Fatalf("initial source totals = %+v, want empty", w.SourceTotals())
	}
}

func TestDirectHitAddsFixedGain(t *testing.T) {
	w := newWarden(suppressCfg)
	mustEnter(t, w, "rock")
	result := mustApplyShot(t, w, directShot("s1", 1, "rock"))
	if result.Gain != 20 || result.Suppression != 20 || result.Pinned {
		t.Fatalf("result = %+v, want a 20 point gain without pinning", result)
	}
	if totals := w.SourceTotals(); totals["alpha"] != 20 {
		t.Fatalf("source totals = %+v, want 20 credited to alpha", totals)
	}
	if stats := w.Stats(); stats.Shots != 1 || stats.DirectHits != 1 {
		t.Fatalf("stats = %+v, want one direct hit", stats)
	}
}

func TestNearMissOutsideRadiusAddsNothing(t *testing.T) {
	w := newWarden(suppressCfg)
	mustEnter(t, w, "rock")
	result := mustApplyShot(t, w, nearShot("s1", 1, "rock", 600, 90))
	if result.Gain != 0 || result.Suppression != 0 {
		t.Fatalf("result = %+v, want no gain outside the radius", result)
	}
	if stats := w.Stats(); stats.Shots != 1 || stats.NearMisses != 0 {
		t.Fatalf("stats = %+v, want the shot recorded without a near miss", stats)
	}
	if _, err := w.ApplyShot(nearShot("s1", 2, "rock", 100, 90)); !errors.Is(err, impl.ErrDuplicateShot) {
		t.Fatalf("duplicate shot error = %v, want ErrDuplicateShot", err)
	}
}

func TestNearMissProximityScalesGain(t *testing.T) {
	w := newWarden(suppressCfg)
	mustEnter(t, w, "rock")
	near := mustApplyShot(t, w, nearShot("s1", 1, "rock", 100, 90))
	far := mustApplyShot(t, w, nearShot("s2", 2, "rock", 400, 90))
	if near.Gain != 8 || far.Gain != 2 {
		t.Fatalf("gains = %d/%d, want 8 at 100 mm and 2 at 400 mm", near.Gain, far.Gain)
	}
	if w.Suppression() != 10 {
		t.Fatalf("suppression = %d, want 10", w.Suppression())
	}
	if stats := w.Stats(); stats.NearMisses != 2 {
		t.Fatalf("near miss counter = %d, want 2", stats.NearMisses)
	}
}

func TestCoverHitCountsWithoutPenetration(t *testing.T) {
	w := newWarden(suppressCfg)
	mustEnter(t, w, "rock")
	event := nearShot("s1", 1, "rock", 0, 90)
	event.HitCover = true
	event.DirectHit = false
	result := mustApplyShot(t, w, event)
	if result.Gain != 15 || result.Suppression != 15 {
		t.Fatalf("result = %+v, want the 15 point cover-hit gain", result)
	}
	if stats := w.Stats(); stats.CoverHits != 1 || stats.DirectHits != 0 {
		t.Fatalf("stats = %+v, want one cover hit and no direct hit", stats)
	}
}

func TestShotSequenceAndDuplicatesAreRejected(t *testing.T) {
	w := newWarden(suppressCfg)
	mustEnter(t, w, "rock")
	mustApplyShot(t, w, directShot("s2", 2, "rock"))
	if _, err := w.ApplyShot(directShot("s3", 1, "rock")); !errors.Is(err, impl.ErrShotOrder) {
		t.Fatalf("older sequence error = %v, want ErrShotOrder", err)
	}
	if _, err := w.ApplyShot(directShot("s2", 3, "rock")); !errors.Is(err, impl.ErrDuplicateShot) {
		t.Fatalf("duplicate shot error = %v, want ErrDuplicateShot", err)
	}
	if _, err := w.ApplyShot(directShot("s4", 2, "rock")); !errors.Is(err, impl.ErrShotOrder) {
		t.Fatalf("repeated sequence error = %v, want ErrShotOrder", err)
	}
	mustApplyShot(t, w, impl.ShotEvent{ShotID: "b1", ShooterID: "bravo", Sequence: 1, CoverID: "rock", DirectHit: true})
	if w.Suppression() != 40 || !w.Pinned() {
		t.Fatalf("suppression/pinned = %d/%v, want 40 and pinned", w.Suppression(), w.Pinned())
	}
	if stats := w.Stats(); stats.Rejected != 3 || stats.Shots != 2 {
		t.Fatalf("stats = %+v, want three rejections and two accepted shots", stats)
	}
}

func TestGainPerShotIsCapped(t *testing.T) {
	cfg := suppressCfg
	cfg.MaxGainPerShot = 5
	w := newWarden(cfg)
	mustEnter(t, w, "rock")
	result := mustApplyShot(t, w, directShot("s1", 1, "rock"))
	if result.Gain != 5 || result.Suppression != 5 {
		t.Fatalf("result = %+v, want the gain capped at 5", result)
	}
}

func TestSuppressionCapDoesNotWrap(t *testing.T) {
	cfg := suppressCfg
	cfg.MaxSuppression = 25
	w := newWarden(cfg)
	mustEnter(t, w, "rock")
	mustApplyShot(t, w, directShot("s1", 1, "rock"))
	second := mustApplyShot(t, w, directShot("s2", 2, "rock"))
	if second.Gain != 5 || second.Suppression != 25 {
		t.Fatalf("second result = %+v, want only 5 credited up to the 25 cap", second)
	}
	if totals := w.SourceTotals(); totals["alpha"] != 25 {
		t.Fatalf("source total = %d, want 25", totals["alpha"])
	}
}

func TestPinThresholdEnterAndLeave(t *testing.T) {
	w := newWarden(suppressCfg)
	mustEnter(t, w, "rock")
	first := mustApplyShot(t, w, directShot("s1", 1, "rock"))
	if first.Pinned || w.Pinned() {
		t.Fatalf("pinned after 20 suppression = %v, want false", w.Pinned())
	}
	second := mustApplyShot(t, w, directShot("s2", 2, "rock"))
	if !second.Pinned || !w.Pinned() {
		t.Fatalf("pinned at 40 suppression = %v, want true", w.Pinned())
	}
	if stats := w.Stats(); stats.PinnedEvents != 1 {
		t.Fatalf("pinned events = %d, want 1", stats.PinnedEvents)
	}
}

func TestDecayUnpinsAndFloorsAtZero(t *testing.T) {
	w := newWarden(suppressCfg)
	mustEnter(t, w, "rock")
	mustApplyShot(t, w, directShot("s1", 1, "rock"))
	mustApplyShot(t, w, directShot("s2", 2, "rock"))
	first, err := w.Advance(1)
	if err != nil {
		t.Fatalf("Advance(1) failed: %v", err)
	}
	if first.Suppression != 35 || !first.Pinned {
		t.Fatalf("after one second = %+v, want 35 and still pinned", first)
	}
	second, err := w.Advance(4)
	if err != nil {
		t.Fatalf("Advance(4) failed: %v", err)
	}
	if second.Suppression != 15 || second.Pinned {
		t.Fatalf("after five seconds = %+v, want 15 and unpinned", second)
	}
	third, err := w.Advance(10)
	if err != nil {
		t.Fatalf("Advance(10) failed: %v", err)
	}
	if third.Suppression != 0 || third.Pinned {
		t.Fatalf("after fifteen seconds = %+v, want the zero floor", third)
	}
	if stats := w.Stats(); stats.Decays != 3 || stats.UnpinnedEvents != 1 {
		t.Fatalf("stats = %+v, want three decays and one unpin", stats)
	}
}

func TestSupportRaisesGainUpToCap(t *testing.T) {
	w := newWarden(suppressCfg)
	mustEnter(t, w, "rock")
	if err := w.RegisterSupport("bravo", 400); err != nil {
		t.Fatalf("RegisterSupport(bravo) failed: %v", err)
	}
	first := mustApplyShot(t, w, directShot("s1", 1, "rock"))
	if first.Gain != 25 || first.SupportPercent != 25 {
		t.Fatalf("result with one support = %+v, want 25 gain at 25 percent", first)
	}
	if err := w.RegisterSupport("charlie", 700); err != nil {
		t.Fatalf("RegisterSupport(charlie) failed: %v", err)
	}
	second := mustApplyShot(t, w, directShot("s2", 2, "rock"))
	if second.Gain != 30 || second.SupportPercent != 50 {
		t.Fatalf("result with two supports = %+v, want the 50 percent cap", second)
	}
	if err := w.RegisterSupport("delta", 300); err != nil {
		t.Fatalf("RegisterSupport(delta) failed: %v", err)
	}
	third := mustApplyShot(t, w, directShot("s3", 3, "rock"))
	if third.Gain != 30 || third.SupportPercent != 50 {
		t.Fatalf("result with three supports = %+v, want the percentage cap kept", third)
	}
	if err := w.RegisterSupport("echo", 100); !errors.Is(err, impl.ErrSourceCap) {
		t.Fatalf("fourth support error = %v, want ErrSourceCap", err)
	}
	if err := w.ClearSupport("bravo"); err != nil {
		t.Fatalf("ClearSupport(bravo) failed: %v", err)
	}
	if err := w.ClearSupport("bravo"); !errors.Is(err, impl.ErrSupportUnknown) {
		t.Fatalf("second ClearSupport error = %v, want ErrSupportUnknown", err)
	}
	if stats := w.Stats(); stats.SupportSources != 2 {
		t.Fatalf("support source counter = %d, want 2", stats.SupportSources)
	}
}

func TestLeavingCoverScalesSuppression(t *testing.T) {
	w := newWarden(suppressCfg)
	mustEnter(t, w, "rock")
	mustApplyShot(t, w, directShot("s1", 1, "rock"))
	mustApplyShot(t, w, directShot("s2", 2, "rock"))
	result, err := w.LeaveCover("rock")
	if err != nil {
		t.Fatalf("LeaveCover(rock) failed: %v", err)
	}
	if result.Suppression != 16 || result.Pinned {
		t.Fatalf("result = %+v, want 40 scaled to 16 and unpinned", result)
	}
	if _, ok := w.CurrentCover(); ok {
		t.Fatalf("CurrentCover after leaving reported a cover")
	}
	if stats := w.Stats(); stats.CoverLosses != 1 {
		t.Fatalf("cover loss counter = %d, want 1", stats.CoverLosses)
	}
	mustEnter(t, w, "rock")
	if w.Suppression() != 16 {
		t.Fatalf("suppression after re-entering = %d, want the scaled 16 kept", w.Suppression())
	}
}

func TestDestroyedCoverCannotBeUsed(t *testing.T) {
	w := newWarden(suppressCfg)
	mustEnter(t, w, "rock")
	mustApplyShot(t, w, directShot("s1", 1, "rock"))
	result, err := w.DestroyCover("rock")
	if err != nil {
		t.Fatalf("DestroyCover(rock) failed: %v", err)
	}
	if result.Suppression != 8 || result.CoverID != "rock" {
		t.Fatalf("result = %+v, want 20 scaled to 8 on the rock cover", result)
	}
	if _, err := w.DestroyCover("rock"); !errors.Is(err, impl.ErrCoverInactive) {
		t.Fatalf("second destroy error = %v, want ErrCoverInactive", err)
	}
	if err := w.EnterCover("rock"); !errors.Is(err, impl.ErrCoverInactive) {
		t.Fatalf("enter destroyed cover error = %v, want ErrCoverInactive", err)
	}
	mustEnter(t, w, "crate")
	if err := w.EnterCover("crate"); !errors.Is(err, impl.ErrAlreadyInCover) {
		t.Fatalf("second enter error = %v, want ErrAlreadyInCover", err)
	}
	covers := w.Covers()
	if len(covers) != 2 || covers[0].Active || !covers[1].Active {
		t.Fatalf("covers after destruction = %+v, want rock inactive and crate active", covers)
	}
}

func TestSnapshotRestoreKeepsPinnedAndTotals(t *testing.T) {
	w := newWarden(suppressCfg)
	mustEnter(t, w, "rock")
	mustApplyShot(t, w, directShot("s1", 1, "rock"))
	mustApplyShot(t, w, directShot("s2", 2, "rock"))
	if err := w.RegisterSupport("bravo", 400); err != nil {
		t.Fatalf("RegisterSupport failed: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want data", len(data), err)
	}
	restored := newWarden(suppressCfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Suppression() != 40 || !restored.Pinned() {
		t.Fatalf("restored suppression/pinned = %d/%v, want 40/true", restored.Suppression(), restored.Pinned())
	}
	if cover, ok := restored.CurrentCover(); !ok || cover != "rock" {
		t.Fatalf("restored cover = %q/%v, want rock", cover, ok)
	}
	if totals := restored.SourceTotals(); totals["alpha"] != 40 {
		t.Fatalf("restored source totals = %+v, want 40 for alpha", totals)
	}
	if _, err := restored.ApplyShot(directShot("s3", 2, "rock")); !errors.Is(err, impl.ErrShotOrder) {
		t.Fatalf("restored old sequence error = %v, want ErrShotOrder", err)
	}
	next := mustApplyShot(t, restored, directShot("s3", 3, "rock"))
	if next.Gain != 25 || next.Suppression != 65 {
		t.Fatalf("shot after restore = %+v, want a 25 point gain with support", next)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	w := newWarden(suppressCfg)
	mustEnter(t, w, "rock")
	mustApplyShot(t, w, directShot("s1", 1, "rock"))
	if err := w.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := w.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := w.Restore([]byte(`{"version":99}`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("wrong version restore error = %v, want ErrBadSnapshot", err)
	}
	if w.Suppression() != 20 || w.Pinned() {
		t.Fatalf("suppression/pinned after bad restores = %d/%v, want 20/false", w.Suppression(), w.Pinned())
	}
	if cover, ok := w.CurrentCover(); !ok || cover != "rock" {
		t.Fatalf("cover after bad restores = %q/%v, want rock", cover, ok)
	}
}
