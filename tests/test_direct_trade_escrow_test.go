package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-game-dev-14"
)

var tradeCfg = impl.TradeConfig{
	MaxSlots:    3,
	MaxQuantity: 5,
	MaxValue:    1000,
	LockFrames:  3,
	MaxSessions: 2,
}

func mustNewEscrow(t *testing.T, cfg impl.TradeConfig) *impl.DirectTradeEscrow {
	t.Helper()
	escrow, err := impl.NewDirectTradeEscrow(cfg)
	if err != nil {
		t.Fatalf("NewDirectTradeEscrow: %v", err)
	}
	return escrow
}

func tradeItem(owner, id string, quantity, value int) impl.TradeItem {
	return impl.TradeItem{
		InstanceID: id,
		OwnerID:    owner,
		Quantity:   quantity,
		UnitValue:  value,
		Tradable:   true,
	}
}

func mustDeposit(t *testing.T, escrow *impl.DirectTradeEscrow, owner string, items ...impl.TradeItem) {
	t.Helper()
	if err := escrow.Deposit(owner, items); err != nil {
		t.Fatalf("Deposit(%s): %v", owner, err)
	}
}

func mustOpenTrade(t *testing.T, escrow *impl.DirectTradeEscrow, id, partyA, partyB string) impl.TradeSession {
	t.Helper()
	session, err := escrow.OpenSession(id, partyA, partyB)
	if err != nil {
		t.Fatalf("OpenSession(%s): %v", id, err)
	}
	return session
}

func mustOffer(t *testing.T, escrow *impl.DirectTradeEscrow, sessionID, partyID string, generation int, items ...impl.TradeItem) impl.OfferResult {
	t.Helper()
	result, err := escrow.Offer(sessionID, partyID, items, generation)
	if err != nil {
		t.Fatalf("Offer(%s/%s): %v", sessionID, partyID, err)
	}
	return result
}

func mustConfirmTrade(t *testing.T, escrow *impl.DirectTradeEscrow, sessionID, partyID, digest string) impl.ConfirmResult {
	t.Helper()
	result, err := escrow.Confirm(sessionID, partyID, digest)
	if err != nil {
		t.Fatalf("Confirm(%s/%s): %v", sessionID, partyID, err)
	}
	return result
}

func TestNewEscrowStartsEmpty(t *testing.T) {
	escrow := mustNewEscrow(t, tradeCfg)
	if got := escrow.Config(); got.MaxSlots != 3 || got.LockFrames != 3 || got.MaxSessions != 2 {
		t.Fatalf("Config() = %+v, want the configured bounds", got)
	}
	if _, err := escrow.Session("missing"); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("Session(missing) error = %v, want ErrUnknownSession", err)
	}
	items, err := escrow.Backpack("nobody")
	if err != nil {
		t.Fatalf("Backpack(nobody): %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("empty backpack length = %d, want 0", len(items))
	}
	if escrow.Stats().SessionsOpened != 0 || escrow.Stats().Completed != 0 {
		t.Fatalf("initial stats = %+v, want zero counters", escrow.Stats())
	}
}

func TestInvalidTradeConfigRejected(t *testing.T) {
	bad := tradeCfg
	bad.MaxSlots = 0
	if _, err := impl.NewDirectTradeEscrow(bad); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero slots error = %v, want ErrInvalidConfig", err)
	}
	bad = tradeCfg
	bad.LockFrames = 0
	if _, err := impl.NewDirectTradeEscrow(bad); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero lock frames error = %v, want ErrInvalidConfig", err)
	}
}

