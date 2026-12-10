package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-auction-watchlist"
)

func testWatchConfig() impl.WatchConfig {
	return impl.WatchConfig{
		MaxAuctions: 4,
		MaxWatches:  8,
		MaxScan:     64,
	}
}

func newWatchlist(t *testing.T) *impl.Watchlist {
	t.Helper()
	return impl.NewWatchlist(testWatchConfig())
}

func registerAuction(t *testing.T, watchlist *impl.Watchlist, id, seller string, reserve, closesAt int64) {
	t.Helper()
	if err := watchlist.RegisterAuction(impl.AuctionSpec{ID: id, Seller: seller, Reserve: reserve, ClosesAt: closesAt}); err != nil {
		t.Fatalf("RegisterAuction(%s, %s, %d, %d): %v", id, seller, reserve, closesAt, err)
	}
}

func watchAuction(t *testing.T, watchlist *impl.Watchlist, player, auction string, threshold, at int64) impl.WatchView {
	t.Helper()
	view, err := watchlist.Watch(player, auction, threshold, at)
	if err != nil {
		t.Fatalf("Watch(%s, %s, %d, %d): %v", player, auction, threshold, at, err)
	}
	return view
}

func recordBid(t *testing.T, watchlist *impl.Watchlist, auction, bidder string, amount, at int64) impl.BidReport {
	t.Helper()
	report, err := watchlist.RecordBid(auction, bidder, amount, at)
	if err != nil {
		t.Fatalf("RecordBid(%s, %s, %d, %d): %v", auction, bidder, amount, at, err)
	}
	return report
}

