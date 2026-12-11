package task

import (
	"container/heap"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"sync"
)

// ErrNotImplemented marks every operation whose behaviour still has to be
// supplied.
var ErrNotImplemented = errors.New("not implemented")

// Errors reported by the shard forecast ledger.
var (
	ErrConfig           = errors.New("invalid forecast config")
	ErrArgument         = errors.New("invalid forecast argument")
	ErrUnknownShard     = errors.New("unknown shard")
	ErrDuplicateShard   = errors.New("shard already registered")
	ErrShardLimit       = errors.New("shard table full")
	ErrUnknownBatch     = errors.New("unknown forecast batch")
	ErrDuplicateBatch   = errors.New("forecast batch already exists")
	ErrBatchLimit       = errors.New("forecast batch table full")
	ErrStaleBatch       = errors.New("forecast batch is not the current generation")
	ErrBatchSealed      = errors.New("forecast batch is already sealed")
	ErrDuplicateReserve = errors.New("shard already has a reservation in this batch")
	ErrUnknownReserve   = errors.New("unknown reservation")
	ErrOverCapacity     = errors.New("reservation exceeds the forecast capacity")
	ErrTickOrder        = errors.New("tick must move forward")
	ErrSnapshot         = errors.New("malformed forecast snapshot")
	ErrInvariant        = errors.New("forecast ledger invariant violated")
)

// Config bounds one shard forecast ledger.
type Config struct {
	MaxShards  int    // shards that may be registered
	MaxBatches int    // forecast batches that may be retained
	Headroom   int32  // capacity added on top of the observed peak
	HoldTicks  uint64 // ticks a reservation stays valid
	MaxScan    int    // index entries one operation may inspect
}

// ShardSpec declares one shard line. Ceiling is the hard capacity the shard
// instance can ever hold.
type ShardSpec struct {
	Shard   string
	Ceiling int32
}

// ShardView reports one shard, its observed peak and its current forecast.
type ShardView struct {
	Shard    string
	Ceiling  int32
	Peak     int32
	Forecast int32  // capacity forecast for this shard by the current batch
	Reserved int32  // live reservation of this shard in the current batch
	Deadline uint64 // deadline of that reservation, zero when there is none
}

// BatchView reports one forecast batch.
type BatchView struct {
	Batch      string
	Generation uint64
	Tick       uint64
	Shards     int
	Capacity   int64
	Reserved   int64
	Sealed     bool
	Current    bool
}

// ForecastReceipt is the outcome of one accepted forecast.
type ForecastReceipt struct {
	Batch      string
	Generation uint64
	Tick       uint64
	Shards     []string
	Capacity   int64
	Scanned    int
}

// Reservation is the capacity held for one shard by one batch.
type Reservation struct {
	Batch      string
	Shard      string
	Capacity   int32
	Generation uint64
	Deadline   uint64
}

// ReserveReceipt is the outcome of one accepted reservation.
type ReserveReceipt struct {
	Reservation Reservation
	Reserved    int32
	Forecast    int32
	Scanned     int
}

// ReleaseReceipt is the outcome of one accepted release.
type ReleaseReceipt struct {
	Batch    string
	Shard    string
	Capacity int32
	Reserved int32
	Scanned  int
}

// SealReport is the outcome of one accepted seal.
type SealReport struct {
	Batch    string
	Sealed   int
	Dropped  []string
	Reserved int64
	Scanned  int
}

// AdvanceReport is the outcome of one accepted clock advance.
type AdvanceReport struct {
	Tick     uint64
	Previous uint64
	Expired  int
	Released int32
	Scanned  int
}

// Summary reports the shape of the ledger.
type Summary struct {
	Shards          int
	Batches         int
	Reservations    int
	Capacity        int64
	Reserved        int64
	BatchGeneration uint64
	Revision        uint64
}

// Stats counts the activity of one ledger.
type Stats struct {
	Registered   int64
	Observes     int64
	Forecasts    int64
	Reserves     int64
	Releases     int64
	Seals        int64
	Rejected     int64
	Restores     int64
	Shards       int
	Reservations int
	Scanned      int // entries inspected by the most recent accepted operation
	Revision     uint64
}

