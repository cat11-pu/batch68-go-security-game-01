package task

import (
	"errors"
	"sort"
	"sync"
)

// Errors reported by the reachability adjudicator.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrModuleUnknown   = errors.New("module not registered")
	ErrModuleExists    = errors.New("module already registered")
	ErrModuleCap       = errors.New("module capacity exhausted")
	ErrEdgeUnknown     = errors.New("call edge not linked")
	ErrEdgeExists      = errors.New("call edge already linked")
	ErrEdgeCap         = errors.New("call edge capacity exhausted")
	ErrFindingUnknown  = errors.New("finding not registered")
	ErrFindingExists   = errors.New("finding already registered")
	ErrFindingCap      = errors.New("finding capacity exhausted")
	ErrRootUnknown     = errors.New("root not pinned")
	ErrRootExists      = errors.New("root already pinned")
	ErrWaiverUnknown   = errors.New("waiver not granted")
	ErrWaiverExists    = errors.New("waiver already active")
	ErrWaiverCap       = errors.New("waiver capacity exhausted")
	ErrWaiverExpired   = errors.New("waiver expired")
	ErrVerdictSealed   = errors.New("verdict already sealed for this epoch")
	ErrBlocked         = errors.New("blocked by a reachable finding")
	ErrBadLedger       = errors.New("malformed ledger")
)

// Finding, waiver and verdict states kept by the adjudicator.
const (
	FindingActive    = "active"
	FindingRetracted = "retracted"
	WaiverActive     = "active"
	WaiverExpired    = "expired"
	WaiverRevoked    = "revoked"
	VerdictClear     = "clear"
	VerdictBlocked   = "blocked"
	VerdictWaived    = "waived"
)

// maxEdgeExpansionsPerVerdict bounds the number of directed call edges a
// single adjudication may walk. Visited modules keep cycles from converging
// forever; the expansion budget keeps one decision cheap on a wide graph.
const maxEdgeExpansionsPerVerdict = 4096

// ReachLimits bounds one reachability adjudicator. MaxEdges counts directed
// call edges across the whole graph and MaxWaivers counts live waivers.
type ReachLimits struct {
	MaxModules  int
	MaxEdges    int
	MaxFindings int
	MaxWaivers  int
}

// ModuleView is the externally visible state of one graph module. Calls counts
// the outgoing call edges, Findings the findings anchored to the module, and
// PinnedRoots the roots entered through the module.
type ModuleView struct {
	Module      string
	Calls       int
	Findings    int
	PinnedRoots int
}

// CallEdge is one directed call edge between two modules. Epoch is the ledger
// epoch at which the edge became visible.
type CallEdge struct {
	From  string
	To    string
	Epoch int
}

// FindingView is one vulnerable symbol anchored to a module. Finding
// identifiers are never reusable, even after the finding is retracted.
type FindingView struct {
	FindingID string
	Module    string
	Symbol    string
	State     string
}

// RootView is one pinned build root. Entry names the symbol through which the
// build enters the module.
type RootView struct {
	Root   string
	Module string
	Entry  string
}

// WaiverView is one accepted risk waiver for a root and a finding. The waiver
// is only valid while the ledger epoch is strictly below ExpiryEpoch.
type WaiverView struct {
	Root        string
	FindingID   string
	GrantEpoch  int
	ExpiryEpoch int
	State       string
}

// Verdict is one reachability adjudication. Path lists the modules from the
// pinned root module to the first reachable vulnerable module and Hops is the
// number of call edges on that path.
type Verdict struct {
	Root      string
	Epoch     int
	State     string
	Path      []string
	Hops      int
	FindingID string
	Blocked   bool
	Waived    bool
}

// moduleEntry keeps one module and its outgoing call edges. The map is keyed
// by target module so the same ordered pair can only exist once.
type moduleEntry struct {
	view  ModuleView
	calls map[string]CallEdge
}

// waiverEntry keeps one waiver keyed by root and finding.
type waiverEntry struct {
	view WaiverView
}

// sealedVerdict keeps the verdict of one root together with the epoch and
// waiver generation it was sealed under.
type sealedVerdict struct {
	epoch     int
	waiverGen uint64
	verdict   Verdict
}

