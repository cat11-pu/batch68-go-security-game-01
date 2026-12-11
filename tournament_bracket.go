package task

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"math/bits"
	"sync"
	"sync/atomic"
)

// ErrNotImplemented marks every operation whose behaviour still has to be
// supplied.
var ErrNotImplemented = errors.New("not implemented")

// Errors reported by the tournament bracket.
var (
	ErrConfig            = errors.New("invalid bracket config")
	ErrArgument          = errors.New("invalid bracket argument")
	ErrNotSeeded         = errors.New("bracket is not seeded")
	ErrAlreadySeeded     = errors.New("bracket is already seeded")
	ErrPlayerLimit       = errors.New("player table full")
	ErrUnknownPlayer     = errors.New("unknown player")
	ErrDuplicatePlayer   = errors.New("player already seeded")
	ErrDuplicateWithdraw = errors.New("player already withdrew")
	ErrAlreadyEliminated = errors.New("player is already eliminated")
	ErrAlreadyAdvanced   = errors.New("player already advanced")
	ErrRoundMismatch     = errors.New("round is not the current round")
	ErrRoundClosed       = errors.New("round is already closed")
	ErrRoundShape        = errors.New("reorder does not match the current round")
	ErrRoundBusy         = errors.New("another round is still open")
	ErrNoRound           = errors.New("no round is open")
	ErrRoundStale        = errors.New("bracket changed while the round was open")
	ErrTournamentOver    = errors.New("tournament already has a champion")
	ErrStaleSnapshot     = errors.New("snapshot predates a committed bracket change")
	ErrSnapshot          = errors.New("malformed bracket snapshot")
	ErrInvariant         = errors.New("bracket invariant violated")
)

// Config bounds one tournament bracket. MaxPlayers is the ceiling on the seeded
// players; the bracket size is the smallest power of two that fits them.
type Config struct {
	MaxPlayers int // players one bracket may hold
	MaxRounds  int // rounds one bracket may build
	MaxScan    int // matches one operation may inspect
}

// PlayerView reports one seeded player.
type PlayerView struct {
	Player     string
	Seed       int
	Withdrawn  bool
	Eliminated bool
	Revision   uint64
}

// SlotView reports one match slot of one round.
type SlotView struct {
	Round    string
	Slot     int
	Player   string
	Opponent string
	Winner   string
	Bye      bool
	Walkover bool
	Played   bool
}

// SeedReport is the outcome of one accepted seeding.
type SeedReport struct {
	Players  int
	Rounds   int
	Byes     int
	Scanned  int
	Revision uint64
}

// RoundView describes one open two-phase round.
type RoundView struct {
	Round    string
	Index    int
	Matches  int
	Pending  int
	Epoch    uint64
	Scanned  int
	Revision uint64
}

// RoundReport is the outcome of one accepted round advance.
type RoundReport struct {
	Round     string
	Next      string
	Advanced  int
	Byes      int
	Champion  string
	Committed bool
	Voided    bool
	Aborted   bool
	Scanned   int
	Revision  uint64
}

// WithdrawReport is the outcome of one accepted withdrawal.
type WithdrawReport struct {
	Player   string
	Round    string
	Walkover int
	Champion string
	Scanned  int
	Revision uint64
}

// ReorderReport is the outcome of one accepted slot reorder.
type ReorderReport struct {
	Round    string
	Matches  int
	Scanned  int
	Revision uint64
}

// CompactReport is the outcome of one accepted slot compaction.
type CompactReport struct {
	Round    string
	Before   int
	After    int
	Dropped  int
	Scanned  int
	Revision uint64
}

// Summary reports the shape of the bracket.
type Summary struct {
	Players  int
	Rounds   int
	Round    string
	Matches  int
	Byes     int
	Champion string
	Revision uint64
}

// Stats counts the activity of one bracket.
type Stats struct {
	Seeded    int64
	Advances  int64
	Withdraws int64
	Reorders  int64
	Compacts  int64
	Begins    int64
	Commits   int64
	Voids     int64
	Aborts    int64
	Rejected  int64
	Restores  int64
	Players   int
	Rounds    int
	Matches   int
	Scanned   int
	Revision  uint64
}

// playerRow is one seeded player.
type playerRow struct {
	player     string
	seed       int
	withdrawn  bool
	eliminated bool
	revision   uint64
}

// matchRow is one match slot of one round.
type matchRow struct {
	slot        int
	player      string
	opponent    string
	winner      string
	playerRef   int32
	opponentRef int32
	winnerRef   int32
	bye         bool
	walkover    bool
	played      bool
}

// roundRow is one round of the bracket.
type roundRow struct {
	id      string
	index   int
	matches []matchRow
}

// pendingRound is one open two-phase round.
type pendingRound struct {
	round string
	index int
	epoch uint64
}

type slotRef struct {
	round int
	slot  int
}

var bracketIDSequence uint64

func nextBracketID() uint64 {
	return atomic.AddUint64(&bracketIDSequence, 1)
}

// TournamentBracket arbitrates the seeded player table and the per-round slot
// table. All mutable operations hold the same mutex and advance one shared
// revision/epoch pair.
type TournamentBracket struct {
	cfg Config

	mu        sync.Mutex
	revision  uint64
	epoch     uint64
	bracketID uint64
	seeded    bool

	players          map[string]*playerRow
	order            []string
	rounds           []roundRow
	current          int
	champion         string
	tournamentClosed bool
	open             *pendingRound
	slotIndex        map[string]slotRef

	lastSeed     SeedReport
	lastAdvance  RoundReport
	lastWithdraw WithdrawReport
	lastCompact  CompactReport
	stats        Stats
}

// NewTournamentBracket builds a usable, empty bracket with the given bounds.
func NewTournamentBracket(cfg Config) *TournamentBracket {
	return &TournamentBracket{
		cfg:       cfg,
		players:   make(map[string]*playerRow),
		slotIndex: make(map[string]slotRef),
		bracketID: nextBracketID(),
	}
}

// Config returns the bounds the bracket was built with.
func (b *TournamentBracket) Config() Config {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and the player cap must not fall below the seeded players. The round
// cap is a forward limit and may shrink below the rounds already built.
func (b *TournamentBracket) Configure(cfg Config) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if cfg.MaxPlayers <= 0 || cfg.MaxRounds <= 0 || cfg.MaxScan <= 0 {
		b.stats.Rejected++
		return ErrConfig
	}
	if b.seeded && cfg.MaxPlayers < len(b.order) {
		b.stats.Rejected++
		return ErrConfig
	}
	b.cfg = cfg
	return nil
}

