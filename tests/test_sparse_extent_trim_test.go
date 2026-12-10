package task

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-sparse-extent-trim"
)

func testExtentConfig() impl.Config {
	return impl.Config{
		MaxExtents:     12,
		ExtentBytes:    1024,
		MaxPlans:       4,
		MaxBatch:       4,
		MaxCheckpoints: 2,
		MaxScan:        48,
	}
}

func newVolume(t *testing.T) *impl.SparseExtentTrim {
	t.Helper()
	return impl.NewSparseExtentTrim(testExtentConfig())
}

func allocateExtent(t *testing.T, vol *impl.SparseExtentTrim, want int32) impl.Allocation {
	t.Helper()
	allocation, err := vol.Allocate()
	if err != nil {
		t.Fatalf("Allocate(): %v", err)
	}
	if allocation.Index != want {
		t.Fatalf("Allocate() granted extent %d, want %d", allocation.Index, want)
	}
	return allocation
}

func writeExtent(t *testing.T, vol *impl.SparseExtentTrim, index int32, payload string) impl.WriteReceipt {
	t.Helper()
	receipt, err := vol.Write(index, []byte(payload))
	if err != nil {
		t.Fatalf("Write(%d, %d bytes): %v", index, len(payload), err)
	}
	return receipt
}

func zeroExtent(t *testing.T, vol *impl.SparseExtentTrim, index int32) impl.WriteReceipt {
	t.Helper()
	receipt, err := vol.Zero(index)
	if err != nil {
		t.Fatalf("Zero(%d): %v", index, err)
	}
	return receipt
}

func beginTrim(t *testing.T, vol *impl.SparseExtentTrim) impl.TrimPlan {
	t.Helper()
	plan, err := vol.BeginTrim()
	if err != nil {
		t.Fatalf("BeginTrim(): %v", err)
	}
	checkScanned(t, plan.Scanned, vol.Config().MaxScan)
	if plan.ID == 0 {
		t.Fatalf("BeginTrim() returned plan identifier zero")
	}
	return plan
}

func commitTrim(t *testing.T, vol *impl.SparseExtentTrim, id, generation uint64) impl.TrimReport {
	t.Helper()
	report, err := vol.CommitTrim(id, generation)
	if err != nil {
		t.Fatalf("CommitTrim(%d, %d): %v", id, generation, err)
	}
	checkScanned(t, report.Scanned, vol.Config().MaxScan)
	if got := vol.LastTrim(); got != report {
		t.Fatalf("LastTrim() = %+v, want the report just returned %+v", got, report)
	}
	return report
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func checkBitmap(t *testing.T, got []uint64, words int, want []int32) {
	t.Helper()
	if len(got) != words {
		t.Fatalf("bitmap has %d words, want %d", len(got), words)
	}
	seen := 0
	for _, index := range want {
		if index < 0 || int(index) >= words*64 {
			t.Fatalf("test asks for bit %d outside the bitmap", index)
		}
		if got[index/64]&(uint64(1)<<(uint(index)%64)) == 0 {
			t.Fatalf("bitmap %v does not hold candidate %d", got, index)
		}
	}
	for _, word := range got {
		seen += popcount(word)
	}
	if seen != len(want) {
		t.Fatalf("bitmap %v holds %d candidates, want %d", got, seen, len(want))
	}
}

func popcount(word uint64) int {
	count := 0
	for word != 0 {
		word &= word - 1
		count++
	}
	return count
}

func TestNewVolumeReportsEmptyState(t *testing.T) {
	vol := impl.NewSparseExtentTrim(testExtentConfig())
	if got := vol.Config(); got != testExtentConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testExtentConfig())
	}
	if got := vol.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := vol.ExtentCount(); got != 12 {
		t.Fatalf("ExtentCount() = %d, want 12", got)
	}
	if got := vol.LiveCount(); got != 0 {
		t.Fatalf("LiveCount() = %d, want 0", got)
	}
	if got := vol.FreeCount(); got != 12 {
		t.Fatalf("FreeCount() = %d, want 12", got)
	}
	if view, ok := vol.Extent(0); ok || view.Index != 0 || view.Bytes != 0 {
		t.Fatalf("Extent(0) = %+v/%v, want no extent", view, ok)
	}
	if got := vol.Extents(); len(got) != 0 {
		t.Fatalf("Extents() = %+v, want none", got)
	}
	if got := vol.PendingTrims(); len(got) != 0 {
		t.Fatalf("PendingTrims() = %+v, want none", got)
	}
	if got := vol.TrimWatermark(); got != 0 {
		t.Fatalf("TrimWatermark() = %d, want 0", got)
	}
	if got := vol.Checkpoints(); len(got) != 0 {
		t.Fatalf("Checkpoints() = %+v, want none", got)
	}
	if got := vol.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := vol.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := vol.LastTrim(); got != (impl.TrimReport{}) {
		t.Fatalf("LastTrim() = %+v, want zero", got)
	}
	if got := vol.LastWrite(); got != (impl.WriteReceipt{}) {
		t.Fatalf("LastWrite() = %+v, want zero", got)
	}
	if err := vol.Validate(); err != nil {
		t.Fatalf("Validate() on an empty volume: %v", err)
	}
}

