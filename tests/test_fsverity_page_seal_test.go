package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-safety-sys-04"
)

func newSealMachine() *impl.FsverityPageSeal {
	return impl.NewFsverityPageSeal(impl.SealConfig{
		MaxFileBytes:    1 << 20,
		MaxTreeBlocks:   64,
		MaxBlockSize:    4096,
		MaxWritableMaps: 4,
	})
}

func sealFile(t *testing.T, s *impl.FsverityPageSeal, inode string, data []byte) impl.SealDescriptor {
	t.Helper()
	if _, err := s.CreateFile(inode, int64(len(data)), 4096); err != nil {
		t.Fatalf("CreateFile(%q) failed: %v", inode, err)
	}
	if _, err := s.WritePage(inode, 0, data); err != nil {
		t.Fatalf("WritePage(%q) failed: %v", inode, err)
	}
	if _, err := s.BeginBuild(inode, "sha256"); err != nil {
		t.Fatalf("BeginBuild(%q) failed: %v", inode, err)
	}
	if _, err := s.PersistTree(inode); err != nil {
		t.Fatalf("PersistTree(%q) failed: %v", inode, err)
	}
	desc, err := s.CommitSeal(inode)
	if err != nil {
		t.Fatalf("CommitSeal(%q) failed: %v", inode, err)
	}
	return desc
}

func TestCreateFileValidation(t *testing.T) {
	s := newSealMachine()
	if _, err := s.CreateFile("", 4096, 4096); !errors.Is(err, impl.ErrInvalidFile) {
		t.Fatalf("empty inode error = %v, want ErrInvalidFile", err)
	}
	if _, err := s.CreateFile("f1", 0, 4096); !errors.Is(err, impl.ErrInvalidSize) {
		t.Fatalf("zero size error = %v, want ErrInvalidSize", err)
	}
	if _, err := s.CreateFile("f1", 4096, 1000); !errors.Is(err, impl.ErrInvalidBlockSize) {
		t.Fatalf("bad block size error = %v, want ErrInvalidBlockSize", err)
	}
	if _, err := s.CreateFile("f1", 4096, 8192); !errors.Is(err, impl.ErrInvalidBlockSize) {
		t.Fatalf("oversized block error = %v, want ErrInvalidBlockSize", err)
	}
	file, err := s.CreateFile("f1", 16384, 4096)
	if err != nil {
		t.Fatalf("CreateFile failed: %v", err)
	}
	if file.Version != 1 || file.State != impl.StateUnsealed || file.Sealed || len(file.Pages) != 4 || file.BlockSize != 4096 {
		t.Fatalf("file = %+v, want an unsealed file with four pages", file)
	}
	if _, err := s.CreateFile("f1", 4096, 4096); !errors.Is(err, impl.ErrFileExists) {
		t.Fatalf("duplicate file error = %v, want ErrFileExists", err)
	}
	if _, err := s.WritePage("missing", 0, []byte("x")); !errors.Is(err, impl.ErrFileNotFound) {
		t.Fatalf("missing write error = %v, want ErrFileNotFound", err)
	}
}

func TestWriteAndReadUnsealedPages(t *testing.T) {
	s := newSealMachine()
	if _, err := s.CreateFile("f", 8192, 4096); err != nil {
		t.Fatalf("CreateFile failed: %v", err)
	}
	if _, err := s.WritePage("f", 0, []byte("page-one")); err != nil {
		t.Fatalf("WritePage failed: %v", err)
	}
	data, err := s.ReadPage("f", 0)
	if err != nil || string(data) != "page-one" {
		t.Fatalf("ReadPage = %q/%v, want page-one", data, err)
	}
	if _, err := s.ReadPage("f", 2); !errors.Is(err, impl.ErrPageRange) {
		t.Fatalf("page range error = %v, want ErrPageRange", err)
	}
	tooLarge := make([]byte, 4097)
	if _, err := s.WritePage("f", 0, tooLarge); !errors.Is(err, impl.ErrPageTooLarge) {
		t.Fatalf("oversized page error = %v, want ErrPageTooLarge", err)
	}
	empty, err := s.ReadPage("f", 1)
	if err != nil || len(empty) != 0 {
		t.Fatalf("unwritten page = %q/%v, want an empty page", empty, err)
	}
}

