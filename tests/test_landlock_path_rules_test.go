package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-landlock-path-rules"
)

func testGuardConfig() impl.GuardConfig {
	return impl.GuardConfig{
		MaxRulesets:        8,
		MaxRulesPerRuleset: 8,
		MaxLayersPerDomain: 4,
		MaxComparisons:     8,
	}
}

func newTestGuard(t *testing.T) *impl.PathRuleGuard {
	t.Helper()
	return impl.NewPathRuleGuard(testGuardConfig())
}

func addTestRuleset(t *testing.T, g *impl.PathRuleGuard, id string, handled ...string) impl.Ruleset {
	t.Helper()
	ruleset, err := g.AddRuleset(id, handled)
	if err != nil {
		t.Fatalf("AddRuleset(%q) failed: %v", id, err)
	}
	return ruleset
}

func addTestRule(t *testing.T, g *impl.PathRuleGuard, ruleset, path string, access ...string) impl.Rule {
	t.Helper()
	rule, err := g.AddRule(ruleset, path, access)
	if err != nil {
		t.Fatalf("AddRule(%q, %q) failed: %v", ruleset, path, err)
	}
	return rule
}

func bindTestDomain(t *testing.T, g *impl.PathRuleGuard, pid int, ruleset string) impl.Domain {
	t.Helper()
	domain, err := g.BindDomain(pid, ruleset)
	if err != nil {
		t.Fatalf("BindDomain(%d, %q) failed: %v", pid, ruleset, err)
	}
	return domain
}

func TestConfigureReplacesGuardBounds(t *testing.T) {
	g := newTestGuard(t)
	next := impl.GuardConfig{
		MaxRulesets:        16,
		MaxRulesPerRuleset: 12,
		MaxLayersPerDomain: 6,
		MaxComparisons:     4,
	}
	if err := g.Configure(next); err != nil {
		t.Fatalf("Configure failed: %v", err)
	}
	if got := g.Config(); got != next {
		t.Fatalf("Config() = %+v, want %+v", got, next)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	g := newTestGuard(t)
	cases := []impl.GuardConfig{
		{MaxRulesets: 0, MaxRulesPerRuleset: 2, MaxLayersPerDomain: 2, MaxComparisons: 4},
		{MaxRulesets: 4, MaxRulesPerRuleset: 0, MaxLayersPerDomain: 2, MaxComparisons: 4},
		{MaxRulesets: 4, MaxRulesPerRuleset: 2, MaxLayersPerDomain: 0, MaxComparisons: 4},
		{MaxRulesets: 4, MaxRulesPerRuleset: 2, MaxLayersPerDomain: 2, MaxComparisons: 0},
	}
	for i, cfg := range cases {
		if err := g.Configure(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: Configure(%+v) error = %v, want ErrInvalidArgument", i, cfg, err)
		}
	}
	if got := g.Config(); got != testGuardConfig() {
		t.Fatalf("Config() = %+v, want the original bounds", got)
	}
}

func TestFreshGuardStartsEmpty(t *testing.T) {
	g := newTestGuard(t)
	if seq := g.Sequence(); seq != 1 {
		t.Fatalf("Sequence() = %d, want 1", seq)
	}
	if n := g.Rulesets(); n != 0 {
		t.Fatalf("Rulesets() = %d, want 0", n)
	}
	if n := g.Domains(); n != 0 {
		t.Fatalf("Domains() = %d, want 0", n)
	}
	stats := g.Stats()
	if stats.Rulesets != 0 || stats.Rules != 0 || stats.Domains != 0 || stats.Checks != 0 {
		t.Fatalf("Stats() = %+v, want empty counters", stats)
	}
	if _, ok := g.Ruleset("ruleset-missing"); ok {
		t.Fatalf("Ruleset of a missing id reported ok")
	}
	if _, ok := g.Domain(4242); ok {
		t.Fatalf("Domain of an unbound pid reported ok")
	}
	if err := g.CheckAccess(4242, "/etc/passwd", impl.AccessRead); err != nil {
		t.Fatalf("CheckAccess for an unbound pid = %v, want nil", err)
	}
}

func TestAddRulesetRecordsHandledAccess(t *testing.T) {
	g := newTestGuard(t)
	ruleset := addTestRuleset(t, g, "base", impl.AccessWrite, impl.AccessRead)
	if ruleset.ID != "base" || len(ruleset.Handled) != 2 || ruleset.Handled[0] != impl.AccessRead || ruleset.Handled[1] != impl.AccessWrite {
		t.Fatalf("ruleset = %+v, want base handling read and write", ruleset)
	}
	if ruleset.Rules != 0 || ruleset.Bound != 0 {
		t.Fatalf("ruleset counters = %+v, want zero", ruleset)
	}
	stored, ok := g.Ruleset("base")
	if !ok || len(stored.Handled) != 2 || stored.Handled[0] != impl.AccessRead {
		t.Fatalf("Ruleset(base) = %+v/%v, want the registered ruleset", stored, ok)
	}
	if stats := g.Stats(); stats.Rulesets != 1 {
		t.Fatalf("Stats() = %+v, want one ruleset", stats)
	}
	if _, err := g.AddRuleset("base", []string{impl.AccessRead}); !errors.Is(err, impl.ErrRulesetExists) {
		t.Fatalf("duplicate ruleset error = %v, want ErrRulesetExists", err)
	}
	if _, err := g.AddRuleset("empty", nil); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty handled set error = %v, want ErrInvalidArgument", err)
	}
	if n := g.Rulesets(); n != 1 {
		t.Fatalf("Rulesets() = %d, want 1", n)
	}
}

