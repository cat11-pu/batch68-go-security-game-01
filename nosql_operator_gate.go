package task

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/gob"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
)

var snapshotMagic = []byte("QOG1")

// Errors reported by the query operator gate.
var (
	ErrConfig              = errors.New("invalid operator gate config")
	ErrArgument            = errors.New("invalid operator gate argument")
	ErrUnknownCollection   = errors.New("unknown collection")
	ErrDuplicateCollection = errors.New("collection already declared")
	ErrCollectionLimit     = errors.New("collection table full")
	ErrVersionOrder        = errors.New("policy version must move forward")
	ErrDuplicateOperator   = errors.New("policy repeats an operator")
	ErrOperatorLimit       = errors.New("operator table full")
	ErrPolicyDepth         = errors.New("policy depth is out of range")
	ErrDuplicateField      = errors.New("policy repeats a field")
	ErrProjectionLimit     = errors.New("projection declares too many fields")
	ErrConditionLimit      = errors.New("query carries too many conditions")
	ErrUnknownVersion      = errors.New("policy version is not retained")
	ErrSameVersion         = errors.New("policy version is already active")
	ErrSnapshot            = errors.New("malformed operator gate snapshot")
	ErrInvariant           = errors.New("operator gate invariant violated")
)

// Config bounds one query operator gate. Every bound must be positive.
type Config struct {
	MaxCollections int // collections that may be declared
	MaxOperators   int // distinct operator descriptors the retained versions may hold
	MaxHistory     int // policy versions retained per collection
	MaxDepth       int // deepest field path a policy may allow
	MaxProjection  int // fields one policy projection may list
	MaxConditions  int // conditions one query may carry
	MaxPaths       int // compiled path entries the gate may hold
	MaxScan        int // path entries one sweep may inspect
}

// PolicySpec declares one policy version of one collection.
type PolicySpec struct {
	Version    uint64
	Allowed    []string
	MaxDepth   int
	Projection []string
}

// PolicyView reports one collection's active policy.
type PolicyView struct {
	Collection string
	Version    uint64
	Operators  int
	Depth      int
	Projection int
	History    int
	Memory     int
	Revision   uint64
}

// Condition is one field, operator and value of a query.
type Condition struct {
	Field    string
	Operator string
	Value    string
}

// QuerySpec is one query to judge.
type QuerySpec struct {
	Conditions []Condition
	Projection []string
}

// Decision is the outcome of one query judgement.
type Decision struct {
	Collection string
	Version    uint64
	Allowed    bool
	Operator   string
	Field      string
	Depth      int
	Projected  int
	Scanned    int
	Revision   uint64
}

// PathView reports one field path judgement.
type PathView struct {
	Collection string
	Path       string
	Depth      int
	Allowed    bool
	Revision   uint64
}

// ProjectionView reports one projection judgement.
type ProjectionView struct {
	Collection string
	Fields     int
	Allowed    bool
	Revision   uint64
}

// SweepReport describes one pass over the compiled path index.
type SweepReport struct {
	Swept     int
	Remaining int
	Scanned   int
	Revision  uint64
}

// Summary reports the shape of the gate.
type Summary struct {
	Collections int
	Policies    int
	Operators   int
	Paths       int
	Memory      int
	Revision    uint64
}

// Stats counts the activity of one gate.
type Stats struct {
	Declared    int64
	Updated     int64
	Rollbacks   int64
	Validations int64
	Allowed     int64
	Denied      int64
	Sweeps      int64
	Rejected    int64
	Restores    int64
	Collections int
	Operators   int
	Paths       int
	Memory      int
	Scanned     int
	Revision    uint64
}

// policyRow keeps one retained policy version.
type policyRow struct {
	version    uint64
	allowed    []string
	depth      int
	projection []string
	memory     int
	quota      bool
}

// collectionRow keeps one collection and its retained policy versions.
type collectionRow struct {
	name     string
	version  uint64
	active   *policyRow
	history  map[uint64]*policyRow
	order    []uint64
	revision uint64
	pathKeys []string
}

// pathNode keeps the compiled path index in insertion order. Paths are only an
// accelerator: policy rows remain the source of truth for depth decisions.
type pathNode struct {
	key        string
	depth      int
	prev, next *pathNode
}

type snapshotPolicy struct {
	Version    uint64
	Allowed    []string
	Depth      int
	Projection []string
	Quota      bool
}

type snapshotCollection struct {
	Name          string
	ActiveVersion uint64
	Revision      uint64
	Policies      []snapshotPolicy
	PathKeys      []string
}

type snapshotPath struct {
	Key   string
	Depth int
}

type snapshotPayload struct {
	Config       Config
	Generation   uint64
	Collections  []snapshotCollection
	Paths        []snapshotPath
	Stats        Stats
	LastDecision Decision
	LastRollback PolicyView
	LastSweep    SweepReport
}

// QueryOperatorGate arbitrates the operator allow lists, the field path depth
// bounds and the projection policies of a set of collections. The policy side
// keeps the retained versions, the active version, the depth bound and the
// projection; the operator side keeps the operator descriptors referenced by
// the active versions; the path side keeps the compiled depth index. All three
// share one collection cap, one operator cap, one path cap, one history bound,
// one generation and one set of counters.
//
// Every accepted state change advances the generation by exactly one. Rejected
// calls, read-only queries and denied judgements leave it unchanged. A restore
// advances the generation once over the restored value.
type QueryOperatorGate struct {
	cfg Config

	mu          sync.RWMutex
	generation  uint64
	collections map[string]*collectionRow
	operators   map[string]int
	exemptOps   map[string]int
	quotaCount  int
	policyCount int
	memory      int

	pathHead    *pathNode
	pathTail    *pathNode
	pathEntries map[string]*pathNode

	statsMu      sync.Mutex
	stats        Stats
	lastDecision Decision
	lastRollback PolicyView
	lastSweep    SweepReport
}

