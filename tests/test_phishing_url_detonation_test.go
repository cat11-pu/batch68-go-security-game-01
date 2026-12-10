package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-phishing-url-detonation"
)

func testSandboxConfig() impl.Config {
	return impl.Config{
		MaxDomains:  6,
		MaxURLs:     8,
		MaxHops:     3,
		MaxEvidence: 12,
		MaxScan:     32,
	}
}

func newSandbox(t *testing.T) *impl.PhishingURLSandbox {
	t.Helper()
	return impl.NewPhishingURLSandbox(testSandboxConfig())
}

func registerDomain(t *testing.T, sandbox *impl.PhishingURLSandbox, domain string) impl.DomainView {
	t.Helper()
	view, err := sandbox.RegisterDomain(domain)
	if err != nil {
		t.Fatalf("RegisterDomain(%s): %v", domain, err)
	}
	return view
}

func submitURL(t *testing.T, sandbox *impl.PhishingURLSandbox, evidence impl.Evidence) impl.Judgement {
	t.Helper()
	judgement, err := sandbox.SubmitURL(evidence)
	if err != nil {
		t.Fatalf("SubmitURL(%s): %v", evidence.URL, err)
	}
	checkSandboxScanned(t, judgement.Scanned, sandbox.Config().MaxScan)
	return judgement
}

func quarantineURL(t *testing.T, sandbox *impl.PhishingURLSandbox, url string) impl.QuarantineReceipt {
	t.Helper()
	receipt, err := sandbox.QuarantineURL(url)
	if err != nil {
		t.Fatalf("QuarantineURL(%s): %v", url, err)
	}
	return receipt
}

func releaseURL(t *testing.T, sandbox *impl.PhishingURLSandbox, url string) impl.QuarantineReceipt {
	t.Helper()
	receipt, err := sandbox.ReleaseURL(url)
	if err != nil {
		t.Fatalf("ReleaseURL(%s): %v", url, err)
	}
	return receipt
}

func expireVerdicts(t *testing.T, sandbox *impl.PhishingURLSandbox) impl.ExpireReport {
	t.Helper()
	report, err := sandbox.ExpireVerdicts()
	if err != nil {
		t.Fatalf("ExpireVerdicts: %v", err)
	}
	checkSandboxScanned(t, report.Scanned, sandbox.Config().MaxScan)
	return report
}

func appendHop(t *testing.T, sandbox *impl.PhishingURLSandbox, url, hop string) impl.EvidenceView {
	t.Helper()
	view, err := sandbox.AppendHop(url, hop)
	if err != nil {
		t.Fatalf("AppendHop(%s): %v", url, err)
	}
	return view
}

func checkSandboxScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func wantSandboxStrings(t *testing.T, what string, got, want []string) {
	t.Helper()
	if want == nil {
		if len(got) != 0 {
			t.Fatalf("%s = %v, want none", what, got)
		}
		return
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewSandboxReportsEmptyState(t *testing.T) {
	sandbox := impl.NewPhishingURLSandbox(testSandboxConfig())
	if got := sandbox.Config(); got != testSandboxConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testSandboxConfig())
	}
	if got := sandbox.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := sandbox.Domains(); len(got) != 0 {
		t.Fatalf("Domains() = %v, want none", got)
	}
	if view, ok := sandbox.Domain("a.example"); ok || view.Domain != "" {
		t.Fatalf("Domain(a.example) = %+v/%v, want an unknown domain", view, ok)
	}
	if got := sandbox.URLs(); len(got) != 0 {
		t.Fatalf("URLs() = %v, want none", got)
	}
	if view, ok := sandbox.Judgement("https://a.example/login"); ok || view.URL != "" {
		t.Fatalf("Judgement = %+v/%v, want no judgement", view, ok)
	}
	if view, ok := sandbox.URLView("https://a.example/login"); ok || view.URL != "" {
		t.Fatalf("URLView = %+v/%v, want no url", view, ok)
	}
	if view, ok := sandbox.Evidence("https://a.example/login"); ok || view.URL != "" {
		t.Fatalf("Evidence = %+v/%v, want no evidence", view, ok)
	}
	if got := sandbox.RedirectChain("https://a.example/login"); len(got) != 0 {
		t.Fatalf("RedirectChain() = %v, want none", got)
	}
	if got := sandbox.QuarantinedURLs(); len(got) != 0 {
		t.Fatalf("QuarantinedURLs() = %v, want none", got)
	}
	if got := sandbox.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := sandbox.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := sandbox.LastSubmit(); got != (impl.Judgement{}) {
		t.Fatalf("LastSubmit() = %+v, want zero", got)
	}
	if got := sandbox.LastExpire(); got != (impl.ExpireReport{}) {
		t.Fatalf("LastExpire() = %+v, want zero", got)
	}
	if got := sandbox.LastQuarantine(); got != (impl.QuarantineReceipt{}) {
		t.Fatalf("LastQuarantine() = %+v, want zero", got)
	}
	if err := sandbox.Validate(); err != nil {
		t.Fatalf("Validate() on an empty sandbox: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	sandbox := newSandbox(t)
	registerDomain(t, sandbox, "a.example")
	registerDomain(t, sandbox, "b.example")
	tight := testSandboxConfig()
	tight.MaxDomains = 1
	if err := sandbox.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the domain count = %v, want ErrConfig", err)
	}
	if got := sandbox.Config(); got != testSandboxConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	wide := impl.Config{
		MaxDomains:  5,
		MaxURLs:     10,
		MaxHops:     4,
		MaxEvidence: 16,
		MaxScan:     40,
	}
	if err := sandbox.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := sandbox.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	view := registerDomain(t, sandbox, "c.example")
	if view != (impl.DomainView{Domain: "c.example", Generation: 1, Revision: 3}) {
		t.Fatalf("RegisterDomain(c.example) = %+v, want the third revision", view)
	}
	if err := sandbox.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	if err := sandbox.Configure(impl.Config{
		MaxDomains:  5,
		MaxURLs:     10,
		MaxHops:     -1,
		MaxEvidence: 16,
		MaxScan:     40,
	}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative hop bound = %v, want ErrConfig", err)
	}
	if got := sandbox.Config(); got != wide {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, wide)
	}
	stats := sandbox.Stats()
	if stats.Registered != 3 || stats.Rejected != 3 || stats.Domains != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three registrations and three rejections", stats)
	}
	if got := sandbox.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
}

