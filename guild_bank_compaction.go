package task

import (
	"bytes"
	"encoding/binary"
	"encoding/gob"
	"errors"
	"hash/crc32"
	"io"
	"sort"
	"sync"
)

// Errors reported by the guild bank.
var (
	ErrInvalidConfig       = errors.New("invalid bank config")
	ErrInvalidRequest      = errors.New("invalid bank request")
	ErrItemLimit           = errors.New("item kind limit reached")
	ErrStockShortfall      = errors.New("insufficient available stock")
	ErrReservationExists   = errors.New("reservation already registered")
	ErrReservationLimit    = errors.New("reservation table full")
	ErrReservationMissing  = errors.New("reservation not found")
	ErrReservationExceeded = errors.New("quantity exceeds reservation")
	ErrBadSnapshot         = errors.New("malformed bank snapshot")
	ErrInvariant           = errors.New("ledger invariant violated")
)

// BankConfig bounds one guild bank instance.
type BankConfig struct {
	MaxItems        int
	MaxReservations int
	MaxLedgerScan   int
}

// ItemBalance is the observable balance of one item.
type ItemBalance struct {
	Item         string
	Total        int64
	Reserved     int64
	Available    int64
	Reservations int
	Revision     uint64
}

// HoldingView reports what one member has taken out of the bank.
type HoldingView struct {
	Member string
	Item   string
	Amount int64
}

// TransferView reports one movement between member holdings.
type TransferView struct {
	From   string
	To     string
	Item   string
	Amount int64
}

// ReserveRequest asks to freeze part of the available stock.
type ReserveRequest struct {
	ID       string
	Member   string
	Item     string
	Quantity int64
}

// Reservation is the handle returned for one registered reservation.
type Reservation struct {
	ID        string
	Member    string
	Item      string
	Quantity  int64
	Remaining int64
	Revision  uint64
}

// BankStats counts the activity of one guild bank.
type BankStats struct {
	Deposited   int64
	Withdrawn   int64
	Settled     int64
	Cancelled   int64
	ReservedIn  int64
	Reserved    int64
	Rejected    int64
	Entries     int
	Segments    int
	Live        int
	Compacted   int
	Compactions int
	Scanned     int
	Restores    int
}

// LedgerSummary reports the shape of the live ledger.
type LedgerSummary struct {
	Entries    int
	Segments   int
	Generation uint64
}

// CompactionReport describes one compaction pass.
type CompactionReport struct {
	Generation uint64
	Before     int
	After      int
	Dropped    int
}

// ledgerNote is one internal ledger line.
type ledgerNote struct {
	revision uint64
	kind     string
	member   string
	item     string
	quantity int64
	live     bool
}

// reservationRow is one internal reservation line.
type reservationRow struct {
	record Reservation
	ended  bool
}

// GuildBank arbitrates guild stock, member holdings and reservations.
type GuildBank struct {
	cfg BankConfig

	mu                sync.Mutex
	generation        uint64
	totals            map[string]int64
	reserved          map[string]int64
	holdings          map[string]map[string]int64
	reservations      map[string]reservationRow
	reservationCounts map[string]int
	liveReservations  int
	baselineEntries   int
	notes             []ledgerNote
	segments          int
	lastCompact       CompactionReport
	stats             BankStats
}

const (
	snapshotMagic   = "GSB1"
	snapshotVersion = byte(1)
	snapshotHeader  = 9
	maxInt64        = int64(^uint64(0) >> 1)
)

type snapshotReservationRow struct {
	Record Reservation
	Ended  bool
}

type snapshotNote struct {
	Revision uint64
	Kind     string
	Member   string
	Item     string
	Quantity int64
	Live     bool
}

type bankSnapshot struct {
	Config          BankConfig
	Generation      uint64
	Totals          map[string]int64
	Reserved        map[string]int64
	Holdings        map[string]map[string]int64
	Reservations    map[string]snapshotReservationRow
	BaselineEntries int
	Notes           []snapshotNote
	Segments        int
	LastCompact     CompactionReport
	Stats           BankStats
}

