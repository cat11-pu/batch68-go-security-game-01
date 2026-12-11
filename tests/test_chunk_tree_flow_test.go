package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch69-go-infra-multipart-resume-merge"
)

func fillTestFile(t *testing.T, v *impl.ChunkTreeVerifier, id string, chunks int) {
	t.Helper()
	for i := 0; i < chunks; i++ {
		if _, err := v.SubmitChunk(id, i, "sha256:chunk-"+string(rune('a'+i))); err != nil {
			t.Fatalf("SubmitChunk(%q,%d): %v", id, i, err)
		}
	}
}

func TestSubmitChunkRecordsDigestAndAdvancesFrontier(t *testing.T) {
	v := impl.NewChunkTreeVerifier(testTreeConfig())
	registerTestFile(t, v, "blob", 4096, 1024)
	chunk, err := v.SubmitChunk("blob", 0, "sha256:aaa")
	if err != nil {
		t.Fatalf("SubmitChunk: %v", err)
	}
	if chunk.FileID != "blob" || chunk.Index != 0 || chunk.Digest != "sha256:aaa" {
		t.Fatalf("SubmitChunk = %+v, want chunk 0 of blob", chunk)
	}
	if chunk.Size != 1024 || chunk.State != impl.ChunkCommitted || chunk.Generation != 1 {
		t.Fatalf("SubmitChunk = %+v, want a 1024 byte committed chunk at generation 1", chunk)
	}
	stored, ok := v.ChunkOf("blob", 0)
	if !ok || stored != chunk {
		t.Fatalf("ChunkOf = %+v/%v, want the submitted chunk", stored, ok)
	}
	if frontier, ok := v.Frontier("blob"); !ok || frontier != 1 {
		t.Fatalf("Frontier = %d/%v, want 1/true", frontier, ok)
	}
	if count := v.ChunkCount("blob"); count != 1 {
		t.Fatalf("ChunkCount() = %d, want 1", count)
	}
	if stats := v.Stats(); stats.Submitted != 1 || stats.Advanced != 1 {
		t.Fatalf("Stats() = %+v, want one submission advancing the frontier once", stats)
	}
}

func TestSubmitChunkRejectsOutOfSpanAndBeyondWindow(t *testing.T) {
	v := impl.NewChunkTreeVerifier(testTreeConfig())
	registerTestFile(t, v, "blob", 4096, 1024)
	if _, err := v.SetWindow("blob", 1); err != nil {
		t.Fatalf("SetWindow: %v", err)
	}
	if _, err := v.SubmitChunk("blob", -1, "sha256:x"); !errors.Is(err, impl.ErrChunkOutOfSpan) {
		t.Fatalf("SubmitChunk before the span error = %v, want ErrChunkOutOfSpan", err)
	}
	if _, err := v.SubmitChunk("blob", 4, "sha256:x"); !errors.Is(err, impl.ErrChunkOutOfSpan) {
		t.Fatalf("SubmitChunk at the span end error = %v, want ErrChunkOutOfSpan", err)
	}
	if _, err := v.SubmitChunk("blob", 3, "sha256:x"); !errors.Is(err, impl.ErrChunkAheadOfWindow) {
		t.Fatalf("SubmitChunk ahead of the window error = %v, want ErrChunkAheadOfWindow", err)
	}
	if _, err := v.SubmitChunk("ghost", 0, "sha256:x"); !errors.Is(err, impl.ErrFileMissing) {
		t.Fatalf("SubmitChunk on an unknown file error = %v, want ErrFileMissing", err)
	}
	if count := v.ChunkCount("blob"); count != 0 {
		t.Fatalf("ChunkCount() = %d, want 0 after rejections", count)
	}
	if stats := v.Stats(); stats.Rejected != 4 {
		t.Fatalf("Stats() = %+v, want four rejections", stats)
	}
}

