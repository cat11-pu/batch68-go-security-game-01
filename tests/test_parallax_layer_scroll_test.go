package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch69-go-game-parallax-layer-scroll"
)

func testComposerLimits() impl.ComposerLimits {
	return impl.ComposerLimits{
		MaxLayers:        6,
		MaxStripTiles:    8,
		TileWidth:        64,
		MaxCameraSpan:    512,
		MaxScansPerFrame: 256,
	}
}

func bindParallaxLayer(t *testing.T, c *impl.ParallaxComposer, id string, depth, ratePPM, stripTiles int) impl.LayerView {
	t.Helper()
	view, err := c.BindLayer(id, depth, ratePPM, stripTiles)
	if err != nil {
		t.Fatalf("BindLayer(%q,%d,%d,%d): %v", id, depth, ratePPM, stripTiles, err)
	}
	return view
}

func setTestCameraSpan(t *testing.T, c *impl.ParallaxComposer, span int) {
	t.Helper()
	if err := c.SetCameraSpan(span); err != nil {
		t.Fatalf("SetCameraSpan(%d): %v", span, err)
	}
}

func placeTestCamera(t *testing.T, c *impl.ParallaxComposer, cameraX int) impl.CompositeFrame {
	t.Helper()
	frame, err := c.PlaceCamera(cameraX)
	if err != nil {
		t.Fatalf("PlaceCamera(%d): %v", cameraX, err)
	}
	return frame
}

func shiftTestCamera(t *testing.T, c *impl.ParallaxComposer, deltaX int) impl.CompositeFrame {
	t.Helper()
	frame, err := c.ShiftCamera(deltaX)
	if err != nil {
		t.Fatalf("ShiftCamera(%d): %v", deltaX, err)
	}
	return frame
}

func TestApplyLimitsAdoptsBounds(t *testing.T) {
	c := impl.NewParallaxComposer(testComposerLimits())
	want := impl.ComposerLimits{
		MaxLayers:        8,
		MaxStripTiles:    12,
		TileWidth:        128,
		MaxCameraSpan:    1024,
		MaxScansPerFrame: 512,
	}
	if err := c.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := c.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	if stats := c.ComposerStats(); stats.Layers != 0 || stats.Composes != 0 || stats.Scans != 0 {
		t.Fatalf("ComposerStats() = %+v, want an empty composer", stats)
	}
	if _, ok := c.Layer("sky"); ok {
		t.Fatal("Layer reports an unbound layer")
	}
}

func TestApplyLimitsRejectsInvalidBounds(t *testing.T) {
	base := testComposerLimits()
	c := impl.NewParallaxComposer(base)
	bad := []impl.ComposerLimits{
		{MaxLayers: 0, MaxStripTiles: 8, TileWidth: 64, MaxCameraSpan: 512, MaxScansPerFrame: 256},
		{MaxLayers: 6, MaxStripTiles: 0, TileWidth: 64, MaxCameraSpan: 512, MaxScansPerFrame: 256},
		{MaxLayers: 6, MaxStripTiles: 8, TileWidth: 0, MaxCameraSpan: 512, MaxScansPerFrame: 256},
		{MaxLayers: 6, MaxStripTiles: 8, TileWidth: 64, MaxCameraSpan: 0, MaxScansPerFrame: 256},
		{MaxLayers: 6, MaxStripTiles: 8, TileWidth: 64, MaxCameraSpan: 512, MaxScansPerFrame: 0},
	}
	for i, cfg := range bad {
		if err := c.ApplyLimits(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("ApplyLimits(case %d) = %v, want ErrInvalidArgument", i, err)
		}
	}
	if got := c.Limits(); got != base {
		t.Fatalf("Limits() after rejected limits = %+v, want %+v", got, base)
	}
	if stats := c.ComposerStats(); stats.Layers != 0 || stats.Rejected != 0 {
		t.Fatalf("ComposerStats() = %+v, want the rejected limits to leave no trace", stats)
	}
}

