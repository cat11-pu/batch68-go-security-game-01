package task

import (
	"bytes"
	"encoding/binary"
	"encoding/gob"
	"errors"
	"fmt"
	"hash/crc32"
	"sort"
	"sync"
)

// Errors reported while registering groups, synchronising memberships,
// honouring the link budget, retiring groups, sweeping retained groups and
// restoring a snapshot.
var (
	ErrInvalidGroupID   = errors.New("scim group sync: invalid group identifier")
	ErrInvalidMemberID  = errors.New("scim group sync: invalid member identifier")
	ErrInvalidName      = errors.New("scim group sync: invalid display name")
	ErrBadConfig        = errors.New("scim group sync: invalid configuration")
	ErrBudgetBelowUsage = errors.New("scim group sync: ceiling below current usage")
	ErrGroupExists      = errors.New("scim group sync: group already registered")
	ErrGroupUnknown     = errors.New("scim group sync: group unknown")
	ErrGroupInactive    = errors.New("scim group sync: group is deactivated")
	ErrGroupLimit       = errors.New("scim group sync: group limit reached")
	ErrLinkBudget       = errors.New("scim group sync: member link budget exhausted")
	ErrMemberExists     = errors.New("scim group sync: member already linked")
	ErrMemberMissing    = errors.New("scim group sync: member not linked")
	ErrDuplicateMember  = errors.New("scim group sync: duplicate member in snapshot")
	ErrStaleVersion     = errors.New("scim group sync: stale group version")
	ErrBadSnapshot      = errors.New("scim group sync: malformed snapshot")
)

// Group states kept by the index.
const (
	GroupActive      = "active"
	GroupDeactivated = "deactivated"
)

// Identifier and configuration bounds of one index.
const (
	// MaxGroupIDBytes bounds a group identifier. An identifier is non-empty,
	// at most this many bytes and contains no whitespace or control bytes.
	MaxGroupIDBytes = 128

	// MaxMemberIDBytes bounds a member identifier the same way.
	MaxMemberIDBytes = 128

	// MaxDisplayNameBytes bounds a group display name. A display name is
	// non-empty, at most this many bytes and contains no control bytes; spaces
	// are allowed because it is meant to be read by people.
	MaxDisplayNameBytes = 256

	DefaultMaxGroups            = 50000
	MaxGroupsLimit              = 200000
	DefaultMaxPerGroup          = 4096
	MaxPerGroupLimit            = 65536
	DefaultMaxMemberLinks       = 200000
	MaxMemberLinksLimit         = 1000000
	DefaultRetentionGenerations = 2
	MaxRetentionGenerations     = 64
	DefaultSweepBudget          = 256
	MaxSweepBudget              = 4096
)

// Config bounds one group index. MaxGroups is the ceiling on registered
// groups, MaxPerGroup the ceiling on members of one group and MaxMemberLinks
// the ceiling on member links across every group. RetentionGenerations is how
// many generations a deactivated group is kept before a sweep may reclaim it.
// SweepBudget bounds how many group records one sweep pass inspects.
//
// A zero or negative value is replaced by the documented default by the
// constructor; the constructor clips a value above its hard bound, while
// Configure rejects such a value.
type Config struct {
	MaxGroups            int
	MaxPerGroup          int
	MaxMemberLinks       int
	RetentionGenerations uint64
	SweepBudget          int
}

// GroupRecord is the visible view of one registered group. Version starts at
// one and grows by one on every accepted membership or lifecycle change.
// Members is the number of member links currently grouped under it. Sequence
// is the position of the registration in the index-wide order. SyncedAt is
// zero until the first successful synchronisation.
type GroupRecord struct {
	GroupID     string
	DisplayName string
	State       string
	Version     uint32
	Members     int
	Sequence    uint64
	CreatedAt   int64
	SyncedAt    int64
}

// MemberRecord is one member link. Version is the group version at which the
// link was first written and AddedAt the logical instant of that write.
type MemberRecord struct {
	GroupID  string
	MemberID string
	Version  uint32
	AddedAt  int64
}

// SyncResult reports one accepted membership synchronisation. Version is the
// new group version, Members the member count afterwards and Sequence the
// index-wide position of the accepted sync.
type SyncResult struct {
	GroupID   string
	Version   uint32
	Added     int
	Removed   int
	Unchanged int
	Members   int
	Sequence  uint64
}

// IndexSummary aggregates the group index and the member index. Members counts
// distinct member identifiers; Links counts group-to-member links, so one
// member in two groups contributes two links.
type IndexSummary struct {
	Groups      int
	Members     int
	Links       int
	Active      int
	Deactivated int
	Generation  uint64
}

// SweepReport is the outcome of one bounded retention pass. Reclaimed counts
// deactivated groups released by this pass, Links the member links released
// with them and Retained the group count afterwards.
type SweepReport struct {
	Examined   int
	Reclaimed  int
	Links      int
	Retained   int
	BudgetLeft int
	Generation uint64
}

// Stats counts the activity of one group index. Rejected counts every
// mutating call that was refused, including validation, conflict, budget and
// stale-version refusals.
type Stats struct {
	Groups         int
	Members        int
	Links          int
	Registered     uint64
	Synced         uint64
	Dropped        uint64
	Added          uint64
	Removed        uint64
	Deactivated    uint64
	Reactivated    uint64
	Rejected       uint64
	Swept          uint64
	Reclaimed      int64
	ReclaimedLinks int64
	Generation     uint64
	Sequence       uint64
}

// groupEntry is one group plus its private retention marker and its member
// links. members is kept sorted by MemberID so lookups are binary searches and
// GroupMembers can return the stored order without a per-query sort.
type groupEntry struct {
	record   GroupRecord
	retireAt uint64
	members  []MemberRecord
}

