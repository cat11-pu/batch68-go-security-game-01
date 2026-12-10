package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-root-motion-compensation"
)

func testRootMotionConfig() impl.Config {
	return impl.Config{
		MaxClips:         4,
		MaxActors:        6,
		MaxCachedSamples: 6,
		MaxScan:          16,
	}
}

func newMotion(t *testing.T) *impl.RootMotionCompensation {
	t.Helper()
	return impl.NewRootMotionCompensation(testRootMotionConfig())
}

func registerClip(t *testing.T, ledger *impl.RootMotionCompensation, clip string, version uint64, stride int64) impl.ClipView {
	t.Helper()
	view, err := ledger.RegisterClip(clip, version, stride)
	if err != nil {
		t.Fatalf("RegisterClip(%s, %d, %d): %v", clip, version, stride, err)
	}
	return view
}

func registerActor(t *testing.T, ledger *impl.RootMotionCompensation, actor, clip string, x, y, z int64) impl.ActorView {
	t.Helper()
	view, err := ledger.RegisterActor(actor, clip, x, y, z)
	if err != nil {
		t.Fatalf("RegisterActor(%s, %s): %v", actor, clip, err)
	}
	return view
}

func sampleMotion(t *testing.T, ledger *impl.RootMotionCompensation, clip string, time float64) impl.MotionView {
	t.Helper()
	view, err := ledger.RootMotion(clip, time)
	if err != nil {
		t.Fatalf("RootMotion(%s, %v): %v", clip, time, err)
	}
	checkMotionScan(t, view.Scanned, ledger.Config().MaxScan)
	return view
}

