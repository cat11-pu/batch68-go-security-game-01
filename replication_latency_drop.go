package task

import (
	"encoding/binary"
	"errors"
	"sort"
	"sync"
)

// ErrNotImplemented marks every operation whose behaviour still has to be
// supplied.
var ErrNotImplemented = errors.New("not implemented")

// Errors reported by the replication queue ledger.
var (
	ErrConfig          = errors.New("invalid replication config")
	ErrArgument        = errors.New("invalid replication argument")
	ErrUnknownConn     = errors.New("unknown connection")
	ErrDuplicateConn   = errors.New("connection already open")
	ErrConnLimit       = errors.New("connection table full")
	ErrUpdateLimit     = errors.New("update table full")
	ErrBacklogFull     = errors.New("connection backlog is full")
	ErrDuplicateUpdate = errors.New("update is already queued or was just dropped")
	ErrPriority        = errors.New("invalid update priority")
	ErrTarget          = errors.New("shaping target is outside the backlog cap")
	ErrPlanLimit       = errors.New("staged enqueue table full")
	ErrUnknownPlan     = errors.New("unknown staged enqueue")
	ErrStaleGeneration = errors.New("stale connection generation")
	ErrSnapshot        = errors.New("malformed replication snapshot")
	ErrInvariant       = errors.New("replication ledger invariant violated")
)

// Config bounds one replication queue ledger.
type Config struct {
	MaxConns      int // connections that may be open at once
	MaxBacklog    int // updates one connection may hold before shaping
	MaxDropWindow int // dropped update identifiers retained per connection
	MaxPending    int // staged enqueues that may be open at once
	MaxScan       int // updates one shaping pass may inspect
}

// ConnView reports one connection and its queue.
type ConnView struct {
	Conn       string
	Backlog    int
	Cap        int
	Dropped    int64
	Generation uint64
	Revision   uint64
}

// UpdateView reports one queued replication update.
type UpdateView struct {
	Update   string
	Priority int
	Seq      uint64
}

// EnqueueReceipt is the outcome of one accepted update.
type EnqueueReceipt struct {
	Conn       string
	Update     string
	Priority   int
	Backlog    int
	Cap        int
	Generation uint64
	Scanned    int
	Revision   uint64
}

// EnqueuePlan is one staged update that has not been committed yet. Generation
// is the connection generation the plan was taken at.
type EnqueuePlan struct {
	ID         uint64
	Conn       string
	Update     string
	Priority   int
	Generation uint64
	Scanned    int
}

// EvictReport is the outcome of one explicit shaping pass.
type EvictReport struct {
	Conn       string
	Dropped    int
	Remaining  int
	Cap        int
	Generation uint64
	Scanned    int
	Revision   uint64
}

// DroppedView reports one update retained in the drop window.
type DroppedView struct {
	Update   string
	Priority int
	Seq      uint64
}

// Summary reports the shape of the replication ledger.
type Summary struct {
	Conns    int
	Backlog  int
	Cap      int
	Dropped  int64
	Pending  int
	Revision uint64
}

// Stats counts the activity of one replication ledger.
type Stats struct {
	Opens          int64
	Enqueues       int64
	Drops          int64
	Aborts         int64
	Rejected       int64
	Restores       int64
	DroppedUpdates int64
	Conns          int
	Backlog        int
	Pending        int
	Scanned        int
	Revision       uint64
}

// updateRow is one queued update.
type updateRow struct {
	update   string
	priority int
	seq      uint64
}

// connRow is one connection queue.
type connRow struct {
	conn        string
	queue       []updateRow
	queueIDs    map[string]struct{}
	window      []DroppedView
	windowIDs   map[string]struct{}
	prioritySeq [3][]uint64
	dropped     int64
	generation  uint64
	revision    uint64
}

// planRow is one staged enqueue.
type planRow struct {
	id         uint64
	conn       string
	update     string
	priority   int
	generation uint64
}

// ReplicationLatencyDrop arbitrates the connection queues, the drop windows and
// the staged enqueues.
type ReplicationLatencyDrop struct {
	cfg Config

	mu          sync.Mutex
	revision    uint64
	nextSeq     uint64
	nextPlan    uint64
	conns       map[string]*connRow
	plans       map[uint64]*planRow
	lastOpen    ConnView
	lastEnqueue EnqueueReceipt
	lastEvict   EvictReport
	stats       Stats
}

const (
	snapshotMagic   = "RPLD"
	snapshotVersion = byte(1)
)

