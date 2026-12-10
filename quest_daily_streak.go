package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the daily quest streak ledger.
var (
	ErrConfig              = errors.New("invalid streak config")
	ErrArgument            = errors.New("invalid streak argument")
	ErrUnknownPlayer       = errors.New("unknown player")
	ErrDuplicatePlayer     = errors.New("player already enrolled")
	ErrPlayerLimit         = errors.New("player table full")
	ErrUnknownMilestone    = errors.New("unknown milestone tier")
	ErrDuplicateMilestone  = errors.New("milestone tier already declared")
	ErrMilestoneLimit      = errors.New("milestone table full")
	ErrMilestoneOrder      = errors.New("milestone tiers must be declared in ascending day order")
	ErrDuplicateCompletion = errors.New("day already completed")
	ErrNoCompletion        = errors.New("day has no completion record")
	ErrDayMismatch         = errors.New("day is not the current day")
	ErrDayOrder            = errors.New("day must move forward")
	ErrDayArchived         = errors.New("day is already archived")
	ErrBackfillWindow      = errors.New("day is outside the backfill window")
	ErrNoBackfillCards     = errors.New("no backfill cards left")
	ErrStreakTooShort      = errors.New("streak is shorter than the milestone")
	ErrMilestoneClaimed    = errors.New("milestone already claimed")
	ErrArchiveOrder        = errors.New("archive day is out of range")
	ErrSnapshot            = errors.New("malformed streak snapshot")
	ErrInvariant           = errors.New("streak ledger invariant violated")
)

// Config bounds one daily quest streak ledger.
type Config struct {
	MaxPlayers       int // players that may be enrolled at once
	MaxBackfillCards int // cards granted to each newly enrolled player
	MaxHistoryDays   int // past days that may still be backfilled
	MaxMilestones    int // milestone tiers the ledger may hold
	MaxScan          int // entries one operation may inspect
}

// MilestoneSpec declares one consecutive-day milestone tier.
type MilestoneSpec struct {
	Days   int32
	Reward int64
}

// MilestoneView reports one registered milestone tier and its cumulative
// claims.
type MilestoneView struct {
	Days   int32
	Reward int64
	Claims int
	Paid   int64
}

// PlayerView reports one enrolled player.
type PlayerView struct {
	Player      string
	Cards       int
	EnrolledDay uint64
	Revision    uint64
}

// StreakView reports one player's consecutive-day ledger.
type StreakView struct {
	Player    string
	Streak    int
	Best      int
	LastDay   uint64
	Retained  int
	Completed int64
	Cards     int
	Claims    int
	Revision  uint64
}

// DayView reports one player's retained completion on one day.
type DayView struct {
	Player string
	Day    uint64
	Done   bool
}

// CompletionReceipt is the outcome of one accepted daily completion.
type CompletionReceipt struct {
	Player    string
	Day       uint64
	Streak    int
	Best      int
	Cards     int
	Completed int64
	Scanned   int
	Revision  uint64
}

// BackfillReceipt is the outcome of one accepted backfill.
type BackfillReceipt struct {
	Player    string
	Day       uint64
	Streak    int
	Best      int
	Cards     int
	Completed int64
	Scanned   int
	Revision  uint64
}

// ClaimReceipt is the outcome of one accepted milestone claim.
type ClaimReceipt struct {
	Player   string
	Days     int32
	Reward   int64
	Streak   int
	Claims   int
	Revision uint64
}

// UndoReport is the outcome of one accepted undo of the current day.
type UndoReport struct {
	Player    string
	Day       uint64
	Streak    int
	Best      int
	Cards     int
	Completed int64
	Revision  uint64
}

// DayReport describes one accepted day advance.
type DayReport struct {
	Day      uint64
	Previous uint64
	Active   int
	Pending  int
	Scanned  int
	Revision uint64
}

// ArchiveReport describes one archive pass over old day records.
type ArchiveReport struct {
	Day      uint64
	Revision uint64
	Before   int
	After    int
	Dropped  int
	Scanned  int
}

