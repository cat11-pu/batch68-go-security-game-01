package task

import (
	"errors"
	"math"
	"testing"

	impl "gsb/batch68-go-game-render-05"
)

func atlasConfig() impl.AtlasConfig {
	return impl.AtlasConfig{
		FrameCols:           4,
		FrameRows:           2,
		MaxFramesPerPage:    8,
		MaxPages:            2,
		MaxActive:           2,
		MaxRebuildsPerFrame: 8,
		BlendBand:           0.25,
	}
}

func newTestAtlas() *impl.ImpostorOctaFrames {
	return impl.NewImpostorOctaFrames(atlasConfig())
}

func heroInstance() impl.InstanceSpec {
	return impl.InstanceSpec{ID: "hero", GeometryVersion: 1, MeshLOD: 1, Page: 0}
}

func rebuildFully(t *testing.T, a *impl.ImpostorOctaFrames) {
	t.Helper()
	if err := a.RegisterInstance(heroInstance()); err != nil {
		t.Fatalf("register instance: %v", err)
	}
	report := a.RebuildFrame(1)
	if report.Rebuilt != 8 {
		t.Fatalf("rebuilt = %d", report.Rebuilt)
	}
}

func TestRegisterInstanceRejectsEmptyID(t *testing.T) {
	a := newTestAtlas()
	spec := heroInstance()
	spec.ID = ""
	if err := a.RegisterInstance(spec); !errors.Is(err, impl.ErrInvalidInstance) {
		t.Fatalf("expected ErrInvalidInstance, got %v", err)
	}
}

func TestRegisterInstanceRejectsPageOutOfRange(t *testing.T) {
	a := newTestAtlas()
	spec := heroInstance()
	spec.Page = 7
	if err := a.RegisterInstance(spec); !errors.Is(err, impl.ErrInvalidInstance) {
		t.Fatalf("expected ErrInvalidInstance, got %v", err)
	}
}

func TestRegisterInstanceEnforcesActiveLimit(t *testing.T) {
	a := newTestAtlas()
	for _, id := range []string{"a", "b"} {
		spec := heroInstance()
		spec.ID = id
		if err := a.RegisterInstance(spec); err != nil {
			t.Fatalf("register %s: %v", id, err)
		}
	}
	spec := heroInstance()
	spec.ID = "c"
	if err := a.RegisterInstance(spec); !errors.Is(err, impl.ErrInstanceLimit) {
		t.Fatalf("expected ErrInstanceLimit, got %v", err)
	}
}

func TestOctaEncodeReturnsUnitCoordinates(t *testing.T) {
	a := newTestAtlas()
	coord, err := a.OctaEncode(impl.Vec3{X: 0, Y: 0, Z: 1})
	if err != nil {
		t.Fatalf("octa encode: %v", err)
	}
	if coord.U < 0 || coord.U > 1 || coord.V < 0 || coord.V > 1 {
		t.Fatalf("coordinates out of unit square: %+v", coord)
	}
	if coord.Frame < 0 || coord.Frame >= 8 {
		t.Fatalf("frame out of grid: %+v", coord)
	}
}

func TestOctaEncodeRejectsZeroVector(t *testing.T) {
	a := newTestAtlas()
	if _, err := a.OctaEncode(impl.Vec3{}); !errors.Is(err, impl.ErrInvalidView) {
		t.Fatalf("expected ErrInvalidView, got %v", err)
	}
}

func TestRebuildFrameRespectsBudget(t *testing.T) {
	cfg := atlasConfig()
	cfg.MaxRebuildsPerFrame = 3
	a := impl.NewImpostorOctaFrames(cfg)
	if err := a.RegisterInstance(heroInstance()); err != nil {
		t.Fatalf("register instance: %v", err)
	}
	report := a.RebuildFrame(1)
	if report.Rebuilt != 3 || report.Remaining != 5 || !report.BudgetExhausted {
		t.Fatalf("report = %+v", report)
	}
	if a.Stats().BudgetHits != 1 {
		t.Fatalf("budget hits = %d", a.Stats().BudgetHits)
	}
}

func TestRebuildFrameCompletesPage(t *testing.T) {
	a := newTestAtlas()
	if err := a.RegisterInstance(heroInstance()); err != nil {
		t.Fatalf("register instance: %v", err)
	}
	report := a.RebuildFrame(1)
	if report.Rebuilt != 8 || report.BudgetExhausted {
		t.Fatalf("report = %+v", report)
	}
	page, ok := a.Page(0)
	if !ok || !page.Complete || page.Version != 1 || page.Frames != 8 {
		t.Fatalf("page = %+v ok=%v", page, ok)
	}
}

