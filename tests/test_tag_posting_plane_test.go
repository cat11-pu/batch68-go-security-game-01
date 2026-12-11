package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-infra-object-tag-index"
)

func testPostingLimits() impl.PostingLimits {
	return impl.PostingLimits{
		MaxObjects:      8,
		MaxCardsPerTag:  4,
		MaxSegments:     4,
		MaxPostingBytes: 48,
	}
}

func mustRegisterObject(t *testing.T, p *impl.PostingPlane, objectID string) impl.TrackedObject {
	t.Helper()
	object, err := p.RegisterObject(objectID)
	if err != nil {
		t.Fatalf("RegisterObject(%q) failed: %v", objectID, err)
	}
	return object
}

func mustAssignTag(t *testing.T, p *impl.PostingPlane, objectID, tag, value string) impl.Posting {
	t.Helper()
	posting, err := p.Assign(objectID, tag, value)
	if err != nil {
		t.Fatalf("Assign(%q, %q, %q) failed: %v", objectID, tag, value, err)
	}
	return posting
}

func TestApplyLimitsReplacesPostingBudgets(t *testing.T) {
	p := impl.NewPostingPlane(testPostingLimits())
	next := impl.PostingLimits{
		MaxObjects:      12,
		MaxCardsPerTag:  6,
		MaxSegments:     6,
		MaxPostingBytes: 96,
	}
	if err := p.ApplyLimits(next); err != nil {
		t.Fatalf("ApplyLimits failed: %v", err)
	}
	if got := p.Limits(); got != next {
		t.Fatalf("Limits() = %+v, want %+v", got, next)
	}
}

func TestApplyLimitsRejectsInvalidBudgets(t *testing.T) {
	p := impl.NewPostingPlane(testPostingLimits())
	cases := []impl.PostingLimits{
		{MaxObjects: 0, MaxCardsPerTag: 2, MaxSegments: 2, MaxPostingBytes: 16},
		{MaxObjects: 4, MaxCardsPerTag: 0, MaxSegments: 2, MaxPostingBytes: 16},
		{MaxObjects: 4, MaxCardsPerTag: 2, MaxSegments: 0, MaxPostingBytes: 16},
		{MaxObjects: 4, MaxCardsPerTag: 2, MaxSegments: 2, MaxPostingBytes: 0},
	}
	for i, limits := range cases {
		if err := p.ApplyLimits(limits); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyLimits(%+v) error = %v, want ErrInvalidArgument", i, limits, err)
		}
	}
	if got := p.Limits(); got != testPostingLimits() {
		t.Fatalf("Limits() = %+v after rejected budgets, want the original %+v", got, testPostingLimits())
	}
}

func TestFreshPlaneStartsEmptyAtEpochOne(t *testing.T) {
	p := impl.NewPostingPlane(testPostingLimits())
	if epoch := p.Epoch(); epoch != 1 {
		t.Fatalf("Epoch() = %d, want 1 for a fresh plane", epoch)
	}
	if count := p.PostingCount(); count != 0 {
		t.Fatalf("PostingCount() = %d, want 0", count)
	}
	if count := p.TombstoneCount(); count != 0 {
		t.Fatalf("TombstoneCount() = %d, want 0", count)
	}
	stats := p.Stats()
	if stats.Objects != 0 || stats.Postings != 0 || stats.Segments != 0 || stats.Generation != 1 {
		t.Fatalf("Stats() = %+v, want empty counters at generation 1", stats)
	}
}

func TestRegisterObjectBecomesActive(t *testing.T) {
	p := impl.NewPostingPlane(testPostingLimits())
	object := mustRegisterObject(t, p, "obj-1")
	if object.ObjectID != "obj-1" || object.State != impl.ObjectActive ||
		object.Tags != 0 || object.Generation != 1 {
		t.Fatalf("object = %+v, want an active object at generation 1", object)
	}
	stored, ok := p.ObjectOf("obj-1")
	if !ok || stored.State != impl.ObjectActive || stored.Tags != 0 {
		t.Fatalf("ObjectOf(obj-1) = %+v/%v, want the active object", stored, ok)
	}
	if stats := p.Stats(); stats.Objects != 1 || stats.Retired != 0 {
		t.Fatalf("stats = %+v, want one active object", stats)
	}
}