type shardRow struct {
	spec  ShardSpec
	peak  int32
	index int
}

type reservationRow struct {
	batch      string
	shard      string
	capacity   int32
	generation uint64
	deadline   uint64
	token      uint64
}

type reservationHeap []*reservationRow

func (h reservationHeap) Len() int { return len(h) }

func (h reservationHeap) Less(i, j int) bool {
	if h[i].deadline != h[j].deadline {
		return h[i].deadline < h[j].deadline
	}
	return h[i].token < h[j].token
}

func (h reservationHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }

func (h *reservationHeap) Push(value any) {
	*h = append(*h, value.(*reservationRow))
}

func (h *reservationHeap) Pop() any {
	old := *h
	n := len(old)
	row := old[n-1]
	*h = old[:n-1]
	return row
}

type batchRow struct {
	batch         string
	generation    uint64
	tick          uint64
	headroom      int32
	shardCount    int
	capacities    []int32
	capacityTotal int64
	reservations  map[string]*reservationRow
	reservedTotal int64
	deadlines     reservationHeap
	sealed        bool
}

type snapshotShard struct {
	Shard   string `json:"shard"`
	Ceiling int32  `json:"ceiling"`
	Peak    int32  `json:"peak"`
}

type snapshotReservation struct {
	Batch      string `json:"batch"`
	Shard      string `json:"shard"`
	Capacity   int32  `json:"capacity"`
	Generation uint64 `json:"generation"`
	Deadline   uint64 `json:"deadline"`
	Token      uint64 `json:"token"`
}

type snapshotBatch struct {
	Batch         string                `json:"batch"`
	Generation    uint64                `json:"generation"`
	Tick          uint64                `json:"tick"`
	Headroom      int32                 `json:"headroom"`
	ShardCount    int                   `json:"shardCount"`
	Capacities    []int32               `json:"capacities"`
	CapacityTotal int64                 `json:"capacityTotal"`
	ReservedTotal int64                 `json:"reservedTotal"`
	Sealed        bool                  `json:"sealed"`
	Reservations  []snapshotReservation `json:"reservations"`
}

type snapshotFile struct {
	Version        int             `json:"version"`
	Config         Config          `json:"config"`
	Now            uint64          `json:"now"`
	Revision       uint64          `json:"revision"`
	BatchSeq       uint64          `json:"batchSeq"`
	ReservationSeq uint64          `json:"reservationSeq"`
	Current        string          `json:"current"`
	Shards         []snapshotShard `json:"shards"`
	Batches        []snapshotBatch `json:"batches"`
	Stats          Stats           `json:"stats"`
	LastForecast   ForecastReceipt `json:"lastForecast"`
	LastReserve    ReserveReceipt  `json:"lastReserve"`
	LastSeal       SealReport      `json:"lastSeal"`
}

const snapshotVersion = 1

// ShardForecaster arbitrates the shard peak table and the reservation ledger.
type ShardForecaster struct {
	cfg Config

	mu               sync.Mutex
	now              uint64
	revision         uint64
	batchSeq         uint64
	reservationSeq   uint64
	reservationCount int

	shardList    []*shardRow
	shards       map[string]*shardRow
	sortedShards []string

	batches map[string]*batchRow
	order   []string
	current string

	lastForecast ForecastReceipt
	lastReserve  ReserveReceipt
	lastSeal     SealReport
	stats        Stats
}

// NewShardForecaster builds a usable, empty ledger with the given bounds. The
// ledger starts at tick 1 with revision 0.
func NewShardForecaster(cfg Config) *ShardForecaster {
	return &ShardForecaster{
		cfg:     cfg,
		now:     1,
		shards:  make(map[string]*shardRow),
		batches: make(map[string]*batchRow),
	}
}

// Config returns the bounds the ledger was built with.
func (s *ShardForecaster) Config() Config {
	return s.cfg
}

func validConfig(cfg Config) bool {
	return cfg.MaxShards > 0 &&
		cfg.MaxBatches > 0 &&
		cfg.Headroom > 0 &&
		cfg.HoldTicks > 0 &&
		cfg.MaxScan > 0
}

