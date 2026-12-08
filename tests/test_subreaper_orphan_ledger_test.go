package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch68-go-safety-sys-03"
)

func newOrphanLedger() *impl.SubreaperOrphanLedger {
	return impl.NewSubreaperOrphanLedger(impl.OrphanConfig{
		MaxProcesses:   64,
		MaxAdoptions:   32,
		MaxSearchDepth: 8,
		MaxSubtree:     32,
	})
}

func mustNamespace(t *testing.T, l *impl.SubreaperOrphanLedger, name string) impl.ProcessEntry {
	t.Helper()
	init, err := l.CreateNamespace(name)
	if err != nil {
		t.Fatalf("CreateNamespace(%q) failed: %v", name, err)
	}
	return init
}

func mustSpawn(t *testing.T, l *impl.SubreaperOrphanLedger, ns string, pid, ppid int) impl.ProcessEntry {
	t.Helper()
	proc, err := l.Spawn(ns, pid, ppid)
	if err != nil {
		t.Fatalf("Spawn(%q, %d, %d) failed: %v", ns, pid, ppid, err)
	}
	return proc
}

func mustDeclare(t *testing.T, l *impl.SubreaperOrphanLedger, ns string, pid int) impl.ProcessEntry {
	t.Helper()
	proc, err := l.DeclareSubreaper(ns, pid)
	if err != nil {
		t.Fatalf("DeclareSubreaper(%q, %d) failed: %v", ns, pid, err)
	}
	return proc
}

func TestCreateNamespaceAndSpawnRules(t *testing.T) {
	l := newOrphanLedger()
	if _, err := l.CreateNamespace(""); !errors.Is(err, impl.ErrInvalidNamespace) {
		t.Fatalf("empty namespace error = %v, want ErrInvalidNamespace", err)
	}
	init := mustNamespace(t, l, "ns-a")
	if init.PID != 1 || init.PPID != 0 || init.Generation != 1 || init.Depth != 0 || init.Subreaper || init.Exited {
		t.Fatalf("init = %+v, want the generation 1 namespace init", init)
	}
	if _, err := l.CreateNamespace("ns-a"); !errors.Is(err, impl.ErrNamespaceExists) {
		t.Fatalf("duplicate namespace error = %v, want ErrNamespaceExists", err)
	}
	if _, err := l.Spawn("ns-a", 1, 1); !errors.Is(err, impl.ErrInvalidProcess) {
		t.Fatalf("spawn of pid 1 error = %v, want ErrInvalidProcess", err)
	}
	if _, err := l.Spawn("ns-a", 2, 99); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("missing parent error = %v, want ErrProcessNotFound", err)
	}
	if _, err := l.Spawn("missing", 2, 1); !errors.Is(err, impl.ErrNamespaceNotFound) {
		t.Fatalf("missing namespace error = %v, want ErrNamespaceNotFound", err)
	}
	proc := mustSpawn(t, l, "ns-a", 2, 1)
	if proc.PPID != 1 || proc.Generation != 1 || proc.Depth != 1 || proc.OriginalParent != 1 || proc.SignalTarget != 1 {
		t.Fatalf("spawned process = %+v, want a fresh child of init", proc)
	}
	if _, err := l.Spawn("ns-a", 2, 1); !errors.Is(err, impl.ErrProcessExists) {
		t.Fatalf("duplicate pid error = %v, want ErrProcessExists", err)
	}
	if _, ok := l.Process("ns-a", 2); !ok {
		t.Fatal("Process did not find the spawned child")
	}
}

func TestSpawnDepthAndProcessBudget(t *testing.T) {
	l := impl.NewSubreaperOrphanLedger(impl.OrphanConfig{MaxProcesses: 8, MaxAdoptions: 8, MaxSearchDepth: 3, MaxSubtree: 8})
	mustNamespace(t, l, "ns")
	mustSpawn(t, l, "ns", 2, 1)
	mustSpawn(t, l, "ns", 3, 2)
	mustSpawn(t, l, "ns", 4, 3)
	if _, err := l.Spawn("ns", 5, 4); !errors.Is(err, impl.ErrDepthLimit) {
		t.Fatalf("depth error = %v, want ErrDepthLimit", err)
	}
	tight := impl.NewSubreaperOrphanLedger(impl.OrphanConfig{MaxProcesses: 3, MaxAdoptions: 8, MaxSearchDepth: 8, MaxSubtree: 8})
	mustNamespace(t, tight, "ns")
	mustSpawn(t, tight, "ns", 2, 1)
	mustSpawn(t, tight, "ns", 3, 1)
	if _, err := tight.Spawn("ns", 4, 1); !errors.Is(err, impl.ErrProcessBudget) {
		t.Fatalf("process budget error = %v, want ErrProcessBudget", err)
	}
}

