package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch69-go-infra-readahead-window-residency"
)

func testResidencyLimits() impl.ResidencyLimits {
	return impl.ResidencyLimits{
		MaxReaders:    8,
		MaxResident:   16,
		MinAheadPages: 2,
		MaxAheadPages: 8,
		MaxLeasePages: 4,
		PageBytes:     4096,
	}
}

func attachTestReader(t *testing.T, l *impl.WindowResidencyLedger, readerID string, startPage int64) impl.ReaderView {
	t.Helper()
	view, err := l.AttachReader(readerID, startPage)
	if err != nil {
		t.Fatalf("AttachReader(%q, %d): %v", readerID, startPage, err)
	}
	return view
}

func advanceTestCursor(t *testing.T, l *impl.WindowResidencyLedger, readerID string, pageNo int64) impl.ReaderView {
	t.Helper()
	view, err := l.AdvanceCursor(readerID, pageNo)
	if err != nil {
		t.Fatalf("AdvanceCursor(%q, %d): %v", readerID, pageNo, err)
	}
	return view
}

func admitTestPage(t *testing.T, l *impl.WindowResidencyLedger, readerID string, pageNo int64) impl.PageView {
	t.Helper()
	view, err := l.AdmitPage(readerID, pageNo)
	if err != nil {
		t.Fatalf("AdmitPage(%q, %d): %v", readerID, pageNo, err)
	}
	return view
}

func grantTestLease(t *testing.T, l *impl.WindowResidencyLedger, readerID string, pages int) impl.LeaseView {
	t.Helper()
	lease, err := l.GrantLease(readerID, pages)
	if err != nil {
		t.Fatalf("GrantLease(%q, %d): %v", readerID, pages, err)
	}
	return lease
}

func settleTestLease(t *testing.T, l *impl.WindowResidencyLedger, leaseID string) impl.LeaseView {
	t.Helper()
	lease, err := l.SettleLease(leaseID)
	if err != nil {
		t.Fatalf("SettleLease(%q): %v", leaseID, err)
	}
	return lease
}

func TestFreshLedgerHasNoReadersOrPages(t *testing.T) {
	l := impl.NewWindowResidencyLedger(testResidencyLimits())
	if got := l.Limits(); got != testResidencyLimits() {
		t.Fatalf("Limits() = %+v, want %+v", got, testResidencyLimits())
	}
	if count := l.ResidentCount(); count != 0 {
		t.Fatalf("ResidentCount() = %d, want 0", count)
	}
	if bytes := l.ResidentBytes(); bytes != 0 {
		t.Fatalf("ResidentBytes() = %d, want 0", bytes)
	}
	if _, ok := l.ReaderOf("reader-a"); ok {
		t.Fatal("ReaderOf returned a reader for an empty ledger")
	}
	if stats := l.Stats(); stats.Readers != 0 || stats.Leases != 0 || stats.Admits != 0 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want empty counters", stats)
	}
}

func TestApplyLimitsReplacesBoundsAndRejectsInvalid(t *testing.T) {
	l := impl.NewWindowResidencyLedger(testResidencyLimits())
	want := impl.ResidencyLimits{
		MaxReaders:    16,
		MaxResident:   64,
		MinAheadPages: 4,
		MaxAheadPages: 16,
		MaxLeasePages: 8,
		PageBytes:     8192,
	}
	if err := l.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := l.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	bad := []impl.ResidencyLimits{
		{MaxReaders: 0, MaxResident: 16, MinAheadPages: 2, MaxAheadPages: 8, MaxLeasePages: 4, PageBytes: 4096},
		{MaxReaders: 8, MaxResident: 0, MinAheadPages: 2, MaxAheadPages: 8, MaxLeasePages: 4, PageBytes: 4096},
		{MaxReaders: 8, MaxResident: 16, MinAheadPages: 0, MaxAheadPages: 8, MaxLeasePages: 4, PageBytes: 4096},
		{MaxReaders: 8, MaxResident: 16, MinAheadPages: 8, MaxAheadPages: 8, MaxLeasePages: 4, PageBytes: 4096},
		{MaxReaders: 8, MaxResident: 16, MinAheadPages: 2, MaxAheadPages: 8, MaxLeasePages: 0, PageBytes: 4096},
		{MaxReaders: 8, MaxResident: 16, MinAheadPages: 2, MaxAheadPages: 4, MaxLeasePages: 8, PageBytes: 4096},
		{MaxReaders: 8, MaxResident: 16, MinAheadPages: 2, MaxAheadPages: 8, MaxLeasePages: 4, PageBytes: 0},
	}
	for i, limits := range bad {
		if err := l.ApplyLimits(limits); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("bad limits %d: ApplyLimits error = %v, want ErrInvalidArgument", i, err)
		}
	}
	if got := l.Limits(); got != want {
		t.Fatalf("Limits() after rejected changes = %+v, want %+v", got, want)
	}
}

