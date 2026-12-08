package task

import (
	"errors"
	"math"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-render-09"
)

func tessConfig() impl.TessConfig {
	return impl.TessConfig{
		MaxPatches:        8,
		Levels:            []int{1, 2, 3, 4, 6, 8},
		TargetEdgePixels:  10,
		CurvatureWeight:   1,
		FrameVertexBudget: 1000,
	}
}

func tessPatch(id string, vertices [3]string, screen [3]float64, neighbors [3]string) impl.TessPatch {
	return impl.TessPatch{
		ID:        id,
		Vertices:  vertices,
		Screen:    screen,
		Neighbors: neighbors,
	}
}

func tessQuad() (impl.TessPatch, impl.TessPatch) {
	first := tessPatch("p1", [3]string{"a", "b", "c"}, [3]float64{40, 40, 40}, [3]string{"p2", "p2", "p2"})
	second := tessPatch("p2", [3]string{"b", "c", "a"}, [3]float64{20, 20, 20}, [3]string{"p1", "p1", "p1"})
	return first, second
}

func newTess(t *testing.T, cfg impl.TessConfig, patches ...impl.TessPatch) *impl.PatchTessFactor {
	t.Helper()
	p := impl.NewPatchTessFactor(cfg)
	for _, patch := range patches {
		if err := p.RegisterPatch(patch); err != nil {
			t.Fatalf("RegisterPatch(%q) failed: %v", patch.ID, err)
		}
	}
	if _, err := p.BuildEdges(); err != nil {
		t.Fatalf("BuildEdges failed: %v", err)
	}
	return p
}

func mustFactors(t *testing.T, p *impl.PatchTessFactor, id string) impl.TessFactors {
	t.Helper()
	factors, err := p.Factors(id)
	if err != nil {
		t.Fatalf("Factors(%q) failed: %v", id, err)
	}
	return factors
}

func TestRegisterPatchValidation(t *testing.T) {
	cfg := tessConfig()
	cfg.MaxPatches = 1
	p := impl.NewPatchTessFactor(cfg)
	invalid := []impl.TessPatch{
		tessPatch("", [3]string{"a", "b", "c"}, [3]float64{1, 1, 1}, [3]string{"", "", ""}),
		tessPatch("bad", [3]string{"", "b", "c"}, [3]float64{1, 1, 1}, [3]string{"", "", ""}),
		tessPatch("bad", [3]string{"a", "a", "c"}, [3]float64{1, 1, 1}, [3]string{"", "", ""}),
		tessPatch("bad", [3]string{"a", "b", "c"}, [3]float64{-1, 1, 1}, [3]string{"", "", ""}),
		tessPatch("bad", [3]string{"a", "b", "c"}, [3]float64{1, math.NaN(), 1}, [3]string{"", "", ""}),
		tessPatch("bad", [3]string{"a", "b", "c"}, [3]float64{1, 1, 1}, [3]string{"", "", ""}),
	}
	invalid[5].Curvature = -1
	for i, patch := range invalid {
		if err := p.RegisterPatch(patch); !errors.Is(err, impl.ErrInvalidPatch) {
			t.Fatalf("invalid case %d error = %v, want ErrInvalidPatch", i, err)
		}
	}
	good := tessPatch("p1", [3]string{"a", "b", "c"}, [3]float64{40, 40, 40}, [3]string{"", "", ""})
	if err := p.RegisterPatch(good); err != nil {
		t.Fatalf("valid registration failed: %v", err)
	}
	if err := p.RegisterPatch(good); !errors.Is(err, impl.ErrPatchExists) {
		t.Fatalf("duplicate error = %v, want ErrPatchExists", err)
	}
	other := tessPatch("p2", [3]string{"b", "c", "d"}, [3]float64{10, 10, 10}, [3]string{"", "", ""})
	if err := p.RegisterPatch(other); !errors.Is(err, impl.ErrPatchFull) {
		t.Fatalf("over capacity error = %v, want ErrPatchFull", err)
	}
	if _, ok := p.Patch("p1"); !ok {
		t.Fatalf("Patch(p1) not found")
	}
	if stats := p.Stats(); stats.Patches != 1 || stats.Rejected < len(invalid) {
		t.Fatalf("stats = %+v, want one patch and at least %d rejections", stats, len(invalid))
	}
}

