package task

import (
	"errors"
	"math"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-render-07"
)

func pomConfig() impl.PomConfig {
	return impl.PomConfig{
		MaxMaterials:     8,
		MaxMipLevels:     8,
		MaxStepsPerPixel: 64,
		MaxFrameSteps:    100000,
		BisectSteps:      6,
	}
}

func flatHeights(width, height int, value float64) []float64 {
	heights := make([]float64, width*height)
	for i := range heights {
		heights[i] = value
	}
	return heights
}

func pomMaterial(id string, width, height int, heights []float64) impl.PomMaterial {
	return impl.PomMaterial{
		ID:          id,
		Width:       width,
		Height:      height,
		Heights:     heights,
		HeightScale: 1,
		Version:     1,
		Silhouette:  0,
		Wrap:        true,
	}
}

func newPom(t *testing.T, cfg impl.PomConfig, m impl.PomMaterial) *impl.PomMinmaxMarch {
	t.Helper()
	p := impl.NewPomMinmaxMarch(cfg)
	if err := p.RegisterMaterial(m); err != nil {
		t.Fatalf("RegisterMaterial failed: %v", err)
	}
	if _, err := p.BuildPyramid(m.ID); err != nil {
		t.Fatalf("BuildPyramid failed: %v", err)
	}
	return p
}

func defaultPomRay() impl.PomRay {
	return impl.PomRay{
		Origin:      impl.PomVec2{U: 0.5, V: 0.5},
		Direction:   impl.PomVec2{V: -1},
		StartHeight: 1,
		MaxDistance: 1,
	}
}

func mustMarch(t *testing.T, p *impl.PomMinmaxMarch, id string, ray impl.PomRay) impl.PomResult {
	t.Helper()
	result, err := p.March(id, ray)
	if err != nil {
		t.Fatalf("March failed: %v", err)
	}
	return result
}

func TestRegisterMaterialValidation(t *testing.T) {
	cfg := pomConfig()
	cfg.MaxMaterials = 1
	p := impl.NewPomMinmaxMarch(cfg)
	invalid := []impl.PomMaterial{
		{ID: "", Width: 2, Height: 2, Heights: flatHeights(2, 2, 0.5), HeightScale: 1},
		{ID: "bad", Width: 0, Height: 2, HeightScale: 1},
		{ID: "bad", Width: 2, Height: 2, Heights: flatHeights(2, 2, 0.5)[:3], HeightScale: 1},
		{ID: "bad", Width: 2, Height: 2, Heights: []float64{0, 0, 0, 1.2}, HeightScale: 1},
		{ID: "bad", Width: 2, Height: 2, Heights: flatHeights(2, 2, 0.5), HeightScale: -0.1},
		{ID: "bad", Width: 2, Height: 2, Heights: flatHeights(2, 2, 0.5), HeightScale: 1, Silhouette: 1.5},
	}
	for i, m := range invalid {
		if err := p.RegisterMaterial(m); !errors.Is(err, impl.ErrInvalidMaterial) {
			t.Fatalf("invalid case %d error = %v, want ErrInvalidMaterial", i, err)
		}
	}
	valid := pomMaterial("stone", 4, 4, flatHeights(4, 4, 0.5))
	if err := p.RegisterMaterial(valid); err != nil {
		t.Fatalf("valid registration failed: %v", err)
	}
	if err := p.RegisterMaterial(valid); !errors.Is(err, impl.ErrMaterialExists) {
		t.Fatalf("duplicate error = %v, want ErrMaterialExists", err)
	}
	if err := p.RegisterMaterial(pomMaterial("second", 2, 2, flatHeights(2, 2, 0.5))); !errors.Is(err, impl.ErrMaterialFull) {
		t.Fatalf("over capacity error = %v, want ErrMaterialFull", err)
	}
	if _, ok := p.Material("second"); ok {
		t.Fatalf("second material unexpectedly registered")
	}
	if got := p.Stats().Materials; got != 1 {
		t.Fatalf("Materials = %d, want 1", got)
	}
	if got := p.Stats().Rejected; got < len(invalid) {
		t.Fatalf("Rejected = %d, want at least %d", got, len(invalid))
	}
}

