package task

import (
	"errors"
	"testing"

	impl "gsb/batch69-go-game-loop-crossfade-seam"
)

func testStretchConfig() impl.StretchConfig {
	return impl.StretchConfig{
		MaxSlices:          6,
		MaxSourceFrames:    96000,
		MaxOverlapFrames:   4000,
		MinStretchPermille: 500,
		MaxStretchPermille: 2000,
		StretchBudget:      48000,
		MaxScanPerSplice:   128,
	}
}

func registerTestSlice(t *testing.T, s *impl.SliceSpliceScheduler, id string, start, end int) impl.SliceView {
	t.Helper()
	view, err := s.RegisterSlice(id, start, end)
	if err != nil {
		t.Fatalf("RegisterSlice(%q,%d,%d): %v", id, start, end, err)
	}
	return view
}

func TestApplyLimitsAdoptsStretchBounds(t *testing.T) {
	s := impl.NewSliceSpliceScheduler(testStretchConfig())
	want := impl.StretchConfig{
		MaxSlices:          9,
		MaxSourceFrames:    120000,
		MaxOverlapFrames:   6000,
		MinStretchPermille: 400,
		MaxStretchPermille: 2500,
		StretchBudget:      72000,
		MaxScanPerSplice:   192,
	}
	if err := s.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := s.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	if left := s.BudgetLeft(); left != want.StretchBudget {
		t.Fatalf("BudgetLeft() = %d, want %d", left, want.StretchBudget)
	}
	if stats := s.Stats(); stats.Slices != 0 || stats.Schedules != 0 || stats.Commits != 0 {
		t.Fatalf("Stats() = %+v, want an empty scheduler", stats)
	}
}

func TestApplyLimitsRejectsInvalidBounds(t *testing.T) {
	s := impl.NewSliceSpliceScheduler(testStretchConfig())
	cases := []impl.StretchConfig{
		{MaxSlices: 0, MaxSourceFrames: 1000, MaxOverlapFrames: 100, MinStretchPermille: 500, MaxStretchPermille: 2000, StretchBudget: 1000, MaxScanPerSplice: 8},
		{MaxSlices: 4, MaxSourceFrames: 0, MaxOverlapFrames: 100, MinStretchPermille: 500, MaxStretchPermille: 2000, StretchBudget: 1000, MaxScanPerSplice: 8},
		{MaxSlices: 4, MaxSourceFrames: 1000, MaxOverlapFrames: 0, MinStretchPermille: 500, MaxStretchPermille: 2000, StretchBudget: 1000, MaxScanPerSplice: 8},
		{MaxSlices: 4, MaxSourceFrames: 1000, MaxOverlapFrames: 100, MinStretchPermille: 2000, MaxStretchPermille: 500, StretchBudget: 1000, MaxScanPerSplice: 8},
		{MaxSlices: 4, MaxSourceFrames: 1000, MaxOverlapFrames: 100, MinStretchPermille: 500, MaxStretchPermille: 2000, StretchBudget: 0, MaxScanPerSplice: 8},
	}
	for i, cfg := range cases {
		if err := s.ApplyLimits(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyLimits(%+v) error = %v, want ErrInvalidArgument", i, cfg, err)
		}
	}
}

func TestRegisterSliceReportsSourceSpan(t *testing.T) {
	s := impl.NewSliceSpliceScheduler(testStretchConfig())
	view := registerTestSlice(t, s, "vox", 1000, 5000)
	if view.SliceID != "vox" || view.Generation != 1 || view.SourceStart != 1000 || view.SourceEnd != 5000 {
		t.Fatalf("RegisterSlice = %+v, want a slice spanning 1000 to 5000", view)
	}
	if view.StretchPermille != 1000 || view.OverlapFrames != 0 || view.WindowOpen || view.SeamGeneration != 0 {
		t.Fatalf("RegisterSlice = %+v, want an unstretched closed slice", view)
	}
	stored, ok := s.SliceInfo("vox")
	if !ok || stored != view {
		t.Fatalf("SliceInfo = %+v/%v, want the registered slice", stored, ok)
	}
	if list := s.ListSlices(); len(list) != 1 || list[0].SliceID != "vox" {
		t.Fatalf("ListSlices() = %+v, want one slice", list)
	}
	if stats := s.Stats(); stats.Slices != 1 || stats.Registers != 1 {
		t.Fatalf("Stats() = %+v, want one registered slice", stats)
	}
}

