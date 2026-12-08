package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-safety-vuln-07"
)

func isolationConfig() impl.IsolationConfig {
	return impl.IsolationConfig{MaxSubresources: 8, MaxPolicies: 8, MaxReports: 8}
}

func newIsolation(t *testing.T) *impl.CoopCoepIsolation {
	t.Helper()
	c, err := impl.NewCoopCoepIsolation(isolationConfig())
	if err != nil {
		t.Fatalf("NewCoopCoepIsolation: %v", err)
	}
	return c
}

func isolationHeaders(coop, coep string) []impl.Header {
	return []impl.Header{
		{Name: "Cross-Origin-Opener-Policy", Value: coop},
		{Name: "Cross-Origin-Embedder-Policy", Value: coep},
	}
}

func mustBegin(t *testing.T, c *impl.CoopCoepIsolation, id, origin string, headers []impl.Header) {
	t.Helper()
	if _, err := c.Begin(id, impl.DocSpec{TopOrigin: origin, Headers: headers}); err != nil {
		t.Fatalf("Begin(%s): %v", id, err)
	}
}

func TestConfigRejectsZeroLimit(t *testing.T) {
	cfg := isolationConfig()
	cfg.MaxSubresources = 0
	if _, err := impl.NewCoopCoepIsolation(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("NewCoopCoepIsolation with zero subresources = %v, want ErrInvalidConfig", err)
	}
	cfg = isolationConfig()
	cfg.MaxReports = -1
	if _, err := impl.NewCoopCoepIsolation(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("NewCoopCoepIsolation with negative reports = %v, want ErrInvalidConfig", err)
	}
}

func TestBeginRejectsDuplicateDocument(t *testing.T) {
	c := newIsolation(t)
	mustBegin(t, c, "d1", "https://a.example", isolationHeaders("same-origin", "require-corp"))
	if _, err := c.Begin("d1", impl.DocSpec{TopOrigin: "https://a.example", Headers: isolationHeaders("same-origin", "require-corp")}); !errors.Is(err, impl.ErrDuplicateDocument) {
		t.Fatalf("duplicate Begin = %v, want ErrDuplicateDocument", err)
	}
}

func TestBeginRejectsEmptyOrigin(t *testing.T) {
	c := newIsolation(t)
	if _, err := c.Begin("d1", impl.DocSpec{Headers: isolationHeaders("same-origin", "require-corp")}); !errors.Is(err, impl.ErrBadDocument) {
		t.Fatalf("Begin without a top origin = %v, want ErrBadDocument", err)
	}
}

func TestBothPoliciesGrantIsolation(t *testing.T) {
	c := newIsolation(t)
	if _, err := c.Begin("d1", impl.DocSpec{TopOrigin: "https://a.example", Headers: isolationHeaders("same-origin", "require-corp")}); err != nil {
		t.Fatalf("Begin: %v", err)
	}
	dec, err := c.Commit("d1")
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if !dec.Isolated || dec.Reason == "" {
		t.Fatalf("decision = %+v, want an isolated document with a stated reason", dec)
	}
	if dec.OpenerPolicy != "same-origin" || dec.EmbedderPolicy != "require-corp" {
		t.Fatalf("decision policies = %+v, want both parsed values", dec)
	}
	if dec.ContextGroup == "" {
		t.Fatalf("decision = %+v, want a browsing context group", dec)
	}
}

func TestUnknownPolicyValueBlocksIsolation(t *testing.T) {
	c := newIsolation(t)
	mustBegin(t, c, "d1", "https://a.example", isolationHeaders("bogus", "require-corp"))
	dec, err := c.Commit("d1")
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if dec.Isolated {
		t.Fatalf("decision = %+v, want no isolation for an unknown policy value", dec)
	}
	if dec.Reason == "" {
		t.Fatalf("decision = %+v, want a stated reason", dec)
	}
}

