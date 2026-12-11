package task

import (
	"container/heap"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"sort"
	"sync"
)

// Errors reported by the resolver cache.
var (
	ErrConfig      = errors.New("invalid resolver cache config")
	ErrArgument    = errors.New("invalid resolver cache argument")
	ErrEntryLimit  = errors.New("cache entry budget exhausted")
	ErrNotFound    = errors.New("cached record not found")
	ErrStaleRecord = errors.New("stale record generation")
	ErrExpired     = errors.New("cached record has expired")
	ErrSnapshot    = errors.New("malformed resolver cache snapshot")
	ErrInvariant   = errors.New("resolver cache invariant violated")
)

// Config bounds one resolver cache. MaxTTLTicks is the lifetime granted to a
// record at the moment it is resolved; changing it does not rewrite the expiry
// of records already held.
type Config struct {
	MaxEntries  int // records the cache may hold
	MaxTTLTicks int // lifetime of one cached record
	ExpireBatch int // records one expiry pass may drop
	MaxScan     int // entries one operation may inspect
}

// RecordSpec is one resolution result to cache.
type RecordSpec struct {
	Name    string
	Address string
}

// ResolveReceipt is the outcome of one accepted resolution.
type ResolveReceipt struct {
	Name             string
	Address          string
	RecordGeneration uint64
	Entries          int
	Scanned          int
	Revision         uint64
}

// RecordView reports one cached record. RecordGeneration is the generation the
// record was stored at and Hits counts the lookups accepted against it.
type RecordView struct {
	Name             string
	Address          string
	RecordGeneration uint64
	Hits             int
	ExpiresAt        uint64
	Revision         uint64
}

// LookupView reports one accepted lookup.
type LookupView struct {
	Name             string
	Address          string
	RecordGeneration uint64
	Hits             int
	Found            bool
}

// ExpireReport describes one expiry pass.
type ExpireReport struct {
	Expired   int
	Remaining int
	Scanned   int
	Revision  uint64
}

// Summary reports the shape of the cache.
type Summary struct {
	Entries          int
	Domains          int
	Clock            uint64
	RecordGeneration uint64
	Revision         uint64
}

// Stats counts the activity of one cache.
type Stats struct {
	Resolves int64
	Lookups  int64
	Hits     int64
	Misses   int64
	Stale    int64
	Expired  int64
	Rejected int64
	Restores int64
	Scanned  int
	Entries  int
	Revision uint64
}

// recordRow is one cached record. heapIndex makes the expiry entry updateable
// in place when a name is resolved again.
type recordRow struct {
	name       string
	address    string
	generation uint64
	hits       int
	expiresAt  uint64
	revision   uint64
	heapIndex  int
}

// expiryHeap orders records by expiry tick. It contains exactly one entry per
// live record, so expired work is never left behind as a tombstone.
type expiryHeap []*recordRow

func (h expiryHeap) Len() int { return len(h) }

func (h expiryHeap) Less(i, j int) bool {
	if h[i].expiresAt == h[j].expiresAt {
		return h[i].name < h[j].name
	}
	return h[i].expiresAt < h[j].expiresAt
}

func (h expiryHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	if h[i] != nil {
		h[i].heapIndex = i
	}
	if h[j] != nil {
		h[j].heapIndex = j
	}
}

func (h *expiryHeap) Push(value any) {
	row := value.(*recordRow)
	row.heapIndex = len(*h)
	*h = append(*h, row)
}

func (h *expiryHeap) Pop() any {
	old := *h
	n := len(old)
	row := old[n-1]
	old[n-1] = nil
	*h = old[:n-1]
	if row != nil {
		row.heapIndex = -1
	}
	return row
}

// DNSResolverCache arbitrates the record table and the expiry index. The record
// table keeps one address, one record generation and one expiry tick per name;
// the expiry index keeps the records ordered by expiry tick, the logical clock
// and the pending expiry work. Both subsystems share one entry budget, one
// record-generation counter, one clock and one set of counters.
type DNSResolverCache struct {
	cfg Config

	mu          sync.Mutex
	clock       uint64
	revision    uint64
	generation  uint64
	records     map[string]*recordRow
	expiry      expiryHeap
	deletedRows int
	stats       Stats
	lastResolve ResolveReceipt
	lastLookup  LookupView
	lastExpire  ExpireReport
}

