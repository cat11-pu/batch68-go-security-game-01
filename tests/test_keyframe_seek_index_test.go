package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch69-go-game-keyframe-seek-index"
)

func testSeekConfig() impl.SeekConfig {
	return impl.SeekConfig{
		MaxSources:        6,
		MaxGOPs:           16,
		MaxSpanMs:         60000,
		MaxComparePerSeek: 256,
	}
}

func registerTestSource(t *testing.T, s *impl.SeekIndex, id string, frames, durationMs int) impl.SourceView {
	t.Helper()
	view, err := s.RegisterSource(id, frames, durationMs)
	if err != nil {
		t.Fatalf("RegisterSource(%q,%d,%d): %v", id, frames, durationMs, err)
	}
	return view
}

func addTestGOP(t *testing.T, s *impl.SeekIndex, id string, generation uint64, startFrame, endFrame, startMs, endMs int) impl.GOPView {
	t.Helper()
	view, err := s.AddGOP(id, generation, startFrame, endFrame, startMs, endMs)
	if err != nil {
		t.Fatalf("AddGOP(%q,%d,%d,%d,%d,%d): %v", id, generation, startFrame, endFrame, startMs, endMs, err)
	}
	return view
}

func TestConfigureAdoptsSeekBounds(t *testing.T) {
	s := impl.NewSeekIndex(testSeekConfig())
	want := impl.SeekConfig{
		MaxSources:        8,
		MaxGOPs:           32,
		MaxSpanMs:         120000,
		MaxComparePerSeek: 512,
	}
	if err := s.Configure(want); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	if got := s.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	bad := want
	bad.MaxComparePerSeek = 0
	if err := s.Configure(bad); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("Configure with a zero compare budget = %v, want ErrInvalidArgument", err)
	}
	if got := s.Config(); got != want {
		t.Fatalf("Config() after a rejected Configure = %+v, want the previous bounds %+v", got, want)
	}
	if stats := s.Stats(); stats.Sources != 0 || stats.GOPs != 0 || stats.Seeks != 0 || stats.Merges != 0 {
		t.Fatalf("Stats() = %+v, want an empty index", stats)
	}
	if _, ok := s.Tolerance("ghost"); ok {
		t.Fatal("Tolerance reports an unknown source")
	}
}

func TestRegisterSourceReportsDuration(t *testing.T) {
	s := impl.NewSeekIndex(testSeekConfig())
	view := registerTestSource(t, s, "clip", 90000, 3600000)
	if view.SourceID != "clip" || view.Generation != 1 || view.Frames != 90000 || view.DurationMs != 3600000 {
		t.Fatalf("RegisterSource = %+v, want a 90000 frame source lasting an hour", view)
	}
	if view.GOPs != 0 || view.InheritedGOPs != 0 || view.ToleranceMs != 0 {
		t.Fatalf("RegisterSource = %+v, want no GOPs, no inherited GOPs and zero tolerance", view)
	}
	stored, ok := s.SourceInfo("clip")
	if !ok || stored != view {
		t.Fatalf("SourceInfo = %+v/%v, want the registered source", stored, ok)
	}
	list := s.ListSources()
	if len(list) != 1 || list[0] != view {
		t.Fatalf("ListSources() = %+v, want the registered source", list)
	}
	if stats := s.Stats(); stats.Sources != 1 || stats.Registers != 1 || stats.GOPs != 0 {
		t.Fatalf("Stats() = %+v, want one registered source", stats)
	}
}

func TestRegisterRejectsInvalidSource(t *testing.T) {
	s := impl.NewSeekIndex(testSeekConfig())
	cases := []struct {
		id       string
		frames   int
		duration int
	}{
		{"", 100, 1000},
		{"clip", 0, 1000},
		{"clip", -1, 1000},
		{"clip", 100, 0},
		{"clip", 100, -1},
	}
	for _, tc := range cases {
		if _, err := s.RegisterSource(tc.id, tc.frames, tc.duration); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("RegisterSource(%q,%d,%d) = %v, want ErrInvalidArgument", tc.id, tc.frames, tc.duration, err)
		}
	}
	if stats := s.Stats(); stats.Sources != 0 || stats.Registers != 0 || stats.Rejected != int64(len(cases)) {
		t.Fatalf("Stats() = %+v, want no sources and %d rejections", stats, len(cases))
	}
}

