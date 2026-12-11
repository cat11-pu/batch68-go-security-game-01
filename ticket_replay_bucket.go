package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

// Errors reported by the ticket replay bucket.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrSubjectUnknown  = errors.New("subject not tracked")
	ErrSubjectExists   = errors.New("subject already tracked")
	ErrSubjectCap      = errors.New("subject capacity exhausted")
	ErrTicketUnknown   = errors.New("ticket not found")
	ErrTicketSubject   = errors.New("ticket belongs to another subject")
	ErrTicketReplay    = errors.New("ticket replayed inside the window")
	ErrTicketExpired   = errors.New("ticket expired")
	ErrTicketRetired   = errors.New("ticket retired")
	ErrBucketEmpty     = errors.New("token bucket empty")
	ErrBadPayload      = errors.New("malformed bucket payload")
)

// Ticket states kept by the gate.
const (
	TicketLive     = "live"
	TicketRedeemed = "redeemed"
	TicketExpired  = "expired"
	TicketRetired  = "retired"
)

// BucketLimits bounds one ticket replay bucket. Capacity is the token bucket
// size per subject, RefillTicks the number of logical ticks per refilled token,
// WindowTicks the replay window after a redemption, MaxTicketAge the lifetime of
// a live ticket, BaseDifficulty the starting ticket difficulty and ScanBudget
// the number of ticket records one draw may inspect.
type BucketLimits struct {
	MaxSubjects    int
	Capacity       int
	RefillTicks    int
	WindowTicks    int
	MaxTicketAge   int
	BaseDifficulty int
	ScanBudget     int
}

// SubjectView reports the observable state of one subject bucket.
type SubjectView struct {
	Subject    string
	Tokens     int
	Difficulty int
	Live       int
	Redeemed   int
}

// TicketView reports one one-time login ticket. Scanned is the number of ticket
// records inspected when the ticket was drawn and never exceeds ScanBudget.
type TicketView struct {
	ID         string
	Subject    string
	Generation uint64
	Difficulty int
	State      string
	IssuedTick int
	Scanned    int
}

// RedeemOutcome is the result of one successful redemption.
type RedeemOutcome struct {
	Ticket     string
	Subject    string
	Generation uint64
	Difficulty int
	TokensLeft int
}

// BucketStats counts the activity of one gate.
type BucketStats struct {
	Subjects int
	Issued   int64
	Redeemed int64
	Replays  int64
	Expired  int64
	Retired  int64
	Refilled int64
	Rejected int64
	Scans    int64
}

// subjectEntry is one subject bucket and its insertion-ordered ticket ledger.
type subjectEntry struct {
	tokens     int
	difficulty int
	live       int
	redeemed   int
	refillTick int
	records    []*ticketEntry
}

// ticketEntry is one issued ticket together with its absolute time bounds.
type ticketEntry struct {
	view         TicketView
	redeemedTick int
	windowEnd    int
	expiresTick  int
}

// TicketReplayBucket issues one-time login tickets from per-subject token
// buckets, expires tickets when the generation rolls, and keeps redeemed
// tickets recognisable for the replay window.
type TicketReplayBucket struct {
	limits   BucketLimits
	mu       sync.Mutex
	now      int
	seq      uint64
	gen      uint64
	subjects map[string]*subjectEntry
	tickets  map[string]*ticketEntry
	stats    BucketStats
}

// NewTicketReplayBucket builds an empty gate at generation one.
func NewTicketReplayBucket(limits BucketLimits) *TicketReplayBucket {
	return &TicketReplayBucket{
		limits:   limits,
		gen:      1,
		subjects: make(map[string]*subjectEntry),
		tickets:  make(map[string]*ticketEntry),
	}
}

