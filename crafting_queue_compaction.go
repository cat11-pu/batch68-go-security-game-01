package task

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

var (
	ErrInvalidOrder      = errors.New("craft queue: invalid order id")
	ErrInvalidRecipe     = errors.New("craft queue: invalid recipe id")
	ErrInvalidPriority   = errors.New("craft queue: priority outside configured levels")
	ErrInvalidMaterial   = errors.New("craft queue: invalid or missing material line")
	ErrInvalidQuantity   = errors.New("craft queue: invalid material quantity")
	ErrOrderExists       = errors.New("craft queue: order already tracked")
	ErrOrderUnknown      = errors.New("craft queue: order not tracked")
	ErrOrderSettled      = errors.New("craft queue: order already settled")
	ErrDuplicateInBatch  = errors.New("craft queue: duplicate order in batch")
	ErrDuplicateMaterial = errors.New("craft queue: duplicate material in one order")
	ErrCapacity          = errors.New("craft queue: tracked order capacity exhausted")
	ErrBudgetExhausted   = errors.New("craft queue: material budget exhausted")
	ErrMaterialUnknown   = errors.New("craft queue: material has no reservation")
	ErrClockRegression   = errors.New("craft queue: clock moved backwards")
	ErrNoPending         = errors.New("craft queue: no pending order")
	ErrBadConfig         = errors.New("craft queue: invalid configuration")
	ErrBadSnapshot       = errors.New("craft queue: malformed snapshot")
	ErrInconsistent      = errors.New("craft queue: internal accounting inconsistent")
)

const (
	DefaultMaxTracked     = 50000
	MaxTrackedOrders      = 200000
	DefaultMaterialBudget = 1000
	MaxMaterialBudget     = 100000000
	DefaultPriorityLevels = 4
	MaxPriorityLevels     = 64
	DefaultCompactBatch   = 256
	MaxCompactBatch       = 65536
	MaxOrderIDLength      = 64
	MaxRecipeIDLength     = 64
	MaxMaterialIDLength   = 64
	MaxMaterialQuantity   = 1000000
)

type Config struct {
	MaxTracked     int
	MaterialBudget int
	PriorityLevels int
	CompactBatch   int
}

type OrderState int

const (
	OrderPending OrderState = iota + 1
	OrderCompleted
	OrderCancelled
)

type Stats struct {
	Enqueued       uint64
	Duplicates     uint64
	Invalid        uint64
	Reserves       uint64
	ReserveRejects uint64
	BudgetRejects  uint64
	Completions    uint64
	Cancels        uint64
	SettleRejects  uint64
	Compactions    uint64
	Restores       uint64
	Tracked        int
	Pending        int
	ReservedOrders int
	Clock          uint64
	Generation     uint64
}

type MaterialLine struct {
	MaterialID string
	Quantity   int
}

type CraftSpec struct {
	OrderID   string
	RecipeID  string
	Priority  int
	Materials []MaterialLine
}

type OrderStamp struct {
	OrderID    string
	RecipeID   string
	Priority   int
	Sequence   uint64
	State      OrderState
	EnqueuedAt uint64
	SettledAt  uint64
}

type BatchEnqueue struct {
	Enqueued   int
	Generation uint64
}

type BatchReserve struct {
	OrderID    string
	Lines      int
	ReservedAt uint64
	Generation uint64
}

type Reservation struct {
	MaterialID string
	Quantity   int
	Orders     int
	Generation uint64
}

type MaterialStamp struct {
	MaterialID string
	Budget     int
	Reserved   int
	Available  int
	Orders     int
}

type Completion struct {
	OrderID    string
	RecipeID   string
	Output     int
	Consumed   []MaterialLine
	Clock      uint64
	Order      uint64
	Generation uint64
}

type BatchComplete struct {
	Completed  int
	Clock      uint64
	Generation uint64
}

type QueueEntry struct {
	OrderID  string
	RecipeID string
	Priority int
	Sequence uint64
	Position int
}

type CraftEvent struct {
	OrderID string
	Kind    string
	Order   uint64
	Clock   uint64
}

type CompactResult struct {
	Freed          int
	Remaining      int
	Tracked        int
	ReservedOrders int
}

type IndexStamp struct {
	Generation uint64
	Clock      uint64
	Tracked    int
	Pending    int
}

type orderRecord struct {
	orderID    string
	recipeID   string
	priority   int
	sequence   uint64
	state      OrderState
	enqueuedAt uint64
	settledAt  uint64
	settleSeq  uint64
	lines      []MaterialLine
}

type materialAccount struct {
	budget   int
	reserved int
	orders   int
	explicit bool
}

type CraftQueueLedger struct {
	mu                 sync.Mutex
	cfg                Config
	clock              uint64
	generation         uint64
	sequence           uint64
	settleOrder        uint64
	records            map[string]*orderRecord
	buckets            map[int][]*orderRecord
	materials          map[string]*materialAccount
	shells             []*orderRecord
	events             []CraftEvent
	stats              Stats
	pendingCount       int
	reservedOrderCount int
}

func NewCraftQueueLedger(cfg Config) *CraftQueueLedger {
	cfg = normalizeCraftConfig(cfg)
	return &CraftQueueLedger{
		cfg:        cfg,
		generation: 1,
		records:    make(map[string]*orderRecord),
		buckets:    make(map[int][]*orderRecord),
		materials:  make(map[string]*materialAccount),
	}
}

