package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-guild-bank-ledger"
)

func testVaultBookConfig() impl.VaultBookConfig {
	return impl.VaultBookConfig{
		MaxClaims:    64,
		MaxItemKinds: 8,
		MaxEntryScan: 32,
	}
}

func newVaultBook(t *testing.T) *impl.GuildVaultBook {
	t.Helper()
	return impl.NewGuildVaultBook(testVaultBookConfig())
}

func depositStock(t *testing.T, book *impl.GuildVaultBook, member, item string, qty int64) impl.StockView {
	t.Helper()
	view, err := book.PlaceDeposit(member, item, qty)
	if err != nil {
		t.Fatalf("PlaceDeposit(%s, %s, %d): %v", member, item, qty, err)
	}
	return view
}

func registerClaim(t *testing.T, book *impl.GuildVaultBook, id, member, item string, qty int64) impl.VaultClaim {
	t.Helper()
	claim, err := book.ClaimReservation(impl.VaultClaimRequest{ID: id, Member: member, Item: item, Quantity: qty})
	if err != nil {
		t.Fatalf("ClaimReservation(%s, %s, %s, %d): %v", id, member, item, qty, err)
	}
	return claim
}

func TestOpeningGuildVaultBookAdvertisesEmptyStock(t *testing.T) {
	book := newVaultBook(t)
	if got := book.Config(); got != testVaultBookConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testVaultBookConfig())
	}
	if got := book.VaultStock("ore"); got != (impl.StockView{Item: "ore"}) {
		t.Fatalf("VaultStock(ore) = %+v, want an empty item view", got)
	}
	if _, ok := book.Lookup("claim-1"); ok {
		t.Fatal("Lookup reported a claim that was never registered")
	}
	if got := book.Locker("alice", "ore"); got != (impl.LockerView{Member: "alice", Item: "ore"}) {
		t.Fatalf("Locker(alice, ore) = %+v, want an empty locker", got)
	}
	view := depositStock(t, book, "alice", "ore", 25)
	if view.Item != "ore" || view.Stock != 25 || view.Reserved != 0 || view.Available != 25 || view.Claims != 0 {
		t.Fatalf("VaultStock(ore) = %+v, want 25 available", view)
	}
	stats := book.Stats()
	if stats.Deposited != 25 || stats.VaultTotal != 25 || stats.Active != 0 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one deposit and no claims", stats)
	}
	if book.Generation() != 1 {
		t.Fatalf("Generation() = %d, want 1 after the first write", book.Generation())
	}
}

func TestConfigureShrinksClaimHeadroom(t *testing.T) {
	book := newVaultBook(t)
	tight := impl.VaultBookConfig{MaxClaims: 2, MaxItemKinds: 8, MaxEntryScan: 16}
	if err := book.Configure(tight); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	if got := book.Config(); got != tight {
		t.Fatalf("Config() = %+v, want %+v", got, tight)
	}
	depositStock(t, book, "alice", "ore", 30)
	registerClaim(t, book, "claim-1", "alice", "ore", 10)
	registerClaim(t, book, "claim-2", "alice", "ore", 10)
	if _, err := book.ClaimReservation(impl.VaultClaimRequest{ID: "claim-3", Member: "alice", Item: "ore", Quantity: 5}); !errors.Is(err, impl.ErrClaimLimit) {
		t.Fatalf("ClaimReservation past the configured headroom = %v, want ErrClaimLimit", err)
	}
	stats := book.Stats()
	if stats.Active != 2 || stats.Rejected != 1 || stats.ReservedTotal != 20 {
		t.Fatalf("Stats() = %+v, want two active claims and one rejection", stats)
	}
}

