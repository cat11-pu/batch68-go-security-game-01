package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
	"sort"
	"sync"
)

var (
	ErrInvalidAchievement = errors.New("achievement reward claim: invalid achievement id")
	ErrInvalidPlayer      = errors.New("achievement reward claim: invalid player id")
	ErrBadTier            = errors.New("achievement reward claim: malformed tier ladder")
	ErrAchievementExists  = errors.New("achievement reward claim: achievement already tracked")
	ErrAchievementUnknown = errors.New("achievement reward claim: achievement not tracked")
	ErrTierUnknown        = errors.New("achievement reward claim: tier not tracked")
	ErrTierLocked         = errors.New("achievement reward claim: progress has not reached tier")
	ErrAlreadyClaimed     = errors.New("achievement reward claim: reward already claimed")
	ErrClaimUnknown       = errors.New("achievement reward claim: reward not claimed")
	ErrPlayerUnknown      = errors.New("achievement reward claim: player not tracked")
	ErrInvalidDelta       = errors.New("achievement reward claim: progress delta must be positive")
	ErrEmptyBatch         = errors.New("achievement reward claim: empty batch")
	ErrDuplicateInBatch   = errors.New("achievement reward claim: duplicate item in batch")
	ErrCapacity           = errors.New("achievement reward claim: capacity exhausted")
	ErrBadConfig          = errors.New("achievement reward claim: invalid configuration")
	ErrBadSnapshot        = errors.New("achievement reward claim: malformed snapshot")
	ErrInconsistent       = errors.New("achievement reward claim: internal accounting inconsistent")
)

const (
	DefaultMaxAchievements = 5000
	MaxAchievementsLimit   = 200000
	DefaultMaxTiers        = 20
	MaxTiersLimit          = 64
	DefaultMaxClaims       = 50000
	MaxClaimsLimit         = 200000
	DefaultMaxPlayers      = 100000
	MaxPlayersLimit        = 200000
	DefaultCompactBatch    = 512
	MaxCompactBatch        = 65536
	MaxIDLength            = 64
)

type Config struct {
	MaxAchievements int
	MaxTiers        int
	MaxClaims       int
	MaxPlayers      int
	CompactBatch    int
}

type Stats struct {
	AchievementsAdded  uint64
	AchievementRejects uint64
	ProgressAdded      uint64
	ProgressRejects    uint64
	Claimed            uint64
	ClaimRejects       uint64
	Retires            uint64
	Compactions        uint64
	Restores           uint64
	Achievements       int
	Players            int
	Claims             int
	Generation         uint64
}

type TierSeed struct {
	Level     int
	Threshold int64
	Reward    int64
}

type AchievementSeed struct {
	AchievementID string
	Tiers         []TierSeed
}

type TierStamp struct {
	AchievementID string
	Level         int
	Threshold     int64
	Reward        int64
	Claims        int
}

type AchievementStamp struct {
	AchievementID string
	Tiers         int
	Claimed       int
	Players       int
}

type ProgressStamp struct {
	PlayerID      string
	AchievementID string
	Progress      int64
	Reached       int
	Claimed       int
	Claimable     int
}

type ClaimSeed struct {
	PlayerID      string
	AchievementID string
	Level         int
}

type ClaimResult struct {
	PlayerID      string
	AchievementID string
	Level         int
	Reward        int64
	Progress      int64
	ClaimOrder    uint64
	Claims        int
	Generation    uint64
}

type BatchClaim struct {
	Claimed    int
	Reward     int64
	Generation uint64
}

type BatchAchievement struct {
	Added int
}

type ClaimRecord struct {
	PlayerID      string
	AchievementID string
	Level         int
	Reward        int64
	Order         uint64
}

type PlayerStamp struct {
	PlayerID     string
	Achievements int
	Claims       int
	Reward       int64
}

type CompactResult struct {
	Freed        int
	Remaining    int
	Achievements int
}

type IndexStamp struct {
	Generation   uint64
	Achievements int
	Players      int
	Claims       int
}

type playerAchievementKey struct {
	playerID      string
	achievementID string
}

type claimKey struct {
	playerID      string
	achievementID string
	level         int
}

type tierRecord struct {
	level     int
	threshold int64
	reward    int64
	claims    int
}

type achievementRecord struct {
	achievementID string
	tiers         []tierRecord
	claimed       int
	playerCount   int
	retired       bool
}

type progressRecord struct {
	progress    int64
	reached     int
	claimedMask uint64
}

type claimRecord struct {
	playerID      string
	achievementID string
	level         int
	reward        int64
	order         uint64
}

type playerRecord struct {
	playerID     string
	achievements int
	claims       int
	rewardTotal  int64
}

type AchievementRewardLedger struct {
	mu                     sync.Mutex
	cfg                    Config
	generation             uint64
	claimOrder             uint64
	achievements           map[string]*achievementRecord
	activeAchievementCount int
	players                map[string]*playerRecord
	progress               map[playerAchievementKey]*progressRecord
	claims                 map[claimKey]claimRecord
	claimHistory           []ClaimRecord
	retired                []*achievementRecord
	stats                  Stats
}

func NewAchievementRewardLedger(cfg Config) *AchievementRewardLedger {
	cfg = normalizeAchievementConfig(cfg)
	return &AchievementRewardLedger{
		cfg:          cfg,
		generation:   1,
		achievements: make(map[string]*achievementRecord),
		players:      make(map[string]*playerRecord),
		progress:     make(map[playerAchievementKey]*progressRecord),
		claims:       make(map[claimKey]claimRecord),
	}
}

func (x *AchievementRewardLedger) Config() Config {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.cfg
}

