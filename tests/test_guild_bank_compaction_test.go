package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-guild-bank-compaction"
)

func testBankConfig() impl.BankConfig {
	return impl.BankConfig{
		MaxItems:        8,
		MaxReservations: 32,
		MaxLedgerScan:   64,
	}
}

func newBank(t *testing.T) *impl.GuildBank {
	t.Helper()
	return impl.NewGuildBank(testBankConfig())
}

func depositItems(t *testing.T, bank *impl.GuildBank, member, item string, qty int64) impl.ItemBalance {
	t.Helper()
	view, err := bank.Deposit(member, item, qty)
	if err != nil {
		t.Fatalf("Deposit(%s, %s, %d): %v", member, item, qty, err)
	}
	return view
}

func withdrawItems(t *testing.T, bank *impl.GuildBank, member, item string, qty int64) impl.ItemBalance {
	t.Helper()
	view, err := bank.Withdraw(member, item, qty)
	if err != nil {
		t.Fatalf("Withdraw(%s, %s, %d): %v", member, item, qty, err)
	}
	return view
}

func registerReservation(t *testing.T, bank *impl.GuildBank, id, member, item string, qty int64) impl.Reservation {
	t.Helper()
	reservation, err := bank.Reserve(impl.ReserveRequest{ID: id, Member: member, Item: item, Quantity: qty})
	if err != nil {
		t.Fatalf("Reserve(%s, %s, %s, %d): %v", id, member, item, qty, err)
	}
	return reservation
}

func TestNewGuildBankAdvertisesEmptyLedger(t *testing.T) {
	bank := newBank(t)
	if got := bank.Config(); got != testBankConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testBankConfig())
	}
	if got := bank.Balance("ore"); got != (impl.ItemBalance{Item: "ore"}) {
		t.Fatalf("Balance(ore) = %+v, want an empty item view", got)
	}
	if _, ok := bank.LookupReservation("res-1"); ok {
		t.Fatal("LookupReservation reported a reservation that was never registered")
	}
	if _, ok := bank.MemberHolding("alice", "ore"); ok {
		t.Fatal("MemberHolding reported a holding that was never withdrawn")
	}
	if names := bank.ItemNames(); len(names) != 0 {
		t.Fatalf("ItemNames() = %v, want no items", names)
	}
	if got := bank.Stats(); got != (impl.BankStats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	view := depositItems(t, bank, "alice", "ore", 25)
	if view.Item != "ore" || view.Total != 25 || view.Reserved != 0 || view.Available != 25 || view.Reservations != 0 || view.Revision != 1 {
		t.Fatalf("Balance(ore) = %+v, want 25 available at revision 1", view)
	}
	stats := bank.Stats()
	if stats.Deposited != 25 || stats.Entries != 1 || stats.Live != 0 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one deposit and no reservations", stats)
	}
	if bank.Generation() != 1 {
		t.Fatalf("Generation() = %d, want 1 after the first write", bank.Generation())
	}
}

func TestReconfigureShrinksReservationHeadroom(t *testing.T) {
	bank := newBank(t)
	tight := impl.BankConfig{MaxItems: 8, MaxReservations: 2, MaxLedgerScan: 64}
	if err := bank.Reconfigure(tight); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	if got := bank.Config(); got != tight {
		t.Fatalf("Config() = %+v, want %+v", got, tight)
	}
	depositItems(t, bank, "alice", "ore", 30)
	registerReservation(t, bank, "res-1", "alice", "ore", 10)
	registerReservation(t, bank, "res-2", "alice", "ore", 10)
	if _, err := bank.Reserve(impl.ReserveRequest{ID: "res-3", Member: "alice", Item: "ore", Quantity: 5}); !errors.Is(err, impl.ErrReservationLimit) {
		t.Fatalf("Reserve past the configured headroom = %v, want ErrReservationLimit", err)
	}
	stats := bank.Stats()
	if stats.Live != 2 || stats.Rejected != 1 || stats.Reserved != 20 {
		t.Fatalf("Stats() = %+v, want two live reservations worth 20", stats)
	}
}

