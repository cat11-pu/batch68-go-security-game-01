package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

// Errors reported while registering, locking, advancing, retiring and
// compacting dungeon parties, and while restoring a snapshot.
var (
	ErrInvalidParty     = errors.New("dungeon lockout index: invalid party id")
	ErrInvalidDungeon   = errors.New("dungeon lockout index: invalid dungeon id")
	ErrInvalidMember    = errors.New("dungeon lockout index: invalid or missing member")
	ErrMemberDuplicate  = errors.New("dungeon lockout index: duplicate member in party")
	ErrMemberLimit      = errors.New("dungeon lockout index: party exceeds member limit")
	ErrMemberBusy       = errors.New("dungeon lockout index: member locked by another party")
	ErrMemberUnknown    = errors.New("dungeon lockout index: member not in any tracked party")
	ErrPartyExists      = errors.New("dungeon lockout index: party already tracked")
	ErrPartyUnknown     = errors.New("dungeon lockout index: party not tracked")
	ErrPartyLocked      = errors.New("dungeon lockout index: party still locked out")
	ErrDungeonUnknown   = errors.New("dungeon lockout index: dungeon has no tracked party")
	ErrDuplicateInBatch = errors.New("dungeon lockout index: duplicate party in batch")
	ErrCapacity         = errors.New("dungeon lockout index: tracked party capacity exhausted")
	ErrClockRegression  = errors.New("dungeon lockout index: clock moved backwards")
	ErrNoDue            = errors.New("dungeon lockout index: no locked party")
	ErrBadConfig        = errors.New("dungeon lockout index: invalid configuration")
	ErrBadSnapshot      = errors.New("dungeon lockout index: malformed snapshot")
	ErrInconsistent     = errors.New("dungeon lockout index: internal accounting inconsistent")
)

const (
	DefaultLockoutTicks    = 1200
	MaxLockoutTicks        = 1000000
	DefaultMaxTracked      = 50000
	MaxTrackedParties      = 200000
	DefaultMaxPartyMembers = 8
	MaxPartyMembersLimit   = 64
	DefaultBucketSpan      = 64
	MaxBucketSpan          = 4096
	DefaultMaxBuckets      = 256
	MaxBuckets             = 4096
	DefaultCompactBatch    = 512
	MaxCompactBatch        = 65536
	MaxPartyIDLength       = 64
	MaxDungeonIDLength     = 64
	MaxMemberIDLength      = 64
)

type Config struct {
	LockoutTicks    int
	MaxTracked      int
	MaxPartyMembers int
	BucketSpan      int
	MaxBuckets      int
	CompactBatch    int
}

type Stats struct {
	Registrations uint64
	Duplicates    uint64
	Invalid       uint64
	Locks         uint64
	LockRejects   uint64
	Advanced      uint64
	Activated     uint64
	Retired       uint64
	Compactions   uint64
	Restores      uint64
	Tracked       int
	Ready         int
	Locked        int
	Clock         uint64
	Generation    uint64
}

type PartySeed struct {
	PartyID   string
	DungeonID string
	Members   []string
}

type PartyStamp struct {
	PartyID   string
	DungeonID string
	Members   int
	Sequence  uint64
	ReadyAt   uint64
	Ready     bool
	Locks     uint64
}

type PartyStatus = PartyStamp

type LockResult struct {
	PartyID    string
	DungeonID  string
	Members    int
	Clock      uint64
	ReadyAt    uint64
	Locks      uint64
	Order      uint64
	Generation uint64
}

type BatchLock struct {
	Locked     int
	ReadyAt    uint64
	Generation uint64
}

type BatchRegister struct {
	Registered int
}

type PartyDue struct {
	PartyID   string
	DungeonID string
	ReadyAt   uint64
	Sequence  uint64
}

type DungeonStamp struct {
	DungeonID  string
	Registered int
	Ready      int
	Locked     int
	Locks      uint64
}

type MemberStamp struct {
	MemberID    string
	Parties     int
	Locked      bool
	LockedUntil uint64
	LockedBy    string
}

type ReadyParty struct {
	PartyID   string
	DungeonID string
	ReadyAt   uint64
}

type LockRecord struct {
	PartyID   string
	DungeonID string
	Order     uint64
	Clock     uint64
	ReadyAt   uint64
}

type AdvanceResult struct {
	Clock     uint64
	Activated int
	Buckets   int
}

type CompactResult struct {
	Freed     int
	Remaining int
	Tracked   int
	Buckets   int
}

type IndexStamp struct {
	Generation uint64
	Clock      uint64
	Tracked    int
	Ready      int
	Locked     int
}

type partyRecord struct {
	partyID   string
	dungeonID string
	members   []string
	sequence  uint64
	readyAt   uint64
	locks     uint64
	ready     bool

	readyPrev *partyRecord
	readyNext *partyRecord

	dueKey  uint64
	dueSlot int
}

type readyQueue struct {
	head *partyRecord
	tail *partyRecord
	size int
}

type memberIndexEntry struct {
	partyCount  int
	lockedBy    *partyRecord
	lockedUntil uint64
}

type DungeonLockoutIndex struct {
	mu sync.Mutex

	cfg        Config
	clock      uint64
	generation uint64
	sequence   uint64
	lockOrder  uint64

	records      map[string]*partyRecord
	readyDungeon map[string]*readyQueue
	dungeonLive  map[string]int
	dueBuckets   map[uint64][]*partyRecord
	memberIndex  map[string]*memberIndexEntry
	lockHistory  []LockRecord
	lockHead     int
	lockSize     int
	retired      []*partyRecord
	readyCount   int
	stats        Stats
}

func NewDungeonLockoutIndex(cfg Config) *DungeonLockoutIndex {
	cfg = normalizeDungeonConfig(cfg)
	return &DungeonLockoutIndex{
		cfg:          cfg,
		generation:   1,
		records:      make(map[string]*partyRecord),
		readyDungeon: make(map[string]*readyQueue),
		dungeonLive:  make(map[string]int),
		dueBuckets:   make(map[uint64][]*partyRecord),
		memberIndex:  make(map[string]*memberIndexEntry),
	}
}

func (x *DungeonLockoutIndex) Config() Config {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.cfg
}

func (x *DungeonLockoutIndex) Configure(cfg Config) error {
	if err := validateDungeonConfig(cfg); err != nil {
		return err
	}

	x.mu.Lock()
	defer x.mu.Unlock()
	x.cfg = cfg
	x.rebucketDueBucketsLocked()
	x.trimLockHistoryLocked(cfg.MaxTracked)
	return nil
}

func (x *DungeonLockoutIndex) Clock() uint64 {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.clock
}

func (x *DungeonLockoutIndex) Generation() uint64 {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.generation
}

func (x *DungeonLockoutIndex) Advance(now uint64) (AdvanceResult, error) {
	x.mu.Lock()
	defer x.mu.Unlock()

	if now < x.clock {
		return AdvanceResult{}, ErrClockRegression
	}
	return x.advanceLocked(now), nil
}

