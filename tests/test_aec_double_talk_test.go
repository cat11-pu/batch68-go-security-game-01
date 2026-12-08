package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch68-go-game-av-01"
)

func aecConfig() impl.AecConfig {
	return impl.AecConfig{
		Bins:             8,
		MaxDelay:         12,
		AlignConfidence:  0.6,
		DoubleTalkRatio:  0.5,
		DoubleTalkFrames: 2,
		DivergenceRatio:  3,
		MaxDivergence:    2,
		UpdateBudget:     3,
		GainFloor:        0.2,
		GainSmoothing:    0.25,
	}
}

func newAec(t *testing.T) *impl.AecDoubleTalk {
	t.Helper()
	m, err := impl.NewAecDoubleTalk(aecConfig())
	if err != nil {
		t.Fatalf("NewAecDoubleTalk failed: %v", err)
	}
	return m
}

func alignAec(t *testing.T, m *impl.AecDoubleTalk) {
	t.Helper()
	if err := m.ApplyDelay(impl.DelayEstimate{Delay: 3, Confidence: 0.9}); err != nil {
		t.Fatalf("ApplyDelay failed: %v", err)
	}
}

func equalBins(value float64) []float64 {
	bins := make([]float64, 8)
	for i := range bins {
		bins[i] = value
	}
	return bins
}

func TestApplyDelayRejectsInvalidConfig(t *testing.T) {
	m, err := impl.NewAecDoubleTalk(impl.AecConfig{Bins: 4, MaxDelay: -1, UpdateBudget: 2})
	if err == nil {
		err = m.ApplyDelay(impl.DelayEstimate{Delay: 0, Confidence: 1})
	}
	if !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("registration with an invalid configuration = %v, want ErrBadConfig", err)
	}
}

func TestEstimateDelayFindsReferenceLag(t *testing.T) {
	m := newAec(t)
	far := make([]float64, 32)
	near := make([]float64, 32)
	far[5] = 1
	near[8] = 0.9
	near[20] = 0.05
	est, err := m.EstimateDelay(far, near)
	if err != nil {
		t.Fatalf("EstimateDelay failed: %v", err)
	}
	if est.Delay != 3 {
		t.Fatalf("estimated delay = %d, want 3", est.Delay)
	}
	if est.Confidence < 0.5 {
		t.Fatalf("confidence = %v, want a clear correlation peak", est.Confidence)
	}
}

func TestApplyDelayRejectsLowConfidence(t *testing.T) {
	m := newAec(t)
	if err := m.ApplyDelay(impl.DelayEstimate{Delay: 2, Confidence: 0.1}); !errors.Is(err, impl.ErrLowConfidence) {
		t.Fatalf("low confidence registration = %v, want ErrLowConfidence", err)
	}
}

func TestApplyDelayRejectsOutOfRangeDelay(t *testing.T) {
	m := newAec(t)
	if err := m.ApplyDelay(impl.DelayEstimate{Delay: 50, Confidence: 0.9}); !errors.Is(err, impl.ErrDelayOutOfRange) {
		t.Fatalf("out of range registration = %v, want ErrDelayOutOfRange", err)
	}
}

func TestUnalignedFrameKeepsCoefficients(t *testing.T) {
	m := newAec(t)
	report, err := m.ProcessFrame(impl.FrameInput{
		FarEnergy:   4,
		NearEnergy:  1,
		ErrorEnergy: 3,
		BinEnergy:   equalBins(1),
	})
	if err != nil {
		t.Fatalf("ProcessFrame failed: %v", err)
	}
	if report.Updated != 0 || report.Skipped != 8 {
		t.Fatalf("unaligned report = %+v, want no update and eight skipped bins", report)
	}
	if len(report.Gains) != 8 {
		t.Fatalf("gain count = %d, want 8", len(report.Gains))
	}
	for i, gain := range report.Gains {
		if gain != 1 {
			t.Fatalf("gain %d = %v, want 1 while the reference is not aligned", i, gain)
		}
	}
}

func TestAlignedFrameRespectsUpdateBudget(t *testing.T) {
	m := newAec(t)
	alignAec(t, m)
	report, err := m.ProcessFrame(impl.FrameInput{
		FarEnergy:   10,
		NearEnergy:  2,
		ErrorEnergy: 1,
		BinEnergy:   equalBins(1),
	})
	if err != nil {
		t.Fatalf("ProcessFrame failed: %v", err)
	}
	if report.Updated != 3 || report.Skipped != 5 {
		t.Fatalf("report = %+v, want three updated and five skipped bins", report)
	}
	if len(report.Gains) != 8 {
		t.Fatalf("gain count = %d, want 8", len(report.Gains))
	}
	if stats := m.Stats(); stats.Frames != 1 || stats.AlignedFrames != 1 {
		t.Fatalf("stats = %+v, want one aligned frame", stats)
	}
}