func TestRegisterDomainIndexesGenerations(t *testing.T) {
	sandbox := newSandbox(t)
	if view := registerDomain(t, sandbox, "a.example"); view != (impl.DomainView{Domain: "a.example", Generation: 1, Revision: 1}) {
		t.Fatalf("RegisterDomain(a.example) = %+v, want the first generation", view)
	}
	registerDomain(t, sandbox, "b.example")
	registerDomain(t, sandbox, "c.example")
	if view, ok := sandbox.Domain("a.example"); !ok || view != (impl.DomainView{Domain: "a.example", Generation: 1, Revision: 1}) {
		t.Fatalf("Domain(a.example) = %+v/%v, want the registered domain", view, ok)
	}
	wantSandboxStrings(t, "Domains()", sandbox.Domains(), []string{"a.example", "b.example", "c.example"})
	if _, err := sandbox.RegisterDomain("a.example"); !errors.Is(err, impl.ErrDuplicateDomain) {
		t.Fatalf("repeated RegisterDomain = %v, want ErrDuplicateDomain", err)
	}
	if _, err := sandbox.RegisterDomain(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterDomain with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := sandbox.ReregisterDomain("ghost.example"); !errors.Is(err, impl.ErrUnknownDomain) {
		t.Fatalf("ReregisterDomain for an unknown domain = %v, want ErrUnknownDomain", err)
	}
	view, err := sandbox.ReregisterDomain("a.example")
	if err != nil {
		t.Fatalf("ReregisterDomain(a.example): %v", err)
	}
	if view != (impl.DomainView{Domain: "a.example", Generation: 2, Reregistrations: 1, Revision: 4}) {
		t.Fatalf("ReregisterDomain(a.example) = %+v, want the second generation at revision 4", view)
	}
	small := impl.NewPhishingURLSandbox(impl.Config{
		MaxDomains:  2,
		MaxURLs:     4,
		MaxHops:     2,
		MaxEvidence: 4,
		MaxScan:     16,
	})
	registerDomain(t, small, "x.example")
	registerDomain(t, small, "y.example")
	if _, err := small.RegisterDomain("z.example"); !errors.Is(err, impl.ErrDomainLimit) {
		t.Fatalf("RegisterDomain past the domain capacity = %v, want ErrDomainLimit", err)
	}
	stats := sandbox.Stats()
	if stats.Registered != 3 || stats.Reregistrations != 1 || stats.Rejected != 3 || stats.Domains != 3 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want three registrations and one reregistration", stats)
	}
	if err := sandbox.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSubmitURLJudgesEvidence(t *testing.T) {
	sandbox := newSandbox(t)
	registerDomain(t, sandbox, "a.example")
	clean := submitURL(t, sandbox, impl.Evidence{URL: "https://a.example/index", Domain: "a.example", Screenshot: "s1"})
	clean.Scanned = 0
	if clean != (impl.Judgement{URL: "https://a.example/index", Domain: "a.example", Generation: 1, Verdict: impl.VerdictClean, Revision: 2}) {
		t.Fatalf("SubmitURL(clean) = %+v, want a clean verdict", clean)
	}
	hops := []string{"https://a.example/step", "https://b.example/landing"}
	suspicious := submitURL(t, sandbox, impl.Evidence{URL: "https://a.example/promo", Domain: "a.example", Redirects: hops, Screenshot: "s2"})
	suspicious.Scanned = 0
	if suspicious != (impl.Judgement{
		URL: "https://a.example/promo", Domain: "a.example", Generation: 1, Verdict: impl.VerdictSuspicious, Redirects: 2, Revision: 3,
	}) {
		t.Fatalf("SubmitURL(two hops) = %+v, want a suspicious verdict", suspicious)
	}
	phishingEvidence := impl.Evidence{
		URL:        "https://a.example/login",
		Domain:     "a.example",
		Redirects:  []string{"https://a.example/go"},
		FormFields: 2,
		Screenshot: "s3",
	}
	phishing := submitURL(t, sandbox, phishingEvidence)
	phishing.Scanned = 0
	if phishing != (impl.Judgement{
		URL: "https://a.example/login", Domain: "a.example", Generation: 1, Verdict: impl.VerdictPhishing, Redirects: 1, Revision: 4,
	}) {
		t.Fatalf("SubmitURL(credential form) = %+v, want a phishing verdict", phishing)
	}
	wantSandboxStrings(t, "URLs()", sandbox.URLs(), []string{
		"https://a.example/index", "https://a.example/login", "https://a.example/promo",
	})
	if got := sandbox.RedirectChain("https://a.example/login"); !slices.Equal(got, []string{"https://a.example/go"}) {
		t.Fatalf("RedirectChain(login) = %v, want the retained hop", got)
	}
	if view, ok := sandbox.URLView("https://a.example/login"); !ok || view != (impl.URLView{
		URL: "https://a.example/login", Domain: "a.example", Generation: 1, Verdict: impl.VerdictPhishing, Redirects: 1, Revision: 4,
	}) {
		t.Fatalf("URLView(login) = %+v/%v, want the phishing view", view, ok)
	}
	repeated := submitURL(t, sandbox, phishingEvidence)
	repeated.Scanned = 0
	if repeated != (impl.Judgement{
		URL: "https://a.example/login", Domain: "a.example", Generation: 1, Verdict: impl.VerdictPhishing, Redirects: 1, Cached: true, Revision: 5,
	}) {
		t.Fatalf("repeated SubmitURL = %+v, want the retained judgement", repeated)
	}
	if got := sandbox.Summary(); got != (impl.Summary{Domains: 1, URLs: 3, Evidence: 3, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want three urls over three hops", got)
	}
	stats := sandbox.Stats()
	if stats.Registered != 1 || stats.Submits != 4 || stats.Clean != 1 || stats.Suspicious != 1 || stats.Phishing != 1 ||
		stats.Domains != 1 || stats.URLs != 3 || stats.Scanned != 1 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want four submissions over three verdicts", stats)
	}
	if got := sandbox.LastSubmit(); got.URL != "https://a.example/login" || !got.Cached {
		t.Fatalf("LastSubmit() = %+v, want the retained submission", got)
	}
	if err := sandbox.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSubmitURLOnReregisteredGeneration(t *testing.T) {
	sandbox := newSandbox(t)
	registerDomain(t, sandbox, "a.example")
	first, err := sandbox.ReregisterDomain("a.example")
	if err != nil {
		t.Fatalf("ReregisterDomain(a.example): %v", err)
	}
	if first.Generation != 2 {
		t.Fatalf("Generation after one reregistration = %d, want 2", first.Generation)
	}
	second, err := sandbox.ReregisterDomain("a.example")
	if err != nil {
		t.Fatalf("ReregisterDomain(a.example): %v", err)
	}
	if second != (impl.DomainView{Domain: "a.example", Generation: 3, Reregistrations: 2, Revision: 3}) {
		t.Fatalf("ReregisterDomain(a.example) = %+v, want the third generation", second)
	}
	judgement := submitURL(t, sandbox, impl.Evidence{
		URL:        "https://a.example/login",
		Domain:     "a.example",
		Redirects:  []string{"https://a.example/go"},
		FormFields: 1,
		Screenshot: "s1",
	})
	judgement.Scanned = 0
	if judgement != (impl.Judgement{
		URL: "https://a.example/login", Domain: "a.example", Generation: 3, Verdict: impl.VerdictPhishing, Redirects: 1, Revision: 4,
	}) {
		t.Fatalf("SubmitURL under the third generation = %+v, want the judgement tagged with generation 3", judgement)
	}
	if view, ok := sandbox.Domain("a.example"); !ok || view != (impl.DomainView{
		Domain: "a.example", Generation: 3, Reregistrations: 2, URLs: 1, Revision: 3,
	}) {
		t.Fatalf("Domain(a.example) = %+v/%v, want two reregistrations and one url", view, ok)
	}
	stats := sandbox.Stats()
	if stats.Reregistrations != 2 || stats.Submits != 1 || stats.Phishing != 1 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want two reregistrations and one judgement", stats)
	}
	if err := sandbox.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestQuarantineURLSealsPhishing(t *testing.T) {
	sandbox := newSandbox(t)
	registerDomain(t, sandbox, "a.example")
	submitURL(t, sandbox, impl.Evidence{
		URL:        "https://a.example/login",
		Domain:     "a.example",
		Redirects:  []string{"https://a.example/go"},
		FormFields: 2,
		Screenshot: "s1",
	})
	submitURL(t, sandbox, impl.Evidence{URL: "https://a.example/index", Domain: "a.example", Screenshot: "s2"})
	if _, err := sandbox.QuarantineURL("https://a.example/ghost"); !errors.Is(err, impl.ErrUnknownURL) {
		t.Fatalf("QuarantineURL for an unknown url = %v, want ErrUnknownURL", err)
	}
	if _, err := sandbox.QuarantineURL("https://a.example/index"); !errors.Is(err, impl.ErrNotPhishing) {
		t.Fatalf("QuarantineURL of a clean url = %v, want ErrNotPhishing", err)
	}
	receipt := quarantineURL(t, sandbox, "https://a.example/login")
	if receipt != (impl.QuarantineReceipt{URL: "https://a.example/login", Quarantined: true, Evidence: 1, Revision: 4}) {
		t.Fatalf("QuarantineURL(login) = %+v, want the sealed url at revision 4", receipt)
	}
	wantSandboxStrings(t, "QuarantinedURLs()", sandbox.QuarantinedURLs(), []string{"https://a.example/login"})
	if view, ok := sandbox.URLView("https://a.example/login"); !ok || view != (impl.URLView{
		URL: "https://a.example/login", Domain: "a.example", Generation: 1, Verdict: impl.VerdictPhishing, Redirects: 1, Quarantined: true, Revision: 4,
	}) {
		t.Fatalf("URLView(login) = %+v/%v, want the quarantined url", view, ok)
	}
	if got := sandbox.Summary(); got != (impl.Summary{Domains: 1, URLs: 2, Quarantined: 1, Evidence: 1, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want one quarantined url", got)
	}
	released := releaseURL(t, sandbox, "https://a.example/login")
	if released != (impl.QuarantineReceipt{URL: "https://a.example/login", Quarantined: false, Evidence: 1, Revision: 5}) {
		t.Fatalf("ReleaseURL(login) = %+v, want the marker lifted at revision 5", released)
	}
	wantSandboxStrings(t, "QuarantinedURLs() after release", sandbox.QuarantinedURLs(), nil)
	if view, ok := sandbox.URLView("https://a.example/login"); !ok || view.Quarantined || view.Verdict != impl.VerdictPhishing {
		t.Fatalf("URLView(login) after release = %+v/%v, want the judgement kept", view, ok)
	}
	stats := sandbox.Stats()
	if stats.Submits != 2 || stats.Clean != 1 || stats.Phishing != 1 || stats.Quarantines != 1 ||
		stats.Releases != 1 || stats.Rejected != 2 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want one quarantine and one release", stats)
	}
	if err := sandbox.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestExpireVerdictsKeepsCurrentJudgements(t *testing.T) {
	sandbox := newSandbox(t)
	registerDomain(t, sandbox, "a.example")
	submitURL(t, sandbox, impl.Evidence{URL: "https://a.example/index", Domain: "a.example", Screenshot: "s1"})
	submitURL(t, sandbox, impl.Evidence{
		URL: "https://a.example/promo", Domain: "a.example",
		Redirects: []string{"https://a.example/one", "https://b.example/two"}, Screenshot: "s2",
	})
	submitURL(t, sandbox, impl.Evidence{
		URL: "https://a.example/login", Domain: "a.example",
		Redirects: []string{"https://a.example/go"}, FormFields: 1, Screenshot: "s3",
	})
	report := expireVerdicts(t, sandbox)
	report.Scanned = 0
	if report != (impl.ExpireReport{Expired: 0, Kept: 3, Revision: 4}) {
		t.Fatalf("ExpireVerdicts() = %+v, want the current judgements kept", report)
	}
	for _, url := range []string{"https://a.example/index", "https://a.example/promo", "https://a.example/login"} {
		if _, ok := sandbox.Judgement(url); !ok {
			t.Fatalf("Judgement(%s) vanished from a current generation", url)
		}
	}
	if got := sandbox.Summary(); got != (impl.Summary{Domains: 1, URLs: 3, Evidence: 3, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want the three judgements retained", got)
	}
	stats := sandbox.Stats()
	if stats.Expired != 0 || stats.Scanned != 3 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want a pass that expires nothing", stats)
	}
	if got := sandbox.LastExpire(); got.Expired != 0 || got.Kept != 3 || got.Revision != 4 {
		t.Fatalf("LastExpire() = %+v, want the retained judgements", got)
	}
	if err := sandbox.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedDomains(t *testing.T) {
	sandbox := newSandbox(t)
	registerDomain(t, sandbox, "a.example")
	if _, err := sandbox.RegisterDomain("a.example"); !errors.Is(err, impl.ErrDuplicateDomain) {
		t.Fatalf("repeated RegisterDomain = %v, want ErrDuplicateDomain", err)
	}
	if _, err := sandbox.RegisterDomain(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterDomain with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := sandbox.ReregisterDomain("ghost.example"); !errors.Is(err, impl.ErrUnknownDomain) {
		t.Fatalf("ReregisterDomain for an unknown domain = %v, want ErrUnknownDomain", err)
	}
	stats := sandbox.Stats()
	if stats.Registered != 1 || stats.Reregistrations != 0 || stats.Rejected != 3 || stats.Domains != 1 || stats.Revision != 1 {
		t.Fatalf("Stats() = %+v, want one registration and three rejections", stats)
	}
	if view, ok := sandbox.Domain("a.example"); !ok || view.Generation != 1 || view.Reregistrations != 0 {
		t.Fatalf("Domain(a.example) = %+v/%v, want the generation unchanged by the rejections", view, ok)
	}
	if err := sandbox.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSubmissionsAndEvidence(t *testing.T) {
	sandbox := newSandbox(t)
	registerDomain(t, sandbox, "a.example")
	if _, err := sandbox.SubmitURL(impl.Evidence{Domain: "a.example"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SubmitURL with an empty url = %v, want ErrArgument", err)
	}
	if _, err := sandbox.SubmitURL(impl.Evidence{URL: "https://a.example/login"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SubmitURL with an empty domain = %v, want ErrArgument", err)
	}
	if _, err := sandbox.SubmitURL(impl.Evidence{URL: "https://a.example/login", Domain: "ghost.example"}); !errors.Is(err, impl.ErrUnknownDomain) {
		t.Fatalf("SubmitURL for an unknown domain = %v, want ErrUnknownDomain", err)
	}
	if _, err := sandbox.SubmitURL(impl.Evidence{
		URL: "https://a.example/login", Domain: "a.example", FormFields: -1,
	}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SubmitURL with a negative form count = %v, want ErrArgument", err)
	}
	if _, err := sandbox.SubmitURL(impl.Evidence{
		URL: "https://a.example/login", Domain: "a.example",
		Redirects: []string{"h1", "h2", "h3", "h4"},
	}); !errors.Is(err, impl.ErrHopLimit) {
		t.Fatalf("SubmitURL past the hop budget = %v, want ErrHopLimit", err)
	}
	submitURL(t, sandbox, impl.Evidence{URL: "https://a.example/login", Domain: "a.example", Screenshot: "s1"})
	if _, err := sandbox.AppendHop("https://a.example/ghost", "h1"); !errors.Is(err, impl.ErrUnknownURL) {
		t.Fatalf("AppendHop for an unknown url = %v, want ErrUnknownURL", err)
	}
	if _, err := sandbox.AppendHop("https://a.example/login", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AppendHop with an empty hop = %v, want ErrArgument", err)
	}
	view := appendHop(t, sandbox, "https://a.example/login", "https://a.example/go")
	if view != (impl.EvidenceView{
		URL: "https://a.example/login", Domain: "a.example", Generation: 1, Redirects: 1, FormFields: 0, Screenshot: "s1", Revision: 3,
	}) {
		t.Fatalf("AppendHop(login) = %+v, want one retained hop at revision 3", view)
	}
	if _, err := sandbox.RecordScreenshot("https://a.example/ghost", "s9"); !errors.Is(err, impl.ErrUnknownURL) {
		t.Fatalf("RecordScreenshot for an unknown url = %v, want ErrUnknownURL", err)
	}
	if _, err := sandbox.RecordScreenshot("https://a.example/login", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RecordScreenshot with an empty digest = %v, want ErrArgument", err)
	}
	shot, err := sandbox.RecordScreenshot("https://a.example/login", "s9")
	if err != nil {
		t.Fatalf("RecordScreenshot(login): %v", err)
	}
	if shot != (impl.EvidenceView{
		URL: "https://a.example/login", Domain: "a.example", Generation: 1, Redirects: 1, FormFields: 0, Screenshot: "s9", Revision: 4,
	}) {
		t.Fatalf("RecordScreenshot(login) = %+v, want the new digest at revision 4", shot)
	}
	stats := sandbox.Stats()
	if stats.Rejected != 9 || stats.Submits != 1 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want one submission and nine rejections", stats)
	}
	if err := sandbox.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedQuarantineAndRelease(t *testing.T) {
	sandbox := newSandbox(t)
	registerDomain(t, sandbox, "a.example")
	submitURL(t, sandbox, impl.Evidence{URL: "https://a.example/index", Domain: "a.example", Screenshot: "s1"})
	if _, err := sandbox.QuarantineURL("https://a.example/ghost"); !errors.Is(err, impl.ErrUnknownURL) {
		t.Fatalf("QuarantineURL for an unknown url = %v, want ErrUnknownURL", err)
	}
	if _, err := sandbox.QuarantineURL("https://a.example/index"); !errors.Is(err, impl.ErrNotPhishing) {
		t.Fatalf("QuarantineURL of a clean url = %v, want ErrNotPhishing", err)
	}
	if _, err := sandbox.ReleaseURL("https://a.example/index"); !errors.Is(err, impl.ErrNotQuarantined) {
		t.Fatalf("ReleaseURL outside quarantine = %v, want ErrNotQuarantined", err)
	}
	if _, err := sandbox.ReleaseURL("https://a.example/ghost"); !errors.Is(err, impl.ErrUnknownURL) {
		t.Fatalf("ReleaseURL for an unknown url = %v, want ErrUnknownURL", err)
	}
	submitURL(t, sandbox, impl.Evidence{
		URL: "https://a.example/login", Domain: "a.example",
		Redirects: []string{"https://a.example/go"}, FormFields: 1, Screenshot: "s2",
	})
	quarantineURL(t, sandbox, "https://a.example/login")
	if _, err := sandbox.QuarantineURL("https://a.example/login"); !errors.Is(err, impl.ErrAlreadyQuarantined) {
		t.Fatalf("repeated QuarantineURL = %v, want ErrAlreadyQuarantined", err)
	}
	stats := sandbox.Stats()
	if stats.Rejected != 5 || stats.Quarantines != 1 || stats.Submits != 2 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want five rejections and one quarantine", stats)
	}
	if view, ok := sandbox.URLView("https://a.example/login"); !ok || !view.Quarantined || view.Verdict != impl.VerdictPhishing {
		t.Fatalf("URLView(login) = %+v/%v, want the quarantined url unchanged by the rejections", view, ok)
	}
	if err := sandbox.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDomainURLAndEvidenceQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxDomains:  2,
		MaxURLs:     3,
		MaxHops:     2,
		MaxEvidence: 4,
		MaxScan:     16,
	}
	sandbox := impl.NewPhishingURLSandbox(cfg)
	registerDomain(t, sandbox, "a.example")
	registerDomain(t, sandbox, "b.example")
	if _, err := sandbox.RegisterDomain("c.example"); !errors.Is(err, impl.ErrDomainLimit) {
		t.Fatalf("RegisterDomain past the domain capacity = %v, want ErrDomainLimit", err)
	}
	for _, url := range []string{"https://a.example/one", "https://a.example/two", "https://a.example/three"} {
		submitURL(t, sandbox, impl.Evidence{URL: url, Domain: "a.example", Screenshot: "s"})
	}
	if _, err := sandbox.SubmitURL(impl.Evidence{URL: "https://a.example/four", Domain: "a.example"}); !errors.Is(err, impl.ErrURLLimit) {
		t.Fatalf("SubmitURL past the url capacity = %v, want ErrURLLimit", err)
	}
	tight := cfg
	tight.MaxDomains = 1
	if err := sandbox.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the domain count = %v, want ErrConfig", err)
	}
	wide := cfg
	wide.MaxDomains = 3
	wide.MaxURLs = 4
	if err := sandbox.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	registerDomain(t, sandbox, "c.example")
	submitURL(t, sandbox, impl.Evidence{URL: "https://a.example/four", Domain: "a.example"})
	appendHop(t, sandbox, "https://a.example/one", "h1")
	appendHop(t, sandbox, "https://a.example/one", "h2")
	if _, err := sandbox.AppendHop("https://a.example/one", "h3"); !errors.Is(err, impl.ErrHopLimit) {
		t.Fatalf("AppendHop past the per-url budget = %v, want ErrHopLimit", err)
	}
	appendHop(t, sandbox, "https://a.example/two", "h1")
	appendHop(t, sandbox, "https://a.example/three", "h1")
	if _, err := sandbox.AppendHop("https://a.example/four", "h1"); !errors.Is(err, impl.ErrEvidenceLimit) {
		t.Fatalf("AppendHop past the evidence budget = %v, want ErrEvidenceLimit", err)
	}
	stats := sandbox.Stats()
	if stats.Registered != 3 || stats.Submits != 4 || stats.Rejected != 5 ||
		stats.Domains != 3 || stats.URLs != 4 || stats.Revision != 11 {
		t.Fatalf("Stats() = %+v, want four submissions and five rejections", stats)
	}
	if got := sandbox.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if err := sandbox.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanBudgetOnSubmitAndExpire(t *testing.T) {
	cfg := impl.Config{
		MaxDomains:  4,
		MaxURLs:     6,
		MaxHops:     3,
		MaxEvidence: 6,
		MaxScan:     4,
	}
	sandbox := impl.NewPhishingURLSandbox(cfg)
	registerDomain(t, sandbox, "a.example")
	submitURL(t, sandbox, impl.Evidence{URL: "https://a.example/index", Domain: "a.example", Screenshot: "s1"})
	submitURL(t, sandbox, impl.Evidence{
		URL: "https://a.example/promo", Domain: "a.example",
		Redirects: []string{"https://a.example/one", "https://b.example/two"}, Screenshot: "s2",
	})
	submitURL(t, sandbox, impl.Evidence{
		URL: "https://a.example/login", Domain: "a.example",
		Redirects: []string{"https://a.example/go"}, FormFields: 2, Screenshot: "s3",
	})
	report := expireVerdicts(t, sandbox)
	report.Scanned = 0
	if report != (impl.ExpireReport{Expired: 0, Kept: 3, Revision: 4}) {
		t.Fatalf("ExpireVerdicts() = %+v, want three retained judgements at revision 4", report)
	}
	quarantineURL(t, sandbox, "https://a.example/login")
	stats := sandbox.Stats()
	if stats.Submits != 3 || stats.Clean != 1 || stats.Suspicious != 1 || stats.Phishing != 1 ||
		stats.Quarantines != 1 || stats.Expired != 0 || stats.Scanned != 3 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want three submissions and one quarantine", stats)
	}
	if got := sandbox.Summary(); got != (impl.Summary{Domains: 1, URLs: 3, Quarantined: 1, Evidence: 3, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want one quarantined url over three hops", got)
	}
	if got := sandbox.LastExpire(); got != (impl.ExpireReport{Scanned: 3, Expired: 0, Kept: 3, Revision: 4}) {
		t.Fatalf("LastExpire() = %+v, want the three current judgements", got)
	}
	if err := sandbox.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsSandbox(t *testing.T) {
	source := newSandbox(t)
	registerDomain(t, source, "a.example")
	registerDomain(t, source, "b.example")
	submitURL(t, source, impl.Evidence{URL: "https://a.example/index", Domain: "a.example", Screenshot: "s1"})
	submitURL(t, source, impl.Evidence{
		URL: "https://b.example/promo", Domain: "b.example",
		Redirects: []string{"https://b.example/one", "https://c.example/two"}, Screenshot: "s2",
	})
	submitURL(t, source, impl.Evidence{
		URL: "https://b.example/login", Domain: "b.example",
		Redirects: []string{"https://b.example/go"}, FormFields: 2, Screenshot: "s3",
	})
	quarantineURL(t, source, "https://b.example/login")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewPhishingURLSandbox(impl.Config{
		MaxDomains:  10,
		MaxURLs:     12,
		MaxHops:     4,
		MaxEvidence: 16,
		MaxScan:     64,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testSandboxConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testSandboxConfig())
	}
	wantSandboxStrings(t, "Domains() after restore", fresh.Domains(), []string{"a.example", "b.example"})
	if view, ok := fresh.Domain("a.example"); !ok || view != (impl.DomainView{Domain: "a.example", Generation: 1, URLs: 1, Revision: 1}) {
		t.Fatalf("Domain(a.example) after restore = %+v/%v, want one url", view, ok)
	}
	if view, ok := fresh.Domain("b.example"); !ok || view != (impl.DomainView{Domain: "b.example", Generation: 1, URLs: 2, Revision: 2}) {
		t.Fatalf("Domain(b.example) after restore = %+v/%v, want two urls", view, ok)
	}
	wantSandboxStrings(t, "URLs() after restore", fresh.URLs(), []string{
		"https://a.example/index", "https://b.example/login", "https://b.example/promo",
	})
	if view, ok := fresh.URLView("https://a.example/index"); !ok || view != (impl.URLView{
		URL: "https://a.example/index", Domain: "a.example", Generation: 1, Verdict: impl.VerdictClean, Revision: 3,
	}) {
		t.Fatalf("URLView(index) after restore = %+v/%v, want the clean url", view, ok)
	}
	if view, ok := fresh.URLView("https://b.example/login"); !ok || view != (impl.URLView{
		URL: "https://b.example/login", Domain: "b.example", Generation: 1, Verdict: impl.VerdictPhishing, Redirects: 1, Quarantined: true, Revision: 6,
	}) {
		t.Fatalf("URLView(login) after restore = %+v/%v, want the quarantined url", view, ok)
	}
	if view, ok := fresh.Judgement("https://b.example/login"); !ok || view != (impl.Judgement{
		URL: "https://b.example/login", Domain: "b.example", Generation: 1, Verdict: impl.VerdictPhishing, Redirects: 1, Scanned: 1, Revision: 5,
	}) {
		t.Fatalf("Judgement(login) after restore = %+v/%v, want the retained judgement", view, ok)
	}
	if view, ok := fresh.Evidence("https://b.example/login"); !ok || view != (impl.EvidenceView{
		URL: "https://b.example/login", Domain: "b.example", Generation: 1, Redirects: 1, FormFields: 2, Screenshot: "s3", Revision: 5,
	}) {
		t.Fatalf("Evidence(login) after restore = %+v/%v, want the retained evidence", view, ok)
	}
	if got := fresh.RedirectChain("https://b.example/promo"); !slices.Equal(got, []string{"https://b.example/one", "https://c.example/two"}) {
		t.Fatalf("RedirectChain(promo) after restore = %v, want the retained chain", got)
	}
	wantSandboxStrings(t, "QuarantinedURLs() after restore", fresh.QuarantinedURLs(), []string{"https://b.example/login"})
	if got := fresh.Summary(); got != (impl.Summary{Domains: 2, URLs: 3, Quarantined: 1, Evidence: 3, Revision: 6}) {
		t.Fatalf("Summary() after restore = %+v, want the snapshot shape", got)
	}
	stats := fresh.Stats()
	if stats.Registered != 2 || stats.Submits != 3 || stats.Clean != 1 || stats.Suspicious != 1 || stats.Phishing != 1 ||
		stats.Quarantines != 1 || stats.Restores != 1 || stats.Domains != 2 || stats.URLs != 3 ||
		stats.Quarantined != 1 || stats.Scanned != 1 || stats.Revision != 6 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	next := submitURL(t, fresh, impl.Evidence{URL: "https://a.example/next", Domain: "a.example", Screenshot: "s4"})
	next.Scanned = 0
	if next != (impl.Judgement{URL: "https://a.example/next", Domain: "a.example", Generation: 1, Verdict: impl.VerdictClean, Revision: 7}) {
		t.Fatalf("SubmitURL(next) after restore = %+v, want a clean judgement", next)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointAfterReleaseKeepsSandbox(t *testing.T) {
	source := newSandbox(t)
	registerDomain(t, source, "a.example")
	submitURL(t, source, impl.Evidence{
		URL: "https://a.example/login", Domain: "a.example",
		Redirects: []string{"https://a.example/go"}, FormFields: 2, Screenshot: "s1",
	})
	submitURL(t, source, impl.Evidence{URL: "https://a.example/index", Domain: "a.example", Screenshot: "s2"})
	quarantineURL(t, source, "https://a.example/login")
	first, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	middle := impl.NewPhishingURLSandbox(testSandboxConfig())
	if err := middle.Restore(first); err != nil {
		t.Fatalf("Restore into the middle sandbox: %v", err)
	}
	releaseURL(t, middle, "https://a.example/login")
	second, err := middle.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after release: %v", err)
	}
	fresh := impl.NewPhishingURLSandbox(testSandboxConfig())
	if err := fresh.Restore(second); err != nil {
		t.Fatalf("Restore into the fresh sandbox: %v", err)
	}
	wantSandboxStrings(t, "QuarantinedURLs() after the second restore", fresh.QuarantinedURLs(), nil)
	if view, ok := fresh.URLView("https://a.example/login"); !ok || view != (impl.URLView{
		URL: "https://a.example/login", Domain: "a.example", Generation: 1, Verdict: impl.VerdictPhishing, Redirects: 1, Revision: 5,
	}) {
		t.Fatalf("URLView(login) after the second restore = %+v/%v, want the released url", view, ok)
	}
	if got := fresh.Summary(); got != (impl.Summary{Domains: 1, URLs: 2, Evidence: 1, Revision: 5}) {
		t.Fatalf("Summary() after the second restore = %+v, want two urls without a quarantine", got)
	}
	if got := fresh.Stats().Restores; got != 2 {
		t.Fatalf("Stats().Restores = %d, want two restores", got)
	}
	if got := fresh.Stats().Releases; got != 1 {
		t.Fatalf("Stats().Releases = %d, want one release", got)
	}
	next := submitURL(t, fresh, impl.Evidence{URL: "https://a.example/next", Domain: "a.example", Screenshot: "s3"})
	next.Scanned = 0
	if next != (impl.Judgement{URL: "https://a.example/next", Domain: "a.example", Generation: 1, Verdict: impl.VerdictClean, Revision: 6}) {
		t.Fatalf("SubmitURL(next) after the second restore = %+v, want a clean judgement", next)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelSubmitsOnDistinctURLs(t *testing.T) {
	sandbox := newSandbox(t)
	domains := []string{"d0.example", "d1.example", "d2.example", "d3.example", "d4.example", "d5.example"}
	for _, domain := range domains {
		registerDomain(t, sandbox, domain)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(domains))
	for _, domain := range domains {
		wg.Add(1)
		go func(domain string) {
			defer wg.Done()
			_, err := sandbox.SubmitURL(impl.Evidence{
				URL:        "https://" + domain + "/index",
				Domain:     domain,
				Screenshot: "shot-" + domain,
			})
			if err != nil {
				failures <- err
			}
		}(domain)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("SubmitURL: %v", err)
	}
	for _, domain := range domains {
		view, ok := sandbox.Domain(domain)
		if !ok || view.URLs != 1 || view.Generation != 1 || view.Reregistrations != 0 {
			t.Fatalf("Domain(%s) = %+v/%v, want one url at the first generation", domain, view, ok)
		}
	}
	stats := sandbox.Stats()
	if stats.Registered != 6 || stats.Submits != 6 || stats.Clean != 6 || stats.Domains != 6 ||
		stats.URLs != 6 || stats.Rejected != 0 || stats.Revision != 12 {
		t.Fatalf("Stats() = %+v, want six parallel submissions over distinct domains", stats)
	}
	if err := sandbox.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
