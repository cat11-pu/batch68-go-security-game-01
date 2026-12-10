package task

import (
	"container/heap"
	"errors"
	"sort"
	"sync"
)

// Errors reported while registering, casting, advancing, retiring and
// compacting pet skills, and while restoring a snapshot.
var (
	ErrInvalidPet       = errors.New("pet skill cooldown: invalid pet id")
	ErrInvalidSkill     = errors.New("pet skill cooldown: invalid skill id")
	ErrInvalidOwner     = errors.New("pet skill cooldown: invalid owner id")
	ErrSlotExists       = errors.New("pet skill cooldown: skill already tracked for pet")
	ErrSlotUnknown      = errors.New("pet skill cooldown: skill not tracked for pet")
	ErrSlotCooling      = errors.New("pet skill cooldown: skill still cooling")
	ErrOwnerUnknown     = errors.New("pet skill cooldown: owner has no tracked skill")
	ErrDuplicateInBatch = errors.New("pet skill cooldown: duplicate slot in batch")
	ErrCapacity         = errors.New("pet skill cooldown: tracked slot capacity exhausted")
	ErrClockRegression  = errors.New("pet skill cooldown: clock moved backwards")
	ErrNoDue            = errors.New("pet skill cooldown: no cooling skill")
	ErrBadConfig        = errors.New("pet skill cooldown: invalid configuration")
	ErrBadSnapshot      = errors.New("pet skill cooldown: malformed snapshot")
	ErrInconsistent     = errors.New("pet skill cooldown: internal accounting inconsistent")
)

const (
	DefaultCooldownTicks = 900
	MaxCooldownTicks     = 1000000
	DefaultMaxTracked    = 50000
	MaxTrackedSlots      = 200000
	DefaultBucketSpan    = 32
	MaxBucketSpan        = 4096
	DefaultMaxBuckets    = 256
	MaxBuckets           = 4096
	DefaultCompactBatch  = 512
	MaxCompactBatch      = 65536
	MaxPetIDLength       = 64
	MaxSkillIDLength     = 64
	MaxOwnerIDLength     = 32
)

type Config struct {
	CooldownTicks int
	MaxTracked    int
	BucketSpan    int
	MaxBuckets    int
	CompactBatch  int
}

type Stats struct {
	Registrations uint64
	Duplicates    uint64
	Invalid       uint64
	Casts         uint64
	CastRejects   uint64
	Advanced      uint64
	Activated     uint64
	Retired       uint64
	Compactions   uint64
	Restores      uint64
	Tracked       int
	Ready         int
	Cooling       int
	Clock         uint64
	Generation    uint64
}

type PetSeed struct {
	PetID   string
	SkillID string
	OwnerID string
}

type PetStamp struct {
	PetID    string
	SkillID  string
	OwnerID  string
	Sequence uint64
	ReadyAt  uint64
	Ready    bool
	Casts    uint64
}

type PetStatus = PetStamp

type SkillSlot struct {
	PetID   string
	SkillID string
	ReadyAt uint64
}

type CastResult struct {
	PetID      string
	SkillID    string
	OwnerID    string
	Clock      uint64
	ReadyAt    uint64
	Casts      uint64
	Order      uint64
	Generation uint64
}

type BatchCast struct {
	Casts      int
	ReadyAt    uint64
	Generation uint64
}

type BatchRegister struct {
	Registered int
}

type PetDue struct {
	PetID    string
	SkillID  string
	OwnerID  string
	ReadyAt  uint64
	Sequence uint64
}

type OwnerStamp struct {
	OwnerID    string
	Registered int
	Ready      int
	Cooling    int
	Casts      uint64
}

type CastRecord struct {
	PetID   string
	SkillID string
	OwnerID string
	Order   uint64
	Clock   uint64
	ReadyAt uint64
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
	Cooling    int
}

type SkillPair struct {
	PetID   string
	SkillID string
}

type slotKey struct {
	petID   string
	skillID string
}

type slotRecord struct {
	petID    string
	skillID  string
	ownerID  string
	sequence uint64
	readyAt  uint64
	casts    uint64
	ready    bool
	prev     *slotRecord
	next     *slotRecord
}

