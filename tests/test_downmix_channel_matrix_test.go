package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch69-go-game-downmix-channel-matrix"
)

func testMatrixLimits() impl.MatrixLimits {
	return impl.MatrixLimits{
		MaxPresets:          6,
		MaxChannels:         8,
		MaxTaps:             32,
		MaxComparePerRender: 256,
	}
}

func openTestPreset(t *testing.T, b *impl.FoldBoard, id string, source, target int) impl.PresetView {
	t.Helper()
	view, err := b.OpenPreset(id, source, target)
	if err != nil {
		t.Fatalf("OpenPreset(%q,%d,%d): %v", id, source, target, err)
	}
	return view
}

func stageTestTap(t *testing.T, b *impl.FoldBoard, id string, source, target, gain int) impl.TapView {
	t.Helper()
	view, err := b.StageTap(id, source, target, gain)
	if err != nil {
		t.Fatalf("StageTap(%q,%d,%d,%d): %v", id, source, target, gain, err)
	}
	return view
}

func sealTestPreset(t *testing.T, b *impl.FoldBoard, id string) impl.PresetView {
	t.Helper()
	view, err := b.SealPreset(id)
	if err != nil {
		t.Fatalf("SealPreset(%q): %v", id, err)
	}
	return view
}

func TestApplyLimitsAdoptsMatrixBounds(t *testing.T) {
	b := impl.NewFoldBoard(testMatrixLimits())
	want := impl.MatrixLimits{
		MaxPresets:          8,
		MaxChannels:         12,
		MaxTaps:             64,
		MaxComparePerRender: 512,
	}
	if err := b.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := b.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	broken := want
	broken.MaxTaps = 0
	if err := b.ApplyLimits(broken); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyLimits(broken) = %v, want ErrInvalidArgument", err)
	}
	if got := b.Config(); got != want {
		t.Fatalf("Config() after rejection = %+v, want the previous %+v", got, want)
	}
	if stats := b.Stats(); stats.Presets != 0 || stats.Stages != 0 || stats.Renders != 0 || stats.Compares != 0 {
		t.Fatalf("Stats() = %+v, want an empty board", stats)
	}
	if _, ok := b.Generation("ghost"); ok {
		t.Fatal("Generation reports an unknown preset")
	}
	if compares := b.Compares(); compares != 0 {
		t.Fatalf("Compares() = %d, want 0 before any render", compares)
	}
}

func TestOpenPresetReportsChannelSpan(t *testing.T) {
	b := impl.NewFoldBoard(testMatrixLimits())
	view := openTestPreset(t, b, "5.1", 6, 2)
	want := impl.PresetView{
		PresetID:       "5.1",
		Generation:     1,
		SourceChannels: 6,
		TargetChannels: 2,
		MasterGainPPM:  1000000,
	}
	if view != want {
		t.Fatalf("OpenPreset = %+v, want %+v", view, want)
	}
	stored, ok := b.PresetInfo("5.1")
	if !ok || stored != view {
		t.Fatalf("PresetInfo = %+v/%v, want the opened preset", stored, ok)
	}
	if presets := b.ListPresets(); len(presets) != 1 || presets[0].PresetID != "5.1" {
		t.Fatalf("ListPresets() = %+v, want one preset", presets)
	}
	if source, target, ok := b.ChannelSpan("5.1"); !ok || source != 6 || target != 2 {
		t.Fatalf("ChannelSpan = %d,%d/%v, want 6,2", source, target, ok)
	}
	if gain, ok := b.MasterGain("5.1"); !ok || gain != 1000000 {
		t.Fatalf("MasterGain = %d/%v, want the default master gain", gain, ok)
	}
	if stats := b.Stats(); stats.Presets != 1 || stats.Opens != 1 {
		t.Fatalf("Stats() = %+v, want one opened preset", stats)
	}
}

