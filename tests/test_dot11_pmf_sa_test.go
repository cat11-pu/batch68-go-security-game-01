package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-safety-net-13"
)

func testPmfConfig() impl.PmfConfig {
	return impl.PmfConfig{
		MaxPeers:       3,
		QueryTimeout:   30,
		ReplayWindow:   8,
		MaxQueries:     4,
		MaxKeysPerPeer: 4,
		MaxDropEvents:  32,
	}
}

func advertiseTestPeer(t *testing.T, d *impl.Dot11PmfSa, addr string) {
	t.Helper()
	if err := d.Advertise(addr, true, true); err != nil {
		t.Fatalf("Advertise(%s) failed: %v", addr, err)
	}
}

func installTestKey(t *testing.T, d *impl.Dot11PmfSa, addr, keyID string, epoch uint64) {
	t.Helper()
	inst := impl.KeyInstall{Peer: addr, KeyID: keyID, Pairwise: keyID == "ptk", Epoch: epoch, InstalledAt: 10}
	if err := d.InstallKey(inst); err != nil {
		t.Fatalf("InstallKey(%s, %s, epoch=%d) failed: %v", addr, keyID, epoch, err)
	}
}

func TestAdvertiseRecordsCapability(t *testing.T) {
	d := impl.NewDot11PmfSa(testPmfConfig())
	if _, ok := d.Capability("ap-1"); ok {
		t.Fatal("fresh manager reports a capability")
	}
	if err := d.Advertise("", true, false); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty address error = %v, want ErrInvalidArgument", err)
	}
	if err := d.Advertise("ap-0", false, true); !errors.Is(err, impl.ErrInvalidCapability) {
		t.Fatalf("required without capable error = %v, want ErrInvalidCapability", err)
	}
	if _, ok := d.Capability("ap-0"); ok {
		t.Fatal("rejected combination recorded a capability")
	}
	advertiseTestPeer(t, d, "ap-1")
	caps, ok := d.Capability("ap-1")
	if !ok || !caps.ProtectedCapable || !caps.ProtectedRequired {
		t.Fatalf("capability = %+v/%v, want protected capable and required", caps, ok)
	}
	if !d.Associated("ap-1") {
		t.Fatal("peer not associated after negotiation")
	}
}

func TestAdvertiseEnforcesPeerBudget(t *testing.T) {
	cfg := testPmfConfig()
	cfg.MaxPeers = 1
	d := impl.NewDot11PmfSa(cfg)
	advertiseTestPeer(t, d, "ap-1")
	if err := d.Advertise("ap-2", true, false); !errors.Is(err, impl.ErrPeerBudget) {
		t.Fatalf("peer budget error = %v, want ErrPeerBudget", err)
	}
}

func TestInstallKeyPublishesEpoch(t *testing.T) {
	d := impl.NewDot11PmfSa(testPmfConfig())
	inst := impl.KeyInstall{Peer: "ap-1", KeyID: "ptk", Pairwise: true, Epoch: 1, InstalledAt: 10}
	if err := d.InstallKey(inst); !errors.Is(err, impl.ErrUnknownPeer) {
		t.Fatalf("install before negotiation error = %v, want ErrUnknownPeer", err)
	}
	advertiseTestPeer(t, d, "ap-1")
	installTestKey(t, d, "ap-1", "ptk", 1)
	epoch, ok := d.KeyEpoch("ap-1", "ptk")
	if !ok || epoch != 1 {
		t.Fatalf("key epoch = %d/%v, want 1/true", epoch, ok)
	}
	if _, ok := d.KeyEpoch("ap-1", "gtk-1"); ok {
		t.Fatal("uninstalled key reports an epoch")
	}
}

