package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
)

// Errors reported by the fishing board.
var (
	ErrBoardConfig     = errors.New("invalid board config")
	ErrBoardArgument   = errors.New("invalid board argument")
	ErrUnknownRegion   = errors.New("unknown region")
	ErrDuplicateRegion = errors.New("region already declared")
	ErrRegionLimit     = errors.New("region table full")
	ErrUnknownSpot     = errors.New("unknown spot")
	ErrDuplicateSpot   = errors.New("spot already declared")
	ErrSpotLimit       = errors.New("spot table full")
	ErrRegionFull      = errors.New("region capacity exhausted")
	ErrAlreadyStocked  = errors.New("spot still holds fish")
	ErrEmptySpot       = errors.New("spot holds no fish")
	ErrBoardSnapshot   = errors.New("malformed board snapshot")
	ErrBoardInvariant  = errors.New("fishing board invariant violated")
)

// BoardConfig bounds one fishing board instance.
type BoardConfig struct {
	MaxSpots      int
	MaxRegions    int
	MaxScan       int
	MaxTier       int32
	YieldPerTier  int32
	RefreshReward int32
}

// RegionSpec defines one fishing region.
type RegionSpec struct {
	ID       string
	Capacity int
}

// SpotSpec defines one fishing spot and the quality it starts with.
type SpotSpec struct {
	ID     string
	Region string
	Tier   int32
}

// SpotView reports one fishing spot.
type SpotView struct {
	Spot      string
	Region    string
	Stocked   bool
	Tier      int32
	Yield     int32
	Catches   int64
	Refreshes int64
	Revision  uint64
}

// CatchView reports one catch.
type CatchView struct {
	Spot     string
	Player   string
	Gain     int32
	Tier     int32
	Revision uint64
}

// RefreshView reports one refresh.
type RefreshView struct {
	Spot      string
	Player    string
	Reward    int32
	Tier      int32
	Refreshes int64
	Revision  uint64
}

// RegionView reports the index of one fishing region.
type RegionView struct {
	Region   string
	Spots    int
	Stocked  int
	Empty    int
	Capacity int
	Revision uint64
}

// CompactionReport describes one compaction pass.
type CompactionReport struct {
	Revision uint64
	Before   int
	After    int
	Dropped  int
}

// BoardSummary reports the shape of the board.
type BoardSummary struct {
	Spots    int
	Regions  int
	Stocked  int
	Empty    int
	Revision uint64
}

// BoardStats counts the activity of one board.
type BoardStats struct {
	Registered  int64
	Caught      int64
	Refreshed   int64
	Rejected    int64
	Stocked     int
	Empty       int
	Scanned     int
	Compactions int64
	Restores    int64
}

// spotRow is one internal fishing spot.
type spotRow struct {
	spot        string
	region      string
	stocked     bool
	tier        int32
	lastTier    int32
	yieldAmount int32
	catches     int64
	refreshes   int64
	revision    uint64

	regionPrev *spotRow
	regionNext *spotRow
	emptyPrev  *spotRow
	emptyNext  *spotRow
}

// spotEvent is one internal material line.
type spotEvent struct {
	revision uint64
	kind     string
	spot     string
	region   string
	live     bool
}

type regionIndex struct {
	spec         RegionSpec
	head         *spotRow
	tail         *spotRow
	spotCount    int
	stockedCount int
	emptyCount   int
	tierCounts   map[int32]int
}

const (
	eventCatch    = "catch"
	eventRefresh  = "refresh"
	eventBaseline = "baseline"

	snapshotMagic   = "FISH-SPOT-RESPAWN-V1"
	snapshotVersion = 1
)

// RespawnBoard arbitrates fishing spots and their region quality index.
type RespawnBoard struct {
	cfg BoardConfig

	mu          sync.Mutex
	generation  uint64
	regionOrder []string
	regions     map[string]*regionIndex
	spots       map[string]*spotRow
	emptyHead   *spotRow
	emptyTail   *spotRow
	events      []spotEvent
	segments    int
	lastFold    CompactionReport
	stats       BoardStats
}

// NewRespawnBoard builds a usable, empty board with the given bounds.
func NewRespawnBoard(cfg BoardConfig) *RespawnBoard {
	return &RespawnBoard{
		cfg:     cfg,
		regions: make(map[string]*regionIndex),
		spots:   make(map[string]*spotRow),
	}
}

// Config returns the bounds the board was built with.
func (b *RespawnBoard) Config() BoardConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

func validBoardConfig(cfg BoardConfig) bool {
	return cfg.MaxSpots > 0 &&
		cfg.MaxRegions > 0 &&
		cfg.MaxScan > 0 &&
		cfg.MaxTier > 0 &&
		cfg.YieldPerTier >= 0 &&
		cfg.RefreshReward >= 0
}

