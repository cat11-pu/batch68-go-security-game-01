package task

import (
	"errors"
	"sort"
	"sync"
)

// errNotImplemented is returned by every operation whose behaviour is
// described by its comment but is not supplied yet. Pure getters return the
// current recorded value instead.
var errNotImplemented = errors.New("not implemented")

// Errors reported while writing and removing policies, maintaining the
// attribute index, evaluating decisions, compacting tombstones and restoring a
// snapshot.
var (
	ErrInvalidPolicy     = errors.New("abac policy store: invalid policy identifier")
	ErrInvalidCondition  = errors.New("abac policy store: invalid condition")
	ErrInvalidAction     = errors.New("abac policy store: invalid action")
	ErrInvalidAttributes = errors.New("abac policy store: invalid attribute set")
	ErrPolicyUnknown     = errors.New("abac policy store: policy unknown")
	ErrPolicyTombstoned  = errors.New("abac policy store: policy already removed")
	ErrTooManyConditions = errors.New("abac policy store: too many conditions")
	ErrPolicyLimit       = errors.New("abac policy store: policy ceiling reached")
	ErrAttributeLimit    = errors.New("abac policy store: attribute value ceiling reached")
	ErrAttributeUnknown  = errors.New("abac policy store: attribute key unknown")
	ErrBudgetBelowUsage  = errors.New("abac policy store: ceiling below current usage")
	ErrBadConfig         = errors.New("abac policy store: invalid configuration")
	ErrBadSnapshot       = errors.New("abac policy store: malformed snapshot")
	ErrInconsistent      = errors.New("abac policy store: internal accounting inconsistent")
)

// Hard bounds of one policy store.
const (
	DefaultMaxPolicies = 50000
	MaxPolicies        = 1000000

	DefaultMaxConditionsPerPolicy = 16
	MaxConditionsPerPolicy        = 256

	DefaultMaxAttributeValues = 100000
	MaxAttributeValues        = 1000000

	DefaultCompactBatch = 4096
	MaxCompactBatch     = 65536

	MaxPolicyIDBytes       = 64
	MaxActionBytes         = 32
	MaxAttributeKeyBytes   = 64
	MaxAttributeValueBytes = 128
	MaxEvalAttributes      = 64
)

// Config bounds one policy store and its attribute index. MaxPolicies is the
// ceiling on retained policy shells, including tombstones. MaxConditionsPerPolicy
// is the ceiling on the union of subject and resource conditions of one policy.
// MaxAttributeValues is the ceiling on distinct attribute values in the index.
// CompactBatch bounds how many tombstoned policy shells one Compact frees. A
// zero or negative value is replaced by the documented default by the
// constructor; the constructor clips a value above its hard bound, while
// Configure rejects such a value.
type Config struct {
	MaxPolicies            int
	MaxConditionsPerPolicy int
	MaxAttributeValues     int
	CompactBatch           int
}

// Condition is one attribute equality required by a policy.
type Condition struct {
	Key   string
	Value string
}

// PolicySpec is the visible rule of one policy: the action it guards, the
// subject attributes it requires and the resource attributes it requires. Every
// condition must match for the policy to apply.
type PolicySpec struct {
	Action   string
	Subject  []Condition
	Resource []Condition
}

// PolicyStamp is the visible summary of one retained policy. Indexed counts the
// condition references the policy currently contributes to the attribute
// index, zero for a tombstoned policy.
type PolicyStamp struct {
	Policy     string
	Version    uint64
	Conditions int
	Indexed    int
	Tombstoned bool
}

// PolicyView is the visible configuration of one retained policy, including
// tombstoned policies that Compact has not freed.
type PolicyView struct {
	Policy     string
	Version    uint64
	Tombstoned bool
	Spec       PolicySpec
}

// Decision is the answer for one attribute set and one action. Policy is the
// lexicographically smallest live policy that matched, empty when the decision
// is denied. Candidates counts the policies returned by the attribute-index
// intersection before the action and full-condition checks.
type Decision struct {
	Allowed    bool
	Policy     string
	Version    uint64
	Candidates int
	Evaluated  uint64
}

