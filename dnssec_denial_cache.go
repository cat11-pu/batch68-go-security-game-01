package task

import (
	"container/heap"
	"encoding/json"
	"errors"
	"math"
	"sort"
	"sync"
)

// Errors reported by the denial cache.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrZoneExists      = errors.New("zone already registered")
	ErrZoneNotFound    = errors.New("zone not found")
	ErrKeyRegression   = errors.New("zone key generation did not advance")
	ErrProofExists     = errors.New("proof already registered")
	ErrProofUnknown    = errors.New("proof not found")
	ErrProofOverlap    = errors.New("proof interval overlaps an existing interval")
	ErrProofExpired    = errors.New("proof signature expired")
	ErrProofCap        = errors.New("proof capacity exhausted")
	ErrNoCoverage      = errors.New("name not covered by any proof")
	ErrNameExists      = errors.New("name exists in the zone")
	ErrTypeExists      = errors.New("type exists at the name")
	ErrCacheFull       = errors.New("negative cache capacity exhausted")
	ErrBadSnapshot     = errors.New("malformed snapshot")
)

// Negative answer categories.
const (
	CategoryNXDOMAIN = "nxdomain"
	CategoryNODATA   = "nodata"

	wildcardType = "*"
)

// CacheConfig bounds one denial cache.
type CacheConfig struct {
	MaxZones         int
	MaxProofsPerZone int
	MaxCacheEntries  int
	MaxComparisons   int
}

// Zone is the externally visible state of one signed zone.
type Zone struct {
	ID      string
	SOATTL  int64
	KVNO    uint64
	Proofs  int
	Entries int
}

// Proof is one nsec interval and the types present at its owner.
type Proof struct {
	Zone    string
	Owner   string
	Next    string
	Types   []string
	KVNO    uint64
	Expires int64
}

// NegativeEntry is one cached negative answer.
type NegativeEntry struct {
	Zone     string
	Name     string
	Type     string
	Category string
	Expires  int64
	KVNO     uint64
}

// CacheStats counts the activity of one denial cache.
type CacheStats struct {
	Zones       int
	Proofs      int
	Entries     int
	Proved      int
	Reused      int
	Expired     int
	Invalidated int
	Rejected    int
	Comparisons int
}

type cacheKey struct {
	zone   string
	name   string
	rrtype string
}

type cachedEntry struct {
	NegativeEntry
	supportingOwner string
	heapIndex       int
}

type zoneState struct {
	view       Zone
	proofs     []Proof
	entryCount int
}

type entryHeap []*cachedEntry

func (h entryHeap) Len() int { return len(h) }

func (h entryHeap) Less(i, j int) bool {
	if h[i].Expires != h[j].Expires {
		return h[i].Expires < h[j].Expires
	}
	if h[i].Zone != h[j].Zone {
		return h[i].Zone < h[j].Zone
	}
	if h[i].Name != h[j].Name {
		return h[i].Name < h[j].Name
	}
	return h[i].Type < h[j].Type
}

func (h entryHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].heapIndex = i
	h[j].heapIndex = j
}

func (h *entryHeap) Push(value any) {
	entry := value.(*cachedEntry)
	entry.heapIndex = len(*h)
	*h = append(*h, entry)
}

func (h *entryHeap) Pop() any {
	old := *h
	last := len(old) - 1
	entry := old[last]
	old[last] = nil
	*h = old[:last]
	entry.heapIndex = -1
	return entry
}

// DenialCache validates denial-of-existence proofs and caches negative
// answers under the soa minimum ttl of each zone.
type DenialCache struct {
	cfg        CacheConfig
	mu         sync.Mutex
	seq        uint64
	zones      map[string]*zoneState
	entries    map[cacheKey]*cachedEntry
	expiryHeap entryHeap
	stats      CacheStats
}

// NewDenialCache builds an empty cache with the given bounds.
func NewDenialCache(cfg CacheConfig) *DenialCache {
	return &DenialCache{
		cfg:        cfg,
		seq:        1,
		zones:      make(map[string]*zoneState),
		entries:    make(map[cacheKey]*cachedEntry),
		expiryHeap: make(entryHeap, 0),
	}
}

