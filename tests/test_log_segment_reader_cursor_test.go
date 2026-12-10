package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-log-segment-reader-cursor"
)

func testConfig() impl.Config {
	return impl.Config{
		MaxSegments: 8,
		MaxRecords:  100,
		SegmentSize: 8,
		MaxScan:     32,
	}
}

func newLog(t *testing.T) *impl.LogSegmentReaderCursor {
	t.Helper()
	return impl.NewLogSegmentReaderCursor(testConfig())
}

func mustAppend(t *testing.T, log *impl.LogSegmentReaderCursor, key string, payload uint64) impl.AppendReceipt {
	t.Helper()
	receipt, err := log.Append(impl.RecordSpec{Key: key, Payload: payload})
	if err != nil {
		t.Fatalf("Append(%s): %v", key, err)
	}
	checkScanned(t, receipt.Scanned, log.Config().MaxScan)
	return receipt
}

func mustRoll(t *testing.T, log *impl.LogSegmentReaderCursor) impl.RollReport {
	t.Helper()
	report, err := log.Roll()
	if err != nil {
		t.Fatalf("Roll: %v", err)
	}
	checkScanned(t, report.Scanned, log.Config().MaxScan)
	return report
}

func mustReadAt(t *testing.T, log *impl.LogSegmentReaderCursor, cursor impl.CursorView) impl.ReadReceipt {
	t.Helper()
	receipt, err := log.ReadAt(cursor)
	if err != nil {
		t.Fatalf("ReadAt(%+v): %v", cursor, err)
	}
	checkScanned(t, receipt.Scanned, log.Config().MaxScan)
	return receipt
}

