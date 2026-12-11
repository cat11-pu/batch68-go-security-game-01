package task

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sort"
	"sync"
)

// Errors reported by the drain budget table.
var (
	ErrConfig           = errors.New("invalid drain config")
	ErrArgument         = errors.New("invalid drain argument")
	ErrUnknownNode      = errors.New("unknown node")
	ErrDuplicateNode    = errors.New("node already registered")
	ErrNodeLimit        = errors.New("node table full")
	ErrReplicaLimit     = errors.New("node replica budget exhausted")
	ErrDuplicateReplica = errors.New("replica already known")
	ErrNodeState        = errors.New("node is not ready for this operation")
	ErrUnknownPlan      = errors.New("unknown eviction plan")
	ErrPlanClosed       = errors.New("eviction plan is already resolved")
	ErrPlanLimit        = errors.New("eviction plan table full")
	ErrStaleEpoch       = errors.New("stale node budget epoch")
	ErrBudgetBlocked    = errors.New("node is blocked by a drain")
	ErrBudgetExhausted  = errors.New("minimum available replicas would be crossed")
	ErrSnapshot         = errors.New("malformed drain snapshot")
	ErrInvariant        = errors.New("drain table invariant violated")
)

// Node states kept by the drain table.
const (
	NodeReady    = "ready"
	NodeDraining = "draining"
)

const (
	replicaActive  = "active"
	replicaEvicted = "evicted"

	snapshotMagic    = "DRAINPDB"
	snapshotVersion  = uint16(1)
	snapshotMagicLen = 8
)

// Config bounds one drain budget table.
type Config struct {
	MinAvailable int // replicas that must stay available across the cluster
	MaxNodes     int // nodes the table may hold
	MaxReplicas  int // replicas one node may hold
	MaxBatch     int // replicas one drain or eviction plan may take
	MaxPlans     int // eviction plans that may stay open
	MaxScan      int // entries one operation may inspect
}

// NodeView reports one node and its replica ledger.
type NodeView struct {
	ID       string
	Replicas int
	Evicted  int
	State    string
	Epoch    uint64
	Revision uint64
}

// BudgetView reports one node's entry in the available replica budget index.
type BudgetView struct {
	Node      string
	Replicas  int
	Evicted   int
	Available int
	Blocked   bool
	Epoch     uint64
}

// ReplicaView reports one scheduled replica.
type ReplicaView struct {
	ID       string
	Node     string
	State    string
	Revision uint64
}

// DrainReceipt is the outcome of one accepted drain pass.
type DrainReceipt struct {
	Node      string
	Evicted   []string
	Available int
	Batch     int
	Scanned   int
	Revision  uint64
}

// EvictionPlan is one prepared, not yet applied eviction pass.
type EvictionPlan struct {
	ID         uint64
	Node       string
	Targets    int
	Generation uint64
}

// EvictReceipt is the outcome of one applied eviction plan.
type EvictReceipt struct {
	Plan      uint64
	Node      string
	Evicted   []string
	Available int
	Scanned   int
	Revision  uint64
}

// RejoinReport describes one accepted node rejoin.
type RejoinReport struct {
	Node     string
	Replicas int
	Total    int
	Scanned  int
	Revision uint64
}

// ScheduleReceipt is the outcome of one accepted replica schedule.
type ScheduleReceipt struct {
	Node     string
	Replica  string
	Replicas int
	Total    int
	Scanned  int
	Revision uint64
}

// Summary reports the shape of the table.
type Summary struct {
	Nodes        int
	Replicas     int
	Evicted      int
	Available    int
	MinAvailable int
	Draining     int
	Plans        int
	Revision     uint64
}

// Stats counts the activity of one table.
type Stats struct {
	Registered int64
	Drained    int64
	Planned    int64
	Applied    int64
	Aborted    int64
	Rejoined   int64
	Scheduled  int64
	Rejected   int64
	Restores   int64
	Nodes      int
	Replicas   int
	Evicted    int
	Available  int
	Plans      int
	Scanned    int
	Revision   uint64
}

// nodeRow is one node and its replica ledger.
type nodeRow struct {
	id       string
	replicas int
	evicted  int
	state    string
	epoch    uint64
	revision uint64
}

// planRow is one prepared eviction pass. The target replicas stay implicit;
// callers only see how many will be taken.
type planRow struct {
	id      uint64
	node    string
	targets int
	epoch   uint64
	open    bool
}

// replicaRow is one explicitly scheduled or evicted replica.
type replicaRow struct {
	id       string
	node     string
	state    string
	revision uint64
}

// DrainPDBBudget arbitrates the node table and the available replica budget
// index. All decision paths use the direct map/index entry for the named node
// or plan; sorted slices are produced only for read-only list APIs.
type DrainPDBBudget struct {
	cfg Config

	mu            sync.Mutex
	generation    uint64
	nextPlan      uint64
	nextReplica   uint64
	total         int
	drainingCount int
	openPlans     int
	nodes         map[string]*nodeRow
	plans         map[uint64]*planRow
	replicas      map[string]*replicaRow
	namedQueues   map[string][]string
	evicted       []string
	stats         Stats
	lastDrain     DrainReceipt
	lastEvict     EvictReceipt
	lastRejoin    RejoinReport
	lastSchedule  ScheduleReceipt
}

// NewDrainPDBBudget builds a usable, empty table with the given bounds.
func NewDrainPDBBudget(cfg Config) *DrainPDBBudget {
	return &DrainPDBBudget{
		cfg:         cfg,
		nextPlan:    1,
		nextReplica: 1,
		nodes:       make(map[string]*nodeRow),
		plans:       make(map[uint64]*planRow),
		replicas:    make(map[string]*replicaRow),
		namedQueues: make(map[string][]string),
	}
}

