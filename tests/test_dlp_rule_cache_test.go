package task

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-dlp-rule-cache"
)

func dlpConfig(maxCache, maxPerRule, compactBatch int) impl.Config {
	return impl.Config{
		MaxCache:     maxCache,
		MaxPerRule:   maxPerRule,
		CompactBatch: compactBatch,
	}
}

func dlpRuleID(i int) string {
	return fmt.Sprintf("rule-%02d", i)
}

func mustInstallDLPRule(t *testing.T, cache *impl.DLPRuleCache, id, pattern, label string, priority int, at int64) impl.RuleRecord {
	t.Helper()
	record, err := cache.InstallRule(id, pattern, label, priority, at)
	if err != nil {
		t.Fatalf("InstallRule(%q, %q, %q, %d, %d) failed: %v", id, pattern, label, priority, at, err)
	}
	return record
}

func mustMatchDLPRule(t *testing.T, cache *impl.DLPRuleCache, id, subject string, at int64) impl.MatchResult {
	t.Helper()
	result, err := cache.Match(id, subject, at)
	if err != nil {
		t.Fatalf("Match(%q, %q, %d) failed: %v", id, subject, at, err)
	}
	return result
}

func TestConstructorNormalizesZeroConfig(t *testing.T) {
	cache := impl.NewDLPRuleCache(impl.Config{})
	want := impl.Config{MaxCache: 500000, MaxPerRule: 256, CompactBatch: 4096}
	if got := cache.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if cache.RuleCount() != 0 || cache.EnabledCount() != 0 || cache.CacheCount() != 0 || cache.LabelCount() != 0 || cache.Sequence() != 0 {
		t.Fatalf("fresh cache reports rules %d, enabled %d, entries %d, labels %d, sequence %d; want all zero",
			cache.RuleCount(), cache.EnabledCount(), cache.CacheCount(), cache.LabelCount(), cache.Sequence())
	}
	if err := cache.Configure(dlpConfig(64, 4, 8)); err != nil {
		t.Fatalf("Configure(valid) = %v, want nil", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	cache := impl.NewDLPRuleCache(dlpConfig(64, 4, 8))
	if err := cache.Configure(dlpConfig(0, 4, 8)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero cache ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := cache.Configure(dlpConfig(2000001, 4, 8)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized cache ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := cache.Configure(dlpConfig(64, 0, 8)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero rule ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := cache.Configure(dlpConfig(64, 4097, 8)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized rule ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := cache.Configure(dlpConfig(64, 4, 0)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero compact batch) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := cache.Configure(dlpConfig(64, 65, 8)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(rule ceiling above cache ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
}

func TestConfigureRejectsCeilingBelowEntries(t *testing.T) {
	cache := impl.NewDLPRuleCache(dlpConfig(16, 4, 4))
	mustInstallDLPRule(t, cache, dlpRuleID(1), "10.0.", "network", 5, 1)
	mustMatchDLPRule(t, cache, dlpRuleID(1), "10.0.1.1", 2)
	mustMatchDLPRule(t, cache, dlpRuleID(1), "10.0.1.2", 3)
	mustMatchDLPRule(t, cache, dlpRuleID(1), "10.0.1.3", 4)
	if err := cache.Configure(dlpConfig(2, 4, 4)); !errors.Is(err, impl.ErrBudgetBelowUsage) {
		t.Fatalf("Configure(ceiling below entries) = %v, want %v", err, impl.ErrBudgetBelowUsage)
	}
}

func TestInstallRuleAssignsRevisionSequenceAndLabel(t *testing.T) {
	cache := impl.NewDLPRuleCache(dlpConfig(64, 4, 8))

	record := mustInstallDLPRule(t, cache, dlpRuleID(1), "10.0.", "network", 5, 100)
	wantRecord := impl.RuleRecord{
		ID:          dlpRuleID(1),
		Pattern:     "10.0.",
		Label:       "network",
		Priority:    5,
		Revision:    1,
		Sequence:    1,
		Enabled:     true,
		InstalledAt: 100,
	}
	if record != wantRecord {
		t.Fatalf("InstallRule() = %+v, want %+v", record, wantRecord)
	}
	second := mustInstallDLPRule(t, cache, dlpRuleID(2), "222.", "pii", 1, 101)
	if second.Sequence != 2 || second.Revision != 1 || second.Label != "pii" {
		t.Fatalf("second install = %+v, want sequence 2, revision 1 and label pii", second)
	}
	if cache.RuleCount() != 2 || cache.EnabledCount() != 2 || cache.LabelCount() != 2 || cache.Sequence() != 2 {
		t.Fatalf("gauges = rules %d, enabled %d, labels %d, sequence %d; want 2, 2, 2, 2",
			cache.RuleCount(), cache.EnabledCount(), cache.LabelCount(), cache.Sequence())
	}

	summary, err := cache.RuleReport(dlpRuleID(1))
	if err != nil {
		t.Fatalf("RuleReport() failed: %v", err)
	}
	wantSummary := impl.RuleSummary{
		ID:           dlpRuleID(1),
		Pattern:      "10.0.",
		Label:        "network",
		Priority:     5,
		Revision:     1,
		Sequence:     1,
		Enabled:      true,
		CacheEntries: 0,
		Hits:         0,
	}
	if summary != wantSummary {
		t.Fatalf("RuleReport() = %+v, want %+v", summary, wantSummary)
	}
	label, err := cache.LabelReport("network")
	if err != nil {
		t.Fatalf("LabelReport(network) failed: %v", err)
	}
	wantLabel := impl.LabelSummary{Label: "network", Rules: 1, Enabled: 1, CacheEntries: 0, Hits: 0}
	if label != wantLabel {
		t.Fatalf("LabelReport(network) = %+v, want %+v", label, wantLabel)
	}
	recent, err := cache.RecentRules(1)
	if err != nil || len(recent) != 1 || recent[0].ID != dlpRuleID(2) {
		t.Fatalf("RecentRules(1) = %+v/%v, want only %q", recent, err, dlpRuleID(2))
	}
	stats := cache.Stats()
	if stats.Installed != 2 || stats.Rules != 2 || stats.Enabled != 2 || stats.Labels != 2 || stats.Capacity != 64 {
		t.Fatalf("Stats() = %+v, want two installed rules with two labels and capacity 64", stats)
	}
}

func TestUpdateRuleBumpsRevisionAndInvalidatesCache(t *testing.T) {
	cache := impl.NewDLPRuleCache(dlpConfig(64, 4, 8))
	mustInstallDLPRule(t, cache, dlpRuleID(1), "10.0.", "network", 5, 100)

	first := mustMatchDLPRule(t, cache, dlpRuleID(1), "10.0.1.5", 10)
	wantFirst := impl.MatchResult{
		Rule:        dlpRuleID(1),
		Label:       "network",
		Pattern:     "10.0.",
		Revision:    1,
		Matched:     true,
		CacheHit:    false,
		UseSequence: 1,
	}
	if first != wantFirst {
		t.Fatalf("first Match() = %+v, want %+v", first, wantFirst)
	}
	second := mustMatchDLPRule(t, cache, dlpRuleID(1), "10.0.1.5", 11)
	if !second.CacheHit || second.UseSequence != 2 {
		t.Fatalf("second Match() = %+v, want a cache hit on use 2", second)
	}

	updated, err := cache.UpdateRule(dlpRuleID(1), "10.0.2.", 1, 20)
	if err != nil {
		t.Fatalf("UpdateRule() failed: %v", err)
	}
	wantUpdated := impl.RuleRecord{
		ID:          dlpRuleID(1),
		Pattern:     "10.0.2.",
		Label:       "network",
		Priority:    5,
		Revision:    2,
		Sequence:    1,
		Enabled:     true,
		InstalledAt: 100,
	}
	if updated != wantUpdated {
		t.Fatalf("UpdateRule() = %+v, want %+v", updated, wantUpdated)
	}
	if got := cache.CacheCount(); got != 0 {
		t.Fatalf("CacheCount() after update = %d, want 0", got)
	}
	if stats := cache.Stats(); stats.Invalidated != 1 || stats.Updated != 1 {
		t.Fatalf("Stats() after update = %+v, want one update and one invalidation", stats)
	}

	third := mustMatchDLPRule(t, cache, dlpRuleID(1), "10.0.2.7", 21)
	fourth := mustMatchDLPRule(t, cache, dlpRuleID(1), "10.0.1.5", 22)
	if third.UseSequence != 3 || !third.Matched || third.Revision != 2 || third.CacheHit {
		t.Fatalf("third Match() = %+v, want a first-generation-two miss that matches", third)
	}
	if fourth.UseSequence != 4 || fourth.Matched || fourth.Revision != 2 || fourth.CacheHit {
		t.Fatalf("fourth Match() = %+v, want a first-generation-two miss that does not match", fourth)
	}
	if got := cache.CacheCount(); got != 2 {
		t.Fatalf("CacheCount() = %d, want 2", got)
	}
	stats := cache.Stats()
	if stats.Matched != 4 || stats.CacheHits != 1 || stats.CacheMisses != 3 || stats.Updated != 1 {
		t.Fatalf("Stats() = %+v, want four matches, one hit and three misses", stats)
	}
}

func TestUpdateRuleRejectsStaleBaseRevision(t *testing.T) {
	cache := impl.NewDLPRuleCache(dlpConfig(64, 4, 8))
	mustInstallDLPRule(t, cache, dlpRuleID(1), "10.0.", "network", 5, 1)

	if _, err := cache.UpdateRule(dlpRuleID(1), "10.1.", 1, 2); err != nil {
		t.Fatalf("first UpdateRule() failed: %v", err)
	}
	if _, err := cache.UpdateRule(dlpRuleID(1), "10.2.", 1, 3); !errors.Is(err, impl.ErrRevisionConflict) {
		t.Fatalf("UpdateRule(stale base) = %v, want %v", err, impl.ErrRevisionConflict)
	}
	if _, err := cache.UpdateRule(dlpRuleID(9), "10.2.", 1, 4); !errors.Is(err, impl.ErrRuleUnknown) {
		t.Fatalf("UpdateRule(unknown rule) = %v, want %v", err, impl.ErrRuleUnknown)
	}
	summary, err := cache.RuleReport(dlpRuleID(1))
	if err != nil || summary.Revision != 2 || summary.Pattern != "10.1." || summary.Label != "network" {
		t.Fatalf("RuleReport() = %+v/%v, want revision 2 with pattern 10.1. and label network", summary, err)
	}
	unchanged, err := cache.UpdateRule(dlpRuleID(1), "10.1.", 2, 5)
	if err != nil || unchanged != summaryRecord(summary) {
		t.Fatalf("UpdateRule(same pattern) = %+v/%v, want the revision-two record kept", unchanged, err)
	}
	if stats := cache.Stats(); stats.Updated != 1 || stats.Invalid != 0 {
		t.Fatalf("Stats() = %+v, want one update and no structural rejection", stats)
	}
}

func summaryRecord(summary impl.RuleSummary) impl.RuleRecord {
	return impl.RuleRecord{
		ID:          summary.ID,
		Pattern:     summary.Pattern,
		Label:       summary.Label,
		Priority:    summary.Priority,
		Revision:    summary.Revision,
		Sequence:    summary.Sequence,
		Enabled:     summary.Enabled,
		InstalledAt: 1,
	}
}

func TestSetPriorityBumpsRevisionAndInvalidatesCache(t *testing.T) {
	cache := impl.NewDLPRuleCache(dlpConfig(64, 4, 8))
	mustInstallDLPRule(t, cache, dlpRuleID(1), "10.0.", "network", 5, 1)
	mustMatchDLPRule(t, cache, dlpRuleID(1), "10.0.1.1", 2)

	updated, err := cache.SetPriority(dlpRuleID(1), 9, 1, 3)
	if err != nil {
		t.Fatalf("SetPriority() failed: %v", err)
	}
	if updated.Priority != 9 || updated.Revision != 2 || updated.Pattern != "10.0." || updated.Label != "network" {
		t.Fatalf("SetPriority() = %+v, want priority 9 at revision 2 with the original pattern", updated)
	}
	if got := cache.CacheCount(); got != 0 {
		t.Fatalf("CacheCount() after priority change = %d, want 0", got)
	}
	unchanged, err := cache.SetPriority(dlpRuleID(1), 9, 2, 4)
	if err != nil || unchanged != updated {
		t.Fatalf("SetPriority(same priority) = %+v/%v, want the same revision 2 record", unchanged, err)
	}
	mustMatchDLPRule(t, cache, dlpRuleID(1), "10.0.1.1", 5)
	same, err := cache.SetPriority(dlpRuleID(1), 9, 2, 6)
	if err != nil || same != updated {
		t.Fatalf("SetPriority(same priority with entry) = %+v/%v, want the entry kept", same, err)
	}
	if got := cache.CacheCount(); got != 1 {
		t.Fatalf("CacheCount() = %d, want the entry kept by the no-op", got)
	}
	stats := cache.Stats()
	if stats.Updated != 1 || stats.Invalidated != 1 {
		t.Fatalf("Stats() = %+v, want one update and one invalidation", stats)
	}
}

func TestEnableDisableRuleInvalidatesAndGatesMatching(t *testing.T) {
	cache := impl.NewDLPRuleCache(dlpConfig(64, 4, 8))
	mustInstallDLPRule(t, cache, dlpRuleID(1), "10.0.", "network", 5, 1)
	mustMatchDLPRule(t, cache, dlpRuleID(1), "10.0.1.1", 2)

	disabled, err := cache.DisableRule(dlpRuleID(1), 3)
	if err != nil {
		t.Fatalf("DisableRule() failed: %v", err)
	}
	if disabled.Enabled || disabled.Revision != 2 {
		t.Fatalf("DisableRule() = %+v, want disabled at revision 2", disabled)
	}
	if got := cache.CacheCount(); got != 0 {
		t.Fatalf("CacheCount() after disable = %d, want 0", got)
	}
	if _, err := cache.Match(dlpRuleID(1), "10.0.1.1", 4); !errors.Is(err, impl.ErrRuleDisabled) {
		t.Fatalf("Match(disabled rule) = %v, want %v", err, impl.ErrRuleDisabled)
	}
	again, err := cache.DisableRule(dlpRuleID(1), 5)
	if err != nil || again != disabled {
		t.Fatalf("DisableRule(already disabled) = %+v/%v, want the same record", again, err)
	}

	enabled, err := cache.EnableRule(dlpRuleID(1), 6)
	if err != nil {
		t.Fatalf("EnableRule() failed: %v", err)
	}
	if !enabled.Enabled || enabled.Revision != 3 {
		t.Fatalf("EnableRule() = %+v, want enabled at revision 3", enabled)
	}
	result := mustMatchDLPRule(t, cache, dlpRuleID(1), "10.0.1.1", 7)
	if result.Revision != 3 || result.CacheHit || !result.Matched {
		t.Fatalf("Match(after enable) = %+v, want a revision three miss that matches", result)
	}
	same, err := cache.EnableRule(dlpRuleID(1), 8)
	if err != nil || same != enabled {
		t.Fatalf("EnableRule(already enabled) = %+v/%v, want the same record", same, err)
	}
	stats := cache.Stats()
	if stats.DisabledOps != 1 || stats.EnabledOps != 1 || stats.Invalidated != 1 || stats.CacheHits != 0 {
		t.Fatalf("Stats() = %+v, want one disable and one enable with one invalidation", stats)
	}
}

func TestMatchRejectsInvalidInputs(t *testing.T) {
	cache := impl.NewDLPRuleCache(dlpConfig(64, 4, 8))
	mustInstallDLPRule(t, cache, dlpRuleID(1), "10.", "network", 5, 1)

	if _, err := cache.Match("", "10.1", 2); !errors.Is(err, impl.ErrInvalidRule) {
		t.Fatalf("Match(empty rule) = %v, want %v", err, impl.ErrInvalidRule)
	}
	if _, err := cache.Match(strings.Repeat("r", impl.MaxRuleIDBytes+1), "10.1", 2); !errors.Is(err, impl.ErrInvalidRule) {
		t.Fatalf("Match(oversized rule) = %v, want %v", err, impl.ErrInvalidRule)
	}
	if _, err := cache.Match("bad rule", "10.1", 2); !errors.Is(err, impl.ErrInvalidRule) {
		t.Fatalf("Match(whitespace rule) = %v, want %v", err, impl.ErrInvalidRule)
	}
	if _, err := cache.Match(dlpRuleID(9), "10.1", 2); !errors.Is(err, impl.ErrRuleUnknown) {
		t.Fatalf("Match(unknown rule) = %v, want %v", err, impl.ErrRuleUnknown)
	}
	if _, err := cache.Match(dlpRuleID(1), "", 2); !errors.Is(err, impl.ErrInvalidSubject) {
		t.Fatalf("Match(empty subject) = %v, want %v", err, impl.ErrInvalidSubject)
	}
	if _, err := cache.Match(dlpRuleID(1), strings.Repeat("s", impl.MaxSubjectBytes+1), 2); !errors.Is(err, impl.ErrInvalidSubject) {
		t.Fatalf("Match(oversized subject) = %v, want %v", err, impl.ErrInvalidSubject)
	}
	if _, err := cache.Match(dlpRuleID(1), "bad subject", 2); !errors.Is(err, impl.ErrInvalidSubject) {
		t.Fatalf("Match(whitespace subject) = %v, want %v", err, impl.ErrInvalidSubject)
	}

	if _, err := cache.InstallRule(dlpRuleID(2), "", "pii", 5, 3); !errors.Is(err, impl.ErrInvalidPattern) {
		t.Fatalf("InstallRule(empty pattern) = %v, want %v", err, impl.ErrInvalidPattern)
	}
	if _, err := cache.InstallRule(dlpRuleID(2), strings.Repeat("p", impl.MaxPatternBytes+1), "pii", 5, 3); !errors.Is(err, impl.ErrInvalidPattern) {
		t.Fatalf("InstallRule(oversized pattern) = %v, want %v", err, impl.ErrInvalidPattern)
	}
	if _, err := cache.InstallRule(dlpRuleID(2), "10.", "", 5, 3); !errors.Is(err, impl.ErrInvalidLabel) {
		t.Fatalf("InstallRule(empty label) = %v, want %v", err, impl.ErrInvalidLabel)
	}
	if _, err := cache.InstallRule(dlpRuleID(2), "10.", strings.Repeat("l", impl.MaxLabelBytes+1), 5, 3); !errors.Is(err, impl.ErrInvalidLabel) {
		t.Fatalf("InstallRule(oversized label) = %v, want %v", err, impl.ErrInvalidLabel)
	}
	if _, err := cache.InstallRule(dlpRuleID(2), "10.", "bad label", 5, 3); !errors.Is(err, impl.ErrInvalidLabel) {
		t.Fatalf("InstallRule(whitespace label) = %v, want %v", err, impl.ErrInvalidLabel)
	}
	if _, err := cache.InstallRule(dlpRuleID(2), "10.", "pii", -1, 3); !errors.Is(err, impl.ErrInvalidPriority) {
		t.Fatalf("InstallRule(negative priority) = %v, want %v", err, impl.ErrInvalidPriority)
	}
	if _, err := cache.InstallRule(dlpRuleID(2), "10.", "pii", 1001, 3); !errors.Is(err, impl.ErrInvalidPriority) {
		t.Fatalf("InstallRule(oversized priority) = %v, want %v", err, impl.ErrInvalidPriority)
	}
	if _, err := cache.InstallRule(dlpRuleID(1), "10.", "pii", 5, 3); !errors.Is(err, impl.ErrRuleExists) {
		t.Fatalf("InstallRule(duplicate) = %v, want %v", err, impl.ErrRuleExists)
	}
	stats := cache.Stats()
	if stats.Invalid != 13 || stats.Rules != 1 || stats.Cached != 0 {
		t.Fatalf("Stats() = %+v, want thirteen structural rejections and one rule", stats)
	}
}

func TestUnknownRuleOperationsRejected(t *testing.T) {
	cache := impl.NewDLPRuleCache(dlpConfig(64, 4, 8))
	mustInstallDLPRule(t, cache, dlpRuleID(1), "10.", "network", 5, 1)

	if _, err := cache.RuleReport(dlpRuleID(9)); !errors.Is(err, impl.ErrRuleUnknown) {
		t.Fatalf("RuleReport(unknown) = %v, want %v", err, impl.ErrRuleUnknown)
	}
	if _, err := cache.LabelReport("missing"); !errors.Is(err, impl.ErrLabelUnknown) {
		t.Fatalf("LabelReport(unknown) = %v, want %v", err, impl.ErrLabelUnknown)
	}
	if _, err := cache.RemoveRule(dlpRuleID(9)); !errors.Is(err, impl.ErrRuleUnknown) {
		t.Fatalf("RemoveRule(unknown) = %v, want %v", err, impl.ErrRuleUnknown)
	}
	if _, err := cache.Invalidate(dlpRuleID(9)); !errors.Is(err, impl.ErrRuleUnknown) {
		t.Fatalf("Invalidate(unknown) = %v, want %v", err, impl.ErrRuleUnknown)
	}
	if _, err := cache.SetPriority(dlpRuleID(9), 5, 1, 2); !errors.Is(err, impl.ErrRuleUnknown) {
		t.Fatalf("SetPriority(unknown) = %v, want %v", err, impl.ErrRuleUnknown)
	}
	if _, err := cache.EnableRule(dlpRuleID(9), 2); !errors.Is(err, impl.ErrRuleUnknown) {
		t.Fatalf("EnableRule(unknown) = %v, want %v", err, impl.ErrRuleUnknown)
	}
	if _, err := cache.DisableRule(dlpRuleID(9), 2); !errors.Is(err, impl.ErrRuleUnknown) {
		t.Fatalf("DisableRule(unknown) = %v, want %v", err, impl.ErrRuleUnknown)
	}
	if _, err := cache.MatchAll("missing", "10.1", 2); !errors.Is(err, impl.ErrLabelUnknown) {
		t.Fatalf("MatchAll(unknown label) = %v, want %v", err, impl.ErrLabelUnknown)
	}
}

func TestMatchCachesVerdictAndReportsHit(t *testing.T) {
	cache := impl.NewDLPRuleCache(dlpConfig(64, 4, 8))
	mustInstallDLPRule(t, cache, dlpRuleID(1), "10.", "network", 5, 1)

	first := mustMatchDLPRule(t, cache, dlpRuleID(1), "10.1.2.3", 2)
	if first.UseSequence != 1 || first.CacheHit || !first.Matched || first.Revision != 1 || first.Pattern != "10." || first.Label != "network" {
		t.Fatalf("first Match() = %+v, want a first miss that matches", first)
	}
	second := mustMatchDLPRule(t, cache, dlpRuleID(1), "10.1.2.3", 3)
	if second.UseSequence != 2 || !second.CacheHit || !second.Matched {
		t.Fatalf("second Match() = %+v, want a cache hit on use 2", second)
	}
	third := mustMatchDLPRule(t, cache, dlpRuleID(1), "10.9.9.9", 4)
	if third.UseSequence != 3 || third.CacheHit || !third.Matched {
		t.Fatalf("third Match() = %+v, want a third miss that matches", third)
	}
	if got := cache.CacheCount(); got != 2 {
		t.Fatalf("CacheCount() = %d, want 2", got)
	}

	entries, err := cache.CachedEntries(10)
	if err != nil {
		t.Fatalf("CachedEntries() failed: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("len(CachedEntries()) = %d, want 2", len(entries))
	}
	wantFirst := impl.CacheEntryView{
		Rule:     dlpRuleID(1),
		Subject:  "10.9.9.9",
		Label:    "network",
		Revision: 1,
		Matched:  true,
		Hits:     1,
		LastUsed: 3,
	}
	if entries[0] != wantFirst {
		t.Fatalf("CachedEntries()[0] = %+v, want %+v", entries[0], wantFirst)
	}
	wantSecond := impl.CacheEntryView{
		Rule:     dlpRuleID(1),
		Subject:  "10.1.2.3",
		Label:    "network",
		Revision: 1,
		Matched:  true,
		Hits:     2,
		LastUsed: 2,
	}
	if entries[1] != wantSecond {
		t.Fatalf("CachedEntries()[1] = %+v, want %+v", entries[1], wantSecond)
	}
	summary, err := cache.RuleReport(dlpRuleID(1))
	if err != nil || summary.CacheEntries != 2 || summary.Hits != 3 {
		t.Fatalf("RuleReport() = %+v/%v, want two entries used three times", summary, err)
	}
	label, err := cache.LabelReport("network")
	if err != nil || label.CacheEntries != 2 || label.Hits != 3 {
		t.Fatalf("LabelReport() = %+v/%v, want two entries used three times", label, err)
	}
	stats := cache.Stats()
	if stats.Matched != 3 || stats.CacheHits != 1 || stats.CacheMisses != 2 {
		t.Fatalf("Stats() = %+v, want three matches, one hit and two misses", stats)
	}
}

func TestPerRuleCacheCapEvictsOldestEntry(t *testing.T) {
	cache := impl.NewDLPRuleCache(dlpConfig(10, 2, 4))
	mustInstallDLPRule(t, cache, dlpRuleID(1), "10.", "network", 5, 1)
	mustMatchDLPRule(t, cache, dlpRuleID(1), "10.1", 2)
	mustMatchDLPRule(t, cache, dlpRuleID(1), "10.2", 3)
	mustMatchDLPRule(t, cache, dlpRuleID(1), "10.3", 4)

	if got := cache.CacheCount(); got != 2 {
		t.Fatalf("CacheCount() = %d, want 2", got)
	}
	entries, err := cache.CachedEntries(10)
	if err != nil || len(entries) != 2 {
		t.Fatalf("CachedEntries() = %+v/%v, want two entries", entries, err)
	}
	if entries[0].Subject != "10.3" || entries[1].Subject != "10.2" {
		t.Fatalf("CachedEntries() = %+v, want 10.3 newest and 10.2 next", entries)
	}

	again := mustMatchDLPRule(t, cache, dlpRuleID(1), "10.1", 5)
	if again.CacheHit || again.UseSequence != 4 {
		t.Fatalf("Match(evicted subject) = %+v, want a fourth-use miss", again)
	}
	if got := cache.CacheCount(); got != 2 {
		t.Fatalf("CacheCount() = %d, want 2", got)
	}
	entries, err = cache.CachedEntries(10)
	if err != nil || entries[0].Subject != "10.1" || entries[1].Subject != "10.3" {
		t.Fatalf("CachedEntries() = %+v/%v, want 10.1 newest and 10.3 next", entries, err)
	}
	stats := cache.Stats()
	if stats.Matched != 4 || stats.CacheHits != 0 || stats.CacheMisses != 4 {
		t.Fatalf("Stats() = %+v, want four misses", stats)
	}
}

func TestGlobalCacheCapAcrossRulesAndInvalidate(t *testing.T) {
	cache := impl.NewDLPRuleCache(dlpConfig(3, 2, 4))
	mustInstallDLPRule(t, cache, dlpRuleID(1), "10.", "network", 5, 1)
	mustInstallDLPRule(t, cache, dlpRuleID(2), "192.", "network", 1, 2)
	mustMatchDLPRule(t, cache, dlpRuleID(1), "10.1", 3)
	mustMatchDLPRule(t, cache, dlpRuleID(1), "10.2", 4)
	mustMatchDLPRule(t, cache, dlpRuleID(2), "192.168", 5)
	mustMatchDLPRule(t, cache, dlpRuleID(2), "192.169", 6)

	if got := cache.CacheCount(); got != 3 {
		t.Fatalf("CacheCount() = %d, want 3", got)
	}
	entries, err := cache.CachedEntries(10)
	if err != nil || len(entries) != 3 || entries[0].Subject != "192.169" {
		t.Fatalf("CachedEntries() = %+v/%v, want the newest global entry first", entries, err)
	}
	for _, entry := range entries {
		if entry.Rule == dlpRuleID(1) && entry.Subject == "10.1" {
			t.Fatalf("CachedEntries() = %+v, want the globally oldest entry evicted", entries)
		}
	}

	freed, err := cache.Invalidate(dlpRuleID(1))
	if err != nil {
		t.Fatalf("Invalidate() failed: %v", err)
	}
	if freed != 1 {
		t.Fatalf("Invalidate() = %d, want 1", freed)
	}
	if got := cache.CacheCount(); got != 2 {
		t.Fatalf("CacheCount() after invalidate = %d, want 2", got)
	}
	first, err := cache.RuleReport(dlpRuleID(1))
	if err != nil || first.CacheEntries != 0 {
		t.Fatalf("RuleReport(first) = %+v/%v, want no entries", first, err)
	}
	second, err := cache.RuleReport(dlpRuleID(2))
	if err != nil || second.CacheEntries != 2 {
		t.Fatalf("RuleReport(second) = %+v/%v, want two entries", second, err)
	}
	if stats := cache.Stats(); stats.Invalidated != 1 || stats.Matched != 4 {
		t.Fatalf("Stats() = %+v, want one invalidation and four matches", stats)
	}
}

func TestSnapshotRestorePreservesRulesAndCache(t *testing.T) {
	cache := impl.NewDLPRuleCache(dlpConfig(16, 4, 4))
	mustInstallDLPRule(t, cache, dlpRuleID(1), "10.", "network", 5, 1)
	mustInstallDLPRule(t, cache, dlpRuleID(2), "192.168.", "pii", 1, 2)
	mustMatchDLPRule(t, cache, dlpRuleID(1), "10.1.1.1", 3)
	mustMatchDLPRule(t, cache, dlpRuleID(1), "10.1.1.1", 4)
	mustMatchDLPRule(t, cache, dlpRuleID(2), "192.168.1.1", 5)

	snapshot, err := cache.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}

	if _, err := cache.UpdateRule(dlpRuleID(1), "10.2.", 1, 6); err != nil {
		t.Fatalf("UpdateRule() after snapshot failed: %v", err)
	}
	if _, err := cache.DisableRule(dlpRuleID(2), 7); err != nil {
		t.Fatalf("DisableRule() after snapshot failed: %v", err)
	}
	mustMatchDLPRule(t, cache, dlpRuleID(1), "10.2.3.4", 8)

	if err := cache.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if cache.RuleCount() != 2 || cache.EnabledCount() != 2 || cache.CacheCount() != 2 || cache.LabelCount() != 2 || cache.Sequence() != 2 {
		t.Fatalf("gauges after restore = rules %d, enabled %d, entries %d, labels %d, sequence %d; want 2, 2, 2, 2, 2",
			cache.RuleCount(), cache.EnabledCount(), cache.CacheCount(), cache.LabelCount(), cache.Sequence())
	}
	first, err := cache.RuleReport(dlpRuleID(1))
	if err != nil || first.Revision != 1 || first.CacheEntries != 1 || first.Hits != 2 {
		t.Fatalf("restored first rule = %+v/%v, want revision 1 with one entry used twice", first, err)
	}
	second, err := cache.RuleReport(dlpRuleID(2))
	if err != nil || second.Revision != 1 || second.CacheEntries != 1 || second.Hits != 1 {
		t.Fatalf("restored second rule = %+v/%v, want revision 1 with one entry used once", second, err)
	}
	label, err := cache.LabelReport("network")
	if err != nil || label.Rules != 1 || label.CacheEntries != 1 {
		t.Fatalf("restored label = %+v/%v, want one rule with one entry", label, err)
	}

	firstHit := mustMatchDLPRule(t, cache, dlpRuleID(1), "10.1.1.1", 30)
	if !firstHit.CacheHit || firstHit.Revision != 1 || firstHit.UseSequence != 4 || !firstHit.Matched {
		t.Fatalf("Match(after restore) = %+v, want a cache hit on use 4", firstHit)
	}
	secondHit := mustMatchDLPRule(t, cache, dlpRuleID(2), "192.168.1.1", 31)
	if !secondHit.CacheHit || secondHit.UseSequence != 5 || !secondHit.Matched {
		t.Fatalf("Match(second rule after restore) = %+v, want a cache hit on use 5", secondHit)
	}
	third := mustInstallDLPRule(t, cache, dlpRuleID(3), "172.16.", "network", 2, 32)
	if third.Sequence != 3 {
		t.Fatalf("install after restore sequence = %d, want 3", third.Sequence)
	}
	stats := cache.Stats()
	if stats.Installed != 3 || stats.Matched != 5 || stats.CacheHits != 3 || stats.CacheMisses != 2 || stats.Restores != 1 {
		t.Fatalf("Stats() = %+v, want the restored counters continued by two hits and one install", stats)
	}

	if err := cache.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if cache.RuleCount() != 3 || cache.CacheCount() != 2 {
		t.Fatalf("gauges after broken restore = rules %d, entries %d; want 3 and 2", cache.RuleCount(), cache.CacheCount())
	}
	kept, err := cache.RuleReport(dlpRuleID(1))
	if err != nil || kept.Revision != 1 {
		t.Fatalf("state after broken restore = %+v/%v, want the previous revision kept", kept, err)
	}
}

func TestConcurrentDistinctRulesUpdateOnce(t *testing.T) {
	cache := impl.NewDLPRuleCache(dlpConfig(64, 4, 8))

	const workers = 32
	records := make([]impl.RuleRecord, 0, workers)
	for i := 0; i < workers; i++ {
		label := "network"
		if i%2 == 0 {
			label = "pii"
		}
		records = append(records, mustInstallDLPRule(t, cache, dlpRuleID(i+1), "10.0.", label, 5, int64(i+1)))
	}

	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			pattern := fmt.Sprintf("10.%02d.", i+1)
			if _, err := cache.UpdateRule(records[i].ID, pattern, 1, 100); err != nil {
				errs <- fmt.Errorf("UpdateRule(%q): %w", records[i].ID, err)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	if failed := len(errs); failed != 0 {
		t.Fatalf("%d concurrent updates failed: %v", failed, <-errs)
	}

	stats := cache.Stats()
	if stats.Installed != workers || stats.Updated != workers || stats.Rules != workers {
		t.Fatalf("Stats() = %+v, want %d installs and updates", stats, workers)
	}
	for i := 0; i < workers; i++ {
		summary, err := cache.RuleReport(records[i].ID)
		if err != nil || summary.Revision != 2 || summary.Sequence != uint64(i+1) {
			t.Fatalf("RuleReport(%q) = %+v/%v, want revision 2 at sequence %d", records[i].ID, summary, err, i+1)
		}
	}
}
