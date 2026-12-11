package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-infra-multicast-group-membership"
)

func testFilterLimits() impl.FilterLimits {
	return impl.FilterLimits{
		MaxGroups:           8,
		MaxPortsPerGroup:    6,
		MaxSourcesPerPort:   4,
		MaxMemberships:      24,
		AgingWindow:         500,
		MaxComparePerLookup: 64,
	}
}

func declareTestGroup(t *testing.T, m *impl.MulticastFilterTable, groupID string, upstream int, now int64) impl.GroupView {
	t.Helper()
	view, err := m.DeclareGroup(groupID, upstream, 1, now)
	if err != nil {
		t.Fatalf("DeclareGroup(%q,%d) failed: %v", groupID, upstream, err)
	}
	return view
}

func reportTestPort(t *testing.T, m *impl.MulticastFilterTable, groupID string, port int, mode string, sources []string, now int64) impl.PortView {
	t.Helper()
	view, err := m.Report(groupID, port, mode, sources, 1, now)
	if err != nil {
		t.Fatalf("Report(%q,%d,%q) failed: %v", groupID, port, mode, err)
	}
	return view
}

func containsSource(sources []string, want string) bool {
	for _, source := range sources {
		if source == want {
			return true
		}
	}
	return false
}

func containsPort(ports []int, want int) bool {
	for _, port := range ports {
		if port == want {
			return true
		}
	}
	return false
}

func TestRebindAdoptsFilterLimits(t *testing.T) {
	m := impl.NewMulticastFilterTable(testFilterLimits())
	next := impl.FilterLimits{
		MaxGroups:           12,
		MaxPortsPerGroup:    10,
		MaxSourcesPerPort:   8,
		MaxMemberships:      48,
		AgingWindow:         900,
		MaxComparePerLookup: 128,
	}
	if err := m.Rebind(next); err != nil {
		t.Fatalf("Rebind failed: %v", err)
	}
	if got := m.Limits(); got != next {
		t.Fatalf("Limits() = %+v, want %+v", got, next)
	}
	if stats := m.Stats(); stats.Groups != 0 || stats.Ports != 0 || stats.Reports != 0 {
		t.Fatalf("Stats() = %+v, want an empty table", stats)
	}
}

func TestRebindRejectsInvalidLimits(t *testing.T) {
	m := impl.NewMulticastFilterTable(testFilterLimits())
	base := testFilterLimits()
	cases := []impl.FilterLimits{
		{MaxGroups: 0, MaxPortsPerGroup: 4, MaxSourcesPerPort: 2, MaxMemberships: 8, AgingWindow: 100, MaxComparePerLookup: 8},
		{MaxGroups: 2, MaxPortsPerGroup: 0, MaxSourcesPerPort: 2, MaxMemberships: 8, AgingWindow: 100, MaxComparePerLookup: 8},
		{MaxGroups: 2, MaxPortsPerGroup: 4, MaxSourcesPerPort: 0, MaxMemberships: 8, AgingWindow: 100, MaxComparePerLookup: 8},
		{MaxGroups: 2, MaxPortsPerGroup: 4, MaxSourcesPerPort: 2, MaxMemberships: 0, AgingWindow: 100, MaxComparePerLookup: 8},
		{MaxGroups: 2, MaxPortsPerGroup: 4, MaxSourcesPerPort: 2, MaxMemberships: 8, AgingWindow: 0, MaxComparePerLookup: 8},
		{MaxGroups: 2, MaxPortsPerGroup: 4, MaxSourcesPerPort: 2, MaxMemberships: 8, AgingWindow: 100, MaxComparePerLookup: 0},
	}
	for i, cfg := range cases {
		if err := m.Rebind(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: Rebind(%+v) error = %v, want ErrInvalidArgument", i, cfg, err)
		}
	}
	if got := m.Limits(); got != base {
		t.Fatalf("Limits() after rejected bounds = %+v, want %+v", got, base)
	}
}

func TestFreshTableStartsAtFirstEpoch(t *testing.T) {
	m := impl.NewMulticastFilterTable(testFilterLimits())
	if epoch := m.Epoch(); epoch != 1 {
		t.Fatalf("Epoch() = %d, want 1 for a fresh table", epoch)
	}
	if count := m.GroupCount(); count != 0 {
		t.Fatalf("GroupCount() = %d, want 0", count)
	}
	if querier := m.Querier(); querier != 0 {
		t.Fatalf("Querier() = %d, want 0", querier)
	}
	if stats := m.Stats(); stats.Groups != 0 || stats.Reports != 0 || stats.Expired != 0 {
		t.Fatalf("Stats() = %+v, want empty counters", stats)
	}
	if _, ok := m.GroupOf("239.0.0.1"); ok {
		t.Fatal("GroupOf reports an undeclared group")
	}
}

