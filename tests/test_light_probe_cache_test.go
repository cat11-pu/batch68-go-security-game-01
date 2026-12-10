package task

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-light-probe-cache"
)

func testProbeConfig() impl.Config {
	return impl.Config{
		MaxGroups:       4,
		MaxProbes:       8,
		MaxObjects:      6,
		MaxCachedProbes: 6,
		MaxWeightProbes: 4,
		MaxScan:         16,
	}
}

func newProbes(t *testing.T) *impl.LightProbeCache {
	t.Helper()
	return impl.NewLightProbeCache(testProbeConfig())
}

func registerGroup(t *testing.T, cache *impl.LightProbeCache, group string) impl.GroupView {
	t.Helper()
	view, err := cache.RegisterGroup(group)
	if err != nil {
		t.Fatalf("RegisterGroup(%s): %v", group, err)
	}
	return view
}

func addProbe(t *testing.T, cache *impl.LightProbeCache, group, probe string, x, y, z, r, g, b int64) impl.ProbeView {
	t.Helper()
	view, err := cache.AddProbe(group, probe, x, y, z, r, g, b)
	if err != nil {
		t.Fatalf("AddProbe(%s, %s): %v", group, probe, err)
	}
	return view
}

func bindObject(t *testing.T, cache *impl.LightProbeCache, object, group string) impl.ObjectView {
	t.Helper()
	view, err := cache.BindObject(object, group)
	if err != nil {
		t.Fatalf("BindObject(%s, %s): %v", object, group, err)
	}
	return view
}

func bakeGroup(t *testing.T, cache *impl.LightProbeCache, group string, version uint64) impl.BakeReceipt {
	t.Helper()
	receipt, err := cache.Bake(group, version)
	if err != nil {
		t.Fatalf("Bake(%s, %d): %v", group, version, err)
	}
	checkProbeScan(t, receipt.Scanned, cache.Config().MaxScan)
	return receipt
}

func queryLight(t *testing.T, cache *impl.LightProbeCache, object string, x, y, z int64) impl.LightView {
	t.Helper()
	view, err := cache.Query(object, x, y, z)
	if err != nil {
		t.Fatalf("Query(%s, %d, %d, %d): %v", object, x, y, z, err)
	}
	checkProbeScan(t, view.Scanned, cache.Config().MaxScan)
	return view
}

func checkProbeScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantProbeStrings(t *testing.T, what string, got, want []string) {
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

func wantWeights(t *testing.T, what string, got, want []impl.ProbeWeight) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %+v, want %+v", what, got, want)
	}
}

