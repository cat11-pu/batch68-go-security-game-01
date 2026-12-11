package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the directory merger.
var (
	ErrInvalidArgument  = errors.New("invalid argument")
	ErrSourceUnknown    = errors.New("source not attached")
	ErrSourceExists     = errors.New("source already attached")
	ErrSourceCap        = errors.New("source capacity exhausted")
	ErrMappingUnknown   = errors.New("mapping rule not registered")
	ErrMappingExists    = errors.New("mapping rule already registered")
	ErrMappingConflict  = errors.New("mapping rule conflicts with an existing rule")
	ErrMappingCap       = errors.New("mapping rule capacity exhausted")
	ErrBatchRollback    = errors.New("batch watermark does not advance")
	ErrGroupUnknown     = errors.New("group not merged")
	ErrGroupStale       = errors.New("group version vector is not newer")
	ErrGroupCap         = errors.New("group capacity exhausted")
	ErrConflictUnknown  = errors.New("conflict not found")
	ErrConflictResolved = errors.New("conflict already resolved")
	ErrConflictCap      = errors.New("conflict capacity exhausted")
	ErrBadJournal       = errors.New("malformed journal")
)

// Source, group and conflict states kept by the merger.
const (
	SourceActive     = "active"
	GroupMerged      = "merged"
	GroupConflicted  = "conflicted"
	ConflictPending  = "pending"
	ConflictResolved = "resolved"
	ResolutionKeep   = "keep"
	ResolutionDrop   = "drop"

	conflictActionAdd    = "add"
	conflictActionRemove = "remove"
)

// MergeLimits bounds one directory merger. MaxConflicts counts pending
// conflicts across all groups.
type MergeLimits struct {
	MaxSources   int
	MaxMappings  int
	MaxGroups    int
	MaxConflicts int
}

// SourceView is the externally visible state of one directory source.
// Watermark is the highest batch watermark accepted from the source.
type SourceView struct {
	Source    string
	Watermark int64
	Batches   int
	State     string
}

// MappingRule maps one source attribute onto one canonical target attribute.
// Lower priority numbers win when two rules feed the same target.
type MappingRule struct {
	RuleID   string
	Source   string
	From     string
	To       string
	Priority int
}

// MappingView is the externally visible state of one mapping rule.
type MappingView struct {
	RuleID   string
	Source   string
	From     string
	To       string
	Priority int
}

// Projection is the outcome of mapping one source record. Compared is the
// number of mapping rules examined and Applied the number of target values
// produced.
type Projection struct {
	Source   string
	Values   map[string]string
	Applied  int
	Compared int
}

// MemberOp is one membership change carried by a group batch.
type MemberOp struct {
	Member string
	Remove bool
}

// GroupBatch is one ordered batch of membership changes from one source. The
// version vector is compared with the group's current vector.
type GroupBatch struct {
	Source    string
	GroupID   string
	Watermark int64
	Vector    map[string]uint64
	Ops       []MemberOp
}

// GroupView is the externally visible state of one merged group. Conflicts is
// the number of pending conflicts and Revision the number of accepted batches.
type GroupView struct {
	GroupID   string
	Members   int
	Conflicts int
	Revision  int64
	State     string
}

// ConflictView is one membership conflict produced by concurrent version
// vectors. The divergent operation is parked until the conflict is resolved.
type ConflictView struct {
	ConflictID string
	GroupID    string
	Member     string
	Source     string
	Action     string
	State      string
	Resolution string
}

// MergeStats counts the activity of one merger.
type MergeStats struct {
	Sources     int
	Mappings    int
	Groups      int
	Conflicts   int
	Batches     int
	Projections int
	Rejections  int
	Resolutions int
	Compared    int
}

// sourceEntry is one attached directory source.
type sourceEntry struct {
	view    SourceView
	batches int
}

// mappingEntry is one registered mapping rule.
type mappingEntry struct {
	view MappingView
}

// groupEntry is one merged group and its membership set.
type groupEntry struct {
	view    GroupView
	members map[string]bool
	vector  map[string]uint64
}

// conflictEntry is one parked membership conflict.
type conflictEntry struct {
	view ConflictView
}

// mappingIndexKey indexes rules by their source and source attribute so a
// projection only examines rules attached to attributes present in the record.
type mappingIndexKey struct {
	Source string
	From   string
}