// GroupSyncIndex couples a group catalogue with a member index over one shared
// sequence, one shared member-link budget and one shared generation. Every
// membership change is applied to the group record and the member index in the
// same step, and every sync must present the group version it observed.
//
// All state is guarded by one mutex. The critical section of each operation is
// bounded by the touched group and index structures: the version check, the
// sorted diff and the dual-index rewrite are one linearizable step, so
// concurrent syncs of the same group with the same observed version have
// exactly one winner while the losers receive ErrStaleVersion. Different
// groups only contend for the mutex for their own small work.
type GroupSyncIndex struct {
	mu         sync.Mutex
	cfg        Config
	generation uint64
	sequence   uint64
	groups     map[string]*groupEntry
	order      []string

	// Reverse member index, split by degree to keep the wide 200k-link case
	// dense: a member in exactly one group is stored as one string; members in
	// several groups use the small multi map.
	memberSingle map[string]string
	memberMulti  map[string][]string

	cursor    int
	lastSweep SweepReport
	stats     Stats
}

// NewGroupSyncIndex returns a ready index. A zero or out-of-range
// configuration is clipped to the documented defaults and hard bounds; the
// returned object is never nil. The index starts at generation one.
func NewGroupSyncIndex(cfg Config) *GroupSyncIndex {
	cfg = normalizeSyncConfig(cfg)
	return &GroupSyncIndex{
		cfg:          cfg,
		generation:   1,
		groups:       make(map[string]*groupEntry),
		memberSingle: make(map[string]string),
		memberMulti:  make(map[string][]string),
		stats:        Stats{Generation: 1},
	}
}

// Config returns the effective configuration of the index.
func (c *GroupSyncIndex) Config() Config {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// Configure validates cfg and replaces the bounds used by subsequent
// operations. Unlike the constructor it rejects a value outside the hard
// bounds with ErrBadConfig. A group ceiling or member-link ceiling below the
// current usage is rejected with ErrBudgetBelowUsage. Existing groups, links,
// the sequence, the generation and the counters are kept on success.
func (c *GroupSyncIndex) Configure(cfg Config) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := validateSyncConfig(cfg); err != nil {
		c.stats.Rejected++
		return err
	}
	if cfg.MaxGroups < len(c.groups) {
		c.stats.Rejected++
		return ErrBudgetBelowUsage
	}
	maxGroupMembers := 0
	for _, entry := range c.groups {
		if entry.record.Members > maxGroupMembers {
			maxGroupMembers = entry.record.Members
		}
	}
	if cfg.MaxPerGroup < maxGroupMembers || cfg.MaxMemberLinks < c.stats.Links {
		c.stats.Rejected++
		return ErrBudgetBelowUsage
	}
	c.cfg = cfg
	return nil
}

// Generation reports the current retention generation.
func (c *GroupSyncIndex) Generation() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.generation
}

// RotateGeneration advances the retention generation and returns the new
// value.
func (c *GroupSyncIndex) RotateGeneration() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.generation++
	c.stats.Generation = c.generation
	return c.generation
}

// RegisterGroup records one active group with version one at the logical
// instant at and the next index-wide sequence. An empty, over-long or
// whitespace-bearing identifier is rejected with ErrInvalidGroupID; an empty,
// over-long or control-bearing display name with ErrInvalidName; an already
// registered group with ErrGroupExists; a full catalogue with ErrGroupLimit.
func (c *GroupSyncIndex) RegisterGroup(groupID, displayName string, at int64) (GroupRecord, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !validSyncLabel(groupID, MaxGroupIDBytes) {
		c.stats.Rejected++
		return GroupRecord{}, ErrInvalidGroupID
	}
	if !validSyncName(displayName, MaxDisplayNameBytes) {
		c.stats.Rejected++
		return GroupRecord{}, ErrInvalidName
	}
	if _, exists := c.groups[groupID]; exists {
		c.stats.Rejected++
		return GroupRecord{}, ErrGroupExists
	}
	if len(c.groups) >= c.cfg.MaxGroups {
		c.stats.Rejected++
		return GroupRecord{}, ErrGroupLimit
	}

	c.sequence++
	record := GroupRecord{
		GroupID:     groupID,
		DisplayName: displayName,
		State:       GroupActive,
		Version:     1,
		Members:     0,
		Sequence:    c.sequence,
		CreatedAt:   at,
		SyncedAt:    0,
	}
	c.groups[groupID] = &groupEntry{record: record}
	c.order = append(c.order, groupID)
	c.stats.Registered++
	return record, nil
}

// DropGroup removes one group and every member link grouped under it and
// reports how many links were released. An unknown group is rejected with
// ErrGroupUnknown.
func (c *GroupSyncIndex) DropGroup(groupID string) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !validSyncLabel(groupID, MaxGroupIDBytes) {
		c.stats.Rejected++
		return 0, ErrInvalidGroupID
	}
	entry, ok := c.groups[groupID]
	if !ok {
		c.stats.Rejected++
		return 0, ErrGroupUnknown
	}

	released := c.releaseGroupLinksLocked(entry)
	delete(c.groups, groupID)
	c.removeOrderIDLocked(groupID)
	c.stats.Dropped++
	return released, nil
}

