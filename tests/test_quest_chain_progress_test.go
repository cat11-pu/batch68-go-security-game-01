package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-quest-chain-progress"
)

func testChainConfig() impl.ChainConfig {
	return impl.ChainConfig{
		MaxChains:     4,
		MaxNodes:      32,
		MaxChainNodes: 8,
		MaxProgress:   8,
		MaxScan:       64,
	}
}

func newChain(t *testing.T) *impl.Chain {
	t.Helper()
	return impl.NewChain(testChainConfig())
}

func coreChainSpec() impl.ChainSpec {
	return impl.ChainSpec{
		ID: "main",
		Nodes: []impl.NodeSpec{
			{ID: "n1", Target: 2},
			{ID: "n2", Target: 3},
			{ID: "n3", Target: 4},
		},
	}
}

func registerChain(t *testing.T, chain *impl.Chain, spec impl.ChainSpec) {
	t.Helper()
	if err := chain.RegisterChain(spec); err != nil {
		t.Fatalf("RegisterChain(%s): %v", spec.ID, err)
	}
}

func startPlayer(t *testing.T, chain *impl.Chain, player, name string, at int64) impl.ProgressView {
	t.Helper()
	view, err := chain.Start(player, name, at)
	if err != nil {
		t.Fatalf("Start(%s, %s, %d): %v", player, name, at, err)
	}
	return view
}

func advancePlayer(t *testing.T, chain *impl.Chain, player, name string, amount int32, at int64) impl.AdvanceReport {
	t.Helper()
	report, err := chain.Advance(player, name, amount, at)
	if err != nil {
		t.Fatalf("Advance(%s, %s, %d, %d): %v", player, name, amount, at, err)
	}
	return report
}

func TestNewChainAdvertisesEmptyState(t *testing.T) {
	chain := newChain(t)
	if got := chain.Config(); got != testChainConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testChainConfig())
	}
	if got := chain.Chains(); len(got) != 0 {
		t.Fatalf("Chains() = %v, want none", got)
	}
	if view, ok := chain.ChainInfo("main"); ok || view.ID != "" {
		t.Fatalf("ChainInfo(main) = %+v/%v, want an unknown chain", view, ok)
	}
	if got := chain.ChainNodes("main"); len(got) != 0 {
		t.Fatalf("ChainNodes(main) = %v, want none", got)
	}
	if view, ok := chain.NodeAt("main", 0); ok || view.ID != "" {
		t.Fatalf("NodeAt(main, 0) = %+v/%v, want an unknown step", view, ok)
	}
	if owner, ok := chain.ChainOfNode("n1"); ok || owner != "" {
		t.Fatalf("ChainOfNode(n1) = %q/%v, want no owner", owner, ok)
	}
	if view, ok := chain.Progress("alice", "main"); ok || view.Player != "" {
		t.Fatalf("Progress(alice, main) = %+v/%v, want no progress", view, ok)
	}
	if view, ok := chain.CurrentNode("alice", "main"); ok || view.ID != "" {
		t.Fatalf("CurrentNode(alice, main) = %+v/%v, want no step", view, ok)
	}
	if got := chain.ChainSize("main"); got != 0 {
		t.Fatalf("ChainSize(main) = %d, want 0", got)
	}
	if got := chain.ActiveCount(); got != 0 {
		t.Fatalf("ActiveCount() = %d, want 0", got)
	}
	if got := chain.DoneCount(); got != 0 {
		t.Fatalf("DoneCount() = %d, want 0", got)
	}
	if got := chain.NodeCount(); got != 0 {
		t.Fatalf("NodeCount() = %d, want 0", got)
	}
	if got := chain.LastAdvance(); got != (impl.AdvanceReport{}) {
		t.Fatalf("LastAdvance() = %+v, want zero", got)
	}
	if got := chain.LastCompaction(); got != (impl.CompactionReport{}) {
		t.Fatalf("LastCompaction() = %+v, want zero", got)
	}
	if got := chain.Summary(); got != (impl.ChainSummary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := chain.Stats(); got != (impl.ChainStats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := chain.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	registerChain(t, chain, coreChainSpec())
	if got := chain.Chains(); len(got) != 1 || got[0] != "main" {
		t.Fatalf("Chains() = %v, want exactly main", got)
	}
	if view, ok := chain.ChainInfo("main"); !ok || view.Nodes != 3 || view.Players != 0 || view.Revision != 0 {
		t.Fatalf("ChainInfo(main) = %+v/%v, want three steps at revision 0", view, ok)
	}
	if got := chain.NodeCount(); got != 3 {
		t.Fatalf("NodeCount() = %d, want 3", got)
	}
	if got := chain.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want declaring a chain to leave the revision untouched", got)
	}
}

