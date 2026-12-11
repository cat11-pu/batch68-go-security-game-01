package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

// errNotImplemented is retained for source compatibility with the initial
// skeleton.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the cloud save ledger.
var (
	ErrConfig           = errors.New("invalid cloud save config")
	ErrArgument         = errors.New("invalid cloud save argument")
	ErrUnknownAccount   = errors.New("unknown account")
	ErrDuplicateAccount = errors.New("account already open")
	ErrAccountLimit     = errors.New("account table full")
	ErrSlotLimit        = errors.New("slot table full")
	ErrUnknownSlot      = errors.New("unknown slot")
	ErrStaleSnapshot    = errors.New("snapshot predates the current save generation")
	ErrSnapshot         = errors.New("malformed cloud save snapshot")
	ErrInvariant        = errors.New("cloud save invariant violated")
)

// Config bounds one cloud save ledger. MaxSlots is a ceiling on later writes,
// not a promise about the slots an account already holds: a smaller ceiling is
// accepted and the slots already saved are kept.
type Config struct {
	MaxAccounts int // accounts that may be open at once
	MaxSlots    int // slots one account may add from now on
	MaxScan     int // entries one operation may inspect
}

// AccountView reports one account and how its two sides currently stand.
type AccountView struct {
	Account   string
	Slots     int
	Remote    int
	Conflicts int
	Revision  uint64
}

// SlotView reports one slot on one side of one account.
type SlotView struct {
	Account string
	Slot    string
	Value   int64
	Stamp   uint64
	Synced  bool
}

// ConflictView reports one slot whose local and remote values differed when a
// merge resolved them.
type ConflictView struct {
	Account string
	Slot    string
	Local   int64
	Remote  int64
	Winner  string
}

// PutReceipt is the outcome of one accepted local write.
type PutReceipt struct {
	Account  string
	Slot     string
	Value    int64
	Slots    int
	Stamp    uint64
	Scanned  int
	Revision uint64
}

// PushReport is the outcome of one accepted upload.
type PushReport struct {
	Account  string
	Pushed   int
	Slots    int
	Scanned  int
	Revision uint64
}

// PullReport is the outcome of one accepted download.
type PullReport struct {
	Account  string
	Pulled   int
	Slots    int
	Scanned  int
	Revision uint64
}

// MergeReport is the outcome of one accepted merge.
type MergeReport struct {
	Account   string
	Compared  int
	Merged    int
	Conflicts int
	Scanned   int
	Revision  uint64
}

// Summary reports the shape of the ledger.
type Summary struct {
	Accounts  int
	Slots     int
	Remote    int
	Conflicts int
	Revision  uint64
}

// Stats counts the activity of one ledger.
type Stats struct {
	Puts      int64
	Pushes    int64
	Pulls     int64
	Merges    int64
	Drops     int64
	Rejects   int64
	Restores  int64
	Compared  int64
	Accounts  int
	Slots     int
	Conflicts int
	Scanned   int
	Revision  uint64
}

// slotRow is retained from the skeleton's internal vocabulary. The runtime uses
// slotVersion together with one slotEntry per slot name.
type slotRow struct {
	value  int64
	stamp  uint64
	remote bool
}

type slotVersion struct {
	Value int64  `json:"value"`
	Stamp uint64 `json:"stamp"`
}

// slotEntry is the unique slot index for one slot name. It owns exactly one
// local version and one remote version. Conflict rows live in the sparse
// per-account conflict index.
type slotEntry struct {
	Name   string      `json:"name"`
	Local  slotVersion `json:"local"`
	Remote slotVersion `json:"remote"`
}

// accountRow is one open account with its sorted slot index.
type accountRow struct {
	name        string
	slots       []slotEntry
	revision    uint64
	localCount  int
	remoteCount int
	conflicts   map[string]*ConflictView
}

// CloudSaveMerge arbitrates a local slot table together with a remote mirror.
type CloudSaveMerge struct {
	cfg Config

	mu        sync.Mutex
	revision  uint64
	stamp     uint64
	saveFloor uint64
	accounts  map[string]*accountRow

	lastPut     PutReceipt
	lastPush    PushReport
	lastPull    PullReport
	lastMerge   MergeReport
	stats       Stats
	remoteSlots int
}

const (
	snapshotMagic   = "gsb-cloud-save-merge"
	snapshotVersion = 1
)

