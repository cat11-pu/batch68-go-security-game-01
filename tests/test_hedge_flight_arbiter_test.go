package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-infra-request-hedge-adoption"
)

func testHedgeLimits() impl.HedgeLimits {
	return impl.HedgeLimits{
		MaxFlights:    8,
		MaxLanes:      4,
		MaxHedgeLanes: 2,
		MaxDeadlineMs: 10000,
	}
}

func admitTestFlight(t *testing.T, a *impl.HedgeArbiter, requestID string, deadlineMs int64) impl.FlightView {
	t.Helper()
	flight, err := a.AdmitFlight(requestID, deadlineMs)
	if err != nil {
		t.Fatalf("AdmitFlight(%q) failed: %v", requestID, err)
	}
	return flight
}

func dispatchTestLane(t *testing.T, a *impl.HedgeArbiter, requestID string, hedge bool) impl.LaneView {
	t.Helper()
	lane, err := a.DispatchLane(requestID, hedge)
	if err != nil {
		t.Fatalf("DispatchLane(%q, %v) failed: %v", requestID, hedge, err)
	}
	return lane
}

func answerTestFlight(t *testing.T, a *impl.HedgeArbiter, requestID, laneID string, answer int64) impl.FlightView {
	t.Helper()
	flight, err := a.RecordAnswer(requestID, laneID, answer)
	if err != nil {
		t.Fatalf("RecordAnswer(%q, %q) failed: %v", requestID, laneID, err)
	}
	return flight
}

func TestApplyLimitsReplacesHedgeLimits(t *testing.T) {
	a := impl.NewHedgeArbiter(testHedgeLimits())
	next := impl.HedgeLimits{
		MaxFlights:    12,
		MaxLanes:      5,
		MaxHedgeLanes: 3,
		MaxDeadlineMs: 20000,
	}
	if err := a.ApplyLimits(next); err != nil {
		t.Fatalf("ApplyLimits failed: %v", err)
	}
	if got := a.Limits(); got != next {
		t.Fatalf("Limits() = %+v, want %+v", got, next)
	}
}

func TestApplyLimitsRejectsInvalidHedgeLimits(t *testing.T) {
	a := impl.NewHedgeArbiter(testHedgeLimits())
	cases := []impl.HedgeLimits{
		{MaxFlights: 0, MaxLanes: 2, MaxHedgeLanes: 1, MaxDeadlineMs: 100},
		{MaxFlights: 4, MaxLanes: 0, MaxHedgeLanes: 1, MaxDeadlineMs: 100},
		{MaxFlights: 4, MaxLanes: 2, MaxHedgeLanes: 0, MaxDeadlineMs: 100},
		{MaxFlights: 4, MaxLanes: 2, MaxHedgeLanes: 1, MaxDeadlineMs: 0},
	}
	for i, limits := range cases {
		if err := a.ApplyLimits(limits); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyLimits(%+v) error = %v, want ErrInvalidArgument", i, limits, err)
		}
	}
	if got := a.Limits(); got != testHedgeLimits() {
		t.Fatalf("Limits() = %+v after rejected limits, want the original %+v", got, testHedgeLimits())
	}
}

func TestFreshArbiterStartsEmpty(t *testing.T) {
	a := impl.NewHedgeArbiter(testHedgeLimits())
	if seq := a.Sequence(); seq != 1 {
		t.Fatalf("Sequence() = %d, want 1 for a fresh arbiter", seq)
	}
	if active := a.ActiveFlights(); active != 0 {
		t.Fatalf("ActiveFlights() = %d, want 0", active)
	}
	if ids := a.FlightIDs(); len(ids) != 0 {
		t.Fatalf("FlightIDs() = %+v, want none", ids)
	}
	stats := a.Stats()
	if stats.Flights != 0 || stats.Lanes != 0 || stats.Sealed != 0 {
		t.Fatalf("Stats() = %+v, want empty counters", stats)
	}
}

