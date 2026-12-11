package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch69-go-infra-inode-link-quota"
)

func testQuotaConfig() impl.QuotaConfig {
	return impl.QuotaConfig{
		MaxInodes:    8,
		MaxEntries:   16,
		MaxLinks:     4,
		MaxNameBytes: 32,
	}
}

func acquireTestEntry(t *testing.T, table *impl.InodeQuotaTable, parent, name string, size int64) (impl.DirEntry, impl.Inode) {
	t.Helper()
	entry, inode, err := table.Acquire(parent, name, size)
	if err != nil {
		t.Fatalf("Acquire(%q, %q) failed: %v", parent, name, err)
	}
	return entry, inode
}

func TestConfigureReplacesQuotaBounds(t *testing.T) {
	table := impl.NewInodeQuotaTable(testQuotaConfig())
	next := impl.QuotaConfig{
		MaxInodes:    12,
		MaxEntries:   24,
		MaxLinks:     6,
		MaxNameBytes: 64,
	}
	if err := table.Configure(next); err != nil {
		t.Fatalf("Configure failed: %v", err)
	}
	if got := table.Config(); got != next {
		t.Fatalf("Config() = %+v, want %+v", got, next)
	}
}

func TestConfigureRejectsInvalidQuotaBounds(t *testing.T) {
	table := impl.NewInodeQuotaTable(testQuotaConfig())
	cases := []impl.QuotaConfig{
		{MaxInodes: 0, MaxEntries: 4, MaxLinks: 2, MaxNameBytes: 16},
		{MaxInodes: 4, MaxEntries: 0, MaxLinks: 2, MaxNameBytes: 16},
		{MaxInodes: 4, MaxEntries: 4, MaxLinks: 0, MaxNameBytes: 16},
		{MaxInodes: 4, MaxEntries: 4, MaxLinks: 2, MaxNameBytes: 0},
	}
	for i, cfg := range cases {
		if err := table.Configure(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: Configure(%+v) error = %v, want ErrInvalidArgument", i, cfg, err)
		}
	}
	if got := table.Config(); got != testQuotaConfig() {
		t.Fatalf("Config() after rejected bounds = %+v, want the original bounds", got)
	}
}

func TestAcquireChargesLinkQuota(t *testing.T) {
	table := impl.NewInodeQuotaTable(testQuotaConfig())
	if seq := table.Sequence(); seq != 1 {
		t.Fatalf("Sequence() = %d, want 1 for a fresh table", seq)
	}
	if used := table.QuotaUsed(); used != 0 {
		t.Fatalf("QuotaUsed() = %d, want 0", used)
	}
	if free := table.QuotaFree(); free != 16 {
		t.Fatalf("QuotaFree() = %d, want 16", free)
	}
	if stats := table.Stats(); stats.Inodes != 0 || stats.Entries != 0 || stats.QuotaUsed != 0 {
		t.Fatalf("Stats() = %+v, want empty counters", stats)
	}
	entry, inode := acquireTestEntry(t, table, "/data", "file-a", 120)
	if entry.Parent != "/data" || entry.Name != "file-a" || entry.InodeID != inode.InodeID || entry.State != impl.EntryBound {
		t.Fatalf("entry = %+v, want a bound entry for the new inode", entry)
	}
	if inode.Links != 1 || inode.State != impl.InodeLinked || inode.Size != 120 {
		t.Fatalf("inode = %+v, want one link and 120 bytes", inode)
	}
	if used := table.QuotaUsed(); used != 1 {
		t.Fatalf("QuotaUsed() = %d, want 1", used)
	}
	if free := table.QuotaFree(); free != 15 {
		t.Fatalf("QuotaFree() = %d, want 15", free)
	}
	if stats := table.Stats(); stats.Inodes != 1 || stats.Entries != 1 || stats.QuotaUsed != 1 {
		t.Fatalf("stats = %+v, want one inode, one entry and one used slot", stats)
	}
}

