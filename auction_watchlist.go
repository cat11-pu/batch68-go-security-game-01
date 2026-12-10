package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"sync"
)

// Errors reported by the auction watchlist.
var (
	ErrWatchConfig      = errors.New("invalid watchlist config")
	ErrWatchArgument    = errors.New("invalid watchlist argument")
	ErrUnknownAuction   = errors.New("unknown auction")
	ErrDuplicateAuction = errors.New("auction already declared")
	ErrAuctionLimit     = errors.New("auction table full")
	ErrWatchLimit       = errors.New("watch table full")
	ErrDuplicateWatch   = errors.New("player already watches this auction")
	ErrNoWatch          = errors.New("player does not watch this auction")
	ErrAuctionClosed    = errors.New("auction already closed")
	ErrBidLow           = errors.New("bid does not beat the standing high")
	ErrClockBackwards   = errors.New("clock moved backwards")
	ErrWatchSnapshot    = errors.New("malformed watchlist snapshot")
	ErrWatchInvariant   = errors.New("watchlist invariant violated")
)

const (
	snapshotMagic   = "GSB-AUCTION-WATCHLIST-1"
	snapshotVersion = 1
)

// WatchConfig bounds one auction watchlist.
type WatchConfig struct {
	MaxAuctions int
	MaxWatches  int
	MaxScan     int
}

// AuctionSpec declares one auction.
type AuctionSpec struct {
	ID       string
	Seller   string
	Reserve  int64
	ClosesAt int64
}

// AuctionView reports the shape of one auction.
type AuctionView struct {
	ID         string
	Seller     string
	Reserve    int64
	High       int64
	HighBidder string
	Closed     bool
	Watchers   int
	Reminders  int
	Revision   uint64
}

// WatchView reports one player's watch on one auction.
type WatchView struct {
	Player     string
	Auction    string
	Threshold  int64
	WatchingAt int64
	Revision   uint64
}

// BidReport describes one accepted bid.
type BidReport struct {
	Auction  string
	Bidder   string
	Amount   int64
	High     int64
	Queued   int
	Scanned  int
	Revision uint64
}

// ReminderView reports one queued bid reminder.
type ReminderView struct {
	Seq       uint64
	Auction   string
	Player    string
	Amount    int64
	Threshold int64
	QueuedAt  int64
}

// CompactionReport describes one compaction pass.
type CompactionReport struct {
	Revision uint64
	Before   int
	After    int
	Dropped  int
}

// WatchSummary reports the shape of the watchlist.
type WatchSummary struct {
	Auctions  int
	Watches   int
	Reminders int
	Revision  uint64
}

// WatchStats counts the activity of one watchlist.
type WatchStats struct {
	Watched     int64
	Unwatched   int64
	Retuned     int64
	Bids        int64
	Queued      int64
	Taken       int64
	Closed      int64
	Rejected    int64
	Compactions int64
	Restores    int64
	Watches     int
	Reminders   int
	Scanned     int
}

// auctionRow is one declared auction.
type auctionRow struct {
	auction    string
	seller     string
	reserve    int64
	closesAt   int64
	high       int64
	highBidder string
	closed     bool
	bids       int
	revision   uint64
}

// watchRow is one player's watch on one auction.
type watchRow struct {
	player     string
	auction    string
	threshold  int64
	watchingAt int64
	revision   uint64
	orderSeq   uint64
}

// reminderRow is one queued bid reminder.
type reminderRow struct {
	seq       uint64
	auction   string
	player    string
	amount    int64
	threshold int64
	queuedAt  int64
}

// watchNode is one node in the per-auction threshold index.
type watchNode struct {
	row      *watchRow
	left     *watchNode
	right    *watchNode
	priority uint64
}

// watchIndex is a deterministic treap ordered by threshold and insertion order.
type watchIndex struct {
	root  *watchNode
	count int
	rng   uint64
}

// Watchlist tracks auction watches and the bid reminder index.
type Watchlist struct {
	cfg WatchConfig

	mu         sync.Mutex
	generation uint64
	nextSeq    uint64
	auctions   map[string]*auctionRow
	watches    map[string]map[string]*watchRow
	indexes    map[string]*watchIndex
	queues     map[string][]*reminderRow
	material   []string
	lastBid    BidReport
	lastFold   CompactionReport
	stats      WatchStats
}

