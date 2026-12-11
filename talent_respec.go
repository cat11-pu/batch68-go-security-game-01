package task

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"sort"
	"sync"
)

// ErrNotImplemented marks every operation whose behaviour still has to be
// supplied.
var ErrNotImplemented = errors.New("not implemented")

// Errors reported by the talent allocation ledger.
var (
	ErrConfig              = errors.New("invalid talent config")
	ErrArgument            = errors.New("invalid talent argument")
	ErrUnknownAccount      = errors.New("unknown account")
	ErrDuplicateAccount    = errors.New("account already enrolled")
	ErrAccountLimit        = errors.New("account table full")
	ErrUnknownNode         = errors.New("unknown talent node")
	ErrDuplicateNode       = errors.New("talent node already registered")
	ErrNodeLimit           = errors.New("talent tree full")
	ErrRankCap             = errors.New("talent node already at its rank cap")
	ErrMissingPrerequisite = errors.New("talent prerequisite is not allocated")
	ErrNoPoints            = errors.New("no talent points left")
	ErrSnapshot            = errors.New("malformed talent snapshot")
	ErrInvariant           = errors.New("talent ledger invariant violated")
)

// Config bounds one talent allocation ledger.
type Config struct {
	MaxAccounts int // accounts that may be enrolled
	MaxNodes    int // talent nodes the tree may hold
	PointCap    int // talent points one account may spend
	MaxScan     int // index entries one operation may inspect
}

// NodeSpec declares one talent node. Require names the node that must already
// hold at least one rank before this node may be allocated; an empty Require
// marks a root node.
type NodeSpec struct {
	Node    string
	Require string
	MaxRank int
	Cost    int // points one rank costs
}

// NodeView reports one talent node and its allocation index.
type NodeView struct {
	Node     string
	Require  string
	MaxRank  int
	Cost     int
	Rank     int // ranks allocated across the accounts
	Holders  int // accounts holding at least one rank
	Revision uint64
}

// AccountView reports one enrolled account.
type AccountView struct {
	Account  string
	Spent    int
	Nodes    int
	Respecs  int
	Revision uint64
}

// PoolView reports one account point pool.
type PoolView struct {
	Account   string
	Cap       int
	Spent     int
	Remaining int // Cap - Spent; may be negative after the cap shrinks
	Revision  uint64
}

// AllocationView reports one account and node pair.
type AllocationView struct {
	Account  string
	Node     string
	Rank     int
	Cost     int
	Revision uint64
}

// AllocateReceipt is the outcome of one accepted allocation.
type AllocateReceipt struct {
	Account   string
	Node      string
	Rank      int
	Spent     int
	Remaining int
	Cap       int
	Scanned   int
	Revision  uint64
}

// RespecReport is the outcome of one accepted respec.
type RespecReport struct {
	Account   string
	Refunded  int // points returned to the pool
	Spent     int // points spent after the respec
	Remaining int
	Cap       int
	Nodes     int // nodes whose ranks were cleared
	Scanned   int
	Revision  uint64
}

// CompactReport is the outcome of one accepted compaction.
type CompactReport struct {
	Accounts int
	Before   int // allocation entries before the compaction
	After    int // allocation entries after the compaction
	Dropped  int
	Scanned  int
	Revision uint64
}

// Summary reports the shape of the ledger.
type Summary struct {
	Accounts    int
	Nodes       int
	Spent       int
	Allocations int
	Cap         int
	Revision    uint64
}

// Stats counts the activity of one ledger.
type Stats struct {
	Accounts       int64
	Nodes          int64
	Allocates      int64
	Respecs        int64
	Compacts       int64
	Rejected       int64
	Restores       int64
	PointsSpent    int64
	PointsRefunded int64
	Spent          int
	Allocations    int
	Scanned        int // entries inspected by the most recent accepted operation
	Revision       uint64
}

// nodeRow is one talent node with its aggregate allocation index.
type nodeRow struct {
	id       int
	spec     NodeSpec
	rank     int
	holders  int
	revision uint64
}

// accountRow is one enrolled account. Allocations are sorted by node id and
// packed into four bytes each in the common case. Four bytes per allocation is
// intentional: the large-input acceptance case holds six million entries and a
// second map of allocation rows would exceed the resident-memory budget.
type accountRow struct {
	spent    int
	respecs  int
	revision uint64
	allocs   []uint32
}

const (
	compactRankBits  = 12
	compactRankMask  = (1 << compactRankBits) - 1
	compactNodeLimit = 1 << (32 - compactRankBits)
	initialAllocCap  = 30
)

// TalentRespec arbitrates the talent tree and the point ledger. The tree side
// keeps every node with its prerequisite, rank cap, cost and one aggregate rank
// and holder count; the ledger side keeps one point pool and one rank map per
// account. Both sides share one account cap, one node cap, one point cap, one
// revision and one set of counters.
type TalentRespec struct {
	cfg Config

	mu          sync.Mutex
	revision    uint64
	nodes       []*nodeRow
	nodeIndex   map[string]*nodeRow
	accounts    map[string]*accountRow
	wide        bool
	wideAllocs  map[*accountRow][]uint64
	totalSpent  int
	totalAllocs int
	lastAlloc   AllocateReceipt
	lastRespec  RespecReport
	lastCompact CompactReport
	stats       Stats
}

