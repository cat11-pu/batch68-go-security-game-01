package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-infra-keepalive-idle-reclaim"
)

func testProbeConfig() impl.ProbeConfig {
	return impl.ProbeConfig{
		MaxPeers:          8,
		MaxProbePerRound:  8,
		IdleTimeoutMillis: 200,
		MaxMissedProbes:   3,
	}
}

func registerTestPeer(t *testing.T, p *impl.ProbeLedger, peerID, remote string, now int64) impl.PeerView {
	t.Helper()
	peer, err := p.RegisterPeer(peerID, remote, now)
	if err != nil {
		t.Fatalf("RegisterPeer(%q, %q, %d) failed: %v", peerID, remote, now, err)
	}
	return peer
}

func TestFreshLedgerStartsWithTicketOne(t *testing.T) {
	p := impl.NewProbeLedger(testProbeConfig())
	if ticket := p.Ticket(); ticket != 1 {
		t.Fatalf("Ticket() = %d, want 1 for a fresh ledger", ticket)
	}
	if ids := p.PeerIDs(); len(ids) != 0 {
		t.Fatalf("PeerIDs() = %v, want no peers", ids)
	}
	if live := p.LiveCount(); live != 0 {
		t.Fatalf("LiveCount = %d, want 0", live)
	}
	if suspect := p.SuspectCount(); suspect != 0 {
		t.Fatalf("SuspectCount = %d, want 0", suspect)
	}
	if stats := p.Stats(); stats.Peers != 0 || stats.Beats != 0 || stats.Rounds != 0 {
		t.Fatalf("Stats() = %+v, want empty counters", stats)
	}
	if got := p.Limits(); got != testProbeConfig() {
		t.Fatalf("Limits() = %+v, want the constructor bounds", got)
	}
}

func TestApplyLimitsReplacesBounds(t *testing.T) {
	p := impl.NewProbeLedger(testProbeConfig())
	next := impl.ProbeConfig{
		MaxPeers:          16,
		MaxProbePerRound:  4,
		IdleTimeoutMillis: 500,
		MaxMissedProbes:   5,
	}
	if err := p.ApplyLimits(next); err != nil {
		t.Fatalf("ApplyLimits failed: %v", err)
	}
	if got := p.Limits(); got != next {
		t.Fatalf("Limits() = %+v, want %+v", got, next)
	}
}

func TestApplyLimitsRejectsInvalidBounds(t *testing.T) {
	p := impl.NewProbeLedger(testProbeConfig())
	cases := []impl.ProbeConfig{
		{MaxPeers: 0, MaxProbePerRound: 4, IdleTimeoutMillis: 500, MaxMissedProbes: 5},
		{MaxPeers: 16, MaxProbePerRound: 0, IdleTimeoutMillis: 500, MaxMissedProbes: 5},
		{MaxPeers: 16, MaxProbePerRound: 4, IdleTimeoutMillis: 0, MaxMissedProbes: 5},
		{MaxPeers: 16, MaxProbePerRound: 4, IdleTimeoutMillis: 500, MaxMissedProbes: 0},
	}
	for i, limits := range cases {
		if err := p.ApplyLimits(limits); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyLimits(%+v) error = %v, want ErrInvalidArgument", i, limits, err)
		}
	}
	if got := p.Limits(); got != testProbeConfig() {
		t.Fatalf("Limits() = %+v, want the original bounds after rejected changes", got)
	}
}

func TestRegisterPeerStartsLive(t *testing.T) {
	p := impl.NewProbeLedger(testProbeConfig())
	peer := registerTestPeer(t, p, "peer-1", "192.0.2.10:443", 100)
	if peer.PeerID != "peer-1" || peer.Remote != "192.0.2.10:443" {
		t.Fatalf("peer = %+v, want the registered identity", peer)
	}
	if peer.State != impl.PeerLive || peer.LastBeat != 100 || peer.Missed != 0 || peer.Seq != 0 {
		t.Fatalf("peer = %+v, want a live first-beat peer", peer)
	}
	if view, ok := p.PeerOf("peer-1"); !ok || view != peer {
		t.Fatalf("PeerOf = %+v/%v, want the registered peer", view, ok)
	}
	if live := p.LiveCount(); live != 1 {
		t.Fatalf("LiveCount = %d, want 1", live)
	}
	if ids := p.PeerIDs(); len(ids) != 1 || ids[0] != "peer-1" {
		t.Fatalf("PeerIDs = %v, want peer-1", ids)
	}
	if stats := p.Stats(); stats.Peers != 1 || stats.Live != 1 || stats.Beats != 0 {
		t.Fatalf("stats = %+v, want one live peer without beats", stats)
	}
}