// Generation reports the current revision.
func (b *TournamentBracket) Generation() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.revision
}

// Epoch reports the current bracket epoch.
func (b *TournamentBracket) Epoch() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.epoch
}

// Seeded reports whether the bracket has been seeded.
func (b *TournamentBracket) Seeded() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.seeded
}

// Players lists the seeded players in seed order.
func (b *TournamentBracket) Players() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.order...)
}

// Player reports one seeded player.
func (b *TournamentBracket) Player(player string) (PlayerView, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	row, ok := b.players[player]
	if !ok {
		return PlayerView{}, false
	}
	return playerView(row), true
}

// PlayerCount reports how many players are seeded.
func (b *TournamentBracket) PlayerCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.order)
}

// CurrentRound reports the identifier of the round that is being played.
func (b *TournamentBracket) CurrentRound() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.seeded {
		return ""
	}
	return b.rounds[b.current].id
}

// Rounds lists the round identifiers in playing order.
func (b *TournamentBracket) Rounds() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.rounds) == 0 {
		return nil
	}
	rounds := make([]string, len(b.rounds))
	for i := range b.rounds {
		rounds[i] = b.rounds[i].id
	}
	return rounds
}

// RoundCount reports how many rounds the bracket holds.
func (b *TournamentBracket) RoundCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.rounds)
}

// Slots lists the match slots of one round in slot order.
func (b *TournamentBracket) Slots(round string) []SlotView {
	b.mu.Lock()
	defer b.mu.Unlock()

	r, _ := b.roundByIDLocked(round)
	if r == nil {
		return nil
	}
	slots := make([]SlotView, len(r.matches))
	for i := range r.matches {
		slots[i] = b.slotViewLocked(r, &r.matches[i])
	}
	return slots
}

// SlotOf reports the slot a player currently holds.
func (b *TournamentBracket) SlotOf(player string) (SlotView, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	ref, ok := b.slotIndex[player]
	if !ok || ref.round < 0 || ref.round >= len(b.rounds) {
		return SlotView{}, false
	}
	r := &b.rounds[ref.round]
	if ref.slot < 1 || ref.slot > len(r.matches) {
		return SlotView{}, false
	}
	m := &r.matches[ref.slot-1]
	if m.player != player && m.opponent != player {
		return SlotView{}, false
	}
	return b.slotViewLocked(r, m), true
}

// MatchAt reports one slot of one round.
func (b *TournamentBracket) MatchAt(round string, slot int) (SlotView, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	r, _ := b.roundByIDLocked(round)
	if r == nil || slot < 1 || slot > len(r.matches) {
		return SlotView{}, false
	}
	m := &r.matches[slot-1]
	return b.slotViewLocked(r, m), true
}

// Champion reports the player who won the final.
func (b *TournamentBracket) Champion() (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.champion, b.champion != ""
}

// OpenRound reports the two-phase round that is currently open.
func (b *TournamentBracket) OpenRound() (RoundView, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.open == nil {
		return RoundView{}, false
	}
	r, _ := b.roundByIDLocked(b.open.round)
	if r == nil {
		return RoundView{}, false
	}
	return RoundView{
		Round:    b.open.round,
		Index:    b.open.index,
		Matches:  len(r.matches),
		Pending:  b.pendingCountLocked(r),
		Epoch:    b.open.epoch,
		Scanned:  len(r.matches),
		Revision: b.revision,
	}, true
}

// Summary reports the shape of the bracket.
func (b *TournamentBracket) Summary() Summary {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !b.seeded {
		return Summary{}
	}
	return Summary{
		Players:  len(b.order),
		Rounds:   len(b.rounds),
		Round:    b.rounds[b.current].id,
		Matches:  b.matchCountLocked(),
		Byes:     b.byeCountLocked(),
		Champion: b.champion,
		Revision: b.revision,
	}
}

// Stats reports the counters of the bracket.
func (b *TournamentBracket) Stats() Stats {
	b.mu.Lock()
	defer b.mu.Unlock()

	stats := b.stats
	stats.Players = len(b.order)
	stats.Rounds = len(b.rounds)
	stats.Matches = b.matchCountLocked()
	stats.Revision = b.revision
	return stats
}

// LastSeed reports the most recent accepted seeding.
func (b *TournamentBracket) LastSeed() SeedReport {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lastSeed
}

// LastAdvance reports the most recent accepted round advance.
func (b *TournamentBracket) LastAdvance() RoundReport {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lastAdvance
}

// LastWithdraw reports the most recent accepted withdrawal.
func (b *TournamentBracket) LastWithdraw() WithdrawReport {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lastWithdraw
}

// LastCompact reports the most recent accepted slot compaction.
func (b *TournamentBracket) LastCompact() CompactReport {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lastCompact
}

func playerView(row *playerRow) PlayerView {
	return PlayerView{
		Player:     row.player,
		Seed:       row.seed,
		Withdrawn:  row.withdrawn,
		Eliminated: row.eliminated,
		Revision:   row.revision,
	}
}

func (b *TournamentBracket) slotViewLocked(r *roundRow, m *matchRow) SlotView {
	return SlotView{
		Round:    r.id,
		Slot:     m.slot,
		Player:   m.player,
		Opponent: m.opponent,
		Winner:   m.winner,
		Bye:      m.bye,
		Walkover: m.walkover,
		Played:   m.played,
	}
}

func (b *TournamentBracket) roundByIDLocked(id string) (*roundRow, int) {
	for i := range b.rounds {
		if b.rounds[i].id == id {
			return &b.rounds[i], i
		}
	}
	return nil, -1
}

func (b *TournamentBracket) matchCountLocked() int {
	total := 0
	for i := range b.rounds {
		total += len(b.rounds[i].matches)
	}
	return total
}

func (b *TournamentBracket) byeCountLocked() int {
	total := 0
	for i := range b.rounds {
		for j := range b.rounds[i].matches {
			if b.rounds[i].matches[j].bye {
				total++
			}
		}
	}
	return total
}

func (b *TournamentBracket) pendingCountLocked(r *roundRow) int {
	pending := 0
	for i := range r.matches {
		m := &r.matches[i]
		if m.player != "" && m.opponent != "" && !m.played {
			pending++
		}
	}
	return pending
}

func roundCountForPlayers(playerCount int) int {
	return bits.Len(uint(playerCount - 1))
}