// NewQueryOperatorGate builds an empty gate with the given bounds.
func NewQueryOperatorGate(cfg Config) *QueryOperatorGate {
	return &QueryOperatorGate{
		cfg:         cfg,
		collections: make(map[string]*collectionRow),
		operators:   make(map[string]int),
		exemptOps:   make(map[string]int),
		pathEntries: make(map[string]*pathNode),
	}
}

// Config returns the bounds the gate was built with.
func (g *QueryOperatorGate) Config() Config {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive. A shrink is accepted: collections, retained versions and compiled
// paths that already exist are kept, and only later declarations are judged
// against the new bounds.
func (g *QueryOperatorGate) Configure(cfg Config) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validConfig(cfg) {
		g.reject()
		return ErrConfig
	}
	g.cfg = cfg
	g.generation++
	g.refreshStatsLocked()
	return nil
}

// Generation reports the current revision of the whole gate.
func (g *QueryOperatorGate) Generation() uint64 {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.generation
}

// DeclarePolicy declares the first policy version of one collection. The
// version must be at least one, the operator list must be non-empty and unique,
// the depth must stay inside the configured bound and the projection must fit
// its bound. The declared operators become the active operator set.
func (g *QueryOperatorGate) DeclarePolicy(collection string, spec PolicySpec) (PolicyView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validConfig(g.cfg) {
		g.reject()
		return PolicyView{}, ErrConfig
	}
	if collection == "" {
		g.reject()
		return PolicyView{}, ErrArgument
	}
	if _, exists := g.collections[collection]; exists {
		g.reject()
		return PolicyView{}, ErrDuplicateCollection
	}
	if len(g.collections) > g.cfg.MaxCollections {
		g.reject()
		return PolicyView{}, ErrCollectionLimit
	}
	row, err := makePolicyRow(spec, g.cfg, true)
	if err != nil {
		g.reject()
		return PolicyView{}, err
	}
	newOperators := 0
	for _, operator := range row.allowed {
		if g.operators[operator] == g.exemptOps[operator] {
			newOperators++
		}
	}
	if g.quotaCount+newOperators > g.cfg.MaxOperators {
		g.reject()
		return PolicyView{}, ErrOperatorLimit
	}
	if len(g.collections) >= g.cfg.MaxCollections {
		g.reject()
		return PolicyView{}, ErrCollectionLimit
	}

	g.collections[collection] = &collectionRow{
		name:     collection,
		version:  row.version,
		active:   row,
		history:  map[uint64]*policyRow{row.version: row},
		order:    []uint64{row.version},
		revision: 1,
	}
	g.addOperatorRefs(row)
	g.policyCount++
	g.memory += row.memory
	c := g.collections[collection]
	g.compileCollectionPathsLocked(c)
	g.generation++
	g.statsMu.Lock()
	g.stats.Declared++
	g.statsMu.Unlock()
	g.refreshStatsLocked()
	return g.policyViewLocked(c), nil
}

// UpdatePolicy declares a newer policy version of one collection. The version
// must move forward. The retained history keeps its newest versions inside the
// history bound and a version dropped by that bound returns its operator
// descriptors to the operator bound. The active operator set is replaced by the
// new version's.
func (g *QueryOperatorGate) UpdatePolicy(collection string, spec PolicySpec) (PolicyView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validConfig(g.cfg) {
		g.reject()
		return PolicyView{}, ErrConfig
	}
	c, exists := g.collections[collection]
	if !exists {
		g.reject()
		return PolicyView{}, ErrUnknownCollection
	}
	row, err := makePolicyRow(spec, g.cfg, true)
	if err != nil {
		g.reject()
		return PolicyView{}, err
	}
	if len(c.order) == 0 || row.version <= c.order[len(c.order)-1] {
		g.reject()
		return PolicyView{}, ErrVersionOrder
	}

	drop := len(c.order) + 1 - g.cfg.MaxHistory
	if drop < 0 {
		drop = 0
	}
	type quotaDelta struct {
		quota  int
		exempt int
		added  bool
	}
	delta := make(map[string]quotaDelta)
	for i := 0; i < drop && i < len(c.order); i++ {
		evicted := c.history[c.order[i]]
		for _, operator := range evicted.allowed {
			change := delta[operator]
			if evicted.quota {
				change.quota++
			} else {
				change.exempt++
			}
			delta[operator] = change
		}
	}
	for _, operator := range row.allowed {
		change := delta[operator]
		change.added = true
		delta[operator] = change
	}
	resultOperators := g.quotaCount
	for operator, change := range delta {
		oldCount := g.operators[operator]
		oldExempt := g.exemptOps[operator]
		oldQuota := oldCount > oldExempt
		newCount := oldCount - change.quota - change.exempt
		newExempt := oldExempt - change.exempt
		if change.added {
			newCount++
		}
		newQuota := newCount > newExempt
		if !oldQuota && newQuota {
			resultOperators++
		} else if oldQuota && !newQuota {
			resultOperators--
		}
	}
	if resultOperators > g.cfg.MaxOperators {
		g.reject()
		return PolicyView{}, ErrOperatorLimit
	}

	c.order = append(c.order, row.version)
	c.history[row.version] = row
	c.active = row
	c.version = row.version
	c.revision++
	g.addOperatorRefs(row)
	g.policyCount++
	g.memory += row.memory
	for len(c.order) > g.cfg.MaxHistory {
		oldVersion := c.order[0]
		c.order = c.order[1:]
		old := c.history[oldVersion]
		delete(c.history, oldVersion)
		g.releaseOperatorRefs(old)
		g.policyCount--
		g.memory -= old.memory
	}
	g.compileCollectionPathsLocked(c)
	g.generation++
	g.statsMu.Lock()
	g.stats.Updated++
	g.statsMu.Unlock()
	g.refreshStatsLocked()
	return g.policyViewLocked(c), nil
}

