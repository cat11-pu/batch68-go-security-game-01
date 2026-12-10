package task

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

var (
	ErrInvalidPlayer  = errors.New("score streak ledger: invalid player id")
	ErrPlayerExists   = errors.New("score streak ledger: player already registered")
	ErrPlayerUnknown  = errors.New("score streak ledger: player not registered")
	ErrInvalidOutcome = errors.New("score streak ledger: invalid outcome")
	ErrCapacity       = errors.New("score streak ledger: player capacity exhausted")
	ErrSeasonEmpty    = errors.New("score streak ledger: season has no update")
	ErrSeasonUnknown  = errors.New("score streak ledger: unknown season")
	ErrSeasonCurrent  = errors.New("score streak ledger: season is still current")
	ErrSeasonRetired  = errors.New("score streak ledger: season records retired")
	ErrNoSeasonRecord = errors.New("score streak ledger: player has no record in season")
	ErrBadConfig      = errors.New("score streak ledger: invalid configuration")
	ErrBadSnapshot    = errors.New("score streak ledger: malformed snapshot")
	ErrInconsistent   = errors.New("score streak ledger: internal accounting inconsistent")
)

const (
	DefaultSeasonLength  = 1000
	MaxSeasonLength      = 1000000
	DefaultMaxPlayers    = 100000
	MaxPlayersLimit      = 1000000
	DefaultMaxSeasons    = 8
	MaxSeasonRetention   = 64
	DefaultWinPoints     = 10
	MaxWinPoints         = 1000000
	DefaultStreakStep    = 5
	MaxStreakStep        = 1000000
	DefaultStreakCompact = 4096
	MaxStreakCompact     = 65536
	MaxPlayerIDLength    = 64

	snapshotFormat  = "gsb-batch68-go-game-score-streak-ledger"
	snapshotVersion = 1
)

type Outcome string

const (
	OutcomeWin  Outcome = "win"
	OutcomeLoss Outcome = "loss"
	OutcomeDraw Outcome = "draw"
)

type Config struct {
	SeasonLength int
	MaxPlayers   int
	MaxSeasons   int
	WinPoints    int
	StreakStep   int
	CompactBatch int
}

type Stats struct {
	Registrations  uint64
	Duplicates     uint64
	Invalid        uint64
	Updates        uint64
	Wins           uint64
	Losses         uint64
	Draws          uint64
	SeasonRolls    uint64
	RetiredSeasons uint64
	RetiredPlayers uint64
	Compactions    uint64
	Restores       uint64
	Players        int
	Season         uint64
	SeasonUpdates  int
	Sequence       uint64
	BestStreak     uint64
}

type PlayerStamp struct {
	PlayerID string
	Season   uint64
	Sequence uint64
	Streak   uint64
	Best     uint64
	Score    uint64
	Wins     uint64
	Losses   uint64
	Draws    uint64
	Updates  uint64
}

type UpdateResult struct {
	PlayerID     string
	Season       uint64
	Outcome      Outcome
	Streak       uint64
	Best         uint64
	Score        uint64
	Wins         uint64
	Losses       uint64
	Draws        uint64
	Updates      uint64
	SealedSeason uint64
	OpenedSeason uint64
}

type BatchUpdate struct {
	Applied int
	Sealed  int
	Season  uint64
}

type PlayerSeasonRecord struct {
	PlayerID string
	Season   uint64
	Streak   uint64
	Best     uint64
	Score    uint64
	Wins     uint64
	Losses   uint64
	Draws    uint64
	Updates  uint64
}

type SeasonStamp struct {
	Season      uint64
	FirstUpdate uint64
	LastUpdate  uint64
	Updates     uint64
	Wins        uint64
	Losses      uint64
	Draws       uint64
	Players     int
	BestStreak  uint64
	Sealed      bool
	Retired     bool
	Current     bool
}

type SeasonEntry struct {
	PlayerID string
	Sequence uint64
	Best     uint64
	Score    uint64
}

type CompactResult struct {
	Freed     int
	Remaining int
	Seasons   int
	Players   int
}

type playerRecord struct {
	id       string
	sequence uint64
	season   uint64
	streak   uint64
	best     uint64
	score    uint64
	wins     uint64
	losses   uint64
	draws    uint64
	updates  uint64
}

type seasonPlayerRecord struct {
	record   PlayerSeasonRecord
	sequence uint64
}

type seasonRecord struct {
	stamp   SeasonStamp
	players map[string]*seasonPlayerRecord
}

type ScoreStreakLedger struct {
	mu             sync.Mutex
	cfg            Config
	season         uint64
	sequence       uint64
	updates        int
	nextRegSeq     uint64
	players        map[string]*playerRecord
	seasons        map[uint64]*seasonRecord
	current        *seasonRecord
	activeRecords  []*playerRecord
	retiredCurrent []*seasonPlayerRecord
	participants   map[string]struct{}
	sealedOrder    []uint64
	retired        []uint64
	stats          Stats
}