// Reconfigure replaces the bounds used by later operations.
func (b *RespawnBoard) Reconfigure(cfg BoardConfig) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !validBoardConfig(cfg) {
		b.stats.Rejected++
		return ErrBoardConfig
	}
	b.cfg = cfg
	return nil
}

func spotViewLocked(row *spotRow) SpotView {
	tier := row.tier
	yieldAmount := row.yieldAmount
	if !row.stocked {
		tier = 0
		yieldAmount = 0
	}
	return SpotView{
		Spot:      row.spot,
		Region:    row.region,
		Stocked:   row.stocked,
		Tier:      tier,
		Yield:     yieldAmount,
		Catches:   row.catches,
		Refreshes: row.refreshes,
		Revision:  row.revision,
	}
}

func appendRegionMemberLocked(region *regionIndex, row *spotRow) {
	row.regionPrev = region.tail
	row.regionNext = nil
	if region.tail != nil {
		region.tail.regionNext = row
	} else {
		region.head = row
	}
	region.tail = row
	region.spotCount++
}

func removeRegionMemberLocked(region *regionIndex, row *spotRow) {
	if row.regionPrev != nil {
		row.regionPrev.regionNext = row.regionNext
	} else if region.head == row {
		region.head = row.regionNext
	}
	if row.regionNext != nil {
		row.regionNext.regionPrev = row.regionPrev
	} else if region.tail == row {
		region.tail = row.regionPrev
	}
	row.regionPrev = nil
	row.regionNext = nil
	region.spotCount--
}

func addTierCountLocked(region *regionIndex, tier int32) {
	if tier <= 0 {
		return
	}
	region.tierCounts[tier]++
}

func removeTierCountLocked(region *regionIndex, tier int32) {
	if tier <= 0 {
		return
	}
	count := region.tierCounts[tier] - 1
	if count <= 0 {
		delete(region.tierCounts, tier)
	} else {
		region.tierCounts[tier] = count
	}
}

func (b *RespawnBoard) appendEmptyLocked(row *spotRow) {
	row.emptyPrev = b.emptyTail
	row.emptyNext = nil
	if b.emptyTail != nil {
		b.emptyTail.emptyNext = row
	} else {
		b.emptyHead = row
	}
	b.emptyTail = row
}

func (b *RespawnBoard) removeEmptyLocked(row *spotRow) {
	if row.emptyPrev != nil {
		row.emptyPrev.emptyNext = row.emptyNext
	} else if b.emptyHead == row {
		b.emptyHead = row.emptyNext
	}
	if row.emptyNext != nil {
		row.emptyNext.emptyPrev = row.emptyPrev
	} else if b.emptyTail == row {
		b.emptyTail = row.emptyPrev
	}
	row.emptyPrev = nil
	row.emptyNext = nil
}

func (b *RespawnBoard) noteMaterialLocked(revision uint64, kind string, row *spotRow, live bool) {
	b.events = append(b.events, spotEvent{
		revision: revision,
		kind:     kind,
		spot:     row.spot,
		region:   row.region,
		live:     live,
	})
	b.segments = 1
}

// RegisterRegion declares one fishing region.
func (b *RespawnBoard) RegisterRegion(spec RegionSpec) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !validBoardConfig(b.cfg) {
		b.stats.Rejected++
		return ErrBoardConfig
	}
	if spec.ID == "" || spec.Capacity <= 0 {
		b.stats.Rejected++
		return ErrBoardArgument
	}
	if _, exists := b.regions[spec.ID]; exists {
		b.stats.Rejected++
		return ErrDuplicateRegion
	}
	if len(b.regionOrder) >= b.cfg.MaxRegions {
		b.stats.Rejected++
		return ErrRegionLimit
	}

	b.regions[spec.ID] = &regionIndex{
		spec:       spec,
		tierCounts: make(map[int32]int),
	}
	b.regionOrder = append(b.regionOrder, spec.ID)
	return nil
}

// RegisterSpot declares one fishing spot in a stocked state.
func (b *RespawnBoard) RegisterSpot(spec SpotSpec) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !validBoardConfig(b.cfg) {
		b.stats.Rejected++
		return ErrBoardConfig
	}
	if spec.ID == "" || spec.Region == "" || spec.Tier < 1 || spec.Tier > b.cfg.MaxTier {
		b.stats.Rejected++
		return ErrBoardArgument
	}
	region, exists := b.regions[spec.Region]
	if !exists {
		b.stats.Rejected++
		return ErrUnknownRegion
	}
	if _, exists := b.spots[spec.ID]; exists {
		b.stats.Rejected++
		return ErrDuplicateSpot
	}
	if len(b.spots) >= b.cfg.MaxSpots {
		b.stats.Rejected++
		return ErrSpotLimit
	}
	if region.spotCount >= region.spec.Capacity {
		b.stats.Rejected++
		return ErrRegionFull
	}

	b.generation++
	row := &spotRow{
		spot:        spec.ID,
		region:      region.spec.ID,
		stocked:     true,
		tier:        spec.Tier,
		lastTier:    spec.Tier,
		yieldAmount: spec.Tier * b.cfg.YieldPerTier,
		revision:    b.generation,
	}
	b.spots[spec.ID] = row
	appendRegionMemberLocked(region, row)
	addTierCountLocked(region, spec.Tier)
	region.stockedCount++
	b.stats.Registered++
	b.stats.Stocked++
	return nil
}

