package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-other-01"
)

func newLedger(t *testing.T) *impl.TradeEscrowLedger {
	t.Helper()
	l := impl.NewTradeEscrowLedger(impl.EscrowConfig{MaxEscrows: 4, EscrowTTLSec: 30, MaxItemsPerTrade: 4})
	for i := 1; i <= 4; i += 1 {
		if err := l.RegisterItem(fmt.Sprintf("item-%d", i), "seller-1"); err != nil {
			t.Fatalf("RegisterItem failed: %v", err)
		}
	}
	return l
}

func createTrade(t *testing.T, l *impl.TradeEscrowLedger, tradeID string, itemIDs []string, now int64) impl.TradeEscrow {
	t.Helper()
	escrow, err := l.CreateEscrow(tradeID, "seller-1", "buyer-1", itemIDs, now)
	if err != nil {
		t.Fatalf("CreateEscrow failed: %v", err)
	}
	return escrow
}

func TestConfigAndRegisterItem(t *testing.T) {
	cfg := impl.EscrowConfig{MaxEscrows: 4, EscrowTTLSec: 30, MaxItemsPerTrade: 4}
	l := impl.NewTradeEscrowLedger(cfg)
	if got := l.Config(); got != cfg {
		t.Fatalf("Config = %+v, want %+v", got, cfg)
	}
	if err := l.RegisterItem("", "seller-1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank item error = %v, want ErrInvalidRequest", err)
	}
	if err := l.RegisterItem("item-1", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank owner error = %v, want ErrInvalidRequest", err)
	}
	if err := l.RegisterItem("item-1", "seller-1"); err != nil {
		t.Fatalf("RegisterItem failed: %v", err)
	}
	item, ok := l.ItemInfo("item-1")
	if !ok || item.Owner != "seller-1" || item.Locked {
		t.Fatalf("item = %+v/%v, want unlocked seller-1 item", item, ok)
	}
}

func TestDuplicateItemRejected(t *testing.T) {
	l := newLedger(t)
	if err := l.RegisterItem("item-1", "seller-2"); !errors.Is(err, impl.ErrItemExists) {
		t.Fatalf("duplicate item error = %v, want ErrItemExists", err)
	}
}

func TestCreateEscrow(t *testing.T) {
	l := newLedger(t)
	escrow := createTrade(t, l, "trade-1", []string{"item-1", "item-2"}, 1000)
	if escrow.Status != impl.EscrowOpen || escrow.ExpiresAt != 1030 {
		t.Fatalf("escrow = %+v, want open until 1030", escrow)
	}
	if escrow.SellerID != "seller-1" || escrow.BuyerID != "buyer-1" || len(escrow.ItemIDs) != 2 {
		t.Fatalf("escrow = %+v, want seller, buyer and two items", escrow)
	}
	for _, itemID := range escrow.ItemIDs {
		item, ok := l.ItemInfo(itemID)
		if !ok || !item.Locked {
			t.Fatalf("item %s = %+v/%v, want locked", itemID, item, ok)
		}
	}
	if active := l.ActiveCount(); active != 1 {
		t.Fatalf("active count = %d, want 1", active)
	}
}

func TestCreateEscrowValidation(t *testing.T) {
	l := newLedger(t)
	if _, err := l.CreateEscrow("", "seller-1", "buyer-1", []string{"item-1"}, 1000); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank trade error = %v, want ErrInvalidRequest", err)
	}
	if _, err := l.CreateEscrow("trade-1", "seller-1", "seller-1", []string{"item-1"}, 1000); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("same seller and buyer error = %v, want ErrInvalidRequest", err)
	}
	if _, err := l.CreateEscrow("trade-1", "seller-1", "buyer-1", nil, 1000); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty item list error = %v, want ErrInvalidRequest", err)
	}
	tight := impl.NewTradeEscrowLedger(impl.EscrowConfig{MaxEscrows: 1, EscrowTTLSec: 30, MaxItemsPerTrade: 1})
	if err := tight.RegisterItem("item-1", "seller-1"); err != nil {
		t.Fatalf("RegisterItem failed: %v", err)
	}
	if err := tight.RegisterItem("item-2", "seller-1"); err != nil {
		t.Fatalf("RegisterItem failed: %v", err)
	}
	if _, err := tight.CreateEscrow("trade-1", "seller-1", "buyer-1", []string{"item-1"}, 1000); err != nil {
		t.Fatalf("first trade failed: %v", err)
	}
	if _, err := tight.CreateEscrow("trade-2", "seller-1", "buyer-1", []string{"item-2"}, 1000); !errors.Is(err, impl.ErrEscrowFull) {
		t.Fatalf("escrow full error = %v, want ErrEscrowFull", err)
	}
	tooMany := impl.NewTradeEscrowLedger(impl.EscrowConfig{MaxEscrows: 2, EscrowTTLSec: 30, MaxItemsPerTrade: 1})
	if err := tooMany.RegisterItem("item-1", "seller-1"); err != nil {
		t.Fatalf("RegisterItem failed: %v", err)
	}
	if err := tooMany.RegisterItem("item-2", "seller-1"); err != nil {
		t.Fatalf("RegisterItem failed: %v", err)
	}
	if _, err := tooMany.CreateEscrow("trade-1", "seller-1", "buyer-1", []string{"item-1", "item-2"}, 1000); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("too many items error = %v, want ErrInvalidRequest", err)
	}
}

