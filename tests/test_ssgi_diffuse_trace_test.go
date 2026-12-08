package task

import (
	"errors"
	"math"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-render-08"
)

func ssgiConfig() impl.SsgiConfig {
	return impl.SsgiConfig{
		RaysPerPixel:    8,
		MaxFrameRays:    100000,
		MaxPixels:       64,
		MaxSamples:      8,
		Thickness:       2,
		DepthTolerance:  0.1,
		NormalTolerance: 0.2,
		HistoryWeight:   0.5,
	}
}

func ssgiScene(width, height int, depth, normalZ float64) impl.SsgiScene {
	scene := impl.SsgiScene{
		Width:   width,
		Height:  height,
		Depth:   make([]float64, width*height),
		NormalZ: make([]float64, width*height),
	}
	for i := range scene.Depth {
		scene.Depth[i] = depth
		scene.NormalZ[i] = normalZ
	}
	return scene
}

func ssgiIndex(width, x, y int) int {
	return y*width + x
}

func newSsgi(t *testing.T, cfg impl.SsgiConfig, scene impl.SsgiScene) *impl.SsgiDiffuseTrace {
	t.Helper()
	s := impl.NewSsgiDiffuseTrace(cfg)
	if err := s.RegisterScene(scene); err != nil {
		t.Fatalf("RegisterScene failed: %v", err)
	}
	return s
}

func flatRay(length float64) impl.SsgiRay {
	return impl.SsgiRay{DirX: 1, Length: length}
}

func resolveReproject(scene impl.SsgiScene, pixel impl.SsgiPixel) impl.SsgiReproject {
	index := ssgiIndex(scene.Width, pixel.X, pixel.Y)
	return impl.SsgiReproject{Pixel: pixel, Depth: scene.Depth[index], NormalZ: scene.NormalZ[index]}
}

func TestRegisterSceneValidation(t *testing.T) {
	s := impl.NewSsgiDiffuseTrace(ssgiConfig())
	invalid := []impl.SsgiScene{
		{Width: 0, Height: 4},
		{Width: 4, Height: 4, Depth: []float64{1, 1, 1}, NormalZ: make([]float64, 16)},
		{Width: 2, Height: 2, Depth: []float64{1, 1, 1, -1}, NormalZ: make([]float64, 4)},
		{Width: 2, Height: 2, Depth: []float64{1, 1, 1, math.Inf(1)}, NormalZ: make([]float64, 4)},
		{Width: 2, Height: 2, Depth: []float64{1, 1, 1, 1}, NormalZ: []float64{0, 0, 0, math.NaN()}},
	}
	for i, scene := range invalid {
		if err := s.RegisterScene(scene); !errors.Is(err, impl.ErrInvalidScene) {
			t.Fatalf("invalid scene %d error = %v, want ErrInvalidScene", i, err)
		}
	}
	valid := ssgiScene(4, 4, 5, -1)
	if err := s.RegisterScene(valid); err != nil {
		t.Fatalf("valid registration failed: %v", err)
	}
	if err := s.RegisterScene(valid); !errors.Is(err, impl.ErrSceneExists) {
		t.Fatalf("duplicate error = %v, want ErrSceneExists", err)
	}
	got, ok := s.Scene()
	if !ok || got.Width != 4 || got.Height != 4 {
		t.Fatalf("Scene = %+v/%v, want the registered 4x4 buffer", got, ok)
	}
	if stats := s.Stats(); stats.Width != 4 || stats.Height != 4 {
		t.Fatalf("stats dims = %dx%d, want 4x4", stats.Width, stats.Height)
	}
}

