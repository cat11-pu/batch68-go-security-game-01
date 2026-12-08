package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-safety-vuln-01"
)

func sriConfig() impl.SriConfig {
	return impl.SriConfig{MaxDigests: 8, MaxBodyBytes: 1024, MaxRedirects: 3, CacheEntries: 4}
}

func newSelector() *impl.SriHashSelector {
	return impl.NewSriHashSelector(sriConfig())
}

func mustDigest(t *testing.T, s *impl.SriHashSelector, alg string, body []byte) string {
	t.Helper()
	value, err := s.DigestOf(alg, body)
	if err != nil {
		t.Fatalf("DigestOf(%s) failed: %v", alg, err)
	}
	return value
}

func sameOriginRequest(url string, digest impl.Digest, body []byte) impl.ResourceRequest {
	return impl.ResourceRequest{
		URL:             url,
		Digests:         []impl.Digest{digest},
		CredentialsMode: "same-origin",
		Fetch:           impl.FetchOutcome{FinalURL: url, Body: body},
	}
}

func TestConfigDefaults(t *testing.T) {
	s := impl.NewSriHashSelector(impl.SriConfig{})
	cfg := s.Config()
	if cfg.MaxDigests != 8 || cfg.MaxBodyBytes != 1048576 {
		t.Fatalf("digest/body limits = %d/%d, want 8/1048576", cfg.MaxDigests, cfg.MaxBodyBytes)
	}
	if cfg.MaxRedirects != 5 || cfg.CacheEntries != 16 {
		t.Fatalf("redirect/cache limits = %d/%d, want 5/16", cfg.MaxRedirects, cfg.CacheEntries)
	}
}

func TestDigestOfKnownVector(t *testing.T) {
	s := newSelector()
	value, err := s.DigestOf("sha256", []byte("abc"))
	if err != nil {
		t.Fatalf("sha256 digest failed: %v", err)
	}
	if value != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatalf("sha256(abc) = %s, want the known vector", value)
	}
	if _, err := s.DigestOf("md5", []byte("abc")); !errors.Is(err, impl.ErrBadDigest) {
		t.Fatalf("unsupported algorithm error = %v, want ErrBadDigest", err)
	}
}

func TestStrongestAlgRanking(t *testing.T) {
	s := newSelector()
	alg, err := s.StrongestAlg([]string{"sha256", "sha512", "sha384"})
	if err != nil {
		t.Fatalf("StrongestAlg failed: %v", err)
	}
	if alg != "sha512" {
		t.Fatalf("strongest = %s, want sha512", alg)
	}
	if _, err := s.StrongestAlg([]string{"sha256", "md5"}); !errors.Is(err, impl.ErrBadDigest) {
		t.Fatalf("unknown algorithm error = %v, want ErrBadDigest", err)
	}
	if _, err := s.StrongestAlg(nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty algorithm list error = %v, want ErrInvalidRequest", err)
	}
}

