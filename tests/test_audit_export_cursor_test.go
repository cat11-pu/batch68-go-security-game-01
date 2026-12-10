package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-audit-export-cursor"
)

func exportTestConfig(span, retain, maxEvents, maxCursors, maxActiveExports, maxPageSize int) impl.Config {
	return impl.Config{
		SegmentSpan:      span,
		RetainSegments:   retain,
		MaxEvents:        maxEvents,
		MaxCursors:       maxCursors,
		MaxActiveExports: maxActiveExports,
		MaxPageSize:      maxPageSize,
	}
}

func mustAppendEvent(t *testing.T, ledger *impl.AuditExportLedger, payload string) impl.EventStamp {
	t.Helper()
	stamp, err := ledger.Append(payload)
	if err != nil {
		t.Fatalf("Append(%q) failed: %v", payload, err)
	}
	return stamp
}

func mustCreateCursor(t *testing.T, ledger *impl.AuditExportLedger, name string) impl.CursorStamp {
	t.Helper()
	stamp, err := ledger.CreateCursor(name)
	if err != nil {
		t.Fatalf("CreateCursor(%q) failed: %v", name, err)
	}
	return stamp
}

func mustBeginExport(t *testing.T, ledger *impl.AuditExportLedger, cursor string, pageSize int) impl.ExportSummary {
	t.Helper()
	summary, err := ledger.BeginExport(cursor, pageSize)
	if err != nil {
		t.Fatalf("BeginExport(%q, %d) failed: %v", cursor, pageSize, err)
	}
	return summary
}

func eventPayloads(events []impl.Event) []string {
	payloads := make([]string, 0, len(events))
	for _, event := range events {
		payloads = append(payloads, event.Payload)
	}
	return payloads
}

func TestConstructorNormalizesZeroConfig(t *testing.T) {
	ledger := impl.NewAuditExportLedger(impl.Config{})
	want := impl.Config{
		SegmentSpan:      1024,
		RetainSegments:   16,
		MaxEvents:        200000,
		MaxCursors:       4096,
		MaxActiveExports: 1024,
		MaxPageSize:      500,
	}
	if got := ledger.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if got := ledger.Capacity(); got != impl.DefaultMaxEvents {
		t.Fatalf("Capacity() = %d, want %d", got, impl.DefaultMaxEvents)
	}
	if err := ledger.Configure(exportTestConfig(4, 2, 12, 4, 2, 2)); err != nil {
		t.Fatalf("Configure() = %v, want nil", err)
	}
}

func TestConfigureRejectsMalformedBounds(t *testing.T) {
	ledger := impl.NewAuditExportLedger(exportTestConfig(4, 2, 12, 4, 2, 2))
	cases := []impl.Config{
		exportTestConfig(0, 2, 12, 4, 2, 2),
		exportTestConfig(impl.MaxSegmentSpan+1, 2, 12, 4, 2, 2),
		exportTestConfig(4, 1, 12, 4, 2, 2),
		exportTestConfig(4, impl.MaxRetainSegments+1, 12, 4, 2, 2),
		exportTestConfig(8, 2, 4, 4, 2, 2),
		exportTestConfig(4, 2, impl.MaxEventCeiling+1, 4, 2, 2),
		exportTestConfig(4, 2, 12, 0, 2, 2),
		exportTestConfig(4, 2, 12, 4, 0, 2),
		exportTestConfig(4, 2, 12, 4, 2, 0),
	}
	for _, cfg := range cases {
		if err := ledger.Configure(cfg); !errors.Is(err, impl.ErrBadConfig) {
			t.Fatalf("Configure(%+v) = %v, want %v", cfg, err, impl.ErrBadConfig)
		}
	}
}

func TestConfigureRejectsEventCeilingBelowUsage(t *testing.T) {
	ledger := impl.NewAuditExportLedger(exportTestConfig(2, 4, 8, 4, 2, 4))
	for i := 1; i <= 4; i++ {
		mustAppendEvent(t, ledger, fmt.Sprintf("event-%d", i))
	}
	if err := ledger.Configure(exportTestConfig(2, 4, 2, 4, 2, 4)); !errors.Is(err, impl.ErrBudgetBelowUsage) {
		t.Fatalf("Configure(ceiling below usage) = %v, want %v", err, impl.ErrBudgetBelowUsage)
	}
	if got := ledger.Capacity(); got != 8 {
		t.Fatalf("Capacity() after rejected Configure = %d, want 8", got)
	}
}