func TestReconfigureTightensChainLimits(t *testing.T) {
	cfg := testChainConfig()
	cfg.MaxChains = 1
	cfg.MaxProgress = 2
	chain := impl.NewChain(cfg)
	registerChain(t, chain, impl.ChainSpec{
		ID: "main",
		Nodes: []impl.NodeSpec{
			{ID: "n1", Target: 2},
			{ID: "n2", Target: 3},
		},
	})
	startPlayer(t, chain, "alice", "main", 100)
	startPlayer(t, chain, "bob", "main", 100)
	if _, err := chain.Start("carol", "main", 100); !errors.Is(err, impl.ErrProgressLimit) {
		t.Fatalf("Start past the progress capacity = %v, want ErrProgressLimit", err)
	}
	if err := chain.RegisterChain(impl.ChainSpec{
		ID:    "alt",
		Nodes: []impl.NodeSpec{{ID: "a1", Target: 1}},
	}); !errors.Is(err, impl.ErrChainLimit) {
		t.Fatalf("RegisterChain past the chain capacity = %v, want ErrChainLimit", err)
	}
	if got := chain.ActiveCount(); got != 2 {
		t.Fatalf("ActiveCount() = %d, want the rejected start to leave no row", got)
	}
	if err := chain.Reconfigure(testChainConfig()); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	if got := chain.Config(); got != testChainConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testChainConfig())
	}
	startPlayer(t, chain, "carol", "main", 100)
	registerChain(t, chain, impl.ChainSpec{
		ID:    "alt",
		Nodes: []impl.NodeSpec{{ID: "a1", Target: 1}},
	})
	if got := chain.ActiveCount(); got != 3 {
		t.Fatalf("ActiveCount() = %d, want three advancing players", got)
	}
	if got := len(chain.Chains()); got != 2 {
		t.Fatalf("Chains() has %d chains, want 2 after widening", got)
	}
	stats := chain.Stats()
	if stats.Started != 3 || stats.Rejected != 2 || stats.Active != 3 {
		t.Fatalf("Stats() = %+v, want three starts and two rejections", stats)
	}
	if chain.Generation() != 3 {
		t.Fatalf("Generation() = %d, want 3", chain.Generation())
	}
}

