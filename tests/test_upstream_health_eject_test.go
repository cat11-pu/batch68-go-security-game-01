package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-upstream-health-eject"
)

func fmtID(i int) string {
	return fmt.Sprintf("up-%d", i)
}

func fmtAddr(i int) string {
	return fmt.Sprintf("10.0.1.%d", i)
}

func testConfig() impl.Config {
	return impl.Config{
		MaxUpstreams:     8,
		FailureThreshold: 3,
		MaxHistory:       3,
		ExpireBatch:      2,
		MaxScan:          16,
	}
}

func newGroup(t *testing.T) *impl.UpstreamHealthEject {
	t.Helper()
	return impl.NewUpstreamHealthEject(testConfig())
}

func mustRegister(t *testing.T, group *impl.UpstreamHealthEject, id, address string) impl.UpstreamView {
	t.Helper()
	view, err := group.RegisterUpstream(impl.UpstreamSpec{ID: id, Address: address})
	if err != nil {
		t.Fatalf("RegisterUpstream(%s): %v", id, err)
	}
	return view
}

func mustFailure(t *testing.T, group *impl.UpstreamHealthEject, id string, generation uint64) impl.EjectReport {
	t.Helper()
	report, err := group.ReportFailure(id, generation)
	if err != nil {
		t.Fatalf("ReportFailure(%s, %d): %v", id, generation, err)
	}
	checkScanned(t, report.Scanned, group.Config().MaxScan)
	return report
}

func mustForward(t *testing.T, group *impl.UpstreamHealthEject, id string, generation uint64) impl.ForwardReceipt {
	t.Helper()
	receipt, err := group.Forward(id, generation)
	if err != nil {
		t.Fatalf("Forward(%s, %d): %v", id, generation, err)
	}
	checkScanned(t, receipt.Scanned, group.Config().MaxScan)
	return receipt
}

