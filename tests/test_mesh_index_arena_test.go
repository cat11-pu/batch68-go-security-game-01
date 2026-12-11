package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch69-go-game-mesh-index-cache"
)

func testArenaLimits() impl.ArenaLimits {
	return impl.ArenaLimits{
		MaxSegments:        8,
		MaxSpansPerSegment: 8,
		SegmentSlots:       4096,
		AdmitBudget:        64,
		MaxProbePerLookup:  96,
	}
}

func openTestSegment(t *testing.T, a *impl.MeshIndexArena) impl.SegmentView {
	t.Helper()
	view, err := a.OpenSegment()
	if err != nil {
		t.Fatalf("OpenSegment: %v", err)
	}
	return view
}

func admitTestSpan(t *testing.T, a *impl.MeshIndexArena, meshID string, offset, length int) impl.SpanView {
	t.Helper()
	view, err := a.AdmitSpan(meshID, offset, length)
	if err != nil {
		t.Fatalf("AdmitSpan(%q,%d,%d): %v", meshID, offset, length, err)
	}
	return view
}

func sealTestSegment(t *testing.T, a *impl.MeshIndexArena) impl.SegmentView {
	t.Helper()
	view, err := a.SealSegment()
	if err != nil {
		t.Fatalf("SealSegment: %v", err)
	}
	return view
}

func TestApplyLimitsAdoptsArenaBounds(t *testing.T) {
	a := impl.NewMeshIndexArena(testArenaLimits())
	want := impl.ArenaLimits{
		MaxSegments:        12,
		MaxSpansPerSegment: 10,
		SegmentSlots:       8192,
		AdmitBudget:        128,
		MaxProbePerLookup:  128,
	}
	if err := a.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := a.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	if left := a.AdmitBudgetLeft(); left != want.AdmitBudget {
		t.Fatalf("AdmitBudgetLeft() = %d, want %d", left, want.AdmitBudget)
	}
	if stats := a.Stats(); stats.Segments != 0 || stats.Admits != 0 || stats.Lookups != 0 {
		t.Fatalf("Stats() = %+v, want an empty arena", stats)
	}
}

func TestApplyLimitsRejectsInvalidBounds(t *testing.T) {
	a := impl.NewMeshIndexArena(testArenaLimits())
	cases := []impl.ArenaLimits{
		{MaxSegments: 0, MaxSpansPerSegment: 4, SegmentSlots: 1024, AdmitBudget: 16, MaxProbePerLookup: 8},
		{MaxSegments: 4, MaxSpansPerSegment: 0, SegmentSlots: 1024, AdmitBudget: 16, MaxProbePerLookup: 8},
		{MaxSegments: 4, MaxSpansPerSegment: 4, SegmentSlots: 0, AdmitBudget: 16, MaxProbePerLookup: 8},
		{MaxSegments: 4, MaxSpansPerSegment: 4, SegmentSlots: 1024, AdmitBudget: 0, MaxProbePerLookup: 8},
		{MaxSegments: 4, MaxSpansPerSegment: 4, SegmentSlots: 1024, AdmitBudget: 16, MaxProbePerLookup: 0},
	}
	for i, cfg := range cases {
		if err := a.ApplyLimits(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyLimits(%+v) error = %v, want ErrInvalidArgument", i, cfg, err)
		}
	}
	if got := a.Limits(); got != testArenaLimits() {
		t.Fatalf("Limits() = %+v, want the original bounds", got)
	}
}

func TestOpenSegmentReportsFreshGeneration(t *testing.T) {
	a := impl.NewMeshIndexArena(testArenaLimits())
	view := openTestSegment(t, a)
	if view.Generation != 1 || !view.Open || view.Sealed || view.Retired || view.Pinned {
		t.Fatalf("OpenSegment = %+v, want an open generation 1", view)
	}
	if view.Spans != 0 || view.Slots != testArenaLimits().SegmentSlots || view.Bytes != 0 {
		t.Fatalf("OpenSegment = %+v, want an empty 4096 slot segment", view)
	}
	if generation, ok := a.OpenGeneration(); !ok || generation != 1 {
		t.Fatalf("OpenGeneration = %d/%v, want 1/true", generation, ok)
	}
	if _, ok := a.ActiveSegment(); ok {
		t.Fatal("ActiveSegment reports a segment before any seal")
	}
	if list := a.ListSegments(); len(list) != 1 || list[0].Generation != 1 {
		t.Fatalf("ListSegments() = %+v, want one segment", list)
	}
	if stats := a.Stats(); stats.Segments != 1 || stats.Opens != 1 {
		t.Fatalf("Stats() = %+v, want one open segment", stats)
	}
}

