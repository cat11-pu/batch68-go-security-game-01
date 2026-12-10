package task

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-container-image-lease"
)

func leaseConfig(ttl, maxLeases, maxPerHolder, sweepBatch int) impl.Config {
	return impl.Config{
		LeaseTTL:     int64(ttl),
		MaxLeases:    maxLeases,
		MaxPerHolder: maxPerHolder,
		SweepBatch:   sweepBatch,
	}
}

func leaseImage(i int) string {
	return fmt.Sprintf("image-%02d", i)
}

func leaseLayer(i int) string {
	return fmt.Sprintf("layer-%02d", i)
}

func leaseHolder(i int) string {
	return fmt.Sprintf("scanner-%02d", i)
}

func mustRegisterImage(t *testing.T, registry *impl.LeaseRegistry, image string, layers []string, at int64) impl.ImageRecord {
	t.Helper()
	record, err := registry.RegisterImage(image, layers, at)
	if err != nil {
		t.Fatalf("RegisterImage(%q, %v, %d) failed: %v", image, layers, at, err)
	}
	return record
}

func mustAcquireLease(t *testing.T, registry *impl.LeaseRegistry, image, holder string, at int64) impl.LeaseGrant {
	t.Helper()
	grant, err := registry.Acquire(image, holder, at)
	if err != nil {
		t.Fatalf("Acquire(%q, %q, %d) failed: %v", image, holder, at, err)
	}
	return grant
}