// ApplyLimits replaces the bounds of the gate after validating them.
func (b *TicketReplayBucket) ApplyLimits(limits BucketLimits) error {
	if !validBucketLimits(limits) {
		return ErrInvalidArgument
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	b.limits = limits
	for _, subject := range b.subjects {
		if subject.tokens > limits.Capacity {
			subject.tokens = limits.Capacity
		}
		if subject.refillTick > b.now {
			subject.refillTick = b.now
		}
	}
	return nil
}

// Limits returns the bounds the gate was built with.
func (b *TicketReplayBucket) Limits() BucketLimits {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.limits
}

// TrackSubject starts tracking one subject with a full token bucket.
func (b *TicketReplayBucket) TrackSubject(subject string) (SubjectView, error) {
	if subject == "" {
		return SubjectView{}, ErrInvalidArgument
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if _, exists := b.subjects[subject]; exists {
		return SubjectView{}, ErrSubjectExists
	}
	if len(b.subjects) >= b.limits.MaxSubjects {
		b.stats.Rejected++
		return SubjectView{}, ErrSubjectCap
	}

	entry := &subjectEntry{
		tokens:     b.limits.Capacity,
		difficulty: b.limits.BaseDifficulty,
		refillTick: b.now,
	}
	b.subjects[subject] = entry
	b.stats.Subjects = len(b.subjects)
	return b.subjectViewLocked(subject, entry), nil
}

// Subject returns the public view of one subject bucket.
func (b *TicketReplayBucket) Subject(subject string) (SubjectView, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	entry, ok := b.subjects[subject]
	if !ok {
		return SubjectView{}, false
	}
	return b.subjectViewLocked(subject, entry), true
}

// SubjectCount reports how many subjects are tracked.
func (b *TicketReplayBucket) SubjectCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.subjects)
}

// DrawTicket spends one token and issues one live login ticket at the current
// generation.
func (b *TicketReplayBucket) DrawTicket(subject string) (TicketView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	entry, ok := b.subjects[subject]
	if !ok {
		return TicketView{}, ErrSubjectUnknown
	}

	b.refillSubjectLocked(entry, b.now)
	if entry.tokens <= 0 {
		b.stats.Rejected++
		return TicketView{}, ErrBucketEmpty
	}

	entry.tokens--
	b.seq++
	ticketID := fmt.Sprintf("ticket-%d", b.seq)
	scanned := 1
	ticket := &ticketEntry{
		view: TicketView{
			ID:         ticketID,
			Subject:    subject,
			Generation: b.gen,
			Difficulty: entry.difficulty,
			State:      TicketLive,
			IssuedTick: b.now,
			Scanned:    scanned,
		},
		expiresTick: b.now + b.limits.MaxTicketAge,
	}

	b.tickets[ticketID] = ticket
	entry.records = append(entry.records, ticket)
	entry.live++
	b.stats.Issued++
	b.stats.Scans += int64(scanned)
	return ticket.view, nil
}

// Redeem consumes one live ticket and issues the login admission exactly once.
func (b *TicketReplayBucket) Redeem(ticketID, subject string) (RedeemOutcome, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	ticket, ok := b.tickets[ticketID]
	if !ok {
		return RedeemOutcome{}, ErrTicketUnknown
	}
	if ticket.view.Subject != subject {
		b.stats.Rejected++
		return RedeemOutcome{}, ErrTicketSubject
	}

	entry := b.subjects[subject]
	if entry == nil {
		return RedeemOutcome{}, ErrSubjectUnknown
	}
	b.refillSubjectLocked(entry, b.now)

	switch ticket.view.State {
	case TicketRetired:
		return RedeemOutcome{}, ErrTicketRetired
	case TicketExpired:
		return RedeemOutcome{}, ErrTicketExpired
	case TicketRedeemed:
		windowEnd := ticket.windowEnd
		if windowEnd == 0 {
			windowEnd = ticket.redeemedTick + b.limits.WindowTicks
		}
		if b.now <= windowEnd {
			entry.difficulty++
			b.stats.Replays++
			return RedeemOutcome{}, ErrTicketReplay
		}
		ticket.view.State = TicketExpired
		b.stats.Expired++
		return RedeemOutcome{}, ErrTicketExpired
	case TicketLive:
		if ticket.view.Generation != b.gen {
			b.expireTicketLocked(ticket)
			return RedeemOutcome{}, ErrTicketExpired
		}
		expiresTick := ticket.expiresTick
		if expiresTick == 0 {
			expiresTick = ticket.view.IssuedTick + b.limits.MaxTicketAge
		}
		if b.now > expiresTick {
			b.expireTicketLocked(ticket)
			return RedeemOutcome{}, ErrTicketExpired
		}

		ticket.view.State = TicketRedeemed
		ticket.redeemedTick = b.now
		ticket.windowEnd = b.now + b.limits.WindowTicks
		entry.live--
		entry.redeemed++
		b.stats.Redeemed++

		return RedeemOutcome{
			Ticket:     ticket.view.ID,
			Subject:    subject,
			Generation: ticket.view.Generation,
			Difficulty: ticket.view.Difficulty,
			TokensLeft: entry.tokens,
		}, nil
	default:
		return RedeemOutcome{}, ErrBadPayload
	}
}

