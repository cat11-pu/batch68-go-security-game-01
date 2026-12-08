package task

import (
	"errors"
	"math"
	"reflect"
	"testing"

	impl "gsb/batch68-go-game-av-03"
)

func upmixConfig() impl.UpmixConfig {
	return impl.UpmixConfig{
		SampleRate:      48000,
		CenterThreshold: 0.5,
		DecorrStrength:  0.6,
		LfeGainLimit:    0.3,
		LfeLowPassHz:    120,
		PeakCeiling:     0.9,
		MaxChannels:     6,
		MaxTaps:         32,
		FadeFrames:      4,
	}
}

func newUpmix(t *testing.T) *impl.UpmixCenterDecorr {
	t.Helper()
	m, err := impl.NewUpmixCenterDecorr(upmixConfig())
	if err != nil {
		t.Fatalf("NewUpmixCenterDecorr failed: %v", err)
	}
	return m
}

func register51(t *testing.T, m *impl.UpmixCenterDecorr) {
	t.Helper()
	if _, err := m.SetLayout("5.1", 6); err != nil {
		t.Fatalf("SetLayout failed: %v", err)
	}
}

func stereoPair(n int, leftValue, rightValue float64) ([]float64, []float64) {
	left := make([]float64, n)
	right := make([]float64, n)
	for i := 0; i < n; i++ {
		left[i] = leftValue
		right[i] = rightValue
	}
	return left, right
}

func TestSetLayoutRejectsTooManyChannels(t *testing.T) {
	m := newUpmix(t)
	if _, err := m.SetLayout("7.1", 8); !errors.Is(err, impl.ErrChannelLimit) {
		t.Fatalf("over wide layout = %v, want ErrChannelLimit", err)
	}
	if info := m.Layout(); info.Channels != 0 {
		t.Fatalf("layout = %+v, want no layout after the rejected registration", info)
	}
}

func TestSetLayoutBumpsVersionAndFade(t *testing.T) {
	m := newUpmix(t)
	first, err := m.SetLayout("5.1", 6)
	if err != nil {
		t.Fatalf("first SetLayout failed: %v", err)
	}
	second, err := m.SetLayout("5.1", 6)
	if err != nil {
		t.Fatalf("second SetLayout failed: %v", err)
	}
	if second.Version != first.Version+1 {
		t.Fatalf("version = %d, want %d", second.Version, first.Version+1)
	}
	if got := m.FadeRemaining(); got != 4 {
		t.Fatalf("fade remaining = %d, want 4", got)
	}
	if got := m.Layout(); got.Name != "5.1" || got.Channels != 6 {
		t.Fatalf("layout = %+v, want 5.1 with six channels", got)
	}
}

func TestAnalyzeCorrelatedFrameExtractsCenter(t *testing.T) {
	m := newUpmix(t)
	register51(t, m)
	left, right := stereoPair(16, 0.4, 0.4)
	state, err := m.AnalyzeFrame(left, right)
	if err != nil {
		t.Fatalf("AnalyzeFrame failed: %v", err)
	}
	if !state.Extract {
		t.Fatalf("state = %+v, want a centre extraction for identical channels", state)
	}
	if state.Correlation < 0.9 {
		t.Fatalf("correlation = %v, want close to one", state.Correlation)
	}
	if state.CenterGain <= 0 {
		t.Fatalf("centre gain = %v, want a positive gain", state.CenterGain)
	}
}

func TestAnalyzeSplitFrameKeepsCenterOff(t *testing.T) {
	m := newUpmix(t)
	register51(t, m)
	left := make([]float64, 16)
	right := make([]float64, 16)
	for i := range left {
		left[i] = 0.5
		right[i] = -0.2
		if i%2 == 0 {
			right[i] = 0.2
		}
	}
	state, err := m.AnalyzeFrame(left, right)
	if err != nil {
		t.Fatalf("AnalyzeFrame failed: %v", err)
	}
	if state.Extract {
		t.Fatalf("state = %+v, want no centre extraction for weakly related channels", state)
	}
	if state.CenterGain != 0 {
		t.Fatalf("centre gain = %v, want zero when the correlation is below the threshold", state.CenterGain)
	}
}