func TestConfigureWidensBounds(t *testing.T) {
	vol := newVolume(t)
	wide := impl.Config{
		MaxExtents:     20,
		ExtentBytes:    4096,
		MaxPlans:       6,
		MaxBatch:       6,
		MaxCheckpoints: 3,
		MaxScan:        64,
	}
	if err := vol.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := vol.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if got := vol.Generation(); got != 0 {
		t.Fatalf("Generation() after a configure = %d, want 0", got)
	}
	for index := int32(0); index < 5; index++ {
		allocateExtent(t, vol, index)
	}
	receipt := writeExtent(t, vol, 0, strings.Repeat("x", 2048))
	if receipt != (impl.WriteReceipt{Index: 0, Added: 2048, Bytes: 2048, ExtentGen: 1, Writes: 1, Revision: 6}) {
		t.Fatalf("Write(0, 2048 bytes) = %+v, want a full extent at revision 6", receipt)
	}
	if view, ok := vol.Extent(0); !ok || view != (impl.ExtentView{Index: 0, Bytes: 2048, Generation: 1, Writes: 1}) {
		t.Fatalf("Extent(0) = %+v/%v, want the written extent", view, ok)
	}
	if got := vol.ExtentCount(); got != 20 {
		t.Fatalf("ExtentCount() = %d, want 20 after the wider configure", got)
	}
	if got := vol.FreeCount(); got != 15 {
		t.Fatalf("FreeCount() = %d, want 15", got)
	}
	if got := vol.Summary(); got != (impl.Summary{Live: 5, Zero: 4, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want five extents of which four are empty", got)
	}
	stats := vol.Stats()
	if stats.Allocations != 5 || stats.Writes != 1 || stats.Rejected != 0 || stats.Live != 5 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want five allocations and one write", stats)
	}
	if err := vol.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureRejectsBoundsBelowUsage(t *testing.T) {
	vol := newVolume(t)
	allocateExtent(t, vol, 0)
	allocateExtent(t, vol, 1)
	writeExtent(t, vol, 0, "0123456789")
	beginTrim(t, vol)
	beginTrim(t, vol)
	belowLive := testExtentConfig()
	belowLive.MaxExtents = 1
	if err := vol.Configure(belowLive); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the allocated extents = %v, want ErrConfig", err)
	}
	belowHeld := testExtentConfig()
	belowHeld.ExtentBytes = 8
	if err := vol.Configure(belowHeld); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the held payload = %v, want ErrConfig", err)
	}
	if err := vol.Configure(impl.Config{MaxExtents: 12, MaxPlans: 4, MaxBatch: 4, MaxCheckpoints: 2, MaxScan: 48}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure without an extent size = %v, want ErrConfig", err)
	}
	negativeScan := testExtentConfig()
	negativeScan.MaxScan = -1
	if err := vol.Configure(negativeScan); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative scan budget = %v, want ErrConfig", err)
	}
	belowPlans := testExtentConfig()
	belowPlans.MaxPlans = 1
	if err := vol.Configure(belowPlans); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the staged scans = %v, want ErrConfig", err)
	}
	if got := vol.Config(); got != testExtentConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, testExtentConfig())
	}
	if got := vol.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want rejected configures to leave it at 3", got)
	}
	if got := len(vol.PendingTrims()); got != 2 {
		t.Fatalf("PendingTrims() holds %d scans, want 2", got)
	}
	if got := vol.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if err := vol.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAllocateWriteZeroFree(t *testing.T) {
	vol := newVolume(t)
	if got := allocateExtent(t, vol, 0); got != (impl.Allocation{Index: 0, Generation: 1, Live: 1, Free: 11, Revision: 1}) {
		t.Fatalf("Allocate() = %+v, want the first slot at revision 1", got)
	}
	if got := allocateExtent(t, vol, 1); got != (impl.Allocation{Index: 1, Generation: 2, Live: 2, Free: 10, Revision: 2}) {
		t.Fatalf("Allocate() = %+v, want the second slot at revision 2", got)
	}
	if got := allocateExtent(t, vol, 2); got.Generation != 3 || got.Revision != 3 {
		t.Fatalf("Allocate() = %+v, want the third generation", got)
	}
	if got := writeExtent(t, vol, 0, "alpha"); got != (impl.WriteReceipt{Index: 0, Added: 5, Bytes: 5, ExtentGen: 1, Writes: 1, Revision: 4}) {
		t.Fatalf("Write(0, alpha) = %+v, want five bytes at revision 4", got)
	}
	if got := writeExtent(t, vol, 0, "beta!"); got != (impl.WriteReceipt{Index: 0, Added: 5, Bytes: 10, ExtentGen: 1, Writes: 2, Revision: 5}) {
		t.Fatalf("Write(0, beta!) = %+v, want ten bytes at revision 5", got)
	}
	if view, ok := vol.Extent(0); !ok || view != (impl.ExtentView{Index: 0, Bytes: 10, Generation: 1, Writes: 2}) {
		t.Fatalf("Extent(0) = %+v/%v, want ten bytes over two writes", view, ok)
	}
	if got := zeroExtent(t, vol, 1); got != (impl.WriteReceipt{Index: 1, Added: 0, Bytes: 0, ExtentGen: 2, Writes: 1, Revision: 6}) {
		t.Fatalf("Zero(1) = %+v, want an empty extent at revision 6", got)
	}
	released, err := vol.Free(2)
	if err != nil {
		t.Fatalf("Free(2): %v", err)
	}
	if released != (impl.FreeReceipt{Index: 2, Live: 2, Free: 10, Revision: 7}) {
		t.Fatalf("Free(2) = %+v, want two live extents at revision 7", released)
	}
	if got := allocateExtent(t, vol, 2); got != (impl.Allocation{Index: 2, Generation: 4, Live: 3, Free: 9, Revision: 8}) {
		t.Fatalf("Allocate() after the release = %+v, want the reused slot with a new generation", got)
	}
	want := []impl.ExtentView{
		{Index: 0, Bytes: 10, Generation: 1, Writes: 2},
		{Index: 1, Bytes: 0, Generation: 2, Writes: 1},
		{Index: 2, Bytes: 0, Generation: 4, Writes: 0},
	}
	if got := vol.Extents(); !slices.Equal(got, want) {
		t.Fatalf("Extents() = %+v, want %+v", got, want)
	}
	if got := vol.LiveCount(); got != 3 {
		t.Fatalf("LiveCount() = %d, want 3", got)
	}
	if got := vol.FreeCount(); got != 9 {
		t.Fatalf("FreeCount() = %d, want 9", got)
	}
	if got := vol.Summary(); got != (impl.Summary{Live: 3, Zero: 2, Revision: 8}) {
		t.Fatalf("Summary() = %+v, want three extents of which two are empty", got)
	}
	stats := vol.Stats()
	if stats.Allocations != 4 || stats.Writes != 2 || stats.Zeros != 1 || stats.Frees != 1 || stats.Rejected != 0 || stats.Live != 3 || stats.Revision != 8 {
		t.Fatalf("Stats() = %+v, want four allocations, two writes, one zero and one release", stats)
	}
	if got := vol.LastWrite(); got != (impl.WriteReceipt{Index: 1, Added: 0, Bytes: 0, ExtentGen: 2, Writes: 1, Revision: 6}) {
		t.Fatalf("LastWrite() = %+v, want the zero fill", got)
	}
	if err := vol.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTrimScanStagesCandidates(t *testing.T) {
	vol := newVolume(t)
	for index := int32(0); index < 4; index++ {
		allocateExtent(t, vol, index)
	}
	writeExtent(t, vol, 0, "keep")
	zeroExtent(t, vol, 2)
	writeExtent(t, vol, 3, "keep")
	plan := beginTrim(t, vol)
	if plan.ID != 1 || plan.Generation != 4 || plan.Candidates != 2 || plan.Watermark != 0 {
		t.Fatalf("BeginTrim() = %+v, want one scan over four allocations with two candidates", plan)
	}
	preview, ok := vol.TrimPreview(plan.ID)
	if !ok {
		t.Fatalf("TrimPreview(%d) reports no staged scan", plan.ID)
	}
	if preview.ID != plan.ID || preview.Generation != 4 || preview.Candidates != 2 || preview.Watermark != 0 {
		t.Fatalf("TrimPreview(%d) = %+v, want the staged scan shape", plan.ID, preview)
	}
	checkBitmap(t, preview.Bitmap, 1, []int32{1, 2})
	if got := len(vol.PendingTrims()); got != 1 {
		t.Fatalf("PendingTrims() holds %d scans, want 1", got)
	}
	report := commitTrim(t, vol, plan.ID, plan.Generation)
	if report != (impl.TrimReport{
		ID: plan.ID, Trimmed: 2, Deferred: 0, Released: 2048, Low: 1, High: 2, Watermark: 8, Scanned: 4, Revision: 8,
	}) {
		t.Fatalf("CommitTrim = %+v, want two extents released at revision 8", report)
	}
	if got := vol.TrimWatermark(); got != 8 {
		t.Fatalf("TrimWatermark() = %d, want the revision of the committed pass", got)
	}
	if got := vol.LiveCount(); got != 4 {
		t.Fatalf("LiveCount() = %d, want trimming to keep the logical extents", got)
	}
	if got := vol.FreeCount(); got != 8 {
		t.Fatalf("FreeCount() = %d, want 8", got)
	}
	if view, ok := vol.Extent(1); !ok || view != (impl.ExtentView{Index: 1, Bytes: 0, Generation: 2, Writes: 0}) {
		t.Fatalf("Extent(1) = %+v/%v, want the released extent kept as an empty one", view, ok)
	}
	if got := vol.Summary(); got != (impl.Summary{Live: 4, Zero: 2, Watermark: 8, Revision: 8}) {
		t.Fatalf("Summary() = %+v, want the committed watermark", got)
	}
	stats := vol.Stats()
	if stats.Trims != 1 || stats.Trimmed != 2 || stats.Released != 2048 || stats.Scanned != 4 || stats.Revision != 8 {
		t.Fatalf("Stats() = %+v, want one pass of two extents", stats)
	}
	if err := vol.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTrimAbortKeepsCandidates(t *testing.T) {
	vol := newVolume(t)
	allocateExtent(t, vol, 0)
	allocateExtent(t, vol, 1)
	writeExtent(t, vol, 1, "data")
	plan := beginTrim(t, vol)
	if plan.Generation != 2 || plan.Candidates != 1 || plan.Scanned != 2 {
		t.Fatalf("BeginTrim() = %+v, want the scan to start from allocation generation 2", plan)
	}
	if err := vol.AbortTrim(plan.ID); err != nil {
		t.Fatalf("AbortTrim(%d): %v", plan.ID, err)
	}
	if got := len(vol.PendingTrims()); got != 0 {
		t.Fatalf("PendingTrims() holds %d scans, want none after the abort", got)
	}
	if got := vol.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want the abort to leave it at 3", got)
	}
	if _, err := vol.CommitTrim(plan.ID, plan.Generation); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("CommitTrim of an aborted scan = %v, want ErrUnknownPlan", err)
	}
	second := beginTrim(t, vol)
	if second.ID != plan.ID+1 || second.Candidates != 1 || second.Scanned != 2 {
		t.Fatalf("BeginTrim() after the abort = %+v, want the same candidate from a new scan", second)
	}
	report := commitTrim(t, vol, second.ID, second.Generation)
	if report != (impl.TrimReport{
		ID: second.ID, Trimmed: 1, Deferred: 0, Released: 1024, Low: 0, High: 0, Watermark: 4, Scanned: 2, Revision: 4,
	}) {
		t.Fatalf("CommitTrim = %+v, want the single empty extent released at revision 4", report)
	}
	stats := vol.Stats()
	if stats.Trims != 1 || stats.Aborts != 1 || stats.Trimmed != 1 || stats.Rejected != 1 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want one trim, one abort and one rejection", stats)
	}
	if err := vol.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRecordsWatermark(t *testing.T) {
	vol := newVolume(t)
	allocateExtent(t, vol, 0)
	allocateExtent(t, vol, 1)
	writeExtent(t, vol, 0, "payload")
	plan := beginTrim(t, vol)
	report := commitTrim(t, vol, plan.ID, plan.Generation)
	first, err := vol.Checkpoint()
	if err != nil {
		t.Fatalf("Checkpoint(): %v", err)
	}
	if first != (impl.CheckpointView{ID: 1, Watermark: report.Watermark, Live: 2, Generation: 4, Revision: 4}) {
		t.Fatalf("Checkpoint() = %+v, want the watermark of the committed pass", first)
	}
	if got := vol.Checkpoints(); len(got) != 1 || got[0] != first {
		t.Fatalf("Checkpoints() = %+v, want the retained checkpoint", got)
	}
	writeExtent(t, vol, 0, "more")
	second, err := vol.Checkpoint()
	if err != nil {
		t.Fatalf("Checkpoint(): %v", err)
	}
	if second != (impl.CheckpointView{ID: 2, Watermark: 4, Live: 2, Generation: 5, Revision: 5}) {
		t.Fatalf("Checkpoint() = %+v, want the watermark kept while the revision moved", second)
	}
	third, err := vol.Checkpoint()
	if err != nil {
		t.Fatalf("Checkpoint(): %v", err)
	}
	if third.ID != 3 || third.Generation != 5 {
		t.Fatalf("Checkpoint() = %+v, want the third checkpoint at revision 5", third)
	}
	retained := vol.Checkpoints()
	if len(retained) != 2 || retained[0] != second || retained[1] != third {
		t.Fatalf("Checkpoints() = %+v, want the two most recent checkpoints", retained)
	}
	if got := vol.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want checkpoints to leave it at 5", got)
	}
	if got := vol.Summary().Checkpoints; got != 2 {
		t.Fatalf("Summary().Checkpoints = %d, want 2", got)
	}
	if err := vol.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectInvalidExtentArguments(t *testing.T) {
	vol := impl.NewSparseExtentTrim(impl.Config{
		MaxExtents:     6,
		ExtentBytes:    32,
		MaxPlans:       2,
		MaxBatch:       2,
		MaxCheckpoints: 1,
		MaxScan:        24,
	})
	if _, err := vol.Write(0, []byte("x")); !errors.Is(err, impl.ErrExtentFree) {
		t.Fatalf("Write on a free extent = %v, want ErrExtentFree", err)
	}
	if _, err := vol.Zero(0); !errors.Is(err, impl.ErrExtentFree) {
		t.Fatalf("Zero on a free extent = %v, want ErrExtentFree", err)
	}
	if _, err := vol.Free(0); !errors.Is(err, impl.ErrExtentFree) {
		t.Fatalf("Free on a free extent = %v, want ErrExtentFree", err)
	}
	allocateExtent(t, vol, 0)
	if _, err := vol.Write(-1, []byte("x")); !errors.Is(err, impl.ErrExtentRange) {
		t.Fatalf("Write on a negative index = %v, want ErrExtentRange", err)
	}
	if _, err := vol.Write(6, []byte("x")); !errors.Is(err, impl.ErrExtentRange) {
		t.Fatalf("Write past the extent table = %v, want ErrExtentRange", err)
	}
	if _, err := vol.Write(0, nil); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Write without payload = %v, want ErrArgument", err)
	}
	if _, err := vol.Write(0, make([]byte, 33)); !errors.Is(err, impl.ErrExtentFull) {
		t.Fatalf("Write above the extent size = %v, want ErrExtentFull", err)
	}
	if _, err := vol.Write(0, make([]byte, 32)); err != nil {
		t.Fatalf("Write filling the extent: %v", err)
	}
	if _, err := vol.Write(0, []byte("x")); !errors.Is(err, impl.ErrExtentFull) {
		t.Fatalf("Write past a full extent = %v, want ErrExtentFull", err)
	}
	if view, ok := vol.Extent(0); !ok || view != (impl.ExtentView{Index: 0, Bytes: 32, Generation: 1, Writes: 1}) {
		t.Fatalf("Extent(0) = %+v/%v, want the full extent untouched by rejections", view, ok)
	}
	if got := vol.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected writes to leave it at 2", got)
	}
	if got := vol.Stats().Rejected; got != 8 {
		t.Fatalf("Stats().Rejected = %d, want 8", got)
	}
	if err := vol.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectTrimCommits(t *testing.T) {
	vol := newVolume(t)
	allocateExtent(t, vol, 0)
	allocateExtent(t, vol, 1)
	writeExtent(t, vol, 0, "keep")
	plan := beginTrim(t, vol)
	if _, err := vol.CommitTrim(plan.ID, plan.Generation-1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("CommitTrim with an older generation = %v, want ErrStaleGeneration", err)
	}
	if _, err := vol.CommitTrim(plan.ID+40, plan.Generation); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("CommitTrim of an unknown scan = %v, want ErrUnknownPlan", err)
	}
	first := commitTrim(t, vol, plan.ID, plan.Generation)
	if first.Trimmed != 1 || first.Revision != 4 {
		t.Fatalf("CommitTrim = %+v, want the single candidate released at revision 4", first)
	}
	if _, err := vol.CommitTrim(plan.ID, plan.Generation); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("second CommitTrim of the same scan = %v, want ErrUnknownPlan", err)
	}
	if err := vol.AbortTrim(plan.ID); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("AbortTrim of a committed scan = %v, want ErrUnknownPlan", err)
	}
	if err := vol.AbortTrim(plan.ID + 40); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("AbortTrim of an unknown scan = %v, want ErrUnknownPlan", err)
	}
	second := beginTrim(t, vol)
	if err := vol.AbortTrim(second.ID); err != nil {
		t.Fatalf("AbortTrim(%d): %v", second.ID, err)
	}
	if _, err := vol.CommitTrim(second.ID, second.Generation); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("CommitTrim after the abort = %v, want ErrUnknownPlan", err)
	}
	if got := vol.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want rejected commits to leave it at 4", got)
	}
	if got := vol.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if err := vol.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestExtentCapacityAndReuse(t *testing.T) {
	vol := impl.NewSparseExtentTrim(impl.Config{
		MaxExtents:     4,
		ExtentBytes:    64,
		MaxPlans:       2,
		MaxBatch:       2,
		MaxCheckpoints: 1,
		MaxScan:        20,
	})
	for index := int32(0); index < 4; index++ {
		allocateExtent(t, vol, index)
	}
	if _, err := vol.Allocate(); !errors.Is(err, impl.ErrExtentLimit) {
		t.Fatalf("Allocate past the extent table = %v, want ErrExtentLimit", err)
	}
	released, err := vol.Free(1)
	if err != nil {
		t.Fatalf("Free(1): %v", err)
	}
	if released != (impl.FreeReceipt{Index: 1, Live: 3, Free: 1, Revision: 5}) {
		t.Fatalf("Free(1) = %+v, want one free slot at revision 5", released)
	}
	if got := allocateExtent(t, vol, 1); got != (impl.Allocation{Index: 1, Generation: 5, Live: 4, Free: 0, Revision: 6}) {
		t.Fatalf("Allocate() after the release = %+v, want the reused slot at revision 6", got)
	}
	if got := vol.FreeCount(); got != 0 {
		t.Fatalf("FreeCount() = %d, want 0", got)
	}
	stats := vol.Stats()
	if stats.Allocations != 5 || stats.Frees != 1 || stats.Rejected != 1 || stats.Live != 4 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want five allocations and one release", stats)
	}
	if err := vol.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTrimBatchBudget(t *testing.T) {
	vol := impl.NewSparseExtentTrim(impl.Config{
		MaxExtents:     8,
		ExtentBytes:    512,
		MaxPlans:       1,
		MaxBatch:       2,
		MaxCheckpoints: 1,
		MaxScan:        40,
	})
	for index := int32(0); index < 5; index++ {
		allocateExtent(t, vol, index)
	}
	plan := beginTrim(t, vol)
	if plan.Candidates != 5 || plan.Scanned != 5 || plan.Generation != 5 {
		t.Fatalf("BeginTrim() = %+v, want five candidates over five allocations", plan)
	}
	if _, err := vol.BeginTrim(); !errors.Is(err, impl.ErrPlanLimit) {
		t.Fatalf("BeginTrim past the staging budget = %v, want ErrPlanLimit", err)
	}
	first := commitTrim(t, vol, plan.ID, plan.Generation)
	if first != (impl.TrimReport{
		ID: plan.ID, Trimmed: 2, Deferred: 3, Released: 1024, Low: 0, High: 1, Watermark: 6, Scanned: 5, Revision: 6,
	}) {
		t.Fatalf("CommitTrim = %+v, want the two lowest candidates released at revision 6", first)
	}
	secondPlan := beginTrim(t, vol)
	if secondPlan.Candidates != 3 {
		t.Fatalf("BeginTrim() = %+v, want the three deferred candidates staged again", secondPlan)
	}
	second := commitTrim(t, vol, secondPlan.ID, secondPlan.Generation)
	if second.Trimmed != 2 || second.Deferred != 1 || second.Low != 2 || second.High != 3 || second.Revision != 7 {
		t.Fatalf("CommitTrim = %+v, want the next two candidates released in ascending order", second)
	}
	thirdPlan := beginTrim(t, vol)
	if thirdPlan.Candidates != 1 {
		t.Fatalf("BeginTrim() = %+v, want the last candidate", thirdPlan)
	}
	third := commitTrim(t, vol, thirdPlan.ID, thirdPlan.Generation)
	if third.Trimmed != 1 || third.Deferred != 0 || third.Low != 4 || third.High != 4 || third.Watermark != 8 {
		t.Fatalf("CommitTrim = %+v, want the last candidate released at revision 8", third)
	}
	stats := vol.Stats()
	if stats.Trims != 3 || stats.Trimmed != 5 || stats.Released != 2560 || stats.Rejected != 1 || stats.Scanned != 5 {
		t.Fatalf("Stats() = %+v, want three passes releasing five extents", stats)
	}
	if got := vol.Summary(); got != (impl.Summary{Live: 5, Zero: 5, Watermark: 8, Revision: 8}) {
		t.Fatalf("Summary() = %+v, want five empty extents at the committed watermark", got)
	}
	if err := vol.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsVolume(t *testing.T) {
	source := newVolume(t)
	allocateExtent(t, source, 0)
	allocateExtent(t, source, 1)
	allocateExtent(t, source, 2)
	writeExtent(t, source, 0, "0123456789")
	plan := beginTrim(t, source)
	commitTrim(t, source, plan.ID, plan.Generation)
	checkpoint, err := source.Checkpoint()
	if err != nil {
		t.Fatalf("Checkpoint(): %v", err)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewSparseExtentTrim(impl.Config{
		MaxExtents:     20,
		ExtentBytes:    256,
		MaxPlans:       8,
		MaxBatch:       8,
		MaxCheckpoints: 4,
		MaxScan:        80,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testExtentConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testExtentConfig())
	}
	if got := fresh.Generation(); got != 5 {
		t.Fatalf("Generation() after restore = %d, want 5", got)
	}
	if got := fresh.ExtentCount(); got != 12 {
		t.Fatalf("ExtentCount() after restore = %d, want 12", got)
	}
	if got := fresh.LiveCount(); got != 3 {
		t.Fatalf("LiveCount() after restore = %d, want 3", got)
	}
	if got := fresh.FreeCount(); got != 9 {
		t.Fatalf("FreeCount() after restore = %d, want 9", got)
	}
	if got := fresh.TrimWatermark(); got != 5 {
		t.Fatalf("TrimWatermark() after restore = %d, want the checked in pass", got)
	}
	if view, ok := fresh.Extent(0); !ok || view != (impl.ExtentView{Index: 0, Bytes: 10, Generation: 1, Writes: 1}) {
		t.Fatalf("Extent(0) after restore = %+v/%v, want the written extent", view, ok)
	}
	if view, ok := fresh.Extent(2); !ok || view != (impl.ExtentView{Index: 2, Bytes: 0, Generation: 3, Writes: 0}) {
		t.Fatalf("Extent(2) after restore = %+v/%v, want the released generation kept", view, ok)
	}
	if got := fresh.Checkpoints(); len(got) != 1 || got[0] != checkpoint {
		t.Fatalf("Checkpoints() after restore = %+v, want the snapshot checkpoint", got)
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Trimmed != 2 || stats.Allocations != 3 || stats.Revision != 5 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	if got := writeExtent(t, fresh, 0, "abcde"); got != (impl.WriteReceipt{Index: 0, Added: 5, Bytes: 15, ExtentGen: 1, Writes: 2, Revision: 6}) {
		t.Fatalf("Write after restore = %+v, want the restored payload extended at revision 6", got)
	}
	replay := beginTrim(t, fresh)
	report := commitTrim(t, fresh, replay.ID, replay.Generation)
	if report.Trimmed != 2 || report.Watermark != 7 || report.Revision != 7 {
		t.Fatalf("CommitTrim after restore = %+v, want the restored candidates released at revision 7", report)
	}
	for position, payload := range [][]byte{nil, []byte("not-a-volume"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", position, len(payload), err)
		}
		if view, ok := fresh.Extent(0); !ok || view.Bytes != 15 {
			t.Fatalf("Extent(0) after rejected payload %d = %+v/%v, want it unchanged", position, view, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := fresh.Generation(); got != 7 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 7", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreDropsStagedPlans(t *testing.T) {
	source := newVolume(t)
	allocateExtent(t, source, 0)
	allocateExtent(t, source, 1)
	writeExtent(t, source, 0, "keep")
	plan := beginTrim(t, source)
	if plan.Candidates != 1 || plan.Scanned != 2 || plan.Generation != 2 {
		t.Fatalf("BeginTrim() = %+v, want one candidate from the second allocation", plan)
	}
	checkpoint, err := source.Checkpoint()
	if err != nil {
		t.Fatalf("Checkpoint(): %v", err)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newVolume(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.PendingTrims(); len(got) != 0 {
		t.Fatalf("PendingTrims() after restore = %+v, want the staged scan dropped", got)
	}
	if _, err := fresh.CommitTrim(plan.ID, plan.Generation); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("CommitTrim of a scan staged before the snapshot = %v, want ErrUnknownPlan", err)
	}
	if got := fresh.Checkpoints(); len(got) != 1 || got[0] != checkpoint {
		t.Fatalf("Checkpoints() after restore = %+v, want the retained checkpoint", got)
	}
	if got := fresh.Generation(); got != 3 {
		t.Fatalf("Generation() after restore = %d, want 3", got)
	}
	again := beginTrim(t, fresh)
	if again.Candidates != 1 || again.Scanned != 2 {
		t.Fatalf("BeginTrim() after restore = %+v, want the empty extent staged again", again)
	}
	report := commitTrim(t, fresh, again.ID, again.Generation)
	if report.Trimmed != 1 || report.Watermark != 4 || report.Revision != 4 {
		t.Fatalf("CommitTrim after restore = %+v, want the candidate released at revision 4", report)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectStaleStagingAndLookups(t *testing.T) {
	vol := newVolume(t)
	allocateExtent(t, vol, 0)
	writeExtent(t, vol, 0, "body")
	if _, ok := vol.TrimPreview(7); ok {
		t.Fatalf("TrimPreview(7) reports a staged scan, want none")
	}
	if _, ok := vol.Extent(-1); ok {
		t.Fatalf("Extent(-1) reports an extent, want none")
	}
	if _, ok := vol.Extent(12); ok {
		t.Fatalf("Extent(12) reports an extent, want none")
	}
	if _, err := vol.CommitTrim(7, 1); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("CommitTrim of an unknown scan = %v, want ErrUnknownPlan", err)
	}
	if err := vol.AbortTrim(7); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("AbortTrim of an unknown scan = %v, want ErrUnknownPlan", err)
	}
	released, err := vol.Free(0)
	if err != nil {
		t.Fatalf("Free(0): %v", err)
	}
	if released != (impl.FreeReceipt{Index: 0, Live: 0, Free: 12, Revision: 3}) {
		t.Fatalf("Free(0) = %+v, want an empty volume at revision 3", released)
	}
	if _, err := vol.Write(0, []byte("x")); !errors.Is(err, impl.ErrExtentFree) {
		t.Fatalf("Write after the release = %v, want ErrExtentFree", err)
	}
	if _, err := vol.Zero(0); !errors.Is(err, impl.ErrExtentFree) {
		t.Fatalf("Zero after the release = %v, want ErrExtentFree", err)
	}
	if _, err := vol.Free(0); !errors.Is(err, impl.ErrExtentFree) {
		t.Fatalf("second Free = %v, want ErrExtentFree", err)
	}
	if got := vol.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want the rejections to leave it at 3", got)
	}
	if got := vol.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if err := vol.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelWritesOnDistinctExtents(t *testing.T) {
	vol := newVolume(t)
	for index := int32(0); index < 8; index++ {
		allocateExtent(t, vol, index)
	}
	var wg sync.WaitGroup
	failures := make(chan error, 32)
	for index := int32(0); index < 8; index++ {
		wg.Add(1)
		go func(extent int32) {
			defer wg.Done()
			for round := 0; round < 4; round++ {
				if _, err := vol.Write(extent, []byte("01234567")); err != nil {
					failures <- err
					return
				}
			}
		}(index)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Write on a distinct extent: %v", err)
	}
	for index := int32(0); index < 8; index++ {
		if view, ok := vol.Extent(index); !ok || view.Bytes != 32 || view.Writes != 4 || view.Generation != uint64(index)+1 {
			t.Fatalf("Extent(%d) = %+v/%v, want 32 bytes over four writes", index, view, ok)
		}
	}
	if got := vol.Generation(); got != 40 {
		t.Fatalf("Generation() = %d, want 40 after the parallel writes", got)
	}
	stats := vol.Stats()
	if stats.Writes != 32 || stats.Allocations != 8 || stats.Rejected != 0 || stats.Live != 8 {
		t.Fatalf("Stats() = %+v, want 32 accepted writes on eight extents", stats)
	}
	plan := beginTrim(t, vol)
	if plan.Candidates != 0 || plan.Scanned != 8 {
		t.Fatalf("BeginTrim() = %+v, want a scan without candidates", plan)
	}
	report := commitTrim(t, vol, plan.ID, plan.Generation)
	if report.Trimmed != 0 || report.Deferred != 0 || report.Revision != 41 {
		t.Fatalf("CommitTrim = %+v, want an empty pass at revision 41", report)
	}
	if got := vol.TrimWatermark(); got != 0 {
		t.Fatalf("TrimWatermark() = %d, want an empty pass to leave it at 0", got)
	}
	if err := vol.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