func TestAppendAssignsContiguousSequences(t *testing.T) {
	ledger := impl.NewAuditExportLedger(exportTestConfig(2, 4, 10, 4, 2, 4))
	first := mustAppendEvent(t, ledger, "alpha")
	second := mustAppendEvent(t, ledger, "beta")
	third := mustAppendEvent(t, ledger, "gamma")
	if first.Sequence != 1 || first.Segment != 1 || first.Retired != 0 {
		t.Fatalf("first stamp = %+v, want sequence 1 in segment 1", first)
	}
	if second.Sequence != 2 || second.Segment != 1 {
		t.Fatalf("second stamp = %+v, want sequence 2 in segment 1", second)
	}
	if third.Sequence != 3 || third.Segment != 2 {
		t.Fatalf("third stamp = %+v, want sequence 3 in segment 2", third)
	}

	event, err := ledger.Event(2)
	if err != nil || event.Sequence != 2 || event.Payload != "beta" {
		t.Fatalf("Event(2) = %+v/%v, want beta", event, err)
	}
	if got := ledger.OldestSequence(); got != 1 {
		t.Fatalf("OldestSequence() = %d, want 1", got)
	}
	if got := ledger.LatestSequence(); got != 3 {
		t.Fatalf("LatestSequence() = %d, want 3", got)
	}
	if got := ledger.EventCount(); got != 3 {
		t.Fatalf("EventCount() = %d, want 3", got)
	}
	if _, err := ledger.Append(""); !errors.Is(err, impl.ErrInvalidEvent) {
		t.Fatalf("Append(empty) = %v, want %v", err, impl.ErrInvalidEvent)
	}
	stats := ledger.Stats()
	if stats.Appended != 3 || stats.Live != 3 || stats.Rejected != 1 || stats.LatestSequence != 3 {
		t.Fatalf("stats = %+v, want three events and one rejection", stats)
	}
}

func TestRetentionRetiresOldestSegment(t *testing.T) {
	ledger := impl.NewAuditExportLedger(exportTestConfig(2, 2, 10, 4, 2, 4))
	for i := 1; i <= 5; i++ {
		stamp := mustAppendEvent(t, ledger, fmt.Sprintf("event-%d", i))
		if stamp.Retired != 0 {
			t.Fatalf("append %d retired %d events, want 0", i, stamp.Retired)
		}
	}
	last := mustAppendEvent(t, ledger, "event-6")
	if last.Sequence != 6 || last.Segment != 3 || last.Retired != 2 {
		t.Fatalf("sixth stamp = %+v, want sequence 6 sealing segment 3 and retiring two events", last)
	}
	if got := ledger.OldestSequence(); got != 3 {
		t.Fatalf("OldestSequence() = %d, want 3", got)
	}
	if _, err := ledger.Event(1); !errors.Is(err, impl.ErrEventUnknown) {
		t.Fatalf("Event(1) = %v, want %v", err, impl.ErrEventUnknown)
	}
	if event, err := ledger.Event(3); err != nil || event.Payload != "event-3" {
		t.Fatalf("Event(3) = %+v/%v, want event-3", event, err)
	}
	if got := ledger.EventCount(); got != 4 {
		t.Fatalf("EventCount() = %d, want four retained events", got)
	}
	stats := ledger.Stats()
	if stats.Appended != 6 || stats.Retired != 2 || stats.Live != 4 {
		t.Fatalf("stats = %+v, want six appends and two retired events", stats)
	}
}