func TestOpenPresetRejectsBadArguments(t *testing.T) {
	b := impl.NewFoldBoard(testMatrixLimits())
	if _, err := b.OpenPreset("", 6, 2); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty preset id error = %v, want ErrInvalidArgument", err)
	}
	if _, err := b.OpenPreset("zero-source", 0, 2); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero source channels error = %v, want ErrInvalidArgument", err)
	}
	if _, err := b.OpenPreset("zero-target", 2, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero target channels error = %v, want ErrInvalidArgument", err)
	}
	if _, err := b.OpenPreset("wide", 9, 2); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("source channels over the limit error = %v, want ErrInvalidArgument", err)
	}
	if stats := b.Stats(); stats.Presets != 0 || stats.Opens != 0 {
		t.Fatalf("Stats() = %+v, want no presets after rejected opens", stats)
	}
}

func TestStageTapReportsGain(t *testing.T) {
	b := impl.NewFoldBoard(testMatrixLimits())
	openTestPreset(t, b, "5.1", 6, 2)
	tap := stageTestTap(t, b, "5.1", 0, 0, 707000)
	want := impl.TapView{
		PresetID:      "5.1",
		Generation:    1,
		SourceChannel: 0,
		TargetChannel: 0,
		GainPPM:       707000,
	}
	if tap != want {
		t.Fatalf("StageTap = %+v, want %+v", tap, want)
	}
	stored, ok := b.TapInfo("5.1", 0, 0)
	if !ok || stored != tap {
		t.Fatalf("TapInfo = %+v/%v, want the staged tap", stored, ok)
	}
	if count, ok := b.TapCount("5.1"); !ok || count != 1 {
		t.Fatalf("TapCount = %d/%v, want 1", count, ok)
	}
	cleared, err := b.ClearTap("5.1", 0, 0)
	if err != nil {
		t.Fatalf("ClearTap: %v", err)
	}
	if cleared.Taps != 0 {
		t.Fatalf("ClearTap = %+v, want an empty draft", cleared)
	}
	if _, ok := b.TapInfo("5.1", 0, 0); ok {
		t.Fatal("TapInfo reports a cleared tap")
	}
	if _, err := b.ClearTap("5.1", 0, 0); !errors.Is(err, impl.ErrTapMissing) {
		t.Fatalf("second ClearTap = %v, want ErrTapMissing", err)
	}
	restaged := stageTestTap(t, b, "5.1", 0, 0, 500000)
	if restaged.GainPPM != 500000 {
		t.Fatalf("restaged tap = %+v, want the new gain", restaged)
	}
	if stats := b.Stats(); stats.Stages != 2 || stats.Clears != 1 {
		t.Fatalf("Stats() = %+v, want two stages and one clear", stats)
	}
}

func TestSealPresetComputesTrims(t *testing.T) {
	b := impl.NewFoldBoard(testMatrixLimits())
	openTestPreset(t, b, "5.1", 8, 2)
	stageTestTap(t, b, "5.1", 0, 0, 400000)
	stageTestTap(t, b, "5.1", 1, 0, 600000)
	stageTestTap(t, b, "5.1", 2, 1, 500000)
	if _, err := b.SetClamp("5.1", 1, 1500000); err != nil {
		t.Fatalf("SetClamp: %v", err)
	}
	view := sealTestPreset(t, b, "5.1")
	if !view.Sealed || view.Taps != 3 || view.TrimTargets != 2 || view.Generation != 1 {
		t.Fatalf("SealPreset = %+v, want a sealed generation with two trimmed targets", view)
	}
	if trim, ok := b.Trim("5.1", 0); !ok || trim != 1000000 {
		t.Fatalf("Trim(target 0) = %d/%v, want 1000000", trim, ok)
	}
	if trim, ok := b.Trim("5.1", 1); !ok || trim != 1500000 {
		t.Fatalf("Trim(target 1) = %d/%v, want the 1500000 clamp", trim, ok)
	}
	if _, ok := b.Trim("5.1", 2); ok {
		t.Fatal("Trim reports a target without taps")
	}
	if _, err := b.StageTap("5.1", 3, 0, 100000); !errors.Is(err, impl.ErrPresetSealed) {
		t.Fatalf("StageTap on a sealed preset = %v, want ErrPresetSealed", err)
	}
	if _, err := b.SetMasterGain("5.1", 900000); !errors.Is(err, impl.ErrPresetSealed) {
		t.Fatalf("SetMasterGain on a sealed preset = %v, want ErrPresetSealed", err)
	}
	if _, err := b.SealPreset("5.1"); !errors.Is(err, impl.ErrPresetSealed) {
		t.Fatalf("second SealPreset = %v, want ErrPresetSealed", err)
	}
	if stats := b.Stats(); stats.Seals != 1 || stats.Stages != 3 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want one seal, three stages and three rejections", stats)
	}
}

