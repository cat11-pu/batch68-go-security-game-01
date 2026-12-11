package task

import (
	"errors"
	"fmt"
	"runtime"
	"testing"

	impl "gsb/batch68-go-security-nosql-operator-gate"
)

func TestExtraRollbackAndRestoreKeepActiveVersion(t *testing.T) {
	gate := newGate(t)
	declare(t, gate, "users", spec(1, []string{"eq"}, 2, []string{"age"}))
	update(t, gate, "users", spec(2, []string{"eq", "gt"}, 2, []string{"age"}))
	if _, err := gate.RollbackPolicyVersion("users", 1); err != nil {
		t.Fatal(err)
	}
	if gate.OperatorAllowed("users", "gt") {
		t.Fatal("rolled-back operator is still active")
	}
	decision, err := gate.ValidateQuery("users", query("age", "gt"))
	if err != nil || decision.Allowed {
		t.Fatalf("gt decision = %+v/%v, want denied", decision, err)
	}
	data, err := gate.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	fresh := newGate(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatal(err)
	}
	if fresh.OperatorAllowed("users", "gt") {
		t.Fatal("restore rebuilt operators from the newest retained version")
	}
	if got := fresh.Operators("users"); len(got) != 1 || got[0] != "eq" {
		t.Fatalf("Operators(users) = %v, want active version only", got)
	}
}

func TestExtraSweepDoesNotRelaxDepth(t *testing.T) {
	cfg := testGateConfig()
	cfg.MaxScan = 1
	gate := impl.NewQueryOperatorGate(cfg)
	declare(t, gate, "users", spec(1, []string{"eq"}, 2, []string{"age"}))
	if _, err := gate.Sweep(); err != nil {
		t.Fatal(err)
	}
	if got := gate.PathCount(); got != 1 {
		t.Fatalf("PathCount after sweep = %d, want 1", got)
	}
	view, err := gate.CheckPath("users", "a.b.c")
	if err != nil || view.Allowed {
		t.Fatalf("CheckPath after sweep = %+v/%v, want deep path denied", view, err)
	}
}

func TestExtraHistoryEvictionReleasesOperatorSlot(t *testing.T) {
	cfg := testGateConfig()
	cfg.MaxOperators = 3
	cfg.MaxHistory = 2
	gate := impl.NewQueryOperatorGate(cfg)
	declare(t, gate, "users", spec(1, []string{"z"}, 1, nil))
	update(t, gate, "users", spec(2, []string{"a"}, 1, nil))
	update(t, gate, "users", spec(3, []string{"b"}, 1, nil))
	if got := gate.OperatorCount(); got != 2 {
		t.Fatalf("OperatorCount = %d, want evicted descriptor released", got)
	}
	if _, err := gate.DeclarePolicy("logs", spec(1, []string{"c"}, 1, nil)); err != nil {
		t.Fatalf("declare after eviction: %v", err)
	}
}

func TestExtraRollbackReleasesOperatorQuota(t *testing.T) {
	cfg := testGateConfig()
	cfg.MaxOperators = 2
	gate := impl.NewQueryOperatorGate(cfg)
	declare(t, gate, "users", spec(1, []string{"eq"}, 1, nil))
	update(t, gate, "users", spec(2, []string{"eq", "gt"}, 1, nil))
	if _, err := gate.RollbackPolicyVersion("users", 1); err != nil {
		t.Fatal(err)
	}
	data, err := gate.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	fresh := impl.NewQueryOperatorGate(cfg)
	if err := fresh.Restore(data); err != nil {
		t.Fatal(err)
	}
	if _, err := fresh.DeclarePolicy("logs", spec(1, []string{"in"}, 1, nil)); err != nil {
		t.Fatalf("declare after rollback restore: %v", err)
	}
}

func TestExtraShrinkKeepsPathIndexAndPolicyJudgement(t *testing.T) {
	gate := newGate(t)
	declare(t, gate, "users", spec(1, []string{"eq"}, 2, []string{"age"}))
	declare(t, gate, "logs", spec(1, []string{"in"}, 1, []string{"ip"}))
	cfg := testGateConfig()
	cfg.MaxPaths = 1
	if err := gate.Configure(cfg); err != nil {
		t.Fatal(err)
	}
	if got := gate.PathCount(); got != 4 {
		t.Fatalf("PathCount after shrink = %d, want existing paths kept", got)
	}
	if view, err := gate.CheckPath("users", "a.b"); err != nil || !view.Allowed {
		t.Fatalf("CheckPath after shrink = %+v/%v", view, err)
	}
}

func BenchmarkExtraLargeGate(b *testing.B) {
	const collections = 50000
	cfg := impl.Config{
		MaxCollections: collections,
		MaxOperators:   collections * 10,
		MaxHistory:     3,
		MaxDepth:       8,
		MaxProjection:  4,
		MaxConditions:  8,
		MaxPaths:       collections,
		MaxScan:        64,
	}
	gate := impl.NewQueryOperatorGate(cfg)
	for i := 0; i < collections; i++ {
		allowed := make([]string, 10)
		for j := range allowed {
			allowed[j] = fmt.Sprintf("op-%06d-%02d", i, j)
		}
		if _, err := gate.DeclarePolicy(fmt.Sprintf("c-%06d", i), impl.PolicySpec{
			Version:    1,
			Allowed:    allowed,
			MaxDepth:   8,
			Projection: []string{"age"},
		}); err != nil {
			b.Fatal(err)
		}
	}
	runtime.GC()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		index := i % collections
		name := fmt.Sprintf("c-%06d", index)
		if _, err := gate.ValidateQuery(name, query("age", fmt.Sprintf("op-%06d-07", index))); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	var after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&after)
	runtime.KeepAlive(gate)
	b.ReportMetric(float64(after.Alloc)/(1024*1024), "MiB")
	b.ReportMetric(float64(after.HeapObjects), "objects")
}

func TestExtraRestoreRejectedAtomic(t *testing.T) {
	gate := newGate(t)
	declare(t, gate, "users", spec(1, []string{"eq"}, 1, nil))
	if err := gate.Restore([]byte("bad")); !errors.Is(err, impl.ErrSnapshot) {
		t.Fatalf("Restore = %v", err)
	}
	if got := gate.Stats().Rejected; got != 1 {
		t.Fatalf("Rejected = %d, want 1", got)
	}
	if got := gate.Generation(); got != 1 {
		t.Fatalf("Generation = %d, want unchanged", got)
	}
}