func TestReconfigureWidensItemKindCapacity(t *testing.T) {
	cfg := testBankConfig()
	cfg.MaxItems = 2
	bank := impl.NewGuildBank(cfg)
	depositItems(t, bank, "alice", "ore", 10)
	depositItems(t, bank, "alice", "herb", 10)
	if _, err := bank.Deposit("alice", "gem", 1); !errors.Is(err, impl.ErrItemLimit) {
		t.Fatalf("Deposit past the item kind capacity = %v, want ErrItemLimit", err)
	}
	wider := cfg
	wider.MaxItems = 4
	if err := bank.Reconfigure(wider); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	if got := bank.Config(); got != wider {
		t.Fatalf("Config() = %+v, want %+v", got, wider)
	}
	view := depositItems(t, bank, "alice", "gem", 3)
	if view.Total != 3 || view.Available != 3 || view.Revision != 3 {
		t.Fatalf("Balance(gem) = %+v, want three available at revision 3", view)
	}
	if names := bank.ItemNames(); len(names) != 3 {
		t.Fatalf("ItemNames() = %v, want three item kinds", names)
	}
	stats := bank.Stats()
	if stats.Deposited != 23 || stats.Rejected != 1 || stats.Entries != 3 {
		t.Fatalf("Stats() = %+v, want 23 deposited and one rejection", stats)
	}
}

func TestDepositCreditsItemBalance(t *testing.T) {
	bank := newBank(t)
	first := depositItems(t, bank, "alice", "ore", 40)
	if first.Total != 40 || first.Reserved != 0 || first.Available != 40 || first.Revision != 1 {
		t.Fatalf("Balance(ore) after the first deposit = %+v, want 40 available", first)
	}
	second := depositItems(t, bank, "bob", "ore", 15)
	if second.Total != 55 || second.Reserved != 0 || second.Available != 55 || second.Reservations != 0 || second.Revision != 2 {
		t.Fatalf("Balance(ore) after the second deposit = %+v, want 55 available", second)
	}
	stats := bank.Stats()
	if stats.Deposited != 55 || stats.Withdrawn != 0 || stats.Entries != 2 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want two deposits worth 55", stats)
	}
	summary := bank.LedgerSummary()
	if summary.Entries != 2 || summary.Generation != 2 {
		t.Fatalf("LedgerSummary() = %+v, want two entries at revision 2", summary)
	}
	if bank.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2 after two deposits", bank.Generation())
	}
}

func TestWithdrawDebitsAvailableBalance(t *testing.T) {
	bank := newBank(t)
	depositItems(t, bank, "alice", "ore", 40)
	view := withdrawItems(t, bank, "alice", "ore", 15)
	if view.Total != 25 || view.Reserved != 0 || view.Available != 25 || view.Reservations != 0 || view.Revision != 2 {
		t.Fatalf("Balance(ore) = %+v, want 25 available after the withdrawal", view)
	}
	holding, ok := bank.MemberHolding("alice", "ore")
	if !ok || holding.Amount != 15 {
		t.Fatalf("MemberHolding(alice, ore) = %+v/%v, want 15 withdrawn", holding, ok)
	}
	stats := bank.Stats()
	if stats.Deposited != 40 || stats.Withdrawn != 15 || stats.Entries != 2 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want 15 withdrawn out of 40", stats)
	}
	if bank.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2 after deposit and withdrawal", bank.Generation())
	}
}

