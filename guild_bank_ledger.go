package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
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

// GuildVaultBook arbitrates guild vault stock, member lockers and claims.
type GuildVaultBook struct {
	cfg VaultBookConfig

	mu         sync.Mutex
	generation uint64
	closed     bool
	stock      map[string]int64
	reserved   map[string]int64
	lockers    map[string]map[string]int64
	claims     map[string]VaultClaim
	ledger     []claimEntry
	closing    []claimEntry
	stats      GuildVaultStats
}

// NewGuildVaultBook builds a usable, empty vault book with the given bounds.
func NewGuildVaultBook(cfg VaultBookConfig) *GuildVaultBook {
	return &GuildVaultBook{
		cfg:      cfg,
		stock:    make(map[string]int64),
		reserved: make(map[string]int64),
		lockers:  make(map[string]map[string]int64),
		claims:   make(map[string]VaultClaim),
	}
}

// Config returns the bounds the book was built with.
func (b *GuildVaultBook) Config() VaultBookConfig {
	return b.cfg
}

// Configure replaces the bounds without touching the live balances.
func (b *GuildVaultBook) Configure(cfg VaultBookConfig) error {
	return errNotImplemented
}

// PlaceDeposit adds items to the guild vault.
func (b *GuildVaultBook) PlaceDeposit(member, item string, qty int64) (StockView, error) {
	return StockView{}, errNotImplemented
}

// ClaimReservation registers a claim against vault stock without moving it.
func (b *GuildVaultBook) ClaimReservation(req VaultClaimRequest) (VaultClaim, error) {
	return VaultClaim{}, errNotImplemented
}

// SettleWithdrawal delivers part or all of a claim into the member locker.
func (b *GuildVaultBook) SettleWithdrawal(claim VaultClaim, qty int64) (LockerView, error) {
	return LockerView{}, errNotImplemented
}

// ReleaseClaim cancels a claim and returns its unclaimed quantity to the vault.
func (b *GuildVaultBook) ReleaseClaim(claim VaultClaim) error {
	return errNotImplemented
}

// VaultStock reports the observable stock of one item.
func (b *GuildVaultBook) VaultStock(item string) StockView {
	return StockView{Item: item}
}

// Locker reports the items delivered to one member.
func (b *GuildVaultBook) Locker(member, item string) LockerView {
	return LockerView{Member: member, Item: item}
}

// CloseVault freezes the book and writes its closing ledger.
func (b *GuildVaultBook) CloseVault() error {
	return errNotImplemented
}

// ReopenVault rebuilds the book from its closing ledger.
func (b *GuildVaultBook) ReopenVault() error {
	return errNotImplemented
}

// Lookup returns the active claim with the given identifier.
func (b *GuildVaultBook) Lookup(id string) (VaultClaim, bool) {
	return VaultClaim{}, false
}

// Stats reports the counters of the book.
func (b *GuildVaultBook) Stats() GuildVaultStats {
	return GuildVaultStats{}
}

// Generation reports the current ledger revision.
func (b *GuildVaultBook) Generation() uint64 {
	return b.generation
}

// Snapshot serializes the live balances, claims and counters.
func (b *GuildVaultBook) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole book state with one snapshot atomically.
func (b *GuildVaultBook) Restore(data []byte) error {
	return errNotImplemented
}