func TestDeclareGroupRegistersUpstream(t *testing.T) {
	m := impl.NewMulticastFilterTable(testFilterLimits())
	view := declareTestGroup(t, m, "239.1.1.1", 0, 100)
	if view.GroupID != "239.1.1.1" || view.Upstream != 0 || view.State != impl.GroupLive {
		t.Fatalf("DeclareGroup = %+v, want a live group with upstream port 0", view)
	}
	if view.Ports != 0 || view.Epoch != 1 || view.UpdatedAt != 100 {
		t.Fatalf("DeclareGroup = %+v, want no ports, epoch 1 and the declaration time", view)
	}
	stored, ok := m.GroupOf("239.1.1.1")
	if !ok || stored.State != impl.GroupLive || stored.Upstream != 0 {
		t.Fatalf("GroupOf = %+v/%v, want the declared group", stored, ok)
	}
	if groups := m.Groups(); len(groups) != 1 || groups[0] != "239.1.1.1" {
		t.Fatalf("Groups() = %+v, want the declared group", groups)
	}
	if count := m.GroupCount(); count != 1 {
		t.Fatalf("GroupCount() = %d, want 1", count)
	}
	if stats := m.Stats(); stats.Groups != 1 || stats.Live != 1 {
		t.Fatalf("Stats() = %+v, want one live group", stats)
	}
}

func TestReportIncludeFiltersSources(t *testing.T) {
	m := impl.NewMulticastFilterTable(testFilterLimits())
	declareTestGroup(t, m, "239.1.1.1", 0, 100)
	view := reportTestPort(t, m, "239.1.1.1", 3, impl.ModeInclude, []string{"10.0.0.1", "10.0.0.2"}, 500)
	if view.GroupID != "239.1.1.1" || view.Port != 3 || view.Mode != impl.ModeInclude {
		t.Fatalf("Report = %+v, want an include filter on port 3", view)
	}
	if view.State != impl.PortForwarding || view.Epoch != 1 || view.SeenAt != 500 {
		t.Fatalf("Report = %+v, want a forwarding filter seen at 500", view)
	}
	if len(view.Sources) != 2 || !containsSource(view.Sources, "10.0.0.1") || !containsSource(view.Sources, "10.0.0.2") {
		t.Fatalf("Report sources = %+v, want both reported sources", view.Sources)
	}
	stored, ok := m.PortStateOf("239.1.1.1", 3)
	if !ok || stored.Mode != impl.ModeInclude || stored.State != impl.PortForwarding {
		t.Fatalf("PortStateOf = %+v/%v, want the stored filter", stored, ok)
	}
	if mode, ok := m.ModeOf("239.1.1.1", 3); !ok || mode != impl.ModeInclude {
		t.Fatalf("ModeOf = %q/%v, want include", mode, ok)
	}
	if sources := m.SourcesOf("239.1.1.1", 3); len(sources) != 2 {
		t.Fatalf("SourcesOf = %+v, want two sources", sources)
	}
	if ports := m.PortsOf("239.1.1.1"); len(ports) != 1 || ports[0] != 3 {
		t.Fatalf("PortsOf = %+v, want port 3", ports)
	}
	if groups := m.GroupsOfPort(3); len(groups) != 1 || groups[0] != "239.1.1.1" {
		t.Fatalf("GroupsOfPort(3) = %+v, want the group", groups)
	}
	if count := m.MemberCount("239.1.1.1"); count != 1 {
		t.Fatalf("MemberCount = %d, want 1", count)
	}
	if count := m.ForwardingCount("239.1.1.1"); count != 1 {
		t.Fatalf("ForwardingCount = %d, want 1", count)
	}
	if err := m.ValidateTable(); err != nil {
		t.Fatalf("ValidateTable failed: %v", err)
	}
	if stats := m.Stats(); stats.Ports != 1 || stats.Forwarding != 1 || stats.Reports != 1 {
		t.Fatalf("Stats() = %+v, want one forwarding report", stats)
	}
}

