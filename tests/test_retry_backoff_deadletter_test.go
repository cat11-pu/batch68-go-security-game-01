package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-retry-backoff-deadletter"
)

func testRetryConfig() impl.Config {
	return impl.Config{
		MaxTopics:      4,
		MaxMessages:    20,
		MaxAttempts:    3,
		MaxLadderSteps: 4,
		MaxScan:        32,
	}
}

func newRetryQueue(t *testing.T) *impl.RetryBackoffDeadletter {
	t.Helper()
	return impl.NewRetryBackoffDeadletter(testRetryConfig())
}

func addTopic(t *testing.T, queue *impl.RetryBackoffDeadletter, topic string) impl.TopicView {
	t.Helper()
	before := queue.Generation()
	view, err := queue.AddTopic(topic)
	if err != nil {
		t.Fatalf("AddTopic(%s): %v", topic, err)
	}
	if view.Revision != before+1 || queue.Generation() != view.Revision {
		t.Fatalf("AddTopic(%s) revision = %d, generation = %d, want %d", topic, view.Revision, queue.Generation(), before+1)
	}
	return view
}

func registerLadder(t *testing.T, queue *impl.RetryBackoffDeadletter, step int32, delay uint64) {
	t.Helper()
	before := queue.Generation()
	if err := queue.RegisterLadder(step, delay); err != nil {
		t.Fatalf("RegisterLadder(%d, %d): %v", step, delay, err)
	}
	if queue.Generation() != before {
		t.Fatalf("RegisterLadder(%d) advanced the generation to %d, want %d", step, queue.Generation(), before)
	}
}

func enqueueMessage(t *testing.T, queue *impl.RetryBackoffDeadletter, topic, message string) impl.EnqueueReceipt {
	t.Helper()
	before := queue.Generation()
	receipt, err := queue.Enqueue(topic, message)
	if err != nil {
		t.Fatalf("Enqueue(%s, %s): %v", topic, message, err)
	}
	if receipt.Revision != before+1 || queue.Generation() != receipt.Revision {
		t.Fatalf("Enqueue(%s, %s) revision = %d, generation = %d, want %d", topic, message, receipt.Revision, queue.Generation(), before+1)
	}
	return receipt
}

func advanceTo(t *testing.T, queue *impl.RetryBackoffDeadletter, now uint64) impl.AdvanceReport {
	t.Helper()
	before := queue.Generation()
	report, err := queue.Advance(now)
	if err != nil {
		t.Fatalf("Advance(%d): %v", now, err)
	}
	if queue.Generation() != before {
		t.Fatalf("Advance(%d) moved the generation to %d, want %d", now, queue.Generation(), before)
	}
	if report.Revision != queue.Generation() {
		t.Fatalf("Advance(%d) revision = %d, generation = %d", now, report.Revision, queue.Generation())
	}
	return report
}

func failMessage(t *testing.T, queue *impl.RetryBackoffDeadletter, topic, message string) impl.FailReceipt {
	t.Helper()
	before := queue.Generation()
	receipt, err := queue.Fail(topic, message, before)
	if err != nil {
		t.Fatalf("Fail(%s, %s): %v", topic, message, err)
	}
	if receipt.Revision != before+1 || queue.Generation() != receipt.Revision {
		t.Fatalf("Fail(%s, %s) revision = %d, generation = %d, want %d", topic, message, receipt.Revision, queue.Generation(), before+1)
	}
	checkRetryScan(t, receipt.Scanned, queue.Config().MaxScan)
	return receipt
}

func settleMessage(t *testing.T, queue *impl.RetryBackoffDeadletter, topic, message string) impl.SettleReceipt {
	t.Helper()
	before := queue.Generation()
	receipt, err := queue.Settle(topic, message, before)
	if err != nil {
		t.Fatalf("Settle(%s, %s): %v", topic, message, err)
	}
	if receipt.Revision != before+1 || queue.Generation() != receipt.Revision {
		t.Fatalf("Settle(%s, %s) revision = %d, generation = %d, want %d", topic, message, receipt.Revision, queue.Generation(), before+1)
	}
	checkRetryScan(t, receipt.Scanned, queue.Config().MaxScan)
	return receipt
}

func checkRetryScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func wantNoRetryErr(t *testing.T, err error, what string) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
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