func TestBuildPyramidShapeAndCoverage(t *testing.T) {
	p := impl.NewPomMinmaxMarch(pomConfig())
	heights := flatHeights(8, 8, 0.5)
	heights[0] = 0.2
	heights[63] = 0.9
	m := pomMaterial("stone", 8, 8, heights)
	if err := p.RegisterMaterial(m); err != nil {
		t.Fatalf("RegisterMaterial failed: %v", err)
	}
	pyramid, err := p.BuildPyramid("stone")
	if err != nil {
		t.Fatalf("BuildPyramid failed: %v", err)
	}
	if pyramid.MaterialID != "stone" || pyramid.Version != 1 || pyramid.Generation != 1 {
		t.Fatalf("pyramid header = %+v, want material stone version 1 generation 1", pyramid)
	}
	if len(pyramid.Levels) < 3 {
		t.Fatalf("levels = %d, want at least 3", len(pyramid.Levels))
	}
	previous := pyramid.Levels[0]
	if previous.Level != 0 || previous.Width != 8 || previous.Height != 8 {
		t.Fatalf("level 0 = %+v, want the original 8x8 grid", previous)
	}
	if len(previous.Min) != 64 || len(previous.Max) != 64 {
		t.Fatalf("level 0 arrays = %d/%d, want 64 entries", len(previous.Min), len(previous.Max))
	}
	for i := 1; i < len(pyramid.Levels); i++ {
		level := pyramid.Levels[i]
		if level.Level != i {
			t.Fatalf("level %d reports index %d", i, level.Level)
		}
		if level.Width != (previous.Width+1)/2 || level.Height != (previous.Height+1)/2 {
			t.Fatalf("level %d dims = %dx%d, want %dx%d", i, level.Width, level.Height, (previous.Width+1)/2, (previous.Height+1)/2)
		}
		if len(level.Min) != level.Width*level.Height || len(level.Max) != level.Width*level.Height {
			t.Fatalf("level %d arrays do not match %dx%d", i, level.Width, level.Height)
		}
		previous = level
	}
	previous = pyramid.Levels[1]
	blockMin, blockMax := heights[0], heights[0]
	for _, cell := range []int{0, 1, 8, 9} {
		if heights[cell] < blockMin {
			blockMin = heights[cell]
		}
		if heights[cell] > blockMax {
			blockMax = heights[cell]
		}
	}
	if len(previous.Min) != 16 || len(previous.Max) != 16 {
		t.Fatalf("level 1 arrays = %d/%d, want 16 entries", len(previous.Min), len(previous.Max))
	}
	if math.Abs(previous.Min[0]-blockMin) > 1e-12 || math.Abs(previous.Max[0]-blockMax) > 1e-12 {
		t.Fatalf("level 1 interval = [%v,%v], want the 2x2 block [%v,%v]", previous.Min[0], previous.Max[0], blockMin, blockMax)
	}
	levels, err := p.Pyramid("stone")
	if err != nil {
		t.Fatalf("Pyramid failed: %v", err)
	}
	if !reflect.DeepEqual(levels, pyramid.Levels) {
		t.Fatalf("Pyramid disagrees with BuildPyramid")
	}
	if got := p.Stats().Pyramids; got != 1 {
		t.Fatalf("Pyramids = %d, want 1", got)
	}
}

func TestMarchRequiresBuiltPyramid(t *testing.T) {
	p := impl.NewPomMinmaxMarch(pomConfig())
	if err := p.RegisterMaterial(pomMaterial("stone", 4, 4, flatHeights(4, 4, 0.5))); err != nil {
		t.Fatalf("RegisterMaterial failed: %v", err)
	}
	if _, err := p.March("stone", defaultPomRay()); !errors.Is(err, impl.ErrPyramidNotBuilt) {
		t.Fatalf("march before build error = %v, want ErrPyramidNotBuilt", err)
	}
	if _, err := p.March("ghost", defaultPomRay()); !errors.Is(err, impl.ErrMaterialNotFound) {
		t.Fatalf("unknown material error = %v, want ErrMaterialNotFound", err)
	}
	if _, err := p.BuildPyramid("ghost"); !errors.Is(err, impl.ErrMaterialNotFound) {
		t.Fatalf("unknown build error = %v, want ErrMaterialNotFound", err)
	}
	if _, err := p.Pyramid("ghost"); !errors.Is(err, impl.ErrMaterialNotFound) {
		t.Fatalf("unknown pyramid error = %v, want ErrMaterialNotFound", err)
	}
}

