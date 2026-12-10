package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-voxel-remesh-queue"
)

func testRemeshConfig() impl.Config {
	return impl.Config{
		MaxChunks: 6,
		MaxDirty:  6,
		MaxVoxels: 64,
		MaxCoord:  64,
		MaxScan:   32,
	}
}

func newRemeshQueue(t *testing.T) *impl.VoxelRemeshQueue {
	t.Helper()
	return impl.NewVoxelRemeshQueue(testRemeshConfig())
}

func editVoxel(t *testing.T, queue *impl.VoxelRemeshQueue, chunk string, x, y, z int32) impl.EditReceipt {
	t.Helper()
	receipt, err := queue.Edit(chunk, x, y, z)
	if err != nil {
		t.Fatalf("Edit(%s, %d, %d, %d): %v", chunk, x, y, z, err)
	}
	return receipt
}

func enqueueChunk(t *testing.T, queue *impl.VoxelRemeshQueue, chunk string, generation uint64) impl.EnqueueReceipt {
	t.Helper()
	receipt, err := queue.Enqueue(chunk, generation)
	if err != nil {
		t.Fatalf("Enqueue(%s, %d): %v", chunk, generation, err)
	}
	checkScanned(t, receipt.Scanned, queue.Config().MaxScan)
	return receipt
}

func beginRemesh(t *testing.T, queue *impl.VoxelRemeshQueue, chunk string, generation uint64) impl.RemeshView {
	t.Helper()
	view, err := queue.BeginRemesh(chunk, generation)
	if err != nil {
		t.Fatalf("BeginRemesh(%s, %d): %v", chunk, generation, err)
	}
	return view
}

func commitRemesh(t *testing.T, queue *impl.VoxelRemeshQueue, chunk string) impl.RemeshReport {
	t.Helper()
	report, err := queue.CommitRemesh(chunk)
	if err != nil {
		t.Fatalf("CommitRemesh(%s): %v", chunk, err)
	}
	checkScanned(t, report.Scanned, queue.Config().MaxScan)
	return report
}

func abortRemesh(t *testing.T, queue *impl.VoxelRemeshQueue, chunk string) impl.RemeshReport {
	t.Helper()
	report, err := queue.AbortRemesh(chunk)
	if err != nil {
		t.Fatalf("AbortRemesh(%s): %v", chunk, err)
	}
	checkScanned(t, report.Scanned, queue.Config().MaxScan)
	return report
}

