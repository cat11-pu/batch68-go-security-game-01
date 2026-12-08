package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-safety-net-06"
)

func newOspfChain(t *testing.T) *impl.OspfKeyChainLsa {
	t.Helper()
	chain, err := impl.NewOspfKeyChainLsa(impl.OspfKeyChainConfig{
		Keys: []impl.OspfKeyEntry{
			{ID: 1, Algorithm: "hmac-sha256", Material: "old-secret", SendFrom: 0, SendUntil: 100, AcceptFrom: 0, AcceptUntil: 150},
			{ID: 2, Algorithm: "hmac-sha256", Material: "new-secret", SendFrom: 100, SendUntil: 200, AcceptFrom: 90, AcceptUntil: 250},
		},
		SelfRouter:   "10.0.0.1",
		MaxKeys:      4,
		MaxClockSkew: 5,
		MaxLSAge:     3600,
		ReplayWindow: 64,
	})
	if err != nil {
		t.Fatalf("new key chain: %v", err)
	}
	return chain
}

func sendPacket(t *testing.T, chain *impl.OspfKeyChainLsa, neighbor string, keyID int, seq uint64, payload string) error {
	t.Helper()
	digest, err := chain.DigestFor(keyID, payload)
	if err != nil {
		t.Fatalf("digest for key %d: %v", keyID, err)
	}
	return chain.Receive(neighbor, keyID, seq, digest, payload)
}

func TestSendKeySelectsCurrentSendWindow(t *testing.T) {
	chain := newOspfChain(t)
	key, err := chain.SendKey()
	if err != nil {
		t.Fatalf("send key at start: %v", err)
	}
	if key.ID != 1 {
		t.Fatalf("send key at start = %d, want 1", key.ID)
	}
	chain.SetNow(120)
	key, err = chain.SendKey()
	if err != nil {
		t.Fatalf("send key after rotation: %v", err)
	}
	if key.ID != 2 || key.Material != "new-secret" {
		t.Fatalf("send key after rotation = %+v, want key 2", key)
	}
}

func TestAcceptingKeyIDsOverlapDuringRotation(t *testing.T) {
	chain := newOspfChain(t)
	chain.SetNow(95)
	ids := chain.AcceptingKeyIDs()
	if len(ids) != 2 || ids[0] != 1 || ids[1] != 2 {
		t.Fatalf("accepting keys at overlap = %v, want [1 2]", ids)
	}
	chain.SetNow(400)
	if ids := chain.AcceptingKeyIDs(); len(ids) != 0 {
		t.Fatalf("accepting keys after both windows = %v, want none", ids)
	}
}

func TestReceiveAcceptsValidPacketAndAdvancesHighWater(t *testing.T) {
	chain := newOspfChain(t)
	if err := sendPacket(t, chain, "192.0.2.1", 1, 10, "hello-ospf"); err != nil {
		t.Fatalf("receive valid packet: %v", err)
	}
	if high, ok := chain.NeighborHighWater("192.0.2.1"); !ok || high != 10 {
		t.Fatalf("high water = %d/%v, want 10", high, ok)
	}
	if err := sendPacket(t, chain, "192.0.2.1", 1, 11, "hello-ospf"); err != nil {
		t.Fatalf("receive next packet: %v", err)
	}
	if high, _ := chain.NeighborHighWater("192.0.2.1"); high != 11 {
		t.Fatalf("high water after second packet = %d, want 11", high)
	}
	if chain.Stats().PacketsAccepted != 2 {
		t.Fatalf("accepted packets = %d, want 2", chain.Stats().PacketsAccepted)
	}
}

func TestReceiveRejectsReplayedSequence(t *testing.T) {
	chain := newOspfChain(t)
	if err := sendPacket(t, chain, "192.0.2.2", 1, 10, "update-a"); err != nil {
		t.Fatalf("receive first packet: %v", err)
	}
	if err := sendPacket(t, chain, "192.0.2.2", 1, 10, "update-a"); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("replayed packet err = %v, want ErrReplay", err)
	}
	if high, _ := chain.NeighborHighWater("192.0.2.2"); high != 10 {
		t.Fatalf("high water after replay = %d, want 10", high)
	}
	if chain.Stats().Replays != 1 {
		t.Fatalf("replay counter = %d, want 1", chain.Stats().Replays)
	}
}