func TestAddRuleBindsAccess(t *testing.T) {
	g := newTestGuard(t)
	addTestRuleset(t, g, "base", impl.AccessRead, impl.AccessWrite)
	rule := addTestRule(t, g, "base", "/data", impl.AccessWrite, impl.AccessRead)
	if rule.Ruleset != "base" || rule.Path != "/data" || len(rule.Access) != 2 || rule.Access[0] != impl.AccessRead || rule.Access[1] != impl.AccessWrite {
		t.Fatalf("rule = %+v, want /data granting read and write", rule)
	}
	stored, ok := g.Rule("base", "/data")
	if !ok || stored.Path != "/data" || len(stored.Access) != 2 {
		t.Fatalf("Rule(base, /data) = %+v/%v, want the registered rule", stored, ok)
	}
	if rules := g.RulesOf("base"); len(rules) != 1 || rules[0].Path != "/data" {
		t.Fatalf("RulesOf(base) = %+v, want the /data rule", rules)
	}
	if stats := g.Stats(); stats.Rules != 1 {
		t.Fatalf("Stats() = %+v, want one rule", stats)
	}
	if _, err := g.AddRule("base", "/data", []string{impl.AccessRead}); !errors.Is(err, impl.ErrRuleExists) {
		t.Fatalf("duplicate rule error = %v, want ErrRuleExists", err)
	}
	if _, err := g.AddRule("base", "/other", []string{impl.AccessExecute}); !errors.Is(err, impl.ErrRuleNotHandled) {
		t.Fatalf("unhandled access error = %v, want ErrRuleNotHandled", err)
	}
	if _, err := g.AddRule("base", "", []string{impl.AccessRead}); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty path error = %v, want ErrInvalidArgument", err)
	}
	if stats := g.Stats(); stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want two rejections", stats)
	}
}

