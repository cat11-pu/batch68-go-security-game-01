package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-game-talent-respec"
)

func TestForwardPointCapSnapshotAndReset(t *testing.T) {
	cfg := impl.Config{MaxAccounts: 8, MaxNodes: 8, PointCap: 6, MaxScan: 32}
	ledger := impl.NewTalentRespec(cfg)
	for _, spec := range []impl.NodeSpec{
		{Node: "root", MaxRank: 4, Cost: 1},
		{Node: "child", Require: "root", MaxRank: 2, Cost: 1},
		{Node: "other", MaxRank: 2, Cost: 1},
	} {
		if err := ledger.RegisterNode(spec); err != nil {
			t.Fatalf("RegisterNode(%+v): %v", spec, err)
		}
	}
	for _, account := range []string{"u-1", "u-2"} {
		if _, err := ledger.Enroll(account); err != nil {
			t.Fatalf("Enroll(%s): %v", account, err)
		}
	}
	for _, allocation := range [][2]string{
		{"u-1", "root"}, {"u-1", "root"}, {"u-1", "child"}, {"u-2", "root"},
	} {
		if _, err := ledger.Allocate(allocation[0], allocation[1]); err != nil {
			t.Fatalf("Allocate(%s, %s): %v", allocation[0], allocation[1], err)
		}
	}

	tight := cfg
	tight.PointCap = 2
	if err := ledger.Configure(tight); err != nil {
		t.Fatalf("forward Configure: %v", err)
	}
	pool, ok := ledger.Pool("u-1")
	if !ok || pool.Cap != 2 || pool.Spent != 3 || pool.Remaining != -1 {
		t.Fatalf("Pool(u-1) after shrink = %+v/%v, want spent 3 and remaining -1", pool, ok)
	}
	if view, ok := ledger.Node("root"); !ok || view.Rank != 3 || view.Holders != 2 {
		t.Fatalf("Node(root) after shrink = %+v/%v, want the allocation index unchanged", view, ok)
	}
	if _, err := ledger.Allocate("u-1", "other"); !errors.Is(err, impl.ErrNoPoints) {
		t.Fatalf("Allocate after shrink = %v, want ErrNoPoints", err)
	}

	payload, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := impl.NewTalentRespec(impl.Config{MaxAccounts: 1, MaxNodes: 1, PointCap: 1, MaxScan: 1})
	if err := fresh.Restore(payload); err != nil {
		t.Fatalf("Restore(self-produced payload after shrink): %v", err)
	}
	if got := fresh.Config(); got != tight {
		t.Fatalf("Config after restore = %+v, want %+v", got, tight)
	}
	restoredPool, ok := fresh.Pool("u-1")
	if !ok || restoredPool.Cap != 2 || restoredPool.Spent != 3 || restoredPool.Remaining != -1 {
		t.Fatalf("restored Pool(u-1) = %+v/%v, want spent 3 and remaining -1", restoredPool, ok)
	}
	if view, ok := fresh.Node("root"); !ok || view.Rank != 3 || view.Holders != 2 {
		t.Fatalf("restored Node(root) = %+v/%v, want aggregate index 3/2", view, ok)
	}
	if got := fresh.Summary(); got.Spent != 4 || got.Allocations != 3 || got.Cap != 2 {
		t.Fatalf("restored Summary = %+v, want four spent points over three entries and cap 2", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate after restore: %v", err)
	}

	report, err := fresh.Respec("u-1")
	if err != nil {
		t.Fatalf("Respec(u-1): %v", err)
	}
	if report.Refunded != 3 || report.Spent != 0 || report.Remaining != 2 || report.Nodes != 2 {
		t.Fatalf("Respec(u-1) = %+v, want all three points refunded and cap 2 remaining", report)
	}
	if view, ok := fresh.Node("root"); !ok || view.Rank != 1 || view.Holders != 1 {
		t.Fatalf("Node(root) after respec = %+v/%v, want one rank on u-2", view, ok)
	}
	if view, ok := fresh.Node("child"); !ok || view.Rank != 0 || view.Holders != 0 {
		t.Fatalf("Node(child) after respec = %+v/%v, want the aggregate index cleared", view, ok)
	}
	if _, err := fresh.Allocate("u-1", "root"); err != nil {
		t.Fatalf("Allocate after respec: %v", err)
	}
	if pool, ok := fresh.Pool("u-1"); !ok || pool.Spent != 1 || pool.Remaining != 1 {
		t.Fatalf("Pool(u-1) after fresh allocation = %+v/%v, want one point left", pool, ok)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate after respec: %v", err)
	}
}

func TestSnapshotRejectsInconsistentAggregate(t *testing.T) {
	ledger := impl.NewTalentRespec(impl.Config{MaxAccounts: 4, MaxNodes: 4, PointCap: 4, MaxScan: 8})
	if err := ledger.RegisterNode(impl.NodeSpec{Node: "n", MaxRank: 2, Cost: 1}); err != nil {
		t.Fatalf("RegisterNode: %v", err)
	}
	if _, err := ledger.Enroll("u"); err != nil {
		t.Fatalf("Enroll: %v", err)
	}
	if _, err := ledger.Allocate("u", "n"); err != nil {
		t.Fatalf("Allocate: %v", err)
	}
	payload, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	payload[len(payload)-1] ^= 0xff
	before := ledger.Generation()
	if err := ledger.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
		t.Fatalf("Restore(corrupt payload) = %v, want ErrSnapshot", err)
	}
	if got := ledger.Generation(); got != before {
		t.Fatalf("Generation after corrupt restore = %d, want %d", got, before)
	}
	if pool, ok := ledger.Pool("u"); !ok || pool.Spent != 1 || pool.Remaining != 3 {
		t.Fatalf("Pool after corrupt restore = %+v/%v, want unchanged", pool, ok)
	}
}