func TestBeatRefreshesIdleClock(t *testing.T) {
	p := impl.NewProbeLedger(testProbeConfig())
	registerTestPeer(t, p, "peer-1", "192.0.2.11:443", 100)
	first, err := p.Beat("peer-1", 150, 1)
	if err != nil {
		t.Fatalf("first Beat failed: %v", err)
	}
	if first.LastBeat != 150 || first.Seq != 1 || first.State != impl.PeerLive {
		t.Fatalf("first beat = %+v, want a live peer at 150 with sequence 1", first)
	}
	second, err := p.Beat("peer-1", 200, 2)
	if err != nil {
		t.Fatalf("second Beat failed: %v", err)
	}
	if second.LastBeat != 200 || second.Seq != 2 {
		t.Fatalf("second beat = %+v, want sequence 2 at 200", second)
	}
	if _, err := p.ProbeRound(500); err != nil {
		t.Fatalf("ProbeRound failed: %v", err)
	}
	if missed, ok := p.MissedOf("peer-1"); !ok || missed != 1 {
		t.Fatalf("MissedOf = %d/%v, want one missed probe", missed, ok)
	}
	if state, ok := p.StateOf("peer-1"); !ok || state != impl.PeerSuspect {
		t.Fatalf("StateOf = %q/%v, want suspect after the silent round", state, ok)
	}
	recovered, err := p.Beat("peer-1", 520, 3)
	if err != nil {
		t.Fatalf("recovering Beat failed: %v", err)
	}
	if recovered.State != impl.PeerLive || recovered.Missed != 0 || recovered.Seq != 3 {
		t.Fatalf("recovered peer = %+v, want a live peer with the miss reset", recovered)
	}
	if since, _ := p.LastBeatOf("peer-1"); since != 520 {
		t.Fatalf("LastBeatOf = %d, want 520", since)
	}
	if stats := p.Stats(); stats.Beats != 3 || stats.Live != 1 {
		t.Fatalf("stats = %+v, want three beats on one live peer", stats)
	}
}

func TestProbeRoundWalksSuspectHalfOpenRetired(t *testing.T) {
	p := impl.NewProbeLedger(testProbeConfig())
	registerTestPeer(t, p, "peer-1", "192.0.2.12:443", 0)
	first, err := p.ProbeRound(300)
	if err != nil {
		t.Fatalf("first ProbeRound failed: %v", err)
	}
	if first.Scanned != 1 || len(first.Suspect) != 1 || first.Suspect[0] != "peer-1" || len(first.Retired) != 0 {
		t.Fatalf("first round = %+v, want peer-1 marked suspect", first)
	}
	if state, _ := p.StateOf("peer-1"); state != impl.PeerSuspect {
		t.Fatalf("StateOf = %q, want suspect", state)
	}
	if missed, _ := p.MissedOf("peer-1"); missed != 1 {
		t.Fatalf("MissedOf = %d, want 1", missed)
	}
	if suspect := p.SuspectCount(); suspect != 1 {
		t.Fatalf("SuspectCount = %d, want 1", suspect)
	}
	second, err := p.ProbeRound(600)
	if err != nil {
		t.Fatalf("second ProbeRound failed: %v", err)
	}
	if len(second.Suspect) != 1 || len(second.Retired) != 0 {
		t.Fatalf("second round = %+v, want the peer half-open", second)
	}
	if state, _ := p.StateOf("peer-1"); state != impl.PeerHalfOpen {
		t.Fatalf("StateOf = %q, want half-open", state)
	}
	if missed, _ := p.MissedOf("peer-1"); missed != 2 {
		t.Fatalf("MissedOf = %d, want 2", missed)
	}
	third, err := p.ProbeRound(900)
	if err != nil {
		t.Fatalf("third ProbeRound failed: %v", err)
	}
	if len(third.Retired) != 1 || third.Retired[0] != "peer-1" {
		t.Fatalf("third round = %+v, want peer-1 retired", third)
	}
	if state, _ := p.StateOf("peer-1"); state != impl.PeerRetired {
		t.Fatalf("StateOf = %q, want retired", state)
	}
	if retired := p.RetiredCount(); retired != 1 {
		t.Fatalf("RetiredCount = %d, want 1", retired)
	}
	if suspect := p.SuspectCount(); suspect != 0 {
		t.Fatalf("SuspectCount = %d, want 0", suspect)
	}
	if round, ok := p.RoundOf(third.RoundID); !ok || round.RoundID != third.RoundID || round.Scanned != 1 {
		t.Fatalf("RoundOf = %+v/%v, want the recorded third round", round, ok)
	}
	if stats := p.Stats(); stats.Rounds != 3 || stats.Scanned != 3 || stats.RetiredTotal != 1 {
		t.Fatalf("stats = %+v, want three rounds and one retirement", stats)
	}
}

