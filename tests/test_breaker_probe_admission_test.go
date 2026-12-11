package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch69-go-infra-breaker-probe-admission"
)

func testGuardLimits() impl.GuardLimits {
	return impl.GuardLimits{
		MaxRoutes:       32,
		WindowSlots:     8,
		MinSamples:      4,
		FailureRate:     50,
		Cooldown:        1000,
		ProbeSlots:      2,
		MaxActiveProbes: 8,
	}
}

func mustBind(t *testing.T, g *impl.RouteGuard, routeID string, now int64) impl.RouteView {
	t.Helper()
	view, err := g.BindRoute(routeID, now)
	if err != nil {
		t.Fatalf("BindRoute(%q,%d): %v", routeID, now, err)
	}
	return view
}

func mustObserve(t *testing.T, g *impl.RouteGuard, routeID string, healthy bool, now int64) impl.RouteView {
	t.Helper()
	view, err := g.Observe(routeID, healthy, now)
	if err != nil {
		t.Fatalf("Observe(%q,%v,%d): %v", routeID, healthy, now, err)
	}
	return view
}

func mustForceTrip(t *testing.T, g *impl.RouteGuard, routeID string, now int64) impl.RouteView {
	t.Helper()
	view, err := g.ForceTrip(routeID, now)
	if err != nil {
		t.Fatalf("ForceTrip(%q,%d): %v", routeID, now, err)
	}
	return view
}

func mustAdmit(t *testing.T, g *impl.RouteGuard, routeID string, now int64) impl.Admission {
	t.Helper()
	admission, err := g.Admit(routeID, now)
	if err != nil {
		t.Fatalf("Admit(%q,%d): %v", routeID, now, err)
	}
	return admission
}

func mustOpenRound(t *testing.T, g *impl.RouteGuard, routeID string, now int64) []impl.ProbeView {
	t.Helper()
	probes, err := g.OpenProbeRound(routeID, now)
	if err != nil {
		t.Fatalf("OpenProbeRound(%q,%d): %v", routeID, now, err)
	}
	return probes
}

func mustSettle(t *testing.T, g *impl.RouteGuard, probeID string, healthy bool, now int64) impl.RouteView {
	t.Helper()
	view, err := g.SettleProbe(probeID, healthy, now)
	if err != nil {
		t.Fatalf("SettleProbe(%q,%v,%d): %v", probeID, healthy, now, err)
	}
	return view
}

func TestApplyLimitsAdoptsGuardBounds(t *testing.T) {
	g := impl.NewRouteGuard(testGuardLimits())
	want := impl.GuardLimits{
		MaxRoutes:       48,
		WindowSlots:     12,
		MinSamples:      5,
		FailureRate:     60,
		Cooldown:        1500,
		ProbeSlots:      3,
		MaxActiveProbes: 9,
	}
	if err := g.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := g.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want the applied %+v", got, want)
	}
	bad := want
	bad.FailureRate = 0
	if err := g.ApplyLimits(bad); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyLimits with a zero failure rate = %v, want ErrInvalidArgument", err)
	}
	if got := g.Limits(); got != want {
		t.Fatalf("Limits() after a rejected ApplyLimits = %+v, want the previous %+v", got, want)
	}
}