// NewDNSResolverCache builds an empty cache whose logical clock and record
// generation start at zero.
func NewDNSResolverCache(cfg Config) *DNSResolverCache {
	return &DNSResolverCache{
		cfg:     cfg,
		records: make(map[string]*recordRow),
	}
}

// Config returns the bounds the cache was built with.
func (s *DNSResolverCache) Config() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive; the entry budget may be tightened below the number of records held
// and the held records are kept.
func (s *DNSResolverCache) Configure(cfg Config) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !validConfig(cfg) {
		s.stats.Rejected++
		return ErrConfig
	}
	s.cfg = cfg
	return nil
}

// Generation reports the current record generation.
func (s *DNSResolverCache) Generation() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.generation
}

// Clock reports the current logical clock.
func (s *DNSResolverCache) Clock() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.clock
}

// Advance moves the logical clock forward by the given number of ticks.
func (s *DNSResolverCache) Advance(ticks uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ticks == 0 || s.clock > ^uint64(0)-ticks {
		s.stats.Rejected++
		return ErrArgument
	}
	s.clock += ticks
	return nil
}

// Resolve caches one resolution result. A name that is already cached is
// replaced and receives the next record generation; a new name is rejected once
// the entry budget is full.
func (s *DNSResolverCache) Resolve(spec RecordSpec) (ResolveReceipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if spec.Name == "" || spec.Address == "" {
		s.stats.Rejected++
		return ResolveReceipt{}, ErrArgument
	}

	row, exists := s.records[spec.Name]
	if !exists && len(s.records) >= s.cfg.MaxEntries {
		s.stats.Rejected++
		return ResolveReceipt{}, ErrEntryLimit
	}

	s.generation++
	s.revision++
	expiresAt := addExpiry(s.clock, s.cfg.MaxTTLTicks)
	if exists {
		row.address = spec.Address
		row.generation = s.generation
		row.hits = 0
		row.expiresAt = expiresAt
		row.revision = s.revision
		heap.Fix(&s.expiry, row.heapIndex)
	} else {
		row = &recordRow{
			name:       spec.Name,
			address:    spec.Address,
			generation: s.generation,
			expiresAt:  expiresAt,
			revision:   s.revision,
			heapIndex:  -1,
		}
		s.records[spec.Name] = row
		heap.Push(&s.expiry, row)
	}

	s.stats.Resolves++
	s.stats.Scanned = 1
	receipt := ResolveReceipt{
		Name:             spec.Name,
		Address:          spec.Address,
		RecordGeneration: row.generation,
		Entries:          len(s.records),
		Scanned:          1,
		Revision:         s.revision,
	}
	s.lastResolve = receipt
	return receipt, nil
}

// Lookup reports one cached record for a caller that states the record
// generation it last saw. A record that was replaced or removed since then must
// not be served under the old generation.
func (s *DNSResolverCache) Lookup(name string, recordGeneration uint64) (LookupView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stats.Lookups++
	if name == "" {
		s.stats.Rejected++
		return LookupView{}, ErrArgument
	}

	row, ok := s.records[name]
	if !ok {
		s.stats.Misses++
		s.stats.Rejected++
		return LookupView{}, ErrNotFound
	}
	if row.generation != recordGeneration {
		s.stats.Stale++
		s.stats.Rejected++
		return LookupView{}, ErrStaleRecord
	}
	if s.clock >= row.expiresAt {
		s.stats.Rejected++
		return LookupView{}, ErrExpired
	}

	row.hits++
	s.stats.Hits++
	s.stats.Scanned = 1
	view := LookupView{
		Name:             row.name,
		Address:          row.address,
		RecordGeneration: row.generation,
		Hits:             row.hits,
		Found:            true,
	}
	s.lastLookup = view
	return view, nil
}

// Record reports one cached record.
func (s *DNSResolverCache) Record(name string) (RecordView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.records[name]
	if !ok {
		return RecordView{}, false
	}
	return recordView(row), true
}

// Records lists every cached record in ascending name order.
func (s *DNSResolverCache) Records() []RecordView {
	s.mu.Lock()
	defer s.mu.Unlock()
	views := make([]RecordView, 0, len(s.records))
	for _, row := range s.records {
		views = append(views, recordView(row))
	}
	sort.Slice(views, func(i, j int) bool { return views[i].Name < views[j].Name })
	return views
}

