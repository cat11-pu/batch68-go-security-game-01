package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-infra-secondary-index-backfill"
)

func TestExportTailerRoundTrips(t *testing.T) {
	x := impl.NewIndexTailer(testBudget())
	mustAppendPut(t, x, "user:10", "alice")
	mustAppendPut(t, x, "user:11", "bob")
	mustCatchUp(t, x, 10)
	data, err := x.ExportTailer()
	if err != nil {
		t.Fatalf("ExportTailer failed: %v", err)
	}
	restored := impl.NewIndexTailer(testBudget())
	if err := restored.LoadTailer(data); err != nil {
		t.Fatalf("LoadTailer failed: %v", err)
	}
	if pos := restored.Position(); pos != 2 {
		t.Fatalf("restored Position() = %d, want 2", pos)
	}
	if count := restored.RecordCount(); count != 2 {
		t.Fatalf("restored RecordCount() = %d, want 2", count)
	}
	if value, ok := restored.ValueOf("user:10"); !ok || value != "alice" {
		t.Fatalf("restored ValueOf(user:10) = %q/%v, want alice", value, ok)
	}
	if entry, ok := restored.IndexOf("user:11"); !ok || entry.State != impl.IndexCurrent || entry.Seq != 2 {
		t.Fatalf("restored IndexOf(user:11) = %+v/%v, want the current entry at sequence 2", entry, ok)
	}
	if stats := restored.Stats(); stats.Position != 2 || stats.Applied != 2 || stats.Generation != 1 {
		t.Fatalf("restored stats = %+v, want position 2 with two applied records at generation 1", stats)
	}
	next := mustAppendPut(t, restored, "user:12", "carol")
	if next.Seq != 3 {
		t.Fatalf("append after load = %+v, want sequence 3", next)
	}
}

func TestLoadTailerRejectsMalformedExport(t *testing.T) {
	x := impl.NewIndexTailer(testBudget())
	mustAppendPut(t, x, "user:13", "dave")
	mustCatchUp(t, x, 10)
	if err := x.LoadTailer(nil); !errors.Is(err, impl.ErrBadExport) {
		t.Fatalf("nil export error = %v, want ErrBadExport", err)
	}
	if err := x.LoadTailer([]byte("{not-a-tailer-export")); !errors.Is(err, impl.ErrBadExport) {
		t.Fatalf("bad export error = %v, want ErrBadExport", err)
	}
	if pos := x.Position(); pos != 1 {
		t.Fatalf("Position() = %d after rejected loads, want the untouched position 1", pos)
	}
	if value, ok := x.ValueOf("user:13"); !ok || value != "dave" {
		t.Fatalf("ValueOf after rejected loads = %q/%v, want the untouched value", value, ok)
	}
}

func TestAppendRejectsEmptyKeyAndOversizeRecord(t *testing.T) {
	budget := testBudget()
	budget.MaxRecordBytes = 8
	x := impl.NewIndexTailer(budget)
	if _, err := x.AppendPut("", "value"); !errors.Is(err, impl.ErrKeyEmpty) {
		t.Fatalf("empty put key error = %v, want ErrKeyEmpty", err)
	}
	if _, err := x.AppendDelete(""); !errors.Is(err, impl.ErrKeyEmpty) {
		t.Fatalf("empty delete key error = %v, want ErrKeyEmpty", err)
	}
	if _, err := x.AppendPut("user:14", "0123456789"); !errors.Is(err, impl.ErrRecordCap) {
		t.Fatalf("oversize record error = %v, want ErrRecordCap", err)
	}
	if count := x.RecordCount(); count != 0 {
		t.Fatalf("RecordCount() = %d, want 0 after the rejected appends", count)
	}
	if lag := x.Lag(); lag != 0 {
		t.Fatalf("Lag() = %d, want 0 after the rejected appends", lag)
	}
}

func TestCatchUpRejectsWindowOverBudget(t *testing.T) {
	budget := testBudget()
	budget.MaxWindow = 2
	x := impl.NewIndexTailer(budget)
	mustAppendPut(t, x, "user:15", "a")
	mustAppendPut(t, x, "user:16", "b")
	mustAppendPut(t, x, "user:17", "c")
	if _, err := x.CatchUp(3); !errors.Is(err, impl.ErrWindowCap) {
		t.Fatalf("catch-up over the window budget error = %v, want ErrWindowCap", err)
	}
	if _, err := x.CatchUp(0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero catch-up window error = %v, want ErrInvalidArgument", err)
	}
	if pos := x.Position(); pos != 0 {
		t.Fatalf("Position() = %d, want 0 after the rejected windows", pos)
	}
	if count := x.IndexCount(); count != 0 {
		t.Fatalf("IndexCount() = %d, want 0 after the rejected windows", count)
	}
}