func TestRegisterChainRejectsDegenerateSpecs(t *testing.T) {
	cfg := testChainConfig()
	cfg.MaxChainNodes = 4
	chain := impl.NewChain(cfg)
	registerChain(t, chain, impl.ChainSpec{
		ID: "main",
		Nodes: []impl.NodeSpec{
			{ID: "n1", Target: 2},
			{ID: "n2", Target: 3},
		},
	})
	if err := chain.RegisterChain(impl.ChainSpec{}); !errors.Is(err, impl.ErrChainArgument) {
		t.Fatalf("RegisterChain with an empty id = %v, want ErrChainArgument", err)
	}
	if err := chain.RegisterChain(impl.ChainSpec{ID: "empty"}); !errors.Is(err, impl.ErrChainArgument) {
		t.Fatalf("RegisterChain with no steps = %v, want ErrChainArgument", err)
	}
	if err := chain.RegisterChain(impl.ChainSpec{
		ID:    "zero",
		Nodes: []impl.NodeSpec{{ID: "z1", Target: 0}},
	}); !errors.Is(err, impl.ErrChainArgument) {
		t.Fatalf("RegisterChain with a zero target = %v, want ErrChainArgument", err)
	}
	if err := chain.RegisterChain(impl.ChainSpec{
		ID: "dup",
		Nodes: []impl.NodeSpec{
			{ID: "d1", Target: 1},
			{ID: "d1", Target: 2},
		},
	}); !errors.Is(err, impl.ErrDuplicateNode) {
		t.Fatalf("RegisterChain with a repeated step = %v, want ErrDuplicateNode", err)
	}
	if err := chain.RegisterChain(impl.ChainSpec{
		ID:    "main",
		Nodes: []impl.NodeSpec{{ID: "m9", Target: 1}},
	}); !errors.Is(err, impl.ErrDuplicateChain) {
		t.Fatalf("repeated RegisterChain = %v, want ErrDuplicateChain", err)
	}
	if err := chain.RegisterChain(impl.ChainSpec{
		ID: "big",
		Nodes: []impl.NodeSpec{
			{ID: "b1", Target: 1},
			{ID: "b2", Target: 1},
			{ID: "b3", Target: 1},
			{ID: "b4", Target: 1},
			{ID: "b5", Target: 1},
		},
	}); !errors.Is(err, impl.ErrNodeLimit) {
		t.Fatalf("RegisterChain past the step capacity = %v, want ErrNodeLimit", err)
	}
	if got := len(chain.Chains()); got != 1 {
		t.Fatalf("Chains() has %d chains, want only main", got)
	}
	if got := chain.NodeCount(); got != 2 {
		t.Fatalf("NodeCount() = %d, want 2", got)
	}
	if got := chain.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if got := chain.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want rejected registrations to leave the revision untouched", got)
	}
}

func TestRegisterChainIndexesNodes(t *testing.T) {
	chain := newChain(t)
	registerChain(t, chain, coreChainSpec())
	nodes := chain.ChainNodes("main")
	if len(nodes) != 3 {
		t.Fatalf("ChainNodes(main) has %d steps, want 3", len(nodes))
	}
	want := []impl.NodeView{
		{Chain: "main", ID: "n1", Position: 0, Target: 2},
		{Chain: "main", ID: "n2", Position: 1, Target: 3},
		{Chain: "main", ID: "n3", Position: 2, Target: 4},
	}
	for i, view := range want {
		if nodes[i] != view {
			t.Fatalf("ChainNodes(main)[%d] = %+v, want %+v", i, nodes[i], view)
		}
	}
	if view, ok := chain.NodeAt("main", 1); !ok || view.ID != "n2" || view.Position != 1 || view.Target != 3 {
		t.Fatalf("NodeAt(main, 1) = %+v/%v, want n2", view, ok)
	}
	if _, ok := chain.NodeAt("main", 3); ok {
		t.Fatal("NodeAt(main, 3) reported a step past the end")
	}
	if _, ok := chain.NodeAt("ghost", 0); ok {
		t.Fatal("NodeAt(ghost, 0) reported a step of an unknown chain")
	}
	if owner, ok := chain.ChainOfNode("n2"); !ok || owner != "main" {
		t.Fatalf("ChainOfNode(n2) = %q/%v, want main", owner, ok)
	}
	if owner, ok := chain.ChainOfNode("ghost"); ok || owner != "" {
		t.Fatalf("ChainOfNode(ghost) = %q/%v, want no owner", owner, ok)
	}
	if got := chain.NodeCount(); got != 3 {
		t.Fatalf("NodeCount() = %d, want 3", got)
	}
	if view, ok := chain.ChainInfo("main"); !ok || view != (impl.ChainView{ID: "main", Nodes: 3, Players: 0, Revision: 0}) {
		t.Fatalf("ChainInfo(main) = %+v/%v, want three idle steps", view, ok)
	}
	if got := chain.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
}