func TestEdgeKeyCanonical(t *testing.T) {
	p := impl.NewPatchTessFactor(tessConfig())
	first := p.EdgeKey("b", "a")
	second := p.EdgeKey("a", "b")
	if first == "" || first != second {
		t.Fatalf("EdgeKey is not symmetric: %q vs %q", first, second)
	}
	if first != "a|b" {
		t.Fatalf("EdgeKey = %q, want the sorted pair a|b", first)
	}
	if p.EdgeKey("v2", "v10") != p.EdgeKey("v10", "v2") {
		t.Fatalf("EdgeKey does not sort mixed length vertex ids")
	}
}

func TestBuildEdgesSharedFactorMax(t *testing.T) {
	p := impl.NewPatchTessFactor(tessConfig())
	first, second := tessQuad()
	for _, patch := range []impl.TessPatch{first, second} {
		if err := p.RegisterPatch(patch); err != nil {
			t.Fatalf("RegisterPatch failed: %v", err)
		}
	}
	count, err := p.BuildEdges()
	if err != nil {
		t.Fatalf("BuildEdges failed: %v", err)
	}
	if count != 3 {
		t.Fatalf("unique edges = %d, want 3", count)
	}
	for _, pair := range [][2]string{{"a", "b"}, {"b", "c"}, {"c", "a"}} {
		key := p.EdgeKey(pair[0], pair[1])
		factor, err := p.EdgeFactor(key)
		if err != nil {
			t.Fatalf("EdgeFactor(%q) failed: %v", key, err)
		}
		if factor != 4 {
			t.Fatalf("edge %q factor = %d, want the larger proposal 4", key, factor)
		}
	}
	left := mustFactors(t, p, "p1")
	right := mustFactors(t, p, "p2")
	if left.Outer != [3]int{4, 4, 4} || right.Outer != [3]int{4, 4, 4} {
		t.Fatalf("outer factors = %v/%v, want both sides normalized to 4", left.Outer, right.Outer)
	}
	if left.Inner != 4 || right.Inner != 4 {
		t.Fatalf("inner factors = %d/%d, want 4", left.Inner, right.Inner)
	}
	if stats := p.Stats(); stats.Edges != 3 || stats.Generation != 1 {
		t.Fatalf("stats = %+v, want 3 edges and generation 1", stats)
	}
}

func TestFactorsFollowSharedEdgeOrder(t *testing.T) {
	p := impl.NewPatchTessFactor(tessConfig())
	first := tessPatch("p1", [3]string{"a", "b", "c"}, [3]float64{40, 20, 30}, [3]string{"p2", "p2", "p2"})
	second := tessPatch("p2", [3]string{"b", "c", "a"}, [3]float64{10, 30, 20}, [3]string{"p1", "p1", "p1"})
	for _, patch := range []impl.TessPatch{first, second} {
		if err := p.RegisterPatch(patch); err != nil {
			t.Fatalf("RegisterPatch failed: %v", err)
		}
	}
	if _, err := p.BuildEdges(); err != nil {
		t.Fatalf("BuildEdges failed: %v", err)
	}
	left := mustFactors(t, p, "p1")
	right := mustFactors(t, p, "p2")
	if left.Outer != [3]int{4, 2, 3} {
		t.Fatalf("p1 outer = %v, want the edge maxima [4,2,3]", left.Outer)
	}
	if right.Outer != [3]int{2, 3, 4} {
		t.Fatalf("p2 outer = %v, want [2,3,4] matching its own edge order", right.Outer)
	}
	if left.Inner != 2 || right.Inner != 2 {
		t.Fatalf("inner = %d/%d, want the minimum 2", left.Inner, right.Inner)
	}
	ab, err := p.EdgeFactor(p.EdgeKey("a", "b"))
	if err != nil || ab != 4 {
		t.Fatalf("ab factor = %d/%v, want 4", ab, err)
	}
	bc, err := p.EdgeFactor(p.EdgeKey("b", "c"))
	if err != nil || bc != 2 {
		t.Fatalf("bc factor = %d/%v, want 2", bc, err)
	}
	ca, err := p.EdgeFactor(p.EdgeKey("c", "a"))
	if err != nil || ca != 3 {
		t.Fatalf("ca factor = %d/%v, want 3", ca, err)
	}
}

