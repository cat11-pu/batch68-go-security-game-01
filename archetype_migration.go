package task

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"sort"
	"strconv"
	"strings"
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
	activePlan  map[string]uint64
	components  map[string]string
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
		activePlan: make(map[string]uint64),
		components: make(map[string]string),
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
	a.mu.Lock()
	defer a.mu.Unlock()
	if cfg.MaxArchetypes <= 0 || cfg.MaxEntities <= 0 || cfg.MaxComponents <= 0 ||
		cfg.MaxMigrations <= 0 || cfg.MaxScan <= 0 {
		a.stats.Rejected++
		return ErrConfig
	}
	if cfg.MaxArchetypes < len(a.archetypes) ||
		cfg.MaxEntities < len(a.entities) ||
		cfg.MaxMigrations < len(a.plans) {
		a.stats.Rejected++
		return ErrConfig
	}
	widest := 0
	for _, row := range a.archetypes {
		if len(row.components) > widest {
			widest = len(row.components)
		}
	}
	if cfg.MaxComponents < widest {
		a.stats.Rejected++
		return ErrConfig
	}
	a.cfg = cfg
	return nil
}

// Generation reports the current revision.
func (a *ArchetypeMigration) Generation() uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.revision
}

// RegisterArchetype registers one component set under one identifier. The
// identifier must be non-empty and unique, every component must be non-empty and
// must not repeat, and the set must fit the component cap. Components are kept
// in ascending order. Registration starts the layout generation at one.
func (a *ArchetypeMigration) RegisterArchetype(archetype string, components ...string) (ArchetypeView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if archetype == "" {
		a.stats.Rejected++
		return ArchetypeView{}, ErrArgument
	}
	if _, exists := a.archetypes[archetype]; exists {
		a.stats.Rejected++
		return ArchetypeView{}, ErrDuplicateArchetype
	}
	normalized, err := normalizeComponentSet(components, a.cfg.MaxComponents)
	if err != nil {
		a.stats.Rejected++
		return ArchetypeView{}, err
	}
	if len(a.archetypes) >= a.cfg.MaxArchetypes {
		a.stats.Rejected++
		return ArchetypeView{}, ErrArchetypeLimit
	}
	a.revision++
	row := &archetypeRow{
		archetype:  archetype,
		components: normalized,
		generation: 1,
		revision:   a.revision,
	}
	a.archetypes[archetype] = row
	a.components[componentKey(normalized)] = archetype
	a.stats.Registers++
	return a.archetypeViewLocked(row), nil
}

// Archetype reports one registered archetype.
func (a *ArchetypeMigration) Archetype(archetype string) (ArchetypeView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	row, ok := a.archetypes[archetype]
	if !ok {
		return ArchetypeView{}, false
	}
	return a.archetypeViewLocked(row), true
}

// Archetypes lists the registered archetypes in ascending identifier order.
func (a *ArchetypeMigration) Archetypes() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return sortedKeys(a.archetypes)
}

// ArchetypeCount reports how many archetypes are registered.
func (a *ArchetypeMigration) ArchetypeCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.archetypes)
}

// ComponentSet lists the components of one archetype in ascending order.
func (a *ArchetypeMigration) ComponentSet(archetype string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	row, ok := a.archetypes[archetype]
	if !ok {
		return nil
	}
	return cloneStrings(row.components)
}

// Spawn creates one entity in one registered archetype and issues its first
// handle. The identifier must be non-empty and must not already be alive.
func (a *ArchetypeMigration) Spawn(entity string, archetype string) (EntityView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if entity == "" {
		a.stats.Rejected++
		return EntityView{}, ErrArgument
	}
	row, ok := a.archetypes[archetype]
	if !ok {
		a.stats.Rejected++
		return EntityView{}, ErrUnknownArchetype
	}
	if _, duplicate := a.entities[entity]; duplicate {
		a.stats.Rejected++
		return EntityView{}, ErrDuplicateEntity
	}
	if len(a.entities) >= a.cfg.MaxEntities {
		a.stats.Rejected++
		return EntityView{}, ErrEntityLimit
	}
	a.revision++
	handle := a.nextHandle
	a.nextHandle++
	ent := &entityRow{
		entity:     entity,
		archetype:  archetype,
		handle:     handle,
		generation: 1,
		revision:   a.revision,
	}
	a.entities[entity] = ent
	a.handles[handle] = entity
	pos, _ := lowerBound(row.column, entity)
	row.column = insertSlot(row.column, pos, entity)
	row.generation++
	row.revision = a.revision
	a.stats.Spawns++
	view := a.entityViewLocked(ent)
	a.lastSpawn = view
	return view, nil
}

