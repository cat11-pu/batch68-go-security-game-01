package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-bandwidth-shaper-quota"
)

func testShaperConfig() impl.Config {
	return impl.Config{
		MaxParents:      3,
		MaxChildren:     3,
		MaxQueue:        40,
		MaxReservations: 4,
		MaxScan:         32,
	}
}

func newShaper(t *testing.T) *impl.BandwidthShaper {
	t.Helper()
	return impl.NewBandwidthShaper(testShaperConfig())
}

func addParent(t *testing.T, shaper *impl.BandwidthShaper, parent string, quota int) impl.ParentView {
	t.Helper()
	before := shaper.Generation()
	view, err := shaper.AddParent(parent, quota)
	if err != nil {
		t.Fatalf("AddParent(%s, %d): %v", parent, quota, err)
	}
	if view.Revision != before+1 || shaper.Generation() != view.Revision {
		t.Fatalf("AddParent(%s) revision = %d, generation = %d, want %d", parent, view.Revision, shaper.Generation(), before+1)
	}
	return view
}

func addChild(t *testing.T, shaper *impl.BandwidthShaper, parent, child string, quota int) impl.ChildView {
	t.Helper()
	before := shaper.Generation()
	view, err := shaper.AddChild(parent, child, quota)
	if err != nil {
		t.Fatalf("AddChild(%s, %s, %d): %v", parent, child, quota, err)
	}
	if view.Revision != before+1 || shaper.Generation() != view.Revision {
		t.Fatalf("AddChild(%s, %s) revision = %d, generation = %d, want %d", parent, child, view.Revision, shaper.Generation(), before+1)
	}
	return view
}

func enqueue(t *testing.T, shaper *impl.BandwidthShaper, parent, child string, size int) impl.EnqueueReceipt {
	t.Helper()
	before := shaper.Generation()
	receipt, err := shaper.Enqueue(parent, child, size)
	if err != nil {
		t.Fatalf("Enqueue(%s, %s, %d): %v", parent, child, size, err)
	}
	wantShaperRevision(t, shaper, before, receipt.Revision)
	checkShaperScan(t, receipt.Scanned, shaper.Config().MaxScan)
	return receipt
}

func dequeue(t *testing.T, shaper *impl.BandwidthShaper, parent, child string) impl.DequeueReceipt {
	t.Helper()
	before := shaper.Generation()
	receipt, err := shaper.Dequeue(parent, child)
	if err != nil {
		t.Fatalf("Dequeue(%s, %s): %v", parent, child, err)
	}
	wantShaperRevision(t, shaper, before, receipt.Revision)
	checkShaperScan(t, receipt.Scanned, shaper.Config().MaxScan)
	return receipt
}

func borrowCapacity(t *testing.T, shaper *impl.BandwidthShaper, parent, child string, amount int) impl.BorrowReceipt {
	t.Helper()
	before := shaper.Generation()
	receipt, err := shaper.Borrow(parent, child, amount)
	if err != nil {
		t.Fatalf("Borrow(%s, %s, %d): %v", parent, child, amount, err)
	}
	wantShaperRevision(t, shaper, before, receipt.Revision)
	return receipt
}

func repayCapacity(t *testing.T, shaper *impl.BandwidthShaper, parent, child string, amount int) impl.RepayReceipt {
	t.Helper()
	before := shaper.Generation()
	receipt, err := shaper.Repay(parent, child, amount)
	if err != nil {
		t.Fatalf("Repay(%s, %s, %d): %v", parent, child, amount, err)
	}
	wantShaperRevision(t, shaper, before, receipt.Revision)
	return receipt
}

func wantShaperRevision(t *testing.T, shaper *impl.BandwidthShaper, before, got uint64) {
	t.Helper()
	if got != before+1 {
		t.Fatalf("receipt revision = %d, want %d", got, before+1)
	}
	if shaper.Generation() != got {
		t.Fatalf("Generation() = %d, want the receipt revision %d", shaper.Generation(), got)
	}
}

func checkShaperScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func wantNoErr(t *testing.T, err error, what string) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
}

func wantErr(t *testing.T, err error, target error, what string) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Fatalf("%s = %v, want %v", what, err, target)
	}
}

