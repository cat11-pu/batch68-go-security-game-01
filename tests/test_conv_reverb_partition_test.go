package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch68-go-game-av-04"
)

func reverbConfig() impl.PartitionConfig {
	return impl.PartitionConfig{
		BlockSize:       8,
		HeadPartitions:  2,
		HeadLength:      8,
		TailLength:      24,
		MaxPartitions:   12,
		MaxTaps:         128,
		CrossfadeBlocks: 4,
	}
}

func newReverb(t *testing.T) *impl.ConvReverbPartition {
	t.Helper()
	m, err := impl.NewConvReverbPartition(reverbConfig())
	if err != nil {
		t.Fatalf("NewConvReverbPartition failed: %v", err)
	}
	return m
}

func impulse(n int, version int) impl.ImpulseSpec {
	samples := make([]float64, n)
	for i := range samples {
		samples[i] = 1 / float64(i+1)
	}
	return impl.ImpulseSpec{Samples: samples, Version: version}
}

func block(n int, value float64) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = value
	}
	return out
}

func loadReverb(t *testing.T, m *impl.ConvReverbPartition, spec impl.ImpulseSpec) impl.ConvReport {
	t.Helper()
	report, err := m.LoadImpulse(spec)
	if err != nil {
		t.Fatalf("LoadImpulse(version %d) failed: %v", spec.Version, err)
	}
	return report
}

func TestLoadImpulseBuildsPartitions(t *testing.T) {
	m := newReverb(t)
	report := loadReverb(t, m, impulse(64, 1))
	if report.Version != 1 {
		t.Fatalf("loaded version = %d, want 1", report.Version)
	}
	partitions := m.Partitions()
	if len(partitions) < 2 {
		t.Fatalf("partition count = %d, want a head and at least one tail partition", len(partitions))
	}
	if partitions[0].Start != 0 || partitions[0].Length != 8 {
		t.Fatalf("head partition = %+v, want start 0 and length 8", partitions[0])
	}
	if stats := m.Stats(); stats.Loads != 1 || stats.Blocks != 0 {
		t.Fatalf("stats = %+v, want one load and no blocks", stats)
	}
}

func TestLoadImpulseTruncatesOverMaxTaps(t *testing.T) {
	cfg := reverbConfig()
	cfg.MaxTaps = 32
	m, err := impl.NewConvReverbPartition(cfg)
	if err != nil {
		t.Fatalf("NewConvReverbPartition failed: %v", err)
	}
	report := loadReverb(t, m, impulse(128, 1))
	if report.Truncated <= 0 {
		t.Fatalf("report = %+v, want the tail truncated", report)
	}
	taps := 0
	for _, partition := range m.Partitions() {
		taps += partition.Length
	}
	if taps > 32 {
		t.Fatalf("total taps = %d, want at most 32", taps)
	}
	if stats := m.Stats(); stats.Truncations != 1 {
		t.Fatalf("truncations = %d, want 1", stats.Truncations)
	}
}

func TestLoadRejectsOldVersion(t *testing.T) {
	m := newReverb(t)
	loadReverb(t, m, impulse(32, 2))
	if _, err := m.LoadImpulse(impulse(32, 1)); !errors.Is(err, impl.ErrVersionOrder) {
		t.Fatalf("older impulse version error = %v, want ErrVersionOrder", err)
	}
	if report := m.State(); report.Version != 2 {
		t.Fatalf("active version = %d, want 2", report.Version)
	}
}

func TestProcessBeforeLoad(t *testing.T) {
	m := newReverb(t)
	if _, _, err := m.ProcessBlock(block(8, 0.1)); !errors.Is(err, impl.ErrNoImpulse) {
		t.Fatalf("block before load error = %v, want ErrNoImpulse", err)
	}
}

func TestProcessBlockSizeMismatch(t *testing.T) {
	m := newReverb(t)
	loadReverb(t, m, impulse(32, 1))
	if _, _, err := m.ProcessBlock(block(7, 0.1)); !errors.Is(err, impl.ErrBlockSize) {
		t.Fatalf("short block error = %v, want ErrBlockSize", err)
	}
}

