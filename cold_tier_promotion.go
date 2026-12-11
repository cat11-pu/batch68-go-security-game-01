package task

import (
	"bytes"
	"container/heap"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

// Tier labels reported by the block store.
const (
	TierHot  = "hot"
	TierCold = "cold"
)

// Errors reported by the cold/hot tier store.
var (
	ErrConfig        = errors.New("invalid cold tier config")
	ErrArgument      = errors.New("invalid cold tier argument")
	ErrFull          = errors.New("block budget exhausted")
	ErrHotFull       = errors.New("hot tier is full")
	ErrBlockExists   = errors.New("block already stored")
	ErrBlockNotFound = errors.New("block not stored")
	ErrStaleTier     = errors.New("stale tier generation")
	ErrAlreadyHot    = errors.New("block already lives in the hot tier")
	ErrHeatShort     = errors.New("block has not reached the promotion heat")
	ErrSnapshot      = errors.New("malformed cold tier snapshot")
	ErrInvariant     = errors.New("cold tier invariant violated")
)

// Config bounds one cold/hot tier store.
type Config struct {
	MaxBlocks     int // blocks the store may hold
	MaxHotBlocks  int // blocks the hot tier may hold
	HeatThreshold int // cold-tier accesses that make a block promotable
	EvictBatch    int // hot blocks one eviction pass may demote
	MaxScan       int // entries one operation may inspect
}

// BlockSpec is the content of one block to store.
type BlockSpec struct {
	ID      string
	Payload uint64
}

// WriteReceipt is the outcome of one accepted write. A fresh block starts in
// the hot tier.
type WriteReceipt struct {
	ID         string
	Tier       string
	Generation uint64
	Blocks     int
	Scanned    int
	Revision   uint64
}

// ReadView reports one block read at a tier generation.
type ReadView struct {
	ID         string
	Payload    uint64
	Tier       string
	Generation uint64
	Found      bool
}

// BlockView reports one stored block. Heat counts the accesses observed since
// the block last entered the cold tier. Revision is the generation at which the
// block last changed.
type BlockView struct {
	ID         string
	Tier       string
	Heat       int
	Generation uint64
	Revision   uint64
}

// AccessReceipt is the outcome of one recorded access.
type AccessReceipt struct {
	ID       string
	Heat     int
	Tier     string
	Hot      int
	Cold     int
	Scanned  int
	Revision uint64
}

// PromoteReceipt is the outcome of one accepted promotion.
type PromoteReceipt struct {
	ID       string
	From     string
	To       string
	Heat     int
	Hot      int
	Cold     int
	Scanned  int
	Revision uint64
}

// EvictReport describes one eviction pass over the hot tier.
type EvictReport struct {
	Evicted   int
	Remaining int
	Scanned   int
	Revision  uint64
}

// TierReport reports the shape of the two tiers at one tier generation.
type TierReport struct {
	TierGeneration uint64
	Hot            int
	Cold           int
	Blocks         int
	Revision       uint64
}

// Summary reports the shape of the store.
type Summary struct {
	Blocks         int
	Hot            int
	Cold           int
	Pending        int
	TierGeneration uint64
	Revision       uint64
}

// Stats counts the activity of one store.
type Stats struct {
	Writes     int64
	Reads      int64
	Accesses   int64
	Promotions int64
	Evictions  int64
	Rejected   int64
	Restores   int64
	Scanned    int
	Blocks     int
	Hot        int
	Cold       int
	Revision   uint64
}

// blockRow is one stored block.
type blockRow struct {
	payload    uint64
	tier       string
	heat       int
	generation uint64
	revision   uint64
	hotSeq     uint64
}

// hotEntry is one member of the hot-tier eviction index. The heap orders by
// heat first, then by the order in which the block entered the hot tier, and
// finally by identifier. The sequence number is stable across restores, so a
// caller mutating an enumerated slice cannot change the next eviction set.
type hotEntry struct {
	id   string
	heat int
	seq  uint64
}

// hotQueue is a binary min-heap of hot members. It keeps the member index up to
// date on every swap so removal is O(log n) instead of a full scan.
type hotQueue struct {
	entries []hotEntry
	index   map[string]int
}

func (q *hotQueue) Len() int { return len(q.entries) }

func (q *hotQueue) Less(i, j int) bool {
	a, b := q.entries[i], q.entries[j]
	if a.heat != b.heat {
		return a.heat < b.heat
	}
	if a.seq != b.seq {
		return a.seq < b.seq
	}
	return a.id < b.id
}

func (q *hotQueue) Swap(i, j int) {
	q.entries[i], q.entries[j] = q.entries[j], q.entries[i]
	q.index[q.entries[i].id] = i
	q.index[q.entries[j].id] = j
}

func (q *hotQueue) Push(x any) {
	entry := x.(hotEntry)
	q.entries = append(q.entries, entry)
	q.index[entry.id] = len(q.entries) - 1
}

func (q *hotQueue) Pop() any {
	n := len(q.entries)
	entry := q.entries[n-1]
	q.entries = q.entries[:n-1]
	delete(q.index, entry.id)
	return entry
}

// ColdTierPromotion arbitrates the block table and the tier placement index.
// The block table keeps one payload and one tier per block; the placement index
// keeps the hot members in promotion order, the cold members with their access
// heat, the tier generation and the eviction budget. Both subsystems share one
// block budget, one hot-tier budget, one heat threshold, one tier generation and
// one set of counters.
type ColdTierPromotion struct {
	cfg Config

	mu             sync.Mutex
	revision       uint64
	tierGeneration uint64
	blocks         map[string]*blockRow
	hot            hotQueue
	pending        map[string]struct{}
	nextHotSeq     uint64
	stats          Stats
	lastRead       ReadView
	lastAccess     AccessReceipt
	lastPromote    PromoteReceipt
	lastEvict      EvictReport
}

// NewColdTierPromotion builds an empty store. The first tier generation is one.
func NewColdTierPromotion(cfg Config) *ColdTierPromotion {
	return &ColdTierPromotion{
		cfg:            cfg,
		tierGeneration: 1,
		blocks:         make(map[string]*blockRow),
		hot:            hotQueue{index: make(map[string]int)},
		pending:        make(map[string]struct{}),
		nextHotSeq:     1,
	}
}

func validConfig(cfg Config) bool {
	return cfg.MaxBlocks > 0 &&
		cfg.MaxHotBlocks > 0 &&
		cfg.HeatThreshold > 0 &&
		cfg.EvictBatch > 0 &&
		cfg.MaxScan > 0
}

func (s *ColdTierPromotion) hotCount() int { return len(s.hot.entries) }

func (s *ColdTierPromotion) coldCount() int { return len(s.blocks) - len(s.hot.entries) }

func (s *ColdTierPromotion) reject() { s.stats.Rejected++ }

func (s *ColdTierPromotion) bumpRevision() uint64 {
	s.revision++
	return s.revision
}

func (s *ColdTierPromotion) setScanned(n int) int {
	if n < 1 {
		n = 1
	}
	if s.cfg.MaxScan > 0 && n > s.cfg.MaxScan {
		n = s.cfg.MaxScan
	}
	s.stats.Scanned = n
	return n
}

func (s *ColdTierPromotion) refreshGauges() {
	s.stats.Blocks = len(s.blocks)
	s.stats.Hot = s.hotCount()
	s.stats.Cold = s.coldCount()
	s.stats.Revision = s.revision
}

func (s *ColdTierPromotion) rebuildPending() {
	if s.pending == nil {
		s.pending = make(map[string]struct{})
	}
	for id := range s.pending {
		delete(s.pending, id)
	}
	for id, row := range s.blocks {
		if row.tier == TierCold && row.heat >= s.cfg.HeatThreshold {
			s.pending[id] = struct{}{}
		}
	}
}

// Config returns the bounds the store was built with.
func (s *ColdTierPromotion) Config() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive; the block and hot-tier budgets and the heat threshold may be
// tightened below current usage and keep the stored blocks and their heat.
func (s *ColdTierPromotion) Configure(cfg Config) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !validConfig(cfg) {
		s.reject()
		return ErrConfig
	}
	s.cfg = cfg
	s.rebuildPending()
	s.refreshGauges()
	return nil
}

