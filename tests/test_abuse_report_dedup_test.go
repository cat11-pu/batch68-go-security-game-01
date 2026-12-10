package task

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-abuse-report-dedup"
)

func abuseTestConfig(capacity, retain, batch int) impl.Config {
	return impl.Config{
		Capacity:       capacity,
		RetainSegments: retain,
		SweepBatch:     batch,
	}
}

func reportID(i int) string {
	return fmt.Sprintf("%032x", i)
}

func reportFingerprint(i int) string {
	return fmt.Sprintf("%064x", i)
}

func mustSubmitReport(t *testing.T, ledger *impl.AbuseReportLedger, id, target, fingerprint string, now int64) impl.SubmissionResult {
	t.Helper()
	result, err := ledger.Submit(id, target, fingerprint, now)
	if err != nil {
		t.Fatalf("Submit(%q, %q, %q, %d) failed: %v", id, target, fingerprint, now, err)
	}
	return result
}

func TestNewAbuseReportLedgerNormalizesZeroConfig(t *testing.T) {
	ledger := impl.NewAbuseReportLedger(impl.Config{})
	want := impl.Config{
		Capacity:       100000,
		RetainSegments: 4,
		SweepBatch:     4096,
	}
	if got := ledger.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if got := ledger.Segment(); got != 1 {
		t.Fatalf("Segment() = %d, want 1 for a fresh ledger", got)
	}
	if got := ledger.Capacity(); got != 100000 {
		t.Fatalf("Capacity() = %d, want 100000", got)
	}
	if err := ledger.Configure(abuseTestConfig(8, 2, 4)); err != nil {
		t.Fatalf("Configure() = %v, want nil", err)
	}
}

func TestConfigureRejectsCapacityBelowTrackedReports(t *testing.T) {
	ledger := impl.NewAbuseReportLedger(abuseTestConfig(8, 2, 4))
	for i := 1; i <= 4; i++ {
		mustSubmitReport(t, ledger, reportID(i), "spam.example", reportFingerprint(i), int64(i))
	}
	if err := ledger.Configure(abuseTestConfig(3, 2, 4)); !errors.Is(err, impl.ErrCapacityBelowUsage) {
		t.Fatalf("Configure(capacity below tracked) = %v, want %v", err, impl.ErrCapacityBelowUsage)
	}
}

func TestConfigureRejectsZeroRetainSegments(t *testing.T) {
	ledger := impl.NewAbuseReportLedger(abuseTestConfig(8, 2, 4))
	if err := ledger.Configure(abuseTestConfig(8, 0, 4)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero retain) = %v, want %v", err, impl.ErrBadConfig)
	}
}

func TestSubmitCreatesCanonicalReport(t *testing.T) {
	ledger := impl.NewAbuseReportLedger(abuseTestConfig(8, 2, 4))
	id := reportID(1)
	fingerprint := reportFingerprint(1)
	result := mustSubmitReport(t, ledger, id, "spam.example", fingerprint, 10)

	report := result.Report
	if result.Duplicate || result.Duplicates != 0 {
		t.Fatalf("result = %+v, want a new canonical report without duplicates", result)
	}
	if report.ID != id || report.Target != "spam.example" || report.Segment != 1 || report.Sequence != 1 {
		t.Fatalf("report = %+v, want id %q in window 1 at sequence 1", report, id)
	}
	if report.Status != impl.StatusOpen || report.Duplicates != 0 || report.CreatedAt != 10 || report.UpdatedAt != 10 {
		t.Fatalf("report = %+v, want an open report created and updated at 10", report)
	}

	stored, err := ledger.Report(id)
	if err != nil {
		t.Fatalf("Report() failed: %v", err)
	}
	if stored != report {
		t.Fatalf("Report() = %+v, want %+v", stored, report)
	}
	status, err := ledger.Status(id)
	if err != nil || status != impl.StatusOpen {
		t.Fatalf("Status() = %v/%v, want open", status, err)
	}
	if count := ledger.LiveCount(); count != 1 {
		t.Fatalf("LiveCount() = %d, want 1", count)
	}
	stats := ledger.Stats()
	if stats.Accepted != 1 || stats.Duplicates != 0 || stats.Lookups != 1 || stats.Live != 1 || stats.Segment != 1 {
		t.Fatalf("stats = %+v, want one accepted report and one dedup lookup", stats)
	}
}

