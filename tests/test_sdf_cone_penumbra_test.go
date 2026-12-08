package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-game-render-02"
)

func newTestSdf() *impl.SdfConePenumbra {
	return impl.NewSdfConePenumbra(impl.SdfConfig{
		MaxConeSteps:     8,
		MaxChunkRequests: 16,
		ShadowThreshold:  0.05,
		MaxLevel:         1,
		MaxTiles:         32,
	})
}

func validChunk() impl.ChunkSpec {
	return impl.ChunkSpec{
		Coord:          impl.ChunkCoord{X: 0, Y: 0, Z: 0},
		Level:          0,
		VoxelSize:      10,
		MinDistance:    2,
		MaxDistance:    4,
		ContentVersion: 1,
	}
}

func validLight() impl.LightSpec {
	return impl.LightSpec{ID: "sun", Position: impl.Vec3{X: 40, Y: 50, Z: 10}, Version: 1}
}

func TestAddChunkRejectsNegativeLevel(t *testing.T) {
	s := newTestSdf()
	spec := validChunk()
	spec.Level = -1
	if err := s.AddChunk(spec); !errors.Is(err, impl.ErrInvalidChunk) {
		t.Fatalf("expected ErrInvalidChunk, got %v", err)
	}
	if len(s.Chunks()) != 0 {
		t.Fatalf("rejected chunk must not be resident")
	}
}

func TestAddChunkRejectsInvertedDistances(t *testing.T) {
	s := newTestSdf()
	spec := validChunk()
	spec.MinDistance = 9
	spec.MaxDistance = 1
	if err := s.AddChunk(spec); !errors.Is(err, impl.ErrInvalidChunk) {
		t.Fatalf("expected ErrInvalidChunk, got %v", err)
	}
}

func TestAddChunkRejectsZeroVoxelSize(t *testing.T) {
	s := newTestSdf()
	spec := validChunk()
	spec.VoxelSize = 0
	if err := s.AddChunk(spec); !errors.Is(err, impl.ErrInvalidChunk) {
		t.Fatalf("expected ErrInvalidChunk, got %v", err)
	}
}

func TestChunkRoundTripAndContentStamp(t *testing.T) {
	s := newTestSdf()
	spec := validChunk()
	if err := s.AddChunk(spec); err != nil {
		t.Fatalf("add chunk: %v", err)
	}
	got, ok := s.Chunk(spec.Coord, spec.Level)
	if !ok || got.VoxelSize != spec.VoxelSize || got.ContentVersion != spec.ContentVersion {
		t.Fatalf("chunk round trip = %+v ok=%v", got, ok)
	}
	if s.ContentStamp() == 0 {
		t.Fatalf("content stamp must advance after an install")
	}
}

func TestDropChunkRemovesChunk(t *testing.T) {
	s := newTestSdf()
	spec := validChunk()
	if err := s.AddChunk(spec); err != nil {
		t.Fatalf("add chunk: %v", err)
	}
	if err := s.DropChunk(spec.Coord, spec.Level); err != nil {
		t.Fatalf("drop chunk: %v", err)
	}
	if _, ok := s.Chunk(spec.Coord, spec.Level); ok {
		t.Fatalf("chunk still resident after drop")
	}
	if err := s.DropChunk(spec.Coord, spec.Level); !errors.Is(err, impl.ErrUnknownChunk) {
		t.Fatalf("expected ErrUnknownChunk, got %v", err)
	}
}

func TestSampleDistanceFallsBackToParent(t *testing.T) {
	s := newTestSdf()
	if err := s.AddChunk(validChunk()); err != nil {
		t.Fatalf("add chunk: %v", err)
	}
	sample, err := s.SampleDistance(1, impl.Vec3{X: 5, Y: 5, Z: 5})
	if err != nil {
		t.Fatalf("sample distance: %v", err)
	}
	if !sample.Found || !sample.Fallback || sample.Level != 0 {
		t.Fatalf("expected parent fallback: %+v", sample)
	}
	if sample.Distance < 2 || sample.Distance > 4 {
		t.Fatalf("distance out of chunk range: %+v", sample)
	}
}

func TestSampleDistanceMissingReturnsNotFound(t *testing.T) {
	s := newTestSdf()
	sample, err := s.SampleDistance(0, impl.Vec3{X: 5, Y: 5, Z: 5})
	if err != nil {
		t.Fatalf("sample distance: %v", err)
	}
	if sample.Found {
		t.Fatalf("empty field must not report a distance: %+v", sample)
	}
}

func TestSetLightRejectsEmptyID(t *testing.T) {
	s := newTestSdf()
	light := validLight()
	light.ID = ""
	if err := s.SetLight(light); !errors.Is(err, impl.ErrInvalidLight) {
		t.Fatalf("expected ErrInvalidLight, got %v", err)
	}
}

func TestSetLightVersionChangeInvalidatesTiles(t *testing.T) {
	s := newTestSdf()
	if err := s.AddChunk(validChunk()); err != nil {
		t.Fatalf("add chunk: %v", err)
	}
	if err := s.SetLight(validLight()); err != nil {
		t.Fatalf("set light: %v", err)
	}
	s.BeginFrame(1)
	if _, err := s.TraceCone(impl.ShadowRequest{PixelID: 11, Point: impl.Vec3{X: 5, Y: 5, Z: 5}, LightID: "sun"}); err != nil {
		t.Fatalf("trace cone: %v", err)
	}
	tile, ok := s.Tile(11)
	if !ok || !tile.Valid {
		t.Fatalf("tile not cached: %+v ok=%v", tile, ok)
	}
	next := validLight()
	next.Version = 2
	if err := s.SetLight(next); err != nil {
		t.Fatalf("set light v2: %v", err)
	}
	if stale, ok := s.Tile(11); ok && stale.Valid {
		t.Fatalf("tile survived a light version change: %+v", stale)
	}
}

