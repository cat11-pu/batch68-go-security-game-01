package task

import (
	"container/heap"
	"errors"
	"sort"
	"sync"
)

// Errors reported while registering, claiming, advancing, retiring and
// compacting spawn points, and while restoring a snapshot.
var (
	ErrInvalidSpawn     = errors.New("spawn cooldown index: invalid spawn id")
	ErrInvalidZone      = errors.New("spawn cooldown index: invalid zone")
	ErrSpawnExists      = errors.New("spawn cooldown index: spawn already tracked")
	ErrSpawnUnknown     = errors.New("spawn cooldown index: spawn not tracked")
	ErrSpawnCooling     = errors.New("spawn cooldown index: spawn still cooling")
	ErrZoneUnknown      = errors.New("spawn cooldown index: zone has no tracked spawn")
	ErrDuplicateInBatch = errors.New("spawn cooldown index: duplicate spawn in batch")
	ErrCapacity         = errors.New("spawn cooldown index: tracked spawn capacity exhausted")
	ErrClockRegression  = errors.New("spawn cooldown index: clock moved backwards")
	ErrNoDue            = errors.New("spawn cooldown index: no cooling spawn")
	ErrBadConfig        = errors.New("spawn cooldown index: invalid configuration")
	ErrBadSnapshot      = errors.New("spawn cooldown index: malformed snapshot")
	ErrInconsistent     = errors.New("spawn cooldown index: internal accounting inconsistent")
)

// Documented bounds and defaults for one cooldown index.
const (
	DefaultCooldownTicks = 1200
	MaxCooldownTicks     = 1000000
	DefaultMaxTracked    = 50000
	MaxTrackedSpawns     = 200000
	DefaultBucketSpan    = 64
	MaxBucketSpan        = 4096
	DefaultMaxBuckets    = 256
	MaxBuckets           = 4096
	DefaultCompactBatch  = 512
	MaxCompactBatch      = 65536
	MaxSpawnIDLength     = 64
	MaxZoneLength        = 32
)

// Config bounds one spawn cooldown index.
type Config struct {
	CooldownTicks int
	MaxTracked    int
	BucketSpan    int
	MaxBuckets    int
	CompactBatch  int
}

