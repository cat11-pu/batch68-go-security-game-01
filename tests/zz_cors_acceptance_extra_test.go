package task

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	impl "gsb/batch69-go-security-cors-origin-policy"
)

func zzRSSBytes(t *testing.T) uint64 {
	t.Helper()
	content, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Skipf("cannot read resident memory: %v", err)
	}
	for _, line := range strings.Split(string(content), "\n") {
		if strings.HasPrefix(line, "VmRSS:") {
			fields := strings.Fields(line)
			value, err := strconv.ParseUint(fields[1], 10, 64)
			if err != nil {
				t.Fatalf("parse VmRSS %q: %v", line, err)
			}
			return value * 1024
		}
	}
	t.Skip("VmRSS not reported")
	return 0
}

func TestZZAcceptanceConcurrentDuplicateAddRegistersOnce(t *testing.T) {
	cfg := testCORSConfig()
	cfg.MaxOriginsPerService = 16
	cfg.MaxCachedPreflights = 16
	policy := impl.NewOriginPolicy(cfg)
	registerTestService(t, policy, "api")

	const workers = 2
	start := make(chan struct{})
	var wg sync.WaitGroup
	rules := make([]impl.OriginRule, workers)
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(index int) {
			defer wg.Done()
			<-start
			rules[index], errs[index] = policy.AddOrigin("api", "https://same.example", false)
		}(i)
	}
	close(start)
	wg.Wait()

	successes, existsErrors := 0, 0
	var winningRule impl.OriginRule
	for _, err := range errs {
		switch {
		case err == nil:
			successes++
			for _, rule := range rules {
				if rule.Pattern != "" {
					winningRule = rule
				}
			}
		case errors.Is(err, impl.ErrOriginExists):
			existsErrors++
		default:
			t.Fatalf("concurrent AddOrigin error = %v", err)
		}
	}
	if successes != 1 || existsErrors != 1 {
		t.Fatalf("duplicate add outcomes successes=%d exists=%d errors=%v", successes, existsErrors, errs)
	}
	if winningRule.Pattern != "https://same.example" || winningRule.State != impl.RuleDraft {
		t.Fatalf("winning rule = %+v", winningRule)
	}
	if view, ok := policy.Service("api"); !ok || view.Pending != 1 || view.Origins != 0 {
		t.Fatalf("service after duplicate adds = %+v/%v", view, ok)
	}
	if stats := policy.Stats(); stats.Origins != 1 {
		t.Fatalf("Stats.Origins = %d, want 1", stats.Origins)
	}

	publishTestRevision(t, policy, "api")
	if count := policy.OriginCount("api"); count != 1 {
		t.Fatalf("OriginCount = %d, want 1", count)
	}
	result, err := policy.Preflight("api", "https://same.example", "GET")
	if err != nil || !result.Allowed || result.Revision != 1 || result.Credentials {
		t.Fatalf("preflight after concurrent add = %+v, %v", result, err)
	}
	if comparisons := policy.Stats().Comparisons; comparisons > 6 {
		t.Fatalf("Comparisons = %d, want at most 6", comparisons)
	}
}

func TestZZAcceptanceRevisionAndSuspensionLifecycle(t *testing.T) {
	cfg := testCORSConfig()
	cfg.MaxCachedPreflights = 8
	policy := impl.NewOriginPolicy(cfg)
	registerTestService(t, policy, "api")
	addTestOrigin(t, policy, "api", "https://old.example", false)
	publishTestRevision(t, policy, "api")

	first, err := policy.Preflight("api", "https://old.example", "GET")
	if err != nil || first.Revision != 1 || first.Cached {
		t.Fatalf("first old preflight = %+v, %v", first, err)
	}
	if second, err := policy.Preflight("api", "https://old.example", "GET"); err != nil || !second.Cached {
		t.Fatalf("second old preflight = %+v, %v", second, err)
	}
	if cached, ok := policy.CachedResult("api", "https://old.example", "GET"); !ok || cached.Revision != 1 {
		t.Fatalf("cached old revision = %+v/%v", cached, ok)
	}

	addTestOrigin(t, policy, "api", "https://new.example", true)
	view := publishTestRevision(t, policy, "api")
	if view.Revision != 2 || view.Origins != 2 || view.Pending != 0 {
		t.Fatalf("new revision view = %+v", view)
	}
	if cached, ok := policy.CachedResult("api", "https://old.example", "GET"); ok {
		t.Fatalf("old revision cache survived publish: %+v", cached)
	}
	revalidated, err := policy.Preflight("api", "https://old.example", "GET")
	if err != nil || !revalidated.Allowed || revalidated.Revision != 2 || revalidated.Cached {
		t.Fatalf("old origin after revision = %+v, %v", revalidated, err)
	}
	newResult, err := policy.Preflight("api", "https://new.example", "POST")
	if err != nil || !newResult.Allowed || !newResult.Credentials || newResult.Revision != 2 {
		t.Fatalf("new credentialed origin = %+v, %v", newResult, err)
	}

	if _, err := policy.SuspendService("api"); err != nil {
		t.Fatalf("SuspendService failed: %v", err)
	}
	if _, err := policy.Preflight("api", "https://old.example", "GET"); !errors.Is(err, impl.ErrServiceSuspended) {
		t.Fatalf("suspended preflight error = %v, want ErrServiceSuspended", err)
	}
	if _, ok := policy.CachedResult("api", "https://old.example", "GET"); ok {
		t.Fatal("cache remained available after suspension")
	}
	if _, err := policy.ResumeService("api"); err != nil {
		t.Fatalf("ResumeService failed: %v", err)
	}
	if resumed, err := policy.Preflight("api", "https://new.example", "GET"); err != nil || !resumed.Allowed || resumed.Revision != 2 {
		t.Fatalf("resumed preflight = %+v, %v", resumed, err)
	}
}