func (s *ShardForecaster) reject(err error) error {
	s.stats.Rejected++
	return err
}

func (s *ShardForecaster) bumpRevision() {
	s.revision++
	s.stats.Revision = s.revision
}

func forecastCapacity(peak, headroom, ceiling int32) int32 {
	capacity := int64(peak) + int64(headroom)
	if capacity > int64(ceiling) {
		return ceiling
	}
	return int32(capacity)
}

func (s *ShardForecaster) shardViewLocked(row *shardRow) ShardView {
	view := ShardView{
		Shard:   row.spec.Shard,
		Ceiling: row.spec.Ceiling,
		Peak:    row.peak,
	}
	if batch := s.batches[s.current]; batch != nil {
		if row.index >= 0 && row.index < len(batch.capacities) {
			view.Forecast = batch.capacities[row.index]
		}
		if reservation := batch.reservations[row.spec.Shard]; reservation != nil {
			view.Reserved = reservation.capacity
			view.Deadline = reservation.deadline
		}
	}
	return view
}

// Configure replaces the bounds used by later operations.
func (s *ShardForecaster) Configure(cfg Config) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !validConfig(cfg) {
		return s.reject(ErrConfig)
	}
	if cfg.MaxShards < len(s.shardList) || cfg.MaxBatches < len(s.batches) {
		return s.reject(ErrConfig)
	}

	s.cfg = cfg
	return nil
}

// Generation reports the current revision.
func (s *ShardForecaster) Generation() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revision
}

// Now reports the current tick.
func (s *ShardForecaster) Now() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.now
}

type expiryResult struct {
	count    int
	released int64
}

func (s *ShardForecaster) expireBatchLocked(batch *batchRow, tick uint64) expiryResult {
	var result expiryResult
	for batch.deadlines.Len() > 0 && batch.deadlines[0].deadline <= tick {
		row := heap.Pop(&batch.deadlines).(*reservationRow)
		current := batch.reservations[row.shard]
		if current != row {
			continue
		}

		delete(batch.reservations, row.shard)
		batch.reservedTotal -= int64(row.capacity)
		s.reservationCount--
		result.count++
		result.released += int64(row.capacity)
	}
	return result
}

// Advance moves the logical clock to a later tick.
func (s *ShardForecaster) Advance(tick uint64) (AdvanceReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if tick == 0 {
		return AdvanceReport{}, s.reject(ErrArgument)
	}
	if tick <= s.now {
		return AdvanceReport{}, s.reject(ErrTickOrder)
	}

	previous := s.now
	s.now = tick

	var expired int
	var released int64
	for _, batchID := range s.order {
		batch := s.batches[batchID]
		if batch == nil {
			continue
		}
		result := s.expireBatchLocked(batch, tick)
		expired += result.count
		released += result.released
	}

	s.bumpRevision()
	report := AdvanceReport{
		Tick:     tick,
		Previous: previous,
		Expired:  expired,
		Released: int32(released),
		Scanned:  1,
	}
	s.stats.Scanned = report.Scanned
	return report, nil
}

// RegisterShard declares one shard line.
func (s *ShardForecaster) RegisterShard(spec ShardSpec) (ShardView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if spec.Shard == "" {
		return ShardView{}, s.reject(ErrArgument)
	}
	if spec.Ceiling <= 0 {
		return ShardView{}, s.reject(ErrArgument)
	}
	if _, exists := s.shards[spec.Shard]; exists {
		return ShardView{}, s.reject(ErrDuplicateShard)
	}
	if len(s.shardList) >= s.cfg.MaxShards {
		return ShardView{}, s.reject(ErrShardLimit)
	}

	row := &shardRow{spec: spec, index: len(s.shardList)}
	s.shardList = append(s.shardList, row)
	s.shards[spec.Shard] = row

	pos, found := slices.BinarySearch(s.sortedShards, spec.Shard)
	if !found {
		s.sortedShards = append(s.sortedShards, "")
		copy(s.sortedShards[pos+1:], s.sortedShards[pos:])
		s.sortedShards[pos] = spec.Shard
	}

	s.stats.Registered++
	s.bumpRevision()
	return s.shardViewLocked(row), nil
}