func TestAdmitFlightRecordsDeadline(t *testing.T) {
	a := impl.NewHedgeArbiter(testHedgeLimits())
	flight := admitTestFlight(t, a, "req-1", 5000)
	if flight.RequestID != "req-1" || flight.Round != 1 || flight.DeadlineMs != 5000 ||
		flight.State != impl.FlightAdmitted || flight.Lanes != 0 {
		t.Fatalf("flight = %+v, want an admitted round-1 flight with a 5000 deadline", flight)
	}
	if flight.Sequence != 1 {
		t.Fatalf("flight sequence = %d, want 1", flight.Sequence)
	}
	stored, ok := a.FlightOf("req-1")
	if !ok || stored.DeadlineMs != 5000 || stored.State != impl.FlightAdmitted {
		t.Fatalf("FlightOf = %+v/%v, want the admitted flight", stored, ok)
	}
	if stats := a.Stats(); stats.Flights != 1 || stats.Admitted != 1 {
		t.Fatalf("stats = %+v, want one admitted flight", stats)
	}
	if active := a.ActiveFlights(); active != 1 {
		t.Fatalf("ActiveFlights() = %d, want 1", active)
	}
}

func TestDispatchPrimaryLaneOpensRace(t *testing.T) {
	a := impl.NewHedgeArbiter(testHedgeLimits())
	admitTestFlight(t, a, "req-2", 4000)
	lane := dispatchTestLane(t, a, "req-2", false)
	if lane.RequestID != "req-2" || lane.Round != 1 || lane.Ordinal != 1 ||
		lane.Hedge || lane.State != impl.LaneLaunched {
		t.Fatalf("lane = %+v, want the first launched primary lane", lane)
	}
	if lane.LaneID == "" {
		t.Fatal("lane id is empty, want a stable identifier")
	}
	flight, ok := a.FlightOf("req-2")
	if !ok || flight.State != impl.FlightRacing || flight.Lanes != 1 {
		t.Fatalf("flight = %+v/%v, want one racing lane", flight, ok)
	}
	lanes := a.LanesOf("req-2")
	if len(lanes) != 1 || lanes[0].LaneID != lane.LaneID {
		t.Fatalf("LanesOf = %+v, want the launched lane", lanes)
	}
	if stored, ok := a.LaneOf(lane.LaneID); !ok || stored.State != impl.LaneLaunched {
		t.Fatalf("LaneOf = %+v/%v, want the launched lane", stored, ok)
	}
	if stats := a.Stats(); stats.Lanes != 1 || stats.Racing != 1 {
		t.Fatalf("stats = %+v, want one lane in one racing flight", stats)
	}
}

func TestAnswerFromHedgeCanWin(t *testing.T) {
	a := impl.NewHedgeArbiter(testHedgeLimits())
	admitTestFlight(t, a, "req-3", 3000)
	primary := dispatchTestLane(t, a, "req-3", false)
	hedge := dispatchTestLane(t, a, "req-3", true)
	if hedge.Ordinal != 2 || !hedge.Hedge {
		t.Fatalf("hedge lane = %+v, want the second hedge lane", hedge)
	}
	flight := answerTestFlight(t, a, "req-3", hedge.LaneID, 120)
	if flight.State != impl.FlightAnswered || flight.AnsweredLane != hedge.LaneID {
		t.Fatalf("flight = %+v, want the answered hedge lane", flight)
	}
	seal, err := a.SealFlight("req-3", hedge.LaneID)
	if err != nil {
		t.Fatalf("SealFlight failed: %v", err)
	}
	if seal.RequestID != "req-3" || seal.LaneID != hedge.LaneID || seal.Round != 1 ||
		seal.Answer != 120 || seal.Forfeited != 1 {
		t.Fatalf("seal = %+v, want the hedge answer with one forfeited lane", seal)
	}
	sealed, ok := a.FlightOf("req-3")
	if !ok || sealed.State != impl.FlightSealed || sealed.SealedLane != hedge.LaneID {
		t.Fatalf("flight = %+v/%v, want the sealed hedge lane", sealed, ok)
	}
	if got := a.SealedLane("req-3"); got != hedge.LaneID {
		t.Fatalf("SealedLane = %q, want %q", got, hedge.LaneID)
	}
	if primaryLane, ok := a.LaneOf(primary.LaneID); !ok || primaryLane.State != impl.LaneForfeited {
		t.Fatalf("primary lane = %+v/%v, want it forfeited", primaryLane, ok)
	}
	if stats := a.Stats(); stats.Sealed != 1 || stats.Forfeited != 1 || stats.Answered != 1 {
		t.Fatalf("stats = %+v, want one seal and one forfeiture", stats)
	}
}

