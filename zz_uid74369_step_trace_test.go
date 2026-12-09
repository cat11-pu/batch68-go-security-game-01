package task

import (
	"fmt"
	"testing"
)

func uid74369OrderedShowRules(count int) []PolicyRule {
	rules := make([]PolicyRule, count)
	for index := 0; index < count; index++ {
		rules[index] = PolicyRule{
			RuleID:    fmt.Sprintf("scan-rule-%02d", index),
			Command:   "show",
			Arguments: []string{fmt.Sprintf("arg-%02d", index)},
			Allow:     true,
		}
	}
	return rules
}

func TestUid74369ScanStepSamplingAtThreshold(t *testing.T) {
	cfg := AuthzConfig{
		MaxCommandBytes:    128,
		MaxArguments:       8,
		MaxRules:           16,
		MaxEvaluationSteps: 10,
		AvailableServices:  []string{"exec"},
	}
	a := NewTacacsCommandAuthorization(cfg)
	if _, err := a.InstallRules(uid74369OrderedShowRules(10)); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Authenticate("trace-session", "alice"); err != nil {
		t.Fatal(err)
	}

	samples := make([]int, 10)
	maxSteps := 0
	for index := 0; index < 10; index++ {
		argument := fmt.Sprintf("arg-%02d", index)
		pending, err := a.Begin("trace-session", uint64(index+1), CommandRequest{
			Command:   "show",
			Arguments: []string{argument},
			Service:   "exec",
		})
		if err != nil {
			t.Fatalf("Begin %d: %v", index, err)
		}
		decision, err := a.Decide(pending.PendingID)
		if err != nil {
			t.Fatalf("Decide %d: %v", index, err)
		}
		samples[index] = a.lastScanSteps
		if samples[index] > maxSteps {
			maxSteps = samples[index]
		}
		wantRule := fmt.Sprintf("scan-rule-%02d", index)
		if !decision.Allowed || decision.RuleID != wantRule {
			t.Fatalf("case %d decision = %+v, want %s", index, decision, wantRule)
		}
		if samples[index] != index+1 {
			t.Fatalf("case %d scan steps = %d, want install-order position %d", index, samples[index], index+1)
		}
		t.Logf("sample case=%02d firstHit=%s scanSteps=%d", index, decision.RuleID, samples[index])
	}

	if maxSteps > 10 {
		t.Fatalf("max scan steps = %d, threshold is 10", maxSteps)
	}
	t.Logf("scan-step samples=%v max=%d threshold=10", samples, maxSteps)

	over := NewTacacsCommandAuthorization(cfg)
	if _, err := over.InstallRules(uid74369OrderedShowRules(11)); err != nil {
		t.Fatal(err)
	}
	if _, err := over.Authenticate("trace-over", "alice"); err != nil {
		t.Fatal(err)
	}
	pending, err := over.Begin("trace-over", 1, CommandRequest{
		Command:   "show",
		Arguments: []string{"arg-10"},
		Service:   "exec",
	})
	if err != nil {
		t.Fatal(err)
	}
	decision, err := over.Decide(pending.PendingID)
	if err != nil {
		t.Fatal(err)
	}
	if decision.Allowed || decision.RuleID != ruleIDEvaluationBudget {
		t.Fatalf("over-threshold decision = %+v, want evaluation-budget", decision)
	}
	if over.lastScanSteps != 10 {
		t.Fatalf("budget stop sample = %d, want 10 fully scanned rules", over.lastScanSteps)
	}
	t.Logf("over-threshold sample: stopped after %d rules and returned %s", over.lastScanSteps, decision.RuleID)
}

func BenchmarkUid74369TenthRuleScan(b *testing.B) {
	cfg := AuthzConfig{
		MaxCommandBytes:    128,
		MaxArguments:       8,
		MaxRules:           16,
		MaxEvaluationSteps: 10,
		AvailableServices:  []string{"exec"},
	}
	rules := uid74369OrderedShowRules(10)
	snapshot := &ruleSetSnapshot{generation: 1, rules: rules}
	pending := &pendingRequest{
		sessionID:  "bench-session",
		command:    "show",
		arguments:  []string{"arg-09"},
		service:    "exec",
		sequence:   1,
		generation: 1,
		rules:      snapshot,
	}

	b.ReportAllocs()
	b.ResetTimer()
	for index := 0; index < b.N; index++ {
		decision, steps := evaluateAuthorization(snapshot, pending, cfg)
		if !decision.Allowed || decision.RuleID != "scan-rule-09" || steps != 10 {
			b.Fatalf("decision=%+v steps=%d", decision, steps)
		}
	}
}