func TestProcessFrameChannelCount(t *testing.T) {
	m := newUpmix(t)
	register51(t, m)
	left, right := stereoPair(16, 0.3, 0.1)
	frame, err := m.ProcessFrame(left, right)
	if err != nil {
		t.Fatalf("ProcessFrame failed: %v", err)
	}
	if len(frame.Channels) != 6 {
		t.Fatalf("channel count = %d, want 6", len(frame.Channels))
	}
	for i, channel := range frame.Channels {
		if len(channel) != len(left) {
			t.Fatalf("channel %d length = %d, want %d", i, len(channel), len(left))
		}
	}
}

func TestProcessFrameRequiresLayout(t *testing.T) {
	m := newUpmix(t)
	left, right := stereoPair(8, 0.2, 0.2)
	if _, err := m.ProcessFrame(left, right); !errors.Is(err, impl.ErrNoLayout) {
		t.Fatalf("frame without layout = %v, want ErrNoLayout", err)
	}
}

func TestFrameLengthMismatch(t *testing.T) {
	m := newUpmix(t)
	register51(t, m)
	if _, err := m.ProcessFrame(make([]float64, 8), make([]float64, 7)); !errors.Is(err, impl.ErrFrameMismatch) {
		t.Fatalf("mismatched frame = %v, want ErrFrameMismatch", err)
	}
}

func TestPeakScalingKeepsRatio(t *testing.T) {
	m := newUpmix(t)
	register51(t, m)
	left, right := stereoPair(32, 0.95, 0.9)
	frame, err := m.ProcessFrame(left, right)
	if err != nil {
		t.Fatalf("ProcessFrame failed: %v", err)
	}
	if frame.Peak <= 0.9 {
		t.Fatalf("peak = %v, want the pre-scaling peak above the ceiling", frame.Peak)
	}
	if frame.Scale >= 1 || frame.Scale <= 0 {
		t.Fatalf("scale = %v, want a proportional attenuation", frame.Scale)
	}
	for i, channel := range frame.Channels {
		for _, sample := range channel {
			if math.Abs(sample) > 0.9+1e-9 {
				t.Fatalf("channel %d sample = %v, want it under the ceiling", i, sample)
			}
		}
	}
	if stats := m.Stats(); stats.PeakLimited != 1 {
		t.Fatalf("peak limited = %d, want 1", stats.PeakLimited)
	}
}

func TestChannelGainsExposed(t *testing.T) {
	m := newUpmix(t)
	register51(t, m)
	left, right := stereoPair(16, 0.3, 0.3)
	if _, err := m.ProcessFrame(left, right); err != nil {
		t.Fatalf("ProcessFrame failed: %v", err)
	}
	channels := m.Channels()
	if len(channels) != 6 {
		t.Fatalf("channel count = %d, want 6", len(channels))
	}
	want := []string{"FL", "FR", "C", "LFE", "SL", "SR"}
	for i, channel := range channels {
		if channel.Name != want[i] {
			t.Fatalf("channel %d name = %q, want %q", i, channel.Name, want[i])
		}
		if !channel.Active {
			t.Fatalf("channel %d = %+v, want it active", i, channel)
		}
	}
}

func TestSetDecorrelationRange(t *testing.T) {
	m := newUpmix(t)
	if err := m.SetDecorrelation(-0.1); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("negative decorrelation = %v, want ErrBadConfig", err)
	}
	if err := m.SetDecorrelation(0.8); err != nil {
		t.Fatalf("SetDecorrelation failed: %v", err)
	}
}