type readyQueue struct {
	head *slotRecord
	tail *slotRecord
	size int
}

type ownerAccount struct {
	live  int
	casts uint64
}

type dueKeyHeap []uint64

func (h dueKeyHeap) Len() int           { return len(h) }
func (h dueKeyHeap) Less(i, j int) bool { return h[i] < h[j] }
func (h dueKeyHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }

func (h *dueKeyHeap) Push(value any) {
	*h = append(*h, value.(uint64))
}

func (h *dueKeyHeap) Pop() any {
	old := *h
	last := len(old) - 1
	value := old[last]
	old[last] = 0
	*h = old[:last]
	return value
}

type PetSkillCooldownBoard struct {
	mu          sync.Mutex
	cfg         Config
	clock       uint64
	generation  uint64
	sequence    uint64
	castOrder   uint64
	records     map[slotKey]*slotRecord
	owners      map[string]*ownerAccount
	readyOwners map[string]*readyQueue
	dueBuckets  map[uint64][]*slotRecord
	dueKeys     dueKeyHeap
	casts       []CastRecord
	castHead    int
	castSize    int
	retired     []*slotRecord
	readyCount  int
	stats       Stats
}

func NewPetSkillCooldownBoard(cfg Config) *PetSkillCooldownBoard {
	cfg = normalizePetConfig(cfg)
	return &PetSkillCooldownBoard{
		cfg:         cfg,
		generation:  1,
		records:     make(map[slotKey]*slotRecord),
		owners:      make(map[string]*ownerAccount),
		readyOwners: make(map[string]*readyQueue),
		dueBuckets:  make(map[uint64][]*slotRecord),
	}
}

func (b *PetSkillCooldownBoard) Config() Config {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

func (b *PetSkillCooldownBoard) Configure(cfg Config) error {
	if err := validatePetConfig(cfg); err != nil {
		return err
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.cfg = cfg
	b.trimCastHistoryLocked(cfg.MaxTracked)
	return nil
}

func (b *PetSkillCooldownBoard) Clock() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.clock
}

func (b *PetSkillCooldownBoard) Generation() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.generation
}

func (b *PetSkillCooldownBoard) Advance(now uint64) (AdvanceResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if now < b.clock {
		return AdvanceResult{}, ErrClockRegression
	}

	b.clock = now
	b.stats.Advanced++

	activated := 0
	buckets := 0
	for b.dueKeys.Len() > 0 && b.dueKeys[0] <= now {
		key := heap.Pop(&b.dueKeys).(uint64)
		bucket := b.dueBuckets[key]
		if len(bucket) == 0 {
			delete(b.dueBuckets, key)
			continue
		}
		delete(b.dueBuckets, key)

		sort.Slice(bucket, func(i, j int) bool {
			left, right := bucket[i], bucket[j]
			if left.sequence != right.sequence {
				return left.sequence < right.sequence
			}
			if left.petID != right.petID {
				return left.petID < right.petID
			}
			return left.skillID < right.skillID
		})

		for _, record := range bucket {
			record.readyAt = key
			b.appendReadyLocked(record)
			activated++
			b.stats.Activated++
		}
		buckets++
	}

	return AdvanceResult{Clock: now, Activated: activated, Buckets: buckets}, nil
}

func (b *PetSkillCooldownBoard) Register(petID, skillID, ownerID string) (PetStamp, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !validIdentifier(petID, MaxPetIDLength) {
		b.stats.Invalid++
		return PetStamp{}, ErrInvalidPet
	}
	if !validIdentifier(skillID, MaxSkillIDLength) {
		b.stats.Invalid++
		return PetStamp{}, ErrInvalidSkill
	}
	if !validIdentifier(ownerID, MaxOwnerIDLength) {
		b.stats.Invalid++
		return PetStamp{}, ErrInvalidOwner
	}

	key := slotKey{petID: petID, skillID: skillID}
	if _, exists := b.records[key]; exists {
		b.stats.Duplicates++
		return PetStamp{}, ErrSlotExists
	}
	if len(b.records) >= b.cfg.MaxTracked {
		return PetStamp{}, ErrCapacity
	}

	record := b.registerLocked(petID, skillID, ownerID)
	return petStamp(record), nil
}