func TestReopenPresetInheritsSealedTaps(t *testing.T) {
	b := impl.NewFoldBoard(testMatrixLimits())
	openTestPreset(t, b, "5.1", 6, 2)
	stageTestTap(t, b, "5.1", 0, 0, 400000)
	stageTestTap(t, b, "5.1", 1, 1, 300000)
	sealTestPreset(t, b, "5.1")
	view, err := b.ReopenPreset("5.1")
	if err != nil {
		t.Fatalf("ReopenPreset: %v", err)
	}
	if view.Sealed || view.Generation != 2 || view.Taps != 2 || view.Inherited != 2 {
		t.Fatalf("ReopenPreset = %+v, want a draft generation with two inherited taps", view)
	}
	if inherited, ok := b.InheritedCount("5.1"); !ok || inherited != 2 {
		t.Fatalf("InheritedCount = %d/%v, want 2", inherited, ok)
	}
	stored, ok := b.TapInfo("5.1", 0, 0)
	if !ok || !stored.Inherited || stored.Generation != 1 {
		t.Fatalf("inherited tap = %+v/%v, want the tap carried over from generation 1", stored, ok)
	}
	fresh := stageTestTap(t, b, "5.1", 2, 0, 200000)
	if fresh.Inherited || fresh.Generation != 2 {
		t.Fatalf("new tap = %+v, want a generation 2 tap", fresh)
	}
	updated, ok := b.PresetInfo("5.1")
	if !ok || updated.Taps != 3 || updated.Inherited != 2 || updated.Generation != 2 {
		t.Fatalf("PresetInfo = %+v/%v, want three taps with two inherited", updated, ok)
	}
	if stats := b.Stats(); stats.Reopens != 1 || stats.Seals != 1 {
		t.Fatalf("Stats() = %+v, want one reopen and one seal", stats)
	}
}

func TestRenderBlockUsesSealedGeneration(t *testing.T) {
	b := impl.NewFoldBoard(testMatrixLimits())
	openTestPreset(t, b, "5.1", 6, 2)
	stageTestTap(t, b, "5.1", 0, 0, 400000)
	stageTestTap(t, b, "5.1", 1, 0, 600000)
	sealTestPreset(t, b, "5.1")
	render, err := b.RenderBlock("5.1", 1, 480)
	if err != nil {
		t.Fatalf("RenderBlock: %v", err)
	}
	if render.PresetID != "5.1" || render.Generation != 1 || render.SourceChannels != 6 || render.TargetChannels != 2 {
		t.Fatalf("RenderBlock = %+v, want a 5.1 to stereo render", render)
	}
	if render.Taps != 2 || render.TrimTargets != 1 || render.Frames != 480 {
		t.Fatalf("RenderBlock = %+v, want two taps and one trimmed target", render)
	}
	if stats := b.Stats(); stats.Renders != 1 {
		t.Fatalf("Stats() = %+v, want one render", stats)
	}
}

func TestOpenPresetRejectsDuplicate(t *testing.T) {
	b := impl.NewFoldBoard(testMatrixLimits())
	openTestPreset(t, b, "5.1", 6, 2)
	if _, err := b.OpenPreset("5.1", 2, 1); !errors.Is(err, impl.ErrPresetExists) {
		t.Fatalf("duplicate open error = %v, want ErrPresetExists", err)
	}
	if view, ok := b.PresetInfo("5.1"); !ok || view.SourceChannels != 6 || view.TargetChannels != 2 {
		t.Fatalf("PresetInfo = %+v/%v, want the original preset", view, ok)
	}
	if stats := b.Stats(); stats.Presets != 1 || stats.Opens != 1 {
		t.Fatalf("Stats() = %+v, want one preset", stats)
	}
}