func TestProbeRoundKeepsFreshPeer(t *testing.T) {
	p := impl.NewProbeLedger(testProbeConfig())
	registerTestPeer(t, p, "peer-1", "192.0.2.13:443", 100)
	round, err := p.ProbeRound(250)
	if err != nil {
		t.Fatalf("ProbeRound failed: %v", err)
	}
	if round.Scanned != 1 || round.Fresh != 1 || len(round.Suspect) != 0 || len(round.Retired) != 0 {
		t.Fatalf("round = %+v, want the freshly beaten peer untouched", round)
	}
	peer, ok := p.PeerOf("peer-1")
	if !ok || peer.State != impl.PeerLive || peer.Missed != 0 {
		t.Fatalf("peer = %+v/%v, want it live with no misses", peer, ok)
	}
	if missed, _ := p.MissedOf("peer-1"); missed != 0 {
		t.Fatalf("MissedOf = %d, want 0", missed)
	}
}

func TestDrainAndFinishDrainClosePeer(t *testing.T) {
	p := impl.NewProbeLedger(testProbeConfig())
	registerTestPeer(t, p, "peer-1", "192.0.2.14:443", 100)
	draining, err := p.DrainPeer("peer-1")
	if err != nil {
		t.Fatalf("DrainPeer failed: %v", err)
	}
	if draining.State != impl.PeerDraining || draining.LastBeat != 100 {
		t.Fatalf("draining peer = %+v, want draining with the beat time kept", draining)
	}
	if live := p.LiveCount(); live != 0 {
		t.Fatalf("LiveCount = %d, want 0", live)
	}
	if drainingCount := p.DrainingCount(); drainingCount != 1 {
		t.Fatalf("DrainingCount = %d, want 1", drainingCount)
	}
	closed, err := p.FinishDrain("peer-1")
	if err != nil {
		t.Fatalf("FinishDrain failed: %v", err)
	}
	if closed.State != impl.PeerClosed {
		t.Fatalf("closed peer = %+v, want the closed state", closed)
	}
	if drainingCount := p.DrainingCount(); drainingCount != 0 {
		t.Fatalf("DrainingCount = %d, want 0", drainingCount)
	}
	if stats := p.Stats(); stats.Closed != 1 || stats.ClosedTotal != 1 {
		t.Fatalf("stats = %+v, want one closed peer", stats)
	}
}

func TestRegisterPeerRejectsInvalidAndDuplicate(t *testing.T) {
	p := impl.NewProbeLedger(testProbeConfig())
	if _, err := p.RegisterPeer("", "192.0.2.15:443", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty peer id error = %v, want ErrInvalidArgument", err)
	}
	if _, err := p.RegisterPeer("peer-bad", "", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty remote error = %v, want ErrInvalidArgument", err)
	}
	if _, err := p.RegisterPeer("peer-bad", "192.0.2.15:443", -1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative time error = %v, want ErrInvalidArgument", err)
	}
	registerTestPeer(t, p, "peer-dup", "192.0.2.15:443", 0)
	if _, err := p.RegisterPeer("peer-dup", "192.0.2.16:443", 0); !errors.Is(err, impl.ErrPeerExists) {
		t.Fatalf("duplicate peer error = %v, want ErrPeerExists", err)
	}
	if ids := p.PeerIDs(); len(ids) != 1 || ids[0] != "peer-dup" {
		t.Fatalf("PeerIDs = %v, want the original peer only", ids)
	}
}

