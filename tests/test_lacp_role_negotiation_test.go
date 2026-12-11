package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch69-go-infra-spanning-tree-root-role"
)

func testLacpPolicy() impl.LacpPolicy {
	return impl.LacpPolicy{
		MaxBundles:                6,
		MaxMembers:                64,
		MaxMembersPerBundle:       8,
		SyncWindowMicros:          500,
		MaxComparesPerNegotiation: 64,
	}
}

func createTestBundle(t *testing.T, a *impl.LacpAggregator, bundleID, actorSystem string, actorKey int) impl.BundleView {
	t.Helper()
	view, err := a.CreateBundle(bundleID, actorSystem, actorKey)
	if err != nil {
		t.Fatalf("CreateBundle(%q,%q,%d): %v", bundleID, actorSystem, actorKey, err)
	}
	return view
}

func addTestMember(t *testing.T, a *impl.LacpAggregator, portID, bundleID string, portPriority, portNumber int) impl.MemberView {
	t.Helper()
	view, err := a.AddMember(portID, bundleID, portPriority, portNumber)
	if err != nil {
		t.Fatalf("AddMember(%q,%q,%d,%d): %v", portID, bundleID, portPriority, portNumber, err)
	}
	return view
}

func negotiateTestMember(t *testing.T, a *impl.LacpAggregator, portID, partnerSystem string, partnerKey, partnerPort, partnerPriority int) impl.MemberView {
	t.Helper()
	view, err := a.Negotiate(portID, impl.PartnerInfo{
		SystemID:     partnerSystem,
		Key:          partnerKey,
		PortNumber:   partnerPort,
		PortPriority: partnerPriority,
	})
	if err != nil {
		t.Fatalf("Negotiate(%q,%q,%d,%d,%d): %v", portID, partnerSystem, partnerKey, partnerPort, partnerPriority, err)
	}
	return view
}

func samePortIDs(got []string, want ...string) bool {
	if len(got) != len(want) {
		return false
	}
	seen := make(map[string]int, len(got))
	for _, id := range got {
		seen[id]++
	}
	for _, id := range want {
		seen[id]--
		if seen[id] < 0 {
			return false
		}
	}
	for _, count := range seen {
		if count != 0 {
			return false
		}
	}
	return true
}

func TestSetPolicyAdoptsLacpBounds(t *testing.T) {
	a := impl.NewLacpAggregator(testLacpPolicy())
	if got := a.Policy(); got != testLacpPolicy() {
		t.Fatalf("Policy() = %+v, want the constructor policy", got)
	}
	next := impl.LacpPolicy{
		MaxBundles:                9,
		MaxMembers:                128,
		MaxMembersPerBundle:       16,
		SyncWindowMicros:          900,
		MaxComparesPerNegotiation: 32,
	}
	if err := a.SetPolicy(next); err != nil {
		t.Fatalf("SetPolicy: %v", err)
	}
	if got := a.Policy(); got != next {
		t.Fatalf("Policy() = %+v, want %+v", got, next)
	}
	bad := next
	bad.SyncWindowMicros = 0
	if err := a.SetPolicy(bad); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("SetPolicy with a zero window = %v, want ErrInvalidArgument", err)
	}
	if got := a.Policy(); got != next {
		t.Fatalf("Policy() after a rejected SetPolicy = %+v, want the previous policy", got)
	}
	if stats := a.Stats(); stats.Bundles != 0 || stats.Members != 0 || stats.Negotiates != 0 {
		t.Fatalf("Stats() = %+v, want an empty aggregator", stats)
	}
}

