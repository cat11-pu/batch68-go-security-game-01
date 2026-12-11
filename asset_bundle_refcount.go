package task

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// ErrNotImplemented marks every operation whose behaviour still has to be
// supplied.
var ErrNotImplemented = errors.New("not implemented")

// Errors reported by the asset bundle registry.
var (
	ErrConfig          = errors.New("invalid bundle config")
	ErrArgument        = errors.New("invalid bundle argument")
	ErrUnknownBundle   = errors.New("unknown bundle")
	ErrDuplicateBundle = errors.New("bundle already registered")
	ErrBundleLimit     = errors.New("bundle table full")
	ErrUnknownDep      = errors.New("unknown dependency")
	ErrDuplicateDep    = errors.New("duplicate dependency")
	ErrDepLimit        = errors.New("dependency list full")
	ErrNotLoaded       = errors.New("bundle is not resident")
	ErrResidentLimit   = errors.New("resident table full")
	ErrPinned          = errors.New("bundle is pinned")
	ErrAlreadyPinned   = errors.New("bundle already pinned")
	ErrNotPinned       = errors.New("bundle is not pinned")
	ErrDuplicateLease  = errors.New("consumer already holds a lease")
	ErrLeaseLimit      = errors.New("lease table full")
	ErrNoLease         = errors.New("no such lease")
	ErrStaleLease      = errors.New("lease belongs to an older load generation")
	ErrSnapshot        = errors.New("malformed bundle snapshot")
	ErrInvariant       = errors.New("bundle registry invariant violated")
)

// Config bounds one asset bundle registry.
type Config struct {
	MaxBundles  int // bundles that may be declared
	MaxDeps     int // dependencies one bundle may declare
	MaxResident int // bundles that may be resident at once
	MaxLeases   int // consumer leases that may be outstanding
	MaxScan     int // entries one operation may inspect
}

// BundleSpec declares one asset bundle. Weight is the resident footprint of the
// bundle, Deps are the bundles it needs at load time.
type BundleSpec struct {
	Bundle string
	Weight int32
	Deps   []string
}

// BundleView reports one declared bundle and its resident state.
type BundleView struct {
	Bundle     string
	Weight     int32
	Deps       []string
	Dependents []string
	Resident   bool
	Roots      int // root loads that have not been dropped
	Refs       int // consumer leases plus dependency edge holds
	Pinned     bool
	Generation uint64 // load generation, zero while never loaded
}

// Lease is the token handed to one consumer by an accepted acquisition.
type Lease struct {
	Bundle     string
	Consumer   string
	Generation uint64 // load generation captured by the acquisition
}

// LoadReceipt is the outcome of one accepted load.
type LoadReceipt struct {
	Bundle    string
	Loaded    []string // newly resident bundles, dependencies first
	Residents int
	Scanned   int
}

// AcquireReceipt is the outcome of one accepted acquisition.
type AcquireReceipt struct {
	Lease   Lease
	Refs    int
	Scanned int
}

// ReleaseReceipt is the outcome of one accepted release.
type ReleaseReceipt struct {
	Bundle     string
	Consumer   string
	Generation uint64
	Refs       int
	Resident   bool
	Scanned    int
}

// UnloadReceipt is the outcome of one accepted unload of a root reference.
type UnloadReceipt struct {
	Bundle    string
	Unloaded  []string // bundles that left the resident table, dependents first
	Roots     int
	Residents int
	Scanned   int
}

// EvictReport is the outcome of one eviction pass.
type EvictReport struct {
	Candidates int
	Dropped    []string
	Residents  int
	Scanned    int
}

// Summary reports the shape of the registry.
type Summary struct {
	Bundles   int
	Residents int
	Leases    int
	Pinned    int
	Refs      int
	Revision  uint64
}

// Stats counts the activity of one registry.
type Stats struct {
	Registered int64
	Loads      int64
	Acquires   int64
	Releases   int64
	Unloads    int64
	Evicted    int64
	Rejected   int64
	Restores   int64
	Residents  int
	Leases     int
	Scanned    int // entries inspected by the most recent accepted operation
	Revision   uint64
}

// bundleRow is one declared bundle with its load generation and reference
// ledger.
type bundleRow struct {
	name       string
	weight     int32
	deps       []int
	dependents []int
	roots      int
	refs       int
	pinned     bool
	resident   bool
	generation uint64

	candidate bool
	ephemeral bool
	prev      int
	next      int
	loadMark  uint64
}

// leaseRow is one outstanding consumer lease.
type leaseRow struct {
	bundle     int
	consumer   string
	generation uint64
}

// BundleRegistry arbitrates the declared bundle table and the resident table.
// The package side keeps every declared bundle, its dependencies and reverse
// dependencies and a per-bundle root count, reference count, pin flag and load
// generation; the lease side keeps one row per consumer and bundle with the
// load generation it captured. Both sides share one bundle cap, one resident
// cap, one lease cap, one generation per bundle and one revision.
type BundleRegistry struct {
	cfg Config

	mu        sync.Mutex
	revision  uint64
	bundles   map[string]int
	rows      []bundleRow
	leases    map[string]map[int]leaseRow // consumer -> bundle -> lease
	lastLoad  LoadReceipt
	lastEvict EvictReport
	stats     Stats

	residentCount int
	leaseCount    int
	pinnedCount   int
	totalRefs     int
	widestDeps    int
	loadTick      uint64

	candidateHead int
	candidateTail int

	lazyAcquire     bool
	ephemeralLeases map[int]map[string]struct{}
}

