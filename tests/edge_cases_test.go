package task

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
	"unsafe"

	impl "gsb/batch69-go-infra-secondary-index-backfill"
)

// indexMapForTest reaches the unexported index map so a controlled divergence
// can be injected without weakening the production API.
func indexMapForTest(x *impl.IndexTailer) map[string]*impl.IndexRecord {
	field := reflect.ValueOf(x).Elem().FieldByName("index")
	ptr := unsafe.Pointer(field.UnsafeAddr())
	return *(*map[string]*impl.IndexRecord)(ptr)
}

func TestEdgeLagBudgetRejectsAppends(t *testing.T) {
	budget := testBudget()
	budget.MaxLag = 2
	x := impl.NewIndexTailer(budget)
	mustAppendPut(t, x, "a", "1")
	mustAppendPut(t, x, "b", "2")
	if _, err := x.AppendPut("c", "3"); !errors.Is(err, impl.ErrLagCap) {
		t.Fatalf("lag cap error = %v, want ErrLagCap", err)
	}
	mustCatchUp(t, x, 2)
	if _, err := x.AppendPut("c", "3"); err != nil {
		t.Fatalf("append after draining lag failed: %v", err)
	}
	if stats := x.Stats(); stats.Rejected == 0 {
		t.Fatalf("rejected counter = %d, want > 0", stats.Rejected)
	}
}

func TestEdgeEmptyCatchUpIsNoop(t *testing.T) {
	x := impl.NewIndexTailer(testBudget())
	report, err := x.CatchUp(8)
	if err != nil || report.Applied != 0 || report.Position != 0 {
		t.Fatalf("empty catch-up = %+v, %v", report, err)
	}
	mustAppendPut(t, x, "a", "1")
	mustCatchUp(t, x, 8)
	report, err = x.CatchUp(8)
	if err != nil || report.Applied != 0 || report.Position != 1 {
		t.Fatalf("drained catch-up = %+v, %v", report, err)
	}
}

func TestEdgeDeleteOfUnknownKey(t *testing.T) {
	x := impl.NewIndexTailer(testBudget())
	if _, err := x.AppendDelete("ghost"); err != nil {
		t.Fatal(err)
	}
	report, err := x.CatchUp(8)
	if err != nil {
		t.Fatal(err)
	}
	if report.Applied != 1 || report.Indexed != 0 || x.IndexCount() != 0 {
		t.Fatalf("report=%+v count=%d", report, x.IndexCount())
	}
}

func TestEdgeRewindToZero(t *testing.T) {
	x := impl.NewIndexTailer(testBudget())
	zero, err := x.Checkpoint()
	if err != nil {
		t.Fatal(err)
	}
	mustAppendPut(t, x, "a", "1")
	mustAppendDelete(t, x, "a")
	mustCatchUp(t, x, 8)
	report, err := x.Rewind(zero)
	if err != nil {
		t.Fatal(err)
	}
	if report.Rewound != 2 || report.Replayed != 0 || x.Position() != 0 {
		t.Fatalf("rewind report = %+v, pos=%d", report, x.Position())
	}
	if x.IndexCount() != 0 || x.Lag() != 2 {
		t.Fatalf("count=%d lag=%d after zero rewind", x.IndexCount(), x.Lag())
	}
	gen := x.Stats().Generation
	if gen != 2 {
		t.Fatalf("generation %d, want 2 after rewind", gen)
	}
	if _, err := x.Rewind(zero); !errors.Is(err, impl.ErrCheckpointStale) {
		t.Fatalf("old gen checkpoint error = %v", err)
	}
	// Re-applying after a zero rewind reproduces the exact prefix state.
	mustCatchUp(t, x, 8)
	if value, ok := x.ValueOf("a"); ok {
		t.Fatalf("deleted key hit after replay: %q", value)
	}
	if err := x.ValidateParity(); err != nil {
		t.Fatal(err)
	}
}

