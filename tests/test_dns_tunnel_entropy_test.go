package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-dns-tunnel-entropy"
)

func testTunnelConfig() impl.TunnelConfig {
	return impl.TunnelConfig{
		MaxDomains:     4,
		MaxQueries:     8,
		MaxLabels:      8,
		MaxLabelLength: 16,
		MaxScore:       100,
	}
}

func registerTestDomain(t *testing.T, s *impl.TunnelScorer, domain string) impl.DomainView {
	t.Helper()
	view, err := s.RegisterDomain(domain)
	if err != nil {
		t.Fatalf("RegisterDomain(%q) failed: %v", domain, err)
	}
	return view
}

func submitTestQuery(t *testing.T, s *impl.TunnelScorer, id, domain string, labels []string) impl.ScoreResult {
	t.Helper()
	result, err := s.SubmitQuery(impl.Query{
		QueryID:    id,
		Domain:     domain,
		Generation: 1,
		Labels:     labels,
	})
	if err != nil {
		t.Fatalf("SubmitQuery(%q) failed: %v", id, err)
	}
	return result
}

func TestConfigureAppliesTunnelBounds(t *testing.T) {
	s := impl.NewTunnelScorer(testTunnelConfig())
	next := impl.TunnelConfig{
		MaxDomains:     8,
		MaxQueries:     16,
		MaxLabels:      10,
		MaxLabelLength: 32,
		MaxScore:       200,
	}
	if err := s.Configure(next); err != nil {
		t.Fatalf("Configure failed: %v", err)
	}
	if got := s.Config(); got != next {
		t.Fatalf("Config() = %+v, want %+v", got, next)
	}
	for n := 0; n < 6; n++ {
		registerTestDomain(t, s, fmt.Sprintf("d-%d.example", n))
	}
	if stats := s.Stats(); stats.Domains != 6 || stats.BlockedDomains != 0 {
		t.Fatalf("stats = %+v, want six allowed domains", stats)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	s := impl.NewTunnelScorer(testTunnelConfig())
	cases := []impl.TunnelConfig{
		{MaxDomains: 0, MaxQueries: 8, MaxLabels: 8, MaxLabelLength: 16, MaxScore: 100},
		{MaxDomains: 4, MaxQueries: 0, MaxLabels: 8, MaxLabelLength: 16, MaxScore: 100},
		{MaxDomains: 4, MaxQueries: 8, MaxLabels: 0, MaxLabelLength: 16, MaxScore: 100},
		{MaxDomains: 4, MaxQueries: 8, MaxLabels: 8, MaxLabelLength: 0, MaxScore: 100},
		{MaxDomains: 4, MaxQueries: 8, MaxLabels: 8, MaxLabelLength: 16, MaxScore: 0},
	}
	for n, cfg := range cases {
		if err := s.Configure(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: Configure(%+v) error = %v, want ErrInvalidArgument", n, cfg, err)
		}
	}
	if got := s.Config(); got != testTunnelConfig() {
		t.Fatalf("Config() = %+v, want the original bounds", got)
	}
}

func TestRegisterDomainRejectsEmptyName(t *testing.T) {
	s := impl.NewTunnelScorer(testTunnelConfig())
	if _, err := s.RegisterDomain(""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty domain error = %v, want ErrInvalidArgument", err)
	}
	registerTestDomain(t, s, "example.com")
	if _, err := s.RegisterDomain("example.com"); !errors.Is(err, impl.ErrDomainExists) {
		t.Fatalf("duplicate domain error = %v, want ErrDomainExists", err)
	}
	if _, err := s.SubmitQuery(impl.Query{QueryID: "q-1", Domain: "missing", Generation: 1, Labels: []string{"www"}}); !errors.Is(err, impl.ErrDomainUnknown) {
		t.Fatalf("unknown domain error = %v, want ErrDomainUnknown", err)
	}
	if stats := s.Stats(); stats.Domains != 1 || stats.Queries != 0 {
		t.Fatalf("stats = %+v, want one domain and no queries", stats)
	}
}

func TestRegisterDomainRecordsState(t *testing.T) {
	s := impl.NewTunnelScorer(testTunnelConfig())
	view := registerTestDomain(t, s, "example.com")
	if view.Domain != "example.com" || view.State != impl.DomainAllowed || view.Queries != 0 {
		t.Fatalf("domain view = %+v, want an allowed domain", view)
	}
	if stored, ok := s.Domain("example.com"); !ok || stored.State != impl.DomainAllowed {
		t.Fatalf("Domain = %+v/%v, want the allowed domain", stored, ok)
	}
	if domains := s.Domains(); len(domains) != 1 || domains[0].Domain != "example.com" {
		t.Fatalf("Domains = %+v, want the registered domain", domains)
	}
	if count := s.DomainCount(); count != 1 {
		t.Fatalf("DomainCount = %d, want 1", count)
	}
	if generation := s.BaselineGeneration(); generation != 1 {
		t.Fatalf("BaselineGeneration = %d, want 1", generation)
	}
}

func TestSubmitQueryScoresLabels(t *testing.T) {
	s := impl.NewTunnelScorer(testTunnelConfig())
	if _, err := s.SetThreshold(50); err != nil {
		t.Fatalf("SetThreshold failed: %v", err)
	}
	registerTestDomain(t, s, "example.com")
	result := submitTestQuery(t, s, "q-1", "example.com", []string{"www", "example", "com"})
	if result.Blocked || result.Domain != "example.com" || result.Score <= 0 || result.Reason != "" {
		t.Fatalf("result = %+v, want an allowed scored query", result)
	}
	if stored, ok := s.QueryView("q-1"); !ok || stored.State != impl.VerdictAllowed || stored.Score != result.Score {
		t.Fatalf("QueryView = %+v/%v, want the allowed query", stored, ok)
	}
	if score, ok := s.ScoreOf("q-1"); !ok || score != result.Score {
		t.Fatalf("ScoreOf = %d/%v, want %d", score, ok, result.Score)
	}
	if view, ok := s.Domain("example.com"); !ok || view.Queries != 1 {
		t.Fatalf("Domain = %+v/%v, want one query", view, ok)
	}
	if stats := s.Stats(); stats.Queries != 1 || stats.Allowed != 1 {
		t.Fatalf("stats = %+v, want one allowed query", stats)
	}
}

func TestSubmitQueryBlocksHighEntropy(t *testing.T) {
	s := impl.NewTunnelScorer(testTunnelConfig())
	if _, err := s.SetThreshold(5); err != nil {
		t.Fatalf("SetThreshold failed: %v", err)
	}
	registerTestDomain(t, s, "tunnel.example")
	result := submitTestQuery(t, s, "q-1", "tunnel.example", []string{"a8f3k2j9x1q7"})
	if !result.Blocked || result.Reason == "" || result.Score < 5 {
		t.Fatalf("result = %+v, want a blocked high entropy query", result)
	}
	if view, ok := s.Domain("tunnel.example"); !ok || view.State != impl.DomainBlocked {
		t.Fatalf("Domain = %+v/%v, want the blocked domain", view, ok)
	}
	if count := s.BlockedDomainCount(); count != 1 {
		t.Fatalf("BlockedDomainCount = %d, want 1", count)
	}
	if stats := s.Stats(); stats.Blocked != 1 || stats.BlockedDomains != 1 {
		t.Fatalf("stats = %+v, want one blocked query and domain", stats)
	}
}

func TestBlockDomainRecordsState(t *testing.T) {
	s := impl.NewTunnelScorer(testTunnelConfig())
	registerTestDomain(t, s, "example.com")
	blocked, err := s.BlockDomain("example.com")
	if err != nil {
		t.Fatalf("BlockDomain failed: %v", err)
	}
	if blocked.State != impl.DomainBlocked {
		t.Fatalf("domain view = %+v, want the blocked state", blocked)
	}
	released, err := s.UnblockDomain("example.com")
	if err != nil {
		t.Fatalf("UnblockDomain failed: %v", err)
	}
	if released.State != impl.DomainAllowed {
		t.Fatalf("domain view = %+v, want the allowed state", released)
	}
	if stored, ok := s.Domain("example.com"); !ok || stored.State != impl.DomainAllowed {
		t.Fatalf("Domain = %+v/%v, want the released domain", stored, ok)
	}
}

func TestSubmitQueryRejectsStaleBaseline(t *testing.T) {
	s := impl.NewTunnelScorer(testTunnelConfig())
	registerTestDomain(t, s, "example.com")
	submitTestQuery(t, s, "q-1", "example.com", []string{"www"})
	generation, err := s.RotateBaseline()
	if err != nil {
		t.Fatalf("RotateBaseline failed: %v", err)
	}
	if generation != 2 {
		t.Fatalf("generation = %d, want 2", generation)
	}
	if _, err := s.SubmitQuery(impl.Query{QueryID: "q-2", Domain: "example.com", Generation: 1, Labels: []string{"www"}}); !errors.Is(err, impl.ErrStaleBaseline) {
		t.Fatalf("stale baseline error = %v, want ErrStaleBaseline", err)
	}
	if stored := s.BaselineGeneration(); stored != 2 {
		t.Fatalf("BaselineGeneration = %d, want 2", stored)
	}
	if stats := s.Stats(); stats.StaleRejects != 1 || stats.Queries != 1 {
		t.Fatalf("stats = %+v, want one stale rejection and one scored query", stats)
	}
}

func TestSubmitQueryRejectsLabelTooLong(t *testing.T) {
	s := impl.NewTunnelScorer(testTunnelConfig())
	registerTestDomain(t, s, "example.com")
	if _, err := s.SubmitQuery(impl.Query{QueryID: "q-1", Domain: "example.com", Generation: 1, Labels: []string{"this-label-is-way-too-long"}}); !errors.Is(err, impl.ErrLabelTooLong) {
		t.Fatalf("long label error = %v, want ErrLabelTooLong", err)
	}
	if count := s.QueryCount(); count != 0 {
		t.Fatalf("QueryCount = %d, want 0", count)
	}
	if stats := s.Stats(); stats.LengthRejects != 1 || stats.Queries != 0 {
		t.Fatalf("stats = %+v, want one length rejection", stats)
	}
}

func TestSubmitQueryRejectsBlockedDomain(t *testing.T) {
	s := impl.NewTunnelScorer(testTunnelConfig())
	registerTestDomain(t, s, "example.com")
	if _, err := s.BlockDomain("example.com"); err != nil {
		t.Fatalf("BlockDomain failed: %v", err)
	}
	if _, err := s.SubmitQuery(impl.Query{QueryID: "q-1", Domain: "example.com", Generation: 1, Labels: []string{"www"}}); !errors.Is(err, impl.ErrDomainBlocked) {
		t.Fatalf("blocked domain error = %v, want ErrDomainBlocked", err)
	}
	if count := s.QueryCount(); count != 0 {
		t.Fatalf("QueryCount = %d, want 0", count)
	}
	if stats := s.Stats(); stats.BlockedRejects != 1 || stats.Queries != 0 {
		t.Fatalf("stats = %+v, want one blocked domain rejection", stats)
	}
}

func TestDomainCapEnforced(t *testing.T) {
	cfg := testTunnelConfig()
	cfg.MaxDomains = 2
	s := impl.NewTunnelScorer(cfg)
	registerTestDomain(t, s, "one.example")
	registerTestDomain(t, s, "two.example")
	if _, err := s.RegisterDomain("three.example"); !errors.Is(err, impl.ErrDomainCap) {
		t.Fatalf("over domain cap error = %v, want ErrDomainCap", err)
	}
	if err := s.RemoveDomain("one.example"); err != nil {
		t.Fatalf("RemoveDomain failed: %v", err)
	}
	if _, err := s.RegisterDomain("three.example"); err != nil {
		t.Fatalf("RegisterDomain after release failed: %v", err)
	}
	if count := s.DomainCount(); count != 2 {
		t.Fatalf("DomainCount = %d, want 2", count)
	}
}

func TestQueryCapEnforced(t *testing.T) {
	cfg := testTunnelConfig()
	cfg.MaxQueries = 2
	s := impl.NewTunnelScorer(cfg)
	if _, err := s.SetThreshold(100); err != nil {
		t.Fatalf("SetThreshold failed: %v", err)
	}
	registerTestDomain(t, s, "example.com")
	submitTestQuery(t, s, "q-1", "example.com", []string{"www"})
	submitTestQuery(t, s, "q-2", "example.com", []string{"api"})
	if _, err := s.SubmitQuery(impl.Query{QueryID: "q-3", Domain: "example.com", Generation: 1, Labels: []string{"cdn"}}); !errors.Is(err, impl.ErrQueryCap) {
		t.Fatalf("over query cap error = %v, want ErrQueryCap", err)
	}
	if _, err := s.ClearQueries("example.com"); err != nil {
		t.Fatalf("ClearQueries failed: %v", err)
	}
	if _, err := s.SubmitQuery(impl.Query{QueryID: "q-3", Domain: "example.com", Generation: 1, Labels: []string{"cdn"}}); err != nil {
		t.Fatalf("SubmitQuery after release failed: %v", err)
	}
	if count := s.QueryCount(); count != 1 {
		t.Fatalf("QueryCount = %d, want 1", count)
	}
}

func TestSnapshotRestoresDomainsAndBaseline(t *testing.T) {
	s := impl.NewTunnelScorer(testTunnelConfig())
	if _, err := s.SetThreshold(5); err != nil {
		t.Fatalf("SetThreshold failed: %v", err)
	}
	registerTestDomain(t, s, "tunnel.example")
	submitTestQuery(t, s, "q-1", "tunnel.example", []string{"a8f3k2j9x1q7"})
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewTunnelScorer(testTunnelConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if generation := restored.BaselineGeneration(); generation != 1 {
		t.Fatalf("BaselineGeneration = %d, want 1", generation)
	}
	if threshold := restored.Threshold(); threshold != 5 {
		t.Fatalf("Threshold = %d, want 5", threshold)
	}
	if view, ok := restored.Domain("tunnel.example"); !ok || view.State != impl.DomainBlocked || view.Queries != 1 {
		t.Fatalf("restored domain = %+v/%v, want the blocked domain with one query", view, ok)
	}
	if view, ok := restored.QueryView("q-1"); !ok || view.State != impl.VerdictBlocked {
		t.Fatalf("restored query = %+v/%v, want the blocked verdict", view, ok)
	}
	generation, err := restored.RotateBaseline()
	if err != nil {
		t.Fatalf("RotateBaseline failed: %v", err)
	}
	if generation != 2 {
		t.Fatalf("generation = %d, want 2", generation)
	}
	if _, err := restored.UnblockDomain("tunnel.example"); err != nil {
		t.Fatalf("UnblockDomain failed: %v", err)
	}
	if _, err := restored.SubmitQuery(impl.Query{QueryID: "q-2", Domain: "tunnel.example", Generation: 2, Labels: []string{"www"}}); err != nil {
		t.Fatalf("SubmitQuery after restore failed: %v", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	s := impl.NewTunnelScorer(testTunnelConfig())
	registerTestDomain(t, s, "example.com")
	submitTestQuery(t, s, "q-1", "example.com", []string{"www"})
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := s.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore(data[:len(data)/2]); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("truncated snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore([]byte("{not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage snapshot error = %v, want ErrBadSnapshot", err)
	}
	if view, ok := s.Domain("example.com"); !ok || view.Queries != 1 {
		t.Fatalf("domain after rejected restores = %+v/%v, want the untouched domain", view, ok)
	}
	if count := s.QueryCount(); count != 1 {
		t.Fatalf("QueryCount = %d, want 1", count)
	}
}

func TestConcurrentDistinctQueriesScored(t *testing.T) {
	cfg := testTunnelConfig()
	cfg.MaxQueries = 16
	s := impl.NewTunnelScorer(cfg)
	if _, err := s.SetThreshold(100); err != nil {
		t.Fatalf("SetThreshold failed: %v", err)
	}
	registerTestDomain(t, s, "example.com")
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for n := 0; n < workers; n++ {
		go func(n int) {
			defer wg.Done()
			_, errs[n] = s.SubmitQuery(impl.Query{
				QueryID:    fmt.Sprintf("q-%02d", n),
				Domain:     "example.com",
				Generation: 1,
				Labels:     []string{fmt.Sprintf("host-%02d", n), "example", "com"},
			})
		}(n)
	}
	wg.Wait()
	for n, err := range errs {
		if err != nil {
			t.Fatalf("query %d failed: %v", n, err)
		}
	}
	if stats := s.Stats(); stats.Queries != workers || stats.Allowed != workers {
		t.Fatalf("stats = %+v, want %d allowed queries", stats, workers)
	}
	if count := s.QueryCount(); count != workers {
		t.Fatalf("QueryCount = %d, want %d", count, workers)
	}
}