func NewScoreStreakLedger(cfg Config) *ScoreStreakLedger {
	cfg = normalizeStreakConfig(cfg)
	l := &ScoreStreakLedger{
		cfg:          cfg,
		season:       1,
		players:      make(map[string]*playerRecord, cfg.MaxPlayers),
		seasons:      make(map[uint64]*seasonRecord),
		participants: make(map[string]struct{}),
	}
	l.current = l.openSeasonLocked(1)
	return l
}

func (l *ScoreStreakLedger) Config() Config {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

func (l *ScoreStreakLedger) Configure(cfg Config) error {
	if err := validateStreakConfig(cfg); err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cfg = cfg
	return nil
}

func validPlayerID(playerID string) bool {
	if len(playerID) == 0 || len(playerID) > MaxPlayerIDLength {
		return false
	}
	for i := 0; i < len(playerID); i++ {
		c := playerID[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			continue
		}
		return false
	}
	return true
}

func validOutcome(outcome Outcome) bool {
	switch outcome {
	case OutcomeWin, OutcomeLoss, OutcomeDraw:
		return true
	default:
		return false
	}
}

func (l *ScoreStreakLedger) openSeasonLocked(season uint64) *seasonRecord {
	record := &seasonRecord{
		stamp:   SeasonStamp{Season: season, Current: true},
		players: make(map[string]*seasonPlayerRecord),
	}
	l.seasons[season] = record
	return record
}

func (l *ScoreStreakLedger) ensureCurrentLocked(player *playerRecord) {
	if player.season == l.season {
		return
	}
	player.season = l.season
	player.streak = 0
	player.best = 0
	player.score = 0
	player.wins = 0
	player.losses = 0
	player.draws = 0
	player.updates = 0
}

func playerStampLocked(player *playerRecord) PlayerStamp {
	return PlayerStamp{
		PlayerID: player.id,
		Season:   player.season,
		Sequence: player.sequence,
		Streak:   player.streak,
		Best:     player.best,
		Score:    player.score,
		Wins:     player.wins,
		Losses:   player.losses,
		Draws:    player.draws,
		Updates:  player.updates,
	}
}

func (l *ScoreStreakLedger) Register(playerID string) (PlayerStamp, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !validPlayerID(playerID) {
		l.stats.Invalid++
		return PlayerStamp{}, ErrInvalidPlayer
	}
	if _, exists := l.players[playerID]; exists {
		l.stats.Duplicates++
		return PlayerStamp{}, ErrPlayerExists
	}
	if len(l.players) >= l.cfg.MaxPlayers {
		return PlayerStamp{}, ErrCapacity
	}

	l.nextRegSeq++
	player := &playerRecord{
		id:       playerID,
		sequence: l.nextRegSeq,
		season:   l.season,
	}
	l.players[playerID] = player
	l.stats.Registrations++
	l.stats.Players = len(l.players)
	return playerStampLocked(player), nil
}

func (l *ScoreStreakLedger) Update(playerID string, outcome Outcome) (UpdateResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !validPlayerID(playerID) {
		return UpdateResult{}, ErrInvalidPlayer
	}
	if !validOutcome(outcome) {
		return UpdateResult{}, ErrInvalidOutcome
	}
	player, exists := l.players[playerID]
	if !exists {
		return UpdateResult{}, ErrPlayerUnknown
	}
	return l.applyOutcomeLocked(player, outcome), nil
}

func (l *ScoreStreakLedger) UpdateBatch(playerID string, outcomes []Outcome) (BatchUpdate, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !validPlayerID(playerID) {
		return BatchUpdate{}, ErrInvalidPlayer
	}
	player, exists := l.players[playerID]
	if !exists {
		return BatchUpdate{}, ErrPlayerUnknown
	}
	for _, outcome := range outcomes {
		if !validOutcome(outcome) {
			return BatchUpdate{}, ErrInvalidOutcome
		}
	}

	batch := BatchUpdate{Applied: len(outcomes), Season: l.season}
	for _, outcome := range outcomes {
		result := l.applyOutcomeLocked(player, outcome)
		if result.SealedSeason != 0 {
			batch.Sealed++
		}
	}
	batch.Season = l.season
	return batch, nil
}

func (l *ScoreStreakLedger) applyOutcomeLocked(player *playerRecord, outcome Outcome) UpdateResult {
	l.ensureCurrentLocked(player)
	if player.updates == 0 {
		if _, seen := l.participants[player.id]; !seen {
			l.participants[player.id] = struct{}{}
			l.current.stamp.Players++
		}
		l.activeRecords = append(l.activeRecords, player)
	}

	result := UpdateResult{
		PlayerID: player.id,
		Season:   l.season,
		Outcome:  outcome,
	}

	switch outcome {
	case OutcomeWin:
		player.streak++
		if player.streak > player.best {
			player.best = player.streak
		}
		player.score += uint64(l.cfg.WinPoints) + uint64(l.cfg.StreakStep)*(player.streak-1)
		player.wins++
		l.stats.Wins++
		l.current.stamp.Wins++
	case OutcomeLoss:
		player.streak = 0
		player.losses++
		l.stats.Losses++
		l.current.stamp.Losses++
	case OutcomeDraw:
		player.draws++
		l.stats.Draws++
		l.current.stamp.Draws++
	}

	player.updates++
	l.sequence++
	l.updates++
	l.stats.Updates++
	l.stats.Sequence = l.sequence

	stamp := l.current.stamp
	if stamp.FirstUpdate == 0 {
		stamp.FirstUpdate = l.sequence
	}
	stamp.LastUpdate = l.sequence
	stamp.Updates++
	if player.best > stamp.BestStreak {
		stamp.BestStreak = player.best
	}
	l.current.stamp = stamp
	if player.best > l.stats.BestStreak {
		l.stats.BestStreak = player.best
	}

	result.Streak = player.streak
	result.Best = player.best
	result.Score = player.score
	result.Wins = player.wins
	result.Losses = player.losses
	result.Draws = player.draws
	result.Updates = player.updates

	if l.updates >= l.cfg.SeasonLength {
		sealed := l.sealCurrentLocked()
		result.SealedSeason = sealed.Season
		result.OpenedSeason = l.season
	}
	return result
}

func (l *ScoreStreakLedger) sealCurrentLocked() SeasonStamp {
	oldSeason := l.season
	sealed := l.current
	archived := make(map[string]*seasonPlayerRecord, len(l.activeRecords))

	for _, player := range l.activeRecords {
		live, exists := l.players[player.id]
		if !exists || live != player {
			continue
		}
		record := PlayerSeasonRecord{
			PlayerID: player.id,
			Season:   oldSeason,
			Streak:   player.streak,
			Best:     player.best,
			Score:    player.score,
			Wins:     player.wins,
			Losses:   player.losses,
			Draws:    player.draws,
			Updates:  player.updates,
		}
		archived[player.id] = &seasonPlayerRecord{record: record, sequence: player.sequence}

		player.season = oldSeason + 1
		player.streak = 0
		player.best = 0
		player.score = 0
		player.wins = 0
		player.losses = 0
		player.draws = 0
		player.updates = 0
	}

	for _, frozen := range l.retiredCurrent {
		key := frozen.record.PlayerID
		existing, exists := archived[key]
		if !exists {
			archived[key] = frozen
			continue
		}
		archived[key] = mergeSeasonPlayerRecords(existing, frozen)
	}

	sealed.players = archived
	sealed.stamp.Sealed = true
	sealed.stamp.Current = false
	sealed.stamp.Retired = false

	l.sealedOrder = append(l.sealedOrder, oldSeason)
	l.stats.SeasonRolls++

	for len(l.sealedOrder) > l.cfg.MaxSeasons {
		oldest := l.sealedOrder[0]
		l.sealedOrder = l.sealedOrder[1:]
		l.retireSeasonLocked(oldest)
	}

	l.season = oldSeason + 1
	l.updates = 0
	l.activeRecords = nil
	l.retiredCurrent = nil
	l.participants = make(map[string]struct{})
	l.current = l.openSeasonLocked(l.season)
	l.stats.Season = l.season
	l.stats.SeasonUpdates = 0
	return sealed.stamp
}

func (l *ScoreStreakLedger) retireSeasonLocked(season uint64) int {
	record := l.seasons[season]
	dropped := len(record.players)
	record.players = nil
	record.stamp.Retired = true
	l.retired = append(l.retired, season)
	l.stats.RetiredSeasons++
	return dropped
}

func (l *ScoreStreakLedger) removeSealedOrderLocked(season uint64) {
	for i, id := range l.sealedOrder {
		if id == season {
			l.sealedOrder = append(l.sealedOrder[:i], l.sealedOrder[i+1:]...)
			return
		}
	}
}

func (l *ScoreStreakLedger) Player(playerID string) (PlayerStamp, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	player, exists := l.players[playerID]
	if !exists {
		return PlayerStamp{}, ErrPlayerUnknown
	}
	l.ensureCurrentLocked(player)
	return playerStampLocked(player), nil
}

func (l *ScoreStreakLedger) Streak(playerID string) (uint64, error) {
	stamp, err := l.Player(playerID)
	if err != nil {
		return 0, err
	}
	return stamp.Streak, nil
}

func (l *ScoreStreakLedger) Best(playerID string) (uint64, error) {
	stamp, err := l.Player(playerID)
	if err != nil {
		return 0, err
	}
	return stamp.Best, nil
}

func (l *ScoreStreakLedger) Score(playerID string) (uint64, error) {
	stamp, err := l.Player(playerID)
	if err != nil {
		return 0, err
	}
	return stamp.Score, nil
}

func (l *ScoreStreakLedger) PlayerSeason(playerID string, season uint64) (PlayerSeasonRecord, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if season == l.season {
		player, exists := l.players[playerID]
		if !exists {
			return PlayerSeasonRecord{}, ErrPlayerUnknown
		}
		l.ensureCurrentLocked(player)
		return PlayerSeasonRecord{
			PlayerID: player.id,
			Season:   season,
			Streak:   player.streak,
			Best:     player.best,
			Score:    player.score,
			Wins:     player.wins,
			Losses:   player.losses,
			Draws:    player.draws,
			Updates:  player.updates,
		}, nil
	}

	record, exists := l.seasons[season]
	if !exists {
		return PlayerSeasonRecord{}, ErrSeasonUnknown
	}
	if record.stamp.Retired {
		return PlayerSeasonRecord{}, ErrSeasonRetired
	}
	archived, exists := record.players[playerID]
	if !exists {
		return PlayerSeasonRecord{}, ErrNoSeasonRecord
	}
	return archived.record, nil
}

func (l *ScoreStreakLedger) Season() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.season
}

