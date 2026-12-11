package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch69-go-game-gbuffer-channel-pack"
)

func testLayoutLimits() impl.LayoutLimits {
	return impl.LayoutLimits{
		MaxPasses:           6,
		MaxPlanes:           8,
		MaxPins:             2,
		MaxBitsPerPlane:     32,
		MaxComparePerCommit: 18,
	}
}

func openTestPass(t *testing.T, l *impl.LayoutPlaneLedger, id string, planes int) impl.PassView {
	t.Helper()
	view, err := l.OpenPass(id, planes)
	if err != nil {
		t.Fatalf("OpenPass(%q,%d): %v", id, planes, err)
	}
	return view
}

func stageTestPlane(t *testing.T, l *impl.LayoutPlaneLedger, id, plane string, bits int) impl.PlaneView {
	t.Helper()
	view, err := l.StagePlane(id, plane, bits)
	if err != nil {
		t.Fatalf("StagePlane(%q,%q,%d): %v", id, plane, bits, err)
	}
	return view
}

func commitTestPass(t *testing.T, l *impl.LayoutPlaneLedger, id string) impl.LayoutView {
	t.Helper()
	layout, err := l.CommitLayout(id)
	if err != nil {
		t.Fatalf("CommitLayout(%q): %v", id, err)
	}
	return layout
}

func TestApplyLimitsAdoptsLayoutBudget(t *testing.T) {
	l := impl.NewLayoutPlaneLedger(testLayoutLimits())
	want := impl.LayoutLimits{
		MaxPasses:           9,
		MaxPlanes:           12,
		MaxPins:             3,
		MaxBitsPerPlane:     24,
		MaxComparePerCommit: 20,
	}
	if err := l.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := l.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	if stats := l.Stats(); stats.Passes != 0 || stats.Stages != 0 || stats.Commits != 0 {
		t.Fatalf("Stats() = %+v, want an empty ledger", stats)
	}
	if _, ok := l.PassInfo("ghost"); ok {
		t.Fatal("PassInfo reports an unknown pass")
	}
	if _, ok := l.PlaneInfo("ghost", "albedo"); ok {
		t.Fatal("PlaneInfo reports a plane of an unknown pass")
	}
}

func TestApplyLimitsRejectsInvalidBudget(t *testing.T) {
	l := impl.NewLayoutPlaneLedger(testLayoutLimits())
	bad := []impl.LayoutLimits{
		{MaxPasses: 0, MaxPlanes: 1, MaxPins: 1, MaxBitsPerPlane: 1, MaxComparePerCommit: 1},
		{MaxPasses: 1, MaxPlanes: 0, MaxPins: 1, MaxBitsPerPlane: 1, MaxComparePerCommit: 1},
		{MaxPasses: 1, MaxPlanes: 1, MaxPins: 0, MaxBitsPerPlane: 1, MaxComparePerCommit: 1},
		{MaxPasses: 1, MaxPlanes: 1, MaxPins: 1, MaxBitsPerPlane: 0, MaxComparePerCommit: 1},
		{MaxPasses: 1, MaxPlanes: 1, MaxPins: 1, MaxBitsPerPlane: 1, MaxComparePerCommit: 0},
	}
	for i, limits := range bad {
		if err := l.ApplyLimits(limits); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("ApplyLimits(%d) = %v, want ErrInvalidArgument", i, err)
		}
	}
	if got := l.Limits(); got != testLayoutLimits() {
		t.Fatalf("Limits() = %+v, want the original bounds %+v", got, testLayoutLimits())
	}
}

func TestOpenPassReportsDraftStage(t *testing.T) {
	l := impl.NewLayoutPlaneLedger(testLayoutLimits())
	view := openTestPass(t, l, "gbuffer", 4)
	if view.PassID != "gbuffer" || view.Stage != impl.PassDrafting || view.PlaneLimit != 4 {
		t.Fatalf("OpenPass = %+v, want a drafting pass with a four plane limit", view)
	}
	if view.LayoutGeneration != 0 || view.DraftPlanes != 0 || view.ActivePlanes != 0 || view.TotalBits != 0 || view.Pins != 0 {
		t.Fatalf("OpenPass = %+v, want a fresh pass without layout or pins", view)
	}
	stored, ok := l.PassInfo("gbuffer")
	if !ok || stored != view {
		t.Fatalf("PassInfo = %+v/%v, want the opened pass", stored, ok)
	}
	if list := l.ListPasses(); len(list) != 1 || list[0].PassID != "gbuffer" {
		t.Fatalf("ListPasses() = %+v, want one pass", list)
	}
	if stats := l.Stats(); stats.Passes != 1 || stats.Opens != 1 {
		t.Fatalf("Stats() = %+v, want one opened pass", stats)
	}
}