func TestStageTapRejectsOutOfRangeChannel(t *testing.T) {
	b := impl.NewFoldBoard(testMatrixLimits())
	openTestPreset(t, b, "5.1", 6, 2)
	cases := []struct {
		source int
		target int
	}{
		{6, 0},
		{0, 2},
		{-1, 0},
		{0, -1},
	}
	for _, tc := range cases {
		if _, err := b.StageTap("5.1", tc.source, tc.target, 100000); !errors.Is(err, impl.ErrChannelOutOfRange) {
			t.Fatalf("StageTap(%d,%d) = %v, want ErrChannelOutOfRange", tc.source, tc.target, err)
		}
	}
	if count, ok := b.TapCount("5.1"); !ok || count != 0 {
		t.Fatalf("TapCount = %d/%v, want an empty draft", count, ok)
	}
}

func TestSealPresetRejectsEmptyDraft(t *testing.T) {
	b := impl.NewFoldBoard(testMatrixLimits())
	openTestPreset(t, b, "5.1", 6, 2)
	if _, err := b.SealPreset("5.1"); !errors.Is(err, impl.ErrEmptyDraft) {
		t.Fatalf("SealPreset on an empty draft = %v, want ErrEmptyDraft", err)
	}
	if view, ok := b.PresetInfo("5.1"); !ok || view.Sealed {
		t.Fatalf("PresetInfo = %+v/%v, want the draft untouched", view, ok)
	}
}

func TestRenderBlockRejectsStaleGeneration(t *testing.T) {
	b := impl.NewFoldBoard(testMatrixLimits())
	openTestPreset(t, b, "5.1", 6, 2)
	stageTestTap(t, b, "5.1", 0, 0, 400000)
	sealTestPreset(t, b, "5.1")
	if _, err := b.RenderBlock("5.1", 2, 100); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("RenderBlock at generation 2 = %v, want ErrStaleGeneration", err)
	}
	if _, err := b.RenderBlock("5.1", 0, 100); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("RenderBlock at generation 0 = %v, want ErrStaleGeneration", err)
	}
	if stats := b.Stats(); stats.Renders != 0 {
		t.Fatalf("Stats() = %+v, want no render after stale tokens", stats)
	}
	if render, err := b.RenderBlock("5.1", 1, 100); err != nil || render.Frames != 100 {
		t.Fatalf("RenderBlock at the current generation = %+v/%v, want 100 frames", render, err)
	}
}

func TestStageTapEnforcesTapCap(t *testing.T) {
	limits := testMatrixLimits()
	limits.MaxTaps = 3
	b := impl.NewFoldBoard(limits)
	openTestPreset(t, b, "5.1", 6, 2)
	stageTestTap(t, b, "5.1", 0, 0, 100000)
	stageTestTap(t, b, "5.1", 1, 0, 100000)
	stageTestTap(t, b, "5.1", 2, 1, 100000)
	if _, err := b.StageTap("5.1", 3, 1, 100000); !errors.Is(err, impl.ErrTapLimit) {
		t.Fatalf("tap over the cap error = %v, want ErrTapLimit", err)
	}
	if count, ok := b.TapCount("5.1"); !ok || count != 3 {
		t.Fatalf("TapCount = %d/%v, want three taps", count, ok)
	}
	if _, ok := b.TapInfo("5.1", 3, 1); ok {
		t.Fatal("TapInfo reports the rejected tap")
	}
}

func TestOpenPresetEnforcesPresetCap(t *testing.T) {
	limits := testMatrixLimits()
	limits.MaxPresets = 2
	b := impl.NewFoldBoard(limits)
	openTestPreset(t, b, "a", 6, 2)
	openTestPreset(t, b, "b", 2, 1)
	if _, err := b.OpenPreset("c", 2, 1); !errors.Is(err, impl.ErrPresetCap) {
		t.Fatalf("preset over the cap error = %v, want ErrPresetCap", err)
	}
	if stats := b.Stats(); stats.Presets != 2 || stats.Opens != 2 {
		t.Fatalf("Stats() = %+v, want two presets", stats)
	}
}

