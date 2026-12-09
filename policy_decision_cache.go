package task

import (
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
	return c.cfg
}

// Configure replaces the bounds and trims the cache to the new entry limit.
func (c *PolicyDecisionCache) Configure(cfg CacheConfig) error {
	return errNotImplemented
}

// Generation reports the current cache generation.
func (c *PolicyDecisionCache) Generation() uint64 {
	return c.generation
}

// PolicyVersion reports the version of the active policy.
func (c *PolicyDecisionCache) PolicyVersion() uint64 {
	return c.policyVersion
}

// InstallPolicy publishes the first policy and empties the cache.
func (c *PolicyDecisionCache) InstallPolicy(p Policy) error {
	return errNotImplemented
}

// SwitchPolicy publishes a newer policy without clearing old entries.
func (c *PolicyDecisionCache) SwitchPolicy(p Policy) error {
	return errNotImplemented
}

// Decide answers one request, using the cache when the cached conclusion
// belongs to the active policy version.
func (c *PolicyDecisionCache) Decide(req AccessRequest) (AccessDecision, error) {
	return AccessDecision{}, errNotImplemented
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
	return 0, errNotImplemented
}

// Purge empties the decision cache.
func (c *PolicyDecisionCache) Purge() error {
	return errNotImplemented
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
	return nil, errNotImplemented
}

// Restore replaces the whole cache state with one checkpoint atomically.
func (c *PolicyDecisionCache) Restore(data []byte) error {
	return errNotImplemented
}

func requestKey(req AccessRequest) string {
	return req.Subject + "\x00" + req.Resource + "\x00" + req.Action
}
