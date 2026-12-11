package task

import (
	"container/heap"
	"encoding/binary"
	"errors"
	"sort"
	"sync"
)

// Errors reported by the delayed retry queue.
var (
	ErrConfig          = errors.New("invalid retry config")
	ErrArgument        = errors.New("invalid retry argument")
	ErrUnknownTopic    = errors.New("unknown topic")
	ErrDuplicateTopic  = errors.New("topic already declared")
	ErrDuplicateMsg    = errors.New("message already queued")
	ErrUnknownMessage  = errors.New("unknown message")
	ErrTopicLimit      = errors.New("topic budget exhausted")
	ErrMessageLimit    = errors.New("message budget exhausted")
	ErrLadderLimit     = errors.New("backoff ladder budget exhausted")
	ErrLadderOrder     = errors.New("backoff steps must be declared in ascending order")
	ErrDuplicateStep   = errors.New("backoff step already declared")
	ErrNotDue          = errors.New("message is not due yet")
	ErrDeadLetter      = errors.New("message is already a dead letter")
	ErrStaleGeneration = errors.New("stale generation")
	ErrSnapshot        = errors.New("malformed retry snapshot")
	ErrInvariant       = errors.New("retry queue invariant violated")
)

const (
	snapshotVersion = uint16(1)
	snapshotMagic   = "RBDL"
)

// Config bounds one delayed retry queue.
type Config struct {
	MaxTopics      int // topics the queue may hold
	MaxMessages    int // messages the queue may track, dead letters included
	MaxAttempts    int // deliveries a message may fail before it is dead lettered
	MaxLadderSteps int // backoff steps the ladder may hold
	MaxScan        int // entries one delivery decision may inspect
}

// LadderView reports one backoff step and how often it was scheduled.
type LadderView struct {
	Step      int32
	Delay     uint64
	Scheduled int
}

// MessageView reports one tracked message.
type MessageView struct {
	Topic    string
	Message  string
	Attempts int
	Step     int32
	Due      uint64
	Waiting  bool
	Dead     bool
	Revision uint64
}

// TopicView reports one topic.
type TopicView struct {
	Topic    string
	Live     int
	Waiting  int
	Dead     int
	Attempts int64
	Revision uint64
}

// EnqueueReceipt is the outcome of one accepted enqueue.
type EnqueueReceipt struct {
	Topic    string
	Message  string
	Due      uint64
	Queued   int
	Revision uint64
}

// FailReceipt is the outcome of one accepted failed delivery.
type FailReceipt struct {
	Topic      string
	Message    string
	Attempts   int
	Step       int32
	Due        uint64
	Dead       bool
	RetryDepth int
	DeadDepth  int
	Scanned    int
	Revision   uint64
}

// SettleReceipt is the outcome of one accepted settlement.
type SettleReceipt struct {
	Topic      string
	Message    string
	Attempts   int
	RetryDepth int
	DeadDepth  int
	Scanned    int
	Revision   uint64
}

// AdvanceReport describes one accepted clock advance.
type AdvanceReport struct {
	Now      uint64
	Due      int
	Waiting  int
	Scanned  int
	Revision uint64
}

// Summary reports the shape of the retry queue.
type Summary struct {
	Topics    int
	Live      int
	Waiting   int
	Dead      int
	Scheduled int
	Revision  uint64
}

// Stats counts the activity of one retry queue.
type Stats struct {
	Enqueued    int64
	Failed      int64
	Settled     int64
	DeadLetters int64
	Advanced    int64
	Rejected    int64
	Restores    int64
	Live        int
	Waiting     int
	Dead        int
	Topics      int
	Scanned     int
	Revision    uint64
}

// messageRow is one tracked message. A live row has exactly one node in the
// queue-wide due tree; a waiting row also has one node in its topic heap.
type messageRow struct {
	topic     *topicRow
	message   string
	attempts  int
	step      int32
	due       uint64
	waiting   bool
	dead      bool
	revision  uint64
	dueLeft   *messageRow
	dueRight  *messageRow
	dueLinked bool
	priority  uint64
	waitIdx   int
}

// topicRow is one topic and its indexed message state.
type topicRow struct {
	topic    string
	messages map[string]*messageRow
	attempts int64
	revision uint64
	live     int
	waiting  int
	dead     int
	waitHeap waitingHeap
	deadRows []*messageRow
}

// ladderRow is one backoff step.
type ladderRow struct {
	step      int32
	delay     uint64
	scheduled int
}

// RetryBackoffDeadletter arbitrates the backoff ladder and the delivery
// ledger. The due tree and the per-topic waiting heaps make a delivery
// decision touch a logarithmic number of index nodes rather than the queue.
type RetryBackoffDeadletter struct {
	cfg Config

	mu         sync.Mutex
	now        uint64
	generation uint64
	topics     map[string]*topicRow
	ladder     []ladderRow
	dueRoot    *messageRow
	treapSeq   uint64
	liveCount  int
	waitCount  int
	deadCount  int
	msgCount   int
	stats      Stats
	lastEnq    EnqueueReceipt
	lastFail   FailReceipt
	lastSettle SettleReceipt
	lastAdv    AdvanceReport
}

func lessDue(a, b *messageRow) bool {
	if a.due != b.due {
		return a.due < b.due
	}
	if a.topic.topic != b.topic.topic {
		return a.topic.topic < b.topic.topic
	}
	return a.message < b.message
}

func lessWaiting(a, b *messageRow) bool {
	if a.due != b.due {
		return a.due < b.due
	}
	return a.message < b.message
}

type waitingHeap []*messageRow

func (h waitingHeap) Len() int           { return len(h) }
func (h waitingHeap) Less(i, j int) bool { return lessWaiting(h[i], h[j]) }
func (h waitingHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].waitIdx = i
	h[j].waitIdx = j
}
func (h *waitingHeap) Push(value any) {
	row := value.(*messageRow)
	row.waitIdx = len(*h)
	*h = append(*h, row)
}
func (h *waitingHeap) Pop() any {
	old := *h
	n := len(old)
	row := old[n-1]
	old[n-1] = nil
	row.waitIdx = -1
	*h = old[:n-1]
	return row
}

