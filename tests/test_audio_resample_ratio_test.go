package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch69-go-game-audio-resample-ratio"
)

func testBridgeLimits() impl.BridgeLimits {
	return impl.BridgeLimits{
		MaxDomains:        8,
		MaxConverters:     8,
		MaxDriftPPM:       1000,
		MaxSlipPerStep:    2,
		MaxComparePerStep: 32,
	}
}

func registerDomain(t *testing.T, b *impl.RateBridge, id string, nominalHz int) impl.DomainView {
	t.Helper()
	view, err := b.RegisterDomain(id, nominalHz)
	if err != nil {
		t.Fatalf("RegisterDomain(%q,%d) failed: %v", id, nominalHz, err)
	}
	return view
}

func bindConverter(t *testing.T, b *impl.RateBridge, id, source, sink string, ratioPPM int) impl.ConverterView {
	t.Helper()
	view, err := b.BindConverter(id, source, sink, ratioPPM)
	if err != nil {
		t.Fatalf("BindConverter(%q,%q,%q,%d) failed: %v", id, source, sink, ratioPPM, err)
	}
	return view
}

func stepConverter(t *testing.T, b *impl.RateBridge, id string, block, inputFrames int) impl.StepView {
	t.Helper()
	view, err := b.StepConverter(id, block, inputFrames)
	if err != nil {
		t.Fatalf("StepConverter(%q,%d,%d) failed: %v", id, block, inputFrames, err)
	}
	return view
}

func settleConverter(t *testing.T, b *impl.RateBridge, id string, block int) impl.StepView {
	t.Helper()
	view, err := b.SettleConverter(id, block)
	if err != nil {
		t.Fatalf("SettleConverter(%q,%d) failed: %v", id, block, err)
	}
	return view
}

func absInt(value int) int {
	if value < 0 {
		return -value
	}
	return value
}

func TestApplyLimitsAdoptsBounds(t *testing.T) {
	b := impl.NewRateBridge(testBridgeLimits())
	want := impl.BridgeLimits{
		MaxDomains:        10,
		MaxConverters:     12,
		MaxDriftPPM:       1500,
		MaxSlipPerStep:    3,
		MaxComparePerStep: 48,
	}
	if err := b.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits failed: %v", err)
	}
	if got := b.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	invalid := want
	invalid.MaxConverters = 0
	if err := b.ApplyLimits(invalid); !errors.Is(err, impl.ErrInvalidLimits) {
		t.Fatalf("ApplyLimits with zero converters = %v, want ErrInvalidLimits", err)
	}
	if got := b.Limits(); got != want {
		t.Fatalf("Limits() after a rejected update = %+v, want %+v", got, want)
	}
	if stats := b.Stats(); stats.Domains != 0 || stats.Converters != 0 || stats.Steps != 0 {
		t.Fatalf("Stats() = %+v, want an empty bridge", stats)
	}
}

func TestRegisterDomainReportsRate(t *testing.T) {
	b := impl.NewRateBridge(testBridgeLimits())
	view := registerDomain(t, b, "dac", 48000)
	if view.DomainID != "dac" || view.NominalHz != 48000 || view.Epoch != 1 {
		t.Fatalf("RegisterDomain = %+v, want dac at 48000 epoch 1", view)
	}
	if view.DriftPPM != 0 || view.AnchoredBlock != 0 || view.Converters != 0 {
		t.Fatalf("RegisterDomain = %+v, want no drift and no converters", view)
	}
	stored, ok := b.DomainInfo("dac")
	if !ok || stored != view {
		t.Fatalf("DomainInfo = %+v/%v, want the registered domain", stored, ok)
	}
	if stats := b.Stats(); stats.Domains != 1 || stats.Registers != 1 {
		t.Fatalf("Stats() = %+v, want one registered domain", stats)
	}
	if _, err := b.RegisterDomain("dac", 44100); !errors.Is(err, impl.ErrDomainExists) {
		t.Fatalf("duplicate RegisterDomain = %v, want ErrDomainExists", err)
	}
	if _, err := b.RegisterDomain("bad", 0); !errors.Is(err, impl.ErrRateInvalid) {
		t.Fatalf("RegisterDomain with zero rate = %v, want ErrRateInvalid", err)
	}
	if _, err := b.RegisterDomain("", 48000); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("RegisterDomain with an empty id = %v, want ErrInvalidArgument", err)
	}
}

