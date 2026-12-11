package task

import (
	"errors"
	"testing"

	impl "gsb/batch69-go-infra-multipart-resume-merge"
)

func testTreeConfig() impl.TreeConfig {
	return impl.TreeConfig{
		MaxFiles:         8,
		MaxChunks:        64,
		MaxChunkBytes:    1024,
		MaxFileBytes:     65536,
		MaxWindowChunks:  16,
		MaxScanPerSubmit: 64,
	}
}

func registerTestFile(t *testing.T, v *impl.ChunkTreeVerifier, id string, size, chunkSize int64) impl.FileView {
	t.Helper()
	view, err := v.RegisterFile(id, size, chunkSize)
	if err != nil {
		t.Fatalf("RegisterFile(%q,%d,%d): %v", id, size, chunkSize, err)
	}
	return view
}

func TestApplyLimitsAdoptsTreeBounds(t *testing.T) {
	v := impl.NewChunkTreeVerifier(testTreeConfig())
	want := impl.TreeConfig{
		MaxFiles:         12,
		MaxChunks:        128,
		MaxChunkBytes:    2048,
		MaxFileBytes:     131072,
		MaxWindowChunks:  32,
		MaxScanPerSubmit: 96,
	}
	if err := v.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := v.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	if stats := v.Stats(); stats.Files != 0 || stats.Submitted != 0 || stats.Finalized != 0 {
		t.Fatalf("Stats() = %+v, want an empty verifier", stats)
	}
	if files := v.ListFiles(); len(files) != 0 {
		t.Fatalf("ListFiles() = %+v, want no files", files)
	}
}

func TestApplyLimitsRejectsInvalidBounds(t *testing.T) {
	v := impl.NewChunkTreeVerifier(testTreeConfig())
	cases := []impl.TreeConfig{
		{MaxFiles: 0, MaxChunks: 8, MaxChunkBytes: 256, MaxFileBytes: 1024, MaxWindowChunks: 4, MaxScanPerSubmit: 8},
		{MaxFiles: 4, MaxChunks: 0, MaxChunkBytes: 256, MaxFileBytes: 1024, MaxWindowChunks: 4, MaxScanPerSubmit: 8},
		{MaxFiles: 4, MaxChunks: 8, MaxChunkBytes: 0, MaxFileBytes: 1024, MaxWindowChunks: 4, MaxScanPerSubmit: 8},
		{MaxFiles: 4, MaxChunks: 8, MaxChunkBytes: 256, MaxFileBytes: 0, MaxWindowChunks: 4, MaxScanPerSubmit: 8},
		{MaxFiles: 4, MaxChunks: 8, MaxChunkBytes: 256, MaxFileBytes: 1024, MaxWindowChunks: 0, MaxScanPerSubmit: 8},
	}
	for i, cfg := range cases {
		if err := v.ApplyLimits(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyLimits(%+v) error = %v, want ErrInvalidArgument", i, cfg, err)
		}
	}
}

func TestRegisterFileReportsChunkPlan(t *testing.T) {
	v := impl.NewChunkTreeVerifier(testTreeConfig())
	view := registerTestFile(t, v, "blob", 4096, 1024)
	if view.FileID != "blob" || view.Generation != 1 || view.Chunks != 4 || view.ChunkSize != 1024 || view.Bytes != 4096 {
		t.Fatalf("RegisterFile = %+v, want four 1024 byte chunks", view)
	}
	if view.Window != 16 || view.State != impl.FileAccepting {
		t.Fatalf("RegisterFile = %+v, want the default window and accepting state", view)
	}
	stored, ok := v.FileInfo("blob")
	if !ok || stored != view {
		t.Fatalf("FileInfo = %+v/%v, want the registered file", stored, ok)
	}
	if files := v.ListFiles(); len(files) != 1 || files[0].FileID != "blob" {
		t.Fatalf("ListFiles() = %+v, want one file", files)
	}
	if count := v.ChunkCount("blob"); count != 0 {
		t.Fatalf("ChunkCount() = %d, want 0", count)
	}
	if stats := v.Stats(); stats.Files != 1 || stats.Registers != 1 {
		t.Fatalf("Stats() = %+v, want one registered file", stats)
	}
}