func TestNewProbeCacheReportsEmptyState(t *testing.T) {
	cache := impl.NewLightProbeCache(testProbeConfig())
	if got := cache.Config(); got != testProbeConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testProbeConfig())
	}
	if got := cache.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := cache.GroupCount(); got != 0 {
		t.Fatalf("GroupCount() = %d, want 0", got)
	}
	if got := cache.Groups(); len(got) != 0 {
		t.Fatalf("Groups() = %v, want none", got)
	}
	if view, ok := cache.Group("room-a"); ok || view.Group != "" {
		t.Fatalf("Group(room-a) = %+v/%v, want an unknown group", view, ok)
	}
	if got := cache.ObjectCount(); got != 0 {
		t.Fatalf("ObjectCount() = %d, want 0", got)
	}
	if got := cache.Objects(); len(got) != 0 {
		t.Fatalf("Objects() = %v, want none", got)
	}
	if view, ok := cache.Object("lamp-1"); ok || view.Object != "" {
		t.Fatalf("Object(lamp-1) = %+v/%v, want an unknown object", view, ok)
	}
	if got := cache.CachedCount(); got != 0 {
		t.Fatalf("CachedCount() = %d, want 0", got)
	}
	if got := cache.Cached("room-a"); got != 0 {
		t.Fatalf("Cached(room-a) = %d, want 0", got)
	}
	if view, ok := cache.Probe("room-a", "p-1"); ok || view.Probe != "" {
		t.Fatalf("Probe(room-a, p-1) = %+v/%v, want an unknown probe", view, ok)
	}
	if got := cache.Probes("room-a"); len(got) != 0 {
		t.Fatalf("Probes(room-a) = %v, want none", got)
	}
	if got := cache.ProbeCount("room-a"); got != 0 {
		t.Fatalf("ProbeCount(room-a) = %d, want 0", got)
	}
	if got, ok := cache.Weights("lamp-1"); ok || len(got) != 0 {
		t.Fatalf("Weights(lamp-1) = %+v/%v, want none", got, ok)
	}
	if view, ok := cache.OpenBake(); ok || view.Group != "" {
		t.Fatalf("OpenBake() = %+v/%v, want no bake", view, ok)
	}
	if _, err := cache.Query("lamp-1", 1, 1, 1); !errors.Is(err, impl.ErrUnknownObject) {
		t.Fatalf("Query for an unknown object = %v, want ErrUnknownObject", err)
	}
	if got := cache.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := cache.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := cache.LastBake(); got != (impl.BakeReceipt{}) {
		t.Fatalf("LastBake() = %+v, want zero", got)
	}
	if got := cache.LastLight(); got.Object != "" || got.Group != "" || got.Scanned != 0 || len(got.WeightProbes) != 0 {
		t.Fatalf("LastLight() = %+v, want zero", got)
	}
	if got := cache.LastSweep(); got != (impl.SweepReport{}) {
		t.Fatalf("LastSweep() = %+v, want zero", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate() on an empty cache: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	cache := newProbes(t)
	registerGroup(t, cache, "room-a")
	addProbe(t, cache, "room-a", "p-1", 0, 0, 0, 10, 20, 30)
	bindObject(t, cache, "lamp-1", "room-a")
	bakeGroup(t, cache, "room-a", 1)
	queryLight(t, cache, "lamp-1", 0, 0, 0)
	noGroups := testProbeConfig()
	noGroups.MaxGroups = 0
	if err := cache.Configure(noGroups); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no group capacity = %v, want ErrConfig", err)
	}
	noProbes := testProbeConfig()
	noProbes.MaxProbes = 0
	if err := cache.Configure(noProbes); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no probe capacity = %v, want ErrConfig", err)
	}
	noObjects := testProbeConfig()
	noObjects.MaxObjects = 0
	if err := cache.Configure(noObjects); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no object capacity = %v, want ErrConfig", err)
	}
	noWeights := testProbeConfig()
	noWeights.MaxWeightProbes = 0
	if err := cache.Configure(noWeights); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no weight capacity = %v, want ErrConfig", err)
	}
	if err := cache.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	wide := impl.Config{MaxGroups: 6, MaxProbes: 10, MaxObjects: 8, MaxCachedProbes: 8, MaxWeightProbes: 4, MaxScan: 24}
	if err := cache.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := cache.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	addProbe(t, cache, "room-a", "p-2", 4, 0, 0, 100, 0, 0)
	bindObject(t, cache, "lamp-2", "room-a")
	stats := cache.Stats()
	if stats.Groups != 1 || stats.Probes != 2 || stats.Objects != 2 || stats.Bakes != 1 || stats.Queries != 1 || stats.Rejected != 5 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want two probes and five rejections", stats)
	}
	if got := cache.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterGroupsProbesAndObjects(t *testing.T) {
	cache := newProbes(t)
	group := registerGroup(t, cache, "room-a")
	if group != (impl.GroupView{Group: "room-a", Revision: 1}) {
		t.Fatalf("RegisterGroup(room-a) = %+v, want an unbaked group", group)
	}
	probe := addProbe(t, cache, "room-a", "p-1", 0, 0, 0, 10, 20, 30)
	if probe != (impl.ProbeView{Group: "room-a", Probe: "p-1", R: 10, G: 20, B: 30, Revision: 2}) {
		t.Fatalf("AddProbe(room-a, p-1) = %+v, want the first probe", probe)
	}
	addProbe(t, cache, "room-a", "p-2", 4, 0, 0, 100, 0, 0)
	object := bindObject(t, cache, "lamp-1", "room-a")
	if object != (impl.ObjectView{Object: "lamp-1", Group: "room-a", Revision: 4}) {
		t.Fatalf("BindObject(lamp-1, room-a) = %+v, want the bound object", object)
	}
	if view, ok := cache.Group("room-a"); !ok || view != (impl.GroupView{Group: "room-a", Probes: 2, Revision: 3}) {
		t.Fatalf("Group(room-a) = %+v/%v, want two unbaked probes", view, ok)
	}
	if view, ok := cache.Probe("room-a", "p-2"); !ok || view != (impl.ProbeView{Group: "room-a", Probe: "p-2", X: 4, R: 100, Revision: 3}) {
		t.Fatalf("Probe(room-a, p-2) = %+v/%v, want the second probe", view, ok)
	}
	if view, ok := cache.Object("lamp-1"); !ok || view != object {
		t.Fatalf("Object(lamp-1) = %+v/%v, want the bound object", view, ok)
	}
	wantProbeStrings(t, "Groups()", cache.Groups(), []string{"room-a"})
	wantProbeStrings(t, "Probes(room-a)", cache.Probes("room-a"), []string{"p-1", "p-2"})
	wantProbeStrings(t, "Objects()", cache.Objects(), []string{"lamp-1"})
	if got := cache.GroupCount(); got != 1 {
		t.Fatalf("GroupCount() = %d, want 1", got)
	}
	if got := cache.ProbeCount("room-a"); got != 2 {
		t.Fatalf("ProbeCount(room-a) = %d, want 2", got)
	}
	if got := cache.ObjectCount(); got != 1 {
		t.Fatalf("ObjectCount() = %d, want 1", got)
	}
	if _, err := cache.RegisterGroup("room-a"); !errors.Is(err, impl.ErrDuplicateGroup) {
		t.Fatalf("repeated RegisterGroup = %v, want ErrDuplicateGroup", err)
	}
	if _, err := cache.AddProbe("room-a", "p-1", 0, 0, 0, 0, 0, 0); !errors.Is(err, impl.ErrDuplicateProbe) {
		t.Fatalf("repeated AddProbe = %v, want ErrDuplicateProbe", err)
	}
	stats := cache.Stats()
	if stats.Groups != 1 || stats.Probes != 2 || stats.Objects != 1 || stats.Rejected != 2 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want four accepted writes and two rejections", stats)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBakeAndQueryInterpolatesAndCaches(t *testing.T) {
	cache := newProbes(t)
	registerGroup(t, cache, "room-a")
	addProbe(t, cache, "room-a", "p-1", 0, 0, 0, 10, 20, 30)
	addProbe(t, cache, "room-a", "p-2", 4, 0, 0, 100, 0, 0)
	bindObject(t, cache, "lamp-1", "room-a")
	receipt := bakeGroup(t, cache, "room-a", 1)
	receipt.Scanned = 0
	if receipt != (impl.BakeReceipt{Group: "room-a", Version: 1, FromVersion: 0, Probes: 2, Scanned: 0, Revision: 5}) {
		t.Fatalf("Bake(room-a, 1) = %+v, want the first bake at revision 5", receipt)
	}
	if view, ok := cache.Group("room-a"); !ok || view != (impl.GroupView{Group: "room-a", Version: 1, Baked: true, Probes: 2, Revision: 5}) {
		t.Fatalf("Group(room-a) = %+v/%v, want the baked group", view, ok)
	}
	view := queryLight(t, cache, "lamp-1", 0, 0, 0)
	view.Scanned = 0
	if !reflect.DeepEqual(view, impl.LightView{
		Object: "lamp-1", Group: "room-a", Version: 1, R: 24, G: 16, B: 25,
		WeightProbes: []impl.ProbeWeight{{Probe: "p-1", Weight: 1024}, {Probe: "p-2", Weight: 204}},
		Revision:     5,
	}) {
		t.Fatalf("Query(lamp-1) = %+v, want the weighted interpolation", view)
	}
	if got := cache.LastLight(); got.Object != "lamp-1" || got.Scanned != 2 {
		t.Fatalf("LastLight() = %+v, want the miss with two probes", got)
	}
	again := queryLight(t, cache, "lamp-1", 0, 0, 0)
	if !again.Cached || again.Scanned != 1 || again.Version != 1 || again.R != 24 || again.G != 16 || again.B != 25 {
		t.Fatalf("second Query(lamp-1) = %+v, want the cached result", again)
	}
	if got, ok := cache.Weights("lamp-1"); !ok {
		t.Fatalf("Weights(lamp-1) = %+v/%v, want the cached weights", got, ok)
	} else {
		wantWeights(t, "Weights(lamp-1)", got, []impl.ProbeWeight{{Probe: "p-1", Weight: 1024}, {Probe: "p-2", Weight: 204}})
	}
	if got := cache.CachedCount(); got != 1 {
		t.Fatalf("CachedCount() = %d, want 1", got)
	}
	if got := cache.Cached("room-a"); got != 1 {
		t.Fatalf("Cached(room-a) = %d, want 1", got)
	}
	stats := cache.Stats()
	if stats.Bakes != 1 || stats.Queries != 2 || stats.Hits != 1 || stats.Misses != 1 || stats.CachedCount != 1 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want one miss and one hit", stats)
	}
	if got := cache.Summary(); got != (impl.Summary{Groups: 1, Probes: 2, Objects: 1, Cached: 1, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want one cached result", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSingleProbeQueryTracksPosition(t *testing.T) {
	cache := newProbes(t)
	registerGroup(t, cache, "room-b")
	addProbe(t, cache, "room-b", "q-1", 1, 1, 1, 7, 8, 9)
	bindObject(t, cache, "lamp-2", "room-b")
	receipt := bakeGroup(t, cache, "room-b", 1)
	receipt.Scanned = 0
	if receipt != (impl.BakeReceipt{Group: "room-b", Version: 1, FromVersion: 0, Probes: 1, Revision: 4}) {
		t.Fatalf("Bake(room-b, 1) = %+v, want one probe", receipt)
	}
	first := queryLight(t, cache, "lamp-2", 1, 1, 1)
	first.Scanned = 0
	if !reflect.DeepEqual(first, impl.LightView{
		Object: "lamp-2", Group: "room-b", Version: 1, X: 1, Y: 1, Z: 1, R: 7, G: 8, B: 9,
		WeightProbes: []impl.ProbeWeight{{Probe: "q-1", Weight: 1024}},
		Revision:     4,
	}) {
		t.Fatalf("Query(lamp-2) = %+v, want the single probe colour", first)
	}
	second := queryLight(t, cache, "lamp-2", 3, 1, 1)
	if second.Cached || second.X != 3 || second.R != 7 || second.G != 8 || second.B != 9 || second.Scanned != 1 {
		t.Fatalf("Query(lamp-2) at a new position = %+v, want a fresh miss at the new position", second)
	}
	if got, ok := cache.Weights("lamp-2"); !ok {
		t.Fatalf("Weights(lamp-2) = %+v/%v, want the last weights", got, ok)
	} else {
		wantWeights(t, "Weights(lamp-2)", got, []impl.ProbeWeight{{Probe: "q-1", Weight: 341}})
	}
	if got := cache.CachedCount(); got != 2 {
		t.Fatalf("CachedCount() = %d, want two positions", got)
	}
	stats := cache.Stats()
	if stats.Queries != 2 || stats.Hits != 0 || stats.Misses != 2 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want two misses", stats)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTwoPhaseBakeCommitsAndAborts(t *testing.T) {
	cache := newProbes(t)
	registerGroup(t, cache, "room-a")
	addProbe(t, cache, "room-a", "p-1", 0, 0, 0, 10, 20, 30)
	bindObject(t, cache, "lamp-1", "room-a")
	view, err := cache.BeginBake("room-a", 1)
	if err != nil {
		t.Fatalf("BeginBake(room-a, 1): %v", err)
	}
	checkProbeScan(t, view.Scanned, cache.Config().MaxScan)
	view.Scanned = 0
	if view != (impl.BakeView{Group: "room-a", Version: 1, FromVersion: 0, Probes: 1, Revision: 4}) {
		t.Fatalf("BeginBake(room-a, 1) = %+v, want the captured bake", view)
	}
	if got, ok := cache.OpenBake(); !ok || got != view {
		t.Fatalf("OpenBake() = %+v/%v, want the open bake", got, ok)
	}
	report, err := cache.CommitBake("room-a")
	if err != nil {
		t.Fatalf("CommitBake(room-a): %v", err)
	}
	checkProbeScan(t, report.Scanned, cache.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.BakeReport{Group: "room-a", Version: 1, FromVersion: 0, Committed: true, Revision: 5}) {
		t.Fatalf("CommitBake(room-a) = %+v, want the bake committed", report)
	}
	if got, ok := cache.OpenBake(); ok || got.Group != "" {
		t.Fatalf("OpenBake() after commit = %+v/%v, want no bake", got, ok)
	}
	second, err := cache.BeginBake("room-a", 2)
	if err != nil {
		t.Fatalf("BeginBake(room-a, 2): %v", err)
	}
	second.Scanned = 0
	if second != (impl.BakeView{Group: "room-a", Version: 2, FromVersion: 1, Probes: 1, Revision: 6}) {
		t.Fatalf("BeginBake(room-a, 2) = %+v, want the second bake", second)
	}
	aborted, err := cache.AbortBake("room-a")
	if err != nil {
		t.Fatalf("AbortBake(room-a): %v", err)
	}
	if aborted.Scanned < 1 || aborted.Scanned > cache.Config().MaxScan {
		t.Fatalf("AbortBake inspected %d entries, want within the budget", aborted.Scanned)
	}
	aborted.Scanned = 0
	if aborted != (impl.BakeReport{Group: "room-a", Version: 2, FromVersion: 1, Aborted: true, Revision: 7}) {
		t.Fatalf("AbortBake(room-a) = %+v, want the bake aborted", aborted)
	}
	if view, ok := cache.Group("room-a"); !ok || view.Version != 1 || !view.Baked {
		t.Fatalf("Group(room-a) = %+v/%v, want the previous bake kept", view, ok)
	}
	stats := cache.Stats()
	if stats.Begins != 2 || stats.Commits != 1 || stats.Aborts != 1 || stats.Bakes != 1 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want one committed and one aborted bake", stats)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSweepDropsEntriesOfUnbakedGroup(t *testing.T) {
	cache := newProbes(t)
	registerGroup(t, cache, "room-a")
	addProbe(t, cache, "room-a", "p-1", 0, 0, 0, 10, 20, 30)
	bindObject(t, cache, "lamp-1", "room-a")
	bakeGroup(t, cache, "room-a", 1)
	queryLight(t, cache, "lamp-1", 0, 0, 0)
	if got := cache.CachedCount(); got != 1 {
		t.Fatalf("CachedCount() = %d, want 1", got)
	}
	addProbe(t, cache, "room-a", "p-2", 4, 0, 0, 100, 0, 0)
	if _, err := cache.Query("lamp-1", 0, 0, 0); !errors.Is(err, impl.ErrNotBaked) {
		t.Fatalf("Query of an unbaked group = %v, want ErrNotBaked", err)
	}
	report, err := cache.Sweep()
	if err != nil {
		t.Fatalf("Sweep(): %v", err)
	}
	checkProbeScan(t, report.Scanned, cache.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.SweepReport{Before: 1, After: 0, Dropped: 1, Revision: 6}) {
		t.Fatalf("Sweep() = %+v, want the stale entry dropped", report)
	}
	lastSweep := cache.LastSweep()
	lastSweep.Scanned = 0
	if lastSweep != report {
		t.Fatalf("LastSweep() = %+v, want %+v", lastSweep, report)
	}
	if got := cache.CachedCount(); got != 0 {
		t.Fatalf("CachedCount() = %d, want 0", got)
	}
	stats := cache.Stats()
	if stats.Sweeps != 1 || stats.Rejected != 1 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want one sweep and one rejection", stats)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedGroupsProbesAndObjects(t *testing.T) {
	cache := newProbes(t)
	if _, err := cache.RegisterGroup(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterGroup with an empty group = %v, want ErrArgument", err)
	}
	registerGroup(t, cache, "room-a")
	if _, err := cache.RegisterGroup("room-a"); !errors.Is(err, impl.ErrDuplicateGroup) {
		t.Fatalf("repeated RegisterGroup = %v, want ErrDuplicateGroup", err)
	}
	if _, err := cache.AddProbe("", "p-1", 0, 0, 0, 0, 0, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddProbe with an empty group = %v, want ErrArgument", err)
	}
	if _, err := cache.AddProbe("ghost", "p-1", 0, 0, 0, 0, 0, 0); !errors.Is(err, impl.ErrUnknownGroup) {
		t.Fatalf("AddProbe into an unknown group = %v, want ErrUnknownGroup", err)
	}
	addProbe(t, cache, "room-a", "p-1", 0, 0, 0, 10, 20, 30)
	if _, err := cache.AddProbe("room-a", "p-1", 1, 1, 1, 0, 0, 0); !errors.Is(err, impl.ErrDuplicateProbe) {
		t.Fatalf("repeated AddProbe = %v, want ErrDuplicateProbe", err)
	}
	if _, err := cache.BindObject("", "room-a"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BindObject with an empty object = %v, want ErrArgument", err)
	}
	if _, err := cache.BindObject("lamp-1", "ghost"); !errors.Is(err, impl.ErrUnknownGroup) {
		t.Fatalf("BindObject to an unknown group = %v, want ErrUnknownGroup", err)
	}
	bindObject(t, cache, "lamp-1", "room-a")
	if _, err := cache.BindObject("lamp-1", "room-a"); !errors.Is(err, impl.ErrDuplicateObject) {
		t.Fatalf("repeated BindObject = %v, want ErrDuplicateObject", err)
	}
	stats := cache.Stats()
	if stats.Groups != 1 || stats.Probes != 1 || stats.Objects != 1 || stats.Rejected != 8 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three accepted writes and eight rejections", stats)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedBakes(t *testing.T) {
	cache := newProbes(t)
	registerGroup(t, cache, "room-a")
	addProbe(t, cache, "room-a", "p-1", 0, 0, 0, 10, 20, 30)
	if _, err := cache.Bake("", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Bake with an empty group = %v, want ErrArgument", err)
	}
	if _, err := cache.Bake("ghost", 1); !errors.Is(err, impl.ErrUnknownGroup) {
		t.Fatalf("Bake of an unknown group = %v, want ErrUnknownGroup", err)
	}
	if _, err := cache.Bake("room-a", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Bake at version zero = %v, want ErrArgument", err)
	}
	bakeGroup(t, cache, "room-a", 1)
	if _, err := cache.Bake("room-a", 1); !errors.Is(err, impl.ErrVersion) {
		t.Fatalf("repeated Bake version = %v, want ErrVersion", err)
	}
	bakeGroup(t, cache, "room-a", 2)
	if _, err := cache.BeginBake("", 2); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginBake with an empty group = %v, want ErrArgument", err)
	}
	if _, err := cache.BeginBake("ghost", 2); !errors.Is(err, impl.ErrUnknownGroup) {
		t.Fatalf("BeginBake of an unknown group = %v, want ErrUnknownGroup", err)
	}
	if _, err := cache.BeginBake("room-a", 2); !errors.Is(err, impl.ErrVersion) {
		t.Fatalf("BeginBake with the current version = %v, want ErrVersion", err)
	}
	if _, err := cache.BeginBake("room-a", 3); err != nil {
		t.Fatalf("BeginBake(room-a, 3): %v", err)
	}
	if _, err := cache.BeginBake("room-a", 4); !errors.Is(err, impl.ErrBakeBusy) {
		t.Fatalf("second BeginBake while one is open = %v, want ErrBakeBusy", err)
	}
	if _, err := cache.AbortBake("room-a"); err != nil {
		t.Fatalf("AbortBake(room-a): %v", err)
	}
	if _, err := cache.AbortBake("room-a"); !errors.Is(err, impl.ErrNoBake) {
		t.Fatalf("repeated AbortBake = %v, want ErrNoBake", err)
	}
	if _, err := cache.CommitBake(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CommitBake with an empty group = %v, want ErrArgument", err)
	}
	stats := cache.Stats()
	if stats.Bakes != 2 || stats.Begins != 1 || stats.Aborts != 1 || stats.Rejected != 10 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want two bakes and ten rejections", stats)
	}
	if view, ok := cache.Group("room-a"); !ok || view.Version != 2 || !view.Baked {
		t.Fatalf("Group(room-a) = %+v/%v, want the second bake kept", view, ok)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedQueriesAndWeights(t *testing.T) {
	cache := newProbes(t)
	registerGroup(t, cache, "room-a")
	addProbe(t, cache, "room-a", "p-1", 0, 0, 0, 10, 20, 30)
	bindObject(t, cache, "lamp-1", "room-a")
	if _, err := cache.Query("lamp-1", 0, 0, 0); !errors.Is(err, impl.ErrNotBaked) {
		t.Fatalf("Query before bake = %v, want ErrNotBaked", err)
	}
	if got, ok := cache.Weights("lamp-1"); ok || len(got) != 0 {
		t.Fatalf("Weights before query = %+v/%v, want none", got, ok)
	}
	bakeGroup(t, cache, "room-a", 1)
	if _, err := cache.Query("", 0, 0, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Query with an empty object = %v, want ErrArgument", err)
	}
	if _, err := cache.Query("ghost", 0, 0, 0); !errors.Is(err, impl.ErrUnknownObject) {
		t.Fatalf("Query for an unknown object = %v, want ErrUnknownObject", err)
	}
	addProbe(t, cache, "room-a", "p-2", 4, 0, 0, 100, 0, 0)
	if _, err := cache.Query("lamp-1", 0, 0, 0); !errors.Is(err, impl.ErrNotBaked) {
		t.Fatalf("Query after a probe was added = %v, want ErrNotBaked", err)
	}
	stats := cache.Stats()
	if stats.Queries != 0 || stats.Rejected != 4 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want four rejected queries", stats)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestGroupProbeAndObjectQuotas(t *testing.T) {
	cfg := impl.Config{MaxGroups: 2, MaxProbes: 2, MaxObjects: 2, MaxCachedProbes: 2, MaxWeightProbes: 2, MaxScan: 8}
	cache := impl.NewLightProbeCache(cfg)
	registerGroup(t, cache, "room-a")
	registerGroup(t, cache, "room-b")
	if _, err := cache.RegisterGroup("room-c"); !errors.Is(err, impl.ErrGroupLimit) {
		t.Fatalf("RegisterGroup past the group capacity = %v, want ErrGroupLimit", err)
	}
	addProbe(t, cache, "room-a", "p-1", 0, 0, 0, 10, 20, 30)
	addProbe(t, cache, "room-a", "p-2", 4, 0, 0, 100, 0, 0)
	if _, err := cache.AddProbe("room-a", "p-3", 8, 0, 0, 0, 0, 0); !errors.Is(err, impl.ErrProbeLimit) {
		t.Fatalf("AddProbe past the probe capacity = %v, want ErrProbeLimit", err)
	}
	bindObject(t, cache, "lamp-1", "room-a")
	bindObject(t, cache, "lamp-2", "room-a")
	if _, err := cache.BindObject("lamp-3", "room-a"); !errors.Is(err, impl.ErrObjectLimit) {
		t.Fatalf("BindObject past the object capacity = %v, want ErrObjectLimit", err)
	}
	bakeGroup(t, cache, "room-a", 1)
	queryLight(t, cache, "lamp-1", 0, 0, 0)
	queryLight(t, cache, "lamp-1", 9, 9, 9)
	queryLight(t, cache, "lamp-2", 0, 0, 0)
	if got := cache.CachedCount(); got != 2 {
		t.Fatalf("CachedCount() = %d, want the cache budget respected", got)
	}
	stats := cache.Stats()
	if stats.Rejected != 3 || stats.Groups != 2 || stats.Probes != 2 || stats.Objects != 2 || stats.CachedCount != 2 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want three rejections over seven accepted writes", stats)
	}
	if got := cache.Summary(); got != (impl.Summary{Groups: 2, Probes: 2, Objects: 2, Cached: 2, Revision: 7}) {
		t.Fatalf("Summary() = %+v, want two cached entries", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestQueryScanAndWeightBudget(t *testing.T) {
	cfg := impl.Config{MaxGroups: 4, MaxProbes: 4, MaxObjects: 4, MaxCachedProbes: 4, MaxWeightProbes: 2, MaxScan: 4}
	cache := impl.NewLightProbeCache(cfg)
	registerGroup(t, cache, "room-a")
	addProbe(t, cache, "room-a", "p-1", 0, 0, 0, 10, 0, 0)
	addProbe(t, cache, "room-a", "p-2", 2, 0, 0, 20, 0, 0)
	addProbe(t, cache, "room-a", "p-3", 4, 0, 0, 30, 0, 0)
	addProbe(t, cache, "room-a", "p-4", 6, 0, 0, 40, 0, 0)
	bindObject(t, cache, "lamp-1", "room-a")
	receipt := bakeGroup(t, cache, "room-a", 1)
	if receipt.Scanned != 4 {
		t.Fatalf("Bake inspected %d probes, want 4", receipt.Scanned)
	}
	view := queryLight(t, cache, "lamp-1", 0, 0, 0)
	if view.Scanned != 4 || len(view.WeightProbes) > cfg.MaxWeightProbes || len(view.WeightProbes) != 2 {
		t.Fatalf("Query = %+v, want four probes compared and two weighed", view)
	}
	hit := queryLight(t, cache, "lamp-1", 0, 0, 0)
	if !hit.Cached || hit.Scanned != 1 {
		t.Fatalf("cached Query = %+v, want one entry inspected", hit)
	}
	begin, err := cache.BeginBake("room-a", 2)
	if err != nil {
		t.Fatalf("BeginBake(room-a, 2): %v", err)
	}
	checkProbeScan(t, begin.Scanned, cfg.MaxScan)
	if _, err := cache.CommitBake("room-a"); err != nil {
		t.Fatalf("CommitBake(room-a): %v", err)
	}
	sweep, err := cache.Sweep()
	if err != nil {
		t.Fatalf("Sweep(): %v", err)
	}
	if sweep.Scanned < 0 || sweep.Scanned > cfg.MaxScan {
		t.Fatalf("Sweep inspected %d entries, want within %d", sweep.Scanned, cfg.MaxScan)
	}
	if got := cache.Stats().Scanned; got != sweep.Scanned {
		t.Fatalf("Stats().Scanned = %d, want the last sweep's %d", got, sweep.Scanned)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	source := newProbes(t)
	registerGroup(t, source, "room-a")
	addProbe(t, source, "room-a", "p-1", 0, 0, 0, 10, 20, 30)
	addProbe(t, source, "room-a", "p-2", 4, 0, 0, 100, 0, 0)
	bindObject(t, source, "lamp-1", "room-a")
	bakeGroup(t, source, "room-a", 1)
	queryLight(t, source, "lamp-1", 0, 0, 0)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewLightProbeCache(impl.Config{MaxGroups: 6, MaxProbes: 10, MaxObjects: 8, MaxCachedProbes: 8, MaxWeightProbes: 6, MaxScan: 24})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testProbeConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 5 {
		t.Fatalf("Generation() after restore = %d, want 5", got)
	}
	if view, ok := fresh.Group("room-a"); !ok || view != (impl.GroupView{Group: "room-a", Version: 1, Baked: true, Probes: 2, Cached: 1, Revision: 5}) {
		t.Fatalf("Group(room-a) after restore = %+v/%v, want the baked group", view, ok)
	}
	if view, ok := fresh.Object("lamp-1"); !ok || view != (impl.ObjectView{Object: "lamp-1", Group: "room-a", Revision: 4}) {
		t.Fatalf("Object(lamp-1) after restore = %+v/%v, want the bound object", view, ok)
	}
	if got, ok := fresh.Weights("lamp-1"); !ok {
		t.Fatalf("Weights(lamp-1) after restore = %+v/%v, want the weights", got, ok)
	} else {
		wantWeights(t, "Weights(lamp-1) after restore", got, []impl.ProbeWeight{{Probe: "p-1", Weight: 1024}, {Probe: "p-2", Weight: 204}})
	}
	if got := fresh.CachedCount(); got != 1 {
		t.Fatalf("CachedCount() after restore = %d, want 1", got)
	}
	view := queryLight(t, fresh, "lamp-1", 0, 0, 0)
	if !view.Cached || view.Version != 1 || view.R != 24 || view.G != 16 || view.B != 25 {
		t.Fatalf("Query after restore = %+v, want the cached snapshot result", view)
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Groups != 1 || stats.Probes != 2 || stats.Objects != 1 || stats.Bakes != 1 || stats.Revision != 5 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRejectsMalformedPayloads(t *testing.T) {
	source := newProbes(t)
	registerGroup(t, source, "room-a")
	addProbe(t, source, "room-a", "p-1", 0, 0, 0, 10, 20, 30)
	bindObject(t, source, "lamp-1", "room-a")
	bakeGroup(t, source, "room-a", 1)
	queryLight(t, source, "lamp-1", 0, 0, 0)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := impl.NewLightProbeCache(testProbeConfig())
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-probe-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := fresh.Group("room-a"); !ok || view.Version != 1 || !view.Baked || view.Probes != 1 {
			t.Fatalf("Group(room-a) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
		if got := fresh.CachedCount(); got != 1 {
			t.Fatalf("CachedCount() after rejected payload %d = %d, want 1", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := fresh.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 4", got)
	}
	addProbe(t, fresh, "room-a", "p-2", 4, 0, 0, 100, 0, 0)
	if view, ok := fresh.Group("room-a"); !ok || view.Baked {
		t.Fatalf("Group(room-a) after one more probe = %+v/%v, want it unbaked", view, ok)
	}
	if got := fresh.Generation(); got != 5 {
		t.Fatalf("Generation() after one more probe = %d, want 5", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelRegistrationsOnDistinctKeys(t *testing.T) {
	cache := newProbes(t)
	const workers = 4
	var wg sync.WaitGroup
	failures := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			if _, err := cache.RegisterGroup(fmt.Sprintf("room-%d", index)); err != nil {
				failures <- err
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("RegisterGroup: %v", err)
	}
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			if _, err := cache.AddProbe(fmt.Sprintf("room-%d", index), "p-1", int64(index*10), 0, 0, 10, 20, 30); err != nil {
				failures <- err
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			if _, err := cache.BindObject(fmt.Sprintf("lamp-%d", index), fmt.Sprintf("room-%d", index)); err != nil {
				failures <- err
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel write: %v", err)
	}
	if got := cache.GroupCount(); got != workers {
		t.Fatalf("GroupCount() = %d, want %d", got, workers)
	}
	if got := cache.ObjectCount(); got != workers {
		t.Fatalf("ObjectCount() = %d, want %d", got, workers)
	}
	wantProbeStrings(t, "Groups()", cache.Groups(), []string{"room-0", "room-1", "room-2", "room-3"})
	wantProbeStrings(t, "Objects()", cache.Objects(), []string{"lamp-0", "lamp-1", "lamp-2", "lamp-3"})
	for i := 0; i < workers; i++ {
		if got := cache.ProbeCount(fmt.Sprintf("room-%d", i)); got != 1 {
			t.Fatalf("ProbeCount(room-%d) = %d, want 1", i, got)
		}
	}
	stats := cache.Stats()
	if stats.Groups != workers || stats.Probes != workers || stats.Objects != workers || stats.Rejected != 0 || stats.Revision != workers*3 {
		t.Fatalf("Stats() = %+v, want four parallel registrations at each stage", stats)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