func TestBeatRejectsStaleSequenceAndClosedPeers(t *testing.T) {
	p := impl.NewProbeLedger(testProbeConfig())
	if _, err := p.Beat("peer-missing", 100, 1); !errors.Is(err, impl.ErrPeerNotFound) {
		t.Fatalf("unknown peer error = %v, want ErrPeerNotFound", err)
	}
	registerTestPeer(t, p, "peer-1", "192.0.2.17:443", 100)
	if _, err := p.Beat("peer-1", 120, 1); err != nil {
		t.Fatalf("first Beat failed: %v", err)
	}
	if _, err := p.Beat("peer-1", 130, 1); !errors.Is(err, impl.ErrStaleBeat) {
		t.Fatalf("repeated sequence error = %v, want ErrStaleBeat", err)
	}
	if _, err := p.Beat("peer-1", 110, 2); !errors.Is(err, impl.ErrStaleBeat) {
		t.Fatalf("backwards time error = %v, want ErrStaleBeat", err)
	}
	if _, err := p.Beat("peer-1", 140, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero sequence error = %v, want ErrInvalidArgument", err)
	}
	if _, err := p.RetirePeer("peer-1"); err != nil {
		t.Fatalf("RetirePeer failed: %v", err)
	}
	if _, err := p.Beat("peer-1", 150, 3); !errors.Is(err, impl.ErrPeerRetired) {
		t.Fatalf("beat on a retired peer error = %v, want ErrPeerRetired", err)
	}
	if stats := p.Stats(); stats.StaleBeats != 2 || stats.Beats != 1 {
		t.Fatalf("stats = %+v, want two stale beats and one accepted beat", stats)
	}
}

func TestDrainAndRetireRejectWrongState(t *testing.T) {
	p := impl.NewProbeLedger(testProbeConfig())
	registerTestPeer(t, p, "peer-r", "192.0.2.18:443", 0)
	if _, err := p.RetirePeer("peer-r"); err != nil {
		t.Fatalf("RetirePeer failed: %v", err)
	}
	if _, err := p.RetirePeer("peer-r"); !errors.Is(err, impl.ErrPeerRetired) {
		t.Fatalf("second retire error = %v, want ErrPeerRetired", err)
	}
	if _, err := p.DrainPeer("peer-r"); !errors.Is(err, impl.ErrPeerRetired) {
		t.Fatalf("drain of a retired peer error = %v, want ErrPeerRetired", err)
	}
	registerTestPeer(t, p, "peer-d", "192.0.2.19:443", 0)
	if _, err := p.DrainPeer("peer-d"); err != nil {
		t.Fatalf("DrainPeer failed: %v", err)
	}
	if _, err := p.DrainPeer("peer-d"); !errors.Is(err, impl.ErrPeerDraining) {
		t.Fatalf("second drain error = %v, want ErrPeerDraining", err)
	}
	if _, err := p.FinishDrain("peer-d"); err != nil {
		t.Fatalf("FinishDrain failed: %v", err)
	}
	if _, err := p.FinishDrain("peer-d"); !errors.Is(err, impl.ErrNotDraining) {
		t.Fatalf("finish of a closed peer error = %v, want ErrNotDraining", err)
	}
	if _, err := p.RetirePeer("peer-d"); !errors.Is(err, impl.ErrPeerRetired) {
		t.Fatalf("retire of a closed peer error = %v, want ErrPeerRetired", err)
	}
	if _, err := p.UnregisterPeer("peer-missing"); !errors.Is(err, impl.ErrPeerNotFound) {
		t.Fatalf("unknown unregister error = %v, want ErrPeerNotFound", err)
	}
	if _, err := p.UnregisterPeer("peer-r"); err != nil {
		t.Fatalf("UnregisterPeer failed: %v", err)
	}
	if _, ok := p.PeerOf("peer-r"); ok {
		t.Fatalf("unregistered peer is still visible")
	}
}

func TestProbeAndBeatRejectInvalidInput(t *testing.T) {
	p := impl.NewProbeLedger(testProbeConfig())
	if _, err := p.ProbeRound(-1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative round time error = %v, want ErrInvalidArgument", err)
	}
	if round, ok := p.RoundOf("round-missing"); ok || round.RoundID != "" {
		t.Fatalf("RoundOf = %+v/%v, want no round", round, ok)
	}
	registerTestPeer(t, p, "peer-1", "192.0.2.20:443", 0)
	if _, err := p.Beat("peer-1", -5, 1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative beat time error = %v, want ErrInvalidArgument", err)
	}
	if state, ok := p.StateOf("peer-missing"); ok || state != "" {
		t.Fatalf("StateOf = %q/%v, want no state", state, ok)
	}
}