func TestNewWatchlistAdvertisesEmptyState(t *testing.T) {
	watchlist := newWatchlist(t)
	if got := watchlist.Config(); got != testWatchConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testWatchConfig())
	}
	if got := watchlist.Auctions(); len(got) != 0 {
		t.Fatalf("Auctions() = %v, want none", got)
	}
	if view, ok := watchlist.AuctionInfo("a1"); ok || view.ID != "" {
		t.Fatalf("AuctionInfo(a1) = %+v/%v, want an unknown auction", view, ok)
	}
	if view, ok := watchlist.WatchState("alice", "a1"); ok || view.Player != "" {
		t.Fatalf("WatchState(alice, a1) = %+v/%v, want no watch", view, ok)
	}
	if got := watchlist.WatchesOf("alice"); len(got) != 0 {
		t.Fatalf("WatchesOf(alice) = %v, want none", got)
	}
	if got := watchlist.Watchers("a1"); len(got) != 0 {
		t.Fatalf("Watchers(a1) = %v, want none", got)
	}
	if got := watchlist.WatcherCount("a1"); got != 0 {
		t.Fatalf("WatcherCount(a1) = %d, want 0", got)
	}
	if got := watchlist.ReminderDigest("a1", 5); len(got) != 0 {
		t.Fatalf("ReminderDigest(a1, 5) = %v, want none", got)
	}
	if got := watchlist.ReminderCount("a1"); got != 0 {
		t.Fatalf("ReminderCount(a1) = %d, want 0", got)
	}
	if high, bidder, ok := watchlist.HighBid("a1"); ok || high != 0 || bidder != "" {
		t.Fatalf("HighBid(a1) = %d/%q/%v, want no bid", high, bidder, ok)
	}
	if got := watchlist.BidCount("a1"); got != 0 {
		t.Fatalf("BidCount(a1) = %d, want 0", got)
	}
	if got := watchlist.LastBid(); got != (impl.BidReport{}) {
		t.Fatalf("LastBid() = %+v, want zero", got)
	}
	if got := watchlist.LastCompaction(); got != (impl.CompactionReport{}) {
		t.Fatalf("LastCompaction() = %+v, want zero", got)
	}
	if got := watchlist.Summary(); got != (impl.WatchSummary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := watchlist.Stats(); got != (impl.WatchStats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := watchlist.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	registerAuction(t, watchlist, "a1", "seller", 0, 500)
	if got := watchlist.Auctions(); len(got) != 1 || got[0] != "a1" {
		t.Fatalf("Auctions() = %v, want exactly a1", got)
	}
	if view, ok := watchlist.AuctionInfo("a1"); !ok || view != (impl.AuctionView{ID: "a1", Seller: "seller", Reserve: 0, High: 0, HighBidder: "", Closed: false, Watchers: 0, Reminders: 0, Revision: 1}) {
		t.Fatalf("AuctionInfo(a1) = %+v/%v, want an open auction at revision 1", view, ok)
	}
	watchAuction(t, watchlist, "alice", "a1", 100, 50)
	if got := watchlist.WatcherCount("a1"); got != 1 {
		t.Fatalf("WatcherCount(a1) = %d, want 1", got)
	}
	if got := watchlist.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
}

func TestReconfigureTightensWatchCapacity(t *testing.T) {
	cfg := testWatchConfig()
	cfg.MaxAuctions = 1
	cfg.MaxWatches = 1
	watchlist := impl.NewWatchlist(cfg)
	registerAuction(t, watchlist, "a1", "seller", 0, 500)
	watchAuction(t, watchlist, "alice", "a1", 100, 50)
	if _, err := watchlist.Watch("bob", "a1", 100, 50); !errors.Is(err, impl.ErrWatchLimit) {
		t.Fatalf("Watch past the watch capacity = %v, want ErrWatchLimit", err)
	}
	if err := watchlist.RegisterAuction(impl.AuctionSpec{ID: "a2", Seller: "seller", Reserve: 0, ClosesAt: 500}); !errors.Is(err, impl.ErrAuctionLimit) {
		t.Fatalf("RegisterAuction past the auction capacity = %v, want ErrAuctionLimit", err)
	}
	if err := watchlist.Reconfigure(testWatchConfig()); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	if got := watchlist.Config(); got != testWatchConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testWatchConfig())
	}
	watchAuction(t, watchlist, "bob", "a1", 100, 50)
	registerAuction(t, watchlist, "a2", "seller", 0, 500)
	if got := watchlist.WatcherCount("a1"); got != 2 {
		t.Fatalf("WatcherCount(a1) = %d, want 2 after widening", got)
	}
	if got := len(watchlist.Auctions()); got != 2 {
		t.Fatalf("Auctions() has %d auctions, want 2 after widening", got)
	}
	stats := watchlist.Stats()
	if stats.Watched != 2 || stats.Rejected != 2 || stats.Watches != 2 {
		t.Fatalf("Stats() = %+v, want two watches and two rejections", stats)
	}
	if got := watchlist.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
}

func TestRegisterAuctionRejectsDegenerateSpecs(t *testing.T) {
	cfg := testWatchConfig()
	cfg.MaxAuctions = 1
	watchlist := impl.NewWatchlist(cfg)
	specs := []impl.AuctionSpec{
		{ID: "", Seller: "seller", Reserve: 0, ClosesAt: 500},
		{ID: "a1", Seller: "", Reserve: 0, ClosesAt: 500},
		{ID: "a2", Seller: "seller", Reserve: -1, ClosesAt: 500},
		{ID: "a3", Seller: "seller", Reserve: 0, ClosesAt: 0},
		{ID: "a4", Seller: "seller", Reserve: 0, ClosesAt: -5},
	}
	for _, spec := range specs {
		if err := watchlist.RegisterAuction(spec); !errors.Is(err, impl.ErrWatchArgument) {
			t.Fatalf("RegisterAuction(%+v) = %v, want ErrWatchArgument", spec, err)
		}
	}
	registerAuction(t, watchlist, "a1", "seller", 0, 500)
	if err := watchlist.RegisterAuction(impl.AuctionSpec{ID: "a1", Seller: "seller", Reserve: 0, ClosesAt: 500}); !errors.Is(err, impl.ErrDuplicateAuction) {
		t.Fatalf("repeated RegisterAuction = %v, want ErrDuplicateAuction", err)
	}
	if err := watchlist.RegisterAuction(impl.AuctionSpec{ID: "a2", Seller: "seller", Reserve: 0, ClosesAt: 500}); !errors.Is(err, impl.ErrAuctionLimit) {
		t.Fatalf("RegisterAuction past the auction table = %v, want ErrAuctionLimit", err)
	}
	if got := len(watchlist.Auctions()); got != 1 {
		t.Fatalf("Auctions() has %d auctions, want only a1", got)
	}
	if got := watchlist.Stats().Rejected; got != 7 {
		t.Fatalf("Stats().Rejected = %d, want 7", got)
	}
	if got := watchlist.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want rejected registrations to leave the revision at 1", got)
	}
}