// RollbackPolicyVersion makes one retained older version active again. The
// target must be retained, older than the active version and different from
// it. The operator set and the compiled path index must follow the version
// that becomes active, and the operator slots held only by the abandoned
// version must be released.
func (g *QueryOperatorGate) RollbackPolicyVersion(collection string, version uint64) (PolicyView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validConfig(g.cfg) {
		g.reject()
		return PolicyView{}, ErrConfig
	}
	c, exists := g.collections[collection]
	if !exists {
		g.reject()
		return PolicyView{}, ErrUnknownCollection
	}
	target, retained := c.history[version]
	if !retained {
		g.reject()
		return PolicyView{}, ErrUnknownVersion
	}
	if version == c.active.version {
		g.reject()
		return PolicyView{}, ErrSameVersion
	}
	if version > c.active.version {
		g.reject()
		return PolicyView{}, ErrVersionOrder
	}
	if !target.quota {
		g.reactivateQuota(target)
	}
	for index := len(c.order) - 1; index >= 0 && c.order[index] > target.version; index-- {
		retired := c.history[c.order[index]]
		if retired.quota {
			g.retireQuota(retired)
		}
	}
	c.active = target
	c.version = target.version
	c.revision++
	g.compileCollectionPathsLocked(c)
	g.generation++
	view := g.policyViewLocked(c)
	g.statsMu.Lock()
	g.stats.Rollbacks++
	g.lastRollback = view
	g.statsMu.Unlock()
	g.refreshStatsLocked()
	return view, nil
}

// Policy reports one collection's active policy.
func (g *QueryOperatorGate) Policy(collection string) (PolicyView, bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	c, exists := g.collections[collection]
	if !exists {
		return PolicyView{}, false
	}
	return g.policyViewLocked(c), true
}

// Policies lists the declared collections in ascending identifier order.
func (g *QueryOperatorGate) Policies() []string {
	g.mu.RLock()
	names := make([]string, 0, len(g.collections))
	for name := range g.collections {
		names = append(names, name)
	}
	g.mu.RUnlock()
	sort.Strings(names)
	return names
}

// PolicyVersion reports the active policy version of one collection.
func (g *QueryOperatorGate) PolicyVersion(collection string) uint64 {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if c, exists := g.collections[collection]; exists {
		return c.active.version
	}
	return 0
}

// Operators lists the operators of one collection's active policy in ascending
// order.
func (g *QueryOperatorGate) Operators(collection string) []string {
	g.mu.RLock()
	defer g.mu.RUnlock()
	c, exists := g.collections[collection]
	if !exists {
		return nil
	}
	return append([]string(nil), c.active.allowed...)
}

// PolicyHistory lists the retained policy versions of one collection in
// ascending order.
func (g *QueryOperatorGate) PolicyHistory(collection string) []uint64 {
	g.mu.RLock()
	defer g.mu.RUnlock()
	c, exists := g.collections[collection]
	if !exists {
		return nil
	}
	return append([]uint64(nil), c.order...)
}

// OperatorAllowed reports whether the active policy of one collection allows
// one operator.
func (g *QueryOperatorGate) OperatorAllowed(collection, operator string) bool {
	g.mu.RLock()
	defer g.mu.RUnlock()
	c, exists := g.collections[collection]
	if !exists {
		return false
	}
	return operatorInPolicy(c.active, operator)
}