func TestBindDomainAndCheckAccess(t *testing.T) {
	g := newTestGuard(t)
	addTestRuleset(t, g, "base", impl.AccessRead, impl.AccessWrite)
	addTestRule(t, g, "base", "/data", impl.AccessRead, impl.AccessWrite)
	domain := bindTestDomain(t, g, 1001, "base")
	if domain.PID != 1001 || len(domain.Layers) != 1 || domain.Layers[0] != "base" || domain.State != impl.DomainConfined {
		t.Fatalf("domain = %+v, want pid 1001 confined by base", domain)
	}
	stored, ok := g.Domain(1001)
	if !ok || stored.PID != 1001 || stored.State != impl.DomainConfined {
		t.Fatalf("Domain(1001) = %+v/%v, want the confined domain", stored, ok)
	}
	if err := g.CheckAccess(1001, "/data/file", impl.AccessRead); err != nil {
		t.Fatalf("read under /data = %v, want nil", err)
	}
	if err := g.CheckAccess(1001, "/data/file", impl.AccessWrite); err != nil {
		t.Fatalf("write under /data = %v, want nil", err)
	}
	if err := g.CheckAccess(1001, "/etc/passwd", impl.AccessRead); !errors.Is(err, impl.ErrAccessDenied) {
		t.Fatalf("read outside /data error = %v, want ErrAccessDenied", err)
	}
	if err := g.CheckAccess(1001, "/etc/passwd", impl.AccessExecute); err != nil {
		t.Fatalf("unhandled execute = %v, want nil", err)
	}
	if err := g.CheckAccess(2002, "/etc/passwd", impl.AccessRead); err != nil {
		t.Fatalf("unbound process read = %v, want nil", err)
	}
	effective := g.EffectiveAccess(1001, "/data/file")
	if len(effective) != 2 || effective[0] != impl.AccessRead || effective[1] != impl.AccessWrite {
		t.Fatalf("EffectiveAccess(/data/file) = %v, want [read write]", effective)
	}
	if effective := g.EffectiveAccess(1001, "/etc/passwd"); len(effective) != 0 {
		t.Fatalf("EffectiveAccess(/etc/passwd) = %v, want empty", effective)
	}
	if stats := g.Stats(); stats.Domains != 1 || stats.Bound != 1 {
		t.Fatalf("Stats() = %+v, want one bound domain", stats)
	}
}

func TestStackDomainIntersectsLayers(t *testing.T) {
	g := newTestGuard(t)
	addTestRuleset(t, g, "base", impl.AccessRead)
	addTestRule(t, g, "base", "/data", impl.AccessRead)
	addTestRuleset(t, g, "strict", impl.AccessRead)
	addTestRule(t, g, "strict", "/data/secret", impl.AccessRead)
	bindTestDomain(t, g, 1001, "base")
	domain, err := g.StackDomain(1001, "strict")
	if err != nil {
		t.Fatalf("StackDomain failed: %v", err)
	}
	if len(domain.Layers) != 2 || domain.Layers[0] != "base" || domain.Layers[1] != "strict" {
		t.Fatalf("domain layers = %v, want [base strict]", domain.Layers)
	}
	if err := g.CheckAccess(1001, "/data/file", impl.AccessRead); !errors.Is(err, impl.ErrAccessDenied) {
		t.Fatalf("read outside the strict layer error = %v, want ErrAccessDenied", err)
	}
	if err := g.CheckAccess(1001, "/data/secret/file", impl.AccessRead); err != nil {
		t.Fatalf("read inside both layers = %v, want nil", err)
	}
	if effective := g.EffectiveAccess(1001, "/data/file"); len(effective) != 0 {
		t.Fatalf("EffectiveAccess(/data/file) = %v, want empty", effective)
	}
	if effective := g.EffectiveAccess(1001, "/data/secret/file"); len(effective) != 1 || effective[0] != impl.AccessRead {
		t.Fatalf("EffectiveAccess(/data/secret/file) = %v, want [read]", effective)
	}
	if _, err := g.StackDomain(1001, "strict"); !errors.Is(err, impl.ErrLayerExists) {
		t.Fatalf("duplicate stack error = %v, want ErrLayerExists", err)
	}
	if _, err := g.StackDomain(1001, "missing"); !errors.Is(err, impl.ErrRulesetNotFound) {
		t.Fatalf("unknown stack error = %v, want ErrRulesetNotFound", err)
	}
	if layers := g.LayersOf(1001); len(layers) != 2 {
		t.Fatalf("LayersOf = %v, want two layers", layers)
	}
	if stats := g.Stats(); stats.Denied != 1 {
		t.Fatalf("Stats() = %+v, want one denial", stats)
	}
}