func (l *ScoreStreakLedger) SeasonUpdates() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.updates
}

func (l *ScoreStreakLedger) SeasonReport(season uint64) (SeasonStamp, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if season == l.season {
		return l.current.stamp, nil
	}
	record, exists := l.seasons[season]
	if !exists {
		return SeasonStamp{}, ErrSeasonUnknown
	}
	return record.stamp, nil
}

func (l *ScoreStreakLedger) RecentSeasons(limit int) ([]SeasonStamp, error) {
	if limit <= 0 {
		return []SeasonStamp{}, nil
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	reports := make([]SeasonStamp, 0, len(l.sealedOrder)+1)
	reports = append(reports, l.current.stamp)
	for i := len(l.sealedOrder) - 1; i >= 0; i-- {
		record := l.seasons[l.sealedOrder[i]]
		if record != nil {
			reports = append(reports, record.stamp)
		}
	}
	if limit < len(reports) {
		reports = reports[:limit]
	}
	return reports, nil
}

func (l *ScoreStreakLedger) SeasonTop(season uint64, limit int) ([]SeasonEntry, error) {
	if limit <= 0 {
		return []SeasonEntry{}, nil
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	entries := make([]SeasonEntry, 0)
	if season == l.season {
		for _, player := range l.activeRecords {
			live, exists := l.players[player.id]
			if !exists || live != player {
				continue
			}
			l.ensureCurrentLocked(player)
			if player.updates == 0 {
				continue
			}
			entries = append(entries, SeasonEntry{
				PlayerID: player.id,
				Sequence: player.sequence,
				Best:     player.best,
				Score:    player.score,
			})
		}
	} else {
		record, exists := l.seasons[season]
		if !exists {
			return nil, ErrSeasonUnknown
		}
		if record.stamp.Retired {
			return nil, ErrSeasonRetired
		}
		for playerID, archived := range record.players {
			entries = append(entries, SeasonEntry{
				PlayerID: playerID,
				Sequence: archived.sequence,
				Best:     archived.record.Best,
				Score:    archived.record.Score,
			})
		}
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Best != entries[j].Best {
			return entries[i].Best > entries[j].Best
		}
		if entries[i].Score != entries[j].Score {
			return entries[i].Score > entries[j].Score
		}
		return entries[i].Sequence < entries[j].Sequence
	})
	if len(entries) > limit {
		entries = entries[:limit]
	}
	return entries, nil
}

func (l *ScoreStreakLedger) RotateSeason() (SeasonStamp, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.updates == 0 {
		return SeasonStamp{}, ErrSeasonEmpty
	}
	return l.sealCurrentLocked(), nil
}

func (l *ScoreStreakLedger) RetirePlayer(playerID string) (PlayerStamp, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	player, exists := l.players[playerID]
	if !exists {
		return PlayerStamp{}, ErrPlayerUnknown
	}
	l.ensureCurrentLocked(player)
	stamp := playerStampLocked(player)
	if player.updates > 0 {
		l.retiredCurrent = append(l.retiredCurrent, &seasonPlayerRecord{
			record: PlayerSeasonRecord{
				PlayerID: player.id,
				Season:   l.season,
				Streak:   player.streak,
				Best:     player.best,
				Score:    player.score,
				Wins:     player.wins,
				Losses:   player.losses,
				Draws:    player.draws,
				Updates:  player.updates,
			},
			sequence: player.sequence,
		})
	}
	delete(l.players, playerID)
	l.stats.RetiredPlayers++
	l.stats.Players = len(l.players)
	return stamp, nil
}

func (l *ScoreStreakLedger) RetireSeason(season uint64) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if season == l.season {
		return 0, ErrSeasonCurrent
	}
	record, exists := l.seasons[season]
	if !exists {
		return 0, ErrSeasonUnknown
	}
	if record.stamp.Current {
		return 0, ErrSeasonCurrent
	}
	if record.stamp.Retired {
		return 0, ErrSeasonRetired
	}

	dropped := l.retireSeasonLocked(season)
	l.removeSealedOrderLocked(season)
	return dropped, nil
}