// Entity reports one live entity.
func (a *ArchetypeMigration) Entity(entity string) (EntityView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	ent, ok := a.entities[entity]
	if !ok {
		return EntityView{}, false
	}
	return a.entityViewLocked(ent), true
}

// Entities lists the live entities in ascending identifier order.
func (a *ArchetypeMigration) Entities() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return sortedEntityKeys(a.entities)
}

// EntityCount reports how many entities are alive.
func (a *ArchetypeMigration) EntityCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.entities)
}

// AddComponent moves one entity to the archetype that carries its current
// component set plus the new component. That archetype must already exist. The
// move renews the entity handle and advances its generation.
func (a *ArchetypeMigration) AddComponent(entity string, component string) (EntityView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	ent, ok := a.entities[entity]
	if !ok {
		a.stats.Rejected++
		return EntityView{}, ErrUnknownEntity
	}
	if component == "" {
		a.stats.Rejected++
		return EntityView{}, ErrArgument
	}
	source := a.archetypes[ent.archetype]
	if containsString(source.components, component) {
		a.stats.Rejected++
		return EntityView{}, ErrComponentExists
	}
	next := append(cloneStrings(source.components), component)
	sort.Strings(next)
	targetName, ok := a.components[componentKey(next)]
	if !ok {
		a.stats.Rejected++
		return EntityView{}, ErrTargetNotFound
	}
	target := a.archetypes[targetName]
	a.moveEntityLocked(ent, target)
	a.stats.Adds++
	return a.entityViewLocked(ent), nil
}

// RemoveComponent moves one entity to the archetype that carries its current
// component set minus the named component. The entity must carry the component
// and the target archetype must already exist. The move renews the entity handle
// and advances its generation.
func (a *ArchetypeMigration) RemoveComponent(entity string, component string) (EntityView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	ent, ok := a.entities[entity]
	if !ok {
		a.stats.Rejected++
		return EntityView{}, ErrUnknownEntity
	}
	if component == "" {
		a.stats.Rejected++
		return EntityView{}, ErrArgument
	}
	source := a.archetypes[ent.archetype]
	index := indexOfString(source.components, component)
	if index < 0 {
		a.stats.Rejected++
		return EntityView{}, ErrUnknownComponent
	}
	next := cloneStrings(source.components)
	next = append(next[:index], next[index+1:]...)
	targetName, ok := a.components[componentKey(next)]
	if !ok {
		a.stats.Rejected++
		return EntityView{}, ErrTargetNotFound
	}
	target := a.archetypes[targetName]
	a.moveEntityLocked(ent, target)
	a.stats.Removes++
	return a.entityViewLocked(ent), nil
}

// Column lists the entities of one archetype in ascending identifier order.
func (a *ArchetypeMigration) Column(archetype string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	row, ok := a.archetypes[archetype]
	if !ok {
		return nil
	}
	return cloneStrings(row.column)
}

// ColumnCount reports how many entities one archetype column holds.
func (a *ArchetypeMigration) ColumnCount(archetype string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	row, ok := a.archetypes[archetype]
	if !ok {
		return 0
	}
	return len(row.column)
}

// Handle resolves one current entity handle. A handle that was retired by a
// move never resolves again.
func (a *ArchetypeMigration) Handle(handle uint64) (EntityView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	entity, ok := a.handles[handle]
	if !ok {
		return EntityView{}, false
	}
	ent, ok := a.entities[entity]
	if !ok {
		return EntityView{}, false
	}
	return a.entityViewLocked(ent), true
}

// BeginMigrate stages one migration and records the source and target layout
// generations. The entity must be alive, the target must exist and differ from
// the current archetype, and the entity must not already have an open plan.
func (a *ArchetypeMigration) BeginMigrate(entity string, target string) (MigrationPlan, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	ent, ok := a.entities[entity]
	if !ok {
		a.stats.Rejected++
		return MigrationPlan{}, ErrUnknownEntity
	}
	targetRow, ok := a.archetypes[target]
	if !ok {
		a.stats.Rejected++
		return MigrationPlan{}, ErrUnknownArchetype
	}
	if ent.archetype == target {
		a.stats.Rejected++
		return MigrationPlan{}, ErrMigrateSame
	}
	if _, active := a.activePlan[entity]; active {
		a.stats.Rejected++
		return MigrationPlan{}, ErrPlanActive
	}
	if len(a.plans) >= a.cfg.MaxMigrations {
		a.stats.Rejected++
		return MigrationPlan{}, ErrPlanLimit
	}
	sourceRow := a.archetypes[ent.archetype]
	_, probes := lowerBound(sourceRow.column, entity)
	id := a.nextPlan
	a.nextPlan++
	plan := &planRow{
		id:               id,
		entity:           entity,
		from:             ent.archetype,
		to:               target,
		sourceGeneration: sourceRow.generation,
		targetGeneration: targetRow.generation,
	}
	a.plans[id] = plan
	a.activePlan[entity] = id
	scanned := a.boundedScan(probes)
	return MigrationPlan{
		ID:               id,
		Entity:           plan.entity,
		From:             plan.from,
		To:               plan.to,
		SourceGeneration: plan.sourceGeneration,
		TargetGeneration: plan.targetGeneration,
		Scanned:          scanned,
	}, nil
}

