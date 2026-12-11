package task

import (
	"errors"
	"math"
	"testing"

	impl "gsb/batch69-go-game-shadow-cascade-viewport"
)

func testFieldConfig() impl.FieldConfig {
	return impl.FieldConfig{
		MaxProbes:         4,
		MaxChunks:         6,
		MaxCoeffBudget:    16,
		MaxBand:           2,
		MaxComparePerPass: 64,
	}
}

func registerTestProbe(t *testing.T, f *impl.ProbeField, id string, chunks, band int) impl.ProbeView {
	t.Helper()
	view, err := f.RegisterProbe(id, chunks, band)
	if err != nil {
		t.Fatalf("RegisterProbe(%q,%d,%d): %v", id, chunks, band, err)
	}
	return view
}

func bindTestChunk(t *testing.T, f *impl.ProbeField, id string, chunk, band int) impl.ChunkView {
	t.Helper()
	view, err := f.BindChunk(id, chunk, band)
	if err != nil {
		t.Fatalf("BindChunk(%q,%d,%d): %v", id, chunk, band, err)
	}
	return view
}

func accumulateTestBasis(t *testing.T, f *impl.ProbeField, id string, chunk int, generation uint64, band int, value float64) impl.ChunkView {
	t.Helper()
	view, err := f.AccumulateBasis(id, chunk, generation, band, value)
	if err != nil {
		t.Fatalf("AccumulateBasis(%q,%d,%d,%d,%v): %v", id, chunk, generation, band, value, err)
	}
	return view
}

func TestApplyLimitsAdoptsProbeBounds(t *testing.T) {
	f := impl.NewProbeField(testFieldConfig())
	want := impl.FieldConfig{
		MaxProbes:         6,
		MaxChunks:         8,
		MaxCoeffBudget:    24,
		MaxBand:           3,
		MaxComparePerPass: 128,
	}
	if err := f.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := f.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	if used, total := f.BudgetUsage(); used != 0 || total != 0 {
		t.Fatalf("BudgetUsage = %d/%d, want an empty field", used, total)
	}
	if stats := f.Stats(); stats.Probes != 0 || stats.Accumulates != 0 || stats.Trims != 0 {
		t.Fatalf("Stats() = %+v, want an empty field", stats)
	}
}

func TestApplyLimitsRejectsInvalidBounds(t *testing.T) {
	f := impl.NewProbeField(testFieldConfig())
	bad := testFieldConfig()
	bad.MaxBand = 0
	if err := f.ApplyLimits(bad); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyLimits with a zero band ceiling = %v, want ErrInvalidArgument", err)
	}
	if got := f.Limits(); got != testFieldConfig() {
		t.Fatalf("Limits() = %+v, want the original bounds", got)
	}
}

func TestRegisterProbeReportsBandState(t *testing.T) {
	f := impl.NewProbeField(testFieldConfig())
	view := registerTestProbe(t, f, "probe-a", 3, 2)
	if view.ProbeID != "probe-a" || view.Chunks != 3 || view.Band != 2 || view.Generation != 1 {
		t.Fatalf("RegisterProbe = %+v, want a three-chunk probe at band 2 generation 1", view)
	}
	if view.Budget != testFieldConfig().MaxCoeffBudget || view.Coefficients != 0 || view.Overflowed != 0 || view.Sealed != 0 {
		t.Fatalf("RegisterProbe = %+v, want a fresh budget with no coefficients", view)
	}
	stored, ok := f.ProbeInfo("probe-a")
	if !ok || stored != view {
		t.Fatalf("ProbeInfo = %+v/%v, want the registered probe", stored, ok)
	}
	if stats := f.Stats(); stats.Probes != 1 || stats.Registers != 1 {
		t.Fatalf("Stats() = %+v, want one registered probe", stats)
	}
}

func TestRegisterProbeRejectsInvalidArguments(t *testing.T) {
	f := impl.NewProbeField(testFieldConfig())
	if _, err := f.RegisterProbe("", 1, 1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty probe id error = %v, want ErrInvalidArgument", err)
	}
	if _, err := f.RegisterProbe("no-chunks", 0, 1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero chunk count error = %v, want ErrInvalidArgument", err)
	}
	if _, err := f.RegisterProbe("too-many-chunks", 7, 1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("chunk count above the maximum = %v, want ErrInvalidArgument", err)
	}
	if _, err := f.RegisterProbe("too-many-bands", 1, 3); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("band above the ceiling = %v, want ErrInvalidArgument", err)
	}
	if stats := f.Stats(); stats.Probes != 0 {
		t.Fatalf("Stats() = %+v, want no registered probe", stats)
	}
}

