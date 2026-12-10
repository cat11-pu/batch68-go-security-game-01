package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-trade-request-queue"
)

func testTradeConfig() impl.TradeConfig {
	return impl.TradeConfig{
		MaxRequests: 64,
		MaxSessions: 16,
		MaxScan:     64,
		RequestTTL:  100,
	}
}

func newQueue(t *testing.T) *impl.TradeQueue {
	t.Helper()
	return impl.NewTradeQueue(testTradeConfig())
}

func submitTrade(t *testing.T, queue *impl.TradeQueue, id, from, to string, now int64) impl.TradeTicket {
	t.Helper()
	ticket, err := queue.Submit(impl.TradeRequest{ID: id, From: from, To: to}, now)
	if err != nil {
		t.Fatalf("Submit(%s, %s, %s, %d): %v", id, from, to, now, err)
	}
	return ticket
}

func acceptTrade(t *testing.T, queue *impl.TradeQueue, id, actor string, now int64) impl.TradeSession {
	t.Helper()
	session, err := queue.Accept(id, actor, now)
	if err != nil {
		t.Fatalf("Accept(%s, %s, %d): %v", id, actor, now, err)
	}
	return session
}

func TestNewQueueAdvertisesEmptyState(t *testing.T) {
	queue := newQueue(t)
	if got := queue.Config(); got != testTradeConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testTradeConfig())
	}
	if got := queue.Depth(); got != 0 {
		t.Fatalf("Depth() = %d, want 0", got)
	}
	if _, ok := queue.LookupRequest("tr-1"); ok {
		t.Fatal("LookupRequest reported a request that was never queued")
	}
	if _, ok := queue.PendingFor("alice"); ok {
		t.Fatal("PendingFor reported a player that never submitted")
	}
	if _, ok := queue.PairLookup("alice", "bob"); ok {
		t.Fatal("PairLookup reported a pair that never traded")
	}
	if _, ok := queue.Session("tr-1"); ok {
		t.Fatal("Session reported a session that was never opened")
	}
	if got := queue.Position("tr-1"); got != 0 {
		t.Fatalf("Position(tr-1) = %d, want 0", got)
	}
	if got := queue.QueueSummary(); got != (impl.QueueSummary{}) {
		t.Fatalf("QueueSummary() = %+v, want zero shape", got)
	}
	if got := queue.Stats(); got != (impl.TradeStats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := queue.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	ticket := submitTrade(t, queue, "tr-1", "alice", "bob", 10)
	if ticket.ID != "tr-1" || ticket.From != "alice" || ticket.To != "bob" {
		t.Fatalf("Submit = %+v, want the request identity to be kept", ticket)
	}
	if ticket.Status != impl.TradePending || ticket.Position != 1 || ticket.Submitted != 10 || ticket.ExpiresAt != 110 || ticket.Revision != 1 {
		t.Fatalf("Submit = %+v, want a pending ticket at position 1 expiring at 110", ticket)
	}
}

func TestReconfigureRejectsDegenerateBounds(t *testing.T) {
	queue := newQueue(t)
	cases := []impl.TradeConfig{
		{MaxRequests: 0, MaxSessions: 4, MaxScan: 8, RequestTTL: 10},
		{MaxRequests: 4, MaxSessions: 0, MaxScan: 8, RequestTTL: 10},
		{MaxRequests: 4, MaxSessions: 4, MaxScan: 0, RequestTTL: 10},
		{MaxRequests: 4, MaxSessions: 4, MaxScan: 8, RequestTTL: 0},
	}
	for _, cfg := range cases {
		if err := queue.Reconfigure(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("Reconfigure(%+v) = %v, want ErrInvalidConfig", cfg, err)
		}
	}
	if got := queue.Config(); got != testTradeConfig() {
		t.Fatalf("Config() = %+v, want the rejected bounds to leave the config untouched", got)
	}
	valid := impl.TradeConfig{MaxRequests: 8, MaxSessions: 4, MaxScan: 16, RequestTTL: 20}
	if err := queue.Reconfigure(valid); err != nil {
		t.Fatalf("Reconfigure(%+v): %v", valid, err)
	}
	if got := queue.Config(); got != valid {
		t.Fatalf("Config() = %+v, want %+v", got, valid)
	}
}