func TestAttachAddsNameAndChargesQuota(t *testing.T) {
	table := impl.NewInodeQuotaTable(testQuotaConfig())
	_, inode := acquireTestEntry(t, table, "/data", "file-a", 80)
	entry, err := table.Attach(inode.InodeID, "/backup", "file-a-hard")
	if err != nil {
		t.Fatalf("Attach failed: %v", err)
	}
	if entry.Parent != "/backup" || entry.InodeID != inode.InodeID || entry.State != impl.EntryBound {
		t.Fatalf("entry = %+v, want a bound hard link to %q", entry, inode.InodeID)
	}
	if links := table.LinkCountOf(inode.InodeID); links != 2 {
		t.Fatalf("LinkCountOf = %d, want 2", links)
	}
	if used := table.QuotaUsed(); used != 2 {
		t.Fatalf("QuotaUsed() = %d, want 2", used)
	}
	if entries := table.EntriesOf("/backup"); len(entries) != 1 || entries[0].Name != "file-a-hard" {
		t.Fatalf("EntriesOf(/backup) = %+v, want the hard link", entries)
	}
}

func TestDetachParksInodeInQuarantine(t *testing.T) {
	table := impl.NewInodeQuotaTable(testQuotaConfig())
	_, _ = acquireTestEntry(t, table, "/data", "file-a", 60)
	removed, parked, err := table.Detach("/data", "file-a")
	if err != nil {
		t.Fatalf("Detach failed: %v", err)
	}
	if removed.State != impl.EntryReleased || parked.Links != 0 || parked.State != impl.InodeQuarantined {
		t.Fatalf("removed entry = %+v, inode = %+v, want a released entry and a quarantined inode", removed, parked)
	}
	if count := table.EntryCount(); count != 0 {
		t.Fatalf("EntryCount() = %d, want 0", count)
	}
	if quarantined := table.QuarantineCount(); quarantined != 1 {
		t.Fatalf("QuarantineCount() = %d, want 1", quarantined)
	}
	if used := table.QuotaUsed(); used != 0 {
		t.Fatalf("QuotaUsed() = %d, want the link quota returned on detach", used)
	}
	if reclaimed := table.Stats().Reclaimed; reclaimed != 0 {
		t.Fatalf("Stats().Reclaimed = %d, want 0 before reclaim", reclaimed)
	}
}

func TestRenameKeepsLinkAndQuota(t *testing.T) {
	table := impl.NewInodeQuotaTable(testQuotaConfig())
	_, inode := acquireTestEntry(t, table, "/data", "file-a", 42)
	renamed, err := table.Rename("/data", "file-a", "/archive", "file-b")
	if err != nil {
		t.Fatalf("Rename failed: %v", err)
	}
	if renamed.Parent != "/archive" || renamed.Name != "file-b" || renamed.InodeID != inode.InodeID {
		t.Fatalf("renamed entry = %+v, want the same inode under the new path", renamed)
	}
	if links := table.LinkCountOf(inode.InodeID); links != 1 {
		t.Fatalf("LinkCountOf = %d, want the link count unchanged", links)
	}
	if used := table.QuotaUsed(); used != 1 {
		t.Fatalf("QuotaUsed() = %d, want the quota charge unchanged", used)
	}
	if _, ok := table.EntryOf("/data", "file-a"); ok {
		t.Fatal("EntryOf(/data, file-a) = true, want the old path gone")
	}
	if _, ok := table.EntryOf("/archive", "file-b"); !ok {
		t.Fatal("EntryOf(/archive, file-b) = false, want the new path present")
	}
}