// Generation reports the current revision.
func (s *ColdTierPromotion) Generation() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revision
}

// TierGeneration reports the generation of the current tier placement. It
// advances whenever a block changes tier.
func (s *ColdTierPromotion) TierGeneration() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tierGeneration
}

// Write stores one new block in the hot tier at the given tier generation. The
// generation must equal the current tier generation; a block that already
// exists and a hot tier that is already full are rejected.
func (s *ColdTierPromotion) Write(spec BlockSpec, tierGeneration uint64) (WriteReceipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if spec.ID == "" {
		s.reject()
		return WriteReceipt{}, ErrArgument
	}
	if tierGeneration != s.tierGeneration {
		s.reject()
		return WriteReceipt{}, ErrStaleTier
	}
	if _, exists := s.blocks[spec.ID]; exists {
		s.reject()
		return WriteReceipt{}, ErrBlockExists
	}
	if len(s.blocks) >= s.cfg.MaxBlocks {
		s.reject()
		return WriteReceipt{}, ErrFull
	}
	if s.hotCount() >= s.cfg.MaxHotBlocks {
		s.reject()
		return WriteReceipt{}, ErrHotFull
	}

	revision := s.bumpRevision()
	row := &blockRow{
		payload:    spec.Payload,
		tier:       TierHot,
		generation: s.tierGeneration,
		revision:   revision,
		hotSeq:     s.nextHotSeq,
	}
	s.nextHotSeq++
	s.blocks[spec.ID] = row
	heap.Push(&s.hot, hotEntry{id: spec.ID, heat: row.heat, seq: row.hotSeq})

	s.stats.Writes++
	scanned := s.setScanned(1)
	s.refreshGauges()
	return WriteReceipt{
		ID:         spec.ID,
		Tier:       TierHot,
		Generation: s.tierGeneration,
		Blocks:     len(s.blocks),
		Scanned:    scanned,
		Revision:   revision,
	}, nil
}