// NewReplicationLatencyDrop builds a usable, empty ledger with the given bounds.
// The first connection generation is one.
func NewReplicationLatencyDrop(cfg Config) *ReplicationLatencyDrop {
	return &ReplicationLatencyDrop{
		cfg:      cfg,
		nextPlan: 1,
		conns:    make(map[string]*connRow),
		plans:    make(map[uint64]*planRow),
	}
}

func validConfig(cfg Config) bool {
	return cfg.MaxConns > 0 &&
		cfg.MaxBacklog > 0 &&
		cfg.MaxDropWindow > 0 &&
		cfg.MaxPending > 0 &&
		cfg.MaxScan > 0
}

func (r *ReplicationLatencyDrop) rejectLocked(err error) error {
	r.stats.Rejected++
	return err
}

func (r *ReplicationLatencyDrop) syncGaugesLocked() {
	r.stats.Conns = len(r.conns)
	r.stats.Pending = len(r.plans)
	r.stats.Revision = r.revision
}

func (r *ReplicationLatencyDrop) statsSnapshotLocked() Stats {
	stats := r.stats
	stats.Conns = len(r.conns)
	stats.Pending = len(r.plans)
	stats.Backlog = r.totalBacklogLocked()
	stats.Revision = r.revision
	return stats
}

func (r *ReplicationLatencyDrop) totalBacklogLocked() int {
	total := 0
	for _, conn := range r.conns {
		total += len(conn.queue)
	}
	return total
}

func (r *ReplicationLatencyDrop) totalDroppedLocked() int64 {
	total := int64(0)
	for _, conn := range r.conns {
		total += conn.dropped
	}
	return total
}

func connViewLocked(conn *connRow, cap int) ConnView {
	return ConnView{
		Conn:       conn.conn,
		Backlog:    len(conn.queue),
		Cap:        cap,
		Dropped:    conn.dropped,
		Generation: conn.generation,
		Revision:   conn.revision,
	}
}

func validateUpdateInput(update string, priority int) error {
	if update == "" {
		return ErrArgument
	}
	if priority < 1 || priority > 3 {
		return ErrPriority
	}
	return nil
}

// Config returns the bounds the ledger was built with.
func (r *ReplicationLatencyDrop) Config() Config {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// Configure replaces the bounds used by later operations. The backlog cap is
// forward-looking: lowering it below an existing queue is accepted and keeps
// every queued update.
func (r *ReplicationLatencyDrop) Configure(cfg Config) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	defer r.syncGaugesLocked()

	if !validConfig(cfg) {
		return r.rejectLocked(ErrConfig)
	}
	if cfg.MaxConns < len(r.conns) {
		return r.rejectLocked(ErrConfig)
	}
	maxWindow := 0
	for _, conn := range r.conns {
		if len(conn.window) > maxWindow {
			maxWindow = len(conn.window)
		}
	}
	if cfg.MaxDropWindow < maxWindow {
		return r.rejectLocked(ErrConfig)
	}
	if cfg.MaxPending < len(r.plans) {
		return r.rejectLocked(ErrConfig)
	}
	r.cfg = cfg
	return nil
}

// Generation reports the current global revision.
func (r *ReplicationLatencyDrop) Generation() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.revision
}

// Open opens one connection with an empty queue at generation one.
func (r *ReplicationLatencyDrop) Open(conn string) (ConnView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	defer r.syncGaugesLocked()

	if conn == "" {
		return ConnView{}, r.rejectLocked(ErrArgument)
	}
	if _, exists := r.conns[conn]; exists {
		return ConnView{}, r.rejectLocked(ErrDuplicateConn)
	}
	if len(r.conns) >= r.cfg.MaxConns {
		return ConnView{}, r.rejectLocked(ErrConnLimit)
	}

	row := &connRow{
		conn:       conn,
		queueIDs:   make(map[string]struct{}),
		windowIDs:  make(map[string]struct{}),
		generation: 1,
	}
	r.conns[conn] = row
	r.revision++
	row.revision = r.revision

	view := connViewLocked(row, r.cfg.MaxBacklog)
	r.lastOpen = view
	r.stats.Opens++
	r.stats.Scanned = 1
	return view, nil
}

// Conn reports one open connection.
func (r *ReplicationLatencyDrop) Conn(conn string) (ConnView, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	row, ok := r.conns[conn]
	if !ok {
		return ConnView{}, false
	}
	return connViewLocked(row, r.cfg.MaxBacklog), true
}

// Conns lists the open connections in ascending identifier order.
func (r *ReplicationLatencyDrop) Conns() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	names := make([]string, 0, len(r.conns))
	for name := range r.conns {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// ConnCount reports how many connections are open.
func (r *ReplicationLatencyDrop) ConnCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.conns)
}