func TestAttachReaderStartsIdleAtMinAhead(t *testing.T) {
	l := impl.NewWindowResidencyLedger(testResidencyLimits())
	view := attachTestReader(t, l, "reader-a", 10)
	want := impl.ReaderView{
		ReaderID:  "reader-a",
		Phase:     impl.PhaseIdle,
		Epoch:     1,
		Cursor:    10,
		Ahead:     2,
		Credit:    4,
		Direction: impl.DirNone,
		Pinned:    0,
		Resident:  0,
		Leases:    0,
	}
	if view != want {
		t.Fatalf("AttachReader = %+v, want %+v", view, want)
	}
	stored, ok := l.ReaderOf("reader-a")
	if !ok || stored != want {
		t.Fatalf("ReaderOf = %+v/%v, want the attached reader", stored, ok)
	}
	if stats := l.Stats(); stats.Readers != 1 || stats.Attached != 1 {
		t.Fatalf("Stats() = %+v, want one attached reader", stats)
	}
}

func TestAdvanceForwardWarmsThenStreams(t *testing.T) {
	l := impl.NewWindowResidencyLedger(testResidencyLimits())
	attachTestReader(t, l, "reader-a", 10)
	view := advanceTestCursor(t, l, "reader-a", 11)
	if view.Phase != impl.PhaseWarming || view.Ahead != 4 || view.Direction != impl.DirForward || view.Cursor != 11 {
		t.Fatalf("first forward advance = %+v, want the warming window of 4 at page 11", view)
	}
	view = advanceTestCursor(t, l, "reader-a", 12)
	if view.Phase != impl.PhaseStreaming || view.Ahead != 8 || view.Direction != impl.DirForward || view.Cursor != 12 {
		t.Fatalf("second forward advance = %+v, want the streaming window of 8 at page 12", view)
	}
	view = advanceTestCursor(t, l, "reader-a", 13)
	if view.Phase != impl.PhaseStreaming || view.Ahead != 8 {
		t.Fatalf("third forward advance = %+v, want the window capped at 8", view)
	}
	if stats := l.Stats(); stats.Advances != 3 {
		t.Fatalf("Stats() = %+v, want three advances", stats)
	}
}

func TestRewindAndJumpExpireLeases(t *testing.T) {
	l := impl.NewWindowResidencyLedger(testResidencyLimits())
	attachTestReader(t, l, "reader-a", 10)
	advanceTestCursor(t, l, "reader-a", 11)
	advanceTestCursor(t, l, "reader-a", 12)
	lease := grantTestLease(t, l, "reader-a", 3)
	if lease.StartPage != 13 || lease.Pages != 3 || lease.State != impl.LeaseGranted || lease.Epoch != 1 {
		t.Fatalf("GrantLease = %+v, want a three page lease at page 13", lease)
	}
	view := advanceTestCursor(t, l, "reader-a", 5)
	if view.Phase != impl.PhaseCooling || view.Ahead != 2 || view.Direction != impl.DirRewind || view.Cursor != 5 {
		t.Fatalf("rewind = %+v, want the cooling minimum window at page 5", view)
	}
	expired, ok := l.LeaseOf(lease.LeaseID)
	if !ok {
		t.Fatal("LeaseOf cannot find the granted lease after the rewind")
	}
	if expired.State != impl.LeaseExpired || expired.Pages != 3 || expired.Epoch != 1 {
		t.Fatalf("LeaseOf = %+v, want the expired first-generation lease", expired)
	}
	if _, err := l.SettleLease(lease.LeaseID); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("settling an expired lease = %v, want ErrLeaseExpired", err)
	}
	view = advanceTestCursor(t, l, "reader-a", 40)
	if view.Phase != impl.PhaseCooling || view.Direction != impl.DirJump || view.Cursor != 40 || view.Ahead != 2 {
		t.Fatalf("jump = %+v, want a cooling jump to page 40 at the minimum window", view)
	}
	if stats := l.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats() = %+v, want one expired lease", stats)
	}
}

