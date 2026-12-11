package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch69-go-game-exposure-histogram-adapt"
)

func testRampLimits() impl.RampLimits {
	return impl.RampLimits{
		MaxShots:          6,
		MaxBand:           64,
		MinTrimx100:       -4000,
		MaxTrimx100:       4000,
		HoldSteps:         4,
		MaxComparePerRamp: 6,
	}
}

func openTestShot(t *testing.T, l *impl.ExposureRampLedger, id string, percentile int) impl.ShotView {
	t.Helper()
	view, err := l.OpenShot(id, percentile)
	if err != nil {
		t.Fatalf("OpenShot(%q,%d): %v", id, percentile, err)
	}
	return view
}

func feedTestBand(t *testing.T, l *impl.ExposureRampLedger, id string, frame uint64, band, weight int) impl.MeterReading {
	t.Helper()
	reading, err := l.FeedMeter(id, frame, band, weight)
	if err != nil {
		t.Fatalf("FeedMeter(%q,%d,%d,%d): %v", id, frame, band, weight, err)
	}
	return reading
}

func TestApplyLimitsAdoptsRampBudget(t *testing.T) {
	l := impl.NewExposureRampLedger(testRampLimits())
	want := impl.RampLimits{
		MaxShots:          9,
		MaxBand:           128,
		MinTrimx100:       -3200,
		MaxTrimx100:       3200,
		HoldSteps:         6,
		MaxComparePerRamp: 12,
	}
	if err := l.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := l.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	if stats := l.Stats(); stats.Shots != 0 || stats.Feeds != 0 || stats.Steps != 0 {
		t.Fatalf("Stats() = %+v, want an empty ledger", stats)
	}
	if _, ok := l.MeterFrame("ghost"); ok {
		t.Fatal("MeterFrame reports an unknown shot")
	}
	if pending := l.PendingRamps(); pending != 0 {
		t.Fatalf("PendingRamps() = %d, want 0", pending)
	}
}

func TestApplyLimitsRejectsInvalidBudget(t *testing.T) {
	l := impl.NewExposureRampLedger(testRampLimits())
	bad := []impl.RampLimits{
		{MaxShots: 0, MaxBand: 64, MinTrimx100: -1, MaxTrimx100: 1, HoldSteps: 1, MaxComparePerRamp: 1},
		{MaxShots: 1, MaxBand: 0, MinTrimx100: -1, MaxTrimx100: 1, HoldSteps: 1, MaxComparePerRamp: 1},
		{MaxShots: 1, MaxBand: 64, MinTrimx100: 5, MaxTrimx100: 5, HoldSteps: 1, MaxComparePerRamp: 1},
		{MaxShots: 1, MaxBand: 64, MinTrimx100: -1, MaxTrimx100: 1, HoldSteps: 0, MaxComparePerRamp: 1},
		{MaxShots: 1, MaxBand: 64, MinTrimx100: -1, MaxTrimx100: 1, HoldSteps: 1, MaxComparePerRamp: 0},
	}
	for i, limits := range bad {
		if err := l.ApplyLimits(limits); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("ApplyLimits(%d) = %v, want ErrInvalidArgument", i, err)
		}
	}
	if got := l.Limits(); got != testRampLimits() {
		t.Fatalf("Limits() = %+v, want the original bounds %+v", got, testRampLimits())
	}
}

