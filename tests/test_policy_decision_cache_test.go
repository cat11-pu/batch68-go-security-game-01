package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-policy-decision-cache"
)

func testCacheConfig() impl.CacheConfig {
	return impl.CacheConfig{MaxEntries: 32, MaxRules: 16}
}

func policyOne() impl.Policy {
	return impl.Policy{
		Version: 1,
		Rules: []impl.PolicyRule{
			{Subject: "alice", Resource: "doc", Action: "read", Allow: true},
			{Subject: "bob", Resource: "doc", Action: "write", Allow: false},
		},
	}
}

func policyTwo() impl.Policy {
	return impl.Policy{
		Version: 2,
		Rules: []impl.PolicyRule{
			{Subject: "alice", Resource: "doc", Action: "read", Allow: false},
			{Subject: "carol", Resource: "doc", Action: "read", Allow: true},
		},
	}
}

func access(subject, resource, action string) impl.AccessRequest {
	return impl.AccessRequest{Subject: subject, Resource: resource, Action: action}
}

func publishPolicy(t *testing.T, c *impl.PolicyDecisionCache, p impl.Policy) {
	t.Helper()
	if err := c.InstallPolicy(p); err != nil {
		t.Fatalf("InstallPolicy(version %d): %v", p.Version, err)
	}
}

func decide(t *testing.T, c *impl.PolicyDecisionCache, req impl.AccessRequest) impl.AccessDecision {
	t.Helper()
	decision, err := c.Decide(req)
	if err != nil {
		t.Fatalf("Decide(%+v): %v", req, err)
	}
	return decision
}

func TestInstallPolicyPublishesVersion(t *testing.T) {
	c := impl.NewPolicyDecisionCache(testCacheConfig())
	publishPolicy(t, c, policyOne())
	if got := c.PolicyVersion(); got != 1 {
		t.Fatalf("policy version = %d, want 1", got)
	}
	if got := c.Generation(); got != 2 {
		t.Fatalf("generation = %d, want 2 after the first publication", got)
	}
	if _, ok := c.Lookup(access("alice", "doc", "read")); ok {
		t.Fatal("Lookup returned a conclusion before any decision was made")
	}
	stats := c.Stats()
	if stats.PolicyVersion != 1 || stats.Generation != 2 || stats.Entries != 0 || stats.Switches != 0 {
		t.Fatalf("stats = %+v, want the first policy with an empty cache", stats)
	}
	if got := c.Config(); got != testCacheConfig() {
		t.Fatalf("config = %+v, want %+v", got, testCacheConfig())
	}
}

func TestCacheConfigBoundsValidation(t *testing.T) {
	c := impl.NewPolicyDecisionCache(testCacheConfig())
	bad := []impl.CacheConfig{
		{MaxEntries: 0, MaxRules: 16},
		{MaxEntries: 32, MaxRules: 0},
		{MaxEntries: -1, MaxRules: 16},
	}
	for _, cfg := range bad {
		if err := c.Configure(cfg); !errors.Is(err, impl.ErrBadConfig) {
			t.Fatalf("Configure(%+v) error = %v, want ErrBadConfig", cfg, err)
		}
	}
	good := impl.CacheConfig{MaxEntries: 16, MaxRules: 8}
	if err := c.Configure(good); err != nil {
		t.Fatalf("Configure(%+v): %v", good, err)
	}
	if got := c.Config(); got != good {
		t.Fatalf("config after Configure = %+v, want %+v", got, good)
	}
}

func TestSwitchPolicyAdvancesGeneration(t *testing.T) {
	c := impl.NewPolicyDecisionCache(testCacheConfig())
	publishPolicy(t, c, policyOne())
	if err := c.SwitchPolicy(policyTwo()); err != nil {
		t.Fatalf("SwitchPolicy: %v", err)
	}
	if got := c.PolicyVersion(); got != 2 {
		t.Fatalf("policy version = %d, want 2", got)
	}
	if got := c.Generation(); got != 3 {
		t.Fatalf("generation = %d, want 3 after one switch", got)
	}
	if err := c.SwitchPolicy(policyTwo()); !errors.Is(err, impl.ErrStalePolicy) {
		t.Fatalf("same version switch error = %v, want ErrStalePolicy", err)
	}
	if err := c.SwitchPolicy(policyOne()); !errors.Is(err, impl.ErrStalePolicy) {
		t.Fatalf("older version switch error = %v, want ErrStalePolicy", err)
	}
	stats := c.Stats()
	if stats.PolicyVersion != 2 || stats.Generation != 3 || stats.Switches != 1 {
		t.Fatalf("stats = %+v, want version 2 at generation 3 after one switch", stats)
	}
}

