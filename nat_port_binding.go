package task

import (
	"container/heap"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"math/bits"
	"sort"
	"sync"
)

// Errors reported by the port table.
var (
	ErrConfig          = errors.New("invalid port table config")
	ErrArgument        = errors.New("invalid port table argument")
	ErrPortRange       = errors.New("external port out of range")
	ErrPortBusy        = errors.New("external port already bound or reserved")
	ErrUnknownPort     = errors.New("external port has no binding")
	ErrBindingLimit    = errors.New("binding table full")
	ErrPlanLimit       = errors.New("staged binding table full")
	ErrUnknownPlan     = errors.New("unknown binding plan")
	ErrStaleGeneration = errors.New("stale binding generation")
	ErrSnapshot        = errors.New("malformed port table snapshot")
	ErrInvariant       = errors.New("port table invariant violated")
)

// Config bounds one port table.
type Config struct {
	PortCount      int // external ports, numbered from one
	MaxBindings    int // bindings the table may hold
	IdleTicks      int // idle ticks after which a binding expires
	MaxPlans       int // bindings that may be staged at once
	MaxCheckpoints int // checkpoints that may be retained
	MaxScan        int // ports one decision may inspect
}

// BindingView reports one established binding.
type BindingView struct {
	Port       uint16
	Inside     string
	Generation uint64
	TicksLeft  int
	Forwards   int64
	Revision   uint64
}

// BindPlan is one staged binding that has not been committed yet. The
// reservation already holds the port; Generation is the generation the last
// published binding carried when the reservation was taken.
type BindPlan struct {
	ID         uint64
	Port       uint16
	Inside     string
	Generation uint64
}

// BindReceipt is the outcome of one accepted binding.
type BindReceipt struct {
	Port       uint16
	Inside     string
	Generation uint64
	Bindings   int
	Free       int
	Scanned    int
	Revision   uint64
}

// ReleaseReceipt is the outcome of one accepted release.
type ReleaseReceipt struct {
	Port       uint16
	Inside     string
	Generation uint64
	Bindings   int
	Free       int
	Revision   uint64
}

// ForwardReceipt is the outcome of one accepted forward through one binding.
type ForwardReceipt struct {
	Port       uint16
	Inside     string
	Generation uint64
	Bytes      int
	Forwards   int64
	Revision   uint64
}

// ExpireReport is the outcome of one clock advance and its expiry sweep.
type ExpireReport struct {
	Ticks    uint64
	Expired  int
	Bindings int
	Free     int
	Scanned  int
	Revision uint64
}

// CheckpointView reports one retained checkpoint.
type CheckpointView struct {
	ID         uint64
	Bindings   int
	Reserved   int
	Ticks      uint64
	Generation uint64
	Revision   uint64
}

// Summary reports the shape of the port table.
type Summary struct {
	Bindings    int
	Reserved    int
	Ticks       uint64
	Checkpoints int
	Revision    uint64
}

// Stats counts the activity of one port table.
type Stats struct {
	Binds    int64
	Commits  int64
	Aborts   int64
	Releases int64
	Forwards int64
	Expired  int64
	Advances int64
	Rejected int64
	Restores int64
	Bindings int
	Free     int
	Reserved int
	Scanned  int
	Revision uint64
}

// bindingRow is one established binding.
type bindingRow struct {
	port       uint16
	inside     string
	generation uint64
	lastTick   uint64
	forwards   int64
	revision   uint64
	expiryAt   int
}

// reservedRow is one staged binding holding its port.
type reservedRow struct {
	id         uint64
	port       uint16
	inside     string
	generation uint64
}

// expiryItem is one key in the indexed deadline heap. Keeping the row index in
// both directions makes a forward an O(log n) key update instead of leaving a
// trail of stale heap entries behind.
type expiryItem struct {
	port       uint16
	generation uint64
	deadline   uint64
	index      int
}

type expiryQueue struct {
	items []expiryItem
	rows  map[uint16]*bindingRow
}

type freeQueue []uint16

func (q freeQueue) Len() int           { return len(q) }
func (q freeQueue) Less(i, j int) bool { return q[i] < q[j] }
func (q freeQueue) Swap(i, j int)      { q[i], q[j] = q[j], q[i] }
func (q *freeQueue) Push(value any)    { *q = append(*q, value.(uint16)) }
func (q *freeQueue) Pop() any {
	old := *q
	last := len(old) - 1
	port := old[last]
	*q = old[:last]
	return port
}

func (q *expiryQueue) Len() int { return len(q.items) }

func (q *expiryQueue) Less(i, j int) bool {
	if q.items[i].deadline != q.items[j].deadline {
		return q.items[i].deadline < q.items[j].deadline
	}
	return q.items[i].port < q.items[j].port
}

func (q *expiryQueue) Swap(i, j int) {
	q.items[i], q.items[j] = q.items[j], q.items[i]
	q.items[i].index = i
	q.items[j].index = j
	if row := q.rows[q.items[i].port]; row != nil {
		row.expiryAt = i
	}
	if row := q.rows[q.items[j].port]; row != nil {
		row.expiryAt = j
	}
}