func TestReconfigureTightensQueueCapacity(t *testing.T) {
	queue := newQueue(t)
	tight := impl.TradeConfig{MaxRequests: 2, MaxSessions: 2, MaxScan: 4, RequestTTL: 50}
	if err := queue.Reconfigure(tight); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	if got := queue.Config(); got != tight {
		t.Fatalf("Config() = %+v, want %+v", got, tight)
	}
	submitTrade(t, queue, "tr-1", "alice", "bob", 10)
	submitTrade(t, queue, "tr-2", "carol", "dave", 11)
	if _, err := queue.Submit(impl.TradeRequest{ID: "tr-3", From: "erin", To: "frank"}, 12); !errors.Is(err, impl.ErrQueueFull) {
		t.Fatalf("Submit past the tightened capacity = %v, want ErrQueueFull", err)
	}
	if got := queue.Depth(); got != 2 {
		t.Fatalf("Depth() = %d, want the rejected request to leave no slot", got)
	}
	stats := queue.Stats()
	if stats.Submitted != 2 || stats.Pending != 2 || stats.Rejected != 1 || stats.Entries != 2 {
		t.Fatalf("Stats() = %+v, want two queued requests and one rejection", stats)
	}
	if queue.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2 after two submits", queue.Generation())
	}
}

func TestSubmitQueuesTicketAndPairIndex(t *testing.T) {
	queue := newQueue(t)
	first := submitTrade(t, queue, "tr-1", "alice", "bob", 10)
	if first.Position != 1 || first.Revision != 1 || first.ExpiresAt != 110 {
		t.Fatalf("Submit(tr-1) = %+v, want the first queue position at revision 1", first)
	}
	second := submitTrade(t, queue, "tr-2", "carol", "dave", 12)
	if second.Position != 2 || second.Revision != 2 || second.ExpiresAt != 112 {
		t.Fatalf("Submit(tr-2) = %+v, want the second queue position at revision 2", second)
	}
	if got := queue.Depth(); got != 2 {
		t.Fatalf("Depth() = %d, want 2", got)
	}
	if got := queue.Position("tr-1"); got != 1 {
		t.Fatalf("Position(tr-1) = %d, want 1", got)
	}
	if got := queue.Position("tr-2"); got != 2 {
		t.Fatalf("Position(tr-2) = %d, want 2", got)
	}
	pending, ok := queue.PendingFor("alice")
	if !ok || pending.ID != "tr-1" || pending.Position != 1 {
		t.Fatalf("PendingFor(alice) = %+v/%v, want the pending tr-1", pending, ok)
	}
	if _, ok := queue.PendingFor("bob"); ok {
		t.Fatal("PendingFor(bob) reported a request bob never submitted")
	}
	forward, ok := queue.PairLookup("alice", "bob")
	if !ok || forward.ID != "tr-1" || forward.Status != impl.TradePending {
		t.Fatalf("PairLookup(alice, bob) = %+v/%v, want the pending tr-1", forward, ok)
	}
	reversed, ok := queue.PairLookup("bob", "alice")
	if !ok || reversed.ID != "tr-1" {
		t.Fatalf("PairLookup(bob, alice) = %+v/%v, want the order to be irrelevant", reversed, ok)
	}
	stats := queue.Stats()
	if stats.Submitted != 2 || stats.Pending != 2 || stats.Entries != 2 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want two queued requests", stats)
	}
	if queue.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2 after two submits", queue.Generation())
	}
}