func TestMarchFlatHeightExactHit(t *testing.T) {
	cfg := pomConfig()
	p := newPom(t, cfg, pomMaterial("stone", 4, 4, flatHeights(4, 4, 0.5)))
	p.BeginFrame(1000)
	result := mustMarch(t, p, "stone", defaultPomRay())
	if !result.Hit || result.Culled || result.Approximate {
		t.Fatalf("flat result = %+v, want a plain hit", result)
	}
	if math.Abs(result.UV.U-0.5) > 1e-6 || math.Abs(result.UV.V-0.0) > 1e-6 {
		t.Fatalf("hit uv = %+v, want (0.5,0)", result.UV)
	}
	if math.Abs(result.Height-0.5) > 1e-6 {
		t.Fatalf("hit height = %v, want 0.5", result.Height)
	}
	if result.Steps <= 0 || result.Steps > cfg.MaxStepsPerPixel {
		t.Fatalf("steps = %d, want in (0,%d]", result.Steps, cfg.MaxStepsPerPixel)
	}
	if result.Bisections > cfg.BisectSteps {
		t.Fatalf("bisections = %d, want at most %d", result.Bisections, cfg.BisectSteps)
	}
	if got := p.Stats().Hits; got != 1 {
		t.Fatalf("Hits = %d, want 1", got)
	}
	if got := p.Stats().Marches; got != 1 {
		t.Fatalf("Marches = %d, want 1", got)
	}
}

func TestMarchZeroHeightScaleReturnsBase(t *testing.T) {
	m := pomMaterial("flat", 4, 4, flatHeights(4, 4, 0.5))
	m.HeightScale = 0
	p := newPom(t, pomConfig(), m)
	ray := defaultPomRay()
	ray.Origin = impl.PomVec2{U: 0.25, V: 0.75}
	result := mustMarch(t, p, "flat", ray)
	if result.Hit || result.Culled || result.Approximate {
		t.Fatalf("zero scale result = %+v, want a plain base sample", result)
	}
	if result.UV != ray.Origin {
		t.Fatalf("zero scale uv = %+v, want the base %+v", result.UV, ray.Origin)
	}
	if result.Steps != 0 {
		t.Fatalf("zero scale steps = %d, want 0", result.Steps)
	}
}

func TestMarchThinPeakStillHits(t *testing.T) {
	heights := flatHeights(8, 8, 0)
	heights[3*8+3] = 1
	p := newPom(t, pomConfig(), pomMaterial("peak", 8, 8, heights))
	p.BeginFrame(1000)
	ray := impl.PomRay{
		Origin:      impl.PomVec2{U: 0.05, V: 0.43},
		Direction:   impl.PomVec2{U: 1},
		StartHeight: 1,
		MaxDistance: 1,
	}
	result := mustMarch(t, p, "peak", ray)
	if !result.Hit || result.Approximate {
		t.Fatalf("thin peak result = %+v, want a hit without approximation", result)
	}
	if result.UV.U < 0.35 || result.UV.U > 0.52 {
		t.Fatalf("thin peak u = %v, want the texel around 0.44", result.UV.U)
	}
	if math.Abs(result.Height-1) > 1e-6 {
		t.Fatalf("thin peak height = %v, want 1", result.Height)
	}
}

func TestMarchSilhouetteCulled(t *testing.T) {
	m := pomMaterial("thin", 4, 4, flatHeights(4, 4, 0.05))
	m.Silhouette = 0.2
	p := newPom(t, pomConfig(), m)
	result := mustMarch(t, p, "thin", defaultPomRay())
	if !result.Hit {
		t.Fatalf("result = %+v, want a hit", result)
	}
	if !result.Culled {
		t.Fatalf("height below the silhouette threshold was not culled")
	}
}

