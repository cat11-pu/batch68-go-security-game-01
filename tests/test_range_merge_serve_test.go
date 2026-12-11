package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-infra-range-merge-serve"
)

func testMergeLimits() impl.MergeLimits {
	return impl.MergeLimits{
		MaxStores:          8,
		MaxStageRanges:     16,
		MaxExtentBytes:     4096,
		MergeGapBytes:      0,
		MaxComparePerMerge: 12,
	}
}

func registerTestStore(t *testing.T, s *impl.ExtentMergeService, id string, capacity int64) impl.StoreView {
	t.Helper()
	store, err := s.RegisterStore(id, capacity)
	if err != nil {
		t.Fatalf("RegisterStore(%s,%d) failed: %v", id, capacity, err)
	}
	return store
}

func stageTestExtent(t *testing.T, s *impl.ExtentMergeService, storeID string, start, end int64, generation uint64) impl.ExtentView {
	t.Helper()
	extent, err := s.StageRange(storeID, start, end, generation)
	if err != nil {
		t.Fatalf("StageRange(%s,%d,%d,%d) failed: %v", storeID, start, end, generation, err)
	}
	return extent
}

func sealAndMerge(t *testing.T, s *impl.ExtentMergeService, storeID string) impl.SegmentView {
	t.Helper()
	if _, err := s.SealWindow(storeID); err != nil {
		t.Fatalf("SealWindow(%s) failed: %v", storeID, err)
	}
	segment, err := s.MergeWindow(storeID)
	if err != nil {
		t.Fatalf("MergeWindow(%s) failed: %v", storeID, err)
	}
	return segment
}

func TestApplyLimitsReplacesMergeBounds(t *testing.T) {
	s := impl.NewExtentMergeService(testMergeLimits())
	next := impl.MergeLimits{
		MaxStores:          12,
		MaxStageRanges:     24,
		MaxExtentBytes:     8192,
		MergeGapBytes:      64,
		MaxComparePerMerge: 20,
	}
	if err := s.ApplyLimits(next); err != nil {
		t.Fatalf("ApplyLimits failed: %v", err)
	}
	if got := s.Limits(); got != next {
		t.Fatalf("Limits() = %+v, want %+v", got, next)
	}
}

func TestApplyLimitsRejectsInvalidBounds(t *testing.T) {
	s := impl.NewExtentMergeService(testMergeLimits())
	cases := []impl.MergeLimits{
		{MaxStores: 0, MaxStageRanges: 16, MaxExtentBytes: 4096, MergeGapBytes: 0, MaxComparePerMerge: 12},
		{MaxStores: 8, MaxStageRanges: 0, MaxExtentBytes: 4096, MergeGapBytes: 0, MaxComparePerMerge: 12},
		{MaxStores: 8, MaxStageRanges: 16, MaxExtentBytes: 0, MergeGapBytes: 0, MaxComparePerMerge: 12},
		{MaxStores: 8, MaxStageRanges: 16, MaxExtentBytes: 4096, MergeGapBytes: -1, MaxComparePerMerge: 12},
		{MaxStores: 8, MaxStageRanges: 16, MaxExtentBytes: 4096, MergeGapBytes: 0, MaxComparePerMerge: 0},
	}
	for i, limits := range cases {
		if err := s.ApplyLimits(limits); !errors.Is(err, impl.ErrInvalidLimit) {
			t.Fatalf("case %d: ApplyLimits(%+v) error = %v, want ErrInvalidLimit", i, limits, err)
		}
	}
}

func TestFreshServiceStartsAtFirstGeneration(t *testing.T) {
	s := impl.NewExtentMergeService(testMergeLimits())
	if generation := s.Generation(); generation != 1 {
		t.Fatalf("Generation() = %d, want 1 for a fresh service", generation)
	}
	if count := s.StoreCount(); count != 0 {
		t.Fatalf("StoreCount() = %d, want 0", count)
	}
	if count := s.SegmentCount(); count != 0 {
		t.Fatalf("SegmentCount() = %d, want 0", count)
	}
	if stats := s.Stats(); stats.Stores != 0 || stats.Segments != 0 {
		t.Fatalf("Stats() = %+v, want empty counters", stats)
	}
}

