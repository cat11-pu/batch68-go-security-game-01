package task

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	impl "gsb/batch68-go-game-trade-request-queue"
)

func zzLocalRSSKB() uint64 {
	data, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0
	}
	for _, line := range splitLines(string(data)) {
		if len(line) > 6 && line[:6] == "VmRSS:" {
			var kb uint64
			fmt.Sscanf(line[6:], " %d kB", &kb)
			return kb
		}
	}
	return 0
}

func splitLines(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	out = append(out, s[start:])
	return out
}

func zzLocalP99(values []time.Duration) time.Duration {
	sorted := append([]time.Duration(nil), values...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	index := int(0.99*float64(len(sorted))) - 1
	if index < 0 {
		index = 0
	}
	if index >= len(sorted) {
		index = len(sorted) - 1
	}
	return sorted[index]
}

func zzLocalMustValidate(t *testing.T, q *impl.TradeQueue) {
	t.Helper()
	if err := q.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestZZLocalSurfaceOneConsistencyAndDuplicateConfirmation(t *testing.T) {
	cfg := impl.TradeConfig{MaxRequests: 128, MaxSessions: 128, MaxScan: 64, RequestTTL: 1000}
	q := impl.NewTradeQueue(cfg)

	mustSubmit := func(id, from, to string, now int64) impl.TradeTicket {
		t.Helper()
		ticket, err := q.Submit(impl.TradeRequest{ID: id, From: from, To: to}, now)
		if err != nil {
			t.Fatalf("Submit %s: %v", id, err)
		}
		return ticket
	}
	mustAccept := func(id, actor string, now int64) impl.TradeSession {
		t.Helper()
		session, err := q.Accept(id, actor, now)
		if err != nil {
			t.Fatalf("Accept %s: %v", id, err)
		}
		return session
	}

	first := mustSubmit("r1", "alice", "bob", 0)
	if first.Position != 1 || first.Revision != 1 || first.ExpiresAt != 1000 {
		t.Fatalf("bad first ticket %+v", first)
	}
	mustSubmit("r2", "carol", "dave", 1)
	mustSubmit("r3", "erin", "frank", 2)
	mustSubmit("r4", "gina", "hank", 3)

	if err := q.Withdraw("r2"); err != nil {
		t.Fatal(err)
	}
	if q.Depth() != 3 || q.Position("r1") != 1 || q.Position("r3") != 2 || q.Position("r4") != 3 {
		t.Fatalf("positions after withdraw: depth=%d r1=%d r3=%d r4=%d", q.Depth(), q.Position("r1"), q.Position("r3"), q.Position("r4"))
	}
	if _, ok := q.PairLookup("carol", "dave"); ok {
		t.Fatal("withdrawn pair still indexed")
	}
	if _, ok := q.PendingFor("carol"); ok {
		t.Fatal("withdrawn submitter still pending")
	}
	zzLocalMustValidate(t, q)

	if err := q.Decline("r3", "frank"); err != nil {
		t.Fatal(err)
	}
	if q.Depth() != 2 || q.Position("r1") != 1 || q.Position("r4") != 2 {
		t.Fatalf("positions after decline: depth=%d r1=%d r4=%d", q.Depth(), q.Position("r1"), q.Position("r4"))
	}
	if _, ok := q.PairLookup("erin", "frank"); ok {
		t.Fatal("declined pair still indexed")
	}
	zzLocalMustValidate(t, q)

	if err := q.Withdraw("r1"); err != nil {
		t.Fatal(err)
	}
	if q.Depth() != 1 || q.Position("r4") != 1 {
		t.Fatalf("positions after withdraw r1: depth=%d r4=%d", q.Depth(), q.Position("r4"))
	}
	if _, ok := q.PairLookup("alice", "bob"); ok {
		t.Fatal("withdrawn r1 pair still indexed")
	}
	zzLocalMustValidate(t, q)

	session := mustAccept("r4", "hank", 10)
	if session.Revision != 8 {
		t.Fatalf("accept revision=%d want 8", session.Revision)
	}
	if q.Depth() != 0 {
		t.Fatalf("depth after accept=%d", q.Depth())
	}
	pair, ok := q.PairLookup("hank", "gina")
	if !ok || pair.ID != "r4" || pair.Status != impl.TradeAccepted {
		t.Fatalf("accepted pair view=%+v ok=%v", pair, ok)
	}
	zzLocalMustValidate(t, q)

	settlement, err := q.Complete("r4", 20)
	if err != nil || settlement.Revision != 9 || settlement.Outcome != impl.TradeCompleted {
		t.Fatalf("complete=%+v err=%v", settlement, err)
	}
	if _, ok := q.Session("r4"); ok {
		t.Fatal("session remains after complete")
	}
	if _, ok := q.PairLookup("gina", "hank"); ok {
		t.Fatal("completed pair remains indexed")
	}
	again := mustSubmit("r5", "gina", "hank", 30)
	if again.Position != 1 || again.Revision != 10 {
		t.Fatalf("resubmit after settlement=%+v", again)
	}
	if r5Session := mustAccept("r5", "hank", 35); r5Session.Revision != 11 {
		t.Fatalf("accept r5 revision=%d want 11", r5Session.Revision)
	}
	if err := q.Abort("r5"); err != nil {
		t.Fatal(err)
	}
	if err := q.Abort("r5"); !errors.Is(err, impl.ErrSessionMissing) {
		t.Fatalf("repeat abort err=%v want ErrSessionMissing", err)
	}
	if _, err := q.Complete("r5", 40); !errors.Is(err, impl.ErrSessionMissing) {
		t.Fatalf("complete after abort err=%v want ErrSessionMissing", err)
	}
	zzLocalMustValidate(t, q)

	mustSubmit("r6", "exp-a", "exp-b", 0)
	report, err := q.Sweep(1000)
	if err != nil || report.Expired != 1 || report.Remaining != 0 {
		t.Fatalf("sweep=%+v err=%v", report, err)
	}
	if _, ok := q.PairLookup("exp-a", "exp-b"); ok {
		t.Fatal("expired pair remains indexed")
	}
	if report2, err := q.Sweep(1000); err != nil || report2.Expired != 0 || report2.Remaining != 0 {
		t.Fatalf("idempotent sweep=%+v err=%v", report2, err)
	}
	zzLocalMustValidate(t, q)

	// Concurrent confirmation of one request: exactly one session.
	raceQ := impl.NewTradeQueue(cfg)
	if _, err := raceQ.Submit(impl.TradeRequest{ID: "same-accept", From: "alice", To: "bob"}, 10); err != nil {
		t.Fatal(err)
	}
	const workers = 64
	start := make(chan struct{})
	var wg sync.WaitGroup
	var successes, missing, other int64
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := raceQ.Accept("same-accept", "bob", 20)
			switch {
			case err == nil:
				atomic.AddInt64(&successes, 1)
			case errors.Is(err, impl.ErrRequestMissing):
				atomic.AddInt64(&missing, 1)
			default:
				atomic.AddInt64(&other, 1)
				t.Errorf("duplicate accept unexpected error: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()
	if successes != 1 || missing != workers-1 || other != 0 {
		t.Fatalf("accept race success=%d missing=%d other=%d", successes, missing, other)
	}
	if sessions := raceQ.Stats().OpenSessions; sessions != 1 {
		t.Fatalf("open sessions=%d want 1", sessions)
	}
	zzLocalMustValidate(t, raceQ)

	var completeSuccess, completeMissing int64
	start = make(chan struct{})
	wg = sync.WaitGroup{}
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, err := raceQ.Complete("same-accept", 30); err == nil {
				atomic.AddInt64(&completeSuccess, 1)
			} else if errors.Is(err, impl.ErrSessionMissing) {
				atomic.AddInt64(&completeMissing, 1)
			} else {
				atomic.AddInt64(&other, 1)
				t.Errorf("duplicate complete unexpected error: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()
	if completeSuccess != 1 || completeMissing != workers-1 {
		t.Fatalf("complete race success=%d missing=%d", completeSuccess, completeMissing)
	}
	if _, err := raceQ.Submit(impl.TradeRequest{ID: "after-race", From: "alice", To: "bob"}, 40); err != nil {
		t.Fatalf("pair not reusable after concurrent settlement: %v", err)
	}
	zzLocalMustValidate(t, raceQ)

	// Concurrent duplicate submission with one ID/pair.
	submitQ := impl.NewTradeQueue(cfg)
	start = make(chan struct{})
	wg = sync.WaitGroup{}
	var submitSuccess, submitReject int64
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := submitQ.Submit(impl.TradeRequest{ID: "same-submit", From: "same-a", To: "same-b"}, 1)
			if err == nil {
				atomic.AddInt64(&submitSuccess, 1)
			} else {
				atomic.AddInt64(&submitReject, 1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if submitSuccess != 1 || submitReject != workers-1 || submitQ.Depth() != 1 {
		t.Fatalf("submit race success=%d reject=%d depth=%d", submitSuccess, submitReject, submitQ.Depth())
	}
	zzLocalMustValidate(t, submitQ)
}

func zzLocalBuildWideQueue(t testing.TB, n int, sameTime bool) *impl.TradeQueue {
	t.Helper()
	cfg := impl.TradeConfig{MaxRequests: n, MaxSessions: n, MaxScan: 50000, RequestTTL: 1000}
	q := impl.NewTradeQueue(cfg)
	for i := 0; i < n; i++ {
		now := int64(i)
		if sameTime {
			now = 0
		}
		_, err := q.Submit(impl.TradeRequest{
			ID:   fmt.Sprintf("wide-request-%06d", i),
			From: fmt.Sprintf("wide-player-%06d", i),
			To:   fmt.Sprintf("wide-counter-%06d", i),
		}, now)
		if err != nil {
			t.Fatalf("wide submit %d: %v", i, err)
		}
	}
	if err := q.Validate(); err != nil {
		t.Fatalf("wide validate: %v", err)
	}
	return q
}

func TestZZLocalSurfaceTwoFiftyKScale(t *testing.T) {
	const n = 50000
	q := zzLocalBuildWideQueue(t, n, true)
	runtime.GC()
	runtime.GC()
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	rssKB := zzLocalRSSKB()
	t.Logf("setup50k HeapAlloc=%.2fMiB Sys=%.2fMiB RSS=%.2fMiB", float64(mem.HeapAlloc)/(1<<20), float64(mem.Sys)/(1<<20), float64(rssKB)/1024)
	if rssKB > 64*1024 {
		t.Fatalf("RSS=%dKB exceeds 64MiB", rssKB)
	}

	start := time.Now()
	report, err := q.Sweep(1000)
	oneSweep := time.Since(start)
	if err != nil || report.Expired != n || report.Remaining != 0 {
		t.Fatalf("bulk sweep report=%+v err=%v", report, err)
	}
	if err := q.Validate(); err != nil {
		t.Fatalf("post-sweep validate: %v", err)
	}
	t.Logf("first bulk sweep=%v scanned=%d", oneSweep, q.Stats().Scanned)
	q = nil
	runtime.GC()

	samples := make([]time.Duration, 31)
	for i := range samples {
		wide := zzLocalBuildWideQueue(t, n, true)
		runtime.GC()
		begin := time.Now()
		sweepReport, sweepErr := wide.Sweep(1000)
		samples[i] = time.Since(begin)
		if sweepErr != nil || sweepReport.Expired != n {
			t.Fatalf("sample sweep %d: %+v %v", i, sweepReport, sweepErr)
		}
		if i == 0 {
			if err := wide.Validate(); err != nil {
				t.Fatal(err)
			}
		}
		wide = nil
		runtime.GC()
	}
	p99 := zzLocalP99(samples)
	t.Logf("all-due sweep samples=%d p99=%v max=%v", len(samples), p99, samples[len(samples)-1])
	if p99 > 5*time.Millisecond {
		t.Fatalf("sweep p99=%v exceeds 5ms", p99)
	}

	budgetCfg := impl.TradeConfig{MaxRequests: n, MaxSessions: n, MaxScan: 64, RequestTTL: 1000}
	budgetQ := impl.NewTradeQueue(budgetCfg)
	for i := 0; i < 64; i++ {
		if _, err := budgetQ.Submit(impl.TradeRequest{
			ID:   fmt.Sprintf("due-%02d", i),
			From: fmt.Sprintf("due-a-%02d", i),
			To:   fmt.Sprintf("due-b-%02d", i),
		}, 0); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < n-64; i++ {
		index := i + 64
		if _, err := budgetQ.Submit(impl.TradeRequest{
			ID:   fmt.Sprintf("future-%06d", index),
			From: fmt.Sprintf("future-a-%06d", index),
			To:   fmt.Sprintf("future-b-%06d", index),
		}, 1_000_000); err != nil {
			t.Fatal(err)
		}
	}
	beforeScan := budgetQ.Stats().Scanned
	budgetReport, err := budgetQ.Sweep(1000)
	if err != nil {
		t.Fatal(err)
	}
	if budgetReport.Expired != 64 || budgetReport.Remaining != n-64 {
		t.Fatalf("budget sweep=%+v", budgetReport)
	}
	if scanned := budgetQ.Stats().Scanned; scanned > budgetCfg.MaxScan {
		t.Fatalf("sweep scanned=%d before=%d exceeds MaxScan=%d", scanned, beforeScan, budgetCfg.MaxScan)
	}
	if err := budgetQ.Validate(); err != nil {
		t.Fatal(err)
	}
	t.Logf("bounded-index sweep scanned=%d expired=%d remaining=%d RSS=%dKB", budgetQ.Stats().Scanned, budgetReport.Expired, budgetReport.Remaining, zzLocalRSSKB())
}