// SyncGroup replaces the membership of one group with the supplied member
// identifiers. The call is accepted only when expectVersion equals the current
// group version; otherwise it is rejected with ErrStaleVersion. The version
// check, the diff, the link rewrite, the member index update and the version
// increment must be one atomic step: when several callers race on the same
// group with the same expected version exactly one may succeed. An unknown
// group is rejected with ErrGroupUnknown; a deactivated group with
// ErrGroupInactive; duplicates inside the snapshot with ErrDuplicateMember; an
// invalid member with ErrInvalidMemberID; more members than MaxPerGroup with
// ErrGroupLimit; more links than MaxMemberLinks with ErrLinkBudget. Unchanged
// links keep their original member record.
func (c *GroupSyncIndex) SyncGroup(groupID string, expectVersion uint32, members []string, at int64) (SyncResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !validSyncLabel(groupID, MaxGroupIDBytes) {
		c.stats.Rejected++
		return SyncResult{}, ErrInvalidGroupID
	}
	entry, ok := c.groups[groupID]
	if !ok {
		c.stats.Rejected++
		return SyncResult{}, ErrGroupUnknown
	}
	if entry.record.State != GroupActive {
		c.stats.Rejected++
		return SyncResult{}, ErrGroupInactive
	}
	if expectVersion != entry.record.Version {
		c.stats.Rejected++
		return SyncResult{}, ErrStaleVersion
	}
	if err := validateMemberSnapshot(members); err != nil {
		c.stats.Rejected++
		return SyncResult{}, err
	}
	if len(members) > c.cfg.MaxPerGroup {
		c.stats.Rejected++
		return SyncResult{}, ErrGroupLimit
	}
	projectedLinks := c.stats.Links - len(entry.members) + len(members)
	if projectedLinks > c.cfg.MaxMemberLinks {
		c.stats.Rejected++
		return SyncResult{}, ErrLinkBudget
	}

	ordered := append([]string(nil), members...)
	sortStrings(ordered)

	newVersion := entry.record.Version + 1
	old := entry.members
	next := make([]MemberRecord, 0, len(ordered))
	added, removed, unchanged := 0, 0, 0
	oldIndex := 0

	for _, memberID := range ordered {
		for oldIndex < len(old) && old[oldIndex].MemberID < memberID {
			c.removeReverseLocked(old[oldIndex].MemberID, groupID)
			removed++
			c.stats.Links--
			oldIndex++
		}
		if oldIndex < len(old) && old[oldIndex].MemberID == memberID {
			next = append(next, old[oldIndex])
			unchanged++
			c.addReverseLocked(memberID, groupID)
			oldIndex++
			continue
		}
		next = append(next, MemberRecord{
			GroupID:  groupID,
			MemberID: memberID,
			Version:  newVersion,
			AddedAt:  at,
		})
		c.addReverseLocked(memberID, groupID)
		added++
		c.stats.Links++
	}
	for ; oldIndex < len(old); oldIndex++ {
		c.removeReverseLocked(old[oldIndex].MemberID, groupID)
		removed++
		c.stats.Links--
	}

	entry.members = next
	entry.record.Version = newVersion
	entry.record.Members = len(next)
	entry.record.SyncedAt = at
	c.sequence++
	c.stats.Synced++
	c.stats.Added += uint64(added)
	c.stats.Removed += uint64(removed)

	return SyncResult{
		GroupID:   groupID,
		Version:   newVersion,
		Added:     added,
		Removed:   removed,
		Unchanged: unchanged,
		Members:   len(next),
		Sequence:  c.sequence,
	}, nil
}

// AddMember links one member to one active group and reports the link record.
// An unknown group is rejected with ErrGroupUnknown; a duplicate link with
// ErrMemberExists, a deactivated group with ErrGroupInactive, a full group with
// ErrGroupLimit and an exhausted link budget with ErrLinkBudget.
func (c *GroupSyncIndex) AddMember(groupID, memberID string, at int64) (MemberRecord, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !validSyncLabel(groupID, MaxGroupIDBytes) {
		c.stats.Rejected++
		return MemberRecord{}, ErrInvalidGroupID
	}
	if !validSyncLabel(memberID, MaxMemberIDBytes) {
		c.stats.Rejected++
		return MemberRecord{}, ErrInvalidMemberID
	}
	entry, ok := c.groups[groupID]
	if !ok {
		c.stats.Rejected++
		return MemberRecord{}, ErrGroupUnknown
	}
	if entry.record.State != GroupActive {
		c.stats.Rejected++
		return MemberRecord{}, ErrGroupInactive
	}
	index := sort.Search(len(entry.members), func(i int) bool {
		return entry.members[i].MemberID >= memberID
	})
	if index < len(entry.members) && entry.members[index].MemberID == memberID {
		c.stats.Rejected++
		return MemberRecord{}, ErrMemberExists
	}
	if len(entry.members) >= c.cfg.MaxPerGroup {
		c.stats.Rejected++
		return MemberRecord{}, ErrGroupLimit
	}
	if c.stats.Links >= c.cfg.MaxMemberLinks {
		c.stats.Rejected++
		return MemberRecord{}, ErrLinkBudget
	}

	newVersion := entry.record.Version + 1
	link := MemberRecord{
		GroupID:  groupID,
		MemberID: memberID,
		Version:  newVersion,
		AddedAt:  at,
	}
	entry.members = append(entry.members, MemberRecord{})
	copy(entry.members[index+1:], entry.members[index:])
	entry.members[index] = link
	c.addReverseLocked(memberID, groupID)

	entry.record.Version = newVersion
	entry.record.Members = len(entry.members)
	c.sequence++
	c.stats.Added++
	c.stats.Links++
	return link, nil
}

// RemoveMember unlinks one member from one active group. An unknown group is
// rejected with ErrGroupUnknown; a member that is not linked with
// ErrMemberMissing; a deactivated group with ErrGroupInactive.
func (c *GroupSyncIndex) RemoveMember(groupID, memberID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !validSyncLabel(groupID, MaxGroupIDBytes) {
		c.stats.Rejected++
		return ErrInvalidGroupID
	}
	if !validSyncLabel(memberID, MaxMemberIDBytes) {
		c.stats.Rejected++
		return ErrInvalidMemberID
	}
	entry, ok := c.groups[groupID]
	if !ok {
		c.stats.Rejected++
		return ErrGroupUnknown
	}
	if entry.record.State != GroupActive {
		c.stats.Rejected++
		return ErrGroupInactive
	}
	index := sort.Search(len(entry.members), func(i int) bool {
		return entry.members[i].MemberID >= memberID
	})
	if index == len(entry.members) || entry.members[index].MemberID != memberID {
		c.stats.Rejected++
		return ErrMemberMissing
	}

	copy(entry.members[index:], entry.members[index+1:])
	entry.members[len(entry.members)-1] = MemberRecord{}
	entry.members = entry.members[:len(entry.members)-1]
	c.removeReverseLocked(memberID, groupID)

	entry.record.Version++
	entry.record.Members = len(entry.members)
	c.sequence++
	c.stats.Removed++
	c.stats.Links--
	return nil
}

