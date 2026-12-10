package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-iommu-domain-assignment"
)

func testDomainConfig() impl.Config {
	return impl.Config{
		MaxDomains:           4,
		MaxDevices:           8,
		MaxDevicesPerGroup:   4,
		MaxMappingsPerDomain: 4,
		MaxScan:              32,
	}
}

func newDomainTable(t *testing.T) *impl.IOMMUDomainTable {
	t.Helper()
	return impl.NewIOMMUDomainTable(testDomainConfig())
}

func mustDomain(t *testing.T, table *impl.IOMMUDomainTable, domain string) impl.DomainView {
	t.Helper()
	view, err := table.CreateDomain(domain)
	if err != nil {
		t.Fatalf("CreateDomain(%s): %v", domain, err)
	}
	return view
}

func mustAttach(t *testing.T, table *impl.IOMMUDomainTable, domain, device, group string) impl.AttachReport {
	t.Helper()
	ticket, err := table.BeginAttach(domain, device, group)
	if err != nil {
		t.Fatalf("BeginAttach(%s, %s, %s): %v", domain, device, group, err)
	}
	report, err := table.ConfirmAttach(ticket.Ticket)
	if err != nil {
		t.Fatalf("ConfirmAttach(%s): %v", ticket.Ticket, err)
	}
	checkScan(t, report.Scanned, table.Config().MaxScan)
	return report
}

func mustMap(t *testing.T, table *impl.IOMMUDomainTable, domain string, iova, size uint64, prot int32, expected uint64) impl.MappingView {
	t.Helper()
	view, err := table.MapRange(domain, iova, size, prot, expected)
	if err != nil {
		t.Fatalf("MapRange(%s, %#x, %#x, %d, %d): %v", domain, iova, size, prot, expected, err)
	}
	return view
}

func checkScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func TestNewTableReportsEmptyShape(t *testing.T) {
	table := impl.NewIOMMUDomainTable(testDomainConfig())
	if got := table.Config(); got != testDomainConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testDomainConfig())
	}
	if got := table.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := table.DomainCount(); got != 0 {
		t.Fatalf("DomainCount() = %d, want 0", got)
	}
	if got := table.Domains(); len(got) != 0 {
		t.Fatalf("Domains() = %v, want none", got)
	}
	if view, ok := table.Domain("d1"); ok || view.Domain != "" {
		t.Fatalf("Domain(d1) = %+v/%v, want none", view, ok)
	}
	if view, ok := table.Device("dev1"); ok || view.Device != "" {
		t.Fatalf("Device(dev1) = %+v/%v, want none", view, ok)
	}
	if got := table.Devices("d1"); len(got) != 0 {
		t.Fatalf("Devices(d1) = %v, want none", got)
	}
	if got := table.DeviceCount("d1"); got != 0 {
		t.Fatalf("DeviceCount(d1) = %d, want 0", got)
	}
	if got := table.GroupDevices("g1"); len(got) != 0 {
		t.Fatalf("GroupDevices(g1) = %v, want none", got)
	}
	if got := table.GroupDeviceCount("g1"); got != 0 {
		t.Fatalf("GroupDeviceCount(g1) = %d, want 0", got)
	}
	if view, ok := table.Mapping("d1", 0x1000); ok || view.Domain != "" {
		t.Fatalf("Mapping(d1, 0x1000) = %+v/%v, want none", view, ok)
	}
	if got := table.Mappings("d1"); len(got) != 0 {
		t.Fatalf("Mappings(d1) = %v, want none", got)
	}
	if got := table.InvalidationCount(); got != 0 {
		t.Fatalf("InvalidationCount() = %d, want 0", got)
	}
	if ticket, ok := table.PendingAttach("d1", "dev1"); ok || ticket.Ticket != "" {
		t.Fatalf("PendingAttach(d1, dev1) = %+v/%v, want none", ticket, ok)
	}
	if got := table.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := table.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := table.LastAttach(); got != (impl.AttachReport{}) {
		t.Fatalf("LastAttach() = %+v, want zero", got)
	}
	if got := table.LastRelease(); got != (impl.ReleaseReport{}) {
		t.Fatalf("LastRelease() = %+v, want zero", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate() on an empty table: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	table := newDomainTable(t)
	mustDomain(t, table, "d1")
	mustDomain(t, table, "d2")
	tight := testDomainConfig()
	tight.MaxDomains = 1
	if err := table.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the active domain count = %v, want ErrConfig", err)
	}
	if got := table.Config(); got != testDomainConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	if err := table.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := testDomainConfig()
	negative.MaxDevicesPerGroup = -1
	if err := table.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative group bound = %v, want ErrConfig", err)
	}
	wide := impl.Config{
		MaxDomains:           6,
		MaxDevices:           12,
		MaxDevicesPerGroup:   6,
		MaxMappingsPerDomain: 6,
		MaxScan:              40,
	}
	if err := table.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := table.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	view := mustDomain(t, table, "d3")
	if view != (impl.DomainView{Domain: "d3", State: "active", Generation: 0}) {
		t.Fatalf("CreateDomain(d3) = %+v, want a fresh active domain", view)
	}
	stats := table.Stats()
	if stats.Created != 3 || stats.Rejected != 3 || stats.Domains != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three domains and three rejections", stats)
	}
	if got := table.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCreateDomainAttachDeviceAndGroup(t *testing.T) {
	table := newDomainTable(t)
	view := mustDomain(t, table, "d1")
	if view != (impl.DomainView{Domain: "d1", State: "active", Generation: 0}) {
		t.Fatalf("CreateDomain(d1) = %+v, want generation zero", view)
	}
	ticket, err := table.BeginAttach("d1", "dev1", "g1")
	if err != nil {
		t.Fatalf("BeginAttach(d1, dev1, g1): %v", err)
	}
	if ticket != (impl.AttachTicket{Ticket: "at-1", Domain: "d1", Device: "dev1", Group: "g1", DomainGeneration: 0}) {
		t.Fatalf("BeginAttach(d1, dev1, g1) = %+v, want the first ticket", ticket)
	}
	report, err := table.ConfirmAttach(ticket.Ticket)
	if err != nil {
		t.Fatalf("ConfirmAttach(%s): %v", ticket.Ticket, err)
	}
	checkScan(t, report.Scanned, table.Config().MaxScan)
	if report.Domain != "d1" || report.Device != "dev1" || report.Group != "g1" ||
		report.DomainGeneration != 0 || report.Devices != 1 || report.Mappings != 0 ||
		report.Invalidations != 0 || report.Ledger != 3 {
		t.Fatalf("ConfirmAttach(%s) = %+v, want one device bound at generation 0", ticket.Ticket, report)
	}
	if device, ok := table.Device("dev1"); !ok || device != (impl.DeviceView{
		Device: "dev1", Group: "g1", Domain: "d1", PASID: 0, DomainGeneration: 0,
	}) {
		t.Fatalf("Device(dev1) = %+v/%v, want the attached device", device, ok)
	}
	if got := table.DeviceCount("d1"); got != 1 {
		t.Fatalf("DeviceCount(d1) = %d, want 1", got)
	}
	if got := table.Devices("d1"); !slices.Equal(got, []string{"dev1"}) {
		t.Fatalf("Devices(d1) = %v, want dev1", got)
	}
	if got := table.GroupDevices("g1"); !slices.Equal(got, []string{"dev1"}) {
		t.Fatalf("GroupDevices(g1) = %v, want dev1", got)
	}
	if got := table.GroupDeviceCount("g1"); got != 1 {
		t.Fatalf("GroupDeviceCount(g1) = %d, want 1", got)
	}
	if got, ok := table.Domain("d1"); !ok || got != (impl.DomainView{
		Domain: "d1", State: "active", Generation: 0, Devices: 1,
	}) {
		t.Fatalf("Domain(d1) = %+v/%v, want one device", got, ok)
	}
	if got := table.Summary(); got != (impl.Summary{Domains: 1, Devices: 1, Groups: 1, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want one domain and one device", got)
	}
	stats := table.Stats()
	if stats.Created != 1 || stats.Attached != 1 || stats.Tickets != 1 || stats.Rejected != 0 ||
		stats.Domains != 1 || stats.Devices != 1 || stats.Groups != 1 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want one attach", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestMapAndUnmapRange(t *testing.T) {
	table := newDomainTable(t)
	mustDomain(t, table, "d1")
	mustAttach(t, table, "d1", "dev1", "g1")
	mapped, err := table.MapRange("d1", 0x1000, 0x2000, 1, 0)
	if err != nil {
		t.Fatalf("MapRange(d1, 0x1000): %v", err)
	}
	if mapped != (impl.MappingView{Domain: "d1", IOVA: 0x1000, Size: 0x2000, Prot: 1}) {
		t.Fatalf("MapRange(d1, 0x1000) = %+v, want the installed mapping", mapped)
	}
	if view, ok := table.Mapping("d1", 0x1000); !ok || view != mapped {
		t.Fatalf("Mapping(d1, 0x1000) = %+v/%v, want the installed mapping", view, ok)
	}
	if got := table.Mappings("d1"); !slices.Equal(got, []impl.MappingView{mapped}) {
		t.Fatalf("Mappings(d1) = %+v, want the installed mapping", got)
	}
	if _, err := table.MapRange("d1", 0x1000, 0x1000, 1, 0); !errors.Is(err, impl.ErrDuplicateMapping) {
		t.Fatalf("MapRange over an existing iova = %v, want ErrDuplicateMapping", err)
	}
	unmapped, err := table.UnmapRange("d1", 0x1000, 0)
	if err != nil {
		t.Fatalf("UnmapRange(d1, 0x1000): %v", err)
	}
	if unmapped != mapped {
		t.Fatalf("UnmapRange(d1, 0x1000) = %+v, want the removed mapping", unmapped)
	}
	if _, ok := table.Mapping("d1", 0x1000); ok {
		t.Fatalf("Mapping(d1, 0x1000) = true, want it removed")
	}
	if got := table.Mappings("d1"); len(got) != 0 {
		t.Fatalf("Mappings(d1) = %+v, want none", got)
	}
	if _, err := table.UnmapRange("d1", 0x1000, 0); !errors.Is(err, impl.ErrUnknownMapping) {
		t.Fatalf("UnmapRange of an absent iova = %v, want ErrUnknownMapping", err)
	}
	stats := table.Stats()
	if stats.Mapped != 1 || stats.Unmapped != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want one map, one unmap and two rejections", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAssignPASIDBindsDevice(t *testing.T) {
	table := newDomainTable(t)
	mustDomain(t, table, "d1")
	mustAttach(t, table, "d1", "dev1", "g1")
	view, err := table.AssignPASID("d1", "dev1", 7, 0)
	if err != nil {
		t.Fatalf("AssignPASID(d1, dev1, 7): %v", err)
	}
	if view != (impl.DeviceView{Device: "dev1", Group: "g1", Domain: "d1", PASID: 7, DomainGeneration: 0}) {
		t.Fatalf("AssignPASID(d1, dev1, 7) = %+v, want pasid seven", view)
	}
	if device, ok := table.Device("dev1"); !ok || device.PASID != 7 {
		t.Fatalf("Device(dev1) = %+v/%v, want pasid seven", device, ok)
	}
	if got, ok := table.Domain("d1"); !ok || got.PASIDs != 1 {
		t.Fatalf("Domain(d1) = %+v/%v, want one pasid", got, ok)
	}
	mustAttach(t, table, "d1", "dev2", "g1")
	if _, err := table.AssignPASID("d1", "dev2", 7, 0); !errors.Is(err, impl.ErrDuplicatePASID) {
		t.Fatalf("AssignPASID with a taken pasid = %v, want ErrDuplicatePASID", err)
	}
	if _, err := table.AssignPASID("d1", "dev1", -1, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AssignPASID with a negative pasid = %v, want ErrArgument", err)
	}
	if _, err := table.AssignPASID("d1", "ghost", 1, 0); !errors.Is(err, impl.ErrDeviceNotAttached) {
		t.Fatalf("AssignPASID for a detached device = %v, want ErrDeviceNotAttached", err)
	}
	stats := table.Stats()
	if stats.PASIDAssigned != 1 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want one pasid and three rejections", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDetachDeviceReleasesSlot(t *testing.T) {
	table := newDomainTable(t)
	mustDomain(t, table, "d1")
	mustAttach(t, table, "d1", "dev1", "g1")
	report, err := table.DetachDevice("dev1", 0)
	if err != nil {
		t.Fatalf("DetachDevice(dev1, 0): %v", err)
	}
	checkScan(t, report.Scanned, table.Config().MaxScan)
	if report.Domain != "d1" || report.Device != "dev1" || report.Group != "g1" ||
		!report.Detached || report.Devices != 0 || report.Invalidations != 1 || report.Ledger != 4 {
		t.Fatalf("DetachDevice(dev1, 0) = %+v, want the device detached", report)
	}
	if view, ok := table.Device("dev1"); ok || view.Device != "" {
		t.Fatalf("Device(dev1) = %+v/%v, want it detached", view, ok)
	}
	if got := table.DeviceCount("d1"); got != 0 {
		t.Fatalf("DeviceCount(d1) = %d, want 0", got)
	}
	if got := table.Devices("d1"); len(got) != 0 {
		t.Fatalf("Devices(d1) = %v, want none", got)
	}
	if got, ok := table.Domain("d1"); !ok || got.Devices != 0 {
		t.Fatalf("Domain(d1) = %+v/%v, want no devices", got, ok)
	}
	if got := table.InvalidationCount(); got != 1 {
		t.Fatalf("InvalidationCount() = %d, want 1", got)
	}
	if _, err := table.DetachDevice("dev1", 0); !errors.Is(err, impl.ErrUnknownDevice) {
		t.Fatalf("repeated DetachDevice = %v, want ErrUnknownDevice", err)
	}
	stats := table.Stats()
	if stats.Detached != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one detach and one rejection", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBeginConfirmAttachCeremony(t *testing.T) {
	table := newDomainTable(t)
	mustDomain(t, table, "d1")
	ticket, err := table.BeginAttach("d1", "dev1", "g1")
	if err != nil {
		t.Fatalf("BeginAttach(d1, dev1, g1): %v", err)
	}
	if pending, ok := table.PendingAttach("d1", "dev1"); !ok || pending != ticket {
		t.Fatalf("PendingAttach(d1, dev1) = %+v/%v, want the open ticket", pending, ok)
	}
	if _, err := table.BeginAttach("d1", "dev1", "g1"); !errors.Is(err, impl.ErrDuplicateTicket) {
		t.Fatalf("second BeginAttach = %v, want ErrDuplicateTicket", err)
	}
	if _, err := table.ConfirmAttach(ticket.Ticket); err != nil {
		t.Fatalf("ConfirmAttach(%s): %v", ticket.Ticket, err)
	}
	if _, ok := table.PendingAttach("d1", "dev1"); ok {
		t.Fatalf("PendingAttach(d1, dev1) = true, want the ticket closed")
	}
	if _, err := table.ConfirmAttach(ticket.Ticket); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("repeated ConfirmAttach = %v, want ErrTicketClosed", err)
	}
	if got := table.LastAttach(); got.Device != "dev1" || got.Devices != 1 {
		t.Fatalf("LastAttach() = %+v, want the confirmed attach", got)
	}
	stats := table.Stats()
	if stats.Attached != 1 || stats.Tickets != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want one attach and two rejections", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAbortAttachKeepsDeviceOut(t *testing.T) {
	table := newDomainTable(t)
	mustDomain(t, table, "d1")
	ticket, err := table.BeginAttach("d1", "dev1", "g1")
	if err != nil {
		t.Fatalf("BeginAttach(d1, dev1, g1): %v", err)
	}
	if err := table.AbortAttach(ticket.Ticket); err != nil {
		t.Fatalf("AbortAttach(%s): %v", ticket.Ticket, err)
	}
	if _, ok := table.PendingAttach("d1", "dev1"); ok {
		t.Fatalf("PendingAttach(d1, dev1) = true, want the ticket closed")
	}
	if _, err := table.ConfirmAttach(ticket.Ticket); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("ConfirmAttach after the abort = %v, want ErrTicketClosed", err)
	}
	if err := table.AbortAttach(ticket.Ticket); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("repeated AbortAttach = %v, want ErrTicketClosed", err)
	}
	if view, ok := table.Device("dev1"); ok || view.Device != "" {
		t.Fatalf("Device(dev1) = %+v/%v, want it never attached", view, ok)
	}
	stats := table.Stats()
	if stats.Tickets != 1 || stats.Aborts != 1 || stats.Attached != 0 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want one ticket and one abort", stats)
	}
	if got := table.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReleaseDomainDropsResources(t *testing.T) {
	table := newDomainTable(t)
	mustDomain(t, table, "d1")
	mustAttach(t, table, "d1", "dev1", "g1")
	mustAttach(t, table, "d1", "dev2", "g1")
	mustMap(t, table, "d1", 0x1000, 0x1000, 1, 0)
	report, err := table.ReleaseDomain("d1", 0)
	if err != nil {
		t.Fatalf("ReleaseDomain(d1, 0): %v", err)
	}
	checkScan(t, report.Scanned, table.Config().MaxScan)
	if report.Domain != "d1" || !report.Released || report.Generation != 0 ||
		report.Devices != 2 || report.Mappings != 1 || report.PASIDs != 0 ||
		report.Queued != 3 || report.Ledger != 7 {
		t.Fatalf("ReleaseDomain(d1, 0) = %+v, want two devices and one mapping dropped", report)
	}
	if view, ok := table.Domain("d1"); ok || view.Domain != "" {
		t.Fatalf("Domain(d1) = %+v/%v, want it released", view, ok)
	}
	if got := table.DomainCount(); got != 0 {
		t.Fatalf("DomainCount() = %d, want 0", got)
	}
	if view, ok := table.Device("dev1"); ok || view.Device != "" {
		t.Fatalf("Device(dev1) = %+v/%v, want it detached by the release", view, ok)
	}
	if got := table.InvalidationCount(); got != 3 {
		t.Fatalf("InvalidationCount() = %d, want 3", got)
	}
	if got := table.LastRelease(); got != report {
		t.Fatalf("LastRelease() = %+v, want %+v", got, report)
	}
	reused := mustDomain(t, table, "d1")
	if reused != (impl.DomainView{Domain: "d1", State: "active", Generation: 1}) {
		t.Fatalf("CreateDomain(d1) after the release = %+v, want generation 1", reused)
	}
	stats := table.Stats()
	if stats.Released != 1 || stats.Domains != 1 || stats.Devices != 0 {
		t.Fatalf("Stats() = %+v, want one release and one active domain", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedDomainArguments(t *testing.T) {
	table := newDomainTable(t)
	if _, err := table.CreateDomain(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CreateDomain with an empty identifier = %v, want ErrArgument", err)
	}
	mustDomain(t, table, "d1")
	if _, err := table.CreateDomain("d1"); !errors.Is(err, impl.ErrDuplicateDomain) {
		t.Fatalf("repeated CreateDomain = %v, want ErrDuplicateDomain", err)
	}
	if _, err := table.BeginAttach("ghost", "dev1", "g1"); !errors.Is(err, impl.ErrUnknownDomain) {
		t.Fatalf("BeginAttach for an unknown domain = %v, want ErrUnknownDomain", err)
	}
	if _, err := table.BeginAttach("d1", "", "g1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginAttach with an empty device = %v, want ErrArgument", err)
	}
	if _, err := table.BeginAttach("d1", "dev1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginAttach with an empty group = %v, want ErrArgument", err)
	}
	if _, err := table.ConfirmAttach("ghost"); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("ConfirmAttach for an unknown ticket = %v, want ErrUnknownTicket", err)
	}
	if _, err := table.MapRange("d1", 0, 0x1000, 1, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("MapRange with a zero iova = %v, want ErrArgument", err)
	}
	if _, err := table.MapRange("d1", 0x1000, 0x1000, -1, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("MapRange with a negative protection = %v, want ErrArgument", err)
	}
	if _, err := table.AssignPASID("d1", "ghost", 1, 0); !errors.Is(err, impl.ErrDeviceNotAttached) {
		t.Fatalf("AssignPASID for a detached device = %v, want ErrDeviceNotAttached", err)
	}
	if _, err := table.DetachDevice("ghost", 0); !errors.Is(err, impl.ErrUnknownDevice) {
		t.Fatalf("DetachDevice for an unknown device = %v, want ErrUnknownDevice", err)
	}
	stats := table.Stats()
	if stats.Created != 1 || stats.Rejected != 10 || stats.Domains != 1 {
		t.Fatalf("Stats() = %+v, want one domain and ten rejections", stats)
	}
	if got := table.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want rejected calls to leave it at 1", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectClosedTicketsAndReleasedDomains(t *testing.T) {
	table := newDomainTable(t)
	mustDomain(t, table, "d1")
	mustAttach(t, table, "d1", "dev1", "g1")
	if _, err := table.DetachDevice("dev1", 0); err != nil {
		t.Fatalf("DetachDevice(dev1, 0): %v", err)
	}
	ticket, err := table.BeginAttach("d1", "dev1", "g1")
	if err != nil {
		t.Fatalf("BeginAttach(d1, dev1, g1): %v", err)
	}
	if err := table.AbortAttach(ticket.Ticket); err != nil {
		t.Fatalf("AbortAttach(%s): %v", ticket.Ticket, err)
	}
	if _, err := table.ConfirmAttach(ticket.Ticket); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("ConfirmAttach after the abort = %v, want ErrTicketClosed", err)
	}
	if _, err := table.DetachDevice("dev1", 0); !errors.Is(err, impl.ErrUnknownDevice) {
		t.Fatalf("DetachDevice for an already detached device = %v, want ErrUnknownDevice", err)
	}
	if _, err := table.ReleaseDomain("d1", 0); err != nil {
		t.Fatalf("ReleaseDomain(d1, 0): %v", err)
	}
	if _, err := table.ReleaseDomain("d1", 0); !errors.Is(err, impl.ErrDomainReleased) {
		t.Fatalf("repeated ReleaseDomain = %v, want ErrDomainReleased", err)
	}
	reused := mustDomain(t, table, "d1")
	if reused.Generation != 1 {
		t.Fatalf("CreateDomain(d1) = %+v, want generation 1 after the release", reused)
	}
	if got := table.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDomainDeviceGroupAndMappingLimits(t *testing.T) {
	cfg := impl.Config{
		MaxDomains:           2,
		MaxDevices:           4,
		MaxDevicesPerGroup:   2,
		MaxMappingsPerDomain: 2,
		MaxScan:              32,
	}
	table := impl.NewIOMMUDomainTable(cfg)
	mustDomain(t, table, "d1")
	mustDomain(t, table, "d2")
	if _, err := table.CreateDomain("d3"); !errors.Is(err, impl.ErrDomainLimit) {
		t.Fatalf("CreateDomain past the domain capacity = %v, want ErrDomainLimit", err)
	}
	mustAttach(t, table, "d1", "dev1", "g1")
	mustAttach(t, table, "d1", "dev2", "g1")
	ticket, err := table.BeginAttach("d1", "dev3", "g1")
	if err != nil {
		t.Fatalf("BeginAttach(d1, dev3, g1): %v", err)
	}
	if _, err := table.ConfirmAttach(ticket.Ticket); !errors.Is(err, impl.ErrGroupLimit) {
		t.Fatalf("ConfirmAttach past the group capacity = %v, want ErrGroupLimit", err)
	}
	mustAttach(t, table, "d2", "dev4", "g2")
	mustAttach(t, table, "d2", "dev5", "g2")
	ticket, err = table.BeginAttach("d2", "dev6", "g3")
	if err != nil {
		t.Fatalf("BeginAttach(d2, dev6, g3): %v", err)
	}
	if _, err := table.ConfirmAttach(ticket.Ticket); !errors.Is(err, impl.ErrDeviceLimit) {
		t.Fatalf("ConfirmAttach past the device capacity = %v, want ErrDeviceLimit", err)
	}
	mustMap(t, table, "d1", 0x1000, 0x1000, 1, 0)
	mustMap(t, table, "d1", 0x2000, 0x1000, 1, 0)
	if _, err := table.MapRange("d1", 0x3000, 0x1000, 1, 0); !errors.Is(err, impl.ErrMappingLimit) {
		t.Fatalf("MapRange past the mapping capacity = %v, want ErrMappingLimit", err)
	}
	stats := table.Stats()
	if stats.Domains != 2 || stats.Devices != 4 || stats.Groups != 2 || stats.Mappings != 2 || stats.Rejected != 4 {
		t.Fatalf("Stats() = %+v, want four devices over two groups and two mappings", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanBudgetOnAttachDetachAndRelease(t *testing.T) {
	table := newDomainTable(t)
	max := table.Config().MaxScan
	mustDomain(t, table, "d1")
	attach := mustAttach(t, table, "d1", "dev1", "g1")
	if attach.Devices != 1 {
		t.Fatalf("ConfirmAttach = %+v, want one device", attach)
	}
	if _, err := table.AssignPASID("d1", "dev1", 7, 0); err != nil {
		t.Fatalf("AssignPASID: %v", err)
	}
	mustMap(t, table, "d1", 0x1000, 0x1000, 1, 0)
	invalidate, err := table.InvalidateDomain("d1", 0)
	if err != nil {
		t.Fatalf("InvalidateDomain(d1, 0): %v", err)
	}
	checkScan(t, invalidate.Scanned, max)
	if _, err := table.DrainInvalidations(1); err != nil {
		t.Fatalf("DrainInvalidations(1): %v", err)
	}
	detach, err := table.DetachDevice("dev1", 0)
	if err != nil {
		t.Fatalf("DetachDevice(dev1, 0): %v", err)
	}
	checkScan(t, detach.Scanned, max)
	release, err := table.ReleaseDomain("d1", 0)
	if err != nil {
		t.Fatalf("ReleaseDomain(d1, 0): %v", err)
	}
	checkScan(t, release.Scanned, max)
	if got := table.Stats().Scanned; got < 1 || got > max {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", got, max)
	}
	if got := table.Generation(); got != 9 {
		t.Fatalf("Generation() = %d, want 9", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsTable(t *testing.T) {
	source := newDomainTable(t)
	mustDomain(t, source, "d1")
	mustAttach(t, source, "d1", "dev1", "g1")
	if _, err := source.AssignPASID("d1", "dev1", 7, 0); err != nil {
		t.Fatalf("AssignPASID(d1, dev1, 7): %v", err)
	}
	mustMap(t, source, "d1", 0x1000, 0x2000, 1, 0)
	mustDomain(t, source, "d2")
	mustAttach(t, source, "d2", "dev2", "g2")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewIOMMUDomainTable(impl.Config{
		MaxDomains:           9,
		MaxDevices:           12,
		MaxDevicesPerGroup:   9,
		MaxMappingsPerDomain: 9,
		MaxScan:              48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testDomainConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 8 {
		t.Fatalf("Generation() after restore = %d, want 8", got)
	}
	if got := fresh.DomainCount(); got != 2 {
		t.Fatalf("DomainCount() after restore = %d, want 2", got)
	}
	if view, ok := fresh.Domain("d1"); !ok || view != (impl.DomainView{
		Domain: "d1", State: "active", Generation: 0, Devices: 1, Mappings: 1, PASIDs: 1,
	}) {
		t.Fatalf("Domain(d1) after restore = %+v/%v, want one device and one mapping", view, ok)
	}
	if view, ok := fresh.Device("dev1"); !ok || view.PASID != 7 || view.DomainGeneration != 0 {
		t.Fatalf("Device(dev1) after restore = %+v/%v, want pasid seven", view, ok)
	}
	if view, ok := fresh.Mapping("d1", 0x1000); !ok || view.Size != 0x2000 {
		t.Fatalf("Mapping(d1, 0x1000) after restore = %+v/%v, want the mapping", view, ok)
	}
	if got := fresh.GroupDevices("g1"); !slices.Equal(got, []string{"dev1"}) {
		t.Fatalf("GroupDevices(g1) after restore = %v, want dev1", got)
	}
	mustAttach(t, fresh, "d1", "dev3", "g1")
	if got := fresh.DeviceCount("d1"); got != 2 {
		t.Fatalf("DeviceCount(d1) after restore = %d, want 2", got)
	}
	if _, err := fresh.ReleaseDomain("d2", 0); err != nil {
		t.Fatalf("ReleaseDomain(d2, 0) after restore: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-an-iommu-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.DeviceCount("d1"); got != 2 {
			t.Fatalf("DeviceCount(d1) after rejected payload %d = %d, want 2", i, got)
		}
		if view, ok := fresh.Device("dev1"); !ok || view.PASID != 7 {
			t.Fatalf("Device(dev1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelAttachOnDistinctDomains(t *testing.T) {
	table := newDomainTable(t)
	domains := []string{"d1", "d2", "d3", "d4"}
	tickets := make([]string, 0, len(domains))
	for i, domain := range domains {
		mustDomain(t, table, domain)
		ticket, err := table.BeginAttach(domain, "dev-"+domain, "g-"+domain)
		if err != nil {
			t.Fatalf("BeginAttach(%s): %v", domain, err)
		}
		if i == 0 && ticket.Ticket == "" {
			t.Fatalf("BeginAttach(%s) returned an empty ticket", domain)
		}
		tickets = append(tickets, ticket.Ticket)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(tickets))
	for _, ticket := range tickets {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if _, err := table.ConfirmAttach(id); err != nil {
				failures <- err
			}
		}(ticket)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("ConfirmAttach: %v", err)
	}
	if got := table.Stats().Attached; got != 4 {
		t.Fatalf("Stats().Attached = %d, want 4", got)
	}
	if got := table.Summary(); got != (impl.Summary{Domains: 4, Devices: 4, Groups: 4, Revision: 12}) {
		t.Fatalf("Summary() = %+v, want four domains over four devices", got)
	}
	for _, domain := range domains {
		if got := table.DeviceCount(domain); got != 1 {
			t.Fatalf("DeviceCount(%s) = %d, want 1", domain, got)
		}
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