func TestRegisterStoreReportsOpenGeneration(t *testing.T) {
	s := impl.NewExtentMergeService(testMergeLimits())
	store := registerTestStore(t, s, "store-a", 1000)
	if store.StoreID != "store-a" || store.Capacity != 1000 ||
		store.Phase != impl.StoreOpen || store.Generation != 1 ||
		store.Staged != 0 || store.Segments != 0 {
		t.Fatalf("store = %+v, want an open first-generation store", store)
	}
	stored, ok := s.StoreOf("store-a")
	if !ok || stored.Phase != impl.StoreOpen {
		t.Fatalf("StoreOf = %+v/%v, want the registered store", stored, ok)
	}
	if count := s.StoreCount(); count != 1 {
		t.Fatalf("StoreCount() = %d, want 1", count)
	}
	if generation := s.Generation(); generation != 2 {
		t.Fatalf("Generation() = %d, want 2 after one store registration", generation)
	}
	if stats := s.Stats(); stats.Stores != 1 || stats.Open != 1 {
		t.Fatalf("stats = %+v, want one open store", stats)
	}
}

func TestStageRangeRecordsStagedExtent(t *testing.T) {
	s := impl.NewExtentMergeService(testMergeLimits())
	registerTestStore(t, s, "store-b", 1000)
	extent, err := s.StageRange("store-b", 0, 10, 1)
	if err != nil {
		t.Fatalf("StageRange failed: %v", err)
	}
	if extent.StoreID != "store-b" || extent.Start != 0 || extent.End != 10 ||
		extent.Phase != impl.ExtentStaged || extent.Generation != 1 || extent.Window != 1 {
		t.Fatalf("extent = %+v, want a staged first-window extent", extent)
	}
	if pending := s.PendingExtents("store-b"); pending != 1 {
		t.Fatalf("PendingExtents() = %d, want 1", pending)
	}
	store, ok := s.StoreOf("store-b")
	if !ok || store.Staged != 1 {
		t.Fatalf("StoreOf = %+v/%v, want one staged extent", store, ok)
	}
	if stats := s.Stats(); stats.Staged != 1 {
		t.Fatalf("stats = %+v, want one staged extent", stats)
	}
}

func TestSealAndMergeProducesSegment(t *testing.T) {
	s := impl.NewExtentMergeService(testMergeLimits())
	registerTestStore(t, s, "store-c", 1000)
	stageTestExtent(t, s, "store-c", 0, 10, 1)
	stageTestExtent(t, s, "store-c", 10, 20, 1)
	stageTestExtent(t, s, "store-c", 30, 40, 1)
	window, err := s.SealWindow("store-c")
	if err != nil {
		t.Fatalf("SealWindow failed: %v", err)
	}
	if window.StoreID != "store-c" || window.Window != 1 || window.Staged != 3 ||
		window.Sealed != 3 || window.Merged != 0 {
		t.Fatalf("window = %+v, want three sealed extents", window)
	}
	segment, err := s.MergeWindow("store-c")
	if err != nil {
		t.Fatalf("MergeWindow failed: %v", err)
	}
	if segment.StoreID != "store-c" || segment.Window != 1 || segment.Generation != 1 ||
		segment.Phase != impl.SegmentBuilt || segment.Bytes != 30 {
		t.Fatalf("segment = %+v, want a built 30-byte segment", segment)
	}
	if len(segment.Ranges) != 2 || segment.Ranges[0] != (impl.Range{Start: 0, End: 20}) ||
		segment.Ranges[1] != (impl.Range{Start: 30, End: 40}) {
		t.Fatalf("segment ranges = %+v, want adjacent [0,20) merged", segment.Ranges)
	}
	if pending := s.PendingExtents("store-c"); pending != 0 {
		t.Fatalf("PendingExtents() = %d, want 0 after merge", pending)
	}
	if count := s.SegmentCount(); count != 1 {
		t.Fatalf("SegmentCount() = %d, want 1", count)
	}
	store, ok := s.StoreOf("store-c")
	if !ok || store.Staged != 0 || store.Segments != 1 {
		t.Fatalf("StoreOf = %+v/%v, want one segment and no staged extents", store, ok)
	}
	if stats := s.Stats(); stats.Sealed != 3 || stats.Merged != 3 || stats.Segments != 1 {
		t.Fatalf("stats = %+v, want three merged extents and one segment", stats)
	}
}