func validConfig(cfg Config) bool {
	return cfg.MaxTopics > 0 && cfg.MaxMessages > 0 && cfg.MaxAttempts > 0 &&
		cfg.MaxLadderSteps > 0 && cfg.MaxScan > 0
}

// NewRetryBackoffDeadletter builds an empty queue with the given bounds. The
// queue starts with its clock at one thousand.
func NewRetryBackoffDeadletter(cfg Config) *RetryBackoffDeadletter {
	return &RetryBackoffDeadletter{
		cfg:    cfg,
		now:    1000,
		topics: make(map[string]*topicRow),
	}
}

func (q *RetryBackoffDeadletter) noteRejectedLocked() {
	q.stats.Rejected++
}

func (q *RetryBackoffDeadletter) bumpRevisionLocked() uint64 {
	q.generation++
	return q.generation
}

func (q *RetryBackoffDeadletter) messageViewLocked(row *messageRow) MessageView {
	return MessageView{
		Topic:    row.topic.topic,
		Message:  row.message,
		Attempts: row.attempts,
		Step:     row.step,
		Due:      row.due,
		Waiting:  row.waiting,
		Dead:     row.dead,
		Revision: row.revision,
	}
}

func (q *RetryBackoffDeadletter) topicViewLocked(row *topicRow) TopicView {
	return TopicView{
		Topic:    row.topic,
		Live:     row.live,
		Waiting:  row.waiting,
		Dead:     row.dead,
		Attempts: row.attempts,
		Revision: row.revision,
	}
}

func (q *RetryBackoffDeadletter) addDueLocked(row *messageRow) {
	row.dueLeft = nil
	row.dueRight = nil
	if row.priority == 0 {
		q.treapSeq++
		row.priority = mix64(q.treapSeq)
	}
	q.dueRoot = insertDueTree(q.dueRoot, row)
	row.dueLinked = true
}

func (q *RetryBackoffDeadletter) removeDueLocked(row *messageRow) {
	if row.dueLinked {
		q.dueRoot = eraseDueTree(q.dueRoot, row)
		row.dueLinked = false
	}
	row.dueLeft = nil
	row.dueRight = nil
}

func (q *RetryBackoffDeadletter) addWaitingLocked(row *messageRow) {
	heap.Push(&row.topic.waitHeap, row)
}

func (q *RetryBackoffDeadletter) removeWaitingLocked(row *messageRow) {
	h := &row.topic.waitHeap
	if row.waitIdx >= 0 && row.waitIdx < len(*h) && (*h)[row.waitIdx] == row {
		heap.Remove(h, row.waitIdx)
		return
	}
	row.waitIdx = -1
}

func (q *RetryBackoffDeadletter) ladderIndexForAttemptLocked(attempts int) (int, bool) {
	if len(q.ladder) == 0 || attempts <= 0 {
		return 0, false
	}
	index := attempts - 1
	if index >= len(q.ladder) {
		index = len(q.ladder) - 1
	}
	return index, true
}

func (q *RetryBackoffDeadletter) sortedTopicNamesLocked() []string {
	names := make([]string, 0, len(q.topics))
	for name := range q.topics {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func mix64(value uint64) uint64 {
	value += 0x9e3779b97f4a7c15
	value = (value ^ (value >> 30)) * 0xbf58476d1ce4e5b9
	value = (value ^ (value >> 27)) * 0x94d049bb133111eb
	return value ^ (value >> 31)
}

func rotateDueRight(root *messageRow) *messageRow {
	left := root.dueLeft
	root.dueLeft = left.dueRight
	left.dueRight = root
	return left
}

func rotateDueLeft(root *messageRow) *messageRow {
	right := root.dueRight
	root.dueRight = right.dueLeft
	right.dueLeft = root
	return right
}

func insertDueTree(root, row *messageRow) *messageRow {
	if root == nil {
		return row
	}
	if lessDue(row, root) {
		root.dueLeft = insertDueTree(root.dueLeft, row)
		if root.dueLeft.priority < root.priority {
			root = rotateDueRight(root)
		}
	} else {
		root.dueRight = insertDueTree(root.dueRight, row)
		if root.dueRight.priority < root.priority {
			root = rotateDueLeft(root)
		}
	}
	return root
}

func mergeDueTrees(left, right *messageRow) *messageRow {
	if left == nil {
		return right
	}
	if right == nil {
		return left
	}
	if left.priority < right.priority {
		left.dueRight = mergeDueTrees(left.dueRight, right)
		return left
	}
	right.dueLeft = mergeDueTrees(left, right.dueLeft)
	return right
}

func eraseDueTree(root, row *messageRow) *messageRow {
	if root == nil {
		return nil
	}
	if root == row {
		return mergeDueTrees(root.dueLeft, root.dueRight)
	}
	if lessDue(row, root) {
		root.dueLeft = eraseDueTree(root.dueLeft, row)
	} else {
		root.dueRight = eraseDueTree(root.dueRight, row)
	}
	return root
}

func appendDueViews(root *messageRow, now uint64, views *[]MessageView) {
	if root == nil {
		return
	}
	appendDueViews(root.dueLeft, now, views)
	if root.due > now {
		return
	}
	*views = append(*views, MessageView{
		Topic:    root.topic.topic,
		Message:  root.message,
		Attempts: root.attempts,
		Step:     root.step,
		Due:      root.due,
		Waiting:  root.waiting,
		Dead:     root.dead,
		Revision: root.revision,
	})
	appendDueViews(root.dueRight, now, views)
}

func countDueRange(root *messageRow, now uint64) int {
	if root == nil {
		return 0
	}
	count := countDueRange(root.dueLeft, now)
	if root.due > now {
		return count
	}
	return count + 1 + countDueRange(root.dueRight, now)
}

func (q *RetryBackoffDeadletter) countDueLocked(now uint64) int {
	if q.dueRoot == nil {
		return 0
	}
	return countDueRange(q.dueRoot, now)
}

// Config returns the bounds the queue was built with.
func (q *RetryBackoffDeadletter) Config() Config {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and must not fall below the topics, messages, attempts or ladder
// steps already held.
func (q *RetryBackoffDeadletter) Configure(cfg Config) error {
	q.mu.Lock()
	defer q.mu.Unlock()

	if !validConfig(cfg) || cfg.MaxTopics < len(q.topics) || cfg.MaxMessages < q.msgCount || cfg.MaxLadderSteps < len(q.ladder) {
		q.noteRejectedLocked()
		return ErrConfig
	}
	maxAttempts := 0
	for _, topic := range q.topics {
		for _, row := range topic.messages {
			if row.attempts > maxAttempts {
				maxAttempts = row.attempts
			}
		}
	}
	if cfg.MaxAttempts < maxAttempts {
		q.noteRejectedLocked()
		return ErrConfig
	}

	q.cfg = cfg
	q.bumpRevisionLocked()
	return nil
}

// Generation reports the current revision.
func (q *RetryBackoffDeadletter) Generation() uint64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.generation
}

// Now reports the logical clock.
func (q *RetryBackoffDeadletter) Now() uint64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.now
}

// Advance moves the logical clock forward. The new clock must be strictly
// greater than the current one; moving the clock does not advance the
// generation.
func (q *RetryBackoffDeadletter) Advance(now uint64) (AdvanceReport, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if now <= q.now {
		q.noteRejectedLocked()
		return AdvanceReport{}, ErrArgument
	}
	q.now = now
	q.stats.Advanced++
	due := q.countDueLocked(now)
	q.stats.Scanned = due
	report := AdvanceReport{
		Now:      now,
		Due:      due,
		Waiting:  q.waitCount,
		Scanned:  due,
		Revision: q.generation,
	}
	q.lastAdv = report
	return report, nil
}

// RegisterLadder declares the next backoff step. Steps must be declared in
// contiguous ascending order and must not repeat; declaring a step does not
// advance the generation.
func (q *RetryBackoffDeadletter) RegisterLadder(step int32, delay uint64) error {
	q.mu.Lock()
	defer q.mu.Unlock()

	if step <= 0 || delay == 0 {
		q.noteRejectedLocked()
		return ErrArgument
	}
	for _, existing := range q.ladder {
		if existing.step == step {
			q.noteRejectedLocked()
			return ErrDuplicateStep
		}
	}
	expected := int32(1)
	if len(q.ladder) > 0 {
		expected = q.ladder[len(q.ladder)-1].step + 1
	}
	if step != expected {
		q.noteRejectedLocked()
		return ErrLadderOrder
	}
	if len(q.ladder) >= q.cfg.MaxLadderSteps {
		q.noteRejectedLocked()
		return ErrLadderLimit
	}
	q.ladder = append(q.ladder, ladderRow{step: step, delay: delay})
	return nil
}

// Ladder lists the declared backoff steps in ascending order.
func (q *RetryBackoffDeadletter) Ladder() []LadderView {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.ladder) == 0 {
		return nil
	}
	result := make([]LadderView, len(q.ladder))
	for i, row := range q.ladder {
		result[i] = LadderView{Step: row.step, Delay: row.delay, Scheduled: row.scheduled}
	}
	return result
}