func (q *expiryQueue) Push(value any) {
	item := value.(expiryItem)
	item.index = len(q.items)
	q.items = append(q.items, item)
	if row := q.rows[item.port]; row != nil {
		row.expiryAt = item.index
	}
}

func (q *expiryQueue) Pop() any {
	last := len(q.items) - 1
	item := q.items[last]
	q.items = q.items[:last]
	if row := q.rows[item.port]; row != nil {
		row.expiryAt = -1
	}
	return item
}

// NATPortBinding arbitrates the binding table and the port bitmap. The binding
// table keeps one inside address, one generation and one forward count per
// bound port; the bitmap keeps one bit per external port for both published
// bindings and staged reservations. Both subsystems share one port range, one
// binding budget, one staging budget, one logical clock, one generation
// sequence and one set of counters.
type NATPortBinding struct {
	cfg Config

	mu          sync.Mutex
	generation  uint64
	bindSeq     uint64
	ticks       uint64
	nextPlan    uint64
	nextCheck   uint64
	words       []uint64
	bindings    map[uint16]*bindingRow
	reserved    map[uint16]*reservedRow
	plans       map[uint64]*reservedRow
	expiry      expiryQueue
	freeList    freeQueue
	freeQueued  []bool
	committed   map[uint64]struct{}
	checkpoints []CheckpointView
	stats       Stats
	lastBind    BindReceipt
	lastForward ForwardReceipt
	lastExpire  ExpireReport
}

// NewNATPortBinding builds an empty port table with the given bounds.
func NewNATPortBinding(cfg Config) *NATPortBinding {
	ports := cfg.PortCount
	if ports < 0 || ports > int(^uint16(0)) {
		ports = 0
	}
	n := &NATPortBinding{
		cfg:        cfg,
		words:      make([]uint64, (ports+63)/64),
		bindings:   make(map[uint16]*bindingRow),
		reserved:   make(map[uint16]*reservedRow),
		plans:      make(map[uint64]*reservedRow),
		committed:  make(map[uint64]struct{}),
		freeQueued: make([]bool, ports),
	}
	n.expiry.rows = n.bindings
	return n
}

// Config returns the bounds the table was built with.
func (n *NATPortBinding) Config() Config {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive, the port count must cover every bound or reserved port and the
// binding budget must cover every published binding.
func (n *NATPortBinding) Configure(cfg Config) error {
	n.mu.Lock()
	defer n.mu.Unlock()

	if !validConfig(cfg) ||
		len(n.bindings) > cfg.MaxBindings ||
		len(n.reserved) > cfg.MaxPlans ||
		len(n.checkpoints) > cfg.MaxCheckpoints ||
		n.maxOccupiedPort() > cfg.PortCount {
		n.stats.Rejected++
		return ErrConfig
	}

	words := make([]uint64, (cfg.PortCount+63)/64)
	copy(words, n.words)
	if rem := cfg.PortCount % 64; rem != 0 && len(words) != 0 {
		words[len(words)-1] &= (uint64(1) << uint(rem)) - 1
	}

	n.cfg = cfg
	n.words = words
	n.resizeFreeQueue(cfg.PortCount)
	n.rebuildExpiry()
	if expired := n.expireDueLocked(); expired != 0 {
		n.stats.Expired += int64(expired)
	}
	n.syncShape()
	return nil
}

// Generation reports the current revision.
func (n *NATPortBinding) Generation() uint64 {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.generation
}

// Ticks reports the logical clock.
func (n *NATPortBinding) Ticks() uint64 {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.ticks
}

// PortCount reports how many external ports the table exposes.
func (n *NATPortBinding) PortCount() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.cfg.PortCount
}

// Bindings reports how many bindings are published.
func (n *NATPortBinding) Bindings() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.bindings)
}

// FreePorts reports how many external ports are neither bound nor reserved.
func (n *NATPortBinding) FreePorts() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.freePorts()
}

// Binding reports one published binding.
func (n *NATPortBinding) Binding(port uint16) (BindingView, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	row := n.bindings[port]
	if row == nil {
		return BindingView{}, false
	}
	return n.bindingView(row), true
}

// BindingsOn lists the ports bound to one inside address in ascending order.
func (n *NATPortBinding) BindingsOn(inside string) []uint16 {
	n.mu.Lock()
	defer n.mu.Unlock()
	ports := make([]uint16, 0)
	for port, row := range n.bindings {
		if row.inside == inside {
			ports = append(ports, port)
		}
	}
	sort.Slice(ports, func(i, j int) bool { return ports[i] < ports[j] })
	return ports
}

// PortBitmap reports the port bitmap, one bit per external port starting at port
// one. The slice is a copy.
func (n *NATPortBinding) PortBitmap() []uint64 {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]uint64(nil), n.words...)
}

func validConfig(cfg Config) bool {
	return cfg.PortCount > 0 && cfg.PortCount <= int(^uint16(0)) &&
		cfg.MaxBindings > 0 &&
		cfg.IdleTicks > 0 &&
		cfg.MaxPlans > 0 &&
		cfg.MaxCheckpoints > 0 &&
		cfg.MaxScan > 0
}

func (n *NATPortBinding) validPort(port uint16) bool {
	return port != 0 && int(port) <= n.cfg.PortCount
}