// Stats is a point-in-time counter and gauge view of one cooldown index.
type Stats struct {
	Registrations uint64
	Duplicates    uint64
	Invalid       uint64
	Claims        uint64
	ClaimRejects  uint64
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

// SpawnSeed is one spawn point submitted to RegisterBatch.
type SpawnSeed struct {
	SpawnID string
	Zone    string
}

// SpawnStamp is the externally visible state of one tracked spawn point.
type SpawnStamp struct {
	SpawnID  string
	Zone     string
	Sequence uint64
	ReadyAt  uint64
	Ready    bool
	Claims   uint64
}

// SpawnStatus is the status view returned by Status.
type SpawnStatus = SpawnStamp

// ClaimResult reports one successful claim.
type ClaimResult struct {
	SpawnID    string
	Zone       string
	Clock      uint64
	ReadyAt    uint64
	Claims     uint64
	Order      uint64
	Generation uint64
}

// BatchClaim summarizes one successful ClaimBatch call.
type BatchClaim struct {
	Claimed    int
	ReadyAt    uint64
	Generation uint64
}

// BatchRegister summarizes one successful RegisterBatch call.
type BatchRegister struct {
	Registered int
}

// SpawnDue names the cooling spawn point whose cooldown ends first.
type SpawnDue struct {
	SpawnID  string
	Zone     string
	ReadyAt  uint64
	Sequence uint64
}

// ZoneStamp aggregates the live spawn points of one zone.
type ZoneStamp struct {
	Zone       string
	Registered int
	Ready      int
	Cooling    int
	Claims     uint64
}

// ClaimRecord is one line of the bounded claim history returned by RecentClaims.
type ClaimRecord struct {
	SpawnID string
	Zone    string
	Order   uint64
	Clock   uint64
	ReadyAt uint64
}

// AdvanceResult reports one clock advance.
type AdvanceResult struct {
	Clock     uint64
	Activated int
	Buckets   int
}

// CompactResult reports one compaction.
type CompactResult struct {
	Freed     int
	Remaining int
	Tracked   int
	Buckets   int
}

// IndexStamp is the visible marker of one index generation.
type IndexStamp struct {
	Generation uint64
	Clock      uint64
	Tracked    int
	Ready      int
	Cooling    int
}

type spawnRecord struct {
	id       string
	zone     string
	sequence uint64
	readyAt  uint64
	claims   uint64
	ready    bool
	prev     *spawnRecord
	next     *spawnRecord
}

type readyQueue struct {
	head *spawnRecord
	tail *spawnRecord
	size int
}

type dueKeyHeap []uint64

func (h dueKeyHeap) Len() int { return len(h) }

func (h dueKeyHeap) Less(i, j int) bool { return h[i] < h[j] }

func (h dueKeyHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }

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

// SpawnCooldownIndex owns the cooldown ledger and its two ordering indexes.
type SpawnCooldownIndex struct {
	mu         sync.Mutex
	cfg        Config
	clock      uint64
	generation uint64
	sequence   uint64
	claimOrder uint64

	records    map[string]*spawnRecord
	readyZones map[string]*readyQueue
	zoneLive   map[string]int
	dueBuckets map[uint64][]*spawnRecord
	dueKeys    dueKeyHeap
	claims     []ClaimRecord
	claimHead  int
	claimSize  int
	retired    []*spawnRecord
	readyCount int
	stats      Stats
}

// NewSpawnCooldownIndex returns a ready index.
func NewSpawnCooldownIndex(cfg Config) *SpawnCooldownIndex {
	cfg = normalizeSpawnConfig(cfg)
	return &SpawnCooldownIndex{
		cfg:        cfg,
		generation: 1,
		records:    make(map[string]*spawnRecord),
		readyZones: make(map[string]*readyQueue),
		zoneLive:   make(map[string]int),
		dueBuckets: make(map[uint64][]*spawnRecord),
	}
}

// Config returns the effective configuration of the index.
func (s *SpawnCooldownIndex) Config() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// Configure validates cfg and replaces the bounds used by subsequent operations.
func (s *SpawnCooldownIndex) Configure(cfg Config) error {
	if err := validateSpawnConfig(cfg); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = cfg
	s.trimClaimHistoryLocked(cfg.MaxTracked)
	return nil
}

// Clock returns the current clock tick.
func (s *SpawnCooldownIndex) Clock() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.clock
}

// Generation returns the current index generation.
func (s *SpawnCooldownIndex) Generation() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.generation
}

// Advance moves the clock forward and drains every due bucket.
func (s *SpawnCooldownIndex) Advance(now uint64) (AdvanceResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if now < s.clock {
		return AdvanceResult{}, ErrClockRegression
	}

	s.clock = now
	s.stats.Advanced++

	activated := 0
	buckets := 0
	for s.dueKeys.Len() > 0 && s.dueKeys[0] <= now {
		key := heap.Pop(&s.dueKeys).(uint64)
		bucket := s.dueBuckets[key]
		if len(bucket) == 0 {
			delete(s.dueBuckets, key)
			continue
		}
		delete(s.dueBuckets, key)

		sort.Slice(bucket, func(i, j int) bool {
			if bucket[i].sequence != bucket[j].sequence {
				return bucket[i].sequence < bucket[j].sequence
			}
			return bucket[i].id < bucket[j].id
		})

		for _, record := range bucket {
			record.readyAt = key
			s.appendReadyLocked(record)
			activated++
			s.stats.Activated++
		}
		buckets++
	}

	return AdvanceResult{Clock: now, Activated: activated, Buckets: buckets}, nil
}