func (l *ScoreStreakLedger) Compact() (CompactResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	batch := l.cfg.CompactBatch
	freed := 0
	for freed < batch && len(l.retired) > 0 {
		season := l.retired[0]
		l.retired = l.retired[1:]
		delete(l.seasons, season)
		freed++
	}

	retainedSeasons := 0
	for _, season := range l.sealedOrder {
		if record := l.seasons[season]; record != nil && !record.stamp.Retired {
			retainedSeasons++
		}
	}

	l.stats.Compactions++
	return CompactResult{
		Freed:     freed,
		Remaining: len(l.retired),
		Seasons:   retainedSeasons,
		Players:   len(l.players),
	}, nil
}

func (l *ScoreStreakLedger) Capacity() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg.MaxPlayers
}

func (l *ScoreStreakLedger) PlayerCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.players)
}

func (l *ScoreStreakLedger) Sequence() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.sequence
}

func (l *ScoreStreakLedger) Stats() Stats {
	l.mu.Lock()
	defer l.mu.Unlock()
	stats := l.stats
	stats.Players = len(l.players)
	stats.Season = l.season
	stats.SeasonUpdates = l.updates
	stats.Sequence = l.sequence
	return stats
}

func (l *ScoreStreakLedger) Verify() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.verifyLocked()
}

