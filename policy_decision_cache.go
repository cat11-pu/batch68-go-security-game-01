package task

import (
	"encoding/json"
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the decision cache.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrBadConfig       = errors.New("invalid configuration")
	ErrBadSnapshot     = errors.New("malformed checkpoint")
	ErrNoPolicy        = errors.New("no policy installed")
	ErrStalePolicy     = errors.New("stale policy version")
)

// PolicyRule is one ordered rule of a policy.
type PolicyRule struct {
	Subject  string `json:"subject"`
	Resource string `json:"resource"`
	Action   string `json:"action"`
	Allow    bool   `json:"allow"`
}

// Policy is one versioned set of ordered rules.
type Policy struct {
	Version uint64       `json:"version"`
	Rules   []PolicyRule `json:"rules"`
}

// AccessRequest is one authorization question.
type AccessRequest struct {
	Subject  string
	Resource string
	Action   string
}

// AccessDecision is the answer for one request.
type AccessDecision struct {
	Allowed       bool
	PolicyVersion uint64
	Generation    uint64
	Cached        bool
}

// CacheConfig bounds one decision cache.
type CacheConfig struct {
	MaxEntries int
	MaxRules   int
}

// CacheStats counts the activity of one decision cache.
type CacheStats struct {
	Decided       int    `json:"decided"`
	Allowed       int    `json:"allowed"`
	Denied        int    `json:"denied"`
	Hits          int    `json:"hits"`
	Misses        int    `json:"misses"`
	Switches      int    `json:"switches"`
	Evictions     int    `json:"evictions"`
	Rejected      int    `json:"rejected"`
	Restored      int    `json:"restored"`
	Entries       int    `json:"entries"`
	Lookups       int    `json:"lookups"`
	PolicyVersion uint64 `json:"policy_version"`
	Generation    uint64 `json:"generation"`
}

type decisionEntry struct {
	subject       string
	resource      string
	action        string
	allowed       bool
	policyVersion uint64
}

type checkpointEntry struct {
	Subject       string `json:"subject"`
	Resource      string `json:"resource"`
	Action        string `json:"action"`
	Allowed       bool   `json:"allowed"`
	PolicyVersion uint64 `json:"policy_version"`
}

type checkpointPolicy struct {
	Version uint64       `json:"version"`
	Rules   []PolicyRule `json:"rules"`
}

type checkpointDoc struct {
	Version    int               `json:"version"`
	Generation uint64            `json:"generation"`
	Policy     checkpointPolicy  `json:"policy"`
	Entries    []checkpointEntry `json:"entries"`
	Stats      CacheStats        `json:"stats"`
}

// PolicyDecisionCache serves authorization conclusions from a bounded cache.
type PolicyDecisionCache struct {
	cfg           CacheConfig
	mu            sync.Mutex
	generation    uint64
	policyVersion uint64
	rules         []PolicyRule
	entries       map[string]decisionEntry
	order         []string
	stats         CacheStats
}

// NewPolicyDecisionCache builds a usable, empty cache.
func NewPolicyDecisionCache(cfg CacheConfig) *PolicyDecisionCache {
	if cfg.MaxEntries <= 0 {
		cfg.MaxEntries = 64
	}
	if cfg.MaxRules <= 0 {
		cfg.MaxRules = 64
	}
	return &PolicyDecisionCache{
		cfg:        cfg,
		generation: 1,
		entries:    make(map[string]decisionEntry),
	}
}

// Config returns the bounds the cache was built with.
func (c *PolicyDecisionCache) Config() CacheConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// Configure replaces the bounds and trims the cache to the new entry limit.
func (c *PolicyDecisionCache) Configure(cfg CacheConfig) error {
	if cfg.MaxEntries <= 0 || cfg.MaxRules <= 0 {
		return ErrBadConfig
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.cfg = cfg
	for len(c.entries) > c.cfg.MaxEntries {
		c.removeOldest()
	}
	return nil
}

// Generation reports the current cache generation.
func (c *PolicyDecisionCache) Generation() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.generation
}

// PolicyVersion reports the version of the active policy.
func (c *PolicyDecisionCache) PolicyVersion() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.policyVersion
}