func TestMappingTokensAndBudget(t *testing.T) {
	s := newSealMachine()
	if _, err := s.CreateFile("f", 4096, 4096); err != nil {
		t.Fatalf("CreateFile failed: %v", err)
	}
	first, err := s.MapWritable("f")
	if err != nil || first == 0 {
		t.Fatalf("first MapWritable = %d/%v, want a non zero token", first, err)
	}
	second, err := s.MapWritable("f")
	if err != nil || second == first {
		t.Fatalf("second MapWritable = %d/%v, want a distinct token", second, err)
	}
	if err := s.UnmapWritable("f", first); err != nil {
		t.Fatalf("UnmapWritable failed: %v", err)
	}
	if err := s.UnmapWritable("f", first); !errors.Is(err, impl.ErrBadMapping) {
		t.Fatalf("repeated unmap error = %v, want ErrBadMapping", err)
	}
	tight := impl.NewFsverityPageSeal(impl.SealConfig{MaxFileBytes: 1 << 20, MaxTreeBlocks: 8, MaxBlockSize: 4096, MaxWritableMaps: 1})
	if _, err := tight.CreateFile("g", 4096, 4096); err != nil {
		t.Fatalf("CreateFile g failed: %v", err)
	}
	if _, err := tight.MapWritable("g"); err != nil {
		t.Fatalf("first tight MapWritable failed: %v", err)
	}
	if _, err := tight.MapWritable("g"); !errors.Is(err, impl.ErrMappingBudget) {
		t.Fatalf("mapping budget error = %v, want ErrMappingBudget", err)
	}
}

func TestBuildStateOrdering(t *testing.T) {
	s := newSealMachine()
	if _, err := s.CreateFile("f", 4096, 4096); err != nil {
		t.Fatalf("CreateFile failed: %v", err)
	}
	if _, err := s.PersistTree("f"); !errors.Is(err, impl.ErrInvalidState) {
		t.Fatalf("persist before build error = %v, want ErrInvalidState", err)
	}
	if _, err := s.BeginBuild("f", "sha256"); err != nil {
		t.Fatalf("BeginBuild failed: %v", err)
	}
	if _, err := s.WritePage("f", 0, []byte("late")); !errors.Is(err, impl.ErrInvalidState) {
		t.Fatalf("write during build error = %v, want ErrInvalidState", err)
	}
	persisted, err := s.PersistTree("f")
	if err != nil {
		t.Fatalf("PersistTree failed: %v", err)
	}
	if persisted.State != impl.StateTreePersisted || persisted.Root == "" || persisted.TreeBlocks < 1 {
		t.Fatalf("persisted = %+v, want a non empty root and tree blocks", persisted)
	}
	if _, err := s.PersistTree("f"); !errors.Is(err, impl.ErrInvalidState) {
		t.Fatalf("repeated persist error = %v, want ErrInvalidState", err)
	}
	if _, err := s.CreateFile("g", 4096, 4096); err != nil {
		t.Fatalf("CreateFile g failed: %v", err)
	}
	if _, err := s.BeginBuild("g", "sha256"); err != nil {
		t.Fatalf("BeginBuild g failed: %v", err)
	}
	if _, err := s.CommitSeal("g"); !errors.Is(err, impl.ErrNotPersisted) {
		t.Fatalf("commit before persist error = %v, want ErrNotPersisted", err)
	}
}

func TestCommitSealMakesFileReadOnly(t *testing.T) {
	s := newSealMachine()
	desc := sealFile(t, s, "f", []byte("sealed-data"))
	if desc.Inode != "f" || desc.Root == "" || desc.Algorithm != "sha256" || desc.BlockSize != 4096 || desc.Pages != 1 {
		t.Fatalf("descriptor = %+v, want complete sealed metadata", desc)
	}
	file, err := s.BeginBuild("f", "sha256")
	if err == nil {
		t.Fatalf("BeginBuild on a sealed file returned %+v", file)
	}
	data, err := s.ReadPage("f", 0)
	if err != nil || string(data) != "sealed-data" {
		t.Fatalf("sealed read = %q/%v, want sealed-data", data, err)
	}
	if _, err := s.WritePage("f", 0, []byte("change")); !errors.Is(err, impl.ErrReadOnly) {
		t.Fatalf("sealed write error = %v, want ErrReadOnly", err)
	}
	if _, err := s.MapWritable("f"); !errors.Is(err, impl.ErrReadOnly) {
		t.Fatalf("sealed mapping error = %v, want ErrReadOnly", err)
	}
	got, ok := s.Descriptor("f")
	if !ok || got.Root != desc.Root || got.Version != desc.Version {
		t.Fatalf("Descriptor = %+v/%v, want the committed descriptor", got, ok)
	}
	if stats := s.Stats(); stats.Sealed != 1 || stats.Files != 1 {
		t.Fatalf("stats = %+v, want one sealed file", stats)
	}
}