func TestAddGOPReportsRange(t *testing.T) {
	s := impl.NewSeekIndex(testSeekConfig())
	registerTestSource(t, s, "clip", 90000, 3600000)
	view := addTestGOP(t, s, "clip", 1, 0, 249, 0, 9999)
	want := impl.GOPView{
		SourceID:   "clip",
		Generation: 1,
		Ordinal:    0,
		StartFrame: 0,
		EndFrame:   249,
		StartMs:    0,
		EndMs:      9999,
	}
	if view != want {
		t.Fatalf("AddGOP = %+v, want %+v", view, want)
	}
	stored, ok := s.GOPAt("clip", 0)
	if !ok || stored != want {
		t.Fatalf("GOPAt = %+v/%v, want the added GOP", stored, ok)
	}
	info, ok := s.SourceInfo("clip")
	if !ok || info.GOPs != 1 || info.InheritedGOPs != 0 {
		t.Fatalf("SourceInfo = %+v/%v, want one current-generation GOP", info, ok)
	}
	addTestGOP(t, s, "clip", 1, 250, 499, 10000, 19999)
	frames, ms, ok := s.Span("clip")
	if !ok || frames != 499 || ms != 19999 {
		t.Fatalf("Span = %d/%d/%v, want 499 frames over 19999 ms", frames, ms, ok)
	}
	if stats := s.Stats(); stats.GOPs != 2 {
		t.Fatalf("Stats() = %+v, want two GOPs", stats)
	}
}

func TestSeekLandsOnPreviousGOP(t *testing.T) {
	s := impl.NewSeekIndex(testSeekConfig())
	registerTestSource(t, s, "clip", 90000, 3600000)
	addTestGOP(t, s, "clip", 1, 0, 249, 0, 9999)
	addTestGOP(t, s, "clip", 1, 250, 499, 10000, 19999)
	addTestGOP(t, s, "clip", 1, 500, 749, 20000, 29999)

	seek, err := s.Seek("clip", 15000)
	if err != nil {
		t.Fatalf("Seek: %v", err)
	}
	if seek.SourceID != "clip" || seek.TargetMs != 15000 || seek.Generation != 1 || seek.Ordinal != 1 {
		t.Fatalf("Seek = %+v, want the second generation-one GOP", seek)
	}
	if seek.StartFrame != 250 || seek.StartMs != 10000 || seek.EndMs != 19999 || seek.Exact || seek.Crossed {
		t.Fatalf("Seek = %+v, want frame 250 from the 10000 ms GOP", seek)
	}
	if seek.Compared <= 0 || seek.Compared > 256 {
		t.Fatalf("Seek compared %d records, want 1..256", seek.Compared)
	}

	seek, err = s.Seek("clip", 20000)
	if err != nil {
		t.Fatalf("Seek at a GOP start: %v", err)
	}
	if seek.StartFrame != 500 || seek.StartMs != 20000 || !seek.Exact {
		t.Fatalf("Seek = %+v, want the exact 20000 ms GOP", seek)
	}

	seek, err = s.Seek("clip", 30000)
	if err != nil {
		t.Fatalf("Seek after the last GOP start: %v", err)
	}
	if seek.StartFrame != 500 || seek.StartMs != 20000 || seek.Exact {
		t.Fatalf("Seek = %+v, want the preceding 20000 ms GOP", seek)
	}

	if _, err := s.Seek("clip", -1); !errors.Is(err, impl.ErrTimestampOutOfRange) {
		t.Fatalf("negative seek error = %v, want ErrTimestampOutOfRange", err)
	}
	if _, err := s.Seek("clip", 3600001); !errors.Is(err, impl.ErrTimestampOutOfRange) {
		t.Fatalf("seek past the duration error = %v, want ErrTimestampOutOfRange", err)
	}
	if stats := s.Stats(); stats.Seeks != 3 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want three seeks and two rejections", stats)
	}
}

