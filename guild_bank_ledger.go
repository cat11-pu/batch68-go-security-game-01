package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// errNotImplemented preserves the original stub marker.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the guild vault book.
var (
	ErrInvalidClaim       = errors.New("invalid claim request")
	ErrInvalidVaultConfig = errors.New("invalid vault config")
	ErrBadLedgerSnapshot  = errors.New("malformed snapshot")
	ErrVaultClosed        = errors.New("vault closed")
	ErrVaultOpen          = errors.New("vault already open")
	ErrClaimMissing       = errors.New("claim not found")
	ErrClaimExists        = errors.New("claim already registered")
	ErrClaimLimit         = errors.New("claim table full")
	ErrItemKindLimit      = errors.New("item kind limit reached")
	ErrStockShortfall     = errors.New("insufficient vault stock")
	ErrClaimExceeded      = errors.New("quantity exceeds claim")
)

const (
	snapshotFormatVersion = 1

	claimReasonRegistered = "registered"
	claimReasonWithdrawn  = "withdrawn"
	claimReasonCancelled  = "cancelled"
)

const maxInt64 = int64(^uint64(0) >> 1)

// VaultBookConfig bounds one guild vault book.
type VaultBookConfig struct {
	MaxClaims    int
	MaxItemKinds int
	MaxEntryScan int
}

// VaultClaimRequest asks for a claim against the guild vault stock.
type VaultClaimRequest struct {
	ID       string
	Member   string
	Item     string
	Quantity int64
}

// VaultClaim is the handle returned for one registered claim. Revision is the
// ledger revision produced by the registration.
type VaultClaim struct {
	ID        string
	Member    string
	Item      string
	Quantity  int64
	Remaining int64
	Revision  uint64
}

// StockView reports the observable stock of one item.
type StockView struct {
	Item      string
	Stock     int64
	Reserved  int64
	Available int64
	Claims    int
}

// LockerView reports the items delivered to one member.
type LockerView struct {
	Member string
	Item   string
	Stored int64
}

// GuildVaultStats counts the activity of one vault book.
type GuildVaultStats struct {
	Deposited     int64 `json:"deposited"`
	Reserved      int64 `json:"reserved"`
	Withdrawn     int64 `json:"withdrawn"`
	Cancelled     int64 `json:"cancelled"`
	Reopened      int   `json:"reopened"`
	Rejected      int64 `json:"rejected"`
	Active        int   `json:"active"`
	Scanned       int   `json:"scanned"`
	VaultTotal    int64 `json:"vault_total"`
	ReservedTotal int64 `json:"reserved_total"`
}

// claimEntry is one line of the claim ledger.
type claimEntry struct {
	claim  VaultClaim
	ended  bool
	reason string
}

type snapshotLedgerEntry struct {
	Claim  VaultClaim `json:"claim"`
	Ended  bool       `json:"ended"`
	Reason string     `json:"reason"`
}

func (entry claimEntry) MarshalJSON() ([]byte, error) {
	return json.Marshal(snapshotLedgerEntry{
		Claim:  entry.claim,
		Ended:  entry.ended,
		Reason: entry.reason,
	})
}

func (entry *claimEntry) UnmarshalJSON(data []byte) error {
	var encoded snapshotLedgerEntry
	if err := json.Unmarshal(data, &encoded); err != nil {
		return err
	}
	entry.claim = encoded.Claim
	entry.ended = encoded.Ended
	entry.reason = encoded.Reason
	return nil
}

// snapshotPayload is the opaque, self-contained checkpoint format.
type snapshotPayload struct {
	Version     int                         `json:"version"`
	Generation  uint64                      `json:"generation"`
	Stock       map[string]int64            `json:"stock"`
	Reserved    map[string]int64            `json:"reserved"`
	Lockers     map[string]map[string]int64 `json:"lockers"`
	Claims      []VaultClaim                `json:"claims"`
	ClaimCounts map[string]int              `json:"claim_counts"`
	Ledger      []claimEntry                `json:"ledger"`
	Stats       GuildVaultStats             `json:"stats"`
}

// GuildVaultBook arbitrates guild vault stock, member lockers and claims.
type GuildVaultBook struct {
	cfg VaultBookConfig

	mu              sync.Mutex
	generation      uint64
	closed          bool
	stock           map[string]int64
	reserved        map[string]int64
	lockers         map[string]map[string]int64
	claims          map[string]VaultClaim
	claimCounts     map[string]int
	knownClaimIDs   map[string]struct{}
	ledger          []claimEntry
	closing         []claimEntry
	closingSnapshot []byte
	stats           GuildVaultStats
}