func TestSealedReadAllPages(t *testing.T) {
	s := newSealMachine()
	if _, err := s.CreateFile("f", 8192, 4096); err != nil {
		t.Fatalf("CreateFile failed: %v", err)
	}
	if _, err := s.WritePage("f", 0, []byte("first")); err != nil {
		t.Fatalf("WritePage 0 failed: %v", err)
	}
	if _, err := s.WritePage("f", 1, []byte("second")); err != nil {
		t.Fatalf("WritePage 1 failed: %v", err)
	}
	if _, err := s.BeginBuild("f", "sha256"); err != nil {
		t.Fatalf("BeginBuild failed: %v", err)
	}
	if _, err := s.PersistTree("f"); err != nil {
		t.Fatalf("PersistTree failed: %v", err)
	}
	if _, err := s.CommitSeal("f"); err != nil {
		t.Fatalf("CommitSeal failed: %v", err)
	}
	if data, err := s.ReadPage("f", 0); err != nil || string(data) != "first" {
		t.Fatalf("read page 0 = %q/%v, want first", data, err)
	}
	if data, err := s.ReadPage("f", 1); err != nil || string(data) != "second" {
		t.Fatalf("read page 1 = %q/%v, want second", data, err)
	}
	if _, err := s.ReadPage("f", 2); !errors.Is(err, impl.ErrPageRange) {
		t.Fatalf("page range error = %v, want ErrPageRange", err)
	}
	if stats := s.Stats(); stats.Verified != 2 || stats.IntegrityErrors != 0 {
		t.Fatalf("stats = %+v, want two clean verified reads", stats)
	}
}

func TestPageRewriteBeforeSeal(t *testing.T) {
	s := newSealMachine()
	if _, err := s.CreateFile("f", 4096, 4096); err != nil {
		t.Fatalf("CreateFile failed: %v", err)
	}
	if _, err := s.WritePage("f", 0, []byte("one")); err != nil {
		t.Fatalf("first WritePage failed: %v", err)
	}
	if _, err := s.WritePage("f", 0, []byte("two")); err != nil {
		t.Fatalf("second WritePage failed: %v", err)
	}
	if data, err := s.ReadPage("f", 0); err != nil || string(data) != "two" {
		t.Fatalf("read before seal = %q/%v, want two", data, err)
	}
	if _, err := s.BeginBuild("f", "sha256"); err != nil {
		t.Fatalf("BeginBuild failed: %v", err)
	}
	if _, err := s.PersistTree("f"); err != nil {
		t.Fatalf("PersistTree failed: %v", err)
	}
	desc, err := s.CommitSeal("f")
	if err != nil {
		t.Fatalf("CommitSeal failed: %v", err)
	}
	if data, err := s.ReadPage("f", 0); err != nil || string(data) != "two" {
		t.Fatalf("read after seal = %q/%v, want two", data, err)
	}
	if desc.Root == "" {
		t.Fatal("descriptor root is empty")
	}
}

func TestDescriptorVisibility(t *testing.T) {
	s := newSealMachine()
	if _, err := s.CreateFile("f", 4096, 4096); err != nil {
		t.Fatalf("CreateFile failed: %v", err)
	}
	if _, err := s.WritePage("f", 0, []byte("data")); err != nil {
		t.Fatalf("WritePage failed: %v", err)
	}
	if _, ok := s.Descriptor("f"); ok {
		t.Fatal("descriptor visible before the build")
	}
	if _, err := s.AbortBuild("f"); !errors.Is(err, impl.ErrInvalidState) {
		t.Fatalf("abort before build error = %v, want ErrInvalidState", err)
	}
	if _, err := s.BeginBuild("f", "sha256"); err != nil {
		t.Fatalf("BeginBuild failed: %v", err)
	}
	if _, ok := s.Descriptor("f"); ok {
		t.Fatal("descriptor visible during the build")
	}
	if _, err := s.PersistTree("f"); err != nil {
		t.Fatalf("PersistTree failed: %v", err)
	}
	if _, ok := s.Descriptor("f"); ok {
		t.Fatal("descriptor visible before the seal commit")
	}
	committed, err := s.CommitSeal("f")
	if err != nil {
		t.Fatalf("CommitSeal failed: %v", err)
	}
	desc, ok := s.Descriptor("f")
	if !ok || desc.Root != committed.Root || desc.Version != committed.Version {
		t.Fatalf("descriptor = %+v/%v, want the committed metadata", desc, ok)
	}
}

