package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-dhcpv6-pd-lease"
)

func testDelegatorConfig() impl.DelegatorConfig {
	return impl.DelegatorConfig{
		MaxPools:         8,
		MaxLeases:        16,
		MaxLeasesPerDUID: 4,
		MaxComparisons:   8,
		QuarantineTTL:    300,
	}
}

func newTestDelegator(t *testing.T) *impl.PrefixDelegator {
	t.Helper()
	return impl.NewPrefixDelegator(testDelegatorConfig())
}

func addTestPool(t *testing.T, d *impl.PrefixDelegator, id, base string, capacity int) impl.Pool {
	t.Helper()
	pool, err := d.AddPool(id, base, capacity)
	if err != nil {
		t.Fatalf("AddPool(%q) failed: %v", id, err)
	}
	return pool
}

func delegateTestLease(t *testing.T, d *impl.PrefixDelegator, duid, pool string, now, ttl int64) impl.Lease {
	t.Helper()
	lease, err := d.Delegate(duid, pool, now, ttl)
	if err != nil {
		t.Fatalf("Delegate(%q, %q) failed: %v", duid, pool, err)
	}
	return lease
}

func TestConfigureReplacesDelegatorBounds(t *testing.T) {
	d := newTestDelegator(t)
	next := impl.DelegatorConfig{
		MaxPools:         16,
		MaxLeases:        32,
		MaxLeasesPerDUID: 8,
		MaxComparisons:   4,
		QuarantineTTL:    600,
	}
	if err := d.Configure(next); err != nil {
		t.Fatalf("Configure failed: %v", err)
	}
	if got := d.Config(); got != next {
		t.Fatalf("Config() = %+v, want %+v", got, next)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	d := newTestDelegator(t)
	cases := []impl.DelegatorConfig{
		{MaxPools: 0, MaxLeases: 4, MaxLeasesPerDUID: 2, MaxComparisons: 4, QuarantineTTL: 300},
		{MaxPools: 4, MaxLeases: 0, MaxLeasesPerDUID: 2, MaxComparisons: 4, QuarantineTTL: 300},
		{MaxPools: 4, MaxLeases: 4, MaxLeasesPerDUID: 0, MaxComparisons: 4, QuarantineTTL: 300},
		{MaxPools: 4, MaxLeases: 4, MaxLeasesPerDUID: 2, MaxComparisons: 0, QuarantineTTL: 300},
	}
	for i, cfg := range cases {
		if err := d.Configure(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: Configure(%+v) error = %v, want ErrInvalidArgument", i, cfg, err)
		}
	}
	if got := d.Config(); got != testDelegatorConfig() {
		t.Fatalf("Config() = %+v, want the original bounds", got)
	}
}

func TestFreshDelegatorStartsEmpty(t *testing.T) {
	d := newTestDelegator(t)
	if seq := d.Sequence(); seq != 1 {
		t.Fatalf("Sequence() = %d, want 1", seq)
	}
	if n := d.Pools(); n != 0 {
		t.Fatalf("Pools() = %d, want 0", n)
	}
	if n := d.ActiveLeases(); n != 0 {
		t.Fatalf("ActiveLeases() = %d, want 0", n)
	}
	stats := d.Stats()
	if stats.Pools != 0 || stats.Leases != 0 || stats.Active != 0 || stats.Delegated != 0 {
		t.Fatalf("Stats() = %+v, want empty counters", stats)
	}
	if _, ok := d.Pool("pool-missing"); ok {
		t.Fatalf("Pool of a missing id reported ok")
	}
	if _, ok := d.PoolGeneration("pool-missing"); ok {
		t.Fatalf("PoolGeneration of a missing id reported ok")
	}
}

func TestAddPoolRecordsCapacity(t *testing.T) {
	d := newTestDelegator(t)
	pool := addTestPool(t, d, "pool-1", "2001:db8:10::", 4)
	if pool.ID != "pool-1" || pool.Base != "2001:db8:10::" || pool.Capacity != 4 || pool.Allocated != 0 || pool.Quarantined != 0 || pool.Generation != 1 {
		t.Fatalf("pool = %+v, want pool-1 with capacity 4 at generation 1", pool)
	}
	stored, ok := d.Pool("pool-1")
	if !ok || stored.Capacity != 4 || stored.Generation != 1 {
		t.Fatalf("Pool(pool-1) = %+v/%v, want the registered pool", stored, ok)
	}
	if n := d.PoolFree("pool-1"); n != 4 {
		t.Fatalf("PoolFree = %d, want 4", n)
	}
	if kvno, ok := d.PoolGeneration("pool-1"); !ok || kvno != 1 {
		t.Fatalf("PoolGeneration = %d/%v, want 1/true", kvno, ok)
	}
	if stats := d.Stats(); stats.Pools != 1 {
		t.Fatalf("Stats() = %+v, want one pool", stats)
	}
	if _, err := d.AddPool("pool-1", "2001:db8:30::", 2); !errors.Is(err, impl.ErrPoolExists) {
		t.Fatalf("duplicate pool error = %v, want ErrPoolExists", err)
	}
	if n := d.Pools(); n != 1 {
		t.Fatalf("Pools() = %d, want 1", n)
	}
}

func TestDelegateAllocatesPrefix(t *testing.T) {
	d := newTestDelegator(t)
	addTestPool(t, d, "pool-1", "2001:db8:10::", 4)
	first := delegateTestLease(t, d, "duid-a", "pool-1", 100, 1000)
	if first.ID != "lease-1" || first.DUID != "duid-a" || first.Pool != "pool-1" || first.Prefix != "2001:db8:10::0" || first.State != impl.LeaseActive || first.Expires != 1100 || first.Generation != 1 {
		t.Fatalf("first lease = %+v, want lease-1 on prefix 0 expiring at 1100", first)
	}
	second := delegateTestLease(t, d, "duid-a", "pool-1", 100, 1000)
	if second.ID != "lease-2" || second.Prefix != "2001:db8:10::1" {
		t.Fatalf("second lease = %+v, want lease-2 on prefix 1", second)
	}
	if n := d.PoolFree("pool-1"); n != 2 {
		t.Fatalf("PoolFree = %d, want 2", n)
	}
	if n := d.ActiveLeases(); n != 2 {
		t.Fatalf("ActiveLeases = %d, want 2", n)
	}
	if n := d.DUIDCount("duid-a"); n != 2 {
		t.Fatalf("DUIDCount = %d, want 2", n)
	}
	if leases := d.LeasesOf("duid-a"); len(leases) != 2 || leases[0].ID != "lease-1" || leases[1].ID != "lease-2" {
		t.Fatalf("LeasesOf = %+v, want lease-1 and lease-2", leases)
	}
	if leases := d.PoolLeases("pool-1"); len(leases) != 2 {
		t.Fatalf("PoolLeases = %+v, want two active leases", leases)
	}
	if seq := d.Sequence(); seq != 3 {
		t.Fatalf("Sequence() = %d, want 3", seq)
	}
	if stats := d.Stats(); stats.Delegated != 2 || stats.Active != 2 {
		t.Fatalf("Stats() = %+v, want two delegations", stats)
	}
}

func TestRenewExtendsLease(t *testing.T) {
	d := newTestDelegator(t)
	addTestPool(t, d, "pool-1", "2001:db8:10::", 4)
	lease := delegateTestLease(t, d, "duid-a", "pool-1", 100, 1000)
	renewed, err := d.Renew(lease.ID, "duid-a", 200, 1000)
	if err != nil {
		t.Fatalf("Renew failed: %v", err)
	}
	if renewed.Expires != 1200 || renewed.State != impl.LeaseActive {
		t.Fatalf("renewed lease = %+v, want expiry 1200", renewed)
	}
	stored, ok := d.Lease(lease.ID)
	if !ok || stored.Expires != 1200 || stored.Prefix != lease.Prefix {
		t.Fatalf("Lease = %+v/%v, want the renewed lease", stored, ok)
	}
	if expiry, ok := d.NextExpiry("pool-1"); !ok || expiry != 1200 {
		t.Fatalf("NextExpiry = %d/%v, want 1200/true", expiry, ok)
	}
	if n := d.PoolFree("pool-1"); n != 3 {
		t.Fatalf("PoolFree = %d, want 3", n)
	}
	if stats := d.Stats(); stats.Renewals != 1 || stats.Active != 1 {
		t.Fatalf("Stats() = %+v, want one renewal", stats)
	}
}

func TestReleaseFreesPrefix(t *testing.T) {
	d := newTestDelegator(t)
	addTestPool(t, d, "pool-1", "2001:db8:10::", 4)
	first := delegateTestLease(t, d, "duid-a", "pool-1", 100, 1000)
	delegateTestLease(t, d, "duid-a", "pool-1", 100, 1000)
	released, err := d.Release(first.ID, "duid-a", 200)
	if err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	if released.State != impl.LeaseReleased || released.Prefix != "2001:db8:10::0" {
		t.Fatalf("released lease = %+v, want prefix 0 released", released)
	}
	if n := d.PoolFree("pool-1"); n != 3 {
		t.Fatalf("PoolFree = %d, want 3", n)
	}
	if n := d.ActiveLeases(); n != 1 {
		t.Fatalf("ActiveLeases = %d, want 1", n)
	}
	if n := d.DUIDCount("duid-a"); n != 1 {
		t.Fatalf("DUIDCount = %d, want 1", n)
	}
	if leases := d.PoolLeases("pool-1"); len(leases) != 1 || leases[0].ID != "lease-2" {
		t.Fatalf("PoolLeases = %+v, want only lease-2", leases)
	}
	reused := delegateTestLease(t, d, "duid-b", "pool-1", 300, 1000)
	if reused.ID != "lease-3" || reused.Prefix != "2001:db8:10::0" {
		t.Fatalf("reused lease = %+v, want lease-3 on the lowest free prefix", reused)
	}
	if stats := d.Stats(); stats.Released != 1 || stats.Delegated != 3 {
		t.Fatalf("Stats() = %+v, want one release and three delegations", stats)
	}
}

func TestRenewRejectsExpiredLease(t *testing.T) {
	d := newTestDelegator(t)
	addTestPool(t, d, "pool-1", "2001:db8:10::", 4)
	lease := delegateTestLease(t, d, "duid-a", "pool-1", 100, 100)
	if _, err := d.Renew(lease.ID, "duid-a", 300, 1000); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("expired renewal error = %v, want ErrLeaseExpired", err)
	}
	if n := d.ActiveLeases(); n != 1 {
		t.Fatalf("ActiveLeases = %d, want the lease to remain until expiry is swept", n)
	}
	if removed := d.Expire(300); removed != 1 {
		t.Fatalf("Expire = %d, want 1", removed)
	}
	if n := d.ActiveLeases(); n != 0 {
		t.Fatalf("ActiveLeases = %d, want 0", n)
	}
	if n := d.PoolFree("pool-1"); n != 4 {
		t.Fatalf("PoolFree = %d, want 4", n)
	}
	stored, ok := d.Lease(lease.ID)
	if !ok || stored.State != impl.LeaseExpired {
		t.Fatalf("Lease = %+v/%v, want expired", stored, ok)
	}
	if _, err := d.Renew(lease.ID, "duid-a", 400, 1000); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("renew after expiry error = %v, want ErrLeaseExpired", err)
	}
	if stats := d.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats() = %+v, want one expiry", stats)
	}
}