func TestLocateReportsCoveringGOP(t *testing.T) {
	s := impl.NewSeekIndex(testSeekConfig())
	registerTestSource(t, s, "clip", 90000, 3600000)
	addTestGOP(t, s, "clip", 1, 0, 249, 0, 9999)
	addTestGOP(t, s, "clip", 1, 250, 499, 10000, 19999)
	addTestGOP(t, s, "clip", 1, 500, 749, 20000, 29999)

	view, err := s.Locate("clip", 12000)
	if err != nil {
		t.Fatalf("Locate: %v", err)
	}
	if view.StartFrame != 250 || view.EndFrame != 499 || view.StartMs != 10000 || view.EndMs != 19999 || view.Ordinal != 1 {
		t.Fatalf("Locate = %+v, want the 10000..19999 ms GOP", view)
	}
	list, err := s.GOPs("clip")
	if err != nil || len(list) != 3 {
		t.Fatalf("GOPs = %+v/%v, want three ordered GOPs", list, err)
	}
	if list[0].StartFrame != 0 || list[1].StartFrame != 250 || list[2].StartFrame != 500 {
		t.Fatalf("GOPs = %+v, want increasing start frames", list)
	}
	if list[0].Ordinal != 0 || list[1].Ordinal != 1 || list[2].Ordinal != 2 {
		t.Fatalf("GOPs = %+v, want ordinals 0,1,2", list)
	}
	info, err := s.SetTolerance("clip", 600)
	if err != nil {
		t.Fatalf("SetTolerance: %v", err)
	}
	if info.ToleranceMs != 600 {
		t.Fatalf("SetTolerance = %+v, want 600 ms", info)
	}
	if tolerance, ok := s.Tolerance("clip"); !ok || tolerance != 600 {
		t.Fatalf("Tolerance = %d/%v, want 600/true", tolerance, ok)
	}
	if view, err = s.Locate("clip", 20500); err != nil || view.StartFrame != 500 {
		t.Fatalf("Locate inside the last GOP = %+v/%v, want frame 500", view, err)
	}
	if _, err = s.Locate("clip", 31000); !errors.Is(err, impl.ErrGOPMissing) {
		t.Fatalf("Locate beyond the last GOP and its tolerance = %v, want ErrGOPMissing", err)
	}
	if _, err = s.Locate("clip", 3600001); !errors.Is(err, impl.ErrTimestampOutOfRange) {
		t.Fatalf("tolerance widened the source duration: error = %v, want ErrTimestampOutOfRange", err)
	}
}

func TestRemoveGOPUpdatesCursor(t *testing.T) {
	s := impl.NewSeekIndex(testSeekConfig())
	registerTestSource(t, s, "clip", 90000, 3600000)
	addTestGOP(t, s, "clip", 1, 0, 249, 0, 9999)
	addTestGOP(t, s, "clip", 1, 250, 499, 10000, 19999)
	addTestGOP(t, s, "clip", 1, 500, 749, 20000, 29999)

	view, err := s.RemoveGOP("clip", 250)
	if err != nil {
		t.Fatalf("RemoveGOP: %v", err)
	}
	if view.GOPs != 2 {
		t.Fatalf("RemoveGOP = %+v, want two GOPs left", view)
	}
	if _, ok := s.GOPAt("clip", 250); ok {
		t.Fatal("GOPAt reports the removed GOP")
	}
	seek, err := s.Seek("clip", 15000)
	if err != nil {
		t.Fatalf("Seek after removal: %v", err)
	}
	if seek.StartFrame != 0 || seek.StartMs != 0 {
		t.Fatalf("Seek after removal = %+v, want the preceding GOP at frame 0", seek)
	}
	list, err := s.GOPs("clip")
	if err != nil || len(list) != 2 || list[0].StartFrame != 0 || list[1].StartFrame != 500 {
		t.Fatalf("GOPs after removal = %+v/%v, want frames 0 and 500", list, err)
	}
	if list[1].Ordinal != 1 {
		t.Fatalf("GOPs after removal = %+v, want the surviving GOP renumbered", list)
	}
	if _, err := s.RemoveGOP("clip", 9999); !errors.Is(err, impl.ErrGOPMissing) {
		t.Fatalf("removing an unknown GOP = %v, want ErrGOPMissing", err)
	}
	if _, err := s.RemoveGOP("ghost", 0); !errors.Is(err, impl.ErrSourceMissing) {
		t.Fatalf("removing a GOP from an unknown source = %v, want ErrSourceMissing", err)
	}
	if stats := s.Stats(); stats.GOPs != 2 {
		t.Fatalf("Stats() = %+v, want two live GOPs", stats)
	}
}