// Shard reports one registered shard.
func (s *ShardForecaster) Shard(shard string) (ShardView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.shards[shard]
	if !ok {
		return ShardView{}, false
	}
	return s.shardViewLocked(row), true
}

// Shards lists the registered shards in ascending identifier order.
func (s *ShardForecaster) Shards() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.sortedShards)
}

// Observe records one peak sample for a shard.
func (s *ShardForecaster) Observe(shard string, players int32) (ShardView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if shard == "" {
		return ShardView{}, s.reject(ErrArgument)
	}
	if players <= 0 {
		return ShardView{}, s.reject(ErrArgument)
	}
	row, ok := s.shards[shard]
	if !ok {
		return ShardView{}, s.reject(ErrUnknownShard)
	}

	if players > row.peak {
		row.peak = players
	}

	s.stats.Observes++
	s.bumpRevision()
	return s.shardViewLocked(row), nil
}

// Peak reports the observed peak of one shard.
func (s *ShardForecaster) Peak(shard string) int32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if row, ok := s.shards[shard]; ok {
		return row.peak
	}
	return 0
}

// Forecast starts one forecast batch and freezes its per-shard capacities.
func (s *ShardForecaster) Forecast(batch string) (ForecastReceipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if batch == "" {
		return ForecastReceipt{}, s.reject(ErrArgument)
	}
	if _, exists := s.batches[batch]; exists {
		return ForecastReceipt{}, s.reject(ErrDuplicateBatch)
	}
	if len(s.batches) >= s.cfg.MaxBatches {
		return ForecastReceipt{}, s.reject(ErrBatchLimit)
	}

	generation := s.batchSeq + 1
	capacities := make([]int32, len(s.shardList))
	var capacityTotal int64
	for _, row := range s.shardList {
		capacity := forecastCapacity(row.peak, s.cfg.Headroom, row.spec.Ceiling)
		capacities[row.index] = capacity
		capacityTotal += int64(capacity)
	}

	previousCurrent := s.current
	row := &batchRow{
		batch:         batch,
		generation:    generation,
		tick:          s.now,
		headroom:      s.cfg.Headroom,
		shardCount:    len(capacities),
		capacities:    capacities,
		capacityTotal: capacityTotal,
		reservations:  make(map[string]*reservationRow),
	}

	s.batches[batch] = row
	s.order = append(s.order, batch)
	if previousCurrent != "" {
		if previous := s.batches[previousCurrent]; previous != nil {
			previous.capacities = nil
		}
	}
	s.current = batch
	s.batchSeq = generation

	receipt := ForecastReceipt{
		Batch:      batch,
		Generation: generation,
		Tick:       s.now,
		Shards:     slices.Clone(s.sortedShards),
		Capacity:   capacityTotal,
		Scanned:    1,
	}
	s.lastForecast = receipt
	s.stats.Forecasts++
	s.stats.Scanned = receipt.Scanned
	s.bumpRevision()
	return receipt, nil
}

// Batch reports one retained forecast batch.
func (s *ShardForecaster) Batch(batch string) (BatchView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.batchViewLocked(batch)
}

// CurrentBatch reports the batch that accepts reservations.
func (s *ShardForecaster) CurrentBatch() (BatchView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current == "" {
		return BatchView{}, false
	}
	return s.batchViewLocked(s.current)
}

func (s *ShardForecaster) batchViewLocked(batch string) (BatchView, bool) {
	row, ok := s.batches[batch]
	if !ok {
		return BatchView{}, false
	}
	return BatchView{
		Batch:      row.batch,
		Generation: row.generation,
		Tick:       row.tick,
		Shards:     row.shardCount,
		Capacity:   row.capacityTotal,
		Reserved:   row.reservedTotal,
		Sealed:     row.sealed,
		Current:    row.batch == s.current,
	}, true
}

// Batches lists the retained batches in creation order.
func (s *ShardForecaster) Batches() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.order)
}