func TestDuplicateSubmissionFoldsIntoCanonicalReport(t *testing.T) {
	ledger := impl.NewAbuseReportLedger(abuseTestConfig(8, 2, 4))
	firstID := reportID(1)
	fingerprint := reportFingerprint(1)
	mustSubmitReport(t, ledger, firstID, "spam.example", fingerprint, 1)

	result := mustSubmitReport(t, ledger, reportID(2), "spam.example", fingerprint, 2)
	if !result.Duplicate || result.Report.ID != firstID || result.Duplicates != 1 {
		t.Fatalf("result = %+v, want a duplicate folded into %q with one duplicate", result, firstID)
	}
	stored, err := ledger.Report(firstID)
	if err != nil || stored.Duplicates != 1 || stored.UpdatedAt != 2 || stored.Sequence != 1 {
		t.Fatalf("Report(%q) = %+v/%v, want one duplicate and sequence 1", firstID, stored, err)
	}
	if _, err := ledger.Report(reportID(2)); !errors.Is(err, impl.ErrReportUnknown) {
		t.Fatalf("Report(duplicate id) = %v, want %v", err, impl.ErrReportUnknown)
	}
	if count := ledger.LiveCount(); count != 1 {
		t.Fatalf("LiveCount() = %d, want one canonical report", count)
	}
	stats := ledger.Stats()
	if stats.Accepted != 1 || stats.Duplicates != 1 || stats.Lookups != 2 || stats.Live != 1 {
		t.Fatalf("stats = %+v, want one accepted report, one duplicate and two lookups", stats)
	}
}

func TestSubmitRejectsReportIDConflict(t *testing.T) {
	ledger := impl.NewAbuseReportLedger(abuseTestConfig(8, 2, 4))
	id := reportID(1)
	mustSubmitReport(t, ledger, id, "spam.example", reportFingerprint(1), 1)

	if _, err := ledger.Submit(id, "phish.example", reportFingerprint(2), 2); !errors.Is(err, impl.ErrReportIDConflict) {
		t.Fatalf("Submit(conflicting id) = %v, want %v", err, impl.ErrReportIDConflict)
	}
	stored, err := ledger.Report(id)
	if err != nil || stored.Target != "spam.example" || stored.Duplicates != 0 || stored.Sequence != 1 {
		t.Fatalf("Report() = %+v/%v, want the original report untouched", stored, err)
	}
	stats := ledger.Stats()
	if stats.Conflicts != 1 || stats.Accepted != 1 || stats.Live != 1 {
		t.Fatalf("stats = %+v, want one conflict and one accepted report", stats)
	}
}

func TestRotateWindowAllowsSameFingerprintAgain(t *testing.T) {
	ledger := impl.NewAbuseReportLedger(abuseTestConfig(8, 2, 4))
	fingerprint := reportFingerprint(1)
	mustSubmitReport(t, ledger, reportID(1), "spam.example", fingerprint, 1)

	stamp, err := ledger.RotateWindow()
	if err != nil {
		t.Fatalf("RotateWindow() failed: %v", err)
	}
	if stamp.Segment != 2 || stamp.Reports != 0 || stamp.Duplicates != 0 || stamp.Retired || !stamp.Current {
		t.Fatalf("new window stamp = %+v, want an empty current window 2", stamp)
	}

	result := mustSubmitReport(t, ledger, reportID(2), "spam.example", fingerprint, 3)
	if result.Duplicate || result.Report.ID != reportID(2) || result.Report.Segment != 2 || result.Report.Sequence != 2 {
		t.Fatalf("result = %+v, want a fresh canonical report in window 2", result)
	}
	aggregate, err := ledger.FingerprintReport(fingerprint)
	if err != nil {
		t.Fatalf("FingerprintReport() failed: %v", err)
	}
	if aggregate.Reports != 2 || aggregate.Duplicates != 0 || aggregate.Segments != 2 || aggregate.Suppressed {
		t.Fatalf("fingerprint stamp = %+v, want two reports in two windows", aggregate)
	}
	stats := ledger.Stats()
	if stats.Accepted != 2 || stats.Rotations != 1 || stats.Live != 2 || stats.Segment != 2 {
		t.Fatalf("stats = %+v, want two accepted reports after one rotation", stats)
	}
}