// Enqueue appends one update to one connection queue.
func (r *ReplicationLatencyDrop) Enqueue(conn string, update string, priority int) (EnqueueReceipt, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	defer r.syncGaugesLocked()

	if conn == "" {
		return EnqueueReceipt{}, r.rejectLocked(ErrArgument)
	}
	if err := validateUpdateInput(update, priority); err != nil {
		return EnqueueReceipt{}, r.rejectLocked(err)
	}
	row, ok := r.conns[conn]
	if !ok {
		return EnqueueReceipt{}, r.rejectLocked(ErrUnknownConn)
	}
	if _, duplicated := row.queueIDs[update]; duplicated {
		return EnqueueReceipt{}, r.rejectLocked(ErrDuplicateUpdate)
	}
	if _, duplicated := row.windowIDs[update]; duplicated {
		return EnqueueReceipt{}, r.rejectLocked(ErrDuplicateUpdate)
	}
	if len(row.queue) >= r.cfg.MaxBacklog {
		return EnqueueReceipt{}, r.rejectLocked(ErrBacklogFull)
	}

	r.nextSeq++
	updateRowValue := updateRow{update: update, priority: priority, seq: r.nextSeq}
	row.queue = append(row.queue, updateRowValue)
	row.queueIDs[update] = struct{}{}
	row.prioritySeq[priority-1] = append(row.prioritySeq[priority-1], r.nextSeq)

	r.revision++
	row.generation++
	row.revision = r.revision

	receipt := EnqueueReceipt{
		Conn:       conn,
		Update:     update,
		Priority:   priority,
		Backlog:    len(row.queue),
		Cap:        r.cfg.MaxBacklog,
		Generation: row.generation,
		Scanned:    1,
		Revision:   r.revision,
	}
	r.lastEnqueue = receipt
	r.stats.Enqueues++
	r.stats.Backlog++
	r.stats.Scanned = 1
	return receipt, nil
}

// BeginEnqueue stages one update and records the connection generation it was
// taken at.
func (r *ReplicationLatencyDrop) BeginEnqueue(conn string, update string, priority int) (EnqueuePlan, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	defer r.syncGaugesLocked()

	if conn == "" {
		return EnqueuePlan{}, r.rejectLocked(ErrArgument)
	}
	if err := validateUpdateInput(update, priority); err != nil {
		return EnqueuePlan{}, r.rejectLocked(err)
	}
	row, ok := r.conns[conn]
	if !ok {
		return EnqueuePlan{}, r.rejectLocked(ErrUnknownConn)
	}
	if len(r.plans) >= r.cfg.MaxPending {
		return EnqueuePlan{}, r.rejectLocked(ErrPlanLimit)
	}

	id := r.nextPlan
	r.nextPlan++
	plan := &planRow{
		id:         id,
		conn:       conn,
		update:     update,
		priority:   priority,
		generation: row.generation,
	}
	r.plans[id] = plan

	view := EnqueuePlan{
		ID:         id,
		Conn:       conn,
		Update:     update,
		Priority:   priority,
		Generation: row.generation,
		Scanned:    1,
	}
	r.stats.Scanned = 1
	return view, nil
}

// CommitEnqueue publishes one staged update after rechecking its generation and
// the current queue/window/capacity state.
func (r *ReplicationLatencyDrop) CommitEnqueue(id uint64, generation uint64) (EnqueueReceipt, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	defer r.syncGaugesLocked()

	plan, ok := r.plans[id]
	if !ok {
		return EnqueueReceipt{}, r.rejectLocked(ErrUnknownPlan)
	}
	row, ok := r.conns[plan.conn]
	if !ok {
		return EnqueueReceipt{}, r.rejectLocked(ErrUnknownPlan)
	}
	if generation != plan.generation || generation != row.generation {
		return EnqueueReceipt{}, r.rejectLocked(ErrStaleGeneration)
	}
	if _, duplicated := row.queueIDs[plan.update]; duplicated {
		return EnqueueReceipt{}, r.rejectLocked(ErrDuplicateUpdate)
	}
	if _, duplicated := row.windowIDs[plan.update]; duplicated {
		return EnqueueReceipt{}, r.rejectLocked(ErrDuplicateUpdate)
	}
	if len(row.queue) >= r.cfg.MaxBacklog {
		return EnqueueReceipt{}, r.rejectLocked(ErrBacklogFull)
	}

	delete(r.plans, id)
	r.nextSeq++
	updateRowValue := updateRow{update: plan.update, priority: plan.priority, seq: r.nextSeq}
	row.queue = append(row.queue, updateRowValue)
	row.queueIDs[plan.update] = struct{}{}
	row.prioritySeq[plan.priority-1] = append(row.prioritySeq[plan.priority-1], r.nextSeq)

	r.revision++
	row.generation++
	row.revision = r.revision

	receipt := EnqueueReceipt{
		Conn:       plan.conn,
		Update:     plan.update,
		Priority:   plan.priority,
		Backlog:    len(row.queue),
		Cap:        r.cfg.MaxBacklog,
		Generation: row.generation,
		Scanned:    1,
		Revision:   r.revision,
	}
	r.lastEnqueue = receipt
	r.stats.Enqueues++
	r.stats.Backlog++
	r.stats.Scanned = 1
	return receipt, nil
}