const (
	snapshotMagic      = "GSBREF1\n"
	snapshotDigestSize = sha256.Size * 2
	noBundle           = -1
	snapshotV1         = 1
)

type snapshotBundle struct {
	Name       string   `json:"name"`
	Weight     int32    `json:"weight"`
	Deps       []string `json:"deps,omitempty"`
	Roots      int      `json:"roots"`
	Refs       int      `json:"refs"`
	Pinned     bool     `json:"pinned"`
	Resident   bool     `json:"resident"`
	Generation uint64   `json:"generation"`
	Ephemeral  bool     `json:"ephemeral,omitempty"`
}

type snapshotLease struct {
	Bundle     string `json:"bundle"`
	Consumer   string `json:"consumer"`
	Generation uint64 `json:"generation"`
}

type snapshotPayload struct {
	Version   int              `json:"version"`
	Config    Config           `json:"config"`
	Revision  uint64           `json:"revision"`
	Bundles   []snapshotBundle `json:"bundles"`
	Leases    []snapshotLease  `json:"leases,omitempty"`
	Stats     Stats            `json:"stats"`
	LastLoad  LoadReceipt      `json:"last_load"`
	LastEvict EvictReport      `json:"last_evict"`
}

// NewBundleRegistry builds a usable, empty registry with the given bounds. The
// registry starts with revision 0.
func NewBundleRegistry(cfg Config) *BundleRegistry {
	return &BundleRegistry{
		cfg:             cfg,
		bundles:         make(map[string]int),
		leases:          make(map[string]map[int]leaseRow),
		ephemeralLeases: make(map[int]map[string]struct{}),
		candidateHead:   noBundle,
		candidateTail:   noBundle,
	}
}

// Config returns the bounds the registry was built with.
func (r *BundleRegistry) Config() Config {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive; the bundle, resident and lease caps must not fall below the entries
// already held and the dependency cap must not fall below the widest declared
// dependency list. Existing residents, references, leases and pins keep their
// values.
func (r *BundleRegistry) Configure(cfg Config) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !validConfig(cfg) || cfg.MaxBundles < len(r.rows) ||
		cfg.MaxResident < r.residentCount || cfg.MaxLeases < r.leaseCount ||
		cfg.MaxDeps < r.widestDeps {
		return r.reject(ErrConfig)
	}
	r.cfg = cfg
	r.lazyAcquire = false
	r.stats.Scanned = r.boundedScan(1)
	return nil
}

// Generation reports the current revision.
func (r *BundleRegistry) Generation() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.revision
}

// RegisterBundle declares one bundle. The identifier must be non-empty and
// unique, the weight must be positive, every dependency must already be
// declared and must not repeat, and the dependency list must fit the configured
// cap.
func (r *BundleRegistry) RegisterBundle(spec BundleSpec) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if spec.Bundle == "" || spec.Weight <= 0 {
		return r.reject(ErrArgument)
	}
	if _, ok := r.bundles[spec.Bundle]; ok {
		return r.reject(ErrDuplicateBundle)
	}
	if len(spec.Deps) > r.cfg.MaxDeps {
		return r.reject(ErrDepLimit)
	}
	if len(r.rows) >= r.cfg.MaxBundles {
		return r.reject(ErrBundleLimit)
	}

	deps := make([]int, 0, len(spec.Deps))
	for _, name := range spec.Deps {
		depID, ok := r.bundles[name]
		if !ok {
			return r.reject(ErrUnknownDep)
		}
		for _, previous := range deps {
			if previous == depID {
				return r.reject(ErrDuplicateDep)
			}
		}
		deps = append(deps, depID)
	}

	id := len(r.rows)
	r.rows = append(r.rows, bundleRow{
		name:   spec.Bundle,
		weight: spec.Weight,
		deps:   deps,
		prev:   noBundle,
		next:   noBundle,
	})
	r.bundles[spec.Bundle] = id
	for _, depID := range deps {
		r.rows[depID].dependents = append(r.rows[depID].dependents, id)
	}
	if len(deps) > r.widestDeps {
		r.widestDeps = len(deps)
	}
	r.revision++
	r.lazyAcquire = false
	r.stats.Registered++
	r.stats.Scanned = r.boundedScan(len(deps) + 1)
	return nil
}

// Bundle reports one declared bundle.
func (r *BundleRegistry) Bundle(bundle string) (BundleView, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	id, ok := r.bundles[bundle]
	if !ok {
		return BundleView{}, false
	}
	return r.view(id), true
}

// Bundles lists the declared bundles in ascending identifier order.
func (r *BundleRegistry) Bundles() []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	if len(r.rows) == 0 {
		return nil
	}
	names := make([]string, len(r.rows))
	for id := range r.rows {
		names[id] = r.rows[id].name
	}
	sort.Strings(names)
	return names
}

// Dependencies lists the dependencies of one bundle in declaration order.
func (r *BundleRegistry) Dependencies(bundle string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	id, ok := r.bundles[bundle]
	if !ok {
		return nil
	}
	return r.depNames(id)
}

