package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"testing"
	"time"

	impl "gsb/batch69-go-infra-spanning-tree-root-role"
)

func TestDuplicateMemberAndForeignPortRejected(t *testing.T) {
	a := impl.NewLacpAggregator(testLacpPolicy())
	createTestBundle(t, a, "lacp-1", "sw-a", 100)
	createTestBundle(t, a, "lacp-2", "sw-a", 100)
	addTestMember(t, a, "port-1", "lacp-1", 200, 1)

	if _, err := a.AddMember("port-1", "lacp-1", 200, 1); !errors.Is(err, impl.ErrMemberExists) {
		t.Fatalf("duplicate member = %v, want ErrMemberExists", err)
	}
	if _, err := a.AddMember("port-1", "lacp-2", 200, 1); !errors.Is(err, impl.ErrPortBound) {
		t.Fatalf("port bound to another bundle = %v, want ErrPortBound", err)
	}
	if _, err := a.AddMember("port-2", "lacp-1", 200, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero actor port = %v, want ErrInvalidArgument", err)
	}
	if _, err := a.AddMember("port-3", "lacp-ghost", 200, 3); !errors.Is(err, impl.ErrBundleNotFound) {
		t.Fatalf("member of an unknown bundle = %v, want ErrBundleNotFound", err)
	}
	addTestMember(t, a, "port-2", "lacp-1", 201, 2)
	if _, err := a.RemoveMember("port-2"); err != nil {
		t.Fatalf("RemoveMember: %v", err)
	}
	if _, ok := a.MemberInfo("port-2"); ok {
		t.Fatal("MemberInfo reports the removed member")
	}
	addTestMember(t, a, "port-2", "lacp-2", 201, 2)
	if _, err := a.RemoveBundle("lacp-1"); !errors.Is(err, impl.ErrBundleBusy) {
		t.Fatalf("removing a bundle with members = %v, want ErrBundleBusy", err)
	}
	if _, err := a.RemoveMember("port-1"); err != nil {
		t.Fatalf("RemoveMember(port-1): %v", err)
	}
	if _, err := a.RemoveBundle("lacp-1"); err != nil {
		t.Fatalf("RemoveBundle(lacp-1): %v", err)
	}
	if _, ok := a.BundleInfo("lacp-1"); ok {
		t.Fatal("BundleInfo reports the removed bundle")
	}
	if _, err := a.RemoveBundle("lacp-1"); !errors.Is(err, impl.ErrBundleNotFound) {
		t.Fatalf("removing an unknown bundle = %v, want ErrBundleNotFound", err)
	}
	if stats := a.Stats(); stats.Bundles != 1 || stats.Members != 1 {
		t.Fatalf("Stats() = %+v, want one bundle and one member", stats)
	}
}

func TestBundleAndMemberCapsEnforced(t *testing.T) {
	policy := testLacpPolicy()
	policy.MaxBundles = 2
	policy.MaxMembers = 3
	policy.MaxMembersPerBundle = 5
	a := impl.NewLacpAggregator(policy)
	createTestBundle(t, a, "lacp-1", "sw-a", 100)
	createTestBundle(t, a, "lacp-2", "sw-a", 100)
	if _, err := a.CreateBundle("lacp-3", "sw-a", 100); !errors.Is(err, impl.ErrBundleCap) {
		t.Fatalf("bundle over the cap = %v, want ErrBundleCap", err)
	}
	addTestMember(t, a, "port-1", "lacp-1", 200, 1)
	addTestMember(t, a, "port-2", "lacp-1", 201, 2)
	addTestMember(t, a, "port-3", "lacp-2", 202, 3)
	if _, err := a.AddMember("port-4", "lacp-2", 203, 4); !errors.Is(err, impl.ErrMemberCap) {
		t.Fatalf("member over the global cap = %v, want ErrMemberCap", err)
	}
	if stats := a.Stats(); stats.Bundles != 2 || stats.Members != 3 {
		t.Fatalf("Stats() = %+v, want two bundles and three members", stats)
	}

	perBundle := testLacpPolicy()
	perBundle.MaxMembers = 10
	perBundle.MaxMembersPerBundle = 2
	b := impl.NewLacpAggregator(perBundle)
	createTestBundle(t, b, "lacp-1", "sw-a", 100)
	addTestMember(t, b, "port-1", "lacp-1", 200, 1)
	addTestMember(t, b, "port-2", "lacp-1", 201, 2)
	if _, err := b.AddMember("port-3", "lacp-1", 202, 3); !errors.Is(err, impl.ErrBundleMemberCap) {
		t.Fatalf("member over the per-bundle cap = %v, want ErrBundleMemberCap", err)
	}
	if stats := b.Stats(); stats.Members != 2 {
		t.Fatalf("Stats() = %+v, want two members", stats)
	}
}