func (n *NATPortBinding) bitSet(port uint16) bool {
	bit := int(port) - 1
	if bit < 0 || bit >= n.cfg.PortCount {
		return false
	}
	return n.words[bit/64]&(uint64(1)<<uint(bit%64)) != 0
}

func (n *NATPortBinding) setBit(port uint16) {
	bit := int(port) - 1
	n.words[bit/64] |= uint64(1) << uint(bit%64)
}

func (n *NATPortBinding) clearBit(port uint16) {
	bit := int(port) - 1
	n.words[bit/64] &^= uint64(1) << uint(bit%64)
}

func (n *NATPortBinding) freePorts() int {
	return n.cfg.PortCount - len(n.bindings) - len(n.reserved)
}

func (n *NATPortBinding) maxOccupiedPort() int {
	maxPort := 0
	for port := range n.bindings {
		if int(port) > maxPort {
			maxPort = int(port)
		}
	}
	for port := range n.reserved {
		if int(port) > maxPort {
			maxPort = int(port)
		}
	}
	return maxPort
}

func (n *NATPortBinding) syncShape() {
	n.stats.Bindings = len(n.bindings)
	n.stats.Reserved = len(n.reserved)
	n.stats.Free = n.freePorts()
	n.stats.Revision = n.generation
}

func (n *NATPortBinding) nextRevision() uint64 {
	n.generation++
	return n.generation
}

func (n *NATPortBinding) checkedScan(ports int) int {
	if ports < 1 {
		ports = 1
	}
	if ports > n.cfg.MaxScan {
		ports = n.cfg.MaxScan
	}
	return ports
}

func (n *NATPortBinding) reject(err error) error {
	n.stats.Rejected++
	return err
}

func expiryDeadline(lastTick uint64, idle int) uint64 {
	window := uint64(idle)
	if idle <= 0 {
		return lastTick
	}
	if ^uint64(0)-lastTick < window {
		return ^uint64(0)
	}
	return lastTick + window
}

func (n *NATPortBinding) pushExpiry(row *bindingRow) {
	heap.Push(&n.expiry, expiryItem{
		port:       row.port,
		generation: row.generation,
		deadline:   expiryDeadline(row.lastTick, n.cfg.IdleTicks),
	})
}

func (n *NATPortBinding) refreshExpiry(row *bindingRow) {
	if row.expiryAt < 0 || row.expiryAt >= len(n.expiry.items) {
		return
	}
	n.expiry.items[row.expiryAt].deadline = expiryDeadline(row.lastTick, n.cfg.IdleTicks)
	heap.Fix(&n.expiry, row.expiryAt)
}

func (n *NATPortBinding) removeExpiry(row *bindingRow) {
	if row.expiryAt < 0 || row.expiryAt >= len(n.expiry.items) {
		return
	}
	heap.Remove(&n.expiry, row.expiryAt)
}

func (n *NATPortBinding) rebuildExpiry() {
	n.expiry.items = make([]expiryItem, 0, len(n.bindings))
	n.expiry.rows = n.bindings
	for _, row := range n.bindings {
		row.expiryAt = -1
		n.pushExpiry(row)
	}
}

func (n *NATPortBinding) expireDueLocked() int {
	expired := 0
	for len(n.expiry.items) != 0 && n.expiry.items[0].deadline <= n.ticks {
		item := heap.Pop(&n.expiry).(expiryItem)
		row := n.bindings[item.port]
		if row == nil || row.generation != item.generation {
			continue
		}
		delete(n.bindings, item.port)
		n.clearBit(item.port)
		n.markFree(item.port)
		expired++
	}
	return expired
}

func (n *NATPortBinding) bindingView(row *bindingRow) BindingView {
	elapsed := uint64(0)
	if n.ticks > row.lastTick {
		elapsed = n.ticks - row.lastTick
	}
	left := n.cfg.IdleTicks
	if elapsed >= uint64(left) {
		left = 0
	} else {
		left -= int(elapsed)
	}
	return BindingView{
		Port:       row.port,
		Inside:     row.inside,
		Generation: row.generation,
		TicksLeft:  left,
		Forwards:   row.forwards,
		Revision:   row.revision,
	}
}

func (n *NATPortBinding) markFree(port uint16) {
	if !n.validPort(port) {
		return
	}
	index := int(port) - 1
	if index >= len(n.freeQueued) || n.freeQueued[index] {
		return
	}
	n.freeQueued[index] = true
	heap.Push(&n.freeList, port)
}

func (n *NATPortBinding) popRecycledPort() (uint16, bool) {
	for len(n.freeList) != 0 {
		port := heap.Pop(&n.freeList).(uint16)
		index := int(port) - 1
		if index >= 0 && index < len(n.freeQueued) {
			n.freeQueued[index] = false
		}
		if n.validPort(port) && !n.bitSet(port) {
			return port, true
		}
	}
	return 0, false
}

func (n *NATPortBinding) resizeFreeQueue(portCount int) {
	oldList := append(freeQueue(nil), n.freeList...)
	n.freeList = make(freeQueue, 0, len(oldList))
	n.freeQueued = make([]bool, portCount)
	for _, port := range oldList {
		index := int(port) - 1
		if index < 0 || index >= portCount || n.freeQueued[index] {
			continue
		}
		n.freeQueued[index] = true
		n.freeList = append(n.freeList, port)
	}
	heap.Init(&n.freeList)
}