func (x *AchievementRewardLedger) Configure(cfg Config) error {
	if err := validateAchievementConfig(cfg); err != nil {
		return err
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	x.cfg = cfg
	x.trimHistoryLocked()
	return nil
}

func (x *AchievementRewardLedger) Generation() uint64 {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.generation
}

func validLedgerID(id string) bool {
	if len(id) == 0 || len(id) > MaxIDLength {
		return false
	}
	for i := 0; i < len(id); i++ {
		switch c := id[i]; {
		case c >= 'a' && c <= 'z':
		case c >= '0' && c <= '9':
		case c == '-' || c == '_':
		default:
			return false
		}
	}
	return true
}

func validateTierRecords(tiers []tierRecord) error {
	if len(tiers) == 0 {
		return ErrBadTier
	}
	for i, tier := range tiers {
		if tier.level != i+1 || tier.reward <= 0 {
			return ErrBadTier
		}
		if i > 0 && tier.threshold <= tiers[i-1].threshold {
			return ErrBadTier
		}
	}
	return nil
}

func validateTierSeed(seed AchievementSeed, maxTiers int) ([]tierRecord, error) {
	if !validLedgerID(seed.AchievementID) {
		return nil, ErrInvalidAchievement
	}
	if len(seed.Tiers) == 0 || len(seed.Tiers) > maxTiers {
		return nil, ErrBadTier
	}
	tiers := make([]tierRecord, len(seed.Tiers))
	for i, tier := range seed.Tiers {
		tiers[i] = tierRecord{level: tier.Level, threshold: tier.Threshold, reward: tier.Reward}
	}
	if err := validateTierRecords(tiers); err != nil {
		return nil, err
	}
	return tiers, nil
}

func (x *AchievementRewardLedger) activeCountLocked() int {
	return x.activeAchievementCount
}

func (x *AchievementRewardLedger) activeAchievementLocked(id string) (*achievementRecord, error) {
	achievement := x.achievements[id]
	if achievement == nil || achievement.retired {
		return nil, ErrAchievementUnknown
	}
	return achievement, nil
}

func achievementStampLocked(achievement *achievementRecord) AchievementStamp {
	return AchievementStamp{
		AchievementID: achievement.achievementID,
		Tiers:         len(achievement.tiers),
		Claimed:       achievement.claimed,
		Players:       achievement.playerCount,
	}
}

func progressStampLocked(playerID, achievementID string, reached, claimedCount int, progress int64) ProgressStamp {
	claimable := reached - claimedCount
	if claimable < 0 {
		claimable = 0
	}
	return ProgressStamp{
		PlayerID:      playerID,
		AchievementID: achievementID,
		Progress:      progress,
		Reached:       reached,
		Claimed:       claimedCount,
		Claimable:     claimable,
	}
}

func resolveReachedLevel(tiers []tierRecord, progress int64) int {
	return sort.Search(len(tiers), func(i int) bool {
		return tiers[i].threshold > progress
	})
}

func (x *AchievementRewardLedger) AddAchievement(seed AchievementSeed) (AchievementStamp, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	stamp, err := x.addAchievementLocked(seed)
	if err != nil {
		x.stats.AchievementRejects++
		return AchievementStamp{}, err
	}
	return stamp, nil
}

func (x *AchievementRewardLedger) addAchievementLocked(seed AchievementSeed) (AchievementStamp, error) {
	tiers, err := validateTierSeed(seed, x.cfg.MaxTiers)
	if err != nil {
		return AchievementStamp{}, err
	}
	if _, exists := x.achievements[seed.AchievementID]; exists {
		return AchievementStamp{}, ErrAchievementExists
	}
	if x.activeCountLocked() >= x.cfg.MaxAchievements {
		return AchievementStamp{}, ErrCapacity
	}
	achievement := &achievementRecord{achievementID: seed.AchievementID, tiers: tiers}
	x.achievements[achievement.achievementID] = achievement
	x.activeAchievementCount++
	x.stats.AchievementsAdded++
	return achievementStampLocked(achievement), nil
}

func (x *AchievementRewardLedger) AddAchievementBatch(seeds []AchievementSeed) (BatchAchievement, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if len(seeds) == 0 {
		return BatchAchievement{}, ErrEmptyBatch
	}

	type preparedAchievement struct {
		id    string
		tiers []tierRecord
	}
	prepared := make([]preparedAchievement, 0, len(seeds))
	seen := make(map[string]struct{}, len(seeds))
	for _, seed := range seeds {
		tiers, err := validateTierSeed(seed, x.cfg.MaxTiers)
		if err != nil {
			return BatchAchievement{}, err
		}
		if _, duplicate := seen[seed.AchievementID]; duplicate {
			return BatchAchievement{}, ErrDuplicateInBatch
		}
		seen[seed.AchievementID] = struct{}{}
		if _, exists := x.achievements[seed.AchievementID]; exists {
			return BatchAchievement{}, ErrAchievementExists
		}
		prepared = append(prepared, preparedAchievement{id: seed.AchievementID, tiers: tiers})
	}
	if x.activeCountLocked()+len(prepared) > x.cfg.MaxAchievements {
		return BatchAchievement{}, ErrCapacity
	}
	for _, item := range prepared {
		x.achievements[item.id] = &achievementRecord{achievementID: item.id, tiers: item.tiers}
		x.stats.AchievementsAdded++
	}
	x.activeAchievementCount += len(prepared)
	return BatchAchievement{Added: len(prepared)}, nil
}

func (x *AchievementRewardLedger) Status(achievementID string) (AchievementStamp, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if !validLedgerID(achievementID) {
		return AchievementStamp{}, ErrInvalidAchievement
	}
	achievement, err := x.activeAchievementLocked(achievementID)
	if err != nil {
		return AchievementStamp{}, err
	}
	return achievementStampLocked(achievement), nil
}

func (x *AchievementRewardLedger) TierAt(achievementID string, level int) (TierStamp, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if !validLedgerID(achievementID) {
		return TierStamp{}, ErrInvalidAchievement
	}
	achievement, err := x.activeAchievementLocked(achievementID)
	if err != nil {
		return TierStamp{}, err
	}
	if level < 1 || level > len(achievement.tiers) {
		return TierStamp{}, ErrTierUnknown
	}
	tier := achievement.tiers[level-1]
	return TierStamp{
		AchievementID: achievement.achievementID, Level: tier.level,
		Threshold: tier.threshold, Reward: tier.reward, Claims: tier.claims,
	}, nil
}

func (x *AchievementRewardLedger) TiersOf(achievementID string, limit int) ([]TierStamp, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if !validLedgerID(achievementID) {
		return []TierStamp{}, ErrInvalidAchievement
	}
	achievement, err := x.activeAchievementLocked(achievementID)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		return []TierStamp{}, nil
	}
	count := min(limit, len(achievement.tiers))
	tiers := make([]TierStamp, 0, count)
	for i := 0; i < count; i++ {
		tier := achievement.tiers[i]
		tiers = append(tiers, TierStamp{
			AchievementID: achievement.achievementID, Level: tier.level,
			Threshold: tier.threshold, Reward: tier.reward, Claims: tier.claims,
		})
	}
	return tiers, nil
}

