package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-safety-net-09"
)

func defaultMobikeConfig() impl.MobikeConfig {
	return impl.MobikeConfig{
		MaxCandidates:       2,
		MaxUpdatesPerWindow: 8,
		UpdateWindow:        10,
		VerifyDeadline:      10,
		MaxNonceBytes:       32,
	}
}

func newMobike(t *testing.T, cfg impl.MobikeConfig) *impl.Ikev2MobikePath {
	t.Helper()
	path, err := impl.NewIkev2MobikePath(cfg)
	if err != nil {
		t.Fatalf("new mobike path table: %v", err)
	}
	return path
}

func establishPath(t *testing.T, table *impl.Ikev2MobikePath, saID string) impl.MobikePath {
	t.Helper()
	path, err := table.Establish(saID, "2001:db8::1", "2001:db8::2", "child-key", 10, 20, 64)
	if err != nil {
		t.Fatalf("establish %s: %v", saID, err)
	}
	return path
}

func protectedUpdate(saID, address, nonce string, generation uint64) impl.AddressUpdate {
	return impl.AddressUpdate{SAID: saID, NewAddress: address, Nonce: nonce, Protected: true, Generation: generation}
}

func TestEstablishCreatesActivePath(t *testing.T) {
	table := newMobike(t, defaultMobikeConfig())
	path := establishPath(t, table, "sa-1")
	if path.State != "active" || path.PeerAddress != "2001:db8::2" || path.LocalAddress != "2001:db8::1" {
		t.Fatalf("path = %+v, want active original path", path)
	}
	if table.ActivePathCount("sa-1") != 1 {
		t.Fatalf("active paths = %d, want 1", table.ActivePathCount("sa-1"))
	}
	child, ok := table.Child("sa-1")
	if !ok || child.OutboundSeq != 10 || child.InboundSeq != 20 || child.ReplayWindow != 64 || child.Key != "child-key" {
		t.Fatalf("child state = %+v/%v", child, ok)
	}
	if table.Stats().Established != 1 {
		t.Fatalf("established counter = %d, want 1", table.Stats().Established)
	}
}

func TestEstablishRejectsDuplicatesAndBadInput(t *testing.T) {
	table := newMobike(t, defaultMobikeConfig())
	establishPath(t, table, "sa-1")
	if _, err := table.Establish("sa-1", "2001:db8::1", "2001:db8::2", "key", 1, 1, 8); !errors.Is(err, impl.ErrSAExists) {
		t.Fatalf("duplicate establish err = %v, want ErrSAExists", err)
	}
	if _, err := table.Establish("sa-2", "2001:db8::1", "not-an-address", "key", 1, 1, 8); !errors.Is(err, impl.ErrBadAddress) {
		t.Fatalf("bad address err = %v, want ErrBadAddress", err)
	}
	if _, err := table.Establish("sa-3", "2001:db8::1", "2001:db8::2", "key", 1, 1, 0); !errors.Is(err, impl.ErrBadChildSeq) {
		t.Fatalf("zero replay window err = %v, want ErrBadChildSeq", err)
	}
}

func TestReceiveUpdateRecordsCandidate(t *testing.T) {
	table := newMobike(t, defaultMobikeConfig())
	establishPath(t, table, "sa-1")
	result, err := table.ReceiveUpdate(protectedUpdate("sa-1", "2001:db8::3", "nonce-one", 1))
	if err != nil {
		t.Fatalf("receive update: %v", err)
	}
	if !result.Accepted || result.State != "candidate_recorded" || result.CandidateAddress != "2001:db8::3" {
		t.Fatalf("result = %+v, want recorded candidate", result)
	}
	path, _ := table.Path("sa-1")
	if path.PeerAddress != "2001:db8::2" || path.CandidateAddress != "2001:db8::3" || path.Generation != 1 {
		t.Fatalf("path = %+v, want old path with candidate", path)
	}
	candidates := table.Candidates("sa-1")
	if len(candidates) != 1 || candidates[0].Nonce != "nonce-one" {
		t.Fatalf("candidates = %+v", candidates)
	}
	if table.Stats().UpdatesAccepted != 1 {
		t.Fatalf("accepted updates = %d, want 1", table.Stats().UpdatesAccepted)
	}
}