type snapshotPayload struct {
	Magic      string                              `json:"magic"`
	Version    int                                 `json:"version"`
	Generation uint64                              `json:"generation"`
	NextSeq    uint64                              `json:"next_seq"`
	Material   []string                            `json:"material,omitempty"`
	LastBid    BidReport                           `json:"last_bid"`
	LastFold   CompactionReport                    `json:"last_fold"`
	Stats      WatchStats                          `json:"stats"`
	Auctions   map[string]snapshotAuction          `json:"auctions"`
	Watches    map[string]map[string]snapshotWatch `json:"watches"`
	Queues     map[string][]snapshotReminder       `json:"queues"`
}

type snapshotAuction struct {
	ID         string `json:"id"`
	Seller     string `json:"seller"`
	Reserve    int64  `json:"reserve"`
	ClosesAt   int64  `json:"closes_at"`
	High       int64  `json:"high"`
	HighBidder string `json:"high_bidder"`
	Closed     bool   `json:"closed"`
	Bids       int    `json:"bids"`
	Revision   uint64 `json:"revision"`
}

type snapshotWatch struct {
	Player     string `json:"player"`
	Auction    string `json:"auction"`
	Threshold  int64  `json:"threshold"`
	WatchingAt int64  `json:"watching_at"`
	Revision   uint64 `json:"revision"`
	OrderSeq   uint64 `json:"order_seq"`
}

type snapshotReminder struct {
	Seq       uint64 `json:"seq"`
	Auction   string `json:"auction"`
	Player    string `json:"player"`
	Amount    int64  `json:"amount"`
	Threshold int64  `json:"threshold"`
	QueuedAt  int64  `json:"queued_at"`
}

func snapshotAuctionFromRow(row *auctionRow) snapshotAuction {
	return snapshotAuction{
		ID:         row.auction,
		Seller:     row.seller,
		Reserve:    row.reserve,
		ClosesAt:   row.closesAt,
		High:       row.high,
		HighBidder: row.highBidder,
		Closed:     row.closed,
		Bids:       row.bids,
		Revision:   row.revision,
	}
}

func (snapshot snapshotAuction) toRow() *auctionRow {
	return &auctionRow{
		auction:    snapshot.ID,
		seller:     snapshot.Seller,
		reserve:    snapshot.Reserve,
		closesAt:   snapshot.ClosesAt,
		high:       snapshot.High,
		highBidder: snapshot.HighBidder,
		closed:     snapshot.Closed,
		bids:       snapshot.Bids,
		revision:   snapshot.Revision,
	}
}

func snapshotWatchFromRow(row *watchRow) snapshotWatch {
	return snapshotWatch{
		Player:     row.player,
		Auction:    row.auction,
		Threshold:  row.threshold,
		WatchingAt: row.watchingAt,
		Revision:   row.revision,
		OrderSeq:   row.orderSeq,
	}
}

func (snapshot snapshotWatch) toRow() *watchRow {
	return &watchRow{
		player:     snapshot.Player,
		auction:    snapshot.Auction,
		threshold:  snapshot.Threshold,
		watchingAt: snapshot.WatchingAt,
		revision:   snapshot.Revision,
		orderSeq:   snapshot.OrderSeq,
	}
}

func snapshotReminderFromRow(row *reminderRow) snapshotReminder {
	return snapshotReminder{
		Seq:       row.seq,
		Auction:   row.auction,
		Player:    row.player,
		Amount:    row.amount,
		Threshold: row.threshold,
		QueuedAt:  row.queuedAt,
	}
}

func (snapshot snapshotReminder) toRow() *reminderRow {
	return &reminderRow{
		seq:       snapshot.Seq,
		auction:   snapshot.Auction,
		player:    snapshot.Player,
		amount:    snapshot.Amount,
		threshold: snapshot.Threshold,
		queuedAt:  snapshot.QueuedAt,
	}
}

// NewWatchlist builds a usable, empty watchlist with the given bounds.
func NewWatchlist(cfg WatchConfig) *Watchlist {
	return &Watchlist{
		cfg:      cfg,
		auctions: make(map[string]*auctionRow),
		watches:  make(map[string]map[string]*watchRow),
		indexes:  make(map[string]*watchIndex),
		queues:   make(map[string][]*reminderRow),
	}
}

// Config returns the bounds the watchlist was built with.
func (w *Watchlist) Config() WatchConfig {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cfg
}

// Reconfigure replaces the bounds used by later operations.
func (w *Watchlist) Reconfigure(cfg WatchConfig) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !validConfig(cfg) {
		w.stats.Rejected++
		return ErrWatchConfig
	}
	w.cfg = cfg
	return nil
}

