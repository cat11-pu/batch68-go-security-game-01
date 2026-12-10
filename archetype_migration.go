package task

import (
	"errors"
	"sync"
)

// ErrNotImplemented marks every operation whose behaviour still has to be
// supplied.
var ErrNotImplemented = errors.New("not implemented")

// Errors reported by the archetype migration ledger.
var (
	ErrConfig             = errors.New("invalid archetype config")
	ErrArgument           = errors.New("invalid archetype argument")
	ErrUnknownArchetype   = errors.New("unknown archetype")
	ErrDuplicateArchetype = errors.New("archetype already registered")
	ErrArchetypeLimit     = errors.New("archetype table full")
	ErrComponentLimit     = errors.New("archetype carries too many components")
	ErrUnknownEntity      = errors.New("unknown entity")
	ErrDuplicateEntity    = errors.New("entity already spawned")
	ErrEntityLimit        = errors.New("entity table full")
	ErrUnknownComponent   = errors.New("entity does not carry the component")
	ErrComponentExists    = errors.New("entity already carries the component")
	ErrTargetNotFound     = errors.New("no archetype carries the resulting component set")
	ErrMigrateSame        = errors.New("entity already lives in the target archetype")
	ErrPlanLimit          = errors.New("migration plan table full")
	ErrUnknownPlan        = errors.New("unknown migration plan")
	ErrPlanActive         = errors.New("entity already has an open migration plan")
	ErrStaleGeneration    = errors.New("stale archetype generation")
	ErrSnapshot           = errors.New("malformed archetype snapshot")
	ErrInvariant          = errors.New("archetype ledger invariant violated")
)

// Config bounds one archetype migration ledger.
type Config struct {
	MaxArchetypes int // archetypes that may be registered at once
	MaxEntities   int // entities that may be alive at once
	MaxComponents int // components one archetype may carry
	MaxMigrations int // migration plans that may be open at once
	MaxScan       int // column slots one decision may inspect
}

// ArchetypeView reports one archetype and its component column.
type ArchetypeView struct {
	Archetype  string
	Components []string
	Entities   int
	Generation uint64
	Revision   uint64
}

// EntityView reports one live entity and its current handle. Generation
// advances every time the entity changes archetype, and the handle is renewed at
// the same time so an old handle never resolves again.
type EntityView struct {
	Entity     string
	Archetype  string
	Components []string
	Handle     uint64
	Generation uint64
	Revision   uint64
}

// MigrationPlan is one staged migration that has not been committed yet. The
// two generations are the layout generations of the source and target
// archetypes when the plan was taken.
type MigrationPlan struct {
	ID               uint64
	Entity           string
	From             string
	To               string
	SourceGeneration uint64
	TargetGeneration uint64
	Scanned          int
}

// MigrateReceipt is the outcome of one committed migration.
type MigrateReceipt struct {
	ID         uint64
	Entity     string
	From       string
	To         string
	Handle     uint64
	Generation uint64
	Entities   int
	Scanned    int
	Revision   uint64
}

// CompactReport is the outcome of one archetype compaction pass.
type CompactReport struct {
	Archetype  string
	Generation uint64
	Entities   int
	Before     int
	After      int
	Scanned    int
	Revision   uint64
}

// Summary reports the shape of the archetype ledger.
type Summary struct {
	Archetypes int
	Entities   int
	Components int
	Pending    int
	Revision   uint64
}

// Stats counts the activity of one archetype ledger.
type Stats struct {
	Registers  int64
	Spawns     int64
	Adds       int64
	Removes    int64
	Commits    int64
	Aborts     int64
	Compacts   int64
	Rejected   int64
	Restores   int64
	Archetypes int
	Entities   int
	Pending    int
	Scanned    int
	Revision   uint64
}

// archetypeRow is one archetype, its component set and its entity column.
type archetypeRow struct {
	archetype  string
	components []string
	column     []string
	generation uint64
	revision   uint64
}

// entityRow is one live entity and its current handle.
type entityRow struct {
	entity     string
	archetype  string
	handle     uint64
	generation uint64
	revision   uint64
}