func TestPeerCapEnforced(t *testing.T) {
	limits := testProbeConfig()
	limits.MaxPeers = 2
	p := impl.NewProbeLedger(limits)
	registerTestPeer(t, p, "peer-1", "192.0.2.21:443", 0)
	registerTestPeer(t, p, "peer-2", "192.0.2.22:443", 0)
	if _, err := p.RegisterPeer("peer-3", "192.0.2.23:443", 0); !errors.Is(err, impl.ErrPeerCap) {
		t.Fatalf("peer over capacity error = %v, want ErrPeerCap", err)
	}
	if ids := p.PeerIDs(); len(ids) != 2 {
		t.Fatalf("PeerIDs = %v, want two peers", ids)
	}
	if _, err := p.UnregisterPeer("peer-1"); err != nil {
		t.Fatalf("UnregisterPeer failed: %v", err)
	}
	if _, err := p.RegisterPeer("peer-3", "192.0.2.23:443", 0); err != nil {
		t.Fatalf("RegisterPeer after capacity was released failed: %v", err)
	}
	if live := p.LiveCount(); live != 2 {
		t.Fatalf("LiveCount = %d, want 2", live)
	}
}

func TestProbeScanBudgetEnforced(t *testing.T) {
	limits := testProbeConfig()
	limits.MaxProbePerRound = 2
	p := impl.NewProbeLedger(limits)
	const peers = 5
	for i := 0; i < peers; i++ {
		registerTestPeer(t, p, fmt.Sprintf("peer-s%d", i), fmt.Sprintf("192.0.2.%d:443", 30+i), 0)
	}
	for i := 0; i < 12; i++ {
		round, err := p.ProbeRound(int64(300 * (i + 1)))
		if err != nil {
			t.Fatalf("round %d failed: %v", i, err)
		}
		if round.Scanned > limits.MaxProbePerRound {
			t.Fatalf("round %d scanned %d peers, want at most %d", i, round.Scanned, limits.MaxProbePerRound)
		}
	}
	if retired := p.RetiredCount(); retired != peers {
		t.Fatalf("RetiredCount = %d, want %d peer retired by repeated rounds", retired, peers)
	}
	if stats := p.Stats(); stats.Scanned > 24 || stats.RetiredTotal != peers {
		t.Fatalf("stats = %+v, want bounded scans and %d retirements", stats, peers)
	}
}