func unloadChunk(t *testing.T, queue *impl.VoxelRemeshQueue, chunk string) impl.UnloadReport {
	t.Helper()
	report, err := queue.Unload(chunk)
	if err != nil {
		t.Fatalf("Unload(%s): %v", chunk, err)
	}
	return report
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func wantStrings(t *testing.T, what string, got, want []string) {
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

func TestNewQueueReportsEmptyState(t *testing.T) {
	queue := impl.NewVoxelRemeshQueue(testRemeshConfig())
	if got := queue.Config(); got != testRemeshConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testRemeshConfig())
	}
	if got := queue.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := queue.Chunks(); len(got) != 0 {
		t.Fatalf("Chunks() = %v, want none", got)
	}
	if got := queue.ResidentCount(); got != 0 {
		t.Fatalf("ResidentCount() = %d, want 0", got)
	}
	if got := queue.DirtyChunks(); len(got) != 0 {
		t.Fatalf("DirtyChunks() = %v, want none", got)
	}
	if got := queue.DirtyCount(); got != 0 {
		t.Fatalf("DirtyCount() = %d, want 0", got)
	}
	if got := queue.QueueLen(); got != 0 {
		t.Fatalf("QueueLen() = %d, want 0", got)
	}
	if view, ok := queue.Chunk("chunk-1"); ok || view.Chunk != "" {
		t.Fatalf("Chunk(chunk-1) = %+v/%v, want an unknown chunk", view, ok)
	}
	if view, ok := queue.OpenRemesh("chunk-1"); ok || view.Chunk != "" {
		t.Fatalf("OpenRemesh(chunk-1) = %+v/%v, want no pass", view, ok)
	}
	if view, ok := queue.MeshOf("chunk-1", 1); ok || view.Chunk != "" {
		t.Fatalf("MeshOf(chunk-1) = %+v/%v, want no mesh", view, ok)
	}
	if got := queue.Published(); len(got) != 0 {
		t.Fatalf("Published() = %v, want none", got)
	}
	if got := queue.PublishedCount(); got != 0 {
		t.Fatalf("PublishedCount() = %d, want 0", got)
	}
	if got := queue.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := queue.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := queue.LastEdit(); got != (impl.EditReceipt{}) {
		t.Fatalf("LastEdit() = %+v, want zero", got)
	}
	if got := queue.LastEnqueue(); got != (impl.EnqueueReceipt{}) {
		t.Fatalf("LastEnqueue() = %+v, want zero", got)
	}
	if got := queue.LastRemesh(); got != (impl.RemeshReport{}) {
		t.Fatalf("LastRemesh() = %+v, want zero", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate() on an empty queue: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	queue := newRemeshQueue(t)
	editVoxel(t, queue, "chunk-1", 0, 0, 0)
	editVoxel(t, queue, "chunk-2", 1, 1, 1)
	tight := testRemeshConfig()
	tight.MaxChunks = 1
	if err := queue.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the resident chunks = %v, want ErrConfig", err)
	}
	if got := queue.Config(); got != testRemeshConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	wide := impl.Config{MaxChunks: 8, MaxDirty: 8, MaxVoxels: 128, MaxCoord: 128, MaxScan: 40}
	if err := queue.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := queue.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if err := queue.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := wide
	negative.MaxVoxels = -1
	if err := queue.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative voxel budget = %v, want ErrConfig", err)
	}
	if err := queue.Configure(testRemeshConfig()); err != nil {
		t.Fatalf("Configure back to the test bounds: %v", err)
	}
	if got := queue.Stats(); got.Rejected != 3 || got.Chunks != 2 || got.Revision != 2 {
		t.Fatalf("Stats() = %+v, want two chunks and three rejections", got)
	}
	if got := queue.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want accepted configures to leave it at 2", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEditCreatesResidentChunk(t *testing.T) {
	queue := newRemeshQueue(t)
	receipt := editVoxel(t, queue, "chunk-1", 1, 2, 3)
	want := impl.EditReceipt{Chunk: "chunk-1", X: 1, Y: 2, Z: 3, Edits: 1, Dirty: true, Generation: 1, Revision: 1}
	if receipt != want {
		t.Fatalf("Edit(chunk-1, 1, 2, 3) = %+v, want %+v", receipt, want)
	}
	if view, ok := queue.Chunk("chunk-1"); !ok || view != (impl.ChunkView{
		Chunk: "chunk-1", Resident: true, Dirty: true, Edits: 1, Voxels: 1, Generation: 1, Revision: 1,
	}) {
		t.Fatalf("Chunk(chunk-1) = %+v/%v, want one resident dirty chunk", view, ok)
	}
	wantStrings(t, "Chunks()", queue.Chunks(), []string{"chunk-1"})
	if got := queue.ResidentCount(); got != 1 {
		t.Fatalf("ResidentCount() = %d, want 1", got)
	}
	if got := queue.DirtyCount(); got != 0 {
		t.Fatalf("DirtyCount() = %d, want 0 before the chunk is queued", got)
	}
	if got := queue.Summary(); got != (impl.Summary{Chunks: 1, Resident: 1, Edits: 1, Revision: 1}) {
		t.Fatalf("Summary() = %+v, want one resident chunk with one edit", got)
	}
	if got := queue.Stats().Edits; got != 1 {
		t.Fatalf("Stats().Edits = %d, want 1", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEnqueueAndRemeshPublishes(t *testing.T) {
	queue := newRemeshQueue(t)
	editVoxel(t, queue, "chunk-1", 1, 2, 3)
	queued := enqueueChunk(t, queue, "chunk-1", 1)
	queued.Scanned = 0
	if queued != (impl.EnqueueReceipt{
		Chunk: "chunk-1", Generation: 1, Dirty: 1, Merged: false, Revision: 2,
	}) {
		t.Fatalf("Enqueue(chunk-1, 1) = %+v, want one dirty entry at revision 2", queued)
	}
	wantStrings(t, "DirtyChunks()", queue.DirtyChunks(), []string{"chunk-1"})
	if got := queue.DirtyCount(); got != 1 {
		t.Fatalf("DirtyCount() = %d, want 1", got)
	}
	if got := queue.Summary(); got != (impl.Summary{Chunks: 1, Resident: 1, Dirty: 1, Edits: 1, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want one dirty chunk", got)
	}
	if view := beginRemesh(t, queue, "chunk-1", 1); view != (impl.RemeshView{
		Chunk: "chunk-1", Generation: 1, Voxels: 1, Open: true, Revision: 3,
	}) {
		t.Fatalf("BeginRemesh(chunk-1, 1) = %+v, want an open pass", view)
	}
	if view, ok := queue.OpenRemesh("chunk-1"); !ok || view.Chunk != "chunk-1" || !view.Open {
		t.Fatalf("OpenRemesh(chunk-1) = %+v/%v, want the open pass", view, ok)
	}
	if got := queue.DirtyCount(); got != 0 {
		t.Fatalf("DirtyCount() after the pass opened = %d, want 0", got)
	}
	committed := commitRemesh(t, queue, "chunk-1")
	committed.Scanned = 0
	if committed != (impl.RemeshReport{
		Chunk: "chunk-1", Generation: 1, Voxels: 1, Published: true, Dirty: 0, Revision: 4,
	}) {
		t.Fatalf("CommitRemesh(chunk-1) = %+v, want one published mesh", committed)
	}
	if mesh, ok := queue.MeshOf("chunk-1", 1); !ok || mesh != (impl.MeshView{
		Chunk: "chunk-1", Generation: 1, Voxels: 1, Revision: 4,
	}) {
		t.Fatalf("MeshOf(chunk-1, 1) = %+v/%v, want the published mesh", mesh, ok)
	}
	wantStrings(t, "Published()", queue.Published(), []string{"chunk-1"})
	if got := queue.PublishedCount(); got != 1 {
		t.Fatalf("PublishedCount() = %d, want 1", got)
	}
	if view, ok := queue.Chunk("chunk-1"); !ok || view.Dirty || !view.Resident {
		t.Fatalf("Chunk(chunk-1) = %+v/%v, want a clean resident chunk", view, ok)
	}
	if got := queue.Summary(); got != (impl.Summary{
		Chunks: 1, Resident: 1, Published: 1, Edits: 1, Revision: 4,
	}) {
		t.Fatalf("Summary() = %+v, want one published chunk", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRemeshMultipleChunks(t *testing.T) {
	queue := newRemeshQueue(t)
	editVoxel(t, queue, "chunk-1", 0, 0, 0)
	editVoxel(t, queue, "chunk-2", 1, 1, 1)
	enqueueChunk(t, queue, "chunk-1", 1)
	enqueueChunk(t, queue, "chunk-2", 1)
	beginRemesh(t, queue, "chunk-1", 1)
	commitRemesh(t, queue, "chunk-1")
	beginRemesh(t, queue, "chunk-2", 1)
	commitRemesh(t, queue, "chunk-2")
	wantStrings(t, "Published()", queue.Published(), []string{"chunk-1", "chunk-2"})
	if got := queue.DirtyCount(); got != 0 {
		t.Fatalf("DirtyCount() = %d, want 0", got)
	}
	if got := queue.Summary(); got != (impl.Summary{
		Chunks: 2, Resident: 2, Published: 2, Edits: 2, Revision: 8,
	}) {
		t.Fatalf("Summary() = %+v, want two published chunks", got)
	}
	stats := queue.Stats()
	if stats.Publishes != 2 || stats.RemeshDone != 2 || stats.Voids != 0 {
		t.Fatalf("Stats() = %+v, want two completed passes and no voids", stats)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAbortRemeshRequeuesChunk(t *testing.T) {
	queue := newRemeshQueue(t)
	editVoxel(t, queue, "chunk-1", 2, 3, 4)
	enqueueChunk(t, queue, "chunk-1", 1)
	beginRemesh(t, queue, "chunk-1", 1)
	report := abortRemesh(t, queue, "chunk-1")
	report.Scanned = 0
	if report != (impl.RemeshReport{
		Chunk: "chunk-1", Generation: 1, Voxels: 1, Aborted: true, Dirty: 1, Revision: 4,
	}) {
		t.Fatalf("AbortRemesh(chunk-1) = %+v, want the chunk back in the queue", report)
	}
	wantStrings(t, "DirtyChunks()", queue.DirtyChunks(), []string{"chunk-1"})
	if got := queue.DirtyCount(); got != 1 {
		t.Fatalf("DirtyCount() = %d, want 1", got)
	}
	if view, ok := queue.Chunk("chunk-1"); !ok || !view.Dirty || !view.Resident {
		t.Fatalf("Chunk(chunk-1) = %+v/%v, want a resident dirty chunk", view, ok)
	}
	if _, err := queue.CommitRemesh("chunk-1"); !errors.Is(err, impl.ErrNoRemesh) {
		t.Fatalf("CommitRemesh after an abort = %v, want ErrNoRemesh", err)
	}
	beginRemesh(t, queue, "chunk-1", 1)
	commitRemesh(t, queue, "chunk-1")
	if got := queue.PublishedCount(); got != 1 {
		t.Fatalf("PublishedCount() = %d, want 1", got)
	}
	if got := queue.Stats().Aborts; got != 1 {
		t.Fatalf("Stats().Aborts = %d, want 1", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestUnloadDropsChunkAndMesh(t *testing.T) {
	queue := newRemeshQueue(t)
	editVoxel(t, queue, "chunk-1", 0, 0, 0)
	enqueueChunk(t, queue, "chunk-1", 1)
	beginRemesh(t, queue, "chunk-1", 1)
	commitRemesh(t, queue, "chunk-1")
	report := unloadChunk(t, queue, "chunk-1")
	if report != (impl.UnloadReport{Chunk: "chunk-1", Edits: 1, Dropped: 0, Published: 1, Revision: 5}) {
		t.Fatalf("Unload(chunk-1) = %+v, want the published mesh removed", report)
	}
	if got := queue.ResidentCount(); got != 0 {
		t.Fatalf("ResidentCount() = %d, want 0", got)
	}
	if got := queue.PublishedCount(); got != 0 {
		t.Fatalf("PublishedCount() = %d, want 0", got)
	}
	if _, ok := queue.MeshOf("chunk-1", 1); ok {
		t.Fatalf("MeshOf(chunk-1) still reports a mesh for an unloaded chunk")
	}
	if _, ok := queue.Chunk("chunk-1"); ok {
		t.Fatalf("Chunk(chunk-1) still reports an unloaded chunk")
	}
	editVoxel(t, queue, "chunk-2", 1, 1, 1)
	plain := unloadChunk(t, queue, "chunk-2")
	if plain != (impl.UnloadReport{Chunk: "chunk-2", Edits: 1, Dropped: 0, Published: 0, Revision: 7}) {
		t.Fatalf("Unload(chunk-2) = %+v, want a chunk that never entered the queue removed", plain)
	}
	if got := queue.DirtyCount(); got != 0 {
		t.Fatalf("DirtyCount() = %d, want 0", got)
	}
	if got := queue.Stats().Unloads; got != 2 {
		t.Fatalf("Stats().Unloads = %d, want 2", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedEdits(t *testing.T) {
	queue := impl.NewVoxelRemeshQueue(impl.Config{
		MaxChunks: 2,
		MaxDirty:  2,
		MaxVoxels: 8,
		MaxCoord:  8,
		MaxScan:   16,
	})
	if _, err := queue.Edit("", 0, 0, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Edit with an empty chunk = %v, want ErrArgument", err)
	}
	if _, err := queue.Edit("chunk-1", 9, 0, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Edit past the coordinate bound = %v, want ErrArgument", err)
	}
	if _, err := queue.Edit("chunk-1", 0, -9, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Edit below the coordinate bound = %v, want ErrArgument", err)
	}
	if got := queue.ResidentCount(); got != 0 {
		t.Fatalf("ResidentCount() after rejected edits = %d, want 0", got)
	}
	editVoxel(t, queue, "chunk-1", 0, 0, 0)
	editVoxel(t, queue, "chunk-2", 0, 0, 0)
	if _, err := queue.Edit("chunk-3", 0, 0, 0); !errors.Is(err, impl.ErrChunkLimit) {
		t.Fatalf("Edit past the chunk cap = %v, want ErrChunkLimit", err)
	}
	if got := queue.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if got := queue.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected edits to leave it at 2", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedEnqueue(t *testing.T) {
	queue := newRemeshQueue(t)
	if _, err := queue.Enqueue("ghost", 1); !errors.Is(err, impl.ErrUnknownChunk) {
		t.Fatalf("Enqueue for an unknown chunk = %v, want ErrUnknownChunk", err)
	}
	editVoxel(t, queue, "chunk-1", 0, 0, 0)
	enqueueChunk(t, queue, "chunk-1", 1)
	beginRemesh(t, queue, "chunk-1", 1)
	commitRemesh(t, queue, "chunk-1")
	if _, err := queue.Enqueue("chunk-1", 1); !errors.Is(err, impl.ErrCleanChunk) {
		t.Fatalf("Enqueue for a chunk with no pending edits = %v, want ErrCleanChunk", err)
	}
	small := impl.NewVoxelRemeshQueue(impl.Config{
		MaxChunks: 4,
		MaxDirty:  2,
		MaxVoxels: 8,
		MaxCoord:  8,
		MaxScan:   16,
	})
	editVoxel(t, small, "chunk-1", 0, 0, 0)
	editVoxel(t, small, "chunk-2", 0, 0, 0)
	editVoxel(t, small, "chunk-3", 0, 0, 0)
	enqueueChunk(t, small, "chunk-1", 1)
	enqueueChunk(t, small, "chunk-2", 1)
	if _, err := small.Enqueue("chunk-3", 1); !errors.Is(err, impl.ErrDirtyLimit) {
		t.Fatalf("Enqueue past the dirty cap = %v, want ErrDirtyLimit", err)
	}
	if got := small.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedRemesh(t *testing.T) {
	queue := newRemeshQueue(t)
	if _, err := queue.BeginRemesh("ghost", 1); !errors.Is(err, impl.ErrUnknownChunk) {
		t.Fatalf("BeginRemesh for an unknown chunk = %v, want ErrUnknownChunk", err)
	}
	editVoxel(t, queue, "chunk-1", 0, 0, 0)
	if _, err := queue.BeginRemesh("chunk-1", 1); !errors.Is(err, impl.ErrNotDirty) {
		t.Fatalf("BeginRemesh for a chunk outside the queue = %v, want ErrNotDirty", err)
	}
	enqueueChunk(t, queue, "chunk-1", 1)
	beginRemesh(t, queue, "chunk-1", 1)
	if _, err := queue.BeginRemesh("chunk-1", 1); !errors.Is(err, impl.ErrRemeshOpen) {
		t.Fatalf("BeginRemesh while a pass is open = %v, want ErrRemeshOpen", err)
	}
	if _, err := queue.CommitRemesh("ghost"); !errors.Is(err, impl.ErrUnknownChunk) {
		t.Fatalf("CommitRemesh for an unknown chunk = %v, want ErrUnknownChunk", err)
	}
	abortRemesh(t, queue, "chunk-1")
	if _, err := queue.CommitRemesh("chunk-1"); !errors.Is(err, impl.ErrNoRemesh) {
		t.Fatalf("CommitRemesh after an abort = %v, want ErrNoRemesh", err)
	}
	if got := queue.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestChunkDirtyAndVoxelQuotas(t *testing.T) {
	queue := impl.NewVoxelRemeshQueue(impl.Config{
		MaxChunks: 3,
		MaxDirty:  2,
		MaxVoxels: 4,
		MaxCoord:  16,
		MaxScan:   16,
	})
	editVoxel(t, queue, "chunk-1", 0, 0, 0)
	editVoxel(t, queue, "chunk-2", 0, 0, 0)
	editVoxel(t, queue, "chunk-3", 0, 0, 0)
	if _, err := queue.Edit("chunk-4", 0, 0, 0); !errors.Is(err, impl.ErrChunkLimit) {
		t.Fatalf("Edit past the chunk cap = %v, want ErrChunkLimit", err)
	}
	enqueueChunk(t, queue, "chunk-1", 1)
	enqueueChunk(t, queue, "chunk-2", 1)
	if _, err := queue.Enqueue("chunk-3", 1); !errors.Is(err, impl.ErrDirtyLimit) {
		t.Fatalf("Enqueue past the dirty cap = %v, want ErrDirtyLimit", err)
	}
	beginRemesh(t, queue, "chunk-1", 1)
	commitRemesh(t, queue, "chunk-1")
	for i := 0; i < 4; i++ {
		editVoxel(t, queue, "chunk-3", int32(i), 0, 0)
	}
	enqueueChunk(t, queue, "chunk-3", 5)
	if _, err := queue.BeginRemesh("chunk-3", 5); !errors.Is(err, impl.ErrVoxelBudget) {
		t.Fatalf("BeginRemesh above the voxel budget = %v, want ErrVoxelBudget", err)
	}
	if got := queue.DirtyCount(); got != 2 {
		t.Fatalf("DirtyCount() after the budget rejection = %d, want 2", got)
	}
	if got := queue.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRemeshScanAndVoxelBudget(t *testing.T) {
	queue := newRemeshQueue(t)
	editVoxel(t, queue, "chunk-1", 0, 0, 0)
	editVoxel(t, queue, "chunk-1", 1, 0, 0)
	editVoxel(t, queue, "chunk-1", 2, 0, 0)
	enqueueChunk(t, queue, "chunk-1", 3)
	view := beginRemesh(t, queue, "chunk-1", 3)
	if view.Voxels != 3 {
		t.Fatalf("BeginRemesh(chunk-1) = %+v, want three voxels", view)
	}
	if view.Voxels > testRemeshConfig().MaxVoxels {
		t.Fatalf("BeginRemesh reported %d voxels, want at most %d", view.Voxels, testRemeshConfig().MaxVoxels)
	}
	report := commitRemesh(t, queue, "chunk-1")
	if report.Voxels != 3 || !report.Published {
		t.Fatalf("CommitRemesh(chunk-1) = %+v, want three published voxels", report)
	}
	stats := queue.Stats()
	if stats.Voxels != 3 {
		t.Fatalf("Stats().Voxels = %d, want the last pass voxel count", stats.Voxels)
	}
	if stats.Scanned < 1 || stats.Scanned > testRemeshConfig().MaxScan {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", stats.Scanned, testRemeshConfig().MaxScan)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	source := newRemeshQueue(t)
	editVoxel(t, source, "chunk-1", 1, 2, 3)
	editVoxel(t, source, "chunk-2", 4, 5, 6)
	enqueueChunk(t, source, "chunk-1", 1)
	enqueueChunk(t, source, "chunk-2", 1)
	beginRemesh(t, source, "chunk-1", 1)
	commitRemesh(t, source, "chunk-1")
	wantSummary := source.Summary()
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewVoxelRemeshQueue(impl.Config{
		MaxChunks: 10,
		MaxDirty:  10,
		MaxVoxels: 128,
		MaxCoord:  128,
		MaxScan:   50,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testRemeshConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testRemeshConfig())
	}
	if got := fresh.Generation(); got != 6 {
		t.Fatalf("Generation() after restore = %d, want 6", got)
	}
	if got := fresh.ResidentCount(); got != 2 {
		t.Fatalf("ResidentCount() after restore = %d, want 2", got)
	}
	wantStrings(t, "DirtyChunks() after restore", fresh.DirtyChunks(), []string{"chunk-2"})
	if got := fresh.PublishedCount(); got != 1 {
		t.Fatalf("PublishedCount() after restore = %d, want 1", got)
	}
	if mesh, ok := fresh.MeshOf("chunk-1", 1); !ok || mesh.Voxels != 1 {
		t.Fatalf("MeshOf(chunk-1, 1) after restore = %+v/%v, want the published mesh", mesh, ok)
	}
	if got := fresh.Summary(); got != wantSummary {
		t.Fatalf("Summary() after restore = %+v, want %+v", got, wantSummary)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	beginRemesh(t, fresh, "chunk-2", 1)
	commitRemesh(t, fresh, "chunk-2")
	if got := fresh.PublishedCount(); got != 2 {
		t.Fatalf("PublishedCount() after one more pass = %d, want 2", got)
	}
	if got := fresh.Generation(); got != 8 {
		t.Fatalf("Generation() after one more pass = %d, want 8", got)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-remesh-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.PublishedCount(); got != 2 {
			t.Fatalf("PublishedCount() after rejected payload %d = %d, want it unchanged", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := fresh.Generation(); got != 8 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 8", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelEditsOnDistinctChunks(t *testing.T) {
	queue := newRemeshQueue(t)
	var wg sync.WaitGroup
	failures := make(chan error, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			chunk := "chunk-" + string(rune('0'+index))
			if _, err := queue.Edit(chunk, int32(index), 0, 0); err != nil {
				failures <- err
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Edit: %v", err)
	}
	if got := queue.ResidentCount(); got != 6 {
		t.Fatalf("ResidentCount() = %d, want 6", got)
	}
	var queueWG sync.WaitGroup
	queueFailures := make(chan error, 6)
	for i := 0; i < 6; i++ {
		queueWG.Add(1)
		go func(index int) {
			defer queueWG.Done()
			chunk := "chunk-" + string(rune('0'+index))
			if _, err := queue.Enqueue(chunk, 1); err != nil {
				queueFailures <- err
			}
		}(i)
	}
	queueWG.Wait()
	close(queueFailures)
	for err := range queueFailures {
		t.Fatalf("Enqueue: %v", err)
	}
	if got := queue.DirtyCount(); got != 6 {
		t.Fatalf("DirtyCount() = %d, want 6", got)
	}
	var remeshWG sync.WaitGroup
	remeshFailures := make(chan error, 6)
	for i := 0; i < 6; i++ {
		remeshWG.Add(1)
		go func(index int) {
			defer remeshWG.Done()
			chunk := "chunk-" + string(rune('0'+index))
			if _, err := queue.BeginRemesh(chunk, 1); err != nil {
				remeshFailures <- err
				return
			}
			if _, err := queue.CommitRemesh(chunk); err != nil {
				remeshFailures <- err
			}
		}(i)
	}
	remeshWG.Wait()
	close(remeshFailures)
	for err := range remeshFailures {
		t.Fatalf("Remesh: %v", err)
	}
	if got := queue.PublishedCount(); got != 6 {
		t.Fatalf("PublishedCount() = %d, want 6", got)
	}
	if got := queue.DirtyCount(); got != 0 {
		t.Fatalf("DirtyCount() = %d, want 0", got)
	}
	if got := queue.Stats().Publishes; got != 6 {
		t.Fatalf("Stats().Publishes = %d, want 6", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEditCountsAfterSeveralVoxels(t *testing.T) {
	queue := newRemeshQueue(t)
	editVoxel(t, queue, "chunk-1", 1, 2, 3)
	second := editVoxel(t, queue, "chunk-1", 4, 5, 6)
	if second.Edits != 2 || second.Generation != 2 {
		t.Fatalf("second Edit = %+v, want two edits at generation 2", second)
	}
	want := impl.EditReceipt{Chunk: "chunk-1", X: 4, Y: 5, Z: 6, Edits: 2, Dirty: true, Generation: 2, Revision: 2}
	if second != want {
		t.Fatalf("second Edit = %+v, want %+v", second, want)
	}
	enqueueChunk(t, queue, "chunk-1", 2)
	view := beginRemesh(t, queue, "chunk-1", 2)
	if view.Voxels != 2 {
		t.Fatalf("BeginRemesh(chunk-1) = %+v, want two voxels", view)
	}
	commitRemesh(t, queue, "chunk-1")
	if mesh, ok := queue.MeshOf("chunk-1", 2); !ok || mesh.Voxels != 2 {
		t.Fatalf("MeshOf(chunk-1, 2) = %+v/%v, want two voxels", mesh, ok)
	}
	if view, ok := queue.Chunk("chunk-1"); !ok || view != (impl.ChunkView{
		Chunk: "chunk-1", Resident: true, Dirty: false, Edits: 2, Voxels: 2, Generation: 2, Revision: 5,
	}) {
		t.Fatalf("Chunk(chunk-1) = %+v/%v, want two clean voxels", view, ok)
	}
	if got := queue.Summary(); got != (impl.Summary{
		Chunks: 1, Resident: 1, Published: 1, Edits: 2, Revision: 5,
	}) {
		t.Fatalf("Summary() = %+v, want one published chunk with two edits", got)
	}
	if got := queue.LastEdit(); got != want {
		t.Fatalf("LastEdit() = %+v, want %+v", got, want)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