func (b *PetSkillCooldownBoard) RegisterBatch(seeds []PetSeed) (BatchRegister, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	seen := make(map[slotKey]struct{}, len(seeds))
	for _, seed := range seeds {
		if !validIdentifier(seed.PetID, MaxPetIDLength) {
			return BatchRegister{}, ErrInvalidPet
		}
		if !validIdentifier(seed.SkillID, MaxSkillIDLength) {
			return BatchRegister{}, ErrInvalidSkill
		}
		if !validIdentifier(seed.OwnerID, MaxOwnerIDLength) {
			return BatchRegister{}, ErrInvalidOwner
		}

		key := slotKey{petID: seed.PetID, skillID: seed.SkillID}
		if _, duplicate := seen[key]; duplicate {
			return BatchRegister{}, ErrDuplicateInBatch
		}
		seen[key] = struct{}{}
		if _, exists := b.records[key]; exists {
			return BatchRegister{}, ErrSlotExists
		}
	}
	if len(b.records)+len(seeds) > b.cfg.MaxTracked {
		return BatchRegister{}, ErrCapacity
	}

	for _, seed := range seeds {
		b.registerLocked(seed.PetID, seed.SkillID, seed.OwnerID)
	}
	return BatchRegister{Registered: len(seeds)}, nil
}

func (b *PetSkillCooldownBoard) Cast(petID, skillID string) (CastResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	record := b.records[slotKey{petID: petID, skillID: skillID}]
	if record == nil {
		b.stats.CastRejects++
		return CastResult{}, ErrSlotUnknown
	}
	if !record.ready {
		b.stats.CastRejects++
		return CastResult{}, ErrSlotCooling
	}
	return b.applyCastLocked(record), nil
}

func (b *PetSkillCooldownBoard) CastBatch(pairs []SkillPair) (BatchCast, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if len(pairs) == 0 {
		return BatchCast{Generation: b.generation}, nil
	}

	seen := make(map[slotKey]struct{}, len(pairs))
	records := make([]*slotRecord, 0, len(pairs))
	for _, pair := range pairs {
		key := slotKey{petID: pair.PetID, skillID: pair.SkillID}
		if _, duplicate := seen[key]; duplicate {
			return BatchCast{}, ErrDuplicateInBatch
		}
		seen[key] = struct{}{}

		record := b.records[key]
		if record == nil {
			return BatchCast{}, ErrSlotUnknown
		}
		if !record.ready {
			return BatchCast{}, ErrSlotCooling
		}
		records = append(records, record)
	}

	clock := b.clock
	readyAt := clock + uint64(b.cfg.CooldownTicks)
	for _, record := range records {
		b.applyCastAtLocked(record, clock, readyAt)
	}
	return BatchCast{Casts: len(records), ReadyAt: readyAt, Generation: b.generation}, nil
}

func (b *PetSkillCooldownBoard) Status(petID, skillID string) (PetStatus, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	record := b.records[slotKey{petID: petID, skillID: skillID}]
	if record == nil {
		return PetStatus{}, ErrSlotUnknown
	}
	return petStamp(record), nil
}

func (b *PetSkillCooldownBoard) CooldownReadyAt(petID, skillID string) (uint64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	record := b.records[slotKey{petID: petID, skillID: skillID}]
	if record == nil {
		return 0, ErrSlotUnknown
	}
	return record.readyAt, nil
}

func (b *PetSkillCooldownBoard) Remaining(petID, skillID string) (uint64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	record := b.records[slotKey{petID: petID, skillID: skillID}]
	if record == nil {
		return 0, ErrSlotUnknown
	}
	if !record.ready && record.readyAt > b.clock {
		return record.readyAt - b.clock, nil
	}
	return 0, nil
}