// UpdateSpot moves one spot to another region or quality tier.
func (b *RespawnBoard) UpdateSpot(spec SpotSpec) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !validBoardConfig(b.cfg) {
		b.stats.Rejected++
		return ErrBoardConfig
	}
	if spec.ID == "" || spec.Region == "" || spec.Tier < 1 || spec.Tier > b.cfg.MaxTier {
		b.stats.Rejected++
		return ErrBoardArgument
	}
	row, exists := b.spots[spec.ID]
	if !exists {
		b.stats.Rejected++
		return ErrUnknownSpot
	}
	targetRegion, exists := b.regions[spec.Region]
	if !exists {
		b.stats.Rejected++
		return ErrUnknownRegion
	}

	currentRegion := b.regions[row.region]
	movingRegion := spec.Region != row.region
	if movingRegion && targetRegion.spotCount >= targetRegion.spec.Capacity {
		b.stats.Rejected++
		return ErrRegionFull
	}

	if row.stocked {
		removeTierCountLocked(currentRegion, row.tier)
		currentRegion.stockedCount--
	} else {
		currentRegion.emptyCount--
	}

	if movingRegion {
		removeRegionMemberLocked(currentRegion, row)
		row.region = targetRegion.spec.ID
		appendRegionMemberLocked(targetRegion, row)
	}

	if row.stocked {
		row.tier = spec.Tier
		row.lastTier = spec.Tier
		row.yieldAmount = spec.Tier * b.cfg.YieldPerTier
		addTierCountLocked(targetRegion, spec.Tier)
		targetRegion.stockedCount++
	} else {
		row.tier = 0
		row.yieldAmount = 0
		row.lastTier = spec.Tier
		targetRegion.emptyCount++
	}

	b.generation++
	row.revision = b.generation
	return nil
}

// UnregisterSpot removes one fishing spot.
func (b *RespawnBoard) UnregisterSpot(spot string) (SpotView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if spot == "" {
		b.stats.Rejected++
		return SpotView{}, ErrBoardArgument
	}
	row, exists := b.spots[spot]
	if !exists {
		b.stats.Rejected++
		return SpotView{}, ErrUnknownSpot
	}
	region := b.regions[row.region]

	if row.stocked {
		removeTierCountLocked(region, row.tier)
		region.stockedCount--
		b.stats.Stocked--
	} else {
		region.emptyCount--
		b.stats.Empty--
		b.removeEmptyLocked(row)
	}

	removeRegionMemberLocked(region, row)
	delete(b.spots, row.spot)

	b.generation++
	row.revision = b.generation
	return spotViewLocked(row), nil
}

// Regions lists the declared regions.
func (b *RespawnBoard) Regions() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.regionOrder...)
}

// RegionState reports the index of one region.
func (b *RespawnBoard) RegionState(region string) (RegionView, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	index, exists := b.regions[region]
	if !exists {
		return RegionView{}, false
	}
	return RegionView{
		Region:   index.spec.ID,
		Spots:    index.spotCount,
		Stocked:  index.stockedCount,
		Empty:    index.emptyCount,
		Capacity: index.spec.Capacity,
		Revision: b.generation,
	}, true
}

// RegionSpots lists the spots of one region.
func (b *RespawnBoard) RegionSpots(region string) ([]SpotView, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	index, exists := b.regions[region]
	if !exists {
		return nil, false
	}
	views := make([]SpotView, 0, index.spotCount)
	for row := index.head; row != nil; row = row.regionNext {
		views = append(views, spotViewLocked(row))
	}
	return views, true
}

// RegionTierCount reports how many stocked spots of one tier a region holds.
func (b *RespawnBoard) RegionTierCount(region string, tier int32) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	index, exists := b.regions[region]
	if !exists || tier <= 0 {
		return 0
	}
	return index.tierCounts[tier]
}

// SpotState reports one fishing spot.
func (b *RespawnBoard) SpotState(spot string) (SpotView, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	row, exists := b.spots[spot]
	if !exists {
		return SpotView{}, false
	}
	return spotViewLocked(row), true
}