// Register adds one spawn point in the ready state.
func (s *SpawnCooldownIndex) Register(spawnID, zone string) (SpawnStamp, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !validSpawnToken(spawnID, MaxSpawnIDLength) {
		s.stats.Invalid++
		return SpawnStamp{}, ErrInvalidSpawn
	}
	if !validSpawnToken(zone, MaxZoneLength) {
		s.stats.Invalid++
		return SpawnStamp{}, ErrInvalidZone
	}
	if _, exists := s.records[spawnID]; exists {
		s.stats.Duplicates++
		return SpawnStamp{}, ErrSpawnExists
	}
	if len(s.records) >= s.cfg.MaxTracked {
		return SpawnStamp{}, ErrCapacity
	}

	record := s.registerLocked(spawnID, zone)
	return spawnStamp(record), nil
}

// RegisterBatch atomically validates and registers a batch of seeds.
func (s *SpawnCooldownIndex) RegisterBatch(seeds []SpawnSeed) (BatchRegister, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	seen := make(map[string]struct{}, len(seeds))
	for _, seed := range seeds {
		if !validSpawnToken(seed.SpawnID, MaxSpawnIDLength) {
			return BatchRegister{}, ErrInvalidSpawn
		}
		if !validSpawnToken(seed.Zone, MaxZoneLength) {
			return BatchRegister{}, ErrInvalidZone
		}
		if _, duplicate := seen[seed.SpawnID]; duplicate {
			return BatchRegister{}, ErrDuplicateInBatch
		}
		seen[seed.SpawnID] = struct{}{}
		if _, exists := s.records[seed.SpawnID]; exists {
			return BatchRegister{}, ErrSpawnExists
		}
	}
	if len(s.records)+len(seeds) > s.cfg.MaxTracked {
		return BatchRegister{}, ErrCapacity
	}

	for _, seed := range seeds {
		s.registerLocked(seed.SpawnID, seed.Zone)
	}
	return BatchRegister{Registered: len(seeds)}, nil
}

// Claim claims one ready spawn point exactly once.
func (s *SpawnCooldownIndex) Claim(spawnID string) (ClaimResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record := s.records[spawnID]
	if record == nil {
		s.stats.ClaimRejects++
		return ClaimResult{}, ErrSpawnUnknown
	}
	if !record.ready {
		s.stats.ClaimRejects++
		return ClaimResult{}, ErrSpawnCooling
	}
	return s.applyClaimLocked(record), nil
}

// ClaimBatch atomically claims a distinct set of ready spawn points.
func (s *SpawnCooldownIndex) ClaimBatch(spawnIDs []string) (BatchClaim, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(spawnIDs) == 0 {
		return BatchClaim{Generation: s.generation}, nil
	}

	seen := make(map[string]struct{}, len(spawnIDs))
	records := make([]*spawnRecord, 0, len(spawnIDs))
	for _, spawnID := range spawnIDs {
		if _, duplicate := seen[spawnID]; duplicate {
			return BatchClaim{}, ErrDuplicateInBatch
		}
		seen[spawnID] = struct{}{}

		record := s.records[spawnID]
		if record == nil {
			return BatchClaim{}, ErrSpawnUnknown
		}
		if !record.ready {
			return BatchClaim{}, ErrSpawnCooling
		}
		records = append(records, record)
	}

	clock := s.clock
	readyAt := clock + uint64(s.cfg.CooldownTicks)
	for _, record := range records {
		s.applyClaimAtLocked(record, clock, readyAt)
	}
	return BatchClaim{Claimed: len(records), ReadyAt: readyAt, Generation: s.generation}, nil
}

// Status returns the visible state of one tracked spawn point.
func (s *SpawnCooldownIndex) Status(spawnID string) (SpawnStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record := s.records[spawnID]
	if record == nil {
		return SpawnStatus{}, ErrSpawnUnknown
	}
	return spawnStamp(record), nil
}

// ReadyAt returns the current or last ready tick carried by one spawn.
func (s *SpawnCooldownIndex) ReadyAt(spawnID string) (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record := s.records[spawnID]
	if record == nil {
		return 0, ErrSpawnUnknown
	}
	return record.readyAt, nil
}