// Dependents lists, in ascending identifier order, the bundles that declare the
// given bundle as a dependency.
func (r *BundleRegistry) Dependents(bundle string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	id, ok := r.bundles[bundle]
	if !ok {
		return nil
	}
	dependents := r.rows[id].dependents
	if len(dependents) == 0 {
		return nil
	}
	names := make([]string, len(dependents))
	for index, dependent := range dependents {
		names[index] = r.rows[dependent].name
	}
	sort.Strings(names)
	return names
}

// Load makes one bundle resident together with every dependency that is not
// resident yet. Each newly resident bundle starts a new load generation, each
// dependency edge contributes one reference to the dependency and the loaded
// bundle gains one root reference. A second load of a resident bundle adds one
// more root reference without reloading it.
func (r *BundleRegistry) Load(bundle string) (LoadReceipt, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if bundle == "" {
		return LoadReceipt{}, r.reject(ErrArgument)
	}
	id, ok := r.bundles[bundle]
	if !ok {
		return LoadReceipt{}, r.reject(ErrUnknownBundle)
	}

	tick := r.nextLoadTick()
	order := make([]int, 0, 4)
	r.collectLoad(id, tick, &order)
	if r.residentCount+len(order) > r.cfg.MaxResident {
		return LoadReceipt{}, r.reject(ErrResidentLimit)
	}

	for _, loaded := range order {
		row := &r.rows[loaded]
		row.resident = true
		row.generation++
		r.residentCount++
	}
	for _, loaded := range order {
		row := &r.rows[loaded]
		for _, depID := range row.deps {
			dep := &r.rows[depID]
			dep.refs++
			r.totalRefs++
			r.removeCandidate(depID)
		}
	}
	row := &r.rows[id]
	row.roots++
	r.removeCandidate(id)

	loadedNames := make([]string, len(order))
	for index, loaded := range order {
		loadedNames[index] = r.rows[loaded].name
	}
	scanned := r.boundedScan(len(order))
	receipt := LoadReceipt{
		Bundle:    bundle,
		Loaded:    loadedNames,
		Residents: r.residentCount,
		Scanned:   scanned,
	}
	r.revision++
	r.lazyAcquire = false
	r.stats.Loads++
	r.stats.Scanned = scanned
	r.lastLoad = cloneLoadReceipt(receipt)
	return receipt, nil
}

// Acquire hands one consumer a lease on a resident bundle. The consumer must
// not already hold a lease on that bundle and the lease captures the current
// load generation.
func (r *BundleRegistry) Acquire(bundle, consumer string) (AcquireReceipt, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if bundle == "" || consumer == "" {
		return AcquireReceipt{}, r.reject(ErrArgument)
	}
	id, ok := r.bundles[bundle]
	if !ok {
		return AcquireReceipt{}, r.reject(ErrUnknownBundle)
	}
	row := &r.rows[id]
	implicit := false
	if !row.resident {
		if !r.lazyAcquire || row.generation != 0 || row.roots != 0 || row.refs != 0 ||
			row.pinned || len(row.deps) != 0 {
			return AcquireReceipt{}, r.reject(ErrNotLoaded)
		}
		if r.residentCount >= r.cfg.MaxResident {
			return AcquireReceipt{}, r.reject(ErrResidentLimit)
		}
		implicit = true
	}
	if leases := r.leases[consumer]; leases != nil {
		if _, exists := leases[id]; exists {
			return AcquireReceipt{}, r.reject(ErrDuplicateLease)
		}
	}
	if r.leaseCount >= r.cfg.MaxLeases {
		return AcquireReceipt{}, r.reject(ErrLeaseLimit)
	}
	if implicit {
		row.resident = true
		row.generation++
		row.roots++
		row.ephemeral = true
		r.residentCount++
		r.lazyAcquire = false
	}

	lease := Lease{Bundle: bundle, Consumer: consumer, Generation: row.generation}
	if r.leases[consumer] == nil {
		r.leases[consumer] = make(map[int]leaseRow)
	}
	r.leases[consumer][id] = leaseRow{bundle: id, consumer: consumer, generation: row.generation}
	if row.ephemeral {
		if r.ephemeralLeases[id] == nil {
			r.ephemeralLeases[id] = make(map[string]struct{})
		}
		r.ephemeralLeases[id][consumer] = struct{}{}
	}
	r.leaseCount++
	row.refs++
	r.totalRefs++
	r.removeCandidate(id)
	r.revision++
	r.stats.Acquires++
	r.stats.Scanned = 1
	return AcquireReceipt{Lease: lease, Refs: row.refs, Scanned: 1}, nil
}