func TestEdgeWindowRejectionIsAtomic(t *testing.T) {
	budget := testBudget()
	budget.MaxWindow = 4
	x := impl.NewIndexTailer(budget)
	for i := 0; i < 6; i++ {
		mustAppendPut(t, x, fmt.Sprintf("k:%d", i), "v")
	}
	if _, err := x.CatchUp(5); !errors.Is(err, impl.ErrWindowCap) {
		t.Fatalf("window cap error = %v", err)
	}
	if x.Position() != 0 || x.IndexCount() != 0 || x.Lag() != 6 {
		t.Fatalf("state changed after rejected window")
	}
	report := mustCatchUp(t, x, 4)
	if report.Applied != 4 || report.Window != 4 || x.Position() != 4 {
		t.Fatalf("partial catch-up report = %+v", report)
	}
}

func TestEdgeExportRoundTripPreservesEverything(t *testing.T) {
	x := impl.NewIndexTailer(testBudget())
	mustAppendPut(t, x, "a", "1")
	mustAppendPut(t, x, "b", "2")
	mustAppendDelete(t, x, "a")
	mustCatchUp(t, x, 8)
	mustAppendPut(t, x, "c", "3")
	cp, _ := x.Checkpoint()
	data, err := x.ExportTailer()
	if err != nil {
		t.Fatal(err)
	}
	restored := impl.NewIndexTailer(impl.CatchUpBudget{})
	if err := restored.LoadTailer(data); err != nil {
		t.Fatal(err)
	}
	if restored.Budget() != testBudget() {
		t.Fatalf("budget lost across export")
	}
	if restored.Position() != 3 || restored.Lag() != 1 || restored.RecordCount() != 4 {
		t.Fatalf("position/lag/count = %d/%d/%d", restored.Position(), restored.Lag(), restored.RecordCount())
	}
	if value, ok := restored.ValueOf("b"); !ok || value != "2" {
		t.Fatalf("b = %q/%v", value, ok)
	}
	if _, ok := restored.ValueOf("a"); ok {
		t.Fatal("deleted key survived export")
	}
	rec, ok := restored.ChangeOf(4)
	if !ok || rec.State != impl.ChangeLogged {
		t.Fatalf("pending record state = %+v/%v", rec, ok)
	}
	if rec3, ok := restored.ChangeOf(3); !ok || rec3.State != impl.ChangeApplied {
		t.Fatalf("applied record state = %+v/%v", rec3, ok)
	}
	if restored.Stats().Generation != 1 {
		t.Fatal("generation lost across export")
	}
	// The restored checkpoint generation must still be valid.
	if _, err := restored.Rewind(cp); err != nil {
		t.Fatalf("rewind after load failed: %v", err)
	}
}

func TestEdgeRejectTamperedExports(t *testing.T) {
	x := impl.NewIndexTailer(testBudget())
	mustAppendPut(t, x, "a", "1")
	mustCatchUp(t, x, 8)
	data, _ := x.ExportTailer()

	cases := map[string][]byte{
		"nil":           nil,
		"garbage":       []byte("{not-a-tailer-export"),
		"wrong version": []byte(`{"version":"other","budget":{"MaxLag":1,"MaxWindow":1,"MaxIndexEntries":1,"MaxRecordBytes":1},"next_seq":2,"generation":1,"position":1,"records":[],"index":[]}`),
		"hole position": []byte(`{"version":"index-tailer/v1","budget":{"MaxLag":16,"MaxWindow":8,"MaxIndexEntries":16,"MaxRecordBytes":64},"next_seq":2,"generation":1,"position":2,"rewinds":0,"rejected":0,"records":[{"Seq":1,"Key":"a","Value":"1","Op":"put","State":"applied"}],"index":[{"Key":"a","Value":"1","Seq":1,"State":"current"}]}`),
		"dup index":     []byte(`{"version":"index-tailer/v1","budget":{"MaxLag":16,"MaxWindow":8,"MaxIndexEntries":16,"MaxRecordBytes":64},"next_seq":2,"generation":1,"position":1,"rewinds":0,"rejected":0,"records":[{"Seq":1,"Key":"a","Value":"1","Op":"put","State":"applied"}],"index":[{"Key":"a","Value":"1","Seq":1,"State":"current"},{"Key":"a","Value":"1","Seq":1,"State":"current"}]}`),
	}
	for name, payload := range cases {
		fresh := impl.NewIndexTailer(testBudget())
		if err := fresh.LoadTailer(payload); !errors.Is(err, impl.ErrBadExport) {
			t.Fatalf("case %s: error = %v, want ErrBadExport", name, err)
		}
	}
	if err := x.LoadTailer(data); err != nil {
		t.Fatalf("valid load failed: %v", err)
	}
	for name, payload := range cases {
		if err := x.LoadTailer(payload); !errors.Is(err, impl.ErrBadExport) {
			t.Fatalf("case %s on live tailer: error = %v", name, err)
		}
	}
	if x.Position() != 1 || x.RecordCount() != 1 {
		t.Fatalf("live state mutated by rejected loads: pos=%d records=%d", x.Position(), x.RecordCount())
	}
}