func TestHeightVersionInvalidation(t *testing.T) {
	p := newPom(t, pomConfig(), pomMaterial("stone", 4, 4, flatHeights(4, 4, 0.5)))
	if err := p.SetHeightVersion("stone", 1); !errors.Is(err, impl.ErrVersionRegress) {
		t.Fatalf("same version error = %v, want ErrVersionRegress", err)
	}
	if err := p.SetHeightVersion("ghost", 2); !errors.Is(err, impl.ErrMaterialNotFound) {
		t.Fatalf("unknown material error = %v, want ErrMaterialNotFound", err)
	}
	if err := p.SetHeightVersion("stone", 2); err != nil {
		t.Fatalf("version bump failed: %v", err)
	}
	if _, err := p.March("stone", defaultPomRay()); !errors.Is(err, impl.ErrPyramidStale) {
		t.Fatalf("march on stale pyramid error = %v, want ErrPyramidStale", err)
	}
	rebuilt, err := p.BuildPyramid("stone")
	if err != nil {
		t.Fatalf("rebuild failed: %v", err)
	}
	if rebuilt.Version != 2 || rebuilt.Generation != 2 {
		t.Fatalf("rebuilt pyramid = %+v, want version 2 generation 2", rebuilt)
	}
	if _, err := p.March("stone", defaultPomRay()); err != nil {
		t.Fatalf("march after rebuild failed: %v", err)
	}
	if got := p.Stats().Generation; got != 2 {
		t.Fatalf("Generation = %d, want 2", got)
	}
}

func TestFrameStepBudgetApproximate(t *testing.T) {
	heights := flatHeights(8, 8, 0)
	heights[0] = 1
	cfg := pomConfig()
	cfg.MaxStepsPerPixel = 8
	p := newPom(t, cfg, pomMaterial("peak", 8, 8, heights))
	if frame := p.BeginFrame(1); frame < 1 {
		t.Fatalf("BeginFrame = %d, want a positive frame", frame)
	}
	ray := defaultPomRay()
	ray.MaxDistance = 0.3
	result := mustMarch(t, p, "peak", ray)
	if !result.Approximate || result.Hit {
		t.Fatalf("budget result = %+v, want an approximate miss", result)
	}
	if result.Steps > 1 {
		t.Fatalf("steps = %d, want at most the frame budget 1", result.Steps)
	}
	if got := p.FrameSteps(); got != result.Steps {
		t.Fatalf("FrameSteps = %d, want %d", got, result.Steps)
	}
	second := mustMarch(t, p, "peak", ray)
	if !second.Approximate || second.Steps != 0 {
		t.Fatalf("second march = %+v, want an approximate result without steps", second)
	}
	if got := p.Stats().Approximate; got < 2 {
		t.Fatalf("Approximate = %d, want at least 2", got)
	}
}

func TestBeginFrameResetsCounters(t *testing.T) {
	p := newPom(t, pomConfig(), pomMaterial("stone", 4, 4, flatHeights(4, 4, 0.5)))
	first := p.BeginFrame(50)
	if first < 1 {
		t.Fatalf("first frame = %d, want a positive number", first)
	}
	mustMarch(t, p, "stone", defaultPomRay())
	if p.FrameSteps() <= 0 {
		t.Fatalf("FrameSteps = %d after a hit, want a positive count", p.FrameSteps())
	}
	second := p.BeginFrame(50)
	if second != first+1 {
		t.Fatalf("second frame = %d, want %d", second, first+1)
	}
	if got := p.FrameSteps(); got != 0 {
		t.Fatalf("FrameSteps after BeginFrame = %d, want 0", got)
	}
	mustMarch(t, p, "stone", defaultPomRay())
	if got := p.Stats().Frame; got != second {
		t.Fatalf("Stats frame = %d, want %d", got, second)
	}
	if got := p.Stats().FrameSteps; got <= 0 {
		t.Fatalf("Stats frame steps = %d, want a positive count", got)
	}
}

func TestMarchMissReturnsOrigin(t *testing.T) {
	p := newPom(t, pomConfig(), pomMaterial("stone", 4, 4, flatHeights(4, 4, 0.5)))
	ray := impl.PomRay{
		Origin:      impl.PomVec2{U: 0.2, V: 0.2},
		Direction:   impl.PomVec2{V: -1},
		StartHeight: 1,
		MaxDistance: 0.1,
	}
	result := mustMarch(t, p, "stone", ray)
	if result.Hit || result.Approximate || result.Culled {
		t.Fatalf("short ray result = %+v, want a plain miss", result)
	}
	if result.UV != ray.Origin {
		t.Fatalf("miss uv = %+v, want the base %+v", result.UV, ray.Origin)
	}
	if got := p.Stats().Misses; got != 1 {
		t.Fatalf("Misses = %d, want 1", got)
	}
}

