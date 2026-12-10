package task

import (
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-trade-request-queue"
)

func TestZZLocalEdgeBudgetedSweepPartialBucket(t *testing.T) {
	cfg := impl.TradeConfig{MaxRequests: 1000, MaxSessions: 100, MaxScan: 10, RequestTTL: 1000}
	q := impl.NewTradeQueue(cfg)
	const due = 25
	for i := 0; i < due; i++ {
		if _, err := q.Submit(impl.TradeRequest{
			ID: fmt.Sprintf("due-%02d", i), From: fmt.Sprintf("da-%02d", i), To: fmt.Sprintf("db-%02d", i),
		}, 0); err != nil {
			t.Fatal(err)
		}
	}
	const future = 10
	for i := 0; i < future; i++ {
		idx := due + i
		if _, err := q.Submit(impl.TradeRequest{
			ID: fmt.Sprintf("fut-%02d", idx), From: fmt.Sprintf("fa-%02d", idx), To: fmt.Sprintf("fb-%02d", idx),
		}, 1_000_000); err != nil {
			t.Fatal(err)
		}
	}
	wantExpired := []int{10, 10, 5}
	for pass, want := range wantExpired {
		before := q.Stats().Scanned
		rep, err := q.Sweep(1000)
		if err != nil {
			t.Fatalf("sweep pass %d: %v", pass, err)
		}
		if rep.Expired != want {
			t.Fatalf("pass %d expired=%d want %d (scanned before=%d)", pass, rep.Expired, want, before)
		}
		if scanned := q.Stats().Scanned; scanned > cfg.MaxScan {
			t.Fatalf("pass %d scanned=%d exceeds MaxScan=%d", pass, scanned, cfg.MaxScan)
		}
		zzLocalMustValidate(t, q)
	}
	if q.Depth() != future {
		t.Fatalf("depth=%d want %d", q.Depth(), future)
	}
	for i := 0; i < due; i++ {
		if _, ok := q.PairLookup(fmt.Sprintf("da-%02d", i), fmt.Sprintf("db-%02d", i)); ok {
			t.Fatalf("expired pair %d still indexed", i)
		}
		if q.Position(fmt.Sprintf("due-%02d", i)) != 0 {
			t.Fatalf("expired request %d still positioned", i)
		}
	}
	if _, err := q.Submit(impl.TradeRequest{ID: "reuse-due-00", From: "da-00", To: "db-00"}, 2000); err != nil {
		t.Fatalf("pair not reusable after budgeted expiry: %v", err)
	}
	zzLocalMustValidate(t, q)
	for pass := 0; pass < 5; pass++ {
		rep, err := q.Sweep(2_000_000)
		if err != nil {
			t.Fatalf("drain sweep %d: %v", pass, err)
		}
		if scanned := q.Stats().Scanned; scanned > cfg.MaxScan {
			t.Fatalf("drain pass %d scanned=%d exceeds cap", pass, scanned)
		}
		zzLocalMustValidate(t, q)
		if rep.Remaining == 0 {
			break
		}
	}
	if q.Depth() != 0 {
		t.Fatalf("depth after drain=%d want 0", q.Depth())
	}
}