// NewGuildBank builds a usable, empty guild bank with the given bounds.
func NewGuildBank(cfg BankConfig) *GuildBank {
	return &GuildBank{
		cfg:               cfg,
		totals:            make(map[string]int64),
		reserved:          make(map[string]int64),
		holdings:          make(map[string]map[string]int64),
		reservations:      make(map[string]reservationRow),
		reservationCounts: make(map[string]int),
	}
}

// Config returns the bounds the bank was built with.
func (b *GuildBank) Config() BankConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

// Reconfigure replaces the bounds used by later operations.
func (b *GuildBank) Reconfigure(cfg BankConfig) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !validConfig(cfg) {
		return ErrInvalidConfig
	}
	b.cfg = cfg
	return nil
}

// Deposit adds stock to the guild bank.
func (b *GuildBank) Deposit(member, item string, qty int64) (ItemBalance, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if member == "" || item == "" || qty <= 0 {
		b.stats.Rejected++
		return ItemBalance{}, ErrInvalidRequest
	}
	current, exists := b.totals[item]
	if !exists && len(b.totals) >= b.cfg.MaxItems {
		b.stats.Rejected++
		return ItemBalance{}, ErrItemLimit
	}
	if qty > maxInt64-current {
		b.stats.Rejected++
		return ItemBalance{}, ErrInvalidRequest
	}
	b.generation++
	b.totals[item] = current + qty
	b.appendNote("deposit", member, item, qty, true)
	b.stats.Deposited += qty
	return b.balanceLocked(item), nil
}

// Withdraw takes available stock out of the bank into a member holding.
func (b *GuildBank) Withdraw(member, item string, qty int64) (ItemBalance, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if member == "" || item == "" || qty <= 0 {
		b.stats.Rejected++
		return ItemBalance{}, ErrInvalidRequest
	}
	available := b.totals[item] - b.reserved[item]
	if qty > available {
		b.stats.Rejected++
		return ItemBalance{}, ErrStockShortfall
	}
	b.generation++
	b.totals[item] -= qty
	b.addHoldingLocked(member, item, qty)
	b.appendNote("withdraw", member, item, qty, true)
	b.stats.Withdrawn += qty
	return b.balanceLocked(item), nil
}

// Transfer moves stock between two member holdings.
func (b *GuildBank) Transfer(from, to, item string, qty int64) (TransferView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if from == "" || to == "" || item == "" || qty <= 0 || from == to {
		b.stats.Rejected++
		return TransferView{}, ErrInvalidRequest
	}
	held := b.holdings[from][item]
	if held < qty {
		b.stats.Rejected++
		return TransferView{}, ErrStockShortfall
	}
	b.generation++
	b.removeHoldingLocked(from, item, qty)
	b.addHoldingLocked(to, item, qty)
	b.appendNote("transfer", from, item, qty, true)
	return TransferView{From: from, To: to, Item: item, Amount: qty}, nil
}

// Balance reports the observable balance of one item.
func (b *GuildBank) Balance(item string) ItemBalance {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.balanceLocked(item)
}

// MemberHolding reports what one member has taken out of the bank.
func (b *GuildBank) MemberHolding(member, item string) (HoldingView, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	items, ok := b.holdings[member]
	if !ok {
		return HoldingView{Member: member, Item: item}, false
	}
	amount, ok := items[item]
	if !ok || amount <= 0 {
		return HoldingView{Member: member, Item: item}, false
	}
	return HoldingView{Member: member, Item: item, Amount: amount}, true
}

// ItemNames lists the items the bank knows about.
func (b *GuildBank) ItemNames() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	names := make([]string, 0, len(b.totals))
	for item := range b.totals {
		names = append(names, item)
	}
	sort.Strings(names)
	return names
}