func TestStagePlaneAssignsOffsets(t *testing.T) {
	l := impl.NewLayoutPlaneLedger(testLayoutLimits())
	openTestPass(t, l, "gbuffer", 4)
	albedo := stageTestPlane(t, l, "gbuffer", "albedo", 8)
	if albedo.Plane != "albedo" || albedo.Position != 0 || albedo.Bits != 8 || albedo.Offset != 0 || !albedo.Staged {
		t.Fatalf("StagePlane = %+v, want albedo first at offset zero", albedo)
	}
	normal := stageTestPlane(t, l, "gbuffer", "normal", 16)
	if normal.Position != 1 || normal.Offset != 8 {
		t.Fatalf("StagePlane = %+v, want normal second at offset eight", normal)
	}
	rough := stageTestPlane(t, l, "gbuffer", "rough", 8)
	if rough.Position != 2 || rough.Offset != 24 {
		t.Fatalf("StagePlane = %+v, want rough third at offset twenty-four", rough)
	}
	stored, ok := l.PlaneInfo("gbuffer", "albedo")
	if !ok || stored != albedo {
		t.Fatalf("PlaneInfo = %+v/%v, want the staged albedo plane", stored, ok)
	}
	planes, err := l.DraftPlanes("gbuffer")
	if err != nil || len(planes) != 3 || planes[0].Plane != "albedo" || planes[2].Plane != "rough" {
		t.Fatalf("DraftPlanes = %+v/%v, want three planes in staging order", planes, err)
	}
	if stats := l.Stats(); stats.Stages != 3 {
		t.Fatalf("Stats() = %+v, want three staged planes", stats)
	}
}

func TestSetBitsAndMoveReorderDraft(t *testing.T) {
	l := impl.NewLayoutPlaneLedger(testLayoutLimits())
	openTestPass(t, l, "gbuffer", 4)
	stageTestPlane(t, l, "gbuffer", "albedo", 8)
	stageTestPlane(t, l, "gbuffer", "normal", 16)
	stageTestPlane(t, l, "gbuffer", "rough", 8)
	widened, err := l.SetPlaneBits("gbuffer", "normal", 24)
	if err != nil {
		t.Fatalf("SetPlaneBits: %v", err)
	}
	if widened.Bits != 24 || widened.Offset != 8 {
		t.Fatalf("SetPlaneBits = %+v, want 24 bits at offset eight", widened)
	}
	if rough, ok := l.PlaneInfo("gbuffer", "rough"); !ok || rough.Offset != 32 {
		t.Fatalf("PlaneInfo(rough) = %+v/%v, want offset thirty-two after the widening", rough, ok)
	}
	view, err := l.MovePlane("gbuffer", "rough", 0)
	if err != nil {
		t.Fatalf("MovePlane: %v", err)
	}
	if view.DraftPlanes != 3 {
		t.Fatalf("MovePlane = %+v, want three drafted planes", view)
	}
	moved, ok := l.PlaneInfo("gbuffer", "rough")
	if !ok || moved.Position != 0 || moved.Offset != 0 {
		t.Fatalf("PlaneInfo(rough) = %+v/%v, want rough moved to offset zero", moved, ok)
	}
	if albedo, ok := l.PlaneInfo("gbuffer", "albedo"); !ok || albedo.Position != 1 || albedo.Offset != 8 {
		t.Fatalf("PlaneInfo(albedo) = %+v/%v, want albedo shifted to offset eight", albedo, ok)
	}
	if normal, ok := l.PlaneInfo("gbuffer", "normal"); !ok || normal.Position != 2 || normal.Offset != 16 {
		t.Fatalf("PlaneInfo(normal) = %+v/%v, want normal shifted to offset sixteen", normal, ok)
	}
}

