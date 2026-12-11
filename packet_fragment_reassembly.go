package task

import (
	"errors"
	"slices"
	"sync"
)

// ErrNotImplemented marks every operation whose behaviour still has to be
// supplied.
var ErrNotImplemented = errors.New("not implemented")

// Errors reported by the fragment reassembly table.
var (
	ErrConfig            = errors.New("invalid reassembly config")
	ErrArgument          = errors.New("invalid reassembly argument")
	ErrUnknownMessage    = errors.New("unknown message")
	ErrDuplicateMessage  = errors.New("message already being reassembled")
	ErrMessageLimit      = errors.New("reassembly table full")
	ErrAlreadyDelivered  = errors.New("message already delivered")
	ErrDeliveredLimit    = errors.New("delivered table full")
	ErrDuplicateFragment = errors.New("fragment already received")
	ErrIncomplete        = errors.New("message still has gaps")
	ErrPlanLimit         = errors.New("delivery plan table full")
	ErrUnknownPlan       = errors.New("unknown delivery plan")
	ErrPlanActive        = errors.New("message already has an open delivery plan")
	ErrStaleGeneration   = errors.New("stale message generation")
	ErrSnapshot          = errors.New("malformed reassembly snapshot")
	ErrInvariant         = errors.New("reassembly table invariant violated")
)

const (
	fragmentBytes   = 8
	directScanCount = 1
)

// Config bounds one fragment reassembly table.
type Config struct {
	MaxMessages  int // messages that may be reassembled at once
	MaxFragments int // fragments one message may carry
	MaxPending   int // delivery plans that may be open at once
	MaxDelivered int // delivered messages that may be retained
	MaxScan      int // fragments one decision may inspect
}

// MessageView reports one message under reassembly.
type MessageView struct {
	Message    string
	Count      int
	Fragments  int
	Missing    int
	Delivered  bool
	Generation uint64
	Revision   uint64
}

// PushReceipt is the outcome of one accepted fragment.
type PushReceipt struct {
	Message    string
	Index      int
	Fragments  int
	Missing    int
	Generation uint64
	Scanned    int
	Revision   uint64
}

// DeliveryPlan is one staged delivery that has not been committed yet.
// Generation is the message generation the gap check was taken at.
type DeliveryPlan struct {
	ID         uint64
	Message    string
	Count      int
	Bytes      int
	Generation uint64
	Scanned    int
}

// DeliveryReceipt is the outcome of one committed or aborted delivery.
type DeliveryReceipt struct {
	ID         uint64
	Message    string
	Count      int
	Bytes      int
	Delivered  int
	Generation uint64
	Scanned    int
	Revision   uint64
}

// DeliveryView reports one delivered message.
type DeliveryView struct {
	Message    string
	Count      int
	Bytes      int
	Generation uint64
	Revision   uint64
}

// ExpireReport is the outcome of one accepted timeout cleanup.
type ExpireReport struct {
	Message    string
	Count      int
	Fragments  int
	Buffered   int
	Generation uint64
	Scanned    int
	Revision   uint64
}

// Summary reports the shape of the reassembly table.
type Summary struct {
	Messages  int
	Fragments int
	Missing   int
	Pending   int
	Delivered int
	Buffered  int
	Revision  uint64
}

// Stats counts the activity of one reassembly table.
type Stats struct {
	Begins    int64
	Pushes    int64
	Plans     int64
	Commits   int64
	Aborts    int64
	Expires   int64
	Rejected  int64
	Restores  int64
	Messages  int
	Fragments int
	Pending   int
	Delivered int
	Buffered  int
	Scanned   int
	Revision  uint64
}

// messageRow is one message under reassembly. Fragment index i uses bit i-1.
type messageRow struct {
	message    string
	count      int
	bitmap     []uint64
	received   int
	missing    int
	generation uint64
	revision   uint64
	planID     uint64
}

// planRow is one staged delivery.
type planRow struct {
	id         uint64
	message    string
	count      int
	bytes      int
	generation uint64
	scanned    int
}