func (l *ScoreStreakLedger) verifyLocked() error {
	if err := validateStreakConfig(l.cfg); err != nil {
		return ErrInconsistent
	}
	if l.season == 0 || l.sequence != l.stats.Updates || l.nextRegSeq != l.stats.Registrations {
		return ErrInconsistent
	}
	if l.current == nil || l.seasons[l.season] != l.current {
		return ErrInconsistent
	}
	currentStamp := l.current.stamp
	if currentStamp.Season != l.season || !currentStamp.Current || currentStamp.Sealed || currentStamp.Retired {
		return ErrInconsistent
	}
	if int(currentStamp.Updates) != l.updates {
		return ErrInconsistent
	}
	if l.stats.Wins+l.stats.Losses+l.stats.Draws != l.stats.Updates {
		return ErrInconsistent
	}
	if l.stats.SeasonRolls != l.season-1 {
		return ErrInconsistent
	}
	if len(l.players) != l.stats.Players {
		return ErrInconsistent
	}
	if len(l.participants) != currentStamp.Players {
		return ErrInconsistent
	}

	seenSequences := make(map[uint64]struct{}, len(l.players))
	for playerID, player := range l.players {
		if player == nil || player.id != playerID || !validPlayerID(playerID) {
			return ErrInconsistent
		}
		if player.sequence == 0 || player.sequence > l.nextRegSeq {
			return ErrInconsistent
		}
		if _, duplicate := seenSequences[player.sequence]; duplicate {
			return ErrInconsistent
		}
		seenSequences[player.sequence] = struct{}{}
		if player.season > l.season {
			return ErrInconsistent
		}
		if player.season != l.season && (player.streak != 0 || player.best != 0 || player.score != 0 ||
			player.wins != 0 || player.losses != 0 || player.draws != 0 || player.updates != 0) {
			return ErrInconsistent
		}
	}

	for playerID := range l.participants {
		if !validPlayerID(playerID) {
			return ErrInconsistent
		}
	}
	for _, frozen := range l.retiredCurrent {
		if frozen == nil {
			return ErrInconsistent
		}
		entry := frozen.record
		if frozen.sequence == 0 || entry.Season != l.season || !validPlayerID(entry.PlayerID) || entry.Updates == 0 {
			return ErrInconsistent
		}
		if entry.Wins+entry.Losses+entry.Draws != entry.Updates || entry.Streak > entry.Best {
			return ErrInconsistent
		}
		if _, seen := l.participants[entry.PlayerID]; !seen {
			return ErrInconsistent
		}
	}

	retiredQueue := make(map[uint64]struct{}, len(l.retired))
	for _, season := range l.retired {
		if season == 0 {
			return ErrInconsistent
		}
		if _, duplicate := retiredQueue[season]; duplicate {
			return ErrInconsistent
		}
		retiredQueue[season] = struct{}{}
	}

	sealedOrder := make(map[uint64]struct{}, len(l.sealedOrder))
	var previousSeason uint64
	for _, season := range l.sealedOrder {
		record := l.seasons[season]
		if record == nil || record.stamp.Season != season || record.stamp.Retired || !record.stamp.Sealed {
			return ErrInconsistent
		}
		if season <= previousSeason {
			return ErrInconsistent
		}
		previousSeason = season
		if _, duplicate := sealedOrder[season]; duplicate {
			return ErrInconsistent
		}
		sealedOrder[season] = struct{}{}
		if _, retired := retiredQueue[season]; retired {
			return ErrInconsistent
		}
	}

	for season, record := range l.seasons {
		if record == nil || record.stamp.Season != season || season == 0 || season > l.season {
			return ErrInconsistent
		}
		stamp := record.stamp
		if season == l.season {
			if !stamp.Current || stamp.Sealed || stamp.Retired || len(record.players) != 0 {
				return ErrInconsistent
			}
			continue
		}
		if !stamp.Sealed || stamp.Current {
			return ErrInconsistent
		}
		if stamp.Updates == 0 || stamp.FirstUpdate == 0 || stamp.LastUpdate == 0 ||
			stamp.Updates != stamp.LastUpdate-stamp.FirstUpdate+1 {
			return ErrInconsistent
		}
		if stamp.Retired {
			if len(record.players) != 0 {
				return ErrInconsistent
			}
			if _, queued := retiredQueue[season]; !queued {
				return ErrInconsistent
			}
			if _, ordered := sealedOrder[season]; ordered {
				return ErrInconsistent
			}
			continue
		}
		if _, queued := retiredQueue[season]; queued {
			return ErrInconsistent
		}
		if len(record.players) == 0 || stamp.Players != len(record.players) {
			return ErrInconsistent
		}

		var wins, losses, draws, updates uint64
		var best uint64
		archiveSequences := make(map[uint64]struct{}, len(record.players))
		for playerID, archived := range record.players {
			if archived == nil || archived.record.PlayerID != playerID || archived.record.Season != season {
				return ErrInconsistent
			}
			entry := archived.record
			if !validPlayerID(playerID) || entry.Updates == 0 || archived.sequence == 0 {
				return ErrInconsistent
			}
			if entry.Wins+entry.Losses+entry.Draws != entry.Updates {
				return ErrInconsistent
			}
			if entry.Streak > entry.Best {
				return ErrInconsistent
			}
			if _, duplicate := archiveSequences[archived.sequence]; duplicate {
				return ErrInconsistent
			}
			archiveSequences[archived.sequence] = struct{}{}
			wins += entry.Wins
			losses += entry.Losses
			draws += entry.Draws
			updates += entry.Updates
			if entry.Best > best {
				best = entry.Best
			}
		}
		if wins != stamp.Wins || losses != stamp.Losses || draws != stamp.Draws ||
			updates != stamp.Updates || best != stamp.BestStreak {
			return ErrInconsistent
		}
	}

	for season := range retiredQueue {
		record := l.seasons[season]
		if record == nil || !record.stamp.Retired {
			return ErrInconsistent
		}
	}
	return nil
}