// ValidateQuery judges one query. Every condition is checked against the
// active policy: the operator must be allowed, the field path must not be
// deeper than the policy allows and the projection must stay inside the
// policy's projection. A rejected query returns a decision with Allowed false
// and the offending operator or field.
func (g *QueryOperatorGate) ValidateQuery(collection string, query QuerySpec) (Decision, error) {
	g.mu.RLock()
	if !validConfig(g.cfg) {
		g.mu.RUnlock()
		g.reject()
		return Decision{}, ErrConfig
	}
	c, exists := g.collections[collection]
	if !exists {
		g.mu.RUnlock()
		g.reject()
		return Decision{}, ErrUnknownCollection
	}
	if len(query.Conditions) == 0 {
		g.mu.RUnlock()
		g.reject()
		return Decision{}, ErrArgument
	}
	if len(query.Conditions) > g.cfg.MaxConditions {
		g.mu.RUnlock()
		g.reject()
		return Decision{}, ErrConditionLimit
	}
	if len(query.Projection) > g.cfg.MaxProjection {
		g.mu.RUnlock()
		g.reject()
		return Decision{}, ErrProjectionLimit
	}
	active := c.active
	revision := c.revision
	version := active.version
	g.mu.RUnlock()

	projectionSeen := make(map[string]struct{}, len(query.Projection))
	for _, field := range query.Projection {
		if _, ok := pathDepth(field); !ok {
			g.reject()
			return Decision{}, ErrArgument
		}
		if _, duplicate := projectionSeen[field]; duplicate {
			g.reject()
			return Decision{}, ErrArgument
		}
		projectionSeen[field] = struct{}{}
	}
	for _, condition := range query.Conditions {
		if condition.Field == "" || condition.Operator == "" {
			g.reject()
			return Decision{}, ErrArgument
		}
		if _, ok := pathDepth(condition.Field); !ok {
			g.reject()
			return Decision{}, ErrArgument
		}
	}

	decision := Decision{
		Collection: collection,
		Version:    version,
		Allowed:    true,
		Projected:  len(query.Projection),
		Scanned:    len(query.Conditions) + len(query.Projection),
		Revision:   revision,
	}
	for _, condition := range query.Conditions {
		if !operatorInPolicy(active, condition.Operator) {
			decision.Allowed = false
			decision.Operator = condition.Operator
			decision.Field = condition.Field
			g.recordDecision(decision)
			return decision, nil
		}
		depth, _ := pathDepth(condition.Field)
		if depth > active.depth {
			decision.Allowed = false
			decision.Field = condition.Field
			decision.Depth = depth
			g.recordDecision(decision)
			return decision, nil
		}
	}
	for _, field := range query.Projection {
		if !projectionInPolicy(active, field) {
			decision.Allowed = false
			decision.Field = field
			g.recordDecision(decision)
			return decision, nil
		}
	}
	g.recordDecision(decision)
	return decision, nil
}

// CheckPath judges one field path against the active policy's depth bound.
func (g *QueryOperatorGate) CheckPath(collection, path string) (PathView, error) {
	depth, valid := pathDepth(path)
	g.mu.RLock()
	if !validConfig(g.cfg) {
		g.mu.RUnlock()
		g.reject()
		return PathView{}, ErrConfig
	}
	c, exists := g.collections[collection]
	if !exists {
		g.mu.RUnlock()
		g.reject()
		return PathView{}, ErrUnknownCollection
	}
	if !valid {
		g.mu.RUnlock()
		g.reject()
		return PathView{}, ErrArgument
	}
	limit := c.active.depth
	revision := c.revision
	g.mu.RUnlock()
	return PathView{
		Collection: collection,
		Path:       path,
		Depth:      depth,
		Allowed:    depth <= limit,
		Revision:   revision,
	}, nil
}

// CheckProjection judges one projection against the active policy's projection
// list.
func (g *QueryOperatorGate) CheckProjection(collection string, fields []string) (ProjectionView, error) {
	g.mu.RLock()
	if !validConfig(g.cfg) {
		g.mu.RUnlock()
		g.reject()
		return ProjectionView{}, ErrConfig
	}
	c, exists := g.collections[collection]
	if !exists {
		g.mu.RUnlock()
		g.reject()
		return ProjectionView{}, ErrUnknownCollection
	}
	if len(fields) > g.cfg.MaxProjection {
		g.mu.RUnlock()
		g.reject()
		return ProjectionView{}, ErrProjectionLimit
	}
	active := c.active
	revision := c.revision
	g.mu.RUnlock()

	seen := make(map[string]struct{}, len(fields))
	for _, field := range fields {
		if _, ok := pathDepth(field); !ok {
			g.reject()
			return ProjectionView{}, ErrArgument
		}
		if _, duplicate := seen[field]; duplicate {
			g.reject()
			return ProjectionView{}, ErrArgument
		}
		seen[field] = struct{}{}
	}
	view := ProjectionView{
		Collection: collection,
		Fields:     len(fields),
		Allowed:    true,
		Revision:   revision,
	}
	for _, field := range fields {
		if !projectionInPolicy(active, field) {
			view.Allowed = false
			break
		}
	}
	return view, nil
}

// PathCount reports how many compiled path entries the gate holds.
func (g *QueryOperatorGate) PathCount() int {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return len(g.pathEntries)
}

// OperatorCount reports how many distinct operator descriptors the retained
// policy versions hold.
func (g *QueryOperatorGate) OperatorCount() int {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return len(g.operators)
}

// MemoryUsed reports how many policy descriptors the retained versions hold.
func (g *QueryOperatorGate) MemoryUsed() int {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.memory
}

// Sweep compacts the compiled path index. The pass inspects at most the
// configured scan bound of the oldest path entries and drops the ones beyond
// the newest scan bound. A dropped path entry only costs a recompile: the depth
// bound of the active policy still governs every query, so the sweep must never
// let a deeper path through.
func (g *QueryOperatorGate) Sweep() (SweepReport, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validConfig(g.cfg) {
		g.reject()
		return SweepReport{}, ErrConfig
	}
	total := len(g.pathEntries)
	scanned := total
	if scanned > g.cfg.MaxScan {
		scanned = g.cfg.MaxScan
	}
	keep := scanned
	drop := total - keep
	if drop > 0 {
		retainedHead := g.pathTail
		for index := 1; index < keep; index++ {
			retainedHead = retainedHead.prev
		}
		droppedTail := retainedHead.prev
		retainedHead.prev = nil
		if droppedTail != nil {
			droppedTail.next = nil
		}
		g.pathHead = retainedHead
		retained := make(map[string]*pathNode, keep)
		for node := retainedHead; node != nil; node = node.next {
			retained[node.key] = node
		}
		g.pathEntries = retained
	}
	g.generation++
	report := SweepReport{
		Swept:     drop,
		Remaining: len(g.pathEntries),
		Scanned:   scanned,
		Revision:  g.generation,
	}
	g.statsMu.Lock()
	g.stats.Sweeps++
	g.stats.Scanned += scanned
	g.lastSweep = report
	g.statsMu.Unlock()
	g.refreshStatsLocked()
	return report, nil
}

