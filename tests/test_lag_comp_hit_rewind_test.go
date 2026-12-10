package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-lag-comp-hit-rewind"
)

func testRewindConfig() impl.Config {
	return impl.Config{
		MaxTargets:   4,
		MaxFrames:    8,
		RewindWindow: 20,
		MaxScan:      16,
	}
}

func newRewind(t *testing.T) *impl.LagCompHitRewind {
	t.Helper()
	return impl.NewLagCompHitRewind(testRewindConfig())
}

func spawnTarget(t *testing.T, ledger *impl.LagCompHitRewind, target string, box impl.Box) impl.TargetView {
	t.Helper()
	view, err := ledger.Spawn(target, box)
	if err != nil {
		t.Fatalf("Spawn(%s): %v", target, err)
	}
	return view
}

func recordTick(t *testing.T, ledger *impl.LagCompHitRewind, tick uint64) impl.FrameView {
	t.Helper()
	view, err := ledger.RecordFrame(tick)
	if err != nil {
		t.Fatalf("RecordFrame(%d): %v", tick, err)
	}
	return view
}

func advanceTick(t *testing.T, ledger *impl.LagCompHitRewind, tick uint64) impl.AdvanceReport {
	t.Helper()
	report, err := ledger.Advance(tick)
	if err != nil {
		t.Fatalf("Advance(%d): %v", tick, err)
	}
	return report
}

func fireShot(t *testing.T, ledger *impl.LagCompHitRewind, shot, target string, tick, generation uint64, aimX, aimY int64) impl.HitReceipt {
	t.Helper()
	receipt, err := ledger.Fire(shot, target, tick, generation, aimX, aimY)
	if err != nil {
		t.Fatalf("Fire(%s, %s, %d, %d): %v", shot, target, tick, generation, err)
	}
	return receipt
}

func beginShot(t *testing.T, ledger *impl.LagCompHitRewind, shot, target string, tick, generation uint64, aimX, aimY int64) impl.FireView {
	t.Helper()
	view, err := ledger.BeginFire(shot, target, tick, generation, aimX, aimY)
	if err != nil {
		t.Fatalf("BeginFire(%s, %s, %d, %d): %v", shot, target, tick, generation, err)
	}
	return view
}

func commitShot(t *testing.T, ledger *impl.LagCompHitRewind, shot string) impl.HitReceipt {
	t.Helper()
	receipt, err := ledger.CommitFire(shot)
	if err != nil {
		t.Fatalf("CommitFire(%s): %v", shot, err)
	}
	return receipt
}

func checkRewindScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d frames, want between 1 and %d", scanned, max)
	}
}