func TestGrantAndSettleLeaseAdmitsPages(t *testing.T) {
	l := impl.NewWindowResidencyLedger(testResidencyLimits())
	attachTestReader(t, l, "reader-a", 10)
	lease := grantTestLease(t, l, "reader-a", 3)
	if lease.LeaseID == "" {
		t.Fatal("GrantLease returned an empty lease identifier")
	}
	if lease.StartPage != 11 || lease.Pages != 3 || lease.State != impl.LeaseGranted || lease.Epoch != 1 {
		t.Fatalf("GrantLease = %+v, want a granted three page lease at page 11", lease)
	}
	if reader, ok := l.ReaderOf("reader-a"); !ok || reader.Credit != 1 || reader.Leases != 1 {
		t.Fatalf("ReaderOf = %+v/%v, want one lease and a single page of credit", reader, ok)
	}
	settled := settleTestLease(t, l, lease.LeaseID)
	if settled.State != impl.LeaseSettled {
		t.Fatalf("SettleLease = %+v, want the settled lease", settled)
	}
	for pageNo := int64(11); pageNo <= 13; pageNo++ {
		page, ok := l.PageOf("reader-a", pageNo)
		if !ok || page.State != impl.PageResident || page.Pins != 0 {
			t.Fatalf("PageOf(%d) = %+v/%v, want a resident page", pageNo, page, ok)
		}
	}
	if count := l.ResidentCount(); count != 3 {
		t.Fatalf("ResidentCount() = %d, want 3", count)
	}
	if bytes := l.ResidentBytes(); bytes != 3*4096 {
		t.Fatalf("ResidentBytes() = %d, want %d", bytes, 3*4096)
	}
	if reader, ok := l.ReaderOf("reader-a"); !ok || reader.Resident != 3 || reader.Credit != 4 {
		t.Fatalf("ReaderOf = %+v/%v, want three resident pages and the full credit", reader, ok)
	}
	if stats := l.Stats(); stats.Settled != 1 || stats.Admits != 3 {
		t.Fatalf("Stats() = %+v, want one settle and three admissions", stats)
	}
}

func TestPlanWindowClampsToAheadAndCredit(t *testing.T) {
	l := impl.NewWindowResidencyLedger(testResidencyLimits())
	attachTestReader(t, l, "reader-a", 10)
	plan, err := l.PlanWindow("reader-a", 9)
	if err != nil {
		t.Fatalf("PlanWindow: %v", err)
	}
	want := impl.WindowPlan{
		ReaderID:  "reader-a",
		Epoch:     1,
		Phase:     impl.PhaseIdle,
		Direction: impl.DirNone,
		FromPage:  11,
		ToPage:    12,
		Ahead:     2,
		Credit:    4,
		Reused:    0,
		Compared:  2,
	}
	if plan != want {
		t.Fatalf("PlanWindow = %+v, want %+v", plan, want)
	}
	admitTestPage(t, l, "reader-a", 11)
	plan, err = l.PlanWindow("reader-a", 9)
	if err != nil {
		t.Fatalf("PlanWindow after admission: %v", err)
	}
	if plan.Reused != 1 || plan.Compared != 2 || plan.FromPage != 11 || plan.ToPage != 12 {
		t.Fatalf("PlanWindow after admission = %+v, want one reused page in the same window", plan)
	}
	plan, err = l.PlanWindow("reader-a", 1)
	if err != nil {
		t.Fatalf("PlanWindow with a one page cap: %v", err)
	}
	if plan.ToPage != 11 || plan.Ahead != 2 {
		t.Fatalf("PlanWindow with a one page cap = %+v, want only page 11 planned", plan)
	}
}

