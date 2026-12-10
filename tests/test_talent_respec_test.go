package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-talent-respec"
)

func testTalentConfig() impl.Config {
	return impl.Config{
		MaxAccounts: 6,
		MaxNodes:    6,
		PointCap:    6,
		MaxScan:     24,
	}
}

func newTalent(t *testing.T) *impl.TalentRespec {
	t.Helper()
	return impl.NewTalentRespec(testTalentConfig())
}

func declareTalentTree(t *testing.T, ledger *impl.TalentRespec) {
	t.Helper()
	for _, spec := range []impl.NodeSpec{
		{Node: "fire-1", Require: "", MaxRank: 2, Cost: 1},
		{Node: "fire-2", Require: "fire-1", MaxRank: 1, Cost: 1},
		{Node: "fire-3", Require: "fire-2", MaxRank: 2, Cost: 1},
		{Node: "frost-1", Require: "", MaxRank: 1, Cost: 1},
	} {
		if err := ledger.RegisterNode(spec); err != nil {
			t.Fatalf("RegisterNode(%+v): %v", spec, err)
		}
	}
}

func enrollTalentAccount(t *testing.T, ledger *impl.TalentRespec, account string) impl.AccountView {
	t.Helper()
	view, err := ledger.Enroll(account)
	if err != nil {
		t.Fatalf("Enroll(%s): %v", account, err)
	}
	return view
}

