package task

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"sort"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the visit cache.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrHouseExists     = errors.New("house already registered")
	ErrHouseMissing    = errors.New("house not registered")
	ErrVisitorPresent  = errors.New("visitor already inside")
	ErrVisitorMissing  = errors.New("visitor not inside")
	ErrHouseBudget     = errors.New("house budget exhausted")
	ErrVisitBudget     = errors.New("visit budget exhausted")
	ErrByteBudget      = errors.New("byte budget exhausted")
	ErrBadSnapshot     = errors.New("malformed snapshot")
)

// Reasons recorded on visit verdicts.
const (
	ReasonEntered = "entered"
	ReasonRepeat  = "repeat"
	ReasonUnknown = "unknown"
	ReasonExpired = "expired"
)

const (
	snapshotMagic   = "HVSC"
	snapshotVersion = uint16(1)

	houseRecordBytes      = 64
	ownerIndexRecordBytes = 16
	visitorRecordBytes    = 32
	maxSerializableUint64 = uint64(^uint(0) >> 1)
)

// Config bounds one visit cache instance.
type Config struct {
	MaxHouses   int
	MaxVisitors int
	VisitTTL    uint64
	BatchLimit  int
	MaxRetained int
	ByteBudget  int
}

// Stats counts the activity of one visit cache instance.
type Stats struct {
	Houses     int
	Visits     int
	Repeats    int
	Unknown    int
	Expired    int
	Trimmed    int
	Restored   int
	Bytes      int
	MaxScanned int
	Generation uint64
}

// HouseInfo is the externally visible state of one registered house.
type HouseInfo struct {
	HouseID    string
	OwnerID    string
	Visitors   int
	Bytes      int
	Generation uint64
}

// VisitVerdict is the disposition of one visitor entering a house.
type VisitVerdict struct {
	HouseID   string
	VisitorID string
	Accepted  bool
	Reason    string
	Count     int
	Scanned   int
}

// BatchVerdict summarises one batch of visit entries. Scanned is the largest
// number of visitor records examined by any single entry in the batch.
type BatchVerdict struct {
	Accepted int
	Repeats  int
	Unknown  int
	Verdicts []VisitVerdict
	Scanned  int
}

// EvictResult reports one expiry pass over a house or the whole instance.
// Freed is the number of bytes released.
type EvictResult struct {
	HouseID   string
	Removed   int
	Remaining int
	Freed     int
	Scanned   int
}

// Witness is the visible marker of one checkpoint.
type Witness struct {
	Generation uint64
	Houses     int
	Visits     int
	Tracked    int
}

// VisitCache keeps the live visitors of every house and an owner index over
// the same houses. Both subsystems share one entry budget, one byte budget and
// one generation.
type VisitCache struct {
	mu           sync.Mutex
	cfg          Config
	generation   uint64
	houses       map[string]*visitHouse
	ownerHouses  map[string]map[string]struct{}
	activeVisits []*visitRecord
	stats        Stats
	mark         Witness
	hasMark      bool
}

// visitHouse is the private state of one registered house.
type visitHouse struct {
	owner  string
	visits map[string]*visitRecord
	seenAt uint64
	bytes  int
}

// visitRecord is both the house-local membership record and an entry in the
// compact global scan index. The index field keeps swap-removal O(1).
type visitRecord struct {
	houseID   string
	visitorID string
	enteredAt uint64
	index     int
}

type snapshotState struct {
	cfg          Config
	generation   uint64
	visits       int
	repeats      int
	unknown      int
	expired      int
	trimmed      int
	restored     int
	maxScanned   int
	houses       map[string]*visitHouse
	ownerHouses  map[string]map[string]struct{}
	activeVisits []*visitRecord
}

type snapshotReader struct {
	data []byte
	pos  int
}

