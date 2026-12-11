package task

import (
	"errors"
	"testing"

	impl "gsb/batch69-go-game-dynamic-resolution-scale"
)

func testLadderLimits() impl.LadderLimits {
	return impl.LadderLimits{
		MaxCameras:            6,
		MinScalePPM:           500000,
		MaxScalePPM:           1200000,
		MaxTiers:              8,
		MaxComparePerProposal: 256,
	}
}

func openTestCamera(t *testing.T, l *impl.ResolutionLadder, id string, width, height int) impl.CameraView {
	t.Helper()
	view, err := l.OpenCamera(id, width, height)
	if err != nil {
		t.Fatalf("OpenCamera(%q,%d,%d): %v", id, width, height, err)
	}
	return view
}

func addTestTier(t *testing.T, l *impl.ResolutionLadder, id string, scalePPM int) impl.TierView {
	t.Helper()
	view, err := l.AddTier(id, scalePPM)
	if err != nil {
		t.Fatalf("AddTier(%q,%d): %v", id, scalePPM, err)
	}
	return view
}

func armTestCamera(t *testing.T, l *impl.ResolutionLadder, id string) impl.CameraView {
	t.Helper()
	view, err := l.ArmCamera(id)
	if err != nil {
		t.Fatalf("ArmCamera(%q): %v", id, err)
	}
	return view
}

func TestApplyLimitsAdoptsLadderBounds(t *testing.T) {
	l := impl.NewResolutionLadder(testLadderLimits())
	want := impl.LadderLimits{
		MaxCameras:            8,
		MinScalePPM:           400000,
		MaxScalePPM:           1300000,
		MaxTiers:              12,
		MaxComparePerProposal: 512,
	}
	if err := l.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := l.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	broken := want
	broken.MaxTiers = 0
	if err := l.ApplyLimits(broken); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyLimits(broken) = %v, want ErrInvalidArgument", err)
	}
	if got := l.Config(); got != want {
		t.Fatalf("Config() after rejection = %+v, want the previous %+v", got, want)
	}
	if stats := l.Stats(); stats.Cameras != 0 || stats.Proposals != 0 || stats.Settles != 0 || stats.Compares != 0 {
		t.Fatalf("Stats() = %+v, want an empty ladder", stats)
	}
	if _, ok := l.Dwell("ghost"); ok {
		t.Fatal("Dwell reports an unknown camera")
	}
	if compares := l.Compares(); compares != 0 {
		t.Fatalf("Compares() = %d, want 0 before any proposal", compares)
	}
}

func TestOpenCameraReportsNativeTier(t *testing.T) {
	l := impl.NewResolutionLadder(testLadderLimits())
	view := openTestCamera(t, l, "main", 1920, 1080)
	want := impl.CameraView{
		CameraID:     "main",
		Generation:   1,
		NativeWidth:  1920,
		NativeHeight: 1080,
		ScalePPM:     1000000,
		Width:        1920,
		Height:       1080,
	}
	if view != want {
		t.Fatalf("OpenCamera = %+v, want %+v", view, want)
	}
	stored, ok := l.CameraInfo("main")
	if !ok || stored != view {
		t.Fatalf("CameraInfo = %+v/%v, want the opened camera", stored, ok)
	}
	if cameras := l.ListCameras(); len(cameras) != 1 || cameras[0].CameraID != "main" {
		t.Fatalf("ListCameras() = %+v, want one camera", cameras)
	}
	if width, height, ok := l.Dimensions("main"); !ok || width != 1920 || height != 1080 {
		t.Fatalf("Dimensions = %d,%d/%v, want the native size", width, height, ok)
	}
	if budget, ok := l.Budget("main"); !ok || budget != 16667 {
		t.Fatalf("Budget = %d/%v, want the 16667 microsecond default", budget, ok)
	}
	if stats := l.Stats(); stats.Cameras != 1 || stats.Opens != 1 {
		t.Fatalf("Stats() = %+v, want one opened camera", stats)
	}
}

