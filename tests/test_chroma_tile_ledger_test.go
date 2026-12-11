package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch69-go-game-chroma-plane-region"
)

func testLedgerLimits() impl.LedgerConfig {
	return impl.LedgerConfig{
		MaxPlanes:        4,
		MaxClaimsPerPass: 8,
		MaxSpansPerPlane: 6,
		MaxScanPerSeal:   16,
	}
}

func bindTestPlane(t *testing.T, l *impl.ChromaTileLedger, id string, cols, rows int) impl.PlaneView {
	t.Helper()
	view, err := l.BindPlane(id, cols, rows)
	if err != nil {
		t.Fatalf("BindPlane(%q,%d,%d): %v", id, cols, rows, err)
	}
	return view
}

func openTestPass(t *testing.T, l *impl.ChromaTileLedger, id string, want uint64) impl.PlaneView {
	t.Helper()
	view, err := l.OpenPass(id)
	if err != nil {
		t.Fatalf("OpenPass(%q): %v", id, err)
	}
	if view.Pass != want {
		t.Fatalf("OpenPass(%q) = %+v, want pass %d", id, view, want)
	}
	return view
}

func claimTestTile(t *testing.T, l *impl.ChromaTileLedger, id string, col, row int) impl.ClaimView {
	t.Helper()
	claim, err := l.ClaimTile(id, col, row)
	if err != nil {
		t.Fatalf("ClaimTile(%q,%d,%d): %v", id, col, row, err)
	}
	return claim
}

func TestApplyLimitsAdoptsBounds(t *testing.T) {
	l := impl.NewChromaTileLedger(testLedgerLimits())
	want := impl.LedgerConfig{
		MaxPlanes:        6,
		MaxClaimsPerPass: 12,
		MaxSpansPerPlane: 10,
		MaxScanPerSeal:   24,
	}
	if err := l.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := l.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	if stats := l.Stats(); stats.Planes != 0 || stats.Claims != 0 || stats.Seals != 0 {
		t.Fatalf("Stats() = %+v, want an empty ledger", stats)
	}
	if _, ok := l.PlaneInfo("ghost"); ok {
		t.Fatal("PlaneInfo reports an unbound plane")
	}
}

func TestApplyLimitsRejectsInvalid(t *testing.T) {
	l := impl.NewChromaTileLedger(testLedgerLimits())
	bad := []impl.LedgerConfig{
		{MaxPlanes: 0, MaxClaimsPerPass: 8, MaxSpansPerPlane: 6, MaxScanPerSeal: 16},
		{MaxPlanes: 4, MaxClaimsPerPass: -1, MaxSpansPerPlane: 6, MaxScanPerSeal: 16},
		{MaxPlanes: 4, MaxClaimsPerPass: 8, MaxSpansPerPlane: 0, MaxScanPerSeal: 16},
		{MaxPlanes: 4, MaxClaimsPerPass: 8, MaxSpansPerPlane: 6, MaxScanPerSeal: 0},
	}
	for i, cfg := range bad {
		if err := l.ApplyLimits(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("ApplyLimits(case %d) = %v, want ErrInvalidArgument", i, err)
		}
		if got := l.Limits(); got != testLedgerLimits() {
			t.Fatalf("Limits() after rejected case %d = %+v, want the original bounds", i, got)
		}
	}
}

func TestBindPlaneReportsGrid(t *testing.T) {
	l := impl.NewChromaTileLedger(testLedgerLimits())
	view := bindTestPlane(t, l, "cb", 64, 32)
	want := impl.PlaneView{PlaneID: "cb", Cols: 64, Rows: 32}
	if view != want {
		t.Fatalf("BindPlane = %+v, want %+v", view, want)
	}
	stored, ok := l.PlaneInfo("cb")
	if !ok || stored != want {
		t.Fatalf("PlaneInfo = %+v/%v, want the bound plane", stored, ok)
	}
	list := l.ListPlanes()
	if len(list) != 1 || list[0] != want {
		t.Fatalf("ListPlanes() = %+v, want the bound plane", list)
	}
	if stats := l.Stats(); stats.Planes != 1 {
		t.Fatalf("Stats() = %+v, want one plane", stats)
	}
}

