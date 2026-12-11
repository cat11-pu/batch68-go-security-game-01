package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch69-go-game-ui-layout-dirty-reflow"
)

func testCacheConfig() impl.CacheConfig {
	return impl.CacheConfig{
		MaxRuns:             4,
		MaxBreakpoints:      8,
		MaxWidth:            64,
		MaxComparePerLayout: 64,
	}
}

func registerTestRun(t *testing.T, c *impl.BreakCache, id string, runes int) impl.RunView {
	t.Helper()
	view, err := c.RegisterRun(id, runes)
	if err != nil {
		t.Fatalf("RegisterRun(%q,%d): %v", id, runes, err)
	}
	return view
}

func runSnapshot(t *testing.T, c *impl.BreakCache, id string) impl.RunView {
	t.Helper()
	view, ok := c.RunInfo(id)
	if !ok {
		t.Fatalf("RunInfo(%q): run is missing", id)
	}
	return view
}

func setTestWidth(t *testing.T, c *impl.BreakCache, id string, width int) impl.RunView {
	t.Helper()
	view, err := c.SetWidthBudget(id, width)
	if err != nil {
		t.Fatalf("SetWidthBudget(%q,%d): %v", id, width, err)
	}
	return view
}

func addTestBreak(t *testing.T, c *impl.BreakCache, id string, offset, penalty int) impl.BreakView {
	t.Helper()
	view, err := c.AddBreakpoint(id, offset, penalty)
	if err != nil {
		t.Fatalf("AddBreakpoint(%q,%d,%d): %v", id, offset, penalty, err)
	}
	return view
}

func layoutTestRun(t *testing.T, c *impl.BreakCache, id string) impl.LayoutView {
	t.Helper()
	run := runSnapshot(t, c, id)
	view, err := c.LayOut(id, run.Generation)
	if err != nil {
		t.Fatalf("LayOut(%q,%d): %v", id, run.Generation, err)
	}
	return view
}

func TestApplyLimitsAdoptsCacheBounds(t *testing.T) {
	c := impl.NewBreakCache(testCacheConfig())
	want := impl.CacheConfig{
		MaxRuns:             6,
		MaxBreakpoints:      12,
		MaxWidth:            96,
		MaxComparePerLayout: 128,
	}
	if err := c.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := c.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	if stats := c.Stats(); stats.Runs != 0 || stats.Layouts != 0 || stats.Breakpoints != 0 {
		t.Fatalf("Stats() = %+v, want an empty cache", stats)
	}
}

func TestApplyLimitsRejectsInvalidBounds(t *testing.T) {
	c := impl.NewBreakCache(testCacheConfig())
	bad := testCacheConfig()
	bad.MaxWidth = 0
	if err := c.ApplyLimits(bad); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyLimits with a zero width ceiling = %v, want ErrInvalidArgument", err)
	}
	if got := c.Limits(); got != testCacheConfig() {
		t.Fatalf("Limits() = %+v, want the original bounds", got)
	}
}

func TestRegisterRunReportsBreakState(t *testing.T) {
	c := impl.NewBreakCache(testCacheConfig())
	view := registerTestRun(t, c, "run-a", 40)
	if view.RunID != "run-a" || view.Runes != 40 || view.Generation != 1 {
		t.Fatalf("RegisterRun = %+v, want a forty-rune run at generation 1", view)
	}
	if view.WidthBudget != 0 || view.Breakpoints != 0 || view.Boxes != 0 {
		t.Fatalf("RegisterRun = %+v, want no width, candidates or boxes", view)
	}
	stored := runSnapshot(t, c, "run-a")
	if stored != view {
		t.Fatalf("RunInfo = %+v, want the registered run", stored)
	}
	if stats := c.Stats(); stats.Runs != 1 || stats.Inserts != 1 {
		t.Fatalf("Stats() = %+v, want one registered run", stats)
	}
}

func TestRegisterRunRejectsInvalidArguments(t *testing.T) {
	c := impl.NewBreakCache(testCacheConfig())
	registerTestRun(t, c, "run-a", 40)
	if _, err := c.RegisterRun("", 10); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty run id error = %v, want ErrInvalidArgument", err)
	}
	if _, err := c.RegisterRun("zero-runes", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero rune count error = %v, want ErrInvalidArgument", err)
	}
	if _, err := c.RegisterRun("run-a", 10); !errors.Is(err, impl.ErrRunExists) {
		t.Fatalf("duplicate RegisterRun = %v, want ErrRunExists", err)
	}
	if stats := c.Stats(); stats.Runs != 1 {
		t.Fatalf("Stats() = %+v, want one registered run", stats)
	}
}