func TestDuplicateTradeRejected(t *testing.T) {
	l := newLedger(t)
	createTrade(t, l, "trade-1", []string{"item-1"}, 1000)
	if _, err := l.CreateEscrow("trade-1", "seller-1", "buyer-1", []string{"item-2"}, 1000); !errors.Is(err, impl.ErrTradeExists) {
		t.Fatalf("duplicate trade error = %v, want ErrTradeExists", err)
	}
}

func TestItemOwnershipMismatch(t *testing.T) {
	l := newLedger(t)
	if _, err := l.CreateEscrow("trade-1", "seller-2", "buyer-1", []string{"item-1"}, 1000); !errors.Is(err, impl.ErrSellerMismatch) {
		t.Fatalf("ownership mismatch error = %v, want ErrSellerMismatch", err)
	}
}

func TestItemLockedByOtherEscrow(t *testing.T) {
	l := newLedger(t)
	createTrade(t, l, "trade-1", []string{"item-1"}, 1000)
	if _, err := l.CreateEscrow("trade-2", "seller-1", "buyer-1", []string{"item-1"}, 1000); !errors.Is(err, impl.ErrItemLocked) {
		t.Fatalf("locked item error = %v, want ErrItemLocked", err)
	}
}

func TestSettleTransfersOwnership(t *testing.T) {
	l := newLedger(t)
	createTrade(t, l, "trade-1", []string{"item-1", "item-2"}, 1000)
	settled, err := l.SettleEscrow("trade-1", "request-1", 1010)
	if err != nil {
		t.Fatalf("SettleEscrow failed: %v", err)
	}
	if settled.Status != impl.EscrowSettled || settled.RequestID != "request-1" {
		t.Fatalf("settled = %+v, want settled request-1", settled)
	}
	for _, itemID := range settled.ItemIDs {
		owner, ok := l.OwnerOf(itemID)
		if !ok || owner != "buyer-1" {
			t.Fatalf("owner of %s = %q/%v, want buyer-1", itemID, owner, ok)
		}
		item, _ := l.ItemInfo(itemID)
		if item.Locked {
			t.Fatalf("item %s is still locked after settlement", itemID)
		}
	}
	if active := l.ActiveCount(); active != 0 {
		t.Fatalf("active count = %d, want 0", active)
	}
}

func TestSettleIsIdempotentForSameRequest(t *testing.T) {
	l := newLedger(t)
	createTrade(t, l, "trade-1", []string{"item-1"}, 1000)
	first, err := l.SettleEscrow("trade-1", "request-1", 1010)
	if err != nil {
		t.Fatalf("first settle failed: %v", err)
	}
	second, err := l.SettleEscrow("trade-1", "request-1", 1011)
	if err != nil {
		t.Fatalf("idempotent settle failed: %v", err)
	}
	if first.Status != second.Status || first.RequestID != second.RequestID {
		t.Fatalf("first = %+v, second = %+v, want the same settlement", first, second)
	}
	if stats := l.Stats(); stats.Settled != 1 {
		t.Fatalf("settled count = %d, want 1", stats.Settled)
	}
}

func TestSettleWithAnotherRequestRejected(t *testing.T) {
	l := newLedger(t)
	createTrade(t, l, "trade-1", []string{"item-1"}, 1000)
	if _, err := l.SettleEscrow("trade-1", "request-1", 1010); err != nil {
		t.Fatalf("first settle failed: %v", err)
	}
	if _, err := l.SettleEscrow("trade-1", "request-2", 1011); !errors.Is(err, impl.ErrAlreadySettled) {
		t.Fatalf("second request error = %v, want ErrAlreadySettled", err)
	}
}