func TestRegisterSliceRejectsInvalidInput(t *testing.T) {
	s := impl.NewSliceSpliceScheduler(testStretchConfig())
	if _, err := s.RegisterSlice("", 0, 100); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("RegisterSlice with an empty id error = %v, want ErrInvalidArgument", err)
	}
	if _, err := s.RegisterSlice("flat", 500, 500); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("RegisterSlice with an empty span error = %v, want ErrInvalidArgument", err)
	}
	if _, err := s.RegisterSlice("back", 900, 100); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("RegisterSlice with an inverted span error = %v, want ErrInvalidArgument", err)
	}
	if _, err := s.RegisterSlice("long", 0, 96001); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("RegisterSlice beyond MaxSourceFrames error = %v, want ErrInvalidArgument", err)
	}
	registerTestSlice(t, s, "vox", 0, 100)
	if _, err := s.RegisterSlice("vox", 0, 100); !errors.Is(err, impl.ErrSliceExists) {
		t.Fatalf("duplicate RegisterSlice error = %v, want ErrSliceExists", err)
	}
}

func TestSetStretchReportsRatioAndGeneration(t *testing.T) {
	s := impl.NewSliceSpliceScheduler(testStretchConfig())
	registerTestSlice(t, s, "bed", 0, 8000)
	view, err := s.SetStretch("bed", 1500)
	if err != nil {
		t.Fatalf("SetStretch: %v", err)
	}
	if view.SliceID != "bed" || view.StretchPermille != 1500 || view.Generation != 2 {
		t.Fatalf("SetStretch = %+v, want ratio 1500 at generation 2", view)
	}
	if ratio, ok := s.StretchOf("bed"); !ok || ratio != 1500 {
		t.Fatalf("StretchOf = %d/%v, want 1500/true", ratio, ok)
	}
	if stats := s.Stats(); stats.Stretches != 1 {
		t.Fatalf("Stats() = %+v, want one stretch change", stats)
	}
}

func TestSetStretchRejectsOutOfBandRatio(t *testing.T) {
	s := impl.NewSliceSpliceScheduler(testStretchConfig())
	registerTestSlice(t, s, "bed", 0, 8000)
	if _, err := s.SetStretch("bed", 499); !errors.Is(err, impl.ErrStretchOutOfRange) {
		t.Fatalf("SetStretch below the band error = %v, want ErrStretchOutOfRange", err)
	}
	if _, err := s.SetStretch("bed", 2001); !errors.Is(err, impl.ErrStretchOutOfRange) {
		t.Fatalf("SetStretch above the band error = %v, want ErrStretchOutOfRange", err)
	}
	if _, err := s.SetStretch("ghost", 1200); !errors.Is(err, impl.ErrSliceMissing) {
		t.Fatalf("SetStretch on an unknown slice error = %v, want ErrSliceMissing", err)
	}
	if ratio, _ := s.StretchOf("bed"); ratio != 1000 {
		t.Fatalf("StretchOf = %d, want the original 1000", ratio)
	}
	if stats := s.Stats(); stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want three rejections", stats)
	}
}

func TestOpenWindowReportsOverlapAndClosesOnRestretch(t *testing.T) {
	s := impl.NewSliceSpliceScheduler(testStretchConfig())
	registerTestSlice(t, s, "pad", 0, 12000)
	view, err := s.OpenWindow("pad", 1200)
	if err != nil {
		t.Fatalf("OpenWindow: %v", err)
	}
	if view.OverlapFrames != 1200 || !view.WindowOpen {
		t.Fatalf("OpenWindow = %+v, want an open 1200 frame window", view)
	}
	if frames, ok := s.WindowFrames("pad"); !ok || frames != 1200 {
		t.Fatalf("WindowFrames = %d/%v, want 1200/true", frames, ok)
	}
	if _, err := s.OpenWindow("pad", 4001); !errors.Is(err, impl.ErrWindowTooLong) {
		t.Fatalf("OpenWindow beyond the cap error = %v, want ErrWindowTooLong", err)
	}
	restretched, err := s.SetStretch("pad", 1200)
	if err != nil {
		t.Fatalf("SetStretch: %v", err)
	}
	if restretched.WindowOpen || restretched.OverlapFrames != 0 {
		t.Fatalf("SetStretch = %+v, want the old window closed", restretched)
	}
}

func TestDropSliceAndListSlicesReconcile(t *testing.T) {
	s := impl.NewSliceSpliceScheduler(testStretchConfig())
	registerTestSlice(t, s, "one", 0, 1000)
	registerTestSlice(t, s, "two", 2000, 3000)
	if err := s.DropSlice("one"); err != nil {
		t.Fatalf("DropSlice: %v", err)
	}
	list := s.ListSlices()
	if len(list) != 1 || list[0].SliceID != "two" {
		t.Fatalf("ListSlices() = %+v, want only the remaining slice", list)
	}
	if _, ok := s.SliceInfo("one"); ok {
		t.Fatal("SliceInfo reports a dropped slice")
	}
	if err := s.DropSlice("one"); !errors.Is(err, impl.ErrSliceMissing) {
		t.Fatalf("DropSlice on a missing slice error = %v, want ErrSliceMissing", err)
	}
	if stats := s.Stats(); stats.Slices != 1 || stats.Drops != 1 {
		t.Fatalf("Stats() = %+v, want one slice and one drop", stats)
	}
}
