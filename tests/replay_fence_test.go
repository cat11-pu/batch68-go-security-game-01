package task

import (
	"errors"
	"runtime"
	"sort"
	"testing"
	"time"

	impl "gsb/batch69-go-security-oauth-refresh-rotation-family"
)

func TestReplayRetiresChainAfterSpentLease(t *testing.T) {
	l := impl.NewRotationLedger(testLedgerLimits())
	enrollTestAccount(t, l, "account-a", "device-1")
	lease := openTestChain(t, l, "account-a", "device-1")
	rotation := rotateTestLease(t, l, lease.ID, "device-1", "proof-token")
	if _, err := l.Rotate(lease.ID, "device-1", "proof-token"); !errors.Is(err, impl.ErrReplayDetected) {
		t.Fatalf("replayed lease error = %v, want ErrReplayDetected", err)
	}
	chain, ok := l.Chain(lease.Chain)
	if !ok {
		t.Fatalf("Chain(%q) not found after replay", lease.Chain)
	}
	if chain.State != impl.ChainQuarantined {
		t.Fatalf("chain state = %q, want %q", chain.State, impl.ChainQuarantined)
	}
	if live, ok := l.Lease(rotation.Next.ID); !ok || live.State != impl.LeaseRetired {
		t.Fatalf("successor lease = %+v, want it retired by quarantine", live)
	}
	outstanding, err := l.Outstanding(lease.Chain)
	if err != nil {
		t.Fatalf("Outstanding failed: %v", err)
	}
	if outstanding != 0 {
		t.Fatalf("Outstanding() = %d, want 0 after quarantine", outstanding)
	}
	if _, err := l.Rotate(rotation.Next.ID, "device-1", "proof-next"); !errors.Is(err, impl.ErrChainQuarantined) {
		t.Fatalf("rotation on a quarantined chain error = %v, want ErrChainQuarantined", err)
	}
	if stats := l.Stats(); stats.Replays != 1 || stats.Quarantined != 1 {
		t.Fatalf("Stats() = %+v, want one replay and one quarantine", stats)
	}
}

func TestStaleEpochRejectedWithoutQuarantine(t *testing.T) {
	l := impl.NewRotationLedger(testLedgerLimits())
	enrollTestAccount(t, l, "account-a", "device-1")
	lease := openTestChain(t, l, "account-a", "device-1")
	retired, err := l.RebindDevice("account-a", "device-2")
	if err != nil {
		t.Fatalf("RebindDevice failed: %v", err)
	}
	if retired != 1 {
		t.Fatalf("RebindDevice retired %d leases, want 1", retired)
	}
	if _, err := l.Rotate(lease.ID, "device-1", "proof-token"); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("stale lease rotation error = %v, want ErrStaleEpoch", err)
	}
	chain, ok := l.Chain(lease.Chain)
	if !ok {
		t.Fatalf("Chain(%q) not found", lease.Chain)
	}
	if chain.State != impl.ChainOpen {
		t.Fatalf("chain state = %q, want %q after a stale rejection", chain.State, impl.ChainOpen)
	}
	if chain.Floor != 2 {
		t.Fatalf("chain floor = %d, want 2 after rebinding", chain.Floor)
	}
	if stats := l.Stats(); stats.Replays != 0 || stats.Quarantined != 0 {
		t.Fatalf("Stats() = %+v, want no replay and no quarantine for a stale lease", stats)
	}
	if stale, ok := l.Lease(lease.ID); !ok || stale.State != impl.LeaseRetired {
		t.Fatalf("stale lease = %+v, want it retired by rebinding", stale)
	}
}

