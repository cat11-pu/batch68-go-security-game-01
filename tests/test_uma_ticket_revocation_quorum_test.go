package task

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	impl "gsb/batch68-go-safety-auth-15"
)

var quorumNow = time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)

func newQuorumGate(t *testing.T, cfg impl.QuorumConfig) *impl.UmaTicketRevocationQuorum {
	t.Helper()
	base := impl.QuorumConfig{
		ServerID:           "as-1",
		TicketTTL:          5 * time.Minute,
		TokenTTL:           10 * time.Minute,
		MaxScopesPerTicket: 3,
		MaxCacheEntries:    4,
		MaxTickets:         8,
		MaxRevocations:     4,
		RevocationQuorum:   2,
		MaxReasonBytes:     64,
	}
	if cfg.ServerID != "" {
		base.ServerID = cfg.ServerID
	}
	if cfg.TicketTTL != 0 {
		base.TicketTTL = cfg.TicketTTL
	}
	if cfg.TokenTTL != 0 {
		base.TokenTTL = cfg.TokenTTL
	}
	if cfg.MaxScopesPerTicket != 0 {
		base.MaxScopesPerTicket = cfg.MaxScopesPerTicket
	}
	if cfg.MaxCacheEntries != 0 {
		base.MaxCacheEntries = cfg.MaxCacheEntries
	}
	if cfg.MaxTickets != 0 {
		base.MaxTickets = cfg.MaxTickets
	}
	if cfg.MaxRevocations != 0 {
		base.MaxRevocations = cfg.MaxRevocations
	}
	if cfg.RevocationQuorum != 0 {
		base.RevocationQuorum = cfg.RevocationQuorum
	}
	if cfg.MaxReasonBytes != 0 {
		base.MaxReasonBytes = cfg.MaxReasonBytes
	}
	gate, err := impl.NewUmaTicketRevocationQuorum(base)
	if err != nil {
		t.Fatalf("NewUmaTicketRevocationQuorum failed: %v", err)
	}
	gate.SetNow(quorumNow)
	return gate
}

func registerQuorumPolicy(t *testing.T, gate *impl.UmaTicketRevocationQuorum, requiredClaims []string) {
	t.Helper()
	err := gate.RegisterPolicy(impl.ResourcePolicy{
		ResourceID:      "resource-1",
		ResourceOwner:   "owner-1",
		GrantableScopes: []string{"read", "write"},
		RequiredClaims:  requiredClaims,
	})
	if err != nil {
		t.Fatalf("RegisterPolicy failed: %v", err)
	}
}

func issueQuorumTicket(t *testing.T, gate *impl.UmaTicketRevocationQuorum, scopes []string) impl.PermissionTicket {
	t.Helper()
	ticket, err := gate.IssueTicket("resource-1", scopes, "rs-1")
	if err != nil {
		t.Fatalf("IssueTicket failed: %v", err)
	}
	return ticket
}

func exchangeQuorumTicket(t *testing.T, gate *impl.UmaTicketRevocationQuorum, ticketID string, scopes []string, claims []string) impl.PartyToken {
	t.Helper()
	token, err := gate.ExchangeTicket(ticketID, scopes, claims)
	if err != nil {
		t.Fatalf("ExchangeTicket failed: %v", err)
	}
	return token
}

func TestQuorumNewRejectsInvalidConfig(t *testing.T) {
	valid := impl.QuorumConfig{
		ServerID:           "as-1",
		TicketTTL:          5 * time.Minute,
		TokenTTL:           10 * time.Minute,
		MaxScopesPerTicket: 3,
		MaxCacheEntries:    4,
		MaxTickets:         8,
		MaxRevocations:     4,
		RevocationQuorum:   2,
		MaxReasonBytes:     64,
	}
	cases := []struct {
		name   string
		mutate func(*impl.QuorumConfig)
	}{
		{"empty server", func(cfg *impl.QuorumConfig) { cfg.ServerID = "" }},
		{"zero ticket ttl", func(cfg *impl.QuorumConfig) { cfg.TicketTTL = 0 }},
		{"zero token ttl", func(cfg *impl.QuorumConfig) { cfg.TokenTTL = 0 }},
		{"zero scope limit", func(cfg *impl.QuorumConfig) { cfg.MaxScopesPerTicket = 0 }},
		{"zero cache limit", func(cfg *impl.QuorumConfig) { cfg.MaxCacheEntries = 0 }},
		{"zero ticket limit", func(cfg *impl.QuorumConfig) { cfg.MaxTickets = 0 }},
		{"zero revocation limit", func(cfg *impl.QuorumConfig) { cfg.MaxRevocations = 0 }},
		{"quorum below two", func(cfg *impl.QuorumConfig) { cfg.RevocationQuorum = 1 }},
		{"zero reason limit", func(cfg *impl.QuorumConfig) { cfg.MaxReasonBytes = 0 }},
	}
	for _, tc := range cases {
		cfg := valid
		tc.mutate(&cfg)
		if _, err := impl.NewUmaTicketRevocationQuorum(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("%s: error = %v, want ErrInvalidConfig", tc.name, err)
		}
	}
	gate, err := impl.NewUmaTicketRevocationQuorum(valid)
	if err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	if got := gate.Config(); got != valid {
		t.Fatalf("Config() = %+v, want %+v", got, valid)
	}
}