// BatchGeneration reports the generation of one forecast batch.
func (s *ShardForecaster) BatchGeneration(batch string) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if row, ok := s.batches[batch]; ok {
		return row.generation
	}
	return 0
}

// Reserve holds capacity for one shard inside the current generation batch.
func (s *ShardForecaster) Reserve(batch, shard string, capacity int32) (ReserveReceipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if batch == "" || shard == "" {
		return ReserveReceipt{}, s.reject(ErrArgument)
	}
	if capacity <= 0 {
		return ReserveReceipt{}, s.reject(ErrArgument)
	}
	batchRow, ok := s.batches[batch]
	if !ok {
		return ReserveReceipt{}, s.reject(ErrUnknownBatch)
	}
	if batchRow.sealed {
		return ReserveReceipt{}, s.reject(ErrBatchSealed)
	}
	if batch != s.current {
		return ReserveReceipt{}, s.reject(ErrStaleBatch)
	}
	shardRow, ok := s.shards[shard]
	if !ok {
		return ReserveReceipt{}, s.reject(ErrUnknownShard)
	}
	if _, exists := batchRow.reservations[shard]; exists {
		return ReserveReceipt{}, s.reject(ErrDuplicateReserve)
	}

	var forecast int32
	if shardRow.index < len(batchRow.capacities) {
		forecast = batchRow.capacities[shardRow.index]
	}
	if capacity > forecast {
		return ReserveReceipt{}, s.reject(ErrOverCapacity)
	}

	s.reservationSeq++
	reservation := &reservationRow{
		batch:      batch,
		shard:      shard,
		capacity:   capacity,
		generation: batchRow.generation,
		deadline:   s.now + uint64(s.cfg.HoldTicks),
		token:      s.reservationSeq,
	}
	batchRow.reservations[shard] = reservation
	batchRow.reservedTotal += int64(capacity)
	s.reservationCount++
	heap.Push(&batchRow.deadlines, reservation)

	view := Reservation{
		Batch:      batch,
		Shard:      shard,
		Capacity:   capacity,
		Generation: batchRow.generation,
		Deadline:   reservation.deadline,
	}
	receipt := ReserveReceipt{
		Reservation: view,
		Reserved:    capacity,
		Forecast:    forecast,
		Scanned:     1,
	}
	s.lastReserve = receipt
	s.stats.Reserves++
	s.stats.Scanned = receipt.Scanned
	s.bumpRevision()
	return receipt, nil
}

// Reservation reports the live reservation of one shard in one batch.
func (s *ShardForecaster) Reservation(batch, shard string) (Reservation, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	batchRow, ok := s.batches[batch]
	if !ok {
		return Reservation{}, false
	}
	row, ok := batchRow.reservations[shard]
	if !ok {
		return Reservation{}, false
	}
	return Reservation{
		Batch:      row.batch,
		Shard:      row.shard,
		Capacity:   row.capacity,
		Generation: row.generation,
		Deadline:   row.deadline,
	}, true
}

// Reservations lists, in ascending shard order, the live reservations in a batch.
func (s *ShardForecaster) Reservations(batch string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	batchRow, ok := s.batches[batch]
	if !ok {
		return nil
	}
	shards := make([]string, 0, len(batchRow.reservations))
	for shard := range batchRow.reservations {
		shards = append(shards, shard)
	}
	sort.Strings(shards)
	return shards
}

// Release drops one reservation and returns its capacity to the batch.
func (s *ShardForecaster) Release(batch, shard string) (ReleaseReceipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if batch == "" || shard == "" {
		return ReleaseReceipt{}, s.reject(ErrArgument)
	}
	batchRow, ok := s.batches[batch]
	if !ok {
		return ReleaseReceipt{}, s.reject(ErrUnknownBatch)
	}
	if batchRow.sealed {
		return ReleaseReceipt{}, s.reject(ErrBatchSealed)
	}
	reservation, ok := batchRow.reservations[shard]
	if !ok {
		return ReleaseReceipt{}, s.reject(ErrUnknownReserve)
	}

	delete(batchRow.reservations, shard)
	batchRow.reservedTotal -= int64(reservation.capacity)
	s.reservationCount--

	receipt := ReleaseReceipt{
		Batch:    batch,
		Shard:    shard,
		Capacity: reservation.capacity,
		Reserved: 0,
		Scanned:  1,
	}
	s.stats.Releases++
	s.stats.Scanned = receipt.Scanned
	s.bumpRevision()
	return receipt, nil
}