func TestServeThenReleaseSegment(t *testing.T) {
	s := impl.NewExtentMergeService(testMergeLimits())
	registerTestStore(t, s, "store-d", 1000)
	stageTestExtent(t, s, "store-d", 0, 10, 1)
	segment := sealAndMerge(t, s, "store-d")
	served, err := s.ServeSegment(segment.SegmentID)
	if err != nil {
		t.Fatalf("ServeSegment failed: %v", err)
	}
	if served.Phase != impl.SegmentServing || served.Bytes != 10 {
		t.Fatalf("served segment = %+v, want a 10-byte serving segment", served)
	}
	if _, err := s.ServeSegment(segment.SegmentID); !errors.Is(err, impl.ErrSegmentPhase) {
		t.Fatalf("second serve error = %v, want ErrSegmentPhase", err)
	}
	released, err := s.ReleaseSegment(segment.SegmentID)
	if err != nil {
		t.Fatalf("ReleaseSegment failed: %v", err)
	}
	if released.Phase != impl.SegmentRetired {
		t.Fatalf("released segment = %+v, want the retired phase", released)
	}
	stored, ok := s.SegmentOf(segment.SegmentID)
	if !ok || stored.Phase != impl.SegmentRetired {
		t.Fatalf("SegmentOf = %+v/%v, want the retired segment", stored, ok)
	}
	if stats := s.Stats(); stats.Served != 1 || stats.Retired != 1 {
		t.Fatalf("stats = %+v, want one served and one retired segment", stats)
	}
}

func TestStageRangeRejectsInvalidRange(t *testing.T) {
	s := impl.NewExtentMergeService(testMergeLimits())
	registerTestStore(t, s, "store-e", 1000)
	cases := [][2]int64{{-1, 5}, {5, 5}, {0, 1001}}
	for i, pair := range cases {
		if _, err := s.StageRange("store-e", pair[0], pair[1], 1); !errors.Is(err, impl.ErrExtentRange) {
			t.Fatalf("case %d: StageRange(%d,%d) error = %v, want ErrExtentRange", i, pair[0], pair[1], err)
		}
	}
	if pending := s.PendingExtents("store-e"); pending != 0 {
		t.Fatalf("PendingExtents() = %d, want 0 after invalid ranges", pending)
	}
}

func TestStageRangeRejectsStaleGeneration(t *testing.T) {
	s := impl.NewExtentMergeService(testMergeLimits())
	registerTestStore(t, s, "store-f", 1000)
	if _, err := s.StageRange("store-f", 0, 10, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("older generation error = %v, want ErrGenerationStale", err)
	}
	if _, err := s.StageRange("store-f", 0, 10, 2); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("newer generation error = %v, want ErrGenerationStale", err)
	}
	if pending := s.PendingExtents("store-f"); pending != 0 {
		t.Fatalf("PendingExtents() = %d, want 0 after stale generations", pending)
	}
	if stats := s.Stats(); stats.Rejected != 2 {
		t.Fatalf("stats = %+v, want two rejected extents", stats)
	}
}

func TestStageRangeRejectsDuplicateExtent(t *testing.T) {
	s := impl.NewExtentMergeService(testMergeLimits())
	registerTestStore(t, s, "store-g", 1000)
	stageTestExtent(t, s, "store-g", 0, 10, 1)
	if _, err := s.StageRange("store-g", 0, 10, 1); !errors.Is(err, impl.ErrExtentDuplicate) {
		t.Fatalf("duplicate extent error = %v, want ErrExtentDuplicate", err)
	}
	if pending := s.PendingExtents("store-g"); pending != 1 {
		t.Fatalf("PendingExtents() = %d, want 1 after the duplicate", pending)
	}
	if stats := s.Stats(); stats.Duplicate != 1 {
		t.Fatalf("stats = %+v, want one duplicate", stats)
	}
}

