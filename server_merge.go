package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the merge ledger.
var (
	ErrConfig             = errors.New("invalid merge config")
	ErrArgument           = errors.New("invalid merge argument")
	ErrUnknownNamespace   = errors.New("unknown namespace")
	ErrDuplicateNamespace = errors.New("namespace already registered")
	ErrNamespaceLimit     = errors.New("namespace table full")
	ErrUnknownKind        = errors.New("unknown entity kind")
	ErrUnknownEntity      = errors.New("unknown entity")
	ErrEntityLimit        = errors.New("entity table full")
	ErrMappingLimit       = errors.New("mapping table full")
	ErrDuplicateStage     = errors.New("entity is already staged or merged")
	ErrPlanOpen           = errors.New("a merge plan is already open")
	ErrNoPlan             = errors.New("no merge plan is open")
	ErrStalePlan          = errors.New("merge plan was opened at an older revision")
	ErrPlanNamespace      = errors.New("namespace is not part of the open plan")
	ErrDuplicateName      = errors.New("name already exists in the unified space")
	ErrRenameTarget       = errors.New("new name must differ from the old one")
	ErrUnmapped           = errors.New("identifier has no mapping")
	ErrStaleSnapshot      = errors.New("snapshot predates the current merge generation")
	ErrSnapshot           = errors.New("malformed merge snapshot")
	ErrInvariant          = errors.New("merge ledger invariant violated")
)

// Config bounds one merge ledger.
type Config struct {
	MaxEntities   int // entities the unified space may hold at once
	MaxNamespaces int // namespaces that may be registered
	MaxMappings   int // mapping rows the remap table may hold
	MaxScan       int // entries one operation may inspect
}

// NamespaceView reports one registered namespace and the rows indexed under it.
// Revision is the revision of the last accepted change that touched the
// namespace; registration leaves it at zero.
type NamespaceView struct {
	Namespace string
	Entities  int
	Revision  uint64
}

// EntityView reports one entity in the unified space.
type EntityView struct {
	Kind      string
	Name      string
	Namespace string
	Unified   string
	Renames   int
	Revision  uint64
}

// PlanView reports the merge plan that is currently open.
type PlanView struct {
	From       string
	To         string
	Staged     int
	Generation uint64
	Open       bool
}

// MappingView reports one row of the remap table.
type MappingView struct {
	Kind      string
	Namespace string
	Local     string
	Unified   string
	Renamed   bool
}

// MergeReceipt is the outcome of one accepted merge plan.
type MergeReceipt struct {
	From     string
	To       string
	Merged   int
	Renamed  int
	Scanned  int
	Revision uint64
}

// RenameReceipt is the outcome of one accepted rename in the unified space.
type RenameReceipt struct {
	Kind     string
	From     string
	To       string
	Renames  int
	Scanned  int
	Revision uint64
}

// Summary reports the shape of the ledger.
type Summary struct {
	Namespaces int
	Entities   int
	Staged     int
	Mappings   int
	Renames    int
	Revision   uint64
}

// Stats counts the activity of one ledger.
type Stats struct {
	Registered int64
	Staged     int64
	Applied    int64
	Renamed    int64
	Rejects    int64
	Restores   int64
	Compared   int64
	Namespaces int
	Entities   int
	Mappings   int
	Scanned    int
	Revision   uint64
}

// entityRow is one entity in the unified space.
type entityRow struct {
	kind      string
	name      string
	namespace string
	renames   int
	revision  uint64
}

// mappingRow is one row of the remap table.
type mappingRow struct {
	kind      string
	namespace string
	local     string
	unified   string
	renamed   bool
}

// stagedRow is one entity waiting for the open plan to be applied.
type stagedRow struct {
	kind      string
	namespace string
	local     string
}

// planRow is the merge plan that is currently open.
type planRow struct {
	from       string
	to         string
	generation uint64
	staged     []stagedRow
}

// ServerMerge arbitrates a unified entity space together with a remap table.
// The entity space keeps every merged character, guild and mail under one
// unified name; the remap table keeps one row per namespace, kind and local
// identifier pointing at that name. Both subsystems share one entity ceiling,
// one mapping ceiling, one merge generation and one revision. Every accepted
// merge and rename advances the revision by one; namespace registration, plan
// opening, staging and rejected calls leave it untouched.
type ServerMerge struct {
	cfg Config

	mu         sync.Mutex
	revision   uint64
	mergeFloor uint64
	namespaces map[string]*NamespaceView
	entities   map[string]*entityRow
	mappings   map[string]*mappingRow
	plan       *planRow
	rejects    int64
	lastApply  MergeReceipt
	lastRename RenameReceipt
	stats      Stats
}