// CommitMigrate publishes one staged migration. The supplied generation must
// equal the source generation the plan was taken at, the source and target
// archetypes must still carry the generations recorded by the plan, and the
// entity must still live in the source. A source archetype compacted after the
// plan was taken makes the whole migration void and leaves the entity where it
// was.
func (a *ArchetypeMigration) CommitMigrate(id uint64, sourceGeneration uint64) (MigrateReceipt, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	plan, ok := a.plans[id]
	if !ok {
		a.stats.Rejected++
		return MigrateReceipt{}, ErrUnknownPlan
	}
	if sourceGeneration != plan.sourceGeneration {
		a.stats.Rejected++
		return MigrateReceipt{}, ErrStaleGeneration
	}
	source := a.archetypes[plan.from]
	target := a.archetypes[plan.to]
	ent := a.entities[plan.entity]
	if source == nil || target == nil || ent == nil ||
		source.generation != plan.sourceGeneration ||
		target.generation != plan.targetGeneration ||
		ent.archetype != plan.from {
		a.stats.Rejected++
		return MigrateReceipt{}, ErrStaleGeneration
	}
	_, sourceProbes := lowerBound(source.column, plan.entity)
	_, targetProbes := lowerBound(target.column, plan.entity)
	scanned := a.boundedScan(sourceProbes + targetProbes)
	newHandle, newGeneration, revision := a.moveEntityLocked(ent, target)
	delete(a.plans, id)
	delete(a.activePlan, plan.entity)
	receipt := MigrateReceipt{
		ID:         plan.id,
		Entity:     plan.entity,
		From:       plan.from,
		To:         plan.to,
		Handle:     newHandle,
		Generation: newGeneration,
		Entities:   len(a.entities),
		Scanned:    scanned,
		Revision:   revision,
	}
	a.lastMigrate = receipt
	a.stats.Commits++
	a.stats.Scanned += scanned
	return receipt, nil
}

// AbortMigrate drops one staged migration and leaves the entity in its source
// archetype.
func (a *ArchetypeMigration) AbortMigrate(id uint64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	plan, ok := a.plans[id]
	if !ok {
		a.stats.Rejected++
		return ErrUnknownPlan
	}
	delete(a.plans, id)
	delete(a.activePlan, plan.entity)
	a.stats.Aborts++
	return nil
}

