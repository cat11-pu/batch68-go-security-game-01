package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch68-go-safety-vuln-05"
)

func budgetConfig() impl.BudgetConfig {
	return impl.BudgetConfig{MaxDepth: 8, MaxPaths: 16, MaxLoopIterations: 3, MaxPredicatesPerQuery: 8, MaxBlocks: 32}
}

func newBudget(t *testing.T) *impl.SymbolicPathBudget {
	t.Helper()
	s, err := impl.NewSymbolicPathBudget(budgetConfig())
	if err != nil {
		t.Fatalf("NewSymbolicPathBudget: %v", err)
	}
	return s
}

func mustBlock(t *testing.T, s *impl.SymbolicPathBudget, id, fn string, line int) {
	t.Helper()
	if err := s.AddBlock(impl.Block{ID: id, Func: fn, Line: line}); err != nil {
		t.Fatalf("AddBlock(%s): %v", id, err)
	}
}

func mustEdge(t *testing.T, s *impl.SymbolicPathBudget, from, to string, cond []impl.Predicate) {
	t.Helper()
	if err := s.AddEdge(impl.Edge{From: from, To: to, Cond: cond}); err != nil {
		t.Fatalf("AddEdge(%s->%s): %v", from, to, err)
	}
}

func covered(report impl.RunReport, id string) bool {
	for _, block := range report.Covered {
		if block == id {
			return true
		}
	}
	return false
}

func TestConfigRejectsZeroLimits(t *testing.T) {
	cfg := budgetConfig()
	cfg.MaxPaths = 0
	if _, err := impl.NewSymbolicPathBudget(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("NewSymbolicPathBudget with zero paths = %v, want ErrInvalidConfig", err)
	}
	cfg = budgetConfig()
	cfg.MaxPredicatesPerQuery = -1
	if _, err := impl.NewSymbolicPathBudget(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("NewSymbolicPathBudget with negative predicate limit = %v, want ErrInvalidConfig", err)
	}
}

func TestAddBlockRejectsDuplicate(t *testing.T) {
	s := newBudget(t)
	if err := s.AddBlock(impl.Block{ID: "entry", Func: "f", Line: 1}); err != nil {
		t.Fatalf("AddBlock(entry): %v", err)
	}
	if err := s.AddBlock(impl.Block{ID: "entry", Func: "g", Line: 2}); !errors.Is(err, impl.ErrDuplicateBlock) {
		t.Fatalf("duplicate AddBlock = %v, want ErrDuplicateBlock", err)
	}
}

func TestAddEdgeRequiresKnownBlocks(t *testing.T) {
	s := newBudget(t)
	mustBlock(t, s, "entry", "f", 1)
	if err := s.AddEdge(impl.Edge{From: "entry", To: "ghost"}); !errors.Is(err, impl.ErrUnknownBlock) {
		t.Fatalf("AddEdge to an unknown block = %v, want ErrUnknownBlock", err)
	}
	if err := s.AddEdge(impl.Edge{From: "entry", To: "entry", Cond: []impl.Predicate{{Var: "x", Op: "~", Value: 1}}}); !errors.Is(err, impl.ErrBadPredicate) {
		t.Fatalf("AddEdge with an unknown operator = %v, want ErrBadPredicate", err)
	}
}

func TestRunRequiresEntry(t *testing.T) {
	s := newBudget(t)
	mustBlock(t, s, "entry", "f", 1)
	if _, err := s.Run(); !errors.Is(err, impl.ErrNoEntry) {
		t.Fatalf("Run without an entry = %v, want ErrNoEntry", err)
	}
}

func TestSatisfiableRejectsContradiction(t *testing.T) {
	s := newBudget(t)
	status, err := s.Satisfiable([]impl.Predicate{
		{Var: "x", Op: ">", Value: 5},
		{Var: "x", Op: "<", Value: 3},
	})
	if err != nil {
		t.Fatalf("Satisfiable: %v", err)
	}
	if status != impl.Unsat {
		t.Fatalf("Satisfiable with contradictory bounds = %v, want Unsat", status)
	}
	status, err = s.Satisfiable([]impl.Predicate{
		{Var: "x", Op: "==", Value: 4},
		{Var: "x", Op: "==", Value: 5},
	})
	if err != nil {
		t.Fatalf("Satisfiable: %v", err)
	}
	if status != impl.Unsat {
		t.Fatalf("Satisfiable with conflicting equalities = %v, want Unsat", status)
	}
}

func TestSatisfiableAcceptsConsistentBounds(t *testing.T) {
	s := newBudget(t)
	status, err := s.Satisfiable([]impl.Predicate{
		{Var: "x", Op: ">=", Value: 1},
		{Var: "x", Op: "<=", Value: 3},
		{Var: "y", Op: "!=", Value: 0},
	})
	if err != nil {
		t.Fatalf("Satisfiable: %v", err)
	}
	if status != impl.Sat {
		t.Fatalf("Satisfiable with consistent bounds = %v, want Sat", status)
	}
}