// InstallPolicy publishes the first policy and empties the cache.
func (c *PolicyDecisionCache) InstallPolicy(p Policy) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.policyVersion != 0 || !c.validRules(p.Rules) || p.Version == 0 {
		return ErrInvalidArgument
	}

	c.policyVersion = p.Version
	c.rules = append([]PolicyRule(nil), p.Rules...)
	c.entries = make(map[string]decisionEntry)
	c.order = nil
	c.generation++
	return nil
}

// SwitchPolicy publishes a newer policy without clearing old entries.
func (c *PolicyDecisionCache) SwitchPolicy(p Policy) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.policyVersion == 0 {
		return ErrNoPolicy
	}
	if p.Version <= c.policyVersion {
		return ErrStalePolicy
	}
	if !c.validRules(p.Rules) {
		return ErrInvalidArgument
	}

	c.policyVersion = p.Version
	c.rules = append([]PolicyRule(nil), p.Rules...)
	c.generation++
	c.stats.Switches++
	return nil
}

// Decide answers one request, using the cache when the cached conclusion
// belongs to the active policy version.
func (c *PolicyDecisionCache) Decide(req AccessRequest) (AccessDecision, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if req.Subject == "" || req.Resource == "" || req.Action == "" {
		c.stats.Rejected++
		return AccessDecision{}, ErrInvalidArgument
	}
	if c.policyVersion == 0 {
		return AccessDecision{}, ErrNoPolicy
	}

	c.stats.Lookups++
	key := requestKey(req)
	entry, found := c.entries[key]
	if found && entry.policyVersion == c.policyVersion {
		c.stats.Decided++
		if entry.allowed {
			c.stats.Hits++
			c.stats.Allowed++
		} else {
			c.stats.Misses++
			c.stats.Denied++
		}
		return AccessDecision{
			Allowed:       entry.allowed,
			PolicyVersion: entry.policyVersion,
			Generation:    c.generation,
			Cached:        true,
		}, nil
	}

	allowed := false
	for _, rule := range c.rules {
		if ruleMatches(rule, req) {
			allowed = rule.Allow
			break
		}
	}

	c.stats.Decided++
	c.stats.Misses++
	if allowed {
		c.stats.Allowed++
	} else {
		c.stats.Denied++
	}
	c.putDecision(key, decisionEntry{
		subject:       req.Subject,
		resource:      req.Resource,
		action:        req.Action,
		allowed:       allowed,
		policyVersion: c.policyVersion,
	}, found)

	return AccessDecision{
		Allowed:       allowed,
		PolicyVersion: c.policyVersion,
		Generation:    c.generation,
		Cached:        false,
	}, nil
}

// Lookup reports a cached conclusion only when it belongs to the active
// policy version.
func (c *PolicyDecisionCache) Lookup(req AccessRequest) (AccessDecision, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[requestKey(req)]
	if !ok || entry.policyVersion != c.policyVersion {
		return AccessDecision{}, false
	}
	return AccessDecision{
		Allowed:       entry.allowed,
		PolicyVersion: entry.policyVersion,
		Generation:    c.generation,
		Cached:        true,
	}, true
}

// Invalidate drops every cached conclusion for one subject.
func (c *PolicyDecisionCache) Invalidate(subject string) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	dropped := 0
	for key, entry := range c.entries {
		if entry.subject == subject {
			delete(c.entries, key)
			dropped++
		}
	}
	if dropped == 0 {
		return 0, nil
	}

	order := c.order[:0]
	for _, key := range c.order {
		if _, ok := c.entries[key]; ok {
			order = append(order, key)
		}
	}
	c.order = order
	return dropped, nil
}

// Purge empties the decision cache.
func (c *PolicyDecisionCache) Purge() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.entries = make(map[string]decisionEntry)
	c.order = nil
	return nil
}

// Stats reports the counters and derived occupancy of the cache.
func (c *PolicyDecisionCache) Stats() CacheStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.stats
	out.Entries = len(c.entries)
	out.PolicyVersion = c.policyVersion
	out.Generation = c.generation
	return out
}

