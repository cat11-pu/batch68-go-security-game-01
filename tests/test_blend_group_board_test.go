package task

import (
	"errors"
	"math"
	"testing"

	impl "gsb/batch69-go-game-transparent-depth-order"
)

func testBlendLimits() impl.BlendLimits {
	return impl.BlendLimits{
		MaxGroups:          8,
		MaxDepth:           4,
		MaxGroupFragments:  16,
		MaxFragmentBudget:  64,
		MaxMergeDepth:      3,
		MaxComparePerMerge: 128,
	}
}

func openTestFrame(t *testing.T, b *impl.BlendGroupBoard, frame uint64) impl.FrameView {
	t.Helper()
	view, err := b.OpenFrame(frame)
	if err != nil {
		t.Fatalf("OpenFrame(%d): %v", frame, err)
	}
	return view
}

func submitTestGroup(t *testing.T, b *impl.BlendGroupBoard, id string, near, far, alpha float64, fragments int) impl.GroupView {
	t.Helper()
	view, err := b.SubmitGroup(id, near, far, alpha, fragments)
	if err != nil {
		t.Fatalf("SubmitGroup(%q,%v,%v,%v,%d): %v", id, near, far, alpha, fragments, err)
	}
	return view
}

func TestApplyLimitsAdoptsBoardBounds(t *testing.T) {
	b := impl.NewBlendGroupBoard(testBlendLimits())
	want := impl.BlendLimits{
		MaxGroups:          12,
		MaxDepth:           6,
		MaxGroupFragments:  32,
		MaxFragmentBudget:  512,
		MaxMergeDepth:      4,
		MaxComparePerMerge: 256,
	}
	if err := b.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := b.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	if used, total := b.FragmentUsage(); used != 0 || total != want.MaxFragmentBudget {
		t.Fatalf("FragmentUsage = %d/%d, want an empty board at the new budget", used, total)
	}
	if info := b.FrameInfo(); info.Frame != 0 || info.Groups != 0 {
		t.Fatalf("FrameInfo = %+v, want an unopened frame", info)
	}
	if count := b.GroupCount(); count != 0 {
		t.Fatalf("GroupCount = %d, want 0", count)
	}
}

func TestApplyLimitsRejectsInvalidBounds(t *testing.T) {
	b := impl.NewBlendGroupBoard(testBlendLimits())
	bad := testBlendLimits()
	bad.MaxDepth = 0
	if err := b.ApplyLimits(bad); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyLimits with a zero depth ceiling = %v, want ErrInvalidArgument", err)
	}
	bad = testBlendLimits()
	bad.MaxMergeDepth = 0
	if err := b.ApplyLimits(bad); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyLimits with a zero merge depth = %v, want ErrInvalidArgument", err)
	}
	if got := b.Limits(); got != testBlendLimits() {
		t.Fatalf("Limits() = %+v, want the original bounds", got)
	}
}

func TestOpenFrameStartsOpenFrame(t *testing.T) {
	b := impl.NewBlendGroupBoard(testBlendLimits())
	view := openTestFrame(t, b, 1)
	if view.Frame != 1 || view.State != impl.FrameOpen || view.Groups != 0 || view.Ordered != 0 {
		t.Fatalf("OpenFrame = %+v, want an empty open frame 1", view)
	}
	info := b.FrameInfo()
	if info.Frame != 1 || info.State != impl.FrameOpen {
		t.Fatalf("FrameInfo = %+v, want the open frame 1", info)
	}
	if _, err := b.OpenFrame(3); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("OpenFrame skipping frame 2 = %v, want ErrFrameOrder", err)
	}
	if stats := b.Stats(); stats.Submits != 0 || stats.Freezes != 0 {
		t.Fatalf("Stats() = %+v, want an untouched board", stats)
	}
}

func TestSubmitGroupReportsSpanAndAlpha(t *testing.T) {
	b := impl.NewBlendGroupBoard(testBlendLimits())
	openTestFrame(t, b, 1)
	view := submitTestGroup(t, b, "water", 0.2, 1.6, 0.5, 6)
	if view.GroupID != "water" || view.Frame != 1 || view.State != impl.GroupOpen {
		t.Fatalf("SubmitGroup = %+v, want an open group in frame 1", view)
	}
	if math.Abs(view.Near-0.2) > 1e-9 || math.Abs(view.Far-1.6) > 1e-9 || math.Abs(view.Alpha-0.5) > 1e-9 {
		t.Fatalf("SubmitGroup span = %+v, want near 0.2 far 1.6 alpha 0.5", view)
	}
	if view.Fragments != 6 || view.Chain != 1 {
		t.Fatalf("SubmitGroup = %+v, want six fragments in a chain of one", view)
	}
	stored, ok := b.GroupInfo("water")
	if !ok || stored != view {
		t.Fatalf("GroupInfo = %+v/%v, want the submitted group", stored, ok)
	}
	if used, total := b.FragmentUsage(); used != 6 || total != testBlendLimits().MaxFragmentBudget {
		t.Fatalf("FragmentUsage = %d/%d, want 6/%d", used, total, testBlendLimits().MaxFragmentBudget)
	}
	if stats := b.Stats(); stats.Submits != 1 || stats.Groups != 1 {
		t.Fatalf("Stats() = %+v, want one submission", stats)
	}
}