// RegisterAuction declares one auction.
func (w *Watchlist) RegisterAuction(spec AuctionSpec) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !validConfig(w.cfg) {
		return w.rejectLocked(ErrWatchConfig)
	}
	if spec.ID == "" || spec.Seller == "" || spec.Reserve < 0 || spec.ClosesAt <= 0 {
		return w.rejectLocked(ErrWatchArgument)
	}
	if _, exists := w.auctions[spec.ID]; exists {
		return w.rejectLocked(ErrDuplicateAuction)
	}
	if len(w.auctions) >= w.cfg.MaxAuctions {
		return w.rejectLocked(ErrAuctionLimit)
	}

	w.generation++
	row := &auctionRow{
		auction:  spec.ID,
		seller:   spec.Seller,
		reserve:  spec.Reserve,
		closesAt: spec.ClosesAt,
		revision: w.generation,
	}
	w.auctions[spec.ID] = row
	w.watches[spec.ID] = make(map[string]*watchRow)
	w.indexes[spec.ID] = newWatchIndex()
	w.queues[spec.ID] = make([]*reminderRow, 0)
	return nil
}

// CloseAuction closes one auction at or after its scheduled close.
func (w *Watchlist) CloseAuction(auction string, at int64) (AuctionView, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if auction == "" {
		return AuctionView{}, w.rejectLocked(ErrWatchArgument)
	}
	row, exists := w.auctions[auction]
	if !exists {
		return AuctionView{}, w.rejectLocked(ErrUnknownAuction)
	}
	if row.closed {
		return AuctionView{}, w.rejectLocked(ErrAuctionClosed)
	}
	if at < row.closesAt {
		return AuctionView{}, w.rejectLocked(ErrClockBackwards)
	}

	row.closed = true
	w.generation++
	row.revision = w.generation
	w.stats.Closed++
	return w.auctionViewLocked(row), nil
}

// AuctionInfo reports one auction.
func (w *Watchlist) AuctionInfo(auction string) (AuctionView, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	row, exists := w.auctions[auction]
	if !exists {
		return AuctionView{}, false
	}
	return w.auctionViewLocked(row), true
}

// Auctions lists the declared auctions in identifier order.
func (w *Watchlist) Auctions() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.auctionIDsLocked()
}

// Watch adds one player's watch on one auction.
func (w *Watchlist) Watch(player, auction string, threshold int64, at int64) (WatchView, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if player == "" || auction == "" || threshold < 0 {
		return WatchView{}, w.rejectLocked(ErrWatchArgument)
	}
	if !validConfig(w.cfg) {
		return WatchView{}, w.rejectLocked(ErrWatchConfig)
	}
	auctionRow, exists := w.auctions[auction]
	if !exists {
		return WatchView{}, w.rejectLocked(ErrUnknownAuction)
	}
	if auctionRow.closed {
		return WatchView{}, w.rejectLocked(ErrAuctionClosed)
	}

	watchMap := w.watches[auction]
	if _, exists := watchMap[player]; exists {
		return WatchView{}, w.rejectLocked(ErrDuplicateWatch)
	}
	if w.totalWatchesLocked() >= w.cfg.MaxWatches {
		return WatchView{}, w.rejectLocked(ErrWatchLimit)
	}

	w.generation++
	row := &watchRow{
		player:     player,
		auction:    auction,
		threshold:  threshold,
		watchingAt: at,
		revision:   w.generation,
		orderSeq:   w.generation,
	}
	watchMap[player] = row
	w.indexes[auction].insert(w.indexes[auction].newNode(row))
	w.stats.Watched++
	return watchView(row), nil
}

// Unwatch removes one player's watch and all of its pending reminders.
func (w *Watchlist) Unwatch(player, auction string) (WatchView, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if player == "" || auction == "" {
		return WatchView{}, w.rejectLocked(ErrWatchArgument)
	}
	if _, exists := w.auctions[auction]; !exists {
		return WatchView{}, w.rejectLocked(ErrUnknownAuction)
	}
	watchMap := w.watches[auction]
	row, exists := watchMap[player]
	if !exists {
		return WatchView{}, w.rejectLocked(ErrNoWatch)
	}

	removed := watchView(row)
	delete(watchMap, player)
	w.indexes[auction].remove(row)

	queue := w.queues[auction]
	remaining := make([]*reminderRow, 0, len(queue))
	for _, reminder := range queue {
		if reminder.player != player {
			remaining = append(remaining, reminder)
		}
	}
	w.queues[auction] = remaining

	w.generation++
	row.revision = w.generation
	removed.Revision = w.generation
	w.stats.Unwatched++
	return removed, nil
}

