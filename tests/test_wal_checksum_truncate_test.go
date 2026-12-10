package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-wal-checksum-truncate"
)

func testConfig() impl.Config {
	return impl.Config{
		MaxRecords:     100,
		MaxSegments:    8,
		SegmentBytes:   512,
		MaxStaged:      8,
		MaxCheckpoints: 3,
		MaxScan:        32,
	}
}

func newLog(t *testing.T) *impl.WALChecksumTruncate {
	t.Helper()
	return impl.NewWALChecksumTruncate(testConfig())
}

func mustAppend(t *testing.T, log *impl.WALChecksumTruncate, key string, value uint64) impl.AppendReceipt {
	t.Helper()
	receipt, err := log.Append(impl.Entry{Key: key, Value: value})
	if err != nil {
		t.Fatalf("Append(%s): %v", key, err)
	}
	checkScanned(t, receipt.Scanned, log.Config().MaxScan)
	return receipt
}

func fillLog(t *testing.T, log *impl.WALChecksumTruncate, count int) {
	t.Helper()
	for i := 0; i < count; i++ {
		mustAppend(t, log, fmt.Sprintf("e%03d", i), uint64(i+1))
	}
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("decision inspected %d records, want between 1 and %d", scanned, max)
	}
}

func wantPrefix(t *testing.T, got []uint64, count int) {
	t.Helper()
	want := make([]uint64, 0, count)
	for i := 1; i <= count; i++ {
		want = append(want, uint64(i))
	}
	if !slices.Equal(got, want) {
		t.Fatalf("Prefix() = %v, want %v", got, want)
	}
}

