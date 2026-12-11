package task

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"sort"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the password vault ledger.
var (
	ErrConfig          = errors.New("invalid vault config")
	ErrArgument        = errors.New("invalid vault argument")
	ErrUnknownEntry    = errors.New("unknown vault entry")
	ErrVersion         = errors.New("entry version is not newer")
	ErrKeyEpoch        = errors.New("entry key epoch does not match the vault")
	ErrEntryLimit      = errors.New("vault entry table full")
	ErrUnknownDevice   = errors.New("unknown vault device")
	ErrDuplicateDevice = errors.New("vault device already registered")
	ErrDeviceLimit     = errors.New("vault device table full")
	ErrUnknownTicket   = errors.New("unknown sync ticket")
	ErrDuplicateTicket = errors.New("device already has an open sync")
	ErrTicketClosed    = errors.New("sync ticket already closed")
	ErrStageLimit      = errors.New("sync ticket stage table full")
	ErrDuplicateStage  = errors.New("entry already staged on the ticket")
	ErrKeyOrder        = errors.New("vault key epoch must advance one step")
	ErrKeyHistory      = errors.New("vault key history full")
	ErrSnapshot        = errors.New("malformed vault snapshot")
	ErrInvariant       = errors.New("vault ledger invariant violated")
)

// Config bounds one password vault ledger. Every bound must be positive.
type Config struct {
	MaxEntries    int // entries, including tombstones, the vault may hold
	MaxDevices    int // devices that may be registered at once
	MaxKeyHistory int // key epochs the vault may retain
	MaxStaged     int // entries one sync ticket may stage
	MaxScan       int // entries one operation may inspect
}

// KeyView reports one vault key epoch.
type KeyView struct {
	KeyEpoch uint64
	Entries  int
	Active   bool
}

// EntryView reports one vault entry.
type EntryView struct {
	Entry    string
	Version  uint64
	KeyEpoch uint64
	Cipher   int
	Deleted  bool
}

// PutReceipt is the outcome of one accepted write, delete or merge.
type PutReceipt struct {
	Entry    string
	Version  uint64
	KeyEpoch uint64
	Deleted  bool
	Merged   bool
	Conflict bool
	Scanned  int
	Revision uint64
}

// DeviceView reports one sync device.
type DeviceView struct {
	Device string
	Syncs  int
	Epoch  uint64
}

// SyncTicket is one prepared device synchronisation.
type SyncTicket struct {
	Ticket   string
	Device   string
	KeyEpoch uint64
	Base     uint64
}

// StageView reports one entry staged on a sync ticket.
type StageView struct {
	Ticket   string
	Entry    string
	Version  uint64
	KeyEpoch uint64
	Deleted  bool
}

// SyncReceipt is the outcome of one committed synchronisation.
type SyncReceipt struct {
	Device    string
	Applied   int
	Conflicts int
	Scanned   int
	Revision  uint64
}

// RotateReport describes one accepted key rotation.
type RotateReport struct {
	KeyEpoch uint64
	Entries  int
	Scanned  int
	Revision uint64
}

// Summary reports the shape of the vault.
type Summary struct {
	Entries   int
	Devices   int
	Conflicts int
	Staged    int
	Keys      int
	Revision  uint64
}

// Stats counts the activity of one vault.
type Stats struct {
	Puts        int64
	Deletes     int64
	Merges      int64
	Rotations   int64
	Syncs       int64
	Stages      int64
	Conflicts   int64
	Rejected    int64
	Restores    int64
	EntriesHeld int
	DevicesHeld int
	StagedHeld  int
	KeysHeld    int
	Scanned     int
	Revision    uint64
}

// keyRow keeps one vault key epoch and its entry count.
type keyRow struct {
	keyEpoch uint64
	entries  int
	active   bool
}

// entryRow keeps one encrypted vault entry.
type entryRow struct {
	entry    string
	version  uint64
	keyEpoch uint64
	cipher   []byte
	deleted  bool
}

// deviceRow keeps one registered sync device.
type deviceRow struct {
	device string
	syncs  int
	epoch  uint64
}

// stagedRow keeps one entry staged on an open sync ticket.
type stagedRow struct {
	entry   string
	version uint64
	cipher  []byte
	deleted bool
}

// ticketRow keeps one open device synchronisation.
type ticketRow struct {
	ticket   string
	device   string
	keyEpoch uint64
	base     uint64
	staged   map[string]*stagedRow
	open     bool
}

// VaultLedger arbitrates the entry table and the device sync table. The entry
// side keeps versions, key epochs and ciphertext; the device side keeps
// registered devices, version cursors and the two-step sync tickets. Both sides
// share one entry cap, one device cap, one key-history cap, one revision and one
// set of counters.
type VaultLedger struct {
	cfg Config

	mu            sync.Mutex
	revision      uint64
	keyEpoch      uint64
	keys          map[uint64]*keyRow
	entries       map[string]*entryRow
	devices       map[string]*deviceRow
	tickets       map[string]*ticketRow
	openByDevice  map[string]string
	conflicts     map[string]bool
	nextTicket    uint64
	lastPut       PutReceipt
	lastSync      SyncReceipt
	lastRotate    RotateReport
	stats         Stats
	snapshotCache []byte
}

// NewVaultLedger builds an empty vault with the given bounds. The vault starts
// on key epoch one with no entries and no devices.
func NewVaultLedger(cfg Config) *VaultLedger {
	ledger := &VaultLedger{
		cfg:          cfg,
		keyEpoch:     1,
		keys:         make(map[uint64]*keyRow),
		entries:      make(map[string]*entryRow),
		devices:      make(map[string]*deviceRow),
		tickets:      make(map[string]*ticketRow),
		openByDevice: make(map[string]string),
		conflicts:    make(map[string]bool),
	}
	ledger.keys[1] = &keyRow{keyEpoch: 1, active: true}
	return ledger
}

// Config returns the bounds the vault was built with.
func (v *VaultLedger) Config() Config {
	return v.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and must not fall below the entries, devices, keys or staged entries
// the vault already holds. A rejected configuration leaves the previous bounds
// untouched.
func (v *VaultLedger) Configure(cfg Config) error {
	return v.applyConfigure(cfg)
}

// Generation reports the current revision of the whole vault.
func (v *VaultLedger) Generation() uint64 {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.revision
}

// CurrentKeyEpoch reports the key epoch new writes must use.
func (v *VaultLedger) CurrentKeyEpoch() uint64 {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.keyEpoch
}

// KeyCount reports how many key epochs the vault retains.
func (v *VaultLedger) KeyCount() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return len(v.keys)
}

// Keys lists the retained key epochs in ascending order.
func (v *VaultLedger) Keys() []KeyView {
	v.mu.Lock()
	defer v.mu.Unlock()
	epochs := make([]uint64, 0, len(v.keys))
	for epoch := range v.keys {
		epochs = append(epochs, epoch)
	}
	sort.Slice(epochs, func(i, j int) bool { return epochs[i] < epochs[j] })
	views := make([]KeyView, 0, len(epochs))
	for _, epoch := range epochs {
		views = append(views, v.keyView(v.keys[epoch]))
	}
	return views
}