type snapshotVersionDTO struct {
	Value   int64  `json:"value"`
	Stamp   uint64 `json:"stamp"`
	Present bool   `json:"present"`
}

type snapshotSlotDTO struct {
	Name     string             `json:"name"`
	Local    snapshotVersionDTO `json:"local"`
	Remote   snapshotVersionDTO `json:"remote"`
	Conflict *ConflictView      `json:"conflict,omitempty"`
}

type snapshotAccountDTO struct {
	Name     string            `json:"name"`
	Revision uint64            `json:"revision"`
	Slots    []snapshotSlotDTO `json:"slots"`
}

type snapshotFileDTO struct {
	Magic     string               `json:"magic"`
	Version   int                  `json:"version"`
	Config    Config               `json:"config"`
	Revision  uint64               `json:"revision"`
	Stamp     uint64               `json:"stamp"`
	SaveFloor uint64               `json:"save_floor"`
	Stats     Stats                `json:"stats"`
	LastPut   PutReceipt           `json:"last_put"`
	LastPush  PushReport           `json:"last_push"`
	LastPull  PullReport           `json:"last_pull"`
	LastMerge MergeReport          `json:"last_merge"`
	Accounts  []snapshotAccountDTO `json:"accounts"`
}

// NewCloudSaveMerge builds a usable, empty ledger with the given bounds.
func NewCloudSaveMerge(cfg Config) *CloudSaveMerge {
	return &CloudSaveMerge{
		cfg:      cfg,
		accounts: make(map[string]*accountRow),
	}
}

// Config returns the bounds the ledger was built with.
func (m *CloudSaveMerge) Config() Config {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive. MaxAccounts must not fall below the number of open accounts, but
// MaxSlots may fall below the slots an account already holds: those slots are
// kept, and only later writes that would add a slot above the new ceiling are
// refused.
func (m *CloudSaveMerge) Configure(cfg Config) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !validConfig(cfg) {
		m.stats.Rejects++
		return ErrConfig
	}
	if cfg.MaxAccounts < len(m.accounts) {
		m.stats.Rejects++
		return ErrConfig
	}
	m.cfg = cfg
	return nil
}

// Generation reports the current revision.
func (m *CloudSaveMerge) Generation() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.revision
}

// Account reports one open account.
func (m *CloudSaveMerge) Account(account string) (AccountView, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	acct := m.accounts[account]
	if acct == nil {
		return AccountView{}, false
	}
	return AccountView{
		Account:   acct.name,
		Slots:     acct.localCount,
		Remote:    acct.remoteCount,
		Conflicts: len(acct.conflicts),
		Revision:  acct.revision,
	}, true
}

// Accounts lists the open accounts in ascending identifier order.
func (m *CloudSaveMerge) Accounts() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	accounts := make([]string, 0, len(m.accounts))
	for account := range m.accounts {
		accounts = append(accounts, account)
	}
	sort.Strings(accounts)
	return accounts
}

// AccountCount reports how many accounts are open.
func (m *CloudSaveMerge) AccountCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.accounts)
}

// Slot reports one local slot.
func (m *CloudSaveMerge) Slot(account, slot string) (SlotView, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	acct := m.accounts[account]
	if acct == nil {
		return SlotView{}, false
	}
	entry, ok := findSlotEntry(acct, slot)
	if !ok || !versionExists(entry.Local) {
		return SlotView{}, false
	}
	return slotView(acct.name, entry, entry.Local), true
}

// Slots lists the local slots of one account in ascending name order.
func (m *CloudSaveMerge) Slots(account string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	acct := m.accounts[account]
	if acct == nil {
		return nil
	}
	slots := make([]string, 0, acct.localCount)
	for i := range acct.slots {
		if versionExists(acct.slots[i].Local) {
			slots = append(slots, acct.slots[i].Name)
		}
	}
	return slots
}

// RemoteSlot reports one slot as it currently stands on the remote side.
func (m *CloudSaveMerge) RemoteSlot(account, slot string) (SlotView, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	acct := m.accounts[account]
	if acct == nil {
		return SlotView{}, false
	}
	entry, ok := findSlotEntry(acct, slot)
	if !ok || !versionExists(entry.Remote) {
		return SlotView{}, false
	}
	return slotView(acct.name, entry, entry.Remote), true
}

