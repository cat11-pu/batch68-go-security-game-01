package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-region-route-select"
)

func testRouteConfig() impl.Config {
	return impl.Config{
		MaxRoutes:          6,
		MaxRoutesPerRegion: 3,
		MaxUsers:           4,
		MaxScan:            16,
	}
}

func newRoutes(t *testing.T) *impl.RegionRouteTable {
	t.Helper()
	return impl.NewRegionRouteTable(testRouteConfig())
}

func addRoute(t *testing.T, table *impl.RegionRouteTable, route, region string) impl.RouteView {
	t.Helper()
	view, err := table.AddRoute(route, region)
	if err != nil {
		t.Fatalf("AddRoute(%s, %s): %v", route, region, err)
	}
	return view
}

func bindUser(t *testing.T, table *impl.RegionRouteTable, user, region string) impl.UserView {
	t.Helper()
	view, err := table.Bind(user, region)
	if err != nil {
		t.Fatalf("Bind(%s, %s): %v", user, region, err)
	}
	return view
}

func probeRoute(t *testing.T, table *impl.RegionRouteTable, route string, latency uint64) impl.ProbeReceipt {
	t.Helper()
	receipt, err := table.Probe(route, latency)
	if err != nil {
		t.Fatalf("Probe(%s, %d): %v", route, latency, err)
	}
	checkRouteScan(t, receipt.Scanned, table.Config().MaxScan)
	return receipt
}

func selectRoute(t *testing.T, table *impl.RegionRouteTable, user string) impl.SelectReport {
	t.Helper()
	report, err := table.Select(user)
	if err != nil {
		t.Fatalf("Select(%s): %v", user, err)
	}
	checkRouteScan(t, report.Scanned, table.Config().MaxScan)
	return report
}

func checkRouteScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantRouteStrings(t *testing.T, what string, got, want []string) {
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
	table := impl.NewRegionRouteTable(testRouteConfig())
	if got := table.Config(); got != testRouteConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testRouteConfig())
	}
	if got := table.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := table.RouteCount(); got != 0 {
		t.Fatalf("RouteCount() = %d, want 0", got)
	}
	wantRouteStrings(t, "Routes()", table.Routes(), nil)
	wantRouteStrings(t, "Regions()", table.Regions(), nil)
	wantRouteStrings(t, "RoutesIn(asia)", table.RoutesIn("asia"), nil)
	if got := table.RegionCount("asia"); got != 0 {
		t.Fatalf("RegionCount(asia) = %d, want 0", got)
	}
	if got := table.UserCount(); got != 0 {
		t.Fatalf("UserCount() = %d, want 0", got)
	}
	wantRouteStrings(t, "Users()", table.Users(), nil)
	if view, ok := table.Route("ap-east"); ok || view.Route != "" {
		t.Fatalf("Route(ap-east) = %+v/%v, want no route", view, ok)
	}
	if view, ok := table.User("u-1"); ok || view.User != "" {
		t.Fatalf("User(u-1) = %+v/%v, want no user", view, ok)
	}
	if view, ok := table.Selection("u-1"); ok || view.Valid {
		t.Fatalf("Selection(u-1) = %+v/%v, want no selection", view, ok)
	}
	if view, ok := table.OpenSelect(); ok || view.User != "" {
		t.Fatalf("OpenSelect() = %+v/%v, want no selection window", view, ok)
	}
	if view, ok := table.Best("asia"); ok || view.Route != "" {
		t.Fatalf("Best(asia) = %+v/%v, want no route", view, ok)
	}
	if got := table.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := table.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := table.LastProbe(); got != (impl.ProbeReceipt{}) {
		t.Fatalf("LastProbe() = %+v, want zero", got)
	}
	if got := table.LastSelect(); got != (impl.SelectReport{}) {
		t.Fatalf("LastSelect() = %+v, want zero", got)
	}
	if got := table.LastExpire(); got != (impl.ExpireReport{}) {
		t.Fatalf("LastExpire() = %+v, want zero", got)
	}
	if got := table.LastCompact(); got != (impl.CompactReport{}) {
		t.Fatalf("LastCompact() = %+v, want zero", got)
	}
	if _, err := table.Select("u-1"); !errors.Is(err, impl.ErrUnknownUser) {
		t.Fatalf("Select for an unknown user = %v, want ErrUnknownUser", err)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate() on an empty table: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	table := newRoutes(t)
	addRoute(t, table, "ap-east", "asia")
	addRoute(t, table, "ap-west", "asia")
	tight := testRouteConfig()
	tight.MaxRoutes = 1
	if err := table.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the route count = %v, want ErrConfig", err)
	}
	if err := table.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	if err := table.Configure(impl.Config{MaxRoutes: 6, MaxRoutesPerRegion: -1, MaxUsers: 4, MaxScan: 16}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative region cap = %v, want ErrConfig", err)
	}
	if got := table.Config(); got != testRouteConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	wide := impl.Config{MaxRoutes: 8, MaxRoutesPerRegion: 4, MaxUsers: 6, MaxScan: 24}
	if err := table.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := table.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	addRoute(t, table, "ap-south", "asia")
	shrunk := wide
	shrunk.MaxRoutesPerRegion = 2
	if err := table.Configure(shrunk); err != nil {
		t.Fatalf("Configure with a smaller region ceiling = %v, want it accepted", err)
	}
	if got := table.Config(); got != shrunk {
		t.Fatalf("Config() = %+v, want %+v", got, shrunk)
	}
	if got := table.RegionCount("asia"); got != 3 {
		t.Fatalf("RegionCount(asia) after the shrink = %d, want the three routes kept", got)
	}
	if _, err := table.AddRoute("ap-north", "asia"); !errors.Is(err, impl.ErrRegionRouteLimit) {
		t.Fatalf("AddRoute past the shrunk region cap = %v, want ErrRegionRouteLimit", err)
	}
	stats := table.Stats()
	if stats.Added != 3 || stats.Rejected != 4 || stats.Routes != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three routes and four rejections", stats)
	}
	if got := table.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAddRouteAndBindUser(t *testing.T) {
	table := newRoutes(t)
	first := addRoute(t, table, "ap-east", "asia")
	if first != (impl.RouteView{Route: "ap-east", Region: "asia", Revision: 1}) {
		t.Fatalf("AddRoute(ap-east, asia) = %+v, want an inactive route at revision 1", first)
	}
	addRoute(t, table, "ap-west", "asia")
	addRoute(t, table, "eu-central", "europe")
	if _, err := table.AddRoute("ap-east", "asia"); !errors.Is(err, impl.ErrDuplicateRoute) {
		t.Fatalf("repeated AddRoute = %v, want ErrDuplicateRoute", err)
	}
	if _, err := table.AddRoute("", "asia"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddRoute with an empty route = %v, want ErrArgument", err)
	}
	if _, err := table.AddRoute("ap-north", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddRoute with an empty region = %v, want ErrArgument", err)
	}
	if view, ok := table.Route("ap-east"); !ok || view != first {
		t.Fatalf("Route(ap-east) = %+v/%v, want the registered route", view, ok)
	}
	wantRouteStrings(t, "Routes()", table.Routes(), []string{"ap-east", "ap-west", "eu-central"})
	wantRouteStrings(t, "RoutesIn(asia)", table.RoutesIn("asia"), []string{"ap-east", "ap-west"})
	wantRouteStrings(t, "Regions()", table.Regions(), []string{"asia", "europe"})
	if got := table.RouteCount(); got != 3 {
		t.Fatalf("RouteCount() = %d, want 3", got)
	}
	if got := table.RegionCount("asia"); got != 2 {
		t.Fatalf("RegionCount(asia) = %d, want 2", got)
	}
	if got := table.RegionCount("europe"); got != 1 {
		t.Fatalf("RegionCount(europe) = %d, want 1", got)
	}
	if got := table.RegionCount("nowhere"); got != 0 {
		t.Fatalf("RegionCount(nowhere) = %d, want 0", got)
	}
	bound := bindUser(t, table, "u-1", "asia")
	if bound != (impl.UserView{User: "u-1", Region: "asia", Revision: 4}) {
		t.Fatalf("Bind(u-1, asia) = %+v, want the user at revision 4", bound)
	}
	if _, err := table.Bind("u-1", "asia"); !errors.Is(err, impl.ErrDuplicateUser) {
		t.Fatalf("repeated Bind = %v, want ErrDuplicateUser", err)
	}
	if _, err := table.Bind("", "asia"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Bind with an empty user = %v, want ErrArgument", err)
	}
	if _, err := table.Bind("u-2", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Bind with an empty region = %v, want ErrArgument", err)
	}
	wantRouteStrings(t, "Users()", table.Users(), []string{"u-1"})
	if got := table.UserCount(); got != 1 {
		t.Fatalf("UserCount() = %d, want 1", got)
	}
	stats := table.Stats()
	if stats.Added != 3 || stats.Bound != 1 || stats.Rejected != 5 || stats.Routes != 3 || stats.Users != 1 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want three routes and one user", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestProbeAndSelectPicksLowestLatency(t *testing.T) {
	table := newRoutes(t)
	addRoute(t, table, "ap-east", "asia")
	addRoute(t, table, "ap-west", "asia")
	bindUser(t, table, "u-1", "asia")
	probed := probeRoute(t, table, "ap-east", 42)
	if probed != (impl.ProbeReceipt{Route: "ap-east", Region: "asia", Latency: 42, Generation: 1, Scanned: 1, Revision: 4}) {
		t.Fatalf("Probe(ap-east, 42) = %+v, want the first lease at revision 4", probed)
	}
	if got := table.LastProbe(); got != probed {
		t.Fatalf("LastProbe() = %+v, want %+v", got, probed)
	}
	probeRoute(t, table, "ap-west", 88)
	report := selectRoute(t, table, "u-1")
	if report != (impl.SelectReport{User: "u-1", Region: "asia", Route: "ap-east", Latency: 42, Generation: 1, Scanned: 2, Revision: 6}) {
		t.Fatalf("Select(u-1) = %+v, want ap-east at revision 6", report)
	}
	if got := table.LastSelect(); got != report {
		t.Fatalf("LastSelect() = %+v, want %+v", got, report)
	}
	if view, ok := table.Best("asia"); !ok || view != (impl.RouteView{Route: "ap-east", Region: "asia", Latency: 42, Active: true, Generation: 1, Revision: 4}) {
		t.Fatalf("Best(asia) = %+v/%v, want ap-east", view, ok)
	}
	if view, ok := table.Selection("u-1"); !ok || view != (impl.SelectionView{User: "u-1", Region: "asia", Route: "ap-east", Latency: 42, Generation: 1, Valid: true}) {
		t.Fatalf("Selection(u-1) = %+v/%v, want the pinned route", view, ok)
	}
	cached := selectRoute(t, table, "u-1")
	if !cached.Cached || cached.Scanned != 1 || cached.Route != "ap-east" || cached.Revision != 6 {
		t.Fatalf("cached Select = %+v, want the pinned route inspected once", cached)
	}
	stats := table.Stats()
	if stats.Probed != 2 || stats.Selected != 2 || stats.Routes != 2 || stats.SelectedUsers != 1 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want two probes and two selections", stats)
	}
	if got := table.Summary(); got != (impl.Summary{Routes: 2, Active: 2, Users: 1, Selected: 1, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want one pinned user", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReprobeInvalidatesPin(t *testing.T) {
	table := newRoutes(t)
	addRoute(t, table, "ap-east", "asia")
	bindUser(t, table, "u-1", "asia")
	probeRoute(t, table, "ap-east", 42)
	first := selectRoute(t, table, "u-1")
	if first.Cached || first.Latency != 42 || first.Generation != 1 || first.Revision != 4 {
		t.Fatalf("first Select = %+v, want the first lease pinned at revision 4", first)
	}
	again := selectRoute(t, table, "u-1")
	if !again.Cached || again.Scanned != 1 || again.Revision != 4 {
		t.Fatalf("second Select = %+v, want the pin reused", again)
	}
	reprobed := probeRoute(t, table, "ap-east", 30)
	if reprobed.Generation != 2 || reprobed.Revision != 5 {
		t.Fatalf("reprobe = %+v, want a new lease generation at revision 5", reprobed)
	}
	fresh := selectRoute(t, table, "u-1")
	if fresh.Cached || fresh.Latency != 30 || fresh.Generation != 2 || fresh.Scanned != 1 || fresh.Revision != 6 {
		t.Fatalf("Select after the reprobe = %+v, want the new lease pinned", fresh)
	}
	if view, ok := table.Selection("u-1"); !ok || view.Latency != 30 || view.Generation != 2 || !view.Valid {
		t.Fatalf("Selection(u-1) = %+v/%v, want the new lease", view, ok)
	}
	stats := table.Stats()
	if stats.Probed != 2 || stats.Selected != 3 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want three selections over two probes", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReleaseDropsPin(t *testing.T) {
	table := newRoutes(t)
	addRoute(t, table, "route-a", "asia")
	bindUser(t, table, "u-1", "asia")
	probeRoute(t, table, "route-a", 10)
	selectRoute(t, table, "u-1")
	release, err := table.Release("u-1")
	if err != nil {
		t.Fatalf("Release(u-1): %v", err)
	}
	if release != (impl.ReleaseReport{User: "u-1", Route: "route-a", Revision: 5}) {
		t.Fatalf("Release(u-1) = %+v, want the pin dropped at revision 5", release)
	}
	if view, ok := table.Selection("u-1"); ok || view.Valid {
		t.Fatalf("Selection(u-1) after the release = %+v/%v, want none", view, ok)
	}
	if view, ok := table.User("u-1"); !ok || view.Route != "" {
		t.Fatalf("User(u-1) = %+v/%v, want no pinned route", view, ok)
	}
	if _, err := table.Release("u-1"); !errors.Is(err, impl.ErrNoSelection) {
		t.Fatalf("repeated Release = %v, want ErrNoSelection", err)
	}
	again := selectRoute(t, table, "u-1")
	if again.Cached || again.Route != "route-a" || again.Revision != 6 {
		t.Fatalf("Select after the release = %+v, want a fresh pin at revision 6", again)
	}
	stats := table.Stats()
	if stats.Released != 1 || stats.Selected != 2 || stats.Rejected != 1 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want one release and two selections", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTwoPhaseSelectAndRouteIndexes(t *testing.T) {
	table := newRoutes(t)
	addRoute(t, table, "b-2", "asia")
	addRoute(t, table, "a-1", "asia")
	addRoute(t, table, "c-3", "asia")
	addRoute(t, table, "x-9", "europe")
	probeRoute(t, table, "a-1", 30)
	probeRoute(t, table, "b-2", 10)
	probeRoute(t, table, "c-3", 50)
	if view, ok := table.Best("asia"); !ok || view != (impl.RouteView{Route: "b-2", Region: "asia", Latency: 10, Active: true, Generation: 1, Revision: 6}) {
		t.Fatalf("Best(asia) = %+v/%v, want b-2", view, ok)
	}
	if view, ok := table.Best("europe"); ok || view.Route != "" {
		t.Fatalf("Best(europe) = %+v/%v, want no active route", view, ok)
	}
	if view, ok := table.Best("nowhere"); ok || view.Route != "" {
		t.Fatalf("Best(nowhere) = %+v/%v, want no route", view, ok)
	}
	wantRouteStrings(t, "RoutesIn(asia)", table.RoutesIn("asia"), []string{"a-1", "b-2", "c-3"})
	wantRouteStrings(t, "RoutesIn(europe)", table.RoutesIn("europe"), []string{"x-9"})
	if got := table.RegionCount("asia"); got != 3 {
		t.Fatalf("RegionCount(asia) = %d, want 3", got)
	}
	bindUser(t, table, "u-1", "asia")
	view, err := table.BeginSelect("u-1")
	if err != nil {
		t.Fatalf("BeginSelect(u-1): %v", err)
	}
	checkRouteScan(t, view.Scanned, table.Config().MaxScan)
	if view != (impl.SelectView{User: "u-1", Region: "asia", Route: "b-2", Latency: 10, Generation: 1, Scanned: 3, Revision: 9}) {
		t.Fatalf("BeginSelect(u-1) = %+v, want the best route captured at revision 9", view)
	}
	if got, ok := table.OpenSelect(); !ok || got != view {
		t.Fatalf("OpenSelect() = %+v/%v, want the open selection", got, ok)
	}
	committed, err := table.CommitSelect("u-1")
	if err != nil {
		t.Fatalf("CommitSelect(u-1): %v", err)
	}
	checkRouteScan(t, committed.Scanned, table.Config().MaxScan)
	committed.Scanned = 0
	if committed != (impl.SelectReport{User: "u-1", Region: "asia", Route: "b-2", Latency: 10, Generation: 1, Revision: 10}) {
		t.Fatalf("CommitSelect(u-1) = %+v, want the route pinned at revision 10", committed)
	}
	if got, ok := table.OpenSelect(); ok || got.User != "" {
		t.Fatalf("OpenSelect() after commit = %+v/%v, want no selection", got, ok)
	}
	if got, ok := table.Selection("u-1"); !ok || got.Route != "b-2" || got.Latency != 10 || got.Generation != 1 || !got.Valid {
		t.Fatalf("Selection(u-1) = %+v/%v, want the committed pin", got, ok)
	}
	again, err := table.BeginSelect("u-1")
	if err != nil {
		t.Fatalf("BeginSelect(u-1) again: %v", err)
	}
	if again.Revision != 11 {
		t.Fatalf("second BeginSelect = %+v, want revision 11", again)
	}
	aborted, err := table.AbortSelect("u-1")
	if err != nil {
		t.Fatalf("AbortSelect(u-1): %v", err)
	}
	checkRouteScan(t, aborted.Scanned, table.Config().MaxScan)
	aborted.Scanned = 0
	if aborted != (impl.SelectReport{User: "u-1", Region: "asia", Route: "b-2", Latency: 10, Generation: 1, Aborted: true, Revision: 12}) {
		t.Fatalf("AbortSelect(u-1) = %+v, want the selection aborted at revision 12", aborted)
	}
	if got, ok := table.Selection("u-1"); !ok || got.Route != "b-2" {
		t.Fatalf("Selection(u-1) after the abort = %+v/%v, want the committed pin kept", got, ok)
	}
	stats := table.Stats()
	if stats.Added != 4 || stats.Probed != 3 || stats.Bound != 1 || stats.Begins != 2 || stats.Commits != 1 || stats.Aborts != 1 || stats.Revision != 12 {
		t.Fatalf("Stats() = %+v, want four routes and one committed selection", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedRoutesAndUsers(t *testing.T) {
	table := newRoutes(t)
	if _, err := table.AddRoute("", "asia"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddRoute with an empty route = %v, want ErrArgument", err)
	}
	if _, err := table.AddRoute("ap-east", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddRoute with an empty region = %v, want ErrArgument", err)
	}
	addRoute(t, table, "ap-east", "asia")
	if _, err := table.AddRoute("ap-east", "asia"); !errors.Is(err, impl.ErrDuplicateRoute) {
		t.Fatalf("repeated AddRoute = %v, want ErrDuplicateRoute", err)
	}
	if _, err := table.Bind("", "asia"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Bind with an empty user = %v, want ErrArgument", err)
	}
	if _, err := table.Bind("u-1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Bind with an empty region = %v, want ErrArgument", err)
	}
	bindUser(t, table, "u-1", "asia")
	if _, err := table.Bind("u-1", "asia"); !errors.Is(err, impl.ErrDuplicateUser) {
		t.Fatalf("repeated Bind = %v, want ErrDuplicateUser", err)
	}
	stats := table.Stats()
	if stats.Added != 1 || stats.Bound != 1 || stats.Rejected != 6 || stats.Routes != 1 || stats.Users != 1 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want one route and one user over six rejections", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSelectionAndExpiry(t *testing.T) {
	table := newRoutes(t)
	addRoute(t, table, "ap-east", "asia")
	bindUser(t, table, "u-1", "asia")
	if _, err := table.Select("u-1"); !errors.Is(err, impl.ErrNoRoute) {
		t.Fatalf("Select without an active route = %v, want ErrNoRoute", err)
	}
	if _, err := table.Release("u-1"); !errors.Is(err, impl.ErrNoSelection) {
		t.Fatalf("Release without a pin = %v, want ErrNoSelection", err)
	}
	if _, err := table.Select("ghost"); !errors.Is(err, impl.ErrUnknownUser) {
		t.Fatalf("Select for an unknown user = %v, want ErrUnknownUser", err)
	}
	if _, err := table.Probe("ghost", 10); !errors.Is(err, impl.ErrUnknownRoute) {
		t.Fatalf("Probe of an unknown route = %v, want ErrUnknownRoute", err)
	}
	if _, err := table.Probe("ap-east", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Probe with a zero latency = %v, want ErrArgument", err)
	}
	if _, err := table.Expire("ghost"); !errors.Is(err, impl.ErrUnknownRoute) {
		t.Fatalf("Expire of an unknown route = %v, want ErrUnknownRoute", err)
	}
	if _, err := table.Expire("ap-east"); !errors.Is(err, impl.ErrNotActive) {
		t.Fatalf("Expire of an inactive route = %v, want ErrNotActive", err)
	}
	probeRoute(t, table, "ap-east", 5)
	selectRoute(t, table, "u-1")
	expired, err := table.Expire("ap-east")
	if err != nil {
		t.Fatalf("Expire(ap-east): %v", err)
	}
	if expired.Route != "ap-east" || expired.Region != "asia" || expired.Generation != 1 || expired.Revision != 5 {
		t.Fatalf("Expire(ap-east) = %+v, want the route taken offline at revision 5", expired)
	}
	if view, ok := table.Route("ap-east"); !ok || view.Active || view.Generation != 1 {
		t.Fatalf("Route(ap-east) after the expiry = %+v/%v, want it inactive on the last lease", view, ok)
	}
	stats := table.Stats()
	if stats.Probed != 1 || stats.Selected != 1 || stats.Expired != 1 || stats.Rejected != 7 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want one expiry and seven rejections", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectedWritesKeepSelection(t *testing.T) {
	table := newRoutes(t)
	addRoute(t, table, "ap-east", "asia")
	bindUser(t, table, "u-1", "asia")
	probeRoute(t, table, "ap-east", 20)
	selectRoute(t, table, "u-1")
	if _, err := table.Probe("ghost", 10); !errors.Is(err, impl.ErrUnknownRoute) {
		t.Fatalf("Probe of an unknown route = %v, want ErrUnknownRoute", err)
	}
	if _, err := table.Bind("u-1", "asia"); !errors.Is(err, impl.ErrDuplicateUser) {
		t.Fatalf("repeated Bind = %v, want ErrDuplicateUser", err)
	}
	if _, err := table.AddRoute("ap-east", "asia"); !errors.Is(err, impl.ErrDuplicateRoute) {
		t.Fatalf("repeated AddRoute = %v, want ErrDuplicateRoute", err)
	}
	if _, err := table.Expire("ghost"); !errors.Is(err, impl.ErrUnknownRoute) {
		t.Fatalf("Expire of an unknown route = %v, want ErrUnknownRoute", err)
	}
	if view, ok := table.Selection("u-1"); !ok || view != (impl.SelectionView{User: "u-1", Region: "asia", Route: "ap-east", Latency: 20, Generation: 1, Valid: true}) {
		t.Fatalf("Selection(u-1) after rejected writes = %+v/%v, want the pin kept", view, ok)
	}
	stats := table.Stats()
	if stats.Rejected != 4 || stats.Probed != 1 || stats.Selected != 1 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want four rejections over an intact pin", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRouteAndUserQuotas(t *testing.T) {
	cfg := impl.Config{MaxRoutes: 4, MaxRoutesPerRegion: 2, MaxUsers: 2, MaxScan: 8}
	table := impl.NewRegionRouteTable(cfg)
	addRoute(t, table, "a-1", "asia")
	addRoute(t, table, "a-2", "asia")
	if _, err := table.AddRoute("a-3", "asia"); !errors.Is(err, impl.ErrRegionRouteLimit) {
		t.Fatalf("AddRoute past the region cap = %v, want ErrRegionRouteLimit", err)
	}
	addRoute(t, table, "e-1", "europe")
	addRoute(t, table, "u-1", "usa")
	if _, err := table.AddRoute("u-2", "usa"); !errors.Is(err, impl.ErrRouteLimit) {
		t.Fatalf("AddRoute past the route cap = %v, want ErrRouteLimit", err)
	}
	bindUser(t, table, "user-1", "asia")
	bindUser(t, table, "user-2", "asia")
	if _, err := table.Bind("user-3", "asia"); !errors.Is(err, impl.ErrUserLimit) {
		t.Fatalf("Bind past the user cap = %v, want ErrUserLimit", err)
	}
	stats := table.Stats()
	if stats.Added != 4 || stats.Bound != 2 || stats.Rejected != 3 || stats.Routes != 4 || stats.Users != 2 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want four routes and two users", stats)
	}
	if got := table.Summary(); got != (impl.Summary{Routes: 4, Active: 0, Users: 2, Selected: 0, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want four routes and two users", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSelectAndCompactScanBudget(t *testing.T) {
	cfg := impl.Config{MaxRoutes: 4, MaxRoutesPerRegion: 2, MaxUsers: 2, MaxScan: 4}
	table := impl.NewRegionRouteTable(cfg)
	addRoute(t, table, "a-1", "asia")
	addRoute(t, table, "a-2", "asia")
	bindUser(t, table, "u-1", "asia")
	probeRoute(t, table, "a-1", 10)
	probeRoute(t, table, "a-2", 20)
	first := selectRoute(t, table, "u-1")
	if first.Scanned != 2 || first.Cached || first.Route != "a-1" || first.Revision != 6 {
		t.Fatalf("Select = %+v, want two active routes inspected at revision 6", first)
	}
	cached := selectRoute(t, table, "u-1")
	if cached.Scanned != 1 || !cached.Cached || cached.Revision != 6 {
		t.Fatalf("cached Select = %+v, want one pin inspected", cached)
	}
	expired, err := table.Expire("a-1")
	if err != nil {
		t.Fatalf("Expire(a-1): %v", err)
	}
	checkRouteScan(t, expired.Scanned, cfg.MaxScan)
	if expired.Revision != 7 {
		t.Fatalf("Expire(a-1) = %+v, want revision 7", expired)
	}
	compacted, err := table.Compact()
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	scanned := compacted.Scanned
	checkRouteScan(t, scanned, cfg.MaxScan)
	compacted.Scanned = 0
	if compacted != (impl.CompactReport{Before: 2, After: 1, Dropped: 1, Revision: 8}) {
		t.Fatalf("Compact() = %+v, want the expired route dropped at revision 8", compacted)
	}
	if got := table.LastCompact(); got != (impl.CompactReport{Before: 2, After: 1, Dropped: 1, Scanned: scanned, Revision: 8}) {
		t.Fatalf("LastCompact() = %+v, want the accepted compaction", got)
	}
	if got := table.Stats().Scanned; got != scanned {
		t.Fatalf("Stats().Scanned = %d, want the compaction's %d", got, scanned)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	source := newRoutes(t)
	addRoute(t, source, "ap-east", "asia")
	addRoute(t, source, "ap-west", "asia")
	bindUser(t, source, "u-1", "asia")
	probeRoute(t, source, "ap-east", 20)
	selectRoute(t, source, "u-1")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewRegionRouteTable(impl.Config{MaxRoutes: 10, MaxRoutesPerRegion: 6, MaxUsers: 8, MaxScan: 32})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testRouteConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 5 {
		t.Fatalf("Generation() after restore = %d, want 5", got)
	}
	if got := fresh.RouteCount(); got != 2 {
		t.Fatalf("RouteCount() after restore = %d, want 2", got)
	}
	if got := fresh.RegionCount("asia"); got != 2 {
		t.Fatalf("RegionCount(asia) after restore = %d, want 2", got)
	}
	if view, ok := fresh.Route("ap-east"); !ok || view != (impl.RouteView{Route: "ap-east", Region: "asia", Latency: 20, Active: true, Generation: 1, Revision: 4}) {
		t.Fatalf("Route(ap-east) after restore = %+v/%v, want the probed lease", view, ok)
	}
	if view, ok := fresh.Selection("u-1"); !ok || view != (impl.SelectionView{User: "u-1", Region: "asia", Route: "ap-east", Latency: 20, Generation: 1, Valid: true}) {
		t.Fatalf("Selection(u-1) after restore = %+v/%v, want the pin", view, ok)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	cached := selectRoute(t, fresh, "u-1")
	if !cached.Cached || cached.Scanned != 1 || cached.Revision != 5 {
		t.Fatalf("cached Select after restore = %+v, want the restored pin reused", cached)
	}
	probeRoute(t, fresh, "ap-west", 10)
	release, err := fresh.Release("u-1")
	if err != nil {
		t.Fatalf("Release(u-1): %v", err)
	}
	if release.Revision != 7 {
		t.Fatalf("Release(u-1) = %+v, want revision 7", release)
	}
	selected := selectRoute(t, fresh, "u-1")
	if selected.Route != "ap-west" || selected.Latency != 10 || selected.Cached || selected.Revision != 8 {
		t.Fatalf("Select after the release = %+v, want ap-west pinned at revision 8", selected)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRejectsMalformedPayloads(t *testing.T) {
	source := newRoutes(t)
	addRoute(t, source, "ap-east", "asia")
	addRoute(t, source, "ap-west", "asia")
	bindUser(t, source, "u-1", "asia")
	probeRoute(t, source, "ap-east", 20)
	selectRoute(t, source, "u-1")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newRoutes(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-route-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := fresh.Selection("u-1"); !ok || view.Route != "ap-east" || view.Generation != 1 {
			t.Fatalf("Selection(u-1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
		if got := fresh.RouteCount(); got != 2 {
			t.Fatalf("RouteCount() after rejected payload %d = %d, want 2", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := fresh.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 5", got)
	}
	probeRoute(t, fresh, "ap-west", 10)
	release, err := fresh.Release("u-1")
	if err != nil {
		t.Fatalf("Release(u-1): %v", err)
	}
	if release.Revision != 7 {
		t.Fatalf("Release(u-1) = %+v, want revision 7", release)
	}
	selected := selectRoute(t, fresh, "u-1")
	if selected.Route != "ap-west" || selected.Revision != 8 {
		t.Fatalf("Select after the rejected payloads = %+v, want ap-west pinned", selected)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelSelectsOnDistinctUsers(t *testing.T) {
	cfg := impl.Config{MaxRoutes: 8, MaxRoutesPerRegion: 8, MaxUsers: 6, MaxScan: 16}
	table := impl.NewRegionRouteTable(cfg)
	addRoute(t, table, "a-1", "asia")
	addRoute(t, table, "a-2", "asia")
	probeRoute(t, table, "a-1", 10)
	probeRoute(t, table, "a-2", 20)
	const workers = 4
	for i := 0; i < workers; i++ {
		bindUser(t, table, fmt.Sprintf("u-%d", i), "asia")
	}
	var wg sync.WaitGroup
	failures := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			if _, err := table.Select(fmt.Sprintf("u-%d", index)); err != nil {
				failures <- err
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel Select: %v", err)
	}
	for i := 0; i < workers; i++ {
		view, ok := table.Selection(fmt.Sprintf("u-%d", i))
		if !ok || view.Route != "a-1" || view.Latency != 10 || view.Generation != 1 || !view.Valid {
			t.Fatalf("Selection(u-%d) = %+v/%v, want the lowest-latency route pinned", i, view, ok)
		}
	}
	stats := table.Stats()
	if stats.Selected != 4 || stats.SelectedUsers != 4 || stats.Rejected != 0 || stats.Revision != 12 {
		t.Fatalf("Stats() = %+v, want four parallel selections at revision 12", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