func TestOpenCameraRejectsInvalidRegistration(t *testing.T) {
	l := impl.NewResolutionLadder(testLadderLimits())
	if _, err := l.OpenCamera("", 1920, 1080); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty camera id error = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.OpenCamera("zero-width", 0, 1080); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero width error = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.OpenCamera("zero-height", 1920, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero height error = %v, want ErrInvalidArgument", err)
	}
	openTestCamera(t, l, "main", 1920, 1080)
	if _, err := l.OpenCamera("main", 1280, 720); !errors.Is(err, impl.ErrCameraExists) {
		t.Fatalf("duplicate camera error = %v, want ErrCameraExists", err)
	}
	if stats := l.Stats(); stats.Cameras != 1 || stats.Opens != 1 {
		t.Fatalf("Stats() = %+v, want one camera after rejected opens", stats)
	}
}

func TestAddTierOrdersLadder(t *testing.T) {
	l := impl.NewResolutionLadder(testLadderLimits())
	openTestCamera(t, l, "main", 1920, 1080)
	last := addTestTier(t, l, "main", 750000)
	if last.Ordinal != 0 || last.ScalePPM != 750000 || last.Width != 1440 || last.Height != 810 {
		t.Fatalf("AddTier(750000) = %+v, want ordinal 0 at 1440x810", last)
	}
	lower := addTestTier(t, l, "main", 500000)
	if lower.Ordinal != 0 || lower.Width != 960 || lower.Height != 540 {
		t.Fatalf("AddTier(500000) = %+v, want the new lowest tier", lower)
	}
	upper := addTestTier(t, l, "main", 1000000)
	if upper.Ordinal != 2 || upper.Width != 1920 || upper.Height != 1080 {
		t.Fatalf("AddTier(1000000) = %+v, want ordinal 2 at the native size", upper)
	}
	if count, ok := l.TierCount("main"); !ok || count != 3 {
		t.Fatalf("TierCount = %d/%v, want 3", count, ok)
	}
	if stats := l.Stats(); stats.Adds != 3 {
		t.Fatalf("Stats() = %+v, want three adds", stats)
	}
}

func TestAddTierRejectsDuplicateTier(t *testing.T) {
	l := impl.NewResolutionLadder(testLadderLimits())
	openTestCamera(t, l, "main", 1920, 1080)
	addTestTier(t, l, "main", 750000)
	if _, err := l.AddTier("main", 750000); !errors.Is(err, impl.ErrTierDuplicate) {
		t.Fatalf("duplicate tier error = %v, want ErrTierDuplicate", err)
	}
	if count, ok := l.TierCount("main"); !ok || count != 1 {
		t.Fatalf("TierCount = %d/%v, want 1", count, ok)
	}
}

func TestAddTierRejectsOutOfRangeScale(t *testing.T) {
	l := impl.NewResolutionLadder(testLadderLimits())
	openTestCamera(t, l, "main", 1920, 1080)
	if _, err := l.AddTier("main", 499999); !errors.Is(err, impl.ErrTierRange) {
		t.Fatalf("tier below the minimum = %v, want ErrTierRange", err)
	}
	if _, err := l.AddTier("main", 1200001); !errors.Is(err, impl.ErrTierRange) {
		t.Fatalf("tier above the maximum = %v, want ErrTierRange", err)
	}
	if _, err := l.AddTier("main", 0); !errors.Is(err, impl.ErrTierRange) {
		t.Fatalf("zero tier = %v, want ErrTierRange", err)
	}
	if count, ok := l.TierCount("main"); !ok || count != 0 {
		t.Fatalf("TierCount = %d/%v, want an empty ladder", count, ok)
	}
}

func TestProposeLowersTierUnderPressure(t *testing.T) {
	l := impl.NewResolutionLadder(testLadderLimits())
	openTestCamera(t, l, "main", 1920, 1080)
	if _, err := l.SetBudget("main", 16667); err != nil {
		t.Fatalf("SetBudget: %v", err)
	}
	addTestTier(t, l, "main", 750000)
	armTestCamera(t, l, "main")
	proposal, err := l.Propose("main", 25000)
	if err != nil {
		t.Fatalf("Propose: %v", err)
	}
	if proposal.CameraID != "main" || proposal.Ticket != 1 || proposal.FromPPM != 1000000 || proposal.ToPPM != 750000 {
		t.Fatalf("Propose = %+v, want ticket 1 moving from native to 750000", proposal)
	}
	if proposal.DeltaPPM != -250000 || proposal.Frame != 0 {
		t.Fatalf("Propose = %+v, want a negative delta proposed at frame 0", proposal)
	}
	if stats := l.Stats(); stats.Proposals != 1 {
		t.Fatalf("Stats() = %+v, want one proposal", stats)
	}
	if compares := l.Compares(); compares <= 0 {
		t.Fatalf("Compares() = %d, want the proposal to inspect at least one tier", compares)
	}
}