// mappingPriorityKey is the uniqueness key for one source attribute at one
// priority: it may resolve to exactly one canonical target attribute.
type mappingPriorityKey struct {
	Source   string
	From     string
	Priority int
}

// vectorRelation classifies one incoming version vector against the group's
// current vector under component-wise comparison.
type vectorRelation int

const (
	vectorEqual vectorRelation = iota
	vectorIncomingDominates
	vectorCurrentDominates
	vectorConcurrent
)

// DirectoryMerger merges group membership from several directory sources. Each
// source carries a monotonic watermark and each group carries a version vector;
// concurrent vectors park divergent member operations as conflicts.
type DirectoryMerger struct {
	cfg             MergeLimits
	mu              sync.Mutex
	seq             uint64
	sources         map[string]*sourceEntry
	mappings        map[string]*mappingEntry
	mappingIndex    map[mappingIndexKey][]*mappingEntry
	mappingPriority map[mappingPriorityKey]string
	groups          map[string]*groupEntry
	conflicts       map[string]*conflictEntry
	stats           MergeStats
}

// NewDirectoryMerger builds an empty merger with the given bounds.
func NewDirectoryMerger(limits MergeLimits) *DirectoryMerger {
	return &DirectoryMerger{
		cfg:             limits,
		sources:         make(map[string]*sourceEntry),
		mappings:        make(map[string]*mappingEntry),
		mappingIndex:    make(map[mappingIndexKey][]*mappingEntry),
		mappingPriority: make(map[mappingPriorityKey]string),
		groups:          make(map[string]*groupEntry),
		conflicts:       make(map[string]*conflictEntry),
	}
}

// ApplyLimits replaces the bounds of the merger.
func (m *DirectoryMerger) ApplyLimits(limits MergeLimits) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !validMergeLimits(limits) {
		return ErrInvalidArgument
	}
	m.cfg = limits
	return nil
}