func (x *AchievementRewardLedger) AddProgress(playerID, achievementID string, delta int64) (ProgressStamp, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	stamp, err := x.addProgressLocked(playerID, achievementID, delta)
	if err != nil {
		x.stats.ProgressRejects++
		return ProgressStamp{}, err
	}
	return stamp, nil
}

func (x *AchievementRewardLedger) addProgressLocked(playerID, achievementID string, delta int64) (ProgressStamp, error) {
	if !validLedgerID(playerID) {
		return ProgressStamp{}, ErrInvalidPlayer
	}
	if !validLedgerID(achievementID) {
		return ProgressStamp{}, ErrInvalidAchievement
	}
	achievement, err := x.activeAchievementLocked(achievementID)
	if err != nil {
		return ProgressStamp{}, err
	}
	if delta <= 0 {
		return ProgressStamp{}, ErrInvalidDelta
	}
	player := x.players[playerID]
	if player == nil {
		if len(x.players) >= x.cfg.MaxPlayers {
			return ProgressStamp{}, ErrCapacity
		}
		player = &playerRecord{playerID: playerID}
		x.players[playerID] = player
	}
	key := playerAchievementKey{playerID: playerID, achievementID: achievementID}
	state := x.progress[key]
	if state == nil {
		state = &progressRecord{}
		x.progress[key] = state
		player.achievements++
	}
	if delta > math.MaxInt64-state.progress {
		return ProgressStamp{}, ErrInvalidDelta
	}
	state.progress += delta
	state.reached = resolveReachedLevel(achievement.tiers, state.progress)
	x.stats.ProgressAdded++
	return progressStampLocked(playerID, achievementID, state.reached, bits.OnesCount64(state.claimedMask), state.progress), nil
}

func (x *AchievementRewardLedger) ProgressOf(playerID, achievementID string) (ProgressStamp, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if !validLedgerID(playerID) {
		return ProgressStamp{}, ErrInvalidPlayer
	}
	if !validLedgerID(achievementID) {
		return ProgressStamp{}, ErrInvalidAchievement
	}
	if _, err := x.activeAchievementLocked(achievementID); err != nil {
		return ProgressStamp{}, err
	}
	if x.players[playerID] == nil {
		return ProgressStamp{}, ErrPlayerUnknown
	}
	state := x.progress[playerAchievementKey{playerID: playerID, achievementID: achievementID}]
	if state == nil {
		return progressStampLocked(playerID, achievementID, 0, 0, 0), nil
	}
	return progressStampLocked(playerID, achievementID, state.reached, bits.OnesCount64(state.claimedMask), state.progress), nil
}

func (x *AchievementRewardLedger) ClaimableTiers(playerID, achievementID string, limit int) ([]TierStamp, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if !validLedgerID(playerID) {
		return []TierStamp{}, ErrInvalidPlayer
	}
	if !validLedgerID(achievementID) {
		return []TierStamp{}, ErrInvalidAchievement
	}
	achievement, err := x.activeAchievementLocked(achievementID)
	if err != nil {
		return nil, err
	}
	if x.players[playerID] == nil {
		return nil, ErrPlayerUnknown
	}
	if limit <= 0 {
		return []TierStamp{}, nil
	}

	var reached int
	var claimedMask uint64
	if state := x.progress[playerAchievementKey{playerID: playerID, achievementID: achievementID}]; state != nil {
		reached = state.reached
		claimedMask = state.claimedMask
	}
	reached = min(reached, len(achievement.tiers))
	var reachedMask uint64
	if reached >= MaxTiersLimit {
		reachedMask = math.MaxUint64
	} else {
		reachedMask = uint64(1)<<uint(reached) - 1
	}
	candidateMask := reachedMask &^ claimedMask
	tiers := make([]TierStamp, 0, min(limit, reached))
	for candidateMask != 0 && len(tiers) < limit {
		lowBit := candidateMask &^ (candidateMask - 1)
		level := bits.TrailingZeros64(lowBit) + 1
		if level > len(achievement.tiers) {
			break
		}
		tier := achievement.tiers[level-1]
		tiers = append(tiers, TierStamp{
			AchievementID: achievement.achievementID, Level: tier.level,
			Threshold: tier.threshold, Reward: tier.reward, Claims: tier.claims,
		})
		candidateMask &^= lowBit
	}
	return tiers, nil
}

