package task

import (
	"errors"
	"testing"

	impl "gsb/batch69-go-infra-secondary-index-backfill"
)

func testBudget() impl.CatchUpBudget {
	return impl.CatchUpBudget{
		MaxLag:          16,
		MaxWindow:       8,
		MaxIndexEntries: 16,
		MaxRecordBytes:  64,
	}
}

func mustAppendPut(t *testing.T, x *impl.IndexTailer, key, value string) impl.ChangeRecord {
	t.Helper()
	record, err := x.AppendPut(key, value)
	if err != nil {
		t.Fatalf("AppendPut(%q, %q) failed: %v", key, value, err)
	}
	return record
}

func mustCatchUp(t *testing.T, x *impl.IndexTailer, records int) impl.CatchUpReport {
	t.Helper()
	report, err := x.CatchUp(records)
	if err != nil {
		t.Fatalf("CatchUp(%d) failed: %v", records, err)
	}
	return report
}

func TestSetCatchUpBudgetReplacesBudget(t *testing.T) {
	x := impl.NewIndexTailer(testBudget())
	next := impl.CatchUpBudget{
		MaxLag:          32,
		MaxWindow:       16,
		MaxIndexEntries: 48,
		MaxRecordBytes:  128,
	}
	if err := x.SetCatchUpBudget(next); err != nil {
		t.Fatalf("SetCatchUpBudget failed: %v", err)
	}
	if got := x.Budget(); got != next {
		t.Fatalf("Budget() = %+v, want %+v", got, next)
	}
}

func TestSetCatchUpBudgetRejectsInvalidValues(t *testing.T) {
	x := impl.NewIndexTailer(testBudget())
	cases := []impl.CatchUpBudget{
		{MaxLag: 0, MaxWindow: 2, MaxIndexEntries: 4, MaxRecordBytes: 16},
		{MaxLag: 4, MaxWindow: 0, MaxIndexEntries: 4, MaxRecordBytes: 16},
		{MaxLag: 4, MaxWindow: 2, MaxIndexEntries: 0, MaxRecordBytes: 16},
		{MaxLag: 4, MaxWindow: 2, MaxIndexEntries: 4, MaxRecordBytes: 0},
	}
	for i, budget := range cases {
		if err := x.SetCatchUpBudget(budget); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: SetCatchUpBudget(%+v) error = %v, want ErrInvalidArgument", i, budget, err)
		}
	}
	if got := x.Budget(); got != testBudget() {
		t.Fatalf("Budget() = %+v after rejected budgets, want the original %+v", got, testBudget())
	}
}

func TestFreshTailerStartsAtZeroPosition(t *testing.T) {
	x := impl.NewIndexTailer(testBudget())
	if pos := x.Position(); pos != 0 {
		t.Fatalf("Position() = %d, want 0 for a fresh tailer", pos)
	}
	if count := x.RecordCount(); count != 0 {
		t.Fatalf("RecordCount() = %d, want 0", count)
	}
	if count := x.IndexCount(); count != 0 {
		t.Fatalf("IndexCount() = %d, want 0", count)
	}
	if lag := x.Lag(); lag != 0 {
		t.Fatalf("Lag() = %d, want 0", lag)
	}
	stats := x.Stats()
	if stats.Position != 0 || stats.Records != 0 || stats.IndexEntries != 0 || stats.Generation != 1 {
		t.Fatalf("Stats() = %+v, want empty counters at generation 1", stats)
	}
	if count := x.DivergentCount(); count != 0 {
		t.Fatalf("DivergentCount() = %d, want 0", count)
	}
}

func TestAppendPutLogsChangeRecord(t *testing.T) {
	x := impl.NewIndexTailer(testBudget())
	record := mustAppendPut(t, x, "user:1", "alice")
	if record.Seq != 1 || record.Key != "user:1" || record.Value != "alice" ||
		record.Op != impl.OpPut || record.State != impl.ChangeLogged {
		t.Fatalf("record = %+v, want the first logged put record", record)
	}
	if count := x.RecordCount(); count != 1 {
		t.Fatalf("RecordCount() = %d, want 1", count)
	}
	if lag := x.Lag(); lag != 1 {
		t.Fatalf("Lag() = %d, want 1 before the catch-up", lag)
	}
	stored, ok := x.ChangeOf(1)
	if !ok || stored.Key != "user:1" || stored.Value != "alice" {
		t.Fatalf("ChangeOf(1) = %+v/%v, want the appended record", stored, ok)
	}
	if stats := x.Stats(); stats.Pending != 1 || stats.Applied != 0 {
		t.Fatalf("stats = %+v, want one pending record", stats)
	}
}

func TestCatchUpAppliesPutToIndex(t *testing.T) {
	x := impl.NewIndexTailer(testBudget())
	mustAppendPut(t, x, "user:1", "alice")
	mustAppendPut(t, x, "user:2", "bob")
	report := mustCatchUp(t, x, 10)
	if report.Applied != 2 || report.Position != 2 || report.Indexed != 2 || report.Window != 2 {
		t.Fatalf("CatchUpReport = %+v, want two applied records at position 2", report)
	}
	if pos := x.Position(); pos != 2 {
		t.Fatalf("Position() = %d, want 2", pos)
	}
	if lag := x.Lag(); lag != 0 {
		t.Fatalf("Lag() = %d, want 0 after the catch-up", lag)
	}
	if count := x.IndexCount(); count != 2 {
		t.Fatalf("IndexCount() = %d, want 2", count)
	}
	entry, ok := x.IndexOf("user:1")
	if !ok || entry.Value != "alice" || entry.State != impl.IndexCurrent || entry.Seq != 1 {
		t.Fatalf("IndexOf(user:1) = %+v/%v, want the current alice entry", entry, ok)
	}
	if value, ok := x.ValueOf("user:2"); !ok || value != "bob" {
		t.Fatalf("ValueOf(user:2) = %q/%v, want bob", value, ok)
	}
	if stats := x.Stats(); stats.Applied != 2 || stats.Pending != 0 || stats.Position != 2 {
		t.Fatalf("stats = %+v, want two applied records at position 2", stats)
	}
}

