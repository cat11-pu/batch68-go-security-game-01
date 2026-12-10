package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-matter-fabric-acl"
)

func testFabricConfig() impl.Config {
	return impl.Config{
		MaxFabrics:      4,
		MaxACLPerFabric: 8,
		MaxSubjects:     6,
		MaxClusters:     4,
		MaxScan:         32,
	}
}

func newFabricLedger(t *testing.T) *impl.MatterFabricACL {
	t.Helper()
	return impl.NewMatterFabricACL(testFabricConfig())
}

func mustCommission(t *testing.T, ledger *impl.MatterFabricACL, fabric, node string, vendor int32) impl.FabricView {
	t.Helper()
	view, err := ledger.AddFabric(fabric, node, vendor)
	if err != nil {
		t.Fatalf("AddFabric(%s, %s, %d): %v", fabric, node, vendor, err)
	}
	return view
}

func mustSetACL(t *testing.T, ledger *impl.MatterFabricACL, fabric, subject, cluster string, allow bool, authMode int32, expected uint64) impl.ACLView {
	t.Helper()
	view, err := ledger.SetACL(fabric, subject, cluster, allow, authMode, expected)
	if err != nil {
		t.Fatalf("SetACL(%s, %s, %s, %v, %d, %d): %v", fabric, subject, cluster, allow, authMode, expected, err)
	}
	return view
}

func mustCheck(t *testing.T, ledger *impl.MatterFabricACL, fabric, subject, cluster string) impl.Decision {
	t.Helper()
	decision, err := ledger.CheckAccess(fabric, subject, cluster)
	if err != nil {
		t.Fatalf("CheckAccess(%s, %s, %s): %v", fabric, subject, cluster, err)
	}
	checkScan(t, decision.Scanned, ledger.Config().MaxScan)
	return decision
}

func checkScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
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

