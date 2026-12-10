package task

import (
	"errors"
	"sort"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the TPM clear ceremony ledger.
var (
	ErrConfig          = errors.New("invalid tpm config")
	ErrArgument        = errors.New("invalid tpm argument")
	ErrUnknownTPM      = errors.New("unknown tpm")
	ErrDuplicateTPM    = errors.New("tpm already registered")
	ErrTPMLimit        = errors.New("tpm table full")
	ErrNotOwned        = errors.New("tpm has no owner")
	ErrUnauthorized    = errors.New("tpm authorization failed")
	ErrLocked          = errors.New("tpm is locked out")
	ErrStaleEpoch      = errors.New("stale ownership epoch")
	ErrUnknownObject   = errors.New("unknown tpm object")
	ErrDuplicateObject = errors.New("tpm object already present")
	ErrDuplicateHandle = errors.New("persistent handle already in use")
	ErrObjectLimit     = errors.New("object table full")
	ErrUnknownTicket   = errors.New("unknown clear ticket")
	ErrDuplicateTicket = errors.New("tpm already has a pending clear")
	ErrTicketClosed    = errors.New("clear ticket already closed")
	ErrSnapshot        = errors.New("malformed tpm snapshot")
	ErrInvariant       = errors.New("tpm ledger invariant violated")
)

// Config bounds one TPM clear-ceremony ledger. Every bound must be positive.
type Config struct {
	MaxTPMs          int // tpm slots that may be registered at once
	MaxObjectsPerTPM int // persistent objects one tpm may hold
	MaxAuthFailures  int // failed authorizations that trigger the lockout
	MaxScan          int // entries one operation may inspect
}

// TPMView reports one registered tpm.
type TPMView struct {
	TPM        string
	Owner      string
	Epoch      uint64
	Objects    int
	Dictionary int
	Locked     bool
}

// OwnerView reports the owner of one tpm.
type OwnerView struct {
	TPM   string
	Owner string
	Epoch uint64
}

// ObjectView reports one persistent object.
type ObjectView struct {
	TPM    string
	Object string
	Handle uint32
	Size   int32
	Owner  string
	Epoch  uint64
}

// ReadReceipt is the outcome of one accepted object read.
type ReadReceipt struct {
	TPM    string
	Object string
	Handle uint32
	Size   int32
	Epoch  uint64
	Ledger uint64
}

// EvictReceipt is the outcome of one accepted object eviction.
type EvictReceipt struct {
	TPM     string
	Object  string
	Removed bool
	Objects int
	Epoch   uint64
	Scanned int
	Ledger  uint64
}

// ClearTicket is one open clear ceremony.
type ClearTicket struct {
	Ticket  string
	TPM     string
	Epoch   uint64
	Objects int
}

// ClearReport describes one confirmed clear.
type ClearReport struct {
	TPM        string
	Ticket     string
	Epoch      uint64
	Objects    int
	Dictionary int
	Scanned    int
	Ledger     uint64
}

// ResetReport describes one accepted dictionary reset.
type ResetReport struct {
	TPM        string
	Dictionary int
	Locked     bool
	Ledger     uint64
}

// Summary reports the shape of the ledger.
type Summary struct {
	TPMs          int
	Owned         int
	Objects       int
	Locked        int
	PendingClears int
	Revision      uint64
}

// Stats counts the activity of one ledger.
type Stats struct {
	Added         int64
	Owned         int64
	CreatedObject int64
	Evicted       int64
	Clears        int64
	Aborts        int64
	Reads         int64
	Resets        int64
	AuthFailures  int64
	Rejected      int64
	Restores      int64
	Scanned       int
	TPMs          int
	ObjectsHeld   int
	LockedCount   int
	Revision      uint64
}

// objectRow keeps one persistent object.
type objectRow struct {
	object string
	handle uint32
	size   int32
	owner  string
	epoch  uint64
}

// tpmRow keeps one tpm slot, its ownership and its object table.
type tpmRow struct {
	tpm        string
	owner      string
	epoch      uint64
	dictionary int
	objects    map[string]*objectRow
	handles    map[uint32]string
}

// clearRow is one clear ceremony.
type clearRow struct {
	ticket  string
	tpm     string
	epoch   uint64
	objects int
	open    bool
}

// TPMClearCeremony arbitrates the tpm table and the clear ceremonies. The tpm
// side keeps ownership epoch, the dictionary-attack counter and the persistent
// object table; the ceremony side keeps open clear tickets. Both sides share
// one tpm cap, one object cap, one failure threshold, one ledger revision and
// one set of counters.
type TPMClearCeremony struct {
	cfg Config

	mu         sync.Mutex
	ledger     uint64
	tpms       map[string]*tpmRow
	tickets    map[string]*clearRow
	pending    map[string]string
	nextTicket uint64
	lastEvict  EvictReceipt
	lastClear  ClearReport
	stats      Stats
}

// NewTPMClearCeremony builds an empty ledger with the given bounds.
func NewTPMClearCeremony(cfg Config) *TPMClearCeremony {
	return &TPMClearCeremony{
		cfg:     cfg,
		tpms:    make(map[string]*tpmRow),
		tickets: make(map[string]*clearRow),
		pending: make(map[string]string),
	}
}

// Config returns the bounds the ledger was built with.
func (c *TPMClearCeremony) Config() Config {
	return c.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and must not fall below the tpms or objects the ledger already
// holds. A rejected configuration leaves the previous bounds untouched.
func (c *TPMClearCeremony) Configure(cfg Config) error {
	return errNotImplemented
}

// Generation reports the current revision of the whole ledger.
func (c *TPMClearCeremony) Generation() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ledger
}

// TPMCount reports how many tpm slots are registered.
func (c *TPMClearCeremony) TPMCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.tpms)
}