// FragmentReassembly arbitrates the reassembly table and the delivered table.
type FragmentReassembly struct {
	cfg Config

	mu           sync.Mutex
	generation   uint64
	revision     uint64
	nextPlan     uint64
	buffered     int
	missingTotal int
	messages     map[string]*messageRow
	delivered    map[string]DeliveryView
	plans        map[uint64]planRow
	lastMsg      MessageView
	lastPush     PushReceipt
	lastDeliver  DeliveryReceipt
	lastExpire   ExpireReport
	stats        Stats
}

// NewFragmentReassembly builds a usable, empty table with the given bounds.
func NewFragmentReassembly(cfg Config) *FragmentReassembly {
	return &FragmentReassembly{
		cfg:       cfg,
		nextPlan:  1,
		messages:  make(map[string]*messageRow),
		delivered: make(map[string]DeliveryView),
		plans:     make(map[uint64]planRow),
	}
}

// Config returns the bounds the table was built with.
func (f *FragmentReassembly) Config() Config {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cfg
}

func positiveConfig(cfg Config) bool {
	return cfg.MaxMessages > 0 &&
		cfg.MaxFragments > 0 &&
		cfg.MaxPending > 0 &&
		cfg.MaxDelivered > 0 &&
		cfg.MaxScan > 0
}

func (f *FragmentReassembly) rejectLocked(err error) error {
	f.stats.Rejected++
	return err
}

func (f *FragmentReassembly) advanceRevisionLocked() uint64 {
	f.revision++
	f.stats.Revision = f.revision
	return f.revision
}

func (f *FragmentReassembly) addScannedLocked(scanned int) {
	f.stats.Scanned = scanned
}

func bitmapWordCount(count int) int {
	return (count + 63) / 64
}

func bitmapWithinCount(row *messageRow) bool {
	if row.count <= 0 || len(row.bitmap) != bitmapWordCount(row.count) {
		return false
	}
	lastWord := len(row.bitmap) - 1
	for wordIndex, word := range row.bitmap {
		if wordIndex != lastWord || row.count%64 == 0 {
			continue
		}
		mask := uint64(1)<<uint(row.count%64) - 1
		if word&^mask != 0 {
			return false
		}
	}
	return true
}

func bitmapIsComplete(row *messageRow) bool {
	if !bitmapWithinCount(row) {
		return false
	}
	lastWord := len(row.bitmap) - 1
	for wordIndex, word := range row.bitmap {
		if wordIndex == lastWord && row.count%64 != 0 {
			mask := uint64(1)<<uint(row.count%64) - 1
			if word&mask != mask {
				return false
			}
		} else if word != ^uint64(0) {
			return false
		}
	}
	return true
}

func isCompleteRow(row *messageRow) bool {
	return row != nil &&
		row.received == row.count &&
		row.missing == 0 &&
		bitmapIsComplete(row)
}

func sortedStringKeys[valueType any](values map[string]valueType) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

// Configure replaces the bounds used by later operations.
func (f *FragmentReassembly) Configure(cfg Config) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if !positiveConfig(cfg) {
		return f.rejectLocked(ErrConfig)
	}
	if cfg.MaxMessages < len(f.messages) ||
		cfg.MaxDelivered < len(f.delivered) ||
		cfg.MaxPending < len(f.plans) {
		return f.rejectLocked(ErrConfig)
	}

	largestMessage := 0
	for _, row := range f.messages {
		if row.count > largestMessage {
			largestMessage = row.count
		}
	}
	if cfg.MaxFragments < largestMessage || cfg.MaxScan < largestMessage {
		return f.rejectLocked(ErrConfig)
	}

	f.cfg = cfg
	return nil
}

// Generation reports the current message generation.
func (f *FragmentReassembly) Generation() uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.generation
}