func TestStartCreatesProgress(t *testing.T) {
	chain := newChain(t)
	registerChain(t, chain, coreChainSpec())
	view := startPlayer(t, chain, "alice", "main", 100)
	if view != (impl.ProgressView{Player: "alice", Chain: "main", Node: "n1", Position: 0, Count: 0, Done: false, StartedAt: 100, Revision: 1}) {
		t.Fatalf("Start(alice, main, 100) = %+v, want the first step at revision 1", view)
	}
	if got, ok := chain.Progress("alice", "main"); !ok || got != view {
		t.Fatalf("Progress(alice, main) = %+v/%v, want the started row", got, ok)
	}
	if node, ok := chain.CurrentNode("alice", "main"); !ok || node != (impl.NodeView{Chain: "main", ID: "n1", Position: 0, Target: 2}) {
		t.Fatalf("CurrentNode(alice, main) = %+v/%v, want n1", node, ok)
	}
	if got := chain.ChainSize("main"); got != 1 {
		t.Fatalf("ChainSize(main) = %d, want 1", got)
	}
	if got := chain.ActiveCount(); got != 1 {
		t.Fatalf("ActiveCount() = %d, want 1", got)
	}
	if got := chain.DoneCount(); got != 0 {
		t.Fatalf("DoneCount() = %d, want 0", got)
	}
	if players := chain.ChainPlayers("main"); len(players) != 1 || players[0] != "alice" {
		t.Fatalf("ChainPlayers(main) = %v, want alice", players)
	}
	if rows := chain.ProgressOf("alice"); len(rows) != 1 || rows[0] != view {
		t.Fatalf("ProgressOf(alice) = %v, want the started row", rows)
	}
	stats := chain.Stats()
	if stats.Started != 1 || stats.Advanced != 0 || stats.Completed != 0 || stats.Finished != 0 || stats.Rejected != 0 || stats.Active != 1 || stats.Nodes != 3 {
		t.Fatalf("Stats() = %+v, want one start over three steps", stats)
	}
	if got := chain.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	if got := chain.Summary(); got != (impl.ChainSummary{Chains: 1, Nodes: 3, Active: 1, Done: 0, Revision: 1}) {
		t.Fatalf("Summary() = %+v, want one chain with one active row", got)
	}
	if got := chain.LastAdvance(); got != (impl.AdvanceReport{}) {
		t.Fatalf("LastAdvance() = %+v, want zero before any advancement", got)
	}
}

func TestAdvanceCompletesNodes(t *testing.T) {
	chain := newChain(t)
	registerChain(t, chain, coreChainSpec())
	startPlayer(t, chain, "alice", "main", 100)
	first := advancePlayer(t, chain, "alice", "main", 2, 110)
	if first.Player != "alice" || first.Chain != "main" || first.Node != "n1" || first.Position != 0 || first.Count != 2 || first.Completed != 0 || first.Done || first.Revision != 2 {
		t.Fatalf("Advance(alice, main, 2, 110) = %+v, want two points on n1 at revision 2", first)
	}
	if first.Scanned < 1 || first.Scanned > testChainConfig().MaxScan {
		t.Fatalf("Advance scanned %d steps, want between 1 and %d", first.Scanned, testChainConfig().MaxScan)
	}
	second := advancePlayer(t, chain, "alice", "main", 5, 120)
	if second.Node != "n3" || second.Position != 2 || second.Count != 2 || second.Completed != 2 || second.Done || second.Revision != 3 {
		t.Fatalf("Advance(alice, main, 5, 120) = %+v, want n1 and n2 finished with two points on n3", second)
	}
	if second.Scanned < 1 || second.Scanned > testChainConfig().MaxScan {
		t.Fatalf("Advance scanned %d steps, want inside the budget", second.Scanned)
	}
	third := advancePlayer(t, chain, "alice", "main", 4, 130)
	if third.Node != "" || third.Position != 3 || third.Count != 0 || third.Completed != 1 || !third.Done || third.Revision != 4 {
		t.Fatalf("Advance(alice, main, 4, 130) = %+v, want the chain finished at revision 4", third)
	}
	view, ok := chain.Progress("alice", "main")
	if !ok || !view.Done || view.Node != "" || view.Position != 3 || view.Count != 0 || view.Revision != 4 {
		t.Fatalf("Progress(alice, main) = %+v/%v, want a finished chain", view, ok)
	}
	if _, ok := chain.CurrentNode("alice", "main"); ok {
		t.Fatal("a finished chain still reports a current step")
	}
	if got := chain.ActiveCount(); got != 0 {
		t.Fatalf("ActiveCount() = %d, want 0", got)
	}
	if got := chain.DoneCount(); got != 1 {
		t.Fatalf("DoneCount() = %d, want 1", got)
	}
	if got := chain.ChainSize("main"); got != 1 {
		t.Fatalf("ChainSize(main) = %d, want the finished row to stay", got)
	}
	stats := chain.Stats()
	if stats.Advanced != 3 || stats.Completed != 3 || stats.Finished != 1 || stats.Active != 0 || stats.Done != 1 {
		t.Fatalf("Stats() = %+v, want three advances and three finished steps", stats)
	}
	if got := chain.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if got := chain.LastAdvance(); got != third {
		t.Fatalf("LastAdvance() = %+v, want the third advancement", got)
	}
}