// Seal freezes the current batch and drops every earlier retained batch.
func (s *ShardForecaster) Seal(batch string) (SealReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if batch == "" {
		return SealReport{}, s.reject(ErrArgument)
	}
	batchRow, ok := s.batches[batch]
	if !ok {
		return SealReport{}, s.reject(ErrUnknownBatch)
	}
	if batchRow.sealed {
		return SealReport{}, s.reject(ErrBatchSealed)
	}
	if batch != s.current || batchRow.generation != s.batchSeq {
		return SealReport{}, s.reject(ErrStaleBatch)
	}

	s.expireBatchLocked(batchRow, s.now)

	pos := slices.Index(s.order, batch)
	if pos < 0 {
		return SealReport{}, s.reject(ErrInvariant)
	}
	dropped := make([]string, 0, pos)
	for _, earlier := range s.order[:pos] {
		dropped = append(dropped, earlier)
		if earlierRow := s.batches[earlier]; earlierRow != nil {
			s.reservationCount -= len(earlierRow.reservations)
			delete(s.batches, earlier)
		}
	}
	s.order = slices.Clone(s.order[pos:])

	batchRow.sealed = true
	report := SealReport{
		Batch:    batch,
		Sealed:   len(batchRow.reservations),
		Dropped:  dropped,
		Reserved: batchRow.reservedTotal,
		Scanned:  1,
	}
	s.lastSeal = report
	s.stats.Seals++
	s.stats.Scanned = report.Scanned
	s.bumpRevision()
	return report, nil
}

func (s *ShardForecaster) buildSnapshotLocked() snapshotFile {
	file := snapshotFile{
		Version:        snapshotVersion,
		Config:         s.cfg,
		Now:            s.now,
		Revision:       s.revision,
		BatchSeq:       s.batchSeq,
		ReservationSeq: s.reservationSeq,
		Current:        s.current,
		Stats:          s.stats,
		LastForecast:   s.lastForecast,
		LastReserve:    s.lastReserve,
		LastSeal:       s.lastSeal,
	}

	file.Shards = make([]snapshotShard, 0, len(s.shardList))
	for _, row := range s.shardList {
		file.Shards = append(file.Shards, snapshotShard{
			Shard:   row.spec.Shard,
			Ceiling: row.spec.Ceiling,
			Peak:    row.peak,
		})
	}

	file.Batches = make([]snapshotBatch, 0, len(s.order))
	for _, batchID := range s.order {
		batch := s.batches[batchID]
		if batch == nil {
			continue
		}
		item := snapshotBatch{
			Batch:         batch.batch,
			Generation:    batch.generation,
			Tick:          batch.tick,
			Headroom:      batch.headroom,
			ShardCount:    batch.shardCount,
			CapacityTotal: batch.capacityTotal,
			ReservedTotal: batch.reservedTotal,
			Sealed:        batch.sealed,
			Capacities:    slices.Clone(batch.capacities),
			Reservations:  make([]snapshotReservation, 0, len(batch.reservations)),
		}
		shardIDs := make([]string, 0, len(batch.reservations))
		for shardID := range batch.reservations {
			shardIDs = append(shardIDs, shardID)
		}
		sort.Strings(shardIDs)
		for _, shardID := range shardIDs {
			row := batch.reservations[shardID]
			item.Reservations = append(item.Reservations, snapshotReservation{
				Batch:      row.batch,
				Shard:      row.shard,
				Capacity:   row.capacity,
				Generation: row.generation,
				Deadline:   row.deadline,
				Token:      row.token,
			})
		}
		file.Batches = append(file.Batches, item)
	}
	return file
}

