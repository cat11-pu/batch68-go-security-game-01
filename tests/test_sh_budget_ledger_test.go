package task

import (
	"errors"
	"math"
	"sync"
	"testing"

	impl "gsb/batch69-go-game-shadow-cascade-viewport"
)

func TestBindChunkRejectsDuplicateAndUnknownProbe(t *testing.T) {
	f := impl.NewProbeField(testFieldConfig())
	registerTestProbe(t, f, "probe-a", 2, 2)
	bindTestChunk(t, f, "probe-a", 0, 2)
	if _, err := f.BindChunk("probe-a", 0, 1); !errors.Is(err, impl.ErrChunkExists) {
		t.Fatalf("duplicate BindChunk = %v, want ErrChunkExists", err)
	}
	if _, err := f.BindChunk("ghost", 0, 1); !errors.Is(err, impl.ErrProbeMissing) {
		t.Fatalf("BindChunk for an unknown probe = %v, want ErrProbeMissing", err)
	}
	chunks, err := f.Chunks("probe-a")
	if err != nil || len(chunks) != 1 || chunks[0].Band != 2 {
		t.Fatalf("Chunks = %+v/%v, want the original chunk untouched", chunks, err)
	}
}

func TestAccumulateBasisRejectsUnknownChunkAndBandOutOfRange(t *testing.T) {
	f := impl.NewProbeField(testFieldConfig())
	registerTestProbe(t, f, "probe-a", 2, 2)
	bindTestChunk(t, f, "probe-a", 0, 2)
	if _, err := f.AccumulateBasis("probe-a", 4, 1, 0, 0.5); !errors.Is(err, impl.ErrChunkMissing) {
		t.Fatalf("AccumulateBasis on an unbound chunk = %v, want ErrChunkMissing", err)
	}
	if _, err := f.AccumulateBasis("probe-a", 0, 1, 3, 0.5); !errors.Is(err, impl.ErrBandOutOfRange) {
		t.Fatalf("AccumulateBasis above the probe band = %v, want ErrBandOutOfRange", err)
	}
	bindTestChunk(t, f, "probe-a", 1, 1)
	if _, err := f.AccumulateBasis("probe-a", 1, 1, 2, 0.5); !errors.Is(err, impl.ErrBandOutOfRange) {
		t.Fatalf("AccumulateBasis above the chunk band = %v, want ErrBandOutOfRange", err)
	}
	if info, ok := f.ProbeInfo("probe-a"); !ok || info.Coefficients != 0 {
		t.Fatalf("ProbeInfo = %+v/%v, want no coefficients", info, ok)
	}
}

func TestTrimOverflowClipsToBudget(t *testing.T) {
	f := impl.NewProbeField(testFieldConfig())
	registerTestProbe(t, f, "probe-a", 2, 2)
	bindTestChunk(t, f, "probe-a", 0, 2)
	accumulateTestBasis(t, f, "probe-a", 0, 1, 0, 0.5)
	accumulateTestBasis(t, f, "probe-a", 0, 1, 0, 0.25)
	accumulateTestBasis(t, f, "probe-a", 0, 1, 1, 0.125)
	info, err := f.SetCoefficientBudget("probe-a", 2)
	if err != nil {
		t.Fatalf("SetCoefficientBudget: %v", err)
	}
	if info.Budget != 2 || info.Coefficients != 3 || info.Overflowed != 1 {
		t.Fatalf("SetCoefficientBudget = %+v, want three coefficients against a budget of two", info)
	}
	if pending, ok := f.OverflowPending("probe-a"); !ok || pending != 1 {
		t.Fatalf("OverflowPending = %d/%v, want one pending row", pending, ok)
	}
	trimmed, err := f.TrimOverflow("probe-a", 0)
	if err != nil {
		t.Fatalf("TrimOverflow: %v", err)
	}
	if trimmed.Trimmed != 1 || trimmed.Remaining != 2 || trimmed.Budget != 2 {
		t.Fatalf("TrimOverflow = %+v, want one clipped row leaving two", trimmed)
	}
	after, ok := f.ProbeInfo("probe-a")
	if !ok || after.Coefficients != 2 || after.Overflowed != 0 {
		t.Fatalf("ProbeInfo = %+v/%v, want the probe back inside its budget", after, ok)
	}
	chunk, ok := f.ChunkInfo("probe-a", 0)
	if !ok || chunk.Trimmed != 1 || chunk.Coefficients != 2 {
		t.Fatalf("ChunkInfo = %+v/%v, want one trimmed row", chunk, ok)
	}
	if stats := f.Stats(); stats.Trims != 1 {
		t.Fatalf("Stats() = %+v, want one trim", stats)
	}
}