func TestReceiveRejectsSequenceOutsideWindow(t *testing.T) {
	chain := newOspfChain(t)
	if err := sendPacket(t, chain, "192.0.2.3", 1, 10, "update-b"); err != nil {
		t.Fatalf("receive baseline packet: %v", err)
	}
	if err := sendPacket(t, chain, "192.0.2.3", 1, 75, "update-b"); !errors.Is(err, impl.ErrSeqTooFar) {
		t.Fatalf("far sequence err = %v, want ErrSeqTooFar", err)
	}
	if high, _ := chain.NeighborHighWater("192.0.2.3"); high != 10 {
		t.Fatalf("high water after rejected sequence = %d, want 10", high)
	}
}

func TestReceiveRejectsBadDigest(t *testing.T) {
	chain := newOspfChain(t)
	if err := chain.Receive("192.0.2.4", 1, 7, "0000000000000000", "hello-ospf"); !errors.Is(err, impl.ErrBadDigest) {
		t.Fatalf("bad digest err = %v, want ErrBadDigest", err)
	}
	if high, ok := chain.NeighborHighWater("192.0.2.4"); ok || high != 0 {
		t.Fatalf("high water after bad digest = %d/%v, want absent", high, ok)
	}
	if chain.Stats().PacketsRejected != 1 {
		t.Fatalf("rejected packets = %d, want 1", chain.Stats().PacketsRejected)
	}
}

func TestReceiveRejectsKeyOutsideAcceptWindow(t *testing.T) {
	chain := newOspfChain(t)
	chain.SetNow(400)
	digest, err := chain.DigestFor(2, "late-packet")
	if err != nil {
		t.Fatalf("digest for key 2: %v", err)
	}
	if err := chain.Receive("192.0.2.5", 2, 1, digest, "late-packet"); !errors.Is(err, impl.ErrKeyNotAccepting) {
		t.Fatalf("expired key err = %v, want ErrKeyNotAccepting", err)
	}
}

func TestInstallKeyEnforcesBudgetAndDuplicates(t *testing.T) {
	chain := newOspfChain(t)
	if err := chain.InstallKey(impl.OspfKeyEntry{ID: 1, Algorithm: "hmac-sha256", Material: "dup", SendFrom: 0, SendUntil: 10, AcceptFrom: 0, AcceptUntil: 10}); !errors.Is(err, impl.ErrKeyExists) {
		t.Fatalf("duplicate key err = %v, want ErrKeyExists", err)
	}
	if err := chain.InstallKey(impl.OspfKeyEntry{ID: 3, Algorithm: "hmac-sha256", Material: "third", SendFrom: 0, SendUntil: 10, AcceptFrom: 0, AcceptUntil: 10}); err != nil {
		t.Fatalf("install third key: %v", err)
	}
	if err := chain.InstallKey(impl.OspfKeyEntry{ID: 4, Algorithm: "hmac-sha256", Material: "fourth", SendFrom: 0, SendUntil: 10, AcceptFrom: 0, AcceptUntil: 10}); err != nil {
		t.Fatalf("install fourth key: %v", err)
	}
	if err := chain.InstallKey(impl.OspfKeyEntry{ID: 5, Algorithm: "hmac-sha256", Material: "fifth", SendFrom: 0, SendUntil: 10, AcceptFrom: 0, AcceptUntil: 10}); !errors.Is(err, impl.ErrKeyBudget) {
		t.Fatalf("over budget key err = %v, want ErrKeyBudget", err)
	}
	if err := chain.InstallKey(impl.OspfKeyEntry{ID: 6, Algorithm: "hmac-sha256", Material: "bad", SendFrom: 20, SendUntil: 10, AcceptFrom: 0, AcceptUntil: 10}); !errors.Is(err, impl.ErrBadKey) {
		t.Fatalf("bad windows err = %v, want ErrBadKey", err)
	}
}

