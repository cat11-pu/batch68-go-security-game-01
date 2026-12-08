package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-render-06"
)

func furConfig() impl.FurConfig {
	return impl.FurConfig{
		MaxShellsPerInstance: 8,
		MaxInstances:         16,
		MaxFrameFragments:    100000,
		DitherSteps:          16,
		FadeBand:             1,
		NearDistance:         4,
		FarDistance:          12,
	}
}

func furDensity(id string, version, width, height int, value float64) impl.DensityMap {
	samples := make([]float64, width*height)
	for i := range samples {
		samples[i] = value
	}
	return impl.DensityMap{ID: id, Version: version, Width: width, Height: height, Samples: samples}
}

func furInstance(id string, shells int) impl.FurDescriptor {
	return impl.FurDescriptor{
		ID:           id,
		Shells:       shells,
		HairLength:   0.4,
		DensityMapID: "density",
		Gravity:      impl.FurVec3{Y: -1},
		Wind:         impl.FurVec3{X: 0.2},
	}
}

func newFur(t *testing.T, cfg impl.FurConfig) *impl.FurShellCoverage {
	t.Helper()
	f := impl.NewFurShellCoverage(cfg)
	if err := f.RegisterDensityMap(furDensity("density", 1, 4, 4, 0.5)); err != nil {
		t.Fatalf("RegisterDensityMap failed: %v", err)
	}
	return f
}

func mustFurInstance(t *testing.T, f *impl.FurShellCoverage, desc impl.FurDescriptor) {
	t.Helper()
	if err := f.RegisterInstance(desc); err != nil {
		t.Fatalf("RegisterInstance(%q) failed: %v", desc.ID, err)
	}
}

func mustShells(t *testing.T, f *impl.FurShellCoverage, id string) []impl.ShellState {
	t.Helper()
	shells, err := f.Shells(id)
	if err != nil {
		t.Fatalf("Shells(%q) failed: %v", id, err)
	}
	return shells
}

func TestRegisterDensityMapValidation(t *testing.T) {
	f := impl.NewFurShellCoverage(furConfig())
	invalid := []impl.DensityMap{
		{ID: "", Version: 1, Width: 2, Height: 2, Samples: []float64{0, 0, 0, 0}},
		{ID: "bad", Version: 1, Width: 0, Height: 2, Samples: nil},
		{ID: "bad", Version: 1, Width: 2, Height: 2, Samples: []float64{0, 0, 0}},
		{ID: "bad", Version: 1, Width: 2, Height: 2, Samples: []float64{0, 0, 0, -0.1}},
		{ID: "bad", Version: 1, Width: 2, Height: 2, Samples: []float64{0, 0, 0, 1.5}},
	}
	for i, m := range invalid {
		if err := f.RegisterDensityMap(m); !errors.Is(err, impl.ErrInvalidDensity) {
			t.Fatalf("invalid case %d error = %v, want ErrInvalidDensity", i, err)
		}
	}
	if err := f.RegisterDensityMap(furDensity("density", 1, 2, 2, 0.5)); err != nil {
		t.Fatalf("valid registration failed: %v", err)
	}
	if err := f.RegisterDensityMap(furDensity("density", 2, 2, 2, 0.5)); !errors.Is(err, impl.ErrDensityExists) {
		t.Fatalf("duplicate error = %v, want ErrDensityExists", err)
	}
	got, ok := f.DensityMap("density")
	if !ok || got.Width != 2 || got.Height != 2 || got.Version != 1 {
		t.Fatalf("DensityMap = %+v/%v, want the registered 2x2 map", got, ok)
	}
	stats := f.Stats()
	if stats.DensityMaps != 1 {
		t.Fatalf("DensityMaps = %d, want 1", stats.DensityMaps)
	}
	if stats.RejectedMaps < len(invalid) {
		t.Fatalf("RejectedMaps = %d, want at least %d", stats.RejectedMaps, len(invalid))
	}
}