func mustAppendDelete(t *testing.T, x *impl.IndexTailer, key string) impl.ChangeRecord {
	t.Helper()
	record, err := x.AppendDelete(key)
	if err != nil {
		t.Fatalf("AppendDelete(%q) failed: %v", key, err)
	}
	return record
}

func TestEdgeRepairFixesControlledDivergence(t *testing.T) {
	x := impl.NewIndexTailer(testBudget())
	mustAppendPut(t, x, "k:repair", "good")
	mustCatchUp(t, x, 8)

	// Induce a controlled divergence through the internals, then prove the
	// repair path rebuilds the key from the applied log prefix.
	indexMapForTest(x)["k:repair"] = &impl.IndexRecord{
		Key:   "k:repair",
		Value: "stale",
		Seq:   1,
		State: impl.IndexCurrent,
	}

	if value, ok := x.ValueOf("k:repair"); !ok || value != "stale" {
		t.Fatalf("injected divergence not visible: %q/%v", value, ok)
	}
	if x.DivergentCount() != 1 {
		t.Fatalf("divergent count = %d, want 1", x.DivergentCount())
	}
	if err := x.ValidateParity(); !errors.Is(err, impl.ErrParityDiverged) {
		t.Fatalf("parity error = %v, want ErrParityDiverged", err)
	}
	repaired, err := x.RepairDivergence("k:repair")
	if err != nil || repaired.Value != "good" || !repaired.Repaired {
		t.Fatalf("repair = %+v, %v", repaired, err)
	}
	if err := x.ValidateParity(); err != nil {
		t.Fatalf("parity after repair: %v", err)
	}

	// A divergence that leaves a live entry for a logically deleted key gets
	// removed by repair.
	y := impl.NewIndexTailer(testBudget())
	mustAppendPut(t, y, "ghost", "a")
	mustAppendDelete(t, y, "ghost")
	mustCatchUp(t, y, 8)
	indexMapForTest(y)["ghost"] = &impl.IndexRecord{
		Key: "ghost", Value: "zombie", Seq: 1, State: impl.IndexCurrent,
	}
	if _, err := y.RepairDivergence("ghost"); !errors.Is(err, impl.ErrParityDiverged) {
		t.Fatalf("repair of zombie key error = %v, want ErrParityDiverged", err)
	}
	if _, ok := y.ValueOf("ghost"); ok {
		t.Fatal("zombie entry survived repair")
	}
}

func TestEdgeVerifyWindowRejectsNonPositive(t *testing.T) {
	x := impl.NewIndexTailer(testBudget())
	if _, err := x.VerifyWindow(0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("verify(0) error = %v", err)
	}
	stamp, err := x.VerifyWindow(8)
	if err != nil || !stamp.Clean || stamp.Records != 0 || stamp.Digest == "" {
		t.Fatalf("empty-prefix stamp = %+v, %v", stamp, err)
	}
}

func TestEdgeRecordCapExcludesDeleteValueBytes(t *testing.T) {
	budget := testBudget()
	budget.MaxRecordBytes = 4
	x := impl.NewIndexTailer(budget)
	if _, err := x.AppendDelete("abcd"); err != nil {
		t.Fatalf("delete within byte budget failed: %v", err)
	}
	if _, err := x.AppendPut("ab", "cd"); err != nil {
		t.Fatalf("put at exact byte budget failed: %v", err)
	}
}
