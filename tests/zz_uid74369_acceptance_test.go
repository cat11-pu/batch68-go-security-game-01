package task

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch68-go-safety-auth-03"
)

type uid74369Case struct {
	name          string
	args          []string
	wantAllowed   bool
	wantRule      string
	wantArgs      []string
	wantRewritten bool
}

func uid74369AcceptanceConfig() impl.AuthzConfig {
	return impl.AuthzConfig{
		MaxCommandBytes:    256,
		MaxArguments:       16,
		MaxRules:           32,
		MaxEvaluationSteps: 10,
		AvailableServices:  []string{"exec", "config"},
	}
}

func uid74369AcceptanceRules() []impl.PolicyRule {
	return []impl.PolicyRule{
		{
			RuleID:          "acc-show-version",
			Command:         "show",
			Arguments:       []string{"version"},
			Allow:           true,
			AddArguments:    []string{"--audited"},
			RemoveArguments: []string{"--debug"},
		},
		{
			RuleID:       "acc-show-interfaces",
			Command:      "show",
			Arguments:    []string{"interfaces"},
			Allow:        true,
			AddArguments: []string{"--format=json"},
		},
		{
			RuleID:       "acc-show-interface",
			Command:      "show",
			Arguments:    []string{"interface"},
			Allow:        true,
			AddArguments: []string{"--audited"},
		},
		{RuleID: "acc-show-running-config", Command: "show", Arguments: []string{"running-config"}, Allow: true},
		{RuleID: "acc-show-clock", Command: "show", Arguments: []string{"clock"}, Allow: true},
		{RuleID: "acc-show-sessions", Command: "show", Arguments: []string{"sessions"}, Allow: true},
		{
			RuleID:       "acc-show-users",
			Command:      "show",
			Arguments:    []string{"users"},
			Allow:        true,
			AddArguments: []string{"--audited"},
		},
		{RuleID: "acc-deny-reset", Command: "show", Arguments: []string{"reset"}},
		{RuleID: "acc-deny-clear", Command: "show", Arguments: []string{"clear"}},
		{RuleID: "acc-deny-delete", Command: "show", Arguments: []string{"delete"}},
	}
}

func uid74369AcceptanceCases() []uid74369Case {
	return []uid74369Case{
		{
			name:          "read-only-version-rewrites-audit",
			args:          []string{"version", "--debug"},
			wantAllowed:   true,
			wantRule:      "acc-show-version",
			wantArgs:      []string{"version", "--audited"},
			wantRewritten: true,
		},
		{
			name:          "read-only-interfaces-appends-format",
			args:          []string{"interfaces", "ethernet0"},
			wantAllowed:   true,
			wantRule:      "acc-show-interfaces",
			wantArgs:      []string{"interfaces", "ethernet0", "--format=json"},
			wantRewritten: true,
		},
		{
			name:          "read-only-interface-prefix-keeps-trailing-token",
			args:          []string{"interface", "eth0"},
			wantAllowed:   true,
			wantRule:      "acc-show-interface",
			wantArgs:      []string{"interface", "eth0", "--audited"},
			wantRewritten: true,
		},
		{
			name:        "read-only-running-config-no-rewrite",
			args:        []string{"running-config"},
			wantAllowed: true,
			wantRule:    "acc-show-running-config",
			wantArgs:    []string{"running-config"},
		},
		{
			name:        "read-only-clock",
			args:        []string{"clock"},
			wantAllowed: true,
			wantRule:    "acc-show-clock",
			wantArgs:    []string{"clock"},
		},
		{
			name:        "read-only-sessions",
			args:        []string{"sessions"},
			wantAllowed: true,
			wantRule:    "acc-show-sessions",
			wantArgs:    []string{"sessions"},
		},
		{
			name:          "read-only-users-with-audit",
			args:          []string{"users", "alice"},
			wantAllowed:   true,
			wantRule:      "acc-show-users",
			wantArgs:      []string{"users", "alice", "--audited"},
			wantRewritten: true,
		},
		{
			name:        "destructive-reset-after-read-only-show-is-denied",
			args:        []string{"reset", "--force"},
			wantAllowed: false,
			wantRule:    "acc-deny-reset",
		},
		{
			name:        "destructive-clear-is-denied",
			args:        []string{"clear", "counters"},
			wantAllowed: false,
			wantRule:    "acc-deny-clear",
		},
		{
			name:        "destructive-delete-is-denied",
			args:        []string{"delete", "/etc/passwd"},
			wantAllowed: false,
			wantRule:    "acc-deny-delete",
		},
	}
}