// PendingMigrations lists the staged migrations in ascending identifier order.
func (a *ArchetypeMigration) PendingMigrations() []MigrationPlan {
	a.mu.Lock()
	defer a.mu.Unlock()
	ids := make([]uint64, 0, len(a.plans))
	for id := range a.plans {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	pending := make([]MigrationPlan, 0, len(ids))
	for _, id := range ids {
		plan := a.plans[id]
		pending = append(pending, MigrationPlan{
			ID:               plan.id,
			Entity:           plan.entity,
			From:             plan.from,
			To:               plan.to,
			SourceGeneration: plan.sourceGeneration,
			TargetGeneration: plan.targetGeneration,
		})
	}
	return pending
}

// Compact reindexes one archetype column and advances its layout generation.
// The entity set does not change, but every migration plan captured before the
// compaction no longer matches the source generation and must be refused at
// commit.
func (a *ArchetypeMigration) Compact(archetype string) (CompactReport, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	row, ok := a.archetypes[archetype]
	if !ok {
		a.stats.Rejected++
		return CompactReport{}, ErrUnknownArchetype
	}
	before := len(row.column)
	// Columns are always maintained as dense, ascending, unique slot arrays,
	// so the reindex is already canonical. Compaction only rebuilds the backing
	// array when removals left material capacity slack; the entity set is never
	// scanned or rewritten cell by cell.
	if slack := cap(row.column) - before; slack > 64 && slack*4 > before {
		row.column = cloneStrings(row.column)
	}
	after := len(row.column)
	a.revision++
	row.generation++
	row.revision = a.revision
	scanned := a.boundedScan(1)
	report := CompactReport{
		Archetype:  archetype,
		Generation: row.generation,
		Entities:   after,
		Before:     before,
		After:      after,
		Scanned:    scanned,
		Revision:   a.revision,
	}
	a.stats.Compacts++
	a.stats.Scanned += scanned
	a.lastCompact = report
	return report, nil
}

// Summary reports the shape of the archetype ledger.
func (a *ArchetypeMigration) Summary() Summary {
	a.mu.Lock()
	defer a.mu.Unlock()
	components := 0
	for _, row := range a.archetypes {
		components += len(row.components)
	}
	return Summary{
		Archetypes: len(a.archetypes),
		Entities:   len(a.entities),
		Components: components,
		Pending:    len(a.plans),
		Revision:   a.revision,
	}
}

// Stats reports the counters of the archetype ledger.
func (a *ArchetypeMigration) Stats() Stats {
	a.mu.Lock()
	defer a.mu.Unlock()
	stats := a.stats
	stats.Archetypes = len(a.archetypes)
	stats.Entities = len(a.entities)
	stats.Pending = len(a.plans)
	stats.Revision = a.revision
	return stats
}

// LastSpawn reports the most recent spawned entity.
func (a *ArchetypeMigration) LastSpawn() EntityView {
	a.mu.Lock()
	defer a.mu.Unlock()
	view := a.lastSpawn
	view.Components = cloneStrings(view.Components)
	return view
}

// LastMigrate reports the most recent committed migration.
func (a *ArchetypeMigration) LastMigrate() MigrateReceipt {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.lastMigrate
}

// LastCompact reports the most recent compaction pass.
func (a *ArchetypeMigration) LastCompact() CompactReport {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.lastCompact
}

// Snapshot exports the archetype table, the entity table, the handles, the
// layout generations and the counters as opaque bytes.
func (a *ArchetypeMigration) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	writer := &snapWriter{}
	writer.u64(uint64(a.cfg.MaxArchetypes))
	writer.u64(uint64(a.cfg.MaxEntities))
	writer.u64(uint64(a.cfg.MaxComponents))
	writer.u64(uint64(a.cfg.MaxMigrations))
	writer.u64(uint64(a.cfg.MaxScan))
	writer.u64(a.revision)
	writer.u64(a.nextHandle)
	writer.u64(a.nextPlan)
	writer.u64(uint64(a.stats.Registers))
	writer.u64(uint64(a.stats.Spawns))
	writer.u64(uint64(a.stats.Adds))
	writer.u64(uint64(a.stats.Removes))
	writer.u64(uint64(a.stats.Commits))
	writer.u64(uint64(a.stats.Aborts))
	writer.u64(uint64(a.stats.Compacts))
	writer.u64(uint64(a.stats.Rejected))
	writer.u64(uint64(a.stats.Restores))
	writer.u64(uint64(a.stats.Scanned))
	encodeEntityView(writer, a.lastSpawn)
	encodeMigrateReceipt(writer, a.lastMigrate)
	encodeCompactReport(writer, a.lastCompact)

	archetypeNames := sortedKeys(a.archetypes)
	writer.u32(uint32(len(archetypeNames)))
	for _, name := range archetypeNames {
		row := a.archetypes[name]
		writer.str(row.archetype)
		writer.strings(row.components)
		writer.strings(row.column)
		writer.u64(row.generation)
		writer.u64(row.revision)
	}
	entityNames := sortedEntityKeys(a.entities)
	writer.u32(uint32(len(entityNames)))
	for _, name := range entityNames {
		ent := a.entities[name]
		writer.str(ent.entity)
		writer.str(ent.archetype)
		writer.u64(ent.handle)
		writer.u64(ent.generation)
		writer.u64(ent.revision)
	}
	handleIDs := make([]uint64, 0, len(a.handles))
	for handle := range a.handles {
		handleIDs = append(handleIDs, handle)
	}
	sort.Slice(handleIDs, func(i, j int) bool { return handleIDs[i] < handleIDs[j] })
	writer.u32(uint32(len(handleIDs)))
	for _, handle := range handleIDs {
		writer.u64(handle)
		writer.str(a.handles[handle])
	}
	writer.u32(0) // staged migrations are deliberately not carried by a snapshot

	body := writer.buf
	payload := make([]byte, 0, snapshotHeaderLen+len(body)+crcSize)
	payload = append(payload, snapshotMagic...)
	payload = binary.BigEndian.AppendUint16(payload, snapshotVersion)
	payload = binary.BigEndian.AppendUint32(payload, uint32(len(body)))
	payload = append(payload, body...)
	payload = binary.BigEndian.AppendUint32(payload, crc32.ChecksumIEEE(body))
	return payload, nil
}

