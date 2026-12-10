package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Errors reported while accepting, delivering, retrying, retiring and
// compacting mail, and while restoring a snapshot.
var (
	ErrInvalidMail       = errors.New("mail delivery queue: invalid mail id")
	ErrInvalidRecipient  = errors.New("mail delivery queue: invalid recipient")
	ErrInvalidAttachment = errors.New("mail delivery queue: invalid attachment count")
	ErrMailExists        = errors.New("mail delivery queue: mail already tracked")
	ErrMailUnknown       = errors.New("mail delivery queue: mail not tracked")
	ErrMailDelivered     = errors.New("mail delivery queue: mail already delivered")
	ErrMailNotDue        = errors.New("mail delivery queue: mail not due for delivery")
	ErrMailboxFull       = errors.New("mail delivery queue: recipient mailbox full")
	ErrDuplicateInBatch  = errors.New("mail delivery queue: duplicate mail in batch")
	ErrRecipientUnknown  = errors.New("mail delivery queue: recipient has no tracked or delivered mail")
	ErrCapacity          = errors.New("mail delivery queue: tracked mail capacity exhausted")
	ErrClockRegression   = errors.New("mail delivery queue: clock moved backwards")
	ErrNoDue             = errors.New("mail delivery queue: no retrying mail")
	ErrBadConfig         = errors.New("mail delivery queue: invalid configuration")
	ErrBadSnapshot       = errors.New("mail delivery queue: malformed snapshot")
	ErrInconsistent      = errors.New("mail delivery queue: internal accounting inconsistent")
)

// Documented bounds and defaults for one delivery queue.
const (
	DefaultRetryBackoffTicks = 5
	MaxRetryBackoffTicks     = 100000
	DefaultMaxTracked        = 100000
	MaxTrackedMails          = 200000
	DefaultMailboxCap        = 1000
	MaxMailboxCap            = 100000
	DefaultBucketSpan        = 64
	MaxBucketSpan            = 4096
	DefaultMaxBuckets        = 256
	MaxBuckets               = 4096
	DefaultCompactBatch      = 512
	MaxCompactBatch          = 65536
	MaxMailIDLength          = 64
	MaxRecipientLength       = 64
	MaxAttachments           = 1000
)

// Config bounds one delivery queue. RetryBackoffTicks is how many clock ticks a
// failed delivery waits before it becomes due again. MaxTracked is the hard
// ceiling on live tracked mail. MailboxCap is the maximum number of delivered
// mails one recipient mailbox retains. BucketSpan groups that many ticks into
// one retry bucket and MaxBuckets caps how many retry buckets are retained.
// CompactBatch bounds how many retired shells one compaction frees. A zero value
// is replaced by the documented default; the constructor clips a value outside
// the hard bounds, while Configure rejects it.
type Config struct {
	RetryBackoffTicks int
	MaxTracked        int
	MailboxCap        int
	BucketSpan        int
	MaxBuckets        int
	CompactBatch      int
}

// MailState is the lifecycle state of one mail.
type MailState int

// Lifecycle states of one mail.
const (
	MailQueued MailState = iota + 1
	MailRetrying
	MailDelivered
)

// Stats is a point-in-time counter and gauge view of one queue.
type Stats struct {
	Accepted        uint64
	Duplicates      uint64
	Invalid         uint64
	Deliveries      uint64
	DeliveryRejects uint64
	Retries         uint64
	Advanced        uint64
	Activated       uint64
	Retired         uint64
	Compactions     uint64
	Restores        uint64
	Tracked         int
	Queued          int
	Delivered       int
	Clock           uint64
	Generation      uint64
}

// MailEnvelope is one mail submitted to Accept or AcceptBatch.
type MailEnvelope struct {
	MailID      string
	Recipient   string
	Attachments int
}

// MailStamp is the externally visible state of one tracked mail. Sequence is
// the accept order starting at one. DueAt is the tick at which a retrying mail
// becomes deliverable again and is zero for a queued or delivered mail.
type MailStamp struct {
	MailID      string
	Recipient   string
	Attachments int
	Sequence    uint64
	State       MailState
	Attempts    int
	DueAt       uint64
	DeliveredAt uint64
}

// MailStatus is the status view returned by Status.
type MailStatus = MailStamp

// DeliveryResult reports one successful delivery. Attempt is the delivery
// attempt number, Order is the delivery order, MailboxSize is the recipient
// mailbox size after this delivery and Attachments is the number of attachments
// granted by this delivery.
type DeliveryResult struct {
	MailID      string
	Recipient   string
	Attachments int
	Attempt     int
	Clock       uint64
	Order       uint64
	Generation  uint64
	MailboxSize int
}

// BatchAccept summarizes one successful AcceptBatch call.
type BatchAccept struct {
	Accepted   int
	Generation uint64
}

// BatchDeliver summarizes one successful DeliverBatch call.
type BatchDeliver struct {
	Delivered  int
	Clock      uint64
	Generation uint64
}

// MailDue names the retrying mail whose retry tick comes first. Ties are broken
// by accept sequence.
type MailDue struct {
	MailID    string
	Recipient string
	DueAt     uint64
	Sequence  uint64
}

// RecipientStamp aggregates the tracked mails of one recipient.
type RecipientStamp struct {
	Recipient   string
	Queued      int
	Delivered   int
	Attachments int
}

// MailboxEntry is one delivered mail retained by a recipient mailbox.
type MailboxEntry struct {
	MailID      string
	Attempts    int
	DeliveredAt uint64
	Attachments int
}

// DeliveryRecord is one line of the bounded delivery history returned by
// RecentDeliveries.
type DeliveryRecord struct {
	MailID    string
	Recipient string
	Attempt   int
	Clock     uint64
	Order     uint64
}

// AdvanceResult reports one clock advance. Activated is the number of retrying
// mails that became deliverable again and Buckets is the number of retry buckets
// consumed by the advance.
type AdvanceResult struct {
	Clock     uint64
	Activated int
	Buckets   int
}

// CompactResult reports one compaction. Freed and Remaining count retired shells
// before and after the call, Tracked is the live tracked mail count and Buckets
// is the number of retry buckets still retained.
type CompactResult struct {
	Freed     int
	Remaining int
	Tracked   int
	Buckets   int
}

// IndexStamp is the visible marker of one queue generation.
type IndexStamp struct {
	Generation uint64
	Clock      uint64
	Tracked    int
	Queued     int
	Delivered  int
}

// mailRecord is the private state of one tracked mail.
type mailRecord struct {
	mailID      string
	recipient   string
	attachments int
	sequence    uint64
	state       MailState
	attempts    int
	dueAt       uint64
	deliveredAt uint64
	retired     bool
	retryKey    uint64
	retrySlot   int
	mailboxSlot int
}

// mailboxState is the per-recipient index. The delivery path performs one map
// lookup on this value and never walks the queued set.
type mailboxState struct {
	entries     []*mailRecord
	delivered   int
	pending     int
	attachments int
	tombstones  int
}