// ReachAdjudicator decides whether a pinned build root can reach a vulnerable
// symbol through the dependency call graph. Every graph mutation advances the
// ledger epoch, and every waiver mutation advances the waiver generation.
type ReachAdjudicator struct {
	cfg              ReachLimits
	mu               sync.Mutex
	epoch            int
	waiverGen        uint64
	seq              uint64
	edgeCount        int
	activeFindings   int
	modules          map[string]*moduleEntry
	moduleIDs        map[string]int
	moduleNames      []string
	adj              [][]int
	moduleFindingIDs [][]string
	bfsMark          []uint64
	bfsParent        []int
	bfsToken         uint64
	findings         map[string]*FindingView
	findingsByModule map[string][]string
	roots            map[string]*RootView
	waivers          map[string]*waiverEntry
	verdicts         map[string]*sealedVerdict
}

// NewReachAdjudicator builds an empty adjudicator with the given bounds.
func NewReachAdjudicator(limits ReachLimits) *ReachAdjudicator {
	return &ReachAdjudicator{
		cfg:              limits,
		modules:          make(map[string]*moduleEntry),
		moduleIDs:        make(map[string]int),
		findings:         make(map[string]*FindingView),
		findingsByModule: make(map[string][]string),
		roots:            make(map[string]*RootView),
		waivers:          make(map[string]*waiverEntry),
		verdicts:         make(map[string]*sealedVerdict),
	}
}

// ApplyLimits replaces the bounds of the adjudicator. Degenerate bounds are
// rejected with ErrInvalidArgument and the previous bounds stay in force.
func (r *ReachAdjudicator) ApplyLimits(limits ReachLimits) error {
	if !validReachLimits(limits) {
		return ErrInvalidArgument
	}
	r.mu.Lock()
	r.cfg = limits
	r.mu.Unlock()
	return nil
}