func TestExportLedgerCarriesMissedAndStates(t *testing.T) {
	p := impl.NewProbeLedger(testProbeConfig())
	registerTestPeer(t, p, "peer-1", "192.0.2.40:443", 100)
	if _, err := p.Beat("peer-1", 150, 1); err != nil {
		t.Fatalf("Beat failed: %v", err)
	}
	registerTestPeer(t, p, "peer-2", "192.0.2.41:443", 100)
	if _, err := p.DrainPeer("peer-2"); err != nil {
		t.Fatalf("DrainPeer failed: %v", err)
	}
	registerTestPeer(t, p, "peer-3", "192.0.2.42:443", 0)
	round, err := p.ProbeRound(400)
	if err != nil {
		t.Fatalf("ProbeRound failed: %v", err)
	}
	if _, err := p.RetirePeer("peer-3"); err != nil {
		t.Fatalf("RetirePeer failed: %v", err)
	}
	data, err := p.ExportProbeLedger()
	if err != nil {
		t.Fatalf("ExportProbeLedger failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("ExportProbeLedger returned an empty payload")
	}
	restored := impl.NewProbeLedger(testProbeConfig())
	if err := restored.LoadProbeLedger(data); err != nil {
		t.Fatalf("LoadProbeLedger failed: %v", err)
	}
	suspect, ok := restored.PeerOf("peer-1")
	if !ok || suspect.State != impl.PeerSuspect || suspect.Missed != 1 || suspect.Seq != 1 || suspect.LastBeat != 150 {
		t.Fatalf("restored peer-1 = %+v/%v, want the suspect peer with its sequence", suspect, ok)
	}
	draining, ok := restored.PeerOf("peer-2")
	if !ok || draining.State != impl.PeerDraining {
		t.Fatalf("restored peer-2 = %+v/%v, want the draining peer", draining, ok)
	}
	retired, ok := restored.PeerOf("peer-3")
	if !ok || retired.State != impl.PeerRetired || retired.Missed != 1 {
		t.Fatalf("restored peer-3 = %+v/%v, want the retired peer with its miss count", retired, ok)
	}
	if live := restored.LiveCount(); live != 0 {
		t.Fatalf("restored LiveCount = %d, want 0", live)
	}
	if suspectCount := restored.SuspectCount(); suspectCount != 1 {
		t.Fatalf("restored SuspectCount = %d, want 1", suspectCount)
	}
	if drainingCount := restored.DrainingCount(); drainingCount != 1 {
		t.Fatalf("restored DrainingCount = %d, want 1", drainingCount)
	}
	if retiredCount := restored.RetiredCount(); retiredCount != 1 {
		t.Fatalf("restored RetiredCount = %d, want 1", retiredCount)
	}
	if last, ok := restored.RoundOf(round.RoundID); !ok || len(last.Suspect) != 2 {
		t.Fatalf("restored round = %+v/%v, want the original round", last, ok)
	}
	if stats := restored.Stats(); stats.Peers != 3 || stats.Beats != 1 || stats.Rounds != 1 {
		t.Fatalf("restored stats = %+v, want the original counters", stats)
	}
	if ids := restored.PeerIDs(); len(ids) != 3 || ids[0] != "peer-1" || ids[2] != "peer-3" {
		t.Fatalf("restored PeerIDs = %v, want the registration order", ids)
	}
	alive, err := restored.Beat("peer-1", 500, 2)
	if err != nil {
		t.Fatalf("Beat after load failed: %v", err)
	}
	if alive.State != impl.PeerLive || alive.Missed != 0 || alive.Seq != 2 {
		t.Fatalf("peer-1 after load and beat = %+v, want it live again", alive)
	}
	if _, err := restored.FinishDrain("peer-2"); err != nil {
		t.Fatalf("FinishDrain after load failed: %v", err)
	}
	if stats := restored.Stats(); stats.Closed != 1 {
		t.Fatalf("restored stats after drain = %+v, want one closed peer", stats)
	}
}

func TestLoadLedgerRejectsMalformedPayload(t *testing.T) {
	p := impl.NewProbeLedger(testProbeConfig())
	registerTestPeer(t, p, "peer-v1", "192.0.2.43:443", 100)
	data, err := p.ExportProbeLedger()
	if err != nil {
		t.Fatalf("ExportProbeLedger failed: %v", err)
	}
	if err := p.LoadProbeLedger(nil); !errors.Is(err, impl.ErrBadLedger) {
		t.Fatalf("nil ledger error = %v, want ErrBadLedger", err)
	}
	if err := p.LoadProbeLedger(data[:len(data)/2]); !errors.Is(err, impl.ErrBadLedger) {
		t.Fatalf("truncated ledger error = %v, want ErrBadLedger", err)
	}
	if err := p.LoadProbeLedger([]byte("{not-a-ledger")); !errors.Is(err, impl.ErrBadLedger) {
		t.Fatalf("garbage ledger error = %v, want ErrBadLedger", err)
	}
	peer, ok := p.PeerOf("peer-v1")
	if !ok || peer.State != impl.PeerLive || peer.LastBeat != 100 {
		t.Fatalf("peer after rejected loads = %+v/%v, want the untouched live peer", peer, ok)
	}
	if ids := p.PeerIDs(); len(ids) != 1 {
		t.Fatalf("PeerIDs = %v, want the single original peer", ids)
	}
}

func TestConcurrentBeatsOnDistinctPeers(t *testing.T) {
	limits := testProbeConfig()
	limits.MaxPeers = 16
	p := impl.NewProbeLedger(limits)
	const workers = 8
	var wg sync.WaitGroup
	registerErrs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, registerErrs[i] = p.RegisterPeer(fmt.Sprintf("peer-c%02d", i), fmt.Sprintf("192.0.2.%d:443", 50+i), 100)
		}(i)
	}
	wg.Wait()
	for i, err := range registerErrs {
		if err != nil {
			t.Fatalf("register %d failed: %v", i, err)
		}
	}
	if live := p.LiveCount(); live != workers {
		t.Fatalf("LiveCount = %d, want %d", live, workers)
	}
	beatErrs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, beatErrs[i] = p.Beat(fmt.Sprintf("peer-c%02d", i), 200, 1)
		}(i)
	}
	wg.Wait()
	for i, err := range beatErrs {
		if err != nil {
			t.Fatalf("beat %d failed: %v", i, err)
		}
	}
	for i := 0; i < workers; i++ {
		peer, ok := p.PeerOf(fmt.Sprintf("peer-c%02d", i))
		if !ok || peer.State != impl.PeerLive || peer.Seq != 1 || peer.LastBeat != 200 {
			t.Fatalf("peer %d = %+v/%v, want the independent beat recorded", i, peer, ok)
		}
	}
	if stats := p.Stats(); stats.Peers != workers || stats.Beats != workers {
		t.Fatalf("stats = %+v, want %d peers with one beat each", stats, workers)
	}
}