func TestReserveFreezesQuantityUntilSettled(t *testing.T) {
	bank := newBank(t)
	depositItems(t, bank, "alice", "ore", 100)
	reservation := registerReservation(t, bank, "res-1", "alice", "ore", 30)
	if reservation.ID != "res-1" || reservation.Member != "alice" || reservation.Item != "ore" {
		t.Fatalf("reservation identity = %+v, want res-1/alice/ore", reservation)
	}
	if reservation.Quantity != 30 || reservation.Remaining != 30 || reservation.Revision != 2 {
		t.Fatalf("reservation = %+v, want 30 of 30 at revision 2", reservation)
	}
	view := bank.Balance("ore")
	if view.Total != 100 || view.Reserved != 30 || view.Available != 70 || view.Reservations != 1 {
		t.Fatalf("Balance(ore) = %+v, want 30 frozen out of 100", view)
	}
	settled, err := bank.SettleReservation("res-1", 20)
	if err != nil {
		t.Fatalf("SettleReservation: %v", err)
	}
	if settled.Total != 80 || settled.Reserved != 10 || settled.Available != 70 || settled.Reservations != 1 || settled.Revision != 3 {
		t.Fatalf("Balance(ore) after a partial settlement = %+v, want 10 still frozen", settled)
	}
	stored, ok := bank.LookupReservation("res-1")
	if !ok || stored.Remaining != 10 || stored.Quantity != 30 {
		t.Fatalf("LookupReservation(res-1) = %+v/%v, want 10 remaining of 30", stored, ok)
	}
	holding, ok := bank.MemberHolding("alice", "ore")
	if !ok || holding.Amount != 20 {
		t.Fatalf("MemberHolding(alice, ore) = %+v/%v, want 20 delivered", holding, ok)
	}
	stats := bank.Stats()
	if stats.Settled != 20 || stats.Live != 1 || stats.Reserved != 10 || stats.ReservedIn != 30 {
		t.Fatalf("Stats() = %+v, want one live reservation with 10 left", stats)
	}
	settled, err = bank.SettleReservation("res-1", 10)
	if err != nil {
		t.Fatalf("SettleReservation: %v", err)
	}
	if settled.Total != 70 || settled.Reserved != 0 || settled.Available != 70 || settled.Reservations != 0 || settled.Revision != 4 {
		t.Fatalf("Balance(ore) after the final settlement = %+v, want nothing frozen", settled)
	}
	if _, ok := bank.LookupReservation("res-1"); ok {
		t.Fatal("a fully settled reservation is still visible")
	}
	holding, ok = bank.MemberHolding("alice", "ore")
	if !ok || holding.Amount != 30 {
		t.Fatalf("MemberHolding(alice, ore) = %+v/%v, want all 30 delivered", holding, ok)
	}
	stats = bank.Stats()
	if stats.Settled != 30 || stats.Live != 0 || stats.Reserved != 0 || stats.ReservedIn != 30 {
		t.Fatalf("Stats() = %+v, want the reservation fully settled", stats)
	}
	if bank.Generation() != 4 {
		t.Fatalf("Generation() = %d, want 4 after deposit, reserve and two settlements", bank.Generation())
	}
}

func TestCancelReservationReturnsRemainingStock(t *testing.T) {
	bank := newBank(t)
	depositItems(t, bank, "alice", "ore", 50)
	registerReservation(t, bank, "res-1", "alice", "ore", 20)
	settled, err := bank.SettleReservation("res-1", 8)
	if err != nil {
		t.Fatalf("SettleReservation: %v", err)
	}
	if settled.Total != 42 || settled.Reserved != 12 || settled.Available != 30 || settled.Revision != 3 {
		t.Fatalf("Balance(ore) before cancellation = %+v, want 12 still frozen", settled)
	}
	if err := bank.CancelReservation("res-1"); err != nil {
		t.Fatalf("CancelReservation: %v", err)
	}
	view := bank.Balance("ore")
	if view.Total != 42 || view.Reserved != 0 || view.Available != 42 || view.Reservations != 0 || view.Revision != 4 {
		t.Fatalf("Balance(ore) after cancellation = %+v, want the remaining 12 released", view)
	}
	if _, ok := bank.LookupReservation("res-1"); ok {
		t.Fatal("a cancelled reservation is still visible")
	}
	if err := bank.CancelReservation("res-1"); !errors.Is(err, impl.ErrReservationMissing) {
		t.Fatalf("repeated CancelReservation = %v, want ErrReservationMissing", err)
	}
	holding, ok := bank.MemberHolding("alice", "ore")
	if !ok || holding.Amount != 8 {
		t.Fatalf("MemberHolding(alice, ore) = %+v/%v, want the settled 8 to stay", holding, ok)
	}
	stats := bank.Stats()
	if stats.Cancelled != 12 || stats.Settled != 8 || stats.Live != 0 || stats.Reserved != 0 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want 12 released and one rejection", stats)
	}
	if bank.Generation() != 4 {
		t.Fatalf("Generation() = %d, want 4 after deposit, reserve, settlement and cancellation", bank.Generation())
	}
}

func TestReserveRejectsEmptyIdentifiersAndZeroQuantity(t *testing.T) {
	bank := newBank(t)
	depositItems(t, bank, "alice", "ore", 20)
	cases := []impl.ReserveRequest{
		{ID: "", Member: "alice", Item: "ore", Quantity: 1},
		{ID: "res-1", Member: "", Item: "ore", Quantity: 1},
		{ID: "res-2", Member: "alice", Item: "", Quantity: 1},
		{ID: "res-3", Member: "alice", Item: "ore", Quantity: 0},
		{ID: "res-4", Member: "alice", Item: "ore", Quantity: -5},
	}
	for _, req := range cases {
		if _, err := bank.Reserve(req); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("Reserve(%+v) = %v, want ErrInvalidRequest", req, err)
		}
	}
	view := bank.Balance("ore")
	if view.Total != 20 || view.Reserved != 0 || view.Available != 20 || view.Reservations != 0 {
		t.Fatalf("Balance(ore) = %+v, want the rejected reservations to leave no trace", view)
	}
	stats := bank.Stats()
	if stats.Rejected != 5 || stats.Live != 0 {
		t.Fatalf("Stats() = %+v, want five rejections", stats)
	}
}