func TestQuarantinedInodeReadableUntilHandleClosed(t *testing.T) {
	table := impl.NewInodeQuotaTable(testQuotaConfig())
	_, inode := acquireTestEntry(t, table, "/data", "file-a", 140)
	handle, err := table.Open(inode.InodeID)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	if handle.InodeID != inode.InodeID || handle.State != impl.HandleOpen {
		t.Fatalf("handle = %+v, want an open handle for %q", handle, inode.InodeID)
	}
	if _, _, err := table.Detach("/data", "file-a"); err != nil {
		t.Fatalf("Detach failed: %v", err)
	}
	readable, err := table.Read(handle.HandleID)
	if err != nil {
		t.Fatalf("Read failed: %v", err)
	}
	if readable.Size != 140 || readable.State != impl.InodeQuarantined {
		t.Fatalf("inode = %+v, want the quarantined inode readable through the handle", readable)
	}
	if reclaimed, err := table.Reclaim(); err != nil || reclaimed != 0 {
		t.Fatalf("Reclaim() = %d, %v with an open handle, want 0 reclaimed", reclaimed, err)
	}
	if quarantined := table.QuarantineCount(); quarantined != 1 {
		t.Fatalf("QuarantineCount() = %d, want the open-handle orphan still parked", quarantined)
	}
	if _, err := table.Close(handle.HandleID); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if reclaimed, err := table.Reclaim(); err != nil || reclaimed != 1 {
		t.Fatalf("Reclaim() = %d, %v after Close, want 1 reclaimed", reclaimed, err)
	}
	if _, err := table.Read(handle.HandleID); !errors.Is(err, impl.ErrHandleClosed) {
		t.Fatalf("read of closed handle error = %v, want ErrHandleClosed", err)
	}
	if _, err := table.Open(inode.InodeID); !errors.Is(err, impl.ErrInodeReclaimed) {
		t.Fatalf("open of reclaimed inode error = %v, want ErrInodeReclaimed", err)
	}
}

func TestAcquireRejectsDuplicateName(t *testing.T) {
	table := impl.NewInodeQuotaTable(testQuotaConfig())
	acquireTestEntry(t, table, "/data", "file-a", 30)
	if _, _, err := table.Acquire("/data", "file-a", 40); !errors.Is(err, impl.ErrEntryExists) {
		t.Fatalf("duplicate name error = %v, want ErrEntryExists", err)
	}
	if used := table.QuotaUsed(); used != 1 {
		t.Fatalf("QuotaUsed() = %d, want 1 after the rejected acquire", used)
	}
}

func TestAttachRejectsExhaustedLinkQuota(t *testing.T) {
	cfg := testQuotaConfig()
	cfg.MaxLinks = 2
	table := impl.NewInodeQuotaTable(cfg)
	_, inode := acquireTestEntry(t, table, "/data", "file-a", 10)
	if _, err := table.Attach(inode.InodeID, "/data", "file-b"); err != nil {
		t.Fatalf("Attach failed: %v", err)
	}
	if _, err := table.Attach(inode.InodeID, "/data", "file-c"); !errors.Is(err, impl.ErrLinkCap) {
		t.Fatalf("attach over link capacity error = %v, want ErrLinkCap", err)
	}
	if links := table.LinkCountOf(inode.InodeID); links != 2 {
		t.Fatalf("LinkCountOf = %d, want 2 after the rejected attach", links)
	}
	if used := table.QuotaUsed(); used != 2 {
		t.Fatalf("QuotaUsed() = %d, want 2 after the rejected attach", used)
	}
}

func TestAttachRejectsQuarantinedGeneration(t *testing.T) {
	table := impl.NewInodeQuotaTable(testQuotaConfig())
	_, inode := acquireTestEntry(t, table, "/data", "file-a", 20)
	if _, _, err := table.Detach("/data", "file-a"); err != nil {
		t.Fatalf("Detach failed: %v", err)
	}
	if _, err := table.Attach(inode.InodeID, "/backup", "file-a-hard"); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("attach to a quarantined inode error = %v, want ErrStaleGeneration", err)
	}
	if used := table.QuotaUsed(); used != 0 {
		t.Fatalf("QuotaUsed() = %d, want 0 after the rejected attach", used)
	}
}

func TestInodeAndEntryCapsEnforced(t *testing.T) {
	cfg := testQuotaConfig()
	cfg.MaxInodes = 2
	cfg.MaxEntries = 2
	table := impl.NewInodeQuotaTable(cfg)
	acquireTestEntry(t, table, "/data", "file-a", 10)
	acquireTestEntry(t, table, "/data", "file-b", 20)
	_, _, err := table.Acquire("/data", "file-c", 30)
	if !errors.Is(err, impl.ErrInodeCap) && !errors.Is(err, impl.ErrEntryCap) {
		t.Fatalf("acquire over capacity error = %v, want ErrInodeCap or ErrEntryCap", err)
	}
	if used := table.QuotaUsed(); used != 2 {
		t.Fatalf("QuotaUsed() = %d, want 2 after the rejected acquire", used)
	}
	if count := table.InodeCount(); count != 2 {
		t.Fatalf("InodeCount() = %d, want 2", count)
	}
}