func TestInstallKeyRejectsStaleEpoch(t *testing.T) {
	d := impl.NewDot11PmfSa(testPmfConfig())
	advertiseTestPeer(t, d, "ap-1")
	installTestKey(t, d, "ap-1", "gtk-1", 2)
	install := impl.KeyInstall{Peer: "ap-1", KeyID: "gtk-1", Epoch: 1, InstalledAt: 20}
	if err := d.InstallKey(install); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("rollback epoch error = %v, want ErrStaleEpoch", err)
	}
	install.Epoch = 2
	if err := d.InstallKey(install); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("equal epoch error = %v, want ErrStaleEpoch", err)
	}
	if epoch, _ := d.KeyEpoch("ap-1", "gtk-1"); epoch != 2 {
		t.Fatalf("epoch after rejected installs = %d, want 2", epoch)
	}
}

func TestProtectedFrameAccepted(t *testing.T) {
	d := impl.NewDot11PmfSa(testPmfConfig())
	advertiseTestPeer(t, d, "ap-1")
	installTestKey(t, d, "ap-1", "ptk", 1)
	first, err := d.ReceiveRobustFrame("ap-1", "ptk", 1, true, 11)
	if err != nil {
		t.Fatalf("ReceiveRobustFrame failed: %v", err)
	}
	if !first.Accepted || first.Reason != impl.ReasonProtected || first.Counter != 1 || first.Epoch != 1 {
		t.Fatalf("first frame = %+v, want accepted at counter 1", first)
	}
	second, err := d.ReceiveRobustFrame("ap-1", "ptk", 2, true, 12)
	if err != nil {
		t.Fatalf("ReceiveRobustFrame failed: %v", err)
	}
	if !second.Accepted {
		t.Fatalf("second frame = %+v, want accepted", second)
	}
	if stats := d.Stats("ap-1"); stats.Accepted != 2 || stats.Frames != 2 {
		t.Fatalf("stats = %+v, want two accepted frames", stats)
	}
}

func TestUnprotectedFrameDroppedWhenRequired(t *testing.T) {
	d := impl.NewDot11PmfSa(testPmfConfig())
	advertiseTestPeer(t, d, "ap-1")
	installTestKey(t, d, "ap-1", "ptk", 1)
	result, err := d.ReceiveRobustFrame("ap-1", "ptk", 1, false, 11)
	if err != nil {
		t.Fatalf("ReceiveRobustFrame failed: %v", err)
	}
	if result.Accepted || result.Reason != impl.ReasonUnprotected {
		t.Fatalf("unprotected frame = %+v, want unprotected rejection", result)
	}
	if stats := d.Stats("ap-1"); stats.Dropped != 1 || stats.Accepted != 0 {
		t.Fatalf("stats = %+v, want one dropped frame", stats)
	}
}

func TestReplayCounterDropped(t *testing.T) {
	d := impl.NewDot11PmfSa(testPmfConfig())
	advertiseTestPeer(t, d, "ap-1")
	installTestKey(t, d, "ap-1", "gtk-1", 1)
	if result, err := d.ReceiveRobustFrame("ap-1", "gtk-1", 5, true, 11); err != nil || !result.Accepted {
		t.Fatalf("first frame = %+v/%v, want accepted", result, err)
	}
	again, err := d.ReceiveRobustFrame("ap-1", "gtk-1", 5, true, 12)
	if err != nil {
		t.Fatalf("duplicate frame failed: %v", err)
	}
	if again.Accepted || again.Reason != impl.ReasonReplay {
		t.Fatalf("duplicate frame = %+v, want replay rejection", again)
	}
	if stats := d.Stats("ap-1"); stats.Replays != 1 {
		t.Fatalf("replay counter = %d, want 1", stats.Replays)
	}
}