func (x *DungeonLockoutIndex) RegisterParty(seed PartySeed) (PartyStamp, error) {
	x.mu.Lock()
	defer x.mu.Unlock()

	if err := validatePartySeed(seed, x.cfg.MaxPartyMembers); err != nil {
		x.stats.Invalid++
		return PartyStamp{}, err
	}
	if _, exists := x.records[seed.PartyID]; exists {
		x.stats.Duplicates++
		return PartyStamp{}, ErrPartyExists
	}
	if len(x.records) >= x.cfg.MaxTracked {
		return PartyStamp{}, ErrCapacity
	}

	record := x.registerLocked(seed)
	return partyStamp(record), nil
}

func (x *DungeonLockoutIndex) RegisterPartyBatch(seeds []PartySeed) (BatchRegister, error) {
	x.mu.Lock()
	defer x.mu.Unlock()

	if len(seeds) == 0 {
		return BatchRegister{}, nil
	}

	seenParties := make(map[string]struct{}, len(seeds))
	for _, seed := range seeds {
		if err := validatePartySeed(seed, x.cfg.MaxPartyMembers); err != nil {
			return BatchRegister{}, err
		}
		if _, duplicate := seenParties[seed.PartyID]; duplicate {
			return BatchRegister{}, ErrDuplicateInBatch
		}
		seenParties[seed.PartyID] = struct{}{}
		if _, exists := x.records[seed.PartyID]; exists {
			return BatchRegister{}, ErrPartyExists
		}
	}
	if len(x.records)+len(seeds) > x.cfg.MaxTracked {
		return BatchRegister{}, ErrCapacity
	}

	for _, seed := range seeds {
		x.registerLocked(seed)
	}
	return BatchRegister{Registered: len(seeds)}, nil
}

func validatePartySeed(seed PartySeed, maxMembers int) error {
	if !validIdentifier(seed.PartyID, MaxPartyIDLength) {
		return ErrInvalidParty
	}
	if !validIdentifier(seed.DungeonID, MaxDungeonIDLength) {
		return ErrInvalidDungeon
	}
	if len(seed.Members) == 0 {
		return ErrInvalidMember
	}

	seenMembers := make(map[string]struct{}, len(seed.Members))
	for _, memberID := range seed.Members {
		if !validIdentifier(memberID, MaxMemberIDLength) {
			return ErrInvalidMember
		}
		if _, duplicate := seenMembers[memberID]; duplicate {
			return ErrMemberDuplicate
		}
		seenMembers[memberID] = struct{}{}
	}
	if len(seed.Members) > maxMembers {
		return ErrMemberLimit
	}
	return nil
}

func validIdentifier(value string, maxLength int) bool {
	if len(value) == 0 || len(value) > maxLength {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		switch {
		case c >= 'a' && c <= 'z':
		case c >= '0' && c <= '9':
		case c == '-' || c == '_':
		default:
			return false
		}
	}
	return true
}

func (x *DungeonLockoutIndex) registerLocked(seed PartySeed) *partyRecord {
	x.sequence++
	members := append([]string(nil), seed.Members...)
	record := &partyRecord{
		partyID:   seed.PartyID,
		dungeonID: seed.DungeonID,
		members:   members,
		sequence:  x.sequence,
		ready:     true,
		dueSlot:   -1,
	}

	x.records[record.partyID] = record
	x.dungeonLive[record.dungeonID]++
	x.appendReadyLocked(record)

	for _, memberID := range record.members {
		entry := x.memberIndex[memberID]
		if entry == nil {
			entry = &memberIndexEntry{}
			x.memberIndex[memberID] = entry
		}
		entry.partyCount++
	}

	x.stats.Registrations++
	return record
}

func partyStamp(record *partyRecord) PartyStamp {
	return PartyStamp{
		PartyID:   record.partyID,
		DungeonID: record.dungeonID,
		Members:   len(record.members),
		Sequence:  record.sequence,
		ReadyAt:   record.readyAt,
		Ready:     record.ready,
		Locks:     record.locks,
	}
}

func (x *DungeonLockoutIndex) Lock(partyID string) (LockResult, error) {
	x.mu.Lock()
	defer x.mu.Unlock()

	record := x.records[partyID]
	if record == nil {
		x.stats.LockRejects++
		return LockResult{}, ErrPartyUnknown
	}
	if !record.ready {
		x.stats.LockRejects++
		return LockResult{}, ErrPartyLocked
	}
	if err := x.checkMembersFreeLocked(record); err != nil {
		x.stats.LockRejects++
		return LockResult{}, err
	}

	clock := x.clock
	readyAt := x.lockReadyAt(clock)
	return x.applyLockAtLocked(record, clock, readyAt), nil
}

func (x *DungeonLockoutIndex) LockBatch(partyIDs []string) (BatchLock, error) {
	x.mu.Lock()
	defer x.mu.Unlock()

	if len(partyIDs) == 0 {
		return BatchLock{Generation: x.generation}, nil
	}

	seenParties := make(map[string]struct{}, len(partyIDs))
	records := make([]*partyRecord, 0, len(partyIDs))
	batchMembers := make(map[string]*partyRecord, len(partyIDs)*2)

	for _, partyID := range partyIDs {
		if _, duplicate := seenParties[partyID]; duplicate {
			return BatchLock{}, ErrDuplicateInBatch
		}
		seenParties[partyID] = struct{}{}

		record := x.records[partyID]
		if record == nil {
			return BatchLock{}, ErrPartyUnknown
		}
		if !record.ready {
			return BatchLock{}, ErrPartyLocked
		}
		if err := x.checkMembersFreeLocked(record); err != nil {
			return BatchLock{}, err
		}
		for _, memberID := range record.members {
			if owner, shared := batchMembers[memberID]; shared && owner != record {
				return BatchLock{}, ErrMemberBusy
			}
			batchMembers[memberID] = record
		}
		records = append(records, record)
	}

	clock := x.clock
	readyAt := x.lockReadyAt(clock)
	for _, record := range records {
		x.applyLockAtLocked(record, clock, readyAt)
	}
	return BatchLock{Locked: len(records), ReadyAt: readyAt, Generation: x.generation}, nil
}

func (x *DungeonLockoutIndex) checkMembersFreeLocked(record *partyRecord) error {
	for _, memberID := range record.members {
		entry := x.memberIndex[memberID]
		if entry != nil && entry.lockedBy != nil && entry.lockedBy != record {
			return ErrMemberBusy
		}
	}
	return nil
}

func (x *DungeonLockoutIndex) lockReadyAt(clock uint64) uint64 {
	ticks := uint64(x.cfg.LockoutTicks)
	if clock > ^uint64(0)-ticks {
		return ^uint64(0)
	}
	return clock + ticks
}

