package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch68-go-game-av-02"
)

func eqConfig() impl.EqConfig {
	return impl.EqConfig{
		SampleRate:        48000,
		MaxSections:       4,
		MorphBlocks:       3,
		MaxPoleRadius:     0.98,
		MaxActiveSections: 3,
		MaxGainDB:         24,
	}
}

func newEq(t *testing.T) *impl.BiquadEqMorph {
	t.Helper()
	m, err := impl.NewBiquadEqMorph(eqConfig())
	if err != nil {
		t.Fatalf("NewBiquadEqMorph failed: %v", err)
	}
	return m
}

func peakSpec(freq, gain, q float64) impl.SectionSpec {
	return impl.SectionSpec{Type: impl.SectionPeak, Frequency: freq, GainDB: gain, Q: q}
}

func addEq(t *testing.T, m *impl.BiquadEqMorph, spec impl.SectionSpec) int {
	t.Helper()
	index, err := m.AddSection(spec)
	if err != nil {
		t.Fatalf("AddSection(%+v) failed: %v", spec, err)
	}
	return index
}

func TestAddSectionAssignsRegistrationOrder(t *testing.T) {
	m := newEq(t)
	first := addEq(t, m, peakSpec(1000, 3, 0.7))
	second := addEq(t, m, peakSpec(4000, -2, 1.2))
	if first != 0 || second != 1 {
		t.Fatalf("registration indices = %d, %d, want 0, 1", first, second)
	}
	if got, want := m.Order(), []int{0, 1}; !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
	sections := m.Sections()
	if len(sections) != 2 {
		t.Fatalf("section count = %d, want 2", len(sections))
	}
	if sections[1].Spec.Frequency != 4000 || sections[1].Spec.GainDB != -2 {
		t.Fatalf("second section = %+v, want the registered 4 kHz cut", sections[1])
	}
}

func TestAddSectionRejectsOverLimit(t *testing.T) {
	cfg := eqConfig()
	cfg.MaxSections = 1
	m, err := impl.NewBiquadEqMorph(cfg)
	if err != nil {
		t.Fatalf("NewBiquadEqMorph failed: %v", err)
	}
	if _, err := m.AddSection(peakSpec(1000, 3, 0.7)); err != nil {
		t.Fatalf("first AddSection failed: %v", err)
	}
	if _, err := m.AddSection(peakSpec(2000, 3, 0.7)); !errors.Is(err, impl.ErrSectionLimit) {
		t.Fatalf("second AddSection error = %v, want ErrSectionLimit", err)
	}
	if sections := m.Sections(); len(sections) != 1 {
		t.Fatalf("section count = %d, want the rejected section not registered", len(sections))
	}
}

func TestUpdateUnknownSection(t *testing.T) {
	m := newEq(t)
	addEq(t, m, peakSpec(1000, 3, 0.7))
	before := m.Stats()
	if _, err := m.UpdateSection(5, peakSpec(2000, 1, 1)); !errors.Is(err, impl.ErrSectionNotFound) {
		t.Fatalf("UpdateSection(5) error = %v, want ErrSectionNotFound", err)
	}
	if after := m.Stats(); after != before {
		t.Fatalf("stats changed from %+v to %+v after a rejected update", before, after)
	}
}

func TestUpdateStartsFullMorph(t *testing.T) {
	m := newEq(t)
	addEq(t, m, peakSpec(1000, 0, 0.7))
	report, err := m.UpdateSection(0, peakSpec(2000, 6, 0.9))
	if err != nil {
		t.Fatalf("UpdateSection failed: %v", err)
	}
	if report.Morphed != 1 || report.Remaining != 3 {
		t.Fatalf("morph report = %+v, want one morphed section with three blocks left", report)
	}
	state, err := m.Section(0)
	if err != nil {
		t.Fatalf("Section(0) failed: %v", err)
	}
	if state.Remaining != 3 {
		t.Fatalf("section remaining = %d, want 3", state.Remaining)
	}
}

func TestAdvanceBlockCountsDown(t *testing.T) {
	m := newEq(t)
	addEq(t, m, peakSpec(1000, 0, 0.7))
	if _, err := m.UpdateSection(0, peakSpec(3000, 6, 0.9)); err != nil {
		t.Fatalf("UpdateSection failed: %v", err)
	}
	for want := 2; want >= 0; want-- {
		if _, err := m.AdvanceBlock(); err != nil {
			t.Fatalf("AdvanceBlock failed: %v", err)
		}
		state, err := m.Section(0)
		if err != nil {
			t.Fatalf("Section(0) failed: %v", err)
		}
		if state.Remaining != want {
			t.Fatalf("remaining = %d, want %d", state.Remaining, want)
		}
	}
	state, err := m.Section(0)
	if err != nil {
		t.Fatalf("Section(0) failed: %v", err)
	}
	if !reflect.DeepEqual(state.Current, state.Target) {
		t.Fatalf("current coefficients = %+v, want the target %+v after the morph", state.Current, state.Target)
	}
}