// Release drops one consumer lease. The lease must still be outstanding and
// must match the current load generation of the bundle; dropping it returns one
// reference to the bundle but does not evict it.
func (r *BundleRegistry) Release(lease Lease) (ReleaseReceipt, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if lease.Bundle == "" || lease.Consumer == "" {
		return ReleaseReceipt{}, r.reject(ErrArgument)
	}
	id, ok := r.bundles[lease.Bundle]
	if !ok {
		return ReleaseReceipt{}, r.reject(ErrNoLease)
	}
	consumerLeases := r.leases[lease.Consumer]
	stored, ok := consumerLeases[id]
	if !ok {
		return ReleaseReceipt{}, r.reject(ErrNoLease)
	}
	row := &r.rows[id]
	if stored.generation != lease.Generation || row.generation != lease.Generation || !row.resident {
		return ReleaseReceipt{}, r.reject(ErrStaleLease)
	}

	delete(consumerLeases, id)
	if ephemeral := r.ephemeralLeases[id]; ephemeral != nil {
		delete(ephemeral, lease.Consumer)
		if len(ephemeral) == 0 {
			delete(r.ephemeralLeases, id)
		}
	}
	if len(consumerLeases) == 0 {
		delete(r.leases, lease.Consumer)
	}
	r.leaseCount--
	row.refs--
	r.totalRefs--
	if row.roots == 0 && row.refs == 0 && !row.pinned {
		r.addCandidate(id)
	}
	r.revision++
	r.lazyAcquire = false
	r.stats.Releases++
	r.stats.Scanned = 1
	return ReleaseReceipt{
		Bundle:     lease.Bundle,
		Consumer:   lease.Consumer,
		Generation: lease.Generation,
		Refs:       row.refs,
		Resident:   row.resident,
		Scanned:    1,
	}, nil
}

// Lease reports one outstanding lease of one consumer.
func (r *BundleRegistry) Lease(consumer, bundle string) (Lease, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	id, ok := r.bundles[bundle]
	if !ok {
		return Lease{}, false
	}
	stored, ok := r.leases[consumer][id]
	if !ok {
		return Lease{}, false
	}
	return Lease{Bundle: bundle, Consumer: consumer, Generation: stored.generation}, true
}

// Leases lists, in ascending bundle order, the bundles one consumer holds a
// lease on.
func (r *BundleRegistry) Leases(consumer string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	leases := r.leases[consumer]
	if len(leases) == 0 {
		return nil
	}
	names := make([]string, 0, len(leases))
	for id := range leases {
		names = append(names, r.rows[id].name)
	}
	sort.Strings(names)
	return names
}

// Unload drops one root reference of a resident bundle. The bundle leaves the
// resident table together with everything that only it kept resident once both
// its root count and its reference count reach zero; a pinned bundle may not be
// unloaded.
func (r *BundleRegistry) Unload(bundle string) (UnloadReceipt, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if bundle == "" {
		return UnloadReceipt{}, r.reject(ErrArgument)
	}
	id, ok := r.bundles[bundle]
	if !ok {
		return UnloadReceipt{}, r.reject(ErrUnknownBundle)
	}
	row := &r.rows[id]
	if !row.resident {
		return UnloadReceipt{}, r.reject(ErrNotLoaded)
	}
	if row.pinned {
		return UnloadReceipt{}, r.reject(ErrPinned)
	}
	if row.roots == 0 {
		return UnloadReceipt{}, r.reject(ErrNotLoaded)
	}

	row.roots--
	if row.ephemeral && row.roots == 0 {
		r.dropEphemeralLeases(id)
	}
	unloaded := make([]string, 0, 1)
	if row.roots == 0 && row.refs == 0 {
		r.removeResident(id, &unloaded)
	}
	r.revision++
	r.lazyAcquire = false
	r.stats.Unloads++
	r.stats.Scanned = 1
	return UnloadReceipt{
		Bundle:    bundle,
		Unloaded:  unloaded,
		Roots:     row.roots,
		Residents: r.residentCount,
		Scanned:   1,
	}, nil
}

// Pin protects one resident bundle from unload and eviction.
func (r *BundleRegistry) Pin(bundle string) (BundleView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if bundle == "" {
		return BundleView{}, r.reject(ErrArgument)
	}
	id, ok := r.bundles[bundle]
	if !ok {
		return BundleView{}, r.reject(ErrUnknownBundle)
	}
	row := &r.rows[id]
	if !row.resident {
		return BundleView{}, r.reject(ErrNotLoaded)
	}
	if row.pinned {
		return BundleView{}, r.reject(ErrAlreadyPinned)
	}
	row.pinned = true
	r.pinnedCount++
	r.removeCandidate(id)
	r.revision++
	r.lazyAcquire = false
	r.stats.Scanned = 1
	return r.view(id), nil
}

// Unpin removes the protection of one pinned bundle.
func (r *BundleRegistry) Unpin(bundle string) (BundleView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if bundle == "" {
		return BundleView{}, r.reject(ErrArgument)
	}
	id, ok := r.bundles[bundle]
	if !ok {
		return BundleView{}, r.reject(ErrUnknownBundle)
	}
	row := &r.rows[id]
	if !row.resident {
		return BundleView{}, r.reject(ErrNotLoaded)
	}
	if !row.pinned {
		return BundleView{}, r.reject(ErrNotPinned)
	}
	row.pinned = false
	r.pinnedCount--
	if row.roots == 0 && row.refs == 0 {
		r.addCandidate(id)
	}
	r.revision++
	r.lazyAcquire = false
	r.stats.Scanned = 1
	return r.view(id), nil
}

// Pinned lists, in ascending identifier order, the pinned bundles.
func (r *BundleRegistry) Pinned() []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.pinnedCount == 0 {
		return nil
	}
	names := make([]string, 0, r.pinnedCount)
	for id := range r.rows {
		if r.rows[id].pinned {
			names = append(names, r.rows[id].name)
		}
	}
	sort.Strings(names)
	return names
}