func TestPinSurvivesTrimUntilUnpinned(t *testing.T) {
	l := impl.NewWindowResidencyLedger(testResidencyLimits())
	attachTestReader(t, l, "reader-a", 10)
	admitTestPage(t, l, "reader-a", 11)
	admitTestPage(t, l, "reader-a", 12)
	pinned, err := l.PinPage("reader-a", 11)
	if err != nil {
		t.Fatalf("PinPage: %v", err)
	}
	if pinned.Pins != 1 || pinned.State != impl.PageResident {
		t.Fatalf("PinPage = %+v, want one pin on a resident page", pinned)
	}
	view, err := l.TrimReader("reader-a")
	if err != nil {
		t.Fatalf("TrimReader: %v", err)
	}
	if view.Phase != impl.PhaseIdle || view.Epoch != 2 || view.Ahead != 2 || view.Resident != 1 || view.Pinned != 1 {
		t.Fatalf("TrimReader = %+v, want an idle second-generation reader keeping one pinned page", view)
	}
	if page, ok := l.PageOf("reader-a", 11); !ok || page.State != impl.PageResident || page.Pins != 1 {
		t.Fatalf("PageOf(11) after trim = %+v/%v, want the pinned page", page, ok)
	}
	if _, ok := l.PageOf("reader-a", 12); ok {
		t.Fatal("PageOf(12) after trim reports an unpinned page")
	}
	if _, err := l.ReleasePage("reader-a", 11); !errors.Is(err, impl.ErrPagePinned) {
		t.Fatalf("releasing a pinned page = %v, want ErrPagePinned", err)
	}
	unpinned, err := l.UnpinPage("reader-a", 11)
	if err != nil {
		t.Fatalf("UnpinPage: %v", err)
	}
	if unpinned.Pins != 0 {
		t.Fatalf("UnpinPage = %+v, want zero pins", unpinned)
	}
	if _, err := l.UnpinPage("reader-a", 11); !errors.Is(err, impl.ErrPageNotPinned) {
		t.Fatalf("second UnpinPage = %v, want ErrPageNotPinned", err)
	}
	if dropped, err := l.ReleasePage("reader-a", 11); err != nil || dropped.State != impl.PageDropped {
		t.Fatalf("ReleasePage = %+v/%v, want the page dropped", dropped, err)
	}
	if count := l.ResidentCount(); count != 0 {
		t.Fatalf("ResidentCount() = %d, want 0", count)
	}
}