func TestReserveRejectsUnknownItemAndShortfall(t *testing.T) {
	bank := newBank(t)
	if _, err := bank.Reserve(impl.ReserveRequest{ID: "res-1", Member: "alice", Item: "ore", Quantity: 1}); !errors.Is(err, impl.ErrStockShortfall) {
		t.Fatalf("Reserve for an unknown item = %v, want ErrStockShortfall", err)
	}
	depositItems(t, bank, "alice", "ore", 10)
	if _, err := bank.Reserve(impl.ReserveRequest{ID: "res-2", Member: "alice", Item: "ore", Quantity: 11}); !errors.Is(err, impl.ErrStockShortfall) {
		t.Fatalf("Reserve above the stock = %v, want ErrStockShortfall", err)
	}
	registerReservation(t, bank, "res-3", "alice", "ore", 10)
	if _, err := bank.Reserve(impl.ReserveRequest{ID: "res-4", Member: "alice", Item: "ore", Quantity: 1}); !errors.Is(err, impl.ErrStockShortfall) {
		t.Fatalf("Reserve on fully frozen stock = %v, want ErrStockShortfall", err)
	}
	view := bank.Balance("ore")
	if view.Total != 10 || view.Reserved != 10 || view.Available != 0 || view.Reservations != 1 {
		t.Fatalf("Balance(ore) = %+v, want the full stock frozen once", view)
	}
	stats := bank.Stats()
	if stats.Rejected != 3 || stats.Live != 1 || stats.Reserved != 10 {
		t.Fatalf("Stats() = %+v, want three rejections and one live reservation", stats)
	}
}

func TestSettleReservationRejectsQuantityBeyondRemaining(t *testing.T) {
	bank := newBank(t)
	depositItems(t, bank, "alice", "ore", 10)
	registerReservation(t, bank, "res-1", "alice", "ore", 10)
	if _, err := bank.SettleReservation("res-1", 11); !errors.Is(err, impl.ErrReservationExceeded) {
		t.Fatalf("SettleReservation above the reservation = %v, want ErrReservationExceeded", err)
	}
	stored, ok := bank.LookupReservation("res-1")
	if !ok || stored.Remaining != 10 {
		t.Fatalf("LookupReservation(res-1) = %+v/%v, want the rejected settlement to leave 10", stored, ok)
	}
	if _, err := bank.SettleReservation("res-1", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("SettleReservation of zero = %v, want ErrInvalidRequest", err)
	}
	if _, err := bank.SettleReservation("res-x", 1); !errors.Is(err, impl.ErrReservationMissing) {
		t.Fatalf("SettleReservation for an unknown reservation = %v, want ErrReservationMissing", err)
	}
	settled, err := bank.SettleReservation("res-1", 10)
	if err != nil {
		t.Fatalf("SettleReservation: %v", err)
	}
	if settled.Total != 0 || settled.Reserved != 0 || settled.Available != 0 || settled.Revision != 3 {
		t.Fatalf("Balance(ore) = %+v, want the reservation fully settled", settled)
	}
	if _, err := bank.SettleReservation("res-1", 10); !errors.Is(err, impl.ErrReservationMissing) {
		t.Fatalf("repeated SettleReservation = %v, want ErrReservationMissing", err)
	}
	stats := bank.Stats()
	if stats.Settled != 10 || stats.Live != 0 || stats.Rejected != 4 {
		t.Fatalf("Stats() = %+v, want 10 settled and four rejections", stats)
	}
}

