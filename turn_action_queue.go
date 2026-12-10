package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the turn queue.
var (
	ErrConfig         = errors.New("invalid turn config")
	ErrArgument       = errors.New("invalid turn argument")
	ErrUnknownActor   = errors.New("unknown actor")
	ErrDuplicateActor = errors.New("actor already joined")
	ErrActorLimit     = errors.New("actor table full")
	ErrActionLimit    = errors.New("actor action quota reached")
	ErrActionExists   = errors.New("action already queued")
	ErrNoAction       = errors.New("actor holds no action")
	ErrDelayLimit     = errors.New("delay exceeds the allowed rounds")
	ErrTicket         = errors.New("unknown or closed insert ticket")
	ErrPending        = errors.New("an insert reservation is already open")
	ErrStaleTicket    = errors.New("insert ticket is stale")
	ErrSnapshot       = errors.New("malformed turn snapshot")
	ErrInvariant      = errors.New("turn queue invariant violated")
)

// Config bounds one turn queue.
type Config struct {
	MaxActors  int   // actors that may join at once
	MaxActions int32 // actions one actor may queue per round
	MaxSpeed   int32 // highest accepted speed
	MaxDelay   int32 // rounds one action may be delayed by
	MaxScan    int   // entries one operation may inspect
}

// ActorView reports one joined actor and its queue.
type ActorView struct {
	Actor        string
	Speed        int32
	Pending      int32
	DelayedUntil uint64
	Revision     uint64
}

// ActionView reports one queued action.
type ActionView struct {
	Action  string
	Actor   string
	Kind    string
	Round   uint64
	Settled bool
}

// InsertReceipt is the outcome of one accepted insertion.
type InsertReceipt struct {
	Action   string
	Actor    string
	Kind     string
	Round    uint64
	Pending  int32
	Scanned  int
	Revision uint64
}

// DelayReport is the outcome of one accepted delay.
type DelayReport struct {
	Actor    string
	Round    uint64
	Until    uint64
	Pending  int32
	Scanned  int
	Revision uint64
}

// SettleReport is the outcome of one accepted round settlement.
type SettleReport struct {
	Round     uint64
	Next      uint64
	Actions   int32
	Actors    int
	NextActor string
	Scanned   int
	Revision  uint64
}

// Ticket reserves one insertion and records the revision it was opened at.
type Ticket struct {
	Actor      string
	Kind       string
	Generation uint64
	Scanned    int
}

// Summary reports the shape of the queue.
type Summary struct {
	Actors   int
	Actions  int32
	Round    uint64
	Delayed  int
	Settled  int64
	Revision uint64
}

// Stats counts the activity of one queue.
type Stats struct {
	Joins          int64
	Inserts        int64
	Delays         int64
	Settles        int64
	Rejects        int64
	Restores       int64
	SettledActions int64
	Comparisons    int64
	Actors         int
	Actions        int32
	Round          uint64
	Revision       uint64
}

// actorRow is one joined actor and its queue state.
type actorRow struct {
	name     string
	speed    int32
	until    uint64
	pending  int32
	revision uint64
}

// actionRow is one queued action.
type actionRow struct {
	id      string
	actor   string
	kind    string
	round   uint64
	settled bool
}

// TurnActionQueue arbitrates the actor table of a turn-based fight together
// with the action queue of the current round. The actor table keeps each speed
// and the round the actor has been delayed to; the action queue keeps the
// per-round actions and the round watermark. Both sides share one actor cap,
// one per-round action quota, one round counter and one revision.
type TurnActionQueue struct {
	cfg Config

	mu       sync.Mutex
	revision uint64
	round    uint64
	actors   map[string]*actorRow
	actions  map[string]*actionRow
	pending  *Ticket

	lastInsert InsertReceipt
	lastDelay  DelayReport
	lastSettle SettleReport
	stats      Stats
}

// NewTurnActionQueue builds a usable, empty queue with the given bounds. The
// queue starts at round one.
func NewTurnActionQueue(cfg Config) *TurnActionQueue {
	return &TurnActionQueue{
		cfg:     cfg,
		round:   1,
		actors:  make(map[string]*actorRow),
		actions: make(map[string]*actionRow),
	}
}