// Snapshot exports the ledger as opaque bytes.
func (s *ShardForecaster) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	data, err := json.Marshal(s.buildSnapshotLocked())
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSnapshot, err)
	}
	return data, nil
}

// Restore replaces the whole ledger with one exported earlier snapshot.
func (s *ShardForecaster) Restore(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	var file snapshotFile
	if err := json.Unmarshal(data, &file); err != nil || file.Version != snapshotVersion {
		s.stats.Rejected++
		return ErrSnapshot
	}
	if !validConfig(file.Config) || file.Now == 0 ||
		len(file.Shards) > file.Config.MaxShards ||
		len(file.Batches) > file.Config.MaxBatches {
		s.stats.Rejected++
		return ErrSnapshot
	}

	shardList := make([]*shardRow, 0, len(file.Shards))
	shards := make(map[string]*shardRow, len(file.Shards))
	sortedShards := make([]string, 0, len(file.Shards))
	for index, item := range file.Shards {
		if item.Shard == "" || item.Ceiling <= 0 || item.Peak < 0 {
			s.stats.Rejected++
			return ErrSnapshot
		}
		if _, exists := shards[item.Shard]; exists {
			s.stats.Rejected++
			return ErrSnapshot
		}
		row := &shardRow{
			spec:  ShardSpec{Shard: item.Shard, Ceiling: item.Ceiling},
			peak:  item.Peak,
			index: index,
		}
		shardList = append(shardList, row)
		shards[item.Shard] = row
		sortedShards = append(sortedShards, item.Shard)
	}
	sort.Strings(sortedShards)

	batches := make(map[string]*batchRow, len(file.Batches))
	order := make([]string, 0, len(file.Batches))
	reservationSeq := file.ReservationSeq
	reservationCount := 0
	for _, item := range file.Batches {
		if item.Batch == "" || item.Generation == 0 {
			s.stats.Rejected++
			return ErrSnapshot
		}
		if _, exists := batches[item.Batch]; exists {
			s.stats.Rejected++
			return ErrSnapshot
		}
		batch := &batchRow{
			batch:         item.Batch,
			generation:    item.Generation,
			tick:          item.Tick,
			headroom:      item.Headroom,
			shardCount:    item.ShardCount,
			capacityTotal: item.CapacityTotal,
			reservedTotal: item.ReservedTotal,
			sealed:        item.Sealed,
			capacities:    slices.Clone(item.Capacities),
			reservations:  make(map[string]*reservationRow, len(item.Reservations)),
		}
		if batch.capacities != nil && len(batch.capacities) != batch.shardCount {
			s.stats.Rejected++
			return ErrSnapshot
		}

		var reservedSum int64
		for _, reservation := range item.Reservations {
			shard := shards[reservation.Shard]
			if reservation.Batch != item.Batch || reservation.Shard == "" ||
				shard == nil || reservation.Capacity <= 0 ||
				reservation.Generation != item.Generation || reservation.Deadline == 0 {
				s.stats.Rejected++
				return ErrSnapshot
			}
			if batch.capacities != nil && shard.index < len(batch.capacities) &&
				reservation.Capacity > batch.capacities[shard.index] {
				s.stats.Rejected++
				return ErrSnapshot
			}
			token := reservation.Token
			if token == 0 {
				reservationSeq++
				token = reservationSeq
			} else if token > reservationSeq {
				reservationSeq = token
			}
			row := &reservationRow{
				batch:      reservation.Batch,
				shard:      reservation.Shard,
				capacity:   reservation.Capacity,
				generation: reservation.Generation,
				deadline:   reservation.Deadline,
				token:      token,
			}
			batch.reservations[reservation.Shard] = row
			heap.Push(&batch.deadlines, row)
			reservedSum += int64(row.capacity)
			reservationCount++
		}
		if reservedSum != batch.reservedTotal {
			s.stats.Rejected++
			return ErrSnapshot
		}

		batches[item.Batch] = batch
		order = append(order, item.Batch)
	}

	if file.Current != "" {
		if _, ok := batches[file.Current]; !ok {
			s.stats.Rejected++
			return ErrSnapshot
		}
	} else if len(order) != 0 {
		s.stats.Rejected++
		return ErrSnapshot
	}

	s.cfg = file.Config
	s.now = file.Now
	s.revision = file.Revision
	s.batchSeq = file.BatchSeq
	s.reservationSeq = reservationSeq
	s.reservationCount = reservationCount
	s.shardList = shardList
	s.shards = shards
	s.sortedShards = sortedShards
	s.batches = batches
	s.order = order
	s.current = file.Current
	s.stats = file.Stats
	s.stats.Restores++
	s.stats.Revision = s.revision
	s.lastForecast = file.LastForecast
	s.lastReserve = file.LastReserve
	s.lastSeal = file.LastSeal
	return nil
}