func TestConfigureWidensItemKindCapacity(t *testing.T) {
	cfg := testVaultBookConfig()
	cfg.MaxItemKinds = 2
	book := impl.NewGuildVaultBook(cfg)
	depositStock(t, book, "alice", "ore", 10)
	depositStock(t, book, "alice", "herb", 10)
	if _, err := book.PlaceDeposit("alice", "gem", 1); !errors.Is(err, impl.ErrItemKindLimit) {
		t.Fatalf("PlaceDeposit beyond the item kind capacity = %v, want ErrItemKindLimit", err)
	}
	wider := cfg
	wider.MaxItemKinds = 4
	if err := book.Configure(wider); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	if got := book.Config(); got != wider {
		t.Fatalf("Config() = %+v, want %+v", got, wider)
	}
	view := depositStock(t, book, "alice", "gem", 3)
	if view.Stock != 3 || view.Available != 3 {
		t.Fatalf("VaultStock(gem) = %+v, want three available", view)
	}
	stats := book.Stats()
	if stats.VaultTotal != 23 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want 23 deposited and one rejection", stats)
	}
}

func TestDepositCreditsGuildVault(t *testing.T) {
	book := newVaultBook(t)
	first := depositStock(t, book, "alice", "ore", 40)
	if first.Stock != 40 || first.Available != 40 {
		t.Fatalf("VaultStock(ore) = %+v, want 40 available", first)
	}
	second := depositStock(t, book, "bob", "ore", 15)
	if second.Stock != 55 || second.Reserved != 0 || second.Available != 55 || second.Claims != 0 {
		t.Fatalf("VaultStock(ore) = %+v, want 55 unreserved", second)
	}
	if locker := book.Locker("alice", "ore"); locker.Stored != 0 {
		t.Fatalf("Locker(alice, ore) = %+v, want nothing delivered by a deposit", locker)
	}
	stats := book.Stats()
	if stats.Deposited != 55 || stats.VaultTotal != 55 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want 55 deposited", stats)
	}
	if book.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2 after two deposits", book.Generation())
	}
}

func TestClaimSetsAsideStockWithoutMovingIt(t *testing.T) {
	book := newVaultBook(t)
	depositStock(t, book, "alice", "ore", 100)
	claim := registerClaim(t, book, "claim-1", "alice", "ore", 30)
	if claim.ID != "claim-1" || claim.Member != "alice" || claim.Item != "ore" {
		t.Fatalf("claim identity = %+v, want claim-1/alice/ore", claim)
	}
	if claim.Quantity != 30 || claim.Remaining != 30 || claim.Revision != 2 {
		t.Fatalf("claim = %+v, want 30 of 30 at revision 2", claim)
	}
	view := book.VaultStock("ore")
	if view.Stock != 100 || view.Reserved != 30 || view.Available != 70 || view.Claims != 1 {
		t.Fatalf("VaultStock(ore) = %+v, want 30 reserved out of 100", view)
	}
	if locker := book.Locker("alice", "ore"); locker.Stored != 0 {
		t.Fatalf("Locker(alice, ore) = %+v, want stock not moved by a claim", locker)
	}
	stats := book.Stats()
	if stats.Reserved != 30 || stats.Active != 1 || stats.ReservedTotal != 30 || stats.VaultTotal != 100 {
		t.Fatalf("Stats() = %+v, want one active claim of 30", stats)
	}
	if _, ok := book.Lookup("claim-1"); !ok {
		t.Fatal("Lookup did not find the registered claim")
	}
	if _, ok := book.Lookup("claim-2"); ok {
		t.Fatal("Lookup reported a claim that was never registered")
	}
	if book.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2 after deposit and claim", book.Generation())
	}
}

