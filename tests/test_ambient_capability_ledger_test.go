package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-safety-sys-01"
)

func testLedgerConfig() impl.LedgerConfig {
	return impl.LedgerConfig{
		MaxAmbient:      3,
		MaxCapabilities: 8,
		SystemMax:       8,
		MaxThreads:      4,
	}
}

func rootCaps() impl.CapSet {
	return impl.CapSet{
		Permitted:   []string{"cap_a", "cap_b", "cap_c"},
		Inheritable: []string{"cap_a", "cap_b", "cap_c"},
		Bounding:    []string{"cap_a", "cap_b", "cap_c"},
	}
}

func createTestThread(t *testing.T, l *impl.AmbientCapabilityLedger, id string, caps impl.CapSet) {
	t.Helper()
	if err := l.CreateThread(id, "", caps, false); err != nil {
		t.Fatalf("CreateThread(%s) failed: %v", id, err)
	}
}

func sameCaps(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func TestCreateThreadRecordsState(t *testing.T) {
	l := impl.NewAmbientCapabilityLedger(testLedgerConfig())
	if _, ok := l.Thread("main"); ok {
		t.Fatal("fresh ledger reports a thread")
	}
	if err := l.CreateThread("", "", rootCaps(), false); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty id error = %v, want ErrInvalidArgument", err)
	}
	createTestThread(t, l, "main", rootCaps())
	state, ok := l.Thread("main")
	if !ok {
		t.Fatal("created thread is missing")
	}
	if !sameCaps(state.Permitted, []string{"cap_a", "cap_b", "cap_c"}) {
		t.Fatalf("permitted = %v, want the three registered capabilities", state.Permitted)
	}
	if !sameCaps(state.Inheritable, []string{"cap_a", "cap_b", "cap_c"}) {
		t.Fatalf("inheritable = %v, want the three registered capabilities", state.Inheritable)
	}
	if state.NoNewPrivs || state.Generation != 0 {
		t.Fatalf("state = %+v, want a clean first generation", state)
	}
}

func TestCreateThreadRejectsDuplicate(t *testing.T) {
	l := impl.NewAmbientCapabilityLedger(testLedgerConfig())
	createTestThread(t, l, "main", rootCaps())
	if err := l.CreateThread("main", "", impl.CapSet{}, false); !errors.Is(err, impl.ErrThreadExists) {
		t.Fatalf("duplicate thread error = %v, want ErrThreadExists", err)
	}
}

func TestCreateThreadInheritsParentSnapshot(t *testing.T) {
	l := impl.NewAmbientCapabilityLedger(testLedgerConfig())
	parent := rootCaps()
	parent.Ambient = []string{"cap_a"}
	if err := l.CreateThread("main", "", parent, true); err != nil {
		t.Fatalf("CreateThread(main) failed: %v", err)
	}
	if err := l.CreateThread("worker", "main", impl.CapSet{}, false); err != nil {
		t.Fatalf("CreateThread(worker) failed: %v", err)
	}
	worker, ok := l.Thread("worker")
	if !ok {
		t.Fatal("child thread is missing")
	}
	if !sameCaps(worker.Ambient, []string{"cap_a"}) || !worker.NoNewPrivs {
		t.Fatalf("child state = %+v, want the parent ambient set and no-new-privs", worker)
	}
	if err := l.SetInheritable("worker", []string{"cap_c"}, false); err != nil {
		t.Fatalf("SetInheritable(worker) failed: %v", err)
	}
	main, _ := l.Thread("main")
	if !sameCaps(main.Inheritable, []string{"cap_a", "cap_b", "cap_c"}) {
		t.Fatalf("parent inheritable = %v, want it unchanged by the child", main.Inheritable)
	}
}