func TestRebuildAndRemoveSourceReconcile(t *testing.T) {
	s := impl.NewSeekIndex(testSeekConfig())
	registerTestSource(t, s, "clip", 90000, 3600000)
	addTestGOP(t, s, "clip", 1, 0, 249, 0, 9999)
	addTestGOP(t, s, "clip", 1, 250, 499, 10000, 19999)

	view, err := s.Rebuild("clip")
	if err != nil {
		t.Fatalf("Rebuild: %v", err)
	}
	if view.GOPs != 2 {
		t.Fatalf("Rebuild = %+v, want two GOPs", view)
	}
	if stats := s.Stats(); stats.Rebuilds != 1 {
		t.Fatalf("Stats() = %+v, want one rebuild", stats)
	}
	list, err := s.GOPs("clip")
	if err != nil || len(list) != 2 || list[0].Ordinal != 0 || list[1].Ordinal != 1 {
		t.Fatalf("GOPs after rebuild = %+v/%v, want two ordered GOPs", list, err)
	}
	frames, ms, ok := s.Span("clip")
	if !ok || frames != 499 || ms != 19999 {
		t.Fatalf("Span = %d/%d/%v, want 499 frames over 19999 ms", frames, ms, ok)
	}

	if err := s.RemoveSource("clip"); err != nil {
		t.Fatalf("RemoveSource: %v", err)
	}
	if _, ok := s.SourceInfo("clip"); ok {
		t.Fatal("SourceInfo still reports the removed source")
	}
	if list := s.ListSources(); len(list) != 0 {
		t.Fatalf("ListSources() = %+v, want no sources", list)
	}
	if stats := s.Stats(); stats.Sources != 0 || stats.GOPs != 0 || stats.Removes != 1 {
		t.Fatalf("Stats() = %+v, want the source and its GOPs gone", stats)
	}
	if err := s.RemoveSource("clip"); !errors.Is(err, impl.ErrSourceMissing) {
		t.Fatalf("second RemoveSource = %v, want ErrSourceMissing", err)
	}
}

func TestRegisterRejectsDuplicateSource(t *testing.T) {
	s := impl.NewSeekIndex(testSeekConfig())
	registerTestSource(t, s, "clip", 90000, 3600000)
	if _, err := s.RegisterSource("clip", 100, 1000); !errors.Is(err, impl.ErrSourceExists) {
		t.Fatalf("duplicate source error = %v, want ErrSourceExists", err)
	}
	if view, ok := s.SourceInfo("clip"); !ok || view.Frames != 90000 {
		t.Fatalf("SourceInfo = %+v/%v, want the original source", view, ok)
	}
	if stats := s.Stats(); stats.Sources != 1 || stats.Registers != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one source and one rejection", stats)
	}
}

func TestAddGOPRejectsOverlapAndStaleGeneration(t *testing.T) {
	s := impl.NewSeekIndex(testSeekConfig())
	registerTestSource(t, s, "clip", 90000, 3600000)
	addTestGOP(t, s, "clip", 1, 250, 499, 10000, 19999)

	bad := []struct {
		generation           uint64
		startFrame, endFrame int
		startMs, endMs       int
		want                 error
	}{
		{1, 250, 499, 10000, 19999, impl.ErrGOPOverlap},
		{1, 200, 300, 30000, 30999, impl.ErrGOPOverlap},
		{1, 600, 700, 15000, 15999, impl.ErrGOPOverlap},
		{2, 750, 800, 30000, 30999, impl.ErrStaleGeneration},
		{1, 800, 700, 30000, 30999, impl.ErrInvalidArgument},
		{1, 750, 800, 30000, 3600000, impl.ErrInvalidArgument},
		{1, 750, 800, 30000, 100000, impl.ErrInvalidArgument},
	}
	for _, tc := range bad {
		if _, err := s.AddGOP("clip", tc.generation, tc.startFrame, tc.endFrame, tc.startMs, tc.endMs); !errors.Is(err, tc.want) {
			t.Fatalf("AddGOP(%d,%d,%d,%d,%d) = %v, want %v", tc.generation, tc.startFrame, tc.endFrame, tc.startMs, tc.endMs, err, tc.want)
		}
	}
	if _, err := s.AddGOP("ghost", 1, 0, 10, 0, 100); !errors.Is(err, impl.ErrSourceMissing) {
		t.Fatalf("GOP on an unknown source = %v, want ErrSourceMissing", err)
	}
	if view, ok := s.GOPAt("clip", 250); !ok || view.StartMs != 10000 || view.EndMs != 19999 {
		t.Fatalf("GOPAt = %+v/%v, want the original GOP intact", view, ok)
	}
	if info, ok := s.SourceInfo("clip"); !ok || info.GOPs != 1 {
		t.Fatalf("SourceInfo = %+v/%v, want one GOP", info, ok)
	}
	if stats := s.Stats(); stats.GOPs != 1 {
		t.Fatalf("Stats() = %+v, want one live GOP", stats)
	}
}