func TestSettleDeliversClaimedItemsToLocker(t *testing.T) {
	book := newVaultBook(t)
	depositStock(t, book, "alice", "ore", 100)
	claim := registerClaim(t, book, "claim-1", "alice", "ore", 30)
	locker, err := book.SettleWithdrawal(claim, 20)
	if err != nil {
		t.Fatalf("SettleWithdrawal: %v", err)
	}
	if locker.Member != "alice" || locker.Item != "ore" || locker.Stored != 20 {
		t.Fatalf("Locker(alice, ore) = %+v, want 20 delivered", locker)
	}
	view := book.VaultStock("ore")
	if view.Stock != 80 || view.Reserved != 10 || view.Available != 70 || view.Claims != 1 {
		t.Fatalf("VaultStock(ore) = %+v, want 10 still claimed", view)
	}
	stored, ok := book.Lookup("claim-1")
	if !ok || stored.Remaining != 10 {
		t.Fatalf("Lookup(claim-1) = %+v/%v, want 10 remaining", stored, ok)
	}
	stats := book.Stats()
	if stats.Withdrawn != 20 || stats.ReservedTotal != 10 || stats.VaultTotal != 80 || stats.Active != 1 {
		t.Fatalf("Stats() = %+v, want 20 delivered of a 30 item claim", stats)
	}
	locker, err = book.SettleWithdrawal(stored, 10)
	if err != nil {
		t.Fatalf("SettleWithdrawal: %v", err)
	}
	if locker.Stored != 30 {
		t.Fatalf("Locker(alice, ore) = %+v, want all 30 delivered", locker)
	}
	view = book.VaultStock("ore")
	if view.Stock != 70 || view.Reserved != 0 || view.Available != 70 || view.Claims != 0 {
		t.Fatalf("VaultStock(ore) = %+v, want the claim fully settled", view)
	}
	if _, ok := book.Lookup("claim-1"); ok {
		t.Fatal("a fully settled claim is still visible")
	}
	stats = book.Stats()
	if stats.Withdrawn != 30 || stats.Active != 0 || stats.ReservedTotal != 0 || stats.VaultTotal != 70 {
		t.Fatalf("Stats() = %+v, want 30 delivered and no active claim", stats)
	}
	if book.Generation() != 4 {
		t.Fatalf("Generation() = %d, want 4 after two settlements", book.Generation())
	}
}

func TestCancelReturnsClaimedStock(t *testing.T) {
	book := newVaultBook(t)
	depositStock(t, book, "alice", "ore", 50)
	claim := registerClaim(t, book, "claim-1", "alice", "ore", 20)
	if err := book.ReleaseClaim(claim); err != nil {
		t.Fatalf("ReleaseClaim: %v", err)
	}
	view := book.VaultStock("ore")
	if view.Stock != 50 || view.Reserved != 0 || view.Available != 50 || view.Claims != 0 {
		t.Fatalf("VaultStock(ore) = %+v, want the claim released", view)
	}
	if _, ok := book.Lookup("claim-1"); ok {
		t.Fatal("a released claim is still visible")
	}
	if err := book.ReleaseClaim(claim); !errors.Is(err, impl.ErrClaimMissing) {
		t.Fatalf("repeated ReleaseClaim = %v, want ErrClaimMissing", err)
	}
	stats := book.Stats()
	if stats.Cancelled != 20 || stats.Active != 0 || stats.ReservedTotal != 0 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want 20 released and one rejection", stats)
	}
	if book.Generation() != 3 {
		t.Fatalf("Generation() = %d, want 3 after deposit, claim and release", book.Generation())
	}
}

func TestClaimRejectsEmptyIdentifiersAndZeroQuantity(t *testing.T) {
	book := newVaultBook(t)
	depositStock(t, book, "alice", "ore", 20)
	cases := []impl.VaultClaimRequest{
		{ID: "", Member: "alice", Item: "ore", Quantity: 1},
		{ID: "claim-1", Member: "", Item: "ore", Quantity: 1},
		{ID: "claim-2", Member: "alice", Item: "", Quantity: 1},
		{ID: "claim-3", Member: "alice", Item: "ore", Quantity: 0},
		{ID: "claim-4", Member: "alice", Item: "ore", Quantity: -5},
	}
	for _, req := range cases {
		if _, err := book.ClaimReservation(req); !errors.Is(err, impl.ErrInvalidClaim) {
			t.Fatalf("ClaimReservation(%+v) = %v, want ErrInvalidClaim", req, err)
		}
	}
	view := book.VaultStock("ore")
	if view.Stock != 20 || view.Reserved != 0 || view.Available != 20 || view.Claims != 0 {
		t.Fatalf("VaultStock(ore) = %+v, want the rejected claims to leave no trace", view)
	}
	stats := book.Stats()
	if stats.Rejected != 5 || stats.Active != 0 {
		t.Fatalf("Stats() = %+v, want five rejections", stats)
	}
}