func TestCheckAccessRejectsUnhandledAndInvalid(t *testing.T) {
	g := newTestGuard(t)
	addTestRuleset(t, g, "base", impl.AccessRead, impl.AccessWrite)
	addTestRule(t, g, "base", "/data", impl.AccessRead)
	bindTestDomain(t, g, 1001, "base")
	if err := g.CheckAccess(1001, "/data/file", impl.AccessWrite); !errors.Is(err, impl.ErrAccessDenied) {
		t.Fatalf("writer without a write rule error = %v, want ErrAccessDenied", err)
	}
	if err := g.CheckAccess(1001, "/data/file", impl.AccessExecute); err != nil {
		t.Fatalf("unhandled execute = %v, want nil", err)
	}
	if err := g.CheckAccess(1001, "/data/file", ""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty access error = %v, want ErrInvalidArgument", err)
	}
	if err := g.CheckAccess(1001, "/data/file", "bogus"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("unknown access error = %v, want ErrInvalidArgument", err)
	}
	if err := g.CheckAccess(3003, "/data/file", ""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty access on an unbound pid error = %v, want ErrInvalidArgument", err)
	}
	if stats := g.Stats(); stats.Denied != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want one denial and two rejections", stats)
	}
}

func TestRemoveRulesetRejectsBound(t *testing.T) {
	g := newTestGuard(t)
	addTestRuleset(t, g, "base", impl.AccessRead)
	addTestRule(t, g, "base", "/data", impl.AccessRead)
	bindTestDomain(t, g, 1001, "base")
	if err := g.RemoveRuleset("base"); !errors.Is(err, impl.ErrRulesetBound) {
		t.Fatalf("removal of a bound ruleset error = %v, want ErrRulesetBound", err)
	}
	if n, err := g.DetachDomain(1001); err != nil || n != 1 {
		t.Fatalf("DetachDomain = %d/%v, want 1/nil", n, err)
	}
	if err := g.RemoveRuleset("base"); err != nil {
		t.Fatalf("RemoveRuleset after detach failed: %v", err)
	}
	if _, ok := g.Ruleset("base"); ok {
		t.Fatalf("ruleset still present after removal")
	}
	if err := g.RemoveRuleset("base"); !errors.Is(err, impl.ErrRulesetNotFound) {
		t.Fatalf("second removal error = %v, want ErrRulesetNotFound", err)
	}
	if n := g.Rulesets(); n != 0 {
		t.Fatalf("Rulesets() = %d, want 0", n)
	}
	if n := g.Domains(); n != 0 {
		t.Fatalf("Domains() = %d, want 0", n)
	}
	if stats := g.Stats(); stats.Rules != 0 || stats.Bound != 0 {
		t.Fatalf("Stats() = %+v, want the rule and binding released", stats)
	}
}

func TestBindDomainRejectsDuplicatePID(t *testing.T) {
	g := newTestGuard(t)
	addTestRuleset(t, g, "base", impl.AccessRead)
	addTestRule(t, g, "base", "/data", impl.AccessRead)
	bindTestDomain(t, g, 1001, "base")
	if _, err := g.BindDomain(1001, "base"); !errors.Is(err, impl.ErrDomainExists) {
		t.Fatalf("duplicate bind error = %v, want ErrDomainExists", err)
	}
	if _, err := g.BindDomain(1002, "missing"); !errors.Is(err, impl.ErrRulesetNotFound) {
		t.Fatalf("unknown ruleset bind error = %v, want ErrRulesetNotFound", err)
	}
	if _, err := g.DetachDomain(1002); !errors.Is(err, impl.ErrDomainNotFound) {
		t.Fatalf("unknown detach error = %v, want ErrDomainNotFound", err)
	}
	if n, err := g.DetachDomain(1001); err != nil || n != 1 {
		t.Fatalf("DetachDomain = %d/%v, want 1/nil", n, err)
	}
	domain := bindTestDomain(t, g, 1001, "base")
	if len(domain.Layers) != 1 || domain.Layers[0] != "base" {
		t.Fatalf("rebound domain = %+v, want a single base layer", domain)
	}
	if n := g.Domains(); n != 1 {
		t.Fatalf("Domains() = %d, want 1", n)
	}
}