func TestBindConverterReportsRatio(t *testing.T) {
	b := impl.NewRateBridge(testBridgeLimits())
	registerDomain(t, b, "src", 44100)
	registerDomain(t, b, "sink", 48000)
	view := bindConverter(t, b, "up", "src", "sink", 1088435)
	if view.ConverterID != "up" || view.SourceDomain != "src" || view.SinkDomain != "sink" {
		t.Fatalf("BindConverter = %+v, want up from src to sink", view)
	}
	if view.BaseRatioPPM != 1088435 || view.Epoch != 1 || view.Pending || view.Slipped != 0 {
		t.Fatalf("BindConverter = %+v, want a clean epoch 1 converter", view)
	}
	stored, ok := b.ConverterInfo("up")
	if !ok || stored != view {
		t.Fatalf("ConverterInfo = %+v/%v, want the bound converter", stored, ok)
	}
	if converter, _ := b.DomainInfo("src"); converter.Converters != 1 {
		t.Fatalf("DomainInfo(src) = %+v, want one converter", converter)
	}
	if _, err := b.BindConverter("up", "src", "sink", 1000000); !errors.Is(err, impl.ErrConverterExists) {
		t.Fatalf("duplicate BindConverter = %v, want ErrConverterExists", err)
	}
	if stats := b.Stats(); stats.Converters != 1 || stats.Binds != 1 {
		t.Fatalf("Stats() = %+v, want one bound converter", stats)
	}
}

func TestStepConverterAtUnityRatio(t *testing.T) {
	b := impl.NewRateBridge(testBridgeLimits())
	registerDomain(t, b, "a", 48000)
	registerDomain(t, b, "b", 48000)
	bindConverter(t, b, "unity", "a", "b", 1000000)
	view := stepConverter(t, b, "unity", 1, 480)
	if view.OutputFrames != 480 || view.InputFrames != 480 || view.RatioPPM != 1000000 {
		t.Fatalf("StepConverter = %+v, want 480 frames at 1000000 ppm", view)
	}
	if view.Block != 1 || view.DriftPPM != 0 || view.Slip != 0 || view.Epoch != 1 {
		t.Fatalf("StepConverter = %+v, want a clean epoch 1 step", view)
	}
	if pending := b.PendingSteps(); pending != 1 {
		t.Fatalf("PendingSteps() = %d, want 1", pending)
	}
	converter, _ := b.ConverterInfo("unity")
	if !converter.Pending {
		t.Fatalf("ConverterInfo = %+v, want a pending step", converter)
	}
	if stats := b.Stats(); stats.Steps != 1 || stats.Pending != 1 {
		t.Fatalf("Stats() = %+v, want one pending step", stats)
	}
}