// Domains lists the cached names in ascending order.
func (s *DNSResolverCache) Domains() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	names := make([]string, 0, len(s.records))
	for name := range s.records {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// EntryCount reports how many records are cached.
func (s *DNSResolverCache) EntryCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.records)
}

// Hits reports how many lookups one record accepted.
func (s *DNSResolverCache) Hits(name string) (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.records[name]
	if !ok {
		return 0, false
	}
	return row.hits, true
}

// Expire drops at most the configured batch of records whose expiry tick has
// been reached.
func (s *DNSResolverCache) Expire() (ExpireReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	limit := s.cfg.ExpireBatch
	if limit > s.cfg.MaxScan {
		limit = s.cfg.MaxScan
	}
	if limit < 1 {
		limit = 1
	}

	scanned := 0
	expired := 0
	for expired < limit && len(s.expiry) > 0 {
		row := s.expiry[0]
		scanned++
		if row.expiresAt > s.clock {
			break
		}

		heap.Pop(&s.expiry)
		delete(s.records, row.name)
		s.deletedRows++
		s.generation++
		s.revision++
		s.stats.Expired++
		expired++
	}
	if scanned == 0 {
		scanned = 1
	}

	s.maybeShrinkLocked()
	report := ExpireReport{
		Expired:   expired,
		Remaining: len(s.records),
		Scanned:   scanned,
		Revision:  s.revision,
	}
	s.stats.Scanned = scanned
	s.lastExpire = report
	return report, nil
}

// Purge removes one cached record.
func (s *DNSResolverCache) Purge(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if name == "" {
		s.stats.Rejected++
		return ErrArgument
	}
	row, ok := s.records[name]
	if !ok {
		s.stats.Rejected++
		return ErrNotFound
	}
	heap.Remove(&s.expiry, row.heapIndex)
	delete(s.records, name)
	s.deletedRows++
	s.generation++
	s.revision++
	s.stats.Scanned = 1
	s.maybeShrinkLocked()
	return nil
}

// Snapshot exports the cache as opaque bytes.
func (s *DNSResolverCache) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	size := 256 + len(s.records)*40
	names := make([]string, 0, len(s.records))
	for name, row := range s.records {
		names = append(names, name)
		size += len(name) + len(row.address)
	}
	sort.Strings(names)

	data := make([]byte, 0, size)
	data = append(data, snapshotMagic[:]...)
	data = appendU32(data, snapshotVersion)

	data = appendI64(data, int64(s.cfg.MaxEntries))
	data = appendI64(data, int64(s.cfg.MaxTTLTicks))
	data = appendI64(data, int64(s.cfg.ExpireBatch))
	data = appendI64(data, int64(s.cfg.MaxScan))
	data = appendU64(data, s.clock)
	data = appendU64(data, s.revision)
	data = appendU64(data, s.generation)

	stats := s.stats
	stats.Entries = len(s.records)
	stats.Revision = s.revision
	data = appendStats(data, stats)

	data = appendResolveReceipt(data, s.lastResolve)
	data = appendLookupView(data, s.lastLookup)
	data = appendExpireReport(data, s.lastExpire)

	data = appendU32(data, uint32(len(names)))
	for _, name := range names {
		row := s.records[name]
		data = appendString(data, name)
		data = appendString(data, row.address)
		data = appendU64(data, row.generation)
		data = appendI64(data, int64(row.hits))
		data = appendU64(data, row.expiresAt)
		data = appendU64(data, row.revision)
	}

	data = appendU32(data, crc32.Checksum(data, crc32.IEEETable))
	return data, nil
}