// Ticket returns the public view of one ticket.
func (b *TicketReplayBucket) Ticket(id string) (TicketView, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	ticket, ok := b.tickets[id]
	if !ok {
		return TicketView{}, false
	}
	return ticket.view, true
}

// Tickets lists every ticket one subject has drawn, oldest first.
func (b *TicketReplayBucket) Tickets(subject string) ([]TicketView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	entry, ok := b.subjects[subject]
	if !ok {
		return nil, ErrSubjectUnknown
	}

	views := make([]TicketView, 0, len(entry.records))
	for _, ticket := range entry.records {
		views = append(views, ticket.view)
	}
	return views, nil
}

// RetireTicket withdraws one live ticket.
func (b *TicketReplayBucket) RetireTicket(id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	ticket, ok := b.tickets[id]
	if !ok {
		return ErrTicketUnknown
	}

	switch ticket.view.State {
	case TicketRetired:
		return ErrTicketRetired
	case TicketLive:
		ticket.view.State = TicketRetired
		if entry := b.subjects[ticket.view.Subject]; entry != nil && entry.live > 0 {
			entry.live--
		}
		b.stats.Retired++
		return nil
	case TicketRedeemed:
		return ErrTicketReplay
	case TicketExpired:
		return ErrTicketExpired
	default:
		return ErrBadPayload
	}
}

// Difficulty reports the current ticket difficulty of one subject.
func (b *TicketReplayBucket) Difficulty(subject string) (int, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	entry, ok := b.subjects[subject]
	if !ok {
		return 0, false
	}
	return entry.difficulty, true
}

// RollGeneration advances the ticket generation and expires live tickets from
// older generations.
func (b *TicketReplayBucket) RollGeneration() (uint64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.gen++
	for _, ticket := range b.tickets {
		if ticket.view.State == TicketLive && ticket.view.Generation < b.gen {
			b.expireTicketLocked(ticket)
		}
	}
	return b.gen, nil
}

// Generation reports the current ticket generation.
func (b *TicketReplayBucket) Generation() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.gen
}

// AdvanceTick moves the logical clock forward, refilling buckets and expiring
// aged or window-closed tickets.
func (b *TicketReplayBucket) AdvanceTick(ticks int) error {
	if ticks < 0 {
		return ErrInvalidArgument
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	b.now += ticks
	for _, entry := range b.subjects {
		b.refillSubjectLocked(entry, b.now)
	}
	for _, ticket := range b.tickets {
		switch ticket.view.State {
		case TicketLive:
			if b.now > ticket.expiresTick {
				b.expireTicketLocked(ticket)
			}
		case TicketRedeemed:
			if b.now > ticket.windowEnd {
				ticket.view.State = TicketExpired
				b.stats.Expired++
			}
		}
	}
	return nil
}

// Now reports the current logical tick.
func (b *TicketReplayBucket) Now() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.now
}

// PendingCount reports how many live tickets one subject holds.
func (b *TicketReplayBucket) PendingCount(subject string) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	entry, ok := b.subjects[subject]
	if !ok {
		return 0, ErrSubjectUnknown
	}
	return entry.live, nil
}

// RedeemedCount reports how many tickets one subject has redeemed.
func (b *TicketReplayBucket) RedeemedCount(subject string) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	entry, ok := b.subjects[subject]
	if !ok {
		return 0, ErrSubjectUnknown
	}
	return entry.redeemed, nil
}

// Stats reports the counters of the gate.
func (b *TicketReplayBucket) Stats() BucketStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stats.Subjects = len(b.subjects)
	return b.stats
}

// Sequence reports the next logical sequence number.
func (b *TicketReplayBucket) Sequence() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.seq
}

// ExportTickets writes subjects, tickets, buckets and counters as one payload.
func (b *TicketReplayBucket) ExportTickets() ([]byte, error) {
	b.mu.Lock()
	payload := b.snapshotLocked()
	b.mu.Unlock()
	return marshalBucketPayload(payload)
}