func TestSetPolicyRejectsInvalidBounds(t *testing.T) {
	a := impl.NewLacpAggregator(testLacpPolicy())
	cases := []impl.LacpPolicy{
		{MaxBundles: 0, MaxMembers: 10, MaxMembersPerBundle: 2, SyncWindowMicros: 10, MaxComparesPerNegotiation: 4},
		{MaxBundles: 2, MaxMembers: 0, MaxMembersPerBundle: 2, SyncWindowMicros: 10, MaxComparesPerNegotiation: 4},
		{MaxBundles: 2, MaxMembers: 10, MaxMembersPerBundle: 0, SyncWindowMicros: 10, MaxComparesPerNegotiation: 4},
		{MaxBundles: 2, MaxMembers: 10, MaxMembersPerBundle: 2, SyncWindowMicros: 0, MaxComparesPerNegotiation: 4},
		{MaxBundles: 2, MaxMembers: 10, MaxMembersPerBundle: 2, SyncWindowMicros: 10, MaxComparesPerNegotiation: 0},
	}
	for i, policy := range cases {
		if err := a.SetPolicy(policy); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: SetPolicy(%+v) = %v, want ErrInvalidArgument", i, policy, err)
		}
	}
	if got := a.Policy(); got != testLacpPolicy() {
		t.Fatalf("Policy() = %+v, want the original policy", got)
	}
}

func TestCreateBundleReportsEmptyState(t *testing.T) {
	a := impl.NewLacpAggregator(testLacpPolicy())
	view := createTestBundle(t, a, "lacp-1", "sw-a", 100)
	want := impl.BundleView{
		BundleID:    "lacp-1",
		ActorSystem: "sw-a",
		ActorKey:    100,
		Generation:  1,
		State:       impl.BundleEmpty,
	}
	if view != want {
		t.Fatalf("CreateBundle = %+v, want %+v", view, want)
	}
	stored, ok := a.BundleInfo("lacp-1")
	if !ok || stored != want {
		t.Fatalf("BundleInfo = %+v/%v, want the new bundle", stored, ok)
	}
	if list := a.BundleIDs(); len(list) != 1 || list[0] != "lacp-1" {
		t.Fatalf("BundleIDs() = %+v, want lacp-1", list)
	}
	if got := a.GenerationOf("lacp-1"); got != 1 {
		t.Fatalf("GenerationOf = %d, want 1", got)
	}
	if stats := a.Stats(); stats.Bundles != 1 || stats.Members != 0 {
		t.Fatalf("Stats() = %+v, want one empty bundle", stats)
	}
	if _, err := a.CreateBundle("lacp-1", "sw-b", 200); !errors.Is(err, impl.ErrBundleExists) {
		t.Fatalf("duplicate bundle = %v, want ErrBundleExists", err)
	}
	if _, err := a.CreateBundle("", "sw-a", 100); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty bundle id = %v, want ErrInvalidArgument", err)
	}
	if _, err := a.CreateBundle("lacp-bad", "sw-a", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero actor key = %v, want ErrInvalidArgument", err)
	}
}

func TestAddMemberReportsActorIdentity(t *testing.T) {
	a := impl.NewLacpAggregator(testLacpPolicy())
	createTestBundle(t, a, "lacp-1", "sw-a", 100)
	view := addTestMember(t, a, "port-1", "lacp-1", 200, 1)
	want := impl.MemberView{
		PortID:        "port-1",
		BundleID:      "lacp-1",
		ActorPriority: 200,
		ActorPort:     1,
		State:         impl.MemberDetached,
		Generation:    1,
	}
	if view != want {
		t.Fatalf("AddMember = %+v, want %+v", view, want)
	}
	stored, ok := a.MemberInfo("port-1")
	if !ok || stored != want {
		t.Fatalf("MemberInfo = %+v/%v, want the new member", stored, ok)
	}
	members := a.MembersOf("lacp-1")
	if len(members) != 1 || members[0] != want {
		t.Fatalf("MembersOf = %+v, want the new member", members)
	}
	info, ok := a.BundleInfo("lacp-1")
	if !ok || info.Members != 1 || info.State != impl.BundleNegotiating {
		t.Fatalf("BundleInfo = %+v/%v, want one member awaiting negotiation", info, ok)
	}
	if stats := a.Stats(); stats.Bundles != 1 || stats.Members != 1 || stats.Negotiating != 0 {
		t.Fatalf("Stats() = %+v, want one detached member", stats)
	}
}