// Configure replaces the bounds of the cache.
func (c *DenialCache) Configure(cfg CacheConfig) error {
	if !validCacheConfig(cfg) {
		return ErrInvalidArgument
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg = cfg
	return nil
}

// Config returns the bounds the cache was built with.
func (c *DenialCache) Config() CacheConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// Sequence reports the next logical sequence number.
func (c *DenialCache) Sequence() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.seq
}

// AddZone registers one signed zone with its soa minimum ttl.
func (c *DenialCache) AddZone(id string, soaTTL int64) (Zone, error) {
	if id == "" || soaTTL < 0 {
		return Zone{}, ErrInvalidArgument
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if _, exists := c.zones[id]; exists {
		c.stats.Rejected++
		return Zone{}, ErrZoneExists
	}
	if len(c.zones) >= c.cfg.MaxZones {
		c.stats.Rejected++
		return Zone{}, ErrCacheFull
	}

	c.zones[id] = &zoneState{view: Zone{ID: id, SOATTL: soaTTL, KVNO: 1}}
	c.seq++
	return c.zones[id].view, nil
}

// Zone returns the public view of one zone.
func (c *DenialCache) Zone(id string) (Zone, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	zone, ok := c.zones[id]
	if !ok {
		return Zone{}, false
	}
	view := zone.view
	view.Proofs = len(zone.proofs)
	view.Entries = zone.entryCount
	return view, true
}

// Zones reports how many zones are registered.
func (c *DenialCache) Zones() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.zones)
}

// RotateZoneKey advances the key generation of one zone and drops its proofs
// and cached answers.
func (c *DenialCache) RotateZoneKey(id string, kvno uint64) (Zone, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	zone, ok := c.zones[id]
	if !ok {
		c.stats.Rejected++
		return Zone{}, ErrZoneNotFound
	}
	if kvno <= zone.view.KVNO {
		c.stats.Rejected++
		return Zone{}, ErrKeyRegression
	}

	c.stats.Invalidated += c.clearZoneLocked(zone)
	zone.view.KVNO = kvno
	zone.view.Proofs = 0
	zone.view.Entries = 0
	c.seq++
	return zone.view, nil
}

// ZoneKey reports the current key generation of one zone.
func (c *DenialCache) ZoneKey(id string) (uint64, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	zone, ok := c.zones[id]
	if !ok {
		return 0, false
	}
	return zone.view.KVNO, true
}

// AddProof registers one denial interval for a zone under the current key
// generation.
func (c *DenialCache) AddProof(zoneID, owner, next string, types []string, expires int64) (Proof, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	zone, ok := c.zones[zoneID]
	if !ok {
		c.stats.Rejected++
		return Proof{}, ErrZoneNotFound
	}
	if owner == "" || next == "" || owner >= next {
		c.stats.Rejected++
		return Proof{}, ErrInvalidArgument
	}
	for _, rrtype := range types {
		if rrtype == "" {
			c.stats.Rejected++
			return Proof{}, ErrInvalidArgument
		}
	}
	if len(zone.proofs) >= c.cfg.MaxProofsPerZone {
		c.stats.Rejected++
		return Proof{}, ErrProofCap
	}

	position, compared := searchOwnerIndex(zone.proofs, owner)
	c.stats.Comparisons += compared
	if position < len(zone.proofs) && zone.proofs[position].Owner == owner {
		c.stats.Rejected++
		return Proof{}, ErrProofExists
	}
	if position > 0 {
		previous := zone.proofs[position-1]
		if owner < previous.Next {
			c.stats.Rejected++
			return Proof{}, ErrProofOverlap
		}
	}
	if position < len(zone.proofs) {
		successorOwner := zone.proofs[position].Owner
		if next > successorOwner {
			c.stats.Rejected++
			return Proof{}, ErrProofOverlap
		}
	}

	proof := Proof{
		Zone:    zoneID,
		Owner:   owner,
		Next:    next,
		Types:   cloneStringSlice(types),
		KVNO:    zone.view.KVNO,
		Expires: expires,
	}
	zone.proofs = append(zone.proofs, Proof{})
	copy(zone.proofs[position+1:], zone.proofs[position:])
	zone.proofs[position] = proof
	zone.view.Proofs = len(zone.proofs)
	c.seq++
	return cloneProof(proof), nil
}