// Limits returns the bounds the merger was built with.
func (m *DirectoryMerger) Limits() MergeLimits {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

// AttachSource starts accepting batches from one directory source.
func (m *DirectoryMerger) AttachSource(source string) (SourceView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if source == "" {
		return SourceView{}, ErrInvalidArgument
	}
	if _, exists := m.sources[source]; exists {
		return SourceView{}, ErrSourceExists
	}
	if len(m.sources) >= m.cfg.MaxSources {
		return SourceView{}, ErrSourceCap
	}
	view := SourceView{Source: source, Watermark: 0, Batches: 0, State: SourceActive}
	m.sources[source] = &sourceEntry{view: view}
	return view, nil
}

// DetachSource removes one source and frees its capacity. Its mapping rules
// belong to the source and are removed with it so the rule ledger stays
// referentially intact.
func (m *DirectoryMerger) DetachSource(source string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.sources[source]; !ok {
		return ErrSourceUnknown
	}
	for ruleID, rule := range m.mappings {
		if rule.view.Source == source {
			m.deleteMappingLocked(ruleID)
		}
	}
	delete(m.sources, source)
	return nil
}

// SourceAt returns the public view of one attached source.
func (m *DirectoryMerger) SourceAt(source string) (SourceView, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	src, ok := m.sources[source]
	if !ok {
		return SourceView{}, false
	}
	return src.view, true
}

// AddMapping registers one attribute mapping rule.
func (m *DirectoryMerger) AddMapping(rule MappingRule) (MappingView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rule.RuleID == "" || rule.Source == "" || rule.From == "" || rule.To == "" || rule.Priority <= 0 {
		return MappingView{}, ErrInvalidArgument
	}
	if _, ok := m.sources[rule.Source]; !ok {
		return MappingView{}, ErrSourceUnknown
	}
	if _, exists := m.mappings[rule.RuleID]; exists {
		return MappingView{}, ErrMappingExists
	}
	priorityKey := mappingPriorityKey{Source: rule.Source, From: rule.From, Priority: rule.Priority}
	if target, exists := m.mappingPriority[priorityKey]; exists {
		if target == rule.To {
			return MappingView{}, ErrMappingExists
		}
		return MappingView{}, ErrMappingConflict
	}
	if len(m.mappings) >= m.cfg.MaxMappings {
		return MappingView{}, ErrMappingCap
	}
	view := MappingView{
		RuleID:   rule.RuleID,
		Source:   rule.Source,
		From:     rule.From,
		To:       rule.To,
		Priority: rule.Priority,
	}
	entry := &mappingEntry{view: view}
	m.mappings[rule.RuleID] = entry
	key := mappingIndexKey{Source: rule.Source, From: rule.From}
	bucket := append(m.mappingIndex[key], entry)
	sortMappingBucket(bucket)
	m.mappingIndex[key] = bucket
	m.mappingPriority[priorityKey] = rule.To
	return view, nil
}

// RemoveMapping removes one attribute mapping rule.
func (m *DirectoryMerger) RemoveMapping(ruleID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.mappings[ruleID]; !ok {
		return ErrMappingUnknown
	}
	m.deleteMappingLocked(ruleID)
	return nil
}

// MappingAt returns one mapping rule.
func (m *DirectoryMerger) MappingAt(ruleID string) (MappingView, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rule, ok := m.mappings[ruleID]
	if !ok {
		return MappingView{}, false
	}
	return rule.view, true
}

// ProjectRecord maps one source record onto canonical target attributes.
func (m *DirectoryMerger) ProjectRecord(source string, attrs map[string]string) (Projection, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.sources[source]; !ok {
		return Projection{}, ErrSourceUnknown
	}
	m.stats.Projections++

	type winner struct {
		value    string
		priority int
		ruleID   string
	}
	winners := make(map[string]winner)
	compared := 0
	for from, value := range attrs {
		bucket := m.mappingIndex[mappingIndexKey{Source: source, From: from}]
		for _, rule := range bucket {
			compared++
			view := rule.view
			current, exists := winners[view.To]
			if !exists || view.Priority < current.priority ||
				(view.Priority == current.priority && view.RuleID < current.ruleID) {
				winners[view.To] = winner{
					value:    value,
					priority: view.Priority,
					ruleID:   view.RuleID,
				}
			}
		}
	}
	values := make(map[string]string, len(winners))
	for target, choice := range winners {
		values[target] = choice.value
	}
	m.stats.Compared += compared
	return Projection{Source: source, Values: values, Applied: len(values), Compared: compared}, nil
}

// ApplyGroupBatch merges one batch of group membership changes.
func (m *DirectoryMerger) ApplyGroupBatch(batch GroupBatch) (GroupView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if batch.Source == "" || batch.GroupID == "" || len(batch.Vector) == 0 {
		m.stats.Rejections++
		return GroupView{}, ErrInvalidArgument
	}
	seenMembers := make(map[string]struct{}, len(batch.Ops))
	for _, op := range batch.Ops {
		if op.Member == "" {
			m.stats.Rejections++
			return GroupView{}, ErrInvalidArgument
		}
		if _, duplicated := seenMembers[op.Member]; duplicated {
			m.stats.Rejections++
			return GroupView{}, ErrInvalidArgument
		}
		seenMembers[op.Member] = struct{}{}
	}

	src, ok := m.sources[batch.Source]
	if !ok {
		m.stats.Rejections++
		return GroupView{}, ErrSourceUnknown
	}

	// The source watermark is the first accounting gate: a batch must be
	// strictly newer than every accepted batch from this source, and a
	// rejected batch never moves the watermark.
	if batch.Watermark <= src.view.Watermark {
		m.stats.Rejections++
		return GroupView{}, ErrBatchRollback
	}

	group, exists := m.groups[batch.GroupID]
	if !exists {
		if len(m.groups) >= m.cfg.MaxGroups {
			m.stats.Rejections++
			return GroupView{}, ErrGroupCap
		}
		group = &groupEntry{
			view:    GroupView{GroupID: batch.GroupID, Revision: 1},
			members: make(map[string]bool),
			vector:  cloneVector(batch.Vector),
		}
		for _, op := range batch.Ops {
			applyMemberOp(group.members, op)
		}
		m.groups[batch.GroupID] = group
		m.advanceSourceLocked(src, batch.Watermark)
		m.stats.Batches++
		return m.groupViewLocked(group), nil
	}

	switch compareVectors(batch.Vector, group.vector) {
	case vectorEqual, vectorCurrentDominates:
		// Equal and dominated vectors are both stale: the group already holds
		// a strictly newer version fact.
		m.stats.Rejections++
		return GroupView{}, ErrGroupStale
	case vectorIncomingDominates:
		// Strictly newer vector: the incoming vector is the new whole fact.
		group.vector = cloneVector(batch.Vector)
		for _, op := range batch.Ops {
			applyMemberOp(group.members, op)
		}
		group.view.Revision++
		m.advanceSourceLocked(src, batch.Watermark)
		m.stats.Batches++
		return m.groupViewLocked(group), nil
	case vectorConcurrent:
		pending := m.pendingConflictsLocked()
		if pending+len(batch.Ops) > m.cfg.MaxConflicts {
			// Atomic rejection: no conflict, member, vector or watermark
			// state may change when the conflict ledger is full.
			m.stats.Rejections++
			return GroupView{}, ErrConflictCap
		}
		// Incomparable vectors diverge: park every member operation for
		// explicit adjudication instead of rewriting the membership set.
		for _, op := range batch.Ops {
			action := conflictActionAdd
			if op.Remove {
				action = conflictActionRemove
			}
			conflictID := m.nextConflictIDLocked()
			m.conflicts[conflictID] = &conflictEntry{view: ConflictView{
				ConflictID: conflictID,
				GroupID:    batch.GroupID,
				Member:     op.Member,
				Source:     batch.Source,
				Action:     action,
				State:      ConflictPending,
			}}
		}
		// The incoming vector does not dominate the group fact, so the group
		// vector stays at the last dominating version; the divergence is held
		// in the conflict ledger until adjudication.
		group.view.Revision++
		m.advanceSourceLocked(src, batch.Watermark)
		m.stats.Batches++
		return m.groupViewLocked(group), nil
	}
	return GroupView{}, ErrInvalidArgument
}

// GroupAt returns the public view of one merged group.
func (m *DirectoryMerger) GroupAt(groupID string) (GroupView, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	group, ok := m.groups[groupID]
	if !ok {
		return GroupView{}, false
	}
	return m.groupViewLocked(group), true
}

// MembersOf lists the members of one group in ascending order.
func (m *DirectoryMerger) MembersOf(groupID string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	group, ok := m.groups[groupID]
	if !ok {
		return nil, ErrGroupUnknown
	}
	members := make([]string, 0, len(group.members))
	for member := range group.members {
		members = append(members, member)
	}
	sort.Strings(members)
	return members, nil
}

// ConflictAt returns one membership conflict.
func (m *DirectoryMerger) ConflictAt(conflictID string) (ConflictView, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	conflict, ok := m.conflicts[conflictID]
	if !ok {
		return ConflictView{}, false
	}
	return conflict.view, true
}

// ResolveConflict adjudicates one pending conflict with keep or drop.
func (m *DirectoryMerger) ResolveConflict(conflictID, resolution string) (ConflictView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if resolution != ResolutionKeep && resolution != ResolutionDrop {
		return ConflictView{}, ErrInvalidArgument
	}
	conflict, ok := m.conflicts[conflictID]
	if !ok {
		return ConflictView{}, ErrConflictUnknown
	}
	if conflict.view.State == ConflictResolved {
		return ConflictView{}, ErrConflictResolved
	}
	group, ok := m.groups[conflict.view.GroupID]
	if !ok {
		return ConflictView{}, ErrGroupUnknown
	}

	conflict.view.State = ConflictResolved
	conflict.view.Resolution = resolution
	if resolution == ResolutionKeep {
		group.members[conflict.view.Member] = true
	} else {
		delete(group.members, conflict.view.Member)
	}
	m.stats.Resolutions++
	return conflict.view, nil
}

// Watermark reports the highest batch watermark accepted from one source.
func (m *DirectoryMerger) Watermark(source string) (int64, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	src, ok := m.sources[source]
	if !ok {
		return 0, false
	}
	return src.view.Watermark, true
}

// ConflictsOf lists every conflict recorded for one group in identifier order.
func (m *DirectoryMerger) ConflictsOf(groupID string) []ConflictView {
	m.mu.Lock()
	defer m.mu.Unlock()
	ids := make([]string, 0)
	for id, conflict := range m.conflicts {
		if conflict.view.GroupID == groupID {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	views := make([]ConflictView, 0, len(ids))
	for _, id := range ids {
		views = append(views, m.conflicts[id].view)
	}
	return views
}

// ConflictCount reports how many conflicts are still pending.
func (m *DirectoryMerger) ConflictCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pendingConflictsLocked()
}

// ExportJournal exports sources, watermarks, mappings, groups, version vectors,
// conflicts and counters as an opaque byte string.
func (m *DirectoryMerger) ExportJournal() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	journal := mergeJournal{
		Limits:    m.cfg,
		Seq:       m.seq,
		Sources:   make([]SourceView, 0, len(m.sources)),
		Mappings:  make([]MappingView, 0, len(m.mappings)),
		Groups:    make([]GroupView, 0, len(m.groups)),
		Vectors:   make([]groupVector, 0, len(m.groups)),
		Members:   make([]groupMembers, 0, len(m.groups)),
		Conflicts: make([]ConflictView, 0, len(m.conflicts)),
		Stats:     m.stats,
	}

	sourceNames := sortedMapKeys(m.sources)
	for _, name := range sourceNames {
		journal.Sources = append(journal.Sources, m.sources[name].view)
	}
	ruleIDs := sortedMapKeys(m.mappings)
	for _, id := range ruleIDs {
		journal.Mappings = append(journal.Mappings, m.mappings[id].view)
	}
	groupIDs := sortedMapKeys(m.groups)
	for _, groupID := range groupIDs {
		group := m.groups[groupID]
		journal.Groups = append(journal.Groups, m.groupViewLocked(group))
		journal.Vectors = append(journal.Vectors, groupVector{
			GroupID: groupID,
			Vector:  cloneVector(group.vector),
		})
		members := make([]string, 0, len(group.members))
		for member := range group.members {
			members = append(members, member)
		}
		sort.Strings(members)
		journal.Members = append(journal.Members, groupMembers{GroupID: groupID, Members: members})
	}
	conflictIDs := sortedMapKeys(m.conflicts)
	for _, id := range conflictIDs {
		journal.Conflicts = append(journal.Conflicts, m.conflicts[id].view)
	}
	journal.Stats.Sources = len(m.sources)
	journal.Stats.Mappings = len(m.mappings)
	journal.Stats.Groups = len(m.groups)
	journal.Stats.Conflicts = m.pendingConflictsLocked()

	return marshalMergeJournal(journal)
}

// LoadJournal replaces the whole merger state with a journal after validating
// the complete payload. A malformed journal leaves the state untouched.
func (m *DirectoryMerger) LoadJournal(data []byte) error {
	if len(data) == 0 {
		return ErrBadJournal
	}
	var journal mergeJournal
	if err := json.Unmarshal(data, &journal); err != nil {
		return ErrBadJournal
	}
	if err := validateMergeJournal(journal); err != nil {
		return ErrBadJournal
	}

	restored := newJournalMerger(journal)

	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg = restored.cfg
	m.seq = restored.seq
	m.sources = restored.sources
	m.mappings = restored.mappings
	m.mappingIndex = restored.mappingIndex
	m.groups = restored.groups
	m.conflicts = restored.conflicts
	m.stats = restored.stats
	return nil
}

// Stats reports the counters of the merger.
func (m *DirectoryMerger) Stats() MergeStats {
	m.mu.Lock()
	defer m.mu.Unlock()
	stats := m.stats
	stats.Sources = len(m.sources)
	stats.Mappings = len(m.mappings)
	stats.Groups = len(m.groups)
	stats.Conflicts = m.pendingConflictsLocked()
	return stats
}

// Sequence reports the next logical sequence number.
func (m *DirectoryMerger) Sequence() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.seq
}