func TestCatchUpAppliesDeleteToIndex(t *testing.T) {
	x := impl.NewIndexTailer(testBudget())
	mustAppendPut(t, x, "user:3", "carol")
	mustCatchUp(t, x, 10)
	record, err := x.AppendDelete("user:3")
	if err != nil {
		t.Fatalf("AppendDelete failed: %v", err)
	}
	if record.Op != impl.OpDelete || record.Seq != 2 {
		t.Fatalf("delete record = %+v, want the second record with a delete operation", record)
	}
	report := mustCatchUp(t, x, 10)
	if report.Applied != 1 || report.Position != 2 {
		t.Fatalf("CatchUpReport = %+v, want the delete applied at position 2", report)
	}
	if _, ok := x.IndexOf("user:3"); ok {
		t.Fatal("IndexOf(user:3) is still current after the delete")
	}
	if _, ok := x.ValueOf("user:3"); ok {
		t.Fatal("ValueOf(user:3) is still present after the delete")
	}
	if count := x.IndexCount(); count != 0 {
		t.Fatalf("IndexCount() = %d, want 0 after the delete", count)
	}
}

func TestCatchUpRespectsLogOrder(t *testing.T) {
	x := impl.NewIndexTailer(testBudget())
	mustAppendPut(t, x, "user:4", "first")
	mustAppendPut(t, x, "user:4", "second")
	first := mustCatchUp(t, x, 1)
	if first.Applied != 1 || first.Position != 1 {
		t.Fatalf("first catch-up = %+v, want only the first record", first)
	}
	if value, ok := x.ValueOf("user:4"); !ok || value != "first" {
		t.Fatalf("ValueOf after the first window = %q/%v, want first", value, ok)
	}
	second := mustCatchUp(t, x, 1)
	if second.Applied != 1 || second.Position != 2 {
		t.Fatalf("second catch-up = %+v, want the second record", second)
	}
	if value, ok := x.ValueOf("user:4"); !ok || value != "second" {
		t.Fatalf("ValueOf after the second window = %q/%v, want second", value, ok)
	}
	if count := x.IndexCount(); count != 1 {
		t.Fatalf("IndexCount() = %d, want one current entry", count)
	}
}

func TestCheckpointAndRewindReplay(t *testing.T) {
	x := impl.NewIndexTailer(testBudget())
	mustAppendPut(t, x, "user:5", "one")
	mustAppendPut(t, x, "user:6", "two")
	mustAppendPut(t, x, "user:7", "three")
	mustCatchUp(t, x, 10)
	checkpoint, err := x.Checkpoint()
	if err != nil {
		t.Fatalf("Checkpoint failed: %v", err)
	}
	if checkpoint.Position != 3 || checkpoint.RecordSeq != 3 || checkpoint.Generation != 1 {
		t.Fatalf("checkpoint = %+v, want position 3 at generation 1", checkpoint)
	}
	mustAppendPut(t, x, "user:5", "changed")
	mustCatchUp(t, x, 10)
	if value, ok := x.ValueOf("user:5"); !ok || value != "changed" {
		t.Fatalf("ValueOf before the rewind = %q/%v, want changed", value, ok)
	}
	report, err := x.Rewind(checkpoint)
	if err != nil {
		t.Fatalf("Rewind failed: %v", err)
	}
	if report.Rewound != 1 || report.Replayed != 3 || report.Position != 3 {
		t.Fatalf("RewindReport = %+v, want one record rewound and three replayed", report)
	}
	if pos := x.Position(); pos != 3 {
		t.Fatalf("Position() = %d, want 3 after the rewind", pos)
	}
	if value, ok := x.ValueOf("user:5"); !ok || value != "one" {
		t.Fatalf("ValueOf after the rewind = %q/%v, want one", value, ok)
	}
	if stats := x.Stats(); stats.Rewinds != 1 {
		t.Fatalf("stats = %+v, want one rewind", stats)
	}
}

func TestVerifyWindowReportsCleanStamp(t *testing.T) {
	x := impl.NewIndexTailer(testBudget())
	mustAppendPut(t, x, "user:8", "a")
	mustAppendPut(t, x, "user:9", "b")
	mustAppendPut(t, x, "user:8", "c")
	mustCatchUp(t, x, 10)
	stamp, err := x.VerifyWindow(10)
	if err != nil {
		t.Fatalf("VerifyWindow failed: %v", err)
	}
	if !stamp.Clean || stamp.Records != 3 || stamp.Position != 3 || stamp.Digest == "" {
		t.Fatalf("VerifyStamp = %+v, want a clean stamp over three records at position 3", stamp)
	}
	if count := x.DivergentCount(); count != 0 {
		t.Fatalf("DivergentCount() = %d, want 0", count)
	}
	if err := x.ValidateParity(); err != nil {
		t.Fatalf("ValidateParity = %v, want nil", err)
	}
}