func TestRetireStoreRejectsFurtherStaging(t *testing.T) {
	s := impl.NewExtentMergeService(testMergeLimits())
	registerTestStore(t, s, "store-h", 1000)
	stageTestExtent(t, s, "store-h", 0, 10, 1)
	retired, err := s.RetireStore("store-h")
	if err != nil {
		t.Fatalf("RetireStore failed: %v", err)
	}
	if retired.Phase != impl.StoreRetired || retired.Staged != 0 {
		t.Fatalf("store = %+v, want a retired store with the staging window released", retired)
	}
	if _, err := s.StageRange("store-h", 10, 20, 1); !errors.Is(err, impl.ErrStoreRetired) {
		t.Fatalf("staging on a retired store error = %v, want ErrStoreRetired", err)
	}
	stored, ok := s.StoreOf("store-h")
	if !ok || stored.Phase != impl.StoreRetired {
		t.Fatalf("StoreOf = %+v/%v, want the retired store", stored, ok)
	}
}

func TestMergeRejectsUnsealedWindow(t *testing.T) {
	s := impl.NewExtentMergeService(testMergeLimits())
	registerTestStore(t, s, "store-i", 1000)
	stageTestExtent(t, s, "store-i", 0, 10, 1)
	if _, err := s.MergeWindow("store-i"); !errors.Is(err, impl.ErrWindowPhase) {
		t.Fatalf("merge before seal error = %v, want ErrWindowPhase", err)
	}
	if count := s.SegmentCount(); count != 0 {
		t.Fatalf("SegmentCount() = %d, want 0 after the rejected merge", count)
	}
	if pending := s.PendingExtents("store-i"); pending != 1 {
		t.Fatalf("PendingExtents() = %d, want the staged extent unchanged", pending)
	}
}

func TestStageQuotaEnforced(t *testing.T) {
	limits := testMergeLimits()
	limits.MaxStageRanges = 2
	s := impl.NewExtentMergeService(limits)
	registerTestStore(t, s, "store-j", 1000)
	stageTestExtent(t, s, "store-j", 0, 10, 1)
	stageTestExtent(t, s, "store-j", 10, 20, 1)
	if _, err := s.StageRange("store-j", 20, 30, 1); !errors.Is(err, impl.ErrStageQuota) {
		t.Fatalf("staging over the quota error = %v, want ErrStageQuota", err)
	}
	if pending := s.PendingExtents("store-j"); pending != 2 {
		t.Fatalf("PendingExtents() = %d, want 2 after the rejected extent", pending)
	}
}

func TestMergeRejectsCompareBudget(t *testing.T) {
	limits := testMergeLimits()
	limits.MaxComparePerMerge = 2
	s := impl.NewExtentMergeService(limits)
	registerTestStore(t, s, "store-k", 1000)
	stageTestExtent(t, s, "store-k", 0, 10, 1)
	stageTestExtent(t, s, "store-k", 20, 30, 1)
	stageTestExtent(t, s, "store-k", 40, 50, 1)
	if _, err := s.SealWindow("store-k"); err != nil {
		t.Fatalf("SealWindow failed: %v", err)
	}
	if _, err := s.MergeWindow("store-k"); !errors.Is(err, impl.ErrMergeBudget) {
		t.Fatalf("merge over the compare budget error = %v, want ErrMergeBudget", err)
	}
	if count := s.SegmentCount(); count != 0 {
		t.Fatalf("SegmentCount() = %d, want 0 after the rejected merge", count)
	}
	if pending := s.PendingExtents("store-k"); pending != 3 {
		t.Fatalf("PendingExtents() = %d, want the three sealed extents unchanged", pending)
	}
}