func wantStrings(t *testing.T, what string, got, want []string) {
	t.Helper()
	if want == nil {
		if len(got) != 0 {
			t.Fatalf("%s = %v, want none", what, got)
		}
		return
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewShaperReportsEmptyState(t *testing.T) {
	shaper := impl.NewBandwidthShaper(testShaperConfig())
	if got := shaper.Config(); got != testShaperConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testShaperConfig())
	}
	if got := shaper.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := shaper.Parents(); len(got) != 0 {
		t.Fatalf("Parents() = %v, want none", got)
	}
	if view, ok := shaper.Parent("p1"); ok || view.Parent != "" {
		t.Fatalf("Parent(p1) = %+v/%v, want an unknown parent", view, ok)
	}
	if got := shaper.Children("p1"); len(got) != 0 {
		t.Fatalf("Children(p1) = %v, want none", got)
	}
	if view, ok := shaper.Child("p1", "c1"); ok || view.Child != "" {
		t.Fatalf("Child(p1, c1) = %+v/%v, want an unknown child", view, ok)
	}
	if view, ok := shaper.Peek("p1", "c1"); ok || view.Message != "" {
		t.Fatalf("Peek(p1, c1) = %+v/%v, want no message", view, ok)
	}
	if got := shaper.Messages("p1", "c1"); len(got) != 0 {
		t.Fatalf("Messages(p1, c1) = %v, want none", got)
	}
	if got := shaper.QueueDepth("p1", "c1"); got != 0 {
		t.Fatalf("QueueDepth(p1, c1) = %d, want 0", got)
	}
	if got := shaper.ParentBacklog("p1"); got != 0 {
		t.Fatalf("ParentBacklog(p1) = %d, want 0", got)
	}
	if got := shaper.Borrowed("p1", "c1"); got != 0 {
		t.Fatalf("Borrowed(p1, c1) = %d, want 0", got)
	}
	if got := shaper.OverQuota(); len(got) != 0 {
		t.Fatalf("OverQuota() = %v, want none", got)
	}
	if got := shaper.ReservationCount(); got != 0 {
		t.Fatalf("ReservationCount() = %d, want 0", got)
	}
	if got := shaper.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := shaper.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := shaper.LastEnqueue(); got != (impl.EnqueueReceipt{}) {
		t.Fatalf("LastEnqueue() = %+v, want zero", got)
	}
	if got := shaper.LastDequeue(); got != (impl.DequeueReceipt{}) {
		t.Fatalf("LastDequeue() = %+v, want zero", got)
	}
	if got := shaper.LastBorrow(); got != (impl.BorrowReceipt{}) {
		t.Fatalf("LastBorrow() = %+v, want zero", got)
	}
	if got := shaper.LastRepay(); got != (impl.RepayReceipt{}) {
		t.Fatalf("LastRepay() = %+v, want zero", got)
	}
	if err := shaper.Validate(); err != nil {
		t.Fatalf("Validate() on an empty shaper: %v", err)
	}
}