// RemoteSlots lists the remote slots of one account in ascending name order.
func (m *CloudSaveMerge) RemoteSlots(account string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	acct := m.accounts[account]
	if acct == nil {
		return nil
	}
	slots := make([]string, 0, acct.remoteCount)
	for i := range acct.slots {
		if versionExists(acct.slots[i].Remote) {
			slots = append(slots, acct.slots[i].Name)
		}
	}
	return slots
}

// Conflicts lists, in ascending slot order, the conflict rows of one account.
// One slot holds at most one row; a later local write or drop clears it.
func (m *CloudSaveMerge) Conflicts(account string) []ConflictView {
	m.mu.Lock()
	defer m.mu.Unlock()
	acct := m.accounts[account]
	if acct == nil {
		return nil
	}
	conflicts := make([]ConflictView, 0, len(acct.conflicts))
	for i := range acct.slots {
		if row := acct.conflicts[acct.slots[i].Name]; row != nil {
			conflicts = append(conflicts, *row)
		}
	}
	return conflicts
}

// Summary reports the shape of the ledger.
func (m *CloudSaveMerge) Summary() Summary {
	m.mu.Lock()
	defer m.mu.Unlock()
	return Summary{
		Accounts:  len(m.accounts),
		Slots:     m.stats.Slots,
		Remote:    m.remoteSlots,
		Conflicts: m.stats.Conflicts,
		Revision:  m.revision,
	}
}

// Stats reports the counters of the ledger.
func (m *CloudSaveMerge) Stats() Stats {
	m.mu.Lock()
	defer m.mu.Unlock()
	stats := m.stats
	stats.Accounts = len(m.accounts)
	stats.Revision = m.revision
	return stats
}

// LastPut reports the most recent accepted local write.
func (m *CloudSaveMerge) LastPut() PutReceipt {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastPut
}

// LastPush reports the most recent accepted upload.
func (m *CloudSaveMerge) LastPush() PushReport {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastPush
}

// LastPull reports the most recent accepted download.
func (m *CloudSaveMerge) LastPull() PullReport {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastPull
}

// LastMerge reports the most recent accepted merge.
func (m *CloudSaveMerge) LastMerge() MergeReport {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastMerge
}

// OpenAccount opens one account with empty local and remote slot tables.
func (m *CloudSaveMerge) OpenAccount(account string) (AccountView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if account == "" {
		m.stats.Rejects++
		return AccountView{}, ErrArgument
	}
	if !validConfig(m.cfg) {
		m.stats.Rejects++
		return AccountView{}, ErrConfig
	}
	if _, exists := m.accounts[account]; exists {
		m.stats.Rejects++
		return AccountView{}, ErrDuplicateAccount
	}
	if len(m.accounts) >= m.cfg.MaxAccounts {
		m.stats.Rejects++
		return AccountView{}, ErrAccountLimit
	}

	acct := &accountRow{name: account}
	m.accounts[account] = acct
	m.revision++
	acct.revision = m.revision
	m.stats.Accounts = len(m.accounts)
	m.stats.Revision = m.revision
	return AccountView{Account: account, Revision: m.revision}, nil
}

// Put writes one slot on the local side. The slot must already exist or the
// account must still be below the slot ceiling. The write takes a fresh version
// stamp and clears the conflict row of that slot.
func (m *CloudSaveMerge) Put(account, slot string, value int64) (PutReceipt, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if account == "" {
		m.stats.Rejects++
		return PutReceipt{}, ErrArgument
	}
	if slot == "" {
		m.stats.Rejects++
		return PutReceipt{}, ErrArgument
	}
	acct := m.accounts[account]
	if acct == nil {
		m.stats.Rejects++
		return PutReceipt{}, ErrUnknownAccount
	}
	if !validConfig(m.cfg) {
		m.stats.Rejects++
		return PutReceipt{}, ErrConfig
	}

	index := findSlotIndex(acct.slots, slot)
	if index < len(acct.slots) && acct.slots[index].Name == slot {
		entry := &acct.slots[index]
		if !versionExists(entry.Local) {
			acct.localCount++
			m.stats.Slots++
		}
		m.stamp++
		entry.Local = slotVersion{Value: value, Stamp: m.stamp}
		if _, cleared := acct.conflicts[slot]; cleared {
			delete(acct.conflicts, slot)
			m.stats.Conflicts--
		}
	} else {
		if acct.localCount >= m.cfg.MaxSlots {
			m.stats.Rejects++
			return PutReceipt{}, ErrSlotLimit
		}
		m.stamp++
		entry := slotEntry{
			Name:  slot,
			Local: slotVersion{Value: value, Stamp: m.stamp},
		}
		acct.slots = append(acct.slots, slotEntry{})
		copy(acct.slots[index+1:], acct.slots[index:])
		acct.slots[index] = entry
		acct.localCount++
		m.stats.Slots++
	}

	m.revision++
	acct.revision = m.revision
	m.stats.Puts++
	m.stats.Scanned = 1
	m.stats.Revision = m.revision
	receiptSlot := acct.slots[findSlotIndex(acct.slots, slot)].Name
	receipt := PutReceipt{
		Account:  acct.name,
		Slot:     receiptSlot,
		Value:    value,
		Slots:    acct.localCount,
		Stamp:    m.stamp,
		Scanned:  1,
		Revision: m.revision,
	}
	m.lastPut = receipt
	return receipt, nil
}