func TestMarchInvalidRay(t *testing.T) {
	p := newPom(t, pomConfig(), pomMaterial("stone", 4, 4, flatHeights(4, 4, 0.5)))
	if _, err := p.March("stone", impl.PomRay{Origin: impl.PomVec2{U: 0.5, V: 0.5}, StartHeight: 1, MaxDistance: 1}); !errors.Is(err, impl.ErrInvalidRay) {
		t.Fatalf("zero direction error = %v, want ErrInvalidRay", err)
	}
	badDistance := defaultPomRay()
	badDistance.MaxDistance = 0
	if _, err := p.March("stone", badDistance); !errors.Is(err, impl.ErrInvalidRay) {
		t.Fatalf("zero distance error = %v, want ErrInvalidRay", err)
	}
	badHeight := defaultPomRay()
	badHeight.StartHeight = 0
	if _, err := p.March("stone", badHeight); !errors.Is(err, impl.ErrInvalidRay) {
		t.Fatalf("zero start height error = %v, want ErrInvalidRay", err)
	}
	if got := p.Stats().Marches; got != 0 {
		t.Fatalf("Marches = %d after rejected rays, want 0", got)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	cfg := pomConfig()
	p := newPom(t, cfg, pomMaterial("stone", 4, 4, flatHeights(4, 4, 0.5)))
	p.BeginFrame(200)
	before := mustMarch(t, p, "stone", defaultPomRay())
	stepsBefore := p.FrameSteps()
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("snapshot is empty")
	}
	restored := impl.NewPomMinmaxMarch(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if _, ok := restored.Material("stone"); !ok {
		t.Fatalf("material missing after restore")
	}
	if got := restored.FrameSteps(); got != stepsBefore {
		t.Fatalf("restored frame steps = %d, want %d", got, stepsBefore)
	}
	after := mustMarch(t, restored, "stone", defaultPomRay())
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("march after restore = %+v, want %+v", after, before)
	}
	levelsBefore, err := p.Pyramid("stone")
	if err != nil {
		t.Fatalf("Pyramid failed: %v", err)
	}
	levelsAfter, err := restored.Pyramid("stone")
	if err != nil {
		t.Fatalf("restored Pyramid failed: %v", err)
	}
	if !reflect.DeepEqual(levelsBefore, levelsAfter) {
		t.Fatalf("restored pyramid differs")
	}
	if restored.Stats().Materials != p.Stats().Materials {
		t.Fatalf("restored material count differs")
	}
}

func TestRestoreRejectsMalformed(t *testing.T) {
	p := newPom(t, pomConfig(), pomMaterial("stone", 4, 4, flatHeights(4, 4, 0.5)))
	before := p.Stats()
	if err := p.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := p.Restore([]byte("not a pom snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if after := p.Stats(); after != before {
		t.Fatalf("stats after rejected restore = %+v, want %+v", after, before)
	}
	if _, err := p.March("stone", defaultPomRay()); err != nil {
		t.Fatalf("march after rejected restore failed: %v", err)
	}
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := p.Restore(data[:len(data)/2]); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("truncated restore error = %v, want ErrBadSnapshot", err)
	}
}

func TestConcurrentMarchDeterministic(t *testing.T) {
	p := newPom(t, pomConfig(), pomMaterial("stone", 4, 4, flatHeights(4, 4, 0.5)))
	p.BeginFrame(500)
	ray := defaultPomRay()
	const workers = 8
	var wg sync.WaitGroup
	results := make(chan impl.PomResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := p.March("stone", ray)
			results <- result
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	totalSteps := 0
	first := impl.PomResult{}
	index := 0
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent march error = %v", err)
		}
	}
	for result := range results {
		if index == 0 {
			first = result
		} else if !reflect.DeepEqual(result, first) {
			t.Fatalf("concurrent march results differ: %+v vs %+v", result, first)
		}
		index++
		totalSteps += result.Steps
	}
	if index != workers {
		t.Fatalf("results = %d, want %d", index, workers)
	}
	if got := p.FrameSteps(); got != totalSteps {
		t.Fatalf("FrameSteps = %d, want the sum %d", got, totalSteps)
	}
	if got := p.Stats().Marches; got != workers {
		t.Fatalf("Marches = %d, want %d", got, workers)
	}
}