func TestBindPlaneRejectsDuplicateAndInvalid(t *testing.T) {
	l := impl.NewChromaTileLedger(testLedgerLimits())
	original := bindTestPlane(t, l, "cb", 64, 32)
	if _, err := l.BindPlane("cb", 32, 32); !errors.Is(err, impl.ErrPlaneExists) {
		t.Fatalf("duplicate BindPlane = %v, want ErrPlaneExists", err)
	}
	if _, err := l.BindPlane("", 8, 8); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.BindPlane("x", 0, 8); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero columns = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.BindPlane("y", 8, -1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative rows = %v, want ErrInvalidArgument", err)
	}
	stored, ok := l.PlaneInfo("cb")
	if !ok || stored != original {
		t.Fatalf("PlaneInfo = %+v/%v, want the original plane", stored, ok)
	}
	if stats := l.Stats(); stats.Planes != 1 || stats.Rejected != 4 {
		t.Fatalf("Stats() = %+v, want one plane and four rejections", stats)
	}
}

func TestClaimTileReportsSequence(t *testing.T) {
	l := impl.NewChromaTileLedger(testLedgerLimits())
	bindTestPlane(t, l, "cb", 64, 32)
	openTestPass(t, l, "cb", 1)
	claim := claimTestTile(t, l, "cb", 3, 2)
	want := impl.ClaimView{PlaneID: "cb", Pass: 1, Col: 3, Row: 2, Seq: 0}
	if claim != want {
		t.Fatalf("ClaimTile = %+v, want %+v", claim, want)
	}
	if count := l.ClaimCount("cb"); count != 1 {
		t.Fatalf("ClaimCount() = %d, want 1", count)
	}
	stored, ok := l.ClaimAt("cb", 0)
	if !ok || stored != want {
		t.Fatalf("ClaimAt = %+v/%v, want the claimed tile", stored, ok)
	}
	if _, ok := l.ClaimAt("cb", 1); ok {
		t.Fatal("ClaimAt reports a position past the claim buffer")
	}
	info, ok := l.PlaneInfo("cb")
	if !ok || info.Pass != 1 || info.Claims != 1 {
		t.Fatalf("PlaneInfo = %+v/%v, want an open pass with one claim", info, ok)
	}
	if stats := l.Stats(); stats.Claims != 1 || stats.Opens != 1 {
		t.Fatalf("Stats() = %+v, want one pass and one claim", stats)
	}
}

func TestClaimRunClaimsInclusiveRange(t *testing.T) {
	l := impl.NewChromaTileLedger(testLedgerLimits())
	bindTestPlane(t, l, "cb", 64, 32)
	openTestPass(t, l, "cb", 1)
	added, err := l.ClaimRun("cb", 1, 2, 4)
	if err != nil {
		t.Fatalf("ClaimRun: %v", err)
	}
	if added != 3 {
		t.Fatalf("ClaimRun = %d, want 3", added)
	}
	if count := l.ClaimCount("cb"); count != 3 {
		t.Fatalf("ClaimCount() = %d, want 3", count)
	}
	for i, col := range []int{2, 3, 4} {
		claim, ok := l.ClaimAt("cb", i)
		want := impl.ClaimView{PlaneID: "cb", Pass: 1, Col: col, Row: 1, Seq: i}
		if !ok || claim != want {
			t.Fatalf("ClaimAt(%d) = %+v/%v, want %+v", i, claim, ok, want)
		}
	}
	if _, err := l.ClaimRun("cb", 1, 4, 2); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("reversed ClaimRun = %v, want ErrInvalidArgument", err)
	}
	if count := l.ClaimCount("cb"); count != 3 {
		t.Fatalf("ClaimCount() after a rejected run = %d, want 3", count)
	}
}