func TestUnprotectedUpdateIgnored(t *testing.T) {
	table := newMobike(t, defaultMobikeConfig())
	establishPath(t, table, "sa-1")
	update := protectedUpdate("sa-1", "2001:db8::9", "forged", 1)
	update.Protected = false
	if _, err := table.ReceiveUpdate(update); !errors.Is(err, impl.ErrUnprotected) {
		t.Fatalf("unprotected update err = %v, want ErrUnprotected", err)
	}
	if len(table.Candidates("sa-1")) != 0 {
		t.Fatal("unprotected update must not record a candidate")
	}
	path, _ := table.Path("sa-1")
	if path.PeerAddress != "2001:db8::2" {
		t.Fatalf("peer address = %q, want original", path.PeerAddress)
	}
	if table.Stats().UpdatesRejected != 1 {
		t.Fatalf("rejected updates = %d, want 1", table.Stats().UpdatesRejected)
	}
}

func TestVerifyRoutabilitySwitchesPath(t *testing.T) {
	table := newMobike(t, defaultMobikeConfig())
	establishPath(t, table, "sa-1")
	if _, err := table.ReceiveUpdate(protectedUpdate("sa-1", "2001:db8::3", "nonce-one", 1)); err != nil {
		t.Fatalf("receive update: %v", err)
	}
	path, err := table.VerifyRoutability("sa-1", "nonce-one")
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if path.PeerAddress != "2001:db8::3" || path.State != "active" || path.Generation != 1 {
		t.Fatalf("path after verify = %+v", path)
	}
	if path.CandidateAddress != "" || path.CandidateNonce != "" {
		t.Fatalf("candidate fields not cleared: %+v", path)
	}
	if table.ActivePathCount("sa-1") != 1 {
		t.Fatalf("active paths = %d, want 1", table.ActivePathCount("sa-1"))
	}
	if len(table.Candidates("sa-1")) != 0 {
		t.Fatal("consumed candidates must be cleared")
	}
	if table.Stats().PathSwitches != 1 {
		t.Fatalf("path switches = %d, want 1", table.Stats().PathSwitches)
	}
}

func TestVerifyWrongNonceKeepsPath(t *testing.T) {
	table := newMobike(t, defaultMobikeConfig())
	establishPath(t, table, "sa-1")
	if _, err := table.ReceiveUpdate(protectedUpdate("sa-1", "2001:db8::3", "nonce-one", 1)); err != nil {
		t.Fatalf("receive update: %v", err)
	}
	if _, err := table.VerifyRoutability("sa-1", "other-nonce"); !errors.Is(err, impl.ErrNonceMismatch) {
		t.Fatalf("wrong nonce err = %v, want ErrNonceMismatch", err)
	}
	path, _ := table.Path("sa-1")
	if path.PeerAddress != "2001:db8::2" {
		t.Fatalf("peer address = %q, want original", path.PeerAddress)
	}
	if table.Stats().VerifyFailures != 1 {
		t.Fatalf("verify failures = %d, want 1", table.Stats().VerifyFailures)
	}
}

func TestVerifyDeadlineExpires(t *testing.T) {
	table := newMobike(t, defaultMobikeConfig())
	establishPath(t, table, "sa-1")
	if _, err := table.ReceiveUpdate(protectedUpdate("sa-1", "2001:db8::3", "nonce-one", 1)); err != nil {
		t.Fatalf("receive first update: %v", err)
	}
	table.SetNow(10)
	if _, err := table.VerifyRoutability("sa-1", "nonce-one"); err != nil {
		t.Fatalf("verify at deadline: %v", err)
	}
	if _, err := table.ReceiveUpdate(protectedUpdate("sa-1", "2001:db8::4", "nonce-two", 2)); err != nil {
		t.Fatalf("receive second update: %v", err)
	}
	table.SetNow(21)
	if _, err := table.VerifyRoutability("sa-1", "nonce-two"); !errors.Is(err, impl.ErrVerifyExpired) {
		t.Fatalf("late verify err = %v, want ErrVerifyExpired", err)
	}
	path, _ := table.Path("sa-1")
	if path.PeerAddress != "2001:db8::3" {
		t.Fatalf("peer address = %q, want previous verified path", path.PeerAddress)
	}
}