func TestWatchAddsWatcher(t *testing.T) {
	watchlist := newWatchlist(t)
	registerAuction(t, watchlist, "a1", "seller", 0, 500)
	alice := watchAuction(t, watchlist, "alice", "a1", 100, 50)
	if alice != (impl.WatchView{Player: "alice", Auction: "a1", Threshold: 100, WatchingAt: 50, Revision: 2}) {
		t.Fatalf("Watch(alice) = %+v, want the first watch at revision 2", alice)
	}
	if view, ok := watchlist.WatchState("alice", "a1"); !ok || view != alice {
		t.Fatalf("WatchState(alice, a1) = %+v/%v, want the first watch", view, ok)
	}
	if rows := watchlist.WatchesOf("alice"); len(rows) != 1 || rows[0] != alice {
		t.Fatalf("WatchesOf(alice) = %v, want the first watch", rows)
	}
	if rows := watchlist.Watchers("a1"); len(rows) != 1 || rows[0] != alice {
		t.Fatalf("Watchers(a1) = %v, want the first watch", rows)
	}
	if got := watchlist.WatcherCount("a1"); got != 1 {
		t.Fatalf("WatcherCount(a1) = %d, want 1", got)
	}
	watchAuction(t, watchlist, "bob", "a1", 50, 55)
	rows := watchlist.Watchers("a1")
	if len(rows) != 2 || rows[0].Player != "bob" || rows[1].Player != "alice" {
		t.Fatalf("Watchers(a1) = %v, want bob then alice", rows)
	}
	if got := watchlist.Summary(); got != (impl.WatchSummary{Auctions: 1, Watches: 2, Reminders: 0, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want one auction with two watches", got)
	}
	stats := watchlist.Stats()
	if stats.Watched != 2 || stats.Watches != 2 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want two watches", stats)
	}
	if got := watchlist.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
}

func TestWatchRejectsDuplicateAndClosed(t *testing.T) {
	watchlist := newWatchlist(t)
	registerAuction(t, watchlist, "a1", "seller", 0, 100)
	watchAuction(t, watchlist, "alice", "a1", 100, 10)
	if _, err := watchlist.Watch("alice", "a1", 200, 10); !errors.Is(err, impl.ErrDuplicateWatch) {
		t.Fatalf("repeated Watch = %v, want ErrDuplicateWatch", err)
	}
	if _, err := watchlist.Watch("", "a1", 100, 10); !errors.Is(err, impl.ErrWatchArgument) {
		t.Fatalf("Watch with an empty player = %v, want ErrWatchArgument", err)
	}
	if _, err := watchlist.Watch("bob", "", 100, 10); !errors.Is(err, impl.ErrWatchArgument) {
		t.Fatalf("Watch on an empty auction = %v, want ErrWatchArgument", err)
	}
	if _, err := watchlist.Watch("bob", "a1", -1, 10); !errors.Is(err, impl.ErrWatchArgument) {
		t.Fatalf("Watch with a negative threshold = %v, want ErrWatchArgument", err)
	}
	if _, err := watchlist.Watch("bob", "ghost", 100, 10); !errors.Is(err, impl.ErrUnknownAuction) {
		t.Fatalf("Watch on an unknown auction = %v, want ErrUnknownAuction", err)
	}
	if _, err := watchlist.CloseAuction("a1", 100); err != nil {
		t.Fatalf("CloseAuction(a1, 100): %v", err)
	}
	if _, err := watchlist.Watch("bob", "a1", 100, 20); !errors.Is(err, impl.ErrAuctionClosed) {
		t.Fatalf("Watch on a closed auction = %v, want ErrAuctionClosed", err)
	}
	if got := watchlist.WatcherCount("a1"); got != 1 {
		t.Fatalf("WatcherCount(a1) = %d, want 1", got)
	}
	if got := watchlist.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if got := watchlist.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
}

