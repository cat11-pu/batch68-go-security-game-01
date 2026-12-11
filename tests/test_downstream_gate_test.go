package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch69-go-infra-adaptive-concurrency-limit"
)

func testGateLimits() impl.GateLimits {
	return impl.GateLimits{
		MinQuota:            1,
		MaxQuota:            8,
		QueueCapacity:       4,
		MaxLanes:            8,
		MaxLoanTotal:        8,
		TargetLatencyMicros: 1000,
		MaxComparePerAdmit:  64,
	}
}

func bindTestLane(t *testing.T, g *impl.DownstreamGate, id string, initial int) impl.LaneView {
	t.Helper()
	view, err := g.BindLane(id, initial)
	if err != nil {
		t.Fatalf("BindLane(%q,%d): %v", id, initial, err)
	}
	return view
}

func reserveTestTicket(t *testing.T, g *impl.DownstreamGate, id, lane string, deadline, now int64) impl.TicketView {
	t.Helper()
	view, err := g.Reserve(id, lane, deadline, now)
	if err != nil {
		t.Fatalf("Reserve(%q,%q,%d,%d): %v", id, lane, deadline, now, err)
	}
	return view
}

func TestApplyQuotasAdoptsGateBounds(t *testing.T) {
	g := impl.NewDownstreamGate(testGateLimits())
	want := impl.GateLimits{
		MinQuota:            2,
		MaxQuota:            10,
		QueueCapacity:       6,
		MaxLanes:            10,
		MaxLoanTotal:        12,
		TargetLatencyMicros: 1500,
		MaxComparePerAdmit:  128,
	}
	if err := g.ApplyQuotas(want); err != nil {
		t.Fatalf("ApplyQuotas: %v", err)
	}
	if got := g.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	if got := g.TargetLatency(); got != want.TargetLatencyMicros {
		t.Fatalf("TargetLatency() = %d, want %d", got, want.TargetLatencyMicros)
	}
	if count := g.LaneCount(); count != 0 {
		t.Fatalf("LaneCount = %d, want an empty gate", count)
	}
	if stats := g.Stats(); stats.Lanes != 0 || stats.Admitted != 0 {
		t.Fatalf("Stats() = %+v, want an empty gate", stats)
	}
}

func TestApplyQuotasRejectsInvalidBounds(t *testing.T) {
	g := impl.NewDownstreamGate(testGateLimits())
	cases := []struct {
		name string
		cfg  impl.GateLimits
	}{
		{"zero-min", impl.GateLimits{MinQuota: 0, MaxQuota: 4, QueueCapacity: 2, MaxLanes: 2, MaxLoanTotal: 2, TargetLatencyMicros: 100, MaxComparePerAdmit: 8}},
		{"max-below-min", impl.GateLimits{MinQuota: 4, MaxQuota: 3, QueueCapacity: 2, MaxLanes: 2, MaxLoanTotal: 2, TargetLatencyMicros: 100, MaxComparePerAdmit: 8}},
		{"zero-queue", impl.GateLimits{MinQuota: 1, MaxQuota: 4, QueueCapacity: 0, MaxLanes: 2, MaxLoanTotal: 2, TargetLatencyMicros: 100, MaxComparePerAdmit: 8}},
		{"zero-target", impl.GateLimits{MinQuota: 1, MaxQuota: 4, QueueCapacity: 2, MaxLanes: 2, MaxLoanTotal: 2, TargetLatencyMicros: 0, MaxComparePerAdmit: 8}},
	}
	for _, tc := range cases {
		if err := g.ApplyQuotas(tc.cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("%s: ApplyQuotas = %v, want ErrInvalidArgument", tc.name, err)
		}
	}
	if got := g.Limits(); got != testGateLimits() {
		t.Fatalf("Limits() = %+v, want the original bounds", got)
	}
}