func (l *CraftQueueLedger) Config() Config {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

func (l *CraftQueueLedger) Configure(cfg Config) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := validateCraftConfig(cfg); err != nil {
		return err
	}
	l.cfg = cfg
	if len(l.events) > cfg.MaxTracked {
		l.events = l.events[len(l.events)-cfg.MaxTracked:]
	}
	return nil
}

func (l *CraftQueueLedger) Clock() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.clock
}

func (l *CraftQueueLedger) Generation() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.generation
}

func (l *CraftQueueLedger) Tick(now uint64) (uint64, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now < l.clock {
		return 0, ErrClockRegression
	}
	l.clock = now
	return now, nil
}

func (l *CraftQueueLedger) SetMaterialBudget(materialID string, budget int) (MaterialStamp, error) {
	if !validCraftToken(materialID, MaxMaterialIDLength) {
		return MaterialStamp{}, ErrInvalidMaterial
	}
	if budget < 1 || budget > MaxMaterialBudget {
		return MaterialStamp{}, ErrBadConfig
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	account := l.materials[materialID]
	if account == nil {
		account = &materialAccount{budget: budget, explicit: true}
		l.materials[materialID] = account
	}
	if account.reserved > budget {
		return MaterialStamp{}, ErrBudgetExhausted
	}
	account.budget = budget
	account.explicit = true
	return materialStamp(materialID, account), nil
}

func (l *CraftQueueLedger) Enqueue(spec CraftSpec) (OrderStamp, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if err := validateCraftSpec(spec, l.cfg.PriorityLevels); err != nil {
		l.stats.Invalid++
		return OrderStamp{}, err
	}
	if l.records[spec.OrderID] != nil {
		l.stats.Duplicates++
		return OrderStamp{}, ErrOrderExists
	}
	if len(l.records) >= l.cfg.MaxTracked {
		return OrderStamp{}, ErrCapacity
	}
	if err := checkReservationBudgetLocked(l.materials, l.cfg.MaterialBudget, spec.Materials); err != nil {
		l.stats.BudgetRejects++
		return OrderStamp{}, err
	}

	sequence := l.sequence + 1
	record := &orderRecord{
		orderID:    spec.OrderID,
		recipeID:   spec.RecipeID,
		priority:   spec.Priority,
		sequence:   sequence,
		state:      OrderPending,
		enqueuedAt: l.clock,
		lines:      cloneMaterialLines(spec.Materials),
	}
	applyReservationLocked(l.materials, l.cfg.MaterialBudget, record.lines)

	l.sequence = sequence
	l.records[record.orderID] = record
	appendBucketLocked(l.buckets, record)
	l.pendingCount++
	l.reservedOrderCount++
	l.stats.Enqueued++
	appendEventLocked(&l.events, l.cfg.MaxTracked, CraftEvent{
		OrderID: record.orderID,
		Kind:    "enqueue",
		Order:   record.sequence,
		Clock:   l.clock,
	})
	return orderStamp(record), nil
}

func (l *CraftQueueLedger) EnqueueBatch(specs []CraftSpec) (BatchEnqueue, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if len(specs) == 0 {
		return BatchEnqueue{Generation: l.generation}, nil
	}

	seenOrders := make(map[string]struct{}, len(specs))
	for index := range specs {
		spec := specs[index]
		if err := validateCraftSpec(spec, l.cfg.PriorityLevels); err != nil {
			l.stats.Invalid++
			return BatchEnqueue{}, err
		}
		if _, duplicated := seenOrders[spec.OrderID]; duplicated {
			l.stats.Duplicates++
			return BatchEnqueue{}, ErrDuplicateInBatch
		}
		seenOrders[spec.OrderID] = struct{}{}
		if l.records[spec.OrderID] != nil {
			l.stats.Duplicates++
			return BatchEnqueue{}, ErrOrderExists
		}
	}
	if len(l.records)+len(specs) > l.cfg.MaxTracked {
		return BatchEnqueue{}, ErrCapacity
	}

	addedQuantity := make(map[string]int)
	for _, spec := range specs {
		for _, line := range spec.Materials {
			addedQuantity[line.MaterialID] += line.Quantity
		}
	}
	for materialID, quantity := range addedQuantity {
		account := l.materials[materialID]
		budget := l.cfg.MaterialBudget
		reserved := 0
		if account != nil {
			budget = account.budget
			reserved = account.reserved
		}
		if reserved+quantity > budget {
			l.stats.BudgetRejects++
			return BatchEnqueue{}, ErrBudgetExhausted
		}
	}

	startSequence := l.sequence
	for index := range specs {
		spec := specs[index]
		sequence := startSequence + uint64(index+1)
		record := &orderRecord{
			orderID:    spec.OrderID,
			recipeID:   spec.RecipeID,
			priority:   spec.Priority,
			sequence:   sequence,
			state:      OrderPending,
			enqueuedAt: l.clock,
			lines:      cloneMaterialLines(spec.Materials),
		}
		applyReservationLocked(l.materials, l.cfg.MaterialBudget, record.lines)
		l.records[record.orderID] = record
		appendBucketLocked(l.buckets, record)
		l.pendingCount++
		l.reservedOrderCount++
		l.stats.Enqueued++
		appendEventLocked(&l.events, l.cfg.MaxTracked, CraftEvent{
			OrderID: record.orderID,
			Kind:    "enqueue",
			Order:   record.sequence,
			Clock:   l.clock,
		})
	}
	l.sequence = startSequence + uint64(len(specs))
	return BatchEnqueue{Enqueued: len(specs), Generation: l.generation}, nil
}

func (l *CraftQueueLedger) ReserveMore(orderID string, lines []MaterialLine) (BatchReserve, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	record := l.records[orderID]
	if record == nil {
		l.stats.ReserveRejects++
		return BatchReserve{}, ErrOrderUnknown
	}
	if record.state != OrderPending {
		l.stats.ReserveRejects++
		return BatchReserve{}, ErrOrderSettled
	}
	if len(lines) == 0 {
		l.stats.ReserveRejects++
		return BatchReserve{}, ErrInvalidMaterial
	}

	seen := make(map[string]struct{}, len(lines))
	deltas := make([]MaterialLine, 0, len(lines))
	for _, line := range lines {
		if !validCraftToken(line.MaterialID, MaxMaterialIDLength) {
			l.stats.ReserveRejects++
			return BatchReserve{}, ErrInvalidMaterial
		}
		if line.Quantity < 1 || line.Quantity > MaxMaterialQuantity {
			l.stats.ReserveRejects++
			return BatchReserve{}, ErrInvalidQuantity
		}
		if _, duplicated := seen[line.MaterialID]; duplicated {
			l.stats.ReserveRejects++
			return BatchReserve{}, ErrDuplicateMaterial
		}
		seen[line.MaterialID] = struct{}{}
		deltas = append(deltas, line)
	}

	for _, line := range deltas {
		account := l.materials[line.MaterialID]
		budget := l.cfg.MaterialBudget
		reserved := 0
		if account != nil {
			budget = account.budget
			reserved = account.reserved
		}
		if reserved+line.Quantity > budget {
			l.stats.ReserveRejects++
			return BatchReserve{}, ErrBudgetExhausted
		}
	}

	for _, line := range deltas {
		account := l.materials[line.MaterialID]
		if account == nil {
			account = &materialAccount{budget: l.cfg.MaterialBudget}
			l.materials[line.MaterialID] = account
		}
		account.reserved += line.Quantity

		merged := false
		for index := range record.lines {
			if record.lines[index].MaterialID == line.MaterialID {
				record.lines[index].Quantity += line.Quantity
				merged = true
				break
			}
		}
		if !merged {
			record.lines = append(record.lines, MaterialLine{MaterialID: line.MaterialID, Quantity: line.Quantity})
			account.orders++
		}
	}

	l.stats.Reserves++
	appendEventLocked(&l.events, l.cfg.MaxTracked, CraftEvent{
		OrderID: record.orderID,
		Kind:    "reserve",
		Order:   record.sequence,
		Clock:   l.clock,
	})
	return BatchReserve{
		OrderID:    record.orderID,
		Lines:      len(lines),
		ReservedAt: l.clock,
		Generation: l.generation,
	}, nil
}

func (l *CraftQueueLedger) Complete(orderID string) (Completion, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	record := l.records[orderID]
	if record == nil {
		l.stats.SettleRejects++
		return Completion{}, ErrOrderUnknown
	}
	if record.state != OrderPending {
		l.stats.SettleRejects++
		return Completion{}, ErrOrderSettled
	}

	l.settleOrder++
	_, completion := l.applySettlementLocked(record, OrderCompleted, l.settleOrder)
	return completion, nil
}

func (l *CraftQueueLedger) CompleteBatch(orderIDs []string) (BatchComplete, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if len(orderIDs) == 0 {
		return BatchComplete{Clock: l.clock, Generation: l.generation}, nil
	}

	seen := make(map[string]struct{}, len(orderIDs))
	for _, orderID := range orderIDs {
		if _, duplicated := seen[orderID]; duplicated {
			l.stats.SettleRejects++
			return BatchComplete{}, ErrDuplicateInBatch
		}
		seen[orderID] = struct{}{}
	}
	for _, orderID := range orderIDs {
		record := l.records[orderID]
		if record == nil {
			l.stats.SettleRejects++
			return BatchComplete{}, ErrOrderUnknown
		}
		if record.state != OrderPending {
			l.stats.SettleRejects++
			return BatchComplete{}, ErrOrderSettled
		}
	}

	l.settleOrder++
	settleSequence := l.settleOrder
	for _, orderID := range orderIDs {
		l.applySettlementLocked(l.records[orderID], OrderCompleted, settleSequence)
	}
	return BatchComplete{Completed: len(orderIDs), Clock: l.clock, Generation: l.generation}, nil
}

func (l *CraftQueueLedger) Cancel(orderID string) (OrderStamp, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	record := l.records[orderID]
	if record == nil {
		l.stats.SettleRejects++
		return OrderStamp{}, ErrOrderUnknown
	}
	if record.state != OrderPending {
		l.stats.SettleRejects++
		return OrderStamp{}, ErrOrderSettled
	}

	l.settleOrder++
	stamp, _ := l.applySettlementLocked(record, OrderCancelled, l.settleOrder)
	return stamp, nil
}

func (l *CraftQueueLedger) Status(orderID string) (OrderStamp, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	record := l.records[orderID]
	if record == nil {
		return OrderStamp{}, ErrOrderUnknown
	}
	return orderStamp(record), nil
}

func (l *CraftQueueLedger) Position(orderID string) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	record := l.records[orderID]
	if record == nil {
		return 0, ErrOrderUnknown
	}
	if record.state != OrderPending {
		return 0, ErrOrderSettled
	}

	position := 0
	for priority := 0; priority < record.priority; priority++ {
		position += len(l.buckets[priority])
	}
	bucket := l.buckets[record.priority]
	for index, candidate := range bucket {
		if candidate == record {
			return position + index + 1, nil
		}
	}
	return 0, ErrInconsistent
}