// Summary reports the shape of the ledger.
type Summary struct {
	Players    int
	Active     int
	Pending    int
	Milestones int
	Records    int
	Revision   uint64
}

// Stats counts the activity of one ledger.
type Stats struct {
	Enrolled    int64
	Completions int64
	Backfills   int64
	Advances    int64
	Claims      int64
	Undos       int64
	Archives    int64
	Rejected    int64
	Restores    int64
	CardsUsed   int64
	Rewards     int64
	Players     int
	Active      int
	Pending     int
	Days        int
	Scanned     int
	Revision    uint64
}

// streakRow is one player's consecutive-day ledger.
type streakRow struct {
	player      string
	days        map[uint64]struct{}
	streak      int
	best        int
	lastDay     uint64
	retained    int
	completed   int64
	cards       int
	claimed     map[int32]struct{}
	enrolledDay uint64
	revision    uint64
}

// milestoneRow is one indexed milestone tier.
type milestoneRow struct {
	days   int32
	reward int64
	claims int
	paid   int64
}

// DailyQuestStreak arbitrates the consecutive-day ledger and the day index.
// The ledger keeps per-player completion records, current and best streaks and
// milestone claims; the day index keeps the completion list of every day, the
// last-seen buckets, the pending backfill queue and the milestone totals. Both
// subsystems share one player cap, one backfill-card budget, one generation and
// one set of counters.
type DailyQuestStreak struct {
	cfg Config

	mu             sync.Mutex
	day            uint64
	generation     uint64
	archivedBefore uint64
	players        map[string]*streakRow
	days           map[uint64]map[string]struct{}
	lastSeen       map[uint64]map[string]struct{}
	pending        map[string]struct{}
	milestones     []milestoneRow
	lastCompletion CompletionReceipt
	lastBackfill   BackfillReceipt
	lastArchive    ArchiveReport
	stats          Stats
}

// NewDailyQuestStreak builds a usable, empty ledger with the given bounds. The
// ledger starts at day 1 with generation 0.
func NewDailyQuestStreak(cfg Config) *DailyQuestStreak {
	return &DailyQuestStreak{
		cfg:      cfg,
		day:      1,
		players:  make(map[string]*streakRow),
		days:     make(map[uint64]map[string]struct{}),
		lastSeen: make(map[uint64]map[string]struct{}),
		pending:  make(map[string]struct{}),
	}
}

// Config returns the bounds the ledger was built with.
func (s *DailyQuestStreak) Config() Config {
	return s.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and must not fall below the players or milestones already held.
// Existing players keep the cards they were granted.
func (s *DailyQuestStreak) Configure(cfg Config) error {
	return errNotImplemented
}

// CurrentDay reports the day the ledger currently accepts completions for.
func (s *DailyQuestStreak) CurrentDay() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.day
}

// Generation reports the current revision.
func (s *DailyQuestStreak) Generation() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.generation
}

// RegisterMilestone declares one milestone tier. Tiers must be declared in
// strictly ascending day order and must not repeat; declaring a tier does not
// advance the generation.
func (s *DailyQuestStreak) RegisterMilestone(spec MilestoneSpec) error {
	return errNotImplemented
}

// Milestones lists the declared milestone tiers in ascending day order.
func (s *DailyQuestStreak) Milestones() []MilestoneView {
	s.mu.Lock()
	defer s.mu.Unlock()
	return nil
}

// MilestoneAt reports one declared milestone tier.
func (s *DailyQuestStreak) MilestoneAt(days int32) (MilestoneView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return MilestoneView{}, false
}

// MilestoneCount reports how many milestone tiers are registered.
func (s *DailyQuestStreak) MilestoneCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return 0
}

// EnrollPlayer registers one player and grants the configured backfill cards.
func (s *DailyQuestStreak) EnrollPlayer(player string) (PlayerView, error) {
	return PlayerView{}, errNotImplemented
}

// Player reports one enrolled player.
func (s *DailyQuestStreak) Player(player string) (PlayerView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return PlayerView{}, false
}

// Players lists the enrolled players in ascending identifier order.
func (s *DailyQuestStreak) Players() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return nil
}