func TestCatchUpRejectsIndexCapacity(t *testing.T) {
	budget := testBudget()
	budget.MaxIndexEntries = 1
	x := impl.NewIndexTailer(budget)
	mustAppendPut(t, x, "user:18", "a")
	mustAppendPut(t, x, "user:19", "b")
	if _, err := x.CatchUp(10); !errors.Is(err, impl.ErrIndexCap) {
		t.Fatalf("catch-up over index capacity error = %v, want ErrIndexCap", err)
	}
	if pos := x.Position(); pos != 0 {
		t.Fatalf("Position() = %d, want 0 when the whole window is rejected", pos)
	}
	if count := x.IndexCount(); count != 0 {
		t.Fatalf("IndexCount() = %d, want no half-applied window", count)
	}
	if lag := x.Lag(); lag != 2 {
		t.Fatalf("Lag() = %d, want both records still pending", lag)
	}
}

func TestRewindRejectsStaleCheckpoint(t *testing.T) {
	x := impl.NewIndexTailer(testBudget())
	mustAppendPut(t, x, "user:20", "one")
	mustCatchUp(t, x, 10)
	first, err := x.Checkpoint()
	if err != nil {
		t.Fatalf("Checkpoint failed: %v", err)
	}
	mustAppendPut(t, x, "user:20", "two")
	mustCatchUp(t, x, 10)
	second, err := x.Checkpoint()
	if err != nil {
		t.Fatalf("Checkpoint failed: %v", err)
	}
	if _, err := x.Rewind(second); err != nil {
		t.Fatalf("Rewind to the newest checkpoint failed: %v", err)
	}
	if _, err := x.Rewind(first); !errors.Is(err, impl.ErrCheckpointStale) {
		t.Fatalf("rewind to a stale checkpoint error = %v, want ErrCheckpointStale", err)
	}
	if pos := x.Position(); pos != 2 {
		t.Fatalf("Position() = %d after the rejected rewind, want 2", pos)
	}
	if value, ok := x.ValueOf("user:20"); !ok || value != "two" {
		t.Fatalf("ValueOf = %q/%v after the rejected rewind, want two", value, ok)
	}
}

func TestRepairRejectsHealthyKey(t *testing.T) {
	x := impl.NewIndexTailer(testBudget())
	mustAppendPut(t, x, "user:21", "healthy")
	mustCatchUp(t, x, 10)
	if _, err := x.RepairDivergence("user:21"); !errors.Is(err, impl.ErrNotDiverged) {
		t.Fatalf("repair of a healthy key error = %v, want ErrNotDiverged", err)
	}
	if count := x.DivergentCount(); count != 0 {
		t.Fatalf("DivergentCount() = %d, want 0", count)
	}
	if err := x.ValidateParity(); err != nil {
		t.Fatalf("ValidateParity = %v, want nil", err)
	}
}

func TestConcurrentDistinctKeyAppends(t *testing.T) {
	x := impl.NewIndexTailer(testBudget())
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = x.AppendPut(fmt.Sprintf("user:%02d", i), fmt.Sprintf("value-%02d", i))
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent append %d failed: %v", i, err)
		}
	}
	if count := x.RecordCount(); count != workers {
		t.Fatalf("RecordCount() = %d, want %d", count, workers)
	}
	if lag := x.Lag(); lag != workers {
		t.Fatalf("Lag() = %d, want %d before the catch-up", lag, workers)
	}
	report := mustCatchUp(t, x, workers)
	if report.Applied != workers || report.Position != workers {
		t.Fatalf("CatchUpReport = %+v, want all %d records applied", report, workers)
	}
	if count := x.IndexCount(); count != workers {
		t.Fatalf("IndexCount() = %d, want %d", count, workers)
	}
	for i := 0; i < workers; i++ {
		value, ok := x.ValueOf(fmt.Sprintf("user:%02d", i))
		if !ok || value != fmt.Sprintf("value-%02d", i) {
			t.Fatalf("ValueOf(user:%02d) = %q/%v, want the concurrent value", i, value, ok)
		}
	}
}