func TestDeclareSubreaperRules(t *testing.T) {
	l := newOrphanLedger()
	mustNamespace(t, l, "ns")
	mustSpawn(t, l, "ns", 2, 1)
	proc := mustDeclare(t, l, "ns", 2)
	if !proc.Subreaper || proc.Exited || proc.PID != 2 {
		t.Fatalf("declared = %+v, want a live subreaper", proc)
	}
	again := mustDeclare(t, l, "ns", 2)
	if !again.Subreaper || again.Generation != proc.Generation {
		t.Fatalf("repeated declaration = %+v, want an idempotent result", again)
	}
	if _, err := l.DeclareSubreaper("ns", 1); !errors.Is(err, impl.ErrImmortalInit) {
		t.Fatalf("init declaration error = %v, want ErrImmortalInit", err)
	}
	if _, err := l.DeclareSubreaper("ns", 99); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("missing process error = %v, want ErrProcessNotFound", err)
	}
	if stats := l.Stats(); stats.Subreapers != 1 || stats.Namespaces != 1 {
		t.Fatalf("stats = %+v, want one subreaper in one namespace", stats)
	}
}

func TestExitLeafReportAndState(t *testing.T) {
	l := newOrphanLedger()
	mustNamespace(t, l, "ns")
	mustSpawn(t, l, "ns", 2, 1)
	report, err := l.Exit("ns", 2)
	if err != nil {
		t.Fatalf("Exit(2) failed: %v", err)
	}
	if report.ExitedPID != 2 || len(report.Children) != 0 || report.Adopter != 0 || len(report.Reparented) != 0 {
		t.Fatalf("report = %+v, want an exit without children", report)
	}
	exited, _ := l.Process("ns", 2)
	if !exited.Exited || exited.Reaped {
		t.Fatalf("process = %+v, want exited and not reaped", exited)
	}
	if records := l.Adoptions("ns"); len(records) != 0 {
		t.Fatalf("records = %+v, want none", records)
	}
	if stats := l.Stats(); stats.Adoptions != 0 || stats.Orphans != 0 {
		t.Fatalf("stats = %+v, want no adoption", stats)
	}
}

func TestExitFallsBackToNamespaceInit(t *testing.T) {
	l := newOrphanLedger()
	mustNamespace(t, l, "ns")
	mustSpawn(t, l, "ns", 2, 1)
	mustSpawn(t, l, "ns", 3, 2)
	report, err := l.Exit("ns", 2)
	if err != nil {
		t.Fatalf("Exit(2) failed: %v", err)
	}
	if report.Adopter != 1 || !reflect.DeepEqual(report.Reparented, []int{3}) {
		t.Fatalf("report = %+v, want fallback adoption by init", report)
	}
	orphan, _ := l.Process("ns", 3)
	if orphan.PPID != 1 || orphan.OriginalParent != 2 || !orphan.Orphan || orphan.AdoptionGeneration != 2 {
		t.Fatalf("orphan = %+v, want a fallback adoption by init", orphan)
	}
	records := l.Adoptions("ns")
	if len(records) != 1 || !records[0].Fallback || records[0].Adopter != 1 {
		t.Fatalf("records = %+v, want one fallback record", records)
	}
}