func TestBindLaneReportsInitialQuota(t *testing.T) {
	g := impl.NewDownstreamGate(testGateLimits())
	view := bindTestLane(t, g, "orders", 4)
	if view.LaneID != "orders" || view.Quota != 4 || view.Generation != 1 {
		t.Fatalf("BindLane = %+v, want lane orders at quota 4 generation 1", view)
	}
	if view.InFlight != 0 || view.Queued != 0 || view.Borrowed != 0 || view.Lent != 0 {
		t.Fatalf("BindLane = %+v, want an idle lane", view)
	}
	stored, ok := g.LaneInfo("orders")
	if !ok || stored != view {
		t.Fatalf("LaneInfo = %+v/%v, want the bound lane", stored, ok)
	}
	if lanes := g.ListLanes(); len(lanes) != 1 || lanes[0].LaneID != "orders" {
		t.Fatalf("ListLanes = %+v, want one lane", lanes)
	}
	if count := g.LaneCount(); count != 1 {
		t.Fatalf("LaneCount = %d, want 1", count)
	}
	if limit := g.LaneLimit("orders"); limit != 4 {
		t.Fatalf("LaneLimit = %d, want 4", limit)
	}
}

func TestBindLaneRejectsDuplicateAndOutOfRange(t *testing.T) {
	g := impl.NewDownstreamGate(testGateLimits())
	bindTestLane(t, g, "orders", 4)
	if _, err := g.BindLane("orders", 2); !errors.Is(err, impl.ErrLaneExists) {
		t.Fatalf("duplicate BindLane = %v, want ErrLaneExists", err)
	}
	if _, err := g.BindLane("zero", 0); !errors.Is(err, impl.ErrQuotaRange) {
		t.Fatalf("BindLane with a zero quota = %v, want ErrQuotaRange", err)
	}
	if _, err := g.BindLane("high", testGateLimits().MaxQuota+1); !errors.Is(err, impl.ErrQuotaRange) {
		t.Fatalf("BindLane above the quota ceiling = %v, want ErrQuotaRange", err)
	}
	cfg := testGateLimits()
	cfg.MaxLanes = 1
	capped := impl.NewDownstreamGate(cfg)
	bindTestLane(t, capped, "first", 1)
	if _, err := capped.BindLane("second", 1); !errors.Is(err, impl.ErrLaneCap) {
		t.Fatalf("BindLane beyond the lane cap = %v, want ErrLaneCap", err)
	}
	if count := g.LaneCount(); count != 1 {
		t.Fatalf("LaneCount = %d, want 1", count)
	}
}

func TestReserveAdmitsWithinQuota(t *testing.T) {
	g := impl.NewDownstreamGate(testGateLimits())
	bindTestLane(t, g, "orders", 2)
	first := reserveTestTicket(t, g, "t1", "orders", 100, 1)
	if first.State != impl.TicketAdmitted || first.Lane != "orders" || first.Generation != 1 {
		t.Fatalf("Reserve = %+v, want an admitted ticket on orders", first)
	}
	if first.Position != -1 || first.Deadline != 100 {
		t.Fatalf("Reserve = %+v, want no queue position and the supplied deadline", first)
	}
	reserveTestTicket(t, g, "t2", "orders", 100, 1)
	if got := g.InFlight("orders"); got != 2 {
		t.Fatalf("InFlight = %d, want 2", got)
	}
	lane, ok := g.LaneInfo("orders")
	if !ok || lane.InFlight != 2 || lane.Queued != 0 {
		t.Fatalf("LaneInfo = %+v/%v, want two admitted tickets", lane, ok)
	}
	if stats := g.Stats(); stats.Admitted != 2 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want two admissions", stats)
	}
}

