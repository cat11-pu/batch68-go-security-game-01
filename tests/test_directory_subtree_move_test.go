package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-infra-directory-subtree-move"
)

func testMoveConfig() impl.MoveConfig {
	return impl.MoveConfig{
		MaxDirs:       32,
		MaxEntries:    64,
		MaxShards:     8,
		MaxDepth:      8,
		MaxTombstones: 32,
	}
}

func mustMkdir(t *testing.T, m *impl.SubtreeMover, parentPath, name string) impl.Directory {
	t.Helper()
	dir, err := m.CreateDirectory(parentPath, name)
	if err != nil {
		t.Fatalf("CreateDirectory(%q, %q) failed: %v", parentPath, name, err)
	}
	return dir
}

func mustCreateFile(t *testing.T, m *impl.SubtreeMover, parentPath, name string, size int64) impl.DirEntry {
	t.Helper()
	entry, err := m.CreateFile(parentPath, name, size)
	if err != nil {
		t.Fatalf("CreateFile(%q, %q) failed: %v", parentPath, name, err)
	}
	return entry
}

func mustStage(t *testing.T, m *impl.SubtreeMover, srcPath, dstParentPath string) impl.MoveLease {
	t.Helper()
	lease, err := m.StageMove(srcPath, dstParentPath)
	if err != nil {
		t.Fatalf("StageMove(%q, %q) failed: %v", srcPath, dstParentPath, err)
	}
	return lease
}

func mustWriteTombstones(t *testing.T, m *impl.SubtreeMover, leaseID string) []impl.Tombstone {
	t.Helper()
	stones, err := m.WriteTombstones(leaseID)
	if err != nil {
		t.Fatalf("WriteTombstones(%q) failed: %v", leaseID, err)
	}
	return stones
}

func mustCommit(t *testing.T, m *impl.SubtreeMover, leaseID string) impl.MoveLease {
	t.Helper()
	lease, err := m.CommitMove(leaseID)
	if err != nil {
		t.Fatalf("CommitMove(%q) failed: %v", leaseID, err)
	}
	return lease
}

func mustOpen(t *testing.T, m *impl.SubtreeMover, path string) impl.DirHandle {
	t.Helper()
	handle, err := m.OpenHandle(path)
	if err != nil {
		t.Fatalf("OpenHandle(%q) failed: %v", path, err)
	}
	return handle
}

func TestNewCatalogStartsWithRoot(t *testing.T) {
	m := impl.NewSubtreeMover(testMoveConfig())
	root, ok := m.Resolve("/")
	if !ok || root.DirID != "dir-root" || root.Path != "/" || root.Depth != 0 || root.ShardID != 0 {
		t.Fatalf("root = %+v/%v, want the root directory", root, ok)
	}
	if root.State != impl.DirLive || root.Generation != 1 {
		t.Fatalf("root = %+v, want a live first-generation directory", root)
	}
	if got := m.Sequence(); got != 1 {
		t.Fatalf("Sequence() = %d, want 1", got)
	}
	if stats := m.Stats(); stats.Dirs != 1 || stats.Entries != 0 || stats.Shards != 1 {
		t.Fatalf("Stats() = %+v, want one root and no entries", stats)
	}
}

func TestApplyLimitsReplacesBounds(t *testing.T) {
	m := impl.NewSubtreeMover(testMoveConfig())
	next := impl.MoveConfig{MaxDirs: 64, MaxEntries: 128, MaxShards: 16, MaxDepth: 12, MaxTombstones: 64}
	if err := m.ApplyLimits(next); err != nil {
		t.Fatalf("ApplyLimits failed: %v", err)
	}
	if got := m.Limits(); got != next {
		t.Fatalf("Limits() = %+v, want %+v", got, next)
	}
}

func TestApplyLimitsRejectsInvalidBounds(t *testing.T) {
	m := impl.NewSubtreeMover(testMoveConfig())
	cases := []impl.MoveConfig{
		{MaxDirs: 0, MaxEntries: 8, MaxShards: 4, MaxDepth: 4, MaxTombstones: 8},
		{MaxDirs: 8, MaxEntries: 0, MaxShards: 4, MaxDepth: 4, MaxTombstones: 8},
		{MaxDirs: 8, MaxEntries: 8, MaxShards: 0, MaxDepth: 4, MaxTombstones: 8},
		{MaxDirs: 8, MaxEntries: 8, MaxShards: 4, MaxDepth: 0, MaxTombstones: 8},
		{MaxDirs: 8, MaxEntries: 8, MaxShards: 4, MaxDepth: 4, MaxTombstones: 0},
	}
	for i, cfg := range cases {
		if err := m.ApplyLimits(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyLimits(%+v) error = %v, want ErrInvalidArgument", i, cfg, err)
		}
	}
	if got := m.Limits(); got != testMoveConfig() {
		t.Fatalf("Limits() = %+v, want the original bounds after rejected changes", got)
	}
}

