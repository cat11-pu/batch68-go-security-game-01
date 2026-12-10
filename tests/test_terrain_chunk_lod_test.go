package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-terrain-chunk-lod"
)

func testTerrainConfig() impl.Config {
	return impl.Config{
		MaxChunks:   8,
		MaxResident: 6,
		MaxMeshes:   6,
		MaxLevel:    4,
		MaxScan:     16,
	}
}

func newTerrain(t *testing.T) *impl.TerrainChunkLOD {
	t.Helper()
	return impl.NewTerrainChunkLOD(testTerrainConfig())
}

func mountChunk(t *testing.T, ledger *impl.TerrainChunkLOD, chunk string, x, y, level int) impl.ChunkView {
	t.Helper()
	view, err := ledger.Mount(chunk, x, y, level)
	if err != nil {
		t.Fatalf("Mount(%s, %d, %d, %d): %v", chunk, x, y, level, err)
	}
	return view
}

func submitChunkMesh(t *testing.T, ledger *impl.TerrainChunkLOD, chunk string, level int, generation uint64) impl.MeshReceipt {
	t.Helper()
	receipt, err := ledger.SubmitMesh(chunk, level, generation)
	if err != nil {
		t.Fatalf("SubmitMesh(%s, %d, %d): %v", chunk, level, generation, err)
	}
	if receipt.Scanned < 1 || receipt.Scanned > ledger.Config().MaxScan {
		t.Fatalf("SubmitMesh inspected %d chunks, want within the budget", receipt.Scanned)
	}
	return receipt
}

func checkTerrainScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 0 || scanned > max {
		t.Fatalf("operation inspected %d chunks, want between 0 and %d", scanned, max)
	}
}