func TestRetuneReordersIndex(t *testing.T) {
	watchlist := newWatchlist(t)
	registerAuction(t, watchlist, "a1", "seller", 0, 500)
	watchAuction(t, watchlist, "alice", "a1", 100, 50)
	watchAuction(t, watchlist, "bob", "a1", 50, 55)
	rows := watchlist.Watchers("a1")
	if len(rows) != 2 || rows[0].Player != "bob" || rows[1].Player != "alice" {
		t.Fatalf("Watchers(a1) = %v, want bob then alice", rows)
	}
	retuned, err := watchlist.Retune("alice", "a1", 10)
	if err != nil {
		t.Fatalf("Retune(alice, a1, 10): %v", err)
	}
	if retuned != (impl.WatchView{Player: "alice", Auction: "a1", Threshold: 10, WatchingAt: 50, Revision: 4}) {
		t.Fatalf("Retune(alice, a1, 10) = %+v, want threshold 10 at revision 4", retuned)
	}
	rows = watchlist.Watchers("a1")
	if len(rows) != 2 || rows[0].Player != "alice" || rows[1].Player != "bob" {
		t.Fatalf("Watchers(a1) = %v, want alice then bob after retuning", rows)
	}
	again, err := watchlist.Retune("alice", "a1", 10)
	if err != nil {
		t.Fatalf("repeated Retune: %v", err)
	}
	if again != retuned {
		t.Fatalf("repeated Retune = %+v, want the same watch", again)
	}
	if _, err := watchlist.Retune("ghost", "a1", 10); !errors.Is(err, impl.ErrNoWatch) {
		t.Fatalf("Retune without a watch = %v, want ErrNoWatch", err)
	}
	if _, err := watchlist.Retune("alice", "a1", -1); !errors.Is(err, impl.ErrWatchArgument) {
		t.Fatalf("Retune with a negative threshold = %v, want ErrWatchArgument", err)
	}
	stats := watchlist.Stats()
	if stats.Retuned != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want one retune and two rejections", stats)
	}
	if got := watchlist.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want the repeated retune to leave the revision at 4", got)
	}
}

func TestRecordBidUpdatesHighAndQueuesReminders(t *testing.T) {
	watchlist := newWatchlist(t)
	registerAuction(t, watchlist, "a1", "seller", 0, 500)
	watchAuction(t, watchlist, "alice", "a1", 100, 10)
	watchAuction(t, watchlist, "bob", "a1", 150, 11)
	watchAuction(t, watchlist, "carol", "a1", 50, 12)
	report := recordBid(t, watchlist, "a1", "dave", 120, 20)
	if report.Auction != "a1" || report.Bidder != "dave" || report.Amount != 120 || report.High != 120 || report.Queued != 2 || report.Revision != 5 {
		t.Fatalf("RecordBid(a1, dave, 120, 20) = %+v, want two reminders at revision 5", report)
	}
	if report.Scanned < 1 || report.Scanned > testWatchConfig().MaxScan {
		t.Fatalf("RecordBid scanned %d watches, want between 1 and %d", report.Scanned, testWatchConfig().MaxScan)
	}
	if view, ok := watchlist.AuctionInfo("a1"); !ok || view.High != 120 || view.HighBidder != "dave" || view.Watchers != 3 || view.Reminders != 2 || view.Revision != 5 {
		t.Fatalf("AuctionInfo(a1) = %+v/%v, want a high of 120 with two reminders", view, ok)
	}
	if got := watchlist.ReminderCount("a1"); got != 2 {
		t.Fatalf("ReminderCount(a1) = %d, want 2", got)
	}
	digest := watchlist.ReminderDigest("a1", 5)
	if len(digest) != 2 {
		t.Fatalf("ReminderDigest(a1, 5) has %d reminders, want 2", len(digest))
	}
	if digest[0] != (impl.ReminderView{Seq: 1, Auction: "a1", Player: "carol", Amount: 120, Threshold: 50, QueuedAt: 20}) {
		t.Fatalf("ReminderDigest(a1, 5)[0] = %+v, want carol's reminder", digest[0])
	}
	if digest[1] != (impl.ReminderView{Seq: 2, Auction: "a1", Player: "alice", Amount: 120, Threshold: 100, QueuedAt: 20}) {
		t.Fatalf("ReminderDigest(a1, 5)[1] = %+v, want alice's reminder", digest[1])
	}
	if got := watchlist.LastBid(); got != report {
		t.Fatalf("LastBid() = %+v, want the reported bid", got)
	}
	if got := watchlist.BidCount("a1"); got != 1 {
		t.Fatalf("BidCount(a1) = %d, want 1", got)
	}
	stats := watchlist.Stats()
	if stats.Bids != 1 || stats.Queued != 2 {
		t.Fatalf("Stats() = %+v, want one bid and two reminders", stats)
	}
	if got := watchlist.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
}

