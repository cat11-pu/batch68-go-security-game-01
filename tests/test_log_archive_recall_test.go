package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-log-archive-recall"
)

func testArchiveConfig() impl.Config {
	return impl.Config{
		MaxSegments:    8,
		MaxIndex:       8,
		MaxRecallBatch: 2,
		MaxScan:        32,
	}
}

func newArchive(t *testing.T) *impl.LogArchiveRecall {
	t.Helper()
	return impl.NewLogArchiveRecall(testArchiveConfig())
}

func mustWrite(t *testing.T, table *impl.LogArchiveRecall, id string, day uint64, bytes int) impl.SegmentView {
	t.Helper()
	view, err := table.WriteSegment(id, day, bytes)
	if err != nil {
		t.Fatalf("WriteSegment(%s, %d, %d): %v", id, day, bytes, err)
	}
	return view
}

func mustArrange(t *testing.T, table *impl.LogArchiveRecall, day uint64) impl.ArchiveReport {
	t.Helper()
	report, err := table.ArrangeArchive(day)
	if err != nil {
		t.Fatalf("ArrangeArchive(%d): %v", day, err)
	}
	checkScanned(t, report.Scanned, table.Config().MaxScan)
	return report
}

func mustQuery(t *testing.T, table *impl.LogArchiveRecall, id string, generation uint64) impl.QueryReceipt {
	t.Helper()
	receipt, err := table.Query(id, generation)
	if err != nil {
		t.Fatalf("Query(%s, %d): %v", id, generation, err)
	}
	checkScanned(t, receipt.Scanned, table.Config().MaxScan)
	return receipt
}