func TestSettleConverterCommitsSlip(t *testing.T) {
	b := impl.NewRateBridge(testBridgeLimits())
	registerDomain(t, b, "src", 48000)
	registerDomain(t, b, "sink", 48000)
	bindConverter(t, b, "unity", "src", "sink", 1000000)
	if _, err := b.MeasureDrift("src", 500); err != nil {
		t.Fatalf("MeasureDrift failed: %v", err)
	}
	step := stepConverter(t, b, "unity", 1, 480)
	if step.DriftPPM != 500 {
		t.Fatalf("StepConverter = %+v, want the measured 500 ppm drift", step)
	}
	settled := settleConverter(t, b, "unity", 2)
	if settled.Block != 2 || settled.OutputFrames != step.OutputFrames {
		t.Fatalf("SettleConverter = %+v, want the pending step committed at block 2", settled)
	}
	converter, _ := b.ConverterInfo("unity")
	if converter.Pending || converter.Slipped != int64(absInt(step.Slip)) {
		t.Fatalf("ConverterInfo = %+v, want the slip ledger updated once", converter)
	}
	if pending := b.PendingSteps(); pending != 0 {
		t.Fatalf("PendingSteps() = %d, want 0", pending)
	}
	if stats := b.Stats(); stats.Settles != 1 || stats.Slips != int64(absInt(step.Slip)) {
		t.Fatalf("Stats() = %+v, want one settled step", stats)
	}
	if _, err := b.SettleConverter("unity", 3); !errors.Is(err, impl.ErrStepMissing) {
		t.Fatalf("second SettleConverter = %v, want ErrStepMissing", err)
	}
}

func TestStepAtUpsampleRatio(t *testing.T) {
	b := impl.NewRateBridge(testBridgeLimits())
	registerDomain(t, b, "src", 24000)
	registerDomain(t, b, "sink", 48000)
	bindConverter(t, b, "double", "src", "sink", 2000000)
	view := stepConverter(t, b, "double", 1, 240)
	if view.OutputFrames != 480 || view.RatioPPM != 2000000 || view.Slip != 0 {
		t.Fatalf("StepConverter = %+v, want 480 frames at 2000000 ppm", view)
	}
	if converter, _ := b.ConverterInfo("double"); !converter.Pending {
		t.Fatalf("ConverterInfo = %+v, want a pending step", converter)
	}
}

func TestAnchorDomainResetsDrift(t *testing.T) {
	b := impl.NewRateBridge(testBridgeLimits())
	registerDomain(t, b, "src", 48000)
	registerDomain(t, b, "sink", 48000)
	bindConverter(t, b, "unity", "src", "sink", 1000000)
	if _, err := b.MeasureDrift("src", 300); err != nil {
		t.Fatalf("MeasureDrift failed: %v", err)
	}
	stepConverter(t, b, "unity", 1, 480)
	view, err := b.AnchorDomain("src", 5)
	if err != nil {
		t.Fatalf("AnchorDomain failed: %v", err)
	}
	if view.DriftPPM != 0 || view.AnchoredBlock != 5 {
		t.Fatalf("AnchorDomain = %+v, want zero drift anchored at block 5", view)
	}
	if pending := b.PendingSteps(); pending != 0 {
		t.Fatalf("PendingSteps() = %d, want 0 after anchoring", pending)
	}
	if stats := b.Stats(); stats.Anchors != 1 {
		t.Fatalf("Stats() = %+v, want one anchor", stats)
	}
	next := stepConverter(t, b, "unity", 6, 480)
	if next.DriftPPM != 0 || next.Block != 6 {
		t.Fatalf("StepConverter after anchoring = %+v, want a clean step at block 6", next)
	}
}

func TestBindRejectsCycleAndUnknown(t *testing.T) {
	b := impl.NewRateBridge(testBridgeLimits())
	registerDomain(t, b, "a", 48000)
	registerDomain(t, b, "b", 48000)
	bindConverter(t, b, "ab", "a", "b", 1000000)
	if _, err := b.BindConverter("ba", "b", "a", 1000000); !errors.Is(err, impl.ErrConverterCycle) {
		t.Fatalf("back edge = %v, want ErrConverterCycle", err)
	}
	if _, err := b.BindConverter("self", "a", "a", 1000000); !errors.Is(err, impl.ErrConverterCycle) {
		t.Fatalf("self edge = %v, want ErrConverterCycle", err)
	}
	if _, err := b.BindConverter("ghost", "missing", "b", 1000000); !errors.Is(err, impl.ErrDomainMissing) {
		t.Fatalf("unknown source domain = %v, want ErrDomainMissing", err)
	}
	if _, err := b.BindConverter("ab", "a", "b", 4000001); !errors.Is(err, impl.ErrConverterExists) {
		t.Fatalf("duplicate converter = %v, want ErrConverterExists", err)
	}
	if stats := b.Stats(); stats.Converters != 1 {
		t.Fatalf("Stats() = %+v, want only the ab converter", stats)
	}
}