// MailDeliveryQueue owns the delivery queue of every tracked mail and the
// recipient mailbox index that retains delivered mail. The two subsystems share
// one accept sequence, one delivery order, one per-recipient mailbox ceiling,
// one tracked-mail ceiling and one generation: accepting a mail puts it into the
// queued set, a failure moves it into a retry bucket, advancing the clock drains
// retry buckets back into the queued set, and a delivery moves the mail from the
// queued set into its recipient mailbox in the same step.
type MailDeliveryQueue struct {
	mu            sync.Mutex
	cfg           Config
	clock         uint64
	generation    uint64
	sequence      uint64
	deliveryOrder uint64
	records       map[string]*mailRecord
	mailboxes     map[string]*mailboxState
	retryBuckets  map[uint64][]*mailRecord
	deliveries    []DeliveryRecord
	deliveryHead  int
	deliveryLen   int
	retired       []*mailRecord
	stats         Stats
}

// NewMailDeliveryQueue returns a ready queue. A zero or out-of-range
// configuration is clipped to the documented defaults and hard bounds; the
// returned object is never nil.
func NewMailDeliveryQueue(cfg Config) *MailDeliveryQueue {
	cfg = normalizeMailConfig(cfg)
	return &MailDeliveryQueue{
		cfg:          cfg,
		generation:   1,
		stats:        Stats{Generation: 1},
		records:      make(map[string]*mailRecord),
		mailboxes:    make(map[string]*mailboxState),
		retryBuckets: make(map[uint64][]*mailRecord),
	}
}

// Config returns the effective configuration of the queue.
func (q *MailDeliveryQueue) Config() Config {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.cfg
}

// Configure validates cfg and replaces the bounds used by subsequent operations.
// Unlike the constructor it rejects a value outside the hard bounds with
// ErrBadConfig and leaves the current state unchanged.
func (q *MailDeliveryQueue) Configure(cfg Config) error {
	if err := validateMailConfig(cfg); err != nil {
		return err
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.cfg = cfg
	q.rebucketRetries()
	q.trimDeliveryHistory()
	return nil
}

// Clock returns the current clock tick.
func (q *MailDeliveryQueue) Clock() uint64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.clock
}

// Generation returns the current queue generation.
func (q *MailDeliveryQueue) Generation() uint64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.generation
}

// Advance moves the clock forward to now, which must not be below the current
// clock; a lower value is rejected with ErrClockRegression. Every retrying mail
// whose retry tick is at or before now becomes deliverable again and rejoins the
// queued set. Only due retry buckets are visited; mails that are still waiting
// out their backoff are not touched.
func (q *MailDeliveryQueue) Advance(now uint64) (AdvanceResult, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if now < q.clock {
		return AdvanceResult{}, ErrClockRegression
	}

	nowBucket := q.retryBucketKey(now)
	keys := make([]uint64, 0, len(q.retryBuckets))
	for key := range q.retryBuckets {
		if key <= nowBucket {
			keys = append(keys, key)
		}
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })

	result := AdvanceResult{Clock: now}
	for _, key := range keys {
		bucket := q.retryBuckets[key]
		if len(bucket) == 0 {
			delete(q.retryBuckets, key)
			continue
		}

		// Detach the bucket before re-bucketing records that are still waiting.
		// Their exact due tick is checked below, so grouping never activates
		// a mail early.
		delete(q.retryBuckets, key)
		future := make([]*mailRecord, 0, len(bucket))
		activated := 0
		for _, rec := range bucket {
			rec.retrySlot = -1
			if rec == nil || rec.retired || rec.state != MailRetrying {
				continue
			}
			if rec.dueAt <= now {
				rec.state = MailQueued
				rec.dueAt = 0
				rec.deliveredAt = 0
				rec.retryKey = 0
				q.stats.Queued++
				activated++
			} else {
				future = append(future, rec)
			}
		}
		for _, rec := range future {
			q.addRetryRecord(rec)
		}
		if activated > 0 {
			result.Activated += activated
			result.Buckets++
			q.stats.Activated += uint64(activated)
		}
	}

	q.clock = now
	q.stats.Clock = now
	q.stats.Advanced++
	return result, nil
}

// Accept validates one envelope and puts the mail into the queued set at the
// current clock. A mail ID and a recipient are each 1 to 64 lowercase letters,
// digits, '-' or '_'. Attachments must be in [0, MaxAttachments]. A malformed
// envelope is rejected with ErrInvalidMail, ErrInvalidRecipient or
// ErrInvalidAttachment before any state change. A duplicate mail is rejected
// with ErrMailExists and a full MaxTracked budget with ErrCapacity. A malformed
// attempt increments Invalid and a duplicate increments Duplicates. The first
// accepted mail has sequence one.
func (q *MailDeliveryQueue) Accept(env MailEnvelope) (MailStamp, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if err := validateEnvelope(env); err != nil {
		q.stats.Invalid++
		return MailStamp{}, err
	}
	if _, ok := q.records[env.MailID]; ok {
		q.stats.Duplicates++
		return MailStamp{}, ErrMailExists
	}
	if q.stats.Tracked >= q.cfg.MaxTracked {
		return MailStamp{}, ErrCapacity
	}

	rec := q.acceptMail(env)
	return stampFor(rec), nil
}

// AcceptBatch validates every envelope and applies the whole batch only when all
// envelopes are well formed, distinct from each other and from the tracked set,
// and the batch fits the remaining capacity. Otherwise nothing is accepted and
// the corresponding error is returned.
func (q *MailDeliveryQueue) AcceptBatch(envs []MailEnvelope) (BatchAccept, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if len(envs) == 0 {
		return BatchAccept{Generation: q.generation}, nil
	}

	invalid := 0
	var firstInvalid error
	for _, env := range envs {
		if err := validateEnvelope(env); err != nil {
			invalid++
			if firstInvalid == nil {
				firstInvalid = err
			}
		}
	}
	if firstInvalid != nil {
		q.stats.Invalid += uint64(invalid)
		return BatchAccept{}, firstInvalid
	}

	seen := make(map[string]struct{}, len(envs))
	duplicateInBatch := 0
	existing := 0
	for _, env := range envs {
		if _, ok := seen[env.MailID]; ok {
			duplicateInBatch++
		} else {
			seen[env.MailID] = struct{}{}
		}
		if _, ok := q.records[env.MailID]; ok {
			existing++
		}
	}
	if duplicateInBatch > 0 {
		q.stats.Duplicates += uint64(duplicateInBatch)
		return BatchAccept{}, ErrDuplicateInBatch
	}
	if existing > 0 {
		q.stats.Duplicates += uint64(existing)
		return BatchAccept{}, ErrMailExists
	}
	if len(envs) > q.cfg.MaxTracked-q.stats.Tracked {
		return BatchAccept{}, ErrCapacity
	}

	for _, env := range envs {
		q.acceptMail(env)
	}
	return BatchAccept{Accepted: len(envs), Generation: q.generation}, nil
}