func bracketSizeForRoundCount(roundCount int) int {
	return 1 << roundCount
}

func (b *TournamentBracket) rebuildSlotIndexLocked(roundIndex int) {
	r := &b.rounds[roundIndex]
	index := make(map[string]slotRef, len(r.matches)*2)
	for i := range r.matches {
		m := &r.matches[i]
		ref := slotRef{round: roundIndex, slot: m.slot}
		if m.player != "" {
			index[m.player] = ref
		}
		if m.opponent != "" {
			index[m.opponent] = ref
		}
	}
	b.slotIndex = index
}

// Seed fills the bracket from the given player order. At least two players are
// required, every identifier must be non-empty and unique, and the seed order is
// the order of the arguments. Byes are decided at once.
func (b *TournamentBracket) Seed(players ...string) (SeedReport, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.seeded {
		b.stats.Rejected++
		return SeedReport{}, ErrAlreadySeeded
	}
	if len(players) < 2 {
		b.stats.Rejected++
		return SeedReport{}, ErrArgument
	}

	seen := make(map[string]struct{}, len(players))
	for _, player := range players {
		if player == "" {
			b.stats.Rejected++
			return SeedReport{}, ErrArgument
		}
		if _, duplicate := seen[player]; duplicate {
			b.stats.Rejected++
			return SeedReport{}, ErrArgument
		}
		seen[player] = struct{}{}
	}
	if b.cfg.MaxPlayers > 0 && len(players) > b.cfg.MaxPlayers {
		b.stats.Rejected++
		return SeedReport{}, ErrPlayerLimit
	}

	roundsCount := roundCountForPlayers(len(players))
	if b.cfg.MaxRounds > 0 && roundsCount > b.cfg.MaxRounds {
		b.stats.Rejected++
		return SeedReport{}, fmt.Errorf("%w: %d players require %d rounds", ErrConfig, len(players), roundsCount)
	}

	bracketSize := bracketSizeForRoundCount(roundsCount)
	b.seeded = true
	b.revision = 1
	b.epoch = 1
	b.players = make(map[string]*playerRow, len(players))
	b.order = make([]string, 0, len(players))
	b.rounds = make([]roundRow, roundsCount)
	for roundIndex := 0; roundIndex < roundsCount; roundIndex++ {
		capacity := bracketSize >> (roundIndex + 1)
		matches := make([]matchRow, capacity)
		for slotIndex := range matches {
			matches[slotIndex].slot = slotIndex + 1
			matches[slotIndex].playerRef = -1
			matches[slotIndex].opponentRef = -1
			matches[slotIndex].winnerRef = -1
		}
		b.rounds[roundIndex] = roundRow{
			id:      fmt.Sprintf("r%d", roundIndex+1),
			index:   roundIndex + 1,
			matches: matches,
		}
	}

	firstRound := &b.rounds[0]
	byes := 0
	for i, player := range players {
		b.players[player] = &playerRow{player: player, seed: i + 1, revision: 1}
		b.order = append(b.order, player)

		match := &firstRound.matches[i/2]
		if i%2 == 0 {
			match.player = player
			match.playerRef = int32(i)
		} else {
			match.opponent = player
			match.opponentRef = int32(i)
		}
	}
	for i := range firstRound.matches {
		match := &firstRound.matches[i]
		if match.player != "" && match.opponent == "" {
			match.bye = true
			match.winner = match.player
			match.winnerRef = match.playerRef
			match.played = true
			byes++
		}
	}

	b.current = 0
	b.champion = ""
	b.tournamentClosed = false
	b.open = nil
	b.slotIndex = make(map[string]slotRef, len(players))
	b.rebuildSlotIndexLocked(0)

	b.stats.Seeded++
	b.stats.Scanned = len(players)
	report := SeedReport{
		Players:  len(players),
		Rounds:   roundsCount,
		Byes:     byes,
		Scanned:  len(players),
		Revision: b.revision,
	}
	b.lastSeed = report
	return report, nil
}

func (b *TournamentBracket) validateActiveRoundLocked(round string) (*roundRow, error) {
	if !b.seeded {
		return nil, ErrNotSeeded
	}
	if round == "" {
		return nil, ErrArgument
	}
	if b.champion != "" {
		return nil, ErrTournamentOver
	}
	if b.tournamentClosed {
		return nil, ErrTournamentOver
	}

	r, index := b.roundByIDLocked(round)
	if r == nil {
		return nil, ErrRoundMismatch
	}
	if index < b.current {
		return nil, ErrRoundClosed
	}
	if index > b.current {
		return nil, ErrRoundMismatch
	}
	return r, nil
}

// Advance plays the current round: every pending match is decided in favour of
// the lower seed, the winners fill the next round in slot order, and the winner
// of the final becomes the champion.
func (b *TournamentBracket) Advance(round string) (RoundReport, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.open != nil {
		b.stats.Rejected++
		return RoundReport{}, ErrRoundBusy
	}
	r, err := b.validateActiveRoundLocked(round)
	if err != nil {
		b.stats.Rejected++
		return RoundReport{}, err
	}

	report := b.advanceCurrentLocked(r)
	b.stats.Advances++
	b.lastAdvance = report
	return report, nil
}

func (b *TournamentBracket) advanceCurrentLocked(r *roundRow) RoundReport {
	scanned := len(r.matches)
	b.revision++
	b.epoch++
	revision := b.revision

	winners := make([]string, 0, len(r.matches))
	winnerRefs := make([]int32, 0, len(r.matches))
	for i := range r.matches {
		match := &r.matches[i]
		if match.slot == 0 {
			match.slot = i + 1
		}
		winner, winnerRef, ok := b.resolveMatchLocked(match, revision)
		if !ok {
			continue
		}
		winners = append(winners, winner)
		winnerRefs = append(winnerRefs, winnerRef)
	}

	report := RoundReport{
		Round:     r.id,
		Advanced:  len(winners),
		Committed: true,
		Scanned:   scanned,
		Revision:  revision,
	}

	if b.current == len(b.rounds)-1 {
		if len(winners) > 0 {
			b.champion = winners[0]
		}
		b.tournamentClosed = true
		report.Champion = b.champion
	} else {
		nextIndex := b.current + 1
		nextRound := &b.rounds[nextIndex]
		report.Next = nextRound.id
		report.Byes = b.fillNextRoundLocked(nextRound, winners, winnerRefs)
		b.current = nextIndex
		b.rebuildSlotIndexLocked(nextIndex)
	}

	b.stats.Scanned = scanned
	return report
}

