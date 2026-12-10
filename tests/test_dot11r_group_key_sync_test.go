package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-dot11r-group-key-sync"
)

const (
	dot11rKeyOne   = "gk-one"
	dot11rKeyTwo   = "gk-two"
	dot11rKeyThree = "gk-three"
)

func testDot11rConfig() impl.Config {
	return impl.Config{
		MaxAPs:    4,
		MaxSTAs:   6,
		MaxKeys:   6,
		MaxWindow: 8,
		MaxScan:   16,
	}
}

func newDot11rSync(t *testing.T) *impl.Dot11rGroupKeySync {
	t.Helper()
	return impl.NewDot11rGroupKeySync(testDot11rConfig())
}

func mustRegisterAP(t *testing.T, guard *impl.Dot11rGroupKeySync, apID, domain, keyID string) impl.APView {
	t.Helper()
	view, err := guard.RegisterAP(apID, domain, keyID)
	if err != nil {
		t.Fatalf("RegisterAP(%s): %v", apID, err)
	}
	return view
}

func mustJoinSTA(t *testing.T, guard *impl.Dot11rGroupKeySync, staID, apID string) impl.SessionView {
	t.Helper()
	view, err := guard.JoinSTA(staID, apID)
	if err != nil {
		t.Fatalf("JoinSTA(%s, %s): %v", staID, apID, err)
	}
	return view
}

func mustGroupKeyUpdate(t *testing.T, guard *impl.Dot11rGroupKeySync, apID string, observed uint64, keyID string) impl.KeyUpdateReceipt {
	t.Helper()
	receipt, err := guard.GroupKeyUpdate(apID, observed, keyID)
	if err != nil {
		t.Fatalf("GroupKeyUpdate(%s, %d): %v", apID, observed, err)
	}
	return receipt
}

func mustDeliverSegment(t *testing.T, guard *impl.Dot11rGroupKeySync, staID string, epoch uint64, segment int) impl.SegmentReceipt {
	t.Helper()
	receipt, err := guard.DeliverSegment(staID, epoch, segment)
	if err != nil {
		t.Fatalf("DeliverSegment(%s, %d, %d): %v", staID, epoch, segment, err)
	}
	return receipt
}

func mustBroadcastSend(t *testing.T, guard *impl.Dot11rGroupKeySync, apID string, epoch uint64, keyID string, pn uint64) impl.BroadcastReceipt {
	t.Helper()
	receipt, err := guard.BroadcastSend(apID, epoch, keyID, pn)
	if err != nil {
		t.Fatalf("BroadcastSend(%s, %d, %d): %v", apID, epoch, pn, err)
	}
	return receipt
}

func mustBroadcastReceive(t *testing.T, guard *impl.Dot11rGroupKeySync, staID, apID string, epoch uint64, keyID string, pn uint64) impl.BroadcastReceipt {
	t.Helper()
	receipt, err := guard.BroadcastReceive(staID, apID, epoch, keyID, pn)
	if err != nil {
		t.Fatalf("BroadcastReceive(%s, %s, %d, %d): %v", staID, apID, epoch, pn, err)
	}
	return receipt
}