func mustRecall(t *testing.T, table *impl.LogArchiveRecall, id string, generation uint64) impl.RecallReceipt {
	t.Helper()
	receipt, err := table.Recall(id, generation)
	if err != nil {
		t.Fatalf("Recall(%s, %d): %v", id, generation, err)
	}
	checkScanned(t, receipt.Scanned, table.Config().MaxScan)
	return receipt
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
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

func TestNewArchiveReportsEmptyState(t *testing.T) {
	table := impl.NewLogArchiveRecall(testArchiveConfig())
	if got := table.Config(); got != testArchiveConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testArchiveConfig())
	}
	if got := table.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := table.ArchiveGeneration(); got != 0 {
		t.Fatalf("ArchiveGeneration() = %d, want 0", got)
	}
	if got := table.ArchiveWatermark(); got != 0 {
		t.Fatalf("ArchiveWatermark() = %d, want 0", got)
	}
	if got := table.RecallWatermark(); got != 0 {
		t.Fatalf("RecallWatermark() = %d, want 0", got)
	}
	if got := table.SegmentCount(); got != 0 {
		t.Fatalf("SegmentCount() = %d, want 0", got)
	}
	if got := table.LocalCount(); got != 0 {
		t.Fatalf("LocalCount() = %d, want 0", got)
	}
	if got := table.ColdCount(); got != 0 {
		t.Fatalf("ColdCount() = %d, want 0", got)
	}
	if got := table.Segments(); len(got) != 0 {
		t.Fatalf("Segments() = %v, want none", got)
	}
	if got := table.LocalSegments(); len(got) != 0 {
		t.Fatalf("LocalSegments() = %v, want none", got)
	}
	if got := table.ArchivedSegments(); len(got) != 0 {
		t.Fatalf("ArchivedSegments() = %v, want none", got)
	}
	if got := table.ArchiveIndex(); len(got) != 0 {
		t.Fatalf("ArchiveIndex() = %v, want none", got)
	}
	if got := table.Recallable(); len(got) != 0 {
		t.Fatalf("Recallable() = %v, want none", got)
	}
	if view, ok := table.Segment("s1"); ok || view.ID != "" {
		t.Fatalf("Segment(s1) = %+v/%v, want an unknown segment", view, ok)
	}
	if view, ok := table.ArchivePoint("s1"); ok || view.ID != "" {
		t.Fatalf("ArchivePoint(s1) = %+v/%v, want no index entry", view, ok)
	}
	if got := table.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := table.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := table.LastWrite(); got != (impl.SegmentView{}) {
		t.Fatalf("LastWrite() = %+v, want zero", got)
	}
	if got := table.LastArchive(); got != (impl.ArchiveReport{}) {
		t.Fatalf("LastArchive() = %+v, want zero", got)
	}
	if got := table.LastRecall(); got != (impl.RecallReceipt{}) {
		t.Fatalf("LastRecall() = %+v, want zero", got)
	}
	if got := table.LastQuery(); got != (impl.QueryReceipt{}) {
		t.Fatalf("LastQuery() = %+v, want zero", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate() on an empty table: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	table := newArchive(t)
	mustWrite(t, table, "s1", 1, 100)
	mustWrite(t, table, "s2", 2, 200)
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MaxSegments = 0 },
		func(c *impl.Config) { c.MaxIndex = 0 },
		func(c *impl.Config) { c.MaxRecallBatch = 0 },
		func(c *impl.Config) { c.MaxScan = -1 },
	} {
		cfg := testArchiveConfig()
		patch(&cfg)
		if err := table.Configure(cfg); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", cfg, err)
		}
	}
	tight := testArchiveConfig()
	tight.MaxSegments = 1
	if err := table.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the segment count = %v, want ErrConfig", err)
	}
	if got := table.Config(); got != testArchiveConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	stats := table.Stats()
	if stats.Writes != 2 || stats.Rejected != 5 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want two writes and five rejections", stats)
	}
	if got := table.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected configures to leave it at 2", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureAcceptsWiderBounds(t *testing.T) {
	table := newArchive(t)
	first := mustWrite(t, table, "s1", 1, 100)
	wide := impl.Config{
		MaxSegments:    12,
		MaxIndex:       12,
		MaxRecallBatch: 4,
		MaxScan:        48,
	}
	if err := table.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := table.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if view, ok := table.Segment("s1"); !ok || view != first {
		t.Fatalf("Segment(s1) = %+v/%v, want the written segment kept", view, ok)
	}
	mustWrite(t, table, "s2", 2, 200)
	if got := table.SegmentCount(); got != 2 {
		t.Fatalf("SegmentCount() = %d, want 2", got)
	}
	if got := table.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want configured bounds to leave the revision alone", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestWriteAndArrangeArchiveMovesSegments(t *testing.T) {
	table := newArchive(t)
	first := mustWrite(t, table, "s1", 1, 100)
	second := mustWrite(t, table, "s2", 2, 200)
	third := mustWrite(t, table, "s3", 3, 300)
	if first != (impl.SegmentView{ID: "s1", Day: 1, Bytes: 100, Place: impl.PlaceLocal, Generation: 0, Revision: 1}) {
		t.Fatalf("WriteSegment(s1) = %+v, want a local segment at revision 1", first)
	}
	if second.Place != impl.PlaceLocal || second.Revision != 2 {
		t.Fatalf("WriteSegment(s2) = %+v, want a local segment at revision 2", second)
	}
	if third.Place != impl.PlaceLocal || third.Revision != 3 {
		t.Fatalf("WriteSegment(s3) = %+v, want a local segment at revision 3", third)
	}
	if got := table.LastWrite(); got != third {
		t.Fatalf("LastWrite() = %+v, want %+v", got, third)
	}
	report := mustArrange(t, table, 2)
	report.Scanned = 0
	if report != (impl.ArchiveReport{Day: 2, Moved: 2, Generation: 1, Local: 1, Cold: 2, Revision: 4}) {
		t.Fatalf("ArrangeArchive(2) = %+v, want two segments moved at revision 4", report)
	}
	if got := table.LastArchive(); got != (impl.ArchiveReport{Day: 2, Moved: 2, Generation: 1, Local: 1, Cold: 2, Scanned: got.Scanned, Revision: 4}) {
		t.Fatalf("LastArchive() = %+v, want the accepted pass", got)
	}
	if got := table.ArchiveWatermark(); got != 2 {
		t.Fatalf("ArchiveWatermark() = %d, want 2", got)
	}
	wantStrings(t, "LocalSegments()", table.LocalSegments(), []string{"s3"})
	wantStrings(t, "ArchivedSegments()", table.ArchivedSegments(), []string{"s1", "s2"})
	wantIndex := []impl.IndexView{
		{ID: "s1", Day: 1, Generation: 1},
		{ID: "s2", Day: 2, Generation: 1},
	}
	if got := table.ArchiveIndex(); !slices.Equal(got, wantIndex) {
		t.Fatalf("ArchiveIndex() = %+v, want %+v", got, wantIndex)
	}
	if view, ok := table.ArchivePoint("s2"); !ok || view != (impl.IndexView{ID: "s2", Day: 2, Generation: 1}) {
		t.Fatalf("ArchivePoint(s2) = %+v/%v, want the cold entry", view, ok)
	}
	if view, ok := table.Segment("s1"); !ok || view.Place != impl.PlaceCold || view.Generation != 1 || view.Revision != 4 {
		t.Fatalf("Segment(s1) = %+v/%v, want the cold copy at generation 1", view, ok)
	}
	if got := table.Summary(); got != (impl.Summary{Segments: 3, Local: 1, Cold: 2, Recalled: 0, Watermark: 0, ArchiveDay: 2, Index: 2, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want one local and two cold segments", got)
	}
	if got := table.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestQueryColdSegmentRecallsIt(t *testing.T) {
	table := newArchive(t)
	mustWrite(t, table, "s1", 1, 100)
	mustWrite(t, table, "s2", 2, 200)
	mustWrite(t, table, "s3", 3, 300)
	mustArrange(t, table, 2)
	generation := table.ArchiveGeneration()
	receipt := mustQuery(t, table, "s2", generation)
	receipt.Scanned = 0
	receipt.Watermark = 0
	if receipt != (impl.QueryReceipt{ID: "s2", Day: 2, Served: impl.PlaceLocal, Recalled: true, Revision: 5}) {
		t.Fatalf("Query(s2) = %+v, want the cold segment recalled and served locally", receipt)
	}
	if view, ok := table.Segment("s2"); !ok || view.Place != impl.PlaceLocal {
		t.Fatalf("Segment(s2) = %+v/%v, want the recalled segment", view, ok)
	}
	if got := table.LocalCount(); got != 2 {
		t.Fatalf("LocalCount() = %d, want 2", got)
	}
	if view, ok := table.Segment("s1"); !ok || view.Place != impl.PlaceCold {
		t.Fatalf("Segment(s1) = %+v/%v, want the untouched cold segment", view, ok)
	}
	again := mustQuery(t, table, "s2", table.ArchiveGeneration())
	again.Scanned = 0
	again.Watermark = 0
	if again != (impl.QueryReceipt{ID: "s2", Day: 2, Served: impl.PlaceLocal, Recalled: false, Revision: 5}) {
		t.Fatalf("Query(s2) again = %+v, want a local hit without a revision change", again)
	}
	wantStrings(t, "LocalSegments()", table.LocalSegments(), []string{"s2", "s3"})
	stats := table.Stats()
	if stats.Writes != 3 || stats.Archives != 1 || stats.Queries != 2 || stats.Recalls != 1 {
		t.Fatalf("Stats() = %+v, want one query-driven recall", stats)
	}
	if got := table.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRecallMovesSegmentBackLocal(t *testing.T) {
	table := newArchive(t)
	mustWrite(t, table, "s1", 1, 100)
	mustWrite(t, table, "s2", 2, 200)
	mustArrange(t, table, 1)
	receipt := mustRecall(t, table, "s1", table.ArchiveGeneration())
	receipt.Scanned = 0
	receipt.Watermark = 0
	if receipt != (impl.RecallReceipt{ID: "s1", Day: 1, Place: impl.PlaceLocal, Local: 1, Cold: 1, Revision: 4}) {
		t.Fatalf("Recall(s1) = %+v, want the segment back local", receipt)
	}
	if got := table.LastRecall(); got.ID != "s1" || got.Place != impl.PlaceLocal {
		t.Fatalf("LastRecall() = %+v, want the accepted recall", got)
	}
	wantStrings(t, "LocalSegments()", table.LocalSegments(), []string{"s1", "s2"})
	if view, ok := table.Segment("s2"); !ok || view.Place != impl.PlaceCold {
		t.Fatalf("Segment(s2) = %+v/%v, want the untouched cold segment", view, ok)
	}
	if view, ok := table.Segment("s1"); !ok || view.Place != impl.PlaceLocal {
		t.Fatalf("Segment(s1) = %+v/%v, want the segment back local", view, ok)
	}
	if got := table.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRecallBatchWalksColdSegmentsOldestFirst(t *testing.T) {
	table := newArchive(t)
	for i, day := range []uint64{1, 2, 3, 4} {
		mustWrite(t, table, []string{"s1", "s2", "s3", "s4"}[i], day, 100*int(day))
	}
	mustArrange(t, table, 3)
	report, err := table.RecallBatch(2, table.ArchiveGeneration())
	if err != nil {
		t.Fatalf("RecallBatch(2): %v", err)
	}
	checkScanned(t, report.Scanned, table.Config().MaxScan)
	wantStrings(t, "RecallBatch(2).Recalled", report.Recalled, []string{"s1", "s2"})
	if report.Local != 3 {
		t.Fatalf("RecallBatch(2) = %+v, want three local segments", report)
	}
	wantStrings(t, "LocalSegments()", table.LocalSegments(), []string{"s1", "s2", "s4"})
	if got := table.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	stats := table.Stats()
	if stats.Writes != 4 || stats.Archives != 1 || stats.Batches != 1 || stats.Recalls != 2 {
		t.Fatalf("Stats() = %+v, want one batch recall of two segments", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadSegmentWrites(t *testing.T) {
	table := newArchive(t)
	if _, err := table.WriteSegment("", 1, 100); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("WriteSegment with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := table.WriteSegment("s1", 0, 100); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("WriteSegment on day zero = %v, want ErrArgument", err)
	}
	if _, err := table.WriteSegment("s1", 1, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("WriteSegment with an empty payload = %v, want ErrArgument", err)
	}
	mustWrite(t, table, "s1", 1, 100)
	if _, err := table.WriteSegment("s1", 2, 100); !errors.Is(err, impl.ErrDuplicateSegment) {
		t.Fatalf("repeated WriteSegment = %v, want ErrDuplicateSegment", err)
	}
	if view, ok := table.Segment("s1"); !ok || view.Day != 1 || view.Revision != 1 {
		t.Fatalf("Segment(s1) = %+v/%v, want the first write kept", view, ok)
	}
	stats := table.Stats()
	if stats.Writes != 1 || stats.Rejected != 4 || stats.Revision != 1 {
		t.Fatalf("Stats() = %+v, want one write and four rejections", stats)
	}
	if got := table.Summary(); got != (impl.Summary{Segments: 1, Local: 1, Cold: 0, Recalled: 0, Watermark: 0, ArchiveDay: 0, Index: 0, Revision: 1}) {
		t.Fatalf("Summary() = %+v, want one local segment", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectRepeatedArchiveAndEmptyPass(t *testing.T) {
	table := newArchive(t)
	mustWrite(t, table, "s1", 3, 300)
	if _, err := table.ArrangeArchive(2); !errors.Is(err, impl.ErrNothingToArchive) {
		t.Fatalf("ArrangeArchive before the segment day = %v, want ErrNothingToArchive", err)
	}
	report := mustArrange(t, table, 3)
	report.Scanned = 0
	if report != (impl.ArchiveReport{Day: 3, Moved: 1, Generation: 1, Local: 0, Cold: 1, Revision: 2}) {
		t.Fatalf("ArrangeArchive(3) = %+v, want one segment moved at revision 2", report)
	}
	if _, err := table.ArrangeArchive(3); !errors.Is(err, impl.ErrArchiveOrder) {
		t.Fatalf("repeated ArrangeArchive = %v, want ErrArchiveOrder", err)
	}
	if _, err := table.ArrangeArchive(2); !errors.Is(err, impl.ErrArchiveOrder) {
		t.Fatalf("backward ArrangeArchive = %v, want ErrArchiveOrder", err)
	}
	if got := table.ArchiveWatermark(); got != 3 {
		t.Fatalf("ArchiveWatermark() = %d, want rejected passes to leave it at 3", got)
	}
	if got := table.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected passes to leave it at 2", got)
	}
	stats := table.Stats()
	if stats.Archives != 1 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want one archive and three rejections", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectRecallOfLocalAndUnknownSegments(t *testing.T) {
	table := newArchive(t)
	mustWrite(t, table, "s1", 1, 100)
	mustWrite(t, table, "s2", 2, 200)
	mustArrange(t, table, 2)
	if _, err := table.Recall("s1", table.ArchiveGeneration()); err != nil {
		t.Fatalf("Recall(s1): %v", err)
	}
	if _, err := table.Recall("s1", table.ArchiveGeneration()); !errors.Is(err, impl.ErrAlreadyLocal) {
		t.Fatalf("repeated Recall = %v, want ErrAlreadyLocal", err)
	}
	if _, err := table.Recall("ghost", table.ArchiveGeneration()); !errors.Is(err, impl.ErrUnknownSegment) {
		t.Fatalf("Recall of an unknown segment = %v, want ErrUnknownSegment", err)
	}
	if _, err := table.RecallBatch(0, table.ArchiveGeneration()); !errors.Is(err, impl.ErrRecallLimit) {
		t.Fatalf("RecallBatch with a zero limit = %v, want ErrRecallLimit", err)
	}
	if got := table.LocalCount(); got != 1 {
		t.Fatalf("LocalCount() = %d, want 1", got)
	}
	if view, ok := table.Segment("s2"); !ok || view.Place != impl.PlaceCold {
		t.Fatalf("Segment(s2) = %+v/%v, want the untouched cold segment", view, ok)
	}
	if got := table.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want rejected recalls to leave it at 4", got)
	}
	stats := table.Stats()
	if stats.Recalls != 1 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want one recall and three rejections", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSegmentAndIndexQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxSegments:    3,
		MaxIndex:       6,
		MaxRecallBatch: 2,
		MaxScan:        32,
	}
	table := impl.NewLogArchiveRecall(cfg)
	for i, day := range []uint64{1, 1, 1} {
		mustWrite(t, table, []string{"s1", "s2", "s3"}[i], day, 100)
	}
	if _, err := table.WriteSegment("s4", 1, 100); !errors.Is(err, impl.ErrSegmentLimit) {
		t.Fatalf("WriteSegment past the segment budget = %v, want ErrSegmentLimit", err)
	}
	mustArrange(t, table, 1)
	tightIndex := cfg
	tightIndex.MaxIndex = 2
	if err := table.Configure(tightIndex); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the index depth = %v, want ErrConfig", err)
	}
	tightSegments := cfg
	tightSegments.MaxIndex = 6
	tightSegments.MaxSegments = 2
	if err := table.Configure(tightSegments); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the segment count = %v, want ErrConfig", err)
	}
	wide := impl.Config{MaxSegments: 4, MaxIndex: 6, MaxRecallBatch: 2, MaxScan: 32}
	if err := table.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	mustWrite(t, table, "s4", 2, 100)
	if got := table.SegmentCount(); got != 4 {
		t.Fatalf("SegmentCount() = %d, want 4", got)
	}
	if got := table.IndexCount(); got != 3 {
		t.Fatalf("IndexCount() = %d, want 3", got)
	}
	if got := table.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	stats := table.Stats()
	if stats.Writes != 4 || stats.Archives != 1 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want four writes and three rejections", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRecallBatchBudgetAndScanBudget(t *testing.T) {
	table := newArchive(t)
	for i, day := range []uint64{1, 2, 3, 4} {
		mustWrite(t, table, []string{"s1", "s2", "s3", "s4"}[i], day, 100*int(day))
	}
	mustArrange(t, table, 4)
	if _, err := table.RecallBatch(3, table.ArchiveGeneration()); !errors.Is(err, impl.ErrRecallLimit) {
		t.Fatalf("RecallBatch above the batch budget = %v, want ErrRecallLimit", err)
	}
	report, err := table.RecallBatch(2, table.ArchiveGeneration())
	if err != nil {
		t.Fatalf("RecallBatch(2): %v", err)
	}
	checkScanned(t, report.Scanned, table.Config().MaxScan)
	wantStrings(t, "RecallBatch(2).Recalled", report.Recalled, []string{"s1", "s2"})
	if report.Local != 2 {
		t.Fatalf("RecallBatch(2) = %+v, want two local segments", report)
	}
	stats := table.Stats()
	if stats.Batches != 1 || stats.Recalls != 2 || stats.Rejected != 1 || stats.Writes != 4 {
		t.Fatalf("Stats() = %+v, want one batch recall of two segments", stats)
	}
	if got := table.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsArchive(t *testing.T) {
	source := newArchive(t)
	mustWrite(t, source, "s1", 1, 100)
	mustWrite(t, source, "s2", 2, 200)
	mustWrite(t, source, "s3", 3, 300)
	mustArrange(t, source, 2)
	mustQuery(t, source, "s1", source.ArchiveGeneration())
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewLogArchiveRecall(impl.Config{
		MaxSegments:    12,
		MaxIndex:       12,
		MaxRecallBatch: 4,
		MaxScan:        48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testArchiveConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 5 {
		t.Fatalf("Generation() after restore = %d, want 5", got)
	}
	if got := fresh.SegmentCount(); got != 3 {
		t.Fatalf("SegmentCount() after restore = %d, want 3", got)
	}
	if got := fresh.LocalCount(); got != 2 {
		t.Fatalf("LocalCount() after restore = %d, want 2", got)
	}
	wantStrings(t, "LocalSegments() after restore", fresh.LocalSegments(), []string{"s1", "s3"})
	if view, ok := fresh.Segment("s1"); !ok || view.Place != impl.PlaceLocal {
		t.Fatalf("Segment(s1) after restore = %+v/%v, want the recalled segment", view, ok)
	}
	if view, ok := fresh.Segment("s2"); !ok || view.Place != impl.PlaceCold {
		t.Fatalf("Segment(s2) after restore = %+v/%v, want the cold segment", view, ok)
	}
	if got := fresh.ArchiveWatermark(); got != 2 {
		t.Fatalf("ArchiveWatermark() after restore = %d, want 2", got)
	}
	stats := fresh.Stats()
	if stats.Writes != 3 || stats.Archives != 1 || stats.Queries != 1 || stats.Recalls != 1 || stats.Restores != 1 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	mustQuery(t, fresh, "s2", fresh.ArchiveGeneration())
	if got := fresh.LocalCount(); got != 3 {
		t.Fatalf("LocalCount() after the restored query = %d, want 3", got)
	}
	wantStrings(t, "LocalSegments() after the restored query", fresh.LocalSegments(), []string{"s1", "s2", "s3"})
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	source := newArchive(t)
	mustWrite(t, source, "s1", 1, 100)
	mustWrite(t, source, "s2", 2, 200)
	mustArrange(t, source, 1)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := impl.NewLogArchiveRecall(testArchiveConfig())
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Generation(); got != 3 {
		t.Fatalf("Generation() after restore = %d, want 3", got)
	}
	for i, payload := range [][]byte{nil, []byte("not-an-archive-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.Generation(); got != 3 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 3", i, got)
		}
		if view, ok := fresh.Segment("s1"); !ok || view.Place != impl.PlaceCold {
			t.Fatalf("Segment(s1) after rejected payload %d = %+v/%v, want the cold segment", i, view, ok)
		}
		if got := fresh.LocalCount(); got != 1 {
			t.Fatalf("LocalCount() after rejected payload %d = %d, want 1", i, got)
		}
		if got := fresh.ColdCount(); got != 1 {
			t.Fatalf("ColdCount() after rejected payload %d = %d, want 1", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelWritesOnDistinctSegments(t *testing.T) {
	table := newArchive(t)
	ids := []string{"s1", "s2", "s3", "s4", "s5", "s6"}
	var wg sync.WaitGroup
	failures := make(chan error, len(ids))
	for i, id := range ids {
		wg.Add(1)
		go func(id string, day uint64) {
			defer wg.Done()
			if _, err := table.WriteSegment(id, day, 100); err != nil {
				failures <- err
			}
		}(id, uint64(i+1))
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("WriteSegment: %v", err)
	}
	if got := table.SegmentCount(); got != 6 {
		t.Fatalf("SegmentCount() = %d, want 6", got)
	}
	if got := table.LocalCount(); got != 6 {
		t.Fatalf("LocalCount() = %d, want 6", got)
	}
	if got := table.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	stats := table.Stats()
	if stats.Writes != 6 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want six distinct writes", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