// Begin registers one message and the number of fragments it will carry.
func (f *FragmentReassembly) Begin(message string, count int) (MessageView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if message == "" || count <= 0 {
		return MessageView{}, f.rejectLocked(ErrArgument)
	}
	if count > f.cfg.MaxFragments {
		return MessageView{}, f.rejectLocked(ErrArgument)
	}
	if _, ok := f.delivered[message]; ok {
		return MessageView{}, f.rejectLocked(ErrAlreadyDelivered)
	}
	if _, ok := f.messages[message]; ok {
		return MessageView{}, f.rejectLocked(ErrDuplicateMessage)
	}
	if len(f.messages) >= f.cfg.MaxMessages {
		return MessageView{}, f.rejectLocked(ErrMessageLimit)
	}

	f.generation++
	revision := f.advanceRevisionLocked()
	row := &messageRow{
		message:    message,
		count:      count,
		bitmap:     make([]uint64, bitmapWordCount(count)),
		missing:    count,
		generation: f.generation,
		revision:   revision,
	}
	f.messages[message] = row
	f.missingTotal += count
	f.stats.Begins++

	view := MessageView{
		Message:    message,
		Count:      count,
		Missing:    count,
		Generation: row.generation,
		Revision:   row.revision,
	}
	f.lastMsg = view
	return view, nil
}

// Push records one fragment of one message.
func (f *FragmentReassembly) Push(message string, index int) (PushReceipt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if message == "" || index < 1 {
		return PushReceipt{}, f.rejectLocked(ErrArgument)
	}
	if _, ok := f.delivered[message]; ok {
		return PushReceipt{}, f.rejectLocked(ErrAlreadyDelivered)
	}
	row, ok := f.messages[message]
	if !ok {
		return PushReceipt{}, f.rejectLocked(ErrUnknownMessage)
	}
	if index > row.count {
		return PushReceipt{}, f.rejectLocked(ErrArgument)
	}

	bit := index - 1
	wordIndex := bit / 64
	mask := uint64(1) << uint(bit%64)
	if row.bitmap[wordIndex]&mask != 0 {
		return PushReceipt{}, f.rejectLocked(ErrDuplicateFragment)
	}

	row.bitmap[wordIndex] |= mask
	row.received++
	row.missing--
	revision := f.advanceRevisionLocked()
	row.revision = revision
	f.buffered++
	f.missingTotal--
	f.stats.Pushes++
	f.addScannedLocked(directScanCount)

	receipt := PushReceipt{
		Message:    message,
		Index:      index,
		Fragments:  row.received,
		Missing:    row.missing,
		Generation: row.generation,
		Scanned:    directScanCount,
		Revision:   revision,
	}
	f.lastPush = receipt
	return receipt, nil
}

// Message reports one message under reassembly.
func (f *FragmentReassembly) Message(message string) (MessageView, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	row, ok := f.messages[message]
	if !ok {
		return MessageView{}, false
	}
	return MessageView{
		Message:    row.message,
		Count:      row.count,
		Fragments:  row.received,
		Missing:    row.missing,
		Generation: row.generation,
		Revision:   row.revision,
	}, true
}

// Messages lists the messages under reassembly in ascending identifier order.
func (f *FragmentReassembly) Messages() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return sortedStringKeys(f.messages)
}

// MessageCount reports how many messages are under reassembly.
func (f *FragmentReassembly) MessageCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.messages)
}

// FragmentCount reports how many fragments one message already carries.
func (f *FragmentReassembly) FragmentCount(message string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	if row, ok := f.messages[message]; ok {
		return row.received
	}
	return 0
}

func bitmapIndexes(row *messageRow, present bool) []int {
	capacity := row.missing
	if present {
		capacity = row.received
	}
	indexes := make([]int, 0, capacity)
	for wordIndex, word := range row.bitmap {
		base := wordIndex * 64
		for bitIndex := 0; bitIndex < 64; bitIndex++ {
			index := base + bitIndex + 1
			if index > row.count {
				break
			}
			hasFragment := word&(uint64(1)<<uint(bitIndex)) != 0
			if hasFragment == present {
				indexes = append(indexes, index)
			}
		}
	}
	return indexes
}

// Fragments lists the fragment indexes one message already carries in ascending order.
func (f *FragmentReassembly) Fragments(message string) []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	row, ok := f.messages[message]
	if !ok {
		return nil
	}
	return bitmapIndexes(row, true)
}

// Missing lists the fragment indexes one message still misses in ascending order.
func (f *FragmentReassembly) Missing(message string) []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	row, ok := f.messages[message]
	if !ok {
		return nil
	}
	return bitmapIndexes(row, false)
}