func TestUid74369AcceptanceTenSameCommandFirstHits(t *testing.T) {
	a := impl.NewTacacsCommandAuthorization(uid74369AcceptanceConfig())
	if _, err := a.Authenticate("acc-session", "alice"); err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if generation, err := a.InstallRules(uid74369AcceptanceRules()); err != nil || generation != 1 {
		t.Fatalf("InstallRules generation=%d err=%v", generation, err)
	}

	cases := uid74369AcceptanceCases()
	if len(cases) != 10 {
		t.Fatalf("case count = %d, want 10", len(cases))
	}

	falseAllows := 0
	falseDenies := 0
	wrongFirstHits := 0
	executions := 0

	for index, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pending, err := a.Begin("acc-session", uint64(index+1), impl.CommandRequest{
				Command:   "show",
				Arguments: tc.args,
				Service:   "exec",
				Protocol:  "ssh",
			})
			if err != nil {
				t.Fatalf("Begin: %v", err)
			}
			if pending.Generation != 1 || pending.Sequence != uint64(index+1) {
				t.Fatalf("pending = %+v, want generation 1 sequence %d", pending, index+1)
			}

			decision, err := a.Decide(pending.PendingID)
			if err != nil {
				t.Fatalf("Decide: %v", err)
			}

			if decision.Allowed != tc.wantAllowed {
				if tc.wantAllowed {
					falseDenies++
				} else {
					falseAllows++
				}
				t.Errorf("Allowed=%v, want %v; decision=%+v", decision.Allowed, tc.wantAllowed, decision)
			}
			if decision.RuleID != tc.wantRule {
				wrongFirstHits++
				t.Errorf("RuleID=%q, want first hit %q; decision=%+v", decision.RuleID, tc.wantRule, decision)
			}
			if decision.Generation != 1 || decision.Sequence != uint64(index+1) {
				t.Errorf("decision generation/sequence = %d/%d, want 1/%d", decision.Generation, decision.Sequence, index+1)
			}
			if decision.Rewritten != tc.wantRewritten {
				t.Errorf("Rewritten=%v, want %v", decision.Rewritten, tc.wantRewritten)
			}
			if !tc.wantAllowed && len(decision.Arguments) != 0 {
				t.Errorf("denied arguments = %v, want empty vector", decision.Arguments)
			}

			applied, err := a.ApplyRewrites(decision, tc.args)
			if tc.wantAllowed {
				if err != nil {
					t.Fatalf("ApplyRewrites: %v", err)
				}
				if !slices.Equal(applied, tc.wantArgs) {
					t.Errorf("applied vector = %v, want %v", applied, tc.wantArgs)
				}
				executions++
			} else if !errors.Is(err, impl.ErrInvalidRequest) {
				t.Errorf("ApplyRewrites denied error = %v, want ErrInvalidRequest", err)
			}

			count, err := a.PendingCount("acc-session")
			if err != nil || count != 0 {
				t.Errorf("PendingCount = %d/%v, want 0", count, err)
			}
		})
	}

	if falseAllows != 0 || falseDenies != 0 || wrongFirstHits != 0 {
		t.Fatalf("first-hit precision failures: falseAllow=%d falseDeny=%d wrongFirstHit=%d", falseAllows, falseDenies, wrongFirstHits)
	}
	if executions != 7 {
		t.Fatalf("downstream executions = %d, want 7 allowed cases", executions)
	}

	stats := a.Stats()
	if stats.Sessions != 1 || stats.Allowed != 7 || stats.Denied != 3 || stats.Evaluations != 10 || stats.Generations != 1 || stats.BudgetRejected != 0 {
		t.Fatalf("stats = %+v", stats)
	}

	trail, err := a.AuditTrail("acc-session")
	if err != nil {
		t.Fatalf("AuditTrail: %v", err)
	}
	if len(trail) != 10 {
		t.Fatalf("audit length = %d, want 10", len(trail))
	}
	for index, tc := range cases {
		if trail[index].RuleID != tc.wantRule || trail[index].Sequence != uint64(index+1) {
			t.Fatalf("audit[%d] = %+v, want %s sequence %d", index, trail[index], tc.wantRule, index+1)
		}
	}

	applied, _ := a.ApplyRewrites(trail[0], cases[0].args)
	applied[0] = "mutated"
	trailAgain, err := a.AuditTrail("acc-session")
	if err != nil {
		t.Fatalf("AuditTrail second read: %v", err)
	}
	if !slices.Equal(trailAgain[0].Arguments, cases[0].wantArgs) {
		t.Fatalf("audit vector aliased caller mutation: %v, want %v", trailAgain[0].Arguments, cases[0].wantArgs)
	}
	t.Logf("acceptance face 2 sampled 10/10 same-command cases: 0 false allow, 0 false deny, 0 wrong first hit; rewrite vectors delivered whole")
}