func (x *DungeonLockoutIndex) applyLockAtLocked(record *partyRecord, clock, readyAt uint64) LockResult {
	x.removeReadyLocked(record)

	record.ready = false
	record.readyAt = readyAt
	record.locks++
	x.lockOrder++
	order := x.lockOrder

	x.addDueLocked(record, readyAt)
	x.lockMembersLocked(record, readyAt)
	x.appendLockHistoryLocked(LockRecord{
		PartyID:   record.partyID,
		DungeonID: record.dungeonID,
		Order:     order,
		Clock:     clock,
		ReadyAt:   readyAt,
	})
	x.stats.Locks++

	return LockResult{
		PartyID:    record.partyID,
		DungeonID:  record.dungeonID,
		Members:    len(record.members),
		Clock:      clock,
		ReadyAt:    readyAt,
		Locks:      record.locks,
		Order:      order,
		Generation: x.generation,
	}
}

func (x *DungeonLockoutIndex) lockMembersLocked(record *partyRecord, readyAt uint64) {
	for _, memberID := range record.members {
		entry := x.memberIndex[memberID]
		if entry == nil {
			entry = &memberIndexEntry{}
			x.memberIndex[memberID] = entry
		}
		entry.lockedBy = record
		entry.lockedUntil = readyAt
	}
}

func (x *DungeonLockoutIndex) releaseMembersLocked(record *partyRecord) {
	for _, memberID := range record.members {
		entry := x.memberIndex[memberID]
		if entry != nil && entry.lockedBy == record {
			entry.lockedBy = nil
			entry.lockedUntil = 0
		}
	}
}

func (x *DungeonLockoutIndex) Status(partyID string) (PartyStatus, error) {
	x.mu.Lock()
	defer x.mu.Unlock()

	record := x.records[partyID]
	if record == nil {
		return PartyStatus{}, ErrPartyUnknown
	}
	return partyStamp(record), nil
}

func (x *DungeonLockoutIndex) ReadyAt(partyID string) (uint64, error) {
	x.mu.Lock()
	defer x.mu.Unlock()

	record := x.records[partyID]
	if record == nil {
		return 0, ErrPartyUnknown
	}
	return record.readyAt, nil
}

func (x *DungeonLockoutIndex) Remaining(partyID string) (uint64, error) {
	x.mu.Lock()
	defer x.mu.Unlock()

	record := x.records[partyID]
	if record == nil {
		return 0, ErrPartyUnknown
	}
	if record.ready || record.readyAt <= x.clock {
		return 0, nil
	}
	return record.readyAt - x.clock, nil
}

func (x *DungeonLockoutIndex) ReadyInDungeon(dungeonID string, limit int) ([]ReadyParty, error) {
	if limit <= 0 {
		return []ReadyParty{}, nil
	}

	x.mu.Lock()
	defer x.mu.Unlock()

	if x.dungeonLive[dungeonID] == 0 {
		return nil, ErrDungeonUnknown
	}
	queue := x.readyDungeon[dungeonID]
	if queue == nil || queue.size == 0 {
		return []ReadyParty{}, nil
	}

	count := min(limit, queue.size)
	result := make([]ReadyParty, 0, count)
	for record := queue.head; record != nil && len(result) < limit; record = record.readyNext {
		result = append(result, ReadyParty{
			PartyID:   record.partyID,
			DungeonID: record.dungeonID,
			ReadyAt:   record.readyAt,
		})
	}
	return result, nil
}

func (x *DungeonLockoutIndex) MembersOf(partyID string) ([]string, error) {
	x.mu.Lock()
	defer x.mu.Unlock()

	record := x.records[partyID]
	if record == nil {
		return nil, ErrPartyUnknown
	}
	return append([]string(nil), record.members...), nil
}

func (x *DungeonLockoutIndex) MemberReport(memberID string) (MemberStamp, error) {
	x.mu.Lock()
	defer x.mu.Unlock()

	entry := x.memberIndex[memberID]
	if entry == nil || entry.partyCount == 0 {
		return MemberStamp{}, ErrMemberUnknown
	}
	report := MemberStamp{
		MemberID: memberID,
		Parties:  entry.partyCount,
		Locked:   entry.lockedBy != nil,
	}
	if entry.lockedBy != nil {
		report.LockedBy = entry.lockedBy.partyID
		report.LockedUntil = entry.lockedUntil
	}
	return report, nil
}

func (x *DungeonLockoutIndex) NextDue() (PartyDue, error) {
	x.mu.Lock()
	defer x.mu.Unlock()

	var best *partyRecord
	for _, bucket := range x.dueBuckets {
		for _, record := range bucket {
			if record == nil || record.ready {
				continue
			}
			if best == nil || record.readyAt < best.readyAt ||
				(record.readyAt == best.readyAt && record.sequence < best.sequence) {
				best = record
			}
		}
	}
	if best == nil {
		return PartyDue{}, ErrNoDue
	}
	return PartyDue{
		PartyID:   best.partyID,
		DungeonID: best.dungeonID,
		ReadyAt:   best.readyAt,
		Sequence:  best.sequence,
	}, nil
}

func (x *DungeonLockoutIndex) DungeonReport(dungeonID string) (DungeonStamp, error) {
	x.mu.Lock()
	defer x.mu.Unlock()

	registered := x.dungeonLive[dungeonID]
	if registered == 0 {
		return DungeonStamp{}, ErrDungeonUnknown
	}
	report := DungeonStamp{DungeonID: dungeonID, Registered: registered}
	if queue := x.readyDungeon[dungeonID]; queue != nil {
		report.Ready = queue.size
	}
	report.Locked = registered - report.Ready
	for _, record := range x.records {
		if record.dungeonID == dungeonID {
			report.Locks += record.locks
		}
	}
	return report, nil
}

func (x *DungeonLockoutIndex) RecentLocks(limit int) ([]LockRecord, error) {
	x.mu.Lock()
	defer x.mu.Unlock()

	ordered := x.orderedLockHistoryLocked()
	if limit <= 0 || len(ordered) == 0 {
		return []LockRecord{}, nil
	}
	count := min(limit, len(ordered))
	result := make([]LockRecord, 0, count)
	for i := 0; i < count; i++ {
		result = append(result, ordered[len(ordered)-1-i])
	}
	return result, nil
}

func (x *DungeonLockoutIndex) Retire(partyID string) (PartyStamp, error) {
	x.mu.Lock()
	defer x.mu.Unlock()

	record := x.records[partyID]
	if record == nil {
		return PartyStamp{}, ErrPartyUnknown
	}
	stamp := partyStamp(record)

	delete(x.records, partyID)
	x.dungeonLive[record.dungeonID]--
	if x.dungeonLive[record.dungeonID] <= 0 {
		delete(x.dungeonLive, record.dungeonID)
	}

	if record.ready {
		x.removeReadyLocked(record)
	} else {
		x.removeDueLocked(record)
		x.releaseMembersLocked(record)
	}
	x.removePartyMemberCountsLocked(record)

	record.readyPrev = nil
	record.readyNext = nil
	record.dueKey = 0
	record.dueSlot = -1
	x.retired = append(x.retired, record)
	x.stats.Retired++
	return stamp, nil
}

func (x *DungeonLockoutIndex) RotateIndex() (IndexStamp, error) {
	x.mu.Lock()
	defer x.mu.Unlock()

	x.generation++
	return x.indexStampLocked(), nil
}