// LoadTickets replaces the whole gate state with one payload after validating
// it. A rejected payload leaves the current gate untouched.
func (b *TicketReplayBucket) LoadTickets(data []byte) error {
	var payload bucketPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return fmt.Errorf("%w: %v", ErrBadPayload, err)
	}
	if err := validateBucketPayload(&payload); err != nil {
		return fmt.Errorf("%w: %v", ErrBadPayload, err)
	}

	subjects := make(map[string]*subjectEntry, len(payload.Subjects))
	for i, view := range payload.Subjects {
		state := payload.SubjectState[i]
		subjects[view.Subject] = &subjectEntry{
			tokens:     view.Tokens,
			difficulty: view.Difficulty,
			live:       view.Live,
			redeemed:   view.Redeemed,
			refillTick: state.RefillTick,
			records:    make([]*ticketEntry, 0),
		}
	}

	tickets := make(map[string]*ticketEntry, len(payload.Tickets))
	for i, view := range payload.Tickets {
		state := payload.TicketState[i]
		ticket := &ticketEntry{
			view:         view,
			redeemedTick: state.RedeemedTick,
			windowEnd:    state.WindowEnd,
			expiresTick:  state.ExpiresTick,
		}
		tickets[view.ID] = ticket
		subjects[view.Subject].records = append(subjects[view.Subject].records, ticket)
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.limits = payload.Limits
	b.now = payload.Now
	b.seq = payload.Seq
	b.gen = payload.Gen
	b.subjects = subjects
	b.tickets = tickets
	b.stats = payload.Stats
	b.stats.Subjects = len(subjects)
	return nil
}

// bucketPayload is the serialized form written by ExportTickets.
type bucketPayload struct {
	Limits       BucketLimits
	Now          int
	Seq          uint64
	Gen          uint64
	Subjects     []SubjectView
	Tickets      []TicketView
	Stats        BucketStats
	SubjectState []subjectState `json:"subject_state,omitempty"`
	TicketState  []ticketState  `json:"ticket_state,omitempty"`
}

type subjectState struct {
	RefillTick int `json:"refill_tick"`
}

type ticketState struct {
	RedeemedTick int `json:"redeemed_tick"`
	WindowEnd    int `json:"window_end"`
	ExpiresTick  int `json:"expires_tick"`
}

// marshalBucketPayload encodes one bucket payload.
func marshalBucketPayload(payload bucketPayload) ([]byte, error) {
	return json.Marshal(payload)
}

// validBucketLimits reports whether the bounds are usable.
func validBucketLimits(limits BucketLimits) bool {
	return limits.MaxSubjects > 0 &&
		limits.Capacity > 0 &&
		limits.RefillTicks > 0 &&
		limits.WindowTicks > 0 &&
		limits.MaxTicketAge > 0 &&
		limits.BaseDifficulty > 0 &&
		limits.ScanBudget > 0
}

func (b *TicketReplayBucket) subjectViewLocked(subject string, entry *subjectEntry) SubjectView {
	return SubjectView{
		Subject:    subject,
		Tokens:     entry.tokens,
		Difficulty: entry.difficulty,
		Live:       entry.live,
		Redeemed:   entry.redeemed,
	}
}

func (b *TicketReplayBucket) refillSubjectLocked(entry *subjectEntry, now int) {
	if entry.refillTick > now {
		entry.refillTick = now
	}
	if entry.tokens > b.limits.Capacity {
		entry.tokens = b.limits.Capacity
	}

	elapsed := now - entry.refillTick
	if elapsed <= 0 || b.limits.RefillTicks <= 0 {
		return
	}

	intervals := elapsed / b.limits.RefillTicks
	if intervals <= 0 {
		return
	}

	added := intervals
	if remaining := b.limits.Capacity - entry.tokens; added > remaining {
		added = remaining
	}
	if added < 0 {
		added = 0
	}

	entry.tokens += added
	b.stats.Refilled += int64(added)
	entry.refillTick += intervals * b.limits.RefillTicks
	if entry.refillTick > now {
		entry.refillTick = now
	}
}

func (b *TicketReplayBucket) expireTicketLocked(ticket *ticketEntry) {
	ticket.view.State = TicketExpired
	if entry := b.subjects[ticket.view.Subject]; entry != nil && entry.live > 0 {
		entry.live--
	}
	b.stats.Expired++
}

