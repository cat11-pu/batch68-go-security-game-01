package task

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-waf-rule-hit-ledger"
)

func hitConfig(maxRules, maxHits, maxClients int, clientLimit int64, sweepBatch int) impl.Config {
	return impl.Config{
		MaxRules:       maxRules,
		MaxHits:        maxHits,
		MaxClients:     maxClients,
		ClientHitLimit: clientLimit,
		SweepBatch:     sweepBatch,
	}
}

func hitRuleID(i int) string {
	return fmt.Sprintf("rule-%02d", i)
}

func hitID(i int) string {
	return fmt.Sprintf("hit-%02d", i)
}

func hitClientID(i int) string {
	return fmt.Sprintf("client-%02d", i)
}

func mustInstallHitRule(t *testing.T, ledger *impl.WAFRuleHitLedger, id string, threshold, at int64) impl.RuleRecord {
	t.Helper()
	record, err := ledger.InstallRule(id, threshold, at)
	if err != nil {
		t.Fatalf("InstallRule(%q, %d, %d) failed: %v", id, threshold, at, err)
	}
	return record
}

func mustRecordHit(t *testing.T, ledger *impl.WAFRuleHitLedger, id, ruleID, clientID string, at int64) impl.HitRecord {
	t.Helper()
	record, err := ledger.RecordHit(id, ruleID, clientID, at)
	if err != nil {
		t.Fatalf("RecordHit(%q, %q, %q, %d) failed: %v", id, ruleID, clientID, at, err)
	}
	return record
}