func TestSetCoefficientBudgetRejectsOutOfRange(t *testing.T) {
	f := impl.NewProbeField(testFieldConfig())
	registerTestProbe(t, f, "probe-a", 1, 1)
	if _, err := f.SetCoefficientBudget("probe-a", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero coefficient budget = %v, want ErrInvalidArgument", err)
	}
	if _, err := f.SetCoefficientBudget("probe-a", testFieldConfig().MaxCoeffBudget+1); !errors.Is(err, impl.ErrCoeffBudget) {
		t.Fatalf("coefficient budget above the ceiling = %v, want ErrCoeffBudget", err)
	}
	info, ok := f.ProbeInfo("probe-a")
	if !ok || info.Budget != testFieldConfig().MaxCoeffBudget {
		t.Fatalf("ProbeInfo = %+v/%v, want the original budget", info, ok)
	}
}

func TestProbeCapacityBudgetRejectsNewProbe(t *testing.T) {
	cfg := testFieldConfig()
	cfg.MaxProbes = 2
	f := impl.NewProbeField(cfg)
	registerTestProbe(t, f, "probe-a", 1, 1)
	registerTestProbe(t, f, "probe-b", 1, 1)
	if _, err := f.RegisterProbe("probe-c", 1, 1); !errors.Is(err, impl.ErrProbeCap) {
		t.Fatalf("RegisterProbe beyond the probe capacity = %v, want ErrProbeCap", err)
	}
	if stats := f.Stats(); stats.Probes != 2 {
		t.Fatalf("Stats() = %+v, want two probes", stats)
	}
	if _, ok := f.ProbeInfo("probe-c"); ok {
		t.Fatalf("ProbeInfo reported a probe that must have been rejected")
	}
}

func TestAdvanceGenerationInvalidatesChunkCoeffs(t *testing.T) {
	f := impl.NewProbeField(testFieldConfig())
	registerTestProbe(t, f, "probe-a", 1, 2)
	bindTestChunk(t, f, "probe-a", 0, 2)
	accumulateTestBasis(t, f, "probe-a", 0, 1, 0, 0.5)
	if _, err := f.SealChunk("probe-a", 0, 1); err != nil {
		t.Fatalf("SealChunk: %v", err)
	}
	info, err := f.AdvanceGeneration("probe-a", 2)
	if err != nil {
		t.Fatalf("AdvanceGeneration: %v", err)
	}
	if info.Generation != 2 || info.Coefficients != 0 || info.Sealed != 0 || info.Overflowed != 0 {
		t.Fatalf("AdvanceGeneration = %+v, want generation 2 without coefficients", info)
	}
	chunk, ok := f.ChunkInfo("probe-a", 0)
	if !ok || chunk.Generation != 2 || chunk.Coefficients != 0 || chunk.Sealed {
		t.Fatalf("ChunkInfo = %+v/%v, want the chunk re-armed at generation 2", chunk, ok)
	}
	if _, err := f.AccumulateBasis("probe-a", 0, 1, 0, 0.5); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("old-generation accumulation = %v, want ErrStaleGeneration", err)
	}
	view := accumulateTestBasis(t, f, "probe-a", 0, 2, 0, 0.25)
	if view.Coefficients != 1 || math.Abs(view.Energy-0.25) > 1e-9 {
		t.Fatalf("AccumulateBasis at generation 2 = %+v, want one fresh coefficient", view)
	}
}