func TestBlockSourcesRemovesAllowedSource(t *testing.T) {
	m := impl.NewMulticastFilterTable(testFilterLimits())
	declareTestGroup(t, m, "239.1.1.1", 0, 100)
	reportTestPort(t, m, "239.1.1.1", 3, impl.ModeInclude, []string{"10.0.0.1", "10.0.0.2"}, 500)
	view, err := m.BlockSources("239.1.1.1", 3, []string{"10.0.0.1"}, 1, 600)
	if err != nil {
		t.Fatalf("BlockSources failed: %v", err)
	}
	if view.Mode != impl.ModeInclude || view.State != impl.PortForwarding || view.SeenAt != 600 {
		t.Fatalf("BlockSources = %+v, want the refreshed include filter", view)
	}
	sources := m.SourcesOf("239.1.1.1", 3)
	if containsSource(sources, "10.0.0.1") || !containsSource(sources, "10.0.0.2") {
		t.Fatalf("SourcesOf = %+v, want 10.0.0.1 blocked and 10.0.0.2 kept", sources)
	}
	blocked, err := m.Forward("239.1.1.1", "10.0.0.1")
	if err != nil {
		t.Fatalf("Forward failed: %v", err)
	}
	if len(blocked.Ports) != 0 || !blocked.Filtered {
		t.Fatalf("Forward of the blocked source = %+v, want no port and a filter match", blocked)
	}
	allowed, err := m.Forward("239.1.1.1", "10.0.0.2")
	if err != nil {
		t.Fatalf("Forward failed: %v", err)
	}
	if len(allowed.Ports) != 1 || allowed.Ports[0] != 3 {
		t.Fatalf("Forward of the allowed source = %+v, want port 3", allowed)
	}
	if stats := m.Stats(); stats.Blocks != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one block and no rejection", stats)
	}
}

func TestForwardHonoursFilters(t *testing.T) {
	m := impl.NewMulticastFilterTable(testFilterLimits())
	declareTestGroup(t, m, "239.2.2.2", 0, 100)
	reportTestPort(t, m, "239.2.2.2", 3, impl.ModeInclude, []string{"10.1.1.1"}, 200)
	reportTestPort(t, m, "239.2.2.2", 4, impl.ModeExclude, []string{"10.1.1.9"}, 200)
	reportTestPort(t, m, "239.2.2.2", 5, impl.ModeInclude, []string{"10.1.1.9"}, 200)
	first, err := m.Forward("239.2.2.2", "10.1.1.1")
	if err != nil {
		t.Fatalf("Forward failed: %v", err)
	}
	if len(first.Ports) != 2 || !containsPort(first.Ports, 3) || !containsPort(first.Ports, 4) {
		t.Fatalf("Forward(10.1.1.1) = %+v, want ports 3 and 4", first)
	}
	if first.Compared != 3 || first.Filtered {
		t.Fatalf("Forward(10.1.1.1) = %+v, want three compared filters and no source blocked", first)
	}
	second, err := m.Forward("239.2.2.2", "10.1.1.9")
	if err != nil {
		t.Fatalf("Forward failed: %v", err)
	}
	if len(second.Ports) != 1 || second.Ports[0] != 5 {
		t.Fatalf("Forward(10.1.1.9) = %+v, want only port 5", second)
	}
	if second.Compared != 3 || !second.Filtered {
		t.Fatalf("Forward(10.1.1.9) = %+v, want three compared filters and a filtered source", second)
	}
	if compares := m.Stats().Compares; compares != 6 {
		t.Fatalf("Stats().Compares = %d, want 6 for two lookups over three filters", compares)
	}
}

func TestExpirePrunesStalePorts(t *testing.T) {
	m := impl.NewMulticastFilterTable(testFilterLimits())
	declareTestGroup(t, m, "239.3.3.3", 0, 100)
	reportTestPort(t, m, "239.3.3.3", 3, impl.ModeInclude, []string{"10.3.0.1"}, 1000)
	reportTestPort(t, m, "239.3.3.3", 4, impl.ModeInclude, []string{"10.3.0.2"}, 1200)
	pruned, err := m.Expire(1600)
	if err != nil {
		t.Fatalf("Expire failed: %v", err)
	}
	if len(pruned) != 1 || pruned[0].Port != 3 || pruned[0].State != impl.PortPruned {
		t.Fatalf("Expire = %+v, want only port 3 pruned", pruned)
	}
	if ports := m.PortsOf("239.3.3.3"); len(ports) != 1 || ports[0] != 4 {
		t.Fatalf("PortsOf = %+v, want only port 4 after aging", ports)
	}
	if groups := m.GroupsOfPort(3); len(groups) != 0 {
		t.Fatalf("GroupsOfPort(3) = %+v, want the reverse index cleared", groups)
	}
	if count := m.MemberCount("239.3.3.3"); count != 1 {
		t.Fatalf("MemberCount = %d, want 1", count)
	}
	if stats := m.Stats(); stats.Expired != 1 || stats.Pruned != 1 {
		t.Fatalf("Stats() = %+v, want one expired membership", stats)
	}
	pruned, err = m.Expire(5000)
	if err != nil {
		t.Fatalf("Expire failed: %v", err)
	}
	if len(pruned) != 1 || pruned[0].Port != 4 {
		t.Fatalf("second Expire = %+v, want only port 4 pruned", pruned)
	}
	group, ok := m.GroupOf("239.3.3.3")
	if !ok || group.State != impl.GroupDormant || group.Ports != 0 {
		t.Fatalf("GroupOf = %+v/%v, want a dormant group without ports", group, ok)
	}
	if count := m.ForwardingCount("239.3.3.3"); count != 0 {
		t.Fatalf("ForwardingCount = %d, want 0", count)
	}
}