func TestEditRunAdvancesGenerationAndEvictsBoxes(t *testing.T) {
	c := impl.NewBreakCache(testCacheConfig())
	registerTestRun(t, c, "run-a", 40)
	setTestWidth(t, c, "run-a", 12)
	layout := layoutTestRun(t, c, "run-a")
	if layout.Boxes == 0 {
		t.Fatalf("LayOut produced no boxes before the edit")
	}
	edited, err := c.EditRun("run-a", 20)
	if err != nil {
		t.Fatalf("EditRun: %v", err)
	}
	if edited.Runes != 20 || edited.Boxes != 0 || edited.Generation != layout.Generation+1 {
		t.Fatalf("EditRun = %+v, want twenty runes at the next generation", edited)
	}
	boxes, err := c.LineBoxes("run-a")
	if err != nil || len(boxes) != 0 {
		t.Fatalf("LineBoxes = %d/%v, want the stale boxes evicted", len(boxes), err)
	}
	if stats := c.Stats(); stats.Edits != 1 {
		t.Fatalf("Stats() = %+v, want one edit", stats)
	}
}

func TestSetWidthBudgetInvalidatesStaleBoxes(t *testing.T) {
	c := impl.NewBreakCache(testCacheConfig())
	registerTestRun(t, c, "run-a", 40)
	first := setTestWidth(t, c, "run-a", 16)
	if first.WidthBudget != 16 || first.Boxes != 0 || first.Generation != 2 {
		t.Fatalf("SetWidthBudget = %+v, want width 16 adopted at generation 2", first)
	}
	if layout := layoutTestRun(t, c, "run-a"); layout.Boxes == 0 {
		t.Fatalf("LayOut produced no boxes at width 16")
	}
	second, err := c.SetWidthBudget("run-a", 8)
	if err != nil {
		t.Fatalf("SetWidthBudget: %v", err)
	}
	if second.WidthBudget != 8 || second.Boxes != 0 || second.Generation != first.Generation+1 {
		t.Fatalf("SetWidthBudget = %+v, want width 8 at the next generation", second)
	}
	if _, ok := c.LineBoxAt("run-a", 0); ok {
		t.Fatalf("LineBoxAt returned a box cached for the old width")
	}
}

func TestLayOutProducesLineBoxes(t *testing.T) {
	c := impl.NewBreakCache(testCacheConfig())
	registerTestRun(t, c, "run-a", 24)
	setTestWidth(t, c, "run-a", 10)
	for _, offset := range []int{5, 10, 15, 20} {
		addTestBreak(t, c, "run-a", offset, 0)
	}
	run := runSnapshot(t, c, "run-a")
	layout, err := c.LayOut("run-a", run.Generation)
	if err != nil {
		t.Fatalf("LayOut: %v", err)
	}
	if layout.RunID != "run-a" || layout.Width != 10 || layout.Generation != run.Generation {
		t.Fatalf("LayOut = %+v, want a layout at width 10 and generation %d", layout, run.Generation)
	}
	if layout.Boxes == 0 || layout.Compared > testCacheConfig().MaxComparePerLayout {
		t.Fatalf("LayOut = %+v, want boxes inside the compare budget", layout)
	}
	boxes, err := c.LineBoxes("run-a")
	if err != nil || len(boxes) != layout.Boxes {
		t.Fatalf("LineBoxes = %d/%v, want %d boxes", len(boxes), err, layout.Boxes)
	}
	first := boxes[0]
	if first.Ordinal != 0 || first.Start != 0 || first.End <= first.Start || first.Width > 10 {
		t.Fatalf("first box = %+v, want a box starting at zero inside the width", first)
	}
	if stored, ok := c.LineBoxAt("run-a", 0); !ok || stored != first {
		t.Fatalf("LineBoxAt = %+v/%v, want the first cached box", stored, ok)
	}
	if stats := c.Stats(); stats.Layouts != 1 {
		t.Fatalf("Stats() = %+v, want one layout", stats)
	}
}