func mustRoute(t *testing.T, group *impl.UpstreamHealthEject) impl.RouteReceipt {
	t.Helper()
	receipt, err := group.Route()
	if err != nil {
		t.Fatalf("Route: %v", err)
	}
	checkScanned(t, receipt.Scanned, group.Config().MaxScan)
	return receipt
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantIDs(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewLedgerReportsEmptyState(t *testing.T) {
	group := impl.NewUpstreamHealthEject(testConfig())
	if got := group.Config(); got != testConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testConfig())
	}
	if got := group.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := group.UpstreamCount(); got != 0 {
		t.Fatalf("UpstreamCount() = %d, want 0", got)
	}
	if got := group.Upstreams(); len(got) != 0 {
		t.Fatalf("Upstreams() = %+v, want none", got)
	}
	if got := group.Candidates(); len(got) != 0 {
		t.Fatalf("Candidates() = %v, want none", got)
	}
	if got := group.Ejected(); len(got) != 0 {
		t.Fatalf("Ejected() = %v, want none", got)
	}
	if view, ok := group.Upstream("up-1"); ok || view.ID != "" {
		t.Fatalf("Upstream(up-1) = %+v/%v, want an unknown upstream", view, ok)
	}
	if got, ok := group.FailureCount("up-1"); ok || got != 0 {
		t.Fatalf("FailureCount(up-1) = %d/%v, want an unknown upstream", got, ok)
	}
	if got := group.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want the zero shape", got)
	}
	if got := group.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := group.LastEject(); got != (impl.EjectReport{}) {
		t.Fatalf("LastEject() = %+v, want zero", got)
	}
	if got := group.LastProbe(); got != (impl.ProbeReport{}) {
		t.Fatalf("LastProbe() = %+v, want zero", got)
	}
	if got := group.LastRoute(); got.Chosen != "" || got.Revision != 0 || len(got.Candidates) != 0 {
		t.Fatalf("LastRoute() = %+v, want zero", got)
	}
	if got := group.LastForward(); got != (impl.ForwardReceipt{}) {
		t.Fatalf("LastForward() = %+v, want zero", got)
	}
	if got := group.LastExpire(); got != (impl.ExpireReport{}) {
		t.Fatalf("LastExpire() = %+v, want zero", got)
	}
	if err := group.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	group := newGroup(t)
	mustRegister(t, group, "up-1", "10.0.0.1")
	mustRegister(t, group, "up-2", "10.0.0.2")
	rejections := 0
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MaxUpstreams = 0 },
		func(c *impl.Config) { c.FailureThreshold = 0 },
		func(c *impl.Config) { c.MaxHistory = 0 },
		func(c *impl.Config) { c.ExpireBatch = 0 },
		func(c *impl.Config) { c.MaxScan = -1 },
	} {
		bad := testConfig()
		patch(&bad)
		if err := group.Configure(bad); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", bad, err)
		}
		rejections++
	}
	if got := group.Config(); got != testConfig() {
		t.Fatalf("Config() after rejected bounds = %+v, want the original", got)
	}
	if got := group.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected bounds to leave it at 2", got)
	}
	if got := group.Stats().Rejected; got != int64(rejections) {
		t.Fatalf("Stats().Rejected = %d, want %d", got, rejections)
	}
	if err := group.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureAcceptsWiderBounds(t *testing.T) {
	group := newGroup(t)
	wide := impl.Config{
		MaxUpstreams:     16,
		FailureThreshold: 4,
		MaxHistory:       5,
		ExpireBatch:      3,
		MaxScan:          24,
	}
	if err := group.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := group.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	for i := 1; i <= 10; i++ {
		mustRegister(t, group, fmtID(i), fmtAddr(i))
	}
	if got := group.UpstreamCount(); got != 10 {
		t.Fatalf("UpstreamCount() = %d, want 10", got)
	}
	if got := group.Generation(); got != 10 {
		t.Fatalf("Generation() = %d, want 10", got)
	}
	if err := group.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterUpstreamsIndexesCandidates(t *testing.T) {
	group := newGroup(t)
	first := mustRegister(t, group, "up-1", "10.0.0.1")
	if first != (impl.UpstreamView{
		ID: "up-1", Address: "10.0.0.1", Generation: 1, Healthy: true, Ejected: false, Failures: 0, Forwarded: 0, Revision: 1,
	}) {
		t.Fatalf("RegisterUpstream(up-1) = %+v, want the first upstream at generation 1", first)
	}
	mustRegister(t, group, "up-2", "10.0.0.2")
	mustRegister(t, group, "up-3", "10.0.0.3")
	wantIDs(t, "Candidates()", group.Candidates(), []string{"up-1", "up-2", "up-3"})
	wantIDs(t, "Ejected()", group.Ejected(), nil)
	if got := group.UpstreamCount(); got != 3 {
		t.Fatalf("UpstreamCount() = %d, want 3", got)
	}
	if view, ok := group.Upstream("up-3"); !ok || view.Address != "10.0.0.3" || view.Generation != 1 {
		t.Fatalf("Upstream(up-3) = %+v/%v, want the registered instance", view, ok)
	}
	if got := group.Summary(); got != (impl.Summary{Upstreams: 3, Candidates: 3, Ejected: 0, Observations: 0, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want three candidates", got)
	}
	stats := group.Stats()
	if stats.Registered != 3 || stats.Rejected != 0 || stats.Upstreams != 3 || stats.Candidates != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three registrations", stats)
	}
	if err := group.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestFailureThresholdEjectsUpstream(t *testing.T) {
	group := newGroup(t)
	mustRegister(t, group, "up-1", "10.0.0.1")
	mustRegister(t, group, "up-2", "10.0.0.2")
	first := mustFailure(t, group, "up-1", 1)
	first.Scanned = 0
	if first != (impl.EjectReport{ID: "up-1", Generation: 1, Failures: 1, Ejected: false, Candidates: 2, Revision: 3}) {
		t.Fatalf("ReportFailure(up-1) = %+v, want one failure below the threshold", first)
	}
	second := mustFailure(t, group, "up-1", 1)
	second.Scanned = 0
	if second != (impl.EjectReport{ID: "up-1", Generation: 1, Failures: 2, Ejected: false, Candidates: 2, Revision: 4}) {
		t.Fatalf("ReportFailure(up-1) again = %+v, want two failures below the threshold", second)
	}
	third := mustFailure(t, group, "up-1", 1)
	third.Scanned = 0
	if third != (impl.EjectReport{ID: "up-1", Generation: 1, Failures: 3, Ejected: true, Candidates: 1, Revision: 5}) {
		t.Fatalf("ReportFailure(up-1) at the threshold = %+v, want the upstream ejected", third)
	}
	wantIDs(t, "Candidates()", group.Candidates(), []string{"up-2"})
	wantIDs(t, "Ejected()", group.Ejected(), []string{"up-1"})
	if view, ok := group.Upstream("up-1"); !ok || !view.Ejected || view.Healthy || view.Failures != 3 {
		t.Fatalf("Upstream(up-1) = %+v/%v, want the ejected instance", view, ok)
	}
	if got, ok := group.FailureCount("up-1"); !ok || got != 3 {
		t.Fatalf("FailureCount(up-1) = %d/%v, want 3", got, ok)
	}
	healthy, err := group.ReportSuccess("up-2", 1)
	if err != nil {
		t.Fatalf("ReportSuccess(up-2): %v", err)
	}
	healthy.Scanned = 0
	if healthy != (impl.HealthReport{ID: "up-2", Generation: 1, Failures: 0, Restored: false, Candidates: 1, Revision: 6}) {
		t.Fatalf("ReportSuccess(up-2) = %+v, want the counter cleared without a restore", healthy)
	}
	if got := group.Stats().Failures; got != 3 {
		t.Fatalf("Stats().Failures = %d, want 3", got)
	}
	if got := group.Stats().Ejects; got != 1 {
		t.Fatalf("Stats().Ejects = %d, want 1", got)
	}
	if err := group.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRouteAndForwardUseCandidates(t *testing.T) {
	group := newGroup(t)
	mustRegister(t, group, "up-1", "10.0.0.1")
	mustRegister(t, group, "up-2", "10.0.0.2")
	mustRegister(t, group, "up-3", "10.0.0.3")
	route := mustRoute(t, group)
	if route.Chosen != "up-1" || route.Address != "10.0.0.1" || route.Generation != 1 || route.Revision != 3 {
		t.Fatalf("Route() = %+v, want the smallest candidate at revision 3", route)
	}
	wantIDs(t, "Route().Candidates", route.Candidates, []string{"up-1", "up-2", "up-3"})
	forward := mustForward(t, group, "up-2", 1)
	forward.Scanned = 0
	if forward != (impl.ForwardReceipt{ID: "up-2", Address: "10.0.0.2", Generation: 1, Candidates: 3, Revision: 4}) {
		t.Fatalf("Forward(up-2) = %+v, want one accepted forward at revision 4", forward)
	}
	mustForward(t, group, "up-1", 1)
	if view, ok := group.Upstream("up-2"); !ok || view.Forwarded != 1 {
		t.Fatalf("Upstream(up-2) = %+v/%v, want one forwarded request", view, ok)
	}
	again := mustRoute(t, group)
	if again.Chosen != "up-1" || again.Revision != 5 {
		t.Fatalf("Route() again = %+v, want the routing decision to leave the revision at 5", again)
	}
	stats := group.Stats()
	if stats.Routes != 2 || stats.Forwards != 2 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want two routes and two forwards", stats)
	}
	if got := group.Summary(); got != (impl.Summary{Upstreams: 3, Candidates: 3, Ejected: 0, Observations: 0, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want three candidates at revision 5", got)
	}
	if err := group.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRemoveAndReRegisterAdvancesGeneration(t *testing.T) {
	group := newGroup(t)
	mustRegister(t, group, "up-1", "10.0.0.1")
	mustRegister(t, group, "up-2", "10.0.0.2")
	removed, err := group.RemoveUpstream("up-2", 1)
	if err != nil {
		t.Fatalf("RemoveUpstream(up-2): %v", err)
	}
	if removed != (impl.RemoveReport{ID: "up-2", Generation: 1, Candidates: 1, Revision: 3}) {
		t.Fatalf("RemoveUpstream(up-2) = %+v, want one remaining candidate", removed)
	}
	if view, ok := group.Upstream("up-2"); ok || view.ID != "" {
		t.Fatalf("Upstream(up-2) after removal = %+v/%v, want an unknown upstream", view, ok)
	}
	wantIDs(t, "Candidates() after removal", group.Candidates(), []string{"up-1"})
	back := mustRegister(t, group, "up-2", "10.0.0.22")
	if back != (impl.UpstreamView{
		ID: "up-2", Address: "10.0.0.22", Generation: 2, Healthy: true, Ejected: false, Failures: 0, Forwarded: 0, Revision: 4,
	}) {
		t.Fatalf("RegisterUpstream(up-2) again = %+v, want generation 2 with a clean record", back)
	}
	wantIDs(t, "Candidates() after re-registration", group.Candidates(), []string{"up-1", "up-2"})
	stats := group.Stats()
	if stats.Registered != 3 || stats.Removed != 1 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want three registrations and one removal", stats)
	}
	if err := group.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectEmptyUnknownAndDuplicateUpstreams(t *testing.T) {
	group := newGroup(t)
	if _, err := group.RegisterUpstream(impl.UpstreamSpec{ID: "", Address: "10.0.0.1"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterUpstream with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := group.RegisterUpstream(impl.UpstreamSpec{ID: "up-1", Address: ""}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterUpstream with an empty address = %v, want ErrArgument", err)
	}
	mustRegister(t, group, "up-1", "10.0.0.1")
	if _, err := group.RegisterUpstream(impl.UpstreamSpec{ID: "up-1", Address: "10.0.0.9"}); !errors.Is(err, impl.ErrDuplicateUpstream) {
		t.Fatalf("repeated RegisterUpstream = %v, want ErrDuplicateUpstream", err)
	}
	if _, err := group.ReportFailure("", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ReportFailure with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := group.ReportFailure("ghost", 1); !errors.Is(err, impl.ErrUnknownUpstream) {
		t.Fatalf("ReportFailure for an unknown upstream = %v, want ErrUnknownUpstream", err)
	}
	if _, err := group.ReportFailure("up-1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ReportFailure at generation zero = %v, want ErrArgument", err)
	}
	if _, err := group.Forward("ghost", 1); !errors.Is(err, impl.ErrUnknownUpstream) {
		t.Fatalf("Forward for an unknown upstream = %v, want ErrUnknownUpstream", err)
	}
	if _, err := group.RemoveUpstream("ghost", 1); !errors.Is(err, impl.ErrUnknownUpstream) {
		t.Fatalf("RemoveUpstream for an unknown upstream = %v, want ErrUnknownUpstream", err)
	}
	if got := group.Stats().Rejected; got != 8 {
		t.Fatalf("Stats().Rejected = %d, want 8", got)
	}
	if got := group.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want rejected writes to leave it at 1", got)
	}
	if err := group.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectForwardToEjectedUpstream(t *testing.T) {
	group := newGroup(t)
	mustRegister(t, group, "up-1", "10.0.0.1")
	mustRegister(t, group, "up-2", "10.0.0.2")
	mustRegister(t, group, "up-3", "10.0.0.3")
	mustFailure(t, group, "up-2", 1)
	mustFailure(t, group, "up-2", 1)
	ejected := mustFailure(t, group, "up-2", 1)
	if !ejected.Ejected || ejected.Candidates != 2 {
		t.Fatalf("ReportFailure(up-2) at the threshold = %+v, want an ejection with two candidates", ejected)
	}
	if _, err := group.Forward("up-2", 1); !errors.Is(err, impl.ErrEjected) {
		t.Fatalf("Forward to an ejected upstream = %v, want ErrEjected", err)
	}
	mustForward(t, group, "up-1", 1)
	mustForward(t, group, "up-3", 1)
	wantIDs(t, "Candidates()", group.Candidates(), []string{"up-1", "up-3"})
	wantIDs(t, "Ejected()", group.Ejected(), []string{"up-2"})
	stats := group.Stats()
	if stats.Forwards != 2 || stats.Rejected != 1 || stats.Ejects != 1 {
		t.Fatalf("Stats() = %+v, want two forwards and one rejection", stats)
	}
	if err := group.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedProbeAndRemoval(t *testing.T) {
	empty := newGroup(t)
	if _, err := empty.Route(); !errors.Is(err, impl.ErrNoCandidate) {
		t.Fatalf("Route() without upstreams = %v, want ErrNoCandidate", err)
	}
	group := newGroup(t)
	mustRegister(t, group, "up-1", "10.0.0.1")
	if _, err := group.Probe("", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Probe with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := group.Probe("ghost", 1); !errors.Is(err, impl.ErrUnknownUpstream) {
		t.Fatalf("Probe for an unknown upstream = %v, want ErrUnknownUpstream", err)
	}
	if _, err := group.RemoveUpstream("", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RemoveUpstream with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := group.RemoveUpstream("ghost", 1); !errors.Is(err, impl.ErrUnknownUpstream) {
		t.Fatalf("RemoveUpstream for an unknown upstream = %v, want ErrUnknownUpstream", err)
	}
	if route := mustRoute(t, group); route.Chosen != "up-1" {
		t.Fatalf("Route() = %+v, want the only upstream", route)
	}
	stats := group.Stats()
	if stats.Rejected != 5 || stats.Routes != 1 || stats.Upstreams != 1 {
		t.Fatalf("Stats() = %+v, want five rejections and one route", stats)
	}
	if got := group.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	if err := group.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestUpstreamSlotQuota(t *testing.T) {
	cfg := impl.Config{
		MaxUpstreams:     2,
		FailureThreshold: 2,
		MaxHistory:       4,
		ExpireBatch:      2,
		MaxScan:          16,
	}
	group := impl.NewUpstreamHealthEject(cfg)
	mustRegister(t, group, "up-1", "10.0.0.1")
	mustRegister(t, group, "up-2", "10.0.0.2")
	if _, err := group.RegisterUpstream(impl.UpstreamSpec{ID: "up-3", Address: "10.0.0.3"}); !errors.Is(err, impl.ErrUpstreamLimit) {
		t.Fatalf("RegisterUpstream past the cap = %v, want ErrUpstreamLimit", err)
	}
	mustFailure(t, group, "up-1", 1)
	mustFailure(t, group, "up-1", 1)
	if _, err := group.RegisterUpstream(impl.UpstreamSpec{ID: "up-3", Address: "10.0.0.3"}); !errors.Is(err, impl.ErrUpstreamLimit) {
		t.Fatalf("RegisterUpstream past the cap with an ejected upstream = %v, want ErrUpstreamLimit", err)
	}
	wantIDs(t, "Candidates()", group.Candidates(), []string{"up-2"})
	if _, err := group.RemoveUpstream("up-1", 1); err != nil {
		t.Fatalf("RemoveUpstream(up-1): %v", err)
	}
	if _, err := group.RegisterUpstream(impl.UpstreamSpec{ID: "up-3", Address: "10.0.0.3"}); err != nil {
		t.Fatalf("RegisterUpstream after a removal: %v", err)
	}
	stats := group.Stats()
	if stats.Registered != 3 || stats.Removed != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want three registrations, one removal and two rejections", stats)
	}
	if got := group.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := group.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestExpireBatchesObservationHistory(t *testing.T) {
	cfg := impl.Config{
		MaxUpstreams:     4,
		FailureThreshold: 3,
		MaxHistory:       2,
		ExpireBatch:      1,
		MaxScan:          16,
	}
	group := impl.NewUpstreamHealthEject(cfg)
	mustRegister(t, group, "up-1", "10.0.0.1")
	for i := 0; i < 4; i++ {
		mustFailure(t, group, "up-1", 1)
	}
	if got := group.Summary().Observations; got != 4 {
		t.Fatalf("Summary().Observations = %d, want 4", got)
	}
	first, err := group.Expire()
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	checkScanned(t, first.Scanned, cfg.MaxScan)
	first.Scanned = 0
	if first != (impl.ExpireReport{Dropped: 1, Tombstones: 0, Observations: 3, Revision: 6}) {
		t.Fatalf("Expire() = %+v, want one observation dropped at revision 6", first)
	}
	second, err := group.Expire()
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	second.Scanned = 0
	if second != (impl.ExpireReport{Dropped: 1, Tombstones: 0, Observations: 2, Revision: 7}) {
		t.Fatalf("Expire() again = %+v, want another observation dropped", second)
	}
	third, err := group.Expire()
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	third.Scanned = 0
	if third != (impl.ExpireReport{Dropped: 0, Tombstones: 0, Observations: 2, Revision: 7}) {
		t.Fatalf("Expire() without work = %+v, want the revision untouched", third)
	}
	if _, err := group.RemoveUpstream("up-1", 1); err != nil {
		t.Fatalf("RemoveUpstream(up-1): %v", err)
	}
	last, err := group.Expire()
	if err != nil {
		t.Fatalf("Expire after removal: %v", err)
	}
	checkScanned(t, last.Scanned, cfg.MaxScan)
	last.Scanned = 0
	if last != (impl.ExpireReport{Dropped: 0, Tombstones: 1, Observations: 0, Revision: 9}) {
		t.Fatalf("Expire() after removal = %+v, want the eject-index tombstone retired", last)
	}
	if got := group.Stats().Expired; got != 3 {
		t.Fatalf("Stats().Expired = %d, want 3", got)
	}
	if err := group.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestOperationScanBudget(t *testing.T) {
	group := newGroup(t)
	for i := 1; i <= 4; i++ {
		mustRegister(t, group, fmtID(i), fmtAddr(i))
	}
	mustFailure(t, group, "up-1", 1)
	mustFailure(t, group, "up-1", 1)
	route := mustRoute(t, group)
	if route.Scanned < 1 || route.Scanned > 4 {
		t.Fatalf("Route().Scanned = %d, want between 1 and 4", route.Scanned)
	}
	mustForward(t, group, "up-2", 1)
	expire, err := group.Expire()
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	checkScanned(t, expire.Scanned, group.Config().MaxScan)
	if got := group.Stats().Scanned; got < 1 || got > group.Config().MaxScan {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", got, group.Config().MaxScan)
	}
	if err := group.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsLedger(t *testing.T) {
	source := newGroup(t)
	mustRegister(t, source, "up-1", "10.0.0.1")
	mustRegister(t, source, "up-2", "10.0.0.2")
	mustRegister(t, source, "up-3", "10.0.0.3")
	mustFailure(t, source, "up-2", 1)
	mustFailure(t, source, "up-2", 1)
	if _, err := source.RemoveUpstream("up-3", 1); err != nil {
		t.Fatalf("RemoveUpstream(up-3): %v", err)
	}
	mustRegister(t, source, "up-3", "10.0.0.33")
	if _, err := source.Route(); err != nil {
		t.Fatalf("Route: %v", err)
	}
	mustForward(t, source, "up-2", 1)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewUpstreamHealthEject(impl.Config{
		MaxUpstreams:     12,
		FailureThreshold: 5,
		MaxHistory:       6,
		ExpireBatch:      4,
		MaxScan:          32,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 8 {
		t.Fatalf("Generation() after restore = %d, want 8", got)
	}
	wantIDs(t, "Candidates() after restore", fresh.Candidates(), []string{"up-1", "up-2", "up-3"})
	wantIDs(t, "Ejected() after restore", fresh.Ejected(), nil)
	if view, ok := fresh.Upstream("up-3"); !ok || view.Generation != 2 || view.Address != "10.0.0.33" {
		t.Fatalf("Upstream(up-3) after restore = %+v/%v, want generation 2", view, ok)
	}
	if got, ok := fresh.FailureCount("up-2"); !ok || got != 2 {
		t.Fatalf("FailureCount(up-2) after restore = %d/%v, want 2", got, ok)
	}
	stats := fresh.Stats()
	if stats.Registered != 4 || stats.Removed != 1 || stats.Failures != 2 || stats.Routes != 1 ||
		stats.Forwards != 1 || stats.Restores != 1 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	if got := fresh.Summary(); got != (impl.Summary{Upstreams: 3, Candidates: 3, Ejected: 0, Observations: 2, Revision: 8}) {
		t.Fatalf("Summary() after restore = %+v, want the snapshot shape", got)
	}
	if _, err := fresh.Route(); err != nil {
		t.Fatalf("Route() after restore: %v", err)
	}
	mustForward(t, fresh, "up-3", 2)
	if got := fresh.Generation(); got != 9 {
		t.Fatalf("Generation() after one more forward = %d, want 9", got)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-health-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := fresh.Upstream("up-3"); !ok || view.Generation != 2 {
			t.Fatalf("Upstream(up-3) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := fresh.Generation(); got != 9 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 9", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelObservationsOnDistinctUpstreams(t *testing.T) {
	group := newGroup(t)
	for i := 1; i <= 6; i++ {
		mustRegister(t, group, fmtID(i), fmtAddr(i))
	}
	var wg sync.WaitGroup
	failures := make(chan error, 6)
	for i := 1; i <= 3; i++ {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if _, err := group.ReportFailure(id, 1); err != nil {
				failures <- err
			}
		}(fmtID(i))
	}
	for i := 4; i <= 6; i++ {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if _, err := group.Forward(id, 1); err != nil {
				failures <- err
			}
		}(fmtID(i))
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel observation: %v", err)
	}
	for i := 1; i <= 3; i++ {
		if got, ok := group.FailureCount(fmtID(i)); !ok || got != 1 {
			t.Fatalf("FailureCount(%s) = %d/%v, want 1", fmtID(i), got, ok)
		}
	}
	for i := 4; i <= 6; i++ {
		if view, ok := group.Upstream(fmtID(i)); !ok || view.Forwarded != 1 {
			t.Fatalf("Upstream(%s) = %+v/%v, want one forward", fmtID(i), view, ok)
		}
	}
	stats := group.Stats()
	if stats.Failures != 3 || stats.Forwards != 3 || stats.Rejected != 0 || stats.Candidates != 6 {
		t.Fatalf("Stats() = %+v, want six parallel observations", stats)
	}
	if got := group.Generation(); got != 12 {
		t.Fatalf("Generation() = %d, want 12", got)
	}
	if err := group.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