type claimDecision struct {
	key         claimKey
	paKey       playerAchievementKey
	achievement *achievementRecord
	tier        *tierRecord
	player      *playerRecord
	state       *progressRecord
	progress    int64
}

func (x *AchievementRewardLedger) resolveClaimLocked(playerID, achievementID string, level int) (claimDecision, error) {
	if !validLedgerID(playerID) {
		return claimDecision{}, ErrInvalidPlayer
	}
	if !validLedgerID(achievementID) {
		return claimDecision{}, ErrInvalidAchievement
	}
	achievement, err := x.activeAchievementLocked(achievementID)
	if err != nil {
		return claimDecision{}, err
	}
	if level < 1 || level > len(achievement.tiers) {
		return claimDecision{}, ErrTierUnknown
	}
	player := x.players[playerID]
	if player == nil {
		return claimDecision{}, ErrPlayerUnknown
	}
	key := claimKey{playerID: playerID, achievementID: achievementID, level: level}
	if _, claimed := x.claims[key]; claimed {
		return claimDecision{}, ErrAlreadyClaimed
	}
	paKey := playerAchievementKey{playerID: playerID, achievementID: achievementID}
	state := x.progress[paKey]
	progress := int64(0)
	if state != nil {
		progress = state.progress
	}
	tier := &achievement.tiers[level-1]
	if progress < tier.threshold {
		return claimDecision{}, ErrTierLocked
	}
	if len(x.claims) >= x.cfg.MaxClaims {
		return claimDecision{}, ErrCapacity
	}
	return claimDecision{
		key: key, paKey: paKey, achievement: achievement, tier: tier,
		player: player, state: state, progress: progress,
	}, nil
}

func (x *AchievementRewardLedger) applyClaimLocked(decision claimDecision) ClaimResult {
	x.claimOrder++
	order := x.claimOrder
	x.claims[decision.key] = claimRecord{
		playerID: decision.key.playerID, achievementID: decision.key.achievementID,
		level: decision.key.level, reward: decision.tier.reward, order: order,
	}
	state := decision.state
	if state == nil {
		state = &progressRecord{progress: decision.progress, reached: decision.key.level}
		x.progress[decision.paKey] = state
	}
	bit := uint64(1) << uint(decision.key.level-1)
	if state.claimedMask&bit == 0 {
		if state.claimedMask == 0 {
			decision.achievement.playerCount++
		}
		state.claimedMask |= bit
	}
	decision.tier.claims++
	decision.achievement.claimed++
	decision.player.claims++
	decision.player.rewardTotal += decision.tier.reward
	x.appendHistoryLocked(ClaimRecord{
		PlayerID: decision.key.playerID, AchievementID: decision.key.achievementID,
		Level: decision.key.level, Reward: decision.tier.reward, Order: order,
	})
	x.stats.Claimed++
	return ClaimResult{
		PlayerID: decision.key.playerID, AchievementID: decision.key.achievementID,
		Level: decision.key.level, Reward: decision.tier.reward, Progress: state.progress,
		ClaimOrder: order, Claims: decision.player.claims, Generation: x.generation,
	}
}

func (x *AchievementRewardLedger) ClaimReward(playerID, achievementID string, level int) (ClaimResult, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	decision, err := x.resolveClaimLocked(playerID, achievementID, level)
	if err != nil {
		x.stats.ClaimRejects++
		return ClaimResult{}, err
	}
	return x.applyClaimLocked(decision), nil
}

func (x *AchievementRewardLedger) ClaimRewardBatch(seeds []ClaimSeed) (BatchClaim, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if len(seeds) == 0 {
		return BatchClaim{}, ErrEmptyBatch
	}
	decisions := make([]claimDecision, 0, len(seeds))
	seen := make(map[claimKey]struct{}, len(seeds))
	for _, seed := range seeds {
		decision, err := x.resolveClaimLocked(seed.PlayerID, seed.AchievementID, seed.Level)
		if err != nil {
			return BatchClaim{}, err
		}
		if _, duplicate := seen[decision.key]; duplicate {
			return BatchClaim{}, ErrDuplicateInBatch
		}
		seen[decision.key] = struct{}{}
		decisions = append(decisions, decision)
	}
	if len(x.claims)+len(decisions) > x.cfg.MaxClaims {
		return BatchClaim{}, ErrCapacity
	}
	result := BatchClaim{Claimed: len(decisions), Generation: x.generation}
	for _, decision := range decisions {
		claim := x.applyClaimLocked(decision)
		result.Reward += claim.Reward
	}
	return result, nil
}

func (x *AchievementRewardLedger) ClaimOf(playerID, achievementID string, level int) (ClaimRecord, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if !validLedgerID(playerID) {
		return ClaimRecord{}, ErrInvalidPlayer
	}
	if !validLedgerID(achievementID) {
		return ClaimRecord{}, ErrInvalidAchievement
	}
	achievement := x.achievements[achievementID]
	if achievement == nil || achievement.retired {
		return ClaimRecord{}, ErrAchievementUnknown
	}
	record, ok := x.claims[claimKey{playerID: playerID, achievementID: achievementID, level: level}]
	if !ok {
		return ClaimRecord{}, ErrClaimUnknown
	}
	return ClaimRecord{
		PlayerID: record.playerID, AchievementID: record.achievementID,
		Level: record.level, Reward: record.reward, Order: record.order,
	}, nil
}

func (x *AchievementRewardLedger) appendHistoryLocked(record ClaimRecord) {
	x.claimHistory = append(x.claimHistory, record)
	x.trimHistoryLocked()
}