func TestDeclareDuplicateGroupRejected(t *testing.T) {
	m := impl.NewMulticastFilterTable(testFilterLimits())
	declareTestGroup(t, m, "239.4.4.4", 0, 100)
	if _, err := m.DeclareGroup("239.4.4.4", 0, 1, 200); !errors.Is(err, impl.ErrGroupExists) {
		t.Fatalf("duplicate declaration error = %v, want ErrGroupExists", err)
	}
	if count := m.GroupCount(); count != 1 {
		t.Fatalf("GroupCount() = %d, want 1", count)
	}
}

func TestReportOnUpstreamPortRejected(t *testing.T) {
	m := impl.NewMulticastFilterTable(testFilterLimits())
	declareTestGroup(t, m, "239.5.5.5", 5, 100)
	if _, err := m.Report("239.5.5.5", 5, impl.ModeInclude, []string{"10.5.0.1"}, 1, 200); !errors.Is(err, impl.ErrUpstreamReport) {
		t.Fatalf("report on the upstream port error = %v, want ErrUpstreamReport", err)
	}
	if count := m.MemberCount("239.5.5.5"); count != 0 {
		t.Fatalf("MemberCount = %d, want no downstream filter", count)
	}
}

func TestReportUnknownGroupRejected(t *testing.T) {
	m := impl.NewMulticastFilterTable(testFilterLimits())
	if _, err := m.Report("239.6.6.6", 3, impl.ModeInclude, []string{"10.6.0.1"}, 1, 200); !errors.Is(err, impl.ErrGroupNotFound) {
		t.Fatalf("report on an undeclared group error = %v, want ErrGroupNotFound", err)
	}
	if count := m.GroupCount(); count != 0 {
		t.Fatalf("GroupCount() = %d, want 0", count)
	}
}

func TestReportRejectsUnknownMode(t *testing.T) {
	m := impl.NewMulticastFilterTable(testFilterLimits())
	declareTestGroup(t, m, "239.7.7.7", 0, 100)
	if _, err := m.Report("239.7.7.7", 3, "all", []string{"10.7.0.1"}, 1, 200); !errors.Is(err, impl.ErrUnknownMode) {
		t.Fatalf("report with an unknown mode error = %v, want ErrUnknownMode", err)
	}
	if count := m.MemberCount("239.7.7.7"); count != 0 {
		t.Fatalf("MemberCount = %d, want no filter after the rejected mode", count)
	}
}

func TestReportRejectsStaleEpoch(t *testing.T) {
	m := impl.NewMulticastFilterTable(testFilterLimits())
	declareTestGroup(t, m, "239.8.8.8", 0, 100)
	next, err := m.AdvanceEpoch()
	if err != nil {
		t.Fatalf("AdvanceEpoch failed: %v", err)
	}
	if next != 2 || m.Epoch() != 2 {
		t.Fatalf("epoch = %d, want 2 after the advance", next)
	}
	if _, err := m.Report("239.8.8.8", 3, impl.ModeInclude, []string{"10.8.0.1"}, 1, 200); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("report from the previous epoch error = %v, want ErrStaleEpoch", err)
	}
	if _, err := m.Report("239.8.8.8", 3, impl.ModeInclude, []string{"10.8.0.1"}, 2, 200); err != nil {
		t.Fatalf("report at the current epoch failed: %v", err)
	}
}

func TestGroupQuotaEnforced(t *testing.T) {
	cfg := testFilterLimits()
	cfg.MaxGroups = 2
	m := impl.NewMulticastFilterTable(cfg)
	declareTestGroup(t, m, "239.9.0.1", 0, 100)
	declareTestGroup(t, m, "239.9.0.2", 0, 100)
	if _, err := m.DeclareGroup("239.9.0.3", 0, 1, 100); !errors.Is(err, impl.ErrGroupCap) {
		t.Fatalf("group over capacity error = %v, want ErrGroupCap", err)
	}
	if count := m.GroupCount(); count != 2 {
		t.Fatalf("GroupCount() = %d, want 2", count)
	}
}

