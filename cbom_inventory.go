package task

import (
	"errors"
	"sort"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the cryptographic asset inventory.
var (
	ErrConfig              = errors.New("invalid crypto inventory config")
	ErrArgument            = errors.New("invalid crypto inventory argument")
	ErrUnknownAsset        = errors.New("unknown crypto asset")
	ErrDuplicateAsset      = errors.New("crypto asset already registered")
	ErrAssetLimit          = errors.New("crypto asset table full")
	ErrAssetGeneration     = errors.New("crypto asset generation does not match")
	ErrAssetRetired        = errors.New("crypto asset is retired")
	ErrUnknownDependency   = errors.New("unknown dependency")
	ErrDuplicateDependency = errors.New("dependency already recorded")
	ErrSelfDependency      = errors.New("crypto asset cannot depend on itself")
	ErrDependencyCycle     = errors.New("dependency would create a cycle")
	ErrDependencyLimit     = errors.New("dependency table full")
	ErrDependentsPresent   = errors.New("crypto asset still has dependents")
	ErrUnknownTicket       = errors.New("unknown migration ticket")
	ErrStaleTicket         = errors.New("migration ticket is stale")
	ErrSnapshot            = errors.New("malformed crypto inventory snapshot")
	ErrInvariant           = errors.New("crypto inventory invariant violated")
)

// Config bounds one crypto asset inventory. Every bound must be positive. The
// asset cap and the dependency cap gate new registrations only; existing assets
// and dependency edges are never rejected for exceeding them.
type Config struct {
	MaxAssets       int // crypto assets that may be registered at once
	MaxDependencies int // dependencies one asset may declare
	MaxScan         int // entries one operation may inspect
}

// AssetSpec declares one cryptographic asset.
type AssetSpec struct {
	ID        string
	Algorithm string
	Kind      string
	Owner     string
	KeyID     string
}

// AssetView reports one cryptographic asset.
type AssetView struct {
	ID            string
	Algorithm     string
	Kind          string
	Owner         string
	KeyID         string
	KeyGeneration uint64
	Generation    uint64
	Dependencies  int
	Dependents    int
	Migrated      bool
	Retired       bool
}

// DependencyView reports one accepted dependency edge.
type DependencyView struct {
	Asset     string
	DependsOn string
}

// MigrationTicket reports one prepared migration.
type MigrationTicket struct {
	ID              string
	Asset           string
	AssetGeneration uint64
	Revision        uint64
}

// MigrationReport describes one accepted migration.
type MigrationReport struct {
	Asset        string
	From         string
	To           string
	Dependencies int
	Scanned      int
	Revision     uint64
}

// RetireReport describes one accepted retirement.
type RetireReport struct {
	Asset        string
	Dependencies int
	Dependents   int
	Revision     uint64
}

// AuditReport reports the reconciliation between the asset table and the
// dependency indexes.
type AuditReport struct {
	Assets       int
	Dependencies int
	Reverse      int
	Mismatched   int
	Scanned      int
	Revision     uint64
}

// Summary reports the shape of the inventory.
type Summary struct {
	Assets       int
	Migrated     int
	Retired      int
	Dependencies int
	Algorithms   int
	Revision     uint64
}

// Stats counts the activity of one inventory.
type Stats struct {
	Assets       int64
	Updates      int64
	Migrations   int64
	KeyRotations int64
	Dependencies int64
	Removals     int64
	Retired      int64
	Audits       int64
	Rejected     int64
	Restores     int64
	Scanned      int
	AssetsHeld   int
	Revision     uint64
}

// assetRow keeps one crypto asset, its dependencies and its reverse key.
type assetRow struct {
	id            string
	algorithm     string
	kind          string
	owner         string
	keyID         string
	keyGeneration uint64
	generation    uint64
	deps          map[string]struct{}
	retired       bool
	migrated      bool
}

// migrationRow keeps one prepared migration.
type migrationRow struct {
	id              string
	asset           string
	assetGeneration uint64
}

// CryptoAssetInventory arbitrates the cryptographic asset table and the
// dependency graph. The asset side keeps the algorithm, the kind, the owner, the
// key binding and the asset generation; the graph side keeps the forward
// dependency sets, the reverse dependency sets, the algorithm index and the key
// index. Both sides share one asset cap, one dependency cap, one revision and
// one set of counters.
type CryptoAssetInventory struct {
	cfg Config

	mu            sync.Mutex
	revision      uint64
	nextTicket    uint64
	assets        map[string]*assetRow
	reverse       map[string]map[string]struct{}
	byAlgorithm   map[string]map[string]struct{}
	byKey         map[string]map[string]struct{}
	tickets       map[string]*migrationRow
	lastMigration MigrationReport
	lastAudit     AuditReport
	stats         Stats
}

// NewCryptoAssetInventory builds a usable, empty inventory with the given
// bounds.
func NewCryptoAssetInventory(cfg Config) *CryptoAssetInventory {
	return &CryptoAssetInventory{
		cfg:         cfg,
		assets:      make(map[string]*assetRow),
		reverse:     make(map[string]map[string]struct{}),
		byAlgorithm: make(map[string]map[string]struct{}),
		byKey:       make(map[string]map[string]struct{}),
		tickets:     make(map[string]*migrationRow),
	}
}

// Config returns the bounds the inventory was built with.
func (i *CryptoAssetInventory) Config() Config {
	return i.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive. The asset and dependency caps gate new registrations only, so a
// configuration may shrink below the assets or dependencies already held;
// existing assets, dependency edges and indexes are kept. A rejected
// configuration leaves the previous bounds untouched.
func (i *CryptoAssetInventory) Configure(cfg Config) error {
	return errNotImplemented
}

// Generation reports the current revision of the inventory.
func (i *CryptoAssetInventory) Generation() uint64 {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.revision
}

// AssetCount reports how many crypto assets are registered.
func (i *CryptoAssetInventory) AssetCount() int {
	i.mu.Lock()
	defer i.mu.Unlock()
	return len(i.assets)
}

// Assets lists the registered crypto assets in ascending identifier order.
func (i *CryptoAssetInventory) Assets() []AssetView {
	i.mu.Lock()
	defer i.mu.Unlock()
	ids := make([]string, 0, len(i.assets))
	for id := range i.assets {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	views := make([]AssetView, 0, len(ids))
	for _, id := range ids {
		views = append(views, i.assetView(i.assets[id]))
	}
	return views
}

// Asset reports one registered crypto asset.
func (i *CryptoAssetInventory) Asset(id string) (AssetView, bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	row, ok := i.assets[id]
	if !ok {
		return AssetView{}, false
	}
	return i.assetView(row), true
}

// Dependencies lists, in ascending identifier order, the assets one asset
// depends on.
func (i *CryptoAssetInventory) Dependencies(id string) []string {
	i.mu.Lock()
	defer i.mu.Unlock()
	row, ok := i.assets[id]
	if !ok {
		return nil
	}
	return sortedSet(row.deps)
}

// Dependents lists, in ascending identifier order, the assets that depend on one
// asset.
func (i *CryptoAssetInventory) Dependents(id string) []string {
	i.mu.Lock()
	defer i.mu.Unlock()
	if _, ok := i.assets[id]; !ok {
		return nil
	}
	return sortedSet(i.reverse[id])
}

// DependencyCount reports how many dependencies one asset declares.
func (i *CryptoAssetInventory) DependencyCount(id string) int {
	i.mu.Lock()
	defer i.mu.Unlock()
	row, ok := i.assets[id]
	if !ok {
		return 0
	}
	return len(row.deps)
}

// AssetsByAlgorithm lists, in ascending identifier order, the assets that carry
// one algorithm.
func (i *CryptoAssetInventory) AssetsByAlgorithm(algorithm string) []string {
	i.mu.Lock()
	defer i.mu.Unlock()
	return sortedSet(i.byAlgorithm[algorithm])
}

// AssetsByKey lists, in ascending identifier order, the assets bound to one key
// identifier.
func (i *CryptoAssetInventory) AssetsByKey(keyID string) []string {
	i.mu.Lock()
	defer i.mu.Unlock()
	return sortedSet(i.byKey[keyID])
}

// Summary reports the shape of the inventory.
func (i *CryptoAssetInventory) Summary() Summary {
	i.mu.Lock()
	defer i.mu.Unlock()
	summary := Summary{Assets: len(i.assets), Revision: i.revision}
	algorithms := make(map[string]struct{})
	for _, row := range i.assets {
		summary.Dependencies += len(row.deps)
		if row.migrated {
			summary.Migrated++
		}
		if row.retired {
			summary.Retired++
		}
		if row.algorithm != "" {
			algorithms[row.algorithm] = struct{}{}
		}
	}
	summary.Algorithms = len(algorithms)
	return summary
}

// Stats reports the counters of the inventory.
func (i *CryptoAssetInventory) Stats() Stats {
	i.mu.Lock()
	defer i.mu.Unlock()
	stats := i.stats
	stats.AssetsHeld = len(i.assets)
	stats.Revision = i.revision
	return stats
}

// LastMigration reports the most recent accepted migration.
func (i *CryptoAssetInventory) LastMigration() MigrationReport {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.lastMigration
}

// LastAudit reports the most recent dependency audit.
func (i *CryptoAssetInventory) LastAudit() AuditReport {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.lastAudit
}

// RegisterAsset registers one cryptographic asset. The identifier, the algorithm
// and the kind must be non-empty, the identifier must be unique and the asset
// table must still have room. A new asset starts at generation one, is not
// retired and carries no dependencies.
func (i *CryptoAssetInventory) RegisterAsset(spec AssetSpec) (AssetView, error) {
	return AssetView{}, errNotImplemented
}

// UpdateAsset replaces the algorithm, the key binding and the owner of one
// asset. The asset must exist, must not be retired and the expected generation
// must equal the asset's current generation; the algorithm and the key
// identifier must be non-empty. The algorithm index and the key index move with
// the asset.
func (i *CryptoAssetInventory) UpdateAsset(id string, algorithm string, keyID string, expectedGeneration uint64) (AssetView, error) {
	return AssetView{}, errNotImplemented
}

// RotateKey rebinds one asset to a new key identifier and advances its key
// generation. The asset must exist, must not be retired and the key identifier
// must be non-empty.
func (i *CryptoAssetInventory) RotateKey(id string, keyID string) (AssetView, error) {
	return AssetView{}, errNotImplemented
}

// BeginMigration prepares one migration and binds the asset generation observed
// at preparation. The asset must exist and must not be retired.
func (i *CryptoAssetInventory) BeginMigration(id string) (MigrationTicket, error) {
	return MigrationTicket{}, errNotImplemented
}

// CommitMigration finishes one prepared migration. The ticket must still be
// pending and the asset generation bound at preparation must still be current;
// the target algorithm must be non-empty.
func (i *CryptoAssetInventory) CommitMigration(ticketID string, toAlgorithm string) (MigrationReport, error) {
	return MigrationReport{}, errNotImplemented
}

// MigrateAsset prepares and commits one migration in a single step.
func (i *CryptoAssetInventory) MigrateAsset(id string, toAlgorithm string) (MigrationReport, error) {
	return MigrationReport{}, errNotImplemented
}

// AddDependency records that one asset depends on another. Both assets must
// exist, the edge must be new, must not point at the asset itself, must not close
// a cycle and the dependency cap of the depending asset must still have room.
func (i *CryptoAssetInventory) AddDependency(asset string, dependsOn string) (DependencyView, error) {
	return DependencyView{}, errNotImplemented
}

// RemoveDependency drops one dependency edge that exists. The forward set and
// the reverse set move together.
func (i *CryptoAssetInventory) RemoveDependency(asset string, dependsOn string) (DependencyView, error) {
	return DependencyView{}, errNotImplemented
}

// RetireAsset retires one asset and releases the dependency edges it declared.
// The asset must exist, must not already be retired and must no longer have
// dependents.
func (i *CryptoAssetInventory) RetireAsset(id string) (RetireReport, error) {
	return RetireReport{}, errNotImplemented
}

// AuditDependencies reconciles the forward dependency sets with the reverse
// index and the algorithm and key indexes. A read-only pass never changes the
// revision.
func (i *CryptoAssetInventory) AuditDependencies() (AuditReport, error) {
	return AuditReport{}, errNotImplemented
}

// Snapshot exports the whole inventory as opaque bytes.
func (i *CryptoAssetInventory) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole inventory with one exported earlier. Bounds, the
// revision, the assets with their algorithm, key binding and generation, the
// dependency graph with both indexes and the counters are restored together. The
// asset and dependency caps gate new registrations only, so a payload is never
// rejected because its assets exceed its own cap and no asset is trimmed. A
// malformed payload is rejected atomically.
func (i *CryptoAssetInventory) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the inventory.
func (i *CryptoAssetInventory) Validate() error {
	return errNotImplemented
}

func (i *CryptoAssetInventory) assetView(row *assetRow) AssetView {
	return AssetView{
		ID:            row.id,
		Algorithm:     row.algorithm,
		Kind:          row.kind,
		Owner:         row.owner,
		KeyID:         row.keyID,
		KeyGeneration: row.keyGeneration,
		Generation:    row.generation,
		Dependencies:  len(row.deps),
		Dependents:    len(i.reverse[row.id]),
		Migrated:      row.migrated,
		Retired:       row.retired,
	}
}

func sortedSet(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for item := range set {
		out = append(out, item)
	}
	sort.Strings(out)
	return out
}