func TestAcceptOpensSessionForCounterparty(t *testing.T) {
	queue := newQueue(t)
	submitTrade(t, queue, "tr-1", "alice", "bob", 10)
	session := acceptTrade(t, queue, "tr-1", "bob", 20)
	if session.RequestID != "tr-1" || session.From != "alice" || session.To != "bob" || session.OpenedAt != 20 || session.Revision != 2 {
		t.Fatalf("Accept(tr-1, bob, 20) = %+v, want an alice/bob session opened at 20", session)
	}
	stored, ok := queue.Session("tr-1")
	if !ok || stored != session {
		t.Fatalf("Session(tr-1) = %+v/%v, want the open session", stored, ok)
	}
	if got := queue.Depth(); got != 0 {
		t.Fatalf("Depth() = %d, want the accepted request to leave the queue", got)
	}
	if _, ok := queue.PendingFor("alice"); ok {
		t.Fatal("an accepted request is still reported as pending")
	}
	lookup, ok := queue.LookupRequest("tr-1")
	if !ok || lookup.Status != impl.TradeAccepted || lookup.Position != 0 {
		t.Fatalf("LookupRequest(tr-1) = %+v/%v, want an accepted ticket outside the queue", lookup, ok)
	}
	pair, ok := queue.PairLookup("bob", "alice")
	if !ok || pair.ID != "tr-1" || pair.Status != impl.TradeAccepted {
		t.Fatalf("PairLookup(bob, alice) = %+v/%v, want the accepted trade", pair, ok)
	}
	stats := queue.Stats()
	if stats.Submitted != 1 || stats.Accepted != 1 || stats.Pending != 0 || stats.OpenSessions != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one accepted request and one open session", stats)
	}
	if queue.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2 after submit and accept", queue.Generation())
	}
}

func TestCompleteSettlesOnceAndFreesPair(t *testing.T) {
	queue := newQueue(t)
	submitTrade(t, queue, "tr-1", "alice", "bob", 10)
	acceptTrade(t, queue, "tr-1", "bob", 20)
	settlement, err := queue.Complete("tr-1", 30)
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if settlement.RequestID != "tr-1" || settlement.From != "alice" || settlement.To != "bob" {
		t.Fatalf("Complete = %+v, want the alice/bob trade", settlement)
	}
	if settlement.OpenedAt != 20 || settlement.ClosedAt != 30 || settlement.Outcome != impl.TradeCompleted || settlement.Revision != 3 {
		t.Fatalf("Complete = %+v, want a completed trade closed at 30", settlement)
	}
	if _, ok := queue.Session("tr-1"); ok {
		t.Fatal("a completed session is still open")
	}
	if _, ok := queue.LookupRequest("tr-1"); ok {
		t.Fatal("a completed request is still visible")
	}
	if _, ok := queue.PairLookup("alice", "bob"); ok {
		t.Fatal("a completed trade still occupies the pair")
	}
	if _, err := queue.Complete("tr-1", 31); !errors.Is(err, impl.ErrSessionMissing) {
		t.Fatalf("repeated Complete = %v, want ErrSessionMissing", err)
	}
	if err := queue.Abort("tr-1"); !errors.Is(err, impl.ErrSessionMissing) {
		t.Fatalf("Abort on a settled session = %v, want ErrSessionMissing", err)
	}
	again := submitTrade(t, queue, "tr-2", "alice", "bob", 40)
	if again.Position != 1 || again.Revision != 4 || again.ExpiresAt != 140 {
		t.Fatalf("Submit(tr-2) after settlement = %+v, want the pair free again at revision 4", again)
	}
	stats := queue.Stats()
	if stats.Completed != 1 || stats.OpenSessions != 0 || stats.Rejected != 2 || stats.Pending != 1 {
		t.Fatalf("Stats() = %+v, want one completion and two rejections", stats)
	}
}