func TestSetBufferVersionInvalidatesHistory(t *testing.T) {
	scene := ssgiScene(8, 8, 10, -1)
	s := newSsgi(t, ssgiConfig(), scene)
	s.BeginFrame()
	pixel := impl.SsgiPixel{X: 1, Y: 1}
	trace, err := s.TracePixel(pixel, []impl.SsgiRay{flatRay(1)}, []float64{4})
	if err != nil {
		t.Fatalf("TracePixel failed: %v", err)
	}
	if _, err := s.Resolve(pixel, trace, impl.SsgiNeighbors{Min: 0, Max: 100}, resolveReproject(scene, pixel)); err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if _, ok := s.History(pixel); !ok {
		t.Fatalf("history missing after resolve")
	}
	if err := s.SetBufferVersion(1); !errors.Is(err, impl.ErrVersionRegress) {
		t.Fatalf("same version error = %v, want ErrVersionRegress", err)
	}
	if err := s.SetBufferVersion(2); err != nil {
		t.Fatalf("advance version failed: %v", err)
	}
	if _, ok := s.History(pixel); ok {
		t.Fatalf("history survived the version bump")
	}
	resolved, err := s.Resolve(pixel, trace, impl.SsgiNeighbors{Min: 0, Max: 100}, resolveReproject(scene, pixel))
	if err != nil {
		t.Fatalf("Resolve after bump failed: %v", err)
	}
	if resolved.HistoryUsed || resolved.Samples != 1 {
		t.Fatalf("resolved after bump = %+v, want a fresh sample", resolved)
	}
	if got := s.Stats().Version; got != 2 {
		t.Fatalf("Version = %d, want 2", got)
	}
}

func TestTracePixelValidation(t *testing.T) {
	cfg := ssgiConfig()
	empty := impl.NewSsgiDiffuseTrace(cfg)
	empty.BeginFrame()
	if _, err := empty.TracePixel(impl.SsgiPixel{}, []impl.SsgiRay{flatRay(1)}, []float64{1}); !errors.Is(err, impl.ErrSceneNotReady) {
		t.Fatalf("trace without scene error = %v, want ErrSceneNotReady", err)
	}
	s := newSsgi(t, cfg, ssgiScene(8, 8, 10, -1))
	s.BeginFrame()
	if _, err := s.TracePixel(impl.SsgiPixel{X: 8, Y: 0}, []impl.SsgiRay{flatRay(1)}, []float64{1}); !errors.Is(err, impl.ErrPixelOutOfRange) {
		t.Fatalf("out of range pixel error = %v, want ErrPixelOutOfRange", err)
	}
	if _, err := s.TracePixel(impl.SsgiPixel{}, []impl.SsgiRay{flatRay(1), flatRay(1)}, []float64{1}); !errors.Is(err, impl.ErrRayMismatch) {
		t.Fatalf("mismatched arrays error = %v, want ErrRayMismatch", err)
	}
	zeroDir := impl.SsgiRay{Length: 2}
	if _, err := s.TracePixel(impl.SsgiPixel{}, []impl.SsgiRay{zeroDir}, []float64{1}); !errors.Is(err, impl.ErrInvalidRay) {
		t.Fatalf("zero direction error = %v, want ErrInvalidRay", err)
	}
	zeroLength := impl.SsgiRay{DirX: 1}
	if _, err := s.TracePixel(impl.SsgiPixel{}, []impl.SsgiRay{zeroLength}, []float64{1}); !errors.Is(err, impl.ErrInvalidRay) {
		t.Fatalf("zero length error = %v, want ErrInvalidRay", err)
	}
	if got := s.Stats().TraceCalls; got != 0 {
		t.Fatalf("TraceCalls = %d after rejected calls, want 0", got)
	}
}