func TestLSAInstallAndChecksumAgeTieBreak(t *testing.T) {
	chain := newOspfChain(t)
	key := impl.OspfLSAKey{Type: 1, LinkStateID: "10.9.0.0", Origin: "10.0.0.2"}
	out, err := chain.ReceiveLSA(impl.OspfLSA{Type: 1, LinkStateID: "10.9.0.0", Origin: "10.0.0.2", Seq: 5, Checksum: 100, Age: 10})
	if err != nil {
		t.Fatalf("install first advertisement: %v", err)
	}
	if out.Action != impl.LSAInstalled {
		t.Fatalf("first action = %q, want installed", out.Action)
	}
	out, err = chain.ReceiveLSA(impl.OspfLSA{Type: 1, LinkStateID: "10.9.0.0", Origin: "10.0.0.2", Seq: 5, Checksum: 90, Age: 4})
	if err != nil {
		t.Fatalf("receive lower checksum: %v", err)
	}
	if out.Action != impl.LSADiscarded {
		t.Fatalf("lower checksum action = %q, want discarded", out.Action)
	}
	out, err = chain.ReceiveLSA(impl.OspfLSA{Type: 1, LinkStateID: "10.9.0.0", Origin: "10.0.0.2", Seq: 5, Checksum: 110, Age: 12})
	if err != nil {
		t.Fatalf("receive higher checksum: %v", err)
	}
	if out.Action != impl.LSAInstalled {
		t.Fatalf("higher checksum action = %q, want installed", out.Action)
	}
	out, err = chain.ReceiveLSA(impl.OspfLSA{Type: 1, LinkStateID: "10.9.0.0", Origin: "10.0.0.2", Seq: 5, Checksum: 110, Age: 5})
	if err != nil {
		t.Fatalf("receive younger copy: %v", err)
	}
	if out.Action != impl.LSAInstalled {
		t.Fatalf("younger copy action = %q, want installed", out.Action)
	}
	out, err = chain.ReceiveLSA(impl.OspfLSA{Type: 1, LinkStateID: "10.9.0.0", Origin: "10.0.0.2", Seq: 5, Checksum: 110, Age: 9})
	if err != nil {
		t.Fatalf("receive older copy: %v", err)
	}
	if out.Action != impl.LSADiscarded {
		t.Fatalf("older copy action = %q, want discarded", out.Action)
	}
	got, ok := chain.InstalledLSA(key)
	if !ok || got.Age != 5 || got.Checksum != 110 {
		t.Fatalf("installed advertisement = %+v/%v, want age 5 checksum 110", got, ok)
	}
}

func TestLSAOlderSequenceDiscarded(t *testing.T) {
	chain := newOspfChain(t)
	if _, err := chain.ReceiveLSA(impl.OspfLSA{Type: 1, LinkStateID: "10.9.1.0", Origin: "10.0.0.2", Seq: 5, Checksum: 100, Age: 10}); err != nil {
		t.Fatalf("install advertisement: %v", err)
	}
	out, err := chain.ReceiveLSA(impl.OspfLSA{Type: 1, LinkStateID: "10.9.1.0", Origin: "10.0.0.2", Seq: 4, Checksum: 900, Age: 1})
	if err != nil {
		t.Fatalf("receive older sequence: %v", err)
	}
	if out.Action != impl.LSADiscarded {
		t.Fatalf("older sequence action = %q, want discarded", out.Action)
	}
	got, ok := chain.InstalledLSA(impl.OspfLSAKey{Type: 1, LinkStateID: "10.9.1.0", Origin: "10.0.0.2"})
	if !ok || got.Seq != 5 || got.Checksum != 100 {
		t.Fatalf("installed advertisement changed to %+v", got)
	}
	if chain.Stats().LSAsDiscarded != 1 {
		t.Fatalf("discarded counter = %d, want 1", chain.Stats().LSAsDiscarded)
	}
}

func TestSelfOriginatedOlderLSARefreshes(t *testing.T) {
	chain := newOspfChain(t)
	if _, err := chain.ReceiveLSA(impl.OspfLSA{Type: 1, LinkStateID: "10.9.2.0", Origin: "10.0.0.1", Seq: 5, Checksum: 100, Age: 20}); err != nil {
		t.Fatalf("install self advertisement: %v", err)
	}
	out, err := chain.ReceiveLSA(impl.OspfLSA{Type: 1, LinkStateID: "10.9.2.0", Origin: "10.0.0.1", Seq: 4, Checksum: 100, Age: 2})
	if err != nil {
		t.Fatalf("receive older self copy: %v", err)
	}
	if out.Action != impl.LSARefreshed {
		t.Fatalf("self copy action = %q, want refreshed", out.Action)
	}
	if out.Installed.Seq != 6 || out.Installed.Age != 0 {
		t.Fatalf("refreshed advertisement = %+v, want seq 6 age 0", out.Installed)
	}
	if chain.Stats().Fightbacks != 1 {
		t.Fatalf("fightback counter = %d, want 1", chain.Stats().Fightbacks)
	}
}