func TestWithdrawAndDeclineReleaseQueueSlots(t *testing.T) {
	queue := newQueue(t)
	submitTrade(t, queue, "tr-1", "alice", "bob", 10)
	submitTrade(t, queue, "tr-2", "carol", "dave", 11)
	submitTrade(t, queue, "tr-3", "erin", "frank", 12)
	if err := queue.Withdraw("tr-2"); err != nil {
		t.Fatalf("Withdraw(tr-2): %v", err)
	}
	if err := queue.Decline("tr-3", "frank"); err != nil {
		t.Fatalf("Decline(tr-3, frank): %v", err)
	}
	if got := queue.Depth(); got != 1 {
		t.Fatalf("Depth() = %d, want one request left", got)
	}
	if got := queue.Position("tr-1"); got != 1 {
		t.Fatalf("Position(tr-1) = %d, want 1", got)
	}
	if got := queue.Position("tr-3"); got != 0 {
		t.Fatalf("Position(tr-3) = %d, want a declined request outside the queue", got)
	}
	if _, ok := queue.LookupRequest("tr-2"); ok {
		t.Fatal("a withdrawn request is still visible")
	}
	if _, ok := queue.PairLookup("carol", "dave"); ok {
		t.Fatal("a withdrawn request still occupies the pair")
	}
	if _, ok := queue.PendingFor("carol"); ok {
		t.Fatal("a withdrawn request is still reported as pending")
	}
	if _, ok := queue.PendingFor("erin"); ok {
		t.Fatal("a declined request is still reported as pending")
	}
	stats := queue.Stats()
	if stats.Withdrawn != 1 || stats.Declined != 1 || stats.Pending != 1 || stats.Entries != 5 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one withdrawal and one declination recorded", stats)
	}
	if queue.Generation() != 5 {
		t.Fatalf("Generation() = %d, want 5 after three submits, a withdrawal and a declination", queue.Generation())
	}
}

func TestSubmitRejectsMalformedIdentifiers(t *testing.T) {
	queue := newQueue(t)
	cases := []struct {
		req impl.TradeRequest
		now int64
	}{
		{impl.TradeRequest{ID: "", From: "alice", To: "bob"}, 10},
		{impl.TradeRequest{ID: "tr-1", From: "", To: "bob"}, 10},
		{impl.TradeRequest{ID: "tr-2", From: "alice", To: ""}, 10},
	}
	for _, c := range cases {
		if _, err := queue.Submit(c.req, c.now); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("Submit(%+v) = %v, want ErrInvalidArgument", c.req, err)
		}
	}
	if _, err := queue.Submit(impl.TradeRequest{ID: "tr-3", From: "alice", To: "alice"}, 10); !errors.Is(err, impl.ErrSelfTrade) {
		t.Fatalf("Submit to oneself = %v, want ErrSelfTrade", err)
	}
	if got := queue.Depth(); got != 0 {
		t.Fatalf("Depth() = %d, want the rejected requests to leave no slot", got)
	}
	stats := queue.Stats()
	if stats.Rejected != 4 || stats.Submitted != 0 || stats.Pending != 0 || stats.Entries != 0 {
		t.Fatalf("Stats() = %+v, want four rejections and no entries", stats)
	}
	if queue.Generation() != 0 {
		t.Fatalf("Generation() = %d, want rejected submits to leave the revision untouched", queue.Generation())
	}
}

func TestSubmitRejectsDuplicatePairAndBusyPlayer(t *testing.T) {
	queue := newQueue(t)
	submitTrade(t, queue, "tr-1", "alice", "bob", 10)
	if _, err := queue.Submit(impl.TradeRequest{ID: "tr-2", From: "bob", To: "alice"}, 11); !errors.Is(err, impl.ErrPairPending) {
		t.Fatalf("Submit for a busy pair = %v, want ErrPairPending", err)
	}
	if _, err := queue.Submit(impl.TradeRequest{ID: "tr-3", From: "alice", To: "carol"}, 12); !errors.Is(err, impl.ErrPlayerBusy) {
		t.Fatalf("Submit for a busy requester = %v, want ErrPlayerBusy", err)
	}
	if got := queue.Depth(); got != 1 {
		t.Fatalf("Depth() = %d, want only the original request", got)
	}
	pending, ok := queue.PairLookup("bob", "alice")
	if !ok || pending.ID != "tr-1" {
		t.Fatalf("PairLookup(bob, alice) = %+v/%v, want the original request", pending, ok)
	}
	stats := queue.Stats()
	if stats.Submitted != 1 || stats.Rejected != 2 || stats.Pending != 1 || stats.Entries != 1 {
		t.Fatalf("Stats() = %+v, want two rejections", stats)
	}
}