// AttributeStamp summarizes one attribute key in the index.
type AttributeStamp struct {
	Key      string
	Values   int
	Policies int
}

// CompactResult summarizes one Compact. Freed counts the tombstoned policy
// shells released by this call, Remaining counts the tombstones left for a
// later call, Indexed counts the live attribute-index references afterwards and
// Live is the number of live policies afterwards.
type CompactResult struct {
	Freed     int
	Remaining int
	Indexed   int
	Live      int
}

// Stats is a point-in-time counter and gauge view of one store. Invalid counts
// structural rejections: an empty or over-long identifier, an empty or
// over-long attribute token, a policy without conditions, duplicate condition
// keys and an evaluation attribute set outside its shape.
type Stats struct {
	Put             uint64
	Removed         uint64
	Evaluated       uint64
	Allowed         uint64
	Denied          uint64
	Compacted       uint64
	Rebuilt         uint64
	Invalid         uint64
	Restores        uint64
	Policies        int
	Live            int
	Tombstones      int
	Attributes      int
	AttributeValues int
	Capacity        int
	Sequence        uint64
}

// policyEntry owns the retained view of one policy. indexed is the number of
// condition references the policy contributes to the attribute index.
type policyEntry struct {
	view    PolicyView
	indexed int
}

// PolicyStore owns one policy table and the attribute index over that table.
// Every live policy contributes one reference per condition to the index; a
// policy update replaces its references, a removal drops them, and compaction
// frees tombstoned shells in bounded batches. The policy table, the attribute
// index and the decision sequence share one policy ceiling, one attribute-value
// ceiling and one evaluation sequence.
type PolicyStore struct {
	mu        sync.Mutex
	cfg       Config
	sequence  uint64
	policies  map[string]*policyEntry
	tombQueue []string
	attrs     map[string]map[string][]string
	stats     Stats
}

// NewPolicyStore returns a ready store. A zero or out-of-range configuration is
// clipped to the documented defaults and hard bounds; the returned object is
// never nil.
func NewPolicyStore(cfg Config) *PolicyStore {
	cfg = normalizePolicyConfig(cfg)
	return &PolicyStore{
		cfg:      cfg,
		policies: make(map[string]*policyEntry),
		attrs:    make(map[string]map[string][]string),
	}
}

// Config returns the effective configuration of the store.
func (s *PolicyStore) Config() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// Configure validates cfg and replaces the bounds used by subsequent
// operations. Unlike the constructor it rejects a value outside the hard bounds
// with ErrBadConfig. A policy ceiling or attribute-value ceiling below the
// current usage is rejected with ErrBudgetBelowUsage. Retained policies, the
// index, the sequence and the counters are kept on success.
func (s *PolicyStore) Configure(cfg Config) error {
	if err := validatePolicyConfig(cfg); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if cfg.MaxPolicies < len(s.policies) || cfg.MaxAttributeValues < s.stats.AttributeValues {
		return ErrBudgetBelowUsage
	}
	s.cfg = cfg
	return nil
}