func wantTerrainStrings(t *testing.T, what string, got, want []string) {
	t.Helper()
	if want == nil {
		if len(got) != 0 {
			t.Fatalf("%s = %v, want none", what, got)
		}
		return
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewTerrainLedgerReportsEmptyState(t *testing.T) {
	ledger := impl.NewTerrainChunkLOD(testTerrainConfig())
	if got := ledger.Config(); got != testTerrainConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testTerrainConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.ChunkCount(); got != 0 {
		t.Fatalf("ChunkCount() = %d, want 0", got)
	}
	if got := ledger.ResidentCount(); got != 0 {
		t.Fatalf("ResidentCount() = %d, want 0", got)
	}
	if got := ledger.Chunks(); len(got) != 0 {
		t.Fatalf("Chunks() = %v, want none", got)
	}
	if view, ok := ledger.Chunk("hills"); ok || view.Chunk != "" {
		t.Fatalf("Chunk(hills) = %+v/%v, want an unknown chunk", view, ok)
	}
	if got := ledger.MeshCount(); got != 0 {
		t.Fatalf("MeshCount() = %d, want 0", got)
	}
	if got := ledger.Meshes(); len(got) != 0 {
		t.Fatalf("Meshes() = %v, want none", got)
	}
	if view, ok := ledger.Mesh("hills"); ok || view.Chunk != "" {
		t.Fatalf("Mesh(hills) = %+v/%v, want no mesh", view, ok)
	}
	if view, ok := ledger.View(); ok || view.Radius != 0 {
		t.Fatalf("View() = %+v/%v, want no view", view, ok)
	}
	if view, ok := ledger.OpenRemount(); ok || view.Chunk != "" {
		t.Fatalf("OpenRemount() = %+v/%v, want no remount", view, ok)
	}
	if _, err := ledger.SubmitMesh("hills", 1, 1); !errors.Is(err, impl.ErrUnknownChunk) {
		t.Fatalf("SubmitMesh for an unknown chunk = %v, want ErrUnknownChunk", err)
	}
	if _, err := ledger.Unmount("hills"); !errors.Is(err, impl.ErrUnknownChunk) {
		t.Fatalf("Unmount of an unknown chunk = %v, want ErrUnknownChunk", err)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastMount(); got != (impl.ChunkView{}) {
		t.Fatalf("LastMount() = %+v, want zero", got)
	}
	if got := ledger.LastMesh(); got != (impl.MeshReceipt{}) {
		t.Fatalf("LastMesh() = %+v, want zero", got)
	}
	if got := ledger.LastView(); got != (impl.ViewReport{}) {
		t.Fatalf("LastView() = %+v, want zero", got)
	}
	if got := ledger.LastSweep(); got != (impl.SweepReport{}) {
		t.Fatalf("LastSweep() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newTerrain(t)
	mountChunk(t, ledger, "hills", 0, 0, 2)
	mountChunk(t, ledger, "ridge", 20, 0, 2)
	submitChunkMesh(t, ledger, "hills", 2, 1)
	tightChunks := testTerrainConfig()
	tightChunks.MaxChunks = 1
	if err := ledger.Configure(tightChunks); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the resident chunks = %v, want ErrConfig", err)
	}
	tightMeshes := testTerrainConfig()
	tightMeshes.MaxMeshes = 0
	if err := ledger.Configure(tightMeshes); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no mesh capacity = %v, want ErrConfig", err)
	}
	tightLevel := testTerrainConfig()
	tightLevel.MaxLevel = 1
	if err := ledger.Configure(tightLevel); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the current level = %v, want ErrConfig", err)
	}
	if err := ledger.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	wide := impl.Config{MaxChunks: 10, MaxResident: 8, MaxMeshes: 8, MaxLevel: 6, MaxScan: 24}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	mountChunk(t, ledger, "dune", 40, 0, 5)
	stats := ledger.Stats()
	if stats.Mounts != 3 || stats.Submits != 1 || stats.Rejected != 4 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want three mounts and four rejections", stats)
	}
	if got := ledger.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestMountIndexesChunksAndLevels(t *testing.T) {
	ledger := newTerrain(t)
	first := mountChunk(t, ledger, "hills", 0, 0, 3)
	if first != (impl.ChunkView{Chunk: "hills", X: 0, Y: 0, Level: 3, LevelGeneration: 1, Resident: true, Revision: 1}) {
		t.Fatalf("Mount(hills) = %+v, want the first level generation", first)
	}
	second := mountChunk(t, ledger, "ridge", 40, 0, 2)
	if second != (impl.ChunkView{Chunk: "ridge", X: 40, Y: 0, Level: 2, LevelGeneration: 1, Resident: true, Revision: 2}) {
		t.Fatalf("Mount(ridge) = %+v, want the second chunk", second)
	}
	wantTerrainStrings(t, "Chunks()", ledger.Chunks(), []string{"hills", "ridge"})
	if got := ledger.ChunkCount(); got != 2 {
		t.Fatalf("ChunkCount() = %d, want 2", got)
	}
	if got := ledger.ResidentCount(); got != 2 {
		t.Fatalf("ResidentCount() = %d, want 2", got)
	}
	remounted := mountChunk(t, ledger, "hills", 0, 0, 1)
	if remounted != (impl.ChunkView{Chunk: "hills", X: 0, Y: 0, Level: 1, LevelGeneration: 2, Resident: true, Revision: 3}) {
		t.Fatalf("Mount(hills) again = %+v, want a fresh level generation", remounted)
	}
	if view, ok := ledger.Chunk("hills"); !ok || view != remounted {
		t.Fatalf("Chunk(hills) = %+v/%v, want the remounted level", view, ok)
	}
	if got := ledger.LastMount(); got != remounted {
		t.Fatalf("LastMount() = %+v, want %+v", got, remounted)
	}
	stats := ledger.Stats()
	if stats.Mounts != 3 || stats.Rejected != 0 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three mounts", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSetViewAndSweepAdjustResidency(t *testing.T) {
	ledger := newTerrain(t)
	mountChunk(t, ledger, "hills", 0, 0, 3)
	mountChunk(t, ledger, "ridge", 40, 0, 3)
	mountChunk(t, ledger, "far", 200, 0, 2)
	view, err := ledger.SetView(0, 0, 100)
	if err != nil {
		t.Fatalf("SetView(0, 0, 100): %v", err)
	}
	checkTerrainScan(t, view.Scanned, ledger.Config().MaxScan)
	view.Scanned = 0
	if view != (impl.ViewReport{X: 0, Y: 0, Radius: 100, Resident: 3, Revision: 4}) {
		t.Fatalf("SetView(0, 0, 100) = %+v, want the new view over three chunks", view)
	}
	if state, ok := ledger.View(); !ok || state != (impl.ViewState{X: 0, Y: 0, Radius: 100, Revision: 4}) {
		t.Fatalf("View() = %+v/%v, want the recorded view", state, ok)
	}
	first, err := ledger.Sweep()
	if err != nil {
		t.Fatalf("Sweep(): %v", err)
	}
	checkTerrainScan(t, first.Scanned, ledger.Config().MaxScan)
	if first != (impl.SweepReport{Scanned: 3, Adjusted: 2, Evicted: 1, Revision: 5}) {
		t.Fatalf("Sweep() = %+v, want two level changes and one eviction", first)
	}
	if view, ok := ledger.Chunk("hills"); !ok || view.Level != 1 || view.LevelGeneration != 2 {
		t.Fatalf("Chunk(hills) = %+v/%v, want the near level at generation two", view, ok)
	}
	if view, ok := ledger.Chunk("ridge"); !ok || view.Level != 2 || view.LevelGeneration != 2 {
		t.Fatalf("Chunk(ridge) = %+v/%v, want the second band at generation two", view, ok)
	}
	if view, ok := ledger.Chunk("far"); ok || view.Chunk != "" {
		t.Fatalf("Chunk(far) = %+v/%v, want the far chunk evicted", view, ok)
	}
	if got := ledger.ResidentCount(); got != 2 {
		t.Fatalf("ResidentCount() = %d, want 2", got)
	}
	second, err := ledger.Sweep()
	if err != nil {
		t.Fatalf("second Sweep(): %v", err)
	}
	if second != (impl.SweepReport{Scanned: 2, Revision: 5}) {
		t.Fatalf("second Sweep() = %+v, want no further change", second)
	}
	if got := ledger.LastSweep(); got != second {
		t.Fatalf("LastSweep() = %+v, want %+v", got, second)
	}
	stats := ledger.Stats()
	if stats.Views != 1 || stats.Sweeps != 2 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want one view and two sweeps", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSubmitMeshKeepsOneActiveMesh(t *testing.T) {
	ledger := newTerrain(t)
	mountChunk(t, ledger, "hills", 0, 0, 3)
	first := submitChunkMesh(t, ledger, "hills", 3, 1)
	first.Scanned = 0
	if first != (impl.MeshReceipt{Chunk: "hills", Level: 3, LevelGeneration: 1, Handle: "m-1", Revision: 2}) {
		t.Fatalf("SubmitMesh(hills) = %+v, want the first mesh", first)
	}
	if view, ok := ledger.Mesh("hills"); !ok || view != (impl.MeshView{Chunk: "hills", Level: 3, LevelGeneration: 1, Handle: "m-1", Revision: 2}) {
		t.Fatalf("Mesh(hills) = %+v/%v, want the first mesh", view, ok)
	}
	wantTerrainStrings(t, "Meshes()", ledger.Meshes(), []string{"hills"})
	if got := ledger.MeshCount(); got != 1 {
		t.Fatalf("MeshCount() = %d, want 1", got)
	}
	second := submitChunkMesh(t, ledger, "hills", 3, 1)
	second.Scanned = 0
	if second != (impl.MeshReceipt{Chunk: "hills", Level: 3, LevelGeneration: 1, Handle: "m-2", PreviousHandle: "m-1", Replaced: true, Revision: 3}) {
		t.Fatalf("SubmitMesh(hills) again = %+v, want the first mesh replaced", second)
	}
	if got := ledger.MeshCount(); got != 1 {
		t.Fatalf("MeshCount() after replacement = %d, want 1", got)
	}
	if view, ok := ledger.Mesh("hills"); !ok || view.Handle != "m-2" {
		t.Fatalf("Mesh(hills) = %+v/%v, want the replacement handle", view, ok)
	}
	lastMesh := ledger.LastMesh()
	lastMesh.Scanned = 0
	if lastMesh != second {
		t.Fatalf("LastMesh() = %+v, want %+v", lastMesh, second)
	}
	released, err := ledger.ReleaseMesh("hills")
	if err != nil {
		t.Fatalf("ReleaseMesh(hills): %v", err)
	}
	checkTerrainScan(t, released.Scanned, ledger.Config().MaxScan)
	released.Scanned = 0
	if released != (impl.MeshReport{Chunk: "hills", Level: 3, LevelGeneration: 1, Handle: "m-2", Dropped: true, Revision: 4}) {
		t.Fatalf("ReleaseMesh(hills) = %+v, want the mesh dropped", released)
	}
	if view, ok := ledger.Mesh("hills"); ok || view.Chunk != "" {
		t.Fatalf("Mesh(hills) after release = %+v/%v, want no mesh", view, ok)
	}
	stats := ledger.Stats()
	if stats.Submits != 2 || stats.Releases != 1 || stats.MeshCount != 0 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want two submissions and one release", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestUnmountDropsChunkAndMesh(t *testing.T) {
	ledger := newTerrain(t)
	mountChunk(t, ledger, "hills", 0, 0, 3)
	mountChunk(t, ledger, "ridge", 40, 0, 2)
	submitChunkMesh(t, ledger, "hills", 3, 1)
	report, err := ledger.Unmount("hills")
	if err != nil {
		t.Fatalf("Unmount(hills): %v", err)
	}
	checkTerrainScan(t, report.Scanned, ledger.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.UnmountReport{Chunk: "hills", Level: 3, LevelGeneration: 1, DroppedMesh: true, Revision: 4}) {
		t.Fatalf("Unmount(hills) = %+v, want the mesh dropped with the chunk", report)
	}
	if view, ok := ledger.Chunk("hills"); ok || view.Chunk != "" {
		t.Fatalf("Chunk(hills) = %+v/%v, want the chunk removed", view, ok)
	}
	if got := ledger.ChunkCount(); got != 1 {
		t.Fatalf("ChunkCount() = %d, want 1", got)
	}
	if got := ledger.MeshCount(); got != 0 {
		t.Fatalf("MeshCount() = %d, want 0", got)
	}
	second, err := ledger.Unmount("ridge")
	if err != nil {
		t.Fatalf("Unmount(ridge): %v", err)
	}
	if second.DroppedMesh || second.Revision != 5 {
		t.Fatalf("Unmount(ridge) = %+v, want a chunk without a mesh", second)
	}
	wantTerrainStrings(t, "Chunks()", ledger.Chunks(), nil)
	stats := ledger.Stats()
	if stats.Unmounts != 2 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want two unmounts", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTwoPhaseRemountCommitsAndAborts(t *testing.T) {
	ledger := newTerrain(t)
	mountChunk(t, ledger, "hills", 0, 0, 3)
	view, err := ledger.BeginRemount("hills", 1)
	if err != nil {
		t.Fatalf("BeginRemount(hills, 1): %v", err)
	}
	checkTerrainScan(t, view.Scanned, ledger.Config().MaxScan)
	view.Scanned = 0
	if view != (impl.RemountView{Chunk: "hills", FromLevel: 3, ToLevel: 1, FromGeneration: 1, Revision: 2}) {
		t.Fatalf("BeginRemount(hills, 1) = %+v, want the captured level generation", view)
	}
	if got, ok := ledger.OpenRemount(); !ok || got != view {
		t.Fatalf("OpenRemount() = %+v/%v, want the open remount", got, ok)
	}
	report, err := ledger.CommitRemount("hills")
	if err != nil {
		t.Fatalf("CommitRemount(hills): %v", err)
	}
	checkTerrainScan(t, report.Scanned, ledger.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.RemountReport{Chunk: "hills", FromLevel: 3, ToLevel: 1, FromGeneration: 1, NewGeneration: 2, Committed: true, Revision: 3}) {
		t.Fatalf("CommitRemount(hills) = %+v, want the remount committed", report)
	}
	if got, ok := ledger.OpenRemount(); ok || got.Chunk != "" {
		t.Fatalf("OpenRemount() after commit = %+v/%v, want no remount", got, ok)
	}
	mountChunk(t, ledger, "ridge", 40, 0, 2)
	second, err := ledger.BeginRemount("ridge", 4)
	if err != nil {
		t.Fatalf("BeginRemount(ridge, 4): %v", err)
	}
	second.Scanned = 0
	if second != (impl.RemountView{Chunk: "ridge", FromLevel: 2, ToLevel: 4, FromGeneration: 1, Revision: 5}) {
		t.Fatalf("BeginRemount(ridge, 4) = %+v, want the second remount", second)
	}
	aborted, err := ledger.AbortRemount("ridge")
	if err != nil {
		t.Fatalf("AbortRemount(ridge): %v", err)
	}
	if aborted.Scanned < 1 || aborted.Scanned > ledger.Config().MaxScan {
		t.Fatalf("AbortRemount inspected %d chunks, want within the budget", aborted.Scanned)
	}
	aborted.Scanned = 0
	if aborted != (impl.RemountReport{Chunk: "ridge", FromLevel: 2, ToLevel: 4, FromGeneration: 1, NewGeneration: 1, Aborted: true, Revision: 6}) {
		t.Fatalf("AbortRemount(ridge) = %+v, want the remount aborted", aborted)
	}
	if view, ok := ledger.Chunk("ridge"); !ok || view.Level != 2 || view.LevelGeneration != 1 {
		t.Fatalf("Chunk(ridge) = %+v/%v, want the level kept", view, ok)
	}
	stats := ledger.Stats()
	if stats.Begins != 2 || stats.Commits != 1 || stats.Aborts != 1 || stats.Remounts != 1 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want one committed and one aborted remount", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedMountsAndUnmounts(t *testing.T) {
	ledger := newTerrain(t)
	if _, err := ledger.Mount("", 0, 0, 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Mount with an empty chunk = %v, want ErrArgument", err)
	}
	if _, err := ledger.Mount("hills", 0, 0, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Mount at level zero = %v, want ErrArgument", err)
	}
	if _, err := ledger.Mount("hills", 0, 0, 5); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Mount above the level range = %v, want ErrArgument", err)
	}
	mountChunk(t, ledger, "hills", 0, 0, 2)
	if _, err := ledger.Unmount(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Unmount with an empty chunk = %v, want ErrArgument", err)
	}
	if _, err := ledger.Unmount("ghost"); !errors.Is(err, impl.ErrUnknownChunk) {
		t.Fatalf("Unmount of an unknown chunk = %v, want ErrUnknownChunk", err)
	}
	stats := ledger.Stats()
	if stats.Mounts != 1 || stats.Rejected != 5 || stats.Revision != 1 {
		t.Fatalf("Stats() = %+v, want one mount and five rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedMeshOperations(t *testing.T) {
	ledger := newTerrain(t)
	mountChunk(t, ledger, "hills", 0, 0, 3)
	if _, err := ledger.SubmitMesh("", 3, 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SubmitMesh with an empty chunk = %v, want ErrArgument", err)
	}
	if _, err := ledger.SubmitMesh("ghost", 3, 1); !errors.Is(err, impl.ErrUnknownChunk) {
		t.Fatalf("SubmitMesh for an unknown chunk = %v, want ErrUnknownChunk", err)
	}
	if _, err := ledger.SubmitMesh("hills", 5, 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SubmitMesh above the level range = %v, want ErrArgument", err)
	}
	submitChunkMesh(t, ledger, "hills", 3, 1)
	if _, err := ledger.ReleaseMesh("hills"); err != nil {
		t.Fatalf("ReleaseMesh(hills): %v", err)
	}
	if _, err := ledger.ReleaseMesh("hills"); !errors.Is(err, impl.ErrNoMesh) {
		t.Fatalf("repeated ReleaseMesh = %v, want ErrNoMesh", err)
	}
	stats := ledger.Stats()
	if stats.Submits != 1 || stats.Releases != 1 || stats.Rejected != 4 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want one submission and four rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedRemountState(t *testing.T) {
	ledger := newTerrain(t)
	mountChunk(t, ledger, "hills", 0, 0, 3)
	if _, err := ledger.BeginRemount("", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginRemount with an empty chunk = %v, want ErrArgument", err)
	}
	if _, err := ledger.BeginRemount("ghost", 1); !errors.Is(err, impl.ErrUnknownChunk) {
		t.Fatalf("BeginRemount for an unknown chunk = %v, want ErrUnknownChunk", err)
	}
	if _, err := ledger.BeginRemount("hills", 5); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginRemount above the level range = %v, want ErrArgument", err)
	}
	if _, err := ledger.BeginRemount("hills", 1); err != nil {
		t.Fatalf("BeginRemount(hills, 1): %v", err)
	}
	if _, err := ledger.BeginRemount("hills", 2); !errors.Is(err, impl.ErrRemountBusy) {
		t.Fatalf("second BeginRemount while one is open = %v, want ErrRemountBusy", err)
	}
	if _, err := ledger.CommitRemount("ghost"); !errors.Is(err, impl.ErrUnknownChunk) {
		t.Fatalf("CommitRemount for an unknown chunk = %v, want ErrUnknownChunk", err)
	}
	if _, err := ledger.CommitRemount("hills"); err != nil {
		t.Fatalf("CommitRemount(hills): %v", err)
	}
	if _, err := ledger.CommitRemount("hills"); !errors.Is(err, impl.ErrNoRemount) {
		t.Fatalf("CommitRemount after a commit = %v, want ErrNoRemount", err)
	}
	if _, err := ledger.AbortRemount("hills"); !errors.Is(err, impl.ErrNoRemount) {
		t.Fatalf("AbortRemount after a commit = %v, want ErrNoRemount", err)
	}
	if _, err := ledger.CommitRemount(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CommitRemount with an empty chunk = %v, want ErrArgument", err)
	}
	stats := ledger.Stats()
	if stats.Begins != 1 || stats.Commits != 1 || stats.Rejected != 8 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want one commit and eight rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestChunkResidentAndMeshQuotas(t *testing.T) {
	cfg := impl.Config{MaxChunks: 4, MaxResident: 2, MaxMeshes: 1, MaxLevel: 4, MaxScan: 16}
	ledger := impl.NewTerrainChunkLOD(cfg)
	mountChunk(t, ledger, "c-1", 0, 0, 1)
	mountChunk(t, ledger, "c-2", 20, 0, 1)
	if _, err := ledger.Mount("c-3", 40, 0, 1); !errors.Is(err, impl.ErrResidentLimit) {
		t.Fatalf("Mount past the resident budget = %v, want ErrResidentLimit", err)
	}
	submitChunkMesh(t, ledger, "c-1", 1, 1)
	if _, err := ledger.SubmitMesh("c-2", 1, 1); !errors.Is(err, impl.ErrMeshLimit) {
		t.Fatalf("SubmitMesh past the mesh capacity = %v, want ErrMeshLimit", err)
	}
	if _, err := ledger.Unmount("c-2"); err != nil {
		t.Fatalf("Unmount(c-2): %v", err)
	}
	mountChunk(t, ledger, "c-3", 40, 0, 1)
	tightChunks := cfg
	tightChunks.MaxChunks = 2
	if err := ledger.Configure(tightChunks); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the resident chunks = %v, want ErrConfig", err)
	}
	stats := ledger.Stats()
	if stats.Mounts != 3 || stats.Rejected != 3 || stats.MeshCount != 1 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want three mounts and three rejections", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{Chunks: 3, Resident: 3, Meshes: 1, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want three residents and one mesh", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSweepRespectsScanBudget(t *testing.T) {
	cfg := impl.Config{MaxChunks: 8, MaxResident: 6, MaxMeshes: 6, MaxLevel: 4, MaxScan: 2}
	ledger := impl.NewTerrainChunkLOD(cfg)
	mountChunk(t, ledger, "c-1", 0, 0, 3)
	mountChunk(t, ledger, "c-2", 40, 0, 3)
	mountChunk(t, ledger, "c-3", 200, 0, 3)
	view, err := ledger.SetView(0, 0, 100)
	if err != nil {
		t.Fatalf("SetView: %v", err)
	}
	if view.Scanned < 0 || view.Scanned > cfg.MaxScan {
		t.Fatalf("SetView inspected %d chunks, want within %d", view.Scanned, cfg.MaxScan)
	}
	first, err := ledger.Sweep()
	if err != nil {
		t.Fatalf("first Sweep: %v", err)
	}
	if first.Scanned < 1 || first.Scanned > cfg.MaxScan {
		t.Fatalf("first Sweep inspected %d chunks, want within %d", first.Scanned, cfg.MaxScan)
	}
	second, err := ledger.Sweep()
	if err != nil {
		t.Fatalf("second Sweep: %v", err)
	}
	if second.Scanned < 1 || second.Scanned > cfg.MaxScan {
		t.Fatalf("second Sweep inspected %d chunks, want within %d", second.Scanned, cfg.MaxScan)
	}
	if got := ledger.ResidentCount(); got != 2 {
		t.Fatalf("ResidentCount() = %d, want 2 after the two passes", got)
	}
	if view, ok := ledger.Chunk("c-3"); ok || view.Chunk != "" {
		t.Fatalf("Chunk(c-3) = %+v/%v, want the far chunk evicted", view, ok)
	}
	if got := ledger.Stats().Scanned; got != second.Scanned {
		t.Fatalf("Stats().Scanned = %d, want the last pass's %d", got, second.Scanned)
	}
	if got := ledger.LastSweep(); got != second {
		t.Fatalf("LastSweep() = %+v, want %+v", got, second)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	source := newTerrain(t)
	mountChunk(t, source, "hills", 0, 0, 3)
	mountChunk(t, source, "ridge", 40, 0, 2)
	submitChunkMesh(t, source, "hills", 3, 1)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewTerrainChunkLOD(impl.Config{MaxChunks: 10, MaxResident: 8, MaxMeshes: 8, MaxLevel: 6, MaxScan: 24})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testTerrainConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 3 {
		t.Fatalf("Generation() after restore = %d, want 3", got)
	}
	if view, ok := fresh.Chunk("hills"); !ok || view != (impl.ChunkView{Chunk: "hills", X: 0, Y: 0, Level: 3, LevelGeneration: 1, Resident: true, HasMesh: true, Revision: 1}) {
		t.Fatalf("Chunk(hills) after restore = %+v/%v, want the first level with a mesh", view, ok)
	}
	if view, ok := fresh.Chunk("ridge"); !ok || view.HasMesh || view.Level != 2 {
		t.Fatalf("Chunk(ridge) after restore = %+v/%v, want the second level without a mesh", view, ok)
	}
	if view, ok := fresh.Mesh("hills"); !ok || view != (impl.MeshView{Chunk: "hills", Level: 3, LevelGeneration: 1, Handle: "m-1", Revision: 2}) {
		t.Fatalf("Mesh(hills) after restore = %+v/%v, want the snapshot mesh", view, ok)
	}
	if got := fresh.MeshCount(); got != 1 {
		t.Fatalf("MeshCount() after restore = %d, want 1", got)
	}
	if got := fresh.Summary(); got != (impl.Summary{Chunks: 2, Resident: 2, Meshes: 1, Revision: 3}) {
		t.Fatalf("Summary() after restore = %+v, want two chunks and one mesh", got)
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Mounts != 2 || stats.Submits != 1 || stats.Revision != 3 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	released, err := fresh.ReleaseMesh("hills")
	if err != nil {
		t.Fatalf("ReleaseMesh after restore: %v", err)
	}
	if released.Revision != 4 || released.Handle != "m-1" {
		t.Fatalf("ReleaseMesh after restore = %+v, want revision 4", released)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRejectsMalformedPayloads(t *testing.T) {
	source := newTerrain(t)
	mountChunk(t, source, "hills", 0, 0, 3)
	submitChunkMesh(t, source, "hills", 3, 1)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := impl.NewTerrainChunkLOD(testTerrainConfig())
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-terrain-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := fresh.Chunk("hills"); !ok || view.Level != 3 || view.LevelGeneration != 1 || !view.HasMesh {
			t.Fatalf("Chunk(hills) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
		if got := fresh.MeshCount(); got != 1 {
			t.Fatalf("MeshCount() after rejected payload %d = %d, want 1", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := fresh.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 2", got)
	}
	mountChunk(t, fresh, "ridge", 40, 0, 2)
	if got := fresh.Generation(); got != 3 {
		t.Fatalf("Generation() after one more mount = %d, want 3", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelMountsOnDistinctChunks(t *testing.T) {
	ledger := newTerrain(t)
	const workers = 4
	var wg sync.WaitGroup
	failures := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			if _, err := ledger.Mount(fmt.Sprintf("c-%d", index), index*10, 0, 1); err != nil {
				failures <- err
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Mount: %v", err)
	}
	if got := ledger.ChunkCount(); got != workers {
		t.Fatalf("ChunkCount() = %d, want %d", got, workers)
	}
	if got := ledger.ResidentCount(); got != workers {
		t.Fatalf("ResidentCount() = %d, want %d", got, workers)
	}
	wantTerrainStrings(t, "Chunks()", ledger.Chunks(), []string{"c-0", "c-1", "c-2", "c-3"})
	for i := 0; i < workers; i++ {
		view, ok := ledger.Chunk(fmt.Sprintf("c-%d", i))
		if !ok || view.X != i*10 || view.Level != 1 || view.LevelGeneration != 1 {
			t.Fatalf("Chunk(c-%d) = %+v/%v, want a fresh level generation", i, view, ok)
		}
	}
	stats := ledger.Stats()
	if stats.Mounts != workers || stats.Rejected != 0 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want four parallel mounts", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