func TestAcceptRejectsWrongActorAndExpiredRequest(t *testing.T) {
	queue := newQueue(t)
	submitTrade(t, queue, "tr-1", "alice", "bob", 10)
	if _, err := queue.Accept("tr-1", "carol", 20); !errors.Is(err, impl.ErrNotCounterparty) {
		t.Fatalf("Accept by a third player = %v, want ErrNotCounterparty", err)
	}
	if _, err := queue.Accept("tr-1", "alice", 20); !errors.Is(err, impl.ErrNotCounterparty) {
		t.Fatalf("Accept by the requester = %v, want ErrNotCounterparty", err)
	}
	if _, err := queue.Accept("tr-x", "bob", 20); !errors.Is(err, impl.ErrRequestMissing) {
		t.Fatalf("Accept for an unknown request = %v, want ErrRequestMissing", err)
	}
	if _, ok := queue.Session("tr-1"); ok {
		t.Fatal("a rejected accept still opened a session")
	}
	if _, err := queue.Accept("tr-1", "bob", 111); !errors.Is(err, impl.ErrRequestExpired) {
		t.Fatalf("Accept after the deadline = %v, want ErrRequestExpired", err)
	}
	if _, ok := queue.LookupRequest("tr-1"); ok {
		t.Fatal("an expired request is still visible")
	}
	if _, ok := queue.PairLookup("alice", "bob"); ok {
		t.Fatal("an expired request still occupies the pair")
	}
	stats := queue.Stats()
	if stats.Accepted != 0 || stats.Expired != 1 || stats.Rejected != 3 || stats.Pending != 0 {
		t.Fatalf("Stats() = %+v, want three rejections and one expiry", stats)
	}
	if got := queue.Depth(); got != 0 {
		t.Fatalf("Depth() = %d, want the expired request removed", got)
	}
}

func TestQueueCapacityStopsAtConfiguredLimit(t *testing.T) {
	cfg := testTradeConfig()
	cfg.MaxRequests = 3
	queue := impl.NewTradeQueue(cfg)
	submitTrade(t, queue, "tr-1", "alice", "bob", 10)
	submitTrade(t, queue, "tr-2", "carol", "dave", 10)
	submitTrade(t, queue, "tr-3", "erin", "frank", 10)
	if _, err := queue.Submit(impl.TradeRequest{ID: "tr-4", From: "gina", To: "hank"}, 10); !errors.Is(err, impl.ErrQueueFull) {
		t.Fatalf("Submit past the configured capacity = %v, want ErrQueueFull", err)
	}
	if got := queue.Depth(); got != 3 {
		t.Fatalf("Depth() = %d, want three pending requests", got)
	}
	if got := queue.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := queue.Withdraw("tr-2"); err != nil {
		t.Fatalf("Withdraw(tr-2): %v", err)
	}
	if got := queue.Depth(); got != 2 {
		t.Fatalf("Depth() = %d, want the freed slot to leave two requests", got)
	}
	if got := queue.Position("tr-3"); got != 2 {
		t.Fatalf("Position(tr-3) = %d, want the position to close up", got)
	}
	fourth := submitTrade(t, queue, "tr-4", "gina", "hank", 10)
	if fourth.Position != 3 || fourth.Revision != 5 {
		t.Fatalf("Submit(tr-4) = %+v, want the freed slot reused at revision 5", fourth)
	}
}