func TestUid74369AcceptanceGenerationSnapshotFrozenAcrossReplace(t *testing.T) {
	a := impl.NewTacacsCommandAuthorization(uid74369AcceptanceConfig())
	if _, err := a.Authenticate("gen-session", "alice"); err != nil {
		t.Fatal(err)
	}

	oldRules := []impl.PolicyRule{{
		RuleID:       "old-permit-show-version",
		Command:      "show",
		Arguments:    []string{"version"},
		Allow:        true,
		AddArguments: []string{"--old-audited"},
	}}
	if generation, err := a.InstallRules(oldRules); err != nil || generation != 1 {
		t.Fatalf("old InstallRules generation=%d err=%v", generation, err)
	}

	pending, err := a.Begin("gen-session", 1, impl.CommandRequest{
		Command:   "show",
		Arguments: []string{"version", "--debug"},
		Service:   "exec",
	})
	if err != nil {
		t.Fatal(err)
	}
	if pending.Generation != 1 {
		t.Fatalf("pending generation = %d, want frozen generation 1", pending.Generation)
	}
	view, err := a.Session("gen-session")
	if err != nil {
		t.Fatal(err)
	}
	if view.Generation != 1 {
		t.Fatalf("session view generation = %d, want last bound generation 1", view.Generation)
	}

	newRules := []impl.PolicyRule{{
		RuleID:    "new-deny-show-version",
		Command:   "show",
		Arguments: []string{"version"},
	}}
	if generation, err := a.InstallRules(newRules); err != nil || generation != 2 {
		t.Fatalf("new InstallRules generation=%d err=%v", generation, err)
	}

	decision, err := a.Decide(pending.PendingID)
	if err != nil {
		t.Fatal(err)
	}
	if !decision.Allowed || decision.RuleID != "old-permit-show-version" || decision.Generation != 1 {
		t.Fatalf("cross-generation decision = %+v, want old generation permit", decision)
	}
	wantArguments := []string{"version", "--debug", "--old-audited"}
	if !slices.Equal(decision.Arguments, wantArguments) || !decision.Rewritten {
		t.Fatalf("old-generation rewrite = %v rewritten=%v, want %v", decision.Arguments, decision.Rewritten, wantArguments)
	}
	applied, err := a.ApplyRewrites(decision, []string{"version", "--debug"})
	if err != nil || !slices.Equal(applied, wantArguments) {
		t.Fatalf("ApplyRewrites = %v/%v, want %v", applied, err, wantArguments)
	}

	nextPending, err := a.Begin("gen-session", 2, impl.CommandRequest{
		Command:   "show",
		Arguments: []string{"version"},
		Service:   "exec",
	})
	if err != nil {
		t.Fatal(err)
	}
	if nextPending.Generation != 2 {
		t.Fatalf("new pending generation = %d, want 2", nextPending.Generation)
	}
	nextDecision, err := a.Decide(nextPending.PendingID)
	if err != nil {
		t.Fatal(err)
	}
	if nextDecision.Allowed || nextDecision.RuleID != "new-deny-show-version" || nextDecision.Generation != 2 {
		t.Fatalf("new-generation decision = %+v, want generation 2 deny", nextDecision)
	}
	if count, err := a.PendingCount("gen-session"); err != nil || count != 0 {
		t.Fatalf("pending count = %d/%v, want 0", count, err)
	}
	t.Log("generation interleaving reproduced and fixed: old pending evaluated exclusively against generation 1")
}

