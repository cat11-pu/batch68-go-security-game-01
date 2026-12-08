package task

import (
	"errors"
	"math"
	"reflect"
	"testing"

	impl "gsb/batch68-go-game-av-05"
)

func scalerConfig() impl.ScalerConfig {
	return impl.ScalerConfig{
		SrcWidth:        64,
		SrcHeight:       48,
		DstWidth:        128,
		DstHeight:       96,
		Kernel:          "lanczos3",
		Sharpness:       0.8,
		Phases:          16,
		ChromaSubsample: "420",
		MaxTapsPerFrame: 100000,
		MaxTiles:        8,
		TileHeight:      16,
	}
}

func newScaler(t *testing.T) *impl.VideoScalerPolyphase {
	t.Helper()
	m, err := impl.NewVideoScalerPolyphase(scalerConfig())
	if err != nil {
		t.Fatalf("NewVideoScalerPolyphase failed: %v", err)
	}
	return m
}

func TestBuildKernelNormalizesWeights(t *testing.T) {
	m := newScaler(t)
	info, err := m.BuildKernel()
	if err != nil {
		t.Fatalf("BuildKernel failed: %v", err)
	}
	if info.Taps <= 0 || info.Phases != 16 {
		t.Fatalf("kernel info = %+v, want positive taps across sixteen phases", info)
	}
	for phase := 0; phase < 16; phase++ {
		coeffs, err := m.PhaseCoefficients(phase)
		if err != nil {
			t.Fatalf("PhaseCoefficients(%d) failed: %v", phase, err)
		}
		if len(coeffs) != info.Taps {
			t.Fatalf("phase %d tap count = %d, want %d", phase, len(coeffs), info.Taps)
		}
		sum := 0.0
		for _, coeff := range coeffs {
			sum += coeff
		}
		if math.Abs(sum-1) > 1e-9 {
			t.Fatalf("phase %d weight sum = %v, want 1", phase, sum)
		}
	}
}

func TestMapPixelOrigin(t *testing.T) {
	m := newScaler(t)
	point, err := m.MapPixel(0, 0)
	if err != nil {
		t.Fatalf("MapPixel failed: %v", err)
	}
	if point.X != 0 || point.Y != 0 || point.SrcX != 0 || point.SrcY != 0 {
		t.Fatalf("origin mapping = %+v, want all zeros", point)
	}
	if point.PhaseX != 0 || point.PhaseY != 0 {
		t.Fatalf("origin phase = %d/%d, want zero", point.PhaseX, point.PhaseY)
	}
}

func TestMapPixelLastColumn(t *testing.T) {
	m := newScaler(t)
	point, err := m.MapPixel(127, 95)
	if err != nil {
		t.Fatalf("MapPixel failed: %v", err)
	}
	if point.X != 127 || point.Y != 95 {
		t.Fatalf("mapping = %+v, want the requested output pixel", point)
	}
	if point.SrcX < 0 || point.SrcX >= 64 || point.SrcY < 0 || point.SrcY >= 48 {
		t.Fatalf("source position = %d/%d, want it inside the input frame", point.SrcX, point.SrcY)
	}
}

func TestMapPixelOutOfRange(t *testing.T) {
	m := newScaler(t)
	if _, err := m.MapPixel(-1, 0); !errors.Is(err, impl.ErrPixelRange) {
		t.Fatalf("negative pixel error = %v, want ErrPixelRange", err)
	}
	if _, err := m.MapPixel(0, 96); !errors.Is(err, impl.ErrPixelRange) {
		t.Fatalf("row past the frame error = %v, want ErrPixelRange", err)
	}
}

func TestPhaseCoefficientsInvalidPhase(t *testing.T) {
	m := newScaler(t)
	if _, err := m.PhaseCoefficients(16); !errors.Is(err, impl.ErrPhaseRange) {
		t.Fatalf("phase past the table error = %v, want ErrPhaseRange", err)
	}
}

func TestSetKernelLevelLowersTaps(t *testing.T) {
	m := newScaler(t)
	base, err := m.BuildKernel()
	if err != nil {
		t.Fatalf("BuildKernel failed: %v", err)
	}
	if err := m.SetKernelLevel(1); err != nil {
		t.Fatalf("SetKernelLevel failed: %v", err)
	}
	info, err := m.BuildKernel()
	if err != nil {
		t.Fatalf("BuildKernel after the level change failed: %v", err)
	}
	if info.Level != 1 {
		t.Fatalf("kernel level = %d, want 1", info.Level)
	}
	if info.Taps >= base.Taps {
		t.Fatalf("taps = %d, want fewer than the base level %d", info.Taps, base.Taps)
	}
}

func TestChromaPhaseRegistered(t *testing.T) {
	m := newScaler(t)
	phase, err := m.ChromaPhase()
	if err != nil {
		t.Fatalf("ChromaPhase failed: %v", err)
	}
	if phase.Horizontal < 0 || phase.Horizontal > 1 || phase.Vertical < 0 || phase.Vertical > 1 {
		t.Fatalf("chroma phase = %+v, want offsets inside one sample", phase)
	}
}