// Reserve freezes part of the available stock without moving it.
func (b *GuildBank) Reserve(req ReserveRequest) (Reservation, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if req.ID == "" || req.Member == "" || req.Item == "" || req.Quantity <= 0 {
		b.stats.Rejected++
		return Reservation{}, ErrInvalidRequest
	}
	if _, exists := b.reservations[req.ID]; exists {
		b.stats.Rejected++
		return Reservation{}, ErrReservationExists
	}
	if b.liveReservations >= b.cfg.MaxReservations {
		b.stats.Rejected++
		return Reservation{}, ErrReservationLimit
	}
	available := b.totals[req.Item] - b.reserved[req.Item]
	if req.Quantity > available {
		b.stats.Rejected++
		return Reservation{}, ErrStockShortfall
	}
	b.generation++
	record := Reservation{
		ID:        req.ID,
		Member:    req.Member,
		Item:      req.Item,
		Quantity:  req.Quantity,
		Remaining: req.Quantity,
		Revision:  b.generation,
	}
	b.reservations[req.ID] = reservationRow{record: record}
	b.liveReservations++
	b.reservationCounts[req.Item]++
	b.reserved[req.Item] += req.Quantity
	b.appendNote("reserve", req.Member, req.Item, req.Quantity, true)
	b.stats.ReservedIn += req.Quantity
	b.stats.Reserved += req.Quantity
	b.stats.Live++
	return record, nil
}

// SettleReservation delivers reserved stock into the member holding.
func (b *GuildBank) SettleReservation(id string, qty int64) (ItemBalance, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if id == "" || qty <= 0 {
		b.stats.Rejected++
		return ItemBalance{}, ErrInvalidRequest
	}
	row, ok := b.reservations[id]
	if !ok || row.ended {
		b.stats.Rejected++
		return ItemBalance{}, ErrReservationMissing
	}
	if qty > row.record.Remaining {
		b.stats.Rejected++
		return ItemBalance{}, ErrReservationExceeded
	}
	b.generation++
	item := row.record.Item
	b.totals[item] -= qty
	b.reserved[item] -= qty
	if b.reserved[item] == 0 {
		delete(b.reserved, item)
	}
	b.addHoldingLocked(row.record.Member, item, qty)
	row.record.Remaining -= qty
	row.record.Revision = b.generation
	if row.record.Remaining == 0 {
		row.ended = true
		b.liveReservations--
		b.decrementReservationCount(item)
		b.stats.Live--
	}
	b.reservations[id] = row
	b.appendNote("settle", row.record.Member, item, qty, true)
	b.stats.Settled += qty
	b.stats.Reserved -= qty
	return b.balanceLocked(item), nil
}

// CancelReservation returns the unclaimed part of a reservation to the bank.
func (b *GuildBank) CancelReservation(id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if id == "" {
		b.stats.Rejected++
		return ErrInvalidRequest
	}
	row, ok := b.reservations[id]
	if !ok || row.ended {
		b.stats.Rejected++
		return ErrReservationMissing
	}
	remaining := row.record.Remaining
	b.generation++
	item := row.record.Item
	b.reserved[item] -= remaining
	if b.reserved[item] == 0 {
		delete(b.reserved, item)
	}
	row.ended = true
	row.record.Remaining = 0
	row.record.Revision = b.generation
	b.reservations[id] = row
	b.liveReservations--
	b.decrementReservationCount(item)
	b.stats.Live--
	b.stats.Reserved -= remaining
	b.stats.Cancelled += remaining
	b.appendNote("cancel", row.record.Member, item, remaining, true)
	return nil
}

// LookupReservation returns the live reservation with the given identifier.
func (b *GuildBank) LookupReservation(id string) (Reservation, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	row, ok := b.reservations[id]
	if !ok || row.ended {
		return Reservation{}, false
	}
	return row.record, true
}

// ReservationCount reports how many live reservations exist for one item.
func (b *GuildBank) ReservationCount(item string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.reservationCounts[item]
}