func TestGOPAndSourceCaps(t *testing.T) {
	cfg := testSeekConfig()
	cfg.MaxGOPs = 2
	cfg.MaxSources = 2
	s := impl.NewSeekIndex(cfg)
	registerTestSource(t, s, "a", 100, 1000)
	registerTestSource(t, s, "b", 100, 1000)
	if _, err := s.RegisterSource("c", 100, 1000); !errors.Is(err, impl.ErrSourceCap) {
		t.Fatalf("registration over the source cap = %v, want ErrSourceCap", err)
	}
	addTestGOP(t, s, "a", 1, 0, 9, 0, 999)
	addTestGOP(t, s, "a", 1, 10, 19, 1000, 1999)
	if _, err := s.AddGOP("a", 1, 20, 29, 2000, 2999); !errors.Is(err, impl.ErrGOPLimit) {
		t.Fatalf("GOP over the per-source cap = %v, want ErrGOPLimit", err)
	}
	if info, ok := s.SourceInfo("a"); !ok || info.GOPs != 2 {
		t.Fatalf("SourceInfo = %+v/%v, want two GOPs", info, ok)
	}
	if stats := s.Stats(); stats.Sources != 2 || stats.GOPs != 2 {
		t.Fatalf("Stats() = %+v, want two sources and two GOPs", stats)
	}
}

func TestGenerationMergeKeepsInheritedGOPs(t *testing.T) {
	s := impl.NewSeekIndex(testSeekConfig())
	registerTestSource(t, s, "clip", 90000, 3600000)
	addTestGOP(t, s, "clip", 1, 0, 249, 0, 9999)
	addTestGOP(t, s, "clip", 1, 250, 499, 10000, 19999)

	view, err := s.SetGeneration("clip", 2)
	if err != nil {
		t.Fatalf("SetGeneration: %v", err)
	}
	if view.Generation != 2 || view.GOPs != 2 || view.InheritedGOPs != 2 {
		t.Fatalf("SetGeneration = %+v, want generation two with two inherited GOPs", view)
	}
	if stats := s.Stats(); stats.Merges != 1 {
		t.Fatalf("Stats() = %+v, want one merge", stats)
	}
	seek, err := s.Seek("clip", 15000)
	if err != nil {
		t.Fatalf("Seek across the generation merge: %v", err)
	}
	if seek.StartFrame != 250 || seek.Generation != 1 || !seek.Crossed {
		t.Fatalf("Seek across the merge = %+v, want inherited frame 250", seek)
	}

	if _, err := s.AddGOP("clip", 1, 500, 749, 20000, 29999); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("write under the merged generation = %v, want ErrStaleGeneration", err)
	}
	added := addTestGOP(t, s, "clip", 2, 500, 749, 20000, 29999)
	if added.Generation != 2 || added.Ordinal != 2 {
		t.Fatalf("AddGOP after the merge = %+v, want a generation-two GOP appended at ordinal two", added)
	}
	info, ok := s.SourceInfo("clip")
	if !ok || info.Generation != 2 || info.GOPs != 3 || info.InheritedGOPs != 2 {
		t.Fatalf("SourceInfo = %+v/%v, want two inherited and three total GOPs", info, ok)
	}
	seek, err = s.Seek("clip", 22000)
	if err != nil || seek.StartFrame != 500 || seek.Generation != 2 || seek.Crossed {
		t.Fatalf("Seek in the current generation = %+v/%v, want current frame 500", seek, err)
	}
	seek, err = s.Seek("clip", 12000)
	if err != nil || seek.StartFrame != 250 || seek.Generation != 1 || !seek.Crossed {
		t.Fatalf("Seek in the inherited segment = %+v/%v, want inherited frame 250", seek, err)
	}
	if _, err := s.SetGeneration("clip", 2); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("merging into the same generation = %v, want ErrInvalidArgument", err)
	}
	if _, err := s.SetGeneration("clip", 1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("merging back to an older generation = %v, want ErrInvalidArgument", err)
	}
	if err := s.RemoveSource("clip"); err != nil {
		t.Fatalf("RemoveSource after a merge: %v", err)
	}
	if stats := s.Stats(); stats.Sources != 0 || stats.Removes != 1 || stats.Merges != 1 {
		t.Fatalf("Stats() = %+v, want the merged source removed without losing merge history", stats)
	}
}