func TestDepositValidatesInstances(t *testing.T) {
	escrow := mustNewEscrow(t, tradeCfg)
	mustDeposit(t, escrow, "alice", tradeItem("alice", "a1", 1, 100))
	if err := escrow.Deposit("bob", []impl.TradeItem{tradeItem("bob", "a1", 1, 100)}); !errors.Is(err, impl.ErrDuplicateItem) {
		t.Fatalf("duplicate instance error = %v, want ErrDuplicateItem", err)
	}
	if err := escrow.Deposit("alice", []impl.TradeItem{tradeItem("alice", "a2", 0, 100)}); !errors.Is(err, impl.ErrQuantityLimit) {
		t.Fatalf("zero quantity error = %v, want ErrQuantityLimit", err)
	}
}

func TestOpenSessionValidatesPartiesAndLimit(t *testing.T) {
	escrow := mustNewEscrow(t, tradeCfg)
	if _, err := escrow.OpenSession("bad", "alice", "alice"); !errors.Is(err, impl.ErrInvalidParty) {
		t.Fatalf("same party error = %v, want ErrInvalidParty", err)
	}
	mustOpenTrade(t, escrow, "s1", "alice", "bob")
	if _, err := escrow.OpenSession("s1", "alice", "bob"); !errors.Is(err, impl.ErrDuplicateSession) {
		t.Fatalf("duplicate session error = %v, want ErrDuplicateSession", err)
	}
	mustOpenTrade(t, escrow, "s2", "alice", "bob")
	if _, err := escrow.OpenSession("s3", "alice", "bob"); !errors.Is(err, impl.ErrSessionLimit) {
		t.Fatalf("third session error = %v, want ErrSessionLimit", err)
	}
}

func TestOfferReservesItems(t *testing.T) {
	escrow := mustNewEscrow(t, tradeCfg)
	mustDeposit(t, escrow, "alice", tradeItem("alice", "a1", 1, 100), tradeItem("alice", "a2", 1, 20))
	mustDeposit(t, escrow, "bob", tradeItem("bob", "b1", 1, 50))
	mustOpenTrade(t, escrow, "s1", "alice", "bob")
	result := mustOffer(t, escrow, "s1", "alice", 1, tradeItem("alice", "a1", 1, 100))
	if !result.Accepted || result.Digest == "" || result.SlotCount != 1 || result.TotalValue != 100 {
		t.Fatalf("offer result = %+v, want one accepted slot worth 100", result)
	}
	backpack, err := escrow.Backpack("alice")
	if err != nil {
		t.Fatalf("Backpack: %v", err)
	}
	if len(backpack) != 1 || backpack[0].InstanceID != "a2" {
		t.Fatalf("backpack after offer = %+v, want only a2 left", backpack)
	}
	session, err := escrow.Session("s1")
	if err != nil {
		t.Fatalf("Session: %v", err)
	}
	if len(session.OfferA) != 1 || session.OfferA[0].InstanceID != "a1" {
		t.Fatalf("session offer = %+v, want a1 reserved", session.OfferA)
	}
}

func TestOfferChangeClearsBothConfirmations(t *testing.T) {
	escrow := mustNewEscrow(t, tradeCfg)
	mustDeposit(t, escrow, "alice", tradeItem("alice", "a1", 1, 100))
	mustDeposit(t, escrow, "bob", tradeItem("bob", "b1", 1, 50))
	mustOpenTrade(t, escrow, "s1", "alice", "bob")
	first := mustOffer(t, escrow, "s1", "alice", 1, tradeItem("alice", "a1", 1, 100))
	mustConfirmTrade(t, escrow, "s1", "alice", first.Digest)
	second := mustOffer(t, escrow, "s1", "bob", 1, tradeItem("bob", "b1", 1, 50))
	if second.ConfirmedA || second.ConfirmedB {
		t.Fatalf("offer result after change = %+v, want both confirmations cleared", second)
	}
	if second.Digest == first.Digest {
		t.Fatalf("digest after a second offer = %q, want it recomputed", second.Digest)
	}
	session, err := escrow.Session("s1")
	if err != nil {
		t.Fatalf("Session: %v", err)
	}
	if session.ConfirmedA || session.ConfirmedB {
		t.Fatalf("session confirmations = %v/%v, want both cleared", session.ConfirmedA, session.ConfirmedB)
	}
}