func (x *DungeonLockoutIndex) Compact() (CompactResult, error) {
	x.mu.Lock()
	defer x.mu.Unlock()

	freed := min(x.cfg.CompactBatch, len(x.retired))
	for i := 0; i < freed; i++ {
		x.retired[i] = nil
	}
	x.retired = x.retired[freed:]
	if len(x.retired) == 0 {
		x.retired = nil
	}

	x.cleanupIndexesLocked()
	x.stats.Compactions++

	return CompactResult{
		Freed:     freed,
		Remaining: len(x.retired),
		Tracked:   len(x.records),
		Buckets:   len(x.dueBuckets),
	}, nil
}

func (x *DungeonLockoutIndex) Capacity() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.cfg.MaxTracked
}

func (x *DungeonLockoutIndex) TrackedCount() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return len(x.records)
}

func (x *DungeonLockoutIndex) ReadyCount() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.readyCount
}

func (x *DungeonLockoutIndex) LockedCount() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return len(x.records) - x.readyCount
}

func (x *DungeonLockoutIndex) Stats() Stats {
	x.mu.Lock()
	defer x.mu.Unlock()

	stats := x.stats
	stats.Clock = x.clock
	stats.Generation = x.generation
	stats.Tracked = len(x.records)
	stats.Ready = x.readyCount
	stats.Locked = stats.Tracked - stats.Ready
	return stats
}

func (x *DungeonLockoutIndex) indexStampLocked() IndexStamp {
	return IndexStamp{
		Generation: x.generation,
		Clock:      x.clock,
		Tracked:    len(x.records),
		Ready:      x.readyCount,
		Locked:     len(x.records) - x.readyCount,
	}
}

func (x *DungeonLockoutIndex) advanceLocked(now uint64) AdvanceResult {
	x.clock = now
	x.stats.Advanced++

	nowBucket := x.dueBucketKey(now)
	keys := make([]uint64, 0, len(x.dueBuckets))
	for key := range x.dueBuckets {
		if key <= nowBucket {
			keys = append(keys, key)
		}
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })

	result := AdvanceResult{Clock: now}
	activated := make([]*partyRecord, 0)
	for _, key := range keys {
		bucket := x.dueBuckets[key]
		if len(bucket) == 0 {
			delete(x.dueBuckets, key)
			continue
		}
		delete(x.dueBuckets, key)

		due := make([]*partyRecord, 0, len(bucket))
		future := make([]*partyRecord, 0, len(bucket))
		for _, record := range bucket {
			if record == nil {
				continue
			}
			record.dueSlot = -1
			if !record.ready && record.readyAt <= now {
				due = append(due, record)
			} else {
				future = append(future, record)
			}
		}

		bucketActivated := 0
		for _, record := range due {
			record.dueKey = 0
			record.dueSlot = -1
			bucketActivated++
			activated = append(activated, record)
		}
		for _, record := range future {
			x.addDueLocked(record, record.readyAt)
		}
		if bucketActivated > 0 {
			result.Buckets++
		}
	}

	sort.Slice(activated, func(i, j int) bool {
		if activated[i].readyAt != activated[j].readyAt {
			return activated[i].readyAt < activated[j].readyAt
		}
		return activated[i].sequence < activated[j].sequence
	})
	for _, record := range activated {
		x.appendReadyLocked(record)
		x.releaseMembersLocked(record)
		result.Activated++
		x.stats.Activated++
	}
	return result
}

func (x *DungeonLockoutIndex) appendReadyLocked(record *partyRecord) {
	queue := x.readyDungeon[record.dungeonID]
	if queue == nil {
		queue = &readyQueue{}
		x.readyDungeon[record.dungeonID] = queue
	}

	record.readyPrev = queue.tail
	record.readyNext = nil
	if queue.tail != nil {
		queue.tail.readyNext = record
	} else {
		queue.head = record
	}
	queue.tail = record
	queue.size++
	record.ready = true
	x.readyCount++
}

func (x *DungeonLockoutIndex) removeReadyLocked(record *partyRecord) {
	queue := x.readyDungeon[record.dungeonID]
	if queue == nil {
		record.ready = false
		return
	}

	if record.readyPrev != nil {
		record.readyPrev.readyNext = record.readyNext
	} else if queue.head == record {
		queue.head = record.readyNext
	}
	if record.readyNext != nil {
		record.readyNext.readyPrev = record.readyPrev
	} else if queue.tail == record {
		queue.tail = record.readyPrev
	}

	record.readyPrev = nil
	record.readyNext = nil
	queue.size--
	x.readyCount--
	record.ready = false
	if queue.size == 0 {
		delete(x.readyDungeon, record.dungeonID)
	}
}

func (x *DungeonLockoutIndex) dueBucketKey(readyAt uint64) uint64 {
	return readyAt / uint64(x.cfg.BucketSpan)
}

func (x *DungeonLockoutIndex) addDueLocked(record *partyRecord, readyAt uint64) {
	key := x.dueBucketKey(readyAt)
	bucket, exists := x.dueBuckets[key]

	if !exists && len(x.dueBuckets) >= x.cfg.MaxBuckets {
		minKey := uint64(0)
		found := false
		for candidate := range x.dueBuckets {
			if !found || candidate < minKey {
				minKey = candidate
				found = true
			}
		}
		if !found {
			bucket = nil
		} else if key < minKey {
			oldBucket := x.dueBuckets[minKey]
			delete(x.dueBuckets, minKey)
			merged := make([]*partyRecord, 0, len(oldBucket)+1)
			for _, oldRecord := range oldBucket {
				oldRecord.dueKey = key
				oldRecord.dueSlot = len(merged)
				merged = append(merged, oldRecord)
			}
			x.dueBuckets[key] = merged
			bucket = merged
		} else {
			key = minKey
			bucket = x.dueBuckets[key]
		}
	}

	if bucket == nil {
		bucket = make([]*partyRecord, 0, 1)
	}
	record.dueKey = key
	record.dueSlot = len(bucket)
	bucket = append(bucket, record)
	x.dueBuckets[key] = bucket
}

func (x *DungeonLockoutIndex) removeDueLocked(record *partyRecord) {
	key := record.dueKey
	bucket := x.dueBuckets[key]
	if bucket == nil {
		for candidateKey, candidateBucket := range x.dueBuckets {
			for _, candidate := range candidateBucket {
				if candidate == record {
					key = candidateKey
					bucket = candidateBucket
					break
				}
			}
			if bucket != nil {
				break
			}
		}
	}
	if len(bucket) == 0 {
		record.dueKey = 0
		record.dueSlot = -1
		return
	}

	slot := record.dueSlot
	if slot < 0 || slot >= len(bucket) || bucket[slot] != record {
		slot = -1
		for index, candidate := range bucket {
			if candidate == record {
				slot = index
				break
			}
		}
	}
	if slot < 0 {
		record.dueKey = 0
		record.dueSlot = -1
		return
	}

	last := len(bucket) - 1
	if slot != last {
		bucket[slot] = bucket[last]
		bucket[slot].dueSlot = slot
	}
	bucket[last] = nil
	bucket = bucket[:last]
	record.dueKey = 0
	record.dueSlot = -1

	if len(bucket) == 0 {
		delete(x.dueBuckets, key)
	} else {
		x.dueBuckets[key] = bucket
	}
}