func TestLayOutReusesValidBoxesAfterSameWidth(t *testing.T) {
	c := impl.NewBreakCache(testCacheConfig())
	registerTestRun(t, c, "run-a", 24)
	setTestWidth(t, c, "run-a", 10)
	for _, offset := range []int{5, 10, 15, 20} {
		addTestBreak(t, c, "run-a", offset, 0)
	}
	first := layoutTestRun(t, c, "run-a")
	second, err := c.LayOut("run-a", first.Generation)
	if err != nil {
		t.Fatalf("second LayOut: %v", err)
	}
	if second.Boxes != first.Boxes || second.Reused != first.Boxes {
		t.Fatalf("second LayOut = %+v, want all %d boxes reused", second, first.Boxes)
	}
	reused, rebuilt := c.CacheReuse()
	if reused != first.Boxes || rebuilt != 0 {
		t.Fatalf("CacheReuse = %d/%d, want %d/0", reused, rebuilt, first.Boxes)
	}
	if stats := c.Stats(); stats.Reuses != int64(first.Boxes) {
		t.Fatalf("Stats() = %+v, want %d reused boxes", stats, first.Boxes)
	}
}

func TestLayOutRejectsUnknownRun(t *testing.T) {
	c := impl.NewBreakCache(testCacheConfig())
	if _, err := c.LayOut("ghost", 1); !errors.Is(err, impl.ErrRunMissing) {
		t.Fatalf("LayOut for an unknown run = %v, want ErrRunMissing", err)
	}
	if _, err := c.LineBoxes("ghost"); !errors.Is(err, impl.ErrRunMissing) {
		t.Fatalf("LineBoxes for an unknown run = %v, want ErrRunMissing", err)
	}
	if stats := c.Stats(); stats.Layouts != 0 || stats.Boxes != 0 {
		t.Fatalf("Stats() = %+v, want no layout recorded", stats)
	}
}

func TestAddBreakpointIndexesCandidate(t *testing.T) {
	c := impl.NewBreakCache(testCacheConfig())
	registerTestRun(t, c, "run-a", 24)
	first := addTestBreak(t, c, "run-a", 8, 2)
	if first.RunID != "run-a" || first.Offset != 8 || first.Penalty != 2 || first.Generation != 2 {
		t.Fatalf("AddBreakpoint = %+v, want offset 8 at penalty 2 generation 2", first)
	}
	second := addTestBreak(t, c, "run-a", 4, 0)
	candidates, err := c.Breakpoints("run-a")
	if err != nil || len(candidates) != 2 {
		t.Fatalf("Breakpoints = %d/%v, want two candidates", len(candidates), err)
	}
	if candidates[0].Offset != 4 || candidates[1].Offset != 8 {
		t.Fatalf("Breakpoints = %+v, want offset order 4, 8", candidates)
	}
	stored, ok := c.BreakpointAt("run-a", 4)
	if !ok || stored != second {
		t.Fatalf("BreakpointAt = %+v/%v, want the offset 4 candidate", stored, ok)
	}
	if _, ok := c.BreakpointAt("run-a", 7); ok {
		t.Fatalf("BreakpointAt reported a candidate that was never indexed")
	}
	if stats := c.Stats(); stats.Breakpoints != 2 {
		t.Fatalf("Stats() = %+v, want two candidates", stats)
	}
}

func TestAddBreakpointRejectsDuplicateAndOutOfRange(t *testing.T) {
	c := impl.NewBreakCache(testCacheConfig())
	registerTestRun(t, c, "run-a", 10)
	addTestBreak(t, c, "run-a", 5, 0)
	if _, err := c.AddBreakpoint("run-a", 5, 1); !errors.Is(err, impl.ErrBreakpointExists) {
		t.Fatalf("duplicate AddBreakpoint = %v, want ErrBreakpointExists", err)
	}
	if _, err := c.AddBreakpoint("run-a", 10, 0); !errors.Is(err, impl.ErrBreakpointRange) {
		t.Fatalf("breakpoint at the rune count = %v, want ErrBreakpointRange", err)
	}
	if _, err := c.AddBreakpoint("run-a", -1, 0); !errors.Is(err, impl.ErrBreakpointRange) {
		t.Fatalf("negative breakpoint offset = %v, want ErrBreakpointRange", err)
	}
	if _, err := c.AddBreakpoint("run-a", 2, -1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative penalty = %v, want ErrInvalidArgument", err)
	}
	candidates, err := c.Breakpoints("run-a")
	if err != nil || len(candidates) != 1 || candidates[0].Offset != 5 {
		t.Fatalf("Breakpoints = %+v/%v, want the original candidate only", candidates, err)
	}
}