func TestOpenSegmentRejectsSecondOpenAndCap(t *testing.T) {
	cfg := testArenaLimits()
	cfg.MaxSegments = 2
	a := impl.NewMeshIndexArena(cfg)
	openTestSegment(t, a)
	if _, err := a.OpenSegment(); !errors.Is(err, impl.ErrSegmentOpen) {
		t.Fatalf("second OpenSegment error = %v, want ErrSegmentOpen", err)
	}
	sealTestSegment(t, a)
	if _, err := a.FlipSegment(); err != nil {
		t.Fatalf("FlipSegment: %v", err)
	}
	if _, err := a.FlipSegment(); !errors.Is(err, impl.ErrSegmentCap) {
		t.Fatalf("FlipSegment at the segment cap error = %v, want ErrSegmentCap", err)
	}
	if generation, ok := a.OpenGeneration(); !ok || generation != 2 {
		t.Fatalf("OpenGeneration = %d/%v, want the untouched generation 2", generation, ok)
	}
	if list := a.ListSegments(); len(list) != 2 {
		t.Fatalf("ListSegments() = %+v, want two retained segments", list)
	}
	if stats := a.Stats(); stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want two rejections", stats)
	}
}

func TestAdmitSpanReportsSlotAndBytes(t *testing.T) {
	a := impl.NewMeshIndexArena(testArenaLimits())
	openTestSegment(t, a)
	view := admitTestSpan(t, a, "rock", 0, 1200)
	if view.MeshID != "rock" || view.Generation != 1 || view.Offset != 0 || view.Length != 1200 || view.Slot != 0 || view.Retired {
		t.Fatalf("AdmitSpan = %+v, want rock at offset 0 in slot 0", view)
	}
	segment, ok := a.SegmentInfo(1)
	if !ok || segment.Spans != 1 || segment.Bytes != 4800 {
		t.Fatalf("SegmentInfo = %+v/%v, want one span holding 4800 bytes", segment, ok)
	}
	if left := a.AdmitBudgetLeft(); left != 63 {
		t.Fatalf("AdmitBudgetLeft() = %d, want 63", left)
	}
	if stats := a.Stats(); stats.Admits != 1 || stats.BudgetSpent != 1 {
		t.Fatalf("Stats() = %+v, want one admission", stats)
	}
}

func TestAdmitSpanRejectsInvalidGeometry(t *testing.T) {
	a := impl.NewMeshIndexArena(testArenaLimits())
	if _, err := a.AdmitSpan("ghost", 0, 16); !errors.Is(err, impl.ErrNoOpenSegment) {
		t.Fatalf("AdmitSpan without an open segment error = %v, want ErrNoOpenSegment", err)
	}
	openTestSegment(t, a)
	if _, err := a.AdmitSpan("", 0, 16); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("AdmitSpan with an empty id error = %v, want ErrInvalidArgument", err)
	}
	if _, err := a.AdmitSpan("neg", -4, 16); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("AdmitSpan with a negative offset error = %v, want ErrInvalidArgument", err)
	}
	if _, err := a.AdmitSpan("empty", 0, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("AdmitSpan with an empty span error = %v, want ErrInvalidArgument", err)
	}
	if _, err := a.AdmitSpan("long", 4092, 8); !errors.Is(err, impl.ErrSpanOutsideSlot) {
		t.Fatalf("AdmitSpan beyond the slots error = %v, want ErrSpanOutsideSlot", err)
	}
	admitTestSpan(t, a, "a", 0, 1024)
	if _, err := a.AdmitSpan("b", 512, 512); !errors.Is(err, impl.ErrSpanOverlap) {
		t.Fatalf("overlapping AdmitSpan error = %v, want ErrSpanOverlap", err)
	}
	if _, err := a.AdmitSpan("a", 0, 1024); !errors.Is(err, impl.ErrSpanExists) {
		t.Fatalf("duplicate AdmitSpan error = %v, want ErrSpanExists", err)
	}
	if stats := a.Stats(); stats.Admits != 1 || stats.Rejected != 7 {
		t.Fatalf("Stats() = %+v, want one admission and seven rejections", stats)
	}
}

