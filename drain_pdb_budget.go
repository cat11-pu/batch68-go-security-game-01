package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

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
// index. The node table keeps, per node, the replicas, the evicted count, the
// node epoch and the drain state; the budget index keeps the aggregate available
// replicas, the per-node entries and the open two-phase eviction plans. Both
// sides share one minimum available bound, one node budget, one replica budget,
// one batch budget and one set of counters.
type DrainPDBBudget struct {
	cfg Config

	mu           sync.Mutex
	generation   uint64
	nextPlan     uint64
	nextReplica  uint64
	total        int
	nodes        map[string]*nodeRow
	plans        map[uint64]*planRow
	replicas     map[string]*replicaRow
	evicted      []string
	stats        Stats
	lastDrain    DrainReceipt
	lastEvict    EvictReceipt
	lastRejoin   RejoinReport
	lastSchedule ScheduleReceipt
}

// NewDrainPDBBudget builds a usable, empty table with the given bounds.
func NewDrainPDBBudget(cfg Config) *DrainPDBBudget {
	return &DrainPDBBudget{
		cfg:      cfg,
		nodes:    make(map[string]*nodeRow),
		plans:    make(map[uint64]*planRow),
		replicas: make(map[string]*replicaRow),
	}
}

// Config returns the bounds the table was built with.
func (t *DrainPDBBudget) Config() Config {
	return t.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and must not fall below the nodes, replicas or open plans already
// held. Configure does not advance the revision.
func (t *DrainPDBBudget) Configure(cfg Config) error {
	return errNotImplemented
}

// Generation reports the current revision.
func (t *DrainPDBBudget) Generation() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.generation
}

// MinAvailable reports the replicas that must stay available.
func (t *DrainPDBBudget) MinAvailable() int {
	return t.cfg.MinAvailable
}

// RegisterNode declares one node with its initial ready replicas. The replica
// count must be positive.
func (t *DrainPDBBudget) RegisterNode(id string, replicas int) (NodeView, error) {
	return NodeView{}, errNotImplemented
}

// Node reports one node.
func (t *DrainPDBBudget) Node(id string) (NodeView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return NodeView{}, false
}

// Nodes lists every node in ascending identifier order.
func (t *DrainPDBBudget) Nodes() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return nil
}

// NodeCount reports how many nodes are registered.
func (t *DrainPDBBudget) NodeCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return 0
}

// ReplicaCount reports how many replicas one node currently keeps available.
func (t *DrainPDBBudget) ReplicaCount(id string) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return 0
}

// BudgetFor reports one node's entry in the available replica budget index.
func (t *DrainPDBBudget) BudgetFor(id string) (BudgetView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return BudgetView{}, false
}

// BudgetIndex reports every node's budget entry in ascending node order.
func (t *DrainPDBBudget) BudgetIndex() []BudgetView {
	t.mu.Lock()
	defer t.mu.Unlock()
	return nil
}

// TotalAvailable reports the cluster-wide available replicas. The aggregate
// must refresh on registration, eviction, scheduling and node rejoin.
func (t *DrainPDBBudget) TotalAvailable() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return 0
}

// ReadyNodes lists, in ascending identifier order, the nodes that accept new
// replicas.
func (t *DrainPDBBudget) ReadyNodes() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return nil
}

// DrainingNodes lists, in ascending identifier order, the nodes that are being
// drained.
func (t *DrainPDBBudget) DrainingNodes() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return nil
}

// DrainNode evicts up to the given batch of replicas while keeping the minimum
// available bound. The node must still accept a drain pass.
func (t *DrainPDBBudget) DrainNode(id string, batch int) (DrainReceipt, error) {
	return DrainReceipt{}, errNotImplemented
}

// PlanEviction prepares one eviction pass and returns its handle. Preparing does
// not move the revision; the plan only takes replicas when it is applied.
func (t *DrainPDBBudget) PlanEviction(node string) (EvictionPlan, error) {
	return EvictionPlan{}, errNotImplemented
}

// ApplyEviction applies one prepared eviction pass. The plan must still be open,
// the epoch must match, and the minimum available bound must still hold.
func (t *DrainPDBBudget) ApplyEviction(id uint64, generation uint64) (EvictReceipt, error) {
	return EvictReceipt{}, errNotImplemented
}

// AbortEviction drops one open eviction plan without taking any replica.
func (t *DrainPDBBudget) AbortEviction(id uint64) error {
	return errNotImplemented
}

// Plan reports one eviction plan.
func (t *DrainPDBBudget) Plan(id uint64) (EvictionPlan, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return EvictionPlan{}, false
}

// PlanCount reports how many eviction plans are open.
func (t *DrainPDBBudget) PlanCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return 0
}

// Evicted lists, in eviction order, the replicas removed by drain passes and
// applied plans.
func (t *DrainPDBBudget) Evicted() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return nil
}

// RejoinNode brings one draining node back with the given replica count. The
// node budget entry and the aggregate available budget must both refresh.
func (t *DrainPDBBudget) RejoinNode(id string, replicas int) (RejoinReport, error) {
	return RejoinReport{}, errNotImplemented
}

// ScheduleReplica places one new replica on one ready node. A node that is
// blocked by a drain must not accept replicas.
func (t *DrainPDBBudget) ScheduleReplica(node string, replica string) (ScheduleReceipt, error) {
	return ScheduleReceipt{}, errNotImplemented
}

// Snapshot exports the table as opaque bytes.
func (t *DrainPDBBudget) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole table with one exported earlier. The bounds, node
// table, budget index, evicted replicas, open plans and counters of the
// snapshot are restored together; a malformed payload is rejected atomically.
func (t *DrainPDBBudget) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the table.
func (t *DrainPDBBudget) Validate() error {
	return errNotImplemented
}

// Summary reports the shape of the table.
func (t *DrainPDBBudget) Summary() Summary {
	t.mu.Lock()
	defer t.mu.Unlock()
	return Summary{}
}

// Stats reports the counters of the table.
func (t *DrainPDBBudget) Stats() Stats {
	t.mu.Lock()
	defer t.mu.Unlock()
	return Stats{}
}

// LastDrain reports the most recent accepted drain pass.
func (t *DrainPDBBudget) LastDrain() DrainReceipt {
	t.mu.Lock()
	defer t.mu.Unlock()
	return DrainReceipt{}
}

// LastEvict reports the most recent applied eviction plan.
func (t *DrainPDBBudget) LastEvict() EvictReceipt {
	t.mu.Lock()
	defer t.mu.Unlock()
	return EvictReceipt{}
}

// LastRejoin reports the most recent accepted node rejoin.
func (t *DrainPDBBudget) LastRejoin() RejoinReport {
	t.mu.Lock()
	defer t.mu.Unlock()
	return RejoinReport{}
}

// LastSchedule reports the most recent accepted replica schedule.
func (t *DrainPDBBudget) LastSchedule() ScheduleReceipt {
	t.mu.Lock()
	defer t.mu.Unlock()
	return ScheduleReceipt{}
}