// Read reports one block at the given tier generation. A block is only readable
// from the tier that currently holds it, and a tier generation that is no longer
// current is rejected instead of being served from the other tier.
func (s *ColdTierPromotion) Read(id string, tierGeneration uint64) (ReadView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if id == "" {
		s.reject()
		return ReadView{}, ErrArgument
	}
	if tierGeneration != s.tierGeneration {
		s.reject()
		return ReadView{}, ErrStaleTier
	}
	row, ok := s.blocks[id]
	if !ok {
		s.reject()
		return ReadView{}, ErrBlockNotFound
	}

	view := ReadView{
		ID:         id,
		Payload:    row.payload,
		Tier:       row.tier,
		Generation: s.tierGeneration,
		Found:      true,
	}
	s.stats.Reads++
	s.setScanned(1)
	s.lastRead = view
	s.refreshGauges()
	return view, nil
}

// Access records one access of a block at the given tier generation. Accesses
// of a cold block accumulate heat; a block that reaches the heat threshold is
// pending and can be promoted by one more call.
func (s *ColdTierPromotion) Access(id string, tierGeneration uint64) (AccessReceipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if id == "" {
		s.reject()
		return AccessReceipt{}, ErrArgument
	}
	if tierGeneration != s.tierGeneration {
		s.reject()
		return AccessReceipt{}, ErrStaleTier
	}
	row, ok := s.blocks[id]
	if !ok {
		s.reject()
		return AccessReceipt{}, ErrBlockNotFound
	}

	if row.tier == TierCold {
		row.heat++
		if row.heat >= s.cfg.HeatThreshold {
			s.pending[id] = struct{}{}
		}
	}
	revision := s.bumpRevision()
	row.revision = revision

	s.stats.Accesses++
	scanned := s.setScanned(1)
	receipt := AccessReceipt{
		ID:       id,
		Heat:     row.heat,
		Tier:     row.tier,
		Hot:      s.hotCount(),
		Cold:     s.coldCount(),
		Scanned:  scanned,
		Revision: revision,
	}
	s.lastAccess = receipt
	s.refreshGauges()
	return receipt, nil
}