// NewGuildVaultBook builds a usable, empty vault book with the given bounds.
func NewGuildVaultBook(cfg VaultBookConfig) *GuildVaultBook {
	return &GuildVaultBook{
		cfg:           cfg,
		stock:         make(map[string]int64),
		reserved:      make(map[string]int64),
		lockers:       make(map[string]map[string]int64),
		claims:        make(map[string]VaultClaim),
		claimCounts:   make(map[string]int),
		knownClaimIDs: make(map[string]struct{}),
	}
}

// Config returns the bounds the book was built with.
func (b *GuildVaultBook) Config() VaultBookConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

// Configure replaces the bounds without touching the live balances.
func (b *GuildVaultBook) Configure(cfg VaultBookConfig) error {
	if !validConfig(cfg) {
		return ErrInvalidVaultConfig
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrVaultClosed
	}
	b.cfg = cfg
	return nil
}

// PlaceDeposit adds items to the guild vault.
func (b *GuildVaultBook) PlaceDeposit(member, item string, qty int64) (StockView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.closed {
		return StockView{}, ErrVaultClosed
	}
	if member == "" || item == "" || qty <= 0 {
		b.stats.Rejected++
		return StockView{}, ErrInvalidClaim
	}
	if _, exists := b.stock[item]; !exists && len(b.stock) >= b.cfg.MaxItemKinds {
		b.stats.Rejected++
		return StockView{}, ErrItemKindLimit
	}

	newStock, ok := addChecked(b.stock[item], qty)
	if !ok {
		b.stats.Rejected++
		return StockView{}, ErrInvalidClaim
	}
	newDeposited, ok := addChecked(b.stats.Deposited, qty)
	if !ok {
		b.stats.Rejected++
		return StockView{}, ErrInvalidClaim
	}
	newVaultTotal, ok := addChecked(b.stats.VaultTotal, qty)
	if !ok {
		b.stats.Rejected++
		return StockView{}, ErrInvalidClaim
	}

	b.generation++
	b.stock[item] = newStock
	b.stats.Deposited = newDeposited
	b.stats.VaultTotal = newVaultTotal
	b.observeScanLocked(1)
	return b.stockViewLocked(item), nil
}

// ClaimReservation registers a claim against vault stock without moving it.
func (b *GuildVaultBook) ClaimReservation(req VaultClaimRequest) (VaultClaim, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.closed {
		return VaultClaim{}, ErrVaultClosed
	}
	if req.ID == "" || req.Member == "" || req.Item == "" || req.Quantity <= 0 {
		b.stats.Rejected++
		return VaultClaim{}, ErrInvalidClaim
	}
	if _, exists := b.knownClaimIDs[req.ID]; exists {
		b.stats.Rejected++
		return VaultClaim{}, ErrClaimExists
	}
	if len(b.claims) >= b.cfg.MaxClaims {
		b.stats.Rejected++
		return VaultClaim{}, ErrClaimLimit
	}

	available := b.stock[req.Item] - b.reserved[req.Item]
	if req.Quantity > available {
		b.stats.Rejected++
		return VaultClaim{}, ErrStockShortfall
	}

	newReserved, ok := addChecked(b.reserved[req.Item], req.Quantity)
	if !ok {
		b.stats.Rejected++
		return VaultClaim{}, ErrInvalidClaim
	}
	newReservedTotal, ok := addChecked(b.stats.ReservedTotal, req.Quantity)
	if !ok {
		b.stats.Rejected++
		return VaultClaim{}, ErrInvalidClaim
	}
	newCumulativeReserved, ok := addChecked(b.stats.Reserved, req.Quantity)
	if !ok {
		b.stats.Rejected++
		return VaultClaim{}, ErrInvalidClaim
	}

	b.generation++
	claim := VaultClaim{
		ID:        req.ID,
		Member:    req.Member,
		Item:      req.Item,
		Quantity:  req.Quantity,
		Remaining: req.Quantity,
		Revision:  b.generation,
	}

	b.claims[claim.ID] = claim
	b.knownClaimIDs[claim.ID] = struct{}{}
	b.claimCounts[claim.Item]++
	b.reserved[claim.Item] = newReserved
	b.stats.Reserved = newCumulativeReserved
	b.stats.ReservedTotal = newReservedTotal
	b.stats.Active = len(b.claims)
	b.appendLedgerLocked(claim, false, claimReasonRegistered)
	b.observeScanLocked(1)
	return claim, nil
}