func TestBindLayerReportsStrip(t *testing.T) {
	c := impl.NewParallaxComposer(testComposerLimits())
	view := bindParallaxLayer(t, c, "hills", 1, 300000, 4)
	if view.LayerID != "hills" || view.Depth != 1 || view.RatePPM != 300000 || view.StripTiles != 4 {
		t.Fatalf("BindLayer = %+v, want hills at depth 1 with rate 0.3 and four tiles", view)
	}
	if view.Generation != 1 || view.Phase != 0 || view.VisibleSegments != 0 || view.Seam != 0 || view.Composed {
		t.Fatalf("BindLayer = %+v, want generation 1 with no phase, seam or segments", view)
	}
	stored, ok := c.Layer("hills")
	if !ok || stored != view {
		t.Fatalf("Layer = %+v/%v, want the bound layer", stored, ok)
	}
	bindParallaxLayer(t, c, "sky", 2, 600000, 8)
	list := c.Layers()
	if len(list) != 2 || list[0].LayerID != "hills" || list[1].LayerID != "sky" {
		t.Fatalf("Layers() = %+v, want hills before sky", list)
	}
	moved, err := c.MoveLayer("sky", 0)
	if err != nil {
		t.Fatalf("MoveLayer: %v", err)
	}
	if moved.Depth != 0 || moved.Phase != view.Phase {
		t.Fatalf("MoveLayer = %+v, want depth 0 with the phase kept", moved)
	}
	list = c.Layers()
	if len(list) != 2 || list[0].LayerID != "sky" {
		t.Fatalf("Layers() after MoveLayer = %+v, want sky first", list)
	}
	if stats := c.ComposerStats(); stats.Layers != 2 || stats.Bound != 2 {
		t.Fatalf("ComposerStats() = %+v, want two bound layers", stats)
	}
}

func TestPlaceCameraMapsPhase(t *testing.T) {
	c := impl.NewParallaxComposer(testComposerLimits())
	bindParallaxLayer(t, c, "sky", 0, 1000000, 4)
	setTestCameraSpan(t, c, 128)
	frame := placeTestCamera(t, c, 100)
	if frame.CameraX != 100 || frame.Span != 128 || frame.Layers != 1 || frame.Segments != 3 || frame.Scanned != 3 {
		t.Fatalf("PlaceCamera = %+v, want one layer with three segments at 128 wide", frame)
	}
	view, ok := c.Layer("sky")
	if !ok || view.Phase != 100 || view.VisibleSegments != 3 || !view.Composed {
		t.Fatalf("Layer = %+v/%v, want phase 100 and three visible segments", view, ok)
	}
	first, err := c.LayerSegment("sky", 0)
	if err != nil {
		t.Fatalf("LayerSegment(0): %v", err)
	}
	if first.Ordinal != 0 || first.SourceX != 192 || !first.Wrapped || first.Generation != 1 {
		t.Fatalf("LayerSegment(0) = %+v, want the wrapped 192 source", first)
	}
	second, err := c.LayerSegment("sky", 1)
	if err != nil {
		t.Fatalf("LayerSegment(1): %v", err)
	}
	if second.SourceX != 0 || second.Wrapped {
		t.Fatalf("LayerSegment(1) = %+v, want the unwrapped source 0", second)
	}
	frame = placeTestCamera(t, c, 300)
	if frame.Segments != 3 {
		t.Fatalf("PlaceCamera past the strip = %+v, want three segments", frame)
	}
	if view, ok := c.Layer("sky"); !ok || view.Phase != 44 {
		t.Fatalf("Layer after the second camera = %+v/%v, want phase 44 after wrapping", view, ok)
	}
	if span := c.CameraSpan(); span != 128 {
		t.Fatalf("CameraSpan() = %d, want 128", span)
	}
	if stats := c.ComposerStats(); stats.CameraMoves != 2 {
		t.Fatalf("ComposerStats() = %+v, want two camera moves", stats)
	}
}

func TestShiftCameraMovesPhase(t *testing.T) {
	c := impl.NewParallaxComposer(testComposerLimits())
	bindParallaxLayer(t, c, "sky", 0, 500000, 8)
	frame := shiftTestCamera(t, c, 100)
	if frame.CameraX != 100 || frame.Segments == 0 {
		t.Fatalf("ShiftCamera = %+v, want camera 100 with visible segments", frame)
	}
	if view, ok := c.Layer("sky"); !ok || view.Phase != 50 {
		t.Fatalf("Layer = %+v/%v, want phase 50", view, ok)
	}
	frame = shiftTestCamera(t, c, 60)
	if frame.CameraX != 160 {
		t.Fatalf("ShiftCamera = %+v, want camera 160", frame)
	}
	if view, ok := c.Layer("sky"); !ok || view.Phase != 80 {
		t.Fatalf("Layer = %+v/%v, want phase 80", view, ok)
	}
	frame = shiftTestCamera(t, c, -160)
	if frame.CameraX != 0 {
		t.Fatalf("ShiftCamera back = %+v, want camera 0", frame)
	}
	if view, ok := c.Layer("sky"); !ok || view.Phase != 0 {
		t.Fatalf("Layer = %+v/%v, want phase 0", view, ok)
	}
	if stats := c.ComposerStats(); stats.CameraMoves != 3 || stats.Composes != 3 {
		t.Fatalf("ComposerStats() = %+v, want three camera moves and composes", stats)
	}
}