func TestCreateDirectoryAndFileRecordsDepth(t *testing.T) {
	m := impl.NewSubtreeMover(testMoveConfig())
	docs := mustMkdir(t, m, "/", "docs")
	if docs.Path != "/docs" || docs.Depth != 1 || docs.ParentID != "dir-root" || docs.State != impl.DirLive {
		t.Fatalf("docs = %+v, want a live directory at depth 1", docs)
	}
	if docs.Generation != 1 {
		t.Fatalf("docs = %+v, want first-generation directory", docs)
	}
	src := mustMkdir(t, m, "/docs", "src")
	if src.Path != "/docs/src" || src.Depth != 2 || src.ParentID != docs.DirID {
		t.Fatalf("src = %+v, want a child of docs at depth 2", src)
	}
	file := mustCreateFile(t, m, "/docs/src", "a.txt", 10)
	if file.ParentID != src.DirID || file.Name != "a.txt" || file.Kind != "file" || file.Size != 10 {
		t.Fatalf("file = %+v, want a 10-byte file under src", file)
	}
	if file.State != impl.EntryStable {
		t.Fatalf("file = %+v, want a stable entry", file)
	}
	stats := m.Stats()
	if stats.Dirs != 3 || stats.Files != 1 || stats.Entries != 2 {
		t.Fatalf("Stats() = %+v, want three directories and one file entry", stats)
	}
}

func TestStageMoveOffersLease(t *testing.T) {
	m := impl.NewSubtreeMover(testMoveConfig())
	mustMkdir(t, m, "/", "docs")
	src := mustMkdir(t, m, "/docs", "src")
	mustCreateFile(t, m, "/docs/src", "a.txt", 4)
	lease := mustStage(t, m, "/docs/src", "/")
	if lease.SrcPath != "/docs/src" || lease.DstPath != "/src" {
		t.Fatalf("lease = %+v, want /docs/src -> /src", lease)
	}
	if lease.SrcDirID != src.DirID || lease.DstParentID != "dir-root" {
		t.Fatalf("lease = %+v, want the source id and root parent", lease)
	}
	if lease.SourceShard != src.ShardID || lease.TargetShard != 0 || lease.State != impl.LeaseStaged {
		t.Fatalf("lease = %+v, want a staged cross-shard lease", lease)
	}
	got, ok := m.LeaseState(lease.LeaseID)
	if !ok || got != lease {
		t.Fatalf("LeaseState = %+v/%v, want %+v", got, ok, lease)
	}
	moving, ok := m.DirectoryState(src.DirID)
	if !ok || moving.State != impl.DirMoving {
		t.Fatalf("src = %+v/%v, want it moving while the lease is staged", moving, ok)
	}
	if stats := m.Stats(); stats.Leases != 1 || stats.Staged != 1 {
		t.Fatalf("Stats() = %+v, want one staged lease", stats)
	}
}

func TestWriteTombstonesCoversWholeSubtree(t *testing.T) {
	m := impl.NewSubtreeMover(testMoveConfig())
	mustMkdir(t, m, "/", "docs")
	mustMkdir(t, m, "/docs", "src")
	mustCreateFile(t, m, "/docs/src", "a.txt", 4)
	mustMkdir(t, m, "/docs/src", "nested")
	mustCreateFile(t, m, "/docs/src/nested", "b.txt", 6)
	lease := mustStage(t, m, "/docs/src", "/")
	stones := mustWriteTombstones(t, m, lease.LeaseID)
	if len(stones) != 4 {
		t.Fatalf("tombstones = %v, want four old path prefixes", stones)
	}
	if stones[0].PathPrefix != "/docs/src" || stones[0].State != impl.TombstoneWritten {
		t.Fatalf("first tombstone = %+v, want the source root written", stones[0])
	}
	for _, stone := range stones {
		if stone.LeaseID != lease.LeaseID || stone.Generation != 1 {
			t.Fatalf("tombstone = %+v, want it tied to the first lease generation", stone)
		}
	}
	tombstoned, ok := m.LeaseState(lease.LeaseID)
	if !ok || tombstoned.State != impl.LeaseTombstoned {
		t.Fatalf("lease = %+v/%v, want the tombstoned phase", tombstoned, ok)
	}
	if got := m.TombstonesOf(lease.LeaseID); len(got) != 4 {
		t.Fatalf("TombstonesOf = %v, want four records", got)
	}
	if stats := m.Stats(); stats.Tombstones != 4 || stats.Tombstoned != 1 {
		t.Fatalf("Stats() = %+v, want four tombstones", stats)
	}
}

