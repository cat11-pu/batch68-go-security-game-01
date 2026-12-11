package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

// Errors reported by the child sa registry.
var (
	ErrInvalidArgument  = errors.New("invalid argument")
	ErrParentExists     = errors.New("parent sa already registered")
	ErrParentNotFound   = errors.New("parent sa not found")
	ErrParentRetired    = errors.New("parent sa retired")
	ErrSelectorWiden    = errors.New("child selector widens the parent selector")
	ErrChildNotFound    = errors.New("child sa not found")
	ErrChildNotRekeying = errors.New("child sa is not rekeying")
	ErrChildActive      = errors.New("child sa is active")
	ErrChildRetired     = errors.New("child sa retired")
	ErrChildCap         = errors.New("child sa capacity exhausted")
	ErrSPICap           = errors.New("spi capacity exhausted")
	ErrSPIUnknown       = errors.New("spi unknown")
	ErrSPIRetired       = errors.New("spi retired")
	ErrNoSelectorMatch  = errors.New("no selector matches the packet")
	ErrBadSnapshot      = errors.New("malformed snapshot")

	// ErrParentCap keeps capacity failures compatible with callers that only
	// classify invalid configuration while remaining a distinct sentinel.
	ErrParentCap = fmt.Errorf("%w: parent sa capacity exhausted", ErrInvalidArgument)
	// ErrChildInactive is reported when an allocated SPI belongs to a child
	// that has not completed activation.
	ErrChildInactive = errors.New("child sa is not active")
	// ErrChildNotRetired is reported by Delete for a live child.
	ErrChildNotRetired = errors.New("child sa is not retired")
)

// Parent sa states kept by the registry.
const (
	ParentActive  = "active"
	ParentRetired = "retired"
)

// Child sa states kept by the registry.
const (
	ChildRekeying = "rekeying"
	ChildActive   = "active"
	ChildRetired  = "retired"
)

// RegistryConfig bounds one child sa registry.
type RegistryConfig struct {
	MaxParents           int
	MaxChildrenPerParent int
	MaxSPIs              int
	MaxComparisons       int
}

// Selector narrows the traffic a child sa may carry.
type Selector struct {
	Proto   string
	PortMin int
	PortMax int
}

// ParentSA is one negotiated parent security association and its allowed
// traffic selectors.
type ParentSA struct {
	ID        string
	Selectors []Selector
	State     string
	Children  int
}

// ChildSA is one child security association with its own spis and narrowed
// selectors.
type ChildSA struct {
	ID          string
	Parent      string
	InboundSPI  uint32
	OutboundSPI uint32
	Selectors   []Selector
	State       string
	Generation  uint64
}

// InboundMatch reports how one inbound packet was matched.
type InboundMatch struct {
	ChildID    string
	Parent     string
	SPI        uint32
	Proto      string
	Port       int
	Generation uint64
}

// RegistryStats counts the activity of one registry.
type RegistryStats struct {
	Parents        int
	RetiredParents int
	Children       int
	Active         int
	Retired        int
	SPIsInUse      int
	Rekeys         int
	Activations    int
	Revocations    int
	Rejected       int
	Comparisons    int
}

// ChildSARegistry negotiates parent selectors, allocates child spis and
// validates inbound packets against narrowed selectors.
type ChildSARegistry struct {
	cfg RegistryConfig
	mu  sync.Mutex
	seq uint64

	parents  map[string]*parentEntry
	children map[string]*childEntry

	// spis contains every SPI allocated to a still-live child. Both inbound
	// and outbound values are present; CheckInbound only accepts an active
	// child's inbound value.
	spis map[uint32]string

	// retiredSPIs preserves the distinction between a retired index and an
	// index that was never allocated.
	retiredSPIs map[uint32]struct{}

	stats RegistryStats
}

// parentEntry is one parent sa and the state that is not part of its public
// view.
type parentEntry struct {
	view          ParentSA
	activeChildID string
	childOrder    []string
	liveChildren  int
}

// childEntry is one child sa and its allocation state.
type childEntry struct {
	child ChildSA
}

// registrySnapshot is the serialized form written by Snapshot.
type registrySnapshot struct {
	Config   RegistryConfig
	Seq      uint64
	Parents  []ParentSA
	Children []ChildSA
	Stats    RegistryStats
}

// marshalRegistrySnapshot encodes a snapshot.
func marshalRegistrySnapshot(snap registrySnapshot) ([]byte, error) {
	return json.Marshal(snap)
}