func TestProcessBlockOutputsBlockSize(t *testing.T) {
	m := newReverb(t)
	loadReverb(t, m, impulse(32, 1))
	out, report, err := m.ProcessBlock(block(8, 0.5))
	if err != nil {
		t.Fatalf("ProcessBlock failed: %v", err)
	}
	if len(out) != 8 {
		t.Fatalf("output length = %d, want 8", len(out))
	}
	if report.Outputs != 8 || report.Block != 1 {
		t.Fatalf("report = %+v, want eight outputs on the first block", report)
	}
	if stats := m.Stats(); stats.Blocks != 1 {
		t.Fatalf("blocks = %d, want 1", stats.Blocks)
	}
}

func TestPhaseAdvances(t *testing.T) {
	m := newReverb(t)
	loadReverb(t, m, impulse(32, 1))
	for i := 0; i < 3; i++ {
		if _, _, err := m.ProcessBlock(block(8, 0.2)); err != nil {
			t.Fatalf("block %d failed: %v", i, err)
		}
	}
	if got := m.Phase(); got != 3 {
		t.Fatalf("phase = %d, want 3", got)
	}
}

func TestLoadSecondVersionStartsCrossfade(t *testing.T) {
	m := newReverb(t)
	loadReverb(t, m, impulse(32, 1))
	if _, _, err := m.ProcessBlock(block(8, 0.2)); err != nil {
		t.Fatalf("first block failed: %v", err)
	}
	report := loadReverb(t, m, impulse(48, 2))
	if !report.Crossfading {
		t.Fatalf("report = %+v, want a crossfade towards the new version", report)
	}
	if report.CrossfadeRemaining != 4 {
		t.Fatalf("crossfade remaining = %d, want 4", report.CrossfadeRemaining)
	}
	state := m.State()
	if !state.Crossfading || state.Version != 2 {
		t.Fatalf("state = %+v, want version 2 while crossfading", state)
	}
	if stats := m.Stats(); stats.Crossfades != 1 {
		t.Fatalf("crossfades = %d, want 1", stats.Crossfades)
	}
}

func TestAdvanceCrossfadeReleasesOld(t *testing.T) {
	m := newReverb(t)
	loadReverb(t, m, impulse(32, 1))
	if _, _, err := m.ProcessBlock(block(8, 0.2)); err != nil {
		t.Fatalf("first block failed: %v", err)
	}
	loadReverb(t, m, impulse(48, 2))
	var report impl.ConvReport
	for i := 0; i < 4; i++ {
		got, err := m.AdvanceCrossfade()
		if err != nil {
			t.Fatalf("AdvanceCrossfade %d failed: %v", i, err)
		}
		report = got
	}
	if !report.Released {
		t.Fatalf("report = %+v, want the old version released at the end of the fade", report)
	}
	if state := m.State(); state.Crossfading {
		t.Fatalf("state = %+v, want the crossfade finished", state)
	}
	if stats := m.Stats(); stats.Releases != 1 {
		t.Fatalf("releases = %d, want 1", stats.Releases)
	}
}

func TestReleaseBeforeFenceRejected(t *testing.T) {
	m := newReverb(t)
	loadReverb(t, m, impulse(32, 1))
	if _, _, err := m.ProcessBlock(block(8, 0.2)); err != nil {
		t.Fatalf("first block failed: %v", err)
	}
	loadReverb(t, m, impulse(48, 2))
	if err := m.ReleaseVersion(1); !errors.Is(err, impl.ErrFenceNotPassed) {
		t.Fatalf("early release error = %v, want ErrFenceNotPassed", err)
	}
	if stats := m.Stats(); stats.Releases != 0 {
		t.Fatalf("releases = %d, want none after the rejected call", stats.Releases)
	}
}

