package task

import (
	"encoding/json"
	"errors"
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

// DirectoryMerger merges group membership from several directory sources. Each
// source carries a monotonic watermark and each group carries a version vector;
// concurrent vectors park divergent member operations as conflicts.
type DirectoryMerger struct {
	cfg       MergeLimits
	mu        sync.Mutex
	seq       uint64
	sources   map[string]*sourceEntry
	mappings  map[string]*mappingEntry
	groups    map[string]*groupEntry
	conflicts map[string]*conflictEntry
	stats     MergeStats
}

// NewDirectoryMerger builds an empty merger with the given bounds.
func NewDirectoryMerger(limits MergeLimits) *DirectoryMerger {
	return &DirectoryMerger{
		cfg:       limits,
		sources:   make(map[string]*sourceEntry),
		mappings:  make(map[string]*mappingEntry),
		groups:    make(map[string]*groupEntry),
		conflicts: make(map[string]*conflictEntry),
	}
}

// ApplyLimits replaces the bounds of the merger.
func (m *DirectoryMerger) ApplyLimits(limits MergeLimits) error {
	return errNotImplemented
}

// Limits returns the bounds the merger was built with.
func (m *DirectoryMerger) Limits() MergeLimits {
	return MergeLimits{}
}

// AttachSource starts accepting batches from one directory source.
func (m *DirectoryMerger) AttachSource(source string) (SourceView, error) {
	return SourceView{}, errNotImplemented
}

// DetachSource removes one source and frees its capacity.
func (m *DirectoryMerger) DetachSource(source string) error {
	return errNotImplemented
}

// SourceAt returns the public view of one attached source.
func (m *DirectoryMerger) SourceAt(source string) (SourceView, bool) {
	return SourceView{}, false
}

// AddMapping registers one attribute mapping rule.
func (m *DirectoryMerger) AddMapping(rule MappingRule) (MappingView, error) {
	return MappingView{}, errNotImplemented
}

// RemoveMapping removes one attribute mapping rule.
func (m *DirectoryMerger) RemoveMapping(ruleID string) error {
	return errNotImplemented
}

// MappingAt returns one mapping rule.
func (m *DirectoryMerger) MappingAt(ruleID string) (MappingView, bool) {
	return MappingView{}, false
}

// ProjectRecord maps one source record onto canonical target attributes.
func (m *DirectoryMerger) ProjectRecord(source string, attrs map[string]string) (Projection, error) {
	return Projection{}, errNotImplemented
}

// ApplyGroupBatch merges one batch of group membership changes.
func (m *DirectoryMerger) ApplyGroupBatch(batch GroupBatch) (GroupView, error) {
	return GroupView{}, errNotImplemented
}

// GroupAt returns the public view of one merged group.
func (m *DirectoryMerger) GroupAt(groupID string) (GroupView, bool) {
	return GroupView{}, false
}

// MembersOf lists the members of one group in ascending order.
func (m *DirectoryMerger) MembersOf(groupID string) ([]string, error) {
	return nil, errNotImplemented
}

// ConflictAt returns one membership conflict.
func (m *DirectoryMerger) ConflictAt(conflictID string) (ConflictView, bool) {
	return ConflictView{}, false
}

// ResolveConflict adjudicates one pending conflict with keep or drop.
func (m *DirectoryMerger) ResolveConflict(conflictID, resolution string) (ConflictView, error) {
	return ConflictView{}, errNotImplemented
}

// Watermark reports the highest batch watermark accepted from one source.
func (m *DirectoryMerger) Watermark(source string) (int64, bool) {
	return 0, false
}

// ConflictsOf lists every conflict recorded for one group.
func (m *DirectoryMerger) ConflictsOf(groupID string) []ConflictView {
	return nil
}

// ConflictCount reports how many conflicts are still pending.
func (m *DirectoryMerger) ConflictCount() int {
	return 0
}

// ExportJournal exports sources, watermarks, mappings, groups, version vectors,
// conflicts and counters as an opaque byte string.
func (m *DirectoryMerger) ExportJournal() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadJournal replaces the whole merger state with a journal after validating
// the complete payload. A malformed journal leaves the state untouched.
func (m *DirectoryMerger) LoadJournal(data []byte) error {
	return errNotImplemented
}

// Stats reports the counters of the merger.
func (m *DirectoryMerger) Stats() MergeStats {
	return MergeStats{}
}

// Sequence reports the next logical sequence number.
func (m *DirectoryMerger) Sequence() uint64 {
	return 0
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
