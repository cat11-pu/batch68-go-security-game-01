package task

import (
	"errors"
	"math"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-render-10"
)

func eyeConfig() impl.EyeConfig {
	return impl.EyeConfig{MaxEyes: 8}
}

func eyeDesc(id string) impl.EyeDesc {
	return impl.EyeDesc{
		ID:              id,
		CorneaRadius:    1,
		RefractiveIndex: 1.376,
		IrisRadius:      0.5,
		IrisPlaneZ:      0.6,
		PupilMin:        0.1,
		PupilMax:        0.5,
		AdaptationTau:   1,
		IrisVersion:     1,
		ProxyDistance:   4,
		ProxyHysteresis: 0.5,
	}
}

func newEye(t *testing.T, cfg impl.EyeConfig, desc impl.EyeDesc) *impl.EyeCorneaRefract {
	t.Helper()
	e := impl.NewEyeCorneaRefract(cfg)
	if err := e.RegisterEye(desc); err != nil {
		t.Fatalf("RegisterEye failed: %v", err)
	}
	return e
}

func centerIncident() impl.EyeIncident {
	return impl.EyeIncident{
		Point:     impl.EyeVec3{Z: -1},
		Direction: impl.EyeVec3{Z: 1},
	}
}

func offAxisIncident(sinI float64) impl.EyeIncident {
	return impl.EyeIncident{
		Point:     impl.EyeVec3{Z: -1},
		Direction: impl.EyeVec3{X: sinI, Z: math.Sqrt(1 - sinI*sinI)},
	}
}

func isZero(v impl.EyeVec3) bool {
	return v.X == 0 && v.Y == 0 && v.Z == 0
}

func TestRegisterEyeValidation(t *testing.T) {
	cfg := eyeConfig()
	cfg.MaxEyes = 1
	e := impl.NewEyeCorneaRefract(cfg)
	invalid := []func() impl.EyeDesc{
		func() impl.EyeDesc { d := eyeDesc(""); return d },
		func() impl.EyeDesc { d := eyeDesc("bad"); d.CorneaRadius = 0; return d },
		func() impl.EyeDesc { d := eyeDesc("bad"); d.RefractiveIndex = 1; return d },
		func() impl.EyeDesc { d := eyeDesc("bad"); d.IrisRadius = 0; return d },
		func() impl.EyeDesc { d := eyeDesc("bad"); d.IrisPlaneZ = 0; return d },
		func() impl.EyeDesc { d := eyeDesc("bad"); d.IrisPlaneZ = 1.2; return d },
		func() impl.EyeDesc { d := eyeDesc("bad"); d.PupilMin = 0; return d },
		func() impl.EyeDesc { d := eyeDesc("bad"); d.PupilMax = d.PupilMin; return d },
		func() impl.EyeDesc { d := eyeDesc("bad"); d.PupilMax = 0.6; return d },
		func() impl.EyeDesc { d := eyeDesc("bad"); d.AdaptationTau = 0; return d },
		func() impl.EyeDesc { d := eyeDesc("bad"); d.IrisVersion = 0; return d },
		func() impl.EyeDesc { d := eyeDesc("bad"); d.ProxyDistance = 0; return d },
		func() impl.EyeDesc { d := eyeDesc("bad"); d.ProxyHysteresis = d.ProxyDistance; return d },
		func() impl.EyeDesc { d := eyeDesc("bad"); d.CorneaRadius = math.NaN(); return d },
	}
	for i, build := range invalid {
		if err := e.RegisterEye(build()); !errors.Is(err, impl.ErrInvalidEye) {
			t.Fatalf("invalid case %d error = %v, want ErrInvalidEye", i, err)
		}
	}
	good := eyeDesc("left")
	if err := e.RegisterEye(good); err != nil {
		t.Fatalf("valid registration failed: %v", err)
	}
	if err := e.RegisterEye(good); !errors.Is(err, impl.ErrEyeExists) {
		t.Fatalf("duplicate error = %v, want ErrEyeExists", err)
	}
	second := eyeDesc("right")
	if err := e.RegisterEye(second); !errors.Is(err, impl.ErrEyeFull) {
		t.Fatalf("over capacity error = %v, want ErrEyeFull", err)
	}
	if _, ok := e.Eye("left"); !ok {
		t.Fatalf("Eye(left) not found")
	}
	state, ok := e.State("left")
	if !ok || state.PupilRadius != good.PupilMin || state.TargetRadius != good.PupilMin {
		t.Fatalf("initial state = %+v/%v, want both radii at the pupil minimum", state, ok)
	}
	if stats := e.Stats(); stats.Eyes != 1 || stats.Rejected < len(invalid) {
		t.Fatalf("stats = %+v, want one eye and at least %d rejections", stats, len(invalid))
	}
}