// Promote moves one cold block back into the hot tier. The block must have
// reached the heat threshold and the hot tier must still have room. A promoted
// block starts again with no heat.
func (s *ColdTierPromotion) Promote(id string, tierGeneration uint64) (PromoteReceipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if id == "" {
		s.reject()
		return PromoteReceipt{}, ErrArgument
	}
	if tierGeneration != s.tierGeneration {
		s.reject()
		return PromoteReceipt{}, ErrStaleTier
	}
	row, ok := s.blocks[id]
	if !ok {
		s.reject()
		return PromoteReceipt{}, ErrBlockNotFound
	}
	if row.tier == TierHot {
		s.reject()
		return PromoteReceipt{}, ErrAlreadyHot
	}
	if row.heat < s.cfg.HeatThreshold {
		s.reject()
		return PromoteReceipt{}, ErrHeatShort
	}
	if s.hotCount() >= s.cfg.MaxHotBlocks {
		s.reject()
		return PromoteReceipt{}, ErrHotFull
	}

	previousHeat := row.heat
	revision := s.bumpRevision()
	s.tierGeneration++
	row.tier = TierHot
	row.heat = 0
	row.generation = s.tierGeneration
	row.revision = revision
	row.hotSeq = s.nextHotSeq
	s.nextHotSeq++
	delete(s.pending, id)
	heap.Push(&s.hot, hotEntry{id: id, heat: row.heat, seq: row.hotSeq})

	s.stats.Promotions++
	scanned := s.setScanned(1)
	receipt := PromoteReceipt{
		ID:       id,
		From:     TierCold,
		To:       TierHot,
		Heat:     previousHeat,
		Hot:      s.hotCount(),
		Cold:     s.coldCount(),
		Scanned:  scanned,
		Revision: revision,
	}
	s.lastPromote = receipt
	s.refreshGauges()
	return receipt, nil
}

// Evict demotes at most the configured batch of the coldest hot blocks. Blocks
// with the lowest heat leave first; ties follow promotion order and then
// identifier order. The hot tier generation advances by one.
func (s *ColdTierPromotion) Evict(tierGeneration uint64) (EvictReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if tierGeneration != s.tierGeneration {
		s.reject()
		return EvictReport{}, ErrStaleTier
	}

	revision := s.bumpRevision()
	s.tierGeneration++

	limit := s.cfg.EvictBatch
	if s.cfg.MaxScan > 0 && limit > s.cfg.MaxScan {
		limit = s.cfg.MaxScan
	}
	if limit > s.hotCount() {
		limit = s.hotCount()
	}

	evicted := 0
	for evicted < limit {
		entry := heap.Pop(&s.hot).(hotEntry)
		row := s.blocks[entry.id]
		if row == nil {
			// The heap and block table are kept in lockstep; this can only be
			// observed after an invariant violation.
			continue
		}
		row.tier = TierCold
		row.heat = 0
		row.generation = s.tierGeneration
		row.revision = revision
		row.hotSeq = 0
		delete(s.pending, entry.id)
		evicted++
	}

	scanned := limit
	if scanned < 1 {
		scanned = 1
	}
	if s.cfg.MaxScan > 0 && scanned > s.cfg.MaxScan {
		scanned = s.cfg.MaxScan
	}
	s.stats.Evictions += int64(evicted)
	s.stats.Scanned = scanned
	report := EvictReport{
		Evicted:   evicted,
		Remaining: s.hotCount(),
		Scanned:   scanned,
		Revision:  revision,
	}
	s.lastEvict = report
	s.refreshGauges()
	return report, nil
}

// Delete removes one block from its tier.
func (s *ColdTierPromotion) Delete(id string, tierGeneration uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if id == "" {
		s.reject()
		return ErrArgument
	}
	if tierGeneration != s.tierGeneration {
		s.reject()
		return ErrStaleTier
	}
	row, ok := s.blocks[id]
	if !ok {
		s.reject()
		return ErrBlockNotFound
	}
	if row.tier == TierHot {
		if index, exists := s.hot.index[id]; exists {
			heap.Remove(&s.hot, index)
		}
	}
	delete(s.pending, id)
	delete(s.blocks, id)
	s.bumpRevision()
	s.setScanned(1)
	s.refreshGauges()
	return nil
}

// Block reports one stored block.
func (s *ColdTierPromotion) Block(id string) (BlockView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.blocks[id]
	if !ok {
		return BlockView{}, false
	}
	return BlockView{
		ID:         id,
		Tier:       row.tier,
		Heat:       row.heat,
		Generation: row.generation,
		Revision:   row.revision,
	}, true
}