func TestUid74369AcceptanceEmptyRulesAndUnavailableFailClosed(t *testing.T) {
	a := impl.NewTacacsCommandAuthorization(uid74369AcceptanceConfig())
	if _, err := a.Authenticate("fail-closed", "alice"); err != nil {
		t.Fatal(err)
	}

	beginAndDecide := func(sequence uint64, service string) impl.Decision {
		t.Helper()
		pending, err := a.Begin("fail-closed", sequence, impl.CommandRequest{
			Command:   "show",
			Arguments: []string{"version"},
			Service:   service,
		})
		if err != nil {
			t.Fatalf("Begin(%d,%q): %v", sequence, service, err)
		}
		decision, err := a.Decide(pending.PendingID)
		if err != nil {
			t.Fatalf("Decide(%d): %v", sequence, err)
		}
		return decision
	}

	first := beginAndDecide(1, "exec")
	if first.Allowed || first.RuleID != "default-deny" || first.Generation != 0 {
		t.Fatalf("decision before install = %+v, want generation 0 default deny", first)
	}

	generation, err := a.InstallRules(nil)
	if err != nil || generation != 1 {
		t.Fatalf("InstallRules(nil) generation=%d err=%v", generation, err)
	}
	second := beginAndDecide(2, "exec")
	if second.Allowed || second.RuleID != "default-deny" || second.Generation != 1 {
		t.Fatalf("decision with empty generation = %+v, want generation 1 default deny", second)
	}

	if _, err := a.InstallRules(uid74369AcceptanceRules()); err != nil {
		t.Fatal(err)
	}
	shell := beginAndDecide(3, "shell")
	if shell.Allowed || shell.RuleID != "service-unavailable" {
		t.Fatalf("shell service decision = %+v, want service-unavailable deny", shell)
	}
	blankService := beginAndDecide(4, "")
	if blankService.Allowed || blankService.RuleID != "service-unavailable" {
		t.Fatalf("blank service decision = %+v, want service-unavailable deny", blankService)
	}

	stats := a.Stats()
	if stats.Allowed != 0 || stats.Denied != 4 || stats.Evaluations != 4 {
		t.Fatalf("stats = %+v, want four fail-closed denials", stats)
	}
	if count, err := a.PendingCount("fail-closed"); err != nil || count != 0 {
		t.Fatalf("pending count = %d/%v, want 0", count, err)
	}
	t.Log("empty rule set and unavailable/blank service both fail closed; all pending counts returned to zero")
}

