package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch69-go-infra-blob-dedup-refcount"
)

func testBlobLimits() impl.BlobLimits {
	return impl.BlobLimits{
		MaxBlobs:         16,
		MaxStaged:        16,
		MaxLeasesPerBlob: 4,
		MaxBlobBytes:     1 << 20,
		Grace:            30,
	}
}

func mustStage(t *testing.T, a *impl.BlobArena, namespace, key, digest string, size int64) impl.TicketView {
	t.Helper()
	ticket, err := a.StageBlob(namespace, key, digest, size)
	if err != nil {
		t.Fatalf("StageBlob(%q,%q,%q,%d): %v", namespace, key, digest, size, err)
	}
	return ticket
}

func mustCommit(t *testing.T, a *impl.BlobArena, ticketID string) (impl.BlobView, impl.LeaseView) {
	t.Helper()
	blob, lease, err := a.CommitStaging(ticketID)
	if err != nil {
		t.Fatalf("CommitStaging(%q): %v", ticketID, err)
	}
	return blob, lease
}

func mustAttachLease(t *testing.T, a *impl.BlobArena, blobID, owner string, ttl, now int64) impl.LeaseView {
	t.Helper()
	lease, err := a.AttachLease(blobID, owner, ttl, now)
	if err != nil {
		t.Fatalf("AttachLease(%q,%q,%d,%d): %v", blobID, owner, ttl, now, err)
	}
	return lease
}

func TestApplyLimitsAdoptsBlobBounds(t *testing.T) {
	a := impl.NewBlobArena(testBlobLimits())
	want := impl.BlobLimits{
		MaxBlobs:         32,
		MaxStaged:        24,
		MaxLeasesPerBlob: 6,
		MaxBlobBytes:     4 << 20,
		Grace:            45,
	}
	if err := a.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := a.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want the applied %+v", got, want)
	}
	bad := want
	bad.Grace = 0
	if err := a.ApplyLimits(bad); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyLimits with a zero grace = %v, want ErrInvalidArgument", err)
	}
	if got := a.Limits(); got != want {
		t.Fatalf("Limits() after a rejected ApplyLimits = %+v, want the previous %+v", got, want)
	}
}

func TestNewArenaReportsEmptyLedger(t *testing.T) {
	a := impl.NewBlobArena(testBlobLimits())
	if _, ok := a.StagingOf("ghost"); ok {
		t.Fatal("StagingOf reports a ticket in a new arena")
	}
	if _, ok := a.BlobOf("ghost"); ok {
		t.Fatal("BlobOf reports a block in a new arena")
	}
	if _, ok := a.LeaseOf("ghost"); ok {
		t.Fatal("LeaseOf reports a lease in a new arena")
	}
	if got := a.BlobCount(); got != 0 {
		t.Fatalf("BlobCount() = %d, want 0", got)
	}
	if got := a.LiveBytes(); got != 0 {
		t.Fatalf("LiveBytes() = %d, want 0", got)
	}
	if list := a.RetiringBlobs(); len(list) != 0 {
		t.Fatalf("RetiringBlobs() = %v, want empty", list)
	}
	if err := a.Validate(); err != nil {
		t.Fatalf("Validate on an empty arena: %v", err)
	}
	if stats := a.Stats(); stats.Blobs != 0 || stats.Leases != 0 || stats.Rejected != 0 || stats.LiveBytes != 0 {
		t.Fatalf("Stats() = %+v, want an empty arena", stats)
	}
}

func TestNewArenaExposesConstructorLimits(t *testing.T) {
	want := testBlobLimits()
	a := impl.NewBlobArena(want)
	if got := a.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want the constructor bounds %+v", got, want)
	}
}