// Retune changes the bid threshold of one watch.
func (w *Watchlist) Retune(player, auction string, threshold int64) (WatchView, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if player == "" || auction == "" || threshold < 0 {
		return WatchView{}, w.rejectLocked(ErrWatchArgument)
	}
	if _, exists := w.auctions[auction]; !exists {
		return WatchView{}, w.rejectLocked(ErrUnknownAuction)
	}
	row, exists := w.watches[auction][player]
	if !exists {
		return WatchView{}, w.rejectLocked(ErrNoWatch)
	}

	if row.threshold == threshold {
		return watchView(row), nil
	}

	index := w.indexes[auction]
	index.remove(row)
	row.threshold = threshold
	w.generation++
	row.revision = w.generation
	index.insert(index.newNode(row))
	w.stats.Retuned++
	return watchView(row), nil
}

// WatchState reports one player's watch on one auction.
func (w *Watchlist) WatchState(player, auction string) (WatchView, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	row, exists := w.watches[auction][player]
	if !exists {
		return WatchView{}, false
	}
	return watchView(row), true
}

// WatchesOf lists every watch of one player in auction identifier order.
func (w *Watchlist) WatchesOf(player string) []WatchView {
	w.mu.Lock()
	defer w.mu.Unlock()

	views := make([]WatchView, 0)
	for _, auction := range w.auctionIDsLocked() {
		if row, exists := w.watches[auction][player]; exists {
			views = append(views, watchView(row))
		}
	}
	return views
}

// Watchers lists the watchers of one auction in threshold order.
func (w *Watchlist) Watchers(auction string) []WatchView {
	w.mu.Lock()
	defer w.mu.Unlock()

	index := w.indexes[auction]
	if index == nil {
		return []WatchView{}
	}
	return index.views()
}

// WatcherCount reports how many players watch one auction.
func (w *Watchlist) WatcherCount(auction string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.watches[auction])
}

// RecordBid records one accepted bid and queues reminders within the scan budget.
func (w *Watchlist) RecordBid(auction, bidder string, amount int64, at int64) (BidReport, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !validConfig(w.cfg) {
		return BidReport{}, w.rejectLocked(ErrWatchConfig)
	}
	if auction == "" || bidder == "" || amount <= 0 {
		return BidReport{}, w.rejectLocked(ErrWatchArgument)
	}
	row, exists := w.auctions[auction]
	if !exists {
		return BidReport{}, w.rejectLocked(ErrUnknownAuction)
	}
	if row.closed {
		return BidReport{}, w.rejectLocked(ErrAuctionClosed)
	}
	if amount <= row.high {
		return BidReport{}, w.rejectLocked(ErrBidLow)
	}

	w.generation++
	row.high = amount
	row.highBidder = bidder
	row.bids++
	row.revision = w.generation

	matched, scanned := w.indexes[auction].collectBelow(amount, w.cfg.MaxScan)
	queued := 0
	for _, watch := range matched {
		w.nextSeq++
		reminder := &reminderRow{
			seq:       w.nextSeq,
			auction:   auction,
			player:    watch.player,
			amount:    amount,
			threshold: watch.threshold,
			queuedAt:  at,
		}
		w.queues[auction] = append(w.queues[auction], reminder)
		queued++
	}

	report := BidReport{
		Auction:  auction,
		Bidder:   bidder,
		Amount:   amount,
		High:     amount,
		Queued:   queued,
		Scanned:  scanned,
		Revision: w.generation,
	}
	w.lastBid = report
	w.stats.Bids++
	w.stats.Queued += int64(queued)
	w.stats.Scanned = scanned
	return report, nil
}

// ReminderDigest lists the pending reminders of one auction without consuming them.
func (w *Watchlist) ReminderDigest(auction string, limit int) []ReminderView {
	w.mu.Lock()
	defer w.mu.Unlock()

	if limit <= 0 {
		return []ReminderView{}
	}
	queue := w.queues[auction]
	count := minInt(limit, len(queue))
	views := make([]ReminderView, count)
	for i := 0; i < count; i++ {
		views[i] = reminderView(queue[i])
	}
	return views
}

// TakeReminders consumes the oldest reminders of one auction.
func (w *Watchlist) TakeReminders(auction string, limit int) []ReminderView {
	w.mu.Lock()
	defer w.mu.Unlock()

	if limit <= 0 {
		return []ReminderView{}
	}
	queue := w.queues[auction]
	count := minInt(limit, len(queue))
	if count == 0 {
		return []ReminderView{}
	}

	taken := queue[:count]
	views := make([]ReminderView, count)
	for i, reminder := range taken {
		views[i] = reminderView(reminder)
		w.material = append(w.material, strconv.FormatUint(reminder.seq, 10))
		queue[i] = nil
	}
	w.queues[auction] = queue[count:]
	w.stats.Taken += int64(count)
	w.generation++
	return views
}