// Remaining returns the cooldown ticks left for one spawn.
func (s *SpawnCooldownIndex) Remaining(spawnID string) (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record := s.records[spawnID]
	if record == nil {
		return 0, ErrSpawnUnknown
	}
	if record.ready || record.readyAt <= s.clock {
		return 0, nil
	}
	return record.readyAt - s.clock, nil
}

// ReadyInZone returns the ordered ready spawn IDs in one zone.
func (s *SpawnCooldownIndex) ReadyInZone(zone string, limit int) ([]string, error) {
	if limit <= 0 {
		return []string{}, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.zoneLive[zone]; !exists {
		return nil, ErrZoneUnknown
	}
	queue := s.readyZones[zone]
	capacity := 0
	var head *spawnRecord
	if queue != nil {
		capacity = queue.size
		head = queue.head
	}
	result := make([]string, 0, min(limit, capacity))
	for record := head; record != nil && len(result) < limit; record = record.next {
		result = append(result, record.id)
	}
	return result, nil
}

// NextDue returns the earliest cooling spawn, ties by registration sequence.
func (s *SpawnCooldownIndex) NextDue() (SpawnDue, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for s.dueKeys.Len() > 0 {
		key := s.dueKeys[0]
		if len(s.dueBuckets[key]) > 0 {
			break
		}
		heap.Pop(&s.dueKeys)
	}
	if s.dueKeys.Len() == 0 {
		return SpawnDue{}, ErrNoDue
	}

	key := s.dueKeys[0]
	bucket := s.dueBuckets[key]
	best := bucket[0]
	for _, record := range bucket[1:] {
		if record.sequence < best.sequence ||
			(record.sequence == best.sequence && record.id < best.id) {
			best = record
		}
	}
	return SpawnDue{
		SpawnID:  best.id,
		Zone:     best.zone,
		ReadyAt:  key,
		Sequence: best.sequence,
	}, nil
}

// ZoneReport aggregates the live spawn points of one zone.
func (s *SpawnCooldownIndex) ZoneReport(zone string) (ZoneStamp, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	report := ZoneStamp{Zone: zone}
	for _, record := range s.records {
		if record.zone != zone {
			continue
		}
		report.Registered++
		report.Claims += record.claims
		if record.ready {
			report.Ready++
		} else {
			report.Cooling++
		}
	}
	if report.Registered == 0 {
		return ZoneStamp{}, ErrZoneUnknown
	}
	return report, nil
}

// RecentClaims returns the bounded claim history newest first.
func (s *SpawnCooldownIndex) RecentClaims(limit int) ([]ClaimRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	ordered := s.orderedClaimsLocked()
	if limit <= 0 || len(ordered) == 0 {
		return []ClaimRecord{}, nil
	}

	count := min(limit, len(ordered))
	result := make([]ClaimRecord, count)
	for i := 0; i < count; i++ {
		result[i] = ordered[len(ordered)-1-i]
	}
	return result, nil
}

// Retire removes one live spawn from every active index and keeps its shell.
func (s *SpawnCooldownIndex) Retire(spawnID string) (SpawnStamp, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record := s.records[spawnID]
	if record == nil {
		return SpawnStamp{}, ErrSpawnUnknown
	}
	stamp := spawnStamp(record)

	delete(s.records, spawnID)
	s.zoneLive[record.zone]--
	if s.zoneLive[record.zone] <= 0 {
		delete(s.zoneLive, record.zone)
	}

	if record.ready {
		s.removeReadyLocked(record)
	} else {
		s.removeDueLocked(record)
	}

	record.prev = nil
	record.next = nil
	s.retired = append(s.retired, record)
	s.stats.Retired++
	return stamp, nil
}

// RotateIndex advances only the visible index generation.
func (s *SpawnCooldownIndex) RotateIndex() (IndexStamp, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.generation++
	return s.indexStampLocked(), nil
}

// Compact frees the oldest retired shells in one bounded batch.
func (s *SpawnCooldownIndex) Compact() (CompactResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	freed := min(s.cfg.CompactBatch, len(s.retired))
	for i := 0; i < freed; i++ {
		s.retired[i] = nil
	}
	s.retired = s.retired[freed:]

	s.cleanupIndexesLocked()
	s.stats.Compactions++

	return CompactResult{
		Freed:     freed,
		Remaining: len(s.retired),
		Tracked:   len(s.records),
		Buckets:   len(s.dueBuckets),
	}, nil
}

// Capacity returns the effective tracked-spawn ceiling.
func (s *SpawnCooldownIndex) Capacity() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.MaxTracked
}