// planRow is one staged migration.
type planRow struct {
	id               uint64
	entity           string
	from             string
	to               string
	sourceGeneration uint64
	targetGeneration uint64
}

// ArchetypeMigration arbitrates the archetype table, the entity table and the
// handle table. The archetype side keeps one component set, one dense entity
// column and one layout generation per archetype; the entity side keeps one
// current archetype, one current handle and one move generation per entity. All
// sides share one archetype cap, one entity cap, one component cap, one staging
// cap, one set of layout generations and one set of counters.
type ArchetypeMigration struct {
	cfg Config

	mu          sync.Mutex
	revision    uint64
	nextHandle  uint64
	nextPlan    uint64
	archetypes  map[string]*archetypeRow
	entities    map[string]*entityRow
	handles     map[uint64]string
	plans       map[uint64]*planRow
	lastSpawn   EntityView
	lastMigrate MigrateReceipt
	lastCompact CompactReport
	stats       Stats
}

// NewArchetypeMigration builds a usable, empty ledger with the given bounds.
func NewArchetypeMigration(cfg Config) *ArchetypeMigration {
	return &ArchetypeMigration{
		cfg:        cfg,
		nextHandle: 1,
		nextPlan:   1,
		archetypes: make(map[string]*archetypeRow),
		entities:   make(map[string]*entityRow),
		handles:    make(map[uint64]string),
		plans:      make(map[uint64]*planRow),
	}
}

// Config returns the bounds the ledger was built with.
func (a *ArchetypeMigration) Config() Config {
	return a.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive, the archetype cap may not fall below the registered archetypes, the
// entity cap may not fall below the live entities, the component cap may not
// fall below the widest registered set and the plan cap may not fall below the
// open plans. An accepted configure leaves the revision and every layout
// generation untouched.
func (a *ArchetypeMigration) Configure(cfg Config) error {
	return ErrNotImplemented
}

// Generation reports the current revision.
func (a *ArchetypeMigration) Generation() uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return 0
}

// RegisterArchetype registers one component set under one identifier. The
// identifier must be non-empty and unique, every component must be non-empty and
// must not repeat, and the set must fit the component cap. Components are kept
// in ascending order. Registration starts the layout generation at one.
func (a *ArchetypeMigration) RegisterArchetype(archetype string, components ...string) (ArchetypeView, error) {
	return ArchetypeView{}, ErrNotImplemented
}

// Archetype reports one registered archetype.
func (a *ArchetypeMigration) Archetype(archetype string) (ArchetypeView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return ArchetypeView{}, false
}

// Archetypes lists the registered archetypes in ascending identifier order.
func (a *ArchetypeMigration) Archetypes() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return nil
}

// ArchetypeCount reports how many archetypes are registered.
func (a *ArchetypeMigration) ArchetypeCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return 0
}

// ComponentSet lists the components of one archetype in ascending order.
func (a *ArchetypeMigration) ComponentSet(archetype string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return nil
}

// Spawn creates one entity in one registered archetype and issues its first
// handle. The identifier must be non-empty and must not already be alive.
func (a *ArchetypeMigration) Spawn(entity string, archetype string) (EntityView, error) {
	return EntityView{}, ErrNotImplemented
}

// Entity reports one live entity.
func (a *ArchetypeMigration) Entity(entity string) (EntityView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return EntityView{}, false
}

// Entities lists the live entities in ascending identifier order.
func (a *ArchetypeMigration) Entities() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return nil
}

// EntityCount reports how many entities are alive.
func (a *ArchetypeMigration) EntityCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return 0
}

// AddComponent moves one entity to the archetype that carries its current
// component set plus the new component. That archetype must already exist. The
// move renews the entity handle and advances its generation.
func (a *ArchetypeMigration) AddComponent(entity string, component string) (EntityView, error) {
	return EntityView{}, ErrNotImplemented
}

// RemoveComponent moves one entity to the archetype that carries its current
// component set minus the named component. The entity must carry the component
// and the target archetype must already exist. The move renews the entity handle
// and advances its generation.
func (a *ArchetypeMigration) RemoveComponent(entity string, component string) (EntityView, error) {
	return EntityView{}, ErrNotImplemented
}