func TestQuorumIssueTicketValidatesRequest(t *testing.T) {
	gate := newQuorumGate(t, impl.QuorumConfig{MaxScopesPerTicket: 1})
	registerQuorumPolicy(t, gate, nil)
	cases := []struct {
		name     string
		resource string
		scopes   []string
		server   string
		want     error
	}{
		{"empty resource", "", []string{"read"}, "rs-1", impl.ErrInvalidTicket},
		{"nil scopes", "resource-1", nil, "rs-1", impl.ErrInvalidTicket},
		{"empty scope element", "resource-1", []string{""}, "rs-1", impl.ErrInvalidTicket},
		{"empty server", "resource-1", []string{"read"}, "", impl.ErrInvalidTicket},
		{"too many scopes", "resource-1", []string{"read", "write"}, "rs-1", impl.ErrInvalidTicket},
		{"unknown resource", "resource-x", []string{"read"}, "rs-1", impl.ErrUnknownResource},
		{"scope not grantable", "resource-1", []string{"admin"}, "rs-1", impl.ErrScopeNotGranted},
	}
	for _, tc := range cases {
		if _, err := gate.IssueTicket(tc.resource, tc.scopes, tc.server); !errors.Is(err, tc.want) {
			t.Fatalf("%s: error = %v, want %v", tc.name, err, tc.want)
		}
	}
	ticket, err := gate.IssueTicket("resource-1", []string{"read", "read"}, "rs-1")
	if err != nil {
		t.Fatalf("duplicate scope ticket rejected: %v", err)
	}
	if len(ticket.Scopes) != 1 || ticket.Scopes[0] != "read" {
		t.Fatalf("ticket scopes = %v, want [read]", ticket.Scopes)
	}
	if ticket.ID == "" {
		t.Fatal("ticket id is empty")
	}
	if ticket.Issuer != "as-1" {
		t.Fatalf("ticket issuer = %q, want as-1", ticket.Issuer)
	}
	if ticket.IssuingResourceServer != "rs-1" {
		t.Fatalf("ticket resource server = %q, want rs-1", ticket.IssuingResourceServer)
	}
	if !ticket.ExpiresAt.Equal(quorumNow.Add(5 * time.Minute)) {
		t.Fatalf("ticket expiry = %v, want %v", ticket.ExpiresAt, quorumNow.Add(5*time.Minute))
	}
	if ticket.Consumed {
		t.Fatal("fresh ticket marked consumed")
	}
	if stats := gate.Stats(); stats.TicketsIssued != 1 {
		t.Fatalf("tickets issued = %d, want 1", stats.TicketsIssued)
	}
}

func TestQuorumIssueTicketTableCap(t *testing.T) {
	gate := newQuorumGate(t, impl.QuorumConfig{MaxTickets: 2})
	registerQuorumPolicy(t, gate, nil)
	first := issueQuorumTicket(t, gate, []string{"read"})
	second := issueQuorumTicket(t, gate, []string{"write"})
	if _, err := gate.IssueTicket("resource-1", []string{"read"}, "rs-1"); !errors.Is(err, impl.ErrTicketTableFull) {
		t.Fatalf("over-limit issue error = %v, want ErrTicketTableFull", err)
	}
	if _, ok := gate.Ticket(first.ID); !ok {
		t.Fatal("first ticket missing after rejected issue")
	}
	if _, ok := gate.Ticket(second.ID); !ok {
		t.Fatal("second ticket missing after rejected issue")
	}
	stats := gate.Stats()
	if stats.TicketsIssued != 2 {
		t.Fatalf("tickets issued = %d, want 2", stats.TicketsIssued)
	}
	if stats.TicketTableFull != 1 {
		t.Fatalf("ticket table full counter = %d, want 1", stats.TicketTableFull)
	}
}

func TestQuorumExchangeConsumesTicketOnce(t *testing.T) {
	gate := newQuorumGate(t, impl.QuorumConfig{})
	registerQuorumPolicy(t, gate, nil)
	if _, err := gate.ExchangeTicket("ticket-missing", []string{"read"}, nil); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("unknown ticket error = %v, want ErrUnknownTicket", err)
	}
	ticket := issueQuorumTicket(t, gate, []string{"read"})
	token := exchangeQuorumTicket(t, gate, ticket.ID, []string{"read"}, nil)
	if token.Value == "" {
		t.Fatal("requesting party token is empty")
	}
	if token.TicketID != ticket.ID {
		t.Fatalf("token ticket id = %q, want %q", token.TicketID, ticket.ID)
	}
	if token.ResourceID != "resource-1" {
		t.Fatalf("token resource = %q, want resource-1", token.ResourceID)
	}
	if len(token.Scopes) != 1 || token.Scopes[0] != "read" {
		t.Fatalf("token scopes = %v, want [read]", token.Scopes)
	}
	if token.Audience != "rs-1" {
		t.Fatalf("token audience = %q, want rs-1", token.Audience)
	}
	if !token.IssuedAt.Equal(quorumNow) {
		t.Fatalf("token issued at = %v, want %v", token.IssuedAt, quorumNow)
	}
	if !token.ExpiresAt.Equal(quorumNow.Add(10 * time.Minute)) {
		t.Fatalf("token expiry = %v, want %v", token.ExpiresAt, quorumNow.Add(10*time.Minute))
	}
	if token.Generation != 0 || token.Revoked {
		t.Fatalf("fresh token = %+v, want generation 0 and not revoked", token)
	}
	stored, ok := gate.Ticket(ticket.ID)
	if !ok {
		t.Fatal("ticket missing after exchange")
	}
	if !stored.Consumed {
		t.Fatal("ticket not marked consumed after exchange")
	}
	if !stored.ConsumedAt.Equal(quorumNow) {
		t.Fatalf("ticket consumed at = %v, want %v", stored.ConsumedAt, quorumNow)
	}
	if _, err := gate.ExchangeTicket(ticket.ID, []string{"read"}, nil); !errors.Is(err, impl.ErrTicketConsumed) {
		t.Fatalf("second exchange error = %v, want ErrTicketConsumed", err)
	}
	if storedToken, ok := gate.Token(token.Value); !ok || storedToken.Revoked {
		t.Fatalf("stored token = %+v/%v, want active token", storedToken, ok)
	}
	if stats := gate.Stats(); stats.Exchanges != 1 {
		t.Fatalf("exchange counter = %d, want 1", stats.Exchanges)
	}
}