func TestCommitAndDrainMoveSubtree(t *testing.T) {
	m := impl.NewSubtreeMover(testMoveConfig())
	mustMkdir(t, m, "/", "docs")
	src := mustMkdir(t, m, "/docs", "src")
	mustCreateFile(t, m, "/docs/src", "a.txt", 4)
	lease := mustStage(t, m, "/docs/src", "/")
	mustWriteTombstones(t, m, lease.LeaseID)
	committed := mustCommit(t, m, lease.LeaseID)
	if committed.State != impl.LeaseFlipped || committed.DstPath != "/src" {
		t.Fatalf("committed lease = %+v, want the flipped lease at /src", committed)
	}
	if _, ok := m.Resolve("/docs/src"); ok {
		t.Fatal("Resolve(/docs/src) succeeded, want the old path fenced by tombstones")
	}
	moved, ok := m.Resolve("/src")
	if !ok || moved.DirID != src.DirID || moved.Path != "/src" {
		t.Fatalf("Resolve(/src) = %+v/%v, want the moved directory", moved, ok)
	}
	handle := mustOpen(t, m, "/src")
	entries, err := m.ListHandle(handle.HandleID)
	if err != nil {
		t.Fatalf("ListHandle failed: %v", err)
	}
	if len(entries) != 1 || entries[0].Name != "a.txt" {
		t.Fatalf("ListHandle = %v, want the moved file a.txt", entries)
	}
	count, err := m.DrainTombstones(lease.LeaseID)
	if err != nil {
		t.Fatalf("DrainTombstones failed: %v", err)
	}
	if count != 4 {
		t.Fatalf("DrainTombstones = %d, want 4 drained prefixes", count)
	}
	drained, ok := m.LeaseState(lease.LeaseID)
	if !ok || drained.State != impl.LeaseDrained {
		t.Fatalf("lease = %+v/%v, want the drained phase", drained, ok)
	}
	if _, ok := m.Resolve("/docs/src"); ok {
		t.Fatal("Resolve(/docs/src) succeeded after drain, want it gone")
	}
	if got := m.TombstonesOf(lease.LeaseID); len(got) != 0 {
		t.Fatalf("TombstonesOf = %v, want the window purged", got)
	}
}

func TestAbandonMoveRestoresSource(t *testing.T) {
	m := impl.NewSubtreeMover(testMoveConfig())
	mustMkdir(t, m, "/", "docs")
	src := mustMkdir(t, m, "/docs", "src")
	mustCreateFile(t, m, "/docs/src", "a.txt", 4)
	lease := mustStage(t, m, "/docs/src", "/")
	mustWriteTombstones(t, m, lease.LeaseID)
	abandoned, err := m.AbandonMove(lease.LeaseID)
	if err != nil {
		t.Fatalf("AbandonMove failed: %v", err)
	}
	if abandoned.State != impl.LeaseAbandoned {
		t.Fatalf("lease = %+v, want the abandoned phase", abandoned)
	}
	restored, ok := m.Resolve("/docs/src")
	if !ok || restored.DirID != src.DirID || restored.State != impl.DirLive {
		t.Fatalf("Resolve(/docs/src) = %+v/%v, want the live source", restored, ok)
	}
	if _, ok := m.Resolve("/src"); ok {
		t.Fatal("Resolve(/src) succeeded, want no target after abandon")
	}
	if got := m.TombstonesOf(lease.LeaseID); len(got) != 0 {
		t.Fatalf("TombstonesOf = %v, want the window cleared", got)
	}
	if stats := m.Stats(); stats.Abandoned != 1 {
		t.Fatalf("Stats() = %+v, want one abandoned lease", stats)
	}
}

func TestStageMoveRejectsTargetInsideSource(t *testing.T) {
	m := impl.NewSubtreeMover(testMoveConfig())
	mustMkdir(t, m, "/", "docs")
	mustMkdir(t, m, "/docs", "src")
	mustMkdir(t, m, "/docs/src", "nested")
	if _, err := m.StageMove("/docs/src", "/docs/src/nested"); !errors.Is(err, impl.ErrMoveTargetInside) {
		t.Fatalf("inside source error = %v, want ErrMoveTargetInside", err)
	}
	if stats := m.Stats(); stats.Leases != 0 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want the rejected move to leave no lease", stats)
	}
}