// Drop removes one slot from both sides and clears its conflict row.
func (m *CloudSaveMerge) Drop(account, slot string) (SlotView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if account == "" {
		m.stats.Rejects++
		return SlotView{}, ErrArgument
	}
	if slot == "" {
		m.stats.Rejects++
		return SlotView{}, ErrArgument
	}
	acct := m.accounts[account]
	if acct == nil {
		m.stats.Rejects++
		return SlotView{}, ErrUnknownAccount
	}
	index := findSlotIndex(acct.slots, slot)
	if index == len(acct.slots) || acct.slots[index].Name != slot {
		m.stats.Rejects++
		return SlotView{}, ErrUnknownSlot
	}
	entry := acct.slots[index]
	view := droppedSlotView(acct.name, entry)

	if versionExists(entry.Local) {
		acct.localCount--
		m.stats.Slots--
	}
	if versionExists(entry.Remote) {
		acct.remoteCount--
		m.remoteSlots--
	}
	if _, cleared := acct.conflicts[entry.Name]; cleared {
		delete(acct.conflicts, entry.Name)
		m.stats.Conflicts--
	}

	copy(acct.slots[index:], acct.slots[index+1:])
	last := len(acct.slots) - 1
	acct.slots[last] = slotEntry{}
	acct.slots = acct.slots[:last]

	m.revision++
	acct.revision = m.revision
	m.stats.Drops++
	m.stats.Revision = m.revision
	return view, nil
}

// Push uploads every local slot to the remote side, keeping version stamps.
func (m *CloudSaveMerge) Push(account string) (PushReport, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if account == "" {
		m.stats.Rejects++
		return PushReport{}, ErrArgument
	}
	acct := m.accounts[account]
	if acct == nil {
		m.stats.Rejects++
		return PushReport{}, ErrUnknownAccount
	}

	pushed := 0
	for i := range acct.slots {
		entry := &acct.slots[i]
		if !versionExists(entry.Local) {
			continue
		}
		if !versionExists(entry.Remote) {
			acct.remoteCount++
			m.remoteSlots++
		}
		entry.Remote = entry.Local
		pushed++
	}

	scanned := maxInt(1, len(acct.slots))
	m.revision++
	acct.revision = m.revision
	m.stats.Pushes++
	m.stats.Scanned = scanned
	m.stats.Revision = m.revision
	report := PushReport{
		Account:  acct.name,
		Pushed:   pushed,
		Slots:    acct.localCount,
		Scanned:  scanned,
		Revision: m.revision,
	}
	m.lastPush = report
	return report, nil
}

// Pull downloads every remote slot to the local side under fresh version
// stamps, so the downloaded values become the newest local versions.
func (m *CloudSaveMerge) Pull(account string) (PullReport, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if account == "" {
		m.stats.Rejects++
		return PullReport{}, ErrArgument
	}
	acct := m.accounts[account]
	if acct == nil {
		m.stats.Rejects++
		return PullReport{}, ErrUnknownAccount
	}

	pulled := 0
	for i := range acct.slots {
		entry := &acct.slots[i]
		if !versionExists(entry.Remote) {
			continue
		}
		if !versionExists(entry.Local) {
			acct.localCount++
			m.stats.Slots++
		}
		m.stamp++
		entry.Local = slotVersion{
			Value: entry.Remote.Value,
			Stamp: m.stamp,
		}
		pulled++
	}

	scanned := maxInt(1, len(acct.slots))
	m.revision++
	acct.revision = m.revision
	m.stats.Pulls++
	m.stats.Scanned = scanned
	m.stats.Revision = m.revision
	report := PullReport{
		Account:  acct.name,
		Pulled:   pulled,
		Slots:    acct.localCount,
		Scanned:  scanned,
		Revision: m.revision,
	}
	m.lastPull = report
	return report, nil
}

