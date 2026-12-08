package task

import (
	"errors"
	"math"
	"testing"

	impl "gsb/batch68-go-game-render-04"
)

func newTestGrade() *impl.GradeLutTetra {
	return impl.NewGradeLutTetra(impl.GradeConfig{
		MaxActiveStages:    3,
		MaxLookupsPerFrame: 16,
		ShapeSize:          2,
		CubeSize:           2,
	})
}

func cubeDoubling() []float64 {
	values := make([]float64, 8*3)
	for r := 0; r < 2; r++ {
		for g := 0; g < 2; g++ {
			for b := 0; b < 2; b++ {
				index := (r*2+g)*2 + b
				values[index*3+0] = 2 * float64(r)
				values[index*3+1] = 2 * float64(g)
				values[index*3+2] = 2 * float64(b)
			}
		}
	}
	return values
}

func installTables(t *testing.T, g *impl.GradeLutTetra) {
	t.Helper()
	if err := g.SetShapeTable("sh", 1, 2, []float64{0, 1}); err != nil {
		t.Fatalf("set shape table: %v", err)
	}
	if err := g.SetCubeTable("cu", 1, 2, cubeDoubling()); err != nil {
		t.Fatalf("set cube table: %v", err)
	}
}

func installStage(name string, order int, weight float64, enabled bool) impl.StageSpec {
	return impl.StageSpec{
		Name:       name,
		ShapeTable: "sh",
		CubeTable:  "cu",
		Weight:     weight,
		Enabled:    enabled,
		Order:      order,
	}
}

func setupGrade(t *testing.T) *impl.GradeLutTetra {
	t.Helper()
	g := newTestGrade()
	installTables(t, g)
	if err := g.RegisterStage(installStage("base", 0, 1, true)); err != nil {
		t.Fatalf("register stage: %v", err)
	}
	return g
}

func closeEnough(a, b float64) bool {
	return math.Abs(a-b) <= 1e-9
}

func TestRegisterStageRejectsEmptyName(t *testing.T) {
	g := newTestGrade()
	spec := installStage("", 0, 1, true)
	if err := g.RegisterStage(spec); !errors.Is(err, impl.ErrInvalidStage) {
		t.Fatalf("expected ErrInvalidStage, got %v", err)
	}
}

func TestRegisterStageRejectsWeightOutOfRange(t *testing.T) {
	g := newTestGrade()
	spec := installStage("bad", 0, 1.5, true)
	if err := g.RegisterStage(spec); !errors.Is(err, impl.ErrInvalidStage) {
		t.Fatalf("expected ErrInvalidStage, got %v", err)
	}
}

func TestSetShapeTableRejectsSmallSize(t *testing.T) {
	g := newTestGrade()
	if err := g.SetShapeTable("sh", 1, 1, []float64{0}); !errors.Is(err, impl.ErrInvalidTable) {
		t.Fatalf("expected ErrInvalidTable, got %v", err)
	}
}

func TestSetCubeTableRejectsWrongValueCount(t *testing.T) {
	g := newTestGrade()
	if err := g.SetCubeTable("cu", 1, 2, make([]float64, 7)); !errors.Is(err, impl.ErrInvalidTable) {
		t.Fatalf("expected ErrInvalidTable, got %v", err)
	}
}

func TestSetShapeTableRejectsZeroVersion(t *testing.T) {
	g := newTestGrade()
	if err := g.SetShapeTable("sh", 0, 2, []float64{0, 1}); !errors.Is(err, impl.ErrInvalidTable) {
		t.Fatalf("expected ErrInvalidTable, got %v", err)
	}
}

func TestPlanFrameOrdersAndTruncates(t *testing.T) {
	g := impl.NewGradeLutTetra(impl.GradeConfig{
		MaxActiveStages:    2,
		MaxLookupsPerFrame: 16,
		ShapeSize:          2,
		CubeSize:           2,
	})
	installTables(t, g)
	for _, spec := range []impl.StageSpec{
		installStage("s2", 2, 1, true),
		installStage("s0", 0, 1, true),
		installStage("s1", 1, 1, true),
	} {
		if err := g.RegisterStage(spec); err != nil {
			t.Fatalf("register %s: %v", spec.Name, err)
		}
	}
	plan, err := g.PlanFrame()
	if err != nil {
		t.Fatalf("plan frame: %v", err)
	}
	if len(plan.Stages) != 2 || plan.Stages[0] != "s0" || plan.Stages[1] != "s1" {
		t.Fatalf("stages = %v", plan.Stages)
	}
	if len(plan.Truncated) != 1 || plan.Truncated[0] != "s2" {
		t.Fatalf("truncated = %v", plan.Truncated)
	}
	if plan.VersionPairs != 2 {
		t.Fatalf("version pairs = %d", plan.VersionPairs)
	}
}

