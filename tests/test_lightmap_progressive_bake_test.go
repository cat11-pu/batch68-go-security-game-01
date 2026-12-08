package task

import (
	"errors"
	"math"
	"testing"

	impl "gsb/batch68-go-game-render-03"
)

func bakeConfig() impl.BakeConfig {
	return impl.BakeConfig{
		TileSize:          8,
		MaxTilesPerFrame:  16,
		MaxRaysPerFrame:   16,
		MaxSamplesPerTile: 2,
		VarianceThreshold: 1e9,
		MaxPages:          2,
		MaxCharts:         4,
	}
}

func newTestBake() *impl.LightmapProgressiveBake {
	return impl.NewLightmapProgressiveBake(bakeConfig())
}

func chartA() impl.ChartSpec {
	return impl.ChartSpec{ID: "chart-a", Width: 16, Height: 16, Page: 0, Priority: 2}
}

func chartB() impl.ChartSpec {
	return impl.ChartSpec{ID: "chart-b", Width: 16, Height: 16, Page: 0, Priority: 1}
}

func twoLightsCharts() impl.LightSpec {
	return impl.LightSpec{ID: "key", Version: 1, Charts: []string{"chart-a", "chart-b"}}
}

func registerTwoCharts(t *testing.T, b *impl.LightmapProgressiveBake) {
	t.Helper()
	if err := b.RegisterChart(chartA()); err != nil {
		t.Fatalf("register chart a: %v", err)
	}
	if err := b.RegisterChart(chartB()); err != nil {
		t.Fatalf("register chart b: %v", err)
	}
	if err := b.RegisterLight(twoLightsCharts()); err != nil {
		t.Fatalf("register light: %v", err)
	}
}

func TestRegisterChartRejectsZeroWidth(t *testing.T) {
	b := newTestBake()
	spec := chartA()
	spec.Width = 0
	if err := b.RegisterChart(spec); !errors.Is(err, impl.ErrInvalidChart) {
		t.Fatalf("expected ErrInvalidChart, got %v", err)
	}
}

func TestRegisterChartRejectsPageOutOfRange(t *testing.T) {
	b := newTestBake()
	spec := chartA()
	spec.Page = 5
	if err := b.RegisterChart(spec); !errors.Is(err, impl.ErrInvalidChart) {
		t.Fatalf("expected ErrInvalidChart, got %v", err)
	}
}

func TestRegisterChartRejectsDuplicate(t *testing.T) {
	b := newTestBake()
	if err := b.RegisterChart(chartA()); err != nil {
		t.Fatalf("register chart a: %v", err)
	}
	if err := b.RegisterChart(chartA()); !errors.Is(err, impl.ErrChartExists) {
		t.Fatalf("expected ErrChartExists, got %v", err)
	}
}

func TestTileCountMatchesGrid(t *testing.T) {
	b := newTestBake()
	if err := b.RegisterChart(chartA()); err != nil {
		t.Fatalf("register chart: %v", err)
	}
	count, err := b.TileCount("chart-a")
	if err != nil {
		t.Fatalf("tile count: %v", err)
	}
	if count != 4 {
		t.Fatalf("tile count = %d", count)
	}
}

func TestRegisterLightRejectsUnknownChart(t *testing.T) {
	b := newTestBake()
	if err := b.RegisterChart(chartA()); err != nil {
		t.Fatalf("register chart: %v", err)
	}
	light := impl.LightSpec{ID: "key", Version: 1, Charts: []string{"chart-missing"}}
	if err := b.RegisterLight(light); !errors.Is(err, impl.ErrUnknownChart) {
		t.Fatalf("expected ErrUnknownChart, got %v", err)
	}
}

func TestRegisterLightMarksChartsDirty(t *testing.T) {
	b := newTestBake()
	if err := b.RegisterChart(chartA()); err != nil {
		t.Fatalf("register chart: %v", err)
	}
	if err := b.RegisterLight(impl.LightSpec{ID: "key", Version: 1, Charts: []string{"chart-a"}}); err != nil {
		t.Fatalf("register light: %v", err)
	}
	state, ok := b.Chart("chart-a")
	if !ok || !state.Dirty || state.Samples != 0 {
		t.Fatalf("chart must be dirty after light registration: %+v ok=%v", state, ok)
	}
	if got := b.Stats().DirtyMarks; got != 1 {
		t.Fatalf("dirty marks = %d", got)
	}
}

func TestMarkDirtyResetsSamplesAndVersion(t *testing.T) {
	b := newTestBake()
	registerTwoCharts(t, b)
	if _, err := b.BakeFrame(1); err != nil {
		t.Fatalf("bake frame: %v", err)
	}
	before, _ := b.Chart("chart-a")
	if err := b.MarkDirty("chart-a"); err != nil {
		t.Fatalf("mark dirty: %v", err)
	}
	after, _ := b.Chart("chart-a")
	if !after.Dirty || after.Version <= before.Version {
		t.Fatalf("dirty chart version must advance: before=%+v after=%+v", before, after)
	}
	tile, ok := b.Tile("chart-a", 0)
	if !ok || tile.Samples != 0 {
		t.Fatalf("tile samples must be cleared: %+v ok=%v", tile, ok)
	}
}