func TestComposeFrameReportsSegments(t *testing.T) {
	c := impl.NewParallaxComposer(testComposerLimits())
	bindParallaxLayer(t, c, "sky", 0, 1000000, 4)
	setTestCameraSpan(t, c, 192)
	if _, err := c.AnchorSeam("sky", 1); err != nil {
		t.Fatalf("AnchorSeam: %v", err)
	}
	if seam, ok := c.Seam("sky"); !ok || seam != 1 {
		t.Fatalf("Seam = %d/%v, want 1/true", seam, ok)
	}
	placeTestCamera(t, c, 0)
	frame, err := c.ComposeFrame()
	if err != nil {
		t.Fatalf("ComposeFrame: %v", err)
	}
	if frame.CameraX != 0 || frame.Span != 192 || frame.Layers != 1 || frame.Segments != 3 || frame.Scanned != 3 {
		t.Fatalf("ComposeFrame = %+v, want three sampled segments at camera 0", frame)
	}
	view, ok := c.Layer("sky")
	if !ok || view.VisibleSegments != 3 || !view.Composed || view.Seam != 1 {
		t.Fatalf("Layer = %+v/%v, want three segments and seam 1", view, ok)
	}
	for ordinal, want := range []int{0, 64, 128} {
		segment, err := c.LayerSegment("sky", ordinal)
		if err != nil {
			t.Fatalf("LayerSegment(%d): %v", ordinal, err)
		}
		if segment.SourceX != want || segment.Wrapped || segment.Ordinal != ordinal {
			t.Fatalf("LayerSegment(%d) = %+v, want source %d", ordinal, segment, want)
		}
	}
	if _, err := c.LayerSegment("sky", 3); !errors.Is(err, impl.ErrSegmentMissing) {
		t.Fatalf("LayerSegment(3) = %v, want ErrSegmentMissing", err)
	}
	if compares := c.CompareCount(); compares != 3 {
		t.Fatalf("CompareCount() = %d, want 3", compares)
	}
}

func TestSetRatePreservesPhase(t *testing.T) {
	c := impl.NewParallaxComposer(testComposerLimits())
	bindParallaxLayer(t, c, "sky", 0, 300000, 8)
	placeTestCamera(t, c, 200)
	view, err := c.SetRate("sky", 600000)
	if err != nil {
		t.Fatalf("SetRate: %v", err)
	}
	if view.RatePPM != 600000 || view.Phase != 60 {
		t.Fatalf("SetRate = %+v, want rate 0.6 with phase 60 kept", view)
	}
	if phase, ok := c.Phase("sky"); !ok || phase != 60 {
		t.Fatalf("Phase = %d/%v, want 60/true", phase, ok)
	}
	placeTestCamera(t, c, 300)
	if view, ok := c.Layer("sky"); !ok || view.Phase != 120 {
		t.Fatalf("Layer after the new rate = %+v/%v, want phase 120", view, ok)
	}
	if _, err := c.SetRate("sky", -1); !errors.Is(err, impl.ErrRateRange) {
		t.Fatalf("negative rate = %v, want ErrRateRange", err)
	}
	if stats := c.ComposerStats(); stats.Reanchors != 1 {
		t.Fatalf("ComposerStats() = %+v, want one rate re-anchor", stats)
	}
}