func TestDuplicatePolicyHeaderFirstWins(t *testing.T) {
	c := newIsolation(t)
	headers := []impl.Header{
		{Name: "cross-origin-opener-policy", Value: "same-origin"},
		{Name: "Cross-Origin-Opener-Policy", Value: "unsafe-none"},
		{Name: "Cross-Origin-Embedder-Policy", Value: "require-corp"},
	}
	mustBegin(t, c, "d1", "https://a.example", headers)
	dec, err := c.Commit("d1")
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if !dec.Isolated || dec.OpenerPolicy != "same-origin" {
		t.Fatalf("decision = %+v, want the first opener header to win", dec)
	}
}

func TestSameOriginSubresourceAllowed(t *testing.T) {
	c := newIsolation(t)
	mustBegin(t, c, "d1", "https://a.example", isolationHeaders("same-origin", "require-corp"))
	verdict, err := c.AddSubresource("d1", impl.Subresource{URL: "/app.js", Origin: "https://a.example"})
	if err != nil {
		t.Fatalf("AddSubresource: %v", err)
	}
	if !verdict.Allowed {
		t.Fatalf("verdict = %+v, want a same-origin subresource allowed", verdict)
	}
}

func TestCrossOriginSubresourceWithCORPAllowed(t *testing.T) {
	c := newIsolation(t)
	mustBegin(t, c, "d1", "https://a.example", isolationHeaders("same-origin", "require-corp"))
	verdict, err := c.AddSubresource("d1", impl.Subresource{URL: "https://b.example/lib.js", Origin: "https://b.example", CORP: "cross-origin"})
	if err != nil {
		t.Fatalf("AddSubresource: %v", err)
	}
	if !verdict.Allowed {
		t.Fatalf("verdict = %+v, want the cross-origin resource with CORP allowed", verdict)
	}
}

func TestCrossOriginSubresourceWithCORSAllowed(t *testing.T) {
	c := newIsolation(t)
	mustBegin(t, c, "d1", "https://a.example", isolationHeaders("same-origin", "require-corp"))
	verdict, err := c.AddSubresource("d1", impl.Subresource{URL: "https://b.example/api", Origin: "https://b.example", CORS: true})
	if err != nil {
		t.Fatalf("AddSubresource: %v", err)
	}
	if !verdict.Allowed {
		t.Fatalf("verdict = %+v, want the CORS authorized resource allowed", verdict)
	}
}

func TestSubresourceBudgetRevokesIsolation(t *testing.T) {
	cfg := isolationConfig()
	cfg.MaxSubresources = 1
	c, err := impl.NewCoopCoepIsolation(cfg)
	if err != nil {
		t.Fatalf("NewCoopCoepIsolation: %v", err)
	}
	mustBegin(t, c, "d1", "https://a.example", isolationHeaders("same-origin", "require-corp"))
	if _, err := c.AddSubresource("d1", impl.Subresource{URL: "/one.js", Origin: "https://a.example"}); err != nil {
		t.Fatalf("first AddSubresource: %v", err)
	}
	if _, err := c.AddSubresource("d1", impl.Subresource{URL: "/two.js", Origin: "https://a.example"}); !errors.Is(err, impl.ErrSubresourceBudget) {
		t.Fatalf("second AddSubresource = %v, want ErrSubresourceBudget", err)
	}
	dec, err := c.Commit("d1")
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if dec.Isolated {
		t.Fatalf("decision = %+v, want isolation revoked by the subresource budget", dec)
	}
}

func TestCommitIsFrozen(t *testing.T) {
	c := newIsolation(t)
	mustBegin(t, c, "d1", "https://a.example", isolationHeaders("same-origin", "require-corp"))
	if _, err := c.Commit("d1"); err != nil {
		t.Fatalf("first Commit: %v", err)
	}
	if _, err := c.Commit("d1"); !errors.Is(err, impl.ErrAlreadyCommitted) {
		t.Fatalf("second Commit = %v, want ErrAlreadyCommitted", err)
	}
	if _, err := c.AddSubresource("d1", impl.Subresource{URL: "/late.js", Origin: "https://a.example"}); !errors.Is(err, impl.ErrAlreadyCommitted) {
		t.Fatalf("AddSubresource after Commit = %v, want ErrAlreadyCommitted", err)
	}
}