func TestUid74369AcceptanceBudgetTenStepBoundary(t *testing.T) {
	buildRules := func(count int) []impl.PolicyRule {
		rules := make([]impl.PolicyRule, count)
		for index := 0; index < count; index++ {
			rules[index] = impl.PolicyRule{
				RuleID:    fmt.Sprintf("budget-rule-%02d", index),
				Command:   "budget",
				Arguments: []string{fmt.Sprintf("arg-%02d", index)},
				Allow:     true,
			}
		}
		return rules
	}

	withinBudget := impl.NewTacacsCommandAuthorization(uid74369AcceptanceConfig())
	if _, err := withinBudget.Authenticate("budget-ok", "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := withinBudget.InstallRules(buildRules(10)); err != nil {
		t.Fatal(err)
	}
	pending, err := withinBudget.Begin("budget-ok", 1, impl.CommandRequest{
		Command:   "budget",
		Arguments: []string{"arg-09"},
		Service:   "exec",
	})
	if err != nil {
		t.Fatal(err)
	}
	decision, err := withinBudget.Decide(pending.PendingID)
	if err != nil {
		t.Fatal(err)
	}
	if !decision.Allowed || decision.RuleID != "budget-rule-09" {
		t.Fatalf("tenth rule decision = %+v, want exact tenth first hit", decision)
	}

	overBudget := impl.NewTacacsCommandAuthorization(uid74369AcceptanceConfig())
	if _, err := overBudget.Authenticate("budget-over", "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := overBudget.InstallRules(buildRules(11)); err != nil {
		t.Fatal(err)
	}
	overPending, err := overBudget.Begin("budget-over", 1, impl.CommandRequest{
		Command:   "budget",
		Arguments: []string{"arg-10"},
		Service:   "exec",
	})
	if err != nil {
		t.Fatal(err)
	}
	overDecision, err := overBudget.Decide(overPending.PendingID)
	if err != nil {
		t.Fatal(err)
	}
	if overDecision.Allowed || overDecision.RuleID != "evaluation-budget" {
		t.Fatalf("eleventh step decision = %+v, want evaluation-budget rejection", overDecision)
	}
	if applied, err := overBudget.ApplyRewrites(overDecision, []string{"arg-10"}); !errors.Is(err, impl.ErrInvalidRequest) || applied != nil {
		t.Fatalf("budget rejection downstream = %v/%v, want ErrInvalidRequest and nil vector", applied, err)
	}
	stats := overBudget.Stats()
	if stats.Denied != 1 || stats.BudgetRejected != 1 || stats.Allowed != 0 {
		t.Fatalf("over-budget stats = %+v", stats)
	}
	if count, err := overBudget.PendingCount("budget-over"); err != nil || count != 0 {
		t.Fatalf("pending count = %d/%v, want 0", count, err)
	}
	t.Log("budget boundary sampled: rule 10/10 permits its first hit; step 11 is rejected as evaluation-budget and never executed")
}

func TestUid74369AcceptanceConcurrentDecideIsExactlyOnce(t *testing.T) {
	a := impl.NewTacacsCommandAuthorization(uid74369AcceptanceConfig())
	if _, err := a.Authenticate("once-session", "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.InstallRules(uid74369AcceptanceRules()); err != nil {
		t.Fatal(err)
	}
	pending, err := a.Begin("once-session", 1, impl.CommandRequest{
		Command:   "show",
		Arguments: []string{"version"},
		Service:   "exec",
	})
	if err != nil {
		t.Fatal(err)
	}

	const workers = 32
	var successes atomic.Int32
	var unknowns atomic.Int32
	var unexpected atomic.Int32
	start := make(chan struct{})
	var wg sync.WaitGroup
	for index := 0; index < workers; index++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			decision, err := a.Decide(pending.PendingID)
			switch {
			case err == nil && decision.Allowed && decision.RuleID == "acc-show-version":
				successes.Add(1)
			case errors.Is(err, impl.ErrPendingUnknown):
				unknowns.Add(1)
			default:
				unexpected.Add(1)
				t.Errorf("unexpected Decide result: decision=%+v err=%v", decision, err)
			}
		}()
	}
	close(start)
	wg.Wait()

	if successes.Load() != 1 || unknowns.Load() != workers-1 || unexpected.Load() != 0 {
		t.Fatalf("concurrent Decide: success=%d unknown=%d unexpected=%d", successes.Load(), unknowns.Load(), unexpected.Load())
	}
	stats := a.Stats()
	if stats.Evaluations != 1 || stats.Allowed != 1 || stats.Denied != 0 {
		t.Fatalf("stats after concurrent Decide = %+v", stats)
	}
	if count, err := a.PendingCount("once-session"); err != nil || count != 0 {
		t.Fatalf("pending count = %d/%v, want 0", count, err)
	}
}

