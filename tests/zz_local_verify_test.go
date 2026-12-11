package task

import (
	"bytes"
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch69-go-infra-response-buffer-commit"
)

func zzLocalWideLimits() impl.BufferLimits {
	return impl.BufferLimits{
		MaxEnvelopes:           50000 + 64,
		MaxBufferedBytes:       128 << 20,
		MaxEnvelopeBytes:       1 << 20,
		MaxSegmentsPerEnvelope: 8,
		MaxSegmentBytes:        4096,
	}
}

func TestLocalDuplicatePublishOnlyOneWinsAndCursorStays(t *testing.T) {
	g := impl.NewResponseEnvelopeGate(zzLocalWideLimits())
	id := "dup-publish"
	if _, err := g.ReserveEnvelope(id, 1, 10); err != nil {
		t.Fatal(err)
	}
	if _, err := g.AppendSegment(id, 1, bytes.Repeat([]byte("z"), 10)); err != nil {
		t.Fatal(err)
	}
	if _, err := g.SealManifest(id); err != nil {
		t.Fatal(err)
	}

	const workers = 16
	start := make(chan struct{})
	var wg sync.WaitGroup
	results := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, results[i] = g.PublishEnvelope(id)
		}(i)
	}
	close(start)
	wg.Wait()

	successes, alreadyPublished := 0, 0
	for _, err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, impl.ErrEnvelopePublished):
			alreadyPublished++
		default:
			t.Fatalf("unexpected duplicate publish error: %v", err)
		}
	}
	if successes != 1 || alreadyPublished != workers-1 {
		t.Fatalf("publish outcomes success=%d already=%d, want 1 and %d", successes, alreadyPublished, workers-1)
	}

	view, ok := g.EnvelopeOf(id)
	if !ok || view.State != impl.EnvelopePublished || view.Acked != 0 {
		t.Fatalf("envelope after duplicate publish = %+v/%v", view, ok)
	}
	cursor, ok := g.CursorOf(id)
	if !ok || cursor.Acked != 0 || cursor.Next != 1 || cursor.RemainingBytes != 10 {
		t.Fatalf("cursor reset after duplicate publish: %+v/%v", cursor, ok)
	}
	first, err := g.PullSegment(id)
	if err != nil || first.Seq != 1 {
		t.Fatalf("pull after duplicate publish = %+v/%v", first, err)
	}
	if _, err := g.AckSegment(id, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := g.PullSegment(id); !errors.Is(err, impl.ErrDrainComplete) {
		t.Fatalf("pull after ack = %v, want ErrDrainComplete", err)
	}
	if _, err := g.AckSegment(id, 1); !errors.Is(err, impl.ErrEnvelopeDrained) {
		t.Fatalf("repeat ack after drain = %v, want ErrEnvelopeDrained", err)
	}
}