func TestBindLayerRejectsInvalidArguments(t *testing.T) {
	c := impl.NewParallaxComposer(testComposerLimits())
	bad := []struct {
		id      string
		depth   int
		ratePPM int
		strip   int
		want    error
	}{
		{"", 0, 300000, 4, impl.ErrInvalidArgument},
		{"sky", -1, 300000, 4, impl.ErrDepthRange},
		{"sky", 0, -1, 4, impl.ErrRateRange},
		{"sky", 0, 1000001, 4, impl.ErrRateRange},
		{"sky", 0, 300000, 0, impl.ErrStripRange},
		{"sky", 0, 300000, 9, impl.ErrStripRange},
	}
	for i, tc := range bad {
		if _, err := c.BindLayer(tc.id, tc.depth, tc.ratePPM, tc.strip); !errors.Is(err, tc.want) {
			t.Fatalf("BindLayer(case %d) = %v, want %v", i, err, tc.want)
		}
	}
	original := bindParallaxLayer(t, c, "sky", 0, 300000, 4)
	if _, err := c.BindLayer("sky", 1, 100000, 2); !errors.Is(err, impl.ErrLayerExists) {
		t.Fatalf("duplicate BindLayer = %v, want ErrLayerExists", err)
	}
	if stored, ok := c.Layer("sky"); !ok || stored != original {
		t.Fatalf("Layer = %+v/%v, want the original binding", stored, ok)
	}
	if stats := c.ComposerStats(); stats.Layers != 1 || stats.Bound != 1 || stats.Rejected != int64(len(bad))+1 {
		t.Fatalf("ComposerStats() = %+v, want one layer and %d rejections", stats, len(bad)+1)
	}
}

func TestLayerSegmentRejectsOrdinal(t *testing.T) {
	c := impl.NewParallaxComposer(testComposerLimits())
	bindParallaxLayer(t, c, "sky", 0, 1000000, 4)
	if _, err := c.LayerSegment("sky", 0); !errors.Is(err, impl.ErrLayerNotComposed) {
		t.Fatalf("LayerSegment before compose = %v, want ErrLayerNotComposed", err)
	}
	placeTestCamera(t, c, 0)
	if _, err := c.LayerSegment("sky", 99); !errors.Is(err, impl.ErrSegmentMissing) {
		t.Fatalf("LayerSegment past the window = %v, want ErrSegmentMissing", err)
	}
	if _, err := c.LayerSegment("ghost", 0); !errors.Is(err, impl.ErrLayerMissing) {
		t.Fatalf("LayerSegment on an unknown layer = %v, want ErrLayerMissing", err)
	}
}

func TestPhaseAndSeamRejectOutOfRange(t *testing.T) {
	c := impl.NewParallaxComposer(testComposerLimits())
	bindParallaxLayer(t, c, "sky", 0, 300000, 4)
	if _, err := c.SnapPhase("sky", -1); !errors.Is(err, impl.ErrPhaseRange) {
		t.Fatalf("negative phase = %v, want ErrPhaseRange", err)
	}
	if _, err := c.SnapPhase("sky", 256); !errors.Is(err, impl.ErrPhaseRange) {
		t.Fatalf("phase past the strip = %v, want ErrPhaseRange", err)
	}
	if _, err := c.AnchorSeam("sky", -1); !errors.Is(err, impl.ErrSeamRange) {
		t.Fatalf("negative seam = %v, want ErrSeamRange", err)
	}
	if _, err := c.AnchorSeam("sky", 4); !errors.Is(err, impl.ErrSeamRange) {
		t.Fatalf("seam past the strip = %v, want ErrSeamRange", err)
	}
	if _, err := c.SnapPhase("ghost", 0); !errors.Is(err, impl.ErrLayerMissing) {
		t.Fatalf("phase on an unknown layer = %v, want ErrLayerMissing", err)
	}
	if _, err := c.AnchorSeam("ghost", 0); !errors.Is(err, impl.ErrLayerMissing) {
		t.Fatalf("seam on an unknown layer = %v, want ErrLayerMissing", err)
	}
	view, err := c.SnapPhase("sky", 100)
	if err != nil {
		t.Fatalf("SnapPhase: %v", err)
	}
	if view.Phase != 100 {
		t.Fatalf("SnapPhase = %+v, want phase 100", view)
	}
	if phase, ok := c.Phase("sky"); !ok || phase != 100 {
		t.Fatalf("Phase = %d/%v, want 100/true", phase, ok)
	}
	if seam, ok := c.Seam("sky"); !ok || seam != 0 {
		t.Fatalf("Seam = %d/%v, want 0/true", seam, ok)
	}
}

