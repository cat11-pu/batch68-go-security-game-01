package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-cors-origin-policy"
)

func testCORSConfig() impl.CORSConfig {
	return impl.CORSConfig{
		MaxServices:          4,
		MaxOriginsPerService: 4,
		MaxCachedPreflights:  4,
		MaxPatternLength:     64,
	}
}

func registerTestService(t *testing.T, p *impl.OriginPolicy, service string) impl.ServiceView {
	t.Helper()
	view, err := p.RegisterService(service)
	if err != nil {
		t.Fatalf("RegisterService(%q) failed: %v", service, err)
	}
	return view
}

func addTestOrigin(t *testing.T, p *impl.OriginPolicy, service, pattern string, credentials bool) impl.OriginRule {
	t.Helper()
	rule, err := p.AddOrigin(service, pattern, credentials)
	if err != nil {
		t.Fatalf("AddOrigin(%q, %q) failed: %v", service, pattern, err)
	}
	return rule
}

func publishTestRevision(t *testing.T, p *impl.OriginPolicy, service string) impl.ServiceView {
	t.Helper()
	view, err := p.PublishRevision(service)
	if err != nil {
		t.Fatalf("PublishRevision(%q) failed: %v", service, err)
	}
	return view
}

func TestConfigureAppliesCORSBounds(t *testing.T) {
	p := impl.NewOriginPolicy(testCORSConfig())
	next := impl.CORSConfig{
		MaxServices:          8,
		MaxOriginsPerService: 8,
		MaxCachedPreflights:  16,
		MaxPatternLength:     128,
	}
	if err := p.Configure(next); err != nil {
		t.Fatalf("Configure failed: %v", err)
	}
	if got := p.Config(); got != next {
		t.Fatalf("Config() = %+v, want %+v", got, next)
	}
	for i := 0; i < 6; i++ {
		registerTestService(t, p, fmt.Sprintf("svc-%d", i))
	}
	if stats := p.Stats(); stats.Services != 6 || stats.ActiveServices != 6 {
		t.Fatalf("stats = %+v, want six active services", stats)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	p := impl.NewOriginPolicy(testCORSConfig())
	cases := []impl.CORSConfig{
		{MaxServices: 0, MaxOriginsPerService: 4, MaxCachedPreflights: 4, MaxPatternLength: 64},
		{MaxServices: 4, MaxOriginsPerService: 0, MaxCachedPreflights: 4, MaxPatternLength: 64},
		{MaxServices: 4, MaxOriginsPerService: 4, MaxCachedPreflights: 0, MaxPatternLength: 64},
		{MaxServices: 4, MaxOriginsPerService: 4, MaxCachedPreflights: 4, MaxPatternLength: 0},
	}
	for i, cfg := range cases {
		if err := p.Configure(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: Configure(%+v) error = %v, want ErrInvalidArgument", i, cfg, err)
		}
	}
	if got := p.Config(); got != testCORSConfig() {
		t.Fatalf("Config() = %+v, want the original bounds", got)
	}
}

func TestRegisterServiceRejectsEmptyName(t *testing.T) {
	p := impl.NewOriginPolicy(testCORSConfig())
	if _, err := p.RegisterService(""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty service error = %v, want ErrInvalidArgument", err)
	}
	registerTestService(t, p, "api")
	if _, err := p.RegisterService("api"); !errors.Is(err, impl.ErrServiceExists) {
		t.Fatalf("duplicate service error = %v, want ErrServiceExists", err)
	}
	if _, err := p.Preflight("missing", "https://app.example", "GET"); !errors.Is(err, impl.ErrServiceUnknown) {
		t.Fatalf("unknown service error = %v, want ErrServiceUnknown", err)
	}
	if stats := p.Stats(); stats.Services != 1 || stats.Preflights != 0 {
		t.Fatalf("stats = %+v, want one service and no preflights", stats)
	}
}

func TestRegisterServiceRecordsState(t *testing.T) {
	p := impl.NewOriginPolicy(testCORSConfig())
	view := registerTestService(t, p, "api")
	if view.Service != "api" || view.Origins != 0 || view.Revision != 0 || view.Pending != 0 || view.Status != impl.ServiceActive {
		t.Fatalf("service view = %+v, want an empty active service", view)
	}
	if stored, ok := p.Service("api"); !ok || stored.Status != impl.ServiceActive {
		t.Fatalf("Service = %+v/%v, want the active service", stored, ok)
	}
	if services := p.Services(); len(services) != 1 || services[0].Service != "api" {
		t.Fatalf("Services = %+v, want the registered service", services)
	}
	if count := p.ServiceCount(); count != 1 {
		t.Fatalf("ServiceCount = %d, want 1", count)
	}
}

func TestAddOriginRecordsDraftRule(t *testing.T) {
	p := impl.NewOriginPolicy(testCORSConfig())
	registerTestService(t, p, "api")
	rule := addTestOrigin(t, p, "api", "https://app.example", false)
	if rule.Pattern != "https://app.example" || rule.Credentials || rule.State != impl.RuleDraft {
		t.Fatalf("rule = %+v, want a draft pattern without credentials", rule)
	}
	if origins := p.Origins("api"); len(origins) != 0 {
		t.Fatalf("Origins = %+v, want no active patterns before publish", origins)
	}
	if pending := p.PendingEdits("api"); pending != 1 {
		t.Fatalf("PendingEdits = %d, want 1", pending)
	}
	if view, ok := p.Service("api"); !ok || view.Pending != 1 || view.Origins != 0 {
		t.Fatalf("Service = %+v/%v, want one pending pattern", view, ok)
	}
}

func TestPublishRevisionActivatesRules(t *testing.T) {
	p := impl.NewOriginPolicy(testCORSConfig())
	registerTestService(t, p, "api")
	addTestOrigin(t, p, "api", "https://app.example", false)
	addTestOrigin(t, p, "api", "https://admin.example", true)
	view := publishTestRevision(t, p, "api")
	if view.Revision != 1 || view.Origins != 2 || view.Pending != 0 {
		t.Fatalf("service view = %+v, want revision 1 with two active patterns", view)
	}
	if origins := p.Origins("api"); len(origins) != 2 {
		t.Fatalf("Origins = %+v, want two active patterns", origins)
	}
	if count := p.OriginCount("api"); count != 2 {
		t.Fatalf("OriginCount = %d, want 2", count)
	}
	if revision := p.RevisionOf("api"); revision != 1 {
		t.Fatalf("RevisionOf = %d, want 1", revision)
	}
}

func TestPreflightAllowsWildcardSubdomain(t *testing.T) {
	p := impl.NewOriginPolicy(testCORSConfig())
	registerTestService(t, p, "api")
	addTestOrigin(t, p, "api", "https://*.example.com", false)
	publishTestRevision(t, p, "api")
	result, err := p.Preflight("api", "https://app.example.com", "GET")
	if err != nil {
		t.Fatalf("Preflight failed: %v", err)
	}
	if !result.Allowed || result.Origin != "https://app.example.com" || result.Method != "GET" || result.Revision != 1 {
		t.Fatalf("result = %+v, want an allowed preflight at revision 1", result)
	}
	if cached, ok := p.CachedResult("api", "https://app.example.com", "GET"); !ok || !cached.Allowed {
		t.Fatalf("CachedResult = %+v/%v, want the cached allowed result", cached, ok)
	}
	if _, err := p.Preflight("api", "https://app.example.com", "GET"); err != nil {
		t.Fatalf("second Preflight failed: %v", err)
	}
	if stats := p.Stats(); stats.Preflights != 2 || stats.CacheHits != 1 {
		t.Fatalf("stats = %+v, want two preflights and one cache hit", stats)
	}
}

func TestPreflightRejectsNullOrigin(t *testing.T) {
	p := impl.NewOriginPolicy(testCORSConfig())
	registerTestService(t, p, "api")
	addTestOrigin(t, p, "api", "https://app.example", false)
	publishTestRevision(t, p, "api")
	if _, err := p.Preflight("api", "null", "GET"); !errors.Is(err, impl.ErrNullOrigin) {
		t.Fatalf("null origin error = %v, want ErrNullOrigin", err)
	}
	if stats := p.Stats(); stats.NullOriginRejects != 1 || stats.Allowed != 0 {
		t.Fatalf("stats = %+v, want one null origin rejection", stats)
	}
}

func TestPreflightRejectsSuffixConfusion(t *testing.T) {
	p := impl.NewOriginPolicy(testCORSConfig())
	registerTestService(t, p, "api")
	addTestOrigin(t, p, "api", "https://*.example.com", false)
	publishTestRevision(t, p, "api")
	if _, err := p.Preflight("api", "https://evil-example.com", "GET"); !errors.Is(err, impl.ErrOriginDenied) {
		t.Fatalf("suffix confusion error = %v, want ErrOriginDenied", err)
	}
	if stats := p.Stats(); stats.SuffixRejects != 1 || stats.Allowed != 0 {
		t.Fatalf("stats = %+v, want one suffix rejection", stats)
	}
	if _, ok := p.CachedResult("api", "https://evil-example.com", "GET"); ok {
		t.Fatalf("CachedResult returned an entry for the denied origin")
	}
}

func TestAddOriginRejectsWildcardWithCredentials(t *testing.T) {
	p := impl.NewOriginPolicy(testCORSConfig())
	registerTestService(t, p, "api")
	if _, err := p.AddOrigin("api", "https://*.example.com", true); !errors.Is(err, impl.ErrWildcardCredentials) {
		t.Fatalf("wildcard credentials error = %v, want ErrWildcardCredentials", err)
	}
	if _, err := p.AddOrigin("api", "", false); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty pattern error = %v, want ErrInvalidArgument", err)
	}
	if stats := p.Stats(); stats.WildcardRejects != 1 || stats.Origins != 0 {
		t.Fatalf("stats = %+v, want one wildcard rejection and no patterns", stats)
	}
}

