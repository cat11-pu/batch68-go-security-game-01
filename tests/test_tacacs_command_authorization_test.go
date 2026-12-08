package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-safety-auth-03"
)

func newAuthz(maxRules, maxSteps int) *impl.TacacsCommandAuthorization {
	return impl.NewTacacsCommandAuthorization(impl.AuthzConfig{
		MaxCommandBytes:    128,
		MaxArguments:       8,
		MaxRules:           maxRules,
		MaxEvaluationSteps: maxSteps,
		AvailableServices:  []string{"exec", "config"},
	})
}

func showRules() []impl.PolicyRule {
	return []impl.PolicyRule{
		{
			RuleID:          "permit-show",
			Command:         "show",
			Arguments:       []string{"version"},
			Allow:           true,
			AddArguments:    []string{"--audited"},
			RemoveArguments: []string{"--debug"},
		},
		{RuleID: "deny-reload", Command: "reload"},
	}
}

func mustSession(t *testing.T, a *impl.TacacsCommandAuthorization, sessionID, user string) impl.SessionState {
	t.Helper()
	state, err := a.Authenticate(sessionID, user)
	if err != nil {
		t.Fatalf("Authenticate(%q) failed: %v", sessionID, err)
	}
	return state
}

func mustRules(t *testing.T, a *impl.TacacsCommandAuthorization, rules []impl.PolicyRule) int {
	t.Helper()
	generation, err := a.InstallRules(rules)
	if err != nil {
		t.Fatalf("InstallRules failed: %v", err)
	}
	return generation
}

func mustBegin(t *testing.T, a *impl.TacacsCommandAuthorization, sessionID string, sequence uint64, req impl.CommandRequest) impl.PendingAuthz {
	t.Helper()
	pending, err := a.Begin(sessionID, sequence, req)
	if err != nil {
		t.Fatalf("Begin(%q, %d) failed: %v", sessionID, sequence, err)
	}
	return pending
}

func mustDecide(t *testing.T, a *impl.TacacsCommandAuthorization, pendingID string) impl.Decision {
	t.Helper()
	decision, err := a.Decide(pendingID)
	if err != nil {
		t.Fatalf("Decide(%q) failed: %v", pendingID, err)
	}
	return decision
}

func TestAuthenticateRegistersSession(t *testing.T) {
	a := newAuthz(10, 10)
	if _, err := a.Authenticate("", "alice"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank session error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.Authenticate("s1", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank user error = %v, want ErrInvalidRequest", err)
	}
	state := mustSession(t, a, "s1", "alice")
	if !state.Authenticated || state.User != "alice" || state.Closed || state.Sequence != 0 || state.Pending != 0 {
		t.Fatalf("state = %+v, want a fresh authenticated session", state)
	}
	if _, err := a.Authenticate("s1", "alice"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate session error = %v, want ErrInvalidRequest", err)
	}
	if stats := a.Stats(); stats.Sessions != 1 {
		t.Fatalf("sessions = %d, want 1", stats.Sessions)
	}
}

func TestSessionLookupForUnknownSession(t *testing.T) {
	a := newAuthz(10, 10)
	if _, err := a.Session("ghost"); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("unknown session error = %v, want ErrSessionUnknown", err)
	}
	if _, err := a.PendingCount("ghost"); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("unknown pending count error = %v, want ErrSessionUnknown", err)
	}
}

func TestInstallRulesValidatesAndBumpsGeneration(t *testing.T) {
	a := newAuthz(10, 10)
	if generation := mustRules(t, a, showRules()); generation != 1 {
		t.Fatalf("generation = %d, want 1", generation)
	}
	if a.Generation() != 1 {
		t.Fatalf("Generation() = %d, want 1", a.Generation())
	}
	bad := []impl.PolicyRule{
		{RuleID: "same", Command: "show"},
		{RuleID: "same", Command: "reload"},
	}
	if _, err := a.InstallRules(bad); !errors.Is(err, impl.ErrRuleSetInvalid) {
		t.Fatalf("duplicate rule id error = %v, want ErrRuleSetInvalid", err)
	}
	if a.Generation() != 1 {
		t.Fatalf("generation after rejection = %d, want 1", a.Generation())
	}
	if generation := mustRules(t, a, showRules()); generation != 2 {
		t.Fatalf("generation = %d, want 2", generation)
	}
	if stats := a.Stats(); stats.Generations != 2 {
		t.Fatalf("installs = %d, want 2", stats.Generations)
	}
}

func TestInstallRulesRejectsOversizedRuleSet(t *testing.T) {
	a := newAuthz(2, 10)
	rules := []impl.PolicyRule{
		{RuleID: "r1", Command: "show"},
		{RuleID: "r2", Command: "reload"},
		{RuleID: "r3", Command: "write"},
	}
	if _, err := a.InstallRules(rules); !errors.Is(err, impl.ErrRuleSetInvalid) {
		t.Fatalf("oversized rule set error = %v, want ErrRuleSetInvalid", err)
	}
	if a.Generation() != 0 {
		t.Fatalf("generation after rejection = %d, want 0", a.Generation())
	}
}