func (s *ColdTierPromotion) sortedIDs(keep func(*blockRow) bool) []string {
	ids := make([]string, 0, len(s.blocks))
	for id, row := range s.blocks {
		if keep == nil || keep(row) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	if len(ids) == 0 {
		return nil
	}
	return ids
}

// Blocks lists every stored block identifier in ascending order.
func (s *ColdTierPromotion) Blocks() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sortedIDs(nil)
}

// HotBlocks lists the hot members in ascending identifier order. The returned
// slice is owned by the caller and must not share storage with the store.
func (s *ColdTierPromotion) HotBlocks() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sortedIDs(func(row *blockRow) bool { return row.tier == TierHot })
}

// ColdBlocks lists the cold members in ascending identifier order. The returned
// slice is owned by the caller and must not share storage with the store.
func (s *ColdTierPromotion) ColdBlocks() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sortedIDs(func(row *blockRow) bool { return row.tier == TierCold })
}

// HotCount reports how many blocks live in the hot tier.
func (s *ColdTierPromotion) HotCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hotCount()
}

// ColdCount reports how many blocks live in the cold tier.
func (s *ColdTierPromotion) ColdCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.coldCount()
}

// Heat reports the accumulated cold-tier heat of one block.
func (s *ColdTierPromotion) Heat(id string) (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.blocks[id]
	if !ok {
		return 0, false
	}
	return row.heat, true
}

// Pending reports how many cold blocks have already reached the heat threshold
// and therefore wait for promotion.
func (s *ColdTierPromotion) Pending() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.pending)
}

// Tier reports the shape of the two tiers.
func (s *ColdTierPromotion) Tier() TierReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	return TierReport{
		TierGeneration: s.tierGeneration,
		Hot:            s.hotCount(),
		Cold:           s.coldCount(),
		Blocks:         len(s.blocks),
		Revision:       s.revision,
	}
}

const snapshotVersion = 1

var snapshotMagic = [4]byte{'C', 'T', 'P', '1'}

type snapshotBlock struct {
	ID         string `json:"id"`
	Payload    uint64 `json:"payload"`
	Tier       string `json:"tier"`
	Heat       int    `json:"heat"`
	Generation uint64 `json:"generation"`
	Revision   uint64 `json:"revision"`
	HotSeq     uint64 `json:"hot_seq,omitempty"`
}

type snapshotPayload struct {
	Version        int             `json:"version"`
	Config         Config          `json:"config"`
	Revision       uint64          `json:"revision"`
	TierGeneration uint64          `json:"tier_generation"`
	NextHotSeq     uint64          `json:"next_hot_seq"`
	Blocks         []snapshotBlock `json:"blocks"`
	Stats          Stats           `json:"stats"`
	LastRead       ReadView        `json:"last_read"`
	LastAccess     AccessReceipt   `json:"last_access"`
	LastPromote    PromoteReceipt  `json:"last_promote"`
	LastEvict      EvictReport     `json:"last_evict"`
}

// Snapshot exports the store as opaque bytes.
func (s *ColdTierPromotion) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	blocks := make([]snapshotBlock, 0, len(s.blocks))
	for id, row := range s.blocks {
		blocks = append(blocks, snapshotBlock{
			ID:         id,
			Payload:    row.payload,
			Tier:       row.tier,
			Heat:       row.heat,
			Generation: row.generation,
			Revision:   row.revision,
			HotSeq:     row.hotSeq,
		})
	}
	sort.Slice(blocks, func(i, j int) bool { return blocks[i].ID < blocks[j].ID })

	payload := snapshotPayload{
		Version:        snapshotVersion,
		Config:         s.cfg,
		Revision:       s.revision,
		TierGeneration: s.tierGeneration,
		NextHotSeq:     s.nextHotSeq,
		Blocks:         blocks,
		Stats:          s.stats,
		LastRead:       s.lastRead,
		LastAccess:     s.lastAccess,
		LastPromote:    s.lastPromote,
		LastEvict:      s.lastEvict,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(body)
	out := make([]byte, len(snapshotMagic)+len(sum)+len(body))
	copy(out, snapshotMagic[:])
	copy(out[len(snapshotMagic):], sum[:])
	copy(out[len(snapshotMagic)+len(sum):], body)
	return out, nil
}