func (x *DungeonLockoutIndex) rebucketDueBucketsLocked() {
	oldBuckets := x.dueBuckets
	x.dueBuckets = make(map[uint64][]*partyRecord)
	for _, bucket := range oldBuckets {
		for _, record := range bucket {
			if record == nil || record.ready {
				continue
			}
			record.dueSlot = -1
			x.addDueLocked(record, record.readyAt)
		}
	}
}

func (x *DungeonLockoutIndex) removePartyMemberCountsLocked(record *partyRecord) {
	for _, memberID := range record.members {
		entry := x.memberIndex[memberID]
		if entry == nil {
			continue
		}
		entry.partyCount--
		if entry.partyCount <= 0 {
			delete(x.memberIndex, memberID)
		}
	}
}

func (x *DungeonLockoutIndex) cleanupIndexesLocked() {
	for dungeonID, queue := range x.readyDungeon {
		if queue == nil || queue.size == 0 || queue.head == nil || queue.tail == nil {
			delete(x.readyDungeon, dungeonID)
		}
	}
	for key, bucket := range x.dueBuckets {
		if len(bucket) == 0 {
			delete(x.dueBuckets, key)
		}
	}
}

func (x *DungeonLockoutIndex) appendLockHistoryLocked(record LockRecord) {
	maxTracked := x.cfg.MaxTracked
	if maxTracked <= 0 {
		maxTracked = DefaultMaxTracked
	}

	if x.lockSize < maxTracked {
		x.lockHistory = append(x.lockHistory, record)
		x.lockSize = len(x.lockHistory)
		if x.lockSize == 1 {
			x.lockHead = 0
		}
		return
	}

	if len(x.lockHistory) != maxTracked {
		x.trimLockHistoryLocked(maxTracked)
		x.lockHistory = append(x.lockHistory, record)
		x.lockSize = len(x.lockHistory)
		return
	}

	x.lockHistory[x.lockHead] = record
	x.lockHead = (x.lockHead + 1) % maxTracked
}

func (x *DungeonLockoutIndex) trimLockHistoryLocked(maxTracked int) {
	ordered := x.orderedLockHistoryLocked()
	if len(ordered) > maxTracked {
		ordered = ordered[len(ordered)-maxTracked:]
	}
	x.lockHistory = append([]LockRecord(nil), ordered...)
	x.lockHead = 0
	x.lockSize = len(x.lockHistory)
}

func (x *DungeonLockoutIndex) orderedLockHistoryLocked() []LockRecord {
	if x.lockSize == 0 {
		return nil
	}
	if x.lockHead == 0 || len(x.lockHistory) == x.lockSize {
		return x.lockHistory[:x.lockSize]
	}
	ordered := make([]LockRecord, 0, x.lockSize)
	for i := 0; i < x.lockSize; i++ {
		index := (x.lockHead + i) % len(x.lockHistory)
		ordered = append(ordered, x.lockHistory[index])
	}
	return ordered
}

