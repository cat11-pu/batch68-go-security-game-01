package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-safety-sys-10"
)

func newLinkGate(maxLinks, maxEntries int) *impl.ProtectedHardlinkGate {
	return impl.NewProtectedHardlinkGate(impl.LinkConfig{
		MaxLinksPerFile:  maxLinks,
		MaxEntriesPerDir: maxEntries,
	})
}

func mustDir(t *testing.T, g *impl.ProtectedHardlinkGate, name string, owner uint32, sticky bool, fs string) impl.DirID {
	t.Helper()
	dir, err := g.CreateDirectory(name, owner, 0o777, sticky, fs)
	if err != nil {
		t.Fatalf("CreateDirectory(%q) failed: %v", name, err)
	}
	return dir
}

func mustInode(t *testing.T, g *impl.ProtectedHardlinkGate, name string, owner uint32, mode uint32, fs string) impl.InodeID {
	t.Helper()
	inode, err := g.CreateInode(name, owner, mode, fs)
	if err != nil {
		t.Fatalf("CreateInode(%q) failed: %v", name, err)
	}
	return inode
}

func mustLink(t *testing.T, g *impl.ProtectedHardlinkGate, dir impl.DirID, target impl.InodeID, name string, caller impl.Credential) {
	t.Helper()
	if err := g.Link(dir, target, name, caller); err != nil {
		t.Fatalf("Link(%q) failed: %v", name, err)
	}
}