// Restore replaces the whole store with one exported earlier. The bounds, tier
// generation, per-block tier and heat, promotion order, counters and last
// receipts of the snapshot are restored together; a malformed payload is
// rejected atomically.
func (s *ColdTierPromotion) Restore(data []byte) error {
	headerLen := len(snapshotMagic) + sha256.Size
	if len(data) < headerLen || !bytes.Equal(data[:len(snapshotMagic)], snapshotMagic[:]) {
		return ErrSnapshot
	}
	body := data[headerLen:]
	sum := sha256.Sum256(body)
	if !bytes.Equal(sum[:], data[len(snapshotMagic):headerLen]) {
		return ErrSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return ErrSnapshot
	}
	if payload.Version != snapshotVersion || !validConfig(payload.Config) || payload.TierGeneration == 0 {
		return ErrSnapshot
	}
	if payload.NextHotSeq == 0 {
		return ErrSnapshot
	}

	blocks := make(map[string]*blockRow, len(payload.Blocks))
	pending := make(map[string]struct{})
	hot := hotQueue{index: make(map[string]int)}
	var maxHotSeq uint64
	for _, item := range payload.Blocks {
		if item.ID == "" || (item.Tier != TierHot && item.Tier != TierCold) || item.Heat < 0 {
			return ErrSnapshot
		}
		if _, exists := blocks[item.ID]; exists {
			return ErrSnapshot
		}
		if item.Generation == 0 || item.Generation > payload.TierGeneration {
			return ErrSnapshot
		}
		if item.Revision == 0 || item.Revision > payload.Revision {
			return ErrSnapshot
		}

		row := &blockRow{
			payload:    item.Payload,
			tier:       item.Tier,
			heat:       item.Heat,
			generation: item.Generation,
			revision:   item.Revision,
		}
		if item.Tier == TierHot {
			if item.HotSeq == 0 {
				return ErrSnapshot
			}
			row.hotSeq = item.HotSeq
			if item.HotSeq > maxHotSeq {
				maxHotSeq = item.HotSeq
			}
		} else if item.Heat >= payload.Config.HeatThreshold {
			pending[item.ID] = struct{}{}
		}
		blocks[item.ID] = row
	}
	if payload.NextHotSeq <= maxHotSeq {
		return ErrSnapshot
	}

	for id, row := range blocks {
		if row.tier != TierHot {
			continue
		}
		hot.entries = append(hot.entries, hotEntry{id: id, heat: row.heat, seq: row.hotSeq})
		hot.index[id] = len(hot.entries) - 1
	}
	heap.Init(&hot)

	stats := payload.Stats
	stats.Restores++

	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = payload.Config
	s.revision = payload.Revision
	s.tierGeneration = payload.TierGeneration
	s.blocks = blocks
	s.hot = hot
	s.pending = pending
	s.nextHotSeq = payload.NextHotSeq
	s.stats = stats
	s.lastRead = payload.LastRead
	s.lastAccess = payload.LastAccess
	s.lastPromote = payload.LastPromote
	s.lastEvict = payload.LastEvict
	s.refreshGauges()
	return nil
}

// Validate checks the internal consistency of the store.
func (s *ColdTierPromotion) Validate() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.validateLocked()
}