func TestConfigureBoundsAndRejectZero(t *testing.T) {
	shaper := newShaper(t)
	addParent(t, shaper, "p1", 100)
	addChild(t, shaper, "p1", "c1", 40)
	base := testShaperConfig()
	for _, bad := range []impl.Config{
		{MaxParents: 0, MaxChildren: 3, MaxQueue: 40, MaxReservations: 4, MaxScan: 32},
		{MaxParents: 3, MaxChildren: 0, MaxQueue: 40, MaxReservations: 4, MaxScan: 32},
		{MaxParents: 3, MaxChildren: 3, MaxQueue: -1, MaxReservations: 4, MaxScan: 32},
		{MaxParents: 3, MaxChildren: 3, MaxQueue: 40, MaxReservations: 0, MaxScan: 32},
		{MaxParents: 3, MaxChildren: 3, MaxQueue: 40, MaxReservations: 4, MaxScan: 0},
	} {
		wantErr(t, shaper.Configure(bad), impl.ErrConfig, "Configure with a zero bound")
	}
	if got := shaper.Config(); got != base {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, base)
	}
	wide := impl.Config{MaxParents: 4, MaxChildren: 3, MaxQueue: 60, MaxReservations: 6, MaxScan: 40}
	before := shaper.Generation()
	wantNoErr(t, shaper.Configure(wide), "Configure(wide)")
	if shaper.Generation() != before+1 {
		t.Fatalf("Generation() after an accepted configure = %d, want %d", shaper.Generation(), before+1)
	}
	if got := shaper.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	addParent(t, shaper, "p2", 60)
	addChild(t, shaper, "p2", "c2", 20)
	if got := shaper.Stats().Parents; got != 2 {
		t.Fatalf("Stats().Parents = %d, want 2", got)
	}
	if err := shaper.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterParentsAndChildren(t *testing.T) {
	shaper := newShaper(t)
	first := addParent(t, shaper, "p2", 60)
	if first != (impl.ParentView{Parent: "p2", Quota: 60, Revision: 1}) {
		t.Fatalf("AddParent(p2) = %+v, want a new parent at revision 1", first)
	}
	addParent(t, shaper, "p1", 100)
	wantStrings(t, "Parents()", shaper.Parents(), []string{"p1", "p2"})
	if view, ok := shaper.Parent("p1"); !ok || view != (impl.ParentView{Parent: "p1", Quota: 100, Revision: 2}) {
		t.Fatalf("Parent(p1) = %+v/%v, want the declared parent", view, ok)
	}
	if _, err := shaper.AddParent("p1", 100); !errors.Is(err, impl.ErrDuplicateParent) {
		t.Fatalf("repeated AddParent = %v, want ErrDuplicateParent", err)
	}
	addChild(t, shaper, "p1", "c2", 30)
	addChild(t, shaper, "p1", "c1", 40)
	wantStrings(t, "Children(p1)", shaper.Children("p1"), []string{"c1", "c2"})
	if view, ok := shaper.Child("p1", "c1"); !ok || view != (impl.ChildView{
		Parent: "p1", Child: "c1", Quota: 40, Revision: 4,
	}) {
		t.Fatalf("Child(p1, c1) = %+v/%v, want the declared child", view, ok)
	}
	if _, err := shaper.AddChild("p1", "c1", 40); !errors.Is(err, impl.ErrDuplicateChild) {
		t.Fatalf("repeated AddChild = %v, want ErrDuplicateChild", err)
	}
	if _, err := shaper.AddChild("ghost", "c1", 10); !errors.Is(err, impl.ErrUnknownParent) {
		t.Fatalf("AddChild under an unknown parent = %v, want ErrUnknownParent", err)
	}
	summary := shaper.Summary()
	if summary.Parents != 2 || summary.Children != 2 || summary.Queued != 0 || summary.Revision != 4 {
		t.Fatalf("Summary() = %+v, want two parents and two children", summary)
	}
	if err := shaper.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEnqueueDequeueShapesBacklog(t *testing.T) {
	shaper := newShaper(t)
	addParent(t, shaper, "p1", 100)
	addChild(t, shaper, "p1", "c1", 40)
	first := enqueue(t, shaper, "p1", "c1", 2)
	if first.Parent != "p1" || first.Child != "c1" || first.Message != "msg-1" || first.Size != 2 ||
		first.Backlog != 2 || first.Over != 0 || first.Revision != 3 {
		t.Fatalf("Enqueue(p1, c1, 2) = %+v, want the first message at revision 3", first)
	}
	enqueue(t, shaper, "p1", "c1", 3)
	third := enqueue(t, shaper, "p1", "c1", 4)
	if third.Backlog != 9 || third.Message != "msg-3" || third.Revision != 5 {
		t.Fatalf("Enqueue(p1, c1, 4) = %+v, want backlog 9 at revision 5", third)
	}
	wantMessages := []impl.MessageView{
		{Parent: "p1", Child: "c1", Message: "msg-1", Size: 2, Seq: 1},
		{Parent: "p1", Child: "c1", Message: "msg-2", Size: 3, Seq: 2},
		{Parent: "p1", Child: "c1", Message: "msg-3", Size: 4, Seq: 3},
	}
	if got := shaper.Messages("p1", "c1"); !slices.Equal(got, wantMessages) {
		t.Fatalf("Messages(p1, c1) = %+v, want %+v", got, wantMessages)
	}
	if view, ok := shaper.Peek("p1", "c1"); !ok || view != wantMessages[0] {
		t.Fatalf("Peek(p1, c1) = %+v/%v, want the oldest message", view, ok)
	}
	out := dequeue(t, shaper, "p1", "c1")
	if out.Message != "msg-1" || out.Size != 2 || out.Backlog != 7 || out.Revision != 6 {
		t.Fatalf("Dequeue(p1, c1) = %+v, want the oldest message leaving backlog 7", out)
	}
	if got := shaper.LastDequeue(); got != out {
		t.Fatalf("LastDequeue() = %+v, want %+v", got, out)
	}
	dequeue(t, shaper, "p1", "c1")
	dequeue(t, shaper, "p1", "c1")
	if _, err := shaper.Dequeue("p1", "c1"); !errors.Is(err, impl.ErrEmptyQueue) {
		t.Fatalf("Dequeue on an empty queue = %v, want ErrEmptyQueue", err)
	}
	if view, ok := shaper.Peek("p1", "c1"); ok || view.Message != "" {
		t.Fatalf("Peek on an empty queue = %+v/%v, want no message", view, ok)
	}
	stats := shaper.Stats()
	if stats.Enqueued != 3 || stats.Dequeued != 3 || stats.Queued != 0 || stats.Revision != 8 {
		t.Fatalf("Stats() = %+v, want three admissions and three dequeues", stats)
	}
	if got := shaper.ParentBacklog("p1"); got != 0 {
		t.Fatalf("ParentBacklog(p1) = %d, want 0", got)
	}
	if err := shaper.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParentAndChildQuotasBoundAdmission(t *testing.T) {
	shaper := newShaper(t)
	addParent(t, shaper, "p1", 10)
	addChild(t, shaper, "p1", "c1", 6)
	addChild(t, shaper, "p1", "c2", 5)
	enqueue(t, shaper, "p1", "c1", 4)
	enqueue(t, shaper, "p1", "c2", 5)
	if _, err := shaper.Enqueue("p1", "c1", 3); !errors.Is(err, impl.ErrChildQuota) {
		t.Fatalf("Enqueue above the child quota = %v, want ErrChildQuota", err)
	}
	if _, err := shaper.Enqueue("p1", "c2", 1); !errors.Is(err, impl.ErrChildQuota) {
		t.Fatalf("Enqueue above the child quota = %v, want ErrChildQuota", err)
	}
	if _, err := shaper.Enqueue("p1", "c1", 2); !errors.Is(err, impl.ErrParentQuota) {
		t.Fatalf("Enqueue above the parent quota = %v, want ErrParentQuota", err)
	}
	last := enqueue(t, shaper, "p1", "c1", 1)
	if last.Backlog != 5 || last.Revision != 6 {
		t.Fatalf("Enqueue(p1, c1, 1) = %+v, want backlog 5 at revision 6", last)
	}
	if got := shaper.ParentBacklog("p1"); got != 10 {
		t.Fatalf("ParentBacklog(p1) = %d, want 10", got)
	}
	if got := shaper.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if got := shaper.Summary(); got != (impl.Summary{Parents: 1, Children: 2, Queued: 10, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want ten queued messages", got)
	}
	if err := shaper.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBorrowRaisesCeilingAndRepayWaitsForDrain(t *testing.T) {
	shaper := newShaper(t)
	addParent(t, shaper, "p1", 100)
	addChild(t, shaper, "p1", "c1", 20)
	borrowed := borrowCapacity(t, shaper, "p1", "c1", 10)
	if borrowed != (impl.BorrowReceipt{Parent: "p1", Child: "c1", Amount: 10, Borrowed: 10, Limit: 30, Revision: 3}) {
		t.Fatalf("Borrow(p1, c1, 10) = %+v, want a limit of 30 at revision 3", borrowed)
	}
	for i := 0; i < 30; i++ {
		enqueue(t, shaper, "p1", "c1", 1)
	}
	if got := shaper.QueueDepth("p1", "c1"); got != 30 {
		t.Fatalf("QueueDepth(p1, c1) = %d, want 30", got)
	}
	if _, err := shaper.Enqueue("p1", "c1", 1); !errors.Is(err, impl.ErrChildQuota) {
		t.Fatalf("Enqueue above the borrowed limit = %v, want ErrChildQuota", err)
	}
	if _, err := shaper.Repay("p1", "c1", 5); !errors.Is(err, impl.ErrBorrowInUse) {
		t.Fatalf("Repay while the backlog sits above the reduced limit = %v, want ErrBorrowInUse", err)
	}
	dequeue(t, shaper, "p1", "c1")
	dequeue(t, shaper, "p1", "c1")
	dequeue(t, shaper, "p1", "c1")
	dequeue(t, shaper, "p1", "c1")
	dequeue(t, shaper, "p1", "c1")
	repaid := repayCapacity(t, shaper, "p1", "c1", 5)
	if repaid.Borrowed != 5 || repaid.Limit != 25 {
		t.Fatalf("Repay(p1, c1, 5) = %+v, want five outstanding and a limit of 25", repaid)
	}
	if got := shaper.Borrowed("p1", "c1"); got != 5 {
		t.Fatalf("Borrowed(p1, c1) = %d, want 5", got)
	}
	for i := 0; i < 5; i++ {
		dequeue(t, shaper, "p1", "c1")
	}
	repayCapacity(t, shaper, "p1", "c1", 5)
	if got := shaper.Borrowed("p1", "c1"); got != 0 {
		t.Fatalf("Borrowed(p1, c1) = %d, want 0", got)
	}
	if _, err := shaper.Repay("p1", "c1", 1); !errors.Is(err, impl.ErrBorrowLimit) {
		t.Fatalf("Repay beyond the loan = %v, want ErrBorrowLimit", err)
	}
	stats := shaper.Stats()
	if stats.Borrowed != 1 || stats.Repaid != 2 || stats.Enqueued != 30 || stats.Dequeued != 10 {
		t.Fatalf("Stats() = %+v, want one borrow, two repayments and thirty admissions", stats)
	}
	if err := shaper.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReserveCommitAndAbortTwoPhase(t *testing.T) {
	shaper := newShaper(t)
	addParent(t, shaper, "p1", 100)
	addChild(t, shaper, "p1", "c1", 40)
	base := shaper.Generation()
	plan, err := shaper.Reserve("p1", "c1", 5, base)
	if err != nil {
		t.Fatalf("Reserve: %v", err)
	}
	if plan.ID != 1 || plan.Size != 5 || plan.Generation != base {
		t.Fatalf("Reserve = %+v, want the first plan at the current generation", plan)
	}
	if got := shaper.Generation(); got != base {
		t.Fatalf("Generation() after Reserve = %d, want %d", got, base)
	}
	if got := shaper.ReservationCount(); got != 1 {
		t.Fatalf("ReservationCount() = %d, want 1", got)
	}
	receipt, err := shaper.Commit(plan.ID, base)
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if receipt.Message != "msg-1" || receipt.Size != 5 || receipt.Backlog != 5 || receipt.Revision != base+1 {
		t.Fatalf("Commit = %+v, want the five-unit message at revision %d", receipt, base+1)
	}
	if got := shaper.ReservationCount(); got != 0 {
		t.Fatalf("ReservationCount() after commit = %d, want 0", got)
	}
	again, err := shaper.Reserve("p1", "c1", 2, base+1)
	if err != nil {
		t.Fatalf("second Reserve: %v", err)
	}
	if again.ID != 2 {
		t.Fatalf("second Reserve ID = %d, want 2", again.ID)
	}
	wantNoErr(t, shaper.Abort(again.ID), "Abort")
	if got := shaper.ReservationCount(); got != 0 {
		t.Fatalf("ReservationCount() after abort = %d, want 0", got)
	}
	if got := shaper.Generation(); got != base+1 {
		t.Fatalf("Generation() after abort = %d, want %d", got, base+1)
	}
	if _, err := shaper.Commit(1, base+1); !errors.Is(err, impl.ErrNoReservation) {
		t.Fatalf("Commit of a consumed reservation = %v, want ErrNoReservation", err)
	}
	if err := shaper.Abort(9); !errors.Is(err, impl.ErrNoReservation) {
		t.Fatalf("Abort of an unknown reservation = %v, want ErrNoReservation", err)
	}
	if _, err := shaper.Reserve("p1", "c1", 1, base); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("Reserve at a stale generation = %v, want ErrStaleGeneration", err)
	}
	stats := shaper.Stats()
	if stats.Enqueued != 1 || stats.Queued != 5 || stats.Reservations != 0 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want one admitted message and three rejections", stats)
	}
	if err := shaper.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedQueueWrites(t *testing.T) {
	shaper := newShaper(t)
	if _, err := shaper.AddParent("", 10); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddParent with an empty name = %v, want ErrArgument", err)
	}
	if _, err := shaper.AddParent("p1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddParent with a zero quota = %v, want ErrArgument", err)
	}
	addParent(t, shaper, "p1", 10)
	if _, err := shaper.AddParent("p1", 10); !errors.Is(err, impl.ErrDuplicateParent) {
		t.Fatalf("repeated AddParent = %v, want ErrDuplicateParent", err)
	}
	if _, err := shaper.AddChild("", "c1", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddChild with an empty parent = %v, want ErrArgument", err)
	}
	if _, err := shaper.AddChild("p1", "", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddChild with an empty child = %v, want ErrArgument", err)
	}
	if _, err := shaper.AddChild("p1", "c1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddChild with a zero quota = %v, want ErrArgument", err)
	}
	if _, err := shaper.AddChild("ghost", "c1", 1); !errors.Is(err, impl.ErrUnknownParent) {
		t.Fatalf("AddChild under an unknown parent = %v, want ErrUnknownParent", err)
	}
	addChild(t, shaper, "p1", "c1", 5)
	if _, err := shaper.Enqueue("", "c1", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Enqueue with an empty parent = %v, want ErrArgument", err)
	}
	if _, err := shaper.Enqueue("p1", "", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Enqueue with an empty child = %v, want ErrArgument", err)
	}
	if _, err := shaper.Enqueue("p1", "c1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Enqueue with a zero size = %v, want ErrArgument", err)
	}
	if _, err := shaper.Enqueue("p1", "ghost", 1); !errors.Is(err, impl.ErrUnknownChild) {
		t.Fatalf("Enqueue for an unknown child = %v, want ErrUnknownChild", err)
	}
	if _, err := shaper.Dequeue("p1", "c1"); !errors.Is(err, impl.ErrEmptyQueue) {
		t.Fatalf("Dequeue on an empty queue = %v, want ErrEmptyQueue", err)
	}
	if _, err := shaper.Reserve("p1", "c1", 1, shaper.Generation()+1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("Reserve at a generation that is not current = %v, want ErrStaleGeneration", err)
	}
	if _, err := shaper.Commit(99, shaper.Generation()); !errors.Is(err, impl.ErrNoReservation) {
		t.Fatalf("Commit of an unknown reservation = %v, want ErrNoReservation", err)
	}
	if err := shaper.Abort(99); !errors.Is(err, impl.ErrNoReservation) {
		t.Fatalf("Abort of an unknown reservation = %v, want ErrNoReservation", err)
	}
	if got := shaper.Stats().Rejected; got != 15 {
		t.Fatalf("Stats().Rejected = %d, want 15", got)
	}
	if got := shaper.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want the two accepted declarations to leave it at 2", got)
	}
	if got := shaper.Summary(); got != (impl.Summary{Parents: 1, Children: 1, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want one empty parent and child", got)
	}
	if err := shaper.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestQueueMessageBudgetAndEmptyQueue(t *testing.T) {
	cfg := impl.Config{MaxParents: 2, MaxChildren: 2, MaxQueue: 3, MaxReservations: 2, MaxScan: 16}
	shaper := impl.NewBandwidthShaper(cfg)
	addParent(t, shaper, "p1", 100)
	addChild(t, shaper, "p1", "c1", 10)
	for i := 0; i < 3; i++ {
		enqueue(t, shaper, "p1", "c1", 1)
	}
	if _, err := shaper.Enqueue("p1", "c1", 1); !errors.Is(err, impl.ErrQueueFull) {
		t.Fatalf("Enqueue past the message budget = %v, want ErrQueueFull", err)
	}
	if got := shaper.QueueDepth("p1", "c1"); got != 3 {
		t.Fatalf("QueueDepth(p1, c1) = %d, want 3", got)
	}
	dequeue(t, shaper, "p1", "c1")
	enqueue(t, shaper, "p1", "c1", 1)
	if _, err := shaper.Enqueue("p1", "ghost", 1); !errors.Is(err, impl.ErrUnknownChild) {
		t.Fatalf("Enqueue for an unknown child = %v, want ErrUnknownChild", err)
	}
	if got := shaper.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if got := shaper.Stats().Enqueued; got != 4 {
		t.Fatalf("Stats().Enqueued = %d, want 4", got)
	}
	if err := shaper.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestQuotaShrinkKeepsQueuedBacklog(t *testing.T) {
	shaper := newShaper(t)
	addParent(t, shaper, "p1", 100)
	addChild(t, shaper, "p1", "c1", 40)
	for i := 0; i < 30; i++ {
		enqueue(t, shaper, "p1", "c1", 1)
	}
	before := shaper.Generation()
	view, err := shaper.SetQuota("p1", "c1", 20)
	if err != nil {
		t.Fatalf("SetQuota: %v", err)
	}
	wantShaperRevision(t, shaper, before, view.Revision)
	if view != (impl.ChildView{
		Parent: "p1", Child: "c1", Quota: 20, Backlog: 30, Over: 10, Admitted: 30, Revision: before + 1,
	}) {
		t.Fatalf("SetQuota = %+v, want a quota of 20 over a backlog of 30", view)
	}
	wantStrings(t, "OverQuota()", shaper.OverQuota(), []string{"p1/c1"})
	if _, err := shaper.Enqueue("p1", "c1", 1); !errors.Is(err, impl.ErrChildQuota) {
		t.Fatalf("Enqueue above the shrunken quota = %v, want ErrChildQuota", err)
	}
	if got := shaper.Summary(); got != (impl.Summary{Parents: 1, Children: 1, Queued: 30, Over: 1, Revision: before + 1}) {
		t.Fatalf("Summary() = %+v, want the whole backlog kept", got)
	}
	tight := testShaperConfig()
	tight.MaxQueue = 25
	before = shaper.Generation()
	wantNoErr(t, shaper.Configure(tight), "Configure with a message budget below the backlog")
	if shaper.Generation() != before+1 {
		t.Fatalf("Generation() = %d, want %d", shaper.Generation(), before+1)
	}
	if got := shaper.Config().MaxQueue; got != 25 {
		t.Fatalf("Config().MaxQueue = %d, want 25", got)
	}
	if got := shaper.QueueDepth("p1", "c1"); got != 30 {
		t.Fatalf("QueueDepth(p1, c1) = %d, want the backlog kept", got)
	}
	if err := shaper.Validate(); err != nil {
		t.Fatalf("Validate() with a backlog above the quota: %v", err)
	}
}

func TestParentChildAndReservationBudgets(t *testing.T) {
	cfg := impl.Config{MaxParents: 1, MaxChildren: 1, MaxQueue: 3, MaxReservations: 1, MaxScan: 32}
	shaper := impl.NewBandwidthShaper(cfg)
	addParent(t, shaper, "p1", 100)
	if _, err := shaper.AddParent("p2", 100); !errors.Is(err, impl.ErrParentLimit) {
		t.Fatalf("AddParent past the parent budget = %v, want ErrParentLimit", err)
	}
	addChild(t, shaper, "p1", "c1", 50)
	if _, err := shaper.AddChild("p1", "c2", 50); !errors.Is(err, impl.ErrChildLimit) {
		t.Fatalf("AddChild past the child budget = %v, want ErrChildLimit", err)
	}
	enqueue(t, shaper, "p1", "c1", 1)
	enqueue(t, shaper, "p1", "c1", 1)
	enqueue(t, shaper, "p1", "c1", 1)
	if _, err := shaper.Enqueue("p1", "c1", 1); !errors.Is(err, impl.ErrQueueFull) {
		t.Fatalf("Enqueue past the message budget = %v, want ErrQueueFull", err)
	}
	dequeue(t, shaper, "p1", "c1")
	plan, err := shaper.Reserve("p1", "c1", 1, shaper.Generation())
	if err != nil {
		t.Fatalf("Reserve: %v", err)
	}
	if _, err := shaper.Reserve("p1", "c1", 1, shaper.Generation()); !errors.Is(err, impl.ErrReservationLimit) {
		t.Fatalf("Reserve past the reservation budget = %v, want ErrReservationLimit", err)
	}
	wantNoErr(t, shaper.Abort(plan.ID), "Abort")
	if got := shaper.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if got := shaper.ReservationCount(); got != 0 {
		t.Fatalf("ReservationCount() = %d, want 0", got)
	}
	if err := shaper.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectedWritesLeaveShapeUntouched(t *testing.T) {
	shaper := newShaper(t)
	addParent(t, shaper, "p1", 100)
	addChild(t, shaper, "p1", "c1", 40)
	enqueue(t, shaper, "p1", "c1", 2)
	beforeSummary := shaper.Summary()
	beforeGeneration := shaper.Generation()
	beforeDepth := shaper.QueueDepth("p1", "c1")
	if _, err := shaper.Enqueue("p1", "ghost", 1); err == nil {
		t.Fatalf("Enqueue for an unknown child was accepted")
	}
	if _, err := shaper.Enqueue("p1", "c1", 0); err == nil {
		t.Fatalf("Enqueue with a zero size was accepted")
	}
	if _, err := shaper.AddParent("p1", 100); err == nil {
		t.Fatalf("repeated AddParent was accepted")
	}
	if _, err := shaper.SetQuota("p1", "c1", 0); err == nil {
		t.Fatalf("SetQuota with a zero quota was accepted")
	}
	if _, err := shaper.Commit(1, shaper.Generation()); err == nil {
		t.Fatalf("Commit of an unknown reservation was accepted")
	}
	if _, err := shaper.Dequeue("p1", "ghost"); err == nil {
		t.Fatalf("Dequeue for an unknown child was accepted")
	}
	if got := shaper.Summary(); got != beforeSummary {
		t.Fatalf("Summary() after rejected writes = %+v, want %+v", got, beforeSummary)
	}
	if got := shaper.Generation(); got != beforeGeneration {
		t.Fatalf("Generation() after rejected writes = %d, want %d", got, beforeGeneration)
	}
	if got := shaper.QueueDepth("p1", "c1"); got != beforeDepth {
		t.Fatalf("QueueDepth(p1, c1) after rejected writes = %d, want %d", got, beforeDepth)
	}
	if got := shaper.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if err := shaper.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsQueuesAndLoans(t *testing.T) {
	source := newShaper(t)
	addParent(t, source, "p1", 100)
	addChild(t, source, "p1", "c1", 40)
	addChild(t, source, "p1", "c2", 30)
	enqueue(t, source, "p1", "c1", 2)
	enqueue(t, source, "p1", "c1", 3)
	borrowCapacity(t, source, "p1", "c1", 5)
	enqueue(t, source, "p1", "c2", 4)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewBandwidthShaper(impl.Config{
		MaxParents: 9, MaxChildren: 9, MaxQueue: 90, MaxReservations: 9, MaxScan: 90,
	})
	wantNoErr(t, fresh.Restore(data), "Restore")
	if got := fresh.Config(); got != testShaperConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testShaperConfig())
	}
	if got := fresh.Generation(); got != 7 {
		t.Fatalf("Generation() after restore = %d, want 7", got)
	}
	wantStrings(t, "Parents() after restore", fresh.Parents(), []string{"p1"})
	wantStrings(t, "Children(p1) after restore", fresh.Children("p1"), []string{"c1", "c2"})
	if view, ok := fresh.Child("p1", "c1"); !ok || view != (impl.ChildView{
		Parent: "p1", Child: "c1", Quota: 40, Backlog: 5, Borrowed: 5, Admitted: 2, Revision: 6,
	}) {
		t.Fatalf("Child(p1, c1) after restore = %+v/%v, want the borrowed backlog", view, ok)
	}
	if view, ok := fresh.Child("p1", "c2"); !ok || view.Backlog != 4 || view.Admitted != 1 {
		t.Fatalf("Child(p1, c2) after restore = %+v/%v, want one four-unit message", view, ok)
	}
	if got := fresh.ParentBacklog("p1"); got != 9 {
		t.Fatalf("ParentBacklog(p1) after restore = %d, want 9", got)
	}
	if got := fresh.Borrowed("p1", "c1"); got != 5 {
		t.Fatalf("Borrowed(p1, c1) after restore = %d, want 5", got)
	}
	wantMessages := []impl.MessageView{
		{Parent: "p1", Child: "c1", Message: "msg-1", Size: 2, Seq: 1},
		{Parent: "p1", Child: "c1", Message: "msg-2", Size: 3, Seq: 2},
	}
	if got := fresh.Messages("p1", "c1"); !slices.Equal(got, wantMessages) {
		t.Fatalf("Messages(p1, c1) after restore = %+v, want %+v", got, wantMessages)
	}
	if got := fresh.Summary(); got != (impl.Summary{Parents: 1, Children: 2, Queued: 9, Borrowed: 5, Revision: 7}) {
		t.Fatalf("Summary() after restore = %+v, want nine queued units", got)
	}
	stats := fresh.Stats()
	if stats.Enqueued != 3 || stats.Borrowed != 1 || stats.Restores != 1 || stats.Queued != 9 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	added := enqueue(t, fresh, "p1", "c1", 1)
	if added.Backlog != 6 || added.Revision != 8 {
		t.Fatalf("Enqueue after restore = %+v, want backlog 6 at revision 8", added)
	}
	out := dequeue(t, fresh, "p1", "c1")
	if out.Message != "msg-1" || out.Backlog != 4 {
		t.Fatalf("Dequeue after restore = %+v, want the oldest message leaving backlog 4", out)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsBadPayloadAtomically(t *testing.T) {
	source := newShaper(t)
	addParent(t, source, "p1", 100)
	addChild(t, source, "p1", "c1", 40)
	enqueue(t, source, "p1", "c1", 2)
	enqueue(t, source, "p1", "c1", 3)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newShaper(t)
	wantNoErr(t, fresh.Restore(data), "Restore")
	beforeSummary := fresh.Summary()
	beforeGeneration := fresh.Generation()
	beforeDepth := fresh.QueueDepth("p1", "c1")
	beforeMessages := fresh.Messages("p1", "c1")
	for _, payload := range [][]byte{nil, []byte("not-a-shaper-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore of a %d byte payload = %v, want ErrSnapshot", len(payload), err)
		}
		if got := fresh.Summary(); got != beforeSummary {
			t.Fatalf("Summary() after a rejected payload = %+v, want %+v", got, beforeSummary)
		}
		if got := fresh.Generation(); got != beforeGeneration {
			t.Fatalf("Generation() after a rejected payload = %d, want %d", got, beforeGeneration)
		}
		if got := fresh.QueueDepth("p1", "c1"); got != beforeDepth {
			t.Fatalf("QueueDepth(p1, c1) after a rejected payload = %d, want %d", got, beforeDepth)
		}
		if got := fresh.Messages("p1", "c1"); !slices.Equal(got, beforeMessages) {
			t.Fatalf("Messages(p1, c1) after a rejected payload = %+v, want %+v", got, beforeMessages)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelAdmissionsOnDistinctChildren(t *testing.T) {
	shaper := newShaper(t)
	addParent(t, shaper, "p1", 100)
	addParent(t, shaper, "p2", 100)
	children := []struct {
		parent string
		child  string
	}{
		{"p1", "a1"},
		{"p1", "a2"},
		{"p1", "a3"},
		{"p2", "b1"},
		{"p2", "b2"},
		{"p2", "b3"},
	}
	for _, item := range children {
		addChild(t, shaper, item.parent, item.child, 10)
	}
	var wg sync.WaitGroup
	receipts := make(chan impl.EnqueueReceipt, len(children))
	failures := make(chan error, len(children))
	for _, item := range children {
		wg.Add(1)
		go func(parent, child string) {
			defer wg.Done()
			receipt, err := shaper.Enqueue(parent, child, 1)
			if err != nil {
				failures <- err
				return
			}
			receipts <- receipt
		}(item.parent, item.child)
	}
	wg.Wait()
	close(failures)
	close(receipts)
	for err := range failures {
		t.Fatalf("Enqueue: %v", err)
	}
	seen := make(map[string]struct{}, len(children))
	for receipt := range receipts {
		if _, ok := seen[receipt.Message]; ok {
			t.Fatalf("message %s was admitted twice", receipt.Message)
		}
		seen[receipt.Message] = struct{}{}
	}
	if len(seen) != len(children) {
		t.Fatalf("admitted %d distinct messages, want %d", len(seen), len(children))
	}
	for _, item := range children {
		if got := shaper.QueueDepth(item.parent, item.child); got != 1 {
			t.Fatalf("QueueDepth(%s, %s) = %d, want 1", item.parent, item.child, got)
		}
	}
	stats := shaper.Stats()
	if stats.Enqueued != 6 || stats.Queued != 6 || stats.Rejected != 0 || stats.Revision != 14 {
		t.Fatalf("Stats() = %+v, want six admissions at revision 14", stats)
	}
	if got := shaper.ParentBacklog("p1"); got != 3 {
		t.Fatalf("ParentBacklog(p1) = %d, want 3", got)
	}
	if got := shaper.ParentBacklog("p2"); got != 3 {
		t.Fatalf("ParentBacklog(p2) = %d, want 3", got)
	}
	if got := shaper.Summary(); got != (impl.Summary{Parents: 2, Children: 6, Queued: 6, Revision: 14}) {
		t.Fatalf("Summary() = %+v, want six queued units", got)
	}
	if err := shaper.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