func (b *PetSkillCooldownBoard) ReadyForOwner(ownerID string, limit int) ([]SkillSlot, error) {
	if limit <= 0 {
		return []SkillSlot{}, nil
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	account := b.owners[ownerID]
	if account == nil || account.live == 0 {
		return nil, ErrOwnerUnknown
	}

	queue := b.readyOwners[ownerID]
	capacity := 0
	var head *slotRecord
	if queue != nil {
		capacity = queue.size
		head = queue.head
	}

	result := make([]SkillSlot, 0, min(limit, capacity))
	for record := head; record != nil && len(result) < limit; record = record.next {
		result = append(result, SkillSlot{
			PetID:   record.petID,
			SkillID: record.skillID,
			ReadyAt: record.readyAt,
		})
	}
	return result, nil
}

func (b *PetSkillCooldownBoard) NextDue() (PetDue, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	for b.dueKeys.Len() > 0 {
		key := b.dueKeys[0]
		if len(b.dueBuckets[key]) > 0 {
			break
		}
		heap.Pop(&b.dueKeys)
	}
	if b.dueKeys.Len() == 0 {
		return PetDue{}, ErrNoDue
	}

	key := b.dueKeys[0]
	bucket := b.dueBuckets[key]
	best := bucket[0]
	for _, candidate := range bucket[1:] {
		if dueRecordLess(candidate, best) {
			best = candidate
		}
	}
	return PetDue{
		PetID:    best.petID,
		SkillID:  best.skillID,
		OwnerID:  best.ownerID,
		ReadyAt:  key,
		Sequence: best.sequence,
	}, nil
}

func (b *PetSkillCooldownBoard) OwnerReport(ownerID string) (OwnerStamp, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	account := b.owners[ownerID]
	if account == nil || account.live == 0 {
		return OwnerStamp{}, ErrOwnerUnknown
	}

	ready := 0
	if queue := b.readyOwners[ownerID]; queue != nil {
		ready = queue.size
	}
	return OwnerStamp{
		OwnerID:    ownerID,
		Registered: account.live,
		Ready:      ready,
		Cooling:    account.live - ready,
		Casts:      account.casts,
	}, nil
}

func (b *PetSkillCooldownBoard) RecentCasts(limit int) ([]CastRecord, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	ordered := b.orderedCastsLocked()
	if limit <= 0 || len(ordered) == 0 {
		return []CastRecord{}, nil
	}

	count := min(limit, len(ordered))
	result := make([]CastRecord, count)
	for i := 0; i < count; i++ {
		result[i] = ordered[len(ordered)-1-i]
	}
	return result, nil
}

func (b *PetSkillCooldownBoard) Retire(petID, skillID string) (PetStamp, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	key := slotKey{petID: petID, skillID: skillID}
	record := b.records[key]
	if record == nil {
		return PetStamp{}, ErrSlotUnknown
	}
	stamp := petStamp(record)

	delete(b.records, key)
	account := b.owners[record.ownerID]
	if account != nil {
		account.live--
		account.casts -= record.casts
		if account.live <= 0 {
			delete(b.owners, record.ownerID)
		}
	}

	if record.ready {
		b.removeReadyLocked(record)
	} else {
		b.removeDueLocked(record)
	}

	record.prev = nil
	record.next = nil
	b.retired = append(b.retired, record)
	b.stats.Retired++
	return stamp, nil
}

func (b *PetSkillCooldownBoard) RotateIndex() (IndexStamp, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.generation++
	return b.indexStampLocked(), nil
}

func (b *PetSkillCooldownBoard) Compact() (CompactResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	freed := min(b.cfg.CompactBatch, len(b.retired))
	for i := 0; i < freed; i++ {
		b.retired[i] = nil
	}
	b.retired = b.retired[freed:]

	b.cleanupIndexesLocked()
	b.stats.Compactions++

	return CompactResult{
		Freed:     freed,
		Remaining: len(b.retired),
		Tracked:   len(b.records),
		Buckets:   len(b.dueBuckets),
	}, nil
}

func (b *PetSkillCooldownBoard) Capacity() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg.MaxTracked
}

func (b *PetSkillCooldownBoard) TrackedCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.records)
}

func (b *PetSkillCooldownBoard) ReadyCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.readyCount
}

func (b *PetSkillCooldownBoard) CoolingCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.records) - b.readyCount
}

