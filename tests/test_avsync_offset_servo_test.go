package task

import (
	"bytes"
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch68-go-game-av-07"
)

func servoConfig() impl.ServoConfig {
	return impl.ServoConfig{
		MinConfidence:      50,
		MaxLagSamples:      6000,
		Tolerance:          1,
		SlopeLimit:         500,
		MaxUpdates:         2,
		CrossfadeSamples:   8,
		MaxCorrPoints:      16,
		MaxSearchRange:     20,
		LowConfidenceLimit: 2,
		MaxOffset:          4000,
	}
}

func newServo() *impl.AvsyncOffsetServo {
	return impl.NewAvsyncOffsetServo(servoConfig())
}

func mustTimeBase(t *testing.T, s *impl.AvsyncOffsetServo) {
	t.Helper()
	if err := s.SetTimeBase(48000, 1, 24, 1); err != nil {
		t.Fatalf("SetTimeBase failed: %v", err)
	}
}

func shiftedSegment(id, lag int) impl.SyncSegment {
	motions := []int{0, 3000, 6000, 9000}
	onsets := make([]int, len(motions))
	for i, m := range motions {
		onsets[i] = m + lag
	}
	return impl.SyncSegment{SegmentID: id, AudioOnsets: onsets, VideoMotions: motions}
}

func lowConfidenceSegment(id int) impl.SyncSegment {
	return impl.SyncSegment{
		SegmentID:    id,
		AudioOnsets:  []int{0, 130, 900, 4000},
		VideoMotions: []int{50, 800, 1700, 2600},
	}
}

func TestServoConfigValidation(t *testing.T) {
	base := servoConfig()
	bad := []impl.ServoConfig{base, base, base, base, base, base}
	bad[0].MinConfidence = -1
	bad[1].MinConfidence = 101
	bad[2].MaxSearchRange = impl.MaxSearchRange + 1
	bad[3].MaxCorrPoints = impl.MaxCorrPoints + 1
	bad[4].SlopeLimit = 0
	bad[5].MaxUpdates = 0
	for i, cfg := range bad {
		s := impl.NewAvsyncOffsetServo(cfg)
		err := s.SetTimeBase(48000, 1, 24, 1)
		if err == nil {
			_, err = s.SubmitSegment(shiftedSegment(1, 10))
		}
		if !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d config %+v error = %v, want ErrInvalidConfig", i, cfg, err)
		}
	}
}

func TestTimeBaseReduction(t *testing.T) {
	s := newServo()
	mustTimeBase(t, s)
	tb := s.TimeBase()
	if tb.Num != 2000 || tb.Den != 1 {
		t.Fatalf("time base = %d/%d, want 2000/1", tb.Num, tb.Den)
	}
	if tb.Remainder != 0 {
		t.Fatalf("remainder = %d, want 0", tb.Remainder)
	}
}

func TestBadTimeBase(t *testing.T) {
	s := newServo()
	cases := [][4]int{
		{0, 1, 24, 1},
		{48000, 0, 24, 1},
		{48000, 1, -24, 1},
		{48000, 1, 24, 0},
	}
	for i, c := range cases {
		if err := s.SetTimeBase(c[0], c[1], c[2], c[3]); !errors.Is(err, impl.ErrBadTimeBase) {
			t.Fatalf("case %d error = %v, want ErrBadTimeBase", i, err)
		}
	}
}

func TestSegmentValidation(t *testing.T) {
	s := newServo()
	mustTimeBase(t, s)
	cases := []impl.SyncSegment{
		{SegmentID: 1, AudioOnsets: nil, VideoMotions: []int{1}},
		{SegmentID: 1, AudioOnsets: []int{1}, VideoMotions: nil},
		{SegmentID: 1, AudioOnsets: []int{-1, 2}, VideoMotions: []int{1, 2}},
		{SegmentID: 1, AudioOnsets: []int{2, 1}, VideoMotions: []int{1, 2}},
		{SegmentID: 1, AudioOnsets: []int{1, 2}, VideoMotions: []int{2, 1}},
	}
	for i, seg := range cases {
		if _, err := s.SubmitSegment(seg); !errors.Is(err, impl.ErrBadSegment) {
			t.Fatalf("case %d error = %v, want ErrBadSegment", i, err)
		}
	}
}