func TestServiceCapEnforced(t *testing.T) {
	cfg := testCORSConfig()
	cfg.MaxServices = 2
	p := impl.NewOriginPolicy(cfg)
	registerTestService(t, p, "one")
	registerTestService(t, p, "two")
	if _, err := p.RegisterService("three"); !errors.Is(err, impl.ErrServiceCap) {
		t.Fatalf("over service cap error = %v, want ErrServiceCap", err)
	}
	if err := p.RemoveService("one"); err != nil {
		t.Fatalf("RemoveService failed: %v", err)
	}
	if _, err := p.RegisterService("three"); err != nil {
		t.Fatalf("RegisterService after release failed: %v", err)
	}
	if count := p.ServiceCount(); count != 2 {
		t.Fatalf("ServiceCount = %d, want 2", count)
	}
}

func TestOriginCapEnforced(t *testing.T) {
	cfg := testCORSConfig()
	cfg.MaxOriginsPerService = 2
	p := impl.NewOriginPolicy(cfg)
	registerTestService(t, p, "api")
	addTestOrigin(t, p, "api", "https://one.example", false)
	addTestOrigin(t, p, "api", "https://two.example", false)
	if _, err := p.AddOrigin("api", "https://three.example", false); !errors.Is(err, impl.ErrOriginCap) {
		t.Fatalf("over origin cap error = %v, want ErrOriginCap", err)
	}
	if err := p.RemoveOrigin("api", "https://one.example"); err != nil {
		t.Fatalf("RemoveOrigin failed: %v", err)
	}
	if _, err := p.AddOrigin("api", "https://three.example", false); err != nil {
		t.Fatalf("AddOrigin after release failed: %v", err)
	}
	if pending := p.PendingEdits("api"); pending != 2 {
		t.Fatalf("PendingEdits = %d, want 2", pending)
	}
}