func TestStaleDigestConfirmationRejected(t *testing.T) {
	escrow := mustNewEscrow(t, tradeCfg)
	mustDeposit(t, escrow, "alice", tradeItem("alice", "a1", 1, 100))
	mustDeposit(t, escrow, "bob", tradeItem("bob", "b1", 1, 50))
	mustOpenTrade(t, escrow, "s1", "alice", "bob")
	first := mustOffer(t, escrow, "s1", "alice", 1, tradeItem("alice", "a1", 1, 100))
	mustOffer(t, escrow, "s1", "bob", 1, tradeItem("bob", "b1", 1, 50))
	if _, err := escrow.Confirm("s1", "alice", first.Digest); !errors.Is(err, impl.ErrStaleDigest) {
		t.Fatalf("stale digest error = %v, want ErrStaleDigest", err)
	}
	session, err := escrow.Session("s1")
	if err != nil {
		t.Fatalf("Session: %v", err)
	}
	if session.ConfirmedA {
		t.Fatalf("ConfirmedA = true, want the stale confirmation rejected")
	}
}

func TestBothConfirmationsLockTheSession(t *testing.T) {
	escrow := mustNewEscrow(t, tradeCfg)
	mustDeposit(t, escrow, "alice", tradeItem("alice", "a1", 1, 100))
	mustDeposit(t, escrow, "bob", tradeItem("bob", "b1", 1, 50))
	mustOpenTrade(t, escrow, "s1", "alice", "bob")
	mustOffer(t, escrow, "s1", "alice", 1, tradeItem("alice", "a1", 1, 100))
	lastOffer := mustOffer(t, escrow, "s1", "bob", 1, tradeItem("bob", "b1", 1, 50))
	mustConfirmTrade(t, escrow, "s1", "alice", lastOffer.Digest)
	result := mustConfirmTrade(t, escrow, "s1", "bob", lastOffer.Digest)
	if !result.BothConfirmed || result.LockRemaining != 3 {
		t.Fatalf("second confirmation = %+v, want both confirmed with a 3 frame lock", result)
	}
	if _, err := escrow.Offer("s1", "alice", []impl.TradeItem{tradeItem("alice", "a1", 1, 100)}, 1); !errors.Is(err, impl.ErrLocked) {
		t.Fatalf("offer during lock error = %v, want ErrLocked", err)
	}
}

func TestAdvanceSwapsReservedItemsAtZero(t *testing.T) {
	escrow := mustNewEscrow(t, tradeCfg)
	mustDeposit(t, escrow, "alice", tradeItem("alice", "a1", 1, 100))
	mustDeposit(t, escrow, "bob", tradeItem("bob", "b1", 2, 50))
	mustOpenTrade(t, escrow, "s1", "alice", "bob")
	mustOffer(t, escrow, "s1", "alice", 1, tradeItem("alice", "a1", 1, 100))
	lastOffer := mustOffer(t, escrow, "s1", "bob", 1, tradeItem("bob", "b1", 2, 50))
	mustConfirmTrade(t, escrow, "s1", "alice", lastOffer.Digest)
	mustConfirmTrade(t, escrow, "s1", "bob", lastOffer.Digest)
	finals, err := escrow.Advance(3)
	if err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if len(finals) != 1 || !finals[0].Swapped || finals[0].State != impl.TradeCompleted {
		t.Fatalf("finals = %+v, want one completed swap", finals)
	}
	aliceItems, err := escrow.Backpack("alice")
	if err != nil {
		t.Fatalf("Backpack(alice): %v", err)
	}
	if len(aliceItems) != 1 || aliceItems[0].InstanceID != "b1" || aliceItems[0].OwnerID != "alice" {
		t.Fatalf("alice backpack = %+v, want the swapped b1 owned by alice", aliceItems)
	}
	bobItems, err := escrow.Backpack("bob")
	if err != nil {
		t.Fatalf("Backpack(bob): %v", err)
	}
	if len(bobItems) != 1 || bobItems[0].InstanceID != "a1" || bobItems[0].OwnerID != "bob" {
		t.Fatalf("bob backpack = %+v, want the swapped a1 owned by bob", bobItems)
	}
}

