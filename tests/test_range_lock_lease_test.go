package task

import (
	"errors"
	"testing"

	impl "gsb/batch69-go-infra-range-lock-lease"
)

func testLeaseLimits() impl.LeaseLimits {
	return impl.LeaseLimits{
		MaxLeases:         8,
		MaxHoldsPerHolder: 4,
		MaxSpanBytes:      4096,
		LeaseTTL:          100,
	}
}

func offerTestLease(t *testing.T, b *impl.RangeLeaseBroker, store, holder string, start, end, now int64) impl.LeaseView {
	t.Helper()
	lease, err := b.Offer(impl.LeaseOffer{StoreID: store, Holder: holder, Start: start, End: end}, now)
	if err != nil {
		t.Fatalf("Offer(%s,%s,%d,%d) failed: %v", store, holder, start, end, err)
	}
	return lease
}

func activateTestLease(t *testing.T, b *impl.RangeLeaseBroker, leaseID string, now int64) impl.LeaseView {
	t.Helper()
	lease, err := b.Activate(leaseID, now)
	if err != nil {
		t.Fatalf("Activate(%s,%d) failed: %v", leaseID, now, err)
	}
	return lease
}

func TestApplyLimitsReplacesLeaseBounds(t *testing.T) {
	b := impl.NewRangeLeaseBroker(testLeaseLimits())
	next := impl.LeaseLimits{
		MaxLeases:         12,
		MaxHoldsPerHolder: 6,
		MaxSpanBytes:      8192,
		LeaseTTL:          250,
	}
	if err := b.ApplyLimits(next); err != nil {
		t.Fatalf("ApplyLimits failed: %v", err)
	}
	if got := b.Limits(); got != next {
		t.Fatalf("Limits() = %+v, want %+v", got, next)
	}
}

func TestApplyLimitsRejectsInvalidBounds(t *testing.T) {
	b := impl.NewRangeLeaseBroker(testLeaseLimits())
	cases := []impl.LeaseLimits{
		{MaxLeases: 0, MaxHoldsPerHolder: 4, MaxSpanBytes: 4096, LeaseTTL: 100},
		{MaxLeases: 8, MaxHoldsPerHolder: 0, MaxSpanBytes: 4096, LeaseTTL: 100},
		{MaxLeases: 8, MaxHoldsPerHolder: 4, MaxSpanBytes: 0, LeaseTTL: 100},
		{MaxLeases: 8, MaxHoldsPerHolder: 4, MaxSpanBytes: 4096, LeaseTTL: 0},
	}
	for i, limits := range cases {
		if err := b.ApplyLimits(limits); !errors.Is(err, impl.ErrInvalidLimit) {
			t.Fatalf("case %d: ApplyLimits(%+v) error = %v, want ErrInvalidLimit", i, limits, err)
		}
	}
}

func TestOfferRecordsOfferedLease(t *testing.T) {
	b := impl.NewRangeLeaseBroker(testLeaseLimits())
	lease, err := b.Offer(impl.LeaseOffer{StoreID: "store-a", Holder: "holder-a", Start: 0, End: 10}, 1000)
	if err != nil {
		t.Fatalf("Offer failed: %v", err)
	}
	if lease.StoreID != "store-a" || lease.Holder != "holder-a" ||
		lease.Start != 0 || lease.End != 10 ||
		lease.Phase != impl.LeaseOffered || lease.Generation != 1 || lease.ExpiresAt != 1100 {
		t.Fatalf("lease = %+v, want an offered reservation expiring at 1100", lease)
	}
	stored, ok := b.LeaseOf(lease.LeaseID)
	if !ok || stored.Phase != impl.LeaseOffered {
		t.Fatalf("stored lease = %+v/%v, want the offered lease", stored, ok)
	}
	if pending := b.PendingOffers(); pending != 1 {
		t.Fatalf("PendingOffers() = %d, want 1", pending)
	}
	if count := b.LeaseCount(); count != 1 {
		t.Fatalf("LeaseCount() = %d, want 1", count)
	}
	if count := b.HolderCount(); count != 1 {
		t.Fatalf("HolderCount() = %d, want 1", count)
	}
	if stats := b.Stats(); stats.Offers != 1 {
		t.Fatalf("stats = %+v, want one offer", stats)
	}
}

func TestActivateReportsActiveLease(t *testing.T) {
	b := impl.NewRangeLeaseBroker(testLeaseLimits())
	offered := offerTestLease(t, b, "store-b", "holder-a", 0, 10, 1000)
	lease, err := b.Activate(offered.LeaseID, 1000)
	if err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	if lease.Phase != impl.LeaseActive || lease.ExpiresAt != 1100 || lease.Generation != 1 {
		t.Fatalf("lease = %+v, want an active lease expiring at 1100", lease)
	}
	if active := b.ActiveLeases(); active != 1 {
		t.Fatalf("ActiveLeases() = %d, want 1", active)
	}
	if pending := b.PendingOffers(); pending != 0 {
		t.Fatalf("PendingOffers() = %d, want 0 after activation", pending)
	}
	if stats := b.Stats(); stats.Activations != 1 {
		t.Fatalf("stats = %+v, want one activation", stats)
	}
}