func TestCommitPublishesLayoutGeneration(t *testing.T) {
	l := impl.NewLayoutPlaneLedger(testLayoutLimits())
	openTestPass(t, l, "gbuffer", 4)
	stageTestPlane(t, l, "gbuffer", "albedo", 8)
	stageTestPlane(t, l, "gbuffer", "normal", 8)
	first := commitTestPass(t, l, "gbuffer")
	if first.Generation != 1 || first.Planes != 2 || first.TotalBits != 16 || first.Pins != 0 {
		t.Fatalf("CommitLayout = %+v, want generation one with two eight-bit planes", first)
	}
	if first.Compared < 1 || first.Compared > testLayoutLimits().MaxComparePerCommit {
		t.Fatalf("CommitLayout compared %d planes, want 1..%d", first.Compared, testLayoutLimits().MaxComparePerCommit)
	}
	view, ok := l.PassInfo("gbuffer")
	if !ok || view.Stage != impl.PassActive || view.LayoutGeneration != 1 || view.ActivePlanes != 2 || view.TotalBits != 16 || view.DraftPlanes != 2 {
		t.Fatalf("PassInfo = %+v/%v, want the committed layout with its working draft", view, ok)
	}
	active, ok := l.ActiveLayout("gbuffer")
	if !ok || active.Generation != 1 || active.Planes != 2 || active.TotalBits != 16 {
		t.Fatalf("ActiveLayout = %+v/%v, want generation one with 16 bits", active, ok)
	}
	if generation, ok := l.LayoutGeneration("gbuffer"); !ok || generation != 1 {
		t.Fatalf("LayoutGeneration = %d/%v, want 1", generation, ok)
	}
	if total, ok := l.TotalBits("gbuffer"); !ok || total != 16 {
		t.Fatalf("TotalBits = %d/%v, want 16", total, ok)
	}
	stageTestPlane(t, l, "gbuffer", "rough", 4)
	second := commitTestPass(t, l, "gbuffer")
	if second.Generation != 2 || second.Planes != 3 || second.TotalBits != 20 {
		t.Fatalf("second CommitLayout = %+v, want generation two with 20 bits", second)
	}
	if stats := l.Stats(); stats.Commits != 2 {
		t.Fatalf("Stats() = %+v, want two commits", stats)
	}
}

func TestRollbackDraftRestoresActive(t *testing.T) {
	l := impl.NewLayoutPlaneLedger(testLayoutLimits())
	openTestPass(t, l, "gbuffer", 4)
	stageTestPlane(t, l, "gbuffer", "albedo", 8)
	commitTestPass(t, l, "gbuffer")
	stageTestPlane(t, l, "gbuffer", "normal", 16)
	if view, ok := l.PassInfo("gbuffer"); !ok || view.DraftPlanes != 2 {
		t.Fatalf("PassInfo = %+v/%v, want two drafted planes before the rollback", view, ok)
	}
	rolled, err := l.RollbackDraft("gbuffer")
	if err != nil {
		t.Fatalf("RollbackDraft: %v", err)
	}
	if rolled.DraftPlanes != 1 || rolled.Stage != impl.PassActive || rolled.LayoutGeneration != 1 {
		t.Fatalf("RollbackDraft = %+v, want the active layout restored as the draft", rolled)
	}
	planes, err := l.DraftPlanes("gbuffer")
	if err != nil || len(planes) != 1 || planes[0].Plane != "albedo" {
		t.Fatalf("DraftPlanes = %+v/%v, want only the active plane", planes, err)
	}
	if active, ok := l.ActiveLayout("gbuffer"); !ok || active.Planes != 1 || active.TotalBits != 8 {
		t.Fatalf("ActiveLayout = %+v/%v, want the untouched active layout", active, ok)
	}
	if stats := l.Stats(); stats.Rollbacks != 1 {
		t.Fatalf("Stats() = %+v, want one rollback", stats)
	}
}

