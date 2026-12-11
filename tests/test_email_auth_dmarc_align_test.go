package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-email-auth-dmarc-align"
)

func testMailAuthConfig() impl.MailAuthConfig {
	return impl.MailAuthConfig{
		MaxDomains:           4,
		MaxMessages:          8,
		MaxLookupsPerMessage: 3,
		MaxDKIMKeysPerDomain: 2,
	}
}

func registerTestDomain(t *testing.T, a *impl.MailAuthArbiter, domain string, policy impl.DomainPolicy) impl.DomainView {
	t.Helper()
	view, err := a.RegisterDomain(domain, policy)
	if err != nil {
		t.Fatalf("RegisterDomain(%q) failed: %v", domain, err)
	}
	return view
}

func submitTestMessage(t *testing.T, a *impl.MailAuthArbiter, id, domain string) impl.MailEvidence {
	t.Helper()
	evidence := impl.MailEvidence{
		MessageID:      id,
		EnvelopeDomain: domain,
		HeaderDomain:   domain,
		DKIMDomain:     domain,
		FromCount:      1,
		SPFResult:      "pass",
		DKIMResult:     "pass",
		Lookups:        1,
	}
	stored, err := a.SubmitEvidence(evidence)
	if err != nil {
		t.Fatalf("SubmitEvidence(%q) failed: %v", id, err)
	}
	return stored
}

func TestConfigureAppliesMailBounds(t *testing.T) {
	a := impl.NewMailAuthArbiter(testMailAuthConfig())
	next := impl.MailAuthConfig{
		MaxDomains:           8,
		MaxMessages:          16,
		MaxLookupsPerMessage: 5,
		MaxDKIMKeysPerDomain: 4,
	}
	if err := a.Configure(next); err != nil {
		t.Fatalf("Configure failed: %v", err)
	}
	if got := a.Config(); got != next {
		t.Fatalf("Config() = %+v, want %+v", got, next)
	}
	for i := 0; i < 6; i++ {
		registerTestDomain(t, a, fmt.Sprintf("mail-%d.example", i), impl.DomainPolicy{
			Disposition: impl.DispositionNone,
			Alignment:   impl.AlignmentRelaxed,
		})
	}
	if stats := a.Stats(); stats.Domains != 6 || stats.ActiveDomains != 6 {
		t.Fatalf("stats = %+v, want six active domains", stats)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	a := impl.NewMailAuthArbiter(testMailAuthConfig())
	cases := []impl.MailAuthConfig{
		{MaxDomains: 0, MaxMessages: 8, MaxLookupsPerMessage: 3, MaxDKIMKeysPerDomain: 2},
		{MaxDomains: 4, MaxMessages: 0, MaxLookupsPerMessage: 3, MaxDKIMKeysPerDomain: 2},
		{MaxDomains: 4, MaxMessages: 8, MaxLookupsPerMessage: 0, MaxDKIMKeysPerDomain: 2},
		{MaxDomains: 4, MaxMessages: 8, MaxLookupsPerMessage: 3, MaxDKIMKeysPerDomain: 0},
	}
	for i, cfg := range cases {
		if err := a.Configure(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: Configure(%+v) error = %v, want ErrInvalidArgument", i, cfg, err)
		}
	}
	if got := a.Config(); got != testMailAuthConfig() {
		t.Fatalf("Config() = %+v, want the original bounds", got)
	}
}

func TestRegisterDomainRejectsEmptyName(t *testing.T) {
	a := impl.NewMailAuthArbiter(testMailAuthConfig())
	if _, err := a.RegisterDomain("", impl.DomainPolicy{Disposition: impl.DispositionNone, Alignment: impl.AlignmentRelaxed}); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty domain error = %v, want ErrInvalidArgument", err)
	}
	if _, err := a.RegisterDomain("bad.example", impl.DomainPolicy{Disposition: "bogus", Alignment: impl.AlignmentRelaxed}); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("invalid disposition error = %v, want ErrInvalidArgument", err)
	}
	if _, err := a.SubmitEvidence(impl.MailEvidence{MessageID: "m-1", HeaderDomain: "missing.example", FromCount: 1, Lookups: 1}); !errors.Is(err, impl.ErrDomainUnknown) {
		t.Fatalf("unknown domain evidence error = %v, want ErrDomainUnknown", err)
	}
	if stats := a.Stats(); stats.Domains != 0 || stats.Messages != 0 {
		t.Fatalf("stats = %+v, want nothing registered", stats)
	}
}