func TestSealPassFoldsClaimsIntoRowSpans(t *testing.T) {
	l := impl.NewChromaTileLedger(testLedgerLimits())
	bindTestPlane(t, l, "cb", 64, 32)
	openTestPass(t, l, "cb", 1)
	if added, err := l.ClaimRun("cb", 0, 1, 3); err != nil || added != 3 {
		t.Fatalf("ClaimRun = %d/%v, want 3", added, err)
	}
	claimTestTile(t, l, "cb", 4, 0)
	claimTestTile(t, l, "cb", 0, 1)
	seal, err := l.SealPass("cb")
	if err != nil {
		t.Fatalf("SealPass: %v", err)
	}
	want := impl.SealView{PlaneID: "cb", Pass: 1, Claims: 5, Spans: 2, Tiles: 5, Scanned: 5}
	if seal != want {
		t.Fatalf("SealPass = %+v, want %+v", seal, want)
	}
	if count := l.SpanCount("cb"); count != 2 {
		t.Fatalf("SpanCount() = %d, want 2", count)
	}
	if tiles := l.CoveredTiles("cb"); tiles != 5 {
		t.Fatalf("CoveredTiles() = %d, want 5", tiles)
	}
	first, ok := l.SpanAt("cb", 0)
	if !ok || first != (impl.SpanView{PlaneID: "cb", Pass: 1, Row: 0, StartCol: 1, EndCol: 4, Tiles: 4}) {
		t.Fatalf("SpanAt(0) = %+v/%v, want the merged row zero run", first, ok)
	}
	second, ok := l.SpanAt("cb", 1)
	if !ok || second != (impl.SpanView{PlaneID: "cb", Pass: 1, Row: 1, StartCol: 0, EndCol: 0, Tiles: 1}) {
		t.Fatalf("SpanAt(1) = %+v/%v, want the single row one tile", second, ok)
	}
	info, ok := l.PlaneInfo("cb")
	if !ok || info.Pass != 0 || info.Sealed != 1 || info.Claims != 0 || info.Spans != 2 || info.Tiles != 5 {
		t.Fatalf("PlaneInfo = %+v/%v, want a sealed plane", info, ok)
	}
	if stats := l.Stats(); stats.Seals != 1 || stats.Spans != 2 || stats.Tiles != 5 {
		t.Fatalf("Stats() = %+v, want one seal with two spans", stats)
	}
}

func TestAbandonPassDropsClaims(t *testing.T) {
	l := impl.NewChromaTileLedger(testLedgerLimits())
	bindTestPlane(t, l, "cb", 64, 32)
	openTestPass(t, l, "cb", 1)
	claimTestTile(t, l, "cb", 0, 0)
	claimTestTile(t, l, "cb", 1, 0)
	dropped, err := l.AbandonPass("cb")
	if err != nil {
		t.Fatalf("AbandonPass: %v", err)
	}
	if dropped != 2 {
		t.Fatalf("AbandonPass = %d, want 2", dropped)
	}
	if count := l.ClaimCount("cb"); count != 0 {
		t.Fatalf("ClaimCount() = %d, want 0", count)
	}
	if _, err := l.SealPass("cb"); !errors.Is(err, impl.ErrPassClosed) {
		t.Fatalf("SealPass after abandon = %v, want ErrPassClosed", err)
	}
	if _, err := l.AbandonPass("cb"); !errors.Is(err, impl.ErrPassClosed) {
		t.Fatalf("second AbandonPass = %v, want ErrPassClosed", err)
	}
	openTestPass(t, l, "cb", 2)
	if stats := l.Stats(); stats.Abandons != 1 || stats.Seals != 0 {
		t.Fatalf("Stats() = %+v, want one abandon without a seal", stats)
	}
}