func TestStageRejectsDuplicateAndBadBits(t *testing.T) {
	l := impl.NewLayoutPlaneLedger(testLayoutLimits())
	openTestPass(t, l, "gbuffer", 4)
	if _, err := l.StagePlane("gbuffer", "", 8); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty plane name = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.StagePlane("gbuffer", "albedo", 0); !errors.Is(err, impl.ErrPlaneBits) {
		t.Fatalf("zero bit width = %v, want ErrPlaneBits", err)
	}
	if _, err := l.StagePlane("gbuffer", "albedo", 33); !errors.Is(err, impl.ErrPlaneBits) {
		t.Fatalf("bit width over the limit = %v, want ErrPlaneBits", err)
	}
	stageTestPlane(t, l, "gbuffer", "albedo", 8)
	if _, err := l.StagePlane("gbuffer", "albedo", 16); !errors.Is(err, impl.ErrPlaneExists) {
		t.Fatalf("duplicate plane = %v, want ErrPlaneExists", err)
	}
	if _, err := l.StagePlane("ghost", "albedo", 8); !errors.Is(err, impl.ErrPassMissing) {
		t.Fatalf("stage on an unknown pass = %v, want ErrPassMissing", err)
	}
	if stats := l.Stats(); stats.Stages != 1 || stats.Rejected != 5 {
		t.Fatalf("Stats() = %+v, want one staged plane and five rejections", stats)
	}
}

func TestCommitRejectsEmptyAndPinnedPass(t *testing.T) {
	l := impl.NewLayoutPlaneLedger(testLayoutLimits())
	openTestPass(t, l, "gbuffer", 4)
	if _, err := l.CommitLayout("gbuffer"); !errors.Is(err, impl.ErrLayoutEmpty) {
		t.Fatalf("commit without planes = %v, want ErrLayoutEmpty", err)
	}
	stageTestPlane(t, l, "gbuffer", "albedo", 8)
	commitTestPass(t, l, "gbuffer")
	pinned, err := l.PinLayout("gbuffer")
	if err != nil {
		t.Fatalf("PinLayout: %v", err)
	}
	if pinned.Pins != 1 {
		t.Fatalf("PinLayout = %+v, want one pin", pinned)
	}
	stageTestPlane(t, l, "gbuffer", "normal", 8)
	if _, err := l.CommitLayout("gbuffer"); !errors.Is(err, impl.ErrLayoutPinned) {
		t.Fatalf("commit while pinned = %v, want ErrLayoutPinned", err)
	}
	if err := l.ClosePass("gbuffer"); !errors.Is(err, impl.ErrLayoutPinned) {
		t.Fatalf("close while pinned = %v, want ErrLayoutPinned", err)
	}
	if remaining, err := l.UnpinLayout("gbuffer"); err != nil || remaining != 0 {
		t.Fatalf("UnpinLayout = %d/%v, want zero readers left", remaining, err)
	}
	if view, ok := l.PassInfo("gbuffer"); !ok || view.Stage != impl.PassActive {
		t.Fatalf("PassInfo = %+v/%v, want the pass active after the last unpin", view, ok)
	}
	second := commitTestPass(t, l, "gbuffer")
	if second.Generation != 2 || second.Planes != 2 {
		t.Fatalf("CommitLayout after unpinning = %+v, want generation two with two planes", second)
	}
	if stats := l.Stats(); stats.Commits != 2 || stats.Pins != 1 || stats.Unpins != 1 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want two commits, one pin, one unpin and three rejections", stats)
	}
}