func TestSealBudgets(t *testing.T) {
	tight := impl.NewFsverityPageSeal(impl.SealConfig{MaxFileBytes: 100, MaxTreeBlocks: 8, MaxBlockSize: 4096, MaxWritableMaps: 4})
	if _, err := tight.CreateFile("f", 200, 4096); !errors.Is(err, impl.ErrFileSizeBudget) {
		t.Fatalf("file size budget error = %v, want ErrFileSizeBudget", err)
	}
	tree := impl.NewFsverityPageSeal(impl.SealConfig{MaxFileBytes: 1 << 20, MaxTreeBlocks: 1, MaxBlockSize: 4096, MaxWritableMaps: 4})
	if _, err := tree.CreateFile("f", 65536, 4096); err != nil {
		t.Fatalf("CreateFile failed: %v", err)
	}
	if _, err := tree.BeginBuild("f", "sha256"); !errors.Is(err, impl.ErrTreeBudget) {
		t.Fatalf("tree budget error = %v, want ErrTreeBudget", err)
	}
	small := impl.NewFsverityPageSeal(impl.SealConfig{MaxFileBytes: 1 << 20, MaxTreeBlocks: 8, MaxBlockSize: 1024, MaxWritableMaps: 1})
	if _, err := small.CreateFile("f", 4096, 4096); !errors.Is(err, impl.ErrInvalidBlockSize) {
		t.Fatalf("small block limit error = %v, want ErrInvalidBlockSize", err)
	}
	if _, err := small.CreateFile("f", 512, 512); err != nil {
		t.Fatalf("CreateFile with small block failed: %v", err)
	}
	if _, err := small.MapWritable("f"); err != nil {
		t.Fatalf("first MapWritable failed: %v", err)
	}
	if _, err := small.MapWritable("f"); !errors.Is(err, impl.ErrMappingBudget) {
		t.Fatalf("mapping budget error = %v, want ErrMappingBudget", err)
	}
}

func TestUnsupportedAlgorithmAndDoubleSeal(t *testing.T) {
	s := newSealMachine()
	if _, err := s.CreateFile("f", 4096, 4096); err != nil {
		t.Fatalf("CreateFile failed: %v", err)
	}
	if _, err := s.BeginBuild("f", "sha512"); !errors.Is(err, impl.ErrUnsupportedAlgorithm) {
		t.Fatalf("algorithm error = %v, want ErrUnsupportedAlgorithm", err)
	}
	if file, _ := s.BeginBuild("f", "sha256"); file.State != impl.StateBuilding {
		t.Fatalf("file = %+v, want a sha256 build after the rejected algorithm", file)
	}
	if _, err := s.PersistTree("f"); err != nil {
		t.Fatalf("PersistTree failed: %v", err)
	}
	if _, err := s.CommitSeal("f"); err != nil {
		t.Fatalf("CommitSeal failed: %v", err)
	}
	if _, err := s.CommitSeal("f"); !errors.Is(err, impl.ErrAlreadySealed) {
		t.Fatalf("double seal error = %v, want ErrAlreadySealed", err)
	}
	if _, err := s.BeginBuild("f", "sha256"); !errors.Is(err, impl.ErrAlreadySealed) {
		t.Fatalf("rebuild on sealed file error = %v, want ErrAlreadySealed", err)
	}
}

func TestMerkleRootTracksContent(t *testing.T) {
	s := newSealMachine()
	first := sealFile(t, s, "first", []byte("same-content"))
	second := sealFile(t, s, "second", []byte("same-content"))
	if first.Root == "" || first.Root != second.Root {
		t.Fatalf("roots = %q/%q, want equal roots for equal content", first.Root, second.Root)
	}
	third := sealFile(t, s, "third", []byte("other-content"))
	if third.Root == first.Root {
		t.Fatalf("root = %q, want different roots for different content", third.Root)
	}
	if first.TreeBlocks != second.TreeBlocks || first.Pages != second.Pages {
		t.Fatalf("descriptors = %+v/%+v, want the same tree geometry", first, second)
	}
}