func TestNormalizeArgumentsDropsEmptyTokens(t *testing.T) {
	a := newAuthz(10, 10)
	normalized, err := a.NormalizeArguments([]string{" show ", "", "  ", "--debug"})
	if err != nil {
		t.Fatalf("NormalizeArguments failed: %v", err)
	}
	if len(normalized) != 2 || normalized[0] != "show" || normalized[1] != "--debug" {
		t.Fatalf("normalized = %v, want [show --debug]", normalized)
	}
	tooMany := make([]string, 9)
	for i := range tooMany {
		tooMany[i] = "arg"
	}
	if _, err := a.NormalizeArguments(tooMany); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("argument count error = %v, want ErrBudgetExceeded", err)
	}
	if _, err := a.NormalizeArguments([]string{string(make([]byte, 200))}); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("argument size error = %v, want ErrBudgetExceeded", err)
	}
}

func TestBeginRequiresSequentialNumbers(t *testing.T) {
	a := newAuthz(10, 10)
	mustSession(t, a, "s1", "alice")
	mustRules(t, a, showRules())
	pending := mustBegin(t, a, "s1", 1, impl.CommandRequest{Command: "show", Arguments: []string{"version"}, Service: "exec", Protocol: "ssh"})
	if pending.Generation != 1 || pending.Sequence != 1 || pending.PendingID == "" {
		t.Fatalf("pending = %+v, want generation 1, sequence 1 and an identifier", pending)
	}
	if len(pending.Arguments) != 1 || pending.Arguments[0] != "version" {
		t.Fatalf("pending arguments = %v, want the normalized vector", pending.Arguments)
	}
	if _, err := a.Begin("s1", 2, impl.CommandRequest{Command: "show", Service: "exec"}); !errors.Is(err, impl.ErrRequestPending) {
		t.Fatalf("second pending error = %v, want ErrRequestPending", err)
	}
	mustDecide(t, a, pending.PendingID)
	second := mustBegin(t, a, "s1", 2, impl.CommandRequest{Command: "show", Service: "exec"})
	mustDecide(t, a, second.PendingID)
	if _, err := a.Begin("s1", 4, impl.CommandRequest{Command: "show", Service: "exec"}); !errors.Is(err, impl.ErrRequestOrder) {
		t.Fatalf("skipped sequence error = %v, want ErrRequestOrder", err)
	}
}

func TestBeginUnknownOrClosedSession(t *testing.T) {
	a := newAuthz(10, 10)
	if _, err := a.Begin("ghost", 1, impl.CommandRequest{Command: "show", Service: "exec"}); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("unknown session error = %v, want ErrSessionUnknown", err)
	}
	mustSession(t, a, "s1", "alice")
	if _, err := a.CloseSession("s1"); err != nil {
		t.Fatalf("CloseSession failed: %v", err)
	}
	if _, err := a.Begin("s1", 1, impl.CommandRequest{Command: "show", Service: "exec"}); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("closed session error = %v, want ErrSessionClosed", err)
	}
}

func TestDecidePermitsWithRewrites(t *testing.T) {
	a := newAuthz(10, 10)
	mustSession(t, a, "s1", "alice")
	mustRules(t, a, showRules())
	pending := mustBegin(t, a, "s1", 1, impl.CommandRequest{
		Command:   "show",
		Arguments: []string{"version", "--debug"},
		Service:   "exec",
		Protocol:  "ssh",
	})
	decision := mustDecide(t, a, pending.PendingID)
	if !decision.Allowed || decision.RuleID != "permit-show" {
		t.Fatalf("decision = %+v, want a permit from permit-show", decision)
	}
	if len(decision.Arguments) != 2 || decision.Arguments[0] != "version" || decision.Arguments[1] != "--audited" {
		t.Fatalf("arguments = %v, want the rewritten vector", decision.Arguments)
	}
	if !decision.Rewritten || decision.Generation != 1 || decision.Sequence != 1 {
		t.Fatalf("decision = %+v, want a rewritten generation 1 decision", decision)
	}
}

func TestDecideExplicitDeny(t *testing.T) {
	a := newAuthz(10, 10)
	mustSession(t, a, "s1", "alice")
	mustRules(t, a, showRules())
	pending := mustBegin(t, a, "s1", 1, impl.CommandRequest{Command: "reload", Service: "exec"})
	decision := mustDecide(t, a, pending.PendingID)
	if decision.Allowed || decision.RuleID != "deny-reload" {
		t.Fatalf("decision = %+v, want a deny from deny-reload", decision)
	}
	if len(decision.Arguments) != 0 {
		t.Fatalf("denied arguments = %v, want no rewrite", decision.Arguments)
	}
	if _, err := a.ApplyRewrites(decision, nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("rewrite of a denied decision error = %v, want ErrInvalidRequest", err)
	}
}