func TestSyncWindowExpiresMembers(t *testing.T) {
	policy := testLacpPolicy()
	policy.SyncWindowMicros = 500
	a := impl.NewLacpAggregator(policy)
	createTestBundle(t, a, "lacp-1", "sw-a", 100)
	addTestMember(t, a, "port-1", "lacp-1", 200, 1)
	addTestMember(t, a, "port-2", "lacp-1", 201, 2)
	negotiateTestMember(t, a, "port-1", "sw-b", 100, 11, 150)
	negotiateTestMember(t, a, "port-2", "sw-b", 100, 12, 150)

	result, err := a.AdvanceClock(499)
	if err != nil {
		t.Fatalf("AdvanceClock(499): %v", err)
	}
	if result.Expired != 0 || result.NowMicros != 499 {
		t.Fatalf("AdvanceClock(499) = %+v, want no expiry at 499", result)
	}
	if got := a.StateOf("port-1"); got != impl.MemberSynced {
		t.Fatalf("StateOf(port-1) = %q, want synced before the window elapses", got)
	}

	result, err = a.AdvanceClock(500)
	if err != nil {
		t.Fatalf("AdvanceClock(500): %v", err)
	}
	if result.Expired != 2 || result.NowMicros != 500 {
		t.Fatalf("AdvanceClock(500) = %+v, want both members expired at the window boundary", result)
	}
	for _, port := range []string{"port-1", "port-2"} {
		if got := a.StateOf(port); got != impl.MemberExpired {
			t.Fatalf("StateOf(%s) = %q, want expired", port, got)
		}
	}
	if _, err := a.StartCollecting("port-1"); !errors.Is(err, impl.ErrMemberExpired) {
		t.Fatalf("collecting an expired member = %v, want ErrMemberExpired", err)
	}
	renewed := negotiateTestMember(t, a, "port-1", "sw-b", 100, 11, 150)
	if renewed.State != impl.MemberSynced || renewed.LastSeenMicros != 500 {
		t.Fatalf("renewed member = %+v, want synced with LastSeen 500", renewed)
	}
	if result, err = a.AdvanceClock(999); err != nil || result.Expired != 0 {
		t.Fatalf("AdvanceClock(999) = %+v/%v, want no expiry", result, err)
	}
	if result, err = a.AdvanceClock(1000); err != nil || result.Expired != 1 {
		t.Fatalf("AdvanceClock(1000) = %+v/%v, want the renewed member expired", result, err)
	}
	if _, err := a.AdvanceClock(900); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("backwards clock = %v, want ErrInvalidArgument", err)
	}
	if result, err = a.AdvanceClock(1000); err != nil || result.NowMicros != 1000 || result.Expired != 0 {
		t.Fatalf("AdvanceClock(1000) after the rejected step = %+v/%v, want the clock unchanged", result, err)
	}
	if stats := a.Stats(); stats.Expirations != 3 || stats.Expired != 2 || stats.Synced != 0 {
		t.Fatalf("Stats() = %+v, want three expirations and no synced members", stats)
	}
}