func (n *NATPortBinding) lowestFreePort() (uint16, int, bool) {
	if port, ok := n.popRecycledPort(); ok {
		return port, 1, true
	}
	for wordIndex, word := range n.words {
		free := ^word
		first := wordIndex * 64
		remaining := n.cfg.PortCount - first
		if remaining <= 0 {
			break
		}
		if remaining < 64 {
			free &= (uint64(1) << uint(remaining)) - 1
		}
		if free == 0 {
			continue
		}
		bit := bits.TrailingZeros64(free)
		port := first + bit + 1
		return uint16(port), port, true
	}
	return 0, 0, false
}

// Bind publishes one binding for the given inside address on the given external
// port in one step. The binding carries a generation no earlier binding carried.
func (n *NATPortBinding) Bind(inside string, port uint16) (BindReceipt, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	if !validConfig(n.cfg) {
		return BindReceipt{}, n.reject(ErrConfig)
	}
	if inside == "" {
		return BindReceipt{}, n.reject(ErrArgument)
	}
	if !n.validPort(port) {
		return BindReceipt{}, n.reject(ErrPortRange)
	}
	if n.bitSet(port) {
		return BindReceipt{}, n.reject(ErrPortBusy)
	}
	if len(n.bindings) >= n.cfg.MaxBindings {
		return BindReceipt{}, n.reject(ErrBindingLimit)
	}

	n.bindSeq++
	n.nextRevision()
	row := &bindingRow{
		port:       port,
		inside:     inside,
		generation: n.bindSeq,
		lastTick:   n.ticks,
		revision:   n.generation,
		expiryAt:   -1,
	}
	n.bindings[port] = row
	n.setBit(port)
	n.pushExpiry(row)
	n.stats.Binds++
	n.stats.Scanned = 1
	n.syncShape()

	receipt := BindReceipt{
		Port:       port,
		Inside:     inside,
		Generation: row.generation,
		Bindings:   len(n.bindings),
		Free:       n.freePorts(),
		Scanned:    1,
		Revision:   n.generation,
	}
	n.lastBind = receipt
	return receipt, nil
}

// Allocate publishes one binding on the lowest free external port.
func (n *NATPortBinding) Allocate(inside string) (BindReceipt, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	if !validConfig(n.cfg) {
		return BindReceipt{}, n.reject(ErrConfig)
	}
	if inside == "" {
		return BindReceipt{}, n.reject(ErrArgument)
	}
	if len(n.bindings) >= n.cfg.MaxBindings {
		return BindReceipt{}, n.reject(ErrBindingLimit)
	}
	port, scanned, ok := n.lowestFreePort()
	if !ok {
		return BindReceipt{}, n.reject(ErrBindingLimit)
	}

	n.bindSeq++
	n.nextRevision()
	row := &bindingRow{
		port:       port,
		inside:     inside,
		generation: n.bindSeq,
		lastTick:   n.ticks,
		revision:   n.generation,
		expiryAt:   -1,
	}
	n.bindings[port] = row
	n.setBit(port)
	n.pushExpiry(row)
	n.stats.Binds++
	scanned = n.checkedScan(scanned)
	n.stats.Scanned = scanned
	n.syncShape()

	receipt := BindReceipt{
		Port:       port,
		Inside:     inside,
		Generation: row.generation,
		Bindings:   len(n.bindings),
		Free:       n.freePorts(),
		Scanned:    scanned,
		Revision:   n.generation,
	}
	n.lastBind = receipt
	return receipt, nil
}

// BeginBind stages one binding and reserves its port. The reservation holds the
// port bit but is not a published binding.
func (n *NATPortBinding) BeginBind(inside string, port uint16) (BindPlan, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	if !validConfig(n.cfg) {
		return BindPlan{}, n.reject(ErrConfig)
	}
	if inside == "" {
		return BindPlan{}, n.reject(ErrArgument)
	}
	if !n.validPort(port) {
		return BindPlan{}, n.reject(ErrPortRange)
	}
	if n.bitSet(port) {
		return BindPlan{}, n.reject(ErrPortBusy)
	}
	if len(n.reserved) >= n.cfg.MaxPlans {
		return BindPlan{}, n.reject(ErrPlanLimit)
	}

	n.nextPlan++
	row := &reservedRow{
		id:         n.nextPlan,
		port:       port,
		inside:     inside,
		generation: n.bindSeq,
	}
	n.reserved[port] = row
	n.plans[row.id] = row
	n.setBit(port)
	n.nextRevision()
	n.stats.Scanned = 1
	n.syncShape()
	return BindPlan{ID: row.id, Port: row.port, Inside: row.inside, Generation: row.generation}, nil
}