func TestNewRetryQueueReportsEmptyState(t *testing.T) {
	queue := impl.NewRetryBackoffDeadletter(testRetryConfig())
	if got := queue.Config(); got != testRetryConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testRetryConfig())
	}
	if got := queue.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := queue.Now(); got != 1000 {
		t.Fatalf("Now() = %d, want 1000", got)
	}
	if got := queue.Topics(); len(got) != 0 {
		t.Fatalf("Topics() = %v, want none", got)
	}
	if view, ok := queue.Topic("t1"); ok || view.Topic != "" {
		t.Fatalf("Topic(t1) = %+v/%v, want an unknown topic", view, ok)
	}
	if view, ok := queue.Message("t1", "m1"); ok || view.Message != "" {
		t.Fatalf("Message(t1, m1) = %+v/%v, want an unknown message", view, ok)
	}
	if got := queue.Due(1000); len(got) != 0 {
		t.Fatalf("Due(1000) = %v, want none", got)
	}
	if got := queue.Waiting("t1"); len(got) != 0 {
		t.Fatalf("Waiting(t1) = %v, want none", got)
	}
	if got := queue.Dead("t1"); len(got) != 0 {
		t.Fatalf("Dead(t1) = %v, want none", got)
	}
	if got := queue.DeadLetters(); len(got) != 0 {
		t.Fatalf("DeadLetters() = %v, want none", got)
	}
	if got := queue.DeadDepth(); got != 0 {
		t.Fatalf("DeadDepth() = %d, want 0", got)
	}
	if got := queue.RetryDepth(); got != 0 {
		t.Fatalf("RetryDepth() = %d, want 0", got)
	}
	if got := queue.Ladder(); len(got) != 0 {
		t.Fatalf("Ladder() = %v, want none", got)
	}
	if view, ok := queue.LadderAt(1); ok || view.Step != 0 {
		t.Fatalf("LadderAt(1) = %+v/%v, want no step", view, ok)
	}
	if got := queue.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := queue.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := queue.LastEnqueue(); got != (impl.EnqueueReceipt{}) {
		t.Fatalf("LastEnqueue() = %+v, want zero", got)
	}
	if got := queue.LastFail(); got != (impl.FailReceipt{}) {
		t.Fatalf("LastFail() = %+v, want zero", got)
	}
	if got := queue.LastSettle(); got != (impl.SettleReceipt{}) {
		t.Fatalf("LastSettle() = %+v, want zero", got)
	}
	if got := queue.LastAdvance(); got != (impl.AdvanceReport{}) {
		t.Fatalf("LastAdvance() = %+v, want zero", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate() on an empty queue: %v", err)
	}
}

