package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch69-go-game-dof-tile-coc"
)

func testLadderSpec() impl.LadderSpec {
	return impl.LadderSpec{
		MaxLenses:       4,
		MaxStops:        4,
		MaxTilesPerLens: 16,
		MaxMarks:        8,
		MaxSweepStep:    8,
		MaxDepth:        1000,
		MaxCoC:          64,
	}
}

func mustAttach(t *testing.T, c *impl.CocLadder, id string, stops int) impl.LensView {
	t.Helper()
	view, err := c.AttachLens(id, stops)
	if err != nil {
		t.Fatalf("AttachLens(%q, %d) failed: %v", id, stops, err)
	}
	return view
}

func mustMark(t *testing.T, c *impl.CocLadder, lens string, atFrame, depth int) impl.MarkView {
	t.Helper()
	view, err := c.AddFocusMark(lens, atFrame, depth)
	if err != nil {
		t.Fatalf("AddFocusMark(%q, %d, %d) failed: %v", lens, atFrame, depth, err)
	}
	return view
}

func mustPull(t *testing.T, c *impl.CocLadder, lens string, toFrame int) impl.FocusView {
	t.Helper()
	view, err := c.PullFocus(lens, toFrame)
	if err != nil {
		t.Fatalf("PullFocus(%q, %d) failed: %v", lens, toFrame, err)
	}
	return view
}

func mustGrade(t *testing.T, c *impl.CocLadder, lens string, tile, depth, stop int) impl.TileView {
	t.Helper()
	view, err := c.GradeTile(lens, tile, depth, stop)
	if err != nil {
		t.Fatalf("GradeTile(%q, %d, %d, %d) failed: %v", lens, tile, depth, stop, err)
	}
	return view
}

func TestRebindSpecAdoptsLimits(t *testing.T) {
	c := impl.NewCocLadder(testLadderSpec())
	if got := c.Spec(); got != testLadderSpec() {
		t.Fatalf("Spec() = %+v, want %+v", got, testLadderSpec())
	}
	if count := c.LensCount(); count != 0 {
		t.Fatalf("LensCount() = %d, want 0", count)
	}
	grown := testLadderSpec()
	grown.MaxTilesPerLens = 32
	grown.MaxSweepStep = 16
	if err := c.RebindSpec(grown); err != nil {
		t.Fatalf("RebindSpec failed: %v", err)
	}
	if got := c.Spec(); got != grown {
		t.Fatalf("Spec() = %+v, want %+v", got, grown)
	}
	if err := c.RebindSpec(impl.LadderSpec{}); !errors.Is(err, impl.ErrInvalidSpec) {
		t.Fatalf("RebindSpec with an empty spec = %v, want ErrInvalidSpec", err)
	}
	if got := c.Spec(); got != grown {
		t.Fatalf("Spec() after a rejected rebind = %+v, want %+v", got, grown)
	}
	if counters := c.Counters(); counters.Tiles != 0 {
		t.Fatalf("Counters() = %+v, want an empty ladder", counters)
	}
}