// RecordCompletion records one player's completion for the current day. The
// day must equal the current day, the player must already hold a completion on
// the previous day to extend the streak and must not already hold a completion
// on the given day.
func (s *DailyQuestStreak) RecordCompletion(player string, day uint64) (CompletionReceipt, error) {
	return CompletionReceipt{}, errNotImplemented
}

// Streak reports one player's consecutive-day ledger.
func (s *DailyQuestStreak) Streak(player string) (StreakView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return StreakView{}, false
}

// Completion reports one player's retained completion on one day.
func (s *DailyQuestStreak) Completion(player string, day uint64) (DayView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return DayView{}, false
}

// DayPlayers lists the players with a completion record on one day in
// ascending identifier order.
func (s *DailyQuestStreak) DayPlayers(day uint64) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return nil
}

// ActivePlayers lists, in ascending identifier order, the players whose streak
// is still alive on the current day.
func (s *DailyQuestStreak) ActivePlayers() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return nil
}

// PendingBackfills lists, in ascending identifier order, the players whose last
// completion is older than yesterday but still inside the backfill window.
func (s *DailyQuestStreak) PendingBackfills() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return nil
}

// UseBackfillCard fills one missed past day for one player. The day must be
// strictly before the current day, inside the backfill window, not archived and
// not already completed; the player must still hold a card. An accepted
// backfill consumes exactly one card and reconnects the consecutive run.
func (s *DailyQuestStreak) UseBackfillCard(player string, day uint64) (BackfillReceipt, error) {
	return BackfillReceipt{}, errNotImplemented
}

// AdvanceDay moves the ledger to a later day. The new day must be strictly
// greater than the current day. Active and pending players are migrated by the
// last-seen day index.
func (s *DailyQuestStreak) AdvanceDay(day uint64) (DayReport, error) {
	return DayReport{}, errNotImplemented
}

// ClaimMilestone pays the reward of one milestone tier once per player. The
// player's current streak must reach the tier and the tier must not already
// have been claimed by that player.
func (s *DailyQuestStreak) ClaimMilestone(player string, days int32) (ClaimReceipt, error) {
	return ClaimReceipt{}, errNotImplemented
}

// UndoCompletion removes one player's completion on the current day. Only the
// current day may be undone; the streak falls back to the remaining run while
// the best streak is kept as a high-water mark.
func (s *DailyQuestStreak) UndoCompletion(player string, day uint64) (UndoReport, error) {
	return UndoReport{}, errNotImplemented
}

// ArchiveBefore drops the retained completion records of days older than the
// given day and moves the archive watermark forward. Streak, best streak, card
// count and lifetime completions are preserved.
func (s *DailyQuestStreak) ArchiveBefore(day uint64) (ArchiveReport, error) {
	return ArchiveReport{}, errNotImplemented
}

// Snapshot exports the ledger as opaque bytes.
func (s *DailyQuestStreak) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger with one exported earlier. The bounds,
// card budget, day index and streak ledger of the snapshot are restored
// together; a malformed payload is rejected atomically.
func (s *DailyQuestStreak) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the ledger.
func (s *DailyQuestStreak) Validate() error {
	return errNotImplemented
}

// Summary reports the shape of the ledger.
func (s *DailyQuestStreak) Summary() Summary {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Summary{}
}

// Stats reports the counters of the ledger.
func (s *DailyQuestStreak) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Stats{}
}

// LastCompletion reports the most recent accepted completion.
func (s *DailyQuestStreak) LastCompletion() CompletionReceipt {
	s.mu.Lock()
	defer s.mu.Unlock()
	return CompletionReceipt{}
}

// LastBackfill reports the most recent accepted backfill.
func (s *DailyQuestStreak) LastBackfill() BackfillReceipt {
	s.mu.Lock()
	defer s.mu.Unlock()
	return BackfillReceipt{}
}

// LastArchive reports the most recent archive pass.
func (s *DailyQuestStreak) LastArchive() ArchiveReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	return ArchiveReport{}
}