func TestAdvanceWatermarkEvictsOldSpans(t *testing.T) {
	l := impl.NewChromaTileLedger(testLedgerLimits())
	bindTestPlane(t, l, "cb", 16, 4)
	openTestPass(t, l, "cb", 1)
	if added, err := l.ClaimRun("cb", 0, 0, 1); err != nil || added != 2 {
		t.Fatalf("ClaimRun(pass 1) = %d/%v, want 2", added, err)
	}
	if _, err := l.SealPass("cb"); err != nil {
		t.Fatalf("SealPass(pass 1): %v", err)
	}
	openTestPass(t, l, "cb", 2)
	if added, err := l.ClaimRun("cb", 0, 2, 3); err != nil || added != 2 {
		t.Fatalf("ClaimRun(pass 2) = %d/%v, want 2", added, err)
	}
	if _, err := l.SealPass("cb"); err != nil {
		t.Fatalf("SealPass(pass 2): %v", err)
	}
	if count := l.SpanCount("cb"); count != 2 {
		t.Fatalf("SpanCount() = %d, want 2", count)
	}
	evict, err := l.AdvanceWatermark("cb", 1)
	if err != nil {
		t.Fatalf("AdvanceWatermark: %v", err)
	}
	want := impl.EvictView{PlaneID: "cb", Through: 1, Spans: 1, Tiles: 2}
	if evict != want {
		t.Fatalf("AdvanceWatermark = %+v, want %+v", evict, want)
	}
	if mark, ok := l.Watermark("cb"); !ok || mark != 1 {
		t.Fatalf("Watermark = %d/%v, want 1", mark, ok)
	}
	if count := l.SpanCount("cb"); count != 1 {
		t.Fatalf("SpanCount() = %d, want 1", count)
	}
	remaining := l.Spans("cb")
	if len(remaining) != 1 || remaining[0].Pass != 2 {
		t.Fatalf("Spans() = %+v, want only the pass two span", remaining)
	}
	if _, err := l.AdvanceWatermark("cb", 1); !errors.Is(err, impl.ErrWatermarkStale) {
		t.Fatalf("replayed watermark = %v, want ErrWatermarkStale", err)
	}
	if _, err := l.AdvanceWatermark("cb", 3); !errors.Is(err, impl.ErrWatermarkAhead) {
		t.Fatalf("watermark past the last seal = %v, want ErrWatermarkAhead", err)
	}
	if pass, ok := l.SealedPass("cb"); !ok || pass != 2 {
		t.Fatalf("SealedPass = %d/%v, want 2", pass, ok)
	}
	if stats := l.Stats(); stats.Evictions != 1 || stats.Stale != 2 {
		t.Fatalf("Stats() = %+v, want one eviction and two stale signals", stats)
	}
}

func TestDropSpanAndResizeGrid(t *testing.T) {
	l := impl.NewChromaTileLedger(testLedgerLimits())
	bindTestPlane(t, l, "cb", 16, 4)
	openTestPass(t, l, "cb", 1)
	if added, err := l.ClaimRun("cb", 0, 0, 2); err != nil || added != 3 {
		t.Fatalf("ClaimRun(pass 1) = %d/%v, want 3", added, err)
	}
	if _, err := l.SealPass("cb"); err != nil {
		t.Fatalf("SealPass(pass 1): %v", err)
	}
	openTestPass(t, l, "cb", 2)
	if added, err := l.ClaimRun("cb", 0, 4, 5); err != nil || added != 2 {
		t.Fatalf("ClaimRun(pass 2) = %d/%v, want 2", added, err)
	}
	if _, err := l.SealPass("cb"); err != nil {
		t.Fatalf("SealPass(pass 2): %v", err)
	}
	if _, err := l.AdvanceWatermark("cb", 1); err != nil {
		t.Fatalf("AdvanceWatermark: %v", err)
	}
	if count := l.SpanCount("cb"); count != 1 {
		t.Fatalf("SpanCount() = %d, want 1", count)
	}
	dropped, err := l.DropSpan("cb", 0, 4)
	if err != nil {
		t.Fatalf("DropSpan: %v", err)
	}
	want := impl.SpanView{PlaneID: "cb", Pass: 2, Row: 0, StartCol: 4, EndCol: 5, Tiles: 2}
	if dropped != want {
		t.Fatalf("DropSpan = %+v, want %+v", dropped, want)
	}
	if count := l.SpanCount("cb"); count != 0 {
		t.Fatalf("SpanCount() = %d, want 0", count)
	}
	if tiles := l.CoveredTiles("cb"); tiles != 0 {
		t.Fatalf("CoveredTiles() = %d, want 0", tiles)
	}
	if _, err := l.DropSpan("cb", 0, 4); !errors.Is(err, impl.ErrSpanMissing) {
		t.Fatalf("second DropSpan = %v, want ErrSpanMissing", err)
	}
	resized, err := l.ResizeGrid("cb", 128, 64)
	if err != nil {
		t.Fatalf("ResizeGrid: %v", err)
	}
	if resized.Cols != 128 || resized.Rows != 64 || resized.Claims != 0 || resized.Spans != 0 || resized.Pass != 0 {
		t.Fatalf("ResizeGrid = %+v, want a cleared 128x64 plane", resized)
	}
	if resized.Watermark != 1 || resized.Sealed != 2 {
		t.Fatalf("ResizeGrid = %+v, want the watermark and last seal kept", resized)
	}
	if _, err := l.ResizeGrid("cb", 0, 10); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero-column ResizeGrid = %v, want ErrInvalidArgument", err)
	}
}

