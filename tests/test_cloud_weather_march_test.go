package task

import (
	"errors"
	"math"
	"testing"

	impl "gsb/batch68-go-game-render-01"
)

func newTestMarch() *impl.CloudWeatherMarch {
	return impl.NewCloudWeatherMarch(impl.MarchConfig{
		MaxStepsPerPixel: 8,
		MaxFrameSteps:    64,
		MaxSunSteps:      4,
		DensityThreshold: 0.1,
		DepthTolerance:   0.5,
		PowderStrength:   0.25,
	})
}

func validVolume() impl.VolumeSpec {
	return impl.VolumeSpec{
		ID:             "cumulus",
		WeatherID:      "front",
		WeatherVersion: 1,
		BaseHeight:     100,
		TopHeight:      150,
		CoverageScale:  0.8,
		NoiseLayers:    2,
		VolumeVersion:  1,
	}
}

func validWeather() impl.WeatherTable {
	return impl.WeatherTable{
		ID:       "front",
		Version:  1,
		Grid:     2,
		Coverage: []float64{0, 1, 0, 1},
	}
}

func closeTo(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

func TestRegisterVolumeRejectsInvertedLayer(t *testing.T) {
	m := newTestMarch()
	spec := validVolume()
	spec.BaseHeight = 200
	spec.TopHeight = 50
	err := m.RegisterVolume(spec)
	if !errors.Is(err, impl.ErrInvalidVolume) {
		t.Fatalf("expected ErrInvalidVolume, got %v", err)
	}
	if _, ok := m.Volume(spec.ID); ok {
		t.Fatalf("rejected volume must not be visible")
	}
}

func TestRegisterVolumeRejectsZeroNoiseLayers(t *testing.T) {
	m := newTestMarch()
	spec := validVolume()
	spec.NoiseLayers = 0
	if err := m.RegisterVolume(spec); !errors.Is(err, impl.ErrInvalidVolume) {
		t.Fatalf("expected ErrInvalidVolume, got %v", err)
	}
}

func TestSetWeatherRejectsMismatchedGrid(t *testing.T) {
	m := newTestMarch()
	table := validWeather()
	table.Coverage = []float64{0, 1, 0}
	if err := m.SetWeather(table); !errors.Is(err, impl.ErrInvalidWeather) {
		t.Fatalf("expected ErrInvalidWeather, got %v", err)
	}
	if _, ok := m.Weather(); ok {
		t.Fatalf("rejected weather table must not be active")
	}
}

func TestSampleWeatherClampsAndInterpolates(t *testing.T) {
	m := newTestMarch()
	if err := m.SetWeather(validWeather()); err != nil {
		t.Fatalf("set weather: %v", err)
	}
	corner, ok := m.SampleWeather(0, 0)
	if !ok || !closeTo(corner, 0, 1e-9) {
		t.Fatalf("corner = %v ok=%v", corner, ok)
	}
	middle, ok := m.SampleWeather(0.5, 0)
	if !ok || !closeTo(middle, 0.5, 1e-9) {
		t.Fatalf("middle = %v ok=%v", middle, ok)
	}
	clamped, ok := m.SampleWeather(-1, 5)
	if !ok || !closeTo(clamped, 0, 1e-9) {
		t.Fatalf("clamped = %v ok=%v", clamped, ok)
	}
}

func TestResolveSegmentCameraAboveTopMisses(t *testing.T) {
	m := newTestMarch()
	if err := m.RegisterVolume(validVolume()); err != nil {
		t.Fatalf("register volume: %v", err)
	}
	seg, err := m.ResolveSegment("cumulus", impl.Vec3{X: 0, Y: 220, Z: 0}, impl.Vec3{X: 0, Y: 1, Z: 0})
	if err != nil {
		t.Fatalf("resolve segment: %v", err)
	}
	if seg.Hits {
		t.Fatalf("ray leaving from above the top must not hit: %+v", seg)
	}
}

func TestRegisterVolumeRejectsCoverageScaleOutOfRange(t *testing.T) {
	m := newTestMarch()
	spec := validVolume()
	spec.CoverageScale = 1.5
	if err := m.RegisterVolume(spec); !errors.Is(err, impl.ErrInvalidVolume) {
		t.Fatalf("expected ErrInvalidVolume, got %v", err)
	}
}

func TestResolveSegmentBelowLayerEntryPositive(t *testing.T) {
	m := newTestMarch()
	if err := m.RegisterVolume(validVolume()); err != nil {
		t.Fatalf("register volume: %v", err)
	}
	seg, err := m.ResolveSegment("cumulus", impl.Vec3{X: 0, Y: 0, Z: 0}, impl.Vec3{X: 0, Y: 1, Z: 0})
	if err != nil {
		t.Fatalf("resolve segment: %v", err)
	}
	if !seg.Hits || !closeTo(seg.Enter, 100, 1e-6) || !closeTo(seg.Exit, 150, 1e-6) {
		t.Fatalf("unexpected segment: %+v", seg)
	}
}

func TestDensityBelowThresholdIsSkipped(t *testing.T) {
	m := newTestMarch()
	if err := m.RegisterVolume(validVolume()); err != nil {
		t.Fatalf("register volume: %v", err)
	}
	table := validWeather()
	table.Coverage = []float64{0, 0, 0, 0}
	if err := m.SetWeather(table); err != nil {
		t.Fatalf("set weather: %v", err)
	}
	sample, err := m.DensityAt("cumulus", 120, 0.25, 0.25)
	if err != nil {
		t.Fatalf("density: %v", err)
	}
	if !sample.Skipped || sample.Density != 0 {
		t.Fatalf("zero coverage must be skipped: %+v", sample)
	}
}

func TestSunTransmittanceStaysInUnitRange(t *testing.T) {
	m := newTestMarch()
	if err := m.RegisterVolume(validVolume()); err != nil {
		t.Fatalf("register volume: %v", err)
	}
	if err := m.SetWeather(validWeather()); err != nil {
		t.Fatalf("set weather: %v", err)
	}
	trans, err := m.SunTransmittance("cumulus", impl.Vec3{X: 0, Y: 125, Z: 0}, impl.Vec3{X: 0.3, Y: 1, Z: 0.2})
	if err != nil {
		t.Fatalf("sun transmittance: %v", err)
	}
	if trans <= 0 || trans > 1 {
		t.Fatalf("transmittance out of range: %v", trans)
	}
}

func TestBeginFrameDetectsCameraCut(t *testing.T) {
	m := newTestMarch()
	first := m.BeginFrame(1, impl.Camera{Position: impl.Vec3{X: 0, Y: 0, Z: 0}, Forward: impl.Vec3{X: 0, Y: 0, Z: 1}})
	if first.FrameID != 1 {
		t.Fatalf("frame id = %d", first.FrameID)
	}
	m.BeginFrame(2, impl.Camera{Position: impl.Vec3{X: 90, Y: 4, Z: 0}, Forward: impl.Vec3{X: 0, Y: 0, Z: 1}})
	if got := m.Stats().CameraCuts; got != 1 {
		t.Fatalf("camera cuts = %d", got)
	}
}

func TestWeatherVersionChangeForcesClearSky(t *testing.T) {
	m := newTestMarch()
	if err := m.RegisterVolume(validVolume()); err != nil {
		t.Fatalf("register volume: %v", err)
	}
	if err := m.SetWeather(validWeather()); err != nil {
		t.Fatalf("set weather: %v", err)
	}
	m.BeginFrame(1, impl.Camera{Position: impl.Vec3{X: 0, Y: 0, Z: 0}, Forward: impl.Vec3{X: 0, Y: 0, Z: 1}})
	next := validWeather()
	next.Version = 2
	if err := m.SetWeather(next); err != nil {
		t.Fatalf("set weather v2: %v", err)
	}
	if got := m.Stats().WeatherInvalidations; got != 1 {
		t.Fatalf("weather invalidations = %d", got)
	}
	result, err := m.MarchPixel(impl.PixelRequest{PixelID: 7, Dir: impl.Vec3{X: 0, Y: 0, Z: 1}, Depth: 400})
	if err != nil {
		t.Fatalf("march pixel: %v", err)
	}
	if !result.ClearSky || !closeTo(result.Transmittance, 1, 1e-9) {
		t.Fatalf("stale history must fall back to clear sky: %+v", result)
	}
}

func TestMarchPixelStoresVerifiedHistory(t *testing.T) {
	m := newTestMarch()
	if err := m.RegisterVolume(validVolume()); err != nil {
		t.Fatalf("register volume: %v", err)
	}
	if err := m.SetWeather(validWeather()); err != nil {
		t.Fatalf("set weather: %v", err)
	}
	m.BeginFrame(1, impl.Camera{Position: impl.Vec3{X: 0, Y: 0, Z: 0}, Forward: impl.Vec3{X: 0, Y: 0, Z: 1}})
	result, err := m.MarchPixel(impl.PixelRequest{PixelID: 3, Dir: impl.Vec3{X: 0, Y: 0, Z: 1}, Depth: 400})
	if err != nil {
		t.Fatalf("march pixel: %v", err)
	}
	if result.ClearSky || result.Undersampled {
		t.Fatalf("complete march should be shaded: %+v", result)
	}
	record, ok := m.History(3)
	if !ok || !record.Valid || !closeTo(record.Depth, 400, 1e-9) {
		t.Fatalf("history not stored: %+v ok=%v", record, ok)
	}
}

func TestVerifyHistoryRejectsStaleWeatherVersion(t *testing.T) {
	m := newTestMarch()
	if err := m.RegisterVolume(validVolume()); err != nil {
		t.Fatalf("register volume: %v", err)
	}
	if err := m.SetWeather(validWeather()); err != nil {
		t.Fatalf("set weather: %v", err)
	}
	m.BeginFrame(1, impl.Camera{Position: impl.Vec3{X: 0, Y: 0, Z: 0}, Forward: impl.Vec3{X: 0, Y: 0, Z: 1}})
	if _, err := m.MarchPixel(impl.PixelRequest{PixelID: 9, Dir: impl.Vec3{X: 0, Y: 0, Z: 1}, Depth: 400}); err != nil {
		t.Fatalf("march pixel: %v", err)
	}
	next := validWeather()
	next.Version = 3
	if err := m.SetWeather(next); err != nil {
		t.Fatalf("set weather v3: %v", err)
	}
	if record, ok := m.VerifyHistory(9, 400); ok || record.Valid {
		t.Fatalf("history from an older weather version must be rejected: %+v", record)
	}
}

func TestMarchPixelUndersampledWhenBudgetExhausted(t *testing.T) {
	m := impl.NewCloudWeatherMarch(impl.MarchConfig{
		MaxStepsPerPixel: 1,
		MaxFrameSteps:    1,
		MaxSunSteps:      1,
		DensityThreshold: 0.01,
		DepthTolerance:   0.5,
		PowderStrength:   0.1,
	})
	if err := m.RegisterVolume(validVolume()); err != nil {
		t.Fatalf("register volume: %v", err)
	}
	if err := m.SetWeather(validWeather()); err != nil {
		t.Fatalf("set weather: %v", err)
	}
	m.BeginFrame(1, impl.Camera{Position: impl.Vec3{X: 0, Y: 0, Z: 0}, Forward: impl.Vec3{X: 0, Y: 0, Z: 1}})
	result, err := m.MarchPixel(impl.PixelRequest{PixelID: 5, Dir: impl.Vec3{X: 0, Y: 0, Z: 1}, Depth: 400})
	if err != nil {
		t.Fatalf("march pixel: %v", err)
	}
	if !result.Undersampled || !result.ClearSky {
		t.Fatalf("exhausted pixel must be undersampled and clear: %+v", result)
	}
}

func TestSnapshotRoundTripPreservesStats(t *testing.T) {
	m := newTestMarch()
	if err := m.RegisterVolume(validVolume()); err != nil {
		t.Fatalf("register volume: %v", err)
	}
	if err := m.SetWeather(validWeather()); err != nil {
		t.Fatalf("set weather: %v", err)
	}
	m.BeginFrame(1, impl.Camera{Position: impl.Vec3{X: 0, Y: 0, Z: 0}, Forward: impl.Vec3{X: 0, Y: 0, Z: 1}})
	data, err := m.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("snapshot: %v len=%d", err, len(data))
	}
	restored := newTestMarch()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := restored.Stats().Frames; got != m.Stats().Frames {
		t.Fatalf("frames after restore = %d", got)
	}
	if _, ok := restored.Volume("cumulus"); !ok {
		t.Fatalf("volume missing after restore")
	}
}