func (b *PetSkillCooldownBoard) Stats() Stats {
	b.mu.Lock()
	defer b.mu.Unlock()

	stats := b.stats
	stats.Clock = b.clock
	stats.Generation = b.generation
	stats.Tracked = len(b.records)
	stats.Ready = b.readyCount
	stats.Cooling = stats.Tracked - b.readyCount
	return stats
}

func (b *PetSkillCooldownBoard) indexStampLocked() IndexStamp {
	return IndexStamp{
		Generation: b.generation,
		Clock:      b.clock,
		Tracked:    len(b.records),
		Ready:      b.readyCount,
		Cooling:    len(b.records) - b.readyCount,
	}
}

func (b *PetSkillCooldownBoard) registerLocked(petID, skillID, ownerID string) *slotRecord {
	b.sequence++
	record := &slotRecord{
		petID:    petID,
		skillID:  skillID,
		ownerID:  ownerID,
		sequence: b.sequence,
		ready:    true,
	}
	b.records[slotKey{petID: petID, skillID: skillID}] = record

	account := b.owners[ownerID]
	if account == nil {
		account = &ownerAccount{}
		b.owners[ownerID] = account
	}
	account.live++

	b.appendReadyLocked(record)
	b.stats.Registrations++
	return record
}

func (b *PetSkillCooldownBoard) applyCastLocked(record *slotRecord) CastResult {
	clock := b.clock
	readyAt := clock + uint64(b.cfg.CooldownTicks)
	return b.applyCastAtLocked(record, clock, readyAt)
}

func (b *PetSkillCooldownBoard) applyCastAtLocked(record *slotRecord, clock, readyAt uint64) CastResult {
	b.removeReadyLocked(record)

	record.readyAt = readyAt
	record.casts++
	b.castOrder++
	order := b.castOrder

	b.addDueLocked(record, readyAt)
	b.appendCastHistoryLocked(CastRecord{
		PetID:   record.petID,
		SkillID: record.skillID,
		OwnerID: record.ownerID,
		Order:   order,
		Clock:   clock,
		ReadyAt: readyAt,
	})
	b.owners[record.ownerID].casts++
	b.stats.Casts++

	return CastResult{
		PetID:      record.petID,
		SkillID:    record.skillID,
		OwnerID:    record.ownerID,
		Clock:      clock,
		ReadyAt:    readyAt,
		Casts:      record.casts,
		Order:      order,
		Generation: b.generation,
	}
}

func (b *PetSkillCooldownBoard) appendReadyLocked(record *slotRecord) {
	queue := b.readyOwners[record.ownerID]
	if queue == nil {
		queue = &readyQueue{}
		b.readyOwners[record.ownerID] = queue
	}

	record.prev = queue.tail
	record.next = nil
	if queue.tail != nil {
		queue.tail.next = record
	} else {
		queue.head = record
	}
	queue.tail = record
	queue.size++
	record.ready = true
	b.readyCount++
}

func (b *PetSkillCooldownBoard) removeReadyLocked(record *slotRecord) {
	queue := b.readyOwners[record.ownerID]
	if queue == nil {
		record.ready = false
		return
	}

	if record.prev != nil {
		record.prev.next = record.next
	} else if queue.head == record {
		queue.head = record.next
	}
	if record.next != nil {
		record.next.prev = record.prev
	} else if queue.tail == record {
		queue.tail = record.prev
	}

	record.prev = nil
	record.next = nil
	queue.size--
	b.readyCount--
	record.ready = false
	if queue.size == 0 {
		delete(b.readyOwners, record.ownerID)
	}
}

func (b *PetSkillCooldownBoard) addDueLocked(record *slotRecord, readyAt uint64) {
	bucket, exists := b.dueBuckets[readyAt]
	if !exists {
		bucket = make([]*slotRecord, 0, 1)
		b.dueBuckets[readyAt] = bucket
		heap.Push(&b.dueKeys, readyAt)
	}
	b.dueBuckets[readyAt] = append(bucket, record)
}

func (b *PetSkillCooldownBoard) removeDueLocked(record *slotRecord) {
	bucket := b.dueBuckets[record.readyAt]
	for index, candidate := range bucket {
		if candidate != record {
			continue
		}
		last := len(bucket) - 1
		bucket[index] = bucket[last]
		bucket[last] = nil
		bucket = bucket[:last]
		if len(bucket) == 0 {
			delete(b.dueBuckets, record.readyAt)
		} else {
			b.dueBuckets[record.readyAt] = bucket
		}
		return
	}
}