func TestOpenShotReportsMeteringStage(t *testing.T) {
	l := impl.NewExposureRampLedger(testRampLimits())
	view := openTestShot(t, l, "main", 90)
	if view.ShotID != "main" || view.Generation != 1 || view.Percentile != 90 || view.Stage != impl.StageMetering {
		t.Fatalf("OpenShot = %+v, want a generation-one metering shot at percentile 90", view)
	}
	if view.Bands != 0 || view.MeterFrame != 0 || view.CurrentTrimx100 != 0 || view.TargetTrimx100 != 0 {
		t.Fatalf("OpenShot = %+v, want a shot without meter or trim", view)
	}
	if view.CommittedTrimx100 != 0 || view.RatePPM != impl.NeutralRatePPM || view.HoldSteps != 4 || view.RampSteps != 0 {
		t.Fatalf("OpenShot = %+v, want the neutral rate and the default hold window", view)
	}
	stored, ok := l.ShotInfo("main")
	if !ok || stored != view {
		t.Fatalf("ShotInfo = %+v/%v, want the opened shot", stored, ok)
	}
	if list := l.ListShots(); len(list) != 1 || list[0].ShotID != "main" {
		t.Fatalf("ListShots() = %+v, want one shot", list)
	}
	if stats := l.Stats(); stats.Shots != 1 || stats.Opens != 1 {
		t.Fatalf("Stats() = %+v, want one opened shot", stats)
	}
}

func TestFeedMeterRecordsSparseBands(t *testing.T) {
	l := impl.NewExposureRampLedger(testRampLimits())
	openTestShot(t, l, "main", 90)
	first := feedTestBand(t, l, "main", 7, 12, 3)
	if first.ShotID != "main" || first.Frame != 7 || first.Band != 12 || first.Weight != 3 {
		t.Fatalf("FeedMeter = %+v, want band 12 of frame 7 with weight 3", first)
	}
	if first.Bands != 1 || first.Total != 3 || first.Stage != impl.StageMetering {
		t.Fatalf("FeedMeter = %+v, want one band and a metering shot", first)
	}
	second := feedTestBand(t, l, "main", 7, 40, 5)
	if second.Bands != 2 || second.Total != 8 {
		t.Fatalf("FeedMeter = %+v, want two bands and total weight 8", second)
	}
	view, ok := l.ShotInfo("main")
	if !ok || view.MeterFrame != 7 || view.Bands != 2 {
		t.Fatalf("ShotInfo = %+v/%v, want frame 7 with two bands", view, ok)
	}
	next := feedTestBand(t, l, "main", 9, 1, 2)
	if next.Bands != 1 || next.Total != 2 {
		t.Fatalf("FeedMeter on a newer frame = %+v, want a fresh band ledger", next)
	}
	if stats := l.Stats(); stats.Feeds != 3 {
		t.Fatalf("Stats() = %+v, want three feeds", stats)
	}
}

func TestArmAndAdvanceRamp(t *testing.T) {
	l := impl.NewExposureRampLedger(testRampLimits())
	openTestShot(t, l, "main", 90)
	feedTestBand(t, l, "main", 5, 10, 4)
	rated, err := l.SetRampRate("main", 250000)
	if err != nil {
		t.Fatalf("SetRampRate: %v", err)
	}
	if rated.RatePPM != 250000 {
		t.Fatalf("SetRampRate = %+v, want rate 250000", rated)
	}
	armed, err := l.ArmTrim("main", 200)
	if err != nil {
		t.Fatalf("ArmTrim: %v", err)
	}
	if armed.TargetTrimx100 != 200 || armed.CurrentTrimx100 != 0 || armed.Stage != impl.StageArmed {
		t.Fatalf("ArmTrim = %+v, want target 200 and an armed shot", armed)
	}
	step, err := l.AdvanceRamp("main", 1)
	if err != nil {
		t.Fatalf("AdvanceRamp: %v", err)
	}
	if step.Step != 1 || step.TargetTrimx100 != 200 || step.Stage != impl.StageRamping {
		t.Fatalf("AdvanceRamp = %+v, want step one towards 200 while ramping", step)
	}
	if step.CurrentTrimx100 <= 0 || step.CurrentTrimx100 > 200 || step.Delta == 0 {
		t.Fatalf("AdvanceRamp = %+v, want a partial non-zero move towards the target", step)
	}
	if step.Compared < 1 || step.Compared > testRampLimits().MaxComparePerRamp {
		t.Fatalf("AdvanceRamp compared %d records, want 1..%d", step.Compared, testRampLimits().MaxComparePerRamp)
	}
	view, ok := l.ShotInfo("main")
	if !ok || view.CurrentTrimx100 != step.CurrentTrimx100 || view.RampSteps != 1 {
		t.Fatalf("ShotInfo = %+v/%v, want the stepped trim", view, ok)
	}
	if stats := l.Stats(); stats.Arms != 1 || stats.Steps != 1 {
		t.Fatalf("Stats() = %+v, want one arm and one step", stats)
	}
	if pending := l.PendingRamps(); pending != 1 {
		t.Fatalf("PendingRamps() = %d, want 1", pending)
	}
}