// PutPolicy validates one policy and inserts or replaces it at the logical
// instant at. A new policy starts at version one and an existing live policy is
// replaced at the next version. The attribute index is updated so that the
// policy's old condition references are gone and its new references are
// present. An invalid identifier is rejected with ErrInvalidPolicy, an invalid
// action with ErrInvalidAction, an invalid or duplicated condition with
// ErrInvalidCondition, more conditions than the cap with ErrTooManyConditions,
// a new policy over the policy ceiling with ErrPolicyLimit and new attribute
// values over the value ceiling with ErrAttributeLimit. A tombstoned policy is
// rejected with ErrPolicyTombstoned until Compact frees it.
func (s *PolicyStore) PutPolicy(id string, spec PolicySpec, at int64) (PolicyStamp, error) {
	_ = at
	s.mu.Lock()
	defer s.mu.Unlock()

	if !validPolicyIdentifier(id) {
		s.stats.Invalid++
		return PolicyStamp{}, ErrInvalidPolicy
	}
	conditions, err := validatePolicySpec(s.cfg, spec)
	if err != nil {
		s.stats.Invalid++
		return PolicyStamp{}, err
	}

	entry, exists := s.policies[id]
	if exists && entry.view.Tombstoned {
		return PolicyStamp{}, ErrPolicyTombstoned
	}
	if !exists {
		if len(s.policies) >= s.cfg.MaxPolicies {
			return PolicyStamp{}, ErrPolicyLimit
		}
		if s.stats.AttributeValues+countNewIndexTerms(s.attrs, conditions) > s.cfg.MaxAttributeValues {
			return PolicyStamp{}, ErrAttributeLimit
		}

		stored := clonePolicySpec(spec)
		entry = &policyEntry{
			view: PolicyView{
				Policy:     id,
				Version:    1,
				Tombstoned: false,
				Spec:       stored,
			},
			indexed: len(conditions),
		}
		s.policies[id] = entry
		s.stats.AttributeValues += addIndexReferences(s.attrs, id, conditions)
		s.stats.Attributes = len(s.attrs)
		s.stats.Put++
		s.stats.Live++
		return policyStamp(id, entry), nil
	}

	oldConditions := flattenConditions(entry.view.Spec)
	s.stats.AttributeValues -= removeIndexReferences(s.attrs, id, oldConditions)
	if s.stats.AttributeValues+countNewIndexTerms(s.attrs, conditions) > s.cfg.MaxAttributeValues {
		s.stats.AttributeValues += addIndexReferences(s.attrs, id, oldConditions)
		return PolicyStamp{}, ErrAttributeLimit
	}

	entry.view.Spec = clonePolicySpec(spec)
	entry.view.Version++
	entry.view.Tombstoned = false
	entry.indexed = len(conditions)
	s.stats.AttributeValues += addIndexReferences(s.attrs, id, conditions)
	s.stats.Attributes = len(s.attrs)
	s.stats.Put++
	return policyStamp(id, entry), nil
}

// RemovePolicy marks one live policy tombstoned and drops every condition
// reference it contributed to the attribute index. The shell stays retained
// until Compact frees it. An unknown policy is rejected with ErrPolicyUnknown;
// an already tombstoned policy with ErrPolicyTombstoned.
func (s *PolicyStore) RemovePolicy(id string, at int64) (PolicyStamp, error) {
	_ = at
	s.mu.Lock()
	defer s.mu.Unlock()

	entry, ok := s.policies[id]
	if !ok {
		return PolicyStamp{}, ErrPolicyUnknown
	}
	if entry.view.Tombstoned {
		return PolicyStamp{}, ErrPolicyTombstoned
	}

	s.stats.AttributeValues -= removeIndexReferences(s.attrs, id, flattenConditions(entry.view.Spec))
	entry.view.Tombstoned = true
	entry.indexed = 0
	s.tombQueue = append(s.tombQueue, id)
	s.stats.Removed++
	s.stats.Live--
	s.stats.Tombstones++
	s.stats.Attributes = len(s.attrs)
	return policyStamp(id, entry), nil
}

// Policy returns the visible configuration of one retained policy, including
// tombstoned policies. An unknown policy is rejected with ErrPolicyUnknown.
func (s *PolicyStore) Policy(id string) (PolicyView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.policies[id]
	if !ok {
		return PolicyView{}, ErrPolicyUnknown
	}
	return clonePolicyView(entry.view), nil
}