func TestRunPrunesUnsatBranch(t *testing.T) {
	s := newBudget(t)
	mustBlock(t, s, "E", "f", 1)
	mustBlock(t, s, "M", "f", 2)
	mustBlock(t, s, "A", "f", 3)
	mustEdge(t, s, "E", "M", []impl.Predicate{{Var: "x", Op: ">", Value: 5}})
	mustEdge(t, s, "M", "A", []impl.Predicate{{Var: "x", Op: "<", Value: 3}})
	if err := s.SetEntry("E"); err != nil {
		t.Fatalf("SetEntry: %v", err)
	}
	report, err := s.Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if report.Pruned != 1 {
		t.Fatalf("Pruned = %d, want one pruned path", report.Pruned)
	}
	if covered(report, "A") {
		t.Fatalf("report = %+v, want the contradictory block uncovered", report)
	}
	if !covered(report, "E") || !covered(report, "M") {
		t.Fatalf("report = %+v, want the entry and the middle block covered", report)
	}
	if !report.Complete {
		t.Fatalf("report = %+v, want a complete result after only unsat pruning", report)
	}
}

func TestRunCoversAllLeaves(t *testing.T) {
	s := newBudget(t)
	mustBlock(t, s, "E", "f", 1)
	mustBlock(t, s, "T", "f", 2)
	mustBlock(t, s, "F", "f", 3)
	mustBlock(t, s, "X", "f", 4)
	mustEdge(t, s, "E", "T", []impl.Predicate{{Var: "x", Op: ">", Value: 0}})
	mustEdge(t, s, "E", "F", []impl.Predicate{{Var: "x", Op: "<=", Value: 0}})
	mustEdge(t, s, "T", "X", nil)
	mustEdge(t, s, "F", "X", nil)
	if err := s.SetEntry("E"); err != nil {
		t.Fatalf("SetEntry: %v", err)
	}
	report, err := s.Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !report.Complete || len(report.Gaps) != 0 {
		t.Fatalf("report = %+v, want every branch covered", report)
	}
	want := []string{"E", "F", "T", "X"}
	if !reflect.DeepEqual(report.Covered, want) {
		t.Fatalf("Covered = %v, want %v", report.Covered, want)
	}
	if pending := s.Pending(); pending != 0 {
		t.Fatalf("Pending = %d, want an empty work list", pending)
	}
}

