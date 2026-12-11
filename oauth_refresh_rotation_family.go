package task

import (
	"errors"
	"sort"
	"sync"
)

// Errors reported by the rotation ledger.
var (
	ErrInvalidArgument  = errors.New("invalid argument")
	ErrAccountUnknown   = errors.New("account not enrolled")
	ErrAccountExists    = errors.New("account already enrolled")
	ErrAccountCap       = errors.New("account capacity exhausted")
	ErrChainUnknown     = errors.New("rotation chain not found")
	ErrChainSealed      = errors.New("rotation chain sealed")
	ErrChainQuarantined = errors.New("rotation chain quarantined")
	ErrChainCap         = errors.New("rotation chain capacity exhausted")
	ErrLeaseUnknown     = errors.New("refresh lease not found")
	ErrDeviceMismatch   = errors.New("device binding mismatch")
	ErrStaleEpoch       = errors.New("lease epoch below the chain floor")
	ErrReplayDetected   = errors.New("refresh lease replayed")
	ErrRotationCap      = errors.New("rotation capacity exhausted")
	ErrBadLedger        = errors.New("malformed rotation ledger")
)

// Chain and lease states kept by the ledger.
const (
	ChainOpen        = "open"
	ChainSealed      = "sealed"
	ChainQuarantined = "quarantined"

	LeaseIssued  = "issued"
	LeaseSpent   = "spent"
	LeaseRetired = "retired"
)

// Limits bounds one rotation ledger. MaxFenceChecks is the number of epoch
// and floor records one rotation may inspect.
type Limits struct {
	MaxAccounts          int
	MaxChainsPerAccount  int
	MaxRotationsPerChain int
	MaxFenceChecks       int
}

// AccountView reports the observable state of one enrolled account.
type AccountView struct {
	ID               string
	Device           string
	DeviceGeneration int
	Chains           int
	OpenChains       int
}

// ChainView reports the observable state of one refresh chain.
type ChainView struct {
	ID               string
	Account          string
	Device           string
	DeviceGeneration int
	Epoch            int
	Floor            int
	Rotations        int
	State            string
}

// LeaseView reports the observable state of one refresh lease.
type LeaseView struct {
	ID               string
	Chain            string
	Account          string
	Epoch            int
	Device           string
	DeviceGeneration int
	State            string
}

// Rotation is the outcome of one successful rotation.
type Rotation struct {
	Spent       LeaseView
	Next        LeaseView
	FenceChecks int
}

// LedgerStats counts the activity of one ledger.
type LedgerStats struct {
	Accounts    int
	Chains      int
	OpenChains  int
	Leases      int
	Rotations   int
	Replays     int
	Quarantined int
	Retired     int
	Rebinds     int
	Rejections  int
	FenceChecks int
}

// accountEntry is one account and the chains opened for it.
type accountEntry struct {
	view       AccountView
	chainIDs   []string
	liveChains int
}

// chainEntry is one rotation chain and its lease lineage.
type chainEntry struct {
	view     ChainView
	leaseIDs []string
}

// leaseEntry is one refresh lease.
type leaseEntry struct {
	view LeaseView
}

// RotationLedger rotates device-bound refresh leases inside account chains.
type RotationLedger struct {
	limits   Limits
	mu       sync.Mutex
	seq      uint64
	accounts map[string]*accountEntry
	chains   map[string]*chainEntry
	leases   map[string]*leaseEntry
	stats    LedgerStats
}

// NewRotationLedger builds an empty ledger with the given limits.
func NewRotationLedger(limits Limits) *RotationLedger {
	return &RotationLedger{
		limits:   limits,
		accounts: make(map[string]*accountEntry),
		chains:   make(map[string]*chainEntry),
		leases:   make(map[string]*leaseEntry),
	}
}

// ApplyLimits replaces the limits of the ledger. Degenerate limits are
// rejected with ErrInvalidArgument and the active configuration is kept.
func (l *RotationLedger) ApplyLimits(limits Limits) error {
	if !validLimits(limits) {
		return ErrInvalidArgument
	}
	l.mu.Lock()
	l.limits = limits
	l.mu.Unlock()
	return nil
}

// Limits returns the limits the ledger was built with.
func (l *RotationLedger) Limits() Limits {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.limits
}

// EnrollAccount registers one account with its first device generation.
func (l *RotationLedger) EnrollAccount(account, device string) (AccountView, error) {
	if account == "" || device == "" {
		return AccountView{}, ErrInvalidArgument
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, exists := l.accounts[account]; exists {
		return AccountView{}, ErrAccountExists
	}
	if l.stats.Accounts >= l.limits.MaxAccounts {
		return AccountView{}, ErrAccountCap
	}
	view := AccountView{
		ID:               account,
		Device:           device,
		DeviceGeneration: 1,
	}
	l.accounts[account] = &accountEntry{view: view}
	l.stats.Accounts++
	return view, nil
}

// Account returns the public view of one account.
func (l *RotationLedger) Account(account string) (AccountView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.accounts[account]
	if !ok {
		return AccountView{}, false
	}
	return entry.view, true
}

// Accounts lists every enrolled account in ascending order.
func (l *RotationLedger) Accounts() []AccountView {
	l.mu.Lock()
	defer l.mu.Unlock()
	ids := make([]string, 0, len(l.accounts))
	for id := range l.accounts {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	views := make([]AccountView, 0, len(ids))
	for _, id := range ids {
		views = append(views, l.accounts[id].view)
	}
	return views
}
