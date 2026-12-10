package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-quota-preempt-reclaim"
)

func testBrokerConfig() impl.Config {
	return impl.Config{MaxTenants: 6, MaxPlans: 3, MaxScan: 32}
}

func newBroker(t *testing.T) *impl.QuotaPreemptReclaim {
	t.Helper()
	return impl.NewQuotaPreemptReclaim(testBrokerConfig(), 1000)
}

func addTenant(t *testing.T, broker *impl.QuotaPreemptReclaim, name string, priority, guarantee, quota int) impl.TenantView {
	t.Helper()
	before := broker.Generation()
	view, err := broker.AddTenant(name, priority, guarantee, quota)
	if err != nil {
		t.Fatalf("AddTenant(%s, %d, %d, %d): %v", name, priority, guarantee, quota, err)
	}
	if view.Revision != before+1 || broker.Generation() != view.Revision {
		t.Fatalf("AddTenant(%s) revision = %d, generation = %d, want %d", name, view.Revision, broker.Generation(), before+1)
	}
	return view
}

func consumeQuota(t *testing.T, broker *impl.QuotaPreemptReclaim, tenant string, amount int) impl.ConsumeReceipt {
	t.Helper()
	before := broker.Generation()
	receipt, err := broker.Consume(tenant, amount)
	if err != nil {
		t.Fatalf("Consume(%s, %d): %v", tenant, amount, err)
	}
	if receipt.Revision != before+1 || broker.Generation() != receipt.Revision {
		t.Fatalf("Consume(%s) revision = %d, generation = %d, want %d", tenant, receipt.Revision, broker.Generation(), before+1)
	}
	checkBrokerScan(t, receipt.Scanned, broker.Config().MaxScan)
	return receipt
}

func releaseQuota(t *testing.T, broker *impl.QuotaPreemptReclaim, tenant string, amount int) impl.ReleaseReceipt {
	t.Helper()
	before := broker.Generation()
	receipt, err := broker.Release(tenant, amount)
	if err != nil {
		t.Fatalf("Release(%s, %d): %v", tenant, amount, err)
	}
	if receipt.Revision != before+1 || broker.Generation() != receipt.Revision {
		t.Fatalf("Release(%s) revision = %d, generation = %d, want %d", tenant, receipt.Revision, broker.Generation(), before+1)
	}
	checkBrokerScan(t, receipt.Scanned, broker.Config().MaxScan)
	return receipt
}

func requestQuota(t *testing.T, broker *impl.QuotaPreemptReclaim, tenant string, quota int) impl.QuotaReceipt {
	t.Helper()
	before := broker.Generation()
	receipt, err := broker.RequestQuota(tenant, quota)
	if err != nil {
		t.Fatalf("RequestQuota(%s, %d): %v", tenant, quota, err)
	}
	if receipt.Revision != before+1 || broker.Generation() != receipt.Revision {
		t.Fatalf("RequestQuota(%s) revision = %d, generation = %d, want %d", tenant, receipt.Revision, broker.Generation(), before+1)
	}
	return receipt
}

func setCapacity(t *testing.T, broker *impl.QuotaPreemptReclaim, capacity int) impl.CapacityView {
	t.Helper()
	before := broker.Generation()
	view, err := broker.SetCapacity(capacity)
	if err != nil {
		t.Fatalf("SetCapacity(%d): %v", capacity, err)
	}
	if view.Revision != before+1 || broker.Generation() != view.Revision {
		t.Fatalf("SetCapacity(%d) revision = %d, generation = %d, want %d", capacity, view.Revision, broker.Generation(), before+1)
	}
	return view
}

func preparePreempt(t *testing.T, broker *impl.QuotaPreemptReclaim, amount int) impl.PreemptPlan {
	t.Helper()
	before := broker.Generation()
	plan, err := broker.PreparePreempt(amount, before)
	if err != nil {
		t.Fatalf("PreparePreempt(%d): %v", amount, err)
	}
	if broker.Generation() != before {
		t.Fatalf("PreparePreempt(%d) moved the generation to %d, want %d", amount, broker.Generation(), before)
	}
	if plan.Generation != before {
		t.Fatalf("PreparePreempt(%d) plan generation = %d, want %d", amount, plan.Generation, before)
	}
	return plan
}

func commitPreempt(t *testing.T, broker *impl.QuotaPreemptReclaim, planID uint64) impl.PreemptReport {
	t.Helper()
	before := broker.Generation()
	report, err := broker.CommitPreempt(planID, before)
	if err != nil {
		t.Fatalf("CommitPreempt(%d): %v", planID, err)
	}
	if report.Revision != before+1 || broker.Generation() != report.Revision {
		t.Fatalf("CommitPreempt(%d) revision = %d, generation = %d, want %d", planID, report.Revision, broker.Generation(), before+1)
	}
	checkBrokerScan(t, report.Scanned, broker.Config().MaxScan)
	return report
}