func TestLocalDisconnectMismatchAndExportClosure(t *testing.T) {
	g := impl.NewResponseEnvelopeGate(testBufferLimits())

	qid := "disconnect-before-seal"
	if _, err := g.ReserveEnvelope(qid, 1, 30); err != nil {
		t.Fatal(err)
	}
	if _, err := g.AppendSegment(qid, 1, bytes.Repeat([]byte("q"), 30)); err != nil {
		t.Fatal(err)
	}
	detached, err := g.DetachPeer(qid)
	if err != nil || detached.State != impl.EnvelopeQuarantined || !detached.PeerGone {
		t.Fatalf("detach = %+v/%v", detached, err)
	}
	if g.BufferedBytes() != 0 {
		t.Fatalf("buffered after quarantine = %d, want 0", g.BufferedBytes())
	}
	if _, err := g.SealManifest(qid); !errors.Is(err, impl.ErrEnvelopeQuarantined) {
		t.Fatalf("seal disconnected = %v, want ErrEnvelopeQuarantined", err)
	}
	if _, err := g.PublishEnvelope(qid); !errors.Is(err, impl.ErrEnvelopeQuarantined) {
		t.Fatalf("publish disconnected = %v, want ErrEnvelopeQuarantined", err)
	}
	if _, err := g.ReleaseEnvelope(qid); err != nil {
		t.Fatal(err)
	}
	if g.ActiveEnvelopes() != 0 {
		t.Fatalf("active after release = %d", g.ActiveEnvelopes())
	}

	mid := "declared-three-received-two"
	if _, err := g.ReserveEnvelope(mid, 3, 300); err != nil {
		t.Fatal(err)
	}
	if _, err := g.AppendSegment(mid, 1, bytes.Repeat([]byte("a"), 100)); err != nil {
		t.Fatal(err)
	}
	if _, err := g.AppendSegment(mid, 2, bytes.Repeat([]byte("b"), 100)); err != nil {
		t.Fatal(err)
	}
	if _, err := g.SealManifest(mid); !errors.Is(err, impl.ErrManifestMismatch) {
		t.Fatalf("seal short manifest = %v, want ErrManifestMismatch", err)
	}
	if _, err := g.PublishEnvelope(mid); !errors.Is(err, impl.ErrNotSealed) {
		t.Fatalf("publish after failed seal = %v, want ErrNotSealed", err)
	}
	if _, err := g.AppendSegment(mid, 3, bytes.Repeat([]byte("c"), 100)); err != nil {
		t.Fatal(err)
	}
	if _, err := g.SealManifest(mid); err != nil {
		t.Fatal(err)
	}
	if _, err := g.PublishEnvelope(mid); err != nil {
		t.Fatal(err)
	}
	if err := g.ValidateEnvelope(mid); err != nil {
		t.Fatalf("ValidateEnvelope after closure: %v", err)
	}

	loadID := "export-cursor"
	if _, err := g.ReserveEnvelope(loadID, 2, 120); err != nil {
		t.Fatal(err)
	}
	if _, err := g.AppendSegment(loadID, 1, bytes.Repeat([]byte("1"), 80)); err != nil {
		t.Fatal(err)
	}
	if _, err := g.AppendSegment(loadID, 2, bytes.Repeat([]byte("2"), 40)); err != nil {
		t.Fatal(err)
	}
	if _, err := g.SealManifest(loadID); err != nil {
		t.Fatal(err)
	}
	if _, err := g.PublishEnvelope(loadID); err != nil {
		t.Fatal(err)
	}
	if _, err := g.AckSegment(loadID, 1); err != nil {
		t.Fatal(err)
	}
	data, err := g.ExportBuffer()
	if err != nil {
		t.Fatal(err)
	}
	restored := impl.NewResponseEnvelopeGate(testBufferLimits())
	if err := restored.LoadBuffer(data); err != nil {
		t.Fatal(err)
	}
	next, err := restored.PullSegment(loadID)
	if err != nil || next.Seq != 2 || next.Bytes != 40 {
		t.Fatalf("restored next = %+v/%v", next, err)
	}
	if _, err := restored.AckSegment(loadID, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := restored.PullSegment(loadID); !errors.Is(err, impl.ErrDrainComplete) {
		t.Fatalf("restored redelivery = %v, want ErrDrainComplete", err)
	}
	if err := restored.ValidateEnvelope(loadID); err != nil {
		t.Fatalf("restored validation: %v", err)
	}
}

func TestLocalNarrowInputs(t *testing.T) {
	g := impl.NewResponseEnvelopeGate(testBufferLimits())
	if _, err := g.ReserveEnvelope("", 1, 10); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty id error = %v", err)
	}
	if _, err := g.ReserveEnvelope("negative", -1, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative segments error = %v", err)
	}
	id := "empty-payload"
	if _, err := g.ReserveEnvelope(id, 1, 0); err != nil {
		t.Fatal(err)
	}
	segment, err := g.AppendSegment(id, 1, nil)
	if err != nil || segment.Bytes != 0 || segment.Checksum == 0 {
		t.Fatalf("empty segment = %+v/%v", segment, err)
	}
	manifest, err := g.SealManifest(id)
	if err != nil || manifest.Bytes != 0 || manifest.Checksum == 0 {
		t.Fatalf("empty manifest = %+v/%v", manifest, err)
	}
	if _, err := g.PublishEnvelope(id); err != nil {
		t.Fatal(err)
	}
	pulled, err := g.PullSegment(id)
	if err != nil || pulled.Seq != 1 || pulled.Bytes != 0 {
		t.Fatalf("empty pull = %+v/%v", pulled, err)
	}
	if _, err := g.AckSegment(id, 1); err != nil {
		t.Fatal(err)
	}
}