// Limits returns the bounds the adjudicator was built with or last applied.
func (r *ReachAdjudicator) Limits() ReachLimits {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// RegisterModule adds one module to the call graph.
func (r *ReachAdjudicator) RegisterModule(module string) (ModuleView, error) {
	if module == "" {
		return ModuleView{}, ErrInvalidArgument
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.modules[module]; exists {
		return ModuleView{}, ErrModuleExists
	}
	if len(r.modules) >= r.cfg.MaxModules {
		return ModuleView{}, ErrModuleCap
	}
	id := len(r.moduleNames)
	r.moduleNames = append(r.moduleNames, module)
	r.moduleIDs[module] = id
	r.bfsMark = append(r.bfsMark, 0)
	r.bfsParent = append(r.bfsParent, 0)
	r.adj = append(r.adj, nil)
	r.moduleFindingIDs = append(r.moduleFindingIDs, append([]string(nil), r.findingsByModule[module]...))
	r.modules[module] = &moduleEntry{view: ModuleView{Module: module}}
	r.advanceEpochLocked()
	return r.moduleViewLocked(module), nil
}

// RemoveModule drops one module together with its incident call edges.
// Findings anchored to the module and roots pinned to it are retained as
// ledger records; only the graph node and its edges disappear.
func (r *ReachAdjudicator) RemoveModule(module string) error {
	if module == "" {
		return ErrInvalidArgument
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, exists := r.modules[module]
	if !exists {
		return ErrModuleUnknown
	}
	removedEdges := len(entry.calls)
	removedID := r.moduleIDs[module]
	if removedID < len(r.adj) {
		r.adj[removedID] = nil
	}
	delete(r.modules, module)
	for _, other := range r.modules {
		if _, linked := other.calls[module]; linked {
			delete(other.calls, module)
			removedEdges++
			otherID := r.moduleIDs[other.view.Module]
			if ids := r.adj[otherID]; otherID < len(r.adj) && len(ids) > 0 {
				for i, targetID := range ids {
					if targetID == removedID {
						r.adj[otherID] = append(ids[:i], ids[i+1:]...)
						break
					}
				}
			}
		}
	}
	r.edgeCount -= removedEdges
	r.advanceEpochLocked()
	return nil
}

// ModuleAt returns the public view of one module.
func (r *ReachAdjudicator) ModuleAt(module string) (ModuleView, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.modules[module]; !exists {
		return ModuleView{}, false
	}
	return r.moduleViewLocked(module), true
}

// LinkCall records one directed call edge between two registered modules.
func (r *ReachAdjudicator) LinkCall(from, to string) (CallEdge, error) {
	if from == "" || to == "" {
		return CallEdge{}, ErrInvalidArgument
	}
	if from == to {
		return CallEdge{}, ErrInvalidArgument
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	fromEntry, exists := r.modules[from]
	if !exists {
		return CallEdge{}, ErrModuleUnknown
	}
	if _, exists := r.modules[to]; !exists {
		return CallEdge{}, ErrModuleUnknown
	}
	if _, linked := fromEntry.calls[to]; linked {
		return CallEdge{}, ErrEdgeExists
	}
	if r.edgeCount >= r.cfg.MaxEdges {
		return CallEdge{}, ErrEdgeCap
	}
	r.advanceEpochLocked()
	edge := CallEdge{From: from, To: to, Epoch: r.epoch}
	if fromEntry.calls == nil {
		fromEntry.calls = make(map[string]CallEdge)
	}
	fromEntry.calls[to] = edge
	r.edgeCount++
	fromID := r.moduleIDs[from]
	toID := r.moduleIDs[to]
	r.adj[fromID] = append(r.adj[fromID], toID)
	return edge, nil
}

// UnlinkCall removes one directed call edge.
func (r *ReachAdjudicator) UnlinkCall(from, to string) error {
	if from == "" || to == "" {
		return ErrInvalidArgument
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	fromEntry, exists := r.modules[from]
	if !exists {
		return ErrEdgeUnknown
	}
	if _, linked := fromEntry.calls[to]; !linked {
		return ErrEdgeUnknown
	}
	delete(fromEntry.calls, to)
	r.edgeCount--
	fromID := r.moduleIDs[from]
	toID := r.moduleIDs[to]
	if ids := r.adj[fromID]; fromID < len(r.adj) && len(ids) > 0 {
		for i, targetID := range ids {
			if targetID == toID {
				r.adj[fromID] = append(ids[:i], ids[i+1:]...)
				break
			}
		}
	}
	r.advanceEpochLocked()
	return nil
}

// CallsOf lists the outgoing call edges of one module in target order.
func (r *ReachAdjudicator) CallsOf(module string) []CallEdge {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, exists := r.modules[module]
	if !exists || len(entry.calls) == 0 {
		return nil
	}
	edges := make([]CallEdge, 0, len(entry.calls))
	for _, edge := range entry.calls {
		edges = append(edges, edge)
	}
	sortCallEdges(edges)
	return edges
}

// AdvanceEpoch moves the ledger to its next epoch and returns it.
func (r *ReachAdjudicator) AdvanceEpoch() (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.advanceEpochLocked()
	return r.epoch, nil
}

// CurrentEpoch reports the current ledger epoch.
func (r *ReachAdjudicator) CurrentEpoch() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.epoch
}

// advanceEpochLocked moves the graph ledger one generation forward. The
// caller must hold r.mu.
func (r *ReachAdjudicator) advanceEpochLocked() {
	r.epoch++
	r.seq++
}

// advanceWaiverGenerationLocked moves the waiver generation forward. The
// caller must hold r.mu.
func (r *ReachAdjudicator) advanceWaiverGenerationLocked() {
	r.waiverGen++
	r.seq++
}

// moduleViewLocked rebuilds the public view from the current ledger facts so
// counts can never drift from the maps. The caller must hold r.mu.
func (r *ReachAdjudicator) moduleViewLocked(module string) ModuleView {
	entry := r.modules[module]
	view := ModuleView{Module: module, Calls: len(entry.calls)}
	for _, findingID := range r.findingsByModule[module] {
		if _, exists := r.findings[findingID]; exists {
			view.Findings++
		}
	}
	for _, root := range r.roots {
		if root.Module == module {
			view.PinnedRoots++
		}
	}
	return view
}

// activeFindingIDsOnIDLocked returns the active findings anchored to the module
// with the given dense id in identifier order. Retracted records stay in the
// ledger but never participate in reachability. The caller must hold r.mu.
func (r *ReachAdjudicator) activeFindingIDsOnIDLocked(id int) []string {
	ids := r.moduleFindingIDs[id]
	if len(ids) == 0 {
		return nil
	}
	active := make([]string, 0, len(ids))
	for _, findingID := range ids {
		if finding, exists := r.findings[findingID]; exists && finding.State == FindingActive {
			active = append(active, findingID)
		}
	}
	sort.Strings(active)
	return active
}

// effectiveWaiverLocked returns the live waiver for a root and finding, or
// nil when none exists, is revoked or has reached its expiry batch. Epoch is
// valid only while strictly below ExpiryEpoch. The caller must hold r.mu.
func (r *ReachAdjudicator) effectiveWaiverLocked(root, findingID string) *waiverEntry {
	waiver, exists := r.waivers[waiverKey(root, findingID)]
	if !exists {
		return nil
	}
	if waiver.view.State == WaiverRevoked {
		return nil
	}
	if r.epoch >= waiver.view.ExpiryEpoch {
		return nil
	}
	return waiver
}

// adjudicateLocked walks the call graph from the pinned root module using a
// visited-set BFS, expanding at most maxEdgeExpansionsPerVerdict edges. It
// returns the verdict facts bound to the current epoch; sealing and the
// ErrBlocked mapping belong to Adjudicate. The caller must hold r.mu.
func (r *ReachAdjudicator) adjudicateLocked(root *RootView) Verdict {
	verdict := Verdict{Root: root.Root, Epoch: r.epoch}
	startID, startExists := r.moduleIDs[root.Module]
	if !startExists {
		verdict.State = VerdictClear
		return verdict
	}
	if _, alive := r.modules[root.Module]; !alive {
		verdict.State = VerdictClear
		return verdict
	}

	// Dense integer scratch is reused across adjudications; the token marks
	// nodes visited by this run so no per-call visited map is needed.
	r.bfsToken++
	token := r.bfsToken
	mark := r.bfsMark
	parent := r.bfsParent
	queue := make([]int, 0, 64)
	mark[startID] = token
	parent[startID] = -1
	queue = append(queue, startID)
	head := 0
	expanded := 0
	var waivedCandidate *Verdict

	for head < len(queue) {
		currentID := queue[head]
		head++

		for _, findingID := range r.activeFindingIDsOnIDLocked(currentID) {
			path := r.pathForBFS(parent, currentID)
			if r.effectiveWaiverLocked(root.Root, findingID) == nil {
				return Verdict{
					Root:      root.Root,
					Epoch:     r.epoch,
					State:     VerdictBlocked,
					Path:      path,
					Hops:      len(path) - 1,
					FindingID: findingID,
					Blocked:   true,
				}
			}
			if waivedCandidate == nil {
				waivedCandidate = &Verdict{
					Root:      root.Root,
					Epoch:     r.epoch,
					State:     VerdictWaived,
					Path:      path,
					Hops:      len(path) - 1,
					FindingID: findingID,
					Waived:    true,
				}
			}
		}

		for _, toID := range r.adj[currentID] {
			if expanded >= maxEdgeExpansionsPerVerdict {
				head = len(queue)
				break
			}
			expanded++
			if mark[toID] == token {
				continue
			}
			mark[toID] = token
			parent[toID] = currentID
			queue = append(queue, toID)
		}
	}

	if waivedCandidate != nil {
		return *waivedCandidate
	}
	verdict.State = VerdictClear
	return verdict
}

// pathForBFS reconstructs the module name path from the root to target using
// the reused integer parent table.
func (r *ReachAdjudicator) pathForBFS(parent []int, target int) []string {
	path := make([]string, 0, 4)
	for id := target; id != -1; id = parent[id] {
		path = append(path, r.moduleNames[id])
	}
	for left, right := 0, len(path)-1; left < right; left, right = left+1, right-1 {
		path[left], path[right] = path[right], path[left]
	}
	return path
}

// cloneVerdict returns a verdict with an independent path slice.
func cloneVerdict(verdict Verdict) Verdict {
	cloned := verdict
	if len(verdict.Path) > 0 {
		cloned.Path = append(make([]string, 0, len(verdict.Path)), verdict.Path...)
	}
	return cloned
}

// sortCallEdges orders edges by target module and then epoch.
func sortCallEdges(edges []CallEdge) {
	sort.Slice(edges, func(i, j int) bool {
		if edges[i].To != edges[j].To {
			return edges[i].To < edges[j].To
		}
		return edges[i].Epoch < edges[j].Epoch
	})
}

// waiverKey names the unique waiver slot of one root and finding.
func waiverKey(root, findingID string) string {
	return root + "\x00" + findingID
}

// validReachLimits reports whether the bounds are usable.
func validReachLimits(limits ReachLimits) bool {
	return limits.MaxModules > 0 &&
		limits.MaxEdges > 0 &&
		limits.MaxFindings > 0 &&
		limits.MaxWaivers > 0
}