func TestReserveQueuesBeyondQuota(t *testing.T) {
	g := impl.NewDownstreamGate(testGateLimits())
	bindTestLane(t, g, "orders", 2)
	reserveTestTicket(t, g, "t1", "orders", 100, 1)
	reserveTestTicket(t, g, "t2", "orders", 100, 1)
	third := reserveTestTicket(t, g, "t3", "orders", 100, 1)
	if third.State != impl.TicketQueued || third.Position != 0 {
		t.Fatalf("Reserve = %+v, want a queued ticket at position 0", third)
	}
	fourth := reserveTestTicket(t, g, "t4", "orders", 100, 1)
	if fourth.State != impl.TicketQueued || fourth.Position != 1 {
		t.Fatalf("Reserve = %+v, want a queued ticket at position 1", fourth)
	}
	queued := g.Queued("orders")
	if len(queued) != 2 || queued[0].TicketID != "t3" || queued[1].TicketID != "t4" {
		t.Fatalf("Queued = %+v, want t3 then t4", queued)
	}
	lane, ok := g.LaneInfo("orders")
	if !ok || lane.Queued != 2 || lane.InFlight != 2 {
		t.Fatalf("LaneInfo = %+v/%v, want two admitted and two queued", lane, ok)
	}
}

func TestReserveRejectsDuplicateUnknownAndExpired(t *testing.T) {
	g := impl.NewDownstreamGate(testGateLimits())
	bindTestLane(t, g, "orders", 1)
	reserveTestTicket(t, g, "t1", "orders", 100, 1)
	if _, err := g.Reserve("t1", "orders", 100, 1); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("duplicate Reserve = %v, want ErrTicketExists", err)
	}
	if _, err := g.Reserve("t2", "ghost", 100, 1); !errors.Is(err, impl.ErrLaneMissing) {
		t.Fatalf("Reserve on an unknown lane = %v, want ErrLaneMissing", err)
	}
	if _, err := g.Reserve("t3", "orders", 5, 5); !errors.Is(err, impl.ErrDeadlinePassed) {
		t.Fatalf("Reserve at the deadline = %v, want ErrDeadlinePassed", err)
	}
	if got := g.InFlight("orders"); got != 1 {
		t.Fatalf("InFlight = %d, want the rejected tickets absent", got)
	}
	if stats := g.Stats(); stats.Admitted != 1 {
		t.Fatalf("Stats() = %+v, want one admission", stats)
	}
}

func TestPumpDispatchesQueuedTicketsInOrder(t *testing.T) {
	g := impl.NewDownstreamGate(testGateLimits())
	bindTestLane(t, g, "orders", 2)
	reserveTestTicket(t, g, "t1", "orders", 100, 1)
	reserveTestTicket(t, g, "t2", "orders", 100, 1)
	reserveTestTicket(t, g, "t3", "orders", 60, 1)
	reserveTestTicket(t, g, "t4", "orders", 70, 1)
	if _, err := g.Settle("t1", 100); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	admitted, err := g.Pump("orders", 2, 1)
	if err != nil {
		t.Fatalf("Pump: %v", err)
	}
	if len(admitted) != 1 || admitted[0].TicketID != "t3" || admitted[0].State != impl.TicketAdmitted {
		t.Fatalf("Pump = %+v, want only t3 admitted", admitted)
	}
	queued := g.Queued("orders")
	if len(queued) != 1 || queued[0].TicketID != "t4" {
		t.Fatalf("Queued = %+v, want t4 still waiting", queued)
	}
	if got := g.InFlight("orders"); got != 2 {
		t.Fatalf("InFlight = %d, want 2", got)
	}
	if _, err := g.Pump("ghost", 2, 1); !errors.Is(err, impl.ErrLaneMissing) {
		t.Fatalf("Pump on an unknown lane = %v, want ErrLaneMissing", err)
	}
}

func TestSettleSlowSampleShrinksQuota(t *testing.T) {
	g := impl.NewDownstreamGate(testGateLimits())
	bindTestLane(t, g, "orders", 4)
	reserveTestTicket(t, g, "t1", "orders", 100, 1)
	settled, err := g.Settle("t1", 5000)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if settled.State != impl.TicketSettled || settled.LatencyMicros != 5000 {
		t.Fatalf("Settle = %+v, want a settled ticket with its latency", settled)
	}
	if limit := g.LaneLimit("orders"); limit != 3 {
		t.Fatalf("LaneLimit = %d, want 3 after a slow sample", limit)
	}
	if got := g.InFlight("orders"); got != 0 {
		t.Fatalf("InFlight = %d, want the settled ticket released", got)
	}
	if stats := g.Stats(); stats.Settled != 1 || stats.InFlight != 0 {
		t.Fatalf("Stats() = %+v, want one settlement and no in-flight ticket", stats)
	}
}