func TestRenumberPoolInvalidatesLeases(t *testing.T) {
	d := newTestDelegator(t)
	addTestPool(t, d, "pool-1", "2001:db8:10::", 4)
	first := delegateTestLease(t, d, "duid-a", "pool-1", 100, 1000)
	second := delegateTestLease(t, d, "duid-b", "pool-1", 100, 1000)
	pool, revoked, err := d.RenumberPool("pool-1", "2001:db8:20::", 3)
	if err != nil {
		t.Fatalf("RenumberPool failed: %v", err)
	}
	if revoked != 2 || pool.Generation != 2 || pool.Base != "2001:db8:20::" || pool.Capacity != 3 || pool.Allocated != 0 {
		t.Fatalf("pool after renumber = %+v revoked=%d, want generation 2 with two leases revoked", pool, revoked)
	}
	if n := d.PoolFree("pool-1"); n != 3 {
		t.Fatalf("PoolFree = %d, want 3", n)
	}
	for _, lease := range []impl.Lease{first, second} {
		stored, ok := d.Lease(lease.ID)
		if !ok || stored.State != impl.LeaseStale {
			t.Fatalf("lease %s = %+v/%v, want stale", lease.ID, stored, ok)
		}
	}
	if _, err := d.Renew(first.ID, "duid-a", 200, 1000); !errors.Is(err, impl.ErrStaleLease) {
		t.Fatalf("stale renewal error = %v, want ErrStaleLease", err)
	}
	if _, err := d.Release(first.ID, "duid-a", 200); !errors.Is(err, impl.ErrStaleLease) {
		t.Fatalf("stale release error = %v, want ErrStaleLease", err)
	}
	fresh := delegateTestLease(t, d, "duid-c", "pool-1", 300, 1000)
	if fresh.ID != "lease-3" || fresh.Prefix != "2001:db8:20::0" || fresh.Generation != 2 {
		t.Fatalf("fresh lease = %+v, want lease-3 under generation 2", fresh)
	}
	if stats := d.Stats(); stats.Stale != 2 || stats.Active != 1 {
		t.Fatalf("Stats() = %+v, want two stale leases and one active", stats)
	}
}