// Snapshot serializes the policy, cached conclusions and counters.
func (c *PolicyDecisionCache) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	stats := c.stats
	stats.Entries = len(c.entries)
	stats.PolicyVersion = c.policyVersion
	stats.Generation = c.generation

	doc := checkpointDoc{
		Version:    1,
		Generation: c.generation,
		Policy: checkpointPolicy{
			Version: c.policyVersion,
			Rules:   append([]PolicyRule(nil), c.rules...),
		},
		Stats: stats,
	}
	doc.Entries = make([]checkpointEntry, 0, len(c.entries))
	for _, key := range c.order {
		entry, ok := c.entries[key]
		if !ok {
			continue
		}
		doc.Entries = append(doc.Entries, checkpointEntry{
			Subject:       entry.subject,
			Resource:      entry.resource,
			Action:        entry.action,
			Allowed:       entry.allowed,
			PolicyVersion: entry.policyVersion,
		})
	}

	return json.Marshal(doc)
}

// Restore replaces the whole cache state with one checkpoint atomically.
func (c *PolicyDecisionCache) Restore(data []byte) error {
	var doc checkpointDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return ErrBadSnapshot
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if doc.Version != 1 ||
		doc.Policy.Version == 0 ||
		len(doc.Policy.Rules) > c.cfg.MaxRules ||
		len(doc.Entries) > c.cfg.MaxEntries ||
		!c.validRules(doc.Policy.Rules) {
		return ErrBadSnapshot
	}

	entries := make(map[string]decisionEntry, len(doc.Entries))
	order := make([]string, 0, len(doc.Entries))
	for _, entry := range doc.Entries {
		if entry.PolicyVersion == 0 || entry.PolicyVersion > doc.Policy.Version {
			return ErrBadSnapshot
		}
		key := requestKey(AccessRequest{
			Subject:  entry.Subject,
			Resource: entry.Resource,
			Action:   entry.Action,
		})
		if _, exists := entries[key]; exists {
			return ErrBadSnapshot
		}
		entries[key] = decisionEntry{
			subject:       entry.Subject,
			resource:      entry.Resource,
			action:        entry.Action,
			allowed:       entry.Allowed,
			policyVersion: entry.PolicyVersion,
		}
		order = append(order, key)
	}

	generation := c.generation
	if doc.Generation > generation {
		generation = doc.Generation
	}
	generation++

	c.policyVersion = doc.Policy.Version
	c.rules = append([]PolicyRule(nil), doc.Policy.Rules...)
	c.entries = entries
	c.order = order
	restored := c.stats.Restored
	if doc.Stats.Restored > restored {
		restored = doc.Stats.Restored
	}
	c.stats = doc.Stats
	c.stats.Restored = restored
	c.stats.Entries = len(entries)
	c.stats.PolicyVersion = c.policyVersion
	c.stats.Generation = generation
	c.stats.Restored++
	c.generation = generation
	return nil
}

func requestKey(req AccessRequest) string {
	return req.Subject + "\x00" + req.Resource + "\x00" + req.Action
}

func ruleMatches(rule PolicyRule, req AccessRequest) bool {
	return (rule.Subject == "*" || rule.Subject == req.Subject) &&
		(rule.Resource == "*" || rule.Resource == req.Resource) &&
		(rule.Action == "*" || rule.Action == req.Action)
}

func (c *PolicyDecisionCache) validRules(rules []PolicyRule) bool {
	if len(rules) > c.cfg.MaxRules {
		return false
	}
	for _, rule := range rules {
		if rule.Subject == "" || rule.Resource == "" || rule.Action == "" {
			return false
		}
	}
	return true
}

func (c *PolicyDecisionCache) putDecision(key string, entry decisionEntry, existed bool) {
	if !existed {
		if len(c.entries) >= c.cfg.MaxEntries {
			c.removeOldest()
		}
	} else {
		for i, existing := range c.order {
			if existing == key {
				c.order = append(c.order[:i], c.order[i+1:]...)
				break
			}
		}
	}

	c.entries[key] = entry
	c.order = append(c.order, key)
}

func (c *PolicyDecisionCache) removeOldest() {
	if len(c.order) == 0 {
		return
	}
	key := c.order[0]
	c.order = c.order[1:]
	delete(c.entries, key)
	c.stats.Evictions++
}