func TestAdvancePupilApproach(t *testing.T) {
	e := newEye(t, eyeConfig(), eyeDesc("left"))
	first, err := e.AdvancePupil("left", 0.5, 0.5)
	if err != nil {
		t.Fatalf("AdvancePupil failed: %v", err)
	}
	if first.PupilRadius <= 0.1 || first.PupilRadius >= 0.5 {
		t.Fatalf("first radius = %v, want strictly between the limits", first.PupilRadius)
	}
	if first.TargetRadius != 0.5 {
		t.Fatalf("target = %v, want 0.5", first.TargetRadius)
	}
	second, err := e.AdvancePupil("left", 0.5, 0.5)
	if err != nil {
		t.Fatalf("second AdvancePupil failed: %v", err)
	}
	if second.PupilRadius <= first.PupilRadius || second.PupilRadius >= 0.5 {
		t.Fatalf("second radius = %v, want a monotonic step below the target", second.PupilRadius)
	}
	previous := second.PupilRadius
	for i := 0; i < 50; i++ {
		state, err := e.AdvancePupil("left", 0.5, 1)
		if err != nil {
			t.Fatalf("advance %d failed: %v", i, err)
		}
		if state.PupilRadius < previous || state.PupilRadius > 0.5 {
			t.Fatalf("advance %d radius = %v, want monotonic and clamped", i, state.PupilRadius)
		}
		previous = state.PupilRadius
	}
	if previous < 0.4999 {
		t.Fatalf("radius = %v, want it close to the target 0.5", previous)
	}
	if got := e.Stats().Advances; got != 52 {
		t.Fatalf("Advances = %d, want 52", got)
	}
}

func TestAdvancePupilClampTargets(t *testing.T) {
	e := newEye(t, eyeConfig(), eyeDesc("left"))
	high, err := e.AdvancePupil("left", 2, 0.5)
	if err != nil {
		t.Fatalf("high target failed: %v", err)
	}
	if high.TargetRadius != 0.5 {
		t.Fatalf("high target = %v, want the pupil maximum", high.TargetRadius)
	}
	if high.PupilRadius < 0.1 || high.PupilRadius > 0.5 {
		t.Fatalf("high radius = %v, want inside the limits", high.PupilRadius)
	}
	low, err := e.AdvancePupil("left", -1, 0.5)
	if err != nil {
		t.Fatalf("low target failed: %v", err)
	}
	if low.TargetRadius != 0.1 {
		t.Fatalf("low target = %v, want the pupil minimum", low.TargetRadius)
	}
	if low.PupilRadius < 0.1 || low.PupilRadius > 0.5 {
		t.Fatalf("low radius = %v, want inside the limits", low.PupilRadius)
	}
}