func TestCreateThreadEnforcesSystemMax(t *testing.T) {
	cfg := testLedgerConfig()
	cfg.MaxCapabilities = 8
	cfg.SystemMax = 3
	l := impl.NewAmbientCapabilityLedger(cfg)
	over := impl.CapSet{
		Permitted:   []string{"cap_a", "cap_b", "cap_c", "cap_d"},
		Inheritable: []string{"cap_a", "cap_b", "cap_c", "cap_d"},
		Bounding:    []string{"cap_a", "cap_b", "cap_c", "cap_d"},
	}
	if err := l.CreateThread("main", "", over, false); !errors.Is(err, impl.ErrCapabilityBudget) {
		t.Fatalf("system max error = %v, want ErrCapabilityBudget", err)
	}
	if _, ok := l.Thread("main"); ok {
		t.Fatal("over-budget thread was registered")
	}
	within := impl.CapSet{Permitted: []string{"cap_a", "cap_b", "cap_c"}}
	if err := l.CreateThread("main", "", within, false); err != nil {
		t.Fatalf("thread within the system max failed: %v", err)
	}
}

func TestSetInheritableAddRemove(t *testing.T) {
	l := impl.NewAmbientCapabilityLedger(testLedgerConfig())
	createTestThread(t, l, "main", impl.CapSet{Permitted: []string{"cap_a", "cap_b", "cap_c"}})
	if err := l.SetInheritable("main", []string{"cap_a"}, true); err != nil {
		t.Fatalf("SetInheritable add failed: %v", err)
	}
	if err := l.SetInheritable("main", []string{"cap_b"}, true); err != nil {
		t.Fatalf("SetInheritable add failed: %v", err)
	}
	state, _ := l.Thread("main")
	if !sameCaps(state.Inheritable, []string{"cap_a", "cap_b"}) {
		t.Fatalf("inheritable = %v, want the two added capabilities", state.Inheritable)
	}
	if err := l.SetInheritable("main", []string{"cap_a"}, false); err != nil {
		t.Fatalf("SetInheritable remove failed: %v", err)
	}
	state, _ = l.Thread("main")
	if !sameCaps(state.Inheritable, []string{"cap_b"}) {
		t.Fatalf("inheritable after removal = %v, want only cap_b", state.Inheritable)
	}
}

func TestRaiseAmbientSucceeds(t *testing.T) {
	l := impl.NewAmbientCapabilityLedger(testLedgerConfig())
	createTestThread(t, l, "main", rootCaps())
	if err := l.RaiseAmbient("main", []string{"cap_a"}); err != nil {
		t.Fatalf("RaiseAmbient(cap_a) failed: %v", err)
	}
	if err := l.RaiseAmbient("main", []string{"cap_b"}); err != nil {
		t.Fatalf("RaiseAmbient(cap_b) failed: %v", err)
	}
	state, _ := l.Thread("main")
	if !sameCaps(state.Ambient, []string{"cap_a", "cap_b"}) {
		t.Fatalf("ambient = %v, want the two raised capabilities", state.Ambient)
	}
	if stats := l.Stats(); stats.Raises != 2 {
		t.Fatalf("raise counter = %d, want 2", stats.Raises)
	}
}

func TestRaiseAmbientRejectsUnknownCapability(t *testing.T) {
	l := impl.NewAmbientCapabilityLedger(testLedgerConfig())
	createTestThread(t, l, "main", impl.CapSet{Permitted: []string{"cap_a"}, Inheritable: []string{"cap_a"}})
	if err := l.RaiseAmbient("main", []string{"cap_z"}); !errors.Is(err, impl.ErrReject) {
		t.Fatalf("unknown capability error = %v, want ErrReject", err)
	}
	state, _ := l.Thread("main")
	if len(state.Ambient) != 0 {
		t.Fatalf("ambient = %v, want it empty after a rejected raise", state.Ambient)
	}
	if stats := l.Stats(); stats.RaiseDenied != 1 {
		t.Fatalf("raise denied counter = %d, want 1", stats.RaiseDenied)
	}
}