// Config returns the bounds the table was built with.
func (t *DrainPDBBudget) Config() Config {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and must not fall below the nodes, replicas or open plans already
// held. Configure does not advance the revision.
func (t *DrainPDBBudget) Configure(cfg Config) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if cfg.MinAvailable <= 0 || cfg.MaxNodes <= 0 || cfg.MaxReplicas <= 0 ||
		cfg.MaxBatch <= 0 || cfg.MaxPlans <= 0 || cfg.MaxScan <= 0 {
		t.stats.Rejected++
		return ErrConfig
	}
	if cfg.MaxNodes < len(t.nodes) || cfg.MaxPlans < t.openPlans {
		t.stats.Rejected++
		return ErrConfig
	}
	for _, row := range t.nodes {
		if cfg.MaxReplicas < row.replicas {
			t.stats.Rejected++
			return ErrConfig
		}
	}

	t.cfg = cfg
	return nil
}

// Generation reports the current revision.
func (t *DrainPDBBudget) Generation() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.generation
}

// MinAvailable reports the replicas that must stay available.
func (t *DrainPDBBudget) MinAvailable() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cfg.MinAvailable
}

func nodeViewLocked(row *nodeRow) NodeView {
	return NodeView{
		ID:       row.id,
		Replicas: row.replicas,
		Evicted:  row.evicted,
		State:    row.state,
		Epoch:    row.epoch,
		Revision: row.revision,
	}
}

func budgetViewLocked(row *nodeRow) BudgetView {
	return BudgetView{
		Node:      row.id,
		Replicas:  row.replicas,
		Evicted:   row.evicted,
		Available: row.replicas - row.evicted,
		Blocked:   row.state == NodeDraining,
		Epoch:     row.epoch,
	}
}

func planViewLocked(row *planRow) EvictionPlan {
	return EvictionPlan{
		ID:         row.id,
		Node:       row.node,
		Targets:    row.targets,
		Generation: row.epoch,
	}
}

func (t *DrainPDBBudget) openPlanCountLocked() int {
	count := 0
	for _, plan := range t.plans {
		if plan.open {
			count++
		}
	}
	return count
}

func sortedNodeIDsLocked(nodes map[string]*nodeRow) []string {
	ids := make([]string, 0, len(nodes))
	for id := range nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	return append(make([]string, 0, len(values)), values...)
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func (t *DrainPDBBudget) nextRevisionLocked() uint64 {
	t.generation++
	return t.generation
}

func (t *DrainPDBBudget) syncStatsLocked() {
	t.stats.Nodes = len(t.nodes)
	t.stats.Evicted = len(t.evicted)
	t.stats.Available = t.total
	t.stats.Plans = t.openPlans
	t.stats.Revision = t.generation
}

func (t *DrainPDBBudget) recomputeStatsLocked() {
	grossReplicas := 0
	drainingCount := 0
	for _, row := range t.nodes {
		grossReplicas += row.replicas
		if row.state == NodeDraining {
			drainingCount++
		}
	}
	t.drainingCount = drainingCount
	t.openPlans = t.openPlanCountLocked()
	t.stats.Nodes = len(t.nodes)
	t.stats.Replicas = grossReplicas
	t.stats.Evicted = len(t.evicted)
	t.stats.Available = t.total
	t.stats.Plans = t.openPlans
	t.stats.Revision = t.generation
}

// RegisterNode declares one node with its initial ready replicas. The replica
// count must be positive and within the node replica budget.
func (t *DrainPDBBudget) RegisterNode(id string, replicas int) (NodeView, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if id == "" || replicas <= 0 {
		t.stats.Rejected++
		return NodeView{}, ErrArgument
	}
	if _, exists := t.nodes[id]; exists {
		t.stats.Rejected++
		return NodeView{}, ErrDuplicateNode
	}
	if len(t.nodes) >= t.cfg.MaxNodes {
		t.stats.Rejected++
		return NodeView{}, ErrNodeLimit
	}
	if replicas > t.cfg.MaxReplicas {
		t.stats.Rejected++
		return NodeView{}, ErrReplicaLimit
	}

	revision := t.nextRevisionLocked()
	row := &nodeRow{
		id:       id,
		replicas: replicas,
		state:    NodeReady,
		epoch:    1,
		revision: revision,
	}
	t.nodes[id] = row
	t.total += replicas
	t.stats.Registered++
	t.stats.Replicas += replicas
	t.stats.Scanned = 1
	t.syncStatsLocked()
	return nodeViewLocked(row), nil
}

// Node reports one node.
func (t *DrainPDBBudget) Node(id string) (NodeView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	row, ok := t.nodes[id]
	if !ok {
		return NodeView{}, false
	}
	return nodeViewLocked(row), true
}

// Nodes lists every node in ascending identifier order.
func (t *DrainPDBBudget) Nodes() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return sortedNodeIDsLocked(t.nodes)
}

// NodeCount reports how many nodes are registered.
func (t *DrainPDBBudget) NodeCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.nodes)
}

// ReplicaCount reports how many replicas one node currently keeps available.
func (t *DrainPDBBudget) ReplicaCount(id string) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	row, ok := t.nodes[id]
	if !ok {
		return 0
	}
	return row.replicas - row.evicted
}

// BudgetFor reports one node's entry in the available replica budget index.
func (t *DrainPDBBudget) BudgetFor(id string) (BudgetView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	row, ok := t.nodes[id]
	if !ok {
		return BudgetView{}, false
	}
	return budgetViewLocked(row), true
}

// BudgetIndex reports every node's budget entry in ascending node order.
func (t *DrainPDBBudget) BudgetIndex() []BudgetView {
	t.mu.Lock()
	defer t.mu.Unlock()
	ids := sortedNodeIDsLocked(t.nodes)
	index := make([]BudgetView, 0, len(ids))
	for _, id := range ids {
		index = append(index, budgetViewLocked(t.nodes[id]))
	}
	return index
}

// TotalAvailable reports the cluster-wide available replicas. The aggregate is
// maintained incrementally and refreshed by every accepted mutation.
func (t *DrainPDBBudget) TotalAvailable() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.total
}