func TestDecideAllowsMatchingRule(t *testing.T) {
	c := impl.NewPolicyDecisionCache(testCacheConfig())
	publishPolicy(t, c, policyOne())
	decision := decide(t, c, access("alice", "doc", "read"))
	if !decision.Allowed {
		t.Fatalf("decision = %+v, want allowed", decision)
	}
	if decision.PolicyVersion != 1 || decision.Generation != 2 || decision.Cached {
		t.Fatalf("decision = %+v, want policy 1 at generation 2 computed fresh", decision)
	}
	stored, ok := c.Lookup(access("alice", "doc", "read"))
	if !ok || !stored.Cached || !stored.Allowed || stored.PolicyVersion != 1 {
		t.Fatalf("lookup = %+v/%v, want the cached allow conclusion", stored, ok)
	}
	stats := c.Stats()
	if stats.Decided != 1 || stats.Allowed != 1 || stats.Denied != 0 || stats.Hits != 0 || stats.Misses != 1 || stats.Lookups != 1 || stats.Entries != 1 {
		t.Fatalf("stats = %+v, want one fresh allow decision", stats)
	}
}

func TestDecideDeniesWithoutMatch(t *testing.T) {
	c := impl.NewPolicyDecisionCache(testCacheConfig())
	publishPolicy(t, c, policyOne())
	explicit := decide(t, c, access("bob", "doc", "write"))
	if explicit.Allowed {
		t.Fatalf("explicit deny decision = %+v, want denied", explicit)
	}
	fallback := decide(t, c, access("dave", "doc", "read"))
	if fallback.Allowed {
		t.Fatalf("unmatched decision = %+v, want denied", fallback)
	}
	stats := c.Stats()
	if stats.Decided != 2 || stats.Allowed != 0 || stats.Denied != 2 || stats.Misses != 2 || stats.Entries != 2 {
		t.Fatalf("stats = %+v, want two fresh deny decisions", stats)
	}
}

func TestDecideCachesRepeatedRequest(t *testing.T) {
	c := impl.NewPolicyDecisionCache(testCacheConfig())
	publishPolicy(t, c, policyOne())
	first := decide(t, c, access("alice", "doc", "read"))
	if first.Cached {
		t.Fatalf("first decision = %+v, want a fresh computation", first)
	}
	second := decide(t, c, access("alice", "doc", "read"))
	if !second.Cached || !second.Allowed || second.PolicyVersion != 1 {
		t.Fatalf("second decision = %+v, want the cached allow conclusion", second)
	}
	stats := c.Stats()
	if stats.Decided != 2 || stats.Hits != 1 || stats.Misses != 1 || stats.Lookups != 2 || stats.Entries != 1 {
		t.Fatalf("stats = %+v, want one miss and one hit on a single entry", stats)
	}
}

func TestPolicySwitchUpdatesVisibleCounters(t *testing.T) {
	c := impl.NewPolicyDecisionCache(testCacheConfig())
	publishPolicy(t, c, policyOne())
	if stats := c.Stats(); stats.PolicyVersion != 1 || stats.Entries != 0 || stats.Switches != 0 {
		t.Fatalf("stats after publication = %+v, want version 1 with an empty cache", stats)
	}
	if err := c.SwitchPolicy(policyTwo()); err != nil {
		t.Fatalf("SwitchPolicy: %v", err)
	}
	if got := c.PolicyVersion(); got != 2 {
		t.Fatalf("policy version = %d, want 2", got)
	}
	if got := c.Generation(); got != 3 {
		t.Fatalf("generation = %d, want 3 after one switch", got)
	}
	stats := c.Stats()
	if stats.PolicyVersion != 2 || stats.Generation != 3 || stats.Switches != 1 || stats.Entries != 0 {
		t.Fatalf("stats after the switch = %+v, want version 2 at generation 3 with an empty cache", stats)
	}
	decision := decide(t, c, access("carol", "doc", "read"))
	if !decision.Allowed || decision.PolicyVersion != 2 {
		t.Fatalf("new decision = %+v, want allowed under policy 2", decision)
	}
	stats = c.Stats()
	if stats.Decided != 1 || stats.Entries != 1 || stats.Hits != 0 || stats.Misses != 1 {
		t.Fatalf("stats after the new decision = %+v, want one fresh entry", stats)
	}
}