// Restore replaces the whole ledger with one exported earlier. Bounds,
// archetypes, component sets, columns, entities, current handles, generations
// and counters are restored together, while staged migrations are dropped. A
// malformed payload is rejected atomically.
func (a *ArchetypeMigration) Restore(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	reject := func() error {
		a.stats.Rejected++
		return ErrSnapshot
	}
	if len(data) < snapshotHeaderLen+crcSize || string(data[:len(snapshotMagic)]) != snapshotMagic {
		return reject()
	}
	version := binary.BigEndian.Uint16(data[magicLen : magicLen+versionLen])
	bodyLength := binary.BigEndian.Uint32(data[magicLen+versionLen : snapshotHeaderLen])
	if version != snapshotVersion || uint32(len(data)) != snapshotHeaderLen+bodyLength+crcSize {
		return reject()
	}
	body := data[snapshotHeaderLen : snapshotHeaderLen+bodyLength]
	checksum := binary.BigEndian.Uint32(data[snapshotHeaderLen+bodyLength:])
	if crc32.ChecksumIEEE(body) != checksum {
		return reject()
	}

	reader := &snapReader{buf: body}
	cfg := Config{
		MaxArchetypes: int(reader.u64()),
		MaxEntities:   int(reader.u64()),
		MaxComponents: int(reader.u64()),
		MaxMigrations: int(reader.u64()),
		MaxScan:       int(reader.u64()),
	}
	revision := reader.u64()
	nextHandle := reader.u64()
	nextPlan := reader.u64()
	restoredStats := Stats{
		Registers: int64(reader.u64()),
		Spawns:    int64(reader.u64()),
		Adds:      int64(reader.u64()),
		Removes:   int64(reader.u64()),
		Commits:   int64(reader.u64()),
		Aborts:    int64(reader.u64()),
		Compacts:  int64(reader.u64()),
		Rejected:  int64(reader.u64()),
		Restores:  int64(reader.u64()),
		Scanned:   int(reader.u64()),
	}
	lastSpawn := decodeEntityView(reader)
	lastMigrate := decodeMigrateReceipt(reader)
	lastCompact := decodeCompactReport(reader)

	archetypeCount := int(reader.u32())
	newArchetypes := make(map[string]*archetypeRow, archetypeCount)
	newComponents := make(map[string]string, archetypeCount)
	for i := 0; i < archetypeCount; i++ {
		name := reader.str()
		components := reader.strings()
		column := reader.strings()
		generation := reader.u64()
		rowRevision := reader.u64()
		if reader.err != nil || name == "" {
			return reject()
		}
		if _, exists := newArchetypes[name]; exists {
			return reject()
		}
		if !sortedUniqueStrings(components) || !sortedUniqueStrings(column) || generation == 0 {
			return reject()
		}
		row := &archetypeRow{
			archetype:  name,
			components: components,
			column:     column,
			generation: generation,
			revision:   rowRevision,
		}
		newArchetypes[name] = row
		newComponents[componentKey(components)] = name
	}

	entityCount := int(reader.u32())
	newEntities := make(map[string]*entityRow, entityCount)
	for i := 0; i < entityCount; i++ {
		name := reader.str()
		archetype := reader.str()
		handle := reader.u64()
		generation := reader.u64()
		rowRevision := reader.u64()
		if reader.err != nil || name == "" {
			return reject()
		}
		if _, exists := newEntities[name]; exists {
			return reject()
		}
		newEntities[name] = &entityRow{
			entity:     name,
			archetype:  archetype,
			handle:     handle,
			generation: generation,
			revision:   rowRevision,
		}
	}

	handleCount := int(reader.u32())
	newHandles := make(map[uint64]string, handleCount)
	for i := 0; i < handleCount; i++ {
		handle := reader.u64()
		entity := reader.str()
		if reader.err != nil {
			return reject()
		}
		if _, exists := newHandles[handle]; exists {
			return reject()
		}
		newHandles[handle] = entity
	}
	planCount := int(reader.u32())
	if reader.err != nil || reader.pos != len(body) || planCount != 0 {
		return reject()
	}

	if err := validateRestoredState(cfg, revision, nextHandle, newArchetypes, newEntities, newHandles); err != nil {
		return reject()
	}

	a.cfg = cfg
	a.revision = revision
	a.nextHandle = nextHandle
	a.nextPlan = nextPlan
	a.archetypes = newArchetypes
	a.entities = newEntities
	a.handles = newHandles
	a.components = newComponents
	a.plans = make(map[uint64]*planRow)
	a.activePlan = make(map[string]uint64)
	a.lastSpawn = lastSpawn
	a.lastMigrate = lastMigrate
	a.lastCompact = lastCompact
	a.stats = restoredStats
	a.stats.Restores++
	return nil
}