func TestAttachLensReportsStops(t *testing.T) {
	c := impl.NewCocLadder(testLadderSpec())
	view := mustAttach(t, c, "wide", 3)
	if view.ID != "wide" || view.Stops != 3 || view.Tiles != 0 || view.Marks != 0 {
		t.Fatalf("AttachLens = %+v, want an empty three-stop lens", view)
	}
	if view.Focus != 0 || view.Cursor != -1 || view.Revision != 0 {
		t.Fatalf("AttachLens = %+v, want no focus pulled yet", view)
	}
	for stop, want := range map[int]int{0: 4, 1: 8, 2: 12} {
		got, err := c.StopCoC("wide", stop)
		if err != nil {
			t.Fatalf("StopCoC(%d) failed: %v", stop, err)
		}
		if got != want {
			t.Fatalf("StopCoC(%d) = %d, want %d", stop, got, want)
		}
	}
	if _, err := c.StopCoC("wide", 3); !errors.Is(err, impl.ErrStopMissing) {
		t.Fatalf("StopCoC above the ladder = %v, want ErrStopMissing", err)
	}
	if _, err := c.StopCoC("wide", -1); !errors.Is(err, impl.ErrStopMissing) {
		t.Fatalf("StopCoC below the ladder = %v, want ErrStopMissing", err)
	}
	stored, ok := c.LensInfo("wide")
	if !ok || stored != view {
		t.Fatalf("LensInfo = %+v/%v, want the attached lens", stored, ok)
	}
	if count := c.LensCount(); count != 1 {
		t.Fatalf("LensCount() = %d, want 1", count)
	}
	if _, err := c.AttachLens("wide", 2); !errors.Is(err, impl.ErrLensExists) {
		t.Fatalf("duplicate AttachLens = %v, want ErrLensExists", err)
	}
	if counters := c.Counters(); counters.Attaches != 1 {
		t.Fatalf("Counters() = %+v, want one attach", counters)
	}
}

func TestAddFocusMarkOrdersTimeline(t *testing.T) {
	c := impl.NewCocLadder(testLadderSpec())
	mustAttach(t, c, "wide", 3)
	first := mustMark(t, c, "wide", 0, 10)
	if first.Lens != "wide" || first.AtFrame != 0 || first.Depth != 10 {
		t.Fatalf("AddFocusMark = %+v, want depth 10 at frame 0", first)
	}
	mustMark(t, c, "wide", 10, 20)
	mustMark(t, c, "wide", 20, 30)
	marks := c.ListMarks("wide")
	if len(marks) != 3 {
		t.Fatalf("ListMarks = %+v, want three marks", marks)
	}
	for i, want := range []int{0, 10, 20} {
		if marks[i].AtFrame != want {
			t.Fatalf("marks[%d] = %+v, want frame %d", i, marks[i], want)
		}
	}
	stored, ok := c.MarkAt("wide", 10)
	if !ok || stored.Depth != 20 {
		t.Fatalf("MarkAt(10) = %+v/%v, want depth 20", stored, ok)
	}
	if _, ok := c.MarkAt("wide", 11); ok {
		t.Fatal("MarkAt(11) reported a mark on an empty frame")
	}
	if _, err := c.AddFocusMark("wide", 10, 25); !errors.Is(err, impl.ErrMarkOrder) {
		t.Fatalf("AddFocusMark at a used frame = %v, want ErrMarkOrder", err)
	}
	if counters := c.Counters(); counters.Marks != 3 {
		t.Fatalf("Counters() = %+v, want three marks", counters)
	}
}

func TestPullFocusMovesCursor(t *testing.T) {
	c := impl.NewCocLadder(testLadderSpec())
	mustAttach(t, c, "wide", 3)
	mustMark(t, c, "wide", 0, 10)
	mustMark(t, c, "wide", 10, 20)
	mustMark(t, c, "wide", 20, 30)
	focus := mustPull(t, c, "wide", 15)
	if focus.Cursor != 10 || focus.Depth != 20 || focus.Revision != 1 {
		t.Fatalf("PullFocus(15) = %+v, want cursor 10, depth 20, revision 1", focus)
	}
	if cursor, ok := c.FocusCursor("wide"); !ok || cursor != 10 {
		t.Fatalf("FocusCursor() = %d/%v, want 10/true", cursor, ok)
	}
	focus = mustPull(t, c, "wide", 20)
	if focus.Cursor != 20 || focus.Depth != 30 || focus.Revision != 2 {
		t.Fatalf("PullFocus(20) = %+v, want cursor 20, depth 30, revision 2", focus)
	}
	if _, err := c.PullFocus("wide", 12); !errors.Is(err, impl.ErrFocusRewind) {
		t.Fatalf("PullFocus backwards = %v, want ErrFocusRewind", err)
	}
	if counters := c.Counters(); counters.Pulls != 2 {
		t.Fatalf("Counters() = %+v, want two pulls", counters)
	}
}