func TestNewLedgerReportsEmptyShape(t *testing.T) {
	ledger := impl.NewMatterFabricACL(testFabricConfig())
	if got := ledger.Config(); got != testFabricConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testFabricConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.FabricCount(); got != 0 {
		t.Fatalf("FabricCount() = %d, want 0", got)
	}
	if got := ledger.Fabrics(); len(got) != 0 {
		t.Fatalf("Fabrics() = %v, want none", got)
	}
	if view, ok := ledger.Fabric("f1"); ok || view.Fabric != "" {
		t.Fatalf("Fabric(f1) = %+v/%v, want no fabric", view, ok)
	}
	if got := ledger.ACLCount("f1"); got != 0 {
		t.Fatalf("ACLCount(f1) = %d, want 0", got)
	}
	if got := ledger.ACLs("f1"); len(got) != 0 {
		t.Fatalf("ACLs(f1) = %v, want none", got)
	}
	if view, ok := ledger.ACL("f1", "alice", "cluster-a"); ok || view.Subject != "" {
		t.Fatalf("ACL(f1, alice, cluster-a) = %+v/%v, want no entry", view, ok)
	}
	if epoch, ok := ledger.GroupKeyEpoch("f1"); ok || epoch != 0 {
		t.Fatalf("GroupKeyEpoch(f1) = %d/%v, want no fabric", epoch, ok)
	}
	if got := ledger.SubjectsForCluster("cluster-a"); len(got) != 0 {
		t.Fatalf("SubjectsForCluster(cluster-a) = %v, want none", got)
	}
	if got := ledger.FabricsForSubject("alice"); len(got) != 0 {
		t.Fatalf("FabricsForSubject(alice) = %v, want none", got)
	}
	if got := ledger.ClusterMemberCount("cluster-a"); got != 0 {
		t.Fatalf("ClusterMemberCount(cluster-a) = %d, want 0", got)
	}
	if ticket, ok := ledger.PendingRemoval("f1"); ok || ticket.Ticket != "" {
		t.Fatalf("PendingRemoval(f1) = %+v/%v, want no ticket", ticket, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastDecision(); got != (impl.Decision{}) {
		t.Fatalf("LastDecision() = %+v, want zero", got)
	}
	if got := ledger.LastRemoval(); got != (impl.RemovalReport{}) {
		t.Fatalf("LastRemoval() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newFabricLedger(t)
	mustCommission(t, ledger, "f1", "node-1", 4919)
	mustCommission(t, ledger, "f2", "node-2", 4931)
	tight := testFabricConfig()
	tight.MaxFabrics = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the current fabric count = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testFabricConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	if err := ledger.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := testFabricConfig()
	negative.MaxScan = -1
	if err := ledger.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative scan bound = %v, want ErrConfig", err)
	}
	wide := impl.Config{
		MaxFabrics:      6,
		MaxACLPerFabric: 10,
		MaxSubjects:     8,
		MaxClusters:     6,
		MaxScan:         40,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	view := mustCommission(t, ledger, "f3", "node-3", 4931)
	if view != (impl.FabricView{Fabric: "f3", Node: "node-3", Vendor: 4931}) {
		t.Fatalf("AddFabric(f3) = %+v, want a fresh fabric at revision zero", view)
	}
	stats := ledger.Stats()
	if stats.Commissioned != 3 || stats.Rejected != 3 || stats.Fabrics != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three fabrics and three rejections", stats)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCommissionFabricsAndClustersIndexEntries(t *testing.T) {
	ledger := newFabricLedger(t)
	first := mustCommission(t, ledger, "f1", "node-1", 4919)
	if first != (impl.FabricView{Fabric: "f1", Node: "node-1", Vendor: 4919}) {
		t.Fatalf("AddFabric(f1) = %+v, want a fresh fabric", first)
	}
	mustCommission(t, ledger, "f2", "node-2", 4931)
	alice := mustSetACL(t, ledger, "f1", "alice", "cluster-a", true, 1, 0)
	if alice != (impl.ACLView{Fabric: "f1", Subject: "alice", Cluster: "cluster-a", Allow: true, AuthMode: 1, Revision: 1}) {
		t.Fatalf("SetACL(f1, alice) = %+v, want the first entry", alice)
	}
	bob := mustSetACL(t, ledger, "f1", "bob", "cluster-a", false, 1, 1)
	if bob != (impl.ACLView{Fabric: "f1", Subject: "bob", Cluster: "cluster-a", Allow: false, AuthMode: 1, Revision: 2}) {
		t.Fatalf("SetACL(f1, bob) = %+v, want the second entry", bob)
	}
	remote := mustSetACL(t, ledger, "f2", "alice", "cluster-b", true, 2, 0)
	if remote != (impl.ACLView{Fabric: "f2", Subject: "alice", Cluster: "cluster-b", Allow: true, AuthMode: 2, Revision: 1}) {
		t.Fatalf("SetACL(f2, alice) = %+v, want the remote entry", remote)
	}
	if view, ok := ledger.ACL("f1", "alice", "cluster-a"); !ok || view != alice {
		t.Fatalf("ACL(f1, alice) = %+v/%v, want the stored entry", view, ok)
	}
	if got := ledger.ACLs("f1"); !slices.Equal(got, []impl.ACLView{alice, bob}) {
		t.Fatalf("ACLs(f1) = %+v, want alice then bob", got)
	}
	if got := ledger.ACLCount("f1"); got != 2 {
		t.Fatalf("ACLCount(f1) = %d, want 2", got)
	}
	if got := ledger.ACLCount("f2"); got != 1 {
		t.Fatalf("ACLCount(f2) = %d, want 1", got)
	}
	wantStrings(t, "SubjectsForCluster(cluster-a)", ledger.SubjectsForCluster("cluster-a"), []string{"alice", "bob"})
	wantStrings(t, "FabricsForSubject(alice)", ledger.FabricsForSubject("alice"), []string{"f1", "f2"})
	wantStrings(t, "FabricsForSubject(bob)", ledger.FabricsForSubject("bob"), []string{"f1"})
	if got := ledger.ClusterMemberCount("cluster-a"); got != 2 {
		t.Fatalf("ClusterMemberCount(cluster-a) = %d, want 2", got)
	}
	if got := ledger.ClusterMemberCount("cluster-b"); got != 1 {
		t.Fatalf("ClusterMemberCount(cluster-b) = %d, want 1", got)
	}
	if view, ok := ledger.Fabric("f1"); !ok || view != (impl.FabricView{
		Fabric: "f1", Node: "node-1", Vendor: 4919, ACLs: 2, GroupKeyEpoch: 0, Revision: 2,
	}) {
		t.Fatalf("Fabric(f1) = %+v/%v, want two entries at revision 2", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{Fabrics: 2, ACLs: 3, Subjects: 2, Clusters: 2, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want two fabrics over three entries", got)
	}
	stats := ledger.Stats()
	if stats.Commissioned != 2 || stats.ACLSets != 3 || stats.Rejected != 0 ||
		stats.Fabrics != 2 || stats.ACLs != 3 || stats.Subjects != 2 || stats.Clusters != 2 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want two fabrics and three entries", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDecisionCacheWithinCurrentRevision(t *testing.T) {
	ledger := newFabricLedger(t)
	mustCommission(t, ledger, "f1", "node-1", 4919)
	mustSetACL(t, ledger, "f1", "alice", "cluster-a", true, 1, 0)
	miss := mustCheck(t, ledger, "f1", "alice", "cluster-a")
	if miss.Allow != true || miss.AuthMode != 1 || miss.Cached || miss.Revision != 1 || miss.Generation != 2 {
		t.Fatalf("CheckAccess(f1, alice) = %+v, want a fresh allow at revision 1", miss)
	}
	hit := mustCheck(t, ledger, "f1", "alice", "cluster-a")
	if hit.Allow != true || !hit.Cached || hit.Revision != 1 || hit.Generation != 2 {
		t.Fatalf("CheckAccess(f1, alice) again = %+v, want the cached allow", hit)
	}
	mustSetACL(t, ledger, "f1", "alice", "cluster-a", false, 1, 1)
	changed := mustCheck(t, ledger, "f1", "alice", "cluster-a")
	if changed.Allow != false || changed.Cached || changed.Revision != 2 || changed.Generation != 3 {
		t.Fatalf("CheckAccess(f1, alice) after the change = %+v, want a fresh deny at revision 2", changed)
	}
	if again := mustCheck(t, ledger, "f1", "alice", "cluster-a"); !again.Cached || again.Allow != false {
		t.Fatalf("CheckAccess(f1, alice) after the change again = %+v, want the cached deny", again)
	}
	if view, ok := ledger.ACL("f1", "alice", "cluster-a"); !ok || view.Allow || view.Revision != 2 {
		t.Fatalf("ACL(f1, alice) = %+v/%v, want the replaced entry", view, ok)
	}
	unknown := mustCheck(t, ledger, "f1", "carol", "cluster-a")
	if unknown.Allow || unknown.Cached || unknown.Revision != 2 {
		t.Fatalf("CheckAccess(f1, carol) = %+v, want a deny without a cached decision", unknown)
	}
	receipt, err := ledger.CheckAccessAt("f1", "alice", "cluster-a", 2)
	if err != nil {
		t.Fatalf("CheckAccessAt(f1, alice, 2): %v", err)
	}
	checkScan(t, receipt.Scanned, ledger.Config().MaxScan)
	if receipt.Allow || receipt.Revision != 2 {
		t.Fatalf("CheckAccessAt(f1, alice, 2) = %+v, want the current deny", receipt)
	}
	stats := ledger.Stats()
	if stats.Decisions != 6 || stats.CacheHits < 2 || stats.ACLSets != 2 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want six decisions and repeated cache hits", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestUpdateACLReplacesEntry(t *testing.T) {
	ledger := newFabricLedger(t)
	mustCommission(t, ledger, "f1", "node-1", 4919)
	mustSetACL(t, ledger, "f1", "alice", "cluster-a", true, 1, 0)
	mustSetACL(t, ledger, "f1", "alice", "cluster-a", false, 2, 1)
	if got := ledger.ACLCount("f1"); got != 1 {
		t.Fatalf("ACLCount(f1) = %d, want the entry replaced in place", got)
	}
	view, ok := ledger.ACL("f1", "alice", "cluster-a")
	if !ok || view != (impl.ACLView{Fabric: "f1", Subject: "alice", Cluster: "cluster-a", Allow: false, AuthMode: 2, Revision: 2}) {
		t.Fatalf("ACL(f1, alice) = %+v/%v, want the replaced entry at revision 2", view, ok)
	}
	wantStrings(t, "SubjectsForCluster(cluster-a)", ledger.SubjectsForCluster("cluster-a"), []string{"alice"})
	wantStrings(t, "FabricsForSubject(alice)", ledger.FabricsForSubject("alice"), []string{"f1"})
	if got := ledger.ClusterMemberCount("cluster-a"); got != 1 {
		t.Fatalf("ClusterMemberCount(cluster-a) = %d, want 1", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Fabrics: 1, ACLs: 1, Subjects: 1, Clusters: 1, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want one replaced entry", got)
	}
	if got := ledger.Stats().ACLSets; got != 2 {
		t.Fatalf("Stats().ACLSets = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRotateGroupKeyBumpsEpoch(t *testing.T) {
	ledger := newFabricLedger(t)
	mustCommission(t, ledger, "f1", "node-1", 4919)
	mustSetACL(t, ledger, "f1", "alice", "cluster-a", true, 1, 0)
	receipt, err := ledger.RotateGroupKey("f1", 1)
	if err != nil {
		t.Fatalf("RotateGroupKey(f1, 1): %v", err)
	}
	checkScan(t, receipt.Scanned, ledger.Config().MaxScan)
	if receipt.Epoch != 1 || receipt.Revision != 2 || receipt.Invalidated != 0 || receipt.Generation != 3 {
		t.Fatalf("RotateGroupKey(f1, 1) = %+v, want epoch one at revision 2", receipt)
	}
	if epoch, ok := ledger.GroupKeyEpoch("f1"); !ok || epoch != 1 {
		t.Fatalf("GroupKeyEpoch(f1) = %d/%v, want one", epoch, ok)
	}
	if view, ok := ledger.Fabric("f1"); !ok || view != (impl.FabricView{
		Fabric: "f1", Node: "node-1", Vendor: 4919, ACLs: 1, GroupKeyEpoch: 1, Revision: 2,
	}) {
		t.Fatalf("Fabric(f1) = %+v/%v, want the rotated fabric", view, ok)
	}
	decision := mustCheck(t, ledger, "f1", "alice", "cluster-a")
	if decision.Allow != true || decision.Cached || decision.Revision != 2 || decision.Generation != 3 {
		t.Fatalf("CheckAccess(f1, alice) after the rotation = %+v, want a fresh allow", decision)
	}
	stats := ledger.Stats()
	if stats.Rotations != 1 || stats.Decisions != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one rotation and one decision", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRemoveACLEmptiesEntry(t *testing.T) {
	ledger := newFabricLedger(t)
	mustCommission(t, ledger, "f1", "node-1", 4919)
	mustSetACL(t, ledger, "f1", "alice", "cluster-a", true, 1, 0)
	mustSetACL(t, ledger, "f1", "bob", "cluster-a", true, 1, 1)
	receipt, err := ledger.RemoveACL("f1", "alice", "cluster-a", 2)
	if err != nil {
		t.Fatalf("RemoveACL(f1, alice, 2): %v", err)
	}
	checkScan(t, receipt.Scanned, ledger.Config().MaxScan)
	if receipt.Fabric != "f1" || receipt.Subject != "alice" || !receipt.Removed ||
		receipt.ACLs != 1 || receipt.Revision != 3 || receipt.Generation != 4 {
		t.Fatalf("RemoveACL(f1, alice, 2) = %+v, want the entry dropped at revision 3", receipt)
	}
	if view, ok := ledger.ACL("f1", "alice", "cluster-a"); ok || view.Subject != "" {
		t.Fatalf("ACL(f1, alice) = %+v/%v, want it removed", view, ok)
	}
	if got := ledger.ACLCount("f1"); got != 1 {
		t.Fatalf("ACLCount(f1) = %d, want 1", got)
	}
	if got := ledger.ACLs("f1"); len(got) != 1 || got[0].Subject != "bob" {
		t.Fatalf("ACLs(f1) = %+v, want only bob", got)
	}
	if _, err := ledger.RemoveACL("f1", "carol", "cluster-a", 3); !errors.Is(err, impl.ErrUnknownACL) {
		t.Fatalf("RemoveACL for an absent entry = %v, want ErrUnknownACL", err)
	}
	if got := ledger.Stats().ACLRemovals; got != 1 {
		t.Fatalf("Stats().ACLRemovals = %d, want 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBeginConfirmRemovalDropsFabric(t *testing.T) {
	ledger := newFabricLedger(t)
	mustCommission(t, ledger, "f1", "node-1", 4919)
	mustSetACL(t, ledger, "f1", "alice", "cluster-a", true, 1, 0)
	mustSetACL(t, ledger, "f1", "bob", "cluster-a", false, 1, 1)
	ticket, err := ledger.BeginFabricRemoval("f1")
	if err != nil {
		t.Fatalf("BeginFabricRemoval(f1): %v", err)
	}
	if ticket != (impl.RemovalTicket{Ticket: "rm-1", Fabric: "f1", ACLs: 2, Revision: 2}) {
		t.Fatalf("BeginFabricRemoval(f1) = %+v, want the first ticket over two entries", ticket)
	}
	if pending, ok := ledger.PendingRemoval("f1"); !ok || pending != ticket {
		t.Fatalf("PendingRemoval(f1) = %+v/%v, want the open ticket", pending, ok)
	}
	if _, err := ledger.BeginFabricRemoval("f1"); !errors.Is(err, impl.ErrDuplicateTicket) {
		t.Fatalf("second BeginFabricRemoval = %v, want ErrDuplicateTicket", err)
	}
	report, err := ledger.ConfirmFabricRemoval(ticket.Ticket)
	if err != nil {
		t.Fatalf("ConfirmFabricRemoval(%s): %v", ticket.Ticket, err)
	}
	checkScan(t, report.Scanned, ledger.Config().MaxScan)
	if report.Fabric != "f1" || report.Ticket != "rm-1" || report.ACLs != 2 ||
		report.Subjects != 2 || report.Clusters != 1 || report.Invalidated != 0 || report.Generation != 5 {
		t.Fatalf("ConfirmFabricRemoval = %+v, want two entries and two subjects dropped", report)
	}
	if view, ok := ledger.Fabric("f1"); ok || view.Fabric != "" {
		t.Fatalf("Fabric(f1) = %+v/%v, want it removed", view, ok)
	}
	if got := ledger.Fabrics(); len(got) != 0 {
		t.Fatalf("Fabrics() = %+v, want none", got)
	}
	if got := ledger.ACLCount("f1"); got != 0 {
		t.Fatalf("ACLCount(f1) = %d, want 0", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Revision: 5}) {
		t.Fatalf("Summary() = %+v, want an empty ledger at revision 5", got)
	}
	stats := ledger.Stats()
	if stats.Commissioned != 1 || stats.Removals != 1 || stats.Tickets != 1 ||
		stats.Rejected != 1 || stats.Fabrics != 0 || stats.ACLs != 0 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want one removal and one rejection", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAbortRemovalKeepsFabric(t *testing.T) {
	ledger := newFabricLedger(t)
	mustCommission(t, ledger, "f1", "node-1", 4919)
	mustSetACL(t, ledger, "f1", "alice", "cluster-a", true, 1, 0)
	ticket, err := ledger.BeginFabricRemoval("f1")
	if err != nil {
		t.Fatalf("BeginFabricRemoval(f1): %v", err)
	}
	if err := ledger.AbortFabricRemoval(ticket.Ticket); err != nil {
		t.Fatalf("AbortFabricRemoval(%s): %v", ticket.Ticket, err)
	}
	if _, ok := ledger.PendingRemoval("f1"); ok {
		t.Fatalf("PendingRemoval(f1) = true, want the ticket closed")
	}
	if view, ok := ledger.Fabric("f1"); !ok || view.ACLs != 1 || view.Revision != 1 {
		t.Fatalf("Fabric(f1) = %+v/%v, want the fabric untouched", view, ok)
	}
	if got := ledger.ACLCount("f1"); got != 1 {
		t.Fatalf("ACLCount(f1) = %d, want the entry kept", got)
	}
	decision := mustCheck(t, ledger, "f1", "alice", "cluster-a")
	if !decision.Allow || decision.Cached || decision.Revision != 1 {
		t.Fatalf("CheckAccess(f1, alice) = %+v, want the entry to still allow", decision)
	}
	stats := ledger.Stats()
	if stats.Tickets != 1 || stats.Aborts != 1 || stats.Removals != 0 || stats.Fabrics != 1 {
		t.Fatalf("Stats() = %+v, want one ticket and one abort", stats)
	}
	if got := ledger.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedFabricAndACLArguments(t *testing.T) {
	ledger := newFabricLedger(t)
	if _, err := ledger.AddFabric("", "node-1", 4919); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddFabric with an empty fabric = %v, want ErrArgument", err)
	}
	if _, err := ledger.AddFabric("f1", "", 4919); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddFabric with an empty node = %v, want ErrArgument", err)
	}
	if _, err := ledger.AddFabric("f1", "node-1", -1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddFabric with a negative vendor = %v, want ErrArgument", err)
	}
	mustCommission(t, ledger, "f1", "node-1", 4919)
	if _, err := ledger.AddFabric("f1", "node-2", 4931); !errors.Is(err, impl.ErrDuplicateFabric) {
		t.Fatalf("repeated AddFabric = %v, want ErrDuplicateFabric", err)
	}
	if _, err := ledger.SetACL("ghost", "alice", "cluster-a", true, 1, 0); !errors.Is(err, impl.ErrUnknownFabric) {
		t.Fatalf("SetACL for an unknown fabric = %v, want ErrUnknownFabric", err)
	}
	if _, err := ledger.SetACL("f1", "", "cluster-a", true, 1, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SetACL with an empty subject = %v, want ErrArgument", err)
	}
	if _, err := ledger.SetACL("f1", "alice", "", true, 1, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SetACL with an empty cluster = %v, want ErrArgument", err)
	}
	if _, err := ledger.SetACL("f1", "alice", "cluster-a", true, -1, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SetACL with a negative auth mode = %v, want ErrArgument", err)
	}
	if view, ok := ledger.Fabric("f1"); !ok || view.ACLs != 0 || view.Revision != 0 {
		t.Fatalf("Fabric(f1) = %+v/%v, want rejected writes to leave it untouched", view, ok)
	}
	stats := ledger.Stats()
	if stats.Commissioned != 1 || stats.Rejected != 8 || stats.ACLSets != 0 {
		t.Fatalf("Stats() = %+v, want one fabric and eight rejections", stats)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want rejected writes to leave it at 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectUnknownAndClosedTickets(t *testing.T) {
	ledger := newFabricLedger(t)
	mustCommission(t, ledger, "f1", "node-1", 4919)
	mustSetACL(t, ledger, "f1", "alice", "cluster-a", true, 1, 0)
	if _, err := ledger.ConfirmFabricRemoval("ghost"); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("ConfirmFabricRemoval for an unknown ticket = %v, want ErrUnknownTicket", err)
	}
	ticket, err := ledger.BeginFabricRemoval("f1")
	if err != nil {
		t.Fatalf("BeginFabricRemoval(f1): %v", err)
	}
	if err := ledger.AbortFabricRemoval(ticket.Ticket); err != nil {
		t.Fatalf("AbortFabricRemoval(%s): %v", ticket.Ticket, err)
	}
	if _, err := ledger.ConfirmFabricRemoval(ticket.Ticket); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("ConfirmFabricRemoval after the abort = %v, want ErrTicketClosed", err)
	}
	if err := ledger.AbortFabricRemoval(ticket.Ticket); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("repeated AbortFabricRemoval = %v, want ErrTicketClosed", err)
	}
	if got := ledger.ACLCount("f1"); got != 1 {
		t.Fatalf("ACLCount(f1) = %d, want the entry kept", got)
	}
	if got := ledger.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestFabricSubjectClusterAndACLLimits(t *testing.T) {
	cfg := impl.Config{
		MaxFabrics:      2,
		MaxACLPerFabric: 2,
		MaxSubjects:     2,
		MaxClusters:     1,
		MaxScan:         32,
	}
	ledger := impl.NewMatterFabricACL(cfg)
	mustCommission(t, ledger, "f1", "node-1", 4919)
	mustCommission(t, ledger, "f2", "node-2", 4931)
	if _, err := ledger.AddFabric("f3", "node-3", 4931); !errors.Is(err, impl.ErrFabricLimit) {
		t.Fatalf("AddFabric past the fabric capacity = %v, want ErrFabricLimit", err)
	}
	mustSetACL(t, ledger, "f1", "alice", "cluster-a", true, 1, 0)
	mustSetACL(t, ledger, "f1", "bob", "cluster-a", true, 1, 1)
	if _, err := ledger.SetACL("f1", "carol", "cluster-a", true, 1, 2); !errors.Is(err, impl.ErrACLLimit) {
		t.Fatalf("SetACL past the per-fabric capacity = %v, want ErrACLLimit", err)
	}
	if _, err := ledger.SetACL("f2", "alice", "cluster-b", true, 1, 0); !errors.Is(err, impl.ErrClusterLimit) {
		t.Fatalf("SetACL with a new cluster past the capacity = %v, want ErrClusterLimit", err)
	}
	if _, err := ledger.SetACL("f2", "carol", "cluster-a", true, 1, 0); !errors.Is(err, impl.ErrSubjectLimit) {
		t.Fatalf("SetACL with a new subject past the capacity = %v, want ErrSubjectLimit", err)
	}
	mustSetACL(t, ledger, "f2", "alice", "cluster-a", true, 1, 0)
	stats := ledger.Stats()
	if stats.Fabrics != 2 || stats.ACLs != 3 || stats.Subjects != 2 || stats.Clusters != 1 || stats.Rejected != 4 {
		t.Fatalf("Stats() = %+v, want three entries over two subjects and four rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanBudgetOnDecisionsAndRemovals(t *testing.T) {
	ledger := newFabricLedger(t)
	mustCommission(t, ledger, "f1", "node-1", 4919)
	mustCommission(t, ledger, "f2", "node-2", 4931)
	mustSetACL(t, ledger, "f1", "alice", "cluster-a", true, 1, 0)
	mustSetACL(t, ledger, "f1", "bob", "cluster-a", true, 1, 1)
	mustSetACL(t, ledger, "f1", "carol", "cluster-a", true, 2, 2)
	mustSetACL(t, ledger, "f2", "alice", "cluster-b", true, 1, 0)
	mustSetACL(t, ledger, "f2", "bob", "cluster-b", true, 1, 1)
	max := ledger.Config().MaxScan
	decision := mustCheck(t, ledger, "f1", "alice", "cluster-a")
	if decision.Allow != true {
		t.Fatalf("CheckAccess(f1, alice) = %+v, want an allow", decision)
	}
	remove, err := ledger.RemoveACL("f1", "carol", "cluster-a", 3)
	if err != nil {
		t.Fatalf("RemoveACL(f1, carol, 3): %v", err)
	}
	checkScan(t, remove.Scanned, max)
	rotate, err := ledger.RotateGroupKey("f2", 2)
	if err != nil {
		t.Fatalf("RotateGroupKey(f2, 2): %v", err)
	}
	checkScan(t, rotate.Scanned, max)
	ticket, err := ledger.BeginFabricRemoval("f2")
	if err != nil {
		t.Fatalf("BeginFabricRemoval(f2): %v", err)
	}
	report, err := ledger.ConfirmFabricRemoval(ticket.Ticket)
	if err != nil {
		t.Fatalf("ConfirmFabricRemoval(%s): %v", ticket.Ticket, err)
	}
	checkScan(t, report.Scanned, max)
	if got := ledger.Stats().Scanned; got < 1 || got > max {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", got, max)
	}
	if got := ledger.Generation(); got != 11 {
		t.Fatalf("Generation() = %d, want 11", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsLedger(t *testing.T) {
	source := newFabricLedger(t)
	mustCommission(t, source, "f1", "node-1", 4919)
	mustSetACL(t, source, "f1", "alice", "cluster-a", true, 1, 0)
	mustSetACL(t, source, "f1", "bob", "cluster-a", false, 1, 1)
	rotated, err := source.RotateGroupKey("f1", 2)
	if err != nil {
		t.Fatalf("RotateGroupKey(f1, 2): %v", err)
	}
	if rotated.Revision != 3 {
		t.Fatalf("RotateGroupKey(f1, 2) = %+v, want revision 3", rotated)
	}
	mustCommission(t, source, "f2", "node-2", 4931)
	mustSetACL(t, source, "f2", "carol", "cluster-b", true, 2, 0)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewMatterFabricACL(impl.Config{
		MaxFabrics:      9,
		MaxACLPerFabric: 12,
		MaxSubjects:     10,
		MaxClusters:     8,
		MaxScan:         48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testFabricConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 6 {
		t.Fatalf("Generation() after restore = %d, want 6", got)
	}
	if got := fresh.FabricCount(); got != 2 {
		t.Fatalf("FabricCount() after restore = %d, want 2", got)
	}
	if view, ok := fresh.Fabric("f1"); !ok || view != (impl.FabricView{
		Fabric: "f1", Node: "node-1", Vendor: 4919, ACLs: 2, GroupKeyEpoch: 1, Revision: 3,
	}) {
		t.Fatalf("Fabric(f1) after restore = %+v/%v, want the rotated fabric", view, ok)
	}
	if epoch, ok := fresh.GroupKeyEpoch("f1"); !ok || epoch != 1 {
		t.Fatalf("GroupKeyEpoch(f1) after restore = %d/%v, want one", epoch, ok)
	}
	if view, ok := fresh.ACL("f1", "bob", "cluster-a"); !ok || view.Revision != 2 || view.Allow {
		t.Fatalf("ACL(f1, bob) after restore = %+v/%v, want the deny", view, ok)
	}
	wantStrings(t, "SubjectsForCluster(cluster-a)", fresh.SubjectsForCluster("cluster-a"), []string{"alice", "bob"})
	wantStrings(t, "FabricsForSubject(carol)", fresh.FabricsForSubject("carol"), []string{"f2"})
	decision := mustCheck(t, fresh, "f1", "alice", "cluster-a")
	if !decision.Allow || decision.Cached || decision.Revision != 3 {
		t.Fatalf("CheckAccess(f1, alice) after restore = %+v, want the restored allow", decision)
	}
	mustCommission(t, fresh, "f3", "node-3", 4931)
	if view := mustSetACL(t, fresh, "f1", "dave", "cluster-a", true, 1, 3); view.Revision != 4 {
		t.Fatalf("SetACL after restore = %+v, want revision 4", view)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-fabric-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.FabricCount(); got != 3 {
			t.Fatalf("FabricCount() after rejected payload %d = %d, want 3", i, got)
		}
		if view, ok := fresh.ACL("f1", "dave", "cluster-a"); !ok || view.Revision != 4 {
			t.Fatalf("ACL(f1, dave) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelDecisionsOnDistinctFabrics(t *testing.T) {
	ledger := newFabricLedger(t)
	fabrics := []string{"f1", "f2", "f3", "f4"}
	for _, fabric := range fabrics {
		mustCommission(t, ledger, fabric, "node-"+fabric, 4919)
	}
	for _, fabric := range fabrics {
		mustSetACL(t, ledger, fabric, "alice", "cluster-a", true, 1, 0)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(fabrics))
	for _, fabric := range fabrics {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if _, err := ledger.CheckAccess(id, "alice", "cluster-a"); err != nil {
				failures <- err
			}
		}(fabric)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("CheckAccess: %v", err)
	}
	for _, fabric := range fabrics {
		view, ok := ledger.Fabric(fabric)
		if !ok || view.ACLs != 1 {
			t.Fatalf("Fabric(%s) = %+v/%v, want one entry", fabric, view, ok)
		}
	}
	if got := ledger.Stats().Decisions; got != 4 {
		t.Fatalf("Stats().Decisions = %d, want 4", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Fabrics: 4, ACLs: 4, Subjects: 1, Clusters: 1, Decisions: 4, Revision: 8}) {
		t.Fatalf("Summary() = %+v, want four fabrics over one subject", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