func TestRegisterDomainRecordsPolicy(t *testing.T) {
	a := impl.NewMailAuthArbiter(testMailAuthConfig())
	view := registerTestDomain(t, a, "shop.example", impl.DomainPolicy{
		Disposition: impl.DispositionQuarantine,
		Alignment:   impl.AlignmentStrict,
	})
	if view.Domain != "shop.example" || view.Disposition != impl.DispositionQuarantine || view.Alignment != impl.AlignmentStrict || view.Status != impl.DomainActive || view.Messages != 0 {
		t.Fatalf("domain view = %+v, want the active quarantine policy", view)
	}
	if stored, ok := a.Domain("shop.example"); !ok || stored.Disposition != impl.DispositionQuarantine {
		t.Fatalf("Domain = %+v/%v, want the registered policy", stored, ok)
	}
	if domains := a.Domains(); len(domains) != 1 || domains[0].Domain != "shop.example" {
		t.Fatalf("Domains = %+v, want the registered domain", domains)
	}
}

func TestSubmitEvidenceRecordsMessage(t *testing.T) {
	a := impl.NewMailAuthArbiter(testMailAuthConfig())
	registerTestDomain(t, a, "shop.example", impl.DomainPolicy{Disposition: impl.DispositionNone, Alignment: impl.AlignmentRelaxed})
	stored := submitTestMessage(t, a, "msg-1", "shop.example")
	if stored.MessageID != "msg-1" || stored.HeaderDomain != "shop.example" || stored.SPFResult != "pass" {
		t.Fatalf("evidence = %+v, want the submitted message", stored)
	}
	if evidence, ok := a.EvidenceOf("msg-1"); !ok || evidence.DKIMDomain != "shop.example" || evidence.FromCount != 1 {
		t.Fatalf("EvidenceOf = %+v/%v, want the stored evidence", evidence, ok)
	}
	if count := a.MessageCount(); count != 1 {
		t.Fatalf("MessageCount = %d, want 1", count)
	}
	if view, ok := a.Domain("shop.example"); !ok || view.Messages != 1 {
		t.Fatalf("Domain = %+v/%v, want one message", view, ok)
	}
	if stats := a.Stats(); stats.Messages != 1 || stats.TotalLookups != 1 {
		t.Fatalf("stats = %+v, want one message and one lookup", stats)
	}
}

func TestEvaluateDeliversAlignedMessage(t *testing.T) {
	a := impl.NewMailAuthArbiter(testMailAuthConfig())
	registerTestDomain(t, a, "shop.example", impl.DomainPolicy{Disposition: impl.DispositionNone, Alignment: impl.AlignmentRelaxed})
	submitTestMessage(t, a, "msg-1", "shop.example")
	verdict, err := a.Evaluate("msg-1")
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if verdict.MessageID != "msg-1" || verdict.Domain != "shop.example" || verdict.Action != impl.ActionDeliver || !verdict.Aligned || !verdict.Applied {
		t.Fatalf("verdict = %+v, want an applied delivery for msg-1", verdict)
	}
	if stored, ok := a.VerdictOf("msg-1"); !ok || stored.Action != impl.ActionDeliver {
		t.Fatalf("VerdictOf = %+v/%v, want the delivery verdict", stored, ok)
	}
	if count := a.DeliveredCount("shop.example"); count != 1 {
		t.Fatalf("DeliveredCount = %d, want 1", count)
	}
	if stats := a.Stats(); stats.Delivered != 1 || stats.Quarantined != 0 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want one delivery", stats)
	}
}

func TestEvaluateAppliesQuarantinePolicy(t *testing.T) {
	a := impl.NewMailAuthArbiter(testMailAuthConfig())
	registerTestDomain(t, a, "shop.example", impl.DomainPolicy{Disposition: impl.DispositionQuarantine, Alignment: impl.AlignmentStrict})
	submitTestMessage(t, a, "msg-2", "shop.example")
	verdict, err := a.Evaluate("msg-2")
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if verdict.Action != impl.ActionQuarantine || !verdict.Applied {
		t.Fatalf("verdict = %+v, want an applied quarantine", verdict)
	}
	if count := a.QuarantinedCount("shop.example"); count != 1 {
		t.Fatalf("QuarantinedCount = %d, want 1", count)
	}
	if count := a.DeliveredCount("shop.example"); count != 0 {
		t.Fatalf("DeliveredCount = %d, want 0", count)
	}
	registerTestDomain(t, a, "gift.example", impl.DomainPolicy{Disposition: impl.DispositionReject, Alignment: impl.AlignmentRelaxed})
	submitTestMessage(t, a, "msg-3", "gift.example")
	rejected, err := a.Evaluate("msg-3")
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if rejected.Action != impl.ActionReject {
		t.Fatalf("verdict = %+v, want a rejection", rejected)
	}
	if count := a.RejectedCount("gift.example"); count != 1 {
		t.Fatalf("RejectedCount = %d, want 1", count)
	}
}