func TestAdvancePupilInvalidDelta(t *testing.T) {
	e := newEye(t, eyeConfig(), eyeDesc("left"))
	before, _ := e.State("left")
	for _, dt := range []float64{0, -1, math.NaN()} {
		if _, err := e.AdvancePupil("left", 0.5, dt); !errors.Is(err, impl.ErrInvalidDelta) {
			t.Fatalf("dt %v error = %v, want ErrInvalidDelta", dt, err)
		}
	}
	after, _ := e.State("left")
	if after != before {
		t.Fatalf("state after rejected steps = %+v, want %+v", after, before)
	}
	if got := e.Stats().Advances; got != 0 {
		t.Fatalf("Advances = %d after rejected steps, want 0", got)
	}
	if _, err := e.AdvancePupil("ghost", 0.5, 1); !errors.Is(err, impl.ErrEyeNotFound) {
		t.Fatalf("unknown eye error = %v, want ErrEyeNotFound", err)
	}
}

func TestSelectPathHysteresis(t *testing.T) {
	e := newEye(t, eyeConfig(), eyeDesc("left"))
	path, err := e.SelectPath("left", 3.9)
	if err != nil {
		t.Fatalf("SelectPath failed: %v", err)
	}
	if path != impl.EyePathFull {
		t.Fatalf("path at 3.9 = %v, want the full path", path)
	}
	if _, err := e.Proxy("left"); !errors.Is(err, impl.ErrProxyMissing) {
		t.Fatalf("proxy before switching error = %v, want ErrProxyMissing", err)
	}
	path, err = e.SelectPath("left", 4.1)
	if err != nil {
		t.Fatalf("SelectPath failed: %v", err)
	}
	if path != impl.EyePathProxy {
		t.Fatalf("path at 4.1 = %v, want the proxy path", path)
	}
	proxy, err := e.Proxy("left")
	if err != nil {
		t.Fatalf("Proxy failed: %v", err)
	}
	state, _ := e.State("left")
	if !proxy.Valid || proxy.PupilRadius != state.PupilRadius || proxy.IrisVersion != 1 {
		t.Fatalf("proxy = %+v, want a snapshot of the current pupil radius and version", proxy)
	}
	if _, err := e.AdvancePupil("left", 0.5, 0.5); err != nil {
		t.Fatalf("AdvancePupil failed: %v", err)
	}
	stale, err := e.Proxy("left")
	if err != nil {
		t.Fatalf("Proxy after advance failed: %v", err)
	}
	if stale.PupilRadius != proxy.PupilRadius {
		t.Fatalf("proxy pupil changed from %v to %v after adaptation", proxy.PupilRadius, stale.PupilRadius)
	}
	path, err = e.SelectPath("left", 3.7)
	if err != nil {
		t.Fatalf("SelectPath failed: %v", err)
	}
	if path != impl.EyePathProxy {
		t.Fatalf("path at 3.7 = %v, want the proxy path inside the hysteresis band", path)
	}
	path, err = e.SelectPath("left", 3.4)
	if err != nil {
		t.Fatalf("SelectPath failed: %v", err)
	}
	if path != impl.EyePathFull {
		t.Fatalf("path at 3.4 = %v, want the full path", path)
	}
}

func TestSetIrisVersionInvalidatesProxy(t *testing.T) {
	e := newEye(t, eyeConfig(), eyeDesc("left"))
	if _, err := e.SelectPath("left", 4.5); err != nil {
		t.Fatalf("SelectPath failed: %v", err)
	}
	if err := e.SetIrisVersion("left", 1); !errors.Is(err, impl.ErrVersionRegress) {
		t.Fatalf("same version error = %v, want ErrVersionRegress", err)
	}
	if err := e.SetIrisVersion("ghost", 2); !errors.Is(err, impl.ErrEyeNotFound) {
		t.Fatalf("unknown eye error = %v, want ErrEyeNotFound", err)
	}
	if err := e.SetIrisVersion("left", 2); err != nil {
		t.Fatalf("version bump failed: %v", err)
	}
	if _, err := e.Proxy("left"); !errors.Is(err, impl.ErrProxyStale) {
		t.Fatalf("stale proxy error = %v, want ErrProxyStale", err)
	}
	path, err := e.SelectPath("left", 4.5)
	if err != nil {
		t.Fatalf("SelectPath failed: %v", err)
	}
	if path != impl.EyePathFull {
		t.Fatalf("path after version bump = %v, want the full path", path)
	}
	sample, err := e.Shade("left", centerIncident(), 4.5)
	if err != nil {
		t.Fatalf("Shade failed: %v", err)
	}
	if sample.Proxy {
		t.Fatalf("shading used a stale proxy")
	}
	state, _ := e.State("left")
	if state.IrisVersion != 2 {
		t.Fatalf("state version = %d, want 2", state.IrisVersion)
	}
}