// RemoveProof drops one interval of a zone.
func (c *DenialCache) RemoveProof(zoneID, owner string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	zone, ok := c.zones[zoneID]
	if !ok {
		return ErrZoneNotFound
	}
	position, _ := searchOwnerIndex(zone.proofs, owner)
	if position >= len(zone.proofs) || zone.proofs[position].Owner != owner {
		return ErrProofUnknown
	}
	zone.proofs = append(zone.proofs[:position], zone.proofs[position+1:]...)
	zone.view.Proofs = len(zone.proofs)
	c.seq++
	return nil
}

// ProofsOf lists the intervals of one zone in ascending owner order.
func (c *DenialCache) ProofsOf(zoneID string) []Proof {
	c.mu.Lock()
	defer c.mu.Unlock()

	zone, ok := c.zones[zoneID]
	if !ok {
		return nil
	}
	result := make([]Proof, len(zone.proofs))
	for i, proof := range zone.proofs {
		result[i] = cloneProof(proof)
	}
	return result
}

// Proof returns one interval of a zone.
func (c *DenialCache) Proof(zoneID, owner string) (Proof, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	zone, ok := c.zones[zoneID]
	if !ok {
		return Proof{}, false
	}
	position, _ := searchOwnerIndex(zone.proofs, owner)
	if position >= len(zone.proofs) || zone.proofs[position].Owner != owner {
		return Proof{}, false
	}
	return cloneProof(zone.proofs[position]), true
}

// CheckCoverage reports the interval that proves one name does not exist.
func (c *DenialCache) CheckCoverage(zoneID, name string) (Proof, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	zone, ok := c.zones[zoneID]
	if !ok {
		c.stats.Rejected++
		return Proof{}, ErrZoneNotFound
	}
	proof, compared, err := findNXCoverage(zone.proofs, name)
	c.stats.Comparisons += compared
	if err != nil {
		c.stats.Rejected++
		return Proof{}, err
	}
	return cloneProof(proof), nil
}