func TestAdvanceRejectsProgressStates(t *testing.T) {
	chain := newChain(t)
	registerChain(t, chain, impl.ChainSpec{
		ID:    "main",
		Nodes: []impl.NodeSpec{{ID: "n1", Target: 2}},
	})
	if _, err := chain.Advance("alice", "main", 1, 100); !errors.Is(err, impl.ErrNoProgress) {
		t.Fatalf("Advance before Start = %v, want ErrNoProgress", err)
	}
	startPlayer(t, chain, "alice", "main", 100)
	if _, err := chain.Advance("alice", "main", 0, 100); !errors.Is(err, impl.ErrChainArgument) {
		t.Fatalf("Advance with zero progress = %v, want ErrChainArgument", err)
	}
	if _, err := chain.Advance("alice", "main", -1, 100); !errors.Is(err, impl.ErrChainArgument) {
		t.Fatalf("Advance with negative progress = %v, want ErrChainArgument", err)
	}
	if _, err := chain.Advance("alice", "main", 1, 99); !errors.Is(err, impl.ErrClockBackwards) {
		t.Fatalf("Advance before the start time = %v, want ErrClockBackwards", err)
	}
	advancePlayer(t, chain, "alice", "main", 2, 100)
	if _, err := chain.Advance("alice", "main", 1, 101); !errors.Is(err, impl.ErrChainDone) {
		t.Fatalf("Advance after the chain finished = %v, want ErrChainDone", err)
	}
	if view, ok := chain.Progress("alice", "main"); !ok || !view.Done || view.Count != 0 {
		t.Fatalf("Progress(alice, main) = %+v/%v, want the finished row unchanged", view, ok)
	}
	stats := chain.Stats()
	if stats.Rejected != 5 || stats.Advanced != 1 || stats.Completed != 1 || stats.Finished != 1 {
		t.Fatalf("Stats() = %+v, want five rejections and one finished step", stats)
	}
	if got := chain.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected advances to leave the revision at 2", got)
	}
}

func TestRestartResetsProgress(t *testing.T) {
	chain := newChain(t)
	registerChain(t, chain, impl.ChainSpec{
		ID: "main",
		Nodes: []impl.NodeSpec{
			{ID: "n1", Target: 2},
			{ID: "n2", Target: 3},
		},
	})
	startPlayer(t, chain, "alice", "main", 100)
	advancePlayer(t, chain, "alice", "main", 2, 110)
	restarted, err := chain.Restart("alice", "main", 200)
	if err != nil {
		t.Fatalf("Restart(alice, main, 200): %v", err)
	}
	if restarted != (impl.ProgressView{Player: "alice", Chain: "main", Node: "n1", Position: 0, Count: 0, Done: false, StartedAt: 200, Revision: 3}) {
		t.Fatalf("Restart(alice, main, 200) = %+v, want the first step at revision 3", restarted)
	}
	stats := chain.Stats()
	if stats.Restarted != 1 || stats.Active != 1 || stats.Done != 0 || stats.Finished != 0 {
		t.Fatalf("Stats() = %+v, want one restart and no finished chain", stats)
	}
	report := advancePlayer(t, chain, "alice", "main", 1, 210)
	if report.Node != "n1" || report.Count != 1 || report.Position != 0 || report.Done || report.Revision != 4 {
		t.Fatalf("Advance after Restart = %+v, want one point on n1 at revision 4", report)
	}
	if _, err := chain.Restart("bob", "main", 200); !errors.Is(err, impl.ErrNoProgress) {
		t.Fatalf("Restart without progress = %v, want ErrNoProgress", err)
	}
	if got := chain.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want the rejected restart to leave the revision at 4", got)
	}
}