func TestSealForfeitsEveryLosingLane(t *testing.T) {
	a := impl.NewHedgeArbiter(testHedgeLimits())
	admitTestFlight(t, a, "req-4", 3000)
	primary := dispatchTestLane(t, a, "req-4", false)
	hedgeOne := dispatchTestLane(t, a, "req-4", true)
	hedgeTwo := dispatchTestLane(t, a, "req-4", true)
	answerTestFlight(t, a, "req-4", primary.LaneID, 90)
	seal, err := a.SealFlight("req-4", primary.LaneID)
	if err != nil {
		t.Fatalf("SealFlight failed: %v", err)
	}
	if seal.Forfeited != 2 || seal.LaneID != primary.LaneID {
		t.Fatalf("seal = %+v, want the primary answer and two forfeitures", seal)
	}
	for _, laneID := range []string{hedgeOne.LaneID, hedgeTwo.LaneID} {
		lane, ok := a.LaneOf(laneID)
		if !ok || lane.State != impl.LaneForfeited {
			t.Fatalf("lane %q = %+v/%v, want it forfeited", laneID, lane, ok)
		}
	}
	if stats := a.Stats(); stats.Forfeited != 2 || stats.Sealed != 1 {
		t.Fatalf("stats = %+v, want two forfeitures and one seal", stats)
	}
}

func TestAdmitRejectsInvalidAndDuplicate(t *testing.T) {
	a := impl.NewHedgeArbiter(testHedgeLimits())
	if _, err := a.AdmitFlight("", 1000); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty request id error = %v, want ErrInvalidArgument", err)
	}
	if _, err := a.AdmitFlight("req-bad", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero deadline error = %v, want ErrInvalidArgument", err)
	}
	if _, err := a.AdmitFlight("req-bad", -1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative deadline error = %v, want ErrInvalidArgument", err)
	}
	if _, err := a.AdmitFlight("req-bad", 20000); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("over max deadline error = %v, want ErrInvalidArgument", err)
	}
	admitTestFlight(t, a, "req-dup", 1000)
	if _, err := a.AdmitFlight("req-dup", 1000); !errors.Is(err, impl.ErrFlightExists) {
		t.Fatalf("duplicate admit error = %v, want ErrFlightExists", err)
	}
	if stats := a.Stats(); stats.Flights != 1 || stats.Admitted != 1 {
		t.Fatalf("stats = %+v, want the single admitted flight", stats)
	}
}

func TestDispatchRejectsHedgeBeforePrimary(t *testing.T) {
	a := impl.NewHedgeArbiter(testHedgeLimits())
	admitTestFlight(t, a, "req-5", 2000)
	if _, err := a.DispatchLane("req-5", true); !errors.Is(err, impl.ErrPrimaryPending) {
		t.Fatalf("hedge before primary error = %v, want ErrPrimaryPending", err)
	}
	flight, ok := a.FlightOf("req-5")
	if !ok || flight.State != impl.FlightAdmitted || flight.Lanes != 0 {
		t.Fatalf("flight = %+v/%v, want the untouched admitted flight", flight, ok)
	}
	primary := dispatchTestLane(t, a, "req-5", false)
	if primary.Ordinal != 1 || primary.Hedge {
		t.Fatalf("primary lane = %+v, want the first primary lane", primary)
	}
}

func TestRecordAnswerRejectsSecondAnswer(t *testing.T) {
	a := impl.NewHedgeArbiter(testHedgeLimits())
	admitTestFlight(t, a, "req-6", 2000)
	primary := dispatchTestLane(t, a, "req-6", false)
	hedge := dispatchTestLane(t, a, "req-6", true)
	answerTestFlight(t, a, "req-6", primary.LaneID, 100)
	if _, err := a.RecordAnswer("req-6", hedge.LaneID, 80); !errors.Is(err, impl.ErrAnswerTaken) {
		t.Fatalf("second answer error = %v, want ErrAnswerTaken", err)
	}
	flight, ok := a.FlightOf("req-6")
	if !ok || flight.AnsweredLane != primary.LaneID {
		t.Fatalf("flight = %+v/%v, want the first answer kept", flight, ok)
	}
	if stats := a.Stats(); stats.Answered != 1 {
		t.Fatalf("stats = %+v, want exactly one recorded answer", stats)
	}
}