func TestStageAndCommitSealsBlob(t *testing.T) {
	a := impl.NewBlobArena(testBlobLimits())
	ticket := mustStage(t, a, "photos", "2026/aurora.jpg", "sha256:aa", 4096)
	if ticket.TicketID == "" || ticket.Namespace != "photos" || ticket.Key != "2026/aurora.jpg" {
		t.Fatalf("StageBlob = %+v, want the namespace key with a ticket id", ticket)
	}
	if ticket.Digest != "sha256:aa" || ticket.Bytes != 4096 || ticket.State != impl.TicketOpen || ticket.Generation != 1 {
		t.Fatalf("StageBlob = %+v, want an open first-generation ticket", ticket)
	}
	blob, lease := mustCommit(t, a, ticket.TicketID)
	if blob.BlobID == "" || blob.Digest != "sha256:aa" || blob.Bytes != 4096 {
		t.Fatalf("CommitStaging blob = %+v, want the committed digest and size", blob)
	}
	if blob.State != impl.BlobSealed || blob.Generation != 1 || blob.Leases != 1 {
		t.Fatalf("CommitStaging blob = %+v, want a sealed first-generation block with one lease", blob)
	}
	if lease.LeaseID == "" || lease.BlobID != blob.BlobID || lease.State != impl.LeaseActive || lease.ExpiresAt != 0 {
		t.Fatalf("CommitStaging lease = %+v, want an open-ended active root lease", lease)
	}
	stored, ok := a.StagingOf(ticket.TicketID)
	if !ok || stored.State != impl.TicketCommitted {
		t.Fatalf("StagingOf = %+v/%v, want the committed ticket", stored, ok)
	}
	if stats := a.Stats(); stats.Blobs != 1 || stats.Sealed != 1 || stats.Commits != 1 || stats.Leases != 1 || stats.LiveBytes != 4096 {
		t.Fatalf("Stats() = %+v, want one sealed block with one lease and 4096 live bytes", stats)
	}
}

func TestCommitReusesDigestAcrossNamespaces(t *testing.T) {
	a := impl.NewBlobArena(testBlobLimits())
	t1 := mustStage(t, a, "photos", "a.jpg", "sha256:bb", 2048)
	b1, _ := mustCommit(t, a, t1.TicketID)
	t2 := mustStage(t, a, "archive", "b.jpg", "sha256:bb", 2048)
	b2, lease2 := mustCommit(t, a, t2.TicketID)
	if b2.BlobID != b1.BlobID {
		t.Fatalf("second commit chose block %q, want the reused %q", b2.BlobID, b1.BlobID)
	}
	if lease2.BlobID != b1.BlobID || b2.Leases != 2 {
		t.Fatalf("second commit lease = %+v and block = %+v, want a second lease on the shared block", lease2, b2)
	}
	if got := a.BlobCount(); got != 1 {
		t.Fatalf("BlobCount() = %d, want one deduplicated block", got)
	}
	if got := a.LiveBytes(); got != 2048 {
		t.Fatalf("LiveBytes() = %d, want 2048", got)
	}
	if stats := a.Stats(); stats.DedupHits != 1 || stats.Commits != 2 {
		t.Fatalf("Stats() = %+v, want two commits with one dedup hit", stats)
	}
}

func TestAttachRenewReleaseLease(t *testing.T) {
	a := impl.NewBlobArena(testBlobLimits())
	ticket := mustStage(t, a, "photos", "c.jpg", "sha256:cc", 512)
	blob, root := mustCommit(t, a, ticket.TicketID)
	extra := mustAttachLease(t, a, blob.BlobID, "reviewer-1", 60, 1000)
	if extra.State != impl.LeaseActive || extra.ExpiresAt != 1060 || extra.Generation != blob.Generation {
		t.Fatalf("AttachLease = %+v, want an active lease expiring at 1060", extra)
	}
	renewed, err := a.RenewLease(extra.LeaseID, 90, 1020)
	if err != nil {
		t.Fatalf("RenewLease: %v", err)
	}
	if renewed.ExpiresAt != 1110 {
		t.Fatalf("RenewLease expires at %d, want 1110", renewed.ExpiresAt)
	}
	afterExtra, err := a.DetachLease(extra.LeaseID, 1030)
	if err != nil {
		t.Fatalf("DetachLease(extra): %v", err)
	}
	if afterExtra.Leases != 1 || afterExtra.State != impl.BlobSealed {
		t.Fatalf("DetachLease(extra) = %+v, want one lease left and the seal intact", afterExtra)
	}
	afterRoot, err := a.DetachLease(root.LeaseID, 1030)
	if err != nil {
		t.Fatalf("DetachLease(root): %v", err)
	}
	if afterRoot.Leases != 0 || afterRoot.State != impl.BlobSealed {
		t.Fatalf("DetachLease(root) = %+v, want zero leases and a sealed block", afterRoot)
	}
	if list := a.LeasesOf(blob.BlobID); len(list) != 0 {
		t.Fatalf("LeasesOf = %+v, want no active leases", list)
	}
	if stats := a.Stats(); stats.Renewals != 1 || stats.Releases != 2 || stats.Leases != 0 {
		t.Fatalf("Stats() = %+v, want one renewal and two releases", stats)
	}
}