func TestTraceConeHardShadowWithoutChunks(t *testing.T) {
	s := newTestSdf()
	if err := s.SetLight(validLight()); err != nil {
		t.Fatalf("set light: %v", err)
	}
	s.BeginFrame(1)
	result, err := s.TraceCone(impl.ShadowRequest{PixelID: 2, Point: impl.Vec3{X: 0, Y: 0, Z: 0}, LightID: "sun"})
	if err != nil {
		t.Fatalf("trace cone: %v", err)
	}
	if !result.Occluded || !result.Hard || !result.Approximate {
		t.Fatalf("missing field must fail closed: %+v", result)
	}
}

func TestTraceConeOccludedNearSurface(t *testing.T) {
	s := newTestSdf()
	chunk := validChunk()
	chunk.MinDistance = 0.01
	chunk.MaxDistance = 0.01
	if err := s.AddChunk(chunk); err != nil {
		t.Fatalf("add chunk: %v", err)
	}
	if err := s.SetLight(validLight()); err != nil {
		t.Fatalf("set light: %v", err)
	}
	s.BeginFrame(1)
	result, err := s.TraceCone(impl.ShadowRequest{PixelID: 4, Point: impl.Vec3{X: 5, Y: 5, Z: 5}, LightID: "sun"})
	if err != nil {
		t.Fatalf("trace cone: %v", err)
	}
	if !result.Occluded || result.Penumbra != 0 || result.Hard {
		t.Fatalf("near surface must be soft occluded: %+v", result)
	}
}

func TestTraceConeRespectsStepBudget(t *testing.T) {
	s := impl.NewSdfConePenumbra(impl.SdfConfig{
		MaxConeSteps:     2,
		MaxChunkRequests: 16,
		ShadowThreshold:  0.05,
		MaxLevel:         1,
		MaxTiles:         32,
	})
	chunk := validChunk()
	chunk.MinDistance = 100
	chunk.MaxDistance = 100
	if err := s.AddChunk(chunk); err != nil {
		t.Fatalf("add chunk: %v", err)
	}
	if err := s.SetLight(validLight()); err != nil {
		t.Fatalf("set light: %v", err)
	}
	s.BeginFrame(1)
	result, err := s.TraceCone(impl.ShadowRequest{PixelID: 6, Point: impl.Vec3{X: 5, Y: 5, Z: 5}, LightID: "sun"})
	if err != nil {
		t.Fatalf("trace cone: %v", err)
	}
	if result.Steps <= 0 || result.Steps > 2 {
		t.Fatalf("steps outside budget: %+v", result)
	}
}

func TestTraceConeReusesTileWithinSameVersions(t *testing.T) {
	s := newTestSdf()
	if err := s.AddChunk(validChunk()); err != nil {
		t.Fatalf("add chunk: %v", err)
	}
	if err := s.SetLight(validLight()); err != nil {
		t.Fatalf("set light: %v", err)
	}
	s.BeginFrame(1)
	req := impl.ShadowRequest{PixelID: 8, Point: impl.Vec3{X: 5, Y: 5, Z: 5}, LightID: "sun"}
	if _, err := s.TraceCone(req); err != nil {
		t.Fatalf("first trace: %v", err)
	}
	second, err := s.TraceCone(req)
	if err != nil {
		t.Fatalf("second trace: %v", err)
	}
	if !second.TileReused {
		t.Fatalf("second trace must reuse the tile: %+v", second)
	}
}

func TestSnapshotRoundTripPreservesChunks(t *testing.T) {
	s := newTestSdf()
	if err := s.AddChunk(validChunk()); err != nil {
		t.Fatalf("add chunk: %v", err)
	}
	if err := s.SetLight(validLight()); err != nil {
		t.Fatalf("set light: %v", err)
	}
	data, err := s.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("snapshot: %v len=%d", err, len(data))
	}
	restored := newTestSdf()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, ok := restored.Chunk(validChunk().Coord, 0); !ok {
		t.Fatalf("chunk missing after restore")
	}
}

func TestStatsCountTracesAndParentFallbacks(t *testing.T) {
	s := newTestSdf()
	if err := s.AddChunk(validChunk()); err != nil {
		t.Fatalf("add chunk: %v", err)
	}
	if err := s.SetLight(validLight()); err != nil {
		t.Fatalf("set light: %v", err)
	}
	s.BeginFrame(1)
	if _, err := s.TraceCone(impl.ShadowRequest{PixelID: 12, Point: impl.Vec3{X: 5, Y: 5, Z: 5}, LightID: "sun"}); err != nil {
		t.Fatalf("trace cone: %v", err)
	}
	stats := s.Stats()
	if stats.Traces != 1 {
		t.Fatalf("traces = %d", stats.Traces)
	}
	if stats.ParentFallbacks < 1 {
		t.Fatalf("parent fallbacks = %d", stats.ParentFallbacks)
	}
}