func TestDropBreakpointRemovesCandidate(t *testing.T) {
	c := impl.NewBreakCache(testCacheConfig())
	registerTestRun(t, c, "run-a", 10)
	addTestBreak(t, c, "run-a", 3, 0)
	addTestBreak(t, c, "run-a", 7, 0)
	if err := c.DropBreakpoint("run-a", 3); err != nil {
		t.Fatalf("DropBreakpoint: %v", err)
	}
	candidates, err := c.Breakpoints("run-a")
	if err != nil || len(candidates) != 1 || candidates[0].Offset != 7 {
		t.Fatalf("Breakpoints = %+v/%v, want only the offset 7 candidate", candidates, err)
	}
	if err := c.DropBreakpoint("run-a", 3); !errors.Is(err, impl.ErrBreakpointMissing) {
		t.Fatalf("dropping an absent breakpoint = %v, want ErrBreakpointMissing", err)
	}
	if stats := c.Stats(); stats.Breakpoints != 1 {
		t.Fatalf("Stats() = %+v, want one live candidate", stats)
	}
}

func TestBreakpointCapacityBudgetRejects(t *testing.T) {
	cfg := testCacheConfig()
	cfg.MaxBreakpoints = 2
	c := impl.NewBreakCache(cfg)
	registerTestRun(t, c, "run-a", 10)
	addTestBreak(t, c, "run-a", 1, 0)
	addTestBreak(t, c, "run-a", 2, 0)
	if _, err := c.AddBreakpoint("run-a", 3, 0); !errors.Is(err, impl.ErrBreakpointCap) {
		t.Fatalf("AddBreakpoint beyond the candidate capacity = %v, want ErrBreakpointCap", err)
	}
	candidates, err := c.Breakpoints("run-a")
	if err != nil || len(candidates) != 2 {
		t.Fatalf("Breakpoints = %d/%v, want the two accepted candidates", len(candidates), err)
	}
	if stats := c.Stats(); stats.Breakpoints != 2 {
		t.Fatalf("Stats() = %+v, want two candidates", stats)
	}
}

func TestSetWidthBudgetRejectsOutOfRange(t *testing.T) {
	c := impl.NewBreakCache(testCacheConfig())
	registerTestRun(t, c, "run-a", 10)
	if _, err := c.SetWidthBudget("run-a", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero width budget = %v, want ErrInvalidArgument", err)
	}
	if _, err := c.SetWidthBudget("run-a", testCacheConfig().MaxWidth+1); !errors.Is(err, impl.ErrWidthBudget) {
		t.Fatalf("width above the ceiling = %v, want ErrWidthBudget", err)
	}
	if width, ok := c.WidthBudget("run-a"); !ok || width != 0 {
		t.Fatalf("WidthBudget = %d/%v, want the untouched zero width", width, ok)
	}
	if _, ok := c.WidthBudget("ghost"); ok {
		t.Fatalf("WidthBudget reported a width for an unknown run")
	}
}

func TestInvalidateEvictsStaleBoxes(t *testing.T) {
	c := impl.NewBreakCache(testCacheConfig())
	registerTestRun(t, c, "run-a", 24)
	setTestWidth(t, c, "run-a", 10)
	layout := layoutTestRun(t, c, "run-a")
	if layout.Boxes == 0 {
		t.Fatalf("LayOut produced no boxes before invalidation")
	}
	evicted, err := c.Invalidate("run-a", layout.Generation+1)
	if err != nil {
		t.Fatalf("Invalidate: %v", err)
	}
	if evicted != layout.Boxes {
		t.Fatalf("Invalidate evicted %d boxes, want %d", evicted, layout.Boxes)
	}
	if boxes, err := c.LineBoxes("run-a"); err != nil || len(boxes) != 0 {
		t.Fatalf("LineBoxes = %d/%v, want every box evicted", len(boxes), err)
	}
	run := runSnapshot(t, c, "run-a")
	if run.Generation != layout.Generation+1 || run.Boxes != 0 {
		t.Fatalf("RunInfo = %+v, want the advanced generation without boxes", run)
	}
	if _, err := c.Invalidate("run-a", layout.Generation); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("Invalidate with an old generation = %v, want ErrStaleGeneration", err)
	}
	if stats := c.Stats(); stats.Invalidations < 1 {
		t.Fatalf("Stats() = %+v, want an invalidation recorded", stats)
	}
}