func TestApplyLimitsRejectsInvalidBounds(t *testing.T) {
	g := impl.NewRouteGuard(testGuardLimits())
	original := testGuardLimits()
	cases := []impl.GuardLimits{
		{MaxRoutes: 0, WindowSlots: 8, MinSamples: 4, FailureRate: 50, Cooldown: 1000, ProbeSlots: 2, MaxActiveProbes: 8},
		{MaxRoutes: 8, WindowSlots: 0, MinSamples: 4, FailureRate: 50, Cooldown: 1000, ProbeSlots: 2, MaxActiveProbes: 8},
		{MaxRoutes: 8, WindowSlots: 4, MinSamples: 5, FailureRate: 50, Cooldown: 1000, ProbeSlots: 2, MaxActiveProbes: 8},
		{MaxRoutes: 8, WindowSlots: 8, MinSamples: 4, FailureRate: 50, Cooldown: 0, ProbeSlots: 2, MaxActiveProbes: 8},
		{MaxRoutes: 8, WindowSlots: 8, MinSamples: 4, FailureRate: 50, Cooldown: 1000, ProbeSlots: 0, MaxActiveProbes: 8},
		{MaxRoutes: 8, WindowSlots: 8, MinSamples: 4, FailureRate: 50, Cooldown: 1000, ProbeSlots: 2, MaxActiveProbes: 0},
	}
	for _, limits := range cases {
		if err := g.ApplyLimits(limits); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("ApplyLimits(%+v) = %v, want ErrInvalidArgument", limits, err)
		}
	}
	if got := g.Limits(); got != original {
		t.Fatalf("Limits() = %+v, want the constructor bounds %+v", got, original)
	}
}

func TestNewGuardStartsEmpty(t *testing.T) {
	g := impl.NewRouteGuard(testGuardLimits())
	if list := g.RouteIDs(); len(list) != 0 {
		t.Fatalf("RouteIDs() = %v, want empty", list)
	}
	if _, ok := g.RouteOf("ghost"); ok {
		t.Fatal("RouteOf reports a route in a new guard")
	}
	if _, ok := g.ProbeOf("ghost"); ok {
		t.Fatal("ProbeOf reports a probe in a new guard")
	}
	if got := g.StateOf("ghost"); got != "" {
		t.Fatalf("StateOf(ghost) = %q, want empty", got)
	}
	if got := g.TrippedCount(); got != 0 {
		t.Fatalf("TrippedCount() = %d, want 0", got)
	}
	if got := g.ProbingCount(); got != 0 {
		t.Fatalf("ProbingCount() = %d, want 0", got)
	}
	if stats := g.Stats(); stats.Routes != 0 || stats.Issued != 0 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want an empty guard", stats)
	}
	if _, err := g.BindRoute("", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("BindRoute with an empty id = %v, want ErrInvalidArgument", err)
	}
}

func TestBindRouteServesAndKeepsWindow(t *testing.T) {
	g := impl.NewRouteGuard(testGuardLimits())
	view := mustBind(t, g, "payments", 100)
	if view.RouteID != "payments" || view.State != impl.RouteServing || view.Epoch != 1 {
		t.Fatalf("BindRoute = %+v, want a first-epoch serving route", view)
	}
	if view.Samples != 0 || view.Failures != 0 || view.RoundID != "" || view.TrippedAt != 0 {
		t.Fatalf("BindRoute = %+v, want a clean route", view)
	}
	mustObserve(t, g, "payments", true, 200)
	afterFailure := mustObserve(t, g, "payments", false, 300)
	if afterFailure.Samples != 2 || afterFailure.Failures != 1 || afterFailure.State != impl.RouteServing {
		t.Fatalf("Observe = %+v, want two samples and one failure below the minimum", afterFailure)
	}
	stored, ok := g.RouteOf("payments")
	if !ok || stored != afterFailure {
		t.Fatalf("RouteOf = %+v/%v, want %+v", stored, ok, afterFailure)
	}
	if got := g.StateOf("payments"); got != impl.RouteServing {
		t.Fatalf("StateOf = %q, want %q", got, impl.RouteServing)
	}
	if got := g.EpochOf("payments"); got != 1 {
		t.Fatalf("EpochOf = %d, want 1", got)
	}
	if samples, failures := g.WindowOf("payments"); samples != 2 || failures != 1 {
		t.Fatalf("WindowOf = %d/%d, want 2/1", samples, failures)
	}
	if stats := g.Stats(); stats.Routes != 1 || stats.Serving != 1 || stats.Tripped != 0 {
		t.Fatalf("Stats() = %+v, want one serving route", stats)
	}
}

