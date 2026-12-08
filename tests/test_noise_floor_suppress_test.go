package task

import (
	"bytes"
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch68-go-game-av-06"
)

func suppressConfig() impl.SuppressConfig {
	return impl.SuppressConfig{
		Bins:          4,
		SilenceFrames: 2,
		FloorDown:     10,
		FloorUp:       2,
		OverSub:       2,
		GainFloor:     10,
		SmoothDown:    30,
		SmoothUp:      5,
		TapLimit:      2,
		JumpRatio:     3,
		FreezeFrames:  2,
		ChangeFrames:  2,
		ChangeRatio:   3,
		MaxUpdateBins: 4,
	}
}

func newSuppressor() *impl.NoiseFloorSuppress {
	return impl.NewNoiseFloorSuppress(suppressConfig())
}

func silentFrame(id int, energy []int64) impl.SuppressFrame {
	return impl.SuppressFrame{FrameID: id, Energy: energy, Silent: true}
}

func speechFrame(id int, energy []int64) impl.SuppressFrame {
	return impl.SuppressFrame{FrameID: id, Energy: energy, Voice: true}
}

func mustSubmit(t *testing.T, s *impl.NoiseFloorSuppress, frame impl.SuppressFrame) impl.SuppressResult {
	t.Helper()
	res, err := s.SubmitFrame(frame)
	if err != nil {
		t.Fatalf("SubmitFrame(%d) failed: %v", frame.FrameID, err)
	}
	return res
}

func TestSuppressConfigValidation(t *testing.T) {
	base := impl.SuppressConfig{
		Bins:          4,
		SilenceFrames: 1,
		FloorDown:     1,
		FloorUp:       1,
		OverSub:       1,
		GainFloor:     10,
		SmoothDown:    1,
		SmoothUp:      1,
		TapLimit:      1,
		JumpRatio:     2,
		FreezeFrames:  1,
		ChangeFrames:  1,
		ChangeRatio:   2,
		MaxUpdateBins: 1,
	}
	bad := []impl.SuppressConfig{base, base, base, base}
	bad[0].Bins = 0
	bad[1].Bins = impl.MaxBins + 1
	bad[2].TapLimit = impl.MaxTapLimit + 1
	bad[3].GainFloor = 101
	for i, cfg := range bad {
		s := impl.NewNoiseFloorSuppress(cfg)
		if err := s.SetNoiseType("white"); err != nil {
			t.Fatalf("case %d SetNoiseType failed: %v", i, err)
		}
		frame := impl.SuppressFrame{FrameID: 1, Energy: make([]int64, cfg.Bins), Silent: true}
		if _, err := s.SubmitFrame(frame); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d config %+v error = %v, want ErrInvalidConfig", i, cfg, err)
		}
	}
	cfg := suppressConfig()
	if got := impl.NewNoiseFloorSuppress(cfg).Config(); got != cfg {
		t.Fatalf("Config = %+v, want %+v", got, cfg)
	}
}

func TestNoiseTypeRequired(t *testing.T) {
	s := newSuppressor()
	if _, err := s.SubmitFrame(silentFrame(1, []int64{5, 5, 5, 5})); !errors.Is(err, impl.ErrNoiseType) {
		t.Fatalf("SubmitFrame before SetNoiseType error = %v, want ErrNoiseType", err)
	}
	if err := s.SetNoiseType("white"); err != nil {
		t.Fatalf("SetNoiseType failed: %v", err)
	}
	if got := s.NoiseType(); got != "white" {
		t.Fatalf("NoiseType = %q, want white", got)
	}
}