func TestChildrenAndProcessOrdering(t *testing.T) {
	l := newOrphanLedger()
	mustNamespace(t, l, "ns")
	mustSpawn(t, l, "ns", 4, 1)
	mustSpawn(t, l, "ns", 2, 1)
	mustSpawn(t, l, "ns", 3, 1)
	children := l.Children("ns", 1)
	if len(children) != 3 || children[0].PID != 2 || children[1].PID != 3 || children[2].PID != 4 {
		t.Fatalf("children = %+v, want [2 3 4]", children)
	}
	processes := l.Processes("ns")
	if len(processes) != 4 || processes[0].PID != 1 || processes[3].PID != 4 {
		t.Fatalf("processes = %+v, want 1..4 in order", processes)
	}
	if stats := l.Stats(); stats.Namespaces != 1 || stats.Processes != 4 || stats.Orphans != 0 {
		t.Fatalf("stats = %+v, want four processes without orphans", stats)
	}
}

func TestMultipleExitsRecordSequence(t *testing.T) {
	l := newOrphanLedger()
	mustNamespace(t, l, "ns")
	mustSpawn(t, l, "ns", 2, 1)
	mustSpawn(t, l, "ns", 3, 2)
	mustSpawn(t, l, "ns", 4, 1)
	mustSpawn(t, l, "ns", 5, 4)
	if _, err := l.Exit("ns", 2); err != nil {
		t.Fatalf("Exit(2) failed: %v", err)
	}
	if _, err := l.Exit("ns", 4); err != nil {
		t.Fatalf("Exit(4) failed: %v", err)
	}
	records := l.Adoptions("ns")
	if len(records) != 2 || records[0].Sequence != 1 || records[1].Sequence != 2 {
		t.Fatalf("records = %+v, want two sequenced records", records)
	}
	if records[0].Orphan != 3 || records[1].Orphan != 5 {
		t.Fatalf("records = %+v, want orphans 3 and 5", records)
	}
	stats := l.Stats()
	if stats.Adoptions != 2 || stats.Reparented != 2 || stats.Orphans != 2 {
		t.Fatalf("stats = %+v, want two fallback adoptions", stats)
	}
}

func TestExitImmortalInitAndRepeatedExit(t *testing.T) {
	l := newOrphanLedger()
	mustNamespace(t, l, "ns")
	if _, err := l.Exit("ns", 1); !errors.Is(err, impl.ErrImmortalInit) {
		t.Fatalf("init exit error = %v, want ErrImmortalInit", err)
	}
	mustSpawn(t, l, "ns", 2, 1)
	if _, err := l.Exit("ns", 2); err != nil {
		t.Fatalf("Exit(2) failed: %v", err)
	}
	if _, err := l.Exit("ns", 2); !errors.Is(err, impl.ErrAlreadyExited) {
		t.Fatalf("repeated exit error = %v, want ErrAlreadyExited", err)
	}
	if _, err := l.Exit("ns", 99); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("missing process exit error = %v, want ErrProcessNotFound", err)
	}
}

func TestExitSubtreeBudgetFailsClosed(t *testing.T) {
	l := impl.NewSubreaperOrphanLedger(impl.OrphanConfig{MaxProcesses: 16, MaxAdoptions: 16, MaxSearchDepth: 8, MaxSubtree: 2})
	mustNamespace(t, l, "ns")
	mustSpawn(t, l, "ns", 2, 1)
	mustSpawn(t, l, "ns", 3, 2)
	mustSpawn(t, l, "ns", 4, 2)
	mustSpawn(t, l, "ns", 5, 3)
	if _, err := l.Exit("ns", 2); !errors.Is(err, impl.ErrSubtreeLimit) {
		t.Fatalf("subtree budget error = %v, want ErrSubtreeLimit", err)
	}
	proc, _ := l.Process("ns", 2)
	if proc.Exited {
		t.Fatalf("process = %+v, want the failed exit to change nothing", proc)
	}
	for _, child := range []struct {
		pid  int
		ppid int
	}{{3, 2}, {4, 2}, {5, 3}} {
		got, _ := l.Process("ns", child.pid)
		if got.PPID != child.ppid || got.Orphan {
			t.Fatalf("process %d = %+v, want ppid %d untouched", child.pid, got, child.ppid)
		}
	}
}

