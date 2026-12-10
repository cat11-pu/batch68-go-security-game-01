package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-path-rebuild-scheduler"
)

func testSchedulerConfig() impl.Config {
	return impl.Config{
		MaxRequests: 6,
		MaxGoals:    4,
		MaxBatch:    6,
		MaxScan:     32,
	}
}

func newScheduler(t *testing.T) *impl.PathRebuildScheduler {
	t.Helper()
	return impl.NewPathRebuildScheduler(testSchedulerConfig())
}

func registerGoal(t *testing.T, scheduler *impl.PathRebuildScheduler, goal string, segments int32) impl.GoalView {
	t.Helper()
	view, err := scheduler.RegisterGoal(goal, segments)
	if err != nil {
		t.Fatalf("RegisterGoal(%s, %d): %v", goal, segments, err)
	}
	return view
}

func submitRequest(t *testing.T, scheduler *impl.PathRebuildScheduler, request, goal string, priority int32) impl.RequestView {
	t.Helper()
	view, err := scheduler.Submit(request, goal, priority)
	if err != nil {
		t.Fatalf("Submit(%s, %s, %d): %v", request, goal, priority, err)
	}
	return view
}

func cancelRequest(t *testing.T, scheduler *impl.PathRebuildScheduler, request string) impl.CancelReport {
	t.Helper()
	report, err := scheduler.Cancel(request)
	if err != nil {
		t.Fatalf("Cancel(%s): %v", request, err)
	}
	return report
}

func beginBatch(t *testing.T, scheduler *impl.PathRebuildScheduler, limit int) impl.BatchView {
	t.Helper()
	view, err := scheduler.BeginBatch(limit)
	if err != nil {
		t.Fatalf("BeginBatch(%d): %v", limit, err)
	}
	return view
}

func recordResult(t *testing.T, scheduler *impl.PathRebuildScheduler, request, path string, cost int32) impl.ResultReceipt {
	t.Helper()
	receipt, err := scheduler.RecordResult(request, path, cost)
	if err != nil {
		t.Fatalf("RecordResult(%s, %s, %d): %v", request, path, cost, err)
	}
	checkScanned(t, receipt.Scanned, scheduler.Config().MaxScan)
	return receipt
}

func commitBatch(t *testing.T, scheduler *impl.PathRebuildScheduler) impl.BatchReport {
	t.Helper()
	report, err := scheduler.CommitBatch()
	if err != nil {
		t.Fatalf("CommitBatch: %v", err)
	}
	checkScanned(t, report.Scanned, scheduler.Config().MaxScan)
	return report
}