func TestCommitAndAbortReconcileTrim(t *testing.T) {
	l := impl.NewExposureRampLedger(testRampLimits())
	openTestShot(t, l, "main", 90)
	feedTestBand(t, l, "main", 5, 10, 4)
	if _, err := l.ArmTrim("main", 300); err != nil {
		t.Fatalf("ArmTrim: %v", err)
	}
	if _, err := l.AdvanceRamp("main", 2); err != nil {
		t.Fatalf("AdvanceRamp: %v", err)
	}
	committed, err := l.CommitTrim("main")
	if err != nil {
		t.Fatalf("CommitTrim: %v", err)
	}
	if committed.Stage != impl.StageSettled || committed.CommittedTrimx100 != committed.CurrentTrimx100 {
		t.Fatalf("CommitTrim = %+v, want a settled shot whose committed trim equals the current trim", committed)
	}
	if committed.CommittedTrimx100 == 0 || committed.TargetTrimx100 != 300 {
		t.Fatalf("CommitTrim = %+v, want a non-zero commit and the armed target", committed)
	}
	if _, err := l.AdvanceRamp("main", 1); !errors.Is(err, impl.ErrPhase) {
		t.Fatalf("AdvanceRamp after commit = %v, want ErrPhase", err)
	}
	aborted, err := l.AbortTrim("main")
	if err != nil {
		t.Fatalf("AbortTrim: %v", err)
	}
	if aborted.Stage != impl.StageMetering || aborted.CurrentTrimx100 != committed.CommittedTrimx100 {
		t.Fatalf("AbortTrim = %+v, want metering at the committed trim", aborted)
	}
	if aborted.TargetTrimx100 != committed.CommittedTrimx100 || aborted.RampSteps != 0 {
		t.Fatalf("AbortTrim = %+v, want the ramp window closed", aborted)
	}
	if stats := l.Stats(); stats.Commits != 1 || stats.Aborts != 1 {
		t.Fatalf("Stats() = %+v, want one commit and one abort", stats)
	}
}

func TestOpenShotRejectsBadIdentity(t *testing.T) {
	l := impl.NewExposureRampLedger(testRampLimits())
	if _, err := l.OpenShot("", 90); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty shot id = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.OpenShot("main", 0); !errors.Is(err, impl.ErrPercentile) {
		t.Fatalf("zero percentile = %v, want ErrPercentile", err)
	}
	if _, err := l.OpenShot("main", 65); !errors.Is(err, impl.ErrPercentile) {
		t.Fatalf("percentile over the meter band = %v, want ErrPercentile", err)
	}
	openTestShot(t, l, "main", 90)
	if _, err := l.OpenShot("main", 30); !errors.Is(err, impl.ErrShotExists) {
		t.Fatalf("duplicate shot = %v, want ErrShotExists", err)
	}
	if view, ok := l.ShotInfo("main"); !ok || view.Percentile != 90 {
		t.Fatalf("ShotInfo = %+v/%v, want the original shot", view, ok)
	}
	if stats := l.Stats(); stats.Shots != 1 || stats.Opens != 1 || stats.Rejected != 4 {
		t.Fatalf("Stats() = %+v, want one shot and four rejections", stats)
	}
}