func wantRewindStrings(t *testing.T, what string, got, want []string) {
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

func TestNewLedgerReportsEmptyState(t *testing.T) {
	ledger := impl.NewLagCompHitRewind(testRewindConfig())
	if got := ledger.Config(); got != testRewindConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testRewindConfig())
	}
	if got := ledger.CurrentTick(); got != 0 {
		t.Fatalf("CurrentTick() = %d, want 0", got)
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.Targets(); len(got) != 0 {
		t.Fatalf("Targets() = %v, want none", got)
	}
	if got := ledger.TargetCount(); got != 0 {
		t.Fatalf("TargetCount() = %d, want 0", got)
	}
	if view, ok := ledger.Target("t-1"); ok || view.Target != "" {
		t.Fatalf("Target(t-1) = %+v/%v, want an unknown target", view, ok)
	}
	if got := ledger.Frames(); len(got) != 0 {
		t.Fatalf("Frames() = %v, want none", got)
	}
	if got := ledger.FrameCount(); got != 0 {
		t.Fatalf("FrameCount() = %d, want 0", got)
	}
	if view, ok := ledger.FrameAt(1); ok || view.Tick != 0 {
		t.Fatalf("FrameAt(1) = %+v/%v, want no frame", view, ok)
	}
	if view, ok := ledger.OpenFire(); ok || view.Shot != "" {
		t.Fatalf("OpenFire() = %+v/%v, want no open fire", view, ok)
	}
	if got := ledger.Shots(); len(got) != 0 {
		t.Fatalf("Shots() = %v, want none", got)
	}
	if got := ledger.ShotCount(); got != 0 {
		t.Fatalf("ShotCount() = %d, want 0", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastFrame(); got != (impl.FrameView{}) {
		t.Fatalf("LastFrame() = %+v, want zero", got)
	}
	if got := ledger.LastHit(); got != (impl.HitReceipt{}) {
		t.Fatalf("LastHit() = %+v, want zero", got)
	}
	if got := ledger.LastAdvance(); got != (impl.AdvanceReport{}) {
		t.Fatalf("LastAdvance() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newRewind(t)
	spawnTarget(t, ledger, "t-1", impl.Box{MinX: 0, MinY: 0, MaxX: 10, MaxY: 10})
	spawnTarget(t, ledger, "t-2", impl.Box{MinX: 20, MinY: 20, MaxX: 30, MaxY: 30})
	tight := testRewindConfig()
	tight.MaxTargets = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the tracked targets = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testRewindConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	wide := impl.Config{MaxTargets: 6, MaxFrames: 12, RewindWindow: 30, MaxScan: 24}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if err := ledger.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	noFrames := wide
	noFrames.MaxFrames = 0
	if err := ledger.Configure(noFrames); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no frame capacity = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, wide)
	}
	stats := ledger.Stats()
	if stats.Spawns != 2 || stats.Rejected != 3 || stats.TargetCount != 2 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want two spawns and three rejections", stats)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
}

func TestSpawnAndMoveTargets(t *testing.T) {
	ledger := newRewind(t)
	boxA := impl.Box{MinX: 0, MinY: 0, MaxX: 10, MaxY: 10}
	boxB := impl.Box{MinX: 20, MinY: 20, MaxX: 30, MaxY: 30}
	boxC := impl.Box{MinX: 1, MinY: 1, MaxX: 11, MaxY: 11}
	first := spawnTarget(t, ledger, "t-1", boxA)
	if first != (impl.TargetView{Target: "t-1", Box: boxA, Alive: true, Hits: 0, Revision: 1}) {
		t.Fatalf("Spawn(t-1) = %+v, want the first target at revision 1", first)
	}
	spawnTarget(t, ledger, "t-2", boxB)
	if view, ok := ledger.Target("t-1"); !ok || view != first {
		t.Fatalf("Target(t-1) = %+v/%v, want the spawned target", view, ok)
	}
	wantRewindStrings(t, "Targets()", ledger.Targets(), []string{"t-1", "t-2"})
	if got := ledger.TargetCount(); got != 2 {
		t.Fatalf("TargetCount() = %d, want 2", got)
	}
	if _, err := ledger.Spawn("t-1", boxA); !errors.Is(err, impl.ErrDuplicateTarget) {
		t.Fatalf("repeated Spawn = %v, want ErrDuplicateTarget", err)
	}
	if _, err := ledger.Spawn("", boxA); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Spawn with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.Spawn("t-3", impl.Box{MinX: 5, MinY: 5, MaxX: 4, MaxY: 4}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Spawn with an inverted box = %v, want ErrArgument", err)
	}
	if got := ledger.TargetCount(); got != 2 {
		t.Fatalf("TargetCount() after a rejected spawn = %d, want 2", got)
	}
	moved := spawnTargetMove(t, ledger, "t-1", boxC)
	if moved != (impl.TargetView{Target: "t-1", Box: boxC, Alive: true, Hits: 0, Revision: 3}) {
		t.Fatalf("Move(t-1) = %+v, want the third revision", moved)
	}
	if _, err := ledger.Move("ghost", boxA); !errors.Is(err, impl.ErrUnknownTarget) {
		t.Fatalf("Move for an unknown target = %v, want ErrUnknownTarget", err)
	}
	if _, err := ledger.Move("t-2", impl.Box{MinX: 0, MinY: 0, MaxX: -1, MaxY: 5}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Move with an inverted box = %v, want ErrArgument", err)
	}
	stats := ledger.Stats()
	if stats.Spawns != 2 || stats.Moves != 1 || stats.Rejected != 4 || stats.TargetCount != 2 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want two spawns, one move and four rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func spawnTargetMove(t *testing.T, ledger *impl.LagCompHitRewind, target string, box impl.Box) impl.TargetView {
	t.Helper()
	view, err := ledger.Move(target, box)
	if err != nil {
		t.Fatalf("Move(%s): %v", target, err)
	}
	return view
}

func TestRecordFrameIndexesHistory(t *testing.T) {
	ledger := newRewind(t)
	spawnTarget(t, ledger, "t-1", impl.Box{MinX: 0, MinY: 0, MaxX: 10, MaxY: 10})
	first := recordTick(t, ledger, 10)
	if first != (impl.FrameView{Tick: 10, Generation: 1, Targets: 1, Revision: 2}) {
		t.Fatalf("RecordFrame(10) = %+v, want the first frame at revision 2", first)
	}
	if view, ok := ledger.FrameAt(10); !ok || view != first {
		t.Fatalf("FrameAt(10) = %+v/%v, want the recorded frame", view, ok)
	}
	second := recordTick(t, ledger, 20)
	if second != (impl.FrameView{Tick: 20, Generation: 2, Targets: 1, Revision: 3}) {
		t.Fatalf("RecordFrame(20) = %+v, want the second generation at revision 3", second)
	}
	if got := ledger.Frames(); !slices.Equal(got, []impl.FrameView{first, second}) {
		t.Fatalf("Frames() = %+v, want both frames in tick order", got)
	}
	if got := ledger.FrameCount(); got != 2 {
		t.Fatalf("FrameCount() = %d, want 2", got)
	}
	if got := ledger.CurrentTick(); got != 20 {
		t.Fatalf("CurrentTick() = %d, want 20", got)
	}
	if view, ok := ledger.FrameAt(15); ok || view.Tick != 0 {
		t.Fatalf("FrameAt(15) = %+v/%v, want no frame", view, ok)
	}
	if _, err := ledger.RecordFrame(20); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("repeated tick = %v, want ErrFrameOrder", err)
	}
	if _, err := ledger.RecordFrame(5); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("backwards tick = %v, want ErrFrameOrder", err)
	}
	stats := ledger.Stats()
	if stats.Frames != 2 || stats.Rejected != 2 || stats.FrameCount != 2 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want two frames and two rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestFireUsesHistoricalBox(t *testing.T) {
	ledger := newRewind(t)
	boxA := impl.Box{MinX: 0, MinY: 0, MaxX: 10, MaxY: 10}
	boxB := impl.Box{MinX: 100, MinY: 100, MaxX: 110, MaxY: 110}
	spawnTarget(t, ledger, "t-1", boxA)
	recordTick(t, ledger, 10)
	spawnTargetMove(t, ledger, "t-1", boxB)
	recordTick(t, ledger, 20)
	first := fireShot(t, ledger, "shot-1", "t-1", 10, 1, 5, 5)
	if first != (impl.HitReceipt{Shot: "shot-1", Target: "t-1", Tick: 10, Generation: 1, Hit: true, Scanned: 1, Revision: 5}) {
		t.Fatalf("Fire(shot-1) = %+v, want a hit against the historical box", first)
	}
	second := fireShot(t, ledger, "shot-2", "t-1", 20, 2, 105, 105)
	if second != (impl.HitReceipt{Shot: "shot-2", Target: "t-1", Tick: 20, Generation: 2, Hit: true, Scanned: 1, Revision: 6}) {
		t.Fatalf("Fire(shot-2) = %+v, want a hit against the newer box", second)
	}
	third := fireShot(t, ledger, "shot-3", "t-1", 20, 2, 5, 5)
	if third.Hit || third.Generation != 2 || third.Revision != 7 {
		t.Fatalf("Fire(shot-3) = %+v, want a miss against the newer box", third)
	}
	fourth := fireShot(t, ledger, "shot-4", "t-1", 10, 1, 105, 105)
	if fourth.Hit || fourth.Generation != 1 || fourth.Revision != 8 {
		t.Fatalf("Fire(shot-4) = %+v, want a miss against the historical box", fourth)
	}
	if view, ok := ledger.Shot("shot-1"); !ok || view != first {
		t.Fatalf("Shot(shot-1) = %+v/%v, want the recorded shot", view, ok)
	}
	if _, ok := ledger.Shot("ghost"); ok {
		t.Fatalf("Shot(ghost) reported a recorded shot")
	}
	wantRewindStrings(t, "Shots()", ledger.Shots(), []string{"shot-1", "shot-2", "shot-3", "shot-4"})
	if got := ledger.ShotCount(); got != 4 {
		t.Fatalf("ShotCount() = %d, want 4", got)
	}
	if view, ok := ledger.Target("t-1"); !ok || view.Hits != 2 {
		t.Fatalf("Target(t-1) = %+v/%v, want two hits", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{Targets: 1, Frames: 2, Shots: 4, Hits: 2, Misses: 2, Revision: 8}) {
		t.Fatalf("Summary() = %+v, want four shots over two frames", got)
	}
	stats := ledger.Stats()
	if stats.Shots != 4 || stats.Hits != 2 || stats.Misses != 2 || stats.Rejected != 0 || stats.ShotCount != 4 || stats.Revision != 8 {
		t.Fatalf("Stats() = %+v, want four shots and no rejections", stats)
	}
	if got := ledger.LastHit(); got != fourth {
		t.Fatalf("LastHit() = %+v, want the last shot", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAdvanceDropsFramesOutsideWindow(t *testing.T) {
	ledger := newRewind(t)
	spawnTarget(t, ledger, "t-1", impl.Box{MinX: 0, MinY: 0, MaxX: 10, MaxY: 10})
	recordTick(t, ledger, 10)
	second := recordTick(t, ledger, 20)
	report := advanceTick(t, ledger, 35)
	checkRewindScan(t, report.Scanned, ledger.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.AdvanceReport{From: 20, To: 35, Dropped: 1, Frames: 1, Revision: 4}) {
		t.Fatalf("Advance(35) = %+v, want the older frame dropped at revision 4", report)
	}
	if got := ledger.CurrentTick(); got != 35 {
		t.Fatalf("CurrentTick() = %d, want 35", got)
	}
	if view, ok := ledger.FrameAt(10); ok || view.Tick != 0 {
		t.Fatalf("FrameAt(10) after the advance = %+v/%v, want no frame", view, ok)
	}
	if view, ok := ledger.FrameAt(20); !ok || view != second {
		t.Fatalf("FrameAt(20) after the advance = %+v/%v, want the newer frame", view, ok)
	}
	if got := ledger.Frames(); !slices.Equal(got, []impl.FrameView{second}) {
		t.Fatalf("Frames() = %+v, want only the newer frame", got)
	}
	if got := ledger.FrameCount(); got != 1 {
		t.Fatalf("FrameCount() = %d, want 1", got)
	}
	if _, err := ledger.Advance(35); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("Advance to the current tick = %v, want ErrFrameOrder", err)
	}
	if _, err := ledger.Advance(34); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("Advance backwards = %v, want ErrFrameOrder", err)
	}
	stats := ledger.Stats()
	if stats.Advances != 1 || stats.Rejected != 2 || stats.FrameCount != 1 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want one advance and two rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBeginCommitFireRecordsHit(t *testing.T) {
	ledger := newRewind(t)
	spawnTarget(t, ledger, "t-1", impl.Box{MinX: 0, MinY: 0, MaxX: 10, MaxY: 10})
	recordTick(t, ledger, 10)
	view := beginShot(t, ledger, "shot-1", "t-1", 10, 1, 5, 5)
	if view != (impl.FireView{Shot: "shot-1", Target: "t-1", Tick: 10, Generation: 1, AimX: 5, AimY: 5, Hit: true, Scanned: 1, Revision: 3}) {
		t.Fatalf("BeginFire(shot-1) = %+v, want the captured shot at revision 3", view)
	}
	if got, ok := ledger.OpenFire(); !ok || got != view {
		t.Fatalf("OpenFire() = %+v/%v, want the open shot", got, ok)
	}
	if _, err := ledger.BeginFire("shot-2", "t-1", 10, 1, 5, 5); !errors.Is(err, impl.ErrFireBusy) {
		t.Fatalf("BeginFire while another shot is open = %v, want ErrFireBusy", err)
	}
	receipt := commitShot(t, ledger, "shot-1")
	if receipt != (impl.HitReceipt{Shot: "shot-1", Target: "t-1", Tick: 10, Generation: 1, Hit: true, Scanned: 1, Revision: 4}) {
		t.Fatalf("CommitFire(shot-1) = %+v, want the hit at revision 4", receipt)
	}
	if view, ok := ledger.OpenFire(); ok || view.Shot != "" {
		t.Fatalf("OpenFire() after the commit = %+v/%v, want no open shot", view, ok)
	}
	if view, ok := ledger.Shot("shot-1"); !ok || view != receipt {
		t.Fatalf("Shot(shot-1) = %+v/%v, want the committed shot", view, ok)
	}
	if _, err := ledger.CommitFire("shot-1"); !errors.Is(err, impl.ErrNoOpenFire) {
		t.Fatalf("repeated commit = %v, want ErrNoOpenFire", err)
	}
	stats := ledger.Stats()
	if stats.Begins != 1 || stats.Commits != 1 || stats.Shots != 1 || stats.Hits != 1 || stats.Rejected != 1 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want one committed shot", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{Targets: 1, Frames: 1, Shots: 1, Hits: 1, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want one shot over one frame", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAbortFireDiscardsShot(t *testing.T) {
	ledger := newRewind(t)
	spawnTarget(t, ledger, "t-1", impl.Box{MinX: 0, MinY: 0, MaxX: 10, MaxY: 10})
	recordTick(t, ledger, 10)
	beginShot(t, ledger, "shot-1", "t-1", 10, 1, 5, 5)
	view, err := ledger.AbortFire("shot-1")
	if err != nil {
		t.Fatalf("AbortFire(shot-1): %v", err)
	}
	if view != (impl.FireView{Shot: "shot-1", Target: "t-1", Tick: 10, Generation: 1, AimX: 5, AimY: 5, Hit: true, Aborted: true, Scanned: 1, Revision: 4}) {
		t.Fatalf("AbortFire(shot-1) = %+v, want the shot discarded at revision 4", view)
	}
	if got, ok := ledger.OpenFire(); ok || got.Shot != "" {
		t.Fatalf("OpenFire() after the abort = %+v/%v, want no open shot", got, ok)
	}
	if got := ledger.ShotCount(); got != 0 {
		t.Fatalf("ShotCount() after the abort = %d, want 0", got)
	}
	wantRewindStrings(t, "Shots()", ledger.Shots(), nil)
	if _, err := ledger.CommitFire("shot-1"); !errors.Is(err, impl.ErrNoOpenFire) {
		t.Fatalf("commit after the abort = %v, want ErrNoOpenFire", err)
	}
	beginShot(t, ledger, "shot-1", "t-1", 10, 1, 5, 5)
	if _, err := ledger.AbortFire("other"); !errors.Is(err, impl.ErrFireMismatch) {
		t.Fatalf("abort of another shot = %v, want ErrFireMismatch", err)
	}
	if _, err := ledger.AbortFire("shot-1"); err != nil {
		t.Fatalf("AbortFire(shot-1) again: %v", err)
	}
	stats := ledger.Stats()
	if stats.Begins != 2 || stats.Aborts != 2 || stats.Shots != 0 || stats.Rejected != 2 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want two aborted shots", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedTargetsAndFrames(t *testing.T) {
	ledger := newRewind(t)
	boxA := impl.Box{MinX: 0, MinY: 0, MaxX: 10, MaxY: 10}
	if _, err := ledger.Spawn("", boxA); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Spawn with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.Spawn("t-1", impl.Box{MinX: 10, MinY: 0, MaxX: 0, MaxY: 10}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Spawn with an inverted box = %v, want ErrArgument", err)
	}
	spawnTarget(t, ledger, "t-1", boxA)
	if _, err := ledger.Spawn("t-1", boxA); !errors.Is(err, impl.ErrDuplicateTarget) {
		t.Fatalf("repeated Spawn = %v, want ErrDuplicateTarget", err)
	}
	if _, err := ledger.Move("t-1", impl.Box{MinX: 0, MinY: 0, MaxX: -1, MaxY: 5}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Move with an inverted box = %v, want ErrArgument", err)
	}
	if _, err := ledger.Move("", boxA); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Move with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.Move("ghost", boxA); !errors.Is(err, impl.ErrUnknownTarget) {
		t.Fatalf("Move for an unknown target = %v, want ErrUnknownTarget", err)
	}
	if _, err := ledger.RecordFrame(0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RecordFrame(0) = %v, want ErrArgument", err)
	}
	recordTick(t, ledger, 10)
	if _, err := ledger.RecordFrame(10); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("repeated tick = %v, want ErrFrameOrder", err)
	}
	if _, err := ledger.RecordFrame(5); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("backwards tick = %v, want ErrFrameOrder", err)
	}
	if view, ok := ledger.FrameAt(11); ok || view.Tick != 0 {
		t.Fatalf("FrameAt(11) = %+v/%v, want no frame", view, ok)
	}
	if view, ok := ledger.Target("t-1"); !ok || view.Box != boxA || view.Revision != 1 {
		t.Fatalf("Target(t-1) = %+v/%v, want the accepted box unchanged", view, ok)
	}
	stats := ledger.Stats()
	if stats.Spawns != 1 || stats.Frames != 1 || stats.Rejected != 9 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want one target, one frame and nine rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedFires(t *testing.T) {
	ledger := newRewind(t)
	spawnTarget(t, ledger, "t-1", impl.Box{MinX: 0, MinY: 0, MaxX: 10, MaxY: 10})
	recordTick(t, ledger, 10)
	if _, err := ledger.Fire("", "t-1", 10, 1, 0, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Fire with an empty shot = %v, want ErrArgument", err)
	}
	if _, err := ledger.Fire("shot", "ghost", 10, 1, 0, 0); !errors.Is(err, impl.ErrUnknownTarget) {
		t.Fatalf("Fire for an unknown target = %v, want ErrUnknownTarget", err)
	}
	if _, err := ledger.Fire("shot", "t-1", 9, 1, 0, 0); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("Fire on a tick without a frame = %v, want ErrNoFrame", err)
	}
	if _, err := ledger.Fire("shot", "t-1", 10, 0, 0, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Fire with generation zero = %v, want ErrArgument", err)
	}
	accepted := fireShot(t, ledger, "shot", "t-1", 10, 1, 0, 0)
	if !accepted.Hit || accepted.Revision != 3 {
		t.Fatalf("Fire(shot) = %+v, want an accepted hit at revision 3", accepted)
	}
	if _, err := ledger.Fire("shot", "t-1", 10, 1, 0, 0); !errors.Is(err, impl.ErrDuplicateShot) {
		t.Fatalf("repeated shot = %v, want ErrDuplicateShot", err)
	}
	beginShot(t, ledger, "shot-2", "t-1", 10, 1, 0, 0)
	if _, err := ledger.BeginFire("shot-2", "t-1", 10, 1, 0, 0); !errors.Is(err, impl.ErrFireBusy) {
		t.Fatalf("BeginFire while another shot is open = %v, want ErrFireBusy", err)
	}
	if _, err := ledger.AbortFire("shot-2"); err != nil {
		t.Fatalf("AbortFire(shot-2): %v", err)
	}
	stats := ledger.Stats()
	if stats.Shots != 1 || stats.Begins != 1 || stats.Aborts != 1 || stats.Rejected != 6 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want one recorded shot and six rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectTwoPhaseMisuse(t *testing.T) {
	ledger := newRewind(t)
	spawnTarget(t, ledger, "t-1", impl.Box{MinX: 0, MinY: 0, MaxX: 10, MaxY: 10})
	recordTick(t, ledger, 10)
	if _, err := ledger.CommitFire("shot"); !errors.Is(err, impl.ErrNoOpenFire) {
		t.Fatalf("commit without an open shot = %v, want ErrNoOpenFire", err)
	}
	if _, err := ledger.AbortFire("shot"); !errors.Is(err, impl.ErrNoOpenFire) {
		t.Fatalf("abort without an open shot = %v, want ErrNoOpenFire", err)
	}
	if _, err := ledger.BeginFire("", "t-1", 10, 1, 0, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginFire with an empty shot = %v, want ErrArgument", err)
	}
	if _, err := ledger.BeginFire("shot", "ghost", 10, 1, 0, 0); !errors.Is(err, impl.ErrUnknownTarget) {
		t.Fatalf("BeginFire for an unknown target = %v, want ErrUnknownTarget", err)
	}
	if _, err := ledger.BeginFire("shot", "t-1", 9, 1, 0, 0); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("BeginFire on a tick without a frame = %v, want ErrNoFrame", err)
	}
	view := beginShot(t, ledger, "shot", "t-1", 10, 1, 0, 0)
	if view.Revision != 3 {
		t.Fatalf("BeginFire(shot) revision = %d, want 3", view.Revision)
	}
	if _, err := ledger.CommitFire("other"); !errors.Is(err, impl.ErrFireMismatch) {
		t.Fatalf("commit of another shot = %v, want ErrFireMismatch", err)
	}
	if _, err := ledger.AbortFire("other"); !errors.Is(err, impl.ErrFireMismatch) {
		t.Fatalf("abort of another shot = %v, want ErrFireMismatch", err)
	}
	receipt := commitShot(t, ledger, "shot")
	if receipt.Revision != 4 || !receipt.Hit {
		t.Fatalf("CommitFire(shot) = %+v, want the hit at revision 4", receipt)
	}
	stats := ledger.Stats()
	if stats.Begins != 1 || stats.Commits != 1 || stats.Shots != 1 || stats.Rejected != 7 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want one commit and seven rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTargetAndFrameQuotas(t *testing.T) {
	cfg := impl.Config{MaxTargets: 2, MaxFrames: 2, RewindWindow: 20, MaxScan: 16}
	ledger := impl.NewLagCompHitRewind(cfg)
	spawnTarget(t, ledger, "t-1", impl.Box{MinX: 0, MinY: 0, MaxX: 10, MaxY: 10})
	spawnTarget(t, ledger, "t-2", impl.Box{MinX: 20, MinY: 20, MaxX: 30, MaxY: 30})
	if _, err := ledger.Spawn("t-3", impl.Box{MinX: 40, MinY: 40, MaxX: 50, MaxY: 50}); !errors.Is(err, impl.ErrTargetLimit) {
		t.Fatalf("Spawn past the target capacity = %v, want ErrTargetLimit", err)
	}
	recordTick(t, ledger, 10)
	recordTick(t, ledger, 20)
	third := recordTick(t, ledger, 30)
	if third.Generation != 3 || third.Tick != 30 {
		t.Fatalf("RecordFrame(30) = %+v, want the third generation", third)
	}
	if got := ledger.FrameCount(); got != 2 {
		t.Fatalf("FrameCount() = %d, want the frame capacity to hold", got)
	}
	if view, ok := ledger.FrameAt(10); ok || view.Tick != 0 {
		t.Fatalf("FrameAt(10) = %+v/%v, want the oldest frame evicted", view, ok)
	}
	second := recordTick(t, ledger, 40)
	if second.Generation != 4 || second.Revision != 6 {
		t.Fatalf("RecordFrame(40) = %+v, want a fourth generation at revision 6", second)
	}
	boxC := impl.Box{MinX: 21, MinY: 21, MaxX: 31, MaxY: 31}
	if _, err := ledger.Move("t-2", boxC); err != nil {
		t.Fatalf("Move(t-2): %v", err)
	}
	tick, generation := uint64(40), second.Generation
	receipt := fireShot(t, ledger, "shot-1", "t-2", tick, generation, 25, 25)
	if !receipt.Hit || receipt.Generation != generation || receipt.Revision != 8 {
		t.Fatalf("Fire(shot-1) = %+v, want a hit at revision 8", receipt)
	}
	if got := ledger.LastFrame(); got != second {
		t.Fatalf("LastFrame() = %+v, want %+v", got, second)
	}
	stats := ledger.Stats()
	if stats.Spawns != 2 || stats.Frames != 4 || stats.Rejected != 1 || stats.FrameCount != 2 || stats.Revision != 8 {
		t.Fatalf("Stats() = %+v, want four frames under a two-frame capacity", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRewindScanBudget(t *testing.T) {
	ledger := newRewind(t)
	spawnTarget(t, ledger, "t-1", impl.Box{MinX: 0, MinY: 0, MaxX: 10, MaxY: 10})
	spawnTarget(t, ledger, "t-2", impl.Box{MinX: 20, MinY: 20, MaxX: 30, MaxY: 30})
	spawnTarget(t, ledger, "t-3", impl.Box{MinX: 40, MinY: 40, MaxX: 50, MaxY: 50})
	recordTick(t, ledger, 10)
	receipt := fireShot(t, ledger, "shot-1", "t-1", 10, 1, 5, 5)
	checkRewindScan(t, receipt.Scanned, ledger.Config().MaxScan)
	view := beginShot(t, ledger, "shot-2", "t-2", 10, 1, 25, 25)
	checkRewindScan(t, view.Scanned, ledger.Config().MaxScan)
	committed := commitShot(t, ledger, "shot-2")
	checkRewindScan(t, committed.Scanned, ledger.Config().MaxScan)
	advanced := advanceTick(t, ledger, 15)
	checkRewindScan(t, advanced.Scanned, ledger.Config().MaxScan)
	if got := ledger.Stats().Scanned; got != advanced.Scanned {
		t.Fatalf("Stats().Scanned = %d, want the last operation's %d", got, advanced.Scanned)
	}
	if got := ledger.Generation(); got != 8 {
		t.Fatalf("Generation() = %d, want 8", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	ledger := newRewind(t)
	boxA := impl.Box{MinX: 0, MinY: 0, MaxX: 10, MaxY: 10}
	boxB := impl.Box{MinX: 20, MinY: 20, MaxX: 30, MaxY: 30}
	boxC := impl.Box{MinX: 100, MinY: 100, MaxX: 110, MaxY: 110}
	spawnTarget(t, ledger, "t-1", boxA)
	spawnTarget(t, ledger, "t-2", boxB)
	first := recordTick(t, ledger, 10)
	spawnTargetMove(t, ledger, "t-1", boxC)
	second := recordTick(t, ledger, 20)
	shot := fireShot(t, ledger, "shot-1", "t-1", 10, first.Generation, 5, 5)
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewLagCompHitRewind(impl.Config{MaxTargets: 9, MaxFrames: 9, RewindWindow: 40, MaxScan: 40})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testRewindConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.CurrentTick(); got != 20 {
		t.Fatalf("CurrentTick() after restore = %d, want 20", got)
	}
	if got := fresh.Generation(); got != 6 {
		t.Fatalf("Generation() after restore = %d, want 6", got)
	}
	wantRewindStrings(t, "Targets() after restore", fresh.Targets(), []string{"t-1", "t-2"})
	if view, ok := fresh.Target("t-1"); !ok || view.Box != boxC || view.Hits != 1 {
		t.Fatalf("Target(t-1) after restore = %+v/%v, want the moved box and one hit", view, ok)
	}
	if got := fresh.FrameCount(); got != 2 {
		t.Fatalf("FrameCount() after restore = %d, want 2", got)
	}
	if view, ok := fresh.FrameAt(10); !ok || view != first {
		t.Fatalf("FrameAt(10) after restore = %+v/%v, want the first frame", view, ok)
	}
	if view, ok := fresh.Shot("shot-1"); !ok || view != shot {
		t.Fatalf("Shot(shot-1) after restore = %+v/%v, want the recorded shot", view, ok)
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Shots != 1 || stats.Frames != 2 || stats.Revision != 6 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	third := recordTick(t, fresh, 30)
	if third.Generation != 3 || third.Revision != 7 {
		t.Fatalf("RecordFrame(30) after restore = %+v, want the next generation", third)
	}
	next := fireShot(t, fresh, "shot-2", "t-1", 20, second.Generation, 105, 105)
	if !next.Hit || next.Revision != 8 {
		t.Fatalf("Fire(shot-2) after restore = %+v, want a hit at revision 8", next)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-rewind-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.Generation(); got != 8 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 8", i, got)
		}
		if got := fresh.ShotCount(); got != 2 {
			t.Fatalf("ShotCount() after rejected payload %d = %d, want 2", i, got)
		}
		if got := fresh.FrameCount(); got != 3 {
			t.Fatalf("FrameCount() after rejected payload %d = %d, want 3", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelFiresOnDistinctShots(t *testing.T) {
	ledger := newRewind(t)
	for i := 0; i < 4; i++ {
		base := int64(i * 10)
		spawnTarget(t, ledger, fmt.Sprintf("t-%d", i), impl.Box{MinX: base, MinY: 0, MaxX: base + 10, MaxY: 10})
	}
	recordTick(t, ledger, 10)
	var wg sync.WaitGroup
	failures := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			base := int64(index * 10)
			if _, err := ledger.Fire(fmt.Sprintf("shot-%d", index), fmt.Sprintf("t-%d", index), 10, 1, base+1, 1); err != nil {
				failures <- err
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Fire: %v", err)
	}
	stats := ledger.Stats()
	if stats.Shots != 4 || stats.Hits != 4 || stats.Rejected != 0 || stats.ShotCount != 4 || stats.Revision != 9 {
		t.Fatalf("Stats() = %+v, want four accepted parallel shots", stats)
	}
	for i := 0; i < 4; i++ {
		if _, ok := ledger.Shot(fmt.Sprintf("shot-%d", i)); !ok {
			t.Fatalf("Shot(shot-%d) was not recorded", i)
		}
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