func TestFailureRateTripsRoute(t *testing.T) {
	g := impl.NewRouteGuard(testGuardLimits())
	mustBind(t, g, "payments", 10)
	mustObserve(t, g, "payments", false, 20)
	mustObserve(t, g, "payments", false, 30)
	mustObserve(t, g, "payments", true, 40)
	tripped := mustObserve(t, g, "payments", false, 50)
	if tripped.State != impl.RouteTripped {
		t.Fatalf("Observe = %+v, want the route tripped at the failure rate", tripped)
	}
	if tripped.Epoch != 2 || tripped.TrippedAt != 50 || tripped.Samples != 4 || tripped.Failures != 3 {
		t.Fatalf("tripped route = %+v, want epoch 2, tripped at 50, 4 samples and 3 failures", tripped)
	}
	if tripped.RoundID != "" {
		t.Fatalf("tripped route round = %q, want no open round", tripped.RoundID)
	}
	if got := g.TrippedCount(); got != 1 {
		t.Fatalf("TrippedCount() = %d, want 1", got)
	}
	if stats := g.Stats(); stats.Tripped != 1 || stats.Serving != 0 {
		t.Fatalf("Stats() = %+v, want one tripped route", stats)
	}
}

func TestCooldownProbeRoundClosesAfterHealthyPair(t *testing.T) {
	g := impl.NewRouteGuard(testGuardLimits())
	mustBind(t, g, "payments", 100)
	tripped := mustForceTrip(t, g, "payments", 1000)
	if tripped.State != impl.RouteTripped || tripped.Epoch != 2 || tripped.TrippedAt != 1000 {
		t.Fatalf("ForceTrip = %+v, want a second-epoch route tripped at 1000", tripped)
	}
	first := mustAdmit(t, g, "payments", 2000)
	if !first.Allowed || first.Reason != impl.ReasonProbe || first.ProbeID == "" || first.RoundID == "" || first.Epoch != 2 {
		t.Fatalf("first Admit = %+v, want a probe admission at the cooldown boundary", first)
	}
	second := mustAdmit(t, g, "payments", 2001)
	if !second.Allowed || second.Reason != impl.ReasonProbe || second.RoundID != first.RoundID || second.ProbeID == first.ProbeID {
		t.Fatalf("second Admit = %+v, want the other slot of the same round", second)
	}
	third, err := g.Admit("payments", 2002)
	if err != nil {
		t.Fatalf("third Admit: %v", err)
	}
	if third.Allowed || third.Reason != impl.ReasonRoundBusy {
		t.Fatalf("third Admit = %+v, want a round-busy rejection", third)
	}
	probing := mustSettle(t, g, first.ProbeID, true, 2010)
	if probing.State != impl.RouteProbing || probing.Epoch != 2 {
		t.Fatalf("first SettleProbe = %+v, want the route still probing", probing)
	}
	serving := mustSettle(t, g, second.ProbeID, true, 2011)
	if serving.State != impl.RouteServing || serving.Epoch != 3 || serving.RoundID != "" {
		t.Fatalf("second SettleProbe = %+v, want a third-epoch serving route", serving)
	}
	for _, probe := range g.RoundProbes("payments") {
		if probe.State != impl.ProbeHealthy {
			t.Fatalf("RoundProbes = %+v, want every slot healthy", probe)
		}
	}
	if stats := g.Stats(); stats.Healthy != 2 || (stats.Faulty != 0) || stats.Issued != 2 {
		t.Fatalf("Stats() = %+v, want two healthy probes", stats)
	}
}