func (x *AchievementRewardLedger) trimHistoryLocked() {
	maxRecords := x.cfg.MaxClaims
	if maxRecords <= 0 {
		maxRecords = DefaultMaxClaims
	}
	if len(x.claimHistory) <= maxRecords {
		return
	}
	trimmed := make([]ClaimRecord, maxRecords)
	copy(trimmed, x.claimHistory[len(x.claimHistory)-maxRecords:])
	x.claimHistory = trimmed
}

func (x *AchievementRewardLedger) RecentClaims(limit int) ([]ClaimRecord, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if limit <= 0 || len(x.claimHistory) == 0 {
		return []ClaimRecord{}, nil
	}
	count := min(limit, len(x.claimHistory))
	records := make([]ClaimRecord, 0, count)
	for i := len(x.claimHistory) - 1; i >= 0 && len(records) < count; i-- {
		records = append(records, x.claimHistory[i])
	}
	return records, nil
}

func (x *AchievementRewardLedger) PlayerReport(playerID string) (PlayerStamp, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if !validLedgerID(playerID) {
		return PlayerStamp{}, ErrInvalidPlayer
	}
	player := x.players[playerID]
	if player == nil {
		return PlayerStamp{}, ErrPlayerUnknown
	}
	return PlayerStamp{
		PlayerID: player.playerID, Achievements: player.achievements,
		Claims: player.claims, Reward: player.rewardTotal,
	}, nil
}

func (x *AchievementRewardLedger) RetireAchievement(achievementID string) (AchievementStamp, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if !validLedgerID(achievementID) {
		return AchievementStamp{}, ErrInvalidAchievement
	}
	achievement := x.achievements[achievementID]
	if achievement == nil || achievement.retired {
		return AchievementStamp{}, ErrAchievementUnknown
	}
	achievement.retired = true
	x.retired = append(x.retired, achievement)
	x.activeAchievementCount--
	x.stats.Retires++
	return achievementStampLocked(achievement), nil
}

func (x *AchievementRewardLedger) RotateIndex() (IndexStamp, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.generation++
	return x.indexStampLocked(), nil
}

func (x *AchievementRewardLedger) indexStampLocked() IndexStamp {
	return IndexStamp{
		Generation:   x.generation,
		Achievements: x.activeCountLocked(),
		Players:      len(x.players),
		Claims:       len(x.claims),
	}
}

func (x *AchievementRewardLedger) Compact() (CompactResult, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	freed := min(x.cfg.CompactBatch, len(x.retired))
	for i := 0; i < freed; i++ {
		shell := x.retired[i]
		delete(x.achievements, shell.achievementID)
		x.retired[i] = nil
	}
	x.retired = x.retired[freed:]
	if len(x.retired) == 0 {
		x.retired = nil
	}
	x.stats.Compactions++
	return CompactResult{Freed: freed, Remaining: len(x.retired), Achievements: x.activeCountLocked()}, nil
}

func (x *AchievementRewardLedger) Capacity() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.cfg.MaxAchievements
}

func (x *AchievementRewardLedger) AchievementCount() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.activeCountLocked()
}

func (x *AchievementRewardLedger) PlayerCount() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return len(x.players)
}

func (x *AchievementRewardLedger) ClaimCount() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return len(x.claims)
}

func (x *AchievementRewardLedger) Stats() Stats {
	x.mu.Lock()
	defer x.mu.Unlock()
	stats := x.stats
	stats.Generation = x.generation
	stats.Achievements = x.activeCountLocked()
	stats.Players = len(x.players)
	stats.Claims = len(x.claims)
	return stats
}

func inconsistent(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInconsistent, fmt.Sprintf(format, args...))
}

func (x *AchievementRewardLedger) Verify() error {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.verifyLocked()
}

