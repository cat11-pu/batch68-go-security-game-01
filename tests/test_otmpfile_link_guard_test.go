package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-safety-sys-06"
)

func newOtmpGuard() *impl.OtmpfileLinkGuard {
	return impl.NewOtmpfileLinkGuard(impl.OtmpConfig{
		MaxBytes:        1 << 20,
		MaxFiles:        16,
		MaxLinkAttempts: 10,
		MaxNameLen:      32,
		MaxDirs:         8,
	})
}

func mustRegisterDirectory(t *testing.T, g *impl.OtmpfileLinkGuard, path string, mode uint32, owner string) {
	t.Helper()
	if err := g.RegisterDir(path, mode, owner); err != nil {
		t.Fatalf("RegisterDir(%q) failed: %v", path, err)
	}
}

func mustCreateAnon(t *testing.T, g *impl.OtmpfileLinkGuard, dir string, mode uint32, owner string) impl.AnonFile {
	t.Helper()
	file, err := g.CreateAnon(dir, mode, owner)
	if err != nil {
		t.Fatalf("CreateAnon(%q) failed: %v", dir, err)
	}
	return file
}

func mustWriteAnon(t *testing.T, g *impl.OtmpfileLinkGuard, id string, data []byte) impl.AnonFile {
	t.Helper()
	file, err := g.Write(id, data)
	if err != nil {
		t.Fatalf("Write(%q) failed: %v", id, err)
	}
	return file
}

func TestRegisterDirectoryRules(t *testing.T) {
	g := newOtmpGuard()
	if err := g.RegisterDir("d", 0o755, "root"); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("relative dir error = %v, want ErrInvalidPath", err)
	}
	if err := g.RegisterDir("/d/", 0o755, "root"); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("trailing slash error = %v, want ErrInvalidPath", err)
	}
	if err := g.RegisterDir("/d", 0o1000, "root"); !errors.Is(err, impl.ErrInvalidMode) {
		t.Fatalf("mode error = %v, want ErrInvalidMode", err)
	}
	if err := g.RegisterDir("/d", 0o755, ""); !errors.Is(err, impl.ErrInvalidOwner) {
		t.Fatalf("owner error = %v, want ErrInvalidOwner", err)
	}
	mustRegisterDirectory(t, g, "/d", 0o755, "root")
	if err := g.RegisterDir("/d", 0o700, "root"); !errors.Is(err, impl.ErrDirExists) {
		t.Fatalf("duplicate dir error = %v, want ErrDirExists", err)
	}
	if err := g.SetUmask(0o1000); !errors.Is(err, impl.ErrInvalidMask) {
		t.Fatalf("mask error = %v, want ErrInvalidMask", err)
	}
	if err := g.SetUmask(0o077); err != nil {
		t.Fatalf("SetUmask failed: %v", err)
	}
	if stats := g.Stats(); stats.Dirs != 1 {
		t.Fatalf("stats = %+v, want one directory", stats)
	}
}

func TestCreateAnonIdentityAndDescriptor(t *testing.T) {
	g := newOtmpGuard()
	mustRegisterDirectory(t, g, "/d", 0o755, "root")
	file := mustCreateAnon(t, g, "/d", 0o600, "root")
	if file.ID == "" || file.Dir != "/d" || file.Owner != "root" {
		t.Fatalf("file = %+v, want an anonymous file in /d", file)
	}
	if file.Mode != 0o600 || file.Generation != 1 || file.OpenDescriptors != 1 || file.Named || file.Removed || file.Bytes != 0 {
		t.Fatalf("file = %+v, want mode 0600 at generation 1 with one descriptor", file)
	}
	if _, ok := g.File(file.ID); !ok {
		t.Fatal("File did not find the anonymous file")
	}
	if _, err := g.CreateAnon("/missing", 0o600, "root"); !errors.Is(err, impl.ErrDirNotFound) {
		t.Fatalf("missing dir error = %v, want ErrDirNotFound", err)
	}
	if _, err := g.CreateAnon("/d", 0o1000, "root"); !errors.Is(err, impl.ErrInvalidMode) {
		t.Fatalf("mode error = %v, want ErrInvalidMode", err)
	}
}