func abortBatch(t *testing.T, scheduler *impl.PathRebuildScheduler) impl.BatchReport {
	t.Helper()
	report, err := scheduler.AbortBatch()
	if err != nil {
		t.Fatalf("AbortBatch: %v", err)
	}
	checkScanned(t, report.Scanned, scheduler.Config().MaxScan)
	return report
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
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

func queuedRequests(view []impl.RequestView) []string {
	ids := make([]string, 0, len(view))
	for _, item := range view {
		ids = append(ids, item.Request)
	}
	return ids
}

func TestNewSchedulerReportsEmptyState(t *testing.T) {
	scheduler := impl.NewPathRebuildScheduler(testSchedulerConfig())
	if got := scheduler.Config(); got != testSchedulerConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testSchedulerConfig())
	}
	if got := scheduler.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := scheduler.Goals(); len(got) != 0 {
		t.Fatalf("Goals() = %v, want none", got)
	}
	if got := scheduler.GoalCount(); got != 0 {
		t.Fatalf("GoalCount() = %d, want 0", got)
	}
	if view, ok := scheduler.Goal("goal-a"); ok || view.Goal != "" {
		t.Fatalf("Goal(goal-a) = %+v/%v, want an unknown goal", view, ok)
	}
	if got := scheduler.Requests(); len(got) != 0 {
		t.Fatalf("Requests() = %v, want none", got)
	}
	if got := scheduler.Queued(); len(got) != 0 {
		t.Fatalf("Queued() = %v, want none", got)
	}
	if got := scheduler.QueuedCount(); got != 0 {
		t.Fatalf("QueuedCount() = %d, want 0", got)
	}
	if view, ok := scheduler.Request("u-1"); ok || view.Request != "" {
		t.Fatalf("Request(u-1) = %+v/%v, want an unknown request", view, ok)
	}
	if view, ok := scheduler.OpenBatch(); ok || view.Batch != 0 {
		t.Fatalf("OpenBatch() = %+v/%v, want no open batch", view, ok)
	}
	if got := scheduler.Batches(); len(got) != 0 {
		t.Fatalf("Batches() = %v, want none", got)
	}
	if got := scheduler.BatchCount(); got != 0 {
		t.Fatalf("BatchCount() = %d, want 0", got)
	}
	if _, ok := scheduler.PathOf("u-1"); ok {
		t.Fatalf("PathOf(u-1) reported a path on an empty scheduler")
	}
	if got := scheduler.Published(); len(got) != 0 {
		t.Fatalf("Published() = %v, want none", got)
	}
	if got := scheduler.PublishedCount(); got != 0 {
		t.Fatalf("PublishedCount() = %d, want 0", got)
	}
	if got := scheduler.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := scheduler.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := scheduler.LastCancel(); got != (impl.CancelReport{}) {
		t.Fatalf("LastCancel() = %+v, want zero", got)
	}
	if got := scheduler.LastBatch(); got != (impl.BatchReport{}) {
		t.Fatalf("LastBatch() = %+v, want zero", got)
	}
	if err := scheduler.Validate(); err != nil {
		t.Fatalf("Validate() on an empty scheduler: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	scheduler := newScheduler(t)
	registerGoal(t, scheduler, "goal-a", 8)
	submitRequest(t, scheduler, "u-1", "goal-a", 1)
	submitRequest(t, scheduler, "u-2", "goal-a", 2)
	tight := testSchedulerConfig()
	tight.MaxRequests = 1
	if err := scheduler.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the in-flight requests = %v, want ErrConfig", err)
	}
	if got := scheduler.Config(); got != testSchedulerConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	wide := impl.Config{MaxRequests: 8, MaxGoals: 5, MaxBatch: 8, MaxScan: 40}
	if err := scheduler.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := scheduler.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if err := scheduler.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := wide
	negative.MaxScan = -1
	if err := scheduler.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative scan budget = %v, want ErrConfig", err)
	}
	if err := scheduler.Configure(testSchedulerConfig()); err != nil {
		t.Fatalf("Configure back to the test bounds: %v", err)
	}
	if got := scheduler.Stats(); got.Rejected != 3 || got.Requests != 2 || got.Revision != 2 {
		t.Fatalf("Stats() = %+v, want two requests and three rejections", got)
	}
	if got := scheduler.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want accepted configures to leave it at 2", got)
	}
	if err := scheduler.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterGoalIndexesTiers(t *testing.T) {
	scheduler := newScheduler(t)
	registerGoal(t, scheduler, "goal-a", 8)
	registerGoal(t, scheduler, "goal-b", 4)
	registerGoal(t, scheduler, "goal-c", 2)
	if got := scheduler.GoalCount(); got != 3 {
		t.Fatalf("GoalCount() = %d, want 3", got)
	}
	wantStrings(t, "Goals()", scheduler.Goals(), []string{"goal-a", "goal-b", "goal-c"})
	if view, ok := scheduler.Goal("goal-b"); !ok || view != (impl.GoalView{Goal: "goal-b", MaxSegments: 4}) {
		t.Fatalf("Goal(goal-b) = %+v/%v, want the four-segment goal", view, ok)
	}
	if view, ok := scheduler.Goal("goal-z"); ok || view.Goal != "" {
		t.Fatalf("Goal(goal-z) = %+v/%v, want no goal", view, ok)
	}
	if _, err := scheduler.RegisterGoal("goal-a", 9); !errors.Is(err, impl.ErrDuplicateGoal) {
		t.Fatalf("repeated RegisterGoal = %v, want ErrDuplicateGoal", err)
	}
	if _, err := scheduler.RegisterGoal("", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterGoal with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := scheduler.RegisterGoal("goal-x", -1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterGoal with a negative segment budget = %v, want ErrArgument", err)
	}
	registerGoal(t, scheduler, "goal-d", 1)
	if _, err := scheduler.RegisterGoal("goal-e", 1); !errors.Is(err, impl.ErrGoalLimit) {
		t.Fatalf("RegisterGoal past the goal capacity = %v, want ErrGoalLimit", err)
	}
	if got := scheduler.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if got := scheduler.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want declarations to leave the revision untouched", got)
	}
	small := impl.NewPathRebuildScheduler(impl.Config{MaxRequests: 2, MaxGoals: 2, MaxBatch: 2, MaxScan: 16})
	if _, err := small.RegisterGoal("g1", 2); err != nil {
		t.Fatalf("RegisterGoal(g1): %v", err)
	}
	if _, err := small.RegisterGoal("g2", 2); err != nil {
		t.Fatalf("RegisterGoal(g2): %v", err)
	}
	if _, err := small.RegisterGoal("g3", 2); !errors.Is(err, impl.ErrGoalLimit) {
		t.Fatalf("RegisterGoal past the small goal capacity = %v, want ErrGoalLimit", err)
	}
	if err := scheduler.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSubmitQueuesByPriority(t *testing.T) {
	scheduler := newScheduler(t)
	registerGoal(t, scheduler, "goal-a", 8)
	registerGoal(t, scheduler, "goal-b", 4)
	first := submitRequest(t, scheduler, "u-1", "goal-a", 1)
	if first != (impl.RequestView{
		Request: "u-1", Goal: "goal-a", Priority: 1, Attempts: 0,
		Queued: true, Published: false, Cancelled: false, Generation: 1, Revision: 1,
	}) {
		t.Fatalf("Submit(u-1) = %+v, want a queued first attempt", first)
	}
	submitRequest(t, scheduler, "u-2", "goal-b", 5)
	submitRequest(t, scheduler, "u-3", "goal-a", 1)
	submitRequest(t, scheduler, "u-4", "goal-b", 9)
	wantStrings(t, "Queued()", queuedRequests(scheduler.Queued()), []string{"u-4", "u-2", "u-1", "u-3"})
	if got := scheduler.QueuedCount(); got != 4 {
		t.Fatalf("QueuedCount() = %d, want 4", got)
	}
	wantStrings(t, "Requests()", scheduler.Requests(), []string{"u-1", "u-2", "u-3", "u-4"})
	if got := scheduler.Summary(); got != (impl.Summary{Requests: 4, Queued: 4, Goals: 2, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want four queued requests over two goals", got)
	}
	if got := scheduler.Stats().Submits; got != 4 {
		t.Fatalf("Stats().Submits = %d, want 4", got)
	}
	if got := scheduler.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := scheduler.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBeginBatchPublishesResults(t *testing.T) {
	scheduler := newScheduler(t)
	registerGoal(t, scheduler, "goal-a", 8)
	registerGoal(t, scheduler, "goal-b", 4)
	submitRequest(t, scheduler, "u-1", "goal-a", 1)
	submitRequest(t, scheduler, "u-2", "goal-b", 2)
	if view := beginBatch(t, scheduler, 2); view != (impl.BatchView{
		Batch: 1, Limit: 2, Collected: 2, Results: 0, Open: true, Revision: 3,
	}) {
		t.Fatalf("BeginBatch(2) = %+v, want two collected requests", view)
	}
	if view, ok := scheduler.OpenBatch(); !ok || view.Batch != 1 || !view.Open {
		t.Fatalf("OpenBatch() = %+v/%v, want batch 1 open", view, ok)
	}
	if got := scheduler.QueuedCount(); got != 0 {
		t.Fatalf("QueuedCount() after the batch opened = %d, want 0", got)
	}
	if got := scheduler.Summary(); got != (impl.Summary{Requests: 2, InBatch: 2, Batches: 1, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want two requests in batch", got)
	}
	first := recordResult(t, scheduler, "u-1", "path-u1", 5)
	first.Scanned = 0
	if first != (impl.ResultReceipt{
		Batch: 1, Request: "u-1", Path: "path-u1", Cost: 5, Results: 1, Revision: 4,
	}) {
		t.Fatalf("RecordResult(u-1) = %+v, want the first result at revision 4", first)
	}
	if got := recordResult(t, scheduler, "u-2", "path-u2", 7); got.Results != 2 || got.Revision != 5 {
		t.Fatalf("RecordResult(u-2) = %+v, want the second result at revision 5", got)
	}
	report := commitBatch(t, scheduler)
	report.Scanned = 0
	if report != (impl.BatchReport{Batch: 1, Collected: 2, Results: 2, Published: 2, Queued: 0, Revision: 6}) {
		t.Fatalf("CommitBatch() = %+v, want two published results", report)
	}
	if path, ok := scheduler.PathOf("u-1"); !ok || path != "path-u1" {
		t.Fatalf("PathOf(u-1) = %s/%v, want path-u1", path, ok)
	}
	if path, ok := scheduler.PathOf("u-2"); !ok || path != "path-u2" {
		t.Fatalf("PathOf(u-2) = %s/%v, want path-u2", path, ok)
	}
	wantStrings(t, "Published()", scheduler.Published(), []string{"u-1", "u-2"})
	if got := scheduler.PublishedCount(); got != 2 {
		t.Fatalf("PublishedCount() = %d, want 2", got)
	}
	if view, ok := scheduler.Request("u-1"); !ok || !view.Published || view.Queued || view.Cancelled {
		t.Fatalf("Request(u-1) = %+v/%v, want it published", view, ok)
	}
	if got := scheduler.Summary(); got != (impl.Summary{
		Requests: 2, Published: 2, Goals: 2, Batches: 1, Results: 2, Revision: 6,
	}) {
		t.Fatalf("Summary() = %+v, want two published requests", got)
	}
	if view, ok := scheduler.OpenBatch(); ok || view.Batch != 0 {
		t.Fatalf("OpenBatch() after commit = %+v/%v, want no open batch", view, ok)
	}
	if got := scheduler.BatchCount(); got != 1 {
		t.Fatalf("BatchCount() = %d, want 1", got)
	}
	if got := scheduler.Batches(); len(got) != 1 || got[0].Results != 2 || got[0].Open || got[0].Voided {
		t.Fatalf("Batches() = %+v, want one closed batch with two results", got)
	}
	if err := scheduler.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCancelQueuedRequestAndResubmit(t *testing.T) {
	scheduler := newScheduler(t)
	registerGoal(t, scheduler, "goal-a", 8)
	submitRequest(t, scheduler, "u-1", "goal-a", 1)
	submitRequest(t, scheduler, "u-2", "goal-a", 2)
	if got := cancelRequest(t, scheduler, "u-1"); got != (impl.CancelReport{
		Request: "u-1", Generation: 2, WasPublished: false, Batch: 0, Revision: 3,
	}) {
		t.Fatalf("Cancel(u-1) = %+v, want a queued cancellation at revision 3", got)
	}
	if got := scheduler.QueuedCount(); got != 1 {
		t.Fatalf("QueuedCount() after the cancellation = %d, want 1", got)
	}
	if view, ok := scheduler.Request("u-1"); !ok || !view.Cancelled || view.Queued || view.Published {
		t.Fatalf("Request(u-1) = %+v/%v, want it cancelled", view, ok)
	}
	if _, ok := scheduler.PathOf("u-1"); ok {
		t.Fatalf("PathOf(u-1) reported a path for a queued cancellation")
	}
	again := submitRequest(t, scheduler, "u-1", "goal-a", 3)
	if again.Attempts != 1 || !again.Queued || again.Cancelled || again.Generation != 3 || again.Revision != 4 {
		t.Fatalf("Submit(u-1) after the cancellation = %+v, want a fresh second attempt", again)
	}
	wantStrings(t, "Queued()", queuedRequests(scheduler.Queued()), []string{"u-1", "u-2"})
	stats := scheduler.Stats()
	if stats.Submits != 3 || stats.Resubmits != 1 || stats.Cancels != 1 || stats.Cancelled != 0 {
		t.Fatalf("Stats() = %+v, want three submits, one resubmit and one cancellation", stats)
	}
	if got := scheduler.Summary(); got != (impl.Summary{Requests: 2, Queued: 2, Goals: 2, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want two queued requests", got)
	}
	if err := scheduler.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAbortBatchReturnsRequests(t *testing.T) {
	scheduler := newScheduler(t)
	registerGoal(t, scheduler, "goal-a", 8)
	submitRequest(t, scheduler, "u-1", "goal-a", 1)
	submitRequest(t, scheduler, "u-2", "goal-a", 2)
	beginBatch(t, scheduler, 2)
	recordResult(t, scheduler, "u-1", "path-u1", 3)
	report := abortBatch(t, scheduler)
	report.Scanned = 0
	if report != (impl.BatchReport{
		Batch: 1, Collected: 2, Results: 1, Published: 0, Aborted: true, Queued: 2, Revision: 5,
	}) {
		t.Fatalf("AbortBatch() = %+v, want the batch dropped with both requests queued", report)
	}
	if got := scheduler.QueuedCount(); got != 2 {
		t.Fatalf("QueuedCount() after the abort = %d, want 2", got)
	}
	if _, ok := scheduler.PathOf("u-1"); ok {
		t.Fatalf("PathOf(u-1) reported a path after the batch was aborted")
	}
	if view, ok := scheduler.OpenBatch(); ok {
		t.Fatalf("OpenBatch() after the abort = %+v/%v, want no open batch", view, ok)
	}
	batches := scheduler.Batches()
	if len(batches) != 1 || !batches[0].Aborted || batches[0].Open || batches[0].Voided {
		t.Fatalf("Batches() = %+v, want one aborted batch", batches)
	}
	second := beginBatch(t, scheduler, 2)
	if second.Batch != 2 || second.Collected != 2 || second.Results != 0 || second.Revision != 6 {
		t.Fatalf("BeginBatch(2) after the abort = %+v, want a fresh second batch", second)
	}
	if err := scheduler.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCommitPartialBatchReturnsUnfinished(t *testing.T) {
	scheduler := newScheduler(t)
	registerGoal(t, scheduler, "goal-a", 8)
	submitRequest(t, scheduler, "u-1", "goal-a", 1)
	submitRequest(t, scheduler, "u-2", "goal-a", 2)
	submitRequest(t, scheduler, "u-3", "goal-a", 3)
	beginBatch(t, scheduler, 3)
	recordResult(t, scheduler, "u-1", "path-u1", 1)
	recordResult(t, scheduler, "u-3", "path-u3", 2)
	report := commitBatch(t, scheduler)
	report.Scanned = 0
	if report != (impl.BatchReport{
		Batch: 1, Collected: 3, Results: 2, Published: 2, Queued: 1, Revision: 7,
	}) {
		t.Fatalf("CommitBatch() = %+v, want two published and one returned", report)
	}
	wantStrings(t, "Published()", scheduler.Published(), []string{"u-1", "u-3"})
	wantStrings(t, "Queued()", queuedRequests(scheduler.Queued()), []string{"u-2"})
	if view, ok := scheduler.Request("u-2"); !ok || !view.Queued || view.Published {
		t.Fatalf("Request(u-2) = %+v/%v, want it back in the queue", view, ok)
	}
	if got := scheduler.Summary(); got != (impl.Summary{
		Requests: 3, Queued: 1, Published: 2, Goals: 1, Batches: 1, Results: 2, Revision: 7,
	}) {
		t.Fatalf("Summary() = %+v, want two published and one queued", got)
	}
	if err := scheduler.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSubmits(t *testing.T) {
	scheduler := impl.NewPathRebuildScheduler(impl.Config{
		MaxRequests: 2,
		MaxGoals:    2,
		MaxBatch:    2,
		MaxScan:     16,
	})
	registerGoal(t, scheduler, "goal-a", 4)
	if _, err := scheduler.Submit("", "goal-a", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Submit with an empty request = %v, want ErrArgument", err)
	}
	if _, err := scheduler.Submit("u-1", "", 0); !errors.Is(err, impl.ErrUnknownGoal) {
		t.Fatalf("Submit with an empty goal = %v, want ErrUnknownGoal", err)
	}
	if _, err := scheduler.Submit("u-1", "goal-x", 0); !errors.Is(err, impl.ErrUnknownGoal) {
		t.Fatalf("Submit for an unknown goal = %v, want ErrUnknownGoal", err)
	}
	submitRequest(t, scheduler, "u-1", "goal-a", 0)
	if _, err := scheduler.Submit("u-1", "goal-a", 0); !errors.Is(err, impl.ErrDuplicateRequest) {
		t.Fatalf("repeated Submit = %v, want ErrDuplicateRequest", err)
	}
	submitRequest(t, scheduler, "u-2", "goal-a", 0)
	if _, err := scheduler.Submit("u-3", "goal-a", 0); !errors.Is(err, impl.ErrRequestLimit) {
		t.Fatalf("Submit past the request capacity = %v, want ErrRequestLimit", err)
	}
	stats := scheduler.Stats()
	if stats.Rejected != 5 || stats.Requests != 2 || stats.Submits != 2 {
		t.Fatalf("Stats() = %+v, want two accepted and five rejected submits", stats)
	}
	if got := scheduler.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected submits to leave it at 2", got)
	}
	if err := scheduler.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedBatches(t *testing.T) {
	scheduler := newScheduler(t)
	registerGoal(t, scheduler, "goal-a", 8)
	submitRequest(t, scheduler, "u-1", "goal-a", 1)
	submitRequest(t, scheduler, "u-2", "goal-a", 2)
	submitRequest(t, scheduler, "u-3", "goal-a", 3)
	if _, err := scheduler.BeginBatch(0); !errors.Is(err, impl.ErrLimit) {
		t.Fatalf("BeginBatch(0) = %v, want ErrLimit", err)
	}
	if _, err := scheduler.BeginBatch(7); !errors.Is(err, impl.ErrLimit) {
		t.Fatalf("BeginBatch past the batch cap = %v, want ErrLimit", err)
	}
	if _, err := scheduler.CommitBatch(); !errors.Is(err, impl.ErrNoBatch) {
		t.Fatalf("CommitBatch without a batch = %v, want ErrNoBatch", err)
	}
	if _, err := scheduler.AbortBatch(); !errors.Is(err, impl.ErrNoBatch) {
		t.Fatalf("AbortBatch without a batch = %v, want ErrNoBatch", err)
	}
	if _, err := scheduler.RecordResult("u-1", "path-u1", 1); !errors.Is(err, impl.ErrNoBatch) {
		t.Fatalf("RecordResult without a batch = %v, want ErrNoBatch", err)
	}
	beginBatch(t, scheduler, 2)
	if _, err := scheduler.BeginBatch(1); !errors.Is(err, impl.ErrBatchOpen) {
		t.Fatalf("BeginBatch while a batch is open = %v, want ErrBatchOpen", err)
	}
	if _, err := scheduler.RecordResult("u-3", "path-u3", 1); !errors.Is(err, impl.ErrNotInBatch) {
		t.Fatalf("RecordResult for a request outside the batch = %v, want ErrNotInBatch", err)
	}
	if _, err := scheduler.RecordResult("u-1", "", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RecordResult with an empty path = %v, want ErrArgument", err)
	}
	if _, err := scheduler.RecordResult("u-1", "path-u1", -1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RecordResult with a negative cost = %v, want ErrArgument", err)
	}
	recordResult(t, scheduler, "u-1", "path-u1", 1)
	if _, err := scheduler.RecordResult("u-1", "path-u1b", 2); !errors.Is(err, impl.ErrDuplicateResult) {
		t.Fatalf("repeated RecordResult = %v, want ErrDuplicateResult", err)
	}
	abortBatch(t, scheduler)
	if got := scheduler.Stats().Rejected; got != 10 {
		t.Fatalf("Stats().Rejected = %d, want 10", got)
	}
	if got := scheduler.QueuedCount(); got != 3 {
		t.Fatalf("QueuedCount() after the abort = %d, want 3", got)
	}
	if err := scheduler.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectUnknownCancelAndRequests(t *testing.T) {
	scheduler := newScheduler(t)
	registerGoal(t, scheduler, "goal-a", 8)
	if _, err := scheduler.Cancel("ghost"); !errors.Is(err, impl.ErrUnknownRequest) {
		t.Fatalf("Cancel(ghost) = %v, want ErrUnknownRequest", err)
	}
	if view, ok := scheduler.Request("ghost"); ok || view.Request != "" {
		t.Fatalf("Request(ghost) = %+v/%v, want no request", view, ok)
	}
	if _, ok := scheduler.PathOf("ghost"); ok {
		t.Fatalf("PathOf(ghost) reported a path")
	}
	if _, err := scheduler.BeginBatch(1); !errors.Is(err, impl.ErrNoWork) {
		t.Fatalf("BeginBatch with an empty queue = %v, want ErrNoWork", err)
	}
	submitRequest(t, scheduler, "u-1", "goal-a", 4)
	cancelRequest(t, scheduler, "u-1")
	if _, err := scheduler.Cancel("u-1"); !errors.Is(err, impl.ErrRequestCancelled) {
		t.Fatalf("repeated Cancel = %v, want ErrRequestCancelled", err)
	}
	if got := scheduler.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if got := scheduler.QueuedCount(); got != 0 {
		t.Fatalf("QueuedCount() = %d, want 0", got)
	}
	if err := scheduler.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRequestAndBatchQuotas(t *testing.T) {
	scheduler := impl.NewPathRebuildScheduler(impl.Config{
		MaxRequests: 3,
		MaxGoals:    2,
		MaxBatch:    2,
		MaxScan:     16,
	})
	registerGoal(t, scheduler, "goal-a", 4)
	submitRequest(t, scheduler, "u-1", "goal-a", 3)
	submitRequest(t, scheduler, "u-2", "goal-a", 2)
	submitRequest(t, scheduler, "u-3", "goal-a", 1)
	if _, err := scheduler.Submit("u-4", "goal-a", 4); !errors.Is(err, impl.ErrRequestLimit) {
		t.Fatalf("Submit past the request capacity = %v, want ErrRequestLimit", err)
	}
	cancelRequest(t, scheduler, "u-2")
	submitRequest(t, scheduler, "u-4", "goal-a", 0)
	if got := scheduler.QueuedCount(); got != 3 {
		t.Fatalf("QueuedCount() = %d, want 3", got)
	}
	if _, err := scheduler.BeginBatch(3); !errors.Is(err, impl.ErrLimit) {
		t.Fatalf("BeginBatch past the batch cap = %v, want ErrLimit", err)
	}
	view := beginBatch(t, scheduler, 2)
	if view.Collected != 2 {
		t.Fatalf("BeginBatch(2) collected %d, want 2", view.Collected)
	}
	wantStrings(t, "Queued() after the batch opened", queuedRequests(scheduler.Queued()), []string{"u-4"})
	recordResult(t, scheduler, "u-1", "path-u1", 1)
	report := commitBatch(t, scheduler)
	report.Scanned = 0
	if report.Published != 1 || report.Queued != 1 {
		t.Fatalf("CommitBatch() = %+v, want one published and one returned", report)
	}
	wantStrings(t, "Queued() after the commit", queuedRequests(scheduler.Queued()), []string{"u-3", "u-4"})
	if got := scheduler.PublishedCount(); got != 1 {
		t.Fatalf("PublishedCount() = %d, want 1", got)
	}
	stats := scheduler.Stats()
	if stats.Published != 1 || stats.Batches != 1 || stats.Requests != 3 {
		t.Fatalf("Stats() = %+v, want one published request over three live requests", stats)
	}
	if err := scheduler.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanBudgetStaysWithinBounds(t *testing.T) {
	scheduler := newScheduler(t)
	registerGoal(t, scheduler, "goal-a", 8)
	submitRequest(t, scheduler, "u-1", "goal-a", 1)
	submitRequest(t, scheduler, "u-2", "goal-a", 2)
	submitRequest(t, scheduler, "u-3", "goal-a", 3)
	beginBatch(t, scheduler, 3)
	recordResult(t, scheduler, "u-1", "path-u1", 2)
	recordResult(t, scheduler, "u-2", "path-u2", 3)
	recordResult(t, scheduler, "u-3", "path-u3", 4)
	report := commitBatch(t, scheduler)
	if report.Published != 3 {
		t.Fatalf("CommitBatch() published %d, want 3", report.Published)
	}
	stats := scheduler.Stats()
	if stats.Scanned < 1 || stats.Scanned > testSchedulerConfig().MaxScan {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", stats.Scanned, testSchedulerConfig().MaxScan)
	}
	if _, err := scheduler.BeginBatch(1); !errors.Is(err, impl.ErrNoWork) {
		t.Fatalf("BeginBatch with an empty queue = %v, want ErrNoWork", err)
	}
	if err := scheduler.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	source := newScheduler(t)
	registerGoal(t, source, "goal-a", 8)
	registerGoal(t, source, "goal-b", 4)
	submitRequest(t, source, "u-1", "goal-a", 1)
	submitRequest(t, source, "u-2", "goal-b", 5)
	submitRequest(t, source, "u-3", "goal-a", 2)
	beginBatch(t, source, 2)
	recordResult(t, source, "u-2", "path-u2", 3)
	recordResult(t, source, "u-3", "path-u3", 4)
	commitBatch(t, source)
	wantSummary := source.Summary()
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewPathRebuildScheduler(impl.Config{MaxRequests: 10, MaxGoals: 5, MaxBatch: 10, MaxScan: 50})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testSchedulerConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testSchedulerConfig())
	}
	if got := fresh.Generation(); got != 7 {
		t.Fatalf("Generation() after restore = %d, want 7", got)
	}
	if got := fresh.GoalCount(); got != 2 {
		t.Fatalf("GoalCount() after restore = %d, want 2", got)
	}
	if got := fresh.QueuedCount(); got != 1 {
		t.Fatalf("QueuedCount() after restore = %d, want 1", got)
	}
	if got := fresh.PublishedCount(); got != 2 {
		t.Fatalf("PublishedCount() after restore = %d, want 2", got)
	}
	if path, ok := fresh.PathOf("u-2"); !ok || path != "path-u2" {
		t.Fatalf("PathOf(u-2) after restore = %s/%v, want path-u2", path, ok)
	}
	if got := fresh.Summary(); got != wantSummary {
		t.Fatalf("Summary() after restore = %+v, want %+v", got, wantSummary)
	}
	if got := fresh.Stats(); got.Restores != 1 || got.Published != 2 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", got)
	}
	submitRequest(t, fresh, "u-4", "goal-a", 6)
	if got := fresh.Generation(); got != 8 {
		t.Fatalf("Generation() after one more submit = %d, want 8", got)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-scheduler-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if path, ok := fresh.PathOf("u-2"); !ok || path != "path-u2" {
			t.Fatalf("PathOf(u-2) after rejected payload %d = %s/%v, want it unchanged", i, path, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := fresh.Generation(); got != 8 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 8", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelSubmitsOnDistinctKeys(t *testing.T) {
	scheduler := newScheduler(t)
	registerGoal(t, scheduler, "goal-a", 8)
	var wg sync.WaitGroup
	failures := make(chan error, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			request := "u-" + string(rune('0'+index))
			if _, err := scheduler.Submit(request, "goal-a", int32(index)); err != nil {
				failures <- err
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Submit: %v", err)
	}
	if got := scheduler.QueuedCount(); got != 6 {
		t.Fatalf("QueuedCount() = %d, want 6", got)
	}
	if got := scheduler.Summary().Requests; got != 6 {
		t.Fatalf("Summary().Requests = %d, want 6", got)
	}
	var cancelWG sync.WaitGroup
	cancelFailures := make(chan error, 3)
	for i := 0; i < 3; i++ {
		cancelWG.Add(1)
		go func(index int) {
			defer cancelWG.Done()
			request := "u-" + string(rune('0'+index))
			if _, err := scheduler.Cancel(request); err != nil {
				cancelFailures <- err
			}
		}(i)
	}
	cancelWG.Wait()
	close(cancelFailures)
	for err := range cancelFailures {
		t.Fatalf("Cancel: %v", err)
	}
	if got := scheduler.QueuedCount(); got != 3 {
		t.Fatalf("QueuedCount() after three cancellations = %d, want 3", got)
	}
	view := beginBatch(t, scheduler, 3)
	if view.Collected != 3 {
		t.Fatalf("BeginBatch(3) collected %d, want 3", view.Collected)
	}
	for _, request := range []string{"u-3", "u-4", "u-5"} {
		recordResult(t, scheduler, request, "path-"+request, 1)
	}
	if report := commitBatch(t, scheduler); report.Published != 3 {
		t.Fatalf("CommitBatch() = %+v, want three published results", report)
	}
	stats := scheduler.Stats()
	if stats.Submits != 6 || stats.Cancels != 3 || stats.Published != 3 {
		t.Fatalf("Stats() = %+v, want six submits, three cancellations and three publications", stats)
	}
	if err := scheduler.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