// Merge reconciles the two sides slot by slot. A slot present on one side only
// is copied to the other; a slot present on both with different values is a
// conflict resolved in favour of the higher version stamp, ties broken by the
// higher value, and the winner is written to both sides. Each conflicted slot
// keeps exactly one conflict row, replaced rather than appended when the same
// slot conflicts again.
func (m *CloudSaveMerge) Merge(account string) (MergeReport, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if account == "" {
		m.stats.Rejects++
		return MergeReport{}, ErrArgument
	}
	acct := m.accounts[account]
	if acct == nil {
		m.stats.Rejects++
		return MergeReport{}, ErrUnknownAccount
	}

	compared := 0
	merged := 0
	conflicts := 0
	for i := range acct.slots {
		entry := &acct.slots[i]
		hasLocal := versionExists(entry.Local)
		hasRemote := versionExists(entry.Remote)

		switch {
		case hasLocal && hasRemote:
			compared++
			if entry.Local.Value == entry.Remote.Value {
				continue
			}

			localBefore := entry.Local
			remoteBefore := entry.Remote
			winner := "local"
			winningVersion := localBefore
			if remoteBefore.Stamp > localBefore.Stamp ||
				(remoteBefore.Stamp == localBefore.Stamp && remoteBefore.Value > localBefore.Value) {
				winner = "remote"
				winningVersion = remoteBefore
			}

			entry.Local = winningVersion
			entry.Remote = winningVersion
			if acct.conflicts == nil {
				acct.conflicts = make(map[string]*ConflictView)
			}
			if _, existed := acct.conflicts[entry.Name]; !existed {
				m.stats.Conflicts++
			}
			acct.conflicts[entry.Name] = &ConflictView{
				Account: acct.name,
				Slot:    entry.Name,
				Local:   localBefore.Value,
				Remote:  remoteBefore.Value,
				Winner:  winner,
			}
			conflicts++
			merged++

		case hasLocal && !hasRemote:
			entry.Remote = entry.Local
			acct.remoteCount++
			m.remoteSlots++
			merged++

		case !hasLocal && hasRemote:
			entry.Local = entry.Remote
			acct.localCount++
			m.stats.Slots++
			merged++
		}
	}

	scanned := maxInt(1, len(acct.slots))
	m.revision++
	acct.revision = m.revision
	m.stats.Merges++
	m.stats.Compared += int64(compared)
	m.stats.Scanned = scanned
	m.stats.Revision = m.revision
	report := MergeReport{
		Account:   acct.name,
		Compared:  compared,
		Merged:    merged,
		Conflicts: conflicts,
		Scanned:   scanned,
		Revision:  m.revision,
	}
	m.lastMerge = report
	return report, nil
}

// Snapshot exports the accounts, both slot tables, the conflict rows and the
// save generation as opaque bytes.
func (m *CloudSaveMerge) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	file := m.snapshotLocked()
	data, err := json.Marshal(file)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSnapshot, err)
	}
	return data, nil
}

// Restore replaces the whole ledger with one exported earlier. The bounds of
// the snapshot are restored with it, including a slot ceiling that is smaller
// than the slots the accounts already hold; the slot index is kept unchanged.
// A malformed payload, or one whose save generation is older than the
// generation already reached, is rejected atomically.
func (m *CloudSaveMerge) Restore(data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	file, err := decodeSnapshot(data)
	if err != nil {
		m.stats.Rejects++
		return err
	}
	if file.Revision < m.revision {
		m.stats.Rejects++
		return fmt.Errorf("%w: snapshot generation %d predates current %d",
			ErrStaleSnapshot, file.Revision, m.revision)
	}

	accounts, localSlots, remoteSlots, conflictRows := materializeSnapshot(file)
	m.cfg = file.Config
	m.revision = file.Revision
	m.stamp = file.Stamp
	m.saveFloor = file.Revision
	m.accounts = accounts
	m.lastPut = file.LastPut
	m.lastPush = file.LastPush
	m.lastPull = file.LastPull
	m.lastMerge = file.LastMerge
	m.stats = file.Stats
	m.stats.Restores++
	m.stats.Accounts = len(accounts)
	m.stats.Slots = localSlots
	m.remoteSlots = remoteSlots
	m.stats.Conflicts = conflictRows
	m.stats.Revision = m.revision
	return nil
}