func TestPullFocusMarksTilesStale(t *testing.T) {
	c := impl.NewCocLadder(testLadderSpec())
	mustAttach(t, c, "wide", 3)
	mustMark(t, c, "wide", 0, 10)
	mustMark(t, c, "wide", 10, 20)
	mustPull(t, c, "wide", 0)
	mustGrade(t, c, "wide", 1, 10, 0)
	mustGrade(t, c, "wide", 2, 10, 0)
	if graded := c.TilesGraded("wide"); graded != 2 {
		t.Fatalf("TilesGraded() = %d, want 2", graded)
	}
	if debt := c.SweepDebt("wide"); debt != 0 {
		t.Fatalf("SweepDebt() = %d, want 0", debt)
	}
	mustPull(t, c, "wide", 10)
	if debt := c.SweepDebt("wide"); debt != 2 {
		t.Fatalf("SweepDebt() after pull = %d, want 2", debt)
	}
	if graded := c.TilesGraded("wide"); graded != 0 {
		t.Fatalf("TilesGraded() after pull = %d, want 0", graded)
	}
	stale, ok := c.TileInfo("wide", 1)
	if !ok || stale.State != impl.TileStale || stale.Revision != 1 {
		t.Fatalf("TileInfo(1) after pull = %+v/%v, want a stale tile of revision 1", stale, ok)
	}
	sweep, err := c.Sweep("wide", 8)
	if err != nil {
		t.Fatalf("Sweep failed: %v", err)
	}
	if sweep.Examined != 2 || sweep.Graded != 2 || sweep.Remaining != 0 || !sweep.Done {
		t.Fatalf("Sweep = %+v, want two regraded tiles and done", sweep)
	}
	graded, ok := c.TileInfo("wide", 1)
	if !ok || graded.State != impl.TileGraded || graded.Revision != 2 || graded.CoC != 4 {
		t.Fatalf("TileInfo(1) after sweep = %+v/%v, want a graded revision-2 tile with CoC 4", graded, ok)
	}
	if debt := c.SweepDebt("wide"); debt != 0 {
		t.Fatalf("SweepDebt() after sweep = %d, want 0", debt)
	}
	if counters := c.Counters(); counters.Stale != 2 {
		t.Fatalf("Counters() = %+v, want two staled tiles", counters)
	}
}

func TestGradeTileReportsCoC(t *testing.T) {
	c := impl.NewCocLadder(testLadderSpec())
	mustAttach(t, c, "wide", 4)
	mustMark(t, c, "wide", 0, 10)
	mustPull(t, c, "wide", 0)
	inFocus := mustGrade(t, c, "wide", 7, 10, 0)
	if inFocus.CoC != 0 || inFocus.State != impl.TileGraded || inFocus.Revision != 1 {
		t.Fatalf("GradeTile(in focus) = %+v, want zero CoC at revision 1", inFocus)
	}
	if inFocus.Depth != 10 || inFocus.Stop != 0 || inFocus.Tile != 7 {
		t.Fatalf("GradeTile(in focus) = %+v, want the graded depth, stop and tile", inFocus)
	}
	near := mustGrade(t, c, "wide", 8, 12, 0)
	if near.CoC != 2 {
		t.Fatalf("GradeTile(depth 12) = %+v, want CoC 2", near)
	}
	far := mustGrade(t, c, "wide", 9, 1000, 0)
	if far.CoC != 4 {
		t.Fatalf("GradeTile(far, stop 0) = %+v, want the stop cap 4", far)
	}
	wider := mustGrade(t, c, "wide", 10, 1000, 1)
	if wider.CoC != 8 {
		t.Fatalf("GradeTile(far, stop 1) = %+v, want the stop cap 8", wider)
	}
	stored, ok := c.TileInfo("wide", 9)
	if !ok || stored.CoC != 4 {
		t.Fatalf("TileInfo(9) = %+v/%v, want CoC 4", stored, ok)
	}
	tiles := c.ListTiles("wide")
	if len(tiles) != 4 {
		t.Fatalf("ListTiles = %+v, want four tiles", tiles)
	}
	for i, want := range []int{7, 8, 9, 10} {
		if tiles[i].Tile != want {
			t.Fatalf("tiles[%d] = %+v, want tile %d", i, tiles[i], want)
		}
	}
	if counters := c.Counters(); counters.Grades != 4 {
		t.Fatalf("Counters() = %+v, want four grades", counters)
	}
}