func TestConfigureBoundsAndRegisterLadder(t *testing.T) {
	queue := newRetryQueue(t)
	base := testRetryConfig()
	for _, bad := range []impl.Config{
		{MaxTopics: 0, MaxMessages: 20, MaxAttempts: 3, MaxLadderSteps: 4, MaxScan: 32},
		{MaxTopics: 4, MaxMessages: 0, MaxAttempts: 3, MaxLadderSteps: 4, MaxScan: 32},
		{MaxTopics: 4, MaxMessages: 20, MaxAttempts: 0, MaxLadderSteps: 4, MaxScan: 32},
		{MaxTopics: 4, MaxMessages: 20, MaxAttempts: 3, MaxLadderSteps: 0, MaxScan: 32},
		{MaxTopics: 4, MaxMessages: 20, MaxAttempts: 3, MaxLadderSteps: 4, MaxScan: 0},
	} {
		if err := queue.Configure(bad); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", bad, err)
		}
	}
	if got := queue.Config(); got != base {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, base)
	}
	registerLadder(t, queue, 1, 10)
	registerLadder(t, queue, 2, 20)
	registerLadder(t, queue, 3, 40)
	wantLadder := []impl.LadderView{
		{Step: 1, Delay: 10},
		{Step: 2, Delay: 20},
		{Step: 3, Delay: 40},
	}
	if got := queue.Ladder(); !slices.Equal(got, wantLadder) {
		t.Fatalf("Ladder() = %+v, want %+v", got, wantLadder)
	}
	if view, ok := queue.LadderAt(2); !ok || view != (impl.LadderView{Step: 2, Delay: 20}) {
		t.Fatalf("LadderAt(2) = %+v/%v, want the twenty unit step", view, ok)
	}
	if view, ok := queue.LadderAt(9); ok || view.Step != 0 {
		t.Fatalf("LadderAt(9) = %+v/%v, want no step", view, ok)
	}
	if err := queue.RegisterLadder(1, 10); !errors.Is(err, impl.ErrDuplicateStep) {
		t.Fatalf("repeated RegisterLadder = %v, want ErrDuplicateStep", err)
	}
	if err := queue.RegisterLadder(5, 80); !errors.Is(err, impl.ErrLadderOrder) {
		t.Fatalf("RegisterLadder out of order = %v, want ErrLadderOrder", err)
	}
	if err := queue.RegisterLadder(0, 10); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterLadder with step zero = %v, want ErrArgument", err)
	}
	if err := queue.RegisterLadder(4, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterLadder with delay zero = %v, want ErrArgument", err)
	}
	if got := queue.Generation(); got != 0 {
		t.Fatalf("Generation() after registration = %d, want declarations to leave it at 0", got)
	}
	wide := impl.Config{MaxTopics: 6, MaxMessages: 30, MaxAttempts: 4, MaxLadderSteps: 6, MaxScan: 40}
	before := queue.Generation()
	wantNoRetryErr(t, queue.Configure(wide), "Configure(wide)")
	if queue.Generation() != before+1 {
		t.Fatalf("Generation() after an accepted configure = %d, want %d", queue.Generation(), before+1)
	}
	if got := queue.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	small := impl.NewRetryBackoffDeadletter(impl.Config{MaxTopics: 2, MaxMessages: 4, MaxAttempts: 2, MaxLadderSteps: 2, MaxScan: 16})
	registerLadder(t, small, 1, 5)
	registerLadder(t, small, 2, 10)
	if err := small.RegisterLadder(3, 20); !errors.Is(err, impl.ErrLadderLimit) {
		t.Fatalf("RegisterLadder past the ladder capacity = %v, want ErrLadderLimit", err)
	}
	if err := small.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAddTopicsAndEnqueueMessages(t *testing.T) {
	queue := newRetryQueue(t)
	first := addTopic(t, queue, "t1")
	if first != (impl.TopicView{Topic: "t1", Revision: 1}) {
		t.Fatalf("AddTopic(t1) = %+v, want a new topic at revision 1", first)
	}
	addTopic(t, queue, "t2")
	if _, err := queue.AddTopic("t1"); !errors.Is(err, impl.ErrDuplicateTopic) {
		t.Fatalf("repeated AddTopic = %v, want ErrDuplicateTopic", err)
	}
	wantStrings(t, "Topics()", queue.Topics(), []string{"t1", "t2"})
	receipt := enqueueMessage(t, queue, "t1", "m1")
	if receipt != (impl.EnqueueReceipt{Topic: "t1", Message: "m1", Due: 1000, Queued: 1, Revision: 3}) {
		t.Fatalf("Enqueue(t1, m1) = %+v, want the first message at revision 3", receipt)
	}
	if view, ok := queue.Message("t1", "m1"); !ok || view != (impl.MessageView{
		Topic: "t1", Message: "m1", Due: 1000, Revision: 3,
	}) {
		t.Fatalf("Message(t1, m1) = %+v/%v, want an immediately deliverable message", view, ok)
	}
	due := queue.Due(1000)
	if len(due) != 1 || due[0].Message != "m1" {
		t.Fatalf("Due(1000) = %+v, want the single queued message", due)
	}
	if _, err := queue.Enqueue("t1", "m1"); !errors.Is(err, impl.ErrDuplicateMsg) {
		t.Fatalf("repeated Enqueue = %v, want ErrDuplicateMsg", err)
	}
	second := enqueueMessage(t, queue, "t2", "m1")
	if second.Revision != 4 || second.Queued != 2 {
		t.Fatalf("Enqueue(t2, m1) = %+v, want the same name under another topic at revision 4", second)
	}
	if view, ok := queue.Topic("t1"); !ok || view != (impl.TopicView{
		Topic: "t1", Live: 1, Revision: 3,
	}) {
		t.Fatalf("Topic(t1) = %+v/%v, want one live message", view, ok)
	}
	if got := queue.Summary(); got != (impl.Summary{Topics: 2, Live: 2, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want two live messages", got)
	}
	if got := queue.Stats(); got.Enqueued != 2 || got.Live != 2 || got.Topics != 2 || got.Revision != 4 {
		t.Fatalf("Stats() = %+v, want two admissions over two topics", got)
	}
	if got := queue.RetryDepth(); got != 0 {
		t.Fatalf("RetryDepth() = %d, want 0", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestFailSchedulesBackoffLadder(t *testing.T) {
	queue := newRetryQueue(t)
	addTopic(t, queue, "t1")
	registerLadder(t, queue, 1, 10)
	registerLadder(t, queue, 2, 20)
	registerLadder(t, queue, 3, 40)
	enqueueMessage(t, queue, "t1", "m1")
	first := failMessage(t, queue, "t1", "m1")
	if first != (impl.FailReceipt{
		Topic: "t1", Message: "m1", Attempts: 1, Step: 1, Due: 1010,
		RetryDepth: 1, DeadDepth: 0, Scanned: first.Scanned, Revision: 3,
	}) {
		t.Fatalf("Fail(t1, m1) = %+v, want the ten unit step", first)
	}
	if view, ok := queue.Message("t1", "m1"); !ok || view != (impl.MessageView{
		Topic: "t1", Message: "m1", Attempts: 1, Step: 1, Due: 1010, Waiting: true, Revision: 3,
	}) {
		t.Fatalf("Message(t1, m1) = %+v/%v, want the waiting message", view, ok)
	}
	if _, err := queue.Fail("t1", "m1", queue.Generation()); !errors.Is(err, impl.ErrNotDue) {
		t.Fatalf("Fail before the retry is due = %v, want ErrNotDue", err)
	}
	report := advanceTo(t, queue, 1010)
	if report.Due != 1 || report.Waiting != 1 || report.Revision != 3 {
		t.Fatalf("Advance(1010) = %+v, want one due message at revision 3", report)
	}
	second := failMessage(t, queue, "t1", "m1")
	if second.Attempts != 2 || second.Step != 2 || second.Due != 1030 || second.Revision != 4 {
		t.Fatalf("second Fail = %+v, want the twenty unit step at revision 4", second)
	}
	if _, err := queue.Advance(1030); err != nil {
		t.Fatalf("Advance(1030): %v", err)
	}
	third := failMessage(t, queue, "t1", "m1")
	if third.Topic != "t1" || third.Message != "m1" || third.Attempts != 3 || !third.Dead ||
		third.RetryDepth != 0 || third.DeadDepth != 1 || third.Revision != 5 {
		t.Fatalf("third Fail = %+v, want the message dead lettered at revision 5", third)
	}
	if view, ok := queue.Message("t1", "m1"); !ok || !view.Dead || view.Waiting {
		t.Fatalf("Message(t1, m1) = %+v/%v, want a dead letter", view, ok)
	}
	wantStrings(t, "Waiting(t1)", queue.Waiting("t1"), nil)
	wantStrings(t, "Dead(t1)", queue.Dead("t1"), []string{"m1"})
	ladder := queue.Ladder()
	if ladder[0].Scheduled != 1 || ladder[1].Scheduled != 1 {
		t.Fatalf("Ladder() = %+v, want one schedule on each of the first two steps", ladder)
	}
	stats := queue.Stats()
	if stats.Failed != 3 || stats.DeadLetters != 1 || stats.Enqueued != 1 || stats.Live != 0 || stats.Dead != 1 {
		t.Fatalf("Stats() = %+v, want three failures and one dead letter", stats)
	}
	summary := queue.Summary()
	if summary.Topics != 1 || summary.Live != 0 || summary.Dead != 1 || summary.Revision != 5 {
		t.Fatalf("Summary() = %+v, want one dead letter", summary)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAdvanceAndDueOrdering(t *testing.T) {
	queue := newRetryQueue(t)
	addTopic(t, queue, "t1")
	registerLadder(t, queue, 1, 10)
	registerLadder(t, queue, 2, 20)
	enqueueMessage(t, queue, "t1", "a")
	enqueueMessage(t, queue, "t1", "b")
	due := queue.Due(1000)
	if len(due) != 2 || due[0].Message != "a" || due[1].Message != "b" {
		t.Fatalf("Due(1000) = %+v, want both messages in name order", due)
	}
	failMessage(t, queue, "t1", "a")
	failMessage(t, queue, "t1", "b")
	if got := queue.Due(1005); len(got) != 0 {
		t.Fatalf("Due(1005) = %+v, want no due message", got)
	}
	report := advanceTo(t, queue, 1005)
	if report.Due != 0 || report.Waiting != 2 || report.Now != 1005 {
		t.Fatalf("Advance(1005) = %+v, want two waiting messages", report)
	}
	if _, err := queue.Advance(1005); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Advance to the current clock = %v, want ErrArgument", err)
	}
	report = advanceTo(t, queue, 1010)
	if report.Due != 2 || report.Waiting != 2 {
		t.Fatalf("Advance(1010) = %+v, want both messages due", report)
	}
	due = queue.Due(1010)
	if len(due) != 2 || due[0].Message != "a" || due[1].Message != "b" {
		t.Fatalf("Due(1010) = %+v, want both messages", due)
	}
	again := failMessage(t, queue, "t1", "a")
	if again.Attempts != 2 || again.Due != 1030 {
		t.Fatalf("second Fail(a) = %+v, want the twenty unit step", again)
	}
	due = queue.Due(1010)
	if len(due) != 1 || due[0].Message != "b" {
		t.Fatalf("Due(1010) after the second failure = %+v, want only b", due)
	}
	stats := queue.Stats()
	if stats.Advanced != 2 || stats.Rejected != 1 || stats.Failed != 3 {
		t.Fatalf("Stats() = %+v, want two advances and one rejection", stats)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSettleRemovesDeliverableMessage(t *testing.T) {
	queue := newRetryQueue(t)
	addTopic(t, queue, "t1")
	registerLadder(t, queue, 1, 10)
	enqueueMessage(t, queue, "t1", "a")
	enqueueMessage(t, queue, "t1", "b")
	failMessage(t, queue, "t1", "a")
	if _, err := queue.Advance(1010); err != nil {
		t.Fatalf("Advance(1010): %v", err)
	}
	settled := settleMessage(t, queue, "t1", "a")
	if settled != (impl.SettleReceipt{
		Topic: "t1", Message: "a", Attempts: 1, RetryDepth: 0, DeadDepth: 0,
		Scanned: settled.Scanned, Revision: 5,
	}) {
		t.Fatalf("Settle(t1, a) = %+v, want the retried message gone at revision 5", settled)
	}
	if _, ok := queue.Message("t1", "a"); ok {
		t.Fatalf("Message(t1, a) after settlement is still tracked")
	}
	ready := settleMessage(t, queue, "t1", "b")
	if ready.Attempts != 0 || ready.Revision != 6 {
		t.Fatalf("Settle(t1, b) = %+v, want the untouched message at revision 6", ready)
	}
	if _, err := queue.Settle("t1", "a", queue.Generation()); !errors.Is(err, impl.ErrUnknownMessage) {
		t.Fatalf("repeated Settle = %v, want ErrUnknownMessage", err)
	}
	if got := queue.Due(1010); len(got) != 0 {
		t.Fatalf("Due(1010) = %+v, want no message", got)
	}
	stats := queue.Stats()
	if stats.Settled != 2 || stats.Failed != 1 || stats.Enqueued != 2 || stats.Live != 0 {
		t.Fatalf("Stats() = %+v, want two settlements", stats)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDeadLetterDropsScheduledRetry(t *testing.T) {
	queue := newRetryQueue(t)
	addTopic(t, queue, "t1")
	registerLadder(t, queue, 1, 10)
	registerLadder(t, queue, 2, 20)
	registerLadder(t, queue, 3, 40)
	enqueueMessage(t, queue, "t1", "m1")
	enqueueMessage(t, queue, "t1", "m2")
	failMessage(t, queue, "t1", "m1")
	if _, err := queue.Advance(1010); err != nil {
		t.Fatalf("Advance(1010): %v", err)
	}
	failMessage(t, queue, "t1", "m1")
	if _, err := queue.Advance(1030); err != nil {
		t.Fatalf("Advance(1030): %v", err)
	}
	failMessage(t, queue, "t1", "m1")
	failMessage(t, queue, "t1", "m2")
	if got := queue.DeadDepth(); got != 1 {
		t.Fatalf("DeadDepth() = %d, want 1", got)
	}
	if got := queue.RetryDepth(); got != 1 {
		t.Fatalf("RetryDepth() = %d, want 1", got)
	}
	wantStrings(t, "Dead(t1)", queue.Dead("t1"), []string{"m1"})
	dead := queue.DeadLetters()
	if len(dead) != 1 || dead[0].Message != "m1" || dead[0].Attempts != 3 || !dead[0].Dead || dead[0].Waiting {
		t.Fatalf("DeadLetters() = %+v, want the three-attempt dead letter", dead)
	}
	if _, err := queue.Fail("t1", "m1", queue.Generation()); !errors.Is(err, impl.ErrDeadLetter) {
		t.Fatalf("Fail of a dead letter = %v, want ErrDeadLetter", err)
	}
	if _, err := queue.Settle("t1", "m1", queue.Generation()); !errors.Is(err, impl.ErrDeadLetter) {
		t.Fatalf("Settle of a dead letter = %v, want ErrDeadLetter", err)
	}
	if got := queue.Due(1060); len(got) != 1 || got[0].Message != "m2" {
		t.Fatalf("Due(1060) = %+v, want only the scheduled message", got)
	}
	stats := queue.Stats()
	if stats.Failed != 4 || stats.DeadLetters != 1 || stats.Enqueued != 2 || stats.Live != 1 || stats.Dead != 1 {
		t.Fatalf("Stats() = %+v, want four failures and one dead letter", stats)
	}
	summary := queue.Summary()
	if summary.Topics != 1 || summary.Live != 1 || summary.Waiting != 1 || summary.Dead != 1 || summary.Revision != 7 {
		t.Fatalf("Summary() = %+v, want one live and one dead message", summary)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedRetryWrites(t *testing.T) {
	queue := newRetryQueue(t)
	if _, err := queue.AddTopic(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddTopic with an empty name = %v, want ErrArgument", err)
	}
	if _, err := queue.Enqueue("t0", "m"); !errors.Is(err, impl.ErrUnknownTopic) {
		t.Fatalf("Enqueue on an unknown topic = %v, want ErrUnknownTopic", err)
	}
	addTopic(t, queue, "t1")
	if _, err := queue.Enqueue("", "m"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Enqueue with an empty topic = %v, want ErrArgument", err)
	}
	if _, err := queue.Enqueue("t1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Enqueue with an empty message = %v, want ErrArgument", err)
	}
	enqueueMessage(t, queue, "t1", "m")
	if _, err := queue.Fail("t0", "m", queue.Generation()); !errors.Is(err, impl.ErrUnknownTopic) {
		t.Fatalf("Fail on an unknown topic = %v, want ErrUnknownTopic", err)
	}
	if _, err := queue.Fail("t1", "ghost", queue.Generation()); !errors.Is(err, impl.ErrUnknownMessage) {
		t.Fatalf("Fail of an unknown message = %v, want ErrUnknownMessage", err)
	}
	if _, err := queue.Settle("t0", "m", queue.Generation()); !errors.Is(err, impl.ErrUnknownTopic) {
		t.Fatalf("Settle on an unknown topic = %v, want ErrUnknownTopic", err)
	}
	if _, err := queue.Settle("t1", "ghost", queue.Generation()); !errors.Is(err, impl.ErrUnknownMessage) {
		t.Fatalf("Settle of an unknown message = %v, want ErrUnknownMessage", err)
	}
	registerLadder(t, queue, 1, 10)
	failMessage(t, queue, "t1", "m")
	if _, err := queue.Fail("t1", "m", queue.Generation()+1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("Fail at a generation that is not current = %v, want ErrStaleGeneration", err)
	}
	if _, err := queue.Fail("t1", "m", queue.Generation()); !errors.Is(err, impl.ErrNotDue) {
		t.Fatalf("Fail before the retry is due = %v, want ErrNotDue", err)
	}
	if _, err := queue.Settle("t1", "m", queue.Generation()-1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("Settle at a stale generation = %v, want ErrStaleGeneration", err)
	}
	if got := queue.Stats().Rejected; got != 11 {
		t.Fatalf("Stats().Rejected = %d, want 11", got)
	}
	if view, ok := queue.Message("t1", "m"); !ok || view.Attempts != 1 || !view.Waiting || view.Due != 1010 {
		t.Fatalf("Message(t1, m) = %+v/%v, want the accepted retry unchanged", view, ok)
	}
	if got := queue.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want the accepted writes to leave it at 3", got)
	}
	if got := queue.Summary(); got != (impl.Summary{Topics: 1, Live: 1, Waiting: 1, Scheduled: 1, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want one waiting message", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestStaleGenerationRejectedPerCall(t *testing.T) {
	queue := newRetryQueue(t)
	addTopic(t, queue, "t1")
	registerLadder(t, queue, 1, 10)
	registerLadder(t, queue, 2, 20)
	enqueueMessage(t, queue, "t1", "m")
	base := queue.Generation()
	if _, err := queue.Fail("t1", "m", base+1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("Fail with a generation that is not current = %v, want ErrStaleGeneration", err)
	}
	if view, ok := queue.Message("t1", "m"); !ok || view.Attempts != 0 || view.Waiting {
		t.Fatalf("Message(t1, m) after a rejected Fail = %+v/%v, want it untouched", view, ok)
	}
	failMessage(t, queue, "t1", "m")
	if _, err := queue.Advance(1010); err != nil {
		t.Fatalf("Advance(1010): %v", err)
	}
	if _, err := queue.Fail("t1", "m", base); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("Fail at the pre-advance generation = %v, want ErrStaleGeneration", err)
	}
	failMessage(t, queue, "t1", "m")
	if _, err := queue.Settle("t1", "m", base+1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("Settle at a stale generation = %v, want ErrStaleGeneration", err)
	}
	if _, err := queue.Settle("t1", "m", queue.Generation()); !errors.Is(err, impl.ErrNotDue) {
		t.Fatalf("Settle before the retry is due = %v, want ErrNotDue", err)
	}
	if _, err := queue.Advance(1030); err != nil {
		t.Fatalf("Advance(1030): %v", err)
	}
	settled := settleMessage(t, queue, "t1", "m")
	if settled.Attempts != 2 || settled.Revision != 5 {
		t.Fatalf("Settle(t1, m) = %+v, want two attempts at revision 5", settled)
	}
	if got := queue.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTopicLadderAndMessageLimits(t *testing.T) {
	cfg := impl.Config{MaxTopics: 1, MaxMessages: 3, MaxAttempts: 3, MaxLadderSteps: 2, MaxScan: 16}
	queue := impl.NewRetryBackoffDeadletter(cfg)
	addTopic(t, queue, "t1")
	if _, err := queue.AddTopic("t2"); !errors.Is(err, impl.ErrTopicLimit) {
		t.Fatalf("AddTopic past the topic budget = %v, want ErrTopicLimit", err)
	}
	registerLadder(t, queue, 1, 5)
	registerLadder(t, queue, 2, 10)
	if err := queue.RegisterLadder(3, 20); !errors.Is(err, impl.ErrLadderLimit) {
		t.Fatalf("RegisterLadder past the ladder budget = %v, want ErrLadderLimit", err)
	}
	enqueueMessage(t, queue, "t1", "m1")
	enqueueMessage(t, queue, "t1", "m2")
	enqueueMessage(t, queue, "t1", "m3")
	if _, err := queue.Enqueue("t1", "m4"); !errors.Is(err, impl.ErrMessageLimit) {
		t.Fatalf("Enqueue past the message budget = %v, want ErrMessageLimit", err)
	}
	settleMessage(t, queue, "t1", "m3")
	enqueueMessage(t, queue, "t1", "m4")
	if got := queue.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if got := queue.Summary(); got != (impl.Summary{Topics: 1, Live: 3, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want three live messages", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRetryDepthAndLadderAccount(t *testing.T) {
	queue := newRetryQueue(t)
	addTopic(t, queue, "t1")
	registerLadder(t, queue, 1, 10)
	registerLadder(t, queue, 2, 20)
	enqueueMessage(t, queue, "t1", "a")
	enqueueMessage(t, queue, "t1", "b")
	enqueueMessage(t, queue, "t1", "c")
	firstA := failMessage(t, queue, "t1", "a")
	if firstA.RetryDepth != 1 || firstA.Step != 1 {
		t.Fatalf("Fail(a) = %+v, want one waiting message on step 1", firstA)
	}
	firstB := failMessage(t, queue, "t1", "b")
	if firstB.RetryDepth != 2 {
		t.Fatalf("Fail(b) = %+v, want two waiting messages", firstB)
	}
	firstC := failMessage(t, queue, "t1", "c")
	if firstC.RetryDepth != 3 {
		t.Fatalf("Fail(c) = %+v, want three waiting messages", firstC)
	}
	if _, err := queue.Advance(1010); err != nil {
		t.Fatalf("Advance(1010): %v", err)
	}
	secondA := failMessage(t, queue, "t1", "a")
	if secondA.Attempts != 2 || secondA.Step != 2 || secondA.RetryDepth != 3 {
		t.Fatalf("second Fail(a) = %+v, want step 2 while three messages wait", secondA)
	}
	settledB := settleMessage(t, queue, "t1", "b")
	if settledB.RetryDepth != 2 {
		t.Fatalf("Settle(b) = %+v, want two waiting messages", settledB)
	}
	secondC := failMessage(t, queue, "t1", "c")
	if secondC.Attempts != 2 || secondC.Step != 2 || secondC.Due != 1030 {
		t.Fatalf("second Fail(c) = %+v, want the second step due at 1030", secondC)
	}
	ladder := queue.Ladder()
	if ladder[0].Scheduled != 3 || ladder[1].Scheduled != 2 {
		t.Fatalf("Ladder() = %+v, want three schedules on step 1 and two on step 2", ladder)
	}
	stats := queue.Stats()
	if stats.Failed != 5 || stats.Settled != 1 || stats.Enqueued != 3 || stats.Waiting != 2 || stats.Live != 2 {
		t.Fatalf("Stats() = %+v, want five failures and two waiting messages", stats)
	}
	if got := queue.Summary(); got != (impl.Summary{Topics: 1, Live: 2, Waiting: 2, Scheduled: 5, Revision: 10}) {
		t.Fatalf("Summary() = %+v, want the ladder account to match the attempts", got)
	}
	if got := queue.RetryDepth(); got != 2 {
		t.Fatalf("RetryDepth() = %d, want 2", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestMessageBudgetCountsDeadLetters(t *testing.T) {
	cfg := impl.Config{MaxTopics: 2, MaxMessages: 4, MaxAttempts: 2, MaxLadderSteps: 1, MaxScan: 16}
	queue := impl.NewRetryBackoffDeadletter(cfg)
	addTopic(t, queue, "t1")
	registerLadder(t, queue, 1, 5)
	for _, message := range []string{"a", "b", "c", "d"} {
		enqueueMessage(t, queue, "t1", message)
	}
	if _, err := queue.Enqueue("t1", "e"); !errors.Is(err, impl.ErrMessageLimit) {
		t.Fatalf("Enqueue past the message budget = %v, want ErrMessageLimit", err)
	}
	failMessage(t, queue, "t1", "a")
	if _, err := queue.Advance(1005); err != nil {
		t.Fatalf("Advance(1005): %v", err)
	}
	dead := failMessage(t, queue, "t1", "a")
	if !dead.Dead || dead.DeadDepth != 1 || dead.RetryDepth != 0 {
		t.Fatalf("second Fail(a) = %+v, want the message dead lettered", dead)
	}
	if _, err := queue.Enqueue("t1", "e"); !errors.Is(err, impl.ErrMessageLimit) {
		t.Fatalf("Enqueue while a dead letter is retained = %v, want ErrMessageLimit", err)
	}
	settleMessage(t, queue, "t1", "b")
	enqueueMessage(t, queue, "t1", "e")
	stats := queue.Stats()
	if stats.Enqueued != 5 || stats.Failed != 2 || stats.DeadLetters != 1 || stats.Settled != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want five admissions and one dead letter", stats)
	}
	summary := queue.Summary()
	if summary.Topics != 1 || summary.Live != 3 || summary.Dead != 1 || summary.Revision != 9 {
		t.Fatalf("Summary() = %+v, want three live and one dead message", summary)
	}
	if got := queue.DeadDepth(); got != 1 {
		t.Fatalf("DeadDepth() = %d, want 1", got)
	}
	if got := queue.RetryDepth(); got != 0 {
		t.Fatalf("RetryDepth() = %d, want 0", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsClockAndAttempts(t *testing.T) {
	source := newRetryQueue(t)
	addTopic(t, source, "t1")
	addTopic(t, source, "t2")
	registerLadder(t, source, 1, 10)
	registerLadder(t, source, 2, 20)
	registerLadder(t, source, 3, 40)
	enqueueMessage(t, source, "t1", "a")
	enqueueMessage(t, source, "t1", "b")
	enqueueMessage(t, source, "t2", "c")
	failMessage(t, source, "t1", "a")
	failMessage(t, source, "t1", "b")
	if _, err := source.Advance(1010); err != nil {
		t.Fatalf("Advance(1010): %v", err)
	}
	failMessage(t, source, "t1", "a")
	failMessage(t, source, "t2", "c")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewRetryBackoffDeadletter(impl.Config{
		MaxTopics: 9, MaxMessages: 90, MaxAttempts: 9, MaxLadderSteps: 9, MaxScan: 90,
	})
	wantNoRetryErr(t, fresh.Restore(data), "Restore")
	if got := fresh.Config(); got != testRetryConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testRetryConfig())
	}
	if got := fresh.Generation(); got != 9 {
		t.Fatalf("Generation() after restore = %d, want 9", got)
	}
	if got := fresh.Now(); got != 1010 {
		t.Fatalf("Now() after restore = %d, want 1010", got)
	}
	wantStrings(t, "Topics() after restore", fresh.Topics(), []string{"t1", "t2"})
	if view, ok := fresh.Message("t1", "a"); !ok || view != (impl.MessageView{
		Topic: "t1", Message: "a", Attempts: 2, Step: 2, Due: 1030, Waiting: true, Revision: 8,
	}) {
		t.Fatalf("Message(t1, a) after restore = %+v/%v, want the second step due at 1030", view, ok)
	}
	if view, ok := fresh.Message("t1", "b"); !ok || view.Attempts != 1 || view.Due != 1010 || view.Revision != 7 {
		t.Fatalf("Message(t1, b) after restore = %+v/%v, want the first step due at 1010", view, ok)
	}
	if view, ok := fresh.Message("t2", "c"); !ok || view.Attempts != 1 || view.Due != 1020 || view.Revision != 9 {
		t.Fatalf("Message(t2, c) after restore = %+v/%v, want the first step due at 1020", view, ok)
	}
	due := fresh.Due(1010)
	if len(due) != 1 || due[0].Message != "b" {
		t.Fatalf("Due(1010) after restore = %+v, want only b", due)
	}
	if got := fresh.RetryDepth(); got != 3 {
		t.Fatalf("RetryDepth() after restore = %d, want 3", got)
	}
	if got := fresh.DeadDepth(); got != 0 {
		t.Fatalf("DeadDepth() after restore = %d, want 0", got)
	}
	ladder := fresh.Ladder()
	if ladder[0].Scheduled != 3 || ladder[1].Scheduled != 1 || ladder[2].Scheduled != 0 {
		t.Fatalf("Ladder() after restore = %+v, want three schedules on step 1 and one on step 2", ladder)
	}
	if got := fresh.Summary(); got != (impl.Summary{Topics: 2, Live: 3, Waiting: 3, Scheduled: 4, Revision: 9}) {
		t.Fatalf("Summary() after restore = %+v, want three waiting messages", got)
	}
	stats := fresh.Stats()
	if stats.Enqueued != 3 || stats.Failed != 4 || stats.Restores != 1 || stats.Live != 3 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	if _, err := fresh.Advance(1030); err != nil {
		t.Fatalf("Advance(1030) after restore: %v", err)
	}
	final := failMessage(t, fresh, "t1", "a")
	if !final.Dead || final.Attempts != 3 || final.Revision != 10 {
		t.Fatalf("Fail(t1, a) after restore = %+v, want the third failure to dead letter at revision 10", final)
	}
	if got := fresh.DeadDepth(); got != 1 {
		t.Fatalf("DeadDepth() = %d, want 1", got)
	}
	if got := fresh.RetryDepth(); got != 2 {
		t.Fatalf("RetryDepth() = %d, want 2", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsBadPayloadAtomically(t *testing.T) {
	source := newRetryQueue(t)
	addTopic(t, source, "t1")
	registerLadder(t, source, 1, 10)
	enqueueMessage(t, source, "t1", "m")
	failMessage(t, source, "t1", "m")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newRetryQueue(t)
	wantNoRetryErr(t, fresh.Restore(data), "Restore")
	beforeSummary := fresh.Summary()
	beforeGeneration := fresh.Generation()
	beforeNow := fresh.Now()
	beforeMessage, _ := fresh.Message("t1", "m")
	for _, payload := range [][]byte{nil, []byte("not-a-retry-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore of a %d byte payload = %v, want ErrSnapshot", len(payload), err)
		}
		if got := fresh.Summary(); got != beforeSummary {
			t.Fatalf("Summary() after a rejected payload = %+v, want %+v", got, beforeSummary)
		}
		if got := fresh.Generation(); got != beforeGeneration {
			t.Fatalf("Generation() after a rejected payload = %d, want %d", got, beforeGeneration)
		}
		if got := fresh.Now(); got != beforeNow {
			t.Fatalf("Now() after a rejected payload = %d, want %d", got, beforeNow)
		}
		if got, ok := fresh.Message("t1", "m"); !ok || got != beforeMessage {
			t.Fatalf("Message(t1, m) after a rejected payload = %+v/%v, want %+v", got, ok, beforeMessage)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelEnqueuesOnDistinctMessages(t *testing.T) {
	queue := newRetryQueue(t)
	addTopic(t, queue, "t1")
	addTopic(t, queue, "t2")
	jobs := []struct {
		topic   string
		message string
	}{
		{"t1", "a1"},
		{"t1", "a2"},
		{"t1", "a3"},
		{"t2", "b1"},
		{"t2", "b2"},
		{"t2", "b3"},
	}
	var wg sync.WaitGroup
	receipts := make(chan impl.EnqueueReceipt, len(jobs))
	failures := make(chan error, len(jobs))
	for _, job := range jobs {
		wg.Add(1)
		go func(topic, message string) {
			defer wg.Done()
			receipt, err := queue.Enqueue(topic, message)
			if err != nil {
				failures <- err
				return
			}
			receipts <- receipt
		}(job.topic, job.message)
	}
	wg.Wait()
	close(failures)
	close(receipts)
	for err := range failures {
		t.Fatalf("Enqueue: %v", err)
	}
	seen := make(map[string]struct{}, len(jobs))
	for receipt := range receipts {
		key := receipt.Topic + "/" + receipt.Message
		if _, ok := seen[key]; ok {
			t.Fatalf("message %s was enqueued twice", key)
		}
		seen[key] = struct{}{}
	}
	if len(seen) != len(jobs) {
		t.Fatalf("enqueued %d distinct messages, want %d", len(seen), len(jobs))
	}
	stats := queue.Stats()
	if stats.Enqueued != 6 || stats.Live != 6 || stats.Rejected != 0 || stats.Revision != 8 {
		t.Fatalf("Stats() = %+v, want six admissions at revision 8", stats)
	}
	if got := queue.Summary(); got != (impl.Summary{Topics: 2, Live: 6, Revision: 8}) {
		t.Fatalf("Summary() = %+v, want six live messages", got)
	}
	if got := len(queue.Due(1000)); got != 6 {
		t.Fatalf("Due(1000) has %d messages, want 6", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