func TestQueryViewUsesMeshBeforeRebuild(t *testing.T) {
	a := newTestAtlas()
	if err := a.RegisterInstance(heroInstance()); err != nil {
		t.Fatalf("register instance: %v", err)
	}
	choice, err := a.QueryView("hero", impl.Vec3{X: 0, Y: 0, Z: 1})
	if err != nil {
		t.Fatalf("query view: %v", err)
	}
	if !choice.UsingMesh || !choice.Pending {
		t.Fatalf("unbuilt instance must fall back to mesh: %+v", choice)
	}
}

func TestQueryViewBlendsAfterRebuild(t *testing.T) {
	a := newTestAtlas()
	rebuildFully(t, a)
	choice, err := a.QueryView("hero", impl.Vec3{X: 0.2, Y: 0.1, Z: 1})
	if err != nil {
		t.Fatalf("query view: %v", err)
	}
	if choice.UsingMesh || !choice.FrameReady {
		t.Fatalf("rebuilt instance must use atlas frames: %+v", choice)
	}
	sum := choice.Weights[0] + choice.Weights[1]
	if math.Abs(sum-1) > 1e-9 {
		t.Fatalf("weights do not sum to one: %+v", choice)
	}
	for _, index := range choice.Pair {
		if index < 0 || index >= 8 {
			t.Fatalf("frame index out of range: %+v", choice)
		}
	}
}

func TestSetGeometryVersionInvalidatesFrames(t *testing.T) {
	a := newTestAtlas()
	rebuildFully(t, a)
	if err := a.SetGeometryVersion(2); err != nil {
		t.Fatalf("set geometry version: %v", err)
	}
	state, ok := a.Instance("hero")
	if !ok || !state.Rebuilding || state.FramesReady != 0 {
		t.Fatalf("instance after version bump = %+v ok=%v", state, ok)
	}
	choice, err := a.QueryView("hero", impl.Vec3{X: 1, Y: 0, Z: 0})
	if err != nil {
		t.Fatalf("query view: %v", err)
	}
	if !choice.UsingMesh {
		t.Fatalf("stale frames must not be displayed: %+v", choice)
	}
}

func TestSetGeometryVersionRejectsZero(t *testing.T) {
	a := newTestAtlas()
	if err := a.SetGeometryVersion(0); !errors.Is(err, impl.ErrInvalidVersion) {
		t.Fatalf("expected ErrInvalidVersion, got %v", err)
	}
}

func TestSetMeshLODRejectsOutOfRange(t *testing.T) {
	a := newTestAtlas()
	if err := a.RegisterInstance(heroInstance()); err != nil {
		t.Fatalf("register instance: %v", err)
	}
	if err := a.SetMeshLOD("hero", 9); !errors.Is(err, impl.ErrInvalidLOD) {
		t.Fatalf("expected ErrInvalidLOD, got %v", err)
	}
}

func TestFramesReadyAfterRebuild(t *testing.T) {
	a := newTestAtlas()
	rebuildFully(t, a)
	if got := a.FramesReady("hero"); got != 8 {
		t.Fatalf("frames ready = %d", got)
	}
	state, _ := a.Instance("hero")
	if !state.Active || state.Rebuilding {
		t.Fatalf("instance not active: %+v", state)
	}
}

func TestSnapshotRoundTripKeepsPage(t *testing.T) {
	a := newTestAtlas()
	rebuildFully(t, a)
	data, err := a.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("snapshot: %v len=%d", err, len(data))
	}
	restored := newTestAtlas()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	page, ok := restored.Page(0)
	if !ok || !page.Complete || page.Version != 1 {
		t.Fatalf("page after restore = %+v ok=%v", page, ok)
	}
	if got := restored.FramesReady("hero"); got != 8 {
		t.Fatalf("frames ready after restore = %d", got)
	}
}

func TestStatsCountMeshFallbacks(t *testing.T) {
	a := newTestAtlas()
	if err := a.RegisterInstance(heroInstance()); err != nil {
		t.Fatalf("register instance: %v", err)
	}
	if _, err := a.QueryView("hero", impl.Vec3{X: 0, Y: 1, Z: 0}); err != nil {
		t.Fatalf("query view: %v", err)
	}
	stats := a.Stats()
	if stats.Queries != 1 || stats.MeshFallbacks != 1 {
		t.Fatalf("stats = %+v", stats)
	}
}