// TrackedCount returns the number of live tracked spawn points.
func (s *SpawnCooldownIndex) TrackedCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.records)
}

// ReadyCount returns the number of ready spawn points.
func (s *SpawnCooldownIndex) ReadyCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readyCount
}

// CoolingCount returns the number of cooling spawn points.
func (s *SpawnCooldownIndex) CoolingCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.records) - s.readyCount
}

// Stats returns counters and current gauges.
func (s *SpawnCooldownIndex) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()

	stats := s.stats
	stats.Clock = s.clock
	stats.Generation = s.generation
	stats.Tracked = len(s.records)
	stats.Ready = s.readyCount
	stats.Cooling = stats.Tracked - stats.Ready
	return stats
}

func (s *SpawnCooldownIndex) indexStampLocked() IndexStamp {
	return IndexStamp{
		Generation: s.generation,
		Clock:      s.clock,
		Tracked:    len(s.records),
		Ready:      s.readyCount,
		Cooling:    len(s.records) - s.readyCount,
	}
}

func (s *SpawnCooldownIndex) registerLocked(spawnID, zone string) *spawnRecord {
	s.sequence++
	record := &spawnRecord{
		id:       spawnID,
		zone:     zone,
		sequence: s.sequence,
		ready:    true,
	}
	s.records[spawnID] = record
	s.zoneLive[zone]++
	s.appendReadyLocked(record)
	s.stats.Registrations++
	return record
}

func (s *SpawnCooldownIndex) applyClaimLocked(record *spawnRecord) ClaimResult {
	clock := s.clock
	readyAt := clock + uint64(s.cfg.CooldownTicks)
	return s.applyClaimAtLocked(record, clock, readyAt)
}

func (s *SpawnCooldownIndex) applyClaimAtLocked(record *spawnRecord, clock, readyAt uint64) ClaimResult {
	s.removeReadyLocked(record)

	record.readyAt = readyAt
	record.claims++
	s.claimOrder++
	order := s.claimOrder

	s.addDueLocked(record, readyAt)
	s.appendClaimHistoryLocked(ClaimRecord{
		SpawnID: record.id,
		Zone:    record.zone,
		Order:   order,
		Clock:   clock,
		ReadyAt: readyAt,
	})
	s.stats.Claims++

	return ClaimResult{
		SpawnID:    record.id,
		Zone:       record.zone,
		Clock:      clock,
		ReadyAt:    readyAt,
		Claims:     record.claims,
		Order:      order,
		Generation: s.generation,
	}
}