func TestNegotiateSynchronizesMember(t *testing.T) {
	a := impl.NewLacpAggregator(testLacpPolicy())
	createTestBundle(t, a, "lacp-1", "sw-a", 100)
	addTestMember(t, a, "port-1", "lacp-1", 200, 1)
	addTestMember(t, a, "port-2", "lacp-1", 201, 2)

	view := negotiateTestMember(t, a, "port-1", "sw-b", 100, 7, 150)
	if view.State != impl.MemberSynced || view.Generation != 1 {
		t.Fatalf("negotiated member = %+v, want a synced generation-one member", view)
	}
	if view.PartnerSystem != "sw-b" || view.PartnerKey != 100 || view.PartnerPort != 7 || view.PartnerPriority != 150 {
		t.Fatalf("negotiated member = %+v, want the exchanged partner view", view)
	}
	if view.LastSeenMicros != 0 {
		t.Fatalf("LastSeenMicros = %d, want the current clock 0", view.LastSeenMicros)
	}
	if view.Compared <= 0 || view.Compared > testLacpPolicy().MaxComparesPerNegotiation {
		t.Fatalf("Compared = %d, want 1..%d", view.Compared, testLacpPolicy().MaxComparesPerNegotiation)
	}
	if got := a.StateOf("port-1"); got != impl.MemberSynced {
		t.Fatalf("StateOf(port-1) = %q, want synced", got)
	}
	if got := a.SyncedCount("lacp-1"); got != 1 {
		t.Fatalf("SyncedCount = %d, want 1", got)
	}
	info, ok := a.BundleInfo("lacp-1")
	if !ok || info.Members != 2 || info.Synced != 1 || info.Collecting != 0 || info.Distributing != 0 || info.State != impl.BundleNegotiating {
		t.Fatalf("BundleInfo = %+v/%v, want one synced member in a negotiating bundle", info, ok)
	}
	if stats := a.Stats(); stats.Members != 2 || stats.Synced != 1 || stats.Negotiates != 1 {
		t.Fatalf("Stats() = %+v, want one successful negotiation", stats)
	}
	if _, err := a.Negotiate("port-ghost", impl.PartnerInfo{SystemID: "sw-b", Key: 100, PortNumber: 1, PortPriority: 1}); !errors.Is(err, impl.ErrMemberNotFound) {
		t.Fatalf("negotiating an unknown port = %v, want ErrMemberNotFound", err)
	}
}