// AbortEnqueue drops one staged update.
func (r *ReplicationLatencyDrop) AbortEnqueue(id uint64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	defer r.syncGaugesLocked()

	if _, ok := r.plans[id]; !ok {
		return r.rejectLocked(ErrUnknownPlan)
	}
	delete(r.plans, id)
	r.stats.Aborts++
	return nil
}

// PendingEnqueues lists the staged updates in ascending identifier order.
func (r *ReplicationLatencyDrop) PendingEnqueues() []EnqueuePlan {
	r.mu.Lock()
	defer r.mu.Unlock()

	ids := make([]uint64, 0, len(r.plans))
	for id := range r.plans {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

	plans := make([]EnqueuePlan, 0, len(ids))
	for _, id := range ids {
		plan := r.plans[id]
		plans = append(plans, EnqueuePlan{
			ID:         plan.id,
			Conn:       plan.conn,
			Update:     plan.update,
			Priority:   plan.priority,
			Generation: plan.generation,
			Scanned:    1,
		})
	}
	return plans
}

// Queue lists one connection queue in arrival order.
func (r *ReplicationLatencyDrop) Queue(conn string) []UpdateView {
	r.mu.Lock()
	defer r.mu.Unlock()
	row, ok := r.conns[conn]
	if !ok {
		return nil
	}
	queue := make([]UpdateView, len(row.queue))
	for i, update := range row.queue {
		queue[i] = UpdateView{Update: update.update, Priority: update.priority, Seq: update.seq}
	}
	return queue
}

// Backlog reports how many updates one connection queue holds.
func (r *ReplicationLatencyDrop) Backlog(conn string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	row, ok := r.conns[conn]
	if !ok {
		return 0
	}
	return len(row.queue)
}

// TotalBacklog reports how many updates all open queues hold.
func (r *ReplicationLatencyDrop) TotalBacklog() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.totalBacklogLocked()
}

// DropLowPriority explicitly shapes one connection down to the target backlog.
func (r *ReplicationLatencyDrop) DropLowPriority(conn string, target int) (EvictReport, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	defer r.syncGaugesLocked()

	row, ok := r.conns[conn]
	if !ok {
		return EvictReport{}, r.rejectLocked(ErrUnknownConn)
	}
	if target < 0 {
		return EvictReport{}, r.rejectLocked(ErrArgument)
	}
	if target > r.cfg.MaxBacklog {
		return EvictReport{}, r.rejectLocked(ErrTarget)
	}

	report := EvictReport{
		Conn:       conn,
		Dropped:    0,
		Remaining:  len(row.queue),
		Cap:        r.cfg.MaxBacklog,
		Generation: row.generation,
		Scanned:    1,
		Revision:   row.revision,
	}
	if len(row.queue) <= target {
		r.lastEvict = report
		r.stats.Scanned = 1
		return report, nil
	}

	dropCount := len(row.queue) - target
	dropSequences := make([]uint64, 0, dropCount)
	dropSet := make(map[uint64]struct{}, dropCount)
	remainingToDrop := dropCount
	for priorityIndex := 0; priorityIndex < 3 && remainingToDrop > 0; priorityIndex++ {
		bucket := row.prioritySeq[priorityIndex]
		take := remainingToDrop
		if take > len(bucket) {
			take = len(bucket)
		}
		for i := 0; i < take; i++ {
			seq := bucket[i]
			dropSet[seq] = struct{}{}
			dropSequences = append(dropSequences, seq)
		}
		remainingToDrop -= take
	}

	droppedRows := make(map[uint64]DroppedView, dropCount)
	keptQueue := row.queue[:0]
	for _, update := range row.queue {
		if _, dropped := dropSet[update.seq]; dropped {
			droppedRows[update.seq] = DroppedView{
				Update:   update.update,
				Priority: update.priority,
				Seq:      update.seq,
			}
			delete(row.queueIDs, update.update)
			continue
		}
		keptQueue = append(keptQueue, update)
	}
	for i := len(keptQueue); i < len(row.queue); i++ {
		row.queue[i] = updateRow{}
	}
	row.queue = keptQueue

	priorityBuckets := [3][]uint64{}
	for _, update := range row.queue {
		priorityBuckets[update.priority-1] = append(priorityBuckets[update.priority-1], update.seq)
	}
	row.prioritySeq = priorityBuckets

	for _, seq := range dropSequences {
		view := droppedRows[seq]
		row.window = append(row.window, view)
		row.windowIDs[view.Update] = struct{}{}
		row.dropped++
		r.stats.DroppedUpdates++
	}

	if excess := len(row.window) - r.cfg.MaxDropWindow; excess > 0 {
		for i := 0; i < excess; i++ {
			delete(row.windowIDs, row.window[i].Update)
			row.window[i] = DroppedView{}
		}
		row.window = row.window[excess:]
	}

	r.revision++
	row.generation++
	row.revision = r.revision
	r.stats.Drops++
	r.stats.Backlog -= dropCount
	r.stats.Scanned = 1

	report = EvictReport{
		Conn:       conn,
		Dropped:    len(dropSequences),
		Remaining:  len(row.queue),
		Cap:        r.cfg.MaxBacklog,
		Generation: row.generation,
		Scanned:    1,
		Revision:   r.revision,
	}
	r.lastEvict = report
	return report, nil
}