func TestVerifySupersededCandidateRejected(t *testing.T) {
	table := newMobike(t, defaultMobikeConfig())
	establishPath(t, table, "sa-1")
	if _, err := table.ReceiveUpdate(protectedUpdate("sa-1", "2001:db8::3", "nonce-one", 1)); err != nil {
		t.Fatalf("receive first update: %v", err)
	}
	if _, err := table.ReceiveUpdate(protectedUpdate("sa-1", "2001:db8::4", "nonce-two", 2)); err != nil {
		t.Fatalf("receive second update: %v", err)
	}
	if _, err := table.VerifyRoutability("sa-1", "nonce-one"); !errors.Is(err, impl.ErrSuperseded) {
		t.Fatalf("old candidate err = %v, want ErrSuperseded", err)
	}
	path, _ := table.Path("sa-1")
	if path.PeerAddress != "2001:db8::2" {
		t.Fatalf("peer address = %q, want original", path.PeerAddress)
	}
	path, err := table.VerifyRoutability("sa-1", "nonce-two")
	if err != nil {
		t.Fatalf("verify newest candidate: %v", err)
	}
	if path.PeerAddress != "2001:db8::4" || path.Generation != 2 {
		t.Fatalf("path after verify = %+v", path)
	}
}

func TestCandidateBudgetEvictsOldest(t *testing.T) {
	cfg := defaultMobikeConfig()
	cfg.MaxCandidates = 1
	table := newMobike(t, cfg)
	establishPath(t, table, "sa-1")
	if _, err := table.ReceiveUpdate(protectedUpdate("sa-1", "2001:db8::3", "nonce-one", 1)); err != nil {
		t.Fatalf("receive first update: %v", err)
	}
	if _, err := table.ReceiveUpdate(protectedUpdate("sa-1", "2001:db8::4", "nonce-two", 2)); err != nil {
		t.Fatalf("receive second update: %v", err)
	}
	candidates := table.Candidates("sa-1")
	if len(candidates) != 1 || candidates[0].Generation != 2 || candidates[0].Nonce != "nonce-two" {
		t.Fatalf("candidates = %+v, want only the newest", candidates)
	}
	if _, err := table.VerifyRoutability("sa-1", "nonce-one"); !errors.Is(err, impl.ErrNonceMismatch) {
		t.Fatalf("evicted candidate err = %v, want ErrNonceMismatch", err)
	}
	if _, err := table.VerifyRoutability("sa-1", "nonce-two"); err != nil {
		t.Fatalf("verify newest candidate: %v", err)
	}
}

func TestUpdateRateBudget(t *testing.T) {
	cfg := defaultMobikeConfig()
	cfg.MaxUpdatesPerWindow = 2
	table := newMobike(t, cfg)
	establishPath(t, table, "sa-1")
	if _, err := table.ReceiveUpdate(protectedUpdate("sa-1", "2001:db8::3", "n1", 1)); err != nil {
		t.Fatalf("first update: %v", err)
	}
	if _, err := table.ReceiveUpdate(protectedUpdate("sa-1", "2001:db8::4", "n2", 2)); err != nil {
		t.Fatalf("second update: %v", err)
	}
	if _, err := table.ReceiveUpdate(protectedUpdate("sa-1", "2001:db8::5", "n3", 3)); !errors.Is(err, impl.ErrUpdateBudget) {
		t.Fatalf("over budget update err = %v, want ErrUpdateBudget", err)
	}
	table.SetNow(10)
	if _, err := table.ReceiveUpdate(protectedUpdate("sa-1", "2001:db8::5", "n3", 3)); err != nil {
		t.Fatalf("update after window reset: %v", err)
	}
}

func TestChildSAStatePreservedAcrossSwitch(t *testing.T) {
	table := newMobike(t, defaultMobikeConfig())
	establishPath(t, table, "sa-1")
	if err := table.RecordChildSeq("sa-1", 11, 21); err != nil {
		t.Fatalf("record child sequence: %v", err)
	}
	if _, err := table.ReceiveUpdate(protectedUpdate("sa-1", "2001:db8::3", "nonce-one", 1)); err != nil {
		t.Fatalf("receive update: %v", err)
	}
	if _, err := table.VerifyRoutability("sa-1", "nonce-one"); err != nil {
		t.Fatalf("verify: %v", err)
	}
	child, ok := table.Child("sa-1")
	if !ok || child.OutboundSeq != 11 || child.InboundSeq != 21 || child.ReplayWindow != 64 || child.Key != "child-key" {
		t.Fatalf("child after switch = %+v/%v, want preserved", child, ok)
	}
	if err := table.RecordChildSeq("sa-1", 10, 21); !errors.Is(err, impl.ErrBadChildSeq) {
		t.Fatalf("regressed sequence err = %v, want ErrBadChildSeq", err)
	}
	if err := table.RecordChildSeq("sa-1", 12, 22); err != nil {
		t.Fatalf("advance child sequence: %v", err)
	}
}