func TestTriageCloseReopenFollowStateOrder(t *testing.T) {
	ledger := impl.NewAbuseReportLedger(abuseTestConfig(8, 2, 4))
	id := reportID(1)
	mustSubmitReport(t, ledger, id, "spam.example", reportFingerprint(1), 1)

	if _, err := ledger.Close(id); !errors.Is(err, impl.ErrBadTransition) {
		t.Fatalf("Close(open) = %v, want %v", err, impl.ErrBadTransition)
	}
	triaged, err := ledger.Triage(id)
	if err != nil || triaged.Status != impl.StatusTriaged {
		t.Fatalf("Triage() = %+v/%v, want a triaged report", triaged, err)
	}
	closed, err := ledger.Close(id)
	if err != nil || closed.Status != impl.StatusClosed {
		t.Fatalf("Close(triaged) = %+v/%v, want a closed report", closed, err)
	}
	if _, err := ledger.Triage(id); !errors.Is(err, impl.ErrBadTransition) {
		t.Fatalf("Triage(closed) = %v, want %v", err, impl.ErrBadTransition)
	}
	reopened, err := ledger.Reopen(id)
	if err != nil || reopened.Status != impl.StatusOpen {
		t.Fatalf("Reopen(closed) = %+v/%v, want an open report", reopened, err)
	}
	if _, err := ledger.Reopen(id); !errors.Is(err, impl.ErrBadTransition) {
		t.Fatalf("Reopen(open) = %v, want %v", err, impl.ErrBadTransition)
	}
	stats := ledger.Stats()
	if stats.Triaged != 1 || stats.Closed != 1 || stats.Reopened != 1 {
		t.Fatalf("stats = %+v, want one triage, one close and one reopen", stats)
	}
}

func TestSubmitRejectsMalformedInput(t *testing.T) {
	ledger := impl.NewAbuseReportLedger(abuseTestConfig(8, 2, 4))
	validID := reportID(1)
	validTarget := "spam.example"
	validFingerprint := reportFingerprint(1)

	ids := []string{
		"",
		"abc",
		strings.Repeat("A", 16),
		strings.Repeat("g", 16),
		strings.Repeat("a", impl.MaxReportIDLength+1),
	}
	for _, id := range ids {
		if _, err := ledger.Submit(id, validTarget, validFingerprint, 0); !errors.Is(err, impl.ErrInvalidReport) {
			t.Fatalf("Submit(id %q) = %v, want %v", id, err, impl.ErrInvalidReport)
		}
	}
	targets := []string{
		"",
		"spam\n.example",
		strings.Repeat("x", impl.MaxTargetLength+1),
	}
	for _, target := range targets {
		if _, err := ledger.Submit(validID, target, validFingerprint, 0); !errors.Is(err, impl.ErrInvalidTarget) {
			t.Fatalf("Submit(target %q) = %v, want %v", target, err, impl.ErrInvalidTarget)
		}
	}
	fingerprints := []string{
		"",
		"abc",
		strings.Repeat("A", 32),
		strings.Repeat("g", 32),
		strings.Repeat("a", impl.MaxFingerprintLength+1),
	}
	for _, fingerprint := range fingerprints {
		if _, err := ledger.Submit(validID, validTarget, fingerprint, 0); !errors.Is(err, impl.ErrInvalidFingerprint) {
			t.Fatalf("Submit(fingerprint %q) = %v, want %v", fingerprint, err, impl.ErrInvalidFingerprint)
		}
	}
	stats := ledger.Stats()
	if stats.Invalid != uint64(len(ids)+len(targets)+len(fingerprints)) || stats.Accepted != 0 || stats.Lookups != 0 || stats.Live != 0 {
		t.Fatalf("stats = %+v, want only invalid rejections and no dedup lookup", stats)
	}
}