func TestAppendBatchIsAllOrNothing(t *testing.T) {
	ledger := impl.NewAuditExportLedger(exportTestConfig(2, 4, 10, 4, 2, 4))
	if _, err := ledger.AppendBatch([]string{"alpha", "", "beta"}); !errors.Is(err, impl.ErrInvalidEvent) {
		t.Fatalf("AppendBatch(with empty payload) = %v, want %v", err, impl.ErrInvalidEvent)
	}
	if _, err := ledger.AppendBatch(nil); !errors.Is(err, impl.ErrInvalidEvent) {
		t.Fatalf("AppendBatch(nil) = %v, want %v", err, impl.ErrInvalidEvent)
	}
	if got := ledger.LatestSequence(); got != 0 {
		t.Fatalf("LatestSequence() after rejected batches = %d, want 0", got)
	}
	batch, err := ledger.AppendBatch([]string{"alpha", "beta", "gamma"})
	if err != nil {
		t.Fatalf("AppendBatch(valid) failed: %v", err)
	}
	if batch.Applied != 3 || batch.Retired != 0 || batch.FirstSequence != 1 || batch.LastSequence != 3 {
		t.Fatalf("batch = %+v, want three events from sequence 1 to 3", batch)
	}
	if got := ledger.EventCount(); got != 3 {
		t.Fatalf("EventCount() = %d, want 3", got)
	}
	stats := ledger.Stats()
	if stats.Appended != 3 || stats.Rejected != 2 {
		t.Fatalf("stats = %+v, want three appended and two rejected batches", stats)
	}
}

func TestCursorStartsAtLatestAndAdvances(t *testing.T) {
	ledger := impl.NewAuditExportLedger(exportTestConfig(4, 4, 32, 8, 2, 4))
	for i := 1; i <= 4; i++ {
		mustAppendEvent(t, ledger, fmt.Sprintf("event-%d", i))
	}
	cursor := mustCreateCursor(t, ledger, "audit-a")
	if cursor.Name != "audit-a" || cursor.Position != 4 || cursor.Pages != 0 || cursor.Exported != 0 || cursor.ActiveExports != 0 {
		t.Fatalf("cursor = %+v, want a fresh cursor at position 4", cursor)
	}
	for i := 5; i <= 7; i++ {
		mustAppendEvent(t, ledger, fmt.Sprintf("event-%d", i))
	}

	advance, err := ledger.AdvanceCursor("audit-a", 4, 2)
	if err != nil {
		t.Fatalf("AdvanceCursor() failed: %v", err)
	}
	if advance.From != 4 || advance.To != 6 || advance.Advanced != 2 {
		t.Fatalf("advance = %+v, want 4 to 6", advance)
	}
	report, err := ledger.CursorReport("audit-a")
	if err != nil || report.Position != 6 || report.Pages != 0 || report.Exported != 0 {
		t.Fatalf("CursorReport() = %+v/%v, want position 6", report, err)
	}
	if _, err := ledger.AdvanceCursor("audit-a", 4, 1); !errors.Is(err, impl.ErrCursorConflict) {
		t.Fatalf("AdvanceCursor(stale) = %v, want %v", err, impl.ErrCursorConflict)
	}
	stats := ledger.Stats()
	if stats.Advances != 1 || stats.Cursors != 1 || stats.Live != 7 {
		t.Fatalf("stats = %+v, want one advance over seven events", stats)
	}
}

func TestAdvanceRejectsBeyondLatest(t *testing.T) {
	ledger := impl.NewAuditExportLedger(exportTestConfig(4, 4, 32, 8, 2, 4))
	mustAppendEvent(t, ledger, "event-1")
	mustAppendEvent(t, ledger, "event-2")
	mustCreateCursor(t, ledger, "audit-a")

	if _, err := ledger.AdvanceCursor("audit-a", 2, 5); !errors.Is(err, impl.ErrPositionAhead) {
		t.Fatalf("AdvanceCursor(beyond latest) = %v, want %v", err, impl.ErrPositionAhead)
	}
	if _, err := ledger.AdvanceCursor("audit-a", 2, 0); !errors.Is(err, impl.ErrInvalidAdvance) {
		t.Fatalf("AdvanceCursor(zero count) = %v, want %v", err, impl.ErrInvalidAdvance)
	}
	if _, err := ledger.AdvanceCursor("missing", 2, 1); !errors.Is(err, impl.ErrCursorUnknown) {
		t.Fatalf("AdvanceCursor(unknown) = %v, want %v", err, impl.ErrCursorUnknown)
	}
	report, err := ledger.CursorReport("audit-a")
	if err != nil || report.Position != 2 {
		t.Fatalf("CursorReport() = %+v/%v, want position 2 kept", report, err)
	}
}