func TestCompactionFoldsEndedQueueWithinScanBudget(t *testing.T) {
	cfg := testTradeConfig()
	queue := impl.NewTradeQueue(cfg)
	for i := 0; i < 40; i++ {
		submitTrade(t, queue, fmt.Sprintf("tr-%02d", i), fmt.Sprintf("u%02d", i), fmt.Sprintf("v%02d", i), 1)
		if scan := queue.Stats().Scanned; scan > cfg.MaxScan {
			t.Fatalf("Submit %d examined %d entries, want at most %d", i, scan, cfg.MaxScan)
		}
	}
	for i := 0; i < 20; i++ {
		if err := queue.Withdraw(fmt.Sprintf("tr-%02d", i)); err != nil {
			t.Fatalf("Withdraw(tr-%02d): %v", i, err)
		}
		if scan := queue.Stats().Scanned; scan > cfg.MaxScan {
			t.Fatalf("Withdraw %d examined %d entries, want at most %d", i, scan, cfg.MaxScan)
		}
	}
	if got := queue.Depth(); got != 20 {
		t.Fatalf("Depth() = %d, want twenty requests left", got)
	}
	if got := queue.Generation(); got != 60 {
		t.Fatalf("Generation() = %d, want 60 after forty submits and twenty withdrawals", got)
	}
	report, err := queue.Compact()
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	if report.Before != 60 || report.After != 20 || report.Dropped != 40 {
		t.Fatalf("Compact() = %+v, want 60 folded into twenty live baselines", report)
	}
	if report.Generation != queue.Generation() || queue.Generation() != 61 {
		t.Fatalf("compaction revision = %d, queue generation = %d, want 61", report.Generation, queue.Generation())
	}
	stats := queue.Stats()
	if stats.Entries != 20 || stats.Compactions != 1 || stats.Compacted != 40 || stats.Scanned > cfg.MaxScan {
		t.Fatalf("Stats() = %+v, want one compaction that dropped forty entries", stats)
	}
	summary := queue.QueueSummary()
	if summary.Requests != 20 || summary.Segments != 1 || summary.Generation != 61 {
		t.Fatalf("QueueSummary() = %+v, want twenty requests in one segment", summary)
	}
	fresh := submitTrade(t, queue, "tr-fresh", "u99", "v99", 2)
	if fresh.Position != 21 || fresh.Revision != 62 || fresh.ExpiresAt != 102 {
		t.Fatalf("Submit after compaction = %+v, want position 21 at revision 62", fresh)
	}
}