func TestQuorumExchangeFailuresKeepTicketUnconsumed(t *testing.T) {
	gate := newQuorumGate(t, impl.QuorumConfig{})
	registerQuorumPolicy(t, gate, nil)

	expired := issueQuorumTicket(t, gate, []string{"read"})
	gate.SetNow(quorumNow.Add(6 * time.Minute))
	if _, err := gate.ExchangeTicket(expired.ID, []string{"read"}, nil); !errors.Is(err, impl.ErrTicketExpired) {
		t.Fatalf("expired ticket error = %v, want ErrTicketExpired", err)
	}
	if stored, _ := gate.Ticket(expired.ID); stored.Consumed {
		t.Fatal("expired ticket consumed by rejected exchange")
	}
	gate.SetNow(quorumNow)

	scopeTicket := issueQuorumTicket(t, gate, []string{"read"})
	if _, err := gate.ExchangeTicket(scopeTicket.ID, []string{"write"}, nil); !errors.Is(err, impl.ErrScopeNotGranted) {
		t.Fatalf("scope outside ticket error = %v, want ErrScopeNotGranted", err)
	}
	if stored, _ := gate.Ticket(scopeTicket.ID); stored.Consumed {
		t.Fatal("ticket consumed when requested scope was outside the ticket")
	}

	emptyTicket := issueQuorumTicket(t, gate, []string{"read"})
	if _, err := gate.ExchangeTicket(emptyTicket.ID, nil, nil); !errors.Is(err, impl.ErrInvalidTicket) {
		t.Fatalf("empty requested scopes error = %v, want ErrInvalidTicket", err)
	}
	if stored, _ := gate.Ticket(emptyTicket.ID); stored.Consumed {
		t.Fatal("ticket consumed by an empty scope exchange")
	}

	registerQuorumPolicy(t, gate, []string{"consent"})
	claimsTicket := issueQuorumTicket(t, gate, []string{"read"})
	if _, err := gate.ExchangeTicket(claimsTicket.ID, []string{"read"}, nil); !errors.Is(err, impl.ErrClaimsRequired) {
		t.Fatalf("missing claims error = %v, want ErrClaimsRequired", err)
	}
	if stored, _ := gate.Ticket(claimsTicket.ID); stored.Consumed {
		t.Fatal("ticket consumed when required claims were missing")
	}
	token := exchangeQuorumTicket(t, gate, claimsTicket.ID, []string{"read"}, []string{"consent"})
	if len(token.Scopes) != 1 || token.Scopes[0] != "read" {
		t.Fatalf("token scopes = %v, want [read]", token.Scopes)
	}
	if stats := gate.Stats(); stats.Exchanges != 1 {
		t.Fatalf("exchange counter = %d, want 1", stats.Exchanges)
	}
}

func TestQuorumAuthorizeAllowsCoveredScopes(t *testing.T) {
	gate := newQuorumGate(t, impl.QuorumConfig{})
	registerQuorumPolicy(t, gate, nil)
	ticket := issueQuorumTicket(t, gate, []string{"read", "write"})
	token := exchangeQuorumTicket(t, gate, ticket.ID, []string{"read", "write"}, nil)
	decision, err := gate.Authorize(impl.AccessRequest{
		ResourceServer: "rs-1",
		ResourceID:     "resource-1",
		Scopes:         []string{"read"},
		Token:          token.Value,
	})
	if err != nil {
		t.Fatalf("Authorize failed: %v", err)
	}
	if !decision.Allowed {
		t.Fatal("covered request denied")
	}
	if decision.ResourceID != "resource-1" {
		t.Fatalf("decision resource = %q, want resource-1", decision.ResourceID)
	}
	if len(decision.Scopes) != 1 || decision.Scopes[0] != "read" {
		t.Fatalf("decision scopes = %v, want [read]", decision.Scopes)
	}
	duplicate, err := gate.Authorize(impl.AccessRequest{
		ResourceServer: "rs-1",
		ResourceID:     "resource-1",
		Scopes:         []string{"read", "read"},
		Token:          token.Value,
	})
	if err != nil || !duplicate.Allowed {
		t.Fatalf("duplicate scope request = %+v/%v, want allowed", duplicate, err)
	}
	if len(duplicate.Scopes) != 1 || duplicate.Scopes[0] != "read" {
		t.Fatalf("deduplicated decision scopes = %v, want [read]", duplicate.Scopes)
	}
	if stats := gate.Stats(); stats.Allowed != 2 || stats.Denied != 0 {
		t.Fatalf("decision counters = %+v, want 2 allowed and 0 denied", stats)
	}
}