func TestExpireStalesLanesAndReopenAdvancesRound(t *testing.T) {
	a := impl.NewHedgeArbiter(testHedgeLimits())
	admitTestFlight(t, a, "req-7", 2000)
	primary := dispatchTestLane(t, a, "req-7", false)
	hedge := dispatchTestLane(t, a, "req-7", true)
	admitTestFlight(t, a, "req-active", 2000)
	if _, err := a.ReopenFlight("req-active", 3000); !errors.Is(err, impl.ErrFlightActive) {
		t.Fatalf("reopen of an active flight error = %v, want ErrFlightActive", err)
	}
	expired, err := a.ExpireFlight("req-7")
	if err != nil {
		t.Fatalf("ExpireFlight failed: %v", err)
	}
	if expired.State != impl.FlightExpired {
		t.Fatalf("flight = %+v, want the expired state", expired)
	}
	if stats := a.Stats(); stats.Expired != 1 || stats.Stale != 2 {
		t.Fatalf("stats = %+v, want one expiry and two stale lanes", stats)
	}
	for _, laneID := range []string{primary.LaneID, hedge.LaneID} {
		if lane, ok := a.LaneOf(laneID); !ok || lane.State != impl.LaneStale {
			t.Fatalf("lane %q = %+v/%v, want it stale", laneID, lane, ok)
		}
	}
	reopened, err := a.ReopenFlight("req-7", 4000)
	if err != nil {
		t.Fatalf("ReopenFlight failed: %v", err)
	}
	if reopened.Round != 2 || reopened.State != impl.FlightAdmitted || reopened.Lanes != 0 ||
		reopened.DeadlineMs != 4000 {
		t.Fatalf("reopened flight = %+v, want round 2 admitted with a 4000 deadline", reopened)
	}
	if _, err := a.RecordAnswer("req-7", primary.LaneID, 50); !errors.Is(err, impl.ErrStaleLane) {
		t.Fatalf("answer from the stale round error = %v, want ErrStaleLane", err)
	}
	lane := dispatchTestLane(t, a, "req-7", false)
	if lane.Round != 2 || lane.Ordinal != 1 {
		t.Fatalf("new lane = %+v, want the first lane of round 2", lane)
	}
	if lanes := a.LanesOf("req-7"); len(lanes) != 3 {
		t.Fatalf("LanesOf = %d lanes, want the two stale lanes and the new one", len(lanes))
	}
}

func TestSealedFlightRejectsFurtherWork(t *testing.T) {
	a := impl.NewHedgeArbiter(testHedgeLimits())
	admitTestFlight(t, a, "req-8", 2000)
	primary := dispatchTestLane(t, a, "req-8", false)
	hedge := dispatchTestLane(t, a, "req-8", true)
	answerTestFlight(t, a, "req-8", primary.LaneID, 70)
	if _, err := a.SealFlight("req-8", primary.LaneID); err != nil {
		t.Fatalf("SealFlight failed: %v", err)
	}
	if _, err := a.DispatchLane("req-8", true); !errors.Is(err, impl.ErrFlightSealed) {
		t.Fatalf("dispatch after seal error = %v, want ErrFlightSealed", err)
	}
	if _, err := a.RecordAnswer("req-8", hedge.LaneID, 60); !errors.Is(err, impl.ErrFlightSealed) {
		t.Fatalf("answer after seal error = %v, want ErrFlightSealed", err)
	}
	if _, err := a.ExpireFlight("req-8"); !errors.Is(err, impl.ErrFlightSealed) {
		t.Fatalf("expire after seal error = %v, want ErrFlightSealed", err)
	}
	released, err := a.ReleaseFlight("req-8")
	if err != nil {
		t.Fatalf("ReleaseFlight failed: %v", err)
	}
	if released.State != impl.FlightReleased {
		t.Fatalf("released flight = %+v, want the released state", released)
	}
	if _, err := a.ReleaseFlight("req-8"); !errors.Is(err, impl.ErrFlightReleased) {
		t.Fatalf("second release error = %v, want ErrFlightReleased", err)
	}
	if _, err := a.DispatchLane("req-8", false); !errors.Is(err, impl.ErrFlightReleased) {
		t.Fatalf("dispatch after release error = %v, want ErrFlightReleased", err)
	}
	if _, err := a.RecordAnswer("req-8", primary.LaneID, 10); !errors.Is(err, impl.ErrFlightReleased) {
		t.Fatalf("answer after release error = %v, want ErrFlightReleased", err)
	}
	if stats := a.Stats(); stats.Released != 1 {
		t.Fatalf("stats = %+v, want one released flight", stats)
	}
}