func TestRecordBidRejectsLowBids(t *testing.T) {
	watchlist := newWatchlist(t)
	registerAuction(t, watchlist, "a1", "seller", 0, 500)
	watchAuction(t, watchlist, "alice", "a1", 100, 10)
	recordBid(t, watchlist, "a1", "dave", 100, 20)
	if _, err := watchlist.RecordBid("a1", "erin", 100, 21); !errors.Is(err, impl.ErrBidLow) {
		t.Fatalf("RecordBid matching the high = %v, want ErrBidLow", err)
	}
	if _, err := watchlist.RecordBid("a1", "erin", 50, 22); !errors.Is(err, impl.ErrBidLow) {
		t.Fatalf("RecordBid below the high = %v, want ErrBidLow", err)
	}
	if _, err := watchlist.RecordBid("a1", "", 200, 23); !errors.Is(err, impl.ErrWatchArgument) {
		t.Fatalf("RecordBid with an empty bidder = %v, want ErrWatchArgument", err)
	}
	if _, err := watchlist.RecordBid("a1", "erin", 0, 24); !errors.Is(err, impl.ErrWatchArgument) {
		t.Fatalf("RecordBid with a zero amount = %v, want ErrWatchArgument", err)
	}
	if _, err := watchlist.RecordBid("ghost", "erin", 200, 25); !errors.Is(err, impl.ErrUnknownAuction) {
		t.Fatalf("RecordBid on an unknown auction = %v, want ErrUnknownAuction", err)
	}
	if high, bidder, ok := watchlist.HighBid("a1"); !ok || high != 100 || bidder != "dave" {
		t.Fatalf("HighBid(a1) = %d/%q/%v, want dave at 100", high, bidder, ok)
	}
	if got := watchlist.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if got := watchlist.BidCount("a1"); got != 1 {
		t.Fatalf("BidCount(a1) = %d, want 1", got)
	}
	if got := watchlist.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want rejected bids to leave the revision at 3", got)
	}
}