func TestQuorumAuthorizeRejectsAudienceAndCoverage(t *testing.T) {
	gate := newQuorumGate(t, impl.QuorumConfig{})
	registerQuorumPolicy(t, gate, nil)
	ticket := issueQuorumTicket(t, gate, []string{"read", "write"})
	token := exchangeQuorumTicket(t, gate, ticket.ID, []string{"read"}, nil)

	decision, err := gate.Authorize(impl.AccessRequest{
		ResourceServer: "rs-2",
		ResourceID:     "resource-1",
		Scopes:         []string{"read"},
		Token:          token.Value,
	})
	if !errors.Is(err, impl.ErrAudienceMismatch) {
		t.Fatalf("audience mismatch error = %v, want ErrAudienceMismatch", err)
	}
	if decision.Allowed {
		t.Fatal("audience mismatch allowed")
	}
	if _, err := gate.Authorize(impl.AccessRequest{
		ResourceServer: "rs-1",
		ResourceID:     "resource-2",
		Scopes:         []string{"read"},
		Token:          token.Value,
	}); !errors.Is(err, impl.ErrAccessDenied) {
		t.Fatalf("resource mismatch error = %v, want ErrAccessDenied", err)
	}
	if _, err := gate.Authorize(impl.AccessRequest{
		ResourceServer: "rs-1",
		ResourceID:     "resource-1",
		Scopes:         []string{"write"},
		Token:          token.Value,
	}); !errors.Is(err, impl.ErrAccessDenied) {
		t.Fatalf("uncovered scope error = %v, want ErrAccessDenied", err)
	}
	if _, err := gate.Authorize(impl.AccessRequest{
		ResourceServer: "rs-1",
		ResourceID:     "resource-1",
		Token:          token.Value,
	}); !errors.Is(err, impl.ErrAccessDenied) {
		t.Fatalf("empty scopes error = %v, want ErrAccessDenied", err)
	}
	if _, err := gate.Authorize(impl.AccessRequest{
		ResourceServer: "rs-1",
		ResourceID:     "resource-1",
		Scopes:         []string{"read"},
	}); !errors.Is(err, impl.ErrUnknownToken) {
		t.Fatalf("empty token error = %v, want ErrUnknownToken", err)
	}
	gate.SetNow(quorumNow.Add(11 * time.Minute))
	if _, err := gate.Authorize(impl.AccessRequest{
		ResourceServer: "rs-1",
		ResourceID:     "resource-1",
		Scopes:         []string{"read"},
		Token:          token.Value,
	}); !errors.Is(err, impl.ErrAccessDenied) {
		t.Fatalf("expired token error = %v, want ErrAccessDenied", err)
	}
	if stats := gate.Stats(); stats.Denied != 5 || stats.Allowed != 0 {
		t.Fatalf("decision counters = %+v, want 5 denied and 0 allowed", stats)
	}
}

func TestQuorumRevocationRequiresDistinctApprovers(t *testing.T) {
	gate := newQuorumGate(t, impl.QuorumConfig{RevocationQuorum: 3})
	registerQuorumPolicy(t, gate, nil)
	ticket := issueQuorumTicket(t, gate, []string{"read"})
	token := exchangeQuorumTicket(t, gate, ticket.ID, []string{"read"}, nil)

	record, err := gate.RequestRevocation(token.Value, []string{"alice", "alice"}, "policy rotation")
	if err != nil {
		t.Fatalf("RequestRevocation failed: %v", err)
	}
	if record.ID == "" {
		t.Fatal("revocation id is empty")
	}
	if record.Status != impl.RevocationPending {
		t.Fatalf("revocation status = %q, want pending", record.Status)
	}
	if record.Required != 3 {
		t.Fatalf("required approvers = %d, want 3", record.Required)
	}
	if len(record.Approvers) != 1 || record.Approvers[0] != "alice" {
		t.Fatalf("initial approvers = %v, want [alice]", record.Approvers)
	}
	if record.Reason != "policy rotation" {
		t.Fatalf("revocation reason = %q, want policy rotation", record.Reason)
	}
	if !record.RequestedAt.Equal(quorumNow) {
		t.Fatalf("requested at = %v, want %v", record.RequestedAt, quorumNow)
	}
	if !record.ConfirmedAt.IsZero() {
		t.Fatalf("pending revocation confirmed at = %v, want zero", record.ConfirmedAt)
	}
	if result, err := gate.Introspect(token.Value); err != nil || !result.Active {
		t.Fatalf("introspection before quorum = %+v/%v, want active", result, err)
	}

	pending, err := gate.ApproveRevocation(record.ID, "bob")
	if !errors.Is(err, impl.ErrQuorumNotReached) {
		t.Fatalf("second approval error = %v, want ErrQuorumNotReached", err)
	}
	if pending.Status != impl.RevocationPending || len(pending.Approvers) != 2 {
		t.Fatalf("record after second approval = %+v, want pending with 2 approvers", pending)
	}
	if _, err := gate.ApproveRevocation(record.ID, "alice"); !errors.Is(err, impl.ErrDuplicateApprover) {
		t.Fatalf("duplicate approver error = %v, want ErrDuplicateApprover", err)
	}
	confirmed, err := gate.ApproveRevocation(record.ID, "carol")
	if err != nil {
		t.Fatalf("third approval failed: %v", err)
	}
	if confirmed.Status != impl.RevocationConfirmed {
		t.Fatalf("status = %q, want confirmed", confirmed.Status)
	}
	if len(confirmed.Approvers) != 3 {
		t.Fatalf("approvers = %v, want 3 distinct entries", confirmed.Approvers)
	}
	if !confirmed.ConfirmedAt.Equal(quorumNow) {
		t.Fatalf("confirmed at = %v, want %v", confirmed.ConfirmedAt, quorumNow)
	}
	if result, err := gate.Introspect(token.Value); err != nil || result.Active {
		t.Fatalf("introspection after quorum = %+v/%v, want inactive", result, err)
	}
	if _, err := gate.RequestRevocation(token.Value, nil, "again"); !errors.Is(err, impl.ErrRevocationClosed) {
		t.Fatalf("revocation of confirmed token error = %v, want ErrRevocationClosed", err)
	}
	stats := gate.Stats()
	if stats.RevocationsRequested != 1 || stats.RevocationsConfirmed != 1 {
		t.Fatalf("revocation counters = %+v, want 1 requested and 1 confirmed", stats)
	}
	if stats.QuorumShortfalls != 1 || stats.DuplicateApprovals != 1 {
		t.Fatalf("quorum counters = %+v, want 1 shortfall and 1 duplicate", stats)
	}
}