func TestSegmentOrder(t *testing.T) {
	s := newServo()
	mustTimeBase(t, s)
	if _, err := s.SubmitSegment(shiftedSegment(5, 10)); err != nil {
		t.Fatalf("SubmitSegment(5) failed: %v", err)
	}
	if _, err := s.SubmitSegment(shiftedSegment(5, 10)); !errors.Is(err, impl.ErrSegmentOrder) {
		t.Fatalf("repeated segment error = %v, want ErrSegmentOrder", err)
	}
	if _, err := s.SubmitSegment(shiftedSegment(4, 10)); !errors.Is(err, impl.ErrSegmentOrder) {
		t.Fatalf("older segment error = %v, want ErrSegmentOrder", err)
	}
	if _, err := s.SubmitSegment(shiftedSegment(6, 10)); err != nil {
		t.Fatalf("SubmitSegment(6) failed: %v", err)
	}
}

func TestCorrelationPeak(t *testing.T) {
	s := newServo()
	mustTimeBase(t, s)
	est, err := s.SubmitSegment(shiftedSegment(1, 10))
	if err != nil {
		t.Fatalf("SubmitSegment failed: %v", err)
	}
	if est.LagSamples != 10 {
		t.Fatalf("lag = %d, want 10", est.LagSamples)
	}
	if est.Confidence != 100 {
		t.Fatalf("confidence = %d, want 100", est.Confidence)
	}
	if !est.Applied {
		t.Fatalf("estimate = %+v, want applied above the gate", est)
	}
}

func TestConfidenceGateHoldsCorrection(t *testing.T) {
	s := newServo()
	mustTimeBase(t, s)
	est, err := s.SubmitSegment(lowConfidenceSegment(1))
	if err != nil {
		t.Fatalf("SubmitSegment failed: %v", err)
	}
	if est.Applied {
		t.Fatalf("estimate = %+v, want a rejected estimate", est)
	}
	if got := s.Correction(); got != (impl.CorrectionState{}) {
		t.Fatalf("correction = %+v, want the zero state", got)
	}
	if got := s.Stats().Rejected; got != 1 {
		t.Fatalf("rejected = %d, want 1", got)
	}
	if got := s.State(); got != impl.StateUncorrected {
		t.Fatalf("state = %q, want %q", got, impl.StateUncorrected)
	}
}

func TestCoarseCorrectionFrames(t *testing.T) {
	s := newServo()
	mustTimeBase(t, s)
	est, err := s.SubmitSegment(shiftedSegment(1, 4500))
	if err != nil {
		t.Fatalf("SubmitSegment failed: %v", err)
	}
	state, err := s.ApplyCorrection(est)
	if err != nil {
		t.Fatalf("ApplyCorrection failed: %v", err)
	}
	if state.CoarseFrames != 2 {
		t.Fatalf("coarse frames = %d, want 2", state.CoarseFrames)
	}
	if state.FineSamples != 500 {
		t.Fatalf("fine samples = %d, want 500", state.FineSamples)
	}
	if got := s.Stats().CoarseSteps; got != 2 {
		t.Fatalf("coarse steps = %d, want 2", got)
	}
}

func TestFineCorrectionDropsSamples(t *testing.T) {
	s := newServo()
	mustTimeBase(t, s)
	est, err := s.SubmitSegment(shiftedSegment(1, 5))
	if err != nil {
		t.Fatalf("SubmitSegment failed: %v", err)
	}
	if _, err := s.ApplyCorrection(est); err != nil {
		t.Fatalf("ApplyCorrection failed: %v", err)
	}
	if got := s.Correction().CrossfadeRemaining; got != 5 {
		t.Fatalf("crossfade remaining = %d, want 5", got)
	}
	out, err := s.CorrectSamples(make([]int16, 16))
	if err != nil {
		t.Fatalf("CorrectSamples failed: %v", err)
	}
	if len(out) != 11 {
		t.Fatalf("output length = %d, want 11 after dropping 5 samples", len(out))
	}
	if got := s.Stats().FineDrops; got != 1 {
		t.Fatalf("fine drops = %d, want 1", got)
	}
}

func TestFineCorrectionInsertsSamples(t *testing.T) {
	s := newServo()
	mustTimeBase(t, s)
	est, err := s.SubmitSegment(shiftedSegment(1, -5))
	if err != nil {
		t.Fatalf("SubmitSegment failed: %v", err)
	}
	if _, err := s.ApplyCorrection(est); err != nil {
		t.Fatalf("ApplyCorrection failed: %v", err)
	}
	if got := s.Correction().CrossfadeRemaining; got != 5 {
		t.Fatalf("crossfade remaining = %d, want 5", got)
	}
	out, err := s.CorrectSamples(make([]int16, 16))
	if err != nil {
		t.Fatalf("CorrectSamples failed: %v", err)
	}
	if len(out) != 21 {
		t.Fatalf("output length = %d, want 21 after inserting 5 samples", len(out))
	}
	if got := s.Stats().FineInserts; got != 1 {
		t.Fatalf("fine inserts = %d, want 1", got)
	}
}