func TestReclaimReturnsCapacityForReuse(t *testing.T) {
	cfg := testQuotaConfig()
	cfg.MaxInodes = 1
	cfg.MaxEntries = 1
	table := impl.NewInodeQuotaTable(cfg)
	acquireTestEntry(t, table, "/data", "file-a", 10)
	if _, _, err := table.Detach("/data", "file-a"); err != nil {
		t.Fatalf("Detach failed: %v", err)
	}
	reclaimed, err := table.Reclaim()
	if err != nil {
		t.Fatalf("Reclaim failed: %v", err)
	}
	if reclaimed != 1 {
		t.Fatalf("Reclaim() = %d, want 1", reclaimed)
	}
	if quarantined := table.QuarantineCount(); quarantined != 0 {
		t.Fatalf("QuarantineCount() = %d, want 0", quarantined)
	}
	acquireTestEntry(t, table, "/data", "file-b", 20)
	if used := table.QuotaUsed(); used != 1 {
		t.Fatalf("QuotaUsed() = %d, want the reclaimed slot reused", used)
	}
	if again, err := table.Reclaim(); err != nil || again != 0 {
		t.Fatalf("second Reclaim() = %d, %v, want 0, nil", again, err)
	}
}

func TestConcurrentSameKeySingleWinner(t *testing.T) {
	cfg := testQuotaConfig()
	cfg.MaxInodes = 16
	cfg.MaxEntries = 16
	table := impl.NewInodeQuotaTable(cfg)
	_, inode := acquireTestEntry(t, table, "/data", "file-a", 10)
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = table.Attach(inode.InodeID, "/data", "dup")
		}(i)
	}
	wg.Wait()
	success := 0
	for i, err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrEntryExists):
		default:
			t.Fatalf("same-key attach %d error = %v, want nil or ErrEntryExists", i, err)
		}
	}
	if success != 1 {
		t.Fatalf("successful same-key attaches = %d, want exactly 1", success)
	}
	if links := table.LinkCountOf(inode.InodeID); links != 2 {
		t.Fatalf("LinkCountOf = %d, want 2", links)
	}
	if used := table.QuotaUsed(); used != 2 {
		t.Fatalf("QuotaUsed() = %d, want 2", used)
	}
	if _, _, err := table.Detach("/data", "file-a"); err != nil {
		t.Fatalf("Detach(file-a) failed: %v", err)
	}
	if _, _, err := table.Detach("/data", "dup"); err != nil {
		t.Fatalf("Detach(dup) failed: %v", err)
	}
	if quarantined := table.QuarantineCount(); quarantined != 1 {
		t.Fatalf("QuarantineCount() = %d, want 1", quarantined)
	}
	reclaimed := make([]int, workers)
	reclaimErrs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			reclaimed[i], reclaimErrs[i] = table.Reclaim()
		}(i)
	}
	wg.Wait()
	total := 0
	for i := range reclaimed {
		if reclaimErrs[i] != nil {
			t.Fatalf("concurrent Reclaim %d failed: %v", i, reclaimErrs[i])
		}
		total += reclaimed[i]
	}
	if total != 1 {
		t.Fatalf("concurrent Reclaim total = %d, want exactly 1", total)
	}
	if quarantined := table.QuarantineCount(); quarantined != 0 {
		t.Fatalf("QuarantineCount() = %d, want 0", quarantined)
	}
}