func TestRaiseAmbientEnforcesBudget(t *testing.T) {
	cfg := testLedgerConfig()
	cfg.MaxAmbient = 2
	l := impl.NewAmbientCapabilityLedger(cfg)
	createTestThread(t, l, "main", rootCaps())
	if err := l.RaiseAmbient("main", []string{"cap_a", "cap_b"}); err != nil {
		t.Fatalf("RaiseAmbient within budget failed: %v", err)
	}
	if err := l.RaiseAmbient("main", []string{"cap_c"}); !errors.Is(err, impl.ErrAmbientBudget) {
		t.Fatalf("ambient budget error = %v, want ErrAmbientBudget", err)
	}
	state, _ := l.Thread("main")
	if !sameCaps(state.Ambient, []string{"cap_a", "cap_b"}) {
		t.Fatalf("ambient = %v, want the first two capabilities", state.Ambient)
	}
}

func TestDropAmbient(t *testing.T) {
	l := impl.NewAmbientCapabilityLedger(testLedgerConfig())
	createTestThread(t, l, "main", rootCaps())
	if err := l.RaiseAmbient("main", []string{"cap_a", "cap_b"}); err != nil {
		t.Fatalf("RaiseAmbient failed: %v", err)
	}
	if err := l.DropAmbient("main", []string{"cap_a"}); err != nil {
		t.Fatalf("DropAmbient failed: %v", err)
	}
	state, _ := l.Thread("main")
	if !sameCaps(state.Ambient, []string{"cap_b"}) {
		t.Fatalf("ambient after drop = %v, want cap_b", state.Ambient)
	}
	if err := l.DropAmbient("main", []string{"cap_z"}); !errors.Is(err, impl.ErrReject) {
		t.Fatalf("dropping a non-ambient capability error = %v, want ErrReject", err)
	}
	if stats := l.Stats(); stats.Drops != 1 {
		t.Fatalf("drop counter = %d, want 1", stats.Drops)
	}
}

func TestNoNewPrivsBlocksRaise(t *testing.T) {
	l := impl.NewAmbientCapabilityLedger(testLedgerConfig())
	createTestThread(t, l, "main", rootCaps())
	if err := l.SetNoNewPrivs("main"); err != nil {
		t.Fatalf("SetNoNewPrivs failed: %v", err)
	}
	if err := l.RaiseAmbient("main", []string{"cap_a"}); !errors.Is(err, impl.ErrNoNewPrivs) {
		t.Fatalf("raise with no-new-privs error = %v, want ErrNoNewPrivs", err)
	}
	state, _ := l.Thread("main")
	if !state.NoNewPrivs || len(state.Ambient) != 0 {
		t.Fatalf("state = %+v, want no-new-privs set and ambient empty", state)
	}
}

func TestShrinkBoundingIrreversible(t *testing.T) {
	l := impl.NewAmbientCapabilityLedger(testLedgerConfig())
	createTestThread(t, l, "main", rootCaps())
	if err := l.ShrinkBounding("main", []string{"cap_a", "cap_b"}); err != nil {
		t.Fatalf("ShrinkBounding failed: %v", err)
	}
	state, _ := l.Thread("main")
	if !sameCaps(state.Bounding, []string{"cap_a", "cap_b"}) {
		t.Fatalf("bounding = %v, want cap_a and cap_b", state.Bounding)
	}
	if err := l.ShrinkBounding("main", []string{"cap_a", "cap_c"}); !errors.Is(err, impl.ErrBoundingViolation) {
		t.Fatalf("growing bounding error = %v, want ErrBoundingViolation", err)
	}
	state, _ = l.Thread("main")
	if !sameCaps(state.Bounding, []string{"cap_a", "cap_b"}) {
		t.Fatalf("bounding after rejected grow = %v, want cap_a and cap_b", state.Bounding)
	}
	if stats := l.Stats(); stats.Shrinks != 1 {
		t.Fatalf("shrink counter = %d, want 1", stats.Shrinks)
	}
}

