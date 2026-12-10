package task

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

func validPolicyIdentifier(id string) bool {
	if id == "" || len(id) > MaxPolicyIDBytes || !utf8.ValidString(id) {
		return false
	}
	if strings.ContainsAny(id, `/\`) {
		return false
	}
	for _, r := range id {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func validActionToken(action string, maxBytes int) bool {
	return action != "" && len(action) <= maxBytes && utf8.ValidString(action)
}

func validAttributeToken(value string, maxBytes int) bool {
	return value != "" && len(value) <= maxBytes && utf8.ValidString(value)
}

func validatePolicySpec(cfg Config, spec PolicySpec) ([]Condition, error) {
	if !validActionToken(spec.Action, MaxActionBytes) {
		return nil, ErrInvalidAction
	}

	total := len(spec.Subject) + len(spec.Resource)
	if total == 0 {
		return nil, ErrInvalidCondition
	}
	if total > cfg.MaxConditionsPerPolicy {
		return nil, ErrTooManyConditions
	}

	conditions := make([]Condition, 0, total)
	seenKeys := make(map[string]struct{}, total)
	for _, group := range [][]Condition{spec.Subject, spec.Resource} {
		for _, condition := range group {
			if !validAttributeToken(condition.Key, MaxAttributeKeyBytes) ||
				!validAttributeToken(condition.Value, MaxAttributeValueBytes) {
				return nil, ErrInvalidCondition
			}
			if _, duplicate := seenKeys[condition.Key]; duplicate {
				return nil, ErrInvalidCondition
			}
			seenKeys[condition.Key] = struct{}{}
			conditions = append(conditions, condition)
		}
	}
	return conditions, nil
}

func validateEvaluationAttributes(subject, resource map[string]string) error {
	if len(subject)+len(resource) > MaxEvalAttributes {
		return ErrInvalidAttributes
	}
	for key, value := range subject {
		if !validAttributeToken(key, MaxAttributeKeyBytes) ||
			!validAttributeToken(value, MaxAttributeValueBytes) {
			return ErrInvalidAttributes
		}
	}
	for key, value := range resource {
		if !validAttributeToken(key, MaxAttributeKeyBytes) ||
			!validAttributeToken(value, MaxAttributeValueBytes) {
			return ErrInvalidAttributes
		}
	}
	return nil
}

func cloneConditions(conditions []Condition) []Condition {
	if conditions == nil {
		return nil
	}
	cloned := make([]Condition, len(conditions))
	copy(cloned, conditions)
	return cloned
}

func clonePolicySpec(spec PolicySpec) PolicySpec {
	return PolicySpec{
		Action:   spec.Action,
		Subject:  cloneConditions(spec.Subject),
		Resource: cloneConditions(spec.Resource),
	}
}

func clonePolicyView(view PolicyView) PolicyView {
	view.Spec = clonePolicySpec(view.Spec)
	return view
}

func flattenConditions(spec PolicySpec) []Condition {
	conditions := make([]Condition, 0, len(spec.Subject)+len(spec.Resource))
	conditions = append(conditions, spec.Subject...)
	conditions = append(conditions, spec.Resource...)
	return conditions
}

func policyStamp(id string, entry *policyEntry) PolicyStamp {
	indexed := 0
	if !entry.view.Tombstoned {
		indexed = entry.indexed
	}
	return PolicyStamp{
		Policy:     id,
		Version:    entry.view.Version,
		Conditions: len(flattenConditions(entry.view.Spec)),
		Indexed:    indexed,
		Tombstoned: entry.view.Tombstoned,
	}
}

func addIndexReferences(index map[string]map[string][]string, policyID string, conditions []Condition) int {
	createdTerms := 0
	for _, condition := range conditions {
		values := index[condition.Key]
		if values == nil {
			values = make(map[string][]string)
			index[condition.Key] = values
		}
		refs := values[condition.Value]
		if refs == nil {
			values[condition.Value] = []string{policyID}
			createdTerms++
			continue
		}
		insertAt := sort.SearchStrings(refs, policyID)
		if insertAt == len(refs) || refs[insertAt] != policyID {
			refs = append(refs, "")
			copy(refs[insertAt+1:], refs[insertAt:])
			refs[insertAt] = policyID
			values[condition.Value] = refs
		}
	}
	return createdTerms
}

func removeIndexReferences(index map[string]map[string][]string, policyID string, conditions []Condition) int {
	removedTerms := 0
	for _, condition := range conditions {
		values := index[condition.Key]
		if values == nil {
			continue
		}
		refs := values[condition.Value]
		if refs == nil {
			continue
		}
		removeAt := sort.SearchStrings(refs, policyID)
		if removeAt >= len(refs) || refs[removeAt] != policyID {
			continue
		}
		refs = append(refs[:removeAt], refs[removeAt+1:]...)
		clear(refs[len(refs):cap(refs)])
		if len(refs) == 0 {
			delete(values, condition.Value)
			removedTerms++
		} else {
			values[condition.Value] = refs
		}
		if len(values) == 0 {
			delete(index, condition.Key)
		}
	}
	return removedTerms
}

func countNewIndexTerms(index map[string]map[string][]string, conditions []Condition) int {
	seen := make(map[[2]string]struct{}, len(conditions))
	newTerms := 0
	for _, condition := range conditions {
		term := [2]string{condition.Key, condition.Value}
		if _, ok := seen[term]; ok {
			continue
		}
		seen[term] = struct{}{}
		values := index[condition.Key]
		if values == nil || len(values[condition.Value]) == 0 {
			newTerms++
		}
	}
	return newTerms
}

func containsSortedPolicyID(postings []string, policyID string) bool {
	index := sort.SearchStrings(postings, policyID)
	return index < len(postings) && postings[index] == policyID
}

func policyMatches(spec PolicySpec, subject, resource map[string]string) bool {
	for _, condition := range spec.Subject {
		if subject[condition.Key] != condition.Value {
			return false
		}
	}
	for _, condition := range spec.Resource {
		if resource[condition.Key] != condition.Value {
			return false
		}
	}
	return true
}

func (s *PolicyStore) recordDecisionLocked(decision Decision) {
	s.stats.Evaluated++
	if decision.Allowed {
		s.stats.Allowed++
	} else {
		s.stats.Denied++
	}
}

func (s *PolicyStore) evaluateLocked(subject, resource map[string]string, action string, sequence uint64) Decision {
	termCount := len(subject) + len(resource)
	if termCount == 0 {
		return Decision{Evaluated: sequence}
	}

	postings := make([][]string, 0, termCount)
	var base []string
	for key, value := range subject {
		values, ok := s.attrs[key]
		if !ok {
			return Decision{Evaluated: sequence}
		}
		refs := values[value]
		if len(refs) == 0 {
			return Decision{Evaluated: sequence}
		}
		postings = append(postings, refs)
		if base == nil || len(refs) < len(base) {
			base = refs
		}
	}
	for key, value := range resource {
		values, ok := s.attrs[key]
		if !ok {
			return Decision{Evaluated: sequence}
		}
		refs := values[value]
		if len(refs) == 0 {
			return Decision{Evaluated: sequence}
		}
		postings = append(postings, refs)
		if base == nil || len(refs) < len(base) {
			base = refs
		}
	}

	candidates := 0
	var bestEntry *policyEntry
	bestID := ""
	for _, policyID := range base {
		intersection := true
		for _, refs := range postings {
			if !containsSortedPolicyID(refs, policyID) {
				intersection = false
				break
			}
		}
		if !intersection {
			continue
		}
		candidates++
		entry := s.policies[policyID]
		if entry == nil || entry.view.Tombstoned {
			continue
		}
		if entry.view.Spec.Action != action || !policyMatches(entry.view.Spec, subject, resource) {
			continue
		}
		if bestID == "" || policyID < bestID {
			bestID = policyID
			bestEntry = entry
		}
	}

	if bestEntry == nil {
		return Decision{Candidates: candidates, Evaluated: sequence}
	}
	return Decision{
		Allowed:    true,
		Policy:     bestID,
		Version:    bestEntry.view.Version,
		Candidates: candidates,
		Evaluated:  sequence,
	}
}

func (s *PolicyStore) liveReferenceCountLocked() int {
	total := 0
	for _, entry := range s.policies {
		if !entry.view.Tombstoned {
			total += entry.indexed
		}
	}
	return total
}

func buildIndexFromPolicies(policies map[string]*policyEntry) (map[string]map[string][]string, int, int) {
	index := make(map[string]map[string][]string)
	valueCount := 0
	referenceCount := 0
	for policyID, entry := range policies {
		if entry.view.Tombstoned {
			continue
		}
		conditions := flattenConditions(entry.view.Spec)
		referenceCount += len(conditions)
		valueCount += addIndexReferences(index, policyID, conditions)
	}
	return index, valueCount, referenceCount
}

func (s *PolicyStore) checkConsistencyLocked() error {
	liveCount := 0
	tombstoneCount := 0
	queued := make(map[string]struct{}, len(s.tombQueue))
	for _, id := range s.tombQueue {
		if _, duplicate := queued[id]; duplicate {
			return fmt.Errorf("%w: duplicate tombstone queue entry %q", ErrInconsistent, id)
		}
		queued[id] = struct{}{}
		entry, ok := s.policies[id]
		if !ok || !entry.view.Tombstoned {
			return fmt.Errorf("%w: tombstone queue entry %q is not retained", ErrInconsistent, id)
		}
	}

	for id, entry := range s.policies {
		if entry.view.Policy != id {
			return fmt.Errorf("%w: policy key %q does not match view %q", ErrInconsistent, id, entry.view.Policy)
		}
		if entry.view.Version == 0 {
			return fmt.Errorf("%w: policy %q has zero version", ErrInconsistent, id)
		}
		conditionCount := len(flattenConditions(entry.view.Spec))
		if entry.view.Tombstoned {
			tombstoneCount++
			if entry.indexed != 0 {
				return fmt.Errorf("%w: tombstone %q still reports %d references", ErrInconsistent, id, entry.indexed)
			}
			if _, ok := queued[id]; !ok {
				return fmt.Errorf("%w: tombstone %q missing from compaction queue", ErrInconsistent, id)
			}
		} else {
			liveCount++
			if entry.indexed != conditionCount {
				return fmt.Errorf("%w: policy %q reports %d indexed conditions but has %d", ErrInconsistent, id, entry.indexed, conditionCount)
			}
			if _, ok := queued[id]; ok {
				return fmt.Errorf("%w: live policy %q is in tombstone queue", ErrInconsistent, id)
			}
		}
	}

	if len(queued) != tombstoneCount {
		return fmt.Errorf("%w: tombstone queue has %d entries but table has %d tombstones", ErrInconsistent, len(queued), tombstoneCount)
	}
	if s.stats.Live != liveCount || s.stats.Tombstones != tombstoneCount {
		return fmt.Errorf("%w: gauge counters live=%d tombstones=%d; table live=%d tombstones=%d",
			ErrInconsistent, s.stats.Live, s.stats.Tombstones, liveCount, tombstoneCount)
	}

	expectedIndex, expectedValues, _ := buildIndexFromPolicies(s.policies)
	if !reflect.DeepEqual(s.attrs, expectedIndex) {
		return fmt.Errorf("%w: attribute index does not match live policies", ErrInconsistent)
	}
	if s.stats.Attributes != len(s.attrs) || s.stats.AttributeValues != expectedValues {
		return fmt.Errorf("%w: index counters keys=%d/%d values=%d/%d",
			ErrInconsistent, s.stats.Attributes, len(s.attrs), s.stats.AttributeValues, expectedValues)
	}
	if s.cfg.MaxPolicies < len(s.policies) || s.cfg.MaxAttributeValues < s.stats.AttributeValues {
		return fmt.Errorf("%w: configuration budget is below current usage", ErrInconsistent)
	}
	return nil
}
