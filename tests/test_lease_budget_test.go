package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-infra-range-lock-lease"
)

func TestLeaseQuotaEnforced(t *testing.T) {
	limits := testLeaseLimits()
	limits.MaxLeases = 2
	b := impl.NewRangeLeaseBroker(limits)
	offerTestLease(t, b, "store-q", "holder-a", 0, 10, 1000)
	offerTestLease(t, b, "store-q", "holder-a", 10, 20, 1000)
	if _, err := b.Offer(impl.LeaseOffer{StoreID: "store-q", Holder: "holder-a", Start: 20, End: 30}, 1000); !errors.Is(err, impl.ErrLeaseQuota) {
		t.Fatalf("offer over the lease quota error = %v, want ErrLeaseQuota", err)
	}
	if count := b.LeaseCount(); count != 2 {
		t.Fatalf("LeaseCount() = %d, want 2 after the rejected offer", count)
	}
}

func TestOfferRejectsSpanOverLimit(t *testing.T) {
	limits := testLeaseLimits()
	limits.MaxSpanBytes = 100
	b := impl.NewRangeLeaseBroker(limits)
	if _, err := b.Offer(impl.LeaseOffer{StoreID: "store-s", Holder: "holder-a", Start: 0, End: 200}, 1000); !errors.Is(err, impl.ErrSpanExceeded) {
		t.Fatalf("offer over the span limit error = %v, want ErrSpanExceeded", err)
	}
	if count := b.LeaseCount(); count != 0 {
		t.Fatalf("LeaseCount() = %d, want 0 after the rejected offer", count)
	}
}

func TestExportThenLoadPreservesLeaseChain(t *testing.T) {
	b := impl.NewRangeLeaseBroker(testLeaseLimits())
	first := activateTestLease(t, b, offerTestLease(t, b, "store-t", "holder-a", 0, 10, 1000).LeaseID, 1000)
	second := activateTestLease(t, b, offerTestLease(t, b, "store-t", "holder-b", 10, 20, 1000).LeaseID, 1000)
	if _, err := b.Drain(second.LeaseID, 1050); err != nil {
		t.Fatalf("Drain failed: %v", err)
	}
	data, err := b.ExportLeases()
	if err != nil {
		t.Fatalf("ExportLeases failed: %v", err)
	}
	restored := impl.NewRangeLeaseBroker(testLeaseLimits())
	if err := restored.LoadLeases(data); err != nil {
		t.Fatalf("LoadLeases failed: %v", err)
	}
	if count := restored.LeaseCount(); count != 2 {
		t.Fatalf("restored LeaseCount() = %d, want 2", count)
	}
	if active := restored.ActiveLeases(); active != 1 {
		t.Fatalf("restored ActiveLeases() = %d, want 1", active)
	}
	if generation := restored.Generation(); generation != 3 {
		t.Fatalf("restored Generation() = %d, want 3", generation)
	}
	firstView, ok := restored.LeaseOf(first.LeaseID)
	if !ok || firstView.Phase != impl.LeaseActive || firstView.ExpiresAt != 1100 || firstView.Generation != 1 {
		t.Fatalf("restored first lease = %+v/%v, want the active generation-1 lease", firstView, ok)
	}
	secondView, ok := restored.LeaseOf(second.LeaseID)
	if !ok || secondView.Phase != impl.LeaseDraining || secondView.ExpiresAt != 1100 || secondView.Generation != 2 {
		t.Fatalf("restored second lease = %+v/%v, want the draining generation-2 lease", secondView, ok)
	}
	if holder, ok := restored.CoveringHolder("store-t", 5); !ok || holder != "holder-a" {
		t.Fatalf("restored CoveringHolder = %q/%v, want holder-a", holder, ok)
	}
	if covering, ok := restored.Covering("store-t", 15); !ok || covering.Phase != impl.LeaseDraining {
		t.Fatalf("restored Covering(15) = %+v/%v, want the draining lease", covering, ok)
	}
	if stats := restored.Stats(); stats.Offers != 2 || stats.Activations != 2 || stats.Drains != 1 {
		t.Fatalf("restored stats = %+v, want two offers, two activations and one drain", stats)
	}
}

func TestLoadLeasesRejectsMalformedManifest(t *testing.T) {
	b := impl.NewRangeLeaseBroker(testLeaseLimits())
	cases := [][]byte{
		nil,
		[]byte("{"),
		[]byte(`{"generation":`),
	}
	for i, data := range cases {
		if err := b.LoadLeases(data); !errors.Is(err, impl.ErrBadManifest) {
			t.Fatalf("case %d: LoadLeases error = %v, want ErrBadManifest", i, err)
		}
	}
	if count := b.LeaseCount(); count != 0 {
		t.Fatalf("LeaseCount() = %d, want the broker untouched by malformed manifests", count)
	}
}

func TestConcurrentDifferentStoresGrantAll(t *testing.T) {
	b := impl.NewRangeLeaseBroker(testLeaseLimits())
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			store := fmt.Sprintf("store-%02d", i)
			holder := fmt.Sprintf("holder-%02d", i)
			lease, err := b.Offer(impl.LeaseOffer{StoreID: store, Holder: holder, Start: 0, End: 10}, 1000)
			if err != nil {
				errs[i] = err
				return
			}
			_, errs[i] = b.Activate(lease.LeaseID, 1000)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("lease %d failed: %v", i, err)
		}
	}
	if active := b.ActiveLeases(); active != workers {
		t.Fatalf("ActiveLeases() = %d, want %d after concurrent distinct stores", active, workers)
	}
	if count := b.LeaseCount(); count != workers {
		t.Fatalf("LeaseCount() = %d, want %d", count, workers)
	}
	if stores := b.StoreIDs(); len(stores) != workers {
		t.Fatalf("StoreIDs() = %v, want %d stores", stores, workers)
	}
	for i := 0; i < workers; i++ {
		store := fmt.Sprintf("store-%02d", i)
		holder, ok := b.CoveringHolder(store, 5)
		if !ok || holder != fmt.Sprintf("holder-%02d", i) {
			t.Fatalf("CoveringHolder(%s) = %q/%v, want the concurrent holder", store, holder, ok)
		}
	}
}