func TestLayerCapacityEnforcedAndReleased(t *testing.T) {
	cfg := testGuardConfig()
	cfg.MaxLayersPerDomain = 2
	g := impl.NewPathRuleGuard(cfg)
	for _, id := range []string{"base", "audit", "extra"} {
		addTestRuleset(t, g, id, impl.AccessRead)
		addTestRule(t, g, id, "/data", impl.AccessRead)
	}
	bindTestDomain(t, g, 1001, "base")
	if _, err := g.StackDomain(1001, "audit"); err != nil {
		t.Fatalf("StackDomain(audit) failed: %v", err)
	}
	if _, err := g.StackDomain(1001, "extra"); !errors.Is(err, impl.ErrLayerCap) {
		t.Fatalf("over layer capacity error = %v, want ErrLayerCap", err)
	}
	if layers := g.LayersOf(1001); len(layers) != 2 {
		t.Fatalf("LayersOf = %v, want two layers", layers)
	}
	if n, err := g.DetachDomain(1001); err != nil || n != 2 {
		t.Fatalf("DetachDomain = %d/%v, want 2/nil", n, err)
	}
	bindTestDomain(t, g, 1001, "base")
	domain, err := g.StackDomain(1001, "extra")
	if err != nil {
		t.Fatalf("StackDomain after release failed: %v", err)
	}
	if len(domain.Layers) != 2 || domain.Layers[1] != "extra" {
		t.Fatalf("domain layers = %v, want [base extra]", domain.Layers)
	}
}

func TestRuleCapacityEnforcedAndReleased(t *testing.T) {
	cfg := testGuardConfig()
	cfg.MaxRulesPerRuleset = 2
	g := impl.NewPathRuleGuard(cfg)
	addTestRuleset(t, g, "base", impl.AccessRead)
	addTestRule(t, g, "base", "/a", impl.AccessRead)
	addTestRule(t, g, "base", "/b", impl.AccessRead)
	if _, err := g.AddRule("base", "/c", []string{impl.AccessRead}); !errors.Is(err, impl.ErrRuleCap) {
		t.Fatalf("over rule capacity error = %v, want ErrRuleCap", err)
	}
	if rules := g.RulesOf("base"); len(rules) != 2 {
		t.Fatalf("RulesOf = %+v, want two rules", rules)
	}
	if err := g.RemoveRule("base", "/b"); err != nil {
		t.Fatalf("RemoveRule failed: %v", err)
	}
	if err := g.RemoveRule("base", "/missing"); !errors.Is(err, impl.ErrRuleNotFound) {
		t.Fatalf("unknown rule removal error = %v, want ErrRuleNotFound", err)
	}
	addTestRule(t, g, "base", "/c", impl.AccessRead)
	if rules := g.RulesOf("base"); len(rules) != 2 || rules[0].Path != "/a" || rules[1].Path != "/c" {
		t.Fatalf("RulesOf = %+v, want /a and /c", rules)
	}
	if stats := g.Stats(); stats.Rules != 2 {
		t.Fatalf("Stats() = %+v, want two rules", stats)
	}
}