func TestSuppressFrameValidation(t *testing.T) {
	s := newSuppressor()
	if err := s.SetNoiseType("white"); err != nil {
		t.Fatalf("SetNoiseType failed: %v", err)
	}
	cases := []impl.SuppressFrame{
		silentFrame(1, []int64{1, 2, 3}),
		silentFrame(1, []int64{1, -2, 3, 4}),
		{FrameID: 1, Energy: []int64{1, 2, 3, 4}, Voice: true, Silent: true},
	}
	for i, frame := range cases {
		if _, err := s.SubmitFrame(frame); !errors.Is(err, impl.ErrInvalidFrame) {
			t.Fatalf("case %d error = %v, want ErrInvalidFrame", i, err)
		}
	}
}

func TestSuppressFrameOrder(t *testing.T) {
	s := newSuppressor()
	if err := s.SetNoiseType("white"); err != nil {
		t.Fatalf("SetNoiseType failed: %v", err)
	}
	if _, err := s.SubmitFrame(silentFrame(5, []int64{50, 50, 50, 50})); err != nil {
		t.Fatalf("SubmitFrame(5) failed: %v", err)
	}
	if _, err := s.SubmitFrame(silentFrame(5, []int64{50, 50, 50, 50})); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("repeated frame error = %v, want ErrFrameOrder", err)
	}
	if _, err := s.SubmitFrame(silentFrame(4, []int64{50, 50, 50, 50})); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("older frame error = %v, want ErrFrameOrder", err)
	}
	if _, err := s.SubmitFrame(silentFrame(6, []int64{50, 50, 50, 50})); err != nil {
		t.Fatalf("SubmitFrame(6) failed: %v", err)
	}
}

func TestInitialFloorAndGain(t *testing.T) {
	s := newSuppressor()
	if err := s.SetNoiseType("white"); err != nil {
		t.Fatalf("SetNoiseType failed: %v", err)
	}
	res := mustSubmit(t, s, silentFrame(1, []int64{10, 20, 30, 40}))
	for bin, want := range []int64{10, 20, 30, 40} {
		state, err := s.Floor(bin)
		if err != nil {
			t.Fatalf("Floor(%d) failed: %v", bin, err)
		}
		if state.Estimate != want {
			t.Fatalf("floor[%d] = %d, want %d", bin, state.Estimate, want)
		}
		if got := res.Gains[bin]; got != 100 {
			t.Fatalf("gain[%d] = %d, want 100", bin, got)
		}
	}
	if got := s.State(); got != impl.StateTracking {
		t.Fatalf("State = %q, want %q", got, impl.StateTracking)
	}
	if got := s.Stats().Frames; got != 1 {
		t.Fatalf("frames = %d, want 1", got)
	}
}

func TestSilenceFloorFastDown(t *testing.T) {
	s := newSuppressor()
	if err := s.SetNoiseType("white"); err != nil {
		t.Fatalf("SetNoiseType failed: %v", err)
	}
	mustSubmit(t, s, silentFrame(1, []int64{100, 100, 100, 100}))
	mustSubmit(t, s, silentFrame(2, []int64{50, 50, 50, 50}))
	state, err := s.Floor(0)
	if err != nil {
		t.Fatalf("Floor(0) failed: %v", err)
	}
	if state.Estimate != 90 {
		t.Fatalf("floor after fast down = %d, want 90", state.Estimate)
	}
	if state.Direction != -1 {
		t.Fatalf("direction = %d, want -1", state.Direction)
	}
}

func TestSilenceFloorSlowUp(t *testing.T) {
	s := newSuppressor()
	if err := s.SetNoiseType("white"); err != nil {
		t.Fatalf("SetNoiseType failed: %v", err)
	}
	mustSubmit(t, s, silentFrame(1, []int64{100, 100, 100, 100}))
	mustSubmit(t, s, silentFrame(2, []int64{105, 105, 105, 105}))
	state, err := s.Floor(0)
	if err != nil {
		t.Fatalf("Floor(0) failed: %v", err)
	}
	if state.Estimate != 102 {
		t.Fatalf("floor after slow up = %d, want 102", state.Estimate)
	}
	if state.Direction != 1 {
		t.Fatalf("direction = %d, want 1", state.Direction)
	}
}