// Snapshot exports the gate as opaque bytes.
func (g *QueryOperatorGate) Snapshot() ([]byte, error) {
	g.mu.RLock()
	payload := snapshotPayload{
		Config:     g.cfg,
		Generation: g.generation,
	}
	names := make([]string, 0, len(g.collections))
	for name := range g.collections {
		names = append(names, name)
	}
	sort.Strings(names)
	payload.Collections = make([]snapshotCollection, 0, len(names))
	for _, name := range names {
		c := g.collections[name]
		out := snapshotCollection{
			Name:          c.name,
			ActiveVersion: c.active.version,
			Revision:      c.revision,
			Policies:      make([]snapshotPolicy, 0, len(c.order)),
			PathKeys:      append([]string(nil), c.pathKeys...),
		}
		for _, version := range c.order {
			row := c.history[version]
			out.Policies = append(out.Policies, snapshotPolicy{
				Version:    row.version,
				Allowed:    append([]string(nil), row.allowed...),
				Depth:      row.depth,
				Projection: append([]string(nil), row.projection...),
				Quota:      row.quota,
			})
		}
		payload.Collections = append(payload.Collections, out)
	}
	payload.Paths = make([]snapshotPath, 0, len(g.pathEntries))
	for node := g.pathHead; node != nil; node = node.next {
		payload.Paths = append(payload.Paths, snapshotPath{Key: node.key, Depth: node.depth})
	}
	g.statsMu.Lock()
	payload.Stats = g.stats
	payload.LastDecision = g.lastDecision
	payload.LastRollback = g.lastRollback
	payload.LastSweep = g.lastSweep
	g.statsMu.Unlock()
	g.mu.RUnlock()

	var body bytes.Buffer
	if err := gob.NewEncoder(&body).Encode(&payload); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(body.Bytes())
	out := make([]byte, 0, len(snapshotMagic)+body.Len()+len(sum))
	out = append(out, snapshotMagic...)
	out = append(out, body.Bytes()...)
	out = append(out, sum[:]...)
	return out, nil
}

// Restore replaces the whole gate with one exported earlier. Bounds,
// collections, retained policy versions, the active versions, the operator set
// and the compiled path index are restored together. The operator set of every
// collection must be the one referenced by that collection's active version,
// not by its newest retained version. A payload produced by this gate is
// accepted even when it holds more collections or operators than the current
// bounds allow. A malformed payload is rejected atomically.
func (g *QueryOperatorGate) Restore(data []byte) error {
	payload, err := decodeSnapshot(data)
	if err != nil {
		g.reject()
		return ErrSnapshot
	}
	candidate, err := buildRestoredGate(payload)
	if err != nil {
		g.reject()
		return ErrSnapshot
	}
	g.mu.Lock()
	g.cfg = candidate.cfg
	g.generation = candidate.generation
	g.collections = candidate.collections
	g.operators = candidate.operators
	g.exemptOps = candidate.exemptOps
	g.quotaCount = candidate.quotaCount
	g.policyCount = candidate.policyCount
	g.memory = candidate.memory
	g.pathHead = candidate.pathHead
	g.pathTail = candidate.pathTail
	g.pathEntries = candidate.pathEntries
	g.statsMu.Lock()
	g.stats = candidate.stats
	g.lastDecision = candidate.lastDecision
	g.lastRollback = candidate.lastRollback
	g.lastSweep = candidate.lastSweep
	g.statsMu.Unlock()
	g.mu.Unlock()
	return nil
}

// Validate checks the internal consistency of the gate.
func (g *QueryOperatorGate) Validate() error {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.validateLocked()
}

// Summary reports the shape of the gate.
func (g *QueryOperatorGate) Summary() Summary {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return Summary{
		Collections: len(g.collections),
		Policies:    g.policyCount,
		Operators:   len(g.operators),
		Paths:       len(g.pathEntries),
		Memory:      g.memory,
		Revision:    g.generation,
	}
}

// Stats reports the counters of the gate.
func (g *QueryOperatorGate) Stats() Stats {
	g.mu.RLock()
	g.statsMu.Lock()
	stats := g.stats
	g.statsMu.Unlock()
	g.mu.RUnlock()
	return stats
}

// LastDecision reports the most recent query judgement.
func (g *QueryOperatorGate) LastDecision() Decision {
	g.statsMu.Lock()
	defer g.statsMu.Unlock()
	return g.lastDecision
}

// LastRollback reports the most recent accepted rollback.
func (g *QueryOperatorGate) LastRollback() PolicyView {
	g.statsMu.Lock()
	defer g.statsMu.Unlock()
	return g.lastRollback
}

// LastSweep reports the most recent accepted sweep.
func (g *QueryOperatorGate) LastSweep() SweepReport {
	g.statsMu.Lock()
	defer g.statsMu.Unlock()
	return g.lastSweep
}

