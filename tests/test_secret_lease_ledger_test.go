package task

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-secret-lease-ledger"
)

func leaseConfig(maxLeases, maxPerHolder, expireBatch int, defaultTTL int64) impl.Config {
	return impl.Config{
		MaxLeases:    maxLeases,
		MaxPerHolder: maxPerHolder,
		ExpireBatch:  expireBatch,
		DefaultTTL:   defaultTTL,
	}
}

func leaseID(i int) string {
	return fmt.Sprintf("lease-%02d", i)
}

func holderID(i int) string {
	return fmt.Sprintf("holder-%02d", i)
}

func secretID(i int) string {
	return fmt.Sprintf("secret-%02d", i)
}

func mustAcquireLease(t *testing.T, ledger *impl.SecretLeaseLedger, lease, secret, holder string, ttl int64, at int64) impl.LeaseRecord {
	t.Helper()
	record, err := ledger.Acquire(lease, secret, holder, ttl, at)
	if err != nil {
		t.Fatalf("Acquire(%q, %q, %q, %d, %d) failed: %v", lease, secret, holder, ttl, at, err)
	}
	return record
}

func mustRenewLease(t *testing.T, ledger *impl.SecretLeaseLedger, lease, holder string, ttl int64, baseGeneration uint64, at int64) impl.LeaseRecord {
	t.Helper()
	record, err := ledger.Renew(lease, holder, ttl, baseGeneration, at)
	if err != nil {
		t.Fatalf("Renew(%q, %q, %d, %d, %d) failed: %v", lease, holder, ttl, baseGeneration, at, err)
	}
	return record
}