// Slots lists the registered tpms in ascending identifier order.
func (c *TPMClearCeremony) Slots() []TPMView {
	c.mu.Lock()
	defer c.mu.Unlock()
	ids := make([]string, 0, len(c.tpms))
	for id := range c.tpms {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	views := make([]TPMView, 0, len(ids))
	for _, id := range ids {
		views = append(views, c.tpmView(c.tpms[id]))
	}
	return views
}

// Slot reports one registered tpm. Epoch is the current ownership epoch.
func (c *TPMClearCeremony) Slot(tpmID string) (TPMView, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	row, ok := c.tpms[tpmID]
	if !ok {
		return TPMView{}, false
	}
	return c.tpmView(row), true
}

// Owner reports the owner of one tpm.
func (c *TPMClearCeremony) Owner(tpmID string) (OwnerView, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	row, ok := c.tpms[tpmID]
	if !ok || row.owner == "" {
		return OwnerView{}, false
	}
	return OwnerView{TPM: row.tpm, Owner: row.owner, Epoch: row.epoch}, true
}

// Object reports one persistent object.
func (c *TPMClearCeremony) Object(tpmID, objectID string) (ObjectView, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	row, ok := c.tpms[tpmID]
	if !ok {
		return ObjectView{}, false
	}
	object, ok := row.objects[objectID]
	if !ok {
		return ObjectView{}, false
	}
	return c.objectView(tpmID, object), true
}

// Objects lists the persistent objects of one tpm ordered by identifier.
func (c *TPMClearCeremony) Objects(tpmID string) []ObjectView {
	c.mu.Lock()
	defer c.mu.Unlock()
	row, ok := c.tpms[tpmID]
	if !ok {
		return nil
	}
	ids := make([]string, 0, len(row.objects))
	for id := range row.objects {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	views := make([]ObjectView, 0, len(ids))
	for _, id := range ids {
		views = append(views, c.objectView(tpmID, row.objects[id]))
	}
	return views
}

// ObjectCount reports how many persistent objects one tpm holds.
func (c *TPMClearCeremony) ObjectCount(tpmID string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	row, ok := c.tpms[tpmID]
	if !ok {
		return 0
	}
	return len(row.objects)
}

// DictionaryCount reports the failed authorizations one tpm has accumulated.
func (c *TPMClearCeremony) DictionaryCount(tpmID string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	row, ok := c.tpms[tpmID]
	if !ok {
		return 0
	}
	return row.dictionary
}

// DictionaryLimit reports the failed authorizations that trigger a lockout.
func (c *TPMClearCeremony) DictionaryLimit() int {
	return c.cfg.MaxAuthFailures
}

// Locked reports whether one tpm is locked out.
func (c *TPMClearCeremony) Locked(tpmID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	row, ok := c.tpms[tpmID]
	if !ok {
		return false
	}
	return row.dictionary >= c.cfg.MaxAuthFailures
}

// PendingClear reports the open clear ticket of one tpm.
func (c *TPMClearCeremony) PendingClear(tpmID string) (ClearTicket, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ticketID, ok := c.pending[tpmID]
	if !ok {
		return ClearTicket{}, false
	}
	row, ok := c.tickets[ticketID]
	if !ok || !row.open {
		return ClearTicket{}, false
	}
	return ClearTicket{Ticket: row.ticket, TPM: row.tpm, Epoch: row.epoch, Objects: row.objects}, true
}

// AddTPM registers one tpm slot. The identifier must be non-empty, must be
// unique and the tpm table must still have room. A new slot starts unowned at
// epoch zero with no objects and no failed authorizations.
func (c *TPMClearCeremony) AddTPM(tpmID string) (TPMView, error) {
	return TPMView{}, errNotImplemented
}

// TakeOwnership installs one owner on one tpm. The expected epoch must equal the
// current ownership epoch; an older epoch is rejected with ErrStaleEpoch. An
// accepted call advances the epoch, evicts every object of the previous owner
// and clears the failed-authorization counter. The view's Epoch is the new
// ownership epoch.
func (c *TPMClearCeremony) TakeOwnership(tpmID, ownerAuth string, expected uint64) (OwnerView, error) {
	return OwnerView{}, errNotImplemented
}

// CreateObject creates one persistent object under the current owner. The
// identifier and the handle must be non-empty and unique, the size must be
// positive and the object table must still have room. A wrong authorization
// counts as one failed authorization and may lock the tpm. The object's Epoch is
// the ownership epoch it was created under.
func (c *TPMClearCeremony) CreateObject(tpmID, objectID string, handle uint32, size int32, ownerAuth string) (ObjectView, error) {
	return ObjectView{}, errNotImplemented
}

// ReadObject reads one persistent object with the owner authorization. A wrong
// authorization counts as one failed authorization and may lock the tpm.
func (c *TPMClearCeremony) ReadObject(tpmID, objectID, ownerAuth string) (ReadReceipt, error) {
	return ReadReceipt{}, errNotImplemented
}

// EvictObject removes one persistent object. The expected epoch must equal the
// current ownership epoch; the receipt's Epoch is the validated epoch.
func (c *TPMClearCeremony) EvictObject(tpmID, objectID string, expected uint64) (EvictReceipt, error) {
	return EvictReceipt{}, errNotImplemented
}

// BeginClear opens one clear ceremony. The owner authorization and the expected
// epoch must both match; the ticket records the epoch and the object count at
// the moment it is opened. One tpm may carry at most one open ticket. The
// ticket's Epoch is the ownership epoch at open time.
func (c *TPMClearCeremony) BeginClear(tpmID, ownerAuth string, expected uint64) (ClearTicket, error) {
	return ClearTicket{}, errNotImplemented
}

// ConfirmClear completes one clear ceremony. The ticket must still be open and
// the ownership epoch must still equal the epoch captured at open time. An
// accepted confirmation evicts every object the tpm holds at that moment, drops
// the owner, advances the epoch and clears the failed-authorization counter. The
// report's Epoch is the ownership epoch after the clear.
func (c *TPMClearCeremony) ConfirmClear(ticketID string) (ClearReport, error) {
	return ClearReport{}, errNotImplemented
}

// AbortClear closes one open clear ticket without touching the tpm.
func (c *TPMClearCeremony) AbortClear(ticketID string) error {
	return errNotImplemented
}

// ResetDictionary clears the failed-authorization counter of one tpm. The owner
// authorization is required even while the tpm is locked out.
func (c *TPMClearCeremony) ResetDictionary(tpmID, ownerAuth string) (ResetReport, error) {
	return ResetReport{}, errNotImplemented
}

// Snapshot exports the whole ledger as opaque bytes.
func (c *TPMClearCeremony) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger with one exported earlier. Bounds, ledger
// revision, tpms, ownership epochs, object tables, failed-authorization
// counters, clear tickets and counters are restored together; a malformed
// payload is rejected without changing the current ledger.
func (c *TPMClearCeremony) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the ledger.
func (c *TPMClearCeremony) Validate() error {
	return errNotImplemented
}

// Summary reports the shape of the ledger.
func (c *TPMClearCeremony) Summary() Summary {
	c.mu.Lock()
	defer c.mu.Unlock()
	summary := Summary{TPMs: len(c.tpms), PendingClears: len(c.pending), Revision: c.ledger}
	for _, row := range c.tpms {
		summary.Objects += len(row.objects)
		if row.owner != "" {
			summary.Owned++
		}
		if row.dictionary >= c.cfg.MaxAuthFailures {
			summary.Locked++
		}
	}
	return summary
}

// Stats reports the counters of the ledger.
func (c *TPMClearCeremony) Stats() Stats {
	c.mu.Lock()
	defer c.mu.Unlock()
	stats := c.stats
	stats.TPMs = len(c.tpms)
	stats.ObjectsHeld = 0
	stats.LockedCount = 0
	for _, row := range c.tpms {
		stats.ObjectsHeld += len(row.objects)
		if row.dictionary >= c.cfg.MaxAuthFailures {
			stats.LockedCount++
		}
	}
	stats.Revision = c.ledger
	return stats
}

// LastEvict reports the most recent accepted object eviction.
func (c *TPMClearCeremony) LastEvict() EvictReceipt {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastEvict
}

// LastClear reports the most recent confirmed clear.
func (c *TPMClearCeremony) LastClear() ClearReport {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastClear
}

func (c *TPMClearCeremony) tpmView(row *tpmRow) TPMView {
	return TPMView{
		TPM:        row.tpm,
		Owner:      row.owner,
		Epoch:      row.epoch,
		Objects:    len(row.objects),
		Dictionary: row.dictionary,
		Locked:     row.dictionary >= c.cfg.MaxAuthFailures,
	}
}

func (c *TPMClearCeremony) objectView(tpmID string, row *objectRow) ObjectView {
	return ObjectView{
		TPM:    tpmID,
		Object: row.object,
		Handle: row.handle,
		Size:   row.size,
		Owner:  row.owner,
		Epoch:  row.epoch,
	}
}