// Dropped lists the drop window of one connection in drop order.
func (r *ReplicationLatencyDrop) Dropped(conn string) []DroppedView {
	r.mu.Lock()
	defer r.mu.Unlock()
	row, ok := r.conns[conn]
	if !ok {
		return nil
	}
	window := make([]DroppedView, len(row.window))
	copy(window, row.window)
	return window
}

// Summary reports the shape of the replication ledger.
func (r *ReplicationLatencyDrop) Summary() Summary {
	r.mu.Lock()
	defer r.mu.Unlock()
	summary := Summary{
		Conns:    len(r.conns),
		Backlog:  r.totalBacklogLocked(),
		Dropped:  r.totalDroppedLocked(),
		Pending:  len(r.plans),
		Revision: r.revision,
	}
	if len(r.conns) > 0 {
		summary.Cap = r.cfg.MaxBacklog
	}
	return summary
}

// Stats reports the counters of one replication ledger.
func (r *ReplicationLatencyDrop) Stats() Stats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.statsSnapshotLocked()
}

// LastOpen reports the most recently opened connection.
func (r *ReplicationLatencyDrop) LastOpen() ConnView {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastOpen
}

// LastEnqueue reports the most recent accepted enqueue or commit.
func (r *ReplicationLatencyDrop) LastEnqueue() EnqueueReceipt {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastEnqueue
}

// LastEvict reports the most recent shaping pass.
func (r *ReplicationLatencyDrop) LastEvict() EvictReport {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastEvict
}

type snapshotEncoder struct {
	b   []byte
	err error
}

func (e *snapshotEncoder) writeByte(value byte) {
	e.b = append(e.b, value)
}

func (e *snapshotEncoder) writeU32(value uint32) {
	var buffer [4]byte
	binary.LittleEndian.PutUint32(buffer[:], value)
	e.b = append(e.b, buffer[:]...)
}

func (e *snapshotEncoder) writeU64(value uint64) {
	var buffer [8]byte
	binary.LittleEndian.PutUint64(buffer[:], value)
	e.b = append(e.b, buffer[:]...)
}

func (e *snapshotEncoder) writeI64(value int64) {
	e.writeU64(uint64(value))
}

func (e *snapshotEncoder) writeString(value string) {
	if e.err != nil {
		return
	}
	if uint64(len(value)) > uint64(^uint32(0)) {
		e.err = ErrSnapshot
		return
	}
	e.writeU32(uint32(len(value)))
	e.b = append(e.b, value...)
}

type snapshotDecoder struct {
	data []byte
	pos  int
	err  error
}

func (d *snapshotDecoder) ensure(size int) bool {
	if size < 0 || d.pos+size > len(d.data) {
		d.err = ErrSnapshot
		return false
	}
	return true
}

func (d *snapshotDecoder) readByte() byte {
	if !d.ensure(1) {
		return 0
	}
	value := d.data[d.pos]
	d.pos++
	return value
}

func (d *snapshotDecoder) readU32() uint32 {
	if !d.ensure(4) {
		return 0
	}
	value := binary.LittleEndian.Uint32(d.data[d.pos:])
	d.pos += 4
	return value
}