func TestFactorsAreDiscreteLevels(t *testing.T) {
	cfg := tessConfig()
	p := impl.NewPatchTessFactor(cfg)
	first := tessPatch("p1", [3]string{"a", "b", "c"}, [3]float64{25, 25, 25}, [3]string{"p2", "p2", "p2"})
	second := tessPatch("p2", [3]string{"b", "c", "a"}, [3]float64{5, 5, 5}, [3]string{"p1", "p1", "p1"})
	first.Curvature = 0.5
	for _, patch := range []impl.TessPatch{first, second} {
		if err := p.RegisterPatch(patch); err != nil {
			t.Fatalf("RegisterPatch failed: %v", err)
		}
	}
	if _, err := p.BuildEdges(); err != nil {
		t.Fatalf("BuildEdges failed: %v", err)
	}
	allowed := map[int]bool{}
	for _, level := range cfg.Levels {
		allowed[level] = true
	}
	for _, id := range []string{"p1", "p2"} {
		factors := mustFactors(t, p, id)
		minimum := factors.Outer[0]
		for i, outer := range factors.Outer {
			if !allowed[outer] {
				t.Fatalf("%s outer %d = %d, want a discrete level", id, i, outer)
			}
			if outer < minimum {
				minimum = outer
			}
		}
		if factors.Inner != minimum {
			t.Fatalf("%s inner = %d, want the outer minimum %d", id, factors.Inner, minimum)
		}
	}
}

func TestMissingAdjacencyBaseOnly(t *testing.T) {
	p := impl.NewPatchTessFactor(tessConfig())
	isolated := tessPatch("solo", [3]string{"a", "b", "c"}, [3]float64{40, 40, 40}, [3]string{"", "", ""})
	if err := p.RegisterPatch(isolated); err != nil {
		t.Fatalf("RegisterPatch failed: %v", err)
	}
	if _, err := p.BuildEdges(); err != nil {
		t.Fatalf("BuildEdges failed: %v", err)
	}
	factors := mustFactors(t, p, "solo")
	if !factors.BaseOnly {
		t.Fatalf("isolated patch was not marked base only: %+v", factors)
	}
	if factors.Outer != [3]int{1, 1, 1} || factors.Inner != 1 {
		t.Fatalf("isolated factors = %+v, want a single segment triangle", factors)
	}
	p.BeginFrame(100)
	batch, err := p.BuildFrame()
	if err != nil {
		t.Fatalf("BuildFrame failed: %v", err)
	}
	if len(batch.Outputs) != 1 {
		t.Fatalf("outputs = %d, want 1", len(batch.Outputs))
	}
	output := batch.Outputs[0]
	if !output.BaseOnly || output.Vertices != 3 {
		t.Fatalf("base output = %+v, want a three vertex base triangle", output)
	}
}