func (b *TournamentBracket) resolveMatchLocked(match *matchRow, revision uint64) (string, int32, bool) {
	if match.player == "" && match.opponent == "" {
		return "", -1, false
	}
	if match.played && match.winner != "" {
		return match.winner, match.winnerRef, true
	}
	if match.opponent == "" {
		match.bye = true
		match.winner = match.player
		match.winnerRef = match.playerRef
		match.played = true
		if row := b.players[match.player]; row != nil {
			row.revision = revision
		}
		return match.player, match.playerRef, true
	}
	if match.player == "" {
		return "", -1, false
	}

	first := b.players[match.player]
	second := b.players[match.opponent]
	winnerID := match.player
	loserID := match.opponent
	winnerRef := match.playerRef
	if second != nil && first != nil && second.seed < first.seed {
		winnerID = match.opponent
		loserID = match.player
		winnerRef = match.opponentRef
	}

	match.winner = winnerID
	match.winnerRef = winnerRef
	match.played = true
	if loser := b.players[loserID]; loser != nil {
		loser.eliminated = true
		loser.revision = revision
	}
	if winner := b.players[winnerID]; winner != nil {
		winner.revision = revision
	}
	return winnerID, winnerRef, true
}

func (b *TournamentBracket) fillNextRoundLocked(next *roundRow, winners []string, winnerRefs []int32) int {
	for i := range next.matches {
		match := &next.matches[i]
		match.slot = i + 1
		match.player = ""
		match.opponent = ""
		match.winner = ""
		match.playerRef = -1
		match.opponentRef = -1
		match.winnerRef = -1
		match.bye = false
		match.walkover = false
		match.played = false
	}

	for i, winner := range winners {
		winnerRef := int32(-1)
		if i < len(winnerRefs) {
			winnerRef = winnerRefs[i]
		}
		slotIndex := i / 2
		if slotIndex >= len(next.matches) {
			break
		}
		match := &next.matches[slotIndex]
		if i%2 == 0 {
			match.player = winner
			match.playerRef = winnerRef
		} else {
			match.opponent = winner
			match.opponentRef = winnerRef
		}
	}

	createdByes := 0
	for i := range next.matches {
		match := &next.matches[i]
		if match.player != "" && match.opponent == "" {
			match.bye = true
			match.winner = match.player
			match.winnerRef = match.playerRef
			match.played = true
			createdByes++
		}
	}
	return createdByes
}

// BeginRound opens a two-phase round and captures the current round, its pending
// matches and the bracket epoch.
func (b *TournamentBracket) BeginRound(round string) (RoundView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.open != nil {
		b.stats.Rejected++
		return RoundView{}, ErrRoundBusy
	}
	r, err := b.validateActiveRoundLocked(round)
	if err != nil {
		b.stats.Rejected++
		return RoundView{}, err
	}

	b.revision++
	b.stats.Begins++
	scanned := len(r.matches)
	pending := b.pendingCountLocked(r)
	b.open = &pendingRound{round: r.id, index: r.index, epoch: b.epoch}
	b.stats.Scanned = scanned

	return RoundView{
		Round:    r.id,
		Index:    r.index,
		Matches:  len(r.matches),
		Pending:  pending,
		Epoch:    b.open.epoch,
		Scanned:  scanned,
		Revision: b.revision,
	}, nil
}

// CommitRound closes the open round. The epoch is rechecked in the same critical
// section as the advance; a withdrawal, reorder or compaction since BeginRound
// voids the whole advance.
func (b *TournamentBracket) CommitRound(round string) (RoundReport, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.open == nil {
		b.stats.Rejected++
		return RoundReport{}, ErrNoRound
	}
	if round == "" {
		b.stats.Rejected++
		return RoundReport{}, ErrArgument
	}
	pending := b.open
	if round != pending.round {
		b.stats.Rejected++
		return RoundReport{}, ErrRoundMismatch
	}
	r, index := b.roundByIDLocked(round)
	if r == nil || index != b.current {
		b.stats.Rejected++
		return RoundReport{}, ErrRoundMismatch
	}

	if b.epoch != pending.epoch {
		b.open = nil
		b.stats.Voids++
		b.revision++
		return RoundReport{Round: round, Voided: true, Revision: b.revision}, ErrRoundStale
	}

	b.open = nil
	report := b.advanceCurrentLocked(r)
	b.stats.Commits++
	b.lastAdvance = report
	return report, nil
}

// AbortRound closes the open round without advancing it.
func (b *TournamentBracket) AbortRound(round string) (RoundReport, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.open == nil {
		b.stats.Rejected++
		return RoundReport{}, ErrNoRound
	}
	if round == "" {
		b.stats.Rejected++
		return RoundReport{}, ErrArgument
	}
	if round != b.open.round {
		b.stats.Rejected++
		return RoundReport{}, ErrRoundMismatch
	}

	r, _ := b.roundByIDLocked(round)
	scanned := 0
	if r != nil {
		scanned = len(r.matches)
	}
	b.open = nil
	b.stats.Aborts++
	b.revision++
	b.stats.Scanned = scanned
	return RoundReport{Round: round, Aborted: true, Scanned: scanned, Revision: b.revision}, nil
}