// validRegistryConfig reports whether the bounds are usable.
func validRegistryConfig(cfg RegistryConfig) bool {
	return cfg.MaxParents > 0 &&
		cfg.MaxChildrenPerParent > 0 &&
		cfg.MaxSPIs > 0 &&
		cfg.MaxComparisons > 0
}

func validSelector(selector Selector) bool {
	return selector.Proto != "" &&
		selector.PortMin >= 0 &&
		selector.PortMax >= selector.PortMin &&
		selector.PortMax <= 65535
}

func validSelectors(selectors []Selector) bool {
	if len(selectors) == 0 {
		return false
	}
	for _, selector := range selectors {
		if !validSelector(selector) {
			return false
		}
	}
	return true
}

func selectorContained(child, parent Selector) bool {
	return child.Proto == parent.Proto &&
		child.PortMin >= parent.PortMin &&
		child.PortMax <= parent.PortMax
}

func containedInParent(child Selector, parents []Selector) bool {
	for _, parent := range parents {
		if selectorContained(child, parent) {
			return true
		}
	}
	return false
}

func cloneSelectors(selectors []Selector) []Selector {
	if selectors == nil {
		return nil
	}
	cloned := make([]Selector, len(selectors))
	copy(cloned, selectors)
	return cloned
}

func cloneParent(parent ParentSA) ParentSA {
	parent.Selectors = cloneSelectors(parent.Selectors)
	return parent
}

func cloneChild(child ChildSA) ChildSA {
	child.Selectors = cloneSelectors(child.Selectors)
	return child
}

// NewChildSARegistry builds an empty registry with the given bounds.
func NewChildSARegistry(cfg RegistryConfig) *ChildSARegistry {
	return &ChildSARegistry{
		cfg:         cfg,
		seq:         1,
		parents:     make(map[string]*parentEntry),
		children:    make(map[string]*childEntry),
		spis:        make(map[uint32]string),
		retiredSPIs: make(map[uint32]struct{}),
	}
}

// Configure replaces the bounds of the registry.
func (r *ChildSARegistry) Configure(cfg RegistryConfig) error {
	if !validRegistryConfig(cfg) {
		return ErrInvalidArgument
	}
	r.mu.Lock()
	r.cfg = cfg
	r.mu.Unlock()
	return nil
}

// Config returns the bounds the registry was built with.
func (r *ChildSARegistry) Config() RegistryConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// Sequence reports the next logical sequence number.
func (r *ChildSARegistry) Sequence() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.seq
}

// RegisterParent records one parent sa with its allowed traffic selectors.
func (r *ChildSARegistry) RegisterParent(id string, selectors []Selector) (ParentSA, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if id == "" || !validSelectors(selectors) {
		r.stats.Rejected++
		return ParentSA{}, ErrInvalidArgument
	}
	if _, exists := r.parents[id]; exists {
		return ParentSA{}, ErrParentExists
	}
	if r.cfg.MaxParents > 0 && len(r.parents) >= r.cfg.MaxParents {
		r.stats.Rejected++
		return ParentSA{}, ErrParentCap
	}

	parent := &parentEntry{
		view: ParentSA{
			ID:        id,
			Selectors: cloneSelectors(selectors),
			State:     ParentActive,
		},
	}
	r.parents[id] = parent
	r.stats.Parents++
	return cloneParent(parent.view), nil
}

// Parent returns the public view of one parent sa.
func (r *ChildSARegistry) Parent(id string) (ParentSA, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	parent, ok := r.parents[id]
	if !ok {
		return ParentSA{}, false
	}
	return cloneParent(parent.view), true
}

// Parents reports how many parent associations are registered.
func (r *ChildSARegistry) Parents() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.parents)
}