func TestEvaluateRejectsPausedDomain(t *testing.T) {
	a := impl.NewMailAuthArbiter(testMailAuthConfig())
	registerTestDomain(t, a, "shop.example", impl.DomainPolicy{Disposition: impl.DispositionNone, Alignment: impl.AlignmentRelaxed})
	if _, err := a.PauseDomain("shop.example"); err != nil {
		t.Fatalf("PauseDomain failed: %v", err)
	}
	if _, err := a.SubmitEvidence(impl.MailEvidence{
		MessageID:      "msg-paused",
		EnvelopeDomain: "shop.example",
		HeaderDomain:   "shop.example",
		DKIMDomain:     "shop.example",
		FromCount:      1,
		SPFResult:      "pass",
		DKIMResult:     "pass",
		Lookups:        1,
	}); !errors.Is(err, impl.ErrDomainPaused) {
		t.Fatalf("evidence for paused domain error = %v, want ErrDomainPaused", err)
	}
	if view, ok := a.Domain("shop.example"); !ok || view.Status != impl.DomainPaused {
		t.Fatalf("Domain = %+v/%v, want the paused domain", view, ok)
	}
	if stats := a.Stats(); stats.Messages != 0 || stats.RejectedPaused != 1 {
		t.Fatalf("stats = %+v, want no messages and one paused rejection", stats)
	}
}

func TestEvaluateRejectsUnalignedEvidence(t *testing.T) {
	a := impl.NewMailAuthArbiter(testMailAuthConfig())
	registerTestDomain(t, a, "shop.example", impl.DomainPolicy{Disposition: impl.DispositionNone, Alignment: impl.AlignmentStrict})
	if _, err := a.SubmitEvidence(impl.MailEvidence{
		MessageID:      "msg-bad",
		EnvelopeDomain: "other.example",
		HeaderDomain:   "shop.example",
		DKIMDomain:     "third.example",
		FromCount:      1,
		SPFResult:      "fail",
		DKIMResult:     "fail",
		Lookups:        1,
	}); err != nil {
		t.Fatalf("SubmitEvidence failed: %v", err)
	}
	if _, err := a.Evaluate("msg-bad"); !errors.Is(err, impl.ErrUnaligned) {
		t.Fatalf("unaligned evaluation error = %v, want ErrUnaligned", err)
	}
	if _, ok := a.VerdictOf("msg-bad"); ok {
		t.Fatalf("VerdictOf returned a verdict for unaligned evidence")
	}
	if stats := a.Stats(); stats.Unaligned != 1 || stats.Delivered != 0 {
		t.Fatalf("stats = %+v, want one unaligned rejection", stats)
	}
}

func TestEvaluateRejectsMultipleFrom(t *testing.T) {
	a := impl.NewMailAuthArbiter(testMailAuthConfig())
	registerTestDomain(t, a, "shop.example", impl.DomainPolicy{Disposition: impl.DispositionNone, Alignment: impl.AlignmentRelaxed})
	if _, err := a.SubmitEvidence(impl.MailEvidence{
		MessageID:      "msg-multi",
		EnvelopeDomain: "shop.example",
		HeaderDomain:   "shop.example",
		DKIMDomain:     "shop.example",
		FromCount:      2,
		SPFResult:      "pass",
		DKIMResult:     "pass",
		Lookups:        1,
	}); !errors.Is(err, impl.ErrMultipleFrom) {
		t.Fatalf("multiple from error = %v, want ErrMultipleFrom", err)
	}
	if count := a.MessageCount(); count != 0 {
		t.Fatalf("MessageCount = %d, want 0", count)
	}
	if stats := a.Stats(); stats.Messages != 0 || stats.Delivered != 0 {
		t.Fatalf("stats = %+v, want no messages", stats)
	}
}

func TestDomainCapEnforced(t *testing.T) {
	cfg := testMailAuthConfig()
	cfg.MaxDomains = 2
	a := impl.NewMailAuthArbiter(cfg)
	registerTestDomain(t, a, "one.example", impl.DomainPolicy{Disposition: impl.DispositionNone, Alignment: impl.AlignmentRelaxed})
	registerTestDomain(t, a, "two.example", impl.DomainPolicy{Disposition: impl.DispositionNone, Alignment: impl.AlignmentRelaxed})
	if _, err := a.RegisterDomain("three.example", impl.DomainPolicy{Disposition: impl.DispositionNone, Alignment: impl.AlignmentRelaxed}); !errors.Is(err, impl.ErrDomainCap) {
		t.Fatalf("over domain cap error = %v, want ErrDomainCap", err)
	}
	if err := a.RemoveDomain("one.example"); err != nil {
		t.Fatalf("RemoveDomain failed: %v", err)
	}
	if _, err := a.RegisterDomain("three.example", impl.DomainPolicy{Disposition: impl.DispositionNone, Alignment: impl.AlignmentRelaxed}); err != nil {
		t.Fatalf("RegisterDomain after release failed: %v", err)
	}
	if stats := a.Stats(); stats.Domains != 2 || stats.ActiveDomains != 2 {
		t.Fatalf("stats = %+v, want two active domains", stats)
	}
}