func mergeSeasonPlayerRecords(left, right *seasonPlayerRecord) *seasonPlayerRecord {
	latest := left
	if right.sequence > left.sequence {
		latest = right
	}
	merged := latest.record
	merged.Best = maxUint64(left.record.Best, right.record.Best)
	merged.Score = left.record.Score + right.record.Score
	merged.Wins = left.record.Wins + right.record.Wins
	merged.Losses = left.record.Losses + right.record.Losses
	merged.Draws = left.record.Draws + right.record.Draws
	merged.Updates = left.record.Updates + right.record.Updates
	merged.Streak = latest.record.Streak
	merged.Season = latest.record.Season
	merged.PlayerID = latest.record.PlayerID
	return &seasonPlayerRecord{record: merged, sequence: latest.sequence}
}

func maxUint64(left, right uint64) uint64 {
	if left > right {
		return left
	}
	return right
}

type snapshotEnvelope struct {
	Format   string          `json:"format"`
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	State    json.RawMessage `json:"state"`
}

type snapshotPlayer struct {
	PlayerID string `json:"player_id"`
	Sequence uint64 `json:"sequence"`
	Season   uint64 `json:"season"`
	Streak   uint64 `json:"streak"`
	Best     uint64 `json:"best"`
	Score    uint64 `json:"score"`
	Wins     uint64 `json:"wins"`
	Losses   uint64 `json:"losses"`
	Draws    uint64 `json:"draws"`
	Updates  uint64 `json:"updates"`
}

type snapshotSeasonPlayer struct {
	Record   PlayerSeasonRecord `json:"record"`
	Sequence uint64             `json:"sequence"`
}

type snapshotSeason struct {
	Stamp   SeasonStamp                     `json:"stamp"`
	Players map[string]snapshotSeasonPlayer `json:"players,omitempty"`
}

type snapshotState struct {
	Version             int                    `json:"version"`
	Config              Config                 `json:"config"`
	Season              uint64                 `json:"season"`
	Sequence            uint64                 `json:"sequence"`
	SeasonUpdates       int                    `json:"season_updates"`
	NextRegistrationSeq uint64                 `json:"next_registration_seq"`
	CurrentParticipants []string               `json:"current_participants"`
	Players             []snapshotPlayer       `json:"players"`
	RetiredCurrent      []snapshotSeasonPlayer `json:"retired_current,omitempty"`
	Seasons             []snapshotSeason       `json:"seasons"`
	SealedOrder         []uint64               `json:"sealed_order"`
	Retired             []uint64               `json:"retired"`
	Stats               Stats                  `json:"stats"`
}