func TestLocalWidePublishBudgetAndMemory(t *testing.T) {
	const envelopeCount = 50000
	const segmentsPerEnvelope = 4
	const segmentSize = 16
	g := impl.NewResponseEnvelopeGate(zzLocalWideLimits())

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)

	for i := 0; i < envelopeCount; i++ {
		id := fmt.Sprintf("env-%06d", i)
		if _, err := g.ReserveEnvelope(id, segmentsPerEnvelope, int64(segmentsPerEnvelope*segmentSize)); err != nil {
			t.Fatalf("reserve %s: %v", id, err)
		}
		for seq := 1; seq <= segmentsPerEnvelope; seq++ {
			if _, err := g.AppendSegment(id, seq, bytes.Repeat([]byte("a"), segmentSize)); err != nil {
				t.Fatalf("append %s/%d: %v", id, seq, err)
			}
		}
		if _, err := g.SealManifest(id); err != nil {
			t.Fatalf("seal %s: %v", id, err)
		}
	}
	runtime.ReadMemStats(&after)
	heapDelta := int64(after.HeapAlloc) - int64(before.HeapAlloc)
	t.Logf("wide setup heap delta=%.2f MiB HeapAlloc=%.2f MiB Sys=%.2f MiB",
		float64(heapDelta)/(1<<20), float64(after.HeapAlloc)/(1<<20), float64(after.Sys)/(1<<20))
	if heapDelta > 96<<20 {
		t.Fatalf("heap delta = %d bytes, want <= 96 MiB", heapDelta)
	}

	latencies := make([]time.Duration, 0, envelopeCount)
	for i := 0; i < envelopeCount; i++ {
		id := fmt.Sprintf("env-%06d", i)
		start := time.Now()
		if _, err := g.PublishEnvelope(id); err != nil {
			t.Fatalf("publish %s: %v", id, err)
		}
		latencies = append(latencies, time.Since(start))
	}
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	p99Index := len(latencies)*99/100 - 1
	p99 := latencies[p99Index]
	t.Logf("publish samples=%d p50=%s p99=%s p99.9=%s max=%s",
		len(latencies), latencies[len(latencies)/2], p99, latencies[len(latencies)*999/1000], latencies[len(latencies)-1])
	if p99 > 240*time.Microsecond {
		t.Fatalf("publish p99 = %s, want <= 240us", p99)
	}

	lastID := fmt.Sprintf("env-%06d", envelopeCount-1)
	for seq := 1; seq <= segmentsPerEnvelope; seq++ {
		pulled, err := g.PullSegment(lastID)
		if err != nil || pulled.Seq != seq {
			t.Fatalf("pull %d = %+v/%v", seq, pulled, err)
		}
		if _, err := g.AckSegment(lastID, seq); err != nil {
			t.Fatalf("ack %d: %v", seq, err)
		}
	}
	if stats := g.Stats(); stats.Published != envelopeCount || stats.Drained != 1 || stats.Segments != envelopeCount*segmentsPerEnvelope {
		t.Fatalf("wide stats = %+v", stats)
	}
}