// NewServerMerge builds a usable, empty ledger with the given bounds.
func NewServerMerge(cfg Config) *ServerMerge {
	return &ServerMerge{
		cfg:        cfg,
		namespaces: make(map[string]*NamespaceView),
		entities:   make(map[string]*entityRow),
		mappings:   make(map[string]*mappingRow),
	}
}

// Config returns the bounds the ledger was built with.
func (m *ServerMerge) Config() Config {
	return m.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and must not fall below the namespaces, entities or mapping rows
// already held.
func (m *ServerMerge) Configure(cfg Config) error {
	return errNotImplemented
}

// Generation reports the current revision.
func (m *ServerMerge) Generation() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.revision
}

// Namespace reports one registered namespace.
func (m *ServerMerge) Namespace(namespace string) (NamespaceView, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return NamespaceView{}, false
}

// Namespaces lists the registered namespaces in ascending name order.
func (m *ServerMerge) Namespaces() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return nil
}

// NamespaceCount reports how many namespaces are registered.
func (m *ServerMerge) NamespaceCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return 0
}

// Plan reports the merge plan that is currently open.
func (m *ServerMerge) Plan() (PlanView, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return PlanView{}, false
}

// Resolve reports one entity by its name in the unified space.
func (m *ServerMerge) Resolve(name string) (EntityView, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return EntityView{}, false
}

// Entities lists the unified names of one kind in ascending order.
func (m *ServerMerge) Entities(kind string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return nil
}

// EntityCount reports how many entities of one kind live in the unified space.
func (m *ServerMerge) EntityCount(kind string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return 0
}

// Mapping reports one remap row by namespace, kind and local identifier.
func (m *ServerMerge) Mapping(namespace, kind, local string) (MappingView, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return MappingView{}, false
}

// Mappings lists the remap rows in commit order.
func (m *ServerMerge) Mappings() []MappingView {
	m.mu.Lock()
	defer m.mu.Unlock()
	return nil
}

// Summary reports the shape of the ledger.
func (m *ServerMerge) Summary() Summary {
	m.mu.Lock()
	defer m.mu.Unlock()
	return Summary{}
}

// Stats reports the counters of the ledger.
func (m *ServerMerge) Stats() Stats {
	m.mu.Lock()
	defer m.mu.Unlock()
	return Stats{}
}

// LastApply reports the most recent accepted merge.
func (m *ServerMerge) LastApply() MergeReceipt {
	m.mu.Lock()
	defer m.mu.Unlock()
	return MergeReceipt{}
}

// LastRename reports the most recent accepted rename.
func (m *ServerMerge) LastRename() RenameReceipt {
	m.mu.Lock()
	defer m.mu.Unlock()
	return RenameReceipt{}
}

// RegisterNamespace declares one namespace. Declaring a namespace does not
// advance the revision.
func (m *ServerMerge) RegisterNamespace(namespace string) error {
	return errNotImplemented
}

// Begin opens a merge plan between two registered namespaces and captures the
// revision it was opened at. Only one plan may be open at a time.
func (m *ServerMerge) Begin(from, to string) (PlanView, error) {
	return PlanView{}, errNotImplemented
}

// Stage adds one local entity of the open plan. Staging is not a commit: the
// entity and its remap row enter the unified space only when the plan is
// applied, and a cancelled plan leaves nothing behind.
func (m *ServerMerge) Stage(namespace, kind, local string) error {
	return errNotImplemented
}

// Cancel closes the open plan and drops every staged row.
func (m *ServerMerge) Cancel() error {
	return errNotImplemented
}

// Apply commits the open plan. A plan whose captured revision is no longer the
// current revision is rejected. Entities whose unified name is already taken
// are renamed by appending an at sign and their namespace; one remap row is
// written per committed entity.
func (m *ServerMerge) Apply() (MergeReceipt, error) {
	return MergeReceipt{}, errNotImplemented
}

// Rename changes the unified name of one entity. The remap rows that point at
// the entity follow the new name so that the two tables stay reconciled.
func (m *ServerMerge) Rename(kind, name, newName string) (RenameReceipt, error) {
	return RenameReceipt{}, errNotImplemented
}

// Snapshot exports the entity space, the remap table and the merge generation
// as opaque bytes.
func (m *ServerMerge) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger with one exported earlier. A malformed
// payload, or one whose merge generation is older than the generation already
// reached, is rejected atomically.
func (m *ServerMerge) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the ledger.
func (m *ServerMerge) Validate() error {
	return errNotImplemented
}