func TestQuorumDuplicateApproverDoesNotCount(t *testing.T) {
	gate := newQuorumGate(t, impl.QuorumConfig{})
	registerQuorumPolicy(t, gate, nil)
	ticket := issueQuorumTicket(t, gate, []string{"read"})
	token := exchangeQuorumTicket(t, gate, ticket.ID, []string{"read"}, nil)

	if _, err := gate.RequestRevocation("", nil, "no token"); !errors.Is(err, impl.ErrUnknownToken) {
		t.Fatalf("empty token revocation error = %v, want ErrUnknownToken", err)
	}
	if _, err := gate.RequestRevocation(token.Value, nil, ""); !errors.Is(err, impl.ErrInvalidRevocation) {
		t.Fatalf("empty reason error = %v, want ErrInvalidRevocation", err)
	}
	if _, err := gate.RequestRevocation(token.Value, nil, strings.Repeat("x", 65)); !errors.Is(err, impl.ErrInvalidRevocation) {
		t.Fatalf("oversized reason error = %v, want ErrInvalidRevocation", err)
	}
	record, err := gate.RequestRevocation(token.Value, nil, "suspected leak")
	if err != nil {
		t.Fatalf("RequestRevocation failed: %v", err)
	}
	if len(record.Approvers) != 0 {
		t.Fatalf("initial approvers = %v, want empty", record.Approvers)
	}
	if _, err := gate.ApproveRevocation("revocation-missing", "alice"); !errors.Is(err, impl.ErrUnknownRevocation) {
		t.Fatalf("unknown revocation error = %v, want ErrUnknownRevocation", err)
	}
	first, err := gate.ApproveRevocation(record.ID, "alice")
	if !errors.Is(err, impl.ErrQuorumNotReached) {
		t.Fatalf("first approval error = %v, want ErrQuorumNotReached", err)
	}
	if len(first.Approvers) != 1 || first.Approvers[0] != "alice" {
		t.Fatalf("approvers = %v, want [alice]", first.Approvers)
	}
	if _, err := gate.ApproveRevocation(record.ID, "alice"); !errors.Is(err, impl.ErrDuplicateApprover) {
		t.Fatalf("repeated approver error = %v, want ErrDuplicateApprover", err)
	}
	if _, err := gate.ApproveRevocation(record.ID, ""); !errors.Is(err, impl.ErrInvalidRevocation) {
		t.Fatalf("empty approver error = %v, want ErrInvalidRevocation", err)
	}
	if _, err := gate.RequestRevocation(token.Value, nil, "second request"); !errors.Is(err, impl.ErrRevocationPending) {
		t.Fatalf("second pending request error = %v, want ErrRevocationPending", err)
	}
	confirmed, err := gate.ApproveRevocation(record.ID, "bob")
	if err != nil {
		t.Fatalf("second distinct approval failed: %v", err)
	}
	if confirmed.Status != impl.RevocationConfirmed || len(confirmed.Approvers) != 2 {
		t.Fatalf("confirmed record = %+v, want confirmed with 2 approvers", confirmed)
	}
	if _, err := gate.ApproveRevocation(record.ID, "bob"); !errors.Is(err, impl.ErrRevocationClosed) {
		t.Fatalf("approval after confirmation error = %v, want ErrRevocationClosed", err)
	}
	stored, ok := gate.Revocation(record.ID)
	if !ok || stored.Status != impl.RevocationConfirmed {
		t.Fatalf("stored revocation = %+v/%v, want confirmed", stored, ok)
	}
	if stats := gate.Stats(); stats.DuplicateApprovals != 1 {
		t.Fatalf("duplicate approvals = %d, want 1", stats.DuplicateApprovals)
	}
}