func TestBudgetSelectsHighestEnergyBins(t *testing.T) {
	m := newAec(t)
	alignAec(t, m)
	report, err := m.ProcessFrame(impl.FrameInput{
		FarEnergy:   10,
		NearEnergy:  2,
		ErrorEnergy: 1,
		BinEnergy:   []float64{1, 1, 9, 1, 7, 1, 1, 8},
	})
	if err != nil {
		t.Fatalf("ProcessFrame failed: %v", err)
	}
	if report.Updated != 3 {
		t.Fatalf("updated = %d, want 3", report.Updated)
	}
	bins := m.Bins()
	if len(bins) != 8 {
		t.Fatalf("bin count = %d, want 8", len(bins))
	}
	want := []bool{false, false, true, false, true, false, false, true}
	for i, bin := range bins {
		if bin.Updated != want[i] {
			t.Fatalf("bin %d updated = %v, want %v", i, bin.Updated, want[i])
		}
	}
}

func TestDoubleTalkFreezesAfterSustainedFrames(t *testing.T) {
	m := newAec(t)
	alignAec(t, m)
	var report impl.FrameReport
	for i := 0; i < 2; i++ {
		got, err := m.ProcessFrame(impl.FrameInput{
			FarEnergy:   10,
			NearEnergy:  10,
			ErrorEnergy: 9,
			BinEnergy:   equalBins(1),
		})
		if err != nil {
			t.Fatalf("ProcessFrame %d failed: %v", i, err)
		}
		report = got
	}
	if !report.DoubleTalk || !report.Frozen {
		t.Fatalf("second frame report = %+v, want a double talk frame with a frozen filter", report)
	}
	state := m.FilterState()
	if !state.Frozen {
		t.Fatalf("filter state after double talk = %+v, want a frozen filter", state)
	}
	if stats := m.Stats(); stats.Freezes != 1 || stats.DoubleTalkFrames != 2 {
		t.Fatalf("stats = %+v, want one freeze over two double talk frames", stats)
	}
}

func TestDoubleTalkReleaseKeepsEchoEstimate(t *testing.T) {
	m := newAec(t)
	alignAec(t, m)
	for i := 0; i < 2; i++ {
		if _, err := m.ProcessFrame(impl.FrameInput{FarEnergy: 10, NearEnergy: 10, ErrorEnergy: 9, BinEnergy: equalBins(1)}); err != nil {
			t.Fatalf("double talk frame %d failed: %v", i, err)
		}
	}
	frozen := m.FilterState().CoefficientEnergy
	var report impl.FrameReport
	for i := 0; i < 2; i++ {
		got, err := m.ProcessFrame(impl.FrameInput{FarEnergy: 10, NearEnergy: 1, ErrorEnergy: 1, BinEnergy: equalBins(1)})
		if err != nil {
			t.Fatalf("release frame %d failed: %v", i, err)
		}
		report = got
	}
	if report.DoubleTalk || report.Frozen {
		t.Fatalf("release report = %+v, want the freeze removed", report)
	}
	if got := m.FilterState().CoefficientEnergy; got != frozen {
		t.Fatalf("coefficient energy after release = %v, want the frozen estimate %v", got, frozen)
	}
}

func TestImportWeightsRejectsWrongCount(t *testing.T) {
	m := newAec(t)
	if err := m.ImportWeights(make([]float64, 9)); !errors.Is(err, impl.ErrWeightCount) {
		t.Fatalf("import with nine weights = %v, want ErrWeightCount", err)
	}
}

func TestDivergenceRollsBackCoefficientEnergy(t *testing.T) {
	m := newAec(t)
	alignAec(t, m)
	if _, err := m.ProcessFrame(impl.FrameInput{FarEnergy: 10, NearEnergy: 2, ErrorEnergy: 1, BinEnergy: equalBins(1)}); err != nil {
		t.Fatalf("stable frame failed: %v", err)
	}
	stable := m.StableEnergy()
	weights := make([]float64, 8)
	for i := range weights {
		weights[i] = 100
	}
	if err := m.ImportWeights(weights); err != nil {
		t.Fatalf("ImportWeights failed: %v", err)
	}
	report, err := m.ProcessFrame(impl.FrameInput{FarEnergy: 10, NearEnergy: 1, ErrorEnergy: 9, BinEnergy: equalBins(1)})
	if err != nil {
		t.Fatalf("divergence frame failed: %v", err)
	}
	if !report.Diverged || !report.RolledBack {
		t.Fatalf("report = %+v, want a diverged frame rolled back to the stable snapshot", report)
	}
	if got := m.FilterState().CoefficientEnergy; got != stable {
		t.Fatalf("coefficient energy after rollback = %v, want %v", got, stable)
	}
	if stats := m.Stats(); stats.Rollbacks != 1 {
		t.Fatalf("rollbacks = %d, want 1", stats.Rollbacks)
	}
}