// Restore replaces the whole cache with one exported earlier. The bounds, clock,
// record generation, records with their per-record generation and expiry tick,
// counters and last receipts of the snapshot are restored together; a malformed
// payload is rejected atomically.
func (s *DNSResolverCache) Restore(data []byte) error {
	restored, err := decodeSnapshot(data)
	if err != nil {
		s.mu.Lock()
		s.stats.Rejected++
		s.mu.Unlock()
		return ErrSnapshot
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if restored.revision == ^uint64(0) {
		s.stats.Rejected++
		return ErrSnapshot
	}
	restored.stats.Restores++
	s.cfg = restored.cfg
	s.clock = restored.clock
	s.revision = restored.revision + 1
	s.generation = restored.generation
	s.records = restored.records
	s.expiry = restored.expiry
	s.deletedRows = 0
	s.stats = restored.stats
	s.lastResolve = restored.lastResolve
	s.lastLookup = restored.lastLookup
	s.lastExpire = restored.lastExpire
	s.stats.Revision = s.revision
	return nil
}

// Validate checks the internal consistency of the cache.
func (s *DNSResolverCache) Validate() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !validConfig(s.cfg) {
		return ErrInvariant
	}
	if s.records == nil || len(s.expiry) != len(s.records) {
		return ErrInvariant
	}
	seen := make(map[*recordRow]struct{}, len(s.records))
	for name, row := range s.records {
		if row == nil || row.name != name || name == "" || row.address == "" {
			return ErrInvariant
		}
		if row.generation == 0 || row.generation > s.generation {
			return ErrInvariant
		}
		if row.revision == 0 || row.revision > s.revision || row.hits < 0 {
			return ErrInvariant
		}
		if row.expiresAt == 0 {
			return ErrInvariant
		}
		if row.heapIndex < 0 || row.heapIndex >= len(s.expiry) || s.expiry[row.heapIndex] != row {
			return ErrInvariant
		}
		seen[row] = struct{}{}
	}
	if len(seen) != len(s.records) {
		return ErrInvariant
	}
	for i, row := range s.expiry {
		if row == nil {
			return ErrInvariant
		}
		if _, ok := s.records[row.name]; !ok {
			return ErrInvariant
		}
		if row.heapIndex != i {
			return ErrInvariant
		}
		if i > 0 && s.expiry.Less(i, (i-1)/2) {
			return ErrInvariant
		}
	}
	return nil
}

// Summary reports the shape of the cache.
func (s *DNSResolverCache) Summary() Summary {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Summary{
		Entries:          len(s.records),
		Domains:          len(s.records),
		Clock:            s.clock,
		RecordGeneration: s.generation,
		Revision:         s.revision,
	}
}

// Stats reports the counters of the cache.
func (s *DNSResolverCache) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	stats := s.stats
	stats.Entries = len(s.records)
	stats.Revision = s.revision
	return stats
}

// LastResolve reports the most recent accepted resolution.
func (s *DNSResolverCache) LastResolve() ResolveReceipt {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastResolve
}

// LastLookup reports the most recent accepted lookup.
func (s *DNSResolverCache) LastLookup() LookupView {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastLookup
}

// LastExpire reports the most recent expiry pass.
func (s *DNSResolverCache) LastExpire() ExpireReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastExpire
}

func recordView(row *recordRow) RecordView {
	return RecordView{
		Name:             row.name,
		Address:          row.address,
		RecordGeneration: row.generation,
		Hits:             row.hits,
		ExpiresAt:        row.expiresAt,
		Revision:         row.revision,
	}
}

func validConfig(cfg Config) bool {
	return cfg.MaxEntries > 0 &&
		cfg.MaxTTLTicks > 0 &&
		cfg.ExpireBatch > 0 &&
		cfg.MaxScan > 0
}

func addExpiry(clock uint64, ttl int) uint64 {
	if ttl <= 0 {
		return clock
	}
	if uint64(ttl) > ^uint64(0)-clock {
		return ^uint64(0)
	}
	return clock + uint64(ttl)
}

// maybeShrinkLocked releases oversized map and heap backing stores after rows
// have been deleted. Rebuilding is amortised over halving the live set.
func (s *DNSResolverCache) maybeShrinkLocked() {
	if len(s.records) == 0 && s.deletedRows > 0 {
		s.records = make(map[string]*recordRow)
		s.deletedRows = 0
	} else if s.deletedRows >= len(s.records) && len(s.records) > 0 {
		records := make(map[string]*recordRow, len(s.records))
		for name, row := range s.records {
			records[name] = row
		}
		s.records = records
		s.deletedRows = 0
	}
	if len(s.records) == 0 && len(s.expiry) == 0 && cap(s.expiry) > 64 {
		s.expiry = nil
	} else if cap(s.expiry) > 64 && len(s.expiry) <= cap(s.expiry)/4 {
		expiry := make(expiryHeap, len(s.expiry))
		copy(expiry, s.expiry)
		s.expiry = expiry
	}
}

var snapshotMagic = [8]byte{'D', 'N', 'S', 'R', 'C', 'A', 'C', '1'}