func preemptQuota(t *testing.T, broker *impl.QuotaPreemptReclaim, amount int) impl.PreemptReport {
	t.Helper()
	before := broker.Generation()
	report, err := broker.Preempt(amount)
	if err != nil {
		t.Fatalf("Preempt(%d): %v", amount, err)
	}
	if report.Revision != before+1 || broker.Generation() != report.Revision {
		t.Fatalf("Preempt(%d) revision = %d, generation = %d, want %d", amount, report.Revision, broker.Generation(), before+1)
	}
	checkBrokerScan(t, report.Scanned, broker.Config().MaxScan)
	return report
}

func checkBrokerScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func wantNoBrokerErr(t *testing.T, err error, what string) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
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

func TestNewBrokerReportsEmptyState(t *testing.T) {
	broker := impl.NewQuotaPreemptReclaim(testBrokerConfig(), 1000)
	if got := broker.Config(); got != testBrokerConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testBrokerConfig())
	}
	if got := broker.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := broker.Capacity(); got != 1000 {
		t.Fatalf("Capacity() = %d, want 1000", got)
	}
	if got := broker.Pending(); got != 0 {
		t.Fatalf("Pending() = %d, want 0", got)
	}
	if got := broker.Tenants(); len(got) != 0 {
		t.Fatalf("Tenants() = %v, want none", got)
	}
	if view, ok := broker.Tenant("a"); ok || view.Name != "" {
		t.Fatalf("Tenant(a) = %+v/%v, want an unknown tenant", view, ok)
	}
	if got := broker.PriorityOrder(); len(got) != 0 {
		t.Fatalf("PriorityOrder() = %v, want none", got)
	}
	if got := broker.QuotaTable(); len(got) != 0 {
		t.Fatalf("QuotaTable() = %v, want none", got)
	}
	if got := broker.UsageTable(); len(got) != 0 {
		t.Fatalf("UsageTable() = %v, want none", got)
	}
	if got := broker.PlanCount(); got != 0 {
		t.Fatalf("PlanCount() = %d, want 0", got)
	}
	if got := broker.Summary(); got != (impl.Summary{Capacity: 1000}) {
		t.Fatalf("Summary() = %+v, want an empty broker at its capacity", got)
	}
	stats := broker.Stats()
	if stats.Added != 0 || stats.Consumed != 0 || stats.Released != 0 || stats.Preempted != 0 ||
		stats.Tenants != 0 || stats.Capacity != 1000 || stats.Used != 0 || stats.Pending != 0 || stats.Revision != 0 {
		t.Fatalf("Stats() = %+v, want zero counters", stats)
	}
	if got := broker.LastConsume(); got != (impl.ConsumeReceipt{}) {
		t.Fatalf("LastConsume() = %+v, want zero", got)
	}
	if got := broker.LastRelease(); got != (impl.ReleaseReceipt{}) {
		t.Fatalf("LastRelease() = %+v, want zero", got)
	}
	if got := broker.LastQuota(); got != (impl.QuotaReceipt{}) {
		t.Fatalf("LastQuota() = %+v, want zero", got)
	}
	if got := broker.LastPreempt(); got != (impl.PreemptReport{}) {
		t.Fatalf("LastPreempt() = %+v, want zero", got)
	}
	if got := broker.LastCapacity(); got != (impl.CapacityView{}) {
		t.Fatalf("LastCapacity() = %+v, want zero", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate() on an empty broker: %v", err)
	}
}