func TestWriteRespectsByteBudget(t *testing.T) {
	g := impl.NewOtmpfileLinkGuard(impl.OtmpConfig{MaxBytes: 4, MaxFiles: 4, MaxLinkAttempts: 4, MaxNameLen: 16, MaxDirs: 4})
	mustRegisterDirectory(t, g, "/d", 0o755, "root")
	file := mustCreateAnon(t, g, "/d", 0o600, "root")
	written := mustWriteAnon(t, g, file.ID, []byte("abc"))
	if written.Bytes != 3 || written.Digest == "" {
		t.Fatalf("written = %+v, want three bytes and a digest", written)
	}
	if _, err := g.Write(file.ID, []byte("de")); !errors.Is(err, impl.ErrBytesBudget) {
		t.Fatalf("byte budget error = %v, want ErrBytesBudget", err)
	}
	if _, err := g.Write("missing", []byte("x")); !errors.Is(err, impl.ErrFileNotFound) {
		t.Fatalf("missing write error = %v, want ErrFileNotFound", err)
	}
}

func TestDescriptorLifecycleReclaimsUnnamedFile(t *testing.T) {
	g := newOtmpGuard()
	mustRegisterDirectory(t, g, "/d", 0o755, "root")
	file := mustCreateAnon(t, g, "/d", 0o600, "root")
	token, err := g.OpenDescriptor(file.ID)
	if err != nil || token != 1 {
		t.Fatalf("OpenDescriptor = %d/%v, want token 1", token, err)
	}
	opened, err := g.CloseDescriptor(file.ID, 0)
	if err != nil {
		t.Fatalf("CloseDescriptor(0) failed: %v", err)
	}
	if opened.OpenDescriptors != 1 || opened.Removed {
		t.Fatalf("file = %+v, want one descriptor left and not reclaimed", opened)
	}
	closed, err := g.CloseDescriptor(file.ID, token)
	if err != nil {
		t.Fatalf("CloseDescriptor(1) failed: %v", err)
	}
	if closed.OpenDescriptors != 0 || !closed.Removed {
		t.Fatalf("file = %+v, want the last close to reclaim it", closed)
	}
	if _, ok := g.File(file.ID); ok {
		t.Fatal("reclaimed file is still visible")
	}
	if _, err := g.CloseDescriptor(file.ID, token); !errors.Is(err, impl.ErrFileNotFound) {
		t.Fatalf("close after reclaim error = %v, want ErrFileNotFound", err)
	}
	if stats := g.Stats(); stats.Reclaimed != 1 || stats.Files != 0 {
		t.Fatalf("stats = %+v, want one reclaimed file", stats)
	}
}

func TestLinkSameDirectorySucceeds(t *testing.T) {
	g := newOtmpGuard()
	mustRegisterDirectory(t, g, "/d", 0o755, "root")
	file := mustCreateAnon(t, g, "/d", 0o666, "root")
	mustWriteAnon(t, g, file.ID, []byte("payload"))
	result, err := g.Link(impl.LinkRequest{FileID: file.ID, Dir: "/d", Name: "report", Owner: "root", Generation: 1})
	if err != nil {
		t.Fatalf("Link failed: %v", err)
	}
	if result.FileID != file.ID || result.Path != "/d/report" || result.Name != "report" || result.Mode != 0o644 || result.Generation != 2 {
		t.Fatalf("result = %+v, want /d/report at generation 2 with mode 0644", result)
	}
	linked, ok := g.Lookup("/d", "report")
	if !ok || !linked.Named || linked.Name != "report" || linked.LinkCount != 1 || linked.Generation != 2 {
		t.Fatalf("lookup = %+v/%v, want the named file", linked, ok)
	}
	entries := g.DirEntries("/d")
	if len(entries) != 1 || entries[0] != "report" {
		t.Fatalf("entries = %v, want [report]", entries)
	}
}

func TestLinkRequiresGenerationMatch(t *testing.T) {
	g := newOtmpGuard()
	mustRegisterDirectory(t, g, "/d", 0o755, "root")
	file := mustCreateAnon(t, g, "/d", 0o600, "root")
	if _, err := g.Link(impl.LinkRequest{FileID: file.ID, Dir: "/d", Name: "report", Owner: "root", Generation: 2}); !errors.Is(err, impl.ErrGenerationMismatch) {
		t.Fatalf("stale generation error = %v, want ErrGenerationMismatch", err)
	}
	if current, _ := g.File(file.ID); current.Named || current.Generation != 1 {
		t.Fatalf("file = %+v, want it still anonymous", current)
	}
	result, err := g.Link(impl.LinkRequest{FileID: file.ID, Dir: "/d", Name: "report", Owner: "root", Generation: 1})
	if err != nil {
		t.Fatalf("Link failed: %v", err)
	}
	if result.Generation != 2 {
		t.Fatalf("generation = %d, want 2 after the link", result.Generation)
	}
	if _, err := g.Link(impl.LinkRequest{FileID: file.ID, Dir: "/d", Name: "second", Owner: "root", Generation: 2}); !errors.Is(err, impl.ErrAlreadyNamed) {
		t.Fatalf("relink error = %v, want ErrAlreadyNamed", err)
	}
}