func TestMarkRetiringAndSweepRetired(t *testing.T) {
	a := impl.NewBlobArena(testBlobLimits())
	ticket := mustStage(t, a, "photos", "d.jpg", "sha256:dd", 256)
	blob, root := mustCommit(t, a, ticket.TicketID)
	if _, err := a.DetachLease(root.LeaseID, 2000); err != nil {
		t.Fatalf("DetachLease: %v", err)
	}
	retiring, err := a.MarkRetiring(blob.BlobID, 2000)
	if err != nil {
		t.Fatalf("MarkRetiring: %v", err)
	}
	if retiring.State != impl.BlobRetiring || retiring.Leases != 0 {
		t.Fatalf("MarkRetiring = %+v, want a retiring block with no leases", retiring)
	}
	if list := a.RetiringBlobs(); len(list) != 1 || list[0] != blob.BlobID {
		t.Fatalf("RetiringBlobs() = %v, want the marked block", list)
	}
	if taken, err := a.SweepRetired(2029); err != nil || taken != 0 {
		t.Fatalf("SweepRetired before the grace age = %d/%v, want 0/nil", taken, err)
	}
	if taken, err := a.SweepRetired(2030); err != nil || taken != 1 {
		t.Fatalf("SweepRetired at the grace age = %d/%v, want 1/nil", taken, err)
	}
	stored, ok := a.BlobOf(blob.BlobID)
	if !ok || stored.State != impl.BlobSwept {
		t.Fatalf("BlobOf after sweep = %+v/%v, want a swept tombstone", stored, ok)
	}
	if got := a.BlobCount(); got != 0 {
		t.Fatalf("BlobCount() after sweep = %d, want 0", got)
	}
	if got := a.LiveBytes(); got != 0 {
		t.Fatalf("LiveBytes() after sweep = %d, want 0", got)
	}
	if taken, err := a.SweepRetired(2100); err != nil || taken != 0 {
		t.Fatalf("second SweepRetired = %d/%v, want 0/nil", taken, err)
	}
}

func TestStageRejectsDuplicateNamespaceKey(t *testing.T) {
	a := impl.NewBlobArena(testBlobLimits())
	mustStage(t, a, "photos", "e.jpg", "sha256:ee", 100)
	if _, err := a.StageBlob("photos", "e.jpg", "sha256:ff", 100); !errors.Is(err, impl.ErrKeyBusy) {
		t.Fatalf("StageBlob on a busy key = %v, want ErrKeyBusy", err)
	}
	other := mustStage(t, a, "photos", "f.jpg", "sha256:ee", 100)
	if other.TicketID == "" || other.Key != "f.jpg" {
		t.Fatalf("StageBlob on a fresh key = %+v, want a separate ticket", other)
	}
	if stats := a.Stats(); stats.Rejected != 1 || stats.Staged != 2 {
		t.Fatalf("Stats() = %+v, want one rejection and two open tickets", stats)
	}
}

func TestCommitRejectsDigestLengthMismatch(t *testing.T) {
	a := impl.NewBlobArena(testBlobLimits())
	first := mustStage(t, a, "photos", "g.jpg", "sha256:11", 1024)
	if _, _, err := a.CommitStaging(first.TicketID); err != nil {
		t.Fatalf("first CommitStaging: %v", err)
	}
	second := mustStage(t, a, "photos", "h.jpg", "sha256:11", 2048)
	_, _, err := a.CommitStaging(second.TicketID)
	if !errors.Is(err, impl.ErrDigestSizeConflict) {
		t.Fatalf("CommitStaging of the same digest with another size = %v, want ErrDigestSizeConflict", err)
	}
	if got := a.BlobCount(); got != 1 {
		t.Fatalf("BlobCount() = %d, want the rejected commit to add no block", got)
	}
	if got := a.LiveBytes(); got != 1024 {
		t.Fatalf("LiveBytes() = %d, want the original 1024 bytes", got)
	}
	if stored, ok := a.StagingOf(second.TicketID); !ok || stored.State != impl.TicketOpen {
		t.Fatalf("rejected ticket = %+v/%v, want it left open", stored, ok)
	}
}