func (s *SpawnCooldownIndex) appendReadyLocked(record *spawnRecord) {
	queue := s.readyZones[record.zone]
	if queue == nil {
		queue = &readyQueue{}
		s.readyZones[record.zone] = queue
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
	s.readyCount++
}

func (s *SpawnCooldownIndex) removeReadyLocked(record *spawnRecord) {
	queue := s.readyZones[record.zone]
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
	s.readyCount--
	record.ready = false
	if queue.size == 0 {
		delete(s.readyZones, record.zone)
	}
}

func (s *SpawnCooldownIndex) addDueLocked(record *spawnRecord, readyAt uint64) {
	bucket, exists := s.dueBuckets[readyAt]
	if !exists {
		bucket = make([]*spawnRecord, 0, 1)
		s.dueBuckets[readyAt] = bucket
		heap.Push(&s.dueKeys, readyAt)
	}
	s.dueBuckets[readyAt] = append(bucket, record)
}

func (s *SpawnCooldownIndex) removeDueLocked(record *spawnRecord) {
	bucket := s.dueBuckets[record.readyAt]
	for i, candidate := range bucket {
		if candidate != record {
			continue
		}
		last := len(bucket) - 1
		bucket[i] = bucket[last]
		bucket[last] = nil
		bucket = bucket[:last]
		if len(bucket) == 0 {
			delete(s.dueBuckets, record.readyAt)
		} else {
			s.dueBuckets[record.readyAt] = bucket
		}
		return
	}
}

func (s *SpawnCooldownIndex) cleanupIndexesLocked() {
	for zone, queue := range s.readyZones {
		if queue == nil || queue.size == 0 || queue.head == nil || queue.tail == nil {
			delete(s.readyZones, zone)
		}
	}
	for key, bucket := range s.dueBuckets {
		if len(bucket) == 0 {
			delete(s.dueBuckets, key)
		}
	}

	keys := make(dueKeyHeap, 0, len(s.dueBuckets))
	for key := range s.dueBuckets {
		keys = append(keys, key)
	}
	heap.Init(&keys)
	s.dueKeys = keys
}

func (s *SpawnCooldownIndex) appendClaimHistoryLocked(record ClaimRecord) {
	maxTracked := s.cfg.MaxTracked
	if maxTracked <= 0 {
		maxTracked = DefaultMaxTracked
	}

	if s.claimSize < maxTracked {
		s.claims = append(s.claims, record)
		s.claimSize = len(s.claims)
		if s.claimSize == 1 {
			s.claimHead = 0
		}
		return
	}

	if len(s.claims) != maxTracked {
		s.trimClaimHistoryLocked(maxTracked)
		s.claims = append(s.claims, record)
		s.claimSize = len(s.claims)
		return
	}

	s.claims[s.claimHead] = record
	s.claimHead = (s.claimHead + 1) % maxTracked
}

func (s *SpawnCooldownIndex) trimClaimHistoryLocked(maxTracked int) {
	ordered := s.orderedClaimsLocked()
	if len(ordered) > maxTracked {
		ordered = ordered[len(ordered)-maxTracked:]
	}
	s.claims = append([]ClaimRecord(nil), ordered...)
	s.claimHead = 0
	s.claimSize = len(s.claims)
}

func (s *SpawnCooldownIndex) orderedClaimsLocked() []ClaimRecord {
	if s.claimSize == 0 {
		return nil
	}
	if s.claimHead == 0 || len(s.claims) == s.claimSize {
		return s.claims[:s.claimSize]
	}

	ordered := make([]ClaimRecord, 0, s.claimSize)
	for i := 0; i < s.claimSize; i++ {
		index := (s.claimHead + i) % len(s.claims)
		ordered = append(ordered, s.claims[index])
	}
	return ordered
}

func spawnStamp(record *spawnRecord) SpawnStamp {
	return SpawnStamp{
		SpawnID:  record.id,
		Zone:     record.zone,
		Sequence: record.sequence,
		ReadyAt:  record.readyAt,
		Ready:    record.ready,
		Claims:   record.claims,
	}
}

func validSpawnToken(value string, maxLength int) bool {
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

// normalizeSpawnConfig clips a configuration into the documented bounds.
func normalizeSpawnConfig(cfg Config) Config {
	if cfg.CooldownTicks <= 0 {
		cfg.CooldownTicks = DefaultCooldownTicks
	}
	if cfg.CooldownTicks > MaxCooldownTicks {
		cfg.CooldownTicks = MaxCooldownTicks
	}
	if cfg.MaxTracked <= 0 {
		cfg.MaxTracked = DefaultMaxTracked
	}
	if cfg.MaxTracked > MaxTrackedSpawns {
		cfg.MaxTracked = MaxTrackedSpawns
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

// validateSpawnConfig reports whether a configuration is inside the hard bounds.
func validateSpawnConfig(cfg Config) error {
	if cfg.CooldownTicks < 1 || cfg.CooldownTicks > MaxCooldownTicks {
		return ErrBadConfig
	}
	if cfg.MaxTracked < 1 || cfg.MaxTracked > MaxTrackedSpawns {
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