// DeactivateGroup moves one active group to the deactivated state and records
// the generation at which it became reclaimable. An already deactivated group
// is rejected with ErrGroupInactive.
func (c *GroupSyncIndex) DeactivateGroup(groupID string, at int64) (GroupRecord, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !validSyncLabel(groupID, MaxGroupIDBytes) {
		c.stats.Rejected++
		return GroupRecord{}, ErrInvalidGroupID
	}
	entry, ok := c.groups[groupID]
	if !ok {
		c.stats.Rejected++
		return GroupRecord{}, ErrGroupUnknown
	}
	if entry.record.State == GroupDeactivated {
		c.stats.Rejected++
		return GroupRecord{}, ErrGroupInactive
	}

	entry.record.State = GroupDeactivated
	entry.retireAt = c.generation
	entry.record.Version++
	c.stats.Deactivated++
	return entry.record, nil
}

// ReactivateGroup returns one deactivated group to the active state and clears
// its retention marker. An active group is rejected with ErrGroupUnknown when
// it does not exist and with ErrGroupInactive when it is already active.
func (c *GroupSyncIndex) ReactivateGroup(groupID string, at int64) (GroupRecord, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !validSyncLabel(groupID, MaxGroupIDBytes) {
		c.stats.Rejected++
		return GroupRecord{}, ErrInvalidGroupID
	}
	entry, ok := c.groups[groupID]
	if !ok {
		c.stats.Rejected++
		return GroupRecord{}, ErrGroupUnknown
	}
	if entry.record.State == GroupActive {
		c.stats.Rejected++
		return GroupRecord{}, ErrGroupInactive
	}

	entry.record.State = GroupActive
	entry.retireAt = 0
	entry.record.Version++
	c.stats.Reactivated++
	return entry.record, nil
}

// Group reports one retained group.
func (c *GroupSyncIndex) Group(groupID string) (GroupRecord, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.groups[groupID]
	if !ok {
		return GroupRecord{}, false
	}
	return entry.record, true
}

// Groups reports every retained group in registration order.
func (c *GroupSyncIndex) Groups() []GroupRecord {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]GroupRecord, 0, len(c.order))
	for _, groupID := range c.order {
		if entry, ok := c.groups[groupID]; ok {
			out = append(out, entry.record)
		}
	}
	return out
}

// RecentGroups lists groups newest registration first. A limit below one
// returns an empty list.
func (c *GroupSyncIndex) RecentGroups(limit int) []GroupRecord {
	c.mu.Lock()
	defer c.mu.Unlock()
	if limit < 1 {
		return nil
	}
	if limit > len(c.order) {
		limit = len(c.order)
	}
	out := make([]GroupRecord, 0, limit)
	for i := len(c.order) - 1; i >= 0 && len(out) < limit; i-- {
		if entry, ok := c.groups[c.order[i]]; ok {
			out = append(out, entry.record)
		}
	}
	return out
}

// GroupMembers reports the member links of one group in member identifier
// order. An unknown group returns an empty list.
func (c *GroupSyncIndex) GroupMembers(groupID string) []MemberRecord {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.groups[groupID]
	if !ok {
		return nil
	}
	out := make([]MemberRecord, len(entry.members))
	copy(out, entry.members)
	return out
}

// MemberGroups reports the groups one member is linked to in group identifier
// order. A member linked to nothing returns an empty list.
func (c *GroupSyncIndex) MemberGroups(memberID string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if groupIDs, ok := c.memberMulti[memberID]; ok {
		out := make([]string, len(groupIDs))
		copy(out, groupIDs)
		sortStrings(out)
		return out
	}
	if groupID, ok := c.memberSingle[memberID]; ok {
		return []string{groupID}
	}
	return nil
}

// PeekGroup reports one retained group after exactly one group-store lookup
// and never changes its state. An unknown group is rejected with
// ErrGroupUnknown; an invalid identifier with ErrInvalidGroupID.
func (c *GroupSyncIndex) PeekGroup(groupID string) (GroupRecord, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !validSyncLabel(groupID, MaxGroupIDBytes) {
		return GroupRecord{}, ErrInvalidGroupID
	}
	entry, ok := c.groups[groupID]
	if !ok {
		return GroupRecord{}, ErrGroupUnknown
	}
	return entry.record, nil
}

// IndexSummary reports the current group and member index gauges.
func (c *GroupSyncIndex) IndexSummary() IndexSummary {
	c.mu.Lock()
	defer c.mu.Unlock()
	summary := IndexSummary{
		Groups:     len(c.groups),
		Members:    c.memberCountLocked(),
		Generation: c.generation,
	}
	for _, entry := range c.groups {
		summary.Links += len(entry.members)
		if entry.record.State == GroupActive {
			summary.Active++
		} else {
			summary.Deactivated++
		}
	}
	return summary
}

// GroupCount reports how many groups the index retains.
func (c *GroupSyncIndex) GroupCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.groups)
}

// MemberLinkCount reports how many group-to-member links the index holds.
func (c *GroupSyncIndex) MemberLinkCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stats.Links
}

// Sequence reports the index-wide sequence of the most recent accepted write,
// zero when nothing was recorded yet.
func (c *GroupSyncIndex) Sequence() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sequence
}