// Compact folds settled and cancelled ledger lines into live balances.
func (b *GuildBank) Compact() (CompactionReport, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	before := b.baselineEntries + len(b.notes)
	b.generation++
	b.notes = nil
	b.baselineEntries = len(b.totals)
	if b.baselineEntries == 0 {
		b.segments = 0
	} else {
		b.segments = 1
	}
	after := b.baselineEntries
	dropped := before - after
	if dropped < 0 {
		dropped = 0
	}
	report := CompactionReport{
		Generation: b.generation,
		Before:     before,
		After:      after,
		Dropped:    dropped,
	}
	b.lastCompact = report
	b.stats.Entries = after
	b.stats.Segments = b.segments
	b.stats.Compactions++
	b.stats.Compacted += dropped
	b.observeScanLocked(before)
	return report, nil
}

// LastCompaction reports the most recent compaction pass.
func (b *GuildBank) LastCompaction() CompactionReport {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lastCompact
}

// LedgerSummary reports the shape of the live ledger.
func (b *GuildBank) LedgerSummary() LedgerSummary {
	b.mu.Lock()
	defer b.mu.Unlock()
	return LedgerSummary{
		Entries:    b.baselineEntries + len(b.notes),
		Segments:   b.segments,
		Generation: b.generation,
	}
}

// Stats reports the counters of the bank.
func (b *GuildBank) Stats() BankStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stats
}

// Generation reports the current ledger revision.
func (b *GuildBank) Generation() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.generation
}

// Validate checks the internal consistency of the bank.
func (b *GuildBank) Validate() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.validateLocked()
}

// Snapshot exports the bank as opaque bytes.
func (b *GuildBank) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	wire := bankSnapshot{
		Config:          b.cfg,
		Generation:      b.generation,
		Totals:          cloneInt64Map(b.totals),
		Reserved:        cloneInt64Map(b.reserved),
		Holdings:        cloneHoldings(b.holdings),
		Reservations:    make(map[string]snapshotReservationRow, len(b.reservations)),
		BaselineEntries: b.baselineEntries,
		Notes:           make([]snapshotNote, 0, len(b.notes)),
		Segments:        b.segments,
		LastCompact:     b.lastCompact,
		Stats:           b.stats,
	}
	for id, row := range b.reservations {
		wire.Reservations[id] = snapshotReservationRow{Record: row.record, Ended: row.ended}
	}
	for _, note := range b.notes {
		wire.Notes = append(wire.Notes, snapshotNote{
			Revision: note.revision,
			Kind:     note.kind,
			Member:   note.member,
			Item:     note.item,
			Quantity: note.quantity,
			Live:     note.live,
		})
	}

	var payload bytes.Buffer
	if err := gob.NewEncoder(&payload).Encode(wire); err != nil {
		return nil, err
	}
	out := make([]byte, snapshotHeader+payload.Len())
	copy(out[:4], snapshotMagic)
	out[4] = snapshotVersion
	binary.BigEndian.PutUint32(out[5:9], crc32.ChecksumIEEE(payload.Bytes()))
	copy(out[snapshotHeader:], payload.Bytes())
	return out, nil
}