func mustCommit(t *testing.T, log *impl.LogSegmentReaderCursor, cursor impl.CursorView) impl.CommitReceipt {
	t.Helper()
	receipt, err := log.CommitCursor(cursor)
	if err != nil {
		t.Fatalf("CommitCursor(%+v): %v", cursor, err)
	}
	checkScanned(t, receipt.Scanned, log.Config().MaxScan)
	return receipt
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func TestNewLogReportsEmptyState(t *testing.T) {
	log := impl.NewLogSegmentReaderCursor(testConfig())
	if got := log.Config(); got != testConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testConfig())
	}
	if got := log.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := log.Layout(); got != 0 {
		t.Fatalf("Layout() = %d, want 0", got)
	}
	if got := log.SegmentCount(); got != 0 {
		t.Fatalf("SegmentCount() = %d, want 0", got)
	}
	if got := log.Segments(); len(got) != 0 {
		t.Fatalf("Segments() = %+v, want none", got)
	}
	if got := log.Records(); got != 0 {
		t.Fatalf("Records() = %d, want 0", got)
	}
	if got := log.Watermark(); got != 0 {
		t.Fatalf("Watermark() = %d, want 0", got)
	}
	if got := log.Cursor(); got != (impl.CursorView{}) {
		t.Fatalf("Cursor() = %+v, want the zero position", got)
	}
	if view, ok := log.SegmentAt(1); ok || view.Segment != 0 {
		t.Fatalf("SegmentAt(1) = %+v/%v, want an unknown segment", view, ok)
	}
	if view, ok := log.RecordAt(1, 0); ok || view.Key != "" {
		t.Fatalf("RecordAt(1, 0) = %+v/%v, want no record", view, ok)
	}
	if got := log.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want the zero shape", got)
	}
	if got := log.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := log.LastAppend(); got != (impl.AppendReceipt{}) {
		t.Fatalf("LastAppend() = %+v, want zero", got)
	}
	if got := log.LastRead(); got != (impl.ReadReceipt{}) {
		t.Fatalf("LastRead() = %+v, want zero", got)
	}
	if got := log.LastCommit(); got != (impl.CommitReceipt{}) {
		t.Fatalf("LastCommit() = %+v, want zero", got)
	}
	if got := log.LastRoll(); got != (impl.RollReport{}) {
		t.Fatalf("LastRoll() = %+v, want zero", got)
	}
	if got := log.LastSweep(); got != (impl.SweepReport{}) {
		t.Fatalf("LastSweep() = %+v, want zero", got)
	}
	if err := log.Validate(); err != nil {
		t.Fatalf("Validate() on an empty log: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	log := newLog(t)
	mustAppend(t, log, "r1", 1)
	mustAppend(t, log, "r2", 2)
	rejections := 0
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MaxSegments = 0 },
		func(c *impl.Config) { c.MaxRecords = 0 },
		func(c *impl.Config) { c.SegmentSize = 0 },
		func(c *impl.Config) { c.MaxScan = -1 },
	} {
		bad := testConfig()
		patch(&bad)
		if err := log.Configure(bad); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", bad, err)
		}
		rejections++
	}
	if got := log.Config(); got != testConfig() {
		t.Fatalf("Config() after rejected bounds = %+v, want the original", got)
	}
	if got := log.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected bounds to leave it at 2", got)
	}
	if got := log.Stats().Rejected; got != int64(rejections) {
		t.Fatalf("Stats().Rejected = %d, want %d", got, rejections)
	}
	if err := log.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureAcceptsWiderBounds(t *testing.T) {
	log := newLog(t)
	wide := impl.Config{
		MaxSegments: 32,
		MaxRecords:  200,
		SegmentSize: 100,
		MaxScan:     48,
	}
	if err := log.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := log.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	for i := 1; i <= 60; i++ {
		mustAppend(t, log, fmt.Sprintf("r%02d", i), uint64(i))
	}
	if got := log.Records(); got != 60 {
		t.Fatalf("Records() = %d, want 60", got)
	}
	if got := log.SegmentCount(); got != 1 {
		t.Fatalf("SegmentCount() = %d, want 1", got)
	}
	if got := log.Layout(); got != 1 {
		t.Fatalf("Layout() = %d, want 1", got)
	}
	if err := log.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAppendAndReadAtCursor(t *testing.T) {
	log := newLog(t)
	first := mustAppend(t, log, "r1", 11)
	first.Scanned = 0
	if first != (impl.AppendReceipt{Key: "r1", Segment: 1, Offset: 0, Records: 1, Revision: 1}) {
		t.Fatalf("Append(r1) = %+v, want the first record at revision 1", first)
	}
	second := mustAppend(t, log, "r2", 22)
	second.Scanned = 0
	if second != (impl.AppendReceipt{Key: "r2", Segment: 1, Offset: 1, Records: 2, Revision: 2}) {
		t.Fatalf("Append(r2) = %+v, want the second record", second)
	}
	mustAppend(t, log, "r3", 33)
	if got, ok := log.SegmentAt(1); !ok || got.Segment != 1 || got.Generation != 1 || got.Records != 3 || got.Sealed {
		t.Fatalf("SegmentAt(1) = %+v/%v, want an open segment with three records", got, ok)
	}
	view := mustReadAt(t, log, impl.CursorView{Segment: 1, Offset: 0, Generation: 1})
	view.Scanned = 0
	if view != (impl.ReadReceipt{
		Key: "r1", Payload: 11, Segment: 1, Offset: 0,
		Next: impl.CursorView{Segment: 1, Offset: 1, Generation: 1}, Revision: 3,
	}) {
		t.Fatalf("ReadAt(1/0) = %+v, want the first record", view)
	}
	last := mustReadAt(t, log, impl.CursorView{Segment: 1, Offset: 2, Generation: 1})
	last.Scanned = 0
	if last != (impl.ReadReceipt{
		Key: "r3", Payload: 33, Segment: 1, Offset: 2,
		Next: impl.CursorView{Segment: 1, Offset: 3, Generation: 1}, Revision: 3,
	}) {
		t.Fatalf("ReadAt(1/2) = %+v, want the last record and the end position", last)
	}
	if got := log.Cursor(); got != (impl.CursorView{}) {
		t.Fatalf("Cursor() = %+v, want reading to leave the committed position alone", got)
	}
	if got := log.Summary(); got != (impl.Summary{Segments: 1, Records: 3, Watermark: 1, Layout: 1, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want one segment with three records", got)
	}
	stats := log.Stats()
	if stats.Appends != 3 || stats.Reads != 2 || stats.Records != 3 || stats.Segments != 1 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three appends and two reads", stats)
	}
	if err := log.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRollSealsActiveSegment(t *testing.T) {
	log := newLog(t)
	for i := 1; i <= 8; i++ {
		mustAppend(t, log, fmt.Sprintf("r%d", i), uint64(i))
	}
	if _, err := log.Append(impl.RecordSpec{Key: "r9", Payload: 9}); !errors.Is(err, impl.ErrSegmentFull) {
		t.Fatalf("Append into a full segment = %v, want ErrSegmentFull", err)
	}
	report := mustRoll(t, log)
	report.Scanned = 0
	if report != (impl.RollReport{Segment: 2, Previous: 1, Sealed: true, Segments: 2, Revision: 9}) {
		t.Fatalf("Roll() = %+v, want the first segment sealed", report)
	}
	if got := log.Layout(); got != 2 {
		t.Fatalf("Layout() = %d, want 2", got)
	}
	if got, ok := log.SegmentAt(1); !ok || !got.Sealed || got.Records != 8 || got.Generation != 1 {
		t.Fatalf("SegmentAt(1) = %+v/%v, want the sealed segment", got, ok)
	}
	if got, ok := log.SegmentAt(2); !ok || got.Sealed || got.Records != 0 || got.Generation != 2 {
		t.Fatalf("SegmentAt(2) = %+v/%v, want the fresh segment", got, ok)
	}
	next := mustAppend(t, log, "r9", 9)
	next.Scanned = 0
	if next != (impl.AppendReceipt{Key: "r9", Segment: 2, Offset: 0, Records: 9, Revision: 10}) {
		t.Fatalf("Append(r9) = %+v, want the first record of the second segment", next)
	}
	if got := log.SegmentCount(); got != 2 {
		t.Fatalf("SegmentCount() = %d, want 2", got)
	}
	if err := log.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReadNextCrossesSegments(t *testing.T) {
	cfg := testConfig()
	cfg.SegmentSize = 2
	log := impl.NewLogSegmentReaderCursor(cfg)
	mustAppend(t, log, "a1", 1)
	mustAppend(t, log, "a2", 2)
	mustRoll(t, log)
	mustAppend(t, log, "b1", 3)
	mustAppend(t, log, "b2", 4)
	mustRoll(t, log)
	mustAppend(t, log, "c1", 5)
	commit := mustCommit(t, log, impl.CursorView{Segment: 1, Offset: 1, Generation: 1})
	commit.Scanned = 0
	if commit != (impl.CommitReceipt{Segment: 1, Offset: 1, Generation: 1, Records: 2, Revision: 8}) {
		t.Fatalf("CommitCursor(1/1) = %+v, want the position accepted", commit)
	}
	first, err := log.ReadNext()
	if err != nil {
		t.Fatalf("ReadNext: %v", err)
	}
	first.Scanned = 0
	if first.Key != "a2" || first.Next != (impl.CursorView{Segment: 2, Offset: 0, Generation: 2}) {
		t.Fatalf("ReadNext() = %+v, want the last record of the first segment and the following one", first)
	}
	second, err := log.ReadNext()
	if err != nil {
		t.Fatalf("ReadNext: %v", err)
	}
	if second.Key != "b1" || second.Next != (impl.CursorView{Segment: 2, Offset: 1, Generation: 2}) {
		t.Fatalf("second ReadNext() = %+v, want the first record of the second segment", second)
	}
	third, err := log.ReadNext()
	if err != nil {
		t.Fatalf("ReadNext: %v", err)
	}
	if third.Key != "b2" || third.Next != (impl.CursorView{Segment: 3, Offset: 0, Generation: 3}) {
		t.Fatalf("third ReadNext() = %+v, want the second segment to hand over to the third", third)
	}
	fourth, err := log.ReadNext()
	if err != nil {
		t.Fatalf("ReadNext: %v", err)
	}
	if fourth.Key != "c1" || fourth.Next != (impl.CursorView{Segment: 3, Offset: 1, Generation: 3}) {
		t.Fatalf("fourth ReadNext() = %+v, want the last record", fourth)
	}
	if _, err := log.ReadNext(); !errors.Is(err, impl.ErrNoMoreRecords) {
		t.Fatalf("ReadNext past the end = %v, want ErrNoMoreRecords", err)
	}
	if got := log.Stats().Reads; got != 4 {
		t.Fatalf("Stats().Reads = %d, want 4", got)
	}
	if err := log.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCommitCursorResumesMidSegment(t *testing.T) {
	cfg := testConfig()
	cfg.SegmentSize = 4
	log := impl.NewLogSegmentReaderCursor(cfg)
	for i := 1; i <= 4; i++ {
		mustAppend(t, log, fmt.Sprintf("r%d", i), uint64(i))
	}
	mustRoll(t, log)
	mustAppend(t, log, "r5", 5)
	mustAppend(t, log, "r6", 6)
	commit := mustCommit(t, log, impl.CursorView{Segment: 2, Offset: 1, Generation: 2})
	commit.Scanned = 0
	if commit != (impl.CommitReceipt{Segment: 2, Offset: 1, Generation: 2, Records: 2, Revision: 8}) {
		t.Fatalf("CommitCursor(2/1) = %+v, want the middle of the second segment", commit)
	}
	if got := log.Cursor(); got != (impl.CursorView{Segment: 2, Offset: 1, Generation: 2}) {
		t.Fatalf("Cursor() = %+v, want the committed position", got)
	}
	read, err := log.ReadNext()
	if err != nil {
		t.Fatalf("ReadNext: %v", err)
	}
	if read.Key != "r6" {
		t.Fatalf("ReadNext() = %+v, want the record after the committed position", read)
	}
	if got := log.Cursor(); got != (impl.CursorView{Segment: 2, Offset: 2, Generation: 2}) {
		t.Fatalf("Cursor() = %+v, want the end position of the second segment", got)
	}
	mustRoll(t, log)
	if _, err := log.ReadNext(); !errors.Is(err, impl.ErrNoMoreRecords) {
		t.Fatalf("ReadNext into the empty segment = %v, want ErrNoMoreRecords", err)
	}
	mustAppend(t, log, "r7", 7)
	resumed, err := log.ReadNext()
	if err != nil {
		t.Fatalf("ReadNext after the append: %v", err)
	}
	if resumed.Key != "r7" || resumed.Next != (impl.CursorView{Segment: 3, Offset: 1, Generation: 3}) {
		t.Fatalf("ReadNext() = %+v, want the record appended after the roll", resumed)
	}
	if err := log.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectEmptyAndUnknownCursors(t *testing.T) {
	log := newLog(t)
	if _, err := log.Append(impl.RecordSpec{Key: "", Payload: 1}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Append with an empty key = %v, want ErrArgument", err)
	}
	if _, err := log.ReadAt(impl.CursorView{Segment: 9, Offset: 0, Generation: 1}); !errors.Is(err, impl.ErrNoSegment) {
		t.Fatalf("ReadAt a missing segment = %v, want ErrNoSegment", err)
	}
	if _, err := log.ReadAt(impl.CursorView{}); !errors.Is(err, impl.ErrNoSegment) {
		t.Fatalf("ReadAt the zero position = %v, want ErrNoSegment", err)
	}
	if _, err := log.CommitCursor(impl.CursorView{Segment: 9, Offset: 0, Generation: 1}); !errors.Is(err, impl.ErrNoSegment) {
		t.Fatalf("CommitCursor into a missing segment = %v, want ErrNoSegment", err)
	}
	if _, ok := log.SegmentAt(9); ok {
		t.Fatal("SegmentAt(9) reported a segment that was never created")
	}
	if _, ok := log.RecordAt(9, 0); ok {
		t.Fatal("RecordAt(9, 0) reported a record that was never appended")
	}
	if got := log.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if err := log.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectFullSegmentAndRollWithoutActive(t *testing.T) {
	log := newLog(t)
	for i := 1; i <= 8; i++ {
		mustAppend(t, log, fmt.Sprintf("r%d", i), uint64(i))
	}
	if _, err := log.Append(impl.RecordSpec{Key: "r9", Payload: 9}); !errors.Is(err, impl.ErrSegmentFull) {
		t.Fatalf("Append into a full segment = %v, want ErrSegmentFull", err)
	}
	if got := log.Records(); got != 8 {
		t.Fatalf("Records() = %d, want the rejected append to leave 8", got)
	}
	fresh := newLog(t)
	if _, err := fresh.Roll(); !errors.Is(err, impl.ErrNoSegment) {
		t.Fatalf("Roll without an active segment = %v, want ErrNoSegment", err)
	}
	if got := fresh.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := log.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate() on the fresh log: %v", err)
	}
}

func TestRejectCursorOutOfRange(t *testing.T) {
	log := newLog(t)
	mustAppend(t, log, "r1", 1)
	mustAppend(t, log, "r2", 2)
	mustAppend(t, log, "r3", 3)
	if _, err := log.ReadAt(impl.CursorView{Segment: 1, Offset: 9, Generation: 1}); !errors.Is(err, impl.ErrCursorOutOfRange) {
		t.Fatalf("ReadAt a far offset = %v, want ErrCursorOutOfRange", err)
	}
	commit := mustCommit(t, log, impl.CursorView{Segment: 1, Offset: 3, Generation: 1})
	if commit.Offset != 3 {
		t.Fatalf("CommitCursor at the end = %+v, want the end position accepted", commit)
	}
	if _, err := log.CommitCursor(impl.CursorView{Segment: 1, Offset: 9, Generation: 1}); !errors.Is(err, impl.ErrCursorOutOfRange) {
		t.Fatalf("CommitCursor far past the end = %v, want ErrCursorOutOfRange", err)
	}
	if _, err := log.ReadAt(impl.CursorView{Segment: 1, Offset: -1, Generation: 1}); !errors.Is(err, impl.ErrCursorOutOfRange) {
		t.Fatalf("ReadAt a negative offset = %v, want ErrCursorOutOfRange", err)
	}
	if _, err := log.CommitCursor(impl.CursorView{Segment: 1, Offset: -1, Generation: 1}); !errors.Is(err, impl.ErrCursorOutOfRange) {
		t.Fatalf("CommitCursor a negative offset = %v, want ErrCursorOutOfRange", err)
	}
	if got := log.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if err := log.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSweepDropsSealedSegments(t *testing.T) {
	cfg := testConfig()
	cfg.SegmentSize = 2
	log := impl.NewLogSegmentReaderCursor(cfg)
	mustAppend(t, log, "a1", 1)
	mustAppend(t, log, "a2", 2)
	mustRoll(t, log)
	mustAppend(t, log, "b1", 3)
	mustAppend(t, log, "b2", 4)
	mustRoll(t, log)
	mustAppend(t, log, "c1", 5)
	mustAppend(t, log, "c2", 6)
	mustCommit(t, log, impl.CursorView{Segment: 1, Offset: 0, Generation: 1})
	if _, err := log.Sweep(2); !errors.Is(err, impl.ErrCursorSwept) {
		t.Fatalf("Sweep over the committed segment = %v, want ErrCursorSwept", err)
	}
	mustCommit(t, log, impl.CursorView{Segment: 2, Offset: 0, Generation: 2})
	report, err := log.Sweep(2)
	if err != nil {
		t.Fatalf("Sweep(2): %v", err)
	}
	checkScanned(t, report.Scanned, log.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.SweepReport{Dropped: 1, Remaining: 2, Watermark: 2, Revision: 11}) {
		t.Fatalf("Sweep(2) = %+v, want the first segment dropped", report)
	}
	if got := log.Watermark(); got != 2 {
		t.Fatalf("Watermark() = %d, want 2", got)
	}
	if got := log.SegmentCount(); got != 2 {
		t.Fatalf("SegmentCount() = %d, want 2", got)
	}
	if _, ok := log.RecordAt(1, 0); ok {
		t.Fatal("RecordAt(1, 0) reported a swept record")
	}
	if _, err := log.Sweep(2); !errors.Is(err, impl.ErrSweepOrder) {
		t.Fatalf("repeated Sweep(2) = %v, want ErrSweepOrder", err)
	}
	if _, err := log.Sweep(5); !errors.Is(err, impl.ErrSweepOrder) {
		t.Fatalf("Sweep(5) = %v, want ErrSweepOrder", err)
	}
	if _, err := log.Sweep(4); !errors.Is(err, impl.ErrSweepOrder) {
		t.Fatalf("Sweep(4) over an open segment = %v, want ErrSweepOrder", err)
	}
	if _, err := log.ReadAt(impl.CursorView{Segment: 1, Offset: 0, Generation: 1}); !errors.Is(err, impl.ErrNoSegment) {
		t.Fatalf("ReadAt a swept segment = %v, want ErrNoSegment", err)
	}
	if err := log.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRecordBudgetRejectsExtraAppends(t *testing.T) {
	cfg := testConfig()
	cfg.MaxRecords = 30
	cfg.SegmentSize = 11
	log := impl.NewLogSegmentReaderCursor(cfg)
	for segment := 0; segment < 3; segment++ {
		for i := 0; i < 10; i++ {
			mustAppend(t, log, fmt.Sprintf("r%02d", segment*10+i), uint64(segment*10+i))
		}
		if segment < 2 {
			mustRoll(t, log)
		}
	}
	if _, err := log.Append(impl.RecordSpec{Key: "r30", Payload: 30}); !errors.Is(err, impl.ErrFull) {
		t.Fatalf("Append past the record budget = %v, want ErrFull", err)
	}
	if got := log.Records(); got != 30 {
		t.Fatalf("Records() = %d, want 30", got)
	}
	if got := log.SegmentCount(); got != 3 {
		t.Fatalf("SegmentCount() = %d, want 3", got)
	}
	if got := log.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := log.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSegmentBudgetRejectsExtraRolls(t *testing.T) {
	cfg := testConfig()
	cfg.MaxSegments = 3
	cfg.SegmentSize = 2
	cfg.MaxRecords = 100
	log := impl.NewLogSegmentReaderCursor(cfg)
	mustAppend(t, log, "a1", 1)
	mustAppend(t, log, "a2", 2)
	mustRoll(t, log)
	mustAppend(t, log, "b1", 3)
	mustAppend(t, log, "b2", 4)
	mustRoll(t, log)
	mustAppend(t, log, "c1", 5)
	mustAppend(t, log, "c2", 6)
	if _, err := log.Roll(); !errors.Is(err, impl.ErrSegmentLimit) {
		t.Fatalf("Roll past the segment budget = %v, want ErrSegmentLimit", err)
	}
	if got := log.SegmentCount(); got != 3 {
		t.Fatalf("SegmentCount() = %d, want 3", got)
	}
	if got := log.Layout(); got != 3 {
		t.Fatalf("Layout() = %d, want 3", got)
	}
	if got := log.Records(); got != 6 {
		t.Fatalf("Records() = %d, want 6", got)
	}
	if got := log.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := log.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsCursor(t *testing.T) {
	cfg := testConfig()
	cfg.SegmentSize = 4
	source := impl.NewLogSegmentReaderCursor(cfg)
	for i := 1; i <= 4; i++ {
		mustAppend(t, source, fmt.Sprintf("r%d", i), uint64(i))
	}
	mustRoll(t, source)
	mustAppend(t, source, "r5", 5)
	mustAppend(t, source, "r6", 6)
	mustCommit(t, source, impl.CursorView{Segment: 2, Offset: 1, Generation: 2})
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewLogSegmentReaderCursor(impl.Config{
		MaxSegments: 32,
		MaxRecords:  200,
		SegmentSize: 100,
		MaxScan:     48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != cfg {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, cfg)
	}
	if got := fresh.Records(); got != 6 {
		t.Fatalf("Records() after restore = %d, want 6", got)
	}
	if got := fresh.SegmentCount(); got != 2 {
		t.Fatalf("SegmentCount() after restore = %d, want 2", got)
	}
	if got := fresh.Watermark(); got != 1 {
		t.Fatalf("Watermark() after restore = %d, want 1", got)
	}
	if got := fresh.Layout(); got != source.Layout() {
		t.Fatalf("Layout() after restore = %d, want %d", got, source.Layout())
	}
	if got := fresh.Generation(); got != source.Generation() {
		t.Fatalf("Generation() after restore = %d, want %d", got, source.Generation())
	}
	if got, ok := fresh.SegmentAt(1); !ok || got.Generation != 1 || got.Records != 4 || !got.Sealed {
		t.Fatalf("SegmentAt(1) after restore = %+v/%v, want the sealed first segment", got, ok)
	}
	if got, ok := fresh.SegmentAt(2); !ok || got.Generation != 2 || got.Records != 2 || got.Sealed {
		t.Fatalf("SegmentAt(2) after restore = %+v/%v, want the open second segment", got, ok)
	}
	if view, ok := fresh.RecordAt(2, 0); !ok || view.Key != "r5" || view.Payload != 5 {
		t.Fatalf("RecordAt(2, 0) after restore = %+v/%v, want the fifth record", view, ok)
	}
	appended := mustAppend(t, fresh, "r7", 7)
	appended.Scanned = 0
	if appended != (impl.AppendReceipt{Key: "r7", Segment: 2, Offset: 2, Records: 7, Revision: 9}) {
		t.Fatalf("Append(r7) after restore = %+v, want the third record of the second segment", appended)
	}
	read := mustReadAt(t, fresh, impl.CursorView{Segment: 2, Offset: 2, Generation: 2})
	if read.Key != "r7" {
		t.Fatalf("ReadAt(2/2) = %+v, want the appended record", read)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	before := fresh.Generation()
	for i, payload := range [][]byte{nil, []byte("not-a-log-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.Generation(); got != before {
			t.Fatalf("Generation() after rejected payload %d = %d, want %d", i, got, before)
		}
		if got := fresh.Records(); got != 7 {
			t.Fatalf("Records() after rejected payload %d = %d, want 7", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelAppendsOnDistinctKeys(t *testing.T) {
	cfg := testConfig()
	cfg.SegmentSize = 100
	cfg.MaxRecords = 100
	log := impl.NewLogSegmentReaderCursor(cfg)
	const workers = 40
	var wg sync.WaitGroup
	failures := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			if _, err := log.Append(impl.RecordSpec{Key: fmt.Sprintf("k%02d", id), Payload: uint64(id)}); err != nil {
				failures <- err
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Append: %v", err)
	}
	if got := log.Records(); got != workers {
		t.Fatalf("Records() = %d, want %d", got, workers)
	}
	if got := log.Stats().Appends; got != workers {
		t.Fatalf("Stats().Appends = %d, want %d", got, workers)
	}
	seen := make(map[string]uint64, workers)
	for offset := 0; offset < workers; offset++ {
		view, ok := log.RecordAt(1, offset)
		if !ok {
			t.Fatalf("RecordAt(1, %d) missed an appended record", offset)
		}
		seen[view.Key] = view.Payload
	}
	if len(seen) != workers {
		t.Fatalf("record keys = %d distinct values, want %d", len(seen), workers)
	}
	for i := 0; i < workers; i++ {
		key := fmt.Sprintf("k%02d", i)
		if payload, ok := seen[key]; !ok || payload != uint64(i) {
			t.Fatalf("record %s = %d/%v, want payload %d", key, payload, ok, i)
		}
	}
	if got := log.SegmentCount(); got != 1 {
		t.Fatalf("SegmentCount() = %d, want 1", got)
	}
	if err := log.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