func validConfig(cfg Config) bool {
	return cfg.MaxCollections > 0 &&
		cfg.MaxOperators > 0 &&
		cfg.MaxHistory > 0 &&
		cfg.MaxDepth > 0 &&
		cfg.MaxProjection > 0 &&
		cfg.MaxConditions > 0 &&
		cfg.MaxPaths > 0 &&
		cfg.MaxScan > 0
}

func (g *QueryOperatorGate) reject() {
	g.statsMu.Lock()
	g.stats.Rejected++
	g.statsMu.Unlock()
}

func (g *QueryOperatorGate) refreshStatsLocked() {
	g.statsMu.Lock()
	g.stats.Collections = len(g.collections)
	g.stats.Operators = len(g.operators)
	g.stats.Paths = len(g.pathEntries)
	g.stats.Memory = g.memory
	g.stats.Revision = g.generation
	g.statsMu.Unlock()
}

func (g *QueryOperatorGate) recordDecision(decision Decision) {
	g.statsMu.Lock()
	g.stats.Validations++
	if decision.Allowed {
		g.stats.Allowed++
	} else {
		g.stats.Denied++
	}
	g.stats.Scanned += decision.Scanned
	g.lastDecision = decision
	g.statsMu.Unlock()
}

func (g *QueryOperatorGate) policyViewLocked(c *collectionRow) PolicyView {
	return PolicyView{
		Collection: c.name,
		Version:    c.active.version,
		Operators:  len(c.active.allowed),
		Depth:      c.active.depth,
		Projection: len(c.active.projection),
		History:    len(c.order),
		Memory:     c.active.memory,
		Revision:   c.revision,
	}
}

func makePolicyRow(spec PolicySpec, cfg Config, enforceConfig bool) (*policyRow, error) {
	if spec.Version == 0 {
		return nil, ErrArgument
	}
	if len(spec.Allowed) == 0 {
		return nil, ErrArgument
	}
	if enforceConfig {
		if spec.MaxDepth <= 0 || spec.MaxDepth > cfg.MaxDepth {
			return nil, ErrPolicyDepth
		}
		if len(spec.Projection) > cfg.MaxProjection {
			return nil, ErrProjectionLimit
		}
	} else if spec.MaxDepth <= 0 {
		return nil, ErrPolicyDepth
	}

	allowed := append([]string(nil), spec.Allowed...)
	for _, operator := range allowed {
		if operator == "" {
			return nil, ErrArgument
		}
	}
	sort.Strings(allowed)
	for index := 1; index < len(allowed); index++ {
		if allowed[index] == allowed[index-1] {
			return nil, ErrDuplicateOperator
		}
	}

	projection := make([]string, 0, len(spec.Projection))
	seenProjection := make(map[string]struct{}, len(spec.Projection))
	for _, field := range spec.Projection {
		if _, ok := pathDepth(field); !ok {
			return nil, ErrArgument
		}
		if _, duplicate := seenProjection[field]; duplicate {
			return nil, ErrDuplicateField
		}
		seenProjection[field] = struct{}{}
		projection = append(projection, field)
	}
	return &policyRow{
		version:    spec.Version,
		allowed:    allowed,
		depth:      spec.MaxDepth,
		projection: projection,
		memory:     len(allowed) + len(projection) + 1,
		quota:      true,
	}, nil
}

func (g *QueryOperatorGate) addOperatorRefs(row *policyRow) {
	for _, operator := range row.allowed {
		oldCount := g.operators[operator]
		oldExempt := g.exemptOps[operator]
		g.operators[operator] = oldCount + 1
		if !row.quota {
			g.exemptOps[operator] = oldExempt + 1
		} else if oldCount == oldExempt {
			g.quotaCount++
		}
	}
}

func (g *QueryOperatorGate) releaseOperatorRefs(row *policyRow) {
	for _, operator := range row.allowed {
		oldCount := g.operators[operator]
		oldExempt := g.exemptOps[operator]
		count := oldCount - 1
		if count <= 0 {
			delete(g.operators, operator)
		} else {
			g.operators[operator] = count
		}
		if row.quota {
			if oldCount-1 == oldExempt {
				g.quotaCount--
			}
			continue
		}
		exempt := oldExempt - 1
		if exempt <= 0 {
			delete(g.exemptOps, operator)
		} else {
			g.exemptOps[operator] = exempt
		}
	}
}

func (g *QueryOperatorGate) retireQuota(row *policyRow) {
	for _, operator := range row.allowed {
		count := g.operators[operator]
		exempt := g.exemptOps[operator]
		if count == exempt+1 {
			g.quotaCount--
		}
		g.exemptOps[operator] = exempt + 1
	}
	row.quota = false
}

func (g *QueryOperatorGate) reactivateQuota(row *policyRow) {
	for _, operator := range row.allowed {
		count := g.operators[operator]
		exempt := g.exemptOps[operator]
		if count == exempt {
			g.quotaCount++
		}
		exempt--
		if exempt <= 0 {
			delete(g.exemptOps, operator)
		} else {
			g.exemptOps[operator] = exempt
		}
	}
	row.quota = true
}

func operatorInPolicy(row *policyRow, operator string) bool {
	index := sort.SearchStrings(row.allowed, operator)
	return index < len(row.allowed) && row.allowed[index] == operator
}

func projectionInPolicy(row *policyRow, field string) bool {
	for _, projected := range row.projection {
		if projected == field {
			return true
		}
	}
	return false
}