// Withdraw removes one player from the bracket. A player still waiting in a
// pending match of the current round hands a walkover to the opponent; the
// champion may withdraw and leaves the bracket without a champion.
func (b *TournamentBracket) Withdraw(player string) (WithdrawReport, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !b.seeded {
		b.stats.Rejected++
		return WithdrawReport{}, ErrNotSeeded
	}
	if player == "" {
		b.stats.Rejected++
		return WithdrawReport{}, ErrArgument
	}

	row, ok := b.players[player]
	if !ok {
		b.stats.Rejected++
		return WithdrawReport{}, ErrUnknownPlayer
	}
	if row.withdrawn {
		b.stats.Rejected++
		return WithdrawReport{}, ErrDuplicateWithdraw
	}
	if row.eliminated {
		b.stats.Rejected++
		return WithdrawReport{}, ErrAlreadyEliminated
	}

	currentRound := b.rounds[b.current].id
	if b.champion == player {
		b.revision++
		b.epoch++
		row.withdrawn = true
		row.revision = b.revision
		b.champion = ""
		delete(b.slotIndex, player)
		b.stats.Withdraws++
		b.stats.Scanned = 1
		report := WithdrawReport{
			Player:   player,
			Round:    currentRound,
			Walkover: 0,
			Champion: "",
			Scanned:  1,
			Revision: b.revision,
		}
		b.lastWithdraw = report
		return report, nil
	}

	ref, ok := b.slotIndex[player]
	if !ok || ref.round != b.current {
		b.stats.Rejected++
		return WithdrawReport{}, ErrAlreadyAdvanced
	}
	r := &b.rounds[ref.round]
	if ref.slot < 1 || ref.slot > len(r.matches) {
		b.stats.Rejected++
		return WithdrawReport{}, ErrInvariant
	}
	match := &r.matches[ref.slot-1]
	if (match.player != player && match.opponent != player) || match.played || match.winner != "" {
		b.stats.Rejected++
		return WithdrawReport{}, ErrAlreadyAdvanced
	}

	opponent := match.opponent
	opponentRef := match.opponentRef
	if player == match.opponent {
		opponent = match.player
		opponentRef = match.playerRef
	}
	opponentRow := b.players[opponent]
	if opponent == "" || opponentRow == nil || opponentRow.withdrawn {
		b.stats.Rejected++
		return WithdrawReport{}, ErrAlreadyAdvanced
	}

	b.revision++
	b.epoch++
	revision := b.revision
	row.withdrawn = true
	row.revision = revision
	opponentRow.revision = revision
	match.winner = opponent
	match.winnerRef = opponentRef
	match.walkover = true
	match.played = true
	delete(b.slotIndex, player)

	b.stats.Withdraws++
	b.stats.Scanned = 1
	report := WithdrawReport{
		Player:   player,
		Round:    r.id,
		Walkover: 1,
		Champion: b.champion,
		Scanned:  1,
		Revision: revision,
	}
	b.lastWithdraw = report
	return report, nil
}

// Reorder replaces the seed order of the current round. The order must name
// exactly the players still competing in the current round, once each; the
// matches are rebuilt in the given order and byes are recomputed.
func (b *TournamentBracket) Reorder(round string, order ...string) (ReorderReport, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	r, err := b.validateActiveRoundLocked(round)
	if err != nil {
		b.stats.Rejected++
		return ReorderReport{}, err
	}

	expected := make(map[string]struct{})
	for i := range r.matches {
		match := &r.matches[i]
		for _, player := range []string{match.player, match.opponent} {
			if player == "" {
				continue
			}
			row := b.players[player]
			if row == nil || row.withdrawn {
				continue
			}
			expected[player] = struct{}{}
		}
	}
	if len(order) != len(expected) {
		b.stats.Rejected++
		return ReorderReport{}, ErrRoundShape
	}

	seen := make(map[string]struct{}, len(order))
	for _, player := range order {
		if player == "" {
			b.stats.Rejected++
			return ReorderReport{}, ErrArgument
		}
		if _, duplicate := seen[player]; duplicate {
			b.stats.Rejected++
			return ReorderReport{}, ErrRoundShape
		}
		seen[player] = struct{}{}
		if _, ok := expected[player]; !ok {
			b.stats.Rejected++
			return ReorderReport{}, ErrRoundShape
		}
	}

	scanned := len(r.matches)
	matches := make([]matchRow, 0, (len(order)+1)/2)
	for i := 0; i < len(order); i += 2 {
		playerRef := int32(b.players[order[i]].seed - 1)
		match := matchRow{
			slot:      len(matches) + 1,
			player:    order[i],
			playerRef: playerRef,
		}
		if i+1 < len(order) {
			opponentID := order[i+1]
			match.opponent = opponentID
			match.opponentRef = int32(b.players[opponentID].seed - 1)
		} else {
			match.bye = true
			match.winner = order[i]
			match.winnerRef = playerRef
			match.played = true
		}
		matches = append(matches, match)
	}
	r.matches = matches
	b.rebuildSlotIndexLocked(b.current)

	b.revision++
	b.epoch++
	b.stats.Reorders++
	b.stats.Scanned = scanned
	report := ReorderReport{
		Round:    r.id,
		Matches:  len(matches),
		Scanned:  scanned,
		Revision: b.revision,
	}
	return report, nil
}

// Compact drops the empty match slots of the current round and renumbers the
// remaining slots.
func (b *TournamentBracket) Compact() (CompactReport, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !b.seeded {
		b.stats.Rejected++
		return CompactReport{}, ErrNotSeeded
	}
	r, index := b.roundByIDLocked(b.rounds[b.current].id)
	if r == nil || index != b.current {
		b.stats.Rejected++
		return CompactReport{}, ErrRoundMismatch
	}
	if b.tournamentClosed {
		b.stats.Rejected++
		return CompactReport{}, ErrTournamentOver
	}

	before := len(r.matches)
	kept := make([]matchRow, 0, before)
	dropped := 0
	for i := range r.matches {
		match := r.matches[i]
		if match.player == "" && match.opponent == "" {
			dropped++
			continue
		}
		match.slot = len(kept) + 1
		kept = append(kept, match)
	}
	r.matches = kept
	b.rebuildSlotIndexLocked(b.current)

	b.revision++
	b.epoch++
	b.stats.Compacts++
	b.stats.Scanned = before
	report := CompactReport{
		Round:    r.id,
		Before:   before,
		After:    len(kept),
		Dropped:  dropped,
		Scanned:  before,
		Revision: b.revision,
	}
	b.lastCompact = report
	return report, nil
}

const (
	snapshotMagic   = "TBRK1"
	snapshotVersion = uint16(2)
)

type snapshotEncoder struct {
	buf []byte
}

func (e *snapshotEncoder) writeByte(value byte) {
	e.buf = append(e.buf, value)
}

func (e *snapshotEncoder) writeBool(value bool) {
	if value {
		e.writeByte(1)
	} else {
		e.writeByte(0)
	}
}

func (e *snapshotEncoder) writeUint16(value uint16) {
	var encoded [2]byte
	binary.LittleEndian.PutUint16(encoded[:], value)
	e.buf = append(e.buf, encoded[:]...)
}

func (e *snapshotEncoder) writeUint32(value uint32) {
	var encoded [4]byte
	binary.LittleEndian.PutUint32(encoded[:], value)
	e.buf = append(e.buf, encoded[:]...)
}

func (e *snapshotEncoder) writeInt32(value int32) {
	e.writeUint32(uint32(value))
}