// LadderAt reports one declared backoff step.
func (q *RetryBackoffDeadletter) LadderAt(step int32) (LadderView, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, row := range q.ladder {
		if row.step == step {
			return LadderView{Step: row.step, Delay: row.delay, Scheduled: row.scheduled}, true
		}
	}
	return LadderView{}, false
}

// AddTopic declares one topic.
func (q *RetryBackoffDeadletter) AddTopic(topic string) (TopicView, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if topic == "" {
		q.noteRejectedLocked()
		return TopicView{}, ErrArgument
	}
	if _, exists := q.topics[topic]; exists {
		q.noteRejectedLocked()
		return TopicView{}, ErrDuplicateTopic
	}
	if len(q.topics) >= q.cfg.MaxTopics {
		q.noteRejectedLocked()
		return TopicView{}, ErrTopicLimit
	}

	revision := q.bumpRevisionLocked()
	row := &topicRow{topic: topic, messages: make(map[string]*messageRow), revision: revision}
	q.topics[topic] = row
	return q.topicViewLocked(row), nil
}

// Topic reports one declared topic.
func (q *RetryBackoffDeadletter) Topic(topic string) (TopicView, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	row, exists := q.topics[topic]
	if !exists {
		return TopicView{}, false
	}
	return q.topicViewLocked(row), true
}

// Topics lists the declared topics in ascending order.
func (q *RetryBackoffDeadletter) Topics() []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.sortedTopicNamesLocked()
}

// Enqueue admits one message. The message must be unique inside its topic and
// is deliverable immediately.
func (q *RetryBackoffDeadletter) Enqueue(topic, message string) (EnqueueReceipt, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if topic == "" || message == "" {
		q.noteRejectedLocked()
		return EnqueueReceipt{}, ErrArgument
	}
	topicRow, exists := q.topics[topic]
	if !exists {
		q.noteRejectedLocked()
		return EnqueueReceipt{}, ErrUnknownTopic
	}
	if _, exists := topicRow.messages[message]; exists {
		q.noteRejectedLocked()
		return EnqueueReceipt{}, ErrDuplicateMsg
	}
	if q.msgCount >= q.cfg.MaxMessages {
		q.noteRejectedLocked()
		return EnqueueReceipt{}, ErrMessageLimit
	}

	revision := q.bumpRevisionLocked()
	row := &messageRow{
		topic:    topicRow,
		message:  message,
		due:      q.now,
		revision: revision,
		waitIdx:  -1,
	}
	topicRow.messages[message] = row
	topicRow.live++
	topicRow.revision = revision
	q.msgCount++
	q.liveCount++
	q.addDueLocked(row)
	q.stats.Enqueued++
	receipt := EnqueueReceipt{
		Topic: topic, Message: message, Due: q.now, Queued: q.msgCount, Revision: revision,
	}
	q.lastEnq = receipt
	return receipt, nil
}

// Message reports one tracked message.
func (q *RetryBackoffDeadletter) Message(topic, message string) (MessageView, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	topicRow, exists := q.topics[topic]
	if !exists {
		return MessageView{}, false
	}
	row, exists := topicRow.messages[message]
	if !exists {
		return MessageView{}, false
	}
	return q.messageViewLocked(row), true
}