func TestPlanFrameBypassesVersionMismatch(t *testing.T) {
	g := newTestGrade()
	if err := g.SetShapeTable("sh", 1, 2, []float64{0, 1}); err != nil {
		t.Fatalf("set shape table: %v", err)
	}
	if err := g.SetCubeTable("cu", 2, 2, cubeDoubling()); err != nil {
		t.Fatalf("set cube table: %v", err)
	}
	if err := g.RegisterStage(installStage("mixed", 0, 1, true)); err != nil {
		t.Fatalf("register stage: %v", err)
	}
	plan, err := g.PlanFrame()
	if err != nil {
		t.Fatalf("plan frame: %v", err)
	}
	if len(plan.Stages) != 0 || len(plan.Bypassed) != 1 || plan.Bypassed[0] != "mixed" {
		t.Fatalf("plan = %+v", plan)
	}
	if plan.VersionPairs != 0 {
		t.Fatalf("version pairs = %d", plan.VersionPairs)
	}
}

func TestPlanFrameSkipsDisabledAndZeroWeight(t *testing.T) {
	g := newTestGrade()
	installTables(t, g)
	if err := g.RegisterStage(installStage("off", 0, 1, false)); err != nil {
		t.Fatalf("register off: %v", err)
	}
	if err := g.RegisterStage(installStage("zero", 1, 0, true)); err != nil {
		t.Fatalf("register zero: %v", err)
	}
	plan, err := g.PlanFrame()
	if err != nil {
		t.Fatalf("plan frame: %v", err)
	}
	if len(plan.Skipped) != 2 || len(plan.Stages) != 0 {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestEvaluateBypassesMismatchedStage(t *testing.T) {
	g := newTestGrade()
	if err := g.SetShapeTable("sh", 1, 2, []float64{0, 1}); err != nil {
		t.Fatalf("set shape table: %v", err)
	}
	if err := g.SetCubeTable("cu", 4, 2, cubeDoubling()); err != nil {
		t.Fatalf("set cube table: %v", err)
	}
	if err := g.RegisterStage(installStage("mixed", 0, 1, true)); err != nil {
		t.Fatalf("register stage: %v", err)
	}
	color, err := g.Evaluate(0.2, 0.4, 0.6, "")
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if !closeEnough(color.R, 0.2) || !closeEnough(color.G, 0.4) || !closeEnough(color.B, 0.6) {
		t.Fatalf("mismatched stage must pass through: %+v", color)
	}
	if color.Bypassed != 1 || g.Stats().Bypassed != 1 {
		t.Fatalf("bypass not reported: %+v stats=%+v", color, g.Stats())
	}
}

func TestRegisterStageRejectsDuplicate(t *testing.T) {
	g := setupGrade(t)
	duplicate := installStage("base", 1, 1, true)
	if err := g.RegisterStage(duplicate); !errors.Is(err, impl.ErrStageExists) {
		t.Fatalf("expected ErrStageExists, got %v", err)
	}
}

func TestEvaluateBlendsStageWeight(t *testing.T) {
	g := newTestGrade()
	installTables(t, g)
	if err := g.RegisterStage(installStage("half", 0, 0.5, true)); err != nil {
		t.Fatalf("register stage: %v", err)
	}
	color, err := g.Evaluate(0.5, 0.5, 0.5, "")
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if !closeEnough(color.R, 0.75) || !closeEnough(color.G, 0.75) || !closeEnough(color.B, 0.75) {
		t.Fatalf("weighted blend = %+v", color)
	}
}

func TestTetraReturnsNormalizedWeights(t *testing.T) {
	g := setupGrade(t)
	result, err := g.Tetra("base", 0.25, 0.75, 0.5)
	if err != nil {
		t.Fatalf("tetra: %v", err)
	}
	sum := 0.0
	for _, weight := range result.Weights {
		sum += weight
	}
	if !closeEnough(sum, 1) {
		t.Fatalf("weights do not sum to one: %+v", result)
	}
	for _, vertex := range result.Vertices {
		if vertex < 0 || vertex > 7 {
			t.Fatalf("vertex out of table: %+v", result)
		}
	}
}

func TestSetMaskRejectsBadSize(t *testing.T) {
	g := newTestGrade()
	if err := g.SetMask(impl.MaskSpec{ID: "m", Size: 0}); !errors.Is(err, impl.ErrInvalidTable) {
		t.Fatalf("expected ErrInvalidTable, got %v", err)
	}
}

func TestSnapshotRoundTripKeepsEvaluation(t *testing.T) {
	g := setupGrade(t)
	before, err := g.Evaluate(0.3, 0.4, 0.6, "")
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("snapshot: %v len=%d", err, len(data))
	}
	restored := newTestGrade()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, ok := restored.Stage("base"); !ok {
		t.Fatalf("stage missing after restore")
	}
	after, err := restored.Evaluate(0.3, 0.4, 0.6, "")
	if err != nil {
		t.Fatalf("evaluate after restore: %v", err)
	}
	if !closeEnough(before.R, after.R) || !closeEnough(before.G, after.G) || !closeEnough(before.B, after.B) {
		t.Fatalf("evaluation changed after restore: %+v vs %+v", before, after)
	}
}

func TestStatsCountLookupsAndStages(t *testing.T) {
	g := setupGrade(t)
	if _, err := g.Evaluate(0.5, 0.5, 0.5, ""); err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	stats := g.Stats()
	if stats.Evaluations != 1 || stats.StagesApplied != 1 {
		t.Fatalf("stats = %+v", stats)
	}
	if stats.Lookups < 2 {
		t.Fatalf("lookups = %d", stats.Lookups)
	}
}