func TestClaimRejectsShortfallAndUnknownItem(t *testing.T) {
	book := newVaultBook(t)
	if _, err := book.ClaimReservation(impl.VaultClaimRequest{ID: "claim-1", Member: "alice", Item: "ore", Quantity: 1}); !errors.Is(err, impl.ErrStockShortfall) {
		t.Fatalf("ClaimReservation for an unknown item = %v, want ErrStockShortfall", err)
	}
	depositStock(t, book, "alice", "ore", 10)
	if _, err := book.ClaimReservation(impl.VaultClaimRequest{ID: "claim-2", Member: "alice", Item: "ore", Quantity: 11}); !errors.Is(err, impl.ErrStockShortfall) {
		t.Fatalf("ClaimReservation above the stock = %v, want ErrStockShortfall", err)
	}
	registerClaim(t, book, "claim-3", "alice", "ore", 10)
	if _, err := book.ClaimReservation(impl.VaultClaimRequest{ID: "claim-4", Member: "alice", Item: "ore", Quantity: 1}); !errors.Is(err, impl.ErrStockShortfall) {
		t.Fatalf("ClaimReservation on fully claimed stock = %v, want ErrStockShortfall", err)
	}
	view := book.VaultStock("ore")
	if view.Stock != 10 || view.Reserved != 10 || view.Available != 0 || view.Claims != 1 {
		t.Fatalf("VaultStock(ore) = %+v, want the full stock claimed once", view)
	}
	stats := book.Stats()
	if stats.Rejected != 3 || stats.Active != 1 || stats.ReservedTotal != 10 {
		t.Fatalf("Stats() = %+v, want three rejections and one claim", stats)
	}
}

func TestSettleRejectsQuantityAboveRemaining(t *testing.T) {
	book := newVaultBook(t)
	depositStock(t, book, "alice", "ore", 10)
	claim := registerClaim(t, book, "claim-1", "alice", "ore", 10)
	if _, err := book.SettleWithdrawal(claim, 11); !errors.Is(err, impl.ErrClaimExceeded) {
		t.Fatalf("SettleWithdrawal above the claim = %v, want ErrClaimExceeded", err)
	}
	stored, ok := book.Lookup("claim-1")
	if !ok || stored.Remaining != 10 {
		t.Fatalf("Lookup(claim-1) = %+v/%v, want the rejected settlement to leave 10", stored, ok)
	}
	if _, err := book.SettleWithdrawal(stored, 0); !errors.Is(err, impl.ErrInvalidClaim) {
		t.Fatalf("SettleWithdrawal of zero = %v, want ErrInvalidClaim", err)
	}
	if _, err := book.SettleWithdrawal(impl.VaultClaim{ID: "claim-x", Member: "alice", Item: "ore"}, 1); !errors.Is(err, impl.ErrClaimMissing) {
		t.Fatalf("SettleWithdrawal for an unknown claim = %v, want ErrClaimMissing", err)
	}
	locker, err := book.SettleWithdrawal(stored, 10)
	if err != nil {
		t.Fatalf("SettleWithdrawal: %v", err)
	}
	if locker.Stored != 10 {
		t.Fatalf("Locker(alice, ore) = %+v, want 10 delivered", locker)
	}
	if _, err := book.SettleWithdrawal(stored, 10); !errors.Is(err, impl.ErrClaimMissing) {
		t.Fatalf("repeated SettleWithdrawal = %v, want ErrClaimMissing", err)
	}
	stats := book.Stats()
	if stats.Withdrawn != 10 || stats.Active != 0 || stats.Rejected != 4 {
		t.Fatalf("Stats() = %+v, want 10 delivered and four rejections", stats)
	}
}

