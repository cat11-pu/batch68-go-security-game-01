package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-asset-bundle-refcount"
)

func testBundleConfig() impl.Config {
	return impl.Config{
		MaxBundles:  5,
		MaxDeps:     2,
		MaxResident: 4,
		MaxLeases:   6,
		MaxScan:     12,
	}
}

func newBundle(t *testing.T) *impl.BundleRegistry {
	t.Helper()
	return impl.NewBundleRegistry(testBundleConfig())
}

func registerBundle(t *testing.T, registry *impl.BundleRegistry, bundle string, weight int32, deps ...string) {
	t.Helper()
	spec := impl.BundleSpec{Bundle: bundle, Weight: weight}
	if len(deps) > 0 {
		spec.Deps = deps
	}
	if err := registry.RegisterBundle(spec); err != nil {
		t.Fatalf("RegisterBundle(%s): %v", bundle, err)
	}
}

func loadBundle(t *testing.T, registry *impl.BundleRegistry, bundle string) impl.LoadReceipt {
	t.Helper()
	receipt, err := registry.Load(bundle)
	if err != nil {
		t.Fatalf("Load(%s): %v", bundle, err)
	}
	checkBundleScan(t, receipt.Scanned, registry.Config().MaxScan)
	return receipt
}

func acquireLease(t *testing.T, registry *impl.BundleRegistry, bundle, consumer string) impl.AcquireReceipt {
	t.Helper()
	receipt, err := registry.Acquire(bundle, consumer)
	if err != nil {
		t.Fatalf("Acquire(%s, %s): %v", bundle, consumer, err)
	}
	checkBundleScan(t, receipt.Scanned, registry.Config().MaxScan)
	return receipt
}

func releaseLease(t *testing.T, registry *impl.BundleRegistry, lease impl.Lease) impl.ReleaseReceipt {
	t.Helper()
	receipt, err := registry.Release(lease)
	if err != nil {
		t.Fatalf("Release(%s, %s): %v", lease.Bundle, lease.Consumer, err)
	}
	checkBundleScan(t, receipt.Scanned, registry.Config().MaxScan)
	return receipt
}

func unloadBundle(t *testing.T, registry *impl.BundleRegistry, bundle string) impl.UnloadReceipt {
	t.Helper()
	receipt, err := registry.Unload(bundle)
	if err != nil {
		t.Fatalf("Unload(%s): %v", bundle, err)
	}
	checkBundleScan(t, receipt.Scanned, registry.Config().MaxScan)
	return receipt
}

func evictIdle(t *testing.T, registry *impl.BundleRegistry) impl.EvictReport {
	t.Helper()
	report, err := registry.Evict()
	if err != nil {
		t.Fatalf("Evict: %v", err)
	}
	if report.Scanned < 0 || report.Scanned > registry.Config().MaxScan {
		t.Fatalf("eviction inspected %d entries, want at most %d", report.Scanned, registry.Config().MaxScan)
	}
	return report
}

func checkBundleScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantBundleStrings(t *testing.T, what string, got, want []string) {
	t.Helper()
	if want == nil {
		if len(got) != 0 {
			t.Fatalf("%s = %v, want none", what, got)
		}
		return
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewRegistryReportsEmptyState(t *testing.T) {
	registry := impl.NewBundleRegistry(testBundleConfig())
	if got := registry.Config(); got != testBundleConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testBundleConfig())
	}
	if got := registry.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := registry.Bundles(); len(got) != 0 {
		t.Fatalf("Bundles() = %v, want none", got)
	}
	if got := registry.Residents(); len(got) != 0 {
		t.Fatalf("Residents() = %v, want none", got)
	}
	if got := registry.Pinned(); len(got) != 0 {
		t.Fatalf("Pinned() = %v, want none", got)
	}
	if view, ok := registry.Bundle("ghost"); ok || view.Bundle != "" {
		t.Fatalf("Bundle(ghost) = %+v/%v, want no entry", view, ok)
	}
	if view, ok := registry.Resolve("ghost"); ok || view.Bundle != "" {
		t.Fatalf("Resolve(ghost) = %+v/%v, want no entry", view, ok)
	}
	if got := registry.Dependencies("ghost"); len(got) != 0 {
		t.Fatalf("Dependencies(ghost) = %v, want none", got)
	}
	if got := registry.Dependents("ghost"); len(got) != 0 {
		t.Fatalf("Dependents(ghost) = %v, want none", got)
	}
	if lease, ok := registry.Lease("c1", "ghost"); ok || lease.Bundle != "" {
		t.Fatalf("Lease(c1, ghost) = %+v/%v, want no lease", lease, ok)
	}
	if got := registry.Leases("c1"); len(got) != 0 {
		t.Fatalf("Leases(c1) = %v, want none", got)
	}
	if got := registry.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := registry.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := registry.LastLoad(); got.Bundle != "" || len(got.Loaded) != 0 || got.Residents != 0 || got.Scanned != 0 {
		t.Fatalf("LastLoad() = %+v, want zero", got)
	}
	if got := registry.LastEvict(); got.Candidates != 0 || len(got.Dropped) != 0 || got.Residents != 0 || got.Scanned != 0 {
		t.Fatalf("LastEvict() = %+v, want zero", got)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate() on an empty registry: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	registry := newBundle(t)
	registerBundle(t, registry, "ui-kit", 4)
	registerBundle(t, registry, "hud", 2, "ui-kit")
	loadBundle(t, registry, "hud")
	acquireLease(t, registry, "hud", "c1")
	before := registry.Generation()
	tight := testBundleConfig()
	tight.MaxBundles = 1
	if err := registry.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the bundle count = %v, want ErrConfig", err)
	}
	tight = testBundleConfig()
	tight.MaxDeps = 0
	if err := registry.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no dependency budget = %v, want ErrConfig", err)
	}
	tight = testBundleConfig()
	tight.MaxResident = 1
	if err := registry.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the resident count = %v, want ErrConfig", err)
	}
	tight = testBundleConfig()
	tight.MaxLeases = 0
	if err := registry.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the lease count = %v, want ErrConfig", err)
	}
	tight = testBundleConfig()
	tight.MaxScan = 0
	if err := registry.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no scan budget = %v, want ErrConfig", err)
	}
	if got := registry.Config(); got != testBundleConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	if got := registry.Generation(); got != before {
		t.Fatalf("Generation() after rejected configures = %d, want %d", got, before)
	}
	wide := impl.Config{
		MaxBundles:  7,
		MaxDeps:     3,
		MaxResident: 6,
		MaxLeases:   10,
		MaxScan:     20,
	}
	if err := registry.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := registry.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if got := registry.Generation(); got != before {
		t.Fatalf("Generation() after an accepted configure = %d, want %d", got, before)
	}
	registerBundle(t, registry, "font", 1)
	if view, ok := registry.Bundle("hud"); !ok || view.Roots != 1 || view.Refs != 1 {
		t.Fatalf("Bundle(hud) = %+v/%v, want the existing root and lease kept", view, ok)
	}
	stats := registry.Stats()
	if stats.Registered != 3 || stats.Rejected != 5 || stats.Revision != before+1 {
		t.Fatalf("Stats() = %+v, want three registrations and five rejections", stats)
	}
	if got := registry.Generation(); got != before+1 {
		t.Fatalf("Generation() = %d, want %d", got, before+1)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterBundlesAndDependencies(t *testing.T) {
	registry := newBundle(t)
	registerBundle(t, registry, "ui-kit", 4)
	registerBundle(t, registry, "hud", 2, "ui-kit")
	registerBundle(t, registry, "font", 1, "ui-kit", "hud")
	wantBundleStrings(t, "Bundles()", registry.Bundles(), []string{"font", "hud", "ui-kit"})
	view, ok := registry.Bundle("hud")
	if !ok || view.Bundle != "hud" || view.Weight != 2 || view.Resident || view.Roots != 0 || view.Refs != 0 || view.Pinned || view.Generation != 0 {
		t.Fatalf("Bundle(hud) = %+v/%v, want a declared but unloaded bundle", view, ok)
	}
	wantBundleStrings(t, "Bundle(hud).Deps", view.Deps, []string{"ui-kit"})
	wantBundleStrings(t, "Bundle(hud).Dependents", view.Dependents, []string{"font"})
	if view, ok := registry.Bundle("ui-kit"); !ok || view.Resident || view.Generation != 0 {
		t.Fatalf("Bundle(ui-kit) = %+v/%v, want a declared dependency", view, ok)
	}
	wantBundleStrings(t, "Dependencies(font)", registry.Dependencies("font"), []string{"ui-kit", "hud"})
	wantBundleStrings(t, "Dependents(ui-kit)", registry.Dependents("ui-kit"), []string{"font", "hud"})
	wantBundleStrings(t, "Dependents(hud)", registry.Dependents("hud"), []string{"font"})
	wantBundleStrings(t, "Dependents(font)", registry.Dependents("font"), nil)
	if err := registry.RegisterBundle(impl.BundleSpec{Bundle: "ui-kit", Weight: 1}); !errors.Is(err, impl.ErrDuplicateBundle) {
		t.Fatalf("repeated RegisterBundle = %v, want ErrDuplicateBundle", err)
	}
	if err := registry.RegisterBundle(impl.BundleSpec{Bundle: "", Weight: 1}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterBundle with an empty identifier = %v, want ErrArgument", err)
	}
	if err := registry.RegisterBundle(impl.BundleSpec{Bundle: "zero", Weight: 0}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterBundle with a zero weight = %v, want ErrArgument", err)
	}
	if err := registry.RegisterBundle(impl.BundleSpec{Bundle: "orphan", Weight: 1, Deps: []string{"ghost"}}); !errors.Is(err, impl.ErrUnknownDep) {
		t.Fatalf("RegisterBundle with an unknown dependency = %v, want ErrUnknownDep", err)
	}
	if err := registry.RegisterBundle(impl.BundleSpec{Bundle: "twice", Weight: 1, Deps: []string{"ui-kit", "ui-kit"}}); !errors.Is(err, impl.ErrDuplicateDep) {
		t.Fatalf("RegisterBundle with a repeated dependency = %v, want ErrDuplicateDep", err)
	}
	if err := registry.RegisterBundle(impl.BundleSpec{Bundle: "wide", Weight: 1, Deps: []string{"ui-kit", "hud", "font"}}); !errors.Is(err, impl.ErrDepLimit) {
		t.Fatalf("RegisterBundle past the dependency cap = %v, want ErrDepLimit", err)
	}
	registerBundle(t, registry, "mesh-a", 1)
	registerBundle(t, registry, "mesh-b", 1)
	if err := registry.RegisterBundle(impl.BundleSpec{Bundle: "mesh-c", Weight: 1}); !errors.Is(err, impl.ErrBundleLimit) {
		t.Fatalf("RegisterBundle past the bundle cap = %v, want ErrBundleLimit", err)
	}
	wantBundleStrings(t, "Bundles() after the rejections", registry.Bundles(), []string{"font", "hud", "mesh-a", "mesh-b", "ui-kit"})
	stats := registry.Stats()
	if stats.Registered != 5 || stats.Rejected != 7 {
		t.Fatalf("Stats() = %+v, want five registrations and seven rejections", stats)
	}
	if got := registry.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestLoadAndAcquireLeases(t *testing.T) {
	registry := newBundle(t)
	registerBundle(t, registry, "atlas", 2)
	registerBundle(t, registry, "audio", 1)
	first := loadBundle(t, registry, "atlas")
	if first.Bundle != "atlas" || first.Residents != 1 {
		t.Fatalf("Load(atlas) = %+v, want the first resident bundle", first)
	}
	wantBundleStrings(t, "Load(atlas).Loaded", first.Loaded, []string{"atlas"})
	if got := registry.LastLoad(); got.Bundle != "atlas" || !slices.Equal(got.Loaded, []string{"atlas"}) {
		t.Fatalf("LastLoad() = %+v, want the accepted load", got)
	}
	second := loadBundle(t, registry, "atlas")
	if len(second.Loaded) != 0 || second.Residents != 1 {
		t.Fatalf("Load(atlas) again = %+v, want a second root over the same resident bundle", second)
	}
	acquired := acquireLease(t, registry, "atlas", "hud")
	if acquired.Lease != (impl.Lease{Bundle: "atlas", Consumer: "hud", Generation: 1}) {
		t.Fatalf("Acquire(atlas, hud) = %+v, want a lease at load generation 1", acquired.Lease)
	}
	if acquired.Refs != 1 {
		t.Fatalf("Acquire(atlas, hud).Refs = %d, want 1", acquired.Refs)
	}
	if _, err := registry.Acquire("atlas", "hud"); !errors.Is(err, impl.ErrDuplicateLease) {
		t.Fatalf("repeated Acquire = %v, want ErrDuplicateLease", err)
	}
	if _, err := registry.Acquire("audio", "hud"); !errors.Is(err, impl.ErrNotLoaded) {
		t.Fatalf("Acquire of a declared but unloaded bundle = %v, want ErrNotLoaded", err)
	}
	if _, err := registry.Acquire("ghost", "hud"); !errors.Is(err, impl.ErrUnknownBundle) {
		t.Fatalf("Acquire of an unknown bundle = %v, want ErrUnknownBundle", err)
	}
	view, ok := registry.Resolve("atlas")
	if !ok || !view.Resident || view.Roots != 2 || view.Refs != 1 || view.Generation != 1 || view.Weight != 2 || view.Pinned {
		t.Fatalf("Resolve(atlas) = %+v/%v, want two roots and one lease at generation 1", view, ok)
	}
	if view, ok := registry.Resolve("audio"); ok || view.Bundle != "" {
		t.Fatalf("Resolve(audio) = %+v/%v, want an unloaded bundle", view, ok)
	}
	wantBundleStrings(t, "Leases(hud)", registry.Leases("hud"), []string{"atlas"})
	if lease, ok := registry.Lease("hud", "atlas"); !ok || lease != acquired.Lease {
		t.Fatalf("Lease(hud, atlas) = %+v/%v, want the accepted lease", lease, ok)
	}
	if lease, ok := registry.Lease("hud", "audio"); ok || lease.Bundle != "" {
		t.Fatalf("Lease(hud, audio) = %+v/%v, want no lease", lease, ok)
	}
	stats := registry.Stats()
	if stats.Loads != 2 || stats.Acquires != 1 || stats.Rejected != 3 || stats.Residents != 1 || stats.Leases != 1 {
		t.Fatalf("Stats() = %+v, want two loads, one lease and three rejections", stats)
	}
	if got := registry.Summary(); got != (impl.Summary{Bundles: 2, Residents: 1, Leases: 1, Pinned: 0, Refs: 1, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want one resident bundle under two roots", got)
	}
	if got := registry.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReleaseAndUnloadClearsResident(t *testing.T) {
	registry := newBundle(t)
	registerBundle(t, registry, "atlas", 2)
	loadBundle(t, registry, "atlas")
	acquired := acquireLease(t, registry, "atlas", "c1")
	released := releaseLease(t, registry, acquired.Lease)
	if released.Bundle != "atlas" || released.Consumer != "c1" || released.Generation != 1 || released.Refs != 0 || !released.Resident {
		t.Fatalf("Release = %+v, want the lease gone and the bundle still resident", released)
	}
	if _, err := registry.Release(acquired.Lease); !errors.Is(err, impl.ErrNoLease) {
		t.Fatalf("repeated Release = %v, want ErrNoLease", err)
	}
	unloaded := unloadBundle(t, registry, "atlas")
	wantBundleStrings(t, "Unload(atlas).Unloaded", unloaded.Unloaded, []string{"atlas"})
	if unloaded.Residents != 0 {
		t.Fatalf("Unload(atlas).Residents = %d, want none resident", unloaded.Residents)
	}
	if view, ok := registry.Resolve("atlas"); ok || view.Bundle != "" {
		t.Fatalf("Resolve(atlas) after the unload = %+v/%v, want an unloaded bundle", view, ok)
	}
	wantBundleStrings(t, "Residents()", registry.Residents(), nil)
	if _, err := registry.Unload("atlas"); !errors.Is(err, impl.ErrNotLoaded) {
		t.Fatalf("repeated Unload = %v, want ErrNotLoaded", err)
	}
	reloaded := loadBundle(t, registry, "atlas")
	wantBundleStrings(t, "Load(atlas).Loaded", reloaded.Loaded, []string{"atlas"})
	view, ok := registry.Resolve("atlas")
	if !ok || view.Generation != 2 || view.Roots != 1 || view.Refs != 0 {
		t.Fatalf("Resolve(atlas) after a reload = %+v/%v, want a fresh load generation", view, ok)
	}
	stats := registry.Stats()
	if stats.Loads != 2 || stats.Acquires != 1 || stats.Releases != 1 || stats.Unloads != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want one release, one unload and two rejections", stats)
	}
	if got := registry.Summary(); got != (impl.Summary{Bundles: 1, Residents: 1, Leases: 0, Pinned: 0, Refs: 0, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want one resident bundle without references", got)
	}
	if got := registry.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPinnedBundleSurvivesUnloadAndEviction(t *testing.T) {
	registry := newBundle(t)
	registerBundle(t, registry, "core", 3)
	registerBundle(t, registry, "temp", 1)
	loadBundle(t, registry, "core")
	loadBundle(t, registry, "temp")
	if view, err := registry.Pin("core"); err != nil || !view.Pinned || view.Roots != 1 {
		t.Fatalf("Pin(core) = %+v/%v, want a pinned resident bundle", view, err)
	}
	if _, err := registry.Pin("core"); !errors.Is(err, impl.ErrAlreadyPinned) {
		t.Fatalf("repeated Pin = %v, want ErrAlreadyPinned", err)
	}
	if _, err := registry.Pin("ghost"); !errors.Is(err, impl.ErrUnknownBundle) {
		t.Fatalf("Pin of an unknown bundle = %v, want ErrUnknownBundle", err)
	}
	if view, err := registry.Pin("temp"); err != nil || !view.Pinned {
		t.Fatalf("Pin(temp) = %+v/%v, want the temporary bundle pinned", view, err)
	}
	if view, err := registry.Unpin("temp"); err != nil || view.Pinned {
		t.Fatalf("Unpin(temp) = %+v/%v, want the pin removed", view, err)
	}
	if _, err := registry.Unpin("temp"); !errors.Is(err, impl.ErrNotPinned) {
		t.Fatalf("repeated Unpin = %v, want ErrNotPinned", err)
	}
	if _, err := registry.Unload("core"); !errors.Is(err, impl.ErrPinned) {
		t.Fatalf("Unload of a pinned bundle = %v, want ErrPinned", err)
	}
	wantBundleStrings(t, "Pinned()", registry.Pinned(), []string{"core"})
	acquired := acquireLease(t, registry, "temp", "c1")
	held := unloadBundle(t, registry, "temp")
	if len(held.Unloaded) != 0 || held.Residents != 2 || held.Roots != 0 {
		t.Fatalf("Unload(temp) while leased = %+v, want the root dropped but the bundle resident", held)
	}
	if report := evictIdle(t, registry); report.Candidates != 0 || len(report.Dropped) != 0 || report.Residents != 2 {
		t.Fatalf("Evict() while leased = %+v, want nothing reclaimed", report)
	}
	releaseLease(t, registry, acquired.Lease)
	report := evictIdle(t, registry)
	if report.Candidates != 1 {
		t.Fatalf("Evict() = %+v, want the idle temporary bundle as a candidate", report)
	}
	wantBundleStrings(t, "Evict().Dropped", report.Dropped, []string{"temp"})
	if report.Residents != 1 {
		t.Fatalf("Evict().Residents = %d, want the pinned core left", report.Residents)
	}
	if view, ok := registry.Resolve("temp"); ok || view.Bundle != "" {
		t.Fatalf("Resolve(temp) after the eviction = %+v/%v, want it reclaimed", view, ok)
	}
	if view, ok := registry.Resolve("core"); !ok || !view.Pinned {
		t.Fatalf("Resolve(core) = %+v/%v, want the pinned bundle untouched", view, ok)
	}
	if _, err := registry.Unpin("core"); err != nil {
		t.Fatalf("Unpin(core): %v", err)
	}
	final := unloadBundle(t, registry, "core")
	wantBundleStrings(t, "Unload(core).Unloaded", final.Unloaded, []string{"core"})
	stats := registry.Stats()
	if stats.Rejected != 4 || stats.Evicted != 1 || stats.Unloads != 2 {
		t.Fatalf("Stats() = %+v, want four rejections, one eviction and two unloads", stats)
	}
	if got := registry.Generation(); got != 13 {
		t.Fatalf("Generation() = %d, want 13", got)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEvictReclaimsUnrootedResidents(t *testing.T) {
	registry := newBundle(t)
	registerBundle(t, registry, "atlas", 2)
	registerBundle(t, registry, "audio", 1)
	loadBundle(t, registry, "atlas")
	loadBundle(t, registry, "audio")
	atlas := acquireLease(t, registry, "atlas", "c1")
	audio := acquireLease(t, registry, "audio", "c2")
	for _, bundle := range []string{"atlas", "audio"} {
		dropped := unloadBundle(t, registry, bundle)
		if len(dropped.Unloaded) != 0 || dropped.Roots != 0 || dropped.Residents != 2 {
			t.Fatalf("Unload(%s) while leased = %+v, want the root dropped and the bundle kept", bundle, dropped)
		}
	}
	if report := evictIdle(t, registry); report.Candidates != 0 || len(report.Dropped) != 0 {
		t.Fatalf("Evict() with live leases = %+v, want nothing reclaimed", report)
	}
	releaseLease(t, registry, atlas.Lease)
	report := evictIdle(t, registry)
	if report.Candidates != 1 {
		t.Fatalf("Evict() = %+v, want one candidate", report)
	}
	wantBundleStrings(t, "Evict().Dropped", report.Dropped, []string{"atlas"})
	if report.Residents != 1 {
		t.Fatalf("Evict().Residents = %d, want one resident left", report.Residents)
	}
	releaseLease(t, registry, audio.Lease)
	final := evictIdle(t, registry)
	wantBundleStrings(t, "Evict().Dropped", final.Dropped, []string{"audio"})
	if final.Residents != 0 {
		t.Fatalf("Evict().Residents = %d, want none", final.Residents)
	}
	again := evictIdle(t, registry)
	if again.Candidates != 0 || len(again.Dropped) != 0 || again.Residents != 0 {
		t.Fatalf("Evict() on an empty resident table = %+v, want nothing reclaimed", again)
	}
	if got := registry.Summary(); got != (impl.Summary{Bundles: 2, Residents: 0, Leases: 0, Pinned: 0, Refs: 0, Revision: 12}) {
		t.Fatalf("Summary() = %+v, want two declared but no resident bundles", got)
	}
	if got := registry.Generation(); got != 12 {
		t.Fatalf("Generation() = %d, want rejected evictions to leave it at 12", got)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedAcquisitions(t *testing.T) {
	registry := newBundle(t)
	registerBundle(t, registry, "atlas", 2)
	if _, err := registry.Acquire("", "c1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Acquire with an empty bundle = %v, want ErrArgument", err)
	}
	if _, err := registry.Acquire("atlas", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Acquire with an empty consumer = %v, want ErrArgument", err)
	}
	if _, err := registry.Acquire("atlas", "c1"); !errors.Is(err, impl.ErrNotLoaded) {
		t.Fatalf("Acquire before the load = %v, want ErrNotLoaded", err)
	}
	if _, err := registry.Acquire("ghost", "c1"); !errors.Is(err, impl.ErrUnknownBundle) {
		t.Fatalf("Acquire of an unknown bundle = %v, want ErrUnknownBundle", err)
	}
	loadBundle(t, registry, "atlas")
	first := acquireLease(t, registry, "atlas", "c1")
	if _, err := registry.Acquire("atlas", "c1"); !errors.Is(err, impl.ErrDuplicateLease) {
		t.Fatalf("Acquire with a live lease = %v, want ErrDuplicateLease", err)
	}
	second := acquireLease(t, registry, "atlas", "c2")
	if first.Refs != 1 || second.Refs != 2 {
		t.Fatalf("Acquire refs = %d and %d, want one then two", first.Refs, second.Refs)
	}
	if view, ok := registry.Resolve("atlas"); !ok || view.Refs != 2 {
		t.Fatalf("Resolve(atlas) = %+v/%v, want two leases", view, ok)
	}
	wantBundleStrings(t, "Leases(c2)", registry.Leases("c2"), []string{"atlas"})
	stats := registry.Stats()
	if stats.Acquires != 2 || stats.Rejected != 5 {
		t.Fatalf("Stats() = %+v, want two acquisitions and five rejections", stats)
	}
	if got := registry.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectUnloadAndReleaseInWrongState(t *testing.T) {
	registry := newBundle(t)
	registerBundle(t, registry, "atlas", 2)
	registerBundle(t, registry, "audio", 1)
	if _, err := registry.Acquire("atlas", "c1"); !errors.Is(err, impl.ErrNotLoaded) {
		t.Fatalf("Acquire before the load = %v, want ErrNotLoaded", err)
	}
	if _, err := registry.Release(impl.Lease{Bundle: "atlas", Consumer: "c1", Generation: 1}); !errors.Is(err, impl.ErrNoLease) {
		t.Fatalf("Release without a lease = %v, want ErrNoLease", err)
	}
	loadBundle(t, registry, "atlas")
	acquired := acquireLease(t, registry, "atlas", "c1")
	releaseLease(t, registry, acquired.Lease)
	if _, err := registry.Release(acquired.Lease); !errors.Is(err, impl.ErrNoLease) {
		t.Fatalf("repeated Release = %v, want ErrNoLease", err)
	}
	unloadBundle(t, registry, "atlas")
	if _, err := registry.Unload("atlas"); !errors.Is(err, impl.ErrNotLoaded) {
		t.Fatalf("repeated Unload = %v, want ErrNotLoaded", err)
	}
	if _, err := registry.Unload("ghost"); !errors.Is(err, impl.ErrUnknownBundle) {
		t.Fatalf("Unload of an unknown bundle = %v, want ErrUnknownBundle", err)
	}
	if _, err := registry.Unload("audio"); !errors.Is(err, impl.ErrNotLoaded) {
		t.Fatalf("Unload of a declared but unloaded bundle = %v, want ErrNotLoaded", err)
	}
	loadBundle(t, registry, "audio")
	if _, err := registry.Pin("audio"); err != nil {
		t.Fatalf("Pin(audio): %v", err)
	}
	if _, err := registry.Unload("audio"); !errors.Is(err, impl.ErrPinned) {
		t.Fatalf("Unload of a pinned bundle = %v, want ErrPinned", err)
	}
	if _, err := registry.Unpin("audio"); err != nil {
		t.Fatalf("Unpin(audio): %v", err)
	}
	stats := registry.Stats()
	if stats.Rejected != 7 || stats.Releases != 1 || stats.Unloads != 1 {
		t.Fatalf("Stats() = %+v, want one release, one unload and seven rejections", stats)
	}
	if got := registry.Generation(); got != 9 {
		t.Fatalf("Generation() = %d, want 9", got)
	}
	if view, ok := registry.Resolve("audio"); !ok || view.Roots != 1 || view.Pinned {
		t.Fatalf("Resolve(audio) = %+v/%v, want the unpinned root kept", view, ok)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectLeasesAndPinsInWrongState(t *testing.T) {
	registry := newBundle(t)
	registerBundle(t, registry, "atlas", 2)
	registerBundle(t, registry, "audio", 1)
	loadBundle(t, registry, "atlas")
	if _, err := registry.Pin("atlas"); err != nil {
		t.Fatalf("Pin(atlas): %v", err)
	}
	if _, err := registry.Pin("atlas"); !errors.Is(err, impl.ErrAlreadyPinned) {
		t.Fatalf("repeated Pin = %v, want ErrAlreadyPinned", err)
	}
	if _, err := registry.Unpin("atlas"); err != nil {
		t.Fatalf("Unpin(atlas): %v", err)
	}
	if _, err := registry.Unpin("atlas"); !errors.Is(err, impl.ErrNotPinned) {
		t.Fatalf("repeated Unpin = %v, want ErrNotPinned", err)
	}
	if _, err := registry.Pin("ghost"); !errors.Is(err, impl.ErrUnknownBundle) {
		t.Fatalf("Pin of an unknown bundle = %v, want ErrUnknownBundle", err)
	}
	if _, err := registry.Unpin("ghost"); !errors.Is(err, impl.ErrUnknownBundle) {
		t.Fatalf("Unpin of an unknown bundle = %v, want ErrUnknownBundle", err)
	}
	if _, err := registry.Pin("audio"); !errors.Is(err, impl.ErrNotLoaded) {
		t.Fatalf("Pin of an unloaded bundle = %v, want ErrNotLoaded", err)
	}
	acquired := acquireLease(t, registry, "atlas", "c1")
	if _, err := registry.Acquire("atlas", "c1"); !errors.Is(err, impl.ErrDuplicateLease) {
		t.Fatalf("Acquire with a live lease = %v, want ErrDuplicateLease", err)
	}
	releaseLease(t, registry, acquired.Lease)
	again := acquireLease(t, registry, "atlas", "c1")
	if again.Lease != acquired.Lease {
		t.Fatalf("reacquired lease = %+v, want the same generation as %+v", again.Lease, acquired.Lease)
	}
	wantBundleStrings(t, "Leases(c1)", registry.Leases("c1"), []string{"atlas"})
	stats := registry.Stats()
	if stats.Rejected != 6 || stats.Acquires != 2 || stats.Releases != 1 {
		t.Fatalf("Stats() = %+v, want two acquisitions, one release and six rejections", stats)
	}
	if got := registry.Generation(); got != 8 {
		t.Fatalf("Generation() = %d, want 8", got)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBundleResidentAndLeaseCaps(t *testing.T) {
	cfg := impl.Config{
		MaxBundles:  3,
		MaxDeps:     1,
		MaxResident: 2,
		MaxLeases:   2,
		MaxScan:     8,
	}
	registry := impl.NewBundleRegistry(cfg)
	registerBundle(t, registry, "b0", 1)
	registerBundle(t, registry, "b1", 1)
	registerBundle(t, registry, "b2", 1)
	if err := registry.RegisterBundle(impl.BundleSpec{Bundle: "b3", Weight: 1}); !errors.Is(err, impl.ErrBundleLimit) {
		t.Fatalf("RegisterBundle past the bundle cap = %v, want ErrBundleLimit", err)
	}
	loadBundle(t, registry, "b0")
	loadBundle(t, registry, "b1")
	if _, err := registry.Load("b2"); !errors.Is(err, impl.ErrResidentLimit) {
		t.Fatalf("Load past the resident cap = %v, want ErrResidentLimit", err)
	}
	acquireLease(t, registry, "b0", "c0")
	acquireLease(t, registry, "b0", "c1")
	if _, err := registry.Acquire("b0", "c2"); !errors.Is(err, impl.ErrLeaseLimit) {
		t.Fatalf("Acquire past the lease cap = %v, want ErrLeaseLimit", err)
	}
	wider := cfg
	wider.MaxLeases = 3
	if err := registry.Configure(wider); err != nil {
		t.Fatalf("Configure(%+v): %v", wider, err)
	}
	acquireLease(t, registry, "b0", "c2")
	tight := cfg
	tight.MaxResident = 1
	if err := registry.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the resident count = %v, want ErrConfig", err)
	}
	tight = cfg
	tight.MaxBundles = 2
	if err := registry.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the bundle count = %v, want ErrConfig", err)
	}
	if got := registry.Summary(); got != (impl.Summary{Bundles: 3, Residents: 2, Leases: 3, Pinned: 0, Refs: 3, Revision: 8}) {
		t.Fatalf("Summary() = %+v, want three leases over two residents", got)
	}
	stats := registry.Stats()
	if stats.Rejected != 5 || stats.Revision != 8 {
		t.Fatalf("Stats() = %+v, want five rejections at revision 8", stats)
	}
	if got := registry.Config(); got != wider {
		t.Fatalf("Config() = %+v, want %+v", got, wider)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanBudgetOnBundleOperations(t *testing.T) {
	registry := impl.NewBundleRegistry(impl.Config{
		MaxBundles:  5,
		MaxDeps:     2,
		MaxResident: 4,
		MaxLeases:   8,
		MaxScan:     12,
	})
	for _, bundle := range []string{"p0", "p1", "p2", "p3", "p4"} {
		registerBundle(t, registry, bundle, 1)
	}
	for index, bundle := range []string{"p0", "p1", "p2", "p3"} {
		receipt := loadBundle(t, registry, bundle)
		if receipt.Residents != index+1 {
			t.Fatalf("Load(%s).Residents = %d, want %d", bundle, receipt.Residents, index+1)
		}
	}
	leases := make([]impl.Lease, 0, 8)
	for _, consumer := range []string{"c0", "c1", "c2", "c3"} {
		leases = append(leases, acquireLease(t, registry, "p0", consumer).Lease)
		leases = append(leases, acquireLease(t, registry, "p1", consumer).Lease)
	}
	for _, bundle := range []string{"p0", "p1", "p2", "p3"} {
		unloadBundle(t, registry, bundle)
	}
	for _, lease := range leases {
		releaseLease(t, registry, lease)
	}
	report := evictIdle(t, registry)
	if report.Residents != 0 {
		t.Fatalf("Evict().Residents = %d, want the unrooted bundles reclaimed", report.Residents)
	}
	if got := registry.Stats().Scanned; got < 1 || got > 12 {
		t.Fatalf("Stats().Scanned = %d, want between 1 and 12", got)
	}
	wantBundleStrings(t, "Residents()", registry.Residents(), nil)
	if got := registry.Summary(); got.Revision == 0 || got.Bundles != 5 || got.Residents != 0 || got.Leases != 0 {
		t.Fatalf("Summary() = %+v, want five declared but no resident bundles", got)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsRegistry(t *testing.T) {
	source := newBundle(t)
	registerBundle(t, source, "ui-kit", 4)
	registerBundle(t, source, "hud", 2, "ui-kit")
	registerBundle(t, source, "font", 1)
	loadBundle(t, source, "hud")
	acquireLease(t, source, "ui-kit", "hud")
	acquireLease(t, source, "hud", "ui")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewBundleRegistry(impl.Config{
		MaxBundles:  9,
		MaxDeps:     3,
		MaxResident: 8,
		MaxLeases:   10,
		MaxScan:     24,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testBundleConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != source.Generation() {
		t.Fatalf("Generation() after restore = %d, want %d", got, source.Generation())
	}
	wantBundleStrings(t, "Bundles() after restore", fresh.Bundles(), []string{"font", "hud", "ui-kit"})
	wantBundleStrings(t, "Residents() after restore", fresh.Residents(), []string{"hud", "ui-kit"})
	kit, ok := fresh.Resolve("ui-kit")
	if !ok || !kit.Resident || kit.Roots != 0 || kit.Refs != 2 || kit.Generation != 1 || kit.Weight != 4 {
		t.Fatalf("Resolve(ui-kit) after restore = %+v/%v, want one edge and one lease", kit, ok)
	}
	hud, ok := fresh.Resolve("hud")
	if !ok || !hud.Resident || hud.Roots != 1 || hud.Refs != 1 || hud.Generation != 1 || hud.Weight != 2 {
		t.Fatalf("Resolve(hud) after restore = %+v/%v, want one root and one lease", hud, ok)
	}
	if view, ok := fresh.Resolve("font"); ok || view.Bundle != "" {
		t.Fatalf("Resolve(font) after restore = %+v/%v, want it unloaded", view, ok)
	}
	wantBundleStrings(t, "Leases(hud) after restore", fresh.Leases("hud"), []string{"ui-kit"})
	wantBundleStrings(t, "Leases(ui) after restore", fresh.Leases("ui"), []string{"hud"})
	if got := fresh.Summary(); got != (impl.Summary{Bundles: 3, Residents: 2, Leases: 2, Pinned: 0, Refs: 3, Revision: 6}) {
		t.Fatalf("Summary() after restore = %+v, want three references over two residents", got)
	}
	added := acquireLease(t, fresh, "font", "tool")
	if added.Lease.Generation != 1 {
		t.Fatalf("Acquire(font) after restore captured generation %d, want 1", added.Lease.Generation)
	}
	unloaded := unloadBundle(t, fresh, "font")
	wantBundleStrings(t, "Unload(font) after restore", unloaded.Unloaded, []string{"font"})
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if got := fresh.Stats().Leases; got != 2 {
		t.Fatalf("Stats().Leases = %d, want two leases left", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayloads(t *testing.T) {
	registry := newBundle(t)
	registerBundle(t, registry, "atlas", 2)
	loadBundle(t, registry, "atlas")
	acquired := acquireLease(t, registry, "atlas", "c1")
	data, err := registry.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	before := registry.Generation()
	for i, payload := range [][]byte{nil, []byte("not-a-bundle-snapshot"), data[:len(data)/2]} {
		if err := registry.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := registry.Generation(); got != before {
			t.Fatalf("Generation() after rejected payload %d = %d, want %d", i, got, before)
		}
		if view, ok := registry.Resolve("atlas"); !ok || view.Roots != 1 || view.Refs != 1 || view.Generation != 1 {
			t.Fatalf("Resolve(atlas) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
		if lease, ok := registry.Lease("c1", "atlas"); !ok || lease != acquired.Lease {
			t.Fatalf("Lease(c1, atlas) after rejected payload %d = %+v/%v, want it unchanged", i, lease, ok)
		}
		if got := registry.Stats().Restores; got != 0 {
			t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
		}
	}
	if err := registry.Restore(data); err != nil {
		t.Fatalf("Restore of the self-produced payload: %v", err)
	}
	if got := registry.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if got := registry.Generation(); got != before {
		t.Fatalf("Generation() after the accepted restore = %d, want %d", got, before)
	}
	if view, ok := registry.Resolve("atlas"); !ok || view.Generation != 1 {
		t.Fatalf("Resolve(atlas) after restore = %+v/%v, want the same load generation", view, ok)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelAcquiresOnDistinctBundles(t *testing.T) {
	registry := impl.NewBundleRegistry(impl.Config{
		MaxBundles:  5,
		MaxDeps:     2,
		MaxResident: 4,
		MaxLeases:   8,
		MaxScan:     16,
	})
	for _, bundle := range []string{"atlas", "audio", "mesh", "shader"} {
		registerBundle(t, registry, bundle, 1)
		loadBundle(t, registry, bundle)
	}
	type job struct {
		bundle   string
		consumer string
	}
	jobs := []job{
		{"atlas", "c0"},
		{"atlas", "c1"},
		{"audio", "c2"},
		{"audio", "c3"},
		{"mesh", "c4"},
		{"mesh", "c5"},
		{"shader", "c6"},
		{"shader", "c7"},
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(jobs))
	for _, item := range jobs {
		wg.Add(1)
		go func(bundle, consumer string) {
			defer wg.Done()
			if _, err := registry.Acquire(bundle, consumer); err != nil {
				failures <- err
			}
		}(item.bundle, item.consumer)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Acquire: %v", err)
	}
	for _, bundle := range []string{"atlas", "audio", "mesh", "shader"} {
		if view, ok := registry.Resolve(bundle); !ok || view.Refs != 2 {
			t.Fatalf("Resolve(%s) = %+v/%v, want two leases", bundle, view, ok)
		}
	}
	wantBundleStrings(t, "Leases(c0)", registry.Leases("c0"), []string{"atlas"})
	wantBundleStrings(t, "Leases(c7)", registry.Leases("c7"), []string{"shader"})
	stats := registry.Stats()
	if stats.Acquires != 8 || stats.Rejected != 0 || stats.Leases != 8 || stats.Residents != 4 {
		t.Fatalf("Stats() = %+v, want eight leases over four residents", stats)
	}
	if got := registry.Summary(); got != (impl.Summary{Bundles: 4, Residents: 4, Leases: 8, Pinned: 0, Refs: 8, Revision: 16}) {
		t.Fatalf("Summary() = %+v, want eight references over four residents", got)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
