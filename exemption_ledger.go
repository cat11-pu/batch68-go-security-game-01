package task

import (
	"encoding/json"
	"sort"
)

// reachLedgerFormat tags the opaque envelope produced by ExportLedger. The
// envelope wraps the documented reachLedger payload together with the seal
// generations so a restored adjudicator continues the same accounting.
const reachLedgerFormat = "gsb-batch69-reach-ledger/v1"

// FileFinding anchors one vulnerable symbol to a registered module. Finding
// identifiers are unique for the lifetime of the adjudicator: a retracted
// identifier can never be filed again.
func (r *ReachAdjudicator) FileFinding(finding FindingView) (FindingView, error) {
	if finding.FindingID == "" || finding.Module == "" {
		return FindingView{}, ErrInvalidArgument
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.findings[finding.FindingID]; exists {
		return FindingView{}, ErrFindingExists
	}
	if _, registered := r.modules[finding.Module]; !registered {
		return FindingView{}, ErrModuleUnknown
	}
	if r.activeFindings >= r.cfg.MaxFindings {
		return FindingView{}, ErrFindingCap
	}
	record := finding
	record.State = FindingActive
	r.findings[finding.FindingID] = &record
	r.findingsByModule[finding.Module] = append(r.findingsByModule[finding.Module], finding.FindingID)
	if id, ok := r.moduleIDs[finding.Module]; ok && id < len(r.moduleFindingIDs) {
		r.moduleFindingIDs[id] = append(r.moduleFindingIDs[id], finding.FindingID)
	}
	r.activeFindings++
	r.advanceEpochLocked()
	return record, nil
}

// RetractFinding retires one finding. Retracted finding identifiers stay
// taken and the record stops participating in reachability. Retraction
// releases one active-finding quota slot and advances the graph epoch so any
// sealed verdict for a root is recomputed.
func (r *ReachAdjudicator) RetractFinding(findingID string) error {
	if findingID == "" {
		return ErrInvalidArgument
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	finding, exists := r.findings[findingID]
	if !exists {
		return ErrFindingUnknown
	}
	if finding.State == FindingRetracted {
		return nil
	}
	finding.State = FindingRetracted
	r.activeFindings--
	r.advanceEpochLocked()
	return nil
}

// FindingAt returns one finding by identifier.
func (r *ReachAdjudicator) FindingAt(findingID string) (FindingView, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	finding, exists := r.findings[findingID]
	if !exists {
		return FindingView{}, false
	}
	return *finding, true
}

// PinRoot pins one build root at a module entry symbol. A root identifier can
// only be pinned once until it is unpinned.
func (r *ReachAdjudicator) PinRoot(root, module, entry string) (RootView, error) {
	if root == "" || module == "" {
		return RootView{}, ErrInvalidArgument
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.roots[root]; exists {
		return RootView{}, ErrRootExists
	}
	if _, registered := r.modules[module]; !registered {
		return RootView{}, ErrModuleUnknown
	}
	view := RootView{Root: root, Module: module, Entry: entry}
	r.roots[root] = &view
	r.advanceEpochLocked()
	return view, nil
}

// UnpinRoot drops one pinned build root together with its sealed conclusion.
// Waiver records are independent ledger entries and remain addressable.
func (r *ReachAdjudicator) UnpinRoot(root string) error {
	if root == "" {
		return ErrInvalidArgument
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.roots[root]; !exists {
		return ErrRootUnknown
	}
	delete(r.roots, root)
	delete(r.verdicts, root)
	r.advanceEpochLocked()
	return nil
}

// RootAt returns one pinned build root.
func (r *ReachAdjudicator) RootAt(root string) (RootView, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	pinned, exists := r.roots[root]
	if !exists {
		return RootView{}, false
	}
	return *pinned, true
}

// GrantWaiver accepts one finding for one root until the expiry epoch. Only an
// effective waiver (epoch strictly below ExpiryEpoch, not revoked) makes a
// reachable finding non-blocking. A waiver whose previous record has reached
// a terminal state may be re-granted on the same root/finding slot.
func (r *ReachAdjudicator) GrantWaiver(root, findingID string, expiryEpoch int) (WaiverView, error) {
	if root == "" || findingID == "" {
		return WaiverView{}, ErrInvalidArgument
	}
	if expiryEpoch <= r.CurrentEpoch() {
		return WaiverView{}, ErrInvalidArgument
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	currentEpoch := r.epoch
	if expiryEpoch <= currentEpoch {
		return WaiverView{}, ErrInvalidArgument
	}
	if _, exists := r.roots[root]; !exists {
		return WaiverView{}, ErrRootUnknown
	}
	if _, exists := r.findings[findingID]; !exists {
		return WaiverView{}, ErrFindingUnknown
	}
	key := waiverKey(root, findingID)
	if existing, exists := r.waivers[key]; exists && r.waiverEffectiveStateLocked(existing.view, currentEpoch) == WaiverActive {
		return WaiverView{}, ErrWaiverExists
	}
	liveWaivers := 0
	for _, waiver := range r.waivers {
		if r.waiverEffectiveStateLocked(waiver.view, currentEpoch) == WaiverActive {
			liveWaivers++
		}
	}
	if liveWaivers >= r.cfg.MaxWaivers {
		return WaiverView{}, ErrWaiverCap
	}
	view := WaiverView{
		Root:        root,
		FindingID:   findingID,
		GrantEpoch:  currentEpoch,
		ExpiryEpoch: expiryEpoch,
		State:       WaiverActive,
	}
	r.waivers[key] = &waiverEntry{view: view}
	r.advanceWaiverGenerationLocked()
	return view, nil
}

// RevokeWaiver withdraws one accepted risk waiver.
func (r *ReachAdjudicator) RevokeWaiver(root, findingID string) error {
	if root == "" || findingID == "" {
		return ErrInvalidArgument
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	waiver, exists := r.waivers[waiverKey(root, findingID)]
	if !exists {
		return ErrWaiverUnknown
	}
	waiver.view.State = WaiverRevoked
	r.advanceWaiverGenerationLocked()
	return nil
}

// WaiverAt returns one waiver by root and finding with its state evaluated at
// the current epoch, so an expiry batch equal to the current epoch is already
// reported expired.
func (r *ReachAdjudicator) WaiverAt(root, findingID string) (WaiverView, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	waiver, exists := r.waivers[waiverKey(root, findingID)]
	if !exists {
		return WaiverView{}, false
	}
	view := waiver.view
	view.State = r.waiverEffectiveStateLocked(waiver.view, r.epoch)
	return view, true
}

// waiverEffectiveStateLocked derives the public waiver state from the stored
// terminal state and the epoch/expiry batch. The caller must hold r.mu.
func (r *ReachAdjudicator) waiverEffectiveStateLocked(view WaiverView, epoch int) string {
	if view.State == WaiverRevoked {
		return WaiverRevoked
	}
	if epoch >= view.ExpiryEpoch {
		return WaiverExpired
	}
	return WaiverActive
}

// Adjudicate decides whether the pinned root reaches an active vulnerable
// symbol under the current epoch and waiver generation. The decision, the
// seal check and the write-back happen in one critical section so concurrent
// requests for the same root produce exactly one conclusion. Under the same
// epoch and waiver generation a second adjudication is rejected with
// ErrVerdictSealed. A blocking verdict is returned together with ErrBlocked
// so callers can inspect the path and finding.
func (r *ReachAdjudicator) Adjudicate(root string) (Verdict, error) {
	if root == "" {
		return Verdict{}, ErrInvalidArgument
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	pinned, exists := r.roots[root]
	if !exists {
		return Verdict{}, ErrRootUnknown
	}
	if sealed, exists := r.verdicts[root]; exists &&
		sealed.epoch == r.epoch && sealed.waiverGen == r.waiverGen {
		return Verdict{}, ErrVerdictSealed
	}
	verdict := r.adjudicateLocked(pinned)
	r.verdicts[root] = &sealedVerdict{
		epoch:     r.epoch,
		waiverGen: r.waiverGen,
		verdict:   cloneVerdict(verdict),
	}
	r.seq++
	if verdict.Blocked {
		return verdict, ErrBlocked
	}
	return verdict, nil
}

// VerdictOf returns the sealed verdict of one root. The returned path is an
// independent copy.
func (r *ReachAdjudicator) VerdictOf(root string) (Verdict, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	sealed, exists := r.verdicts[root]
	if !exists {
		return Verdict{}, false
	}
	return cloneVerdict(sealed.verdict), true
}

// reachLedger is the internal form sealed inside the opaque ledger envelope.
// It carries the epoch, the waiver generation and the per-waiver expiry so a
// restored adjudicator resumes at the same accounting point.
type reachLedger struct {
	Limits    ReachLimits
	Epoch     int
	WaiverGen uint64
	Seq       uint64
	Modules   []ModuleView
	Edges     []CallEdge
	Findings  []FindingView
	Roots     []RootView
	Waivers   []WaiverView
	Verdicts  []Verdict
}

// reachSealRecord binds one root verdict to the exact epoch and waiver
// generation under which it was sealed.
type reachSealRecord struct {
	Root      string `json:"root"`
	Epoch     int    `json:"epoch"`
	WaiverGen uint64 `json:"waiver_gen"`
}

// reachEnvelope is the opaque byte string handed out by ExportLedger.
type reachEnvelope struct {
	Format string            `json:"format"`
	Ledger reachLedger       `json:"ledger"`
	Seals  []reachSealRecord `json:"seals,omitempty"`
}

// marshalReachLedger encodes the payload that ExportLedger seals into its
// opaque envelope.
func marshalReachLedger(ledger reachLedger) ([]byte, error) {
	return json.Marshal(ledger)
}

// ExportLedger exports the graph, findings, roots, waivers, verdicts, epoch
// and counters as an opaque byte string.
func (r *ReachAdjudicator) ExportLedger() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	ledger := reachLedger{
		Limits:    r.cfg,
		Epoch:     r.epoch,
		WaiverGen: r.waiverGen,
		Seq:       r.seq,
	}

	moduleNames := make([]string, 0, len(r.modules))
	for name := range r.modules {
		moduleNames = append(moduleNames, name)
	}
	sort.Strings(moduleNames)
	for _, name := range moduleNames {
		ledger.Modules = append(ledger.Modules, r.moduleViewLocked(name))
		edges := r.CallsOfLocked(name)
		ledger.Edges = append(ledger.Edges, edges...)
	}

	findingIDs := make([]string, 0, len(r.findings))
	for id := range r.findings {
		findingIDs = append(findingIDs, id)
	}
	sort.Strings(findingIDs)
	for _, id := range findingIDs {
		ledger.Findings = append(ledger.Findings, *r.findings[id])
	}

	rootIDs := make([]string, 0, len(r.roots))
	for id := range r.roots {
		rootIDs = append(rootIDs, id)
	}
	sort.Strings(rootIDs)
	for _, id := range rootIDs {
		ledger.Roots = append(ledger.Roots, *r.roots[id])
	}

	waiverKeys := make([]string, 0, len(r.waivers))
	for key := range r.waivers {
		waiverKeys = append(waiverKeys, key)
	}
	sort.Strings(waiverKeys)
	for _, key := range waiverKeys {
		waiver := r.waivers[key]
		view := waiver.view
		view.State = r.waiverEffectiveStateLocked(waiver.view, r.epoch)
		ledger.Waivers = append(ledger.Waivers, view)
	}

	verdictRoots := make([]string, 0, len(r.verdicts))
	for root := range r.verdicts {
		verdictRoots = append(verdictRoots, root)
	}
	sort.Strings(verdictRoots)
	seals := make([]reachSealRecord, 0, len(r.verdicts))
	for _, root := range verdictRoots {
		sealed := r.verdicts[root]
		ledger.Verdicts = append(ledger.Verdicts, cloneVerdict(sealed.verdict))
		seals = append(seals, reachSealRecord{
			Root:      root,
			Epoch:     sealed.epoch,
			WaiverGen: sealed.waiverGen,
		})
	}

	return json.Marshal(reachEnvelope{Format: reachLedgerFormat, Ledger: ledger, Seals: seals})
}

// CallsOfLocked returns the sorted outgoing edges of one module. The caller
// must hold r.mu.
func (r *ReachAdjudicator) CallsOfLocked(module string) []CallEdge {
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

// loadedLedgerState is the fully validated replacement state for LoadLedger.
type loadedLedgerState struct {
	cfg              ReachLimits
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
	findings         map[string]*FindingView
	findingsByModule map[string][]string
	roots            map[string]*RootView
	waivers          map[string]*waiverEntry
	verdicts         map[string]*sealedVerdict
}

// LoadLedger replaces the whole adjudicator state with a ledger after
// validating the complete payload. A malformed ledger leaves the state
// untouched.
func (r *ReachAdjudicator) LoadLedger(data []byte) error {
	if len(data) == 0 {
		return ErrBadLedger
	}
	var envelope reachEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadLedger
	}
	state, err := validateReachEnvelope(&envelope)
	if err != nil {
		return err
	}

	r.mu.Lock()
	r.cfg = state.cfg
	r.epoch = state.epoch
	r.waiverGen = state.waiverGen
	r.seq = state.seq
	r.edgeCount = state.edgeCount
	r.activeFindings = state.activeFindings
	r.modules = state.modules
	r.moduleIDs = state.moduleIDs
	r.moduleNames = state.moduleNames
	r.adj = state.adj
	r.moduleFindingIDs = state.moduleFindingIDs
	r.bfsMark = make([]uint64, len(state.moduleNames))
	r.bfsParent = make([]int, len(state.moduleNames))
	r.bfsToken = 0
	r.findings = state.findings
	r.findingsByModule = state.findingsByModule
	r.roots = state.roots
	r.waivers = state.waivers
	r.verdicts = state.verdicts
	r.mu.Unlock()
	return nil
}

// validateReachEnvelope parses and reconciles every book inside the envelope
// without touching the receiver. It returns a ready-to-install state or
// ErrBadLedger for any inconsistency.
func validateReachEnvelope(envelope *reachEnvelope) (*loadedLedgerState, error) {
	if envelope.Format != reachLedgerFormat {
		return nil, ErrBadLedger
	}
	ledger := envelope.Ledger
	if !validReachLimits(ledger.Limits) || ledger.Epoch < 0 {
		return nil, ErrBadLedger
	}

	modules := make(map[string]*moduleEntry, len(ledger.Modules))
	moduleNames := make([]string, 0, len(ledger.Modules))
	moduleIDs := make(map[string]int, len(ledger.Modules))
	for _, view := range ledger.Modules {
		if view.Module == "" {
			return nil, ErrBadLedger
		}
		if _, duplicate := modules[view.Module]; duplicate {
			return nil, ErrBadLedger
		}
		id := len(moduleNames)
		moduleNames = append(moduleNames, view.Module)
		moduleIDs[view.Module] = id
		modules[view.Module] = &moduleEntry{
			view:  ModuleView{Module: view.Module},
			calls: make(map[string]CallEdge),
		}
	}

	edgePairs := make(map[string]bool, len(ledger.Edges))
	for _, edge := range ledger.Edges {
		if edge.From == "" || edge.To == "" || edge.From == edge.To {
			return nil, ErrBadLedger
		}
		from, ok := modules[edge.From]
		if !ok {
			return nil, ErrBadLedger
		}
		if _, ok := modules[edge.To]; !ok {
			return nil, ErrBadLedger
		}
		pairKey := edge.From + "\x00" + edge.To
		if edgePairs[pairKey] {
			return nil, ErrBadLedger
		}
		edgePairs[pairKey] = true
		if edge.Epoch < 0 || edge.Epoch > ledger.Epoch {
			return nil, ErrBadLedger
		}
		if _, exists := from.calls[edge.To]; exists {
			return nil, ErrBadLedger
		}
		from.calls[edge.To] = CallEdge{From: edge.From, To: edge.To, Epoch: edge.Epoch}
	}
	adj := make([][]int, len(moduleNames))
	for _, edge := range ledger.Edges {
		fromID := moduleIDs[edge.From]
		toID := moduleIDs[edge.To]
		adj[fromID] = append(adj[fromID], toID)
	}
	if len(ledger.Edges) > ledger.Limits.MaxEdges {
		return nil, ErrBadLedger
	}
	for _, view := range ledger.Modules {
		entry := modules[view.Module]
		if view.Calls != len(entry.calls) {
			return nil, ErrBadLedger
		}
	}

	findings := make(map[string]*FindingView, len(ledger.Findings))
	findingsByModule := make(map[string][]string)
	moduleFindingIDs := make([][]string, len(moduleNames))
	activeFindings := 0
	moduleFindingCounts := make(map[string]int)
	for _, finding := range ledger.Findings {
		if finding.FindingID == "" || finding.Module == "" {
			return nil, ErrBadLedger
		}
		switch finding.State {
		case FindingActive:
			activeFindings++
		case FindingRetracted:
		default:
			return nil, ErrBadLedger
		}
		if _, duplicate := findings[finding.FindingID]; duplicate {
			return nil, ErrBadLedger
		}
		record := finding
		findings[finding.FindingID] = &record
		findingsByModule[finding.Module] = append(findingsByModule[finding.Module], finding.FindingID)
		if id, ok := moduleIDs[finding.Module]; ok {
			moduleFindingIDs[id] = append(moduleFindingIDs[id], finding.FindingID)
		}
		moduleFindingCounts[finding.Module]++
	}
	if activeFindings > ledger.Limits.MaxFindings {
		return nil, ErrBadLedger
	}

	roots := make(map[string]*RootView, len(ledger.Roots))
	moduleRootCounts := make(map[string]int)
	for _, root := range ledger.Roots {
		if root.Root == "" || root.Module == "" {
			return nil, ErrBadLedger
		}
		if _, duplicate := roots[root.Root]; duplicate {
			return nil, ErrBadLedger
		}
		record := root
		roots[root.Root] = &record
		moduleRootCounts[root.Module]++
	}
	for _, view := range ledger.Modules {
		if view.Findings != moduleFindingCounts[view.Module] ||
			view.PinnedRoots != moduleRootCounts[view.Module] {
			return nil, ErrBadLedger
		}
	}

	waivers := make(map[string]*waiverEntry, len(ledger.Waivers))
	liveWaivers := 0
	waiverKeys := make(map[string]bool)
	for _, waiver := range ledger.Waivers {
		if waiver.Root == "" || waiver.FindingID == "" {
			return nil, ErrBadLedger
		}
		if _, ok := roots[waiver.Root]; !ok {
			return nil, ErrBadLedger
		}
		if _, ok := findings[waiver.FindingID]; !ok {
			return nil, ErrBadLedger
		}
		if waiver.GrantEpoch < 0 || waiver.ExpiryEpoch < 0 || waiver.ExpiryEpoch <= waiver.GrantEpoch {
			return nil, ErrBadLedger
		}
		switch waiver.State {
		case WaiverActive, WaiverExpired, WaiverRevoked:
		default:
			return nil, ErrBadLedger
		}
		key := waiverKey(waiver.Root, waiver.FindingID)
		if waiverKeys[key] {
			return nil, ErrBadLedger
		}
		waiverKeys[key] = true
		normalizedState := waiver.State
		if normalizedState != WaiverRevoked {
			if ledger.Epoch >= waiver.ExpiryEpoch {
				normalizedState = WaiverExpired
			} else {
				normalizedState = WaiverActive
			}
		}
		if waiver.State != normalizedState {
			return nil, ErrBadLedger
		}
		record := waiver
		record.State = normalizedState
		waivers[key] = &waiverEntry{view: record}
		if normalizedState == WaiverActive {
			liveWaivers++
		}
	}
	if liveWaivers > ledger.Limits.MaxWaivers {
		return nil, ErrBadLedger
	}

	sealByRoot := make(map[string]reachSealRecord, len(envelope.Seals))
	for _, seal := range envelope.Seals {
		if seal.Root == "" {
			return nil, ErrBadLedger
		}
		if _, duplicate := sealByRoot[seal.Root]; duplicate {
			return nil, ErrBadLedger
		}
		sealByRoot[seal.Root] = seal
	}

	verdicts := make(map[string]*sealedVerdict, len(ledger.Verdicts))
	verdictRoots := make(map[string]bool)
	for _, verdict := range ledger.Verdicts {
		if verdict.Root == "" {
			return nil, ErrBadLedger
		}
		if verdictRoots[verdict.Root] {
			return nil, ErrBadLedger
		}
		verdictRoots[verdict.Root] = true
		pinned, ok := roots[verdict.Root]
		if !ok {
			return nil, ErrBadLedger
		}
		if verdict.Epoch < 0 || verdict.Epoch > ledger.Epoch {
			return nil, ErrBadLedger
		}
		switch verdict.State {
		case VerdictClear:
			if verdict.Blocked || verdict.Waived || len(verdict.Path) != 0 || verdict.Hops != 0 || verdict.FindingID != "" {
				return nil, ErrBadLedger
			}
		case VerdictBlocked:
			if !verdict.Blocked || verdict.Waived || verdict.FindingID == "" || len(verdict.Path) < 1 {
				return nil, ErrBadLedger
			}
			if _, ok := findings[verdict.FindingID]; !ok {
				return nil, ErrBadLedger
			}
			if verdict.Hops != len(verdict.Path)-1 || verdict.Path[0] != pinned.Module {
				return nil, ErrBadLedger
			}
		case VerdictWaived:
			if verdict.Blocked || !verdict.Waived || verdict.FindingID == "" || len(verdict.Path) < 1 {
				return nil, ErrBadLedger
			}
			if _, ok := findings[verdict.FindingID]; !ok {
				return nil, ErrBadLedger
			}
			if verdict.Hops != len(verdict.Path)-1 || verdict.Path[0] != pinned.Module {
				return nil, ErrBadLedger
			}
		default:
			return nil, ErrBadLedger
		}
		sealEpoch := verdict.Epoch
		sealGen := ledger.WaiverGen
		if seal, ok := sealByRoot[verdict.Root]; ok {
			if seal.Epoch != verdict.Epoch || seal.WaiverGen > ledger.WaiverGen {
				return nil, ErrBadLedger
			}
			sealEpoch = seal.Epoch
			sealGen = seal.WaiverGen
		}
		copied := cloneVerdict(verdict)
		verdicts[verdict.Root] = &sealedVerdict{epoch: sealEpoch, waiverGen: sealGen, verdict: copied}
	}
	for root, seal := range sealByRoot {
		if !verdictRoots[root] {
			return nil, ErrBadLedger
		}
		if seal.Epoch < 0 || seal.Epoch > ledger.Epoch {
			return nil, ErrBadLedger
		}
	}

	return &loadedLedgerState{
		cfg:              ledger.Limits,
		epoch:            ledger.Epoch,
		waiverGen:        ledger.WaiverGen,
		seq:              ledger.Seq,
		edgeCount:        len(ledger.Edges),
		activeFindings:   activeFindings,
		modules:          modules,
		moduleIDs:        moduleIDs,
		moduleNames:      moduleNames,
		adj:              adj,
		moduleFindingIDs: moduleFindingIDs,
		findings:         findings,
		findingsByModule: findingsByModule,
		roots:            roots,
		waivers:          waivers,
		verdicts:         verdicts,
	}, nil
}