func TestSubmitGroupRejectsDuplicateID(t *testing.T) {
	b := impl.NewBlendGroupBoard(testBlendLimits())
	openTestFrame(t, b, 1)
	submitTestGroup(t, b, "water", 0.2, 1.0, 0.5, 4)
	if _, err := b.SubmitGroup("water", 0.5, 2.0, 0.25, 2); !errors.Is(err, impl.ErrGroupExists) {
		t.Fatalf("duplicate SubmitGroup = %v, want ErrGroupExists", err)
	}
	stored, ok := b.GroupInfo("water")
	if !ok || stored.Fragments != 4 || math.Abs(stored.Far-1.0) > 1e-9 {
		t.Fatalf("GroupInfo = %+v/%v, want the original group untouched", stored, ok)
	}
	if used, _ := b.FragmentUsage(); used != 4 {
		t.Fatalf("FragmentUsage used = %d, want 4", used)
	}
}

func TestSubmitGroupRejectsInvalidSpanAndAlpha(t *testing.T) {
	b := impl.NewBlendGroupBoard(testBlendLimits())
	openTestFrame(t, b, 1)
	cases := []struct {
		name             string
		near, far, alpha float64
		fragments        int
	}{
		{"inverted", 2.0, 1.0, 0.5, 4},
		{"negative-near", -0.1, 1.0, 0.5, 4},
		{"past-depth", 1.0, 5.0, 0.5, 4},
		{"zero-alpha", 0.1, 1.0, 0, 4},
		{"alpha-above-one", 0.1, 1.0, 1.5, 4},
		{"zero-fragments", 0.1, 1.0, 0.5, 0},
		{"fragments-above-cap", 0.1, 1.0, 0.5, 17},
	}
	for _, tc := range cases {
		if _, err := b.SubmitGroup("bad", tc.near, tc.far, tc.alpha, tc.fragments); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("%s: SubmitGroup = %v, want ErrInvalidArgument", tc.name, err)
		}
	}
	if count := b.GroupCount(); count != 0 {
		t.Fatalf("GroupCount = %d, want no accepted group", count)
	}
}

func TestAdjustSpanMovesGroupAndRejectsStaleFrame(t *testing.T) {
	b := impl.NewBlendGroupBoard(testBlendLimits())
	openTestFrame(t, b, 1)
	submitTestGroup(t, b, "water", 0.2, 1.0, 0.5, 4)
	view, err := b.AdjustSpan("water", 0.1, 2.0, 1)
	if err != nil {
		t.Fatalf("AdjustSpan: %v", err)
	}
	if math.Abs(view.Near-0.1) > 1e-9 || math.Abs(view.Far-2.0) > 1e-9 || view.Frame != 1 {
		t.Fatalf("AdjustSpan = %+v, want the moved span in frame 1", view)
	}
	alphaView, err := b.SetAlpha("water", 0.75, 1)
	if err != nil {
		t.Fatalf("SetAlpha: %v", err)
	}
	if math.Abs(alphaView.Alpha-0.75) > 1e-9 {
		t.Fatalf("SetAlpha = %+v, want alpha 0.75", alphaView)
	}
	if _, err := b.AdjustSpan("water", 0.2, 1.5, 2); !errors.Is(err, impl.ErrStaleFrame) {
		t.Fatalf("AdjustSpan against frame 2 = %v, want ErrStaleFrame", err)
	}
	stored, ok := b.GroupInfo("water")
	if !ok || math.Abs(stored.Near-0.1) > 1e-9 {
		t.Fatalf("GroupInfo = %+v/%v, want the accepted span", stored, ok)
	}
}

func TestSetFragmentBudgetRejectsOverBudget(t *testing.T) {
	b := impl.NewBlendGroupBoard(testBlendLimits())
	openTestFrame(t, b, 1)
	submitTestGroup(t, b, "water", 0.1, 1.0, 0.5, 16)
	if err := b.SetFragmentBudget(8); err != nil {
		t.Fatalf("SetFragmentBudget: %v", err)
	}
	if used, total := b.FragmentUsage(); used != 16 || total != 8 {
		t.Fatalf("FragmentUsage = %d/%d, want 16/8 after the cut", used, total)
	}
	if _, err := b.SubmitGroup("mist", 1.0, 2.0, 0.25, 1); !errors.Is(err, impl.ErrFragmentBudget) {
		t.Fatalf("SubmitGroup over the budget = %v, want ErrFragmentBudget", err)
	}
	if err := b.SetFragmentBudget(0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("SetFragmentBudget(0) = %v, want ErrInvalidArgument", err)
	}
	if err := b.SetFragmentBudget(testBlendLimits().MaxFragmentBudget + 1); !errors.Is(err, impl.ErrFragmentBudget) {
		t.Fatalf("SetFragmentBudget above the ceiling = %v, want ErrFragmentBudget", err)
	}
}