func TestAbandonRemovesProgress(t *testing.T) {
	chain := newChain(t)
	registerChain(t, chain, coreChainSpec())
	startPlayer(t, chain, "alice", "main", 100)
	startPlayer(t, chain, "bob", "main", 100)
	view, err := chain.Abandon("alice", "main")
	if err != nil {
		t.Fatalf("Abandon(alice, main): %v", err)
	}
	if view.Player != "alice" || view.Chain != "main" || view.Node != "n1" || view.Revision != 3 {
		t.Fatalf("Abandon(alice, main) = %+v, want alice's abandoned row at revision 3", view)
	}
	if _, ok := chain.Progress("alice", "main"); ok {
		t.Fatal("an abandoned player still has progress")
	}
	if got := chain.ChainSize("main"); got != 1 {
		t.Fatalf("ChainSize(main) = %d, want bob left", got)
	}
	if got := chain.ActiveCount(); got != 1 {
		t.Fatalf("ActiveCount() = %d, want 1", got)
	}
	if _, err := chain.Abandon("alice", "main"); !errors.Is(err, impl.ErrNoProgress) {
		t.Fatalf("repeated Abandon = %v, want ErrNoProgress", err)
	}
	stats := chain.Stats()
	if stats.Started != 2 || stats.Abandoned != 1 || stats.Rejected != 1 || stats.Active != 1 {
		t.Fatalf("Stats() = %+v, want two starts and one abandon", stats)
	}
	if got := chain.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
}

func TestStartRejectsMalformedInput(t *testing.T) {
	chain := newChain(t)
	registerChain(t, chain, coreChainSpec())
	if _, err := chain.Start("", "main", 100); !errors.Is(err, impl.ErrChainArgument) {
		t.Fatalf("Start with an empty player = %v, want ErrChainArgument", err)
	}
	if _, err := chain.Start("alice", "ghost", 100); !errors.Is(err, impl.ErrUnknownChain) {
		t.Fatalf("Start on an unknown chain = %v, want ErrUnknownChain", err)
	}
	startPlayer(t, chain, "alice", "main", 100)
	if _, err := chain.Start("alice", "main", 100); !errors.Is(err, impl.ErrDuplicateProgress) {
		t.Fatalf("repeated Start = %v, want ErrDuplicateProgress", err)
	}
	stats := chain.Stats()
	if stats.Started != 1 || stats.Rejected != 3 || stats.Active != 1 {
		t.Fatalf("Stats() = %+v, want one start and three rejections", stats)
	}
	if got := chain.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want rejected starts to leave the revision at 1", got)
	}
}