func TestUnderrunPadsSilence(t *testing.T) {
	m := newReverb(t)
	loadReverb(t, m, impulse(32, 1))
	if err := m.Underrun(); err != nil {
		t.Fatalf("Underrun failed: %v", err)
	}
	out, report, err := m.ProcessBlock(block(8, 0))
	if err != nil {
		t.Fatalf("ProcessBlock after underrun failed: %v", err)
	}
	if !report.Underrun {
		t.Fatalf("report = %+v, want the underrun flag", report)
	}
	if len(out) != 8 {
		t.Fatalf("output length = %d, want the padded block size", len(out))
	}
	for i, sample := range out {
		if sample != 0 {
			t.Fatalf("sample %d = %v, want padded silence", i, sample)
		}
	}
	if stats := m.Stats(); stats.Underruns != 1 {
		t.Fatalf("underruns = %d, want 1", stats.Underruns)
	}
}

func TestOutputAlignmentStable(t *testing.T) {
	m := newReverb(t)
	loadReverb(t, m, impulse(32, 1))
	if got := m.OutputAlignment(); got != 0 {
		t.Fatalf("alignment = %d, want an aligned head", got)
	}
	if _, _, err := m.ProcessBlock(block(8, 0.2)); err != nil {
		t.Fatalf("first block failed: %v", err)
	}
	loadReverb(t, m, impulse(48, 2))
	if got := m.OutputAlignment(); got != 0 {
		t.Fatalf("alignment after version swap = %d, want 0", got)
	}
}

func TestSnapshotRestoreMatches(t *testing.T) {
	m := newReverb(t)
	loadReverb(t, m, impulse(48, 1))
	if _, _, err := m.ProcessBlock(block(8, 0.3)); err != nil {
		t.Fatalf("first block failed: %v", err)
	}
	loadReverb(t, m, impulse(64, 2))
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored, err := impl.NewConvReverbPartition(reverbConfig())
	if err != nil {
		t.Fatalf("NewConvReverbPartition failed: %v", err)
	}
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got, want := restored.Partitions(), m.Partitions(); !reflect.DeepEqual(got, want) {
		t.Fatalf("restored partitions = %+v, want %+v", got, want)
	}
	if got, want := restored.State(), m.State(); got != want {
		t.Fatalf("restored state = %+v, want %+v", got, want)
	}
	if got, want := restored.Stats(), m.Stats(); got != want {
		t.Fatalf("restored stats = %+v, want %+v", got, want)
	}
	input := block(8, 0.1)
	wantOut, _, wantErr := m.ProcessBlock(input)
	if wantErr != nil {
		t.Fatalf("source block failed: %v", wantErr)
	}
	gotOut, _, gotErr := restored.ProcessBlock(input)
	if gotErr != nil {
		t.Fatalf("restored block failed: %v", gotErr)
	}
	if !reflect.DeepEqual(gotOut, wantOut) {
		t.Fatalf("restored output = %v, want %v", gotOut, wantOut)
	}
}

func TestBlockOutputDeterministic(t *testing.T) {
	first := newReverb(t)
	second := newReverb(t)
	loadReverb(t, first, impulse(48, 1))
	loadReverb(t, second, impulse(48, 1))
	for i := 0; i < 3; i++ {
		input := block(8, 0.1*float64(i+1))
		left, _, leftErr := first.ProcessBlock(input)
		right, _, rightErr := second.ProcessBlock(input)
		if leftErr != nil || rightErr != nil {
			t.Fatalf("block %d errors: %v / %v", i, leftErr, rightErr)
		}
		if !reflect.DeepEqual(left, right) {
			t.Fatalf("block %d diverged: %v vs %v", i, left, right)
		}
	}
	if got, want := second.Stats(), first.Stats(); got != want {
		t.Fatalf("stats diverged: %+v vs %+v", got, want)
	}
}

func TestLoadImpulseRejectsEmpty(t *testing.T) {
	m := newReverb(t)
	if _, err := m.LoadImpulse(impl.ImpulseSpec{Version: 1}); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("empty impulse error = %v, want ErrBadConfig", err)
	}
	if partitions := m.Partitions(); len(partitions) != 0 {
		t.Fatalf("partitions = %+v, want none after the rejected load", partitions)
	}
}