func TestCollectAndDistributeAdvanceMember(t *testing.T) {
	a := impl.NewLacpAggregator(testLacpPolicy())
	createTestBundle(t, a, "lacp-1", "sw-a", 100)
	addTestMember(t, a, "port-1", "lacp-1", 200, 1)
	addTestMember(t, a, "port-2", "lacp-1", 201, 2)
	negotiateTestMember(t, a, "port-1", "sw-b", 100, 11, 150)
	negotiateTestMember(t, a, "port-2", "sw-b", 100, 12, 150)

	view, err := a.StartCollecting("port-1")
	if err != nil {
		t.Fatalf("StartCollecting(port-1): %v", err)
	}
	if view.State != impl.MemberCollecting {
		t.Fatalf("collecting member = %+v, want collecting", view)
	}
	info, ok := a.BundleInfo("lacp-1")
	if !ok || info.Synced != 1 || info.Collecting != 1 || info.Distributing != 0 || info.State != impl.BundleNegotiating {
		t.Fatalf("BundleInfo = %+v/%v, want one synced and one collecting member", info, ok)
	}
	if _, err := a.StartDistributing("port-1"); !errors.Is(err, impl.ErrBundleNotReady) {
		t.Fatalf("distributing while port-2 is only synced = %v, want ErrBundleNotReady", err)
	}
	if got := a.StateOf("port-1"); got != impl.MemberCollecting {
		t.Fatalf("StateOf(port-1) = %q, want collecting after the rejected distribution", got)
	}

	if _, err := a.StartCollecting("port-2"); err != nil {
		t.Fatalf("StartCollecting(port-2): %v", err)
	}
	info, ok = a.BundleInfo("lacp-1")
	if !ok || info.Collecting != 2 || info.State != impl.BundleCollecting {
		t.Fatalf("BundleInfo = %+v/%v, want both members collecting", info, ok)
	}
	if _, err := a.StartDistributing("port-1"); err != nil {
		t.Fatalf("StartDistributing(port-1): %v", err)
	}
	info, ok = a.BundleInfo("lacp-1")
	if !ok || info.Collecting != 1 || info.Distributing != 1 || info.State != impl.BundleCollecting {
		t.Fatalf("BundleInfo = %+v/%v, want one collecting and one distributing member", info, ok)
	}
	if _, err := a.StartDistributing("port-2"); err != nil {
		t.Fatalf("StartDistributing(port-2): %v", err)
	}
	info, ok = a.BundleInfo("lacp-1")
	if !ok || info.Collecting != 0 || info.Distributing != 2 || info.State != impl.BundleDistributing {
		t.Fatalf("BundleInfo = %+v/%v, want the whole bundle distributing", info, ok)
	}
	if list := a.DistributingPorts("lacp-1"); !samePortIDs(list, "port-1", "port-2") {
		t.Fatalf("DistributingPorts = %+v, want both ports", list)
	}
	if stats := a.Stats(); stats.Distributing != 2 || stats.Negotiates != 2 {
		t.Fatalf("Stats() = %+v, want two distributing members", stats)
	}
	if _, err := a.StartDistributing("port-1"); !errors.Is(err, impl.ErrNotCollecting) {
		t.Fatalf("distributing twice = %v, want ErrNotCollecting", err)
	}
}

func TestSetActorKeyBumpsGenerationAndResets(t *testing.T) {
	a := impl.NewLacpAggregator(testLacpPolicy())
	createTestBundle(t, a, "lacp-1", "sw-a", 100)
	addTestMember(t, a, "port-1", "lacp-1", 200, 1)
	addTestMember(t, a, "port-2", "lacp-1", 201, 2)
	for _, port := range []string{"port-1", "port-2"} {
		negotiateTestMember(t, a, port, "sw-b", 100, 11, 150)
		if _, err := a.StartCollecting(port); err != nil {
			t.Fatalf("StartCollecting(%s): %v", port, err)
		}
		if _, err := a.StartDistributing(port); err != nil {
			t.Fatalf("StartDistributing(%s): %v", port, err)
		}
	}

	view, err := a.SetActorKey("lacp-1", 200)
	if err != nil {
		t.Fatalf("SetActorKey: %v", err)
	}
	want := impl.BundleView{
		BundleID:    "lacp-1",
		ActorSystem: "sw-a",
		ActorKey:    200,
		Generation:  2,
		Members:     2,
		State:       impl.BundleNegotiating,
	}
	if view != want {
		t.Fatalf("SetActorKey = %+v, want %+v", view, want)
	}
	for _, port := range []string{"port-1", "port-2"} {
		member, ok := a.MemberInfo(port)
		if !ok || member.Generation != 2 || member.State != impl.MemberNegotiating {
			t.Fatalf("member %s after the key change = %+v/%v, want generation two and negotiating", port, member, ok)
		}
	}
	if got := a.GenerationOf("lacp-1"); got != 2 {
		t.Fatalf("GenerationOf = %d, want 2", got)
	}
	if _, err := a.StartCollecting("port-1"); !errors.Is(err, impl.ErrNotSynchronized) {
		t.Fatalf("collecting without renegotiating = %v, want ErrNotSynchronized", err)
	}
	if _, err := a.Negotiate("port-1", impl.PartnerInfo{SystemID: "sw-b", Key: 100, PortNumber: 11, PortPriority: 150}); !errors.Is(err, impl.ErrPartnerMismatch) {
		t.Fatalf("old-key partner after the bump = %v, want ErrPartnerMismatch", err)
	}
	if got := a.StateOf("port-1"); got != impl.MemberStandby {
		t.Fatalf("StateOf(port-1) = %q, want standby after the key mismatch", got)
	}
	renewed := negotiateTestMember(t, a, "port-1", "sw-b", 200, 11, 150)
	if renewed.Generation != 2 || renewed.State != impl.MemberSynced {
		t.Fatalf("renewed member = %+v, want a synced generation-two member", renewed)
	}
	if _, err := a.SetActorKey("lacp-1", 200); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("same aggregation key = %v, want ErrInvalidArgument", err)
	}
	if _, err := a.SetActorKey("lacp-1", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero aggregation key = %v, want ErrInvalidArgument", err)
	}
	if stats := a.Stats(); stats.Generations != 1 || stats.Negotiates != 3 {
		t.Fatalf("Stats() = %+v, want one generation change and three negotiations", stats)
	}
}