// Catch takes the fish of one stocked spot and leaves the spot empty.
func (b *RespawnBoard) Catch(spot, player string) (CatchView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.stats.Scanned = 0
	if !validBoardConfig(b.cfg) {
		b.stats.Rejected++
		return CatchView{}, ErrBoardConfig
	}
	if spot == "" || player == "" {
		b.stats.Rejected++
		return CatchView{}, ErrBoardArgument
	}
	row, exists := b.spots[spot]
	if !exists {
		b.stats.Rejected++
		return CatchView{}, ErrUnknownSpot
	}
	b.stats.Scanned = 1
	if !row.stocked {
		b.stats.Rejected++
		return CatchView{}, ErrEmptySpot
	}

	depletedTier := row.tier
	gain := row.yieldAmount
	region := b.regions[row.region]

	row.stocked = false
	row.tier = 0
	row.yieldAmount = 0
	row.lastTier = depletedTier
	row.catches++

	removeTierCountLocked(region, depletedTier)
	region.stockedCount--
	region.emptyCount++
	b.stats.Stocked--
	b.stats.Empty++
	b.appendEmptyLocked(row)

	b.generation++
	row.revision = b.generation
	b.noteMaterialLocked(row.revision, eventCatch, row, false)
	b.stats.Caught++

	return CatchView{
		Spot:     row.spot,
		Player:   player,
		Gain:     gain,
		Tier:     depletedTier,
		Revision: row.revision,
	}, nil
}

// Refresh restocks one empty spot with the next quality tier.
func (b *RespawnBoard) Refresh(spot, player string) (RefreshView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.stats.Scanned = 0
	if !validBoardConfig(b.cfg) {
		b.stats.Rejected++
		return RefreshView{}, ErrBoardConfig
	}
	if spot == "" || player == "" {
		b.stats.Rejected++
		return RefreshView{}, ErrBoardArgument
	}
	row, exists := b.spots[spot]
	if !exists {
		b.stats.Rejected++
		return RefreshView{}, ErrUnknownSpot
	}
	b.stats.Scanned = 1
	if row.stocked {
		b.stats.Rejected++
		return RefreshView{}, ErrAlreadyStocked
	}

	previousTier := row.lastTier
	if previousTier < 1 || previousTier > b.cfg.MaxTier {
		previousTier = 1
	}
	nextTier := previousTier + 1
	if nextTier > b.cfg.MaxTier {
		nextTier = 1
	}

	region := b.regions[row.region]
	b.removeEmptyLocked(row)
	region.emptyCount--
	b.stats.Empty--

	row.stocked = true
	row.tier = nextTier
	row.lastTier = nextTier
	row.yieldAmount = nextTier * b.cfg.YieldPerTier
	row.refreshes++

	addTierCountLocked(region, nextTier)
	region.stockedCount++
	b.stats.Stocked++

	b.generation++
	row.revision = b.generation
	b.noteMaterialLocked(row.revision, eventRefresh, row, true)
	b.stats.Refreshed++

	return RefreshView{
		Spot:      row.spot,
		Player:    player,
		Reward:    b.cfg.RefreshReward,
		Tier:      nextTier,
		Refreshes: row.refreshes,
		Revision:  row.revision,
	}, nil
}

// StockedCount reports how many spots of one region hold fish.
func (b *RespawnBoard) StockedCount(region string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	index, exists := b.regions[region]
	if !exists {
		return 0
	}
	return index.stockedCount
}

// EmptyCount reports how many spots of one region wait for a refresh.
func (b *RespawnBoard) EmptyCount(region string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	index, exists := b.regions[region]
	if !exists {
		return 0
	}
	return index.emptyCount
}

// NextEmpty reports the first spot that has been waiting for a refresh.
func (b *RespawnBoard) NextEmpty() (SpotView, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stats.Scanned = 0
	if b.emptyHead == nil {
		return SpotView{}, false
	}
	b.stats.Scanned = 1
	return spotViewLocked(b.emptyHead), true
}

// SpotCount reports how many spots the board holds.
func (b *RespawnBoard) SpotCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.spots)
}

// BoardSummary reports the shape of the board.
func (b *RespawnBoard) BoardSummary() BoardSummary {
	b.mu.Lock()
	defer b.mu.Unlock()
	return BoardSummary{
		Spots:    len(b.spots),
		Regions:  len(b.regionOrder),
		Stocked:  b.stats.Stocked,
		Empty:    b.stats.Empty,
		Revision: b.generation,
	}
}

// Stats reports the counters of the board.
func (b *RespawnBoard) Stats() BoardStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stats
}

// Generation reports the current revision.
func (b *RespawnBoard) Generation() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.generation
}

