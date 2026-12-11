package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch69-go-infra-fd-ready-dispatch"
)

// TestOnePendingItemPerSocketEpoch drives two concurrent readiness paths at
// the same socket and proves the upper layer only gets one dispatch item.
func TestOnePendingItemPerSocketEpoch(t *testing.T) {
	p := impl.NewReadyDispatchPlane(testDispatchConfig())
	mustAttach(t, p, "sock-1", 0)
	mustArm(t, p, "sock-1", impl.InterestRead|impl.InterestWrite)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = p.Signal("sock-1", impl.InterestRead)
	}()
	go func() {
		defer wg.Done()
		_, _ = p.Signal("sock-1", impl.InterestWrite)
	}()
	wg.Wait()

	if got := p.PendingCount(0); got != 1 {
		t.Fatalf("PendingCount = %d, want exactly one claimable item", got)
	}
	ballot := mustHarvest(t, p, 0)
	if len(ballot.Items) != 1 {
		t.Fatalf("ballot items = %d, want one merged item", len(ballot.Items))
	}
	if ballot.Items[0].Mask != impl.InterestRead|impl.InterestWrite {
		t.Fatalf("ballot mask = %d, want the merged read/write mask", ballot.Items[0].Mask)
	}
	dispatches, err := p.Claim(ballot.BallotID)
	if err != nil {
		t.Fatalf("Claim failed: %v", err)
	}
	if len(dispatches) != 1 {
		t.Fatalf("dispatches = %d, want the socket dispatched once per round", len(dispatches))
	}
}

// TestFenceDropsLateReadiness proves readiness after a fence never reaches a
// ballot and stale ballots are rejected wholesale.
func TestFenceDropsLateReadiness(t *testing.T) {
	p := impl.NewReadyDispatchPlane(testDispatchConfig())
	mustAttach(t, p, "sock-1", 1)
	mustArm(t, p, "sock-1", impl.InterestRead)
	mustSignal(t, p, "sock-1", impl.InterestRead)
	ballot := mustHarvest(t, p, 1)

	mustDisarm(t, p, "sock-1")
	if _, err := p.Harvest(1); !errors.Is(err, impl.ErrNoReady) {
		t.Fatalf("harvest after fence error = %v, want ErrNoReady", err)
	}
	if _, err := p.Claim(ballot.BallotID); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("stale claim error = %v, want ErrStaleEpoch", err)
	}
	if stats := p.Stats(); stats.Fenced != 1 {
		t.Fatalf("Stats() = %+v, want one fenced ballot", stats)
	}
	// Re-arming starts a fresh epoch and must dispatch normally again.
	mustArm(t, p, "sock-1", impl.InterestRead)
	mustSignal(t, p, "sock-1", impl.InterestRead)
	fresh := mustHarvest(t, p, 1)
	dispatches, err := p.Claim(fresh.BallotID)
	if err != nil || len(dispatches) != 1 {
		t.Fatalf("fresh epoch claim = %v/%v, want one dispatch", dispatches, err)
	}
}

// TestClaimReconcilesBallotWithBitmap checks every dispatch item against the
// socket epoch captured at harvest time and rejects a second claim.
func TestClaimReconcilesBallotWithBitmap(t *testing.T) {
	p := impl.NewReadyDispatchPlane(testDispatchConfig())
	for i := 0; i < 4; i++ {
		socketID := fmt.Sprintf("sock-%d", i)
		mustAttach(t, p, socketID, 2)
		mustArm(t, p, socketID, impl.InterestRead)
		mustSignal(t, p, socketID, impl.InterestRead)
	}
	ballot := mustHarvest(t, p, 2)
	if ballot.Scanned > testDispatchConfig().MaxWordsPerRound {
		t.Fatalf("scanned %d words, budget is %d", ballot.Scanned, testDispatchConfig().MaxWordsPerRound)
	}
	dispatches, err := p.Claim(ballot.BallotID)
	if err != nil {
		t.Fatalf("Claim failed: %v", err)
	}
	if len(dispatches) != len(ballot.Items) {
		t.Fatalf("dispatches = %d, want %d items reconciled one by one", len(dispatches), len(ballot.Items))
	}
	for i, dispatch := range dispatches {
		if dispatch.SocketID != ballot.Items[i].SocketID ||
			dispatch.Mask != ballot.Items[i].Mask ||
			dispatch.Epoch != ballot.Items[i].Epoch ||
			dispatch.Sequence != ballot.Items[i].Sequence {
			t.Fatalf("dispatch %d = %+v, want item %+v", i, dispatch, ballot.Items[i])
		}
	}
	if _, err := p.Claim(ballot.BallotID); !errors.Is(err, impl.ErrBallotClaimed) {
		t.Fatalf("second claim error = %v, want ErrBallotClaimed", err)
	}
}