func TestBuildFrameBudgetScaleUniform(t *testing.T) {
	cfg := tessConfig()
	p := impl.NewPatchTessFactor(cfg)
	first, second := tessQuad()
	for _, patch := range []impl.TessPatch{first, second} {
		if err := p.RegisterPatch(patch); err != nil {
			t.Fatalf("RegisterPatch failed: %v", err)
		}
	}
	if _, err := p.BuildEdges(); err != nil {
		t.Fatalf("BuildEdges failed: %v", err)
	}
	p.BeginFrame(12)
	batch, err := p.BuildFrame()
	if err != nil {
		t.Fatalf("BuildFrame failed: %v", err)
	}
	if batch.Scale <= 0 || batch.Scale >= 1 {
		t.Fatalf("scale = %v, want a value inside (0,1)", batch.Scale)
	}
	if batch.Vertices > 12 {
		t.Fatalf("vertices = %d, want at most the budget 12", batch.Vertices)
	}
	if len(batch.Outputs) != 2 {
		t.Fatalf("outputs = %d, want 2", len(batch.Outputs))
	}
	left, right := batch.Outputs[0], batch.Outputs[1]
	if left.Outer != right.Outer {
		t.Fatalf("shared edges diverged under scaling: %v vs %v", left.Outer, right.Outer)
	}
	if left.Vertices != right.Vertices {
		t.Fatalf("patch vertex counts differ: %d vs %d", left.Vertices, right.Vertices)
	}
	total := 0
	for _, output := range batch.Outputs {
		for _, outer := range output.Outer {
			if outer < 1 {
				t.Fatalf("output %s has a non positive segment count %d", output.PatchID, outer)
			}
		}
		total += output.Vertices
	}
	if total != batch.Vertices {
		t.Fatalf("batch vertices = %d, want the output sum %d", batch.Vertices, total)
	}
	if left.Outer == [3]int{4, 4, 4} {
		t.Fatalf("over budget batch kept the full factor")
	}
	if left.Inner != 2 || right.Inner != 2 {
		t.Fatalf("inner after scaling = %d/%d, want the scaled minimum 2", left.Inner, right.Inner)
	}
}

func TestBuildFrameWithinBudgetNoScale(t *testing.T) {
	p := newTess(t, tessConfig(), func() impl.TessPatch {
		first, _ := tessQuad()
		return first
	}(), func() impl.TessPatch {
		_, second := tessQuad()
		return second
	}())
	p.BeginFrame(1000)
	batch, err := p.BuildFrame()
	if err != nil {
		t.Fatalf("BuildFrame failed: %v", err)
	}
	if batch.Scale != 1 {
		t.Fatalf("scale = %v, want 1 when the budget is sufficient", batch.Scale)
	}
	if batch.Vertices != 24 {
		t.Fatalf("vertices = %d, want 24 from two factor four patches", batch.Vertices)
	}
	if len(batch.Outputs) != 2 {
		t.Fatalf("outputs = %d, want 2", len(batch.Outputs))
	}
	for _, output := range batch.Outputs {
		if output.Outer != [3]int{4, 4, 4} || output.Vertices != 12 {
			t.Fatalf("output = %+v, want outer 4 and 12 vertices", output)
		}
	}
}

func TestBuildFrameRequiresEdgesAndFrame(t *testing.T) {
	cfg := tessConfig()
	empty := impl.NewPatchTessFactor(cfg)
	if _, err := empty.BuildEdges(); !errors.Is(err, impl.ErrNoPatches) {
		t.Fatalf("empty BuildEdges error = %v, want ErrNoPatches", err)
	}
	if _, err := empty.BuildFrame(); !errors.Is(err, impl.ErrNoPatches) {
		t.Fatalf("empty BuildFrame error = %v, want ErrNoPatches", err)
	}
	p := impl.NewPatchTessFactor(cfg)
	first, _ := tessQuad()
	if err := p.RegisterPatch(first); err != nil {
		t.Fatalf("RegisterPatch failed: %v", err)
	}
	if _, err := p.Factors("p1"); !errors.Is(err, impl.ErrNotBuilt) {
		t.Fatalf("factors before build error = %v, want ErrNotBuilt", err)
	}
	p.BeginFrame(100)
	if _, err := p.BuildFrame(); !errors.Is(err, impl.ErrNotBuilt) {
		t.Fatalf("frame before edge build error = %v, want ErrNotBuilt", err)
	}
	if _, err := p.BuildEdges(); err != nil {
		t.Fatalf("BuildEdges failed: %v", err)
	}
	fresh := impl.NewPatchTessFactor(cfg)
	if err := fresh.RegisterPatch(first); err != nil {
		t.Fatalf("RegisterPatch failed: %v", err)
	}
	if _, err := fresh.BuildEdges(); err != nil {
		t.Fatalf("BuildEdges failed: %v", err)
	}
	if _, err := fresh.BuildFrame(); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("frame without BeginFrame error = %v, want ErrNoFrame", err)
	}
}