func TestSweepRegradesWithinBudget(t *testing.T) {
	c := impl.NewCocLadder(testLadderSpec())
	mustAttach(t, c, "wide", 3)
	mustMark(t, c, "wide", 0, 10)
	mustMark(t, c, "wide", 10, 20)
	mustPull(t, c, "wide", 0)
	for _, tile := range []int{1, 2, 3} {
		mustGrade(t, c, "wide", tile, 10, 0)
	}
	mustPull(t, c, "wide", 10)
	first, err := c.Sweep("wide", 2)
	if err != nil {
		t.Fatalf("Sweep(2) failed: %v", err)
	}
	if first.Examined != 2 || first.Graded != 2 || first.Remaining != 1 || first.Done {
		t.Fatalf("Sweep(2) = %+v, want two graded and one remaining", first)
	}
	if graded := c.TilesGraded("wide"); graded != 2 {
		t.Fatalf("TilesGraded() = %d, want 2", graded)
	}
	if debt := c.SweepDebt("wide"); debt != 1 {
		t.Fatalf("SweepDebt() = %d, want 1", debt)
	}
	second, err := c.Sweep("wide", 2)
	if err != nil {
		t.Fatalf("second Sweep failed: %v", err)
	}
	if second.Examined != 1 || second.Graded != 1 || second.Remaining != 0 || !second.Done {
		t.Fatalf("second Sweep = %+v, want the last tile regraded", second)
	}
	if graded := c.TilesGraded("wide"); graded != 3 {
		t.Fatalf("TilesGraded() = %d, want 3", graded)
	}
	if counters := c.Counters(); counters.Sweeps != 2 {
		t.Fatalf("Counters() = %+v, want two sweeps", counters)
	}
}

func TestDropTileRetiresTile(t *testing.T) {
	c := impl.NewCocLadder(testLadderSpec())
	mustAttach(t, c, "wide", 3)
	mustGrade(t, c, "wide", 1, 0, 0)
	mustGrade(t, c, "wide", 2, 0, 0)
	dropped, err := c.DropTile("wide", 2)
	if err != nil {
		t.Fatalf("DropTile failed: %v", err)
	}
	if dropped.Tile != 2 || dropped.State != impl.TileRetired {
		t.Fatalf("DropTile = %+v, want the retired tile", dropped)
	}
	if tiles := c.ListTiles("wide"); len(tiles) != 1 || tiles[0].Tile != 1 {
		t.Fatalf("ListTiles = %+v, want only tile 1", tiles)
	}
	if graded := c.TilesGraded("wide"); graded != 1 {
		t.Fatalf("TilesGraded() = %d, want 1", graded)
	}
	if _, err := c.DropTile("wide", 2); !errors.Is(err, impl.ErrTileMissing) {
		t.Fatalf("second DropTile = %v, want ErrTileMissing", err)
	}
	if counters := c.Counters(); counters.Drops != 1 {
		t.Fatalf("Counters() = %+v, want one drop", counters)
	}
}