// Due lists, in due order, the messages that may be delivered at the given
// clock reading.
func (q *RetryBackoffDeadletter) Due(now uint64) []MessageView {
	q.mu.Lock()
	defer q.mu.Unlock()
	count := q.countDueLocked(now)
	if count == 0 {
		return nil
	}
	result := make([]MessageView, 0, count)
	appendDueViews(q.dueRoot, now, &result)
	return result
}

// Waiting lists, in due order, the messages of one topic that wait for a retry.
func (q *RetryBackoffDeadletter) Waiting(topic string) []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	row, exists := q.topics[topic]
	if !exists || len(row.waitHeap) == 0 {
		return nil
	}
	rows := append([]*messageRow(nil), row.waitHeap...)
	sort.Slice(rows, func(i, j int) bool { return lessWaiting(rows[i], rows[j]) })
	result := make([]string, len(rows))
	for i, message := range rows {
		result[i] = message.message
	}
	return result
}

// Fail records one failed delivery. The message must be deliverable; a failure
// either schedules the next ladder step or, once the attempt ceiling is
// reached, moves the message to the dead letters and drops every scheduled
// retry.
func (q *RetryBackoffDeadletter) Fail(topic, message string, generation uint64) (FailReceipt, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if topic == "" || message == "" {
		q.noteRejectedLocked()
		return FailReceipt{}, ErrArgument
	}
	topicRow, exists := q.topics[topic]
	if !exists {
		q.noteRejectedLocked()
		return FailReceipt{}, ErrUnknownTopic
	}
	row, exists := topicRow.messages[message]
	if !exists {
		q.noteRejectedLocked()
		return FailReceipt{}, ErrUnknownMessage
	}
	if generation != q.generation {
		q.noteRejectedLocked()
		return FailReceipt{}, ErrStaleGeneration
	}
	if row.dead {
		q.noteRejectedLocked()
		return FailReceipt{}, ErrDeadLetter
	}
	if q.now < row.due {
		q.noteRejectedLocked()
		return FailReceipt{}, ErrNotDue
	}

	attempts := row.attempts + 1
	schedule := attempts < q.cfg.MaxAttempts
	var ladderIndex int
	var nextDue uint64
	if schedule {
		var ok bool
		ladderIndex, ok = q.ladderIndexForAttemptLocked(attempts)
		if !ok {
			q.noteRejectedLocked()
			return FailReceipt{}, ErrArgument
		}
		delay := q.ladder[ladderIndex].delay
		if q.now > ^uint64(0)-delay {
			q.noteRejectedLocked()
			return FailReceipt{}, ErrArgument
		}
		nextDue = q.now + delay
	}

	revision := q.bumpRevisionLocked()
	q.removeDueLocked(row)
	wasWaiting := row.waiting
	if wasWaiting {
		q.removeWaitingLocked(row)
		q.waitCount--
		topicRow.waiting--
	}

	row.attempts = attempts
	row.revision = revision
	topicRow.attempts++
	topicRow.revision = revision
	q.stats.Failed++
	q.stats.Scanned = 1

	if schedule {
		row.waiting = true
		row.step = q.ladder[ladderIndex].step
		row.due = nextDue
		q.waitCount++
		topicRow.waiting++
		q.addDueLocked(row)
		q.addWaitingLocked(row)
		q.ladder[ladderIndex].scheduled++
	} else {
		row.waiting = false
		row.dead = true
		row.due = 0
		q.liveCount--
		q.deadCount++
		topicRow.live--
		topicRow.dead++
		topicRow.deadRows = append(topicRow.deadRows, row)
		q.stats.DeadLetters++
	}

	receipt := FailReceipt{
		Topic:      topic,
		Message:    message,
		Attempts:   row.attempts,
		Step:       row.step,
		Due:        row.due,
		Dead:       row.dead,
		RetryDepth: q.waitCount,
		DeadDepth:  q.deadCount,
		Scanned:    1,
		Revision:   revision,
	}
	q.lastFail = receipt
	return receipt, nil
}

// Settle records one successful delivery and removes the message for good.
func (q *RetryBackoffDeadletter) Settle(topic, message string, generation uint64) (SettleReceipt, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if topic == "" || message == "" {
		q.noteRejectedLocked()
		return SettleReceipt{}, ErrArgument
	}
	topicRow, exists := q.topics[topic]
	if !exists {
		q.noteRejectedLocked()
		return SettleReceipt{}, ErrUnknownTopic
	}
	row, exists := topicRow.messages[message]
	if !exists {
		q.noteRejectedLocked()
		return SettleReceipt{}, ErrUnknownMessage
	}
	if generation != q.generation {
		q.noteRejectedLocked()
		return SettleReceipt{}, ErrStaleGeneration
	}
	if row.dead {
		q.noteRejectedLocked()
		return SettleReceipt{}, ErrDeadLetter
	}
	if q.now < row.due {
		q.noteRejectedLocked()
		return SettleReceipt{}, ErrNotDue
	}

	revision := q.bumpRevisionLocked()
	q.removeDueLocked(row)
	if row.waiting {
		q.removeWaitingLocked(row)
		q.waitCount--
		topicRow.waiting--
	}
	delete(topicRow.messages, message)
	q.msgCount--
	q.liveCount--
	topicRow.live--
	topicRow.revision = revision
	q.stats.Settled++
	q.stats.Scanned = 1

	receipt := SettleReceipt{
		Topic:      topic,
		Message:    message,
		Attempts:   row.attempts,
		RetryDepth: q.waitCount,
		DeadDepth:  q.deadCount,
		Scanned:    1,
		Revision:   revision,
	}
	q.lastSettle = receipt
	return receipt, nil
}

// Dead lists, in ascending order, the dead letters of one topic.
func (q *RetryBackoffDeadletter) Dead(topic string) []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	topicRow, exists := q.topics[topic]
	if !exists || len(topicRow.deadRows) == 0 {
		return nil
	}
	rows := append([]*messageRow(nil), topicRow.deadRows...)
	sort.Slice(rows, func(i, j int) bool { return rows[i].message < rows[j].message })
	result := make([]string, len(rows))
	for i, row := range rows {
		result[i] = row.message
	}
	return result
}

