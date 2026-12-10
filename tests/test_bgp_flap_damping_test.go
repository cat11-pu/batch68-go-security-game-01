package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-bgp-flap-damping-cache"
)

func testBGPConfig() impl.Config {
	return impl.Config{
		MaxPeers:           4,
		MaxPrefixesPerPeer: 4,
		MaxPenaltyRows:     4,
		FlapPenalty:        300,
		SuppressThreshold:  800,
		ReuseThreshold:     400,
		MaxScan:            32,
	}
}

func newBGPLedger(t *testing.T) *impl.BGPFlapDampingLedger {
	t.Helper()
	return impl.NewBGPFlapDampingLedger(testBGPConfig())
}

func mustPeer(t *testing.T, ledger *impl.BGPFlapDampingLedger, peer string) impl.PeerView {
	t.Helper()
	view, err := ledger.AddPeer(peer)
	if err != nil {
		t.Fatalf("AddPeer(%s): %v", peer, err)
	}
	return view
}

func mustAnnounce(t *testing.T, ledger *impl.BGPFlapDampingLedger, peer, prefix, path string, generation uint64) impl.RouteReceipt {
	t.Helper()
	receipt, err := ledger.Announce(peer, prefix, path, generation)
	if err != nil {
		t.Fatalf("Announce(%s, %s, %s, %d): %v", peer, prefix, path, generation, err)
	}
	checkBGPScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func mustWithdraw(t *testing.T, ledger *impl.BGPFlapDampingLedger, peer, prefix string, generation uint64) impl.RouteReceipt {
	t.Helper()
	receipt, err := ledger.Withdraw(peer, prefix, generation)
	if err != nil {
		t.Fatalf("Withdraw(%s, %s, %d): %v", peer, prefix, generation, err)
	}
	checkBGPScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func mustFlap(t *testing.T, ledger *impl.BGPFlapDampingLedger, peer, prefix string, generation uint64) impl.FlapReceipt {
	t.Helper()
	receipt, err := ledger.ObserveFlap(peer, prefix, generation)
	if err != nil {
		t.Fatalf("ObserveFlap(%s, %s, %d): %v", peer, prefix, generation, err)
	}
	checkBGPScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func checkBGPScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func TestNewLedgerReportsEmptyShape(t *testing.T) {
	ledger := impl.NewBGPFlapDampingLedger(testBGPConfig())
	if got := ledger.Config(); got != testBGPConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testBGPConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.PeerCount(); got != 0 {
		t.Fatalf("PeerCount() = %d, want 0", got)
	}
	if got := ledger.Peers(); len(got) != 0 {
		t.Fatalf("Peers() = %v, want none", got)
	}
	if view, ok := ledger.Peer("p1"); ok || view.Peer != "" {
		t.Fatalf("Peer(p1) = %+v/%v, want none", view, ok)
	}
	if got := ledger.RouteCount("p1"); got != 0 {
		t.Fatalf("RouteCount(p1) = %d, want 0", got)
	}
	if got := ledger.Routes("p1"); len(got) != 0 {
		t.Fatalf("Routes(p1) = %v, want none", got)
	}
	if view, ok := ledger.Prefix("10.0.0.0/24"); ok || view.Prefix != "" {
		t.Fatalf("Prefix(10.0.0.0/24) = %+v/%v, want none", view, ok)
	}
	if view, ok := ledger.Penalty("p1", "10.0.0.0/24"); ok || view.Prefix != "" {
		t.Fatalf("Penalty(p1, 10.0.0.0/24) = %+v/%v, want none", view, ok)
	}
	if got := ledger.Suppressed(); len(got) != 0 {
		t.Fatalf("Suppressed() = %v, want none", got)
	}
	if got := ledger.PendingReuse(); len(got) != 0 {
		t.Fatalf("PendingReuse() = %v, want none", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastFlap(); got != (impl.FlapReceipt{}) {
		t.Fatalf("LastFlap() = %+v, want zero", got)
	}
	if got := ledger.LastReset(); got != (impl.ResetReport{}) {
		t.Fatalf("LastReset() = %+v, want zero", got)
	}
	if got := ledger.LastPrune(); got != (impl.PruneReport{}) {
		t.Fatalf("LastPrune() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newBGPLedger(t)
	mustPeer(t, ledger, "p1")
	mustPeer(t, ledger, "p2")
	tight := testBGPConfig()
	tight.MaxPeers = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the peer count = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testBGPConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	if err := ledger.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := testBGPConfig()
	negative.FlapPenalty = -1
	if err := ledger.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative flap penalty = %v, want ErrConfig", err)
	}
	inverted := testBGPConfig()
	inverted.ReuseThreshold = inverted.SuppressThreshold
	if err := ledger.Configure(inverted); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with reuse at the suppression threshold = %v, want ErrConfig", err)
	}
	wide := impl.Config{
		MaxPeers:           6,
		MaxPrefixesPerPeer: 6,
		MaxPenaltyRows:     6,
		FlapPenalty:        500,
		SuppressThreshold:  1000,
		ReuseThreshold:     500,
		MaxScan:            40,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	view := mustPeer(t, ledger, "p3")
	if view != (impl.PeerView{Peer: "p3", Generation: 1}) {
		t.Fatalf("AddPeer(p3) = %+v, want a fresh peer", view)
	}
	stats := ledger.Stats()
	if stats.Peers != 3 || stats.Rejected != 4 || stats.PeersHeld != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three peers and four rejections", stats)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAddPeerStartsAtFirstGeneration(t *testing.T) {
	ledger := newBGPLedger(t)
	peer := mustPeer(t, ledger, "p1")
	if peer != (impl.PeerView{Peer: "p1", Generation: 1}) {
		t.Fatalf("AddPeer(p1) = %+v, want generation one without routes", peer)
	}
	if got, ok := ledger.Peer("p1"); !ok || got != peer {
		t.Fatalf("Peer(p1) = %+v/%v, want the registered peer", got, ok)
	}
	if got := ledger.Peers(); !slices.Equal(got, []impl.PeerView{peer}) {
		t.Fatalf("Peers() = %+v, want p1", got)
	}
	if got := ledger.RouteCount("p1"); got != 0 {
		t.Fatalf("RouteCount(p1) = %d, want 0", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Peers: 1, Revision: 1}) {
		t.Fatalf("Summary() = %+v, want one peer", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{Peers: 1, PeersHeld: 1, Revision: 1}) {
		t.Fatalf("Stats() = %+v, want one peer", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAnnounceAndWithdrawPrefix(t *testing.T) {
	ledger := newBGPLedger(t)
	mustPeer(t, ledger, "p1")
	receipt := mustAnnounce(t, ledger, "p1", "10.0.0.0/24", "65000 65001", 1)
	receipt.Scanned = 0
	if receipt != (impl.RouteReceipt{
		Peer: "p1", Prefix: "10.0.0.0/24", Path: "65000 65001", State: "announced", Revision: 2,
	}) {
		t.Fatalf("Announce = %+v, want the prefix announced at revision 2", receipt)
	}
	if view, ok := ledger.Prefix("10.0.0.0/24"); !ok || view != (impl.RouteView{
		Prefix: "10.0.0.0/24", Peer: "p1", Path: "65000 65001", State: "announced",
	}) {
		t.Fatalf("Prefix(10.0.0.0/24) = %+v/%v, want the announced route", view, ok)
	}
	if got := ledger.RouteCount("p1"); got != 1 {
		t.Fatalf("RouteCount(p1) = %d, want 1", got)
	}
	withdraw := mustWithdraw(t, ledger, "p1", "10.0.0.0/24", 1)
	withdraw.Scanned = 0
	if withdraw != (impl.RouteReceipt{
		Peer: "p1", Prefix: "10.0.0.0/24", Path: "65000 65001", State: "withdrawn", Revision: 3,
	}) {
		t.Fatalf("Withdraw = %+v, want the prefix withdrawn at revision 3", withdraw)
	}
	again := mustAnnounce(t, ledger, "p1", "10.0.0.0/24", "65000 65002", 1)
	if again.State != "announced" || again.Path != "65000 65002" || again.Revision != 4 {
		t.Fatalf("Announce after the withdrawal = %+v, want the route announced again", again)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Peers: 1, Routes: 1, Announced: 1, Withdrawn: 0, Revision: 4,
	}) {
		t.Fatalf("Summary() = %+v, want one announced route", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestObserveFlapSuppressesAndReuseReleases(t *testing.T) {
	ledger := newBGPLedger(t)
	mustPeer(t, ledger, "p1")
	mustAnnounce(t, ledger, "p1", "10.0.0.0/24", "65000 65001", 1)
	first := mustFlap(t, ledger, "p1", "10.0.0.0/24", 1)
	if first.Penalty != 300 || first.Suppressed || first.Revision != 3 {
		t.Fatalf("first ObserveFlap = %+v, want a sub-threshold penalty", first)
	}
	mustFlap(t, ledger, "p1", "10.0.0.0/24", 1)
	third := mustFlap(t, ledger, "p1", "10.0.0.0/24", 1)
	if third.Penalty != 900 || !third.Suppressed || third.Revision != 5 {
		t.Fatalf("third ObserveFlap = %+v, want the prefix damped", third)
	}
	if got, ok := ledger.Penalty("p1", "10.0.0.0/24"); !ok || got != (impl.PenaltyView{
		Prefix: "10.0.0.0/24", Peer: "p1", Penalty: 900, Suppressed: true,
	}) {
		t.Fatalf("Penalty = %+v/%v, want the damped record", got, ok)
	}
	if got := ledger.Suppressed(); !slices.Equal(got, []string{"10.0.0.0/24"}) {
		t.Fatalf("Suppressed() = %v, want the damped prefix", got)
	}
	if _, err := ledger.Announce("p1", "10.0.0.0/24", "65000 65003", 1); !errors.Is(err, impl.ErrSuppressed) {
		t.Fatalf("Announce while damped = %v, want ErrSuppressed", err)
	}
	decay, err := ledger.DecayPenalties("p1", 1)
	if err != nil {
		t.Fatalf("DecayPenalties(p1, 1): %v", err)
	}
	if decay.Reduced != 450 || decay.Suppressed != 1 || decay.Revision != 6 {
		t.Fatalf("DecayPenalties = %+v, want the penalty halved", decay)
	}
	if _, err := ledger.MarkReusable("10.0.0.0/24"); !errors.Is(err, impl.ErrStillDamped) {
		t.Fatalf("MarkReusable above the reuse threshold = %v, want ErrStillDamped", err)
	}
	if _, err := ledger.DecayPenalties("p1", 1); err != nil {
		t.Fatalf("second DecayPenalties(p1, 1): %v", err)
	}
	if got := ledger.PendingReuse(); !slices.Equal(got, []string{"10.0.0.0/24"}) {
		t.Fatalf("PendingReuse() = %v, want the damped prefix", got)
	}
	reuse, err := ledger.MarkReusable("10.0.0.0/24")
	if err != nil {
		t.Fatalf("MarkReusable(10.0.0.0/24): %v", err)
	}
	if reuse != (impl.ReuseReport{Prefix: "10.0.0.0/24", Peer: "p1", Penalty: 225, Released: true, Revision: 8}) {
		t.Fatalf("MarkReusable = %+v, want the prefix released at revision 8", reuse)
	}
	if got := ledger.Suppressed(); len(got) != 0 {
		t.Fatalf("Suppressed() = %v, want none", got)
	}
	final := mustAnnounce(t, ledger, "p1", "10.0.0.0/24", "65000 65004", 1)
	if final.State != "announced" || final.Revision != 9 {
		t.Fatalf("Announce after reuse = %+v, want the route accepted again", final)
	}
	stats := ledger.Stats()
	if stats.Flaps != 3 || stats.Reused != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want three flaps, one reuse and two rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestResetPeerAdvancesGeneration(t *testing.T) {
	ledger := newBGPLedger(t)
	mustPeer(t, ledger, "p1")
	mustAnnounce(t, ledger, "p1", "10.0.0.0/24", "65000 65001", 1)
	mustWithdraw(t, ledger, "p1", "10.0.0.0/24", 1)
	mustFlap(t, ledger, "p1", "10.0.0.0/24", 1)
	report, err := ledger.ResetPeer("p1", 2)
	if err != nil {
		t.Fatalf("ResetPeer(p1, 2): %v", err)
	}
	checkBGPScan(t, report.Scanned, ledger.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.ResetReport{Peer: "p1", Generation: 2, Routes: 1, Penalties: 1, Released: 0, Revision: 5}) {
		t.Fatalf("ResetPeer(p1, 2) = %+v, want generation two at revision 5", report)
	}
	if view, ok := ledger.Peer("p1"); !ok || view.Generation != 2 || view.Routes != 1 || view.Penalties != 0 {
		t.Fatalf("Peer(p1) = %+v/%v, want generation two without penalties", view, ok)
	}
	if _, ok := ledger.Penalty("p1", "10.0.0.0/24"); ok {
		t.Fatalf("Penalty after the reset = true, want the record dropped")
	}
	if view, ok := ledger.Prefix("10.0.0.0/24"); !ok || view.State != "withdrawn" {
		t.Fatalf("Prefix after the reset = %+v/%v, want the route withdrawn", view, ok)
	}
	announce := mustAnnounce(t, ledger, "p1", "10.0.0.0/24", "65000 65009", 2)
	if announce.State != "announced" || announce.Revision != 6 {
		t.Fatalf("Announce after the reset = %+v, want the new generation accepted", announce)
	}
	if got := ledger.LastReset(); got != report {
		t.Fatalf("LastReset() = %+v, want %+v", got, report)
	}
	stats := ledger.Stats()
	if stats.Resets != 1 || stats.Flaps != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one reset and one flap", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDecayAndPruneDropZeroPenalties(t *testing.T) {
	ledger := newBGPLedger(t)
	mustPeer(t, ledger, "p1")
	mustAnnounce(t, ledger, "p1", "10.0.0.0/24", "65000 65001", 1)
	mustAnnounce(t, ledger, "p1", "10.0.1.0/24", "65000 65002", 1)
	mustFlap(t, ledger, "p1", "10.0.0.0/24", 1)
	mustFlap(t, ledger, "p1", "10.0.1.0/24", 1)
	decay, err := ledger.DecayPenalties("p1", 9)
	if err != nil {
		t.Fatalf("DecayPenalties(p1, 9): %v", err)
	}
	checkBGPScan(t, decay.Scanned, ledger.Config().MaxScan)
	if decay.Reduced != 600 || decay.Suppressed != 0 || decay.Revision != 6 {
		t.Fatalf("DecayPenalties = %+v, want both penalties fully decayed", decay)
	}
	report, err := ledger.Prune("p1")
	if err != nil {
		t.Fatalf("Prune(p1): %v", err)
	}
	checkBGPScan(t, report.Scanned, ledger.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.PruneReport{Peer: "p1", Dropped: 2, Suppressed: 0, Revision: 7}) {
		t.Fatalf("Prune(p1) = %+v, want two zero records dropped", report)
	}
	if _, ok := ledger.Penalty("p1", "10.0.0.0/24"); ok {
		t.Fatalf("Penalty after the prune = true, want the record dropped")
	}
	again, err := ledger.Prune("p1")
	if err != nil {
		t.Fatalf("repeated Prune(p1): %v", err)
	}
	again.Scanned = 0
	if again != (impl.PruneReport{Peer: "p1", Dropped: 0, Suppressed: 0, Revision: 7}) {
		t.Fatalf("repeated Prune = %+v, want no change at revision 7", again)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Peers: 1, Routes: 2, Announced: 2, Suppressed: 0, Penalties: 0, Revision: 7,
	}) {
		t.Fatalf("Summary() = %+v, want two announced routes without penalties", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedArguments(t *testing.T) {
	ledger := newBGPLedger(t)
	if _, err := ledger.AddPeer(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddPeer with an empty identifier = %v, want ErrArgument", err)
	}
	mustPeer(t, ledger, "p1")
	if _, err := ledger.AddPeer("p1"); !errors.Is(err, impl.ErrDuplicatePeer) {
		t.Fatalf("repeated AddPeer = %v, want ErrDuplicatePeer", err)
	}
	if _, err := ledger.Announce("ghost", "10.0.0.0/24", "65000", 1); !errors.Is(err, impl.ErrUnknownPeer) {
		t.Fatalf("Announce for an unknown peer = %v, want ErrUnknownPeer", err)
	}
	if _, err := ledger.Announce("p1", "", "65000", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Announce with an empty prefix = %v, want ErrArgument", err)
	}
	if _, err := ledger.Announce("p1", "10.0.0.0/24", "", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Announce with an empty path = %v, want ErrArgument", err)
	}
	if _, err := ledger.Announce("p1", "10.0.0.0/24", "65000", 2); !errors.Is(err, impl.ErrPeerGeneration) {
		t.Fatalf("Announce under a future generation = %v, want ErrPeerGeneration", err)
	}
	mustAnnounce(t, ledger, "p1", "10.0.0.0/24", "65000", 1)
	if _, err := ledger.Withdraw("p1", "10.0.9.0/24", 1); !errors.Is(err, impl.ErrUnknownPrefix) {
		t.Fatalf("Withdraw for an unknown prefix = %v, want ErrUnknownPrefix", err)
	}
	if _, err := ledger.ObserveFlap("p1", "10.0.9.0/24", 1); !errors.Is(err, impl.ErrUnknownPrefix) {
		t.Fatalf("ObserveFlap for an unknown prefix = %v, want ErrUnknownPrefix", err)
	}
	if _, err := ledger.ResetPeer("p1", 1); !errors.Is(err, impl.ErrPeerGeneration) {
		t.Fatalf("ResetPeer to the current generation = %v, want ErrPeerGeneration", err)
	}
	if _, err := ledger.ResetPeer("p1", 3); !errors.Is(err, impl.ErrPeerGeneration) {
		t.Fatalf("ResetPeer skipping a generation = %v, want ErrPeerGeneration", err)
	}
	if _, err := ledger.DecayPenalties("p1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DecayPenalties with zero rounds = %v, want ErrArgument", err)
	}
	if _, err := ledger.MarkReusable("10.0.0.0/24"); !errors.Is(err, impl.ErrNotSuppressed) {
		t.Fatalf("MarkReusable for a clean prefix = %v, want ErrNotSuppressed", err)
	}
	if _, err := ledger.Prune("ghost"); !errors.Is(err, impl.ErrUnknownPeer) {
		t.Fatalf("Prune for an unknown peer = %v, want ErrUnknownPeer", err)
	}
	stats := ledger.Stats()
	if stats.Peers != 1 || stats.Routes != 1 || stats.Rejected != 13 {
		t.Fatalf("Stats() = %+v, want one peer over thirteen rejections", stats)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected calls to leave it at 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectSuppressedAndForeignPrefix(t *testing.T) {
	ledger := newBGPLedger(t)
	mustPeer(t, ledger, "p1")
	mustPeer(t, ledger, "p2")
	mustAnnounce(t, ledger, "p1", "10.0.0.0/24", "65000 65001", 1)
	mustAnnounce(t, ledger, "p2", "10.1.0.0/24", "65010 65011", 1)
	mustAnnounce(t, ledger, "p1", "10.2.0.0/24", "65000 65002", 1)
	if _, err := ledger.Announce("p2", "10.2.0.0/24", "65010 65012", 1); !errors.Is(err, impl.ErrPrefixOwned) {
		t.Fatalf("Announce of a prefix held by another peer = %v, want ErrPrefixOwned", err)
	}
	mustFlap(t, ledger, "p1", "10.0.0.0/24", 1)
	mustFlap(t, ledger, "p1", "10.0.0.0/24", 1)
	last := mustFlap(t, ledger, "p1", "10.0.0.0/24", 1)
	if !last.Suppressed {
		t.Fatalf("third ObserveFlap = %+v, want the prefix damped", last)
	}
	if _, err := ledger.Announce("p1", "10.0.0.0/24", "65000 65003", 1); !errors.Is(err, impl.ErrSuppressed) {
		t.Fatalf("Announce of a damped prefix = %v, want ErrSuppressed", err)
	}
	if view, ok := ledger.Peer("p1"); !ok || view.Suppressed != 1 {
		t.Fatalf("Peer(p1) = %+v/%v, want one damped prefix", view, ok)
	}
	if got := ledger.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectFutureGenerations(t *testing.T) {
	ledger := newBGPLedger(t)
	mustPeer(t, ledger, "p1")
	mustAnnounce(t, ledger, "p1", "10.0.0.0/24", "65000", 1)
	if _, err := ledger.Withdraw("p1", "10.0.0.0/24", 2); !errors.Is(err, impl.ErrPeerGeneration) {
		t.Fatalf("Withdraw under a future generation = %v, want ErrPeerGeneration", err)
	}
	if _, err := ledger.ObserveFlap("p1", "10.0.0.0/24", 2); !errors.Is(err, impl.ErrPeerGeneration) {
		t.Fatalf("ObserveFlap under a future generation = %v, want ErrPeerGeneration", err)
	}
	if view, ok := ledger.Prefix("10.0.0.0/24"); !ok || view.State != "announced" {
		t.Fatalf("Prefix after rejected generations = %+v/%v, want it announced", view, ok)
	}
	if got := ledger.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPeerPrefixAndPenaltyQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxPeers:           2,
		MaxPrefixesPerPeer: 3,
		MaxPenaltyRows:     2,
		FlapPenalty:        300,
		SuppressThreshold:  800,
		ReuseThreshold:     400,
		MaxScan:            32,
	}
	ledger := impl.NewBGPFlapDampingLedger(cfg)
	mustPeer(t, ledger, "p1")
	mustPeer(t, ledger, "p2")
	if _, err := ledger.AddPeer("p3"); !errors.Is(err, impl.ErrPeerLimit) {
		t.Fatalf("AddPeer past the peer capacity = %v, want ErrPeerLimit", err)
	}
	mustAnnounce(t, ledger, "p1", "10.0.0.0/24", "65000 1", 1)
	mustAnnounce(t, ledger, "p1", "10.0.1.0/24", "65000 2", 1)
	mustAnnounce(t, ledger, "p1", "10.0.2.0/24", "65000 3", 1)
	if _, err := ledger.Announce("p1", "10.0.3.0/24", "65000 4", 1); !errors.Is(err, impl.ErrPrefixLimit) {
		t.Fatalf("Announce past the prefix capacity = %v, want ErrPrefixLimit", err)
	}
	mustFlap(t, ledger, "p1", "10.0.0.0/24", 1)
	mustFlap(t, ledger, "p1", "10.0.1.0/24", 1)
	third := mustFlap(t, ledger, "p1", "10.0.2.0/24", 1)
	if third.Penalty != 300 || third.Suppressed {
		t.Fatalf("third ObserveFlap = %+v, want the oldest record evicted", third)
	}
	if _, ok := ledger.Penalty("p1", "10.0.0.0/24"); ok {
		t.Fatalf("Penalty of the oldest prefix = true, want it evicted")
	}
	if view, ok := ledger.Penalty("p1", "10.0.2.0/24"); !ok || view.Penalty != 300 {
		t.Fatalf("Penalty of the newest prefix = %+v/%v, want it recorded", view, ok)
	}
	tightPeers := cfg
	tightPeers.MaxPeers = 1
	if err := ledger.Configure(tightPeers); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the peer count = %v, want ErrConfig", err)
	}
	tightPrefixes := cfg
	tightPrefixes.MaxPrefixesPerPeer = 2
	if err := ledger.Configure(tightPrefixes); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the prefix count = %v, want ErrConfig", err)
	}
	zeroRows := cfg
	zeroRows.MaxPenaltyRows = 0
	if err := ledger.Configure(zeroRows); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero penalty budget = %v, want ErrConfig", err)
	}
	wide := impl.Config{
		MaxPeers:           4,
		MaxPrefixesPerPeer: 4,
		MaxPenaltyRows:     4,
		FlapPenalty:        300,
		SuppressThreshold:  800,
		ReuseThreshold:     400,
		MaxScan:            40,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	mustPeer(t, ledger, "p3")
	mustAnnounce(t, ledger, "p1", "10.0.3.0/24", "65000 4", 1)
	stats := ledger.Stats()
	if stats.Peers != 3 || stats.Rejected != 5 || stats.RoutesHeld != 4 || stats.PenaltiesHeld != 2 {
		t.Fatalf("Stats() = %+v, want three peers, four routes and two penalties", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Peers: 3, Routes: 4, Announced: 4, Suppressed: 0, Penalties: 2, Revision: 10,
	}) {
		t.Fatalf("Summary() = %+v, want four announced prefixes", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanBudgetOnFlapAndPrune(t *testing.T) {
	ledger := newBGPLedger(t)
	max := ledger.Config().MaxScan
	mustPeer(t, ledger, "p1")
	mustAnnounce(t, ledger, "p1", "10.0.0.0/24", "65000 1", 1)
	flap := mustFlap(t, ledger, "p1", "10.0.0.0/24", 1)
	checkBGPScan(t, flap.Scanned, max)
	withdraw := mustWithdraw(t, ledger, "p1", "10.0.0.0/24", 1)
	checkBGPScan(t, withdraw.Scanned, max)
	if _, err := ledger.DecayPenalties("p1", 9); err != nil {
		t.Fatalf("DecayPenalties(p1, 9): %v", err)
	}
	prune, err := ledger.Prune("p1")
	if err != nil {
		t.Fatalf("Prune(p1): %v", err)
	}
	checkBGPScan(t, prune.Scanned, max)
	if got := ledger.Stats().Scanned; got < 1 || got > max {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", got, max)
	}
	if got := ledger.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsLedger(t *testing.T) {
	source := newBGPLedger(t)
	mustPeer(t, source, "p1")
	mustPeer(t, source, "p2")
	mustAnnounce(t, source, "p1", "10.0.0.0/24", "65000 1", 1)
	mustAnnounce(t, source, "p1", "10.0.1.0/24", "65000 2", 1)
	mustWithdraw(t, source, "p1", "10.0.1.0/24", 1)
	mustAnnounce(t, source, "p2", "10.2.0.0/24", "65010 1", 1)
	mustFlap(t, source, "p1", "10.0.0.0/24", 1)
	mustFlap(t, source, "p1", "10.0.0.0/24", 1)
	mustFlap(t, source, "p1", "10.0.0.0/24", 1)
	if _, err := source.DecayPenalties("p1", 2); err != nil {
		t.Fatalf("DecayPenalties(p1, 2): %v", err)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewBGPFlapDampingLedger(impl.Config{
		MaxPeers:           8,
		MaxPrefixesPerPeer: 8,
		MaxPenaltyRows:     8,
		FlapPenalty:        500,
		SuppressThreshold:  1500,
		ReuseThreshold:     500,
		MaxScan:            48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testBGPConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 10 {
		t.Fatalf("Generation() after restore = %d, want 10", got)
	}
	if got := fresh.PeerCount(); got != 2 {
		t.Fatalf("PeerCount() after restore = %d, want 2", got)
	}
	if view, ok := fresh.Peer("p1"); !ok || view.Generation != 1 || view.Routes != 2 || view.Suppressed != 1 {
		t.Fatalf("Peer(p1) after restore = %+v/%v, want two routes and one damped prefix", view, ok)
	}
	if view, ok := fresh.Prefix("10.0.1.0/24"); !ok || view.State != "withdrawn" {
		t.Fatalf("Prefix(10.0.1.0/24) after restore = %+v/%v, want the withdrawn route", view, ok)
	}
	if got := fresh.Suppressed(); !slices.Equal(got, []string{"10.0.0.0/24"}) {
		t.Fatalf("Suppressed() after restore = %v, want the damped prefix", got)
	}
	if got := fresh.PendingReuse(); !slices.Equal(got, []string{"10.0.0.0/24"}) {
		t.Fatalf("PendingReuse() after restore = %v, want the decayed prefix", got)
	}
	if _, err := fresh.MarkReusable("10.0.0.0/24"); err != nil {
		t.Fatalf("MarkReusable after restore: %v", err)
	}
	mustAnnounce(t, fresh, "p1", "10.0.0.0/24", "65000 9", 1)
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectedRestoreLeavesLedgerIntact(t *testing.T) {
	ledger := newBGPLedger(t)
	mustPeer(t, ledger, "p1")
	mustAnnounce(t, ledger, "p1", "10.0.0.0/24", "65000 1", 1)
	mustFlap(t, ledger, "p1", "10.0.0.0/24", 1)
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-bgp-snapshot"), data[:len(data)/2]} {
		if err := ledger.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := ledger.Prefix("10.0.0.0/24"); !ok || view.State != "announced" || view.Penalty != 300 {
			t.Fatalf("Prefix after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
		if got := ledger.Suppressed(); len(got) != 0 {
			t.Fatalf("Suppressed() after rejected payload %d = %v, want none", i, got)
		}
	}
	if got := ledger.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelFlapsOnDistinctPeers(t *testing.T) {
	cfg := testBGPConfig()
	cfg.MaxPeers = 8
	ledger := impl.NewBGPFlapDampingLedger(cfg)
	peers := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	for _, peer := range peers {
		mustPeer(t, ledger, peer)
		mustAnnounce(t, ledger, peer, "10."+peer[1:]+".0.0/24", "65000", 1)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(peers))
	for _, peer := range peers {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			prefix := "10." + id[1:] + ".0.0/24"
			if _, err := ledger.ObserveFlap(id, prefix, 1); err != nil {
				failures <- err
			}
		}(peer)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("ObserveFlap: %v", err)
	}
	for _, peer := range peers {
		prefix := "10." + peer[1:] + ".0.0/24"
		if view, ok := ledger.Penalty(peer, prefix); !ok || view.Penalty != 300 {
			t.Fatalf("Penalty(%s) = %+v/%v, want one flap recorded", peer, view, ok)
		}
	}
	if got := ledger.Stats().Flaps; got != 6 {
		t.Fatalf("Stats().Flaps = %d, want 6", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Peers: 6, Routes: 6, Announced: 6, Suppressed: 0, Penalties: 6, Revision: 18,
	}) {
		t.Fatalf("Summary() = %+v, want six peers over six penalties", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