func allocatePoint(t *testing.T, ledger *impl.TalentRespec, account, node string) impl.AllocateReceipt {
	t.Helper()
	receipt, err := ledger.Allocate(account, node)
	if err != nil {
		t.Fatalf("Allocate(%s, %s): %v", account, node, err)
	}
	checkTalentScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func respecAccount(t *testing.T, ledger *impl.TalentRespec, account string) impl.RespecReport {
	t.Helper()
	report, err := ledger.Respec(account)
	if err != nil {
		t.Fatalf("Respec(%s): %v", account, err)
	}
	checkTalentScan(t, report.Scanned, ledger.Config().MaxScan)
	return report
}

func compactLedger(t *testing.T, ledger *impl.TalentRespec) impl.CompactReport {
	t.Helper()
	report, err := ledger.Compact()
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	checkTalentScan(t, report.Scanned, ledger.Config().MaxScan)
	return report
}

func checkTalentScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantTalentStrings(t *testing.T, what string, got, want []string) {
	t.Helper()
	if want == nil {
		if len(got) != 0 {
			t.Fatalf("%s = %v, want none", what, got)
		}
		return
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewTalentReportsEmptyState(t *testing.T) {
	ledger := impl.NewTalentRespec(testTalentConfig())
	if got := ledger.Config(); got != testTalentConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testTalentConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.NodeCount(); got != 0 {
		t.Fatalf("NodeCount() = %d, want 0", got)
	}
	if got := ledger.AccountCount(); got != 0 {
		t.Fatalf("AccountCount() = %d, want 0", got)
	}
	if got := ledger.Nodes(); len(got) != 0 {
		t.Fatalf("Nodes() = %v, want none", got)
	}
	if got := ledger.Accounts(); len(got) != 0 {
		t.Fatalf("Accounts() = %v, want none", got)
	}
	if view, ok := ledger.Node("fire-1"); ok || view.Node != "" {
		t.Fatalf("Node(fire-1) = %+v/%v, want no node", view, ok)
	}
	if view, ok := ledger.Account("u-1"); ok || view.Account != "" {
		t.Fatalf("Account(u-1) = %+v/%v, want no row", view, ok)
	}
	if view, ok := ledger.Allocation("u-1", "fire-1"); ok || view.Account != "" {
		t.Fatalf("Allocation(u-1, fire-1) = %+v/%v, want no row", view, ok)
	}
	if got := ledger.Allocations("u-1"); len(got) != 0 {
		t.Fatalf("Allocations(u-1) = %v, want none", got)
	}
	if view, ok := ledger.Pool("u-1"); ok || view.Account != "" {
		t.Fatalf("Pool(u-1) = %+v/%v, want no row", view, ok)
	}
	if got := ledger.Eligible("u-1"); len(got) != 0 {
		t.Fatalf("Eligible(u-1) = %v, want none", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastAllocate(); got != (impl.AllocateReceipt{}) {
		t.Fatalf("LastAllocate() = %+v, want zero", got)
	}
	if got := ledger.LastRespec(); got != (impl.RespecReport{}) {
		t.Fatalf("LastRespec() = %+v, want zero", got)
	}
	if got := ledger.LastCompact(); got != (impl.CompactReport{}) {
		t.Fatalf("LastCompact() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newTalent(t)
	declareTalentTree(t, ledger)
	enrollTalentAccount(t, ledger, "u-1")
	enrollTalentAccount(t, ledger, "u-2")
	before := ledger.Generation()
	tight := testTalentConfig()
	tight.MaxNodes = 3
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the node count = %v, want ErrConfig", err)
	}
	tight = testTalentConfig()
	tight.MaxAccounts = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the account count = %v, want ErrConfig", err)
	}
	tight = testTalentConfig()
	tight.MaxScan = 0
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no scan budget = %v, want ErrConfig", err)
	}
	tight = testTalentConfig()
	tight.PointCap = 0
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no point cap = %v, want ErrConfig", err)
	}
	tight = testTalentConfig()
	tight.PointCap = -1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative point cap = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testTalentConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	if got := ledger.Generation(); got != before {
		t.Fatalf("Generation() after rejected configures = %d, want %d", got, before)
	}
	wide := impl.Config{
		MaxAccounts: 7,
		MaxNodes:    7,
		PointCap:    8,
		MaxScan:     30,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if err := ledger.RegisterNode(impl.NodeSpec{Node: "earth-1", Require: "", MaxRank: 1, Cost: 1}); err != nil {
		t.Fatalf("RegisterNode(earth-1): %v", err)
	}
	enrollTalentAccount(t, ledger, "u-3")
	if got := ledger.NodeCount(); got != 5 {
		t.Fatalf("NodeCount() = %d, want 5", got)
	}
	if got := ledger.AccountCount(); got != 3 {
		t.Fatalf("AccountCount() = %d, want 3", got)
	}
	stats := ledger.Stats()
	if stats.Rejected != 5 || stats.Nodes != 5 || stats.Accounts != 3 {
		t.Fatalf("Stats() = %+v, want five nodes, three accounts and five rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterNodesAndEnrollAccounts(t *testing.T) {
	ledger := newTalent(t)
	declareTalentTree(t, ledger)
	if got := ledger.NodeCount(); got != 4 {
		t.Fatalf("NodeCount() = %d, want 4", got)
	}
	view, ok := ledger.Node("fire-1")
	if !ok || view.Node != "fire-1" || view.Require != "" || view.MaxRank != 2 || view.Cost != 1 || view.Rank != 0 || view.Holders != 0 {
		t.Fatalf("Node(fire-1) = %+v/%v, want a root node with two ranks", view, ok)
	}
	if view, ok := ledger.Node("fire-2"); !ok || view.Require != "fire-1" || view.MaxRank != 1 {
		t.Fatalf("Node(fire-2) = %+v/%v, want the chained node", view, ok)
	}
	if err := ledger.RegisterNode(impl.NodeSpec{Node: "fire-1", MaxRank: 2, Cost: 1}); !errors.Is(err, impl.ErrDuplicateNode) {
		t.Fatalf("repeated RegisterNode = %v, want ErrDuplicateNode", err)
	}
	if err := ledger.RegisterNode(impl.NodeSpec{Node: "", MaxRank: 1, Cost: 1}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterNode with an empty identifier = %v, want ErrArgument", err)
	}
	if err := ledger.RegisterNode(impl.NodeSpec{Node: "orphan", Require: "missing", MaxRank: 1, Cost: 1}); !errors.Is(err, impl.ErrUnknownNode) {
		t.Fatalf("RegisterNode with an unknown prerequisite = %v, want ErrUnknownNode", err)
	}
	if err := ledger.RegisterNode(impl.NodeSpec{Node: "flat", MaxRank: 0, Cost: 1}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterNode with no ranks = %v, want ErrArgument", err)
	}
	if err := ledger.RegisterNode(impl.NodeSpec{Node: "free", MaxRank: 1, Cost: 0}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterNode with no cost = %v, want ErrArgument", err)
	}
	if err := ledger.RegisterNode(impl.NodeSpec{Node: "earth-1", MaxRank: 1, Cost: 1}); err != nil {
		t.Fatalf("RegisterNode(earth-1): %v", err)
	}
	if err := ledger.RegisterNode(impl.NodeSpec{Node: "earth-2", MaxRank: 1, Cost: 1}); err != nil {
		t.Fatalf("RegisterNode(earth-2): %v", err)
	}
	if err := ledger.RegisterNode(impl.NodeSpec{Node: "earth-3", MaxRank: 1, Cost: 1}); !errors.Is(err, impl.ErrNodeLimit) {
		t.Fatalf("RegisterNode past the node cap = %v, want ErrNodeLimit", err)
	}
	account := enrollTalentAccount(t, ledger, "u-1")
	if account.Account != "u-1" || account.Spent != 0 || account.Nodes != 0 || account.Respecs != 0 {
		t.Fatalf("Enroll(u-1) = %+v, want an empty account", account)
	}
	if _, err := ledger.Enroll("u-1"); !errors.Is(err, impl.ErrDuplicateAccount) {
		t.Fatalf("repeated Enroll = %v, want ErrDuplicateAccount", err)
	}
	if _, err := ledger.Enroll(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Enroll with an empty identifier = %v, want ErrArgument", err)
	}
	wantTalentStrings(t, "Nodes()", ledger.Nodes(), []string{"earth-1", "earth-2", "fire-1", "fire-2", "fire-3", "frost-1"})
	wantTalentStrings(t, "Accounts()", ledger.Accounts(), []string{"u-1"})
	stats := ledger.Stats()
	if stats.Rejected != 8 || stats.Nodes != 6 || stats.Accounts != 1 {
		t.Fatalf("Stats() = %+v, want six nodes, one account and eight rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAllocateFollowsPrerequisites(t *testing.T) {
	ledger := newTalent(t)
	declareTalentTree(t, ledger)
	enrollTalentAccount(t, ledger, "u-1")
	before := ledger.Generation()
	first := allocatePoint(t, ledger, "u-1", "fire-1")
	if first.Account != "u-1" || first.Node != "fire-1" || first.Rank != 1 || first.Spent != 1 || first.Remaining != 5 || first.Cap != 6 {
		t.Fatalf("Allocate(fire-1) = %+v, want rank 1 with five points left", first)
	}
	if got := ledger.Generation(); got != before+1 {
		t.Fatalf("Generation() = %d, want %d", got, before+1)
	}
	second := allocatePoint(t, ledger, "u-1", "fire-1")
	if second.Rank != 2 || second.Spent != 2 || second.Remaining != 4 {
		t.Fatalf("Allocate(fire-1) = %+v, want rank 2 with four points left", second)
	}
	if _, err := ledger.Allocate("u-1", "fire-1"); !errors.Is(err, impl.ErrRankCap) {
		t.Fatalf("Allocate past the rank cap = %v, want ErrRankCap", err)
	}
	third := allocatePoint(t, ledger, "u-1", "fire-2")
	if third.Rank != 1 || third.Spent != 3 || third.Remaining != 3 {
		t.Fatalf("Allocate(fire-2) = %+v, want rank 1 with three points left", third)
	}
	fourth := allocatePoint(t, ledger, "u-1", "fire-3")
	if fourth.Rank != 1 || fourth.Spent != 4 || fourth.Remaining != 2 {
		t.Fatalf("Allocate(fire-3) = %+v, want rank 1 with two points left", fourth)
	}
	if view, ok := ledger.Node("fire-1"); !ok || view.Rank != 2 || view.Holders != 1 {
		t.Fatalf("Node(fire-1) = %+v/%v, want two ranks on one holder", view, ok)
	}
	if view, ok := ledger.Node("fire-2"); !ok || view.Rank != 1 || view.Holders != 1 {
		t.Fatalf("Node(fire-2) = %+v/%v, want one rank on one holder", view, ok)
	}
	if view, ok := ledger.Node("fire-3"); !ok || view.Rank != 1 || view.Holders != 1 {
		t.Fatalf("Node(fire-3) = %+v/%v, want one rank on one holder", view, ok)
	}
	if view, ok := ledger.Account("u-1"); !ok || view.Spent != 4 || view.Nodes != 3 {
		t.Fatalf("Account(u-1) = %+v/%v, want four points over three nodes", view, ok)
	}
	if view, ok := ledger.Pool("u-1"); !ok || view != (impl.PoolView{
		Account: "u-1", Cap: 6, Spent: 4, Remaining: 2, Revision: view.Revision,
	}) {
		t.Fatalf("Pool(u-1) = %+v/%v, want two points left", view, ok)
	}
	wantTalentStrings(t, "Allocations(u-1)", ledger.Allocations("u-1"), []string{"fire-1", "fire-2", "fire-3"})
	if view, ok := ledger.Allocation("u-1", "fire-2"); !ok || view.Rank != 1 || view.Cost != 1 {
		t.Fatalf("Allocation(u-1, fire-2) = %+v/%v, want one rank", view, ok)
	}
	stats := ledger.Stats()
	if stats.Allocates != 4 || stats.PointsSpent != 4 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want four allocations over four points", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAllocateAcrossAccountsUpdatesIndex(t *testing.T) {
	ledger := newTalent(t)
	declareTalentTree(t, ledger)
	enrollTalentAccount(t, ledger, "u-1")
	enrollTalentAccount(t, ledger, "u-2")
	allocatePoint(t, ledger, "u-1", "fire-1")
	allocatePoint(t, ledger, "u-1", "fire-2")
	allocatePoint(t, ledger, "u-2", "fire-1")
	if view, ok := ledger.Node("fire-1"); !ok || view.Rank != 2 || view.Holders != 2 {
		t.Fatalf("Node(fire-1) = %+v/%v, want two ranks on two holders", view, ok)
	}
	if view, ok := ledger.Node("fire-2"); !ok || view.Rank != 1 || view.Holders != 1 {
		t.Fatalf("Node(fire-2) = %+v/%v, want one rank on one holder", view, ok)
	}
	if view, ok := ledger.Pool("u-1"); !ok || view.Spent != 2 || view.Remaining != 4 {
		t.Fatalf("Pool(u-1) = %+v/%v, want two points spent", view, ok)
	}
	if view, ok := ledger.Pool("u-2"); !ok || view.Spent != 1 || view.Remaining != 5 {
		t.Fatalf("Pool(u-2) = %+v/%v, want one point spent", view, ok)
	}
	wantTalentStrings(t, "Eligible(u-1)", ledger.Eligible("u-1"), []string{"fire-1", "fire-3", "frost-1"})
	wantTalentStrings(t, "Eligible(u-2)", ledger.Eligible("u-2"), []string{"fire-1", "fire-2", "frost-1"})
	summary := ledger.Summary()
	if summary.Accounts != 2 || summary.Nodes != 4 || summary.Spent != 3 || summary.Allocations != 3 || summary.Cap != 6 {
		t.Fatalf("Summary() = %+v, want two accounts over three allocations", summary)
	}
	stats := ledger.Stats()
	if stats.Allocates != 3 || stats.Spent != 3 || stats.Allocations != 3 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want three allocations", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCompactRebuildsAllocationIndex(t *testing.T) {
	ledger := newTalent(t)
	declareTalentTree(t, ledger)
	enrollTalentAccount(t, ledger, "u-1")
	enrollTalentAccount(t, ledger, "u-2")
	allocatePoint(t, ledger, "u-1", "fire-1")
	allocatePoint(t, ledger, "u-1", "fire-2")
	allocatePoint(t, ledger, "u-2", "fire-1")
	before := ledger.Generation()
	report := compactLedger(t, ledger)
	if report.Accounts != 2 || report.Before != 3 || report.After != 3 || report.Dropped != 0 {
		t.Fatalf("Compact = %+v, want three entries kept over two accounts", report)
	}
	if got := ledger.Generation(); got != before+1 {
		t.Fatalf("Generation() = %d, want %d", got, before+1)
	}
	if view, ok := ledger.Node("fire-1"); !ok || view.Rank != 2 || view.Holders != 2 {
		t.Fatalf("Node(fire-1) after Compact = %+v/%v, want the index rebuilt unchanged", view, ok)
	}
	empty := impl.NewTalentRespec(testTalentConfig())
	clean, err := empty.Compact()
	if err != nil {
		t.Fatalf("Compact on an empty ledger: %v", err)
	}
	if clean.Scanned < 0 || clean.Scanned > testTalentConfig().MaxScan {
		t.Fatalf("Compact on an empty ledger inspected %d entries, want between 0 and %d", clean.Scanned, testTalentConfig().MaxScan)
	}
	if clean.Accounts != 0 || clean.Before != 0 || clean.After != 0 || clean.Dropped != 0 {
		t.Fatalf("Compact on an empty ledger = %+v, want zero", clean)
	}
	stats := ledger.Stats()
	if stats.Compacts != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one compaction", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRespecOnCleanAccountIsNoop(t *testing.T) {
	ledger := newTalent(t)
	declareTalentTree(t, ledger)
	enrollTalentAccount(t, ledger, "u-1")
	report := respecAccount(t, ledger, "u-1")
	if report.Account != "u-1" || report.Refunded != 0 || report.Spent != 0 || report.Remaining != 6 || report.Cap != 6 || report.Nodes != 0 {
		t.Fatalf("Respec = %+v, want nothing returned from an empty ledger", report)
	}
	if view, ok := ledger.Pool("u-1"); !ok || view.Spent != 0 || view.Remaining != 6 {
		t.Fatalf("Pool(u-1) = %+v/%v, want the full pool", view, ok)
	}
	wantTalentStrings(t, "Allocations(u-1)", ledger.Allocations("u-1"), nil)
	if _, err := ledger.Respec("ghost"); !errors.Is(err, impl.ErrUnknownAccount) {
		t.Fatalf("Respec of an unknown account = %v, want ErrUnknownAccount", err)
	}
	if _, err := ledger.Respec(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Respec with an empty account = %v, want ErrArgument", err)
	}
	stats := ledger.Stats()
	if stats.Respecs != 1 || stats.PointsRefunded != 0 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want one empty respec and two rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMissingPrerequisite(t *testing.T) {
	ledger := newTalent(t)
	declareTalentTree(t, ledger)
	enrollTalentAccount(t, ledger, "u-1")
	before := ledger.Generation()
	if _, err := ledger.Allocate("u-1", "fire-2"); !errors.Is(err, impl.ErrMissingPrerequisite) {
		t.Fatalf("Allocate without the prerequisite = %v, want ErrMissingPrerequisite", err)
	}
	if _, err := ledger.Allocate("u-1", "fire-3"); !errors.Is(err, impl.ErrMissingPrerequisite) {
		t.Fatalf("Allocate without the chained prerequisite = %v, want ErrMissingPrerequisite", err)
	}
	if _, err := ledger.Allocate("", "fire-1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Allocate with an empty account = %v, want ErrArgument", err)
	}
	if _, err := ledger.Allocate("u-1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Allocate with an empty node = %v, want ErrArgument", err)
	}
	if _, err := ledger.Allocate("ghost", "fire-1"); !errors.Is(err, impl.ErrUnknownAccount) {
		t.Fatalf("Allocate for an unknown account = %v, want ErrUnknownAccount", err)
	}
	if _, err := ledger.Allocate("u-1", "ghost"); !errors.Is(err, impl.ErrUnknownNode) {
		t.Fatalf("Allocate for an unknown node = %v, want ErrUnknownNode", err)
	}
	if view, ok := ledger.Pool("u-1"); !ok || view.Spent != 0 || view.Remaining != 6 {
		t.Fatalf("Pool(u-1) = %+v/%v, want the pool untouched by rejected allocations", view, ok)
	}
	if got := ledger.Generation(); got != before {
		t.Fatalf("Generation() = %d, want %d after rejected allocations", got, before)
	}
	if got := ledger.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectUnknownAndEmptyIdentifiers(t *testing.T) {
	ledger := newTalent(t)
	declareTalentTree(t, ledger)
	enrollTalentAccount(t, ledger, "u-1")
	if view, ok := ledger.Allocation("ghost", "fire-1"); ok || view.Account != "" {
		t.Fatalf("Allocation(ghost, fire-1) = %+v/%v, want no row", view, ok)
	}
	if view, ok := ledger.Allocation("u-1", "ghost"); ok || view.Node != "" {
		t.Fatalf("Allocation(u-1, ghost) = %+v/%v, want no row", view, ok)
	}
	if got := ledger.Allocations("ghost"); len(got) != 0 {
		t.Fatalf("Allocations(ghost) = %v, want none", got)
	}
	if view, ok := ledger.Pool("ghost"); ok || view.Account != "" {
		t.Fatalf("Pool(ghost) = %+v/%v, want no row", view, ok)
	}
	if got := ledger.Eligible("ghost"); len(got) != 0 {
		t.Fatalf("Eligible(ghost) = %v, want none", got)
	}
	if view, ok := ledger.Node("ghost"); ok || view.Node != "" {
		t.Fatalf("Node(ghost) = %+v/%v, want no node", view, ok)
	}
	if view, ok := ledger.Account("ghost"); ok || view.Account != "" {
		t.Fatalf("Account(ghost) = %+v/%v, want no row", view, ok)
	}
	if got := ledger.Eligible("u-1"); !slices.Equal(got, []string{"fire-1", "frost-1"}) {
		t.Fatalf("Eligible(u-1) = %v, want the two root nodes", got)
	}
	if got := ledger.Stats().Rejected; got != 0 {
		t.Fatalf("Stats().Rejected = %d, want reads to stay silent", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectRankCapAndPointPool(t *testing.T) {
	ledger := newTalent(t)
	declareTalentTree(t, ledger)
	if err := ledger.RegisterNode(impl.NodeSpec{Node: "arc-1", Require: "", MaxRank: 1, Cost: 1}); err != nil {
		t.Fatalf("RegisterNode(arc-1): %v", err)
	}
	enrollTalentAccount(t, ledger, "u-1")
	allocatePoint(t, ledger, "u-1", "fire-1")
	allocatePoint(t, ledger, "u-1", "fire-1")
	allocatePoint(t, ledger, "u-1", "fire-2")
	allocatePoint(t, ledger, "u-1", "fire-3")
	allocatePoint(t, ledger, "u-1", "fire-3")
	allocatePoint(t, ledger, "u-1", "frost-1")
	if view, ok := ledger.Pool("u-1"); !ok || view.Spent != 6 || view.Remaining != 0 {
		t.Fatalf("Pool(u-1) = %+v/%v, want the whole pool spent", view, ok)
	}
	if _, err := ledger.Allocate("u-1", "arc-1"); !errors.Is(err, impl.ErrNoPoints) {
		t.Fatalf("Allocate without points = %v, want ErrNoPoints", err)
	}
	if _, err := ledger.Allocate("u-1", "fire-1"); !errors.Is(err, impl.ErrRankCap) {
		t.Fatalf("Allocate past the rank cap = %v, want ErrRankCap", err)
	}
	if view, ok := ledger.Node("arc-1"); !ok || view.Rank != 0 || view.Holders != 0 {
		t.Fatalf("Node(arc-1) = %+v/%v, want no rank after the rejections", view, ok)
	}
	if got := ledger.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPoolAndNodeCaps(t *testing.T) {
	cfg := impl.Config{
		MaxAccounts: 2,
		MaxNodes:    2,
		PointCap:    2,
		MaxScan:     8,
	}
	ledger := impl.NewTalentRespec(cfg)
	if err := ledger.RegisterNode(impl.NodeSpec{Node: "n-1", Require: "", MaxRank: 3, Cost: 1}); err != nil {
		t.Fatalf("RegisterNode(n-1): %v", err)
	}
	if err := ledger.RegisterNode(impl.NodeSpec{Node: "n-2", Require: "", MaxRank: 1, Cost: 1}); err != nil {
		t.Fatalf("RegisterNode(n-2): %v", err)
	}
	if err := ledger.RegisterNode(impl.NodeSpec{Node: "n-3", Require: "", MaxRank: 1, Cost: 1}); !errors.Is(err, impl.ErrNodeLimit) {
		t.Fatalf("RegisterNode past the node cap = %v, want ErrNodeLimit", err)
	}
	enrollTalentAccount(t, ledger, "a-1")
	enrollTalentAccount(t, ledger, "a-2")
	if _, err := ledger.Enroll("a-3"); !errors.Is(err, impl.ErrAccountLimit) {
		t.Fatalf("Enroll past the account cap = %v, want ErrAccountLimit", err)
	}
	allocatePoint(t, ledger, "a-1", "n-1")
	allocatePoint(t, ledger, "a-1", "n-1")
	if _, err := ledger.Allocate("a-1", "n-2"); !errors.Is(err, impl.ErrNoPoints) {
		t.Fatalf("Allocate past the point cap = %v, want ErrNoPoints", err)
	}
	allocatePoint(t, ledger, "a-2", "n-1")
	if view, ok := ledger.Pool("a-1"); !ok || view.Spent != 2 || view.Remaining != 0 {
		t.Fatalf("Pool(a-1) = %+v/%v, want the pool exhausted", view, ok)
	}
	if view, ok := ledger.Pool("a-2"); !ok || view.Spent != 1 || view.Remaining != 1 {
		t.Fatalf("Pool(a-2) = %+v/%v, want one point spent", view, ok)
	}
	if view, ok := ledger.Node("n-1"); !ok || view.Rank != 3 || view.Holders != 2 {
		t.Fatalf("Node(n-1) = %+v/%v, want three ranks over two holders", view, ok)
	}
	stats := ledger.Stats()
	if stats.Rejected != 3 || stats.Allocates != 3 {
		t.Fatalf("Stats() = %+v, want three allocations and three rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanBudgetOnAllocationIndex(t *testing.T) {
	ledger := impl.NewTalentRespec(impl.Config{
		MaxAccounts: 6,
		MaxNodes:    6,
		PointCap:    6,
		MaxScan:     16,
	})
	declareTalentTree(t, ledger)
	accounts := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	for _, account := range accounts {
		enrollTalentAccount(t, ledger, account)
	}
	for _, account := range accounts {
		allocatePoint(t, ledger, account, "fire-1")
		allocatePoint(t, ledger, account, "fire-2")
		allocatePoint(t, ledger, account, "fire-3")
	}
	if got := ledger.Stats().Scanned; got < 1 || got > 16 {
		t.Fatalf("Stats().Scanned = %d, want between 1 and 16", got)
	}
	if view, ok := ledger.Node("fire-1"); !ok || view.Rank != 6 || view.Holders != 6 {
		t.Fatalf("Node(fire-1) = %+v/%v, want six ranks on six holders", view, ok)
	}
	if view, ok := ledger.Pool("p5"); !ok || view.Spent != 3 || view.Remaining != 3 {
		t.Fatalf("Pool(p5) = %+v/%v, want three points spent", view, ok)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsAllocation(t *testing.T) {
	source := newTalent(t)
	declareTalentTree(t, source)
	enrollTalentAccount(t, source, "u-1")
	enrollTalentAccount(t, source, "u-2")
	allocatePoint(t, source, "u-1", "fire-1")
	allocatePoint(t, source, "u-1", "fire-2")
	allocatePoint(t, source, "u-2", "fire-1")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewTalentRespec(impl.Config{
		MaxAccounts: 9,
		MaxNodes:    9,
		PointCap:    9,
		MaxScan:     40,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testTalentConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != source.Generation() {
		t.Fatalf("Generation() after restore = %d, want %d", got, source.Generation())
	}
	if view, ok := fresh.Pool("u-1"); !ok || view.Spent != 2 || view.Remaining != 4 || view.Cap != 6 {
		t.Fatalf("Pool(u-1) after restore = %+v/%v, want two points spent", view, ok)
	}
	if view, ok := fresh.Pool("u-2"); !ok || view.Spent != 1 || view.Remaining != 5 {
		t.Fatalf("Pool(u-2) after restore = %+v/%v, want one point spent", view, ok)
	}
	if view, ok := fresh.Node("fire-1"); !ok || view.Rank != 2 || view.Holders != 2 {
		t.Fatalf("Node(fire-1) after restore = %+v/%v, want the aggregate index", view, ok)
	}
	if view, ok := fresh.Node("fire-2"); !ok || view.Rank != 1 || view.Holders != 1 {
		t.Fatalf("Node(fire-2) after restore = %+v/%v, want the chained rank", view, ok)
	}
	wantTalentStrings(t, "Allocations(u-1) after restore", fresh.Allocations("u-1"), []string{"fire-1", "fire-2"})
	wantTalentStrings(t, "Eligible(u-2) after restore", fresh.Eligible("u-2"), []string{"fire-1", "fire-2", "frost-1"})
	next := allocatePoint(t, fresh, "u-1", "fire-3")
	if next.Rank != 1 || next.Spent != 3 || next.Remaining != 3 {
		t.Fatalf("Allocate after restore = %+v, want rank 1 with three points left", next)
	}
	if view, ok := fresh.Node("fire-3"); !ok || view.Rank != 1 || view.Holders != 1 {
		t.Fatalf("Node(fire-3) after restore and allocation = %+v/%v, want one rank", view, ok)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayloads(t *testing.T) {
	ledger := newTalent(t)
	declareTalentTree(t, ledger)
	enrollTalentAccount(t, ledger, "u-1")
	allocatePoint(t, ledger, "u-1", "fire-1")
	allocatePoint(t, ledger, "u-1", "fire-2")
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	before := ledger.Generation()
	for i, payload := range [][]byte{nil, []byte("not-a-talent-snapshot"), data[:len(data)/2]} {
		if err := ledger.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := ledger.Generation(); got != before {
			t.Fatalf("Generation() after rejected payload %d = %d, want %d", i, got, before)
		}
		if view, ok := ledger.Pool("u-1"); !ok || view.Spent != 2 || view.Remaining != 4 {
			t.Fatalf("Pool(u-1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
		if got := ledger.Stats().Restores; got != 0 {
			t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
		}
	}
	if err := ledger.Restore(data); err != nil {
		t.Fatalf("Restore of the self-produced payload: %v", err)
	}
	if got := ledger.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if view, ok := ledger.Node("fire-2"); !ok || view.Rank != 1 || view.Holders != 1 {
		t.Fatalf("Node(fire-2) after restore = %+v/%v, want the chained rank", view, ok)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelAllocatesOnDistinctKeys(t *testing.T) {
	ledger := impl.NewTalentRespec(impl.Config{
		MaxAccounts: 6,
		MaxNodes:    6,
		PointCap:    6,
		MaxScan:     16,
	})
	declareTalentTree(t, ledger)
	accounts := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	for _, account := range accounts {
		enrollTalentAccount(t, ledger, account)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(accounts)*2)
	for _, account := range accounts {
		wg.Add(2)
		go func(account string) {
			defer wg.Done()
			if _, err := ledger.Allocate(account, "fire-1"); err != nil {
				failures <- err
			}
		}(account)
		go func(account string) {
			defer wg.Done()
			if _, err := ledger.Allocate(account, "frost-1"); err != nil {
				failures <- err
			}
		}(account)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel allocation: %v", err)
	}
	for _, account := range accounts {
		if view, ok := ledger.Pool(account); !ok || view.Spent != 2 || view.Remaining != 4 {
			t.Fatalf("Pool(%s) = %+v/%v, want two points spent", account, view, ok)
		}
		wantTalentStrings(t, "Allocations("+account+")", ledger.Allocations(account), []string{"fire-1", "frost-1"})
	}
	if view, ok := ledger.Node("fire-1"); !ok || view.Rank != 6 || view.Holders != 6 {
		t.Fatalf("Node(fire-1) = %+v/%v, want six ranks on six holders", view, ok)
	}
	if view, ok := ledger.Node("frost-1"); !ok || view.Rank != 6 || view.Holders != 6 {
		t.Fatalf("Node(frost-1) = %+v/%v, want six ranks on six holders", view, ok)
	}
	stats := ledger.Stats()
	if stats.Allocates != 12 || stats.Rejected != 0 || stats.Spent != 12 {
		t.Fatalf("Stats() = %+v, want twelve parallel allocations", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