func TestPeekEventsDoesNotAdvance(t *testing.T) {
	ledger := impl.NewAuditExportLedger(exportTestConfig(4, 4, 32, 8, 2, 4))
	for i := 1; i <= 5; i++ {
		mustAppendEvent(t, ledger, fmt.Sprintf("event-%d", i))
	}
	mustCreateCursor(t, ledger, "audit-a")
	for i := 6; i <= 8; i++ {
		mustAppendEvent(t, ledger, fmt.Sprintf("event-%d", i))
	}

	page, err := ledger.PeekEvents("audit-a", 2)
	if err != nil {
		t.Fatalf("PeekEvents() failed: %v", err)
	}
	if got := eventPayloads(page.Events); len(got) != 2 || got[0] != "event-6" || got[1] != "event-7" {
		t.Fatalf("PeekEvents() = %v, want event-6 and event-7", got)
	}
	if page.Position != 5 || page.Done {
		t.Fatalf("page = %+v, want position 5 with more events available", page)
	}
	report, err := ledger.CursorReport("audit-a")
	if err != nil || report.Position != 5 {
		t.Fatalf("cursor after peek = %+v/%v, want position 5", report, err)
	}

	all, err := ledger.PeekEvents("audit-a", 10)
	if err != nil || len(all.Events) != 3 || !all.Done {
		t.Fatalf("PeekEvents(all) = %+v/%v, want three events and done", all, err)
	}
	if _, err := ledger.AdvanceCursor("audit-a", 5, 3); err != nil {
		t.Fatalf("AdvanceCursor() failed: %v", err)
	}
	empty, err := ledger.PeekEvents("audit-a", 10)
	if err != nil || len(empty.Events) != 0 || !empty.Done || empty.Position != 8 {
		t.Fatalf("PeekEvents(after advance) = %+v/%v, want an empty done page at position 8", empty, err)
	}
	if zero, err := ledger.PeekEvents("audit-a", 0); err != nil || len(zero.Events) != 0 || !zero.Done {
		t.Fatalf("PeekEvents(0) = %+v/%v, want an empty done page", zero, err)
	}
}

func TestExportPagesAdvanceCursor(t *testing.T) {
	ledger := impl.NewAuditExportLedger(exportTestConfig(4, 4, 32, 8, 2, 8))
	for i := 1; i <= 5; i++ {
		mustAppendEvent(t, ledger, fmt.Sprintf("event-%d", i))
	}
	mustCreateCursor(t, ledger, "audit-a")
	for i := 6; i <= 9; i++ {
		mustAppendEvent(t, ledger, fmt.Sprintf("event-%d", i))
	}

	summary := mustBeginExport(t, ledger, "audit-a", 2)
	if summary.ID != "export-1" || summary.Cursor != "audit-a" || summary.PageSize != 2 || summary.Pages != 0 || summary.Exported != 0 || !summary.Active || summary.StartedAt != 9 {
		t.Fatalf("export summary = %+v, want a fresh export-1 of page size 2", summary)
	}

	first, err := ledger.NextPage("export-1")
	if err != nil {
		t.Fatalf("NextPage(first) failed: %v", err)
	}
	if got := eventPayloads(first.Events); len(got) != 2 || got[0] != "event-6" || got[1] != "event-7" {
		t.Fatalf("first page = %v, want event-6 and event-7", got)
	}
	if first.Page != 1 || first.Position != 7 || first.Done {
		t.Fatalf("first page meta = %+v, want page 1 at position 7", first)
	}
	second, err := ledger.NextPage("export-1")
	if err != nil {
		t.Fatalf("NextPage(second) failed: %v", err)
	}
	if got := eventPayloads(second.Events); len(got) != 2 || got[0] != "event-8" || got[1] != "event-9" {
		t.Fatalf("second page = %v, want event-8 and event-9", got)
	}
	if second.Page != 2 || second.Position != 9 || !second.Done {
		t.Fatalf("second page meta = %+v, want page 2 at position 9 and done", second)
	}
	empty, err := ledger.NextPage("export-1")
	if err != nil || len(empty.Events) != 0 || !empty.Done || empty.Position != 9 {
		t.Fatalf("NextPage(empty) = %+v/%v, want an empty done page", empty, err)
	}

	cursor, err := ledger.CursorReport("audit-a")
	if err != nil || cursor.Position != 9 || cursor.Pages != 2 || cursor.Exported != 4 || cursor.ActiveExports != 1 {
		t.Fatalf("CursorReport() = %+v/%v, want position 9 with two pages exported", cursor, err)
	}
	report, err := ledger.ExportReport("export-1")
	if err != nil || report.Pages != 2 || report.Exported != 4 || !report.Active {
		t.Fatalf("ExportReport() = %+v/%v, want two active pages", report, err)
	}
	closed, err := ledger.CloseExport("export-1")
	if err != nil || closed.Active || closed.Pages != 2 || closed.Exported != 4 {
		t.Fatalf("CloseExport() = %+v/%v, want a closed summary", closed, err)
	}
	stats := ledger.Stats()
	if stats.Pages != 2 || stats.Exported != 4 || stats.ExportsStarted != 1 || stats.ExportsClosed != 1 || stats.ActiveExports != 0 {
		t.Fatalf("stats = %+v, want two pages and four exported events", stats)
	}
}