// KeyAt reports one retained key epoch.
func (v *VaultLedger) KeyAt(keyEpoch uint64) (KeyView, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	row, ok := v.keys[keyEpoch]
	if !ok {
		return KeyView{}, false
	}
	return v.keyView(row), true
}

// RotateVaultKey installs the next vault key epoch. The requested epoch must
// follow the current one by exactly one step and the key history must still
// have room. Existing entries keep their epoch and become stale for writes.
func (v *VaultLedger) RotateVaultKey(next uint64) (RotateReport, error) {
	return v.rotateKey(next)
}

// EntryCount reports how many entries, including tombstones, the vault holds.
func (v *VaultLedger) EntryCount() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return len(v.entries)
}

// Entries lists the held entry identifiers in ascending order.
func (v *VaultLedger) Entries() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	ids := make([]string, 0, len(v.entries))
	for id := range v.entries {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// GetEntry reports one vault entry.
func (v *VaultLedger) GetEntry(entry string) (EntryView, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	row, ok := v.entries[entry]
	if !ok {
		return EntryView{}, false
	}
	return entryView(row), true
}

// PutEntry writes one encrypted entry at a newer version. The entry identifier
// and the ciphertext must be non-empty, the version must be positive and newer
// than the held one, the key epoch must equal the current vault epoch and the
// entry table must still have room for a new identifier.
func (v *VaultLedger) PutEntry(entry string, version uint64, keyEpoch uint64, cipher []byte) (PutReceipt, error) {
	return v.putEntry(entry, version, keyEpoch, cipher)
}

// DeleteEntry writes one tombstone at a newer version. The same version, key
// epoch and capacity rules as a normal write apply.
func (v *VaultLedger) DeleteEntry(entry string, version uint64, keyEpoch uint64) (PutReceipt, error) {
	return v.deleteEntry(entry, version, keyEpoch)
}

// MergeEntry merges one remote entry. A newer version is applied; an equal
// version with identical ciphertext is a no-op; an equal version with different
// ciphertext or an older version keeps the local copy and records a conflict.
func (v *VaultLedger) MergeEntry(entry string, version uint64, keyEpoch uint64, cipher []byte) (PutReceipt, error) {
	return v.mergeEntry(entry, version, keyEpoch, cipher)
}

// Conflicts lists, in ascending order, the entries whose merge kept the local
// copy.
func (v *VaultLedger) Conflicts() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	ids := make([]string, 0, len(v.conflicts))
	for id := range v.conflicts {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// RegisterDevice registers one sync device. The identifier must be non-empty,
// unique and the device table must still have room.
func (v *VaultLedger) RegisterDevice(device string) (DeviceView, error) {
	return v.registerDevice(device)
}

// Device reports one registered device.
func (v *VaultLedger) Device(device string) (DeviceView, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	row, ok := v.devices[device]
	if !ok {
		return DeviceView{}, false
	}
	return deviceView(row), true
}

// Devices lists the registered devices in ascending identifier order.
func (v *VaultLedger) Devices() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	ids := make([]string, 0, len(v.devices))
	for id := range v.devices {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// BeginSync opens one two-step synchronisation for a device. The device must
// exist, the expected key epoch must equal the current vault epoch and the
// device must not already hold an open ticket. The ticket records the key epoch
// and the revision seen at open time.
func (v *VaultLedger) BeginSync(device string, expected uint64) (SyncTicket, error) {
	return v.beginSync(device, expected)
}

// StageEntry stages one encrypted entry on an open ticket. The ticket key epoch
// applies to the entry; the ciphertext must be non-empty and the stage table
// must still have room.
func (v *VaultLedger) StageEntry(ticket string, entry string, version uint64, cipher []byte) (StageView, error) {
	return v.stageEntry(ticket, entry, version, cipher)
}

// StageDelete stages one tombstone on an open ticket.
func (v *VaultLedger) StageDelete(ticket string, entry string, version uint64) (StageView, error) {
	return v.stageDelete(ticket, entry, version)
}

// CommitSync applies every staged entry. The ticket must still be open, the
// vault key epoch must still equal the ticket epoch and every staged version
// must still be newer than the held one; otherwise the whole batch is rejected
// without a partial write.
func (v *VaultLedger) CommitSync(ticket string) (SyncReceipt, error) {
	return v.commitSync(ticket)
}

// AbortSync closes one open ticket without applying its staged entries.
func (v *VaultLedger) AbortSync(ticket string) error {
	return v.abortSync(ticket)
}

// Snapshot exports the whole vault as opaque bytes.
func (v *VaultLedger) Snapshot() ([]byte, error) {
	return v.snapshotBytes()
}

// Restore replaces the whole vault with one exported earlier. Bounds, revision,
// key epochs, entries, devices, conflicts and tickets are restored together. A
// payload whose key epoch is older than the epoch the target already holds is
// rejected as a whole; a malformed payload is rejected without a partial write.
func (v *VaultLedger) Restore(data []byte) error {
	return v.restoreSnapshot(data)
}

// Validate checks the internal consistency of the vault.
func (v *VaultLedger) Validate() error {
	return v.validateLedger()
}

// Summary reports the shape of the vault.
func (v *VaultLedger) Summary() Summary {
	v.mu.Lock()
	defer v.mu.Unlock()
	summary := Summary{
		Entries:   len(v.entries),
		Devices:   len(v.devices),
		Conflicts: len(v.conflicts),
		Keys:      len(v.keys),
		Revision:  v.revision,
	}
	for _, ticket := range v.tickets {
		if ticket.open {
			summary.Staged += len(ticket.staged)
		}
	}
	return summary
}

// Stats reports the counters of the vault.
func (v *VaultLedger) Stats() Stats {
	v.mu.Lock()
	defer v.mu.Unlock()
	stats := v.stats
	stats.EntriesHeld = len(v.entries)
	stats.DevicesHeld = len(v.devices)
	stats.StagedHeld = 0
	for _, ticket := range v.tickets {
		if ticket.open {
			stats.StagedHeld += len(ticket.staged)
		}
	}
	stats.KeysHeld = len(v.keys)
	stats.Revision = v.revision
	return stats
}

// LastPut reports the most recent accepted write, delete or merge.
func (v *VaultLedger) LastPut() PutReceipt {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.lastPut
}

// LastSync reports the most recent committed synchronisation.
func (v *VaultLedger) LastSync() SyncReceipt {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.lastSync
}

// LastRotate reports the most recent accepted key rotation.
func (v *VaultLedger) LastRotate() RotateReport {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.lastRotate
}

func (v *VaultLedger) keyView(row *keyRow) KeyView {
	return KeyView{KeyEpoch: row.keyEpoch, Entries: row.entries, Active: row.active}
}

func entryView(row *entryRow) EntryView {
	return EntryView{
		Entry:    row.entry,
		Version:  row.version,
		KeyEpoch: row.keyEpoch,
		Cipher:   len(row.cipher),
		Deleted:  row.deleted,
	}
}

func deviceView(row *deviceRow) DeviceView {
	return DeviceView{Device: row.device, Syncs: row.syncs, Epoch: row.epoch}
}

func sameCipher(left, right []byte) bool {
	return bytes.Equal(left, right)
}

const (
	snapshotMagic   = "PVL1"
	snapshotVersion = uint16(1)
)

type vaultState struct {
	cfg          Config
	revision     uint64
	keyEpoch     uint64
	nextTicket   uint64
	stats        Stats
	lastPut      PutReceipt
	lastSync     SyncReceipt
	lastRotate   RotateReport
	keys         map[uint64]*keyRow
	entries      map[string]*entryRow
	devices      map[string]*deviceRow
	tickets      map[string]*ticketRow
	openByDevice map[string]string
	conflicts    map[string]bool
}

type binWriter struct {
	buf []byte
	pos int
}

type binReader struct {
	data []byte
	pos  int
}

func validVaultConfig(cfg Config) bool {
	return cfg.MaxEntries > 0 &&
		cfg.MaxDevices > 0 &&
		cfg.MaxKeyHistory > 0 &&
		cfg.MaxStaged > 0 &&
		cfg.MaxScan > 0
}

func copyCipher(source []byte) []byte {
	if len(source) == 0 {
		return nil
	}
	copied := make([]byte, len(source))
	copy(copied, source)
	return copied
}

func (v *VaultLedger) bumpRevisionLocked() {
	v.revision++
	v.stats.Revision = v.revision
	v.snapshotCache = nil
}

func (v *VaultLedger) applyConfigure(cfg Config) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	v.stats.Scanned = 0
	if !validVaultConfig(cfg) {
		v.stats.Rejected++
		return ErrConfig
	}
	if cfg.MaxEntries < len(v.entries) ||
		cfg.MaxDevices < len(v.devices) ||
		cfg.MaxKeyHistory < len(v.keys) {
		v.stats.Rejected++
		return ErrConfig
	}
	for _, ticket := range v.tickets {
		if ticket.open && cfg.MaxStaged < len(ticket.staged) {
			v.stats.Rejected++
			return ErrConfig
		}
	}

	v.cfg = cfg
	v.snapshotCache = nil
	return nil
}

func (v *VaultLedger) rotateKey(next uint64) (RotateReport, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	v.stats.Scanned = 0
	if next == 0 {
		v.stats.Rejected++
		return RotateReport{}, ErrArgument
	}
	if next != v.keyEpoch+1 {
		v.stats.Rejected++
		return RotateReport{}, ErrKeyOrder
	}
	if len(v.keys) >= v.cfg.MaxKeyHistory {
		v.stats.Rejected++
		return RotateReport{}, ErrKeyHistory
	}

	previous := v.keyEpoch
	v.keys[previous].active = false
	v.keys[next] = &keyRow{keyEpoch: next, active: true}
	v.keyEpoch = next
	v.bumpRevisionLocked()
	v.stats.Rotations++

	report := RotateReport{
		KeyEpoch: next,
		Entries:  len(v.entries),
		Scanned:  0,
		Revision: v.revision,
	}
	v.lastRotate = report
	return report, nil
}

func (v *VaultLedger) putEntry(entry string, version, keyEpoch uint64, cipher []byte) (PutReceipt, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	v.stats.Scanned = 0
	if !validVaultConfig(v.cfg) {
		v.stats.Rejected++
		return PutReceipt{}, ErrConfig
	}
	if entry == "" || version == 0 || len(cipher) == 0 {
		v.stats.Rejected++
		return PutReceipt{}, ErrArgument
	}
	if keyEpoch != v.keyEpoch {
		v.stats.Rejected++
		return PutReceipt{}, ErrKeyEpoch
	}

	row, exists := v.entries[entry]
	scanned := 0
	if exists {
		scanned = 1
		v.stats.Scanned = scanned
		if version <= row.version {
			v.stats.Rejected++
			return PutReceipt{}, ErrVersion
		}
	} else if len(v.entries) >= v.cfg.MaxEntries {
		v.stats.Rejected++
		return PutReceipt{}, ErrEntryLimit
	}

	if exists {
		row.version = version
		row.keyEpoch = keyEpoch
		row.cipher = copyCipher(cipher)
		row.deleted = false
	} else {
		v.entries[entry] = &entryRow{
			entry:    entry,
			version:  version,
			keyEpoch: keyEpoch,
			cipher:   copyCipher(cipher),
		}
	}

	v.keys[keyEpoch].entries++
	v.bumpRevisionLocked()
	v.stats.Puts++
	v.stats.Scanned = scanned

	receipt := PutReceipt{
		Entry:    entry,
		Version:  version,
		KeyEpoch: keyEpoch,
		Scanned:  scanned,
		Revision: v.revision,
	}
	v.lastPut = receipt
	return receipt, nil
}

func (v *VaultLedger) deleteEntry(entry string, version, keyEpoch uint64) (PutReceipt, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	v.stats.Scanned = 0
	if !validVaultConfig(v.cfg) {
		v.stats.Rejected++
		return PutReceipt{}, ErrConfig
	}
	if entry == "" || version == 0 {
		v.stats.Rejected++
		return PutReceipt{}, ErrArgument
	}
	if keyEpoch != v.keyEpoch {
		v.stats.Rejected++
		return PutReceipt{}, ErrKeyEpoch
	}

	row, exists := v.entries[entry]
	if !exists {
		v.stats.Rejected++
		return PutReceipt{}, ErrUnknownEntry
	}
	v.stats.Scanned = 1
	if version <= row.version {
		v.stats.Rejected++
		return PutReceipt{}, ErrVersion
	}

	row.version = version
	row.keyEpoch = keyEpoch
	row.cipher = nil
	row.deleted = true

	v.keys[keyEpoch].entries++
	v.bumpRevisionLocked()
	v.stats.Deletes++

	receipt := PutReceipt{
		Entry:    entry,
		Version:  version,
		KeyEpoch: keyEpoch,
		Deleted:  true,
		Scanned:  1,
		Revision: v.revision,
	}
	v.lastPut = receipt
	return receipt, nil
}

func (v *VaultLedger) mergeEntry(entry string, version, keyEpoch uint64, cipher []byte) (PutReceipt, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	v.stats.Scanned = 0
	if !validVaultConfig(v.cfg) {
		v.stats.Rejected++
		return PutReceipt{}, ErrConfig
	}
	if entry == "" || version == 0 || len(cipher) == 0 {
		v.stats.Rejected++
		return PutReceipt{}, ErrArgument
	}
	if keyEpoch != v.keyEpoch {
		v.stats.Rejected++
		return PutReceipt{}, ErrKeyEpoch
	}

	row, exists := v.entries[entry]
	if !exists {
		if len(v.entries) >= v.cfg.MaxEntries {
			v.stats.Rejected++
			return PutReceipt{}, ErrEntryLimit
		}

		v.entries[entry] = &entryRow{
			entry:    entry,
			version:  version,
			keyEpoch: keyEpoch,
			cipher:   copyCipher(cipher),
		}
		v.keys[keyEpoch].entries++
		v.bumpRevisionLocked()
		v.stats.Merges++

		receipt := PutReceipt{
			Entry:    entry,
			Version:  version,
			KeyEpoch: keyEpoch,
			Revision: v.revision,
		}
		v.lastPut = receipt
		return receipt, nil
	}

	v.stats.Scanned = 1
	if version > row.version {
		row.version = version
		row.keyEpoch = keyEpoch
		row.cipher = copyCipher(cipher)
		row.deleted = false
		delete(v.conflicts, entry)

		v.keys[keyEpoch].entries++
		v.bumpRevisionLocked()
		v.stats.Merges++

		receipt := PutReceipt{
			Entry:    entry,
			Version:  version,
			KeyEpoch: keyEpoch,
			Merged:   true,
			Revision: v.revision,
		}
		v.lastPut = receipt
		return receipt, nil
	}

	if version == row.version && bytes.Equal(cipher, row.cipher) {
		receipt := PutReceipt{
			Entry:    entry,
			Version:  row.version,
			KeyEpoch: row.keyEpoch,
			Revision: v.revision,
		}
		v.lastPut = receipt
		v.snapshotCache = nil
		return receipt, nil
	}

	v.conflicts[entry] = true
	v.bumpRevisionLocked()
	v.stats.Conflicts++

	receipt := PutReceipt{
		Entry:    entry,
		Version:  row.version,
		KeyEpoch: row.keyEpoch,
		Conflict: true,
		Revision: v.revision,
	}
	v.lastPut = receipt
	return receipt, nil
}

func (v *VaultLedger) registerDevice(device string) (DeviceView, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	v.stats.Scanned = 0
	if device == "" {
		v.stats.Rejected++
		return DeviceView{}, ErrArgument
	}
	if _, exists := v.devices[device]; exists {
		v.stats.Rejected++
		return DeviceView{}, ErrDuplicateDevice
	}
	if len(v.devices) >= v.cfg.MaxDevices {
		v.stats.Rejected++
		return DeviceView{}, ErrDeviceLimit
	}

	row := &deviceRow{device: device}
	v.devices[device] = row
	v.bumpRevisionLocked()
	return deviceView(row), nil
}

func (v *VaultLedger) beginSync(device string, expected uint64) (SyncTicket, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	v.stats.Scanned = 0
	if device == "" {
		v.stats.Rejected++
		return SyncTicket{}, ErrArgument
	}
	if _, exists := v.devices[device]; !exists {
		v.stats.Rejected++
		return SyncTicket{}, ErrUnknownDevice
	}
	if expected != v.keyEpoch {
		v.stats.Rejected++
		return SyncTicket{}, ErrKeyEpoch
	}
	if ticketID, exists := v.openByDevice[device]; exists {
		_ = ticketID
		v.stats.Rejected++
		return SyncTicket{}, ErrDuplicateTicket
	}

	v.nextTicket++
	ticketID := fmt.Sprintf("sync-%d", v.nextTicket)
	ticket := &ticketRow{
		ticket:   ticketID,
		device:   device,
		keyEpoch: v.keyEpoch,
		base:     v.revision,
		staged:   make(map[string]*stagedRow),
		open:     true,
	}
	v.tickets[ticketID] = ticket
	v.openByDevice[device] = ticketID
	v.snapshotCache = nil

	return SyncTicket{
		Ticket:   ticketID,
		Device:   device,
		KeyEpoch: v.keyEpoch,
		Base:     v.revision,
	}, nil
}

func (v *VaultLedger) stageEntry(ticketID, entry string, version uint64, cipher []byte) (StageView, error) {
	return v.stage(ticketID, entry, version, cipher, false)
}

func (v *VaultLedger) stageDelete(ticketID, entry string, version uint64) (StageView, error) {
	return v.stage(ticketID, entry, version, nil, true)
}

func (v *VaultLedger) stage(ticketID, entry string, version uint64, cipher []byte, deleted bool) (StageView, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	v.stats.Scanned = 0
	ticket, exists := v.tickets[ticketID]
	if !exists {
		v.stats.Rejected++
		return StageView{}, ErrUnknownTicket
	}
	if !ticket.open {
		v.stats.Rejected++
		return StageView{}, ErrTicketClosed
	}
	if entry == "" || version == 0 || (!deleted && len(cipher) == 0) {
		v.stats.Rejected++
		return StageView{}, ErrArgument
	}
	if _, duplicated := ticket.staged[entry]; duplicated {
		v.stats.Rejected++
		return StageView{}, ErrDuplicateStage
	}
	if len(ticket.staged) >= v.cfg.MaxStaged {
		v.stats.Rejected++
		return StageView{}, ErrStageLimit
	}

	row := &stagedRow{entry: entry, version: version, deleted: deleted}
	if !deleted {
		row.cipher = copyCipher(cipher)
	}
	ticket.staged[entry] = row
	v.stats.Stages++
	v.snapshotCache = nil

	return StageView{
		Ticket:   ticket.ticket,
		Entry:    entry,
		Version:  version,
		KeyEpoch: ticket.keyEpoch,
		Deleted:  deleted,
	}, nil
}

func (v *VaultLedger) abortSync(ticketID string) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	ticket, exists := v.tickets[ticketID]
	if !exists {
		v.stats.Rejected++
		return ErrUnknownTicket
	}
	if !ticket.open {
		v.stats.Rejected++
		return ErrTicketClosed
	}

	ticket.open = false
	delete(v.openByDevice, ticket.device)
	ticket.staged = nil
	v.snapshotCache = nil
	return nil
}

func (v *VaultLedger) commitSync(ticketID string) (SyncReceipt, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	v.stats.Scanned = 0
	ticket, exists := v.tickets[ticketID]
	if !exists {
		v.stats.Rejected++
		return SyncReceipt{}, ErrUnknownTicket
	}
	if !ticket.open {
		v.stats.Rejected++
		return SyncReceipt{}, ErrTicketClosed
	}

	ids := make([]string, 0, len(ticket.staged))
	for entry := range ticket.staged {
		ids = append(ids, entry)
	}
	sort.Strings(ids)
	scanned := len(ids)
	v.stats.Scanned = scanned

	if ticket.keyEpoch != v.keyEpoch {
		v.stats.Rejected++
		return SyncReceipt{}, ErrKeyEpoch
	}

	for _, entry := range ids {
		staged := ticket.staged[entry]
		if current, exists := v.entries[entry]; exists && staged.version <= current.version {
			v.stats.Rejected++
			return SyncReceipt{}, ErrVersion
		}
	}

	newEntries := 0
	for _, entry := range ids {
		if _, exists := v.entries[entry]; !exists {
			newEntries++
		}
	}
	if len(v.entries)+newEntries > v.cfg.MaxEntries {
		v.stats.Rejected++
		return SyncReceipt{}, ErrEntryLimit
	}

	for _, entry := range ids {
		staged := ticket.staged[entry]
		if staged.deleted {
			v.entries[entry] = &entryRow{
				entry:    entry,
				version:  staged.version,
				keyEpoch: ticket.keyEpoch,
				deleted:  true,
			}
		} else {
			v.entries[entry] = &entryRow{
				entry:    entry,
				version:  staged.version,
				keyEpoch: ticket.keyEpoch,
				cipher:   staged.cipher,
			}
		}
		delete(v.conflicts, entry)
		v.keys[ticket.keyEpoch].entries++
	}

	ticket.open = false
	delete(v.openByDevice, ticket.device)
	ticket.staged = nil

	device := v.devices[ticket.device]
	device.syncs++
	device.epoch = ticket.keyEpoch

	v.bumpRevisionLocked()
	v.stats.Syncs++

	receipt := SyncReceipt{
		Device:   ticket.device,
		Applied:  len(ids),
		Scanned:  scanned,
		Revision: v.revision,
	}
	v.lastSync = receipt
	return receipt, nil
}

func (w *binWriter) writeByte(value byte) {
	w.buf[w.pos] = value
	w.pos++
}

func (w *binWriter) writeU16(value uint16) {
	var encoded [2]byte
	binary.BigEndian.PutUint16(encoded[:], value)
	copy(w.buf[w.pos:], encoded[:])
	w.pos += len(encoded)
}

func (w *binWriter) writeU32(value uint32) {
	var encoded [4]byte
	binary.BigEndian.PutUint32(encoded[:], value)
	copy(w.buf[w.pos:], encoded[:])
	w.pos += len(encoded)
}

func (w *binWriter) writeU64(value uint64) {
	var encoded [8]byte
	binary.BigEndian.PutUint64(encoded[:], value)
	copy(w.buf[w.pos:], encoded[:])
	w.pos += len(encoded)
}

func (w *binWriter) writeUvarint(value uint64) {
	var encoded [binary.MaxVarintLen64]byte
	size := binary.PutUvarint(encoded[:], value)
	copy(w.buf[w.pos:], encoded[:size])
	w.pos += size
}

func (w *binWriter) writeBool(value bool) {
	if value {
		w.writeByte(1)
	} else {
		w.writeByte(0)
	}
}

func (w *binWriter) writeString(value string) {
	w.writeUvarint(uint64(len(value)))
	copy(w.buf[w.pos:], value)
	w.pos += len(value)
}

func (w *binWriter) writeBytes(value []byte) {
	w.writeUvarint(uint64(len(value)))
	copy(w.buf[w.pos:], value)
	w.pos += len(value)
}

func (r *binReader) readByte() (byte, error) {
	if r.pos >= len(r.data) {
		return 0, ErrSnapshot
	}
	value := r.data[r.pos]
	r.pos++
	return value, nil
}

func (r *binReader) readU16() (uint16, error) {
	if r.pos+2 > len(r.data) {
		return 0, ErrSnapshot
	}
	value := binary.BigEndian.Uint16(r.data[r.pos:])
	r.pos += 2
	return value, nil
}

func (r *binReader) readU32() (uint32, error) {
	if r.pos+4 > len(r.data) {
		return 0, ErrSnapshot
	}
	value := binary.BigEndian.Uint32(r.data[r.pos:])
	r.pos += 4
	return value, nil
}

func (r *binReader) readU64() (uint64, error) {
	if r.pos+8 > len(r.data) {
		return 0, ErrSnapshot
	}
	value := binary.BigEndian.Uint64(r.data[r.pos:])
	r.pos += 8
	return value, nil
}

func (r *binReader) readUvarint() (uint64, error) {
	value, size := binary.Uvarint(r.data[r.pos:])
	if size <= 0 {
		return 0, ErrSnapshot
	}
	r.pos += size
	return value, nil
}

func (r *binReader) readBool() (bool, error) {
	value, err := r.readByte()
	if err != nil {
		return false, err
	}
	return value != 0, nil
}

func (r *binReader) readBytes() ([]byte, error) {
	length, err := r.readUvarint()
	if err != nil {
		return nil, err
	}
	remaining := uint64(len(r.data) - r.pos)
	if length > remaining {
		return nil, ErrSnapshot
	}
	result := make([]byte, int(length))
	copy(result, r.data[r.pos:r.pos+int(length)])
	r.pos += int(length)
	return result, nil
}

func (r *binReader) readString() (string, error) {
	value, err := r.readBytes()
	if err != nil {
		return "", err
	}
	return string(value), nil
}

func writeConfigCodec(w *binWriter, cfg Config) {
	w.writeU64(uint64(cfg.MaxEntries))
	w.writeU64(uint64(cfg.MaxDevices))
	w.writeU64(uint64(cfg.MaxKeyHistory))
	w.writeU64(uint64(cfg.MaxStaged))
	w.writeU64(uint64(cfg.MaxScan))
}

func readConfigCodec(r *binReader) (Config, error) {
	values := make([]uint64, 5)
	var err error
	for i := range values {
		values[i], err = r.readU64()
		if err != nil {
			return Config{}, err
		}
	}
	return Config{
		MaxEntries:    int(values[0]),
		MaxDevices:    int(values[1]),
		MaxKeyHistory: int(values[2]),
		MaxStaged:     int(values[3]),
		MaxScan:       int(values[4]),
	}, nil
}

func writeStatsCodec(w *binWriter, stats Stats) {
	w.writeUvarint(uint64(stats.Puts))
	w.writeUvarint(uint64(stats.Deletes))
	w.writeUvarint(uint64(stats.Merges))
	w.writeUvarint(uint64(stats.Rotations))
	w.writeUvarint(uint64(stats.Syncs))
	w.writeUvarint(uint64(stats.Stages))
	w.writeUvarint(uint64(stats.Conflicts))
	w.writeUvarint(uint64(stats.Rejected))
	w.writeUvarint(uint64(stats.Restores))
	w.writeU64(uint64(stats.EntriesHeld))
	w.writeU64(uint64(stats.DevicesHeld))
	w.writeU64(uint64(stats.StagedHeld))
	w.writeU64(uint64(stats.KeysHeld))
	w.writeU64(uint64(stats.Scanned))
	w.writeU64(stats.Revision)
}

func readStatsCodec(r *binReader) (Stats, error) {
	var stats Stats
	values := make([]uint64, 9)
	for i := range values {
		value, err := r.readUvarint()
		if err != nil {
			return Stats{}, err
		}
		values[i] = value
	}
	stats.Puts = int64(values[0])
	stats.Deletes = int64(values[1])
	stats.Merges = int64(values[2])
	stats.Rotations = int64(values[3])
	stats.Syncs = int64(values[4])
	stats.Stages = int64(values[5])
	stats.Conflicts = int64(values[6])
	stats.Rejected = int64(values[7])
	stats.Restores = int64(values[8])

	held := make([]uint64, 5)
	var err error
	for i := range held {
		held[i], err = r.readU64()
		if err != nil {
			return Stats{}, err
		}
	}
	stats.EntriesHeld = int(held[0])
	stats.DevicesHeld = int(held[1])
	stats.StagedHeld = int(held[2])
	stats.KeysHeld = int(held[3])
	stats.Scanned = int(held[4])
	stats.Revision, err = r.readU64()
	if err != nil {
		return Stats{}, err
	}
	return stats, nil
}

func writePutReceiptCodec(w *binWriter, receipt PutReceipt) {
	w.writeString(receipt.Entry)
	w.writeU64(receipt.Version)
	w.writeU64(receipt.KeyEpoch)
	w.writeBool(receipt.Deleted)
	w.writeBool(receipt.Merged)
	w.writeBool(receipt.Conflict)
	w.writeU64(uint64(receipt.Scanned))
	w.writeU64(receipt.Revision)
}

func readPutReceiptCodec(r *binReader) (PutReceipt, error) {
	entry, err := r.readString()
	if err != nil {
		return PutReceipt{}, err
	}
	version, err := r.readU64()
	if err != nil {
		return PutReceipt{}, err
	}
	keyEpoch, err := r.readU64()
	if err != nil {
		return PutReceipt{}, err
	}
	deleted, err := r.readBool()
	if err != nil {
		return PutReceipt{}, err
	}
	merged, err := r.readBool()
	if err != nil {
		return PutReceipt{}, err
	}
	conflict, err := r.readBool()
	if err != nil {
		return PutReceipt{}, err
	}
	scanned, err := r.readU64()
	if err != nil {
		return PutReceipt{}, err
	}
	revision, err := r.readU64()
	if err != nil {
		return PutReceipt{}, err
	}
	return PutReceipt{
		Entry:    entry,
		Version:  version,
		KeyEpoch: keyEpoch,
		Deleted:  deleted,
		Merged:   merged,
		Conflict: conflict,
		Scanned:  int(scanned),
		Revision: revision,
	}, nil
}

func writeSyncReceiptCodec(w *binWriter, receipt SyncReceipt) {
	w.writeString(receipt.Device)
	w.writeU64(uint64(receipt.Applied))
	w.writeU64(uint64(receipt.Conflicts))
	w.writeU64(uint64(receipt.Scanned))
	w.writeU64(receipt.Revision)
}

func readSyncReceiptCodec(r *binReader) (SyncReceipt, error) {
	device, err := r.readString()
	if err != nil {
		return SyncReceipt{}, err
	}
	applied, err := r.readU64()
	if err != nil {
		return SyncReceipt{}, err
	}
	conflicts, err := r.readU64()
	if err != nil {
		return SyncReceipt{}, err
	}
	scanned, err := r.readU64()
	if err != nil {
		return SyncReceipt{}, err
	}
	revision, err := r.readU64()
	if err != nil {
		return SyncReceipt{}, err
	}
	return SyncReceipt{
		Device:    device,
		Applied:   int(applied),
		Conflicts: int(conflicts),
		Scanned:   int(scanned),
		Revision:  revision,
	}, nil
}

func writeRotateReportCodec(w *binWriter, report RotateReport) {
	w.writeU64(report.KeyEpoch)
	w.writeU64(uint64(report.Entries))
	w.writeU64(uint64(report.Scanned))
	w.writeU64(report.Revision)
}

func readRotateReportCodec(r *binReader) (RotateReport, error) {
	keyEpoch, err := r.readU64()
	if err != nil {
		return RotateReport{}, err
	}
	entries, err := r.readU64()
	if err != nil {
		return RotateReport{}, err
	}
	scanned, err := r.readU64()
	if err != nil {
		return RotateReport{}, err
	}
	revision, err := r.readU64()
	if err != nil {
		return RotateReport{}, err
	}
	return RotateReport{
		KeyEpoch: keyEpoch,
		Entries:  int(entries),
		Scanned:  int(scanned),
		Revision: revision,
	}, nil
}

func encodeSnapshot(v *VaultLedger) []byte {
	w := binWriter{buf: make([]byte, snapshotSize(v))}
	w.writeByte(snapshotMagic[0])
	w.writeByte(snapshotMagic[1])
	w.writeByte(snapshotMagic[2])
	w.writeByte(snapshotMagic[3])
	w.writeU16(snapshotVersion)
	writeConfigCodec(&w, v.cfg)
	w.writeU64(v.revision)
	w.writeU64(v.keyEpoch)
	w.writeU64(v.nextTicket)
	writeStatsCodec(&w, v.stats)
	writePutReceiptCodec(&w, v.lastPut)
	writeSyncReceiptCodec(&w, v.lastSync)
	writeRotateReportCodec(&w, v.lastRotate)

	w.writeUvarint(uint64(len(v.keys)))
	for _, row := range v.keys {
		w.writeU64(row.keyEpoch)
		w.writeU64(uint64(row.entries))
		w.writeBool(row.active)
	}

	w.writeUvarint(uint64(len(v.entries)))
	for _, row := range v.entries {
		w.writeString(row.entry)
		w.writeU64(row.version)
		w.writeU64(row.keyEpoch)
		w.writeBool(row.deleted)
		w.writeBytes(row.cipher)
	}

	w.writeUvarint(uint64(len(v.devices)))
	for _, row := range v.devices {
		w.writeString(row.device)
		w.writeU64(uint64(row.syncs))
		w.writeU64(row.epoch)
	}

	w.writeUvarint(uint64(len(v.conflicts)))
	for entry := range v.conflicts {
		w.writeString(entry)
	}

	w.writeUvarint(uint64(len(v.tickets)))
	for _, ticket := range v.tickets {
		w.writeString(ticket.ticket)
		w.writeString(ticket.device)
		w.writeU64(ticket.keyEpoch)
		w.writeU64(ticket.base)
		w.writeBool(ticket.open)
		w.writeUvarint(uint64(len(ticket.staged)))
		for _, stage := range ticket.staged {
			w.writeString(stage.entry)
			w.writeU64(stage.version)
			w.writeBool(stage.deleted)
			w.writeBytes(stage.cipher)
		}
	}

	w.writeUvarint(uint64(len(v.openByDevice)))
	for device, ticketID := range v.openByDevice {
		w.writeString(device)
		w.writeString(ticketID)
	}

	checksum := crc32.ChecksumIEEE(w.buf[:w.pos])
	w.writeU32(checksum)
	return w.buf[:w.pos]
}

func uvarintEncodedSize(value uint64) int {
	size := 1
	for value >= 0x80 {
		value >>= 7
		size++
	}
	return size
}

func encodedStringSize(value string) int {
	return uvarintEncodedSize(uint64(len(value))) + len(value)
}

func encodedBytesSize(value []byte) int {
	return uvarintEncodedSize(uint64(len(value))) + len(value)
}

func snapshotSize(v *VaultLedger) int {
	size := len(snapshotMagic) + 2
	size += 5 * 8
	size += 3 * 8

	stats := v.stats
	size += uvarintEncodedSize(uint64(stats.Puts))
	size += uvarintEncodedSize(uint64(stats.Deletes))
	size += uvarintEncodedSize(uint64(stats.Merges))
	size += uvarintEncodedSize(uint64(stats.Rotations))
	size += uvarintEncodedSize(uint64(stats.Syncs))
	size += uvarintEncodedSize(uint64(stats.Stages))
	size += uvarintEncodedSize(uint64(stats.Conflicts))
	size += uvarintEncodedSize(uint64(stats.Rejected))
	size += uvarintEncodedSize(uint64(stats.Restores))
	size += 6 * 8

	lastPut := v.lastPut
	size += encodedStringSize(lastPut.Entry) + 4*8 + 3
	lastSync := v.lastSync
	size += encodedStringSize(lastSync.Device) + 4*8
	size += 4 * 8

	size += uvarintEncodedSize(uint64(len(v.keys)))
	for range v.keys {
		size += 2*8 + 1
	}

	size += uvarintEncodedSize(uint64(len(v.entries)))
	for _, row := range v.entries {
		size += encodedStringSize(row.entry) + 2*8 + 1 + encodedBytesSize(row.cipher)
	}

	size += uvarintEncodedSize(uint64(len(v.devices)))
	for _, row := range v.devices {
		size += encodedStringSize(row.device) + 2*8
	}

	size += uvarintEncodedSize(uint64(len(v.conflicts)))
	for entry := range v.conflicts {
		size += encodedStringSize(entry)
	}

	size += uvarintEncodedSize(uint64(len(v.tickets)))
	for _, ticket := range v.tickets {
		size += encodedStringSize(ticket.ticket)
		size += encodedStringSize(ticket.device)
		size += 2*8 + 1
		size += uvarintEncodedSize(uint64(len(ticket.staged)))
		for _, stage := range ticket.staged {
			size += encodedStringSize(stage.entry) + 8 + 1 + encodedBytesSize(stage.cipher)
		}
	}

	size += uvarintEncodedSize(uint64(len(v.openByDevice)))
	for device, ticketID := range v.openByDevice {
		size += encodedStringSize(device)
		size += encodedStringSize(ticketID)
	}

	size += 4
	return size
}

func decodeSnapshot(r *binReader) (*vaultState, error) {
	state := &vaultState{
		keys:         make(map[uint64]*keyRow),
		entries:      make(map[string]*entryRow),
		devices:      make(map[string]*deviceRow),
		tickets:      make(map[string]*ticketRow),
		openByDevice: make(map[string]string),
		conflicts:    make(map[string]bool),
	}

	var err error
	if state.cfg, err = readConfigCodec(r); err != nil {
		return nil, err
	}
	if state.revision, err = r.readU64(); err != nil {
		return nil, err
	}
	if state.keyEpoch, err = r.readU64(); err != nil {
		return nil, err
	}
	if state.nextTicket, err = r.readU64(); err != nil {
		return nil, err
	}
	if state.stats, err = readStatsCodec(r); err != nil {
		return nil, err
	}
	if state.lastPut, err = readPutReceiptCodec(r); err != nil {
		return nil, err
	}
	if state.lastSync, err = readSyncReceiptCodec(r); err != nil {
		return nil, err
	}
	if state.lastRotate, err = readRotateReportCodec(r); err != nil {
		return nil, err
	}

	keyCount, err := r.readUvarint()
	if err != nil {
		return nil, err
	}
	for i := uint64(0); i < keyCount; i++ {
		keyEpoch, err := r.readU64()
		if err != nil {
			return nil, err
		}
		entries, err := r.readU64()
		if err != nil {
			return nil, err
		}
		active, err := r.readBool()
		if err != nil {
			return nil, err
		}
		state.keys[keyEpoch] = &keyRow{keyEpoch: keyEpoch, entries: int(entries), active: active}
	}

	entryCount, err := r.readUvarint()
	if err != nil {
		return nil, err
	}
	for i := uint64(0); i < entryCount; i++ {
		entry, err := r.readString()
		if err != nil {
			return nil, err
		}
		version, err := r.readU64()
		if err != nil {
			return nil, err
		}
		keyEpoch, err := r.readU64()
		if err != nil {
			return nil, err
		}
		deleted, err := r.readBool()
		if err != nil {
			return nil, err
		}
		cipher, err := r.readBytes()
		if err != nil {
			return nil, err
		}
		state.entries[entry] = &entryRow{
			entry:    entry,
			version:  version,
			keyEpoch: keyEpoch,
			cipher:   cipher,
			deleted:  deleted,
		}
	}

	deviceCount, err := r.readUvarint()
	if err != nil {
		return nil, err
	}
	for i := uint64(0); i < deviceCount; i++ {
		device, err := r.readString()
		if err != nil {
			return nil, err
		}
		syncs, err := r.readU64()
		if err != nil {
			return nil, err
		}
		epoch, err := r.readU64()
		if err != nil {
			return nil, err
		}
		state.devices[device] = &deviceRow{device: device, syncs: int(syncs), epoch: epoch}
	}

	conflictCount, err := r.readUvarint()
	if err != nil {
		return nil, err
	}
	for i := uint64(0); i < conflictCount; i++ {
		entry, err := r.readString()
		if err != nil {
			return nil, err
		}
		state.conflicts[entry] = true
	}

	ticketCount, err := r.readUvarint()
	if err != nil {
		return nil, err
	}
	for i := uint64(0); i < ticketCount; i++ {
		ticketID, err := r.readString()
		if err != nil {
			return nil, err
		}
		device, err := r.readString()
		if err != nil {
			return nil, err
		}
		keyEpoch, err := r.readU64()
		if err != nil {
			return nil, err
		}
		base, err := r.readU64()
		if err != nil {
			return nil, err
		}
		open, err := r.readBool()
		if err != nil {
			return nil, err
		}
		stageCount, err := r.readUvarint()
		if err != nil {
			return nil, err
		}
		ticket := &ticketRow{
			ticket:   ticketID,
			device:   device,
			keyEpoch: keyEpoch,
			base:     base,
			open:     open,
			staged:   make(map[string]*stagedRow, stageCountHint(stageCount)),
		}
		for j := uint64(0); j < stageCount; j++ {
			entry, err := r.readString()
			if err != nil {
				return nil, err
			}
			version, err := r.readU64()
			if err != nil {
				return nil, err
			}
			deleted, err := r.readBool()
			if err != nil {
				return nil, err
			}
			cipher, err := r.readBytes()
			if err != nil {
				return nil, err
			}
			ticket.staged[entry] = &stagedRow{
				entry:   entry,
				version: version,
				cipher:  cipher,
				deleted: deleted,
			}
		}
		state.tickets[ticketID] = ticket
	}

	openCount, err := r.readUvarint()
	if err != nil {
		return nil, err
	}
	for i := uint64(0); i < openCount; i++ {
		device, err := r.readString()
		if err != nil {
			return nil, err
		}
		ticketID, err := r.readString()
		if err != nil {
			return nil, err
		}
		state.openByDevice[device] = ticketID
	}

	return state, nil
}

func stageCountHint(count uint64) int {
	if count > uint64(len(snapshotMagic)*0+1_000_000) {
		return 0
	}
	return int(count)
}

func validateState(state *vaultState) error {
	if !validVaultConfig(state.cfg) {
		return fmt.Errorf("config bounds must all be positive")
	}
	if state.keyEpoch == 0 || len(state.keys) == 0 || state.keys[state.keyEpoch] == nil {
		return fmt.Errorf("current key epoch is missing")
	}
	if uint64(len(state.keys)) != state.keyEpoch {
		return fmt.Errorf("key history is not contiguous")
	}
	for epoch := uint64(1); epoch <= state.keyEpoch; epoch++ {
		row := state.keys[epoch]
		if row == nil || row.keyEpoch != epoch {
			return fmt.Errorf("key epoch %d is missing", epoch)
		}
		if row.active != (epoch == state.keyEpoch) {
			return fmt.Errorf("key epoch %d active flag is inconsistent", epoch)
		}
		if row.entries < 0 {
			return fmt.Errorf("key entry count is negative")
		}
	}
	if len(state.keys) > state.cfg.MaxKeyHistory {
		return fmt.Errorf("key history exceeds config")
	}

	if len(state.entries) > state.cfg.MaxEntries {
		return fmt.Errorf("entry table exceeds config")
	}
	for id, row := range state.entries {
		if id == "" || row.entry != id || row.version == 0 {
			return fmt.Errorf("entry identity or version is invalid")
		}
		if state.keys[row.keyEpoch] == nil {
			return fmt.Errorf("entry %q references unknown key epoch", id)
		}
		if row.deleted {
			if len(row.cipher) != 0 {
				return fmt.Errorf("tombstone %q contains ciphertext", id)
			}
		} else if len(row.cipher) == 0 {
			return fmt.Errorf("entry %q has empty ciphertext", id)
		}
	}

	if len(state.devices) > state.cfg.MaxDevices {
		return fmt.Errorf("device table exceeds config")
	}
	for id, row := range state.devices {
		if id == "" || row.device != id || row.syncs < 0 {
			return fmt.Errorf("device row is invalid")
		}
		if row.epoch != 0 && state.keys[row.epoch] == nil {
			return fmt.Errorf("device %q references unknown key epoch", id)
		}
	}

	for id := range state.conflicts {
		if state.entries[id] == nil {
			return fmt.Errorf("conflict references unknown entry %q", id)
		}
	}

	openTickets := 0
	for id, ticket := range state.tickets {
		if id == "" || ticket.ticket != id {
			return fmt.Errorf("ticket identity is invalid")
		}
		device := state.devices[ticket.device]
		if device == nil {
			return fmt.Errorf("ticket %q references unknown device", id)
		}
		if state.keys[ticket.keyEpoch] == nil {
			return fmt.Errorf("ticket %q references unknown key epoch", id)
		}
		if ticket.base > state.revision {
			return fmt.Errorf("ticket %q base revision is in the future", id)
		}
		if len(ticket.staged) > state.cfg.MaxStaged {
			return fmt.Errorf("ticket %q exceeds stage bound", id)
		}
		for entryID, stage := range ticket.staged {
			if entryID == "" || stage.entry != entryID || stage.version == 0 {
				return fmt.Errorf("staged entry is invalid")
			}
			if stage.deleted {
				if len(stage.cipher) != 0 {
					return fmt.Errorf("staged tombstone contains ciphertext")
				}
			} else if len(stage.cipher) == 0 {
				return fmt.Errorf("staged entry %q has empty ciphertext", entryID)
			}
		}
		if ticket.open {
			openTickets++
			if state.openByDevice[ticket.device] != id {
				return fmt.Errorf("open ticket device cursor is inconsistent")
			}
		}
	}
	if openTickets != len(state.openByDevice) {
		return fmt.Errorf("open ticket index is inconsistent")
	}
	for deviceID, ticketID := range state.openByDevice {
		device := state.devices[deviceID]
		ticket := state.tickets[ticketID]
		if device == nil || ticket == nil || !ticket.open || ticket.device != deviceID {
			return fmt.Errorf("open device ticket index is invalid")
		}
	}
	return nil
}

func (v *VaultLedger) snapshotBytes() ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.snapshotCache != nil {
		return v.snapshotCache, nil
	}
	data := encodeSnapshot(v)
	v.snapshotCache = data
	return data, nil
}