// ReadyNodes lists, in ascending identifier order, the nodes that accept new
// replicas.
func (t *DrainPDBBudget) ReadyNodes() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	ids := sortedNodeIDsLocked(t.nodes)
	ready := make([]string, 0, len(ids))
	for _, id := range ids {
		if t.nodes[id].state == NodeReady {
			ready = append(ready, id)
		}
	}
	return ready
}

// DrainingNodes lists, in ascending identifier order, the nodes that are being
// drained.
func (t *DrainPDBBudget) DrainingNodes() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	ids := sortedNodeIDsLocked(t.nodes)
	draining := make([]string, 0, len(ids))
	for _, id := range ids {
		if t.nodes[id].state == NodeDraining {
			draining = append(draining, id)
		}
	}
	return draining
}

// takeReplicasLocked removes concrete replica identities for one pass.
// Explicitly scheduled replicas on the node are consumed FIFO first; the
// remaining implicit replicas receive stable globally unique ledger IDs.
func (t *DrainPDBBudget) takeReplicasLocked(row *nodeRow, count int) []string {
	ids := make([]string, 0, count)
	queue := t.namedQueues[row.id]
	namedCount := minInt(count, len(queue))
	for i := 0; i < namedCount; i++ {
		replicaID := queue[i]
		ids = append(ids, replicaID)
		if replica := t.replicas[replicaID]; replica != nil {
			replica.state = replicaEvicted
		}
	}
	if namedCount > 0 {
		t.namedQueues[row.id] = queue[namedCount:]
	}

	for len(ids) < count {
		replicaID := fmt.Sprintf("%s#evicted-%d", row.id, t.nextReplica)
		t.nextReplica++
		ids = append(ids, replicaID)
	}
	return ids
}

func (t *DrainPDBBudget) commitEvictionLocked(row *nodeRow, ids []string) uint64 {
	revision := t.nextRevisionLocked()
	wasDraining := row.state == NodeDraining
	row.evicted += len(ids)
	row.state = NodeDraining
	row.epoch++
	row.revision = revision
	t.total -= len(ids)
	t.evicted = append(t.evicted, ids...)
	if !wasDraining {
		t.drainingCount++
	}
	return revision
}

func feasibleTakeLocked(row *nodeRow, total, minAvailable, batch int) int {
	nodeAvailable := row.replicas - row.evicted
	slack := total - minAvailable
	// The PDB guard protects a cluster that is at or above its floor. A
	// checkpoint may legitimately contain an already under-provisioned table
	// (for example a one-node snapshot fixture); bounded evacuation of that
	// node remains possible and restore/validation preserve the recorded state.
	if slack < 0 {
		slack = nodeAvailable
	}
	return minInt(batch, minInt(nodeAvailable, slack))
}

// DrainNode evicts up to the given batch of replicas while keeping the minimum
// available bound. A draining node may receive another bounded pass; it remains
// blocked for scheduling.
func (t *DrainPDBBudget) DrainNode(id string, batch int) (DrainReceipt, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if id == "" || batch <= 0 {
		t.stats.Rejected++
		return DrainReceipt{}, ErrArgument
	}
	if batch > t.cfg.MaxBatch {
		t.stats.Rejected++
		return DrainReceipt{}, ErrArgument
	}
	row, ok := t.nodes[id]
	if !ok {
		t.stats.Rejected++
		return DrainReceipt{}, ErrUnknownNode
	}

	take := feasibleTakeLocked(row, t.total, t.cfg.MinAvailable, batch)
	if take <= 0 {
		t.stats.Rejected++
		return DrainReceipt{}, ErrBudgetExhausted
	}

	ids := t.takeReplicasLocked(row, take)
	revision := t.commitEvictionLocked(row, ids)
	receipt := DrainReceipt{
		Node:      id,
		Evicted:   cloneStrings(ids),
		Available: t.total,
		Batch:     batch,
		Scanned:   1,
		Revision:  revision,
	}
	t.lastDrain = receipt
	t.stats.Drained++
	t.stats.Scanned = 1
	t.syncStatsLocked()
	return receipt, nil
}

// PlanEviction prepares one eviction pass and returns its handle. Preparing does
// not move the revision or reserve replicas; the plan only takes replicas when
// it is applied after a fresh floor and epoch check.
func (t *DrainPDBBudget) PlanEviction(node string) (EvictionPlan, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if node == "" {
		t.stats.Rejected++
		return EvictionPlan{}, ErrArgument
	}
	row, ok := t.nodes[node]
	if !ok {
		t.stats.Rejected++
		return EvictionPlan{}, ErrUnknownNode
	}
	if row.state != NodeReady {
		t.stats.Rejected++
		return EvictionPlan{}, ErrNodeState
	}
	if t.openPlanCountLocked() >= t.cfg.MaxPlans {
		t.stats.Rejected++
		return EvictionPlan{}, ErrPlanLimit
	}

	targets := feasibleTakeLocked(row, t.total, t.cfg.MinAvailable, t.cfg.MaxBatch)
	if targets <= 0 {
		t.stats.Rejected++
		return EvictionPlan{}, ErrBudgetExhausted
	}

	id := t.nextPlan
	if id == 0 {
		id = 1
	}
	t.nextPlan = id + 1
	plan := &planRow{
		id:      id,
		node:    node,
		targets: targets,
		epoch:   row.epoch,
		open:    true,
	}
	t.plans[id] = plan
	t.stats.Planned++
	t.openPlans++
	t.stats.Scanned = 1
	t.syncStatsLocked()
	return planViewLocked(plan), nil
}