func TestRetireChainRequiresIdle(t *testing.T) {
	chain := newChain(t)
	registerChain(t, chain, coreChainSpec())
	startPlayer(t, chain, "alice", "main", 100)
	if err := chain.RetireChain("main"); !errors.Is(err, impl.ErrChainBusy) {
		t.Fatalf("RetireChain with a player = %v, want ErrChainBusy", err)
	}
	if _, err := chain.Abandon("alice", "main"); err != nil {
		t.Fatalf("Abandon(alice, main): %v", err)
	}
	if err := chain.RetireChain("main"); err != nil {
		t.Fatalf("RetireChain(main): %v", err)
	}
	if got := chain.Chains(); len(got) != 0 {
		t.Fatalf("Chains() = %v, want none", got)
	}
	if _, ok := chain.ChainOfNode("n1"); ok {
		t.Fatal("a retired chain still owns its steps")
	}
	if got := chain.NodeCount(); got != 0 {
		t.Fatalf("NodeCount() = %d, want 0", got)
	}
	if err := chain.RetireChain("main"); !errors.Is(err, impl.ErrUnknownChain) {
		t.Fatalf("repeated RetireChain = %v, want ErrUnknownChain", err)
	}
	stats := chain.Stats()
	if stats.Rejected != 2 || stats.Started != 1 || stats.Abandoned != 1 {
		t.Fatalf("Stats() = %+v, want two rejections", stats)
	}
	if got := chain.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
}

func TestAdvanceHonoursScanBudget(t *testing.T) {
	chain := newChain(t)
	registerChain(t, chain, impl.ChainSpec{
		ID: "main",
		Nodes: []impl.NodeSpec{
			{ID: "n1", Target: 1},
			{ID: "n2", Target: 1},
			{ID: "n3", Target: 1},
			{ID: "n4", Target: 1},
			{ID: "n5", Target: 1},
			{ID: "n6", Target: 1},
		},
	})
	startPlayer(t, chain, "alice", "main", 100)
	report := advancePlayer(t, chain, "alice", "main", 1, 110)
	if report.Completed != 1 || report.Position != 1 || report.Node != "n2" || report.Done {
		t.Fatalf("Advance over one step = %+v, want n2 next", report)
	}
	if report.Scanned < 1 || report.Scanned > testChainConfig().MaxScan {
		t.Fatalf("Advance scanned %d steps, want between 1 and %d", report.Scanned, testChainConfig().MaxScan)
	}
	if got := chain.Stats().Scanned; got < 1 || got > testChainConfig().MaxScan {
		t.Fatalf("Stats().Scanned = %d, want inside the budget", got)
	}
	if got := chain.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
}

func TestCompactFoldsCompletedRows(t *testing.T) {
	chain := newChain(t)
	registerChain(t, chain, impl.ChainSpec{
		ID: "main",
		Nodes: []impl.NodeSpec{
			{ID: "n1", Target: 1},
			{ID: "n2", Target: 1},
		},
	})
	startPlayer(t, chain, "alice", "main", 100)
	startPlayer(t, chain, "bob", "main", 100)
	advancePlayer(t, chain, "alice", "main", 2, 110)
	report, err := chain.Compact()
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	if report != (impl.CompactionReport{Revision: 4, Before: 2, After: 1, Dropped: 1}) {
		t.Fatalf("Compact() = %+v, want one finished row folded at revision 4", report)
	}
	if _, ok := chain.Progress("alice", "main"); ok {
		t.Fatal("a compacted finished row is still visible")
	}
	if _, ok := chain.Progress("bob", "main"); !ok {
		t.Fatal("compaction dropped an advancing row")
	}
	report, err = chain.Compact()
	if err != nil {
		t.Fatalf("second Compact: %v", err)
	}
	if report != (impl.CompactionReport{Revision: 4, Before: 1, After: 1, Dropped: 0}) {
		t.Fatalf("second Compact() = %+v, want no change at revision 4", report)
	}
	if got := chain.LastCompaction(); got.Revision != 4 || got.Dropped != 0 {
		t.Fatalf("LastCompaction() = %+v, want the second pass", got)
	}
	if got := chain.Stats().Compactions; got != 2 {
		t.Fatalf("Stats().Compactions = %d, want 2", got)
	}
	if got := chain.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
}

