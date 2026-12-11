package task

import (
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
)

// Errors reported by the id map guard.
var (
	ErrInvalidArgument   = errors.New("invalid argument")
	ErrNamespaceExists   = errors.New("namespace already registered")
	ErrNamespaceNotFound = errors.New("namespace not found")
	ErrNamespaceInUse    = errors.New("namespace still has children or mappings")
	ErrNamespaceFrozen   = errors.New("namespace is frozen")
	ErrParentCycle       = errors.New("parent would create a cycle")
	ErrMappingExists     = errors.New("inner id range already mapped")
	ErrMappingOverlap    = errors.New("id range overlaps an existing mapping")
	ErrMappingNotFound   = errors.New("id mapping not found")
	ErrMappingCap        = errors.New("id mapping capacity exhausted")
	ErrOutOfParentRange  = errors.New("outer range is not covered by the parent namespace")
	ErrIDUnmapped        = errors.New("id is not mapped")
	ErrStaleGeneration   = errors.New("namespace generation is stale")
	ErrBadSnapshot       = errors.New("malformed snapshot")
)

// Namespace states kept by the guard.
const (
	NamespaceActive = "active"
	NamespaceFrozen = "frozen"
)

// GuardConfig bounds one id map guard.
type GuardConfig struct {
	MaxNamespaces           int
	MaxMappings             int
	MaxMappingsPerNamespace int
	MaxComparisons          int
}

// Namespace is the externally visible state of one user namespace.
type Namespace struct {
	ID         string
	Parent     string
	Generation uint64
	State      string
	Mappings   int
	Extent     uint64
}

// Mapping is one inner to outer id range.
type Mapping struct {
	Namespace  string
	InnerStart uint32
	OuterStart uint32
	Count      uint32
}

// GuardStats counts the activity of one guard.
type GuardStats struct {
	Namespaces  int
	Mappings    int
	Frozen      int
	Reparents   int
	Translates  int
	Reverses    int
	Rejected    int
	Comparisons int
}

// IDMapGuard owns nested user namespaces and the id ranges mapped in each of
// them.
type IDMapGuard struct {
	mu     sync.RWMutex
	cfg    GuardConfig
	seq    atomic.Uint64
	spaces map[string]*namespaceEntry

	mappingCount atomic.Int64
	counters     guardCounters
}

// guardCounters keeps independently updated counters out of the namespace
// critical sections. Namespaces and Mappings are current counts; the remaining
// fields are lifetime counters.
type guardCounters struct {
	namespaces  atomic.Int64
	frozen      atomic.Int64
	reparents   atomic.Int64
	translates  atomic.Int64
	reverses    atomic.Int64
	rejected    atomic.Int64
	comparisons atomic.Int64
}

// mappingRange is the compact internal form of Mapping. The namespace id is
// owned by namespaceEntry, which also avoids repeating it on every range.
type mappingRange struct {
	innerStart uint32
	outerStart uint32
	count      uint32
}

// outerSpan is a merged union of adjacent or touching outer ranges.
type outerSpan struct {
	start uint64
	end   uint64
}

// namespaceEntry is one namespace, its ordered mappings and its child list.
// Topology is guarded by IDMapGuard.mu; mappings and generation are guarded by
// mu as well so unrelated namespaces can be changed concurrently.
type namespaceEntry struct {
	mu            sync.RWMutex
	space         Namespace
	byInner       []mappingRange
	byOuter       []mappingRange
	coverage      []outerSpan
	coverageDirty bool
	childCount    int
	childRanges   int
	childOuterMin uint64
	childOuterMax uint64
	// priorParent keeps the edge removed by the last reparent. It lets the
	// guard reject moving a former ancestor back under a namespace that was
	// detached from it, even though that edge is no longer live.
	priorParent string
	firstChild  *namespaceEntry
	lastChild   *namespaceEntry
	prevSibling *namespaceEntry
	nextSibling *namespaceEntry
}

// NewIDMapGuard builds an empty guard with the given bounds.
func NewIDMapGuard(cfg GuardConfig) *IDMapGuard {
	g := &IDMapGuard{
		cfg:    cfg,
		spaces: make(map[string]*namespaceEntry, initialMapCapacity(cfg.MaxNamespaces)),
	}
	g.seq.Store(1)
	return g
}

func initialMapCapacity(maxNamespaces int) int {
	switch {
	case maxNamespaces <= 0:
		return 0
	case maxNamespaces > 65536:
		return 65536
	default:
		return maxNamespaces
	}
}