func TestVerifyDescriptorChecksVersionAndRoot(t *testing.T) {
	s := newSealMachine()
	desc := sealFile(t, s, "f", []byte("verified"))
	if err := s.VerifyDescriptor(desc); err != nil {
		t.Fatalf("VerifyDescriptor failed: %v", err)
	}
	wrongVersion := desc
	wrongVersion.Version++
	if err := s.VerifyDescriptor(wrongVersion); !errors.Is(err, impl.ErrVersionMismatch) {
		t.Fatalf("version error = %v, want ErrVersionMismatch", err)
	}
	wrongRoot := desc
	wrongRoot.Root = "deadbeef"
	if err := s.VerifyDescriptor(wrongRoot); !errors.Is(err, impl.ErrRootMismatch) {
		t.Fatalf("root error = %v, want ErrRootMismatch", err)
	}
	wrongInode := desc
	wrongInode.Inode = "other"
	if err := s.VerifyDescriptor(wrongInode); !errors.Is(err, impl.ErrDescriptorMismatch) {
		t.Fatalf("inode error = %v, want ErrDescriptorMismatch", err)
	}
	if _, err := s.CreateFile("plain", 4096, 4096); err != nil {
		t.Fatalf("CreateFile plain failed: %v", err)
	}
	if err := s.VerifyDescriptor(impl.SealDescriptor{Inode: "plain"}); !errors.Is(err, impl.ErrNotSealed) {
		t.Fatalf("unsealed descriptor error = %v, want ErrNotSealed", err)
	}
}

func TestConcurrentCommitSingleWinner(t *testing.T) {
	s := newSealMachine()
	if _, err := s.CreateFile("f", 4096, 4096); err != nil {
		t.Fatalf("CreateFile failed: %v", err)
	}
	if _, err := s.WritePage("f", 0, []byte("contended")); err != nil {
		t.Fatalf("WritePage failed: %v", err)
	}
	if _, err := s.BeginBuild("f", "sha256"); err != nil {
		t.Fatalf("BeginBuild failed: %v", err)
	}
	if _, err := s.PersistTree("f"); err != nil {
		t.Fatalf("PersistTree failed: %v", err)
	}
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.CommitSeal("f")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	success := 0
	for err := range errs {
		if err == nil {
			success++
		} else if !errors.Is(err, impl.ErrAlreadySealed) && !errors.Is(err, impl.ErrInvalidState) {
			t.Fatalf("concurrent commit error = %v, want a seal state error", err)
		}
	}
	if success != 1 {
		t.Fatalf("successful commits = %d, want exactly 1", success)
	}
	if stats := s.Stats(); stats.Sealed != 1 {
		t.Fatalf("stats = %+v, want one sealed file", stats)
	}
}

func TestSnapshotRestorePreservesSeals(t *testing.T) {
	s := newSealMachine()
	sealed := sealFile(t, s, "sealed", []byte("sealed-content"))
	if _, err := s.CreateFile("open", 4096, 4096); err != nil {
		t.Fatalf("CreateFile open failed: %v", err)
	}
	if _, err := s.WritePage("open", 0, []byte("draft")); err != nil {
		t.Fatalf("WritePage open failed: %v", err)
	}
	before := s.Stats()
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSealMachine()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != before {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), before)
	}
	got, ok := restored.Descriptor("sealed")
	if !ok || got.Root != sealed.Root || got.Version != sealed.Version {
		t.Fatalf("restored descriptor = %+v/%v, want %+v", got, ok, sealed)
	}
	if page, err := restored.ReadPage("sealed", 0); err != nil || string(page) != "sealed-content" {
		t.Fatalf("restored read = %q/%v, want sealed-content", page, err)
	}
	if _, err := restored.WritePage("open", 0, []byte("next")); err != nil {
		t.Fatalf("restored open write failed: %v", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil Restore error = %v, want ErrBadSnapshot", err)
	}
	if restored.Stats() != before {
		t.Fatalf("stats changed after a rejected restore: %+v", restored.Stats())
	}
}

func TestStatsCountersWithoutTamper(t *testing.T) {
	s := newSealMachine()
	desc := sealFile(t, s, "one", []byte("one"))
	if desc.Pages != 1 {
		t.Fatalf("descriptor pages = %d, want 1", desc.Pages)
	}
	if _, err := s.CreateFile("two", 8192, 4096); err != nil {
		t.Fatalf("CreateFile failed: %v", err)
	}
	if _, err := s.WritePage("two", 0, []byte("a")); err != nil {
		t.Fatalf("WritePage failed: %v", err)
	}
	if _, err := s.WritePage("two", 5, []byte("b")); !errors.Is(err, impl.ErrPageRange) {
		t.Fatalf("page range error = %v, want ErrPageRange", err)
	}
	if _, err := s.ReadPage("one", 0); err != nil {
		t.Fatalf("ReadPage failed: %v", err)
	}
	stats := s.Stats()
	if stats.Files != 2 || stats.Sealed != 1 || stats.IntegrityErrors != 0 || stats.Verified != 1 {
		t.Fatalf("stats = %+v, want two files, one sealed and one verified read", stats)
	}
	if stats.Rejected < 1 {
		t.Fatalf("stats = %+v, want at least one rejection", stats)
	}
}