func TestExportLedgerRoundTrip(t *testing.T) {
	b := impl.NewFoldBoard(testMatrixLimits())
	openTestPreset(t, b, "5.1", 6, 2)
	openTestPreset(t, b, "7.1", 8, 2)
	stageTestTap(t, b, "5.1", 0, 0, 400000)
	stageTestTap(t, b, "5.1", 1, 0, 600000)
	if _, err := b.SetMasterGain("5.1", 800000); err != nil {
		t.Fatalf("SetMasterGain: %v", err)
	}
	if _, err := b.SetClamp("5.1", 0, 1200000); err != nil {
		t.Fatalf("SetClamp: %v", err)
	}
	sealTestPreset(t, b, "5.1")
	if _, err := b.ReopenPreset("5.1"); err != nil {
		t.Fatalf("ReopenPreset: %v", err)
	}
	stageTestTap(t, b, "5.1", 2, 1, 250000)
	data, err := b.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger: %v", err)
	}
	loaded := impl.NewFoldBoard(testMatrixLimits())
	if err := loaded.LoadLedger(data); err != nil {
		t.Fatalf("LoadLedger: %v", err)
	}
	view, ok := loaded.PresetInfo("5.1")
	if !ok || view.Generation != 2 || view.Sealed || view.Taps != 3 || view.Inherited != 2 {
		t.Fatalf("PresetInfo after load = %+v/%v, want a generation 2 draft with three taps", view, ok)
	}
	if view.MasterGainPPM != 800000 {
		t.Fatalf("master gain after load = %d, want 800000", view.MasterGainPPM)
	}
	tap, ok := loaded.TapInfo("5.1", 0, 0)
	if !ok || !tap.Inherited || tap.GainPPM != 400000 {
		t.Fatalf("inherited tap after load = %+v/%v, want the generation 1 gain", tap, ok)
	}
	if trim, ok := loaded.Trim("5.1", 0); !ok || trim != 1200000 {
		t.Fatalf("Trim after load = %d/%v, want 1200000", trim, ok)
	}
	if clamp, ok := loaded.Clamp("5.1", 0); !ok || clamp != 1200000 {
		t.Fatalf("Clamp after load = %d/%v, want 1200000", clamp, ok)
	}
	if _, ok := loaded.PresetInfo("7.1"); !ok {
		t.Fatal("7.1 missing after load")
	}
	bad := [][]byte{nil, {}, []byte("{"), data[:len(data)/2]}
	for i, payload := range bad {
		if err := loaded.LoadLedger(payload); !errors.Is(err, impl.ErrBadLedger) {
			t.Fatalf("LoadLedger(payload %d) = %v, want ErrBadLedger", i, err)
		}
		if view, ok := loaded.PresetInfo("5.1"); !ok || view.Taps != 3 {
			t.Fatalf("PresetInfo after rejected payload %d = %+v/%v, want the untouched preset", i, view, ok)
		}
	}
}

func TestConcurrentPresetsStageIndependently(t *testing.T) {
	limits := testMatrixLimits()
	limits.MaxPresets = 8
	b := impl.NewFoldBoard(limits)
	ids := []string{"a", "b", "c", "d"}
	gains := []int{100000, 200000, 300000, 400000}
	for _, id := range ids {
		openTestPreset(t, b, id, 6, 2)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(ids))
	for i, id := range ids {
		wg.Add(1)
		go func(index int, preset string) {
			defer wg.Done()
			if _, err := b.StageTap(preset, 0, 0, gains[index]); err != nil {
				errs[index] = err
				return
			}
			if _, err := b.SealPreset(preset); err != nil {
				errs[index] = err
				return
			}
			_, errs[index] = b.RenderBlock(preset, 1, 64)
		}(i, id)
	}
	wg.Wait()
	for i, id := range ids {
		if errs[i] != nil {
			t.Fatalf("preset %q failed: %v", id, errs[i])
		}
		tap, ok := b.TapInfo(id, 0, 0)
		if !ok || tap.GainPPM != gains[i] {
			t.Fatalf("TapInfo(%q) = %+v/%v, want gain %d", id, tap, ok, gains[i])
		}
		if _, ok := b.Trim(id, 0); !ok {
			t.Fatalf("Trim(%q) is missing", id)
		}
	}
	if stats := b.Stats(); stats.Presets != 4 || stats.Renders != 4 {
		t.Fatalf("Stats() = %+v, want four presets and four renders", stats)
	}
}