// DeadLetters lists every dead letter in topic and message order.
func (q *RetryBackoffDeadletter) DeadLetters() []MessageView {
	q.mu.Lock()
	defer q.mu.Unlock()
	result := make([]MessageView, 0, q.deadCount)
	for _, topicName := range q.sortedTopicNamesLocked() {
		topicRow := q.topics[topicName]
		rows := append([]*messageRow(nil), topicRow.deadRows...)
		sort.Slice(rows, func(i, j int) bool { return rows[i].message < rows[j].message })
		for _, row := range rows {
			result = append(result, q.messageViewLocked(row))
		}
	}
	return result
}

// DeadDepth reports how many dead letters the queue holds.
func (q *RetryBackoffDeadletter) DeadDepth() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.deadCount
}

// RetryDepth reports how many messages wait for a retry.
func (q *RetryBackoffDeadletter) RetryDepth() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.waitCount
}

type snapshotEncoder struct {
	data []byte
}

func (e *snapshotEncoder) u8(value byte) { e.data = append(e.data, value) }
func (e *snapshotEncoder) u32(value uint32) {
	var raw [4]byte
	binary.BigEndian.PutUint32(raw[:], value)
	e.data = append(e.data, raw[:]...)
}
func (e *snapshotEncoder) u64(value uint64) {
	var raw [8]byte
	binary.BigEndian.PutUint64(raw[:], value)
	e.data = append(e.data, raw[:]...)
}
func (e *snapshotEncoder) boolean(value bool) {
	if value {
		e.u8(1)
	} else {
		e.u8(0)
	}
}
func (e *snapshotEncoder) text(value string) {
	e.u32(uint32(len(value)))
	e.data = append(e.data, value...)
}

func encodeEnqueueReceipt(e *snapshotEncoder, view EnqueueReceipt) {
	e.text(view.Topic)
	e.text(view.Message)
	e.u64(view.Due)
	e.u64(uint64(view.Queued))
	e.u64(view.Revision)
}

func encodeFailReceipt(e *snapshotEncoder, view FailReceipt) {
	e.text(view.Topic)
	e.text(view.Message)
	e.u64(uint64(view.Attempts))
	e.u32(uint32(view.Step))
	e.u64(view.Due)
	e.boolean(view.Dead)
	e.u64(uint64(view.RetryDepth))
	e.u64(uint64(view.DeadDepth))
	e.u64(uint64(view.Scanned))
	e.u64(view.Revision)
}

func encodeSettleReceipt(e *snapshotEncoder, view SettleReceipt) {
	e.text(view.Topic)
	e.text(view.Message)
	e.u64(uint64(view.Attempts))
	e.u64(uint64(view.RetryDepth))
	e.u64(uint64(view.DeadDepth))
	e.u64(uint64(view.Scanned))
	e.u64(view.Revision)
}

func encodeAdvanceReport(e *snapshotEncoder, view AdvanceReport) {
	e.u64(view.Now)
	e.u64(uint64(view.Due))
	e.u64(uint64(view.Waiting))
	e.u64(uint64(view.Scanned))
	e.u64(view.Revision)
}

// Snapshot exports the queue as opaque bytes.
func (q *RetryBackoffDeadletter) Snapshot() ([]byte, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	capacity := 256 + len(q.ladder)*24 + len(q.topics)*32 + q.msgCount*56
	encoder := snapshotEncoder{data: make([]byte, 0, capacity)}
	encoder.data = append(encoder.data, snapshotMagic...)
	encoder.u32(uint32(snapshotVersion))
	encoder.u64(uint64(q.cfg.MaxTopics))
	encoder.u64(uint64(q.cfg.MaxMessages))
	encoder.u64(uint64(q.cfg.MaxAttempts))
	encoder.u64(uint64(q.cfg.MaxLadderSteps))
	encoder.u64(uint64(q.cfg.MaxScan))
	encoder.u64(q.now)
	encoder.u64(q.generation)
	encoder.u64(uint64(q.stats.Enqueued))
	encoder.u64(uint64(q.stats.Failed))
	encoder.u64(uint64(q.stats.Settled))
	encoder.u64(uint64(q.stats.DeadLetters))
	encoder.u64(uint64(q.stats.Advanced))
	encoder.u64(uint64(q.stats.Rejected))
	encoder.u64(uint64(q.stats.Restores))
	encoder.u64(uint64(q.stats.Scanned))
	encodeEnqueueReceipt(&encoder, q.lastEnq)
	encodeFailReceipt(&encoder, q.lastFail)
	encodeSettleReceipt(&encoder, q.lastSettle)
	encodeAdvanceReport(&encoder, q.lastAdv)

	encoder.u32(uint32(len(q.ladder)))
	for _, row := range q.ladder {
		encoder.u32(uint32(row.step))
		encoder.u64(row.delay)
		encoder.u64(uint64(row.scheduled))
	}

	topicNames := q.sortedTopicNamesLocked()
	encoder.u32(uint32(len(topicNames)))
	for _, topicName := range topicNames {
		topicRow := q.topics[topicName]
		encoder.text(topicRow.topic)
		encoder.u64(uint64(topicRow.attempts))
		encoder.u64(topicRow.revision)
		messageNames := make([]string, 0, len(topicRow.messages))
		for message := range topicRow.messages {
			messageNames = append(messageNames, message)
		}
		sort.Strings(messageNames)
		encoder.u32(uint32(len(messageNames)))
		for _, message := range messageNames {
			row := topicRow.messages[message]
			encoder.text(row.message)
			encoder.u64(uint64(row.attempts))
			encoder.u32(uint32(row.step))
			encoder.u64(row.due)
			encoder.boolean(row.waiting)
			encoder.boolean(row.dead)
			encoder.u64(row.revision)
		}
	}
	return encoder.data, nil
}

type snapshotReader struct {
	data []byte
	pos  int
}

func (r *snapshotReader) u8() (byte, error) {
	if r.pos >= len(r.data) {
		return 0, ErrSnapshot
	}
	value := r.data[r.pos]
	r.pos++
	return value, nil
}

func (r *snapshotReader) u32() (uint32, error) {
	if r.pos+4 > len(r.data) {
		return 0, ErrSnapshot
	}
	value := binary.BigEndian.Uint32(r.data[r.pos:])
	r.pos += 4
	return value, nil
}