func (d *snapshotDecoder) readU64() uint64 {
	if !d.ensure(8) {
		return 0
	}
	value := binary.LittleEndian.Uint64(d.data[d.pos:])
	d.pos += 8
	return value
}

func (d *snapshotDecoder) readI64() int64 {
	return int64(d.readU64())
}

func (d *snapshotDecoder) readString() string {
	length := d.readU32()
	if d.err != nil {
		return ""
	}
	if uint64(length) > uint64(len(d.data)-d.pos) {
		d.err = ErrSnapshot
		return ""
	}
	value := string(d.data[d.pos : d.pos+int(length)])
	d.pos += int(length)
	return value
}

// Snapshot exports the complete ledger as an opaque versioned byte payload.
func (r *ReplicationLatencyDrop) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	encoder := snapshotEncoder{b: make([]byte, 0, 4096)}
	encoder.b = append(encoder.b, snapshotMagic...)
	encoder.writeByte(snapshotVersion)

	encoder.writeU64(uint64(r.cfg.MaxConns))
	encoder.writeU64(uint64(r.cfg.MaxBacklog))
	encoder.writeU64(uint64(r.cfg.MaxDropWindow))
	encoder.writeU64(uint64(r.cfg.MaxPending))
	encoder.writeU64(uint64(r.cfg.MaxScan))
	encoder.writeU64(r.revision)
	encoder.writeU64(r.nextSeq)
	encoder.writeU64(r.nextPlan)

	stats := r.statsSnapshotLocked()
	encoder.writeI64(stats.Opens)
	encoder.writeI64(stats.Enqueues)
	encoder.writeI64(stats.Drops)
	encoder.writeI64(stats.Aborts)
	encoder.writeI64(stats.Rejected)
	encoder.writeI64(stats.Restores)
	encoder.writeI64(stats.DroppedUpdates)
	encoder.writeU64(uint64(stats.Conns))
	encoder.writeU64(uint64(stats.Backlog))
	encoder.writeU64(uint64(stats.Pending))
	encoder.writeI64(int64(stats.Scanned))
	encoder.writeU64(stats.Revision)

	names := make([]string, 0, len(r.conns))
	for name := range r.conns {
		names = append(names, name)
	}
	sort.Strings(names)
	encoder.writeU64(uint64(len(names)))

	for _, name := range names {
		conn := r.conns[name]
		encoder.writeString(conn.conn)
		encoder.writeU64(conn.generation)
		encoder.writeU64(conn.revision)
		encoder.writeI64(conn.dropped)

		encoder.writeU64(uint64(len(conn.queue)))
		for _, update := range conn.queue {
			encoder.writeString(update.update)
			encoder.writeByte(byte(update.priority))
			encoder.writeU64(update.seq)
		}

		encoder.writeU64(uint64(len(conn.window)))
		for _, dropped := range conn.window {
			encoder.writeString(dropped.Update)
			encoder.writeByte(byte(dropped.Priority))
			encoder.writeU64(dropped.Seq)
		}
	}

	if encoder.err != nil {
		return nil, encoder.err
	}
	return encoder.b, nil
}