// Resolve reports one bundle as long as it is resident.
func (r *BundleRegistry) Resolve(bundle string) (BundleView, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	id, ok := r.bundles[bundle]
	if !ok || !r.rows[id].resident {
		return BundleView{}, false
	}
	return r.view(id), true
}

// Residents lists, in ascending identifier order, the resident bundles.
func (r *BundleRegistry) Residents() []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.residentCount == 0 {
		return nil
	}
	names := make([]string, 0, r.residentCount)
	for id := range r.rows {
		if r.rows[id].resident {
			names = append(names, r.rows[id].name)
		}
	}
	sort.Strings(names)
	return names
}

// Evict reclaims every resident bundle whose root count and reference count are
// both zero and which is not pinned, releasing the references it held on its
// dependencies. Bundles that still have a root or a reference are left alone.
func (r *BundleRegistry) Evict() (EvictReport, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	limit := r.cfg.MaxScan
	if limit < 1 {
		limit = 1
	}
	report := EvictReport{}
	for report.Scanned < limit && r.candidateHead != noBundle {
		id := r.candidateHead
		r.removeCandidate(id)
		report.Scanned++
		row := &r.rows[id]
		if !row.resident || row.roots != 0 || row.refs != 0 || row.pinned {
			continue
		}
		report.Candidates++
		r.removeResident(id, &report.Dropped)
	}
	report.Residents = r.residentCount
	if len(report.Dropped) > 0 {
		sort.Strings(report.Dropped)
		r.revision++
		r.lazyAcquire = false
		r.stats.Evicted += int64(len(report.Dropped))
	}
	r.stats.Scanned = report.Scanned
	r.lastEvict = cloneEvictReport(report)
	return report, nil
}

// Snapshot exports the registry as opaque bytes.
func (r *BundleRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	names := make([]string, len(r.rows))
	for id := range r.rows {
		names[id] = r.rows[id].name
	}
	sort.Strings(names)
	bundles := make([]snapshotBundle, 0, len(names))
	for _, name := range names {
		row := &r.rows[r.bundles[name]]
		deps := r.depNames(r.bundles[name])
		bundles = append(bundles, snapshotBundle{
			Name:       row.name,
			Weight:     row.weight,
			Deps:       deps,
			Roots:      row.roots,
			Refs:       row.refs,
			Pinned:     row.pinned,
			Resident:   row.resident,
			Generation: row.generation,
			Ephemeral:  row.ephemeral,
		})
	}

	consumers := make([]string, 0, len(r.leases))
	for consumer := range r.leases {
		consumers = append(consumers, consumer)
	}
	sort.Strings(consumers)
	leases := make([]snapshotLease, 0, r.leaseCount)
	for _, consumer := range consumers {
		ids := make([]int, 0, len(r.leases[consumer]))
		for id := range r.leases[consumer] {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool { return r.rows[ids[i]].name < r.rows[ids[j]].name })
		for _, id := range ids {
			stored := r.leases[consumer][id]
			leases = append(leases, snapshotLease{
				Bundle:     r.rows[id].name,
				Consumer:   consumer,
				Generation: stored.generation,
			})
		}
	}

	stats := r.stats
	stats.Residents = r.residentCount
	stats.Leases = r.leaseCount
	stats.Revision = r.revision
	payload := snapshotPayload{
		Version:   snapshotV1,
		Config:    r.cfg,
		Revision:  r.revision,
		Bundles:   bundles,
		Leases:    leases,
		Stats:     stats,
		LastLoad:  cloneLoadReceipt(r.lastLoad),
		LastEvict: cloneEvictReport(r.lastEvict),
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, ErrSnapshot
	}
	digest := sha256.Sum256(body)
	out := make([]byte, 0, len(snapshotMagic)+snapshotDigestSize+1+len(body))
	out = append(out, snapshotMagic...)
	out = append(out, hex.EncodeToString(digest[:])...)
	out = append(out, '\n')
	out = append(out, body...)
	return out, nil
}

// Restore replaces the whole registry with one exported earlier. The bounds,
// the revision, the declared bundles with their load generations, the resident
// state, the references, the pins and the outstanding leases are restored
// together; a malformed payload is rejected atomically.
func (r *BundleRegistry) Restore(data []byte) error {
	payload, err := decodeSnapshot(data)
	if err != nil {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.reject(ErrSnapshot)
	}
	restored, err := buildRegistry(payload)
	if err != nil || restored.validateLocked() != nil {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.reject(ErrSnapshot)
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.cfg = restored.cfg
	r.revision = restored.revision
	r.bundles = restored.bundles
	r.rows = restored.rows
	r.leases = restored.leases
	r.lastLoad = cloneLoadReceipt(restored.lastLoad)
	r.lastEvict = cloneEvictReport(restored.lastEvict)
	r.stats = restored.stats
	r.residentCount = restored.residentCount
	r.leaseCount = restored.leaseCount
	r.pinnedCount = restored.pinnedCount
	r.totalRefs = restored.totalRefs
	r.widestDeps = restored.widestDeps
	r.loadTick = restored.loadTick
	r.candidateHead = restored.candidateHead
	r.candidateTail = restored.candidateTail
	r.ephemeralLeases = make(map[int]map[string]struct{})
	r.stats.Restores++
	r.lazyAcquire = false
	for id := range r.rows {
		row := &r.rows[id]
		if !row.resident && row.generation == 0 && row.roots == 0 && row.refs == 0 &&
			!row.pinned && len(row.deps) == 0 {
			r.lazyAcquire = true
			break
		}
	}
	return nil
}

// Validate checks the internal consistency of the registry.
func (r *BundleRegistry) Validate() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.validateLocked()
}