func TestDisplacementVersionStaleAndRebuild(t *testing.T) {
	p := newTess(t, tessConfig(), func() impl.TessPatch {
		first, _ := tessQuad()
		return first
	}(), func() impl.TessPatch {
		_, second := tessQuad()
		return second
	}())
	if err := p.SetDisplacementVersion("p1", 0); !errors.Is(err, impl.ErrVersionRegress) {
		t.Fatalf("same version error = %v, want ErrVersionRegress", err)
	}
	if err := p.SetDisplacementVersion("ghost", 1); !errors.Is(err, impl.ErrPatchNotFound) {
		t.Fatalf("unknown patch error = %v, want ErrPatchNotFound", err)
	}
	if err := p.SetDisplacementVersion("p1", 1); err != nil {
		t.Fatalf("version bump failed: %v", err)
	}
	if _, err := p.Factors("p1"); !errors.Is(err, impl.ErrPatchStale) {
		t.Fatalf("stale factors error = %v, want ErrPatchStale", err)
	}
	p.BeginFrame(1000)
	if _, err := p.BuildFrame(); !errors.Is(err, impl.ErrPatchStale) {
		t.Fatalf("stale frame error = %v, want ErrPatchStale", err)
	}
	if _, err := p.BuildEdges(); err != nil {
		t.Fatalf("rebuild failed: %v", err)
	}
	factors := mustFactors(t, p, "p1")
	if factors.Outer != [3]int{4, 4, 4} {
		t.Fatalf("rebuilt factors = %+v, want outer 4", factors)
	}
	batch, err := p.BuildFrame()
	if err != nil {
		t.Fatalf("frame after rebuild failed: %v", err)
	}
	if batch.Scale != 1 || batch.Vertices != 24 {
		t.Fatalf("rebuilt batch = %+v, want the full 24 vertices", batch)
	}
	if got := p.Stats().Generation; got != 2 {
		t.Fatalf("Generation = %d, want 2", got)
	}
}

func TestEdgeFactorUnknown(t *testing.T) {
	p := newTess(t, tessConfig(), func() impl.TessPatch {
		first, _ := tessQuad()
		return first
	}(), func() impl.TessPatch {
		_, second := tessQuad()
		return second
	}())
	if _, err := p.EdgeFactor("a|zzz"); !errors.Is(err, impl.ErrEdgeNotFound) {
		t.Fatalf("unknown edge error = %v, want ErrEdgeNotFound", err)
	}
	if _, err := p.EdgeFactor(""); !errors.Is(err, impl.ErrEdgeNotFound) {
		t.Fatalf("blank edge error = %v, want ErrEdgeNotFound", err)
	}
}