// SettleWithdrawal delivers part or all of a claim into the member locker.
func (b *GuildVaultBook) SettleWithdrawal(claim VaultClaim, qty int64) (LockerView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.closed {
		return LockerView{}, ErrVaultClosed
	}
	if qty <= 0 {
		b.stats.Rejected++
		return LockerView{}, ErrInvalidClaim
	}

	active, ok := b.claims[claim.ID]
	if !ok {
		b.stats.Rejected++
		return LockerView{}, ErrClaimMissing
	}
	if qty > active.Remaining {
		b.stats.Rejected++
		return LockerView{}, ErrClaimExceeded
	}

	b.generation++
	active.Remaining -= qty
	b.stock[active.Item] -= qty
	b.reserved[active.Item] -= qty
	b.stats.Withdrawn += qty
	b.stats.VaultTotal -= qty
	b.stats.ReservedTotal -= qty

	if b.lockers[active.Member] == nil {
		b.lockers[active.Member] = make(map[string]int64)
	}
	b.lockers[active.Member][active.Item] += qty

	if active.Remaining == 0 {
		delete(b.claims, active.ID)
		b.claimCounts[active.Item]--
		b.stats.Active = len(b.claims)
		b.appendLedgerLocked(active, true, claimReasonWithdrawn)
	} else {
		b.claims[active.ID] = active
		b.appendLedgerLocked(active, false, claimReasonWithdrawn)
	}

	b.observeScanLocked(1)
	return LockerView{
		Member: active.Member,
		Item:   active.Item,
		Stored: b.lockers[active.Member][active.Item],
	}, nil
}

// ReleaseClaim cancels a claim and returns its unclaimed quantity to the vault.
func (b *GuildVaultBook) ReleaseClaim(claim VaultClaim) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.closed {
		return ErrVaultClosed
	}

	active, ok := b.claims[claim.ID]
	if !ok {
		b.stats.Rejected++
		return ErrClaimMissing
	}

	remaining := active.Remaining
	b.generation++
	b.reserved[active.Item] -= remaining
	b.stats.ReservedTotal -= remaining
	b.stats.Cancelled += remaining

	delete(b.claims, active.ID)
	b.claimCounts[active.Item]--
	b.stats.Active = len(b.claims)
	b.appendLedgerLocked(active, true, claimReasonCancelled)
	b.observeScanLocked(1)
	return nil
}

// VaultStock reports the observable stock of one item.
func (b *GuildVaultBook) VaultStock(item string) StockView {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stockViewLocked(item)
}

// Locker reports the items delivered to one member.
func (b *GuildVaultBook) Locker(member, item string) LockerView {
	b.mu.Lock()
	defer b.mu.Unlock()

	stored := int64(0)
	if items, ok := b.lockers[member]; ok {
		stored = items[item]
	}
	return LockerView{Member: member, Item: item, Stored: stored}
}

// CloseVault freezes the book and writes its closing ledger.
func (b *GuildVaultBook) CloseVault() error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.closed {
		return ErrVaultClosed
	}

	b.closing = append([]claimEntry(nil), b.ledger...)
	payload := b.buildSnapshotLocked()
	data, err := json.Marshal(payload)
	if err != nil {
		return ErrBadLedgerSnapshot
	}
	b.closingSnapshot = data
	b.closed = true
	return nil
}

// ReopenVault rebuilds the book from its closing ledger.
func (b *GuildVaultBook) ReopenVault() error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !b.closed {
		return ErrVaultOpen
	}
	if len(b.closingSnapshot) == 0 {
		return ErrBadLedgerSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(b.closingSnapshot, &payload); err != nil {
		return ErrBadLedgerSnapshot
	}
	if err := validateSnapshotPayload(&payload); err != nil {
		return err
	}

	b.applySnapshotLocked(&payload)
	b.closed = false
	b.stats.Reopened++
	return nil
}

// Lookup returns the active claim with the given identifier.
func (b *GuildVaultBook) Lookup(id string) (VaultClaim, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	claim, ok := b.claims[id]
	return claim, ok
}

// Stats reports the counters of the book.
func (b *GuildVaultBook) Stats() GuildVaultStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stats
}

// Generation reports the current ledger revision.
func (b *GuildVaultBook) Generation() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.generation
}

// Snapshot serializes the live balances, claims and counters.
func (b *GuildVaultBook) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	data, err := json.Marshal(b.buildSnapshotLocked())
	if err != nil {
		return nil, ErrBadLedgerSnapshot
	}
	return data, nil
}