func (l *ScoreStreakLedger) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	for _, player := range l.players {
		l.ensureCurrentLocked(player)
	}

	players := make([]snapshotPlayer, 0, len(l.players))
	for playerID, player := range l.players {
		players = append(players, snapshotPlayer{
			PlayerID: playerID,
			Sequence: player.sequence,
			Season:   player.season,
			Streak:   player.streak,
			Best:     player.best,
			Score:    player.score,
			Wins:     player.wins,
			Losses:   player.losses,
			Draws:    player.draws,
			Updates:  player.updates,
		})
	}

	retiredCurrent := make([]snapshotSeasonPlayer, 0, len(l.retiredCurrent))
	for _, archived := range l.retiredCurrent {
		retiredCurrent = append(retiredCurrent, snapshotSeasonPlayer{
			Record:   archived.record,
			Sequence: archived.sequence,
		})
	}

	seasons := make([]snapshotSeason, 0, len(l.seasons))
	for _, record := range l.seasons {
		seasonDTO := snapshotSeason{Stamp: record.stamp}
		if len(record.players) > 0 {
			seasonDTO.Players = make(map[string]snapshotSeasonPlayer, len(record.players))
			for playerID, archived := range record.players {
				seasonDTO.Players[playerID] = snapshotSeasonPlayer{
					Record:   archived.record,
					Sequence: archived.sequence,
				}
			}
		}
		seasons = append(seasons, seasonDTO)
	}

	participants := make([]string, 0, len(l.participants))
	for playerID := range l.participants {
		participants = append(participants, playerID)
	}
	sort.Strings(participants)

	stats := l.stats
	stats.Players = len(l.players)
	stats.Season = l.season
	stats.SeasonUpdates = l.updates
	stats.Sequence = l.sequence

	state := snapshotState{
		Version:             snapshotVersion,
		Config:              l.cfg,
		Season:              l.season,
		Sequence:            l.sequence,
		SeasonUpdates:       l.updates,
		NextRegistrationSeq: l.nextRegSeq,
		CurrentParticipants: participants,
		Players:             players,
		RetiredCurrent:      retiredCurrent,
		Seasons:             seasons,
		SealedOrder:         append([]uint64(nil), l.sealedOrder...),
		Retired:             append([]uint64(nil), l.retired...),
		Stats:               stats,
	}

	payload, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(payload)
	envelope := snapshotEnvelope{
		Format:   snapshotFormat,
		Version:  snapshotVersion,
		Checksum: hex.EncodeToString(sum[:]),
		State:    payload,
	}
	return json.Marshal(envelope)
}

func decodeSnapshot(data []byte) (*ScoreStreakLedger, error) {
	if len(data) == 0 {
		return nil, ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, ErrBadSnapshot
	}
	if envelope.Format != snapshotFormat || envelope.Version != snapshotVersion ||
		len(envelope.State) == 0 || len(envelope.Checksum) != 64 {
		return nil, ErrBadSnapshot
	}

	sum := sha256.Sum256(envelope.State)
	expectedChecksum := hex.EncodeToString(sum[:])
	if subtle.ConstantTimeCompare([]byte(envelope.Checksum), []byte(expectedChecksum)) != 1 {
		return nil, ErrBadSnapshot
	}

	var state snapshotState
	if err := json.Unmarshal(envelope.State, &state); err != nil {
		return nil, ErrBadSnapshot
	}
	return ledgerFromSnapshot(&state)
}

func ledgerFromSnapshot(state *snapshotState) (*ScoreStreakLedger, error) {
	if state == nil || state.Version != snapshotVersion || state.Season == 0 {
		return nil, ErrBadSnapshot
	}
	if err := validateStreakConfig(state.Config); err != nil {
		return nil, ErrBadSnapshot
	}

	ledger := &ScoreStreakLedger{
		cfg:          state.Config,
		season:       state.Season,
		sequence:     state.Sequence,
		updates:      state.SeasonUpdates,
		nextRegSeq:   state.NextRegistrationSeq,
		players:      make(map[string]*playerRecord, len(state.Players)),
		seasons:      make(map[uint64]*seasonRecord, len(state.Seasons)),
		participants: make(map[string]struct{}, len(state.CurrentParticipants)),
		sealedOrder:  append([]uint64(nil), state.SealedOrder...),
		retired:      append([]uint64(nil), state.Retired...),
		stats:        state.Stats,
	}

	for _, playerID := range state.CurrentParticipants {
		if !validPlayerID(playerID) {
			return nil, ErrBadSnapshot
		}
		ledger.participants[playerID] = struct{}{}
	}

	for _, dto := range state.Players {
		if !validPlayerID(dto.PlayerID) || dto.Season != state.Season {
			return nil, ErrBadSnapshot
		}
		if _, exists := ledger.players[dto.PlayerID]; exists {
			return nil, ErrBadSnapshot
		}
		player := &playerRecord{
			id:       dto.PlayerID,
			sequence: dto.Sequence,
			season:   dto.Season,
			streak:   dto.Streak,
			best:     dto.Best,
			score:    dto.Score,
			wins:     dto.Wins,
			losses:   dto.Losses,
			draws:    dto.Draws,
			updates:  dto.Updates,
		}
		ledger.players[dto.PlayerID] = player
		if player.updates > 0 {
			ledger.activeRecords = append(ledger.activeRecords, player)
		}
	}

	for _, dto := range state.RetiredCurrent {
		if dto.Record.Season != state.Season || !validPlayerID(dto.Record.PlayerID) || dto.Sequence == 0 {
			return nil, ErrBadSnapshot
		}
		ledger.retiredCurrent = append(ledger.retiredCurrent, &seasonPlayerRecord{
			record:   dto.Record,
			sequence: dto.Sequence,
		})
	}

	for _, dto := range state.Seasons {
		if dto.Stamp.Season == 0 {
			return nil, ErrBadSnapshot
		}
		record := &seasonRecord{stamp: dto.Stamp}
		if len(dto.Players) > 0 {
			record.players = make(map[string]*seasonPlayerRecord, len(dto.Players))
			for playerID, playerDTO := range dto.Players {
				if playerDTO.Record.PlayerID != playerID || playerDTO.Record.Season != dto.Stamp.Season {
					return nil, ErrBadSnapshot
				}
				record.players[playerID] = &seasonPlayerRecord{
					record:   playerDTO.Record,
					sequence: playerDTO.Sequence,
				}
			}
		}
		if _, exists := ledger.seasons[dto.Stamp.Season]; exists {
			return nil, ErrBadSnapshot
		}
		ledger.seasons[dto.Stamp.Season] = record
	}

	ledger.current = ledger.seasons[state.Season]
	if ledger.current == nil {
		return nil, ErrBadSnapshot
	}
	if err := ledger.verifyLocked(); err != nil {
		return nil, ErrBadSnapshot
	}
	return ledger, nil
}