// Compact folds ended materials into live baselines.
func (b *RespawnBoard) Compact() (CompactionReport, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	before := len(b.events)
	b.generation++

	baselines := make([]spotEvent, 0, len(b.spots))
	for _, regionID := range b.regionOrder {
		region := b.regions[regionID]
		for row := region.head; row != nil; row = row.regionNext {
			baselines = append(baselines, spotEvent{
				revision: b.generation,
				kind:     eventBaseline,
				spot:     row.spot,
				region:   row.region,
				live:     row.stocked,
			})
		}
	}

	b.events = baselines
	b.segments = 0
	if len(baselines) > 0 {
		b.segments = 1
	}

	after := len(baselines)
	dropped := before - after
	if dropped < 0 {
		dropped = 0
	}
	report := CompactionReport{
		Revision: b.generation,
		Before:   before,
		After:    after,
		Dropped:  dropped,
	}
	b.lastFold = report
	b.stats.Compactions++
	b.stats.Scanned = 0
	return report, nil
}

// LastCompaction reports the most recent compaction pass.
func (b *RespawnBoard) LastCompaction() CompactionReport {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lastFold
}

// Validate checks the internal consistency of the board.
func (b *RespawnBoard) Validate() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.validateLocked()
}

func (b *RespawnBoard) validateLocked() error {
	if !validBoardConfig(b.cfg) {
		return fmt.Errorf("%w: invalid config", ErrBoardInvariant)
	}
	if len(b.regionOrder) != len(b.regions) {
		return fmt.Errorf("%w: region order and table differ", ErrBoardInvariant)
	}

	seenRegions := make(map[string]struct{}, len(b.regionOrder))
	allMembers := make(map[*spotRow]struct{}, len(b.spots))
	totalStocked := 0
	totalEmpty := 0

	for _, regionID := range b.regionOrder {
		region := b.regions[regionID]
		if region == nil || region.spec.ID != regionID {
			return fmt.Errorf("%w: missing region %q", ErrBoardInvariant, regionID)
		}
		if _, duplicate := seenRegions[regionID]; duplicate {
			return fmt.Errorf("%w: duplicate region %q", ErrBoardInvariant, regionID)
		}
		seenRegions[regionID] = struct{}{}
		if region.spec.Capacity <= 0 {
			return fmt.Errorf("%w: invalid region capacity", ErrBoardInvariant)
		}

		count := 0
		stocked := 0
		empty := 0
		var previous *spotRow
		for row := region.head; row != nil; row = row.regionNext {
			count++
			if _, duplicate := allMembers[row]; duplicate {
				return fmt.Errorf("%w: spot %q belongs to multiple region lists", ErrBoardInvariant, row.spot)
			}
			allMembers[row] = struct{}{}
			if b.spots[row.spot] != row || row.region != regionID {
				return fmt.Errorf("%w: spot %q ledger or region mismatch", ErrBoardInvariant, row.spot)
			}
			if row.regionPrev != previous {
				return fmt.Errorf("%w: region link broken at %q", ErrBoardInvariant, row.spot)
			}
			previous = row

			if row.stocked {
				stocked++
				totalStocked++
				if row.tier < 1 || row.tier > b.cfg.MaxTier {
					return fmt.Errorf("%w: spot %q tier out of range", ErrBoardInvariant, row.spot)
				}
				if row.lastTier < 1 || row.lastTier > b.cfg.MaxTier {
					return fmt.Errorf("%w: spot %q last tier out of range", ErrBoardInvariant, row.spot)
				}
				if row.yieldAmount < 0 {
					return fmt.Errorf("%w: spot %q negative yield", ErrBoardInvariant, row.spot)
				}
			} else {
				empty++
				totalEmpty++
				if row.tier != 0 || row.yieldAmount != 0 {
					return fmt.Errorf("%w: empty spot %q carries stock quality", ErrBoardInvariant, row.spot)
				}
				if row.lastTier < 1 || row.lastTier > b.cfg.MaxTier {
					return fmt.Errorf("%w: empty spot %q rotation tier invalid", ErrBoardInvariant, row.spot)
				}
			}
		}

		if count != region.spotCount || region.tail != previous {
			return fmt.Errorf("%w: region %q member count or tail mismatch", ErrBoardInvariant, regionID)
		}
		if stocked != region.stockedCount || empty != region.emptyCount {
			return fmt.Errorf("%w: region %q status counters mismatch", ErrBoardInvariant, regionID)
		}
		if stocked+empty != region.spotCount || len(region.tierCounts) == 0 && stocked > 0 {
			return fmt.Errorf("%w: region %q total counters mismatch", ErrBoardInvariant, regionID)
		}
		tierSum := 0
		for _, count := range region.tierCounts {
			tierSum += count
		}
		if tierSum != region.stockedCount {
			return fmt.Errorf("%w: region %q tier index sum mismatch", ErrBoardInvariant, regionID)
		}
		for tier, count := range region.tierCounts {
			if tier < 1 || tier > b.cfg.MaxTier || count <= 0 {
				return fmt.Errorf("%w: region %q tier index invalid", ErrBoardInvariant, regionID)
			}
		}
	}

	if len(allMembers) != len(b.spots) {
		return fmt.Errorf("%w: ledger has %d rows but region lists have %d", ErrBoardInvariant, len(b.spots), len(allMembers))
	}
	if totalStocked != b.stats.Stocked || totalEmpty != b.stats.Empty {
		return fmt.Errorf("%w: global stock counters mismatch", ErrBoardInvariant)
	}

	queued := make(map[*spotRow]struct{}, totalEmpty)
	queueCount := 0
	var previousEmpty *spotRow
	for row := b.emptyHead; row != nil; row = row.emptyNext {
		queueCount++
		if _, duplicate := queued[row]; duplicate {
			return fmt.Errorf("%w: empty queue contains %q twice", ErrBoardInvariant, row.spot)
		}
		queued[row] = struct{}{}
		if row.emptyPrev != previousEmpty || b.spots[row.spot] != row || row.stocked {
			return fmt.Errorf("%w: empty queue link or state broken at %q", ErrBoardInvariant, row.spot)
		}
		previousEmpty = row
	}
	if queueCount != totalEmpty || b.emptyTail != previousEmpty {
		return fmt.Errorf("%w: empty queue count or tail mismatch", ErrBoardInvariant)
	}
	for _, row := range b.spots {
		if !row.stocked {
			if _, ok := queued[row]; !ok {
				return fmt.Errorf("%w: empty spot %q missing from queue", ErrBoardInvariant, row.spot)
			}
		}
		if row.revision > b.generation {
			return fmt.Errorf("%w: spot %q revision exceeds generation", ErrBoardInvariant, row.spot)
		}
	}
	if b.lastFold.Revision > b.generation {
		return fmt.Errorf("%w: compaction revision exceeds generation", ErrBoardInvariant)
	}
	return nil
}