func TestStaleGenerationRejected(t *testing.T) {
	table := newMobike(t, defaultMobikeConfig())
	establishPath(t, table, "sa-1")
	if _, err := table.ReceiveUpdate(protectedUpdate("sa-1", "2001:db8::3", "nonce-two", 2)); err != nil {
		t.Fatalf("receive update: %v", err)
	}
	if _, err := table.ReceiveUpdate(protectedUpdate("sa-1", "2001:db8::4", "nonce-two-again", 2)); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("equal generation err = %v, want ErrStaleGeneration", err)
	}
	if _, err := table.ReceiveUpdate(protectedUpdate("sa-1", "2001:db8::5", "nonce-one", 1)); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("older generation err = %v, want ErrStaleGeneration", err)
	}
	candidates := table.Candidates("sa-1")
	if len(candidates) != 1 || candidates[0].Generation != 2 {
		t.Fatalf("candidates = %+v, want one generation two candidate", candidates)
	}
}

func TestConcurrentVerifySingleWinner(t *testing.T) {
	table := newMobike(t, defaultMobikeConfig())
	establishPath(t, table, "sa-1")
	if _, err := table.ReceiveUpdate(protectedUpdate("sa-1", "2001:db8::3", "nonce-one", 1)); err != nil {
		t.Fatalf("receive update: %v", err)
	}
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			_, errs[slot] = table.VerifyRoutability("sa-1", "nonce-one")
		}(i)
	}
	wg.Wait()
	accepted, rejected := 0, 0
	for _, err := range errs {
		if err == nil {
			accepted++
		} else {
			rejected++
		}
	}
	if accepted != 1 || rejected != 7 {
		t.Fatalf("accepted=%d rejected=%d, want single winner", accepted, rejected)
	}
	path, _ := table.Path("sa-1")
	if path.PeerAddress != "2001:db8::3" || table.Stats().PathSwitches != 1 {
		t.Fatalf("path=%+v switches=%d", path, table.Stats().PathSwitches)
	}
}

func TestCloseSecurityAssociation(t *testing.T) {
	table := newMobike(t, defaultMobikeConfig())
	establishPath(t, table, "sa-1")
	if err := table.Close("sa-1"); err != nil {
		t.Fatalf("close: %v", err)
	}
	if _, ok := table.Path("sa-1"); ok {
		t.Fatal("path must be gone after close")
	}
	if _, ok := table.Child("sa-1"); ok {
		t.Fatal("child state must be gone after close")
	}
	if table.ActivePathCount("sa-1") != 0 {
		t.Fatalf("active paths = %d, want 0", table.ActivePathCount("sa-1"))
	}
	if err := table.Close("sa-1"); !errors.Is(err, impl.ErrUnknownSA) {
		t.Fatalf("repeated close err = %v, want ErrUnknownSA", err)
	}
}

func TestSnapshotRestorePreservesPathAndChild(t *testing.T) {
	table := newMobike(t, defaultMobikeConfig())
	establishPath(t, table, "sa-1")
	if _, err := table.ReceiveUpdate(protectedUpdate("sa-1", "2001:db8::3", "nonce-one", 1)); err != nil {
		t.Fatalf("receive update: %v", err)
	}
	if _, err := table.VerifyRoutability("sa-1", "nonce-one"); err != nil {
		t.Fatalf("verify: %v", err)
	}
	if err := table.RecordChildSeq("sa-1", 12, 22); err != nil {
		t.Fatalf("record child sequence: %v", err)
	}
	data, err := table.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	restored := newMobike(t, defaultMobikeConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	path, ok := restored.Path("sa-1")
	if !ok || path.PeerAddress != "2001:db8::3" || path.Generation != 1 {
		t.Fatalf("restored path = %+v/%v", path, ok)
	}
	child, ok := restored.Child("sa-1")
	if !ok || child.OutboundSeq != 12 || child.InboundSeq != 22 || child.Key != "child-key" {
		t.Fatalf("restored child = %+v/%v", child, ok)
	}
	if err := restored.Restore([]byte("{")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore err = %v, want ErrBadSnapshot", err)
	}
	if path, ok := restored.Path("sa-1"); !ok || path.PeerAddress != "2001:db8::3" {
		t.Fatal("rejected restore must keep the previous path")
	}
}