func decodeSnapshot(data []byte) (*ReplicationLatencyDrop, error) {
	if len(data) < len(snapshotMagic)+1 || string(data[:len(snapshotMagic)]) != snapshotMagic || data[len(snapshotMagic)] != snapshotVersion {
		return nil, ErrSnapshot
	}

	decoder := snapshotDecoder{data: data, pos: len(snapshotMagic) + 1}
	cfg := Config{
		MaxConns:      int(decoder.readU64()),
		MaxBacklog:    int(decoder.readU64()),
		MaxDropWindow: int(decoder.readU64()),
		MaxPending:    int(decoder.readU64()),
		MaxScan:       int(decoder.readU64()),
	}
	revision := decoder.readU64()
	nextSeq := decoder.readU64()
	nextPlan := decoder.readU64()

	stats := Stats{
		Opens:          decoder.readI64(),
		Enqueues:       decoder.readI64(),
		Drops:          decoder.readI64(),
		Aborts:         decoder.readI64(),
		Rejected:       decoder.readI64(),
		Restores:       decoder.readI64(),
		DroppedUpdates: decoder.readI64(),
		Conns:          int(decoder.readU64()),
		Backlog:        int(decoder.readU64()),
		Pending:        int(decoder.readU64()),
		Scanned:        int(decoder.readI64()),
		Revision:       decoder.readU64(),
	}
	if decoder.err != nil || !validConfig(cfg) {
		return nil, ErrSnapshot
	}
	for _, value := range []int64{stats.Opens, stats.Enqueues, stats.Drops, stats.Aborts, stats.Rejected, stats.Restores, stats.DroppedUpdates} {
		if value < 0 {
			return nil, ErrSnapshot
		}
	}
	if stats.Scanned < 0 {
		return nil, ErrSnapshot
	}

	loaded := &ReplicationLatencyDrop{
		cfg:      cfg,
		revision: revision,
		nextSeq:  nextSeq,
		nextPlan: nextPlan,
		conns:    make(map[string]*connRow),
		plans:    make(map[uint64]*planRow),
		stats:    stats,
	}

	connCount := decoder.readU64()
	if decoder.err != nil || connCount > uint64(len(data)) {
		return nil, ErrSnapshot
	}
	for connIndex := uint64(0); connIndex < connCount; connIndex++ {
		name := decoder.readString()
		generation := decoder.readU64()
		connRevision := decoder.readU64()
		dropped := decoder.readI64()
		if decoder.err != nil || name == "" || generation == 0 || connRevision == 0 || connRevision > revision || dropped < 0 {
			return nil, ErrSnapshot
		}
		if _, exists := loaded.conns[name]; exists {
			return nil, ErrSnapshot
		}

		conn := &connRow{
			conn:       name,
			queueIDs:   make(map[string]struct{}),
			windowIDs:  make(map[string]struct{}),
			generation: generation,
			revision:   connRevision,
			dropped:    dropped,
		}

		queueCount := decoder.readU64()
		if decoder.err != nil || queueCount > uint64(len(data)) {
			return nil, ErrSnapshot
		}
		for queueIndex := uint64(0); queueIndex < queueCount; queueIndex++ {
			update := decoder.readString()
			priority := int(decoder.readByte())
			seq := decoder.readU64()
			if decoder.err != nil || update == "" || priority < 1 || priority > 3 || seq == 0 {
				return nil, ErrSnapshot
			}
			if _, duplicated := conn.queueIDs[update]; duplicated {
				return nil, ErrSnapshot
			}
			row := updateRow{update: update, priority: priority, seq: seq}
			conn.queue = append(conn.queue, row)
			conn.queueIDs[update] = struct{}{}
			conn.prioritySeq[priority-1] = append(conn.prioritySeq[priority-1], seq)
		}

		windowCount := decoder.readU64()
		if decoder.err != nil || windowCount > uint64(len(data)) {
			return nil, ErrSnapshot
		}
		for windowIndex := uint64(0); windowIndex < windowCount; windowIndex++ {
			update := decoder.readString()
			priority := int(decoder.readByte())
			seq := decoder.readU64()
			if decoder.err != nil || update == "" || priority < 1 || priority > 3 || seq == 0 {
				return nil, ErrSnapshot
			}
			if _, duplicated := conn.windowIDs[update]; duplicated {
				return nil, ErrSnapshot
			}
			if _, queued := conn.queueIDs[update]; queued {
				return nil, ErrSnapshot
			}
			view := DroppedView{Update: update, Priority: priority, Seq: seq}
			conn.window = append(conn.window, view)
			conn.windowIDs[update] = struct{}{}
		}

		if len(conn.window) > cfg.MaxDropWindow || conn.dropped < int64(len(conn.window)) {
			return nil, ErrSnapshot
		}
		loaded.conns[name] = conn
	}

	if decoder.err != nil || decoder.pos != len(data) {
		return nil, ErrSnapshot
	}

	totalQueue := 0
	totalDropped := int64(0)
	for _, conn := range loaded.conns {
		totalQueue += len(conn.queue)
		totalDropped += conn.dropped
	}
	if loaded.stats.Opens != int64(len(loaded.conns)) ||
		loaded.stats.DroppedUpdates != totalDropped ||
		loaded.stats.Enqueues != int64(totalQueue+int(totalDropped)) ||
		loaded.nextSeq != uint64(totalQueue+int(totalDropped)) ||
		loaded.stats.Revision != loaded.revision {
		return nil, ErrSnapshot
	}
	loaded.stats.Conns = len(loaded.conns)
	loaded.stats.Backlog = totalQueue
	loaded.stats.Pending = 0
	loaded.stats.Revision = loaded.revision
	return loaded, nil
}