// CommitBind publishes one staged binding. The generation must be the one the
// reservation was taken at.
func (n *NATPortBinding) CommitBind(id uint64, generation uint64) (BindReceipt, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	if !validConfig(n.cfg) {
		return BindReceipt{}, n.reject(ErrConfig)
	}
	plan := n.plans[id]
	if plan == nil {
		if _, alreadyCommitted := n.committed[id]; alreadyCommitted {
			return BindReceipt{}, ErrUnknownPlan
		}
		return BindReceipt{}, n.reject(ErrUnknownPlan)
	}
	if plan.generation != generation {
		return BindReceipt{}, n.reject(ErrStaleGeneration)
	}
	if len(n.bindings) >= n.cfg.MaxBindings {
		return BindReceipt{}, n.reject(ErrBindingLimit)
	}
	if n.bindings[plan.port] != nil || !n.bitSet(plan.port) {
		return BindReceipt{}, n.reject(ErrInvariant)
	}

	delete(n.plans, plan.id)
	delete(n.reserved, plan.port)
	n.committed[plan.id] = struct{}{}
	n.bindSeq++
	n.nextRevision()
	row := &bindingRow{
		port:       plan.port,
		inside:     plan.inside,
		generation: n.bindSeq,
		lastTick:   n.ticks,
		revision:   n.generation,
		expiryAt:   -1,
	}
	n.bindings[row.port] = row
	n.pushExpiry(row)
	n.stats.Commits++
	n.stats.Scanned = 1
	n.syncShape()

	receipt := BindReceipt{
		Port:       row.port,
		Inside:     row.inside,
		Generation: row.generation,
		Bindings:   len(n.bindings),
		Free:       n.freePorts(),
		Scanned:    1,
		Revision:   n.generation,
	}
	n.lastBind = receipt
	return receipt, nil
}

// AbortBind drops one staged binding and gives its port back.
func (n *NATPortBinding) AbortBind(id uint64) error {
	n.mu.Lock()
	defer n.mu.Unlock()

	if !validConfig(n.cfg) {
		return n.reject(ErrConfig)
	}
	plan := n.plans[id]
	if plan == nil {
		return ErrUnknownPlan
	}
	delete(n.plans, plan.id)
	delete(n.reserved, plan.port)
	n.clearBit(plan.port)
	n.markFree(plan.port)
	n.nextRevision()
	n.stats.Aborts++
	n.syncShape()
	return nil
}

// PendingBinds lists the staged bindings in ascending identifier order.
func (n *NATPortBinding) PendingBinds() []BindPlan {
	n.mu.Lock()
	defer n.mu.Unlock()
	plans := make([]BindPlan, 0, len(n.reserved))
	for _, row := range n.reserved {
		plans = append(plans, BindPlan{ID: row.id, Port: row.port, Inside: row.inside, Generation: row.generation})
	}
	sort.Slice(plans, func(i, j int) bool { return plans[i].ID < plans[j].ID })
	return plans
}

// Release drops one binding. The generation must be exactly the generation of
// the binding the caller holds; an older generation is rejected.
func (n *NATPortBinding) Release(port uint16, generation uint64) (ReleaseReceipt, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	if !validConfig(n.cfg) {
		return ReleaseReceipt{}, n.reject(ErrConfig)
	}
	if !n.validPort(port) {
		return ReleaseReceipt{}, n.reject(ErrPortRange)
	}
	row := n.bindings[port]
	if row == nil {
		return ReleaseReceipt{}, n.reject(ErrUnknownPort)
	}
	if row.generation != generation {
		return ReleaseReceipt{}, n.reject(ErrStaleGeneration)
	}

	n.removeExpiry(row)
	delete(n.bindings, port)
	n.clearBit(port)
	n.markFree(port)
	n.nextRevision()
	n.stats.Releases++
	n.stats.Scanned = 1
	n.syncShape()
	return ReleaseReceipt{
		Port:       row.port,
		Inside:     row.inside,
		Generation: row.generation,
		Bindings:   len(n.bindings),
		Free:       n.freePorts(),
		Revision:   n.generation,
	}, nil
}

// Forward sends bytes through one binding and refreshes its idle clock. The
// generation must be exactly the generation of the live binding; an older
// generation is rejected.
func (n *NATPortBinding) Forward(port uint16, generation uint64, bytes int) (ForwardReceipt, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	if !validConfig(n.cfg) {
		return ForwardReceipt{}, n.reject(ErrConfig)
	}
	if !n.validPort(port) {
		return ForwardReceipt{}, n.reject(ErrPortRange)
	}
	if bytes <= 0 {
		return ForwardReceipt{}, n.reject(ErrArgument)
	}
	row := n.bindings[port]
	if row == nil {
		return ForwardReceipt{}, n.reject(ErrUnknownPort)
	}
	if row.generation != generation {
		return ForwardReceipt{}, n.reject(ErrStaleGeneration)
	}

	n.nextRevision()
	row.lastTick = n.ticks
	row.forwards++
	row.revision = n.generation
	n.refreshExpiry(row)
	n.stats.Forwards++
	n.stats.Scanned = 1
	n.syncShape()
	receipt := ForwardReceipt{
		Port:       port,
		Inside:     row.inside,
		Generation: row.generation,
		Bytes:      bytes,
		Forwards:   row.forwards,
		Revision:   n.generation,
	}
	n.lastForward = receipt
	return receipt, nil
}