func TestConstructorNormalizesZeroConfig(t *testing.T) {
	registry := impl.NewLeaseRegistry(impl.Config{})
	want := impl.Config{LeaseTTL: 300, MaxLeases: 50000, MaxPerHolder: 16, SweepBatch: 4096}
	if got := registry.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if registry.ImageCount() != 0 || registry.LayerCount() != 0 || registry.LeaseCount() != 0 || registry.Sequence() != 0 {
		t.Fatalf("fresh registry reports images %d, layers %d, leases %d, sequence %d; want all zero",
			registry.ImageCount(), registry.LayerCount(), registry.LeaseCount(), registry.Sequence())
	}
	if err := registry.Configure(leaseConfig(10, 64, 4, 8)); err != nil {
		t.Fatalf("Configure(valid) = %v, want nil", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	registry := impl.NewLeaseRegistry(leaseConfig(10, 64, 4, 8))
	if err := registry.Configure(leaseConfig(0, 64, 4, 8)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero TTL) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := registry.Configure(leaseConfig(86401, 64, 4, 8)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized TTL) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := registry.Configure(leaseConfig(10, 4, 8, 8)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(holder ceiling above lease ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := registry.Configure(leaseConfig(10, 64, 4, 0)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero sweep batch) = %v, want %v", err, impl.ErrBadConfig)
	}
}

func TestConfigureRejectsCeilingBelowHeldLeases(t *testing.T) {
	registry := impl.NewLeaseRegistry(leaseConfig(10, 8, 4, 4))
	mustRegisterImage(t, registry, leaseImage(1), []string{leaseLayer(1)}, 1)
	mustRegisterImage(t, registry, leaseImage(2), []string{leaseLayer(2)}, 2)
	mustAcquireLease(t, registry, leaseImage(1), leaseHolder(1), 3)
	mustAcquireLease(t, registry, leaseImage(2), leaseHolder(2), 4)
	if err := registry.Configure(leaseConfig(10, 1, 4, 4)); !errors.Is(err, impl.ErrBudgetBelowUsage) {
		t.Fatalf("Configure(ceiling below held leases) = %v, want %v", err, impl.ErrBudgetBelowUsage)
	}
}

func TestRegisterImageIndexesLayers(t *testing.T) {
	registry := impl.NewLeaseRegistry(leaseConfig(10, 8, 2, 4))
	layers := []string{leaseLayer(1), leaseLayer(2), leaseLayer(3)}

	record := mustRegisterImage(t, registry, leaseImage(1), layers, 10)
	wantRecord := impl.ImageRecord{Image: leaseImage(1), Sequence: 1, Generation: 0, RegisteredAt: 10, Layers: 3}
	if record != wantRecord {
		t.Fatalf("RegisterImage() = %+v, want %+v", record, wantRecord)
	}
	summary, err := registry.ImageReport(leaseImage(1))
	if err != nil {
		t.Fatalf("ImageReport() failed: %v", err)
	}
	wantSummary := impl.ImageSummary{Image: leaseImage(1), Sequence: 1, Generation: 0, RegisteredAt: 10, Layers: 3}
	if summary != wantSummary {
		t.Fatalf("ImageReport() = %+v, want %+v", summary, wantSummary)
	}
	layer, err := registry.LayerReport(leaseLayer(1))
	if err != nil {
		t.Fatalf("LayerReport() failed: %v", err)
	}
	wantLayer := impl.LayerSummary{Layer: leaseLayer(1), RefCount: 1, FirstSequence: 1}
	if layer != wantLayer {
		t.Fatalf("LayerReport() = %+v, want %+v", layer, wantLayer)
	}
	if registry.ImageCount() != 1 || registry.LayerCount() != 3 || registry.LeaseCount() != 0 || registry.Sequence() != 1 {
		t.Fatalf("gauges = images %d, layers %d, leases %d, sequence %d; want 1, 3, 0, 1",
			registry.ImageCount(), registry.LayerCount(), registry.LeaseCount(), registry.Sequence())
	}
	recent, err := registry.RecentImages(1)
	if err != nil || len(recent) != 1 || recent[0].Image != leaseImage(1) {
		t.Fatalf("RecentImages(1) = %+v/%v, want only %q", recent, err, leaseImage(1))
	}
	stats := registry.Stats()
	if stats.Registered != 1 || stats.Images != 1 || stats.Layers != 3 || stats.Leases != 0 || stats.Capacity != 8 {
		t.Fatalf("Stats() = %+v, want one image with three layers of capacity 8", stats)
	}
}

func TestRegisterImageSharesLayerAndDropReleases(t *testing.T) {
	registry := impl.NewLeaseRegistry(leaseConfig(10, 8, 2, 4))
	mustRegisterImage(t, registry, leaseImage(1), []string{leaseLayer(1), leaseLayer(2)}, 1)
	mustRegisterImage(t, registry, leaseImage(2), []string{leaseLayer(2), leaseLayer(3)}, 2)

	layer, err := registry.LayerReport(leaseLayer(2))
	if err != nil || layer.RefCount != 2 || layer.FirstSequence != 1 {
		t.Fatalf("LayerReport(shared) = %+v/%v, want two references from sequence 1", layer, err)
	}
	images, err := registry.LayerImages(leaseLayer(2), 10)
	if err != nil || len(images) != 2 || images[0].Image != leaseImage(2) {
		t.Fatalf("LayerImages(shared) = %+v/%v, want two images newest first", images, err)
	}

	dropped, err := registry.DropImage(leaseImage(2), 100)
	if err != nil {
		t.Fatalf("DropImage() failed: %v", err)
	}
	wantDrop := impl.DropResult{Layers: 2, Leases: 0}
	if dropped != wantDrop {
		t.Fatalf("DropImage() = %+v, want %+v", dropped, wantDrop)
	}
	if registry.ImageCount() != 1 || registry.LayerCount() != 2 {
		t.Fatalf("gauges after drop = images %d, layers %d; want 1 and 2", registry.ImageCount(), registry.LayerCount())
	}
	layer, err = registry.LayerReport(leaseLayer(2))
	if err != nil || layer.RefCount != 1 {
		t.Fatalf("LayerReport(shared after drop) = %+v/%v, want one reference", layer, err)
	}
	if _, err := registry.LayerReport(leaseLayer(3)); !errors.Is(err, impl.ErrLayerUnknown) {
		t.Fatalf("LayerReport(dropped layer) = %v, want %v", err, impl.ErrLayerUnknown)
	}
	images, err = registry.LayerImages(leaseLayer(2), 10)
	if err != nil || len(images) != 1 || images[0].Image != leaseImage(1) {
		t.Fatalf("LayerImages(shared after drop) = %+v/%v, want only %q", images, err, leaseImage(1))
	}
	stats := registry.Stats()
	if stats.Registered != 2 || stats.Dropped != 1 || stats.Images != 1 || stats.Layers != 2 {
		t.Fatalf("Stats() = %+v, want two registrations, one drop, one image and two layers", stats)
	}
}

func TestAcquireGrantsExclusiveLease(t *testing.T) {
	registry := impl.NewLeaseRegistry(leaseConfig(10, 8, 2, 4))
	mustRegisterImage(t, registry, leaseImage(1), []string{leaseLayer(1)}, 1)

	grant := mustAcquireLease(t, registry, leaseImage(1), leaseHolder(1), 100)
	wantGrant := impl.LeaseGrant{
		Image:      leaseImage(1),
		Holder:     leaseHolder(1),
		Generation: 1,
		IssuedAt:   100,
		ExpiresAt:  110,
		Renewed:    false,
	}
	if grant != wantGrant {
		t.Fatalf("Acquire() = %+v, want %+v", grant, wantGrant)
	}
	view, err := registry.LeaseStatus(leaseImage(1), 105)
	if err != nil {
		t.Fatalf("LeaseStatus() failed: %v", err)
	}
	wantView := impl.LeaseView{
		Image:      leaseImage(1),
		Holder:     leaseHolder(1),
		State:      impl.LeaseActive,
		Generation: 1,
		IssuedAt:   100,
		ExpiresAt:  110,
		ReleasedAt: 0,
	}
	if view != wantView {
		t.Fatalf("LeaseStatus() = %+v, want %+v", view, wantView)
	}
	if got := registry.LeaseCount(); got != 1 {
		t.Fatalf("LeaseCount() = %d, want 1", got)
	}
	if _, err := registry.Acquire(leaseImage(1), leaseHolder(2), 106); !errors.Is(err, impl.ErrImageLeased) {
		t.Fatalf("Acquire(leased image) = %v, want %v", err, impl.ErrImageLeased)
	}
	summary, err := registry.ImageReport(leaseImage(1))
	if err != nil || summary.Generation != 1 {
		t.Fatalf("ImageReport() = %+v/%v, want generation 1", summary, err)
	}
	stats := registry.Stats()
	if stats.Registered != 1 || stats.Acquired != 1 || stats.Leases != 1 || stats.Sequence != 1 {
		t.Fatalf("Stats() = %+v, want one image with one acquired lease", stats)
	}
}

func TestRenewExtendsOnlyCurrentHolder(t *testing.T) {
	registry := impl.NewLeaseRegistry(leaseConfig(10, 8, 2, 4))
	mustRegisterImage(t, registry, leaseImage(1), []string{leaseLayer(1)}, 1)
	mustAcquireLease(t, registry, leaseImage(1), leaseHolder(1), 100)

	renewed, err := registry.Renew(leaseImage(1), leaseHolder(1), 105)
	if err != nil {
		t.Fatalf("Renew() failed: %v", err)
	}
	wantRenewed := impl.LeaseGrant{
		Image:      leaseImage(1),
		Holder:     leaseHolder(1),
		Generation: 1,
		IssuedAt:   100,
		ExpiresAt:  115,
		Renewed:    true,
	}
	if renewed != wantRenewed {
		t.Fatalf("Renew() = %+v, want %+v", renewed, wantRenewed)
	}
	if _, err := registry.Renew(leaseImage(1), leaseHolder(2), 106); !errors.Is(err, impl.ErrLeaseHolderMismatch) {
		t.Fatalf("Renew(other holder) = %v, want %v", err, impl.ErrLeaseHolderMismatch)
	}
	if _, err := registry.Renew(leaseImage(1), leaseHolder(1), 116); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("Renew(expired) = %v, want %v", err, impl.ErrLeaseExpired)
	}
	view, err := registry.LeaseStatus(leaseImage(1), 116)
	if err != nil || view.State != impl.LeaseExpired || view.ExpiresAt != 115 {
		t.Fatalf("LeaseStatus(expired) = %+v/%v, want an expired lease at 115", view, err)
	}
	if got := registry.LeaseCount(); got != 0 {
		t.Fatalf("LeaseCount() after expiry = %d, want 0", got)
	}
	stats := registry.Stats()
	if stats.Acquired != 1 || stats.Renewed != 1 || stats.Expired != 1 {
		t.Fatalf("Stats() = %+v, want one acquisition, one renewal and one expiry", stats)
	}
}

func TestReleaseEndsLeaseAndAllowsReacquire(t *testing.T) {
	registry := impl.NewLeaseRegistry(leaseConfig(10, 8, 2, 4))
	mustRegisterImage(t, registry, leaseImage(1), []string{leaseLayer(1)}, 1)
	mustAcquireLease(t, registry, leaseImage(1), leaseHolder(1), 100)

	released, err := registry.Release(leaseImage(1), leaseHolder(1), 105)
	if err != nil {
		t.Fatalf("Release() failed: %v", err)
	}
	if released.Generation != 1 || released.Holder != leaseHolder(1) {
		t.Fatalf("Release() = %+v, want the first generation", released)
	}
	view, err := registry.LeaseStatus(leaseImage(1), 106)
	if err != nil || view.State != impl.LeaseReleased || view.ReleasedAt != 105 {
		t.Fatalf("LeaseStatus(released) = %+v/%v, want a release at 105", view, err)
	}
	if got := registry.LeaseCount(); got != 0 {
		t.Fatalf("LeaseCount() = %d, want 0", got)
	}

	reacquired := mustAcquireLease(t, registry, leaseImage(1), leaseHolder(2), 107)
	if reacquired.Generation != 2 || reacquired.ExpiresAt != 117 || reacquired.Renewed {
		t.Fatalf("Acquire(after release) = %+v, want generation 2 expiring at 117", reacquired)
	}
	active, err := registry.ActiveLeases(10, 108)
	if err != nil || len(active) != 1 || active[0].Holder != leaseHolder(2) || active[0].Generation != 2 {
		t.Fatalf("ActiveLeases() = %+v/%v, want one lease held by %q", active, err, leaseHolder(2))
	}
	if _, err := registry.Acquire(leaseImage(1), leaseHolder(3), 108); !errors.Is(err, impl.ErrImageLeased) {
		t.Fatalf("Acquire(twice) = %v, want %v", err, impl.ErrImageLeased)
	}
	stats := registry.Stats()
	if stats.Acquired != 2 || stats.Released != 1 || stats.Leases != 1 {
		t.Fatalf("Stats() = %+v, want two acquisitions, one release and one held lease", stats)
	}
}

func TestLeaseStatusReportsExpiryAndReacquire(t *testing.T) {
	registry := impl.NewLeaseRegistry(leaseConfig(10, 8, 2, 4))
	mustRegisterImage(t, registry, leaseImage(1), []string{leaseLayer(1)}, 1)
	mustAcquireLease(t, registry, leaseImage(1), leaseHolder(1), 100)

	view, err := registry.LeaseStatus(leaseImage(1), 110)
	if err != nil || view.State != impl.LeaseExpired {
		t.Fatalf("LeaseStatus(at expiry) = %+v/%v, want expired", view, err)
	}
	if _, err := registry.Renew(leaseImage(1), leaseHolder(1), 111); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("Renew(after expiry) = %v, want %v", err, impl.ErrLeaseExpired)
	}
	reacquired := mustAcquireLease(t, registry, leaseImage(1), leaseHolder(2), 112)
	if reacquired.Generation != 2 || reacquired.IssuedAt != 112 || reacquired.ExpiresAt != 122 {
		t.Fatalf("Acquire(after expiry) = %+v, want generation 2 from 112 to 122", reacquired)
	}
	view, err = registry.LeaseStatus(leaseImage(1), 113)
	if err != nil || view.State != impl.LeaseActive || view.Generation != 2 {
		t.Fatalf("LeaseStatus(second generation) = %+v/%v, want an active second generation", view, err)
	}
	stats := registry.Stats()
	if stats.Acquired != 2 || stats.Expired != 1 || stats.Leases != 1 {
		t.Fatalf("Stats() = %+v, want two acquisitions and one expiry", stats)
	}
}

func TestRegisterRejectsInvalidInputs(t *testing.T) {
	registry := impl.NewLeaseRegistry(leaseConfig(10, 8, 2, 4))

	if _, err := registry.RegisterImage("", []string{leaseLayer(1)}, 1); !errors.Is(err, impl.ErrInvalidImage) {
		t.Fatalf("RegisterImage(empty) = %v, want %v", err, impl.ErrInvalidImage)
	}
	if _, err := registry.RegisterImage(strings.Repeat("i", impl.MaxImageIDBytes+1), []string{leaseLayer(1)}, 1); !errors.Is(err, impl.ErrInvalidImage) {
		t.Fatalf("RegisterImage(oversized) = %v, want %v", err, impl.ErrInvalidImage)
	}
	if _, err := registry.RegisterImage("bad image", []string{leaseLayer(1)}, 1); !errors.Is(err, impl.ErrInvalidImage) {
		t.Fatalf("RegisterImage(whitespace) = %v, want %v", err, impl.ErrInvalidImage)
	}
	if _, err := registry.RegisterImage(leaseImage(1), nil, 1); !errors.Is(err, impl.ErrInvalidLayer) {
		t.Fatalf("RegisterImage(no layers) = %v, want %v", err, impl.ErrInvalidLayer)
	}
	if _, err := registry.RegisterImage(leaseImage(1), []string{""}, 1); !errors.Is(err, impl.ErrInvalidLayer) {
		t.Fatalf("RegisterImage(empty layer) = %v, want %v", err, impl.ErrInvalidLayer)
	}
	if _, err := registry.RegisterImage(leaseImage(1), []string{strings.Repeat("l", impl.MaxLayerIDBytes+1)}, 1); !errors.Is(err, impl.ErrInvalidLayer) {
		t.Fatalf("RegisterImage(oversized layer) = %v, want %v", err, impl.ErrInvalidLayer)
	}
	if _, err := registry.RegisterImage(leaseImage(1), []string{"bad layer"}, 1); !errors.Is(err, impl.ErrInvalidLayer) {
		t.Fatalf("RegisterImage(whitespace layer) = %v, want %v", err, impl.ErrInvalidLayer)
	}
	if _, err := registry.RegisterImage(leaseImage(1), []string{leaseLayer(1), leaseLayer(1)}, 1); !errors.Is(err, impl.ErrDuplicateLayer) {
		t.Fatalf("RegisterImage(duplicate layer) = %v, want %v", err, impl.ErrDuplicateLayer)
	}

	mustRegisterImage(t, registry, leaseImage(1), []string{leaseLayer(1)}, 2)
	if _, err := registry.RegisterImage(leaseImage(1), []string{leaseLayer(2)}, 3); !errors.Is(err, impl.ErrImageExists) {
		t.Fatalf("RegisterImage(duplicate image) = %v, want %v", err, impl.ErrImageExists)
	}
	if _, err := registry.ImageReport(leaseImage(9)); !errors.Is(err, impl.ErrImageUnknown) {
		t.Fatalf("ImageReport(unknown) = %v, want %v", err, impl.ErrImageUnknown)
	}
	if _, err := registry.LayerReport(leaseLayer(9)); !errors.Is(err, impl.ErrLayerUnknown) {
		t.Fatalf("LayerReport(unknown) = %v, want %v", err, impl.ErrLayerUnknown)
	}
	stats := registry.Stats()
	if stats.Invalid != 8 || stats.Registered != 1 || stats.Images != 1 || stats.Layers != 1 {
		t.Fatalf("Stats() = %+v, want eight structural rejections and one registered image", stats)
	}
}

func TestAcquireRejectsInvalidHolder(t *testing.T) {
	registry := impl.NewLeaseRegistry(leaseConfig(10, 8, 2, 4))
	if _, err := registry.Acquire(leaseImage(9), leaseHolder(1), 1); !errors.Is(err, impl.ErrImageUnknown) {
		t.Fatalf("Acquire(unknown image) = %v, want %v", err, impl.ErrImageUnknown)
	}
	mustRegisterImage(t, registry, leaseImage(1), []string{leaseLayer(1)}, 2)

	if _, err := registry.Acquire(leaseImage(1), "", 3); !errors.Is(err, impl.ErrInvalidHolder) {
		t.Fatalf("Acquire(empty holder) = %v, want %v", err, impl.ErrInvalidHolder)
	}
	if _, err := registry.Acquire(leaseImage(1), strings.Repeat("h", impl.MaxHolderIDBytes+1), 3); !errors.Is(err, impl.ErrInvalidHolder) {
		t.Fatalf("Acquire(oversized holder) = %v, want %v", err, impl.ErrInvalidHolder)
	}
	if _, err := registry.Acquire(leaseImage(1), "bad holder", 3); !errors.Is(err, impl.ErrInvalidHolder) {
		t.Fatalf("Acquire(whitespace holder) = %v, want %v", err, impl.ErrInvalidHolder)
	}
	stats := registry.Stats()
	if stats.Invalid != 3 || stats.Acquired != 0 || stats.Leases != 0 {
		t.Fatalf("Stats() = %+v, want three structural rejections and no lease", stats)
	}
}

func TestLeaseBudgetAcrossImages(t *testing.T) {
	registry := impl.NewLeaseRegistry(leaseConfig(10, 2, 2, 4))
	for i := 1; i <= 3; i++ {
		mustRegisterImage(t, registry, leaseImage(i), []string{leaseLayer(i)}, int64(i))
	}
	mustAcquireLease(t, registry, leaseImage(1), leaseHolder(1), 10)
	mustAcquireLease(t, registry, leaseImage(2), leaseHolder(2), 11)
	if got := registry.LeaseCount(); got != 2 {
		t.Fatalf("LeaseCount() = %d, want 2", got)
	}
	if _, err := registry.Acquire(leaseImage(3), leaseHolder(3), 12); !errors.Is(err, impl.ErrLeaseBudget) {
		t.Fatalf("Acquire(over lease ceiling) = %v, want %v", err, impl.ErrLeaseBudget)
	}
	if _, err := registry.Release(leaseImage(1), leaseHolder(1), 13); err != nil {
		t.Fatalf("Release() failed: %v", err)
	}
	if got := registry.LeaseCount(); got != 1 {
		t.Fatalf("LeaseCount() after release = %d, want 1", got)
	}
	mustAcquireLease(t, registry, leaseImage(3), leaseHolder(3), 14)
	stats := registry.Stats()
	if stats.Acquired != 3 || stats.Released != 1 || stats.Leases != 2 || stats.Capacity != 2 {
		t.Fatalf("Stats() = %+v, want three acquisitions, one release and two held leases", stats)
	}
}

func TestHolderBudgetPerHolder(t *testing.T) {
	registry := impl.NewLeaseRegistry(leaseConfig(10, 8, 1, 4))
	mustRegisterImage(t, registry, leaseImage(1), []string{leaseLayer(1)}, 1)
	mustRegisterImage(t, registry, leaseImage(2), []string{leaseLayer(2)}, 2)

	mustAcquireLease(t, registry, leaseImage(1), leaseHolder(1), 10)
	if _, err := registry.Acquire(leaseImage(2), leaseHolder(1), 11); !errors.Is(err, impl.ErrHolderBudget) {
		t.Fatalf("Acquire(over holder ceiling) = %v, want %v", err, impl.ErrHolderBudget)
	}
	mustAcquireLease(t, registry, leaseImage(2), leaseHolder(2), 12)
	if _, err := registry.Release(leaseImage(1), leaseHolder(1), 13); err != nil {
		t.Fatalf("Release() failed: %v", err)
	}
	mustAcquireLease(t, registry, leaseImage(1), leaseHolder(1), 14)
	stats := registry.Stats()
	if stats.Acquired != 3 || stats.Released != 1 || stats.Leases != 2 {
		t.Fatalf("Stats() = %+v, want three acquisitions, one release and two held leases", stats)
	}
}

func TestSnapshotRestorePreservesImagesLeasesAndLayers(t *testing.T) {
	registry := impl.NewLeaseRegistry(leaseConfig(10, 16, 4, 4))
	mustRegisterImage(t, registry, leaseImage(1), []string{leaseLayer(1), leaseLayer(2)}, 1)
	mustRegisterImage(t, registry, leaseImage(2), []string{leaseLayer(2), leaseLayer(3)}, 2)
	mustAcquireLease(t, registry, leaseImage(1), leaseHolder(1), 100)
	if _, err := registry.Release(leaseImage(1), leaseHolder(1), 105); err != nil {
		t.Fatalf("Release() before snapshot failed: %v", err)
	}
	mustAcquireLease(t, registry, leaseImage(1), leaseHolder(2), 106)

	snapshot, err := registry.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}

	if _, err := registry.Release(leaseImage(1), leaseHolder(2), 107); err != nil {
		t.Fatalf("Release() after snapshot failed: %v", err)
	}
	if _, err := registry.DropImage(leaseImage(2), 108); err != nil {
		t.Fatalf("DropImage() after snapshot failed: %v", err)
	}
	mustRegisterImage(t, registry, leaseImage(3), []string{leaseLayer(4)}, 109)

	if err := registry.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if got := registry.Sequence(); got != 2 {
		t.Fatalf("Sequence() after restore = %d, want 2", got)
	}
	if registry.ImageCount() != 2 || registry.LayerCount() != 3 || registry.LeaseCount() != 1 {
		t.Fatalf("gauges after restore = images %d, layers %d, leases %d; want 2, 3, 1",
			registry.ImageCount(), registry.LayerCount(), registry.LeaseCount())
	}
	view, err := registry.LeaseStatus(leaseImage(1), 110)
	if err != nil || view.State != impl.LeaseActive || view.Generation != 2 || view.Holder != leaseHolder(2) || view.ExpiresAt != 116 {
		t.Fatalf("restored lease = %+v/%v, want the active second generation held by %q", view, err, leaseHolder(2))
	}
	layer, err := registry.LayerReport(leaseLayer(2))
	if err != nil || layer.RefCount != 2 {
		t.Fatalf("restored shared layer = %+v/%v, want two references", layer, err)
	}
	first, err := registry.ImageReport(leaseImage(1))
	if err != nil || first.Generation != 2 {
		t.Fatalf("restored first image = %+v/%v, want generation 2", first, err)
	}
	second, err := registry.ImageReport(leaseImage(2))
	if err != nil || second.Layers != 2 {
		t.Fatalf("restored second image = %+v/%v, want two layers", second, err)
	}

	if _, err := registry.Release(leaseImage(1), leaseHolder(2), 112); err != nil {
		t.Fatalf("Release() after restore failed: %v", err)
	}
	third := mustAcquireLease(t, registry, leaseImage(1), leaseHolder(3), 113)
	if third.Generation != 3 || third.ExpiresAt != 123 {
		t.Fatalf("Acquire() after restore = %+v, want generation 3 expiring at 123", third)
	}
	mustRegisterImage(t, registry, leaseImage(4), []string{leaseLayer(5)}, 114)
	if got := registry.Sequence(); got != 3 {
		t.Fatalf("Sequence() after new registration = %d, want 3", got)
	}
	stats := registry.Stats()
	if stats.Acquired != 3 || stats.Released != 2 || stats.Registered != 3 || stats.Restores != 1 || stats.Leases != 1 {
		t.Fatalf("Stats() = %+v, want three acquisitions, two releases and one restoration", stats)
	}

	if err := registry.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if registry.ImageCount() != 3 {
		t.Fatalf("ImageCount() after broken restore = %d, want 3", registry.ImageCount())
	}
	view, err = registry.LeaseStatus(leaseImage(1), 115)
	if err != nil || view.State != impl.LeaseActive || view.Generation != 3 {
		t.Fatalf("state after broken restore = %+v/%v, want the previous third generation kept", view, err)
	}
}