func TestCursorAndExportValidation(t *testing.T) {
	ledger := impl.NewAuditExportLedger(exportTestConfig(4, 4, 32, 8, 2, 4))
	if _, err := ledger.CreateCursor(""); !errors.Is(err, impl.ErrInvalidCursor) {
		t.Fatalf("CreateCursor(empty) = %v, want %v", err, impl.ErrInvalidCursor)
	}
	mustCreateCursor(t, ledger, "audit-a")
	mustCreateCursor(t, ledger, "audit-b")
	if _, err := ledger.CreateCursor("audit-a"); !errors.Is(err, impl.ErrCursorExists) {
		t.Fatalf("CreateCursor(duplicate) = %v, want %v", err, impl.ErrCursorExists)
	}
	list, err := ledger.ListCursors(5)
	if err != nil || len(list) != 2 || list[0].Name != "audit-a" || list[1].Name != "audit-b" {
		t.Fatalf("ListCursors() = %+v/%v, want audit-a then audit-b", list, err)
	}
	if _, err := ledger.CursorReport("missing"); !errors.Is(err, impl.ErrCursorUnknown) {
		t.Fatalf("CursorReport(unknown) = %v, want %v", err, impl.ErrCursorUnknown)
	}
	if _, err := ledger.BeginExport("missing", 1); !errors.Is(err, impl.ErrCursorUnknown) {
		t.Fatalf("BeginExport(unknown cursor) = %v, want %v", err, impl.ErrCursorUnknown)
	}
	if _, err := ledger.BeginExport("audit-a", 0); !errors.Is(err, impl.ErrInvalidExport) {
		t.Fatalf("BeginExport(zero page) = %v, want %v", err, impl.ErrInvalidExport)
	}
	if _, err := ledger.BeginExport("audit-a", 5); !errors.Is(err, impl.ErrInvalidExport) {
		t.Fatalf("BeginExport(oversized page) = %v, want %v", err, impl.ErrInvalidExport)
	}
	mustBeginExport(t, ledger, "audit-a", 2)
	if _, err := ledger.BeginExport("audit-a", 2); !errors.Is(err, impl.ErrExportActive) {
		t.Fatalf("BeginExport(active cursor) = %v, want %v", err, impl.ErrExportActive)
	}
	if _, err := ledger.RetireCursor("audit-a", 0); !errors.Is(err, impl.ErrExportActive) {
		t.Fatalf("RetireCursor(active export) = %v, want %v", err, impl.ErrExportActive)
	}
	if _, err := ledger.CloseExport("missing"); !errors.Is(err, impl.ErrExportUnknown) {
		t.Fatalf("CloseExport(unknown) = %v, want %v", err, impl.ErrExportUnknown)
	}
	if _, err := ledger.NextPage("missing"); !errors.Is(err, impl.ErrExportUnknown) {
		t.Fatalf("NextPage(unknown) = %v, want %v", err, impl.ErrExportUnknown)
	}
	if _, err := ledger.CloseExport("export-1"); err != nil {
		t.Fatalf("CloseExport() failed: %v", err)
	}
	if _, err := ledger.NextPage("export-1"); !errors.Is(err, impl.ErrExportClosed) {
		t.Fatalf("NextPage(closed) = %v, want %v", err, impl.ErrExportClosed)
	}
	if _, err := ledger.CloseExport("export-1"); !errors.Is(err, impl.ErrExportClosed) {
		t.Fatalf("CloseExport(closed) = %v, want %v", err, impl.ErrExportClosed)
	}
	remaining, err := ledger.RetireCursor("audit-a", 0)
	if err != nil || remaining != 0 {
		t.Fatalf("RetireCursor() = %d/%v, want 0 unexported events", remaining, err)
	}
	if got := ledger.CursorCount(); got != 1 {
		t.Fatalf("CursorCount() = %d, want 1", got)
	}
}