// BeginRekey allocates a rekeying child sa with narrowed selectors.
func (r *ChildSARegistry) BeginRekey(parentID string, selectors []Selector) (ChildSA, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if parentID == "" || !validSelectors(selectors) {
		r.stats.Rejected++
		return ChildSA{}, ErrInvalidArgument
	}
	parent, ok := r.parents[parentID]
	if !ok {
		return ChildSA{}, ErrParentNotFound
	}
	if parent.view.State == ParentRetired {
		r.stats.Rejected++
		return ChildSA{}, ErrParentRetired
	}
	for _, selector := range selectors {
		if !containedInParent(selector, parent.view.Selectors) {
			r.stats.Rejected++
			return ChildSA{}, ErrSelectorWiden
		}
	}
	if parent.liveChildren >= r.cfg.MaxChildrenPerParent {
		r.stats.Rejected++
		return ChildSA{}, ErrChildCap
	}
	if len(r.spis)+2 > r.cfg.MaxSPIs {
		r.stats.Rejected++
		return ChildSA{}, ErrSPICap
	}

	generation := r.seq
	childID := fmt.Sprintf("child-%d", generation)
	inboundSPI := uint32(2 * generation)
	outboundSPI := inboundSPI + 1
	if _, exists := r.children[childID]; exists || inboundSPI == 0 || outboundSPI == 0 {
		r.stats.Rejected++
		return ChildSA{}, ErrSPICap
	}
	if _, exists := r.spis[inboundSPI]; exists {
		r.stats.Rejected++
		return ChildSA{}, ErrSPICap
	}
	if _, exists := r.spis[outboundSPI]; exists {
		r.stats.Rejected++
		return ChildSA{}, ErrSPICap
	}

	child := ChildSA{
		ID:          childID,
		Parent:      parentID,
		InboundSPI:  inboundSPI,
		OutboundSPI: outboundSPI,
		Selectors:   cloneSelectors(selectors),
		State:       ChildRekeying,
		Generation:  generation,
	}
	r.children[childID] = &childEntry{child: child}
	parent.childOrder = append(parent.childOrder, childID)
	parent.liveChildren++
	parent.view.Children = parent.liveChildren

	r.spis[inboundSPI] = childID
	r.spis[outboundSPI] = childID

	r.seq++
	r.stats.Children++
	r.stats.SPIsInUse += 2
	r.stats.Rekeys++
	return cloneChild(child), nil
}

// Activate makes one rekeying child sa the active sa of its parent.
func (r *ChildSARegistry) Activate(id string) (ChildSA, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, ok := r.children[id]
	if !ok {
		return ChildSA{}, ErrChildNotFound
	}
	child := &entry.child
	switch child.State {
	case ChildRetired:
		return ChildSA{}, ErrChildRetired
	case ChildActive:
		return ChildSA{}, ErrChildActive
	case ChildRekeying:
	default:
		return ChildSA{}, ErrChildNotRekeying
	}

	parent, ok := r.parents[child.Parent]
	if !ok {
		return ChildSA{}, ErrParentNotFound
	}
	if parent.view.State == ParentRetired {
		r.stats.Rejected++
		return ChildSA{}, ErrParentRetired
	}

	// The active-set swap is atomic under r.mu. The bounded scan also makes
	// the invariant independent of a stale active pointer after recovery.
	for _, candidateID := range parent.childOrder {
		if candidateID == id {
			continue
		}
		candidate := r.children[candidateID]
		if candidate != nil && candidate.child.State == ChildActive {
			r.retireChildLocked(candidate, false)
		}
	}
	if parent.activeChildID != "" && parent.activeChildID != id {
		if old := r.children[parent.activeChildID]; old != nil && old.child.State == ChildActive {
			r.retireChildLocked(old, false)
		}
	}

	child.State = ChildActive
	parent.activeChildID = id
	r.stats.Active++
	r.stats.Activations++
	return cloneChild(*child), nil
}

// Retire marks one child sa as retired and releases its spis.
func (r *ChildSARegistry) Retire(id string) (ChildSA, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, ok := r.children[id]
	if !ok {
		return ChildSA{}, ErrChildNotFound
	}
	if entry.child.State == ChildRetired {
		return ChildSA{}, ErrChildRetired
	}
	r.retireChildLocked(entry, true)
	return cloneChild(entry.child), nil
}

// Delete removes one retired child sa from the registry.
func (r *ChildSARegistry) Delete(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, ok := r.children[id]
	if !ok {
		return ErrChildNotFound
	}
	if entry.child.State != ChildRetired {
		return ErrChildNotRetired
	}

	child := entry.child
	delete(r.children, id)
	delete(r.retiredSPIs, child.InboundSPI)
	delete(r.retiredSPIs, child.OutboundSPI)

	if parent := r.parents[child.Parent]; parent != nil {
		order := parent.childOrder
		for i, candidateID := range order {
			if candidateID == id {
				copy(order[i:], order[i+1:])
				order[len(order)-1] = ""
				parent.childOrder = order[:len(order)-1]
				break
			}
		}
		if len(parent.childOrder) == 0 {
			parent.childOrder = nil
		}
		if parent.activeChildID == id {
			parent.activeChildID = ""
		}
	}
	if r.stats.Retired > 0 {
		r.stats.Retired--
	}
	return nil
}