// Restore replaces the whole ledger atomically with a previously exported
// snapshot. Staged enqueues are not restored.
func (r *ReplicationLatencyDrop) Restore(data []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	loaded, err := decodeSnapshot(data)
	if err != nil {
		return ErrSnapshot
	}

	r.cfg = loaded.cfg
	r.revision = loaded.revision
	r.nextSeq = loaded.nextSeq
	r.nextPlan = loaded.nextPlan
	r.conns = loaded.conns
	r.plans = make(map[uint64]*planRow)
	r.stats = loaded.stats
	r.stats.Restores++
	r.stats.Pending = 0
	r.lastOpen = ConnView{}
	r.lastEnqueue = EnqueueReceipt{}
	r.lastEvict = EvictReport{}
	r.syncGaugesLocked()
	return nil
}

// Validate checks the internal consistency of all four ledgers.
func (r *ReplicationLatencyDrop) Validate() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.validateLocked()
}

func (r *ReplicationLatencyDrop) validateLocked() error {
	if !validConfig(r.cfg) {
		return ErrInvariant
	}
	if r.revision != r.stats.Revision || r.stats.Rejected < 0 || r.stats.Restores < 0 {
		return ErrInvariant
	}
	if r.stats.Conns != len(r.conns) || r.stats.Pending != len(r.plans) {
		return ErrInvariant
	}

	totalQueue := 0
	totalDropped := int64(0)
	for name, conn := range r.conns {
		if conn == nil || conn.conn != name || conn.generation == 0 || conn.revision == 0 || conn.revision > r.revision {
			return ErrInvariant
		}
		if len(conn.window) > r.cfg.MaxDropWindow || conn.dropped < int64(len(conn.window)) {
			return ErrInvariant
		}

		seqPriority := make(map[uint64]byte, len(conn.queue))
		queueNames := make(map[string]struct{}, len(conn.queue))
		for _, update := range conn.queue {
			if update.update == "" || update.priority < 1 || update.priority > 3 || update.seq == 0 {
				return ErrInvariant
			}
			if _, duplicated := seqPriority[update.seq]; duplicated {
				return ErrInvariant
			}
			seqPriority[update.seq] = byte(update.priority)
			if _, duplicated := queueNames[update.update]; duplicated {
				return ErrInvariant
			}
			queueNames[update.update] = struct{}{}
			if _, indexed := conn.queueIDs[update.update]; !indexed {
				return ErrInvariant
			}
		}
		if len(conn.queueIDs) != len(conn.queue) {
			return ErrInvariant
		}
		if len(queueNames) != len(conn.queueIDs) {
			return ErrInvariant
		}

		windowSeen := make(map[string]struct{}, len(conn.window))
		for _, dropped := range conn.window {
			if dropped.Update == "" || dropped.Priority < 1 || dropped.Priority > 3 || dropped.Seq == 0 {
				return ErrInvariant
			}
			if _, duplicated := windowSeen[dropped.Update]; duplicated {
				return ErrInvariant
			}
			windowSeen[dropped.Update] = struct{}{}
			if _, queued := conn.queueIDs[dropped.Update]; queued {
				return ErrInvariant
			}
			if _, indexed := conn.windowIDs[dropped.Update]; !indexed {
				return ErrInvariant
			}
		}
		if len(conn.windowIDs) != len(conn.window) {
			return ErrInvariant
		}
		for update := range conn.windowIDs {
			if _, found := windowSeen[update]; !found {
				return ErrInvariant
			}
		}

		bucketCount := 0
		for priorityIndex, sequences := range conn.prioritySeq {
			lastSequence := uint64(0)
			for _, seq := range sequences {
				if seq <= lastSequence {
					return ErrInvariant
				}
				lastSequence = seq
				priority, exists := seqPriority[seq]
				if !exists || int(priority) != priorityIndex+1 {
					return ErrInvariant
				}
				bucketCount++
			}
		}
		if bucketCount != len(conn.queue) {
			return ErrInvariant
		}

		totalQueue += len(conn.queue)
		totalDropped += conn.dropped
	}

	if r.stats.Backlog != totalQueue || r.stats.Opens != int64(len(r.conns)) {
		return ErrInvariant
	}
	if r.stats.DroppedUpdates != totalDropped {
		return ErrInvariant
	}
	if r.stats.Enqueues != int64(totalQueue+int(totalDropped)) {
		return ErrInvariant
	}
	if r.nextSeq != uint64(totalQueue+int(totalDropped)) {
		return ErrInvariant
	}

	for id, plan := range r.plans {
		if plan == nil || plan.id != id || plan.conn == "" || plan.update == "" || plan.priority < 1 || plan.priority > 3 {
			return ErrInvariant
		}
		conn, exists := r.conns[plan.conn]
		if !exists || plan.generation < 1 || plan.generation > conn.generation {
			return ErrInvariant
		}
	}
	return nil
}