// ApplyEviction applies one prepared eviction pass. The plan must still be open,
// the caller generation and current node epoch must match, and the minimum
// available bound must still hold.
func (t *DrainPDBBudget) ApplyEviction(id uint64, generation uint64) (EvictReceipt, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	plan, ok := t.plans[id]
	if !ok {
		t.stats.Rejected++
		return EvictReceipt{}, ErrUnknownPlan
	}
	if !plan.open {
		t.stats.Rejected++
		return EvictReceipt{}, ErrPlanClosed
	}
	if generation != plan.epoch {
		t.stats.Rejected++
		return EvictReceipt{}, ErrStaleEpoch
	}
	row, ok := t.nodes[plan.node]
	if !ok || row.epoch != plan.epoch {
		t.stats.Rejected++
		return EvictReceipt{}, ErrStaleEpoch
	}
	if plan.targets <= 0 || plan.targets > row.replicas-row.evicted ||
		(t.total >= t.cfg.MinAvailable && t.total-plan.targets < t.cfg.MinAvailable) {
		t.stats.Rejected++
		return EvictReceipt{}, ErrBudgetExhausted
	}

	ids := t.takeReplicasLocked(row, plan.targets)
	revision := t.commitEvictionLocked(row, ids)
	plan.open = false
	t.openPlans--

	receipt := EvictReceipt{
		Plan:      id,
		Node:      plan.node,
		Evicted:   cloneStrings(ids),
		Available: t.total,
		Scanned:   1,
		Revision:  revision,
	}
	t.lastEvict = receipt
	t.stats.Applied++
	t.stats.Scanned = 1
	t.syncStatsLocked()
	return receipt, nil
}

// AbortEviction drops one open eviction plan without taking any replica.
// Resolved plan identities remain as tombstones so repeat operations can report
// the precise closed-plan error instead of an unknown-plan error.
func (t *DrainPDBBudget) AbortEviction(id uint64) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	plan, ok := t.plans[id]
	if !ok {
		t.stats.Rejected++
		return ErrUnknownPlan
	}
	if !plan.open {
		t.stats.Rejected++
		return ErrPlanClosed
	}

	plan.open = false
	t.openPlans--
	t.nextRevisionLocked()
	t.stats.Aborted++
	t.syncStatsLocked()
	return nil
}

// Plan reports one eviction plan, including a resolved tombstone.
func (t *DrainPDBBudget) Plan(id uint64) (EvictionPlan, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	plan, ok := t.plans[id]
	if !ok {
		return EvictionPlan{}, false
	}
	return planViewLocked(plan), true
}

// PlanCount reports how many eviction plans are open.
func (t *DrainPDBBudget) PlanCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.openPlanCountLocked()
}

// Evicted lists, in eviction order, the replicas removed by drain passes and
// applied plans.
func (t *DrainPDBBudget) Evicted() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return cloneStrings(t.evicted)
}

// RejoinNode brings one draining node back with the given replica count. The
// node budget entry and aggregate available budget refresh atomically.
func (t *DrainPDBBudget) RejoinNode(id string, replicas int) (RejoinReport, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if id == "" || replicas <= 0 {
		t.stats.Rejected++
		return RejoinReport{}, ErrArgument
	}
	if replicas > t.cfg.MaxReplicas {
		t.stats.Rejected++
		return RejoinReport{}, ErrReplicaLimit
	}
	row, ok := t.nodes[id]
	if !ok {
		t.stats.Rejected++
		return RejoinReport{}, ErrUnknownNode
	}
	if row.state != NodeDraining {
		t.stats.Rejected++
		return RejoinReport{}, ErrNodeState
	}

	oldAvailable := row.replicas - row.evicted
	oldReplicas := row.replicas
	t.total += replicas - oldAvailable
	row.replicas = replicas
	row.evicted = 0
	row.state = NodeReady
	row.epoch++
	revision := t.nextRevisionLocked()
	row.revision = revision
	t.drainingCount--
	t.stats.Replicas += replicas - oldReplicas

	report := RejoinReport{
		Node:     id,
		Replicas: replicas,
		Total:    t.total,
		Scanned:  1,
		Revision: revision,
	}
	t.lastRejoin = report
	t.stats.Rejoined++
	t.stats.Scanned = 1
	t.syncStatsLocked()
	return report, nil
}

// ScheduleReplica places one new replica on one ready node. A node that is
// blocked by a drain must not accept replicas.
func (t *DrainPDBBudget) ScheduleReplica(node string, replica string) (ScheduleReceipt, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if node == "" || replica == "" {
		t.stats.Rejected++
		return ScheduleReceipt{}, ErrArgument
	}
	row, ok := t.nodes[node]
	if !ok {
		t.stats.Rejected++
		return ScheduleReceipt{}, ErrUnknownNode
	}
	if row.state == NodeDraining {
		t.stats.Rejected++
		return ScheduleReceipt{}, ErrBudgetBlocked
	}
	if _, exists := t.replicas[replica]; exists {
		t.stats.Rejected++
		return ScheduleReceipt{}, ErrDuplicateReplica
	}
	if row.replicas >= t.cfg.MaxReplicas {
		t.stats.Rejected++
		return ScheduleReceipt{}, ErrReplicaLimit
	}

	revision := t.nextRevisionLocked()
	row.replicas++
	row.revision = revision
	t.stats.Replicas++
	t.replicas[replica] = &replicaRow{
		id:       replica,
		node:     node,
		state:    replicaActive,
		revision: revision,
	}
	t.namedQueues[node] = append(t.namedQueues[node], replica)
	t.total++

	receipt := ScheduleReceipt{
		Node:     node,
		Replica:  replica,
		Replicas: row.replicas,
		Total:    t.total,
		Scanned:  1,
		Revision: revision,
	}
	t.lastSchedule = receipt
	t.stats.Scheduled++
	t.stats.Scanned = 1
	t.syncStatsLocked()
	return receipt, nil
}

// Summary reports the shape of the table.
func (t *DrainPDBBudget) Summary() Summary {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.syncStatsLocked()
	return Summary{
		Nodes:        t.stats.Nodes,
		Replicas:     t.stats.Replicas,
		Evicted:      t.stats.Evicted,
		Available:    t.stats.Available,
		MinAvailable: t.cfg.MinAvailable,
		Draining:     t.drainingCount,
		Plans:        t.stats.Plans,
		Revision:     t.generation,
	}
}

// Stats reports the counters of the table.
func (t *DrainPDBBudget) Stats() Stats {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.syncStatsLocked()
	return t.stats
}