func TestCoefficientsHoldWithinBlock(t *testing.T) {
	m := newEq(t)
	addEq(t, m, peakSpec(1000, 0, 0.7))
	if _, err := m.UpdateSection(0, peakSpec(2000, 6, 0.9)); err != nil {
		t.Fatalf("UpdateSection failed: %v", err)
	}
	if _, err := m.AdvanceBlock(); err != nil {
		t.Fatalf("AdvanceBlock failed: %v", err)
	}
	before, err := m.Section(0)
	if err != nil {
		t.Fatalf("Section(0) failed: %v", err)
	}
	input := make([]float64, 32)
	for i := range input {
		input[i] = 0.25
	}
	if _, err := m.ProcessBlock(input); err != nil {
		t.Fatalf("first ProcessBlock failed: %v", err)
	}
	if _, err := m.ProcessBlock(input); err != nil {
		t.Fatalf("second ProcessBlock failed: %v", err)
	}
	after, err := m.Section(0)
	if err != nil {
		t.Fatalf("Section(0) failed: %v", err)
	}
	if !reflect.DeepEqual(before.Current, after.Current) {
		t.Fatalf("coefficients changed inside a block: %+v -> %+v", before.Current, after.Current)
	}
	if after.Remaining != before.Remaining {
		t.Fatalf("remaining changed inside a block: %d -> %d", before.Remaining, after.Remaining)
	}
}

func TestPoleRadiusClamped(t *testing.T) {
	m := newEq(t)
	addEq(t, m, peakSpec(100, 0, 0.7))
	report, err := m.UpdateSection(0, peakSpec(100, 24, 0.1))
	if err != nil {
		t.Fatalf("UpdateSection failed: %v", err)
	}
	if report.Clamped != 1 {
		t.Fatalf("clamped count = %d, want 1", report.Clamped)
	}
	state, err := m.Section(0)
	if err != nil {
		t.Fatalf("Section(0) failed: %v", err)
	}
	if !state.Clamped {
		t.Fatalf("section = %+v, want the pole radius clamped", state)
	}
	if state.PoleRadius > 0.98 {
		t.Fatalf("pole radius = %v, want at most the stable limit 0.98", state.PoleRadius)
	}
}

func TestBypassKeepsOrder(t *testing.T) {
	m := newEq(t)
	addEq(t, m, peakSpec(400, 3, 0.7))
	addEq(t, m, peakSpec(1500, -4, 1))
	addEq(t, m, peakSpec(6000, 2, 0.8))
	if err := m.SetBypass(1, true); err != nil {
		t.Fatalf("SetBypass failed: %v", err)
	}
	state, err := m.Section(1)
	if err != nil {
		t.Fatalf("Section(1) failed: %v", err)
	}
	if !state.Bypassed || state.Active {
		t.Fatalf("section 1 = %+v, want an inactive bypassed section", state)
	}
	if got, want := m.Order(), []int{0, 1, 2}; !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
}

func TestActiveCapBypassesLowestGain(t *testing.T) {
	cfg := eqConfig()
	cfg.MaxSections = 5
	cfg.MaxActiveSections = 2
	m, err := impl.NewBiquadEqMorph(cfg)
	if err != nil {
		t.Fatalf("NewBiquadEqMorph failed: %v", err)
	}
	addEq(t, m, peakSpec(400, 6, 0.7))
	addEq(t, m, peakSpec(1500, -9, 0.7))
	addEq(t, m, peakSpec(6000, 3, 0.7))
	active := 0
	bypassedGain := 0.0
	found := false
	for _, state := range m.Sections() {
		if state.Active {
			active++
		}
		if state.Bypassed {
			bypassedGain = state.Spec.GainDB
			found = true
		}
	}
	if active != 2 {
		t.Fatalf("active sections = %d, want 2", active)
	}
	if !found || bypassedGain != -9 {
		t.Fatalf("bypassed gain = %v found=%v, want the lowest gain -9", bypassedGain, found)
	}
	if got, want := m.Order(), []int{0, 1, 2}; !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
}