func TestDecideRejectsInvalidRequest(t *testing.T) {
	empty := impl.NewPolicyDecisionCache(testCacheConfig())
	if _, err := empty.Decide(access("alice", "doc", "read")); !errors.Is(err, impl.ErrNoPolicy) {
		t.Fatalf("decision without a policy error = %v, want ErrNoPolicy", err)
	}
	if stats := empty.Stats(); stats.Decided != 0 || stats.Lookups != 0 {
		t.Fatalf("stats = %+v, want no decision and no lookup", stats)
	}
	c := impl.NewPolicyDecisionCache(testCacheConfig())
	publishPolicy(t, c, policyOne())
	bad := []impl.AccessRequest{
		access("", "doc", "read"),
		access("alice", "", "read"),
		access("alice", "doc", ""),
	}
	for _, req := range bad {
		if _, err := c.Decide(req); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("Decide(%+v) error = %v, want ErrInvalidArgument", req, err)
		}
	}
	stats := c.Stats()
	if stats.Decided != 0 || stats.Lookups != 0 || stats.Entries != 0 || stats.Rejected != 3 {
		t.Fatalf("stats = %+v, want three rejected requests and no cached decision", stats)
	}
}

func TestSwitchPolicyRejectsStaleVersion(t *testing.T) {
	c := impl.NewPolicyDecisionCache(testCacheConfig())
	publishPolicy(t, c, policyTwo())
	if err := c.SwitchPolicy(policyTwo()); !errors.Is(err, impl.ErrStalePolicy) {
		t.Fatalf("same version switch error = %v, want ErrStalePolicy", err)
	}
	if err := c.SwitchPolicy(policyOne()); !errors.Is(err, impl.ErrStalePolicy) {
		t.Fatalf("older version switch error = %v, want ErrStalePolicy", err)
	}
	if err := c.InstallPolicy(policyOne()); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("second initial publication error = %v, want ErrInvalidArgument", err)
	}
	if got := c.PolicyVersion(); got != 2 {
		t.Fatalf("policy version = %d, want the rejected switches to leave 2 active", got)
	}
	if got := c.Generation(); got != 2 {
		t.Fatalf("generation = %d, want the rejected switches to leave generation 2", got)
	}
}

func TestCacheEntryBudgetEviction(t *testing.T) {
	cfg := testCacheConfig()
	cfg.MaxEntries = 2
	c := impl.NewPolicyDecisionCache(cfg)
	publishPolicy(t, c, policyOne())
	decide(t, c, access("alice", "doc", "read"))
	decide(t, c, access("bob", "doc", "write"))
	decide(t, c, access("carol", "doc", "read"))
	if stats := c.Stats(); stats.Entries != 2 || stats.Evictions != 1 || stats.Lookups != 3 || stats.Misses != 3 {
		t.Fatalf("stats = %+v, want two entries after one eviction", stats)
	}
	if _, ok := c.Lookup(access("alice", "doc", "read")); ok {
		t.Fatal("the oldest conclusion survived beyond the entry budget")
	}
	if _, ok := c.Lookup(access("carol", "doc", "read")); !ok {
		t.Fatal("the newest conclusion is missing from the cache")
	}
	decide(t, c, access("alice", "doc", "read"))
	stats := c.Stats()
	if stats.Entries != 2 || stats.Evictions != 2 || stats.Lookups != 4 || stats.Misses != 4 {
		t.Fatalf("stats = %+v, want a second eviction and a fresh decision", stats)
	}
	if _, ok := c.Lookup(access("bob", "doc", "write")); ok {
		t.Fatal("the oldest remaining conclusion survived the second eviction")
	}
}

func TestDecidePerformsOneCacheLookup(t *testing.T) {
	c := impl.NewPolicyDecisionCache(testCacheConfig())
	publishPolicy(t, c, policyOne())
	requests := []impl.AccessRequest{
		access("alice", "doc", "read"),
		access("alice", "doc", "read"),
		access("bob", "doc", "write"),
		access("bob", "doc", "write"),
		access("dave", "doc", "read"),
		access("alice", "doc", "read"),
	}
	for _, req := range requests {
		decide(t, c, req)
	}
	stats := c.Stats()
	if stats.Lookups != 6 || stats.Decided != 6 {
		t.Fatalf("stats = %+v, want one lookup and one conclusion per request", stats)
	}
	if stats.Hits != 2 || stats.Misses != 4 {
		t.Fatalf("stats = %+v, want two hits and four misses", stats)
	}
	if _, err := c.Decide(access("", "doc", "read")); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("invalid request error = %v, want ErrInvalidArgument", err)
	}
	if got := c.Stats().Lookups; got != 6 {
		t.Fatalf("lookups after an invalid request = %d, want 6", got)
	}
}