func TestSnapshotRestoresQuotaAndQuarantine(t *testing.T) {
	table := impl.NewInodeQuotaTable(testQuotaConfig())
	_, first := acquireTestEntry(t, table, "/data", "file-a", 100)
	_, second := acquireTestEntry(t, table, "/data", "file-b", 50)
	if _, err := table.Attach(first.InodeID, "/backup", "file-a-hard"); err != nil {
		t.Fatalf("Attach failed: %v", err)
	}
	if _, _, err := table.Detach("/data", "file-b"); err != nil {
		t.Fatalf("Detach failed: %v", err)
	}
	handle, err := table.Open(second.InodeID)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	data, err := table.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot() returned no bytes")
	}
	restored := impl.NewInodeQuotaTable(testQuotaConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if links := restored.LinkCountOf(first.InodeID); links != 2 {
		t.Fatalf("restored LinkCountOf = %d, want 2", links)
	}
	if quarantined := restored.QuarantineCount(); quarantined != 1 {
		t.Fatalf("restored QuarantineCount() = %d, want 1", quarantined)
	}
	if used := restored.QuotaUsed(); used != 2 {
		t.Fatalf("restored QuotaUsed() = %d, want 2", used)
	}
	readable, err := restored.Read(handle.HandleID)
	if err != nil {
		t.Fatalf("Read after restore failed: %v", err)
	}
	if readable.Size != 50 || readable.State != impl.InodeQuarantined {
		t.Fatalf("restored inode = %+v, want the quarantined 50 byte inode", readable)
	}
	if _, err := restored.Attach(second.InodeID, "/backup", "file-b-hard"); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("restored stale generation attach error = %v, want ErrStaleGeneration", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	table := impl.NewInodeQuotaTable(testQuotaConfig())
	_, inode := acquireTestEntry(t, table, "/data", "file-a", 90)
	data, err := table.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := table.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := table.Restore(data[:len(data)/2]); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("truncated snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := table.Restore([]byte("{not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	stored, ok := table.InodeOf(inode.InodeID)
	if !ok || stored.Links != 1 || stored.State != impl.InodeLinked {
		t.Fatalf("inode after rejected restore = %+v/%v, want the untouched inode", stored, ok)
	}
	if used := table.QuotaUsed(); used != 1 {
		t.Fatalf("QuotaUsed() = %d, want 1 after the rejected restores", used)
	}
}

func TestWideInputQuotaBudget(t *testing.T) {
	const inodeCount = 50000
	const entryCount = 2 * inodeCount
	cfg := impl.QuotaConfig{
		MaxInodes:    inodeCount,
		MaxEntries:   entryCount,
		MaxLinks:     4,
		MaxNameBytes: 64,
	}
	table := impl.NewInodeQuotaTable(cfg)
	ids := make([]string, inodeCount)
	durations := make([]time.Duration, 0, entryCount)
	for i := 0; i < inodeCount; i++ {
		start := time.Now()
		_, inode, err := table.Acquire("/bulk", fmt.Sprintf("file-%06d", i), int64(i))
		durations = append(durations, time.Since(start))
		if err != nil {
			t.Fatalf("bulk Acquire %d failed: %v", i, err)
		}
		ids[i] = inode.InodeID
	}
	for i := 0; i < inodeCount; i++ {
		start := time.Now()
		_, err := table.Attach(ids[i], "/bulk", fmt.Sprintf("link-%06d", i))
		durations = append(durations, time.Since(start))
		if err != nil {
			t.Fatalf("bulk Attach %d failed: %v", i, err)
		}
	}
	if entries := table.EntryCount(); entries != entryCount {
		t.Fatalf("EntryCount() = %d, want %d", entries, entryCount)
	}
	if inodes := table.InodeCount(); inodes != inodeCount {
		t.Fatalf("InodeCount() = %d, want %d", inodes, inodeCount)
	}
	if used := table.QuotaUsed(); used != entryCount {
		t.Fatalf("QuotaUsed() = %d, want %d", used, entryCount)
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p99 := durations[(len(durations)*99)/100]
	if p99 > 250*time.Microsecond {
		t.Fatalf("p99 quota decision = %v, want at most 250us", p99)
	}
	runtime.GC()
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	if mem.HeapAlloc > 64<<20 {
		t.Fatalf("HeapAlloc = %d bytes, want at most 64 MiB for %d inodes and %d entries", mem.HeapAlloc, inodeCount, entryCount)
	}
}