func TestExportCacheRestoresGenerationAndBoxes(t *testing.T) {
	c := impl.NewBreakCache(testCacheConfig())
	registerTestRun(t, c, "run-a", 24)
	registerTestRun(t, c, "run-b", 16)
	setTestWidth(t, c, "run-a", 10)
	setTestWidth(t, c, "run-b", 8)
	addTestBreak(t, c, "run-a", 5, 0)
	addTestBreak(t, c, "run-a", 10, 0)
	addTestBreak(t, c, "run-b", 4, 0)
	layoutA := layoutTestRun(t, c, "run-a")
	layoutB := layoutTestRun(t, c, "run-b")
	beforeA := runSnapshot(t, c, "run-a")
	beforeB := runSnapshot(t, c, "run-b")
	data, err := c.ExportCache()
	if err != nil {
		t.Fatalf("ExportCache: %v", err)
	}
	restored := impl.NewBreakCache(testCacheConfig())
	if err := restored.LoadCache(data); err != nil {
		t.Fatalf("LoadCache: %v", err)
	}
	if got := runSnapshot(t, restored, "run-a"); got != beforeA {
		t.Fatalf("RunInfo(run-a) = %+v, want %+v", got, beforeA)
	}
	if got := runSnapshot(t, restored, "run-b"); got != beforeB {
		t.Fatalf("RunInfo(run-b) = %+v, want %+v", got, beforeB)
	}
	boxes, err := restored.LineBoxes("run-a")
	if err != nil || len(boxes) != layoutA.Boxes {
		t.Fatalf("LineBoxes(run-a) = %d/%v, want %d boxes", len(boxes), err, layoutA.Boxes)
	}
	if boxesB, err := restored.LineBoxes("run-b"); err != nil || len(boxesB) != layoutB.Boxes {
		t.Fatalf("LineBoxes(run-b) = %d/%v, want %d boxes", len(boxesB), err, layoutB.Boxes)
	}
	candidates, err := restored.Breakpoints("run-b")
	if err != nil || len(candidates) != 1 || candidates[0].Offset != 4 {
		t.Fatalf("Breakpoints(run-b) = %+v/%v, want the exported candidate", candidates, err)
	}
	again, err := restored.LayOut("run-a", beforeA.Generation)
	if err != nil {
		t.Fatalf("LayOut after load: %v", err)
	}
	if again.Boxes != layoutA.Boxes || again.Reused != layoutA.Boxes {
		t.Fatalf("LayOut after load = %+v, want the exported boxes reused", again)
	}
	if stats := restored.Stats(); stats.Runs != 2 || stats.Layouts != 3 {
		t.Fatalf("Stats() after load = %+v, want two runs and the continued layout count", stats)
	}
}

func TestLoadCacheRejectsMalformedPayload(t *testing.T) {
	c := impl.NewBreakCache(testCacheConfig())
	registerTestRun(t, c, "run-a", 10)
	payloads := [][]byte{nil, {}, []byte("{"), []byte("{}"), []byte("null")}
	for i, payload := range payloads {
		if err := c.LoadCache(payload); !errors.Is(err, impl.ErrBadState) {
			t.Fatalf("LoadCache(payload %d) = %v, want ErrBadState", i, err)
		}
		if run := runSnapshot(t, c, "run-a"); run.Generation != 1 || run.Runes != 10 {
			t.Fatalf("RunInfo after payload %d = %+v, want the original run", i, run)
		}
	}
	if stats := c.Stats(); stats.Runs != 1 || stats.Inserts != 1 {
		t.Fatalf("Stats() = %+v, want the original run untouched", stats)
	}
}

func TestConcurrentLayoutsOnSeparateRuns(t *testing.T) {
	cfg := testCacheConfig()
	cfg.MaxRuns = 8
	c := impl.NewBreakCache(cfg)
	ids := []string{"r1", "r2", "r3", "r4"}
	for _, id := range ids {
		registerTestRun(t, c, id, 40)
		setTestWidth(t, c, id, 12)
		for _, offset := range []int{6, 12, 18, 24, 30, 36} {
			addTestBreak(t, c, id, offset, 0)
		}
	}
	generations := make([]uint64, len(ids))
	for i, id := range ids {
		generations[i] = runSnapshot(t, c, id).Generation
	}
	views := make([]impl.LayoutView, len(ids))
	errs := make([]error, len(ids))
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func(index int, run string, generation uint64) {
			defer wg.Done()
			views[index], errs[index] = c.LayOut(run, generation)
		}(i, id, generations[i])
	}
	wg.Wait()
	for i, id := range ids {
		if errs[i] != nil {
			t.Fatalf("LayOut(%q): %v", id, errs[i])
		}
		if views[i].Boxes == 0 {
			t.Fatalf("LayOut(%q) = %+v, want at least one box", id, views[i])
		}
		boxes, err := c.LineBoxes(id)
		if err != nil || len(boxes) != views[i].Boxes {
			t.Fatalf("LineBoxes(%q) = %d/%v, want %d boxes", id, len(boxes), err, views[i].Boxes)
		}
	}
	if stats := c.Stats(); stats.Layouts != 4 {
		t.Fatalf("Stats() = %+v, want four layouts", stats)
	}
}