func TestRebindLayerRejectsRegressedGeneration(t *testing.T) {
	c := impl.NewParallaxComposer(testComposerLimits())
	bindParallaxLayer(t, c, "sky", 0, 300000, 4)
	view, err := c.RebindLayer("sky", 2)
	if err != nil {
		t.Fatalf("RebindLayer: %v", err)
	}
	if view.Generation != 2 || view.Phase != 0 || view.VisibleSegments != 0 || view.Composed {
		t.Fatalf("RebindLayer = %+v, want generation 2 with a reset phase", view)
	}
	if _, err := c.RebindLayer("sky", 2); !errors.Is(err, impl.ErrGenerationRegressed) {
		t.Fatalf("rebinding the same generation = %v, want ErrGenerationRegressed", err)
	}
	if _, err := c.RebindLayer("sky", 1); !errors.Is(err, impl.ErrGenerationRegressed) {
		t.Fatalf("rebinding an older generation = %v, want ErrGenerationRegressed", err)
	}
	if generation, ok := c.LayerGeneration("sky"); !ok || generation != 2 {
		t.Fatalf("LayerGeneration = %d/%v, want 2/true", generation, ok)
	}
	if stats := c.ComposerStats(); stats.Rebinds != 1 {
		t.Fatalf("ComposerStats() = %+v, want one rebind", stats)
	}
}

func TestLayerAndStripCaps(t *testing.T) {
	cfg := testComposerLimits()
	cfg.MaxLayers = 2
	c := impl.NewParallaxComposer(cfg)
	bindParallaxLayer(t, c, "hills", 0, 300000, 4)
	bindParallaxLayer(t, c, "sky", 1, 600000, 4)
	if _, err := c.BindLayer("clouds", 2, 900000, 4); !errors.Is(err, impl.ErrLayerCap) {
		t.Fatalf("binding over the layer cap = %v, want ErrLayerCap", err)
	}
	if _, err := c.BindLayer("clouds", 2, 900000, 9); !errors.Is(err, impl.ErrStripRange) {
		t.Fatalf("strip over the tile cap = %v, want ErrStripRange", err)
	}
	list := c.Layers()
	if len(list) != 2 {
		t.Fatalf("Layers() = %+v, want two layers", list)
	}
	if stats := c.ComposerStats(); stats.Layers != 2 || stats.Bound != 2 {
		t.Fatalf("ComposerStats() = %+v, want two layers", stats)
	}
}

func TestCameraSpanCap(t *testing.T) {
	c := impl.NewParallaxComposer(testComposerLimits())
	if err := c.SetCameraSpan(0); !errors.Is(err, impl.ErrCameraSpan) {
		t.Fatalf("zero span = %v, want ErrCameraSpan", err)
	}
	if err := c.SetCameraSpan(513); !errors.Is(err, impl.ErrCameraSpan) {
		t.Fatalf("span over the cap = %v, want ErrCameraSpan", err)
	}
	setTestCameraSpan(t, c, 128)
	if span := c.CameraSpan(); span != 128 {
		t.Fatalf("CameraSpan() = %d, want 128", span)
	}
	setTestCameraSpan(t, c, 512)
	if span := c.CameraSpan(); span != 512 {
		t.Fatalf("CameraSpan() = %d, want 512", span)
	}
	if stats := c.ComposerStats(); stats.Rejected != 2 {
		t.Fatalf("ComposerStats() = %+v, want two rejected spans", stats)
	}
}