// NewVisitCache builds an empty visit cache with the given bounds.
func NewVisitCache(cfg Config) *VisitCache {
	return &VisitCache{
		cfg:          cfg,
		generation:   1,
		houses:       make(map[string]*visitHouse),
		ownerHouses:  make(map[string]map[string]struct{}),
		activeVisits: make([]*visitRecord, 0),
		stats:        Stats{Generation: 1},
	}
}

// Config returns the bounds the instance was built with.
func (c *VisitCache) Config() Config {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// Configure replaces the bounds after validating them.
func (c *VisitCache) Configure(cfg Config) error {
	if !validConfig(cfg) {
		return ErrInvalidArgument
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.cfg = cfg
	c.stats.Generation = c.generation
	return nil
}

// RegisterHouse adds one house under one owner.
func (c *VisitCache) RegisterHouse(houseID, ownerID string) error {
	if houseID == "" || ownerID == "" {
		return ErrInvalidArgument
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if !validConfig(c.cfg) {
		return ErrInvalidArgument
	}
	if _, exists := c.houses[houseID]; exists {
		return ErrHouseExists
	}
	if len(c.houses) >= c.cfg.MaxHouses {
		return ErrHouseBudget
	}

	charge := houseByteCost(houseID, ownerID)
	if c.stats.Bytes+charge > c.cfg.ByteBudget {
		return ErrByteBudget
	}

	house := &visitHouse{
		owner:  ownerID,
		visits: make(map[string]*visitRecord),
		bytes:  charge,
	}
	c.houses[houseID] = house

	owned := c.ownerHouses[ownerID]
	if owned == nil {
		owned = make(map[string]struct{})
		c.ownerHouses[ownerID] = owned
	}
	owned[houseID] = struct{}{}

	c.stats.Houses = len(c.houses)
	c.stats.Bytes += charge
	return nil
}

// RetireHouse removes one house and its live visitors.
func (c *VisitCache) RetireHouse(houseID string) error {
	if houseID == "" {
		return ErrInvalidArgument
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	house, exists := c.houses[houseID]
	if !exists {
		return ErrHouseMissing
	}

	c.removeHouseLocked(houseID, house)
	c.stats.Houses = len(c.houses)
	c.stats.Bytes -= house.bytes
	return nil
}

// Houses reports the registered house identifiers in lexical order.
func (c *VisitCache) Houses() []string {
	c.mu.Lock()
	defer c.mu.Unlock()

	houses := make([]string, 0, len(c.houses))
	for houseID := range c.houses {
		houses = append(houses, houseID)
	}
	sort.Strings(houses)
	return houses
}

// HousesByOwner reports the houses registered under one owner in lexical
// order.
func (c *VisitCache) HousesByOwner(ownerID string) []string {
	if ownerID == "" {
		return []string{}
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	owned := c.ownerHouses[ownerID]
	houses := make([]string, 0, len(owned))
	for houseID := range owned {
		houses = append(houses, houseID)
	}
	sort.Strings(houses)
	return houses
}

// OwnerOf reports the owner of one house.
func (c *VisitCache) OwnerOf(houseID string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	house, exists := c.houses[houseID]
	if !exists {
		return "", false
	}
	return house.owner, true
}

// HouseInfo reports the visible state of one house.
func (c *VisitCache) HouseInfo(houseID string) (HouseInfo, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	house, exists := c.houses[houseID]
	if !exists {
		return HouseInfo{}, false
	}
	return HouseInfo{
		HouseID:    houseID,
		OwnerID:    house.owner,
		Visitors:   len(house.visits),
		Bytes:      house.bytes,
		Generation: c.generation,
	}, true
}

// Enter records one visitor inside a house at the given logical tick.
func (c *VisitCache) Enter(houseID, visitorID string, at uint64) (VisitVerdict, error) {
	if houseID == "" || visitorID == "" {
		return VisitVerdict{}, ErrInvalidArgument
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	return c.enterLocked(houseID, visitorID, at)
}

// EnterBatch records visitors in submission order.
func (c *VisitCache) EnterBatch(houseID string, visitors []string, at uint64) (BatchVerdict, error) {
	if houseID == "" {
		return BatchVerdict{}, ErrInvalidArgument
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if !validConfig(c.cfg) {
		return BatchVerdict{}, ErrInvalidArgument
	}
	if len(visitors) > c.cfg.BatchLimit {
		return BatchVerdict{}, ErrInvalidArgument
	}
	for _, visitorID := range visitors {
		if visitorID == "" {
			return BatchVerdict{}, ErrInvalidArgument
		}
	}

	result := BatchVerdict{Verdicts: make([]VisitVerdict, 0, len(visitors))}
	var batchErr error
	for _, visitorID := range visitors {
		verdict, err := c.enterLocked(houseID, visitorID, at)
		result.Verdicts = append(result.Verdicts, verdict)
		if verdict.Accepted {
			result.Accepted++
		}
		switch verdict.Reason {
		case ReasonRepeat:
			result.Repeats++
		case ReasonUnknown:
			result.Unknown++
		}
		if verdict.Scanned > result.Scanned {
			result.Scanned = verdict.Scanned
		}
		if err != nil && !errors.Is(err, ErrVisitorPresent) && !errors.Is(err, ErrHouseMissing) && batchErr == nil {
			batchErr = err
		}
	}
	c.noteScannedLocked(result.Scanned)
	return result, batchErr
}

// Leave removes one visitor from a house.
func (c *VisitCache) Leave(houseID, visitorID string) error {
	if houseID == "" || visitorID == "" {
		return ErrInvalidArgument
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	house, exists := c.houses[houseID]
	if !exists {
		return ErrHouseMissing
	}
	record, exists := house.visits[visitorID]
	if !exists {
		return ErrVisitorMissing
	}

	charge := c.removeVisitRecordLocked(house, record)
	c.stats.Bytes -= charge
	return nil
}

// VisitorPresent reports whether one visitor is recorded inside a house.
func (c *VisitCache) VisitorPresent(houseID, visitorID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	house, exists := c.houses[houseID]
	if !exists {
		return false
	}
	_, exists = house.visits[visitorID]
	return exists
}

// VisitorCount reports how many visitors are inside one house.
func (c *VisitCache) VisitorCount(houseID string) int {
	c.mu.Lock()
	defer c.mu.Unlock()

	house, exists := c.houses[houseID]
	if !exists {
		return 0
	}
	return len(house.visits)
}

// Visitors reports the visitors inside one house in lexical order.
func (c *VisitCache) Visitors(houseID string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()

	house, exists := c.houses[houseID]
	if !exists {
		return []string{}
	}

	visitors := make([]string, 0, len(house.visits))
	for visitorID := range house.visits {
		visitors = append(visitors, visitorID)
	}
	sort.Strings(visitors)
	return visitors
}

// Evict removes the visits of one house that outlived the visit window.
func (c *VisitCache) Evict(houseID string, at uint64) (EvictResult, error) {
	if houseID == "" {
		return EvictResult{}, ErrInvalidArgument
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	house, exists := c.houses[houseID]
	if !exists {
		return EvictResult{}, ErrHouseMissing
	}

	result := c.evictHouseLocked(houseID, house, at)
	c.noteScannedLocked(result.Scanned)
	c.stats.Bytes -= result.Freed
	return result, nil
}

// EvictAll removes expired visits across every registered house.
func (c *VisitCache) EvictAll(at uint64) (EvictResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	result := EvictResult{}
	for index := 0; index < len(c.activeVisits); {
		record := c.activeVisits[index]
		result.Scanned++
		if !visitExpired(record.enteredAt, c.cfg.VisitTTL, at) {
			index++
			continue
		}

		house := c.houses[record.houseID]
		charge := c.removeVisitRecordLocked(house, record)
		result.Removed++
		result.Freed += charge
		c.stats.Expired++
	}
	result.Remaining = len(c.activeVisits)
	c.noteScannedLocked(result.Scanned)
	c.stats.Bytes -= result.Freed
	return result, nil
}

// Trim removes the least recently active houses beyond the requested count.
func (c *VisitCache) Trim(keep int) (int, error) {
	if keep < 0 {
		return 0, ErrInvalidArgument
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if keep >= len(c.houses) {
		return 0, nil
	}

	houseIDs := make([]string, 0, len(c.houses))
	for houseID := range c.houses {
		houseIDs = append(houseIDs, houseID)
	}
	sort.Slice(houseIDs, func(i, j int) bool {
		left := c.houses[houseIDs[i]]
		right := c.houses[houseIDs[j]]
		if left.seenAt != right.seenAt {
			return left.seenAt < right.seenAt
		}
		return houseIDs[i] < houseIDs[j]
	})

	removed := len(houseIDs) - keep
	for _, houseID := range houseIDs[:removed] {
		house := c.houses[houseID]
		c.stats.Bytes -= house.bytes
		c.removeHouseLocked(houseID, house)
	}
	c.stats.Trimmed += removed
	c.stats.Houses = len(c.houses)
	return removed, nil
}

// ResidentBytes reports the retained bytes of the instance.
func (c *VisitCache) ResidentBytes() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stats.Bytes
}

// ByteLimit reports the current byte budget.
func (c *VisitCache) ByteLimit() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg.ByteBudget
}

// ResizeBudget replaces the byte budget after validating it.
func (c *VisitCache) ResizeBudget(bytes int) error {
	if bytes <= 0 {
		return ErrInvalidArgument
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg.ByteBudget = bytes
	return nil
}

// Live reports how many houses are registered.
func (c *VisitCache) Live() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.houses)
}

// Generation reports the current checkpoint generation.
func (c *VisitCache) Generation() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.generation
}

// MarkGeneration advances the instance generation and returns the new marker.
func (c *VisitCache) MarkGeneration() (Witness, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.generation == ^uint64(0) {
		return Witness{}, ErrInvalidArgument
	}
	c.generation++
	c.stats.Generation = c.generation
	c.mark = c.witnessLocked()
	c.hasMark = true
	return c.mark, nil
}

// CurrentMark reports the current checkpoint marker.
func (c *VisitCache) CurrentMark() (Witness, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.mark, c.hasMark
}

// Stats reports the counters of the instance.
func (c *VisitCache) Stats() Stats {
	c.mu.Lock()
	defer c.mu.Unlock()

	stats := c.stats
	stats.Houses = len(c.houses)
	stats.Generation = c.generation
	return stats
}

// Snapshot exports an opaque copy of the whole instance.
func (c *VisitCache) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	payload := make([]byte, 0, 1024)
	payload = append(payload, snapshotMagic...)
	payload = appendSnapshotUint16(payload, snapshotVersion)
	payload = appendSnapshotConfig(payload, c.cfg)
	payload = appendSnapshotUint64(payload, c.generation)
	payload = appendSnapshotUint64(payload, uint64(c.stats.Visits))
	payload = appendSnapshotUint64(payload, uint64(c.stats.Repeats))
	payload = appendSnapshotUint64(payload, uint64(c.stats.Unknown))
	payload = appendSnapshotUint64(payload, uint64(c.stats.Expired))
	payload = appendSnapshotUint64(payload, uint64(c.stats.Trimmed))
	payload = appendSnapshotUint64(payload, uint64(c.stats.Restored))
	payload = appendSnapshotUint64(payload, uint64(c.stats.MaxScanned))

	houseIDs := make([]string, 0, len(c.houses))
	for houseID := range c.houses {
		houseIDs = append(houseIDs, houseID)
	}
	sort.Strings(houseIDs)
	payload = appendSnapshotUint64(payload, uint64(len(houseIDs)))

	for _, houseID := range houseIDs {
		house := c.houses[houseID]
		payload = appendSnapshotString(payload, houseID)
		payload = appendSnapshotString(payload, house.owner)
		payload = appendSnapshotUint64(payload, house.seenAt)

		visitorIDs := make([]string, 0, len(house.visits))
		for visitorID := range house.visits {
			visitorIDs = append(visitorIDs, visitorID)
		}
		sort.Strings(visitorIDs)
		payload = appendSnapshotUint64(payload, uint64(len(visitorIDs)))
		for _, visitorID := range visitorIDs {
			payload = appendSnapshotString(payload, visitorID)
			payload = appendSnapshotUint64(payload, house.visits[visitorID].enteredAt)
		}
	}

	snapshot := make([]byte, 0, len(payload)+crc32.Size)
	snapshot = append(snapshot, payload...)
	var checksum [4]byte
	binary.BigEndian.PutUint32(checksum[:], crc32.ChecksumIEEE(payload))
	snapshot = append(snapshot, checksum[:]...)
	return snapshot, nil
}

// Restore replaces the instance state with a snapshot.
func (c *VisitCache) Restore(data []byte) error {
	snapshot, err := decodeSnapshot(data)
	if err != nil {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.cfg = snapshot.cfg
	c.generation = nextGeneration(c.generation, snapshot.generation)
	c.houses = snapshot.houses
	c.ownerHouses = snapshot.ownerHouses
	c.activeVisits = snapshot.activeVisits
	c.stats = Stats{
		Visits:     snapshot.visits,
		Repeats:    snapshot.repeats,
		Unknown:    snapshot.unknown,
		Expired:    snapshot.expired,
		Trimmed:    snapshot.trimmed,
		Restored:   snapshot.restored + 1,
		MaxScanned: snapshot.maxScanned,
		Generation: c.generation,
	}
	c.stats.Bytes = c.residentBytesLocked()
	c.mark = c.witnessLocked()
	c.hasMark = true
	return nil
}

func (c *VisitCache) enterLocked(houseID, visitorID string, at uint64) (VisitVerdict, error) {
	house, exists := c.houses[houseID]
	if !exists {
		c.stats.Unknown++
		verdict := VisitVerdict{
			HouseID:   houseID,
			VisitorID: visitorID,
			Accepted:  false,
			Reason:    ReasonUnknown,
			Count:     0,
			Scanned:   1,
		}
		c.noteScannedLocked(verdict.Scanned)
		return verdict, ErrHouseMissing
	}

	if at > house.seenAt {
		house.seenAt = at
	}

	if _, exists := house.visits[visitorID]; exists {
		c.stats.Repeats++
		verdict := VisitVerdict{
			HouseID:   houseID,
			VisitorID: visitorID,
			Accepted:  false,
			Reason:    ReasonRepeat,
			Count:     len(house.visits),
			Scanned:   1,
		}
		c.noteScannedLocked(verdict.Scanned)
		return verdict, ErrVisitorPresent
	}

	visitorCharge := visitorByteCost(visitorID)
	if c.stats.Bytes+visitorCharge > c.cfg.ByteBudget {
		verdict := VisitVerdict{
			HouseID:   houseID,
			VisitorID: visitorID,
			Accepted:  false,
			Reason:    string(ErrByteBudget.Error()),
			Count:     len(house.visits),
			Scanned:   1,
		}
		c.noteScannedLocked(verdict.Scanned)
		return verdict, ErrByteBudget
	}

	record := &visitRecord{
		houseID:   houseID,
		visitorID: visitorID,
		enteredAt: at,
		index:     len(c.activeVisits),
	}
	house.visits[visitorID] = record
	c.activeVisits = append(c.activeVisits, record)
	house.bytes += visitorCharge
	c.stats.Bytes += visitorCharge
	c.stats.Visits++

	verdict := VisitVerdict{
		HouseID:   houseID,
		VisitorID: visitorID,
		Accepted:  true,
		Reason:    ReasonEntered,
		Count:     len(house.visits),
		Scanned:   1,
	}
	c.noteScannedLocked(verdict.Scanned)
	return verdict, nil
}

func (c *VisitCache) evictHouseLocked(houseID string, house *visitHouse, at uint64) EvictResult {
	result := EvictResult{HouseID: houseID}
	for _, record := range house.visits {
		result.Scanned++
		if !visitExpired(record.enteredAt, c.cfg.VisitTTL, at) {
			continue
		}

		charge := c.removeVisitRecordLocked(house, record)
		result.Removed++
		result.Freed += charge
		c.stats.Expired++
	}
	result.Remaining = len(house.visits)
	return result
}

func (c *VisitCache) removeHouseLocked(houseID string, house *visitHouse) {
	for _, record := range house.visits {
		c.removeActiveVisitLocked(record)
	}
	delete(c.houses, houseID)
	if owned := c.ownerHouses[house.owner]; owned != nil {
		delete(owned, houseID)
		if len(owned) == 0 {
			delete(c.ownerHouses, house.owner)
		}
	}
}

func (c *VisitCache) residentBytesLocked() int {
	total := 0
	for _, house := range c.houses {
		total += house.bytes
	}
	return total
}

func (c *VisitCache) removeActiveVisitLocked(record *visitRecord) {
	index := record.index
	lastIndex := len(c.activeVisits) - 1
	if index < 0 || index > lastIndex {
		return
	}

	if index != lastIndex {
		moved := c.activeVisits[lastIndex]
		c.activeVisits[index] = moved
		moved.index = index
	}
	c.activeVisits[lastIndex] = nil
	c.activeVisits = c.activeVisits[:lastIndex]
	record.index = -1
}

func (c *VisitCache) removeVisitRecordLocked(house *visitHouse, record *visitRecord) int {
	charge := visitorByteCost(record.visitorID)
	delete(house.visits, record.visitorID)
	house.bytes -= charge
	c.removeActiveVisitLocked(record)
	return charge
}

func (c *VisitCache) trackedVisitorsLocked() int {
	total := 0
	for _, house := range c.houses {
		total += len(house.visits)
	}
	return total
}

func (c *VisitCache) noteScannedLocked(scanned int) {
	if scanned > c.stats.MaxScanned {
		c.stats.MaxScanned = scanned
	}
}

func (c *VisitCache) witnessLocked() Witness {
	return Witness{
		Generation: c.generation,
		Houses:     len(c.houses),
		Visits:     c.stats.Visits,
		Tracked:    c.trackedVisitorsLocked(),
	}
}

func validConfig(cfg Config) bool {
	return cfg.MaxHouses > 0 &&
		cfg.MaxVisitors > 0 &&
		cfg.VisitTTL > 0 &&
		cfg.BatchLimit > 0 &&
		cfg.MaxRetained > 0 &&
		cfg.ByteBudget > 0
}

func visitExpired(enteredAt, ttl, at uint64) bool {
	if at < enteredAt {
		return false
	}
	return at-enteredAt >= ttl
}

func nextGeneration(current, checkpoint uint64) uint64 {
	larger := current
	if checkpoint > larger {
		larger = checkpoint
	}
	if larger == ^uint64(0) {
		return larger
	}
	return larger + 1
}

func houseByteCost(houseID, ownerID string) int {
	return len(houseID) + len(ownerID) + houseRecordBytes + ownerIndexRecordBytes
}

func visitorByteCost(visitorID string) int {
	return len(visitorID) + visitorRecordBytes
}

func appendSnapshotUint16(dst []byte, value uint16) []byte {
	var encoded [2]byte
	binary.BigEndian.PutUint16(encoded[:], value)
	return append(dst, encoded[:]...)
}

func appendSnapshotUint64(dst []byte, value uint64) []byte {
	var encoded [8]byte
	binary.BigEndian.PutUint64(encoded[:], value)
	return append(dst, encoded[:]...)
}

func appendSnapshotString(dst []byte, value string) []byte {
	dst = appendSnapshotUint64(dst, uint64(len(value)))
	return append(dst, value...)
}

func appendSnapshotConfig(dst []byte, cfg Config) []byte {
	dst = appendSnapshotUint64(dst, uint64(cfg.MaxHouses))
	dst = appendSnapshotUint64(dst, uint64(cfg.MaxVisitors))
	dst = appendSnapshotUint64(dst, cfg.VisitTTL)
	dst = appendSnapshotUint64(dst, uint64(cfg.BatchLimit))
	dst = appendSnapshotUint64(dst, uint64(cfg.MaxRetained))
	dst = appendSnapshotUint64(dst, uint64(cfg.ByteBudget))
	return dst
}

func (r *snapshotReader) take(length int) ([]byte, bool) {
	if length < 0 || r.pos > len(r.data) || length > len(r.data)-r.pos {
		return nil, false
	}
	value := r.data[r.pos : r.pos+length]
	r.pos += length
	return value, true
}

func (r *snapshotReader) readUint16() (uint16, bool) {
	value, ok := r.take(2)
	if !ok {
		return 0, false
	}
	return binary.BigEndian.Uint16(value), true
}

func (r *snapshotReader) readUint64() (uint64, bool) {
	value, ok := r.take(8)
	if !ok {
		return 0, false
	}
	return binary.BigEndian.Uint64(value), true
}

func (r *snapshotReader) readString() (string, bool) {
	length, ok := r.readUint64()
	if !ok || length > maxSerializableUint64 || length > uint64(len(r.data)-r.pos) {
		return "", false
	}
	value, ok := r.take(int(length))
	if !ok {
		return "", false
	}
	return string(value), true
}

func (r *snapshotReader) readConfig() (Config, bool) {
	maxHouses, ok := r.readUint64()
	if !ok || maxHouses > maxSerializableUint64 {
		return Config{}, false
	}
	maxVisitors, ok := r.readUint64()
	if !ok || maxVisitors > maxSerializableUint64 {
		return Config{}, false
	}
	visitTTL, ok := r.readUint64()
	if !ok {
		return Config{}, false
	}
	batchLimit, ok := r.readUint64()
	if !ok || batchLimit > maxSerializableUint64 {
		return Config{}, false
	}
	maxRetained, ok := r.readUint64()
	if !ok || maxRetained > maxSerializableUint64 {
		return Config{}, false
	}
	byteBudget, ok := r.readUint64()
	if !ok || byteBudget > maxSerializableUint64 {
		return Config{}, false
	}

	cfg := Config{
		MaxHouses:   int(maxHouses),
		MaxVisitors: int(maxVisitors),
		VisitTTL:    visitTTL,
		BatchLimit:  int(batchLimit),
		MaxRetained: int(maxRetained),
		ByteBudget:  int(byteBudget),
	}
	if !validConfig(cfg) {
		return Config{}, false
	}
	return cfg, true
}

func decodeSnapshot(data []byte) (*snapshotState, error) {
	if len(data) < crc32.Size {
		return nil, ErrBadSnapshot
	}

	payload := data[:len(data)-crc32.Size]
	expectedChecksum := binary.BigEndian.Uint32(data[len(data)-crc32.Size:])
	if crc32.ChecksumIEEE(payload) != expectedChecksum {
		return nil, ErrBadSnapshot
	}

	reader := &snapshotReader{data: payload}
	magic, ok := reader.take(len(snapshotMagic))
	if !ok || string(magic) != snapshotMagic {
		return nil, ErrBadSnapshot
	}
	version, ok := reader.readUint16()
	if !ok || version != snapshotVersion {
		return nil, ErrBadSnapshot
	}

	cfg, ok := reader.readConfig()
	if !ok {
		return nil, ErrBadSnapshot
	}
	generation, ok := reader.readUint64()
	if !ok || generation == 0 {
		return nil, ErrBadSnapshot
	}

	readCounter := func() (int, bool) {
		value, ok := reader.readUint64()
		if !ok || value > maxSerializableUint64 {
			return 0, false
		}
		return int(value), true
	}
	visits, ok := readCounter()
	if !ok {
		return nil, ErrBadSnapshot
	}
	repeats, ok := readCounter()
	if !ok {
		return nil, ErrBadSnapshot
	}
	unknown, ok := readCounter()
	if !ok {
		return nil, ErrBadSnapshot
	}
	expired, ok := readCounter()
	if !ok {
		return nil, ErrBadSnapshot
	}
	trimmed, ok := readCounter()
	if !ok {
		return nil, ErrBadSnapshot
	}
	restored, ok := readCounter()
	if !ok {
		return nil, ErrBadSnapshot
	}
	maxScanned, ok := readCounter()
	if !ok {
		return nil, ErrBadSnapshot
	}

	houseCountValue, ok := reader.readUint64()
	if !ok || houseCountValue > maxSerializableUint64 || houseCountValue > uint64(len(reader.data)-reader.pos) {
		return nil, ErrBadSnapshot
	}
	houseCount := int(houseCountValue)

	state := &snapshotState{
		cfg:         cfg,
		generation:  generation,
		visits:      visits,
		repeats:     repeats,
		unknown:     unknown,
		expired:     expired,
		trimmed:     trimmed,
		restored:    restored,
		maxScanned:  maxScanned,
		houses:      make(map[string]*visitHouse, houseCount),
		ownerHouses: make(map[string]map[string]struct{}),
	}

	for houseIndex := 0; houseIndex < houseCount; houseIndex++ {
		houseID, ok := reader.readString()
		if !ok || houseID == "" {
			return nil, ErrBadSnapshot
		}
		ownerID, ok := reader.readString()
		if !ok || ownerID == "" {
			return nil, ErrBadSnapshot
		}
		seenAt, ok := reader.readUint64()
		if !ok {
			return nil, ErrBadSnapshot
		}
		visitorCountValue, ok := reader.readUint64()
		if !ok || visitorCountValue > maxSerializableUint64 || visitorCountValue > uint64(len(reader.data)-reader.pos) {
			return nil, ErrBadSnapshot
		}
		visitorCount := int(visitorCountValue)

		house := &visitHouse{
			owner:  ownerID,
			visits: make(map[string]*visitRecord, visitorCount),
			seenAt: seenAt,
		}
		for visitorIndex := 0; visitorIndex < visitorCount; visitorIndex++ {
			visitorID, ok := reader.readString()
			if !ok || visitorID == "" {
				return nil, ErrBadSnapshot
			}
			enteredAt, ok := reader.readUint64()
			if !ok {
				return nil, ErrBadSnapshot
			}
			if _, duplicate := house.visits[visitorID]; duplicate {
				return nil, ErrBadSnapshot
			}
			record := &visitRecord{
				houseID:   houseID,
				visitorID: visitorID,
				enteredAt: enteredAt,
				index:     len(state.activeVisits),
			}
			house.visits[visitorID] = record
			state.activeVisits = append(state.activeVisits, record)
			house.bytes += visitorByteCost(visitorID)
		}
		house.bytes += houseByteCost(houseID, ownerID)

		if _, duplicate := state.houses[houseID]; duplicate {
			return nil, ErrBadSnapshot
		}
		state.houses[houseID] = house

		owned := state.ownerHouses[ownerID]
		if owned == nil {
			owned = make(map[string]struct{})
			state.ownerHouses[ownerID] = owned
		}
		owned[houseID] = struct{}{}
	}

	if reader.pos != len(reader.data) {
		return nil, ErrBadSnapshot
	}
	return state, nil
}