func TestCursorAndExportQuotas(t *testing.T) {
	ledger := impl.NewAuditExportLedger(exportTestConfig(4, 4, 32, 2, 1, 4))
	mustCreateCursor(t, ledger, "audit-a")
	mustCreateCursor(t, ledger, "audit-b")
	if _, err := ledger.CreateCursor("audit-c"); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("CreateCursor(over cursor ceiling) = %v, want %v", err, impl.ErrQuotaExceeded)
	}
	mustBeginExport(t, ledger, "audit-a", 2)
	if _, err := ledger.BeginExport("audit-b", 2); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("BeginExport(over active ceiling) = %v, want %v", err, impl.ErrQuotaExceeded)
	}
	if _, err := ledger.CloseExport("export-1"); err != nil {
		t.Fatalf("CloseExport() failed: %v", err)
	}
	if summary := mustBeginExport(t, ledger, "audit-b", 2); summary.ID != "export-2" {
		t.Fatalf("second export id = %q, want export-2", summary.ID)
	}
	stats := ledger.Stats()
	if stats.Cursors != 2 || stats.Exports != 2 || stats.ActiveExports != 1 || stats.Rejected != 2 {
		t.Fatalf("stats = %+v, want two cursors, two exports and one active", stats)
	}
}

func TestResetCursorRewindsToRetainedStart(t *testing.T) {
	ledger := impl.NewAuditExportLedger(exportTestConfig(2, 2, 10, 4, 2, 4))
	for i := 1; i <= 6; i++ {
		mustAppendEvent(t, ledger, fmt.Sprintf("event-%d", i))
	}
	mustCreateCursor(t, ledger, "audit-a")
	reset, err := ledger.ResetCursor("audit-a", 6)
	if err != nil {
		t.Fatalf("ResetCursor() failed: %v", err)
	}
	if reset.Position != 2 || reset.Resets != 1 {
		t.Fatalf("reset cursor = %+v, want position 2 and one reset", reset)
	}
	page, err := ledger.PeekEvents("audit-a", 2)
	if err != nil {
		t.Fatalf("PeekEvents() failed: %v", err)
	}
	if got := eventPayloads(page.Events); len(got) != 2 || got[0] != "event-3" || got[1] != "event-4" {
		t.Fatalf("PeekEvents() = %v, want the first two retained events", got)
	}
	if _, err := ledger.ResetCursor("audit-a", 6); !errors.Is(err, impl.ErrCursorConflict) {
		t.Fatalf("ResetCursor(stale) = %v, want %v", err, impl.ErrCursorConflict)
	}
	mustBeginExport(t, ledger, "audit-a", 1)
	if _, err := ledger.ResetCursor("audit-a", 2); !errors.Is(err, impl.ErrExportActive) {
		t.Fatalf("ResetCursor(active export) = %v, want %v", err, impl.ErrExportActive)
	}
}