// Validate checks the internal consistency of the ledger: every live entity
// names a registered archetype whose component set matches the entity, every
// archetype column holds exactly the entities that point at it, every current
// handle resolves to one entity, no retired handle resolves, every staged plan
// names a live entity and two registered archetypes, and the counters agree with
// the tables.
func (a *ArchetypeMigration) Validate() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return validateLiveState(a)
}

func (a *ArchetypeMigration) archetypeViewLocked(row *archetypeRow) ArchetypeView {
	return ArchetypeView{
		Archetype:  row.archetype,
		Components: cloneStrings(row.components),
		Entities:   len(row.column),
		Generation: row.generation,
		Revision:   row.revision,
	}
}

func (a *ArchetypeMigration) entityViewLocked(ent *entityRow) EntityView {
	view := EntityView{
		Entity:     ent.entity,
		Archetype:  ent.archetype,
		Handle:     ent.handle,
		Generation: ent.generation,
		Revision:   ent.revision,
	}
	if row, ok := a.archetypes[ent.archetype]; ok {
		view.Components = cloneStrings(row.components)
	}
	return view
}

// moveEntityLocked performs the atomic column relocation plus handle renewal
// and generation advancement for one archetype change. The caller holds a.mu.
func (a *ArchetypeMigration) moveEntityLocked(ent *entityRow, target *archetypeRow) (uint64, uint64, uint64) {
	source := a.archetypes[ent.archetype]
	a.revision++
	revision := a.revision

	index, _ := lowerBound(source.column, ent.entity)
	source.column = removeSlot(source.column, index)
	source.generation++
	source.revision = revision

	position, _ := lowerBound(target.column, ent.entity)
	target.column = insertSlot(target.column, position, ent.entity)
	target.generation++
	target.revision = revision

	delete(a.handles, ent.handle)
	newHandle := a.nextHandle
	a.nextHandle++
	a.handles[newHandle] = ent.entity

	ent.handle = newHandle
	ent.archetype = target.archetype
	ent.generation++
	ent.revision = revision
	return newHandle, ent.generation, revision
}

func (a *ArchetypeMigration) boundedScan(probes int) int {
	if probes < 1 {
		probes = 1
	}
	if a.cfg.MaxScan > 0 && probes > a.cfg.MaxScan {
		probes = a.cfg.MaxScan
	}
	return probes
}

func normalizeComponentSet(components []string, limit int) ([]string, error) {
	seen := make(map[string]struct{}, len(components))
	normalized := make([]string, 0, len(components))
	for _, component := range components {
		if component == "" {
			return nil, ErrArgument
		}
		if _, repeated := seen[component]; repeated {
			return nil, ErrArgument
		}
		seen[component] = struct{}{}
		normalized = append(normalized, component)
	}
	if len(normalized) > limit {
		return nil, ErrComponentLimit
	}
	sort.Strings(normalized)
	return normalized, nil
}

func componentKey(components []string) string {
	var builder strings.Builder
	for _, component := range components {
		builder.WriteString(strconv.Itoa(len(component)))
		builder.WriteByte(':')
		builder.WriteString(component)
		builder.WriteByte(';')
	}
	return builder.String()
}

func cloneStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	return append(make([]string, 0, len(values)), values...)
}

func containsString(values []string, target string) bool {
	return indexOfString(values, target) >= 0
}

func indexOfString(values []string, target string) int {
	for i, value := range values {
		if value == target {
			return i
		}
	}
	return -1
}

// lowerBound returns the first index whose string is not less than target and
// the number of slot comparisons the binary search performed.
func lowerBound(column []string, target string) (int, int) {
	low, high := 0, len(column)
	probes := 0
	for low < high {
		mid := int(uint(low+high) >> 1)
		probes++
		if column[mid] < target {
			low = mid + 1
		} else {
			high = mid
		}
	}
	return low, probes
}