func TestFaultyProbeRetripsRoute(t *testing.T) {
	g := impl.NewRouteGuard(testGuardLimits())
	mustBind(t, g, "payments", 10)
	mustForceTrip(t, g, "payments", 100)
	probes := mustOpenRound(t, g, "payments", 200)
	if len(probes) != 2 {
		t.Fatalf("OpenProbeRound returned %d probes, want 2", len(probes))
	}
	tripped := mustSettle(t, g, probes[0].ProbeID, false, 201)
	if tripped.State != impl.RouteTripped || tripped.Epoch != 3 || tripped.TrippedAt != 201 {
		t.Fatalf("SettleProbe(faulty) = %+v, want a third-epoch route tripped at 201", tripped)
	}
	if _, err := g.SettleProbe(probes[1].ProbeID, true, 202); !errors.Is(err, impl.ErrStaleProbe) {
		t.Fatalf("SettleProbe after the round closed = %v, want ErrStaleProbe", err)
	}
	if got := g.ProbingCount(); got != 0 {
		t.Fatalf("ProbingCount() = %d, want 0", got)
	}
	if stats := g.Stats(); stats.Faulty != 1 || stats.Healthy != 0 {
		t.Fatalf("Stats() = %+v, want one faulty probe", stats)
	}
}

func TestAdmitDuringCooldownRejected(t *testing.T) {
	g := impl.NewRouteGuard(testGuardLimits())
	mustBind(t, g, "payments", 10)
	mustForceTrip(t, g, "payments", 1000)
	admission := mustAdmit(t, g, "payments", 1500)
	if admission.Allowed || admission.Reason != impl.ReasonCooling {
		t.Fatalf("Admit during cooldown = %+v, want a cooling rejection", admission)
	}
	if admission.ProbeID != "" || admission.RoundID != "" || admission.Epoch != 2 {
		t.Fatalf("Admit during cooldown = %+v, want no probe and the tripped epoch", admission)
	}
	if got := g.ProbingCount(); got != 0 {
		t.Fatalf("ProbingCount() = %d, want no probe round", got)
	}
	if stats := g.Stats(); stats.Rejected != 1 || stats.Allowed != 0 {
		t.Fatalf("Stats() = %+v, want one rejected admission", stats)
	}
}

func TestObserveRejectedWhileProbing(t *testing.T) {
	g := impl.NewRouteGuard(testGuardLimits())
	mustBind(t, g, "payments", 10)
	mustForceTrip(t, g, "payments", 100)
	mustOpenRound(t, g, "payments", 200)
	if _, err := g.Observe("payments", true, 210); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("Observe while probing = %v, want ErrStateConflict", err)
	}
	if samples, failures := g.WindowOf("payments"); samples != 0 || failures != 0 {
		t.Fatalf("WindowOf = %d/%d, want the rejected observation to leave the window empty", samples, failures)
	}
	if got := g.ProbingCount(); got != 1 {
		t.Fatalf("ProbingCount() = %d, want the open round to remain", got)
	}
}

func TestProbeRoundSlotCapRejectsExtraAdmission(t *testing.T) {
	g := impl.NewRouteGuard(testGuardLimits())
	mustBind(t, g, "payments", 10)
	mustForceTrip(t, g, "payments", 10)
	probes := mustOpenRound(t, g, "payments", 20)
	if len(probes) != 2 {
		t.Fatalf("OpenProbeRound returned %d probes, want the configured 2 slots", len(probes))
	}
	admission := mustAdmit(t, g, "payments", 21)
	if admission.Allowed || admission.Reason != impl.ReasonRoundBusy {
		t.Fatalf("Admit after every slot was issued = %+v, want a round-busy rejection", admission)
	}
	if _, err := g.OpenProbeRound("payments", 22); !errors.Is(err, impl.ErrRoundBusy) {
		t.Fatalf("second OpenProbeRound = %v, want ErrRoundBusy", err)
	}
	if stats := g.Stats(); stats.Issued != 2 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want two issued probes and one rejection", stats)
	}
}