// Deliver delivers one due mail at the current clock. A queued mail is due
// immediately; a retrying mail is due at its retry tick. An unknown mail is
// rejected with ErrMailUnknown, an already delivered mail with ErrMailDelivered,
// a mail still waiting out its backoff with ErrMailNotDue and a full recipient
// mailbox with ErrMailboxFull. Each rejected attempt increments DeliveryRejects.
// A successful delivery grants the attachments once, increments the attempt
// counter and appends the mail to its recipient mailbox. Exactly one delivery can
// succeed for one mail.
func (q *MailDeliveryQueue) Deliver(mailID string) (DeliveryResult, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if !validIdent(mailID, MaxMailIDLength) {
		q.stats.DeliveryRejects++
		return DeliveryResult{}, ErrInvalidMail
	}
	rec, err := q.liveRecord(mailID)
	if err != nil {
		q.stats.DeliveryRejects++
		return DeliveryResult{}, err
	}
	if rec.state == MailDelivered {
		q.stats.DeliveryRejects++
		return DeliveryResult{}, ErrMailDelivered
	}
	if rec.state == MailRetrying && rec.dueAt > q.clock {
		q.stats.DeliveryRejects++
		return DeliveryResult{}, ErrMailNotDue
	}

	// This is the single recipient-index lookup on the delivery path.
	box := q.mailboxes[rec.recipient]
	if box != nil && box.delivered >= q.cfg.MailboxCap {
		q.stats.DeliveryRejects++
		return DeliveryResult{}, ErrMailboxFull
	}
	if box == nil {
		box = &mailboxState{}
		q.mailboxes[rec.recipient] = box
	}
	result := q.commitDelivery(rec, box)
	return result, nil
}

// DeliverBatch validates every mail first and delivers the whole batch only when
// each mail is tracked, undelivered, due and distinct inside the batch, and every
// recipient mailbox can take its share. Otherwise nothing is delivered and the
// corresponding error is returned. All successful deliveries in one batch share
// the current clock and delivery order.
func (q *MailDeliveryQueue) DeliverBatch(mailIDs []string) (BatchDeliver, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if len(mailIDs) == 0 {
		return BatchDeliver{Clock: q.clock, Generation: q.generation}, nil
	}

	pending := make([]*mailRecord, len(mailIDs))
	boxes := make([]*mailboxState, len(mailIDs))
	seen := make(map[string]struct{}, len(mailIDs))
	required := make(map[string]int, len(mailIDs))

	var validationErr error
	for i, mailID := range mailIDs {
		if !validIdent(mailID, MaxMailIDLength) {
			validationErr = ErrInvalidMail
			break
		}
		if _, ok := seen[mailID]; ok {
			validationErr = ErrDuplicateInBatch
			break
		}
		seen[mailID] = struct{}{}

		rec, err := q.liveRecord(mailID)
		if err != nil {
			validationErr = err
			break
		}
		if rec.state == MailDelivered {
			validationErr = ErrMailDelivered
			break
		}
		if rec.state == MailRetrying && rec.dueAt > q.clock {
			validationErr = ErrMailNotDue
			break
		}

		box := q.mailboxes[rec.recipient]
		if box == nil {
			box = &mailboxState{}
		}
		available := q.cfg.MailboxCap - box.delivered - required[rec.recipient]
		if available < 1 {
			validationErr = ErrMailboxFull
			break
		}
		required[rec.recipient]++
		pending[i] = rec
		boxes[i] = box
	}
	if validationErr != nil {
		q.stats.DeliveryRejects += uint64(len(mailIDs))
		return BatchDeliver{}, validationErr
	}

	// No mailbox may have been created by validation, so it is safe to create
	// missing entries only after the whole batch has passed its checks.
	for i, rec := range pending {
		if boxes[i] == nil {
			box := q.mailboxes[rec.recipient]
			if box == nil {
				box = &mailboxState{}
				q.mailboxes[rec.recipient] = box
			}
			boxes[i] = box
		}
	}
	for i, rec := range pending {
		q.commitDelivery(rec, boxes[i])
	}
	return BatchDeliver{Delivered: len(pending), Clock: q.clock, Generation: q.generation}, nil
}

// Fail records one failed delivery attempt and moves the mail into the retry set
// at clock plus RetryBackoffTicks. An unknown mail is rejected with
// ErrMailUnknown and an already delivered mail with ErrMailDelivered.
func (q *MailDeliveryQueue) Fail(mailID string) (MailStamp, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if !validIdent(mailID, MaxMailIDLength) {
		return MailStamp{}, ErrInvalidMail
	}
	rec, err := q.liveRecord(mailID)
	if err != nil {
		return MailStamp{}, err
	}
	if rec.state == MailDelivered {
		return MailStamp{}, ErrMailDelivered
	}

	switch rec.state {
	case MailQueued:
		q.stats.Queued--
	case MailRetrying:
		q.removeRetryRecord(rec)
	case MailDelivered:
		return MailStamp{}, ErrMailDelivered
	}

	rec.state = MailRetrying
	rec.attempts++
	rec.deliveredAt = 0
	rec.dueAt = saturatingAdd(q.clock, uint64(q.cfg.RetryBackoffTicks))
	q.addRetryRecord(rec)
	q.stats.Retries++
	return stampFor(rec), nil
}

// Status returns the visible state of one tracked mail. An unknown mail is
// rejected with ErrMailUnknown.
func (q *MailDeliveryQueue) Status(mailID string) (MailStatus, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if !validIdent(mailID, MaxMailIDLength) {
		return MailStatus{}, ErrInvalidMail
	}
	rec, err := q.liveRecord(mailID)
	if err != nil {
		return MailStatus{}, err
	}
	return stampFor(rec), nil
}

// Attempts returns how many delivery attempts one mail has recorded. An unknown
// mail is rejected with ErrMailUnknown.
func (q *MailDeliveryQueue) Attempts(mailID string) (int, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if !validIdent(mailID, MaxMailIDLength) {
		return 0, ErrInvalidMail
	}
	rec, err := q.liveRecord(mailID)
	if err != nil {
		return 0, err
	}
	return rec.attempts, nil
}

// DueAt returns the tick at which one retrying mail becomes deliverable again. A
// queued or delivered mail reports zero. An unknown mail is rejected with
// ErrMailUnknown.
func (q *MailDeliveryQueue) DueAt(mailID string) (uint64, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if !validIdent(mailID, MaxMailIDLength) {
		return 0, ErrInvalidMail
	}
	rec, err := q.liveRecord(mailID)
	if err != nil {
		return 0, err
	}
	if rec.state != MailRetrying {
		return 0, nil
	}
	return rec.dueAt, nil
}

// Mailbox lists the delivered mail of one recipient in delivery order, oldest
// first. A non-positive limit returns an empty list. A recipient without any
// delivered mail returns an empty list.
func (q *MailDeliveryQueue) Mailbox(recipient string, limit int) ([]MailboxEntry, error) {
	if !validIdent(recipient, MaxRecipientLength) {
		return nil, ErrInvalidRecipient
	}
	if limit <= 0 {
		return []MailboxEntry{}, nil
	}

	q.mu.Lock()
	defer q.mu.Unlock()
	box := q.mailboxes[recipient]
	if box == nil || box.delivered == 0 {
		return []MailboxEntry{}, nil
	}
	out := make([]MailboxEntry, 0, minInt(limit, box.delivered))
	for _, rec := range box.entries {
		if rec == nil {
			continue
		}
		out = append(out, mailboxEntryFor(rec))
		if len(out) == limit {
			break
		}
	}
	return out, nil
}