func (b *TicketReplayBucket) snapshotLocked() bucketPayload {
	subjectNames := make([]string, 0, len(b.subjects))
	for subject := range b.subjects {
		subjectNames = append(subjectNames, subject)
	}
	sort.Strings(subjectNames)

	payload := bucketPayload{
		Limits: b.limits,
		Now:    b.now,
		Seq:    b.seq,
		Gen:    b.gen,
		Stats:  b.stats,
	}
	payload.Stats.Subjects = len(subjectNames)

	for _, subject := range subjectNames {
		entry := b.subjects[subject]
		payload.Subjects = append(payload.Subjects, b.subjectViewLocked(subject, entry))
		payload.SubjectState = append(payload.SubjectState, subjectState{
			RefillTick: entry.refillTick,
		})
		for _, ticket := range entry.records {
			payload.Tickets = append(payload.Tickets, ticket.view)
			payload.TicketState = append(payload.TicketState, ticketState{
				RedeemedTick: ticket.redeemedTick,
				WindowEnd:    ticket.windowEnd,
				ExpiresTick:  ticket.expiresTick,
			})
		}
	}
	return payload
}

func validateBucketPayload(payload *bucketPayload) error {
	if !validBucketLimits(payload.Limits) {
		return errors.New("invalid limits")
	}
	if payload.Now < 0 || payload.Gen < 1 || payload.Seq != uint64(len(payload.Tickets)) {
		return errors.New("invalid clock or sequence")
	}
	if payload.Stats.Subjects < 0 || payload.Stats.Issued < 0 || payload.Stats.Redeemed < 0 ||
		payload.Stats.Replays < 0 || payload.Stats.Expired < 0 || payload.Stats.Retired < 0 ||
		payload.Stats.Refilled < 0 || payload.Stats.Rejected < 0 || payload.Stats.Scans < 0 {
		return errors.New("negative statistics")
	}
	if len(payload.Subjects) != len(payload.SubjectState) || len(payload.Tickets) != len(payload.TicketState) {
		return errors.New("missing internal ledger state")
	}
	if len(payload.Subjects) > payload.Limits.MaxSubjects || payload.Stats.Subjects != len(payload.Subjects) {
		return errors.New("subject count mismatch")
	}

	knownSubjects := make(map[string]struct{}, len(payload.Subjects))
	for i, view := range payload.Subjects {
		if view.Subject == "" {
			return errors.New("empty subject")
		}
		if _, exists := knownSubjects[view.Subject]; exists {
			return errors.New("duplicate subject")
		}
		knownSubjects[view.Subject] = struct{}{}

		if view.Tokens < 0 || view.Tokens > payload.Limits.Capacity {
			return errors.New("invalid token balance")
		}
		if view.Difficulty < payload.Limits.BaseDifficulty || view.Live < 0 || view.Redeemed < 0 {
			return errors.New("invalid subject counters")
		}
		if state := payload.SubjectState[i]; state.RefillTick < 0 || state.RefillTick > payload.Now {
			return errors.New("invalid refill phase")
		}
	}

	knownTickets := make(map[string]struct{}, len(payload.Tickets))
	liveBySubject := make(map[string]int, len(payload.Subjects))
	for i, view := range payload.Tickets {
		if view.ID == "" {
			return errors.New("empty ticket id")
		}
		if _, exists := knownTickets[view.ID]; exists {
			return errors.New("duplicate ticket")
		}
		knownTickets[view.ID] = struct{}{}
		if _, exists := knownSubjects[view.Subject]; !exists {
			return errors.New("ticket subject missing")
		}
		if view.Generation < 1 || view.Generation > payload.Gen {
			return errors.New("invalid ticket generation")
		}
		if view.Difficulty < payload.Limits.BaseDifficulty {
			return errors.New("invalid ticket difficulty")
		}
		if view.IssuedTick < 0 || view.IssuedTick > payload.Now {
			return errors.New("invalid issued tick")
		}
		if view.Scanned < 1 || view.Scanned > payload.Limits.ScanBudget {
			return errors.New("invalid scan count")
		}

		switch view.State {
		case TicketLive, TicketRedeemed, TicketExpired, TicketRetired:
		default:
			return errors.New("invalid ticket state")
		}

		state := payload.TicketState[i]
		if state.ExpiresTick < view.IssuedTick {
			return errors.New("invalid expiry tick")
		}
		switch view.State {
		case TicketRedeemed:
			if state.RedeemedTick < view.IssuedTick || state.RedeemedTick > payload.Now ||
				state.WindowEnd < state.RedeemedTick {
				return errors.New("invalid replay window")
			}
		case TicketLive:
			if state.RedeemedTick != 0 || state.WindowEnd != 0 {
				return errors.New("live ticket has redemption window")
			}
		}

		if view.State == TicketLive {
			liveBySubject[view.Subject]++
		}
	}

	for _, view := range payload.Subjects {
		if liveBySubject[view.Subject] != view.Live {
			return errors.New("live ticket count mismatch")
		}
	}
	return nil
}