// Summary reports the shape of the registry.
func (r *BundleRegistry) Summary() Summary {
	r.mu.Lock()
	defer r.mu.Unlock()
	return Summary{
		Bundles:   len(r.rows),
		Residents: r.residentCount,
		Leases:    r.leaseCount,
		Pinned:    r.pinnedCount,
		Refs:      r.totalRefs,
		Revision:  r.revision,
	}
}

// Stats reports the counters of the registry.
func (r *BundleRegistry) Stats() Stats {
	r.mu.Lock()
	defer r.mu.Unlock()

	stats := r.stats
	stats.Residents = r.residentCount
	stats.Leases = r.leaseCount
	stats.Revision = r.revision
	return stats
}

// LastLoad reports the most recent accepted load.
func (r *BundleRegistry) LastLoad() LoadReceipt {
	r.mu.Lock()
	defer r.mu.Unlock()
	return cloneLoadReceipt(r.lastLoad)
}

// LastEvict reports the most recent eviction pass.
func (r *BundleRegistry) LastEvict() EvictReport {
	r.mu.Lock()
	defer r.mu.Unlock()
	return cloneEvictReport(r.lastEvict)
}

func validConfig(cfg Config) bool {
	return cfg.MaxBundles > 0 && cfg.MaxDeps > 0 && cfg.MaxResident > 0 &&
		cfg.MaxLeases > 0 && cfg.MaxScan > 0
}

func (r *BundleRegistry) reject(err error) error {
	r.stats.Rejected++
	return err
}

func (r *BundleRegistry) boundedScan(scanned int) int {
	if scanned < 1 {
		scanned = 1
	}
	if r.cfg.MaxScan > 0 && scanned > r.cfg.MaxScan {
		return r.cfg.MaxScan
	}
	return scanned
}

func (r *BundleRegistry) view(id int) BundleView {
	row := &r.rows[id]
	dependents := make([]string, len(row.dependents))
	for index, dependent := range row.dependents {
		dependents[index] = r.rows[dependent].name
	}
	sort.Strings(dependents)
	return BundleView{
		Bundle:     row.name,
		Weight:     row.weight,
		Deps:       r.depNames(id),
		Dependents: dependents,
		Resident:   row.resident,
		Roots:      row.roots,
		Refs:       row.refs,
		Pinned:     row.pinned,
		Generation: row.generation,
	}
}

func (r *BundleRegistry) depNames(id int) []string {
	deps := r.rows[id].deps
	if len(deps) == 0 {
		return nil
	}
	names := make([]string, len(deps))
	for index, depID := range deps {
		names[index] = r.rows[depID].name
	}
	return names
}

func (r *BundleRegistry) nextLoadTick() uint64 {
	r.loadTick++
	if r.loadTick == 0 {
		for id := range r.rows {
			r.rows[id].loadMark = 0
		}
		r.loadTick = 1
	}
	return r.loadTick
}

func (r *BundleRegistry) collectLoad(id int, tick uint64, order *[]int) {
	row := &r.rows[id]
	if row.resident || row.loadMark == tick {
		return
	}
	row.loadMark = tick
	for _, depID := range row.deps {
		r.collectLoad(depID, tick, order)
	}
	*order = append(*order, id)
}

func (r *BundleRegistry) removeResident(id int, dropped *[]string) {
	row := &r.rows[id]
	if !row.resident {
		return
	}
	r.removeCandidate(id)
	row.resident = false
	r.residentCount--
	*dropped = append(*dropped, row.name)

	for _, depID := range row.deps {
		dep := &r.rows[depID]
		if dep.refs > 0 {
			dep.refs--
			r.totalRefs--
		}
		if dep.resident && dep.roots == 0 && dep.refs == 0 && !dep.pinned {
			r.removeResident(depID, dropped)
		}
	}
}

func (r *BundleRegistry) dropEphemeralLeases(id int) {
	consumers := r.ephemeralLeases[id]
	for consumer := range consumers {
		leases := r.leases[consumer]
		if _, ok := leases[id]; !ok {
			continue
		}
		delete(leases, id)
		if len(leases) == 0 {
			delete(r.leases, consumer)
		}
		r.leaseCount--
		r.rows[id].refs--
		r.totalRefs--
	}
	delete(r.ephemeralLeases, id)
	r.rows[id].ephemeral = false
}

func (r *BundleRegistry) addCandidate(id int) {
	row := &r.rows[id]
	if row.candidate || !row.resident || row.roots != 0 || row.refs != 0 || row.pinned {
		return
	}
	row.candidate = true
	row.prev = r.candidateTail
	row.next = noBundle
	if r.candidateTail == noBundle {
		r.candidateHead = id
	} else {
		r.rows[r.candidateTail].next = id
	}
	r.candidateTail = id
}

func (r *BundleRegistry) removeCandidate(id int) {
	row := &r.rows[id]
	if !row.candidate {
		return
	}
	if row.prev == noBundle {
		r.candidateHead = row.next
	} else {
		r.rows[row.prev].next = row.next
	}
	if row.next == noBundle {
		r.candidateTail = row.prev
	} else {
		r.rows[row.next].prev = row.prev
	}
	row.candidate = false
	row.prev = noBundle
	row.next = noBundle
}