type snapshotState struct {
	Version    int              `json:"version"`
	Generation uint64           `json:"generation"`
	Regions    []snapshotRegion `json:"regions"`
	Spots      []snapshotSpot   `json:"spots"`
	EmptyOrder []string         `json:"emptyOrder"`
	Events     []snapshotEvent  `json:"events"`
	Segments   int              `json:"segments"`
	LastFold   CompactionReport `json:"lastFold"`
}

type snapshotRegion struct {
	Spec       RegionSpec    `json:"spec"`
	SpotIDs    []string      `json:"spotIds"`
	TierCounts map[int32]int `json:"tierCounts"`
	Stocked    int           `json:"stocked"`
	Empty      int           `json:"empty"`
}

type snapshotSpot struct {
	ID        string `json:"id"`
	Region    string `json:"region"`
	Stocked   bool   `json:"stocked"`
	Tier      int32  `json:"tier"`
	LastTier  int32  `json:"lastTier"`
	Yield     int32  `json:"yield"`
	Catches   int64  `json:"catches"`
	Refreshes int64  `json:"refreshes"`
	Revision  uint64 `json:"revision"`
}

type snapshotEvent struct {
	Revision uint64 `json:"revision"`
	Kind     string `json:"kind"`
	Spot     string `json:"spot"`
	Region   string `json:"region"`
	Live     bool   `json:"live"`
}

func decodeSnapshot(data []byte) (snapshotState, error) {
	var state snapshotState
	magic := []byte(snapshotMagic)
	minimumLength := len(magic) + 8 + sha256.Size
	if len(data) < minimumLength || !bytes.Equal(data[:len(magic)], magic) {
		return state, ErrBoardSnapshot
	}

	size := binary.LittleEndian.Uint64(data[len(magic) : len(magic)+8])
	payloadStart := len(magic) + 8
	checksumStart := payloadStart + int(size)
	available := len(data) - payloadStart - sha256.Size
	if size > uint64(available) || checksumStart > len(data)-sha256.Size || len(data) != checksumStart+sha256.Size {
		return state, ErrBoardSnapshot
	}

	payload := data[payloadStart:checksumStart]
	digest := sha256.Sum256(payload)
	if !bytes.Equal(data[checksumStart:], digest[:]) {
		return state, ErrBoardSnapshot
	}
	if err := json.Unmarshal(payload, &state); err != nil {
		return state, ErrBoardSnapshot
	}
	if state.Version != snapshotVersion {
		return state, ErrBoardSnapshot
	}
	return state, nil
}