// Child returns one child sa.
func (r *ChildSARegistry) Child(id string) (ChildSA, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.children[id]
	if !ok {
		return ChildSA{}, false
	}
	return cloneChild(entry.child), true
}

// ChildrenOf lists the child associations of one parent in ascending order.
func (r *ChildSARegistry) ChildrenOf(parentID string) []ChildSA {
	r.mu.Lock()
	defer r.mu.Unlock()

	parent, ok := r.parents[parentID]
	if !ok || len(parent.childOrder) == 0 {
		return nil
	}
	children := make([]ChildSA, 0, len(parent.childOrder))
	for _, id := range parent.childOrder {
		entry, ok := r.children[id]
		if !ok {
			continue
		}
		children = append(children, cloneChild(entry.child))
	}
	sort.Slice(children, func(i, j int) bool {
		if children[i].Generation != children[j].Generation {
			return children[i].Generation < children[j].Generation
		}
		return children[i].ID < children[j].ID
	})
	return children
}

// ChildCount reports how many live child associations one parent holds.
func (r *ChildSARegistry) ChildCount(parentID string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	parent, ok := r.parents[parentID]
	if !ok {
		return 0
	}
	return parent.liveChildren
}

// LookupSPI resolves one active inbound spi.
func (r *ChildSARegistry) LookupSPI(spi uint32) (ChildSA, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	childID, ok := r.spis[spi]
	if !ok {
		return ChildSA{}, false
	}
	entry, ok := r.children[childID]
	if !ok || entry.child.State != ChildActive || spi != entry.child.InboundSPI {
		return ChildSA{}, false
	}
	return cloneChild(entry.child), true
}

// CheckInbound matches one inbound packet against the active child found by
// its inbound SPI and then applies that child's narrowed selectors.
func (r *ChildSARegistry) CheckInbound(spi uint32, proto string, port int) (InboundMatch, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	childID, liveSPI := r.spis[spi]
	if !liveSPI {
		if _, retired := r.retiredSPIs[spi]; retired {
			r.stats.Rejected++
			return InboundMatch{}, ErrSPIRetired
		}
		r.stats.Rejected++
		return InboundMatch{}, ErrSPIUnknown
	}

	entry, ok := r.children[childID]
	if !ok {
		r.stats.Rejected++
		return InboundMatch{}, ErrSPIUnknown
	}
	child := entry.child
	if spi != child.InboundSPI {
		r.stats.Rejected++
		return InboundMatch{}, ErrSPIUnknown
	}
	if child.State == ChildRetired {
		r.stats.Rejected++
		return InboundMatch{}, ErrSPIRetired
	}
	if child.State != ChildActive {
		r.stats.Rejected++
		return InboundMatch{}, ErrChildInactive
	}

	comparisons, matched := matchChildSelectors(child.Selectors, proto, port, r.cfg.MaxComparisons)
	r.stats.Comparisons += comparisons
	if !matched {
		r.stats.Rejected++
		return InboundMatch{}, ErrNoSelectorMatch
	}

	return InboundMatch{
		ChildID:    child.ID,
		Parent:     child.Parent,
		SPI:        child.InboundSPI,
		Proto:      proto,
		Port:       port,
		Generation: child.Generation,
	}, nil
}

// ActiveChildren reports how many child associations are active.
func (r *ChildSARegistry) ActiveChildren() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stats.Active
}

// SPIsInUse reports how many inbound and outbound spis are allocated.
func (r *ChildSARegistry) SPIsInUse() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.spis)
}

// RetireParent retires one parent sa and every child association under it.
func (r *ChildSARegistry) RetireParent(parentID string) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	parent, ok := r.parents[parentID]
	if !ok {
		return 0, ErrParentNotFound
	}
	if parent.view.State == ParentRetired {
		return 0, ErrParentRetired
	}

	retiredCount := 0
	for _, childID := range parent.childOrder {
		entry, ok := r.children[childID]
		if !ok || entry.child.State == ChildRetired {
			continue
		}
		r.retireChildLocked(entry, true)
		retiredCount++
	}
	parent.view.State = ParentRetired
	parent.activeChildID = ""
	parent.liveChildren = 0
	parent.view.Children = 0
	r.stats.RetiredParents++
	return retiredCount, nil
}

// Stats reports the counters of the registry.
func (r *ChildSARegistry) Stats() RegistryStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stats.SPIsInUse = len(r.spis)
	return r.stats
}