func (e *snapshotEncoder) writeUint64(value uint64) {
	var encoded [8]byte
	binary.LittleEndian.PutUint64(encoded[:], value)
	e.buf = append(e.buf, encoded[:]...)
}

func (e *snapshotEncoder) writeInt64(value int64) {
	e.writeUint64(uint64(value))
}

func (e *snapshotEncoder) writeString(value string) {
	e.writeUint32(uint32(len(value)))
	e.buf = append(e.buf, value...)
}

type snapshotDecoder struct {
	data   []byte
	pos    int
	failed bool
}

func (d *snapshotDecoder) take(count int) []byte {
	if d.failed || count < 0 || d.pos+count > len(d.data) {
		d.failed = true
		return nil
	}
	chunk := d.data[d.pos : d.pos+count]
	d.pos += count
	return chunk
}

func (d *snapshotDecoder) readByte() byte {
	chunk := d.take(1)
	if d.failed {
		return 0
	}
	return chunk[0]
}

func (d *snapshotDecoder) readBool() bool {
	return d.readByte() != 0
}

func (d *snapshotDecoder) readUint16() uint16 {
	chunk := d.take(2)
	if d.failed {
		return 0
	}
	return binary.LittleEndian.Uint16(chunk)
}

func (d *snapshotDecoder) readUint32() uint32 {
	chunk := d.take(4)
	if d.failed {
		return 0
	}
	return binary.LittleEndian.Uint32(chunk)
}

func (d *snapshotDecoder) readInt32() int32 {
	return int32(d.readUint32())
}

func (d *snapshotDecoder) readPlayerRef(order []string) string {
	index := d.readInt32()
	return d.playerRef(order, index)
}

func (d *snapshotDecoder) playerRef(order []string, index int32) string {
	if index < 0 {
		return ""
	}
	if int(index) >= len(order) {
		d.failed = true
		return ""
	}
	return order[index]
}

func (d *snapshotDecoder) readUint64() uint64 {
	chunk := d.take(8)
	if d.failed {
		return 0
	}
	return binary.LittleEndian.Uint64(chunk)
}

func (d *snapshotDecoder) readInt64() int64 {
	return int64(d.readUint64())
}

func (d *snapshotDecoder) readString() string {
	length := int(d.readUint32())
	if d.failed || length < 0 {
		d.failed = true
		return ""
	}
	chunk := d.take(length)
	if d.failed {
		return ""
	}
	return string(chunk)
}

func encodeStats(e *snapshotEncoder, stats *Stats) {
	e.writeInt64(stats.Seeded)
	e.writeInt64(stats.Advances)
	e.writeInt64(stats.Withdraws)
	e.writeInt64(stats.Reorders)
	e.writeInt64(stats.Compacts)
	e.writeInt64(stats.Begins)
	e.writeInt64(stats.Commits)
	e.writeInt64(stats.Voids)
	e.writeInt64(stats.Aborts)
	e.writeInt64(stats.Rejected)
	e.writeInt64(stats.Restores)
	e.writeInt64(int64(stats.Players))
	e.writeInt64(int64(stats.Rounds))
	e.writeInt64(int64(stats.Matches))
	e.writeInt64(int64(stats.Scanned))
	e.writeUint64(stats.Revision)
}

func decodeStats(d *snapshotDecoder) Stats {
	return Stats{
		Seeded:    d.readInt64(),
		Advances:  d.readInt64(),
		Withdraws: d.readInt64(),
		Reorders:  d.readInt64(),
		Compacts:  d.readInt64(),
		Begins:    d.readInt64(),
		Commits:   d.readInt64(),
		Voids:     d.readInt64(),
		Aborts:    d.readInt64(),
		Rejected:  d.readInt64(),
		Restores:  d.readInt64(),
		Players:   int(d.readInt64()),
		Rounds:    int(d.readInt64()),
		Matches:   int(d.readInt64()),
		Scanned:   int(d.readInt64()),
		Revision:  d.readUint64(),
	}
}

func snapshotStringSize(value string) int {
	return 4 + len(value)
}

func (b *TournamentBracket) snapshotEncodedSizeLocked() int {
	size := len(snapshotMagic) + 2 + 4
	size += 3 * 8
	size += 3 * 8
	size += 2
	size += 8
	size += snapshotStringSize(b.champion)

	size += 16 * 8
	size += 5 * 8

	advance := b.lastAdvance
	size += snapshotStringSize(advance.Round)
	size += snapshotStringSize(advance.Next)
	size += snapshotStringSize(advance.Champion)
	size += 3*8 + 8 + 3

	withdraw := b.lastWithdraw
	size += snapshotStringSize(withdraw.Player)
	size += snapshotStringSize(withdraw.Round)
	size += snapshotStringSize(withdraw.Champion)
	size += 2*8 + 8

	compact := b.lastCompact
	size += snapshotStringSize(compact.Round)
	size += 5 * 8

	size += 4
	for _, player := range b.order {
		size += snapshotStringSize(player)
	}

	size += 4
	for _, player := range b.order {
		row := b.players[player]
		if row == nil {
			return size + 4096
		}
		size += snapshotStringSize(row.player) + 8 + 2 + 8
	}

	size += 4
	for _, round := range b.rounds {
		size += snapshotStringSize(round.id) + 8 + 4
		size += len(round.matches) * (8 + 3*4 + 3)
	}
	return size
}

