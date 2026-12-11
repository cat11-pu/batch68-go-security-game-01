package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch69-go-infra-adaptive-concurrency-limit"
)

func TestZZLoadRestoresLoanSequenceBeforeNextLoan(t *testing.T) {
	cfg := testGateLimits()
	g := impl.NewDownstreamGate(cfg)
	bindTestLane(t, g, "lender", 4)
	bindTestLane(t, g, "borrower", 4)

	if _, err := g.LendQuota("lender", "borrower", 2, 1); err != nil {
		t.Fatalf("LendQuota before export: %v", err)
	}
	data, err := g.ExportGate()
	if err != nil {
		t.Fatalf("ExportGate: %v", err)
	}

	restored := impl.NewDownstreamGate(cfg)
	if err := restored.LoadGate(data); err != nil {
		t.Fatalf("LoadGate: %v", err)
	}
	if got := restored.OutstandingLoans(); got != 1 {
		t.Fatalf("OutstandingLoans after load = %d, want 1", got)
	}

	if _, err := restored.LendQuota("lender", "borrower", 1, 1); err != nil {
		t.Fatalf("LendQuota after load: %v", err)
	}
	if got := restored.OutstandingLoans(); got != 2 {
		t.Fatalf("OutstandingLoans after relend = %d, want 2", got)
	}

	first, err := restored.ReclaimLoan("lender", "borrower", 1)
	if err != nil {
		t.Fatalf("first ReclaimLoan after load: %v", err)
	}
	if first.Amount != 2 || first.Outstanding != 0 {
		t.Fatalf("oldest restored loan = %+v, want amount 2 settled", first)
	}
	if got := restored.OutstandingLoans(); got != 1 {
		t.Fatalf("OutstandingLoans after first reclaim = %d, want 1", got)
	}

	second, err := restored.ReclaimLoan("lender", "borrower", 1)
	if err != nil {
		t.Fatalf("second ReclaimLoan after load: %v", err)
	}
	if second.Amount != 1 || second.Outstanding != 0 {
		t.Fatalf("new loan = %+v, want amount 1 settled", second)
	}
	if got := restored.OutstandingLoans(); got != 0 {
		t.Fatalf("OutstandingLoans after second reclaim = %d, want 0", got)
	}
	if got := restored.LaneLimit("lender"); got != 4 {
		t.Fatalf("LaneLimit(lender) = %d, want 4", got)
	}
	if got := restored.LaneLimit("borrower"); got != 4 {
		t.Fatalf("LaneLimit(borrower) = %d, want 4", got)
	}
}

func TestZZSameTicketConcurrentReserveOnce(t *testing.T) {
	g := impl.NewDownstreamGate(testGateLimits())
	bindTestLane(t, g, "hot", 4)

	const workers = 64
	start := make(chan struct{})
	var wg sync.WaitGroup
	var mu sync.Mutex
	successes := 0
	duplicates := 0
	var unexpected error

	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := g.Reserve("same-ticket", "hot", 10_000, 1)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				successes++
			case errors.Is(err, impl.ErrTicketExists):
				duplicates++
			default:
				unexpected = err
			}
		}()
	}
	close(start)
	wg.Wait()

	if unexpected != nil {
		t.Fatalf("concurrent Reserve returned unexpected error: %v", unexpected)
	}
	if successes != 1 || duplicates != workers-1 {
		t.Fatalf("same-ticket Reserve success=%d duplicates=%d, want 1/%d", successes, duplicates, workers-1)
	}
	if got := g.InFlight("hot"); got != 1 {
		t.Fatalf("InFlight = %d, want 1", got)
	}
	if stats := g.Stats(); stats.Admitted != 1 {
		t.Fatalf("Stats.Admitted = %d, want 1", stats.Admitted)
	}
}