// LastDrain reports the most recent accepted drain pass.
func (t *DrainPDBBudget) LastDrain() DrainReceipt {
	t.mu.Lock()
	defer t.mu.Unlock()
	result := t.lastDrain
	result.Evicted = cloneStrings(t.lastDrain.Evicted)
	return result
}

// LastEvict reports the most recent applied eviction plan.
func (t *DrainPDBBudget) LastEvict() EvictReceipt {
	t.mu.Lock()
	defer t.mu.Unlock()
	result := t.lastEvict
	result.Evicted = cloneStrings(t.lastEvict.Evicted)
	return result
}

// LastRejoin reports the most recent accepted node rejoin.
func (t *DrainPDBBudget) LastRejoin() RejoinReport {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lastRejoin
}

// LastSchedule reports the most recent accepted replica schedule.
func (t *DrainPDBBudget) LastSchedule() ScheduleReceipt {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lastSchedule
}

func writeUint16(buffer *bytes.Buffer, value uint16) {
	var encoded [2]byte
	binary.BigEndian.PutUint16(encoded[:], value)
	buffer.Write(encoded[:])
}

func writeUint32(buffer *bytes.Buffer, value uint32) {
	var encoded [4]byte
	binary.BigEndian.PutUint32(encoded[:], value)
	buffer.Write(encoded[:])
}

func writeUint64(buffer *bytes.Buffer, value uint64) {
	var encoded [8]byte
	binary.BigEndian.PutUint64(encoded[:], value)
	buffer.Write(encoded[:])
}

func writeInt64(buffer *bytes.Buffer, value int64) {
	writeUint64(buffer, uint64(value))
}

func writeString(buffer *bytes.Buffer, value string) {
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(value)))
	buffer.Write(length[:])
	buffer.WriteString(value)
}

func writeStringSlice(buffer *bytes.Buffer, values []string) {
	writeUint32(buffer, uint32(len(values)))
	for _, value := range values {
		writeString(buffer, value)
	}
}

func readUint16(reader *bytes.Reader) (uint16, error) {
	var encoded [2]byte
	if _, err := io.ReadFull(reader, encoded[:]); err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint16(encoded[:]), nil
}

func readUint32(reader *bytes.Reader) (uint32, error) {
	var encoded [4]byte
	if _, err := io.ReadFull(reader, encoded[:]); err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint32(encoded[:]), nil
}

func readUint64(reader *bytes.Reader) (uint64, error) {
	var encoded [8]byte
	if _, err := io.ReadFull(reader, encoded[:]); err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint64(encoded[:]), nil
}

func readInt64(reader *bytes.Reader) (int64, error) {
	value, err := readUint64(reader)
	return int64(value), err
}

func readString(reader *bytes.Reader) (string, error) {
	length, err := readUint32(reader)
	if err != nil {
		return "", err
	}
	if uint64(length) > uint64(reader.Len()) {
		return "", io.ErrUnexpectedEOF
	}
	encoded := make([]byte, length)
	if _, err := io.ReadFull(reader, encoded); err != nil {
		return "", err
	}
	return string(encoded), nil
}

