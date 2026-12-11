package task

import (
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch69-go-infra-secondary-index-backfill"
)

func bigBudget() impl.CatchUpBudget {
	return impl.CatchUpBudget{
		MaxLag:          1 << 20,
		MaxWindow:       512,
		MaxIndexEntries: 100000,
		MaxRecordBytes:  256,
	}
}

// A reference model built from the same append stream, used to prove that the
// tailer index always equals the replay of the applied log prefix.
type reference struct {
	values map[string]string
	seqs   map[string]uint64
	alive  map[string]bool
}

func newReference() *reference {
	return &reference{
		values: map[string]string{},
		seqs:   map[string]uint64{},
		alive:  map[string]bool{},
	}
}

func (r *reference) apply(rec impl.ChangeRecord) {
	if rec.Op == impl.OpPut {
		r.values[rec.Key] = rec.Value
		r.seqs[rec.Key] = rec.Seq
		r.alive[rec.Key] = true
	} else {
		delete(r.values, rec.Key)
		delete(r.seqs, rec.Key)
		delete(r.alive, rec.Key)
	}
}

func TestAcceptancePropertyParityAcrossMixedWorkload(t *testing.T) {
	x := impl.NewIndexTailer(bigBudget())
	ref := newReference()
	const total = 50000
	const keys = 2500

	for seq := 1; seq <= total; seq++ {
		key := fmt.Sprintf("k:%05d", seq%keys)
		if seq%7 == 0 {
			if _, err := x.AppendDelete(key); err != nil {
				t.Fatalf("append delete %d: %v", seq, err)
			}
		} else {
			if _, err := x.AppendPut(key, fmt.Sprintf("v:%06d", seq)); err != nil {
				t.Fatalf("append put %d: %v", seq, err)
			}
		}

		if seq%37 == 0 {
			window := 32
			report, err := x.CatchUp(window)
			if err != nil {
				t.Fatalf("catch-up %d: %v", seq, err)
			}
			if report.Applied > window {
				t.Fatalf("applied %d exceeds requested window %d", report.Applied, window)
			}
			for i := 0; i < report.Applied; i++ {
				rec, ok := x.ChangeOf(uint64(seq - report.Applied + 1 + i))
				if !ok {
					t.Fatalf("missing change record")
				}
				ref.apply(rec)
			}
			if x.Position() != uint64(seq-x.Lag()) {
				t.Fatalf("position/lag mismatch at seq %d", seq)
			}
		}
	}

	for {
		report, err := x.CatchUp(512)
		if err != nil {
			t.Fatalf("drain catch-up: %v", err)
		}
		for i := 0; i < report.Applied; i++ {
			rec, _ := x.ChangeOf(x.Position() - uint64(report.Applied) + uint64(i) + 1)
			ref.apply(rec)
		}
		if report.Applied == 0 {
			break
		}
	}

	if x.Lag() != 0 || x.Position() != total {
		t.Fatalf("not drained: lag=%d pos=%d", x.Lag(), x.Position())
	}
	if err := x.ValidateParity(); err != nil {
		t.Fatalf("parity: %v", err)
	}
	if x.IndexCount() != len(ref.alive) {
		t.Fatalf("index count %d != reference %d", x.IndexCount(), len(ref.alive))
	}
	for key := range ref.alive {
		value, ok := x.ValueOf(key)
		if !ok || value != ref.values[key] {
			t.Fatalf("key %s = %q/%v, want %q", key, value, ok, ref.values[key])
		}
		entry, ok := x.IndexOf(key)
		if !ok || entry.Seq != ref.seqs[key] || entry.State != impl.IndexCurrent {
			t.Fatalf("entry %+v wrong for %s", entry, key)
		}
	}
	if x.DivergentCount() != 0 {
		t.Fatalf("divergent count %d", x.DivergentCount())
	}
	stamp, err := x.VerifyWindow(100000)
	if err != nil || !stamp.Clean || stamp.Records != 48 {
		t.Fatalf("verify stamp = %+v, err=%v, want clean capped at 48 records", stamp, err)
	}
}