func TestCompletedSessionIsIdempotent(t *testing.T) {
	escrow := mustNewEscrow(t, tradeCfg)
	mustDeposit(t, escrow, "alice", tradeItem("alice", "a1", 1, 100))
	mustDeposit(t, escrow, "bob", tradeItem("bob", "b1", 1, 50))
	mustOpenTrade(t, escrow, "s1", "alice", "bob")
	mustOffer(t, escrow, "s1", "alice", 1, tradeItem("alice", "a1", 1, 100))
	lastOffer := mustOffer(t, escrow, "s1", "bob", 1, tradeItem("bob", "b1", 1, 50))
	mustConfirmTrade(t, escrow, "s1", "alice", lastOffer.Digest)
	mustConfirmTrade(t, escrow, "s1", "bob", lastOffer.Digest)
	if _, err := escrow.Advance(3); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	again, err := escrow.Advance(3)
	if err != nil {
		t.Fatalf("second Advance: %v", err)
	}
	if len(again) != 0 {
		t.Fatalf("second Advance finals = %+v, want no repeated settlement", again)
	}
	confirm, err := escrow.Confirm("s1", "alice", lastOffer.Digest)
	if err != nil {
		t.Fatalf("repeated Confirm: %v", err)
	}
	if !confirm.BothConfirmed {
		t.Fatalf("repeated confirm = %+v, want the first result returned", confirm)
	}
	if escrow.Stats().Completed != 1 {
		t.Fatalf("completed counter = %d, want 1", escrow.Stats().Completed)
	}
}

func TestCancelRollsBackReservedItems(t *testing.T) {
	escrow := mustNewEscrow(t, tradeCfg)
	mustDeposit(t, escrow, "alice", tradeItem("alice", "a1", 1, 100))
	mustDeposit(t, escrow, "bob", tradeItem("bob", "b1", 1, 50))
	mustOpenTrade(t, escrow, "s1", "alice", "bob")
	mustOffer(t, escrow, "s1", "alice", 1, tradeItem("alice", "a1", 1, 100))
	rollback, err := escrow.Cancel("s1", "alice")
	if err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if rollback.State != impl.TradeRolledBack || len(rollback.Returned) != 1 || rollback.Generation != 2 {
		t.Fatalf("rollback = %+v, want one returned item at generation 2", rollback)
	}
	items, err := escrow.Backpack("alice")
	if err != nil {
		t.Fatalf("Backpack: %v", err)
	}
	if len(items) != 1 || items[0].InstanceID != "a1" {
		t.Fatalf("alice backpack after cancel = %+v, want a1 returned", items)
	}
}

func TestDisconnectRollsBackBothSides(t *testing.T) {
	escrow := mustNewEscrow(t, tradeCfg)
	mustDeposit(t, escrow, "alice", tradeItem("alice", "a1", 1, 100))
	mustDeposit(t, escrow, "bob", tradeItem("bob", "b1", 1, 50))
	mustOpenTrade(t, escrow, "s1", "alice", "bob")
	mustOffer(t, escrow, "s1", "alice", 1, tradeItem("alice", "a1", 1, 100))
	lastOffer := mustOffer(t, escrow, "s1", "bob", 1, tradeItem("bob", "b1", 1, 50))
	mustConfirmTrade(t, escrow, "s1", "alice", lastOffer.Digest)
	rollback, err := escrow.Disconnect("s1", "bob")
	if err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	if len(rollback.Returned) != 2 {
		t.Fatalf("returned items = %d, want both reservations", len(rollback.Returned))
	}
	for _, owner := range []string{"alice", "bob"} {
		items, err := escrow.Backpack(owner)
		if err != nil {
			t.Fatalf("Backpack(%s): %v", owner, err)
		}
		if len(items) != 1 {
			t.Fatalf("%s backpack = %+v, want the original item returned", owner, items)
		}
	}
}