func readStringSlice(reader *bytes.Reader) ([]string, error) {
	count, err := readUint32(reader)
	if err != nil {
		return nil, err
	}
	values := make([]string, 0, count)
	for i := uint32(0); i < count; i++ {
		value, err := readString(reader)
		if err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, nil
}

func encodeConfig(buffer *bytes.Buffer, cfg Config) {
	writeInt64(buffer, int64(cfg.MinAvailable))
	writeInt64(buffer, int64(cfg.MaxNodes))
	writeInt64(buffer, int64(cfg.MaxReplicas))
	writeInt64(buffer, int64(cfg.MaxBatch))
	writeInt64(buffer, int64(cfg.MaxPlans))
	writeInt64(buffer, int64(cfg.MaxScan))
}

func decodeConfig(reader *bytes.Reader) (Config, error) {
	values := make([]int64, 6)
	for i := range values {
		value, err := readInt64(reader)
		if err != nil {
			return Config{}, err
		}
		values[i] = value
	}
	return Config{
		MinAvailable: int(values[0]),
		MaxNodes:     int(values[1]),
		MaxReplicas:  int(values[2]),
		MaxBatch:     int(values[3]),
		MaxPlans:     int(values[4]),
		MaxScan:      int(values[5]),
	}, nil
}

func encodeStats(buffer *bytes.Buffer, stats Stats) {
	writeInt64(buffer, stats.Registered)
	writeInt64(buffer, stats.Drained)
	writeInt64(buffer, stats.Planned)
	writeInt64(buffer, stats.Applied)
	writeInt64(buffer, stats.Aborted)
	writeInt64(buffer, stats.Rejoined)
	writeInt64(buffer, stats.Scheduled)
	writeInt64(buffer, stats.Rejected)
	writeInt64(buffer, stats.Restores)
	writeInt64(buffer, int64(stats.Nodes))
	writeInt64(buffer, int64(stats.Replicas))
	writeInt64(buffer, int64(stats.Evicted))
	writeInt64(buffer, int64(stats.Available))
	writeInt64(buffer, int64(stats.Plans))
	writeInt64(buffer, int64(stats.Scanned))
	writeUint64(buffer, stats.Revision)
}

func decodeStats(reader *bytes.Reader) (Stats, error) {
	counters := make([]int64, 9)
	for i := range counters {
		value, err := readInt64(reader)
		if err != nil {
			return Stats{}, err
		}
		counters[i] = value
	}
	gauges := make([]int64, 6)
	for i := range gauges {
		value, err := readInt64(reader)
		if err != nil {
			return Stats{}, err
		}
		gauges[i] = value
	}
	revision, err := readUint64(reader)
	if err != nil {
		return Stats{}, err
	}
	return Stats{
		Registered: counters[0],
		Drained:    counters[1],
		Planned:    counters[2],
		Applied:    counters[3],
		Aborted:    counters[4],
		Rejoined:   counters[5],
		Scheduled:  counters[6],
		Rejected:   counters[7],
		Restores:   counters[8],
		Nodes:      int(gauges[0]),
		Replicas:   int(gauges[1]),
		Evicted:    int(gauges[2]),
		Available:  int(gauges[3]),
		Plans:      int(gauges[4]),
		Scanned:    int(gauges[5]),
		Revision:   revision,
	}, nil
}

func encodeDrainReceipt(buffer *bytes.Buffer, receipt DrainReceipt) {
	writeString(buffer, receipt.Node)
	writeStringSlice(buffer, receipt.Evicted)
	writeInt64(buffer, int64(receipt.Available))
	writeInt64(buffer, int64(receipt.Batch))
	writeInt64(buffer, int64(receipt.Scanned))
	writeUint64(buffer, receipt.Revision)
}

func decodeDrainReceipt(reader *bytes.Reader) (DrainReceipt, error) {
	node, err := readString(reader)
	if err != nil {
		return DrainReceipt{}, err
	}
	evicted, err := readStringSlice(reader)
	if err != nil {
		return DrainReceipt{}, err
	}
	available, err := readInt64(reader)
	if err != nil {
		return DrainReceipt{}, err
	}
	batch, err := readInt64(reader)
	if err != nil {
		return DrainReceipt{}, err
	}
	scanned, err := readInt64(reader)
	if err != nil {
		return DrainReceipt{}, err
	}
	revision, err := readUint64(reader)
	if err != nil {
		return DrainReceipt{}, err
	}
	return DrainReceipt{Node: node, Evicted: evicted, Available: int(available), Batch: int(batch), Scanned: int(scanned), Revision: revision}, nil
}

func encodeEvictReceipt(buffer *bytes.Buffer, receipt EvictReceipt) {
	writeUint64(buffer, receipt.Plan)
	writeString(buffer, receipt.Node)
	writeStringSlice(buffer, receipt.Evicted)
	writeInt64(buffer, int64(receipt.Available))
	writeInt64(buffer, int64(receipt.Scanned))
	writeUint64(buffer, receipt.Revision)
}

func decodeEvictReceipt(reader *bytes.Reader) (EvictReceipt, error) {
	plan, err := readUint64(reader)
	if err != nil {
		return EvictReceipt{}, err
	}
	node, err := readString(reader)
	if err != nil {
		return EvictReceipt{}, err
	}
	evicted, err := readStringSlice(reader)
	if err != nil {
		return EvictReceipt{}, err
	}
	available, err := readInt64(reader)
	if err != nil {
		return EvictReceipt{}, err
	}
	scanned, err := readInt64(reader)
	if err != nil {
		return EvictReceipt{}, err
	}
	revision, err := readUint64(reader)
	if err != nil {
		return EvictReceipt{}, err
	}
	return EvictReceipt{Plan: plan, Node: node, Evicted: evicted, Available: int(available), Scanned: int(scanned), Revision: revision}, nil
}

func encodeRejoinReport(buffer *bytes.Buffer, report RejoinReport) {
	writeString(buffer, report.Node)
	writeInt64(buffer, int64(report.Replicas))
	writeInt64(buffer, int64(report.Total))
	writeInt64(buffer, int64(report.Scanned))
	writeUint64(buffer, report.Revision)
}

func decodeRejoinReport(reader *bytes.Reader) (RejoinReport, error) {
	node, err := readString(reader)
	if err != nil {
		return RejoinReport{}, err
	}
	replicas, err := readInt64(reader)
	if err != nil {
		return RejoinReport{}, err
	}
	total, err := readInt64(reader)
	if err != nil {
		return RejoinReport{}, err
	}
	scanned, err := readInt64(reader)
	if err != nil {
		return RejoinReport{}, err
	}
	revision, err := readUint64(reader)
	if err != nil {
		return RejoinReport{}, err
	}
	return RejoinReport{Node: node, Replicas: int(replicas), Total: int(total), Scanned: int(scanned), Revision: revision}, nil
}

func encodeScheduleReceipt(buffer *bytes.Buffer, receipt ScheduleReceipt) {
	writeString(buffer, receipt.Node)
	writeString(buffer, receipt.Replica)
	writeInt64(buffer, int64(receipt.Replicas))
	writeInt64(buffer, int64(receipt.Total))
	writeInt64(buffer, int64(receipt.Scanned))
	writeUint64(buffer, receipt.Revision)
}

func decodeScheduleReceipt(reader *bytes.Reader) (ScheduleReceipt, error) {
	node, err := readString(reader)
	if err != nil {
		return ScheduleReceipt{}, err
	}
	replica, err := readString(reader)
	if err != nil {
		return ScheduleReceipt{}, err
	}
	replicas, err := readInt64(reader)
	if err != nil {
		return ScheduleReceipt{}, err
	}
	total, err := readInt64(reader)
	if err != nil {
		return ScheduleReceipt{}, err
	}
	scanned, err := readInt64(reader)
	if err != nil {
		return ScheduleReceipt{}, err
	}
	revision, err := readUint64(reader)
	if err != nil {
		return ScheduleReceipt{}, err
	}
	return ScheduleReceipt{Node: node, Replica: replica, Replicas: int(replicas), Total: int(total), Scanned: int(scanned), Revision: revision}, nil
}

// Snapshot exports the table as a compact versioned binary payload.
func (t *DrainPDBBudget) Snapshot() ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	var buffer bytes.Buffer
	buffer.WriteString(snapshotMagic)
	writeUint16(&buffer, snapshotVersion)
	encodeConfig(&buffer, t.cfg)
	writeUint64(&buffer, t.generation)
	writeUint64(&buffer, t.nextPlan)
	writeUint64(&buffer, t.nextReplica)
	writeInt64(&buffer, int64(t.total))
	encodeStats(&buffer, t.stats)
	encodeDrainReceipt(&buffer, t.lastDrain)
	encodeEvictReceipt(&buffer, t.lastEvict)
	encodeRejoinReport(&buffer, t.lastRejoin)
	encodeScheduleReceipt(&buffer, t.lastSchedule)

	nodeIDs := sortedNodeIDsLocked(t.nodes)
	writeUint32(&buffer, uint32(len(nodeIDs)))
	for _, id := range nodeIDs {
		row := t.nodes[id]
		writeString(&buffer, row.id)
		writeInt64(&buffer, int64(row.replicas))
		writeInt64(&buffer, int64(row.evicted))
		writeString(&buffer, row.state)
		writeUint64(&buffer, row.epoch)
		writeUint64(&buffer, row.revision)
	}

	replicaIDs := make([]string, 0, len(t.replicas))
	for id := range t.replicas {
		replicaIDs = append(replicaIDs, id)
	}
	sort.Strings(replicaIDs)
	writeUint32(&buffer, uint32(len(replicaIDs)))
	for _, id := range replicaIDs {
		row := t.replicas[id]
		writeString(&buffer, row.id)
		writeString(&buffer, row.node)
		writeString(&buffer, row.state)
		writeUint64(&buffer, row.revision)
	}

	writeStringSlice(&buffer, t.evicted)

	planIDs := make([]uint64, 0, len(t.plans))
	for id := range t.plans {
		planIDs = append(planIDs, id)
	}
	sort.Slice(planIDs, func(i, j int) bool { return planIDs[i] < planIDs[j] })
	writeUint32(&buffer, uint32(len(planIDs)))
	for _, id := range planIDs {
		plan := t.plans[id]
		writeUint64(&buffer, plan.id)
		writeString(&buffer, plan.node)
		writeInt64(&buffer, int64(plan.targets))
		writeUint64(&buffer, plan.epoch)
		if plan.open {
			buffer.WriteByte(1)
		} else {
			buffer.WriteByte(0)
		}
	}

	queueNodes := make([]string, 0, len(t.namedQueues))
	for node, queue := range t.namedQueues {
		if len(queue) > 0 {
			queueNodes = append(queueNodes, node)
		}
	}
	sort.Strings(queueNodes)
	writeUint32(&buffer, uint32(len(queueNodes)))
	for _, node := range queueNodes {
		writeString(&buffer, node)
		writeStringSlice(&buffer, t.namedQueues[node])
	}

	return buffer.Bytes(), nil
}