func TestCreateDirectoryAndInodeValidateInput(t *testing.T) {
	g := newLinkGate(8, 8)
	if _, err := g.CreateDirectory("", 1000, 0o777, false, "fs-a"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty directory name error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.CreateDirectory("d", 1000, 0o777, false, ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty filesystem error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.CreateInode("", 1000, 0o644, "fs-a"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty inode name error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.CreateInode("f", 1000, 0o10000, "fs-a"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("invalid mode error = %v, want ErrInvalidRequest", err)
	}
	mustDir(t, g, "d", 1000, false, "fs-a")
	mustInode(t, g, "f", 1000, 0o644, "fs-a")
}

func TestLinkRejectsUnknownNamesAndDuplicateEntries(t *testing.T) {
	g := newLinkGate(8, 8)
	dir := mustDir(t, g, "d", 1000, false, "fs-a")
	inode := mustInode(t, g, "f", 1000, 0o644, "fs-a")
	if err := g.Link(999, inode, "a", impl.Credential{UID: 1000}); !errors.Is(err, impl.ErrDirNotFound) {
		t.Fatalf("unknown directory error = %v, want ErrDirNotFound", err)
	}
	if err := g.Link(dir, 999, "a", impl.Credential{UID: 1000}); !errors.Is(err, impl.ErrInodeNotFound) {
		t.Fatalf("unknown inode error = %v, want ErrInodeNotFound", err)
	}
	if err := g.Link(dir, inode, "", impl.Credential{UID: 1000}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty entry name error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Lookup(dir, "ghost"); !errors.Is(err, impl.ErrEntryNotFound) {
		t.Fatalf("unknown entry error = %v, want ErrEntryNotFound", err)
	}
	mustLink(t, g, dir, inode, "a", impl.Credential{UID: 1000})
	if err := g.Link(dir, inode, "a", impl.Credential{UID: 1000}); !errors.Is(err, impl.ErrNameExists) {
		t.Fatalf("duplicate entry error = %v, want ErrNameExists", err)
	}
}

func TestOwnerLinkUpdatesLinkCount(t *testing.T) {
	g := newLinkGate(8, 8)
	dir := mustDir(t, g, "d", 1000, false, "fs-a")
	inode := mustInode(t, g, "f", 1000, 0o600, "fs-a")
	mustLink(t, g, dir, inode, "a", impl.Credential{UID: 1000})
	entry, err := g.Lookup(dir, "a")
	if err != nil {
		t.Fatalf("Lookup failed: %v", err)
	}
	if entry.ID != inode || entry.Links != 2 || entry.Generation != 1 {
		t.Fatalf("linked inode = %+v, want links 2 generation 1", entry)
	}
	stat, err := g.Stat(inode)
	if err != nil {
		t.Fatalf("Stat failed: %v", err)
	}
	if stat.Links != 2 || stat.Owner != 1000 || stat.Mode != 0o600 {
		t.Fatalf("inode after link = %+v, want two links owned by 1000", stat)
	}
}

func TestNonOwnerWithReadWriteMayLink(t *testing.T) {
	g := newLinkGate(8, 8)
	dir := mustDir(t, g, "d", 1000, false, "fs-a")
	inode := mustInode(t, g, "f", 1000, 0o666, "fs-a")
	mustLink(t, g, dir, inode, "a", impl.Credential{UID: 2000})
	if entry, err := g.Lookup(dir, "a"); err != nil || entry.Links != 2 {
		t.Fatalf("entry after cross-user link = %+v/%v, want links 2", entry, err)
	}
}

func TestLinkDeniedWithoutTargetAccess(t *testing.T) {
	g := newLinkGate(8, 8)
	dir := mustDir(t, g, "d", 1000, false, "fs-a")
	inode := mustInode(t, g, "f", 1000, 0o000, "fs-a")
	if err := g.Link(dir, inode, "a", impl.Credential{UID: 2000}); !errors.Is(err, impl.ErrPermissionDenied) {
		t.Fatalf("link without target access error = %v, want ErrPermissionDenied", err)
	}
	stat, err := g.Stat(inode)
	if err != nil {
		t.Fatalf("Stat failed: %v", err)
	}
	if stat.Links != 1 {
		t.Fatalf("link count after denial = %d, want 1", stat.Links)
	}
	if _, err := g.Lookup(dir, "a"); !errors.Is(err, impl.ErrEntryNotFound) {
		t.Fatalf("entry created by denied link: %v", err)
	}
	mustLink(t, g, dir, inode, "a", impl.Credential{UID: 2000, Caps: impl.CapFowner})
}

func TestLinkLimitRejectsWithoutCounting(t *testing.T) {
	g := newLinkGate(2, 8)
	dir := mustDir(t, g, "d", 1000, false, "fs-a")
	inode := mustInode(t, g, "f", 1000, 0o644, "fs-a")
	mustLink(t, g, dir, inode, "a", impl.Credential{UID: 1000})
	if err := g.Link(dir, inode, "b", impl.Credential{UID: 1000}); !errors.Is(err, impl.ErrLinkLimit) {
		t.Fatalf("second link at limit error = %v, want ErrLinkLimit", err)
	}
	stat, err := g.Stat(inode)
	if err != nil {
		t.Fatalf("Stat failed: %v", err)
	}
	if stat.Links != 2 {
		t.Fatalf("link count after limit rejection = %d, want 2", stat.Links)
	}
	if _, err := g.Lookup(dir, "b"); !errors.Is(err, impl.ErrEntryNotFound) {
		t.Fatalf("entry created by over-limit link: %v", err)
	}
}

func TestRemoveDropsEntryAndLinkCount(t *testing.T) {
	g := newLinkGate(8, 8)
	dir := mustDir(t, g, "d", 1000, false, "fs-a")
	inode := mustInode(t, g, "f", 1000, 0o644, "fs-a")
	mustLink(t, g, dir, inode, "a", impl.Credential{UID: 1000})
	if err := g.Remove(dir, "a", impl.Credential{UID: 1000}); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	if _, err := g.Lookup(dir, "a"); !errors.Is(err, impl.ErrEntryNotFound) {
		t.Fatalf("Lookup after remove error = %v, want ErrEntryNotFound", err)
	}
	stat, err := g.Stat(inode)
	if err != nil {
		t.Fatalf("Stat failed: %v", err)
	}
	if stat.Links != 1 {
		t.Fatalf("link count after remove = %d, want 1", stat.Links)
	}
	if err := g.Remove(dir, "a", impl.Credential{UID: 1000}); !errors.Is(err, impl.ErrEntryNotFound) {
		t.Fatalf("second remove error = %v, want ErrEntryNotFound", err)
	}
	if err := g.Remove(dir, "ghost", impl.Credential{UID: 1000}); !errors.Is(err, impl.ErrEntryNotFound) {
		t.Fatalf("unknown remove error = %v, want ErrEntryNotFound", err)
	}
}

func TestStickyDirectoryDeniesOtherUsers(t *testing.T) {
	g := newLinkGate(8, 8)
	dir := mustDir(t, g, "d", 1000, true, "fs-a")
	inode := mustInode(t, g, "f", 1000, 0o644, "fs-a")
	mustLink(t, g, dir, inode, "a", impl.Credential{UID: 1000})
	if err := g.Remove(dir, "a", impl.Credential{UID: 2000}); !errors.Is(err, impl.ErrStickyDenied) {
		t.Fatalf("sticky remove error = %v, want ErrStickyDenied", err)
	}
	if err := g.Rename(dir, "a", "b", impl.Credential{UID: 2000}); !errors.Is(err, impl.ErrStickyDenied) {
		t.Fatalf("sticky rename error = %v, want ErrStickyDenied", err)
	}
	if entry, err := g.Lookup(dir, "a"); err != nil || entry.Links != 2 {
		t.Fatalf("entry after sticky denials = %+v/%v, want unchanged", entry, err)
	}
	if stats := g.Stats(); stats.StickyDenials != 2 {
		t.Fatalf("sticky denial count = %d, want 2", stats.StickyDenials)
	}
}

func TestStickyDirectoryAllowsOwnerAndDirOwner(t *testing.T) {
	g := newLinkGate(8, 8)
	dir := mustDir(t, g, "d", 1000, true, "fs-a")
	first := mustInode(t, g, "f1", 1000, 0o644, "fs-a")
	mustLink(t, g, dir, first, "a", impl.Credential{UID: 1000})
	if err := g.Remove(dir, "a", impl.Credential{UID: 1000}); err != nil {
		t.Fatalf("owner remove in sticky directory failed: %v", err)
	}
	second := mustInode(t, g, "f2", 3000, 0o666, "fs-a")
	mustLink(t, g, dir, second, "c", impl.Credential{UID: 3000})
	if err := g.Rename(dir, "c", "d", impl.Credential{UID: 1000}); err != nil {
		t.Fatalf("directory owner rename in sticky directory failed: %v", err)
	}
	if entry, err := g.Lookup(dir, "d"); err != nil || entry.ID != second {
		t.Fatalf("renamed entry = %+v/%v, want inode %d", entry, err, second)
	}
	third := mustInode(t, g, "f3", 4000, 0o666, "fs-a")
	mustLink(t, g, dir, third, "e", impl.Credential{UID: 0})
	if err := g.Remove(dir, "e", impl.Credential{UID: 0}); err != nil {
		t.Fatalf("root remove in sticky directory failed: %v", err)
	}
}

func TestRenameMovesEntryWithoutChangingLinkCount(t *testing.T) {
	g := newLinkGate(8, 8)
	dir := mustDir(t, g, "d", 1000, false, "fs-a")
	first := mustInode(t, g, "f1", 1000, 0o644, "fs-a")
	mustLink(t, g, dir, first, "a", impl.Credential{UID: 1000})
	second := mustInode(t, g, "f2", 1000, 0o644, "fs-a")
	mustLink(t, g, dir, second, "b", impl.Credential{UID: 1000})
	if err := g.Rename(dir, "a", "b", impl.Credential{UID: 1000}); !errors.Is(err, impl.ErrNameExists) {
		t.Fatalf("rename onto existing entry error = %v, want ErrNameExists", err)
	}
	if err := g.Rename(dir, "a", "c", impl.Credential{UID: 1000}); err != nil {
		t.Fatalf("rename failed: %v", err)
	}
	if _, err := g.Lookup(dir, "a"); !errors.Is(err, impl.ErrEntryNotFound) {
		t.Fatalf("old name after rename error = %v, want ErrEntryNotFound", err)
	}
	if entry, err := g.Lookup(dir, "c"); err != nil || entry.ID != first || entry.Links != 2 {
		t.Fatalf("renamed entry = %+v/%v, want inode %d with two links", entry, err, first)
	}
	if err := g.Rename(dir, "c", "", impl.Credential{UID: 1000}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty new name error = %v, want ErrInvalidRequest", err)
	}
	if err := g.Rename(dir, "ghost", "g", impl.Credential{UID: 1000}); !errors.Is(err, impl.ErrEntryNotFound) {
		t.Fatalf("unknown rename error = %v, want ErrEntryNotFound", err)
	}
}

func TestSetModeAndOwnerAdvanceGeneration(t *testing.T) {
	g := newLinkGate(8, 8)
	inode := mustInode(t, g, "f", 1000, 0o644, "fs-a")
	if err := g.SetMode(inode, 0o640); err != nil {
		t.Fatalf("SetMode failed: %v", err)
	}
	stat, err := g.Stat(inode)
	if err != nil {
		t.Fatalf("Stat failed: %v", err)
	}
	if stat.Mode != 0o640 || stat.Generation != 2 {
		t.Fatalf("inode after SetMode = %+v, want mode 0640 generation 2", stat)
	}
	if err := g.SetOwner(inode, 2000); err != nil {
		t.Fatalf("SetOwner failed: %v", err)
	}
	stat, err = g.Stat(inode)
	if err != nil {
		t.Fatalf("Stat failed: %v", err)
	}
	if stat.Owner != 2000 || stat.Generation != 3 {
		t.Fatalf("inode after SetOwner = %+v, want owner 2000 generation 3", stat)
	}
	if err := g.SetMode(inode, 0o10000); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("invalid mode error = %v, want ErrInvalidRequest", err)
	}
	if stat, err = g.Stat(inode); err != nil || stat.Generation != 3 {
		t.Fatalf("inode changed by rejected mode = %+v/%v, want generation 3", stat, err)
	}
	if err := g.SetMode(999, 0o600); !errors.Is(err, impl.ErrInodeNotFound) {
		t.Fatalf("unknown inode error = %v, want ErrInodeNotFound", err)
	}
}

func TestDirectoryEntryBudget(t *testing.T) {
	g := newLinkGate(8, 1)
	dir := mustDir(t, g, "d", 1000, false, "fs-a")
	first := mustInode(t, g, "f1", 1000, 0o644, "fs-a")
	second := mustInode(t, g, "f2", 1000, 0o644, "fs-a")
	mustLink(t, g, dir, first, "a", impl.Credential{UID: 1000})
	if err := g.Link(dir, second, "b", impl.Credential{UID: 1000}); !errors.Is(err, impl.ErrDirBudget) {
		t.Fatalf("entry over budget error = %v, want ErrDirBudget", err)
	}
	if stats := g.Stats(); stats.Entries != 1 {
		t.Fatalf("entry count = %d, want 1", stats.Entries)
	}
}

func TestLinkRequiresDirectoryWriteAccess(t *testing.T) {
	g := newLinkGate(8, 8)
	dir, err := g.CreateDirectory("d", 1000, 0o555, false, "fs-a")
	if err != nil {
		t.Fatalf("CreateDirectory failed: %v", err)
	}
	inode := mustInode(t, g, "f", 1000, 0o666, "fs-a")
	if err := g.Link(dir, inode, "a", impl.Credential{UID: 2000}); !errors.Is(err, impl.ErrPermissionDenied) {
		t.Fatalf("link into read-only directory error = %v, want ErrPermissionDenied", err)
	}
	if _, err := g.Lookup(dir, "a"); !errors.Is(err, impl.ErrEntryNotFound) {
		t.Fatalf("entry created by denied link: %v", err)
	}
	if err := g.Link(dir, inode, "a", impl.Credential{UID: 2000, Caps: impl.CapFowner}); err != nil {
		t.Fatalf("link with capability failed: %v", err)
	}
}

func TestStatsCountsInodesDirsAndLinks(t *testing.T) {
	g := newLinkGate(8, 8)
	dir := mustDir(t, g, "d", 1000, false, "fs-a")
	first := mustInode(t, g, "f1", 1000, 0o644, "fs-a")
	second := mustInode(t, g, "f2", 1000, 0o644, "fs-a")
	mustLink(t, g, dir, first, "a", impl.Credential{UID: 1000})
	mustLink(t, g, dir, second, "b", impl.Credential{UID: 1000})
	if err := g.Remove(dir, "a", impl.Credential{UID: 1000}); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	stats := g.Stats()
	if stats.Inodes != 2 || stats.Directories != 1 || stats.Entries != 1 || stats.Links != 2 {
		t.Fatalf("stats = %+v, want two inodes, one directory, one entry and two links", stats)
	}
}

func TestSnapshotRestoreKeepsEntriesAndCounts(t *testing.T) {
	g := newLinkGate(8, 8)
	dir := mustDir(t, g, "d", 1000, false, "fs-a")
	inode := mustInode(t, g, "f", 1000, 0o644, "fs-a")
	mustLink(t, g, dir, inode, "a", impl.Credential{UID: 1000})
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newLinkGate(8, 8)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	entry, err := restored.Lookup(dir, "a")
	if err != nil {
		t.Fatalf("Lookup after restore failed: %v", err)
	}
	if entry.ID != inode || entry.Links != 2 {
		t.Fatalf("restored entry = %+v, want inode %d with two links", entry, inode)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	if err := restored.SetMode(inode, 0o600); err != nil {
		t.Fatalf("SetMode after restore failed: %v", err)
	}
	if stat, err := restored.Stat(inode); err != nil || stat.Generation != 2 {
		t.Fatalf("inode after restore edit = %+v/%v, want generation 2", stat, err)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if stat, err := restored.Stat(inode); err != nil || stat.Mode != 0o600 {
		t.Fatalf("inode changed by rejected restore = %+v/%v", stat, err)
	}
}