func TestCheckpointRoundTripKeepsRequestAcceptable(t *testing.T) {
	queue := newQueue(t)
	submitTrade(t, queue, "tr-1", "alice", "bob", 10)
	submitTrade(t, queue, "tr-2", "carol", "dave", 12)
	acceptTrade(t, queue, "tr-2", "dave", 20)
	data, err := queue.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewTradeQueue(impl.TradeConfig{MaxRequests: 8, MaxSessions: 8, MaxScan: 16, RequestTTL: 40})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got.MaxRequests != 8 || got.RequestTTL != 40 {
		t.Fatalf("Config() after restore = %+v, want the target's own bounds", got)
	}
	if got := fresh.Depth(); got != 1 {
		t.Fatalf("Depth() after restore = %d, want the pending request back", got)
	}
	pending, ok := fresh.PendingFor("alice")
	if !ok || pending.ID != "tr-1" || pending.Position != 1 || pending.ExpiresAt != 110 {
		t.Fatalf("PendingFor(alice) after restore = %+v/%v, want the pending tr-1", pending, ok)
	}
	pair, ok := fresh.PairLookup("bob", "alice")
	if !ok || pair.ID != "tr-1" || pair.Status != impl.TradePending {
		t.Fatalf("PairLookup(bob, alice) after restore = %+v/%v, want the pending tr-1", pair, ok)
	}
	session, ok := fresh.Session("tr-2")
	if !ok || session.From != "carol" || session.To != "dave" || session.OpenedAt != 20 || session.Revision != 3 {
		t.Fatalf("Session(tr-2) after restore = %+v/%v, want the carol/dave session", session, ok)
	}
	settlement, err := fresh.Complete("tr-2", 25)
	if err != nil {
		t.Fatalf("Complete(tr-2) after restore: %v", err)
	}
	if settlement.Outcome != impl.TradeCompleted || settlement.ClosedAt != 25 || settlement.Revision != 4 {
		t.Fatalf("Complete(tr-2) after restore = %+v, want the restored session settled", settlement)
	}
	accepted, err := fresh.Accept("tr-1", "bob", 30)
	if err != nil {
		t.Fatalf("Accept(tr-1) after restore: %v", err)
	}
	if accepted.RequestID != "tr-1" || accepted.OpenedAt != 30 || accepted.Revision != 5 {
		t.Fatalf("Accept(tr-1) after restore = %+v, want the restored request accepted", accepted)
	}
	if got := fresh.Depth(); got != 0 {
		t.Fatalf("Depth() after restore and accept = %d, want 0", got)
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Submitted != 2 || stats.Accepted != 2 || stats.Completed != 1 || stats.Pending != 0 || stats.OpenSessions != 1 {
		t.Fatalf("Stats() after restore = %+v, want the restored trade still usable", stats)
	}
}

func TestCheckpointRejectsUnreadablePayload(t *testing.T) {
	queue := newQueue(t)
	submitTrade(t, queue, "tr-1", "alice", "bob", 10)
	good, err := queue.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	payloads := [][]byte{
		nil,
		[]byte("not-a-trade-queue-snapshot"),
		good[:len(good)/2],
		good[:len(good)-1],
	}
	for i, payload := range payloads {
		if err := queue.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrBadSnapshot", i, len(payload), err)
		}
		if got := queue.Depth(); got != 1 {
			t.Fatalf("Depth() after rejected payload %d = %d, want the live request unchanged", i, got)
		}
	}
	if got := queue.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want no successful restore", got)
	}
	accepted := acceptTrade(t, queue, "tr-1", "bob", 20)
	if accepted.OpenedAt != 20 {
		t.Fatalf("Accept after rejected payloads = %+v, want the queue still usable", accepted)
	}
}

func TestParallelAcceptsOnDistinctPairs(t *testing.T) {
	queue := newQueue(t)
	pairs := [][2]string{
		{"a0", "b0"},
		{"a1", "b1"},
		{"a2", "b2"},
		{"a3", "b3"},
		{"a4", "b4"},
		{"a5", "b5"},
	}
	for i, pair := range pairs {
		submitTrade(t, queue, fmt.Sprintf("tr-%d", i), pair[0], pair[1], 10)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(pairs))
	for i := range pairs {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			if _, err := queue.Accept(fmt.Sprintf("tr-%d", index), pairs[index][1], 20); err != nil {
				failures <- fmt.Errorf("Accept tr-%d: %w", index, err)
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("%v", err)
	}
	if got := queue.Depth(); got != 0 {
		t.Fatalf("Depth() = %d, want every request accepted", got)
	}
	for i, pair := range pairs {
		session, ok := queue.Session(fmt.Sprintf("tr-%d", i))
		if !ok || session.From != pair[0] || session.To != pair[1] || session.OpenedAt != 20 {
			t.Fatalf("Session(tr-%d) = %+v/%v, want the %s/%s session", i, session, ok, pair[0], pair[1])
		}
		pairView, ok := queue.PairLookup(pair[0], pair[1])
		if !ok || pairView.Status != impl.TradeAccepted {
			t.Fatalf("PairLookup(%s, %s) = %+v/%v, want the accepted trade", pair[0], pair[1], pairView, ok)
		}
	}
	stats := queue.Stats()
	if stats.Submitted != 6 || stats.Accepted != 6 || stats.OpenSessions != 6 || stats.Pending != 0 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want six accepted requests", stats)
	}
	if queue.Generation() != 12 {
		t.Fatalf("Generation() = %d, want 12 after six submits and six accepts", queue.Generation())
	}
}