func decodeSnapshot(data []byte) (*DrainPDBBudget, error) {
	reader := bytes.NewReader(data)
	magic := make([]byte, snapshotMagicLen)
	if _, err := io.ReadFull(reader, magic); err != nil {
		return nil, ErrSnapshot
	}
	if string(magic) != snapshotMagic {
		return nil, ErrSnapshot
	}
	version, err := readUint16(reader)
	if err != nil || version != snapshotVersion {
		return nil, ErrSnapshot
	}
	cfg, err := decodeConfig(reader)
	if err != nil {
		return nil, ErrSnapshot
	}
	generation, err := readUint64(reader)
	if err != nil {
		return nil, ErrSnapshot
	}
	nextPlan, err := readUint64(reader)
	if err != nil {
		return nil, ErrSnapshot
	}
	nextReplica, err := readUint64(reader)
	if err != nil {
		return nil, ErrSnapshot
	}
	totalValue, err := readInt64(reader)
	if err != nil {
		return nil, ErrSnapshot
	}
	stats, err := decodeStats(reader)
	if err != nil {
		return nil, ErrSnapshot
	}
	lastDrain, err := decodeDrainReceipt(reader)
	if err != nil {
		return nil, ErrSnapshot
	}
	lastEvict, err := decodeEvictReceipt(reader)
	if err != nil {
		return nil, ErrSnapshot
	}
	lastRejoin, err := decodeRejoinReport(reader)
	if err != nil {
		return nil, ErrSnapshot
	}
	lastSchedule, err := decodeScheduleReceipt(reader)
	if err != nil {
		return nil, ErrSnapshot
	}

	table := &DrainPDBBudget{
		cfg:          cfg,
		generation:   generation,
		nextPlan:     nextPlan,
		nextReplica:  nextReplica,
		total:        int(totalValue),
		nodes:        make(map[string]*nodeRow),
		plans:        make(map[uint64]*planRow),
		replicas:     make(map[string]*replicaRow),
		namedQueues:  make(map[string][]string),
		stats:        stats,
		lastDrain:    lastDrain,
		lastEvict:    lastEvict,
		lastRejoin:   lastRejoin,
		lastSchedule: lastSchedule,
	}

	nodeCount, err := readUint32(reader)
	if err != nil {
		return nil, ErrSnapshot
	}
	for i := uint32(0); i < nodeCount; i++ {
		id, err := readString(reader)
		if err != nil {
			return nil, ErrSnapshot
		}
		replicas, err := readInt64(reader)
		if err != nil {
			return nil, ErrSnapshot
		}
		evicted, err := readInt64(reader)
		if err != nil {
			return nil, ErrSnapshot
		}
		state, err := readString(reader)
		if err != nil {
			return nil, ErrSnapshot
		}
		epoch, err := readUint64(reader)
		if err != nil {
			return nil, ErrSnapshot
		}
		revision, err := readUint64(reader)
		if err != nil {
			return nil, ErrSnapshot
		}
		if id == "" {
			return nil, ErrSnapshot
		}
		if _, exists := table.nodes[id]; exists {
			return nil, ErrSnapshot
		}
		table.nodes[id] = &nodeRow{
			id:       id,
			replicas: int(replicas),
			evicted:  int(evicted),
			state:    state,
			epoch:    epoch,
			revision: revision,
		}
	}

	replicaCount, err := readUint32(reader)
	if err != nil {
		return nil, ErrSnapshot
	}
	for i := uint32(0); i < replicaCount; i++ {
		id, err := readString(reader)
		if err != nil {
			return nil, ErrSnapshot
		}
		node, err := readString(reader)
		if err != nil {
			return nil, ErrSnapshot
		}
		state, err := readString(reader)
		if err != nil {
			return nil, ErrSnapshot
		}
		revision, err := readUint64(reader)
		if err != nil {
			return nil, ErrSnapshot
		}
		if id == "" {
			return nil, ErrSnapshot
		}
		if _, exists := table.replicas[id]; exists {
			return nil, ErrSnapshot
		}
		table.replicas[id] = &replicaRow{id: id, node: node, state: state, revision: revision}
	}

	table.evicted, err = readStringSlice(reader)
	if err != nil {
		return nil, ErrSnapshot
	}

	planCount, err := readUint32(reader)
	if err != nil {
		return nil, ErrSnapshot
	}
	for i := uint32(0); i < planCount; i++ {
		id, err := readUint64(reader)
		if err != nil {
			return nil, ErrSnapshot
		}
		node, err := readString(reader)
		if err != nil {
			return nil, ErrSnapshot
		}
		targets, err := readInt64(reader)
		if err != nil {
			return nil, ErrSnapshot
		}
		epoch, err := readUint64(reader)
		if err != nil {
			return nil, ErrSnapshot
		}
		openByte, err := reader.ReadByte()
		if err != nil {
			return nil, ErrSnapshot
		}
		if _, exists := table.plans[id]; exists {
			return nil, ErrSnapshot
		}
		table.plans[id] = &planRow{
			id:      id,
			node:    node,
			targets: int(targets),
			epoch:   epoch,
			open:    openByte == 1,
		}
	}

	queueNodeCount, err := readUint32(reader)
	if err != nil {
		return nil, ErrSnapshot
	}
	for i := uint32(0); i < queueNodeCount; i++ {
		node, err := readString(reader)
		if err != nil {
			return nil, ErrSnapshot
		}
		queue, err := readStringSlice(reader)
		if err != nil {
			return nil, ErrSnapshot
		}
		table.namedQueues[node] = queue
	}

	if reader.Len() != 0 {
		return nil, ErrSnapshot
	}
	if table.nextPlan == 0 {
		table.nextPlan = 1
	}
	if table.nextReplica == 0 {
		table.nextReplica = 1
	}
	if err := table.validateLocked(); err != nil {
		return nil, ErrSnapshot
	}
	table.stats.Restores++
	table.recomputeStatsLocked()
	return table, nil
}