func (l *CraftQueueLedger) PeekQueue(limit int) ([]QueueEntry, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if limit <= 0 {
		return []QueueEntry{}, nil
	}
	entries := make([]QueueEntry, 0, min(limit, l.pendingCount))
	position := 0
	for priority := 0; priority < MaxPriorityLevels; priority++ {
		for _, record := range l.buckets[priority] {
			position++
			entries = append(entries, QueueEntry{
				OrderID:  record.orderID,
				RecipeID: record.recipeID,
				Priority: record.priority,
				Sequence: record.sequence,
				Position: position,
			})
			if len(entries) == limit {
				return entries, nil
			}
		}
	}
	return entries, nil
}

func (l *CraftQueueLedger) ReservedOf(materialID string) (MaterialStamp, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	account := l.materials[materialID]
	if account == nil {
		return MaterialStamp{}, ErrMaterialUnknown
	}
	return materialStamp(materialID, account), nil
}

func (l *CraftQueueLedger) MaterialsOf(orderID string) ([]MaterialLine, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	record := l.records[orderID]
	if record == nil {
		return nil, ErrOrderUnknown
	}
	return cloneMaterialLines(record.lines), nil
}

func (l *CraftQueueLedger) Available(materialID string) (int, error) {
	stamp, err := l.ReservedOf(materialID)
	if err != nil {
		return 0, err
	}
	return stamp.Available, nil
}