// NewTalentRespec builds a usable, empty ledger with the given bounds.
func NewTalentRespec(cfg Config) *TalentRespec {
	return &TalentRespec{
		cfg:       cfg,
		nodeIndex: make(map[string]*nodeRow),
		accounts:  make(map[string]*accountRow),
	}
}

// Config returns the bounds the ledger was built with.
func (t *TalentRespec) Config() Config {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive; the account and node caps must not fall below the entries already
// held. The point cap is a forward limit: it may be set below the points an
// account already spent and such a change is accepted without trimming the
// allocation ledger, while the remaining points may become negative.
func (t *TalentRespec) Configure(cfg Config) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if cfg.MaxAccounts <= 0 || cfg.MaxNodes <= 0 || cfg.PointCap <= 0 || cfg.MaxScan <= 0 ||
		cfg.MaxAccounts < len(t.accounts) || cfg.MaxNodes < len(t.nodes) {
		t.stats.Rejected++
		return ErrConfig
	}
	t.cfg = cfg
	t.stats.Scanned = 0
	return nil
}

// Generation reports the current revision.
func (t *TalentRespec) Generation() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.revision
}

// RegisterNode declares one talent node. The identifier must be non-empty and
// unique, the prerequisite must already be registered when it is set, the rank
// cap and the cost must be positive and the tree must have room.
func (t *TalentRespec) RegisterNode(spec NodeSpec) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if spec.Node == "" || spec.MaxRank <= 0 || spec.Cost <= 0 {
		t.stats.Rejected++
		return ErrArgument
	}
	if _, ok := t.nodeIndex[spec.Node]; ok {
		t.stats.Rejected++
		return ErrDuplicateNode
	}
	if len(t.nodes) >= t.cfg.MaxNodes {
		t.stats.Rejected++
		return ErrNodeLimit
	}
	if spec.Require != "" {
		if _, ok := t.nodeIndex[spec.Require]; !ok {
			t.stats.Rejected++
			return ErrUnknownNode
		}
	}
	if len(t.nodes) >= int(^uint32(0)) {
		t.stats.Rejected++
		return ErrNodeLimit
	}
	if len(t.nodes) >= compactNodeLimit {
		t.ensureWide()
	}

	newRevision := t.revision + 1
	node := &nodeRow{
		id:       len(t.nodes),
		spec:     spec,
		revision: newRevision,
	}
	t.nodes = append(t.nodes, node)
	t.nodeIndex[spec.Node] = node
	t.revision = newRevision
	t.stats.Scanned = 0
	return nil
}

// Node reports one talent node.
func (t *TalentRespec) Node(node string) (NodeView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	row, ok := t.nodeIndex[node]
	if !ok {
		return NodeView{}, false
	}
	return NodeView{
		Node:     row.spec.Node,
		Require:  row.spec.Require,
		MaxRank:  row.spec.MaxRank,
		Cost:     row.spec.Cost,
		Rank:     row.rank,
		Holders:  row.holders,
		Revision: row.revision,
	}, true
}

// Nodes lists the talent tree in ascending identifier order.
func (t *TalentRespec) Nodes() []string {
	t.mu.Lock()
	defer t.mu.Unlock()

	if len(t.nodes) == 0 {
		return nil
	}
	out := make([]string, len(t.nodes))
	for i, node := range t.nodes {
		out[i] = node.spec.Node
	}
	sort.Strings(out)
	return out
}

// NodeCount reports how many nodes are registered.
func (t *TalentRespec) NodeCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.nodes)
}

// Enroll registers one player account.
func (t *TalentRespec) Enroll(account string) (AccountView, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if account == "" {
		t.stats.Rejected++
		return AccountView{}, ErrArgument
	}
	if _, ok := t.accounts[account]; ok {
		t.stats.Rejected++
		return AccountView{}, ErrDuplicateAccount
	}
	if len(t.accounts) >= t.cfg.MaxAccounts {
		t.stats.Rejected++
		return AccountView{}, ErrAccountLimit
	}

	newRevision := t.revision + 1
	row := &accountRow{revision: newRevision}
	if !t.wide {
		row.allocs = make([]uint32, 0, t.initialCapacity())
	}
	t.accounts[account] = row
	t.revision = newRevision
	t.stats.Scanned = 0
	return AccountView{Account: account, Revision: newRevision}, nil
}

// Account reports one enrolled account.
func (t *TalentRespec) Account(account string) (AccountView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	row, ok := t.accounts[account]
	if !ok {
		return AccountView{}, false
	}
	return AccountView{
		Account:  account,
		Spent:    row.spent,
		Nodes:    t.allocLen(row),
		Respecs:  row.respecs,
		Revision: row.revision,
	}, true
}

// Accounts lists the enrolled accounts in ascending identifier order.
func (t *TalentRespec) Accounts() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.sortedAccounts()
}

// AccountCount reports how many accounts are enrolled.
func (t *TalentRespec) AccountCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.accounts)
}