func TestFreezeSceneRoundTrip(t *testing.T) {
	c := impl.NewParallaxComposer(testComposerLimits())
	bindParallaxLayer(t, c, "hills", 1, 600000, 8)
	bindParallaxLayer(t, c, "sky", 2, 300000, 4)
	setTestCameraSpan(t, c, 192)
	if _, err := c.AnchorSeam("sky", 2); err != nil {
		t.Fatalf("AnchorSeam: %v", err)
	}
	placeTestCamera(t, c, 200)
	data, err := c.FreezeScene()
	if err != nil {
		t.Fatalf("FreezeScene: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("FreezeScene returned an empty payload")
	}

	target := impl.NewParallaxComposer(impl.ComposerLimits{MaxLayers: 1, MaxStripTiles: 1, TileWidth: 8, MaxCameraSpan: 8, MaxScansPerFrame: 1})
	bindParallaxLayer(t, target, "ghost", 0, 100000, 1)
	if err := target.ThawScene(data); err != nil {
		t.Fatalf("ThawScene: %v", err)
	}
	if got := target.Limits(); got != testComposerLimits() {
		t.Fatalf("Limits() after thaw = %+v, want %+v", got, testComposerLimits())
	}
	if _, ok := target.Layer("ghost"); ok {
		t.Fatal("ThawScene kept a layer that was not in the scene")
	}
	sky, ok := target.Layer("sky")
	if !ok || sky.Depth != 2 || sky.RatePPM != 300000 || sky.StripTiles != 4 || sky.Phase != 60 || sky.Seam != 2 || sky.Generation != 1 {
		t.Fatalf("Layer(sky) after thaw = %+v/%v, want the snapshotted strip state", sky, ok)
	}
	if span := target.CameraSpan(); span != 192 {
		t.Fatalf("CameraSpan() after thaw = %d, want 192", span)
	}
	list := target.Layers()
	if len(list) != 2 || list[0].LayerID != "hills" || list[1].LayerID != "sky" {
		t.Fatalf("Layers() after thaw = %+v, want hills before sky", list)
	}
	placeTestCamera(t, target, 300)
	if sky, ok := target.Layer("sky"); !ok || sky.Phase != 90 {
		t.Fatalf("Layer(sky) after continued camera = %+v/%v, want phase 90", sky, ok)
	}

	corrupt := append([]byte(nil), data...)
	corrupt[len(corrupt)/2] ^= 0xff
	bad := [][]byte{nil, {}, []byte("{"), data[:len(data)/2], corrupt}
	for i, payload := range bad {
		if err := target.ThawScene(payload); !errors.Is(err, impl.ErrBadScene) {
			t.Fatalf("ThawScene(payload %d) = %v, want ErrBadScene", i, err)
		}
		if sky, ok := target.Layer("sky"); !ok || sky.Phase != 90 {
			t.Fatalf("Layer(sky) after rejected payload %d = %+v/%v, want phase 90", i, sky, ok)
		}
		if span := target.CameraSpan(); span != 192 {
			t.Fatalf("CameraSpan() after rejected payload %d = %d, want 192", i, span)
		}
	}
}

func TestThawSceneRejectsMalformed(t *testing.T) {
	c := impl.NewParallaxComposer(testComposerLimits())
	bindParallaxLayer(t, c, "sky", 0, 300000, 4)
	placeTestCamera(t, c, 50)
	data, err := c.FreezeScene()
	if err != nil {
		t.Fatalf("FreezeScene: %v", err)
	}
	target := impl.NewParallaxComposer(testComposerLimits())
	bindParallaxLayer(t, target, "ghost", 0, 100000, 1)
	setTestCameraSpan(t, target, 64)
	bad := [][]byte{nil, {}, []byte("not-a-scene"), data[:len(data)/2], append([]byte{0}, data...)}
	for i, payload := range bad {
		if err := target.ThawScene(payload); !errors.Is(err, impl.ErrBadScene) {
			t.Fatalf("ThawScene(payload %d) = %v, want ErrBadScene", i, err)
		}
		if _, ok := target.Layer("ghost"); !ok {
			t.Fatalf("rejected payload %d removed the ghost layer", i)
		}
		if span := target.CameraSpan(); span != 64 {
			t.Fatalf("CameraSpan() after rejected payload %d = %d, want 64", i, span)
		}
	}
}

func TestConcurrentRatesOnDistinctLayers(t *testing.T) {
	cfg := testComposerLimits()
	cfg.MaxLayers = 8
	c := impl.NewParallaxComposer(cfg)
	ids := []string{"l1", "l2", "l3", "l4"}
	rates := []int{250000, 500000, 750000, 1000000}
	newRates := []int{300000, 600000, 900000, 1000000}
	for i, id := range ids {
		bindParallaxLayer(t, c, id, i, rates[i], 8)
	}
	setTestCameraSpan(t, c, 128)
	placeTestCamera(t, c, 400)
	wantPhases := make([]int, len(ids))
	for i, id := range ids {
		view, ok := c.Layer(id)
		if !ok {
			t.Fatalf("layer %q missing before the concurrent rates", id)
		}
		wantPhases[i] = view.Phase
	}
	errs := make([]error, len(ids))
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func(index int, layer string) {
			defer wg.Done()
			_, errs[index] = c.SetRate(layer, newRates[index])
		}(i, id)
	}
	wg.Wait()
	for i, id := range ids {
		if errs[i] != nil {
			t.Fatalf("SetRate(%q) failed: %v", id, errs[i])
		}
		view, ok := c.Layer(id)
		if !ok || view.RatePPM != newRates[i] || view.Phase != wantPhases[i] {
			t.Fatalf("Layer(%q) = %+v/%v, want rate %d with phase %d", id, view, ok, newRates[i], wantPhases[i])
		}
	}
	if stats := c.ComposerStats(); stats.Layers != 4 || stats.Reanchors != 4 {
		t.Fatalf("ComposerStats() = %+v, want four layers and four re-anchors", stats)
	}
}