func (l *CraftQueueLedger) RecentEvents(limit int) ([]CraftEvent, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if limit <= 0 {
		return []CraftEvent{}, nil
	}
	count := min(limit, len(l.events))
	events := make([]CraftEvent, count)
	for index := 0; index < count; index++ {
		events[index] = l.events[len(l.events)-1-index]
	}
	return events, nil
}

func (l *CraftQueueLedger) RotateIndex() (IndexStamp, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.generation++
	return IndexStamp{
		Generation: l.generation,
		Clock:      l.clock,
		Tracked:    len(l.records),
		Pending:    l.pendingCount,
	}, nil
}

func (l *CraftQueueLedger) Compact() (CompactResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	freed := min(l.cfg.CompactBatch, len(l.shells))
	for index := 0; index < freed; index++ {
		record := l.shells[index]
		delete(l.records, record.orderID)
		l.shells[index] = nil
	}
	l.shells = l.shells[freed:]
	for priority, bucket := range l.buckets {
		if len(bucket) == 0 {
			delete(l.buckets, priority)
		}
	}
	l.stats.Compactions++
	return CompactResult{
		Freed:          freed,
		Remaining:      len(l.shells),
		Tracked:        len(l.records),
		ReservedOrders: l.reservedOrderCount,
	}, nil
}

func (l *CraftQueueLedger) Capacity() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg.MaxTracked
}

func (l *CraftQueueLedger) TrackedCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.records)
}

func (l *CraftQueueLedger) PendingCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.pendingCount
}

func (l *CraftQueueLedger) ReservedOrderCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.reservedOrderCount
}

func (l *CraftQueueLedger) Stats() Stats {
	l.mu.Lock()
	defer l.mu.Unlock()
	stats := l.stats
	stats.Clock = l.clock
	stats.Generation = l.generation
	stats.Tracked = len(l.records)
	stats.Pending = l.pendingCount
	stats.ReservedOrders = l.reservedOrderCount
	return stats
}

func (l *CraftQueueLedger) Verify() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.verifyLocked()
}

func normalizeCraftConfig(cfg Config) Config {
	if cfg.MaxTracked <= 0 {
		cfg.MaxTracked = DefaultMaxTracked
	}
	if cfg.MaxTracked > MaxTrackedOrders {
		cfg.MaxTracked = MaxTrackedOrders
	}
	if cfg.MaterialBudget <= 0 {
		cfg.MaterialBudget = DefaultMaterialBudget
	}
	if cfg.MaterialBudget > MaxMaterialBudget {
		cfg.MaterialBudget = MaxMaterialBudget
	}
	if cfg.PriorityLevels <= 0 {
		cfg.PriorityLevels = DefaultPriorityLevels
	}
	if cfg.PriorityLevels > MaxPriorityLevels {
		cfg.PriorityLevels = MaxPriorityLevels
	}
	if cfg.CompactBatch <= 0 {
		cfg.CompactBatch = DefaultCompactBatch
	}
	if cfg.CompactBatch > MaxCompactBatch {
		cfg.CompactBatch = MaxCompactBatch
	}
	return cfg
}

func validateCraftConfig(cfg Config) error {
	if cfg.MaxTracked < 1 || cfg.MaxTracked > MaxTrackedOrders {
		return ErrBadConfig
	}
	if cfg.MaterialBudget < 1 || cfg.MaterialBudget > MaxMaterialBudget {
		return ErrBadConfig
	}
	if cfg.PriorityLevels < 1 || cfg.PriorityLevels > MaxPriorityLevels {
		return ErrBadConfig
	}
	if cfg.CompactBatch < 1 || cfg.CompactBatch > MaxCompactBatch {
		return ErrBadConfig
	}
	return nil
}