func (r *snapshotReader) u64() (uint64, error) {
	if r.pos+8 > len(r.data) {
		return 0, ErrSnapshot
	}
	value := binary.BigEndian.Uint64(r.data[r.pos:])
	r.pos += 8
	return value, nil
}

func (r *snapshotReader) boolean() (bool, error) {
	value, err := r.u8()
	if err != nil || value > 1 {
		return false, ErrSnapshot
	}
	return value == 1, nil
}

func (r *snapshotReader) text() (string, error) {
	length, err := r.u32()
	if err != nil {
		return "", ErrSnapshot
	}
	if uint64(length) > uint64(len(r.data)-r.pos) {
		return "", ErrSnapshot
	}
	value := string(r.data[r.pos : r.pos+int(length)])
	r.pos += int(length)
	return value, nil
}

func readUintAsInt(r *snapshotReader) (int, error) {
	value, err := r.u64()
	if err != nil || value > uint64(^uint(0)>>1) {
		return 0, ErrSnapshot
	}
	return int(value), nil
}

func decodeEnqueueReceipt(r *snapshotReader) (EnqueueReceipt, error) {
	view := EnqueueReceipt{}
	var err error
	if view.Topic, err = r.text(); err != nil {
		return view, err
	}
	if view.Message, err = r.text(); err != nil {
		return view, err
	}
	if view.Due, err = r.u64(); err != nil {
		return view, err
	}
	queued, err := readUintAsInt(r)
	if err != nil {
		return view, err
	}
	view.Queued = queued
	if view.Revision, err = r.u64(); err != nil {
		return view, err
	}
	return view, nil
}

func decodeFailReceipt(r *snapshotReader) (FailReceipt, error) {
	view := FailReceipt{}
	var err error
	if view.Topic, err = r.text(); err != nil {
		return view, err
	}
	if view.Message, err = r.text(); err != nil {
		return view, err
	}
	attempts, err := readUintAsInt(r)
	if err != nil {
		return view, err
	}
	view.Attempts = attempts
	step, err := r.u32()
	if err != nil {
		return view, err
	}
	view.Step = int32(step)
	if view.Due, err = r.u64(); err != nil {
		return view, err
	}
	if view.Dead, err = r.boolean(); err != nil {
		return view, err
	}
	retryDepth, err := readUintAsInt(r)
	if err != nil {
		return view, err
	}
	view.RetryDepth = retryDepth
	deadDepth, err := readUintAsInt(r)
	if err != nil {
		return view, err
	}
	view.DeadDepth = deadDepth
	scanned, err := readUintAsInt(r)
	if err != nil {
		return view, err
	}
	view.Scanned = scanned
	if view.Revision, err = r.u64(); err != nil {
		return view, err
	}
	return view, nil
}

func decodeSettleReceipt(r *snapshotReader) (SettleReceipt, error) {
	view := SettleReceipt{}
	var err error
	if view.Topic, err = r.text(); err != nil {
		return view, err
	}
	if view.Message, err = r.text(); err != nil {
		return view, err
	}
	attempts, err := readUintAsInt(r)
	if err != nil {
		return view, err
	}
	view.Attempts = attempts
	retryDepth, err := readUintAsInt(r)
	if err != nil {
		return view, err
	}
	view.RetryDepth = retryDepth
	deadDepth, err := readUintAsInt(r)
	if err != nil {
		return view, err
	}
	view.DeadDepth = deadDepth
	scanned, err := readUintAsInt(r)
	if err != nil {
		return view, err
	}
	view.Scanned = scanned
	if view.Revision, err = r.u64(); err != nil {
		return view, err
	}
	return view, nil
}

func decodeAdvanceReport(r *snapshotReader) (AdvanceReport, error) {
	view := AdvanceReport{}
	var err error
	if view.Now, err = r.u64(); err != nil {
		return view, err
	}
	due, err := readUintAsInt(r)
	if err != nil {
		return view, err
	}
	view.Due = due
	waiting, err := readUintAsInt(r)
	if err != nil {
		return view, err
	}
	view.Waiting = waiting
	scanned, err := readUintAsInt(r)
	if err != nil {
		return view, err
	}
	view.Scanned = scanned
	if view.Revision, err = r.u64(); err != nil {
		return view, err
	}
	return view, nil
}