// Validate checks the internal consistency of the ledger.
func (m *CloudSaveMerge) Validate() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !validConfig(m.cfg) {
		return fmt.Errorf("%w: configuration bounds must be positive", ErrConfig)
	}
	if len(m.accounts) != m.stats.Accounts {
		return fmt.Errorf("%w: account index has %d accounts but stats report %d",
			ErrInvariant, len(m.accounts), m.stats.Accounts)
	}

	totalLocal := 0
	totalRemote := 0
	totalConflicts := 0
	for accountName, acct := range m.accounts {
		if acct == nil || acct.name != accountName {
			return fmt.Errorf("%w: account index entry is corrupt", ErrInvariant)
		}
		if acct.revision > m.revision {
			return fmt.Errorf("%w: account %s revision is ahead of the ledger", ErrInvariant, accountName)
		}

		localCount := 0
		remoteCount := 0
		previous := ""
		for index := range acct.slots {
			entry := &acct.slots[index]
			if entry.Name == "" {
				return fmt.Errorf("%w: empty slot name in account %s", ErrInvariant, accountName)
			}
			if index > 0 && entry.Name <= previous {
				return fmt.Errorf("%w: slot index for account %s is not sorted and unique", ErrInvariant, accountName)
			}
			previous = entry.Name
			if !versionExists(entry.Local) && !versionExists(entry.Remote) {
				return fmt.Errorf("%w: slot %s/%s has no version", ErrInvariant, accountName, entry.Name)
			}
			if versionExists(entry.Local) {
				localCount++
				if entry.Local.Stamp == 0 || entry.Local.Stamp > m.stamp {
					return fmt.Errorf("%w: local stamp for %s/%s is outside the version counter", ErrInvariant, accountName, entry.Name)
				}
			}
			if versionExists(entry.Remote) {
				remoteCount++
				if entry.Remote.Stamp == 0 || entry.Remote.Stamp > m.stamp {
					return fmt.Errorf("%w: remote stamp for %s/%s is outside the version counter", ErrInvariant, accountName, entry.Name)
				}
			}
		}
		if localCount != acct.localCount {
			return fmt.Errorf("%w: account %s local count %d does not match index %d", ErrInvariant, accountName, acct.localCount, localCount)
		}
		if remoteCount != acct.remoteCount {
			return fmt.Errorf("%w: account %s remote count %d does not match index %d", ErrInvariant, accountName, acct.remoteCount, remoteCount)
		}
		conflictCount := len(acct.conflicts)
		for slotName, conflict := range acct.conflicts {
			index := findSlotIndex(acct.slots, slotName)
			if index >= len(acct.slots) || acct.slots[index].Name != slotName {
				return fmt.Errorf("%w: conflict row for account %s points at unknown slot %s", ErrInvariant, accountName, slotName)
			}
			if conflict.Account != acct.name || conflict.Slot != slotName {
				return fmt.Errorf("%w: conflict row does not match its slot index", ErrInvariant)
			}
			if conflict.Winner != "local" && conflict.Winner != "remote" {
				return fmt.Errorf("%w: conflict winner %q is invalid", ErrInvariant, conflict.Winner)
			}
		}
		totalLocal += localCount
		totalRemote += remoteCount
		totalConflicts += conflictCount
	}
	if totalLocal != m.stats.Slots {
		return fmt.Errorf("%w: local slot total %d does not match stats %d", ErrInvariant, totalLocal, m.stats.Slots)
	}
	if totalRemote != m.remoteSlots {
		return fmt.Errorf("%w: remote slot total %d does not match ledger count %d", ErrInvariant, totalRemote, m.remoteSlots)
	}
	if totalConflicts != m.stats.Conflicts {
		return fmt.Errorf("%w: conflict total %d does not match stats %d", ErrInvariant, totalConflicts, m.stats.Conflicts)
	}
	return nil
}