func TestFeedMeterRejectsRepeatedBandAndStaleFrame(t *testing.T) {
	l := impl.NewExposureRampLedger(testRampLimits())
	openTestShot(t, l, "main", 90)
	feedTestBand(t, l, "main", 10, 5, 1)
	if _, err := l.FeedMeter("main", 10, 5, 2); !errors.Is(err, impl.ErrBandRepeated) {
		t.Fatalf("repeated band = %v, want ErrBandRepeated", err)
	}
	feedTestBand(t, l, "main", 10, 6, 2)
	if _, err := l.FeedMeter("main", 9, 7, 1); !errors.Is(err, impl.ErrStaleMeter) {
		t.Fatalf("older meter frame = %v, want ErrStaleMeter", err)
	}
	if _, err := l.FeedMeter("main", 10, 99, 1); !errors.Is(err, impl.ErrBandRange) {
		t.Fatalf("band over the meter band = %v, want ErrBandRange", err)
	}
	if _, err := l.FeedMeter("main", 10, -1, 1); !errors.Is(err, impl.ErrBandRange) {
		t.Fatalf("negative band = %v, want ErrBandRange", err)
	}
	if _, err := l.FeedMeter("main", 10, 8, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero weight = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.FeedMeter("ghost", 10, 5, 1); !errors.Is(err, impl.ErrShotMissing) {
		t.Fatalf("feed for an unknown shot = %v, want ErrShotMissing", err)
	}
	view, ok := l.ShotInfo("main")
	if !ok || view.MeterFrame != 10 || view.Bands != 2 {
		t.Fatalf("ShotInfo = %+v/%v, want the accepted bands of frame 10", view, ok)
	}
	if stats := l.Stats(); stats.Feeds != 2 || stats.Rejected != 5 {
		t.Fatalf("Stats() = %+v, want two feeds and five rejections", stats)
	}
}

func TestArmRejectsTrimOutsideRange(t *testing.T) {
	limits := testRampLimits()
	limits.MinTrimx100 = -1000
	limits.MaxTrimx100 = 1000
	l := impl.NewExposureRampLedger(limits)
	openTestShot(t, l, "main", 90)
	if _, err := l.ArmTrim("main", 1001); !errors.Is(err, impl.ErrTrimRange) {
		t.Fatalf("target over the trim range = %v, want ErrTrimRange", err)
	}
	if _, err := l.ArmTrim("main", -1001); !errors.Is(err, impl.ErrTrimRange) {
		t.Fatalf("target under the trim range = %v, want ErrTrimRange", err)
	}
	if target, ok := l.TrimTarget("main"); !ok || target != 0 {
		t.Fatalf("TrimTarget = %d/%v, want the original zero target", target, ok)
	}
	if view, ok := l.ShotInfo("main"); !ok || view.Stage != impl.StageMetering {
		t.Fatalf("ShotInfo = %+v/%v, want the shot still metering", view, ok)
	}
	armed, err := l.ArmTrim("main", 1000)
	if err != nil {
		t.Fatalf("target at the range edge: %v", err)
	}
	if armed.TargetTrimx100 != 1000 || armed.Stage != impl.StageArmed {
		t.Fatalf("ArmTrim at the edge = %+v, want target 1000 and armed", armed)
	}
	if _, err := l.ArmTrim("ghost", 10); !errors.Is(err, impl.ErrShotMissing) {
		t.Fatalf("arm for an unknown shot = %v, want ErrShotMissing", err)
	}
}

func TestAdvanceRejectsHoldOverrunAndPhase(t *testing.T) {
	l := impl.NewExposureRampLedger(testRampLimits())
	openTestShot(t, l, "main", 90)
	feedTestBand(t, l, "main", 3, 10, 2)
	if _, err := l.AdvanceRamp("main", 1); !errors.Is(err, impl.ErrPhase) {
		t.Fatalf("ramp before arming = %v, want ErrPhase", err)
	}
	held, err := l.SetHoldSteps("main", 1)
	if err != nil {
		t.Fatalf("SetHoldSteps: %v", err)
	}
	if held.HoldSteps != 1 {
		t.Fatalf("SetHoldSteps = %+v, want a one-step hold window", held)
	}
	if _, err := l.ArmTrim("main", 200); err != nil {
		t.Fatalf("ArmTrim: %v", err)
	}
	if _, err := l.AdvanceRamp("main", 1); err != nil {
		t.Fatalf("first ramp step: %v", err)
	}
	if _, err := l.AdvanceRamp("main", 1); !errors.Is(err, impl.ErrHoldExpired) {
		t.Fatalf("ramp past the hold window = %v, want ErrHoldExpired", err)
	}
	if _, err := l.AdvanceRamp("main", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero-step ramp = %v, want ErrInvalidArgument", err)
	}
	swept, err := l.SweepHolds()
	if err != nil {
		t.Fatalf("SweepHolds: %v", err)
	}
	if swept != 1 {
		t.Fatalf("SweepHolds = %d, want 1", swept)
	}
	view, ok := l.ShotInfo("main")
	if !ok || view.Stage != impl.StageMetering || view.CurrentTrimx100 != 0 || view.RampSteps != 0 {
		t.Fatalf("ShotInfo after the sweep = %+v/%v, want the ramp aborted and the shot metering", view, ok)
	}
	if stats := l.Stats(); stats.Sweeps != 1 {
		t.Fatalf("Stats() = %+v, want one sweep", stats)
	}
	if _, err := l.ArmTrim("main", 150); err != nil {
		t.Fatalf("ArmTrim after the sweep: %v", err)
	}
	if _, err := l.SetHoldSteps("main", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero hold window = %v, want ErrInvalidArgument", err)
	}
}

func TestOpenShotEnforcesShotCap(t *testing.T) {
	limits := testRampLimits()
	limits.MaxShots = 2
	l := impl.NewExposureRampLedger(limits)
	openTestShot(t, l, "a", 90)
	openTestShot(t, l, "b", 60)
	if _, err := l.OpenShot("c", 30); !errors.Is(err, impl.ErrShotCap) {
		t.Fatalf("shot over the cap = %v, want ErrShotCap", err)
	}
	if stats := l.Stats(); stats.Shots != 2 || stats.Opens != 2 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want two shots and one rejection", stats)
	}
	if err := l.CloseShot("a"); err != nil {
		t.Fatalf("CloseShot: %v", err)
	}
	if _, ok := l.ShotInfo("a"); ok {
		t.Fatal("ShotInfo reports the closed shot")
	}
	if err := l.CloseShot("a"); !errors.Is(err, impl.ErrShotMissing) {
		t.Fatalf("second CloseShot = %v, want ErrShotMissing", err)
	}
	openTestShot(t, l, "c", 30)
	if list := l.ListShots(); len(list) != 2 {
		t.Fatalf("ListShots() = %+v, want two shots", list)
	}
	if stats := l.Stats(); stats.Closes != 1 || stats.Shots != 2 {
		t.Fatalf("Stats() = %+v, want one close and two live shots", stats)
	}
}