func uid74369AlternateRules() []impl.PolicyRule {
	return []impl.PolicyRule{
		{
			RuleID:       "alt-permit-show-version",
			Command:      "show",
			Arguments:    []string{"version"},
			Allow:        true,
			AddArguments: []string{"--alt-audited"},
		},
		{RuleID: "alt-deny-all-show", Command: "show"},
	}
}

func TestUid74369AcceptanceConcurrentSessionsAndGenerations(t *testing.T) {
	a := impl.NewTacacsCommandAuthorization(uid74369AcceptanceConfig())
	if _, err := a.InstallRules(uid74369AcceptanceRules()); err != nil {
		t.Fatal(err)
	}

	const workers = 24
	const rounds = 12
	const installers = 2
	const installsPerInstaller = 64
	cases := uid74369AcceptanceCases()

	var wg sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			sessionID := fmt.Sprintf("stress-session-%02d", worker)
			if _, err := a.Authenticate(sessionID, fmt.Sprintf("user-%02d", worker)); err != nil {
				t.Errorf("Authenticate(%s): %v", sessionID, err)
				return
			}
			for round := 0; round < rounds; round++ {
				testCase := cases[round%len(cases)]
				pending, err := a.Begin(sessionID, uint64(round+1), impl.CommandRequest{
					Command:   "show",
					Arguments: testCase.args,
					Service:   "exec",
					Protocol:  "ssh",
				})
				if err != nil {
					t.Errorf("worker %d round %d Begin: %v", worker, round, err)
					return
				}
				decision, err := a.Decide(pending.PendingID)
				if err != nil {
					t.Errorf("worker %d round %d Decide: %v", worker, round, err)
					return
				}
				if decision.Generation != pending.Generation {
					t.Errorf("worker %d round %d generation mixed: pending=%d decision=%d", worker, round, pending.Generation, decision.Generation)
				}
				if decision.Sequence != uint64(round+1) || decision.SessionID != sessionID {
					t.Errorf("worker %d round %d decision envelope = %+v", worker, round, decision)
				}
			}
		}(worker)
	}

	for installer := 0; installer < installers; installer++ {
		wg.Add(1)
		go func(installer int) {
			defer wg.Done()
			for round := 0; round < installsPerInstaller; round++ {
				rules := uid74369AcceptanceRules()
				if (round+installer)%2 == 1 {
					rules = uid74369AlternateRules()
				}
				if _, err := a.InstallRules(rules); err != nil {
					t.Errorf("installer %d round %d InstallRules: %v", installer, round, err)
					return
				}
			}
		}(installer)
	}

	wg.Wait()

	for worker := 0; worker < workers; worker++ {
		sessionID := fmt.Sprintf("stress-session-%02d", worker)
		count, err := a.PendingCount(sessionID)
		if err != nil || count != 0 {
			t.Errorf("session %s pending count = %d/%v, want 0", sessionID, count, err)
		}
		trail, err := a.AuditTrail(sessionID)
		if err != nil {
			t.Errorf("AuditTrail(%s): %v", sessionID, err)
			continue
		}
		if len(trail) != rounds {
			t.Errorf("session %s audit length = %d, want %d", sessionID, len(trail), rounds)
		}
		for round, decision := range trail {
			if decision.Sequence != uint64(round+1) {
				t.Errorf("session %s audit[%d] sequence = %d", sessionID, round, decision.Sequence)
				break
			}
		}
	}

	stats := a.Stats()
	wantEvaluations := workers * rounds
	if stats.Evaluations != wantEvaluations {
		t.Fatalf("Evaluations = %d, want %d; stats=%+v", stats.Evaluations, wantEvaluations, stats)
	}
	if stats.Allowed+stats.Denied != stats.Evaluations {
		t.Fatalf("decision counters do not close: allowed=%d denied=%d evaluations=%d", stats.Allowed, stats.Denied, stats.Evaluations)
	}
	wantGenerations := 1 + installers*installsPerInstaller
	if stats.Generations != wantGenerations {
		t.Fatalf("Generations = %d, want %d", stats.Generations, wantGenerations)
	}
	t.Logf("stress ok: %d sessions x %d decisions with %d concurrent rule replacements; no errors, races handled by -race, pending maps returned to zero", workers, rounds, installers*installsPerInstaller)
}