func TestSnapshotRestorePreservesCursorAndExport(t *testing.T) {
	ledger := impl.NewAuditExportLedger(exportTestConfig(2, 4, 20, 4, 2, 4))
	for i := 1; i <= 5; i++ {
		mustAppendEvent(t, ledger, fmt.Sprintf("event-%d", i))
	}
	mustCreateCursor(t, ledger, "audit-a")
	for i := 6; i <= 8; i++ {
		mustAppendEvent(t, ledger, fmt.Sprintf("event-%d", i))
	}
	mustBeginExport(t, ledger, "audit-a", 2)
	page, err := ledger.NextPage("export-1")
	if err != nil || page.Page != 1 || page.Position != 7 || len(page.Events) != 2 {
		t.Fatalf("NextPage() = %+v/%v, want the first page", page, err)
	}

	snapshot, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}

	mustAppendEvent(t, ledger, "event-9")
	if _, err := ledger.AdvanceCursor("audit-a", 7, 1); err != nil {
		t.Fatalf("AdvanceCursor() failed: %v", err)
	}
	if _, err := ledger.NextPage("export-1"); err != nil {
		t.Fatalf("NextPage() failed: %v", err)
	}
	if _, err := ledger.CloseExport("export-1"); err != nil {
		t.Fatalf("CloseExport() failed: %v", err)
	}
	mustCreateCursor(t, ledger, "audit-b")

	if err := ledger.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if got := ledger.LatestSequence(); got != 8 {
		t.Fatalf("LatestSequence() after restore = %d, want 8", got)
	}
	if got := ledger.EventCount(); got != 8 {
		t.Fatalf("EventCount() after restore = %d, want 8", got)
	}
	if _, err := ledger.Event(9); !errors.Is(err, impl.ErrEventUnknown) {
		t.Fatalf("Event(9) after restore = %v, want %v", err, impl.ErrEventUnknown)
	}
	cursor, err := ledger.CursorReport("audit-a")
	if err != nil || cursor.Position != 7 || cursor.Pages != 1 || cursor.Exported != 2 || cursor.ActiveExports != 1 {
		t.Fatalf("CursorReport() = %+v/%v, want position 7 with one page", cursor, err)
	}
	if _, err := ledger.CursorReport("audit-b"); !errors.Is(err, impl.ErrCursorUnknown) {
		t.Fatalf("CursorReport(post-snapshot) = %v, want %v", err, impl.ErrCursorUnknown)
	}
	report, err := ledger.ExportReport("export-1")
	if err != nil || !report.Active || report.Pages != 1 || report.Exported != 2 {
		t.Fatalf("ExportReport() = %+v/%v, want the restored active session", report, err)
	}
	if _, err := ledger.CursorReport("audit-a"); err != nil {
		t.Fatalf("CursorReport() failed: %v", err)
	}

	resumed, err := ledger.NextPage("export-1")
	if err != nil {
		t.Fatalf("NextPage(after restore) failed: %v", err)
	}
	if got := eventPayloads(resumed.Events); len(got) != 1 || got[0] != "event-8" || !resumed.Done || resumed.Page != 2 {
		t.Fatalf("NextPage(after restore) = %+v, want event-8 as page 2", resumed)
	}
	if err := ledger.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if kept, err := ledger.CursorReport("audit-a"); err != nil || kept.Position != 8 {
		t.Fatalf("CursorReport() after broken restore = %+v/%v, want the state kept", kept, err)
	}
	stats := ledger.Stats()
	if stats.Exports != 1 || stats.ActiveExports != 1 || stats.Live != 8 {
		t.Fatalf("stats = %+v, want the restored export and events", stats)
	}
}

func TestConcurrentDistinctCursorsAdvance(t *testing.T) {
	const workers = 16
	ledger := impl.NewAuditExportLedger(exportTestConfig(4, 8, 128, workers, 4, 4))
	names := make([]string, 0, workers)
	for i := 0; i < workers; i++ {
		name := fmt.Sprintf("cursor-%02d", i)
		mustCreateCursor(t, ledger, name)
		names = append(names, name)
	}
	for i := 1; i <= workers; i++ {
		mustAppendEvent(t, ledger, fmt.Sprintf("event-%02d", i))
	}

	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for _, name := range names {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			if _, err := ledger.AdvanceCursor(name, 0, 1); err != nil {
				errs <- err
			}
		}(name)
	}
	wg.Wait()
	close(errs)
	if failed := len(errs); failed != 0 {
		t.Fatalf("%d concurrent advances failed: %v", failed, <-errs)
	}

	for _, name := range names {
		cursor, err := ledger.CursorReport(name)
		if err != nil {
			t.Fatalf("CursorReport(%q) failed: %v", name, err)
		}
		if cursor.Position != 1 {
			t.Fatalf("cursor %q position = %d, want 1", name, cursor.Position)
		}
	}
	stats := ledger.Stats()
	if stats.Advances != workers || stats.Cursors != workers || stats.Appended != workers {
		t.Fatalf("stats = %+v, want %d advances over %d events", stats, workers, workers)
	}
}