// applyMemberOp mutates one membership set according to one operation.
func applyMemberOp(members map[string]bool, op MemberOp) {
	if op.Remove {
		delete(members, op.Member)
		return
	}
	members[op.Member] = true
}

// cloneVector returns an independent copy of a version vector.
func cloneVector(vector map[string]uint64) map[string]uint64 {
	cloned := make(map[string]uint64, len(vector))
	for source, version := range vector {
		cloned[source] = version
	}
	return cloned
}

// compareVectors performs component-wise version-vector comparison.
func compareVectors(incoming, current map[string]uint64) vectorRelation {
	incomingGreater := false
	currentGreater := false
	for source, incomingVersion := range incoming {
		currentVersion := current[source]
		switch {
		case incomingVersion > currentVersion:
			incomingGreater = true
		case incomingVersion < currentVersion:
			currentGreater = true
		}
	}
	for source, currentVersion := range current {
		if _, present := incoming[source]; !present && currentVersion > 0 {
			currentGreater = true
		}
	}
	switch {
	case incomingGreater && !currentGreater:
		return vectorIncomingDominates
	case currentGreater && !incomingGreater:
		return vectorCurrentDominates
	case incomingGreater && currentGreater:
		return vectorConcurrent
	default:
		return vectorEqual
	}
}