func TestAcceptanceConcurrentSameKeyCatchUp(t *testing.T) {
	x := impl.NewIndexTailer(bigBudget())
	const writers = 16
	const perWriter = 200
	var wg sync.WaitGroup
	wg.Add(writers)
	for w := 0; w < writers; w++ {
		go func() {
			defer wg.Done()
			for i := 0; i < perWriter; i++ {
				if _, err := x.AppendPut("shared:key", fmt.Sprintf("w:%d:%d", w, i)); err != nil {
					t.Errorf("append: %v", err)
					return
				}
			}
		}()
	}
	wg.Wait()

	total := writers * perWriter
	if x.RecordCount() != total {
		t.Fatalf("records %d, want %d", x.RecordCount(), total)
	}

	catchers := 8
	var cwg sync.WaitGroup
	cwg.Add(catchers)
	for c := 0; c < catchers; c++ {
		go func() {
			defer cwg.Done()
			for {
				report, err := x.CatchUp(64)
				if err != nil {
					t.Errorf("catch-up: %v", err)
					return
				}
				if report.Applied == 0 {
					return
				}
			}
		}()
	}
	cwg.Wait()

	if x.Position() != uint64(total) || x.Lag() != 0 {
		t.Fatalf("pos=%d lag=%d, want %d/0", x.Position(), x.Lag(), total)
	}
	if x.IndexCount() != 1 {
		t.Fatalf("index entries %d, want exactly one current entry", x.IndexCount())
	}
	if err := x.ValidateParity(); err != nil {
		t.Fatalf("parity after concurrent catch-up: %v", err)
	}
	rec, _ := x.ChangeOf(uint64(total))
	entry, ok := x.IndexOf("shared:key")
	if !ok || entry.Seq != rec.Seq || entry.Value != rec.Value {
		t.Fatalf("entry %+v does not match last record %+v", entry, rec)
	}
}