func TestCounterOutsideWindowDropped(t *testing.T) {
	cfg := testPmfConfig()
	cfg.ReplayWindow = 4
	d := impl.NewDot11PmfSa(cfg)
	advertiseTestPeer(t, d, "ap-1")
	installTestKey(t, d, "ap-1", "gtk-1", 1)
	if result, err := d.ReceiveRobustFrame("ap-1", "gtk-1", 100, true, 11); err != nil || !result.Accepted {
		t.Fatalf("high frame = %+v/%v, want accepted", result, err)
	}
	late, err := d.ReceiveRobustFrame("ap-1", "gtk-1", 50, true, 12)
	if err != nil {
		t.Fatalf("late frame failed: %v", err)
	}
	if late.Accepted || late.Reason != impl.ReasonCounterWindow {
		t.Fatalf("late frame = %+v, want counter window rejection", late)
	}
	if high, ok := d.HighestCounter("ap-1", "gtk-1"); !ok || high != 100 {
		t.Fatalf("highest counter = %d/%v, want 100/true", high, ok)
	}
	if stats := d.Stats("ap-1"); stats.CounterOutWindow != 1 {
		t.Fatalf("counter window rejections = %d, want 1", stats.CounterOutWindow)
	}
}

func TestProtectedDisassociationTerminates(t *testing.T) {
	d := impl.NewDot11PmfSa(testPmfConfig())
	advertiseTestPeer(t, d, "ap-1")
	installTestKey(t, d, "ap-1", "ptk", 1)
	result, err := d.ReceiveDisassoc("ap-1", true, 20)
	if err != nil {
		t.Fatalf("ReceiveDisassoc failed: %v", err)
	}
	if !result.Accepted || result.Reason != impl.ReasonTerminated {
		t.Fatalf("disassociation = %+v, want terminated", result)
	}
	if d.Associated("ap-1") {
		t.Fatal("peer still associated after protected disassociation")
	}
	if stats := d.Stats("ap-1"); stats.Terminated != 1 {
		t.Fatalf("terminated counter = %d, want 1", stats.Terminated)
	}
}

func TestStartSaQueryRecordsTransaction(t *testing.T) {
	d := impl.NewDot11PmfSa(testPmfConfig())
	advertiseTestPeer(t, d, "ap-1")
	installTestKey(t, d, "ap-1", "ptk", 1)
	query, err := d.StartSaQuery("ap-1", 42, 100)
	if err != nil {
		t.Fatalf("StartSaQuery failed: %v", err)
	}
	if query.TransactionID != 42 || query.StartedAt != 100 || query.Deadline != 130 || query.Confirmed {
		t.Fatalf("query = %+v, want transaction 42 with deadline 130", query)
	}
	if _, err := d.StartSaQuery("ap-1", 42, 101); err == nil {
		t.Fatal("duplicate transaction was accepted")
	} else if !errors.Is(err, impl.ErrDuplicateQuery) {
		t.Fatalf("duplicate transaction error = %v, want ErrDuplicateQuery", err)
	}
	if stats := d.Stats("ap-1"); stats.Queries != 1 {
		t.Fatalf("query counter = %d, want 1", stats.Queries)
	}
	if got := len(d.Queries("ap-1")); got != 1 {
		t.Fatalf("pending queries = %d, want 1", got)
	}
}

func TestAnswerSaQueryConfirmsOnce(t *testing.T) {
	d := impl.NewDot11PmfSa(testPmfConfig())
	advertiseTestPeer(t, d, "ap-1")
	installTestKey(t, d, "ap-1", "ptk", 1)
	if _, err := d.StartSaQuery("ap-1", 7, 100); err != nil {
		t.Fatalf("StartSaQuery failed: %v", err)
	}
	confirmed, err := d.AnswerSaQuery("ap-1", 7, 110)
	if err != nil {
		t.Fatalf("AnswerSaQuery failed: %v", err)
	}
	if !confirmed {
		t.Fatal("matching answer did not confirm the query")
	}
	if stats := d.Stats("ap-1"); stats.Confirmed != 1 {
		t.Fatalf("confirmed counter = %d, want 1", stats.Confirmed)
	}
	if _, err := d.AnswerSaQuery("ap-1", 7, 111); err != nil {
		t.Fatalf("repeat AnswerSaQuery failed: %v", err)
	}
	if stats := d.Stats("ap-1"); stats.Confirmed != 1 {
		t.Fatalf("confirmed counter after repeat = %d, want 1", stats.Confirmed)
	}
	if !d.Associated("ap-1") {
		t.Fatal("confirmed query terminated the association")
	}
}