func TestDensityVersionInvalidation(t *testing.T) {
	f := newFur(t, furConfig())
	mustFurInstance(t, f, furInstance("coat", 4))
	if shells := mustShells(t, f, "coat"); len(shells) != 4 {
		t.Fatalf("shells = %d, want 4", len(shells))
	}
	if err := f.SetDensityVersion("density", 1); !errors.Is(err, impl.ErrVersionRegress) {
		t.Fatalf("same version error = %v, want ErrVersionRegress", err)
	}
	if err := f.SetDensityVersion("ghost", 2); !errors.Is(err, impl.ErrDensityNotFound) {
		t.Fatalf("unknown map error = %v, want ErrDensityNotFound", err)
	}
	if err := f.SetDensityVersion("density", 2); err != nil {
		t.Fatalf("advance version failed: %v", err)
	}
	if _, err := f.Shells("coat"); !errors.Is(err, impl.ErrCacheStale) {
		t.Fatalf("shells after version bump error = %v, want ErrCacheStale", err)
	}
	if got := f.Stats().Stale; got != 1 {
		t.Fatalf("Stale = %d, want 1", got)
	}
	if err := f.SetDensityVersion("density", 2); !errors.Is(err, impl.ErrVersionRegress) {
		t.Fatalf("repeated version error = %v, want ErrVersionRegress", err)
	}
}

func TestRegisterInstanceValidation(t *testing.T) {
	cfg := furConfig()
	cfg.MaxInstances = 2
	f := newFur(t, cfg)
	invalid := []impl.FurDescriptor{
		{ID: "", Shells: 4, HairLength: 0.4, DensityMapID: "density"},
		{ID: "bad", Shells: 0, HairLength: 0.4, DensityMapID: "density"},
		{ID: "bad", Shells: 4, HairLength: -0.1, DensityMapID: "density"},
	}
	for i, desc := range invalid {
		if err := f.RegisterInstance(desc); !errors.Is(err, impl.ErrInvalidInstance) {
			t.Fatalf("invalid case %d error = %v, want ErrInvalidInstance", i, err)
		}
	}
	missing := furInstance("lost", 4)
	missing.DensityMapID = "ghost"
	if err := f.RegisterInstance(missing); !errors.Is(err, impl.ErrDensityMissing) {
		t.Fatalf("unknown map error = %v, want ErrDensityMissing", err)
	}
	mustFurInstance(t, f, furInstance("coat", 4))
	if err := f.RegisterInstance(furInstance("coat", 4)); !errors.Is(err, impl.ErrInstanceExists) {
		t.Fatalf("duplicate error = %v, want ErrInstanceExists", err)
	}
	mustFurInstance(t, f, furInstance("vest", 4))
	if err := f.RegisterInstance(furInstance("cape", 4)); !errors.Is(err, impl.ErrInstanceFull) {
		t.Fatalf("over capacity error = %v, want ErrInstanceFull", err)
	}
	if got := f.Stats().Instances; got != 2 {
		t.Fatalf("Instances = %d, want 2", got)
	}
	if _, ok := f.Instance("coat"); !ok {
		t.Fatalf("Instance(coat) not found")
	}
	if _, ok := f.Instance("ghost"); ok {
		t.Fatalf("Instance(ghost) unexpectedly found")
	}
	if got := f.Stats().RejectedInstances; got < 5 {
		t.Fatalf("RejectedInstances = %d, want at least 5", got)
	}
}