func validConfig(cfg Config) bool {
	return cfg.MaxAccounts > 0 && cfg.MaxSlots > 0 && cfg.MaxScan > 0
}

func findSlotIndex(slots []slotEntry, slot string) int {
	return sort.Search(len(slots), func(i int) bool {
		return slots[i].Name >= slot
	})
}

func findSlotEntry(acct *accountRow, slot string) (*slotEntry, bool) {
	index := findSlotIndex(acct.slots, slot)
	if index >= len(acct.slots) || acct.slots[index].Name != slot {
		return nil, false
	}
	return &acct.slots[index], true
}

func slotView(account string, entry *slotEntry, version slotVersion) SlotView {
	return SlotView{
		Account: account,
		Slot:    entry.Name,
		Value:   version.Value,
		Stamp:   version.Stamp,
		Synced:  versionExists(entry.Local) && versionExists(entry.Remote) && entry.Local.Value == entry.Remote.Value,
	}
}

func droppedSlotView(account string, entry slotEntry) SlotView {
	version := entry.Local
	if !versionExists(version) {
		version = entry.Remote
	}
	return SlotView{
		Account: account,
		Slot:    entry.Name,
		Value:   version.Value,
		Stamp:   version.Stamp,
		Synced:  versionExists(entry.Local) && versionExists(entry.Remote) && entry.Local.Value == entry.Remote.Value,
	}
}

func versionExists(version slotVersion) bool {
	return version.Stamp != 0
}

func maxInt(left, right int) int {
	if left > right {
		return left
	}
	return right
}

func versionDTO(version slotVersion) snapshotVersionDTO {
	return snapshotVersionDTO{Value: version.Value, Stamp: version.Stamp, Present: versionExists(version)}
}

func versionFromDTO(version snapshotVersionDTO) slotVersion {
	return slotVersion{Value: version.Value, Stamp: version.Stamp}
}

func (m *CloudSaveMerge) snapshotLocked() snapshotFileDTO {
	accountNames := make([]string, 0, len(m.accounts))
	for accountName := range m.accounts {
		accountNames = append(accountNames, accountName)
	}
	sort.Strings(accountNames)

	file := snapshotFileDTO{
		Magic:     snapshotMagic,
		Version:   snapshotVersion,
		Config:    m.cfg,
		Revision:  m.revision,
		Stamp:     m.stamp,
		SaveFloor: m.saveFloor,
		Stats:     m.stats,
		LastPut:   m.lastPut,
		LastPush:  m.lastPush,
		LastPull:  m.lastPull,
		LastMerge: m.lastMerge,
		Accounts:  make([]snapshotAccountDTO, 0, len(accountNames)),
	}

	totalLocal := 0
	totalRemote := 0
	totalConflicts := 0
	for _, accountName := range accountNames {
		acct := m.accounts[accountName]
		accountDTO := snapshotAccountDTO{
			Name:     acct.name,
			Revision: acct.revision,
			Slots:    make([]snapshotSlotDTO, 0, len(acct.slots)),
		}
		for i := range acct.slots {
			entry := &acct.slots[i]
			if versionExists(entry.Local) {
				totalLocal++
			}
			if versionExists(entry.Remote) {
				totalRemote++
			}
			slotDTO := snapshotSlotDTO{
				Name:   entry.Name,
				Local:  versionDTO(entry.Local),
				Remote: versionDTO(entry.Remote),
			}
			if conflict := acct.conflicts[entry.Name]; conflict != nil {
				totalConflicts++
				conflictCopy := *conflict
				slotDTO.Conflict = &conflictCopy
			}
			accountDTO.Slots = append(accountDTO.Slots, slotDTO)
		}
		file.Accounts = append(file.Accounts, accountDTO)
	}
	file.Stats.Accounts = len(accountNames)
	file.Stats.Slots = totalLocal
	file.Stats.Conflicts = totalConflicts
	file.Stats.Revision = m.revision
	return file
}

func decodeSnapshot(data []byte) (*snapshotFileDTO, error) {
	var file snapshotFileDTO
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: empty payload", ErrSnapshot)
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSnapshot, err)
	}
	if file.Magic != snapshotMagic || file.Version != snapshotVersion {
		return nil, fmt.Errorf("%w: unsupported snapshot header", ErrSnapshot)
	}
	if err := validateSnapshot(&file); err != nil {
		return nil, err
	}
	return &file, nil
}