// BeginDeliver checks the gap bitmap of one message and stages a delivery.
func (f *FragmentReassembly) BeginDeliver(message string) (DeliveryPlan, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if message == "" {
		return DeliveryPlan{}, f.rejectLocked(ErrArgument)
	}
	if _, ok := f.delivered[message]; ok {
		return DeliveryPlan{}, f.rejectLocked(ErrAlreadyDelivered)
	}
	row, ok := f.messages[message]
	if !ok {
		return DeliveryPlan{}, f.rejectLocked(ErrUnknownMessage)
	}
	if row.planID != 0 {
		return DeliveryPlan{}, f.rejectLocked(ErrPlanActive)
	}
	if len(f.plans) >= f.cfg.MaxPending {
		return DeliveryPlan{}, f.rejectLocked(ErrPlanLimit)
	}
	if !isCompleteRow(row) {
		return DeliveryPlan{}, f.rejectLocked(ErrIncomplete)
	}

	id := f.nextPlan
	f.nextPlan++
	scanned := row.count
	plan := planRow{
		id:         id,
		message:    message,
		count:      row.count,
		bytes:      row.count * fragmentBytes,
		generation: row.generation,
		scanned:    scanned,
	}
	f.plans[id] = plan
	row.planID = id
	revision := f.advanceRevisionLocked()
	row.revision = revision
	f.stats.Plans++
	f.addScannedLocked(scanned)

	return DeliveryPlan{
		ID:         id,
		Message:    message,
		Count:      plan.count,
		Bytes:      plan.bytes,
		Generation: plan.generation,
		Scanned:    scanned,
	}, nil
}

// CommitDeliver publishes one staged delivery after revalidating generation and
// the complete bitmap in the same critical section.
func (f *FragmentReassembly) CommitDeliver(id uint64, generation uint64) (DeliveryReceipt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	plan, ok := f.plans[id]
	if !ok {
		return DeliveryReceipt{}, f.rejectLocked(ErrUnknownPlan)
	}
	row, ok := f.messages[plan.message]
	if !ok {
		return DeliveryReceipt{}, f.rejectLocked(ErrUnknownMessage)
	}
	if generation != row.generation || generation != plan.generation {
		return DeliveryReceipt{}, f.rejectLocked(ErrStaleGeneration)
	}
	if !isCompleteRow(row) {
		return DeliveryReceipt{}, f.rejectLocked(ErrIncomplete)
	}
	if _, alreadyDelivered := f.delivered[row.message]; alreadyDelivered {
		return DeliveryReceipt{}, f.rejectLocked(ErrAlreadyDelivered)
	}
	if len(f.delivered) >= f.cfg.MaxDelivered {
		return DeliveryReceipt{}, f.rejectLocked(ErrDeliveredLimit)
	}

	delete(f.plans, id)
	delete(f.messages, row.message)
	row.planID = 0
	f.buffered -= row.received
	f.missingTotal -= row.missing

	revision := f.advanceRevisionLocked()
	f.delivered[row.message] = DeliveryView{
		Message:    row.message,
		Count:      row.count,
		Bytes:      plan.bytes,
		Generation: row.generation,
		Revision:   revision,
	}
	f.stats.Commits++
	f.addScannedLocked(row.count)

	receipt := DeliveryReceipt{
		ID:         id,
		Message:    row.message,
		Count:      row.count,
		Bytes:      plan.bytes,
		Delivered:  1,
		Generation: row.generation,
		Scanned:    row.count,
		Revision:   revision,
	}
	f.lastDeliver = receipt
	return receipt, nil
}

// AbortDeliver drops one staged delivery and leaves the message under reassembly.
func (f *FragmentReassembly) AbortDeliver(id uint64) (DeliveryReceipt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	plan, ok := f.plans[id]
	if !ok {
		return DeliveryReceipt{}, f.rejectLocked(ErrUnknownPlan)
	}
	if row, ok := f.messages[plan.message]; ok && row.planID == id {
		row.planID = 0
	}
	delete(f.plans, id)

	revision := f.advanceRevisionLocked()
	if row, ok := f.messages[plan.message]; ok {
		row.revision = revision
	}
	f.stats.Aborts++
	f.addScannedLocked(plan.scanned)

	receipt := DeliveryReceipt{
		ID:         id,
		Message:    plan.message,
		Count:      plan.count,
		Bytes:      plan.bytes,
		Delivered:  0,
		Generation: plan.generation,
		Scanned:    plan.scanned,
		Revision:   revision,
	}
	f.lastDeliver = receipt
	return receipt, nil
}