const snapshotVersion uint32 = 1

func appendU32(dst []byte, value uint32) []byte {
	return binary.BigEndian.AppendUint32(dst, value)
}

func appendU64(dst []byte, value uint64) []byte {
	return binary.BigEndian.AppendUint64(dst, value)
}

func appendI64(dst []byte, value int64) []byte {
	return appendU64(dst, uint64(value))
}

func appendString(dst []byte, value string) []byte {
	dst = appendU32(dst, uint32(len(value)))
	return append(dst, value...)
}

func appendStats(dst []byte, stats Stats) []byte {
	dst = appendI64(dst, stats.Resolves)
	dst = appendI64(dst, stats.Lookups)
	dst = appendI64(dst, stats.Hits)
	dst = appendI64(dst, stats.Misses)
	dst = appendI64(dst, stats.Stale)
	dst = appendI64(dst, stats.Expired)
	dst = appendI64(dst, stats.Rejected)
	dst = appendI64(dst, stats.Restores)
	dst = appendI64(dst, int64(stats.Scanned))
	dst = appendI64(dst, int64(stats.Entries))
	return appendU64(dst, stats.Revision)
}

func appendResolveReceipt(dst []byte, receipt ResolveReceipt) []byte {
	dst = appendString(dst, receipt.Name)
	dst = appendString(dst, receipt.Address)
	dst = appendU64(dst, receipt.RecordGeneration)
	dst = appendI64(dst, int64(receipt.Entries))
	dst = appendI64(dst, int64(receipt.Scanned))
	return appendU64(dst, receipt.Revision)
}

func appendLookupView(dst []byte, view LookupView) []byte {
	dst = appendString(dst, view.Name)
	dst = appendString(dst, view.Address)
	dst = appendU64(dst, view.RecordGeneration)
	dst = appendI64(dst, int64(view.Hits))
	if view.Found {
		dst = append(dst, 1)
	} else {
		dst = append(dst, 0)
	}
	return dst
}

func appendExpireReport(dst []byte, report ExpireReport) []byte {
	dst = appendI64(dst, int64(report.Expired))
	dst = appendI64(dst, int64(report.Remaining))
	dst = appendI64(dst, int64(report.Scanned))
	return appendU64(dst, report.Revision)
}

type snapshotState struct {
	cfg         Config
	clock       uint64
	revision    uint64
	generation  uint64
	records     map[string]*recordRow
	expiry      expiryHeap
	stats       Stats
	lastResolve ResolveReceipt
	lastLookup  LookupView
	lastExpire  ExpireReport
}

func decodeSnapshot(data []byte) (*snapshotState, error) {
	if len(data) < 4 {
		return nil, ErrSnapshot
	}
	payload := data[:len(data)-4]
	wantChecksum := binary.BigEndian.Uint32(data[len(data)-4:])
	if crc32.Checksum(payload, crc32.IEEETable) != wantChecksum {
		return nil, ErrSnapshot
	}

	d := snapshotDecoder{data: payload}
	magic := d.bytes(len(snapshotMagic))
	if d.err || string(magic) != string(snapshotMagic[:]) {
		return nil, ErrSnapshot
	}
	if d.u32() != snapshotVersion {
		return nil, ErrSnapshot
	}

	var state snapshotState
	state.cfg = Config{
		MaxEntries:  d.intValue(),
		MaxTTLTicks: d.intValue(),
		ExpireBatch: d.intValue(),
		MaxScan:     d.intValue(),
	}
	state.clock = d.u64()
	state.revision = d.u64()
	state.generation = d.u64()
	state.stats = d.statsValue()
	state.lastResolve = d.resolveReceiptValue()
	state.lastLookup = d.lookupViewValue()
	state.lastExpire = d.expireReportValue()

	count := d.u32()
	if d.err || count > uint32(len(payload)/24) {
		return nil, ErrSnapshot
	}

	state.records = make(map[string]*recordRow, int(count))
	for i := uint32(0); i < count; i++ {
		name := d.stringValue()
		address := d.stringValue()
		generation := d.u64()
		hits := d.intValue()
		expiresAt := d.u64()
		revision := d.u64()
		if d.err {
			break
		}
		if name == "" || address == "" || generation == 0 || hits < 0 ||
			expiresAt == 0 || revision == 0 {
			return nil, ErrSnapshot
		}
		if _, exists := state.records[name]; exists {
			return nil, ErrSnapshot
		}
		state.records[name] = &recordRow{
			name:       name,
			address:    address,
			generation: generation,
			hits:       hits,
			expiresAt:  expiresAt,
			revision:   revision,
			heapIndex:  -1,
		}
	}
	if d.err || d.remaining() != 0 {
		return nil, ErrSnapshot
	}
	if !validConfig(state.cfg) || len(state.records) != int(count) {
		return nil, ErrSnapshot
	}
	if state.stats.Entries != len(state.records) ||
		state.stats.Revision != state.revision ||
		!validStats(state.stats) {
		return nil, ErrSnapshot
	}

	state.expiry = make(expiryHeap, 0, len(state.records))
	for _, row := range state.records {
		if row.generation > state.generation || row.revision > state.revision {
			return nil, ErrSnapshot
		}
		state.expiry = append(state.expiry, row)
	}
	for i, row := range state.expiry {
		row.heapIndex = i
	}
	heap.Init(&state.expiry)
	return &state, nil
}

