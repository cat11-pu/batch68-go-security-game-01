package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the path rule guard.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrRulesetExists   = errors.New("ruleset already registered")
	ErrRulesetNotFound = errors.New("ruleset not found")
	ErrRulesetBound    = errors.New("ruleset is bound to a domain")
	ErrRuleExists      = errors.New("path rule already registered")
	ErrRuleNotFound    = errors.New("path rule not found")
	ErrRuleCap         = errors.New("path rule capacity exhausted")
	ErrRuleNotHandled  = errors.New("access right is not handled by the ruleset")
	ErrDomainExists    = errors.New("domain already bound")
	ErrDomainNotFound  = errors.New("domain not found")
	ErrLayerExists     = errors.New("ruleset already stacked on the domain")
	ErrLayerCap        = errors.New("layer capacity exhausted")
	ErrAccessDenied    = errors.New("access denied by a stacked layer")
	ErrBadSnapshot     = errors.New("malformed snapshot")
)

// Access rights understood by the guard.
const (
	AccessRead    = "read"
	AccessWrite   = "write"
	AccessExecute = "execute"
	AccessRemove  = "remove"
	AccessMake    = "make"
)

// Domain states kept by the guard.
const (
	DomainUnconfined = "unconfined"
	DomainConfined   = "confined"
)

// accessOrder is the canonical presentation and bit order for rights.
var accessOrder = [...]string{
	AccessRead,
	AccessWrite,
	AccessExecute,
	AccessRemove,
	AccessMake,
}

var accessRank = func() map[string]int {
	ranks := make(map[string]int, len(accessOrder))
	for rank, right := range accessOrder {
		ranks[right] = rank
	}
	return ranks
}()

// GuardConfig bounds one path rule guard.
type GuardConfig struct {
	MaxRulesets        int
	MaxRulesPerRuleset int
	MaxLayersPerDomain int
	MaxComparisons     int
}

// Ruleset is one set of handled access rights and the path rules under it.
type Ruleset struct {
	ID      string
	Handled []string
	Rules   int
	Bound   int
}

// Rule grants one or more access rights to a path hierarchy.
type Rule struct {
	Ruleset string
	Path    string
	Access  []string
}

// Domain is the confinement state of one process.
type Domain struct {
	PID    int
	Layers []string
	State  string
}

// GuardStats counts the activity of one guard.
type GuardStats struct {
	Rulesets    int
	Rules       int
	Domains     int
	Bound       int
	Checks      int
	Denied      int
	Rejected    int
	Comparisons int
}

// PathRuleGuard stacks path rule sets onto process domains and answers access
// decisions against every layer that handles the requested right.
type PathRuleGuard struct {
	cfg      GuardConfig
	mu       sync.RWMutex
	seq      uint64
	rulesets map[string]*rulesetEntry
	domains  map[int]*domainEntry

	ruleCount   int
	boundCount  int
	checks      atomic.Int64
	denied      atomic.Int64
	rejected    atomic.Int64
	comparisons atomic.Int64
}

// rulesetEntry stores the exact canonical path index for one ruleset.
// Prefix coverage is resolved by visiting the canonical prefixes of a request
// path; this avoids a separate map and node allocation for every path segment.
type rulesetEntry struct {
	view        Ruleset
	handledMask uint8
	rules       map[string]*ruleEntry
}

// ruleEntry is one registered path rule and its compact right mask.
type ruleEntry struct {
	ruleset string
	path    string
	key     string
	mask    uint8
}

// domainEntry is one confined process and its ordered layer stack.
type domainEntry struct {
	pid    int
	layers []string
	state  string
}

// NewPathRuleGuard builds an empty guard with the given bounds.
func NewPathRuleGuard(cfg GuardConfig) *PathRuleGuard {
	return &PathRuleGuard{
		cfg:      cfg,
		seq:      1,
		rulesets: make(map[string]*rulesetEntry),
		domains:  make(map[int]*domainEntry),
	}
}

// Configure replaces the bounds of the guard.
func (g *PathRuleGuard) Configure(cfg GuardConfig) error {
	if !validGuardConfig(cfg) {
		return ErrInvalidArgument
	}
	g.mu.Lock()
	g.cfg = cfg
	g.mu.Unlock()
	return nil
}