// Snapshot exports parents, children, spis and counters.
func (r *ChildSARegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	parentIDs := make([]string, 0, len(r.parents))
	for id := range r.parents {
		parentIDs = append(parentIDs, id)
	}
	sort.Strings(parentIDs)
	parents := make([]ParentSA, 0, len(parentIDs))
	for _, id := range parentIDs {
		parents = append(parents, cloneParent(r.parents[id].view))
	}

	children := make([]ChildSA, 0, len(r.children))
	for _, entry := range r.children {
		children = append(children, cloneChild(entry.child))
	}
	sort.Slice(children, func(i, j int) bool {
		if children[i].Generation != children[j].Generation {
			return children[i].Generation < children[j].Generation
		}
		return children[i].ID < children[j].ID
	})

	snap := registrySnapshot{
		Config:   r.cfg,
		Seq:      r.seq,
		Parents:  parents,
		Children: children,
		Stats:    r.stats,
	}
	snap.Stats.SPIsInUse = len(r.spis)
	return marshalRegistrySnapshot(snap)
}

// Restore replaces the whole registry state with a snapshot.
func (r *ChildSARegistry) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snap registrySnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if !validRegistryConfig(snap.Config) || snap.Seq == 0 || !validSnapshotStats(snap.Stats) {
		return ErrBadSnapshot
	}
	if len(snap.Parents) > snap.Config.MaxParents {
		return ErrBadSnapshot
	}

	parents := make(map[string]*parentEntry, len(snap.Parents))
	for i := range snap.Parents {
		view := snap.Parents[i]
		if view.ID == "" || !validSelectors(view.Selectors) ||
			(view.State != ParentActive && view.State != ParentRetired) {
			return ErrBadSnapshot
		}
		if _, exists := parents[view.ID]; exists {
			return ErrBadSnapshot
		}
		view.Selectors = cloneSelectors(view.Selectors)
		view.Children = 0
		parents[view.ID] = &parentEntry{view: view}
	}

	children := make(map[string]*childEntry, len(snap.Children))
	spis := make(map[uint32]string)
	retiredSPIs := make(map[uint32]struct{})
	activeCount := 0
	retiredChildCount := 0
	liveChildCount := 0
	spiInUse := 0
	maxGeneration := uint64(0)

	for i := range snap.Children {
		child := snap.Children[i]
		if child.ID == "" || child.Parent == "" || child.Generation == 0 ||
			child.InboundSPI == 0 || child.OutboundSPI == 0 ||
			child.InboundSPI == child.OutboundSPI ||
			!validSelectors(child.Selectors) ||
			(child.State != ChildRekeying && child.State != ChildActive && child.State != ChildRetired) {
			return ErrBadSnapshot
		}
		parent, ok := parents[child.Parent]
		if !ok {
			return ErrBadSnapshot
		}
		if _, exists := children[child.ID]; exists {
			return ErrBadSnapshot
		}
		if _, exists := spis[child.InboundSPI]; exists {
			return ErrBadSnapshot
		}
		if _, exists := spis[child.OutboundSPI]; exists {
			return ErrBadSnapshot
		}
		for _, selector := range child.Selectors {
			if !containedInParent(selector, parent.view.Selectors) {
				return ErrBadSnapshot
			}
		}
		if parent.view.State == ParentRetired && child.State != ChildRetired {
			return ErrBadSnapshot
		}
		if child.State == ChildActive {
			if parent.activeChildID != "" {
				return ErrBadSnapshot
			}
			parent.activeChildID = child.ID
			activeCount++
		}
		if child.State == ChildRetired {
			retiredChildCount++
			retiredSPIs[child.InboundSPI] = struct{}{}
			retiredSPIs[child.OutboundSPI] = struct{}{}
		} else {
			liveChildCount++
			parent.liveChildren++
			parent.view.Children++
			spis[child.InboundSPI] = child.ID
			spis[child.OutboundSPI] = child.ID
			spiInUse += 2
		}
		if child.Generation > maxGeneration {
			maxGeneration = child.Generation
		}
		child.Selectors = cloneSelectors(child.Selectors)
		children[child.ID] = &childEntry{child: child}
		parent.childOrder = append(parent.childOrder, child.ID)
	}
	if snap.Seq <= maxGeneration || spiInUse > snap.Config.MaxSPIs {
		return ErrBadSnapshot
	}
	for _, parent := range parents {
		if parent.liveChildren > snap.Config.MaxChildrenPerParent {
			return ErrBadSnapshot
		}
	}

	retiredParentCount := 0
	for _, parent := range parents {
		if parent.view.State == ParentRetired {
			retiredParentCount++
		}
	}

	stats := snap.Stats
	stats.Parents = len(parents)
	stats.RetiredParents = retiredParentCount
	stats.Children = liveChildCount
	stats.Active = activeCount
	stats.Retired = retiredChildCount
	stats.SPIsInUse = spiInUse

	r.mu.Lock()
	r.cfg = snap.Config
	r.seq = snap.Seq
	r.parents = parents
	r.children = children
	r.spis = spis
	r.retiredSPIs = retiredSPIs
	r.stats = stats
	r.mu.Unlock()
	return nil
}