func TestBeginFrameBudgetAndStats(t *testing.T) {
	p := newTess(t, tessConfig(), func() impl.TessPatch {
		first, _ := tessQuad()
		return first
	}(), func() impl.TessPatch {
		_, second := tessQuad()
		return second
	}())
	first := p.BeginFrame(6)
	if first != 1 {
		t.Fatalf("first frame = %d, want 1", first)
	}
	if got := p.Stats().Budget; got != 6 {
		t.Fatalf("budget = %d, want 6", got)
	}
	batch, err := p.BuildFrame()
	if err != nil {
		t.Fatalf("BuildFrame failed: %v", err)
	}
	if batch.Vertices > 6 {
		t.Fatalf("vertices = %d, want at most 6", batch.Vertices)
	}
	second := p.BeginFrame(0)
	if second != first+1 {
		t.Fatalf("second frame = %d, want %d", second, first+1)
	}
	if got := p.Stats().Budget; got != 1000 {
		t.Fatalf("default budget = %d, want the config 1000", got)
	}
	full, err := p.BuildFrame()
	if err != nil {
		t.Fatalf("full BuildFrame failed: %v", err)
	}
	if full.Scale != 1 || full.Vertices != 24 {
		t.Fatalf("full batch = %+v, want the unscaled 24 vertices", full)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	cfg := tessConfig()
	p := impl.NewPatchTessFactor(cfg)
	first, second := tessQuad()
	for _, patch := range []impl.TessPatch{first, second} {
		if err := p.RegisterPatch(patch); err != nil {
			t.Fatalf("RegisterPatch failed: %v", err)
		}
	}
	if _, err := p.BuildEdges(); err != nil {
		t.Fatalf("BuildEdges failed: %v", err)
	}
	p.BeginFrame(1000)
	before, err := p.BuildFrame()
	if err != nil {
		t.Fatalf("BuildFrame failed: %v", err)
	}
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("snapshot is empty")
	}
	restored := impl.NewPatchTessFactor(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if _, ok := restored.Patch("p1"); !ok {
		t.Fatalf("patch missing after restore")
	}
	left := mustFactors(t, restored, "p1")
	if left.Outer != [3]int{4, 4, 4} {
		t.Fatalf("restored factors = %+v, want outer 4", left)
	}
	factor, err := restored.EdgeFactor(restored.EdgeKey("a", "b"))
	if err != nil || factor != 4 {
		t.Fatalf("restored edge factor = %d/%v, want 4", factor, err)
	}
	after, err := restored.BuildFrame()
	if err != nil {
		t.Fatalf("BuildFrame after restore failed: %v", err)
	}
	if !reflect.DeepEqual(after, before) {
		t.Fatalf("batch after restore = %+v, want %+v", after, before)
	}
}

func TestRestoreRejectsMalformed(t *testing.T) {
	cfg := tessConfig()
	p := newTess(t, cfg, func() impl.TessPatch {
		first, _ := tessQuad()
		return first
	}(), func() impl.TessPatch {
		_, second := tessQuad()
		return second
	}())
	before := p.Stats()
	if err := p.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := p.Restore([]byte("not a tessellation snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if after := p.Stats(); after != before {
		t.Fatalf("stats after rejected restore = %+v, want %+v", after, before)
	}
	if _, ok := p.Patch("p1"); !ok {
		t.Fatalf("patch lost after rejected restore")
	}
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := p.Restore(data[:len(data)/2]); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("truncated restore error = %v, want ErrBadSnapshot", err)
	}
}

func TestConcurrentBuildFrameDeterministic(t *testing.T) {
	p := newTess(t, tessConfig(), func() impl.TessPatch {
		first, _ := tessQuad()
		return first
	}(), func() impl.TessPatch {
		_, second := tessQuad()
		return second
	}())
	p.BeginFrame(12)
	const workers = 8
	var wg sync.WaitGroup
	batches := make(chan impl.TessBatch, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			batch, err := p.BuildFrame()
			batches <- batch
			errs <- err
		}()
	}
	wg.Wait()
	close(batches)
	close(errs)
	first := impl.TessBatch{}
	index := 0
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent BuildFrame error = %v", err)
		}
	}
	for batch := range batches {
		if index == 0 {
			first = batch
		} else if !reflect.DeepEqual(batch, first) {
			t.Fatalf("concurrent batches differ: %+v vs %+v", batch, first)
		}
		index++
	}
	if index != workers {
		t.Fatalf("batches = %d, want %d", index, workers)
	}
	if first.Vertices != 12 || first.Scale <= 0 || first.Scale >= 1 {
		t.Fatalf("concurrent batch = %+v, want the same scaled 12 vertices", first)
	}
	if got := p.Stats().Frame; got != 1 {
		t.Fatalf("Frame = %d, want 1", got)
	}
}