func TestLSAInvalidRejected(t *testing.T) {
	chain := newOspfChain(t)
	if _, err := chain.ReceiveLSA(impl.OspfLSA{Type: 0, LinkStateID: "10.9.3.0", Origin: "10.0.0.2", Seq: 1, Checksum: 1, Age: 1}); !errors.Is(err, impl.ErrBadLSA) {
		t.Fatalf("zero type err = %v, want ErrBadLSA", err)
	}
	if _, err := chain.ReceiveLSA(impl.OspfLSA{Type: 1, LinkStateID: "", Origin: "10.0.0.2", Seq: 1, Checksum: 1, Age: 1}); !errors.Is(err, impl.ErrBadLSA) {
		t.Fatalf("empty id err = %v, want ErrBadLSA", err)
	}
	if _, err := chain.ReceiveLSA(impl.OspfLSA{Type: 1, LinkStateID: "10.9.3.0", Origin: "10.0.0.2", Seq: 1, Checksum: 1, Age: 3601}); !errors.Is(err, impl.ErrBadLSA) {
		t.Fatalf("over age err = %v, want ErrBadLSA", err)
	}
}

func TestAgeTickFlushesAtMaxAge(t *testing.T) {
	chain := newOspfChain(t)
	if _, err := chain.ReceiveLSA(impl.OspfLSA{Type: 1, LinkStateID: "10.9.4.0", Origin: "10.0.0.2", Seq: 1, Checksum: 1, Age: 3599}); err != nil {
		t.Fatalf("install advertisement: %v", err)
	}
	if err := chain.AgeTick(1); err != nil {
		t.Fatalf("age tick: %v", err)
	}
	if _, ok := chain.InstalledLSA(impl.OspfLSAKey{Type: 1, LinkStateID: "10.9.4.0", Origin: "10.0.0.2"}); ok {
		t.Fatal("advertisement must be flushed at maximum age")
	}
	if err := chain.AgeTick(-1); !errors.Is(err, impl.ErrBadAge) {
		t.Fatalf("negative age tick err = %v, want ErrBadAge", err)
	}
}

func TestConcurrentReceiveSameSequenceSingleWinner(t *testing.T) {
	chain := newOspfChain(t)
	digest, err := chain.DigestFor(1, "race-packet")
	if err != nil {
		t.Fatalf("digest: %v", err)
	}
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			errs[slot] = chain.Receive("192.0.2.9", 1, 42, digest, "race-packet")
		}(i)
	}
	wg.Wait()
	accepted, replayed := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrReplay):
			replayed++
		}
	}
	if accepted != 1 || replayed != 7 {
		t.Fatalf("accepted=%d replayed=%d, want single winner", accepted, replayed)
	}
	if high, _ := chain.NeighborHighWater("192.0.2.9"); high != 42 {
		t.Fatalf("high water = %d, want 42", high)
	}
}

func TestSnapshotRestoreKeepsHighWaterAndLSA(t *testing.T) {
	chain := newOspfChain(t)
	if err := sendPacket(t, chain, "192.0.2.10", 1, 7, "state"); err != nil {
		t.Fatalf("receive packet: %v", err)
	}
	if _, err := chain.ReceiveLSA(impl.OspfLSA{Type: 1, LinkStateID: "10.9.5.0", Origin: "10.0.0.2", Seq: 3, Checksum: 44, Age: 8}); err != nil {
		t.Fatalf("install advertisement: %v", err)
	}
	data, err := chain.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	restored := newOspfChain(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if high, ok := restored.NeighborHighWater("192.0.2.10"); !ok || high != 7 {
		t.Fatalf("restored high water = %d/%v, want 7", high, ok)
	}
	got, ok := restored.InstalledLSA(impl.OspfLSAKey{Type: 1, LinkStateID: "10.9.5.0", Origin: "10.0.0.2"})
	if !ok || got.Seq != 3 || got.Checksum != 44 {
		t.Fatalf("restored advertisement = %+v/%v", got, ok)
	}
	if err := sendPacket(t, restored, "192.0.2.10", 1, 7, "state"); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("replay after restore err = %v, want ErrReplay", err)
	}
	restored.SetNow(120)
	key, err := restored.SendKey()
	if err != nil || key.ID != 2 {
		t.Fatalf("send key after restore = %+v/%v, want key 2", key, err)
	}
	if err := restored.Restore([]byte("{")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore err = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.InstalledLSA(impl.OspfLSAKey{Type: 1, LinkStateID: "10.9.5.0", Origin: "10.0.0.2"}); !ok {
		t.Fatal("rejected restore must keep the previous database")
	}
}