// Snapshot exports the players, the rounds, the slot table, the champion, the
// epoch and the counters as opaque bytes. No round may be open.
func (b *TournamentBracket) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.open != nil {
		return nil, ErrRoundBusy
	}

	payload := make([]byte, 0, b.snapshotEncodedSizeLocked())
	payload = append(payload, snapshotMagic...)
	var versionBytes [2]byte
	binary.LittleEndian.PutUint16(versionBytes[:], snapshotVersion)
	payload = append(payload, versionBytes[:]...)
	body := snapshotEncoder{buf: payload}
	body.writeInt64(int64(b.cfg.MaxPlayers))
	body.writeInt64(int64(b.cfg.MaxRounds))
	body.writeInt64(int64(b.cfg.MaxScan))
	body.writeUint64(b.revision)
	body.writeUint64(b.epoch)
	body.writeUint64(b.bracketID)
	body.writeBool(b.seeded)
	body.writeBool(b.tournamentClosed)
	body.writeInt64(int64(b.current))
	body.writeString(b.champion)

	encodeStats(&body, &b.stats)

	body.writeInt64(int64(b.lastSeed.Players))
	body.writeInt64(int64(b.lastSeed.Rounds))
	body.writeInt64(int64(b.lastSeed.Byes))
	body.writeInt64(int64(b.lastSeed.Scanned))
	body.writeUint64(b.lastSeed.Revision)

	body.writeString(b.lastAdvance.Round)
	body.writeString(b.lastAdvance.Next)
	body.writeString(b.lastAdvance.Champion)
	body.writeInt64(int64(b.lastAdvance.Advanced))
	body.writeInt64(int64(b.lastAdvance.Byes))
	body.writeInt64(int64(b.lastAdvance.Scanned))
	body.writeUint64(b.lastAdvance.Revision)
	body.writeBool(b.lastAdvance.Committed)
	body.writeBool(b.lastAdvance.Voided)
	body.writeBool(b.lastAdvance.Aborted)

	body.writeString(b.lastWithdraw.Player)
	body.writeString(b.lastWithdraw.Round)
	body.writeString(b.lastWithdraw.Champion)
	body.writeInt64(int64(b.lastWithdraw.Walkover))
	body.writeInt64(int64(b.lastWithdraw.Scanned))
	body.writeUint64(b.lastWithdraw.Revision)

	body.writeString(b.lastCompact.Round)
	body.writeInt64(int64(b.lastCompact.Before))
	body.writeInt64(int64(b.lastCompact.After))
	body.writeInt64(int64(b.lastCompact.Dropped))
	body.writeInt64(int64(b.lastCompact.Scanned))
	body.writeUint64(b.lastCompact.Revision)

	body.writeUint32(uint32(len(b.order)))
	for _, player := range b.order {
		body.writeString(player)
	}
	body.writeUint32(uint32(len(b.order)))
	for _, player := range b.order {
		row := b.players[player]
		if row == nil {
			return nil, ErrInvariant
		}
		body.writeString(row.player)
		body.writeInt64(int64(row.seed))
		body.writeBool(row.withdrawn)
		body.writeBool(row.eliminated)
		body.writeUint64(row.revision)
	}

	body.writeUint32(uint32(len(b.rounds)))
	for i := range b.rounds {
		round := &b.rounds[i]
		body.writeString(round.id)
		body.writeInt64(int64(round.index))
		body.writeUint32(uint32(len(round.matches)))
		for j := range round.matches {
			match := &round.matches[j]
			body.writeInt64(int64(match.slot))
			body.writeInt32(match.playerRef)
			body.writeInt32(match.opponentRef)
			body.writeInt32(match.winnerRef)
			body.writeBool(match.bye)
			body.writeBool(match.walkover)
			body.writeBool(match.played)
		}
	}

	payload = body.buf
	var checksum [4]byte
	binary.LittleEndian.PutUint32(checksum[:], crc32.ChecksumIEEE(payload))
	payload = append(payload, checksum[:]...)
	return payload, nil
}

func decodeSnapshot(data []byte) (*TournamentBracket, error) {
	if len(data) < len(snapshotMagic)+2+4 {
		return nil, fmt.Errorf("%w: payload is too short", ErrSnapshot)
	}
	if string(data[:len(snapshotMagic)]) != snapshotMagic {
		return nil, fmt.Errorf("%w: bad magic", ErrSnapshot)
	}
	version := binary.LittleEndian.Uint16(data[len(snapshotMagic) : len(snapshotMagic)+2])
	if version != snapshotVersion {
		return nil, fmt.Errorf("%w: unsupported version", ErrSnapshot)
	}

	checksumOffset := len(data) - 4
	wantChecksum := binary.LittleEndian.Uint32(data[checksumOffset:])
	gotChecksum := crc32.ChecksumIEEE(data[:checksumOffset])
	if wantChecksum != gotChecksum {
		return nil, fmt.Errorf("%w: checksum mismatch", ErrSnapshot)
	}

	decoder := &snapshotDecoder{data: data[len(snapshotMagic)+2 : checksumOffset]}
	restored := &TournamentBracket{
		players:   make(map[string]*playerRow),
		slotIndex: make(map[string]slotRef),
	}
	restored.cfg = Config{
		MaxPlayers: int(decoder.readInt64()),
		MaxRounds:  int(decoder.readInt64()),
		MaxScan:    int(decoder.readInt64()),
	}
	restored.revision = decoder.readUint64()
	restored.epoch = decoder.readUint64()
	restored.bracketID = decoder.readUint64()
	restored.seeded = decoder.readBool()
	restored.tournamentClosed = decoder.readBool()
	restored.current = int(decoder.readInt64())
	restored.champion = decoder.readString()
	restored.stats = decodeStats(decoder)

	restored.lastSeed = SeedReport{
		Players:  int(decoder.readInt64()),
		Rounds:   int(decoder.readInt64()),
		Byes:     int(decoder.readInt64()),
		Scanned:  int(decoder.readInt64()),
		Revision: decoder.readUint64(),
	}
	restored.lastAdvance = RoundReport{
		Round:     decoder.readString(),
		Next:      decoder.readString(),
		Champion:  decoder.readString(),
		Advanced:  int(decoder.readInt64()),
		Byes:      int(decoder.readInt64()),
		Scanned:   int(decoder.readInt64()),
		Revision:  decoder.readUint64(),
		Committed: decoder.readBool(),
		Voided:    decoder.readBool(),
		Aborted:   decoder.readBool(),
	}
	restored.lastWithdraw = WithdrawReport{
		Player:   decoder.readString(),
		Round:    decoder.readString(),
		Champion: decoder.readString(),
		Walkover: int(decoder.readInt64()),
		Scanned:  int(decoder.readInt64()),
		Revision: decoder.readUint64(),
	}
	restored.lastCompact = CompactReport{
		Round:    decoder.readString(),
		Before:   int(decoder.readInt64()),
		After:    int(decoder.readInt64()),
		Dropped:  int(decoder.readInt64()),
		Scanned:  int(decoder.readInt64()),
		Revision: decoder.readUint64(),
	}

	orderCount := int(decoder.readUint32())
	if decoder.failed || orderCount < 0 || orderCount > 1_000_000 {
		return nil, fmt.Errorf("%w: bad player order", ErrSnapshot)
	}
	restored.order = make([]string, 0, orderCount)
	for i := 0; i < orderCount; i++ {
		restored.order = append(restored.order, decoder.readString())
	}

	playerCount := int(decoder.readUint32())
	if decoder.failed || playerCount != orderCount {
		return nil, fmt.Errorf("%w: bad player table", ErrSnapshot)
	}
	for i := 0; i < playerCount; i++ {
		player := decoder.readString()
		row := &playerRow{
			player:     player,
			seed:       int(decoder.readInt64()),
			withdrawn:  decoder.readBool(),
			eliminated: decoder.readBool(),
			revision:   decoder.readUint64(),
		}
		if decoder.failed || player == "" {
			return nil, fmt.Errorf("%w: bad player row", ErrSnapshot)
		}
		restored.players[player] = row
	}

	roundCount := int(decoder.readUint32())
	if decoder.failed || roundCount < 0 || roundCount > 64 {
		return nil, fmt.Errorf("%w: bad round table", ErrSnapshot)
	}
	restored.rounds = make([]roundRow, 0, roundCount)
	for i := 0; i < roundCount; i++ {
		round := roundRow{
			id:    decoder.readString(),
			index: int(decoder.readInt64()),
		}
		matchCount := int(decoder.readUint32())
		if decoder.failed || matchCount < 0 || matchCount > 1_000_000 {
			return nil, fmt.Errorf("%w: bad match table", ErrSnapshot)
		}
		round.matches = make([]matchRow, matchCount)
		for j := 0; j < matchCount; j++ {
			slot := int(decoder.readInt64())
			playerRef := decoder.readInt32()
			opponentRef := decoder.readInt32()
			winnerRef := decoder.readInt32()
			round.matches[j] = matchRow{
				slot:        slot,
				player:      decoder.playerRef(restored.order, playerRef),
				opponent:    decoder.playerRef(restored.order, opponentRef),
				winner:      decoder.playerRef(restored.order, winnerRef),
				playerRef:   playerRef,
				opponentRef: opponentRef,
				winnerRef:   winnerRef,
				bye:         decoder.readBool(),
				walkover:    decoder.readBool(),
				played:      decoder.readBool(),
			}
		}
		restored.rounds = append(restored.rounds, round)
	}

	if decoder.failed || decoder.pos != len(decoder.data) {
		return nil, fmt.Errorf("%w: truncated or trailing payload", ErrSnapshot)
	}
	if err := restored.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSnapshot, err)
	}
	restored.rebuildSlotIndexLocked(restored.current)
	return restored, nil
}