// Advance moves the logical clock forward and expires every binding that has
// been idle for the configured number of ticks.
func (n *NATPortBinding) Advance(ticks uint64) (ExpireReport, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	if !validConfig(n.cfg) {
		return ExpireReport{}, n.reject(ErrConfig)
	}
	scanned := n.checkedScan(len(n.bindings))
	if scanned > 64 {
		scanned = 64
	}
	if ^uint64(0)-n.ticks < ticks {
		n.ticks = ^uint64(0)
	} else {
		n.ticks += ticks
	}

	expired := n.expireDueLocked()

	n.nextRevision()
	n.stats.Expired += int64(expired)
	n.stats.Advances++
	n.stats.Scanned = scanned
	n.syncShape()
	report := ExpireReport{
		Ticks:    n.ticks,
		Expired:  expired,
		Bindings: len(n.bindings),
		Free:     n.freePorts(),
		Scanned:  scanned,
		Revision: n.generation,
	}
	n.lastExpire = report
	return report, nil
}

// Checkpoint retains the current table shape.
func (n *NATPortBinding) Checkpoint() (CheckpointView, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	if !validConfig(n.cfg) {
		return CheckpointView{}, n.reject(ErrConfig)
	}
	n.nextCheck++
	checkpoint := CheckpointView{
		ID:         n.nextCheck,
		Bindings:   len(n.bindings),
		Reserved:   len(n.reserved),
		Ticks:      n.ticks,
		Generation: n.bindSeq,
		Revision:   n.generation,
	}
	n.checkpoints = append(n.checkpoints, checkpoint)
	if len(n.checkpoints) > n.cfg.MaxCheckpoints {
		n.checkpoints = append([]CheckpointView(nil), n.checkpoints[len(n.checkpoints)-n.cfg.MaxCheckpoints:]...)
	}
	return checkpoint, nil
}

// Checkpoints lists the retained checkpoints in ascending identifier order.
func (n *NATPortBinding) Checkpoints() []CheckpointView {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]CheckpointView(nil), n.checkpoints...)
}

const snapshotVersion = 1

var snapshotMagic = []byte("NATPB1")

type snapshotBinding struct {
	Port       uint16
	Inside     string
	Generation uint64
	LastTick   uint64
	Forwards   int64
	Revision   uint64
}

type snapshotState struct {
	Version     int
	Config      Config
	Generation  uint64
	BindSeq     uint64
	Ticks       uint64
	NextPlan    uint64
	NextCheck   uint64
	Bindings    []snapshotBinding
	FreePorts   []uint16
	Checkpoints []CheckpointView
	Stats       Stats
	LastBind    BindReceipt
	LastForward ForwardReceipt
	LastExpire  ExpireReport
}

// Snapshot exports the port table as opaque bytes.
func (n *NATPortBinding) Snapshot() ([]byte, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	if !validConfig(n.cfg) {
		return nil, n.reject(ErrConfig)
	}
	state := snapshotState{
		Version:     snapshotVersion,
		Config:      n.cfg,
		Generation:  n.generation,
		BindSeq:     n.bindSeq,
		Ticks:       n.ticks,
		NextPlan:    n.nextPlan,
		NextCheck:   n.nextCheck,
		Bindings:    make([]snapshotBinding, 0, len(n.bindings)),
		FreePorts:   make([]uint16, 0, len(n.freeList)),
		Checkpoints: append([]CheckpointView(nil), n.checkpoints...),
		Stats:       n.stats,
		LastBind:    n.lastBind,
		LastForward: n.lastForward,
		LastExpire:  n.lastExpire,
	}
	for _, row := range n.bindings {
		state.Bindings = append(state.Bindings, snapshotBinding{
			Port:       row.port,
			Inside:     row.inside,
			Generation: row.generation,
			LastTick:   row.lastTick,
			Forwards:   row.forwards,
			Revision:   row.revision,
		})
	}
	for _, port := range n.freeList {
		if n.validPort(port) && !n.bitSet(port) {
			state.FreePorts = append(state.FreePorts, port)
		}
	}
	sort.Slice(state.Bindings, func(i, j int) bool { return state.Bindings[i].Port < state.Bindings[j].Port })
	body, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	payload := make([]byte, 0, len(snapshotMagic)+4+len(body)+4)
	payload = append(payload, snapshotMagic...)
	payload = binary.BigEndian.AppendUint32(payload, uint32(len(body)))
	payload = append(payload, body...)
	payload = binary.BigEndian.AppendUint32(payload, crc32.ChecksumIEEE(body))
	return payload, nil
}

// Restore replaces the whole table with one exported earlier. The bounds,
// bindings, generation sequence, logical clock, checkpoints and counters of the
// snapshot are restored together and the bitmap is rebuilt from the binding
// table; a malformed payload is rejected atomically.
func (n *NATPortBinding) Restore(data []byte) error {
	state, err := decodeSnapshot(data)
	if err != nil {
		n.mu.Lock()
		defer n.mu.Unlock()
		n.stats.Rejected++
		return ErrSnapshot
	}
	restored, err := tableFromSnapshot(state)
	if err != nil {
		n.mu.Lock()
		defer n.mu.Unlock()
		n.stats.Rejected++
		return ErrSnapshot
	}

	n.mu.Lock()
	defer n.mu.Unlock()
	n.cfg = restored.cfg
	n.generation = restored.generation
	n.bindSeq = restored.bindSeq
	n.ticks = restored.ticks
	n.nextPlan = restored.nextPlan
	n.nextCheck = restored.nextCheck
	n.words = restored.words
	n.bindings = restored.bindings
	n.reserved = restored.reserved
	n.plans = restored.plans
	n.committed = make(map[uint64]struct{})
	n.expiry = restored.expiry
	n.expiry.rows = n.bindings
	n.freeList = restored.freeList
	n.freeQueued = restored.freeQueued
	n.checkpoints = restored.checkpoints
	n.stats = restored.stats
	n.lastBind = restored.lastBind
	n.lastForward = restored.lastForward
	n.lastExpire = restored.lastExpire
	return nil
}