func TestAssignWritesPostingAndLookup(t *testing.T) {
	p := impl.NewPostingPlane(testPostingLimits())
	mustRegisterObject(t, p, "obj-2")
	posting := mustAssignTag(t, p, "obj-2", "team", "alpha")
	if posting.State != impl.PostingLive || posting.Value != "alpha" || posting.Generation != 1 {
		t.Fatalf("posting = %+v, want a live alpha posting at generation 1", posting)
	}
	if value, ok := p.ValueOf("obj-2", "team"); !ok || value != "alpha" {
		t.Fatalf("ValueOf(team) = %q/%v, want alpha", value, ok)
	}
	if count := p.PostingCount(); count != 1 {
		t.Fatalf("PostingCount() = %d, want 1", count)
	}
	if count := p.CardinalityOf("team"); count != 1 {
		t.Fatalf("CardinalityOf(team) = %d, want 1", count)
	}
	objects := p.Lookup("team")
	if len(objects) != 1 || objects[0].ObjectID != "obj-2" {
		t.Fatalf("Lookup(team) = %+v, want obj-2", objects)
	}
	values := p.LookupValue("team", "alpha")
	if len(values) != 1 || values[0].ObjectID != "obj-2" {
		t.Fatalf("LookupValue(team, alpha) = %+v, want obj-2", values)
	}
	stats := p.Stats()
	if stats.Postings != 1 || stats.Segments != 1 || stats.Open != 1 {
		t.Fatalf("stats = %+v, want one posting in one open segment", stats)
	}
}

func TestAssignOverwritesTagValue(t *testing.T) {
	p := impl.NewPostingPlane(testPostingLimits())
	mustRegisterObject(t, p, "obj-3")
	mustAssignTag(t, p, "obj-3", "team", "alpha")
	mustAssignTag(t, p, "obj-3", "team", "beta")
	if count := p.PostingCount(); count != 1 {
		t.Fatalf("PostingCount() = %d, want 1 after the overwrite", count)
	}
	if count := p.CardinalityOf("team"); count != 1 {
		t.Fatalf("CardinalityOf(team) = %d, want 1 after the overwrite", count)
	}
	if value, ok := p.ValueOf("obj-3", "team"); !ok || value != "beta" {
		t.Fatalf("ValueOf(team) = %q/%v, want beta", value, ok)
	}
	if objects := p.LookupValue("team", "alpha"); len(objects) != 0 {
		t.Fatalf("LookupValue(team, alpha) = %+v, want no objects", objects)
	}
	if objects := p.LookupValue("team", "beta"); len(objects) != 1 {
		t.Fatalf("LookupValue(team, beta) = %+v, want obj-3", objects)
	}
}

func TestRevokeHidesPostingAndLeavesTombstone(t *testing.T) {
	p := impl.NewPostingPlane(testPostingLimits())
	mustRegisterObject(t, p, "obj-4")
	mustAssignTag(t, p, "obj-4", "team", "alpha")
	mustAssignTag(t, p, "obj-4", "env", "prod")
	object, err := p.Revoke("obj-4", "team")
	if err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if object.Tags != 1 {
		t.Fatalf("object = %+v, want one remaining tag", object)
	}
	if _, ok := p.ValueOf("obj-4", "team"); ok {
		t.Fatal("ValueOf(team) is still present after Revoke")
	}
	if objects := p.Lookup("team"); len(objects) != 0 {
		t.Fatalf("Lookup(team) = %+v, want no objects", objects)
	}
	if count := p.TombstoneCount(); count != 1 {
		t.Fatalf("TombstoneCount() = %d, want 1", count)
	}
	if count := p.PostingCount(); count != 2 {
		t.Fatalf("PostingCount() = %d, want the live posting plus the tombstone", count)
	}
	if stats := p.Stats(); stats.Tombstones != 1 {
		t.Fatalf("stats = %+v, want one tombstone", stats)
	}
}