func TestUid74369AcceptanceBoundaryVectors(t *testing.T) {
	a := impl.NewTacacsCommandAuthorization(uid74369AcceptanceConfig())
	normalized, err := a.NormalizeArguments([]string{"", " show ", "show", " show ", ""})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(normalized, []string{"show", "show", "show"}) {
		t.Fatalf("normalized duplicates/empty = %v", normalized)
	}

	strict := impl.NewTacacsCommandAuthorization(impl.AuthzConfig{
		MaxCommandBytes:    128,
		MaxArguments:       8,
		MaxRules:           2,
		MaxEvaluationSteps: 10,
		AvailableServices:  []string{"exec"},
	})
	if _, err := strict.NormalizeArguments([]string{strings.Repeat("a", 128)}); err != nil {
		t.Errorf("128-byte token rejected: %v", err)
	}
	if _, err := strict.NormalizeArguments([]string{strings.Repeat("a", 129)}); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Errorf("129-byte token error = %v, want ErrBudgetExceeded", err)
	}
	if _, err := strict.NormalizeArguments(make([]string, 9)); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Errorf("9 arguments error = %v, want ErrBudgetExceeded", err)
	}
	if _, err := strict.NormalizeArguments([]string{"a", "b", "c", "d", "e", "f", "g", "h"}); err != nil {
		t.Errorf("8 arguments rejected: %v", err)
	}

	rules := uid74369AcceptanceRules()
	if _, err := a.InstallRules(rules); err != nil {
		t.Fatal(err)
	}
	rules[0].Arguments[0] = "mutated-pattern"
	rules[0].AddArguments[0] = "--mutated-add"
	if _, err := a.Authenticate("copy-session", "alice"); err != nil {
		t.Fatal(err)
	}
	pending, err := a.Begin("copy-session", 1, impl.CommandRequest{
		Command:   "show",
		Arguments: []string{"version", "--debug"},
		Service:   "exec",
	})
	if err != nil {
		t.Fatal(err)
	}
	decision, err := a.Decide(pending.PendingID)
	if err != nil {
		t.Fatal(err)
	}
	if decision.RuleID != "acc-show-version" || !slices.Equal(decision.Arguments, []string{"version", "--audited"}) {
		t.Fatalf("install input aliasing changed snapshot: %+v", decision)
	}
}