// Restore replaces the whole bank with one exported earlier.
func (b *GuildBank) Restore(data []byte) (err error) {
	defer func() {
		if recover() != nil {
			err = ErrBadSnapshot
		}
	}()
	if len(data) < snapshotHeader || string(data[:4]) != snapshotMagic || data[4] != snapshotVersion {
		return ErrBadSnapshot
	}
	payload := data[snapshotHeader:]
	if crc32.ChecksumIEEE(payload) != binary.BigEndian.Uint32(data[5:9]) {
		return ErrBadSnapshot
	}

	var wire bankSnapshot
	decoder := gob.NewDecoder(bytes.NewReader(payload))
	if decodeErr := decoder.Decode(&wire); decodeErr != nil {
		return ErrBadSnapshot
	}
	var trailing interface{}
	if decodeErr := decoder.Decode(&trailing); decodeErr != io.EOF {
		return ErrBadSnapshot
	}
	if !validConfig(wire.Config) {
		return ErrBadSnapshot
	}

	notes := make([]ledgerNote, 0, len(wire.Notes))
	for _, note := range wire.Notes {
		notes = append(notes, ledgerNote{
			revision: note.Revision,
			kind:     note.Kind,
			member:   note.Member,
			item:     note.Item,
			quantity: note.Quantity,
			live:     note.Live,
		})
	}
	reservations := make(map[string]reservationRow, len(wire.Reservations))
	counts := make(map[string]int)
	live := 0
	for id, row := range wire.Reservations {
		reservations[id] = reservationRow{record: row.Record, ended: row.Ended}
		if !row.Ended {
			live++
			counts[row.Record.Item]++
		}
	}

	candidate := &GuildBank{
		cfg:               wire.Config,
		generation:        wire.Generation,
		totals:            cloneInt64Map(wire.Totals),
		reserved:          cloneInt64Map(wire.Reserved),
		holdings:          cloneHoldings(wire.Holdings),
		reservations:      reservations,
		reservationCounts: counts,
		liveReservations:  live,
		baselineEntries:   wire.BaselineEntries,
		notes:             notes,
		segments:          wire.Segments,
		lastCompact:       wire.LastCompact,
		stats:             wire.Stats,
	}
	if candidate.totals == nil {
		candidate.totals = make(map[string]int64)
	}
	if candidate.reserved == nil {
		candidate.reserved = make(map[string]int64)
	}
	if candidate.holdings == nil {
		candidate.holdings = make(map[string]map[string]int64)
	}
	if err := candidate.validateLocked(); err != nil {
		return ErrBadSnapshot
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.cfg = candidate.cfg
	b.generation = candidate.generation
	b.totals = candidate.totals
	b.reserved = candidate.reserved
	b.holdings = candidate.holdings
	b.reservations = candidate.reservations
	b.reservationCounts = candidate.reservationCounts
	b.liveReservations = candidate.liveReservations
	b.baselineEntries = candidate.baselineEntries
	b.notes = candidate.notes
	b.segments = candidate.segments
	b.lastCompact = candidate.lastCompact
	b.stats = candidate.stats
	b.stats.Restores++
	return nil
}

func validConfig(cfg BankConfig) bool {
	return cfg.MaxItems >= 0 && cfg.MaxReservations >= 0 && cfg.MaxLedgerScan > 0
}

func (b *GuildBank) balanceLocked(item string) ItemBalance {
	total := b.totals[item]
	reserved := b.reserved[item]
	return ItemBalance{
		Item:         item,
		Total:        total,
		Reserved:     reserved,
		Available:    total - reserved,
		Reservations: b.reservationCounts[item],
		Revision:     b.generation,
	}
}

func (b *GuildBank) appendNote(kind, member, item string, quantity int64, live bool) {
	b.notes = append(b.notes, ledgerNote{
		revision: b.generation,
		kind:     kind,
		member:   member,
		item:     item,
		quantity: quantity,
		live:     live,
	})
	b.stats.Entries = b.baselineEntries + len(b.notes)
	b.observeScanLocked(1)
	if b.segments == 0 {
		b.segments = 1
	}
	b.stats.Segments = b.segments
}

func (b *GuildBank) observeScanLocked(entries int) {
	limit := b.cfg.MaxLedgerScan
	if limit <= 0 {
		limit = 1
	}
	if entries < 0 {
		entries = 0
	}
	if entries > limit {
		entries = limit
	}
	b.stats.Scanned = entries
}

func (b *GuildBank) addHoldingLocked(member, item string, qty int64) {
	items, ok := b.holdings[member]
	if !ok {
		items = make(map[string]int64)
		b.holdings[member] = items
	}
	items[item] += qty
}

func (b *GuildBank) removeHoldingLocked(member, item string, qty int64) {
	items, ok := b.holdings[member]
	if !ok {
		return
	}
	items[item] -= qty
	if items[item] <= 0 {
		delete(items, item)
	}
	if len(items) == 0 {
		delete(b.holdings, member)
	}
}

func (b *GuildBank) decrementReservationCount(item string) {
	remaining := b.reservationCounts[item] - 1
	if remaining <= 0 {
		delete(b.reservationCounts, item)
		return
	}
	b.reservationCounts[item] = remaining
}

func cloneInt64Map(src map[string]int64) map[string]int64 {
	dst := make(map[string]int64, len(src))
	for key, value := range src {
		dst[key] = value
	}
	return dst
}

func cloneHoldings(src map[string]map[string]int64) map[string]map[string]int64 {
	dst := make(map[string]map[string]int64, len(src))
	for member, items := range src {
		dst[member] = cloneInt64Map(items)
	}
	return dst
}

func (b *GuildBank) validateLocked() error {
	if !validConfig(b.cfg) {
		return ErrInvariant
	}
	for item, total := range b.totals {
		if item == "" || total < 0 {
			return ErrInvariant
		}
	}
	for item, amount := range b.reserved {
		if item == "" || amount < 0 || amount > b.totals[item] {
			return ErrInvariant
		}
	}
	for member, items := range b.holdings {
		if member == "" {
			return ErrInvariant
		}
		for item, amount := range items {
			if item == "" || amount <= 0 {
				return ErrInvariant
			}
		}
	}

	var reservedTotal int64
	var reservedMapTotal int64
	var live int
	liveByItem := make(map[string]int)
	for id, row := range b.reservations {
		if !row.ended {
			record := row.record
			if id == "" || record.ID != id || record.Member == "" || record.Item == "" {
				return ErrInvariant
			}
			if record.Quantity <= 0 || record.Remaining <= 0 || record.Remaining > record.Quantity {
				return ErrInvariant
			}
			if _, ok := b.totals[record.Item]; !ok {
				return ErrInvariant
			}
			reservedTotal += record.Remaining
			live++
			liveByItem[record.Item]++
		}
	}
	if reservedTotal != b.stats.Reserved || live != b.stats.Live || live != b.liveReservations {
		return ErrInvariant
	}
	for _, amount := range b.reserved {
		reservedMapTotal += amount
	}
	if reservedMapTotal != reservedTotal {
		return ErrInvariant
	}
	for item, amount := range b.reserved {
		liveAmount := int64(0)
		for _, row := range b.reservations {
			if !row.ended && row.record.Item == item {
				liveAmount += row.record.Remaining
			}
		}
		if amount != liveAmount {
			return ErrInvariant
		}
	}
	for item, count := range b.reservationCounts {
		if count != liveByItem[item] {
			return ErrInvariant
		}
	}
	for item, count := range liveByItem {
		if b.reservationCounts[item] != count {
			return ErrInvariant
		}
	}
	if b.baselineEntries < 0 || b.baselineEntries > len(b.totals) ||
		b.stats.Entries != b.baselineEntries+len(b.notes) || b.stats.Segments != b.segments {
		return ErrInvariant
	}
	for _, note := range b.notes {
		if note.kind == "" || note.revision == 0 || note.revision > b.generation {
			return ErrInvariant
		}
	}
	if b.stats.Deposited < 0 || b.stats.Withdrawn < 0 || b.stats.Settled < 0 ||
		b.stats.Cancelled < 0 || b.stats.ReservedIn < 0 || b.stats.Reserved < 0 ||
		b.stats.Rejected < 0 || b.stats.Live < 0 || b.stats.Compacted < 0 ||
		b.stats.Compactions < 0 || b.stats.Scanned < 0 || b.stats.Restores < 0 {
		return ErrInvariant
	}
	return nil
}