func TestDeviceMismatchRejected(t *testing.T) {
	l := impl.NewRotationLedger(testLedgerLimits())
	enrollTestAccount(t, l, "account-a", "device-1")
	if _, err := l.RebindDevice("account-a", "device-2"); err != nil {
		t.Fatalf("RebindDevice failed: %v", err)
	}
	fresh := openTestChain(t, l, "account-a", "device-2")
	if fresh.DeviceGeneration != 2 {
		t.Fatalf("fresh lease = %+v, want device generation 2", fresh)
	}
	if _, err := l.Rotate(fresh.ID, "device-1", "proof-token"); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("rotation from the wrong device error = %v, want ErrDeviceMismatch", err)
	}
	if live, ok := l.Lease(fresh.ID); !ok || live.State != impl.LeaseIssued {
		t.Fatalf("fresh lease = %+v, want it untouched by a device mismatch", live)
	}
	rotation, err := l.Rotate(fresh.ID, "device-2", "proof-token")
	if err != nil {
		t.Fatalf("rotation on the bound device failed: %v", err)
	}
	if rotation.Next.DeviceGeneration != 2 || rotation.Next.Epoch != 2 {
		t.Fatalf("successor = %+v, want epoch 2 at device generation 2", rotation.Next)
	}
}

func TestSealChainStopsRotation(t *testing.T) {
	l := impl.NewRotationLedger(testLedgerLimits())
	enrollTestAccount(t, l, "account-a", "device-1")
	lease := openTestChain(t, l, "account-a", "device-1")
	rotation := rotateTestLease(t, l, lease.ID, "device-1", "proof-token")
	if err := l.SealChain(lease.Chain); err != nil {
		t.Fatalf("SealChain failed: %v", err)
	}
	chain, ok := l.Chain(lease.Chain)
	if !ok {
		t.Fatalf("Chain(%q) not found", lease.Chain)
	}
	if chain.State != impl.ChainSealed || chain.Epoch != 2 {
		t.Fatalf("chain = %+v, want a sealed chain at epoch 2", chain)
	}
	outstanding, err := l.Outstanding(lease.Chain)
	if err != nil {
		t.Fatalf("Outstanding failed: %v", err)
	}
	if outstanding != 0 {
		t.Fatalf("Outstanding() = %d, want 0 after sealing", outstanding)
	}
	if _, err := l.Rotate(rotation.Next.ID, "device-1", "proof-next"); !errors.Is(err, impl.ErrChainSealed) {
		t.Fatalf("rotation on a sealed chain error = %v, want ErrChainSealed", err)
	}
	if err := l.SealChain(lease.Chain); !errors.Is(err, impl.ErrChainSealed) {
		t.Fatalf("second SealChain error = %v, want ErrChainSealed", err)
	}
}

func TestWideLedgerMeetsRotationBudget(t *testing.T) {
	const fenceBudget = 6
	for _, total := range []int{50000, 100000} {
		limits := impl.Limits{
			MaxAccounts:          1,
			MaxChainsPerAccount:  total,
			MaxRotationsPerChain: 1,
			MaxFenceChecks:       fenceBudget,
		}
		l := impl.NewRotationLedger(limits)
		enrollTestAccount(t, l, "wide-account", "wide-device")

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		leases := make([]impl.LeaseView, 0, total)
		for i := 0; i < total; i++ {
			leases = append(leases, openTestChain(t, l, "wide-account", "wide-device"))
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 96<<20 {
			t.Fatalf("%d leases use %d bytes, want at most 96 MiB", total, used)
		}

		latencies := make([]time.Duration, 0, total)
		for _, lease := range leases {
			start := time.Now()
			rotation, err := l.Rotate(lease.ID, "wide-device", "proof-token")
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("Rotate on a %d-lease ledger failed: %v", total, err)
			}
			if rotation.FenceChecks < 1 || rotation.FenceChecks > fenceBudget {
				t.Fatalf("FenceChecks = %d, want 1..%d", rotation.FenceChecks, fenceBudget)
			}
			latencies = append(latencies, elapsed)
		}
		sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
		p99 := latencies[len(latencies)*99/100-1]
		if p99 > 2*time.Millisecond {
			t.Fatalf("%d leases p99 rotation = %v, want at most 2ms", total, p99)
		}
		if stats := l.Stats(); stats.Rotations != total {
			t.Fatalf("Stats() = %+v, want %d rotations for a %d-lease ledger", stats, total, total)
		}
	}
}