func (s *ColdTierPromotion) validateLocked() error {
	if !validConfig(s.cfg) {
		return fmt.Errorf("%w: invalid config", ErrInvariant)
	}
	if s.tierGeneration == 0 {
		return fmt.Errorf("%w: zero tier generation", ErrInvariant)
	}
	if s.nextHotSeq == 0 {
		return fmt.Errorf("%w: zero hot sequence", ErrInvariant)
	}

	if len(s.hot.entries) != len(s.hot.index) {
		return fmt.Errorf("%w: hot heap/index size mismatch", ErrInvariant)
	}
	for i := 1; i < len(s.hot.entries); i++ {
		parent := (i - 1) / 2
		if s.hot.Less(i, parent) {
			return fmt.Errorf("%w: hot heap ordering", ErrInvariant)
		}
	}

	seenHot := make(map[string]struct{}, len(s.hot.entries))
	var maxHotSeq uint64
	for i, entry := range s.hot.entries {
		if s.hot.index[entry.id] != i {
			return fmt.Errorf("%w: hot index for %q", ErrInvariant, entry.id)
		}
		if _, exists := seenHot[entry.id]; exists {
			return fmt.Errorf("%w: duplicate hot member %q", ErrInvariant, entry.id)
		}
		seenHot[entry.id] = struct{}{}
		row, exists := s.blocks[entry.id]
		if !exists || row.tier != TierHot {
			return fmt.Errorf("%w: hot member %q has no hot row", ErrInvariant, entry.id)
		}
		if row.heat != entry.heat || row.hotSeq != entry.seq {
			return fmt.Errorf("%w: hot index disagrees for %q", ErrInvariant, entry.id)
		}
		if entry.seq > maxHotSeq {
			maxHotSeq = entry.seq
		}
	}
	if s.nextHotSeq <= maxHotSeq {
		return fmt.Errorf("%w: hot sequence exhausted", ErrInvariant)
	}

	expectedPending := 0
	for id, row := range s.blocks {
		if id == "" {
			return fmt.Errorf("%w: empty block identifier", ErrInvariant)
		}
		if row.generation == 0 || row.generation > s.tierGeneration {
			return fmt.Errorf("%w: block %q generation", ErrInvariant, id)
		}
		if row.revision == 0 || row.revision > s.revision {
			return fmt.Errorf("%w: block %q revision", ErrInvariant, id)
		}
		switch row.tier {
		case TierHot:
			if _, exists := seenHot[id]; !exists {
				return fmt.Errorf("%w: hot row %q missing from index", ErrInvariant, id)
			}
			if row.hotSeq == 0 {
				return fmt.Errorf("%w: hot row %q has no sequence", ErrInvariant, id)
			}
			if _, exists := s.pending[id]; exists {
				return fmt.Errorf("%w: hot block %q is pending", ErrInvariant, id)
			}
		case TierCold:
			if _, exists := seenHot[id]; exists {
				return fmt.Errorf("%w: cold block %q also in hot index", ErrInvariant, id)
			}
			if row.hotSeq != 0 {
				return fmt.Errorf("%w: cold block %q keeps a hot sequence", ErrInvariant, id)
			}
			_, pending := s.pending[id]
			if row.heat >= s.cfg.HeatThreshold {
				if !pending {
					return fmt.Errorf("%w: block %q should be pending", ErrInvariant, id)
				}
				expectedPending++
			} else if pending {
				return fmt.Errorf("%w: block %q should not be pending", ErrInvariant, id)
			}
		default:
			return fmt.Errorf("%w: block %q has unknown tier", ErrInvariant, id)
		}
	}
	if len(s.pending) != expectedPending {
		return fmt.Errorf("%w: pending set contains unknown members", ErrInvariant)
	}
	if s.stats.Blocks != len(s.blocks) || s.stats.Hot != s.hotCount() || s.stats.Cold != s.coldCount() || s.stats.Revision != s.revision {
		return fmt.Errorf("%w: gauges out of date", ErrInvariant)
	}
	return nil
}

// Summary reports the shape of the store.
func (s *ColdTierPromotion) Summary() Summary {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Summary{
		Blocks:         len(s.blocks),
		Hot:            s.hotCount(),
		Cold:           s.coldCount(),
		Pending:        len(s.pending),
		TierGeneration: s.tierGeneration,
		Revision:       s.revision,
	}
}

// Stats reports the counters of the store.
func (s *ColdTierPromotion) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.stats
	out.Blocks = len(s.blocks)
	out.Hot = s.hotCount()
	out.Cold = s.coldCount()
	out.Revision = s.revision
	return out
}

// LastRead reports the most recent read attempt.
func (s *ColdTierPromotion) LastRead() ReadView {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastRead
}

// LastAccess reports the most recent recorded access.
func (s *ColdTierPromotion) LastAccess() AccessReceipt {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastAccess
}

// LastPromote reports the most recent accepted promotion.
func (s *ColdTierPromotion) LastPromote() PromoteReceipt {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastPromote
}

// LastEvict reports the most recent eviction pass.
func (s *ColdTierPromotion) LastEvict() EvictReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastEvict
}