func TestReservationTableStopsAtConfiguredCapacity(t *testing.T) {
	cfg := testBankConfig()
	cfg.MaxReservations = 3
	bank := impl.NewGuildBank(cfg)
	depositItems(t, bank, "alice", "ore", 100)
	registerReservation(t, bank, "res-1", "alice", "ore", 10)
	second := registerReservation(t, bank, "res-2", "alice", "ore", 10)
	registerReservation(t, bank, "res-3", "alice", "ore", 10)
	if _, err := bank.Reserve(impl.ReserveRequest{ID: "res-4", Member: "alice", Item: "ore", Quantity: 10}); !errors.Is(err, impl.ErrReservationLimit) {
		t.Fatalf("Reserve past the configured capacity = %v, want ErrReservationLimit", err)
	}
	stats := bank.Stats()
	if stats.Live != 3 || stats.Rejected != 1 || stats.ReservedIn != 30 || stats.Reserved != 30 {
		t.Fatalf("Stats() = %+v, want three live reservations worth 30", stats)
	}
	if err := bank.CancelReservation(second.ID); err != nil {
		t.Fatalf("CancelReservation: %v", err)
	}
	if view := bank.Balance("ore"); view.Available != 80 || view.Reservations != 2 {
		t.Fatalf("Balance(ore) = %+v, want 20 released by the cancellation", view)
	}
	registerReservation(t, bank, "res-4", "alice", "ore", 25)
	view := bank.Balance("ore")
	if view.Total != 100 || view.Reserved != 45 || view.Available != 55 || view.Reservations != 3 {
		t.Fatalf("Balance(ore) = %+v, want the freed slot reused", view)
	}
	stats = bank.Stats()
	if stats.Live != 3 || stats.Reserved != 45 || stats.ReservedIn != 55 || stats.Cancelled != 10 {
		t.Fatalf("Stats() = %+v, want three live reservations worth 45", stats)
	}
}

func TestCompactionFoldsEndedLedgerWithinScanBudget(t *testing.T) {
	cfg := testBankConfig()
	bank := impl.NewGuildBank(cfg)
	depositItems(t, bank, "alice", "ore", 100)
	for i := 0; i < 30; i++ {
		id := fmt.Sprintf("res-%02d", i)
		registerReservation(t, bank, id, "alice", "ore", 1)
		if scan := bank.Stats().Scanned; scan > cfg.MaxLedgerScan {
			t.Fatalf("reservation %d examined %d ledger lines, want at most %d", i, scan, cfg.MaxLedgerScan)
		}
		if err := bank.CancelReservation(id); err != nil {
			t.Fatalf("CancelReservation(%s): %v", id, err)
		}
		if scan := bank.Stats().Scanned; scan > cfg.MaxLedgerScan {
			t.Fatalf("cancellation %d examined %d ledger lines, want at most %d", i, scan, cfg.MaxLedgerScan)
		}
	}
	summary := bank.LedgerSummary()
	if summary.Entries != 61 {
		t.Fatalf("LedgerSummary() = %+v, want 61 ledger entries before compaction", summary)
	}
	report, err := bank.Compact()
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	if report.Before != 61 || report.After != 1 || report.Dropped != 60 {
		t.Fatalf("Compact() = %+v, want 61 folded into one live entry", report)
	}
	if report.Generation != bank.Generation() || bank.Generation() != 62 {
		t.Fatalf("compaction revision = %d, bank generation = %d, want 62", report.Generation, bank.Generation())
	}
	stats := bank.Stats()
	if stats.Entries != 1 || stats.Compactions != 1 || stats.Compacted != 60 || stats.Scanned > cfg.MaxLedgerScan {
		t.Fatalf("Stats() = %+v, want one compaction that folded 60 entries", stats)
	}
	view := bank.Balance("ore")
	if view.Total != 100 || view.Reserved != 0 || view.Available != 100 || view.Reservations != 0 {
		t.Fatalf("Balance(ore) after compaction = %+v, want 100 available", view)
	}
	registerReservation(t, bank, "res-live", "alice", "ore", 5)
	if view := bank.Balance("ore"); view.Reserved != 5 || view.Available != 95 || view.Reservations != 1 {
		t.Fatalf("Balance(ore) after a fresh reservation = %+v, want 5 frozen", view)
	}
}