func validStats(stats Stats) bool {
	return stats.Resolves >= 0 &&
		stats.Lookups >= 0 &&
		stats.Hits >= 0 &&
		stats.Misses >= 0 &&
		stats.Stale >= 0 &&
		stats.Expired >= 0 &&
		stats.Rejected >= 0 &&
		stats.Restores >= 0 &&
		stats.Scanned >= 0 &&
		stats.Entries >= 0
}

type snapshotDecoder struct {
	data []byte
	off  int
	err  bool
}

func (d *snapshotDecoder) remaining() int {
	if d.off > len(d.data) {
		return 0
	}
	return len(d.data) - d.off
}

func (d *snapshotDecoder) bytes(n int) []byte {
	if d.err || n < 0 || n > d.remaining() {
		d.err = true
		return nil
	}
	value := d.data[d.off : d.off+n]
	d.off += n
	return value
}

func (d *snapshotDecoder) u32() uint32 {
	value := d.bytes(4)
	if value == nil {
		return 0
	}
	return binary.BigEndian.Uint32(value)
}

func (d *snapshotDecoder) u64() uint64 {
	value := d.bytes(8)
	if value == nil {
		return 0
	}
	return binary.BigEndian.Uint64(value)
}

func (d *snapshotDecoder) i64() int64 {
	return int64(d.u64())
}

func (d *snapshotDecoder) intValue() int {
	value := d.i64()
	if d.err || value < 0 || uint64(value) > uint64(^uint(0)>>1) {
		d.err = true
		return 0
	}
	return int(value)
}

func (d *snapshotDecoder) stringValue() string {
	n := d.u32()
	if d.err || uint64(n) > uint64(d.remaining()) {
		d.err = true
		return ""
	}
	return string(d.bytes(int(n)))
}

func (d *snapshotDecoder) boolValue() bool {
	value := d.bytes(1)
	if value == nil {
		return false
	}
	if value[0] > 1 {
		d.err = true
		return false
	}
	return value[0] == 1
}

func (d *snapshotDecoder) statsValue() Stats {
	return Stats{
		Resolves: d.i64(),
		Lookups:  d.i64(),
		Hits:     d.i64(),
		Misses:   d.i64(),
		Stale:    d.i64(),
		Expired:  d.i64(),
		Rejected: d.i64(),
		Restores: d.i64(),
		Scanned:  d.intValue(),
		Entries:  d.intValue(),
		Revision: d.u64(),
	}
}

func (d *snapshotDecoder) resolveReceiptValue() ResolveReceipt {
	return ResolveReceipt{
		Name:             d.stringValue(),
		Address:          d.stringValue(),
		RecordGeneration: d.u64(),
		Entries:          d.intValue(),
		Scanned:          d.intValue(),
		Revision:         d.u64(),
	}
}

func (d *snapshotDecoder) lookupViewValue() LookupView {
	return LookupView{
		Name:             d.stringValue(),
		Address:          d.stringValue(),
		RecordGeneration: d.u64(),
		Hits:             d.intValue(),
		Found:            d.boolValue(),
	}
}

func (d *snapshotDecoder) expireReportValue() ExpireReport {
	return ExpireReport{
		Expired:   d.intValue(),
		Remaining: d.intValue(),
		Scanned:   d.intValue(),
		Revision:  d.u64(),
	}
}