func TestSnapshotRestoreIsOpaqueAndAtomic(t *testing.T) {
	s := impl.NewSeekIndex(testSeekConfig())
	registerTestSource(t, s, "clip", 90000, 3600000)
	registerTestSource(t, s, "trailer", 3000, 120000)
	addTestGOP(t, s, "clip", 1, 0, 249, 0, 9999)
	addTestGOP(t, s, "clip", 1, 250, 499, 10000, 19999)
	if _, err := s.SetTolerance("clip", 250); err != nil {
		t.Fatalf("SetTolerance: %v", err)
	}
	if _, err := s.SetGeneration("clip", 2); err != nil {
		t.Fatalf("SetGeneration: %v", err)
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewSeekIndex(impl.SeekConfig{MaxSources: 1, MaxGOPs: 1, MaxSpanMs: 1000, MaxComparePerSeek: 8})
	registerTestSource(t, target, "ghost", 10, 1000)
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := target.Config(); got != testSeekConfig() {
		t.Fatalf("Config after restore = %+v, want %+v", got, testSeekConfig())
	}
	info, ok := target.SourceInfo("clip")
	if !ok || info.Generation != 2 || info.GOPs != 2 || info.InheritedGOPs != 2 || info.ToleranceMs != 250 || info.DurationMs != 3600000 {
		t.Fatalf("SourceInfo after restore = %+v/%v, want generation, GOPs, tolerance and duration", info, ok)
	}
	if _, ok := target.SourceInfo("trailer"); !ok {
		t.Fatal("trailer missing after restore")
	}
	if _, ok := target.SourceInfo("ghost"); ok {
		t.Fatal("Restore kept a source that was not in the snapshot")
	}
	seek, err := target.Seek("clip", 15000)
	if err != nil {
		t.Fatalf("Seek after restore: %v", err)
	}
	if seek.StartFrame != 250 || seek.StartMs != 10000 || seek.Generation != 1 || !seek.Crossed {
		t.Fatalf("Seek after restore = %+v, want inherited frame 250 from 10000 ms", seek)
	}
	if _, err := target.AddGOP("clip", 1, 500, 749, 20000, 29999); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale write after restore = %v, want ErrStaleGeneration", err)
	}
	if _, err := target.AddGOP("clip", 2, 500, 749, 20000, 29999); err != nil {
		t.Fatalf("current-generation write after restore: %v", err)
	}
	if stats := target.Stats(); stats.Sources != 2 || stats.GOPs != 3 || stats.Merges != 1 {
		t.Fatalf("Stats() after restore = %+v, want two sources, three GOPs and one merge", stats)
	}

	corrupt := append([]byte(nil), data...)
	corrupt[len(corrupt)/2] ^= 0xff
	bad := [][]byte{
		nil,
		{},
		[]byte("not-a-gop-snapshot"),
		data[:len(data)/2],
		corrupt,
		append([]byte{0}, data...),
	}
	for i, payload := range bad {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if got := target.Config(); got != testSeekConfig() {
			t.Fatalf("Config after rejected payload %d = %+v, want the pre-restore bounds", i, got)
		}
		info, ok := target.SourceInfo("clip")
		if !ok || info.Generation != 2 || info.GOPs != 3 {
			t.Fatalf("SourceInfo after rejected payload %d = %+v/%v, want the untouched source", i, info, ok)
		}
		if _, ok := target.SourceInfo("ghost"); ok {
			t.Fatalf("rejected payload %d resurrected the ghost source", i)
		}
	}
}