func TestCancelReturnsItem(t *testing.T) {
	l := newLedger(t)
	createTrade(t, l, "trade-1", []string{"item-1"}, 1000)
	cancelled, err := l.CancelEscrow("trade-1", 1010)
	if err != nil {
		t.Fatalf("CancelEscrow failed: %v", err)
	}
	if cancelled.Status != impl.EscrowCancelled {
		t.Fatalf("status = %q, want cancelled", cancelled.Status)
	}
	owner, ok := l.OwnerOf("item-1")
	if !ok || owner != "seller-1" {
		t.Fatalf("owner = %q/%v, want seller-1", owner, ok)
	}
	item, _ := l.ItemInfo("item-1")
	if item.Locked {
		t.Fatal("item is still locked after cancellation")
	}
}

func TestCancelAfterSettleRejected(t *testing.T) {
	l := newLedger(t)
	createTrade(t, l, "trade-1", []string{"item-1"}, 1000)
	if _, err := l.SettleEscrow("trade-1", "request-1", 1010); err != nil {
		t.Fatalf("settle failed: %v", err)
	}
	if _, err := l.CancelEscrow("trade-1", 1011); !errors.Is(err, impl.ErrAlreadySettled) {
		t.Fatalf("cancel after settle error = %v, want ErrAlreadySettled", err)
	}
}

func TestExpiredEscrowReleasesItems(t *testing.T) {
	l := newLedger(t)
	createTrade(t, l, "trade-1", []string{"item-1"}, 1000)
	if _, err := l.SettleEscrow("trade-1", "request-1", 1031); !errors.Is(err, impl.ErrEscrowExpired) {
		t.Fatalf("expired settle error = %v, want ErrEscrowExpired", err)
	}
	owner, _ := l.OwnerOf("item-1")
	if owner != "seller-1" {
		t.Fatalf("owner = %q, want seller-1 after expiry", owner)
	}
	item, _ := l.ItemInfo("item-1")
	if item.Locked {
		t.Fatal("item is still locked after expiry")
	}
	if removed := l.PurgeExpired(1031); removed != 0 {
		t.Fatalf("purge of already expired escrow = %d, want 0", removed)
	}
	createTrade(t, l, "trade-2", []string{"item-1"}, 1031)
	if removed := l.PurgeExpired(1062); removed != 1 {
		t.Fatalf("purge removed %d, want 1", removed)
	}
}

func TestConcurrentEscrowSameItemOneWins(t *testing.T) {
	l := newLedger(t)
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i += 1 {
		tradeID := fmt.Sprintf("trade-%d", i)
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := l.CreateEscrow(tradeID, "seller-1", "buyer-1", []string{"item-1"}, 1000)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	success := 0
	for err := range errs {
		if err == nil {
			success += 1
			continue
		}
		if !errors.Is(err, impl.ErrItemLocked) {
			t.Fatalf("unexpected concurrent error = %v", err)
		}
	}
	if success != 1 {
		t.Fatalf("success = %d, want exactly 1", success)
	}
	if active := l.ActiveCount(); active != 1 {
		t.Fatalf("active count = %d, want 1", active)
	}
}

func TestSnapshotRestoreAndStats(t *testing.T) {
	l := newLedger(t)
	createTrade(t, l, "trade-1", []string{"item-1", "item-2"}, 1000)
	if _, err := l.SettleEscrow("trade-1", "request-1", 1010); err != nil {
		t.Fatalf("SettleEscrow failed: %v", err)
	}
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned no data")
	}
	restored := impl.NewTradeEscrowLedger(impl.EscrowConfig{MaxEscrows: 4, EscrowTTLSec: 30, MaxItemsPerTrade: 4})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	for _, itemID := range []string{"item-1", "item-2"} {
		owner, ok := restored.OwnerOf(itemID)
		if !ok || owner != "buyer-1" {
			t.Fatalf("restored owner of %s = %q/%v, want buyer-1", itemID, owner, ok)
		}
	}
	if escrow, ok := restored.Escrow("trade-1"); !ok || escrow.Status != impl.EscrowSettled {
		t.Fatalf("restored escrow = %+v/%v, want settled", escrow, ok)
	}
	stats := restored.Stats()
	if stats.Items != 4 || stats.Escrows != 1 || stats.Settled != 1 {
		t.Fatalf("stats = %+v, want 4 items, 1 escrow, 1 settled", stats)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.Escrow("trade-1"); !ok {
		t.Fatal("failed restore dropped the existing state")
	}
}