// ReminderCount reports how many reminders are pending for one auction.
func (w *Watchlist) ReminderCount(auction string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.queues[auction])
}

// HighBid reports the standing high bid of one auction.
func (w *Watchlist) HighBid(auction string) (int64, string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	row, exists := w.auctions[auction]
	if !exists {
		return 0, "", false
	}
	return row.high, row.highBidder, true
}

// BidCount reports how many bids one auction accepted.
func (w *Watchlist) BidCount(auction string) int {
	w.mu.Lock()
	defer w.mu.Unlock()

	row, exists := w.auctions[auction]
	if !exists {
		return 0
	}
	return row.bids
}

// LastBid reports the most recent accepted bid.
func (w *Watchlist) LastBid() BidReport {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.lastBid
}

// Compact folds consumed reminder material into the baseline.
func (w *Watchlist) Compact() (CompactionReport, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	before := len(w.material)
	w.material = nil
	if before > 0 {
		w.generation++
	}
	report := CompactionReport{
		Revision: w.generation,
		Before:   before,
		After:    0,
		Dropped:  before,
	}
	w.lastFold = report
	w.stats.Compactions++
	return report, nil
}

// LastCompaction reports the most recent compaction pass.
func (w *Watchlist) LastCompaction() CompactionReport {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.lastFold
}

// Summary reports the shape of the watchlist.
func (w *Watchlist) Summary() WatchSummary {
	w.mu.Lock()
	defer w.mu.Unlock()

	return WatchSummary{
		Auctions:  len(w.auctions),
		Watches:   w.totalWatchesLocked(),
		Reminders: w.totalRemindersLocked(),
		Revision:  w.generation,
	}
}

// Stats reports the counters of the watchlist.
func (w *Watchlist) Stats() WatchStats {
	w.mu.Lock()
	defer w.mu.Unlock()

	stats := w.stats
	stats.Watches = w.totalWatchesLocked()
	stats.Reminders = w.totalRemindersLocked()
	return stats
}

// Generation reports the current revision.
func (w *Watchlist) Generation() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.generation
}

// Validate checks the internal consistency of the watchlist.
func (w *Watchlist) Validate() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.validateLocked()
}

// Snapshot exports the watchlist as opaque bytes.
func (w *Watchlist) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	stats := w.stats
	stats.Watches = w.totalWatchesLocked()
	stats.Reminders = w.totalRemindersLocked()
	payload := snapshotPayload{
		Magic:      snapshotMagic,
		Version:    snapshotVersion,
		Generation: w.generation,
		NextSeq:    w.nextSeq,
		Material:   append([]string(nil), w.material...),
		LastBid:    w.lastBid,
		LastFold:   w.lastFold,
		Stats:      stats,
		Auctions:   make(map[string]snapshotAuction, len(w.auctions)),
		Watches:    make(map[string]map[string]snapshotWatch, len(w.watches)),
		Queues:     make(map[string][]snapshotReminder, len(w.queues)),
	}
	for auctionID, row := range w.auctions {
		payload.Auctions[auctionID] = snapshotAuctionFromRow(row)
	}
	for auctionID, watchMap := range w.watches {
		dtoMap := make(map[string]snapshotWatch, len(watchMap))
		for player, row := range watchMap {
			dtoMap[player] = snapshotWatchFromRow(row)
		}
		payload.Watches[auctionID] = dtoMap
	}
	for auctionID, queue := range w.queues {
		dtoQueue := make([]snapshotReminder, len(queue))
		for i, reminder := range queue {
			dtoQueue[i] = snapshotReminderFromRow(reminder)
		}
		payload.Queues[auctionID] = dtoQueue
	}
	data, err := json.Marshal(&payload)
	if err != nil {
		return nil, fmt.Errorf("%w: encode snapshot: %v", ErrWatchSnapshot, err)
	}
	return data, nil
}