func TestTraceThicknessGate(t *testing.T) {
	scene := ssgiScene(8, 8, 100, -1)
	scene.Depth[ssgiIndex(8, 4, 4)] = 1
	thinCfg := ssgiConfig()
	thinCfg.Thickness = 2
	thin := newSsgi(t, thinCfg, scene)
	thin.BeginFrame()
	pixel := impl.SsgiPixel{X: 1, Y: 4}
	rejected, err := thin.TracePixel(pixel, []impl.SsgiRay{flatRay(6)}, []float64{4})
	if err != nil {
		t.Fatalf("TracePixel failed: %v", err)
	}
	if rejected.Hits != 0 || rejected.Rejected != 1 || rejected.Radiance != 0 {
		t.Fatalf("thin trace = %+v, want a rejected hit without radiance", rejected)
	}
	thickCfg := ssgiConfig()
	thickCfg.Thickness = 12
	thick := newSsgi(t, thickCfg, scene)
	thick.BeginFrame()
	accepted, err := thick.TracePixel(pixel, []impl.SsgiRay{flatRay(6)}, []float64{4})
	if err != nil {
		t.Fatalf("second TracePixel failed: %v", err)
	}
	if accepted.Hits != 1 || accepted.Rejected != 0 {
		t.Fatalf("thick trace = %+v, want one accepted hit", accepted)
	}
	if accepted.Radiance <= 0 || accepted.Radiance > 4 {
		t.Fatalf("accepted radiance = %v, want in (0,4]", accepted.Radiance)
	}
}

func TestTraceMixedRaySet(t *testing.T) {
	scene := ssgiScene(8, 8, 100, -1)
	scene.Depth[ssgiIndex(8, 4, 4)] = 1
	scene.Depth[ssgiIndex(8, 0, 4)] = 9
	cfg := ssgiConfig()
	cfg.Thickness = 2
	s := newSsgi(t, cfg, scene)
	s.BeginFrame()
	pixel := impl.SsgiPixel{X: 1, Y: 4}
	rays := []impl.SsgiRay{flatRay(6), {DirX: -1, Length: 1}}
	trace, err := s.TracePixel(pixel, rays, []float64{4, 2})
	if err != nil {
		t.Fatalf("TracePixel failed: %v", err)
	}
	if trace.Hits != 1 || trace.Rejected != 1 {
		t.Fatalf("mixed trace = %+v, want one hit and one rejection", trace)
	}
	if trace.Radiance <= 0 {
		t.Fatalf("mixed trace radiance = %v, want the accepted hit to contribute", trace.Radiance)
	}
	if got := s.Stats().Hits; got != 1 {
		t.Fatalf("Hits = %d, want 1", got)
	}
	if got := s.Stats().Rejected; got != 1 {
		t.Fatalf("Rejected = %d, want 1", got)
	}
}

func TestTraceAccumulatesRadiance(t *testing.T) {
	scene := ssgiScene(8, 8, 100, -1)
	scene.Depth[ssgiIndex(8, 3, 4)] = 9
	s := newSsgi(t, ssgiConfig(), scene)
	s.BeginFrame()
	pixel := impl.SsgiPixel{X: 2, Y: 4}
	single, err := s.TracePixel(pixel, []impl.SsgiRay{flatRay(1)}, []float64{2})
	if err != nil {
		t.Fatalf("single trace failed: %v", err)
	}
	if single.Hits != 1 {
		t.Fatalf("single trace = %+v, want one hit", single)
	}
	pair, err := s.TracePixel(pixel, []impl.SsgiRay{flatRay(1), flatRay(1)}, []float64{2, 2})
	if err != nil {
		t.Fatalf("pair trace failed: %v", err)
	}
	if pair.Hits != 2 {
		t.Fatalf("pair trace = %+v, want two hits", pair)
	}
	if pair.Radiance <= single.Radiance {
		t.Fatalf("pair radiance = %v, want more than the single %v", pair.Radiance, single.Radiance)
	}
}