func TestSealSegmentPublishesActiveGeneration(t *testing.T) {
	a := impl.NewMeshIndexArena(testArenaLimits())
	openTestSegment(t, a)
	admitTestSpan(t, a, "rock", 0, 2000)
	if _, ok := a.Lookup("rock"); ok {
		t.Fatal("Lookup resolves a span before its segment is sealed")
	}
	sealed := sealTestSegment(t, a)
	if !sealed.Sealed || sealed.Open || sealed.Generation != 1 {
		t.Fatalf("SealSegment = %+v, want the sealed generation 1", sealed)
	}
	active, ok := a.ActiveSegment()
	if !ok || active.Generation != 1 {
		t.Fatalf("ActiveSegment = %+v/%v, want generation 1", active, ok)
	}
	view, ok := a.Lookup("rock")
	if !ok || view.Offset != 0 || view.Length != 2000 || view.Retired {
		t.Fatalf("Lookup = %+v/%v, want the admitted rock span", view, ok)
	}
	if probes := a.Probes(); probes != 1 {
		t.Fatalf("Probes() = %d, want 1", probes)
	}
	if stats := a.Stats(); stats.Lookups != 2 || stats.Hits != 1 || stats.Misses != 1 {
		t.Fatalf("Stats() = %+v, want one hit and one miss", stats)
	}
}

func TestFlipSegmentRetiresPreviousGeneration(t *testing.T) {
	a := impl.NewMeshIndexArena(testArenaLimits())
	openTestSegment(t, a)
	admitTestSpan(t, a, "old", 0, 1024)
	sealTestSegment(t, a)
	flipped, err := a.FlipSegment()
	if err != nil {
		t.Fatalf("FlipSegment: %v", err)
	}
	if flipped.Generation != 2 || !flipped.Open || flipped.Retired {
		t.Fatalf("FlipSegment = %+v, want the open generation 2", flipped)
	}
	old, ok := a.SegmentInfo(1)
	if !ok || !old.Retired || old.Open {
		t.Fatalf("SegmentInfo(1) = %+v/%v, want the retired generation 1", old, ok)
	}
	if _, ok := a.ActiveSegment(); ok {
		t.Fatal("ActiveSegment reports a retired generation")
	}
	if _, ok := a.Lookup("old"); ok {
		t.Fatal("Lookup resolves a retired generation")
	}
	admitTestSpan(t, a, "new", 0, 2048)
	sealTestSegment(t, a)
	if view, ok := a.Lookup("new"); !ok || view.Generation != 2 || view.Length != 2048 {
		t.Fatalf("Lookup(new) = %+v/%v, want the generation 2 span", view, ok)
	}
	if _, ok := a.Lookup("old"); ok {
		t.Fatal("Lookup resolves the retired old span after the flip")
	}
	if list := a.ListSegments(); len(list) != 2 || list[0].Generation != 1 || list[1].Generation != 2 {
		t.Fatalf("ListSegments() = %+v, want generations 1 and 2", list)
	}
	if stats := a.Stats(); stats.Flips != 1 || stats.Hits != 1 || stats.Misses != 2 {
		t.Fatalf("Stats() = %+v, want one flip and balanced lookups", stats)
	}
}