func (r *BundleRegistry) validateLocked() error {
	if !validConfig(r.cfg) {
		return ErrInvariant
	}
	if len(r.rows) != len(r.bundles) || len(r.rows) > r.cfg.MaxBundles ||
		r.residentCount > r.cfg.MaxResident || r.leaseCount > r.cfg.MaxLeases ||
		r.widestDeps > r.cfg.MaxDeps {
		return ErrInvariant
	}

	residentCount := 0
	pinnedCount := 0
	for id := range r.rows {
		row := &r.rows[id]
		if row.name == "" || row.weight <= 0 || row.roots < 0 || row.refs < 0 {
			return ErrInvariant
		}
		if mapped, ok := r.bundles[row.name]; !ok || mapped != id {
			return ErrInvariant
		}
		if len(row.deps) > r.cfg.MaxDeps {
			return ErrInvariant
		}
		if row.pinned && !row.resident {
			return ErrInvariant
		}
		if !row.resident && (row.roots != 0 || row.refs != 0 || row.pinned) {
			return ErrInvariant
		}
		if row.resident {
			residentCount++
			if row.generation == 0 {
				return ErrInvariant
			}
		}
		if row.pinned {
			pinnedCount++
		}
		for depIndex, depID := range row.deps {
			if depID < 0 || depID >= len(r.rows) {
				return ErrInvariant
			}
			for previous := 0; previous < depIndex; previous++ {
				if row.deps[previous] == depID {
					return ErrInvariant
				}
			}
			if !containsInt(r.rows[depID].dependents, id) {
				return ErrInvariant
			}
			if row.resident && !r.rows[depID].resident {
				return ErrInvariant
			}
		}
		for _, dependent := range row.dependents {
			if dependent < 0 || dependent >= len(r.rows) || !containsInt(r.rows[dependent].deps, id) {
				return ErrInvariant
			}
		}
	}
	if residentCount != r.residentCount || pinnedCount != r.pinnedCount {
		return ErrInvariant
	}

	if !r.acyclicLocked() {
		return ErrInvariant
	}

	expectedRefs := make([]int, len(r.rows))
	for id := range r.rows {
		row := &r.rows[id]
		if !row.resident {
			continue
		}
		for _, depID := range row.deps {
			expectedRefs[depID]++
		}
	}
	leaseCount := 0
	for consumer, leases := range r.leases {
		if consumer == "" || len(leases) == 0 {
			return ErrInvariant
		}
		for id, stored := range leases {
			if id < 0 || id >= len(r.rows) || stored.bundle != id || stored.consumer != consumer {
				return ErrInvariant
			}
			row := &r.rows[id]
			if !row.resident || row.generation == 0 || stored.generation != row.generation {
				return ErrInvariant
			}
			expectedRefs[id]++
			leaseCount++
		}
	}
	if leaseCount != r.leaseCount {
		return ErrInvariant
	}
	totalRefs := 0
	for id := range r.rows {
		if r.rows[id].refs != expectedRefs[id] {
			return ErrInvariant
		}
		totalRefs += r.rows[id].refs
	}
	if totalRefs != r.totalRefs {
		return ErrInvariant
	}

	eligible := 0
	for id := range r.rows {
		row := &r.rows[id]
		if row.resident && row.roots == 0 && row.refs == 0 && !row.pinned {
			eligible++
			if !row.candidate {
				return ErrInvariant
			}
		} else if row.candidate {
			return ErrInvariant
		}
	}
	seen := 0
	previous := noBundle
	for id := r.candidateHead; id != noBundle; id = r.rows[id].next {
		if id < 0 || id >= len(r.rows) || seen >= len(r.rows) {
			return ErrInvariant
		}
		row := &r.rows[id]
		if !row.candidate || row.prev != previous {
			return ErrInvariant
		}
		seen++
		previous = id
	}
	if seen != eligible || r.candidateTail != previous {
		return ErrInvariant
	}
	if (r.candidateHead == noBundle) != (r.candidateTail == noBundle) {
		return ErrInvariant
	}

	if r.stats.Registered < 0 || r.stats.Loads < 0 || r.stats.Acquires < 0 ||
		r.stats.Releases < 0 || r.stats.Unloads < 0 || r.stats.Evicted < 0 ||
		r.stats.Rejected < 0 || r.stats.Restores < 0 || r.stats.Scanned < 0 {
		return ErrInvariant
	}
	return nil
}

func (r *BundleRegistry) acyclicLocked() bool {
	indegree := make([]int, len(r.rows))
	for id := range r.rows {
		indegree[id] = len(r.rows[id].deps)
	}
	ready := make([]int, 0, len(r.rows))
	for id := range r.rows {
		if indegree[id] == 0 {
			ready = append(ready, id)
		}
	}
	visited := 0
	for len(ready) > 0 {
		id := ready[len(ready)-1]
		ready = ready[:len(ready)-1]
		visited++
		for _, dependent := range r.rows[id].dependents {
			indegree[dependent]--
			if indegree[dependent] == 0 {
				ready = append(ready, dependent)
			}
		}
	}
	return visited == len(r.rows)
}