// Restore replaces the whole book state with one snapshot atomically.
func (b *GuildVaultBook) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadLedgerSnapshot
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadLedgerSnapshot
	}
	if err := validateSnapshotPayload(&payload); err != nil {
		return err
	}

	b.applySnapshotLocked(&payload)
	return nil
}

func validConfig(cfg VaultBookConfig) bool {
	return cfg.MaxClaims >= 0 && cfg.MaxItemKinds >= 0 && cfg.MaxEntryScan > 0
}

func addChecked(left, right int64) (int64, bool) {
	if right < 0 || left > maxInt64-right {
		return 0, false
	}
	return left + right, true
}

func (b *GuildVaultBook) scanBudgetLocked() int {
	if b.cfg.MaxEntryScan > 0 {
		return b.cfg.MaxEntryScan
	}
	return 1
}

func (b *GuildVaultBook) observeScanLocked(entries int) {
	limit := b.scanBudgetLocked()
	if entries < 0 {
		entries = 0
	}
	if entries > limit {
		entries = limit
	}
	b.stats.Scanned = entries
}

func (b *GuildVaultBook) stockViewLocked(item string) StockView {
	stock := b.stock[item]
	reserved := b.reserved[item]
	return StockView{
		Item:      item,
		Stock:     stock,
		Reserved:  reserved,
		Available: stock - reserved,
		Claims:    b.claimCounts[item],
	}
}

func (b *GuildVaultBook) appendLedgerLocked(claim VaultClaim, ended bool, reason string) {
	b.ledger = append(b.ledger, claimEntry{
		claim:  claim,
		ended:  ended,
		reason: reason,
	})
}

func cloneInt64Map(source map[string]int64) map[string]int64 {
	result := make(map[string]int64, len(source))
	for key, value := range source {
		result[key] = value
	}
	return result
}

func cloneIntMap(source map[string]int) map[string]int {
	result := make(map[string]int, len(source))
	for key, value := range source {
		result[key] = value
	}
	return result
}

func cloneLockers(source map[string]map[string]int64) map[string]map[string]int64 {
	result := make(map[string]map[string]int64, len(source))
	for member, items := range source {
		result[member] = cloneInt64Map(items)
	}
	return result
}

func (b *GuildVaultBook) buildSnapshotLocked() snapshotPayload {
	claims := make([]VaultClaim, 0, len(b.claims))
	for _, claim := range b.claims {
		claims = append(claims, claim)
	}
	sort.Slice(claims, func(i, j int) bool {
		return claims[i].ID < claims[j].ID
	})

	return snapshotPayload{
		Version:     snapshotFormatVersion,
		Generation:  b.generation,
		Stock:       cloneInt64Map(b.stock),
		Reserved:    cloneInt64Map(b.reserved),
		Lockers:     cloneLockers(b.lockers),
		Claims:      claims,
		ClaimCounts: cloneIntMap(b.claimCounts),
		Ledger:      append([]claimEntry(nil), b.ledger...),
		Stats:       b.stats,
	}
}

func (b *GuildVaultBook) applySnapshotLocked(payload *snapshotPayload) {
	claims := make(map[string]VaultClaim, len(payload.Claims))
	claimCounts := make(map[string]int, len(payload.ClaimCounts))
	knownClaimIDs := make(map[string]struct{})

	for _, claim := range payload.Claims {
		claims[claim.ID] = claim
		claimCounts[claim.Item]++
		knownClaimIDs[claim.ID] = struct{}{}
	}
	for _, entry := range payload.Ledger {
		knownClaimIDs[entry.claim.ID] = struct{}{}
	}
	for item, count := range payload.ClaimCounts {
		claimCounts[item] = count
	}

	b.generation = payload.Generation
	b.stock = payload.Stock
	b.reserved = payload.Reserved
	b.lockers = payload.Lockers
	b.claims = claims
	b.claimCounts = claimCounts
	b.knownClaimIDs = knownClaimIDs
	b.ledger = payload.Ledger
	b.closing = nil
	b.closingSnapshot = nil
	b.stats = payload.Stats
	b.closed = false
}