func TestShellOffsetsStrictlyIncrease(t *testing.T) {
	f := newFur(t, furConfig())
	mustFurInstance(t, f, furInstance("coat", 4))
	shells := mustShells(t, f, "coat")
	if len(shells) != 4 {
		t.Fatalf("shells = %d, want 4", len(shells))
	}
	for i, shell := range shells {
		if shell.Layer != i {
			t.Fatalf("shell %d reports layer %d", i, shell.Layer)
		}
		if shell.Offset < 0 {
			t.Fatalf("shell %d offset = %v, want non negative", i, shell.Offset)
		}
		if i > 0 && shell.Offset <= shells[i-1].Offset {
			t.Fatalf("shell %d offset %v does not exceed %v", i, shell.Offset, shells[i-1].Offset)
		}
		if shell.Coverage <= 0 || shell.Coverage > 1 {
			t.Fatalf("shell %d coverage = %v, want in (0,1]", i, shell.Coverage)
		}
		if i > 0 && shell.Coverage > shells[i-1].Coverage+1e-12 {
			t.Fatalf("shell %d coverage %v exceeds inner coverage %v", i, shell.Coverage, shells[i-1].Coverage)
		}
	}
	if shells[3].Offset <= shells[0].Offset {
		t.Fatalf("outer offset %v does not exceed inner offset %v", shells[3].Offset, shells[0].Offset)
	}
}

func TestShellCountCappedPerInstance(t *testing.T) {
	cfg := furConfig()
	cfg.MaxShellsPerInstance = 3
	f := newFur(t, cfg)
	mustFurInstance(t, f, furInstance("dense", 9))
	shells := mustShells(t, f, "dense")
	if len(shells) != 3 {
		t.Fatalf("shells = %d, want the cap 3", len(shells))
	}
	lod, err := f.LOD("dense", 1)
	if err != nil {
		t.Fatalf("LOD failed: %v", err)
	}
	if lod.Shells != 3 {
		t.Fatalf("LOD shells = %d, want the cap 3", lod.Shells)
	}
}

func TestLODBandsAndTransitionFade(t *testing.T) {
	f := newFur(t, furConfig())
	mustFurInstance(t, f, furInstance("coat", 8))
	near, err := f.LOD("coat", 1)
	if err != nil {
		t.Fatalf("near LOD failed: %v", err)
	}
	if near.Band != 0 || near.Shells != 8 || near.Fade != 1 {
		t.Fatalf("near LOD = %+v, want band 0 with 8 shells and fade 1", near)
	}
	mid, err := f.LOD("coat", 8)
	if err != nil {
		t.Fatalf("mid LOD failed: %v", err)
	}
	if mid.Band != 1 || mid.Shells >= 8 || mid.Shells <= 3 || mid.Fade != 1 {
		t.Fatalf("mid LOD = %+v, want a reduced band 1 count", mid)
	}
	far, err := f.LOD("coat", 20)
	if err != nil {
		t.Fatalf("far LOD failed: %v", err)
	}
	if far.Band != 2 || far.Shells < 1 || far.Shells >= mid.Shells {
		t.Fatalf("far LOD = %+v, want a band 2 count below the mid count", far)
	}
	fade, err := f.LOD("coat", 3.5)
	if err != nil {
		t.Fatalf("transition LOD failed: %v", err)
	}
	if fade.Band != 0 || fade.Fade <= 0.4 || fade.Fade >= 0.6 {
		t.Fatalf("transition LOD = %+v, want fade near 0.5 inside band 0", fade)
	}
	consistent, err := f.LOD("coat", 2.5)
	if err != nil {
		t.Fatalf("outside transition LOD failed: %v", err)
	}
	if consistent.Fade != 1 {
		t.Fatalf("outside transition fade = %v, want 1", consistent.Fade)
	}
}