func TestShadeCenterAdditiveHighlight(t *testing.T) {
	e := newEye(t, eyeConfig(), eyeDesc("left"))
	sample, err := e.Shade("left", centerIncident(), 1)
	if err != nil {
		t.Fatalf("Shade failed: %v", err)
	}
	if sample.TIR || sample.Proxy || !sample.IrisHit {
		t.Fatalf("center sample = %+v, want an iris hit", sample)
	}
	if sample.EdgeFade != 1 {
		t.Fatalf("edge fade = %v, want 1 at the center", sample.EdgeFade)
	}
	if sample.IrisUV.Radius != 0 {
		t.Fatalf("iris radius = %v, want 0 at the center", sample.IrisUV.Radius)
	}
	if sample.Fresnel <= 0 || sample.Highlight.X <= 0 {
		t.Fatalf("fresnel = %v highlight = %+v, want a positive corneal highlight", sample.Fresnel, sample.Highlight)
	}
	want := impl.EyeVec3{
		X: sample.IrisColor.X + sample.Highlight.X,
		Y: sample.IrisColor.Y + sample.Highlight.Y,
		Z: sample.IrisColor.Z + sample.Highlight.Z,
	}
	if math.Abs(sample.OutColor.X-want.X) > 1e-9 || math.Abs(sample.OutColor.Y-want.Y) > 1e-9 || math.Abs(sample.OutColor.Z-want.Z) > 1e-9 {
		t.Fatalf("out color = %+v, want the iris color plus the highlight %+v", sample.OutColor, want)
	}
	if got := e.Stats().Samples; got != 1 {
		t.Fatalf("Samples = %d, want 1", got)
	}
}

func TestShadeTotalInternalReflection(t *testing.T) {
	e := newEye(t, eyeConfig(), eyeDesc("left"))
	incident := impl.EyeIncident{
		Point:     impl.EyeVec3{Z: -1},
		Direction: impl.EyeVec3{X: 1, Z: 0.02},
	}
	sample, err := e.Shade("left", incident, 1)
	if err != nil {
		t.Fatalf("Shade failed: %v", err)
	}
	if !sample.TIR {
		t.Fatalf("grazing sample was not marked total internal reflection: %+v", sample)
	}
	if sample.IrisHit || !isZero(sample.IrisColor) || sample.IrisUV != (impl.EyeUV{}) {
		t.Fatalf("tir sample = %+v, want no iris read", sample)
	}
	if sample.OutColor != sample.Highlight {
		t.Fatalf("tir out color = %+v, want the environment highlight %+v", sample.OutColor, sample.Highlight)
	}
	if got := e.Stats().TIR; got != 1 {
		t.Fatalf("TIR = %d, want 1", got)
	}
}

func TestShadeOutsideIrisDisk(t *testing.T) {
	e := newEye(t, eyeConfig(), eyeDesc("left"))
	sample, err := e.Shade("left", offAxisIncident(0.5), 1)
	if err != nil {
		t.Fatalf("Shade failed: %v", err)
	}
	if sample.TIR {
		t.Fatalf("incident was unexpectedly reflected: %+v", sample)
	}
	if sample.IrisHit {
		t.Fatalf("iris hit outside the disk: %+v", sample)
	}
	if sample.EdgeFade != 0 || !isZero(sample.IrisColor) {
		t.Fatalf("outside sample = %+v, want a full fade without iris color", sample)
	}
	if sample.OutColor != sample.Highlight {
		t.Fatalf("outside out color = %+v, want only the highlight %+v", sample.OutColor, sample.Highlight)
	}
}