// Policies lists retained policy stamps sorted by identifier, including
// tombstones. A limit below one returns an empty list.
func (s *PolicyStore) Policies(limit int) ([]PolicyStamp, error) {
	if limit < 1 {
		return []PolicyStamp{}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	ids := make([]string, 0, len(s.policies))
	for id := range s.policies {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	if limit < len(ids) {
		ids = ids[:limit]
	}
	stamps := make([]PolicyStamp, 0, len(ids))
	for _, id := range ids {
		stamps = append(stamps, policyStamp(id, s.policies[id]))
	}
	return stamps, nil
}

// AttributeValues lists the values indexed for one attribute key sorted
// ascending. A limit below one returns an empty list; an unknown key is
// rejected with ErrAttributeUnknown.
func (s *PolicyStore) AttributeValues(key string, limit int) ([]string, error) {
	if limit < 1 {
		return []string{}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	values, ok := s.attrs[key]
	if !ok {
		return nil, ErrAttributeUnknown
	}
	result := make([]string, 0, len(values))
	for value := range values {
		result = append(result, value)
	}
	sort.Strings(result)
	if limit < len(result) {
		result = result[:limit]
	}
	return result, nil
}

// PoliciesFor lists the live policies indexed under one attribute value sorted
// by identifier. A limit below one returns an empty list; an unknown key is
// rejected with ErrAttributeUnknown; a known key without that value returns an
// empty list.
func (s *PolicyStore) PoliciesFor(key, value string, limit int) ([]PolicyStamp, error) {
	if limit < 1 {
		return []PolicyStamp{}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	values, ok := s.attrs[key]
	if !ok {
		return nil, ErrAttributeUnknown
	}
	refs, ok := values[value]
	if !ok {
		return []PolicyStamp{}, nil
	}
	ids := refs
	if limit < len(ids) {
		ids = ids[:limit]
	}
	stamps := make([]PolicyStamp, 0, len(ids))
	for _, id := range ids {
		entry := s.policies[id]
		if entry != nil && !entry.view.Tombstoned {
			stamps = append(stamps, policyStamp(id, entry))
		}
	}
	return stamps, nil
}

// Attributes lists the attribute keys in the index sorted ascending with their
// value and policy counts. A limit below one returns an empty list.
func (s *PolicyStore) Attributes(limit int) ([]AttributeStamp, error) {
	if limit < 1 {
		return []AttributeStamp{}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	keys := make([]string, 0, len(s.attrs))
	for key := range s.attrs {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	if limit < len(keys) {
		keys = keys[:limit]
	}
	stamps := make([]AttributeStamp, 0, len(keys))
	for _, key := range keys {
		values := s.attrs[key]
		policySet := make(map[string]struct{})
		for _, refs := range values {
			for _, id := range refs {
				policySet[id] = struct{}{}
			}
		}
		stamps = append(stamps, AttributeStamp{
			Key:      key,
			Values:   len(values),
			Policies: len(policySet),
		})
	}
	return stamps, nil
}

// Evaluate answers one access question at the logical instant at. The candidate
// set is the intersection of the attribute-index entries for the subject and
// resource conditions; a candidate must further match the requested action and
// every condition exactly. The lexicographically smallest matching live policy
// allows the request. An empty candidate set denies without an error. A
// malformed action or attribute set is rejected with ErrInvalidAction or
// ErrInvalidAttributes. Every completed evaluation advances the evaluation
// sequence by one.
func (s *PolicyStore) Evaluate(subject, resource map[string]string, action string, at int64) (Decision, error) {
	_ = at
	s.mu.Lock()
	defer s.mu.Unlock()

	if !validActionToken(action, MaxActionBytes) {
		s.stats.Invalid++
		return Decision{}, ErrInvalidAction
	}
	if err := validateEvaluationAttributes(subject, resource); err != nil {
		s.stats.Invalid++
		return Decision{}, err
	}

	s.sequence++
	decision := s.evaluateLocked(subject, resource, action, s.sequence)
	s.recordDecisionLocked(decision)
	return decision, nil
}

// EvaluateBatch answers one action list against the same attribute sets in the
// given order. A malformed action or attribute set is rejected before any
// decision is recorded.
func (s *PolicyStore) EvaluateBatch(subject, resource map[string]string, actions []string, at int64) ([]Decision, error) {
	_ = at
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := validateEvaluationAttributes(subject, resource); err != nil {
		s.stats.Invalid++
		return nil, err
	}
	for _, action := range actions {
		if !validActionToken(action, MaxActionBytes) {
			s.stats.Invalid++
			return nil, ErrInvalidAction
		}
	}

	decisions := make([]Decision, 0, len(actions))
	for _, action := range actions {
		s.sequence++
		decision := s.evaluateLocked(subject, resource, action, s.sequence)
		s.recordDecisionLocked(decision)
		decisions = append(decisions, decision)
	}
	return decisions, nil
}

// Explain evaluates one live policy against the supplied attribute sets without
// consulting the attribute index. The returned decision names the policy and
// reports whether every condition matches. An unknown policy is rejected with
// ErrPolicyUnknown and a tombstoned policy with ErrPolicyTombstoned.
func (s *PolicyStore) Explain(id string, subject, resource map[string]string, at int64) (Decision, error) {
	_ = at
	s.mu.Lock()
	defer s.mu.Unlock()

	entry, ok := s.policies[id]
	if !ok {
		return Decision{}, ErrPolicyUnknown
	}
	if entry.view.Tombstoned {
		return Decision{}, ErrPolicyTombstoned
	}
	if err := validateEvaluationAttributes(subject, resource); err != nil {
		s.stats.Invalid++
		return Decision{}, err
	}

	matched := policyMatches(entry.view.Spec, subject, resource)
	return Decision{
		Allowed:    matched,
		Policy:     id,
		Version:    entry.view.Version,
		Candidates: 1,
		Evaluated:  s.sequence,
	}, nil
}

// Compact frees up to CompactBatch tombstoned policy shells oldest first and
// normalizes the attribute index for the freed shells. Live policies, the
// evaluation sequence and the counters are kept. The completed call reports the
// freed shells, the tombstones left for a later call, the live index references
// and the live policy count.
func (s *PolicyStore) Compact() (CompactResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	batch := s.cfg.CompactBatch
	if batch < 1 {
		batch = DefaultCompactBatch
	}
	limit := batch
	if limit > len(s.tombQueue) {
		limit = len(s.tombQueue)
	}

	freed := 0
	for i := 0; i < limit; i++ {
		id := s.tombQueue[i]
		entry, ok := s.policies[id]
		if !ok {
			continue
		}
		s.stats.AttributeValues -= removeIndexReferences(s.attrs, id, flattenConditions(entry.view.Spec))
		delete(s.policies, id)
		freed++
	}
	clear(s.tombQueue[:limit])
	s.tombQueue = s.tombQueue[limit:]
	s.stats.Tombstones = len(s.tombQueue)
	s.stats.Compacted += uint64(freed)
	s.stats.Attributes = len(s.attrs)

	return CompactResult{
		Freed:     freed,
		Remaining: len(s.tombQueue),
		Indexed:   s.liveReferenceCountLocked(),
		Live:      s.stats.Live,
	}, nil
}

// Rebuild recreates the attribute index from every live policy and returns the
// number of condition references indexed afterwards. Tombstoned shells and the
// evaluation sequence are kept.
func (s *PolicyStore) Rebuild() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	index, valueCount, references := buildIndexFromPolicies(s.policies)
	for _, entry := range s.policies {
		if !entry.view.Tombstoned {
			entry.indexed = len(flattenConditions(entry.view.Spec))
		}
	}
	s.attrs = index
	s.stats.Attributes = len(index)
	s.stats.AttributeValues = valueCount
	s.stats.Rebuilt++
	return references, nil
}

// PolicyCount returns the number of retained policy shells, including
// tombstones that Compact has not freed.
func (s *PolicyStore) PolicyCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.policies)
}

// LiveCount returns the number of live policies.
func (s *PolicyStore) LiveCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats.Live
}

// TombstoneCount returns the number of retained tombstoned policies.
func (s *PolicyStore) TombstoneCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats.Tombstones
}

// AttributeCount returns the number of attribute keys in the index.
func (s *PolicyStore) AttributeCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.attrs)
}