func TestDrainThenMergeAdjacent(t *testing.T) {
	b := impl.NewRangeLeaseBroker(testLeaseLimits())
	first := activateTestLease(t, b, offerTestLease(t, b, "store-c", "holder-a", 0, 10, 1000).LeaseID, 1000)
	second := activateTestLease(t, b, offerTestLease(t, b, "store-c", "holder-a", 10, 20, 1000).LeaseID, 1000)
	if _, err := b.Drain(first.LeaseID, 1050); err != nil {
		t.Fatalf("Drain(first) failed: %v", err)
	}
	if _, err := b.Drain(second.LeaseID, 1050); err != nil {
		t.Fatalf("Drain(second) failed: %v", err)
	}
	merged, err := b.MergeAdjacent("store-c", "holder-a")
	if err != nil {
		t.Fatalf("MergeAdjacent failed: %v", err)
	}
	if merged.Start != 0 || merged.End != 20 || merged.Phase != impl.LeaseActive || merged.Generation != 3 {
		t.Fatalf("merged lease = %+v, want the active [0,20) lease at generation 3", merged)
	}
	if active := b.ActiveLeases(); active != 1 {
		t.Fatalf("ActiveLeases() = %d, want 1 after the merge", active)
	}
	old, ok := b.LeaseOf(first.LeaseID)
	if !ok || old.Phase != impl.LeaseMerged {
		t.Fatalf("old lease = %+v/%v, want the merged phase", old, ok)
	}
	if stats := b.Stats(); stats.Merges != 1 {
		t.Fatalf("stats = %+v, want one merge", stats)
	}
}

func TestHandoffAdvancesHolderGeneration(t *testing.T) {
	b := impl.NewRangeLeaseBroker(testLeaseLimits())
	lease := activateTestLease(t, b, offerTestLease(t, b, "store-d", "holder-a", 0, 10, 1000).LeaseID, 1000)
	if _, err := b.Drain(lease.LeaseID, 1050); err != nil {
		t.Fatalf("Drain failed: %v", err)
	}
	handed, err := b.Handoff(lease.LeaseID, "holder-b", 1060)
	if err != nil {
		t.Fatalf("Handoff failed: %v", err)
	}
	if handed.Holder != "holder-b" || handed.Phase != impl.LeaseActive ||
		handed.Generation != 2 || handed.ExpiresAt != 1160 {
		t.Fatalf("handed lease = %+v, want holder-b active at generation 2", handed)
	}
	holder, ok := b.CoveringHolder("store-d", 5)
	if !ok || holder != "holder-b" {
		t.Fatalf("CoveringHolder = %q/%v, want holder-b", holder, ok)
	}
	if stats := b.Stats(); stats.Handoffs != 1 || stats.Drains != 1 {
		t.Fatalf("stats = %+v, want one handoff and one drain", stats)
	}
}

func TestOfferRejectsOverlappingRange(t *testing.T) {
	b := impl.NewRangeLeaseBroker(testLeaseLimits())
	offerTestLease(t, b, "store-e", "holder-a", 0, 10, 1000)
	if _, err := b.Offer(impl.LeaseOffer{StoreID: "store-e", Holder: "holder-b", Start: 5, End: 15}, 1000); !errors.Is(err, impl.ErrRangeOverlap) {
		t.Fatalf("overlapping offer error = %v, want ErrRangeOverlap", err)
	}
	if count := b.LeaseCount(); count != 1 {
		t.Fatalf("LeaseCount() = %d, want 1 after the rejected offer", count)
	}
	if stats := b.Stats(); stats.Overlaps != 1 {
		t.Fatalf("stats = %+v, want one overlap", stats)
	}
}

func TestActivateRejectsExpiredOffer(t *testing.T) {
	b := impl.NewRangeLeaseBroker(testLeaseLimits())
	offered := offerTestLease(t, b, "store-f", "holder-a", 0, 10, 1000)
	if _, err := b.Activate(offered.LeaseID, 1101); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("activation after the reservation expired error = %v, want ErrLeaseExpired", err)
	}
	if active := b.ActiveLeases(); active != 0 {
		t.Fatalf("ActiveLeases() = %d, want 0 after the expired activation", active)
	}
	if stats := b.Stats(); stats.Expired != 1 {
		t.Fatalf("stats = %+v, want one expired reservation", stats)
	}
}

func TestRenewRejectsDrainingLease(t *testing.T) {
	b := impl.NewRangeLeaseBroker(testLeaseLimits())
	lease := activateTestLease(t, b, offerTestLease(t, b, "store-g", "holder-a", 0, 10, 1000).LeaseID, 1000)
	if _, err := b.Drain(lease.LeaseID, 1050); err != nil {
		t.Fatalf("Drain failed: %v", err)
	}
	if _, err := b.Renew(lease.LeaseID, 1050); !errors.Is(err, impl.ErrLeasePhase) {
		t.Fatalf("renew of a draining lease error = %v, want ErrLeasePhase", err)
	}
	stored, ok := b.LeaseOf(lease.LeaseID)
	if !ok || stored.Phase != impl.LeaseDraining || stored.ExpiresAt != 1100 {
		t.Fatalf("lease = %+v/%v, want the draining lease unchanged", stored, ok)
	}
	if stats := b.Stats(); stats.Renewals != 0 {
		t.Fatalf("stats = %+v, want no renewal", stats)
	}
}

func TestOfferRejectsRetiredHolder(t *testing.T) {
	b := impl.NewRangeLeaseBroker(testLeaseLimits())
	if err := b.SetHolderState("holder-b", impl.HolderRetired); err != nil {
		t.Fatalf("SetHolderState failed: %v", err)
	}
	if _, err := b.Offer(impl.LeaseOffer{StoreID: "store-h", Holder: "holder-b", Start: 0, End: 10}, 1000); !errors.Is(err, impl.ErrHolderRetired) {
		t.Fatalf("offer by a retired holder error = %v, want ErrHolderRetired", err)
	}
	if count := b.LeaseCount(); count != 0 {
		t.Fatalf("LeaseCount() = %d, want 0 after the rejected offer", count)
	}
}