func validCraftToken(value string, maxLength int) bool {
	if len(value) == 0 || len(value) > maxLength {
		return false
	}
	for index := 0; index < len(value); index++ {
		character := value[index]
		switch {
		case character >= 'a' && character <= 'z':
		case character >= '0' && character <= '9':
		case character == '-' || character == '_':
		default:
			return false
		}
	}
	return true
}

func validateCraftSpec(spec CraftSpec, priorityLevels int) error {
	if !validCraftToken(spec.OrderID, MaxOrderIDLength) {
		return ErrInvalidOrder
	}
	if !validCraftToken(spec.RecipeID, MaxRecipeIDLength) {
		return ErrInvalidRecipe
	}
	if spec.Priority < 0 || spec.Priority >= priorityLevels {
		return ErrInvalidPriority
	}
	if len(spec.Materials) == 0 {
		return ErrInvalidMaterial
	}

	var seen map[string]struct{}
	for _, line := range spec.Materials {
		if !validCraftToken(line.MaterialID, MaxMaterialIDLength) {
			return ErrInvalidMaterial
		}
		if line.Quantity < 1 || line.Quantity > MaxMaterialQuantity {
			return ErrInvalidQuantity
		}
		if len(spec.Materials) > 1 {
			if seen == nil {
				seen = make(map[string]struct{}, len(spec.Materials))
			}
			if _, duplicated := seen[line.MaterialID]; duplicated {
				return ErrDuplicateMaterial
			}
			seen[line.MaterialID] = struct{}{}
		}
	}
	return nil
}

func cloneMaterialLines(lines []MaterialLine) []MaterialLine {
	return append(make([]MaterialLine, 0, len(lines)), lines...)
}

func materialStamp(materialID string, account *materialAccount) MaterialStamp {
	return MaterialStamp{
		MaterialID: materialID,
		Budget:     account.budget,
		Reserved:   account.reserved,
		Available:  account.budget - account.reserved,
		Orders:     account.orders,
	}
}

func checkReservationBudgetLocked(accounts map[string]*materialAccount, defaultBudget int, lines []MaterialLine) error {
	for _, line := range lines {
		account := accounts[line.MaterialID]
		budget := defaultBudget
		reserved := 0
		if account != nil {
			budget = account.budget
			reserved = account.reserved
		}
		if reserved+line.Quantity > budget {
			return ErrBudgetExhausted
		}
	}
	return nil
}

func applyReservationLocked(accounts map[string]*materialAccount, defaultBudget int, lines []MaterialLine) {
	for _, line := range lines {
		account := accounts[line.MaterialID]
		if account == nil {
			account = &materialAccount{budget: defaultBudget}
			accounts[line.MaterialID] = account
		}
		account.reserved += line.Quantity
		account.orders++
	}
}

func appendBucketLocked(buckets map[int][]*orderRecord, record *orderRecord) {
	buckets[record.priority] = append(buckets[record.priority], record)
}

func removeRecordFromBucketLocked(buckets map[int][]*orderRecord, record *orderRecord) {
	bucket := buckets[record.priority]
	for index, candidate := range bucket {
		if candidate == record {
			bucket = append(bucket[:index], bucket[index+1:]...)
			break
		}
	}
	buckets[record.priority] = bucket
}

func appendEventLocked(events *[]CraftEvent, maxEvents int, event CraftEvent) {
	*events = append(*events, event)
	if len(*events) > maxEvents {
		*events = (*events)[len(*events)-maxEvents:]
	}
}

func orderStamp(record *orderRecord) OrderStamp {
	return OrderStamp{
		OrderID:    record.orderID,
		RecipeID:   record.recipeID,
		Priority:   record.priority,
		Sequence:   record.sequence,
		State:      record.state,
		EnqueuedAt: record.enqueuedAt,
		SettledAt:  record.settledAt,
	}
}

func (l *CraftQueueLedger) applySettlementLocked(record *orderRecord, state OrderState, settleSequence uint64) (OrderStamp, Completion) {
	clock := l.clock
	record.state = state
	record.settledAt = clock
	record.settleSeq = settleSequence

	removeRecordFromBucketLocked(l.buckets, record)
	for _, line := range record.lines {
		account := l.materials[line.MaterialID]
		if account != nil {
			account.reserved -= line.Quantity
			account.orders--
		}
	}
	l.pendingCount--
	l.reservedOrderCount--
	l.shells = append(l.shells, record)

	kind := "complete"
	if state == OrderCancelled {
		kind = "cancel"
		l.stats.Cancels++
	} else {
		l.stats.Completions++
	}
	appendEventLocked(&l.events, l.cfg.MaxTracked, CraftEvent{
		OrderID: record.orderID,
		Kind:    kind,
		Order:   settleSequence,
		Clock:   clock,
	})

	stamp := orderStamp(record)
	completion := Completion{
		OrderID:    record.orderID,
		RecipeID:   record.recipeID,
		Output:     1,
		Consumed:   cloneMaterialLines(record.lines),
		Clock:      clock,
		Order:      settleSequence,
		Generation: l.generation,
	}
	return stamp, completion
}