func TestClaimScanStaysWithinConfiguredBudget(t *testing.T) {
	cfg := testVaultBookConfig()
	cfg.MaxClaims = 64
	cfg.MaxEntryScan = 32
	book := impl.NewGuildVaultBook(cfg)
	depositStock(t, book, "alice", "ore", 100)
	for i := 0; i < 40; i++ {
		id := fmt.Sprintf("claim-%02d", i)
		registerClaim(t, book, id, "alice", "ore", 1)
		if scan := book.Stats().Scanned; scan > cfg.MaxEntryScan {
			t.Fatalf("claim %d examined %d entries, want at most %d", i, scan, cfg.MaxEntryScan)
		}
	}
	last, ok := book.Lookup("claim-39")
	if !ok {
		t.Fatal("Lookup did not find the last registered claim")
	}
	locker, err := book.SettleWithdrawal(last, 1)
	if err != nil {
		t.Fatalf("SettleWithdrawal: %v", err)
	}
	if locker.Stored != 1 {
		t.Fatalf("Locker(alice, ore) = %+v, want one delivered", locker)
	}
	if scan := book.Stats().Scanned; scan < 1 || scan > cfg.MaxEntryScan {
		t.Fatalf("settlement examined %d entries, want between 1 and %d", scan, cfg.MaxEntryScan)
	}
	view := book.VaultStock("ore")
	if view.Stock != 99 || view.Reserved != 39 || view.Available != 60 || view.Claims != 39 {
		t.Fatalf("VaultStock(ore) = %+v, want 39 claims left after one delivery", view)
	}
}

func TestClaimTableStopsAtConfiguredCapacity(t *testing.T) {
	cfg := testVaultBookConfig()
	cfg.MaxClaims = 3
	book := impl.NewGuildVaultBook(cfg)
	depositStock(t, book, "alice", "ore", 100)
	registerClaim(t, book, "claim-1", "alice", "ore", 10)
	second := registerClaim(t, book, "claim-2", "alice", "ore", 10)
	registerClaim(t, book, "claim-3", "alice", "ore", 10)
	if _, err := book.ClaimReservation(impl.VaultClaimRequest{ID: "claim-4", Member: "alice", Item: "ore", Quantity: 10}); !errors.Is(err, impl.ErrClaimLimit) {
		t.Fatalf("ClaimReservation past the configured capacity = %v, want ErrClaimLimit", err)
	}
	stats := book.Stats()
	if stats.Active != 3 || stats.Rejected != 1 || stats.ReservedTotal != 30 {
		t.Fatalf("Stats() = %+v, want three active claims and one rejection", stats)
	}
	if err := book.ReleaseClaim(second); err != nil {
		t.Fatalf("ReleaseClaim: %v", err)
	}
	if view := book.VaultStock("ore"); view.Available != 80 || view.Claims != 2 {
		t.Fatalf("VaultStock(ore) = %+v, want 20 claimed after the release", view)
	}
	registerClaim(t, book, "claim-4", "alice", "ore", 25)
	view := book.VaultStock("ore")
	if view.Stock != 100 || view.Reserved != 45 || view.Available != 55 || view.Claims != 3 {
		t.Fatalf("VaultStock(ore) = %+v, want the freed slot reused", view)
	}
	stats = book.Stats()
	if stats.Active != 3 || stats.ReservedTotal != 45 {
		t.Fatalf("Stats() = %+v, want three active claims worth 45", stats)
	}
}