func TestExportStateRestoresBudgetsAndOverflow(t *testing.T) {
	f := impl.NewProbeField(testFieldConfig())
	registerTestProbe(t, f, "probe-a", 2, 2)
	bindTestChunk(t, f, "probe-a", 0, 2)
	accumulateTestBasis(t, f, "probe-a", 0, 1, 0, 0.5)
	accumulateTestBasis(t, f, "probe-a", 0, 1, 0, 0.25)
	accumulateTestBasis(t, f, "probe-a", 0, 1, 1, 0.125)
	if _, err := f.SetCoefficientBudget("probe-a", 2); err != nil {
		t.Fatalf("SetCoefficientBudget: %v", err)
	}
	before, ok := f.ProbeInfo("probe-a")
	if !ok {
		t.Fatalf("ProbeInfo reported no probe before export")
	}
	data, err := f.ExportState()
	if err != nil {
		t.Fatalf("ExportState: %v", err)
	}
	restored := impl.NewProbeField(testFieldConfig())
	if err := restored.LoadState(data); err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	after, ok := restored.ProbeInfo("probe-a")
	if !ok || after != before {
		t.Fatalf("ProbeInfo after load = %+v/%v, want %+v", after, ok, before)
	}
	chunk, ok := restored.ChunkInfo("probe-a", 0)
	if !ok || chunk.Coefficients != 3 || math.Abs(chunk.Energy-0.875) > 1e-9 {
		t.Fatalf("ChunkInfo after load = %+v/%v, want the exported coefficients", chunk, ok)
	}
	coeff, ok := restored.CoefficientAt("probe-a", 0, 0)
	if !ok || math.Abs(coeff-0.75) > 1e-9 {
		t.Fatalf("CoefficientAt after load = %v/%v, want 0.75", coeff, ok)
	}
	trimmed, err := restored.TrimOverflow("probe-a", 0)
	if err != nil || trimmed.Trimmed != 1 || trimmed.Remaining != 2 {
		t.Fatalf("TrimOverflow after load = %+v/%v, want the pending overflow clipped", trimmed, err)
	}
	if stats := restored.Stats(); stats.Trims != 1 {
		t.Fatalf("Stats() after load = %+v, want the trim counted", stats)
	}
}

func TestLoadStateRejectsMalformedPayload(t *testing.T) {
	f := impl.NewProbeField(testFieldConfig())
	registerTestProbe(t, f, "probe-a", 1, 1)
	payloads := [][]byte{nil, {}, []byte("{"), []byte("{}"), []byte("null")}
	for i, payload := range payloads {
		if err := f.LoadState(payload); !errors.Is(err, impl.ErrBadState) {
			t.Fatalf("LoadState(payload %d) = %v, want ErrBadState", i, err)
		}
		if info, ok := f.ProbeInfo("probe-a"); !ok || info.Generation != 1 {
			t.Fatalf("ProbeInfo after payload %d = %+v/%v, want the original probe", i, info, ok)
		}
	}
	if stats := f.Stats(); stats.Probes != 1 || stats.Registers != 1 {
		t.Fatalf("Stats() = %+v, want the original probe untouched", stats)
	}
}

func TestConcurrentProbesOnSeparateKeys(t *testing.T) {
	cfg := testFieldConfig()
	cfg.MaxProbes = 8
	f := impl.NewProbeField(cfg)
	ids := []string{"p1", "p2", "p3", "p4"}
	for _, id := range ids {
		registerTestProbe(t, f, id, 1, 2)
		bindTestChunk(t, f, id, 0, 2)
	}
	errs := make([]error, len(ids))
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func(index int, probe string) {
			defer wg.Done()
			for n := 0; n < 4; n++ {
				if _, err := f.AccumulateBasis(probe, 0, 1, 0, 0.25); err != nil {
					errs[index] = err
					return
				}
			}
		}(i, id)
	}
	wg.Wait()
	for i, id := range ids {
		if errs[i] != nil {
			t.Fatalf("accumulate %q: %v", id, errs[i])
		}
		chunk, ok := f.ChunkInfo(id, 0)
		if !ok || chunk.Coefficients != 4 {
			t.Fatalf("ChunkInfo(%q) = %+v/%v, want four coefficients", id, chunk, ok)
		}
	}
	if stats := f.Stats(); stats.Accumulates != 16 {
		t.Fatalf("Stats() = %+v, want sixteen accumulations", stats)
	}
	if used, _ := f.BudgetUsage(); used != 16 {
		t.Fatalf("BudgetUsage used = %d, want 16", used)
	}
}