// sortMappingBucket orders rules by ascending priority and then rule id so
// projection winner selection is deterministic and the best rule is first.
func sortMappingBucket(bucket []*mappingEntry) {
	sort.SliceStable(bucket, func(i, j int) bool {
		left := bucket[i].view
		right := bucket[j].view
		if left.Priority != right.Priority {
			return left.Priority < right.Priority
		}
		return left.RuleID < right.RuleID
	})
}

// removeMappingIndexLocked drops one rule from its source/attribute bucket and
// removes empty buckets. The caller holds m.mu.
func (m *DirectoryMerger) removeMappingIndexLocked(rule *mappingEntry) {
	key := mappingIndexKey{Source: rule.view.Source, From: rule.view.From}
	bucket := m.mappingIndex[key]
	kept := bucket[:0]
	for _, candidate := range bucket {
		if candidate.view.RuleID != rule.view.RuleID {
			kept = append(kept, candidate)
		}
	}
	if len(kept) == 0 {
		delete(m.mappingIndex, key)
		return
	}
	sortMappingBucket(kept)
	m.mappingIndex[key] = kept
}

// deleteMappingLocked removes one rule from the rule table and every derived
// index. The caller holds m.mu.
func (m *DirectoryMerger) deleteMappingLocked(ruleID string) {
	rule := m.mappings[ruleID]
	if rule == nil {
		return
	}
	m.removeMappingIndexLocked(rule)
	delete(m.mappingPriority, mappingPriorityKey{
		Source:   rule.view.Source,
		From:     rule.view.From,
		Priority: rule.view.Priority,
	})
	delete(m.mappings, ruleID)
}