func TestAttachRejectsDuplicateAndReaderCap(t *testing.T) {
	limits := testResidencyLimits()
	limits.MaxReaders = 2
	l := impl.NewWindowResidencyLedger(limits)
	attachTestReader(t, l, "reader-a", 0)
	attachTestReader(t, l, "reader-b", 0)
	if _, err := l.AttachReader("reader-a", 5); !errors.Is(err, impl.ErrReaderExists) {
		t.Fatalf("duplicate attach = %v, want ErrReaderExists", err)
	}
	if _, err := l.AttachReader("reader-c", 0); !errors.Is(err, impl.ErrReaderCap) {
		t.Fatalf("attach over the reader cap = %v, want ErrReaderCap", err)
	}
	if _, err := l.AttachReader("", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("attach with an empty identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.AttachReader("reader-d", -1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("attach at a negative page = %v, want ErrInvalidArgument", err)
	}
	if stats := l.Stats(); stats.Readers != 2 || stats.Attached != 2 {
		t.Fatalf("Stats() = %+v, want two attached readers", stats)
	}
}

func TestAdvanceRejectsUnknownDetachedAndNegative(t *testing.T) {
	l := impl.NewWindowResidencyLedger(testResidencyLimits())
	if _, err := l.AdvanceCursor("ghost", 1); !errors.Is(err, impl.ErrReaderUnknown) {
		t.Fatalf("advancing an unknown reader = %v, want ErrReaderUnknown", err)
	}
	attachTestReader(t, l, "reader-a", 10)
	if _, err := l.AdvanceCursor("reader-a", -1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("advancing to a negative page = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.DetachReader("reader-a"); err != nil {
		t.Fatalf("DetachReader: %v", err)
	}
	if _, err := l.AdvanceCursor("reader-a", 11); !errors.Is(err, impl.ErrReaderDetached) {
		t.Fatalf("advancing a detached reader = %v, want ErrReaderDetached", err)
	}
	if _, err := l.DetachReader("reader-a"); !errors.Is(err, impl.ErrReaderDetached) {
		t.Fatalf("second DetachReader = %v, want ErrReaderDetached", err)
	}
}

func TestGrantRejectsOverlapAndCreditShortfall(t *testing.T) {
	l := impl.NewWindowResidencyLedger(testResidencyLimits())
	attachTestReader(t, l, "reader-a", 10)
	grantTestLease(t, l, "reader-a", 2)
	if _, err := l.GrantLease("reader-a", 2); !errors.Is(err, impl.ErrLeaseOverlap) {
		t.Fatalf("overlapping lease = %v, want ErrLeaseOverlap", err)
	}
	if _, err := l.GrantLease("reader-a", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero page lease = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.GrantLease("reader-a", 5); !errors.Is(err, impl.ErrLeaseCap) {
		t.Fatalf("lease over the page limit = %v, want ErrLeaseCap", err)
	}
	if _, err := l.GrantLease("ghost", 1); !errors.Is(err, impl.ErrReaderUnknown) {
		t.Fatalf("lease on an unknown reader = %v, want ErrReaderUnknown", err)
	}
	advanceTestCursor(t, l, "reader-a", 11)
	advanceTestCursor(t, l, "reader-a", 12)
	grantTestLease(t, l, "reader-a", 2)
	if _, err := l.GrantLease("reader-a", 1); !errors.Is(err, impl.ErrLeaseCredit) {
		t.Fatalf("lease over the remaining credit = %v, want ErrLeaseCredit", err)
	}
	if stats := l.Stats(); stats.Rejected < 4 {
		t.Fatalf("Stats() = %+v, want at least four rejections", stats)
	}
}

func TestSettleRejectsExpiredAndSettledLease(t *testing.T) {
	l := impl.NewWindowResidencyLedger(testResidencyLimits())
	attachTestReader(t, l, "reader-a", 10)
	lease := grantTestLease(t, l, "reader-a", 2)
	settleTestLease(t, l, lease.LeaseID)
	if _, err := l.SettleLease(lease.LeaseID); !errors.Is(err, impl.ErrLeaseSettled) {
		t.Fatalf("second SettleLease = %v, want ErrLeaseSettled", err)
	}
	if _, err := l.SettleLease("lease-missing"); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("SettleLease on an unknown lease = %v, want ErrLeaseMissing", err)
	}
	second := grantTestLease(t, l, "reader-a", 2)
	advanceTestCursor(t, l, "reader-a", 5)
	if _, err := l.SettleLease(second.LeaseID); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("settling a lease expired by a rewind = %v, want ErrLeaseExpired", err)
	}
}

func TestResidentBudgetExhaustedRejectsAdmit(t *testing.T) {
	limits := testResidencyLimits()
	limits.MaxResident = 2
	l := impl.NewWindowResidencyLedger(limits)
	attachTestReader(t, l, "reader-a", 10)
	admitTestPage(t, l, "reader-a", 11)
	admitTestPage(t, l, "reader-a", 12)
	if _, err := l.AdmitPage("reader-a", 13); !errors.Is(err, impl.ErrResidentCap) {
		t.Fatalf("admission over the resident budget = %v, want ErrResidentCap", err)
	}
	if _, err := l.AdmitPage("reader-a", 11); !errors.Is(err, impl.ErrPageResident) {
		t.Fatalf("duplicate admission = %v, want ErrPageResident", err)
	}
	if count := l.ResidentCount(); count != 2 {
		t.Fatalf("ResidentCount() = %d, want 2", count)
	}
	if bytes := l.ResidentBytes(); bytes != 8192 {
		t.Fatalf("ResidentBytes() = %d, want 8192", bytes)
	}
	if stats := l.Stats(); stats.Admits != 2 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want two admissions and two rejections", stats)
	}
}