// PendingDeliveries lists the staged deliveries in ascending identifier order.
func (f *FragmentReassembly) PendingDeliveries() []DeliveryPlan {
	f.mu.Lock()
	defer f.mu.Unlock()

	ids := make([]uint64, 0, len(f.plans))
	for id := range f.plans {
		ids = append(ids, id)
	}
	slices.Sort(ids)

	plans := make([]DeliveryPlan, 0, len(ids))
	for _, id := range ids {
		plan := f.plans[id]
		plans = append(plans, DeliveryPlan{
			ID:         plan.id,
			Message:    plan.message,
			Count:      plan.count,
			Bytes:      plan.bytes,
			Generation: plan.generation,
			Scanned:    plan.scanned,
		})
	}
	return plans
}

// Delivered reports one delivered message.
func (f *FragmentReassembly) Delivered(message string) (DeliveryView, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	view, ok := f.delivered[message]
	return view, ok
}

// DeliveredMessages lists the delivered messages in ascending identifier order.
func (f *FragmentReassembly) DeliveredMessages() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return sortedStringKeys(f.delivered)
}

// DeliveredCount reports how many delivered messages are retained.
func (f *FragmentReassembly) DeliveredCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.delivered)
}

// Expire runs timeout cleanup and releases the row, bitmap and plans together.
func (f *FragmentReassembly) Expire(message string) (ExpireReport, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if message == "" {
		return ExpireReport{}, f.rejectLocked(ErrArgument)
	}
	if _, ok := f.delivered[message]; ok {
		return ExpireReport{}, f.rejectLocked(ErrAlreadyDelivered)
	}
	row, ok := f.messages[message]
	if !ok {
		return ExpireReport{}, f.rejectLocked(ErrUnknownMessage)
	}

	scanned := row.count
	if row.planID != 0 {
		delete(f.plans, row.planID)
		row.planID = 0
	}
	delete(f.messages, message)
	f.buffered -= row.received
	f.missingTotal -= row.missing
	row.bitmap = nil

	f.generation++
	revision := f.advanceRevisionLocked()
	f.stats.Expires++
	f.addScannedLocked(scanned)

	report := ExpireReport{
		Message:    message,
		Count:      row.count,
		Fragments:  row.received,
		Buffered:   f.buffered,
		Generation: f.generation,
		Scanned:    scanned,
		Revision:   revision,
	}
	f.lastExpire = report
	return report, nil
}

// BufferedFragments reports how many fragments the reassembly table holds.
func (f *FragmentReassembly) BufferedFragments() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.buffered
}

// Summary reports the shape of the reassembly table.
func (f *FragmentReassembly) Summary() Summary {
	f.mu.Lock()
	defer f.mu.Unlock()
	return Summary{
		Messages:  len(f.messages),
		Fragments: f.buffered,
		Missing:   f.missingTotal,
		Pending:   len(f.plans),
		Delivered: len(f.delivered),
		Buffered:  f.buffered,
		Revision:  f.revision,
	}
}

// Stats reports the counters of the reassembly table.
func (f *FragmentReassembly) Stats() Stats {
	f.mu.Lock()
	defer f.mu.Unlock()
	stats := f.stats
	stats.Messages = len(f.messages)
	stats.Fragments = f.buffered
	stats.Pending = len(f.plans)
	stats.Delivered = len(f.delivered)
	stats.Buffered = f.buffered
	stats.Revision = f.revision
	return stats
}

// LastMessage reports the most recent accepted registration.
func (f *FragmentReassembly) LastMessage() MessageView {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastMsg
}

// LastPush reports the most recent accepted fragment.
func (f *FragmentReassembly) LastPush() PushReceipt {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastPush
}

// LastDelivery reports the most recent accepted or aborted delivery.
func (f *FragmentReassembly) LastDelivery() DeliveryReceipt {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastDeliver
}

// LastExpire reports the most recent accepted timeout cleanup.
func (f *FragmentReassembly) LastExpire() ExpireReport {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastExpire
}