func TestLocalReleasedTombstoneAndExport(t *testing.T) {
	g := impl.NewResponseEnvelopeGate(testBufferLimits())
	id := "released-tombstone"
	reserveTestEnvelope(t, g, id, 1, 12)
	appendTestSegment(t, g, id, 1, 12)
	sealTestEnvelope(t, g, id)
	publishTestEnvelope(t, g, id)
	if _, err := g.AckSegment(id, 1); err != nil {
		t.Fatal(err)
	}

	released, err := g.ReleaseEnvelope(id)
	if err != nil {
		t.Fatal(err)
	}
	if released.State != impl.EnvelopeReleased {
		t.Fatalf("release view state = %q, want %q", released.State, impl.EnvelopeReleased)
	}

	releasedErrors := []error{
		func() error { _, err := g.ReleaseEnvelope(id); return err }(),
		func() error { _, err := g.AppendSegment(id, 1, []byte("x")); return err }(),
		func() error { _, err := g.SealManifest(id); return err }(),
		func() error { _, err := g.PublishEnvelope(id); return err }(),
		func() error { _, err := g.PullSegment(id); return err }(),
		func() error { _, err := g.AckSegment(id, 1); return err }(),
		func() error { _, err := g.DetachPeer(id); return err }(),
		func() error { _, err := g.QuarantineEnvelope(id); return err }(),
		g.ValidateEnvelope(id),
		func() error { _, err := g.ReserveEnvelope(id, 1, 12); return err }(),
	}
	for index, err := range releasedErrors {
		if !errors.Is(err, impl.ErrEnvelopeReleased) {
			t.Fatalf("post-release operation %d error = %v, want ErrEnvelopeReleased", index, err)
		}
	}

	if _, ok := g.EnvelopeOf(id); ok {
		t.Fatal("EnvelopeOf exposes a released envelope")
	}
	if _, ok := g.SegmentOf(id, 1); ok {
		t.Fatal("SegmentOf exposes a released segment")
	}
	if _, ok := g.ManifestOf(id); ok {
		t.Fatal("ManifestOf exposes a released manifest")
	}
	if _, ok := g.CursorOf(id); ok {
		t.Fatal("CursorOf exposes a released cursor")
	}
	if segments := g.SegmentsOf(id); segments != nil {
		t.Fatalf("SegmentsOf after release = %+v, want nil", segments)
	}
	if g.ActiveEnvelopes() != 0 || len(g.EnvelopeIDs()) != 0 || g.BufferedBytes() != 0 {
		t.Fatalf("released ledger active=%d ids=%v buffered=%d", g.ActiveEnvelopes(), g.EnvelopeIDs(), g.BufferedBytes())
	}
	if stats := g.Stats(); stats.Envelopes != 1 || stats.Released != 1 {
		t.Fatalf("stats after release = %+v, want one reservation and one release", stats)
	}

	data, err := g.ExportBuffer()
	if err != nil {
		t.Fatal(err)
	}
	restored := impl.NewResponseEnvelopeGate(testBufferLimits())
	if err := restored.LoadBuffer(data); err != nil {
		t.Fatalf("LoadBuffer with tombstones failed: %v", err)
	}
	if _, err := restored.ReleaseEnvelope(id); !errors.Is(err, impl.ErrEnvelopeReleased) {
		t.Fatalf("second release after restore error = %v, want ErrEnvelopeReleased", err)
	}
	if _, err := restored.ReserveEnvelope(id, 1, 12); !errors.Is(err, impl.ErrEnvelopeReleased) {
		t.Fatalf("reserve released id after restore error = %v, want ErrEnvelopeReleased", err)
	}
	if _, ok := restored.EnvelopeOf(id); ok {
		t.Fatal("restored EnvelopeOf exposes a released envelope")
	}
	if stats := restored.Stats(); stats.Envelopes != 1 || stats.Released != 1 {
		t.Fatalf("restored stats = %+v, want tombstone counters preserved", stats)
	}
}