func validateSnapshotPayload(payload *snapshotPayload) error {
	if payload == nil || payload.Version != snapshotFormatVersion {
		return ErrBadLedgerSnapshot
	}
	if payload.Stock == nil || payload.Reserved == nil || payload.Lockers == nil || payload.ClaimCounts == nil {
		return ErrBadLedgerSnapshot
	}

	for item, quantity := range payload.Stock {
		if item == "" || quantity < 0 {
			return ErrBadLedgerSnapshot
		}
	}
	for item, quantity := range payload.Reserved {
		if item == "" || quantity < 0 {
			return ErrBadLedgerSnapshot
		}
	}
	for member, items := range payload.Lockers {
		if member == "" || items == nil {
			return ErrBadLedgerSnapshot
		}
		for item, quantity := range items {
			if item == "" || quantity < 0 {
				return ErrBadLedgerSnapshot
			}
		}
	}

	claimIDs := make(map[string]struct{}, len(payload.Claims))
	countsByItem := make(map[string]int)
	reservedByItem := make(map[string]int64)
	var reservedTotal int64

	for _, claim := range payload.Claims {
		if err := validateClaimRecord(claim, false); err != nil {
			return err
		}
		if _, exists := claimIDs[claim.ID]; exists {
			return ErrBadLedgerSnapshot
		}
		claimIDs[claim.ID] = struct{}{}
		if _, exists := payload.Stock[claim.Item]; !exists {
			return ErrBadLedgerSnapshot
		}
		if claim.Revision > payload.Generation {
			return ErrBadLedgerSnapshot
		}

		countsByItem[claim.Item]++
		sum := reservedByItem[claim.Item]
		var ok bool
		sum, ok = addChecked(sum, claim.Remaining)
		if !ok {
			return ErrBadLedgerSnapshot
		}
		reservedByItem[claim.Item] = sum
		if sum > payload.Stock[claim.Item] {
			return ErrBadLedgerSnapshot
		}
		reservedTotal, ok = addChecked(reservedTotal, claim.Remaining)
		if !ok {
			return ErrBadLedgerSnapshot
		}
	}

	for item, count := range payload.ClaimCounts {
		if item == "" || count < 0 || countsByItem[item] != count {
			return ErrBadLedgerSnapshot
		}
	}
	for item, count := range countsByItem {
		if payload.ClaimCounts[item] != count {
			return ErrBadLedgerSnapshot
		}
	}
	for item, sum := range reservedByItem {
		if payload.Reserved[item] != sum {
			return ErrBadLedgerSnapshot
		}
	}
	for item, quantity := range payload.Reserved {
		if quantity > 0 && reservedByItem[item] != quantity {
			return ErrBadLedgerSnapshot
		}
	}

	for _, entry := range payload.Ledger {
		if err := validateClaimRecord(entry.claim, true); err != nil {
			return err
		}
		if entry.ended {
			if entry.reason == "" {
				return ErrBadLedgerSnapshot
			}
		} else if entry.claim.Remaining == 0 {
			return ErrBadLedgerSnapshot
		}
		if entry.claim.Revision > payload.Generation {
			return ErrBadLedgerSnapshot
		}
	}

	var stockTotal int64
	for _, quantity := range payload.Stock {
		var ok bool
		stockTotal, ok = addChecked(stockTotal, quantity)
		if !ok {
			return ErrBadLedgerSnapshot
		}
	}

	var lockerTotal int64
	for _, items := range payload.Lockers {
		for _, quantity := range items {
			var ok bool
			lockerTotal, ok = addChecked(lockerTotal, quantity)
			if !ok {
				return ErrBadLedgerSnapshot
			}
		}
	}

	depositTotal, ok := addChecked(stockTotal, lockerTotal)
	if !ok {
		return ErrBadLedgerSnapshot
	}

	stats := payload.Stats
	if stats.Deposited < 0 || stats.Reserved < 0 || stats.Withdrawn < 0 || stats.Cancelled < 0 ||
		stats.Reopened < 0 || stats.Rejected < 0 || stats.Active < 0 || stats.Scanned < 0 ||
		stats.VaultTotal < 0 || stats.ReservedTotal < 0 {
		return ErrBadLedgerSnapshot
	}
	if stats.VaultTotal != stockTotal ||
		stats.Withdrawn != lockerTotal ||
		stats.Deposited != depositTotal ||
		stats.ReservedTotal != reservedTotal ||
		stats.Active != len(payload.Claims) {
		return ErrBadLedgerSnapshot
	}

	return nil
}

func validateClaimRecord(claim VaultClaim, allowFinished bool) error {
	if claim.ID == "" || claim.Member == "" || claim.Item == "" ||
		claim.Quantity <= 0 || claim.Remaining < 0 || claim.Remaining > claim.Quantity ||
		claim.Revision == 0 {
		return ErrBadLedgerSnapshot
	}
	if !allowFinished && claim.Remaining == 0 {
		return ErrBadLedgerSnapshot
	}
	return nil
}