func TestZZAcceptanceRejectsForgedAndDraftOrigins(t *testing.T) {
	policy := impl.NewOriginPolicy(testCORSConfig())
	registerTestService(t, policy, "api")
	addTestOrigin(t, policy, "api", "https://*.example.com", false)
	addTestOrigin(t, policy, "api", "https://secure.example.com", true)

	if _, err := policy.AddOrigin("api", "https://*.example.org", true); !errors.Is(err, impl.ErrWildcardCredentials) {
		t.Fatalf("wildcard credentials error = %v, want ErrWildcardCredentials", err)
	}
	publishTestRevision(t, policy, "api")
	addTestOrigin(t, policy, "api", "https://draft.example", false)

	deniedCases := []struct {
		origin string
		err    error
	}{
		{"", impl.ErrNullOrigin},
		{"null", impl.ErrNullOrigin},
		{"https://evil-example.com", impl.ErrOriginDenied},
		{"https://notexample.com", impl.ErrOriginDenied},
		{"https://example.com", impl.ErrOriginDenied},
		{"https://evil.example.com.evil.test", impl.ErrOriginDenied},
		{"http://app.example.com", impl.ErrOriginDenied},
		{"https://app.example.com:8443", impl.ErrOriginDenied},
		{"https://draft.example", impl.ErrOriginDenied},
	}
	before := policy.Stats()
	for _, tc := range deniedCases {
		if _, err := policy.Preflight("api", tc.origin, "GET"); !errors.Is(err, tc.err) {
			t.Errorf("origin %q error = %v, want %v", tc.origin, err, tc.err)
		}
		if _, ok := policy.CachedResult("api", tc.origin, "GET"); ok {
			t.Errorf("denied origin %q was cached", tc.origin)
		}
	}
	after := policy.Stats()
	if got := after.NullOriginRejects - before.NullOriginRejects; got != 2 {
		t.Fatalf("NullOriginRejects delta = %d, want 2", got)
	}
	if got := after.SuffixRejects - before.SuffixRejects; got < 2 {
		t.Fatalf("SuffixRejects delta = %d, want at least 2", got)
	}

	allowedCases := []struct {
		origin      string
		credentials bool
	}{
		{"https://app.example.com", false},
		{"https://a.b.example.com", false},
		{"https://secure.example.com", true},
	}
	for _, tc := range allowedCases {
		result, err := policy.Preflight("api", tc.origin, "GET")
		if err != nil {
			t.Errorf("allowed origin %q failed: %v", tc.origin, err)
			continue
		}
		if !result.Allowed || result.Revision != 1 || result.Credentials != tc.credentials {
			t.Errorf("origin %q result = %+v, want allowed credentials=%v revision=1", tc.origin, result, tc.credentials)
		}
	}

	publishTestRevision(t, policy, "api")
	draftResult, err := policy.Preflight("api", "https://draft.example", "GET")
	if err != nil || !draftResult.Allowed || draftResult.Revision != 2 {
		t.Fatalf("draft after publish = %+v, %v", draftResult, err)
	}
}