func validateSnapshotState(state snapshotState, cfg BoardConfig) error {
	if state.Version != snapshotVersion {
		return ErrBoardSnapshot
	}
	if cfg.MaxRegions <= 0 || cfg.MaxSpots <= 0 || cfg.MaxTier <= 0 {
		return ErrBoardSnapshot
	}
	if len(state.Regions) > cfg.MaxRegions || len(state.Spots) > cfg.MaxSpots {
		return ErrBoardSnapshot
	}

	regions := make(map[string]snapshotRegion, len(state.Regions))
	for _, region := range state.Regions {
		if region.Spec.ID == "" || region.Spec.Capacity <= 0 {
			return ErrBoardSnapshot
		}
		if _, exists := regions[region.Spec.ID]; exists {
			return ErrBoardSnapshot
		}
		if region.Stocked < 0 || region.Empty < 0 || region.Stocked+region.Empty != len(region.SpotIDs) {
			return ErrBoardSnapshot
		}
		if region.Spec.Capacity < len(region.SpotIDs) {
			return ErrBoardSnapshot
		}
		seenIDs := make(map[string]struct{}, len(region.SpotIDs))
		for _, id := range region.SpotIDs {
			if id == "" {
				return ErrBoardSnapshot
			}
			if _, duplicate := seenIDs[id]; duplicate {
				return ErrBoardSnapshot
			}
			seenIDs[id] = struct{}{}
		}
		for tier, count := range region.TierCounts {
			if tier < 1 || tier > cfg.MaxTier || count <= 0 {
				return ErrBoardSnapshot
			}
		}
		regions[region.Spec.ID] = region
	}

	spots := make(map[string]snapshotSpot, len(state.Spots))
	for _, spot := range state.Spots {
		if spot.ID == "" {
			return ErrBoardSnapshot
		}
		if _, exists := spots[spot.ID]; exists {
			return ErrBoardSnapshot
		}
		region, exists := regions[spot.Region]
		if !exists {
			return ErrBoardSnapshot
		}
		_ = region
		if spot.Revision > state.Generation || spot.Yield < 0 {
			return ErrBoardSnapshot
		}
		if spot.Stocked {
			if spot.Tier < 1 || spot.Tier > cfg.MaxTier || spot.LastTier < 1 || spot.LastTier > cfg.MaxTier {
				return ErrBoardSnapshot
			}
		} else {
			if spot.Tier != 0 || spot.Yield != 0 {
				return ErrBoardSnapshot
			}
			if spot.LastTier < 1 || spot.LastTier > cfg.MaxTier {
				return ErrBoardSnapshot
			}
		}
		spots[spot.ID] = spot
	}

	membership := make(map[string]int, len(spots))
	emptyCount := 0
	for _, region := range state.Regions {
		expectedTiers := make(map[int32]int)
		stocked := 0
		empty := 0
		for _, id := range region.SpotIDs {
			spot, exists := spots[id]
			if !exists || spot.Region != region.Spec.ID {
				return ErrBoardSnapshot
			}
			membership[id]++
			if spot.Stocked {
				stocked++
				expectedTiers[spot.Tier]++
			} else {
				empty++
				emptyCount++
			}
		}
		if stocked != region.Stocked || empty != region.Empty {
			return ErrBoardSnapshot
		}
		if len(expectedTiers) != len(region.TierCounts) {
			return ErrBoardSnapshot
		}
		for tier, count := range expectedTiers {
			if region.TierCounts[tier] != count {
				return ErrBoardSnapshot
			}
		}
		for tier, count := range region.TierCounts {
			if expectedTiers[tier] != count {
				return ErrBoardSnapshot
			}
		}
	}
	if len(membership) != len(spots) {
		return ErrBoardSnapshot
	}
	for id, count := range membership {
		if count != 1 {
			return ErrBoardSnapshot
		}
		_ = id
	}

	emptyOrderSeen := make(map[string]struct{}, len(state.EmptyOrder))
	for _, id := range state.EmptyOrder {
		spot, exists := spots[id]
		if !exists || spot.Stocked {
			return ErrBoardSnapshot
		}
		if _, duplicate := emptyOrderSeen[id]; duplicate {
			return ErrBoardSnapshot
		}
		emptyOrderSeen[id] = struct{}{}
	}
	if len(emptyOrderSeen) != emptyCount {
		return ErrBoardSnapshot
	}
	for _, spot := range spots {
		if !spot.Stocked {
			if _, ok := emptyOrderSeen[spot.ID]; !ok {
				return ErrBoardSnapshot
			}
		}
	}
	for _, event := range state.Events {
		if event.Kind == "" || event.Revision > state.Generation {
			return ErrBoardSnapshot
		}
	}
	return nil
}