// Restore replaces the whole bracket with one exported earlier. A snapshot from
// the same live bracket is rejected if that bracket has since advanced, changed
// its champion, or withdrawn/eliminated a seeded player.
func (b *TournamentBracket) Restore(data []byte) error {
	decoded, err := decodeSnapshot(data)
	if err != nil {
		b.mu.Lock()
		b.stats.Rejected++
		b.mu.Unlock()
		return err
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if b.seeded && decoded.seeded && b.bracketID == decoded.bracketID {
		if b.epoch != decoded.epoch || b.current != decoded.current || b.champion != decoded.champion ||
			!b.playerFlagsMatchLocked(decoded) {
			b.stats.Rejected++
			return fmt.Errorf("%w: current bracket changed after snapshot", ErrStaleSnapshot)
		}
	}

	b.cfg = decoded.cfg
	b.revision = decoded.revision
	b.epoch = decoded.epoch
	b.bracketID = decoded.bracketID
	b.seeded = decoded.seeded
	b.players = decoded.players
	b.order = decoded.order
	b.rounds = decoded.rounds
	b.current = decoded.current
	b.champion = decoded.champion
	b.tournamentClosed = decoded.tournamentClosed
	b.open = nil
	b.slotIndex = decoded.slotIndex
	b.lastSeed = decoded.lastSeed
	b.lastAdvance = decoded.lastAdvance
	b.lastWithdraw = decoded.lastWithdraw
	b.lastCompact = decoded.lastCompact
	b.stats = decoded.stats
	b.stats.Restores++
	b.stats.Revision = b.revision
	return nil
}

func (b *TournamentBracket) playerFlagsMatchLocked(other *TournamentBracket) bool {
	if len(b.order) != len(other.order) {
		return false
	}
	for _, player := range b.order {
		current := b.players[player]
		saved := other.players[player]
		if current == nil || saved == nil {
			return false
		}
		if current.withdrawn != saved.withdrawn || current.eliminated != saved.eliminated {
			return false
		}
	}
	return true
}

// Validate checks the internal consistency of the bracket.
func (b *TournamentBracket) Validate() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.validateLocked()
}

func (b *TournamentBracket) validateLocked() error {
	if !b.seeded {
		if len(b.order) != 0 || len(b.players) != 0 || len(b.rounds) != 0 || b.champion != "" || b.open != nil {
			return ErrInvariant
		}
		return nil
	}
	if len(b.order) < 2 || len(b.order) != len(b.players) {
		return ErrInvariant
	}

	seen := make(map[string]struct{}, len(b.order))
	for i, player := range b.order {
		if player == "" {
			return ErrInvariant
		}
		if _, duplicate := seen[player]; duplicate {
			return ErrInvariant
		}
		seen[player] = struct{}{}
		row := b.players[player]
		if row == nil || row.player != player || row.seed != i+1 {
			return ErrInvariant
		}
	}

	expectedRounds := roundCountForPlayers(len(b.order))
	if len(b.rounds) != expectedRounds {
		return ErrInvariant
	}
	for roundIndex := range b.rounds {
		r := &b.rounds[roundIndex]
		if r.id != fmt.Sprintf("r%d", roundIndex+1) || r.index != roundIndex+1 {
			return ErrInvariant
		}
		for slotIndex := range r.matches {
			m := &r.matches[slotIndex]
			if m.slot != slotIndex+1 {
				return ErrInvariant
			}
			for _, player := range []string{m.player, m.opponent, m.winner} {
				if player != "" && b.players[player] == nil {
					return ErrInvariant
				}
			}
		}
	}

	if b.current < 0 || b.current >= len(b.rounds) {
		return ErrInvariant
	}
	if b.champion != "" {
		championRow := b.players[b.champion]
		if championRow == nil || championRow.withdrawn {
			return ErrInvariant
		}
		if !b.tournamentClosed {
			return ErrInvariant
		}
		finalRound := &b.rounds[len(b.rounds)-1]
		found := false
		for i := range finalRound.matches {
			m := &finalRound.matches[i]
			if m.played && m.winner == b.champion {
				found = true
				break
			}
		}
		if !found {
			return ErrInvariant
		}
	}
	return nil
}