func TestSettleRejectsUnknownQueuedAndDouble(t *testing.T) {
	g := impl.NewDownstreamGate(testGateLimits())
	bindTestLane(t, g, "orders", 1)
	reserveTestTicket(t, g, "t1", "orders", 100, 1)
	reserveTestTicket(t, g, "t2", "orders", 100, 1)
	if _, err := g.Settle("ghost", 100); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("Settle on an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := g.Settle("t2", 100); !errors.Is(err, impl.ErrTicketState) {
		t.Fatalf("Settle on a queued ticket = %v, want ErrTicketState", err)
	}
	if _, err := g.Settle("t1", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("Settle with a zero latency = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Settle("t1", 500); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := g.Settle("t1", 500); !errors.Is(err, impl.ErrTicketState) {
		t.Fatalf("second Settle = %v, want ErrTicketState", err)
	}
	if stats := g.Stats(); stats.Settled != 1 {
		t.Fatalf("Stats() = %+v, want one settlement", stats)
	}
}

func TestExpireDropsOverdueQueuedTickets(t *testing.T) {
	g := impl.NewDownstreamGate(testGateLimits())
	bindTestLane(t, g, "orders", 2)
	reserveTestTicket(t, g, "t1", "orders", 100, 1)
	reserveTestTicket(t, g, "t2", "orders", 100, 1)
	reserveTestTicket(t, g, "t3", "orders", 10, 1)
	reserveTestTicket(t, g, "t4", "orders", 20, 1)
	expired, err := g.Expire(10)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if expired != 1 {
		t.Fatalf("Expire = %d, want one overdue ticket", expired)
	}
	view, ok := g.TicketInfo("t3")
	if !ok || view.State != impl.TicketExpired {
		t.Fatalf("TicketInfo(t3) = %+v/%v, want the expired ticket", view, ok)
	}
	if queued := g.Queued("orders"); len(queued) != 1 || queued[0].TicketID != "t4" {
		t.Fatalf("Queued = %+v, want only t4", queued)
	}
	fifth := reserveTestTicket(t, g, "t5", "orders", 30, 10)
	if fifth.State != impl.TicketQueued || fifth.Position != 1 {
		t.Fatalf("Reserve after expiry = %+v, want t5 waiting behind t4", fifth)
	}
	if stats := g.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats() = %+v, want one expiration", stats)
	}
}

func TestShiftQuotaRejectsInUseAndOutOfRange(t *testing.T) {
	g := impl.NewDownstreamGate(testGateLimits())
	bindTestLane(t, g, "orders", 4)
	reserveTestTicket(t, g, "t1", "orders", 100, 1)
	reserveTestTicket(t, g, "t2", "orders", 100, 1)
	if _, err := g.ShiftQuota("orders", 1); !errors.Is(err, impl.ErrQuotaInUse) {
		t.Fatalf("ShiftQuota below in-flight = %v, want ErrQuotaInUse", err)
	}
	if _, err := g.ShiftQuota("orders", testGateLimits().MaxQuota+1); !errors.Is(err, impl.ErrQuotaRange) {
		t.Fatalf("ShiftQuota above the ceiling = %v, want ErrQuotaRange", err)
	}
	shifted, err := g.ShiftQuota("orders", 6)
	if err != nil {
		t.Fatalf("ShiftQuota: %v", err)
	}
	if shifted.Lane != "orders" || shifted.From != 4 || shifted.To != 6 || shifted.Reason != impl.ReasonManual {
		t.Fatalf("ShiftQuota = %+v, want 4 to 6 for a manual shift", shifted)
	}
	if limit := g.LaneLimit("orders"); limit != 6 {
		t.Fatalf("LaneLimit = %d, want 6", limit)
	}
	if _, err := g.ShiftQuota("ghost", 2); !errors.Is(err, impl.ErrLaneMissing) {
		t.Fatalf("ShiftQuota on an unknown lane = %v, want ErrLaneMissing", err)
	}
}