func TestDetachRejectsPinnedAndReleasesResidency(t *testing.T) {
	l := impl.NewWindowResidencyLedger(testResidencyLimits())
	attachTestReader(t, l, "reader-a", 10)
	admitTestPage(t, l, "reader-a", 11)
	if _, err := l.PinPage("reader-a", 11); err != nil {
		t.Fatalf("PinPage: %v", err)
	}
	if _, err := l.DetachReader("reader-a"); !errors.Is(err, impl.ErrPagePinned) {
		t.Fatalf("detaching a reader with a pinned page = %v, want ErrPagePinned", err)
	}
	if _, err := l.UnpinPage("reader-a", 11); err != nil {
		t.Fatalf("UnpinPage: %v", err)
	}
	view, err := l.DetachReader("reader-a")
	if err != nil {
		t.Fatalf("DetachReader: %v", err)
	}
	if view.Phase != impl.PhaseDetached || view.Epoch != 2 || view.Ahead != 0 || view.Resident != 0 {
		t.Fatalf("DetachReader = %+v, want the detached second-generation reader", view)
	}
	if _, ok := l.ReaderOf("reader-a"); ok {
		t.Fatal("ReaderOf reports a detached reader")
	}
	if count := l.ResidentCount(); count != 0 {
		t.Fatalf("ResidentCount() = %d, want 0", count)
	}
	if stats := l.Stats(); stats.Detached != 1 {
		t.Fatalf("Stats() = %+v, want one detached reader", stats)
	}
}

func TestExportLedgerResumesEpochAndCredit(t *testing.T) {
	l := impl.NewWindowResidencyLedger(testResidencyLimits())
	attachTestReader(t, l, "reader-a", 10)
	advanceTestCursor(t, l, "reader-a", 11)
	advanceTestCursor(t, l, "reader-a", 12)
	lease := grantTestLease(t, l, "reader-a", 3)
	settleTestLease(t, l, lease.LeaseID)
	admitTestPage(t, l, "reader-a", 20)
	if _, err := l.PinPage("reader-a", 20); err != nil {
		t.Fatalf("PinPage: %v", err)
	}
	data, err := l.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportLedger returned an empty payload")
	}
	target := impl.NewWindowResidencyLedger(impl.ResidencyLimits{
		MaxReaders:    1,
		MaxResident:   1,
		MinAheadPages: 1,
		MaxAheadPages: 2,
		MaxLeasePages: 1,
		PageBytes:     1,
	})
	if err := target.LoadLedger(data); err != nil {
		t.Fatalf("LoadLedger: %v", err)
	}
	if got := target.Limits(); got != testResidencyLimits() {
		t.Fatalf("Limits() after load = %+v, want %+v", got, testResidencyLimits())
	}
	reader, ok := target.ReaderOf("reader-a")
	if !ok || reader.Phase != impl.PhaseStreaming || reader.Epoch != 1 || reader.Ahead != 8 || reader.Credit != 1 || reader.Pinned != 1 {
		t.Fatalf("ReaderOf after load = %+v/%v, want the streaming reader with one pin", reader, ok)
	}
	if count := target.ResidentCount(); count != 4 {
		t.Fatalf("ResidentCount() after load = %d, want 4", count)
	}
	if page, ok := target.PageOf("reader-a", 20); !ok || page.State != impl.PageResident || page.Pins != 1 {
		t.Fatalf("PageOf(20) after load = %+v/%v, want the pinned page", page, ok)
	}
	if _, ok := target.LeaseOf(lease.LeaseID); !ok {
		t.Fatal("LeaseOf after load cannot find the settled lease")
	}
	view, err := target.AdvanceCursor("reader-a", 5)
	if err != nil {
		t.Fatalf("AdvanceCursor after load: %v", err)
	}
	if view.Epoch != 2 || view.Phase != impl.PhaseCooling {
		t.Fatalf("AdvanceCursor after load = %+v, want the reader advanced beyond the restored epoch", view)
	}
	if stats := target.Stats(); stats.Settled != 1 || stats.Admits != 4 || stats.Pins != 1 {
		t.Fatalf("Stats() after load = %+v, want the restored counters", stats)
	}
}

func TestLoadLedgerRejectsMalformedPayloads(t *testing.T) {
	l := impl.NewWindowResidencyLedger(testResidencyLimits())
	attachTestReader(t, l, "reader-a", 10)
	admitTestPage(t, l, "reader-a", 11)
	data, err := l.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger: %v", err)
	}
	corrupt := append([]byte(nil), data...)
	corrupt[len(corrupt)/2] ^= 0xff
	bad := [][]byte{
		nil,
		{},
		[]byte("not-a-residency-ledger"),
		data[:len(data)/2],
		corrupt,
		append([]byte{0}, data...),
	}
	for i, payload := range bad {
		if err := l.LoadLedger(payload); !errors.Is(err, impl.ErrBadLedger) {
			t.Fatalf("LoadLedger(payload %d) = %v, want ErrBadLedger", i, err)
		}
		if reader, ok := l.ReaderOf("reader-a"); !ok || reader.Resident != 1 || reader.Epoch != 1 {
			t.Fatalf("reader after rejected payload %d = %+v/%v, want the untouched reader", i, reader, ok)
		}
		if count := l.ResidentCount(); count != 1 {
			t.Fatalf("ResidentCount after rejected payload %d = %d, want 1", i, count)
		}
	}
}