// Configure replaces the bounds of the guard.
func (g *IDMapGuard) Configure(cfg GuardConfig) error {
	if !validGuardConfig(cfg) {
		return ErrInvalidArgument
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if len(g.spaces) > cfg.MaxNamespaces || int(g.mappingCount.Load()) > cfg.MaxMappings {
		return ErrInvalidArgument
	}
	for _, e := range g.spaces {
		if len(e.byInner) > cfg.MaxMappingsPerNamespace {
			return ErrInvalidArgument
		}
	}
	g.cfg = cfg
	return nil
}

// Config returns the bounds the guard was built with.
func (g *IDMapGuard) Config() GuardConfig {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.cfg
}

// Sequence reports the next logical sequence number.
func (g *IDMapGuard) Sequence() uint64 {
	return g.seq.Load()
}

// CreateNamespace registers one namespace under an optional parent.
func (g *IDMapGuard) CreateNamespace(id, parent string) (Namespace, error) {
	if id == "" {
		g.reject()
		return Namespace{}, ErrInvalidArgument
	}
	if parent == id {
		g.reject()
		return Namespace{}, ErrParentCycle
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.spaces[id]; ok {
		g.reject()
		return Namespace{}, ErrNamespaceExists
	}
	if len(g.spaces) >= g.cfg.MaxNamespaces {
		g.reject()
		return Namespace{}, ErrMappingCap
	}

	var parentEntry *namespaceEntry
	if parent != "" {
		parentEntry = g.spaces[parent]
		if parentEntry == nil {
			g.reject()
			return Namespace{}, ErrNamespaceNotFound
		}
	}

	e := &namespaceEntry{
		space: Namespace{
			ID:         id,
			Parent:     parent,
			Generation: 1,
			State:      NamespaceActive,
		},
	}
	g.spaces[id] = e
	if parentEntry != nil {
		g.linkChild(parentEntry, e)
	}
	g.counters.namespaces.Store(int64(len(g.spaces)))
	g.seq.Add(1)
	return e.space, nil
}

// Namespace returns the public view of one namespace.
func (g *IDMapGuard) Namespace(id string) (Namespace, bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	e := g.spaces[id]
	if e == nil {
		return Namespace{}, false
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.space, true
}

// Namespaces reports how many namespaces are registered.
func (g *IDMapGuard) Namespaces() int {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return len(g.spaces)
}

// ChildrenOf lists the direct children of one namespace in ascending order.
func (g *IDMapGuard) ChildrenOf(parent string) []string {
	g.mu.RLock()
	defer g.mu.RUnlock()

	e := g.spaces[parent]
	if e == nil || e.childCount == 0 {
		return nil
	}
	out := make([]string, 0, e.childCount)
	for child := e.firstChild; child != nil; child = child.nextSibling {
		out = append(out, child.space.ID)
	}
	slices.Sort(out)
	return out
}

// Roots lists the namespaces without a parent in ascending order.
func (g *IDMapGuard) Roots() []string {
	g.mu.RLock()
	defer g.mu.RUnlock()

	out := make([]string, 0)
	for _, e := range g.spaces {
		if e.space.Parent == "" {
			out = append(out, e.space.ID)
		}
	}
	slices.Sort(out)
	return out
}

// DeleteNamespace drops one namespace with no children and no mappings.
func (g *IDMapGuard) DeleteNamespace(id string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	e := g.spaces[id]
	if e == nil {
		g.reject()
		return ErrNamespaceNotFound
	}
	if e.childCount != 0 || len(e.byInner) != 0 {
		// In-use deletion is intentionally not counted as a rejected
		// operation: it is a state guard rather than a failed lookup.
		return ErrNamespaceInUse
	}

	if parent := g.spaces[e.space.Parent]; parent != nil {
		g.unlinkChild(parent, e)
	}
	delete(g.spaces, id)
	if e.space.State == NamespaceFrozen {
		g.counters.frozen.Add(-1)
	}
	e.space.Mappings = 0
	e.space.Extent = 0
	g.counters.namespaces.Store(int64(len(g.spaces)))
	g.seq.Add(1)
	return nil
}

// Reparent moves one namespace under a new parent and advances its
// generation.
func (g *IDMapGuard) Reparent(id, parent string) (Namespace, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	e := g.spaces[id]
	if e == nil {
		g.reject()
		return Namespace{}, ErrNamespaceNotFound
	}
	if e.space.State == NamespaceFrozen {
		g.reject()
		return Namespace{}, ErrNamespaceFrozen
	}
	if parent == id {
		g.reject()
		return Namespace{}, ErrParentCycle
	}

	var newParent *namespaceEntry
	if parent != "" {
		newParent = g.spaces[parent]
		if newParent == nil {
			g.reject()
			return Namespace{}, ErrNamespaceNotFound
		}
		for p := parent; p != ""; {
			if p == id {
				g.reject()
				return Namespace{}, ErrParentCycle
			}
			pe := g.spaces[p]
			if pe == nil {
				break
			}
			if pe.priorParent == id {
				g.reject()
				return Namespace{}, ErrParentCycle
			}
			p = pe.space.Parent
		}
	}

	oldParentID := e.space.Parent
	oldParent := g.spaces[oldParentID]
	if oldParent != nil {
		g.unlinkChild(oldParent, e)
	}
	e.priorParent = oldParentID
	e.space.Parent = parent
	if newParent != nil {
		g.linkChild(newParent, e)
	}

	// A reparent changes the coordinate chain for the whole subtree. Advance
	// every descendant generation and invalidate mappings that were checked
	// against the old parent coverage.
	g.invalidateSubtree(e)
	if oldParent != nil {
		recomputeChildRanges(oldParent)
	}
	g.counters.reparents.Add(1)
	g.seq.Add(1)
	return e.space, nil
}

// Freeze stops further mapping changes on one namespace.
func (g *IDMapGuard) Freeze(id string) (Namespace, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	e := g.spaces[id]
	if e == nil {
		g.reject()
		return Namespace{}, ErrNamespaceNotFound
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.space.State == NamespaceFrozen {
		g.reject()
		return Namespace{}, ErrNamespaceFrozen
	}
	e.space.State = NamespaceFrozen
	g.counters.frozen.Add(1)
	g.seq.Add(1)
	return e.space, nil
}

// AddMapping registers one inner to outer id range.
func (g *IDMapGuard) AddMapping(namespace string, innerStart, outerStart, count uint32) (Mapping, error) {
	if count == 0 || uint64(innerStart)+uint64(count) > 1<<32 || uint64(outerStart)+uint64(count) > 1<<32 {
		g.reject()
		return Mapping{}, ErrInvalidArgument
	}

	g.mu.RLock()
	defer g.mu.RUnlock()

	e := g.spaces[namespace]
	if e == nil {
		g.reject()
		return Mapping{}, ErrNamespaceNotFound
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.space.State == NamespaceFrozen {
		g.reject()
		return Mapping{}, ErrNamespaceFrozen
	}
	if len(e.byInner) >= g.cfg.MaxMappingsPerNamespace {
		g.reject()
		return Mapping{}, ErrMappingCap
	}
	if int(g.mappingCount.Load()) >= g.cfg.MaxMappings {
		g.reject()
		return Mapping{}, ErrMappingCap
	}

	candidate := mappingRange{innerStart: innerStart, outerStart: outerStart, count: count}
	if err := g.checkInnerRange(e.byInner, candidate); err != nil {
		g.reject()
		return Mapping{}, err
	}
	if err := g.checkOuterRange(e.byOuter, candidate); err != nil {
		g.reject()
		return Mapping{}, err
	}

	var parent *namespaceEntry
	if e.space.Parent != "" {
		parent = g.spaces[e.space.Parent]
		if parent == nil {
			g.reject()
			return Mapping{}, ErrOutOfParentRange
		}
	}
	parentWriteLocked := false
	if parent != nil {
		parent.mu.RLock()
		if len(parent.byOuter) != 0 && !parent.coverageDirty {
			ok := rangeCovered(parent.coverage, outerStart, count)
			parent.mu.RUnlock()
			g.compared()
			if !ok {
				g.reject()
				return Mapping{}, ErrOutOfParentRange
			}
		} else {
			parent.mu.RUnlock()
			parent.mu.Lock()
			parentWriteLocked = true
			defer parent.mu.Unlock()
			if parent.coverageDirty {
				parent.coverage = rebuildCoverage(parent.byOuter)
				parent.coverageDirty = false
			}
			ok := rangeCovered(parent.coverage, outerStart, count)
			g.compared()
			if !ok {
				g.reject()
				return Mapping{}, ErrOutOfParentRange
			}
		}
	}
	if len(e.byOuter) == 0 && e.childRanges != 0 {
		g.compared()
		if !candidateCoversChildren(e, candidate) {
			g.reject()
			return Mapping{}, ErrOutOfParentRange
		}
	}

	if !g.reserveMapping() {
		g.reject()
		return Mapping{}, ErrMappingCap
	}

	e.byInner = insertRange(e.byInner, candidate)
	e.byOuter = insertRange(e.byOuter, candidate)
	if !e.coverageDirty {
		e.coverage = addCoverage(e.coverage, candidate)
	}
	e.space.Mappings++
	e.space.Extent += uint64(count)
	if parent != nil {
		if !parentWriteLocked {
			parent.mu.Lock()
		}
		addChildRange(parent, candidate)
		if !parentWriteLocked {
			parent.mu.Unlock()
		}
	}
	g.seq.Add(1)

	return Mapping{
		Namespace:  namespace,
		InnerStart: innerStart,
		OuterStart: outerStart,
		Count:      count,
	}, nil
}

// RemoveMapping drops the mapping that starts at one inner id.
func (g *IDMapGuard) RemoveMapping(namespace string, innerStart uint32) error {
	// Removal has to inspect descendant coverage while changing our own
	// coverage, so exclude concurrent readers/writers for this rare path.
	g.mu.Lock()
	defer g.mu.Unlock()

	e := g.spaces[namespace]
	if e == nil {
		g.reject()
		return ErrNamespaceNotFound
	}
	if e.space.State == NamespaceFrozen {
		g.reject()
		return ErrNamespaceFrozen
	}

	innerPos, found := searchStart(e.byInner, innerStart)
	if !found {
		g.reject()
		return ErrMappingNotFound
	}
	removed := e.byInner[innerPos]
	outerPos := sort.Search(len(e.byOuter), func(i int) bool {
		return e.byOuter[i].outerStart >= removed.outerStart
	})
	e.byInner = slices.Delete(e.byInner, innerPos, innerPos+1)
	e.byOuter = slices.Delete(e.byOuter, outerPos, outerPos+1)
	e.coverageDirty = true

	if e.childCount != 0 {
		e.coverage = rebuildCoverage(e.byOuter)
		e.coverageDirty = false
	}
	if e.childCount != 0 && g.childrenUncovered(e) {
		e.byInner = slices.Insert(e.byInner, innerPos, removed)
		e.byOuter = slices.Insert(e.byOuter, outerPos, removed)
		e.coverageDirty = true
		g.reject()
		return ErrNamespaceInUse
	}

	e.space.Mappings--
	e.space.Extent -= uint64(removed.count)
	g.mappingCount.Add(-1)
	if parent := g.spaces[e.space.Parent]; parent != nil {
		parent.mu.Lock()
		removeChildRange(parent, removed)
		parent.mu.Unlock()
	}
	g.seq.Add(1)
	return nil
}

// MappingsOf lists the mappings of one namespace in ascending inner order.
func (g *IDMapGuard) MappingsOf(namespace string) []Mapping {
	g.mu.RLock()
	defer g.mu.RUnlock()

	e := g.spaces[namespace]
	if e == nil {
		return nil
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return publicMappings(namespace, e.byInner)
}

// Mapping returns the mapping that starts at one inner id.
func (g *IDMapGuard) Mapping(namespace string, innerStart uint32) (Mapping, bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	e := g.spaces[namespace]
	if e == nil {
		return Mapping{}, false
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	i, found := searchStart(e.byInner, innerStart)
	if !found {
		return Mapping{}, false
	}
	r := e.byInner[i]
	return Mapping{
		Namespace:  namespace,
		InnerStart: r.innerStart,
		OuterStart: r.outerStart,
		Count:      r.count,
	}, true
}

// Generation reports the current generation of one namespace.
func (g *IDMapGuard) Generation(namespace string) (uint64, bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	e := g.spaces[namespace]
	if e == nil {
		return 0, false
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.space.Generation, true
}

// Extent reports how many inner ids one namespace maps.
func (g *IDMapGuard) Extent(namespace string) uint64 {
	g.mu.RLock()
	defer g.mu.RUnlock()

	e := g.spaces[namespace]
	if e == nil {
		return 0
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.space.Extent
}

// Translate maps one inner id to its outer id under the current generation.
func (g *IDMapGuard) Translate(namespace string, innerID uint32) (uint32, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	e := g.spaces[namespace]
	if e == nil {
		g.reject()
		return 0, ErrNamespaceNotFound
	}
	outer, ok := translateEntry(e, innerID, &g.counters)
	if !ok {
		g.reject()
		return 0, ErrIDUnmapped
	}
	g.counters.translates.Add(1)
	return outer, nil
}

// TranslateAt maps one inner id for a caller that observed a specific
// generation.
func (g *IDMapGuard) TranslateAt(namespace string, innerID uint32, generation uint64) (uint32, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	e := g.spaces[namespace]
	if e == nil {
		g.reject()
		return 0, ErrNamespaceNotFound
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.space.Generation != generation {
		g.reject()
		return 0, ErrStaleGeneration
	}
	outer, ok := translateLocked(e, innerID, &g.counters)
	if !ok {
		g.reject()
		return 0, ErrIDUnmapped
	}
	g.counters.translates.Add(1)
	return outer, nil
}

// Reverse maps one outer id back to its inner id.
func (g *IDMapGuard) Reverse(namespace string, outerID uint32) (uint32, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	e := g.spaces[namespace]
	if e == nil {
		g.reject()
		return 0, ErrNamespaceNotFound
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	i := sort.Search(len(e.byOuter), func(i int) bool {
		return uint64(e.byOuter[i].outerStart)+uint64(e.byOuter[i].count) > uint64(outerID)
	})
	if i == len(e.byOuter) || outerID < e.byOuter[i].outerStart {
		g.reject()
		return 0, ErrIDUnmapped
	}
	r := e.byOuter[i]
	g.compared()
	g.counters.reverses.Add(1)
	return r.innerStart + (outerID - r.outerStart), nil
}

// ActiveMappings reports how many mappings are registered.
func (g *IDMapGuard) ActiveMappings() int {
	return int(g.mappingCount.Load())
}

// Stats reports the counters of the guard.
func (g *IDMapGuard) Stats() GuardStats {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.statsLocked()
}

// Snapshot exports namespaces, mappings and counters.
func (g *IDMapGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	ids := make([]string, 0, len(g.spaces))
	for id := range g.spaces {
		ids = append(ids, id)
	}
	slices.Sort(ids)

	namespaces := make([]Namespace, 0, len(ids))
	mappings := make([]Mapping, 0, int(g.mappingCount.Load()))
	for _, id := range ids {
		e := g.spaces[id]
		namespaces = append(namespaces, e.space)
		mappings = append(mappings, publicMappings(id, e.byInner)...)
	}

	snap := guardSnapshot{
		Config:     g.cfg,
		Seq:        g.seq.Load(),
		Namespaces: namespaces,
		Mappings:   mappings,
		Stats:      g.statsLocked(),
	}
	return marshalGuardSnapshot(snap)
}

// Restore replaces the whole guard state with a snapshot.
func (g *IDMapGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snap guardSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}

	restored, err := buildRestoredState(snap)
	if err != nil {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = restored.cfg
	g.seq.Store(restored.seq)
	g.spaces = restored.spaces
	g.mappingCount.Store(restored.mappings)
	g.counters.namespaces.Store(restored.namespaces)
	g.counters.frozen.Store(restored.frozen)
	g.counters.reparents.Store(restored.reparents)
	g.counters.translates.Store(restored.translates)
	g.counters.reverses.Store(restored.reverses)
	g.counters.rejected.Store(restored.rejected)
	g.counters.comparisons.Store(restored.comparisons)
	return nil
}

// guardSnapshot is the serialized form written by Snapshot.
type guardSnapshot struct {
	Config     GuardConfig
	Seq        uint64
	Namespaces []Namespace
	Mappings   []Mapping
	Stats      GuardStats
}

type restoredState struct {
	cfg         GuardConfig
	seq         uint64
	spaces      map[string]*namespaceEntry
	mappings    int64
	namespaces  int64
	frozen      int64
	reparents   int64
	translates  int64
	reverses    int64
	rejected    int64
	comparisons int64
}

func (g *IDMapGuard) statsLocked() GuardStats {
	return GuardStats{
		Namespaces:  int(g.counters.namespaces.Load()),
		Mappings:    int(g.mappingCount.Load()),
		Frozen:      int(g.counters.frozen.Load()),
		Reparents:   int(g.counters.reparents.Load()),
		Translates:  int(g.counters.translates.Load()),
		Reverses:    int(g.counters.reverses.Load()),
		Rejected:    int(g.counters.rejected.Load()),
		Comparisons: int(g.counters.comparisons.Load()),
	}
}

func buildRestoredState(snap guardSnapshot) (restoredState, error) {
	var out restoredState
	if !validGuardConfig(snap.Config) || snap.Seq == 0 {
		return out, ErrBadSnapshot
	}
	if len(snap.Namespaces) > snap.Config.MaxNamespaces || len(snap.Mappings) > snap.Config.MaxMappings {
		return out, ErrBadSnapshot
	}
	if snap.Stats.Namespaces < 0 || snap.Stats.Mappings < 0 || snap.Stats.Frozen < 0 ||
		snap.Stats.Reparents < 0 || snap.Stats.Translates < 0 || snap.Stats.Reverses < 0 ||
		snap.Stats.Rejected < 0 || snap.Stats.Comparisons < 0 {
		return out, ErrBadSnapshot
	}

	out.spaces = make(map[string]*namespaceEntry, initialMapCapacity(snap.Config.MaxNamespaces))
	for _, ns := range snap.Namespaces {
		if ns.ID == "" || ns.Generation == 0 || (ns.State != NamespaceActive && ns.State != NamespaceFrozen) {
			return restoredState{}, ErrBadSnapshot
		}
		if _, exists := out.spaces[ns.ID]; exists {
			return restoredState{}, ErrBadSnapshot
		}
		e := &namespaceEntry{space: ns}
		out.spaces[ns.ID] = e
	}
	if len(out.spaces) != len(snap.Namespaces) {
		return restoredState{}, ErrBadSnapshot
	}

	for _, e := range out.spaces {
		if e.space.Parent == "" {
			continue
		}
		if _, ok := out.spaces[e.space.Parent]; !ok || e.space.Parent == e.space.ID {
			return restoredState{}, ErrBadSnapshot
		}
	}
	if hasNamespaceCycle(out.spaces) {
		return restoredState{}, ErrBadSnapshot
	}

	for _, e := range out.spaces {
		if parent := out.spaces[e.space.Parent]; parent != nil {
			linkRestoredChild(parent, e)
		}
	}

	for _, m := range snap.Mappings {
		e := out.spaces[m.Namespace]
		if e == nil || m.Count == 0 ||
			uint64(m.InnerStart)+uint64(m.Count) > 1<<32 ||
			uint64(m.OuterStart)+uint64(m.Count) > 1<<32 {
			return restoredState{}, ErrBadSnapshot
		}
		if len(e.byInner) >= snap.Config.MaxMappingsPerNamespace {
			return restoredState{}, ErrBadSnapshot
		}
		r := mappingRange{innerStart: m.InnerStart, outerStart: m.OuterStart, count: m.Count}
		e.byInner = append(e.byInner, r)
		e.byOuter = append(e.byOuter, r)
	}

	var totalMappings int64
	var frozen int64
	for _, e := range out.spaces {
		sort.Slice(e.byInner, func(i, j int) bool { return e.byInner[i].innerStart < e.byInner[j].innerStart })
		sort.Slice(e.byOuter, func(i, j int) bool { return e.byOuter[i].outerStart < e.byOuter[j].outerStart })
		if err := validateSortedInner(e.byInner); err != nil {
			return restoredState{}, err
		}
		if err := validateSortedOuter(e.byOuter); err != nil {
			return restoredState{}, err
		}
		e.coverage = rebuildCoverage(e.byOuter)
		e.coverageDirty = false

		var extent uint64
		for _, r := range e.byInner {
			extent += uint64(r.count)
		}
		e.space.Mappings = len(e.byInner)
		e.space.Extent = extent
		totalMappings += int64(len(e.byInner))
		if e.space.State == NamespaceFrozen {
			frozen++
		}
	}
	if totalMappings > int64(snap.Config.MaxMappings) {
		return restoredState{}, ErrBadSnapshot
	}

	// Verify that the counts declared by the snapshot agree with the data.
	for _, ns := range snap.Namespaces {
		e := out.spaces[ns.ID]
		if ns.Mappings != e.space.Mappings || ns.Extent != e.space.Extent {
			return restoredState{}, ErrBadSnapshot
		}
	}
	if int64(len(out.spaces)) != int64(snap.Stats.Namespaces) ||
		totalMappings != int64(snap.Stats.Mappings) ||
		frozen != int64(snap.Stats.Frozen) {
		return restoredState{}, ErrBadSnapshot
	}

	for _, e := range out.spaces {
		if e.space.Parent == "" {
			continue
		}
		parent := out.spaces[e.space.Parent]
		for _, r := range e.byInner {
			if !rangeCovered(parent.coverage, r.outerStart, r.count) {
				return restoredState{}, ErrBadSnapshot
			}
		}
	}
	for _, e := range out.spaces {
		recomputeChildRanges(e)
	}

	out.cfg = snap.Config
	out.seq = snap.Seq
	out.mappings = totalMappings
	out.namespaces = int64(len(out.spaces))
	out.frozen = frozen
	out.reparents = int64(snap.Stats.Reparents)
	out.translates = int64(snap.Stats.Translates)
	out.reverses = int64(snap.Stats.Reverses)
	out.rejected = int64(snap.Stats.Rejected)
	out.comparisons = int64(snap.Stats.Comparisons)
	return out, nil
}

func (g *IDMapGuard) reject() {
	g.counters.rejected.Add(1)
}

func (g *IDMapGuard) compared() {
	g.counters.comparisons.Add(1)
}

func (g *IDMapGuard) reserveMapping() bool {
	for {
		current := g.mappingCount.Load()
		if current >= int64(g.cfg.MaxMappings) {
			return false
		}
		if g.mappingCount.CompareAndSwap(current, current+1) {
			return true
		}
	}
}

func (g *IDMapGuard) linkChild(parent, child *namespaceEntry) {
	child.prevSibling = parent.lastChild
	child.nextSibling = nil
	if parent.lastChild != nil {
		parent.lastChild.nextSibling = child
	} else {
		parent.firstChild = child
	}
	parent.lastChild = child
	parent.childCount++
}

func (g *IDMapGuard) unlinkChild(parent, child *namespaceEntry) {
	if child.prevSibling != nil {
		child.prevSibling.nextSibling = child.nextSibling
	} else {
		parent.firstChild = child.nextSibling
	}
	if child.nextSibling != nil {
		child.nextSibling.prevSibling = child.prevSibling
	} else {
		parent.lastChild = child.prevSibling
	}
	child.prevSibling = nil
	child.nextSibling = nil
	if parent.childCount > 0 {
		parent.childCount--
	}
}

func addChildRange(parent *namespaceEntry, r mappingRange) {
	start := uint64(r.outerStart)
	end := start + uint64(r.count)
	if parent.childRanges == 0 {
		parent.childOuterMin = start
		parent.childOuterMax = end
	} else {
		if start < parent.childOuterMin {
			parent.childOuterMin = start
		}
		if end > parent.childOuterMax {
			parent.childOuterMax = end
		}
	}
	parent.childRanges++
}

func removeChildRange(parent *namespaceEntry, r mappingRange) {
	if parent.childRanges > 0 {
		parent.childRanges--
	}
	if parent.childRanges == 0 {
		parent.childOuterMin = 0
		parent.childOuterMax = 0
		return
	}
	start := uint64(r.outerStart)
	end := start + uint64(r.count)
	if start == parent.childOuterMin || end == parent.childOuterMax {
		recomputeChildRanges(parent)
	}
}

func recomputeChildRanges(parent *namespaceEntry) {
	parent.childRanges = 0
	parent.childOuterMin = 0
	parent.childOuterMax = 0
	for child := parent.firstChild; child != nil; child = child.nextSibling {
		for _, r := range child.byInner {
			start := uint64(r.outerStart)
			end := start + uint64(r.count)
			if parent.childRanges == 0 {
				parent.childOuterMin = start
				parent.childOuterMax = end
			} else {
				if start < parent.childOuterMin {
					parent.childOuterMin = start
				}
				if end > parent.childOuterMax {
					parent.childOuterMax = end
				}
			}
			parent.childRanges++
		}
	}
}

func linkRestoredChild(parent, child *namespaceEntry) {
	child.prevSibling = parent.lastChild
	child.nextSibling = nil
	if parent.lastChild != nil {
		parent.lastChild.nextSibling = child
	} else {
		parent.firstChild = child
	}
	parent.lastChild = child
	parent.childCount++
}

func hasNamespaceCycle(spaces map[string]*namespaceEntry) bool {
	const (
		visiting uint8 = 1
		visited  uint8 = 2
	)
	state := make(map[string]uint8, len(spaces))
	for id := range spaces {
		if state[id] == visited {
			continue
		}
		path := make([]string, 0)
		for p := id; p != ""; {
			switch state[p] {
			case visiting:
				return true
			case visited:
				p = ""
				continue
			}
			state[p] = visiting
			path = append(path, p)
			e := spaces[p]
			if e == nil {
				break
			}
			p = e.space.Parent
		}
		for _, p := range path {
			state[p] = visited
		}
	}
	return false
}

func (g *IDMapGuard) invalidateSubtree(root *namespaceEntry) {
	type frame struct {
		entry *namespaceEntry
		root  bool
	}
	stack := []frame{{entry: root, root: true}}
	visited := make([]*namespaceEntry, 0)
	for len(stack) != 0 {
		current := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		e := current.entry
		visited = append(visited, e)

		e.space.Generation++
		if current.root || e.space.State != NamespaceFrozen {
			mappings := len(e.byInner)
			e.byInner = nil
			e.byOuter = nil
			e.coverage = nil
			e.coverageDirty = false
			e.space.Mappings = 0
			e.space.Extent = 0
			if mappings != 0 {
				g.mappingCount.Add(-int64(mappings))
			}
		}

		for child := e.firstChild; child != nil; child = child.nextSibling {
			stack = append(stack, frame{entry: child})
		}
	}
	for _, e := range visited {
		recomputeChildRanges(e)
	}
}

func (g *IDMapGuard) childrenUncovered(parent *namespaceEntry) bool {
	if len(parent.coverage) == 0 {
		for child := parent.firstChild; child != nil; child = child.nextSibling {
			if len(child.byInner) != 0 {
				return true
			}
		}
		return false
	}
	for child := parent.firstChild; child != nil; child = child.nextSibling {
		for _, r := range child.byInner {
			g.compared()
			if !rangeCovered(parent.coverage, r.outerStart, r.count) {
				return true
			}
		}
	}
	return false
}

func candidateCoversChildren(parent *namespaceEntry, candidate mappingRange) bool {
	start := uint64(candidate.outerStart)
	end := start + uint64(candidate.count)
	return parent.childOuterMin >= start && parent.childOuterMax <= end
}

func translateEntry(e *namespaceEntry, innerID uint32, counters *guardCounters) (uint32, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return translateLocked(e, innerID, counters)
}

func translateLocked(e *namespaceEntry, innerID uint32, counters *guardCounters) (uint32, bool) {
	i := sort.Search(len(e.byInner), func(i int) bool {
		return uint64(e.byInner[i].innerStart)+uint64(e.byInner[i].count) > uint64(innerID)
	})
	if i == len(e.byInner) || innerID < e.byInner[i].innerStart {
		return 0, false
	}
	r := e.byInner[i]
	counters.comparisons.Add(1)
	return r.outerStart + (innerID - r.innerStart), true
}

func publicMappings(namespace string, ranges []mappingRange) []Mapping {
	out := make([]Mapping, len(ranges))
	for i, r := range ranges {
		out[i] = Mapping{
			Namespace:  namespace,
			InnerStart: r.innerStart,
			OuterStart: r.outerStart,
			Count:      r.count,
		}
	}
	return out
}

func (g *IDMapGuard) checkInnerRange(ranges []mappingRange, candidate mappingRange) error {
	i, found := searchStart(ranges, candidate.innerStart)
	if found {
		g.compared()
		return ErrMappingExists
	}
	if i > 0 {
		g.compared()
		prev := ranges[i-1]
		if uint64(prev.innerStart)+uint64(prev.count) > uint64(candidate.innerStart) {
			return ErrMappingOverlap
		}
	}
	if i < len(ranges) {
		g.compared()
		if uint64(candidate.innerStart)+uint64(candidate.count) > uint64(ranges[i].innerStart) {
			return ErrMappingOverlap
		}
	}
	return nil
}

func (g *IDMapGuard) checkOuterRange(ranges []mappingRange, candidate mappingRange) error {
	i := sort.Search(len(ranges), func(i int) bool {
		return ranges[i].outerStart >= candidate.outerStart
	})
	if i > 0 {
		g.compared()
		prev := ranges[i-1]
		if uint64(prev.outerStart)+uint64(prev.count) > uint64(candidate.outerStart) {
			return ErrMappingOverlap
		}
	}
	if i < len(ranges) {
		g.compared()
		if uint64(candidate.outerStart)+uint64(candidate.count) > uint64(ranges[i].outerStart) {
			return ErrMappingOverlap
		}
	}
	return nil
}

func searchStart(ranges []mappingRange, start uint32) (int, bool) {
	i := sort.Search(len(ranges), func(i int) bool {
		return ranges[i].innerStart >= start
	})
	return i, i < len(ranges) && ranges[i].innerStart == start
}

func insertRange(ranges []mappingRange, value mappingRange) []mappingRange {
	i := sort.Search(len(ranges), func(i int) bool {
		return ranges[i].innerStart > value.innerStart
	})
	return slices.Insert(ranges, i, value)
}

func rebuildCoverage(byOuter []mappingRange) []outerSpan {
	if len(byOuter) == 0 {
		return nil
	}
	out := make([]outerSpan, 0, len(byOuter))
	for _, r := range byOuter {
		start := uint64(r.outerStart)
		end := start + uint64(r.count)
		if len(out) != 0 && start <= out[len(out)-1].end {
			if end > out[len(out)-1].end {
				out[len(out)-1].end = end
			}
			continue
		}
		out = append(out, outerSpan{start: start, end: end})
	}
	return out
}

func addCoverage(coverage []outerSpan, r mappingRange) []outerSpan {
	start := uint64(r.outerStart)
	end := start + uint64(r.count)
	i := sort.Search(len(coverage), func(i int) bool {
		return coverage[i].start >= start
	})
	first := i
	last := i
	if i > 0 && coverage[i-1].end == start {
		first = i - 1
		start = coverage[i-1].start
	}
	if i < len(coverage) && coverage[i].start == end {
		last = i + 1
		end = coverage[i].end
	}
	span := outerSpan{start: start, end: end}
	if first == last {
		return slices.Insert(coverage, first, span)
	}
	return slices.Replace(coverage, first, last, span)
}

func rangeCovered(coverage []outerSpan, start, count uint32) bool {
	// A namespace with no outer ranges yet does not constrain its children.
	// Once a namespace has any range, child ranges must be covered by it.
	if len(coverage) == 0 {
		return true
	}
	rangeStart := uint64(start)
	rangeEnd := rangeStart + uint64(count)
	i := sort.Search(len(coverage), func(i int) bool {
		return coverage[i].start > rangeStart
	}) - 1
	return i >= 0 && rangeStart >= coverage[i].start && rangeEnd <= coverage[i].end
}

func validateSortedInner(ranges []mappingRange) error {
	for i := 1; i < len(ranges); i++ {
		if ranges[i].innerStart == ranges[i-1].innerStart {
			return ErrBadSnapshot
		}
		if uint64(ranges[i-1].innerStart)+uint64(ranges[i-1].count) > uint64(ranges[i].innerStart) {
			return ErrBadSnapshot
		}
	}
	return nil
}

func validateSortedOuter(ranges []mappingRange) error {
	for i := 1; i < len(ranges); i++ {
		if uint64(ranges[i-1].outerStart)+uint64(ranges[i-1].count) > uint64(ranges[i].outerStart) {
			return ErrBadSnapshot
		}
	}
	return nil
}

// marshalGuardSnapshot encodes a snapshot.
func marshalGuardSnapshot(snap guardSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}

// validGuardConfig reports whether the bounds are usable.
func validGuardConfig(cfg GuardConfig) bool {
	return cfg.MaxNamespaces > 0 && cfg.MaxMappings > 0 && cfg.MaxMappingsPerNamespace > 0 && cfg.MaxComparisons > 0
}