func TestSlopeLimitLosesCorrection(t *testing.T) {
	s := newServo()
	mustTimeBase(t, s)
	first, err := s.SubmitSegment(shiftedSegment(1, 100))
	if err != nil {
		t.Fatalf("SubmitSegment(1) failed: %v", err)
	}
	if _, err := s.ApplyCorrection(first); err != nil {
		t.Fatalf("ApplyCorrection(1) failed: %v", err)
	}
	second, err := s.SubmitSegment(shiftedSegment(2, 700))
	if err != nil {
		t.Fatalf("SubmitSegment(2) failed: %v", err)
	}
	if _, err := s.ApplyCorrection(second); !errors.Is(err, impl.ErrCorrectionLost) {
		t.Fatalf("ApplyCorrection(2) error = %v, want ErrCorrectionLost", err)
	}
	if got := s.State(); got != impl.StateUncorrected {
		t.Fatalf("state = %q, want %q", got, impl.StateUncorrected)
	}
	if got := s.Correction(); got != (impl.CorrectionState{}) {
		t.Fatalf("correction = %+v, want the zero state", got)
	}
	if got := s.Stats().Alarms; got != 1 {
		t.Fatalf("alarms = %d, want 1", got)
	}
}

func TestRepeatedLowConfidenceAlarms(t *testing.T) {
	s := newServo()
	mustTimeBase(t, s)
	for id := 1; id <= 2; id++ {
		est, err := s.SubmitSegment(lowConfidenceSegment(id))
		if err != nil {
			t.Fatalf("SubmitSegment(%d) failed: %v", id, err)
		}
		if est.Applied {
			t.Fatalf("segment %d estimate = %+v, want rejected", id, est)
		}
	}
	if got := s.State(); got != impl.StateUncorrected {
		t.Fatalf("state = %q, want %q", got, impl.StateUncorrected)
	}
	if got := s.Stats().Alarms; got != 1 {
		t.Fatalf("alarms = %d, want 1", got)
	}
}

func TestSearchRangeCapMarksLimited(t *testing.T) {
	cfg := servoConfig()
	cfg.MaxSearchRange = 3
	s := impl.NewAvsyncOffsetServo(cfg)
	mustTimeBase(t, s)
	if _, err := s.SubmitSegment(shiftedSegment(1, 10)); err != nil {
		t.Fatalf("SubmitSegment failed: %v", err)
	}
	if got := s.Stats().Limited; got != 1 {
		t.Fatalf("limited = %d, want 1", got)
	}
}

func TestServoSnapshotRestore(t *testing.T) {
	cfg := servoConfig()
	first := impl.NewAvsyncOffsetServo(cfg)
	if err := first.SetTimeBase(48000, 1, 24, 1); err != nil {
		t.Fatalf("SetTimeBase failed: %v", err)
	}
	est, err := first.SubmitSegment(shiftedSegment(1, 100))
	if err != nil {
		t.Fatalf("SubmitSegment failed: %v", err)
	}
	if _, err := first.ApplyCorrection(est); err != nil {
		t.Fatalf("ApplyCorrection failed: %v", err)
	}
	data, err := first.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewAvsyncOffsetServo(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	want, err := first.SubmitSegment(shiftedSegment(2, 120))
	if err != nil {
		t.Fatalf("first SubmitSegment(2) failed: %v", err)
	}
	got, err := restored.SubmitSegment(shiftedSegment(2, 120))
	if err != nil {
		t.Fatalf("restored SubmitSegment(2) failed: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("resumed estimate differs:\n%+v\n%+v", got, want)
	}
	if !reflect.DeepEqual(restored.Correction(), first.Correction()) {
		t.Fatalf("resumed correction differs:\n%+v\n%+v", restored.Correction(), first.Correction())
	}
}

func TestServoRestoreRejectsMalformed(t *testing.T) {
	s := newServo()
	mustTimeBase(t, s)
	est, err := s.SubmitSegment(shiftedSegment(1, 100))
	if err != nil {
		t.Fatalf("SubmitSegment failed: %v", err)
	}
	if _, err := s.ApplyCorrection(est); err != nil {
		t.Fatalf("ApplyCorrection failed: %v", err)
	}
	for _, payload := range [][]byte{nil, []byte("not-a-snapshot"), bytes.Repeat([]byte{0xff}, 8)} {
		if err := s.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%d bytes) error = %v, want ErrBadSnapshot", len(payload), err)
		}
	}
	if got := s.Offset().LagSamples; got != 100 {
		t.Fatalf("offset after bad restore = %d, want 100", got)
	}
}