func TestTraceBudgetClamp(t *testing.T) {
	cfg := ssgiConfig()
	cfg.RaysPerPixel = 2
	cfg.MaxFrameRays = 3
	s := newSsgi(t, cfg, ssgiScene(8, 8, 10, -1))
	if frame := s.BeginFrame(); frame != 1 {
		t.Fatalf("BeginFrame = %d, want 1", frame)
	}
	pixel := impl.SsgiPixel{X: 1, Y: 1}
	rays := make([]impl.SsgiRay, 5)
	values := make([]float64, 5)
	for i := range rays {
		rays[i] = flatRay(1)
		values[i] = 2
	}
	first, err := s.TracePixel(pixel, rays, values)
	if err != nil {
		t.Fatalf("first trace failed: %v", err)
	}
	if first.Rays != 2 || !first.Approximate {
		t.Fatalf("first trace = %+v, want 2 rays marked approximate", first)
	}
	second, err := s.TracePixel(pixel, rays, values)
	if err != nil {
		t.Fatalf("second trace failed: %v", err)
	}
	if second.Rays != 1 || !second.Approximate {
		t.Fatalf("second trace = %+v, want 1 ray marked approximate", second)
	}
	third, err := s.TracePixel(pixel, rays, values)
	if err != nil {
		t.Fatalf("third trace failed: %v", err)
	}
	if third.Rays != 0 || !third.Approximate || third.Radiance != 0 {
		t.Fatalf("third trace = %+v, want an empty approximate trace", third)
	}
	if got := s.Stats().FrameRays; got != 3 {
		t.Fatalf("FrameRays = %d, want 3", got)
	}
}

func TestResolveClampsHistory(t *testing.T) {
	scene := ssgiScene(8, 8, 10, -1)
	s := newSsgi(t, ssgiConfig(), scene)
	s.BeginFrame()
	pixel := impl.SsgiPixel{X: 1, Y: 1}
	trace, err := s.TracePixel(pixel, []impl.SsgiRay{flatRay(1)}, []float64{4})
	if err != nil {
		t.Fatalf("TracePixel failed: %v", err)
	}
	fresh, err := s.Resolve(pixel, trace, impl.SsgiNeighbors{Min: 0, Max: 1000}, resolveReproject(scene, pixel))
	if err != nil {
		t.Fatalf("first Resolve failed: %v", err)
	}
	if fresh.HistoryUsed || fresh.Samples != 1 {
		t.Fatalf("first resolve = %+v, want a fresh sample", fresh)
	}
	clamped, err := s.Resolve(pixel, trace, impl.SsgiNeighbors{Min: 0, Max: 0.5}, resolveReproject(scene, pixel))
	if err != nil {
		t.Fatalf("second Resolve failed: %v", err)
	}
	if !clamped.HistoryUsed || !clamped.Clamped {
		t.Fatalf("second resolve = %+v, want a clamped history blend", clamped)
	}
	if clamped.HistoryRadiance > 0.5+1e-9 {
		t.Fatalf("history radiance = %v, want it clamped to 0.5", clamped.HistoryRadiance)
	}
}

func TestResolveReprojectionMismatch(t *testing.T) {
	scene := ssgiScene(8, 8, 10, -1)
	s := newSsgi(t, ssgiConfig(), scene)
	s.BeginFrame()
	pixel := impl.SsgiPixel{X: 2, Y: 2}
	trace, err := s.TracePixel(pixel, []impl.SsgiRay{flatRay(1)}, []float64{4})
	if err != nil {
		t.Fatalf("TracePixel failed: %v", err)
	}
	if _, err := s.Resolve(pixel, trace, impl.SsgiNeighbors{Min: 0, Max: 100}, resolveReproject(scene, pixel)); err != nil {
		t.Fatalf("first Resolve failed: %v", err)
	}
	wrongDepth := resolveReproject(scene, pixel)
	wrongDepth.Depth += 100
	mismatched, err := s.Resolve(pixel, trace, impl.SsgiNeighbors{Min: 0, Max: 100}, wrongDepth)
	if err != nil {
		t.Fatalf("mismatched Resolve failed: %v", err)
	}
	if mismatched.HistoryUsed || mismatched.Samples != 1 {
		t.Fatalf("mismatched resolve = %+v, want the history discarded", mismatched)
	}
	if _, err := s.Resolve(pixel, trace, impl.SsgiNeighbors{Min: 0, Max: 100}, resolveReproject(scene, pixel)); err != nil {
		t.Fatalf("rebuilt Resolve failed: %v", err)
	}
	outside := impl.SsgiReproject{Pixel: impl.SsgiPixel{X: 99, Y: 99}, Depth: 10, NormalZ: -1}
	discarded, err := s.Resolve(pixel, trace, impl.SsgiNeighbors{Min: 0, Max: 100}, outside)
	if err != nil {
		t.Fatalf("out of range Resolve failed: %v", err)
	}
	if discarded.HistoryUsed {
		t.Fatalf("out of range reprojection kept the history")
	}
}