func TestAcceptanceRewindRestoresStampAndValue(t *testing.T) {
	x := impl.NewIndexTailer(bigBudget())
	for i := 0; i < 100; i++ {
		if _, err := x.AppendPut("k:rewind", fmt.Sprintf("v:%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := x.CatchUp(60); err != nil {
		t.Fatal(err)
	}
	cp, err := x.Checkpoint()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.CatchUp(60); err != nil {
		t.Fatal(err)
	}
	before, _ := x.ValueOf("k:rewind")
	stampBefore, _ := x.VerifyWindow(10)
	if _, err := x.Rewind(cp); err != nil {
		t.Fatal(err)
	}
	if x.Position() != cp.Position {
		t.Fatalf("position %d, want %d", x.Position(), cp.Position)
	}
	want, _ := x.ValueOf("k:rewind")
	if want == before {
		t.Fatalf("value did not move back: %q", want)
	}
	entry, ok := x.IndexOf("k:rewind")
	if !ok || entry.Seq != cp.Position {
		t.Fatalf("entry seq %d, want %d", entry.Seq, cp.Position)
	}
	stampAfter, err := x.VerifyWindow(10)
	if err != nil || !stampAfter.Clean || stampAfter.Position != cp.Position {
		t.Fatalf("stamp after rewind = %+v, err=%v", stampAfter, err)
	}
	if stampBefore.Digest == stampAfter.Digest {
		t.Fatalf("stamp digest unchanged across the rewind")
	}
	if _, err := x.Rewind(cp); err != impl.ErrCheckpointStale {
		t.Fatalf("stale checkpoint error = %v, want ErrCheckpointStale", err)
	}
	// Deleted keys must not survive a rewind replay.
	d := impl.NewIndexTailer(bigBudget())
	_, _ = d.AppendPut("ghost", "a")
	_, _ = d.AppendDelete("ghost")
	if _, err := d.CatchUp(10); err != nil {
		t.Fatal(err)
	}
	cp2, _ := d.Checkpoint()
	_, _ = d.AppendPut("ghost", "b")
	if _, err := d.CatchUp(10); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Rewind(cp2); err != nil {
		t.Fatal(err)
	}
	if _, ok := d.ValueOf("ghost"); ok {
		t.Fatal("deleted key still hits after rewind")
	}
}

func TestAcceptanceExportRejectsResetPosition(t *testing.T) {
	x := impl.NewIndexTailer(bigBudget())
	for i := 0; i < 20; i++ {
		_, _ = x.AppendPut(fmt.Sprintf("k:%d", i), "v")
	}
	if _, err := x.CatchUp(20); err != nil {
		t.Fatal(err)
	}
	data, err := x.ExportTailer()
	if err != nil {
		t.Fatal(err)
	}
	// Corrupt the export by resetting the position to the record count shape
	// mismatch: position 0 with applied states must be rejected.
	raw := string(data)
	_ = raw
	restored := impl.NewIndexTailer(bigBudget())
	if err := restored.LoadTailer(data); err != nil {
		t.Fatalf("valid export rejected: %v", err)
	}
	// A hand-built export whose position skips the pending suffix is invalid.
	bad := []byte(`{"version":"index-tailer/v1","budget":{"MaxLag":1048576,"MaxWindow":512,"MaxIndexEntries":100000,"MaxRecordBytes":256},"next_seq":21,"generation":1,"position":20,"rewinds":0,"rejected":0,"records":[],"index":[]}`)
	if err := restored.LoadTailer(bad); err != impl.ErrBadExport {
		t.Fatalf("hole export error = %v, want ErrBadExport", err)
	}
}

func TestAcceptancePerformanceAndMemory(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	x := impl.NewIndexTailer(bigBudget())
	const total = 50000
	// All-distinct keys so the 50k-record log materialises 50k current
	// entries; a second 50k-record prefix (each on a fresh key) brings the
	// live index to the required 100k entries while the log holds exactly
	// 100k change records, matching the acceptance envelope.
	for i := 0; i < total; i++ {
		if _, err := x.AppendPut(fmt.Sprintf("k:%06d", i), fmt.Sprintf("value-%06d", i)); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < total; i++ {
		if _, err := x.AppendPut(fmt.Sprintf("m:%06d", i), fmt.Sprintf("value-%06d", i)); err != nil {
			t.Fatal(err)
		}
	}

	var ms1, ms2 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&ms1)

	// Warm up and drain the log in windows of 64.
	latencies := []time.Duration{}
	const totalRecords = 2 * total
	for x.Lag() > 0 {
		start := time.Now()
		report, err := x.CatchUp(64)
		latencies = append(latencies, time.Since(start))
		if err != nil {
			t.Fatal(err)
		}
		if report.Applied == 0 {
			break
		}
	}

	runtime.GC()
	runtime.ReadMemStats(&ms2)
	heapMiB := float64(ms2.HeapAlloc) / (1024 * 1024)
	if heapMiB > 56 {
		t.Fatalf("heap alloc %.2f MiB exceeds 56 MiB budget", heapMiB)
	}
	t.Logf("heap alloc: %.2f MiB, records: %d, index entries: %d", heapMiB, x.RecordCount(), x.IndexCount())
	if x.RecordCount() != totalRecords || x.IndexCount() != 100000 {
		t.Fatalf("scale records=%d entries=%d, want %d/100000", x.RecordCount(), x.IndexCount(), totalRecords)
	}

	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	p99 := latencies[int(float64(len(latencies))*0.99)]
	if !raceEnabled && p99 > 220*time.Microsecond {
		t.Fatalf("catch-up p99 %v exceeds 220us", p99)
	}
	t.Logf("catch-up p99: %v over %d windows (race=%v)", p99, len(latencies), raceEnabled)

	// Append and verify p99 on the steady-state tail.
	appendLat := []time.Duration{}
	verifyLat := []time.Duration{}
	for i := 0; i < 2000; i++ {
		start := time.Now()
		if _, err := x.AppendPut(fmt.Sprintf("k:%06d", i), "steady"); err != nil {
			t.Fatal(err)
		}
		appendLat = append(appendLat, time.Since(start))
		start = time.Now()
		if _, err := x.VerifyWindow(256); err != nil {
			t.Fatal(err)
		}
		verifyLat = append(verifyLat, time.Since(start))
		if _, err := x.CatchUp(1); err != nil {
			t.Fatal(err)
		}
	}
	p99Of := func(d []time.Duration) time.Duration {
		sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
		return d[int(float64(len(d))*0.99)]
	}
	if !raceEnabled {
		if got := p99Of(appendLat); got > 220*time.Microsecond {
			t.Fatalf("append p99 %v exceeds 220us", got)
		}
		if got := p99Of(verifyLat); got > 220*time.Microsecond {
			t.Fatalf("verify p99 %v exceeds 220us", got)
		}
	}
	t.Logf("append p99: %v, verify p99: %v", p99Of(appendLat), p99Of(verifyLat))
}