func TestMoveSpanRetiresPreviousSpan(t *testing.T) {
	a := impl.NewMeshIndexArena(testArenaLimits())
	openTestSegment(t, a)
	admitTestSpan(t, a, "mesh", 0, 1024)
	sealTestSegment(t, a)
	if _, err := a.FlipSegment(); err != nil {
		t.Fatalf("FlipSegment: %v", err)
	}
	moved := admitTestSpanAfterMove(t, a, "mesh", 2048, 1024)
	if moved.Generation != 2 || moved.Offset != 2048 || moved.Retired {
		t.Fatalf("MoveSpan = %+v, want the generation 2 span at 2048", moved)
	}
	old, ok := a.SpanOf("mesh", 1)
	if !ok || !old.Retired || old.Offset != 0 {
		t.Fatalf("SpanOf(mesh,1) = %+v/%v, want the retired generation 1 span", old, ok)
	}
	if _, err := a.MoveSpan("ghost", 0, 16); !errors.Is(err, impl.ErrSpanMissing) {
		t.Fatalf("MoveSpan on an unknown mesh error = %v, want ErrSpanMissing", err)
	}
	sealTestSegment(t, a)
	if _, err := a.MoveSpan("mesh", 3000, 512); !errors.Is(err, impl.ErrNoOpenSegment) {
		t.Fatalf("MoveSpan without an open segment error = %v, want ErrNoOpenSegment", err)
	}
	if view, ok := a.Lookup("mesh"); !ok || view.Offset != 2048 {
		t.Fatalf("Lookup = %+v/%v, want the moved span", view, ok)
	}
	if stats := a.Stats(); stats.Moves != 1 {
		t.Fatalf("Stats() = %+v, want one move", stats)
	}
}

func TestRetireSpanFreesSlotAndRejectsStaleGeneration(t *testing.T) {
	a := impl.NewMeshIndexArena(testArenaLimits())
	openTestSegment(t, a)
	admitTestSpan(t, a, "a", 0, 512)
	admitTestSpan(t, a, "b", 1024, 512)
	sealTestSegment(t, a)
	retired, err := a.RetireSpan("a", 1)
	if err != nil {
		t.Fatalf("RetireSpan: %v", err)
	}
	if !retired.Retired || retired.MeshID != "a" {
		t.Fatalf("RetireSpan = %+v, want the retired a span", retired)
	}
	if _, ok := a.Lookup("a"); ok {
		t.Fatal("Lookup resolves a retired span")
	}
	if _, ok := a.Lookup("b"); !ok {
		t.Fatal("Lookup misses the surviving span")
	}
	if _, err := a.RetireSpan("b", 2); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("RetireSpan with a stale generation error = %v, want ErrStaleGeneration", err)
	}
	if _, err := a.RetireSpan("ghost", 1); !errors.Is(err, impl.ErrSpanMissing) {
		t.Fatalf("RetireSpan on an unknown mesh error = %v, want ErrSpanMissing", err)
	}
	if _, err := a.RetireSpan("b", 1); err != nil {
		t.Fatalf("RetireSpan(b): %v", err)
	}
	if spans := a.ListSpans(1); len(spans) != 0 {
		t.Fatalf("ListSpans(1) = %+v, want no live spans", spans)
	}
	if _, ok := a.SpanOf("a", 1); ok {
		t.Fatal("SpanOf reports a retired span")
	}
	if stats := a.Stats(); stats.Retires != 2 {
		t.Fatalf("Stats() = %+v, want two retirements", stats)
	}
}

func TestSegmentAndSpanCapsKeepState(t *testing.T) {
	cfg := testArenaLimits()
	cfg.MaxSegments = 2
	cfg.MaxSpansPerSegment = 2
	cfg.SegmentSlots = 1024
	a := impl.NewMeshIndexArena(cfg)
	openTestSegment(t, a)
	admitTestSpan(t, a, "a", 0, 256)
	admitTestSpan(t, a, "b", 256, 256)
	if _, err := a.AdmitSpan("c", 512, 256); !errors.Is(err, impl.ErrSpanCap) {
		t.Fatalf("AdmitSpan at the span cap error = %v, want ErrSpanCap", err)
	}
	sealTestSegment(t, a)
	if _, err := a.FlipSegment(); err != nil {
		t.Fatalf("FlipSegment: %v", err)
	}
	if _, err := a.FlipSegment(); !errors.Is(err, impl.ErrSegmentCap) {
		t.Fatalf("FlipSegment at the segment cap error = %v, want ErrSegmentCap", err)
	}
	if generation, ok := a.OpenGeneration(); !ok || generation != 2 {
		t.Fatalf("OpenGeneration = %d/%v, want the untouched generation 2", generation, ok)
	}
	if spans := a.ListSpans(1); len(spans) != 2 {
		t.Fatalf("ListSpans(1) = %+v, want the two admitted spans", spans)
	}
	if stats := a.Stats(); stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want two rejections", stats)
	}
}