func TestConcurrentSameKeyAddsKeepSingleRecord(t *testing.T) {
	s := impl.NewSeekIndex(testSeekConfig())
	registerTestSource(t, s, "clip", 90000, 3600000)
	const writers = 8

	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = s.AddGOP("clip", 1, 300, 320, 5000+n, 5999+n)
		}(i)
	}
	wg.Wait()
	successes := 0
	for i, err := range errs {
		if err == nil {
			successes++
			continue
		}
		if !errors.Is(err, impl.ErrGOPOverlap) {
			t.Fatalf("writer %d same-key error = %v, want ErrGOPOverlap", i, err)
		}
	}
	if successes != 1 {
		t.Fatalf("same-key adds succeeded %d times, want exactly one", successes)
	}

	second := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, second[n] = s.AddGOP("clip", 1, 400+n*10, 409+n*10, 9000, 9999)
		}(i)
	}
	wg.Wait()
	successes = 0
	for i, err := range second {
		if err == nil {
			successes++
			continue
		}
		if !errors.Is(err, impl.ErrGOPOverlap) {
			t.Fatalf("writer %d same-timestamp error = %v, want ErrGOPOverlap", i, err)
		}
	}
	if successes != 1 {
		t.Fatalf("same-timestamp adds succeeded %d times, want exactly one", successes)
	}

	list, err := s.GOPs("clip")
	if err != nil || len(list) != 2 {
		t.Fatalf("GOPs = %+v/%v, want exactly two records", list, err)
	}
	seenFrames := make(map[int]bool, len(list))
	seenTimes := make(map[int]bool, len(list))
	for _, gop := range list {
		if seenFrames[gop.StartFrame] {
			t.Fatalf("duplicate start frame %d in %+v", gop.StartFrame, list)
		}
		if seenTimes[gop.StartMs] {
			t.Fatalf("duplicate start timestamp %d in %+v", gop.StartMs, list)
		}
		seenFrames[gop.StartFrame] = true
		seenTimes[gop.StartMs] = true
	}
	if stats := s.Stats(); stats.GOPs != 2 || stats.Rejected != 14 {
		t.Fatalf("Stats() = %+v, want two GOPs and fourteen rejections", stats)
	}
}

func TestWideSeekMeetsCursorBudget(t *testing.T) {
	const compareBudget = 512
	for _, total := range []int{50000, 100000} {
		total := total
		t.Run(fmt.Sprintf("%d-gops", total), func(t *testing.T) {
			cfg := impl.SeekConfig{
				MaxSources:        2,
				MaxGOPs:           total,
				MaxSpanMs:         5000,
				MaxComparePerSeek: compareBudget,
			}
			s := impl.NewSeekIndex(cfg)
			frames := total * 30
			duration := total * 1000
			registerTestSource(t, s, "wide", frames, duration)

			runtime.GC()
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			for i := 0; i < total; i++ {
				addTestGOP(t, s, "wide", 1, i*30, i*30+29, i*1000, i*1000+999)
			}
			runtime.GC()
			runtime.ReadMemStats(&after)
			if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 64<<20 {
				t.Fatalf("%d GOPs use %d bytes, want at most 64 MiB", total, used)
			}

			for i := 0; i < 200; i++ {
				if _, err := s.Seek("wide", (i*4001*1000+17)%duration); err != nil {
					t.Fatalf("warm-up seek: %v", err)
				}
			}
			const probes = 2000
			latencies := make([]time.Duration, 0, probes)
			for i := 0; i < probes; i++ {
				target := (i*7919*1000 + 137) % duration
				start := time.Now()
				seek, err := s.Seek("wide", target)
				elapsed := time.Since(start)
				if err != nil {
					t.Fatalf("Seek(%d): %v", target, err)
				}
				if seek.Compared <= 0 || seek.Compared > compareBudget {
					t.Fatalf("Seek(%d) compared %d records, want 1..%d", target, seek.Compared, compareBudget)
				}
				latencies = append(latencies, elapsed)
			}
			sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
			p99 := latencies[len(latencies)*99/100-1]
			if p99 > 2*time.Millisecond {
				t.Fatalf("%d GOPs p99 seek = %v, want at most 2ms", total, p99)
			}
			if stats := s.Stats(); stats.GOPs != total {
				t.Fatalf("Stats() = %+v, want %d live GOPs", stats, total)
			}
		})
	}
}