// Validate checks the internal consistency of the ledger.
func (s *ShardForecaster) Validate() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !validConfig(s.cfg) || s.now == 0 {
		return ErrInvariant
	}
	if len(s.shardList) != len(s.shards) {
		return ErrInvariant
	}

	wantShards := make([]string, 0, len(s.shardList))
	for index, row := range s.shardList {
		if row.index != index || s.shards[row.spec.Shard] != row {
			return ErrInvariant
		}
		wantShards = append(wantShards, row.spec.Shard)
	}
	sort.Strings(wantShards)
	if !slices.Equal(wantShards, s.sortedShards) {
		return ErrInvariant
	}

	if len(s.order) != len(s.batches) {
		return ErrInvariant
	}
	generations := make(map[uint64]struct{}, len(s.order))
	reservationCount := 0
	for _, batchID := range s.order {
		batch := s.batches[batchID]
		if batch == nil || batch.batch != batchID || batch.generation == 0 {
			return ErrInvariant
		}
		if _, exists := generations[batch.generation]; exists {
			return ErrInvariant
		}
		generations[batch.generation] = struct{}{}

		var reservedSum int64
		for shardID, reservation := range batch.reservations {
			shard := s.shards[shardID]
			if reservation.batch != batchID || reservation.shard != shardID ||
				reservation.generation != batch.generation || reservation.capacity <= 0 ||
				reservation.deadline == 0 || shard == nil {
				return ErrInvariant
			}
			if batch.capacities != nil && shard.index < len(batch.capacities) &&
				reservation.capacity > batch.capacities[shard.index] {
				return ErrInvariant
			}
			reservedSum += int64(reservation.capacity)
		}
		if reservedSum != batch.reservedTotal {
			return ErrInvariant
		}
		reservationCount += len(batch.reservations)
	}

	if reservationCount != s.reservationCount {
		return ErrInvariant
	}
	if s.current != "" {
		current := s.batches[s.current]
		if current == nil || current.generation != s.batchSeq {
			return ErrInvariant
		}
	} else if s.batchSeq != 0 {
		return ErrInvariant
	}
	return nil
}

// Summary reports the shape of the ledger.
func (s *ShardForecaster) Summary() Summary {
	s.mu.Lock()
	defer s.mu.Unlock()

	var capacity, reserved int64
	for _, batchID := range s.order {
		batch := s.batches[batchID]
		if batch == nil {
			continue
		}
		capacity += batch.capacityTotal
		reserved += batch.reservedTotal
	}
	return Summary{
		Shards:          len(s.shardList),
		Batches:         len(s.batches),
		Reservations:    s.reservationCount,
		Capacity:        capacity,
		Reserved:        reserved,
		BatchGeneration: s.batchSeq,
		Revision:        s.revision,
	}
}

// Stats reports the counters of the ledger.
func (s *ShardForecaster) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()

	stats := s.stats
	stats.Shards = len(s.shardList)
	stats.Reservations = s.reservationCount
	stats.Revision = s.revision
	return stats
}

// LastForecast reports the most recent accepted forecast.
func (s *ShardForecaster) LastForecast() ForecastReceipt {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastForecast
}

// LastReserve reports the most recent accepted reservation.
func (s *ShardForecaster) LastReserve() ReserveReceipt {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastReserve
}

// LastSeal reports the most recent accepted seal.
func (s *ShardForecaster) LastSeal() SealReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastSeal
}