func TestSnapshotRestoresRulesAndRevision(t *testing.T) {
	p := impl.NewOriginPolicy(testCORSConfig())
	registerTestService(t, p, "api")
	addTestOrigin(t, p, "api", "https://app.example", false)
	publishTestRevision(t, p, "api")
	if _, err := p.Preflight("api", "https://app.example", "POST"); err != nil {
		t.Fatalf("Preflight failed: %v", err)
	}
	addTestOrigin(t, p, "api", "https://api.example", false)
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewOriginPolicy(testCORSConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if view, ok := restored.Service("api"); !ok || view.Revision != 1 || view.Origins != 1 || view.Pending != 1 {
		t.Fatalf("restored service = %+v/%v, want revision 1 with one active and one pending pattern", view, ok)
	}
	if origin, ok := restored.CachedResult("api", "https://app.example", "POST"); ok && !origin.Allowed {
		t.Fatalf("cached result = %+v, want either no entry or an allowed entry", origin)
	}
	if _, err := restored.Preflight("api", "https://api.example", "GET"); !errors.Is(err, impl.ErrOriginDenied) {
		t.Fatalf("draft pattern preflight error = %v, want ErrOriginDenied", err)
	}
	view := publishTestRevision(t, restored, "api")
	if view.Revision != 2 || view.Origins != 2 || view.Pending != 0 {
		t.Fatalf("service after publish = %+v, want revision 2 with two active patterns", view)
	}
	if _, err := restored.Preflight("api", "https://api.example", "GET"); err != nil {
		t.Fatalf("Preflight after publish failed: %v", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	p := impl.NewOriginPolicy(testCORSConfig())
	registerTestService(t, p, "api")
	addTestOrigin(t, p, "api", "https://app.example", false)
	publishTestRevision(t, p, "api")
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := p.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := p.Restore(data[:len(data)/2]); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("truncated snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := p.Restore([]byte("{not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage snapshot error = %v, want ErrBadSnapshot", err)
	}
	if view, ok := p.Service("api"); !ok || view.Revision != 1 || view.Origins != 1 {
		t.Fatalf("service after rejected restores = %+v/%v, want the untouched service", view, ok)
	}
	if _, err := p.Preflight("api", "https://app.example", "GET"); err != nil {
		t.Fatalf("Preflight after rejected restores failed: %v", err)
	}
}

func TestConcurrentDistinctPreflightsAllowed(t *testing.T) {
	cfg := testCORSConfig()
	cfg.MaxOriginsPerService = 16
	p := impl.NewOriginPolicy(cfg)
	registerTestService(t, p, "api")
	for i := 0; i < 8; i++ {
		addTestOrigin(t, p, "api", fmt.Sprintf("https://app-%02d.example", i), false)
	}
	publishTestRevision(t, p, "api")
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = p.Preflight("api", fmt.Sprintf("https://app-%02d.example", i), "GET")
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("preflight %d failed: %v", i, err)
		}
	}
	if stats := p.Stats(); stats.Allowed != workers || stats.Preflights != workers {
		t.Fatalf("stats = %+v, want %d allowed preflights", stats, workers)
	}
}