func TestAnswerSaQueryUnknownTransaction(t *testing.T) {
	d := impl.NewDot11PmfSa(testPmfConfig())
	advertiseTestPeer(t, d, "ap-1")
	installTestKey(t, d, "ap-1", "ptk", 1)
	if _, err := d.AnswerSaQuery("ap-1", 99, 110); !errors.Is(err, impl.ErrUnknownQuery) {
		t.Fatalf("unknown transaction error = %v, want ErrUnknownQuery", err)
	}
}

func TestExpireQueriesTerminatesAssociation(t *testing.T) {
	d := impl.NewDot11PmfSa(testPmfConfig())
	advertiseTestPeer(t, d, "ap-1")
	installTestKey(t, d, "ap-1", "ptk", 1)
	if _, err := d.StartSaQuery("ap-1", 5, 100); err != nil {
		t.Fatalf("StartSaQuery failed: %v", err)
	}
	if got := d.ExpireQueries(129); len(got) != 0 {
		t.Fatalf("expire before deadline = %v, want none", got)
	}
	if !d.Associated("ap-1") {
		t.Fatal("association ended before the query deadline")
	}
	expired := d.ExpireQueries(131)
	if len(expired) != 1 || expired[0] != "ap-1" {
		t.Fatalf("expired peers = %v, want ap-1", expired)
	}
	if d.Associated("ap-1") {
		t.Fatal("peer still associated after query expiry")
	}
	if stats := d.Stats("ap-1"); stats.Terminated != 1 {
		t.Fatalf("terminated counter = %d, want 1", stats.Terminated)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	d := impl.NewDot11PmfSa(testPmfConfig())
	advertiseTestPeer(t, d, "ap-1")
	installTestKey(t, d, "ap-1", "ptk", 2)
	if result, err := d.ReceiveRobustFrame("ap-1", "ptk", 9, true, 11); err != nil || !result.Accepted {
		t.Fatalf("frame = %+v/%v, want accepted", result, err)
	}
	if _, err := d.StartSaQuery("ap-1", 3, 100); err != nil {
		t.Fatalf("StartSaQuery failed: %v", err)
	}
	snap, err := d.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewDot11PmfSa(testPmfConfig())
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	caps, ok := restored.Capability("ap-1")
	if !ok || !caps.ProtectedRequired {
		t.Fatalf("restored capability = %+v/%v, want required", caps, ok)
	}
	if epoch, ok := restored.KeyEpoch("ap-1", "ptk"); !ok || epoch != 2 {
		t.Fatalf("restored epoch = %d/%v, want 2/true", epoch, ok)
	}
	if got := restored.Stats("ap-1"); got != d.Stats("ap-1") {
		t.Fatalf("restored stats = %+v, want %+v", got, d.Stats("ap-1"))
	}
	if got := len(restored.Queries("ap-1")); got != 1 {
		t.Fatalf("restored queries = %d, want 1", got)
	}
}

func TestRestoreRejectsStaleEpochAndMalformed(t *testing.T) {
	source := impl.NewDot11PmfSa(testPmfConfig())
	advertiseTestPeer(t, source, "ap-1")
	installTestKey(t, source, "ap-1", "gtk-1", 1)
	snap, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	target := impl.NewDot11PmfSa(testPmfConfig())
	advertiseTestPeer(t, target, "ap-1")
	installTestKey(t, target, "ap-1", "gtk-1", 3)
	if err := target.Restore(snap); !errors.Is(err, impl.ErrEpochMismatch) {
		t.Fatalf("stale restore error = %v, want ErrEpochMismatch", err)
	}
	if epoch, _ := target.KeyEpoch("ap-1", "gtk-1"); epoch != 3 {
		t.Fatalf("epoch after stale restore = %d, want 3", epoch)
	}
	if err := target.Restore([]byte("{")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
}