func TestTakeRemindersConsumesQueue(t *testing.T) {
	watchlist := newWatchlist(t)
	registerAuction(t, watchlist, "a1", "seller", 0, 500)
	watchAuction(t, watchlist, "alice", "a1", 0, 10)
	watchAuction(t, watchlist, "bob", "a1", 0, 11)
	recordBid(t, watchlist, "a1", "dave", 10, 20)
	digest := watchlist.ReminderDigest("a1", 1)
	if len(digest) != 1 || digest[0].Player != "alice" {
		t.Fatalf("ReminderDigest(a1, 1) = %v, want only alice", digest)
	}
	if got := watchlist.ReminderCount("a1"); got != 2 {
		t.Fatalf("ReminderCount(a1) = %d, want the digest to consume nothing", got)
	}
	taken := watchlist.TakeReminders("a1", 1)
	if len(taken) != 1 || taken[0].Player != "alice" || taken[0].Seq != 1 {
		t.Fatalf("TakeReminders(a1, 1) = %v, want alice's reminder", taken)
	}
	if got := watchlist.ReminderCount("a1"); got != 1 {
		t.Fatalf("ReminderCount(a1) = %d, want 1", got)
	}
	taken = watchlist.TakeReminders("a1", 5)
	if len(taken) != 1 || taken[0].Player != "bob" || taken[0].Seq != 2 {
		t.Fatalf("TakeReminders(a1, 5) = %v, want bob's reminder", taken)
	}
	if got := watchlist.ReminderCount("a1"); got != 0 {
		t.Fatalf("ReminderCount(a1) = %d, want 0", got)
	}
	if taken := watchlist.TakeReminders("a1", 5); len(taken) != 0 {
		t.Fatalf("TakeReminders on an empty queue = %v, want none", taken)
	}
	stats := watchlist.Stats()
	if stats.Taken != 2 || stats.Queued != 2 {
		t.Fatalf("Stats() = %+v, want two queued and two taken reminders", stats)
	}
	if got := watchlist.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
}

func TestUnwatchRemovesWatcher(t *testing.T) {
	watchlist := newWatchlist(t)
	registerAuction(t, watchlist, "a1", "seller", 0, 500)
	watchAuction(t, watchlist, "alice", "a1", 0, 10)
	watchAuction(t, watchlist, "bob", "a1", 0, 11)
	recordBid(t, watchlist, "a1", "dave", 10, 20)
	view, err := watchlist.Unwatch("alice", "a1")
	if err != nil {
		t.Fatalf("Unwatch(alice, a1): %v", err)
	}
	if view != (impl.WatchView{Player: "alice", Auction: "a1", Threshold: 0, WatchingAt: 10, Revision: 5}) {
		t.Fatalf("Unwatch(alice, a1) = %+v, want the removed watch at revision 5", view)
	}
	if _, ok := watchlist.WatchState("alice", "a1"); ok {
		t.Fatal("an unwatched player still has a watch")
	}
	if got := watchlist.WatcherCount("a1"); got != 1 {
		t.Fatalf("WatcherCount(a1) = %d, want 1", got)
	}
	if got := watchlist.ReminderCount("a1"); got != 1 {
		t.Fatalf("ReminderCount(a1) = %d, want alice's reminder dropped", got)
	}
	if digest := watchlist.ReminderDigest("a1", 5); len(digest) != 1 || digest[0].Player != "bob" {
		t.Fatalf("ReminderDigest(a1, 5) = %v, want only bob", digest)
	}
	if _, err := watchlist.Unwatch("alice", "a1"); !errors.Is(err, impl.ErrNoWatch) {
		t.Fatalf("repeated Unwatch = %v, want ErrNoWatch", err)
	}
	stats := watchlist.Stats()
	if stats.Unwatched != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one unwatch and one rejection", stats)
	}
	if got := watchlist.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
}

func TestWatchersOrderedByThreshold(t *testing.T) {
	watchlist := newWatchlist(t)
	registerAuction(t, watchlist, "a1", "seller", 0, 500)
	watchAuction(t, watchlist, "alice", "a1", 100, 10)
	watchAuction(t, watchlist, "bob", "a1", 50, 11)
	watchAuction(t, watchlist, "carol", "a1", 75, 12)
	rows := watchlist.Watchers("a1")
	if len(rows) != 3 {
		t.Fatalf("Watchers(a1) has %d rows, want 3", len(rows))
	}
	want := []string{"bob", "carol", "alice"}
	for i, player := range want {
		if rows[i].Player != player {
			t.Fatalf("Watchers(a1)[%d] = %s, want %s", i, rows[i].Player, player)
		}
	}
	if got := watchlist.WatcherCount("a1"); got != 3 {
		t.Fatalf("WatcherCount(a1) = %d, want 3", got)
	}
	if rows := watchlist.WatchesOf("alice"); len(rows) != 1 || rows[0].Threshold != 100 {
		t.Fatalf("WatchesOf(alice) = %v, want one watch at threshold 100", rows)
	}
}