func TestExportStateRestoresGenerationsAndTimers(t *testing.T) {
	a := impl.NewLacpAggregator(testLacpPolicy())
	createTestBundle(t, a, "lacp-1", "sw-a", 100)
	addTestMember(t, a, "port-1", "lacp-1", 200, 1)
	addTestMember(t, a, "port-2", "lacp-1", 201, 2)
	if _, err := a.AdvanceClock(1000); err != nil {
		t.Fatalf("AdvanceClock(1000): %v", err)
	}
	negotiateTestMember(t, a, "port-1", "sw-b", 100, 11, 150)
	negotiateTestMember(t, a, "port-2", "sw-b", 100, 12, 150)
	if _, err := a.StartCollecting("port-1"); err != nil {
		t.Fatalf("StartCollecting(port-1): %v", err)
	}
	if _, err := a.SetActorKey("lacp-1", 200); err != nil {
		t.Fatalf("SetActorKey: %v", err)
	}
	if _, err := a.AdvanceClock(1200); err != nil {
		t.Fatalf("AdvanceClock(1200): %v", err)
	}
	negotiateTestMember(t, a, "port-1", "sw-b", 200, 11, 150)
	negotiateTestMember(t, a, "port-2", "sw-b", 200, 12, 150)
	if _, err := a.StartCollecting("port-1"); err != nil {
		t.Fatalf("StartCollecting(port-1) after the bump: %v", err)
	}
	data, err := a.ExportState()
	if err != nil {
		t.Fatalf("ExportState: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportState returned an empty payload")
	}
	before := a.Stats()

	target := impl.NewLacpAggregator(impl.LacpPolicy{
		MaxBundles:                1,
		MaxMembers:                1,
		MaxMembersPerBundle:       1,
		SyncWindowMicros:          1,
		MaxComparesPerNegotiation: 1,
	})
	if _, err := target.CreateBundle("ghost", "sw-z", 1); err != nil {
		t.Fatalf("CreateBundle on the target: %v", err)
	}
	if err := target.ImportState(data); err != nil {
		t.Fatalf("ImportState: %v", err)
	}
	if got := target.Policy(); got != testLacpPolicy() {
		t.Fatalf("Policy after import = %+v, want the exported policy", got)
	}
	if _, ok := target.BundleInfo("ghost"); ok {
		t.Fatal("import kept a bundle that was not in the export")
	}
	info, ok := target.BundleInfo("lacp-1")
	if !ok || info.Generation != 2 || info.ActorKey != 200 || info.Members != 2 || info.Synced != 1 || info.Collecting != 1 || info.Distributing != 0 || info.State != impl.BundleNegotiating {
		t.Fatalf("BundleInfo after import = %+v/%v, want generation two with one collecting member", info, ok)
	}
	if got := target.GenerationOf("lacp-1"); got != 2 {
		t.Fatalf("GenerationOf after import = %d, want 2", got)
	}
	member, ok := target.MemberInfo("port-1")
	if !ok || member.State != impl.MemberCollecting || member.Generation != 2 || member.LastSeenMicros != 1200 {
		t.Fatalf("MemberInfo after import = %+v/%v, want the collecting generation-two member", member, ok)
	}
	if got := target.StateOf("port-2"); got != impl.MemberSynced {
		t.Fatalf("StateOf(port-2) after import = %q, want synced", got)
	}
	if got := target.Stats(); got != before {
		t.Fatalf("Stats after import = %+v, want %+v", got, before)
	}
	if _, err := target.AdvanceClock(1100); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("backwards clock after import = %v, want the exported clock restored", err)
	}
	if result, err := target.AdvanceClock(1699); err != nil || result.Expired != 0 {
		t.Fatalf("AdvanceClock(1699) = %+v/%v, want no expiry", result, err)
	}
	if result, err := target.AdvanceClock(1700); err != nil || result.Expired != 2 {
		t.Fatalf("AdvanceClock(1700) = %+v/%v, want both members expired at the restored boundary", result, err)
	}
	if _, err := target.StartCollecting("port-1"); !errors.Is(err, impl.ErrMemberExpired) {
		t.Fatalf("collecting after the restored window elapsed = %v, want ErrMemberExpired", err)
	}
}