func TestReportUnknownAndRetireSegment(t *testing.T) {
	ledger := impl.NewAbuseReportLedger(abuseTestConfig(8, 2, 4))
	if _, err := ledger.Report("bad"); !errors.Is(err, impl.ErrInvalidReport) {
		t.Fatalf("Report(malformed) = %v, want %v", err, impl.ErrInvalidReport)
	}
	if _, err := ledger.Report(reportID(9)); !errors.Is(err, impl.ErrReportUnknown) {
		t.Fatalf("Report(unknown) = %v, want %v", err, impl.ErrReportUnknown)
	}

	mustSubmitReport(t, ledger, reportID(1), "spam.example", reportFingerprint(1), 1)
	mustSubmitReport(t, ledger, reportID(2), "phish.example", reportFingerprint(2), 2)
	if _, err := ledger.RotateWindow(); err != nil {
		t.Fatalf("RotateWindow() failed: %v", err)
	}

	removed, err := ledger.RetireSegment(1)
	if err != nil || removed != 2 {
		t.Fatalf("RetireSegment(1) = %d/%v, want two removed reports", removed, err)
	}
	if _, err := ledger.Report(reportID(1)); !errors.Is(err, impl.ErrReportUnknown) {
		t.Fatalf("Report(retired) = %v, want %v", err, impl.ErrReportUnknown)
	}
	if _, err := ledger.RetireSegment(1); !errors.Is(err, impl.ErrSegmentUnknown) {
		t.Fatalf("RetireSegment(retired) = %v, want %v", err, impl.ErrSegmentUnknown)
	}
	if _, err := ledger.RetireSegment(2); !errors.Is(err, impl.ErrSegmentCurrent) {
		t.Fatalf("RetireSegment(current) = %v, want %v", err, impl.ErrSegmentCurrent)
	}
	stamp, err := ledger.SegmentReport(1)
	if err != nil || !stamp.Retired || stamp.Reports != 0 || stamp.Current {
		t.Fatalf("SegmentReport(1) = %+v/%v, want a retired empty window", stamp, err)
	}
	if _, err := ledger.SegmentReport(9); !errors.Is(err, impl.ErrSegmentUnknown) {
		t.Fatalf("SegmentReport(9) = %v, want %v", err, impl.ErrSegmentUnknown)
	}
	stats := ledger.Stats()
	if stats.Retired != 2 || stats.Live != 0 {
		t.Fatalf("stats = %+v, want two retired reports and no live report", stats)
	}
}

func TestSuppressedFingerprintRejectedUntilReleased(t *testing.T) {
	ledger := impl.NewAbuseReportLedger(abuseTestConfig(8, 2, 4))
	id := reportID(1)
	fingerprint := reportFingerprint(1)
	mustSubmitReport(t, ledger, id, "spam.example", fingerprint, 1)

	count, err := ledger.Suppress(fingerprint)
	if err != nil || count != 1 {
		t.Fatalf("Suppress() = %d/%v, want one tracked report", count, err)
	}
	if _, err := ledger.Submit(reportID(2), "spam.example", fingerprint, 2); !errors.Is(err, impl.ErrFingerprintSuppressed) {
		t.Fatalf("Submit(suppressed) = %v, want %v", err, impl.ErrFingerprintSuppressed)
	}
	released, err := ledger.Unsuppress(fingerprint)
	if err != nil || !released {
		t.Fatalf("Unsuppress() = %v/%v, want the fingerprint released", released, err)
	}
	released, err = ledger.Unsuppress(fingerprint)
	if err != nil || released {
		t.Fatalf("Unsuppress(second) = %v/%v, want false without error", released, err)
	}

	result := mustSubmitReport(t, ledger, reportID(2), "spam.example", fingerprint, 3)
	if !result.Duplicate || result.Report.ID != id || result.Duplicates != 1 {
		t.Fatalf("result = %+v, want a duplicate folded into %q", result, id)
	}
	stamp, err := ledger.FingerprintReport(fingerprint)
	if err != nil || stamp.Suppressed || stamp.Reports != 1 || stamp.Duplicates != 1 {
		t.Fatalf("FingerprintReport() = %+v/%v, want one report with one duplicate", stamp, err)
	}
	stats := ledger.Stats()
	if stats.Suppressed != 1 || stats.Accepted != 1 || stats.Duplicates != 1 || stats.Live != 1 {
		t.Fatalf("stats = %+v, want one suppressed rejection and one folded duplicate", stats)
	}
}

func TestCapacityRejectsWhenNoClosedReport(t *testing.T) {
	ledger := impl.NewAbuseReportLedger(abuseTestConfig(3, 2, 4))
	for i := 1; i <= 3; i++ {
		mustSubmitReport(t, ledger, reportID(i), "spam.example", reportFingerprint(i), int64(i))
	}
	if _, err := ledger.Submit(reportID(4), "spam.example", reportFingerprint(4), 4); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("Submit(at capacity) = %v, want %v", err, impl.ErrCapacity)
	}
	if count := ledger.LiveCount(); count != 3 {
		t.Fatalf("LiveCount() = %d, want 3 after the capacity rejection", count)
	}

	if _, err := ledger.Triage(reportID(1)); err != nil {
		t.Fatalf("Triage() failed: %v", err)
	}
	if _, err := ledger.Close(reportID(1)); err != nil {
		t.Fatalf("Close() failed: %v", err)
	}
	result := mustSubmitReport(t, ledger, reportID(4), "spam.example", reportFingerprint(4), 5)
	if result.Report.Sequence != 4 {
		t.Fatalf("result = %+v, want acceptance sequence 4", result)
	}
	if _, err := ledger.Report(reportID(1)); !errors.Is(err, impl.ErrReportUnknown) {
		t.Fatalf("Report(evicted) = %v, want the oldest closed report evicted", err)
	}
	stats := ledger.Stats()
	if stats.Accepted != 4 || stats.Evicted != 1 || stats.Live != 3 {
		t.Fatalf("stats = %+v, want four admissions and one eviction", stats)
	}
}