func TestAdvanceEnforcesCompareBudget(t *testing.T) {
	limits := testRampLimits()
	limits.MaxComparePerRamp = 3
	l := impl.NewExposureRampLedger(limits)
	ids := []string{"a", "b", "c", "d"}
	for _, id := range ids {
		openTestShot(t, l, id, 90)
	}
	feedTestBand(t, l, "b", 4, 10, 2)
	if _, err := l.ArmTrim("b", 240); err != nil {
		t.Fatalf("ArmTrim: %v", err)
	}
	var total int
	for i := 0; i < 2; i++ {
		step, err := l.AdvanceRamp("b", 1)
		if err != nil {
			t.Fatalf("AdvanceRamp %d: %v", i, err)
		}
		if step.Compared < 1 || step.Compared > limits.MaxComparePerRamp {
			t.Fatalf("AdvanceRamp compared %d records, want 1..%d", step.Compared, limits.MaxComparePerRamp)
		}
		total += step.Compared
	}
	if stats := l.Stats(); stats.Compares < int64(total) {
		t.Fatalf("Stats() = %+v, want at least %d compared records", stats, total)
	}
	if view, ok := l.ShotInfo("b"); !ok || view.RampSteps != 2 {
		t.Fatalf("ShotInfo = %+v/%v, want two ramp steps", view, ok)
	}
}