func TestSpeechFloorDoesNotRise(t *testing.T) {
	s := newSuppressor()
	if err := s.SetNoiseType("white"); err != nil {
		t.Fatalf("SetNoiseType failed: %v", err)
	}
	mustSubmit(t, s, silentFrame(1, []int64{100, 100, 100, 100}))
	mustSubmit(t, s, speechFrame(2, []int64{400, 400, 400, 400}))
	state, err := s.Floor(0)
	if err != nil {
		t.Fatalf("Floor(0) failed: %v", err)
	}
	if state.Estimate != 100 {
		t.Fatalf("floor after loud speech = %d, want 100", state.Estimate)
	}
	mustSubmit(t, s, speechFrame(3, []int64{90, 90, 90, 90}))
	state, err = s.Floor(0)
	if err != nil {
		t.Fatalf("Floor(0) failed: %v", err)
	}
	if state.Estimate != 98 {
		t.Fatalf("floor after quiet speech = %d, want 98", state.Estimate)
	}
}

func TestTargetGainFromFloor(t *testing.T) {
	s := newSuppressor()
	if err := s.SetNoiseType("white"); err != nil {
		t.Fatalf("SetNoiseType failed: %v", err)
	}
	mustSubmit(t, s, silentFrame(1, []int64{100, 100, 100, 100}))
	mustSubmit(t, s, speechFrame(2, []int64{400, 400, 400, 400}))
	state, err := s.Gain(0)
	if err != nil {
		t.Fatalf("Gain(0) failed: %v", err)
	}
	if state.Target != 50 {
		t.Fatalf("target gain = %d, want 50", state.Target)
	}
}

func TestGainSmoothingAsymmetric(t *testing.T) {
	s := newSuppressor()
	if err := s.SetNoiseType("white"); err != nil {
		t.Fatalf("SetNoiseType failed: %v", err)
	}
	mustSubmit(t, s, silentFrame(1, []int64{100, 100, 100, 100}))
	mustSubmit(t, s, speechFrame(2, []int64{400, 400, 400, 400}))
	state, err := s.Gain(0)
	if err != nil {
		t.Fatalf("Gain(0) failed: %v", err)
	}
	if state.Current != 70 {
		t.Fatalf("current gain after first down step = %d, want 70", state.Current)
	}
	mustSubmit(t, s, speechFrame(3, []int64{400, 400, 400, 400}))
	state, err = s.Gain(0)
	if err != nil {
		t.Fatalf("Gain(0) failed: %v", err)
	}
	if state.Current != 50 {
		t.Fatalf("current gain at target = %d, want 50", state.Current)
	}
	mustSubmit(t, s, silentFrame(4, []int64{105, 105, 105, 105}))
	state, err = s.Gain(0)
	if err != nil {
		t.Fatalf("Gain(0) failed: %v", err)
	}
	if state.Current != 55 {
		t.Fatalf("current gain after slow up step = %d, want 55", state.Current)
	}
	if state.Direction != 1 {
		t.Fatalf("gain direction = %d, want 1", state.Direction)
	}
}

func TestTransientFreezesGain(t *testing.T) {
	s := newSuppressor()
	if err := s.SetNoiseType("white"); err != nil {
		t.Fatalf("SetNoiseType failed: %v", err)
	}
	mustSubmit(t, s, silentFrame(1, []int64{100, 100, 100, 100}))
	res := mustSubmit(t, s, speechFrame(2, []int64{400, 100, 100, 100}))
	if !res.Transient {
		t.Fatalf("result = %+v, want a transient frame", res)
	}
	for bin, gain := range res.Gains {
		if gain != 100 {
			t.Fatalf("transient gain[%d] = %d, want 100", bin, gain)
		}
	}
	if got := s.Stats().Transients; got != 1 {
		t.Fatalf("transients = %d, want 1", got)
	}
	if got := s.Stats().FrozenFrames; got != 1 {
		t.Fatalf("frozen frames = %d, want 1", got)
	}
}