func TestRetireSegmentFreesReportsWithinSweepBatch(t *testing.T) {
	ledger := impl.NewAbuseReportLedger(abuseTestConfig(8, 2, 1))
	mustSubmitReport(t, ledger, reportID(1), "spam.example", reportFingerprint(1), 1)
	mustSubmitReport(t, ledger, reportID(2), "phish.example", reportFingerprint(2), 2)
	if _, err := ledger.RotateWindow(); err != nil {
		t.Fatalf("RotateWindow() failed: %v", err)
	}
	mustSubmitReport(t, ledger, reportID(3), "spam.example", reportFingerprint(3), 3)
	mustSubmitReport(t, ledger, reportID(4), "phish.example", reportFingerprint(4), 4)

	removed, err := ledger.RetireSegment(1)
	if err != nil || removed != 2 {
		t.Fatalf("RetireSegment(1) = %d/%v, want two removed reports", removed, err)
	}
	if count := ledger.LiveCount(); count != 2 {
		t.Fatalf("LiveCount() = %d, want the two window 2 reports", count)
	}
	first, err := ledger.Sweep()
	if err != nil {
		t.Fatalf("Sweep() failed: %v", err)
	}
	if first.FreedReports != 1 || first.DroppedSegments != 0 || first.Remaining != 1 || first.Live != 2 || first.Segment != 2 {
		t.Fatalf("first sweep = %+v, want one freed report and one remaining", first)
	}
	second, err := ledger.Sweep()
	if err != nil {
		t.Fatalf("second Sweep() failed: %v", err)
	}
	if second.FreedReports != 1 || second.DroppedSegments != 0 || second.Remaining != 0 || second.Live != 2 {
		t.Fatalf("second sweep = %+v, want the last retired report freed", second)
	}
	stamp, err := ledger.SegmentReport(1)
	if err != nil || !stamp.Retired || stamp.Reports != 0 {
		t.Fatalf("SegmentReport(1) = %+v/%v, want the retired shell kept", stamp, err)
	}
	stats := ledger.Stats()
	if stats.Retired != 2 || stats.Sweeps != 2 || stats.Live != 2 {
		t.Fatalf("stats = %+v, want two retired reports over two sweeps", stats)
	}
}