func TestShadePupilCompression(t *testing.T) {
	e := newEye(t, eyeConfig(), eyeDesc("left"))
	incident := offAxisIncident(0.2)
	small, err := e.Shade("left", incident, 1)
	if err != nil {
		t.Fatalf("Shade failed: %v", err)
	}
	if !small.IrisHit {
		t.Fatalf("small pupil sample missed the iris: %+v", small)
	}
	if _, err := e.AdvancePupil("left", 0.5, 100); err != nil {
		t.Fatalf("AdvancePupil failed: %v", err)
	}
	large, err := e.Shade("left", incident, 1)
	if err != nil {
		t.Fatalf("Shade failed: %v", err)
	}
	if !large.IrisHit {
		t.Fatalf("large pupil sample missed the iris: %+v", large)
	}
	if small.IrisUV.Radius <= large.IrisUV.Radius*2 {
		t.Fatalf("iris radius small = %v, large = %v, want the larger pupil to compress the radius", small.IrisUV.Radius, large.IrisUV.Radius)
	}
	if math.Abs(small.IrisUV.Angle-large.IrisUV.Angle) > 1e-9 {
		t.Fatalf("iris angle changed with the pupil: %v vs %v", small.IrisUV.Angle, large.IrisUV.Angle)
	}
}

func TestShadeProxyPath(t *testing.T) {
	e := newEye(t, eyeConfig(), eyeDesc("left"))
	near, err := e.Shade("left", centerIncident(), 1)
	if err != nil {
		t.Fatalf("near Shade failed: %v", err)
	}
	if near.Proxy {
		t.Fatalf("near sample used the proxy")
	}
	far, err := e.Shade("left", centerIncident(), 5)
	if err != nil {
		t.Fatalf("far Shade failed: %v", err)
	}
	if !far.Proxy {
		t.Fatalf("far sample did not use the proxy: %+v", far)
	}
	if isZero(far.OutColor) {
		t.Fatalf("proxy sample returned a zero color")
	}
	if got := e.Stats().ProxySamples; got != 1 {
		t.Fatalf("ProxySamples = %d, want 1", got)
	}
}