func advanceActor(t *testing.T, ledger *impl.RootMotionCompensation, actor string, time float64) impl.AdvanceReceipt {
	t.Helper()
	receipt, err := ledger.Advance(actor, time)
	if err != nil {
		t.Fatalf("Advance(%s, %v): %v", actor, time, err)
	}
	checkMotionScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func checkMotionScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantMotionStrings(t *testing.T, what string, got, want []string) {
	t.Helper()
	if want == nil {
		if len(got) != 0 {
			t.Fatalf("%s = %v, want none", what, got)
		}
		return
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewRootMotionLedgerReportsEmptyState(t *testing.T) {
	ledger := impl.NewRootMotionCompensation(testRootMotionConfig())
	if got := ledger.Config(); got != testRootMotionConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testRootMotionConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.ClipCount(); got != 0 {
		t.Fatalf("ClipCount() = %d, want 0", got)
	}
	if got := ledger.Clips(); len(got) != 0 {
		t.Fatalf("Clips() = %v, want none", got)
	}
	if view, ok := ledger.Clip("dash"); ok || view.Clip != "" {
		t.Fatalf("Clip(dash) = %+v/%v, want an unknown clip", view, ok)
	}
	if got := ledger.ActorCount(); got != 0 {
		t.Fatalf("ActorCount() = %d, want 0", got)
	}
	if got := ledger.Actors(); len(got) != 0 {
		t.Fatalf("Actors() = %v, want none", got)
	}
	if view, ok := ledger.Actor("hero"); ok || view.Actor != "" {
		t.Fatalf("Actor(hero) = %+v/%v, want an unknown actor", view, ok)
	}
	if got := ledger.Steps("hero"); len(got) != 0 {
		t.Fatalf("Steps(hero) = %v, want none", got)
	}
	if got := ledger.StepCount("hero"); got != 0 {
		t.Fatalf("StepCount(hero) = %d, want 0", got)
	}
	if view, ok := ledger.OpenAdvance(); ok || view.Actor != "" {
		t.Fatalf("OpenAdvance() = %+v/%v, want no advance", view, ok)
	}
	if _, err := ledger.RootMotion("dash", 0.5); !errors.Is(err, impl.ErrUnknownClip) {
		t.Fatalf("RootMotion of an unknown clip = %v, want ErrUnknownClip", err)
	}
	if _, err := ledger.Advance("hero", 0.5); !errors.Is(err, impl.ErrUnknownActor) {
		t.Fatalf("Advance of an unknown actor = %v, want ErrUnknownActor", err)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastMotion(); got != (impl.MotionView{}) {
		t.Fatalf("LastMotion() = %+v, want zero", got)
	}
	if got := ledger.LastAdvance(); got != (impl.AdvanceReceipt{}) {
		t.Fatalf("LastAdvance() = %+v, want zero", got)
	}
	if got := ledger.LastSweep(); got != (impl.SweepReport{}) {
		t.Fatalf("LastSweep() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newMotion(t)
	registerClip(t, ledger, "dash", 1, 100)
	registerClip(t, ledger, "run", 1, 80)
	registerActor(t, ledger, "hero", "dash", 0, 0, 0)
	registerActor(t, ledger, "sidekick", "run", 10, 0, 0)
	sampleMotion(t, ledger, "dash", 0.5)
	tightClips := testRootMotionConfig()
	tightClips.MaxClips = 1
	if err := ledger.Configure(tightClips); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the registered clips = %v, want ErrConfig", err)
	}
	tightActors := testRootMotionConfig()
	tightActors.MaxActors = 1
	if err := ledger.Configure(tightActors); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the animated actors = %v, want ErrConfig", err)
	}
	noSamples := testRootMotionConfig()
	noSamples.MaxCachedSamples = 0
	if err := ledger.Configure(noSamples); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no sample capacity = %v, want ErrConfig", err)
	}
	if err := ledger.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	wide := impl.Config{MaxClips: 6, MaxActors: 8, MaxCachedSamples: 8, MaxScan: 24}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	registerClip(t, ledger, "dive", 1, 60)
	registerActor(t, ledger, "third", "dive", 20, 0, 0)
	stats := ledger.Stats()
	if stats.Clips != 3 || stats.Actors != 3 || stats.Motions != 1 || stats.Rejected != 4 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want six accepted writes and four rejections", stats)
	}
	if got := ledger.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterClipsAndActors(t *testing.T) {
	ledger := newMotion(t)
	clip := registerClip(t, ledger, "dash", 1, 100)
	if clip != (impl.ClipView{Clip: "dash", Version: 1, Stride: 100, Revision: 1}) {
		t.Fatalf("RegisterClip(dash) = %+v, want the first clip", clip)
	}
	registerClip(t, ledger, "run", 2, 80)
	actor := registerActor(t, ledger, "hero", "dash", 10, 0, -2)
	if actor != (impl.ActorView{Actor: "hero", Clip: "dash", Version: 1, StartX: 10, StartY: 0, StartZ: -2, X: 10, Y: 0, Z: -2, CapsuleX: 10, CapsuleY: 0, CapsuleZ: -2, Revision: 3}) {
		t.Fatalf("RegisterActor(hero) = %+v, want the actor at its start position", actor)
	}
	registerActor(t, ledger, "sidekick", "run", 20, 0, 0)
	wantMotionStrings(t, "Clips()", ledger.Clips(), []string{"dash", "run"})
	wantMotionStrings(t, "Actors()", ledger.Actors(), []string{"hero", "sidekick"})
	if got := ledger.ClipCount(); got != 2 {
		t.Fatalf("ClipCount() = %d, want 2", got)
	}
	if got := ledger.ActorCount(); got != 2 {
		t.Fatalf("ActorCount() = %d, want 2", got)
	}
	if view, ok := ledger.Clip("run"); !ok || view != (impl.ClipView{Clip: "run", Version: 2, Stride: 80, Actors: 1, Revision: 2}) {
		t.Fatalf("Clip(run) = %+v/%v, want the second clip with one actor", view, ok)
	}
	if view, ok := ledger.Actor("hero"); !ok || view != actor {
		t.Fatalf("Actor(hero) = %+v/%v, want the registered actor", view, ok)
	}
	if _, err := ledger.RegisterClip("dash", 2, 100); !errors.Is(err, impl.ErrDuplicateClip) {
		t.Fatalf("repeated RegisterClip = %v, want ErrDuplicateClip", err)
	}
	if _, err := ledger.RegisterActor("hero", "dash", 0, 0, 0); !errors.Is(err, impl.ErrDuplicateActor) {
		t.Fatalf("repeated RegisterActor = %v, want ErrDuplicateActor", err)
	}
	stats := ledger.Stats()
	if stats.Clips != 2 || stats.Actors != 2 || stats.Rejected != 2 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want four accepted writes and two rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRootMotionSamplesAndCaches(t *testing.T) {
	ledger := newMotion(t)
	registerClip(t, ledger, "dash", 1, 100)
	first := sampleMotion(t, ledger, "dash", 0.5)
	first.Scanned = 0
	if first != (impl.MotionView{Clip: "dash", Version: 1, Time: 0.5, DX: 50, Revision: 1}) {
		t.Fatalf("RootMotion(dash, 0.5) = %+v, want a fifty unit sample", first)
	}
	lastMotion := ledger.LastMotion()
	lastMotion.Scanned = 0
	if lastMotion != first {
		t.Fatalf("LastMotion() = %+v, want %+v", lastMotion, first)
	}
	second := sampleMotion(t, ledger, "dash", 0.5)
	if !second.Cached || second.Scanned != 1 || second.DX != 50 || second.Version != 1 {
		t.Fatalf("second RootMotion(dash, 0.5) = %+v, want the cached sample", second)
	}
	third := sampleMotion(t, ledger, "dash", 0.25)
	if third.Cached || third.DX != 25 || third.Scanned != 1 {
		t.Fatalf("RootMotion(dash, 0.25) = %+v, want a fresh sample", third)
	}
	if view, ok := ledger.Clip("dash"); !ok || view.Cached != 2 || view.Version != 1 {
		t.Fatalf("Clip(dash) = %+v/%v, want two cached samples", view, ok)
	}
	stats := ledger.Stats()
	if stats.Motions != 3 || stats.Hits != 1 || stats.Misses != 2 || stats.CachedCount != 2 || stats.Revision != 1 {
		t.Fatalf("Stats() = %+v, want three samples with one hit", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{Clips: 1, Actors: 0, Cached: 2, Revision: 1}) {
		t.Fatalf("Summary() = %+v, want two cached samples", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAdvanceMovesActorAndCapsule(t *testing.T) {
	ledger := newMotion(t)
	registerClip(t, ledger, "run", 1, 80)
	registerActor(t, ledger, "hero", "run", 10, 0, 0)
	first := advanceActor(t, ledger, "hero", 0.5)
	first.Scanned = 0
	if first != (impl.AdvanceReceipt{
		Actor: "hero", Clip: "run", Version: 1, Time: 0.5,
		FromX: 10, FromY: 0, FromZ: 0, ToX: 50, ToY: 0, ToZ: 0, DX: 40, DY: 0, DZ: 0, Revision: 3,
	}) {
		t.Fatalf("Advance(hero, 0.5) = %+v, want the actor moved by forty", first)
	}
	view, ok := ledger.Actor("hero")
	if !ok || view.X != 50 || view.CapsuleX != 50 || view.Time != 0.5 || view.Steps != 1 || view.Revision != 3 {
		t.Fatalf("Actor(hero) = %+v/%v, want the actor and capsule at fifty", view, ok)
	}
	steps := ledger.Steps("hero")
	if !slices.Equal(steps, []impl.StepView{{Actor: "hero", Time: 0.5, FromX: 10, ToX: 50, DX: 40, Version: 1, Revision: 3}}) {
		t.Fatalf("Steps(hero) = %+v, want one displacement step", steps)
	}
	if got := ledger.StepCount("hero"); got != 1 {
		t.Fatalf("StepCount(hero) = %d, want 1", got)
	}
	second := advanceActor(t, ledger, "hero", 1.0)
	second.Scanned = 0
	if second != (impl.AdvanceReceipt{
		Actor: "hero", Clip: "run", Version: 1, Time: 1.0,
		FromX: 50, FromY: 0, FromZ: 0, ToX: 90, ToY: 0, ToZ: 0, DX: 40, DY: 0, DZ: 0, Revision: 4,
	}) {
		t.Fatalf("Advance(hero, 1.0) = %+v, want the remaining forty", second)
	}
	view, ok = ledger.Actor("hero")
	if !ok || view.X != 90 || view.CapsuleX != 90 || view.Time != 1.0 || view.Steps != 2 {
		t.Fatalf("Actor(hero) = %+v/%v, want the actor at ninety", view, ok)
	}
	lastAdvance := ledger.LastAdvance()
	lastAdvance.Scanned = 0
	if lastAdvance != second {
		t.Fatalf("LastAdvance() = %+v, want %+v", lastAdvance, second)
	}
	stats := ledger.Stats()
	if stats.Advances != 2 || stats.StepCount != 2 || stats.CachedCount != 2 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want two advances over two samples", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReplaceClipChangesVersionAndStride(t *testing.T) {
	ledger := newMotion(t)
	registerClip(t, ledger, "dash", 1, 100)
	replaced, err := ledger.ReplaceClip("dash", 2, 200)
	if err != nil {
		t.Fatalf("ReplaceClip(dash, 2, 200): %v", err)
	}
	if replaced != (impl.ClipView{Clip: "dash", Version: 2, Stride: 200, Revision: 2}) {
		t.Fatalf("ReplaceClip(dash) = %+v, want the new version and stride", replaced)
	}
	if view, ok := ledger.Clip("dash"); !ok || view != replaced {
		t.Fatalf("Clip(dash) = %+v/%v, want the replaced clip", view, ok)
	}
	sample := sampleMotion(t, ledger, "dash", 0.25)
	if sample.Version != 2 || sample.DX != 50 || sample.Cached {
		t.Fatalf("RootMotion(dash, 0.25) = %+v, want the replacement stride", sample)
	}
	registerActor(t, ledger, "hero", "dash", 0, 0, 0)
	receipt := advanceActor(t, ledger, "hero", 0.25)
	if receipt.Version != 2 || receipt.ToX != 50 || receipt.DX != 50 {
		t.Fatalf("Advance(hero, 0.25) = %+v, want the replacement displacement", receipt)
	}
	if view, ok := ledger.Actor("hero"); !ok || view.CapsuleX != 50 || view.Version != 2 {
		t.Fatalf("Actor(hero) = %+v/%v, want the capsule on the replacement version", view, ok)
	}
	stats := ledger.Stats()
	if stats.Clips != 1 || stats.Actors != 1 || stats.Rejected != 0 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want a replaced clip and one actor", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTwoPhaseAdvanceCommitsAndAborts(t *testing.T) {
	ledger := newMotion(t)
	registerClip(t, ledger, "run", 1, 80)
	registerActor(t, ledger, "hero", "run", 10, 0, 0)
	view, err := ledger.BeginAdvance("hero", 0.5)
	if err != nil {
		t.Fatalf("BeginAdvance(hero, 0.5): %v", err)
	}
	checkMotionScan(t, view.Scanned, ledger.Config().MaxScan)
	view.Scanned = 0
	if view != (impl.AdvanceView{Actor: "hero", Clip: "run", Version: 1, Time: 0.5, FromX: 10, ToX: 50, Revision: 3}) {
		t.Fatalf("BeginAdvance(hero, 0.5) = %+v, want the captured target", view)
	}
	if got, ok := ledger.OpenAdvance(); !ok || got != view {
		t.Fatalf("OpenAdvance() = %+v/%v, want the open advance", got, ok)
	}
	report, err := ledger.CommitAdvance("hero")
	if err != nil {
		t.Fatalf("CommitAdvance(hero): %v", err)
	}
	checkMotionScan(t, report.Scanned, ledger.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.AdvanceReport{Actor: "hero", Clip: "run", Version: 1, Time: 0.5, FromX: 10, ToX: 50, DX: 40, Committed: true, Revision: 4}) {
		t.Fatalf("CommitAdvance(hero) = %+v, want the advance committed", report)
	}
	if got, ok := ledger.OpenAdvance(); ok || got.Actor != "" {
		t.Fatalf("OpenAdvance() after commit = %+v/%v, want no advance", got, ok)
	}
	second, err := ledger.BeginAdvance("hero", 1.0)
	if err != nil {
		t.Fatalf("BeginAdvance(hero, 1.0): %v", err)
	}
	second.Scanned = 0
	if second != (impl.AdvanceView{Actor: "hero", Clip: "run", Version: 1, Time: 1.0, FromX: 50, ToX: 90, Revision: 5}) {
		t.Fatalf("BeginAdvance(hero, 1.0) = %+v, want the second target", second)
	}
	aborted, err := ledger.AbortAdvance("hero")
	if err != nil {
		t.Fatalf("AbortAdvance(hero): %v", err)
	}
	aborted.Scanned = 0
	if aborted != (impl.AdvanceReport{Actor: "hero", Clip: "run", Version: 1, Time: 1.0, FromX: 50, ToX: 90, DX: 40, Aborted: true, Revision: 6}) {
		t.Fatalf("AbortAdvance(hero) = %+v, want the advance aborted", aborted)
	}
	if view, ok := ledger.Actor("hero"); !ok || view.X != 50 || view.CapsuleX != 50 || view.Time != 0.5 || view.Steps != 1 {
		t.Fatalf("Actor(hero) = %+v/%v, want the actor kept at the committed position", view, ok)
	}
	stats := ledger.Stats()
	if stats.Begins != 2 || stats.Commits != 1 || stats.Aborts != 1 || stats.Advances != 1 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want one committed and one aborted advance", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSweepDropsSamplesOfDroppedClip(t *testing.T) {
	ledger := newMotion(t)
	registerClip(t, ledger, "drift", 1, 50)
	sampleMotion(t, ledger, "drift", 0.5)
	dropped, err := ledger.DropClip("drift")
	if err != nil {
		t.Fatalf("DropClip(drift): %v", err)
	}
	if dropped != (impl.ClipView{Clip: "drift", Version: 1, Stride: 50, Cached: 1, Revision: 2}) {
		t.Fatalf("DropClip(drift) = %+v, want the clip removed with one cached sample", dropped)
	}
	if view, ok := ledger.Clip("drift"); ok || view.Clip != "" {
		t.Fatalf("Clip(drift) = %+v/%v, want the clip removed", view, ok)
	}
	report, err := ledger.Sweep()
	if err != nil {
		t.Fatalf("Sweep(): %v", err)
	}
	checkMotionScan(t, report.Scanned, ledger.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.SweepReport{Before: 1, After: 0, Dropped: 1, Revision: 3}) {
		t.Fatalf("Sweep() = %+v, want the orphan sample dropped", report)
	}
	lastSweep := ledger.LastSweep()
	lastSweep.Scanned = 0
	if lastSweep != report {
		t.Fatalf("LastSweep() = %+v, want %+v", lastSweep, report)
	}
	if got := ledger.Summary(); got != (impl.Summary{Revision: 3}) {
		t.Fatalf("Summary() = %+v, want an empty ledger at revision 3", got)
	}
	if _, err := ledger.RootMotion("drift", 0.5); !errors.Is(err, impl.ErrUnknownClip) {
		t.Fatalf("RootMotion of a dropped clip = %v, want ErrUnknownClip", err)
	}
	stats := ledger.Stats()
	if stats.Sweeps != 1 || stats.Rejected != 1 || stats.CachedCount != 0 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want one sweep and one rejection", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedClipsAndActors(t *testing.T) {
	ledger := newMotion(t)
	if _, err := ledger.RegisterClip("", 1, 10); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterClip with an empty clip = %v, want ErrArgument", err)
	}
	if _, err := ledger.RegisterClip("c-1", 0, 10); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterClip at version zero = %v, want ErrArgument", err)
	}
	if _, err := ledger.RegisterClip("c-1", 1, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterClip with zero stride = %v, want ErrArgument", err)
	}
	registerClip(t, ledger, "c-1", 1, 10)
	if _, err := ledger.RegisterClip("c-1", 2, 10); !errors.Is(err, impl.ErrDuplicateClip) {
		t.Fatalf("repeated RegisterClip = %v, want ErrDuplicateClip", err)
	}
	if _, err := ledger.ReplaceClip("ghost", 2, 10); !errors.Is(err, impl.ErrUnknownClip) {
		t.Fatalf("ReplaceClip of an unknown clip = %v, want ErrUnknownClip", err)
	}
	if _, err := ledger.ReplaceClip("c-1", 1, 10); !errors.Is(err, impl.ErrVersion) {
		t.Fatalf("ReplaceClip without a forward version = %v, want ErrVersion", err)
	}
	if _, err := ledger.ReplaceClip("c-1", 2, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ReplaceClip with zero stride = %v, want ErrArgument", err)
	}
	if _, err := ledger.RegisterActor("", "c-1", 0, 0, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterActor with an empty actor = %v, want ErrArgument", err)
	}
	if _, err := ledger.RegisterActor("hero", "ghost", 0, 0, 0); !errors.Is(err, impl.ErrUnknownClip) {
		t.Fatalf("RegisterActor on an unknown clip = %v, want ErrUnknownClip", err)
	}
	registerActor(t, ledger, "hero", "c-1", 0, 0, 0)
	if _, err := ledger.RegisterActor("hero", "c-1", 1, 0, 0); !errors.Is(err, impl.ErrDuplicateActor) {
		t.Fatalf("repeated RegisterActor = %v, want ErrDuplicateActor", err)
	}
	if _, err := ledger.DropClip(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DropClip with an empty clip = %v, want ErrArgument", err)
	}
	if _, err := ledger.DropClip("ghost"); !errors.Is(err, impl.ErrUnknownClip) {
		t.Fatalf("DropClip of an unknown clip = %v, want ErrUnknownClip", err)
	}
	stats := ledger.Stats()
	if stats.Clips != 1 || stats.Actors != 1 || stats.Rejected != 12 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want two accepted writes and twelve rejections", stats)
	}
	if view, ok := ledger.Clip("c-1"); !ok || view.Version != 1 || view.Stride != 10 {
		t.Fatalf("Clip(c-1) = %+v/%v, want rejected replacements to leave it unchanged", view, ok)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedAdvances(t *testing.T) {
	ledger := newMotion(t)
	registerClip(t, ledger, "run", 1, 80)
	registerActor(t, ledger, "hero", "run", 10, 0, 0)
	if _, err := ledger.Advance("", 0.5); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Advance with an empty actor = %v, want ErrArgument", err)
	}
	if _, err := ledger.Advance("ghost", 0.5); !errors.Is(err, impl.ErrUnknownActor) {
		t.Fatalf("Advance of an unknown actor = %v, want ErrUnknownActor", err)
	}
	if _, err := ledger.Advance("hero", -0.1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Advance below zero time = %v, want ErrArgument", err)
	}
	if _, err := ledger.Advance("hero", 1.5); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Advance above one time = %v, want ErrArgument", err)
	}
	if _, err := ledger.BeginAdvance("", 0.5); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginAdvance with an empty actor = %v, want ErrArgument", err)
	}
	if _, err := ledger.BeginAdvance("ghost", 0.5); !errors.Is(err, impl.ErrUnknownActor) {
		t.Fatalf("BeginAdvance of an unknown actor = %v, want ErrUnknownActor", err)
	}
	if _, err := ledger.BeginAdvance("hero", 1.5); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginAdvance above one time = %v, want ErrArgument", err)
	}
	if _, err := ledger.BeginAdvance("hero", 0.5); err != nil {
		t.Fatalf("BeginAdvance(hero, 0.5): %v", err)
	}
	if _, err := ledger.BeginAdvance("hero", 0.75); !errors.Is(err, impl.ErrAdvanceBusy) {
		t.Fatalf("second BeginAdvance while one is open = %v, want ErrAdvanceBusy", err)
	}
	if _, err := ledger.CommitAdvance("ghost"); !errors.Is(err, impl.ErrUnknownActor) {
		t.Fatalf("CommitAdvance for an unknown actor = %v, want ErrUnknownActor", err)
	}
	if _, err := ledger.CommitAdvance("hero"); err != nil {
		t.Fatalf("CommitAdvance(hero): %v", err)
	}
	if _, err := ledger.CommitAdvance("hero"); !errors.Is(err, impl.ErrNoAdvance) {
		t.Fatalf("CommitAdvance after a commit = %v, want ErrNoAdvance", err)
	}
	if _, err := ledger.AbortAdvance("hero"); !errors.Is(err, impl.ErrNoAdvance) {
		t.Fatalf("AbortAdvance after a commit = %v, want ErrNoAdvance", err)
	}
	if _, err := ledger.CommitAdvance(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CommitAdvance with an empty actor = %v, want ErrArgument", err)
	}
	stats := ledger.Stats()
	if stats.Begins != 1 || stats.Commits != 1 || stats.Rejected != 12 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want one commit and twelve rejections", stats)
	}
	if view, ok := ledger.Actor("hero"); !ok || view.X != 50 || view.Steps != 1 {
		t.Fatalf("Actor(hero) = %+v/%v, want the committed position", view, ok)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestClipActorAndSampleQuotas(t *testing.T) {
	cfg := impl.Config{MaxClips: 2, MaxActors: 2, MaxCachedSamples: 2, MaxScan: 8}
	ledger := impl.NewRootMotionCompensation(cfg)
	registerClip(t, ledger, "c-1", 1, 10)
	registerClip(t, ledger, "c-2", 1, 20)
	if _, err := ledger.RegisterClip("c-3", 1, 30); !errors.Is(err, impl.ErrClipLimit) {
		t.Fatalf("RegisterClip past the clip capacity = %v, want ErrClipLimit", err)
	}
	registerActor(t, ledger, "a-1", "c-1", 0, 0, 0)
	registerActor(t, ledger, "a-2", "c-1", 10, 0, 0)
	if _, err := ledger.RegisterActor("a-3", "c-1", 20, 0, 0); !errors.Is(err, impl.ErrActorLimit) {
		t.Fatalf("RegisterActor past the actor capacity = %v, want ErrActorLimit", err)
	}
	sampleMotion(t, ledger, "c-1", 0.25)
	sampleMotion(t, ledger, "c-1", 0.5)
	sampleMotion(t, ledger, "c-1", 0.75)
	if view, ok := ledger.Clip("c-1"); !ok || view.Cached != 2 {
		t.Fatalf("Clip(c-1) = %+v/%v, want the sample budget respected", view, ok)
	}
	stats := ledger.Stats()
	if stats.Rejected != 2 || stats.Clips != 2 || stats.Actors != 2 || stats.CachedCount != 2 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want two rejections over four accepted writes", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{Clips: 2, Actors: 2, Cached: 2, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want two cached samples", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestMotionScanAndAdvanceBudget(t *testing.T) {
	cfg := impl.Config{MaxClips: 4, MaxActors: 4, MaxCachedSamples: 4, MaxScan: 4}
	ledger := impl.NewRootMotionCompensation(cfg)
	registerClip(t, ledger, "run", 1, 100)
	registerActor(t, ledger, "hero", "run", 0, 0, 0)
	for _, time := range []float64{0.25, 0.5, 0.75, 1.0} {
		sample := sampleMotion(t, ledger, "run", time)
		if sample.Scanned != 1 {
			t.Fatalf("RootMotion(run, %v) inspected %d entries, want 1", time, sample.Scanned)
		}
	}
	if got := ledger.ClipCount(); got != 1 {
		t.Fatalf("ClipCount() = %d, want 1", got)
	}
	receipt := advanceActor(t, ledger, "hero", 0.5)
	if !receipt.Cached || receipt.Scanned != 1 || receipt.ToX != 50 {
		t.Fatalf("Advance(hero, 0.5) = %+v, want the cached sample", receipt)
	}
	view, err := ledger.BeginAdvance("hero", 1.0)
	if err != nil {
		t.Fatalf("BeginAdvance(hero, 1.0): %v", err)
	}
	if view.Scanned < 1 || view.Scanned > cfg.MaxScan {
		t.Fatalf("BeginAdvance inspected %d entries, want within %d", view.Scanned, cfg.MaxScan)
	}
	if _, err := ledger.CommitAdvance("hero"); err != nil {
		t.Fatalf("CommitAdvance(hero): %v", err)
	}
	report, err := ledger.Sweep()
	if err != nil {
		t.Fatalf("Sweep(): %v", err)
	}
	if report.Scanned < 0 || report.Scanned > cfg.MaxScan {
		t.Fatalf("Sweep inspected %d entries, want within %d", report.Scanned, cfg.MaxScan)
	}
	if got := ledger.Stats().Scanned; got != report.Scanned {
		t.Fatalf("Stats().Scanned = %d, want the last sweep's %d", got, report.Scanned)
	}
	if got := ledger.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	source := newMotion(t)
	registerClip(t, source, "dash", 1, 100)
	registerActor(t, source, "hero", "dash", 10, 0, 0)
	advanceActor(t, source, "hero", 0.5)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewRootMotionCompensation(impl.Config{MaxClips: 6, MaxActors: 8, MaxCachedSamples: 8, MaxScan: 24})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testRootMotionConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 3 {
		t.Fatalf("Generation() after restore = %d, want 3", got)
	}
	if view, ok := fresh.Clip("dash"); !ok || view != (impl.ClipView{Clip: "dash", Version: 1, Stride: 100, Cached: 1, Actors: 1, Revision: 1}) {
		t.Fatalf("Clip(dash) after restore = %+v/%v, want the snapshot clip", view, ok)
	}
	if view, ok := fresh.Actor("hero"); !ok || view != (impl.ActorView{Actor: "hero", Clip: "dash", Version: 1, StartX: 10, X: 50, CapsuleX: 50, Time: 0.5, Steps: 1, Revision: 3}) {
		t.Fatalf("Actor(hero) after restore = %+v/%v, want the snapshot position", view, ok)
	}
	if steps := fresh.Steps("hero"); !slices.Equal(steps, []impl.StepView{{Actor: "hero", Time: 0.5, FromX: 10, ToX: 50, DX: 40, Version: 1, Revision: 3}}) {
		t.Fatalf("Steps(hero) after restore = %+v, want one step", steps)
	}
	if got := fresh.CachedCount(); got != 1 {
		t.Fatalf("CachedCount() after restore = %d, want 1", got)
	}
	sample := sampleMotion(t, fresh, "dash", 0.5)
	if !sample.Cached || sample.DX != 50 || sample.Version != 1 {
		t.Fatalf("RootMotion after restore = %+v, want the cached sample", sample)
	}
	next := advanceActor(t, fresh, "hero", 1.0)
	if next.ToX != 90 || next.DX != 40 || next.Revision != 4 {
		t.Fatalf("Advance after restore = %+v, want the next displacement", next)
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Clips != 1 || stats.Actors != 1 || stats.Advances != 2 || stats.Revision != 4 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRejectsMalformedPayloads(t *testing.T) {
	source := newMotion(t)
	registerClip(t, source, "dash", 1, 100)
	registerActor(t, source, "hero", "dash", 10, 0, 0)
	advanceActor(t, source, "hero", 0.5)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := impl.NewRootMotionCompensation(testRootMotionConfig())
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-root-motion-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := fresh.Actor("hero"); !ok || view.X != 50 || view.CapsuleX != 50 || view.Time != 0.5 || view.Steps != 1 {
			t.Fatalf("Actor(hero) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
		if got := fresh.CachedCount(); got != 1 {
			t.Fatalf("CachedCount() after rejected payload %d = %d, want 1", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := fresh.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 3", got)
	}
	sample := sampleMotion(t, fresh, "dash", 1.0)
	if sample.Cached || sample.DX != 100 {
		t.Fatalf("RootMotion after rejected payloads = %+v, want a fresh sample", sample)
	}
	next := advanceActor(t, fresh, "hero", 1.0)
	if next.Revision != 4 || next.ToX != 90 {
		t.Fatalf("Advance after rejected payloads = %+v, want revision 4", next)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelClipAndActorRegistration(t *testing.T) {
	ledger := newMotion(t)
	const workers = 4
	var wg sync.WaitGroup
	failures := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			if _, err := ledger.RegisterClip(fmt.Sprintf("c-%d", index), 1, int64((index+1)*10)); err != nil {
				failures <- err
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("RegisterClip: %v", err)
	}
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			if _, err := ledger.RegisterActor(fmt.Sprintf("a-%d", index), fmt.Sprintf("c-%d", index), int64(index*10), 0, 0); err != nil {
				failures <- err
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("RegisterActor: %v", err)
	}
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			if _, err := ledger.RootMotion(fmt.Sprintf("c-%d", index), 0.5); err != nil {
				failures <- err
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("RootMotion: %v", err)
	}
	if got := ledger.ClipCount(); got != workers {
		t.Fatalf("ClipCount() = %d, want %d", got, workers)
	}
	if got := ledger.ActorCount(); got != workers {
		t.Fatalf("ActorCount() = %d, want %d", got, workers)
	}
	wantMotionStrings(t, "Clips()", ledger.Clips(), []string{"c-0", "c-1", "c-2", "c-3"})
	wantMotionStrings(t, "Actors()", ledger.Actors(), []string{"a-0", "a-1", "a-2", "a-3"})
	for i := 0; i < workers; i++ {
		view, ok := ledger.Actor(fmt.Sprintf("a-%d", i))
		if !ok || view.Clip != fmt.Sprintf("c-%d", i) || view.Version != 1 || view.Steps != 0 {
			t.Fatalf("Actor(a-%d) = %+v/%v, want a fresh actor", i, view, ok)
		}
	}
	stats := ledger.Stats()
	if stats.Clips != workers || stats.Actors != workers || stats.Motions != workers || stats.Rejected != 0 || stats.Revision != workers*2 {
		t.Fatalf("Stats() = %+v, want four parallel clips and actors", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