func TestSnapshotRestorePreservesDedupState(t *testing.T) {
	ledger := impl.NewAbuseReportLedger(abuseTestConfig(8, 2, 4))
	firstID := reportID(1)
	thirdID := reportID(3)
	fourthID := reportID(4)
	fingerprint := reportFingerprint(1)
	mustSubmitReport(t, ledger, firstID, "spam.example", fingerprint, 1)
	mustSubmitReport(t, ledger, reportID(2), "spam.example", fingerprint, 2)
	mustSubmitReport(t, ledger, thirdID, "phish.example", reportFingerprint(2), 3)
	if _, err := ledger.Triage(firstID); err != nil {
		t.Fatalf("Triage() failed: %v", err)
	}
	if _, err := ledger.Close(firstID); err != nil {
		t.Fatalf("Close() failed: %v", err)
	}
	if _, err := ledger.RotateWindow(); err != nil {
		t.Fatalf("RotateWindow() failed: %v", err)
	}
	mustSubmitReport(t, ledger, fourthID, "spam.example", fingerprint, 4)

	snapshot, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}

	fifthID := reportID(5)
	mustSubmitReport(t, ledger, fifthID, "abuse.example", reportFingerprint(3), 5)
	if _, err := ledger.RotateWindow(); err != nil {
		t.Fatalf("second RotateWindow() failed: %v", err)
	}
	if _, err := ledger.Triage(thirdID); err != nil {
		t.Fatalf("Triage() after snapshot failed: %v", err)
	}
	if _, err := ledger.Close(thirdID); err != nil {
		t.Fatalf("Close() after snapshot failed: %v", err)
	}

	if err := ledger.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if got := ledger.Segment(); got != 2 {
		t.Fatalf("Segment() after restore = %d, want the snapshot window 2", got)
	}
	if count := ledger.LiveCount(); count != 3 {
		t.Fatalf("LiveCount() after restore = %d, want 3", count)
	}
	closed, err := ledger.Report(firstID)
	if err != nil || closed.Status != impl.StatusClosed || closed.Duplicates != 1 {
		t.Fatalf("Report(%q) after restore = %+v/%v, want the closed report with one duplicate", firstID, closed, err)
	}
	third, err := ledger.Report(thirdID)
	if err != nil || third.Status != impl.StatusOpen || third.Segment != 1 {
		t.Fatalf("Report(%q) after restore = %+v/%v, want the snapshot open report", thirdID, third, err)
	}
	fourth, err := ledger.Report(fourthID)
	if err != nil || fourth.Segment != 2 || fourth.Sequence != 3 || fourth.Duplicates != 0 {
		t.Fatalf("Report(%q) after restore = %+v/%v, want the window 2 report", fourthID, fourth, err)
	}
	if _, err := ledger.Report(fifthID); !errors.Is(err, impl.ErrReportUnknown) {
		t.Fatalf("Report(post-snapshot) = %v, want it gone after restore", err)
	}
	if _, err := ledger.SegmentReport(3); !errors.Is(err, impl.ErrSegmentUnknown) {
		t.Fatalf("SegmentReport(3) after restore = %v, want the post-snapshot window gone", err)
	}
	stamp, err := ledger.FingerprintReport(fingerprint)
	if err != nil || stamp.Reports != 2 || stamp.Duplicates != 1 || stamp.Segments != 2 {
		t.Fatalf("FingerprintReport() = %+v/%v, want two reports in two windows with one duplicate", stamp, err)
	}

	result := mustSubmitReport(t, ledger, reportID(6), "spam.example", fingerprint, 6)
	if !result.Duplicate || result.Report.ID != fourthID || result.Duplicates != 1 {
		t.Fatalf("result = %+v, want a duplicate folded into %q", result, fourthID)
	}
	stats := ledger.Stats()
	if stats.Accepted != 3 || stats.Duplicates != 2 || stats.Restores != 1 || stats.Live != 3 || stats.Segment != 2 {
		t.Fatalf("stats = %+v, want three accepted reports and two duplicates after one restore", stats)
	}

	if err := ledger.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	kept, err := ledger.Report(fourthID)
	if err != nil || kept.Duplicates != 1 || kept.Sequence != 3 {
		t.Fatalf("Report() after broken restore = %+v/%v, want the previous state kept", kept, err)
	}
}

func TestConcurrentDistinctFingerprintsAcceptedOnce(t *testing.T) {
	ledger := impl.NewAbuseReportLedger(abuseTestConfig(100, 4, 16))
	const workers = 32
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 1; i <= workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			result, err := ledger.Submit(reportID(i), fmt.Sprintf("target-%d.example", i), reportFingerprint(i), 10)
			if err != nil {
				errs <- fmt.Errorf("Submit(%d): %w", i, err)
				return
			}
			if result.Duplicate || result.Report.Sequence == 0 || result.Report.Segment != 1 {
				errs <- fmt.Errorf("Submit(%d) = %+v, want a new window 1 report", i, result)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent submission failed: %v", err)
	}
	if t.Failed() {
		t.FailNow()
	}

	stats := ledger.Stats()
	if stats.Accepted != workers || stats.Duplicates != 0 || stats.Live != workers {
		t.Fatalf("stats = %+v, want %d distinct accepted reports", stats, workers)
	}
	sequences := make(map[uint64]struct{}, workers)
	for i := 1; i <= workers; i++ {
		report, err := ledger.Report(reportID(i))
		if err != nil {
			t.Fatalf("Report(%q) failed: %v", reportID(i), err)
		}
		if report.Target != fmt.Sprintf("target-%d.example", i) || report.Status != impl.StatusOpen || report.Segment != 1 {
			t.Fatalf("report = %+v, want the original target open in window 1", report)
		}
		sequences[report.Sequence] = struct{}{}
	}
	if len(sequences) != workers {
		t.Fatalf("distinct sequences = %d, want %d", len(sequences), workers)
	}
}