// AttributeValueCount returns the number of distinct attribute values in the
// index across every key.
func (s *PolicyStore) AttributeValueCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats.AttributeValues
}

// Capacity returns the effective policy ceiling.
func (s *PolicyStore) Capacity() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.MaxPolicies
}

// Sequence returns the evaluation sequence of the most recent completed
// evaluation, zero when nothing was ever evaluated.
func (s *PolicyStore) Sequence() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sequence
}

// Stats returns the counters and current gauges of the store.
func (s *PolicyStore) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	stats := s.stats
	stats.Policies = len(s.policies)
	stats.Attributes = len(s.attrs)
	stats.Capacity = s.cfg.MaxPolicies
	stats.Sequence = s.sequence
	return stats
}

// Check verifies that the policy table, the attribute index, the tombstone
// accounting and the counters agree with each other. Any disagreement is
// reported as ErrInconsistent.
func (s *PolicyStore) Check() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checkConsistencyLocked()
}

// Snapshot returns one opaque, self-contained image of the store: the effective
// configuration, the evaluation sequence, every retained policy with its
// conditions and tombstone state, every attribute-index reference and the
// counters. A store restored from the image answers every evaluation and
// continues every write exactly like the source store.
func (s *PolicyStore) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return encodeSnapshotLocked(s)
}