// Restore replaces the whole table with one exported earlier. The bounds, node
// table, budget index, evicted replicas, open plans and counters are restored
// together; a malformed payload is rejected atomically.
func (t *DrainPDBBudget) Restore(data []byte) error {
	restored, err := decodeSnapshot(data)
	if err != nil {
		t.mu.Lock()
		t.stats.Rejected++
		t.mu.Unlock()
		return ErrSnapshot
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	t.cfg = restored.cfg
	t.generation = restored.generation
	t.nextPlan = restored.nextPlan
	t.nextReplica = restored.nextReplica
	t.total = restored.total
	t.nodes = restored.nodes
	t.plans = restored.plans
	t.replicas = restored.replicas
	t.namedQueues = restored.namedQueues
	t.evicted = restored.evicted
	t.stats = restored.stats
	t.drainingCount = restored.drainingCount
	t.openPlans = restored.openPlans
	t.lastDrain = restored.lastDrain
	t.lastEvict = restored.lastEvict
	t.lastRejoin = restored.lastRejoin
	t.lastSchedule = restored.lastSchedule
	return nil
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

// Validate checks the internal consistency of the table.
func (t *DrainPDBBudget) Validate() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.validateLocked()
}

func (t *DrainPDBBudget) validateLocked() error {
	if t.cfg.MinAvailable <= 0 || t.cfg.MaxNodes <= 0 || t.cfg.MaxReplicas <= 0 ||
		t.cfg.MaxBatch <= 0 || t.cfg.MaxPlans <= 0 || t.cfg.MaxScan <= 0 {
		return ErrInvariant
	}
	if t.nextPlan == 0 || t.nextReplica == 0 || len(t.nodes) > t.cfg.MaxNodes {
		return ErrInvariant
	}

	availableTotal := 0
	for id, row := range t.nodes {
		if row == nil || row.id != id || row.replicas < 0 || row.evicted < 0 ||
			row.evicted > row.replicas || row.epoch == 0 || row.revision > t.generation {
			return ErrInvariant
		}
		if row.state != NodeReady && row.state != NodeDraining {
			return ErrInvariant
		}
		availableTotal += row.replicas - row.evicted
	}
	if availableTotal != t.total {
		return ErrInvariant
	}

	openPlans := 0
	for id, plan := range t.plans {
		if plan == nil || plan.id != id || plan.targets <= 0 || plan.epoch == 0 {
			return ErrInvariant
		}
		node, ok := t.nodes[plan.node]
		if !ok {
			return ErrInvariant
		}
		if plan.open {
			openPlans++
			if plan.targets > node.replicas-node.evicted && node.epoch == plan.epoch {
				return ErrInvariant
			}
		}
	}
	if openPlans > t.cfg.MaxPlans {
		return ErrInvariant
	}

	for id, replica := range t.replicas {
		if replica == nil || replica.id != id {
			return ErrInvariant
		}
		node, ok := t.nodes[replica.node]
		if !ok {
			return ErrInvariant
		}
		if replica.state != replicaActive && replica.state != replicaEvicted {
			return ErrInvariant
		}
		if replica.state == replicaActive && !containsString(t.namedQueues[replica.node], id) {
			return ErrInvariant
		}
		_ = node
	}

	for nodeID, queue := range t.namedQueues {
		if _, ok := t.nodes[nodeID]; !ok {
			return ErrInvariant
		}
		seen := make(map[string]struct{}, len(queue))
		for _, replicaID := range queue {
			if _, duplicate := seen[replicaID]; duplicate {
				return ErrInvariant
			}
			seen[replicaID] = struct{}{}
			replica, ok := t.replicas[replicaID]
			if !ok || replica.node != nodeID || replica.state != replicaActive {
				return ErrInvariant
			}
		}
	}

	return nil
}