func TestAttachRejectsDuplicateAndCaps(t *testing.T) {
	limits := testLadderSpec()
	limits.MaxLenses = 2
	c := impl.NewCocLadder(limits)
	mustAttach(t, c, "a", 2)
	mustAttach(t, c, "b", 2)
	if _, err := c.AttachLens("c", 2); !errors.Is(err, impl.ErrLensCap) {
		t.Fatalf("AttachLens over the lens cap = %v, want ErrLensCap", err)
	}
	if _, err := c.AttachLens("a", 2); !errors.Is(err, impl.ErrLensExists) {
		t.Fatalf("duplicate AttachLens = %v, want ErrLensExists", err)
	}
	if _, err := c.AttachLens("", 2); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("AttachLens with an empty id = %v, want ErrInvalidArgument", err)
	}
	if _, err := c.AttachLens("x", 0); !errors.Is(err, impl.ErrStopMissing) {
		t.Fatalf("AttachLens with no stops = %v, want ErrStopMissing", err)
	}
	if _, err := c.AttachLens("x", limits.MaxStops+1); !errors.Is(err, impl.ErrStopMissing) {
		t.Fatalf("AttachLens over the stop cap = %v, want ErrStopMissing", err)
	}
	if count := c.LensCount(); count != 2 {
		t.Fatalf("LensCount() = %d, want 2", count)
	}
}

func TestGradeRejectsCapAndMissingLens(t *testing.T) {
	limits := testLadderSpec()
	limits.MaxTilesPerLens = 2
	c := impl.NewCocLadder(limits)
	mustAttach(t, c, "wide", 3)
	mustGrade(t, c, "wide", 1, 0, 0)
	mustGrade(t, c, "wide", 2, 0, 0)
	if _, err := c.GradeTile("wide", 3, 0, 0); !errors.Is(err, impl.ErrTileCap) {
		t.Fatalf("GradeTile over the tile cap = %v, want ErrTileCap", err)
	}
	if _, err := c.GradeTile("nope", 1, 0, 0); !errors.Is(err, impl.ErrLensMissing) {
		t.Fatalf("GradeTile on a missing lens = %v, want ErrLensMissing", err)
	}
	if graded := c.TilesGraded("wide"); graded != 2 {
		t.Fatalf("TilesGraded() = %d, want 2", graded)
	}
}

func TestGradeRejectsStopAndDepth(t *testing.T) {
	c := impl.NewCocLadder(testLadderSpec())
	mustAttach(t, c, "wide", 2)
	if _, err := c.GradeTile("wide", 1, 0, 2); !errors.Is(err, impl.ErrStopMissing) {
		t.Fatalf("GradeTile above the ladder = %v, want ErrStopMissing", err)
	}
	if _, err := c.GradeTile("wide", 1, 0, -1); !errors.Is(err, impl.ErrStopMissing) {
		t.Fatalf("GradeTile below the ladder = %v, want ErrStopMissing", err)
	}
	if _, err := c.GradeTile("wide", 1, -1, 0); !errors.Is(err, impl.ErrDepthRange) {
		t.Fatalf("GradeTile with a negative depth = %v, want ErrDepthRange", err)
	}
	if _, err := c.GradeTile("wide", 1, testLadderSpec().MaxDepth+1, 0); !errors.Is(err, impl.ErrDepthRange) {
		t.Fatalf("GradeTile beyond the depth range = %v, want ErrDepthRange", err)
	}
	if tiles := c.ListTiles("wide"); len(tiles) != 0 {
		t.Fatalf("ListTiles = %+v, want no tiles after rejected grades", tiles)
	}
	if graded := c.TilesGraded("wide"); graded != 0 {
		t.Fatalf("TilesGraded() = %d, want 0", graded)
	}
}

