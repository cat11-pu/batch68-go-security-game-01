package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-same-tick-batch-dispatch"
)

func testDispatchConfig() impl.Config {
	return impl.Config{
		MaxEvents:  8,
		MaxBatch:   3,
		MaxHorizon: 50,
		MaxScan:    16,
	}
}

func newDispatcher(t *testing.T) *impl.TickDispatcher {
	t.Helper()
	return impl.NewTickDispatcher(testDispatchConfig())
}

func scheduleEvent(t *testing.T, dispatcher *impl.TickDispatcher, event string, tick uint64) impl.ScheduleReceipt {
	t.Helper()
	receipt, err := dispatcher.Schedule(event, tick)
	if err != nil {
		t.Fatalf("Schedule(%s, %d): %v", event, tick, err)
	}
	checkDispatchScan(t, receipt.Scanned, dispatcher.Config().MaxScan)
	return receipt
}

func cancelEvent(t *testing.T, dispatcher *impl.TickDispatcher, event string) impl.CancelReceipt {
	t.Helper()
	receipt, err := dispatcher.Cancel(event)
	if err != nil {
		t.Fatalf("Cancel(%s): %v", event, err)
	}
	checkDispatchScan(t, receipt.Scanned, dispatcher.Config().MaxScan)
	return receipt
}

func advanceClock(t *testing.T, dispatcher *impl.TickDispatcher, tick uint64) impl.AdvanceReport {
	t.Helper()
	report, err := dispatcher.AdvanceTo(tick)
	if err != nil {
		t.Fatalf("AdvanceTo(%d): %v", tick, err)
	}
	checkDispatchScan(t, report.Scanned, dispatcher.Config().MaxScan)
	return report
}

func beginBatch(t *testing.T, dispatcher *impl.TickDispatcher) impl.BatchReceipt {
	t.Helper()
	receipt, err := dispatcher.BeginBatch()
	if err != nil {
		t.Fatalf("BeginBatch: %v", err)
	}
	checkDispatchScan(t, receipt.Scanned, dispatcher.Config().MaxScan)
	return receipt
}

func dispatchBatch(t *testing.T, dispatcher *impl.TickDispatcher) impl.DispatchReport {
	t.Helper()
	report, err := dispatcher.DispatchBatch()
	if err != nil {
		t.Fatalf("DispatchBatch: %v", err)
	}
	checkDispatchScan(t, report.Scanned, dispatcher.Config().MaxScan)
	return report
}

func abortBatch(t *testing.T, dispatcher *impl.TickDispatcher) impl.AbortReport {
	t.Helper()
	report, err := dispatcher.AbortBatch()
	if err != nil {
		t.Fatalf("AbortBatch: %v", err)
	}
	checkDispatchScan(t, report.Scanned, dispatcher.Config().MaxScan)
	return report
}

func sweepSettled(t *testing.T, dispatcher *impl.TickDispatcher) impl.SweepReport {
	t.Helper()
	report, err := dispatcher.Sweep()
	if err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if report.Scanned < 0 || report.Scanned > dispatcher.Config().MaxScan {
		t.Fatalf("sweep inspected %d entries, want at most %d", report.Scanned, dispatcher.Config().MaxScan)
	}
	return report
}

func checkDispatchScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantDispatchStrings(t *testing.T, what string, got, want []string) {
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

func TestNewDispatcherReportsEmptyState(t *testing.T) {
	dispatcher := impl.NewTickDispatcher(testDispatchConfig())
	if got := dispatcher.Config(); got != testDispatchConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testDispatchConfig())
	}
	if got := dispatcher.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := dispatcher.Now(); got != 1 {
		t.Fatalf("Now() = %d, want 1", got)
	}
	if got := dispatcher.DueCount(); got != 0 {
		t.Fatalf("DueCount() = %d, want 0", got)
	}
	if got := dispatcher.Events(); len(got) != 0 {
		t.Fatalf("Events() = %v, want none", got)
	}
	if got := dispatcher.Settled(); len(got) != 0 {
		t.Fatalf("Settled() = %v, want none", got)
	}
	if got := dispatcher.EventsAt(5); len(got) != 0 {
		t.Fatalf("EventsAt(5) = %v, want none", got)
	}
	if view, ok := dispatcher.Event("a"); ok || view.Event != "" {
		t.Fatalf("Event(a) = %+v/%v, want no row", view, ok)
	}
	if dispatcher.BatchOpen() {
		t.Fatalf("BatchOpen() = true, want no open batch")
	}
	if view, ok := dispatcher.CurrentBatch(); ok || view.Seq != 0 {
		t.Fatalf("CurrentBatch() = %+v/%v, want no batch", view, ok)
	}
	if got := dispatcher.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := dispatcher.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := dispatcher.LastSchedule(); got != (impl.ScheduleReceipt{}) {
		t.Fatalf("LastSchedule() = %+v, want zero", got)
	}
	if got := dispatcher.LastBatch(); got.Seq != 0 || got.Tick != 0 || len(got.Events) != 0 || got.Due != 0 || got.Scanned != 0 {
		t.Fatalf("LastBatch() = %+v, want zero", got)
	}
	if got := dispatcher.LastDispatch(); got.Seq != 0 || len(got.Fired) != 0 || len(got.Skipped) != 0 {
		t.Fatalf("LastDispatch() = %+v, want zero", got)
	}
	if got := dispatcher.LastSweep(); got.Settled != 0 || len(got.Dropped) != 0 || got.Events != 0 {
		t.Fatalf("LastSweep() = %+v, want zero", got)
	}
	if err := dispatcher.Validate(); err != nil {
		t.Fatalf("Validate() on an empty dispatcher: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	dispatcher := newDispatcher(t)
	scheduleEvent(t, dispatcher, "a", 5)
	scheduleEvent(t, dispatcher, "b", 7)
	before := dispatcher.Generation()
	tight := testDispatchConfig()
	tight.MaxEvents = 1
	if err := dispatcher.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the event count = %v, want ErrConfig", err)
	}
	tight = testDispatchConfig()
	tight.MaxBatch = 0
	if err := dispatcher.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no batch cap = %v, want ErrConfig", err)
	}
	tight = testDispatchConfig()
	tight.MaxHorizon = 0
	if err := dispatcher.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no horizon = %v, want ErrConfig", err)
	}
	tight = testDispatchConfig()
	tight.MaxScan = 0
	if err := dispatcher.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no scan budget = %v, want ErrConfig", err)
	}
	if got := dispatcher.Config(); got != testDispatchConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	if got := dispatcher.Generation(); got != before {
		t.Fatalf("Generation() after rejected configures = %d, want %d", got, before)
	}
	wide := impl.Config{
		MaxEvents:  10,
		MaxBatch:   4,
		MaxHorizon: 60,
		MaxScan:    24,
	}
	if err := dispatcher.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := dispatcher.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if got := dispatcher.Generation(); got != before {
		t.Fatalf("Generation() after an accepted configure = %d, want %d", got, before)
	}
	scheduleEvent(t, dispatcher, "c", 9)
	wantDispatchStrings(t, "Events()", dispatcher.Events(), []string{"a", "b", "c"})
	stats := dispatcher.Stats()
	if stats.Scheduled != 3 || stats.Rejected != 4 || stats.Revision != before+1 {
		t.Fatalf("Stats() = %+v, want three schedules and four rejections", stats)
	}
	if got := dispatcher.Generation(); got != before+1 {
		t.Fatalf("Generation() = %d, want %d", got, before+1)
	}
	if err := dispatcher.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScheduleIndexesEventsByTick(t *testing.T) {
	dispatcher := newDispatcher(t)
	first := scheduleEvent(t, dispatcher, "a", 5)
	if first.Event != "a" || first.Tick != 5 || first.Due != 0 {
		t.Fatalf("Schedule(a, 5) = %+v, want a future event", first)
	}
	if got := dispatcher.LastSchedule(); got != first {
		t.Fatalf("LastSchedule() = %+v, want %+v", got, first)
	}
	scheduleEvent(t, dispatcher, "b", 3)
	scheduleEvent(t, dispatcher, "c", 5)
	scheduleEvent(t, dispatcher, "d", 9)
	wantDispatchStrings(t, "Events()", dispatcher.Events(), []string{"a", "b", "c", "d"})
	wantDispatchStrings(t, "EventsAt(5)", dispatcher.EventsAt(5), []string{"a", "c"})
	wantDispatchStrings(t, "EventsAt(3)", dispatcher.EventsAt(3), []string{"b"})
	wantDispatchStrings(t, "EventsAt(4)", dispatcher.EventsAt(4), nil)
	if view, ok := dispatcher.Event("a"); !ok || view != (impl.EventView{Event: "a", Tick: 5, State: impl.EventScheduled, Batch: 0, Slot: 0}) {
		t.Fatalf("Event(a) = %+v/%v, want a scheduled row", view, ok)
	}
	if got := dispatcher.DueCount(); got != 0 {
		t.Fatalf("DueCount() = %d, want nothing due before the clock moves", got)
	}
	if _, err := dispatcher.Schedule("", 5); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Schedule with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := dispatcher.Schedule("zero", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Schedule on tick zero = %v, want ErrArgument", err)
	}
	if _, err := dispatcher.Schedule("a", 6); !errors.Is(err, impl.ErrDuplicateEvent) {
		t.Fatalf("repeated Schedule = %v, want ErrDuplicateEvent", err)
	}
	if _, err := dispatcher.Schedule("far", 52); !errors.Is(err, impl.ErrHorizon) {
		t.Fatalf("Schedule past the horizon = %v, want ErrHorizon", err)
	}
	stats := dispatcher.Stats()
	if stats.Scheduled != 4 || stats.Rejected != 4 || stats.Events != 4 {
		t.Fatalf("Stats() = %+v, want four events and four rejections", stats)
	}
	if got := dispatcher.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := dispatcher.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAdvanceCollectsDueEvents(t *testing.T) {
	dispatcher := newDispatcher(t)
	scheduleEvent(t, dispatcher, "a", 5)
	scheduleEvent(t, dispatcher, "b", 5)
	scheduleEvent(t, dispatcher, "c", 8)
	first := advanceClock(t, dispatcher, 5)
	if first.Tick != 5 || first.Previous != 1 || first.Due != 2 || first.Batches != 0 {
		t.Fatalf("AdvanceTo(5) = %+v, want two events due", first)
	}
	if got := dispatcher.DueCount(); got != 2 {
		t.Fatalf("DueCount() = %d, want 2", got)
	}
	wantDispatchStrings(t, "EventsAt(5)", dispatcher.EventsAt(5), []string{"a", "b"})
	if _, err := dispatcher.AdvanceTo(5); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("AdvanceTo to the current tick = %v, want ErrTickOrder", err)
	}
	if _, err := dispatcher.AdvanceTo(4); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("AdvanceTo backwards = %v, want ErrTickOrder", err)
	}
	if _, err := dispatcher.AdvanceTo(0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AdvanceTo tick zero = %v, want ErrArgument", err)
	}
	second := advanceClock(t, dispatcher, 8)
	if second.Due != 3 || second.Previous != 5 {
		t.Fatalf("AdvanceTo(8) = %+v, want three events due", second)
	}
	third := advanceClock(t, dispatcher, 9)
	if third.Due != 3 || third.Previous != 8 {
		t.Fatalf("AdvanceTo(9) = %+v, want the due set kept", third)
	}
	stats := dispatcher.Stats()
	if stats.Advances != 3 || stats.Rejected != 3 || stats.Due != 3 {
		t.Fatalf("Stats() = %+v, want three advances and three rejections", stats)
	}
	if got := dispatcher.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := dispatcher.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBeginBatchSolidifiesDueSet(t *testing.T) {
	dispatcher := newDispatcher(t)
	for _, event := range []string{"a", "b", "c", "d"} {
		scheduleEvent(t, dispatcher, event, 10)
	}
	advanceClock(t, dispatcher, 10)
	receipt := beginBatch(t, dispatcher)
	if receipt.Seq != 1 || receipt.Tick != 10 || receipt.Due != 1 {
		t.Fatalf("BeginBatch() = %+v, want the first batch over three of four due events", receipt)
	}
	wantDispatchStrings(t, "BeginBatch().Events", receipt.Events, []string{"a", "b", "c"})
	if got := dispatcher.LastBatch(); got.Seq != 1 || !slices.Equal(got.Events, []string{"a", "b", "c"}) {
		t.Fatalf("LastBatch() = %+v, want the accepted solidification", got)
	}
	if !dispatcher.BatchOpen() {
		t.Fatalf("BatchOpen() = false, want an open batch")
	}
	view, ok := dispatcher.CurrentBatch()
	if !ok || view.Seq != 1 || view.Tick != 10 || !view.Open || len(view.Skipped) != 0 {
		t.Fatalf("CurrentBatch() = %+v/%v, want the open batch", view, ok)
	}
	wantDispatchStrings(t, "CurrentBatch().Events", view.Events, []string{"a", "b", "c"})
	if got, _ := dispatcher.Event("a"); got != (impl.EventView{Event: "a", Tick: 10, State: impl.EventBatched, Batch: 1, Slot: 1}) {
		t.Fatalf("Event(a) = %+v, want the first slot", got)
	}
	if got, _ := dispatcher.Event("c"); got != (impl.EventView{Event: "c", Tick: 10, State: impl.EventBatched, Batch: 1, Slot: 3}) {
		t.Fatalf("Event(c) = %+v, want the third slot", got)
	}
	if got, _ := dispatcher.Event("d"); got != (impl.EventView{Event: "d", Tick: 10, State: impl.EventScheduled, Batch: 0, Slot: 0}) {
		t.Fatalf("Event(d) = %+v, want the event left for the next batch", got)
	}
	if got := dispatcher.DueCount(); got != 1 {
		t.Fatalf("DueCount() = %d, want one event left due", got)
	}
	if _, err := dispatcher.BeginBatch(); !errors.Is(err, impl.ErrBatchOpen) {
		t.Fatalf("repeated BeginBatch = %v, want ErrBatchOpen", err)
	}
	if _, err := dispatcher.AdvanceTo(11); !errors.Is(err, impl.ErrBatchOpen) {
		t.Fatalf("AdvanceTo while a batch is open = %v, want ErrBatchOpen", err)
	}
	if got := dispatcher.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if err := dispatcher.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDispatchBatchFiresInSlotOrder(t *testing.T) {
	dispatcher := newDispatcher(t)
	for _, event := range []string{"c", "a", "b"} {
		scheduleEvent(t, dispatcher, event, 10)
	}
	advanceClock(t, dispatcher, 10)
	beginBatch(t, dispatcher)
	report := dispatchBatch(t, dispatcher)
	if report.Seq != 1 || report.Tick != 10 || report.Due != 0 {
		t.Fatalf("DispatchBatch() = %+v, want the first batch fired at tick 10", report)
	}
	wantDispatchStrings(t, "DispatchBatch().Fired", report.Fired, []string{"a", "b", "c"})
	wantDispatchStrings(t, "DispatchBatch().Skipped", report.Skipped, nil)
	if got := dispatcher.LastDispatch(); got.Seq != 1 || !slices.Equal(got.Fired, []string{"a", "b", "c"}) {
		t.Fatalf("LastDispatch() = %+v, want the accepted dispatch", got)
	}
	if dispatcher.BatchOpen() {
		t.Fatalf("BatchOpen() = true, want the batch closed")
	}
	if _, ok := dispatcher.CurrentBatch(); ok {
		t.Fatalf("CurrentBatch() decided to keep a closed batch")
	}
	wantDispatchStrings(t, "Events() after the dispatch", dispatcher.Events(), nil)
	wantDispatchStrings(t, "Settled()", dispatcher.Settled(), []string{"a", "b", "c"})
	if got, ok := dispatcher.Event("a"); !ok || got != (impl.EventView{Event: "a", Tick: 10, State: impl.EventFired, Batch: 1, Slot: 1}) {
		t.Fatalf("Event(a) = %+v/%v, want the fired slot", got, ok)
	}
	if _, err := dispatcher.DispatchBatch(); !errors.Is(err, impl.ErrNoBatch) {
		t.Fatalf("repeated DispatchBatch = %v, want ErrNoBatch", err)
	}
	if got := dispatcher.Summary(); got != (impl.Summary{Events: 0, Settled: 3, Due: 0, Batch: 1, Open: false, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want three settled rows over one batch", got)
	}
	stats := dispatcher.Stats()
	if stats.Fired != 3 || stats.Dispatched != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want three fired events and one rejection", stats)
	}
	if got := dispatcher.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := dispatcher.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAbortBatchReturnsEventsToDueSet(t *testing.T) {
	dispatcher := newDispatcher(t)
	scheduleEvent(t, dispatcher, "a", 10)
	scheduleEvent(t, dispatcher, "b", 10)
	scheduleEvent(t, dispatcher, "c", 10)
	advanceClock(t, dispatcher, 10)
	cancelled := cancelEvent(t, dispatcher, "b")
	if cancelled.Event != "b" || cancelled.State != impl.EventCancelled || cancelled.Batch != 0 || cancelled.Slot != 0 || cancelled.Skipped {
		t.Fatalf("Cancel(b) = %+v, want a scheduled event settled before any batch", cancelled)
	}
	wantDispatchStrings(t, "Events() after the cancel", dispatcher.Events(), []string{"a", "c"})
	wantDispatchStrings(t, "Settled() after the cancel", dispatcher.Settled(), []string{"b"})
	receipt := beginBatch(t, dispatcher)
	if receipt.Seq != 1 || receipt.Due != 0 {
		t.Fatalf("BeginBatch() = %+v, want the two remaining due events", receipt)
	}
	wantDispatchStrings(t, "BeginBatch().Events", receipt.Events, []string{"a", "c"})
	report := abortBatch(t, dispatcher)
	if report.Seq != 1 || report.Tick != 10 || report.Due != 2 {
		t.Fatalf("AbortBatch() = %+v, want two events returned to the due set", report)
	}
	wantDispatchStrings(t, "AbortBatch().Released", report.Released, []string{"a", "c"})
	if dispatcher.BatchOpen() {
		t.Fatalf("BatchOpen() = true, want the batch closed")
	}
	if got, _ := dispatcher.Event("a"); got != (impl.EventView{Event: "a", Tick: 10, State: impl.EventScheduled, Batch: 0, Slot: 0}) {
		t.Fatalf("Event(a) = %+v, want it scheduled again", got)
	}
	wantDispatchStrings(t, "Events()", dispatcher.Events(), []string{"a", "c"})
	if got := dispatcher.DueCount(); got != 2 {
		t.Fatalf("DueCount() = %d, want 2", got)
	}
	again := beginBatch(t, dispatcher)
	if again.Seq != 2 {
		t.Fatalf("BeginBatch() = %+v, want the second batch sequence", again)
	}
	wantDispatchStrings(t, "BeginBatch().Events", again.Events, []string{"a", "c"})
	abortBatch(t, dispatcher)
	if _, err := dispatcher.DispatchBatch(); !errors.Is(err, impl.ErrNoBatch) {
		t.Fatalf("DispatchBatch after an abort = %v, want ErrNoBatch", err)
	}
	if got := dispatcher.Summary(); got != (impl.Summary{Events: 2, Settled: 1, Due: 2, Batch: 2, Open: false, Revision: 9}) {
		t.Fatalf("Summary() = %+v, want two due events, one settled row and two aborted batches", got)
	}
	stats := dispatcher.Stats()
	if stats.Aborted != 2 || stats.Dispatched != 0 || stats.Cancelled != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want two aborts, one cancel and one rejection", stats)
	}
	if err := dispatcher.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSchedules(t *testing.T) {
	dispatcher := newDispatcher(t)
	if _, err := dispatcher.Schedule("", 5); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Schedule with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := dispatcher.Schedule("zero", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Schedule on tick zero = %v, want ErrArgument", err)
	}
	if _, err := dispatcher.Schedule("far", 52); !errors.Is(err, impl.ErrHorizon) {
		t.Fatalf("Schedule past the horizon = %v, want ErrHorizon", err)
	}
	scheduleEvent(t, dispatcher, "a", 5)
	if _, err := dispatcher.Schedule("a", 5); !errors.Is(err, impl.ErrDuplicateEvent) {
		t.Fatalf("repeated Schedule = %v, want ErrDuplicateEvent", err)
	}
	scheduleEvent(t, dispatcher, "b", 5)
	advanceClock(t, dispatcher, 5)
	if _, err := dispatcher.Schedule("c", 4); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("Schedule in the past = %v, want ErrTickOrder", err)
	}
	scheduleEvent(t, dispatcher, "d", 5)
	wantDispatchStrings(t, "Events()", dispatcher.Events(), []string{"a", "b", "d"})
	stats := dispatcher.Stats()
	if stats.Scheduled != 3 || stats.Rejected != 5 || stats.Advances != 1 {
		t.Fatalf("Stats() = %+v, want three schedules and five rejections", stats)
	}
	if err := dispatcher.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBatchOperationsInWrongOrder(t *testing.T) {
	dispatcher := newDispatcher(t)
	if _, err := dispatcher.DispatchBatch(); !errors.Is(err, impl.ErrNoBatch) {
		t.Fatalf("DispatchBatch without a batch = %v, want ErrNoBatch", err)
	}
	if _, err := dispatcher.AbortBatch(); !errors.Is(err, impl.ErrNoBatch) {
		t.Fatalf("AbortBatch without a batch = %v, want ErrNoBatch", err)
	}
	if _, ok := dispatcher.CurrentBatch(); ok {
		t.Fatalf("CurrentBatch() = open, want none")
	}
	scheduleEvent(t, dispatcher, "a", 3)
	advanceClock(t, dispatcher, 3)
	beginBatch(t, dispatcher)
	if _, err := dispatcher.BeginBatch(); !errors.Is(err, impl.ErrBatchOpen) {
		t.Fatalf("repeated BeginBatch = %v, want ErrBatchOpen", err)
	}
	if _, err := dispatcher.AdvanceTo(5); !errors.Is(err, impl.ErrBatchOpen) {
		t.Fatalf("AdvanceTo while a batch is open = %v, want ErrBatchOpen", err)
	}
	if err := dispatcher.Configure(testDispatchConfig()); !errors.Is(err, impl.ErrBatchOpen) {
		t.Fatalf("Configure while a batch is open = %v, want ErrBatchOpen", err)
	}
	report := dispatchBatch(t, dispatcher)
	wantDispatchStrings(t, "DispatchBatch().Fired", report.Fired, []string{"a"})
	if _, err := dispatcher.DispatchBatch(); !errors.Is(err, impl.ErrNoBatch) {
		t.Fatalf("repeated DispatchBatch = %v, want ErrNoBatch", err)
	}
	stats := dispatcher.Stats()
	if stats.Rejected != 6 || stats.Dispatched != 1 {
		t.Fatalf("Stats() = %+v, want one dispatch and six rejections", stats)
	}
	if err := dispatcher.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectAdvanceAndConfigureBounds(t *testing.T) {
	dispatcher := newDispatcher(t)
	scheduleEvent(t, dispatcher, "a", 4)
	scheduleEvent(t, dispatcher, "b", 4)
	zero := impl.Config{}
	if err := dispatcher.Configure(zero); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	tight := testDispatchConfig()
	tight.MaxEvents = 1
	if err := dispatcher.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the event count = %v, want ErrConfig", err)
	}
	tight = testDispatchConfig()
	tight.MaxBatch = -1
	if err := dispatcher.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative batch cap = %v, want ErrConfig", err)
	}
	tight = testDispatchConfig()
	tight.MaxScan = 0
	if err := dispatcher.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no scan budget = %v, want ErrConfig", err)
	}
	if got := dispatcher.Config(); got != testDispatchConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	if _, err := dispatcher.AdvanceTo(0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AdvanceTo tick zero = %v, want ErrArgument", err)
	}
	advanceClock(t, dispatcher, 4)
	if _, err := dispatcher.AdvanceTo(4); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("AdvanceTo to the current tick = %v, want ErrTickOrder", err)
	}
	if _, err := dispatcher.AdvanceTo(3); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("AdvanceTo backwards = %v, want ErrTickOrder", err)
	}
	if got := dispatcher.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want rejected calls to leave it at 3", got)
	}
	stats := dispatcher.Stats()
	if stats.Rejected != 7 || stats.Advances != 1 {
		t.Fatalf("Stats() = %+v, want one advance and seven rejections", stats)
	}
	if err := dispatcher.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEventQuotaAndBatchCap(t *testing.T) {
	cfg := impl.Config{
		MaxEvents:  3,
		MaxBatch:   2,
		MaxHorizon: 20,
		MaxScan:    8,
	}
	dispatcher := impl.NewTickDispatcher(cfg)
	scheduleEvent(t, dispatcher, "a", 5)
	scheduleEvent(t, dispatcher, "b", 5)
	scheduleEvent(t, dispatcher, "c", 5)
	if _, err := dispatcher.Schedule("d", 5); !errors.Is(err, impl.ErrEventLimit) {
		t.Fatalf("Schedule past the event cap = %v, want ErrEventLimit", err)
	}
	advanceClock(t, dispatcher, 5)
	first := beginBatch(t, dispatcher)
	if first.Seq != 1 || first.Due != 1 {
		t.Fatalf("BeginBatch() = %+v, want two of three due events in the first batch", first)
	}
	wantDispatchStrings(t, "BeginBatch().Events", first.Events, []string{"a", "b"})
	dispatchBatch(t, dispatcher)
	second := beginBatch(t, dispatcher)
	if second.Seq != 2 || second.Due != 0 {
		t.Fatalf("BeginBatch() = %+v, want the remaining event in the second batch", second)
	}
	wantDispatchStrings(t, "BeginBatch().Events", second.Events, []string{"c"})
	dispatchBatch(t, dispatcher)
	if _, err := dispatcher.BeginBatch(); !errors.Is(err, impl.ErrNoDue) {
		t.Fatalf("BeginBatch with nothing due = %v, want ErrNoDue", err)
	}
	if got := dispatcher.Summary(); got != (impl.Summary{Events: 0, Settled: 3, Due: 0, Batch: 2, Open: false, Revision: 8}) {
		t.Fatalf("Summary() = %+v, want three settled rows over two batches", got)
	}
	stats := dispatcher.Stats()
	if stats.Rejected != 2 || stats.Fired != 3 || stats.Dispatched != 2 {
		t.Fatalf("Stats() = %+v, want three fired events and two rejections", stats)
	}
	if err := dispatcher.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanBudgetOnBatchOperations(t *testing.T) {
	dispatcher := impl.NewTickDispatcher(impl.Config{
		MaxEvents:  8,
		MaxBatch:   3,
		MaxHorizon: 50,
		MaxScan:    16,
	})
	for _, event := range []string{"p0", "p1", "p2", "p3", "p4", "p5"} {
		scheduleEvent(t, dispatcher, event, 10)
	}
	advanceClock(t, dispatcher, 10)
	beginBatch(t, dispatcher)
	abortBatch(t, dispatcher)
	beginBatch(t, dispatcher)
	dispatchBatch(t, dispatcher)
	report := sweepSettled(t, dispatcher)
	if report.Settled != 3 || report.Events != 3 {
		t.Fatalf("Sweep() = %+v, want three settled rows dropped", report)
	}
	wantDispatchStrings(t, "Sweep().Dropped", report.Dropped, []string{"p0", "p1", "p2"})
	if got := dispatcher.Stats().Scanned; got < 1 || got > 16 {
		t.Fatalf("Stats().Scanned = %d, want between 1 and 16", got)
	}
	wantDispatchStrings(t, "Events() after the sweep", dispatcher.Events(), []string{"p3", "p4", "p5"})
	if got := dispatcher.Summary(); got.Events != 3 || got.Settled != 0 || got.Due != 3 {
		t.Fatalf("Summary() = %+v, want three live due events and no settled rows", got)
	}
	if err := dispatcher.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsDispatcher(t *testing.T) {
	source := newDispatcher(t)
	scheduleEvent(t, source, "a", 5)
	scheduleEvent(t, source, "b", 5)
	scheduleEvent(t, source, "c", 9)
	advanceClock(t, source, 5)
	beginBatch(t, source)
	dispatchBatch(t, source)
	scheduleEvent(t, source, "d", 9)
	advanceClock(t, source, 9)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewTickDispatcher(impl.Config{
		MaxEvents:  12,
		MaxBatch:   4,
		MaxHorizon: 80,
		MaxScan:    32,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testDispatchConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Now(); got != 9 {
		t.Fatalf("Now() after restore = %d, want 9", got)
	}
	if got := fresh.Generation(); got != source.Generation() {
		t.Fatalf("Generation() after restore = %d, want %d", got, source.Generation())
	}
	wantDispatchStrings(t, "Events() after restore", fresh.Events(), []string{"c", "d"})
	wantDispatchStrings(t, "Settled() after restore", fresh.Settled(), []string{"a", "b"})
	if got := fresh.DueCount(); got != 2 {
		t.Fatalf("DueCount() after restore = %d, want 2", got)
	}
	if got, ok := fresh.Event("a"); !ok || got != (impl.EventView{Event: "a", Tick: 5, State: impl.EventFired, Batch: 1, Slot: 1}) {
		t.Fatalf("Event(a) after restore = %+v/%v, want the fired first slot", got, ok)
	}
	receipt := beginBatch(t, fresh)
	if receipt.Seq != 2 {
		t.Fatalf("BeginBatch() = %+v, want the second batch sequence", receipt)
	}
	wantDispatchStrings(t, "BeginBatch().Events", receipt.Events, []string{"c", "d"})
	report := dispatchBatch(t, fresh)
	wantDispatchStrings(t, "DispatchBatch().Fired", report.Fired, []string{"c", "d"})
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayloads(t *testing.T) {
	dispatcher := newDispatcher(t)
	scheduleEvent(t, dispatcher, "a", 5)
	scheduleEvent(t, dispatcher, "b", 5)
	advanceClock(t, dispatcher, 5)
	data, err := dispatcher.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	before := dispatcher.Generation()
	for i, payload := range [][]byte{nil, []byte("not-a-dispatch-snapshot"), data[:len(data)/2]} {
		if err := dispatcher.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := dispatcher.Generation(); got != before {
			t.Fatalf("Generation() after rejected payload %d = %d, want %d", i, got, before)
		}
		wantDispatchStrings(t, "Events() after a rejected payload", dispatcher.Events(), []string{"a", "b"})
		if got := dispatcher.DueCount(); got != 2 {
			t.Fatalf("DueCount() after rejected payload %d = %d, want the due set unchanged", i, got)
		}
		if got := dispatcher.Stats().Restores; got != 0 {
			t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
		}
	}
	if err := dispatcher.Restore(data); err != nil {
		t.Fatalf("Restore of the self-produced payload: %v", err)
	}
	if got := dispatcher.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if got := dispatcher.Now(); got != 5 {
		t.Fatalf("Now() after restore = %d, want 5", got)
	}
	beginBatch(t, dispatcher)
	report := dispatchBatch(t, dispatcher)
	wantDispatchStrings(t, "DispatchBatch().Fired", report.Fired, []string{"a", "b"})
	if err := dispatcher.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelSchedulesOnDistinctEvents(t *testing.T) {
	dispatcher := impl.NewTickDispatcher(impl.Config{
		MaxEvents:  8,
		MaxBatch:   3,
		MaxHorizon: 50,
		MaxScan:    16,
	})
	type job struct {
		event string
		tick  uint64
	}
	jobs := []job{
		{"p0", 2},
		{"p1", 3},
		{"p2", 3},
		{"p3", 4},
		{"p4", 5},
		{"p5", 6},
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(jobs))
	for _, item := range jobs {
		wg.Add(1)
		go func(event string, tick uint64) {
			defer wg.Done()
			if _, err := dispatcher.Schedule(event, tick); err != nil {
				failures <- err
			}
		}(item.event, item.tick)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Schedule: %v", err)
	}
	wantDispatchStrings(t, "Events()", dispatcher.Events(), []string{"p0", "p1", "p2", "p3", "p4", "p5"})
	wantDispatchStrings(t, "EventsAt(3)", dispatcher.EventsAt(3), []string{"p1", "p2"})
	stats := dispatcher.Stats()
	if stats.Scheduled != 6 || stats.Rejected != 0 || stats.Events != 6 || stats.Due != 0 {
		t.Fatalf("Stats() = %+v, want six scheduled events over distinct keys", stats)
	}
	if got := dispatcher.Summary(); got != (impl.Summary{Events: 6, Settled: 0, Due: 0, Batch: 0, Open: false, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want six live events", got)
	}
	if err := dispatcher.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