func TestFadeDecrementsAfterLayoutChange(t *testing.T) {
	m := newUpmix(t)
	register51(t, m)
	left, right := stereoPair(16, 0.2, 0.2)
	frame, err := m.ProcessFrame(left, right)
	if err != nil {
		t.Fatalf("ProcessFrame failed: %v", err)
	}
	if frame.Fade != 3 {
		t.Fatalf("frame fade = %d, want 3 after the first frame", frame.Fade)
	}
	if got := m.FadeRemaining(); got != 3 {
		t.Fatalf("fade remaining = %d, want 3", got)
	}
}

func TestLfeGainLimit(t *testing.T) {
	m := newUpmix(t)
	register51(t, m)
	left := make([]float64, 64)
	right := make([]float64, 64)
	for i := range left {
		left[i] = 0.95
		right[i] = 0.95
	}
	frame, err := m.ProcessFrame(left, right)
	if err != nil {
		t.Fatalf("ProcessFrame failed: %v", err)
	}
	if len(frame.Lfe) != len(left) {
		t.Fatalf("lfe length = %d, want %d", len(frame.Lfe), len(left))
	}
	for i, sample := range frame.Lfe {
		if math.Abs(sample) > 0.3+1e-9 {
			t.Fatalf("lfe sample %d = %v, want it under the gain limit", i, sample)
		}
	}
}

func TestSnapshotRestoreMatches(t *testing.T) {
	m := newUpmix(t)
	register51(t, m)
	left, right := stereoPair(16, 0.4, 0.2)
	if _, err := m.ProcessFrame(left, right); err != nil {
		t.Fatalf("ProcessFrame failed: %v", err)
	}
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored, err := impl.NewUpmixCenterDecorr(upmixConfig())
	if err != nil {
		t.Fatalf("NewUpmixCenterDecorr failed: %v", err)
	}
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got, want := restored.Layout(), m.Layout(); got != want {
		t.Fatalf("restored layout = %+v, want %+v", got, want)
	}
	if got, want := restored.Channels(), m.Channels(); !reflect.DeepEqual(got, want) {
		t.Fatalf("restored channels = %+v, want %+v", got, want)
	}
	if got, want := restored.Stats(), m.Stats(); got != want {
		t.Fatalf("restored stats = %+v, want %+v", got, want)
	}
}

func TestDeterministicUpmix(t *testing.T) {
	first := newUpmix(t)
	second := newUpmix(t)
	register51(t, first)
	register51(t, second)
	for i := 0; i < 3; i++ {
		left, right := stereoPair(16, 0.4-float64(i)*0.1, 0.2+float64(i)*0.05)
		leftFrame, leftErr := first.ProcessFrame(left, right)
		rightFrame, rightErr := second.ProcessFrame(left, right)
		if leftErr != nil || rightErr != nil {
			t.Fatalf("frame %d errors: %v / %v", i, leftErr, rightErr)
		}
		if !reflect.DeepEqual(leftFrame, rightFrame) {
			t.Fatalf("frame %d diverged:\n%+v\n%+v", i, leftFrame, rightFrame)
		}
	}
	if got, want := second.Stats(), first.Stats(); got != want {
		t.Fatalf("stats diverged: %+v vs %+v", got, want)
	}
}

func TestStatsCountsFrames(t *testing.T) {
	m := newUpmix(t)
	register51(t, m)
	left, right := stereoPair(16, 0.3, 0.3)
	for i := 0; i < 3; i++ {
		if _, err := m.ProcessFrame(left, right); err != nil {
			t.Fatalf("frame %d failed: %v", i, err)
		}
	}
	stats := m.Stats()
	if stats.Frames != 3 {
		t.Fatalf("frames = %d, want 3", stats.Frames)
	}
	if stats.ExtractFrames != 3 {
		t.Fatalf("extract frames = %d, want 3", stats.ExtractFrames)
	}
	if stats.LayoutChanges != 1 {
		t.Fatalf("layout changes = %d, want 1", stats.LayoutChanges)
	}
}