func TestExplorationOrderIsDeterministic(t *testing.T) {
	build := func() *impl.SymbolicPathBudget {
		s := newBudget(t)
		mustBlock(t, s, "E", "f", 1)
		mustBlock(t, s, "T", "f", 2)
		mustBlock(t, s, "F", "f", 3)
		mustBlock(t, s, "X", "f", 4)
		mustEdge(t, s, "E", "T", []impl.Predicate{{Var: "x", Op: ">", Value: 0}})
		mustEdge(t, s, "E", "F", []impl.Predicate{{Var: "x", Op: "<=", Value: 0}})
		mustEdge(t, s, "T", "X", nil)
		mustEdge(t, s, "F", "X", nil)
		if err := s.SetEntry("E"); err != nil {
			t.Fatalf("SetEntry: %v", err)
		}
		return s
	}
	first, err := build().Run()
	if err != nil {
		t.Fatalf("first Run: %v", err)
	}
	second, err := build().Run()
	if err != nil {
		t.Fatalf("second Run: %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("repeated runs differ: first %+v second %+v", first, second)
	}
}

func TestDepthLimitTruncates(t *testing.T) {
	cfg := budgetConfig()
	cfg.MaxDepth = 1
	s, err := impl.NewSymbolicPathBudget(cfg)
	if err != nil {
		t.Fatalf("NewSymbolicPathBudget: %v", err)
	}
	mustBlock(t, s, "E", "f", 1)
	mustBlock(t, s, "M", "f", 2)
	mustBlock(t, s, "L", "f", 3)
	mustEdge(t, s, "E", "M", nil)
	mustEdge(t, s, "M", "L", nil)
	if err := s.SetEntry("E"); err != nil {
		t.Fatalf("SetEntry: %v", err)
	}
	report, err := s.Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if report.Complete {
		t.Fatalf("report = %+v, want an incomplete result", report)
	}
	if len(report.Gaps) != 1 || report.Gaps[0].BlockID != "L" || report.Gaps[0].Reason != "depth" {
		t.Fatalf("Gaps = %+v, want one depth gap on L", report.Gaps)
	}
	if covered(report, "L") {
		t.Fatalf("report = %+v, want the truncated block uncovered", report)
	}
}

func TestPathBudgetStopsExpansion(t *testing.T) {
	cfg := budgetConfig()
	cfg.MaxPaths = 1
	s, err := impl.NewSymbolicPathBudget(cfg)
	if err != nil {
		t.Fatalf("NewSymbolicPathBudget: %v", err)
	}
	mustBlock(t, s, "E", "f", 1)
	mustBlock(t, s, "T", "f", 2)
	mustBlock(t, s, "F", "f", 3)
	mustEdge(t, s, "E", "T", nil)
	mustEdge(t, s, "E", "F", nil)
	if err := s.SetEntry("E"); err != nil {
		t.Fatalf("SetEntry: %v", err)
	}
	report, err := s.Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if report.Complete {
		t.Fatalf("report = %+v, want an incomplete result", report)
	}
	if len(report.Gaps) != 2 {
		t.Fatalf("Gaps = %+v, want one gap per unexpanded successor", report.Gaps)
	}
	for _, gap := range report.Gaps {
		if gap.Reason != "path-budget" {
			t.Fatalf("gap = %+v, want reason path-budget", gap)
		}
	}
	if covered(report, "T") || covered(report, "F") {
		t.Fatalf("report = %+v, want only the entry covered", report)
	}
}

func TestGapsAreSortedByFunctionAndLine(t *testing.T) {
	cfg := budgetConfig()
	cfg.MaxDepth = 1
	s, err := impl.NewSymbolicPathBudget(cfg)
	if err != nil {
		t.Fatalf("NewSymbolicPathBudget: %v", err)
	}
	mustBlock(t, s, "E", "root", 1)
	mustBlock(t, s, "A", "mid", 5)
	mustBlock(t, s, "B", "mid", 6)
	mustBlock(t, s, "A2", "zeta", 30)
	mustBlock(t, s, "B2", "alpha", 10)
	mustEdge(t, s, "E", "A", nil)
	mustEdge(t, s, "E", "B", nil)
	mustEdge(t, s, "A", "A2", nil)
	mustEdge(t, s, "B", "B2", nil)
	if err := s.SetEntry("E"); err != nil {
		t.Fatalf("SetEntry: %v", err)
	}
	if _, err := s.Run(); err != nil {
		t.Fatalf("Run: %v", err)
	}
	gaps := s.Gaps()
	if len(gaps) != 2 {
		t.Fatalf("Gaps = %+v, want two gaps", gaps)
	}
	if gaps[0].Func != "alpha" || gaps[0].Line != 10 {
		t.Fatalf("first gap = %+v, want the alpha function first", gaps[0])
	}
	if gaps[1].Func != "zeta" || gaps[1].Line != 30 {
		t.Fatalf("second gap = %+v, want the zeta function second", gaps[1])
	}
}

func TestSnapshotRestoreContinuesRun(t *testing.T) {
	cfg := budgetConfig()
	build := func() *impl.SymbolicPathBudget {
		s, err := impl.NewSymbolicPathBudget(cfg)
		if err != nil {
			t.Fatalf("NewSymbolicPathBudget: %v", err)
		}
		mustBlock(t, s, "E", "f", 1)
		mustBlock(t, s, "M", "f", 2)
		mustBlock(t, s, "L", "f", 3)
		mustEdge(t, s, "E", "M", nil)
		mustEdge(t, s, "M", "L", nil)
		if err := s.SetEntry("E"); err != nil {
			t.Fatalf("SetEntry: %v", err)
		}
		return s
	}
	want, err := build().Run()
	if err != nil {
		t.Fatalf("uninterrupted Run: %v", err)
	}
	partial := build()
	ok, err := partial.Step()
	if err != nil || !ok {
		t.Fatalf("Step = (%v, %v), want one processed path", ok, err)
	}
	data, err := partial.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	restored, err := impl.NewSymbolicPathBudget(cfg)
	if err != nil {
		t.Fatalf("NewSymbolicPathBudget: %v", err)
	}
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if pending := restored.Pending(); pending == 0 {
		t.Fatalf("Pending after Restore = 0, want the queued continuation")
	}
	got, err := restored.Run()
	if err != nil {
		t.Fatalf("Run after Restore: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("restored report = %+v, want %+v", got, want)
	}
}

func TestStatsCountSolverQueries(t *testing.T) {
	s := newBudget(t)
	mustBlock(t, s, "E", "f", 1)
	mustBlock(t, s, "M", "f", 2)
	mustEdge(t, s, "E", "M", nil)
	if err := s.SetEntry("E"); err != nil {
		t.Fatalf("SetEntry: %v", err)
	}
	if _, err := s.Run(); err != nil {
		t.Fatalf("Run: %v", err)
	}
	stats := s.Stats()
	if stats.Queries != 2 || stats.Sat != 2 {
		t.Fatalf("stats = %+v, want two satisfiable queries", stats)
	}
	if stats.Unsat != 0 || stats.Unknown != 0 {
		t.Fatalf("stats = %+v, want no unsat or unknown answers", stats)
	}
}

func TestResetClearsProgram(t *testing.T) {
	s := newBudget(t)
	mustBlock(t, s, "E", "f", 1)
	if err := s.SetEntry("E"); err != nil {
		t.Fatalf("SetEntry: %v", err)
	}
	s.Reset()
	if pending := s.Pending(); pending != 0 {
		t.Fatalf("Pending after Reset = %d, want 0", pending)
	}
	if _, err := s.Run(); !errors.Is(err, impl.ErrNoEntry) {
		t.Fatalf("Run after Reset = %v, want ErrNoEntry", err)
	}
	if err := s.AddBlock(impl.Block{ID: "E", Func: "f", Line: 1}); err != nil {
		t.Fatalf("AddBlock after Reset = %v, want a fresh block table", err)
	}
}