// advanceSourceLocked records one accepted batch watermark and batch count.
func (m *DirectoryMerger) advanceSourceLocked(src *sourceEntry, watermark int64) {
	src.view.Watermark = watermark
	src.view.Batches++
}

// nextConflictIDLocked allocates the next conflict identifier from the shared
// logical sequence.
func (m *DirectoryMerger) nextConflictIDLocked() string {
	m.seq++
	return fmt.Sprintf("conflict-%010d", m.seq)
}

// pendingConflictsLocked counts unresolved conflicts across every group.
func (m *DirectoryMerger) pendingConflictsLocked() int {
	pending := 0
	for _, conflict := range m.conflicts {
		if conflict.view.State == ConflictPending {
			pending++
		}
	}
	return pending
}

// pendingForGroupLocked counts unresolved conflicts of one group.
func (m *DirectoryMerger) pendingForGroupLocked(groupID string) int {
	pending := 0
	for _, conflict := range m.conflicts {
		if conflict.view.GroupID == groupID && conflict.view.State == ConflictPending {
			pending++
		}
	}
	return pending
}

// groupViewLocked builds the authoritative public view of a group.
func (m *DirectoryMerger) groupViewLocked(group *groupEntry) GroupView {
	view := group.view
	view.Members = len(group.members)
	view.Conflicts = m.pendingForGroupLocked(group.view.GroupID)
	if view.Conflicts > 0 {
		view.State = GroupConflicted
	} else {
		view.State = GroupMerged
	}
	return view
}