func TestDecideServiceUnavailable(t *testing.T) {
	a := newAuthz(10, 10)
	mustSession(t, a, "s1", "alice")
	mustRules(t, a, showRules())
	pending := mustBegin(t, a, "s1", 1, impl.CommandRequest{Command: "show", Service: "shell"})
	decision := mustDecide(t, a, pending.PendingID)
	if decision.Allowed || decision.RuleID != "service-unavailable" {
		t.Fatalf("decision = %+v, want a service-unavailable denial", decision)
	}
}

func TestDecideEvaluationBudget(t *testing.T) {
	a := newAuthz(10, 2)
	mustSession(t, a, "s1", "alice")
	mustRules(t, a, []impl.PolicyRule{
		{RuleID: "r1", Command: "other-one"},
		{RuleID: "r2", Command: "other-two"},
		{RuleID: "r3", Command: "show", Arguments: []string{"version"}, Allow: true},
	})
	pending := mustBegin(t, a, "s1", 1, impl.CommandRequest{Command: "show", Arguments: []string{"version"}, Service: "exec"})
	decision := mustDecide(t, a, pending.PendingID)
	if decision.Allowed || decision.RuleID != "evaluation-budget" {
		t.Fatalf("decision = %+v, want an evaluation-budget denial", decision)
	}
}

func TestDecideOncePerPending(t *testing.T) {
	a := newAuthz(10, 10)
	mustSession(t, a, "s1", "alice")
	mustRules(t, a, showRules())
	pending := mustBegin(t, a, "s1", 1, impl.CommandRequest{Command: "show", Arguments: []string{"version"}, Service: "exec"})
	mustDecide(t, a, pending.PendingID)
	if _, err := a.Decide(pending.PendingID); !errors.Is(err, impl.ErrPendingUnknown) {
		t.Fatalf("second decision error = %v, want ErrPendingUnknown", err)
	}
	count, err := a.PendingCount("s1")
	if err != nil || count != 0 {
		t.Fatalf("pending count = %d/%v, want 0", count, err)
	}
	trail, err := a.AuditTrail("s1")
	if err != nil || len(trail) != 1 {
		t.Fatalf("audit trail = %+v/%v, want one decision", trail, err)
	}
}

func TestApplyRewritesReturnsDecisionVector(t *testing.T) {
	a := newAuthz(10, 10)
	mustSession(t, a, "s1", "alice")
	mustRules(t, a, showRules())
	pending := mustBegin(t, a, "s1", 1, impl.CommandRequest{Command: "show", Arguments: []string{"version", "--debug"}, Service: "exec"})
	decision := mustDecide(t, a, pending.PendingID)
	applied, err := a.ApplyRewrites(decision, []string{"version", "--debug"})
	if err != nil {
		t.Fatalf("ApplyRewrites failed: %v", err)
	}
	if len(applied) != len(decision.Arguments) || applied[0] != decision.Arguments[0] || applied[1] != decision.Arguments[1] {
		t.Fatalf("applied = %v, want %v", applied, decision.Arguments)
	}
}

func TestCloseSessionIsIdempotent(t *testing.T) {
	a := newAuthz(10, 10)
	mustSession(t, a, "s1", "alice")
	first, err := a.CloseSession("s1")
	if err != nil {
		t.Fatalf("CloseSession failed: %v", err)
	}
	second, err := a.CloseSession("s1")
	if err != nil {
		t.Fatalf("repeated CloseSession failed: %v", err)
	}
	if !first.Closed || !second.Closed || second.User != "alice" {
		t.Fatalf("states = %+v/%+v, want a closed session preserving the user", first, second)
	}
	if _, err := a.CloseSession("ghost"); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("unknown close error = %v, want ErrSessionUnknown", err)
	}
}

func TestStatsAndAuditTrail(t *testing.T) {
	a := newAuthz(10, 10)
	mustSession(t, a, "s1", "alice")
	mustRules(t, a, showRules())
	permit := mustBegin(t, a, "s1", 1, impl.CommandRequest{Command: "show", Arguments: []string{"version"}, Service: "exec"})
	mustDecide(t, a, permit.PendingID)
	deny := mustBegin(t, a, "s1", 2, impl.CommandRequest{Command: "reload", Service: "exec"})
	mustDecide(t, a, deny.PendingID)
	if _, err := a.Begin("s1", 3, impl.CommandRequest{Command: "show", Arguments: []string{string(make([]byte, 200))}, Service: "exec"}); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("oversized command error = %v, want ErrBudgetExceeded", err)
	}
	stats := a.Stats()
	if stats.Sessions != 1 || stats.Allowed != 1 || stats.Denied != 1 || stats.BudgetRejected != 1 || stats.Generations != 1 {
		t.Fatalf("stats = %+v, want one session, one allow, one deny, one budget rejection and one install", stats)
	}
	trail, err := a.AuditTrail("s1")
	if err != nil {
		t.Fatalf("AuditTrail failed: %v", err)
	}
	if len(trail) != 2 || trail[0].RuleID != "permit-show" || trail[1].RuleID != "deny-reload" {
		t.Fatalf("trail = %+v, want decisions in order", trail)
	}
}