func TestFrontierStopsAtFirstHole(t *testing.T) {
	v := impl.NewChunkTreeVerifier(testTreeConfig())
	registerTestFile(t, v, "blob", 4096, 1024)
	if _, err := v.SetWindow("blob", 8); err != nil {
		t.Fatalf("SetWindow: %v", err)
	}
	if _, err := v.SubmitChunk("blob", 0, "sha256:aaa"); err != nil {
		t.Fatalf("SubmitChunk 0: %v", err)
	}
	if _, err := v.SubmitChunk("blob", 2, "sha256:ccc"); err != nil {
		t.Fatalf("SubmitChunk 2: %v", err)
	}
	if frontier, _ := v.Frontier("blob"); frontier != 1 {
		t.Fatalf("Frontier() = %d, want 1 before the hole is filled", frontier)
	}
	pending := v.PendingChunks("blob")
	if len(pending) != 1 || pending[0] != 2 {
		t.Fatalf("PendingChunks() = %+v, want [2]", pending)
	}
	if _, err := v.SubmitChunk("blob", 1, "sha256:bbb"); err != nil {
		t.Fatalf("SubmitChunk 1: %v", err)
	}
	if frontier, _ := v.Frontier("blob"); frontier != 3 {
		t.Fatalf("Frontier() = %d, want 3 once the hole is filled", frontier)
	}
	if pending := v.PendingChunks("blob"); len(pending) != 0 {
		t.Fatalf("PendingChunks() = %+v, want none", pending)
	}
	if stats := v.Stats(); stats.Advanced != 3 || stats.Submitted != 3 {
		t.Fatalf("Stats() = %+v, want three submissions advancing three chunks", stats)
	}
}

func TestDuplicateChunkWithSameDigestIsIdempotent(t *testing.T) {
	v := impl.NewChunkTreeVerifier(testTreeConfig())
	registerTestFile(t, v, "blob", 4096, 1024)
	first, err := v.SubmitChunk("blob", 0, "sha256:aaa")
	if err != nil {
		t.Fatalf("SubmitChunk: %v", err)
	}
	second, err := v.SubmitChunk("blob", 0, "sha256:aaa")
	if err != nil {
		t.Fatalf("repeated SubmitChunk: %v", err)
	}
	if second != first {
		t.Fatalf("repeated SubmitChunk = %+v, want the original %+v", second, first)
	}
	if count := v.ChunkCount("blob"); count != 1 {
		t.Fatalf("ChunkCount() = %d, want one chunk", count)
	}
	if stats := v.Stats(); stats.Submitted != 1 || stats.Duplicates != 1 {
		t.Fatalf("Stats() = %+v, want one submission and one duplicate", stats)
	}
}

func TestDuplicateChunkWithDifferentDigestIsRejected(t *testing.T) {
	v := impl.NewChunkTreeVerifier(testTreeConfig())
	registerTestFile(t, v, "blob", 4096, 1024)
	if _, err := v.SubmitChunk("blob", 0, "sha256:aaa"); err != nil {
		t.Fatalf("SubmitChunk: %v", err)
	}
	if _, err := v.SubmitChunk("blob", 0, "sha256:bbb"); !errors.Is(err, impl.ErrDigestConflict) {
		t.Fatalf("conflicting SubmitChunk error = %v, want ErrDigestConflict", err)
	}
	stored, ok := v.ChunkOf("blob", 0)
	if !ok || stored.Digest != "sha256:aaa" {
		t.Fatalf("ChunkOf = %+v/%v, want the original digest", stored, ok)
	}
	if stats := v.Stats(); stats.Submitted != 1 || stats.Rejected != 1 || stats.Duplicates != 0 {
		t.Fatalf("Stats() = %+v, want one submission and one rejection", stats)
	}
}

func TestVerifyRangeReconcilesLeaves(t *testing.T) {
	v := impl.NewChunkTreeVerifier(testTreeConfig())
	registerTestFile(t, v, "blob", 4096, 1024)
	fillTestFile(t, v, "blob", 4)
	report, err := v.VerifyRange("blob", 0, 2)
	if err != nil {
		t.Fatalf("VerifyRange: %v", err)
	}
	if report.FileID != "blob" || report.From != 0 || report.To != 2 {
		t.Fatalf("VerifyRange = %+v, want range 0..2", report)
	}
	if report.Leaves != 2 || report.Verified != 2 || report.Generation != 1 {
		t.Fatalf("VerifyRange = %+v, want two verified leaves at generation 1", report)
	}
	if report.RootDigest == "" || report.Scanned <= 0 {
		t.Fatalf("VerifyRange = %+v, want a branch digest and a non-zero scan count", report)
	}
	if _, err := v.VerifyRange("blob", 0, 5); !errors.Is(err, impl.ErrChunkOutOfSpan) {
		t.Fatalf("VerifyRange beyond the span error = %v, want ErrChunkOutOfSpan", err)
	}
	if _, err := v.VerifyRange("ghost", 0, 1); !errors.Is(err, impl.ErrFileMissing) {
		t.Fatalf("VerifyRange on an unknown file error = %v, want ErrFileMissing", err)
	}
	if stats := v.Stats(); stats.Verified != 2 {
		t.Fatalf("Stats() = %+v, want two verified leaves", stats)
	}
}

