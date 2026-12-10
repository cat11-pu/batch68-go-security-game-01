package task

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-waf-rate-ledger"
)

func wafConfig(window, defaultLimit int64, maxClients, sweepBatch int) impl.Config {
	return impl.Config{
		Window:       window,
		DefaultLimit: defaultLimit,
		MaxClients:   maxClients,
		SweepBatch:   sweepBatch,
	}
}

func wafClientID(i int) string {
	return fmt.Sprintf("client-%02d", i)
}

func mustRegisterWAFClient(t *testing.T, ledger *impl.WAFRateLedger, id string, limit int64, at int64) impl.ClientRecord {
	t.Helper()
	record, err := ledger.RegisterClient(id, limit, at)
	if err != nil {
		t.Fatalf("RegisterClient(%q, %d, %d) failed: %v", id, limit, at, err)
	}
	return record
}

func mustAllowWAF(t *testing.T, ledger *impl.WAFRateLedger, id string, cost int64, at int64) impl.Decision {
	t.Helper()
	decision, err := ledger.Allow(id, cost, at)
	if err != nil {
		t.Fatalf("Allow(%q, %d, %d) failed: %v", id, cost, at, err)
	}
	return decision
}

func TestConstructorNormalizesZeroConfig(t *testing.T) {
	ledger := impl.NewWAFRateLedger(impl.Config{})
	want := impl.Config{Window: 1000, DefaultLimit: 100, MaxClients: 500000, SweepBatch: 4096}
	if got := ledger.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if ledger.ClientCount() != 0 || ledger.BlockedCount() != 0 || ledger.Sequence() != 0 {
		t.Fatalf("fresh ledger reports clients %d, blocked %d, sequence %d; want all zero",
			ledger.ClientCount(), ledger.BlockedCount(), ledger.Sequence())
	}
	if err := ledger.Configure(wafConfig(10, 5, 64, 4)); err != nil {
		t.Fatalf("Configure(valid) = %v, want nil", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	ledger := impl.NewWAFRateLedger(wafConfig(10, 5, 64, 4))
	if err := ledger.Configure(wafConfig(0, 5, 64, 4)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero window) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(wafConfig(1000001, 5, 64, 4)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized window) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(wafConfig(10, 0, 64, 4)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero default quota) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(wafConfig(10, 1000001, 64, 4)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized default quota) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(wafConfig(10, 5, 0, 4)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero client ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(wafConfig(10, 5, 2000001, 4)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized client ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(wafConfig(10, 5, 64, 0)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero sweep batch) = %v, want %v", err, impl.ErrBadConfig)
	}
}

func TestConfigureRejectsClientCeilingBelowUsage(t *testing.T) {
	ledger := impl.NewWAFRateLedger(wafConfig(10, 5, 16, 4))
	mustRegisterWAFClient(t, ledger, wafClientID(1), 5, 1)
	mustRegisterWAFClient(t, ledger, wafClientID(2), 5, 2)
	mustRegisterWAFClient(t, ledger, wafClientID(3), 5, 3)
	if err := ledger.Configure(wafConfig(10, 5, 2, 4)); !errors.Is(err, impl.ErrClientsBelowUsage) {
		t.Fatalf("Configure(ceiling below clients) = %v, want %v", err, impl.ErrClientsBelowUsage)
	}
}

func TestRegisterClientAssignsSequenceAndDefaultQuota(t *testing.T) {
	ledger := impl.NewWAFRateLedger(wafConfig(10, 5, 64, 4))

	record := mustRegisterWAFClient(t, ledger, wafClientID(1), 0, 100)
	wantRecord := impl.ClientRecord{
		ID:           wafClientID(1),
		Limit:        5,
		Used:         0,
		WindowStart:  100,
		Sequence:     1,
		RegisteredAt: 100,
		BlockedUntil: 0,
	}
	if record != wantRecord {
		t.Fatalf("RegisterClient() = %+v, want %+v", record, wantRecord)
	}
	second := mustRegisterWAFClient(t, ledger, wafClientID(2), 7, 101)
	if second.Sequence != 2 || second.Limit != 7 {
		t.Fatalf("second registration = %+v, want sequence 2 with quota 7", second)
	}
	if ledger.ClientCount() != 2 || ledger.Sequence() != 2 {
		t.Fatalf("gauges = clients %d, sequence %d; want 2 and 2", ledger.ClientCount(), ledger.Sequence())
	}

	summary, err := ledger.ClientReport(wafClientID(1))
	if err != nil {
		t.Fatalf("ClientReport() failed: %v", err)
	}
	wantSummary := impl.ClientSummary{
		ID:          wafClientID(1),
		Limit:       5,
		Used:        0,
		Remaining:   5,
		WindowStart: 100,
		Sequence:    1,
	}
	if summary != wantSummary {
		t.Fatalf("ClientReport() = %+v, want %+v", summary, wantSummary)
	}
	recent, err := ledger.RecentClients(1)
	if err != nil || len(recent) != 1 || recent[0].ID != wafClientID(2) {
		t.Fatalf("RecentClients(1) = %+v/%v, want only %q", recent, err, wafClientID(2))
	}
	stats := ledger.Stats()
	if stats.Registered != 2 || stats.Clients != 2 || stats.Capacity != 64 || stats.Sequence != 2 {
		t.Fatalf("Stats() = %+v, want two registered clients with capacity 64", stats)
	}
}

func TestAllowConsumesWindowAllowance(t *testing.T) {
	ledger := impl.NewWAFRateLedger(wafConfig(10, 5, 64, 4))
	mustRegisterWAFClient(t, ledger, wafClientID(1), 3, 0)

	first := mustAllowWAF(t, ledger, wafClientID(1), 2, 1)
	wantFirst := impl.Decision{
		Client:      wafClientID(1),
		Allowed:     true,
		Cost:        2,
		Used:        2,
		Remaining:   1,
		WindowStart: 0,
		UseSequence: 1,
	}
	if first != wantFirst {
		t.Fatalf("first Allow() = %+v, want %+v", first, wantFirst)
	}
	second := mustAllowWAF(t, ledger, wafClientID(1), 2, 2)
	wantSecond := impl.Decision{
		Client:      wafClientID(1),
		Allowed:     false,
		Cost:        2,
		Used:        2,
		Remaining:   1,
		WindowStart: 0,
		UseSequence: 2,
	}
	if second != wantSecond {
		t.Fatalf("second Allow() = %+v, want %+v", second, wantSecond)
	}
	summary, err := ledger.ClientReport(wafClientID(1))
	if err != nil || summary.Used != 2 || summary.Remaining != 1 || summary.Allows != 1 || summary.Rejects != 1 {
		t.Fatalf("ClientReport() = %+v/%v, want two used, one remaining, one allow and one reject", summary, err)
	}
	stats := ledger.Stats()
	if stats.Allowed != 1 || stats.Rejected != 1 || stats.Registered != 1 {
		t.Fatalf("Stats() = %+v, want one allow and one reject", stats)
	}
}

func TestRefundReturnsAllowance(t *testing.T) {
	ledger := impl.NewWAFRateLedger(wafConfig(10, 5, 64, 4))
	mustRegisterWAFClient(t, ledger, wafClientID(1), 5, 0)
	mustAllowWAF(t, ledger, wafClientID(1), 3, 1)

	refunded, err := ledger.Refund(wafClientID(1), 2, 2)
	if err != nil {
		t.Fatalf("Refund() failed: %v", err)
	}
	if refunded.Used != 1 || refunded.Limit != 5 {
		t.Fatalf("Refund() = %+v, want one used of five", refunded)
	}
	remaining, ok := ledger.Remaining(wafClientID(1), 3)
	if !ok || remaining != 4 {
		t.Fatalf("Remaining() = %d/%v, want 4", remaining, ok)
	}
	if _, err := ledger.Refund(wafClientID(1), 5, 4); !errors.Is(err, impl.ErrRefundExceedsUsage) {
		t.Fatalf("Refund(above usage) = %v, want %v", err, impl.ErrRefundExceedsUsage)
	}
	if _, err := ledger.Refund(wafClientID(1), 0, 4); !errors.Is(err, impl.ErrInvalidCost) {
		t.Fatalf("Refund(zero) = %v, want %v", err, impl.ErrInvalidCost)
	}
	summary, err := ledger.ClientReport(wafClientID(1))
	if err != nil || summary.Used != 1 || summary.Refunds != 1 {
		t.Fatalf("ClientReport() = %+v/%v, want one refund and one used", summary, err)
	}
}

func TestBlockUnblockGatesAllowed(t *testing.T) {
	ledger := impl.NewWAFRateLedger(wafConfig(10, 5, 64, 4))
	mustRegisterWAFClient(t, ledger, wafClientID(1), 5, 0)

	blocked, err := ledger.BlockClient(wafClientID(1), 10, 1)
	if err != nil {
		t.Fatalf("BlockClient() failed: %v", err)
	}
	if blocked.BlockedUntil != 10 {
		t.Fatalf("BlockClient() = %+v, want blocked until 10", blocked)
	}
	if ledger.BlockedCount() != 1 {
		t.Fatalf("BlockedCount() = %d, want 1", ledger.BlockedCount())
	}
	if _, err := ledger.Allow(wafClientID(1), 1, 5); !errors.Is(err, impl.ErrClientBlocked) {
		t.Fatalf("Allow(blocked) = %v, want %v", err, impl.ErrClientBlocked)
	}
	allowed := mustAllowWAF(t, ledger, wafClientID(1), 1, 10)
	if !allowed.Allowed || allowed.Used != 1 {
		t.Fatalf("Allow(at deadline) = %+v, want the block to have expired", allowed)
	}
	if _, err := ledger.BlockClient(wafClientID(1), 5, 6); !errors.Is(err, impl.ErrInvalidBlock) {
		t.Fatalf("BlockClient(deadline before now) = %v, want %v", err, impl.ErrInvalidBlock)
	}
	unblocked, err := ledger.UnblockClient(wafClientID(1), 11)
	if err != nil {
		t.Fatalf("UnblockClient() failed: %v", err)
	}
	if unblocked.BlockedUntil != 0 {
		t.Fatalf("UnblockClient() = %+v, want the deadline cleared", unblocked)
	}
	if ledger.BlockedCount() != 0 {
		t.Fatalf("BlockedCount() = %d, want 0", ledger.BlockedCount())
	}
	free := mustAllowWAF(t, ledger, wafClientID(1), 1, 12)
	if !free.Allowed {
		t.Fatalf("Allow(after unblock) = %+v, want allowed", free)
	}
	stats := ledger.Stats()
	if stats.Blocked != 1 || stats.Unblocked != 1 || stats.Allowed != 2 {
		t.Fatalf("Stats() = %+v, want one block, one unblock and two allows", stats)
	}
}

func TestWindowRolloverRestoresAllowance(t *testing.T) {
	ledger := impl.NewWAFRateLedger(wafConfig(10, 5, 64, 4))
	mustRegisterWAFClient(t, ledger, wafClientID(1), 4, 10)

	first := mustAllowWAF(t, ledger, wafClientID(1), 3, 12)
	if first.Used != 3 || first.WindowStart != 10 {
		t.Fatalf("first Allow() = %+v, want three used in the window starting at 10", first)
	}
	second := mustAllowWAF(t, ledger, wafClientID(1), 1, 19)
	if second.Used != 4 || second.Remaining != 0 {
		t.Fatalf("second Allow() = %+v, want the window filled to four", second)
	}
	rolled := mustAllowWAF(t, ledger, wafClientID(1), 1, 20)
	if !rolled.Allowed || rolled.Used != 1 || rolled.Remaining != 3 || rolled.WindowStart != 20 || rolled.UseSequence != 3 {
		t.Fatalf("Allow(next window) = %+v, want one used in the window starting at 20", rolled)
	}
	if _, err := ledger.Allow(wafClientID(1), 1, 9); !errors.Is(err, impl.ErrClockBackwards) {
		t.Fatalf("Allow(before window) = %v, want %v", err, impl.ErrClockBackwards)
	}
	stats := ledger.Stats()
	if stats.Allowed != 3 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want three allows and no rejects", stats)
	}
}

func TestRegisterClientRejectsInvalidInput(t *testing.T) {
	ledger := impl.NewWAFRateLedger(wafConfig(10, 5, 1, 4))

	if _, err := ledger.RegisterClient("", 5, 1); !errors.Is(err, impl.ErrInvalidClient) {
		t.Fatalf("RegisterClient(empty) = %v, want %v", err, impl.ErrInvalidClient)
	}
	if _, err := ledger.RegisterClient(strings.Repeat("c", impl.MaxClientIDBytes+1), 5, 1); !errors.Is(err, impl.ErrInvalidClient) {
		t.Fatalf("RegisterClient(oversized) = %v, want %v", err, impl.ErrInvalidClient)
	}
	if _, err := ledger.RegisterClient("bad client", 5, 1); !errors.Is(err, impl.ErrInvalidClient) {
		t.Fatalf("RegisterClient(whitespace) = %v, want %v", err, impl.ErrInvalidClient)
	}
	if _, err := ledger.RegisterClient(wafClientID(1), -1, 1); !errors.Is(err, impl.ErrInvalidLimit) {
		t.Fatalf("RegisterClient(negative quota) = %v, want %v", err, impl.ErrInvalidLimit)
	}
	if _, err := ledger.RegisterClient(wafClientID(1), 1000001, 1); !errors.Is(err, impl.ErrInvalidLimit) {
		t.Fatalf("RegisterClient(oversized quota) = %v, want %v", err, impl.ErrInvalidLimit)
	}
	mustRegisterWAFClient(t, ledger, wafClientID(1), 5, 2)
	if _, err := ledger.RegisterClient(wafClientID(1), 5, 3); !errors.Is(err, impl.ErrClientExists) {
		t.Fatalf("RegisterClient(duplicate) = %v, want %v", err, impl.ErrClientExists)
	}
	if _, err := ledger.RegisterClient(wafClientID(2), 5, 4); !errors.Is(err, impl.ErrClientBudget) {
		t.Fatalf("RegisterClient(full table) = %v, want %v", err, impl.ErrClientBudget)
	}
	if stats := ledger.Stats(); stats.Invalid != 5 || stats.Registered != 1 || stats.Clients != 1 {
		t.Fatalf("Stats() = %+v, want five structural rejections and one client", stats)
	}
}

func TestAllowRejectsInvalidInput(t *testing.T) {
	ledger := impl.NewWAFRateLedger(wafConfig(10, 5, 64, 4))
	unused := mustRegisterWAFClient(t, ledger, wafClientID(2), 5, 0)

	if _, err := ledger.Allow(wafClientID(9), 1, 1); !errors.Is(err, impl.ErrClientUnknown) {
		t.Fatalf("Allow(unknown) = %v, want %v", err, impl.ErrClientUnknown)
	}
	if _, err := ledger.Allow(unused.ID, 0, 1); !errors.Is(err, impl.ErrInvalidCost) {
		t.Fatalf("Allow(zero cost) = %v, want %v", err, impl.ErrInvalidCost)
	}
	if _, err := ledger.Allow(unused.ID, -1, 1); !errors.Is(err, impl.ErrInvalidCost) {
		t.Fatalf("Allow(negative cost) = %v, want %v", err, impl.ErrInvalidCost)
	}
	if _, err := ledger.Allow(unused.ID, 6, 1); !errors.Is(err, impl.ErrInvalidCost) {
		t.Fatalf("Allow(cost above quota) = %v, want %v", err, impl.ErrInvalidCost)
	}
	if _, err := ledger.Allow(unused.ID, 1, -1); !errors.Is(err, impl.ErrClockBackwards) {
		t.Fatalf("Allow(before window) = %v, want %v", err, impl.ErrClockBackwards)
	}
	used, ok := ledger.Used(unused.ID, 0)
	if !ok || used != 0 {
		t.Fatalf("Used() = %d/%v, want zero after the rejected decisions", used, ok)
	}
}

func TestUnknownClientOperationsRejected(t *testing.T) {
	ledger := impl.NewWAFRateLedger(wafConfig(10, 5, 64, 4))
	mustRegisterWAFClient(t, ledger, wafClientID(1), 5, 0)

	if _, err := ledger.ClientReport(wafClientID(9)); !errors.Is(err, impl.ErrClientUnknown) {
		t.Fatalf("ClientReport(unknown) = %v, want %v", err, impl.ErrClientUnknown)
	}
	if _, err := ledger.SetLimit(wafClientID(9), 5, 1); !errors.Is(err, impl.ErrClientUnknown) {
		t.Fatalf("SetLimit(unknown) = %v, want %v", err, impl.ErrClientUnknown)
	}
	if err := ledger.RemoveClient(wafClientID(9)); !errors.Is(err, impl.ErrClientUnknown) {
		t.Fatalf("RemoveClient(unknown) = %v, want %v", err, impl.ErrClientUnknown)
	}
	if _, err := ledger.Refund(wafClientID(9), 1, 1); !errors.Is(err, impl.ErrClientUnknown) {
		t.Fatalf("Refund(unknown) = %v, want %v", err, impl.ErrClientUnknown)
	}
	if _, err := ledger.BlockClient(wafClientID(9), 10, 1); !errors.Is(err, impl.ErrClientUnknown) {
		t.Fatalf("BlockClient(unknown) = %v, want %v", err, impl.ErrClientUnknown)
	}
	if _, err := ledger.UnblockClient(wafClientID(9), 1); !errors.Is(err, impl.ErrClientUnknown) {
		t.Fatalf("UnblockClient(unknown) = %v, want %v", err, impl.ErrClientUnknown)
	}
	if _, err := ledger.ResetClient(wafClientID(9), 1); !errors.Is(err, impl.ErrClientUnknown) {
		t.Fatalf("ResetClient(unknown) = %v, want %v", err, impl.ErrClientUnknown)
	}
	if _, ok := ledger.Remaining(wafClientID(9), 1); ok {
		t.Fatalf("Remaining(unknown) is known")
	}
	if _, ok := ledger.Used(wafClientID(9), 1); ok {
		t.Fatalf("Used(unknown) is known")
	}
}

func TestQuotaRejectsOverLimitWithoutConsuming(t *testing.T) {
	ledger := impl.NewWAFRateLedger(wafConfig(10, 5, 64, 4))
	mustRegisterWAFClient(t, ledger, wafClientID(1), 2, 0)

	first := mustAllowWAF(t, ledger, wafClientID(1), 2, 1)
	second := mustAllowWAF(t, ledger, wafClientID(1), 1, 2)
	third := mustAllowWAF(t, ledger, wafClientID(1), 2, 3)
	if !first.Allowed || second.Allowed || third.Allowed {
		t.Fatalf("decisions = %+v, %+v, %+v; want only the first allowed", first, second, third)
	}
	if second.Used != 2 || second.Remaining != 0 || third.Used != 2 {
		t.Fatalf("rejected decisions = %+v and %+v, want the consumed quota unchanged", second, third)
	}
	summary, err := ledger.ClientReport(wafClientID(1))
	if err != nil || summary.Used != 2 || summary.Remaining != 0 || summary.Allows != 1 || summary.Rejects != 2 {
		t.Fatalf("ClientReport() = %+v/%v, want one allow and two rejects over two used", summary, err)
	}
	stats := ledger.Stats()
	if stats.Allowed != 1 || stats.Rejected != 2 || stats.UseSequence != 3 {
		t.Fatalf("Stats() = %+v, want one allow, two rejects and three evaluated decisions", stats)
	}
}

func TestSweepRemovesIdleClientsUpToBatch(t *testing.T) {
	ledger := impl.NewWAFRateLedger(wafConfig(10, 5, 16, 2))
	for i := 1; i <= 4; i++ {
		mustRegisterWAFClient(t, ledger, wafClientID(i), 5, 0)
	}
	mustAllowWAF(t, ledger, wafClientID(1), 1, 1)
	if _, err := ledger.BlockClient(wafClientID(2), 100, 2); err != nil {
		t.Fatalf("BlockClient() failed: %v", err)
	}

	first, err := ledger.Sweep(50)
	if err != nil {
		t.Fatalf("Sweep(first) failed: %v", err)
	}
	if first.Removed != 2 || first.Remaining != 1 || first.Clients != 2 {
		t.Fatalf("Sweep(first) = %+v, want two removed with one idle left", first)
	}
	second, err := ledger.Sweep(50)
	if err != nil {
		t.Fatalf("Sweep(second) failed: %v", err)
	}
	if second.Removed != 1 || second.Remaining != 0 || second.Clients != 1 {
		t.Fatalf("Sweep(second) = %+v, want the last idle client removed", second)
	}
	if ledger.BlockedCount() != 1 || ledger.ClientCount() != 1 {
		t.Fatalf("gauges = blocked %d, clients %d; want the blocked client kept", ledger.BlockedCount(), ledger.ClientCount())
	}
	third, err := ledger.Sweep(120)
	if err != nil {
		t.Fatalf("Sweep(third) failed: %v", err)
	}
	if third.Removed != 1 || third.Clients != 0 {
		t.Fatalf("Sweep(third) = %+v, want the expired blocked client removed", third)
	}
	if stats := ledger.Stats(); stats.Swept != 4 || stats.Clients != 0 {
		t.Fatalf("Stats() = %+v, want four swept clients", stats)
	}
}

func TestSnapshotRestorePreservesLedger(t *testing.T) {
	ledger := impl.NewWAFRateLedger(wafConfig(10, 5, 16, 4))
	mustRegisterWAFClient(t, ledger, wafClientID(1), 3, 0)
	mustRegisterWAFClient(t, ledger, wafClientID(2), 4, 1)
	mustAllowWAF(t, ledger, wafClientID(1), 2, 2)
	if _, err := ledger.BlockClient(wafClientID(2), 50, 3); err != nil {
		t.Fatalf("BlockClient() failed: %v", err)
	}

	snapshot, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}

	mustAllowWAF(t, ledger, wafClientID(1), 1, 4)
	if err := ledger.RemoveClient(wafClientID(2)); err != nil {
		t.Fatalf("RemoveClient() after snapshot failed: %v", err)
	}
	mustRegisterWAFClient(t, ledger, wafClientID(3), 5, 5)

	if err := ledger.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if ledger.ClientCount() != 2 || ledger.BlockedCount() != 1 || ledger.Sequence() != 2 {
		t.Fatalf("gauges after restore = clients %d, blocked %d, sequence %d; want 2, 1, 2",
			ledger.ClientCount(), ledger.BlockedCount(), ledger.Sequence())
	}
	first, err := ledger.ClientReport(wafClientID(1))
	if err != nil || first.Used != 2 || first.Remaining != 1 || first.Allows != 1 {
		t.Fatalf("restored first client = %+v/%v, want two used with one allow", first, err)
	}
	second, err := ledger.ClientReport(wafClientID(2))
	if err != nil || second.BlockedUntil != 50 || second.Used != 0 {
		t.Fatalf("restored second client = %+v/%v, want the block deadline at 50", second, err)
	}
	last := mustAllowWAF(t, ledger, wafClientID(1), 1, 4)
	if !last.Allowed || last.Used != 3 || last.Remaining != 0 {
		t.Fatalf("Allow(after restore) = %+v, want the restored allowance continued to three", last)
	}
	over := mustAllowWAF(t, ledger, wafClientID(1), 1, 5)
	if over.Allowed || over.Used != 3 {
		t.Fatalf("Allow(after restore over quota) = %+v, want the restored quota enforced", over)
	}
	unblocked, err := ledger.UnblockClient(wafClientID(2), 6)
	if err != nil || unblocked.BlockedUntil != 0 {
		t.Fatalf("UnblockClient(after restore) = %+v/%v, want the block cleared", unblocked, err)
	}
	stats := ledger.Stats()
	if stats.Registered != 2 || stats.Allowed != 2 || stats.Rejected != 1 || stats.Blocked != 1 || stats.Unblocked != 1 || stats.Restores != 1 {
		t.Fatalf("Stats() = %+v, want the restored counters continued by the follow-up operations", stats)
	}

	if err := ledger.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if ledger.ClientCount() != 2 || ledger.BlockedCount() != 0 {
		t.Fatalf("gauges after broken restore = clients %d, blocked %d; want 2 and 0", ledger.ClientCount(), ledger.BlockedCount())
	}
}

func TestConcurrentDistinctClientsConsumeOnce(t *testing.T) {
	ledger := impl.NewWAFRateLedger(wafConfig(10, 1, 64, 4))

	const workers = 24
	for i := 0; i < workers; i++ {
		mustRegisterWAFClient(t, ledger, wafClientID(i+1), 1, 0)
	}

	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			decision, err := ledger.Allow(wafClientID(i+1), 1, 10)
			if err != nil {
				errs <- fmt.Errorf("Allow(%q): %w", wafClientID(i+1), err)
				return
			}
			if !decision.Allowed || decision.Used != 1 || decision.Remaining != 0 {
				errs <- fmt.Errorf("Allow(%q) = %+v, want the single allowance consumed", wafClientID(i+1), decision)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	if failed := len(errs); failed != 0 {
		t.Fatalf("%d concurrent decisions failed: %v", failed, <-errs)
	}

	stats := ledger.Stats()
	if stats.Registered != workers || stats.Allowed != workers || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want %d registrations and allows", stats, workers)
	}
	for i := 0; i < workers; i++ {
		summary, err := ledger.ClientReport(wafClientID(i + 1))
		if err != nil || summary.Used != 1 || summary.Remaining != 0 || summary.Allows != 1 || summary.Rejects != 0 {
			t.Fatalf("ClientReport(%q) = %+v/%v, want the single allowance consumed", wafClientID(i+1), summary, err)
		}
	}
}