func TestRegisterFileRejectsInvalidPlan(t *testing.T) {
	v := impl.NewChunkTreeVerifier(testTreeConfig())
	if _, err := v.RegisterFile("", 1024, 256); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("RegisterFile with an empty id error = %v, want ErrInvalidArgument", err)
	}
	if _, err := v.RegisterFile("empty", 0, 256); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("RegisterFile with a zero size error = %v, want ErrInvalidArgument", err)
	}
	if _, err := v.RegisterFile("sizeless", 1024, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("RegisterFile with a zero chunk size error = %v, want ErrInvalidArgument", err)
	}
	if _, err := v.RegisterFile("wide", 1024, 2048); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("RegisterFile beyond MaxChunkBytes error = %v, want ErrInvalidArgument", err)
	}
	roomy := testTreeConfig()
	roomy.MaxChunks = 200
	big := impl.NewChunkTreeVerifier(roomy)
	if _, err := big.RegisterFile("huge", 65537, 1024); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("RegisterFile beyond MaxFileBytes error = %v, want ErrInvalidArgument", err)
	}
	if _, err := v.RegisterFile("many", 65536, 512); !errors.Is(err, impl.ErrChunkCap) {
		t.Fatalf("RegisterFile beyond MaxChunks error = %v, want ErrChunkCap", err)
	}
}

func TestRegisterFileRejectsDuplicateAndFileCap(t *testing.T) {
	cfg := testTreeConfig()
	cfg.MaxFiles = 2
	v := impl.NewChunkTreeVerifier(cfg)
	registerTestFile(t, v, "a", 1024, 256)
	registerTestFile(t, v, "b", 1024, 256)
	if _, err := v.RegisterFile("a", 1024, 256); !errors.Is(err, impl.ErrFileExists) {
		t.Fatalf("duplicate RegisterFile error = %v, want ErrFileExists", err)
	}
	if _, err := v.RegisterFile("c", 1024, 256); !errors.Is(err, impl.ErrFileCap) {
		t.Fatalf("RegisterFile at the file cap error = %v, want ErrFileCap", err)
	}
	if stats := v.Stats(); stats.Files != 2 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want two files and two rejections", stats)
	}
}

func TestSetWindowReportsOutOfOrderBound(t *testing.T) {
	v := impl.NewChunkTreeVerifier(testTreeConfig())
	registerTestFile(t, v, "blob", 4096, 1024)
	view, err := v.SetWindow("blob", 4)
	if err != nil {
		t.Fatalf("SetWindow: %v", err)
	}
	if view.Window != 4 {
		t.Fatalf("SetWindow = %+v, want a window of 4", view)
	}
	if window, ok := v.WindowOf("blob"); !ok || window != 4 {
		t.Fatalf("WindowOf = %d/%v, want 4/true", window, ok)
	}
	if _, err := v.SetWindow("blob", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("SetWindow to zero error = %v, want ErrInvalidArgument", err)
	}
	if _, err := v.SetWindow("blob", 17); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("SetWindow beyond the cap error = %v, want ErrInvalidArgument", err)
	}
	if _, err := v.SetWindow("ghost", 4); !errors.Is(err, impl.ErrFileMissing) {
		t.Fatalf("SetWindow on an unknown file error = %v, want ErrFileMissing", err)
	}
}

func TestDropFileAndListFilesReconcile(t *testing.T) {
	v := impl.NewChunkTreeVerifier(testTreeConfig())
	registerTestFile(t, v, "a", 2048, 1024)
	registerTestFile(t, v, "b", 4096, 1024)
	if _, err := v.SubmitChunk("a", 0, "sha256:aaa"); err != nil {
		t.Fatalf("SubmitChunk: %v", err)
	}
	if err := v.DropFile("a"); err != nil {
		t.Fatalf("DropFile: %v", err)
	}
	files := v.ListFiles()
	if len(files) != 1 || files[0].FileID != "b" {
		t.Fatalf("ListFiles() = %+v, want only the remaining file", files)
	}
	if _, ok := v.FileInfo("a"); ok {
		t.Fatal("FileInfo reports a dropped file")
	}
	if count := v.ChunkCount("a"); count != 0 {
		t.Fatalf("ChunkCount() = %d, want 0 for a dropped file", count)
	}
	if err := v.DropFile("a"); !errors.Is(err, impl.ErrFileMissing) {
		t.Fatalf("DropFile on a missing file error = %v, want ErrFileMissing", err)
	}
	if stats := v.Stats(); stats.Files != 1 || stats.Drops != 1 {
		t.Fatalf("Stats() = %+v, want one file and one drop", stats)
	}
}