func TestPinAndUnpinBalance(t *testing.T) {
	l := impl.NewLayoutPlaneLedger(testLayoutLimits())
	openTestPass(t, l, "gbuffer", 4)
	if _, err := l.PinLayout("gbuffer"); !errors.Is(err, impl.ErrPassState) {
		t.Fatalf("pin before the first commit = %v, want ErrPassState", err)
	}
	stageTestPlane(t, l, "gbuffer", "albedo", 8)
	commitTestPass(t, l, "gbuffer")
	first, err := l.PinLayout("gbuffer")
	if err != nil || first.Pins != 1 {
		t.Fatalf("first PinLayout = %+v/%v, want one pin", first, err)
	}
	if view, ok := l.PassInfo("gbuffer"); !ok || view.Stage != impl.PassPinned || view.Pins != 1 {
		t.Fatalf("PassInfo = %+v/%v, want the pinned stage", view, ok)
	}
	second, err := l.PinLayout("gbuffer")
	if err != nil || second.Pins != 2 {
		t.Fatalf("second PinLayout = %+v/%v, want two pins", second, err)
	}
	if remaining, err := l.UnpinLayout("gbuffer"); err != nil || remaining != 1 {
		t.Fatalf("first UnpinLayout = %d/%v, want one reader left", remaining, err)
	}
	if remaining, err := l.UnpinLayout("gbuffer"); err != nil || remaining != 0 {
		t.Fatalf("second UnpinLayout = %d/%v, want no reader left", remaining, err)
	}
	if view, ok := l.PassInfo("gbuffer"); !ok || view.Stage != impl.PassActive {
		t.Fatalf("PassInfo = %+v/%v, want the pass active again", view, ok)
	}
	if _, err := l.UnpinLayout("gbuffer"); !errors.Is(err, impl.ErrPinBalance) {
		t.Fatalf("unpin without a reader = %v, want ErrPinBalance", err)
	}
	if stats := l.Stats(); stats.Pins != 2 || stats.Unpins != 2 {
		t.Fatalf("Stats() = %+v, want two pins and two unpins", stats)
	}
}

func TestPassAndPlaneCaps(t *testing.T) {
	limits := testLayoutLimits()
	limits.MaxPasses = 2
	limits.MaxPlanes = 2
	l := impl.NewLayoutPlaneLedger(limits)
	openTestPass(t, l, "a", 2)
	openTestPass(t, l, "b", 2)
	if _, err := l.OpenPass("c", 2); !errors.Is(err, impl.ErrPassCap) {
		t.Fatalf("pass over the cap = %v, want ErrPassCap", err)
	}
	stageTestPlane(t, l, "a", "plane-1", 8)
	stageTestPlane(t, l, "a", "plane-2", 8)
	if _, err := l.StagePlane("a", "plane-3", 8); !errors.Is(err, impl.ErrPlaneCap) {
		t.Fatalf("plane over the declared plan = %v, want ErrPlaneCap", err)
	}
	if stats := l.Stats(); stats.Passes != 2 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want two passes and two rejections", stats)
	}

	planCapped := impl.NewLayoutPlaneLedger(limits)
	if _, err := planCapped.OpenPass("wide", 3); !errors.Is(err, impl.ErrPlaneCap) {
		t.Fatalf("plane plan over the cap = %v, want ErrPlaneCap", err)
	}
	if _, err := planCapped.OpenPass("zero", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty plane plan = %v, want ErrInvalidArgument", err)
	}
}

func TestPinCapAndCommitCompareBudget(t *testing.T) {
	limits := testLayoutLimits()
	limits.MaxPins = 1
	limits.MaxComparePerCommit = 3
	l := impl.NewLayoutPlaneLedger(limits)
	openTestPass(t, l, "gbuffer", 4)
	stageTestPlane(t, l, "gbuffer", "albedo", 8)
	stageTestPlane(t, l, "gbuffer", "normal", 8)
	first := commitTestPass(t, l, "gbuffer")
	if first.Compared < 1 || first.Compared > limits.MaxComparePerCommit {
		t.Fatalf("CommitLayout compared %d planes, want 1..%d", first.Compared, limits.MaxComparePerCommit)
	}
	if _, err := l.PinLayout("gbuffer"); err != nil {
		t.Fatalf("PinLayout: %v", err)
	}
	if _, err := l.PinLayout("gbuffer"); !errors.Is(err, impl.ErrPinCap) {
		t.Fatalf("pin over the cap = %v, want ErrPinCap", err)
	}
	if _, err := l.UnpinLayout("gbuffer"); err != nil {
		t.Fatalf("UnpinLayout: %v", err)
	}
	second := commitTestPass(t, l, "gbuffer")
	if second.Compared < 1 || second.Compared > limits.MaxComparePerCommit {
		t.Fatalf("second CommitLayout compared %d planes, want 1..%d", second.Compared, limits.MaxComparePerCommit)
	}
	if stats := l.Stats(); stats.Pins != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one pin and one rejection", stats)
	}
}