func pathDepth(path string) (int, bool) {
	if path == "" {
		return 0, false
	}
	parts := strings.Split(path, ".")
	for _, part := range parts {
		if part == "" {
			return 0, false
		}
	}
	return len(parts), true
}

func rootPathKey(collection string) string {
	return collection + "\x00"
}

func fieldPathKey(collection, field string) string {
	return collection + "\x00" + field
}

func (g *QueryOperatorGate) addPathLocked(key string, depth int, respectCap bool) bool {
	if _, exists := g.pathEntries[key]; exists {
		return true
	}
	if respectCap && len(g.pathEntries) >= g.cfg.MaxPaths {
		return false
	}
	node := &pathNode{key: key, depth: depth, prev: g.pathTail}
	if g.pathTail == nil {
		g.pathHead = node
	} else {
		g.pathTail.next = node
	}
	g.pathTail = node
	g.pathEntries[key] = node
	return true
}

func (g *QueryOperatorGate) removePathLocked(key string) {
	node, exists := g.pathEntries[key]
	if !exists {
		return
	}
	if node.prev == nil {
		g.pathHead = node.next
	} else {
		node.prev.next = node.next
	}
	if node.next == nil {
		g.pathTail = node.prev
	} else {
		node.next.prev = node.prev
	}
	node.prev = nil
	node.next = nil
	delete(g.pathEntries, key)
}

func (g *QueryOperatorGate) compileCollectionPathsLocked(c *collectionRow) {
	for _, key := range c.pathKeys {
		g.removePathLocked(key)
	}
	c.pathKeys = c.pathKeys[:0]
	root := rootPathKey(c.name)
	if g.addPathLocked(root, 1, true) {
		c.pathKeys = append(c.pathKeys, root)
	}
	for _, field := range c.active.projection {
		depth, _ := pathDepth(field)
		key := fieldPathKey(c.name, field)
		if g.addPathLocked(key, depth, true) {
			c.pathKeys = append(c.pathKeys, key)
		}
	}
}

func decodeSnapshot(data []byte) (*snapshotPayload, error) {
	if len(data) < len(snapshotMagic)+sha256.Size {
		return nil, ErrSnapshot
	}
	if subtle.ConstantTimeCompare(data[:len(snapshotMagic)], snapshotMagic) != 1 {
		return nil, ErrSnapshot
	}
	bodyEnd := len(data) - sha256.Size
	body := data[len(snapshotMagic):bodyEnd]
	want := data[bodyEnd:]
	got := sha256.Sum256(body)
	if subtle.ConstantTimeCompare(got[:], want) != 1 {
		return nil, ErrSnapshot
	}
	decoder := gob.NewDecoder(bytes.NewReader(body))
	var payload snapshotPayload
	if err := decoder.Decode(&payload); err != nil {
		return nil, ErrSnapshot
	}
	var extra struct{}
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, ErrSnapshot
	}
	return &payload, nil
}

func buildRestoredGate(payload *snapshotPayload) (*QueryOperatorGate, error) {
	if payload == nil || !validConfig(payload.Config) {
		return nil, ErrSnapshot
	}
	if payload.Generation == ^uint64(0) {
		return nil, ErrSnapshot
	}
	if payload.Stats.Declared < 0 || payload.Stats.Updated < 0 || payload.Stats.Rollbacks < 0 ||
		payload.Stats.Validations < 0 || payload.Stats.Allowed < 0 || payload.Stats.Denied < 0 ||
		payload.Stats.Sweeps < 0 || payload.Stats.Rejected < 0 || payload.Stats.Restores < 0 ||
		payload.Stats.Scanned < 0 {
		return nil, ErrSnapshot
	}
	candidate := &QueryOperatorGate{
		cfg:          payload.Config,
		generation:   payload.Generation + 1,
		collections:  make(map[string]*collectionRow, len(payload.Collections)),
		operators:    make(map[string]int),
		exemptOps:    make(map[string]int),
		pathEntries:  make(map[string]*pathNode, len(payload.Paths)),
		stats:        payload.Stats,
		lastDecision: payload.LastDecision,
		lastRollback: payload.LastRollback,
		lastSweep:    payload.LastSweep,
	}
	candidate.stats.Restores++

	for _, snapCollection := range payload.Collections {
		if snapCollection.Name == "" || snapCollection.Revision == 0 || snapCollection.ActiveVersion == 0 {
			return nil, ErrSnapshot
		}
		if _, duplicate := candidate.collections[snapCollection.Name]; duplicate {
			return nil, ErrSnapshot
		}
		c := &collectionRow{
			name:     snapCollection.Name,
			history:  make(map[uint64]*policyRow, len(snapCollection.Policies)),
			order:    make([]uint64, 0, len(snapCollection.Policies)),
			revision: snapCollection.Revision,
		}
		for _, snapPolicy := range snapCollection.Policies {
			if len(c.order) > 0 && snapPolicy.Version <= c.order[len(c.order)-1] {
				return nil, ErrSnapshot
			}
			row, err := makePolicyRow(PolicySpec{
				Version:    snapPolicy.Version,
				Allowed:    snapPolicy.Allowed,
				MaxDepth:   snapPolicy.Depth,
				Projection: snapPolicy.Projection,
			}, payload.Config, false)
			if err != nil {
				return nil, ErrSnapshot
			}
			row.quota = snapPolicy.Quota
			if _, duplicate := c.history[row.version]; duplicate {
				return nil, ErrSnapshot
			}
			c.history[row.version] = row
			c.order = append(c.order, row.version)
			candidate.addOperatorRefs(row)
			candidate.policyCount++
			candidate.memory += row.memory
		}
		if len(c.order) == 0 {
			return nil, ErrSnapshot
		}
		c.active = c.history[snapCollection.ActiveVersion]
		if c.active == nil {
			return nil, ErrSnapshot
		}
		c.version = c.active.version
		seenPaths := make(map[string]struct{}, len(snapCollection.PathKeys))
		for _, key := range snapCollection.PathKeys {
			if key == "" {
				return nil, ErrSnapshot
			}
			if _, duplicate := seenPaths[key]; duplicate {
				return nil, ErrSnapshot
			}
			seenPaths[key] = struct{}{}
			c.pathKeys = append(c.pathKeys, key)
		}
		candidate.collections[c.name] = c
	}

	for _, snapPath := range payload.Paths {
		if snapPath.Key == "" || snapPath.Depth <= 0 {
			return nil, ErrSnapshot
		}
		if !candidate.addPathLocked(snapPath.Key, snapPath.Depth, false) {
			return nil, ErrSnapshot
		}
	}
	candidate.refreshStatsLocked()
	if err := candidate.validateLocked(); err != nil {
		return nil, ErrSnapshot
	}
	return candidate, nil
}