func TestCloseAuctionBlocksFurtherBids(t *testing.T) {
	watchlist := newWatchlist(t)
	registerAuction(t, watchlist, "a1", "seller", 0, 100)
	watchAuction(t, watchlist, "alice", "a1", 100, 10)
	if _, err := watchlist.CloseAuction("a1", 50); !errors.Is(err, impl.ErrClockBackwards) {
		t.Fatalf("CloseAuction before the scheduled close = %v, want ErrClockBackwards", err)
	}
	view, err := watchlist.CloseAuction("a1", 100)
	if err != nil {
		t.Fatalf("CloseAuction(a1, 100): %v", err)
	}
	if !view.Closed || view.Watchers != 1 || view.Revision != 3 {
		t.Fatalf("CloseAuction(a1, 100) = %+v, want a closed auction at revision 3", view)
	}
	if _, err := watchlist.CloseAuction("a1", 110); !errors.Is(err, impl.ErrAuctionClosed) {
		t.Fatalf("repeated CloseAuction = %v, want ErrAuctionClosed", err)
	}
	if _, err := watchlist.RecordBid("a1", "dave", 120, 120); !errors.Is(err, impl.ErrAuctionClosed) {
		t.Fatalf("RecordBid on a closed auction = %v, want ErrAuctionClosed", err)
	}
	if _, err := watchlist.Watch("bob", "a1", 100, 120); !errors.Is(err, impl.ErrAuctionClosed) {
		t.Fatalf("Watch on a closed auction = %v, want ErrAuctionClosed", err)
	}
	stats := watchlist.Stats()
	if stats.Closed != 1 || stats.Rejected != 4 {
		t.Fatalf("Stats() = %+v, want one close and four rejections", stats)
	}
	if got := watchlist.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
}

func TestCompactFoldsTakenReminders(t *testing.T) {
	watchlist := newWatchlist(t)
	registerAuction(t, watchlist, "a1", "seller", 0, 500)
	watchAuction(t, watchlist, "alice", "a1", 0, 10)
	watchAuction(t, watchlist, "bob", "a1", 0, 11)
	recordBid(t, watchlist, "a1", "dave", 10, 20)
	if taken := watchlist.TakeReminders("a1", 2); len(taken) != 2 {
		t.Fatalf("TakeReminders(a1, 2) = %v, want two reminders", taken)
	}
	report, err := watchlist.Compact()
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	if report != (impl.CompactionReport{Revision: 6, Before: 2, After: 0, Dropped: 2}) {
		t.Fatalf("Compact() = %+v, want two consumed reminders folded at revision 6", report)
	}
	report, err = watchlist.Compact()
	if err != nil {
		t.Fatalf("second Compact: %v", err)
	}
	if report != (impl.CompactionReport{Revision: 6, Before: 0, After: 0, Dropped: 0}) {
		t.Fatalf("second Compact() = %+v, want no change at revision 6", report)
	}
	if got := watchlist.LastCompaction(); got.Revision != 6 || got.Dropped != 0 {
		t.Fatalf("LastCompaction() = %+v, want the second pass", got)
	}
	if got := watchlist.Stats().Compactions; got != 2 {
		t.Fatalf("Stats().Compactions = %d, want 2", got)
	}
	if got := watchlist.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
}