func TestLeaseRejectsExpiredAndClosed(t *testing.T) {
	a := impl.NewBlobArena(testBlobLimits())
	ticket := mustStage(t, a, "photos", "i.jpg", "sha256:22", 128)
	blob, root := mustCommit(t, a, ticket.TicketID)
	extra := mustAttachLease(t, a, blob.BlobID, "reader", 10, 0)
	if _, err := a.RenewLease(extra.LeaseID, 30, 10); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("RenewLease at the expiry boundary = %v, want ErrLeaseExpired", err)
	}
	if _, err := a.DetachLease(extra.LeaseID, 10); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("DetachLease of an expired lease = %v, want ErrLeaseExpired", err)
	}
	if _, err := a.DetachLease(root.LeaseID, 20); err != nil {
		t.Fatalf("DetachLease(root): %v", err)
	}
	if _, err := a.DetachLease(root.LeaseID, 20); !errors.Is(err, impl.ErrLeaseClosed) {
		t.Fatalf("second DetachLease(root) = %v, want ErrLeaseClosed", err)
	}
	if _, err := a.AttachLease("ghost", "reader", 10, 20); !errors.Is(err, impl.ErrBlobNotFound) {
		t.Fatalf("AttachLease to a missing block = %v, want ErrBlobNotFound", err)
	}
}

func TestSweepRejectsActiveLeaseAndEarlySweep(t *testing.T) {
	a := impl.NewBlobArena(testBlobLimits())
	ticket := mustStage(t, a, "photos", "j.jpg", "sha256:33", 64)
	blob, root := mustCommit(t, a, ticket.TicketID)
	if _, err := a.MarkRetiring(blob.BlobID, 100); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("MarkRetiring with an active lease = %v, want ErrStateConflict", err)
	}
	if _, err := a.DetachLease(root.LeaseID, 100); err != nil {
		t.Fatalf("DetachLease(root): %v", err)
	}
	if _, err := a.MarkRetiring(blob.BlobID, 100); err != nil {
		t.Fatalf("MarkRetiring: %v", err)
	}
	if _, err := a.AttachLease(blob.BlobID, "late-reader", 10, 101); !errors.Is(err, impl.ErrBlobNotSealed) {
		t.Fatalf("AttachLease to a retiring block = %v, want ErrBlobNotSealed", err)
	}
	if taken, err := a.SweepRetired(129); err != nil || taken != 0 {
		t.Fatalf("SweepRetired before the grace age = %d/%v, want 0/nil", taken, err)
	}
	stored, ok := a.BlobOf(blob.BlobID)
	if !ok || stored.State != impl.BlobRetiring {
		t.Fatalf("BlobOf before the grace age = %+v/%v, want a retiring block", stored, ok)
	}
}

func TestBlobQuotasRejectBeforeMutating(t *testing.T) {
	limits := testBlobLimits()
	limits.MaxBlobs = 1
	limits.MaxStaged = 1
	limits.MaxLeasesPerBlob = 1
	limits.MaxBlobBytes = 2048
	a := impl.NewBlobArena(limits)
	first := mustStage(t, a, "quota", "one", "sha256:44", 1024)
	if _, err := a.StageBlob("quota", "two", "sha256:55", 1024); !errors.Is(err, impl.ErrStagingCap) {
		t.Fatalf("StageBlob over the staging cap = %v, want ErrStagingCap", err)
	}
	blob, _ := mustCommit(t, a, first.TicketID)
	if _, err := a.StageBlob("quota", "huge", "sha256:66", 4096); !errors.Is(err, impl.ErrBlobTooLarge) {
		t.Fatalf("StageBlob over the size limit = %v, want ErrBlobTooLarge", err)
	}
	second := mustStage(t, a, "quota", "three", "sha256:77", 1024)
	if _, _, err := a.CommitStaging(second.TicketID); !errors.Is(err, impl.ErrBlobCap) {
		t.Fatalf("CommitStaging over the block cap = %v, want ErrBlobCap", err)
	}
	if _, err := a.AttachLease(blob.BlobID, "extra", 10, 0); !errors.Is(err, impl.ErrLeaseCap) {
		t.Fatalf("AttachLease over the lease cap = %v, want ErrLeaseCap", err)
	}
	if got := a.BlobCount(); got != 1 {
		t.Fatalf("BlobCount() = %d, want only the admitted block", got)
	}
	if got := a.LiveBytes(); got != 1024 {
		t.Fatalf("LiveBytes() = %d, want 1024", got)
	}
}