// Column lists the entities of one archetype in ascending identifier order.
func (a *ArchetypeMigration) Column(archetype string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return nil
}

// ColumnCount reports how many entities one archetype column holds.
func (a *ArchetypeMigration) ColumnCount(archetype string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return 0
}

// Handle resolves one current entity handle. A handle that was retired by a
// move never resolves again.
func (a *ArchetypeMigration) Handle(handle uint64) (EntityView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return EntityView{}, false
}

// BeginMigrate stages one migration and records the source and target layout
// generations. The entity must be alive, the target must exist and differ from
// the current archetype, and the entity must not already have an open plan.
func (a *ArchetypeMigration) BeginMigrate(entity string, target string) (MigrationPlan, error) {
	return MigrationPlan{}, ErrNotImplemented
}

// CommitMigrate publishes one staged migration. The supplied generation must
// equal the source generation the plan was taken at, the source and target
// archetypes must still carry the generations recorded by the plan, and the
// entity must still live in the source. A source archetype compacted after the
// plan was taken makes the whole migration void and leaves the entity where it
// was.
func (a *ArchetypeMigration) CommitMigrate(id uint64, sourceGeneration uint64) (MigrateReceipt, error) {
	return MigrateReceipt{}, ErrNotImplemented
}

// AbortMigrate drops one staged migration and leaves the entity in its source
// archetype.
func (a *ArchetypeMigration) AbortMigrate(id uint64) error {
	return ErrNotImplemented
}

// PendingMigrations lists the staged migrations in ascending identifier order.
func (a *ArchetypeMigration) PendingMigrations() []MigrationPlan {
	a.mu.Lock()
	defer a.mu.Unlock()
	return nil
}

// Compact reindexes one archetype column and advances its layout generation.
// The entity set does not change, but every migration plan captured before the
// compaction no longer matches the source generation and must be refused at
// commit.
func (a *ArchetypeMigration) Compact(archetype string) (CompactReport, error) {
	return CompactReport{}, ErrNotImplemented
}

// Summary reports the shape of the archetype ledger.
func (a *ArchetypeMigration) Summary() Summary {
	a.mu.Lock()
	defer a.mu.Unlock()
	return Summary{}
}

// Stats reports the counters of the archetype ledger.
func (a *ArchetypeMigration) Stats() Stats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return Stats{}
}

// LastSpawn reports the most recent spawned entity.
func (a *ArchetypeMigration) LastSpawn() EntityView {
	a.mu.Lock()
	defer a.mu.Unlock()
	return EntityView{}
}

// LastMigrate reports the most recent committed migration.
func (a *ArchetypeMigration) LastMigrate() MigrateReceipt {
	a.mu.Lock()
	defer a.mu.Unlock()
	return MigrateReceipt{}
}

// LastCompact reports the most recent compaction pass.
func (a *ArchetypeMigration) LastCompact() CompactReport {
	a.mu.Lock()
	defer a.mu.Unlock()
	return CompactReport{}
}

// Snapshot exports the archetype table, the entity table, the handles, the
// layout generations and the counters as opaque bytes.
func (a *ArchetypeMigration) Snapshot() ([]byte, error) {
	return nil, ErrNotImplemented
}

// Restore replaces the whole ledger with one exported earlier. Bounds,
// archetypes, component sets, columns, entities, current handles, generations
// and counters are restored together, while staged migrations are dropped. A
// malformed payload is rejected atomically.
func (a *ArchetypeMigration) Restore(data []byte) error {
	return ErrNotImplemented
}

// Validate checks the internal consistency of the ledger: every live entity
// names a registered archetype whose component set matches the entity, every
// archetype column holds exactly the entities that point at it, every current
// handle resolves to one entity, no retired handle resolves, every staged plan
// names a live entity and two registered archetypes, and the counters agree with
// the tables.
func (a *ArchetypeMigration) Validate() error {
	return ErrNotImplemented
}