// Config returns the bounds the queue was built with.
func (q *TurnActionQueue) Config() Config {
	return q.cfg
}

// Generation reports the current revision.
func (q *TurnActionQueue) Generation() uint64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.revision
}

// CurrentRound reports the round the queue is currently settling.
func (q *TurnActionQueue) CurrentRound() uint64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.round
}

// Actor reports one joined actor.
func (q *TurnActionQueue) Actor(name string) (ActorView, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return ActorView{}, false
}

// Actors lists the joined actors in ascending name order.
func (q *TurnActionQueue) Actors() []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	return nil
}

// ActorCount reports how many actors have joined.
func (q *TurnActionQueue) ActorCount() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return 0
}

// Actions lists the queued action identifiers in ascending order.
func (q *TurnActionQueue) Actions() []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	return nil
}

// Action reports one queued action.
func (q *TurnActionQueue) Action(id string) (ActionView, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return ActionView{}, false
}

// Order lists the actors that act in the current round by descending speed and
// ascending identifier.
func (q *TurnActionQueue) Order() []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	return nil
}

// NextActor reports the actor that acts next and how many actors were
// compared.
func (q *TurnActionQueue) NextActor() (string, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return "", false
}

// Summary reports the shape of the queue.
func (q *TurnActionQueue) Summary() Summary {
	q.mu.Lock()
	defer q.mu.Unlock()
	return Summary{}
}

// Stats reports the counters of the queue.
func (q *TurnActionQueue) Stats() Stats {
	q.mu.Lock()
	defer q.mu.Unlock()
	return Stats{}
}

// LastInsert reports the most recent accepted insertion.
func (q *TurnActionQueue) LastInsert() InsertReceipt {
	q.mu.Lock()
	defer q.mu.Unlock()
	return InsertReceipt{}
}

// LastDelay reports the most recent accepted delay.
func (q *TurnActionQueue) LastDelay() DelayReport {
	q.mu.Lock()
	defer q.mu.Unlock()
	return DelayReport{}
}

// LastSettle reports the most recent accepted settlement.
func (q *TurnActionQueue) LastSettle() SettleReport {
	q.mu.Lock()
	defer q.mu.Unlock()
	return SettleReport{}
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive; joined actors and queued actions are left untouched.
func (q *TurnActionQueue) Configure(cfg Config) error {
	return errNotImplemented
}

// Join adds one actor with the given speed.
func (q *TurnActionQueue) Join(actor string, speed int32) (ActorView, error) {
	return ActorView{}, errNotImplemented
}

// Insert queues one action for the actor's current or delayed round.
func (q *TurnActionQueue) Insert(actor, kind string) (InsertReceipt, error) {
	return InsertReceipt{}, errNotImplemented
}

// BeginInsert reserves one insertion and reports the revision it was opened
// at.
func (q *TurnActionQueue) BeginInsert(actor, kind string) (Ticket, error) {
	return Ticket{}, errNotImplemented
}

// CommitInsert turns one open reservation into a queued action. The ticket
// must still match the revision it was opened at.
func (q *TurnActionQueue) CommitInsert(ticket Ticket) (InsertReceipt, error) {
	return InsertReceipt{}, errNotImplemented
}

// AbortInsert closes one open reservation without queueing an action.
func (q *TurnActionQueue) AbortInsert(ticket Ticket) error {
	return errNotImplemented
}

// Delay moves one actor's queued actions to a later round.
func (q *TurnActionQueue) Delay(actor string, rounds int32) (DelayReport, error) {
	return DelayReport{}, errNotImplemented
}

// SettleRound settles every action of the current round and advances the
// round.
func (q *TurnActionQueue) SettleRound() (SettleReport, error) {
	return SettleReport{}, errNotImplemented
}

// Snapshot exports the queue as opaque bytes.
func (q *TurnActionQueue) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole queue with one exported earlier. A malformed or
// no-longer-current payload is rejected atomically.
func (q *TurnActionQueue) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the queue.
func (q *TurnActionQueue) Validate() error {
	return errNotImplemented
}