func TestCoverageDitherDeterministic(t *testing.T) {
	cfg := furConfig()
	f := newFur(t, furConfig())
	mustFurInstance(t, f, furInstance("coat", 4))
	first, err := f.Coverage("coat", 1, 2, 3, 1)
	if err != nil {
		t.Fatalf("Coverage failed: %v", err)
	}
	second, err := f.Coverage("coat", 1, 2, 3, 1)
	if err != nil {
		t.Fatalf("second Coverage failed: %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("coverage differs for identical pixel and layer: %+v vs %+v", first, second)
	}
	if first.Coverage <= 0 || first.Coverage > 1 {
		t.Fatalf("coverage = %v, want in (0,1]", first.Coverage)
	}
	if first.Kept != (first.Coverage >= first.Threshold) {
		t.Fatalf("kept = %v but coverage %v threshold %v", first.Kept, first.Coverage, first.Threshold)
	}
	if first.Culled {
		t.Fatalf("near coverage reported culled")
	}
	kept, culled := 0, 0
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			for layer := 0; layer < 4; layer++ {
				sample, err := f.Coverage("coat", layer, x, y, 1)
				if err != nil {
					t.Fatalf("Coverage(%d,%d,%d) failed: %v", layer, x, y, err)
				}
				if sample.Kept {
					kept++
				} else {
					culled++
				}
				if sample.Kept != (sample.Coverage >= sample.Threshold) {
					t.Fatalf("kept disagrees with threshold at %d/%d/%d", layer, x, y)
				}
			}
		}
	}
	if kept == 0 || culled == 0 {
		t.Fatalf("kept = %d, culled = %d, want both decisions to appear", kept, culled)
	}
	if cfg.DitherSteps != 16 {
		t.Fatalf("unexpected test config")
	}
}

func TestMissingDensityMapBaseOnly(t *testing.T) {
	f := newFur(t, furConfig())
	mustFurInstance(t, f, furInstance("coat", 4))
	bare := furInstance("bare", 4)
	bare.DensityMapID = ""
	mustFurInstance(t, f, bare)
	if err := f.RemoveDensityMap("density"); err != nil {
		t.Fatalf("RemoveDensityMap failed: %v", err)
	}
	if _, err := f.Shells("coat"); !errors.Is(err, impl.ErrDensityMissing) {
		t.Fatalf("shells without density error = %v, want ErrDensityMissing", err)
	}
	plan, err := f.PlanFrame([]impl.FurView{{InstanceID: "coat", Distance: 1, Pixels: 64}})
	if err != nil {
		t.Fatalf("PlanFrame failed: %v", err)
	}
	if len(plan.Instances) != 1 {
		t.Fatalf("plan instances = %d, want 1", len(plan.Instances))
	}
	entry := plan.Instances[0]
	if !entry.BaseOnly || entry.Shells != 0 || entry.Fragments != 0 || plan.Fragments != 0 {
		t.Fatalf("plan entry = %+v, fragments = %d, want a base only plan", entry, plan.Fragments)
	}
	if err := f.RemoveDensityMap("density"); !errors.Is(err, impl.ErrDensityNotFound) {
		t.Fatalf("second removal error = %v, want ErrDensityNotFound", err)
	}
}

func TestRebuildBudgetBatches(t *testing.T) {
	f := newFur(t, furConfig())
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		mustFurInstance(t, f, furInstance(id, 4))
	}
	if err := f.SetDensityVersion("density", 2); err != nil {
		t.Fatalf("version bump failed: %v", err)
	}
	if got := f.Stats().Stale; got != 5 {
		t.Fatalf("Stale = %d, want 5", got)
	}
	rebuilt, err := f.Rebuild(2)
	if err != nil {
		t.Fatalf("Rebuild failed: %v", err)
	}
	if rebuilt != 2 {
		t.Fatalf("first rebuild = %d, want 2", rebuilt)
	}
	if _, err := f.Rebuild(0); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("zero budget error = %v, want ErrInvalidBudget", err)
	}
	if got := f.Stats().Stale; got != 3 {
		t.Fatalf("Stale after first batch = %d, want 3", got)
	}
	rebuilt, err = f.Rebuild(2)
	if err != nil || rebuilt != 2 {
		t.Fatalf("second rebuild = %d/%v, want 2 and no error", rebuilt, err)
	}
	rebuilt, err = f.Rebuild(5)
	if err != nil || rebuilt != 1 {
		t.Fatalf("final rebuild = %d/%v, want 1 and no error", rebuilt, err)
	}
	rebuilt, err = f.Rebuild(1)
	if err != nil || rebuilt != 0 {
		t.Fatalf("idle rebuild = %d/%v, want 0 and no error", rebuilt, err)
	}
	if got := f.Stats().Stale; got != 0 {
		t.Fatalf("Stale = %d, want 0", got)
	}
	if got := f.Stats().Rebuilt; got != 5 {
		t.Fatalf("Rebuilt = %d, want 5", got)
	}
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		if shells := mustShells(t, f, id); len(shells) != 4 {
			t.Fatalf("shells of %q = %d, want 4", id, len(shells))
		}
	}
}