func TestWideArenaCommitBudget(t *testing.T) {
	const total = 50000
	limits := impl.BlobLimits{
		MaxBlobs:         total,
		MaxStaged:        8,
		MaxLeasesPerBlob: 4,
		MaxBlobBytes:     1 << 20,
		Grace:            5,
	}
	a := impl.NewBlobArena(limits)
	durations := make([]time.Duration, 0, total)
	for i := 0; i < total; i++ {
		key := fmt.Sprintf("obj-%06d", i)
		digest := fmt.Sprintf("sha256:%064x", i+1)
		start := time.Now()
		ticket, err := a.StageBlob("wide", key, digest, 256)
		if err != nil {
			t.Fatalf("StageBlob(%q) at %d: %v", key, i, err)
		}
		blob, _, err := a.CommitStaging(ticket.TicketID)
		if err != nil {
			t.Fatalf("CommitStaging(%q) at %d: %v", key, i, err)
		}
		durations = append(durations, time.Since(start))
		if _, err := a.AttachLease(blob.BlobID, "wide-reader", 600, 0); err != nil {
			t.Fatalf("AttachLease(%q) at %d: %v", key, i, err)
		}
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p99 := durations[len(durations)*99/100]
	if p99 > 180*time.Microsecond {
		t.Fatalf("commit p99 = %v, want <= 180us", p99)
	}
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	if stats.HeapAlloc > 48<<20 {
		t.Fatalf("heap = %d bytes, want <= 48MB for 50000 blocks and 100000 leases", stats.HeapAlloc)
	}
	if got := a.BlobCount(); got != total {
		t.Fatalf("BlobCount() = %d, want %d", got, total)
	}
}

func TestSealAndOpenLedgerRestoresStaging(t *testing.T) {
	a := impl.NewBlobArena(testBlobLimits())
	committed := mustStage(t, a, "photos", "k.jpg", "sha256:88", 100)
	blob, root := mustCommit(t, a, committed.TicketID)
	extra := mustAttachLease(t, a, blob.BlobID, "archiver", 90, 500)
	pending := mustStage(t, a, "photos", "l.jpg", "sha256:99", 200)

	data, err := a.SealLedger()
	if err != nil {
		t.Fatalf("SealLedger: %v", err)
	}
	restored := impl.NewBlobArena(testBlobLimits())
	if err := restored.OpenLedger(data); err != nil {
		t.Fatalf("OpenLedger: %v", err)
	}
	if got, ok := restored.BlobOf(blob.BlobID); !ok || got != blob {
		t.Fatalf("BlobOf after load = %+v/%v, want %+v", got, ok, blob)
	}
	if got, ok := restored.LeaseOf(root.LeaseID); !ok || got != root {
		t.Fatalf("root lease after load = %+v/%v, want %+v", got, ok, root)
	}
	if got, ok := restored.LeaseOf(extra.LeaseID); !ok || got != extra {
		t.Fatalf("extra lease after load = %+v/%v, want %+v", got, ok, extra)
	}
	if got, ok := restored.StagingOf(pending.TicketID); !ok || got != pending {
		t.Fatalf("pending ticket after load = %+v/%v, want %+v", got, ok, pending)
	}
	if restored.BlobCount() != 1 || restored.LiveBytes() != 100 {
		t.Fatalf("restored arena = %d blocks/%d bytes, want 1/100", restored.BlobCount(), restored.LiveBytes())
	}

	corrupt := append([]byte(nil), data...)
	if len(corrupt) == 0 {
		t.Fatal("SealLedger returned an empty payload")
	}
	corrupt[len(corrupt)/2] ^= 0xff
	if err := restored.OpenLedger(corrupt); !errors.Is(err, impl.ErrBadLedger) {
		t.Fatalf("OpenLedger with a corrupt payload = %v, want ErrBadLedger", err)
	}
	if got, ok := restored.BlobOf(blob.BlobID); !ok || got != blob {
		t.Fatalf("BlobOf after a rejected load = %+v/%v, want the previous %+v", got, ok, blob)
	}
	if got, ok := restored.StagingOf(pending.TicketID); !ok || got != pending {
		t.Fatalf("pending ticket after a rejected load = %+v/%v, want %+v", got, ok, pending)
	}
}

func TestDistinctKeysCommitConcurrently(t *testing.T) {
	limits := testBlobLimits()
	limits.MaxBlobs = 64
	limits.MaxStaged = 64
	a := impl.NewBlobArena(limits)
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			key := fmt.Sprintf("k-%02d", i)
			digest := fmt.Sprintf("sha256:%064x", i+100)
			ticket, err := a.StageBlob("concurrent", key, digest, 128)
			if err != nil {
				errs <- fmt.Errorf("stage %s: %w", key, err)
				return
			}
			if _, _, err := a.CommitStaging(ticket.TicketID); err != nil {
				errs <- fmt.Errorf("commit %s: %w", key, err)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("distinct-key commit: %v", err)
	}
	if t.Failed() {
		return
	}
	if got := a.BlobCount(); got != workers {
		t.Fatalf("BlobCount() = %d, want %d distinct blocks", got, workers)
	}
}