func decodeSnapshot(data []byte) (*RetryBackoffDeadletter, error) {
	reader := &snapshotReader{data: data}
	if len(data) < len(snapshotMagic)+4 || string(data[:len(snapshotMagic)]) != snapshotMagic {
		return nil, ErrSnapshot
	}
	reader.pos = len(snapshotMagic)
	version, err := reader.u32()
	if err != nil || version != uint32(snapshotVersion) {
		return nil, ErrSnapshot
	}
	cfg := Config{}
	for _, target := range []*int{&cfg.MaxTopics, &cfg.MaxMessages, &cfg.MaxAttempts, &cfg.MaxLadderSteps, &cfg.MaxScan} {
		value, err := readUintAsInt(reader)
		if err != nil {
			return nil, ErrSnapshot
		}
		*target = value
	}
	if !validConfig(cfg) {
		return nil, ErrSnapshot
	}
	candidate := &RetryBackoffDeadletter{
		cfg:    cfg,
		topics: make(map[string]*topicRow),
	}
	if candidate.now, err = reader.u64(); err != nil {
		return nil, ErrSnapshot
	}
	if candidate.generation, err = reader.u64(); err != nil {
		return nil, ErrSnapshot
	}
	for _, target := range []*int64{
		&candidate.stats.Enqueued, &candidate.stats.Failed, &candidate.stats.Settled,
		&candidate.stats.DeadLetters, &candidate.stats.Advanced, &candidate.stats.Rejected, &candidate.stats.Restores,
	} {
		value, err := reader.u64()
		if err != nil || value > uint64(^uint64(0)>>1) {
			return nil, ErrSnapshot
		}
		*target = int64(value)
	}
	scanned, err := readUintAsInt(reader)
	if err != nil {
		return nil, ErrSnapshot
	}
	candidate.stats.Scanned = scanned
	if candidate.lastEnq, err = decodeEnqueueReceipt(reader); err != nil {
		return nil, ErrSnapshot
	}
	if candidate.lastFail, err = decodeFailReceipt(reader); err != nil {
		return nil, ErrSnapshot
	}
	if candidate.lastSettle, err = decodeSettleReceipt(reader); err != nil {
		return nil, ErrSnapshot
	}
	if candidate.lastAdv, err = decodeAdvanceReport(reader); err != nil {
		return nil, ErrSnapshot
	}

	ladderCount, err := reader.u32()
	if err != nil || int(ladderCount) > cfg.MaxLadderSteps {
		return nil, ErrSnapshot
	}
	candidate.ladder = make([]ladderRow, int(ladderCount))
	for i := range candidate.ladder {
		step, err := reader.u32()
		if err != nil {
			return nil, ErrSnapshot
		}
		delay, err := reader.u64()
		if err != nil {
			return nil, ErrSnapshot
		}
		scheduled, err := readUintAsInt(reader)
		if err != nil {
			return nil, ErrSnapshot
		}
		if step == 0 || delay == 0 || int32(step) != int32(i+1) {
			return nil, ErrSnapshot
		}
		candidate.ladder[i] = ladderRow{step: int32(step), delay: delay, scheduled: scheduled}
	}

	topicCount, err := reader.u32()
	if err != nil || int(topicCount) > cfg.MaxTopics {
		return nil, ErrSnapshot
	}
	for i := uint32(0); i < topicCount; i++ {
		topicName, err := reader.text()
		if err != nil || topicName == "" {
			return nil, ErrSnapshot
		}
		if _, exists := candidate.topics[topicName]; exists {
			return nil, ErrSnapshot
		}
		topicRow := &topicRow{topic: topicName, messages: make(map[string]*messageRow)}
		attempts, err := reader.u64()
		if err != nil || attempts > uint64(^uint64(0)>>1) {
			return nil, ErrSnapshot
		}
		topicRow.attempts = int64(attempts)
		if topicRow.revision, err = reader.u64(); err != nil {
			return nil, ErrSnapshot
		}
		if topicRow.revision == 0 || topicRow.revision > candidate.generation {
			return nil, ErrSnapshot
		}
		messageCount, err := reader.u32()
		if err != nil || candidate.msgCount > cfg.MaxMessages || uint64(messageCount) > uint64(cfg.MaxMessages-candidate.msgCount) {
			return nil, ErrSnapshot
		}
		for j := uint32(0); j < messageCount; j++ {
			messageName, err := reader.text()
			if err != nil || messageName == "" {
				return nil, ErrSnapshot
			}
			if _, exists := topicRow.messages[messageName]; exists {
				return nil, ErrSnapshot
			}
			attempts, err := readUintAsInt(reader)
			if err != nil || attempts > cfg.MaxAttempts {
				return nil, ErrSnapshot
			}
			step, err := reader.u32()
			if err != nil || step > 1<<31-1 {
				return nil, ErrSnapshot
			}
			due, err := reader.u64()
			if err != nil {
				return nil, ErrSnapshot
			}
			waiting, err := reader.boolean()
			if err != nil {
				return nil, ErrSnapshot
			}
			dead, err := reader.boolean()
			if err != nil {
				return nil, ErrSnapshot
			}
			revision, err := reader.u64()
			if err != nil || revision == 0 || revision > candidate.generation {
				return nil, ErrSnapshot
			}
			if waiting && dead {
				return nil, ErrSnapshot
			}
			if attempts == 0 && step != 0 {
				return nil, ErrSnapshot
			}
			if waiting && attempts == 0 {
				return nil, ErrSnapshot
			}
			if dead && due != 0 {
				return nil, ErrSnapshot
			}
			if dead && attempts == 0 {
				return nil, ErrSnapshot
			}
			if !dead && !waiting && attempts != 0 {
				return nil, ErrSnapshot
			}
			if waiting {
				found := false
				for _, ladderRow := range candidate.ladder {
					if ladderRow.step == int32(step) {
						found = true
						break
					}
				}
				if !found {
					return nil, ErrSnapshot
				}
			}
			row := &messageRow{
				topic: topicRow, message: messageName, attempts: attempts, step: int32(step),
				due: due, waiting: waiting, dead: dead, revision: revision, waitIdx: -1,
			}
			topicRow.messages[messageName] = row
			candidate.msgCount++
			if dead {
				topicRow.dead++
				candidate.deadCount++
				topicRow.deadRows = append(topicRow.deadRows, row)
			} else {
				topicRow.live++
				candidate.liveCount++
				candidate.addDueLocked(row)
			}
			if waiting {
				topicRow.waiting++
				candidate.waitCount++
				row.waitIdx = len(topicRow.waitHeap)
				topicRow.waitHeap = append(topicRow.waitHeap, row)
			}
		}
		candidate.topics[topicName] = topicRow
	}
	if reader.pos != len(data) {
		return nil, ErrSnapshot
	}
	for _, topicRow := range candidate.topics {
		heap.Init(&topicRow.waitHeap)
	}
	candidate.stats.Revision = candidate.generation
	if err := candidate.validateLocked(); err != nil {
		return nil, ErrSnapshot
	}
	return candidate, nil
}

// Restore replaces the whole queue with one exported earlier. The bounds,
// clock, generation, ladder account, messages and counters of the snapshot are
// restored together; a malformed payload is rejected atomically.
func (q *RetryBackoffDeadletter) Restore(data []byte) error {
	candidate, err := decodeSnapshot(data)
	if err != nil {
		q.mu.Lock()
		q.noteRejectedLocked()
		q.mu.Unlock()
		return ErrSnapshot
	}

	q.mu.Lock()
	defer q.mu.Unlock()
	q.cfg = candidate.cfg
	q.now = candidate.now
	q.generation = candidate.generation
	q.topics = candidate.topics
	q.ladder = candidate.ladder
	q.dueRoot = candidate.dueRoot
	q.treapSeq = candidate.treapSeq
	q.liveCount = candidate.liveCount
	q.waitCount = candidate.waitCount
	q.deadCount = candidate.deadCount
	q.msgCount = candidate.msgCount
	q.stats = candidate.stats
	q.lastEnq = candidate.lastEnq
	q.lastFail = candidate.lastFail
	q.lastSettle = candidate.lastSettle
	q.lastAdv = candidate.lastAdv
	q.stats.Restores++
	q.stats.Revision = q.generation
	return nil
}