func TestImportStateRejectsMalformedAtomically(t *testing.T) {
	a := impl.NewLacpAggregator(testLacpPolicy())
	createTestBundle(t, a, "lacp-1", "sw-a", 100)
	addTestMember(t, a, "port-1", "lacp-1", 200, 1)
	negotiateTestMember(t, a, "port-1", "sw-b", 100, 11, 150)
	data, err := a.ExportState()
	if err != nil {
		t.Fatalf("ExportState: %v", err)
	}
	corrupt := append([]byte(nil), data...)
	corrupt[len(corrupt)/2] ^= 0xff
	bad := [][]byte{
		nil,
		{},
		[]byte("not-an-lacp-export"),
		data[:len(data)/2],
		corrupt,
		append([]byte{0}, data...),
	}
	for i, payload := range bad {
		if err := a.ImportState(payload); !errors.Is(err, impl.ErrBadState) {
			t.Fatalf("ImportState(payload %d) = %v, want ErrBadState", i, err)
		}
		info, ok := a.BundleInfo("lacp-1")
		if !ok || info.Members != 1 || info.Generation != 1 {
			t.Fatalf("BundleInfo after rejected payload %d = %+v/%v, want the untouched bundle", i, info, ok)
		}
		if got := a.StateOf("port-1"); got != impl.MemberSynced {
			t.Fatalf("StateOf after rejected payload %d = %q, want synced", i, got)
		}
	}
}

func TestWideNegotiationMeetsCompareBudget(t *testing.T) {
	const compareBudget = 64
	for _, total := range []int{50000, 100000} {
		policy := impl.LacpPolicy{
			MaxBundles:                1,
			MaxMembers:                total,
			MaxMembersPerBundle:       total,
			SyncWindowMicros:          1 << 40,
			MaxComparesPerNegotiation: compareBudget,
		}
		a := impl.NewLacpAggregator(policy)
		createTestBundle(t, a, "wide", "sw-wide", 7)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			addTestMember(t, a, fmt.Sprintf("port-%06d", i), "wide", 100, i+1)
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 96<<20 {
			t.Fatalf("%d members use %d bytes, want at most 96 MiB", total, used)
		}

		for i := 0; i < 200; i++ {
			index := (i * 7919) % total
			if _, err := a.Negotiate(fmt.Sprintf("port-%06d", index), impl.PartnerInfo{
				SystemID:     "peer",
				Key:          7,
				PortNumber:   index + 1,
				PortPriority: 100,
			}); err != nil {
				t.Fatalf("warm-up negotiation: %v", err)
			}
		}
		const probes = 2000
		latencies := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			index := (i * 4099) % total
			start := time.Now()
			member, err := a.Negotiate(fmt.Sprintf("port-%06d", index), impl.PartnerInfo{
				SystemID:     "peer",
				Key:          7,
				PortNumber:   index + 1,
				PortPriority: 100,
			})
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("Negotiate(%d): %v", index, err)
			}
			if member.Compared <= 0 || member.Compared > compareBudget {
				t.Fatalf("Negotiate(%d) compared %d records, want 1..%d", index, member.Compared, compareBudget)
			}
			latencies = append(latencies, elapsed)
		}
		sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
		p99 := latencies[len(latencies)*99/100-1]
		if p99 > 1500*time.Microsecond {
			t.Fatalf("%d members p99 negotiation = %v, want at most 1.5ms", total, p99)
		}
		if stats := a.Stats(); stats.Members != total || stats.Bundles != 1 {
			t.Fatalf("Stats() = %+v, want %d members in one bundle", stats, total)
		}
	}
}