func TestConstructorNormalizesZeroConfig(t *testing.T) {
	ledger := impl.NewWAFRuleHitLedger(impl.Config{})
	want := impl.Config{MaxRules: 10000, MaxHits: 1000000, MaxClients: 200000, ClientHitLimit: 10000, SweepBatch: 4096}
	if got := ledger.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if ledger.RuleCount() != 0 || ledger.ClientCount() != 0 || ledger.HitCount() != 0 || ledger.Sequence() != 0 {
		t.Fatalf("fresh ledger reports rules %d, clients %d, hits %d, sequence %d; want all zero",
			ledger.RuleCount(), ledger.ClientCount(), ledger.HitCount(), ledger.Sequence())
	}
	if err := ledger.Configure(hitConfig(8, 16, 8, 4, 2)); err != nil {
		t.Fatalf("Configure(valid) = %v, want nil", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	ledger := impl.NewWAFRuleHitLedger(hitConfig(8, 16, 8, 4, 2))
	if err := ledger.Configure(hitConfig(0, 16, 8, 4, 2)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero rule ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(hitConfig(100001, 16, 8, 4, 2)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized rule ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(hitConfig(8, 0, 8, 4, 2)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero hit ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(hitConfig(8, 5000001, 8, 4, 2)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized hit ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(hitConfig(8, 16, 0, 4, 2)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero client ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(hitConfig(8, 16, 2000001, 4, 2)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized client ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(hitConfig(8, 16, 8, 0, 2)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero client limit) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(hitConfig(8, 16, 8, 1000001, 2)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized client limit) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(hitConfig(8, 16, 8, 4, 0)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero sweep batch) = %v, want %v", err, impl.ErrBadConfig)
	}
}

func TestConfigureRejectsCeilingBelowUsage(t *testing.T) {
	ledger := impl.NewWAFRuleHitLedger(hitConfig(8, 8, 8, 8, 2))
	mustInstallHitRule(t, ledger, hitRuleID(1), 10, 0)
	mustInstallHitRule(t, ledger, hitRuleID(2), 10, 1)
	mustInstallHitRule(t, ledger, hitRuleID(3), 10, 2)
	mustRecordHit(t, ledger, hitID(1), hitRuleID(1), hitClientID(1), 3)
	mustRecordHit(t, ledger, hitID(2), hitRuleID(2), hitClientID(2), 4)
	mustRecordHit(t, ledger, hitID(3), hitRuleID(3), hitClientID(3), 5)
	if err := ledger.Configure(hitConfig(2, 8, 8, 8, 2)); !errors.Is(err, impl.ErrRulesBelowUsage) {
		t.Fatalf("Configure(rule ceiling below rules) = %v, want %v", err, impl.ErrRulesBelowUsage)
	}
	if err := ledger.Configure(hitConfig(8, 2, 8, 8, 2)); !errors.Is(err, impl.ErrHitsBelowUsage) {
		t.Fatalf("Configure(hit ceiling below hits) = %v, want %v", err, impl.ErrHitsBelowUsage)
	}
	if err := ledger.Configure(hitConfig(8, 8, 2, 8, 2)); !errors.Is(err, impl.ErrClientsBelowUsage) {
		t.Fatalf("Configure(client ceiling below clients) = %v, want %v", err, impl.ErrClientsBelowUsage)
	}
}

func TestInstallRuleAssignsSequenceAndThreshold(t *testing.T) {
	ledger := impl.NewWAFRuleHitLedger(hitConfig(16, 64, 16, 8, 2))

	first := mustInstallHitRule(t, ledger, hitRuleID(1), 0, 10)
	wantFirst := impl.RuleRecord{
		ID:          hitRuleID(1),
		Threshold:   100,
		NextAlertAt: 100,
		Sequence:    1,
		CreatedAt:   10,
		UpdatedAt:   10,
	}
	if first != wantFirst {
		t.Fatalf("InstallRule() = %+v, want %+v", first, wantFirst)
	}
	second := mustInstallHitRule(t, ledger, hitRuleID(2), 3, 11)
	if second.Sequence != 2 || second.Threshold != 3 || second.NextAlertAt != 3 {
		t.Fatalf("second rule = %+v, want sequence 2 with an alert threshold of 3", second)
	}
	recent, err := ledger.RecentRules(1)
	if err != nil || len(recent) != 1 || recent[0].ID != hitRuleID(2) {
		t.Fatalf("RecentRules(1) = %+v/%v, want only %q", recent, err, hitRuleID(2))
	}
	report, err := ledger.RuleReport(hitRuleID(1))
	if err != nil || report != first {
		t.Fatalf("RuleReport() = %+v/%v, want %+v", report, err, first)
	}
	stats := ledger.Stats()
	if stats.Rules != 2 || stats.Capacity != 64 || stats.RuleCapacity != 16 || stats.Clients != 0 || stats.ActiveHits != 0 {
		t.Fatalf("Stats() = %+v, want two rules with capacity 64 and rule capacity 16", stats)
	}
}

func TestSetRuleThresholdRearmsAlert(t *testing.T) {
	ledger := impl.NewWAFRuleHitLedger(hitConfig(8, 16, 8, 8, 2))
	mustInstallHitRule(t, ledger, hitRuleID(1), 4, 0)
	mustRecordHit(t, ledger, hitID(1), hitRuleID(1), hitClientID(1), 1)
	mustRecordHit(t, ledger, hitID(2), hitRuleID(1), hitClientID(1), 2)
	mustRecordHit(t, ledger, hitID(3), hitRuleID(1), hitClientID(1), 3)

	same, err := ledger.SetRuleThreshold(hitRuleID(1), 4, 4)
	if err != nil {
		t.Fatalf("SetRuleThreshold(same) failed: %v", err)
	}
	if same.Threshold != 4 || same.NextAlertAt != 4 || same.UpdatedAt != 0 {
		t.Fatalf("SetRuleThreshold(same) = %+v, want an unchanged record", same)
	}
	changed, err := ledger.SetRuleThreshold(hitRuleID(1), 2, 5)
	if err != nil {
		t.Fatalf("SetRuleThreshold() failed: %v", err)
	}
	if changed.Threshold != 2 || changed.NextAlertAt != 4 || changed.UpdatedAt != 5 {
		t.Fatalf("SetRuleThreshold() = %+v, want the next alert re-armed at 4", changed)
	}
	fourth := mustRecordHit(t, ledger, hitID(4), hitRuleID(1), hitClientID(1), 6)
	if fourth.Sequence != 4 || fourth.Retired {
		t.Fatalf("fourth hit = %+v, want a fresh hit with sequence 4", fourth)
	}
	rule, err := ledger.RuleReport(hitRuleID(1))
	if err != nil || rule.Hits != 4 || !rule.Alerted || rule.Alerts != 1 || rule.NextAlertAt != 6 {
		t.Fatalf("RuleReport() after the re-armed alert = %+v/%v, want one alert at four hits", rule, err)
	}
	mustRecordHit(t, ledger, hitID(5), hitRuleID(1), hitClientID(1), 7)
	mustRecordHit(t, ledger, hitID(6), hitRuleID(1), hitClientID(1), 8)
	rule, err = ledger.RuleReport(hitRuleID(1))
	if err != nil || rule.Hits != 6 || rule.Alerts != 2 || rule.NextAlertAt != 8 {
		t.Fatalf("RuleReport() = %+v/%v, want a second alert at six hits", rule, err)
	}
	stats := ledger.Stats()
	if stats.Adjusted != 1 || stats.Alerts != 2 || stats.Recorded != 6 {
		t.Fatalf("Stats() = %+v, want one adjustment, two alerts and six hits", stats)
	}
}

func TestRecordHitCountsRuleAndClient(t *testing.T) {
	ledger := impl.NewWAFRuleHitLedger(hitConfig(8, 16, 8, 8, 2))
	mustInstallHitRule(t, ledger, hitRuleID(1), 3, 0)

	first := mustRecordHit(t, ledger, hitID(1), hitRuleID(1), hitClientID(1), 1)
	wantFirst := impl.HitRecord{
		ID:         hitID(1),
		Rule:       hitRuleID(1),
		Client:     hitClientID(1),
		Sequence:   1,
		RecordedAt: 1,
	}
	if first != wantFirst {
		t.Fatalf("RecordHit() = %+v, want %+v", first, wantFirst)
	}
	mustRecordHit(t, ledger, hitID(2), hitRuleID(1), hitClientID(2), 2)
	mustRecordHit(t, ledger, hitID(3), hitRuleID(1), hitClientID(1), 3)

	rule, err := ledger.RuleReport(hitRuleID(1))
	if err != nil || rule.Hits != 3 || rule.Clients != 2 || rule.Attached != 3 || !rule.Alerted || rule.Alerts != 1 || rule.NextAlertAt != 6 {
		t.Fatalf("RuleReport() = %+v/%v, want three hits, two clients and one alert", rule, err)
	}
	firstClient, err := ledger.ClientReport(hitClientID(1))
	if err != nil || firstClient.Hits != 2 || firstClient.Rules != 1 || firstClient.Attached != 2 || firstClient.Sequence != 1 || firstClient.FirstAt != 1 || firstClient.LastAt != 3 {
		t.Fatalf("ClientReport(first) = %+v/%v, want two hits of one rule", firstClient, err)
	}
	secondClient, err := ledger.ClientReport(hitClientID(2))
	if err != nil || secondClient.Hits != 1 || secondClient.Rules != 1 || secondClient.Sequence != 2 || secondClient.LastAt != 2 {
		t.Fatalf("ClientReport(second) = %+v/%v, want one hit", secondClient, err)
	}
	mustRecordHit(t, ledger, hitID(4), hitRuleID(1), hitClientID(1), 4)
	acknowledged, err := ledger.AcknowledgeRule(hitRuleID(1), 5)
	if err != nil {
		t.Fatalf("AcknowledgeRule() failed: %v", err)
	}
	if acknowledged.Alerted || acknowledged.Alerts != 1 {
		t.Fatalf("AcknowledgeRule() = %+v, want the outstanding alert cleared", acknowledged)
	}
	mustRecordHit(t, ledger, hitID(5), hitRuleID(1), hitClientID(2), 6)
	mustRecordHit(t, ledger, hitID(6), hitRuleID(1), hitClientID(2), 7)
	rule, err = ledger.RuleReport(hitRuleID(1))
	if err != nil || rule.Hits != 6 || rule.Alerts != 2 || !rule.Alerted || rule.NextAlertAt != 9 {
		t.Fatalf("RuleReport() = %+v/%v, want a second alert at six hits", rule, err)
	}
	hits, err := ledger.HitsByRule(hitRuleID(1), 10)
	if err != nil || len(hits) != 6 || hits[0].ID != hitID(6) || hits[5].ID != hitID(1) {
		t.Fatalf("HitsByRule() = %+v/%v, want all six hits newest first", hits, err)
	}
	clientHits, err := ledger.HitsByClient(hitClientID(1), 10)
	if err != nil || len(clientHits) != 3 || clientHits[0].ID != hitID(4) || clientHits[2].ID != hitID(1) {
		t.Fatalf("HitsByClient() = %+v/%v, want the three client hits newest first", clientHits, err)
	}
	clients, err := ledger.ClientsByRule(hitRuleID(1), 10)
	if err != nil || len(clients) != 2 || clients[0].ID != hitClientID(2) || clients[1].ID != hitClientID(1) {
		t.Fatalf("ClientsByRule() = %+v/%v, want the newest client first", clients, err)
	}
	stats := ledger.Stats()
	if stats.Recorded != 6 || stats.Alerts != 2 || stats.Acknowledged != 1 || stats.ActiveHits != 6 || stats.Clients != 2 {
		t.Fatalf("Stats() = %+v, want six hits, two alerts and one acknowledgement", stats)
	}
}

func TestRetireHitReturnsCounts(t *testing.T) {
	ledger := impl.NewWAFRuleHitLedger(hitConfig(8, 16, 8, 8, 2))
	mustInstallHitRule(t, ledger, hitRuleID(1), 10, 0)
	mustRecordHit(t, ledger, hitID(1), hitRuleID(1), hitClientID(1), 1)
	mustRecordHit(t, ledger, hitID(2), hitRuleID(1), hitClientID(2), 2)

	retired, err := ledger.RetireHit(hitID(1), 3)
	if err != nil {
		t.Fatalf("RetireHit() failed: %v", err)
	}
	if !retired.Retired || retired.RetiredAt != 3 {
		t.Fatalf("RetireHit() = %+v, want retired at 3", retired)
	}
	rule, err := ledger.RuleReport(hitRuleID(1))
	if err != nil || rule.Hits != 1 || rule.Clients != 1 || rule.Attached != 2 || rule.Retired != 1 {
		t.Fatalf("RuleReport() = %+v/%v, want one active of two attached hits", rule, err)
	}
	client, err := ledger.ClientReport(hitClientID(1))
	if err != nil || client.Hits != 0 || client.Rules != 0 || client.Attached != 1 {
		t.Fatalf("ClientReport() = %+v/%v, want the client hit count cleared", client, err)
	}
	if _, err := ledger.RetireHit(hitID(1), 4); !errors.Is(err, impl.ErrHitRetired) {
		t.Fatalf("RetireHit(again) = %v, want %v", err, impl.ErrHitRetired)
	}
	if _, err := ledger.RetireHit(hitID(9), 4); !errors.Is(err, impl.ErrHitUnknown) {
		t.Fatalf("RetireHit(unknown) = %v, want %v", err, impl.ErrHitUnknown)
	}
	if _, err := ledger.RetireHit(hitID(2), 1); !errors.Is(err, impl.ErrClockBackwards) {
		t.Fatalf("RetireHit(before recording) = %v, want %v", err, impl.ErrClockBackwards)
	}
	if stats := ledger.Stats(); stats.Retired != 1 || stats.ActiveHits != 1 {
		t.Fatalf("Stats() = %+v, want one retired hit and one active left", stats)
	}
	if _, err := ledger.RetireHit(hitID(2), 4); err != nil {
		t.Fatalf("RetireHit(second) failed: %v", err)
	}
	rule, err = ledger.RuleReport(hitRuleID(1))
	if err != nil || rule.Hits != 0 || rule.Clients != 0 || rule.Attached != 2 || rule.Retired != 2 {
		t.Fatalf("RuleReport() = %+v/%v, want both hits retired but attached", rule, err)
	}
	if stats := ledger.Stats(); stats.Retired != 2 || stats.ActiveHits != 0 {
		t.Fatalf("Stats() = %+v, want two retired hits", stats)
	}
}

func TestRecordHitRejectsInvalidInput(t *testing.T) {
	ledger := impl.NewWAFRuleHitLedger(hitConfig(8, 16, 8, 8, 2))
	mustInstallHitRule(t, ledger, hitRuleID(1), 10, 0)

	if _, err := ledger.RecordHit("", hitRuleID(1), hitClientID(1), 1); !errors.Is(err, impl.ErrInvalidHitID) {
		t.Fatalf("RecordHit(empty hit) = %v, want %v", err, impl.ErrInvalidHitID)
	}
	if _, err := ledger.RecordHit(strings.Repeat("h", impl.MaxHitIDBytes+1), hitRuleID(1), hitClientID(1), 1); !errors.Is(err, impl.ErrInvalidHitID) {
		t.Fatalf("RecordHit(oversized hit) = %v, want %v", err, impl.ErrInvalidHitID)
	}
	if _, err := ledger.RecordHit("bad hit", hitRuleID(1), hitClientID(1), 1); !errors.Is(err, impl.ErrInvalidHitID) {
		t.Fatalf("RecordHit(whitespace hit) = %v, want %v", err, impl.ErrInvalidHitID)
	}
	if _, err := ledger.RecordHit(hitID(1), "", hitClientID(1), 1); !errors.Is(err, impl.ErrInvalidRuleID) {
		t.Fatalf("RecordHit(empty rule) = %v, want %v", err, impl.ErrInvalidRuleID)
	}
	if _, err := ledger.RecordHit(hitID(1), "bad rule", hitClientID(1), 1); !errors.Is(err, impl.ErrInvalidRuleID) {
		t.Fatalf("RecordHit(whitespace rule) = %v, want %v", err, impl.ErrInvalidRuleID)
	}
	if _, err := ledger.RecordHit(hitID(1), hitRuleID(1), "", 1); !errors.Is(err, impl.ErrInvalidClientID) {
		t.Fatalf("RecordHit(empty client) = %v, want %v", err, impl.ErrInvalidClientID)
	}
	if _, err := ledger.RecordHit(hitID(1), hitRuleID(1), "bad client", 1); !errors.Is(err, impl.ErrInvalidClientID) {
		t.Fatalf("RecordHit(whitespace client) = %v, want %v", err, impl.ErrInvalidClientID)
	}
	if _, err := ledger.RecordHit(hitID(1), hitRuleID(9), hitClientID(1), 1); !errors.Is(err, impl.ErrRuleUnknown) {
		t.Fatalf("RecordHit(unknown rule) = %v, want %v", err, impl.ErrRuleUnknown)
	}
	if _, err := ledger.RecordHit(hitID(1), hitRuleID(1), hitClientID(1), -1); !errors.Is(err, impl.ErrClockBackwards) {
		t.Fatalf("RecordHit(backwards time) = %v, want %v", err, impl.ErrClockBackwards)
	}
	stats := ledger.Stats()
	if stats.Invalid != 7 || stats.Recorded != 0 || stats.ActiveHits != 0 || stats.Clients != 0 {
		t.Fatalf("Stats() = %+v, want seven structural rejections and nothing recorded", stats)
	}
}

func TestRecordHitRejectsDuplicateAndUnknown(t *testing.T) {
	ledger := impl.NewWAFRuleHitLedger(hitConfig(8, 16, 8, 8, 2))
	mustInstallHitRule(t, ledger, hitRuleID(1), 10, 0)
	mustRecordHit(t, ledger, hitID(1), hitRuleID(1), hitClientID(1), 1)

	if _, err := ledger.RecordHit(hitID(1), hitRuleID(1), hitClientID(2), 2); !errors.Is(err, impl.ErrHitExists) {
		t.Fatalf("RecordHit(duplicate) = %v, want %v", err, impl.ErrHitExists)
	}
	if ledger.ClientCount() != 1 {
		t.Fatalf("ClientCount() = %d, want the rejected duplicate not to create a client", ledger.ClientCount())
	}
	mustRecordHit(t, ledger, hitID(2), hitRuleID(1), hitClientID(1), 3)
	rule, err := ledger.RuleReport(hitRuleID(1))
	if err != nil || rule.Hits != 2 || rule.Clients != 1 || rule.Attached != 2 {
		t.Fatalf("RuleReport() = %+v/%v, want two hits of one client", rule, err)
	}
	if _, err := ledger.RecordHit(hitID(3), hitRuleID(9), hitClientID(1), 4); !errors.Is(err, impl.ErrRuleUnknown) {
		t.Fatalf("RecordHit(unknown rule) = %v, want %v", err, impl.ErrRuleUnknown)
	}
	if stats := ledger.Stats(); stats.Recorded != 2 || stats.ActiveHits != 2 {
		t.Fatalf("Stats() = %+v, want two accepted hits", stats)
	}
}

func TestRemoveRuleRejectsInUse(t *testing.T) {
	ledger := impl.NewWAFRuleHitLedger(hitConfig(8, 16, 8, 8, 2))
	mustInstallHitRule(t, ledger, hitRuleID(1), 10, 0)
	mustRecordHit(t, ledger, hitID(1), hitRuleID(1), hitClientID(1), 1)

	if err := ledger.RemoveRule(hitRuleID(1)); !errors.Is(err, impl.ErrRuleInUse) {
		t.Fatalf("RemoveRule(active hit) = %v, want %v", err, impl.ErrRuleInUse)
	}
	if _, err := ledger.RetireHit(hitID(1), 2); err != nil {
		t.Fatalf("RetireHit() failed: %v", err)
	}
	if err := ledger.RemoveRule(hitRuleID(1)); !errors.Is(err, impl.ErrRuleInUse) {
		t.Fatalf("RemoveRule(retired hit attached) = %v, want %v", err, impl.ErrRuleInUse)
	}
	swept, err := ledger.Sweep(2)
	if err != nil {
		t.Fatalf("Sweep() failed: %v", err)
	}
	if swept.RemovedHits != 1 || swept.RemovedClients != 1 || swept.RemainingHits != 0 {
		t.Fatalf("Sweep() = %+v, want the retired hit and the empty client released", swept)
	}
	if err := ledger.RemoveRule(hitRuleID(1)); err != nil {
		t.Fatalf("RemoveRule(empty) = %v, want nil", err)
	}
	if ledger.RuleCount() != 0 || ledger.ClientCount() != 0 {
		t.Fatalf("gauges = rules %d, clients %d; want both zero", ledger.RuleCount(), ledger.ClientCount())
	}
	if err := ledger.RemoveRule(hitRuleID(1)); !errors.Is(err, impl.ErrRuleUnknown) {
		t.Fatalf("RemoveRule(already removed) = %v, want %v", err, impl.ErrRuleUnknown)
	}
	if stats := ledger.Stats(); stats.RemovedRules != 1 || stats.Swept != 1 || stats.RemovedClients != 1 {
		t.Fatalf("Stats() = %+v, want one removed rule and one swept hit", stats)
	}
}

func TestRuleAndHitBudgets(t *testing.T) {
	ledger := impl.NewWAFRuleHitLedger(hitConfig(2, 3, 4, 10, 2))
	mustInstallHitRule(t, ledger, hitRuleID(1), 10, 0)
	mustInstallHitRule(t, ledger, hitRuleID(2), 10, 1)
	if _, err := ledger.InstallRule(hitRuleID(3), 10, 2); !errors.Is(err, impl.ErrRuleBudget) {
		t.Fatalf("InstallRule(full table) = %v, want %v", err, impl.ErrRuleBudget)
	}
	mustRecordHit(t, ledger, hitID(1), hitRuleID(1), hitClientID(1), 2)
	mustRecordHit(t, ledger, hitID(2), hitRuleID(1), hitClientID(2), 3)
	mustRecordHit(t, ledger, hitID(3), hitRuleID(2), hitClientID(1), 4)
	if _, err := ledger.RecordHit(hitID(4), hitRuleID(2), hitClientID(2), 5); !errors.Is(err, impl.ErrHitBudget) {
		t.Fatalf("RecordHit(full budget) = %v, want %v", err, impl.ErrHitBudget)
	}
	if _, err := ledger.RetireHit(hitID(1), 6); err != nil {
		t.Fatalf("RetireHit() failed: %v", err)
	}
	if _, err := ledger.Sweep(6); err != nil {
		t.Fatalf("Sweep() failed: %v", err)
	}
	fourth := mustRecordHit(t, ledger, hitID(4), hitRuleID(2), hitClientID(2), 7)
	if fourth.Sequence != 4 {
		t.Fatalf("RecordHit(after sweep) = %+v, want sequence 4", fourth)
	}
	stats := ledger.Stats()
	if stats.Rules != 2 || stats.ActiveHits != 3 || stats.Recorded != 4 || stats.Swept != 1 || stats.Capacity != 3 {
		t.Fatalf("Stats() = %+v, want the hit budget released by the sweep", stats)
	}

	small := impl.NewWAFRuleHitLedger(hitConfig(8, 16, 2, 10, 2))
	mustInstallHitRule(t, small, hitRuleID(1), 10, 0)
	mustRecordHit(t, small, hitID(1), hitRuleID(1), hitClientID(1), 1)
	mustRecordHit(t, small, hitID(2), hitRuleID(1), hitClientID(2), 2)
	if _, err := small.RecordHit(hitID(3), hitRuleID(1), hitClientID(3), 3); !errors.Is(err, impl.ErrClientBudget) {
		t.Fatalf("RecordHit(full client table) = %v, want %v", err, impl.ErrClientBudget)
	}
	if stats := small.Stats(); stats.Clients != 2 || stats.Recorded != 2 || stats.ClientCapacity != 2 {
		t.Fatalf("Stats() = %+v, want two clients at the ceiling", stats)
	}
}

func TestClientHitLimitRejectsWithoutCounting(t *testing.T) {
	ledger := impl.NewWAFRuleHitLedger(hitConfig(8, 16, 8, 2, 2))
	mustInstallHitRule(t, ledger, hitRuleID(1), 10, 0)
	mustRecordHit(t, ledger, hitID(1), hitRuleID(1), hitClientID(1), 1)
	mustRecordHit(t, ledger, hitID(2), hitRuleID(1), hitClientID(1), 2)

	if _, err := ledger.RecordHit(hitID(3), hitRuleID(1), hitClientID(1), 3); !errors.Is(err, impl.ErrClientHitLimit) {
		t.Fatalf("RecordHit(over client limit) = %v, want %v", err, impl.ErrClientHitLimit)
	}
	client, err := ledger.ClientReport(hitClientID(1))
	if err != nil || client.Hits != 2 || client.Attached != 2 {
		t.Fatalf("ClientReport() = %+v/%v, want the rejected hit not to consume the limit", client, err)
	}
	if stats := ledger.Stats(); stats.Recorded != 2 || stats.ActiveHits != 2 {
		t.Fatalf("Stats() = %+v, want two accepted hits", stats)
	}
	mustRecordHit(t, ledger, hitID(3), hitRuleID(1), hitClientID(2), 4)
	if _, err := ledger.RetireHit(hitID(1), 5); err != nil {
		t.Fatalf("RetireHit() failed: %v", err)
	}
	fourth := mustRecordHit(t, ledger, hitID(4), hitRuleID(1), hitClientID(1), 6)
	if fourth.Sequence != 4 {
		t.Fatalf("RecordHit(after retire) = %+v, want sequence 4", fourth)
	}
	if client, err = ledger.ClientReport(hitClientID(1)); err != nil || client.Hits != 2 {
		t.Fatalf("ClientReport() = %+v/%v, want the limit available again", client, err)
	}
	if stats := ledger.Stats(); stats.Recorded != 4 || stats.ActiveHits != 3 {
		t.Fatalf("Stats() = %+v, want three active hits", stats)
	}
}

func TestSweepRetiredHitsAndClients(t *testing.T) {
	ledger := impl.NewWAFRuleHitLedger(hitConfig(8, 16, 8, 10, 2))
	mustInstallHitRule(t, ledger, hitRuleID(1), 100, 0)
	for i := 1; i <= 5; i++ {
		mustRecordHit(t, ledger, hitID(i), hitRuleID(1), hitClientID(i), int64(i))
	}
	for i := 1; i <= 3; i++ {
		if _, err := ledger.RetireHit(hitID(i), int64(5+i)); err != nil {
			t.Fatalf("RetireHit(%d) failed: %v", i, err)
		}
	}

	early, err := ledger.Sweep(5)
	if err != nil {
		t.Fatalf("Sweep(early) failed: %v", err)
	}
	if early.RemovedHits != 0 || early.RemainingHits != 3 || early.Hits != 2 || early.Clients != 5 {
		t.Fatalf("Sweep(early) = %+v, want nothing released", early)
	}
	first, err := ledger.Sweep(7)
	if err != nil {
		t.Fatalf("Sweep(first) failed: %v", err)
	}
	if first.RemovedHits != 2 || first.RemovedClients != 2 || first.RemainingHits != 1 {
		t.Fatalf("Sweep(first) = %+v, want two hits and two empty clients released", first)
	}
	rule, err := ledger.RuleReport(hitRuleID(1))
	if err != nil || rule.Attached != 3 || rule.Hits != 2 || rule.Clients != 2 {
		t.Fatalf("RuleReport() = %+v/%v, want two active of three attached hits", rule, err)
	}
	second, err := ledger.Sweep(8)
	if err != nil {
		t.Fatalf("Sweep(second) failed: %v", err)
	}
	if second.RemovedHits != 1 || second.RemovedClients != 1 || second.RemainingHits != 0 {
		t.Fatalf("Sweep(second) = %+v, want the last retired hit and its client released", second)
	}
	if second.Rules != 1 || second.Clients != 2 || second.Hits != 2 {
		t.Fatalf("Sweep(second) gauges = %+v, want one rule, two clients and two active hits", second)
	}
	stats := ledger.Stats()
	if stats.Swept != 3 || stats.RemovedClients != 3 || stats.ActiveHits != 2 || stats.Clients != 2 {
		t.Fatalf("Stats() = %+v, want three swept hits and three released clients", stats)
	}
}

func TestSnapshotRestorePreservesLedger(t *testing.T) {
	ledger := impl.NewWAFRuleHitLedger(hitConfig(8, 16, 8, 10, 2))
	mustInstallHitRule(t, ledger, hitRuleID(1), 3, 0)
	mustInstallHitRule(t, ledger, hitRuleID(2), 5, 1)
	mustRecordHit(t, ledger, hitID(1), hitRuleID(1), hitClientID(1), 2)
	mustRecordHit(t, ledger, hitID(2), hitRuleID(1), hitClientID(2), 3)
	mustRecordHit(t, ledger, hitID(3), hitRuleID(1), hitClientID(3), 4)
	mustRecordHit(t, ledger, hitID(4), hitRuleID(2), hitClientID(1), 5)
	if _, err := ledger.RetireHit(hitID(2), 6); err != nil {
		t.Fatalf("RetireHit() failed: %v", err)
	}
	if _, err := ledger.AcknowledgeRule(hitRuleID(1), 7); err != nil {
		t.Fatalf("AcknowledgeRule() failed: %v", err)
	}

	snapshot, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}
	mustRecordHit(t, ledger, hitID(5), hitRuleID(2), hitClientID(2), 8)
	if _, err := ledger.RetireHit(hitID(1), 9); err != nil {
		t.Fatalf("RetireHit(after snapshot) failed: %v", err)
	}
	if _, err := ledger.Sweep(10); err != nil {
		t.Fatalf("Sweep() failed: %v", err)
	}

	if err := ledger.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if ledger.RuleCount() != 2 || ledger.ClientCount() != 3 || ledger.HitCount() != 3 || ledger.Sequence() != 4 {
		t.Fatalf("gauges after restore = rules %d, clients %d, hits %d, sequence %d; want 2, 3, 3, 4",
			ledger.RuleCount(), ledger.ClientCount(), ledger.HitCount(), ledger.Sequence())
	}
	first, err := ledger.RuleReport(hitRuleID(1))
	if err != nil || first.Hits != 2 || first.Clients != 2 || first.Attached != 3 || first.Alerted || first.Alerts != 1 || first.NextAlertAt != 6 {
		t.Fatalf("restored first rule = %+v/%v, want two active of three attached hits with one acknowledged alert", first, err)
	}
	second, err := ledger.RuleReport(hitRuleID(2))
	if err != nil || second.Hits != 1 || second.Clients != 1 || second.Attached != 1 || second.NextAlertAt != 5 {
		t.Fatalf("restored second rule = %+v/%v, want one active hit", second, err)
	}
	firstClient, err := ledger.ClientReport(hitClientID(1))
	if err != nil || firstClient.Hits != 2 || firstClient.Rules != 2 || firstClient.Attached != 2 {
		t.Fatalf("restored first client = %+v/%v, want two hits of two rules", firstClient, err)
	}
	secondClient, err := ledger.ClientReport(hitClientID(2))
	if err != nil || secondClient.Hits != 0 || secondClient.Rules != 0 || secondClient.Attached != 1 {
		t.Fatalf("restored second client = %+v/%v, want the retired hit still attached", secondClient, err)
	}
	if err := ledger.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if ledger.RuleCount() != 2 || ledger.ClientCount() != 3 || ledger.HitCount() != 3 {
		t.Fatalf("gauges after broken restore = rules %d, clients %d, hits %d; want 2, 3, 3",
			ledger.RuleCount(), ledger.ClientCount(), ledger.HitCount())
	}
	fifth := mustRecordHit(t, ledger, hitID(5), hitRuleID(2), hitClientID(2), 11)
	if fifth.Sequence != 5 {
		t.Fatalf("RecordHit(after restore) = %+v, want sequence 5", fifth)
	}
	if _, err := ledger.RetireHit(hitID(1), 12); err != nil {
		t.Fatalf("RetireHit(after restore) failed: %v", err)
	}
	first, err = ledger.RuleReport(hitRuleID(1))
	if err != nil || first.Hits != 1 || first.Retired != 2 {
		t.Fatalf("first rule after restore = %+v/%v, want one active hit and two retirements", first, err)
	}
	stats := ledger.Stats()
	if stats.Recorded != 5 || stats.Retired != 2 || stats.Acknowledged != 1 || stats.Alerts != 1 || stats.Restores != 1 {
		t.Fatalf("Stats() = %+v, want the restored counters continued by the follow-up operations", stats)
	}
}

func TestConcurrentDistinctHitsCountOnce(t *testing.T) {
	ledger := impl.NewWAFRuleHitLedger(hitConfig(8, 64, 64, 8, 4))
	mustInstallHitRule(t, ledger, hitRuleID(1), 100, 0)

	const workers = 16
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			record, err := ledger.RecordHit(hitID(i+1), hitRuleID(1), hitClientID(i+1), 1)
			if err != nil {
				errs <- fmt.Errorf("RecordHit(%q): %w", hitID(i+1), err)
				return
			}
			if record.Rule != hitRuleID(1) || record.Client != hitClientID(i+1) || record.Retired {
				errs <- fmt.Errorf("RecordHit(%q) = %+v, want a fresh hit", hitID(i+1), record)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	if failed := len(errs); failed != 0 {
		t.Fatalf("%d concurrent hits failed: %v", failed, <-errs)
	}

	rule, err := ledger.RuleReport(hitRuleID(1))
	if err != nil || rule.Hits != workers || rule.Clients != workers || rule.Attached != workers || rule.Alerted {
		t.Fatalf("RuleReport() = %+v/%v, want %d hits of %d clients", rule, err, workers, workers)
	}
	stats := ledger.Stats()
	if stats.Recorded != workers || stats.Clients != workers || stats.ActiveHits != workers || stats.Sequence != workers {
		t.Fatalf("Stats() = %+v, want %d recorded hits", stats, workers)
	}
	for i := 0; i < workers; i++ {
		report, err := ledger.HitReport(hitID(i + 1))
		if err != nil || report.Sequence != uint64(i+1) || report.Retired {
			t.Fatalf("HitReport(%q) = %+v/%v, want sequence %d", hitID(i+1), report, err, i+1)
		}
	}
}