func TestZZLocalEdgeBulkRebuildWithSessions(t *testing.T) {
	cfg := impl.TradeConfig{MaxRequests: 20000, MaxSessions: 100, MaxScan: 20000, RequestTTL: 1000}
	q := impl.NewTradeQueue(cfg)
	if _, err := q.Submit(impl.TradeRequest{ID: "live-s1", From: "sa", To: "sb"}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := q.Submit(impl.TradeRequest{ID: "live-s2", From: "sc", To: "sd"}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := q.Accept("live-s1", "sb", 5); err != nil {
		t.Fatal(err)
	}
	if _, err := q.Accept("live-s2", "sd", 5); err != nil {
		t.Fatal(err)
	}
	const n = 4000
	for i := 0; i < n; i++ {
		if _, err := q.Submit(impl.TradeRequest{
			ID: fmt.Sprintf("bulk-%05d", i), From: fmt.Sprintf("ba-%05d", i), To: fmt.Sprintf("bb-%05d", i),
		}, 0); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 300; i++ {
		if _, err := q.Submit(impl.TradeRequest{
			ID: fmt.Sprintf("keep-%03d", i), From: fmt.Sprintf("ka-%03d", i), To: fmt.Sprintf("kb-%03d", i),
		}, 1_000_000); err != nil {
			t.Fatal(err)
		}
	}
	rep, err := q.Sweep(1000)
	if err != nil || rep.Expired != n || rep.Remaining != 300 {
		t.Fatalf("bulk sweep=%+v err=%v", rep, err)
	}
	zzLocalMustValidate(t, q)
	pair, ok := q.PairLookup("sb", "sa")
	if !ok || pair.ID != "live-s1" || pair.Status != impl.TradeAccepted {
		t.Fatalf("session pair lost during bulk rebuild: %+v ok=%v", pair, ok)
	}
	if _, err := q.Complete("live-s1", 10); err != nil {
		t.Fatalf("complete surviving session: %v", err)
	}
	if err := q.Abort("live-s2"); err != nil {
		t.Fatalf("abort surviving session: %v", err)
	}
	if _, err := q.Submit(impl.TradeRequest{ID: "reuse-s1", From: "sa", To: "sb"}, 20); err != nil {
		t.Fatalf("session pair not reusable after complete: %v", err)
	}
	if _, err := q.Submit(impl.TradeRequest{ID: "reuse-s2", From: "sc", To: "sd"}, 20); err != nil {
		t.Fatalf("session pair not reusable after abort: %v", err)
	}
	zzLocalMustValidate(t, q)
}

func TestZZLocalEdgeSnapshotCompactAfterSweep(t *testing.T) {
	cfg := impl.TradeConfig{MaxRequests: 1000, MaxSessions: 100, MaxScan: 1000, RequestTTL: 1000}
	q := impl.NewTradeQueue(cfg)
	for i := 0; i < 200; i++ {
		if _, err := q.Submit(impl.TradeRequest{
			ID: fmt.Sprintf("sn-%03d", i), From: fmt.Sprintf("sna-%03d", i), To: fmt.Sprintf("snb-%03d", i),
		}, 0); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 50; i++ {
		if _, err := q.Submit(impl.TradeRequest{
			ID: fmt.Sprintf("sf-%03d", i), From: fmt.Sprintf("sfa-%03d", i), To: fmt.Sprintf("sfb-%03d", i),
		}, 1_000_000); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := q.Sweep(1000); err != nil {
		t.Fatal(err)
	}
	data, err := q.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	fresh := impl.NewTradeQueue(impl.TradeConfig{MaxRequests: 1000, MaxSessions: 100, MaxScan: 1000, RequestTTL: 1000})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("restore after sweep: %v", err)
	}
	if fresh.Depth() != 50 {
		t.Fatalf("restored depth=%d want 50", fresh.Depth())
	}
	if _, ok := fresh.PairLookup("sna-000", "snb-000"); ok {
		t.Fatal("expired pair visible after restore")
	}
	rep, err := fresh.Compact()
	if err != nil {
		t.Fatal(err)
	}
	if rep.After != 50 || rep.Dropped != rep.Before-50 {
		t.Fatalf("compact after restore=%+v", rep)
	}
	ticket, err := fresh.Submit(impl.TradeRequest{ID: "sn-new", From: "new-a", To: "new-b"}, 2_000_000)
	if err != nil {
		t.Fatal(err)
	}
	if ticket.Position != 51 {
		t.Fatalf("position after compact+submit=%d want 51", ticket.Position)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestZZLocalEdgeMixedConcurrentLoad(t *testing.T) {
	cfg := impl.TradeConfig{MaxRequests: 2000, MaxSessions: 500, MaxScan: 128, RequestTTL: 100}
	q := impl.NewTradeQueue(cfg)
	var wg sync.WaitGroup
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				id := fmt.Sprintf("mix-%d-%d", w, i)
				from := fmt.Sprintf("ma-%d-%d", w, i)
				to := fmt.Sprintf("mb-%d-%d", w, i)
				if _, err := q.Submit(impl.TradeRequest{ID: id, From: from, To: to}, int64(i)); err == nil {
					if i%3 == 0 {
						_ = q.Withdraw(id)
					} else if i%3 == 1 {
						_, _ = q.Accept(id, to, int64(i)+1)
					} else {
						_ = q.Decline(id, to)
					}
				}
				_, _ = q.Sweep(int64(i + 500))
				_ = q.Stats()
			}
		}(w)
	}
	wg.Wait()
	if err := q.Validate(); err != nil {
		t.Fatalf("validate after mixed load: %v", err)
	}
}