func TestLinkRejectsExistingName(t *testing.T) {
	g := newOtmpGuard()
	mustRegisterDirectory(t, g, "/d", 0o755, "root")
	first := mustCreateAnon(t, g, "/d", 0o600, "root")
	mustWriteAnon(t, g, first.ID, []byte("first"))
	if _, err := g.Link(impl.LinkRequest{FileID: first.ID, Dir: "/d", Name: "entry", Owner: "root", Generation: 1}); err != nil {
		t.Fatalf("first Link failed: %v", err)
	}
	second := mustCreateAnon(t, g, "/d", 0o600, "root")
	if _, err := g.Link(impl.LinkRequest{FileID: second.ID, Dir: "/d", Name: "entry", Owner: "root", Generation: 1}); !errors.Is(err, impl.ErrNameExists) {
		t.Fatalf("existing name error = %v, want ErrNameExists", err)
	}
	kept, ok := g.Lookup("/d", "entry")
	if !ok || kept.ID != first.ID {
		t.Fatalf("lookup = %+v/%v, want the first file untouched", kept, ok)
	}
	if current, _ := g.File(second.ID); current.Named {
		t.Fatalf("second file = %+v, want it still anonymous", current)
	}
}

func TestFileListingAndStats(t *testing.T) {
	g := newOtmpGuard()
	mustRegisterDirectory(t, g, "/d", 0o755, "root")
	first := mustCreateAnon(t, g, "/d", 0o600, "root")
	second := mustCreateAnon(t, g, "/d", 0o640, "root")
	mustWriteAnon(t, g, first.ID, []byte("data"))
	if _, err := g.Link(impl.LinkRequest{FileID: first.ID, Dir: "/d", Name: "named", Owner: "root", Generation: 1}); err != nil {
		t.Fatalf("Link failed: %v", err)
	}
	files := g.Files()
	if len(files) != 2 || files[0].ID != first.ID || files[1].ID != second.ID {
		t.Fatalf("files = %+v, want both files ordered by identifier", files)
	}
	if entries := g.DirEntries("/d"); len(entries) != 1 || entries[0] != "named" {
		t.Fatalf("entries = %v, want [named]", entries)
	}
	if kept, ok := g.Lookup("/d", "named"); !ok || kept.ID != first.ID {
		t.Fatalf("lookup = %+v/%v, want the first file", kept, ok)
	}
	stats := g.Stats()
	if stats.Dirs != 1 || stats.Files != 2 || stats.Named != 1 || stats.Anonymous != 1 || stats.LinkAttempts != 1 {
		t.Fatalf("stats = %+v, want one named and one anonymous file", stats)
	}
}

func TestLinkRejectsInvalidNames(t *testing.T) {
	g := impl.NewOtmpfileLinkGuard(impl.OtmpConfig{MaxBytes: 1024, MaxFiles: 4, MaxLinkAttempts: 10, MaxNameLen: 8, MaxDirs: 4})
	mustRegisterDirectory(t, g, "/d", 0o755, "root")
	file := mustCreateAnon(t, g, "/d", 0o600, "root")
	for _, name := range []string{"", "a/b", ".", "..", "toolongname"} {
		if _, err := g.Link(impl.LinkRequest{FileID: file.ID, Dir: "/d", Name: name, Owner: "root", Generation: 1}); !errors.Is(err, impl.ErrInvalidName) {
			t.Fatalf("name %q error = %v, want ErrInvalidName", name, err)
		}
	}
	current, _ := g.File(file.ID)
	if current.Named || current.Generation != 1 {
		t.Fatalf("file = %+v, want an unchanged anonymous file", current)
	}
	if stats := g.Stats(); stats.LinkAttempts != 5 || stats.LinkRejected != 5 {
		t.Fatalf("stats = %+v, want five counted rejections", stats)
	}
}