// Restore replaces the whole watchlist with one exported earlier.
func (w *Watchlist) Restore(data []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if len(data) == 0 {
		return ErrWatchSnapshot
	}
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return fmt.Errorf("%w: decode snapshot: %v", ErrWatchSnapshot, err)
	}
	if payload.Magic != snapshotMagic || payload.Version != snapshotVersion ||
		payload.Auctions == nil || payload.Watches == nil || payload.Queues == nil {
		return ErrWatchSnapshot
	}

	auctions := make(map[string]*auctionRow, len(payload.Auctions))
	for auctionID, dto := range payload.Auctions {
		row := dto.toRow()
		if row.auction != auctionID {
			return fmt.Errorf("%w: auction row mismatch", ErrWatchSnapshot)
		}
		auctions[auctionID] = row
	}

	watches := make(map[string]map[string]*watchRow, len(payload.Watches))
	for auctionID, dtoMap := range payload.Watches {
		watchMap := make(map[string]*watchRow, len(dtoMap))
		for player, dto := range dtoMap {
			row := dto.toRow()
			if row.player != player || row.auction != auctionID {
				return fmt.Errorf("%w: watch row mismatch", ErrWatchSnapshot)
			}
			watchMap[player] = row
		}
		watches[auctionID] = watchMap
	}

	queues := make(map[string][]*reminderRow, len(payload.Queues))
	for auctionID, dtoQueue := range payload.Queues {
		queue := make([]*reminderRow, len(dtoQueue))
		for i, dto := range dtoQueue {
			queue[i] = dto.toRow()
		}
		queues[auctionID] = queue
	}

	indexes := make(map[string]*watchIndex, len(auctions))
	for auctionID := range auctions {
		watchMap := watches[auctionID]
		if watchMap == nil {
			return fmt.Errorf("%w: missing watch table for %q", ErrWatchSnapshot, auctionID)
		}
		if _, exists := queues[auctionID]; !exists {
			return fmt.Errorf("%w: missing reminder queue for %q", ErrWatchSnapshot, auctionID)
		}
		index := newWatchIndex()
		for _, watch := range watchMap {
			index.insert(index.newNode(watch))
		}
		indexes[auctionID] = index
	}
	for auctionID := range payload.Watches {
		if _, exists := auctions[auctionID]; !exists {
			return fmt.Errorf("%w: watch table for unknown auction", ErrWatchSnapshot)
		}
	}
	for auctionID := range payload.Queues {
		if _, exists := auctions[auctionID]; !exists {
			return fmt.Errorf("%w: queue for unknown auction", ErrWatchSnapshot)
		}
	}

	candidate := &Watchlist{
		cfg:        w.cfg,
		generation: payload.Generation,
		nextSeq:    payload.NextSeq,
		auctions:   auctions,
		watches:    watches,
		indexes:    indexes,
		queues:     queues,
		material:   payload.Material,
		lastBid:    payload.LastBid,
		lastFold:   payload.LastFold,
		stats:      payload.Stats,
	}
	if err := candidate.validateLocked(); err != nil {
		return fmt.Errorf("%w: invalid snapshot: %v", ErrWatchSnapshot, err)
	}

	w.generation = candidate.generation
	w.nextSeq = candidate.nextSeq
	w.auctions = candidate.auctions
	w.watches = candidate.watches
	w.indexes = candidate.indexes
	w.queues = candidate.queues
	w.material = candidate.material
	w.lastBid = candidate.lastBid
	w.lastFold = candidate.lastFold
	w.stats = candidate.stats
	w.stats.Restores++
	return nil
}

func validConfig(cfg WatchConfig) bool {
	return cfg.MaxAuctions > 0 && cfg.MaxWatches > 0 && cfg.MaxScan > 0
}

func (w *Watchlist) rejectLocked(err error) error {
	w.stats.Rejected++
	return err
}

func (w *Watchlist) auctionViewLocked(row *auctionRow) AuctionView {
	return AuctionView{
		ID:         row.auction,
		Seller:     row.seller,
		Reserve:    row.reserve,
		High:       row.high,
		HighBidder: row.highBidder,
		Closed:     row.closed,
		Watchers:   len(w.watches[row.auction]),
		Reminders:  len(w.queues[row.auction]),
		Revision:   row.revision,
	}
}