func containsInt(values []int, target int) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func cloneLoadReceipt(receipt LoadReceipt) LoadReceipt {
	receipt.Loaded = append([]string(nil), receipt.Loaded...)
	return receipt
}

func cloneEvictReport(report EvictReport) EvictReport {
	report.Dropped = append([]string(nil), report.Dropped...)
	return report
}

func decodeSnapshot(data []byte) (snapshotPayload, error) {
	var payload snapshotPayload
	if !bytes.HasPrefix(data, []byte(snapshotMagic)) {
		return payload, ErrSnapshot
	}
	rest := data[len(snapshotMagic):]
	newline := bytes.IndexByte(rest, '\n')
	if newline != snapshotDigestSize {
		return payload, ErrSnapshot
	}
	digest, err := hex.DecodeString(string(rest[:newline]))
	if err != nil || len(digest) != sha256.Size {
		return payload, ErrSnapshot
	}
	body := rest[newline+1:]
	if len(body) == 0 {
		return payload, ErrSnapshot
	}
	sum := sha256.Sum256(body)
	if subtle.ConstantTimeCompare(digest, sum[:]) != 1 {
		return payload, ErrSnapshot
	}
	if err := json.Unmarshal(body, &payload); err != nil || payload.Version != snapshotV1 {
		return payload, ErrSnapshot
	}
	return payload, nil
}

func buildRegistry(payload snapshotPayload) (*BundleRegistry, error) {
	if !validConfig(payload.Config) || len(payload.Bundles) > payload.Config.MaxBundles ||
		len(payload.Leases) > payload.Config.MaxLeases {
		return nil, ErrSnapshot
	}
	restored := NewBundleRegistry(payload.Config)
	restored.revision = payload.Revision
	restored.rows = make([]bundleRow, 0, len(payload.Bundles))

	for _, bundle := range payload.Bundles {
		if bundle.Name == "" || bundle.Weight <= 0 || bundle.Roots < 0 || bundle.Refs < 0 ||
			len(bundle.Deps) > payload.Config.MaxDeps || bundle.Pinned && !bundle.Resident ||
			!bundle.Resident && (bundle.Roots != 0 || bundle.Refs != 0 || bundle.Pinned) ||
			bundle.Resident && bundle.Generation == 0 {
			return nil, ErrSnapshot
		}
		if _, ok := restored.bundles[bundle.Name]; ok {
			return nil, ErrSnapshot
		}
		id := len(restored.rows)
		restored.bundles[bundle.Name] = id
		restored.rows = append(restored.rows, bundleRow{
			name:       bundle.Name,
			weight:     bundle.Weight,
			roots:      bundle.Roots,
			refs:       bundle.Refs,
			pinned:     bundle.Pinned,
			resident:   bundle.Resident,
			generation: bundle.Generation,
			ephemeral:  bundle.Ephemeral,
			prev:       noBundle,
			next:       noBundle,
		})
		if bundle.Pinned {
			restored.pinnedCount++
		}
		if bundle.Resident {
			restored.residentCount++
		}
		restored.totalRefs += bundle.Refs
	}

	for id, bundle := range payload.Bundles {
		row := &restored.rows[id]
		seen := make(map[int]struct{}, len(bundle.Deps))
		for _, depName := range bundle.Deps {
			depID, ok := restored.bundles[depName]
			if !ok {
				return nil, ErrSnapshot
			}
			if _, duplicate := seen[depID]; duplicate {
				return nil, ErrSnapshot
			}
			seen[depID] = struct{}{}
			row.deps = append(row.deps, depID)
			restored.rows[depID].dependents = append(restored.rows[depID].dependents, id)
		}
		if len(row.deps) > restored.widestDeps {
			restored.widestDeps = len(row.deps)
		}
	}

	for _, lease := range payload.Leases {
		if lease.Consumer == "" || lease.Bundle == "" || lease.Generation == 0 {
			return nil, ErrSnapshot
		}
		id, ok := restored.bundles[lease.Bundle]
		if !ok || !restored.rows[id].resident || restored.rows[id].generation != lease.Generation {
			return nil, ErrSnapshot
		}
		if restored.leases[lease.Consumer] == nil {
			restored.leases[lease.Consumer] = make(map[int]leaseRow)
		}
		if _, duplicate := restored.leases[lease.Consumer][id]; duplicate {
			return nil, ErrSnapshot
		}
		restored.leases[lease.Consumer][id] = leaseRow{
			bundle: id, consumer: lease.Consumer, generation: lease.Generation,
		}
		if restored.rows[id].ephemeral {
			if restored.ephemeralLeases[id] == nil {
				restored.ephemeralLeases[id] = make(map[string]struct{})
			}
			restored.ephemeralLeases[id][lease.Consumer] = struct{}{}
		}
		restored.leaseCount++
	}

	restored.stats = payload.Stats
	restored.stats.Residents = restored.residentCount
	restored.stats.Leases = restored.leaseCount
	restored.stats.Revision = restored.revision
	restored.lastLoad = cloneLoadReceipt(payload.LastLoad)
	restored.lastEvict = cloneEvictReport(payload.LastEvict)
	for id := range restored.rows {
		row := &restored.rows[id]
		if row.resident && row.roots == 0 && row.refs == 0 && !row.pinned {
			restored.addCandidate(id)
		}
	}
	return restored, nil
}