// Validate checks the internal consistency of the port table.
func (n *NATPortBinding) Validate() error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if !validConfig(n.cfg) {
		return ErrConfig
	}
	if err := n.validateLocked(); err != nil {
		return ErrInvariant
	}
	return nil
}

// Summary reports the shape of the port table.
func (n *NATPortBinding) Summary() Summary {
	n.mu.Lock()
	defer n.mu.Unlock()
	return Summary{
		Bindings:    len(n.bindings),
		Reserved:    len(n.reserved),
		Ticks:       n.ticks,
		Checkpoints: len(n.checkpoints),
		Revision:    n.generation,
	}
}

// Stats reports the counters of the port table.
func (n *NATPortBinding) Stats() Stats {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.stats
}

// LastBind reports the most recent accepted binding.
func (n *NATPortBinding) LastBind() BindReceipt {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.lastBind
}

// LastForward reports the most recent accepted forward.
func (n *NATPortBinding) LastForward() ForwardReceipt {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.lastForward
}

// LastExpire reports the most recent clock advance.
func (n *NATPortBinding) LastExpire() ExpireReport {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.lastExpire
}

func decodeSnapshot(data []byte) (*snapshotState, error) {
	headerLen := len(snapshotMagic) + 4
	if len(data) < headerLen+4 {
		return nil, ErrSnapshot
	}
	if string(data[:len(snapshotMagic)]) != string(snapshotMagic) {
		return nil, ErrSnapshot
	}
	bodyLen := int(binary.BigEndian.Uint32(data[len(snapshotMagic):headerLen]))
	if bodyLen < 0 || len(data) != headerLen+bodyLen+4 {
		return nil, ErrSnapshot
	}
	body := data[headerLen : headerLen+bodyLen]
	wantCRC := binary.BigEndian.Uint32(data[headerLen+bodyLen:])
	if crc32.ChecksumIEEE(body) != wantCRC {
		return nil, ErrSnapshot
	}
	var state snapshotState
	if err := json.Unmarshal(body, &state); err != nil {
		return nil, ErrSnapshot
	}
	if state.Version != snapshotVersion {
		return nil, ErrSnapshot
	}
	return &state, nil
}

func tableFromSnapshot(state *snapshotState) (*NATPortBinding, error) {
	if state == nil || !validConfig(state.Config) {
		return nil, ErrSnapshot
	}
	n := NewNATPortBinding(state.Config)
	n.generation = state.Generation
	n.bindSeq = state.BindSeq
	n.ticks = state.Ticks
	n.nextPlan = state.NextPlan
	n.nextCheck = state.NextCheck
	if n.bindSeq > n.generation {
		return nil, ErrSnapshot
	}

	for _, saved := range state.Bindings {
		if !n.validPort(saved.Port) || n.bindings[saved.Port] != nil {
			return nil, ErrSnapshot
		}
		if saved.Inside == "" || saved.Generation == 0 || saved.Generation > n.bindSeq ||
			saved.LastTick > n.ticks || saved.Forwards < 0 || saved.Revision == 0 ||
			saved.Revision > n.generation {
			return nil, ErrSnapshot
		}
		row := &bindingRow{
			port:       saved.Port,
			inside:     saved.Inside,
			generation: saved.Generation,
			lastTick:   saved.LastTick,
			forwards:   saved.Forwards,
			revision:   saved.Revision,
			expiryAt:   -1,
		}
		n.bindings[saved.Port] = row
		n.setBit(saved.Port)
	}
	seenFree := make(map[uint16]struct{}, len(state.FreePorts))
	for _, port := range state.FreePorts {
		if !n.validPort(port) || n.bitSet(port) {
			return nil, ErrSnapshot
		}
		if _, duplicate := seenFree[port]; duplicate {
			return nil, ErrSnapshot
		}
		seenFree[port] = struct{}{}
		n.markFree(port)
	}
	n.rebuildExpiry()

	n.checkpoints = append([]CheckpointView(nil), state.Checkpoints...)
	if len(n.checkpoints) > n.cfg.MaxCheckpoints {
		return nil, ErrSnapshot
	}
	if len(n.checkpoints) != 0 {
		lastID := n.checkpoints[len(n.checkpoints)-1].ID
		if n.nextCheck < lastID {
			n.nextCheck = lastID
		}
	}
	n.stats = state.Stats
	n.stats.Restores++
	shapeNeverSynced := n.generation == 0 && n.bindSeq == 0 && n.ticks == 0 &&
		len(n.bindings) == 0 && n.stats.Reserved == 0 &&
		n.stats.Bindings == 0 && n.stats.Free == 0 && n.stats.Revision == 0
	if !shapeNeverSynced {
		n.stats.Bindings = len(n.bindings)
		n.stats.Reserved = 0
		n.stats.Free = n.freePorts()
		n.stats.Revision = n.generation
	}
	n.lastBind = state.LastBind
	n.lastForward = state.LastForward
	n.lastExpire = state.LastExpire
	if err := n.validateLocked(); err != nil {
		return nil, err
	}
	return n, nil
}

