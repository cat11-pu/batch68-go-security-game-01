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

func promptAlignmentLimits() impl.GuardLimits {
	return impl.GuardLimits{
		MaxRoutes:       16,
		WindowSlots:     24,
		MinSamples:      4,
		FailureRate:     50,
		Cooldown:        1000,
		ProbeSlots:      2,
		MaxActiveProbes: 64,
	}
}

func TestPromptConcurrentCooldownBurstOpensOneRound(t *testing.T) {
	g := impl.NewRouteGuard(promptAlignmentLimits())
	mustBind(t, g, "route", 0)
	mustForceTrip(t, g, "route", 1000)

	const requests = 32
	start := make(chan struct{})
	var wg sync.WaitGroup
	admissions := make([]impl.Admission, requests)
	errs := make([]error, requests)
	for i := 0; i < requests; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			admissions[i], errs[i] = g.Admit("route", 2000)
		}(i)
	}
	close(start)
	wg.Wait()

	allowed := 0
	busy := 0
	roundID := ""
	probeIDs := make(map[string]struct{})
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent Admit[%d]: %v", i, err)
		}
		admission := admissions[i]
		switch {
		case admission.Allowed:
			allowed++
			if admission.Reason != impl.ReasonProbe || admission.ProbeID == "" || admission.RoundID == "" {
				t.Fatalf("probe admission %+v is incomplete", admission)
			}
			if roundID == "" {
				roundID = admission.RoundID
			} else if admission.RoundID != roundID {
				t.Fatalf("concurrent requests opened rounds %q and %q", roundID, admission.RoundID)
			}
			probeIDs[admission.ProbeID] = struct{}{}
		case admission.Reason == impl.ReasonRoundBusy:
			busy++
		default:
			t.Fatalf("unexpected admission %+v", admission)
		}
	}

	if allowed != 2 || busy != requests-2 || len(probeIDs) != 2 {
		t.Fatalf("burst result allowed=%d busy=%d probes=%d, want 2/30/2", allowed, busy, len(probeIDs))
	}
	stats := g.Stats()
	if stats.Rounds != 1 || stats.Issued != 2 || stats.Allowed != 2 || stats.Rejected != requests-2 {
		t.Fatalf("stats=%+v, want one round and two probes", stats)
	}
	probes := g.RoundProbes("route")
	if len(probes) != 2 {
		t.Fatalf("RoundProbes returned %d slots, want 2", len(probes))
	}
	for slot, probe := range probes {
		if probe.Slot != slot || probe.State != impl.ProbeAdmitted || probe.RoundID != roundID {
			t.Fatalf("slot %d is misaligned: %+v", slot, probe)
		}
	}
}

func TestPromptOldRoundConclusionCannotOverwriteCurrentEpoch(t *testing.T) {
	g := impl.NewRouteGuard(testGuardLimits())
	mustBind(t, g, "payments", 10)
	mustForceTrip(t, g, "payments", 1000)
	first := mustAdmit(t, g, "payments", 2000)
	second := mustAdmit(t, g, "payments", 2001)
	if view := mustSettle(t, g, first.ProbeID, true, 2010); view.State != impl.RouteProbing {
		t.Fatalf("first probe state=%s, want probing", view.State)
	}
	forced := mustForceTrip(t, g, "payments", 2020)
	if forced.State != impl.RouteTripped || forced.Epoch != 3 {
		t.Fatalf("ForceTrip view=%+v, want tripped epoch 3", forced)
	}
	if _, err := g.SettleProbe(second.ProbeID, true, 2030); !errors.Is(err, impl.ErrStaleProbe) {
		t.Fatalf("late old-round settle error=%v, want ErrStaleProbe", err)
	}
	view, ok := g.RouteOf("payments")
	if !ok || view.State != impl.RouteTripped || view.Epoch != 3 || view.RoundID != "" {
		t.Fatalf("route after late conclusion=%+v ok=%v", view, ok)
	}
}

func TestPromptLedgerReloadRestoresRoundOwnership(t *testing.T) {
	g := impl.NewRouteGuard(testGuardLimits())
	mustBind(t, g, "orders", 10)
	mustForceTrip(t, g, "orders", 1000)
	first := mustAdmit(t, g, "orders", 2000)
	second := mustAdmit(t, g, "orders", 2001)
	data, err := g.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger: %v", err)
	}

	restored := impl.NewRouteGuard(testGuardLimits())
	if err := restored.LoadLedger(data); err != nil {
		t.Fatalf("LoadLedger: %v", err)
	}
	if admission := mustAdmit(t, restored, "orders", 2100); admission.Allowed || admission.Reason != impl.ReasonRoundBusy {
		t.Fatalf("admission after reload=%+v, want round-busy", admission)
	}
	firstView := mustSettle(t, restored, first.ProbeID, true, 2010)
	if firstView.State != impl.RouteProbing || firstView.Epoch != 2 || firstView.RoundID != first.RoundID {
		t.Fatalf("first restored settle view=%+v", firstView)
	}
	secondView := mustSettle(t, restored, second.ProbeID, true, 2011)
	if secondView.State != impl.RouteServing || secondView.Epoch != 3 || secondView.RoundID != "" {
		t.Fatalf("second restored settle view=%+v", secondView)
	}
	if _, err := restored.SettleProbe(second.ProbeID, true, 2012); !errors.Is(err, impl.ErrProbeClosed) {
		t.Fatalf("duplicate restored settle error=%v, want ErrProbeClosed", err)
	}
}

func TestPromptWide160kAdmissionBudget(t *testing.T) {
	const routes = 80000
	const callsPerRoute = 2
	limits := impl.GuardLimits{
		MaxRoutes:       routes,
		WindowSlots:     24,
		MinSamples:      4,
		FailureRate:     50,
		Cooldown:        1000,
		ProbeSlots:      2,
		MaxActiveProbes: 8,
	}
	g := impl.NewRouteGuard(limits)
	durations := make([]time.Duration, 0, routes*callsPerRoute)
	for i := 0; i < routes; i++ {
		routeID := fmt.Sprintf("route-%06d", i)
		mustBind(t, g, routeID, 0)
		for call := 0; call < callsPerRoute; call++ {
			start := time.Now()
			admission, err := g.Admit(routeID, 100+int64(call))
			durations = append(durations, time.Since(start))
			if err != nil {
				t.Fatalf("Admit(%s): %v", routeID, err)
			}
			if !admission.Allowed || admission.Reason != impl.ReasonServing {
				t.Fatalf("Admit(%s)=%+v, want serving", routeID, admission)
			}
		}
	}

	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p99 := durations[len(durations)*99/100]
	var memory runtime.MemStats
	runtime.ReadMemStats(&memory)
	t.Logf("160k admits p99=%v max=%v HeapAlloc=%.2f MiB", p99, durations[len(durations)-1], float64(memory.HeapAlloc)/(1<<20))
	if p99 > 320*time.Microsecond {
		t.Fatalf("admission p99=%v, want <= 320us", p99)
	}
	if memory.HeapAlloc > 96<<20 {
		t.Fatalf("HeapAlloc=%d bytes, want <= 96 MiB", memory.HeapAlloc)
	}
}