func TestReleaseRejectsWrongDUID(t *testing.T) {
	d := newTestDelegator(t)
	addTestPool(t, d, "pool-1", "2001:db8:10::", 4)
	lease := delegateTestLease(t, d, "duid-a", "pool-1", 100, 1000)
	if _, err := d.Release(lease.ID, "duid-b", 200); !errors.Is(err, impl.ErrDUIDMismatch) {
		t.Fatalf("wrong duid release error = %v, want ErrDUIDMismatch", err)
	}
	if _, err := d.Renew(lease.ID, "duid-b", 200, 1000); !errors.Is(err, impl.ErrDUIDMismatch) {
		t.Fatalf("wrong duid renew error = %v, want ErrDUIDMismatch", err)
	}
	if _, err := d.Decline(lease.ID, "duid-b", 200); !errors.Is(err, impl.ErrDUIDMismatch) {
		t.Fatalf("wrong duid decline error = %v, want ErrDUIDMismatch", err)
	}
	stored, ok := d.Lease(lease.ID)
	if !ok || stored.State != impl.LeaseActive || stored.Expires != 1100 {
		t.Fatalf("lease after rejected operations = %+v/%v, want it untouched", stored, ok)
	}
	if n := d.ActiveLeases(); n != 1 {
		t.Fatalf("ActiveLeases = %d, want 1", n)
	}
	if stats := d.Stats(); stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want three rejections", stats)
	}
	if _, err := d.Release(lease.ID, "duid-a", 200); err != nil {
		t.Fatalf("release by the owner failed: %v", err)
	}
}