func TestExitDepthLimitFailsClosed(t *testing.T) {
	l := impl.NewSubreaperOrphanLedger(impl.OrphanConfig{MaxProcesses: 16, MaxAdoptions: 16, MaxSearchDepth: 2, MaxSubtree: 16})
	mustNamespace(t, l, "ns")
	mustSpawn(t, l, "ns", 2, 1)
	mustSpawn(t, l, "ns", 3, 2)
	mustSpawn(t, l, "ns", 4, 3)
	mustSpawn(t, l, "ns", 5, 4)
	mustSpawn(t, l, "ns", 6, 4)
	if _, err := l.Exit("ns", 4); !errors.Is(err, impl.ErrDepthLimit) {
		t.Fatalf("depth limit error = %v, want ErrDepthLimit", err)
	}
	if proc, _ := l.Process("ns", 4); proc.Exited {
		t.Fatalf("process = %+v, want the failed exit to change nothing", proc)
	}
	if child, _ := l.Process("ns", 6); child.PPID != 4 || child.Orphan {
		t.Fatalf("child = %+v, want it below the still live parent", child)
	}
}

func TestAdoptChecksGenerationAndSubreaper(t *testing.T) {
	l := newOrphanLedger()
	mustNamespace(t, l, "ns")
	mustSpawn(t, l, "ns", 2, 1)
	mustDeclare(t, l, "ns", 2)
	mustSpawn(t, l, "ns", 3, 1)
	if _, err := l.Adopt("ns", 3, 2, 99); !errors.Is(err, impl.ErrGenerationMismatch) {
		t.Fatalf("generation mismatch error = %v, want ErrGenerationMismatch", err)
	}
	if proc, _ := l.Process("ns", 3); proc.PPID != 1 || proc.Generation != 1 {
		t.Fatalf("process = %+v, want the mismatch to change nothing", proc)
	}
	record, err := l.Adopt("ns", 3, 2, 1)
	if err != nil {
		t.Fatalf("Adopt failed: %v", err)
	}
	if record.Orphan != 3 || record.Adopter != 2 || record.OriginalParent != 1 || record.AdoptionGeneration != 2 {
		t.Fatalf("record = %+v, want adoption of 3 by 2 at generation 2", record)
	}
	adopted, _ := l.Process("ns", 3)
	if adopted.PPID != 2 || !adopted.Orphan || adopted.AdoptedBy != 2 || adopted.SignalTarget != 2 {
		t.Fatalf("adopted = %+v, want ppid 2 and signal target 2", adopted)
	}
	again, err := l.Adopt("ns", 3, 2, 2)
	if err != nil {
		t.Fatalf("repeated Adopt failed: %v", err)
	}
	if again.Sequence != record.Sequence {
		t.Fatalf("repeated record = %+v, want the original sequence %d", again, record.Sequence)
	}
	if stats := l.Stats(); stats.Adoptions != 1 {
		t.Fatalf("stats = %+v, want a single adoption", stats)
	}
	if _, err := l.Adopt("ns", 3, 1, 2); !errors.Is(err, impl.ErrNotSubreaper) {
		t.Fatalf("non subreaper adopter error = %v, want ErrNotSubreaper", err)
	}
}

func TestReapUsesGeneration(t *testing.T) {
	l := newOrphanLedger()
	mustNamespace(t, l, "ns")
	mustSpawn(t, l, "ns", 2, 1)
	mustSpawn(t, l, "ns", 3, 1)
	if err := l.Reap("ns", 3, 1); !errors.Is(err, impl.ErrNotExited) {
		t.Fatalf("reap of live process error = %v, want ErrNotExited", err)
	}
	if _, err := l.Exit("ns", 2); err != nil {
		t.Fatalf("Exit failed: %v", err)
	}
	if err := l.Reap("ns", 2, 1); err != nil {
		t.Fatalf("first Reap failed: %v", err)
	}
	if err := l.Reap("ns", 2, 1); err != nil {
		t.Fatalf("repeated Reap with the same generation failed: %v", err)
	}
	if err := l.Reap("ns", 2, 99); !errors.Is(err, impl.ErrGenerationMismatch) {
		t.Fatalf("stale reap error = %v, want ErrGenerationMismatch", err)
	}
	if err := l.Reap("ns", 99, 1); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("missing reap error = %v, want ErrProcessNotFound", err)
	}
	if proc, _ := l.Process("ns", 2); !proc.Reaped || !proc.Exited {
		t.Fatalf("process = %+v, want exited and reaped", proc)
	}
	if stats := l.Stats(); stats.Reaped != 1 {
		t.Fatalf("stats = %+v, want one reaped process", stats)
	}
}