func TestConcurrentDistinctImagesAcquireOnce(t *testing.T) {
	registry := impl.NewLeaseRegistry(leaseConfig(10, 64, 2, 8))

	const workers = 32
	for i := 0; i < workers; i++ {
		mustRegisterImage(t, registry, leaseImage(i+1), []string{leaseLayer(i + 1)}, int64(i+1))
	}

	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := registry.Acquire(leaseImage(i+1), leaseHolder(i+1), 100); err != nil {
				errs <- fmt.Errorf("Acquire(%q): %w", leaseImage(i+1), err)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	if failed := len(errs); failed != 0 {
		t.Fatalf("%d concurrent acquisitions failed: %v", failed, <-errs)
	}

	stats := registry.Stats()
	if stats.Registered != workers || stats.Acquired != workers || stats.Leases != workers || stats.Sequence != workers {
		t.Fatalf("Stats() = %+v, want %d registrations and acquisitions", stats, workers)
	}
	if got := registry.LeaseCount(); got != workers {
		t.Fatalf("LeaseCount() = %d, want %d", got, workers)
	}
	for i := 0; i < workers; i++ {
		view, err := registry.LeaseStatus(leaseImage(i+1), 101)
		if err != nil || view.State != impl.LeaseActive || view.Generation != 1 || view.Holder != leaseHolder(i+1) {
			t.Fatalf("LeaseStatus(%q) = %+v/%v, want the first active generation", leaseImage(i+1), view, err)
		}
	}
}