func TestBindChunkReportsBasisBlock(t *testing.T) {
	f := impl.NewProbeField(testFieldConfig())
	registerTestProbe(t, f, "probe-a", 2, 2)
	view := bindTestChunk(t, f, "probe-a", 0, 2)
	if view.ProbeID != "probe-a" || view.Index != 0 || view.Band != 2 || view.Generation != 1 {
		t.Fatalf("BindChunk = %+v, want chunk 0 at band 2 generation 1", view)
	}
	if view.Coefficients != 0 || view.Energy != 0 || view.Trimmed != 0 || view.Sealed {
		t.Fatalf("BindChunk = %+v, want an empty unsealed chunk", view)
	}
	stored, ok := f.ChunkInfo("probe-a", 0)
	if !ok || stored != view {
		t.Fatalf("ChunkInfo = %+v/%v, want the bound chunk", stored, ok)
	}
	if chunks, err := f.Chunks("probe-a"); err != nil || len(chunks) != 1 {
		t.Fatalf("Chunks = %d/%v, want one bound chunk", len(chunks), err)
	}
	if stats := f.Stats(); stats.Binds != 1 || stats.Chunks != 1 {
		t.Fatalf("Stats() = %+v, want one bound chunk", stats)
	}
}

func TestAccumulateBasisAddsContribution(t *testing.T) {
	f := impl.NewProbeField(testFieldConfig())
	registerTestProbe(t, f, "probe-a", 2, 2)
	bindTestChunk(t, f, "probe-a", 0, 2)
	accumulateTestBasis(t, f, "probe-a", 0, 1, 0, 0.5)
	view := accumulateTestBasis(t, f, "probe-a", 0, 1, 0, 0.25)
	if view.Coefficients != 2 || math.Abs(view.Energy-0.75) > 1e-9 {
		t.Fatalf("AccumulateBasis = %+v, want two coefficients with energy 0.75", view)
	}
	coeff, ok := f.CoefficientAt("probe-a", 0, 0)
	if !ok || math.Abs(coeff-0.75) > 1e-9 {
		t.Fatalf("CoefficientAt = %v/%v, want the accumulated 0.75", coeff, ok)
	}
	info, ok := f.ProbeInfo("probe-a")
	if !ok || info.Coefficients != 2 {
		t.Fatalf("ProbeInfo = %+v/%v, want two coefficients", info, ok)
	}
	if stats := f.Stats(); stats.Accumulates != 2 {
		t.Fatalf("Stats() = %+v, want two accumulations", stats)
	}
}

func TestAccumulateBasisRejectsStaleGeneration(t *testing.T) {
	f := impl.NewProbeField(testFieldConfig())
	registerTestProbe(t, f, "probe-a", 2, 2)
	bindTestChunk(t, f, "probe-a", 0, 2)
	if _, err := f.AccumulateBasis("probe-a", 0, 2, 0, 0.5); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("AccumulateBasis with a future generation = %v, want ErrStaleGeneration", err)
	}
	view, ok := f.ChunkInfo("probe-a", 0)
	if !ok || view.Coefficients != 0 {
		t.Fatalf("ChunkInfo = %+v/%v, want the rejected contribution absent", view, ok)
	}
	if stats := f.Stats(); stats.Accumulates != 0 {
		t.Fatalf("Stats() = %+v, want no accepted accumulation", stats)
	}
}

func TestSealChunkMarksGeneration(t *testing.T) {
	f := impl.NewProbeField(testFieldConfig())
	registerTestProbe(t, f, "probe-a", 2, 2)
	bindTestChunk(t, f, "probe-a", 0, 2)
	accumulateTestBasis(t, f, "probe-a", 0, 1, 0, 0.5)
	accumulateTestBasis(t, f, "probe-a", 0, 1, 1, 0.25)
	sealed, err := f.SealChunk("probe-a", 0, 1)
	if err != nil {
		t.Fatalf("SealChunk: %v", err)
	}
	if !sealed.Sealed || sealed.Generation != 1 || sealed.Coefficients != 2 {
		t.Fatalf("SealChunk = %+v, want two coefficients sealed at generation 1", sealed)
	}
	info, ok := f.ProbeInfo("probe-a")
	if !ok || info.Sealed != 1 {
		t.Fatalf("ProbeInfo = %+v/%v, want one sealed chunk", info, ok)
	}
	if _, err := f.SealChunk("probe-a", 0, 2); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("SealChunk with a future generation = %v, want ErrStaleGeneration", err)
	}
	if stats := f.Stats(); stats.Seals != 1 {
		t.Fatalf("Stats() = %+v, want one seal", stats)
	}
}