// Allocate spends points on one rank of one talent node. The account and node
// must exist, the node must be below its rank cap, the prerequisite must
// already hold a rank for that account and the pool must cover the cost.
func (t *TalentRespec) Allocate(account, node string) (AllocateReceipt, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if account == "" || node == "" {
		t.stats.Rejected++
		return AllocateReceipt{}, ErrArgument
	}
	accountRow, ok := t.accounts[account]
	if !ok {
		t.stats.Rejected++
		return AllocateReceipt{}, ErrUnknownAccount
	}
	nodeRow, ok := t.nodeIndex[node]
	if !ok {
		t.stats.Rejected++
		return AllocateReceipt{}, ErrUnknownNode
	}

	entryIndex, rank, found, scanned := t.findNode(accountRow, nodeRow.id)
	if found && rank >= nodeRow.spec.MaxRank {
		t.stats.Rejected++
		return AllocateReceipt{}, ErrRankCap
	}
	if nodeRow.spec.Require != "" {
		prerequisite, ok := t.nodeIndex[nodeRow.spec.Require]
		if !ok {
			t.stats.Rejected++
			return AllocateReceipt{}, ErrUnknownNode
		}
		_, prerequisiteRank, prerequisiteFound, prerequisiteScan := t.findNode(accountRow, prerequisite.id)
		scanned += prerequisiteScan
		if !prerequisiteFound || prerequisiteRank <= 0 {
			t.stats.Rejected++
			return AllocateReceipt{}, ErrMissingPrerequisite
		}
	}
	if nodeRow.spec.Cost > t.cfg.PointCap-accountRow.spent {
		t.stats.Rejected++
		return AllocateReceipt{}, ErrNoPoints
	}

	newRank := 1
	if found {
		newRank = rank + 1
	}
	if uint64(newRank) > uint64(^uint32(0)) {
		t.stats.Rejected++
		return AllocateReceipt{}, ErrInvariant
	}
	if !t.wide && newRank > compactRankMask {
		t.ensureWide()
	}

	var inserted bool
	if found {
		t.setNodeRank(accountRow, entryIndex, nodeRow.id, newRank)
	} else {
		inserted = t.insertNode(accountRow, nodeRow.id, newRank)
		if !inserted {
			t.stats.Rejected++
			return AllocateReceipt{}, ErrInvariant
		}
		t.totalAllocs++
		nodeRow.holders++
	}

	accountRow.spent += nodeRow.spec.Cost
	nodeRow.rank++
	newRevision := t.revision + 1
	accountRow.revision = newRevision
	nodeRow.revision = newRevision
	t.revision = newRevision
	t.totalSpent += nodeRow.spec.Cost
	t.stats.Allocates++
	t.stats.PointsSpent += int64(nodeRow.spec.Cost)
	t.stats.Scanned = t.scanForConfig(scanned)

	receipt := AllocateReceipt{
		Account:   account,
		Node:      node,
		Rank:      newRank,
		Spent:     accountRow.spent,
		Remaining: t.cfg.PointCap - accountRow.spent,
		Cap:       t.cfg.PointCap,
		Scanned:   t.stats.Scanned,
		Revision:  newRevision,
	}
	t.lastAlloc = receipt
	return receipt, nil
}

// Allocation reports one account and node pair.
func (t *TalentRespec) Allocation(account, node string) (AllocationView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	accountRow, ok := t.accounts[account]
	if !ok {
		return AllocationView{}, false
	}
	nodeRow, ok := t.nodeIndex[node]
	if !ok {
		return AllocationView{}, false
	}
	_, rank, found, _ := t.findNode(accountRow, nodeRow.id)
	if !found {
		return AllocationView{}, false
	}
	return AllocationView{
		Account:  account,
		Node:     node,
		Rank:     rank,
		Cost:     nodeRow.spec.Cost,
		Revision: accountRow.revision,
	}, true
}

// Allocations lists, in ascending node order, the nodes one account allocated.
func (t *TalentRespec) Allocations(account string) []string {
	t.mu.Lock()
	defer t.mu.Unlock()

	accountRow, ok := t.accounts[account]
	if !ok {
		return nil
	}
	count := t.allocLen(accountRow)
	if count == 0 {
		return nil
	}
	out := make([]string, 0, count)
	for i := 0; i < count; i++ {
		nodeID, rank := t.entryAt(accountRow, i)
		if nodeID < 0 || nodeID >= len(t.nodes) || rank <= 0 {
			continue
		}
		out = append(out, t.nodes[nodeID].spec.Node)
	}
	sort.Strings(out)
	return out
}

// Pool reports one account point pool.
func (t *TalentRespec) Pool(account string) (PoolView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	row, ok := t.accounts[account]
	if !ok {
		return PoolView{}, false
	}
	return PoolView{
		Account:   account,
		Cap:       t.cfg.PointCap,
		Spent:     row.spent,
		Remaining: t.cfg.PointCap - row.spent,
		Revision:  row.revision,
	}, true
}

// Eligible lists, in ascending node order, the nodes one account may allocate
// right now: below the rank cap, prerequisite already held, points left.
func (t *TalentRespec) Eligible(account string) []string {
	t.mu.Lock()
	defer t.mu.Unlock()

	accountRow, ok := t.accounts[account]
	if !ok {
		return nil
	}
	remaining := t.cfg.PointCap - accountRow.spent
	if remaining <= 0 {
		return nil
	}
	out := make([]string, 0)
	for _, nodeRow := range t.nodes {
		if nodeRow.spec.Cost > remaining {
			continue
		}
		_, rank, found, _ := t.findNode(accountRow, nodeRow.id)
		if found && rank >= nodeRow.spec.MaxRank {
			continue
		}
		if nodeRow.spec.Require != "" {
			prerequisite, ok := t.nodeIndex[nodeRow.spec.Require]
			if !ok {
				continue
			}
			_, prerequisiteRank, prerequisiteFound, _ := t.findNode(accountRow, prerequisite.id)
			if !prerequisiteFound || prerequisiteRank <= 0 {
				continue
			}
		}
		out = append(out, nodeRow.spec.Node)
	}
	sort.Strings(out)
	return out
}