func TestDUIDLeaseCapEnforcedAndReleased(t *testing.T) {
	cfg := testDelegatorConfig()
	cfg.MaxLeasesPerDUID = 2
	d := impl.NewPrefixDelegator(cfg)
	addTestPool(t, d, "pool-1", "2001:db8:10::", 4)
	first := delegateTestLease(t, d, "duid-a", "pool-1", 100, 1000)
	delegateTestLease(t, d, "duid-a", "pool-1", 100, 1000)
	if _, err := d.Delegate("duid-a", "pool-1", 100, 1000); !errors.Is(err, impl.ErrDUIDCap) {
		t.Fatalf("over duid capacity error = %v, want ErrDUIDCap", err)
	}
	if n := d.DUIDCount("duid-a"); n != 2 {
		t.Fatalf("DUIDCount = %d, want 2", n)
	}
	if _, err := d.Release(first.ID, "duid-a", 200); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	replacement := delegateTestLease(t, d, "duid-a", "pool-1", 300, 1000)
	if replacement.Prefix != "2001:db8:10::0" {
		t.Fatalf("replacement prefix = %q, want the released prefix", replacement.Prefix)
	}
	if n := d.DUIDCount("duid-a"); n != 2 {
		t.Fatalf("DUIDCount = %d, want 2", n)
	}
	if n := d.ActiveLeases(); n != 2 {
		t.Fatalf("ActiveLeases = %d, want 2", n)
	}
}