func TestTilePlanCoversAllRows(t *testing.T) {
	m := newScaler(t)
	plan := m.TilePlan()
	if len(plan) == 0 {
		t.Fatalf("tile plan is empty")
	}
	if len(plan) > 8 {
		t.Fatalf("tile count = %d, want at most eight", len(plan))
	}
	rows := 0
	for i, tile := range plan {
		if tile.Tile != i {
			t.Fatalf("tile %d index = %d, want %d", i, tile.Tile, i)
		}
		rows += tile.Rows
	}
	if rows != 96 {
		t.Fatalf("planned rows = %d, want 96", rows)
	}
	if got := m.Tiles(); got != len(plan) {
		t.Fatalf("Tiles() = %d, want %d", got, len(plan))
	}
}

func TestScaleTileRows(t *testing.T) {
	m := newScaler(t)
	report, err := m.ScaleTile(0)
	if err != nil {
		t.Fatalf("ScaleTile failed: %v", err)
	}
	if report.Tile != 0 || report.Rows != 16 || report.StartRow != 0 {
		t.Fatalf("tile report = %+v, want the first sixteen rows", report)
	}
	if !report.Done || report.Level != 0 {
		t.Fatalf("tile report = %+v, want a completed tile at the base level", report)
	}
}

func TestScaleTileInvalidIndex(t *testing.T) {
	m := newScaler(t)
	if _, err := m.ScaleTile(99); !errors.Is(err, impl.ErrTileRange) {
		t.Fatalf("unknown tile error = %v, want ErrTileRange", err)
	}
}

func TestScaleAllCoversRows(t *testing.T) {
	m := newScaler(t)
	result, err := m.ScaleAll()
	if err != nil {
		t.Fatalf("ScaleAll failed: %v", err)
	}
	if result.Rows != 96 {
		t.Fatalf("scaled rows = %d, want 96", result.Rows)
	}
	if result.Tiles != len(m.TilePlan()) {
		t.Fatalf("scaled tiles = %d, want %d", result.Tiles, len(m.TilePlan()))
	}
	if stats := m.Stats(); stats.Rows != 96 {
		t.Fatalf("rows counter = %d, want 96", stats.Rows)
	}
}

func TestKernelDowngradeOnBudget(t *testing.T) {
	cfg := scalerConfig()
	cfg.MaxTapsPerFrame = 200
	m, err := impl.NewVideoScalerPolyphase(cfg)
	if err != nil {
		t.Fatalf("NewVideoScalerPolyphase failed: %v", err)
	}
	result, err := m.ScaleAll()
	if err != nil {
		t.Fatalf("ScaleAll failed: %v", err)
	}
	if result.Level <= 0 {
		t.Fatalf("result = %+v, want a lowered kernel level", result)
	}
	if result.Taps > 200 {
		t.Fatalf("taps = %d, want at most the per frame budget 200", result.Taps)
	}
	if stats := m.Stats(); stats.Downgrades == 0 {
		t.Fatalf("downgrades = %d, want at least one", stats.Downgrades)
	}
}

func TestResetClearsState(t *testing.T) {
	m := newScaler(t)
	if _, err := m.ScaleAll(); err != nil {
		t.Fatalf("ScaleAll failed: %v", err)
	}
	if err := m.Reset("size change"); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	if stats := m.Stats(); stats.Resets != 1 {
		t.Fatalf("resets = %d, want 1", stats.Resets)
	}
	info, err := m.BuildKernel()
	if err != nil {
		t.Fatalf("BuildKernel after reset failed: %v", err)
	}
	if info.Level != 0 {
		t.Fatalf("kernel level after reset = %d, want the base level", info.Level)
	}
}

func TestSnapshotRestoreMatches(t *testing.T) {
	m := newScaler(t)
	if _, err := m.ScaleTile(0); err != nil {
		t.Fatalf("ScaleTile failed: %v", err)
	}
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored, err := impl.NewVideoScalerPolyphase(scalerConfig())
	if err != nil {
		t.Fatalf("NewVideoScalerPolyphase failed: %v", err)
	}
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got, want := restored.Stats(), m.Stats(); got != want {
		t.Fatalf("restored stats = %+v, want %+v", got, want)
	}
	left, err := restored.ScaleTile(1)
	if err != nil {
		t.Fatalf("restored ScaleTile failed: %v", err)
	}
	right, err := m.ScaleTile(1)
	if err != nil {
		t.Fatalf("source ScaleTile failed: %v", err)
	}
	if !reflect.DeepEqual(left, right) {
		t.Fatalf("restored tile = %+v, want %+v", left, right)
	}
}

func TestScalingDeterministic(t *testing.T) {
	first := newScaler(t)
	second := newScaler(t)
	left, leftErr := first.ScaleAll()
	right, rightErr := second.ScaleAll()
	if leftErr != nil || rightErr != nil {
		t.Fatalf("ScaleAll errors: %v / %v", leftErr, rightErr)
	}
	if !reflect.DeepEqual(left, right) {
		t.Fatalf("results diverged: %+v vs %+v", left, right)
	}
	if got, want := second.Stats(), first.Stats(); got != want {
		t.Fatalf("stats diverged: %+v vs %+v", got, want)
	}
}