func TestLinkChecksDirectoryAndFilePermissions(t *testing.T) {
	g := newOtmpGuard()
	mustRegisterDirectory(t, g, "/locked", 0o500, "root")
	locked := mustCreateAnon(t, g, "/locked", 0o600, "root")
	if _, err := g.Link(impl.LinkRequest{FileID: locked.ID, Dir: "/locked", Name: "x", Owner: "root", Generation: 1}); !errors.Is(err, impl.ErrPermission) {
		t.Fatalf("directory mode error = %v, want ErrPermission", err)
	}
	mustRegisterDirectory(t, g, "/open", 0o755, "alice")
	foreign := mustCreateAnon(t, g, "/open", 0o600, "bob")
	if _, err := g.Link(impl.LinkRequest{FileID: foreign.ID, Dir: "/open", Name: "x", Owner: "alice", Generation: 1}); !errors.Is(err, impl.ErrPermission) {
		t.Fatalf("file owner error = %v, want ErrPermission", err)
	}
	mustRegisterDirectory(t, g, "/root-owned", 0o755, "root")
	owned := mustCreateAnon(t, g, "/root-owned", 0o600, "alice")
	if _, err := g.Link(impl.LinkRequest{FileID: owned.ID, Dir: "/root-owned", Name: "x", Owner: "alice", Generation: 1}); !errors.Is(err, impl.ErrPermission) {
		t.Fatalf("directory owner error = %v, want ErrPermission", err)
	}
}

func TestLinkAttemptBudgetFailsClosed(t *testing.T) {
	g := impl.NewOtmpfileLinkGuard(impl.OtmpConfig{MaxBytes: 1024, MaxFiles: 4, MaxLinkAttempts: 2, MaxNameLen: 16, MaxDirs: 4})
	mustRegisterDirectory(t, g, "/d", 0o755, "root")
	file := mustCreateAnon(t, g, "/d", 0o600, "root")
	for i := 0; i < 2; i++ {
		if _, err := g.Link(impl.LinkRequest{FileID: file.ID, Dir: "/d", Name: "", Owner: "root", Generation: 1}); !errors.Is(err, impl.ErrInvalidName) {
			t.Fatalf("attempt %d error = %v, want ErrInvalidName", i+1, err)
		}
	}
	if _, err := g.Link(impl.LinkRequest{FileID: file.ID, Dir: "/d", Name: "valid", Owner: "root", Generation: 1}); !errors.Is(err, impl.ErrLinkBudget) {
		t.Fatalf("budget error = %v, want ErrLinkBudget", err)
	}
	current, _ := g.File(file.ID)
	if current.Named {
		t.Fatalf("file = %+v, want it still anonymous", current)
	}
}

func TestLinkAdvancesGenerationAndBlocksRelink(t *testing.T) {
	g := newOtmpGuard()
	mustRegisterDirectory(t, g, "/d", 0o755, "root")
	first := mustCreateAnon(t, g, "/d", 0o600, "root")
	if _, err := g.Link(impl.LinkRequest{FileID: first.ID, Dir: "/d", Name: "first", Owner: "root", Generation: 1}); err != nil {
		t.Fatalf("Link failed: %v", err)
	}
	if _, err := g.Link(impl.LinkRequest{FileID: first.ID, Dir: "/d", Name: "second", Owner: "root", Generation: 2}); !errors.Is(err, impl.ErrAlreadyNamed) {
		t.Fatalf("relink error = %v, want ErrAlreadyNamed", err)
	}
	second := mustCreateAnon(t, g, "/d", 0o600, "root")
	if _, err := g.Link(impl.LinkRequest{FileID: second.ID, Dir: "/d", Name: "second", Owner: "root", Generation: 2}); !errors.Is(err, impl.ErrGenerationMismatch) {
		t.Fatalf("stale generation error = %v, want ErrGenerationMismatch", err)
	}
	if entries := g.DirEntries("/d"); len(entries) != 1 || entries[0] != "first" {
		t.Fatalf("entries = %v, want only the first name", entries)
	}
}