func TestMessageCapEnforced(t *testing.T) {
	cfg := testMailAuthConfig()
	cfg.MaxMessages = 2
	a := impl.NewMailAuthArbiter(cfg)
	registerTestDomain(t, a, "shop.example", impl.DomainPolicy{Disposition: impl.DispositionNone, Alignment: impl.AlignmentRelaxed})
	submitTestMessage(t, a, "msg-1", "shop.example")
	submitTestMessage(t, a, "msg-2", "shop.example")
	if _, err := a.SubmitEvidence(impl.MailEvidence{
		MessageID:      "msg-3",
		EnvelopeDomain: "shop.example",
		HeaderDomain:   "shop.example",
		DKIMDomain:     "shop.example",
		FromCount:      1,
		SPFResult:      "pass",
		DKIMResult:     "pass",
		Lookups:        1,
	}); !errors.Is(err, impl.ErrMessageCap) {
		t.Fatalf("over message cap error = %v, want ErrMessageCap", err)
	}
	if count := a.MessageCount(); count != 2 {
		t.Fatalf("MessageCount = %d, want 2", count)
	}
}

func TestSnapshotRestoresDomainsAndVerdicts(t *testing.T) {
	a := impl.NewMailAuthArbiter(testMailAuthConfig())
	registerTestDomain(t, a, "shop.example", impl.DomainPolicy{Disposition: impl.DispositionQuarantine, Alignment: impl.AlignmentStrict})
	submitTestMessage(t, a, "msg-1", "shop.example")
	if _, err := a.Evaluate("msg-1"); err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewMailAuthArbiter(testMailAuthConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if view, ok := restored.Domain("shop.example"); !ok || view.Disposition != impl.DispositionQuarantine || view.Messages != 1 {
		t.Fatalf("restored domain = %+v/%v, want the quarantine policy and one message", view, ok)
	}
	if verdict, ok := restored.VerdictOf("msg-1"); !ok || verdict.Action != impl.ActionQuarantine || !verdict.Applied {
		t.Fatalf("restored verdict = %+v/%v, want the applied quarantine", verdict, ok)
	}
	if count := restored.QuarantinedCount("shop.example"); count != 1 {
		t.Fatalf("QuarantinedCount = %d, want 1", count)
	}
	submitTestMessage(t, restored, "msg-2", "shop.example")
	if _, err := restored.Evaluate("msg-2"); err != nil {
		t.Fatalf("Evaluate after restore failed: %v", err)
	}
	if stats := restored.Stats(); stats.Messages != 2 || stats.Quarantined != 2 {
		t.Fatalf("stats = %+v, want two quarantined messages", stats)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	a := impl.NewMailAuthArbiter(testMailAuthConfig())
	registerTestDomain(t, a, "shop.example", impl.DomainPolicy{Disposition: impl.DispositionNone, Alignment: impl.AlignmentRelaxed})
	submitTestMessage(t, a, "msg-1", "shop.example")
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(data[:len(data)/2]); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("truncated snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore([]byte("{not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage snapshot error = %v, want ErrBadSnapshot", err)
	}
	if evidence, ok := a.EvidenceOf("msg-1"); !ok || evidence.HeaderDomain != "shop.example" {
		t.Fatalf("evidence after rejected restores = %+v/%v, want the original message", evidence, ok)
	}
	if stats := a.Stats(); stats.Messages != 1 || stats.Domains != 1 {
		t.Fatalf("stats = %+v, want the untouched arbiter", stats)
	}
}

func TestConcurrentDistinctMessagesDeliver(t *testing.T) {
	cfg := testMailAuthConfig()
	cfg.MaxMessages = 16
	a := impl.NewMailAuthArbiter(cfg)
	registerTestDomain(t, a, "shop.example", impl.DomainPolicy{Disposition: impl.DispositionNone, Alignment: impl.AlignmentRelaxed})
	const workers = 8
	for i := 0; i < workers; i++ {
		submitTestMessage(t, a, fmt.Sprintf("msg-%02d", i), "shop.example")
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = a.Evaluate(fmt.Sprintf("msg-%02d", i))
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("evaluate %d failed: %v", i, err)
		}
	}
	if stats := a.Stats(); stats.Delivered != workers || stats.Messages != workers {
		t.Fatalf("stats = %+v, want %d deliveries", stats, workers)
	}
}
