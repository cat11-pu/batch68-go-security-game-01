package task

import (
	"fmt"
	"os"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-multipart-parser-budget"
)

// TestZZConcurrentMixedSessions hammers distinct sessions from many
// goroutines and checks the ledger and generation stay exact.
func TestZZConcurrentMixedSessions(t *testing.T) {
	p := impl.NewMultipartBudgetParser(impl.Config{
		MaxUploads: 10000, MaxParts: 100000, MaxPartBytes: 128,
		MaxHeaderBytes: 32, MaxDepth: 4, MaxTempFiles: 100000,
		MaxTempBytes: 1 << 20, MaxScan: 16,
	})
	const workers = 16
	const perWorker = 40
	var wg sync.WaitGroup
	var failures sync.Mutex
	var firstErr error
	fail := func(err error) {
		failures.Lock()
		defer failures.Unlock()
		if firstErr == nil {
			firstErr = err
		}
	}
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				uid := fmt.Sprintf("w%02d-u%03d", worker, i)
				if _, err := p.OpenUpload(uid); err != nil {
					fail(err)
					return
				}
				if _, err := p.BeginPart(uid, "a", 4); err != nil {
					fail(err)
					return
				}
				if _, err := p.WritePart(uid, "a", "abcd"); err != nil {
					fail(err)
					return
				}
				if _, err := p.EndPart(uid, "a"); err != nil {
					fail(err)
					return
				}
				if _, err := p.Parse(uid); err != nil {
					fail(err)
					return
				}
				if i%3 == 0 {
					if _, err := p.AbortUpload(uid); err != nil {
						fail(err)
						return
					}
				} else if i%3 == 1 {
					if _, err := p.CloseUpload(uid); err != nil {
						fail(err)
						return
					}
				}
			}
		}(w)
	}
	wg.Wait()
	if firstErr != nil {
		t.Fatalf("concurrent workload: %v", firstErr)
	}
	var perAbort, perClose, perUntouched int
	for i := 0; i < perWorker; i++ {
		switch i % 3 {
		case 0:
			perAbort++
		case 1:
			perClose++
		default:
			perUntouched++
		}
	}
	aborted := perAbort * workers
	closed := perClose * workers
	untouched := perUntouched * workers
	kept := closed + untouched
	if got := p.Budget(); got.Uploads != kept {
		t.Fatalf("uploads = %d, want %d (aborted %d removed)", got.Uploads, kept, aborted)
	}
	if got := p.Budget().Parts; got != kept {
		t.Fatalf("parts = %d, want %d", got, kept)
	}
	if got := p.Budget().TempFiles; got != untouched {
		t.Fatalf("temp files = %d, want %d (closed release, aborted removed)", got, untouched)
	}
	// Every session takes four lifecycle mutations; only aborted/closed ones
	// take one additional terminal mutation. Parse is read-only.
	wantGen := uint64(workers*perWorker*4 + aborted + closed)
	if got := p.Generation(); got != wantGen {
		t.Fatalf("generation = %d, want %d", got, wantGen)
	}
	stats := p.Stats()
	if stats.Opened != int64(workers*perWorker) || stats.Begun != int64(workers*perWorker) ||
		stats.Written != int64(workers*perWorker) || stats.Ended != int64(workers*perWorker) ||
		stats.Parsed != int64(workers*perWorker) || stats.Aborted != int64(aborted) ||
		stats.Closed != int64(closed) || stats.Rejected != 0 {
		t.Fatalf("stats = %+v", stats)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("Validate after concurrency: %v", err)
	}
}

// TestZZScaleSnapshotRestore exercises the binary codec at 500k parts.
func TestZZScaleSnapshotRestore(t *testing.T) {
	if testing.Short() {
		t.Skip("scale snapshot check")
	}
	if os.Getenv("MPB_SCALE_VERIFY") != "1" {
		t.Skip("set MPB_SCALE_VERIFY=1 to run the scale snapshot check")
	}
	const uploadCount = 50000
	const partsPerUpload = 10
	cfg := impl.Config{
		MaxUploads:     uploadCount + 64,
		MaxParts:       uploadCount*partsPerUpload + 64,
		MaxPartBytes:   1 << 20,
		MaxHeaderBytes: 1 << 20,
		MaxDepth:       8,
		MaxTempFiles:   uploadCount*partsPerUpload + 64,
		MaxTempBytes:   1 << 40,
		MaxScan:        64,
	}
	p := impl.NewMultipartBudgetParser(cfg)
	for i := 0; i < uploadCount; i++ {
		uid := fmt.Sprintf("u-%05d", i)
		openUpload(t, p, uid)
		for j := 0; j < partsPerUpload; j++ {
			name := fmt.Sprintf("p-%d", j)
			beginPart(t, p, uid, name, 4)
			writePart(t, p, uid, name, "abcd")
			endPart(t, p, uid, name)
		}
	}
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot at scale: %v", err)
	}
	t.Logf("snapshot bytes = %.2f MiB", float64(len(data))/(1<<20))
	fresh := impl.NewMultipartBudgetParser(cfg)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore at scale: %v", err)
	}
	if got := fresh.Budget(); got.Parts != 500000 || got.Uploads != 50000 || got.TempFiles != 500000 {
		t.Fatalf("restored budget = %+v", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate restored at scale: %v", err)
	}
	result, err := fresh.Parse("u-49999")
	if err != nil {
		t.Fatalf("Parse restored tail session: %v", err)
	}
	if result.Parts != 10 || result.Scanned != 10 || result.Bytes != 40 || result.TempFiles != 10 {
		t.Fatalf("restored parse = %+v", result)
	}
}