func TestSealSegmentFreezesActiveSegment(t *testing.T) {
	p := impl.NewPostingPlane(testPostingLimits())
	mustRegisterObject(t, p, "obj-5")
	mustAssignTag(t, p, "obj-5", "team", "alpha")
	mustAssignTag(t, p, "obj-5", "env", "prod")
	segment, err := p.SealSegment()
	if err != nil {
		t.Fatalf("SealSegment failed: %v", err)
	}
	if segment.State != impl.SegmentSealed || segment.Postings != 2 || segment.Generation != 1 {
		t.Fatalf("segment = %+v, want a sealed generation 1 segment with two postings", segment)
	}
	stats := p.Stats()
	if stats.Open != 0 || stats.Sealed != 1 || stats.Segments != 1 {
		t.Fatalf("stats = %+v, want one sealed segment and no open segment", stats)
	}
	mustAssignTag(t, p, "obj-5", "region", "east")
	if stats := p.Stats(); stats.Open != 1 || stats.Segments != 2 {
		t.Fatalf("stats = %+v, want a fresh open segment beside the sealed one", stats)
	}
	stored, ok := p.SegmentOf(segment.SegmentID)
	if !ok || stored.State != impl.SegmentSealed || stored.Postings != 2 {
		t.Fatalf("SegmentOf = %+v/%v, want the sealed segment", stored, ok)
	}
}

func TestMergeSegmentsFoldsSealedSegments(t *testing.T) {
	p := impl.NewPostingPlane(testPostingLimits())
	mustRegisterObject(t, p, "obj-6")
	mustAssignTag(t, p, "obj-6", "team", "alpha")
	mustAssignTag(t, p, "obj-6", "env", "prod")
	if _, err := p.SealSegment(); err != nil {
		t.Fatalf("SealSegment failed: %v", err)
	}
	mustAssignTag(t, p, "obj-6", "region", "east")
	if _, err := p.SealSegment(); err != nil {
		t.Fatalf("SealSegment failed: %v", err)
	}
	report, err := p.MergeSegments()
	if err != nil {
		t.Fatalf("MergeSegments failed: %v", err)
	}
	if report.Merged != 2 || report.Segments != 1 || report.Generation != 2 {
		t.Fatalf("MergeReport = %+v, want two segments folded into generation 2", report)
	}
	if epoch := p.Epoch(); epoch != 2 {
		t.Fatalf("Epoch() = %d, want 2 after the merge", epoch)
	}
	stats := p.Stats()
	if stats.Segments != 1 || stats.Merged != 1 || stats.Open != 0 {
		t.Fatalf("stats = %+v, want a single merged segment", stats)
	}
	if value, ok := p.ValueOf("obj-6", "team"); !ok || value != "alpha" {
		t.Fatalf("ValueOf(team) = %q/%v after merge, want alpha", value, ok)
	}
	if objects := p.Lookup("region"); len(objects) != 1 || objects[0].ObjectID != "obj-6" {
		t.Fatalf("Lookup(region) = %+v, want obj-6 after merge", objects)
	}
}

func TestRegisterRejectsDuplicateObject(t *testing.T) {
	p := impl.NewPostingPlane(testPostingLimits())
	mustRegisterObject(t, p, "obj-7")
	if _, err := p.RegisterObject("obj-7"); !errors.Is(err, impl.ErrObjectExists) {
		t.Fatalf("duplicate registration error = %v, want ErrObjectExists", err)
	}
	if stats := p.Stats(); stats.Objects != 1 {
		t.Fatalf("stats = %+v, want a single object after the rejected duplicate", stats)
	}
}

func TestAssignRejectsRetiredObject(t *testing.T) {
	p := impl.NewPostingPlane(testPostingLimits())
	mustRegisterObject(t, p, "obj-8")
	mustAssignTag(t, p, "obj-8", "team", "alpha")
	retired, err := p.RetireObject("obj-8")
	if err != nil {
		t.Fatalf("RetireObject failed: %v", err)
	}
	if retired.State != impl.ObjectRetired || retired.Tags != 0 {
		t.Fatalf("object = %+v, want a retired object with no visible tags", retired)
	}
	if objects := p.Lookup("team"); len(objects) != 0 {
		t.Fatalf("Lookup(team) = %+v, want no active objects", objects)
	}
	if _, err := p.Assign("obj-8", "team", "beta"); !errors.Is(err, impl.ErrObjectRetired) {
		t.Fatalf("assign on a retired object error = %v, want ErrObjectRetired", err)
	}
	if stats := p.Stats(); stats.Retired != 1 {
		t.Fatalf("stats = %+v, want one retired object", stats)
	}
}