func TestGradeRejectsRepeatAtSameRevision(t *testing.T) {
	c := impl.NewCocLadder(testLadderSpec())
	mustAttach(t, c, "wide", 3)
	mustMark(t, c, "wide", 0, 10)
	mustMark(t, c, "wide", 10, 20)
	mustPull(t, c, "wide", 0)
	first := mustGrade(t, c, "wide", 5, 10, 0)
	if first.Revision != 1 {
		t.Fatalf("GradeTile = %+v, want revision 1", first)
	}
	if _, err := c.GradeTile("wide", 5, 10, 1); !errors.Is(err, impl.ErrGradeRepeat) {
		t.Fatalf("second GradeTile at the same revision = %v, want ErrGradeRepeat", err)
	}
	mustPull(t, c, "wide", 10)
	regraded := mustGrade(t, c, "wide", 5, 10, 1)
	if regraded.Revision != 2 || regraded.CoC != 8 || regraded.Stop != 1 {
		t.Fatalf("GradeTile after pull = %+v, want revision 2 with CoC 8", regraded)
	}
	if counters := c.Counters(); counters.Grades != 2 {
		t.Fatalf("Counters() = %+v, want two grades", counters)
	}
}

func TestPullFocusRejectsRewindAndMissingMark(t *testing.T) {
	c := impl.NewCocLadder(testLadderSpec())
	mustAttach(t, c, "wide", 3)
	if _, err := c.PullFocus("wide", 5); !errors.Is(err, impl.ErrMarkMissing) {
		t.Fatalf("PullFocus without marks = %v, want ErrMarkMissing", err)
	}
	mustMark(t, c, "wide", 0, 10)
	mustMark(t, c, "wide", 10, 20)
	if _, err := c.AddFocusMark("wide", 5, 15); !errors.Is(err, impl.ErrMarkOrder) {
		t.Fatalf("AddFocusMark out of order = %v, want ErrMarkOrder", err)
	}
	if _, err := c.AddFocusMark("wide", 10, 30); !errors.Is(err, impl.ErrMarkOrder) {
		t.Fatalf("AddFocusMark at a used frame = %v, want ErrMarkOrder", err)
	}
	if _, ok := c.MarkAt("wide", 5); ok {
		t.Fatal("MarkAt(5) reported a mark on an empty frame")
	}
	mustPull(t, c, "wide", 10)
	if _, err := c.RemoveFocusMark("wide", 7); !errors.Is(err, impl.ErrMarkMissing) {
		t.Fatalf("RemoveFocusMark on an empty frame = %v, want ErrMarkMissing", err)
	}
	if _, err := c.PullFocus("wide", 5); !errors.Is(err, impl.ErrFocusRewind) {
		t.Fatalf("PullFocus behind the cursor = %v, want ErrFocusRewind", err)
	}
	if marks := c.ListMarks("wide"); len(marks) != 2 {
		t.Fatalf("ListMarks = %+v, want two marks", marks)
	}
}

func TestSweepRejectsBudget(t *testing.T) {
	c := impl.NewCocLadder(testLadderSpec())
	mustAttach(t, c, "wide", 3)
	if _, err := c.Sweep("wide", 0); !errors.Is(err, impl.ErrSweepBudget) {
		t.Fatalf("Sweep(0) = %v, want ErrSweepBudget", err)
	}
	if _, err := c.Sweep("wide", testLadderSpec().MaxSweepStep+1); !errors.Is(err, impl.ErrSweepBudget) {
		t.Fatalf("Sweep over the step cap = %v, want ErrSweepBudget", err)
	}
	if _, err := c.Sweep("nope", 1); !errors.Is(err, impl.ErrLensMissing) {
		t.Fatalf("Sweep on a missing lens = %v, want ErrLensMissing", err)
	}
	if counters := c.Counters(); counters.Sweeps != 0 {
		t.Fatalf("Counters() = %+v, want no completed sweeps", counters)
	}
}