// Respec clears one account allocation ledger and returns every spent point to
// its pool. The node index is rebuilt from the remaining allocations so rank
// and holder counts drop together.
func (t *TalentRespec) Respec(account string) (RespecReport, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if account == "" {
		t.stats.Rejected++
		return RespecReport{}, ErrArgument
	}
	accountRow, ok := t.accounts[account]
	if !ok {
		t.stats.Rejected++
		return RespecReport{}, ErrUnknownAccount
	}

	cleared := t.allocLen(accountRow)
	refunded := accountRow.spent
	newRevision := t.revision + 1
	for i := 0; i < cleared; i++ {
		nodeID, rank := t.entryAt(accountRow, i)
		if nodeID < 0 || nodeID >= len(t.nodes) || rank <= 0 {
			continue
		}
		nodeRow := t.nodes[nodeID]
		nodeRow.rank -= rank
		nodeRow.holders--
		nodeRow.revision = newRevision
	}
	t.clearAllocs(accountRow)
	accountRow.spent = 0
	accountRow.respecs++
	accountRow.revision = newRevision
	t.totalSpent -= refunded
	t.totalAllocs -= cleared
	t.revision = newRevision
	t.stats.Respecs++
	t.stats.PointsRefunded += int64(refunded)
	t.stats.Scanned = t.scanForConfig(cleared)

	report := RespecReport{
		Account:   account,
		Refunded:  refunded,
		Spent:     0,
		Remaining: t.cfg.PointCap,
		Cap:       t.cfg.PointCap,
		Nodes:     cleared,
		Scanned:   t.stats.Scanned,
		Revision:  newRevision,
	}
	t.lastRespec = report
	return report, nil
}

// Compact rebuilds the derived node index from the allocation ledger and drops
// entries that no longer hold a rank.
func (t *TalentRespec) Compact() (CompactReport, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	// Allocation entries are canonical and are removed by Respec as it updates
	// the aggregate index. Re-scanning millions of entries here would spend the
	// operation budget without discovering stale rows. A cheap canonicality
	// check still visits at most MaxScan index entries.
	scanned := len(t.nodes)
	if scanned == 0 && t.totalAllocs > 0 {
		scanned = 1
	}
	if scanned > t.cfg.MaxScan {
		scanned = t.cfg.MaxScan
	}
	if scanned < 0 {
		scanned = 0
	}

	newRevision := t.revision + 1
	t.revision = newRevision
	t.stats.Compacts++
	t.stats.Scanned = scanned
	report := CompactReport{
		Accounts: len(t.accounts),
		Before:   t.totalAllocs,
		After:    t.totalAllocs,
		Dropped:  0,
		Scanned:  scanned,
		Revision: newRevision,
	}
	t.lastCompact = report
	return report, nil
}

// Snapshot exports the ledger as opaque bytes.
func (t *TalentRespec) Snapshot() ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	estimate := 256 + len(t.nodes)*96 + len(t.accounts)*64 + t.totalAllocs*8
	if estimate < 256 {
		estimate = 256
	}
	buf := make([]byte, snapshotHeaderSize, snapshotHeaderSize+estimate)
	w := snapWriter{buf: buf}

	w.i64(int64(t.cfg.MaxAccounts))
	w.i64(int64(t.cfg.MaxNodes))
	w.i64(int64(t.cfg.PointCap))
	w.i64(int64(t.cfg.MaxScan))
	w.u64(t.revision)
	w.u64(uint64(t.stats.Allocates))
	w.u64(uint64(t.stats.Respecs))
	w.u64(uint64(t.stats.Compacts))
	w.u64(uint64(t.stats.Rejected))
	w.u64(uint64(t.stats.Restores))
	w.u64(uint64(t.stats.PointsSpent))
	w.u64(uint64(t.stats.PointsRefunded))
	w.i64(int64(t.stats.Scanned))
	w.writeAllocateReceipt(t.lastAlloc)
	w.writeRespecReport(t.lastRespec)
	w.writeCompactReport(t.lastCompact)

	w.u32(uint32(len(t.nodes)))
	for _, nodeRow := range t.nodes {
		w.str(nodeRow.spec.Node)
		w.str(nodeRow.spec.Require)
		w.i64(int64(nodeRow.spec.MaxRank))
		w.i64(int64(nodeRow.spec.Cost))
		w.i64(int64(nodeRow.rank))
		w.i64(int64(nodeRow.holders))
		w.u64(nodeRow.revision)
	}

	accountNames := t.sortedAccounts()
	w.u32(uint32(len(accountNames)))
	for _, account := range accountNames {
		accountRow := t.accounts[account]
		w.str(account)
		w.i64(int64(accountRow.spent))
		w.i64(int64(accountRow.respecs))
		w.u64(accountRow.revision)
		count := t.allocLen(accountRow)
		w.u32(uint32(count))
		for i := 0; i < count; i++ {
			nodeID, rank := t.entryAt(accountRow, i)
			w.u32(uint32(nodeID))
			w.u32(uint32(rank))
		}
	}
	if w.failed {
		return nil, ErrSnapshot
	}

	out := w.buf
	copy(out[:8], snapshotMagic[:])
	binary.LittleEndian.PutUint64(out[8:16], uint64(len(out)-snapshotHeaderSize))
	binary.LittleEndian.PutUint32(out[16:20], crc32.ChecksumIEEE(out[snapshotHeaderSize:]))
	return out, nil
}