func (x *AchievementRewardLedger) verifyLocked() error {
	if err := validateAchievementConfig(x.cfg); err != nil {
		return inconsistent("invalid effective config")
	}
	if x.generation == 0 {
		return inconsistent("generation must start at one")
	}
	activeCatalogCount := 0
	for _, achievement := range x.achievements {
		if achievement != nil && !achievement.retired {
			activeCatalogCount++
		}
	}
	if x.activeAchievementCount != activeCatalogCount {
		return inconsistent("active achievement gauge mismatch")
	}
	if x.claimOrder != uint64(len(x.claims)) {
		return inconsistent("claim order %d does not match %d claims", x.claimOrder, len(x.claims))
	}

	orderSeen := make(map[uint64]struct{}, len(x.claims))
	playerClaims := make(map[string]int)
	playerRewards := make(map[string]int64)
	achievementClaims := make(map[string]int)
	achievementPlayers := make(map[string]map[string]struct{})
	tierClaims := make(map[string]map[int]int)

	for key, record := range x.claims {
		if record.playerID != key.playerID || record.achievementID != key.achievementID || record.level != key.level {
			return inconsistent("claim map key/record mismatch")
		}
		if record.order == 0 || record.order > x.claimOrder {
			return inconsistent("claim order out of range")
		}
		if _, duplicate := orderSeen[record.order]; duplicate {
			return inconsistent("duplicate claim order %d", record.order)
		}
		orderSeen[record.order] = struct{}{}
		if x.players[key.playerID] == nil {
			return inconsistent("claim for unknown player %q", key.playerID)
		}
		playerClaims[key.playerID]++
		playerRewards[key.playerID] += record.reward
		achievementClaims[key.achievementID]++
		if achievementPlayers[key.achievementID] == nil {
			achievementPlayers[key.achievementID] = make(map[string]struct{})
		}
		achievementPlayers[key.achievementID][key.playerID] = struct{}{}
		if tierClaims[key.achievementID] == nil {
			tierClaims[key.achievementID] = make(map[int]int)
		}
		tierClaims[key.achievementID][key.level]++
		if achievement, ok := x.achievements[key.achievementID]; ok {
			if key.level < 1 || key.level > len(achievement.tiers) {
				return inconsistent("claim references unknown tier")
			}
			if achievement.tiers[key.level-1].reward != record.reward {
				return inconsistent("claim reward does not match tier reward")
			}
		}
	}

	for playerID, player := range x.players {
		if player == nil || player.playerID != playerID {
			return inconsistent("player map key/record mismatch")
		}
		if player.claims != playerClaims[playerID] {
			return inconsistent("player claim count mismatch for %q", playerID)
		}
		if player.rewardTotal != playerRewards[playerID] {
			return inconsistent("player reward total mismatch for %q", playerID)
		}
	}

	progressPlayers := make(map[string]int)
	for key, state := range x.progress {
		if state == nil {
			return inconsistent("nil progress state")
		}
		if x.players[key.playerID] == nil {
			return inconsistent("progress for unknown player %q", key.playerID)
		}
		progressPlayers[key.playerID]++
		achievement, exists := x.achievements[key.achievementID]
		if !exists {
			continue
		}
		if state.reached < 0 || state.reached > len(achievement.tiers) {
			return inconsistent("reached tier out of range")
		}
		if state.reached > 0 && state.progress < achievement.tiers[state.reached-1].threshold {
			return inconsistent("reached frontier below its threshold")
		}
		if state.reached < len(achievement.tiers) && state.progress >= achievement.tiers[state.reached].threshold {
			return inconsistent("reached frontier skipped a tier")
		}
		expectedMask := uint64(0)
		for level := 1; level <= len(achievement.tiers); level++ {
			if _, claimed := x.claims[claimKey{playerID: key.playerID, achievementID: key.achievementID, level: level}]; claimed {
				expectedMask |= uint64(1) << uint(level-1)
			}
		}
		if state.claimedMask != expectedMask {
			return inconsistent("claimed mask mismatch for %q/%q", key.playerID, key.achievementID)
		}
	}
	for playerID, player := range x.players {
		if player.achievements != progressPlayers[playerID] {
			return inconsistent("player achievement index mismatch for %q", playerID)
		}
	}

	for achievementID, achievement := range x.achievements {
		if achievement == nil || achievement.achievementID != achievementID {
			return inconsistent("achievement map key/record mismatch")
		}
		if err := validateTierRecords(achievement.tiers); err != nil {
			return inconsistent("invalid tier ladder in catalog")
		}
		if achievement.claimed != achievementClaims[achievementID] {
			return inconsistent("achievement claim count mismatch for %q", achievementID)
		}
		if achievement.playerCount != len(achievementPlayers[achievementID]) {
			return inconsistent("achievement player count mismatch for %q", achievementID)
		}
		for i, tier := range achievement.tiers {
			if tier.level != i+1 {
				return inconsistent("tier level order mismatch")
			}
			if tier.claims != tierClaims[achievementID][tier.level] {
				return inconsistent("tier claim count mismatch for %q/%d", achievementID, tier.level)
			}
		}
	}

	retiredOccurrences := make(map[string]int)
	for _, shell := range x.retired {
		if shell == nil {
			return inconsistent("nil retired shell")
		}
		achievement := x.achievements[shell.achievementID]
		if achievement != shell || !shell.retired {
			return inconsistent("retired queue points outside retired catalog")
		}
		retiredOccurrences[shell.achievementID]++
	}
	for achievementID, achievement := range x.achievements {
		count := retiredOccurrences[achievementID]
		if achievement.retired && count != 1 {
			return inconsistent("retired queue membership mismatch for %q", achievementID)
		}
		if !achievement.retired && count != 0 {
			return inconsistent("active achievement in retired queue")
		}
	}
	for _, historyRecord := range x.claimHistory {
		record, ok := x.claims[claimKey{
			playerID: historyRecord.PlayerID, achievementID: historyRecord.AchievementID, level: historyRecord.Level,
		}]
		if !ok || record.order != historyRecord.Order || record.reward != historyRecord.Reward {
			return inconsistent("history record does not match claim ledger")
		}
	}
	if x.stats.Claimed != x.claimOrder {
		return inconsistent("claimed counter does not match claim order")
	}
	return nil
}

const (
	snapshotMagic   = "gsb/batch68-go-game-achievement-reward-claim/snapshot"
	snapshotVersion = 1
)

type snapshotEnvelope struct {
	Magic    string          `json:"magic"`
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	Payload  json.RawMessage `json:"payload"`
}

type snapshotTier struct {
	Level     int   `json:"level"`
	Threshold int64 `json:"threshold"`
	Reward    int64 `json:"reward"`
	Claims    int   `json:"claims"`
}

type snapshotAchievement struct {
	ID          string         `json:"id"`
	Tiers       []snapshotTier `json:"tiers"`
	Claimed     int            `json:"claimed"`
	PlayerCount int            `json:"player_count"`
	Retired     bool           `json:"retired"`
}

type snapshotPlayer struct {
	ID           string `json:"id"`
	Achievements int    `json:"achievements"`
	Claims       int    `json:"claims"`
	Reward       int64  `json:"reward"`
}

type snapshotProgress struct {
	PlayerID      string `json:"player_id"`
	AchievementID string `json:"achievement_id"`
	Progress      int64  `json:"progress"`
	Reached       int    `json:"reached"`
	ClaimedMask   uint64 `json:"claimed_mask"`
}