func validSnapshotStats(stats RegistryStats) bool {
	return stats.Parents >= 0 &&
		stats.RetiredParents >= 0 &&
		stats.Children >= 0 &&
		stats.Active >= 0 &&
		stats.Retired >= 0 &&
		stats.SPIsInUse >= 0 &&
		stats.Rekeys >= 0 &&
		stats.Activations >= 0 &&
		stats.Revocations >= 0 &&
		stats.Rejected >= 0 &&
		stats.Comparisons >= 0
}

// retireChildLocked moves a live child to retired, releases its SPI ownership
// and records the tombstone needed for precise inbound errors. The caller
// must hold r.mu.
func (r *ChildSARegistry) retireChildLocked(entry *childEntry, explicit bool) {
	child := &entry.child
	previousState := child.State
	child.State = ChildRetired

	delete(r.spis, child.InboundSPI)
	delete(r.spis, child.OutboundSPI)
	r.retiredSPIs[child.InboundSPI] = struct{}{}
	r.retiredSPIs[child.OutboundSPI] = struct{}{}

	if parent := r.parents[child.Parent]; parent != nil {
		if parent.liveChildren > 0 {
			parent.liveChildren--
		}
		parent.view.Children = parent.liveChildren
		if parent.activeChildID == child.ID {
			parent.activeChildID = ""
		}
	}
	if previousState == ChildActive && r.stats.Active > 0 {
		r.stats.Active--
	}
	if r.stats.Children > 0 {
		r.stats.Children--
	}
	r.stats.Retired++
	if r.stats.SPIsInUse >= 2 {
		r.stats.SPIsInUse -= 2
	} else {
		r.stats.SPIsInUse = 0
	}
	if explicit {
		r.stats.Revocations++
	}
}

// matchChildSelectors returns the number of selector records inspected and
// whether one contains the packet tuple. A small set uses a direct scan; a
// larger set uses sorted interval prefix maxima instead of scanning all.
func matchChildSelectors(selectors []Selector, proto string, port, budget int) (int, bool) {
	if len(selectors) == 0 {
		return 0, false
	}
	if budget <= 0 || len(selectors) <= budget {
		compared := 0
		for i := range selectors {
			compared++
			selector := selectors[i]
			if selector.Proto == proto &&
				selector.PortMin <= port && port <= selector.PortMax {
				return compared, true
			}
		}
		return compared, false
	}

	sorted := cloneSelectors(selectors)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Proto != sorted[j].Proto {
			return sorted[i].Proto < sorted[j].Proto
		}
		if sorted[i].PortMin != sorted[j].PortMin {
			return sorted[i].PortMin < sorted[j].PortMin
		}
		return sorted[i].PortMax < sorted[j].PortMax
	})

	prefixMaxEnd := make([]int, len(sorted))
	currentProto := ""
	maxEnd := -1
	for i, selector := range sorted {
		if selector.Proto != currentProto {
			currentProto = selector.Proto
			maxEnd = selector.PortMax
		} else if selector.PortMax > maxEnd {
			maxEnd = selector.PortMax
		}
		prefixMaxEnd[i] = maxEnd
	}

	compared := 0
	firstProto := sort.Search(len(sorted), func(i int) bool {
		compared++
		return sorted[i].Proto >= proto
	})
	if firstProto == len(sorted) || sorted[firstProto].Proto != proto {
		return compared, false
	}
	afterProto := sort.Search(len(sorted), func(i int) bool {
		compared++
		return sorted[i].Proto > proto
	})
	lastStart := sort.Search(afterProto, func(i int) bool {
		compared++
		return sorted[i].PortMin > port
	}) - 1
	if lastStart < firstProto {
		return compared, false
	}
	if prefixMaxEnd[lastStart] >= port {
		return compared, true
	}
	return compared, false
}