func TestSampleRateChangeRebuildsChain(t *testing.T) {
	m := newEq(t)
	addEq(t, m, peakSpec(1000, 3, 0.7))
	addEq(t, m, peakSpec(8000, -3, 0.9))
	before := m.ChainInfo()
	report, err := m.SetSampleRate(96000)
	if err != nil {
		t.Fatalf("SetSampleRate failed: %v", err)
	}
	if !report.Rebuild {
		t.Fatalf("report = %+v, want a chain rebuild", report)
	}
	after := m.ChainInfo()
	if after.SampleRate != 96000 {
		t.Fatalf("chain sample rate = %d, want 96000", after.SampleRate)
	}
	if after.Version != before.Version+1 {
		t.Fatalf("chain version = %d, want %d", after.Version, before.Version+1)
	}
	if stats := m.Stats(); stats.Rebuilds != 1 {
		t.Fatalf("rebuilds = %d, want 1", stats.Rebuilds)
	}
}

func TestSampleRateChangeRecomputesCoefficients(t *testing.T) {
	m := newEq(t)
	addEq(t, m, peakSpec(1000, 3, 0.7))
	before, err := m.Section(0)
	if err != nil {
		t.Fatalf("Section(0) failed: %v", err)
	}
	if _, err := m.SetSampleRate(96000); err != nil {
		t.Fatalf("SetSampleRate failed: %v", err)
	}
	after, err := m.Section(0)
	if err != nil {
		t.Fatalf("Section(0) failed: %v", err)
	}
	if after.Target == before.Target {
		t.Fatalf("target coefficients did not change after the sample rate change: %+v", after.Target)
	}
	if after.Current != after.Target {
		t.Fatalf("current coefficients = %+v, want the rebuilt target %+v", after.Current, after.Target)
	}
}

func TestProcessBlockPreservesLength(t *testing.T) {
	m := newEq(t)
	addEq(t, m, peakSpec(1000, 3, 0.7))
	input := make([]float64, 64)
	for i := range input {
		input[i] = float64(i%7) / 7
	}
	out, err := m.ProcessBlock(input)
	if err != nil {
		t.Fatalf("ProcessBlock failed: %v", err)
	}
	if len(out) != len(input) {
		t.Fatalf("output length = %d, want %d", len(out), len(input))
	}
}

func TestSnapshotRestoreMatches(t *testing.T) {
	m := newEq(t)
	addEq(t, m, peakSpec(1000, 3, 0.7))
	addEq(t, m, peakSpec(5000, -2, 1.1))
	if _, err := m.UpdateSection(0, peakSpec(2000, 6, 0.9)); err != nil {
		t.Fatalf("UpdateSection failed: %v", err)
	}
	if _, err := m.AdvanceBlock(); err != nil {
		t.Fatalf("AdvanceBlock failed: %v", err)
	}
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored, err := impl.NewBiquadEqMorph(eqConfig())
	if err != nil {
		t.Fatalf("NewBiquadEqMorph failed: %v", err)
	}
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got, want := restored.Sections(), m.Sections(); !reflect.DeepEqual(got, want) {
		t.Fatalf("restored sections = %+v, want %+v", got, want)
	}
	if got, want := restored.Stats(), m.Stats(); got != want {
		t.Fatalf("restored stats = %+v, want %+v", got, want)
	}
	if got, want := restored.ChainInfo(), m.ChainInfo(); !reflect.DeepEqual(got, want) {
		t.Fatalf("restored chain info = %+v, want %+v", got, want)
	}
}

func TestMorphSequenceDeterministic(t *testing.T) {
	first := newEq(t)
	second := newEq(t)
	for _, m := range []*impl.BiquadEqMorph{first, second} {
		addEq(t, m, peakSpec(1000, 3, 0.7))
		addEq(t, m, peakSpec(5000, -2, 1.1))
		if _, err := m.UpdateSection(0, peakSpec(2500, 6, 0.9)); err != nil {
			t.Fatalf("UpdateSection failed: %v", err)
		}
		for i := 0; i < 3; i++ {
			if _, err := m.AdvanceBlock(); err != nil {
				t.Fatalf("AdvanceBlock failed: %v", err)
			}
		}
	}
	if got, want := second.Sections(), first.Sections(); !reflect.DeepEqual(got, want) {
		t.Fatalf("sections diverged:\n%+v\n%+v", got, want)
	}
	if got, want := second.Stats(), first.Stats(); got != want {
		t.Fatalf("stats diverged: %+v vs %+v", got, want)
	}
}

func TestAddSectionRejectsZeroFrequency(t *testing.T) {
	m := newEq(t)
	if _, err := m.AddSection(peakSpec(0, 3, 0.7)); !errors.Is(err, impl.ErrFrequencyRange) {
		t.Fatalf("zero frequency registration = %v, want ErrFrequencyRange", err)
	}
	if got := m.Order(); len(got) != 0 {
		t.Fatalf("order = %v, want an empty chain", got)
	}
}