func TestNamedFileSurvivesDescriptorClose(t *testing.T) {
	g := newOtmpGuard()
	mustRegisterDirectory(t, g, "/d", 0o755, "root")
	file := mustCreateAnon(t, g, "/d", 0o600, "root")
	mustWriteAnon(t, g, file.ID, []byte("persisted"))
	if _, err := g.Link(impl.LinkRequest{FileID: file.ID, Dir: "/d", Name: "kept", Owner: "root", Generation: 1}); err != nil {
		t.Fatalf("Link failed: %v", err)
	}
	closed, err := g.CloseDescriptor(file.ID, 0)
	if err != nil {
		t.Fatalf("CloseDescriptor failed: %v", err)
	}
	if closed.OpenDescriptors != 0 || closed.Removed || !closed.Named {
		t.Fatalf("file = %+v, want a named file that survives the last close", closed)
	}
	if _, ok := g.File(file.ID); !ok {
		t.Fatal("named file disappeared after the last close")
	}
	if kept, ok := g.Lookup("/d", "kept"); !ok || kept.Digest != closed.Digest {
		t.Fatalf("lookup = %+v/%v, want the persisted file", kept, ok)
	}
	if stats := g.Stats(); stats.Reclaimed != 0 || stats.Named != 1 || stats.Files != 1 {
		t.Fatalf("stats = %+v, want one named file and no reclaim", stats)
	}
}

func TestConcurrentLinkSameNameSingleWinner(t *testing.T) {
	g := newOtmpGuard()
	mustRegisterDirectory(t, g, "/d", 0o755, "root")
	first := mustCreateAnon(t, g, "/d", 0o600, "root")
	second := mustCreateAnon(t, g, "/d", 0o600, "root")
	type result struct {
		link impl.LinkResult
		err  error
	}
	results := make(chan result, 2)
	var wg sync.WaitGroup
	for _, id := range []string{first.ID, second.ID} {
		id := id
		wg.Add(1)
		go func() {
			defer wg.Done()
			linked, err := g.Link(impl.LinkRequest{FileID: id, Dir: "/d", Name: "same", Owner: "root", Generation: 1})
			results <- result{link: linked, err: err}
		}()
	}
	wg.Wait()
	close(results)
	success := 0
	for item := range results {
		if item.err == nil {
			success++
		} else if !errors.Is(item.err, impl.ErrNameExists) {
			t.Fatalf("concurrent link error = %v, want ErrNameExists", item.err)
		}
	}
	if success != 1 {
		t.Fatalf("successful links = %d, want exactly 1", success)
	}
	if entries := g.DirEntries("/d"); len(entries) != 1 || entries[0] != "same" {
		t.Fatalf("entries = %v, want one entry", entries)
	}
	if stats := g.Stats(); stats.LinkAttempts != 2 || stats.Named != 1 {
		t.Fatalf("stats = %+v, want two attempts and one named file", stats)
	}
}

func TestSnapshotRestorePreservesEntries(t *testing.T) {
	g := newOtmpGuard()
	mustRegisterDirectory(t, g, "/d", 0o755, "root")
	named := mustCreateAnon(t, g, "/d", 0o600, "root")
	mustWriteAnon(t, g, named.ID, []byte("named"))
	if _, err := g.Link(impl.LinkRequest{FileID: named.ID, Dir: "/d", Name: "named", Owner: "root", Generation: 1}); err != nil {
		t.Fatalf("Link failed: %v", err)
	}
	anon := mustCreateAnon(t, g, "/d", 0o640, "root")
	mustWriteAnon(t, g, anon.ID, []byte("anonymous"))
	beforeStats := g.Stats()
	beforeFiles := g.Files()
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newOtmpGuard()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != beforeStats {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), beforeStats)
	}
	if len(restored.Files()) != len(beforeFiles) {
		t.Fatalf("restored files = %+v, want %d files", restored.Files(), len(beforeFiles))
	}
	entries := restored.DirEntries("/d")
	if len(entries) != 1 || entries[0] != "named" {
		t.Fatalf("restored entries = %v, want [named]", entries)
	}
	if kept, ok := restored.Lookup("/d", "named"); !ok || kept.ID != named.ID {
		t.Fatalf("restored lookup = %+v/%v, want the named file", kept, ok)
	}
	if current, ok := restored.File(anon.ID); !ok || current.Named {
		t.Fatalf("restored anonymous file = %+v/%v, want it unnamed", current, ok)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil Restore error = %v, want ErrBadSnapshot", err)
	}
	if restored.Stats() != beforeStats {
		t.Fatalf("stats changed after a rejected restore: %+v", restored.Stats())
	}
}