func TestSnapshotCarriesRulesetsAndDomains(t *testing.T) {
	g := newTestGuard(t)
	addTestRuleset(t, g, "base", impl.AccessRead, impl.AccessWrite)
	addTestRule(t, g, "base", "/data", impl.AccessRead, impl.AccessWrite)
	addTestRuleset(t, g, "strict", impl.AccessRead)
	addTestRule(t, g, "strict", "/data/secret", impl.AccessRead)
	bindTestDomain(t, g, 1001, "base")
	if _, err := g.StackDomain(1001, "strict"); err != nil {
		t.Fatalf("StackDomain failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewPathRuleGuard(impl.GuardConfig{
		MaxRulesets:        32,
		MaxRulesPerRuleset: 16,
		MaxLayersPerDomain: 8,
		MaxComparisons:     8,
	})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Config(); got != testGuardConfig() {
		t.Fatalf("restored config = %+v, want the saved bounds", got)
	}
	base, ok := restored.Ruleset("base")
	if !ok || len(base.Handled) != 2 || base.Rules != 1 || base.Bound != 1 {
		t.Fatalf("restored ruleset = %+v/%v, want one rule bound once", base, ok)
	}
	domain, ok := restored.Domain(1001)
	if !ok || len(domain.Layers) != 2 || domain.Layers[0] != "base" || domain.Layers[1] != "strict" {
		t.Fatalf("restored domain = %+v/%v, want [base strict]", domain, ok)
	}
	if err := restored.CheckAccess(1001, "/data/secret/file", impl.AccessRead); err != nil {
		t.Fatalf("read inside both layers after restore = %v, want nil", err)
	}
	if err := restored.CheckAccess(1001, "/data/file", impl.AccessRead); !errors.Is(err, impl.ErrAccessDenied) {
		t.Fatalf("read outside strict after restore error = %v, want ErrAccessDenied", err)
	}
	addTestRuleset(t, restored, "extra", impl.AccessRead)
	addTestRule(t, restored, "extra", "/data", impl.AccessRead)
	extended, err := restored.StackDomain(1001, "extra")
	if err != nil {
		t.Fatalf("StackDomain after restore failed: %v", err)
	}
	if len(extended.Layers) != 3 {
		t.Fatalf("domain layers = %v, want three", extended.Layers)
	}
	if n, err := restored.DetachDomain(1001); err != nil || n != 3 {
		t.Fatalf("DetachDomain after restore = %d/%v, want 3/nil", n, err)
	}
	if stats := restored.Stats(); stats.Domains != 0 || stats.Denied != 1 {
		t.Fatalf("Stats() = %+v, want no domains and one denial", stats)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newTestGuard(t)
	addTestRuleset(t, g, "base", impl.AccessRead)
	addTestRule(t, g, "base", "/data", impl.AccessRead)
	bindTestDomain(t, g, 1001, "base")
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(data[:len(data)/2]); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("truncated snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore([]byte("{not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage snapshot error = %v, want ErrBadSnapshot", err)
	}
	domain, ok := g.Domain(1001)
	if !ok || len(domain.Layers) != 1 || domain.Layers[0] != "base" {
		t.Fatalf("domain after rejected restores = %+v/%v, want it untouched", domain, ok)
	}
	if err := g.CheckAccess(1001, "/data/file", impl.AccessRead); err != nil {
		t.Fatalf("CheckAccess after rejected restores = %v, want nil", err)
	}
	if stats := g.Stats(); stats.Rulesets != 1 || stats.Domains != 1 || stats.Bound != 1 {
		t.Fatalf("Stats() = %+v, want the untouched counters", stats)
	}
}

func TestConcurrentBindsForDistinctPIDs(t *testing.T) {
	g := newTestGuard(t)
	addTestRuleset(t, g, "base", impl.AccessRead)
	addTestRule(t, g, "base", "/data", impl.AccessRead)
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = g.BindDomain(1000+i, "base")
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("bind %d failed: %v", i, err)
		}
	}
	if n := g.Domains(); n != workers {
		t.Fatalf("Domains() = %d, want %d", n, workers)
	}
	for i := 0; i < workers; i++ {
		pid := 1000 + i
		if layers := g.LayersOf(pid); len(layers) != 1 || layers[0] != "base" {
			t.Fatalf("pid %d layers = %v, want [base]", pid, layers)
		}
		if err := g.CheckAccess(pid, fmt.Sprintf("/data/file-%d", i), impl.AccessRead); err != nil {
			t.Fatalf("pid %d read = %v, want nil", pid, err)
		}
	}
	if ruleset, ok := g.Ruleset("base"); !ok || ruleset.Bound != workers {
		t.Fatalf("ruleset after concurrent binds = %+v/%v, want %d bindings", ruleset, ok, workers)
	}
	if stats := g.Stats(); stats.Bound != workers {
		t.Fatalf("Stats() = %+v, want %d bindings", stats, workers)
	}
}