func TestLendQuotaAndReclaimLoanAccounting(t *testing.T) {
	g := impl.NewDownstreamGate(testGateLimits())
	bindTestLane(t, g, "idle", 4)
	bindTestLane(t, g, "busy", 4)
	loan, err := g.LendQuota("idle", "busy", 2, 1)
	if err != nil {
		t.Fatalf("LendQuota: %v", err)
	}
	if loan.From != "idle" || loan.To != "busy" || loan.Amount != 2 || loan.Generation != 1 || loan.Outstanding != 2 {
		t.Fatalf("LendQuota = %+v, want two quota lent at generation 1", loan)
	}
	if got := g.LaneLimit("idle"); got != 2 {
		t.Fatalf("LaneLimit(idle) = %d, want 2", got)
	}
	if got := g.LaneLimit("busy"); got != 6 {
		t.Fatalf("LaneLimit(busy) = %d, want 6", got)
	}
	if count := g.OutstandingLoans(); count != 1 {
		t.Fatalf("OutstandingLoans = %d, want 1", count)
	}
	if _, err := g.LendQuota("idle", "busy", 1, 2); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("LendQuota with a stale generation = %v, want ErrStaleGeneration", err)
	}
	if _, err := g.LendQuota("idle", "busy", 3, 1); !errors.Is(err, impl.ErrQuotaRange) {
		t.Fatalf("LendQuota beyond the free quota = %v, want ErrQuotaRange", err)
	}
	reclaimed, err := g.ReclaimLoan("idle", "busy", 1)
	if err != nil {
		t.Fatalf("ReclaimLoan: %v", err)
	}
	if reclaimed.Outstanding != 0 || reclaimed.Amount != 2 {
		t.Fatalf("ReclaimLoan = %+v, want the loan settled", reclaimed)
	}
	if got := g.LaneLimit("busy"); got != 4 {
		t.Fatalf("LaneLimit(busy) after reclaim = %d, want 4", got)
	}
	if count := g.OutstandingLoans(); count != 0 {
		t.Fatalf("OutstandingLoans = %d, want 0", count)
	}
	if _, err := g.ReclaimLoan("idle", "busy", 1); !errors.Is(err, impl.ErrLoanMissing) {
		t.Fatalf("second ReclaimLoan = %v, want ErrLoanMissing", err)
	}
}

func TestQueueCapacityRejectsExcessWaiters(t *testing.T) {
	cfg := testGateLimits()
	cfg.QueueCapacity = 1
	g := impl.NewDownstreamGate(cfg)
	bindTestLane(t, g, "orders", 2)
	reserveTestTicket(t, g, "t1", "orders", 100, 1)
	reserveTestTicket(t, g, "t2", "orders", 100, 1)
	reserveTestTicket(t, g, "t3", "orders", 100, 1)
	if _, err := g.Reserve("t4", "orders", 100, 1); !errors.Is(err, impl.ErrQueueFull) {
		t.Fatalf("Reserve beyond the queue capacity = %v, want ErrQueueFull", err)
	}
	if queued := g.Queued("orders"); len(queued) != 1 || queued[0].TicketID != "t3" {
		t.Fatalf("Queued = %+v, want only t3", queued)
	}
	if stats := g.Stats(); stats.Queued != 1 {
		t.Fatalf("Stats() = %+v, want one queued ticket", stats)
	}
}