func TestBindPlaneRejectsPlaneCap(t *testing.T) {
	cfg := testLedgerLimits()
	cfg.MaxPlanes = 2
	l := impl.NewChromaTileLedger(cfg)
	bindTestPlane(t, l, "a", 8, 8)
	bindTestPlane(t, l, "b", 8, 8)
	if _, err := l.BindPlane("c", 8, 8); !errors.Is(err, impl.ErrPlaneCap) {
		t.Fatalf("BindPlane over the cap = %v, want ErrPlaneCap", err)
	}
	if list := l.ListPlanes(); len(list) != 2 {
		t.Fatalf("ListPlanes() = %+v, want two planes", list)
	}
}

func TestClaimRejectsClosedPassAndOutsideGrid(t *testing.T) {
	l := impl.NewChromaTileLedger(testLedgerLimits())
	bindTestPlane(t, l, "cb", 8, 4)
	if _, err := l.ClaimTile("cb", 0, 0); !errors.Is(err, impl.ErrPassClosed) {
		t.Fatalf("ClaimTile without a pass = %v, want ErrPassClosed", err)
	}
	if _, err := l.ClaimRun("cb", 0, 0, 1); !errors.Is(err, impl.ErrPassClosed) {
		t.Fatalf("ClaimRun without a pass = %v, want ErrPassClosed", err)
	}
	if _, err := l.SealPass("cb"); !errors.Is(err, impl.ErrPassClosed) {
		t.Fatalf("SealPass without a pass = %v, want ErrPassClosed", err)
	}
	openTestPass(t, l, "cb", 1)
	if _, err := l.ClaimTile("cb", 8, 0); !errors.Is(err, impl.ErrTileOutside) {
		t.Fatalf("column past the grid = %v, want ErrTileOutside", err)
	}
	if _, err := l.ClaimTile("cb", 0, -1); !errors.Is(err, impl.ErrTileOutside) {
		t.Fatalf("negative row = %v, want ErrTileOutside", err)
	}
	if _, err := l.ClaimRun("cb", 0, 6, 9); !errors.Is(err, impl.ErrTileOutside) {
		t.Fatalf("run past the grid = %v, want ErrTileOutside", err)
	}
	if count := l.ClaimCount("cb"); count != 0 {
		t.Fatalf("ClaimCount() = %d, want 0", count)
	}
	if _, err := l.ClaimTile("ghost", 0, 0); !errors.Is(err, impl.ErrPlaneMissing) {
		t.Fatalf("claim on an unbound plane = %v, want ErrPlaneMissing", err)
	}
}