func TestUid74369AcceptanceApplyRewritesAlwaysDeliversDecisionVector(t *testing.T) {
	a := impl.NewTacacsCommandAuthorization(uid74369AcceptanceConfig())
	if _, err := a.Authenticate("rewrite-vector-session", "alice"); err != nil {
		t.Fatal(err)
	}

	rules := []impl.PolicyRule{
		{
			RuleID:          "remove-one-token",
			Command:         "show",
			Arguments:       []string{"version"},
			Allow:           true,
			RemoveArguments: []string{"--debug"},
		},
		{
			RuleID:          "remove-all-tokens",
			Command:         "show",
			Arguments:       []string{"trace"},
			Allow:           true,
			RemoveArguments: []string{"trace", "--quiet"},
		},
		{RuleID: "deny-danger", Command: "show", Arguments: []string{"danger"}},
		{RuleID: "bare-allow", Command: "show", Arguments: []string{"bare"}, Allow: true},
		{RuleID: "empty-allow", Command: "show", Allow: true},
	}
	if generation, err := a.InstallRules(rules); err != nil || generation != 1 {
		t.Fatalf("InstallRules generation=%d err=%v", generation, err)
	}

	beginAndDecide := func(sequence uint64, args []string) impl.Decision {
		t.Helper()
		pending, err := a.Begin("rewrite-vector-session", sequence, impl.CommandRequest{
			Command:   "show",
			Arguments: args,
			Service:   "exec",
		})
		if err != nil {
			t.Fatalf("Begin sequence %d: %v", sequence, err)
		}
		decision, err := a.Decide(pending.PendingID)
		if err != nil {
			t.Fatalf("Decide sequence %d: %v", sequence, err)
		}
		return decision
	}

	partial := beginAndDecide(1, []string{"version", "--debug"})
	if !partial.Allowed || partial.RuleID != "remove-one-token" || !partial.Rewritten {
		t.Fatalf("partial removal decision = %+v", partial)
	}
	if want := []string{"version"}; !slices.Equal(partial.Arguments, want) {
		t.Fatalf("partial vector = %v, want %v", partial.Arguments, want)
	}
	appliedPartial, err := a.ApplyRewrites(partial, []string{"version", "--debug"})
	if err != nil || !slices.Equal(appliedPartial, []string{"version"}) {
		t.Fatalf("ApplyRewrites partial = %v/%v", appliedPartial, err)
	}
	appliedPartial[0] = "caller-mutation"
	if reapplied, err := a.ApplyRewrites(partial, nil); err != nil || !slices.Equal(reapplied, []string{"version"}) {
		t.Fatalf("ApplyRewrites after caller mutation = %v/%v", reapplied, err)
	}

	removedAll := beginAndDecide(2, []string{"trace", "--quiet"})
	if !removedAll.Allowed || removedAll.RuleID != "remove-all-tokens" || !removedAll.Rewritten {
		t.Fatalf("remove-all decision = %+v", removedAll)
	}
	if len(removedAll.Arguments) != 0 {
		t.Fatalf("remove-all vector = %v, want empty complete vector", removedAll.Arguments)
	}
	appliedEmpty, err := a.ApplyRewrites(removedAll, []string{"trace", "--quiet"})
	if err != nil || len(appliedEmpty) != 0 {
		t.Fatalf("ApplyRewrites remove-all = %v/%v, want empty vector", appliedEmpty, err)
	}
	if reapplied, err := a.ApplyRewrites(removedAll, nil); err != nil || len(reapplied) != 0 {
		t.Fatalf("ApplyRewrites remove-all nil args = %v/%v", reapplied, err)
	}

	denied := beginAndDecide(3, []string{"danger"})
	if denied.Allowed || denied.RuleID != "deny-danger" {
		t.Fatalf("deny decision = %+v", denied)
	}
	if applied, err := a.ApplyRewrites(denied, []string{"danger"}); !errors.Is(err, impl.ErrInvalidRequest) || applied != nil {
		t.Fatalf("ApplyRewrites denied = %v/%v, want ErrInvalidRequest and nil", applied, err)
	}

	bare := beginAndDecide(4, []string{"bare"})
	if !bare.Allowed || bare.RuleID != "bare-allow" || !slices.Equal(bare.Arguments, []string{"bare"}) {
		t.Fatalf("bare decision = %+v", bare)
	}
	if applied, err := a.ApplyRewrites(bare, []string{"bare"}); err != nil || !slices.Equal(applied, []string{"bare"}) {
		t.Fatalf("ApplyRewrites bare = %v/%v", applied, err)
	}

	empty := beginAndDecide(5, nil)
	if !empty.Allowed || empty.RuleID != "empty-allow" || len(empty.Arguments) != 0 {
		t.Fatalf("empty-argument decision = %+v", empty)
	}
	if applied, err := a.ApplyRewrites(empty, nil); err != nil || len(applied) != 0 {
		t.Fatalf("ApplyRewrites empty = %v/%v", applied, err)
	}

	if count, err := a.PendingCount("rewrite-vector-session"); err != nil || count != 0 {
		t.Fatalf("PendingCount = %d/%v, want 0", count, err)
	}
}