func (l *CraftQueueLedger) verifyLocked() error {
	if err := validateCraftConfig(l.cfg); err != nil {
		return ErrInconsistent
	}
	if l.generation == 0 {
		return ErrInconsistent
	}

	bucketMembers := make(map[string]struct{})
	bucketPending := 0
	for priority, bucket := range l.buckets {
		if priority < 0 || priority >= MaxPriorityLevels {
			return ErrInconsistent
		}
		var previousSequence uint64
		for _, record := range bucket {
			if record == nil || record.state != OrderPending || record.priority != priority {
				return ErrInconsistent
			}
			if record.sequence <= previousSequence {
				return ErrInconsistent
			}
			previousSequence = record.sequence
			if l.records[record.orderID] != record {
				return ErrInconsistent
			}
			if _, duplicated := bucketMembers[record.orderID]; duplicated {
				return ErrInconsistent
			}
			bucketMembers[record.orderID] = struct{}{}
			bucketPending++
		}
	}

	calculatedReserved := make(map[string]int)
	calculatedOrders := make(map[string]int)
	seenSequences := make(map[uint64]struct{})
	pendingCount := 0
	settledCount := 0
	var maximumSequence uint64
	var maximumSettleSequence uint64

	for orderID, record := range l.records {
		if record == nil || record.orderID != orderID {
			return ErrInconsistent
		}
		if !validCraftToken(orderID, MaxOrderIDLength) || !validCraftToken(record.recipeID, MaxRecipeIDLength) {
			return ErrInconsistent
		}
		if record.sequence == 0 || record.sequence > l.sequence {
			return ErrInconsistent
		}
		if _, duplicated := seenSequences[record.sequence]; duplicated {
			return ErrInconsistent
		}
		seenSequences[record.sequence] = struct{}{}
		if record.sequence > maximumSequence {
			maximumSequence = record.sequence
		}
		if record.priority < 0 || record.priority >= MaxPriorityLevels {
			return ErrInconsistent
		}
		if record.state < OrderPending || record.state > OrderCancelled || len(record.lines) == 0 {
			return ErrInconsistent
		}

		seenMaterials := make(map[string]struct{}, len(record.lines))
		for _, line := range record.lines {
			if !validCraftToken(line.MaterialID, MaxMaterialIDLength) || line.Quantity <= 0 {
				return ErrInconsistent
			}
			if _, duplicated := seenMaterials[line.MaterialID]; duplicated {
				return ErrInconsistent
			}
			seenMaterials[line.MaterialID] = struct{}{}
			if record.state == OrderPending {
				calculatedReserved[line.MaterialID] += line.Quantity
				calculatedOrders[line.MaterialID]++
			}
		}

		switch record.state {
		case OrderPending:
			pendingCount++
			if record.settleSeq != 0 {
				return ErrInconsistent
			}
			if _, present := bucketMembers[orderID]; !present {
				return ErrInconsistent
			}
		case OrderCompleted, OrderCancelled:
			settledCount++
			if record.settleSeq == 0 || record.settleSeq > l.settleOrder {
				return ErrInconsistent
			}
			if record.settleSeq > maximumSettleSequence {
				maximumSettleSequence = record.settleSeq
			}
			if _, present := bucketMembers[orderID]; present {
				return ErrInconsistent
			}
		}
	}

	if l.sequence < maximumSequence || l.settleOrder < maximumSettleSequence {
		return ErrInconsistent
	}
	if pendingCount != l.pendingCount || bucketPending != pendingCount || l.reservedOrderCount != pendingCount {
		return ErrInconsistent
	}
	if len(bucketMembers) != pendingCount {
		return ErrInconsistent
	}

	for materialID, account := range l.materials {
		if account == nil || !validCraftToken(materialID, MaxMaterialIDLength) {
			return ErrInconsistent
		}
		if account.budget < 1 || account.budget > MaxMaterialBudget || account.reserved < 0 || account.orders < 0 {
			return ErrInconsistent
		}
		if account.reserved != calculatedReserved[materialID] || account.orders != calculatedOrders[materialID] {
			return ErrInconsistent
		}
		if account.reserved > account.budget {
			return ErrInconsistent
		}
	}
	for materialID := range calculatedReserved {
		if l.materials[materialID] == nil {
			return ErrInconsistent
		}
	}

	if len(l.shells) != settledCount {
		return ErrInconsistent
	}
	var previousSettle uint64
	var previousSequence uint64
	for _, record := range l.shells {
		if record == nil || l.records[record.orderID] != record {
			return ErrInconsistent
		}
		if record.state != OrderCompleted && record.state != OrderCancelled {
			return ErrInconsistent
		}
		if record.settleSeq < previousSettle {
			return ErrInconsistent
		}
		if record.settleSeq == previousSettle && record.sequence < previousSequence {
			return ErrInconsistent
		}
		previousSettle = record.settleSeq
		previousSequence = record.sequence
	}

	if len(l.events) > l.cfg.MaxTracked {
		return ErrInconsistent
	}
	for _, event := range l.events {
		switch event.Kind {
		case "enqueue", "reserve", "complete", "cancel":
		default:
			return ErrInconsistent
		}
	}
	return nil
}

const (
	snapshotFormat  = "craft-queue-ledger-snapshot"
	snapshotVersion = 1
)

type snapshotOrderDTO struct {
	OrderID    string         `json:"order_id"`
	RecipeID   string         `json:"recipe_id"`
	Priority   int            `json:"priority"`
	Sequence   uint64         `json:"sequence"`
	State      OrderState     `json:"state"`
	EnqueuedAt uint64         `json:"enqueued_at"`
	SettledAt  uint64         `json:"settled_at"`
	SettleSeq  uint64         `json:"settle_seq"`
	Lines      []MaterialLine `json:"lines"`
}