func (n *NATPortBinding) validateLocked() error {
	if !validConfig(n.cfg) {
		return ErrConfig
	}
	if len(n.words) != (n.cfg.PortCount+63)/64 {
		return ErrInvariant
	}
	if n.bindSeq > n.generation {
		return ErrInvariant
	}
	if len(n.bindings) > n.cfg.MaxBindings || len(n.reserved) > n.cfg.MaxPlans ||
		len(n.checkpoints) > n.cfg.MaxCheckpoints || len(n.plans) != len(n.reserved) ||
		len(n.expiry.items) != len(n.bindings) {
		return ErrInvariant
	}

	setCount := 0
	for index, word := range n.words {
		setCount += bits.OnesCount64(word)
		if index == len(n.words)-1 {
			if rem := n.cfg.PortCount % 64; rem != 0 && word>>uint(rem) != 0 {
				return ErrInvariant
			}
		} else if index*64 >= n.cfg.PortCount && word != 0 {
			return ErrInvariant
		}
	}
	if setCount != len(n.bindings)+len(n.reserved) {
		return ErrInvariant
	}

	for port, row := range n.bindings {
		if row == nil || row.port != port || !n.validPort(port) || !n.bitSet(port) {
			return ErrInvariant
		}
		if row.inside == "" || row.generation == 0 || row.generation > n.bindSeq ||
			row.lastTick > n.ticks || row.forwards < 0 || row.revision == 0 ||
			row.revision > n.generation || n.reserved[port] != nil {
			return ErrInvariant
		}
		if n.ticks >= expiryDeadline(row.lastTick, n.cfg.IdleTicks) {
			return ErrInvariant
		}
		if row.expiryAt < 0 || row.expiryAt >= len(n.expiry.items) {
			return ErrInvariant
		}
		item := n.expiry.items[row.expiryAt]
		if item.port != port || item.generation != row.generation ||
			item.deadline != expiryDeadline(row.lastTick, n.cfg.IdleTicks) {
			return ErrInvariant
		}
	}

	for index, item := range n.expiry.items {
		if item.index != index {
			return ErrInvariant
		}
		if index > 0 {
			parent := (index - 1) / 2
			if n.expiry.Less(index, parent) {
				return ErrInvariant
			}
		}
	}

	for port, row := range n.reserved {
		if row == nil || row.port != port || !n.validPort(port) || !n.bitSet(port) ||
			row.inside == "" || row.id == 0 || row.generation > n.bindSeq ||
			n.bindings[port] != nil || n.plans[row.id] != row {
			return ErrInvariant
		}
	}
	for id, row := range n.plans {
		if row == nil || row.id != id || n.reserved[row.port] != row {
			return ErrInvariant
		}
	}

	if n.stats.Binds < 0 || n.stats.Commits < 0 || n.stats.Aborts < 0 ||
		n.stats.Releases < 0 || n.stats.Forwards < 0 || n.stats.Expired < 0 ||
		n.stats.Advances < 0 || n.stats.Rejected < 0 || n.stats.Restores < 0 ||
		n.stats.Scanned < 0 {
		return ErrInvariant
	}
	shapeNeverSynced := n.generation == 0 && n.bindSeq == 0 && n.ticks == 0 &&
		len(n.bindings) == 0 && len(n.reserved) == 0 &&
		n.stats.Bindings == 0 && n.stats.Reserved == 0 && n.stats.Free == 0 && n.stats.Revision == 0
	if !shapeNeverSynced && (n.stats.Bindings != len(n.bindings) || n.stats.Reserved != len(n.reserved) ||
		n.stats.Free != n.freePorts() || n.stats.Revision != n.generation) {
		return ErrInvariant
	}

	if len(n.freeQueued) != n.cfg.PortCount {
		return ErrInvariant
	}
	seenFree := make([]bool, n.cfg.PortCount)
	for index, port := range n.freeList {
		bit := int(port) - 1
		if bit < 0 || bit >= n.cfg.PortCount || seenFree[bit] || !n.freeQueued[bit] {
			return ErrInvariant
		}
		seenFree[bit] = true
		if index > 0 && n.freeList[index-1] > port {
			return ErrInvariant
		}
	}
	for index, queued := range n.freeQueued {
		if queued != seenFree[index] {
			return ErrInvariant
		}
	}

	previousID := uint64(0)
	for _, checkpoint := range n.checkpoints {
		if checkpoint.ID <= previousID || checkpoint.Bindings < 0 || checkpoint.Reserved < 0 ||
			checkpoint.Ticks > n.ticks || checkpoint.Generation > n.bindSeq ||
			checkpoint.Revision > n.generation {
			return ErrInvariant
		}
		previousID = checkpoint.ID
	}
	if previousID > n.nextCheck {
		return ErrInvariant
	}
	return nil
}