// RecipientReport aggregates the tracked mails of one recipient. A recipient
// without any tracked mail and without any delivered mail is rejected with
// ErrRecipientUnknown.
func (q *MailDeliveryQueue) RecipientReport(recipient string) (RecipientStamp, error) {
	if !validIdent(recipient, MaxRecipientLength) {
		return RecipientStamp{}, ErrInvalidRecipient
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	box := q.mailboxes[recipient]
	if box == nil || (box.pending == 0 && box.delivered == 0) {
		return RecipientStamp{}, ErrRecipientUnknown
	}
	return RecipientStamp{
		Recipient:   recipient,
		Queued:      box.pending,
		Delivered:   box.delivered,
		Attachments: box.attachments,
	}, nil
}

// NextDue returns the retrying mail whose retry tick comes first, with ties
// broken by accept sequence. When no mail is retrying the call is rejected with
// ErrNoDue.
func (q *MailDeliveryQueue) NextDue() (MailDue, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	var best *mailRecord
	for _, bucket := range q.retryBuckets {
		for _, rec := range bucket {
			if rec == nil || rec.retired || rec.state != MailRetrying {
				continue
			}
			if best == nil || rec.dueAt < best.dueAt || (rec.dueAt == best.dueAt && rec.sequence < best.sequence) {
				best = rec
			}
		}
	}
	if best == nil {
		return MailDue{}, ErrNoDue
	}
	return MailDue{
		MailID:    best.mailID,
		Recipient: best.recipient,
		DueAt:     best.dueAt,
		Sequence:  best.sequence,
	}, nil
}

// RecentDeliveries returns the delivery history newest first. Only the newest
// MaxTracked deliveries are retained; a non-positive limit returns an empty
// list.
func (q *MailDeliveryQueue) RecentDeliveries(limit int) ([]DeliveryRecord, error) {
	if limit <= 0 {
		return []DeliveryRecord{}, nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()

	n := minInt(limit, q.deliveryLen)
	out := make([]DeliveryRecord, 0, n)
	for i := q.deliveryLen - 1; i >= q.deliveryLen-n; i-- {
		out = append(out, q.deliveryAt(i))
	}
	return out, nil
}

// Retire removes one tracked mail from the queued set, its retry bucket and its
// recipient mailbox, whether it is queued, retrying or delivered, and keeps its
// shell for a later compaction. An unknown mail is rejected with ErrMailUnknown.
func (q *MailDeliveryQueue) Retire(mailID string) (MailStamp, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if !validIdent(mailID, MaxMailIDLength) {
		return MailStamp{}, ErrInvalidMail
	}
	rec, err := q.liveRecord(mailID)
	if err != nil {
		return MailStamp{}, err
	}
	stamp := stampFor(rec)
	box := q.mailboxes[rec.recipient]

	switch rec.state {
	case MailQueued:
		q.stats.Queued--
		if box != nil {
			box.pending--
		}
	case MailRetrying:
		q.removeRetryRecord(rec)
		if box != nil {
			box.pending--
		}
	case MailDelivered:
		if box != nil {
			q.removeMailboxEntry(box, rec)
		}
		q.stats.Delivered--
	default:
		return MailStamp{}, ErrInconsistent
	}

	rec.retired = true
	rec.retrySlot = -1
	rec.mailboxSlot = -1
	q.retired = append(q.retired, rec)
	q.stats.Tracked--
	q.stats.Retired++

	if box != nil && box.pending == 0 && box.delivered == 0 {
		delete(q.mailboxes, rec.recipient)
	}
	return stamp, nil
}

// RotateIndex advances the queue generation and returns the new marker. Queued
// and retrying mails keep their due ticks and mailboxes keep their delivery
// order; the rotation only changes which generation subsequent answers are
// attributed to.
func (q *MailDeliveryQueue) RotateIndex() (IndexStamp, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.generation++
	q.stats.Generation = q.generation
	return IndexStamp{
		Generation: q.generation,
		Clock:      q.clock,
		Tracked:    q.stats.Tracked,
		Queued:     q.stats.Queued,
		Delivered:  q.stats.Delivered,
	}, nil
}

// Compact frees up to CompactBatch retired shells, oldest first, and drops empty
// retry buckets and empty mailboxes. The completed call reports the freed shells,
// the shells left for a later call, the live tracked mail count and the number of
// retry buckets retained.
func (q *MailDeliveryQueue) Compact() (CompactResult, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	freed := 0
	for freed < q.cfg.CompactBatch && len(q.retired) > 0 {
		rec := q.retired[0]
		q.retired[0] = nil
		q.retired = q.retired[1:]
		if rec != nil {
			if current := q.records[rec.mailID]; current == rec {
				delete(q.records, rec.mailID)
			}
		}
		freed++
	}
	if len(q.retired) == 0 {
		q.retired = nil
	}

	for key, bucket := range q.retryBuckets {
		if len(bucket) == 0 {
			delete(q.retryBuckets, key)
		}
	}
	for recipient, box := range q.mailboxes {
		if box.pending == 0 && box.delivered == 0 {
			delete(q.mailboxes, recipient)
		}
	}

	q.stats.Compactions++
	return CompactResult{
		Freed:     freed,
		Remaining: len(q.retired),
		Tracked:   q.stats.Tracked,
		Buckets:   len(q.retryBuckets),
	}, nil
}

// Capacity returns the effective tracked-mail ceiling.
func (q *MailDeliveryQueue) Capacity() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.cfg.MaxTracked
}

// TrackedCount returns the number of live tracked mail, excluding retired
// shells.
func (q *MailDeliveryQueue) TrackedCount() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.stats.Tracked
}

// QueuedCount returns the number of mails currently in the queued set.
func (q *MailDeliveryQueue) QueuedCount() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.stats.Queued
}

// DeliveredCount returns the number of delivered mails retained by mailboxes.
func (q *MailDeliveryQueue) DeliveredCount() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.stats.Delivered
}

// Stats returns the counters and current gauges of the queue.
func (q *MailDeliveryQueue) Stats() Stats {
	q.mu.Lock()
	defer q.mu.Unlock()
	stats := q.stats
	stats.Clock = q.clock
	stats.Generation = q.generation
	return stats
}

// Verify checks that the queued set, the retry buckets, the recipient mailboxes
// and the counters agree with each other. Any disagreement is reported as
// ErrInconsistent.
func (q *MailDeliveryQueue) Verify() error {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.verifyLocked()
}

// Snapshot returns one opaque, self-contained image of the queue: the effective
// configuration, the clock, the generation, the accept and delivery orders,
// every live and settled mail, the retry buckets, the recipient mailboxes, the
// bounded delivery history and the counters. A queue restored from the image
// answers every check and continues every delivery exactly like the source
// queue.
func (q *MailDeliveryQueue) Snapshot() ([]byte, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	state := q.snapshotStateLocked()
	payload, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(payload)
	envelope := snapshotEnvelope{
		Magic:    snapshotMagic,
		Version:  snapshotVersion,
		Checksum: hex.EncodeToString(sum[:]),
		Payload:  json.RawMessage(payload),
	}
	return json.Marshal(envelope)
}