func TestConcurrentDifferentReadersSettle(t *testing.T) {
	limits := testResidencyLimits()
	limits.MaxReaders = 16
	limits.MaxResident = 64
	l := impl.NewWindowResidencyLedger(limits)
	const workers = 8
	for i := 0; i < workers; i++ {
		attachTestReader(t, l, fmt.Sprintf("reader-c%02d", i), int64(i*10))
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			id := fmt.Sprintf("reader-c%02d", i)
			lease, err := l.GrantLease(id, 2)
			if err != nil {
				errs[i] = err
				return
			}
			_, errs[i] = l.SettleLease(lease.LeaseID)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("reader %d failed: %v", i, err)
		}
	}
	for i := 0; i < workers; i++ {
		id := fmt.Sprintf("reader-c%02d", i)
		if pages := l.PagesOf(id); len(pages) != 2 {
			t.Fatalf("PagesOf(%q) = %+v, want two resident pages", id, pages)
		}
		if reader, ok := l.ReaderOf(id); !ok || reader.Credit != 4 || reader.Resident != 2 {
			t.Fatalf("ReaderOf(%q) = %+v/%v, want two resident pages and the full credit", id, reader, ok)
		}
	}
	if count := l.ResidentCount(); count != workers*2 {
		t.Fatalf("ResidentCount() = %d, want %d", count, workers*2)
	}
	if stats := l.Stats(); stats.Settled != workers || stats.Admits != workers*2 {
		t.Fatalf("Stats() = %+v, want %d settles and %d admissions", stats, workers, workers*2)
	}
}

func TestWideResidencyMeetsBudget(t *testing.T) {
	const readers = 50000
	const residentPages = 100000
	const compareBudget = 12
	limits := impl.ResidencyLimits{
		MaxReaders:    readers,
		MaxResident:   residentPages,
		MinAheadPages: 2,
		MaxAheadPages: 8,
		MaxLeasePages: 4,
		PageBytes:     4096,
	}
	l := impl.NewWindowResidencyLedger(limits)
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for i := 0; i < readers; i++ {
		id := fmt.Sprintf("reader-%06d", i)
		if _, err := l.AttachReader(id, int64(i*4)); err != nil {
			t.Fatalf("AttachReader(%q): %v", id, err)
		}
		for page := 0; page < 2; page++ {
			if _, err := l.AdmitPage(id, int64(i*4+page)); err != nil {
				t.Fatalf("AdmitPage(%q, %d): %v", id, i*4+page, err)
			}
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 96<<20 {
		t.Fatalf("%d readers and %d pages use %d bytes, want at most 96 MiB", readers, residentPages, used)
	}
	if count := l.ResidentCount(); count != residentPages {
		t.Fatalf("ResidentCount() = %d, want %d", count, residentPages)
	}
	const probes = 2000
	latencies := make([]time.Duration, 0, probes)
	for i := 0; i < probes; i++ {
		id := fmt.Sprintf("reader-%06d", (i*7919)%readers)
		start := time.Now()
		plan, err := l.PlanWindow(id, 4)
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("PlanWindow(%q): %v", id, err)
		}
		if plan.Compared <= 0 || plan.Compared > compareBudget {
			t.Fatalf("PlanWindow(%q) compared %d pages, want 1..%d", id, plan.Compared, compareBudget)
		}
		latencies = append(latencies, elapsed)
	}
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	p99 := latencies[len(latencies)*99/100-1]
	if p99 > 150*time.Microsecond {
		t.Fatalf("%d readers p99 plan = %v, want at most 150us", readers, p99)
	}
	if stats := l.Stats(); stats.Readers != readers || stats.Admits != residentPages {
		t.Fatalf("Stats() = %+v, want %d readers and %d admissions", stats, readers, residentPages)
	}
}