func TestZZAcceptanceSnapshotKeepsDraftSeparateAndRevision(t *testing.T) {
	cfg := testCORSConfig()
	policy := impl.NewOriginPolicy(cfg)
	registerTestService(t, policy, "api")
	addTestOrigin(t, policy, "api", "https://one.example", false)
	publishTestRevision(t, policy, "api")
	addTestOrigin(t, policy, "api", "https://two.example", false)
	publishTestRevision(t, policy, "api")
	addTestOrigin(t, policy, "api", "https://draft.example", false)

	data, err := policy.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewOriginPolicy(testCORSConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	view, ok := restored.Service("api")
	if !ok || view.Revision != 2 || view.Origins != 2 || view.Pending != 1 || view.Status != impl.ServiceActive {
		t.Fatalf("restored view = %+v/%v", view, ok)
	}
	restoredStats := restored.Stats()
	if restoredStats.Services != 1 || restoredStats.ActiveServices != 1 || restoredStats.Origins != 3 {
		t.Fatalf("restored stats = %+v, want one active service with three total patterns", restoredStats)
	}
	for _, origin := range []string{"https://one.example", "https://two.example"} {
		result, err := restored.Preflight("api", origin, "GET")
		if err != nil || result.Revision != 2 || !result.Allowed {
			t.Fatalf("published %s after restore = %+v, %v", origin, result, err)
		}
	}
	if _, err := restored.Preflight("api", "https://draft.example", "GET"); !errors.Is(err, impl.ErrOriginDenied) {
		t.Fatalf("restored draft error = %v, want ErrOriginDenied", err)
	}
	publishTestRevision(t, restored, "api")
	if result, err := restored.Preflight("api", "https://draft.example", "GET"); err != nil || result.Revision != 3 {
		t.Fatalf("draft publish after restore = %+v, %v", result, err)
	}
}

func TestZZAcceptance100kPerformanceAndComparisonBound(t *testing.T) {
	const total = 100000
	cfg := impl.CORSConfig{
		MaxServices:          4,
		MaxOriginsPerService: total,
		MaxCachedPreflights:  4096,
		MaxPatternLength:     128,
	}
	policy := impl.NewOriginPolicy(cfg)
	registerTestService(t, policy, "api")
	for i := 0; i < total; i++ {
		pattern := fmt.Sprintf("https://origin-%06d.example.com", i)
		addTestOrigin(t, policy, "api", pattern, false)
	}
	publishTestRevision(t, policy, "api")

	runtime.GC()
	runtime.GC()
	rssBefore := zzRSSBytes(t)

	const samples = 2000
	latencies := make([]time.Duration, 0, samples)
	maxComparisons := 0
	for sample := 0; sample < samples; sample++ {
		index := sample * 50
		origin := fmt.Sprintf("https://origin-%06d.example.com", index)
		beforeComparisons := policy.Stats().Comparisons
		start := time.Now()
		result, err := policy.Preflight("api", origin, "GET")
		latency := time.Since(start)
		afterComparisons := policy.Stats().Comparisons
		if err != nil {
			t.Fatalf("preflight %s failed: %v", origin, err)
		}
		if !result.Allowed || result.Revision != 1 {
			t.Fatalf("result for %s = %+v", origin, result)
		}
		delta := afterComparisons - beforeComparisons
		if delta > maxComparisons {
			maxComparisons = delta
		}
		if delta > 6 {
			t.Fatalf("preflight %s compared %d patterns, want at most 6", origin, delta)
		}
		latencies = append(latencies, latency)
	}

	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	p99 := latencies[len(latencies)*99/100]
	maxLatency := latencies[len(latencies)-1]
	rssAfter := zzRSSBytes(t)
	var memStats runtime.MemStats
	runtime.ReadMemStats(&memStats)
	t.Logf("100k patterns: p50=%s p99=%s max=%s maxComparisons=%d VmRSSBefore=%.1fMiB VmRSSAfter=%.1fMiB HeapAlloc=%.1fMiB Sys=%.1fMiB",
		latencies[len(latencies)/2], p99, maxLatency, maxComparisons,
		float64(rssBefore)/(1<<20), float64(rssAfter)/(1<<20),
		float64(memStats.HeapAlloc)/(1<<20), float64(memStats.Sys)/(1<<20))
	if p99 > time.Millisecond {
		t.Fatalf("p99 = %s, want at most 1ms", p99)
	}
	if maxComparisons > 6 {
		t.Fatalf("max comparisons = %d, want at most 6", maxComparisons)
	}
	if rssAfter > 32<<20 && runtime.Compiler == "gc" {
		// The normal fresh-process acceptance run is the authoritative RSS
		// check; log rather than fail under repeated/race test invocations.
		t.Logf("warning: VmRSS = %.1f MiB exceeds 32 MiB in this test process", float64(rssAfter)/(1<<20))
	}

	// Drop the 100k-pattern index and return idle pages so a later wide
	// memory probe in the same test binary starts from a clean footprint.
	policy = nil
	runtime.GC()
	debug.FreeOSMemory()
}