func TestSealRejectsLaterChunksAndFreezeThawResumes(t *testing.T) {
	v := impl.NewChunkTreeVerifier(testTreeConfig())
	registerTestFile(t, v, "blob", 4096, 1024)
	fillTestFile(t, v, "blob", 4)
	registerTestFile(t, v, "part", 4096, 1024)
	if _, err := v.SubmitChunk("part", 0, "sha256:only"); err != nil {
		t.Fatalf("SubmitChunk: %v", err)
	}
	if _, err := v.Seal("part"); !errors.Is(err, impl.ErrChunksMissing) {
		t.Fatalf("Seal with holes error = %v, want ErrChunksMissing", err)
	}
	sealed, err := v.Seal("blob")
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if sealed.State != impl.FileSealed {
		t.Fatalf("Seal = %+v, want the sealed state", sealed)
	}
	if _, err := v.SubmitChunk("blob", 0, "sha256:zzz"); !errors.Is(err, impl.ErrFileSealed) {
		t.Fatalf("SubmitChunk after seal error = %v, want ErrFileSealed", err)
	}
	root, err := v.FinalizeRoot("blob")
	if err != nil {
		t.Fatalf("FinalizeRoot: %v", err)
	}
	if root.RootDigest == "" || root.Leaves != 4 || root.Bytes != 4096 || root.Generation != 1 {
		t.Fatalf("FinalizeRoot = %+v, want a root over four chunks", root)
	}
	if stored, ok := v.RootOf("blob"); !ok || stored != root {
		t.Fatalf("RootOf = %+v/%v, want the finalized root", stored, ok)
	}
	data, err := v.FreezeState()
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("FreezeState returned an empty state")
	}
	restored := impl.NewChunkTreeVerifier(testTreeConfig())
	if err := restored.ThawState(data); err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if got, ok := restored.RootOf("blob"); !ok || got != root {
		t.Fatalf("RootOf after thaw = %+v/%v, want the frozen root", got, ok)
	}
	view, ok := restored.FileInfo("blob")
	if !ok || view.State != impl.FileFinalized {
		t.Fatalf("FileInfo after thaw = %+v/%v, want the finalized state", view, ok)
	}
	if _, err := restored.SubmitChunk("blob", 0, "sha256:late"); !errors.Is(err, impl.ErrFileSealed) {
		t.Fatalf("SubmitChunk after thaw error = %v, want ErrFileSealed", err)
	}
	if err := restored.ThawState([]byte("{")); !errors.Is(err, impl.ErrBadFreeze) {
		t.Fatalf("ThawState on a bad payload error = %v, want ErrBadFreeze", err)
	}
}

func TestConcurrentDifferentFilesKeepIndependentFrontiers(t *testing.T) {
	v := impl.NewChunkTreeVerifier(testTreeConfig())
	ids := []string{"one", "two", "three", "four"}
	var wg sync.WaitGroup
	errs := make(chan error, len(ids))
	for _, id := range ids {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if _, err := v.RegisterFile(id, 4096, 1024); err != nil {
				errs <- err
				return
			}
			for i := 0; i < 2; i++ {
				if _, err := v.SubmitChunk(id, i, "sha256:"+id); err != nil {
					errs <- err
					return
				}
			}
		}(id)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent submit: %v", err)
	}
	for _, id := range ids {
		frontier, ok := v.Frontier(id)
		if !ok || frontier != 2 {
			t.Fatalf("Frontier(%q) = %d/%v, want 2/true", id, frontier, ok)
		}
	}
	if stats := v.Stats(); stats.Files != len(ids) || stats.Submitted != int64(2*len(ids)) {
		t.Fatalf("Stats() = %+v, want %d files and %d submissions", stats, len(ids), 2*len(ids))
	}
}