func TestBakeFrameRespectsTileBudget(t *testing.T) {
	cfg := bakeConfig()
	cfg.MaxTilesPerFrame = 1
	b := impl.NewLightmapProgressiveBake(cfg)
	registerTwoCharts(t, b)
	report, err := b.BakeFrame(1)
	if err != nil {
		t.Fatalf("bake frame: %v", err)
	}
	if report.TilesBaked != 1 {
		t.Fatalf("tiles baked = %d", report.TilesBaked)
	}
	first, _ := b.Tile("chart-a", 0)
	second, _ := b.Tile("chart-a", 1)
	if first.Samples == 0 {
		t.Fatalf("first tile should have samples: %+v", first)
	}
	if second.Samples != 0 {
		t.Fatalf("second tile must wait for the next frame: %+v", second)
	}
}

func TestBakeFrameRespectsRayBudget(t *testing.T) {
	cfg := bakeConfig()
	cfg.MaxRaysPerFrame = 1
	b := impl.NewLightmapProgressiveBake(cfg)
	registerTwoCharts(t, b)
	report, err := b.BakeFrame(1)
	if err != nil {
		t.Fatalf("bake frame: %v", err)
	}
	if report.RaysUsed != 1 {
		t.Fatalf("rays used = %d", report.RaysUsed)
	}
	if !report.BudgetExhausted {
		t.Fatalf("report should flag the exhausted ray budget: %+v", report)
	}
	tile, _ := b.Tile("chart-a", 0)
	if tile.Samples != 1 {
		t.Fatalf("first tile samples = %d", tile.Samples)
	}
}

func TestBakeFrameConvergesAndPublishesPage(t *testing.T) {
	b := newTestBake()
	registerTwoCharts(t, b)
	report, err := b.BakeFrame(1)
	if err != nil {
		t.Fatalf("bake frame: %v", err)
	}
	if len(report.PublishedPages) != 1 || report.PublishedPages[0] != 0 {
		t.Fatalf("published pages = %v", report.PublishedPages)
	}
	page, ok := b.Page(0)
	if !ok || !page.Published || page.Version != 1 {
		t.Fatalf("page = %+v ok=%v", page, ok)
	}
	state, _ := b.Chart("chart-b")
	if !state.Converged || state.Dirty {
		t.Fatalf("chart b not converged: %+v", state)
	}
}

func TestBakeFrameLeavesUnconvergedPageUnpublished(t *testing.T) {
	cfg := bakeConfig()
	cfg.MaxRaysPerFrame = 4
	b := impl.NewLightmapProgressiveBake(cfg)
	registerTwoCharts(t, b)
	report, err := b.BakeFrame(1)
	if err != nil {
		t.Fatalf("bake frame: %v", err)
	}
	if len(report.PublishedPages) != 0 {
		t.Fatalf("unexpected publish: %v", report.PublishedPages)
	}
	page, ok := b.Page(0)
	if !ok || page.Published || page.Version != 0 {
		t.Fatalf("page must stay unpublished: %+v ok=%v", page, ok)
	}
}

func TestTouchLightBumpsVersionAndRedirties(t *testing.T) {
	b := newTestBake()
	registerTwoCharts(t, b)
	if _, err := b.BakeFrame(1); err != nil {
		t.Fatalf("bake frame: %v", err)
	}
	if err := b.TouchLight("key"); err != nil {
		t.Fatalf("touch light: %v", err)
	}
	light, _ := b.Light("key")
	if light.Version != 2 {
		t.Fatalf("light version = %d", light.Version)
	}
	state, _ := b.Chart("chart-a")
	if !state.Dirty {
		t.Fatalf("chart must be dirty after a light version bump: %+v", state)
	}
}

func TestBakeIsDeterministic(t *testing.T) {
	first := newTestBake()
	second := newTestBake()
	registerTwoCharts(t, first)
	registerTwoCharts(t, second)
	if _, err := first.BakeFrame(1); err != nil {
		t.Fatalf("first bake: %v", err)
	}
	if _, err := second.BakeFrame(1); err != nil {
		t.Fatalf("second bake: %v", err)
	}
	a, okA := first.Tile("chart-a", 0)
	b, okB := second.Tile("chart-a", 0)
	if !okA || !okB || a.Samples == 0 {
		t.Fatalf("tiles missing: %+v %+v", a, b)
	}
	if math.Float64bits(a.Radiance) != math.Float64bits(b.Radiance) {
		t.Fatalf("radiance differs: %v vs %v", a.Radiance, b.Radiance)
	}
}

func TestSnapshotRoundTripPublishesSamePage(t *testing.T) {
	b := newTestBake()
	registerTwoCharts(t, b)
	if _, err := b.BakeFrame(1); err != nil {
		t.Fatalf("bake frame: %v", err)
	}
	data, err := b.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("snapshot: %v len=%d", err, len(data))
	}
	restored := newTestBake()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	page, ok := restored.Page(0)
	if !ok || !page.Published || page.Version != 1 {
		t.Fatalf("page after restore = %+v ok=%v", page, ok)
	}
}

func TestStatsCountBudgetHits(t *testing.T) {
	cfg := bakeConfig()
	cfg.MaxRaysPerFrame = 1
	cfg.MaxTilesPerFrame = 1
	b := impl.NewLightmapProgressiveBake(cfg)
	registerTwoCharts(t, b)
	report, err := b.BakeFrame(1)
	if err != nil {
		t.Fatalf("bake frame: %v", err)
	}
	if !report.BudgetExhausted {
		t.Fatalf("report must flag the budget: %+v", report)
	}
	stats := b.Stats()
	if stats.RaysUsed != 1 || stats.BudgetHits != 1 || stats.TilesBaked != 1 {
		t.Fatalf("stats = %+v", stats)
	}
}