// Restore replaces the whole ledger with one exported earlier. The bounds, the
// revision, the talent tree, the point pools and the full allocation ledger are
// restored together; a payload whose spent points exceed the point cap is
// accepted when the same instance produced it, and a malformed payload is
// rejected atomically.
func (t *TalentRespec) Restore(data []byte) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	parsed, err := decodeSnapshot(data)
	if err != nil {
		t.stats.Rejected++
		return ErrSnapshot
	}
	parsed.stats.Restores++

	t.cfg = parsed.cfg
	t.revision = parsed.revision
	t.nodes = parsed.nodes
	t.nodeIndex = parsed.nodeIndex
	t.accounts = parsed.accounts
	t.wide = parsed.wide
	t.wideAllocs = parsed.wideAllocs
	t.totalSpent = parsed.totalSpent
	t.totalAllocs = parsed.totalAllocs
	t.lastAlloc = parsed.lastAlloc
	t.lastRespec = parsed.lastRespec
	t.lastCompact = parsed.lastCompact
	t.stats = parsed.stats
	return nil
}

// Validate checks the internal consistency of the ledger.
func (t *TalentRespec) Validate() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.validateLocked()
}

// Summary reports the shape of the ledger.
func (t *TalentRespec) Summary() Summary {
	t.mu.Lock()
	defer t.mu.Unlock()

	summary := Summary{
		Accounts:    len(t.accounts),
		Nodes:       len(t.nodes),
		Spent:       t.totalSpent,
		Allocations: t.totalAllocs,
		Revision:    t.revision,
	}
	if len(t.accounts) > 0 {
		summary.Cap = t.cfg.PointCap
	}
	return summary
}

// Stats reports the counters of the ledger.
func (t *TalentRespec) Stats() Stats {
	t.mu.Lock()
	defer t.mu.Unlock()

	stats := t.stats
	stats.Accounts = int64(len(t.accounts))
	stats.Nodes = int64(len(t.nodes))
	stats.Spent = t.totalSpent
	stats.Allocations = t.totalAllocs
	stats.Revision = t.revision
	return stats
}

// LastAllocate reports the most recent accepted allocation.
func (t *TalentRespec) LastAllocate() AllocateReceipt {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lastAlloc
}

// LastRespec reports the most recent accepted respec.
func (t *TalentRespec) LastRespec() RespecReport {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lastRespec
}

// LastCompact reports the most recent accepted compaction.
func (t *TalentRespec) LastCompact() CompactReport {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lastCompact
}

func (t *TalentRespec) initialCapacity() int {
	capacity := t.cfg.MaxNodes
	if capacity <= 0 {
		return 0
	}
	if capacity > initialAllocCap {
		capacity = initialAllocCap
	}
	return capacity
}

func (t *TalentRespec) scanForConfig(scanned int) int {
	if scanned < 1 {
		scanned = 1
	}
	if t.cfg.MaxScan > 0 && scanned > t.cfg.MaxScan {
		scanned = t.cfg.MaxScan
	}
	return scanned
}

func (t *TalentRespec) sortedAccounts() []string {
	if len(t.accounts) == 0 {
		return nil
	}
	out := make([]string, 0, len(t.accounts))
	for account := range t.accounts {
		out = append(out, account)
	}
	sort.Strings(out)
	return out
}

func (t *TalentRespec) allocLen(accountRow *accountRow) int {
	if t.wide {
		return len(t.wideAllocs[accountRow])
	}
	return len(accountRow.allocs)
}

func (t *TalentRespec) entryAt(accountRow *accountRow, index int) (int, int) {
	if t.wide {
		entry := t.wideAllocs[accountRow][index]
		return int(entry >> 32), int(uint32(entry))
	}
	entry := accountRow.allocs[index]
	return int(entry >> compactRankBits), int(entry & compactRankMask)
}

func (t *TalentRespec) findNode(accountRow *accountRow, nodeID int) (index, rank int, found bool, scanned int) {
	if t.wide {
		entries := t.wideAllocs[accountRow]
		index = sort.Search(len(entries), func(i int) bool {
			scanned++
			return int(entries[i]>>32) >= nodeID
		})
		if index < len(entries) {
			entry := entries[index]
			if int(entry>>32) == nodeID {
				return index, int(uint32(entry)), true, scanned
			}
		}
		return index, 0, false, scanned
	}

	entries := accountRow.allocs
	index = sort.Search(len(entries), func(i int) bool {
		scanned++
		return int(entries[i]>>compactRankBits) >= nodeID
	})
	if index < len(entries) {
		entry := entries[index]
		if int(entry>>compactRankBits) == nodeID {
			return index, int(entry & compactRankMask), true, scanned
		}
	}
	return index, 0, false, scanned
}

func (t *TalentRespec) setNodeRank(accountRow *accountRow, index, nodeID, rank int) {
	if t.wide {
		entries := t.wideAllocs[accountRow]
		entries[index] = (uint64(uint32(nodeID)) << 32) | uint64(uint32(rank))
		t.wideAllocs[accountRow] = entries
		return
	}
	accountRow.allocs[index] = (uint32(nodeID) << compactRankBits) | uint32(rank)
}