func TestRevokeRejectsAbsentPosting(t *testing.T) {
	p := impl.NewPostingPlane(testPostingLimits())
	mustRegisterObject(t, p, "obj-9")
	mustAssignTag(t, p, "obj-9", "team", "alpha")
	if _, err := p.Revoke("obj-9", "team"); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if _, err := p.Revoke("obj-9", "team"); !errors.Is(err, impl.ErrTombstoneAbsent) {
		t.Fatalf("second revoke error = %v, want ErrTombstoneAbsent", err)
	}
	if count := p.TombstoneCount(); count != 1 {
		t.Fatalf("TombstoneCount() = %d, want 1 after the rejected second revoke", count)
	}
}

func TestMergeRejectsOpenSegment(t *testing.T) {
	p := impl.NewPostingPlane(testPostingLimits())
	mustRegisterObject(t, p, "obj-10")
	mustAssignTag(t, p, "obj-10", "team", "alpha")
	if _, err := p.MergeSegments(); !errors.Is(err, impl.ErrGenerationFence) {
		t.Fatalf("merge with an open segment error = %v, want ErrGenerationFence", err)
	}
	stats := p.Stats()
	if stats.Segments != 1 || stats.Open != 1 {
		t.Fatalf("stats = %+v, want the open segment untouched by the rejected merge", stats)
	}
	if epoch := p.Epoch(); epoch != 1 {
		t.Fatalf("Epoch() = %d, want 1 after the rejected merge", epoch)
	}
}

func TestAssignRejectsCardinalityBudget(t *testing.T) {
	limits := testPostingLimits()
	limits.MaxCardsPerTag = 2
	p := impl.NewPostingPlane(limits)
	for i := 0; i < 3; i++ {
		mustRegisterObject(t, p, fmt.Sprintf("obj-%02d", i))
	}
	mustAssignTag(t, p, "obj-00", "team", "alpha")
	mustAssignTag(t, p, "obj-01", "team", "beta")
	if _, err := p.Assign("obj-02", "team", "gamma"); !errors.Is(err, impl.ErrCardinalityCap) {
		t.Fatalf("tag over cardinality budget error = %v, want ErrCardinalityCap", err)
	}
	if count := p.CardinalityOf("team"); count != 2 {
		t.Fatalf("CardinalityOf(team) = %d, want 2", count)
	}
	if count := p.PostingCount(); count != 2 {
		t.Fatalf("PostingCount() = %d, want 2 after the rejected assign", count)
	}
}

func TestAssignRejectsSegmentBudget(t *testing.T) {
	limits := testPostingLimits()
	limits.MaxSegments = 2
	p := impl.NewPostingPlane(limits)
	mustRegisterObject(t, p, "obj-11")
	mustAssignTag(t, p, "obj-11", "team", "alpha")
	if _, err := p.SealSegment(); err != nil {
		t.Fatalf("SealSegment failed: %v", err)
	}
	mustAssignTag(t, p, "obj-11", "env", "prod")
	if _, err := p.SealSegment(); err != nil {
		t.Fatalf("SealSegment failed: %v", err)
	}
	if _, err := p.Assign("obj-11", "region", "east"); !errors.Is(err, impl.ErrSegmentCap) {
		t.Fatalf("assign over the segment budget error = %v, want ErrSegmentCap", err)
	}
	stats := p.Stats()
	if stats.Segments != 2 || stats.Postings != 2 {
		t.Fatalf("stats = %+v, want two postings in two segments", stats)
	}
}