func TestSourceQuotaEnforced(t *testing.T) {
	cfg := testFilterLimits()
	cfg.MaxSourcesPerPort = 2
	m := impl.NewMulticastFilterTable(cfg)
	declareTestGroup(t, m, "239.9.1.1", 0, 100)
	reportTestPort(t, m, "239.9.1.1", 3, impl.ModeInclude, []string{"10.9.0.1", "10.9.0.2"}, 200)
	if _, err := m.Report("239.9.1.1", 3, impl.ModeInclude, []string{"10.9.0.1", "10.9.0.2", "10.9.0.3"}, 1, 300); !errors.Is(err, impl.ErrSourceCap) {
		t.Fatalf("source over capacity error = %v, want ErrSourceCap", err)
	}
	if sources := m.SourcesOf("239.9.1.1", 3); len(sources) != 2 {
		t.Fatalf("SourcesOf = %+v, want the previous two sources", sources)
	}
}

func TestExportLoadRoundTripKeepsFilters(t *testing.T) {
	m := impl.NewMulticastFilterTable(testFilterLimits())
	declareTestGroup(t, m, "239.10.0.1", 0, 100)
	reportTestPort(t, m, "239.10.0.1", 3, impl.ModeInclude, []string{"10.10.0.1"}, 200)
	if _, err := m.BlockSources("239.10.0.1", 3, []string{"10.10.0.1"}, 1, 300); err != nil {
		t.Fatalf("BlockSources failed: %v", err)
	}
	data, err := m.ExportTable()
	if err != nil {
		t.Fatalf("ExportTable failed: %v", err)
	}
	loaded := impl.NewMulticastFilterTable(testFilterLimits())
	if err := loaded.LoadTable(data); err != nil {
		t.Fatalf("LoadTable failed: %v", err)
	}
	if epoch := loaded.Epoch(); epoch != 1 {
		t.Fatalf("restored Epoch() = %d, want 1", epoch)
	}
	view, err := loaded.Forward("239.10.0.1", "10.10.0.1")
	if err != nil {
		t.Fatalf("Forward after load failed: %v", err)
	}
	if len(view.Ports) != 0 || !view.Filtered {
		t.Fatalf("Forward after load = %+v, want the blocked source filtered", view)
	}
	if mode, ok := loaded.ModeOf("239.10.0.1", 3); !ok || mode != impl.ModeInclude {
		t.Fatalf("restored ModeOf = %q/%v, want include", mode, ok)
	}
	if groups := loaded.GroupsOfPort(3); len(groups) != 1 || groups[0] != "239.10.0.1" {
		t.Fatalf("restored GroupsOfPort = %+v, want the reverse index", groups)
	}
	if err := loaded.LoadTable(nil); !errors.Is(err, impl.ErrBadTable) {
		t.Fatalf("nil archive error = %v, want ErrBadTable", err)
	}
	if count := loaded.GroupCount(); count != 1 {
		t.Fatalf("GroupCount() after a malformed archive = %d, want 1", count)
	}
}

func TestConcurrentDifferentGroupsReport(t *testing.T) {
	cfg := testFilterLimits()
	cfg.MaxGroups = 16
	m := impl.NewMulticastFilterTable(cfg)
	const workers = 8
	for i := 0; i < workers; i++ {
		declareTestGroup(t, m, fmt.Sprintf("239.20.0.%d", i), 0, 100)
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = m.Report(fmt.Sprintf("239.20.0.%d", i), 100+i, impl.ModeInclude, []string{fmt.Sprintf("10.20.0.%d", i)}, 1, 400)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent report %d failed: %v", i, err)
		}
	}
	if count := m.GroupCount(); count != workers {
		t.Fatalf("GroupCount() = %d, want %d", count, workers)
	}
	for i := 0; i < workers; i++ {
		if count := m.MemberCount(fmt.Sprintf("239.20.0.%d", i)); count != 1 {
			t.Fatalf("group %d MemberCount = %d, want 1", i, count)
		}
		view, err := m.Forward(fmt.Sprintf("239.20.0.%d", i), fmt.Sprintf("10.20.0.%d", i))
		if err != nil {
			t.Fatalf("Forward for group %d failed: %v", i, err)
		}
		if len(view.Ports) != 1 || view.Ports[0] != 100+i {
			t.Fatalf("group %d forwarding ports = %+v, want port %d", i, view.Ports, 100+i)
		}
	}
}