func TestFreezeThawRestoresRampLedger(t *testing.T) {
	l := impl.NewExposureRampLedger(testRampLimits())
	openTestShot(t, l, "main", 90)
	openTestShot(t, l, "hud", 60)
	feedTestBand(t, l, "main", 12, 20, 3)
	feedTestBand(t, l, "main", 12, 21, 2)
	if _, err := l.SetRampRate("main", 200000); err != nil {
		t.Fatalf("SetRampRate: %v", err)
	}
	if _, err := l.SetHoldSteps("main", 6); err != nil {
		t.Fatalf("SetHoldSteps: %v", err)
	}
	if _, err := l.ArmTrim("main", 250); err != nil {
		t.Fatalf("ArmTrim: %v", err)
	}
	if _, err := l.AdvanceRamp("main", 1); err != nil {
		t.Fatalf("AdvanceRamp: %v", err)
	}
	if _, err := l.CommitTrim("main"); err != nil {
		t.Fatalf("CommitTrim: %v", err)
	}
	before, ok := l.ShotInfo("main")
	if !ok {
		t.Fatal("ShotInfo before the freeze reports no main shot")
	}
	data, err := l.FreezeLedger()
	if err != nil {
		t.Fatalf("FreezeLedger: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("FreezeLedger returned an empty payload")
	}

	restored := impl.NewExposureRampLedger(testRampLimits())
	openTestShot(t, restored, "ghost", 30)
	if err := restored.ThawLedger(data); err != nil {
		t.Fatalf("ThawLedger: %v", err)
	}
	if _, ok := restored.ShotInfo("ghost"); ok {
		t.Fatal("ThawLedger kept a shot that was not frozen")
	}
	main, ok := restored.ShotInfo("main")
	if !ok {
		t.Fatal("ThawLedger lost the main shot")
	}
	if main.Percentile != 90 || main.MeterFrame != 12 || main.Bands != 2 || main.Generation != 1 {
		t.Fatalf("ShotInfo after thaw = %+v, want the metered generation-one shot", main)
	}
	if main.Stage != impl.StageSettled || main.TargetTrimx100 != 250 || main.RatePPM != 200000 || main.HoldSteps != 6 {
		t.Fatalf("ShotInfo after thaw = %+v, want the settled ramp window", main)
	}
	if main.CurrentTrimx100 != before.CurrentTrimx100 || main.CommittedTrimx100 != before.CommittedTrimx100 {
		t.Fatalf("ShotInfo after thaw = %+v, want trim %d and commit %d", main, before.CurrentTrimx100, before.CommittedTrimx100)
	}
	if _, ok := restored.ShotInfo("hud"); !ok {
		t.Fatal("ThawLedger lost the hud shot")
	}
	if _, err := restored.ArmTrim("hud", 120); err != nil {
		t.Fatalf("ArmTrim after thaw: %v", err)
	}
	if _, err := restored.AdvanceRamp("hud", 1); err != nil {
		t.Fatalf("AdvanceRamp after thaw: %v", err)
	}
	if stats := restored.Stats(); stats.Shots != 2 || stats.Commits != 1 {
		t.Fatalf("Stats() after thaw = %+v, want two shots and the committed ramp", stats)
	}

	bad := [][]byte{nil, {}, []byte("not-an-exposure-ledger"), data[:len(data)/2]}
	for i, payload := range bad {
		if err := restored.ThawLedger(payload); !errors.Is(err, impl.ErrBadLedger) {
			t.Fatalf("ThawLedger(payload %d) = %v, want ErrBadLedger", i, err)
		}
		if view, ok := restored.ShotInfo("main"); !ok || view.MeterFrame != 12 {
			t.Fatalf("ShotInfo after rejected payload %d = %+v/%v, want the untouched shot", i, view, ok)
		}
	}
}

func TestConcurrentShotsKeepSeparateRamps(t *testing.T) {
	limits := testRampLimits()
	limits.MaxShots = 8
	l := impl.NewExposureRampLedger(limits)
	ids := []string{"shot-a", "shot-b", "shot-c", "shot-d"}
	for _, id := range ids {
		openTestShot(t, l, id, 90)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(ids))
	for i, id := range ids {
		wg.Add(1)
		go func(index int, shot string) {
			defer wg.Done()
			if _, err := l.FeedMeter(shot, uint64(index+1)*3, 10, 5); err != nil {
				errs[index] = err
				return
			}
			if _, err := l.SetRampRate(shot, 150000+index*10000); err != nil {
				errs[index] = err
				return
			}
			if _, err := l.ArmTrim(shot, 100+index*50); err != nil {
				errs[index] = err
				return
			}
			_, errs[index] = l.AdvanceRamp(shot, 2)
		}(i, id)
	}
	wg.Wait()
	for i, id := range ids {
		if errs[i] != nil {
			t.Fatalf("shot %q failed: %v", id, errs[i])
		}
		if target, ok := l.TrimTarget(id); !ok || target != 100+i*50 {
			t.Fatalf("TrimTarget(%q) = %d/%v, want %d", id, target, ok, 100+i*50)
		}
		if current, ok := l.CurrentTrim(id); !ok || current == 0 {
			t.Fatalf("CurrentTrim(%q) = %d/%v, want a non-zero trim", id, current, ok)
		}
		if frame, ok := l.MeterFrame(id); !ok || frame != uint64(i+1)*3 {
			t.Fatalf("MeterFrame(%q) = %d/%v, want %d", id, frame, ok, (i+1)*3)
		}
	}
	if stats := l.Stats(); stats.Shots != 4 || stats.Steps != 8 || stats.Feeds != 4 {
		t.Fatalf("Stats() = %+v, want four shots, four feeds and eight steps", stats)
	}
	if pending := l.PendingRamps(); pending != 4 {
		t.Fatalf("PendingRamps() = %d, want 4", pending)
	}
}

func TestWideRampMeetsFrameBudget(t *testing.T) {
	const compareBudget = 6
	for _, total := range []int{50000, 100000} {
		limits := impl.RampLimits{
			MaxShots:          total,
			MaxBand:           64,
			MinTrimx100:       -4000,
			MaxTrimx100:       4000,
			HoldSteps:         1000000,
			MaxComparePerRamp: compareBudget,
		}
		l := impl.NewExposureRampLedger(limits)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			openTestShot(t, l, fmt.Sprintf("shot-%06d", i), 90)
		}
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 56<<20 {
			t.Fatalf("%d shots use %d bytes, want at most 56 MiB", total, used)
		}

		feedTestBand(t, l, "shot-000000", 1, 8, 2)
		if _, err := l.ArmTrim("shot-000000", 400); err != nil {
			t.Fatalf("ArmTrim at %d shots: %v", total, err)
		}
		for i := 0; i < 100; i++ {
			if _, err := l.AdvanceRamp("shot-000000", 1); err != nil {
				t.Fatalf("warm-up ramp: %v", err)
			}
		}
		const probes = 2000
		latencies := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			start := time.Now()
			step, err := l.AdvanceRamp("shot-000000", 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("AdvanceRamp at %d shots: %v", total, err)
			}
			if step.Compared <= 0 || step.Compared > compareBudget {
				t.Fatalf("AdvanceRamp compared %d records, want 1..%d", step.Compared, compareBudget)
			}
			latencies = append(latencies, elapsed)
		}
		sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
		p99 := latencies[len(latencies)*99/100-1]
		if p99 > 420*time.Microsecond {
			t.Fatalf("%d shots p99 ramp step = %v, want at most 420us", total, p99)
		}
		if stats := l.Stats(); stats.Shots != total {
			t.Fatalf("Stats() = %+v, want %d live shots", stats, total)
		}
	}
}