type snapshotBucketDTO struct {
	Priority int      `json:"priority"`
	OrderIDs []string `json:"order_ids"`
}

type snapshotMaterialDTO struct {
	MaterialID string `json:"material_id"`
	Budget     int    `json:"budget"`
	Reserved   int    `json:"reserved"`
	Orders     int    `json:"orders"`
	Explicit   bool   `json:"explicit"`
}

type snapshotDataDTO struct {
	Format      string                `json:"format"`
	Version     int                   `json:"version"`
	Config      Config                `json:"config"`
	Clock       uint64                `json:"clock"`
	Generation  uint64                `json:"generation"`
	Sequence    uint64                `json:"sequence"`
	SettleOrder uint64                `json:"settle_order"`
	Stats       Stats                 `json:"stats"`
	Records     []snapshotOrderDTO    `json:"records"`
	Buckets     []snapshotBucketDTO   `json:"buckets"`
	Materials   []snapshotMaterialDTO `json:"materials"`
	Shells      []string              `json:"shells"`
	Events      []CraftEvent          `json:"events"`
}

type snapshotEnvelope struct {
	Format   string          `json:"format"`
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	Data     json.RawMessage `json:"data"`
}

func (l *CraftQueueLedger) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	dto := l.buildSnapshotDTO()
	payload, err := json.Marshal(dto)
	if err != nil {
		return nil, fmt.Errorf("encode craft queue snapshot: %w", err)
	}
	checksum := sha256.Sum256(payload)
	envelope := snapshotEnvelope{
		Format:   snapshotFormat,
		Version:  snapshotVersion,
		Checksum: hex.EncodeToString(checksum[:]),
		Data:     payload,
	}
	image, err := json.Marshal(envelope)
	if err != nil {
		return nil, fmt.Errorf("encode craft queue snapshot envelope: %w", err)
	}
	return image, nil
}

func (l *CraftQueueLedger) Restore(data []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if len(data) == 0 {
		return fmt.Errorf("%w: empty snapshot", ErrBadSnapshot)
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return fmt.Errorf("%w: envelope decode: %v", ErrBadSnapshot, err)
	}
	if envelope.Format != snapshotFormat || envelope.Version != snapshotVersion || len(envelope.Data) == 0 {
		return fmt.Errorf("%w: unsupported snapshot envelope", ErrBadSnapshot)
	}

	digest := sha256.Sum256(envelope.Data)
	expectedChecksum, err := hex.DecodeString(envelope.Checksum)
	if err != nil || len(expectedChecksum) != sha256.Size ||
		subtle.ConstantTimeCompare(expectedChecksum, digest[:]) != 1 {
		return fmt.Errorf("%w: checksum mismatch", ErrBadSnapshot)
	}

	var dto snapshotDataDTO
	if err := json.Unmarshal(envelope.Data, &dto); err != nil {
		return fmt.Errorf("%w: payload decode: %v", ErrBadSnapshot, err)
	}
	if dto.Format != snapshotFormat || dto.Version != snapshotVersion {
		return fmt.Errorf("%w: unsupported snapshot payload", ErrBadSnapshot)
	}

	candidate, err := buildRestoredLedger(&dto)
	if err != nil {
		return err
	}
	if err := candidate.verifyLocked(); err != nil {
		return fmt.Errorf("%w: inconsistent snapshot: %v", ErrBadSnapshot, err)
	}

	l.cfg = candidate.cfg
	l.clock = candidate.clock
	l.generation = candidate.generation
	l.sequence = candidate.sequence
	l.settleOrder = candidate.settleOrder
	l.records = candidate.records
	l.buckets = candidate.buckets
	l.materials = candidate.materials
	l.shells = candidate.shells
	l.events = candidate.events
	l.pendingCount = candidate.pendingCount
	l.reservedOrderCount = candidate.reservedOrderCount
	l.stats = candidate.stats
	l.stats.Restores++
	return nil
}

func (l *CraftQueueLedger) buildSnapshotDTO() snapshotDataDTO {
	orderedRecords := make([]*orderRecord, 0, len(l.records))
	for _, record := range l.records {
		orderedRecords = append(orderedRecords, record)
	}
	sort.Slice(orderedRecords, func(i, j int) bool {
		return orderedRecords[i].sequence < orderedRecords[j].sequence
	})

	records := make([]snapshotOrderDTO, 0, len(orderedRecords))
	for _, record := range orderedRecords {
		records = append(records, snapshotOrderDTO{
			OrderID:    record.orderID,
			RecipeID:   record.recipeID,
			Priority:   record.priority,
			Sequence:   record.sequence,
			State:      record.state,
			EnqueuedAt: record.enqueuedAt,
			SettledAt:  record.settledAt,
			SettleSeq:  record.settleSeq,
			Lines:      cloneMaterialLines(record.lines),
		})
	}

	buckets := make([]snapshotBucketDTO, 0, len(l.buckets))
	for priority := 0; priority < MaxPriorityLevels; priority++ {
		bucket := l.buckets[priority]
		if len(bucket) == 0 {
			continue
		}
		orderIDs := make([]string, 0, len(bucket))
		for _, record := range bucket {
			orderIDs = append(orderIDs, record.orderID)
		}
		buckets = append(buckets, snapshotBucketDTO{Priority: priority, OrderIDs: orderIDs})
	}

	materialIDs := make([]string, 0, len(l.materials))
	for materialID := range l.materials {
		materialIDs = append(materialIDs, materialID)
	}
	sort.Strings(materialIDs)
	materials := make([]snapshotMaterialDTO, 0, len(materialIDs))
	for _, materialID := range materialIDs {
		account := l.materials[materialID]
		materials = append(materials, snapshotMaterialDTO{
			MaterialID: materialID,
			Budget:     account.budget,
			Reserved:   account.reserved,
			Orders:     account.orders,
			Explicit:   account.explicit,
		})
	}

	shells := make([]string, 0, len(l.shells))
	for _, record := range l.shells {
		shells = append(shells, record.orderID)
	}

	stats := l.stats
	stats.Clock = l.clock
	stats.Generation = l.generation
	stats.Tracked = len(l.records)
	stats.Pending = l.pendingCount
	stats.ReservedOrders = l.reservedOrderCount

	return snapshotDataDTO{
		Format:      snapshotFormat,
		Version:     snapshotVersion,
		Config:      l.cfg,
		Clock:       l.clock,
		Generation:  l.generation,
		Sequence:    l.sequence,
		SettleOrder: l.settleOrder,
		Stats:       stats,
		Records:     records,
		Buckets:     buckets,
		Materials:   materials,
		Shells:      shells,
		Events:      append([]CraftEvent(nil), l.events...),
	}
}