func TestNoiseTypeChangeResetsFloor(t *testing.T) {
	s := newSuppressor()
	if err := s.SetNoiseType("white"); err != nil {
		t.Fatalf("SetNoiseType failed: %v", err)
	}
	mustSubmit(t, s, silentFrame(1, []int64{100, 100, 100, 100}))
	mustSubmit(t, s, speechFrame(2, []int64{400, 400, 400, 400}))
	res := mustSubmit(t, s, speechFrame(3, []int64{400, 400, 400, 400}))
	if !res.Reset {
		t.Fatalf("result = %+v, want a reset frame", res)
	}
	state, err := s.Floor(0)
	if err != nil {
		t.Fatalf("Floor(0) failed: %v", err)
	}
	if state.Estimate != 400 {
		t.Fatalf("floor after reset = %d, want 400", state.Estimate)
	}
	if got := s.Stats().Resets; got != 1 {
		t.Fatalf("resets = %d, want 1", got)
	}
}

func TestUpdateCapMarksLimited(t *testing.T) {
	cfg := suppressConfig()
	cfg.MaxUpdateBins = 2
	s := impl.NewNoiseFloorSuppress(cfg)
	if err := s.SetNoiseType("white"); err != nil {
		t.Fatalf("SetNoiseType failed: %v", err)
	}
	mustSubmit(t, s, silentFrame(1, []int64{1000, 1000, 1000, 1000}))
	res := mustSubmit(t, s, speechFrame(2, []int64{100, 200, 300, 400}))
	if !res.Limited {
		t.Fatalf("result = %+v, want a limited frame", res)
	}
	for _, bin := range []int{0, 1} {
		state, err := s.Floor(bin)
		if err != nil {
			t.Fatalf("Floor(%d) failed: %v", bin, err)
		}
		if state.Estimate != 1000 {
			t.Fatalf("floor[%d] = %d, want the untouched 1000", bin, state.Estimate)
		}
	}
	for _, bin := range []int{2, 3} {
		state, err := s.Floor(bin)
		if err != nil {
			t.Fatalf("Floor(%d) failed: %v", bin, err)
		}
		if state.Estimate != 998 {
			t.Fatalf("floor[%d] = %d, want 998", bin, state.Estimate)
		}
	}
	if got := s.Stats().NotUpdatedBins; got != 2 {
		t.Fatalf("not updated bins = %d, want 2", got)
	}
}

func TestSuppressSnapshotRestore(t *testing.T) {
	cfg := suppressConfig()
	first := impl.NewNoiseFloorSuppress(cfg)
	if err := first.SetNoiseType("white"); err != nil {
		t.Fatalf("SetNoiseType failed: %v", err)
	}
	mustSubmit(t, first, silentFrame(1, []int64{100, 100, 100, 100}))
	mustSubmit(t, first, speechFrame(2, []int64{400, 200, 100, 50}))
	data, err := first.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewNoiseFloorSuppress(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	want := mustSubmit(t, first, speechFrame(3, []int64{380, 180, 120, 40}))
	got := mustSubmit(t, restored, speechFrame(3, []int64{380, 180, 120, 40}))
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("resumed frame differs:\n%+v\n%+v", got, want)
	}
}

func TestSuppressRestoreRejectsMalformed(t *testing.T) {
	s := newSuppressor()
	if err := s.SetNoiseType("white"); err != nil {
		t.Fatalf("SetNoiseType failed: %v", err)
	}
	mustSubmit(t, s, silentFrame(1, []int64{10, 10, 10, 10}))
	for _, payload := range [][]byte{nil, []byte("not-a-snapshot"), bytes.Repeat([]byte{0xff}, 8)} {
		if err := s.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%d bytes) error = %v, want ErrBadSnapshot", len(payload), err)
		}
	}
	if got := s.LastResult().FrameID; got != 1 {
		t.Fatalf("last frame after bad restore = %d, want 1", got)
	}
}