func TestCheckpointRoundTripKeepsProgress(t *testing.T) {
	chain := newChain(t)
	registerChain(t, chain, impl.ChainSpec{
		ID: "main",
		Nodes: []impl.NodeSpec{
			{ID: "n1", Target: 2},
			{ID: "n2", Target: 3},
		},
	})
	registerChain(t, chain, impl.ChainSpec{
		ID:    "alt",
		Nodes: []impl.NodeSpec{{ID: "a1", Target: 1}},
	})
	startPlayer(t, chain, "alice", "main", 100)
	startPlayer(t, chain, "bob", "alt", 105)
	advancePlayer(t, chain, "alice", "main", 1, 110)
	data, err := chain.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewChain(impl.ChainConfig{
		MaxChains:     5,
		MaxNodes:      40,
		MaxChainNodes: 9,
		MaxProgress:   9,
		MaxScan:       50,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got.MaxChains != 5 || got.MaxScan != 50 || got.MaxProgress != 9 {
		t.Fatalf("Config() after restore = %+v, want the target's own bounds", got)
	}
	alice, ok := fresh.Progress("alice", "main")
	if !ok || alice.Node != "n1" || alice.Count != 1 || alice.StartedAt != 100 || alice.Revision != 3 || alice.Done {
		t.Fatalf("Progress(alice, main) after restore = %+v/%v, want one point on n1", alice, ok)
	}
	if bob, ok := fresh.Progress("bob", "alt"); !ok || bob.Node != "a1" || bob.Revision != 2 {
		t.Fatalf("Progress(bob, alt) after restore = %+v/%v, want the alt row", bob, ok)
	}
	if got := fresh.ActiveCount(); got != 2 {
		t.Fatalf("ActiveCount() after restore = %d, want 2", got)
	}
	if got := fresh.NodeCount(); got != 3 {
		t.Fatalf("NodeCount() after restore = %d, want 3", got)
	}
	if got := fresh.Generation(); got != 3 {
		t.Fatalf("Generation() after restore = %d, want 3", got)
	}
	report := advancePlayer(t, fresh, "alice", "main", 1, 120)
	if report.Completed != 1 || report.Position != 1 || report.Node != "n2" || report.Revision != 4 {
		t.Fatalf("Advance after restore = %+v, want n1 finished at revision 4", report)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-chain-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrChainSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrChainSnapshot", i, len(payload), err)
		}
		if got, ok := fresh.Progress("alice", "main"); !ok || got.Node != "n2" || got.Count != 0 || got.Revision != 4 {
			t.Fatalf("Progress(alice, main) after rejected payload %d = %+v/%v, want it unchanged", i, got, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
}

func TestParallelStartsOnDistinctPlayers(t *testing.T) {
	chain := newChain(t)
	registerChain(t, chain, coreChainSpec())
	registerChain(t, chain, impl.ChainSpec{
		ID:    "alt",
		Nodes: []impl.NodeSpec{{ID: "a1", Target: 1}},
	})
	type job struct {
		player string
		name   string
	}
	jobs := []job{
		{"p0", "main"},
		{"p1", "main"},
		{"p2", "main"},
		{"p3", "alt"},
		{"p4", "alt"},
		{"p5", "alt"},
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(jobs))
	for _, item := range jobs {
		wg.Add(1)
		go func(player, name string) {
			defer wg.Done()
			if _, err := chain.Start(player, name, 100); err != nil {
				failures <- err
			}
		}(item.player, item.name)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Start: %v", err)
	}
	for _, item := range jobs {
		if view, ok := chain.Progress(item.player, item.name); !ok || view.Node == "" || view.Done {
			t.Fatalf("Progress(%s, %s) = %+v/%v, want an advancing row", item.player, item.name, view, ok)
		}
	}
	if got := chain.ChainSize("main"); got != 3 {
		t.Fatalf("ChainSize(main) = %d, want 3", got)
	}
	if got := chain.ChainSize("alt"); got != 3 {
		t.Fatalf("ChainSize(alt) = %d, want 3", got)
	}
	if got := chain.ActiveCount(); got != 6 {
		t.Fatalf("ActiveCount() = %d, want 6", got)
	}
	if got := chain.Stats().Started; got != 6 {
		t.Fatalf("Stats().Started = %d, want 6", got)
	}
	if got := chain.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
}