func (q *RetryBackoffDeadletter) validateLocked() error {
	if !validConfig(q.cfg) {
		return ErrInvariant
	}
	if len(q.topics) > q.cfg.MaxTopics || q.msgCount > q.cfg.MaxMessages || len(q.ladder) > q.cfg.MaxLadderSteps {
		return ErrInvariant
	}
	if q.liveCount < 0 || q.waitCount < 0 || q.deadCount < 0 || q.msgCount < 0 {
		return ErrInvariant
	}
	if q.liveCount+q.deadCount != q.msgCount || q.waitCount > q.liveCount {
		return ErrInvariant
	}
	if q.deadCount != int(q.stats.DeadLetters) {
		return ErrInvariant
	}
	if q.stats.Failed < q.stats.DeadLetters || q.stats.Scanned < 0 || q.stats.Restores < 0 {
		return ErrInvariant
	}
	scheduled := int64(0)
	for i, row := range q.ladder {
		if row.step != int32(i+1) || row.delay == 0 || row.scheduled < 0 {
			return ErrInvariant
		}
		scheduled += int64(row.scheduled)
	}
	if scheduled != q.stats.Failed-q.stats.DeadLetters {
		return ErrInvariant
	}

	dueCount := 0
	var previous *messageRow
	var walkDue func(*messageRow) error
	walkDue = func(row *messageRow) error {
		if row == nil {
			return nil
		}
		if err := walkDue(row.dueLeft); err != nil {
			return err
		}
		if row.dead || !row.dueLinked || row.topic == nil || row.topic.messages[row.message] != row {
			return ErrInvariant
		}
		if previous != nil && !lessDue(previous, row) {
			return ErrInvariant
		}
		previous = row
		dueCount++
		return walkDue(row.dueRight)
	}
	if err := walkDue(q.dueRoot); err != nil || dueCount != q.liveCount {
		return ErrInvariant
	}

	var live, waiting, dead, messages int
	var attempts int64
	for name, topicRow := range q.topics {
		if topicRow == nil || name == "" || topicRow.topic != name || topicRow.attempts < 0 {
			return ErrInvariant
		}
		if topicRow.live < 0 || topicRow.waiting < 0 || topicRow.dead < 0 || topicRow.waiting > topicRow.live {
			return ErrInvariant
		}
		if len(topicRow.messages) != topicRow.live+topicRow.dead {
			return ErrInvariant
		}
		if len(topicRow.waitHeap) != topicRow.waiting || len(topicRow.deadRows) != topicRow.dead {
			return ErrInvariant
		}
		for i, row := range topicRow.waitHeap {
			if row == nil || !row.waiting || row.dead || row.topic != topicRow || row.waitIdx != i {
				return ErrInvariant
			}
			if i > 0 && lessWaiting(row, topicRow.waitHeap[(i-1)/2]) {
				return ErrInvariant
			}
		}
		partWaiting, partDead := 0, 0
		for messageName, row := range topicRow.messages {
			if row == nil || messageName == "" || row.message != messageName || row.topic != topicRow {
				return ErrInvariant
			}
			if row.attempts < 0 || row.attempts > q.cfg.MaxAttempts || row.revision > q.generation {
				return ErrInvariant
			}
			if row.dead {
				if row.waiting || row.due != 0 || row.dueLinked || row.waitIdx != -1 {
					return ErrInvariant
				}
				partDead++
			} else {
				if !row.dueLinked {
					return ErrInvariant
				}
			}
			if row.waiting {
				if row.waitIdx < 0 || row.waitIdx >= len(topicRow.waitHeap) || topicRow.waitHeap[row.waitIdx] != row {
					return ErrInvariant
				}
				partWaiting++
			} else if !row.dead && row.waitIdx != -1 {
				return ErrInvariant
			}
		}
		deadRows := make(map[*messageRow]bool, len(topicRow.deadRows))
		for _, row := range topicRow.deadRows {
			if row == nil || !row.dead || deadRows[row] {
				return ErrInvariant
			}
			deadRows[row] = true
		}
		if partWaiting != topicRow.waiting || partDead != topicRow.dead {
			return ErrInvariant
		}
		live += topicRow.live
		waiting += topicRow.waiting
		dead += topicRow.dead
		messages += len(topicRow.messages)
		attempts += topicRow.attempts
	}
	if live != q.liveCount || waiting != q.waitCount || dead != q.deadCount || messages != q.msgCount {
		return ErrInvariant
	}
	if attempts != q.stats.Failed || waiting != q.waitCount {
		return ErrInvariant
	}
	return nil
}

// Validate checks the internal consistency of the queue.
func (q *RetryBackoffDeadletter) Validate() error {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.validateLocked()
}

// Summary reports the shape of the queue.
func (q *RetryBackoffDeadletter) Summary() Summary {
	q.mu.Lock()
	defer q.mu.Unlock()
	scheduled := 0
	for _, row := range q.ladder {
		scheduled += row.scheduled
	}
	return Summary{
		Topics: len(q.topics), Live: q.liveCount, Waiting: q.waitCount,
		Dead: q.deadCount, Scheduled: scheduled, Revision: q.generation,
	}
}

// Stats reports the counters of the queue.
func (q *RetryBackoffDeadletter) Stats() Stats {
	q.mu.Lock()
	defer q.mu.Unlock()
	stats := q.stats
	stats.Live = q.liveCount
	stats.Waiting = q.waitCount
	stats.Dead = q.deadCount
	stats.Topics = len(q.topics)
	stats.Revision = q.generation
	return stats
}

// LastEnqueue reports the most recent accepted enqueue.
func (q *RetryBackoffDeadletter) LastEnqueue() EnqueueReceipt {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.lastEnq
}

// LastFail reports the most recent accepted failed delivery.
func (q *RetryBackoffDeadletter) LastFail() FailReceipt {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.lastFail
}

// LastSettle reports the most recent accepted settlement.
func (q *RetryBackoffDeadletter) LastSettle() SettleReceipt {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.lastSettle
}

// LastAdvance reports the most recent accepted clock advance.
func (q *RetryBackoffDeadletter) LastAdvance() AdvanceReport {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.lastAdv
}