func TestPoolExhaustionAndDeclineQuarantine(t *testing.T) {
	cfg := testDelegatorConfig()
	cfg.MaxLeases = 4
	cfg.QuarantineTTL = 300
	d := impl.NewPrefixDelegator(cfg)
	addTestPool(t, d, "pool-1", "2001:db8:10::", 2)
	first := delegateTestLease(t, d, "duid-a", "pool-1", 100, 1000)
	delegateTestLease(t, d, "duid-b", "pool-1", 100, 1000)
	if _, err := d.Delegate("duid-c", "pool-1", 100, 1000); !errors.Is(err, impl.ErrPoolExhausted) {
		t.Fatalf("exhausted pool error = %v, want ErrPoolExhausted", err)
	}
	declined, err := d.Decline(first.ID, "duid-a", 100)
	if err != nil {
		t.Fatalf("Decline failed: %v", err)
	}
	if declined.State != impl.LeaseDeclined {
		t.Fatalf("declined lease = %+v, want declined", declined)
	}
	pool, ok := d.Pool("pool-1")
	if !ok || pool.Quarantined != 1 || pool.Allocated != 1 {
		t.Fatalf("pool = %+v/%v, want one allocated and one quarantined", pool, ok)
	}
	if n := d.PoolFree("pool-1"); n != 0 {
		t.Fatalf("PoolFree = %d, want 0 while the prefix is quarantined", n)
	}
	if _, err := d.Delegate("duid-c", "pool-1", 200, 1000); !errors.Is(err, impl.ErrPoolExhausted) {
		t.Fatalf("delegation during quarantine error = %v, want ErrPoolExhausted", err)
	}
	reused := delegateTestLease(t, d, "duid-c", "pool-1", 500, 1000)
	if reused.Prefix != "2001:db8:10::0" {
		t.Fatalf("reused prefix = %q, want the quarantined prefix after expiry", reused.Prefix)
	}
	if stats := d.Stats(); stats.Declined != 1 || stats.Delegated != 3 {
		t.Fatalf("Stats() = %+v, want one decline and three delegations", stats)
	}
}