func TestQuorumRevocationConfirmationAdvancesGeneration(t *testing.T) {
	gate := newQuorumGate(t, impl.QuorumConfig{})
	registerQuorumPolicy(t, gate, nil)
	ticket := issueQuorumTicket(t, gate, []string{"read"})
	token := exchangeQuorumTicket(t, gate, ticket.ID, []string{"read"}, nil)
	if result, err := gate.Introspect(token.Value); err != nil || !result.Active || result.Generation != 0 {
		t.Fatalf("initial introspection = %+v/%v, want active generation 0", result, err)
	}
	record, err := gate.RequestRevocation(token.Value, []string{"alice"}, "credential leak")
	if err != nil {
		t.Fatalf("RequestRevocation failed: %v", err)
	}
	if record.Audience != "rs-1" {
		t.Fatalf("revocation audience = %q, want rs-1", record.Audience)
	}
	if result, err := gate.Introspect(token.Value); err != nil || !result.Active {
		t.Fatalf("introspection before confirmation = %+v/%v, want active", result, err)
	}
	if _, err := gate.ApproveRevocation(record.ID, "bob"); err != nil {
		t.Fatalf("quorum approval failed: %v", err)
	}
	storedToken, ok := gate.Token(token.Value)
	if !ok {
		t.Fatal("token missing after revocation")
	}
	if !storedToken.Revoked {
		t.Fatal("token not marked revoked after quorum")
	}
	if storedToken.Generation != 1 {
		t.Fatalf("token generation = %d, want 1", storedToken.Generation)
	}
	result, err := gate.Introspect(token.Value)
	if err != nil {
		t.Fatalf("Introspect after revocation failed: %v", err)
	}
	if result.Active {
		t.Fatal("revoked token reported active")
	}
	if result.Generation != 1 {
		t.Fatalf("introspection generation = %d, want 1", result.Generation)
	}
	if len(result.Scopes) != 0 {
		t.Fatalf("inactive introspection scopes = %v, want empty", result.Scopes)
	}
	if decision, err := gate.Authorize(impl.AccessRequest{
		ResourceServer: "rs-1",
		ResourceID:     "resource-1",
		Scopes:         []string{"read"},
		Token:          token.Value,
	}); !errors.Is(err, impl.ErrAccessDenied) || decision.Allowed {
		t.Fatalf("authorization after revocation = %+v/%v, want denied", decision, err)
	}
	if stats := gate.Stats(); stats.RevocationsConfirmed != 1 {
		t.Fatalf("confirmed revocations = %d, want 1", stats.RevocationsConfirmed)
	}
}

func TestQuorumRevocationTableCap(t *testing.T) {
	gate := newQuorumGate(t, impl.QuorumConfig{MaxRevocations: 1})
	registerQuorumPolicy(t, gate, nil)
	firstTicket := issueQuorumTicket(t, gate, []string{"read"})
	firstToken := exchangeQuorumTicket(t, gate, firstTicket.ID, []string{"read"}, nil)
	secondTicket := issueQuorumTicket(t, gate, []string{"write"})
	secondToken := exchangeQuorumTicket(t, gate, secondTicket.ID, []string{"write"}, nil)

	record, err := gate.RequestRevocation(firstToken.Value, []string{"alice"}, "rotation")
	if err != nil {
		t.Fatalf("first revocation failed: %v", err)
	}
	if _, err := gate.RequestRevocation(secondToken.Value, []string{"alice"}, "rotation"); !errors.Is(err, impl.ErrRevocationTableFull) {
		t.Fatalf("over-limit revocation error = %v, want ErrRevocationTableFull", err)
	}
	if result, err := gate.Introspect(secondToken.Value); err != nil || !result.Active {
		t.Fatalf("second token after full table = %+v/%v, want active", result, err)
	}
	if _, ok := gate.Revocation(record.ID); !ok {
		t.Fatal("first revocation missing after rejected request")
	}
	stats := gate.Stats()
	if stats.RevocationTableFull != 1 {
		t.Fatalf("revocation table full counter = %d, want 1", stats.RevocationTableFull)
	}
	if stats.RevocationsRequested != 1 {
		t.Fatalf("requested revocations = %d, want 1", stats.RevocationsRequested)
	}
}

func TestQuorumIntrospectionCacheAndStaleRead(t *testing.T) {
	gate := newQuorumGate(t, impl.QuorumConfig{MaxCacheEntries: 2})
	registerQuorumPolicy(t, gate, nil)
	firstTicket := issueQuorumTicket(t, gate, []string{"read"})
	firstToken := exchangeQuorumTicket(t, gate, firstTicket.ID, []string{"read"}, nil)
	secondTicket := issueQuorumTicket(t, gate, []string{"write"})
	secondToken := exchangeQuorumTicket(t, gate, secondTicket.ID, []string{"write"}, nil)
	thirdTicket := issueQuorumTicket(t, gate, []string{"read", "write"})
	thirdToken := exchangeQuorumTicket(t, gate, thirdTicket.ID, []string{"read"}, nil)

	checks := []struct {
		name  string
		token string
	}{
		{"first hit warmup", firstToken.Value},
		{"first cache hit", firstToken.Value},
		{"second token warmup", secondToken.Value},
		{"third token warmup", thirdToken.Value},
		{"first token after eviction", firstToken.Value},
	}
	for _, check := range checks {
		result, err := gate.Introspect(check.token)
		if err != nil {
			t.Fatalf("%s: Introspect failed: %v", check.name, err)
		}
		if !result.Active {
			t.Fatalf("%s: token reported inactive", check.name)
		}
	}
	stats := gate.Stats()
	if stats.Introspections != 4 {
		t.Fatalf("backend introspections = %d, want 4", stats.Introspections)
	}
	if stats.CacheHits != 1 || stats.CacheMisses != 4 {
		t.Fatalf("cache counters = %d hits and %d misses, want 1 and 4", stats.CacheHits, stats.CacheMisses)
	}

	record, err := gate.RequestRevocation(firstToken.Value, []string{"alice"}, "rotation")
	if err != nil {
		t.Fatalf("RequestRevocation failed: %v", err)
	}
	if _, err := gate.ApproveRevocation(record.ID, "bob"); err != nil {
		t.Fatalf("quorum approval failed: %v", err)
	}
	result, err := gate.Introspect(firstToken.Value)
	if err != nil {
		t.Fatalf("Introspect after revocation failed: %v", err)
	}
	if result.Active {
		t.Fatal("stale cached introspection served after revocation")
	}
	if stats := gate.Stats(); stats.Introspections != 5 {
		t.Fatalf("backend introspections after revocation = %d, want 5", stats.Introspections)
	}

	gate.SetNow(quorumNow.Add(11 * time.Minute))
	result, err = gate.Introspect(secondToken.Value)
	if err != nil {
		t.Fatalf("Introspect after expiry failed: %v", err)
	}
	if result.Active {
		t.Fatal("expired token reported active from cache")
	}
	if stats := gate.Stats(); stats.Introspections != 6 {
		t.Fatalf("backend introspections after expiry = %d, want 6", stats.Introspections)
	}
	if token, ok := gate.Token(thirdToken.Value); !ok || token.Revoked {
		t.Fatalf("third token = %+v/%v, want active", token, ok)
	}
}