func TestClaimRejectsDuplicateAndClaimCap(t *testing.T) {
	cfg := testLedgerLimits()
	cfg.MaxClaimsPerPass = 3
	l := impl.NewChromaTileLedger(cfg)
	bindTestPlane(t, l, "cb", 8, 4)
	openTestPass(t, l, "cb", 1)
	claimTestTile(t, l, "cb", 0, 0)
	if _, err := l.ClaimTile("cb", 0, 0); !errors.Is(err, impl.ErrTileClaimed) {
		t.Fatalf("duplicate tile claim = %v, want ErrTileClaimed", err)
	}
	claimTestTile(t, l, "cb", 1, 0)
	claimTestTile(t, l, "cb", 2, 0)
	if _, err := l.ClaimTile("cb", 3, 0); !errors.Is(err, impl.ErrClaimLimit) {
		t.Fatalf("claim over the cap = %v, want ErrClaimLimit", err)
	}
	if _, err := l.ClaimRun("cb", 0, 4, 5); !errors.Is(err, impl.ErrClaimLimit) {
		t.Fatalf("run over the cap = %v, want ErrClaimLimit", err)
	}
	if count := l.ClaimCount("cb"); count != 3 {
		t.Fatalf("ClaimCount() = %d, want 3", count)
	}
	if _, err := l.SealPass("cb"); err != nil {
		t.Fatalf("SealPass: %v", err)
	}
	openTestPass(t, l, "cb", 2)
	claimTestTile(t, l, "cb", 0, 0)
	if count := l.ClaimCount("cb"); count != 1 {
		t.Fatalf("ClaimCount() in a new pass = %d, want 1", count)
	}
}

func TestSealRejectsScanBudgetAndSpanLimit(t *testing.T) {
	cfg := testLedgerLimits()
	cfg.MaxScanPerSeal = 2
	cfg.MaxSpansPerPlane = 2
	l := impl.NewChromaTileLedger(cfg)
	bindTestPlane(t, l, "cb", 8, 4)
	openTestPass(t, l, "cb", 1)
	claimTestTile(t, l, "cb", 0, 0)
	claimTestTile(t, l, "cb", 0, 1)
	claimTestTile(t, l, "cb", 0, 2)
	if _, err := l.SealPass("cb"); !errors.Is(err, impl.ErrScanBudget) {
		t.Fatalf("seal over the scan budget = %v, want ErrScanBudget", err)
	}
	if count := l.ClaimCount("cb"); count != 3 {
		t.Fatalf("ClaimCount() after a rejected seal = %d, want 3", count)
	}
	if count := l.SpanCount("cb"); count != 0 {
		t.Fatalf("SpanCount() after a rejected seal = %d, want 0", count)
	}
	if _, err := l.OpenPass("cb"); !errors.Is(err, impl.ErrPassOpen) {
		t.Fatalf("second OpenPass = %v, want ErrPassOpen", err)
	}
	wider := cfg
	wider.MaxScanPerSeal = 8
	if err := l.ApplyLimits(wider); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if _, err := l.SealPass("cb"); !errors.Is(err, impl.ErrSpanLimit) {
		t.Fatalf("seal over the span limit = %v, want ErrSpanLimit", err)
	}
	if count := l.ClaimCount("cb"); count != 3 {
		t.Fatalf("ClaimCount() after a span rejection = %d, want 3", count)
	}
	if count := l.SpanCount("cb"); count != 0 {
		t.Fatalf("SpanCount() after a span rejection = %d, want 0", count)
	}
	widest := wider
	widest.MaxSpansPerPlane = 4
	if err := l.ApplyLimits(widest); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	seal, err := l.SealPass("cb")
	if err != nil {
		t.Fatalf("SealPass: %v", err)
	}
	if seal.Spans != 3 || seal.Tiles != 3 || seal.Scanned != 3 {
		t.Fatalf("SealPass = %+v, want three single-tile spans", seal)
	}
	if count := l.SpanCount("cb"); count != 3 {
		t.Fatalf("SpanCount() = %d, want 3", count)
	}
}