func TestProposeRaisesTierWithHeadroom(t *testing.T) {
	l := impl.NewResolutionLadder(testLadderLimits())
	openTestCamera(t, l, "main", 1920, 1080)
	if _, err := l.SetBudget("main", 16667); err != nil {
		t.Fatalf("SetBudget: %v", err)
	}
	addTestTier(t, l, "main", 1200000)
	armTestCamera(t, l, "main")
	proposal, err := l.Propose("main", 8000)
	if err != nil {
		t.Fatalf("Propose: %v", err)
	}
	if proposal.FromPPM != 1000000 || proposal.ToPPM != 1200000 || proposal.DeltaPPM != 200000 {
		t.Fatalf("Propose = %+v, want the tier raised to 1200000", proposal)
	}
}

func TestSettleAppliesProposal(t *testing.T) {
	l := impl.NewResolutionLadder(testLadderLimits())
	openTestCamera(t, l, "main", 1920, 1080)
	if _, err := l.SetBudget("main", 16667); err != nil {
		t.Fatalf("SetBudget: %v", err)
	}
	addTestTier(t, l, "main", 750000)
	armTestCamera(t, l, "main")
	if _, err := l.Propose("main", 25000); err != nil {
		t.Fatalf("Propose: %v", err)
	}
	settled, err := l.Settle("main", 1, 4)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if settled.CameraID != "main" || settled.Ticket != 1 || settled.Frame != 4 || settled.ScalePPM != 750000 {
		t.Fatalf("Settle = %+v, want ticket 1 settled at frame 4 on 750000", settled)
	}
	if settled.Width != 1440 || settled.Height != 810 {
		t.Fatalf("Settle = %+v, want 1440x810 dimensions", settled)
	}
	stored, ok := l.CameraInfo("main")
	if !ok || stored.ScalePPM != 750000 || stored.Frame != 4 {
		t.Fatalf("CameraInfo = %+v/%v, want the settled scale and frame", stored, ok)
	}
	if _, err := l.Settle("main", 1, 5); !errors.Is(err, impl.ErrStaleProposal) {
		t.Fatalf("second Settle of ticket 1 = %v, want ErrStaleProposal", err)
	}
	if stats := l.Stats(); stats.Settles != 1 {
		t.Fatalf("Stats() = %+v, want one settle", stats)
	}
}

func TestOpenCameraEnforcesCameraCap(t *testing.T) {
	limits := testLadderLimits()
	limits.MaxCameras = 2
	l := impl.NewResolutionLadder(limits)
	openTestCamera(t, l, "a", 1920, 1080)
	openTestCamera(t, l, "b", 1280, 720)
	if _, err := l.OpenCamera("c", 800, 600); !errors.Is(err, impl.ErrCameraCap) {
		t.Fatalf("camera over the cap error = %v, want ErrCameraCap", err)
	}
	if stats := l.Stats(); stats.Cameras != 2 || stats.Opens != 2 {
		t.Fatalf("Stats() = %+v, want two cameras", stats)
	}
}

func TestAddTierEnforcesTierCap(t *testing.T) {
	limits := testLadderLimits()
	limits.MaxTiers = 2
	l := impl.NewResolutionLadder(limits)
	openTestCamera(t, l, "main", 1920, 1080)
	addTestTier(t, l, "main", 500000)
	addTestTier(t, l, "main", 750000)
	if _, err := l.AddTier("main", 900000); !errors.Is(err, impl.ErrTierCap) {
		t.Fatalf("tier over the cap error = %v, want ErrTierCap", err)
	}
	if count, ok := l.TierCount("main"); !ok || count != 2 {
		t.Fatalf("TierCount = %d/%v, want 2", count, ok)
	}
}