func normalizeDungeonConfig(cfg Config) Config {
	if cfg.LockoutTicks <= 0 {
		cfg.LockoutTicks = DefaultLockoutTicks
	}
	if cfg.LockoutTicks > MaxLockoutTicks {
		cfg.LockoutTicks = MaxLockoutTicks
	}
	if cfg.MaxTracked <= 0 {
		cfg.MaxTracked = DefaultMaxTracked
	}
	if cfg.MaxTracked > MaxTrackedParties {
		cfg.MaxTracked = MaxTrackedParties
	}
	if cfg.MaxPartyMembers <= 0 {
		cfg.MaxPartyMembers = DefaultMaxPartyMembers
	}
	if cfg.MaxPartyMembers > MaxPartyMembersLimit {
		cfg.MaxPartyMembers = MaxPartyMembersLimit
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

func validateDungeonConfig(cfg Config) error {
	if cfg.LockoutTicks < 1 || cfg.LockoutTicks > MaxLockoutTicks {
		return ErrBadConfig
	}
	if cfg.MaxTracked < 1 || cfg.MaxTracked > MaxTrackedParties {
		return ErrBadConfig
	}
	if cfg.MaxPartyMembers < 1 || cfg.MaxPartyMembers > MaxPartyMembersLimit {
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

func (x *DungeonLockoutIndex) Verify() error {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.verifyLocked()
}

func (x *DungeonLockoutIndex) verifyLocked() error {
	if x.stats.Registrations != x.sequence {
		return fmt.Errorf("%w: registration counter/sequence mismatch", ErrInconsistent)
	}
	if x.stats.Locks != x.lockOrder {
		return fmt.Errorf("%w: lock counter/order mismatch", ErrInconsistent)
	}
	if x.lockSize > x.cfg.MaxTracked || x.lockSize > len(x.lockHistory) {
		return fmt.Errorf("%w: lock history bound mismatch", ErrInconsistent)
	}
	if len(x.dueBuckets) > x.cfg.MaxBuckets {
		return fmt.Errorf("%w: too many due buckets", ErrInconsistent)
	}

	sequences := make(map[uint64]struct{}, len(x.records)+len(x.retired))
	livePointers := make(map[*partyRecord]struct{}, len(x.records))
	for partyID, record := range x.records {
		if record == nil || record.partyID != partyID {
			return fmt.Errorf("%w: ledger key/record mismatch", ErrInconsistent)
		}
		if _, exists := sequences[record.sequence]; exists {
			return fmt.Errorf("%w: duplicate registration sequence", ErrInconsistent)
		}
		sequences[record.sequence] = struct{}{}
		livePointers[record] = struct{}{}
		if !validIdentifier(record.partyID, MaxPartyIDLength) ||
			!validIdentifier(record.dungeonID, MaxDungeonIDLength) ||
			record.sequence == 0 || len(record.members) == 0 || len(record.members) > MaxPartyMembersLimit {
			return fmt.Errorf("%w: invalid ledger record", ErrInconsistent)
		}
		memberSeen := make(map[string]struct{}, len(record.members))
		for _, memberID := range record.members {
			if !validIdentifier(memberID, MaxMemberIDLength) {
				return fmt.Errorf("%w: invalid member in ledger", ErrInconsistent)
			}
			if _, duplicate := memberSeen[memberID]; duplicate {
				return fmt.Errorf("%w: duplicate roster member", ErrInconsistent)
			}
			memberSeen[memberID] = struct{}{}
		}
	}

	readyMembership := make(map[*partyRecord]int)
	readyTotal := 0
	for dungeonID, queue := range x.readyDungeon {
		if queue == nil || queue.head == nil || queue.tail == nil || queue.size <= 0 {
			return fmt.Errorf("%w: empty ready queue", ErrInconsistent)
		}
		var previous *partyRecord
		count := 0
		for record := queue.head; record != nil; record = record.readyNext {
			count++
			readyTotal++
			if record.dungeonID != dungeonID || !record.ready {
				return fmt.Errorf("%w: ready record wrong dungeon/state", ErrInconsistent)
			}
			if record.readyPrev != previous {
				return fmt.Errorf("%w: broken ready previous link", ErrInconsistent)
			}
			if previous != nil && previous.readyNext != record {
				return fmt.Errorf("%w: broken ready next link", ErrInconsistent)
			}
			readyMembership[record]++
			previous = record
		}
		if count != queue.size || queue.tail != previous || queue.head.readyPrev != nil || queue.tail.readyNext != nil {
			return fmt.Errorf("%w: ready queue accounting mismatch", ErrInconsistent)
		}
	}

	dueMembership := make(map[*partyRecord]int)
	for key, bucket := range x.dueBuckets {
		if len(bucket) == 0 {
			return fmt.Errorf("%w: empty due bucket", ErrInconsistent)
		}
		for _, record := range bucket {
			if record == nil || record.ready || record.readyAt == 0 {
				return fmt.Errorf("%w: due record wrong state", ErrInconsistent)
			}
			if record.dueKey != key {
				return fmt.Errorf("%w: due bucket key/slot mismatch", ErrInconsistent)
			}
			dueMembership[record]++
		}
	}

	for _, record := range x.records {
		if record.ready {
			if readyMembership[record] != 1 || dueMembership[record] != 0 {
				return fmt.Errorf("%w: ready index membership mismatch", ErrInconsistent)
			}
		} else {
			if readyMembership[record] != 0 || dueMembership[record] != 1 {
				return fmt.Errorf("%w: due index membership mismatch", ErrInconsistent)
			}
		}
	}
	for record, count := range readyMembership {
		if count != 1 {
			return fmt.Errorf("%w: duplicate ready membership", ErrInconsistent)
		}
		if _, live := livePointers[record]; !live {
			return fmt.Errorf("%w: ready index points outside ledger", ErrInconsistent)
		}
	}
	for record, count := range dueMembership {
		if count != 1 {
			return fmt.Errorf("%w: duplicate due membership", ErrInconsistent)
		}
		if _, live := livePointers[record]; !live {
			return fmt.Errorf("%w: due index points outside ledger", ErrInconsistent)
		}
	}
	if readyTotal != x.readyCount {
		return fmt.Errorf("%w: ready gauge mismatch", ErrInconsistent)
	}

	dungeonCounts := make(map[string]int)
	for _, record := range x.records {
		dungeonCounts[record.dungeonID]++
	}
	if len(dungeonCounts) != len(x.dungeonLive) {
		return fmt.Errorf("%w: dungeon account map mismatch", ErrInconsistent)
	}
	for dungeonID, count := range dungeonCounts {
		if x.dungeonLive[dungeonID] != count {
			return fmt.Errorf("%w: dungeon count mismatch", ErrInconsistent)
		}
	}

	expectedMembers := make(map[string]map[string]struct{})
	for _, record := range x.records {
		for _, memberID := range record.members {
			parties := expectedMembers[memberID]
			if parties == nil {
				parties = make(map[string]struct{})
				expectedMembers[memberID] = parties
			}
			parties[record.partyID] = struct{}{}
		}
	}
	if len(expectedMembers) != len(x.memberIndex) {
		return fmt.Errorf("%w: member index size mismatch", ErrInconsistent)
	}
	for memberID, expectedParties := range expectedMembers {
		entry := x.memberIndex[memberID]
		if entry == nil || entry.partyCount != len(expectedParties) {
			return fmt.Errorf("%w: member membership mismatch", ErrInconsistent)
		}
		if entry.lockedBy != nil {
			owner := entry.lockedBy
			if _, live := livePointers[owner]; !live || owner.ready {
				return fmt.Errorf("%w: member lock owner invalid", ErrInconsistent)
			}
			if entry.lockedUntil != owner.readyAt {
				return fmt.Errorf("%w: member lock deadline mismatch", ErrInconsistent)
			}
			owned := false
			for _, member := range owner.members {
				if member == memberID {
					owned = true
					break
				}
			}
			if !owned {
				return fmt.Errorf("%w: member lock owner roster mismatch", ErrInconsistent)
			}
		} else if entry.lockedUntil != 0 {
			return fmt.Errorf("%w: unlocked member has deadline", ErrInconsistent)
		}
	}
	for _, record := range x.records {
		if record.ready {
			continue
		}
		for _, memberID := range record.members {
			entry := x.memberIndex[memberID]
			if entry == nil || entry.lockedBy != record || entry.lockedUntil != record.readyAt {
				return fmt.Errorf("%w: locked party member occupancy mismatch", ErrInconsistent)
			}
		}
	}

	for _, shell := range x.retired {
		if shell == nil {
			return fmt.Errorf("%w: nil retired shell", ErrInconsistent)
		}
		if _, live := livePointers[shell]; live {
			return fmt.Errorf("%w: retired shell still in ledger", ErrInconsistent)
		}
		if _, exists := sequences[shell.sequence]; exists {
			return fmt.Errorf("%w: retired sequence collides with live sequence", ErrInconsistent)
		}
		sequences[shell.sequence] = struct{}{}
	}
	return nil
}

const (
	snapshotMagic   = "gsb/batch68-go-game-dungeon-lockout-index/snapshot"
	snapshotVersion = 1
)

type snapshotEnvelope struct {
	Magic    string          `json:"magic"`
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	Payload  json.RawMessage `json:"payload"`
}

type snapshotParty struct {
	PartyID   string   `json:"party_id"`
	DungeonID string   `json:"dungeon_id"`
	Members   []string `json:"members"`
	Sequence  uint64   `json:"sequence"`
	ReadyAt   uint64   `json:"ready_at"`
	Ready     bool     `json:"ready"`
	Locks     uint64   `json:"locks"`
	DueKey    uint64   `json:"due_key,omitempty"`
}

type snapshotMember struct {
	MemberID    string `json:"member_id"`
	PartyCount  int    `json:"party_count"`
	LockedBy    string `json:"locked_by"`
	LockedUntil uint64 `json:"locked_until"`
}

type snapshotData struct {
	Config        Config                    `json:"config"`
	Clock         uint64                    `json:"clock"`
	Generation    uint64                    `json:"generation"`
	Sequence      uint64                    `json:"sequence"`
	LockOrder     uint64                    `json:"lock_order"`
	Live          []snapshotParty           `json:"live"`
	Retired       []snapshotParty           `json:"retired"`
	ReadyDungeons map[string][]string       `json:"ready_dungeons"`
	DueBuckets    map[uint64][]string       `json:"due_buckets"`
	Members       map[string]snapshotMember `json:"members"`
	Locks         []LockRecord              `json:"locks"`
	Stats         Stats                     `json:"stats"`
}

type restoredSnapshot struct {
	cfg          Config
	clock        uint64
	generation   uint64
	sequence     uint64
	lockOrder    uint64
	records      map[string]*partyRecord
	readyDungeon map[string]*readyQueue
	dungeonLive  map[string]int
	dueBuckets   map[uint64][]*partyRecord
	memberIndex  map[string]*memberIndexEntry
	lockHistory  []LockRecord
	lockHead     int
	lockSize     int
	retired      []*partyRecord
	readyCount   int
	stats        Stats
}

func (x *DungeonLockoutIndex) Snapshot() ([]byte, error) {
	x.mu.Lock()
	defer x.mu.Unlock()

	liveRecords := make([]*partyRecord, 0, len(x.records))
	for _, record := range x.records {
		liveRecords = append(liveRecords, record)
	}
	sort.Slice(liveRecords, func(i, j int) bool {
		return liveRecords[i].sequence < liveRecords[j].sequence
	})

	live := make([]snapshotParty, 0, len(liveRecords))
	for _, record := range liveRecords {
		live = append(live, snapshotParty{
			PartyID:   record.partyID,
			DungeonID: record.dungeonID,
			Members:   append([]string(nil), record.members...),
			Sequence:  record.sequence,
			ReadyAt:   record.readyAt,
			Ready:     record.ready,
			Locks:     record.locks,
			DueKey:    record.dueKey,
		})
	}

	retired := make([]snapshotParty, 0, len(x.retired))
	for _, record := range x.retired {
		if record == nil {
			continue
		}
		retired = append(retired, snapshotParty{
			PartyID:   record.partyID,
			DungeonID: record.dungeonID,
			Members:   append([]string(nil), record.members...),
			Sequence:  record.sequence,
			ReadyAt:   record.readyAt,
			Ready:     record.ready,
			Locks:     record.locks,
		})
	}

	readyDungeons := make(map[string][]string, len(x.readyDungeon))
	for dungeonID, queue := range x.readyDungeon {
		ids := make([]string, 0, queue.size)
		for record := queue.head; record != nil; record = record.readyNext {
			ids = append(ids, record.partyID)
		}
		readyDungeons[dungeonID] = ids
	}

	dueBuckets := make(map[uint64][]string, len(x.dueBuckets))
	for key, bucket := range x.dueBuckets {
		ids := make([]string, 0, len(bucket))
		for _, record := range bucket {
			if record != nil {
				ids = append(ids, record.partyID)
			}
		}
		dueBuckets[key] = ids
	}

	members := make(map[string]snapshotMember, len(x.memberIndex))
	for memberID, entry := range x.memberIndex {
		item := snapshotMember{
			MemberID:   memberID,
			PartyCount: entry.partyCount,
		}
		if entry.lockedBy != nil {
			item.LockedBy = entry.lockedBy.partyID
			item.LockedUntil = entry.lockedUntil
		}
		members[memberID] = item
	}

	stats := x.stats
	stats.Clock = x.clock
	stats.Generation = x.generation
	stats.Tracked = len(x.records)
	stats.Ready = x.readyCount
	stats.Locked = stats.Tracked - stats.Ready

	payload := snapshotData{
		Config:        x.cfg,
		Clock:         x.clock,
		Generation:    x.generation,
		Sequence:      x.sequence,
		LockOrder:     x.lockOrder,
		Live:          live,
		Retired:       retired,
		ReadyDungeons: readyDungeons,
		DueBuckets:    dueBuckets,
		Members:       members,
		Locks:         x.orderedLockHistoryLocked(),
		Stats:         stats,
	}
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	checksum := sha256.Sum256(payloadBytes)
	envelope := snapshotEnvelope{
		Magic:    snapshotMagic,
		Version:  snapshotVersion,
		Checksum: hex.EncodeToString(checksum[:]),
		Payload:  payloadBytes,
	}
	return json.Marshal(envelope)
}

func (x *DungeonLockoutIndex) Restore(data []byte) error {
	state, err := decodeDungeonSnapshot(data)
	if err != nil {
		return err
	}

	x.mu.Lock()
	defer x.mu.Unlock()
	x.replaceRestoredSnapshotLocked(state)
	x.stats.Restores++
	return nil
}

func (x *DungeonLockoutIndex) replaceRestoredSnapshotLocked(state *restoredSnapshot) {
	x.cfg = state.cfg
	x.clock = state.clock
	x.generation = state.generation
	x.sequence = state.sequence
	x.lockOrder = state.lockOrder
	x.records = state.records
	x.readyDungeon = state.readyDungeon
	x.dungeonLive = state.dungeonLive
	x.dueBuckets = state.dueBuckets
	x.memberIndex = state.memberIndex
	x.lockHistory = state.lockHistory
	x.lockHead = state.lockHead
	x.lockSize = state.lockSize
	x.retired = state.retired
	x.readyCount = state.readyCount
	x.stats = state.stats
}

func decodeDungeonSnapshot(data []byte) (*restoredSnapshot, error) {
	badSnapshot := func(format string, args ...any) error {
		return fmt.Errorf("%w: %s", ErrBadSnapshot, fmt.Sprintf(format, args...))
	}

	if len(data) == 0 {
		return nil, badSnapshot("empty image")
	}
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, badSnapshot("envelope: %v", err)
	}
	if envelope.Magic != snapshotMagic || envelope.Version != snapshotVersion || len(envelope.Payload) == 0 {
		return nil, badSnapshot("unknown magic or version")
	}
	checksum := sha256.Sum256(envelope.Payload)
	if envelope.Checksum != hex.EncodeToString(checksum[:]) {
		return nil, badSnapshot("checksum mismatch")
	}

	var snapshot snapshotData
	if err := json.Unmarshal(envelope.Payload, &snapshot); err != nil {
		return nil, badSnapshot("payload: %v", err)
	}
	if err := validateDungeonConfig(snapshot.Config); err != nil {
		return nil, badSnapshot("configuration")
	}
	if snapshot.Generation == 0 || snapshot.Clock != snapshot.Stats.Clock || snapshot.Generation != snapshot.Stats.Generation {
		return nil, badSnapshot("clock/generation accounting")
	}
	if snapshot.Stats.Registrations != snapshot.Sequence || snapshot.Stats.Locks != snapshot.LockOrder {
		return nil, badSnapshot("sequence/counter accounting")
	}
	if len(snapshot.Locks) > snapshot.Config.MaxTracked {
		return nil, badSnapshot("lock history bound")
	}
	if len(snapshot.DueBuckets) > snapshot.Config.MaxBuckets {
		return nil, badSnapshot("due bucket bound")
	}

	seenSequences := make(map[uint64]struct{})
	newRecord := func(item snapshotParty, live bool) (*partyRecord, error) {
		if !validIdentifier(item.PartyID, MaxPartyIDLength) ||
			!validIdentifier(item.DungeonID, MaxDungeonIDLength) ||
			item.Sequence == 0 || len(item.Members) == 0 || len(item.Members) > MaxPartyMembersLimit {
			return nil, badSnapshot("invalid party record")
		}
		memberSeen := make(map[string]struct{}, len(item.Members))
		for _, memberID := range item.Members {
			if !validIdentifier(memberID, MaxMemberIDLength) {
				return nil, badSnapshot("invalid member record")
			}
			if _, duplicate := memberSeen[memberID]; duplicate {
				return nil, badSnapshot("duplicate snapshot member")
			}
			memberSeen[memberID] = struct{}{}
		}
		if _, exists := seenSequences[item.Sequence]; exists {
			return nil, badSnapshot("duplicate registration sequence")
		}
		seenSequences[item.Sequence] = struct{}{}
		return &partyRecord{
			partyID:   item.PartyID,
			dungeonID: item.DungeonID,
			members:   append([]string(nil), item.Members...),
			sequence:  item.Sequence,
			readyAt:   item.ReadyAt,
			ready:     item.Ready,
			locks:     item.Locks,
			dueKey:    item.DueKey,
			dueSlot:   -1,
		}, nil
	}

	records := make(map[string]*partyRecord, len(snapshot.Live))
	for _, item := range snapshot.Live {
		record, err := newRecord(item, true)
		if err != nil {
			return nil, err
		}
		if _, exists := records[record.partyID]; exists {
			return nil, badSnapshot("duplicate live party id")
		}
		records[record.partyID] = record
	}

	retired := make([]*partyRecord, 0, len(snapshot.Retired))
	for _, item := range snapshot.Retired {
		record, err := newRecord(item, false)
		if err != nil {
			return nil, err
		}
		retired = append(retired, record)
	}

	dungeonLive := make(map[string]int)
	for _, record := range records {
		dungeonLive[record.dungeonID]++
	}

	readyDungeon := make(map[string]*readyQueue)
	seenReady := make(map[string]struct{})
	readyCount := 0
	for dungeonID, ids := range snapshot.ReadyDungeons {
		if !validIdentifier(dungeonID, MaxDungeonIDLength) || len(ids) == 0 {
			return nil, badSnapshot("invalid ready dungeon list")
		}
		queue := &readyQueue{}
		readyDungeon[dungeonID] = queue
		for _, partyID := range ids {
			record := records[partyID]
			if record == nil || record.dungeonID != dungeonID || !record.ready {
				return nil, badSnapshot("ready list points to wrong party")
			}
			if _, exists := seenReady[partyID]; exists {
				return nil, badSnapshot("party in multiple ready lists")
			}
			seenReady[partyID] = struct{}{}
			record.readyPrev = queue.tail
			record.readyNext = nil
			if queue.tail != nil {
				queue.tail.readyNext = record
			} else {
				queue.head = record
			}
			queue.tail = record
			queue.size++
			readyCount++
		}
	}

	dueBuckets := make(map[uint64][]*partyRecord, len(snapshot.DueBuckets))
	seenDue := make(map[string]struct{})
	for key, ids := range snapshot.DueBuckets {
		if len(ids) == 0 {
			return nil, badSnapshot("empty due bucket")
		}
		bucket := make([]*partyRecord, 0, len(ids))
		for slot, partyID := range ids {
			record := records[partyID]
			if record == nil || record.ready || record.readyAt == 0 {
				return nil, badSnapshot("due bucket points to wrong party")
			}
			if _, exists := seenDue[partyID]; exists {
				return nil, badSnapshot("party in multiple due buckets")
			}
			seenDue[partyID] = struct{}{}
			record.dueKey = key
			record.dueSlot = slot
			bucket = append(bucket, record)
		}
		dueBuckets[key] = bucket
	}

	for partyID, record := range records {
		_, readyListed := seenReady[partyID]
		_, dueListed := seenDue[partyID]
		if record.ready && (!readyListed || dueListed) {
			return nil, badSnapshot("ready ledger/index disagreement")
		}
		if !record.ready && (!dueListed || readyListed) {
			return nil, badSnapshot("locked ledger/index disagreement")
		}
	}

	memberIndex := make(map[string]*memberIndexEntry, len(snapshot.Members))
	expectedMembers := make(map[string]map[string]struct{})
	for _, record := range records {
		for _, memberID := range record.members {
			parties := expectedMembers[memberID]
			if parties == nil {
				parties = make(map[string]struct{})
				expectedMembers[memberID] = parties
			}
			parties[record.partyID] = struct{}{}
		}
	}
	if len(snapshot.Members) != len(expectedMembers) {
		return nil, badSnapshot("member index cardinality mismatch")
	}
	for memberID, item := range snapshot.Members {
		if !validIdentifier(memberID, MaxMemberIDLength) || item.MemberID != memberID || item.PartyCount <= 0 {
			return nil, badSnapshot("invalid member index entry")
		}
		expectedParties := expectedMembers[memberID]
		if expectedParties == nil || item.PartyCount != len(expectedParties) {
			return nil, badSnapshot("member party membership mismatch")
		}
		entry := &memberIndexEntry{partyCount: item.PartyCount}
		if item.LockedBy != "" {
			owner := records[item.LockedBy]
			if owner == nil || owner.ready || item.LockedUntil != owner.readyAt {
				return nil, badSnapshot("member lock occupancy mismatch")
			}
			owned := false
			for _, member := range owner.members {
				if member == memberID {
					owned = true
					break
				}
			}
			if !owned {
				return nil, badSnapshot("member lock owner roster mismatch")
			}
			entry.lockedBy = owner
			entry.lockedUntil = item.LockedUntil
		} else if item.LockedUntil != 0 {
			return nil, badSnapshot("unlocked member has deadline")
		}
		memberIndex[memberID] = entry
	}
	for _, record := range records {
		if record.ready {
			continue
		}
		for _, memberID := range record.members {
			entry := memberIndex[memberID]
			if entry == nil || entry.lockedBy != record || entry.lockedUntil != record.readyAt {
				return nil, badSnapshot("locked party member occupancy mismatch")
			}
		}
	}

	lockHistory := append([]LockRecord(nil), snapshot.Locks...)
	seenOrders := make(map[uint64]struct{}, len(lockHistory))
	for _, record := range lockHistory {
		if !validIdentifier(record.PartyID, MaxPartyIDLength) ||
			!validIdentifier(record.DungeonID, MaxDungeonIDLength) ||
			record.Order == 0 || record.Order > snapshot.LockOrder {
			return nil, badSnapshot("invalid lock history record")
		}
		if _, exists := seenOrders[record.Order]; exists {
			return nil, badSnapshot("duplicate lock order")
		}
		seenOrders[record.Order] = struct{}{}
	}

	stats := snapshot.Stats
	stats.Clock = snapshot.Clock
	stats.Generation = snapshot.Generation
	stats.Tracked = len(records)
	stats.Ready = readyCount
	stats.Locked = len(records) - readyCount

	return &restoredSnapshot{
		cfg:          snapshot.Config,
		clock:        snapshot.Clock,
		generation:   snapshot.Generation,
		sequence:     snapshot.Sequence,
		lockOrder:    snapshot.LockOrder,
		records:      records,
		readyDungeon: readyDungeon,
		dungeonLive:  dungeonLive,
		dueBuckets:   dueBuckets,
		memberIndex:  memberIndex,
		lockHistory:  lockHistory,
		lockHead:     0,
		lockSize:     len(lockHistory),
		retired:      retired,
		readyCount:   readyCount,
		stats:        stats,
	}, nil
}