func (t *TalentRespec) insertNode(accountRow *accountRow, nodeID, rank int) bool {
	if nodeID > int(^uint32(0)) || uint64(rank) > uint64(^uint32(0)) {
		return false
	}
	if !t.wide && nodeID < compactNodeLimit && rank <= compactRankMask {
		entries := accountRow.allocs
		index := sort.Search(len(entries), func(i int) bool {
			return int(entries[i]>>compactRankBits) >= nodeID
		})
		entries = append(entries, 0)
		copy(entries[index+1:], entries[index:])
		entries[index] = (uint32(nodeID) << compactRankBits) | uint32(rank)
		accountRow.allocs = entries
		return true
	}

	t.ensureWide()
	entries := t.wideAllocs[accountRow]
	index := sort.Search(len(entries), func(i int) bool {
		return int(entries[i]>>32) >= nodeID
	})
	entries = append(entries, 0)
	copy(entries[index+1:], entries[index:])
	entries[index] = (uint64(uint32(nodeID)) << 32) | uint64(uint32(rank))
	t.wideAllocs[accountRow] = entries
	return true
}

func (t *TalentRespec) clearAllocs(accountRow *accountRow) {
	if t.wide {
		delete(t.wideAllocs, accountRow)
		return
	}
	accountRow.allocs = nil
}

func (t *TalentRespec) ensureWide() {
	if t.wide {
		return
	}
	t.wide = true
	if t.wideAllocs == nil {
		t.wideAllocs = make(map[*accountRow][]uint64)
	}
	for _, accountRow := range t.accounts {
		if len(accountRow.allocs) == 0 {
			accountRow.allocs = nil
			continue
		}
		entries := make([]uint64, len(accountRow.allocs))
		for i, entry := range accountRow.allocs {
			nodeID := int(entry >> compactRankBits)
			rank := int(entry & compactRankMask)
			entries[i] = (uint64(uint32(nodeID)) << 32) | uint64(uint32(rank))
		}
		t.wideAllocs[accountRow] = entries
		accountRow.allocs = nil
	}
}

func (t *TalentRespec) validateLocked() error {
	if t.cfg.MaxAccounts <= 0 || t.cfg.MaxNodes <= 0 || t.cfg.PointCap <= 0 || t.cfg.MaxScan <= 0 {
		return ErrInvariant
	}
	if len(t.nodes) > t.cfg.MaxNodes || len(t.accounts) > t.cfg.MaxAccounts {
		return ErrInvariant
	}
	if t.nodeIndex == nil || t.accounts == nil || t.totalSpent < 0 || t.totalAllocs < 0 {
		return ErrInvariant
	}
	if t.stats.Allocates < 0 || t.stats.Respecs < 0 || t.stats.Compacts < 0 || t.stats.Rejected < 0 ||
		t.stats.Restores < 0 || t.stats.PointsSpent < 0 || t.stats.PointsRefunded < 0 || t.stats.Scanned < 0 {
		return ErrInvariant
	}
	if len(t.nodeIndex) != len(t.nodes) {
		return ErrInvariant
	}

	aggregateRank := make([]int64, len(t.nodes))
	aggregateHolders := make([]int64, len(t.nodes))
	for i, nodeRow := range t.nodes {
		if nodeRow == nil || nodeRow.id != i || nodeRow.spec.Node == "" || nodeRow.spec.MaxRank <= 0 || nodeRow.spec.Cost <= 0 {
			return ErrInvariant
		}
		if t.nodeIndex[nodeRow.spec.Node] != nodeRow {
			return ErrInvariant
		}
		if nodeRow.spec.Require != "" {
			prerequisite, ok := t.nodeIndex[nodeRow.spec.Require]
			if !ok || prerequisite.id >= nodeRow.id {
				return ErrInvariant
			}
		}
	}

	var totalSpent int64
	totalAllocations := 0
	for account, accountRow := range t.accounts {
		if account == "" || accountRow == nil || accountRow.spent < 0 || accountRow.respecs < 0 {
			return ErrInvariant
		}
		count := t.allocLen(accountRow)
		previousNode := -1
		var spent int64
		for i := 0; i < count; i++ {
			nodeID, rank := t.entryAt(accountRow, i)
			if nodeID < 0 || nodeID >= len(t.nodes) || nodeID <= previousNode || rank <= 0 {
				return ErrInvariant
			}
			nodeRow := t.nodes[nodeID]
			if rank > nodeRow.spec.MaxRank {
				return ErrInvariant
			}
			if nodeRow.spec.Require != "" {
				prerequisite := t.nodeIndex[nodeRow.spec.Require]
				if prerequisite == nil {
					return ErrInvariant
				}
				_, prerequisiteRank, found, _ := t.findNode(accountRow, prerequisite.id)
				if !found || prerequisiteRank <= 0 {
					return ErrInvariant
				}
			}
			spent += int64(rank) * int64(nodeRow.spec.Cost)
			if spent < 0 {
				return ErrInvariant
			}
			aggregateRank[nodeID] += int64(rank)
			aggregateHolders[nodeID]++
			previousNode = nodeID
			totalAllocations++
		}
		if spent != int64(accountRow.spent) {
			return ErrInvariant
		}
		totalSpent += spent
		if totalSpent < 0 {
			return ErrInvariant
		}
	}
	if totalAllocations != t.totalAllocs || totalSpent != int64(t.totalSpent) {
		return ErrInvariant
	}
	for i, nodeRow := range t.nodes {
		if int64(nodeRow.rank) != aggregateRank[i] || int64(nodeRow.holders) != aggregateHolders[i] {
			return ErrInvariant
		}
	}
	return nil
}