func TestShadeValidation(t *testing.T) {
	e := newEye(t, eyeConfig(), eyeDesc("left"))
	if _, err := e.Shade("ghost", centerIncident(), 1); !errors.Is(err, impl.ErrEyeNotFound) {
		t.Fatalf("unknown eye error = %v, want ErrEyeNotFound", err)
	}
	zeroDirection := impl.EyeIncident{Point: impl.EyeVec3{Z: -1}}
	if _, err := e.Shade("left", zeroDirection, 1); !errors.Is(err, impl.ErrInvalidIncident) {
		t.Fatalf("zero direction error = %v, want ErrInvalidIncident", err)
	}
	away := impl.EyeIncident{Point: impl.EyeVec3{Z: -1}, Direction: impl.EyeVec3{Z: -1}}
	if _, err := e.Shade("left", away, 1); !errors.Is(err, impl.ErrInvalidIncident) {
		t.Fatalf("outward direction error = %v, want ErrInvalidIncident", err)
	}
	zeroPoint := impl.EyeIncident{Direction: impl.EyeVec3{Z: 1}}
	if _, err := e.Shade("left", zeroPoint, 1); !errors.Is(err, impl.ErrInvalidIncident) {
		t.Fatalf("zero point error = %v, want ErrInvalidIncident", err)
	}
	if got := e.Stats().Samples; got != 0 {
		t.Fatalf("Samples = %d after rejected incidents, want 0", got)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	cfg := eyeConfig()
	e := newEye(t, cfg, eyeDesc("left"))
	if _, err := e.AdvancePupil("left", 0.5, 0.5); err != nil {
		t.Fatalf("AdvancePupil failed: %v", err)
	}
	if _, err := e.SelectPath("left", 4.5); err != nil {
		t.Fatalf("SelectPath failed: %v", err)
	}
	before, err := e.Shade("left", centerIncident(), 1)
	if err != nil {
		t.Fatalf("Shade failed: %v", err)
	}
	data, err := e.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("snapshot is empty")
	}
	restored := impl.NewEyeCorneaRefract(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	originalState, _ := e.State("left")
	restoredState, ok := restored.State("left")
	if !ok || restoredState.PupilRadius != originalState.PupilRadius || restoredState.TargetRadius != originalState.TargetRadius {
		t.Fatalf("restored state = %+v/%v, want %+v", restoredState, ok, originalState)
	}
	proxy, err := restored.Proxy("left")
	if err != nil {
		t.Fatalf("restored Proxy failed: %v", err)
	}
	if !proxy.Valid || proxy.IrisVersion != 1 {
		t.Fatalf("restored proxy = %+v, want a valid version one proxy", proxy)
	}
	after, err := restored.Shade("left", centerIncident(), 1)
	if err != nil {
		t.Fatalf("Shade after restore failed: %v", err)
	}
	if after != before {
		t.Fatalf("sample after restore = %+v, want %+v", after, before)
	}
	path, err := restored.SelectPath("left", 3.4)
	if err != nil {
		t.Fatalf("SelectPath after restore failed: %v", err)
	}
	if path != impl.EyePathFull {
		t.Fatalf("path at 3.4 after restore = %v, want full", path)
	}
	path, err = restored.SelectPath("left", 4.5)
	if err != nil {
		t.Fatalf("SelectPath after restore failed: %v", err)
	}
	if path != impl.EyePathProxy {
		t.Fatalf("path at 4.5 after restore = %v, want proxy", path)
	}
}

func TestRestoreRejectsMalformed(t *testing.T) {
	cfg := eyeConfig()
	e := newEye(t, cfg, eyeDesc("left"))
	before := e.Stats()
	if err := e.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := e.Restore([]byte("not an eye snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if after := e.Stats(); after != before {
		t.Fatalf("stats after rejected restore = %+v, want %+v", after, before)
	}
	if _, ok := e.Eye("left"); !ok {
		t.Fatalf("eye lost after rejected restore")
	}
	data, err := e.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := e.Restore(data[:len(data)/2]); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("truncated restore error = %v, want ErrBadSnapshot", err)
	}
}

func TestConcurrentAdvanceMatchesSequential(t *testing.T) {
	cfg := eyeConfig()
	sequential := newEye(t, cfg, eyeDesc("left"))
	concurrent := newEye(t, cfg, eyeDesc("left"))
	for i := 0; i < 8; i++ {
		if _, err := sequential.AdvancePupil("left", 0.5, 0.1); err != nil {
			t.Fatalf("sequential step %d failed: %v", i, err)
		}
	}
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := concurrent.AdvancePupil("left", 0.5, 0.1)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent step failed: %v", err)
		}
	}
	wantState, _ := sequential.State("left")
	gotState, _ := concurrent.State("left")
	if gotState.TargetRadius != wantState.TargetRadius {
		t.Fatalf("concurrent target = %v, want %v", gotState.TargetRadius, wantState.TargetRadius)
	}
	if math.Abs(gotState.PupilRadius-wantState.PupilRadius) > 1e-9 {
		t.Fatalf("concurrent radius = %v, want %v", gotState.PupilRadius, wantState.PupilRadius)
	}
	if gotState.PupilRadius <= 0.1 || gotState.PupilRadius >= 0.5 {
		t.Fatalf("concurrent radius = %v, want inside the pupil limits", gotState.PupilRadius)
	}
	if got := concurrent.Stats().Advances; got != 8 {
		t.Fatalf("Advances = %d, want 8", got)
	}
}