type snapshotData struct {
	Version      int                   `json:"version"`
	Config       Config                `json:"config"`
	Generation   uint64                `json:"generation"`
	ClaimOrder   uint64                `json:"claim_order"`
	Stats        Stats                 `json:"stats"`
	Achievements []snapshotAchievement `json:"achievements"`
	RetiredOrder []string              `json:"retired_order"`
	Players      []snapshotPlayer      `json:"players"`
	Progress     []snapshotProgress    `json:"progress"`
	Claims       []ClaimRecord         `json:"claims"`
	History      []ClaimRecord         `json:"history"`
}

func (x *AchievementRewardLedger) Snapshot() ([]byte, error) {
	x.mu.Lock()
	defer x.mu.Unlock()

	achievementIDs := make([]string, 0, len(x.achievements))
	for id := range x.achievements {
		achievementIDs = append(achievementIDs, id)
	}
	sort.Strings(achievementIDs)
	achievements := make([]snapshotAchievement, 0, len(achievementIDs))
	for _, id := range achievementIDs {
		achievement := x.achievements[id]
		tiers := make([]snapshotTier, 0, len(achievement.tiers))
		for _, tier := range achievement.tiers {
			tiers = append(tiers, snapshotTier{
				Level: tier.level, Threshold: tier.threshold, Reward: tier.reward, Claims: tier.claims,
			})
		}
		achievements = append(achievements, snapshotAchievement{
			ID: achievement.achievementID, Tiers: tiers, Claimed: achievement.claimed,
			PlayerCount: achievement.playerCount, Retired: achievement.retired,
		})
	}

	retiredOrder := make([]string, 0, len(x.retired))
	for _, shell := range x.retired {
		retiredOrder = append(retiredOrder, shell.achievementID)
	}

	playerIDs := make([]string, 0, len(x.players))
	for id := range x.players {
		playerIDs = append(playerIDs, id)
	}
	sort.Strings(playerIDs)
	players := make([]snapshotPlayer, 0, len(playerIDs))
	for _, id := range playerIDs {
		player := x.players[id]
		players = append(players, snapshotPlayer{
			ID: player.playerID, Achievements: player.achievements,
			Claims: player.claims, Reward: player.rewardTotal,
		})
	}

	progressKeys := make([]playerAchievementKey, 0, len(x.progress))
	for key := range x.progress {
		progressKeys = append(progressKeys, key)
	}
	sort.Slice(progressKeys, func(i, j int) bool {
		if progressKeys[i].playerID != progressKeys[j].playerID {
			return progressKeys[i].playerID < progressKeys[j].playerID
		}
		return progressKeys[i].achievementID < progressKeys[j].achievementID
	})
	progress := make([]snapshotProgress, 0, len(progressKeys))
	for _, key := range progressKeys {
		state := x.progress[key]
		progress = append(progress, snapshotProgress{
			PlayerID: key.playerID, AchievementID: key.achievementID, Progress: state.progress,
			Reached: state.reached, ClaimedMask: state.claimedMask,
		})
	}

	claims := make([]ClaimRecord, 0, len(x.claims))
	for _, record := range x.claims {
		claims = append(claims, ClaimRecord{
			PlayerID: record.playerID, AchievementID: record.achievementID, Level: record.level,
			Reward: record.reward, Order: record.order,
		})
	}
	sort.Slice(claims, func(i, j int) bool { return claims[i].Order < claims[j].Order })

	stats := x.stats
	stats.Generation = x.generation
	stats.Achievements = x.activeCountLocked()
	stats.Players = len(x.players)
	stats.Claims = len(x.claims)
	data := snapshotData{
		Version: snapshotVersion, Config: x.cfg, Generation: x.generation, ClaimOrder: x.claimOrder,
		Stats: stats, Achievements: achievements, RetiredOrder: retiredOrder, Players: players,
		Progress: progress, Claims: claims, History: append([]ClaimRecord(nil), x.claimHistory...),
	}
	payload, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	checksum := sha256.Sum256(payload)
	envelope := snapshotEnvelope{
		Magic: snapshotMagic, Version: snapshotVersion,
		Checksum: hex.EncodeToString(checksum[:]), Payload: payload,
	}
	return json.Marshal(envelope)
}