func TestExportGateRestoresQueuedTicketsAndLoans(t *testing.T) {
	g := impl.NewDownstreamGate(testGateLimits())
	bindTestLane(t, g, "orders", 1)
	bindTestLane(t, g, "idle", 4)
	bindTestLane(t, g, "busy", 4)
	reserveTestTicket(t, g, "t1", "orders", 100, 1)
	reserveTestTicket(t, g, "t2", "orders", 150, 1)
	if _, err := g.LendQuota("idle", "busy", 1, 1); err != nil {
		t.Fatalf("LendQuota: %v", err)
	}
	data, err := g.ExportGate()
	if err != nil {
		t.Fatalf("ExportGate: %v", err)
	}
	restored := impl.NewDownstreamGate(testGateLimits())
	if err := restored.LoadGate(data); err != nil {
		t.Fatalf("LoadGate: %v", err)
	}
	if count := restored.LaneCount(); count != 3 {
		t.Fatalf("LaneCount after load = %d, want 3", count)
	}
	if got := restored.InFlight("orders"); got != 1 {
		t.Fatalf("InFlight after load = %d, want 1", got)
	}
	queued := restored.Queued("orders")
	if len(queued) != 1 || queued[0].TicketID != "t2" || queued[0].Deadline != 150 {
		t.Fatalf("Queued after load = %+v, want t2 with its deadline", queued)
	}
	if got := restored.LaneLimit("busy"); got != 5 {
		t.Fatalf("LaneLimit(busy) after load = %d, want 5", got)
	}
	if count := restored.OutstandingLoans(); count != 1 {
		t.Fatalf("OutstandingLoans after load = %d, want 1", count)
	}
	if got := restored.TargetLatency(); got != testGateLimits().TargetLatencyMicros {
		t.Fatalf("TargetLatency after load = %d, want %d", got, testGateLimits().TargetLatencyMicros)
	}
}

func TestLoadGateRejectsMalformedPayload(t *testing.T) {
	g := impl.NewDownstreamGate(testGateLimits())
	bindTestLane(t, g, "orders", 2)
	payloads := [][]byte{nil, {}, []byte("{"), []byte("{}"), []byte("null")}
	for i, payload := range payloads {
		if err := g.LoadGate(payload); !errors.Is(err, impl.ErrBadGate) {
			t.Fatalf("LoadGate(payload %d) = %v, want ErrBadGate", i, err)
		}
		if count := g.LaneCount(); count != 1 {
			t.Fatalf("LaneCount after payload %d = %d, want the original lane", i, count)
		}
	}
}

func TestConcurrentDistinctLanesReserveAndSettle(t *testing.T) {
	cfg := testGateLimits()
	cfg.MaxLanes = 8
	g := impl.NewDownstreamGate(cfg)
	lanes := []string{"l1", "l2", "l3", "l4"}
	for _, id := range lanes {
		bindTestLane(t, g, id, 4)
	}
	errs := make([]error, len(lanes))
	var wg sync.WaitGroup
	for i, id := range lanes {
		wg.Add(1)
		go func(index int, lane string) {
			defer wg.Done()
			for n := 0; n < 4; n++ {
				ticket := lane + "-" + string(rune('a'+n))
				if _, err := g.Reserve(ticket, lane, 1000, 1); err != nil {
					errs[index] = err
					return
				}
				if _, err := g.Settle(ticket, 100); err != nil {
					errs[index] = err
					return
				}
			}
		}(i, id)
	}
	wg.Wait()
	for i, id := range lanes {
		if errs[i] != nil {
			t.Fatalf("lane %q: %v", id, errs[i])
		}
		if got := g.InFlight(id); got != 0 {
			t.Fatalf("InFlight(%q) = %d, want 0", id, got)
		}
	}
	if stats := g.Stats(); stats.Settled != 16 || stats.Admitted != 16 {
		t.Fatalf("Stats() = %+v, want sixteen admissions and settlements", stats)
	}
	if count := g.LaneCount(); count != 4 {
		t.Fatalf("LaneCount = %d, want 4", count)
	}
}