func (w *Watchlist) auctionIDsLocked() []string {
	ids := make([]string, 0, len(w.auctions))
	for id := range w.auctions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func (w *Watchlist) totalWatchesLocked() int {
	total := 0
	for _, watchMap := range w.watches {
		total += len(watchMap)
	}
	return total
}

func (w *Watchlist) totalRemindersLocked() int {
	total := 0
	for _, queue := range w.queues {
		total += len(queue)
	}
	return total
}

func watchView(row *watchRow) WatchView {
	return WatchView{
		Player:     row.player,
		Auction:    row.auction,
		Threshold:  row.threshold,
		WatchingAt: row.watchingAt,
		Revision:   row.revision,
	}
}

func reminderView(row *reminderRow) ReminderView {
	return ReminderView{
		Seq:       row.seq,
		Auction:   row.auction,
		Player:    row.player,
		Amount:    row.amount,
		Threshold: row.threshold,
		QueuedAt:  row.queuedAt,
	}
}

func minInt(left, right int) int {
	if left < right {
		return left
	}
	return right
}

func newWatchIndex() *watchIndex {
	return &watchIndex{rng: 0x9e3779b97f4a7c15}
}

func (index *watchIndex) newNode(row *watchRow) *watchNode {
	return &watchNode{row: row, priority: index.nextPriority()}
}

func (index *watchIndex) nextPriority() uint64 {
	state := index.rng
	state ^= state << 13
	state ^= state >> 7
	state ^= state << 17
	index.rng = state
	return state
}

func watchLess(left, right *watchRow) bool {
	if left.threshold != right.threshold {
		return left.threshold < right.threshold
	}
	if left.orderSeq != right.orderSeq {
		return left.orderSeq < right.orderSeq
	}
	return left.player < right.player
}

func (index *watchIndex) insert(node *watchNode) {
	index.root = insertWatchNode(index.root, node)
	index.count++
}

func insertWatchNode(root, node *watchNode) *watchNode {
	if root == nil {
		return node
	}
	if watchLess(node.row, root.row) {
		root.left = insertWatchNode(root.left, node)
		if root.left.priority > root.priority {
			return rotateRight(root)
		}
		return root
	}
	root.right = insertWatchNode(root.right, node)
	if root.right.priority > root.priority {
		return rotateLeft(root)
	}
	return root
}

func (index *watchIndex) remove(row *watchRow) {
	index.root = removeWatchNode(index.root, row)
	index.count--
}

func removeWatchNode(root *watchNode, target *watchRow) *watchNode {
	if root == nil {
		return nil
	}
	if watchLess(target, root.row) {
		root.left = removeWatchNode(root.left, target)
		return root
	}
	if watchLess(root.row, target) {
		root.right = removeWatchNode(root.right, target)
		return root
	}
	if root.left == nil {
		return root.right
	}
	if root.right == nil {
		return root.left
	}
	if root.left.priority > root.right.priority {
		root = rotateRight(root)
		root.right = removeWatchNode(root.right, target)
		return root
	}
	root = rotateLeft(root)
	root.left = removeWatchNode(root.left, target)
	return root
}

func rotateRight(root *watchNode) *watchNode {
	child := root.left
	root.left = child.right
	child.right = root
	return child
}

func rotateLeft(root *watchNode) *watchNode {
	child := root.right
	root.right = child.left
	child.left = root
	return child
}

func (index *watchIndex) views() []WatchView {
	views := make([]WatchView, 0, index.count)
	var traverse func(*watchNode)
	traverse = func(node *watchNode) {
		if node == nil {
			return
		}
		traverse(node.left)
		views = append(views, watchView(node.row))
		traverse(node.right)
	}
	traverse(index.root)
	return views
}

func (index *watchIndex) collectBelow(amount int64, budget int) ([]*watchRow, int) {
	if index == nil || index.root == nil || budget <= 0 {
		return nil, 0
	}
	matched := make([]*watchRow, 0, minInt(budget, index.count))
	stack := make([]*watchNode, 0, minInt(budget+1, index.count))
	scanned := 0
	current := index.root

	for scanned < budget && (current != nil || len(stack) > 0) {
		for current != nil {
			stack = append(stack, current)
			current = current.left
		}
		if len(stack) == 0 {
			break
		}
		node := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		scanned++
		current = node.right

		if node.row.threshold >= amount {
			break
		}
		matched = append(matched, node.row)
	}
	return matched, scanned
}

func (index *watchIndex) checkLocked(watchMap map[string]*watchRow) error {
	if index == nil {
		return errors.New("missing threshold index")
	}
	seen := 0
	var previous *watchRow
	var traverse func(*watchNode) error
	traverse = func(node *watchNode) error {
		if node == nil {
			return nil
		}
		if err := traverse(node.left); err != nil {
			return err
		}
		row := node.row
		if row == nil {
			return errors.New("nil index row")
		}
		if watchMap[row.player] != row {
			return fmt.Errorf("index row %q is not the table row", row.player)
		}
		if previous != nil && !watchLess(previous, row) {
			return errors.New("index is not sorted")
		}
		previous = row
		seen++
		return traverse(node.right)
	}
	if err := traverse(index.root); err != nil {
		return err
	}
	if seen != index.count || seen != len(watchMap) {
		return fmt.Errorf("index has %d rows, table has %d, traversal saw %d", index.count, len(watchMap), seen)
	}
	return nil
}

func (w *Watchlist) validateLocked() error {
	sequenceSeen := make(map[uint64]struct{})

	for _, auctionID := range w.auctionIDsLocked() {
		auction := w.auctions[auctionID]
		if auction == nil {
			return fmt.Errorf("%w: nil auction %q", ErrWatchInvariant, auctionID)
		}
		if auction.auction != auctionID {
			return fmt.Errorf("%w: auction key %q does not match row %q", ErrWatchInvariant, auctionID, auction.auction)
		}
		if auction.revision > w.generation {
			return fmt.Errorf("%w: auction %q revision ahead of generation", ErrWatchInvariant, auctionID)
		}
		if auction.bids < 0 || (auction.bids == 0 && (auction.high != 0 || auction.highBidder != "")) ||
			(auction.bids > 0 && (auction.high <= 0 || auction.highBidder == "")) {
			return fmt.Errorf("%w: auction %q high/bid count mismatch", ErrWatchInvariant, auctionID)
		}

		watchMap := w.watches[auctionID]
		if watchMap == nil {
			return fmt.Errorf("%w: missing watch table for %q", ErrWatchInvariant, auctionID)
		}
		if err := w.indexes[auctionID].checkLocked(watchMap); err != nil {
			return fmt.Errorf("%w: auction %q index: %v", ErrWatchInvariant, auctionID, err)
		}
		for player, row := range watchMap {
			if row == nil || row.player != player || row.auction != auctionID || row.orderSeq == 0 {
				return fmt.Errorf("%w: invalid watch row for %q/%q", ErrWatchInvariant, auctionID, player)
			}
			if row.revision > w.generation {
				return fmt.Errorf("%w: watch %q revision ahead of generation", ErrWatchInvariant, player)
			}
		}

		queue := w.queues[auctionID]
		if queue == nil {
			return fmt.Errorf("%w: missing reminder queue for %q", ErrWatchInvariant, auctionID)
		}
		var previousSeq uint64
		for _, reminder := range queue {
			if reminder == nil {
				return fmt.Errorf("%w: nil reminder in %q", ErrWatchInvariant, auctionID)
			}
			if reminder.auction != auctionID || reminder.seq == 0 || reminder.seq > w.nextSeq {
				return fmt.Errorf("%w: invalid reminder identity in %q", ErrWatchInvariant, auctionID)
			}
			if _, exists := sequenceSeen[reminder.seq]; exists {
				return fmt.Errorf("%w: duplicate reminder sequence %d", ErrWatchInvariant, reminder.seq)
			}
			sequenceSeen[reminder.seq] = struct{}{}
			if reminder.seq <= previousSeq {
				return fmt.Errorf("%w: reminder queue for %q is out of sequence", ErrWatchInvariant, auctionID)
			}
			previousSeq = reminder.seq
			if _, exists := watchMap[reminder.player]; !exists {
				return fmt.Errorf("%w: reminder %d for unwatched player %q", ErrWatchInvariant, reminder.seq, reminder.player)
			}
		}
	}

	for auctionID := range w.watches {
		if _, exists := w.auctions[auctionID]; !exists {
			return fmt.Errorf("%w: watch table for unknown auction %q", ErrWatchInvariant, auctionID)
		}
	}
	for auctionID := range w.indexes {
		if _, exists := w.auctions[auctionID]; !exists {
			return fmt.Errorf("%w: index for unknown auction %q", ErrWatchInvariant, auctionID)
		}
	}
	for auctionID := range w.queues {
		if _, exists := w.auctions[auctionID]; !exists {
			return fmt.Errorf("%w: queue for unknown auction %q", ErrWatchInvariant, auctionID)
		}
	}

	if w.lastBid.Auction != "" {
		auction, exists := w.auctions[w.lastBid.Auction]
		if !exists {
			return fmt.Errorf("%w: last bid references unknown auction", ErrWatchInvariant)
		}
		if auction.high != w.lastBid.High || auction.highBidder != w.lastBid.Bidder {
			return fmt.Errorf("%w: last bid does not match auction high", ErrWatchInvariant)
		}
		if w.lastBid.Revision > w.generation {
			return fmt.Errorf("%w: last bid revision ahead of generation", ErrWatchInvariant)
		}
	}
	if w.lastFold.Revision > w.generation {
		return fmt.Errorf("%w: last compaction revision ahead of generation", ErrWatchInvariant)
	}
	return nil
}