// Restore validates a snapshot in full and only then replaces the queue state. A
// nil, truncated, corrupted or internally inconsistent image is rejected with
// ErrBadSnapshot and leaves the queue unchanged.
func (q *MailDeliveryQueue) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil || envelope.Magic != snapshotMagic || envelope.Version != snapshotVersion || len(envelope.Payload) == 0 {
		return ErrBadSnapshot
	}
	sum := sha256.Sum256(envelope.Payload)
	if envelope.Checksum != hex.EncodeToString(sum[:]) {
		return ErrBadSnapshot
	}

	var state snapshotState
	if err := json.Unmarshal(envelope.Payload, &state); err != nil {
		return ErrBadSnapshot
	}
	restored, err := buildQueueFromSnapshot(state)
	if err != nil {
		return ErrBadSnapshot
	}

	q.mu.Lock()
	defer q.mu.Unlock()
	q.cfg = restored.cfg
	q.clock = restored.clock
	q.generation = restored.generation
	q.sequence = restored.sequence
	q.deliveryOrder = restored.deliveryOrder
	q.records = restored.records
	q.mailboxes = restored.mailboxes
	q.retryBuckets = restored.retryBuckets
	q.deliveries = restored.deliveries
	q.deliveryHead = restored.deliveryHead
	q.deliveryLen = restored.deliveryLen
	q.retired = restored.retired
	q.stats = restored.stats
	return nil
}

const (
	snapshotMagic   = "game-mail-delivery-queue"
	snapshotVersion = 1
)

type snapshotEnvelope struct {
	Magic    string          `json:"magic"`
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	Payload  json.RawMessage `json:"payload"`
}

type snapshotState struct {
	Config        Config            `json:"config"`
	Clock         uint64            `json:"clock"`
	Generation    uint64            `json:"generation"`
	Sequence      uint64            `json:"sequence"`
	DeliveryOrder uint64            `json:"delivery_order"`
	Records       []snapshotRecord  `json:"records"`
	Retired       []string          `json:"retired"`
	Mailboxes     []snapshotMailbox `json:"mailboxes"`
	RetryBuckets  []snapshotBucket  `json:"retry_buckets"`
	Deliveries    []DeliveryRecord  `json:"deliveries"`
	Stats         Stats             `json:"stats"`
}

type snapshotRecord struct {
	MailID      string    `json:"mail_id"`
	Recipient   string    `json:"recipient"`
	Attachments int       `json:"attachments"`
	Sequence    uint64    `json:"sequence"`
	State       MailState `json:"state"`
	Attempts    int       `json:"attempts"`
	DueAt       uint64    `json:"due_at"`
	DeliveredAt uint64    `json:"delivered_at"`
	Retired     bool      `json:"retired"`
}

type snapshotMailbox struct {
	Recipient string   `json:"recipient"`
	MailIDs   []string `json:"mail_ids"`
}

type snapshotBucket struct {
	Key     uint64   `json:"key"`
	MailIDs []string `json:"mail_ids"`
}

func validateEnvelope(env MailEnvelope) error {
	if !validIdent(env.MailID, MaxMailIDLength) {
		return ErrInvalidMail
	}
	if !validIdent(env.Recipient, MaxRecipientLength) {
		return ErrInvalidRecipient
	}
	if env.Attachments < 0 || env.Attachments > MaxAttachments {
		return ErrInvalidAttachment
	}
	return nil
}

func validIdent(value string, maxLen int) bool {
	if len(value) == 0 || len(value) > maxLen {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			continue
		}
		return false
	}
	return true
}

func stampFor(rec *mailRecord) MailStamp {
	return MailStamp{
		MailID:      rec.mailID,
		Recipient:   rec.recipient,
		Attachments: rec.attachments,
		Sequence:    rec.sequence,
		State:       rec.state,
		Attempts:    rec.attempts,
		DueAt:       rec.dueAt,
		DeliveredAt: rec.deliveredAt,
	}
}

func mailboxEntryFor(rec *mailRecord) MailboxEntry {
	return MailboxEntry{
		MailID:      rec.mailID,
		Attempts:    rec.attempts,
		DeliveredAt: rec.deliveredAt,
		Attachments: rec.attachments,
	}
}