// Config returns the bounds the guard was built with.
func (g *PathRuleGuard) Config() GuardConfig {
	g.mu.RLock()
	cfg := g.cfg
	g.mu.RUnlock()
	return cfg
}

// Sequence reports the next logical sequence number.
func (g *PathRuleGuard) Sequence() uint64 {
	g.mu.RLock()
	seq := g.seq
	g.mu.RUnlock()
	return seq
}

// AddRuleset registers one ruleset with the access rights it handles.
func (g *PathRuleGuard) AddRuleset(id string, handled []string) (Ruleset, error) {
	normalized, mask, err := normalizeAccesses(handled)
	if err != nil {
		g.rejected.Add(1)
		return Ruleset{}, err
	}
	if id == "" {
		g.rejected.Add(1)
		return Ruleset{}, ErrInvalidArgument
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if g.cfg.MaxRulesets > 0 && len(g.rulesets) >= g.cfg.MaxRulesets {
		g.rejected.Add(1)
		return Ruleset{}, ErrRuleCap
	}
	if _, exists := g.rulesets[id]; exists {
		return Ruleset{}, ErrRulesetExists
	}

	entry := &rulesetEntry{
		view: Ruleset{
			ID:      id,
			Handled: normalized,
			Rules:   0,
			Bound:   0,
		},
		handledMask: mask,
		rules:       make(map[string]*ruleEntry),
	}
	g.rulesets[id] = entry
	g.seq++
	return rulesetView(entry), nil
}

// Ruleset returns one ruleset.
func (g *PathRuleGuard) Ruleset(id string) (Ruleset, bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	entry, ok := g.rulesets[id]
	if !ok {
		return Ruleset{}, false
	}
	return rulesetView(entry), true
}

// Rulesets reports how many rulesets are registered.
func (g *PathRuleGuard) Rulesets() int {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return len(g.rulesets)
}

// RemoveRuleset drops one ruleset that is not bound to any domain.
func (g *PathRuleGuard) RemoveRuleset(id string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	entry, ok := g.rulesets[id]
	if !ok {
		return ErrRulesetNotFound
	}
	if entry.view.Bound != 0 {
		return ErrRulesetBound
	}

	g.ruleCount -= len(entry.rules)
	delete(g.rulesets, id)
	g.seq++
	return nil
}

// AddRule grants access rights to one path hierarchy under a ruleset.
func (g *PathRuleGuard) AddRule(rulesetID, pathText string, access []string) (Rule, error) {
	_, accessMask, err := normalizeAccesses(access)
	if err != nil {
		g.rejected.Add(1)
		return Rule{}, err
	}
	key, err := canonicalPath(pathText)
	if err != nil {
		g.rejected.Add(1)
		return Rule{}, err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	ruleset, ok := g.rulesets[rulesetID]
	if !ok {
		return Rule{}, ErrRulesetNotFound
	}
	if accessMask&^ruleset.handledMask != 0 {
		g.rejected.Add(1)
		return Rule{}, ErrRuleNotHandled
	}
	if _, exists := ruleset.rules[key]; exists {
		return Rule{}, ErrRuleExists
	}
	if ruleset.view.Rules >= g.cfg.MaxRulesPerRuleset {
		g.rejected.Add(1)
		return Rule{}, ErrRuleCap
	}

	entry := &ruleEntry{
		ruleset: ruleset.view.ID,
		path:    pathText,
		key:     key,
		mask:    accessMask,
	}
	ruleset.rules[key] = entry
	ruleset.view.Rules++
	g.ruleCount++
	g.seq++
	return ruleView(entry), nil
}

// RemoveRule drops one path rule from a ruleset.
func (g *PathRuleGuard) RemoveRule(rulesetID, pathText string) error {
	key, err := canonicalPath(pathText)
	if err != nil {
		g.rejected.Add(1)
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	ruleset, ok := g.rulesets[rulesetID]
	if !ok {
		return ErrRulesetNotFound
	}
	if _, ok := ruleset.rules[key]; !ok {
		return ErrRuleNotFound
	}

	delete(ruleset.rules, key)
	ruleset.view.Rules--
	g.ruleCount--
	g.seq++
	return nil
}

// RulesOf lists the path rules of one ruleset in ascending path order.
func (g *PathRuleGuard) RulesOf(rulesetID string) []Rule {
	g.mu.RLock()
	defer g.mu.RUnlock()

	ruleset, ok := g.rulesets[rulesetID]
	if !ok {
		return nil
	}
	rules := make([]Rule, 0, len(ruleset.rules))
	for _, entry := range ruleset.rules {
		rules = append(rules, ruleView(entry))
	}
	sort.SliceStable(rules, func(i, j int) bool {
		return rules[i].Path < rules[j].Path
	})
	return rules
}

// Rule returns one path rule.
func (g *PathRuleGuard) Rule(rulesetID, pathText string) (Rule, bool) {
	key, err := canonicalPath(pathText)
	if err != nil {
		return Rule{}, false
	}

	g.mu.RLock()
	defer g.mu.RUnlock()

	ruleset, ok := g.rulesets[rulesetID]
	if !ok {
		return Rule{}, false
	}
	entry, ok := ruleset.rules[key]
	if !ok {
		return Rule{}, false
	}
	return ruleView(entry), true
}

// BindDomain confines one process with a first ruleset layer.
func (g *PathRuleGuard) BindDomain(pid int, rulesetID string) (Domain, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, exists := g.domains[pid]; exists {
		return Domain{}, ErrDomainExists
	}
	ruleset, ok := g.rulesets[rulesetID]
	if !ok {
		return Domain{}, ErrRulesetNotFound
	}

	domain := &domainEntry{
		pid:    pid,
		layers: []string{ruleset.view.ID},
		state:  DomainConfined,
	}
	g.domains[pid] = domain
	ruleset.view.Bound++
	g.boundCount++
	g.seq++
	return domainView(domain), nil
}

// StackDomain adds one more ruleset layer to a confined process.
func (g *PathRuleGuard) StackDomain(pid int, rulesetID string) (Domain, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	domain, ok := g.domains[pid]
	if !ok {
		return Domain{}, ErrDomainNotFound
	}
	ruleset, ok := g.rulesets[rulesetID]
	if !ok {
		return Domain{}, ErrRulesetNotFound
	}

	layerID := ruleset.view.ID
	for _, layer := range domain.layers {
		if layer == layerID {
			return Domain{}, ErrLayerExists
		}
	}
	if len(domain.layers) >= g.cfg.MaxLayersPerDomain {
		g.rejected.Add(1)
		return Domain{}, ErrLayerCap
	}

	domain.layers = append(domain.layers, layerID)
	ruleset.view.Bound++
	g.boundCount++
	g.seq++
	return domainView(domain), nil
}

// Domain returns the confinement state of one process.
func (g *PathRuleGuard) Domain(pid int) (Domain, bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	domain, ok := g.domains[pid]
	if !ok {
		return Domain{}, false
	}
	return domainView(domain), true
}

// LayersOf lists the ruleset layers of one domain in binding order.
func (g *PathRuleGuard) LayersOf(pid int) []string {
	g.mu.RLock()
	defer g.mu.RUnlock()
	domain, ok := g.domains[pid]
	if !ok {
		return nil
	}
	return cloneStrings(domain.layers)
}

// DetachDomain removes every layer from one process.
func (g *PathRuleGuard) DetachDomain(pid int) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	domain, ok := g.domains[pid]
	if !ok {
		return 0, ErrDomainNotFound
	}

	removed := len(domain.layers)
	for _, layerID := range domain.layers {
		if ruleset, ok := g.rulesets[layerID]; ok {
			ruleset.view.Bound--
		}
	}
	delete(g.domains, pid)
	g.boundCount -= removed
	g.seq++
	return removed, nil
}

// CheckAccess decides one access request for a process.
func (g *PathRuleGuard) CheckAccess(pid int, pathText, access string) error {
	g.checks.Add(1)

	bit, knownAccess := accessBit(access)
	requestPath, pathErr := canonicalPath(pathText)
	if !knownAccess || pathErr != nil {
		g.mu.RLock()
		_, domainKnown := g.domains[pid]
		g.mu.RUnlock()
		if domainKnown {
			g.rejected.Add(1)
		}
		return ErrInvalidArgument
	}

	g.mu.RLock()
	defer g.mu.RUnlock()

	domain, exists := g.domains[pid]
	if !exists {
		return nil
	}

	compared := 0
	for _, layerID := range domain.layers {
		ruleset := g.rulesets[layerID]
		if ruleset == nil || ruleset.handledMask&bit == 0 {
			continue
		}
		granted, ruleComparisons := ruleset.grantsRight(requestPath, bit)
		compared += ruleComparisons
		if !granted {
			g.denied.Add(1)
			g.comparisons.Add(int64(compared))
			return ErrAccessDenied
		}
	}
	g.comparisons.Add(int64(compared))
	return nil
}

// EffectiveAccess lists the rights one process may exercise on a path.
func (g *PathRuleGuard) EffectiveAccess(pid int, pathText string) []string {
	requestPath, err := canonicalPath(pathText)
	if err != nil {
		return nil
	}

	g.mu.RLock()
	defer g.mu.RUnlock()

	domain, ok := g.domains[pid]
	if !ok {
		return nil
	}

	seenMask := uint8(0)
	allowedMask := uint8(0)
	compared := 0
	for _, layerID := range domain.layers {
		ruleset := g.rulesets[layerID]
		if ruleset == nil {
			continue
		}
		grantedMask, ruleComparisons := ruleset.grantMask(requestPath)
		compared += ruleComparisons

		for rank := range accessOrder {
			bit := uint8(1) << rank
			if ruleset.handledMask&bit == 0 {
				continue
			}
			if seenMask&bit == 0 {
				seenMask |= bit
				if grantedMask&bit != 0 {
					allowedMask |= bit
				}
			} else if allowedMask&bit != 0 && grantedMask&bit == 0 {
				allowedMask &^= bit
			}
		}
	}
	g.comparisons.Add(int64(compared))

	effective := make([]string, 0, len(accessOrder))
	for rank, right := range accessOrder {
		if allowedMask&(uint8(1)<<rank) != 0 {
			effective = append(effective, right)
		}
	}
	return effective
}

// Domains reports how many process domains are confined.
func (g *PathRuleGuard) Domains() int {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return len(g.domains)
}

// Stats reports the counters of the guard.
func (g *PathRuleGuard) Stats() GuardStats {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.statsSnapshotLocked()
}

// Snapshot exports rulesets, rules, domains and counters.
func (g *PathRuleGuard) Snapshot() ([]byte, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	snapshot := guardSnapshot{
		Config: g.cfg,
		Seq:    g.seq,
		Stats:  g.statsSnapshotLocked(),
	}

	rulesetIDs := make([]string, 0, len(g.rulesets))
	for id := range g.rulesets {
		rulesetIDs = append(rulesetIDs, id)
	}
	sort.Strings(rulesetIDs)

	for _, id := range rulesetIDs {
		ruleset := g.rulesets[id]
		snapshot.Rulesets = append(snapshot.Rulesets, rulesetView(ruleset))

		keys := make([]string, 0, len(ruleset.rules))
		for key := range ruleset.rules {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			snapshot.Rules = append(snapshot.Rules, ruleView(ruleset.rules[key]))
		}
	}

	pids := make([]int, 0, len(g.domains))
	for pid := range g.domains {
		pids = append(pids, pid)
	}
	sort.Ints(pids)
	for _, pid := range pids {
		snapshot.Domains = append(snapshot.Domains, domainView(g.domains[pid]))
	}

	return marshalGuardSnapshot(snapshot)
}

// Restore replaces the whole guard state with a snapshot.
func (g *PathRuleGuard) Restore(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	var snapshot guardSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if !validGuardConfig(snapshot.Config) || snapshot.Seq == 0 || !validStats(snapshot.Stats) {
		return ErrBadSnapshot
	}

	nextRulesets := make(map[string]*rulesetEntry, len(snapshot.Rulesets))
	nextRules := 0
	for _, recorded := range snapshot.Rulesets {
		if recorded.ID == "" || len(recorded.Handled) == 0 {
			return ErrBadSnapshot
		}
		handled, mask, err := normalizeAccesses(recorded.Handled)
		if err != nil {
			return ErrBadSnapshot
		}
		if _, exists := nextRulesets[recorded.ID]; exists {
			return ErrBadSnapshot
		}
		nextRulesets[recorded.ID] = &rulesetEntry{
			view: Ruleset{
				ID:      recorded.ID,
				Handled: handled,
				Rules:   0,
				Bound:   0,
			},
			handledMask: mask,
			rules:       make(map[string]*ruleEntry),
		}
	}

	for _, recordedRule := range snapshot.Rules {
		ruleset, ok := nextRulesets[recordedRule.Ruleset]
		if !ok {
			return ErrBadSnapshot
		}
		_, accessMask, err := normalizeAccesses(recordedRule.Access)
		if err != nil || accessMask&^ruleset.handledMask != 0 {
			return ErrBadSnapshot
		}
		key, err := canonicalPath(recordedRule.Path)
		if err != nil {
			return ErrBadSnapshot
		}
		if _, exists := ruleset.rules[key]; exists {
			return ErrBadSnapshot
		}

		entry := &ruleEntry{
			ruleset: ruleset.view.ID,
			path:    recordedRule.Path,
			key:     key,
			mask:    accessMask,
		}
		ruleset.rules[key] = entry
		ruleset.view.Rules++
		nextRules++
	}

	nextDomains := make(map[int]*domainEntry, len(snapshot.Domains))
	nextBound := 0
	for _, recordedDomain := range snapshot.Domains {
		if recordedDomain.PID <= 0 || recordedDomain.State != DomainConfined || len(recordedDomain.Layers) == 0 {
			return ErrBadSnapshot
		}
		if _, exists := nextDomains[recordedDomain.PID]; exists {
			return ErrBadSnapshot
		}
		if len(recordedDomain.Layers) > snapshot.Config.MaxLayersPerDomain {
			return ErrBadSnapshot
		}

		domain := &domainEntry{
			pid:    recordedDomain.PID,
			layers: make([]string, 0, len(recordedDomain.Layers)),
			state:  DomainConfined,
		}
		seenLayers := make(map[string]struct{}, len(recordedDomain.Layers))
		for _, layerID := range recordedDomain.Layers {
			ruleset, ok := nextRulesets[layerID]
			if !ok {
				return ErrBadSnapshot
			}
			if _, duplicate := seenLayers[layerID]; duplicate {
				return ErrBadSnapshot
			}
			seenLayers[layerID] = struct{}{}
			domain.layers = append(domain.layers, ruleset.view.ID)
			ruleset.view.Bound++
			nextBound++
		}
		nextDomains[recordedDomain.PID] = domain
	}

	for _, recorded := range snapshot.Rulesets {
		entry := nextRulesets[recorded.ID]
		if recorded.Rules != entry.view.Rules || recorded.Bound != entry.view.Bound {
			return ErrBadSnapshot
		}
	}
	if snapshot.Stats.Rulesets != len(nextRulesets) ||
		snapshot.Stats.Rules != nextRules ||
		snapshot.Stats.Domains != len(nextDomains) ||
		snapshot.Stats.Bound != nextBound {
		return ErrBadSnapshot
	}

	g.cfg = snapshot.Config
	g.seq = snapshot.Seq
	g.rulesets = nextRulesets
	g.domains = nextDomains
	g.ruleCount = nextRules
	g.boundCount = nextBound
	g.checks.Store(int64(snapshot.Stats.Checks))
	g.denied.Store(int64(snapshot.Stats.Denied))
	g.rejected.Store(int64(snapshot.Stats.Rejected))
	g.comparisons.Store(int64(snapshot.Stats.Comparisons))
	return nil
}

// guardSnapshot is the serialized form written by Snapshot.
type guardSnapshot struct {
	Config   GuardConfig
	Seq      uint64
	Rulesets []Ruleset
	Rules    []Rule
	Domains  []Domain
	Stats    GuardStats
}

// marshalGuardSnapshot encodes a snapshot.
func marshalGuardSnapshot(snap guardSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}

// validGuardConfig reports whether the bounds are usable.
func validGuardConfig(cfg GuardConfig) bool {
	return cfg.MaxRulesets > 0 && cfg.MaxRulesPerRuleset > 0 && cfg.MaxLayersPerDomain > 0 && cfg.MaxComparisons > 0
}

func validStats(stats GuardStats) bool {
	return stats.Rulesets >= 0 && stats.Rules >= 0 && stats.Domains >= 0 && stats.Bound >= 0 &&
		stats.Checks >= 0 && stats.Denied >= 0 && stats.Rejected >= 0 && stats.Comparisons >= 0
}

func (g *PathRuleGuard) statsSnapshotLocked() GuardStats {
	return GuardStats{
		Rulesets:    len(g.rulesets),
		Rules:       g.ruleCount,
		Domains:     len(g.domains),
		Bound:       g.boundCount,
		Checks:      int(g.checks.Load()),
		Denied:      int(g.denied.Load()),
		Rejected:    int(g.rejected.Load()),
		Comparisons: int(g.comparisons.Load()),
	}
}

func rulesetView(entry *rulesetEntry) Ruleset {
	view := entry.view
	view.Handled = cloneStrings(entry.view.Handled)
	return view
}

func domainView(entry *domainEntry) Domain {
	return Domain{
		PID:    entry.pid,
		Layers: cloneStrings(entry.layers),
		State:  entry.state,
	}
}

func ruleView(entry *ruleEntry) Rule {
	return Rule{
		Ruleset: entry.ruleset,
		Path:    entry.path,
		Access:  rightsForMask(entry.mask),
	}
}

func cloneStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}

func rightsForMask(mask uint8) []string {
	rights := make([]string, 0, len(accessOrder))
	for rank, right := range accessOrder {
		if mask&(uint8(1)<<rank) != 0 {
			rights = append(rights, right)
		}
	}
	return rights
}

func accessBit(access string) (uint8, bool) {
	for rank, right := range accessOrder {
		if access == right {
			return uint8(1) << rank, true
		}
	}
	return 0, false
}

func normalizeAccesses(accesses []string) ([]string, uint8, error) {
	if len(accesses) == 0 {
		return nil, 0, ErrInvalidArgument
	}

	ranks := make([]int, 0, len(accesses))
	seen := make(map[string]struct{}, len(accesses))
	mask := uint8(0)
	for _, access := range accesses {
		rank, ok := accessRank[access]
		if !ok {
			return nil, 0, ErrInvalidArgument
		}
		if _, duplicate := seen[access]; duplicate {
			continue
		}
		seen[access] = struct{}{}
		ranks = append(ranks, rank)
		mask |= uint8(1) << rank
	}
	sort.Ints(ranks)

	normalized := make([]string, len(ranks))
	for index, rank := range ranks {
		normalized[index] = accessOrder[rank]
	}
	return normalized, mask, nil
}

func canonicalPath(pathText string) (string, error) {
	if pathText == "" || strings.IndexByte(pathText, 0) >= 0 {
		return "", ErrInvalidArgument
	}
	return path.Clean(pathText), nil
}

// forEachPathPrefix visits the root hierarchy and every segment prefix of a
// canonical path in root-to-leaf order. The prefix strings are substrings of
// path and therefore do not allocate during iteration.
func forEachPathPrefix(pathText string, visit func(prefix string) bool) {
	start := 0
	if strings.HasPrefix(pathText, "/") {
		if !visit("/") {
			return
		}
		start = 1
	}

	for start < len(pathText) {
		relativeSlash := strings.IndexByte(pathText[start:], '/')
		end := len(pathText)
		if relativeSlash >= 0 {
			end = start + relativeSlash
		}
		if !visit(pathText[:end]) {
			return
		}
		if relativeSlash < 0 {
			return
		}
		start = end + 1
	}
}

func (ruleset *rulesetEntry) grantsRight(requestPath string, bit uint8) (bool, int) {
	compared := 0
	granted := false
	forEachPathPrefix(requestPath, func(prefix string) bool {
		entry := ruleset.rules[prefix]
		if entry == nil {
			return true
		}
		compared++
		if entry.mask&bit != 0 {
			granted = true
			return false
		}
		return true
	})
	return granted, compared
}

func (ruleset *rulesetEntry) grantMask(requestPath string) (uint8, int) {
	grantedMask := uint8(0)
	compared := 0
	forEachPathPrefix(requestPath, func(prefix string) bool {
		entry := ruleset.rules[prefix]
		if entry == nil {
			return true
		}
		compared++
		grantedMask |= entry.mask
		return true
	})
	return grantedMask, compared
}