func TestSettleRejectsStaleAndClosedProbe(t *testing.T) {
	g := impl.NewRouteGuard(testGuardLimits())
	mustBind(t, g, "payments", 10)
	mustForceTrip(t, g, "payments", 10)
	probes := mustOpenRound(t, g, "payments", 20)
	if _, err := g.SettleProbe("ghost", true, 30); !errors.Is(err, impl.ErrProbeNotFound) {
		t.Fatalf("SettleProbe on an unknown probe = %v, want ErrProbeNotFound", err)
	}
	mustSettle(t, g, probes[0].ProbeID, true, 30)
	if _, err := g.SettleProbe(probes[0].ProbeID, true, 31); !errors.Is(err, impl.ErrProbeClosed) {
		t.Fatalf("second SettleProbe = %v, want ErrProbeClosed", err)
	}
	mustForceTrip(t, g, "payments", 40)
	if _, err := g.SettleProbe(probes[1].ProbeID, true, 50); !errors.Is(err, impl.ErrStaleProbe) {
		t.Fatalf("SettleProbe from a closed round = %v, want ErrStaleProbe", err)
	}
	if stats := g.Stats(); stats.Healthy != 1 {
		t.Fatalf("Stats() = %+v, want exactly one healthy probe", stats)
	}
}

func TestRouteAndProbeQuotas(t *testing.T) {
	limits := testGuardLimits()
	limits.MaxRoutes = 1
	limits.MaxActiveProbes = 1
	g := impl.NewRouteGuard(limits)
	mustBind(t, g, "payments", 10)
	if _, err := g.BindRoute("orders", 11); !errors.Is(err, impl.ErrRouteCap) {
		t.Fatalf("BindRoute over the route cap = %v, want ErrRouteCap", err)
	}
	mustForceTrip(t, g, "payments", 100)
	if _, err := g.OpenProbeRound("payments", 200); !errors.Is(err, impl.ErrProbeCap) {
		t.Fatalf("OpenProbeRound over the active probe cap = %v, want ErrProbeCap", err)
	}
	if _, err := g.UnbindRoute("ghost", 210); !errors.Is(err, impl.ErrRouteNotFound) {
		t.Fatalf("UnbindRoute on an unknown route = %v, want ErrRouteNotFound", err)
	}

	second := impl.NewRouteGuard(testGuardLimits())
	mustBind(t, second, "inventory", 10)
	mustForceTrip(t, second, "inventory", 100)
	mustOpenRound(t, second, "inventory", 200)
	if _, err := second.UnbindRoute("inventory", 210); !errors.Is(err, impl.ErrRouteBusy) {
		t.Fatalf("UnbindRoute with an unsettled round = %v, want ErrRouteBusy", err)
	}
	if got := second.StateOf("inventory"); got != impl.RouteProbing {
		t.Fatalf("StateOf = %q, want the probing route to remain", got)
	}
}