func TestResolveSamplesCapped(t *testing.T) {
	cfg := ssgiConfig()
	cfg.MaxSamples = 3
	scene := ssgiScene(8, 8, 10, -1)
	s := newSsgi(t, cfg, scene)
	s.BeginFrame()
	pixel := impl.SsgiPixel{X: 3, Y: 3}
	trace, err := s.TracePixel(pixel, []impl.SsgiRay{flatRay(1)}, []float64{4})
	if err != nil {
		t.Fatalf("TracePixel failed: %v", err)
	}
	want := []int{1, 2, 3, 3, 3}
	for i, expected := range want {
		resolved, err := s.Resolve(pixel, trace, impl.SsgiNeighbors{Min: 0, Max: 100}, resolveReproject(scene, pixel))
		if err != nil {
			t.Fatalf("resolve %d failed: %v", i, err)
		}
		if resolved.Samples != expected {
			t.Fatalf("resolve %d samples = %d, want %d", i, resolved.Samples, expected)
		}
	}
	history, ok := s.History(pixel)
	if !ok || history.Samples != 3 {
		t.Fatalf("history = %+v/%v, want 3 samples", history, ok)
	}
}

func TestCameraCutClearsHistory(t *testing.T) {
	scene := ssgiScene(8, 8, 10, -1)
	s := newSsgi(t, ssgiConfig(), scene)
	s.BeginFrame()
	pixel := impl.SsgiPixel{X: 4, Y: 4}
	trace, err := s.TracePixel(pixel, []impl.SsgiRay{flatRay(1)}, []float64{4})
	if err != nil {
		t.Fatalf("TracePixel failed: %v", err)
	}
	if _, err := s.Resolve(pixel, trace, impl.SsgiNeighbors{Min: 0, Max: 100}, resolveReproject(scene, pixel)); err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if _, ok := s.History(pixel); !ok {
		t.Fatalf("history missing before the cut")
	}
	s.CameraCut()
	if _, ok := s.History(pixel); ok {
		t.Fatalf("history survived the camera cut")
	}
	resolved, err := s.Resolve(pixel, trace, impl.SsgiNeighbors{Min: 0, Max: 100}, resolveReproject(scene, pixel))
	if err != nil {
		t.Fatalf("Resolve after cut failed: %v", err)
	}
	if resolved.HistoryUsed || resolved.Samples != 1 {
		t.Fatalf("resolve after cut = %+v, want a fresh sample", resolved)
	}
}