func decodeAchievementSnapshot(data []byte) (*AchievementRewardLedger, error) {
	bad := func(format string, args ...any) error {
		return fmt.Errorf("%w: %s", ErrBadSnapshot, fmt.Sprintf(format, args...))
	}
	if len(data) == 0 {
		return nil, bad("empty snapshot")
	}
	var envelope snapshotEnvelope
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&envelope); err != nil {
		return nil, bad("envelope decode: %v", err)
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, bad("trailing data after envelope")
	}
	if envelope.Magic != snapshotMagic || envelope.Version != snapshotVersion {
		return nil, bad("unknown snapshot magic or version")
	}
	checksum := sha256.Sum256(envelope.Payload)
	if hex.EncodeToString(checksum[:]) != envelope.Checksum {
		return nil, bad("checksum mismatch")
	}

	var payload snapshotData
	payloadDecoder := json.NewDecoder(bytes.NewReader(envelope.Payload))
	payloadDecoder.DisallowUnknownFields()
	if err := payloadDecoder.Decode(&payload); err != nil {
		return nil, bad("payload decode: %v", err)
	}
	if err := payloadDecoder.Decode(&trailing); err != io.EOF {
		return nil, bad("trailing data after payload")
	}
	if payload.Version != snapshotVersion {
		return nil, bad("unknown payload version")
	}
	if err := validateAchievementConfig(payload.Config); err != nil {
		return nil, bad("invalid config: %v", err)
	}
	if payload.Generation == 0 {
		return nil, bad("invalid generation")
	}

	ledger := &AchievementRewardLedger{
		cfg: payload.Config, generation: payload.Generation, claimOrder: payload.ClaimOrder,
		stats: payload.Stats, achievements: make(map[string]*achievementRecord, len(payload.Achievements)),
		players:  make(map[string]*playerRecord, len(payload.Players)),
		progress: make(map[playerAchievementKey]*progressRecord, len(payload.Progress)),
		claims:   make(map[claimKey]claimRecord, len(payload.Claims)),
	}
	for _, item := range payload.Achievements {
		if !validLedgerID(item.ID) {
			return nil, bad("invalid achievement id")
		}
		tiers := make([]tierRecord, len(item.Tiers))
		for i, tier := range item.Tiers {
			tiers[i] = tierRecord{level: tier.Level, threshold: tier.Threshold, reward: tier.Reward, claims: tier.Claims}
		}
		if err := validateTierRecords(tiers); err != nil {
			return nil, bad("invalid tier ladder")
		}
		ledger.achievements[item.ID] = &achievementRecord{
			achievementID: item.ID, tiers: tiers, claimed: item.Claimed,
			playerCount: item.PlayerCount, retired: item.Retired,
		}
	}
	for _, achievement := range ledger.achievements {
		if achievement != nil && !achievement.retired {
			ledger.activeAchievementCount++
		}
	}
	for _, id := range payload.RetiredOrder {
		shell := ledger.achievements[id]
		if shell == nil || !shell.retired {
			return nil, bad("retired order references invalid shell")
		}
		ledger.retired = append(ledger.retired, shell)
	}
	for _, item := range payload.Players {
		if !validLedgerID(item.ID) {
			return nil, bad("invalid player id")
		}
		ledger.players[item.ID] = &playerRecord{
			playerID: item.ID, achievements: item.Achievements, claims: item.Claims, rewardTotal: item.Reward,
		}
	}
	for _, item := range payload.Progress {
		if !validLedgerID(item.PlayerID) || !validLedgerID(item.AchievementID) {
			return nil, bad("invalid progress identity")
		}
		ledger.progress[playerAchievementKey{playerID: item.PlayerID, achievementID: item.AchievementID}] = &progressRecord{
			progress: item.Progress, reached: item.Reached, claimedMask: item.ClaimedMask,
		}
	}
	for _, record := range payload.Claims {
		if !validLedgerID(record.PlayerID) || !validLedgerID(record.AchievementID) {
			return nil, bad("invalid claim identity")
		}
		key := claimKey{playerID: record.PlayerID, achievementID: record.AchievementID, level: record.Level}
		ledger.claims[key] = claimRecord{
			playerID: record.PlayerID, achievementID: record.AchievementID, level: record.Level,
			reward: record.Reward, order: record.Order,
		}
	}
	ledger.claimHistory = append([]ClaimRecord(nil), payload.History...)
	if err := ledger.verifyLocked(); err != nil {
		return nil, bad("inconsistent snapshot: %v", err)
	}
	return ledger, nil
}

func (x *AchievementRewardLedger) Restore(data []byte) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	candidate, err := decodeAchievementSnapshot(data)
	if err != nil {
		return err
	}
	x.cfg = candidate.cfg
	x.generation = candidate.generation
	x.claimOrder = candidate.claimOrder
	x.achievements = candidate.achievements
	x.activeAchievementCount = candidate.activeAchievementCount
	x.players = candidate.players
	x.progress = candidate.progress
	x.claims = candidate.claims
	x.claimHistory = candidate.claimHistory
	x.retired = candidate.retired
	x.stats = candidate.stats
	x.stats.Restores++
	return nil
}

func normalizeAchievementConfig(cfg Config) Config {
	if cfg.MaxAchievements <= 0 {
		cfg.MaxAchievements = DefaultMaxAchievements
	}
	if cfg.MaxAchievements > MaxAchievementsLimit {
		cfg.MaxAchievements = MaxAchievementsLimit
	}
	if cfg.MaxTiers <= 0 {
		cfg.MaxTiers = DefaultMaxTiers
	}
	if cfg.MaxTiers > MaxTiersLimit {
		cfg.MaxTiers = MaxTiersLimit
	}
	if cfg.MaxClaims <= 0 {
		cfg.MaxClaims = DefaultMaxClaims
	}
	if cfg.MaxClaims > MaxClaimsLimit {
		cfg.MaxClaims = MaxClaimsLimit
	}
	if cfg.MaxPlayers <= 0 {
		cfg.MaxPlayers = DefaultMaxPlayers
	}
	if cfg.MaxPlayers > MaxPlayersLimit {
		cfg.MaxPlayers = MaxPlayersLimit
	}
	if cfg.CompactBatch <= 0 {
		cfg.CompactBatch = DefaultCompactBatch
	}
	if cfg.CompactBatch > MaxCompactBatch {
		cfg.CompactBatch = MaxCompactBatch
	}
	return cfg
}

func validateAchievementConfig(cfg Config) error {
	if cfg.MaxAchievements < 1 || cfg.MaxAchievements > MaxAchievementsLimit {
		return ErrBadConfig
	}
	if cfg.MaxTiers < 1 || cfg.MaxTiers > MaxTiersLimit {
		return ErrBadConfig
	}
	if cfg.MaxClaims < 1 || cfg.MaxClaims > MaxClaimsLimit {
		return ErrBadConfig
	}
	if cfg.MaxPlayers < 1 || cfg.MaxPlayers > MaxPlayersLimit {
		return ErrBadConfig
	}
	if cfg.CompactBatch < 1 || cfg.CompactBatch > MaxCompactBatch {
		return ErrBadConfig
	}
	return nil
}