func saturatingAdd(a, b uint64) uint64 {
	if ^uint64(0)-a < b {
		return ^uint64(0)
	}
	return a + b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func (q *MailDeliveryQueue) liveRecord(mailID string) (*mailRecord, error) {
	rec := q.records[mailID]
	if rec == nil || rec.retired {
		return nil, ErrMailUnknown
	}
	return rec, nil
}

func (q *MailDeliveryQueue) acceptMail(env MailEnvelope) *mailRecord {
	q.sequence++
	rec := &mailRecord{
		mailID:      env.MailID,
		recipient:   env.Recipient,
		attachments: env.Attachments,
		sequence:    q.sequence,
		state:       MailQueued,
		retrySlot:   -1,
		mailboxSlot: -1,
	}
	q.records[rec.mailID] = rec

	box := q.mailboxes[rec.recipient]
	if box == nil {
		box = &mailboxState{}
		q.mailboxes[rec.recipient] = box
	}
	box.pending++

	q.stats.Accepted++
	q.stats.Tracked++
	q.stats.Queued++
	return rec
}

func (q *MailDeliveryQueue) commitDelivery(rec *mailRecord, box *mailboxState) DeliveryResult {
	wasQueued := rec.state == MailQueued
	if rec.state == MailRetrying {
		q.removeRetryRecord(rec)
	}
	if wasQueued {
		q.stats.Queued--
	}

	rec.state = MailDelivered
	rec.attempts++
	rec.dueAt = 0
	rec.retryKey = 0
	rec.deliveredAt = q.clock
	rec.mailboxSlot = len(box.entries)
	box.entries = append(box.entries, rec)
	if box.pending > 0 {
		box.pending--
	}
	box.delivered++
	box.attachments += rec.attachments

	q.stats.Delivered++
	q.stats.Deliveries++
	q.deliveryOrder++
	order := q.deliveryOrder
	q.appendDelivery(DeliveryRecord{
		MailID:    rec.mailID,
		Recipient: rec.recipient,
		Attempt:   rec.attempts,
		Clock:     q.clock,
		Order:     order,
	})
	return DeliveryResult{
		MailID:      rec.mailID,
		Recipient:   rec.recipient,
		Attachments: rec.attachments,
		Attempt:     rec.attempts,
		Clock:       q.clock,
		Order:       order,
		Generation:  q.generation,
		MailboxSize: box.delivered,
	}
}

func (q *MailDeliveryQueue) removeMailboxEntry(box *mailboxState, rec *mailRecord) {
	slot := rec.mailboxSlot
	if slot < 0 || slot >= len(box.entries) || box.entries[slot] != rec {
		for i, candidate := range box.entries {
			if candidate == rec {
				slot = i
				break
			}
		}
	}
	if slot < 0 || slot >= len(box.entries) || box.entries[slot] != rec {
		return
	}
	box.entries[slot] = nil
	rec.mailboxSlot = -1
	box.delivered--
	box.tombstones++
	box.attachments -= rec.attachments
	if box.attachments < 0 {
		box.attachments = 0
	}
	if box.delivered == 0 {
		box.entries = nil
		box.tombstones = 0
	} else if box.tombstones >= 32 && box.tombstones >= box.delivered {
		q.compactMailboxEntries(box)
	}
}

func (q *MailDeliveryQueue) compactMailboxEntries(box *mailboxState) {
	entries := make([]*mailRecord, 0, box.delivered)
	for _, rec := range box.entries {
		if rec == nil {
			continue
		}
		rec.mailboxSlot = len(entries)
		entries = append(entries, rec)
	}
	box.entries = entries
	box.tombstones = 0
}

func (q *MailDeliveryQueue) appendDelivery(record DeliveryRecord) {
	if q.deliveryLen > q.cfg.MaxTracked {
		q.trimDeliveryHistory()
	}
	max := q.cfg.MaxTracked

	if q.deliveryLen < len(q.deliveries) {
		index := (q.deliveryHead + q.deliveryLen) % len(q.deliveries)
		q.deliveries[index] = record
		q.deliveryLen++
		return
	}

	if q.deliveryLen < max {
		capacity := len(q.deliveries) * 2
		if capacity < 8 {
			capacity = 8
		}
		if capacity > max {
			capacity = max
		}
		if capacity <= q.deliveryLen {
			capacity = q.deliveryLen + 1
		}
		history := make([]DeliveryRecord, capacity)
		for i := 0; i < q.deliveryLen; i++ {
			history[i] = q.deliveryAt(i)
		}
		q.deliveries = history
		q.deliveryHead = 0
		q.deliveries[q.deliveryLen] = record
		q.deliveryLen++
		return
	}

	if len(q.deliveries) > max {
		q.trimDeliveryHistory()
	}
	q.deliveries[q.deliveryHead] = record
	q.deliveryHead = (q.deliveryHead + 1) % len(q.deliveries)
}

func (q *MailDeliveryQueue) deliveryAt(index int) DeliveryRecord {
	if len(q.deliveries) == 0 {
		return DeliveryRecord{}
	}
	return q.deliveries[(q.deliveryHead+index)%len(q.deliveries)]
}

func (q *MailDeliveryQueue) trimDeliveryHistory() {
	max := q.cfg.MaxTracked
	if q.deliveryLen == 0 {
		q.deliveries = nil
		q.deliveryHead = 0
		q.deliveryLen = 0
		return
	}
	drop := 0
	if q.deliveryLen > max {
		drop = q.deliveryLen - max
	}
	kept := q.deliveryLen - drop
	history := make([]DeliveryRecord, kept)
	for i := 0; i < kept; i++ {
		history[i] = q.deliveryAt(drop + i)
	}
	q.deliveries = history
	q.deliveryHead = 0
	q.deliveryLen = kept
}

func (q *MailDeliveryQueue) retryBucketKey(dueAt uint64) uint64 {
	return dueAt / uint64(q.cfg.BucketSpan)
}

func (q *MailDeliveryQueue) addRetryRecord(rec *mailRecord) {
	key := q.retryBucketKey(rec.dueAt)
	bucket, exists := q.retryBuckets[key]
	if !exists && len(q.retryBuckets) >= q.cfg.MaxBuckets {
		// Keep the retry set bounded without losing a mail or making it due
		// early. A new bucket is folded into the earliest bucket, whose key is
		// never later than the mail's true bucket. Exact due ticks are still
		// checked during Advance.
		var minKey uint64
		found := false
		for candidate := range q.retryBuckets {
			if !found || candidate < minKey {
				minKey = candidate
				found = true
			}
		}
		if !found {
			bucket = nil
		} else if key < minKey {
			old := q.retryBuckets[minKey]
			delete(q.retryBuckets, minKey)
			merged := make([]*mailRecord, 0, len(old)+1)
			for _, member := range old {
				if member == nil {
					continue
				}
				member.retryKey = key
				member.retrySlot = len(merged)
				merged = append(merged, member)
			}
			q.retryBuckets[key] = merged
			bucket = merged
		} else {
			key = minKey
			bucket = q.retryBuckets[key]
		}
	}

	if bucket == nil {
		bucket = make([]*mailRecord, 0, 1)
	}
	rec.retryKey = key
	rec.retrySlot = len(bucket)
	bucket = append(bucket, rec)
	q.retryBuckets[key] = bucket
}

func (q *MailDeliveryQueue) removeRetryRecord(rec *mailRecord) {
	if rec.retrySlot < 0 {
		return
	}
	bucket := q.retryBuckets[rec.retryKey]
	slot := rec.retrySlot
	if slot >= len(bucket) || bucket[slot] != rec {
		slot = -1
		for i, candidate := range bucket {
			if candidate == rec {
				slot = i
				break
			}
		}
	}
	if slot < 0 {
		rec.retrySlot = -1
		return
	}
	last := len(bucket) - 1
	if slot != last {
		bucket[slot] = bucket[last]
		bucket[slot].retrySlot = slot
	}
	bucket[last] = nil
	bucket = bucket[:last]
	rec.retrySlot = -1
	if len(bucket) == 0 {
		delete(q.retryBuckets, rec.retryKey)
	} else {
		q.retryBuckets[rec.retryKey] = bucket
	}
}

func (q *MailDeliveryQueue) rebucketRetries() {
	old := q.retryBuckets
	q.retryBuckets = make(map[uint64][]*mailRecord, len(old))
	for _, bucket := range old {
		for _, rec := range bucket {
			if rec == nil || rec.retired || rec.state != MailRetrying {
				continue
			}
			rec.retrySlot = -1
			q.addRetryRecord(rec)
		}
	}
}

func (q *MailDeliveryQueue) verifyLocked() error {
	if q.stats.Tracked < 0 || q.stats.Queued < 0 || q.stats.Delivered < 0 {
		return ErrInconsistent
	}
	if q.stats.Accepted != q.sequence || q.stats.Deliveries != q.deliveryOrder {
		return ErrInconsistent
	}
	if q.stats.Clock != q.clock || q.stats.Generation != q.generation {
		return ErrInconsistent
	}
	if q.deliveryLen < 0 || q.deliveryLen > q.cfg.MaxTracked || q.deliveryLen > len(q.deliveries) {
		return ErrInconsistent
	}

	live := 0
	queued := 0
	delivered := 0
	retiredRecords := 0
	sequences := make(map[uint64]string, len(q.records))
	pendingByRecipient := make(map[string]int, len(q.mailboxes))
	retrySeen := make(map[*mailRecord]bool, len(q.records))
	mailboxSeen := make(map[*mailRecord]bool, len(q.records))

	for mailID, rec := range q.records {
		if rec == nil || rec.mailID != mailID || !validIdent(rec.mailID, MaxMailIDLength) || !validIdent(rec.recipient, MaxRecipientLength) {
			return ErrInconsistent
		}
		if rec.attachments < 0 || rec.attachments > MaxAttachments || rec.attempts < 0 || rec.sequence == 0 {
			return ErrInconsistent
		}
		if previous, ok := sequences[rec.sequence]; ok && previous != mailID {
			return ErrInconsistent
		}
		sequences[rec.sequence] = mailID

		if rec.retired {
			retiredRecords++
			if rec.state < MailQueued || rec.state > MailDelivered || rec.retrySlot >= 0 || rec.mailboxSlot >= 0 {
				return ErrInconsistent
			}
			continue
		}

		live++
		switch rec.state {
		case MailQueued:
			queued++
			if rec.dueAt != 0 || rec.deliveredAt != 0 || rec.retrySlot >= 0 || rec.mailboxSlot >= 0 {
				return ErrInconsistent
			}
		case MailRetrying:
			if rec.dueAt == 0 || rec.retrySlot < 0 || rec.mailboxSlot >= 0 {
				return ErrInconsistent
			}
			bucket := q.retryBuckets[rec.retryKey]
			if rec.retrySlot >= len(bucket) || bucket[rec.retrySlot] != rec {
				return ErrInconsistent
			}
		case MailDelivered:
			delivered++
			if rec.dueAt != 0 || rec.retrySlot >= 0 || rec.mailboxSlot < 0 {
				return ErrInconsistent
			}
			box := q.mailboxes[rec.recipient]
			if box == nil || rec.mailboxSlot >= len(box.entries) || box.entries[rec.mailboxSlot] != rec {
				return ErrInconsistent
			}
		default:
			return ErrInconsistent
		}
		pendingByRecipient[rec.recipient]++
		if rec.state == MailDelivered {
			pendingByRecipient[rec.recipient]--
		}
	}

	if live != q.stats.Tracked || queued != q.stats.Queued || delivered != q.stats.Delivered {
		return ErrInconsistent
	}
	if retiredRecords != len(q.retired) {
		return ErrInconsistent
	}

	retiredSeen := make(map[*mailRecord]bool, len(q.retired))
	for _, rec := range q.retired {
		if rec == nil || !rec.retired || retiredSeen[rec] {
			return ErrInconsistent
		}
		retiredSeen[rec] = true
	}

	if len(q.retryBuckets) > q.cfg.MaxBuckets {
		return ErrInconsistent
	}
	retryCount := 0
	for key, bucket := range q.retryBuckets {
		if len(bucket) == 0 {
			return ErrInconsistent
		}
		for index, rec := range bucket {
			if rec == nil || rec.retired || rec.state != MailRetrying || rec.retryKey != key || rec.retrySlot != index {
				return ErrInconsistent
			}
			if key > q.retryBucketKey(rec.dueAt) {
				return ErrInconsistent
			}
			if retrySeen[rec] {
				return ErrInconsistent
			}
			retrySeen[rec] = true
			retryCount++
		}
	}
	retryRecords := 0
	for _, rec := range q.records {
		if rec != nil && !rec.retired && rec.state == MailRetrying {
			retryRecords++
		}
	}
	if retryCount != retryRecords {
		return ErrInconsistent
	}

	for recipient, box := range q.mailboxes {
		if box == nil || !validIdent(recipient, MaxRecipientLength) {
			return ErrInconsistent
		}
		entriesDelivered := 0
		entriesAttachments := 0
		var lastDeliveredAt uint64
		for index, rec := range box.entries {
			if rec == nil {
				continue
			}
			if rec.retired || rec.state != MailDelivered || rec.recipient != recipient || rec.mailboxSlot != index || mailboxSeen[rec] {
				return ErrInconsistent
			}
			if entriesDelivered > 0 && rec.deliveredAt < lastDeliveredAt {
				return ErrInconsistent
			}
			lastDeliveredAt = rec.deliveredAt
			mailboxSeen[rec] = true
			entriesDelivered++
			entriesAttachments += rec.attachments
		}
		if entriesDelivered != box.delivered || entriesAttachments != box.attachments {
			return ErrInconsistent
		}
		if box.pending != pendingByRecipient[recipient] {
			return ErrInconsistent
		}
		if box.pending == 0 && box.delivered == 0 {
			return ErrInconsistent
		}
	}
	if len(mailboxSeen) != delivered {
		return ErrInconsistent
	}
	if len(retrySeen) != retryRecords {
		return ErrInconsistent
	}

	if q.deliveryLen > 0 {
		firstOrder := q.deliveryOrder - uint64(q.deliveryLen) + 1
		for i := 0; i < q.deliveryLen; i++ {
			record := q.deliveryAt(i)
			if !validIdent(record.MailID, MaxMailIDLength) || !validIdent(record.Recipient, MaxRecipientLength) {
				return ErrInconsistent
			}
			if record.Attempt < 1 || record.Order != firstOrder+uint64(i) {
				return ErrInconsistent
			}
			if record.Clock > q.clock {
				return ErrInconsistent
			}
		}
	}
	if q.stats.Retired < uint64(len(q.retired)) {
		return ErrInconsistent
	}
	return nil
}

func (q *MailDeliveryQueue) snapshotStateLocked() snapshotState {
	records := make([]snapshotRecord, 0, len(q.records))
	for _, rec := range q.records {
		records = append(records, snapshotRecord{
			MailID:      rec.mailID,
			Recipient:   rec.recipient,
			Attachments: rec.attachments,
			Sequence:    rec.sequence,
			State:       rec.state,
			Attempts:    rec.attempts,
			DueAt:       rec.dueAt,
			DeliveredAt: rec.deliveredAt,
			Retired:     rec.retired,
		})
	}
	sort.Slice(records, func(i, j int) bool { return records[i].Sequence < records[j].Sequence })

	retired := make([]string, 0, len(q.retired))
	for _, rec := range q.retired {
		retired = append(retired, rec.mailID)
	}

	mailboxes := make([]snapshotMailbox, 0, len(q.mailboxes))
	for recipient, box := range q.mailboxes {
		if box.pending == 0 && box.delivered == 0 {
			continue
		}
		ids := make([]string, 0, box.delivered)
		for _, rec := range box.entries {
			if rec != nil {
				ids = append(ids, rec.mailID)
			}
		}
		mailboxes = append(mailboxes, snapshotMailbox{Recipient: recipient, MailIDs: ids})
	}
	sort.Slice(mailboxes, func(i, j int) bool { return mailboxes[i].Recipient < mailboxes[j].Recipient })

	buckets := make([]snapshotBucket, 0, len(q.retryBuckets))
	for key, bucket := range q.retryBuckets {
		ids := make([]string, 0, len(bucket))
		for _, rec := range bucket {
			if rec != nil {
				ids = append(ids, rec.mailID)
			}
		}
		buckets = append(buckets, snapshotBucket{Key: key, MailIDs: ids})
	}
	sort.Slice(buckets, func(i, j int) bool { return buckets[i].Key < buckets[j].Key })

	deliveries := make([]DeliveryRecord, q.deliveryLen)
	for i := 0; i < q.deliveryLen; i++ {
		deliveries[i] = q.deliveryAt(i)
	}

	stats := q.stats
	stats.Clock = q.clock
	stats.Generation = q.generation
	return snapshotState{
		Config:        q.cfg,
		Clock:         q.clock,
		Generation:    q.generation,
		Sequence:      q.sequence,
		DeliveryOrder: q.deliveryOrder,
		Records:       records,
		Retired:       retired,
		Mailboxes:     mailboxes,
		RetryBuckets:  buckets,
		Deliveries:    deliveries,
		Stats:         stats,
	}
}

func buildQueueFromSnapshot(state snapshotState) (*MailDeliveryQueue, error) {
	if err := validateMailConfig(state.Config); err != nil {
		return nil, err
	}
	if state.Generation == 0 || state.Stats.Accepted != state.Sequence || state.Stats.Deliveries != state.DeliveryOrder {
		return nil, ErrBadSnapshot
	}

	q := &MailDeliveryQueue{
		cfg:           state.Config,
		clock:         state.Clock,
		generation:    state.Generation,
		sequence:      state.Sequence,
		deliveryOrder: state.DeliveryOrder,
		records:       make(map[string]*mailRecord, len(state.Records)),
		mailboxes:     make(map[string]*mailboxState),
		retryBuckets:  make(map[uint64][]*mailRecord),
		stats:         state.Stats,
	}

	for _, item := range state.Records {
		if !validIdent(item.MailID, MaxMailIDLength) || !validIdent(item.Recipient, MaxRecipientLength) {
			return nil, ErrBadSnapshot
		}
		if item.Attachments < 0 || item.Attachments > MaxAttachments || item.Attempts < 0 || item.Sequence == 0 {
			return nil, ErrBadSnapshot
		}
		if _, exists := q.records[item.MailID]; exists {
			return nil, ErrBadSnapshot
		}
		if item.State < MailQueued || item.State > MailDelivered {
			return nil, ErrBadSnapshot
		}
		rec := &mailRecord{
			mailID:      item.MailID,
			recipient:   item.Recipient,
			attachments: item.Attachments,
			sequence:    item.Sequence,
			state:       item.State,
			attempts:    item.Attempts,
			dueAt:       item.DueAt,
			deliveredAt: item.DeliveredAt,
			retired:     item.Retired,
			retrySlot:   -1,
			mailboxSlot: -1,
		}
		q.records[item.MailID] = rec
	}

	retiredSeen := make(map[string]struct{}, len(state.Retired))
	for _, mailID := range state.Retired {
		rec := q.records[mailID]
		if rec == nil || !rec.retired {
			return nil, ErrBadSnapshot
		}
		if _, exists := retiredSeen[mailID]; exists {
			return nil, ErrBadSnapshot
		}
		retiredSeen[mailID] = struct{}{}
		q.retired = append(q.retired, rec)
	}
	for _, rec := range q.records {
		if rec.retired {
			if _, ok := retiredSeen[rec.mailID]; !ok {
				return nil, ErrBadSnapshot
			}
		}
	}

	for _, mailbox := range state.Mailboxes {
		if !validIdent(mailbox.Recipient, MaxRecipientLength) {
			return nil, ErrBadSnapshot
		}
		if _, exists := q.mailboxes[mailbox.Recipient]; exists {
			return nil, ErrBadSnapshot
		}
		box := &mailboxState{}
		for _, mailID := range mailbox.MailIDs {
			rec := q.records[mailID]
			if rec == nil || rec.retired || rec.state != MailDelivered || rec.recipient != mailbox.Recipient {
				return nil, ErrBadSnapshot
			}
			if rec.mailboxSlot >= 0 {
				return nil, ErrBadSnapshot
			}
			rec.mailboxSlot = len(box.entries)
			box.entries = append(box.entries, rec)
			box.delivered++
			box.attachments += rec.attachments
		}
		q.mailboxes[mailbox.Recipient] = box
	}

	for _, bucket := range state.RetryBuckets {
		if len(bucket.MailIDs) == 0 {
			return nil, ErrBadSnapshot
		}
		if _, exists := q.retryBuckets[bucket.Key]; exists {
			return nil, ErrBadSnapshot
		}
		members := make([]*mailRecord, 0, len(bucket.MailIDs))
		for _, mailID := range bucket.MailIDs {
			rec := q.records[mailID]
			if rec == nil || rec.retired || rec.state != MailRetrying || rec.dueAt == 0 || rec.retrySlot >= 0 {
				return nil, ErrBadSnapshot
			}
			if bucket.Key > q.retryBucketKey(rec.dueAt) {
				return nil, ErrBadSnapshot
			}
			rec.retryKey = bucket.Key
			rec.retrySlot = len(members)
			members = append(members, rec)
		}
		q.retryBuckets[bucket.Key] = members
	}

	pendingByRecipient := make(map[string]int, len(q.mailboxes))
	for _, rec := range q.records {
		if rec.retired || rec.state == MailDelivered {
			continue
		}
		box := q.mailboxes[rec.recipient]
		if box == nil {
			box = &mailboxState{}
			q.mailboxes[rec.recipient] = box
		}
		box.pending++
		pendingByRecipient[rec.recipient]++
	}
	for recipient, box := range q.mailboxes {
		box.pending = pendingByRecipient[recipient]
	}

	if len(state.Deliveries) > state.Config.MaxTracked {
		return nil, ErrBadSnapshot
	}
	q.deliveries = make([]DeliveryRecord, len(state.Deliveries))
	copy(q.deliveries, state.Deliveries)
	q.deliveryHead = 0
	q.deliveryLen = len(state.Deliveries)
	q.stats.Restores++

	if err := q.verifyLocked(); err != nil {
		return nil, ErrBadSnapshot
	}
	return q, nil
}

// normalizeMailConfig clips a configuration into the documented bounds.
func normalizeMailConfig(cfg Config) Config {
	if cfg.RetryBackoffTicks <= 0 {
		cfg.RetryBackoffTicks = DefaultRetryBackoffTicks
	}
	if cfg.RetryBackoffTicks > MaxRetryBackoffTicks {
		cfg.RetryBackoffTicks = MaxRetryBackoffTicks
	}
	if cfg.MaxTracked <= 0 {
		cfg.MaxTracked = DefaultMaxTracked
	}
	if cfg.MaxTracked > MaxTrackedMails {
		cfg.MaxTracked = MaxTrackedMails
	}
	if cfg.MailboxCap <= 0 {
		cfg.MailboxCap = DefaultMailboxCap
	}
	if cfg.MailboxCap > MaxMailboxCap {
		cfg.MailboxCap = MaxMailboxCap
	}
	if cfg.BucketSpan <= 0 {
		cfg.BucketSpan = DefaultBucketSpan
	}
	if cfg.BucketSpan > MaxBucketSpan {
		cfg.BucketSpan = MaxBucketSpan
	}
	if cfg.MaxBuckets <= 0 {
		cfg.MaxBuckets = DefaultMaxBuckets
	}
	if cfg.MaxBuckets < 2 {
		cfg.MaxBuckets = 2
	}
	if cfg.MaxBuckets > MaxBuckets {
		cfg.MaxBuckets = MaxBuckets
	}
	if cfg.CompactBatch <= 0 {
		cfg.CompactBatch = DefaultCompactBatch
	}
	if cfg.CompactBatch > MaxCompactBatch {
		cfg.CompactBatch = MaxCompactBatch
	}
	return cfg
}

// validateMailConfig reports whether a configuration is inside the hard bounds.
func validateMailConfig(cfg Config) error {
	if cfg.RetryBackoffTicks < 1 || cfg.RetryBackoffTicks > MaxRetryBackoffTicks {
		return ErrBadConfig
	}
	if cfg.MaxTracked < 1 || cfg.MaxTracked > MaxTrackedMails {
		return ErrBadConfig
	}
	if cfg.MailboxCap < 1 || cfg.MailboxCap > MaxMailboxCap {
		return ErrBadConfig
	}
	if cfg.BucketSpan < 1 || cfg.BucketSpan > MaxBucketSpan {
		return ErrBadConfig
	}
	if cfg.MaxBuckets < 2 || cfg.MaxBuckets > MaxBuckets {
		return ErrBadConfig
	}
	if cfg.CompactBatch < 1 || cfg.CompactBatch > MaxCompactBatch {
		return ErrBadConfig
	}
	return nil
}