func wantDot11rEpochs(t *testing.T, what string, got, want []uint64) {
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

func TestNewDot11rSyncReportsEmptyState(t *testing.T) {
	guard := impl.NewDot11rGroupKeySync(testDot11rConfig())
	if got := guard.Config(); got != testDot11rConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testDot11rConfig())
	}
	if got := guard.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := guard.APCount(); got != 0 {
		t.Fatalf("APCount() = %d, want 0", got)
	}
	if got := guard.APs(); len(got) != 0 {
		t.Fatalf("APs() = %v, want none", got)
	}
	if view, ok := guard.AP("ap1"); ok || view.APID != "" {
		t.Fatalf("AP(ap1) = %+v/%v, want no access point", view, ok)
	}
	if got := guard.GroupKeys("ap1"); len(got) != 0 {
		t.Fatalf("GroupKeys(ap1) = %+v, want none", got)
	}
	if view, ok := guard.GroupKeyAt("ap1", 1); ok || view.KeyID != "" {
		t.Fatalf("GroupKeyAt(ap1, 1) = %+v/%v, want no key", view, ok)
	}
	if got := guard.GroupKeyCount("ap1"); got != 0 {
		t.Fatalf("GroupKeyCount(ap1) = %d, want 0", got)
	}
	if got := guard.SessionCount(); got != 0 {
		t.Fatalf("SessionCount() = %d, want 0", got)
	}
	if got := guard.Sessions(); len(got) != 0 {
		t.Fatalf("Sessions() = %v, want none", got)
	}
	if view, ok := guard.Session("sta1"); ok || view.STAID != "" {
		t.Fatalf("Session(sta1) = %+v/%v, want no session", view, ok)
	}
	if got := guard.MissedSegments("sta1"); len(got) != 0 {
		t.Fatalf("MissedSegments(sta1) = %v, want none", got)
	}
	if got := guard.PendingRecoveries(); got != 0 {
		t.Fatalf("PendingRecoveries() = %d, want 0", got)
	}
	if view, ok := guard.Recovery("r1"); ok || view.RecoveryID != "" {
		t.Fatalf("Recovery(r1) = %+v/%v, want no recovery", view, ok)
	}
	if view, ok := guard.PNWindow("sta1"); ok || view.STAID != "" {
		t.Fatalf("PNWindow(sta1) = %+v/%v, want no window", view, ok)
	}
	if got := guard.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := guard.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := guard.LastRoam(); got != (impl.RoamReceipt{}) {
		t.Fatalf("LastRoam() = %+v, want zero", got)
	}
	if got := guard.LastKeyUpdate(); got != (impl.KeyUpdateReceipt{}) {
		t.Fatalf("LastKeyUpdate() = %+v, want zero", got)
	}
	if got := guard.LastRecovery(); got != (impl.RecoveryReceipt{}) {
		t.Fatalf("LastRecovery() = %+v, want zero", got)
	}
	if got := guard.LastFrame(); got != (impl.BroadcastReceipt{}) {
		t.Fatalf("LastFrame() = %+v, want zero", got)
	}
	if got := guard.LastEvict(); got != (impl.EvictReport{}) {
		t.Fatalf("LastEvict() = %+v, want zero", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate() on an empty synchronizer: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	guard := newDot11rSync(t)
	mustRegisterAP(t, guard, "ap1", "md-one", dot11rKeyOne)
	mustRegisterAP(t, guard, "ap2", "md-one", dot11rKeyOne)
	mustJoinSTA(t, guard, "sta1", "ap1")
	tightAPs := testDot11rConfig()
	tightAPs.MaxAPs = 1
	if err := guard.Configure(tightAPs); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the access point count = %v, want ErrConfig", err)
	}
	noSTAs := testDot11rConfig()
	noSTAs.MaxSTAs = 0
	if err := guard.Configure(noSTAs); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero station budget = %v, want ErrConfig", err)
	}
	noKeys := testDot11rConfig()
	noKeys.MaxKeys = 0
	if err := guard.Configure(noKeys); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero key budget = %v, want ErrConfig", err)
	}
	shortScan := testDot11rConfig()
	shortScan.MaxScan = 4
	if err := guard.Configure(shortScan); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a scan budget below the window = %v, want ErrConfig", err)
	}
	if got := guard.Config(); got != testDot11rConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	wide := impl.Config{
		MaxAPs:    6,
		MaxSTAs:   8,
		MaxKeys:   6,
		MaxWindow: 8,
		MaxScan:   24,
	}
	if err := guard.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := guard.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if view := mustJoinSTA(t, guard, "sta2", "ap2"); view.Revision != 4 {
		t.Fatalf("JoinSTA(sta2) = %+v, want revision 4", view)
	}
	stats := guard.Stats()
	if stats.APs != 2 || stats.STAs != 2 || stats.Rejected != 4 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want two access points, two stations and four rejections", stats)
	}
	if got := guard.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterAPAndJoinSTA(t *testing.T) {
	guard := newDot11rSync(t)
	ap := mustRegisterAP(t, guard, "ap1", "md-one", dot11rKeyOne)
	if ap != (impl.APView{APID: "ap1", MobilityDomain: "md-one", Epoch: 1, STAs: 0, Keys: 1, Revision: 1}) {
		t.Fatalf("RegisterAP(ap1) = %+v, want the first key epoch at revision 1", ap)
	}
	if view, ok := guard.AP("ap1"); !ok || view != ap {
		t.Fatalf("AP(ap1) = %+v/%v, want the registered access point", view, ok)
	}
	if _, err := guard.RegisterAP("ap1", "md-two", dot11rKeyTwo); !errors.Is(err, impl.ErrDuplicateAP) {
		t.Fatalf("repeated RegisterAP = %v, want ErrDuplicateAP", err)
	}
	if _, err := guard.RegisterAP("", "md-one", dot11rKeyOne); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterAP with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := guard.RegisterAP("ap2", "", dot11rKeyOne); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterAP with an empty mobility domain = %v, want ErrArgument", err)
	}
	if _, err := guard.RegisterAP("ap2", "md-one", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterAP with an empty key = %v, want ErrArgument", err)
	}
	joined := mustJoinSTA(t, guard, "sta1", "ap1")
	if joined != (impl.SessionView{STAID: "sta1", APID: "ap1", KeyEpoch: 1, KeyID: dot11rKeyOne, Missed: 0, Revision: 2}) {
		t.Fatalf("JoinSTA(sta1) = %+v, want the first key epoch at revision 2", joined)
	}
	if view, ok := guard.Session("sta1"); !ok || view != joined {
		t.Fatalf("Session(sta1) = %+v/%v, want the joined station", view, ok)
	}
	if _, err := guard.JoinSTA("sta1", "ap1"); !errors.Is(err, impl.ErrDuplicateSTA) {
		t.Fatalf("repeated JoinSTA = %v, want ErrDuplicateSTA", err)
	}
	if _, err := guard.JoinSTA("", "ap1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("JoinSTA with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := guard.JoinSTA("sta2", "ap9"); !errors.Is(err, impl.ErrUnknownAP) {
		t.Fatalf("JoinSTA on an unknown access point = %v, want ErrUnknownAP", err)
	}
	mustJoinSTA(t, guard, "sta2", "ap1")
	if _, err := guard.RoamSTA("sta1", "ap1", "ap1"); !errors.Is(err, impl.ErrSameAP) {
		t.Fatalf("roam to the current access point = %v, want ErrSameAP", err)
	}
	if _, err := guard.RoamSTA("sta1", "ap2", "ap1"); !errors.Is(err, impl.ErrSessionAP) {
		t.Fatalf("roam from a foreign access point = %v, want ErrSessionAP", err)
	}
	if _, err := guard.RoamSTA("ghost", "ap1", "ap2"); !errors.Is(err, impl.ErrUnknownSTA) {
		t.Fatalf("roam of an unknown station = %v, want ErrUnknownSTA", err)
	}
	if _, err := guard.RoamSTA("sta1", "ap1", "ap9"); !errors.Is(err, impl.ErrUnknownAP) {
		t.Fatalf("roam to an unknown access point = %v, want ErrUnknownAP", err)
	}
	stats := guard.Stats()
	if stats.APs != 1 || stats.STAs != 2 || stats.Rejected != 10 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want ten rejections at revision 3", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestGroupKeyUpdateDistributesSegments(t *testing.T) {
	guard := newDot11rSync(t)
	mustRegisterAP(t, guard, "ap1", "md-one", dot11rKeyOne)
	mustJoinSTA(t, guard, "sta1", "ap1")
	mustJoinSTA(t, guard, "sta2", "ap1")
	if got := guard.MissedSegments("sta1"); len(got) != 0 {
		t.Fatalf("MissedSegments(sta1) before the update = %v, want none", got)
	}
	update := mustGroupKeyUpdate(t, guard, "ap1", 1, dot11rKeyTwo)
	if update != (impl.KeyUpdateReceipt{APID: "ap1", Epoch: 2, KeyID: dot11rKeyTwo, Sessions: 2, Revision: 4}) {
		t.Fatalf("GroupKeyUpdate(ap1) = %+v, want epoch two at revision 4", update)
	}
	if view, ok := guard.AP("ap1"); !ok || view.Epoch != 2 || view.Keys != 2 || view.STAs != 2 {
		t.Fatalf("AP(ap1) = %+v/%v, want two stations over two key epochs", view, ok)
	}
	if view, ok := guard.GroupKeyAt("ap1", 2); !ok || view.KeyID != dot11rKeyTwo || !view.Current {
		t.Fatalf("GroupKeyAt(ap1, 2) = %+v/%v, want the current key", view, ok)
	}
	if view, ok := guard.GroupKeyAt("ap1", 1); !ok || view.KeyID != dot11rKeyOne || view.Current {
		t.Fatalf("GroupKeyAt(ap1, 1) = %+v/%v, want the retained key to be non-current", view, ok)
	}
	if got := guard.MissedSegments("sta1"); len(got) != 0 {
		t.Fatalf("MissedSegments(sta1) after the update = %v, want none before segment one", got)
	}
	first := mustDeliverSegment(t, guard, "sta1", 2, 1)
	if first != (impl.SegmentReceipt{STAID: "sta1", APID: "ap1", Epoch: 2, Segment: 1, KeyEpoch: 1, Revision: 5}) {
		t.Fatalf("DeliverSegment(sta1, 2, 1) = %+v, want the first segment at revision 5", first)
	}
	wantDot11rEpochs(t, "MissedSegments(sta1)", guard.MissedSegments("sta1"), []uint64{2})
	if view, ok := guard.Session("sta1"); !ok || view.KeyEpoch != 1 || view.Missed != 1 {
		t.Fatalf("Session(sta1) after segment one = %+v/%v, want the old epoch with one missed segment", view, ok)
	}
	second := mustDeliverSegment(t, guard, "sta1", 2, 2)
	if second != (impl.SegmentReceipt{STAID: "sta1", APID: "ap1", Epoch: 2, Segment: 2, KeyEpoch: 2, Revision: 6}) {
		t.Fatalf("DeliverSegment(sta1, 2, 2) = %+v, want the new epoch at revision 6", second)
	}
	if view, ok := guard.Session("sta1"); !ok || view.KeyEpoch != 2 || view.KeyID != dot11rKeyTwo || view.Missed != 0 {
		t.Fatalf("Session(sta1) after segment two = %+v/%v, want epoch two installed", view, ok)
	}
	mustDeliverSegment(t, guard, "sta2", 2, 1)
	mustDeliverSegment(t, guard, "sta2", 2, 2)
	stats := guard.Stats()
	if stats.APs != 1 || stats.STAs != 2 || stats.Keys != 2 || stats.Updates != 1 || stats.Deliveries != 4 || stats.Rejected != 0 || stats.Revision != 8 {
		t.Fatalf("Stats() = %+v, want one update and four deliveries at revision 8", stats)
	}
	if got := guard.Summary(); got != (impl.Summary{APs: 1, STAs: 2, Keys: 2, Missed: 0, Pending: 0, Revision: 8}) {
		t.Fatalf("Summary() = %+v, want two stations over two keys", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestKeyRecoverySyncsMissedSegment(t *testing.T) {
	guard := newDot11rSync(t)
	mustRegisterAP(t, guard, "ap1", "md-one", dot11rKeyOne)
	mustJoinSTA(t, guard, "sta1", "ap1")
	mustGroupKeyUpdate(t, guard, "ap1", 1, dot11rKeyTwo)
	mustDeliverSegment(t, guard, "sta1", 2, 1)
	wantDot11rEpochs(t, "MissedSegments(sta1)", guard.MissedSegments("sta1"), []uint64{2})
	recovery, err := guard.BeginKeyRecovery("sta1")
	if err != nil {
		t.Fatalf("BeginKeyRecovery(sta1): %v", err)
	}
	if recovery.RecoveryID == "" || recovery.Observed != 2 || recovery.Missed != 1 || recovery.Revision != 5 {
		t.Fatalf("BeginKeyRecovery(sta1) = %+v, want the observed epoch two at revision 5", recovery)
	}
	if view, ok := guard.Recovery(recovery.RecoveryID); !ok || view != recovery {
		t.Fatalf("Recovery(%s) = %+v/%v, want the opened recovery", recovery.RecoveryID, view, ok)
	}
	if got := guard.PendingRecoveries(); got != 1 {
		t.Fatalf("PendingRecoveries() = %d, want 1", got)
	}
	receipt, err := guard.CommitKeyRecovery(recovery.RecoveryID, 2)
	if err != nil {
		t.Fatalf("CommitKeyRecovery(%s): %v", recovery.RecoveryID, err)
	}
	if receipt != (impl.RecoveryReceipt{RecoveryID: recovery.RecoveryID, STAID: "sta1", APID: "ap1", Epoch: 2, Cleared: 1, Revision: 6}) {
		t.Fatalf("CommitKeyRecovery = %+v, want the missed epoch cleared at revision 6", receipt)
	}
	if view, ok := guard.Session("sta1"); !ok || view.KeyEpoch != 2 || view.KeyID != dot11rKeyTwo || view.Missed != 0 {
		t.Fatalf("Session(sta1) after the commit = %+v/%v, want epoch two installed", view, ok)
	}
	if got := guard.MissedSegments("sta1"); len(got) != 0 {
		t.Fatalf("MissedSegments(sta1) after the commit = %v, want none", got)
	}
	if got := guard.PendingRecoveries(); got != 0 {
		t.Fatalf("PendingRecoveries() after the commit = %d, want 0", got)
	}
	stats := guard.Stats()
	if stats.Recoveries != 1 || stats.Deliveries != 1 || stats.Updates != 1 || stats.Rejected != 0 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want one recovery at revision 6", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRoamRebindsSessionToTargetAP(t *testing.T) {
	guard := newDot11rSync(t)
	mustRegisterAP(t, guard, "ap1", "md-one", dot11rKeyOne)
	mustRegisterAP(t, guard, "ap2", "md-one", dot11rKeyOne)
	mustJoinSTA(t, guard, "sta1", "ap1")
	mustBroadcastSend(t, guard, "ap1", 1, dot11rKeyOne, 5)
	mustBroadcastReceive(t, guard, "sta1", "ap1", 1, dot11rKeyOne, 5)
	roam, err := guard.RoamSTA("sta1", "ap1", "ap2")
	if err != nil {
		t.Fatalf("RoamSTA(sta1, ap2): %v", err)
	}
	if roam != (impl.RoamReceipt{STAID: "sta1", FromAP: "ap1", ToAP: "ap2", Epoch: 1, KeyID: dot11rKeyOne, Revision: 6}) {
		t.Fatalf("RoamSTA(sta1, ap2) = %+v, want epoch one at revision 6", roam)
	}
	if view, ok := guard.Session("sta1"); !ok || view.APID != "ap2" || view.KeyEpoch != 1 || view.KeyID != dot11rKeyOne {
		t.Fatalf("Session(sta1) after the roam = %+v/%v, want the target access point", view, ok)
	}
	if got := guard.MissedSegments("sta1"); len(got) != 0 {
		t.Fatalf("MissedSegments(sta1) after the roam = %v, want none", got)
	}
	frame := mustBroadcastReceive(t, guard, "sta1", "ap2", 1, dot11rKeyOne, 20)
	if frame.STAID != "sta1" || frame.APID != "ap2" || frame.PN != 20 {
		t.Fatalf("BroadcastReceive on the target access point = %+v, want the frame accepted", frame)
	}
	stats := guard.Stats()
	if stats.Roams != 1 || stats.Receives != 2 || stats.Broadcasts != 1 || stats.Rejected != 0 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want one roam and two receives at revision 7", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBroadcastRoundTripAdvancesWindow(t *testing.T) {
	guard := newDot11rSync(t)
	mustRegisterAP(t, guard, "ap1", "md-one", dot11rKeyOne)
	mustJoinSTA(t, guard, "sta1", "ap1")
	send := mustBroadcastSend(t, guard, "ap1", 1, dot11rKeyOne, 1)
	if send.APID != "ap1" || send.Epoch != 1 || send.KeyID != dot11rKeyOne || send.PN != 1 {
		t.Fatalf("BroadcastSend = %+v, want the first frame", send)
	}
	if _, err := guard.BroadcastSend("ap1", 1, dot11rKeyOne, 1); !errors.Is(err, impl.ErrPNWindow) {
		t.Fatalf("BroadcastSend with a repeated sequence = %v, want ErrPNWindow", err)
	}
	mustBroadcastSend(t, guard, "ap1", 1, dot11rKeyOne, 5)
	for pn := uint64(1); pn <= 10; pn++ {
		frame := mustBroadcastReceive(t, guard, "sta1", "ap1", 1, dot11rKeyOne, pn)
		wantEntries := int(pn)
		if wantEntries > testDot11rConfig().MaxWindow {
			wantEntries = testDot11rConfig().MaxWindow
		}
		if frame.Window != wantEntries {
			t.Fatalf("BroadcastReceive(%d) = %+v, want %d window entries", pn, frame, wantEntries)
		}
	}
	window, ok := guard.PNWindow("sta1")
	if !ok || window.Epoch != 1 || window.High != 10 || window.Low != 3 || window.Entries != 8 {
		t.Fatalf("PNWindow(sta1) = %+v/%v, want the last eight sequence numbers", window, ok)
	}
	if _, err := guard.BroadcastReceive("sta1", "ap1", 1, dot11rKeyOne, 10); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("repeated sequence inside the window = %v, want ErrReplay", err)
	}
	if _, err := guard.BroadcastReceive("sta1", "ap1", 1, dot11rKeyOne, 2); !errors.Is(err, impl.ErrPNWindow) {
		t.Fatalf("sequence below the window = %v, want ErrPNWindow", err)
	}
	if _, err := guard.BroadcastReceive("sta1", "ap1", 1, dot11rKeyTwo, 11); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("frame with an unknown key = %v, want ErrUnknownKey", err)
	}
	stats := guard.Stats()
	if stats.Broadcasts != 2 || stats.Receives != 10 || stats.Rejected != 4 || stats.Revision != 15 {
		t.Fatalf("Stats() = %+v, want ten receives at revision 15", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadAPAndSTAArguments(t *testing.T) {
	guard := newDot11rSync(t)
	if _, err := guard.RegisterAP("", "md-one", dot11rKeyOne); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterAP with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := guard.RegisterAP("ap1", "", dot11rKeyOne); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterAP with an empty domain = %v, want ErrArgument", err)
	}
	if _, err := guard.RegisterAP("ap1", "md-one", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterAP with an empty key = %v, want ErrArgument", err)
	}
	mustRegisterAP(t, guard, "ap1", "md-one", dot11rKeyOne)
	if _, err := guard.RegisterAP("ap1", "md-two", dot11rKeyTwo); !errors.Is(err, impl.ErrDuplicateAP) {
		t.Fatalf("repeated RegisterAP = %v, want ErrDuplicateAP", err)
	}
	if _, err := guard.JoinSTA("", "ap1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("JoinSTA with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := guard.JoinSTA("sta1", "ap9"); !errors.Is(err, impl.ErrUnknownAP) {
		t.Fatalf("JoinSTA on an unknown access point = %v, want ErrUnknownAP", err)
	}
	mustJoinSTA(t, guard, "sta1", "ap1")
	if _, err := guard.JoinSTA("sta1", "ap1"); !errors.Is(err, impl.ErrDuplicateSTA) {
		t.Fatalf("repeated JoinSTA = %v, want ErrDuplicateSTA", err)
	}
	if _, err := guard.RoamSTA("sta1", "ap1", "ap1"); !errors.Is(err, impl.ErrSameAP) {
		t.Fatalf("roam to the current access point = %v, want ErrSameAP", err)
	}
	if _, err := guard.RoamSTA("sta1", "ap2", "ap1"); !errors.Is(err, impl.ErrSessionAP) {
		t.Fatalf("roam from a foreign access point = %v, want ErrSessionAP", err)
	}
	if _, err := guard.RoamSTA("ghost", "ap1", "ap2"); !errors.Is(err, impl.ErrUnknownSTA) {
		t.Fatalf("roam of an unknown station = %v, want ErrUnknownSTA", err)
	}
	if _, err := guard.RoamSTA("sta1", "ap1", "ap9"); !errors.Is(err, impl.ErrUnknownAP) {
		t.Fatalf("roam to an unknown access point = %v, want ErrUnknownAP", err)
	}
	if view, ok := guard.Session("sta1"); !ok || view.APID != "ap1" || view.KeyEpoch != 1 {
		t.Fatalf("Session(sta1) after the rejected roams = %+v/%v, want the original binding", view, ok)
	}
	stats := guard.Stats()
	if stats.APs != 1 || stats.STAs != 1 || stats.Rejected != 10 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want ten rejections at revision 2", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadKeyUpdateAndSegments(t *testing.T) {
	guard := newDot11rSync(t)
	mustRegisterAP(t, guard, "ap1", "md-one", dot11rKeyOne)
	mustJoinSTA(t, guard, "sta1", "ap1")
	mustJoinSTA(t, guard, "sta2", "ap1")
	if _, err := guard.GroupKeyUpdate("ap1", 2, dot11rKeyTwo); !errors.Is(err, impl.ErrKeyEpoch) {
		t.Fatalf("GroupKeyUpdate with a future epoch = %v, want ErrKeyEpoch", err)
	}
	if _, err := guard.GroupKeyUpdate("ap1", 0, dot11rKeyTwo); !errors.Is(err, impl.ErrKeyEpoch) {
		t.Fatalf("GroupKeyUpdate with a zero epoch = %v, want ErrKeyEpoch", err)
	}
	if _, err := guard.GroupKeyUpdate("ap1", 1, ""); !errors.Is(err, impl.ErrKeyArgument) {
		t.Fatalf("GroupKeyUpdate with an empty key = %v, want ErrKeyArgument", err)
	}
	if _, err := guard.GroupKeyUpdate("ap1", 1, dot11rKeyOne); !errors.Is(err, impl.ErrDuplicateKey) {
		t.Fatalf("GroupKeyUpdate with the current key = %v, want ErrDuplicateKey", err)
	}
	mustGroupKeyUpdate(t, guard, "ap1", 1, dot11rKeyTwo)
	if _, err := guard.GroupKeyUpdate("ap1", 1, dot11rKeyThree); !errors.Is(err, impl.ErrKeyEpoch) {
		t.Fatalf("GroupKeyUpdate from a stale epoch = %v, want ErrKeyEpoch", err)
	}
	if _, err := guard.DeliverSegment("sta1", 2, 0); !errors.Is(err, impl.ErrSegment) {
		t.Fatalf("DeliverSegment with segment zero = %v, want ErrSegment", err)
	}
	if _, err := guard.DeliverSegment("sta1", 2, 3); !errors.Is(err, impl.ErrSegment) {
		t.Fatalf("DeliverSegment beyond the second segment = %v, want ErrSegment", err)
	}
	if _, err := guard.DeliverSegment("sta1", 2, 2); !errors.Is(err, impl.ErrSegment) {
		t.Fatalf("second segment before the first = %v, want ErrSegment", err)
	}
	mustDeliverSegment(t, guard, "sta1", 2, 1)
	if _, err := guard.DeliverSegment("sta1", 2, 1); !errors.Is(err, impl.ErrDuplicateSegment) {
		t.Fatalf("repeated first segment = %v, want ErrDuplicateSegment", err)
	}
	if _, err := guard.DeliverSegment("sta1", 3, 1); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("segment for an unknown epoch = %v, want ErrUnknownKey", err)
	}
	if _, err := guard.DeliverSegment("ghost", 2, 1); !errors.Is(err, impl.ErrUnknownSTA) {
		t.Fatalf("segment for an unknown station = %v, want ErrUnknownSTA", err)
	}
	stats := guard.Stats()
	if stats.Updates != 1 || stats.Deliveries != 1 || stats.Rejected != 11 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want one delivery and eleven rejections at revision 5", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadRecoveryAndBroadcast(t *testing.T) {
	guard := newDot11rSync(t)
	mustRegisterAP(t, guard, "ap1", "md-one", dot11rKeyOne)
	mustJoinSTA(t, guard, "sta1", "ap1")
	if _, err := guard.BeginKeyRecovery("sta1"); !errors.Is(err, impl.ErrNoMissedSegment) {
		t.Fatalf("BeginKeyRecovery without a missed segment = %v, want ErrNoMissedSegment", err)
	}
	if _, err := guard.CommitKeyRecovery("rcv-x", 1); !errors.Is(err, impl.ErrRecovery) {
		t.Fatalf("CommitKeyRecovery for an unknown recovery = %v, want ErrRecovery", err)
	}
	if err := guard.AbortKeyRecovery("rcv-x"); !errors.Is(err, impl.ErrRecovery) {
		t.Fatalf("AbortKeyRecovery for an unknown recovery = %v, want ErrRecovery", err)
	}
	mustGroupKeyUpdate(t, guard, "ap1", 1, dot11rKeyTwo)
	mustDeliverSegment(t, guard, "sta1", 2, 1)
	recovery, err := guard.BeginKeyRecovery("sta1")
	if err != nil {
		t.Fatalf("BeginKeyRecovery(sta1): %v", err)
	}
	if _, err := guard.BeginKeyRecovery("sta1"); !errors.Is(err, impl.ErrRecovery) {
		t.Fatalf("second BeginKeyRecovery while one is open = %v, want ErrRecovery", err)
	}
	if _, err := guard.CommitKeyRecovery(recovery.RecoveryID, 3); !errors.Is(err, impl.ErrRecoveryStale) {
		t.Fatalf("CommitKeyRecovery with a future epoch = %v, want ErrRecoveryStale", err)
	}
	if _, err := guard.CommitKeyRecovery(recovery.RecoveryID, 1); !errors.Is(err, impl.ErrRecoveryStale) {
		t.Fatalf("CommitKeyRecovery with a stale epoch = %v, want ErrRecoveryStale", err)
	}
	if err := guard.AbortKeyRecovery(recovery.RecoveryID); err != nil {
		t.Fatalf("AbortKeyRecovery: %v", err)
	}
	second, err := guard.BeginKeyRecovery("sta1")
	if err != nil {
		t.Fatalf("second BeginKeyRecovery: %v", err)
	}
	if _, err := guard.CommitKeyRecovery(second.RecoveryID, 2); err != nil {
		t.Fatalf("CommitKeyRecovery after the abort: %v", err)
	}
	if _, err := guard.BroadcastSend("ap9", 2, dot11rKeyTwo, 1); !errors.Is(err, impl.ErrUnknownAP) {
		t.Fatalf("BroadcastSend on an unknown access point = %v, want ErrUnknownAP", err)
	}
	if _, err := guard.BroadcastSend("ap1", 2, "gk-missing", 1); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("BroadcastSend with an unknown key = %v, want ErrUnknownKey", err)
	}
	if _, err := guard.BroadcastSend("ap1", 2, dot11rKeyTwo, 0); !errors.Is(err, impl.ErrPNWindow) {
		t.Fatalf("BroadcastSend with a zero sequence = %v, want ErrPNWindow", err)
	}
	mustBroadcastSend(t, guard, "ap1", 2, dot11rKeyTwo, 3)
	if _, err := guard.BroadcastReceive("ghost", "ap1", 2, dot11rKeyTwo, 1); !errors.Is(err, impl.ErrUnknownSTA) {
		t.Fatalf("BroadcastReceive for an unknown station = %v, want ErrUnknownSTA", err)
	}
	if _, err := guard.BroadcastReceive("sta1", "ap9", 2, dot11rKeyTwo, 1); !errors.Is(err, impl.ErrUnknownAP) {
		t.Fatalf("BroadcastReceive on an unknown access point = %v, want ErrUnknownAP", err)
	}
	mustRegisterAP(t, guard, "ap2", "md-one", dot11rKeyOne)
	if _, err := guard.BroadcastReceive("sta1", "ap2", 1, dot11rKeyOne, 1); !errors.Is(err, impl.ErrSessionAP) {
		t.Fatalf("BroadcastReceive on a foreign access point = %v, want ErrSessionAP", err)
	}
	if _, err := guard.BroadcastReceive("sta1", "ap1", 2, "gk-missing", 1); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("BroadcastReceive with an unknown key = %v, want ErrUnknownKey", err)
	}
	stats := guard.Stats()
	if stats.Recoveries != 1 || stats.Rejected != 13 || stats.Broadcasts != 1 || stats.Revision != 10 {
		t.Fatalf("Stats() = %+v, want thirteen rejections at revision 10", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAPAndSTAQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxAPs:    2,
		MaxSTAs:   2,
		MaxKeys:   2,
		MaxWindow: 4,
		MaxScan:   8,
	}
	guard := impl.NewDot11rGroupKeySync(cfg)
	mustRegisterAP(t, guard, "ap1", "md-one", dot11rKeyOne)
	mustRegisterAP(t, guard, "ap2", "md-one", dot11rKeyOne)
	mustJoinSTA(t, guard, "sta1", "ap1")
	mustJoinSTA(t, guard, "sta2", "ap2")
	if _, err := guard.JoinSTA("sta3", "ap1"); !errors.Is(err, impl.ErrSTALimit) {
		t.Fatalf("JoinSTA past the station budget = %v, want ErrSTALimit", err)
	}
	if _, err := guard.RegisterAP("ap3", "md-one", dot11rKeyOne); !errors.Is(err, impl.ErrAPLimit) {
		t.Fatalf("RegisterAP past the access point budget = %v, want ErrAPLimit", err)
	}
	mustGroupKeyUpdate(t, guard, "ap1", 1, dot11rKeyTwo)
	if _, err := guard.GroupKeyUpdate("ap1", 2, dot11rKeyThree); !errors.Is(err, impl.ErrKeyLimit) {
		t.Fatalf("GroupKeyUpdate past the key budget = %v, want ErrKeyLimit", err)
	}
	report, err := guard.EvictKeyCache("ap1", 1)
	if err != nil {
		t.Fatalf("EvictKeyCache(ap1, 1): %v", err)
	}
	if report != (impl.EvictReport{APID: "ap1", Evicted: 1, Remaining: 1, Scanned: 2, Revision: 6}) {
		t.Fatalf("EvictKeyCache(ap1, 1) = %+v, want one key evicted at revision 6", report)
	}
	mustGroupKeyUpdate(t, guard, "ap1", 2, dot11rKeyThree)
	stats := guard.Stats()
	if stats.Rejected != 3 || stats.Evictions != 1 || stats.Evicted != 1 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want three rejections and one eviction at revision 7", stats)
	}
	if got := guard.GroupKeyCount("ap1"); got != 2 {
		t.Fatalf("GroupKeyCount(ap1) = %d, want 2", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEvictKeyCacheBudgetAndScan(t *testing.T) {
	guard := newDot11rSync(t)
	mustRegisterAP(t, guard, "ap1", "md-one", dot11rKeyOne)
	mustGroupKeyUpdate(t, guard, "ap1", 1, dot11rKeyTwo)
	mustGroupKeyUpdate(t, guard, "ap1", 2, dot11rKeyThree)
	mustGroupKeyUpdate(t, guard, "ap1", 3, "gk-four")
	mustGroupKeyUpdate(t, guard, "ap1", 4, "gk-five")
	if got := guard.GroupKeyCount("ap1"); got != 5 {
		t.Fatalf("GroupKeyCount(ap1) = %d, want 5", got)
	}
	first, err := guard.EvictKeyCache("ap1", 2)
	if err != nil {
		t.Fatalf("EvictKeyCache(ap1, 2): %v", err)
	}
	if first != (impl.EvictReport{APID: "ap1", Evicted: 3, Remaining: 2, Scanned: 5, Revision: 6}) {
		t.Fatalf("EvictKeyCache(ap1, 2) = %+v, want three keys evicted at revision 6", first)
	}
	if view, ok := guard.GroupKeyAt("ap1", 1); ok || view.KeyID != "" {
		t.Fatalf("GroupKeyAt(ap1, 1) = %+v/%v, want the evicted key gone", view, ok)
	}
	if view, ok := guard.GroupKeyAt("ap1", 5); !ok || !view.Current || view.KeyID != "gk-five" {
		t.Fatalf("GroupKeyAt(ap1, 5) = %+v/%v, want the current key kept", view, ok)
	}
	second, err := guard.EvictKeyCache("ap1", 1)
	if err != nil {
		t.Fatalf("EvictKeyCache(ap1, 1): %v", err)
	}
	if second != (impl.EvictReport{APID: "ap1", Evicted: 1, Remaining: 1, Scanned: 2, Revision: 7}) {
		t.Fatalf("EvictKeyCache(ap1, 1) = %+v, want one key evicted at revision 7", second)
	}
	again, err := guard.EvictKeyCache("ap1", 1)
	if err != nil {
		t.Fatalf("repeated EvictKeyCache(ap1, 1): %v", err)
	}
	if again != (impl.EvictReport{APID: "ap1", Evicted: 0, Remaining: 1, Scanned: 1, Revision: 7}) {
		t.Fatalf("repeated EvictKeyCache(ap1, 1) = %+v, want no change at revision 7", again)
	}
	if _, err := guard.EvictKeyCache("ap1", 0); !errors.Is(err, impl.ErrEvictKeep) {
		t.Fatalf("EvictKeyCache with a zero budget = %v, want ErrEvictKeep", err)
	}
	if _, err := guard.EvictKeyCache("ap9", 1); !errors.Is(err, impl.ErrUnknownAP) {
		t.Fatalf("EvictKeyCache on an unknown access point = %v, want ErrUnknownAP", err)
	}
	stats := guard.Stats()
	if stats.Evictions != 2 || stats.Evicted != 4 || stats.Rejected != 2 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want four keys evicted at revision 7", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsSessions(t *testing.T) {
	source := newDot11rSync(t)
	mustRegisterAP(t, source, "ap1", "md-one", dot11rKeyOne)
	mustRegisterAP(t, source, "ap2", "md-one", dot11rKeyOne)
	mustJoinSTA(t, source, "sta1", "ap1")
	mustJoinSTA(t, source, "sta2", "ap2")
	mustGroupKeyUpdate(t, source, "ap1", 1, dot11rKeyTwo)
	mustDeliverSegment(t, source, "sta1", 2, 1)
	mustGroupKeyUpdate(t, source, "ap2", 1, dot11rKeyTwo)
	mustDeliverSegment(t, source, "sta2", 2, 1)
	mustDeliverSegment(t, source, "sta2", 2, 2)
	mustBroadcastSend(t, source, "ap2", 2, dot11rKeyTwo, 7)
	mustBroadcastReceive(t, source, "sta2", "ap2", 2, dot11rKeyTwo, 1)
	mustBroadcastReceive(t, source, "sta2", "ap2", 2, dot11rKeyTwo, 2)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewDot11rGroupKeySync(impl.Config{
		MaxAPs:    8,
		MaxSTAs:   10,
		MaxKeys:   8,
		MaxWindow: 12,
		MaxScan:   32,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testDot11rConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testDot11rConfig())
	}
	if got := fresh.Generation(); got != 12 {
		t.Fatalf("Generation() after restore = %d, want 12", got)
	}
	if got := fresh.APCount(); got != 2 {
		t.Fatalf("APCount() after restore = %d, want 2", got)
	}
	if got := fresh.SessionCount(); got != 2 {
		t.Fatalf("SessionCount() after restore = %d, want 2", got)
	}
	if view, ok := fresh.Session("sta1"); !ok || view.KeyEpoch != 1 || view.Missed != 1 {
		t.Fatalf("Session(sta1) after restore = %+v/%v, want the missed second segment", view, ok)
	}
	if view, ok := fresh.Session("sta2"); !ok || view.KeyEpoch != 2 || view.Missed != 0 {
		t.Fatalf("Session(sta2) after restore = %+v/%v, want epoch two installed", view, ok)
	}
	if view, ok := fresh.PNWindow("sta2"); !ok || view.Epoch != 2 || view.Low != 1 || view.High != 2 || view.Entries != 2 {
		t.Fatalf("PNWindow(sta2) after restore = %+v/%v, want the two received sequence numbers", view, ok)
	}
	wantDot11rEpochs(t, "MissedSegments(sta1) after restore", fresh.MissedSegments("sta1"), []uint64{2})
	recovery, err := fresh.BeginKeyRecovery("sta1")
	if err != nil {
		t.Fatalf("BeginKeyRecovery(sta1) after restore: %v", err)
	}
	if _, err := fresh.CommitKeyRecovery(recovery.RecoveryID, 2); err != nil {
		t.Fatalf("CommitKeyRecovery(sta1) after restore: %v", err)
	}
	frame := mustBroadcastReceive(t, fresh, "sta1", "ap1", 2, dot11rKeyTwo, 1)
	if frame.Epoch != 2 || frame.APID != "ap1" {
		t.Fatalf("BroadcastReceive(sta1) after restore = %+v, want the current epoch", frame)
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Updates != 2 || stats.Deliveries != 3 || stats.Receives != 3 || stats.Revision != 15 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus the continued work", stats)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayloads(t *testing.T) {
	guard := newDot11rSync(t)
	mustRegisterAP(t, guard, "ap1", "md-one", dot11rKeyOne)
	mustJoinSTA(t, guard, "sta1", "ap1")
	mustGroupKeyUpdate(t, guard, "ap1", 1, dot11rKeyTwo)
	mustDeliverSegment(t, guard, "sta1", 2, 1)
	data, err := guard.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-group-key-snapshot"), data[:len(data)/2]} {
		if err := guard.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := guard.Generation(); got != 4 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 4", i, got)
		}
		if got := guard.APCount(); got != 1 {
			t.Fatalf("APCount() after rejected payload %d = %d, want 1", i, got)
		}
		if view, ok := guard.Session("sta1"); !ok || view.KeyEpoch != 1 || view.Missed != 1 {
			t.Fatalf("Session(sta1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := guard.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want 0", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConcurrentFramesOnDistinctSTAs(t *testing.T) {
	guard := newDot11rSync(t)
	mustRegisterAP(t, guard, "ap1", "md-one", dot11rKeyOne)
	stations := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	for _, sta := range stations {
		mustJoinSTA(t, guard, sta, "ap1")
	}
	mustGroupKeyUpdate(t, guard, "ap1", 1, dot11rKeyTwo)
	for _, sta := range stations {
		mustDeliverSegment(t, guard, sta, 2, 1)
		mustDeliverSegment(t, guard, sta, 2, 2)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(stations))
	for _, sta := range stations {
		wg.Add(1)
		go func(staID string) {
			defer wg.Done()
			if _, err := guard.BroadcastReceive(staID, "ap1", 2, dot11rKeyTwo, 1); err != nil {
				failures <- err
			}
		}(sta)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("BroadcastReceive: %v", err)
	}
	for _, sta := range stations {
		if view, ok := guard.Session(sta); !ok || view.KeyEpoch != 2 || view.Missed != 0 {
			t.Fatalf("Session(%s) = %+v/%v, want epoch two installed", sta, view, ok)
		}
		if view, ok := guard.PNWindow(sta); !ok || view.High != 1 || view.Entries != 1 {
			t.Fatalf("PNWindow(%s) = %+v/%v, want one accepted frame", sta, view, ok)
		}
	}
	stats := guard.Stats()
	if stats.Receives != 6 || stats.Deliveries != 12 || stats.Updates != 1 || stats.Rejected != 0 || stats.Revision != 26 {
		t.Fatalf("Stats() = %+v, want six concurrent receives at revision 26", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