func TestCheckpointRoundTripKeepsWatchlist(t *testing.T) {
	watchlist := newWatchlist(t)
	registerAuction(t, watchlist, "a1", "seller", 0, 500)
	registerAuction(t, watchlist, "a2", "seller", 0, 500)
	watchAuction(t, watchlist, "alice", "a1", 100, 10)
	watchAuction(t, watchlist, "bob", "a1", 50, 11)
	watchAuction(t, watchlist, "carol", "a2", 0, 12)
	recordBid(t, watchlist, "a1", "dave", 120, 20)
	recordBid(t, watchlist, "a2", "erin", 5, 21)
	data, err := watchlist.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewWatchlist(impl.WatchConfig{MaxAuctions: 5, MaxWatches: 5, MaxScan: 40})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got.MaxAuctions != 5 || got.MaxWatches != 5 || got.MaxScan != 40 {
		t.Fatalf("Config() after restore = %+v, want the target's own bounds", got)
	}
	if view, ok := fresh.AuctionInfo("a1"); !ok || view.High != 120 || view.HighBidder != "dave" || view.Watchers != 2 || view.Reminders != 2 || view.Revision != 6 {
		t.Fatalf("AuctionInfo(a1) after restore = %+v/%v, want the first auction", view, ok)
	}
	if view, ok := fresh.AuctionInfo("a2"); !ok || view.High != 5 || view.Reminders != 1 || view.Revision != 7 {
		t.Fatalf("AuctionInfo(a2) after restore = %+v/%v, want the second auction", view, ok)
	}
	if view, ok := fresh.WatchState("alice", "a1"); !ok || view.Threshold != 100 || view.WatchingAt != 10 || view.Revision != 3 {
		t.Fatalf("WatchState(alice, a1) after restore = %+v/%v, want the original watch", view, ok)
	}
	if got := fresh.ReminderCount("a1"); got != 2 {
		t.Fatalf("ReminderCount(a1) after restore = %d, want 2", got)
	}
	if got := fresh.Generation(); got != 7 {
		t.Fatalf("Generation() after restore = %d, want 7", got)
	}
	report := recordBid(t, fresh, "a1", "frank", 130, 30)
	if report.Queued != 2 || report.High != 130 || report.Revision != 8 {
		t.Fatalf("RecordBid after restore = %+v, want two reminders at revision 8", report)
	}
	if got := fresh.ReminderCount("a1"); got != 4 {
		t.Fatalf("ReminderCount(a1) after the bid = %d, want 4", got)
	}
	if taken := fresh.TakeReminders("a1", 1); len(taken) != 1 {
		t.Fatalf("TakeReminders(a1, 1) = %v, want one reminder", taken)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-watchlist-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrWatchSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrWatchSnapshot", i, len(payload), err)
		}
		if high, bidder, ok := fresh.HighBid("a1"); !ok || high != 130 || bidder != "frank" {
			t.Fatalf("HighBid(a1) after rejected payload %d = %d/%q/%v, want it unchanged", i, high, bidder, ok)
		}
		if got := fresh.ReminderCount("a1"); got != 3 {
			t.Fatalf("ReminderCount(a1) after rejected payload %d = %d, want 3", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
}

func TestParallelWatchesOnDistinctPlayers(t *testing.T) {
	watchlist := newWatchlist(t)
	registerAuction(t, watchlist, "a1", "seller", 0, 500)
	players := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	var wg sync.WaitGroup
	failures := make(chan error, len(players))
	for _, player := range players {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			if _, err := watchlist.Watch(name, "a1", 100, 100); err != nil {
				failures <- err
			}
		}(player)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Watch: %v", err)
	}
	for _, player := range players {
		if view, ok := watchlist.WatchState(player, "a1"); !ok || view.Threshold != 100 || view.WatchingAt != 100 {
			t.Fatalf("WatchState(%s, a1) = %+v/%v, want the watch", player, view, ok)
		}
	}
	if got := watchlist.WatcherCount("a1"); got != 6 {
		t.Fatalf("WatcherCount(a1) = %d, want 6", got)
	}
	if got := len(watchlist.Watchers("a1")); got != 6 {
		t.Fatalf("Watchers(a1) has %d rows, want 6", got)
	}
	stats := watchlist.Stats()
	if stats.Watched != 6 || stats.Watches != 6 {
		t.Fatalf("Stats() = %+v, want six watches", stats)
	}
	if got := watchlist.Generation(); got != 7 {
		t.Fatalf("Generation() = %d, want 7", got)
	}
}