func TestStageMoveRejectsOccupiedTargetAndOverlappingLease(t *testing.T) {
	m := impl.NewSubtreeMover(testMoveConfig())
	mustMkdir(t, m, "/", "docs")
	mustMkdir(t, m, "/docs", "src")
	mustMkdir(t, m, "/", "other")
	mustMkdir(t, m, "/other", "src")
	if _, err := m.StageMove("/docs/src", "/other"); !errors.Is(err, impl.ErrMoveTargetBusy) {
		t.Fatalf("occupied target error = %v, want ErrMoveTargetBusy", err)
	}
	lease := mustStage(t, m, "/docs/src", "/")
	if _, err := m.StageMove("/docs/src", "/other"); !errors.Is(err, impl.ErrMoveLeaseExists) {
		t.Fatalf("overlapping lease error = %v, want ErrMoveLeaseExists", err)
	}
	if got, ok := m.LeaseState(lease.LeaseID); !ok || got.State != impl.LeaseStaged {
		t.Fatalf("original lease = %+v/%v, want it untouched", got, ok)
	}
}

func TestLeasePhaseOrderRejected(t *testing.T) {
	m := impl.NewSubtreeMover(testMoveConfig())
	mustMkdir(t, m, "/", "docs")
	mustMkdir(t, m, "/docs", "src")
	lease := mustStage(t, m, "/docs/src", "/")
	if _, err := m.CommitMove(lease.LeaseID); !errors.Is(err, impl.ErrLeasePhase) {
		t.Fatalf("commit before tombstones error = %v, want ErrLeasePhase", err)
	}
	if _, err := m.DrainTombstones(lease.LeaseID); !errors.Is(err, impl.ErrLeasePhase) {
		t.Fatalf("drain before commit error = %v, want ErrLeasePhase", err)
	}
	mustWriteTombstones(t, m, lease.LeaseID)
	mustCommit(t, m, lease.LeaseID)
	if _, err := m.AbandonMove(lease.LeaseID); !errors.Is(err, impl.ErrLeasePhase) {
		t.Fatalf("abandon after flip error = %v, want ErrLeasePhase", err)
	}
}

func TestDepthCapEnforced(t *testing.T) {
	cfg := testMoveConfig()
	cfg.MaxDepth = 2
	m := impl.NewSubtreeMover(cfg)
	first := mustMkdir(t, m, "/", "a")
	second := mustMkdir(t, m, "/a", "b")
	if _, err := m.CreateDirectory("/a/b", "c"); !errors.Is(err, impl.ErrDepthCap) {
		t.Fatalf("over depth error = %v, want ErrDepthCap", err)
	}
	if first.Depth != 1 || second.Depth != 2 {
		t.Fatalf("depths = %d/%d, want 1/2", first.Depth, second.Depth)
	}
}

func TestTombstoneWindowCapEnforced(t *testing.T) {
	cfg := testMoveConfig()
	cfg.MaxTombstones = 2
	m := impl.NewSubtreeMover(cfg)
	mustMkdir(t, m, "/", "docs")
	mustMkdir(t, m, "/docs", "src")
	mustCreateFile(t, m, "/docs/src", "a.txt", 4)
	mustMkdir(t, m, "/docs/src", "nested")
	lease := mustStage(t, m, "/docs/src", "/")
	if _, err := m.WriteTombstones(lease.LeaseID); !errors.Is(err, impl.ErrTombstoneCap) {
		t.Fatalf("over tombstone cap error = %v, want ErrTombstoneCap", err)
	}
	if got, ok := m.LeaseState(lease.LeaseID); !ok || got.State != impl.LeaseStaged {
		t.Fatalf("lease = %+v/%v, want it still staged", got, ok)
	}
	if stones := m.TombstonesOf(lease.LeaseID); len(stones) != 0 {
		t.Fatalf("TombstonesOf = %v, want no partial window", stones)
	}
}