// ProveNXDOMAIN validates a denial proof for one absent name and caches the
// answer.
func (c *DenialCache) ProveNXDOMAIN(zoneID, name string, now int64) (NegativeEntry, error) {
	if name == "" {
		return NegativeEntry{}, ErrInvalidArgument
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	zone, ok := c.zones[zoneID]
	if !ok {
		c.stats.Rejected++
		return NegativeEntry{}, ErrZoneNotFound
	}
	proof, compared, err := findNXCoverage(zone.proofs, name)
	c.stats.Comparisons += compared
	if err != nil {
		c.stats.Rejected++
		return NegativeEntry{}, err
	}
	if proof.Expires <= now {
		c.stats.Rejected++
		return NegativeEntry{}, ErrProofExpired
	}

	expires := conclusionExpiry(now, zone.view.SOATTL, proof.Expires)
	key := cacheKey{zone: zoneID, name: name, rrtype: wildcardType}
	if existing := c.entries[key]; existing != nil {
		if c.entryReusableLocked(zone, existing, now) && existing.supportingOwner == proof.Owner {
			c.stats.Reused++
			return existing.NegativeEntry, nil
		}
		if existing.Expires <= now {
			c.stats.Expired++
		}
		c.removeEntryLocked(key)
	}

	if len(c.entries) >= c.cfg.MaxCacheEntries {
		c.stats.Rejected++
		return NegativeEntry{}, ErrCacheFull
	}

	entry := &cachedEntry{
		NegativeEntry: NegativeEntry{
			Zone:     zoneID,
			Name:     name,
			Type:     wildcardType,
			Category: CategoryNXDOMAIN,
			Expires:  expires,
			KVNO:     zone.view.KVNO,
		},
		supportingOwner: proof.Owner,
		heapIndex:       -1,
	}
	c.entries[key] = entry
	zone.entryCount++
	heap.Push(&c.expiryHeap, entry)
	c.stats.Proved++
	c.seq++
	return entry.NegativeEntry, nil
}

// ProveNODATA validates a denial proof for one absent type and caches the
// answer.
func (c *DenialCache) ProveNODATA(zoneID, name, rrtype string, now int64) (NegativeEntry, error) {
	if name == "" || rrtype == "" {
		return NegativeEntry{}, ErrInvalidArgument
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	zone, ok := c.zones[zoneID]
	if !ok {
		c.stats.Rejected++
		return NegativeEntry{}, ErrZoneNotFound
	}
	position, compared := searchOwnerIndex(zone.proofs, name)
	c.stats.Comparisons += compared
	if position >= len(zone.proofs) || zone.proofs[position].Owner != name {
		c.stats.Rejected++
		return NegativeEntry{}, ErrNoCoverage
	}
	proof := zone.proofs[position]
	if proof.Expires <= now {
		c.stats.Rejected++
		return NegativeEntry{}, ErrProofExpired
	}
	if proofHasType(proof.Types, rrtype) {
		c.stats.Rejected++
		return NegativeEntry{}, ErrTypeExists
	}

	expires := conclusionExpiry(now, zone.view.SOATTL, proof.Expires)
	key := cacheKey{zone: zoneID, name: name, rrtype: rrtype}
	if existing := c.entries[key]; existing != nil {
		if c.entryReusableLocked(zone, existing, now) {
			c.stats.Reused++
			return existing.NegativeEntry, nil
		}
		if existing.Expires <= now {
			c.stats.Expired++
		}
		c.removeEntryLocked(key)
	}

	if len(c.entries) >= c.cfg.MaxCacheEntries {
		c.stats.Rejected++
		return NegativeEntry{}, ErrCacheFull
	}

	entry := &cachedEntry{
		NegativeEntry: NegativeEntry{
			Zone:     zoneID,
			Name:     name,
			Type:     rrtype,
			Category: CategoryNODATA,
			Expires:  expires,
			KVNO:     zone.view.KVNO,
		},
		supportingOwner: name,
		heapIndex:       -1,
	}
	c.entries[key] = entry
	zone.entryCount++
	heap.Push(&c.expiryHeap, entry)
	c.stats.Proved++
	c.seq++
	return entry.NegativeEntry, nil
}

// LookupNegative returns one cached negative answer that has not expired and
// is still supported by the current generation and interval.
func (c *DenialCache) LookupNegative(zoneID, name, rrtype string, now int64) (NegativeEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	key := cacheKey{zone: zoneID, name: name, rrtype: rrtype}
	entry, ok := c.entries[key]
	if !ok {
		return NegativeEntry{}, false
	}
	zone := c.zones[zoneID]
	if zone == nil || !c.entryUsableLocked(zone, entry, now) {
		if entry.Expires <= now {
			c.stats.Expired++
		}
		c.removeEntryLocked(key)
		return NegativeEntry{}, false
	}
	return entry.NegativeEntry, true
}

// PurgeExpired removes every cached answer that expired at or before now.
func (c *DenialCache) PurgeExpired(now int64) int {
	c.mu.Lock()
	defer c.mu.Unlock()

	removed := 0
	for c.expiryHeap.Len() > 0 && c.expiryHeap[0].Expires <= now {
		entry := heap.Pop(&c.expiryHeap).(*cachedEntry)
		key := cacheKey{zone: entry.Zone, name: entry.Name, rrtype: entry.Type}
		delete(c.entries, key)
		if zone := c.zones[entry.Zone]; zone != nil && zone.entryCount > 0 {
			zone.entryCount--
		}
		removed++
	}
	c.stats.Expired += removed
	return removed
}

// InvalidateZone drops every proof and cached answer of one zone.
func (c *DenialCache) InvalidateZone(zoneID string) int {
	c.mu.Lock()
	defer c.mu.Unlock()

	zone, ok := c.zones[zoneID]
	if !ok {
		return 0
	}
	dropped := c.clearZoneLocked(zone)
	c.stats.Invalidated += dropped
	delete(c.zones, zoneID)
	return dropped
}

// Entries reports how many negative answers are cached.
func (c *DenialCache) Entries() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// ZoneEntries reports how many negative answers one zone holds.
func (c *DenialCache) ZoneEntries(zoneID string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	zone, ok := c.zones[zoneID]
	if !ok {
		return 0
	}
	return zone.entryCount
}

// NextExpiry reports the earliest cached expiry of one zone.
func (c *DenialCache) NextExpiry(zoneID string) (int64, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	zone, ok := c.zones[zoneID]
	if !ok || zone.entryCount == 0 {
		return 0, false
	}
	earliest := int64(0)
	first := true
	for _, entry := range c.entries {
		if entry.Zone != zoneID {
			continue
		}
		if first || entry.Expires < earliest {
			earliest = entry.Expires
			first = false
		}
	}
	return earliest, true
}

// Stats reports the counters of the cache.
func (c *DenialCache) Stats() CacheStats {
	c.mu.Lock()
	defer c.mu.Unlock()

	stats := c.stats
	stats.Zones = len(c.zones)
	stats.Proofs = 0
	for _, zone := range c.zones {
		stats.Proofs += len(zone.proofs)
	}
	stats.Entries = len(c.entries)
	return stats
}

// Snapshot exports zones, proofs, cached answers and counters.
func (c *DenialCache) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	zoneIDs := make([]string, 0, len(c.zones))
	for zoneID := range c.zones {
		zoneIDs = append(zoneIDs, zoneID)
	}
	sort.Strings(zoneIDs)

	snapshot := cacheSnapshot{
		Config:  c.cfg,
		Seq:     c.seq,
		Zones:   make([]Zone, 0, len(zoneIDs)),
		Proofs:  make([]Proof, 0),
		Entries: make([]NegativeEntry, 0, len(c.entries)),
		Stats:   c.stats,
	}

	for _, zoneID := range zoneIDs {
		zone := c.zones[zoneID]
		view := zone.view
		view.Proofs = len(zone.proofs)
		view.Entries = zone.entryCount
		snapshot.Zones = append(snapshot.Zones, view)
		for _, proof := range zone.proofs {
			snapshot.Proofs = append(snapshot.Proofs, cloneProof(proof))
		}
	}
	for _, entry := range c.entries {
		snapshot.Entries = append(snapshot.Entries, entry.NegativeEntry)
	}
	sort.Slice(snapshot.Entries, func(i, j int) bool {
		left, right := snapshot.Entries[i], snapshot.Entries[j]
		if left.Zone != right.Zone {
			return left.Zone < right.Zone
		}
		if left.Name != right.Name {
			return left.Name < right.Name
		}
		return left.Type < right.Type
	})

	snapshot.Stats.Zones = len(snapshot.Zones)
	snapshot.Stats.Proofs = len(snapshot.Proofs)
	snapshot.Stats.Entries = len(snapshot.Entries)
	return marshalCacheSnapshot(snapshot)
}

// Restore replaces the whole cache state with a snapshot.
func (c *DenialCache) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot cacheSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if !validCacheConfig(snapshot.Config) || snapshot.Seq == 0 || !validStats(snapshot.Stats) {
		return ErrBadSnapshot
	}

	zones := make(map[string]*zoneState, len(snapshot.Zones))
	for _, view := range snapshot.Zones {
		if view.ID == "" || view.SOATTL < 0 || view.KVNO == 0 {
			return ErrBadSnapshot
		}
		if _, exists := zones[view.ID]; exists {
			return ErrBadSnapshot
		}
		zones[view.ID] = &zoneState{view: view}
	}

	proofCount := 0
	for _, exported := range snapshot.Proofs {
		zone, ok := zones[exported.Zone]
		if !ok || exported.Owner == "" || exported.Next == "" || exported.Owner >= exported.Next {
			return ErrBadSnapshot
		}
		for _, rrtype := range exported.Types {
			if rrtype == "" {
				return ErrBadSnapshot
			}
		}
		if exported.KVNO != zone.view.KVNO {
			return ErrBadSnapshot
		}
		zone.proofs = append(zone.proofs, cloneProof(exported))
		proofCount++
	}
	for _, zone := range zones {
		sort.Slice(zone.proofs, func(i, j int) bool {
			return zone.proofs[i].Owner < zone.proofs[j].Owner
		})
		for index, proof := range zone.proofs {
			if index == 0 {
				continue
			}
			previous := zone.proofs[index-1]
			if previous.Owner == proof.Owner || previous.Next > proof.Owner {
				return ErrBadSnapshot
			}
		}
		zone.view.Proofs = len(zone.proofs)
		zone.view.Entries = 0
	}

	entries := make(map[cacheKey]*cachedEntry, len(snapshot.Entries))
	heapEntries := make(entryHeap, 0, len(snapshot.Entries))
	for _, exported := range snapshot.Entries {
		zone, ok := zones[exported.Zone]
		if !ok || exported.Name == "" || exported.Expires <= 0 || exported.KVNO != zone.view.KVNO {
			return ErrBadSnapshot
		}
		key := cacheKey{zone: exported.Zone, name: exported.Name, rrtype: exported.Type}
		if _, exists := entries[key]; exists {
			return ErrBadSnapshot
		}

		supportingOwner := ""
		switch exported.Category {
		case CategoryNXDOMAIN:
			if exported.Type != wildcardType {
				return ErrBadSnapshot
			}
			proof, _, err := findNXCoverage(zone.proofs, exported.Name)
			if err != nil || exported.Expires > proof.Expires {
				return ErrBadSnapshot
			}
			supportingOwner = proof.Owner
		case CategoryNODATA:
			if exported.Type == "" || exported.Type == wildcardType {
				return ErrBadSnapshot
			}
			position, _ := searchOwnerIndex(zone.proofs, exported.Name)
			if position >= len(zone.proofs) || zone.proofs[position].Owner != exported.Name {
				return ErrBadSnapshot
			}
			proof := zone.proofs[position]
			if proofHasType(proof.Types, exported.Type) || exported.Expires > proof.Expires {
				return ErrBadSnapshot
			}
			supportingOwner = exported.Name
		default:
			return ErrBadSnapshot
		}

		entry := &cachedEntry{
			NegativeEntry:   exported,
			supportingOwner: supportingOwner,
			heapIndex:       -1,
		}
		entries[key] = entry
		zone.entryCount++
		heapEntries = append(heapEntries, entry)
	}
	for _, zone := range zones {
		zone.view.Entries = zone.entryCount
	}
	heap.Init(&heapEntries)
	for index, entry := range heapEntries {
		entry.heapIndex = index
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg = snapshot.Config
	c.seq = snapshot.Seq
	c.zones = zones
	c.entries = entries
	c.expiryHeap = heapEntries
	c.stats = snapshot.Stats
	c.stats.Zones = len(zones)
	c.stats.Proofs = proofCount
	c.stats.Entries = len(entries)
	return nil
}

func (c *DenialCache) clearZoneLocked(zone *zoneState) int {
	dropped := len(zone.proofs) + zone.entryCount
	kept := make(entryHeap, 0, len(c.expiryHeap))
	for _, entry := range c.expiryHeap {
		if entry.Zone == zone.view.ID {
			delete(c.entries, cacheKey{zone: entry.Zone, name: entry.Name, rrtype: entry.Type})
			continue
		}
		entry.heapIndex = -1
		kept = append(kept, entry)
	}
	c.expiryHeap = kept
	heap.Init(&c.expiryHeap)
	for index, entry := range c.expiryHeap {
		entry.heapIndex = index
	}
	zone.proofs = nil
	zone.entryCount = 0
	zone.view.Entries = 0
	return dropped
}

func (c *DenialCache) removeEntryLocked(key cacheKey) {
	entry := c.entries[key]
	if entry == nil {
		return
	}
	heap.Remove(&c.expiryHeap, entry.heapIndex)
	delete(c.entries, key)
	if zone := c.zones[key.zone]; zone != nil && zone.entryCount > 0 {
		zone.entryCount--
	}
}

func (c *DenialCache) entryReusableLocked(zone *zoneState, entry *cachedEntry, now int64) bool {
	return entry.Expires > now && c.entryUsableLocked(zone, entry, now)
}

func (c *DenialCache) entryUsableLocked(zone *zoneState, entry *cachedEntry, now int64) bool {
	if entry.Expires <= now || entry.KVNO != zone.view.KVNO {
		return false
	}
	position, _ := searchOwnerIndex(zone.proofs, entry.supportingOwner)
	if position >= len(zone.proofs) || zone.proofs[position].Owner != entry.supportingOwner {
		return false
	}
	proof := zone.proofs[position]
	if proof.KVNO != entry.KVNO || proof.Expires <= now {
		return false
	}
	if entry.Expires > proof.Expires {
		return false
	}
	switch entry.Category {
	case CategoryNXDOMAIN:
		return entry.Name > proof.Owner && entry.Name < proof.Next
	case CategoryNODATA:
		return entry.Name == proof.Owner && !proofHasType(proof.Types, entry.Type)
	default:
		return false
	}
}

func searchOwnerIndex(proofs []Proof, owner string) (int, int) {
	compared := 0
	position := sort.Search(len(proofs), func(i int) bool {
		compared++
		return proofs[i].Owner >= owner
	})
	return position, compared
}

func findNXCoverage(proofs []Proof, name string) (Proof, int, error) {
	position, compared := searchOwnerIndex(proofs, name)
	if position < len(proofs) && proofs[position].Owner == name {
		return Proof{}, compared, ErrNameExists
	}
	if len(proofs) == 0 {
		return Proof{}, compared, ErrNoCoverage
	}
	if position == 0 {
		return Proof{}, compared, ErrNoCoverage
	}
	proof := proofs[position-1]
	if !(name > proof.Owner && name < proof.Next) {
		return Proof{}, compared, ErrNoCoverage
	}
	return proof, compared, nil
}

func conclusionExpiry(now, soaTTL, proofExpires int64) int64 {
	expiry := proofExpires
	if soaTTL <= 0 {
		return expiry
	}
	if now > math.MaxInt64-soaTTL {
		return math.MaxInt64
	}
	ttlExpiry := now + soaTTL
	if ttlExpiry < expiry {
		expiry = ttlExpiry
	}
	return expiry
}

func proofHasType(types []string, rrtype string) bool {
	for _, candidate := range types {
		if candidate == rrtype {
			return true
		}
	}
	return false
}

func cloneStringSlice(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	return append(make([]string, 0, len(values)), values...)
}

func cloneProof(proof Proof) Proof {
	proof.Types = cloneStringSlice(proof.Types)
	return proof
}

func validStats(stats CacheStats) bool {
	return stats.Zones >= 0 && stats.Proofs >= 0 && stats.Entries >= 0 &&
		stats.Proved >= 0 && stats.Reused >= 0 && stats.Expired >= 0 &&
		stats.Invalidated >= 0 && stats.Rejected >= 0 && stats.Comparisons >= 0
}

// cacheSnapshot is the serialized form written by Snapshot.
type cacheSnapshot struct {
	Config  CacheConfig
	Seq     uint64
	Zones   []Zone
	Proofs  []Proof
	Entries []NegativeEntry
	Stats   CacheStats
}

// marshalCacheSnapshot encodes a snapshot.
func marshalCacheSnapshot(snap cacheSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}

// validCacheConfig reports whether the bounds are usable.
func validCacheConfig(cfg CacheConfig) bool {
	return cfg.MaxZones > 0 && cfg.MaxProofsPerZone > 0 && cfg.MaxCacheEntries > 0 && cfg.MaxComparisons > 0
}
