package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-acl-compiled-index"
)

func testConfig() impl.Config {
	return impl.Config{
		MaxRules:     24,
		MaxPrefixes:  16,
		CompactBatch: 2,
		MaxScan:      16,
	}
}

func newIndex(t *testing.T) *impl.ACLCompiledIndex {
	t.Helper()
	return impl.NewACLCompiledIndex(testConfig())
}

func mustSet(t *testing.T, index *impl.ACLCompiledIndex, number int32, source, action string) impl.RuleView {
	t.Helper()
	view, err := index.SetRule(impl.RuleSpec{Number: number, Source: source, Action: action})
	if err != nil {
		t.Fatalf("SetRule(%d, %s, %s): %v", number, source, action, err)
	}
	return view
}

func mustCompile(t *testing.T, index *impl.ACLCompiledIndex) impl.CompileReport {
	t.Helper()
	report, err := index.Compile()
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	checkScanned(t, report.Scanned, index.Config().MaxScan)
	return report
}

func mustMatch(t *testing.T, index *impl.ACLCompiledIndex, source string) impl.MatchReceipt {
	t.Helper()
	receipt, err := index.Match(source)
	if err != nil {
		t.Fatalf("Match(%s): %v", source, err)
	}
	checkScanned(t, receipt.Scanned, index.Config().MaxScan)
	return receipt
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantNumbers(t *testing.T, what string, got, want []int32) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func wantNames(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewIndexReportsEmptyState(t *testing.T) {
	index := impl.NewACLCompiledIndex(testConfig())
	if got := index.Config(); got != testConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testConfig())
	}
	if got := index.RuleVersion(); got != 0 {
		t.Fatalf("RuleVersion() = %d, want 0", got)
	}
	if got := index.CompiledVersion(); got != 0 {
		t.Fatalf("CompiledVersion() = %d, want 0", got)
	}
	if got := index.RuleCount(); got != 0 {
		t.Fatalf("RuleCount() = %d, want 0", got)
	}
	if got := index.Rules(); len(got) != 0 {
		t.Fatalf("Rules() = %+v, want none", got)
	}
	if got := index.RuleNumbers(); len(got) != 0 {
		t.Fatalf("RuleNumbers() = %v, want none", got)
	}
	if got := index.Prefixes(); len(got) != 0 {
		t.Fatalf("Prefixes() = %v, want none", got)
	}
	if got := index.Dirty(); got {
		t.Fatalf("Dirty() = true, want false")
	}
	if view, ok := index.Rule(1); ok || view.Number != 0 {
		t.Fatalf("Rule(1) = %+v/%v, want an unknown rule", view, ok)
	}
	if got := index.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want the zero shape", got)
	}
	if got := index.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := index.LastCompile(); got != (impl.CompileReport{}) {
		t.Fatalf("LastCompile() = %+v, want zero", got)
	}
	if got := index.LastMatch(); got != (impl.MatchReceipt{}) {
		t.Fatalf("LastMatch() = %+v, want zero", got)
	}
	if got := index.LastCompact(); got != (impl.CompactReport{}) {
		t.Fatalf("LastCompact() = %+v, want zero", got)
	}
	if err := index.Validate(); err != nil {
		t.Fatalf("Validate() on an empty index: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	index := newIndex(t)
	mustSet(t, index, 1, "10.", "allow")
	mustSet(t, index, 2, "192.", "deny")
	rejections := 0
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MaxRules = 0 },
		func(c *impl.Config) { c.MaxPrefixes = 0 },
		func(c *impl.Config) { c.CompactBatch = 0 },
		func(c *impl.Config) { c.MaxScan = -1 },
	} {
		bad := testConfig()
		patch(&bad)
		if err := index.Configure(bad); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", bad, err)
		}
		rejections++
	}
	if got := index.Config(); got != testConfig() {
		t.Fatalf("Config() after rejected bounds = %+v, want the original", got)
	}
	if got := index.RuleVersion(); got != 2 {
		t.Fatalf("RuleVersion() = %d, want rejected bounds to leave it at 2", got)
	}
	if got := index.Stats().Rejected; got != int64(rejections) {
		t.Fatalf("Stats().Rejected = %d, want %d", got, rejections)
	}
	if err := index.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureAcceptsWiderBounds(t *testing.T) {
	index := newIndex(t)
	wide := impl.Config{
		MaxRules:     48,
		MaxPrefixes:  24,
		CompactBatch: 4,
		MaxScan:      32,
	}
	if err := index.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := index.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	for i := 1; i <= 10; i++ {
		mustSet(t, index, int32(i), fmt.Sprintf("10.0.%d.", i-1), "allow")
	}
	if got := index.RuleCount(); got != 10 {
		t.Fatalf("RuleCount() = %d, want 10", got)
	}
	report := mustCompile(t, index)
	if report.Version != 10 || report.Rules != 10 || report.Buckets != 1 {
		t.Fatalf("Compile() = %+v, want ten rules in one bucket", report)
	}
	if got := index.RuleVersion(); got != 10 {
		t.Fatalf("RuleVersion() = %d, want 10", got)
	}
	if err := index.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSetRulesCompileAndMatch(t *testing.T) {
	index := newIndex(t)
	first := mustSet(t, index, 1, "10.2.", "allow")
	if first != (impl.RuleView{Number: 1, Source: "10.2.", Action: "allow", Version: 1, Revision: 1}) {
		t.Fatalf("SetRule(1) = %+v, want the first rule", first)
	}
	mustSet(t, index, 2, "10.1.", "deny")
	mustSet(t, index, 3, "192.168.", "allow")
	if !index.Dirty() {
		t.Fatalf("Dirty() = false, want the table ahead of the index")
	}
	report := mustCompile(t, index)
	report.Scanned = 0
	if report != (impl.CompileReport{Version: 3, Rules: 3, Buckets: 2, Revision: 4}) {
		t.Fatalf("Compile() = %+v, want three rules in two buckets at revision 4", report)
	}
	if index.Dirty() {
		t.Fatalf("Dirty() = true after a compile, want false")
	}
	if got := index.CompiledVersion(); got != 3 {
		t.Fatalf("CompiledVersion() = %d, want 3", got)
	}
	firstMatch := mustMatch(t, index, "10.1.2.3")
	firstMatch.Scanned = 0
	if firstMatch != (impl.MatchReceipt{Source: "10.1.2.3", Number: 2, Action: "deny", Version: 3, Candidates: 2, Revision: 4}) {
		t.Fatalf("Match(10.1.2.3) = %+v, want the second rule", firstMatch)
	}
	second := mustMatch(t, index, "10.2.0.1")
	if second.Number != 1 || second.Action != "allow" || second.Candidates != 2 {
		t.Fatalf("Match(10.2.0.1) = %+v, want the first rule", second)
	}
	third := mustMatch(t, index, "192.168.1.1")
	if third.Number != 3 || third.Action != "allow" || third.Candidates != 1 {
		t.Fatalf("Match(192.168.1.1) = %+v, want the third rule", third)
	}
	wantNames(t, "Prefixes()", index.Prefixes(), []string{"10", "192"})
	wantNumbers(t, "RuleNumbers()", index.RuleNumbers(), []int32{1, 2, 3})
	stats := index.Stats()
	if stats.Sets != 3 || stats.Compiles != 1 || stats.Matches != 3 || stats.Rules != 3 || stats.Buckets != 2 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want three sets, one compile and three matches", stats)
	}
	if got := index.Summary(); got != (impl.Summary{Rules: 3, Version: 3, Compiled: 3, Buckets: 2, Dirty: false, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want the compiled shape", got)
	}
	if err := index.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestUpdateRuleThenRecompile(t *testing.T) {
	index := newIndex(t)
	mustSet(t, index, 1, "10.2.", "allow")
	mustSet(t, index, 2, "10.1.", "deny")
	mustSet(t, index, 3, "192.168.", "allow")
	mustCompile(t, index)
	if got := mustMatch(t, index, "10.1.2.3"); got.Number != 2 || got.Action != "deny" {
		t.Fatalf("Match before the update = %+v, want the deny rule", got)
	}
	updated := mustSet(t, index, 2, "10.1.", "allow")
	if updated != (impl.RuleView{Number: 2, Source: "10.1.", Action: "allow", Version: 4, Revision: 5}) {
		t.Fatalf("SetRule(2) = %+v, want the updated rule at revision 5", updated)
	}
	if !index.Dirty() || index.CompiledVersion() != 3 {
		t.Fatalf("index state after the update = dirty %v compiled %d, want the index behind", index.Dirty(), index.CompiledVersion())
	}
	report := mustCompile(t, index)
	report.Scanned = 0
	if report != (impl.CompileReport{Version: 4, Rules: 3, Buckets: 2, Revision: 6}) {
		t.Fatalf("Compile() = %+v, want the fourth version", report)
	}
	after := mustMatch(t, index, "10.1.2.3")
	after.Scanned = 0
	if after != (impl.MatchReceipt{Source: "10.1.2.3", Number: 2, Action: "allow", Version: 4, Candidates: 2, Revision: 6}) {
		t.Fatalf("Match after the recompile = %+v, want the updated verdict", after)
	}
	if got := index.Stats().Sets; got != 4 {
		t.Fatalf("Stats().Sets = %d, want 4", got)
	}
	if err := index.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRemoveRuleThenRecompile(t *testing.T) {
	index := newIndex(t)
	mustSet(t, index, 1, "10.2.", "allow")
	mustSet(t, index, 2, "10.1.", "deny")
	mustSet(t, index, 3, "192.168.", "allow")
	mustCompile(t, index)
	if err := index.RemoveRule(3); err != nil {
		t.Fatalf("RemoveRule(3): %v", err)
	}
	report := mustCompile(t, index)
	report.Scanned = 0
	if report != (impl.CompileReport{Version: 4, Rules: 2, Buckets: 1, Revision: 6}) {
		t.Fatalf("Compile() after the removal = %+v, want two rules in one bucket", report)
	}
	if view, ok := index.Rule(3); ok || view.Number != 0 {
		t.Fatalf("Rule(3) = %+v/%v, want the removed rule to be gone", view, ok)
	}
	if _, err := index.Match("192.168.1.1"); !errors.Is(err, impl.ErrNoMatch) {
		t.Fatalf("Match after the removal = %v, want ErrNoMatch", err)
	}
	if got := mustMatch(t, index, "10.1.2.3"); got.Number != 2 || got.Candidates != 2 {
		t.Fatalf("Match(10.1.2.3) = %+v, want the second rule", got)
	}
	stats := index.Stats()
	if stats.Removes != 1 || stats.Misses != 1 || stats.Rejected != 1 || stats.Rules != 2 {
		t.Fatalf("Stats() = %+v, want one removal and one miss", stats)
	}
	if err := index.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCompactDropsShadowedEntries(t *testing.T) {
	index := newIndex(t)
	mustSet(t, index, 1, "10.", "allow")
	mustSet(t, index, 2, "10.1.", "allow")
	mustSet(t, index, 3, "10.1.", "deny")
	mustCompile(t, index)
	first, err := index.Compact()
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	checkScanned(t, first.Scanned, testConfig().MaxScan)
	first.Scanned = 0
	if first != (impl.CompactReport{Rules: 3, Dropped: 1, Buckets: 1, Revision: 5}) {
		t.Fatalf("Compact() = %+v, want one shadowed entry dropped", first)
	}
	second, err := index.Compact()
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	second.Scanned = 0
	if second != (impl.CompactReport{Rules: 3, Dropped: 0, Buckets: 1, Revision: 5}) {
		t.Fatalf("Compact() again = %+v, want no further work", second)
	}
	receipt := mustMatch(t, index, "10.2.0.1")
	if receipt.Number != 1 || receipt.Action != "allow" || receipt.Candidates != 2 {
		t.Fatalf("Match(10.2.0.1) = %+v, want the covering rule", receipt)
	}
	if got := index.Stats().Compacts; got != 2 {
		t.Fatalf("Stats().Compacts = %d, want 2", got)
	}
	if err := index.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedRules(t *testing.T) {
	index := newIndex(t)
	if _, err := index.SetRule(impl.RuleSpec{Number: 0, Source: "10.", Action: "allow"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SetRule with number zero = %v, want ErrArgument", err)
	}
	if _, err := index.SetRule(impl.RuleSpec{Number: 1, Source: "", Action: "allow"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SetRule with an empty source = %v, want ErrArgument", err)
	}
	if _, err := index.SetRule(impl.RuleSpec{Number: 1, Source: "10.", Action: "drop"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SetRule with an unknown action = %v, want ErrArgument", err)
	}
	if err := index.RemoveRule(9); !errors.Is(err, impl.ErrUnknownRule) {
		t.Fatalf("RemoveRule for an unknown rule = %v, want ErrUnknownRule", err)
	}
	if got := index.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if got := index.RuleVersion(); got != 0 {
		t.Fatalf("RuleVersion() = %d, want rejected writes to leave it at 0", got)
	}
	if err := index.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedMatches(t *testing.T) {
	index := newIndex(t)
	mustSet(t, index, 1, "10.", "allow")
	mustCompile(t, index)
	if _, err := index.Match(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Match with an empty source = %v, want ErrArgument", err)
	}
	if _, err := index.Match("172.16.0.1"); !errors.Is(err, impl.ErrNoMatch) {
		t.Fatalf("Match without a covering rule = %v, want ErrNoMatch", err)
	}
	stats := index.Stats()
	if stats.Matches != 0 || stats.Misses != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want one miss and two rejections", stats)
	}
	if got := index.RuleVersion(); got != 1 {
		t.Fatalf("RuleVersion() = %d, want the failed matches to leave it at 1", got)
	}
	if err := index.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRuleTableQuota(t *testing.T) {
	cfg := impl.Config{
		MaxRules:     2,
		MaxPrefixes:  8,
		CompactBatch: 2,
		MaxScan:      16,
	}
	index := impl.NewACLCompiledIndex(cfg)
	mustSet(t, index, 1, "10.", "allow")
	mustSet(t, index, 2, "10.1.", "deny")
	if _, err := index.SetRule(impl.RuleSpec{Number: 3, Source: "192.", Action: "allow"}); !errors.Is(err, impl.ErrRuleLimit) {
		t.Fatalf("SetRule past the rule cap = %v, want ErrRuleLimit", err)
	}
	updated := mustSet(t, index, 1, "10.0.", "allow")
	if updated.Version != 3 || updated.Revision != 3 {
		t.Fatalf("SetRule(1) = %+v, want an in-place update to be accepted", updated)
	}
	if err := index.RemoveRule(9); !errors.Is(err, impl.ErrUnknownRule) {
		t.Fatalf("RemoveRule for an unknown rule = %v, want ErrUnknownRule", err)
	}
	stats := index.Stats()
	if stats.Sets != 3 || stats.Removes != 0 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want three sets and two rejections", stats)
	}
	if got := index.RuleVersion(); got != 3 {
		t.Fatalf("RuleVersion() = %d, want 3", got)
	}
	if err := index.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPrefixBudgetRejectsCompile(t *testing.T) {
	cfg := impl.Config{
		MaxRules:     8,
		MaxPrefixes:  1,
		CompactBatch: 2,
		MaxScan:      16,
	}
	index := impl.NewACLCompiledIndex(cfg)
	mustSet(t, index, 1, "10.", "allow")
	mustSet(t, index, 2, "192.", "allow")
	if _, err := index.Compile(); !errors.Is(err, impl.ErrPrefixLimit) {
		t.Fatalf("Compile past the prefix budget = %v, want ErrPrefixLimit", err)
	}
	if got := index.CompiledVersion(); got != 0 {
		t.Fatalf("CompiledVersion() = %d, want the failed compile to install nothing", got)
	}
	if !index.Dirty() {
		t.Fatalf("Dirty() = false, want the table still ahead of the index")
	}
	if err := index.RemoveRule(2); err != nil {
		t.Fatalf("RemoveRule(2): %v", err)
	}
	report := mustCompile(t, index)
	report.Scanned = 0
	if report != (impl.CompileReport{Version: 3, Rules: 1, Buckets: 1, Revision: 4}) {
		t.Fatalf("Compile() after the removal = %+v, want one bucket", report)
	}
	if got := mustMatch(t, index, "10.9.9.9"); got.Number != 1 || got.Candidates != 1 {
		t.Fatalf("Match(10.9.9.9) = %+v, want the remaining rule", got)
	}
	if got := index.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := index.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCompactRespectsBatch(t *testing.T) {
	cfg := impl.Config{
		MaxRules:     8,
		MaxPrefixes:  8,
		CompactBatch: 1,
		MaxScan:      16,
	}
	index := impl.NewACLCompiledIndex(cfg)
	mustSet(t, index, 1, "10.", "allow")
	mustSet(t, index, 2, "10.1.", "allow")
	mustSet(t, index, 3, "10.1.2.", "allow")
	mustCompile(t, index)
	first, err := index.Compact()
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	first.Scanned = 0
	if first != (impl.CompactReport{Rules: 3, Dropped: 1, Buckets: 1, Revision: 5}) {
		t.Fatalf("Compact() = %+v, want one entry per pass", first)
	}
	second, err := index.Compact()
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	second.Scanned = 0
	if second != (impl.CompactReport{Rules: 3, Dropped: 1, Buckets: 1, Revision: 6}) {
		t.Fatalf("Compact() again = %+v, want the next entry dropped", second)
	}
	third, err := index.Compact()
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	third.Scanned = 0
	if third != (impl.CompactReport{Rules: 3, Dropped: 0, Buckets: 1, Revision: 6}) {
		t.Fatalf("Compact() without work = %+v, want the revision untouched", third)
	}
	if got := index.Stats().Compacts; got != 3 {
		t.Fatalf("Stats().Compacts = %d, want 3", got)
	}
	if err := index.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestOperationScanBudget(t *testing.T) {
	index := newIndex(t)
	for i := 1; i <= 10; i++ {
		mustSet(t, index, int32(i), fmt.Sprintf("10.0.%d.", i-1), "allow")
	}
	report := mustCompile(t, index)
	if report.Scanned < 1 || report.Scanned > 10 {
		t.Fatalf("Compile().Scanned = %d, want between 1 and 10", report.Scanned)
	}
	receipt := mustMatch(t, index, "10.0.5.1")
	if receipt.Number != 6 || receipt.Candidates != 10 || receipt.Scanned != 10 {
		t.Fatalf("Match(10.0.5.1) = %+v, want the sixth rule among ten candidates", receipt)
	}
	compact, err := index.Compact()
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	checkScanned(t, compact.Scanned, index.Config().MaxScan)
	if got := index.Stats().Scanned; got < 1 || got > index.Config().MaxScan {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", got, index.Config().MaxScan)
	}
	if err := index.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsRules(t *testing.T) {
	source := newIndex(t)
	mustSet(t, source, 1, "10.2.", "allow")
	mustSet(t, source, 2, "10.1.", "deny")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewACLCompiledIndex(impl.Config{
		MaxRules:     32,
		MaxPrefixes:  8,
		CompactBatch: 3,
		MaxScan:      40,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.RuleVersion(); got != 2 {
		t.Fatalf("RuleVersion() after restore = %d, want 2", got)
	}
	if got := fresh.CompiledVersion(); got != 0 {
		t.Fatalf("CompiledVersion() after restore = %d, want 0", got)
	}
	if !fresh.Dirty() {
		t.Fatalf("Dirty() after restore = false, want the table ahead of the index")
	}
	if view, ok := fresh.Rule(2); !ok || view != (impl.RuleView{Number: 2, Source: "10.1.", Action: "deny", Version: 2, Revision: 2}) {
		t.Fatalf("Rule(2) after restore = %+v/%v, want the snapshot rule", view, ok)
	}
	wantNumbers(t, "RuleNumbers() after restore", fresh.RuleNumbers(), []int32{1, 2})
	if got := fresh.Prefixes(); len(got) != 0 {
		t.Fatalf("Prefixes() after restore = %v, want none before a compile", got)
	}
	if got := fresh.Summary(); got != (impl.Summary{Rules: 2, Version: 2, Compiled: 0, Buckets: 0, Dirty: true, Revision: 2}) {
		t.Fatalf("Summary() after restore = %+v, want the snapshot shape", got)
	}
	report := mustCompile(t, fresh)
	report.Scanned = 0
	if report != (impl.CompileReport{Version: 2, Rules: 2, Buckets: 1, Revision: 3}) {
		t.Fatalf("Compile() after restore = %+v, want the restored rules indexed", report)
	}
	if got := mustMatch(t, fresh, "10.1.2.3"); got.Number != 2 || got.Action != "deny" {
		t.Fatalf("Match() after restore = %+v, want the restored verdict", got)
	}
	for i, payload := range [][]byte{nil, []byte("not-an-acl-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := fresh.Rule(1); !ok || view.Version != 1 {
			t.Fatalf("Rule(1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := fresh.RuleVersion(); got != 2 {
		t.Fatalf("RuleVersion() = %d, want rejected payloads to leave it at 2", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelMatchesOnDistinctSources(t *testing.T) {
	index := newIndex(t)
	mustSet(t, index, 1, "10.1.", "allow")
	mustSet(t, index, 2, "10.2.", "deny")
	mustSet(t, index, 3, "10.3.", "allow")
	mustSet(t, index, 4, "10.4.", "deny")
	mustCompile(t, index)
	type job struct {
		source string
		number int32
	}
	jobs := []job{
		{"10.1.0.1", 1},
		{"10.2.0.1", 2},
		{"10.3.0.1", 3},
		{"10.4.0.1", 4},
		{"10.1.9.9", 1},
		{"10.2.9.9", 2},
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(jobs))
	for _, item := range jobs {
		wg.Add(1)
		go func(source string, number int32) {
			defer wg.Done()
			receipt, err := index.Match(source)
			if err != nil {
				failures <- err
				return
			}
			if receipt.Number != number {
				failures <- fmt.Errorf("Match(%s) = %d, want %d", source, receipt.Number, number)
			}
		}(item.source, item.number)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel match: %v", err)
	}
	stats := index.Stats()
	if stats.Matches != 6 || stats.Rejected != 0 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want six parallel matches at revision 5", stats)
	}
	if got := index.RuleVersion(); got != 4 {
		t.Fatalf("RuleVersion() = %d, want 4", got)
	}
	if err := index.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