func TestStepRejectsSecondPendingAndRewind(t *testing.T) {
	b := impl.NewRateBridge(testBridgeLimits())
	registerDomain(t, b, "src", 48000)
	registerDomain(t, b, "sink", 48000)
	bindConverter(t, b, "unity", "src", "sink", 1000000)
	stepConverter(t, b, "unity", 1, 480)
	if _, err := b.StepConverter("unity", 2, 480); !errors.Is(err, impl.ErrStepPending) {
		t.Fatalf("second StepConverter = %v, want ErrStepPending", err)
	}
	settleConverter(t, b, "unity", 2)
	if _, err := b.StepConverter("unity", 1, 480); !errors.Is(err, impl.ErrBlockRewind) {
		t.Fatalf("StepConverter with a rewound block = %v, want ErrBlockRewind", err)
	}
	if _, err := b.StepConverter("unity", 3, 0); !errors.Is(err, impl.ErrFramesInvalid) {
		t.Fatalf("StepConverter with zero frames = %v, want ErrFramesInvalid", err)
	}
	if pending := b.PendingSteps(); pending != 0 {
		t.Fatalf("PendingSteps() = %d, want 0 after rejected steps", pending)
	}
}

func TestMeasureDriftOutOfRange(t *testing.T) {
	b := impl.NewRateBridge(testBridgeLimits())
	registerDomain(t, b, "src", 48000)
	if _, err := b.MeasureDrift("src", testBridgeLimits().MaxDriftPPM+1); !errors.Is(err, impl.ErrDriftOutOfRange) {
		t.Fatalf("MeasureDrift over the bound = %v, want ErrDriftOutOfRange", err)
	}
	if _, err := b.MeasureDrift("src", -testBridgeLimits().MaxDriftPPM-1); !errors.Is(err, impl.ErrDriftOutOfRange) {
		t.Fatalf("MeasureDrift under the bound = %v, want ErrDriftOutOfRange", err)
	}
	view, _ := b.DomainInfo("src")
	if view.DriftPPM != 0 {
		t.Fatalf("DomainInfo = %+v, want the drift left at zero", view)
	}
	if stats := b.Stats(); stats.Drifts != 0 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want two rejected measurements", stats)
	}
}

func TestRetireDomainRejectsAttachedConverters(t *testing.T) {
	b := impl.NewRateBridge(testBridgeLimits())
	registerDomain(t, b, "src", 48000)
	registerDomain(t, b, "sink", 48000)
	bindConverter(t, b, "unity", "src", "sink", 1000000)
	if err := b.RetireDomain("src"); !errors.Is(err, impl.ErrDomainBusy) {
		t.Fatalf("RetireDomain of the source = %v, want ErrDomainBusy", err)
	}
	if err := b.RetireDomain("sink"); !errors.Is(err, impl.ErrDomainBusy) {
		t.Fatalf("RetireDomain of the sink = %v, want ErrDomainBusy", err)
	}
	if _, err := b.UnbindConverter("unity"); err != nil {
		t.Fatalf("UnbindConverter failed: %v", err)
	}
	if err := b.RetireDomain("src"); err != nil {
		t.Fatalf("RetireDomain after unbinding failed: %v", err)
	}
	if _, ok := b.ConverterInfo("unity"); ok {
		t.Fatalf("ConverterInfo = true after unbinding, want false")
	}
	if err := b.RetireDomain("ghost"); !errors.Is(err, impl.ErrDomainMissing) {
		t.Fatalf("RetireDomain on an unknown domain = %v, want ErrDomainMissing", err)
	}
}