func (g *QueryOperatorGate) validateLocked() error {
	if !validConfig(g.cfg) {
		return ErrInvariant
	}
	refs := make(map[string]int)
	exemptRefs := make(map[string]int)
	policies := 0
	memory := 0
	for name, c := range g.collections {
		if name == "" || c == nil || c.name != name || c.active == nil || c.revision == 0 {
			return ErrInvariant
		}
		if c.version != c.active.version || len(c.order) == 0 || len(c.order) != len(c.history) {
			return ErrInvariant
		}
		var previous uint64
		for index, version := range c.order {
			if index > 0 && version <= previous {
				return ErrInvariant
			}
			previous = version
			if c.history[version] == nil {
				return ErrInvariant
			}
		}
		if c.history[c.active.version] != c.active {
			return ErrInvariant
		}
		for _, row := range c.history {
			if row == nil || row.version == 0 || row.depth <= 0 || len(row.allowed) == 0 {
				return ErrInvariant
			}
			if row.memory != len(row.allowed)+len(row.projection)+1 {
				return ErrInvariant
			}
			for index, operator := range row.allowed {
				if operator == "" {
					return ErrInvariant
				}
				if index > 0 && operator <= row.allowed[index-1] {
					return ErrInvariant
				}
				refs[operator]++
				if !row.quota {
					exemptRefs[operator]++
				}
			}
			seenProjection := make(map[string]struct{}, len(row.projection))
			for _, field := range row.projection {
				if _, ok := pathDepth(field); !ok {
					return ErrInvariant
				}
				if _, duplicate := seenProjection[field]; duplicate {
					return ErrInvariant
				}
				seenProjection[field] = struct{}{}
			}
			policies++
			memory += row.memory
		}
		seenPaths := make(map[string]struct{}, len(c.pathKeys))
		for _, key := range c.pathKeys {
			if key == "" {
				return ErrInvariant
			}
			if _, duplicate := seenPaths[key]; duplicate {
				return ErrInvariant
			}
			seenPaths[key] = struct{}{}
		}
	}
	if policies != g.policyCount || memory != g.memory || len(refs) != len(g.operators) {
		return ErrInvariant
	}
	for operator, count := range g.operators {
		if count <= 0 || refs[operator] != count {
			return ErrInvariant
		}
	}
	if len(exemptRefs) != len(g.exemptOps) {
		return ErrInvariant
	}
	for operator, count := range g.exemptOps {
		if count <= 0 || exemptRefs[operator] != count || count > refs[operator] {
			return ErrInvariant
		}
	}
	quotaCount := 0
	for operator, count := range refs {
		if count > exemptRefs[operator] {
			quotaCount++
		}
	}
	if quotaCount != g.quotaCount {
		return ErrInvariant
	}

	count := 0
	var previous *pathNode
	seen := make(map[string]struct{}, len(g.pathEntries))
	for node := g.pathHead; node != nil; node = node.next {
		if node.key == "" || node.depth <= 0 || node.prev != previous {
			return ErrInvariant
		}
		if _, duplicate := seen[node.key]; duplicate {
			return ErrInvariant
		}
		if g.pathEntries[node.key] != node {
			return ErrInvariant
		}
		seen[node.key] = struct{}{}
		previous = node
		count++
	}
	if previous != g.pathTail || count != len(g.pathEntries) {
		return ErrInvariant
	}

	g.statsMu.Lock()
	stats := g.stats
	g.statsMu.Unlock()
	if stats.Collections != len(g.collections) || stats.Operators != len(g.operators) ||
		stats.Paths != len(g.pathEntries) || stats.Memory != g.memory || stats.Revision != g.generation {
		return ErrInvariant
	}
	if stats.Declared < 0 || stats.Updated < 0 || stats.Rollbacks < 0 || stats.Validations < 0 ||
		stats.Allowed < 0 || stats.Denied < 0 || stats.Sweeps < 0 || stats.Rejected < 0 ||
		stats.Restores < 0 || stats.Scanned < 0 {
		return ErrInvariant
	}
	return nil
}