func (b *PetSkillCooldownBoard) cleanupIndexesLocked() {
	for ownerID, queue := range b.readyOwners {
		if queue == nil || queue.size == 0 || queue.head == nil || queue.tail == nil {
			delete(b.readyOwners, ownerID)
		}
	}
	for key, bucket := range b.dueBuckets {
		if len(bucket) == 0 {
			delete(b.dueBuckets, key)
		}
	}

	keys := make(dueKeyHeap, 0, len(b.dueBuckets))
	for key := range b.dueBuckets {
		keys = append(keys, key)
	}
	heap.Init(&keys)
	b.dueKeys = keys
}

func (b *PetSkillCooldownBoard) appendCastHistoryLocked(record CastRecord) {
	capacity := b.cfg.MaxTracked
	if capacity <= 0 {
		capacity = DefaultMaxTracked
	}

	if b.castSize < capacity {
		b.casts = append(b.casts, record)
		b.castSize = len(b.casts)
		if b.castSize == 1 {
			b.castHead = 0
		}
		return
	}

	if len(b.casts) != capacity {
		b.trimCastHistoryLocked(capacity)
	}

	b.casts[b.castHead] = record
	b.castHead = (b.castHead + 1) % capacity
}

func (b *PetSkillCooldownBoard) trimCastHistoryLocked(maxTracked int) {
	ordered := b.orderedCastsLocked()
	if len(ordered) > maxTracked {
		ordered = ordered[len(ordered)-maxTracked:]
	}
	b.casts = append([]CastRecord(nil), ordered...)
	b.castHead = 0
	b.castSize = len(b.casts)
}

func (b *PetSkillCooldownBoard) orderedCastsLocked() []CastRecord {
	if b.castSize == 0 {
		return nil
	}
	if b.castHead == 0 {
		return b.casts[:b.castSize]
	}

	ordered := make([]CastRecord, 0, b.castSize)
	for i := 0; i < b.castSize; i++ {
		index := (b.castHead + i) % len(b.casts)
		ordered = append(ordered, b.casts[index])
	}
	return ordered
}

func petStamp(record *slotRecord) PetStamp {
	return PetStamp{
		PetID:    record.petID,
		SkillID:  record.skillID,
		OwnerID:  record.ownerID,
		Sequence: record.sequence,
		ReadyAt:  record.readyAt,
		Ready:    record.ready,
		Casts:    record.casts,
	}
}

func dueRecordLess(left, right *slotRecord) bool {
	if left.sequence != right.sequence {
		return left.sequence < right.sequence
	}
	if left.petID != right.petID {
		return left.petID < right.petID
	}
	return left.skillID < right.skillID
}

func validIdentifier(value string, maxLength int) bool {
	if len(value) == 0 || len(value) > maxLength {
		return false
	}
	for i := 0; i < len(value); i++ {
		ch := value[i]
		switch {
		case ch >= 'a' && ch <= 'z':
		case ch >= '0' && ch <= '9':
		case ch == '-' || ch == '_':
		default:
			return false
		}
	}
	return true
}

func normalizePetConfig(cfg Config) Config {
	if cfg.CooldownTicks <= 0 {
		cfg.CooldownTicks = DefaultCooldownTicks
	}
	if cfg.CooldownTicks > MaxCooldownTicks {
		cfg.CooldownTicks = MaxCooldownTicks
	}
	if cfg.MaxTracked <= 0 {
		cfg.MaxTracked = DefaultMaxTracked
	}
	if cfg.MaxTracked > MaxTrackedSlots {
		cfg.MaxTracked = MaxTrackedSlots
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

func validatePetConfig(cfg Config) error {
	if cfg.CooldownTicks < 1 || cfg.CooldownTicks > MaxCooldownTicks {
		return ErrBadConfig
	}
	if cfg.MaxTracked < 1 || cfg.MaxTracked > MaxTrackedSlots {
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