func TestAdjudicateValidation(t *testing.T) {
	s := newSelector()
	body := []byte("window.__app = 1;")
	digest := impl.Digest{Alg: "sha256", Value: mustDigest(t, s, "sha256", body)}
	if _, err := s.Adjudicate(impl.ResourceRequest{Digests: []impl.Digest{digest}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank url error = %v, want ErrInvalidRequest", err)
	}
	if _, err := s.Adjudicate(impl.ResourceRequest{URL: "https://app.example/a.js"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty digest list error = %v, want ErrInvalidRequest", err)
	}
	req := sameOriginRequest("https://app.example/a.js", digest, body)
	req.CredentialsMode = "sometimes"
	if _, err := s.Adjudicate(req); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("unknown credentials mode error = %v, want ErrInvalidRequest", err)
	}
}

func TestBadDigestValue(t *testing.T) {
	s := newSelector()
	body := []byte("body")
	req := sameOriginRequest("https://app.example/b.js", impl.Digest{Alg: "sha256", Value: "abcd"}, body)
	if _, err := s.Adjudicate(req); !errors.Is(err, impl.ErrBadDigest) {
		t.Fatalf("short digest error = %v, want ErrBadDigest", err)
	}
	req = sameOriginRequest("https://app.example/b.js", impl.Digest{Alg: "md5", Value: "d41d8cd98f00b204e9800998ecf8427e"}, body)
	if _, err := s.Adjudicate(req); !errors.Is(err, impl.ErrBadDigest) {
		t.Fatalf("unsupported digest algorithm error = %v, want ErrBadDigest", err)
	}
}

func TestSameOriginMatchAllows(t *testing.T) {
	s := newSelector()
	body := []byte("console.log('app');")
	digest := impl.Digest{Alg: "sha256", Value: mustDigest(t, s, "sha256", body)}
	verdict, err := s.Adjudicate(sameOriginRequest("https://app.example/app.js", digest, body))
	if err != nil {
		t.Fatalf("Adjudicate failed: %v", err)
	}
	if !verdict.Matched || verdict.Algorithm != "sha256" || verdict.FinalURL != "https://app.example/app.js" {
		t.Fatalf("verdict = %+v, want a sha256 match on the requested address", verdict)
	}
	if stats := s.Stats(); stats.Allowed != 1 || stats.Requests != 1 {
		t.Fatalf("stats = %+v, want one allowed request", stats)
	}
}

func TestMismatchFailsClosed(t *testing.T) {
	s := newSelector()
	body := []byte("real body")
	digest := impl.Digest{Alg: "sha256", Value: mustDigest(t, s, "sha256", []byte("other body"))}
	req := sameOriginRequest("https://app.example/c.js", digest, body)
	if _, err := s.Adjudicate(req); !errors.Is(err, impl.ErrDigestMismatch) {
		t.Fatalf("mismatched digest error = %v, want ErrDigestMismatch", err)
	}
	if s.CacheSize() != 0 {
		t.Fatalf("cache size = %d, want no entry for a rejected resource", s.CacheSize())
	}
	if stats := s.Stats(); stats.Rejected != 1 || stats.Allowed != 0 {
		t.Fatalf("stats = %+v, want one rejection", stats)
	}
}

func TestDigestBudget(t *testing.T) {
	cfg := sriConfig()
	cfg.MaxDigests = 2
	s := impl.NewSriHashSelector(cfg)
	body := []byte("body")
	value := mustDigest(t, s, "sha256", body)
	digests := []impl.Digest{
		{Alg: "sha256", Value: value},
		{Alg: "sha256", Value: value},
		{Alg: "sha256", Value: value},
	}
	req := impl.ResourceRequest{URL: "https://app.example/d.js", Digests: digests, CredentialsMode: "same-origin"}
	if _, err := s.Adjudicate(req); !errors.Is(err, impl.ErrDigestBudget) {
		t.Fatalf("digest budget error = %v, want ErrDigestBudget", err)
	}
	if stats := s.Stats(); stats.BudgetRejections != 1 {
		t.Fatalf("budget rejections = %d, want 1", stats.BudgetRejections)
	}
}

func TestBodyBudget(t *testing.T) {
	cfg := sriConfig()
	cfg.MaxBodyBytes = 4
	s := impl.NewSriHashSelector(cfg)
	body := []byte("hello")
	digest := impl.Digest{Alg: "sha256", Value: "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"}
	req := sameOriginRequest("https://app.example/e.js", digest, body)
	if _, err := s.Adjudicate(req); !errors.Is(err, impl.ErrBodyBudget) {
		t.Fatalf("body budget error = %v, want ErrBodyBudget", err)
	}
}

func TestRedirectBudget(t *testing.T) {
	cfg := sriConfig()
	cfg.MaxRedirects = 1
	s := impl.NewSriHashSelector(cfg)
	body := []byte("body")
	digest := impl.Digest{Alg: "sha256", Value: mustDigest(t, s, "sha256", body)}
	req := sameOriginRequest("https://app.example/f.js", digest, body)
	req.Fetch.Redirects = []string{"https://app.example/f.js", "https://cdn.example/f.js"}
	if _, err := s.Adjudicate(req); !errors.Is(err, impl.ErrRedirectBudget) {
		t.Fatalf("redirect budget error = %v, want ErrRedirectBudget", err)
	}
	if stats := s.Stats(); stats.BudgetRejections != 1 {
		t.Fatalf("budget rejections = %d, want 1", stats.BudgetRejections)
	}
}

func TestCrossOriginIncludeAllowed(t *testing.T) {
	s := newSelector()
	body := []byte("cdn payload")
	digest := impl.Digest{Alg: "sha384", Value: mustDigest(t, s, "sha384", body)}
	req := impl.ResourceRequest{
		URL:             "https://app.example/g.js",
		Digests:         []impl.Digest{digest},
		CredentialsMode: "include",
		Fetch: impl.FetchOutcome{
			FinalURL:  "https://cdn.example/g.js",
			Redirects: []string{"https://app.example/g.js"},
			Body:      body,
		},
	}
	verdict, err := s.Adjudicate(req)
	if err != nil {
		t.Fatalf("cross origin adjudication failed: %v", err)
	}
	if !verdict.Matched || verdict.FinalURL != "https://cdn.example/g.js" || verdict.Redirects != 1 {
		t.Fatalf("verdict = %+v, want a match on the final cdn address with one redirect", verdict)
	}
}

func TestCacheHitAndSize(t *testing.T) {
	s := newSelector()
	body := []byte("cached payload")
	digest := impl.Digest{Alg: "sha256", Value: mustDigest(t, s, "sha256", body)}
	req := sameOriginRequest("https://app.example/h.js", digest, body)
	if _, err := s.Adjudicate(req); err != nil {
		t.Fatalf("first Adjudicate failed: %v", err)
	}
	if s.CacheSize() != 1 {
		t.Fatalf("cache size = %d, want 1", s.CacheSize())
	}
	verdict, err := s.Adjudicate(req)
	if err != nil {
		t.Fatalf("second Adjudicate failed: %v", err)
	}
	if !verdict.Cached || !verdict.Matched {
		t.Fatalf("verdict = %+v, want a cached match", verdict)
	}
	if stats := s.Stats(); stats.CacheHits != 1 || stats.CacheStores != 1 {
		t.Fatalf("stats = %+v, want one hit and one store", stats)
	}
}

func TestPurgeClearsCache(t *testing.T) {
	s := newSelector()
	body := []byte("purged payload")
	digest := impl.Digest{Alg: "sha256", Value: mustDigest(t, s, "sha256", body)}
	req := sameOriginRequest("https://app.example/i.js", digest, body)
	if _, err := s.Adjudicate(req); err != nil {
		t.Fatalf("Adjudicate failed: %v", err)
	}
	if dropped := s.Purge(); dropped != 1 {
		t.Fatalf("Purge dropped %d entries, want 1", dropped)
	}
	if s.CacheSize() != 0 {
		t.Fatalf("cache size after purge = %d, want 0", s.CacheSize())
	}
	if _, ok := s.Lookup("https://app.example/i.js"); ok {
		t.Fatal("lookup after purge returned a cached verdict")
	}
}

func TestSnapshotRestore(t *testing.T) {
	s := newSelector()
	body := []byte("snapshot payload")
	digest := impl.Digest{Alg: "sha512", Value: mustDigest(t, s, "sha512", body)}
	req := sameOriginRequest("https://app.example/j.js", digest, body)
	if _, err := s.Adjudicate(req); err != nil {
		t.Fatalf("Adjudicate failed: %v", err)
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	target := newSelector()
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	verdict, ok := target.Lookup("https://app.example/j.js")
	if !ok || !verdict.Matched || verdict.Algorithm != "sha512" || verdict.BodyDigest != digest.Value {
		t.Fatalf("restored verdict = %+v/%v, want the saved sha512 result", verdict, ok)
	}
	before := target.Stats()
	if err := target.Restore([]byte("broken integrity snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if target.Stats() != before {
		t.Fatalf("stats after failed restore = %+v, want %+v", target.Stats(), before)
	}
}

func TestStatsCounters(t *testing.T) {
	s := newSelector()
	goodBody := []byte("good")
	good := impl.Digest{Alg: "sha256", Value: mustDigest(t, s, "sha256", goodBody)}
	if _, err := s.Adjudicate(sameOriginRequest("https://app.example/k.js", good, goodBody)); err != nil {
		t.Fatalf("allowed adjudication failed: %v", err)
	}
	bad := impl.Digest{Alg: "sha256", Value: mustDigest(t, s, "sha256", []byte("bad"))}
	if _, err := s.Adjudicate(sameOriginRequest("https://app.example/l.js", bad, goodBody)); !errors.Is(err, impl.ErrDigestMismatch) {
		t.Fatalf("mismatched adjudication error = %v, want ErrDigestMismatch", err)
	}
	stats := s.Stats()
	if stats.Requests != 2 || stats.Allowed != 1 || stats.Rejected != 1 || stats.BudgetRejections != 0 {
		t.Fatalf("stats = %+v, want two requests with one allowed and one rejected", stats)
	}
}