func TestFramePlanDegradesFarthest(t *testing.T) {
	cfg := furConfig()
	cfg.NearDistance = 30
	cfg.FarDistance = 90
	cfg.MaxFrameFragments = 900
	f := newFur(t, cfg)
	for _, id := range []string{"near", "mid", "far"} {
		mustFurInstance(t, f, furInstance(id, 4))
	}
	views := []impl.FurView{
		{InstanceID: "near", Distance: 1, Pixels: 100},
		{InstanceID: "mid", Distance: 5, Pixels: 100},
		{InstanceID: "far", Distance: 20, Pixels: 100},
	}
	plan, err := f.PlanFrame(views)
	if err != nil {
		t.Fatalf("PlanFrame failed: %v", err)
	}
	if plan.Fragments != 900 {
		t.Fatalf("plan fragments = %d, want 900", plan.Fragments)
	}
	byID := map[string]impl.InstancePlan{}
	for _, entry := range plan.Instances {
		byID[entry.InstanceID] = entry
	}
	if byID["near"].Shells != 4 || byID["mid"].Shells != 4 {
		t.Fatalf("near/mid shells = %d/%d, want the near instances preserved", byID["near"].Shells, byID["mid"].Shells)
	}
	if byID["far"].Shells != 1 || !byID["far"].Degraded {
		t.Fatalf("far entry = %+v, want a degraded single shell", byID["far"])
	}
	if byID["near"].Degraded {
		t.Fatalf("near entry was degraded before the far entry")
	}
	next, err := f.PlanFrame(views)
	if err != nil {
		t.Fatalf("second PlanFrame failed: %v", err)
	}
	if next.Frame != plan.Frame+1 {
		t.Fatalf("frame = %d, want %d", next.Frame, plan.Frame+1)
	}
	if got := f.Stats().Frame; got != next.Frame {
		t.Fatalf("stats frame = %d, want %d", got, next.Frame)
	}
	if got := f.Stats().Degraded; got < 1 {
		t.Fatalf("Degraded = %d, want at least 1", got)
	}
}