func buildRestoredLedger(dto *snapshotDataDTO) (*CraftQueueLedger, error) {
	if err := validateCraftConfig(dto.Config); err != nil {
		return nil, fmt.Errorf("%w: config: %v", ErrBadSnapshot, err)
	}

	ledger := NewCraftQueueLedger(dto.Config)
	ledger.clock = dto.Clock
	ledger.generation = dto.Generation
	ledger.sequence = dto.Sequence
	ledger.settleOrder = dto.SettleOrder
	ledger.stats = dto.Stats
	ledger.events = append([]CraftEvent(nil), dto.Events...)

	ledger.records = make(map[string]*orderRecord, len(dto.Records))
	sequences := make(map[uint64]struct{}, len(dto.Records))
	for _, item := range dto.Records {
		if !validCraftToken(item.OrderID, MaxOrderIDLength) || !validCraftToken(item.RecipeID, MaxRecipeIDLength) {
			return nil, fmt.Errorf("%w: invalid order identity", ErrBadSnapshot)
		}
		if _, exists := ledger.records[item.OrderID]; exists {
			return nil, fmt.Errorf("%w: duplicate order %q", ErrBadSnapshot, item.OrderID)
		}
		if item.Sequence == 0 {
			return nil, fmt.Errorf("%w: invalid sequence", ErrBadSnapshot)
		}
		if _, duplicated := sequences[item.Sequence]; duplicated {
			return nil, fmt.Errorf("%w: duplicate sequence", ErrBadSnapshot)
		}
		sequences[item.Sequence] = struct{}{}

		lines := make([]MaterialLine, len(item.Lines))
		copy(lines, item.Lines)
		ledger.records[item.OrderID] = &orderRecord{
			orderID:    item.OrderID,
			recipeID:   item.RecipeID,
			priority:   item.Priority,
			sequence:   item.Sequence,
			state:      item.State,
			enqueuedAt: item.EnqueuedAt,
			settledAt:  item.SettledAt,
			settleSeq:  item.SettleSeq,
			lines:      lines,
		}
		if item.State == OrderPending {
			ledger.pendingCount++
		}
	}
	ledger.reservedOrderCount = ledger.pendingCount

	ledger.buckets = make(map[int][]*orderRecord, len(dto.Buckets))
	for _, bucketDTO := range dto.Buckets {
		if bucketDTO.Priority < 0 || bucketDTO.Priority >= MaxPriorityLevels {
			return nil, fmt.Errorf("%w: invalid bucket priority", ErrBadSnapshot)
		}
		bucket := make([]*orderRecord, 0, len(bucketDTO.OrderIDs))
		for _, orderID := range bucketDTO.OrderIDs {
			record := ledger.records[orderID]
			if record == nil {
				return nil, fmt.Errorf("%w: bucket references unknown order", ErrBadSnapshot)
			}
			bucket = append(bucket, record)
		}
		ledger.buckets[bucketDTO.Priority] = bucket
	}

	ledger.materials = make(map[string]*materialAccount, len(dto.Materials))
	for _, materialDTO := range dto.Materials {
		if !validCraftToken(materialDTO.MaterialID, MaxMaterialIDLength) {
			return nil, fmt.Errorf("%w: invalid material identity", ErrBadSnapshot)
		}
		if _, exists := ledger.materials[materialDTO.MaterialID]; exists {
			return nil, fmt.Errorf("%w: duplicate material account", ErrBadSnapshot)
		}
		ledger.materials[materialDTO.MaterialID] = &materialAccount{
			budget:   materialDTO.Budget,
			reserved: materialDTO.Reserved,
			orders:   materialDTO.Orders,
			explicit: materialDTO.Explicit,
		}
	}

	ledger.shells = make([]*orderRecord, 0, len(dto.Shells))
	for _, orderID := range dto.Shells {
		record := ledger.records[orderID]
		if record == nil {
			return nil, fmt.Errorf("%w: shell references unknown order", ErrBadSnapshot)
		}
		ledger.shells = append(ledger.shells, record)
	}

	return ledger, nil
}