func TestUpsampleUniformTile(t *testing.T) {
	scene := ssgiScene(8, 8, 10, -1)
	s := newSsgi(t, ssgiConfig(), scene)
	tile := impl.SsgiTile{
		Pixels:   [4]impl.SsgiPixel{{X: 1, Y: 1}, {X: 2, Y: 1}, {X: 1, Y: 2}, {X: 2, Y: 2}},
		Radiance: [4]float64{3, 3, 3, 3},
		Depth:    [4]float64{10, 10, 10, 10},
		NormalZ:  [4]float64{-1, -1, -1, -1},
	}
	upsampled, err := s.Upsample(tile)
	if err != nil {
		t.Fatalf("Upsample failed: %v", err)
	}
	if math.Abs(upsampled.Radiance-3) > 1e-9 {
		t.Fatalf("upsampled radiance = %v, want the uniform 3", upsampled.Radiance)
	}
	if upsampled.WeightSum <= 0 {
		t.Fatalf("weight sum = %v, want a positive normalization", upsampled.WeightSum)
	}
	if upsampled.Pixel != tile.Pixels[0] {
		t.Fatalf("upsampled pixel = %+v, want %+v", upsampled.Pixel, tile.Pixels[0])
	}
	bad := tile
	bad.Pixels[0] = impl.SsgiPixel{X: -1, Y: 0}
	if _, err := s.Upsample(bad); !errors.Is(err, impl.ErrInvalidTile) {
		t.Fatalf("invalid tile error = %v, want ErrInvalidTile", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	cfg := ssgiConfig()
	scene := ssgiScene(8, 8, 10, -1)
	s := newSsgi(t, cfg, scene)
	s.BeginFrame()
	pixel := impl.SsgiPixel{X: 5, Y: 5}
	trace, err := s.TracePixel(pixel, []impl.SsgiRay{flatRay(1)}, []float64{4})
	if err != nil {
		t.Fatalf("TracePixel failed: %v", err)
	}
	if _, err := s.Resolve(pixel, trace, impl.SsgiNeighbors{Min: 0, Max: 100}, resolveReproject(scene, pixel)); err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("snapshot is empty")
	}
	restored := impl.NewSsgiDiffuseTrace(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	buffer, ok := restored.Scene()
	if !ok || buffer.Width != 8 || buffer.Height != 8 {
		t.Fatalf("restored scene = %+v/%v, want 8x8", buffer, ok)
	}
	history, ok := restored.History(pixel)
	if !ok || history.Samples != 1 {
		t.Fatalf("restored history = %+v/%v, want one sample", history, ok)
	}
	if got := restored.Stats().Version; got != s.Stats().Version {
		t.Fatalf("restored version = %d, want %d", got, s.Stats().Version)
	}
	resolved, err := restored.Resolve(pixel, trace, impl.SsgiNeighbors{Min: 0, Max: 100}, resolveReproject(scene, pixel))
	if err != nil {
		t.Fatalf("Resolve after restore failed: %v", err)
	}
	if !resolved.HistoryUsed || resolved.Samples != 2 {
		t.Fatalf("resolve after restore = %+v, want the restored history to accumulate", resolved)
	}
}

func TestRestoreRejectsMalformed(t *testing.T) {
	cfg := ssgiConfig()
	s := newSsgi(t, cfg, ssgiScene(8, 8, 10, -1))
	before := s.Stats()
	if err := s.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore([]byte("not an ssgi snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if after := s.Stats(); after != before {
		t.Fatalf("stats after rejected restore = %+v, want %+v", after, before)
	}
	if _, ok := s.Scene(); !ok {
		t.Fatalf("scene lost after rejected restore")
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := s.Restore(data[:len(data)/2]); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("truncated restore error = %v, want ErrBadSnapshot", err)
	}
}

func TestConcurrentTraceBudget(t *testing.T) {
	cfg := ssgiConfig()
	cfg.RaysPerPixel = 4
	cfg.MaxFrameRays = 10
	s := newSsgi(t, cfg, ssgiScene(8, 8, 10, -1))
	s.BeginFrame()
	pixel := impl.SsgiPixel{X: 1, Y: 1}
	rays := []impl.SsgiRay{flatRay(1), flatRay(1), flatRay(1), flatRay(1)}
	values := []float64{1, 1, 1, 1}
	const workers = 8
	var wg sync.WaitGroup
	counts := make(chan int, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			trace, err := s.TracePixel(pixel, rays, values)
			counts <- trace.Rays
			errs <- err
		}()
	}
	wg.Wait()
	close(counts)
	close(errs)
	total := 0
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent trace error = %v", err)
		}
	}
	for count := range counts {
		if count < 0 || count > cfg.RaysPerPixel {
			t.Fatalf("single trace used %d rays, want at most %d", count, cfg.RaysPerPixel)
		}
		total += count
	}
	if total != cfg.MaxFrameRays {
		t.Fatalf("total rays = %d, want the frame budget %d", total, cfg.MaxFrameRays)
	}
	if got := s.Stats().FrameRays; got != cfg.MaxFrameRays {
		t.Fatalf("FrameRays = %d, want %d", got, cfg.MaxFrameRays)
	}
	if got := s.Stats().TraceCalls; got != workers {
		t.Fatalf("TraceCalls = %d, want %d", got, workers)
	}
}