func TestFramePlanEmptyAndUnknown(t *testing.T) {
	f := newFur(t, furConfig())
	mustFurInstance(t, f, furInstance("coat", 4))
	if _, err := f.PlanFrame([]impl.FurView{{InstanceID: "ghost", Distance: 1, Pixels: 8}}); !errors.Is(err, impl.ErrInstanceNotFound) {
		t.Fatalf("unknown instance error = %v, want ErrInstanceNotFound", err)
	}
	plan, err := f.PlanFrame(nil)
	if err != nil {
		t.Fatalf("empty PlanFrame failed: %v", err)
	}
	if len(plan.Instances) != 0 || plan.Fragments != 0 {
		t.Fatalf("empty plan = %+v, want no instances and no fragments", plan)
	}
	if plan.Frame < 1 {
		t.Fatalf("frame = %d, want a positive frame number", plan.Frame)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	cfg := furConfig()
	f := newFur(t, cfg)
	mustFurInstance(t, f, furInstance("coat", 4))
	mustFurInstance(t, f, furInstance("vest", 6))
	if err := f.SetDensityVersion("density", 2); err != nil {
		t.Fatalf("version bump failed: %v", err)
	}
	if _, err := f.Rebuild(1); err != nil {
		t.Fatalf("partial rebuild failed: %v", err)
	}
	data, err := f.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("snapshot is empty")
	}
	restored := impl.NewFurShellCoverage(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	before, after := f.Stats(), restored.Stats()
	if after.Instances != before.Instances || after.DensityMaps != before.DensityMaps || after.Stale != before.Stale {
		t.Fatalf("restored stats = %+v, want %+v", after, before)
	}
	if after.Stale != 1 {
		t.Fatalf("restored stale = %d, want 1", after.Stale)
	}
	mapAfter, ok := restored.DensityMap("density")
	if !ok || mapAfter.Version != 2 {
		t.Fatalf("restored density map = %+v/%v, want version 2", mapAfter, ok)
	}
	if _, err := restored.Shells("coat"); err != nil {
		t.Fatalf("rebuilt instance is stale after restore: %v", err)
	}
	if _, err := restored.Shells("vest"); !errors.Is(err, impl.ErrCacheStale) {
		t.Fatalf("stale instance error = %v, want ErrCacheStale", err)
	}
	if _, err := restored.Rebuild(1); err != nil {
		t.Fatalf("rebuild after restore failed: %v", err)
	}
	if got := restored.Stats().Stale; got != 0 {
		t.Fatalf("stale after rebuild = %d, want 0", got)
	}
}

func TestRestoreRejectsMalformed(t *testing.T) {
	cfg := furConfig()
	f := newFur(t, cfg)
	mustFurInstance(t, f, furInstance("coat", 4))
	before := f.Stats()
	if err := f.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := f.Restore([]byte("not a fur snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if after := f.Stats(); after != before {
		t.Fatalf("stats after rejected restore = %+v, want %+v", after, before)
	}
	if _, ok := f.Instance("coat"); !ok {
		t.Fatalf("instance lost after rejected restore")
	}
	data, err := f.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	truncated := data[:len(data)/2]
	if err := f.Restore(truncated); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("truncated restore error = %v, want ErrBadSnapshot", err)
	}
}

func TestConcurrentRebuildHonorsBudget(t *testing.T) {
	f := newFur(t, furConfig())
	ids := []string{"a", "b", "c", "d", "e", "f", "g", "h"}
	for _, id := range ids {
		mustFurInstance(t, f, furInstance(id, 4))
	}
	if err := f.SetDensityVersion("density", 2); err != nil {
		t.Fatalf("version bump failed: %v", err)
	}
	const workers = 8
	var wg sync.WaitGroup
	results := make(chan int, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			count, err := f.Rebuild(1)
			results <- count
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	total := 0
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent rebuild error = %v", err)
		}
	}
	for count := range results {
		if count < 0 || count > 1 {
			t.Fatalf("single call rebuilt %d instances, want at most 1", count)
		}
		total += count
	}
	if total != len(ids) {
		t.Fatalf("total rebuilt = %d, want %d", total, len(ids))
	}
	if got := f.Stats().Stale; got != 0 {
		t.Fatalf("stale after concurrent rebuild = %d, want 0", got)
	}
	for _, id := range ids {
		if shells := mustShells(t, f, id); len(shells) != 4 {
			t.Fatalf("shells of %q = %d, want 4", id, len(shells))
		}
	}
}

func TestCoverageCulledBeyondLOD(t *testing.T) {
	f := newFur(t, furConfig())
	mustFurInstance(t, f, furInstance("coat", 8))
	for layer := 3; layer < 8; layer++ {
		sample, err := f.Coverage("coat", layer, 1, 1, 20)
		if err != nil {
			t.Fatalf("Coverage(%d) failed: %v", layer, err)
		}
		if !sample.Culled || sample.Kept {
			t.Fatalf("layer %d far sample = %+v, want culled", layer, sample)
		}
	}
	inner, err := f.Coverage("coat", 0, 1, 1, 20)
	if err != nil {
		t.Fatalf("inner Coverage failed: %v", err)
	}
	if inner.Culled {
		t.Fatalf("inner layer culled at far distance")
	}
}