func TestInvalidateDropsSubjectEntries(t *testing.T) {
	c := impl.NewPolicyDecisionCache(testCacheConfig())
	publishPolicy(t, c, policyOne())
	decide(t, c, access("alice", "doc", "read"))
	decide(t, c, access("alice", "doc", "write"))
	decide(t, c, access("bob", "doc", "write"))
	if stats := c.Stats(); stats.Entries != 3 {
		t.Fatalf("entries before invalidation = %d, want 3", stats.Entries)
	}
	dropped, err := c.Invalidate("alice")
	if err != nil {
		t.Fatalf("Invalidate: %v", err)
	}
	if dropped != 2 {
		t.Fatalf("dropped entries = %d, want 2", dropped)
	}
	if stats := c.Stats(); stats.Entries != 1 {
		t.Fatalf("entries after invalidation = %d, want 1", stats.Entries)
	}
	if _, ok := c.Lookup(access("alice", "doc", "read")); ok {
		t.Fatal("an invalidated subject still has a cached conclusion")
	}
	if _, ok := c.Lookup(access("bob", "doc", "write")); !ok {
		t.Fatal("invalidation removed an unrelated subject")
	}
	if dropped, err = c.Invalidate("dave"); err != nil || dropped != 0 {
		t.Fatalf("Invalidate(dave) = %d/%v, want 0/nil", dropped, err)
	}
	again := decide(t, c, access("alice", "doc", "read"))
	if again.Cached {
		t.Fatalf("decision after invalidation = %+v, want a fresh computation", again)
	}
	if stats := c.Stats(); stats.Entries != 2 || stats.Lookups != 4 {
		t.Fatalf("stats = %+v, want two entries after the recomputation", stats)
	}
}

func TestConcurrentDecisionsShareCache(t *testing.T) {
	c := impl.NewPolicyDecisionCache(testCacheConfig())
	publishPolicy(t, c, policyOne())
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			decision, err := c.Decide(access("alice", "doc", "read"))
			if err != nil {
				errs <- err
				return
			}
			if !decision.Allowed || decision.PolicyVersion != 1 {
				errs <- fmt.Errorf("decision = %+v, want allowed under policy 1", decision)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent Decide: %v", err)
	}
	stats := c.Stats()
	if stats.Decided != 8 || stats.Allowed != 8 || stats.Lookups != 8 || stats.Entries != 1 {
		t.Fatalf("stats = %+v, want eight decisions sharing one entry", stats)
	}
	if stats.Hits+stats.Misses != 8 {
		t.Fatalf("stats = %+v, want every decision accounted as a hit or a miss", stats)
	}
}

func TestCheckpointContinuesPolicyEvaluation(t *testing.T) {
	c := impl.NewPolicyDecisionCache(testCacheConfig())
	publishPolicy(t, c, policyOne())
	decide(t, c, access("alice", "doc", "read"))
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	restored := impl.NewPolicyDecisionCache(impl.CacheConfig{MaxEntries: 64, MaxRules: 32})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := restored.PolicyVersion(); got != 1 {
		t.Fatalf("restored policy version = %d, want 1", got)
	}
	if restored.Generation() <= c.Generation() {
		t.Fatalf("restored generation = %d, want more than %d", restored.Generation(), c.Generation())
	}
	stats := restored.Stats()
	if stats.PolicyVersion != 1 || stats.Entries != 1 || stats.Restored != 1 {
		t.Fatalf("restored stats = %+v, want one visible entry under policy 1 and one restore", stats)
	}
	decision := decide(t, restored, access("bob", "doc", "write"))
	if decision.Allowed || decision.PolicyVersion != 1 || decision.Cached {
		t.Fatalf("new decision after restore = %+v, want a fresh deny under policy 1", decision)
	}
	stats = restored.Stats()
	if stats.Decided != 2 || stats.Misses != 2 || stats.Hits != 0 || stats.Entries != 2 {
		t.Fatalf("stats after the new decision = %+v, want one fresh decision on top of the checkpointed counters", stats)
	}
}

func TestMalformedPolicyCheckpointRejected(t *testing.T) {
	c := impl.NewPolicyDecisionCache(testCacheConfig())
	publishPolicy(t, c, policyOne())
	decide(t, c, access("alice", "doc", "read"))
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if err := c.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil checkpoint error = %v, want ErrBadSnapshot", err)
	}
	if err := c.Restore(data[:len(data)/2]); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("half checkpoint error = %v, want ErrBadSnapshot", err)
	}
	if err := c.Restore([]byte("{not-a-checkpoint")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("unreadable checkpoint error = %v, want ErrBadSnapshot", err)
	}
	if got := c.PolicyVersion(); got != 1 {
		t.Fatalf("policy version after rejected restores = %d, want 1", got)
	}
	if stats := c.Stats(); stats.Entries != 1 {
		t.Fatalf("entries after rejected restores = %d, want 1", stats.Entries)
	}
	if stored, ok := c.Lookup(access("alice", "doc", "read")); !ok || !stored.Allowed {
		t.Fatalf("cached conclusion after rejected restores = %+v/%v, want the original allow", stored, ok)
	}
}