func TestAdmitBudgetExhaustionRejectsAdmit(t *testing.T) {
	cfg := testArenaLimits()
	cfg.AdmitBudget = 2
	a := impl.NewMeshIndexArena(cfg)
	openTestSegment(t, a)
	admitTestSpan(t, a, "a", 0, 256)
	admitTestSpan(t, a, "b", 256, 256)
	if left := a.AdmitBudgetLeft(); left != 0 {
		t.Fatalf("AdmitBudgetLeft() = %d, want 0", left)
	}
	if _, err := a.AdmitSpan("c", 512, 256); !errors.Is(err, impl.ErrAdmitBudget) {
		t.Fatalf("AdmitSpan beyond the budget error = %v, want ErrAdmitBudget", err)
	}
	if left := a.AdmitBudgetLeft(); left != 0 {
		t.Fatalf("AdmitBudgetLeft() = %d, want the untouched 0", left)
	}
	segment, ok := a.SegmentInfo(1)
	if !ok || segment.Spans != 2 {
		t.Fatalf("SegmentInfo = %+v/%v, want two spans", segment, ok)
	}
	if stats := a.Stats(); stats.Admits != 2 || stats.BudgetSpent != 2 {
		t.Fatalf("Stats() = %+v, want two admissions", stats)
	}
}

func TestPinSegmentBlocksCompaction(t *testing.T) {
	cfg := testArenaLimits()
	cfg.MaxSegments = 4
	a := impl.NewMeshIndexArena(cfg)
	openTestSegment(t, a)
	admitTestSpan(t, a, "a", 0, 256)
	sealTestSegment(t, a)
	if _, err := a.FlipSegment(); err != nil {
		t.Fatalf("FlipSegment: %v", err)
	}
	pinned, err := a.PinSegment(1)
	if err != nil {
		t.Fatalf("PinSegment: %v", err)
	}
	if !pinned.Pinned || !pinned.Retired {
		t.Fatalf("PinSegment = %+v, want the retired segment pinned", pinned)
	}
	if _, err := a.PinSegment(99); !errors.Is(err, impl.ErrSegmentMissing) {
		t.Fatalf("PinSegment on an unknown generation error = %v, want ErrSegmentMissing", err)
	}
	if _, err := a.Compact(); !errors.Is(err, impl.ErrSegmentPinned) {
		t.Fatalf("Compact with a pinned segment error = %v, want ErrSegmentPinned", err)
	}
	if list := a.ListSegments(); len(list) != 2 {
		t.Fatalf("ListSegments() = %+v, want both segments retained", list)
	}
	if _, err := a.UnpinSegment(1); err != nil {
		t.Fatalf("UnpinSegment: %v", err)
	}
	removed, err := a.Compact()
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	if removed != 1 {
		t.Fatalf("Compact() = %d, want one retired segment dropped", removed)
	}
	if list := a.ListSegments(); len(list) != 1 || list[0].Generation != 2 {
		t.Fatalf("ListSegments() = %+v, want only the open generation 2", list)
	}
	if stats := a.Stats(); stats.Compacts != 1 {
		t.Fatalf("Stats() = %+v, want one compaction", stats)
	}
}