func TestStaleGenerationRejected(t *testing.T) {
	escrow := mustNewEscrow(t, tradeCfg)
	mustDeposit(t, escrow, "alice", tradeItem("alice", "a1", 1, 100))
	mustDeposit(t, escrow, "bob", tradeItem("bob", "b1", 1, 50))
	mustOpenTrade(t, escrow, "s1", "alice", "bob")
	mustOffer(t, escrow, "s1", "alice", 1, tradeItem("alice", "a1", 1, 100))
	if _, err := escrow.Cancel("s1", "alice"); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if _, err := escrow.Offer("s1", "alice", []impl.TradeItem{tradeItem("alice", "a1", 1, 100)}, 1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale generation offer error = %v, want ErrStaleGeneration", err)
	}
}

func TestValueLimitRejectsWholeOffer(t *testing.T) {
	escrow := mustNewEscrow(t, tradeCfg)
	mustDeposit(t, escrow, "alice",
		tradeItem("alice", "e1", 1, 500),
		tradeItem("alice", "e2", 1, 500),
		tradeItem("alice", "e3", 1, 500),
	)
	mustDeposit(t, escrow, "bob", tradeItem("bob", "b1", 1, 10))
	mustOpenTrade(t, escrow, "s1", "alice", "bob")
	mustOffer(t, escrow, "s1", "alice", 1, tradeItem("alice", "e1", 1, 500), tradeItem("alice", "e2", 1, 500))
	if _, err := escrow.Offer("s1", "alice", []impl.TradeItem{
		tradeItem("alice", "e1", 1, 500),
		tradeItem("alice", "e2", 1, 500),
		tradeItem("alice", "e3", 1, 500),
	}, 1); !errors.Is(err, impl.ErrValueLimit) {
		t.Fatalf("over value offer error = %v, want ErrValueLimit", err)
	}
	session, err := escrow.Session("s1")
	if err != nil {
		t.Fatalf("Session: %v", err)
	}
	if len(session.OfferA) != 2 {
		t.Fatalf("offer after rejected change = %+v, want the previous two items kept", session.OfferA)
	}
}

func TestSnapshotRestoreKeepsConfirmations(t *testing.T) {
	escrow := mustNewEscrow(t, tradeCfg)
	mustDeposit(t, escrow, "alice", tradeItem("alice", "a1", 1, 100))
	mustDeposit(t, escrow, "bob", tradeItem("bob", "b1", 1, 50))
	mustOpenTrade(t, escrow, "s1", "alice", "bob")
	mustOffer(t, escrow, "s1", "alice", 1, tradeItem("alice", "a1", 1, 100))
	lastOffer := mustOffer(t, escrow, "s1", "bob", 1, tradeItem("bob", "b1", 1, 50))
	mustConfirmTrade(t, escrow, "s1", "alice", lastOffer.Digest)
	mustConfirmTrade(t, escrow, "s1", "bob", lastOffer.Digest)
	data, err := escrow.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if _, err := escrow.Advance(3); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if err := escrow.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	session, err := escrow.Session("s1")
	if err != nil {
		t.Fatalf("Session after restore: %v", err)
	}
	if session.State != impl.TradeLocked || !session.ConfirmedA || !session.ConfirmedB {
		t.Fatalf("restored session = %+v, want the locked confirmations restored", session)
	}
	if session.Digest != lastOffer.Digest || session.LockRemaining != 3 {
		t.Fatalf("restored digest/lock = %q/%d, want %q/3", session.Digest, session.LockRemaining, lastOffer.Digest)
	}
	if err := escrow.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(nil) error = %v, want ErrBadSnapshot", err)
	}
}