func TestNegotiateRejectsPartnerMismatch(t *testing.T) {
	a := impl.NewLacpAggregator(testLacpPolicy())
	createTestBundle(t, a, "lacp-1", "sw-a", 100)
	addTestMember(t, a, "port-1", "lacp-1", 200, 1)

	if _, err := a.Negotiate("port-1", impl.PartnerInfo{SystemID: "sw-b", Key: 101, PortNumber: 9, PortPriority: 150}); !errors.Is(err, impl.ErrPartnerMismatch) {
		t.Fatalf("mismatching partner key = %v, want ErrPartnerMismatch", err)
	}
	if got := a.StateOf("port-1"); got != impl.MemberStandby {
		t.Fatalf("StateOf(port-1) = %q, want standby", got)
	}
	if stats := a.Stats(); stats.Standby != 1 || stats.Synced != 0 {
		t.Fatalf("Stats() = %+v, want one standby member", stats)
	}
	if _, err := a.Negotiate("port-1", impl.PartnerInfo{SystemID: "", Key: 100, PortNumber: 9, PortPriority: 150}); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty partner system = %v, want ErrInvalidArgument", err)
	}
	if _, err := a.Negotiate("port-ghost", impl.PartnerInfo{SystemID: "sw-b", Key: 100, PortNumber: 1, PortPriority: 1}); !errors.Is(err, impl.ErrMemberNotFound) {
		t.Fatalf("unknown member = %v, want ErrMemberNotFound", err)
	}
	view := negotiateTestMember(t, a, "port-1", "sw-b", 100, 9, 150)
	if view.State != impl.MemberSynced {
		t.Fatalf("matching partner after the mismatch = %+v, want synced", view)
	}
	if stats := a.Stats(); stats.Synced != 1 || stats.Standby != 0 || stats.Negotiates != 1 {
		t.Fatalf("Stats() = %+v, want one synced member after recovery", stats)
	}
}

func TestCollectRejectsUnsyncedMember(t *testing.T) {
	a := impl.NewLacpAggregator(testLacpPolicy())
	createTestBundle(t, a, "lacp-1", "sw-a", 100)
	addTestMember(t, a, "port-1", "lacp-1", 200, 1)

	if _, err := a.StartCollecting("port-1"); !errors.Is(err, impl.ErrNotSynchronized) {
		t.Fatalf("collecting a detached member = %v, want ErrNotSynchronized", err)
	}
	if _, err := a.StartDistributing("port-1"); !errors.Is(err, impl.ErrNotCollecting) {
		t.Fatalf("distributing a detached member = %v, want ErrNotCollecting", err)
	}
	if _, err := a.StartCollecting("port-ghost"); !errors.Is(err, impl.ErrMemberNotFound) {
		t.Fatalf("collecting an unknown member = %v, want ErrMemberNotFound", err)
	}
	if _, err := a.StartDistributing("port-ghost"); !errors.Is(err, impl.ErrMemberNotFound) {
		t.Fatalf("distributing an unknown member = %v, want ErrMemberNotFound", err)
	}
	info, ok := a.BundleInfo("lacp-1")
	if !ok || info.Members != 1 || info.Collecting != 0 || info.Distributing != 0 || info.State != impl.BundleNegotiating {
		t.Fatalf("BundleInfo = %+v/%v, want the member untouched", info, ok)
	}
}