func (v *VaultLedger) restoreSnapshot(data []byte) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	v.stats.Scanned = 0
	if len(data) < len(snapshotMagic)+2+4 || string(data[:len(snapshotMagic)]) != snapshotMagic {
		v.stats.Rejected++
		return ErrSnapshot
	}
	version := binary.BigEndian.Uint16(data[len(snapshotMagic) : len(snapshotMagic)+2])
	if version != snapshotVersion {
		v.stats.Rejected++
		return ErrSnapshot
	}

	checksumOffset := len(data) - 4
	expectedChecksum := binary.BigEndian.Uint32(data[checksumOffset:])
	if crc32.ChecksumIEEE(data[:checksumOffset]) != expectedChecksum {
		v.stats.Rejected++
		return ErrSnapshot
	}

	reader := &binReader{data: data[:checksumOffset], pos: len(snapshotMagic) + 2}
	state, err := decodeSnapshot(reader)
	if err != nil || reader.pos != len(reader.data) {
		v.stats.Rejected++
		return ErrSnapshot
	}
	if state.keyEpoch < v.keyEpoch {
		v.stats.Rejected++
		return fmt.Errorf("%w: snapshot key epoch %d is below current %d", ErrKeyEpoch, state.keyEpoch, v.keyEpoch)
	}
	if err := validateState(state); err != nil {
		v.stats.Rejected++
		return fmt.Errorf("%w: %v", ErrSnapshot, err)
	}

	v.cfg = state.cfg
	v.revision = state.revision
	v.keyEpoch = state.keyEpoch
	v.nextTicket = state.nextTicket
	v.stats = state.stats
	v.stats.Restores++
	v.stats.Revision = v.revision
	v.lastPut = state.lastPut
	v.lastSync = state.lastSync
	v.lastRotate = state.lastRotate
	v.keys = state.keys
	v.entries = state.entries
	v.devices = state.devices
	v.tickets = state.tickets
	v.openByDevice = state.openByDevice
	v.conflicts = state.conflicts
	v.snapshotCache = nil
	return nil
}

func (v *VaultLedger) validateLedger() error {
	v.mu.Lock()
	defer v.mu.Unlock()

	state := &vaultState{
		cfg:          v.cfg,
		revision:     v.revision,
		keyEpoch:     v.keyEpoch,
		nextTicket:   v.nextTicket,
		stats:        v.stats,
		lastPut:      v.lastPut,
		lastSync:     v.lastSync,
		lastRotate:   v.lastRotate,
		keys:         v.keys,
		entries:      v.entries,
		devices:      v.devices,
		tickets:      v.tickets,
		openByDevice: v.openByDevice,
		conflicts:    v.conflicts,
	}
	if err := validateState(state); err != nil {
		return fmt.Errorf("%w: %v", ErrInvariant, err)
	}
	if v.stats.Revision != v.revision {
		return fmt.Errorf("%w: stats revision %d does not match %d", ErrInvariant, v.stats.Revision, v.revision)
	}
	return nil
}