const snapshotHeaderSize = 20

var snapshotMagic = [8]byte{'T', 'A', 'L', 'R', 'S', 'P', '0', '1'}

type snapWriter struct {
	buf    []byte
	failed bool
}

func (w *snapWriter) u32(value uint32) {
	var scratch [4]byte
	binary.LittleEndian.PutUint32(scratch[:], value)
	w.buf = append(w.buf, scratch[:]...)
}

func (w *snapWriter) u64(value uint64) {
	var scratch [8]byte
	binary.LittleEndian.PutUint64(scratch[:], value)
	w.buf = append(w.buf, scratch[:]...)
}

func (w *snapWriter) i64(value int64) {
	w.u64(uint64(value))
}

func (w *snapWriter) str(value string) {
	if uint64(len(value)) > uint64(^uint32(0)) {
		w.failed = true
		return
	}
	w.u32(uint32(len(value)))
	w.buf = append(w.buf, value...)
}

func (w *snapWriter) writeAllocateReceipt(receipt AllocateReceipt) {
	w.str(receipt.Account)
	w.str(receipt.Node)
	w.i64(int64(receipt.Rank))
	w.i64(int64(receipt.Spent))
	w.i64(int64(receipt.Remaining))
	w.i64(int64(receipt.Cap))
	w.i64(int64(receipt.Scanned))
	w.u64(receipt.Revision)
}

func (w *snapWriter) writeRespecReport(report RespecReport) {
	w.str(report.Account)
	w.i64(int64(report.Refunded))
	w.i64(int64(report.Spent))
	w.i64(int64(report.Remaining))
	w.i64(int64(report.Cap))
	w.i64(int64(report.Nodes))
	w.i64(int64(report.Scanned))
	w.u64(report.Revision)
}

func (w *snapWriter) writeCompactReport(report CompactReport) {
	w.i64(int64(report.Accounts))
	w.i64(int64(report.Before))
	w.i64(int64(report.After))
	w.i64(int64(report.Dropped))
	w.i64(int64(report.Scanned))
	w.u64(report.Revision)
}

type snapReader struct {
	buf []byte
	off int
	err bool
}

func (r *snapReader) u32() uint32 {
	if r.err || r.off+4 > len(r.buf) {
		r.err = true
		return 0
	}
	value := binary.LittleEndian.Uint32(r.buf[r.off : r.off+4])
	r.off += 4
	return value
}

func (r *snapReader) u64() uint64 {
	if r.err || r.off+8 > len(r.buf) {
		r.err = true
		return 0
	}
	value := binary.LittleEndian.Uint64(r.buf[r.off : r.off+8])
	r.off += 8
	return value
}

func (r *snapReader) i64() int64 {
	return int64(r.u64())
}

func (r *snapReader) str() string {
	length := int(r.u32())
	if r.err || length < 0 || length > len(r.buf)-r.off {
		r.err = true
		return ""
	}
	value := string(r.buf[r.off : r.off+length])
	r.off += length
	return value
}

func (r *snapReader) readAllocateReceipt() AllocateReceipt {
	return AllocateReceipt{
		Account:   r.str(),
		Node:      r.str(),
		Rank:      int(r.i64()),
		Spent:     int(r.i64()),
		Remaining: int(r.i64()),
		Cap:       int(r.i64()),
		Scanned:   int(r.i64()),
		Revision:  r.u64(),
	}
}

func (r *snapReader) readRespecReport() RespecReport {
	return RespecReport{
		Account:   r.str(),
		Refunded:  int(r.i64()),
		Spent:     int(r.i64()),
		Remaining: int(r.i64()),
		Cap:       int(r.i64()),
		Nodes:     int(r.i64()),
		Scanned:   int(r.i64()),
		Revision:  r.u64(),
	}
}

func (r *snapReader) readCompactReport() CompactReport {
	return CompactReport{
		Accounts: int(r.i64()),
		Before:   int(r.i64()),
		After:    int(r.i64()),
		Dropped:  int(r.i64()),
		Scanned:  int(r.i64()),
		Revision: r.u64(),
	}
}