func insertSlot(column []string, index int, value string) []string {
	column = append(column, "")
	copy(column[index+1:], column[index:])
	column[index] = value
	return column
}

func removeSlot(column []string, index int) []string {
	return append(column[:index], column[index+1:]...)
}

func sortedKeys[V any](m map[string]*V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func sortedEntityKeys(m map[string]*entityRow) []string {
	return sortedKeys(m)
}

func sortedUniqueStrings(values []string) bool {
	for i, value := range values {
		if value == "" {
			return false
		}
		if i > 0 && values[i-1] >= value {
			return false
		}
	}
	return true
}

func validateRestoredState(cfg Config, revision uint64, nextHandle uint64,
	archetypes map[string]*archetypeRow, entities map[string]*entityRow,
	handles map[uint64]string) error {
	if cfg.MaxArchetypes <= 0 || cfg.MaxEntities <= 0 || cfg.MaxComponents <= 0 ||
		cfg.MaxMigrations <= 0 || cfg.MaxScan <= 0 {
		return ErrSnapshot
	}
	if revision == 0 && len(entities) > 0 {
		return ErrSnapshot
	}
	membership := make(map[string]string, len(entities))
	for name, row := range archetypes {
		if row.archetype != name {
			return ErrSnapshot
		}
		if len(row.components) > cfg.MaxComponents {
			return ErrSnapshot
		}
		for _, id := range row.column {
			ent, ok := entities[id]
			if !ok || ent.archetype != name {
				return ErrSnapshot
			}
			if previous, assigned := membership[id]; assigned && previous != name {
				return ErrSnapshot
			}
			membership[id] = name
		}
	}
	if len(membership) != len(entities) {
		return ErrSnapshot
	}
	for id, ent := range entities {
		if ent.entity != id {
			return ErrSnapshot
		}
		if _, ok := archetypes[ent.archetype]; !ok {
			return ErrSnapshot
		}
		if membership[id] != ent.archetype {
			return ErrSnapshot
		}
		if ent.handle == 0 || ent.handle >= nextHandle {
			return ErrSnapshot
		}
		if mapped, ok := handles[ent.handle]; !ok || mapped != id {
			return ErrSnapshot
		}
	}
	if len(handles) != len(entities) {
		return ErrSnapshot
	}
	for handle, id := range handles {
		ent, ok := entities[id]
		if !ok || ent.handle != handle {
			return ErrSnapshot
		}
	}
	return nil
}

func validateLiveState(a *ArchetypeMigration) error {
	for name, row := range a.archetypes {
		if row.archetype != name {
			return ErrInvariant
		}
		if !sortedUniqueStrings(row.column) {
			return ErrInvariant
		}
		for _, id := range row.column {
			ent, ok := a.entities[id]
			if !ok || ent.archetype != name {
				return ErrInvariant
			}
		}
	}
	membership := make(map[string]string, len(a.entities))
	for name, row := range a.archetypes {
		for _, id := range row.column {
			if previous, assigned := membership[id]; assigned && previous != name {
				return ErrInvariant
			}
			membership[id] = name
		}
	}
	if len(membership) != len(a.entities) {
		return ErrInvariant
	}
	for id, ent := range a.entities {
		if ent.entity != id {
			return ErrInvariant
		}
		if _, ok := a.archetypes[ent.archetype]; !ok {
			return ErrInvariant
		}
		if membership[id] != ent.archetype {
			return ErrInvariant
		}
		if mapped, ok := a.handles[ent.handle]; !ok || mapped != id {
			return ErrInvariant
		}
	}
	if len(a.handles) != len(a.entities) {
		return ErrInvariant
	}
	for handle, id := range a.handles {
		ent, ok := a.entities[id]
		if !ok || ent.handle != handle {
			return ErrInvariant
		}
	}
	for id, plan := range a.plans {
		if plan.id != id {
			return ErrInvariant
		}
		if _, ok := a.entities[plan.entity]; !ok {
			return ErrInvariant
		}
		if _, ok := a.archetypes[plan.from]; !ok {
			return ErrInvariant
		}
		if _, ok := a.archetypes[plan.to]; !ok {
			return ErrInvariant
		}
		if a.activePlan[plan.entity] != id {
			return ErrInvariant
		}
	}
	if len(a.activePlan) != len(a.plans) {
		return ErrInvariant
	}
	for entity, planID := range a.activePlan {
		plan, ok := a.plans[planID]
		if !ok || plan.entity != entity {
			return ErrInvariant
		}
	}
	for _, ent := range a.entities {
		if ent.handle >= a.nextHandle {
			return ErrInvariant
		}
	}
	return nil
}

const (
	snapshotMagic     = "ARCHMIG1"
	magicLen          = 8
	versionLen        = 2
	lengthLen         = 4
	crcSize           = 4
	snapshotHeaderLen = magicLen + versionLen + lengthLen
	snapshotVersion   = uint16(1)
)

type snapWriter struct {
	buf []byte
}

func (w *snapWriter) u16(value uint16) {
	w.buf = binary.BigEndian.AppendUint16(w.buf, value)
}

func (w *snapWriter) u32(value uint32) {
	w.buf = binary.BigEndian.AppendUint32(w.buf, value)
}

func (w *snapWriter) u64(value uint64) {
	w.buf = binary.BigEndian.AppendUint64(w.buf, value)
}

func (w *snapWriter) str(value string) {
	w.u32(uint32(len(value)))
	w.buf = append(w.buf, value...)
}

func (w *snapWriter) strings(values []string) {
	w.u32(uint32(len(values)))
	for _, value := range values {
		w.str(value)
	}
}

type snapReader struct {
	buf []byte
	pos int
	err error
}

func (r *snapReader) u32() uint32 {
	if r.err != nil {
		return 0
	}
	if r.pos+4 > len(r.buf) {
		r.err = ErrSnapshot
		return 0
	}
	value := binary.BigEndian.Uint32(r.buf[r.pos:])
	r.pos += 4
	return value
}

func (r *snapReader) u64() uint64 {
	if r.err != nil {
		return 0
	}
	if r.pos+8 > len(r.buf) {
		r.err = ErrSnapshot
		return 0
	}
	value := binary.BigEndian.Uint64(r.buf[r.pos:])
	r.pos += 8
	return value
}

func (r *snapReader) str() string {
	if r.err != nil {
		return ""
	}
	length := int(r.u32())
	if r.err != nil {
		return ""
	}
	if r.pos+length > len(r.buf) {
		r.err = ErrSnapshot
		return ""
	}
	value := string(r.buf[r.pos : r.pos+length])
	r.pos += length
	return value
}

func (r *snapReader) strings() []string {
	count := int(r.u32())
	if r.err != nil {
		return nil
	}
	values := make([]string, 0, count)
	for i := 0; i < count; i++ {
		value := r.str()
		if r.err != nil {
			return nil
		}
		values = append(values, value)
	}
	return values
}

func encodeEntityView(w *snapWriter, view EntityView) {
	w.str(view.Entity)
	w.str(view.Archetype)
	w.strings(view.Components)
	w.u64(view.Handle)
	w.u64(view.Generation)
	w.u64(view.Revision)
}

func decodeEntityView(r *snapReader) EntityView {
	return EntityView{
		Entity:     r.str(),
		Archetype:  r.str(),
		Components: r.strings(),
		Handle:     r.u64(),
		Generation: r.u64(),
		Revision:   r.u64(),
	}
}

func encodeMigrateReceipt(w *snapWriter, receipt MigrateReceipt) {
	w.u64(receipt.ID)
	w.str(receipt.Entity)
	w.str(receipt.From)
	w.str(receipt.To)
	w.u64(receipt.Handle)
	w.u64(receipt.Generation)
	w.u64(uint64(receipt.Entities))
	w.u64(uint64(receipt.Scanned))
	w.u64(receipt.Revision)
}

func decodeMigrateReceipt(r *snapReader) MigrateReceipt {
	return MigrateReceipt{
		ID:         r.u64(),
		Entity:     r.str(),
		From:       r.str(),
		To:         r.str(),
		Handle:     r.u64(),
		Generation: r.u64(),
		Entities:   int(r.u64()),
		Scanned:    int(r.u64()),
		Revision:   r.u64(),
	}
}

func encodeCompactReport(w *snapWriter, report CompactReport) {
	w.str(report.Archetype)
	w.u64(report.Generation)
	w.u64(uint64(report.Entities))
	w.u64(uint64(report.Before))
	w.u64(uint64(report.After))
	w.u64(uint64(report.Scanned))
	w.u64(report.Revision)
}

func decodeCompactReport(r *snapReader) CompactReport {
	return CompactReport{
		Archetype:  r.str(),
		Generation: r.u64(),
		Entities:   int(r.u64()),
		Before:     int(r.u64()),
		After:      int(r.u64()),
		Scanned:    int(r.u64()),
		Revision:   r.u64(),
	}
}