func TestExportThenLoadPreservesWindowAndSegments(t *testing.T) {
	s := impl.NewExtentMergeService(testMergeLimits())
	registerTestStore(t, s, "store-l", 1000)
	stageTestExtent(t, s, "store-l", 0, 10, 1)
	stageTestExtent(t, s, "store-l", 10, 20, 1)
	segment := sealAndMerge(t, s, "store-l")
	if _, err := s.ServeSegment(segment.SegmentID); err != nil {
		t.Fatalf("ServeSegment failed: %v", err)
	}
	data, err := s.ExportMergeManifest()
	if err != nil {
		t.Fatalf("ExportMergeManifest failed: %v", err)
	}
	restored := impl.NewExtentMergeService(testMergeLimits())
	if err := restored.LoadMergeManifest(data); err != nil {
		t.Fatalf("LoadMergeManifest failed: %v", err)
	}
	if count := restored.StoreCount(); count != 1 {
		t.Fatalf("restored StoreCount() = %d, want 1", count)
	}
	if count := restored.SegmentCount(); count != 1 {
		t.Fatalf("restored SegmentCount() = %d, want 1", count)
	}
	if generation := restored.Generation(); generation != 2 {
		t.Fatalf("restored Generation() = %d, want 2", generation)
	}
	store, ok := restored.StoreOf("store-l")
	if !ok || store.Phase != impl.StoreOpen || store.Generation != 1 ||
		store.Staged != 0 || store.Segments != 1 {
		t.Fatalf("restored store = %+v/%v, want the open store with one segment", store, ok)
	}
	storedSegment, ok := restored.SegmentOf(segment.SegmentID)
	if !ok || storedSegment.Phase != impl.SegmentServing ||
		storedSegment.Bytes != 20 || storedSegment.Window != 1 {
		t.Fatalf("restored segment = %+v/%v, want the 20-byte serving segment", storedSegment, ok)
	}
	if ranges := restored.RangesOf(segment.SegmentID); len(ranges) != 1 ||
		ranges[0] != (impl.Range{Start: 0, End: 20}) {
		t.Fatalf("restored ranges = %+v, want the merged [0,20)", ranges)
	}
	if _, err := restored.ServeSegment(segment.SegmentID); !errors.Is(err, impl.ErrSegmentPhase) {
		t.Fatalf("second serve after restore error = %v, want ErrSegmentPhase", err)
	}
	if stats := restored.Stats(); stats.Staged != 2 || stats.Sealed != 2 ||
		stats.Merged != 2 || stats.Segments != 1 || stats.Served != 1 {
		t.Fatalf("restored stats = %+v, want the window accounting preserved", stats)
	}
}

func TestLoadMergeManifestRejectsMalformed(t *testing.T) {
	s := impl.NewExtentMergeService(testMergeLimits())
	cases := [][]byte{
		nil,
		[]byte("{"),
		[]byte(`{"generation":2,"stores":[`),
	}
	for i, data := range cases {
		if err := s.LoadMergeManifest(data); !errors.Is(err, impl.ErrBadManifest) {
			t.Fatalf("case %d: LoadMergeManifest error = %v, want ErrBadManifest", i, err)
		}
	}
	if count := s.StoreCount(); count != 0 {
		t.Fatalf("StoreCount() = %d, want the service untouched by malformed manifests", count)
	}
}

func TestConcurrentDifferentStoresMergeIndependently(t *testing.T) {
	s := impl.NewExtentMergeService(testMergeLimits())
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			store := fmt.Sprintf("store-%02d", i)
			if _, err := s.RegisterStore(store, 1000); err != nil {
				errs[i] = err
				return
			}
			if _, err := s.StageRange(store, 0, 10, 1); err != nil {
				errs[i] = err
				return
			}
			if _, err := s.StageRange(store, 10, 20, 1); err != nil {
				errs[i] = err
				return
			}
			if _, err := s.SealWindow(store); err != nil {
				errs[i] = err
				return
			}
			_, errs[i] = s.MergeWindow(store)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("store %d failed: %v", i, err)
		}
	}
	if count := s.StoreCount(); count != workers {
		t.Fatalf("StoreCount() = %d, want %d", count, workers)
	}
	if count := s.SegmentCount(); count != workers {
		t.Fatalf("SegmentCount() = %d, want %d", count, workers)
	}
	for i := 0; i < workers; i++ {
		store := fmt.Sprintf("store-%02d", i)
		segments := s.SegmentsOf(store)
		if len(segments) != 1 || segments[0].Bytes != 20 {
			t.Fatalf("SegmentsOf(%s) = %+v, want one 20-byte segment", store, segments)
		}
	}
	if stats := s.Stats(); stats.Merged != workers*2 || stats.Segments != workers {
		t.Fatalf("stats = %+v, want %d merged extents and %d segments", stats, workers*2, workers)
	}
}