func TestExportAndImportTablesRoundTrip(t *testing.T) {
	c := impl.NewCocLadder(testLadderSpec())
	mustAttach(t, c, "wide", 3)
	mustMark(t, c, "wide", 0, 10)
	mustMark(t, c, "wide", 10, 20)
	mustPull(t, c, "wide", 0)
	for _, tile := range []int{1, 2, 3} {
		mustGrade(t, c, "wide", tile, 10, 0)
	}
	mustPull(t, c, "wide", 10)
	if sweep, err := c.Sweep("wide", 1); err != nil || sweep.Graded != 1 {
		t.Fatalf("Sweep(1) = %+v/%v, want one regraded tile", sweep, err)
	}
	data, err := c.ExportTables()
	if err != nil {
		t.Fatalf("ExportTables failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportTables returned empty tables")
	}
	loaded := impl.NewCocLadder(testLadderSpec())
	if err := loaded.ImportTables(data); err != nil {
		t.Fatalf("ImportTables failed: %v", err)
	}
	if count := loaded.LensCount(); count != 1 {
		t.Fatalf("LensCount() after import = %d, want 1", count)
	}
	view, ok := loaded.LensInfo("wide")
	if !ok || view.Tiles != 3 || view.Marks != 2 || view.Focus != 20 || view.Cursor != 10 || view.Revision != 2 {
		t.Fatalf("LensInfo after import = %+v/%v, want the pulled lens with three tiles", view, ok)
	}
	if debt := loaded.SweepDebt("wide"); debt != 2 {
		t.Fatalf("SweepDebt() after import = %d, want 2", debt)
	}
	sweep, err := loaded.Sweep("wide", 8)
	if err != nil {
		t.Fatalf("Sweep after import failed: %v", err)
	}
	if sweep.Examined != 2 || sweep.Graded != 2 || sweep.Remaining != 0 || !sweep.Done {
		t.Fatalf("Sweep after import = %+v, want the remaining tiles regraded", sweep)
	}
	mustGrade(t, loaded, "wide", 4, 40, 0)
	if tiles := loaded.ListTiles("wide"); len(tiles) != 4 {
		t.Fatalf("ListTiles after import = %+v, want four tiles", tiles)
	}
	if counters := loaded.Counters(); counters.Tiles != 4 {
		t.Fatalf("Counters() after import = %+v, want four tiles", counters)
	}
	bad := [][]byte{nil, {}, []byte("{"), data[:len(data)/2]}
	for index, payload := range bad {
		if err := loaded.ImportTables(payload); !errors.Is(err, impl.ErrBadTables) {
			t.Fatalf("ImportTables(payload %d) = %v, want ErrBadTables", index, err)
		}
	}
	if count := loaded.LensCount(); count != 1 {
		t.Fatalf("LensCount() after bad imports = %d, want 1", count)
	}
	if tiles := loaded.ListTiles("wide"); len(tiles) != 4 {
		t.Fatalf("ListTiles after bad imports = %+v, want four tiles", tiles)
	}
}

func TestConcurrentGradesOnDistinctLenses(t *testing.T) {
	limits := testLadderSpec()
	limits.MaxLenses = 4
	c := impl.NewCocLadder(limits)
	lenses := []string{"l0", "l1", "l2", "l3"}
	for _, id := range lenses {
		mustAttach(t, c, id, 2)
		mustMark(t, c, id, 0, 5)
		mustPull(t, c, id, 0)
	}
	errs := make([]error, len(lenses))
	var wg sync.WaitGroup
	for i, id := range lenses {
		wg.Add(1)
		go func(index int, lens string) {
			defer wg.Done()
			_, errs[index] = c.GradeTile(lens, index+1, 5, 0)
		}(i, id)
	}
	wg.Wait()
	for i, id := range lenses {
		if errs[i] != nil {
			t.Fatalf("GradeTile(%q) failed: %v", id, errs[i])
		}
		view, ok := c.LensInfo(id)
		if !ok || view.Tiles != 1 {
			t.Fatalf("LensInfo(%q) = %+v/%v, want one graded tile", id, view, ok)
		}
		tile, ok := c.TileInfo(id, i+1)
		if !ok || tile.CoC != 0 || tile.State != impl.TileGraded {
			t.Fatalf("TileInfo(%q, %d) = %+v/%v, want an in-focus graded tile", id, i+1, tile, ok)
		}
	}
	if counters := c.Counters(); counters.Grades != int64(len(lenses)) {
		t.Fatalf("Counters() = %+v, want %d grades", counters, len(lenses))
	}
}