func TestFlightCapEnforced(t *testing.T) {
	limits := testHedgeLimits()
	limits.MaxFlights = 2
	a := impl.NewHedgeArbiter(limits)
	admitTestFlight(t, a, "req-cap-1", 1000)
	admitTestFlight(t, a, "req-cap-2", 1000)
	if _, err := a.AdmitFlight("req-cap-3", 1000); !errors.Is(err, impl.ErrFlightCap) {
		t.Fatalf("over flight capacity error = %v, want ErrFlightCap", err)
	}
	if _, err := a.ExpireFlight("req-cap-1"); err != nil {
		t.Fatalf("ExpireFlight failed: %v", err)
	}
	if _, err := a.AdmitFlight("req-cap-3", 1000); err != nil {
		t.Fatalf("AdmitFlight after expiry failed: %v", err)
	}
	if active := a.ActiveFlights(); active != 2 {
		t.Fatalf("ActiveFlights() = %d, want 2", active)
	}
	if stats := a.Stats(); stats.Admitted != 3 || stats.Expired != 1 {
		t.Fatalf("stats = %+v, want three admissions and one expiry", stats)
	}
}

func TestLaneCapsEnforced(t *testing.T) {
	limits := testHedgeLimits()
	limits.MaxLanes = 3
	limits.MaxHedgeLanes = 1
	a := impl.NewHedgeArbiter(limits)
	admitTestFlight(t, a, "req-lane", 3000)
	primary := dispatchTestLane(t, a, "req-lane", false)
	hedgeOne := dispatchTestLane(t, a, "req-lane", true)
	if _, err := a.DispatchLane("req-lane", true); !errors.Is(err, impl.ErrHedgeCap) {
		t.Fatalf("over hedge budget error = %v, want ErrHedgeCap", err)
	}
	if _, err := a.ForfeitLane("req-lane", hedgeOne.LaneID); err != nil {
		t.Fatalf("ForfeitLane failed: %v", err)
	}
	hedgeTwo := dispatchTestLane(t, a, "req-lane", true)
	if hedgeTwo.Ordinal != 3 {
		t.Fatalf("replacement hedge = %+v, want ordinal 3", hedgeTwo)
	}
	if _, err := a.DispatchLane("req-lane", true); !errors.Is(err, impl.ErrLaneCap) {
		t.Fatalf("over total lane cap error = %v, want ErrLaneCap", err)
	}
	answerTestFlight(t, a, "req-lane", primary.LaneID, 40)
	if _, err := a.DispatchLane("req-lane", true); !errors.Is(err, impl.ErrFlightAnswered) {
		t.Fatalf("dispatch after answer error = %v, want ErrFlightAnswered", err)
	}
	if stats := a.Stats(); stats.Lanes != 3 {
		t.Fatalf("stats = %+v, want three lanes opened in the round", stats)
	}
}

func TestExportFlightsRoundTrips(t *testing.T) {
	a := impl.NewHedgeArbiter(testHedgeLimits())
	admitTestFlight(t, a, "req-a", 5000)
	primary := dispatchTestLane(t, a, "req-a", false)
	hedge := dispatchTestLane(t, a, "req-a", true)
	answerTestFlight(t, a, "req-a", primary.LaneID, 250)
	if _, err := a.SealFlight("req-a", primary.LaneID); err != nil {
		t.Fatalf("SealFlight failed: %v", err)
	}
	admitTestFlight(t, a, "req-b", 4000)
	oldLane := dispatchTestLane(t, a, "req-b", false)
	if _, err := a.ExpireFlight("req-b"); err != nil {
		t.Fatalf("ExpireFlight failed: %v", err)
	}
	if _, err := a.ReopenFlight("req-b", 4500); err != nil {
		t.Fatalf("ReopenFlight failed: %v", err)
	}
	newLane := dispatchTestLane(t, a, "req-b", false)
	seq := a.Sequence()
	data, err := a.ExportFlights()
	if err != nil {
		t.Fatalf("ExportFlights failed: %v", err)
	}
	restored := impl.NewHedgeArbiter(testHedgeLimits())
	if err := restored.LoadFlights(data); err != nil {
		t.Fatalf("LoadFlights failed: %v", err)
	}
	if got := restored.Sequence(); got != seq {
		t.Fatalf("restored sequence = %d, want %d", got, seq)
	}
	flightA, ok := restored.FlightOf("req-a")
	if !ok || flightA.State != impl.FlightSealed || flightA.SealedLane != primary.LaneID ||
		flightA.Round != 1 || flightA.DeadlineMs != 5000 {
		t.Fatalf("restored flight A = %+v/%v, want the sealed primary answer", flightA, ok)
	}
	if lane, ok := restored.LaneOf(hedge.LaneID); !ok || lane.State != impl.LaneForfeited {
		t.Fatalf("restored hedge lane = %+v/%v, want it forfeited", lane, ok)
	}
	flightB, ok := restored.FlightOf("req-b")
	if !ok || flightB.Round != 2 || flightB.DeadlineMs != 4500 || flightB.Lanes != 1 {
		t.Fatalf("restored flight B = %+v/%v, want the reopened round 2", flightB, ok)
	}
	if lane, ok := restored.LaneOf(oldLane.LaneID); !ok || lane.State != impl.LaneStale {
		t.Fatalf("restored old lane = %+v/%v, want it stale", lane, ok)
	}
	if lane, ok := restored.LaneOf(newLane.LaneID); !ok || lane.State != impl.LaneLaunched {
		t.Fatalf("restored new lane = %+v/%v, want it launched", lane, ok)
	}
	if _, err := restored.RecordAnswer("req-b", oldLane.LaneID, 30); !errors.Is(err, impl.ErrStaleLane) {
		t.Fatalf("stale answer after load error = %v, want ErrStaleLane", err)
	}
	if _, err := restored.RecordAnswer("req-a", hedge.LaneID, 20); !errors.Is(err, impl.ErrFlightSealed) {
		t.Fatalf("sealed answer after load error = %v, want ErrFlightSealed", err)
	}
	if stats := restored.Stats(); stats.Sealed != 1 || stats.Expired != 1 || stats.Stale != 1 {
		t.Fatalf("restored stats = %+v, want the carried counters", stats)
	}
}