func TestRepeatedDivergenceBypassesAdaptive(t *testing.T) {
	m := newAec(t)
	alignAec(t, m)
	if _, err := m.ProcessFrame(impl.FrameInput{FarEnergy: 10, NearEnergy: 2, ErrorEnergy: 1, BinEnergy: equalBins(1)}); err != nil {
		t.Fatalf("stable frame failed: %v", err)
	}
	weights := make([]float64, 8)
	for i := range weights {
		weights[i] = 100
	}
	for i := 0; i < 4; i++ {
		if err := m.ImportWeights(weights); err != nil {
			t.Fatalf("ImportWeights %d failed: %v", i, err)
		}
		if _, err := m.ProcessFrame(impl.FrameInput{FarEnergy: 10, NearEnergy: 1, ErrorEnergy: 9, BinEnergy: equalBins(1)}); err != nil {
			t.Fatalf("divergence frame %d failed: %v", i, err)
		}
	}
	state := m.FilterState()
	if !state.Bypassed {
		t.Fatalf("filter state = %+v, want the adaptive path bypassed", state)
	}
	if stats := m.Stats(); stats.Bypasses != 1 {
		t.Fatalf("bypasses = %d, want 1", stats.Bypasses)
	}
}

func TestBypassStopsBinUpdates(t *testing.T) {
	m := newAec(t)
	alignAec(t, m)
	if err := m.Bypass(); err != nil {
		t.Fatalf("Bypass failed: %v", err)
	}
	report, err := m.ProcessFrame(impl.FrameInput{FarEnergy: 10, NearEnergy: 2, ErrorEnergy: 1, BinEnergy: equalBins(1)})
	if err != nil {
		t.Fatalf("ProcessFrame failed: %v", err)
	}
	if !report.Bypassed || report.Updated != 0 {
		t.Fatalf("report = %+v, want the bypassed path without bin updates", report)
	}
	if stats := m.Stats(); stats.Bypasses != 1 || stats.UpdatedBins != 0 {
		t.Fatalf("stats = %+v, want one bypass and no updates", stats)
	}
}

func TestSnapshotRestoreKeepsProcessing(t *testing.T) {
	m := newAec(t)
	alignAec(t, m)
	for i := 0; i < 2; i++ {
		if _, err := m.ProcessFrame(impl.FrameInput{FarEnergy: 10, NearEnergy: 2, ErrorEnergy: 1, BinEnergy: equalBins(1)}); err != nil {
			t.Fatalf("frame %d failed: %v", i, err)
		}
	}
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored, err := impl.NewAecDoubleTalk(aecConfig())
	if err != nil {
		t.Fatalf("NewAecDoubleTalk failed: %v", err)
	}
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got, want := restored.Stats(), m.Stats(); got != want {
		t.Fatalf("restored stats = %+v, want %+v", got, want)
	}
	if got, want := restored.FilterState(), m.FilterState(); got != want {
		t.Fatalf("restored filter state = %+v, want %+v", got, want)
	}
	in := impl.FrameInput{FarEnergy: 10, NearEnergy: 2, ErrorEnergy: 1, BinEnergy: equalBins(1)}
	want, err := m.ProcessFrame(in)
	if err != nil {
		t.Fatalf("ProcessFrame after snapshot failed: %v", err)
	}
	got, err := restored.ProcessFrame(in)
	if err != nil {
		t.Fatalf("restored ProcessFrame failed: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("restored frame = %+v, want %+v", got, want)
	}
}

func TestFrameProcessingIsDeterministic(t *testing.T) {
	first := newAec(t)
	second := newAec(t)
	alignAec(t, first)
	alignAec(t, second)
	inputs := []impl.FrameInput{
		{FarEnergy: 10, NearEnergy: 2, ErrorEnergy: 1, BinEnergy: []float64{3, 1, 2, 1, 4, 1, 1, 2}},
		{FarEnergy: 8, NearEnergy: 8, ErrorEnergy: 7, BinEnergy: equalBins(2)},
		{FarEnergy: 9, NearEnergy: 1, ErrorEnergy: 2, BinEnergy: []float64{1, 5, 1, 1, 1, 6, 1, 1}},
	}
	for i, in := range inputs {
		left, leftErr := first.ProcessFrame(in)
		right, rightErr := second.ProcessFrame(in)
		if leftErr != nil || rightErr != nil {
			t.Fatalf("frame %d errors: %v / %v", i, leftErr, rightErr)
		}
		if !reflect.DeepEqual(left, right) {
			t.Fatalf("frame %d diverged: %+v vs %+v", i, left, right)
		}
	}
	if got, want := second.Stats(), first.Stats(); got != want {
		t.Fatalf("stats diverged: %+v vs %+v", got, want)
	}
}