func TestPopupOfSameOriginPolicyGetsNewGroup(t *testing.T) {
	c := newIsolation(t)
	mustBegin(t, c, "p1", "https://a.example", isolationHeaders("same-origin", "require-corp"))
	parent, err := c.Commit("p1")
	if err != nil {
		t.Fatalf("parent Commit: %v", err)
	}
	popup, err := c.OpenPopup("p1", "c1", impl.DocSpec{
		TopOrigin:    "https://a.example",
		OpenerOrigin: "https://a.example",
		OpenerDocID:  "p1",
		IsPopup:      true,
		Headers:      isolationHeaders("same-origin", "require-corp"),
	})
	if err != nil {
		t.Fatalf("OpenPopup: %v", err)
	}
	if popup.ContextGroup == "" || popup.ContextGroup == parent.ContextGroup {
		t.Fatalf("popup group = %q, parent group = %q, want a separate group", popup.ContextGroup, parent.ContextGroup)
	}
}

func TestPopupOfAllowPopupsPolicyStaysInGroup(t *testing.T) {
	c := newIsolation(t)
	mustBegin(t, c, "p1", "https://a.example", isolationHeaders("same-origin-allow-popups", "require-corp"))
	parent, err := c.Commit("p1")
	if err != nil {
		t.Fatalf("parent Commit: %v", err)
	}
	popup, err := c.OpenPopup("p1", "c1", impl.DocSpec{
		TopOrigin:    "https://a.example",
		OpenerOrigin: "https://a.example",
		OpenerDocID:  "p1",
		IsPopup:      true,
		Headers:      isolationHeaders("same-origin-allow-popups", "require-corp"),
	})
	if err != nil {
		t.Fatalf("OpenPopup: %v", err)
	}
	if popup.ContextGroup != parent.ContextGroup {
		t.Fatalf("popup group = %q, parent group = %q, want the same group", popup.ContextGroup, parent.ContextGroup)
	}
}

func TestSnapshotRestoreKeepsUncommittedDocument(t *testing.T) {
	c := newIsolation(t)
	mustBegin(t, c, "d1", "https://a.example", isolationHeaders("same-origin", "require-corp"))
	if _, err := c.AddSubresource("d1", impl.Subresource{URL: "/app.js", Origin: "https://a.example"}); err != nil {
		t.Fatalf("AddSubresource: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	other := newIsolation(t)
	if err := other.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	state, ok := other.Document("d1")
	if !ok {
		t.Fatalf("Document(d1) missing after Restore")
	}
	if len(state.Subresources) != 1 {
		t.Fatalf("state = %+v, want the judged subresource restored", state)
	}
	dec, err := other.Commit("d1")
	if err != nil {
		t.Fatalf("Commit after Restore: %v", err)
	}
	if !dec.Isolated {
		t.Fatalf("decision = %+v, want isolation granted after the restore", dec)
	}
}

func TestResetClearsDocuments(t *testing.T) {
	c := newIsolation(t)
	mustBegin(t, c, "d1", "https://a.example", isolationHeaders("same-origin", "require-corp"))
	dec, err := c.Commit("d1")
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}
	c.Reset()
	if _, ok := c.Document("d1"); ok {
		t.Fatalf("Document(d1) still present after Reset")
	}
	if docs := c.Group(dec.ContextGroup); len(docs) != 0 {
		t.Fatalf("Group(%q) after Reset = %v, want no documents", dec.ContextGroup, docs)
	}
	if reports := c.Reports(); len(reports) != 0 {
		t.Fatalf("Reports after Reset = %v, want none", reports)
	}
}