func TestVacuumPurgesTombstones(t *testing.T) {
	p := impl.NewPostingPlane(testPostingLimits())
	mustRegisterObject(t, p, "obj-12")
	mustAssignTag(t, p, "obj-12", "team", "alpha")
	if _, err := p.Revoke("obj-12", "team"); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	report, err := p.Vacuum()
	if err != nil {
		t.Fatalf("Vacuum failed: %v", err)
	}
	if report.Tombstones != 1 || report.Purged != 1 {
		t.Fatalf("VacuumReport = %+v, want one tombstone purged", report)
	}
	if count := p.TombstoneCount(); count != 0 {
		t.Fatalf("TombstoneCount() = %d, want 0 after the vacuum", count)
	}
	if count := p.PostingCount(); count != 0 {
		t.Fatalf("PostingCount() = %d, want 0 after the vacuum", count)
	}
	if objects := p.Lookup("team"); len(objects) != 0 {
		t.Fatalf("Lookup(team) = %+v, want no objects after the vacuum", objects)
	}
	if err := p.ValidatePostings(); err != nil {
		t.Fatalf("ValidatePostings after the vacuum = %v, want nil", err)
	}
}

func TestExportPlaneRoundTripsAndRejectsBadData(t *testing.T) {
	p := impl.NewPostingPlane(testPostingLimits())
	mustRegisterObject(t, p, "obj-13")
	mustAssignTag(t, p, "obj-13", "team", "alpha")
	if _, err := p.SealSegment(); err != nil {
		t.Fatalf("SealSegment failed: %v", err)
	}
	data, err := p.ExportPlane()
	if err != nil {
		t.Fatalf("ExportPlane failed: %v", err)
	}
	restored := impl.NewPostingPlane(testPostingLimits())
	if err := restored.LoadPlane(data); err != nil {
		t.Fatalf("LoadPlane failed: %v", err)
	}
	if value, ok := restored.ValueOf("obj-13", "team"); !ok || value != "alpha" {
		t.Fatalf("restored ValueOf(team) = %q/%v, want alpha", value, ok)
	}
	if objects := restored.Lookup("team"); len(objects) != 1 || objects[0].ObjectID != "obj-13" {
		t.Fatalf("restored Lookup(team) = %+v, want obj-13", objects)
	}
	if stats := restored.Stats(); stats.Objects != 1 || stats.Postings != 1 || stats.Generation != 1 {
		t.Fatalf("restored stats = %+v, want one object, one posting and generation 1", stats)
	}
	if err := restored.LoadPlane(nil); !errors.Is(err, impl.ErrBadExport) {
		t.Fatalf("nil export error = %v, want ErrBadExport", err)
	}
	truncated := data[:len(data)/2]
	if err := restored.LoadPlane(truncated); !errors.Is(err, impl.ErrBadExport) {
		t.Fatalf("truncated export error = %v, want ErrBadExport", err)
	}
	if value, ok := restored.ValueOf("obj-13", "team"); !ok || value != "alpha" {
		t.Fatalf("value after rejected loads = %q/%v, want the untouched posting", value, ok)
	}
}

func TestConcurrentDistinctTagsLandOnce(t *testing.T) {
	limits := testPostingLimits()
	limits.MaxObjects = 16
	limits.MaxCardsPerTag = 16
	limits.MaxSegments = 8
	p := impl.NewPostingPlane(limits)
	const workers = 8
	for i := 0; i < workers; i++ {
		mustRegisterObject(t, p, fmt.Sprintf("obj-%02d", i))
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = p.Assign(fmt.Sprintf("obj-%02d", i), fmt.Sprintf("tag-%02d", i), fmt.Sprintf("val-%02d", i))
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("assign %d failed: %v", i, err)
		}
	}
	if count := p.PostingCount(); count != workers {
		t.Fatalf("PostingCount() = %d, want %d after concurrent distinct tags", count, workers)
	}
	for i := 0; i < workers; i++ {
		objects := p.Lookup(fmt.Sprintf("tag-%02d", i))
		if len(objects) != 1 || objects[0].ObjectID != fmt.Sprintf("obj-%02d", i) {
			t.Fatalf("Lookup(tag-%02d) = %+v, want exactly one object", i, objects)
		}
	}
}