func TestWideAdmissionBudget(t *testing.T) {
	const total = 80000
	limits := impl.GuardLimits{
		MaxRoutes:       total,
		WindowSlots:     24,
		MinSamples:      4,
		FailureRate:     50,
		Cooldown:        1000,
		ProbeSlots:      2,
		MaxActiveProbes: 8,
	}
	g := impl.NewRouteGuard(limits)
	for i := 0; i < total; i++ {
		routeID := fmt.Sprintf("route-%06d", i)
		if _, err := g.BindRoute(routeID, 0); err != nil {
			t.Fatalf("BindRoute(%q) at %d: %v", routeID, i, err)
		}
	}
	durations := make([]time.Duration, 0, total)
	for i := 0; i < total; i++ {
		routeID := fmt.Sprintf("route-%06d", i)
		start := time.Now()
		admission, err := g.Admit(routeID, 100)
		if err != nil {
			t.Fatalf("Admit(%q) at %d: %v", routeID, i, err)
		}
		durations = append(durations, time.Since(start))
		if !admission.Allowed || admission.Reason != impl.ReasonServing {
			t.Fatalf("Admit(%q) = %+v, want a serving admission", routeID, admission)
		}
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p99 := durations[len(durations)*99/100]
	if p99 > 320*time.Microsecond {
		t.Fatalf("admission p99 = %v, want <= 320us", p99)
	}
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	if stats.HeapAlloc > 96<<20 {
		t.Fatalf("heap = %d bytes, want <= 96MB for 80000 routes", stats.HeapAlloc)
	}
	if got := g.Stats().Routes; got != total {
		t.Fatalf("Stats().Routes = %d, want %d", got, total)
	}
}

func TestWideFailureWindowKeepsBounded(t *testing.T) {
	const routes = 8000
	const outcomesPerRoute = 20
	limits := impl.GuardLimits{
		MaxRoutes:       routes,
		WindowSlots:     8,
		MinSamples:      4,
		FailureRate:     50,
		Cooldown:        1000,
		ProbeSlots:      2,
		MaxActiveProbes: 8,
	}
	g := impl.NewRouteGuard(limits)
	for i := 0; i < routes; i++ {
		if _, err := g.BindRoute(fmt.Sprintf("route-%05d", i), 0); err != nil {
			t.Fatalf("BindRoute at %d: %v", i, err)
		}
	}
	durations := make([]time.Duration, 0, routes*outcomesPerRoute)
	for i := 0; i < routes; i++ {
		routeID := fmt.Sprintf("route-%05d", i)
		for j := 0; j < outcomesPerRoute; j++ {
			start := time.Now()
			if _, err := g.Observe(routeID, true, int64(j+1)); err != nil {
				t.Fatalf("Observe(%q) at %d/%d: %v", routeID, i, j, err)
			}
			durations = append(durations, time.Since(start))
		}
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p99 := durations[len(durations)*99/100]
	if p99 > 300*time.Microsecond {
		t.Fatalf("observation p99 = %v, want <= 300us", p99)
	}
	if samples, failures := g.WindowOf("route-00000"); samples != 8 || failures != 0 {
		t.Fatalf("WindowOf = %d/%d, want the window capped at 8 samples", samples, failures)
	}
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	if stats.HeapAlloc > 96<<20 {
		t.Fatalf("heap = %d bytes, want <= 96MB for 160000 observations", stats.HeapAlloc)
	}
}

func TestWideProbeSettleBudget(t *testing.T) {
	const routes = 80000
	limits := impl.GuardLimits{
		MaxRoutes:       routes,
		WindowSlots:     8,
		MinSamples:      4,
		FailureRate:     50,
		Cooldown:        1000,
		ProbeSlots:      2,
		MaxActiveProbes: 4,
	}
	g := impl.NewRouteGuard(limits)
	durations := make([]time.Duration, 0, routes*2)
	for i := 0; i < routes; i++ {
		routeID := fmt.Sprintf("route-%06d", i)
		if _, err := g.BindRoute(routeID, 0); err != nil {
			t.Fatalf("BindRoute(%q) at %d: %v", routeID, i, err)
		}
		if _, err := g.ForceTrip(routeID, 10); err != nil {
			t.Fatalf("ForceTrip(%q) at %d: %v", routeID, i, err)
		}
		probes, err := g.OpenProbeRound(routeID, 2000)
		if err != nil {
			t.Fatalf("OpenProbeRound(%q) at %d: %v", routeID, i, err)
		}
		for _, probe := range probes {
			start := time.Now()
			if _, err := g.SettleProbe(probe.ProbeID, true, 2010); err != nil {
				t.Fatalf("SettleProbe(%q) at %d: %v", probe.ProbeID, i, err)
			}
			durations = append(durations, time.Since(start))
		}
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p99 := durations[len(durations)*99/100]
	if p99 > 400*time.Microsecond {
		t.Fatalf("settle p99 = %v, want <= 400us", p99)
	}
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	if stats.HeapAlloc > 96<<20 {
		t.Fatalf("heap = %d bytes, want <= 96MB for 160000 settled probes", stats.HeapAlloc)
	}
}

func TestLedgerExportLoadPreservesRound(t *testing.T) {
	g := impl.NewRouteGuard(testGuardLimits())
	mustBind(t, g, "orders", 10)
	mustForceTrip(t, g, "orders", 1000)
	first := mustAdmit(t, g, "orders", 2000)
	second := mustAdmit(t, g, "orders", 2001)
	if first.RoundID == "" || second.RoundID != first.RoundID {
		t.Fatalf("probe admissions = %+v and %+v, want one shared round", first, second)
	}
	data, err := g.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger: %v", err)
	}
	restored := impl.NewRouteGuard(testGuardLimits())
	if err := restored.LoadLedger(data); err != nil {
		t.Fatalf("LoadLedger: %v", err)
	}
	view, ok := restored.RouteOf("orders")
	if !ok || view.State != impl.RouteProbing || view.Epoch != 2 || view.RoundID != first.RoundID {
		t.Fatalf("RouteOf after load = %+v/%v, want the probing round", view, ok)
	}
	probes := restored.RoundProbes("orders")
	if len(probes) != 2 {
		t.Fatalf("RoundProbes after load = %+v, want two slots", probes)
	}
	for _, probe := range probes {
		if probe.State != impl.ProbeAdmitted || probe.RoundID != first.RoundID {
			t.Fatalf("restored probe = %+v, want an admitted slot of the same round", probe)
		}
	}
	admission := mustAdmit(t, restored, "orders", 2100)
	if admission.Allowed || admission.Reason != impl.ReasonRoundBusy {
		t.Fatalf("Admit after load = %+v, want the restored round to stay closed to new slots", admission)
	}
	if got := restored.ProbingCount(); got != 1 {
		t.Fatalf("ProbingCount() after load = %d, want 1", got)
	}
}

func TestLoadRejectsCorruptLedger(t *testing.T) {
	g := impl.NewRouteGuard(testGuardLimits())
	mustBind(t, g, "orders", 10)
	mustObserve(t, g, "orders", true, 20)
	data, err := g.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger: %v", err)
	}
	before, ok := g.RouteOf("orders")
	if !ok {
		t.Fatal("RouteOf lost the bound route")
	}
	corrupt := append([]byte(nil), data...)
	if len(corrupt) == 0 {
		t.Fatal("ExportLedger returned an empty payload")
	}
	corrupt[len(corrupt)/2] ^= 0xff
	if err := g.LoadLedger(corrupt); !errors.Is(err, impl.ErrBadLedger) {
		t.Fatalf("LoadLedger with a corrupt payload = %v, want ErrBadLedger", err)
	}
	after, ok := g.RouteOf("orders")
	if !ok || after != before {
		t.Fatalf("RouteOf after a rejected load = %+v/%v, want the previous %+v", after, ok, before)
	}
	if got := len(g.RouteIDs()); got != 1 {
		t.Fatalf("RouteIDs() after a rejected load = %d, want 1", got)
	}
}

func TestDistinctRoutesAdmitConcurrently(t *testing.T) {
	limits := testGuardLimits()
	limits.MaxRoutes = 64
	g := impl.NewRouteGuard(limits)
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			routeID := fmt.Sprintf("route-%02d", i)
			if _, err := g.BindRoute(routeID, 0); err != nil {
				errs <- fmt.Errorf("bind %s: %w", routeID, err)
				return
			}
			if _, err := g.Observe(routeID, true, 10); err != nil {
				errs <- fmt.Errorf("observe %s: %w", routeID, err)
				return
			}
			admission, err := g.Admit(routeID, 20)
			if err != nil {
				errs <- fmt.Errorf("admit %s: %w", routeID, err)
				return
			}
			if !admission.Allowed || admission.Reason != impl.ReasonServing {
				errs <- fmt.Errorf("admit %s = %+v, want serving", routeID, admission)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("distinct-route admission: %v", err)
	}
	if t.Failed() {
		return
	}
	if got := g.Stats().Routes; got != workers {
		t.Fatalf("Stats().Routes = %d, want %d", got, workers)
	}
	if got := g.TrippedCount(); got != 0 {
		t.Fatalf("TrippedCount() = %d, want 0", got)
	}
}