func TestExportCatalogRoundTrip(t *testing.T) {
	m := impl.NewSubtreeMover(testMoveConfig())
	mustMkdir(t, m, "/", "docs")
	src := mustMkdir(t, m, "/docs", "src")
	mustCreateFile(t, m, "/docs/src", "a.txt", 4)
	lease := mustStage(t, m, "/docs/src", "/")
	mustWriteTombstones(t, m, lease.LeaseID)
	handle := mustOpen(t, m, "/docs/src")
	data, err := m.ExportCatalog()
	if err != nil {
		t.Fatalf("ExportCatalog failed: %v", err)
	}
	restored := impl.NewSubtreeMover(testMoveConfig())
	if err := restored.LoadCatalog(data); err != nil {
		t.Fatalf("LoadCatalog failed: %v", err)
	}
	if got, want := restored.Stats(), m.Stats(); got != want {
		t.Fatalf("restored Stats = %+v, want %+v", got, want)
	}
	dir, ok := restored.Resolve("/docs/src")
	if !ok || dir.DirID != src.DirID {
		t.Fatalf("restored Resolve(/docs/src) = %+v/%v, want the source", dir, ok)
	}
	restoredLease, ok := restored.LeaseState(lease.LeaseID)
	if !ok || restoredLease != lease {
		t.Fatalf("restored lease = %+v/%v, want %+v", restoredLease, ok, lease)
	}
	if stones := restored.TombstonesOf(lease.LeaseID); len(stones) != 4 {
		t.Fatalf("restored TombstonesOf = %v, want four records", stones)
	}
	entries, err := restored.ListHandle(handle.HandleID)
	if err != nil {
		t.Fatalf("restored ListHandle failed: %v", err)
	}
	if len(entries) != 1 || entries[0].Name != "a.txt" {
		t.Fatalf("restored entries = %v, want a.txt", entries)
	}
	mustCommit(t, restored, lease.LeaseID)
}

func TestLoadCatalogRejectsMalformed(t *testing.T) {
	m := impl.NewSubtreeMover(testMoveConfig())
	mustMkdir(t, m, "/", "docs")
	src := mustMkdir(t, m, "/docs", "src")
	mustCreateFile(t, m, "/docs/src", "a.txt", 4)
	lease := mustStage(t, m, "/docs/src", "/")
	data, err := m.ExportCatalog()
	if err != nil {
		t.Fatalf("ExportCatalog failed: %v", err)
	}
	if err := m.LoadCatalog(nil); !errors.Is(err, impl.ErrBadCatalog) {
		t.Fatalf("nil catalog error = %v, want ErrBadCatalog", err)
	}
	if err := m.LoadCatalog(data[:len(data)/2]); !errors.Is(err, impl.ErrBadCatalog) {
		t.Fatalf("truncated catalog error = %v, want ErrBadCatalog", err)
	}
	if err := m.LoadCatalog([]byte("{not-a-catalog")); !errors.Is(err, impl.ErrBadCatalog) {
		t.Fatalf("garbage catalog error = %v, want ErrBadCatalog", err)
	}
	dir, ok := m.Resolve("/docs/src")
	if !ok || dir.DirID != src.DirID {
		t.Fatalf("Resolve after rejected loads = %+v/%v, want the untouched source", dir, ok)
	}
	if got, ok := m.LeaseState(lease.LeaseID); !ok || got.State != impl.LeaseStaged {
		t.Fatalf("lease after rejected loads = %+v/%v, want it still staged", got, ok)
	}
}

func TestConcurrentDifferentSubtreeMoves(t *testing.T) {
	m := impl.NewSubtreeMover(testMoveConfig())
	const moves = 4
	sources := make([]impl.Directory, moves)
	for i := 0; i < moves; i++ {
		sources[i] = mustMkdir(t, m, "/", fmt.Sprintf("src-%02d", i))
		mustCreateFile(t, m, fmt.Sprintf("/src-%02d", i), "a.txt", 1)
		mustMkdir(t, m, "/", fmt.Sprintf("dst-%02d", i))
	}
	var wg sync.WaitGroup
	leases := make([]impl.MoveLease, moves)
	errs := make([]error, moves)
	wg.Add(moves)
	for i := 0; i < moves; i++ {
		go func(i int) {
			defer wg.Done()
			leases[i], errs[i] = m.StageMove(
				fmt.Sprintf("/src-%02d", i),
				fmt.Sprintf("/dst-%02d", i),
			)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("stage %d failed: %v", i, err)
		}
		if leases[i].State != impl.LeaseStaged {
			t.Fatalf("lease %d = %+v, want it staged", i, leases[i])
		}
	}
	if stats := m.Stats(); stats.Leases != moves || stats.Staged != moves {
		t.Fatalf("Stats() = %+v, want %d staged leases", stats, moves)
	}
	for i := 0; i < moves; i++ {
		moving, ok := m.DirectoryState(sources[i].DirID)
		if !ok || moving.State != impl.DirMoving {
			t.Fatalf("source %d = %+v/%v, want it moving", i, moving, ok)
		}
	}
}