func TestQuorumSnapshotRestorePendingRevocation(t *testing.T) {
	gate := newQuorumGate(t, impl.QuorumConfig{})
	registerQuorumPolicy(t, gate, []string{"consent"})
	ticket := issueQuorumTicket(t, gate, []string{"read", "write"})
	token := exchangeQuorumTicket(t, gate, ticket.ID, []string{"read"}, []string{"consent"})
	record, err := gate.RequestRevocation(token.Value, []string{"alice"}, "rotation")
	if err != nil {
		t.Fatalf("RequestRevocation failed: %v", err)
	}
	data, err := gate.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newQuorumGate(t, impl.QuorumConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	policy, ok := restored.Policy("resource-1")
	if !ok || len(policy.RequiredClaims) != 1 || policy.RequiredClaims[0] != "consent" {
		t.Fatalf("restored policy = %+v/%v, want consent requirement", policy, ok)
	}
	storedTicket, ok := restored.Ticket(ticket.ID)
	if !ok || !storedTicket.Consumed {
		t.Fatalf("restored ticket = %+v/%v, want consumed", storedTicket, ok)
	}
	if result, err := restored.Introspect(token.Value); err != nil || !result.Active {
		t.Fatalf("restored token introspection = %+v/%v, want active", result, err)
	}
	storedRecord, ok := restored.Revocation(record.ID)
	if !ok {
		t.Fatal("pending revocation missing after restore")
	}
	if storedRecord.Status != impl.RevocationPending {
		t.Fatalf("restored revocation status = %q, want pending", storedRecord.Status)
	}
	if storedRecord.Required != 2 || len(storedRecord.Approvers) != 1 || storedRecord.Approvers[0] != "alice" {
		t.Fatalf("restored revocation = %+v, want 1 of 2 approvers", storedRecord)
	}
	if storedRecord.Reason != "rotation" {
		t.Fatalf("restored reason = %q, want rotation", storedRecord.Reason)
	}
	if !storedRecord.ConfirmedAt.IsZero() {
		t.Fatalf("restored pending revocation confirmed at = %v, want zero", storedRecord.ConfirmedAt)
	}
	if _, err := restored.ApproveRevocation(record.ID, "bob"); err != nil {
		t.Fatalf("approval after restore failed: %v", err)
	}
	if result, err := restored.Introspect(token.Value); err != nil || result.Active {
		t.Fatalf("introspection after restored quorum = %+v/%v, want inactive", result, err)
	}
	stats := restored.Stats()
	if stats.TicketsIssued != 1 || stats.Exchanges != 1 {
		t.Fatalf("restored stats = %+v, want 1 ticket and 1 exchange", stats)
	}
	if stats.RevocationsRequested != 1 || stats.RevocationsConfirmed != 1 {
		t.Fatalf("restored revocation stats = %+v, want 1 requested and 1 confirmed", stats)
	}
}

func TestQuorumRestoreRejectsBadSnapshotWithoutStateChange(t *testing.T) {
	gate := newQuorumGate(t, impl.QuorumConfig{})
	registerQuorumPolicy(t, gate, nil)
	ticket := issueQuorumTicket(t, gate, []string{"read"})
	token := exchangeQuorumTicket(t, gate, ticket.ID, []string{"read"}, nil)
	if result, err := gate.Introspect(token.Value); err != nil || !result.Active {
		t.Fatalf("introspection before bad restore = %+v/%v, want active", result, err)
	}
	if err := gate.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if stored, ok := gate.Ticket(ticket.ID); !ok || !stored.Consumed {
		t.Fatalf("ticket after malformed restore = %+v/%v, want consumed", stored, ok)
	}
	if result, err := gate.Introspect(token.Value); err != nil || !result.Active {
		t.Fatalf("token after malformed restore = %+v/%v, want active", result, err)
	}
	if decision, err := gate.Authorize(impl.AccessRequest{
		ResourceServer: "rs-1",
		ResourceID:     "resource-1",
		Scopes:         []string{"read"},
		Token:          token.Value,
	}); err != nil || !decision.Allowed {
		t.Fatalf("authorization after malformed restore = %+v/%v, want allowed", decision, err)
	}

	small := newQuorumGate(t, impl.QuorumConfig{MaxTickets: 1})
	registerQuorumPolicy(t, small, nil)
	smallTicket := issueQuorumTicket(t, small, []string{"read"})

	large := newQuorumGate(t, impl.QuorumConfig{MaxTickets: 2})
	registerQuorumPolicy(t, large, nil)
	issueQuorumTicket(t, large, []string{"read"})
	issueQuorumTicket(t, large, []string{"write"})
	overLimit, err := large.Snapshot()
	if err != nil {
		t.Fatalf("large Snapshot failed: %v", err)
	}
	if err := small.Restore(overLimit); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("over-limit restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := small.Ticket(smallTicket.ID); !ok {
		t.Fatal("small ticket lost after over-limit restore")
	}
	if stats := small.Stats(); stats.TicketsIssued != 1 {
		t.Fatalf("small tickets issued = %d, want 1 after failed restore", stats.TicketsIssued)
	}
}

func TestQuorumConcurrentExchangeAndQuorumApproval(t *testing.T) {
	gate := newQuorumGate(t, impl.QuorumConfig{
		RevocationQuorum: 3,
		MaxTickets:       12,
		MaxRevocations:   4,
	})
	registerQuorumPolicy(t, gate, nil)
	ticket := issueQuorumTicket(t, gate, []string{"read"})

	type exchangeOutcome struct {
		token impl.PartyToken
		err   error
	}
	const workers = 64
	var wg sync.WaitGroup
	outcomes := make(chan exchangeOutcome, workers)
	for i := 0; i < workers; i += 1 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			issued, err := gate.ExchangeTicket(ticket.ID, []string{"read"}, nil)
			outcomes <- exchangeOutcome{token: issued, err: err}
		}()
	}
	wg.Wait()
	close(outcomes)
	successes, consumed := 0, 0
	var winner impl.PartyToken
	for outcome := range outcomes {
		switch {
		case outcome.err == nil:
			successes += 1
			winner = outcome.token
		case errors.Is(outcome.err, impl.ErrTicketConsumed):
			consumed += 1
		default:
			t.Fatalf("concurrent exchange error = %v, want nil or ErrTicketConsumed", outcome.err)
		}
	}
	if successes != 1 || consumed != workers-1 {
		t.Fatalf("concurrent exchanges = %d issued and %d consumed, want 1 and %d", successes, consumed, workers-1)
	}
	if winner.Value == "" {
		t.Fatal("winning token is empty")
	}

	record, err := gate.RequestRevocation(winner.Value, []string{"alice"}, "rotation")
	if err != nil {
		t.Fatalf("RequestRevocation failed: %v", err)
	}
	extra := make([]impl.PermissionTicket, 6)
	for i := range extra {
		extra[i] = issueQuorumTicket(t, gate, []string{"read"})
	}

	var wg2 sync.WaitGroup
	exchangeResults := make(chan error, len(extra))
	approvalResults := make(chan error, 6)
	for i := range extra {
		wg2.Add(1)
		go func(ticketID string) {
			defer wg2.Done()
			_, err := gate.ExchangeTicket(ticketID, []string{"read"}, nil)
			exchangeResults <- err
		}(extra[i].ID)
	}
	for _, approver := range []string{"bob", "carol", "dave", "erin", "frank", "grace"} {
		wg2.Add(1)
		go func(name string) {
			defer wg2.Done()
			_, err := gate.ApproveRevocation(record.ID, name)
			approvalResults <- err
		}(approver)
	}
	wg2.Wait()
	close(exchangeResults)
	close(approvalResults)
	exchanged := 0
	for err := range exchangeResults {
		if err != nil {
			t.Fatalf("distinct ticket exchange error = %v, want nil", err)
		}
		exchanged += 1
	}
	confirmed, closed := 0, 0
	for err := range approvalResults {
		switch {
		case err == nil:
			confirmed += 1
		case errors.Is(err, impl.ErrRevocationClosed):
			closed += 1
		default:
			t.Fatalf("concurrent approval error = %v, want nil or ErrRevocationClosed", err)
		}
	}
	if exchanged != len(extra) {
		t.Fatalf("distinct exchanges = %d, want %d", exchanged, len(extra))
	}
	if confirmed != 2 || closed != 4 {
		t.Fatalf("concurrent approvals = %d confirmed and %d closed, want 2 and 4", confirmed, closed)
	}
	stats := gate.Stats()
	if stats.Exchanges != 1+len(extra) {
		t.Fatalf("exchange counter = %d, want %d", stats.Exchanges, 1+len(extra))
	}
	if stats.RevocationsConfirmed != 1 {
		t.Fatalf("confirmed revocations = %d, want 1", stats.RevocationsConfirmed)
	}

	var wg3 sync.WaitGroup
	failures := make(chan string, 16)
	for i := 0; i < 8; i += 1 {
		wg3.Add(1)
		go func() {
			defer wg3.Done()
			result, err := gate.Introspect(winner.Value)
			if err != nil || result.Active {
				failures <- "introspection reported an active revoked token"
				return
			}
			decision, err := gate.Authorize(impl.AccessRequest{
				ResourceServer: "rs-1",
				ResourceID:     "resource-1",
				Scopes:         []string{"read"},
				Token:          winner.Value,
			})
			if err == nil || decision.Allowed {
				failures <- "authorization allowed a revoked token"
			}
		}()
	}
	wg3.Wait()
	close(failures)
	for failure := range failures {
		t.Fatal(failure)
	}
}