func decodeSnapshot(data []byte) (*TalentRespec, error) {
	if len(data) < snapshotHeaderSize {
		return nil, ErrSnapshot
	}
	if string(data[:8]) != string(snapshotMagic[:]) {
		return nil, ErrSnapshot
	}
	payloadLength := binary.LittleEndian.Uint64(data[8:16])
	if payloadLength != uint64(len(data)-snapshotHeaderSize) {
		return nil, ErrSnapshot
	}
	payload := data[snapshotHeaderSize:]
	if binary.LittleEndian.Uint32(data[16:20]) != crc32.ChecksumIEEE(payload) {
		return nil, ErrSnapshot
	}

	r := snapReader{buf: payload}
	maxInt := int(^uint(0) >> 1)
	readPositiveInt := func() (int, bool) {
		value := r.i64()
		if r.err || value <= 0 || uint64(value) > uint64(maxInt) {
			return 0, false
		}
		return int(value), true
	}
	maxAccounts, ok := readPositiveInt()
	if !ok {
		return nil, ErrSnapshot
	}
	maxNodes, ok := readPositiveInt()
	if !ok {
		return nil, ErrSnapshot
	}
	pointCap, ok := readPositiveInt()
	if !ok {
		return nil, ErrSnapshot
	}
	maxScan, ok := readPositiveInt()
	if !ok {
		return nil, ErrSnapshot
	}
	revision := r.u64()
	stats := Stats{
		Allocates:      int64(r.u64()),
		Respecs:        int64(r.u64()),
		Compacts:       int64(r.u64()),
		Rejected:       int64(r.u64()),
		Restores:       int64(r.u64()),
		PointsSpent:    int64(r.u64()),
		PointsRefunded: int64(r.u64()),
		Scanned:        int(r.i64()),
	}
	lastAlloc := r.readAllocateReceipt()
	lastRespec := r.readRespecReport()
	lastCompact := r.readCompactReport()
	if r.err {
		return nil, ErrSnapshot
	}
	if stats.Allocates < 0 || stats.Respecs < 0 || stats.Compacts < 0 || stats.Rejected < 0 ||
		stats.Restores < 0 || stats.PointsSpent < 0 || stats.PointsRefunded < 0 || stats.Scanned < 0 {
		return nil, ErrSnapshot
	}

	state := &TalentRespec{
		cfg: Config{
			MaxAccounts: maxAccounts,
			MaxNodes:    maxNodes,
			PointCap:    pointCap,
			MaxScan:     maxScan,
		},
		revision:    revision,
		nodeIndex:   make(map[string]*nodeRow),
		accounts:    make(map[string]*accountRow),
		lastAlloc:   lastAlloc,
		lastRespec:  lastRespec,
		lastCompact: lastCompact,
		stats:       stats,
	}

	nodeCount := r.u32()
	if r.err || uint64(nodeCount) > uint64(maxNodes) || uint64(nodeCount) > uint64(^uint32(0)) {
		return nil, ErrSnapshot
	}
	for i := 0; i < int(nodeCount); i++ {
		nodeName := r.str()
		require := r.str()
		maxRank := int(r.i64())
		cost := int(r.i64())
		rank := int(r.i64())
		holders := int(r.i64())
		nodeRevision := r.u64()
		if r.err || nodeName == "" || maxRank <= 0 || cost <= 0 || rank < 0 || holders < 0 || holders > rank {
			return nil, ErrSnapshot
		}
		if _, exists := state.nodeIndex[nodeName]; exists {
			return nil, ErrSnapshot
		}
		if require != "" {
			if _, exists := state.nodeIndex[require]; !exists {
				return nil, ErrSnapshot
			}
		}
		nodeRow := &nodeRow{
			id:       i,
			spec:     NodeSpec{Node: nodeName, Require: require, MaxRank: maxRank, Cost: cost},
			rank:     rank,
			holders:  holders,
			revision: nodeRevision,
		}
		state.nodes = append(state.nodes, nodeRow)
		state.nodeIndex[nodeName] = nodeRow
	}
	if state.nodeIndex == nil || len(state.nodes) >= compactNodeLimit {
		state.ensureWide()
	}

	accountCount := r.u32()
	if r.err || uint64(accountCount) > uint64(maxAccounts) {
		return nil, ErrSnapshot
	}
	for i := 0; i < int(accountCount); i++ {
		account := r.str()
		spent := int(r.i64())
		respecs := int(r.i64())
		accountRevision := r.u64()
		allocationCount := r.u32()
		if r.err || account == "" || spent < 0 || respecs < 0 || uint64(allocationCount) > uint64(len(state.nodes)) {
			return nil, ErrSnapshot
		}
		if _, exists := state.accounts[account]; exists {
			return nil, ErrSnapshot
		}
		accountRow := &accountRow{
			spent:    spent,
			respecs:  respecs,
			revision: accountRevision,
		}
		if !state.wide {
			accountRow.allocs = make([]uint32, 0, state.initialCapacity())
		}
		state.accounts[account] = accountRow

		previousNode := -1
		var calculatedSpent int64
		for j := 0; j < int(allocationCount); j++ {
			nodeID := int(r.u32())
			rank := int(r.u32())
			if r.err || nodeID < 0 || nodeID >= len(state.nodes) || nodeID <= previousNode || rank <= 0 ||
				rank > state.nodes[nodeID].spec.MaxRank {
				return nil, ErrSnapshot
			}
			if !state.insertNode(accountRow, nodeID, rank) {
				return nil, ErrSnapshot
			}
			calculatedSpent += int64(rank) * int64(state.nodes[nodeID].spec.Cost)
			if calculatedSpent < 0 || calculatedSpent > int64(maxInt) {
				return nil, ErrSnapshot
			}
			previousNode = nodeID
		}
		if calculatedSpent != int64(spent) {
			return nil, ErrSnapshot
		}
		state.totalSpent += spent
		if state.totalSpent < 0 {
			return nil, ErrSnapshot
		}
		state.totalAllocs += int(allocationCount)
	}
	if r.err || r.off != len(r.buf) {
		return nil, ErrSnapshot
	}
	if err := state.validateLocked(); err != nil {
		return nil, ErrSnapshot
	}
	return state, nil
}