func TestSealAndLoadRestoresDraftAndPins(t *testing.T) {
	l := impl.NewLayoutPlaneLedger(testLayoutLimits())
	openTestPass(t, l, "gbuffer", 4)
	stageTestPlane(t, l, "gbuffer", "albedo", 8)
	stageTestPlane(t, l, "gbuffer", "normal", 16)
	commitTestPass(t, l, "gbuffer")
	stageTestPlane(t, l, "gbuffer", "rough", 8)
	if _, err := l.PinLayout("gbuffer"); err != nil {
		t.Fatalf("PinLayout: %v", err)
	}
	openTestPass(t, l, "hud", 2)
	stageTestPlane(t, l, "hud", "tint", 4)

	data, err := l.SealState()
	if err != nil {
		t.Fatalf("SealState: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("SealState returned an empty payload")
	}
	restored := impl.NewLayoutPlaneLedger(testLayoutLimits())
	openTestPass(t, restored, "ghost", 1)
	if err := restored.LoadState(data); err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if _, ok := restored.PassInfo("ghost"); ok {
		t.Fatal("LoadState kept a pass that was not sealed")
	}
	if got := restored.Limits(); got != testLayoutLimits() {
		t.Fatalf("Limits() after load = %+v, want the sealed bounds", got)
	}
	gbuffer, ok := restored.PassInfo("gbuffer")
	if !ok || gbuffer.LayoutGeneration != 1 || gbuffer.Stage != impl.PassPinned {
		t.Fatalf("PassInfo(gbuffer) after load = %+v/%v, want the pinned generation one", gbuffer, ok)
	}
	if gbuffer.DraftPlanes != 3 || gbuffer.ActivePlanes != 2 || gbuffer.TotalBits != 24 || gbuffer.Pins != 1 {
		t.Fatalf("PassInfo(gbuffer) after load = %+v, want the sealed draft, layout and pin", gbuffer)
	}
	planes, err := restored.DraftPlanes("gbuffer")
	if err != nil || len(planes) != 3 || planes[2].Plane != "rough" {
		t.Fatalf("DraftPlanes(gbuffer) after load = %+v/%v, want the sealed draft", planes, err)
	}
	if hud, ok := restored.PassInfo("hud"); !ok || hud.LayoutGeneration != 0 || hud.DraftPlanes != 1 {
		t.Fatalf("PassInfo(hud) after load = %+v/%v, want the drafting pass", hud, ok)
	}
	if remaining, err := restored.UnpinLayout("gbuffer"); err != nil || remaining != 0 {
		t.Fatalf("UnpinLayout after load = %d/%v, want zero readers left", remaining, err)
	}
	published := commitTestPass(t, restored, "gbuffer")
	if published.Generation != 2 || published.Planes != 3 || published.TotalBits != 32 {
		t.Fatalf("CommitLayout after load = %+v, want generation two with 32 bits", published)
	}
	if stats := restored.Stats(); stats.Passes != 2 || stats.Commits != 2 || stats.Stages != 4 {
		t.Fatalf("Stats() after load = %+v, want two passes, two commits and four staged planes", stats)
	}
}

func TestLoadRejectsCorruptStateAtomically(t *testing.T) {
	l := impl.NewLayoutPlaneLedger(testLayoutLimits())
	openTestPass(t, l, "gbuffer", 4)
	stageTestPlane(t, l, "gbuffer", "albedo", 8)
	commitTestPass(t, l, "gbuffer")
	stageTestPlane(t, l, "gbuffer", "normal", 8)
	if _, err := l.PinLayout("gbuffer"); err != nil {
		t.Fatalf("PinLayout: %v", err)
	}
	openTestPass(t, l, "hud", 2)
	stageTestPlane(t, l, "hud", "tint", 4)
	data, err := l.SealState()
	if err != nil {
		t.Fatalf("SealState: %v", err)
	}
	restored := impl.NewLayoutPlaneLedger(testLayoutLimits())
	if err := restored.LoadState(data); err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	corrupt := append([]byte(nil), data...)
	corrupt[len(corrupt)/2] ^= 0xff
	bad := [][]byte{nil, {}, []byte("not-a-layout-ledger"), data[:len(data)/2], corrupt}
	for i, payload := range bad {
		if err := restored.LoadState(payload); !errors.Is(err, impl.ErrBadLedger) {
			t.Fatalf("LoadState(payload %d) = %v, want ErrBadLedger", i, err)
		}
		gbuffer, ok := restored.PassInfo("gbuffer")
		if !ok || gbuffer.LayoutGeneration != 1 || gbuffer.Pins != 1 || gbuffer.DraftPlanes != 2 {
			t.Fatalf("PassInfo(gbuffer) after rejected payload %d = %+v/%v, want the untouched pass", i, gbuffer, ok)
		}
		if hud, ok := restored.PassInfo("hud"); !ok || hud.DraftPlanes != 1 {
			t.Fatalf("PassInfo(hud) after rejected payload %d = %+v/%v, want the untouched pass", i, hud, ok)
		}
		if _, ok := restored.PassInfo("ghost"); ok {
			t.Fatalf("rejected payload %d resurrected the ghost pass", i)
		}
	}
}

func TestConcurrentPassesStageAndCommit(t *testing.T) {
	limits := testLayoutLimits()
	limits.MaxPasses = 8
	l := impl.NewLayoutPlaneLedger(limits)
	passes := []string{"gbuffer", "hud", "shadow", "post"}
	for _, pass := range passes {
		openTestPass(t, l, pass, 2)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(passes))
	for i, pass := range passes {
		wg.Add(1)
		go func(index int, id string) {
			defer wg.Done()
			for n := 0; n < 2; n++ {
				if _, err := l.StagePlane(id, fmt.Sprintf("plane-%d", n), 8); err != nil {
					errs[index] = err
					return
				}
			}
			_, errs[index] = l.CommitLayout(id)
		}(i, pass)
	}
	wg.Wait()
	for i, pass := range passes {
		if errs[i] != nil {
			t.Fatalf("pass %q failed: %v", pass, errs[i])
		}
		view, ok := l.PassInfo(pass)
		if !ok || view.LayoutGeneration != 1 || view.ActivePlanes != 2 || view.TotalBits != 16 {
			t.Fatalf("PassInfo(%q) = %+v/%v, want generation one with two eight-bit planes", pass, view, ok)
		}
	}
	if stats := l.Stats(); stats.Commits != 4 || stats.Stages != 8 {
		t.Fatalf("Stats() = %+v, want four commits and eight staged planes", stats)
	}
}

func TestWideLayoutCommitMeetsBudget(t *testing.T) {
	const compareBudget = 18
	for _, total := range []int{50000, 100000} {
		limits := impl.LayoutLimits{
			MaxPasses:           total,
			MaxPlanes:           2,
			MaxPins:             2,
			MaxBitsPerPlane:     32,
			MaxComparePerCommit: compareBudget,
		}
		l := impl.NewLayoutPlaneLedger(limits)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			id := fmt.Sprintf("pass-%06d", i)
			openTestPass(t, l, id, 2)
			stageTestPlane(t, l, id, "plane-0", 8)
			stageTestPlane(t, l, id, "plane-1", 8)
		}
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 72<<20 {
			t.Fatalf("%d passes use %d bytes, want at most 72 MiB", total, used)
		}

		const probes = 2000
		latencies := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			id := fmt.Sprintf("pass-%06d", i)
			start := time.Now()
			layout, err := l.CommitLayout(id)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("CommitLayout at %d passes: %v", total, err)
			}
			if layout.Compared <= 0 || layout.Compared > compareBudget {
				t.Fatalf("CommitLayout compared %d planes, want 1..%d", layout.Compared, compareBudget)
			}
			latencies = append(latencies, elapsed)
		}
		sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
		p99 := latencies[len(latencies)*99/100-1]
		if p99 > 460*time.Microsecond {
			t.Fatalf("%d passes p99 layout commit = %v, want at most 460us", total, p99)
		}
		if stats := l.Stats(); stats.Passes != total {
			t.Fatalf("Stats() = %+v, want %d live passes", stats, total)
		}
	}
}