func TestDomainCapacityQuota(t *testing.T) {
	limits := testBridgeLimits()
	limits.MaxDomains = 2
	b := impl.NewRateBridge(limits)
	registerDomain(t, b, "a", 44100)
	registerDomain(t, b, "b", 48000)
	if _, err := b.RegisterDomain("c", 96000); !errors.Is(err, impl.ErrDomainCapacity) {
		t.Fatalf("RegisterDomain over capacity = %v, want ErrDomainCapacity", err)
	}
	domains := b.ListDomains()
	if len(domains) != 2 || domains[0].DomainID != "a" || domains[1].DomainID != "b" {
		t.Fatalf("ListDomains() = %+v, want a then b", domains)
	}
	if stats := b.Stats(); stats.Domains != 2 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want two domains and one rejection", stats)
	}
}

func TestRatioRangeQuota(t *testing.T) {
	b := impl.NewRateBridge(testBridgeLimits())
	registerDomain(t, b, "a", 48000)
	registerDomain(t, b, "b", 48000)
	bindConverter(t, b, "unity", "a", "b", 1000000)
	if _, err := b.SetRatio("unity", 99999); !errors.Is(err, impl.ErrRatioOutOfRange) {
		t.Fatalf("SetRatio under the range = %v, want ErrRatioOutOfRange", err)
	}
	if _, err := b.SetRatio("unity", 4000001); !errors.Is(err, impl.ErrRatioOutOfRange) {
		t.Fatalf("SetRatio over the range = %v, want ErrRatioOutOfRange", err)
	}
	view, err := b.SetRatio("unity", 960000)
	if err != nil {
		t.Fatalf("SetRatio failed: %v", err)
	}
	if view.BaseRatioPPM != 960000 {
		t.Fatalf("SetRatio = %+v, want 960000 ppm", view)
	}
	if _, err := b.BindConverter("bad", "a", "b", 4000001); !errors.Is(err, impl.ErrRatioOutOfRange) {
		t.Fatalf("BindConverter over the range = %v, want ErrRatioOutOfRange", err)
	}
	if stats := b.Stats(); stats.Converters != 1 {
		t.Fatalf("Stats() = %+v, want the rejected converter absent", stats)
	}
}

func TestFreezeThawRatioBookRestoresPending(t *testing.T) {
	b := impl.NewRateBridge(testBridgeLimits())
	registerDomain(t, b, "src", 44100)
	registerDomain(t, b, "sink", 48000)
	bindConverter(t, b, "up", "src", "sink", 1088435)
	if _, err := b.MeasureDrift("src", 300); err != nil {
		t.Fatalf("MeasureDrift failed: %v", err)
	}
	step := stepConverter(t, b, "up", 1, 441)
	data, err := b.FreezeRatioBook()
	if err != nil {
		t.Fatalf("FreezeRatioBook failed: %v", err)
	}
	restored := impl.NewRateBridge(testBridgeLimits())
	if err := restored.ThawRatioBook(data); err != nil {
		t.Fatalf("ThawRatioBook failed: %v", err)
	}
	domain, ok := restored.DomainInfo("src")
	if !ok || domain.DriftPPM != 300 || domain.Epoch != 1 {
		t.Fatalf("restored domain = %+v/%v, want 300 ppm drift at epoch 1", domain, ok)
	}
	converter, ok := restored.ConverterInfo("up")
	if !ok || !converter.Pending || converter.BaseRatioPPM != 1088435 {
		t.Fatalf("restored converter = %+v/%v, want the pending step", converter, ok)
	}
	if pending := restored.PendingSteps(); pending != 1 {
		t.Fatalf("PendingSteps() = %d, want 1", pending)
	}
	bad := [][]byte{nil, {}, []byte("{"), []byte(`{"converters":`)}
	for i, payload := range bad {
		if err := restored.ThawRatioBook(payload); !errors.Is(err, impl.ErrBadRatioBook) {
			t.Fatalf("ThawRatioBook(payload %d) = %v, want ErrBadRatioBook", i, err)
		}
	}
	if pending := restored.PendingSteps(); pending != 1 {
		t.Fatalf("PendingSteps() after rejected books = %d, want 1", pending)
	}
	settled := settleConverter(t, restored, "up", 2)
	if settled.ConverterID != "up" || settled.OutputFrames != step.OutputFrames {
		t.Fatalf("SettleConverter after thaw = %+v, want the restored step", settled)
	}
	converter, _ = restored.ConverterInfo("up")
	if converter.Pending || converter.Slipped != int64(absInt(settled.Slip)) {
		t.Fatalf("ConverterInfo after thaw = %+v, want the slip committed", converter)
	}
	if stats := restored.Stats(); stats.Settles != 1 {
		t.Fatalf("Stats() = %+v, want one settle after thaw", stats)
	}
}