func TestNewLogReportsEmptyState(t *testing.T) {
	log := impl.NewWALChecksumTruncate(testConfig())
	if got := log.Config(); got != testConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testConfig())
	}
	if got := log.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := log.Records(); got != 0 {
		t.Fatalf("Records() = %d, want 0", got)
	}
	if got := log.Watermark(); got != 0 {
		t.Fatalf("Watermark() = %d, want 0", got)
	}
	if got := log.Prefix(); len(got) != 0 {
		t.Fatalf("Prefix() = %v, want none", got)
	}
	if got := log.Segments(); len(got) != 0 {
		t.Fatalf("Segments() = %v, want none", got)
	}
	if got := log.SegmentCount(); got != 0 {
		t.Fatalf("SegmentCount() = %d, want 0", got)
	}
	if got := log.Staged(); got != 0 {
		t.Fatalf("Staged() = %d, want 0", got)
	}
	if got := log.Checkpoints(); len(got) != 0 {
		t.Fatalf("Checkpoints() = %v, want none", got)
	}
	if view, ok := log.Read(1); ok || view.Valid {
		t.Fatalf("Read(1) = %+v/%v, want an empty record", view, ok)
	}
	if got := log.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := log.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := log.LastAppend(); got != (impl.AppendReceipt{}) {
		t.Fatalf("LastAppend() = %+v, want zero", got)
	}
	if got := log.LastRecover(); got != (impl.RecoverReport{}) {
		t.Fatalf("LastRecover() = %+v, want zero", got)
	}
	if err := log.Validate(); err != nil {
		t.Fatalf("Validate() on an empty log: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	log := newLog(t)
	fillLog(t, log, 3)
	rejections := 0
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MaxRecords = 0 },
		func(c *impl.Config) { c.MaxSegments = -1 },
		func(c *impl.Config) { c.SegmentBytes = 0 },
		func(c *impl.Config) { c.MaxStaged = 0 },
		func(c *impl.Config) { c.MaxCheckpoints = 0 },
		func(c *impl.Config) { c.MaxScan = 0 },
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
	if got := log.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want rejected bounds to leave it at 3", got)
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
		MaxRecords:     200,
		MaxSegments:    12,
		SegmentBytes:   1024,
		MaxStaged:      16,
		MaxCheckpoints: 5,
		MaxScan:        48,
	}
	if err := log.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := log.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	fillLog(t, log, 50)
	if got := log.Records(); got != 50 {
		t.Fatalf("Records() = %d, want 50", got)
	}
	if got := log.Watermark(); got != 50 {
		t.Fatalf("Watermark() = %d, want 50", got)
	}
	if got := log.SegmentCount(); got < 1 || got > wide.MaxSegments {
		t.Fatalf("SegmentCount() = %d, want between 1 and %d", got, wide.MaxSegments)
	}
	if got := log.Generation(); got != 50 {
		t.Fatalf("Generation() = %d, want 50", got)
	}
	if err := log.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAppendAndReadRecords(t *testing.T) {
	log := newLog(t)
	first := mustAppend(t, log, "e001", 1)
	if first.Seq != 1 || first.Records != 1 || first.Bytes < 1 || first.Watermark != 1 || first.Revision != 1 {
		t.Fatalf("Append(e001) = %+v, want the first record", first)
	}
	size := first.Bytes
	second := mustAppend(t, log, "e002", 2)
	if second.Seq != 2 || second.Records != 2 || second.Bytes != size || second.Watermark != 2 || second.Revision != 2 {
		t.Fatalf("Append(e002) = %+v, want the second record", second)
	}
	third := mustAppend(t, log, "e003", 3)
	if third.Seq != 3 || third.Records != 3 || third.Bytes != size || third.Watermark != 3 {
		t.Fatalf("Append(e003) = %+v, want the third record", third)
	}
	if view, ok := log.Read(2); !ok || view.Seq != 2 || view.Key != "e002" || view.Bytes != size || !view.Valid {
		t.Fatalf("Read(2) = %+v/%v, want the second record", view, ok)
	}
	if _, ok := log.Read(4); ok {
		t.Fatalf("Read(4) reported a record past the tail")
	}
	if _, ok := log.Read(0); ok {
		t.Fatalf("Read(0) reported a record")
	}
	if got := log.Records(); got != 3 {
		t.Fatalf("Records() = %d, want 3", got)
	}
	if got := log.Watermark(); got != 3 {
		t.Fatalf("Watermark() = %d, want 3", got)
	}
	wantPrefix(t, log.Prefix(), 3)
	if got := log.SegmentCount(); got != 1 {
		t.Fatalf("SegmentCount() = %d, want 1", got)
	}
	stats := log.Stats()
	if stats.Appends != 3 || stats.Records != 3 || stats.Segments != 1 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three appended records", stats)
	}
	if err := log.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointCountsWatermark(t *testing.T) {
	log := newLog(t)
	fillLog(t, log, 10)
	first, err := log.Checkpoint()
	if err != nil {
		t.Fatalf("Checkpoint: %v", err)
	}
	if first.ID != 1 || first.Watermark != 10 || first.Records != 10 {
		t.Fatalf("Checkpoint() = %+v, want the ten-record watermark", first)
	}
	if got := log.Checkpoints(); len(got) != 1 {
		t.Fatalf("Checkpoints() = %v, want one entry", got)
	}
	for i := 0; i < 3; i++ {
		if _, err := log.Checkpoint(); err != nil {
			t.Fatalf("Checkpoint %d: %v", i+2, err)
		}
	}
	retained := log.Checkpoints()
	if len(retained) != 3 {
		t.Fatalf("Checkpoints() = %v, want three retained entries", retained)
	}
	for _, view := range retained {
		if view.ID == 1 {
			t.Fatalf("Checkpoints() = %v, want the oldest entry dropped", retained)
		}
	}
	if got := log.Generation(); got != 10 {
		t.Fatalf("Generation() = %d, want checkpoints to leave it at 10", got)
	}
	if got := log.Stats().Checkpoints; got != 4 {
		t.Fatalf("Stats().Checkpoints = %d, want 4", got)
	}
	if err := log.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTruncateTailDropsSuffix(t *testing.T) {
	log := newLog(t)
	first := mustAppend(t, log, "e000", 1)
	size := first.Bytes
	for i := 1; i < 10; i++ {
		mustAppend(t, log, fmt.Sprintf("e%03d", i), uint64(i+1))
	}
	report, err := log.TruncateTail(6)
	if err != nil {
		t.Fatalf("TruncateTail(6): %v", err)
	}
	if report.Valid != 6 || report.Truncated != 4 || report.Bytes != 4*size || report.Watermark != 6 || report.Revision != 11 {
		t.Fatalf("TruncateTail(6) = %+v, want four records dropped at revision 11", report)
	}
	if got := log.Records(); got != 6 {
		t.Fatalf("Records() = %d, want 6", got)
	}
	if got := log.Watermark(); got != 6 {
		t.Fatalf("Watermark() = %d, want 6", got)
	}
	wantPrefix(t, log.Prefix(), 6)
	if _, ok := log.Read(7); ok {
		t.Fatalf("Read(7) reported a truncated record")
	}
	if got := log.Stats().Truncated; got != 4 {
		t.Fatalf("Stats().Truncated = %d, want 4", got)
	}
	noop, err := log.TruncateTail(6)
	if err != nil {
		t.Fatalf("repeated TruncateTail(6): %v", err)
	}
	if noop.Truncated != 0 {
		t.Fatalf("repeated TruncateTail dropped %d records, want none", noop.Truncated)
	}
	if err := log.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRecoverCleanLogKeepsPrefix(t *testing.T) {
	log := newLog(t)
	fillLog(t, log, 10)
	report, err := log.Recover()
	if err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if report.Valid != 10 || report.Truncated != 0 || report.Bytes != 0 || report.Watermark != 10 {
		t.Fatalf("Recover() = %+v, want a clean ten-record prefix", report)
	}
	if got := log.Generation(); got != 10 {
		t.Fatalf("Generation() = %d, want a clean recovery to leave it at 10", got)
	}
	if got := log.Records(); got != 10 {
		t.Fatalf("Records() = %d, want 10", got)
	}
	wantPrefix(t, log.Prefix(), 10)
	if got := log.Stats().Recovers; got != 1 {
		t.Fatalf("Stats().Recovers = %d, want 1", got)
	}
	if err := log.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectEmptyKeyAndBadSequences(t *testing.T) {
	log := newLog(t)
	if _, err := log.Append(impl.Entry{Key: "", Value: 1}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Append with an empty key = %v, want ErrArgument", err)
	}
	if _, err := log.WriteRaw(0, []byte("payload"), 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("WriteRaw at sequence zero = %v, want ErrArgument", err)
	}
	if _, err := log.WriteRaw(5, []byte("payload"), 0); !errors.Is(err, impl.ErrSeqOrder) {
		t.Fatalf("WriteRaw at a future sequence = %v, want ErrSeqOrder", err)
	}
	if _, err := log.TruncateTail(99); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("TruncateTail past the watermark = %v, want ErrArgument", err)
	}
	if got := log.Records(); got != 0 {
		t.Fatalf("Records() after rejected writes = %d, want 0", got)
	}
	if got := log.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if err := log.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectStagedBudgetAndUnknownPlan(t *testing.T) {
	cfg := testConfig()
	cfg.MaxStaged = 2
	log := impl.NewWALChecksumTruncate(cfg)
	first, err := log.BeginAppend(impl.Entry{Key: "e001", Value: 1})
	if err != nil {
		t.Fatalf("BeginAppend(e001): %v", err)
	}
	if first.ID != 1 || first.Entry.Key != "e001" || first.Generation != 0 {
		t.Fatalf("BeginAppend(e001) = %+v, want the first plan at generation zero", first)
	}
	if _, err := log.BeginAppend(impl.Entry{Key: "e002", Value: 2}); err != nil {
		t.Fatalf("BeginAppend(e002): %v", err)
	}
	if _, err := log.BeginAppend(impl.Entry{Key: "e003", Value: 3}); !errors.Is(err, impl.ErrStaged) {
		t.Fatalf("BeginAppend past the staging budget = %v, want ErrStaged", err)
	}
	if _, err := log.CommitAppend(99, 0); !errors.Is(err, impl.ErrNoPlan) {
		t.Fatalf("CommitAppend(99) = %v, want ErrNoPlan", err)
	}
	if err := log.AbortAppend(99); !errors.Is(err, impl.ErrNoPlan) {
		t.Fatalf("AbortAppend(99) = %v, want ErrNoPlan", err)
	}
	if got := log.Staged(); got != 2 {
		t.Fatalf("Staged() = %d, want 2", got)
	}
	if err := log.AbortAppend(first.ID); err != nil {
		t.Fatalf("AbortAppend(%d): %v", first.ID, err)
	}
	if got := log.Staged(); got != 1 {
		t.Fatalf("Staged() after Abort = %d, want 1", got)
	}
	if err := log.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectStaleGenerationOnCommit(t *testing.T) {
	log := newLog(t)
	fillLog(t, log, 3)
	plan, err := log.BeginAppend(impl.Entry{Key: "e004", Value: 4})
	if err != nil {
		t.Fatalf("BeginAppend(e004): %v", err)
	}
	mustAppend(t, log, "e005", 5)
	if _, err := log.CommitAppend(plan.ID, log.Generation()); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("CommitAppend after a write = %v, want ErrStaleGeneration", err)
	}
	if err := log.AbortAppend(plan.ID); err != nil {
		t.Fatalf("AbortAppend(%d): %v", plan.ID, err)
	}
	if _, err := log.BeginAppend(impl.Entry{Key: "e006", Value: 6}); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("BeginAppend with a stale generation = %v, want ErrStaleGeneration", err)
	}
	fresh, err := log.BeginAppend(impl.Entry{Key: "e006", Value: 6})
	if err != nil {
		t.Fatalf("BeginAppend(e006): %v", err)
	}
	receipt, err := log.CommitAppend(fresh.ID, log.Generation())
	if err != nil {
		t.Fatalf("CommitAppend(%d): %v", fresh.ID, err)
	}
	if receipt.Seq != 5 || receipt.Records != 5 || receipt.Watermark != 5 {
		t.Fatalf("CommitAppend = %+v, want the fifth record", receipt)
	}
	if err := log.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRecordQuotaRejectsExtraAppends(t *testing.T) {
	cfg := testConfig()
	cfg.MaxRecords = 20
	log := impl.NewWALChecksumTruncate(cfg)
	fillLog(t, log, 20)
	if got := log.Records(); got != 20 {
		t.Fatalf("Records() = %d, want 20", got)
	}
	if _, err := log.Append(impl.Entry{Key: "e020", Value: 21}); !errors.Is(err, impl.ErrFull) {
		t.Fatalf("Append past the record budget = %v, want ErrFull", err)
	}
	if got := log.Records(); got != 20 {
		t.Fatalf("Records() after a rejected append = %d, want 20", got)
	}
	if got := log.Watermark(); got != 20 {
		t.Fatalf("Watermark() after a rejected append = %d, want 20", got)
	}
	if got := log.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := log.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestStagedBudgetReopensAfterCommit(t *testing.T) {
	cfg := testConfig()
	cfg.MaxStaged = 2
	log := impl.NewWALChecksumTruncate(cfg)
	first, err := log.BeginAppend(impl.Entry{Key: "e001", Value: 1})
	if err != nil {
		t.Fatalf("BeginAppend(e001): %v", err)
	}
	second, err := log.BeginAppend(impl.Entry{Key: "e002", Value: 2})
	if err != nil {
		t.Fatalf("BeginAppend(e002): %v", err)
	}
	if _, err := log.BeginAppend(impl.Entry{Key: "e003", Value: 3}); !errors.Is(err, impl.ErrStaged) {
		t.Fatalf("BeginAppend at the staging budget = %v, want ErrStaged", err)
	}
	if _, err := log.CommitAppend(first.ID, log.Generation()); err != nil {
		t.Fatalf("CommitAppend(%d): %v", first.ID, err)
	}
	if got := log.Staged(); got != 1 {
		t.Fatalf("Staged() after Commit = %d, want 1", got)
	}
	third, err := log.BeginAppend(impl.Entry{Key: "e003", Value: 3})
	if err != nil {
		t.Fatalf("BeginAppend(e003) after Commit: %v", err)
	}
	if got := log.Staged(); got != 2 {
		t.Fatalf("Staged() = %d, want the budget to reopen to 2", got)
	}
	if _, err := log.CommitAppend(third.ID, log.Generation()); err != nil {
		t.Fatalf("CommitAppend(%d): %v", third.ID, err)
	}
	if _, err := log.CommitAppend(second.ID, log.Generation()); err != nil {
		t.Fatalf("CommitAppend(%d): %v", second.ID, err)
	}
	if got := log.Records(); got != 3 {
		t.Fatalf("Records() = %d, want 3", got)
	}
	if got := log.Staged(); got != 0 {
		t.Fatalf("Staged() = %d, want the staging area empty", got)
	}
	if err := log.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestWriteRawWithValidChecksum(t *testing.T) {
	log := newLog(t)
	payload := []byte("raw-record-1")
	receipt, err := log.WriteRaw(1, payload, log.Checksum(payload))
	if err != nil {
		t.Fatalf("WriteRaw(1): %v", err)
	}
	if receipt.Seq != 1 || receipt.Records != 1 || receipt.Bytes < 1 || receipt.Watermark != 1 {
		t.Fatalf("WriteRaw(1) = %+v, want a valid raw record", receipt)
	}
	view, ok := log.Read(1)
	if !ok || !view.Valid || view.Bytes != receipt.Bytes {
		t.Fatalf("Read(1) = %+v/%v, want the raw record", view, ok)
	}
	mustAppend(t, log, "e002", 2)
	report, err := log.Recover()
	if err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if report.Valid != 2 || report.Truncated != 0 || report.Watermark != 2 {
		t.Fatalf("Recover() = %+v, want a clean two-record prefix", report)
	}
	if got := log.Stats().Raw; got != 1 {
		t.Fatalf("Stats().Raw = %d, want 1", got)
	}
	if err := log.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsLog(t *testing.T) {
	source := newLog(t)
	fillLog(t, source, 10)
	if _, err := source.Checkpoint(); err != nil {
		t.Fatalf("Checkpoint: %v", err)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewWALChecksumTruncate(impl.Config{
		MaxRecords:     200,
		MaxSegments:    12,
		SegmentBytes:   1024,
		MaxStaged:      16,
		MaxCheckpoints: 5,
		MaxScan:        48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != source.Generation() {
		t.Fatalf("Generation() after restore = %d, want %d", got, source.Generation())
	}
	if got := fresh.Watermark(); got != 10 {
		t.Fatalf("Watermark() after restore = %d, want 10", got)
	}
	if got := fresh.Records(); got != 10 {
		t.Fatalf("Records() after restore = %d, want 10", got)
	}
	wantPrefix(t, fresh.Prefix(), 10)
	total := 0
	for _, segment := range fresh.Segments() {
		total += segment.Records
	}
	if total != 10 {
		t.Fatalf("Segments() record total = %d, want 10", total)
	}
	if got := fresh.Checkpoints(); len(got) != 1 || got[0].Watermark != 10 {
		t.Fatalf("Checkpoints() after restore = %v, want one checkpoint at ten", got)
	}
	before := fresh.Generation()
	mustAppend(t, fresh, "e011", 11)
	if got := fresh.Watermark(); got != 11 {
		t.Fatalf("Watermark() after restore and one append = %d, want 11", got)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-log-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.Generation(); got != before+1 {
			t.Fatalf("Generation() after rejected payload %d = %d, want %d", i, got, before+1)
		}
		if got := fresh.Records(); got != 11 {
			t.Fatalf("Records() after rejected payload %d = %d, want 11", i, got)
		}
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelAppendsOnDistinctKeys(t *testing.T) {
	log := newLog(t)
	const workers = 40
	var wg sync.WaitGroup
	failures := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			if _, err := log.Append(impl.Entry{Key: fmt.Sprintf("p%02d", id), Value: uint64(id)}); err != nil {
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
	if got := log.Watermark(); got != workers {
		t.Fatalf("Watermark() = %d, want %d", got, workers)
	}
	wantPrefix(t, log.Prefix(), workers)
	keys := make([]string, 0, workers)
	for seq := 1; seq <= workers; seq++ {
		view, ok := log.Read(uint64(seq))
		if !ok || !view.Valid {
			t.Fatalf("Read(%d) = %+v/%v, want a valid record", seq, view, ok)
		}
		keys = append(keys, view.Key)
	}
	slices.Sort(keys)
	for i := 0; i < workers; i++ {
		if want := fmt.Sprintf("p%02d", i); keys[i] != want {
			t.Fatalf("record keys = %v, want the %d distinct keys", keys, workers)
		}
	}
	if err := log.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