// Sweep reclaims deactivated groups whose retention window has run out,
// together with their member links. One pass inspects at most SweepBudget
// groups and resumes from the previous position; active groups and groups
// still inside the retention window are untouched.
func (c *GroupSyncIndex) Sweep() (SweepReport, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	budget := c.cfg.SweepBudget
	if budget < 1 {
		budget = DefaultSweepBudget
	}
	oldOrderLen := len(c.order)
	start := c.cursor
	if start < 0 || start > oldOrderLen {
		start = 0
	}
	if oldOrderLen > 0 && start >= oldOrderLen {
		start = 0
	}
	end := start + budget
	if end > oldOrderLen {
		end = oldOrderLen
	}
	examined := end - start

	dueIDs := make([]string, 0)
	for i := start; i < end; i++ {
		groupID := c.order[i]
		entry := c.groups[groupID]
		if entry == nil {
			continue
		}
		if entry.record.State == GroupDeactivated &&
			c.generation >= entry.retireAt+uint64(c.cfg.RetentionGenerations) {
			dueIDs = append(dueIDs, groupID)
		}
	}

	releasedLinks := 0
	removeSet := make(map[string]struct{}, len(dueIDs))
	for _, groupID := range dueIDs {
		removeSet[groupID] = struct{}{}
		entry := c.groups[groupID]
		if entry == nil {
			continue
		}
		releasedLinks += c.releaseGroupLinksLocked(entry)
		delete(c.groups, groupID)
	}
	if len(dueIDs) > 0 {
		kept := c.order[:0]
		for _, groupID := range c.order {
			if _, removed := removeSet[groupID]; removed {
				continue
			}
			kept = append(kept, groupID)
		}
		c.order = kept
	}

	if end >= oldOrderLen {
		// The scan reached the tail; the next pass restarts at registration
		// order beginning.
		c.cursor = 0
	} else {
		// The first unexamined entry (old index end) shifts left by the number
		// of reclaimed groups inside this window.
		c.cursor = end - len(dueIDs)
	}

	report := SweepReport{
		Examined:   examined,
		Reclaimed:  len(dueIDs),
		Links:      releasedLinks,
		Retained:   len(c.groups),
		BudgetLeft: budget - examined,
		Generation: c.generation,
	}
	c.lastSweep = report
	c.stats.Swept++
	c.stats.Reclaimed += int64(report.Reclaimed)
	c.stats.ReclaimedLinks += int64(report.Links)
	return report, nil
}

// LastSweep reports the outcome of the latest retention pass.
func (c *GroupSyncIndex) LastSweep() SweepReport {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastSweep
}

// Stats returns the counters and current gauges of the index.
func (c *GroupSyncIndex) Stats() Stats {
	c.mu.Lock()
	defer c.mu.Unlock()
	stats := c.stats
	stats.Groups = len(c.groups)
	stats.Members = c.memberCountLocked()
	stats.Links = c.stats.Links
	stats.Generation = c.generation
	stats.Sequence = c.sequence
	return stats
}

// Verify checks that the group catalogue, the member index, the retention
// order and the counters agree with each other. Any disagreement is reported
// as an ordinary error.
func (c *GroupSyncIndex) Verify() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.stats.Links != countGroupLinksLocked(c.groups) {
		return fmt.Errorf("scim group sync: link counter %d disagrees with %d stored links", c.stats.Links, countGroupLinksLocked(c.groups))
	}

	orderSeen := make(map[string]struct{}, len(c.order))
	for _, groupID := range c.order {
		if _, duplicate := orderSeen[groupID]; duplicate {
			return fmt.Errorf("scim group sync: duplicate registration order entry %q", groupID)
		}
		orderSeen[groupID] = struct{}{}
		entry, ok := c.groups[groupID]
		if !ok {
			return fmt.Errorf("scim group sync: registration order references missing group %q", groupID)
		}
		if entry.record.GroupID != groupID {
			return fmt.Errorf("scim group sync: record id %q does not match order id %q", entry.record.GroupID, groupID)
		}
		if entry.record.Members != len(entry.members) {
			return fmt.Errorf("scim group sync: group %q gauge %d disagrees with %d links", groupID, entry.record.Members, len(entry.members))
		}
		if entry.record.Version < 1 {
			return fmt.Errorf("scim group sync: group %q has invalid version %d", groupID, entry.record.Version)
		}
		switch entry.record.State {
		case GroupActive:
			if entry.retireAt != 0 {
				return fmt.Errorf("scim group sync: active group %q retains a retire marker", groupID)
			}
		case GroupDeactivated:
			if entry.retireAt == 0 {
				return fmt.Errorf("scim group sync: deactivated group %q lacks a retire marker", groupID)
			}
		default:
			return fmt.Errorf("scim group sync: group %q has unknown state %q", groupID, entry.record.State)
		}
		for i, link := range entry.members {
			if link.GroupID != groupID || !validSyncLabel(link.MemberID, MaxMemberIDBytes) || link.Version < 1 {
				return fmt.Errorf("scim group sync: malformed link %q/%q", groupID, link.MemberID)
			}
			if i > 0 && entry.members[i-1].MemberID >= link.MemberID {
				return fmt.Errorf("scim group sync: group %q links are not sorted and unique at %q", groupID, link.MemberID)
			}
		}
	}
	if len(orderSeen) != len(c.groups) {
		return fmt.Errorf("scim group sync: catalogue has %d groups but registration order has %d", len(c.groups), len(orderSeen))
	}

	for memberID, groupID := range c.memberSingle {
		entry, ok := c.groups[groupID]
		if !ok {
			return fmt.Errorf("scim group sync: reverse index member %q points at missing group %q", memberID, groupID)
		}
		if sort.Search(len(entry.members), func(i int) bool { return entry.members[i].MemberID >= memberID }) == len(entry.members) ||
			entry.members[sort.Search(len(entry.members), func(i int) bool { return entry.members[i].MemberID >= memberID })].MemberID != memberID {
			return fmt.Errorf("scim group sync: reverse single %q->%q has no forward link", memberID, groupID)
		}
	}
	for memberID, groupIDs := range c.memberMulti {
		listed := make(map[string]struct{}, len(groupIDs))
		for _, groupID := range groupIDs {
			if _, duplicate := listed[groupID]; duplicate {
				return fmt.Errorf("scim group sync: reverse index member %q lists group %q twice", memberID, groupID)
			}
			listed[groupID] = struct{}{}
			entry, ok := c.groups[groupID]
			if !ok {
				return fmt.Errorf("scim group sync: reverse index member %q points at missing group %q", memberID, groupID)
			}
			index := sort.Search(len(entry.members), func(i int) bool { return entry.members[i].MemberID >= memberID })
			if index == len(entry.members) || entry.members[index].MemberID != memberID {
				return fmt.Errorf("scim group sync: reverse multi %q->%q has no forward link", memberID, groupID)
			}
		}
		if len(groupIDs) < 2 {
			return fmt.Errorf("scim group sync: multi reverse entry for %q must have at least two groups", memberID)
		}
	}
	for groupID, entry := range c.groups {
		for _, link := range entry.members {
			if !c.reverseContainsLocked(link.MemberID, groupID) {
				return fmt.Errorf("scim group sync: forward link %q/%q missing from reverse index", groupID, link.MemberID)
			}
		}
	}
	return nil
}