// Restore validates a snapshot in full and only then replaces the store state.
// A nil, truncated, corrupted or internally inconsistent image is rejected with
// ErrBadSnapshot and leaves the store unchanged.
func (s *PolicyStore) Restore(data []byte) error {
	state, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = state.cfg
	s.sequence = state.sequence
	s.policies = state.policies
	s.tombQueue = state.tombQueue
	s.attrs = state.attrs
	s.stats = state.stats
	s.stats.Restores++
	return nil
}

// normalizePolicyConfig clips a configuration into the documented bounds.
func normalizePolicyConfig(cfg Config) Config {
	if cfg.MaxPolicies <= 0 {
		cfg.MaxPolicies = DefaultMaxPolicies
	}
	if cfg.MaxPolicies > MaxPolicies {
		cfg.MaxPolicies = MaxPolicies
	}
	if cfg.MaxConditionsPerPolicy <= 0 {
		cfg.MaxConditionsPerPolicy = DefaultMaxConditionsPerPolicy
	}
	if cfg.MaxConditionsPerPolicy > MaxConditionsPerPolicy {
		cfg.MaxConditionsPerPolicy = MaxConditionsPerPolicy
	}
	if cfg.MaxAttributeValues <= 0 {
		cfg.MaxAttributeValues = DefaultMaxAttributeValues
	}
	if cfg.MaxAttributeValues > MaxAttributeValues {
		cfg.MaxAttributeValues = MaxAttributeValues
	}
	if cfg.CompactBatch <= 0 {
		cfg.CompactBatch = DefaultCompactBatch
	}
	if cfg.CompactBatch > MaxCompactBatch {
		cfg.CompactBatch = MaxCompactBatch
	}
	return cfg
}

// validatePolicyConfig reports whether a configuration is inside the hard
// bounds.
func validatePolicyConfig(cfg Config) error {
	if cfg.MaxPolicies < 1 || cfg.MaxPolicies > MaxPolicies {
		return ErrBadConfig
	}
	if cfg.MaxConditionsPerPolicy < 1 || cfg.MaxConditionsPerPolicy > MaxConditionsPerPolicy {
		return ErrBadConfig
	}
	if cfg.MaxAttributeValues < 1 || cfg.MaxAttributeValues > MaxAttributeValues {
		return ErrBadConfig
	}
	if cfg.CompactBatch < 1 || cfg.CompactBatch > MaxCompactBatch {
		return ErrBadConfig
	}
	return nil
}