func TestCheckpointRoundTripKeepsReservationSettleable(t *testing.T) {
	bank := newBank(t)
	depositItems(t, bank, "alice", "ore", 100)
	registerReservation(t, bank, "res-1", "alice", "ore", 40)
	data, err := bank.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewGuildBank(impl.BankConfig{MaxItems: 4, MaxReservations: 8, MaxLedgerScan: 16})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	view := fresh.Balance("ore")
	if view.Total != 100 || view.Reserved != 40 || view.Available != 60 || view.Reservations != 1 || view.Revision != 2 {
		t.Fatalf("Balance(ore) after restore = %+v, want the checkpointed reservation", view)
	}
	stored, ok := fresh.LookupReservation("res-1")
	if !ok || stored.Member != "alice" || stored.Quantity != 40 || stored.Remaining != 40 {
		t.Fatalf("LookupReservation(res-1) after restore = %+v/%v, want the checkpointed reservation", stored, ok)
	}
	settled, err := fresh.SettleReservation("res-1", 15)
	if err != nil {
		t.Fatalf("SettleReservation after restore: %v", err)
	}
	if settled.Total != 85 || settled.Reserved != 25 || settled.Available != 60 || settled.Reservations != 1 || settled.Revision != 3 {
		t.Fatalf("Balance(ore) after restore and settlement = %+v, want 25 still frozen", settled)
	}
	holding, ok := fresh.MemberHolding("alice", "ore")
	if !ok || holding.Amount != 15 {
		t.Fatalf("MemberHolding(alice, ore) after restore = %+v/%v, want 15 delivered", holding, ok)
	}
	stats := fresh.Stats()
	if stats.Deposited != 100 || stats.Settled != 15 || stats.Live != 1 || stats.Reserved != 25 || stats.Restores != 1 {
		t.Fatalf("Stats() after restore and settlement = %+v, want one live reservation", stats)
	}
}

func TestCheckpointRejectsUnreadablePayload(t *testing.T) {
	bank := newBank(t)
	depositItems(t, bank, "alice", "ore", 100)
	registerReservation(t, bank, "res-1", "alice", "ore", 40)
	good, err := bank.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	payloads := [][]byte{
		nil,
		[]byte("not-a-bank-snapshot"),
		good[:len(good)/2],
		good[:len(good)-1],
	}
	for i, payload := range payloads {
		if err := bank.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrBadSnapshot", i, len(payload), err)
		}
		view := bank.Balance("ore")
		if view.Total != 100 || view.Reserved != 40 || view.Available != 60 {
			t.Fatalf("Balance(ore) after rejected payload %d = %+v, want the live reservation unchanged", i, view)
		}
	}
	stored, ok := bank.LookupReservation("res-1")
	if !ok || stored.Remaining != 40 {
		t.Fatalf("LookupReservation(res-1) after rejected payloads = %+v/%v, want the live reservation intact", stored, ok)
	}
	settled, err := bank.SettleReservation("res-1", 10)
	if err != nil {
		t.Fatalf("SettleReservation after rejected payloads: %v", err)
	}
	if settled.Total != 90 || settled.Reserved != 30 || settled.Available != 60 || settled.Revision != 3 {
		t.Fatalf("Balance(ore) after rejected payloads = %+v, want the bank still usable", settled)
	}
	if stats := bank.Stats(); stats.Restores != 0 {
		t.Fatalf("Stats().Restores = %d, want no successful restore", stats.Restores)
	}
}

func TestParallelWithdrawalsOnDistinctItems(t *testing.T) {
	cfg := testBankConfig()
	bank := impl.NewGuildBank(cfg)
	items := []string{"ore", "herb", "gem", "cloth", "dust", "shard"}
	for i, item := range items {
		depositItems(t, bank, fmt.Sprintf("member-%d", i), item, 10)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(items))
	for i, item := range items {
		wg.Add(1)
		go func(index int, name string) {
			defer wg.Done()
			if _, err := bank.Withdraw(fmt.Sprintf("member-%d", index), name, 4); err != nil {
				failures <- err
			}
		}(i, item)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Withdraw: %v", err)
	}
	for i, item := range items {
		view := bank.Balance(item)
		if view.Total != 6 || view.Reserved != 0 || view.Available != 6 || view.Reservations != 0 {
			t.Fatalf("Balance(%s) = %+v, want six left", item, view)
		}
		holding, ok := bank.MemberHolding(fmt.Sprintf("member-%d", i), item)
		if !ok || holding.Amount != 4 {
			t.Fatalf("MemberHolding(member-%d, %s) = %+v/%v, want four withdrawn", i, item, holding, ok)
		}
	}
	stats := bank.Stats()
	if stats.Deposited != 60 || stats.Withdrawn != 24 || stats.Entries != 12 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want six deposits and six withdrawals", stats)
	}
	if bank.Generation() != 12 {
		t.Fatalf("Generation() = %d, want 12 after twelve writes", bank.Generation())
	}
}