func TestDistributeRequiresWholeBundleReady(t *testing.T) {
	a := impl.NewLacpAggregator(testLacpPolicy())
	createTestBundle(t, a, "lacp-1", "sw-a", 100)
	for i := 1; i <= 3; i++ {
		port := "port-" + string(rune('0'+i))
		addTestMember(t, a, port, "lacp-1", 200+i, i)
		negotiateTestMember(t, a, port, "sw-b", 100, i, 150)
	}
	if _, err := a.StartCollecting("port-1"); err != nil {
		t.Fatalf("StartCollecting(port-1): %v", err)
	}
	if _, err := a.StartDistributing("port-1"); !errors.Is(err, impl.ErrBundleNotReady) {
		t.Fatalf("distribution with synced peers = %v, want ErrBundleNotReady", err)
	}
	if _, err := a.StartCollecting("port-2"); err != nil {
		t.Fatalf("StartCollecting(port-2): %v", err)
	}
	if _, err := a.StartDistributing("port-1"); !errors.Is(err, impl.ErrBundleNotReady) {
		t.Fatalf("distribution with one synced peer = %v, want ErrBundleNotReady", err)
	}
	if got := a.StateOf("port-1"); got != impl.MemberCollecting {
		t.Fatalf("StateOf(port-1) = %q, want collecting", got)
	}
	if _, err := a.StartCollecting("port-3"); err != nil {
		t.Fatalf("StartCollecting(port-3): %v", err)
	}
	info, ok := a.BundleInfo("lacp-1")
	if !ok || info.Collecting != 3 || info.State != impl.BundleCollecting {
		t.Fatalf("BundleInfo = %+v/%v, want the whole bundle collecting", info, ok)
	}
	if _, err := a.StartDistributing("port-1"); err != nil {
		t.Fatalf("StartDistributing(port-1): %v", err)
	}
	if _, err := a.SetActorKey("lacp-1", 300); err != nil {
		t.Fatalf("SetActorKey: %v", err)
	}
	if _, err := a.StartCollecting("port-1"); !errors.Is(err, impl.ErrNotSynchronized) {
		t.Fatalf("collecting after the generation bump = %v, want ErrNotSynchronized", err)
	}
	if got := a.StateOf("port-1"); got != impl.MemberNegotiating {
		t.Fatalf("StateOf(port-1) = %q, want negotiating after the bump", got)
	}
	if stats := a.Stats(); stats.Generations != 1 {
		t.Fatalf("Stats() = %+v, want one generation change", stats)
	}
}

func TestConcurrentDistinctPortsJoinBundle(t *testing.T) {
	policy := testLacpPolicy()
	policy.MaxMembers = 32
	policy.MaxMembersPerBundle = 32
	a := impl.NewLacpAggregator(policy)
	createTestBundle(t, a, "lacp-1", "sw-a", 100)
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	wg.Add(writers)
	for i := 0; i < writers; i++ {
		go func(n int) {
			defer wg.Done()
			_, errs[n] = a.AddMember("port-"+string(rune('a'+n)), "lacp-1", 200, n+1)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("AddMember %d failed: %v", i, err)
		}
	}
	members := a.MembersOf("lacp-1")
	if len(members) != writers {
		t.Fatalf("MembersOf = %+v, want %d members", members, writers)
	}
	seen := make(map[string]bool, len(members))
	for _, member := range members {
		if seen[member.PortID] {
			t.Fatalf("duplicate member %q in %+v", member.PortID, members)
		}
		seen[member.PortID] = true
	}
	if stats := a.Stats(); stats.Members != writers || stats.Bundles != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want %d members and no rejections", stats, writers)
	}
}