func TestExportLoadRestoresLedger(t *testing.T) {
	src := impl.NewChromaTileLedger(testLedgerLimits())
	bindTestPlane(t, src, "cb", 16, 4)
	bindTestPlane(t, src, "cr", 8, 2)
	openTestPass(t, src, "cb", 1)
	if added, err := src.ClaimRun("cb", 0, 0, 3); err != nil || added != 4 {
		t.Fatalf("ClaimRun(cb) = %d/%v, want 4", added, err)
	}
	if _, err := src.SealPass("cb"); err != nil {
		t.Fatalf("SealPass(cb pass 1): %v", err)
	}
	openTestPass(t, src, "cb", 2)
	claimTestTile(t, src, "cb", 5, 1)
	if _, err := src.AdvanceWatermark("cb", 1); err != nil {
		t.Fatalf("AdvanceWatermark(cb): %v", err)
	}
	openTestPass(t, src, "cr", 1)
	claimTestTile(t, src, "cr", 1, 1)
	if _, err := src.SealPass("cr"); err != nil {
		t.Fatalf("SealPass(cr): %v", err)
	}
	data, err := src.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportLedger returned an empty payload")
	}

	dst := impl.NewChromaTileLedger(impl.LedgerConfig{MaxPlanes: 1, MaxClaimsPerPass: 1, MaxSpansPerPlane: 1, MaxScanPerSeal: 1})
	if err := dst.LoadLedger(data); err != nil {
		t.Fatalf("LoadLedger: %v", err)
	}
	if got := dst.Limits(); got != testLedgerLimits() {
		t.Fatalf("Limits() after load = %+v, want %+v", got, testLedgerLimits())
	}
	cb, ok := dst.PlaneInfo("cb")
	if !ok || cb.Pass != 2 || cb.Sealed != 2 || cb.Claims != 1 || cb.Spans != 0 || cb.Watermark != 1 {
		t.Fatalf("PlaneInfo(cb) = %+v/%v, want the exported open pass and watermark", cb, ok)
	}
	cr, ok := dst.PlaneInfo("cr")
	if !ok || cr.Pass != 0 || cr.Sealed != 1 || cr.Spans != 1 || cr.Tiles != 1 {
		t.Fatalf("PlaneInfo(cr) = %+v/%v, want the exported sealed span", cr, ok)
	}
	claimTestTile(t, dst, "cb", 6, 1)
	if _, err := dst.SealPass("cb"); err != nil {
		t.Fatalf("SealPass after load: %v", err)
	}
	if count := dst.SpanCount("cb"); count != 1 {
		t.Fatalf("SpanCount(cb) after load = %d, want 1", count)
	}
	corrupt := append([]byte(nil), data...)
	corrupt[len(corrupt)/2] ^= 0xff
	bad := [][]byte{nil, {}, []byte("not-a-chroma-ledger"), data[:len(data)/2], corrupt}
	for i, payload := range bad {
		if err := dst.LoadLedger(payload); !errors.Is(err, impl.ErrBadLedger) {
			t.Fatalf("LoadLedger(payload %d) = %v, want ErrBadLedger", i, err)
		}
		cb, ok := dst.PlaneInfo("cb")
		if !ok || cb.Spans != 1 || cb.Sealed != 2 {
			t.Fatalf("PlaneInfo(cb) after rejected payload %d = %+v/%v, want the untouched ledger", i, cb, ok)
		}
	}
}

func TestConcurrentClaimsOnSeparatePlanes(t *testing.T) {
	cfg := testLedgerLimits()
	cfg.MaxPlanes = 8
	l := impl.NewChromaTileLedger(cfg)
	ids := []string{"y", "cb", "cr", "alpha"}
	for i, id := range ids {
		bindTestPlane(t, l, id, 16, 4)
		openTestPass(t, l, id, 1)
		claimTestTile(t, l, id, i, 0)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(ids))
	for i, id := range ids {
		wg.Add(1)
		go func(index int, plane string) {
			defer wg.Done()
			_, errs[index] = l.ClaimTile(plane, index+4, 2)
		}(i, id)
	}
	wg.Wait()
	for i, id := range ids {
		if errs[i] != nil {
			t.Fatalf("ClaimTile(%q) failed: %v", id, errs[i])
		}
		if count := l.ClaimCount(id); count != 2 {
			t.Fatalf("ClaimCount(%q) = %d, want 2", id, count)
		}
	}
	if stats := l.Stats(); stats.Claims != int64(2*len(ids)) {
		t.Fatalf("Stats() = %+v, want %d claims", stats, 2*len(ids))
	}
}