func TestConstructorNormalizesZeroConfig(t *testing.T) {
	ledger := impl.NewSecretLeaseLedger(impl.Config{})
	want := impl.Config{MaxLeases: 500000, MaxPerHolder: 64, ExpireBatch: 4096, DefaultTTL: 100}
	if got := ledger.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if ledger.LeaseCount() != 0 || ledger.ActiveCount() != 0 || ledger.HolderCount() != 0 || ledger.Sequence() != 0 {
		t.Fatalf("fresh ledger reports leases %d, active %d, holders %d, sequence %d; want all zero",
			ledger.LeaseCount(), ledger.ActiveCount(), ledger.HolderCount(), ledger.Sequence())
	}
	if err := ledger.Configure(leaseConfig(64, 4, 8, 10)); err != nil {
		t.Fatalf("Configure(valid) = %v, want nil", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	ledger := impl.NewSecretLeaseLedger(leaseConfig(64, 4, 8, 10))
	if err := ledger.Configure(leaseConfig(0, 4, 8, 10)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero lease ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(leaseConfig(2000001, 4, 8, 10)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized lease ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(leaseConfig(64, 0, 8, 10)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero holder ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(leaseConfig(64, 4097, 8, 10)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized holder ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(leaseConfig(64, 65, 8, 10)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(holder ceiling above lease ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(leaseConfig(64, 4, 0, 10)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero expire batch) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(leaseConfig(64, 4, 8, 0)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero default duration) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(leaseConfig(64, 4, 8, 1000001)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized default duration) = %v, want %v", err, impl.ErrBadConfig)
	}
}

func TestConfigureRejectsLeaseCeilingBelowUsage(t *testing.T) {
	ledger := impl.NewSecretLeaseLedger(leaseConfig(16, 4, 4, 10))
	mustAcquireLease(t, ledger, leaseID(1), secretID(1), holderID(1), 10, 1)
	mustAcquireLease(t, ledger, leaseID(2), secretID(2), holderID(1), 10, 2)
	mustAcquireLease(t, ledger, leaseID(3), secretID(3), holderID(2), 10, 3)
	if err := ledger.Configure(leaseConfig(2, 4, 4, 10)); !errors.Is(err, impl.ErrBudgetBelowUsage) {
		t.Fatalf("Configure(ceiling below leases) = %v, want %v", err, impl.ErrBudgetBelowUsage)
	}
}

func TestAcquireAssignsGenerationAndIndexesHolder(t *testing.T) {
	ledger := impl.NewSecretLeaseLedger(leaseConfig(16, 4, 8, 10))

	record := mustAcquireLease(t, ledger, leaseID(1), secretID(1), holderID(1), 10, 100)
	wantRecord := impl.LeaseRecord{
		ID:         leaseID(1),
		Secret:     secretID(1),
		Holder:     holderID(1),
		Generation: 1,
		TTL:        10,
		AcquiredAt: 100,
		ExpiresAt:  110,
		Renewals:   0,
		Active:     true,
	}
	if record != wantRecord {
		t.Fatalf("Acquire() = %+v, want %+v", record, wantRecord)
	}
	second := mustAcquireLease(t, ledger, leaseID(2), secretID(2), holderID(1), 0, 101)
	if second.Generation != 1 || second.TTL != 10 || second.ExpiresAt != 111 {
		t.Fatalf("second acquisition = %+v, want generation 1 with the default duration of 10", second)
	}
	if ledger.LeaseCount() != 2 || ledger.ActiveCount() != 2 || ledger.HolderCount() != 1 {
		t.Fatalf("gauges = leases %d, active %d, holders %d; want 2, 2, 1",
			ledger.LeaseCount(), ledger.ActiveCount(), ledger.HolderCount())
	}
	if ledger.Sequence() != 2 {
		t.Fatalf("Sequence() = %d, want 2", ledger.Sequence())
	}

	summary, err := ledger.LeaseReport(leaseID(1))
	if err != nil {
		t.Fatalf("LeaseReport() failed: %v", err)
	}
	wantSummary := impl.LeaseSummary{
		ID:         leaseID(1),
		Secret:     secretID(1),
		Holder:     holderID(1),
		Generation: 1,
		TTL:        10,
		ExpiresAt:  110,
		Renewals:   0,
		Active:     true,
	}
	if summary != wantSummary {
		t.Fatalf("LeaseReport() = %+v, want %+v", summary, wantSummary)
	}
	holder, err := ledger.HolderReport(holderID(1))
	if err != nil {
		t.Fatalf("HolderReport() failed: %v", err)
	}
	wantHolder := impl.HolderSummary{Holder: holderID(1), Leases: 2, Active: 2, Renewals: 0}
	if holder != wantHolder {
		t.Fatalf("HolderReport() = %+v, want %+v", holder, wantHolder)
	}
	leases, err := ledger.LeasesOf(holderID(1))
	if err != nil || len(leases) != 2 || leases[0].ID != leaseID(1) || leases[1].ID != leaseID(2) {
		t.Fatalf("LeasesOf() = %+v/%v, want both leases in identifier order", leases, err)
	}
	recent, err := ledger.RecentLeases(1)
	if err != nil || len(recent) != 1 || recent[0].ID != leaseID(2) {
		t.Fatalf("RecentLeases(1) = %+v/%v, want only %q", recent, err, leaseID(2))
	}
	generation, ok := ledger.Generation(leaseID(1))
	if !ok || generation != 1 {
		t.Fatalf("Generation() = %d/%v, want 1", generation, ok)
	}
	remaining, ok := ledger.Remaining(leaseID(1), 105)
	if !ok || remaining != 5 {
		t.Fatalf("Remaining() = %d/%v, want 5", remaining, ok)
	}
	stats := ledger.Stats()
	if stats.Acquired != 2 || stats.Leases != 2 || stats.Active != 2 || stats.Holders != 1 || stats.Capacity != 16 {
		t.Fatalf("Stats() = %+v, want two acquired leases with capacity 16", stats)
	}
}

func TestRenewBumpsGenerationAndExtendsExpiry(t *testing.T) {
	ledger := impl.NewSecretLeaseLedger(leaseConfig(16, 4, 8, 10))
	mustAcquireLease(t, ledger, leaseID(1), secretID(1), holderID(1), 10, 100)

	renewed := mustRenewLease(t, ledger, leaseID(1), holderID(1), 20, 1, 105)
	want := impl.LeaseRecord{
		ID:         leaseID(1),
		Secret:     secretID(1),
		Holder:     holderID(1),
		Generation: 2,
		TTL:        20,
		AcquiredAt: 100,
		ExpiresAt:  125,
		Renewals:   1,
		Active:     true,
	}
	if renewed != want {
		t.Fatalf("Renew() = %+v, want %+v", renewed, want)
	}
	if remaining, ok := ledger.Remaining(leaseID(1), 105); !ok || remaining != 20 {
		t.Fatalf("Remaining() = %d/%v, want 20", remaining, ok)
	}
	if _, err := ledger.Renew(leaseID(1), holderID(1), 20, 1, 106); !errors.Is(err, impl.ErrGenerationConflict) {
		t.Fatalf("Renew(stale generation) = %v, want %v", err, impl.ErrGenerationConflict)
	}
	if _, err := ledger.Renew(leaseID(1), holderID(1), 20, 2, 126); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("Renew(after deadline) = %v, want %v", err, impl.ErrLeaseExpired)
	}
	summary, err := ledger.LeaseReport(leaseID(1))
	if err != nil || summary.Generation != 2 || summary.Renewals != 1 {
		t.Fatalf("LeaseReport() = %+v/%v, want generation 2 with one renewal", summary, err)
	}
	if stats := ledger.Stats(); stats.Renewed != 1 || stats.Active != 1 {
		t.Fatalf("Stats() = %+v, want one renewal over one active lease", stats)
	}
}

func TestReleaseFreesHolderSlot(t *testing.T) {
	ledger := impl.NewSecretLeaseLedger(leaseConfig(16, 2, 8, 10))
	mustAcquireLease(t, ledger, leaseID(1), secretID(1), holderID(1), 10, 0)
	mustAcquireLease(t, ledger, leaseID(2), secretID(2), holderID(1), 10, 1)

	released, err := ledger.Release(leaseID(1), holderID(1), 2)
	if err != nil {
		t.Fatalf("Release() failed: %v", err)
	}
	if released.Active {
		t.Fatalf("Release() = %+v, want an inactive lease", released)
	}
	if _, err := ledger.Renew(leaseID(1), holderID(1), 10, 1, 3); !errors.Is(err, impl.ErrLeaseInactive) {
		t.Fatalf("Renew(released) = %v, want %v", err, impl.ErrLeaseInactive)
	}
	holder, err := ledger.HolderReport(holderID(1))
	if err != nil || holder.Leases != 2 || holder.Active != 1 {
		t.Fatalf("HolderReport() = %+v/%v, want two retained leases with one active", holder, err)
	}
	third := mustAcquireLease(t, ledger, leaseID(3), secretID(3), holderID(1), 10, 4)
	if third.Generation != 1 || ledger.ActiveCount() != 2 {
		t.Fatalf("replacement acquisition = %+v, want one active generation after release", third)
	}
	if _, err := ledger.Release(leaseID(1), holderID(2), 5); !errors.Is(err, impl.ErrHolderMismatch) {
		t.Fatalf("Release(wrong holder) = %v, want %v", err, impl.ErrHolderMismatch)
	}
	if stats := ledger.Stats(); stats.Released != 1 || stats.Acquired != 3 || stats.Active != 2 {
		t.Fatalf("Stats() = %+v, want one release among three acquisitions", stats)
	}
}

func TestRevokeMarksLeaseInactive(t *testing.T) {
	ledger := impl.NewSecretLeaseLedger(leaseConfig(16, 4, 8, 10))
	mustAcquireLease(t, ledger, leaseID(1), secretID(1), holderID(1), 10, 100)

	revoked, err := ledger.Revoke(leaseID(1), 5)
	if err != nil {
		t.Fatalf("Revoke() failed: %v", err)
	}
	if revoked.Active || revoked.Generation != 1 {
		t.Fatalf("Revoke() = %+v, want an inactive generation-one lease", revoked)
	}
	if _, err := ledger.Renew(leaseID(1), holderID(1), 10, 1, 6); !errors.Is(err, impl.ErrLeaseInactive) {
		t.Fatalf("Renew(revoked) = %v, want %v", err, impl.ErrLeaseInactive)
	}
	summary, err := ledger.LeaseReport(leaseID(1))
	if err != nil || summary.Active {
		t.Fatalf("LeaseReport() = %+v/%v, want the revoked lease retained and inactive", summary, err)
	}
	holder, err := ledger.HolderReport(holderID(1))
	if err != nil || holder.Leases != 1 || holder.Active != 0 {
		t.Fatalf("HolderReport() = %+v/%v, want one retained lease with none active", holder, err)
	}
	if stats := ledger.Stats(); stats.Revoked != 1 || stats.Active != 0 || stats.Leases != 1 {
		t.Fatalf("Stats() = %+v, want one revocation over one retained lease", stats)
	}
}

func TestTransferMovesHolderIndex(t *testing.T) {
	ledger := impl.NewSecretLeaseLedger(leaseConfig(16, 4, 8, 10))
	mustAcquireLease(t, ledger, leaseID(1), secretID(1), holderID(1), 10, 100)

	moved, err := ledger.Transfer(leaseID(1), holderID(1), holderID(2), 1, 5)
	if err != nil {
		t.Fatalf("Transfer() failed: %v", err)
	}
	if moved.Holder != holderID(2) || moved.Generation != 2 || !moved.Active {
		t.Fatalf("Transfer() = %+v, want holder two at generation 2", moved)
	}
	if _, err := ledger.HolderReport(holderID(1)); !errors.Is(err, impl.ErrHolderUnknown) {
		t.Fatalf("HolderReport(source) = %v, want %v", err, impl.ErrHolderUnknown)
	}
	leases, err := ledger.LeasesOf(holderID(2))
	if err != nil || len(leases) != 1 || leases[0].ID != leaseID(1) {
		t.Fatalf("LeasesOf(target) = %+v/%v, want the moved lease", leases, err)
	}
	if _, err := ledger.Transfer(leaseID(1), holderID(2), holderID(3), 1, 6); !errors.Is(err, impl.ErrGenerationConflict) {
		t.Fatalf("Transfer(stale generation) = %v, want %v", err, impl.ErrGenerationConflict)
	}
	unchanged, err := ledger.Transfer(leaseID(1), holderID(2), holderID(2), 2, 7)
	if err != nil || unchanged != moved {
		t.Fatalf("Transfer(same holder) = %+v/%v, want the generation-two record kept", unchanged, err)
	}
	if stats := ledger.Stats(); stats.Transferred != 1 || stats.Holders != 1 {
		t.Fatalf("Stats() = %+v, want one transfer and one holder", stats)
	}
}

func TestAcquireRejectsInvalidInput(t *testing.T) {
	ledger := impl.NewSecretLeaseLedger(leaseConfig(16, 4, 8, 10))
	mustAcquireLease(t, ledger, leaseID(1), secretID(1), holderID(1), 10, 1)

	if _, err := ledger.Acquire("", secretID(2), holderID(1), 10, 2); !errors.Is(err, impl.ErrInvalidLease) {
		t.Fatalf("Acquire(empty lease) = %v, want %v", err, impl.ErrInvalidLease)
	}
	if _, err := ledger.Acquire(strings.Repeat("l", impl.MaxLeaseIDBytes+1), secretID(2), holderID(1), 10, 2); !errors.Is(err, impl.ErrInvalidLease) {
		t.Fatalf("Acquire(oversized lease) = %v, want %v", err, impl.ErrInvalidLease)
	}
	if _, err := ledger.Acquire("bad lease", secretID(2), holderID(1), 10, 2); !errors.Is(err, impl.ErrInvalidLease) {
		t.Fatalf("Acquire(whitespace lease) = %v, want %v", err, impl.ErrInvalidLease)
	}
	if _, err := ledger.Acquire(leaseID(2), "", holderID(1), 10, 2); !errors.Is(err, impl.ErrInvalidSecret) {
		t.Fatalf("Acquire(empty secret) = %v, want %v", err, impl.ErrInvalidSecret)
	}
	if _, err := ledger.Acquire(leaseID(2), strings.Repeat("s", impl.MaxSecretIDBytes+1), holderID(1), 10, 2); !errors.Is(err, impl.ErrInvalidSecret) {
		t.Fatalf("Acquire(oversized secret) = %v, want %v", err, impl.ErrInvalidSecret)
	}
	if _, err := ledger.Acquire(leaseID(2), "bad secret", holderID(1), 10, 2); !errors.Is(err, impl.ErrInvalidSecret) {
		t.Fatalf("Acquire(whitespace secret) = %v, want %v", err, impl.ErrInvalidSecret)
	}
	if _, err := ledger.Acquire(leaseID(2), secretID(2), "", 10, 2); !errors.Is(err, impl.ErrInvalidHolder) {
		t.Fatalf("Acquire(empty holder) = %v, want %v", err, impl.ErrInvalidHolder)
	}
	if _, err := ledger.Acquire(leaseID(2), secretID(2), strings.Repeat("h", impl.MaxHolderIDBytes+1), 10, 2); !errors.Is(err, impl.ErrInvalidHolder) {
		t.Fatalf("Acquire(oversized holder) = %v, want %v", err, impl.ErrInvalidHolder)
	}
	if _, err := ledger.Acquire(leaseID(2), secretID(2), "bad holder", 10, 2); !errors.Is(err, impl.ErrInvalidHolder) {
		t.Fatalf("Acquire(whitespace holder) = %v, want %v", err, impl.ErrInvalidHolder)
	}
	if _, err := ledger.Acquire(leaseID(2), secretID(2), holderID(1), -1, 2); !errors.Is(err, impl.ErrInvalidTTL) {
		t.Fatalf("Acquire(negative duration) = %v, want %v", err, impl.ErrInvalidTTL)
	}
	if _, err := ledger.Acquire(leaseID(2), secretID(2), holderID(1), 1000001, 2); !errors.Is(err, impl.ErrInvalidTTL) {
		t.Fatalf("Acquire(oversized duration) = %v, want %v", err, impl.ErrInvalidTTL)
	}
	if _, err := ledger.Acquire(leaseID(1), secretID(2), holderID(1), 10, 2); !errors.Is(err, impl.ErrLeaseExists) {
		t.Fatalf("Acquire(duplicate) = %v, want %v", err, impl.ErrLeaseExists)
	}
	stats := ledger.Stats()
	if stats.Invalid != 11 || stats.Acquired != 1 || stats.Leases != 1 {
		t.Fatalf("Stats() = %+v, want eleven structural rejections and one lease", stats)
	}
}

func TestRenewRejectsWrongHolderAndBadGeneration(t *testing.T) {
	ledger := impl.NewSecretLeaseLedger(leaseConfig(16, 4, 8, 10))
	mustAcquireLease(t, ledger, leaseID(1), secretID(1), holderID(1), 10, 100)

	if _, err := ledger.Renew(leaseID(1), holderID(2), 10, 1, 101); !errors.Is(err, impl.ErrHolderMismatch) {
		t.Fatalf("Renew(wrong holder) = %v, want %v", err, impl.ErrHolderMismatch)
	}
	if _, err := ledger.Renew(leaseID(1), holderID(1), 10, 9, 101); !errors.Is(err, impl.ErrGenerationConflict) {
		t.Fatalf("Renew(stale generation) = %v, want %v", err, impl.ErrGenerationConflict)
	}
	if _, err := ledger.Renew(leaseID(1), holderID(1), 10, 1, 110); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("Renew(at deadline) = %v, want %v", err, impl.ErrLeaseExpired)
	}
	if _, err := ledger.Release(leaseID(1), holderID(1), 111); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("Release(after deadline) = %v, want %v", err, impl.ErrLeaseExpired)
	}
	summary, err := ledger.LeaseReport(leaseID(1))
	if err != nil || summary.Generation != 1 || !summary.Active {
		t.Fatalf("LeaseReport() = %+v/%v, want the failed attempts to leave generation 1 active", summary, err)
	}
	if result, err := ledger.Expire(110); err != nil || result.Expired != 1 || result.Active != 0 {
		t.Fatalf("Expire() = %+v/%v, want the expired lease reclaimed", result, err)
	}
	if _, err := ledger.Renew(leaseID(1), holderID(1), 10, 1, 112); !errors.Is(err, impl.ErrLeaseInactive) {
		t.Fatalf("Renew(reclaimed) = %v, want %v", err, impl.ErrLeaseInactive)
	}
}

func TestUnknownLeaseOperationsRejected(t *testing.T) {
	ledger := impl.NewSecretLeaseLedger(leaseConfig(16, 4, 8, 10))
	if _, err := ledger.LeaseReport(leaseID(9)); !errors.Is(err, impl.ErrLeaseUnknown) {
		t.Fatalf("LeaseReport(unknown) = %v, want %v", err, impl.ErrLeaseUnknown)
	}
	if _, err := ledger.HolderReport(holderID(9)); !errors.Is(err, impl.ErrHolderUnknown) {
		t.Fatalf("HolderReport(unknown) = %v, want %v", err, impl.ErrHolderUnknown)
	}
	if _, err := ledger.LeasesOf(holderID(9)); !errors.Is(err, impl.ErrHolderUnknown) {
		t.Fatalf("LeasesOf(unknown) = %v, want %v", err, impl.ErrHolderUnknown)
	}
	if _, err := ledger.Release(leaseID(9), holderID(9), 1); !errors.Is(err, impl.ErrLeaseUnknown) {
		t.Fatalf("Release(unknown) = %v, want %v", err, impl.ErrLeaseUnknown)
	}
	if _, err := ledger.Revoke(leaseID(9), 1); !errors.Is(err, impl.ErrLeaseUnknown) {
		t.Fatalf("Revoke(unknown) = %v, want %v", err, impl.ErrLeaseUnknown)
	}
	if _, err := ledger.Transfer(leaseID(9), holderID(1), holderID(2), 1, 1); !errors.Is(err, impl.ErrLeaseUnknown) {
		t.Fatalf("Transfer(unknown) = %v, want %v", err, impl.ErrLeaseUnknown)
	}
	if _, ok := ledger.Generation(leaseID(9)); ok {
		t.Fatalf("Generation(unknown) is known")
	}
	if _, ok := ledger.Remaining(leaseID(9), 1); ok {
		t.Fatalf("Remaining(unknown) is known")
	}
}

func TestPerHolderCeilingRejectsAcquire(t *testing.T) {
	ledger := impl.NewSecretLeaseLedger(leaseConfig(8, 2, 4, 10))
	mustAcquireLease(t, ledger, leaseID(1), secretID(1), holderID(1), 10, 1)
	mustAcquireLease(t, ledger, leaseID(2), secretID(2), holderID(1), 10, 2)
	if _, err := ledger.Acquire(leaseID(3), secretID(3), holderID(1), 10, 3); !errors.Is(err, impl.ErrHolderFull) {
		t.Fatalf("Acquire(full holder) = %v, want %v", err, impl.ErrHolderFull)
	}
	mustAcquireLease(t, ledger, leaseID(3), secretID(3), holderID(2), 10, 4)
	holder, err := ledger.HolderReport(holderID(1))
	if err != nil || holder.Leases != 2 || holder.Active != 2 {
		t.Fatalf("HolderReport() = %+v/%v, want the rejected acquisition not counted", holder, err)
	}
	if ledger.ActiveCount() != 3 || ledger.LeaseCount() != 3 {
		t.Fatalf("gauges = active %d, leases %d; want 3 and 3", ledger.ActiveCount(), ledger.LeaseCount())
	}
}

func TestLeaseCeilingAndExpireReclaim(t *testing.T) {
	ledger := impl.NewSecretLeaseLedger(leaseConfig(2, 2, 2, 10))
	mustAcquireLease(t, ledger, leaseID(1), secretID(1), holderID(1), 10, 100)
	mustAcquireLease(t, ledger, leaseID(2), secretID(2), holderID(2), 10, 101)
	if _, err := ledger.Acquire(leaseID(3), secretID(3), holderID(3), 10, 102); !errors.Is(err, impl.ErrLeaseBudget) {
		t.Fatalf("Acquire(full ledger) = %v, want %v", err, impl.ErrLeaseBudget)
	}
	due, err := ledger.Expiring(110, 10)
	if err != nil || len(due) != 1 || due[0].ID != leaseID(1) {
		t.Fatalf("Expiring(at 110) = %+v/%v, want only the first lease due", due, err)
	}
	due, err = ledger.Expiring(111, 10)
	if err != nil || len(due) != 2 || due[0].ID != leaseID(1) || due[1].ID != leaseID(2) {
		t.Fatalf("Expiring(at 111) = %+v/%v, want both leases earliest deadline first", due, err)
	}
	result, err := ledger.Expire(111)
	if err != nil {
		t.Fatalf("Expire() failed: %v", err)
	}
	if result.Expired != 2 || result.Remaining != 0 || result.Active != 0 {
		t.Fatalf("Expire() = %+v, want both leases reclaimed", result)
	}
	third := mustAcquireLease(t, ledger, leaseID(3), secretID(3), holderID(3), 10, 112)
	if third.Generation != 1 || third.ExpiresAt != 122 {
		t.Fatalf("Acquire(after reclaim) = %+v, want a fresh generation one lease", third)
	}
	if stats := ledger.Stats(); stats.Expired != 2 || stats.Acquired != 3 || stats.Active != 1 {
		t.Fatalf("Stats() = %+v, want two expired leases and one active replacement", stats)
	}
}

func TestSnapshotRestorePreservesLeasesAndHolders(t *testing.T) {
	ledger := impl.NewSecretLeaseLedger(leaseConfig(16, 4, 4, 10))
	mustAcquireLease(t, ledger, leaseID(1), secretID(1), holderID(1), 10, 0)
	mustRenewLease(t, ledger, leaseID(1), holderID(1), 20, 1, 5)
	mustAcquireLease(t, ledger, leaseID(2), secretID(2), holderID(1), 10, 1)
	mustRenewLease(t, ledger, leaseID(2), holderID(1), 10, 1, 2)
	mustAcquireLease(t, ledger, leaseID(3), secretID(3), holderID(2), 10, 2)
	if _, err := ledger.Release(leaseID(3), holderID(2), 3); err != nil {
		t.Fatalf("Release() failed: %v", err)
	}

	snapshot, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}

	mustRenewLease(t, ledger, leaseID(1), holderID(1), 5, 2, 4)
	mustAcquireLease(t, ledger, leaseID(4), secretID(4), holderID(3), 10, 5)
	if _, err := ledger.Revoke(leaseID(2), 6); err != nil {
		t.Fatalf("Revoke() after snapshot failed: %v", err)
	}

	if err := ledger.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if ledger.LeaseCount() != 3 || ledger.ActiveCount() != 2 || ledger.HolderCount() != 2 || ledger.Sequence() != 3 {
		t.Fatalf("gauges after restore = leases %d, active %d, holders %d, sequence %d; want 3, 2, 2, 3",
			ledger.LeaseCount(), ledger.ActiveCount(), ledger.HolderCount(), ledger.Sequence())
	}
	first, err := ledger.LeaseReport(leaseID(1))
	if err != nil || first.Generation != 2 || first.ExpiresAt != 25 || first.Renewals != 1 || !first.Active {
		t.Fatalf("restored first lease = %+v/%v, want generation 2 expiring at 25", first, err)
	}
	second, err := ledger.LeaseReport(leaseID(2))
	if err != nil || second.Generation != 2 || !second.Active {
		t.Fatalf("restored second lease = %+v/%v, want active generation 2", second, err)
	}
	third, err := ledger.LeaseReport(leaseID(3))
	if err != nil || third.Active || third.Holder != holderID(2) {
		t.Fatalf("restored third lease = %+v/%v, want the released lease retained", third, err)
	}
	firstHolder, err := ledger.HolderReport(holderID(1))
	if err != nil || firstHolder.Leases != 2 || firstHolder.Active != 2 || firstHolder.Renewals != 2 {
		t.Fatalf("HolderReport(first) = %+v/%v, want two active leases with two renewals", firstHolder, err)
	}
	secondHolder, err := ledger.HolderReport(holderID(2))
	if err != nil || secondHolder.Leases != 1 || secondHolder.Active != 0 {
		t.Fatalf("HolderReport(second) = %+v/%v, want one retained inactive lease", secondHolder, err)
	}

	renewed := mustRenewLease(t, ledger, leaseID(1), holderID(1), 30, 2, 6)
	if renewed.Generation != 3 || renewed.ExpiresAt != 36 || renewed.Renewals != 2 {
		t.Fatalf("Renew(after restore) = %+v, want generation 3 expiring at 36", renewed)
	}
	moved, err := ledger.Transfer(leaseID(2), holderID(1), holderID(2), 2, 7)
	if err != nil || moved.Holder != holderID(2) || moved.Generation != 3 {
		t.Fatalf("Transfer(after restore) = %+v/%v, want holder two at generation 3", moved, err)
	}
	firstHolder, err = ledger.HolderReport(holderID(1))
	if err != nil || firstHolder.Leases != 1 || firstHolder.Active != 1 {
		t.Fatalf("HolderReport(first after transfer) = %+v/%v, want one active lease", firstHolder, err)
	}
	stats := ledger.Stats()
	if stats.Acquired != 3 || stats.Renewed != 3 || stats.Released != 1 || stats.Transferred != 1 || stats.Restores != 1 {
		t.Fatalf("Stats() = %+v, want the restored counters continued by the follow-up operations", stats)
	}

	if err := ledger.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if ledger.LeaseCount() != 3 || ledger.ActiveCount() != 2 {
		t.Fatalf("gauges after broken restore = leases %d, active %d; want 3 and 2", ledger.LeaseCount(), ledger.ActiveCount())
	}
}

func TestConcurrentDistinctLeasesRenewOnce(t *testing.T) {
	ledger := impl.NewSecretLeaseLedger(leaseConfig(64, 64, 8, 10))

	const workers = 24
	for i := 0; i < workers; i++ {
		mustAcquireLease(t, ledger, leaseID(i+1), secretID(i+1), holderID(1), 10, 100)
	}

	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			record, err := ledger.Renew(leaseID(i+1), holderID(1), 20, 1, 105)
			if err != nil {
				errs <- fmt.Errorf("Renew(%q): %w", leaseID(i+1), err)
				return
			}
			if record.Generation != 2 || record.Renewals != 1 || record.ExpiresAt != 125 {
				errs <- fmt.Errorf("Renew(%q) = %+v, want generation 2 with one renewal", leaseID(i+1), record)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	if failed := len(errs); failed != 0 {
		t.Fatalf("%d concurrent renewals failed: %v", failed, <-errs)
	}

	stats := ledger.Stats()
	if stats.Acquired != workers || stats.Renewed != workers || stats.Active != workers {
		t.Fatalf("Stats() = %+v, want %d acquisitions and renewals", stats, workers)
	}
	holder, err := ledger.HolderReport(holderID(1))
	if err != nil || holder.Leases != workers || holder.Active != workers || holder.Renewals != workers {
		t.Fatalf("HolderReport() = %+v/%v, want %d renewed leases", holder, err, workers)
	}
	for i := 0; i < workers; i++ {
		generation, ok := ledger.Generation(leaseID(i + 1))
		if !ok || generation != 2 {
			t.Fatalf("Generation(%q) = %d/%v, want 2", leaseID(i+1), generation, ok)
		}
	}
}
