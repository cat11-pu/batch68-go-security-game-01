package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-instance-fault-domain"
)

func testPlacementConfig() impl.Config {
	return impl.Config{
		MaxDomains:   3,
		MaxHosts:     6,
		MaxInstances: 8,
		LeaseTicks:   10,
		MaxScan:      16,
	}
}

func newLedger(t *testing.T) *impl.PlacementLedger {
	t.Helper()
	return impl.NewPlacementLedger(testPlacementConfig())
}

func registerDomain(t *testing.T, ledger *impl.PlacementLedger, domain string) impl.DomainView {
	t.Helper()
	view, err := ledger.RegisterDomain(domain)
	if err != nil {
		t.Fatalf("RegisterDomain(%s): %v", domain, err)
	}
	return view
}

func registerHost(t *testing.T, ledger *impl.PlacementLedger, host, domain string, slots int32) impl.HostView {
	t.Helper()
	view, err := ledger.RegisterHost(impl.HostSpec{Host: host, Domain: domain, Slots: slots})
	if err != nil {
		t.Fatalf("RegisterHost(%s, %s): %v", host, domain, err)
	}
	return view
}

func placeInstance(t *testing.T, ledger *impl.PlacementLedger, instance, host string) impl.PlaceReceipt {
	t.Helper()
	receipt, err := ledger.Place(instance, host)
	if err != nil {
		t.Fatalf("Place(%s, %s): %v", instance, host, err)
	}
	checkPlacementScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func releaseInstance(t *testing.T, ledger *impl.PlacementLedger, instance string) impl.ReleaseReceipt {
	t.Helper()
	receipt, err := ledger.Release(instance)
	if err != nil {
		t.Fatalf("Release(%s): %v", instance, err)
	}
	checkPlacementScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func renewPlacement(t *testing.T, ledger *impl.PlacementLedger, instance string) impl.RenewReceipt {
	t.Helper()
	receipt, err := ledger.Renew(instance)
	if err != nil {
		t.Fatalf("Renew(%s): %v", instance, err)
	}
	checkPlacementScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func rebuildDomain(t *testing.T, ledger *impl.PlacementLedger, domain string) impl.RebuildReport {
	t.Helper()
	report, err := ledger.RebuildDomain(domain)
	if err != nil {
		t.Fatalf("RebuildDomain(%s): %v", domain, err)
	}
	checkPlacementScan(t, report.Scanned, ledger.Config().MaxScan)
	return report
}

func drainHost(t *testing.T, ledger *impl.PlacementLedger, host string) impl.DrainReport {
	t.Helper()
	report, err := ledger.Drain(host)
	if err != nil {
		t.Fatalf("Drain(%s): %v", host, err)
	}
	checkPlacementScan(t, report.Scanned, ledger.Config().MaxScan)
	return report
}

func advanceTick(t *testing.T, ledger *impl.PlacementLedger, tick uint64) impl.AdvanceReport {
	t.Helper()
	report, err := ledger.Advance(tick)
	if err != nil {
		t.Fatalf("Advance(%d): %v", tick, err)
	}
	checkPlacementScan(t, report.Scanned, ledger.Config().MaxScan)
	return report
}

func checkPlacementScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantPlacementStrings(t *testing.T, what string, got, want []string) {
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

func TestNewLedgerReportsEmptyState(t *testing.T) {
	ledger := impl.NewPlacementLedger(testPlacementConfig())
	if got := ledger.Config(); got != testPlacementConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testPlacementConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.Now(); got != 1 {
		t.Fatalf("Now() = %d, want 1", got)
	}
	if got := ledger.Domains(); len(got) != 0 {
		t.Fatalf("Domains() = %v, want none", got)
	}
	if view, ok := ledger.Domain("dc-1"); ok || view.Domain != "" {
		t.Fatalf("Domain(dc-1) = %+v/%v, want no domain", view, ok)
	}
	if got := ledger.DomainGeneration("dc-1"); got != 0 {
		t.Fatalf("DomainGeneration(dc-1) = %d, want 0", got)
	}
	if got := ledger.Hosts(); len(got) != 0 {
		t.Fatalf("Hosts() = %v, want none", got)
	}
	if view, ok := ledger.Host("host-a"); ok || view.Host != "" {
		t.Fatalf("Host(host-a) = %+v/%v, want no host", view, ok)
	}
	if got := ledger.HostsIn("dc-1"); len(got) != 0 {
		t.Fatalf("HostsIn(dc-1) = %v, want none", got)
	}
	if view, ok := ledger.Resolve("inst-1"); ok || view.Instance != "" {
		t.Fatalf("Resolve(inst-1) = %+v/%v, want no placement", view, ok)
	}
	if got := ledger.Instances("host-a"); len(got) != 0 {
		t.Fatalf("Instances(host-a) = %v, want none", got)
	}
	if got := ledger.InstancesIn("dc-1"); len(got) != 0 {
		t.Fatalf("InstancesIn(dc-1) = %v, want none", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastPlace(); got != (impl.PlaceReceipt{}) {
		t.Fatalf("LastPlace() = %+v, want zero", got)
	}
	if got := ledger.LastRebuild(); got.Domain != "" || got.Generation != 0 || got.Hosts != 0 || len(got.Dropped) != 0 {
		t.Fatalf("LastRebuild() = %+v, want zero", got)
	}
	if got := ledger.LastDrain(); got.Host != "" || len(got.Released) != 0 || got.Used != 0 || got.Draining {
		t.Fatalf("LastDrain() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newLedger(t)
	registerDomain(t, ledger, "dc-1")
	registerDomain(t, ledger, "dc-2")
	registerHost(t, ledger, "host-a", "dc-1", 3)
	placeInstance(t, ledger, "inst-1", "host-a")
	before := ledger.Generation()
	tight := testPlacementConfig()
	tight.MaxDomains = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the domain count = %v, want ErrConfig", err)
	}
	tight = testPlacementConfig()
	tight.MaxHosts = 0
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no host budget = %v, want ErrConfig", err)
	}
	tight = testPlacementConfig()
	tight.MaxInstances = 0
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the placement count = %v, want ErrConfig", err)
	}
	tight = testPlacementConfig()
	tight.LeaseTicks = 0
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no lease window = %v, want ErrConfig", err)
	}
	tight = testPlacementConfig()
	tight.MaxScan = 0
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no scan budget = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testPlacementConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	if got := ledger.Generation(); got != before {
		t.Fatalf("Generation() after rejected configures = %d, want %d", got, before)
	}
	wide := impl.Config{
		MaxDomains:   5,
		MaxHosts:     8,
		MaxInstances: 10,
		LeaseTicks:   12,
		MaxScan:      24,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if got := ledger.Generation(); got != before {
		t.Fatalf("Generation() after an accepted configure = %d, want %d", got, before)
	}
	registerDomain(t, ledger, "dc-3")
	registerHost(t, ledger, "host-b", "dc-3", 2)
	placeInstance(t, ledger, "inst-2", "host-b")
	if view, ok := ledger.Resolve("inst-1"); !ok || view.ExpireAt != 11 || view.Generation != 1 {
		t.Fatalf("Resolve(inst-1) = %+v/%v, want the earlier placement kept", view, ok)
	}
	stats := ledger.Stats()
	if stats.Domains != 3 || stats.Hosts != 2 || stats.Places != 2 || stats.Rejected != 5 || stats.Revision != before+3 {
		t.Fatalf("Stats() = %+v, want three domains, two hosts and five rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterDomainsAndHosts(t *testing.T) {
	ledger := newLedger(t)
	first := registerDomain(t, ledger, "dc-1")
	if first != (impl.DomainView{Domain: "dc-1", Hosts: 0, Instances: 0, Generation: 1}) {
		t.Fatalf("RegisterDomain(dc-1) = %+v, want an empty first-generation domain", first)
	}
	registerDomain(t, ledger, "dc-2")
	wantPlacementStrings(t, "Domains()", ledger.Domains(), []string{"dc-1", "dc-2"})
	if got := ledger.DomainGeneration("dc-1"); got != 1 {
		t.Fatalf("DomainGeneration(dc-1) = %d, want 1", got)
	}
	host := registerHost(t, ledger, "host-a", "dc-1", 3)
	if host != (impl.HostView{Host: "host-a", Domain: "dc-1", Slots: 3, Used: 0, Draining: false, Generation: 1}) {
		t.Fatalf("RegisterHost(host-a) = %+v, want an empty first-generation host", host)
	}
	registerHost(t, ledger, "host-b", "dc-1", 2)
	registerHost(t, ledger, "host-c", "dc-2", 2)
	wantPlacementStrings(t, "Hosts()", ledger.Hosts(), []string{"host-a", "host-b", "host-c"})
	wantPlacementStrings(t, "HostsIn(dc-1)", ledger.HostsIn("dc-1"), []string{"host-a", "host-b"})
	wantPlacementStrings(t, "HostsIn(dc-2)", ledger.HostsIn("dc-2"), []string{"host-c"})
	if view, ok := ledger.Domain("dc-1"); !ok || view != (impl.DomainView{Domain: "dc-1", Hosts: 2, Instances: 0, Generation: 1}) {
		t.Fatalf("Domain(dc-1) = %+v/%v, want two hosts", view, ok)
	}
	if _, err := ledger.RegisterDomain("dc-1"); !errors.Is(err, impl.ErrDuplicateDomain) {
		t.Fatalf("repeated RegisterDomain = %v, want ErrDuplicateDomain", err)
	}
	if _, err := ledger.RegisterDomain(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterDomain with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.RegisterHost(impl.HostSpec{Host: "host-a", Domain: "dc-1", Slots: 1}); !errors.Is(err, impl.ErrDuplicateHost) {
		t.Fatalf("repeated RegisterHost = %v, want ErrDuplicateHost", err)
	}
	if _, err := ledger.RegisterHost(impl.HostSpec{Host: "", Domain: "dc-1", Slots: 1}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterHost with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.RegisterHost(impl.HostSpec{Host: "host-x", Domain: "dc-9", Slots: 1}); !errors.Is(err, impl.ErrUnknownDomain) {
		t.Fatalf("RegisterHost in an unknown domain = %v, want ErrUnknownDomain", err)
	}
	if _, err := ledger.RegisterHost(impl.HostSpec{Host: "host-y", Domain: "dc-1", Slots: 0}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterHost with no slot = %v, want ErrArgument", err)
	}
	if _, err := ledger.RegisterHost(impl.HostSpec{Host: "host-z", Domain: "dc-1", Slots: -1}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterHost with a negative slot count = %v, want ErrArgument", err)
	}
	stats := ledger.Stats()
	if stats.Domains != 2 || stats.Hosts != 3 || stats.Rejected != 7 {
		t.Fatalf("Stats() = %+v, want two domains, three hosts and seven rejections", stats)
	}
	if got := ledger.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPlaceAndResolve(t *testing.T) {
	ledger := newLedger(t)
	registerDomain(t, ledger, "dc-1")
	registerHost(t, ledger, "host-a", "dc-1", 3)
	first := placeInstance(t, ledger, "inst-1", "host-a")
	if first.Lease != (impl.PlacementLease{Instance: "inst-1", Host: "host-a", Domain: "dc-1", Generation: 1, ExpireAt: 11}) {
		t.Fatalf("Place(inst-1) = %+v, want a first-generation lease until tick 11", first.Lease)
	}
	if first.Used != 1 || first.Slots != 3 {
		t.Fatalf("Place(inst-1) slots = %d/%d, want one of three", first.Used, first.Slots)
	}
	if got := ledger.LastPlace(); got.Lease != first.Lease || got.Used != 1 {
		t.Fatalf("LastPlace() = %+v, want the accepted placement", got)
	}
	if view, ok := ledger.Resolve("inst-1"); !ok || view != (impl.PlacementView{
		Instance: "inst-1", Host: "host-a", Domain: "dc-1", Generation: 1, Tick: 1, ExpireAt: 11,
	}) {
		t.Fatalf("Resolve(inst-1) = %+v/%v, want the first-generation placement", view, ok)
	}
	if view, ok := ledger.Host("host-a"); !ok || view.Used != 1 || view.Slots != 3 || view.Draining || view.Generation != 1 {
		t.Fatalf("Host(host-a) = %+v/%v, want one used slot", view, ok)
	}
	if view, ok := ledger.Domain("dc-1"); !ok || view.Hosts != 1 || view.Instances != 1 || view.Generation != 1 {
		t.Fatalf("Domain(dc-1) = %+v/%v, want one instance", view, ok)
	}
	wantPlacementStrings(t, "Instances(host-a)", ledger.Instances("host-a"), []string{"inst-1"})
	wantPlacementStrings(t, "InstancesIn(dc-1)", ledger.InstancesIn("dc-1"), []string{"inst-1"})
	if _, err := ledger.Place("inst-1", "host-a"); !errors.Is(err, impl.ErrDuplicateInstance) {
		t.Fatalf("repeated Place = %v, want ErrDuplicateInstance", err)
	}
	placeInstance(t, ledger, "inst-2", "host-a")
	third := placeInstance(t, ledger, "inst-3", "host-a")
	if third.Used != 3 {
		t.Fatalf("Place(inst-3).Used = %d, want the host full", third.Used)
	}
	if _, err := ledger.Place("inst-4", "host-a"); !errors.Is(err, impl.ErrHostFull) {
		t.Fatalf("Place without a free slot = %v, want ErrHostFull", err)
	}
	if _, err := ledger.Place("inst-5", "host-9"); !errors.Is(err, impl.ErrUnknownHost) {
		t.Fatalf("Place on an unknown host = %v, want ErrUnknownHost", err)
	}
	if view, ok := ledger.Resolve("inst-9"); ok || view.Instance != "" {
		t.Fatalf("Resolve(inst-9) = %+v/%v, want no placement", view, ok)
	}
	stats := ledger.Stats()
	if stats.Places != 3 || stats.Rejected != 3 || stats.Instances != 3 {
		t.Fatalf("Stats() = %+v, want three placements and three rejections", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{Domains: 1, Hosts: 1, Instances: 3, Draining: 0, Slots: 3, Used: 3, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want three instances over three slots", got)
	}
	if got := ledger.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReleaseFreesSlot(t *testing.T) {
	ledger := newLedger(t)
	registerDomain(t, ledger, "dc-1")
	registerHost(t, ledger, "host-a", "dc-1", 2)
	placeInstance(t, ledger, "inst-1", "host-a")
	placeInstance(t, ledger, "inst-2", "host-a")
	released := releaseInstance(t, ledger, "inst-1")
	if released.Instance != "inst-1" || released.Host != "host-a" || released.Used != 1 || released.Resident != 1 {
		t.Fatalf("Release(inst-1) = %+v, want one slot free again", released)
	}
	if view, ok := ledger.Resolve("inst-1"); ok || view.Instance != "" {
		t.Fatalf("Resolve(inst-1) after the release = %+v/%v, want no placement", view, ok)
	}
	if view, ok := ledger.Host("host-a"); !ok || view.Used != 1 {
		t.Fatalf("Host(host-a) = %+v/%v, want one used slot", view, ok)
	}
	wantPlacementStrings(t, "Instances(host-a)", ledger.Instances("host-a"), []string{"inst-2"})
	if _, err := ledger.Release("inst-1"); !errors.Is(err, impl.ErrUnknownPlacement) {
		t.Fatalf("repeated Release = %v, want ErrUnknownPlacement", err)
	}
	placeInstance(t, ledger, "inst-3", "host-a")
	if got := ledger.Summary(); got != (impl.Summary{Domains: 1, Hosts: 1, Instances: 2, Draining: 0, Slots: 2, Used: 2, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want two live placements", got)
	}
	stats := ledger.Stats()
	if stats.Places != 3 || stats.Releases != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want three placements, one release and one rejection", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRenewExtendsLease(t *testing.T) {
	ledger := newLedger(t)
	registerDomain(t, ledger, "dc-1")
	registerHost(t, ledger, "host-a", "dc-1", 2)
	placeInstance(t, ledger, "inst-1", "host-a")
	advance := advanceTick(t, ledger, 4)
	if advance.Tick != 4 || advance.Previous != 1 || advance.Live != 1 || advance.Expired != 0 {
		t.Fatalf("Advance(4) = %+v, want one live placement inside its window", advance)
	}
	renewed := renewPlacement(t, ledger, "inst-1")
	if renewed.Lease != (impl.PlacementLease{Instance: "inst-1", Host: "host-a", Domain: "dc-1", Generation: 1, ExpireAt: 14}) {
		t.Fatalf("Renew(inst-1) = %+v, want the window extended from the current tick", renewed.Lease)
	}
	if view, ok := ledger.Resolve("inst-1"); !ok || view.ExpireAt != 14 || view.Tick != 1 || view.Generation != 1 {
		t.Fatalf("Resolve(inst-1) = %+v/%v, want the extended deadline", view, ok)
	}
	if _, err := ledger.Renew("inst-9"); !errors.Is(err, impl.ErrUnknownPlacement) {
		t.Fatalf("Renew of an unknown placement = %v, want ErrUnknownPlacement", err)
	}
	stats := ledger.Stats()
	if stats.Renewals != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one renewal and one rejection", stats)
	}
	if got := ledger.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRebuildDomainAndDrainHost(t *testing.T) {
	ledger := newLedger(t)
	registerDomain(t, ledger, "dc-1")
	registerDomain(t, ledger, "dc-2")
	registerHost(t, ledger, "host-a", "dc-1", 3)
	registerHost(t, ledger, "host-b", "dc-1", 2)
	registerHost(t, ledger, "host-c", "dc-2", 2)
	placeInstance(t, ledger, "inst-1", "host-a")
	placeInstance(t, ledger, "inst-2", "host-a")
	placeInstance(t, ledger, "inst-3", "host-c")
	report := rebuildDomain(t, ledger, "dc-1")
	if report.Domain != "dc-1" || report.Generation != 2 || report.Hosts != 2 {
		t.Fatalf("RebuildDomain(dc-1) = %+v, want the second generation over two hosts", report)
	}
	wantPlacementStrings(t, "RebuildDomain(dc-1).Dropped", report.Dropped, []string{"inst-1", "inst-2"})
	if got := ledger.LastRebuild(); got.Domain != "dc-1" || got.Generation != 2 {
		t.Fatalf("LastRebuild() = %+v, want the accepted rebuild", got)
	}
	if got := ledger.DomainGeneration("dc-1"); got != 2 {
		t.Fatalf("DomainGeneration(dc-1) = %d, want 2", got)
	}
	if got := ledger.DomainGeneration("dc-2"); got != 1 {
		t.Fatalf("DomainGeneration(dc-2) = %d, want 1", got)
	}
	replaced := placeInstance(t, ledger, "inst-4", "host-a")
	if replaced.Lease.Generation != 2 {
		t.Fatalf("Place(inst-4).Generation = %d, want the rebuilt domain generation", replaced.Lease.Generation)
	}
	placeInstance(t, ledger, "inst-5", "host-b")
	drained := drainHost(t, ledger, "host-b")
	if !drained.Draining {
		t.Fatalf("Drain(host-b) = %+v, want a draining host", drained)
	}
	if got := ledger.LastDrain(); got.Host != "host-b" || !got.Draining {
		t.Fatalf("LastDrain() = %+v, want the accepted drain", got)
	}
	if view, ok := ledger.Host("host-b"); !ok || !view.Draining {
		t.Fatalf("Host(host-b) = %+v/%v, want the draining mark", view, ok)
	}
	if view, err := ledger.Undrain("host-b"); err != nil || view.Draining {
		t.Fatalf("Undrain(host-b) = %+v/%v, want the mark cleared", view, err)
	}
	placeInstance(t, ledger, "inst-6", "host-b")
	stats := ledger.Stats()
	if stats.Rebuilds != 1 || stats.Drains != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one rebuild, one drain and no rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedPlacements(t *testing.T) {
	ledger := newLedger(t)
	registerDomain(t, ledger, "dc-1")
	registerHost(t, ledger, "host-a", "dc-1", 1)
	if _, err := ledger.Place("", "host-a"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Place with an empty instance = %v, want ErrArgument", err)
	}
	if _, err := ledger.Place("inst-0", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Place with an empty host = %v, want ErrArgument", err)
	}
	if _, err := ledger.Place("inst-0", "host-9"); !errors.Is(err, impl.ErrUnknownHost) {
		t.Fatalf("Place on an unknown host = %v, want ErrUnknownHost", err)
	}
	placeInstance(t, ledger, "inst-1", "host-a")
	if _, err := ledger.Place("inst-1", "host-a"); !errors.Is(err, impl.ErrDuplicateInstance) {
		t.Fatalf("repeated Place = %v, want ErrDuplicateInstance", err)
	}
	if _, err := ledger.Place("inst-2", "host-a"); !errors.Is(err, impl.ErrHostFull) {
		t.Fatalf("Place without a free slot = %v, want ErrHostFull", err)
	}
	if view, ok := ledger.Resolve("inst-1"); !ok || view.Host != "host-a" || view.Generation != 1 {
		t.Fatalf("Resolve(inst-1) = %+v/%v, want the accepted placement unchanged", view, ok)
	}
	stats := ledger.Stats()
	if stats.Places != 1 || stats.Rejected != 5 {
		t.Fatalf("Stats() = %+v, want one placement and five rejections", stats)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectReleaseAndRenewInWrongState(t *testing.T) {
	ledger := newLedger(t)
	registerDomain(t, ledger, "dc-1")
	registerHost(t, ledger, "host-a", "dc-1", 2)
	if _, err := ledger.Release("inst-1"); !errors.Is(err, impl.ErrUnknownPlacement) {
		t.Fatalf("Release of an unknown placement = %v, want ErrUnknownPlacement", err)
	}
	if _, err := ledger.Renew("inst-1"); !errors.Is(err, impl.ErrUnknownPlacement) {
		t.Fatalf("Renew of an unknown placement = %v, want ErrUnknownPlacement", err)
	}
	placeInstance(t, ledger, "inst-1", "host-a")
	releaseInstance(t, ledger, "inst-1")
	if _, err := ledger.Release("inst-1"); !errors.Is(err, impl.ErrUnknownPlacement) {
		t.Fatalf("repeated Release = %v, want ErrUnknownPlacement", err)
	}
	if _, err := ledger.Renew("inst-1"); !errors.Is(err, impl.ErrUnknownPlacement) {
		t.Fatalf("Renew after the release = %v, want ErrUnknownPlacement", err)
	}
	placeInstance(t, ledger, "inst-2", "host-a")
	if view, ok := ledger.Resolve("inst-2"); !ok || view.ExpireAt != 11 {
		t.Fatalf("Resolve(inst-2) = %+v/%v, want the accepted placement", view, ok)
	}
	stats := ledger.Stats()
	if stats.Rejected != 4 || stats.Releases != 1 || stats.Places != 2 {
		t.Fatalf("Stats() = %+v, want two placements, one release and four rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectDrainRebuildAndRegisterMisuse(t *testing.T) {
	ledger := newLedger(t)
	if _, err := ledger.Drain("host-9"); !errors.Is(err, impl.ErrUnknownHost) {
		t.Fatalf("Drain of an unknown host = %v, want ErrUnknownHost", err)
	}
	if _, err := ledger.Undrain("host-9"); !errors.Is(err, impl.ErrUnknownHost) {
		t.Fatalf("Undrain of an unknown host = %v, want ErrUnknownHost", err)
	}
	if _, err := ledger.RebuildDomain("dc-9"); !errors.Is(err, impl.ErrUnknownDomain) {
		t.Fatalf("RebuildDomain of an unknown domain = %v, want ErrUnknownDomain", err)
	}
	registerDomain(t, ledger, "dc-1")
	registerHost(t, ledger, "host-a", "dc-1", 2)
	placeInstance(t, ledger, "inst-1", "host-a")
	drainHost(t, ledger, "host-a")
	if _, err := ledger.Drain("host-a"); !errors.Is(err, impl.ErrHostDraining) {
		t.Fatalf("repeated Drain = %v, want ErrHostDraining", err)
	}
	if _, err := ledger.Place("inst-2", "host-a"); !errors.Is(err, impl.ErrHostDraining) {
		t.Fatalf("Place on a draining host = %v, want ErrHostDraining", err)
	}
	if _, err := ledger.Undrain("host-a"); err != nil {
		t.Fatalf("Undrain(host-a): %v", err)
	}
	if _, err := ledger.Undrain("host-a"); !errors.Is(err, impl.ErrNotDraining) {
		t.Fatalf("repeated Undrain = %v, want ErrNotDraining", err)
	}
	placeInstance(t, ledger, "inst-2", "host-a")
	if _, err := ledger.RegisterDomain("dc-1"); !errors.Is(err, impl.ErrDuplicateDomain) {
		t.Fatalf("repeated RegisterDomain = %v, want ErrDuplicateDomain", err)
	}
	stats := ledger.Stats()
	if stats.Rejected != 7 || stats.Drains != 1 || stats.Places != 2 {
		t.Fatalf("Stats() = %+v, want two placements, one drain and seven rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDomainHostAndPlacementCaps(t *testing.T) {
	cfg := impl.Config{
		MaxDomains:   2,
		MaxHosts:     3,
		MaxInstances: 2,
		LeaseTicks:   10,
		MaxScan:      8,
	}
	ledger := impl.NewPlacementLedger(cfg)
	registerDomain(t, ledger, "dc-1")
	registerDomain(t, ledger, "dc-2")
	if _, err := ledger.RegisterDomain("dc-3"); !errors.Is(err, impl.ErrDomainLimit) {
		t.Fatalf("RegisterDomain past the domain cap = %v, want ErrDomainLimit", err)
	}
	registerHost(t, ledger, "host-a", "dc-1", 3)
	registerHost(t, ledger, "host-b", "dc-1", 3)
	registerHost(t, ledger, "host-c", "dc-2", 3)
	if _, err := ledger.RegisterHost(impl.HostSpec{Host: "host-d", Domain: "dc-2", Slots: 1}); !errors.Is(err, impl.ErrHostLimit) {
		t.Fatalf("RegisterHost past the host cap = %v, want ErrHostLimit", err)
	}
	placeInstance(t, ledger, "inst-1", "host-a")
	placeInstance(t, ledger, "inst-2", "host-a")
	if _, err := ledger.Place("inst-3", "host-a"); !errors.Is(err, impl.ErrInstanceLimit) {
		t.Fatalf("Place past the placement cap = %v, want ErrInstanceLimit", err)
	}
	tight := cfg
	tight.MaxInstances = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the placement count = %v, want ErrConfig", err)
	}
	tight = cfg
	tight.MaxHosts = 2
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the host count = %v, want ErrConfig", err)
	}
	tight = cfg
	tight.MaxDomains = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the domain count = %v, want ErrConfig", err)
	}
	if got := ledger.Summary(); got != (impl.Summary{Domains: 2, Hosts: 3, Instances: 2, Draining: 0, Slots: 9, Used: 2, Revision: 7}) {
		t.Fatalf("Summary() = %+v, want two placements over nine slots", got)
	}
	stats := ledger.Stats()
	if stats.Rejected != 6 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want six rejections at revision 7", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanBudgetOnPlacementOperations(t *testing.T) {
	ledger := impl.NewPlacementLedger(impl.Config{
		MaxDomains:   3,
		MaxHosts:     6,
		MaxInstances: 8,
		LeaseTicks:   10,
		MaxScan:      16,
	})
	registerDomain(t, ledger, "dc-1")
	registerDomain(t, ledger, "dc-2")
	for _, host := range []string{"host-a", "host-b", "host-c"} {
		registerHost(t, ledger, host, "dc-1", 3)
	}
	registerHost(t, ledger, "host-d", "dc-2", 3)
	for index, host := range []string{"host-a", "host-b", "host-c", "host-d"} {
		placeInstance(t, ledger, "inst-"+string(rune('0'+index)), host)
	}
	advanceTick(t, ledger, 3)
	renewPlacement(t, ledger, "inst-0")
	releaseInstance(t, ledger, "inst-1")
	rebuildDomain(t, ledger, "dc-2")
	drainHost(t, ledger, "host-b")
	if got := ledger.Stats().Scanned; got < 1 || got > 16 {
		t.Fatalf("Stats().Scanned = %d, want between 1 and 16", got)
	}
	if got := ledger.Summary(); got.Instances != 2 || got.Used != 2 {
		t.Fatalf("Summary() = %+v, want two live placements left", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsLedger(t *testing.T) {
	source := newLedger(t)
	registerDomain(t, source, "dc-1")
	registerDomain(t, source, "dc-2")
	registerHost(t, source, "host-a", "dc-1", 3)
	registerHost(t, source, "host-b", "dc-1", 2)
	registerHost(t, source, "host-c", "dc-2", 2)
	placeInstance(t, source, "inst-1", "host-a")
	placeInstance(t, source, "inst-2", "host-b")
	placeInstance(t, source, "inst-3", "host-c")
	advanceTick(t, source, 4)
	renewPlacement(t, source, "inst-1")
	drainHost(t, source, "host-c")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewPlacementLedger(impl.Config{
		MaxDomains:   5,
		MaxHosts:     8,
		MaxInstances: 10,
		LeaseTicks:   20,
		MaxScan:      32,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testPlacementConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Now(); got != 4 {
		t.Fatalf("Now() after restore = %d, want 4", got)
	}
	if got := fresh.Generation(); got != source.Generation() {
		t.Fatalf("Generation() after restore = %d, want %d", got, source.Generation())
	}
	if got := fresh.DomainGeneration("dc-1"); got != 1 {
		t.Fatalf("DomainGeneration(dc-1) after restore = %d, want 1", got)
	}
	if view, ok := fresh.Resolve("inst-1"); !ok || view.ExpireAt != 14 || view.Generation != 1 || view.Tick != 1 {
		t.Fatalf("Resolve(inst-1) after restore = %+v/%v, want the renewed deadline", view, ok)
	}
	if view, ok := fresh.Resolve("inst-2"); !ok || view.ExpireAt != 11 {
		t.Fatalf("Resolve(inst-2) after restore = %+v/%v, want the original deadline", view, ok)
	}
	if view, ok := fresh.Host("host-c"); !ok || !view.Draining {
		t.Fatalf("Host(host-c) after restore = %+v/%v, want the draining mark", view, ok)
	}
	if view, ok := fresh.Host("host-a"); !ok || view.Used != 1 {
		t.Fatalf("Host(host-a) after restore = %+v/%v, want one used slot", view, ok)
	}
	added := placeInstance(t, fresh, "inst-4", "host-a")
	if added.Lease.Generation != 1 || added.Lease.ExpireAt != 14 {
		t.Fatalf("Place(inst-4) after restore = %+v, want the restored clock and generation", added.Lease)
	}
	releaseInstance(t, fresh, "inst-2")
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if got := fresh.Summary(); got.Instances != 2 || got.Used != 2 || got.Draining != 1 {
		t.Fatalf("Summary() = %+v, want two live placements and one draining host", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayloads(t *testing.T) {
	ledger := newLedger(t)
	registerDomain(t, ledger, "dc-1")
	registerHost(t, ledger, "host-a", "dc-1", 2)
	placeInstance(t, ledger, "inst-1", "host-a")
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	before := ledger.Generation()
	for i, payload := range [][]byte{nil, []byte("not-a-placement-snapshot"), data[:len(data)/2]} {
		if err := ledger.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := ledger.Generation(); got != before {
			t.Fatalf("Generation() after rejected payload %d = %d, want %d", i, got, before)
		}
		if view, ok := ledger.Resolve("inst-1"); !ok || view.Host != "host-a" || view.Generation != 1 {
			t.Fatalf("Resolve(inst-1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
		if got := ledger.Stats().Restores; got != 0 {
			t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
		}
	}
	if err := ledger.Restore(data); err != nil {
		t.Fatalf("Restore of the self-produced payload: %v", err)
	}
	if got := ledger.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if view, ok := ledger.Resolve("inst-1"); !ok || view.ExpireAt != 11 {
		t.Fatalf("Resolve(inst-1) after restore = %+v/%v, want the same placement", view, ok)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelPlacementsOnDistinctHosts(t *testing.T) {
	ledger := impl.NewPlacementLedger(impl.Config{
		MaxDomains:   2,
		MaxHosts:     6,
		MaxInstances: 8,
		LeaseTicks:   10,
		MaxScan:      16,
	})
	registerDomain(t, ledger, "dc-1")
	hosts := []string{"host-a", "host-b", "host-c", "host-d"}
	for _, host := range hosts {
		registerHost(t, ledger, host, "dc-1", 2)
	}
	type job struct {
		instance string
		host     string
	}
	jobs := []job{
		{"inst-0", "host-a"},
		{"inst-1", "host-b"},
		{"inst-2", "host-c"},
		{"inst-3", "host-d"},
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(jobs))
	for _, item := range jobs {
		wg.Add(1)
		go func(instance, host string) {
			defer wg.Done()
			if _, err := ledger.Place(instance, host); err != nil {
				failures <- err
			}
		}(item.instance, item.host)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Place: %v", err)
	}
	for _, item := range jobs {
		if view, ok := ledger.Resolve(item.instance); !ok || view.Host != item.host || view.Generation != 1 {
			t.Fatalf("Resolve(%s) = %+v/%v, want the accepted placement", item.instance, view, ok)
		}
		if view, ok := ledger.Host(item.host); !ok || view.Used != 1 {
			t.Fatalf("Host(%s) = %+v/%v, want one used slot", item.host, view, ok)
		}
	}
	wantPlacementStrings(t, "InstancesIn(dc-1)", ledger.InstancesIn("dc-1"), []string{"inst-0", "inst-1", "inst-2", "inst-3"})
	stats := ledger.Stats()
	if stats.Places != 4 || stats.Rejected != 0 || stats.Instances != 4 {
		t.Fatalf("Stats() = %+v, want four placements over distinct hosts", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{Domains: 1, Hosts: 4, Instances: 4, Draining: 0, Slots: 8, Used: 4, Revision: 9}) {
		t.Fatalf("Summary() = %+v, want four placements over eight slots", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