func TestCheckpointKeepsClaimWithdrawable(t *testing.T) {
	book := newVaultBook(t)
	depositStock(t, book, "alice", "ore", 100)
	registerClaim(t, book, "claim-1", "alice", "ore", 40)
	data, err := book.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := impl.NewGuildVaultBook(impl.VaultBookConfig{MaxClaims: 8, MaxItemKinds: 8, MaxEntryScan: 16})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	view := fresh.VaultStock("ore")
	if view.Stock != 100 || view.Reserved != 40 || view.Available != 60 || view.Claims != 1 {
		t.Fatalf("VaultStock(ore) after restore = %+v, want the checkpointed claim", view)
	}
	stored, ok := fresh.Lookup("claim-1")
	if !ok || stored.Member != "alice" || stored.Quantity != 40 || stored.Remaining != 40 {
		t.Fatalf("Lookup(claim-1) after restore = %+v/%v, want the checkpointed claim", stored, ok)
	}
	if locker := fresh.Locker("alice", "ore"); locker.Stored != 0 {
		t.Fatalf("Locker(alice, ore) after restore = %+v, want nothing delivered yet", locker)
	}
	locker, err := fresh.SettleWithdrawal(stored, 15)
	if err != nil {
		t.Fatalf("SettleWithdrawal after restore: %v", err)
	}
	if locker.Stored != 15 {
		t.Fatalf("Locker(alice, ore) after restore = %+v, want 15 delivered", locker)
	}
	view = fresh.VaultStock("ore")
	if view.Stock != 85 || view.Reserved != 25 || view.Available != 60 || view.Claims != 1 {
		t.Fatalf("VaultStock(ore) after restore and delivery = %+v, want 25 still claimed", view)
	}
	stats := fresh.Stats()
	if stats.Withdrawn != 15 || stats.Active != 1 || stats.VaultTotal != 85 || stats.ReservedTotal != 25 {
		t.Fatalf("Stats() after restore and delivery = %+v, want one open claim", stats)
	}
}

func TestCheckpointRejectsUnreadablePayload(t *testing.T) {
	book := newVaultBook(t)
	depositStock(t, book, "alice", "ore", 100)
	registerClaim(t, book, "claim-1", "alice", "ore", 40)
	good, err := book.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(good) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(good))
	}
	payloads := [][]byte{
		nil,
		[]byte("not-a-snapshot"),
		good[:len(good)/2],
		good[:len(good)-1],
	}
	for i, payload := range payloads {
		if err := book.Restore(payload); !errors.Is(err, impl.ErrBadLedgerSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrBadLedgerSnapshot", i, len(payload), err)
		}
		view := book.VaultStock("ore")
		if view.Stock != 100 || view.Reserved != 40 || view.Available != 60 {
			t.Fatalf("VaultStock(ore) after rejected payload %d = %+v, want the live claim unchanged", i, view)
		}
	}
	stored, ok := book.Lookup("claim-1")
	if !ok {
		t.Fatal("a rejected payload removed the live claim")
	}
	if _, err := book.SettleWithdrawal(stored, 10); err != nil {
		t.Fatalf("SettleWithdrawal after rejected payloads: %v", err)
	}
	if view := book.VaultStock("ore"); view.Stock != 90 || view.Reserved != 30 {
		t.Fatalf("VaultStock(ore) = %+v, want the live book still usable", view)
	}
}

func TestParallelDepositsForSeparateItems(t *testing.T) {
	cfg := testVaultBookConfig()
	cfg.MaxItemKinds = 8
	book := impl.NewGuildVaultBook(cfg)
	items := []string{"ore", "herb", "gem", "cloth", "dust", "shard"}
	var wg sync.WaitGroup
	failures := make(chan error, len(items))
	for i, item := range items {
		wg.Add(1)
		go func(index int, name string) {
			defer wg.Done()
			if _, err := book.PlaceDeposit(fmt.Sprintf("member-%d", index), name, 10); err != nil {
				failures <- err
			}
		}(i, item)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("PlaceDeposit: %v", err)
	}
	for _, item := range items {
		view := book.VaultStock(item)
		if view.Stock != 10 || view.Reserved != 0 || view.Available != 10 || view.Claims != 0 {
			t.Fatalf("VaultStock(%s) = %+v, want ten available", item, view)
		}
	}
	stats := book.Stats()
	if stats.Deposited != 60 || stats.VaultTotal != 60 || stats.Rejected != 0 || stats.Active != 0 {
		t.Fatalf("Stats() = %+v, want six deposits and no claims", stats)
	}
}
