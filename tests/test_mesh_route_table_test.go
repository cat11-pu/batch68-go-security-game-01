package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-mesh-route-table"
)

func testRouteConfig() impl.Config {
	return impl.Config{
		MaxSubsets: 6,
		MaxRoutes:  8,
		MaxPlans:   4,
		MaxBatch:   2,
		MaxScan:    32,
	}
}

func newTable(t *testing.T) *impl.MeshRouteTable {
	t.Helper()
	return impl.NewMeshRouteTable(testRouteConfig())
}

func mustAddSubset(t *testing.T, table *impl.MeshRouteTable, subset string) impl.SubsetView {
	t.Helper()
	view, err := table.AddSubset(subset)
	if err != nil {
		t.Fatalf("AddSubset(%s): %v", subset, err)
	}
	return view
}

func mustBind(t *testing.T, table *impl.MeshRouteTable, host, subset string, weight int) impl.RouteReport {
	t.Helper()
	report, err := table.BindRoute(host, subset, weight, table.Generation())
	if err != nil {
		t.Fatalf("BindRoute(%s, %s, %d): %v", host, subset, weight, err)
	}
	checkScanned(t, report.Scanned, table.Config().MaxScan)
	return report
}

func mustMatch(t *testing.T, table *impl.MeshRouteTable, host string, slot uint64) impl.MatchView {
	t.Helper()
	view, err := table.Match(host, slot)
	if err != nil {
		t.Fatalf("Match(%s, %d): %v", host, slot, err)
	}
	return view
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantStrings(t *testing.T, what string, got, want []string) {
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

func TestNewTableReportsEmptyState(t *testing.T) {
	table := impl.NewMeshRouteTable(testRouteConfig())
	if got := table.Config(); got != testRouteConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testRouteConfig())
	}
	if got := table.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := table.SubsetCount(); got != 0 {
		t.Fatalf("SubsetCount() = %d, want 0", got)
	}
	if got := table.Subsets(); len(got) != 0 {
		t.Fatalf("Subsets() = %v, want none", got)
	}
	if got := table.RouteCount(); got != 0 {
		t.Fatalf("RouteCount() = %d, want 0", got)
	}
	if got := table.Routes(); len(got) != 0 {
		t.Fatalf("Routes() = %v, want none", got)
	}
	if got := table.Hosts(); len(got) != 0 {
		t.Fatalf("Hosts() = %v, want none", got)
	}
	if got := table.Dangling(); len(got) != 0 {
		t.Fatalf("Dangling() = %v, want none", got)
	}
	if got := table.Splits("api"); len(got) != 0 {
		t.Fatalf("Splits(api) = %v, want none", got)
	}
	if view, ok := table.Subset("v1"); ok || view.Subset != "" {
		t.Fatalf("Subset(v1) = %+v/%v, want an unknown subset", view, ok)
	}
	if view, ok := table.Route("api", "v1"); ok || view.Host != "" {
		t.Fatalf("Route(api, v1) = %+v/%v, want an unknown route", view, ok)
	}
	if got := table.PlanCount(); got != 0 {
		t.Fatalf("PlanCount() = %d, want 0", got)
	}
	if got := table.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := table.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := table.LastMatch(); got != (impl.MatchView{}) {
		t.Fatalf("LastMatch() = %+v, want zero", got)
	}
	if got := table.LastRoute(); got != (impl.RouteReport{}) {
		t.Fatalf("LastRoute() = %+v, want zero", got)
	}
	if got := table.LastCompact(); got != (impl.CompactReport{}) {
		t.Fatalf("LastCompact() = %+v, want zero", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate() on an empty table: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	table := newTable(t)
	mustAddSubset(t, table, "v1")
	rejections := 0
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MaxSubsets = 0 },
		func(c *impl.Config) { c.MaxRoutes = 0 },
		func(c *impl.Config) { c.MaxPlans = 0 },
		func(c *impl.Config) { c.MaxBatch = 0 },
		func(c *impl.Config) { c.MaxScan = -1 },
	} {
		bad := testRouteConfig()
		patch(&bad)
		if err := table.Configure(bad); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", bad, err)
		}
		rejections++
	}
	if got := table.Config(); got != testRouteConfig() {
		t.Fatalf("Config() after rejected bounds = %+v, want the original", got)
	}
	if got := table.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want rejected bounds to leave it at 1", got)
	}
	if got := table.Stats().Rejected; got != int64(rejections) {
		t.Fatalf("Stats().Rejected = %d, want %d", got, rejections)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureAcceptsWiderBounds(t *testing.T) {
	table := newTable(t)
	wide := impl.Config{
		MaxSubsets: 12,
		MaxRoutes:  16,
		MaxPlans:   8,
		MaxBatch:   4,
		MaxScan:    64,
	}
	if err := table.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := table.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if got := table.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want a wider bound set to leave the revision at 0", got)
	}
	first := mustAddSubset(t, table, "v1")
	if first != (impl.SubsetView{Subset: "v1", Revision: 1}) {
		t.Fatalf("AddSubset(v1) = %+v, want an empty subset at revision 1", first)
	}
	mustAddSubset(t, table, "v2")
	mustBind(t, table, "api", "v1", 80)
	mustBind(t, table, "api", "v2", 20)
	view := mustMatch(t, table, "api", 80)
	if view != (impl.MatchView{Host: "api", Subset: "v2", Slot: 80, Total: 100, Generation: 4}) {
		t.Fatalf("Match(api, 80) = %+v, want the twenty percent subset at revision 4", view)
	}
	if got := table.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAddSubsetAndBindRoutes(t *testing.T) {
	table := newTable(t)
	mustAddSubset(t, table, "v1")
	mustAddSubset(t, table, "v2")
	if view, ok := table.Subset("v1"); !ok || view != (impl.SubsetView{Subset: "v1", Revision: 1}) {
		t.Fatalf("Subset(v1) = %+v/%v, want the declared subset", view, ok)
	}
	mustBind(t, table, "api", "v1", 70)
	mustBind(t, table, "api", "v2", 30)
	mustBind(t, table, "web", "v1", 100)
	if got := table.RouteCount(); got != 3 {
		t.Fatalf("RouteCount() = %d, want 3", got)
	}
	wantStrings(t, "Hosts()", table.Hosts(), []string{"api", "web"})
	wantStrings(t, "Subsets()", table.Subsets(), []string{"v1", "v2"})
	hostRoutes := table.HostRoutes("api")
	if len(hostRoutes) != 2 || hostRoutes[0] != (impl.RouteView{Host: "api", Subset: "v1", Weight: 70, Live: true, Revision: 3}) ||
		hostRoutes[1] != (impl.RouteView{Host: "api", Subset: "v2", Weight: 30, Live: true, Revision: 4}) {
		t.Fatalf("HostRoutes(api) = %+v, want the two bindings in subset order", hostRoutes)
	}
	if view, ok := table.Route("api", "v1"); !ok || view.Weight != 70 || !view.Live {
		t.Fatalf("Route(api, v1) = %+v/%v, want a live binding", view, ok)
	}
	if _, ok := table.Route("api", "v3"); ok {
		t.Fatalf("Route(api, v3) reported a binding that was never made")
	}
	if view, ok := table.Subset("v1"); !ok || view.Routes != 2 {
		t.Fatalf("Subset(v1) = %+v/%v, want two routes pointing at it", view, ok)
	}
	if got := table.Summary(); got != (impl.Summary{Subsets: 2, Routes: 3, Hosts: 2, Generation: 5}) {
		t.Fatalf("Summary() = %+v, want two subsets and three routes", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestMatchSplitsTrafficByWeight(t *testing.T) {
	table := newTable(t)
	mustAddSubset(t, table, "v1")
	mustAddSubset(t, table, "v2")
	mustBind(t, table, "api", "v1", 80)
	mustBind(t, table, "api", "v2", 20)
	for _, slot := range []uint64{0, 79, 80, 99, 100} {
		view := mustMatch(t, table, "api", slot)
		want := "v1"
		if slot == 80 || slot == 99 {
			want = "v2"
		}
		if view.Subset != want || view.Total != 100 || view.Slot != slot {
			t.Fatalf("Match(api, %d) = %+v, want %s", slot, view, want)
		}
	}
	splits := table.Splits("api")
	want := []impl.SplitView{
		{Subset: "v1", Weight: 80, Percent: 80},
		{Subset: "v2", Weight: 20, Percent: 20},
	}
	if !slices.Equal(splits, want) {
		t.Fatalf("Splits(api) = %+v, want %+v", splits, want)
	}
	if _, err := table.Match("ghost", 0); !errors.Is(err, impl.ErrNoRoute) {
		t.Fatalf("Match for a host without routes = %v, want ErrNoRoute", err)
	}
	if got := table.Stats().Matched; got != 5 {
		t.Fatalf("Stats().Matched = %d, want 5", got)
	}
	if got := table.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want matching to leave the revision at 4", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRemoveSubsetLeavesNoLiveRoute(t *testing.T) {
	table := newTable(t)
	mustAddSubset(t, table, "v1")
	mustAddSubset(t, table, "v2")
	mustBind(t, table, "api", "v1", 80)
	mustBind(t, table, "api", "v2", 20)
	report, err := table.RemoveSubset("v2", 4)
	if err != nil {
		t.Fatalf("RemoveSubset(v2): %v", err)
	}
	if report != (impl.SubsetReport{Subset: "v2", Dangling: 1, Revision: 5}) {
		t.Fatalf("RemoveSubset(v2) = %+v, want one dangling binding at revision 5", report)
	}
	wantStrings(t, "Subsets() after removal", table.Subsets(), []string{"v1"})
	dangling := table.Dangling()
	if len(dangling) != 1 || dangling[0] != (impl.RouteView{Host: "api", Subset: "v2", Weight: 20, Live: false, Revision: 4}) {
		t.Fatalf("Dangling() = %+v, want the binding that lost its subset", dangling)
	}
	view := mustMatch(t, table, "api", 80)
	if view.Subset != "v1" || view.Total != 80 {
		t.Fatalf("Match(api, 80) after the removal = %+v, want the surviving subset only", view)
	}
	splits := table.Splits("api")
	if len(splits) != 1 || splits[0] != (impl.SplitView{Subset: "v1", Weight: 80, Percent: 100}) {
		t.Fatalf("Splits(api) after the removal = %+v, want the surviving subset at full share", splits)
	}
	if got := table.RouteCount(); got != 2 {
		t.Fatalf("RouteCount() = %d, want the dangling binding kept until compaction", got)
	}
	if got := table.Summary(); got != (impl.Summary{Subsets: 1, Routes: 2, Dangling: 1, Hosts: 1, Generation: 5}) {
		t.Fatalf("Summary() = %+v, want one dangling binding", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestMatchPlanRejectsStaleRevision(t *testing.T) {
	table := newTable(t)
	mustAddSubset(t, table, "v1")
	mustAddSubset(t, table, "v2")
	mustBind(t, table, "api", "v1", 80)
	mustBind(t, table, "api", "v2", 20)
	plan, err := table.BeginMatch("api")
	if err != nil {
		t.Fatalf("BeginMatch(api): %v", err)
	}
	if plan != (impl.MatchPlan{ID: 1, Host: "api", Routes: 2, Generation: 4}) {
		t.Fatalf("BeginMatch(api) = %+v, want two routes at revision 4", plan)
	}
	if got := table.PlanCount(); got != 1 {
		t.Fatalf("PlanCount() = %d, want 1", got)
	}
	if _, err := table.RemoveSubset("v2", 4); err != nil {
		t.Fatalf("RemoveSubset(v2): %v", err)
	}
	if _, err := table.CommitMatch(plan.ID, 80); !errors.Is(err, impl.ErrStaleRoute) {
		t.Fatalf("CommitMatch after a subset change = %v, want ErrStaleRoute", err)
	}
	if err := table.AbortMatch(plan.ID); err != nil {
		t.Fatalf("AbortMatch(1): %v", err)
	}
	if got := table.PlanCount(); got != 0 {
		t.Fatalf("PlanCount() after abort = %d, want 0", got)
	}
	second, err := table.BeginMatch("api")
	if err != nil {
		t.Fatalf("BeginMatch(api) again: %v", err)
	}
	if second.Routes != 1 || second.Generation != 5 {
		t.Fatalf("BeginMatch(api) again = %+v, want one live route at revision 5", second)
	}
	view, err := table.CommitMatch(second.ID, 80)
	if err != nil {
		t.Fatalf("CommitMatch(2, 80): %v", err)
	}
	if view != (impl.MatchView{Host: "api", Subset: "v1", Slot: 80, Total: 80, Generation: 5}) {
		t.Fatalf("CommitMatch(2, 80) = %+v, want the surviving subset", view)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRoutePlanIsTwoPhase(t *testing.T) {
	table := newTable(t)
	mustAddSubset(t, table, "v1")
	plan, err := table.BeginRoute("api", "v1", 80, 1)
	if err != nil {
		t.Fatalf("BeginRoute(api, v1, 80): %v", err)
	}
	if plan != (impl.RoutePlan{ID: 1, Host: "api", Subset: "v1", Weight: 80, Generation: 1}) {
		t.Fatalf("BeginRoute = %+v, want an open plan at revision 1", plan)
	}
	if got := table.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want preparing a route to leave the revision alone", got)
	}
	if got := table.PlanCount(); got != 1 {
		t.Fatalf("PlanCount() = %d, want 1", got)
	}
	report, err := table.CommitRoute(plan.ID, 1)
	if err != nil {
		t.Fatalf("CommitRoute(1, 1): %v", err)
	}
	if report != (impl.RouteReport{ID: 1, Host: "api", Subset: "v1", Weight: 80, Bound: true, Scanned: 1, Revision: 2}) {
		t.Fatalf("CommitRoute(1, 1) = %+v, want the route bound at revision 2", report)
	}
	if view, ok := table.Route("api", "v1"); !ok || !view.Live || view.Weight != 80 {
		t.Fatalf("Route(api, v1) = %+v/%v, want the committed binding", view, ok)
	}
	if got := table.PlanCount(); got != 0 {
		t.Fatalf("PlanCount() = %d, want the commit to close the plan", got)
	}
	if got := table.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectEmptyAndUnknownIdentifiers(t *testing.T) {
	table := newTable(t)
	if _, err := table.AddSubset(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddSubset with an empty name = %v, want ErrArgument", err)
	}
	mustAddSubset(t, table, "v1")
	if _, err := table.AddSubset("v1"); !errors.Is(err, impl.ErrSubsetExists) {
		t.Fatalf("repeated AddSubset = %v, want ErrSubsetExists", err)
	}
	if _, err := table.BindRoute("", "v1", 10, 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BindRoute with an empty host = %v, want ErrArgument", err)
	}
	if _, err := table.BindRoute("api", "ghost", 10, 1); !errors.Is(err, impl.ErrUnknownSubset) {
		t.Fatalf("BindRoute to an unknown subset = %v, want ErrUnknownSubset", err)
	}
	if _, err := table.RemoveSubset("ghost", 1); !errors.Is(err, impl.ErrUnknownSubset) {
		t.Fatalf("RemoveSubset for an unknown subset = %v, want ErrUnknownSubset", err)
	}
	if _, err := table.UnbindRoute("api", "v1", 1); !errors.Is(err, impl.ErrUnknownRoute) {
		t.Fatalf("UnbindRoute for an unknown route = %v, want ErrUnknownRoute", err)
	}
	if got := table.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if got := table.SubsetCount(); got != 1 {
		t.Fatalf("SubsetCount() = %d, want the rejected adds to change nothing", got)
	}
	if got := table.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectDuplicateRoutesAndBadWeights(t *testing.T) {
	table := newTable(t)
	mustAddSubset(t, table, "v1")
	mustBind(t, table, "api", "v1", 10)
	if _, err := table.BindRoute("api", "v1", 20, 2); !errors.Is(err, impl.ErrRouteExists) {
		t.Fatalf("repeated BindRoute = %v, want ErrRouteExists", err)
	}
	if _, err := table.BindRoute("web", "v1", 0, 2); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BindRoute with a zero weight = %v, want ErrArgument", err)
	}
	if _, err := table.BindRoute("web", "v1", -3, 2); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BindRoute with a negative weight = %v, want ErrArgument", err)
	}
	report := mustBind(t, table, "web", "v1", 10)
	if report.Weight != 10 || report.Revision != 3 {
		t.Fatalf("BindRoute(web, v1, 10) = %+v, want the second host at revision 3", report)
	}
	if got := table.RouteCount(); got != 2 {
		t.Fatalf("RouteCount() = %d, want 2", got)
	}
	if got := table.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSubsetQuotaRejectsExtraSubsets(t *testing.T) {
	cfg := impl.Config{
		MaxSubsets: 2,
		MaxRoutes:  8,
		MaxPlans:   4,
		MaxBatch:   2,
		MaxScan:    32,
	}
	table := impl.NewMeshRouteTable(cfg)
	mustAddSubset(t, table, "v1")
	mustAddSubset(t, table, "v2")
	if _, err := table.AddSubset("v3"); !errors.Is(err, impl.ErrSubsetLimit) {
		t.Fatalf("AddSubset past the subset budget = %v, want ErrSubsetLimit", err)
	}
	wider := cfg
	wider.MaxSubsets = 3
	if err := table.Configure(wider); err != nil {
		t.Fatalf("Configure(%+v): %v", wider, err)
	}
	view := mustAddSubset(t, table, "v3")
	if view != (impl.SubsetView{Subset: "v3", Revision: 3}) {
		t.Fatalf("AddSubset(v3) = %+v, want the third subset at revision 3", view)
	}
	if got := table.SubsetCount(); got != 3 {
		t.Fatalf("SubsetCount() = %d, want 3", got)
	}
	if got := table.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if got := table.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRouteQuotaAndCompactBudget(t *testing.T) {
	cfg := impl.Config{
		MaxSubsets: 4,
		MaxRoutes:  3,
		MaxPlans:   2,
		MaxBatch:   1,
		MaxScan:    16,
	}
	table := impl.NewMeshRouteTable(cfg)
	mustAddSubset(t, table, "v1")
	mustAddSubset(t, table, "v2")
	mustBind(t, table, "api", "v2", 100)
	mustBind(t, table, "web", "v1", 100)
	mustBind(t, table, "mobile", "v1", 100)
	if _, err := table.BindRoute("admin", "v1", 100, 5); !errors.Is(err, impl.ErrRouteLimit) {
		t.Fatalf("BindRoute past the route budget = %v, want ErrRouteLimit", err)
	}
	if _, err := table.RemoveSubset("v2", 5); err != nil {
		t.Fatalf("RemoveSubset(v2): %v", err)
	}
	first, err := table.Compact(6)
	if err != nil {
		t.Fatalf("Compact(6): %v", err)
	}
	checkScanned(t, first.Scanned, cfg.MaxScan)
	if first.Dropped != 1 || first.Remaining != 0 || first.Revision != 7 {
		t.Fatalf("Compact(6) = %+v, want the dangling binding dropped at revision 7", first)
	}
	if got := table.RouteCount(); got != 2 {
		t.Fatalf("RouteCount() after compaction = %d, want 2", got)
	}
	report := mustBind(t, table, "admin", "v1", 100)
	if report.Revision != 8 {
		t.Fatalf("BindRoute(admin, v1, 100) = %+v, want the freed slot at revision 8", report)
	}
	if got := table.Stats().Compacted; got != 1 {
		t.Fatalf("Stats().Compacted = %d, want 1", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsRoutes(t *testing.T) {
	source := newTable(t)
	mustAddSubset(t, source, "v1")
	mustAddSubset(t, source, "v2")
	mustBind(t, source, "api", "v1", 80)
	mustBind(t, source, "web", "v2", 20)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewMeshRouteTable(impl.Config{
		MaxSubsets: 2,
		MaxRoutes:  2,
		MaxPlans:   1,
		MaxBatch:   1,
		MaxScan:    8,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testRouteConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testRouteConfig())
	}
	if got := fresh.Generation(); got != 4 {
		t.Fatalf("Generation() after restore = %d, want 4", got)
	}
	wantStrings(t, "Subsets() after restore", fresh.Subsets(), []string{"v1", "v2"})
	if got := fresh.RouteCount(); got != 2 {
		t.Fatalf("RouteCount() after restore = %d, want the two bindings", got)
	}
	if got := fresh.Dangling(); len(got) != 0 {
		t.Fatalf("Dangling() after restore = %+v, want none", got)
	}
	view := mustMatch(t, fresh, "api", 0)
	if view.Subset != "v1" || view.Total != 80 {
		t.Fatalf("Match(api, 0) after restore = %+v, want the restored binding", view)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	report := mustBind(t, fresh, "mobile", "v1", 10)
	if report.Revision != 5 {
		t.Fatalf("BindRoute after restore = %+v, want the next revision", report)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsTruncatedPayload(t *testing.T) {
	source := newTable(t)
	mustAddSubset(t, source, "v1")
	mustBind(t, source, "api", "v1", 100)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newTable(t)
	for i, payload := range [][]byte{nil, []byte("not-a-route-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.RouteCount(); got != 0 {
			t.Fatalf("RouteCount() after rejected payload %d = %d, want an unchanged table", i, got)
		}
		if got := fresh.Generation(); got != 0 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 0", i, got)
		}
	}
	if got := fresh.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore(valid): %v", err)
	}
	if got := fresh.RouteCount(); got != 1 {
		t.Fatalf("RouteCount() after a valid restore = %d, want 1", got)
	}
	if view, ok := fresh.Route("api", "v1"); !ok || view.Weight != 100 {
		t.Fatalf("Route(api, v1) after a valid restore = %+v/%v, want the binding", view, ok)
	}
	if got := fresh.Generation(); got != 2 {
		t.Fatalf("Generation() after a valid restore = %d, want the snapshot revision 2", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelMatchesOnDistinctHosts(t *testing.T) {
	table := newTable(t)
	mustAddSubset(t, table, "v1")
	mustAddSubset(t, table, "v2")
	hosts := []string{"api", "web", "mobile", "admin"}
	for _, host := range hosts {
		mustBind(t, table, host, "v1", 50)
		mustBind(t, table, host, "v2", 50)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(hosts))
	for _, host := range hosts {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			view, err := table.Match(name, 60)
			if err != nil {
				failures <- err
				return
			}
			if view.Subset != "v2" || view.Host != name {
				failures <- impl.ErrStaleRoute
			}
		}(host)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Match: %v", err)
	}
	if got := table.Stats().Matched; got != 4 {
		t.Fatalf("Stats().Matched = %d, want 4", got)
	}
	if got := table.RouteCount(); got != 8 {
		t.Fatalf("RouteCount() = %d, want 8", got)
	}
	if got := table.Generation(); got != 10 {
		t.Fatalf("Generation() = %d, want the eight bindings over two subsets", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