func TestLoadFlightsRejectsMalformedExport(t *testing.T) {
	a := impl.NewHedgeArbiter(testHedgeLimits())
	admitTestFlight(t, a, "req-v", 2000)
	dispatchTestLane(t, a, "req-v", false)
	data, err := a.ExportFlights()
	if err != nil {
		t.Fatalf("ExportFlights failed: %v", err)
	}
	if err := a.LoadFlights(nil); !errors.Is(err, impl.ErrBadExport) {
		t.Fatalf("nil export error = %v, want ErrBadExport", err)
	}
	if err := a.LoadFlights(data[:len(data)/2]); !errors.Is(err, impl.ErrBadExport) {
		t.Fatalf("truncated export error = %v, want ErrBadExport", err)
	}
	if err := a.LoadFlights([]byte("{not-a-flight-export")); !errors.Is(err, impl.ErrBadExport) {
		t.Fatalf("garbage export error = %v, want ErrBadExport", err)
	}
	flight, ok := a.FlightOf("req-v")
	if !ok || flight.State != impl.FlightRacing || flight.DeadlineMs != 2000 {
		t.Fatalf("flight after rejected loads = %+v/%v, want the untouched racing flight", flight, ok)
	}
	if stats := a.Stats(); stats.Flights != 1 || stats.Lanes != 1 {
		t.Fatalf("stats = %+v, want the untouched counters", stats)
	}
}

func TestConcurrentDistinctFlightsSeal(t *testing.T) {
	limits := testHedgeLimits()
	limits.MaxFlights = 16
	a := impl.NewHedgeArbiter(limits)
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			id := fmt.Sprintf("req-c%02d", i)
			if _, err := a.AdmitFlight(id, 3000); err != nil {
				errs[i] = err
				return
			}
			lane, err := a.DispatchLane(id, false)
			if err != nil {
				errs[i] = err
				return
			}
			if _, err := a.RecordAnswer(id, lane.LaneID, int64(i)); err != nil {
				errs[i] = err
				return
			}
			_, errs[i] = a.SealFlight(id, lane.LaneID)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("flight %d failed: %v", i, err)
		}
	}
	if ids := a.FlightIDs(); len(ids) != workers {
		t.Fatalf("FlightIDs = %d, want %d", len(ids), workers)
	}
	if active := a.ActiveFlights(); active != 0 {
		t.Fatalf("ActiveFlights() = %d, want 0 after every flight sealed", active)
	}
	if stats := a.Stats(); stats.Sealed != workers || stats.Lanes != workers {
		t.Fatalf("stats = %+v, want %d sealed flights and lanes", stats, workers)
	}
	for i := 0; i < workers; i++ {
		flight, ok := a.FlightOf(fmt.Sprintf("req-c%02d", i))
		if !ok || flight.State != impl.FlightSealed {
			t.Fatalf("flight %d = %+v/%v, want sealed", i, flight, ok)
		}
	}
}