// sortedMapKeys returns the sorted keys of a generic string-keyed map via the
// small adapter helpers below.
func sortedMapKeys[T any](input map[string]T) []string {
	keys := make([]string, 0, len(input))
	for key := range input {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// newJournalMerger rebuilds a fully populated merger from a validated journal.
func newJournalMerger(journal mergeJournal) *DirectoryMerger {
	restored := NewDirectoryMerger(journal.Limits)
	restored.seq = journal.Seq
	for _, source := range journal.Sources {
		view := source
		restored.sources[source.Source] = &sourceEntry{view: view}
	}
	for _, rule := range journal.Mappings {
		view := rule
		entry := &mappingEntry{view: view}
		restored.mappings[rule.RuleID] = entry
		key := mappingIndexKey{Source: rule.Source, From: rule.From}
		restored.mappingIndex[key] = append(restored.mappingIndex[key], entry)
		restored.mappingPriority[mappingPriorityKey{
			Source:   rule.Source,
			From:     rule.From,
			Priority: rule.Priority,
		}] = rule.To
	}
	for key, bucket := range restored.mappingIndex {
		sortMappingBucket(bucket)
		restored.mappingIndex[key] = bucket
	}
	for _, group := range journal.Groups {
		view := group
		restored.groups[group.GroupID] = &groupEntry{
			view:    view,
			members: make(map[string]bool),
			vector:  make(map[string]uint64),
		}
	}
	for _, vector := range journal.Vectors {
		if group, ok := restored.groups[vector.GroupID]; ok {
			group.vector = cloneVector(vector.Vector)
		}
	}
	for _, membership := range journal.Members {
		group, ok := restored.groups[membership.GroupID]
		if !ok {
			continue
		}
		for _, member := range membership.Members {
			group.members[member] = true
		}
	}
	for _, conflict := range journal.Conflicts {
		view := conflict
		restored.conflicts[conflict.ConflictID] = &conflictEntry{view: view}
	}
	restored.stats = journal.Stats
	restored.stats.Sources = len(restored.sources)
	restored.stats.Mappings = len(restored.mappings)
	restored.stats.Groups = len(restored.groups)
	restored.stats.Conflicts = restored.pendingConflictsLocked()
	return restored
}

// validateMergeJournal checks the complete payload for structural and
// referential integrity before any live state is replaced.
func validateMergeJournal(journal mergeJournal) error {
	if !validMergeLimits(journal.Limits) {
		return errors.New("invalid limits")
	}
	if len(journal.Sources) > journal.Limits.MaxSources ||
		len(journal.Mappings) > journal.Limits.MaxMappings ||
		len(journal.Groups) > journal.Limits.MaxGroups {
		return errors.New("capacity exceeded")
	}

	sources := make(map[string]SourceView, len(journal.Sources))
	for _, source := range journal.Sources {
		if source.Source == "" || source.State != SourceActive ||
			source.Watermark < 0 || source.Batches < 0 {
			return errors.New("bad source")
		}
		if _, exists := sources[source.Source]; exists {
			return errors.New("duplicate source")
		}
		sources[source.Source] = source
	}

	ruleIDs := make(map[string]struct{}, len(journal.Mappings))
	mappingTuples := make(map[mappingIndexKey]map[string]struct{}, len(journal.Mappings))
	priorityTargets := make(map[string]string)
	for _, rule := range journal.Mappings {
		if rule.RuleID == "" || rule.Source == "" || rule.From == "" || rule.To == "" || rule.Priority <= 0 {
			return errors.New("bad mapping")
		}
		if _, ok := sources[rule.Source]; !ok {
			return errors.New("mapping source missing")
		}
		if _, exists := ruleIDs[rule.RuleID]; exists {
			return errors.New("duplicate rule id")
		}
		ruleIDs[rule.RuleID] = struct{}{}
		key := mappingIndexKey{Source: rule.Source, From: rule.From}
		if mappingTuples[key] == nil {
			mappingTuples[key] = make(map[string]struct{})
		}
		tuple := fmt.Sprintf("%s\x00%d", rule.To, rule.Priority)
		if _, exists := mappingTuples[key][tuple]; exists {
			return errors.New("duplicate mapping")
		}
		mappingTuples[key][tuple] = struct{}{}
		priorityKey := fmt.Sprintf("%s\x00%s\x00%d", rule.Source, rule.From, rule.Priority)
		if target, exists := priorityTargets[priorityKey]; exists && target != rule.To {
			return errors.New("mapping priority conflict")
		}
		priorityTargets[priorityKey] = rule.To
	}

	groups := make(map[string]GroupView, len(journal.Groups))
	for _, group := range journal.Groups {
		if group.GroupID == "" || group.Revision <= 0 {
			return errors.New("bad group")
		}
		if group.State != GroupMerged && group.State != GroupConflicted {
			return errors.New("bad group state")
		}
		if group.Members < 0 || group.Conflicts < 0 {
			return errors.New("bad group counts")
		}
		if _, exists := groups[group.GroupID]; exists {
			return errors.New("duplicate group")
		}
		groups[group.GroupID] = group
	}

	vectors := make(map[string]map[string]uint64, len(journal.Vectors))
	for _, vector := range journal.Vectors {
		if vector.GroupID == "" || len(vector.Vector) == 0 {
			return errors.New("bad vector")
		}
		if _, exists := groups[vector.GroupID]; !exists {
			return errors.New("vector group missing")
		}
		if _, exists := vectors[vector.GroupID]; exists {
			return errors.New("duplicate vector")
		}
		for source := range vector.Vector {
			if source == "" {
				return errors.New("bad vector component")
			}
		}
		vectors[vector.GroupID] = vector.Vector
	}

	memberships := make(map[string][]string, len(journal.Members))
	for _, membership := range journal.Members {
		if membership.GroupID == "" {
			return errors.New("bad membership")
		}
		if _, exists := groups[membership.GroupID]; !exists {
			return errors.New("membership group missing")
		}
		if _, exists := memberships[membership.GroupID]; exists {
			return errors.New("duplicate membership")
		}
		memberSeen := make(map[string]struct{}, len(membership.Members))
		for _, member := range membership.Members {
			if member == "" {
				return errors.New("bad member")
			}
			if _, exists := memberSeen[member]; exists {
				return errors.New("duplicate member")
			}
			memberSeen[member] = struct{}{}
		}
		memberships[membership.GroupID] = membership.Members
	}

	conflictIDs := make(map[string]struct{}, len(journal.Conflicts))
	pendingByGroup := make(map[string]int)
	pendingTotal := 0
	for _, conflict := range journal.Conflicts {
		if conflict.ConflictID == "" || conflict.GroupID == "" || conflict.Member == "" || conflict.Source == "" {
			return errors.New("bad conflict")
		}
		if _, ok := groups[conflict.GroupID]; !ok {
			return errors.New("conflict group missing")
		}
		if conflict.Action != conflictActionAdd && conflict.Action != conflictActionRemove {
			return errors.New("bad conflict action")
		}
		if conflict.State != ConflictPending && conflict.State != ConflictResolved {
			return errors.New("bad conflict state")
		}
		if _, exists := conflictIDs[conflict.ConflictID]; exists {
			return errors.New("duplicate conflict")
		}
		conflictIDs[conflict.ConflictID] = struct{}{}
		switch conflict.State {
		case ConflictPending:
			if conflict.Resolution != "" {
				return errors.New("pending conflict carries resolution")
			}
			pendingByGroup[conflict.GroupID]++
			pendingTotal++
		case ConflictResolved:
			if conflict.Resolution != ResolutionKeep && conflict.Resolution != ResolutionDrop {
				return errors.New("resolved conflict has bad resolution")
			}
		}
	}
	if pendingTotal > journal.Limits.MaxConflicts {
		return errors.New("conflict capacity exceeded")
	}

	for groupID, group := range groups {
		vector, hasVector := vectors[groupID]
		members, hasMembers := memberships[groupID]
		if !hasVector || !hasMembers {
			return errors.New("group ledger incomplete")
		}
		_ = vector
		if group.Members != len(members) {
			return errors.New("member count mismatch")
		}
		if group.Conflicts != pendingByGroup[groupID] {
			return errors.New("conflict count mismatch")
		}
		expectedState := GroupMerged
		if pendingByGroup[groupID] > 0 {
			expectedState = GroupConflicted
		}
		if group.State != expectedState {
			return errors.New("group state mismatch")
		}
	}
	for groupID := range vectors {
		if _, ok := groups[groupID]; !ok {
			return errors.New("orphan vector")
		}
	}
	for groupID := range memberships {
		if _, ok := groups[groupID]; !ok {
			return errors.New("orphan membership")
		}
	}
	return nil
}

// mergeJournal is the internal form sealed inside the opaque journal envelope.
// It carries per-source watermarks, group version vectors, parked conflicts and
// counters so a restored merger resumes at the same accounting point.
type mergeJournal struct {
	Limits    MergeLimits
	Seq       uint64
	Sources   []SourceView
	Mappings  []MappingView
	Groups    []GroupView
	Vectors   []groupVector
	Members   []groupMembers
	Conflicts []ConflictView
	Stats     MergeStats
}

// groupVector is the serialized version vector of one group.
type groupVector struct {
	GroupID string
	Vector  map[string]uint64
}

// groupMembers is the serialized membership set of one group.
type groupMembers struct {
	GroupID string
	Members []string
}

// marshalMergeJournal encodes the payload that ExportJournal seals into its
// opaque envelope.
func marshalMergeJournal(journal mergeJournal) ([]byte, error) {
	return json.Marshal(journal)
}

// validMergeLimits reports whether the bounds are usable.
func validMergeLimits(limits MergeLimits) bool {
	return limits.MaxSources > 0 &&
		limits.MaxMappings > 0 &&
		limits.MaxGroups > 0 &&
		limits.MaxConflicts > 0
}