func validateSnapshot(file *snapshotFileDTO) error {
	if !validConfig(file.Config) {
		return fmt.Errorf("%w: snapshot config bounds must be positive", ErrSnapshot)
	}
	seenAccounts := make(map[string]struct{}, len(file.Accounts))
	for _, account := range file.Accounts {
		if account.Name == "" {
			return fmt.Errorf("%w: empty account identifier", ErrSnapshot)
		}
		if _, exists := seenAccounts[account.Name]; exists {
			return fmt.Errorf("%w: duplicate account %q", ErrSnapshot, account.Name)
		}
		seenAccounts[account.Name] = struct{}{}
		if account.Revision > file.Revision {
			return fmt.Errorf("%w: account %q revision is ahead of snapshot", ErrSnapshot, account.Name)
		}

		previous := ""
		seenSlots := make(map[string]struct{}, len(account.Slots))
		for index, slot := range account.Slots {
			if slot.Name == "" {
				return fmt.Errorf("%w: empty slot identifier in account %q", ErrSnapshot, account.Name)
			}
			if index > 0 && slot.Name <= previous {
				return fmt.Errorf("%w: slot index for account %q is not sorted and unique", ErrSnapshot, account.Name)
			}
			previous = slot.Name
			if _, exists := seenSlots[slot.Name]; exists {
				return fmt.Errorf("%w: duplicate slot %q/%q", ErrSnapshot, account.Name, slot.Name)
			}
			seenSlots[slot.Name] = struct{}{}
			if !slot.Local.Present && !slot.Remote.Present {
				return fmt.Errorf("%w: slot %q/%q has no version", ErrSnapshot, account.Name, slot.Name)
			}
			if slot.Local.Present && (slot.Local.Stamp == 0 || slot.Local.Stamp > file.Stamp) {
				return fmt.Errorf("%w: invalid local stamp for %q/%q", ErrSnapshot, account.Name, slot.Name)
			}
			if slot.Remote.Present && (slot.Remote.Stamp == 0 || slot.Remote.Stamp > file.Stamp) {
				return fmt.Errorf("%w: invalid remote stamp for %q/%q", ErrSnapshot, account.Name, slot.Name)
			}
			if slot.Conflict != nil {
				conflict := slot.Conflict
				if conflict.Account != account.Name || conflict.Slot != slot.Name {
					return fmt.Errorf("%w: conflict row does not match slot index", ErrSnapshot)
				}
				if conflict.Winner != "local" && conflict.Winner != "remote" {
					return fmt.Errorf("%w: invalid conflict winner", ErrSnapshot)
				}
			}
		}
	}
	return nil
}

func materializeSnapshot(file *snapshotFileDTO) (map[string]*accountRow, int, int, int) {
	accounts := make(map[string]*accountRow, len(file.Accounts))
	localSlots := 0
	remoteSlots := 0
	conflictRows := 0
	for _, accountDTO := range file.Accounts {
		acct := &accountRow{name: accountDTO.Name, revision: accountDTO.Revision}
		acct.slots = make([]slotEntry, 0, len(accountDTO.Slots))
		if anyConflict(accountDTO.Slots) {
			acct.conflicts = make(map[string]*ConflictView)
		}
		for _, slotDTO := range accountDTO.Slots {
			entry := slotEntry{
				Name:   slotDTO.Name,
				Local:  versionFromDTO(slotDTO.Local),
				Remote: versionFromDTO(slotDTO.Remote),
			}
			if slotDTO.Conflict != nil {
				conflict := *slotDTO.Conflict
				acct.conflicts[slotDTO.Name] = &conflict
				conflictRows++
			}
			if versionExists(entry.Local) {
				acct.localCount++
				localSlots++
			}
			if versionExists(entry.Remote) {
				acct.remoteCount++
				remoteSlots++
			}
			acct.slots = append(acct.slots, entry)
		}
		accounts[accountDTO.Name] = acct
	}
	return accounts, localSlots, remoteSlots, conflictRows
}

func anyConflict(slots []snapshotSlotDTO) bool {
	for i := range slots {
		if slots[i].Conflict != nil {
			return true
		}
	}
	return false
}