// Snapshot returns one opaque, self-contained image of the index: the effective
// configuration, the retention generation, the index-wide sequence, every
// retained group with its state and version, every member link and the
// counters of the index. An index restored from the image answers every check
// and continues every registration, sync and sweep exactly like the source.
func (c *GroupSyncIndex) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	dto := snapshotDTO{
		FormatVersion: snapshotFormatVersion,
		Config:        c.cfg,
		Generation:    c.generation,
		Sequence:      c.sequence,
		Cursor:        c.cursor,
		LastSweep:     c.lastSweep,
		Stats:         c.stats,
		Order:         append([]string(nil), c.order...),
		Groups:        make([]snapshotGroupDTO, 0, len(c.groups)),
	}
	dto.Stats.Groups = len(c.groups)
	dto.Stats.Members = c.memberCountLocked()
	dto.Stats.Links = c.stats.Links
	dto.Stats.Generation = c.generation
	dto.Stats.Sequence = c.sequence

	listed := make(map[string]struct{}, len(c.order))
	for _, groupID := range c.order {
		listed[groupID] = struct{}{}
		entry := c.groups[groupID]
		if entry == nil {
			continue
		}
		dto.Groups = append(dto.Groups, c.snapshotGroupLocked(entry))
	}
	for groupID, entry := range c.groups {
		if _, ok := listed[groupID]; ok {
			continue
		}
		dto.Groups = append(dto.Groups, c.snapshotGroupLocked(entry))
	}

	var payload bytes.Buffer
	if err := gob.NewEncoder(&payload).Encode(&dto); err != nil {
		return nil, fmt.Errorf("scim group sync: encode snapshot: %w", err)
	}
	payloadBytes := payload.Bytes()

	out := make([]byte, 0, snapshotHeaderLen+len(payloadBytes))
	out = append(out, snapshotMagic...)
	out = binary.BigEndian.AppendUint32(out, snapshotFormatVersion)
	out = binary.BigEndian.AppendUint32(out, uint32(len(payloadBytes)))
	out = binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(payloadBytes))
	out = append(out, payloadBytes...)
	return out, nil
}

func (c *GroupSyncIndex) snapshotGroupLocked(entry *groupEntry) snapshotGroupDTO {
	members := make([]MemberRecord, len(entry.members))
	copy(members, entry.members)
	return snapshotGroupDTO{
		Record:   entry.record,
		RetireAt: entry.retireAt,
		Members:  members,
	}
}