func TestAdvanceEpochRejectsStalePending(t *testing.T) {
	b := impl.NewRateBridge(testBridgeLimits())
	registerDomain(t, b, "src", 48000)
	registerDomain(t, b, "sink", 48000)
	bindConverter(t, b, "unity", "src", "sink", 1000000)
	stepConverter(t, b, "unity", 1, 480)
	view, err := b.AdvanceEpoch("src", 2)
	if err != nil {
		t.Fatalf("AdvanceEpoch failed: %v", err)
	}
	if view.Epoch != 2 {
		t.Fatalf("AdvanceEpoch = %+v, want epoch 2", view)
	}
	if _, err := b.AdvanceEpoch("src", 2); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("AdvanceEpoch to the same epoch = %v, want ErrEpochStale", err)
	}
	if pending := b.PendingSteps(); pending != 1 {
		t.Fatalf("PendingSteps() = %d, want the stale step still recorded", pending)
	}
	if _, err := b.SettleConverter("unity", 2); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("SettleConverter after the epoch change = %v, want ErrEpochStale", err)
	}
	if pending := b.PendingSteps(); pending != 0 {
		t.Fatalf("PendingSteps() = %d, want the stale step discarded", pending)
	}
	if stats := b.Stats(); stats.Epochs != 1 || stats.Settles != 0 {
		t.Fatalf("Stats() = %+v, want one epoch change without settles", stats)
	}
}

func TestConcurrentStepsOnDistinctConverters(t *testing.T) {
	b := impl.NewRateBridge(testBridgeLimits())
	registerDomain(t, b, "src", 48000)
	sinks := []string{"s1", "s2", "s3", "s4"}
	errs := make([]error, len(sinks))
	for _, sink := range sinks {
		registerDomain(t, b, sink, 48000)
		bindConverter(t, b, "c"+sink, "src", sink, 1000000)
	}
	var wg sync.WaitGroup
	for i, sink := range sinks {
		wg.Add(1)
		go func(index int, sinkDomain string) {
			defer wg.Done()
			_, errs[index] = b.StepConverter("c"+sinkDomain, 1, 480)
		}(i, sink)
	}
	wg.Wait()
	for i, sink := range sinks {
		if errs[i] != nil {
			t.Fatalf("StepConverter(c%s) failed: %v", sink, errs[i])
		}
		converter, _ := b.ConverterInfo("c" + sink)
		if !converter.Pending {
			t.Fatalf("ConverterInfo(c%s) = %+v, want a pending step", sink, converter)
		}
	}
	if pending := b.PendingSteps(); pending != len(sinks) {
		t.Fatalf("PendingSteps() = %d, want %d", pending, len(sinks))
	}
	if stats := b.Stats(); stats.Steps != int64(len(sinks)) {
		t.Fatalf("Stats() = %+v, want %d steps", stats, len(sinks))
	}
}