func TestConfigureBounds(t *testing.T) {
	broker := newBroker(t)
	base := testBrokerConfig()
	for _, bad := range []impl.Config{
		{MaxTenants: 0, MaxPlans: 3, MaxScan: 32},
		{MaxTenants: 6, MaxPlans: 0, MaxScan: 32},
		{MaxTenants: 6, MaxPlans: 3, MaxScan: 0},
		{MaxTenants: -1, MaxPlans: 3, MaxScan: 32},
	} {
		if err := broker.Configure(bad); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", bad, err)
		}
	}
	if got := broker.Config(); got != base {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, base)
	}
	wide := impl.Config{MaxTenants: 9, MaxPlans: 5, MaxScan: 40}
	before := broker.Generation()
	wantNoBrokerErr(t, broker.Configure(wide), "Configure(wide)")
	if broker.Generation() != before+1 {
		t.Fatalf("Generation() after an accepted configure = %d, want %d", broker.Generation(), before+1)
	}
	if got := broker.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	addTenant(t, broker, "a", 1, 100, 300)
	addTenant(t, broker, "b", 1, 100, 300)
	tight := impl.Config{MaxTenants: 1, MaxPlans: 5, MaxScan: 40}
	if err := broker.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the tenant count = %v, want ErrConfig", err)
	}
	if got := broker.Config(); got != wide {
		t.Fatalf("Config() after the rejected tightening = %+v, want %+v", got, wide)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAddTenantsAndPriorityOrder(t *testing.T) {
	broker := newBroker(t)
	first := addTenant(t, broker, "a", 3, 100, 300)
	if first != (impl.TenantView{Name: "a", Priority: 3, Guarantee: 100, Quota: 300, Revision: 1}) {
		t.Fatalf("AddTenant(a) = %+v, want a new tenant at revision 1", first)
	}
	addTenant(t, broker, "b", 2, 150, 400)
	addTenant(t, broker, "c", 1, 100, 300)
	if _, err := broker.AddTenant("a", 3, 100, 300); !errors.Is(err, impl.ErrDuplicateTenant) {
		t.Fatalf("repeated AddTenant = %v, want ErrDuplicateTenant", err)
	}
	if _, err := broker.AddTenant("d", 1, 200, 100); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddTenant with the guarantee above the quota = %v, want ErrArgument", err)
	}
	if _, err := broker.AddTenant("e", 0, 100, 100); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddTenant with a zero priority = %v, want ErrArgument", err)
	}
	if _, err := broker.AddTenant("", 1, 100, 100); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddTenant with an empty name = %v, want ErrArgument", err)
	}
	wantStrings(t, "Tenants()", broker.Tenants(), []string{"a", "b", "c"})
	wantStrings(t, "PriorityOrder()", broker.PriorityOrder(), []string{"a", "b", "c"})
	wantQuotas := []impl.TenantQuota{
		{Name: "a", Priority: 3, Guarantee: 100, Quota: 300},
		{Name: "b", Priority: 2, Guarantee: 150, Quota: 400},
		{Name: "c", Priority: 1, Guarantee: 100, Quota: 300},
	}
	if got := broker.QuotaTable(); !slices.Equal(got, wantQuotas) {
		t.Fatalf("QuotaTable() = %+v, want %+v", got, wantQuotas)
	}
	wantUsage := []impl.TenantUsage{
		{Name: "a", Quota: 300},
		{Name: "b", Quota: 400},
		{Name: "c", Quota: 300},
	}
	if got := broker.UsageTable(); !slices.Equal(got, wantUsage) {
		t.Fatalf("UsageTable() = %+v, want %+v", got, wantUsage)
	}
	if got := broker.Summary(); got != (impl.Summary{
		Tenants: 3, Capacity: 1000, Quota: 1000, Guarantee: 350, Revision: 3,
	}) {
		t.Fatalf("Summary() = %+v, want three tenants at full quota", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConsumeAndReleaseUsage(t *testing.T) {
	broker := newBroker(t)
	addTenant(t, broker, "a", 2, 100, 300)
	receipt := consumeQuota(t, broker, "a", 200)
	if receipt != (impl.ConsumeReceipt{
		Tenant: "a", Amount: 200, Usage: 200, Quota: 300, Scanned: receipt.Scanned, Revision: 2,
	}) {
		t.Fatalf("Consume(a, 200) = %+v, want usage 200 at revision 2", receipt)
	}
	if _, err := broker.Consume("a", 150); !errors.Is(err, impl.ErrQuota) {
		t.Fatalf("Consume above the quota = %v, want ErrQuota", err)
	}
	released := releaseQuota(t, broker, "a", 50)
	if released != (impl.ReleaseReceipt{
		Tenant: "a", Amount: 50, Usage: 150, Quota: 300, Scanned: released.Scanned, Revision: 3,
	}) {
		t.Fatalf("Release(a, 50) = %+v, want usage 150 at revision 3", released)
	}
	if _, err := broker.Release("a", 200); !errors.Is(err, impl.ErrUsage) {
		t.Fatalf("Release above the usage = %v, want ErrUsage", err)
	}
	if view, ok := broker.Tenant("a"); !ok || view != (impl.TenantView{
		Name: "a", Priority: 2, Guarantee: 100, Quota: 300, Usage: 150, Revision: 3,
	}) {
		t.Fatalf("Tenant(a) = %+v/%v, want usage 150", view, ok)
	}
	if got := broker.LastConsume(); got.Revision != 2 || got.Usage != 200 {
		t.Fatalf("LastConsume() = %+v, want the accepted consumption", got)
	}
	stats := broker.Stats()
	if stats.Consumed != 1 || stats.Released != 1 || stats.Rejected != 2 || stats.Used != 150 {
		t.Fatalf("Stats() = %+v, want one consumption and one release", stats)
	}
	if got := broker.Summary(); got != (impl.Summary{
		Tenants: 1, Capacity: 1000, Used: 150, Quota: 300, Guarantee: 100, Revision: 3,
	}) {
		t.Fatalf("Summary() = %+v, want one partially used tenant", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRequestQuotaChecksCapacityAndUsage(t *testing.T) {
	broker := newBroker(t)
	addTenant(t, broker, "a", 3, 100, 300)
	addTenant(t, broker, "b", 2, 150, 400)
	addTenant(t, broker, "c", 1, 100, 300)
	if _, err := broker.RequestQuota("c", 350); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("RequestQuota above the total capacity = %v, want ErrCapacity", err)
	}
	receipt := requestQuota(t, broker, "c", 250)
	if receipt != (impl.QuotaReceipt{
		Tenant: "c", Quota: 250, Guarantee: 100, TotalQuota: 950, Capacity: 1000, Revision: 4,
	}) {
		t.Fatalf("RequestQuota(c, 250) = %+v, want the quota raised to 250", receipt)
	}
	if _, err := broker.RequestQuota("c", 50); !errors.Is(err, impl.ErrGuarantee) {
		t.Fatalf("RequestQuota below the guarantee = %v, want ErrGuarantee", err)
	}
	consumeQuota(t, broker, "c", 200)
	if _, err := broker.RequestQuota("c", 150); !errors.Is(err, impl.ErrUsage) {
		t.Fatalf("RequestQuota below the usage = %v, want ErrUsage", err)
	}
	if got := broker.LastQuota(); got != receipt {
		t.Fatalf("LastQuota() = %+v, want %+v", got, receipt)
	}
	if got := broker.Capacity(); got != 1000 {
		t.Fatalf("Capacity() = %d, want 1000", got)
	}
	if view, ok := broker.Tenant("c"); !ok || view.Quota != 250 || view.Usage != 200 {
		t.Fatalf("Tenant(c) = %+v/%v, want quota 250 over usage 200", view, ok)
	}
	if got := broker.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCapacityShrinkAndPreemptLowestPriority(t *testing.T) {
	broker := newBroker(t)
	addTenant(t, broker, "a", 3, 100, 300)
	addTenant(t, broker, "b", 2, 150, 400)
	addTenant(t, broker, "c", 1, 100, 300)
	consumeQuota(t, broker, "a", 300)
	consumeQuota(t, broker, "b", 400)
	consumeQuota(t, broker, "c", 300)
	view := setCapacity(t, broker, 900)
	if view != (impl.CapacityView{Capacity: 900, Used: 1000, Pending: 100, Revision: 7}) {
		t.Fatalf("SetCapacity(900) = %+v, want a hundred units pending", view)
	}
	if got := broker.LastCapacity(); got != view {
		t.Fatalf("LastCapacity() = %+v, want %+v", got, view)
	}
	if got := broker.Pending(); got != 100 {
		t.Fatalf("Pending() = %d, want 100", got)
	}
	report := preemptQuota(t, broker, 100)
	if report != (impl.PreemptReport{
		ID: 1, Amount: 100, Reclaimed: 100, Victims: 1, Pending: 0, Scanned: report.Scanned, Revision: 8,
	}) {
		t.Fatalf("Preempt(100) = %+v, want the least important tenant trimmed", report)
	}
	if view, ok := broker.Tenant("c"); !ok || view.Usage != 200 {
		t.Fatalf("Tenant(c) = %+v/%v, want usage 200", view, ok)
	}
	if view, ok := broker.Tenant("a"); !ok || view.Usage != 300 {
		t.Fatalf("Tenant(a) = %+v/%v, want usage 300", view, ok)
	}
	if view, ok := broker.Tenant("b"); !ok || view.Usage != 400 {
		t.Fatalf("Tenant(b) = %+v/%v, want usage 400", view, ok)
	}
	if got := broker.Pending(); got != 0 {
		t.Fatalf("Pending() after the reclaim = %d, want 0", got)
	}
	summary := broker.Summary()
	if summary.Used != 900 || summary.Pending != 0 || summary.Tenants != 3 {
		t.Fatalf("Summary() = %+v, want usage 900 with no pending reclaim", summary)
	}
	stats := broker.Stats()
	if stats.Preempted != 1 || stats.Reclaimed != 100 || stats.Used != 900 {
		t.Fatalf("Stats() = %+v, want one reclaim of a hundred units", stats)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPreemptWalksPrioritiesAndGuarantees(t *testing.T) {
	broker := newBroker(t)
	addTenant(t, broker, "a", 3, 100, 300)
	addTenant(t, broker, "b", 2, 150, 400)
	addTenant(t, broker, "c", 1, 100, 300)
	consumeQuota(t, broker, "a", 300)
	consumeQuota(t, broker, "b", 400)
	consumeQuota(t, broker, "c", 300)
	setCapacity(t, broker, 750)
	report := preemptQuota(t, broker, 250)
	if report.Victims != 2 || report.Reclaimed != 250 || report.Pending != 0 {
		t.Fatalf("Preempt(250) = %+v, want two victims reclaiming 250", report)
	}
	if view, ok := broker.Tenant("c"); !ok || view.Usage != 100 {
		t.Fatalf("Tenant(c) = %+v/%v, want usage at the guarantee", view, ok)
	}
	if view, ok := broker.Tenant("b"); !ok || view.Usage != 350 {
		t.Fatalf("Tenant(b) = %+v/%v, want usage 350", view, ok)
	}
	if view, ok := broker.Tenant("a"); !ok || view.Usage != 300 {
		t.Fatalf("Tenant(a) = %+v/%v, want the most important tenant untouched", view, ok)
	}
	wantStrings(t, "PriorityOrder()", broker.PriorityOrder(), []string{"a", "b", "c"})
	if got := broker.Stats().Reclaimed; got != 250 {
		t.Fatalf("Stats().Reclaimed = %d, want 250", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedQuotaWrites(t *testing.T) {
	broker := newBroker(t)
	addTenant(t, broker, "a", 1, 100, 300)
	if _, err := broker.Consume("", 10); !errors.Is(err, impl.ErrUnknownTenant) {
		t.Fatalf("Consume for an empty tenant = %v, want ErrUnknownTenant", err)
	}
	if _, err := broker.Consume("ghost", 10); !errors.Is(err, impl.ErrUnknownTenant) {
		t.Fatalf("Consume for an unknown tenant = %v, want ErrUnknownTenant", err)
	}
	if _, err := broker.Consume("a", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Consume with a zero amount = %v, want ErrArgument", err)
	}
	if _, err := broker.Release("a", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Release with a zero amount = %v, want ErrArgument", err)
	}
	if _, err := broker.Release("ghost", 10); !errors.Is(err, impl.ErrUnknownTenant) {
		t.Fatalf("Release for an unknown tenant = %v, want ErrUnknownTenant", err)
	}
	if _, err := broker.Release("a", 10); !errors.Is(err, impl.ErrUsage) {
		t.Fatalf("Release above the usage = %v, want ErrUsage", err)
	}
	if _, err := broker.RequestQuota("ghost", 100); !errors.Is(err, impl.ErrUnknownTenant) {
		t.Fatalf("RequestQuota for an unknown tenant = %v, want ErrUnknownTenant", err)
	}
	if _, err := broker.RequestQuota("a", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RequestQuota with a zero quota = %v, want ErrArgument", err)
	}
	if _, err := broker.AddTenant("a", 1, 100, 300); !errors.Is(err, impl.ErrDuplicateTenant) {
		t.Fatalf("repeated AddTenant = %v, want ErrDuplicateTenant", err)
	}
	if _, err := broker.AddTenant("d", 1, 200, 100); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddTenant with the guarantee above the quota = %v, want ErrArgument", err)
	}
	if _, err := broker.AddTenant("e", 0, 100, 100); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddTenant with a zero priority = %v, want ErrArgument", err)
	}
	if _, err := broker.SetCapacity(0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SetCapacity(0) = %v, want ErrArgument", err)
	}
	if _, err := broker.PreparePreempt(0, broker.Generation()); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("PreparePreempt(0) = %v, want ErrArgument", err)
	}
	if _, err := broker.CommitPreempt(9, broker.Generation()); !errors.Is(err, impl.ErrNoPlan) {
		t.Fatalf("CommitPreempt of an unknown plan = %v, want ErrNoPlan", err)
	}
	if err := broker.AbortPreempt(9); !errors.Is(err, impl.ErrNoPlan) {
		t.Fatalf("AbortPreempt of an unknown plan = %v, want ErrNoPlan", err)
	}
	if got := broker.Stats().Rejected; got != 15 {
		t.Fatalf("Stats().Rejected = %d, want 15", got)
	}
	if got := broker.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want the accepted tenant to leave it at 1", got)
	}
	if got := broker.Summary(); got != (impl.Summary{
		Tenants: 1, Capacity: 1000, Quota: 300, Guarantee: 100, Revision: 1,
	}) {
		t.Fatalf("Summary() = %+v, want one untouched tenant", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPreemptRejectsGuaranteeFloorAndPendingOverflow(t *testing.T) {
	broker := newBroker(t)
	addTenant(t, broker, "a", 3, 100, 300)
	addTenant(t, broker, "b", 2, 150, 400)
	addTenant(t, broker, "c", 1, 100, 300)
	consumeQuota(t, broker, "a", 300)
	consumeQuota(t, broker, "b", 400)
	consumeQuota(t, broker, "c", 300)
	setCapacity(t, broker, 300)
	if got := broker.Pending(); got != 700 {
		t.Fatalf("Pending() = %d, want 700", got)
	}
	if _, err := broker.Preempt(660); !errors.Is(err, impl.ErrGuaranteeFloor) {
		t.Fatalf("Preempt past the guarantees = %v, want ErrGuaranteeFloor", err)
	}
	if _, err := broker.PreparePreempt(701, broker.Generation()); !errors.Is(err, impl.ErrNoPending) {
		t.Fatalf("PreparePreempt above the pending excess = %v, want ErrNoPending", err)
	}
	if _, err := broker.PreparePreempt(0, broker.Generation()); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("PreparePreempt(0) = %v, want ErrArgument", err)
	}
	if _, err := broker.Preempt(-1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Preempt(-1) = %v, want ErrArgument", err)
	}
	if got := broker.Pending(); got != 700 {
		t.Fatalf("Pending() after rejected reclaims = %d, want 700", got)
	}
	if view, ok := broker.Tenant("c"); !ok || view.Usage != 300 {
		t.Fatalf("Tenant(c) = %+v/%v, want the usage untouched", view, ok)
	}
	if got := broker.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCommitPreemptChecksCallerGeneration(t *testing.T) {
	broker := newBroker(t)
	addTenant(t, broker, "a", 3, 100, 300)
	addTenant(t, broker, "b", 2, 150, 400)
	addTenant(t, broker, "c", 1, 100, 300)
	consumeQuota(t, broker, "a", 300)
	consumeQuota(t, broker, "b", 400)
	consumeQuota(t, broker, "c", 300)
	setCapacity(t, broker, 800)
	plan := preparePreempt(t, broker, 100)
	if plan != (impl.PreemptPlan{ID: 1, Amount: 100, Pending: 200, Victims: 1, Generation: 7}) {
		t.Fatalf("PreparePreempt(100) = %+v, want the least important tenant", plan)
	}
	if got := broker.PlanCount(); got != 1 {
		t.Fatalf("PlanCount() = %d, want 1", got)
	}
	if _, err := broker.CommitPreempt(plan.ID, broker.Generation()+1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("CommitPreempt at a generation that is not current = %v, want ErrStaleGeneration", err)
	}
	if got := broker.Pending(); got != 200 {
		t.Fatalf("Pending() after a rejected commit = %d, want 200", got)
	}
	report := commitPreempt(t, broker, plan.ID)
	if report.Reclaimed != 100 || report.Pending != 100 || report.Revision != 8 {
		t.Fatalf("CommitPreempt = %+v, want a hundred units reclaimed", report)
	}
	if got := broker.PlanCount(); got != 0 {
		t.Fatalf("PlanCount() after the commit = %d, want 0", got)
	}
	if got := broker.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTenantAndPlanBudgets(t *testing.T) {
	cfg := impl.Config{MaxTenants: 2, MaxPlans: 1, MaxScan: 16}
	broker := impl.NewQuotaPreemptReclaim(cfg, 300)
	addTenant(t, broker, "a", 1, 50, 100)
	addTenant(t, broker, "b", 1, 50, 100)
	if _, err := broker.AddTenant("c", 1, 50, 100); !errors.Is(err, impl.ErrTenantLimit) {
		t.Fatalf("AddTenant past the tenant budget = %v, want ErrTenantLimit", err)
	}
	consumeQuota(t, broker, "a", 100)
	consumeQuota(t, broker, "b", 100)
	setCapacity(t, broker, 100)
	plan := preparePreempt(t, broker, 100)
	if plan.Victims != 2 {
		t.Fatalf("PreparePreempt(100) = %+v, want both tenants trimmed", plan)
	}
	if _, err := broker.PreparePreempt(100, broker.Generation()); !errors.Is(err, impl.ErrPlanLimit) {
		t.Fatalf("PreparePreempt past the plan budget = %v, want ErrPlanLimit", err)
	}
	wantNoBrokerErr(t, broker.AbortPreempt(plan.ID), "AbortPreempt")
	if got := broker.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if got := broker.Summary(); got != (impl.Summary{
		Tenants: 2, Capacity: 100, Used: 200, Quota: 200, Guarantee: 100, Pending: 100, Revision: 5,
	}) {
		t.Fatalf("Summary() = %+v, want two tenants over a shrunken capacity", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestQuotaAndUsageTablesAgree(t *testing.T) {
	broker := newBroker(t)
	addTenant(t, broker, "a", 3, 100, 300)
	addTenant(t, broker, "b", 2, 150, 400)
	consumeQuota(t, broker, "a", 120)
	consumeQuota(t, broker, "b", 80)
	releaseQuota(t, broker, "a", 20)
	requestQuota(t, broker, "b", 420)
	wantQuotas := []impl.TenantQuota{
		{Name: "a", Priority: 3, Guarantee: 100, Quota: 300},
		{Name: "b", Priority: 2, Guarantee: 150, Quota: 420},
	}
	if got := broker.QuotaTable(); !slices.Equal(got, wantQuotas) {
		t.Fatalf("QuotaTable() = %+v, want %+v", got, wantQuotas)
	}
	wantUsage := []impl.TenantUsage{
		{Name: "a", Quota: 300, Usage: 100},
		{Name: "b", Quota: 420, Usage: 80},
	}
	if got := broker.UsageTable(); !slices.Equal(got, wantUsage) {
		t.Fatalf("UsageTable() = %+v, want %+v", got, wantUsage)
	}
	if view, ok := broker.Tenant("a"); !ok || view != (impl.TenantView{
		Name: "a", Priority: 3, Guarantee: 100, Quota: 300, Usage: 100, Revision: 5,
	}) {
		t.Fatalf("Tenant(a) = %+v/%v, want the quota and usage together", view, ok)
	}
	if view, ok := broker.Tenant("b"); !ok || view != (impl.TenantView{
		Name: "b", Priority: 2, Guarantee: 150, Quota: 420, Usage: 80, Revision: 6,
	}) {
		t.Fatalf("Tenant(b) = %+v/%v, want the quota and usage together", view, ok)
	}
	if got := broker.Summary(); got != (impl.Summary{
		Tenants: 2, Capacity: 1000, Used: 180, Quota: 720, Guarantee: 250, Revision: 6,
	}) {
		t.Fatalf("Summary() = %+v, want two tenants matching both tables", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsTenantLedger(t *testing.T) {
	source := newBroker(t)
	addTenant(t, source, "a", 3, 100, 300)
	addTenant(t, source, "b", 2, 150, 400)
	addTenant(t, source, "c", 1, 100, 300)
	consumeQuota(t, source, "a", 200)
	consumeQuota(t, source, "b", 100)
	consumeQuota(t, source, "c", 50)
	releaseQuota(t, source, "b", 20)
	requestQuota(t, source, "c", 250)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewQuotaPreemptReclaim(impl.Config{MaxTenants: 9, MaxPlans: 9, MaxScan: 90}, 5000)
	wantNoBrokerErr(t, fresh.Restore(data), "Restore")
	if got := fresh.Config(); got != testBrokerConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testBrokerConfig())
	}
	if got := fresh.Capacity(); got != 1000 {
		t.Fatalf("Capacity() after restore = %d, want 1000", got)
	}
	if got := fresh.Generation(); got != 8 {
		t.Fatalf("Generation() after restore = %d, want 8", got)
	}
	tenants := []struct {
		name      string
		priority  int
		guarantee int
		quota     int
		usage     int
		revision  uint64
	}{
		{"a", 3, 100, 300, 200, 4},
		{"b", 2, 150, 400, 80, 7},
		{"c", 1, 100, 250, 50, 8},
	}
	for _, want := range tenants {
		if view, ok := fresh.Tenant(want.name); !ok || view != (impl.TenantView{
			Name: want.name, Priority: want.priority, Guarantee: want.guarantee,
			Quota: want.quota, Usage: want.usage, Revision: want.revision,
		}) {
			t.Fatalf("Tenant(%s) after restore = %+v/%v, want %+v", want.name, view, ok, want)
		}
	}
	wantStrings(t, "Tenants() after restore", fresh.Tenants(), []string{"a", "b", "c"})
	wantStrings(t, "PriorityOrder() after restore", fresh.PriorityOrder(), []string{"a", "b", "c"})
	wantQuotas := []impl.TenantQuota{
		{Name: "a", Priority: 3, Guarantee: 100, Quota: 300},
		{Name: "b", Priority: 2, Guarantee: 150, Quota: 400},
		{Name: "c", Priority: 1, Guarantee: 100, Quota: 250},
	}
	if got := fresh.QuotaTable(); !slices.Equal(got, wantQuotas) {
		t.Fatalf("QuotaTable() after restore = %+v, want %+v", got, wantQuotas)
	}
	wantUsage := []impl.TenantUsage{
		{Name: "a", Quota: 300, Usage: 200},
		{Name: "b", Quota: 400, Usage: 80},
		{Name: "c", Quota: 250, Usage: 50},
	}
	if got := fresh.UsageTable(); !slices.Equal(got, wantUsage) {
		t.Fatalf("UsageTable() after restore = %+v, want %+v", got, wantUsage)
	}
	if got := fresh.Summary(); got != (impl.Summary{
		Tenants: 3, Capacity: 1000, Used: 330, Quota: 950, Guarantee: 350, Revision: 8,
	}) {
		t.Fatalf("Summary() after restore = %+v, want the tenant ledger preserved", got)
	}
	stats := fresh.Stats()
	if stats.Added != 3 || stats.Consumed != 3 || stats.Released != 1 || stats.Resized != 1 || stats.Restores != 1 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	consumed := consumeQuota(t, fresh, "a", 50)
	if consumed.Usage != 250 || consumed.Revision != 9 {
		t.Fatalf("Consume after restore = %+v, want usage 250 at revision 9", consumed)
	}
	if view, ok := fresh.Tenant("a"); !ok || view.Usage != 250 {
		t.Fatalf("Tenant(a) after restore and consumption = %+v/%v, want usage 250", view, ok)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsBadPayloadAtomically(t *testing.T) {
	source := newBroker(t)
	addTenant(t, source, "a", 3, 100, 300)
	consumeQuota(t, source, "a", 120)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newBroker(t)
	wantNoBrokerErr(t, fresh.Restore(data), "Restore")
	beforeSummary := fresh.Summary()
	beforeGeneration := fresh.Generation()
	beforeCapacity := fresh.Capacity()
	beforeTenant, _ := fresh.Tenant("a")
	beforeQuotas := fresh.QuotaTable()
	for _, payload := range [][]byte{nil, []byte("not-a-broker-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore of a %d byte payload = %v, want ErrSnapshot", len(payload), err)
		}
		if got := fresh.Summary(); got != beforeSummary {
			t.Fatalf("Summary() after a rejected payload = %+v, want %+v", got, beforeSummary)
		}
		if got := fresh.Generation(); got != beforeGeneration {
			t.Fatalf("Generation() after a rejected payload = %d, want %d", got, beforeGeneration)
		}
		if got := fresh.Capacity(); got != beforeCapacity {
			t.Fatalf("Capacity() after a rejected payload = %d, want %d", got, beforeCapacity)
		}
		if got, ok := fresh.Tenant("a"); !ok || got != beforeTenant {
			t.Fatalf("Tenant(a) after a rejected payload = %+v/%v, want %+v", got, ok, beforeTenant)
		}
		if got := fresh.QuotaTable(); !slices.Equal(got, beforeQuotas) {
			t.Fatalf("QuotaTable() after a rejected payload = %+v, want %+v", got, beforeQuotas)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelConsumesOnDistinctTenants(t *testing.T) {
	cfg := impl.Config{MaxTenants: 6, MaxPlans: 2, MaxScan: 32}
	broker := impl.NewQuotaPreemptReclaim(cfg, 600)
	tenants := []string{"t1", "t2", "t3", "t4", "t5", "t6"}
	for index, tenant := range tenants {
		addTenant(t, broker, tenant, index+1, 10, 100)
	}
	var wg sync.WaitGroup
	receipts := make(chan impl.ConsumeReceipt, len(tenants))
	failures := make(chan error, len(tenants))
	for _, tenant := range tenants {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			receipt, err := broker.Consume(name, 10)
			if err != nil {
				failures <- err
				return
			}
			receipts <- receipt
		}(tenant)
	}
	wg.Wait()
	close(failures)
	close(receipts)
	for err := range failures {
		t.Fatalf("Consume: %v", err)
	}
	seen := make(map[string]struct{}, len(tenants))
	for receipt := range receipts {
		if _, ok := seen[receipt.Tenant]; ok {
			t.Fatalf("tenant %s was consumed twice", receipt.Tenant)
		}
		seen[receipt.Tenant] = struct{}{}
	}
	if len(seen) != len(tenants) {
		t.Fatalf("consumed for %d tenants, want %d", len(seen), len(tenants))
	}
	for _, tenant := range tenants {
		if view, ok := broker.Tenant(tenant); !ok || view.Usage != 10 {
			t.Fatalf("Tenant(%s) = %+v/%v, want usage 10", tenant, view, ok)
		}
	}
	stats := broker.Stats()
	if stats.Consumed != 6 || stats.Rejected != 0 || stats.Used != 60 || stats.Revision != 12 {
		t.Fatalf("Stats() = %+v, want six consumptions at revision 12", stats)
	}
	if got := broker.Summary(); got != (impl.Summary{
		Tenants: 6, Capacity: 600, Used: 60, Quota: 600, Guarantee: 60, Revision: 12,
	}) {
		t.Fatalf("Summary() = %+v, want six tenants over sixty units", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