func TestSnapshotCarriesPoolsAndLeases(t *testing.T) {
	d := newTestDelegator(t)
	addTestPool(t, d, "pool-1", "2001:db8:10::", 4)
	first := delegateTestLease(t, d, "duid-a", "pool-1", 100, 1000)
	second := delegateTestLease(t, d, "duid-b", "pool-1", 100, 1000)
	if _, err := d.Decline(first.ID, "duid-a", 200); err != nil {
		t.Fatalf("Decline failed: %v", err)
	}
	data, err := d.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewPrefixDelegator(impl.DelegatorConfig{
		MaxPools:         32,
		MaxLeases:        64,
		MaxLeasesPerDUID: 8,
		MaxComparisons:   8,
		QuarantineTTL:    300,
	})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Config(); got != testDelegatorConfig() {
		t.Fatalf("restored config = %+v, want the saved bounds", got)
	}
	pool, ok := restored.Pool("pool-1")
	if !ok || pool.Generation != 1 || pool.Allocated != 1 || pool.Quarantined != 1 {
		t.Fatalf("restored pool = %+v/%v, want one allocated and one quarantined", pool, ok)
	}
	if n := restored.PoolFree("pool-1"); n != 2 {
		t.Fatalf("PoolFree = %d, want 2", n)
	}
	declined, ok := restored.Lease(first.ID)
	if !ok || declined.State != impl.LeaseDeclined || declined.Prefix != "2001:db8:10::0" {
		t.Fatalf("restored declined lease = %+v/%v, want the declined prefix 0", declined, ok)
	}
	active, ok := restored.Lease(second.ID)
	if !ok || active.State != impl.LeaseActive || active.Expires != 1100 {
		t.Fatalf("restored active lease = %+v/%v, want expiry 1100", active, ok)
	}
	renewed, err := restored.Renew(second.ID, "duid-b", 300, 500)
	if err != nil {
		t.Fatalf("Renew after restore failed: %v", err)
	}
	if renewed.Expires != 800 {
		t.Fatalf("renewed expiry = %d, want 800", renewed.Expires)
	}
	third := delegateTestLease(t, restored, "duid-c", "pool-1", 300, 1000)
	if third.ID != "lease-3" || third.Prefix != "2001:db8:10::2" {
		t.Fatalf("third lease = %+v, want lease-3 on prefix 2", third)
	}
	fourth := delegateTestLease(t, restored, "duid-d", "pool-1", 600, 1000)
	if fourth.Prefix != "2001:db8:10::0" {
		t.Fatalf("fourth prefix = %q, want the released quarantine prefix", fourth.Prefix)
	}
	if n := restored.PoolFree("pool-1"); n != 1 {
		t.Fatalf("PoolFree = %d, want 1", n)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	d := newTestDelegator(t)
	addTestPool(t, d, "pool-1", "2001:db8:10::", 4)
	lease := delegateTestLease(t, d, "duid-a", "pool-1", 100, 1000)
	data, err := d.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := d.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := d.Restore(data[:len(data)/2]); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("truncated snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := d.Restore([]byte("{not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage snapshot error = %v, want ErrBadSnapshot", err)
	}
	stored, ok := d.Lease(lease.ID)
	if !ok || stored.State != impl.LeaseActive || stored.Prefix != "2001:db8:10::0" || stored.Expires != 1100 {
		t.Fatalf("lease after rejected restores = %+v/%v, want it untouched", stored, ok)
	}
	if n := d.PoolFree("pool-1"); n != 3 {
		t.Fatalf("PoolFree = %d, want 3", n)
	}
	if n := d.ActiveLeases(); n != 1 {
		t.Fatalf("ActiveLeases = %d, want 1", n)
	}
}

func TestConcurrentDelegationsForDistinctPools(t *testing.T) {
	cfg := testDelegatorConfig()
	cfg.MaxPools = 16
	cfg.MaxLeases = 16
	d := impl.NewPrefixDelegator(cfg)
	const workers = 8
	for i := 0; i < workers; i++ {
		addTestPool(t, d, fmt.Sprintf("pool-%02d", i), fmt.Sprintf("2001:db8:%02d::", i), 1)
	}
	var wg sync.WaitGroup
	leases := make([]impl.Lease, workers)
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			leases[i], errs[i] = d.Delegate(fmt.Sprintf("duid-%02d", i), fmt.Sprintf("pool-%02d", i), 100, 1000)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("delegation %d failed: %v", i, err)
		}
	}
	if n := d.ActiveLeases(); n != workers {
		t.Fatalf("ActiveLeases() = %d, want %d", n, workers)
	}
	for i := 0; i < workers; i++ {
		if leases[i].Generation != 1 || leases[i].State != impl.LeaseActive {
			t.Fatalf("lease %d = %+v, want an active generation 1 lease", i, leases[i])
		}
		if n := d.PoolFree(fmt.Sprintf("pool-%02d", i)); n != 0 {
			t.Fatalf("pool %d free = %d, want 0", i, n)
		}
		if n := d.DUIDCount(fmt.Sprintf("duid-%02d", i)); n != 1 {
			t.Fatalf("duid %d count = %d, want 1", i, n)
		}
	}
	if stats := d.Stats(); stats.Delegated != workers {
		t.Fatalf("Stats() = %+v, want %d delegations", stats, workers)
	}
}
