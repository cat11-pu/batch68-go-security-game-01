package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while crediting experience, unlocking ranks, claiming
// rewards and settling one season pass.
var (
	ErrInvalidConfig = errors.New("invalid pass config")
	ErrInvalidEvent  = errors.New("invalid experience event")
	ErrRankLocked    = errors.New("rank is not reached")
	ErrTrackLocked   = errors.New("track is not unlocked")
	ErrSeasonFrozen  = errors.New("season is frozen")
	ErrBadSnapshot   = errors.New("bad pass snapshot")
)

// XPSource is the bucket an experience grant belongs to.
type XPSource int

const (
	SourceMatch XPSource = iota
	SourceQuest
	SourceEvent
)

// String renders the experience source for diagnostics.
func (s XPSource) String() string {
	switch s {
	case SourceMatch:
		return "match"
	case SourceQuest:
		return "quest"
	case SourceEvent:
		return "event"
	default:
		return "unknown"
	}
}

// Track is the free or paid reward track of the season pass.
type Track int

const (
	TrackFree Track = iota
	TrackPaid
)

// String renders the reward track for diagnostics.
func (t Track) String() string {
	switch t {
	case TrackFree:
		return "free"
	case TrackPaid:
		return "paid"
	default:
		return "unknown"
	}
}

// PassConfig carries the weekly cap, reserve behaviour, rank table and
// settlement rate of one season pass.
type PassConfig struct {
	WeeklyCapPerSource    int
	ReserveCap            int
	ReservePercent        int
	MaxRank               int
	RankStep              int
	RankRewardValue       int
	SettlementRatePercent int
}

// XPEvent is one experience grant reported by a game source.
type XPEvent struct {
	EventID string
	Source  XPSource
	Amount  int
	Week    int
}

// XPResult reports how one grant was booked.
type XPResult struct {
	EventID   string
	Applied   int
	Reserved  int
	Discarded int
	Rank      int
	RankUp    bool
	Duplicate bool
}

// ClaimResult reports one reward claim.
type ClaimResult struct {
	Rank      int
	Track     Track
	Granted   bool
	Currency  int
	Duplicate bool
}

// PurchaseResult reports the paid track purchase.
type PurchaseResult struct {
	Unlocked bool
	FromRank int
	Rank     int
}

// WeekResult reports one weekly rollover.
type WeekResult struct {
	Week           int
	CapReset       bool
	ReserveApplied int
	Rank           int
}

// Settlement is the read only season settlement sheet.
type Settlement struct {
	Season     int
	Frozen     bool
	Converted  int
	Currency   int
	FreeClaims int
	PaidClaims int
}

// PassState is the observable ledger state.
type PassState struct {
	Season       int
	Week         int
	Rank         int
	XP           int
	Reserve      int
	PaidUnlocked bool
	Frozen       bool
	Claimable    []int
	ClaimedFree  []int
	ClaimedPaid  []int
}

// PassStats reports cumulative counters.
type PassStats struct {
	EventsGranted    int
	EventsDuplicate  int
	ReserveDiscarded int
	RanksUnlocked    int
	FreeClaims       int
	PaidClaims       int
	Settlements      int
}

// SeasonPassLedger owns the experience ledger, the weekly caps, the reserve,
// the rank table and the claim bookkeeping of one season.
type SeasonPassLedger struct {
	cfg          PassConfig
	season       int
	week         int
	xp           int
	rank         int
	used         map[XPSource]int
	reserve      int
	paidFrom     int
	paidUnlocked bool
	frozen       bool
	events       map[string]XPResult
	claimable    []int
	claimedFree  map[int]bool
	claimedPaid  map[int]bool
	claimFirst   map[string]ClaimResult
	settlement   *Settlement
	stats        PassStats
}

// NewSeasonPassLedger builds a ledger at season one, week one, rank zero.
func NewSeasonPassLedger(cfg PassConfig) (*SeasonPassLedger, error) {
	return &SeasonPassLedger{cfg: cfg, season: 1, week: 1}, errNotImplemented
}

// Config returns the bounds the ledger was built with.
func (l *SeasonPassLedger) Config() PassConfig {
	return l.cfg
}

// GrantXP books one experience event.
func (l *SeasonPassLedger) GrantXP(ev XPEvent) (XPResult, error) {
	return XPResult{}, errNotImplemented
}

// Claim grants the reward of one rank on one track.
func (l *SeasonPassLedger) Claim(rank int, track Track) (ClaimResult, error) {
	return ClaimResult{}, errNotImplemented
}

// PurchasePaidTrack unlocks the paid track from the next rank onward.
func (l *SeasonPassLedger) PurchasePaidTrack() (PurchaseResult, error) {
	return PurchaseResult{}, errNotImplemented
}

// Rank returns the current rank.
func (l *SeasonPassLedger) Rank() int {
	return 0
}

// Week returns the current week number.
func (l *SeasonPassLedger) Week() int {
	return 0
}

// Claimable returns the ranks still waiting for a claim.
func (l *SeasonPassLedger) Claimable() []int {
	return nil
}

// AdvanceWeek rolls the ledger into the next week.
func (l *SeasonPassLedger) AdvanceWeek() (WeekResult, error) {
	return WeekResult{}, errNotImplemented
}

// EndSeason freezes the ledger and writes the settlement sheet.
func (l *SeasonPassLedger) EndSeason() (Settlement, error) {
	return Settlement{}, errNotImplemented
}

// SettlementSheet returns the frozen settlement sheet when it exists.
func (l *SeasonPassLedger) SettlementSheet() (Settlement, bool) {
	return Settlement{}, false
}

// State reports the observable ledger state.
func (l *SeasonPassLedger) State() PassState {
	return PassState{}
}

// Snapshot exports the full ledger state.
func (l *SeasonPassLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the full ledger state from a snapshot.
func (l *SeasonPassLedger) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports cumulative counters.
func (l *SeasonPassLedger) Stats() PassStats {
	return PassStats{}
}