func TestExecMergesAmbientIntoEffective(t *testing.T) {
	l := impl.NewAmbientCapabilityLedger(testLedgerConfig())
	createTestThread(t, l, "main", impl.CapSet{
		Permitted:   []string{"cap_a", "cap_b"},
		Inheritable: []string{"cap_a", "cap_b"},
		Bounding:    []string{"cap_a", "cap_b"},
	})
	if err := l.RaiseAmbient("main", []string{"cap_a"}); err != nil {
		t.Fatalf("RaiseAmbient failed: %v", err)
	}
	outcome, err := l.Exec("main", nil, false)
	if err != nil {
		t.Fatalf("Exec failed: %v", err)
	}
	if !sameCaps(outcome.Effective, []string{"cap_a", "cap_b"}) {
		t.Fatalf("effective = %v, want the permitted and ambient union", outcome.Effective)
	}
	if outcome.Generation != 1 {
		t.Fatalf("generation = %d, want 1", outcome.Generation)
	}
	if stats := l.Stats(); stats.Execs != 1 {
		t.Fatalf("exec counter = %d, want 1", stats.Execs)
	}
}

func TestExecPrivilegedUsesFileCapabilities(t *testing.T) {
	l := impl.NewAmbientCapabilityLedger(testLedgerConfig())
	createTestThread(t, l, "main", rootCaps())
	outcome, err := l.Exec("main", []string{"cap_net_raw"}, true)
	if err != nil {
		t.Fatalf("Exec failed: %v", err)
	}
	if !sameCaps(outcome.Effective, []string{"cap_net_raw"}) {
		t.Fatalf("effective = %v, want the file capability", outcome.Effective)
	}
	if outcome.Generation != 1 {
		t.Fatalf("generation = %d, want 1", outcome.Generation)
	}
}

func TestRollbackExecRestoresSnapshot(t *testing.T) {
	l := impl.NewAmbientCapabilityLedger(testLedgerConfig())
	createTestThread(t, l, "main", impl.CapSet{
		Permitted:   []string{"cap_a", "cap_b"},
		Inheritable: []string{"cap_a", "cap_b"},
		Bounding:    []string{"cap_a", "cap_b"},
	})
	if err := l.RaiseAmbient("main", []string{"cap_a"}); err != nil {
		t.Fatalf("RaiseAmbient failed: %v", err)
	}
	if err := l.SetNoNewPrivs("main"); err != nil {
		t.Fatalf("SetNoNewPrivs failed: %v", err)
	}
	if _, err := l.Exec("main", nil, false); err != nil {
		t.Fatalf("Exec failed: %v", err)
	}
	if err := l.DropAmbient("main", []string{"cap_a"}); err != nil {
		t.Fatalf("DropAmbient failed: %v", err)
	}
	if err := l.RollbackExec("main"); err != nil {
		t.Fatalf("RollbackExec failed: %v", err)
	}
	state, _ := l.Thread("main")
	if !sameCaps(state.Ambient, []string{"cap_a"}) {
		t.Fatalf("ambient after rollback = %v, want the pre-exec ambient", state.Ambient)
	}
	if !state.NoNewPrivs {
		t.Fatal("rollback cleared the no-new-privs flag")
	}
	if stats := l.Stats(); stats.Rollbacks != 1 {
		t.Fatalf("rollback counter = %d, want 1", stats.Rollbacks)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	l := impl.NewAmbientCapabilityLedger(testLedgerConfig())
	createTestThread(t, l, "main", rootCaps())
	if err := l.RaiseAmbient("main", []string{"cap_a"}); err != nil {
		t.Fatalf("RaiseAmbient failed: %v", err)
	}
	if _, err := l.Exec("main", nil, false); err != nil {
		t.Fatalf("Exec failed: %v", err)
	}
	snap, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewAmbientCapabilityLedger(testLedgerConfig())
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	original, _ := l.Thread("main")
	roundTrip, ok := restored.Thread("main")
	if !ok {
		t.Fatal("restored thread is missing")
	}
	if !sameCaps(roundTrip.Ambient, original.Ambient) || roundTrip.Generation != original.Generation {
		t.Fatalf("restored thread = %+v, want %+v", roundTrip, original)
	}
	if got := restored.Stats(); got != l.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", got, l.Stats())
	}
	if err := restored.Restore([]byte("{")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
}