// Restore validates a snapshot in full and only then replaces the index state.
// A nil, truncated, corrupted or internally inconsistent image is rejected
// with ErrBadSnapshot and leaves the index unchanged.
func (c *GroupSyncIndex) Restore(data []byte) error {
	state, err := decodeSnapshot(data)
	if err != nil {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg = state.cfg
	c.generation = state.generation
	c.sequence = state.sequence
	c.cursor = state.cursor
	c.lastSweep = state.lastSweep
	c.stats = state.stats
	c.groups = state.groups
	c.order = state.order
	c.memberSingle = state.memberSingle
	c.memberMulti = state.memberMulti
	return nil
}

// snapshot envelope: magic(4) + format version u32 + payload length u32 +
// IEEE CRC32 of the gob payload u32, followed by the gob payload.
const (
	snapshotMagic         = "SCGS"
	snapshotHeaderLen     = 16
	snapshotFormatVersion = uint32(1)
)

type snapshotDTO struct {
	FormatVersion uint32
	Config        Config
	Generation    uint64
	Sequence      uint64
	Cursor        int
	LastSweep     SweepReport
	Stats         Stats
	Order         []string
	Groups        []snapshotGroupDTO
}

type snapshotGroupDTO struct {
	Record   GroupRecord
	RetireAt uint64
	Members  []MemberRecord
}

type restoredState struct {
	cfg          Config
	generation   uint64
	sequence     uint64
	cursor       int
	lastSweep    SweepReport
	stats        Stats
	groups       map[string]*groupEntry
	order        []string
	memberSingle map[string]string
	memberMulti  map[string][]string
}

func decodeSnapshot(data []byte) (*restoredState, error) {
	if len(data) < snapshotHeaderLen || string(data[:4]) != snapshotMagic {
		return nil, ErrBadSnapshot
	}
	formatVersion := binary.BigEndian.Uint32(data[4:8])
	payloadLen := binary.BigEndian.Uint32(data[8:12])
	checksum := binary.BigEndian.Uint32(data[12:16])
	if formatVersion != snapshotFormatVersion || int(payloadLen) != len(data)-snapshotHeaderLen {
		return nil, ErrBadSnapshot
	}
	payload := data[snapshotHeaderLen:]
	if crc32.ChecksumIEEE(payload) != checksum {
		return nil, ErrBadSnapshot
	}

	var dto snapshotDTO
	if err := gob.NewDecoder(bytes.NewReader(payload)).Decode(&dto); err != nil {
		return nil, fmt.Errorf("%w: decode: %v", ErrBadSnapshot, err)
	}
	if dto.FormatVersion != snapshotFormatVersion {
		return nil, ErrBadSnapshot
	}
	if err := validateSyncConfig(dto.Config); err != nil {
		return nil, ErrBadSnapshot
	}
	if dto.Generation < 1 || dto.Cursor < 0 {
		return nil, ErrBadSnapshot
	}

	groups := make(map[string]*groupEntry, len(dto.Groups))
	totalLinks := 0
	for _, groupDTO := range dto.Groups {
		record := groupDTO.Record
		if !validSyncLabel(record.GroupID, MaxGroupIDBytes) ||
			!validSyncName(record.DisplayName, MaxDisplayNameBytes) {
			return nil, ErrBadSnapshot
		}
		if record.Version < 1 || record.Members != len(groupDTO.Members) {
			return nil, ErrBadSnapshot
		}
		switch record.State {
		case GroupActive:
			if groupDTO.RetireAt != 0 {
				return nil, ErrBadSnapshot
			}
		case GroupDeactivated:
			if groupDTO.RetireAt == 0 {
				return nil, ErrBadSnapshot
			}
		default:
			return nil, ErrBadSnapshot
		}
		if len(groupDTO.Members) > dto.Config.MaxPerGroup {
			return nil, ErrBadSnapshot
		}

		members := make([]MemberRecord, 0, len(groupDTO.Members))
		memberSeen := make(map[string]struct{}, len(groupDTO.Members))
		for i := range groupDTO.Members {
			link := groupDTO.Members[i]
			if link.GroupID != record.GroupID || !validSyncLabel(link.MemberID, MaxMemberIDBytes) || link.Version < 1 {
				return nil, ErrBadSnapshot
			}
			if _, duplicate := memberSeen[link.MemberID]; duplicate {
				return nil, ErrBadSnapshot
			}
			memberSeen[link.MemberID] = struct{}{}
			members = append(members, link)
			totalLinks++
		}
		sortMemberRecords(members)
		if _, exists := groups[record.GroupID]; exists {
			return nil, ErrBadSnapshot
		}
		groups[record.GroupID] = &groupEntry{record: record, retireAt: groupDTO.RetireAt, members: members}
	}

	if len(groups) > dto.Config.MaxGroups || totalLinks > dto.Config.MaxMemberLinks {
		return nil, ErrBadSnapshot
	}
	if totalLinks != dto.Stats.Links {
		return nil, ErrBadSnapshot
	}
	if len(dto.Order) != len(groups) {
		return nil, ErrBadSnapshot
	}
	order := make([]string, 0, len(dto.Order))
	orderSeen := make(map[string]struct{}, len(dto.Order))
	for _, groupID := range dto.Order {
		if !validSyncLabel(groupID, MaxGroupIDBytes) {
			return nil, ErrBadSnapshot
		}
		if _, duplicate := orderSeen[groupID]; duplicate {
			return nil, ErrBadSnapshot
		}
		orderSeen[groupID] = struct{}{}
		if _, ok := groups[groupID]; !ok {
			return nil, ErrBadSnapshot
		}
		order = append(order, groupID)
	}

	reverse := &GroupSyncIndex{
		memberSingle: make(map[string]string),
		memberMulti:  make(map[string][]string),
	}
	for _, entry := range groups {
		groupID := entry.record.GroupID
		for _, link := range entry.members {
			reverse.addReverseLocked(link.MemberID, groupID)
		}
	}

	stats := dto.Stats
	stats.Groups = len(groups)
	stats.Members = reverse.memberCountLocked()
	stats.Links = totalLinks
	stats.Generation = dto.Generation
	stats.Sequence = dto.Sequence

	return &restoredState{
		cfg:          dto.Config,
		generation:   dto.Generation,
		sequence:     dto.Sequence,
		cursor:       dto.Cursor,
		lastSweep:    dto.LastSweep,
		stats:        stats,
		groups:       groups,
		order:        order,
		memberSingle: reverse.memberSingle,
		memberMulti:  reverse.memberMulti,
	}, nil
}

func (c *GroupSyncIndex) memberCountLocked() int {
	return len(c.memberSingle) + len(c.memberMulti)
}

func (c *GroupSyncIndex) reverseContainsLocked(memberID, groupID string) bool {
	if listed, ok := c.memberSingle[memberID]; ok {
		return listed == groupID
	}
	for _, listed := range c.memberMulti[memberID] {
		if listed == groupID {
			return true
		}
	}
	return false
}

// releaseGroupLinksLocked removes every reverse index link of one group and
// returns the number of released links. The caller must hold c.mu.
func (c *GroupSyncIndex) releaseGroupLinksLocked(entry *groupEntry) int {
	groupID := entry.record.GroupID
	released := len(entry.members)
	for _, link := range entry.members {
		c.removeReverseLocked(link.MemberID, groupID)
	}
	c.stats.Links -= released
	return released
}

// addReverseLocked records groupID in the reverse index of memberID. The
// caller must hold c.mu.
func (c *GroupSyncIndex) addReverseLocked(memberID, groupID string) {
	if groupIDs, ok := c.memberMulti[memberID]; ok {
		for _, listed := range groupIDs {
			if listed == groupID {
				return
			}
		}
		c.memberMulti[memberID] = append(groupIDs, groupID)
		return
	}
	if first, ok := c.memberSingle[memberID]; ok {
		if first == groupID {
			return
		}
		delete(c.memberSingle, memberID)
		c.memberMulti[memberID] = []string{first, groupID}
		return
	}
	c.memberSingle[memberID] = groupID
}

// removeReverseLocked drops groupID from the reverse index of memberID and
// collapses a multi-group entry back to the dense single form once only one
// group remains. The caller must hold c.mu.
func (c *GroupSyncIndex) removeReverseLocked(memberID, groupID string) {
	if groupIDs, ok := c.memberMulti[memberID]; ok {
		for i, listed := range groupIDs {
			if listed != groupID {
				continue
			}
			copy(groupIDs[i:], groupIDs[i+1:])
			groupIDs[len(groupIDs)-1] = ""
			groupIDs = groupIDs[:len(groupIDs)-1]
			switch len(groupIDs) {
			case 0:
				delete(c.memberMulti, memberID)
			case 1:
				delete(c.memberMulti, memberID)
				c.memberSingle[memberID] = groupIDs[0]
			default:
				c.memberMulti[memberID] = groupIDs
			}
			return
		}
		return
	}
	if first, ok := c.memberSingle[memberID]; ok && first == groupID {
		delete(c.memberSingle, memberID)
	}
}

// removeOrderIDLocked removes one group identifier from the registration
// order and keeps the sweep cursor pointing at the next unscanned position.
// The caller must hold c.mu.
func (c *GroupSyncIndex) removeOrderIDLocked(groupID string) {
	for i, listed := range c.order {
		if listed != groupID {
			continue
		}
		c.order = append(c.order[:i], c.order[i+1:]...)
		if i < c.cursor {
			c.cursor--
		}
		if c.cursor > len(c.order) {
			c.cursor = len(c.order)
		}
		return
	}
}

func countGroupLinksLocked(groups map[string]*groupEntry) int {
	total := 0
	for _, entry := range groups {
		total += len(entry.members)
	}
	return total
}

func validateMemberSnapshot(members []string) error {
	seen := make(map[string]struct{}, len(members))
	for _, memberID := range members {
		if !validSyncLabel(memberID, MaxMemberIDBytes) {
			return ErrInvalidMemberID
		}
		if _, duplicate := seen[memberID]; duplicate {
			return ErrDuplicateMember
		}
		seen[memberID] = struct{}{}
	}
	return nil
}

// normalizeSyncConfig clips a configuration into the documented bounds.
func normalizeSyncConfig(cfg Config) Config {
	if cfg.MaxGroups <= 0 {
		cfg.MaxGroups = DefaultMaxGroups
	}
	if cfg.MaxGroups > MaxGroupsLimit {
		cfg.MaxGroups = MaxGroupsLimit
	}
	if cfg.MaxPerGroup <= 0 {
		cfg.MaxPerGroup = DefaultMaxPerGroup
	}
	if cfg.MaxPerGroup > MaxPerGroupLimit {
		cfg.MaxPerGroup = MaxPerGroupLimit
	}
	if cfg.MaxMemberLinks <= 0 {
		cfg.MaxMemberLinks = DefaultMaxMemberLinks
	}
	if cfg.MaxMemberLinks > MaxMemberLinksLimit {
		cfg.MaxMemberLinks = MaxMemberLinksLimit
	}
	if cfg.MaxPerGroup > cfg.MaxMemberLinks {
		cfg.MaxPerGroup = cfg.MaxMemberLinks
	}
	if cfg.RetentionGenerations == 0 {
		cfg.RetentionGenerations = DefaultRetentionGenerations
	}
	if cfg.RetentionGenerations > MaxRetentionGenerations {
		cfg.RetentionGenerations = MaxRetentionGenerations
	}
	if cfg.SweepBudget <= 0 {
		cfg.SweepBudget = DefaultSweepBudget
	}
	if cfg.SweepBudget > MaxSweepBudget {
		cfg.SweepBudget = MaxSweepBudget
	}
	return cfg
}

// validateSyncConfig reports whether a configuration is inside the hard bounds.
func validateSyncConfig(cfg Config) error {
	if cfg.MaxGroups < 1 || cfg.MaxGroups > MaxGroupsLimit {
		return ErrBadConfig
	}
	if cfg.MaxPerGroup < 1 || cfg.MaxPerGroup > MaxPerGroupLimit || cfg.MaxPerGroup > cfg.MaxMemberLinks {
		return ErrBadConfig
	}
	if cfg.MaxMemberLinks < 1 || cfg.MaxMemberLinks > MaxMemberLinksLimit {
		return ErrBadConfig
	}
	if cfg.RetentionGenerations < 1 || cfg.RetentionGenerations > MaxRetentionGenerations {
		return ErrBadConfig
	}
	if cfg.SweepBudget < 1 || cfg.SweepBudget > MaxSweepBudget {
		return ErrBadConfig
	}
	return nil
}

// sortMemberRecords orders member links by member identifier.
func sortMemberRecords(records []MemberRecord) {
	sort.Slice(records, func(i, j int) bool { return records[i].MemberID < records[j].MemberID })
}

// sortStrings orders identifiers ascending.
func sortStrings(values []string) {
	sort.Strings(values)
}

// validSyncLabel reports whether an identifier is usable.
func validSyncLabel(value string, maxBytes int) bool {
	if value == "" || len(value) > maxBytes {
		return false
	}
	for _, r := range value {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' || r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// validSyncName reports whether a display name is usable. Unlike an
// identifier, a display name may contain spaces.
func validSyncName(value string, maxBytes int) bool {
	if value == "" || len(value) > maxBytes {
		return false
	}
	for _, r := range value {
		if r == '\t' || r == '\n' || r == '\r' || r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}