func (l *ScoreStreakLedger) Restore(data []byte) error {
	candidate, err := decodeSnapshot(data)
	if err != nil {
		return err
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	l.cfg = candidate.cfg
	l.season = candidate.season
	l.sequence = candidate.sequence
	l.updates = candidate.updates
	l.nextRegSeq = candidate.nextRegSeq
	l.players = candidate.players
	l.seasons = candidate.seasons
	l.current = candidate.current
	l.activeRecords = candidate.activeRecords
	l.retiredCurrent = candidate.retiredCurrent
	l.participants = candidate.participants
	l.sealedOrder = candidate.sealedOrder
	l.retired = candidate.retired
	l.stats = candidate.stats
	l.stats.Restores++
	return nil
}

func normalizeStreakConfig(cfg Config) Config {
	if cfg.SeasonLength <= 0 {
		cfg.SeasonLength = DefaultSeasonLength
	}
	if cfg.SeasonLength < 2 {
		cfg.SeasonLength = 2
	}
	if cfg.SeasonLength > MaxSeasonLength {
		cfg.SeasonLength = MaxSeasonLength
	}
	if cfg.MaxPlayers <= 0 {
		cfg.MaxPlayers = DefaultMaxPlayers
	}
	if cfg.MaxPlayers > MaxPlayersLimit {
		cfg.MaxPlayers = MaxPlayersLimit
	}
	if cfg.MaxSeasons <= 0 {
		cfg.MaxSeasons = DefaultMaxSeasons
	}
	if cfg.MaxSeasons < 1 {
		cfg.MaxSeasons = 1
	}
	if cfg.MaxSeasons > MaxSeasonRetention {
		cfg.MaxSeasons = MaxSeasonRetention
	}
	if cfg.WinPoints <= 0 {
		cfg.WinPoints = DefaultWinPoints
	}
	if cfg.WinPoints > MaxWinPoints {
		cfg.WinPoints = MaxWinPoints
	}
	if cfg.StreakStep <= 0 {
		cfg.StreakStep = DefaultStreakStep
	}
	if cfg.StreakStep > MaxStreakStep {
		cfg.StreakStep = MaxStreakStep
	}
	if cfg.CompactBatch <= 0 {
		cfg.CompactBatch = DefaultStreakCompact
	}
	if cfg.CompactBatch > MaxStreakCompact {
		cfg.CompactBatch = MaxStreakCompact
	}
	return cfg
}

func validateStreakConfig(cfg Config) error {
	if cfg.SeasonLength < 2 || cfg.SeasonLength > MaxSeasonLength {
		return ErrBadConfig
	}
	if cfg.MaxPlayers < 1 || cfg.MaxPlayers > MaxPlayersLimit {
		return ErrBadConfig
	}
	if cfg.MaxSeasons < 1 || cfg.MaxSeasons > MaxSeasonRetention {
		return ErrBadConfig
	}
	if cfg.WinPoints < 1 || cfg.WinPoints > MaxWinPoints {
		return ErrBadConfig
	}
	if cfg.StreakStep < 1 || cfg.StreakStep > MaxStreakStep {
		return ErrBadConfig
	}
	if cfg.CompactBatch < 1 || cfg.CompactBatch > MaxStreakCompact {
		return ErrBadConfig
	}
	return nil
}