// Snapshot exports the board as opaque bytes.
func (b *RespawnBoard) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	state := snapshotState{
		Version:    snapshotVersion,
		Generation: b.generation,
		Segments:   b.segments,
		LastFold:   b.lastFold,
		Regions:    make([]snapshotRegion, 0, len(b.regionOrder)),
		Spots:      make([]snapshotSpot, 0, len(b.spots)),
		EmptyOrder: make([]string, 0),
		Events:     make([]snapshotEvent, 0, len(b.events)),
	}

	for _, regionID := range b.regionOrder {
		region := b.regions[regionID]
		regionSnapshot := snapshotRegion{
			Spec:       region.spec,
			SpotIDs:    make([]string, 0, region.spotCount),
			TierCounts: make(map[int32]int, len(region.tierCounts)),
			Stocked:    region.stockedCount,
			Empty:      region.emptyCount,
		}
		for tier, count := range region.tierCounts {
			regionSnapshot.TierCounts[tier] = count
		}
		for row := region.head; row != nil; row = row.regionNext {
			regionSnapshot.SpotIDs = append(regionSnapshot.SpotIDs, row.spot)
			state.Spots = append(state.Spots, snapshotSpot{
				ID:        row.spot,
				Region:    row.region,
				Stocked:   row.stocked,
				Tier:      row.tier,
				LastTier:  row.lastTier,
				Yield:     row.yieldAmount,
				Catches:   row.catches,
				Refreshes: row.refreshes,
				Revision:  row.revision,
			})
		}
		state.Regions = append(state.Regions, regionSnapshot)
	}
	for row := b.emptyHead; row != nil; row = row.emptyNext {
		state.EmptyOrder = append(state.EmptyOrder, row.spot)
	}
	for _, event := range b.events {
		state.Events = append(state.Events, snapshotEvent{
			Revision: event.revision,
			Kind:     event.kind,
			Spot:     event.spot,
			Region:   event.region,
			Live:     event.live,
		})
	}

	payload, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	magic := []byte(snapshotMagic)
	digest := sha256.Sum256(payload)
	data := make([]byte, 0, len(magic)+8+len(payload)+sha256.Size)
	data = append(data, magic...)
	var lengthBytes [8]byte
	binary.LittleEndian.PutUint64(lengthBytes[:], uint64(len(payload)))
	data = append(data, lengthBytes[:]...)
	data = append(data, payload...)
	data = append(data, digest[:]...)
	return data, nil
}

// Restore replaces the whole board with one exported earlier.
func (b *RespawnBoard) Restore(data []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	state, err := decodeSnapshot(data)
	if err != nil {
		b.stats.Rejected++
		return ErrBoardSnapshot
	}
	if err := validateSnapshotState(state, b.cfg); err != nil {
		b.stats.Rejected++
		return ErrBoardSnapshot
	}

	regions := make(map[string]*regionIndex, len(state.Regions))
	regionOrder := make([]string, 0, len(state.Regions))
	for _, regionSnapshot := range state.Regions {
		region := &regionIndex{
			spec:         regionSnapshot.Spec,
			tierCounts:   make(map[int32]int, len(regionSnapshot.TierCounts)),
			stockedCount: regionSnapshot.Stocked,
			emptyCount:   regionSnapshot.Empty,
		}
		for tier, count := range regionSnapshot.TierCounts {
			region.tierCounts[tier] = count
		}
		regions[regionSnapshot.Spec.ID] = region
		regionOrder = append(regionOrder, regionSnapshot.Spec.ID)
	}

	spots := make(map[string]*spotRow, len(state.Spots))
	stockedTotal := 0
	emptyTotal := 0
	for _, spotSnapshot := range state.Spots {
		row := &spotRow{
			spot:        spotSnapshot.ID,
			region:      spotSnapshot.Region,
			stocked:     spotSnapshot.Stocked,
			tier:        spotSnapshot.Tier,
			lastTier:    spotSnapshot.LastTier,
			yieldAmount: spotSnapshot.Yield,
			catches:     spotSnapshot.Catches,
			refreshes:   spotSnapshot.Refreshes,
			revision:    spotSnapshot.Revision,
		}
		spots[row.spot] = row
		if row.stocked {
			stockedTotal++
		} else {
			emptyTotal++
		}
	}

	for _, regionSnapshot := range state.Regions {
		region := regions[regionSnapshot.Spec.ID]
		for _, id := range regionSnapshot.SpotIDs {
			appendRegionMemberLocked(region, spots[id])
		}
	}

	var emptyHead *spotRow
	var emptyTail *spotRow
	for _, id := range state.EmptyOrder {
		row := spots[id]
		row.emptyPrev = emptyTail
		row.emptyNext = nil
		if emptyTail != nil {
			emptyTail.emptyNext = row
		} else {
			emptyHead = row
		}
		emptyTail = row
	}

	events := make([]spotEvent, len(state.Events))
	for index, event := range state.Events {
		events[index] = spotEvent{
			revision: event.Revision,
			kind:     event.Kind,
			spot:     event.Spot,
			region:   event.Region,
			live:     event.Live,
		}
	}

	previousRestores := b.stats.Restores
	b.generation = state.Generation
	b.regionOrder = regionOrder
	b.regions = regions
	b.spots = spots
	b.emptyHead = emptyHead
	b.emptyTail = emptyTail
	b.events = events
	b.segments = state.Segments
	b.lastFold = state.LastFold
	b.stats = BoardStats{
		Stocked:  stockedTotal,
		Empty:    emptyTotal,
		Restores: previousRestores + 1,
	}
	return nil
}