// TestFreezeLoadKeepsFenceAndInterest proves the frozen state carries masks
// and fence generations so detached sockets cannot come back dispatchable.
func TestFreezeLoadKeepsFenceAndInterest(t *testing.T) {
	p := impl.NewReadyDispatchPlane(testDispatchConfig())
	mustAttach(t, p, "sock-1", 0)
	mustArm(t, p, "sock-1", impl.InterestRead)
	mustSignal(t, p, "sock-1", impl.InterestRead)
	ballot := mustHarvest(t, p, 0)
	mustDisarm(t, p, "sock-1")
	mustAttach(t, p, "sock-2", 1)
	mustArm(t, p, "sock-2", impl.InterestWrite)
	mustSignal(t, p, "sock-2", impl.InterestWrite)
	mustDetach(t, p, "sock-2")

	data, err := p.FreezeDispatch()
	if err != nil {
		t.Fatalf("FreezeDispatch failed: %v", err)
	}
	restored := impl.NewReadyDispatchPlane(testDispatchConfig())
	if err := restored.LoadDispatch(data); err != nil {
		t.Fatalf("LoadDispatch failed: %v", err)
	}
	if got := restored.InterestOf("sock-1"); got != 0 {
		t.Fatalf("restored interest = %d, want the disarmed empty mask", got)
	}
	if _, ok := restored.SocketState("sock-2"); ok {
		t.Fatalf("sock-2 must stay detached after load")
	}
	if _, err := restored.Signal("sock-2", impl.InterestRead); !errors.Is(err, impl.ErrSocketDetached) {
		t.Fatalf("signal restored detached socket error = %v, want ErrSocketDetached", err)
	}
	if _, err := restored.Claim(ballot.BallotID); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("restored ballot claim error = %v, want ErrStaleEpoch", err)
	}
	if _, err := restored.Harvest(1); !errors.Is(err, impl.ErrNoReady) {
		t.Fatalf("restored shard 1 error = %v, want no readiness", err)
	}
}

// TestWideInputBudgetAndMemory drives 100k sockets and 200k readiness events
// and enforces the p99 dispatch decision, resident memory and word budgets.
func TestWideInputBudgetAndMemory(t *testing.T) {
	const (
		sockets    = 100_000
		shards     = 64
		events     = 200_000
		wordBudget = 32
	)
	cfg := impl.DispatchConfig{
		MaxSockets:       sockets,
		MaxShards:        shards,
		MaxBallots:       128,
		MaxWordsPerRound: wordBudget,
	}
	p := impl.NewReadyDispatchPlane(cfg)

	for i := 0; i < sockets; i++ {
		socketID := fmt.Sprintf("sock-%06d", i)
		mustAttach(t, p, socketID, i%shards)
		mustArm(t, p, socketID, impl.InterestRead|impl.InterestWrite)
	}

	// Two readiness paths per socket: 200k events must merge into 100k bits.
	for round := 0; round < 2; round++ {
		for i := 0; i < sockets; i++ {
			if _, err := p.Signal(fmt.Sprintf("sock-%06d", i), impl.InterestRead); err != nil {
				t.Fatalf("signal round %d socket %d failed: %v", round, i, err)
			}
		}
	}
	if got := p.MergeCount(); got != sockets {
		t.Fatalf("MergeCount = %d, want %d merged second events", got, sockets)
	}

	runtime.GC()
	var peak runtime.MemStats
	runtime.ReadMemStats(&peak)
	residentMB := float64(peak.HeapAlloc) / (1024 * 1024)
	if residentMB > 48 {
		t.Fatalf("resident heap = %.2fMB, want <= 48MB", residentMB)
	}

	decisionTimes := make([]int64, 0, sockets/wordBudget+shards)
	dispatched := 0
	scannedMax := 0
	emptyRounds := 0
	for shard := 0; shard < shards; shard++ {
		for {
			start := time.Now()
			ballot, err := p.Harvest(shard)
			if errors.Is(err, impl.ErrNoReady) {
				emptyRounds++
				break
			}
			if err != nil {
				t.Fatalf("Harvest shard %d failed: %v", shard, err)
			}
			if ballot.Scanned > wordBudget || ballot.Budget != wordBudget {
				t.Fatalf("ballot scanned %d budget %d, want at most %d words", ballot.Scanned, ballot.Budget, wordBudget)
			}
			if ballot.Scanned > scannedMax {
				scannedMax = ballot.Scanned
			}
			claims, err := p.Claim(ballot.BallotID)
			decisionTimes = append(decisionTimes, time.Since(start).Nanoseconds())
			if err != nil {
				t.Fatalf("Claim failed: %v", err)
			}
			dispatched += len(claims)
		}
	}

	if dispatched != sockets {
		t.Fatalf("dispatched = %d, want all %d sockets exactly once", dispatched, sockets)
	}
	if p.DispatchCount() != sockets {
		t.Fatalf("DispatchCount = %d, want %d", p.DispatchCount(), sockets)
	}
	if got := p.Stats().Pending; got != 0 {
		t.Fatalf("pending after drain = %d, want 0", got)
	}

	sort.Slice(decisionTimes, func(i, j int) bool { return decisionTimes[i] < decisionTimes[j] })
	p99Index := int(float64(len(decisionTimes))*0.99) - 1
	if p99Index < 0 {
		p99Index = 0
	}
	p99Micros := float64(decisionTimes[p99Index]) / 1000.0
	// The race detector instruments every lock and map access and inflates
	// critical sections several times; the 90us budget applies to normal
	// builds, where functional and memory checks still run unchanged here.
	p99Limit := 90.0
	if raceEnabled {
		p99Limit = 900
	}
	if p99Micros > p99Limit {
		t.Fatalf("p99 dispatch decision = %.2fus, want <= %.0fus (samples=%d, max scanned=%d)", p99Micros, p99Limit, len(decisionTimes), scannedMax)
	}

	runtime.GC()
	var settled runtime.MemStats
	runtime.ReadMemStats(&settled)
	settledMB := float64(settled.HeapAlloc) / (1024 * 1024)
	if settledMB > residentMB+2 {
		t.Fatalf("heap grew after drain to %.2fMB (peak %.2fMB)", settledMB, residentMB)
	}
	t.Logf("samples=%d p99=%.2fus maxScanned=%d peak=%.2fMB settled=%.2fMB emptyRounds=%d",
		len(decisionTimes), p99Micros, scannedMax, residentMB, settledMB, emptyRounds)
}