func TestExportArenaAndLoadArenaResumeGenerations(t *testing.T) {
	a := impl.NewMeshIndexArena(testArenaLimits())
	openTestSegment(t, a)
	admitTestSpan(t, a, "a", 0, 512)
	sealTestSegment(t, a)
	if _, err := a.FlipSegment(); err != nil {
		t.Fatalf("FlipSegment: %v", err)
	}
	admitTestSpan(t, a, "b", 1024, 512)
	sealTestSegment(t, a)
	if _, err := a.PinSegment(1); err != nil {
		t.Fatalf("PinSegment: %v", err)
	}
	data, err := a.ExportArena()
	if err != nil {
		t.Fatalf("ExportArena: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportArena returned an empty ledger")
	}
	restored := impl.NewMeshIndexArena(testArenaLimits())
	if err := restored.LoadArena(data); err != nil {
		t.Fatalf("LoadArena: %v", err)
	}
	active, ok := restored.ActiveSegment()
	if !ok || active.Generation != 2 {
		t.Fatalf("ActiveSegment after load = %+v/%v, want generation 2", active, ok)
	}
	if _, ok := restored.Lookup("a"); ok {
		t.Fatal("Lookup resolves the retired generation after load")
	}
	if view, ok := restored.Lookup("b"); !ok || view.Generation != 2 || view.Offset != 1024 {
		t.Fatalf("Lookup(b) after load = %+v/%v, want the generation 2 span", view, ok)
	}
	if old, ok := restored.SpanOf("a", 1); !ok || !old.Retired {
		t.Fatalf("SpanOf(a,1) after load = %+v/%v, want the retired span", old, ok)
	}
	if list := restored.ListSegments(); len(list) != 2 {
		t.Fatalf("ListSegments() after load = %+v, want two segments", list)
	}
	if left, want := restored.AdmitBudgetLeft(), a.AdmitBudgetLeft(); left != want {
		t.Fatalf("AdmitBudgetLeft() after load = %d, want %d", left, want)
	}
	if generation, ok := restored.OpenGeneration(); ok {
		t.Fatalf("OpenGeneration after load = %d/%v, want no open segment", generation, ok)
	}
	next := openTestSegment(t, restored)
	if next.Generation != 3 {
		t.Fatalf("OpenSegment after load = %+v, want generation 3", next)
	}
}

func TestLoadArenaRejectsBadPayloadAtomically(t *testing.T) {
	a := impl.NewMeshIndexArena(testArenaLimits())
	openTestSegment(t, a)
	admitTestSpan(t, a, "rock", 0, 512)
	sealTestSegment(t, a)
	left := a.AdmitBudgetLeft()
	if err := a.LoadArena([]byte("{")); !errors.Is(err, impl.ErrBadLedger) {
		t.Fatalf("LoadArena on a bad payload error = %v, want ErrBadLedger", err)
	}
	if _, ok := a.Lookup("rock"); !ok {
		t.Fatal("Lookup misses after a rejected load")
	}
	if list := a.ListSegments(); len(list) != 1 {
		t.Fatalf("ListSegments() after a bad load = %+v, want one segment", list)
	}
	if got := a.AdmitBudgetLeft(); got != left {
		t.Fatalf("AdmitBudgetLeft() = %d, want the untouched %d", got, left)
	}
}

func TestConcurrentDifferentMeshesKeepIndependentSpans(t *testing.T) {
	a := impl.NewMeshIndexArena(testArenaLimits())
	openTestSegment(t, a)
	ids := []string{"rock", "tree", "wall", "rope"}
	var wg sync.WaitGroup
	errs := make(chan error, len(ids))
	for i, id := range ids {
		wg.Add(1)
		go func(id string, slot int) {
			defer wg.Done()
			if _, err := a.AdmitSpan(id, slot*512, 512); err != nil {
				errs <- err
			}
		}(id, i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent admission: %v", err)
	}
	sealTestSegment(t, a)
	for _, id := range ids {
		if _, ok := a.Lookup(id); !ok {
			t.Fatalf("Lookup(%q) misses after the seal", id)
		}
	}
	segment, ok := a.SegmentInfo(1)
	if !ok || segment.Spans != len(ids) {
		t.Fatalf("SegmentInfo = %+v/%v, want %d spans", segment, ok, len(ids))
	}
	if stats := a.Stats(); stats.Admits != int64(len(ids)) || stats.BudgetSpent != int64(len(ids)) {
		t.Fatalf("Stats() = %+v, want %d admissions", stats, len(ids))
	}
}

func admitTestSpanAfterMove(t *testing.T, a *impl.MeshIndexArena, meshID string, offset, length int) impl.SpanView {
	t.Helper()
	view, err := a.MoveSpan(meshID, offset, length)
	if err != nil {
		t.Fatalf("MoveSpan(%q,%d,%d): %v", meshID, offset, length, err)
	}
	return view
}