func TestMoveNamespaceRules(t *testing.T) {
	l := newOrphanLedger()
	mustNamespace(t, l, "ns-a")
	mustNamespace(t, l, "ns-b")
	mustSpawn(t, l, "ns-a", 2, 1)
	if _, err := l.MoveNamespace("ns-a", 1, "ns-b", 1); !errors.Is(err, impl.ErrImmortalInit) {
		t.Fatalf("init move error = %v, want ErrImmortalInit", err)
	}
	if _, err := l.MoveNamespace("ns-a", 2, "ns-b", 99); !errors.Is(err, impl.ErrGenerationMismatch) {
		t.Fatalf("stale move error = %v, want ErrGenerationMismatch", err)
	}
	moved, err := l.MoveNamespace("ns-a", 2, "ns-b", 1)
	if err != nil {
		t.Fatalf("MoveNamespace failed: %v", err)
	}
	if moved.Namespace != "ns-b" || moved.PPID != 1 || moved.Generation != 2 || moved.SignalTarget != 1 {
		t.Fatalf("moved = %+v, want a generation 2 child of the target init", moved)
	}
	if _, ok := l.Process("ns-a", 2); ok {
		t.Fatal("process still visible in the source namespace")
	}
	if _, ok := l.Process("ns-b", 2); !ok {
		t.Fatal("process missing from the target namespace")
	}
	mustSpawn(t, l, "ns-b", 3, 2)
	if _, err := l.MoveNamespace("ns-b", 2, "ns-a", 2); !errors.Is(err, impl.ErrHasChildren) {
		t.Fatalf("parent move error = %v, want ErrHasChildren", err)
	}
	mustSpawn(t, l, "ns-a", 3, 1)
	if _, err := l.MoveNamespace("ns-b", 3, "ns-a", 1); !errors.Is(err, impl.ErrProcessExists) {
		t.Fatalf("pid collision error = %v, want ErrProcessExists", err)
	}
}

func TestConcurrentSpawnSingleWinner(t *testing.T) {
	l := newOrphanLedger()
	mustNamespace(t, l, "ns")
	const workers = 10
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := l.Spawn("ns", 2, 1)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	success := 0
	for err := range errs {
		if err == nil {
			success++
		} else if !errors.Is(err, impl.ErrProcessExists) {
			t.Fatalf("concurrent spawn error = %v, want ErrProcessExists", err)
		}
	}
	if success != 1 {
		t.Fatalf("successful spawns = %d, want exactly 1", success)
	}
	if procs := l.Processes("ns"); len(procs) != 2 {
		t.Fatalf("processes = %+v, want init and one child", procs)
	}
}

func TestSnapshotRestorePreservesLedger(t *testing.T) {
	l := newOrphanLedger()
	mustNamespace(t, l, "ns")
	mustSpawn(t, l, "ns", 2, 1)
	mustDeclare(t, l, "ns", 2)
	mustSpawn(t, l, "ns", 3, 2)
	mustSpawn(t, l, "ns", 4, 3)
	if _, err := l.Exit("ns", 3); err != nil {
		t.Fatalf("Exit failed: %v", err)
	}
	beforeStats := l.Stats()
	beforeProcesses := l.Processes("ns")
	beforeRecords := l.Adoptions("ns")
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newOrphanLedger()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != beforeStats {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), beforeStats)
	}
	if !reflect.DeepEqual(restored.Processes("ns"), beforeProcesses) {
		t.Fatalf("restored processes = %+v, want %+v", restored.Processes("ns"), beforeProcesses)
	}
	if !reflect.DeepEqual(restored.Adoptions("ns"), beforeRecords) {
		t.Fatalf("restored records = %+v, want %+v", restored.Adoptions("ns"), beforeRecords)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil Restore error = %v, want ErrBadSnapshot", err)
	}
	if restored.Stats() != beforeStats {
		t.Fatalf("stats changed after a rejected restore: %+v", restored.Stats())
	}
}
