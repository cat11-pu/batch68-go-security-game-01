package task

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"sort"
	"strconv"
	"sync"
)

// Errors reported by the removable-media ledger.
var (
	ErrConfig          = errors.New("invalid media config")
	ErrArgument        = errors.New("invalid media argument")
	ErrUnknownDevice   = errors.New("unknown media device")
	ErrDeviceInserted  = errors.New("media device is already inserted")
	ErrDeviceMissing   = errors.New("media device is not inserted")
	ErrDeviceMounted   = errors.New("media device is mounted")
	ErrNotMounted      = errors.New("media device is not mounted")
	ErrGeneration      = errors.New("device generation mismatch")
	ErrGenerationOrder = errors.New("device generation must advance")
	ErrDeviceLimit     = errors.New("media device table full")
	ErrNotScanned      = errors.New("device has no usable clean scan")
	ErrQuarantined     = errors.New("device scan is quarantined")
	ErrConclusionLimit = errors.New("scan conclusion table full")
	ErrQuarantineLimit = errors.New("quarantine table full")
	ErrUnknownTicket   = errors.New("unknown mount ticket")
	ErrTicketClosed    = errors.New("mount ticket already closed")
	ErrSnapshot        = errors.New("malformed media snapshot")
	ErrInvariant       = errors.New("media ledger invariant violated")
)

// Config bounds one removable-media ledger. Every bound must be positive.
type Config struct {
	MaxDevices     int // device slots, including removed devices, the ledger may hold
	MaxQuarantine  int // quarantined scans the ledger may hold
	MaxConclusions int // scan conclusions the ledger may hold
	MaxScan        int // entries one operation may inspect
}

// DeviceView reports one known media device.
type DeviceView struct {
	Device      string
	Generation  uint64
	Inserted    bool
	Mounted     bool
	Mounts      int
	Quarantined bool
}

// ScanResult reports one retained scan conclusion.
type ScanResult struct {
	Device     string
	Generation uint64
	Findings   int
	Clean      bool
	Consumed   bool
}

// ScanReceipt is the outcome of one accepted scan.
type ScanReceipt struct {
	Device     string
	Generation uint64
	Findings   int
	Clean      bool
	Scanned    int
	Revision   uint64
}

// QuarantineView reports one quarantined scan.
type QuarantineView struct {
	Device     string
	Generation uint64
	Findings   int
}

// MountTicket is one prepared mount.
type MountTicket struct {
	Ticket     string
	Device     string
	Generation uint64
	Findings   int
}

// MountReport is the outcome of one committed mount.
type MountReport struct {
	Device     string
	Generation uint64
	Ticket     string
	Mounts     int
	Scanned    int
	Revision   uint64
}

// SweepReport describes one quarantine compaction pass.
type SweepReport struct {
	Before   int
	After    int
	Kept     int
	Removed  int
	Scanned  int
	Revision uint64
}

// Summary reports the shape of the ledger.
type Summary struct {
	Devices     int
	Inserted    int
	Mounted     int
	Quarantined int
	Conclusions int
	Revision    uint64
}

// Stats counts the activity of one ledger.
type Stats struct {
	Inserts         int64
	Removes         int64
	Scans           int64
	Mounts          int64
	Unmounts        int64
	Sweeps          int64
	Quarantines     int64
	Rejected        int64
	Restores        int64
	DevicesHeld     int
	QuarantineHeld  int
	ConclusionsHeld int
	Scanned         int
	Revision        uint64
}

// deviceRow keeps one known device and its current generation.
type deviceRow struct {
	device     string
	generation uint64
	inserted   bool
	mounted    bool
	mounts     int
	// staleQueued says the device's current quarantine row is already in the
	// bounded reclamation queue. Keeping the mark on the device avoids a second
	// map for the queue's deduplication set.
	staleQueued bool
}

// conclusionRow keeps the latest scan conclusion of one device.
type conclusionRow struct {
	device     *deviceRow
	generation uint64
	findings   int
	clean      bool
	consumed   bool
}

// quarantineRow keeps one quarantined scan.
type quarantineRow struct {
	device     *deviceRow
	generation uint64
	findings   int
	slot       int
}

// ticketRow keeps one prepared mount.
type ticketRow struct {
	ticket     string
	device     *deviceRow
	generation uint64
	findings   int
	open       bool
}

// MediaLedger arbitrates the device table and the scan/quarantine index. The
// device side keeps generations, insertion state and mount counts; the scan side
// keeps the latest conclusion per device and the quarantine rows. Both sides
// share one device cap, one conclusion cap, one quarantine cap, one revision and
// one set of counters.
type MediaLedger struct {
	cfg Config

	mu          sync.Mutex
	revision    uint64
	devices     map[string]*deviceRow
	conclusions map[string]*conclusionRow
	quarantine  map[string]*quarantineRow
	tickets     map[string]*ticketRow
	nextTicket  uint64

	// stale is a ring of quarantine rows that may no longer be current. Marking
	// on removal and reinsertion lets compaction stay bounded: a pass pops at
	// most MaxScan entries instead of walking the whole quarantine table.
	stale      []*quarantineRow
	staleHead  int
	staleCount int

	quarantineOrder  []*quarantineRow
	quarantineCursor int

	lastInsert DeviceView
	lastScan   ScanReceipt
	lastMount  MountReport
	lastSweep  SweepReport
	stats      Stats
}

// NewMediaLedger builds an empty, usable ledger with the given bounds.
func NewMediaLedger(cfg Config) *MediaLedger {
	return &MediaLedger{
		cfg:         cfg,
		devices:     make(map[string]*deviceRow),
		conclusions: make(map[string]*conclusionRow),
		quarantine:  make(map[string]*quarantineRow),
		tickets:     make(map[string]*ticketRow),
	}
}

// Config returns the bounds the ledger was built with.
func (l *MediaLedger) Config() Config {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and must not fall below the devices, conclusions or quarantined scans
// the ledger already holds. A rejected configuration leaves the previous bounds
// untouched.
func (l *MediaLedger) Configure(cfg Config) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if cfg.MaxDevices <= 0 || cfg.MaxQuarantine <= 0 || cfg.MaxConclusions <= 0 || cfg.MaxScan <= 0 ||
		cfg.MaxDevices < len(l.devices) || cfg.MaxQuarantine < len(l.quarantine) ||
		cfg.MaxConclusions < len(l.conclusions) {
		l.stats.Rejected++
		return ErrConfig
	}
	l.cfg = cfg
	return nil
}

// Generation reports the current revision of the whole ledger.
func (l *MediaLedger) Generation() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.revision
}

// DeviceCount reports how many device slots the ledger knows.
func (l *MediaLedger) DeviceCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.devices)
}

// Device reports one known device.
func (l *MediaLedger) Device(device string) (DeviceView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.devices[device]
	if !ok {
		return DeviceView{}, false
	}
	return l.deviceView(row), true
}

// Devices lists the known devices in ascending identifier order.
func (l *MediaLedger) Devices() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	ids := make([]string, 0, len(l.devices))
	for id := range l.devices {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// InsertDevice inserts one device at a new generation. The identifier must be
// non-empty, the generation must be positive and strictly advance a known
// device. Repeating the current generation of an inserted device is rejected;
// a newer generation replaces it only when it is not mounted. A new device
// needs a free device slot.
func (l *MediaLedger) InsertDevice(device string, generation uint64) (DeviceView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if device == "" || generation == 0 {
		l.rejectLocked()
		return DeviceView{}, ErrArgument
	}
	row, exists := l.devices[device]
	if exists {
		if row.inserted && generation == row.generation {
			l.rejectLocked()
			return DeviceView{}, ErrDeviceInserted
		}
		if generation <= row.generation {
			l.rejectLocked()
			return DeviceView{}, ErrGenerationOrder
		}
		if row.mounted {
			l.rejectLocked()
			return DeviceView{}, ErrDeviceMounted
		}
	} else if len(l.devices) >= l.cfg.MaxDevices {
		l.rejectLocked()
		return DeviceView{}, ErrDeviceLimit
	}

	if !exists {
		row = &deviceRow{device: device}
		l.devices[device] = row
	}

	// A conclusion is only evidence for the generation that produced it. Drop
	// the previous one before the new generation becomes visible.
	delete(l.conclusions, device)
	if q, ok := l.quarantine[device]; ok {
		l.markStaleLocked(q)
	}

	row.generation = generation
	row.inserted = true
	row.mounted = false
	l.revision++
	l.stats.Inserts++
	l.lastInsert = l.deviceView(row)
	return l.lastInsert, nil
}

// RemoveDevice removes one inserted device. The expected generation must match
// the current generation and the device must not be mounted. The generation is
// kept so a later insertion must advance past it.
func (l *MediaLedger) RemoveDevice(device string, expected uint64) (DeviceView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if device == "" {
		l.rejectLocked()
		return DeviceView{}, ErrArgument
	}
	row, ok := l.devices[device]
	if !ok {
		l.rejectLocked()
		return DeviceView{}, ErrUnknownDevice
	}
	if !row.inserted {
		l.rejectLocked()
		return DeviceView{}, ErrDeviceMissing
	}
	if expected != row.generation {
		l.rejectLocked()
		return DeviceView{}, ErrGeneration
	}
	if row.mounted {
		l.rejectLocked()
		return DeviceView{}, ErrDeviceMounted
	}

	delete(l.conclusions, device)
	if q, ok := l.quarantine[device]; ok {
		l.markStaleLocked(q)
	}
	row.inserted = false
	row.mounted = false
	l.revision++
	l.stats.Removes++
	return l.deviceView(row), nil
}

// ScanDevice records one scan conclusion for the current generation. The device
// must be inserted and the expected generation must match; a scan with findings
// quarantines the device, a clean scan releases a previous quarantine.
func (l *MediaLedger) ScanDevice(device string, findings int, expected uint64) (ScanReceipt, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if device == "" || findings < 0 {
		l.rejectLocked()
		return ScanReceipt{}, ErrArgument
	}
	row, ok := l.devices[device]
	if !ok {
		l.rejectLocked()
		return ScanReceipt{}, ErrUnknownDevice
	}
	if !row.inserted {
		l.rejectLocked()
		return ScanReceipt{}, ErrDeviceMissing
	}
	if expected != row.generation {
		l.rejectLocked()
		return ScanReceipt{}, ErrGeneration
	}

	_, haveConclusion := l.conclusions[device]
	if !haveConclusion && len(l.conclusions) >= l.cfg.MaxConclusions {
		l.rejectLocked()
		return ScanReceipt{}, ErrConclusionLimit
	}
	if findings > 0 {
		if _, haveQuarantine := l.quarantine[device]; !haveQuarantine && len(l.quarantine) >= l.cfg.MaxQuarantine {
			l.rejectLocked()
			return ScanReceipt{}, ErrQuarantineLimit
		}
	}

	conclusion, ok := l.conclusions[device]
	if !ok {
		conclusion = &conclusionRow{device: row}
		l.conclusions[device] = conclusion
	}
	conclusion.device = row
	conclusion.generation = row.generation
	conclusion.findings = findings
	conclusion.clean = findings == 0
	conclusion.consumed = false

	if findings == 0 {
		l.releaseQuarantineLocked(device)
	} else {
		q, ok := l.quarantine[device]
		if !ok {
			q = &quarantineRow{device: row, slot: len(l.quarantineOrder)}
			l.quarantine[device] = q
			l.quarantineOrder = append(l.quarantineOrder, q)
		}
		q.device = row
		q.generation = row.generation
		q.findings = findings
		// A fresh conclusion supersedes any pending reclamation marker.
		row.staleQueued = false
		l.stats.Quarantines++
	}

	l.revision++
	l.stats.Scans++
	l.stats.Scanned = 0
	l.lastScan = ScanReceipt{
		Device:     device,
		Generation: row.generation,
		Findings:   findings,
		Clean:      findings == 0,
		Scanned:    0,
		Revision:   l.revision,
	}
	return l.lastScan, nil
}

// Conclusion reports the latest retained scan conclusion of one device.
func (l *MediaLedger) Conclusion(device string) (ScanResult, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.conclusions[device]
	if !ok {
		return ScanResult{}, false
	}
	return scanResult(row), true
}

// ConclusionCount reports how many scan conclusions the ledger retains.
func (l *MediaLedger) ConclusionCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.conclusions)
}

// QuarantineAt reports the quarantined scan of one device.
func (l *MediaLedger) QuarantineAt(device string) (QuarantineView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.quarantine[device]
	if !ok {
		return QuarantineView{}, false
	}
	return quarantineView(row), true
}

// QuarantineCount reports how many quarantined scans the ledger holds.
func (l *MediaLedger) QuarantineCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.quarantine)
}

// Quarantine lists the quarantined scans in ascending device order.
func (l *MediaLedger) Quarantine() []QuarantineView {
	l.mu.Lock()
	defer l.mu.Unlock()
	ids := make([]string, 0, len(l.quarantine))
	for id := range l.quarantine {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	views := make([]QuarantineView, 0, len(ids))
	for _, id := range ids {
		views = append(views, quarantineView(l.quarantine[id]))
	}
	return views
}

// BeginMount prepares one mount. The device must be inserted, the expected
// generation must match, the device must not already be mounted and a clean,
// unconsumed scan conclusion of the current generation must exist. The ticket
// records the generation and the scan findings seen at prepare time.
func (l *MediaLedger) BeginMount(device string, expected uint64) (MountTicket, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	ticket, err := l.beginMountLocked(device, expected)
	if err != nil {
		l.rejectLocked()
		return MountTicket{}, err
	}
	return ticket, nil
}

// CommitMount completes one prepared mount. The ticket must still be open, the
// device must still be inserted at the ticket generation and the clean
// conclusion of that generation must still exist and be unconsumed. A committed
// mount consumes the conclusion, so the device must be rescanned before it can
// be mounted again.
func (l *MediaLedger) CommitMount(ticket string) (MountReport, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	report, err := l.commitMountLocked(ticket)
	if err != nil {
		l.rejectLocked()
		return MountReport{}, err
	}
	return report, nil
}

// AbortMount closes one open mount ticket without mounting the device.
func (l *MediaLedger) AbortMount(ticket string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.tickets[ticket]
	if !ok {
		l.rejectLocked()
		return ErrUnknownTicket
	}
	if !row.open {
		l.rejectLocked()
		return ErrTicketClosed
	}
	row.open = false
	return nil
}

// MountDevice prepares and commits one mount in a single call.
func (l *MediaLedger) MountDevice(device string, expected uint64) (MountReport, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	ticket, err := l.beginMountLocked(device, expected)
	if err != nil {
		l.rejectLocked()
		return MountReport{}, err
	}
	report, err := l.commitMountLocked(ticket.Ticket)
	if err != nil {
		l.rejectLocked()
		return MountReport{}, err
	}
	return report, nil
}

// UnmountDevice unmounts one mounted device. The expected generation must match
// the current generation. The consumed scan conclusion stays consumed.
func (l *MediaLedger) UnmountDevice(device string, expected uint64) (DeviceView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if device == "" {
		l.rejectLocked()
		return DeviceView{}, ErrArgument
	}
	row, ok := l.devices[device]
	if !ok {
		l.rejectLocked()
		return DeviceView{}, ErrUnknownDevice
	}
	if !row.inserted {
		l.rejectLocked()
		return DeviceView{}, ErrDeviceMissing
	}
	if expected != row.generation {
		l.rejectLocked()
		return DeviceView{}, ErrGeneration
	}
	if !row.mounted {
		l.rejectLocked()
		return DeviceView{}, ErrNotMounted
	}

	row.mounted = false
	l.revision++
	l.stats.Unmounts++
	return l.deviceView(row), nil
}

// SweepQuarantine compacts scan conclusions and quarantine rows that belong to a
// removed device or to an older generation. One pass examines at most MaxScan
// entries; the report counts the quarantine rows held before and after it.
func (l *MediaLedger) SweepQuarantine() (SweepReport, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	before := len(l.quarantine)
	budget := l.cfg.MaxScan
	scanned := 0
	processed := 0
	kept := 0
	removed := 0
	for processed < budget && l.staleCount > 0 {
		q := l.popStaleLocked()
		processed++

		// The queue is lazy: a newer scan may have replaced the row or already
		// released it. Only the row still installed in the map is actionable.
		current, ok := l.quarantine[q.device.device]
		if !ok || current != q || !q.device.staleQueued {
			continue
		}
		scanned++
		q.device.staleQueued = false
		if !q.device.inserted || q.device.generation != q.generation {
			l.removeQuarantineLocked(q)
			removed++
		} else {
			kept++
		}
	}

	// The pending queue catches invalidation promptly. The ordered ring also
	// gives compaction a bounded view of rows that are still current, which is
	// what lets a pass report retained rows without walking the whole table.
	if processed < budget && len(l.quarantine) > 0 && len(l.quarantineOrder) > 0 {
		visited := 0
		for processed < budget && visited < len(l.quarantineOrder) && len(l.quarantine) > 0 {
			index := l.quarantineCursor
			l.quarantineCursor = (l.quarantineCursor + 1) % len(l.quarantineOrder)
			visited++
			q := l.quarantineOrder[index]
			if q == nil {
				continue
			}
			current, ok := l.quarantine[q.device.device]
			if !ok || current != q {
				l.quarantineOrder[index] = nil
				continue
			}
			processed++
			scanned++
			if !q.device.inserted || q.device.generation != q.generation {
				q.device.staleQueued = false
				l.removeQuarantineLocked(q)
				removed++
			} else {
				kept++
			}
		}
	}
	if len(l.quarantine) == 0 {
		l.quarantineOrder = nil
		l.quarantineCursor = 0
	}

	l.revision++
	l.stats.Sweeps++
	l.stats.Scanned = scanned
	l.lastSweep = SweepReport{
		Before:   before,
		After:    len(l.quarantine),
		Kept:     kept,
		Removed:  removed,
		Scanned:  0,
		Revision: l.revision,
	}
	report := l.lastSweep
	report.Scanned = scanned
	return report, nil
}

// Snapshot exports the whole ledger as opaque bytes.
func (l *MediaLedger) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	w := snapshotWriter{}
	w.raw(snapshotMagic[:])
	w.raw(make([]byte, 12)) // payload length and checksum, filled below
	payloadStart := len(w.data)

	w.uvarint(uint64(l.cfg.MaxDevices))
	w.uvarint(uint64(l.cfg.MaxQuarantine))
	w.uvarint(uint64(l.cfg.MaxConclusions))
	w.uvarint(uint64(l.cfg.MaxScan))
	w.uvarint(l.revision)
	w.uvarint(l.nextTicket)

	w.uvarint(uint64(len(l.devices)))
	for id, row := range l.devices {
		w.str(id)
		w.uvarint(row.generation)
		w.boolean(row.inserted)
		w.boolean(row.mounted)
		w.uvarint(uint64(row.mounts))
	}

	w.uvarint(uint64(len(l.conclusions)))
	for id, row := range l.conclusions {
		w.str(id)
		w.uvarint(row.generation)
		w.uvarint(uint64(row.findings))
		w.boolean(row.clean)
		w.boolean(row.consumed)
	}

	w.uvarint(uint64(len(l.quarantine)))
	for id, row := range l.quarantine {
		w.str(id)
		w.uvarint(row.generation)
		w.uvarint(uint64(row.findings))
	}

	w.uvarint(uint64(len(l.tickets)))
	for id, row := range l.tickets {
		w.str(id)
		w.str(row.device.device)
		w.uvarint(row.generation)
		w.uvarint(uint64(row.findings))
		w.boolean(row.open)
	}

	writeDeviceView := func(view DeviceView) {
		w.str(view.Device)
		w.uvarint(view.Generation)
		w.boolean(view.Inserted)
		w.boolean(view.Mounted)
		w.uvarint(uint64(view.Mounts))
		w.boolean(view.Quarantined)
	}
	writeDeviceView(l.lastInsert)
	w.str(l.lastScan.Device)
	w.uvarint(l.lastScan.Generation)
	w.uvarint(uint64(l.lastScan.Findings))
	w.boolean(l.lastScan.Clean)
	w.uvarint(uint64(l.lastScan.Scanned))
	w.uvarint(l.lastScan.Revision)
	w.str(l.lastMount.Device)
	w.uvarint(l.lastMount.Generation)
	w.str(l.lastMount.Ticket)
	w.uvarint(uint64(l.lastMount.Mounts))
	w.uvarint(uint64(l.lastMount.Scanned))
	w.uvarint(l.lastMount.Revision)
	w.uvarint(uint64(l.lastSweep.Before))
	w.uvarint(uint64(l.lastSweep.After))
	w.uvarint(uint64(l.lastSweep.Kept))
	w.uvarint(uint64(l.lastSweep.Removed))
	w.uvarint(uint64(l.lastSweep.Scanned))
	w.uvarint(l.lastSweep.Revision)

	w.uvarint(uint64(l.stats.Inserts))
	w.uvarint(uint64(l.stats.Removes))
	w.uvarint(uint64(l.stats.Scans))
	w.uvarint(uint64(l.stats.Mounts))
	w.uvarint(uint64(l.stats.Unmounts))
	w.uvarint(uint64(l.stats.Sweeps))
	w.uvarint(uint64(l.stats.Quarantines))
	w.uvarint(uint64(l.stats.Rejected))
	w.uvarint(uint64(l.stats.Restores))
	w.uvarint(uint64(l.stats.Scanned))

	payload := w.data[payloadStart:]
	binary.LittleEndian.PutUint64(w.data[8:16], uint64(len(payload)))
	binary.LittleEndian.PutUint32(w.data[16:20], crc32.ChecksumIEEE(payload))
	return w.data, nil
}

// Restore replaces the whole ledger with one exported earlier. Bounds, revision,
// devices, conclusions, quarantine rows and tickets are restored together; a
// malformed payload is rejected atomically.
func (l *MediaLedger) Restore(data []byte) error {
	restored, err := decodeMediaSnapshot(data)
	if err != nil {
		return ErrSnapshot
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.cfg = restored.cfg
	l.revision = restored.revision
	l.devices = restored.devices
	l.conclusions = restored.conclusions
	l.quarantine = restored.quarantine
	l.tickets = restored.tickets
	l.nextTicket = restored.nextTicket
	l.stale = restored.stale
	l.staleHead = restored.staleHead
	l.staleCount = restored.staleCount
	l.quarantineOrder = restored.quarantineOrder
	l.quarantineCursor = restored.quarantineCursor
	l.lastInsert = restored.lastInsert
	l.lastScan = restored.lastScan
	l.lastMount = restored.lastMount
	l.lastSweep = restored.lastSweep
	l.stats = restored.stats
	l.stats.Restores++
	return nil
}

// Validate checks the internal consistency of the ledger.
func (l *MediaLedger) Validate() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return validateMediaState(l)
}

// Summary reports the shape of the ledger.
func (l *MediaLedger) Summary() Summary {
	l.mu.Lock()
	defer l.mu.Unlock()
	summary := Summary{
		Devices:     len(l.devices),
		Quarantined: len(l.quarantine),
		Conclusions: len(l.conclusions),
		Revision:    l.revision,
	}
	for _, row := range l.devices {
		if row.inserted {
			summary.Inserted++
		}
		if row.mounted {
			summary.Mounted++
		}
	}
	return summary
}

// Stats reports the counters of the ledger.
func (l *MediaLedger) Stats() Stats {
	l.mu.Lock()
	defer l.mu.Unlock()
	stats := l.stats
	stats.DevicesHeld = len(l.devices)
	stats.QuarantineHeld = len(l.quarantine)
	stats.ConclusionsHeld = len(l.conclusions)
	stats.Revision = l.revision
	return stats
}

// LastInsert reports the most recent accepted insertion.
func (l *MediaLedger) LastInsert() DeviceView {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastInsert
}

// LastScan reports the most recent accepted scan.
func (l *MediaLedger) LastScan() ScanReceipt {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastScan
}

// LastMount reports the most recent committed mount.
func (l *MediaLedger) LastMount() MountReport {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastMount
}

// LastSweep reports the most recent quarantine compaction.
func (l *MediaLedger) LastSweep() SweepReport {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastSweep
}

func (l *MediaLedger) rejectLocked() {
	l.stats.Rejected++
}

func (l *MediaLedger) beginMountLocked(device string, expected uint64) (MountTicket, error) {
	if device == "" {
		return MountTicket{}, ErrArgument
	}
	row, ok := l.devices[device]
	if !ok {
		return MountTicket{}, ErrUnknownDevice
	}
	if !row.inserted {
		return MountTicket{}, ErrDeviceMissing
	}
	if expected != row.generation {
		return MountTicket{}, ErrGeneration
	}
	if row.mounted {
		return MountTicket{}, ErrDeviceMounted
	}
	if q, ok := l.quarantine[device]; ok && q.generation == row.generation {
		return MountTicket{}, ErrQuarantined
	}
	conclusion, ok := l.conclusions[device]
	if !ok || conclusion.device != row || conclusion.generation != row.generation ||
		!conclusion.clean || conclusion.consumed {
		return MountTicket{}, ErrNotScanned
	}

	l.nextTicket++
	id := "mount-" + strconv.FormatUint(l.nextTicket, 10)
	l.tickets[id] = &ticketRow{
		ticket:     id,
		device:     row,
		generation: row.generation,
		findings:   conclusion.findings,
		open:       true,
	}
	return MountTicket{
		Ticket:     id,
		Device:     device,
		Generation: row.generation,
		Findings:   conclusion.findings,
	}, nil
}

func (l *MediaLedger) commitMountLocked(ticket string) (MountReport, error) {
	prepared, ok := l.tickets[ticket]
	if !ok {
		return MountReport{}, ErrUnknownTicket
	}
	if !prepared.open {
		return MountReport{}, ErrTicketClosed
	}

	row := prepared.device
	if row == nil {
		return MountReport{}, ErrUnknownTicket
	}
	if row.generation != prepared.generation {
		return MountReport{}, ErrGeneration
	}
	if !row.inserted {
		return MountReport{}, ErrDeviceMissing
	}
	if row.mounted {
		return MountReport{}, ErrDeviceMounted
	}
	if q, ok := l.quarantine[row.device]; ok && q.generation == row.generation {
		return MountReport{}, ErrQuarantined
	}
	conclusion, ok := l.conclusions[row.device]
	if !ok || conclusion.device != row || conclusion.generation != row.generation ||
		conclusion.generation != prepared.generation || !conclusion.clean || conclusion.consumed {
		return MountReport{}, ErrNotScanned
	}

	prepared.open = false
	conclusion.consumed = true
	row.mounted = true
	row.mounts++
	l.revision++
	l.stats.Mounts++
	l.stats.Scanned = 0
	l.lastMount = MountReport{
		Device:     row.device,
		Generation: row.generation,
		Ticket:     prepared.ticket,
		Mounts:     row.mounts,
		Scanned:    0,
		Revision:   l.revision,
	}
	return l.lastMount, nil
}

func (l *MediaLedger) releaseQuarantineLocked(device string) {
	q, ok := l.quarantine[device]
	if !ok {
		return
	}
	q.device.staleQueued = false
	l.removeQuarantineLocked(q)
}

func (l *MediaLedger) removeQuarantineLocked(q *quarantineRow) {
	if q == nil || q.device == nil {
		return
	}
	delete(l.quarantine, q.device.device)
	if q.slot >= 0 && q.slot < len(l.quarantineOrder) && l.quarantineOrder[q.slot] == q {
		l.quarantineOrder[q.slot] = nil
	}
}

func (l *MediaLedger) markStaleLocked(q *quarantineRow) {
	if q == nil || q.device == nil || q.device.staleQueued {
		return
	}
	q.device.staleQueued = true
	l.pushStaleLocked(q)
}

func (l *MediaLedger) pushStaleLocked(q *quarantineRow) {
	if l.staleCount == len(l.stale) {
		size := len(l.stale) * 2
		if size == 0 {
			size = 64
		}
		next := make([]*quarantineRow, size)
		for i := 0; i < l.staleCount; i++ {
			next[i] = l.stale[(l.staleHead+i)%len(l.stale)]
		}
		l.stale = next
		l.staleHead = 0
	}
	index := (l.staleHead + l.staleCount) % len(l.stale)
	l.stale[index] = q
	l.staleCount++
}

func (l *MediaLedger) popStaleLocked() *quarantineRow {
	q := l.stale[l.staleHead]
	l.stale[l.staleHead] = nil
	l.staleHead = (l.staleHead + 1) % len(l.stale)
	l.staleCount--
	if l.staleCount == 0 {
		l.staleHead = 0
	}
	return q
}

func (l *MediaLedger) deviceView(row *deviceRow) DeviceView {
	view := DeviceView{
		Device:     row.device,
		Generation: row.generation,
		Inserted:   row.inserted,
		Mounted:    row.mounted,
		Mounts:     row.mounts,
	}
	if scan, ok := l.quarantine[row.device]; ok && scan.generation == row.generation {
		view.Quarantined = true
	}
	return view
}

func scanResult(row *conclusionRow) ScanResult {
	return ScanResult{
		Device:     row.device.device,
		Generation: row.generation,
		Findings:   row.findings,
		Clean:      row.clean,
		Consumed:   row.consumed,
	}
}

func quarantineView(row *quarantineRow) QuarantineView {
	return QuarantineView{Device: row.device.device, Generation: row.generation, Findings: row.findings}
}

var snapshotMagic = [8]byte{'M', 'E', 'D', 'I', 'A', 'L', 'G', 1}

type snapshotWriter struct {
	data []byte
}

func (w *snapshotWriter) raw(value []byte) {
	w.data = append(w.data, value...)
}

func (w *snapshotWriter) uvarint(value uint64) {
	var encoded [binary.MaxVarintLen64]byte
	n := binary.PutUvarint(encoded[:], value)
	w.raw(encoded[:n])
}

func (w *snapshotWriter) str(value string) {
	w.uvarint(uint64(len(value)))
	w.raw([]byte(value))
}

func (w *snapshotWriter) boolean(value bool) {
	if value {
		w.data = append(w.data, 1)
	} else {
		w.data = append(w.data, 0)
	}
}

type snapshotReader struct {
	data []byte
	off  int
}

func (r *snapshotReader) remaining() int {
	return len(r.data) - r.off
}

func (r *snapshotReader) uvarint() (uint64, bool) {
	if r.off >= len(r.data) {
		return 0, false
	}
	value, n := binary.Uvarint(r.data[r.off:])
	if n <= 0 {
		return 0, false
	}
	r.off += n
	return value, true
}

func (r *snapshotReader) str() (string, bool) {
	size, ok := r.uvarint()
	if !ok || size > uint64(r.remaining()) {
		return "", false
	}
	value := string(r.data[r.off : r.off+int(size)])
	r.off += int(size)
	return value, true
}

func (r *snapshotReader) boolean() (bool, bool) {
	if r.off >= len(r.data) {
		return false, false
	}
	value := r.data[r.off]
	r.off++
	if value > 1 {
		return false, false
	}
	return value == 1, true
}

func (r *snapshotReader) count(limit int, minimumRecordBytes int) (int, bool) {
	value, ok := r.uvarint()
	if !ok || minimumRecordBytes <= 0 || value > uint64(limit) ||
		value > uint64(r.remaining()/minimumRecordBytes) {
		return 0, false
	}
	return int(value), true
}

func (r *snapshotReader) intValue() (int, bool) {
	value, ok := r.uvarint()
	if !ok || value > uint64(^uint(0)>>1) {
		return 0, false
	}
	return int(value), true
}

func (r *snapshotReader) int64Value() (int64, bool) {
	value, ok := r.uvarint()
	if !ok || value > uint64(1<<63-1) {
		return 0, false
	}
	return int64(value), true
}

func decodeMediaSnapshot(data []byte) (*MediaLedger, error) {
	if len(data) < 20 || !bytes.Equal(data[:8], snapshotMagic[:]) {
		return nil, ErrSnapshot
	}
	payloadSize := binary.LittleEndian.Uint64(data[8:16])
	if payloadSize != uint64(len(data)-20) ||
		crc32.ChecksumIEEE(data[20:]) != binary.LittleEndian.Uint32(data[16:20]) {
		return nil, ErrSnapshot
	}

	r := &snapshotReader{data: data[20:]}
	maxDevices, ok := r.intValue()
	if !ok {
		return nil, ErrSnapshot
	}
	maxQuarantine, ok := r.intValue()
	if !ok {
		return nil, ErrSnapshot
	}
	maxConclusions, ok := r.intValue()
	if !ok {
		return nil, ErrSnapshot
	}
	maxScan, ok := r.intValue()
	if !ok {
		return nil, ErrSnapshot
	}
	if maxDevices <= 0 || maxQuarantine <= 0 || maxConclusions <= 0 || maxScan <= 0 {
		return nil, ErrSnapshot
	}
	revision, ok := r.uvarint()
	if !ok {
		return nil, ErrSnapshot
	}
	nextTicket, ok := r.uvarint()
	if !ok {
		return nil, ErrSnapshot
	}

	state := &MediaLedger{
		cfg: Config{
			MaxDevices:     maxDevices,
			MaxQuarantine:  maxQuarantine,
			MaxConclusions: maxConclusions,
			MaxScan:        maxScan,
		},
		revision:    revision,
		nextTicket:  nextTicket,
		devices:     make(map[string]*deviceRow),
		conclusions: make(map[string]*conclusionRow),
		quarantine:  make(map[string]*quarantineRow),
		tickets:     make(map[string]*ticketRow),
	}

	deviceCount, ok := r.count(maxDevices, 5)
	if !ok {
		return nil, ErrSnapshot
	}
	state.devices = make(map[string]*deviceRow, deviceCount)
	for i := 0; i < deviceCount; i++ {
		id, ok := r.str()
		if !ok {
			return nil, ErrSnapshot
		}
		generation, ok := r.uvarint()
		if !ok {
			return nil, ErrSnapshot
		}
		inserted, ok := r.boolean()
		if !ok {
			return nil, ErrSnapshot
		}
		mounted, ok := r.boolean()
		if !ok {
			return nil, ErrSnapshot
		}
		mounts, ok := r.intValue()
		if !ok || id == "" || generation == 0 || (mounted && !inserted) {
			return nil, ErrSnapshot
		}
		if _, exists := state.devices[id]; exists {
			return nil, ErrSnapshot
		}
		state.devices[id] = &deviceRow{
			device:     id,
			generation: generation,
			inserted:   inserted,
			mounted:    mounted,
			mounts:     mounts,
		}
	}

	conclusionCount, ok := r.count(maxConclusions, 5)
	if !ok {
		return nil, ErrSnapshot
	}
	state.conclusions = make(map[string]*conclusionRow, conclusionCount)
	for i := 0; i < conclusionCount; i++ {
		id, ok := r.str()
		if !ok {
			return nil, ErrSnapshot
		}
		generation, ok := r.uvarint()
		if !ok {
			return nil, ErrSnapshot
		}
		findings, ok := r.intValue()
		if !ok {
			return nil, ErrSnapshot
		}
		clean, ok := r.boolean()
		if !ok {
			return nil, ErrSnapshot
		}
		consumed, ok := r.boolean()
		if !ok {
			return nil, ErrSnapshot
		}
		device, exists := state.devices[id]
		if !exists || !device.inserted || generation == 0 || generation != device.generation || clean != (findings == 0) {
			return nil, ErrSnapshot
		}
		if _, exists := state.conclusions[id]; exists {
			return nil, ErrSnapshot
		}
		state.conclusions[id] = &conclusionRow{
			device:     device,
			generation: generation,
			findings:   findings,
			clean:      clean,
			consumed:   consumed,
		}
	}

	quarantineCount, ok := r.count(maxQuarantine, 3)
	if !ok {
		return nil, ErrSnapshot
	}
	state.quarantine = make(map[string]*quarantineRow, quarantineCount)
	for i := 0; i < quarantineCount; i++ {
		id, ok := r.str()
		if !ok {
			return nil, ErrSnapshot
		}
		generation, ok := r.uvarint()
		if !ok {
			return nil, ErrSnapshot
		}
		findings, ok := r.intValue()
		if !ok {
			return nil, ErrSnapshot
		}
		device, exists := state.devices[id]
		if !exists || generation == 0 || findings <= 0 {
			return nil, ErrSnapshot
		}
		if _, exists := state.quarantine[id]; exists {
			return nil, ErrSnapshot
		}
		state.quarantine[id] = &quarantineRow{
			device:     device,
			generation: generation,
			findings:   findings,
		}
	}
	state.quarantineOrder = make([]*quarantineRow, 0, quarantineCount)
	for _, q := range state.quarantine {
		q.slot = len(state.quarantineOrder)
		state.quarantineOrder = append(state.quarantineOrder, q)
	}

	ticketCount, ok := r.count(r.remaining(), 5)
	if !ok {
		return nil, ErrSnapshot
	}
	state.tickets = make(map[string]*ticketRow, ticketCount)
	for i := 0; i < ticketCount; i++ {
		id, ok := r.str()
		if !ok {
			return nil, ErrSnapshot
		}
		deviceID, ok := r.str()
		if !ok {
			return nil, ErrSnapshot
		}
		generation, ok := r.uvarint()
		if !ok {
			return nil, ErrSnapshot
		}
		findings, ok := r.intValue()
		if !ok {
			return nil, ErrSnapshot
		}
		open, ok := r.boolean()
		if !ok {
			return nil, ErrSnapshot
		}
		device, exists := state.devices[deviceID]
		if !exists || id == "" || generation == 0 {
			return nil, ErrSnapshot
		}
		if _, exists := state.tickets[id]; exists {
			return nil, ErrSnapshot
		}
		state.tickets[id] = &ticketRow{
			ticket:     id,
			device:     device,
			generation: generation,
			findings:   findings,
			open:       open,
		}
	}

	readDeviceView := func() (DeviceView, bool) {
		var view DeviceView
		id, ok := r.str()
		if !ok {
			return view, false
		}
		generation, ok := r.uvarint()
		if !ok {
			return view, false
		}
		inserted, ok := r.boolean()
		if !ok {
			return view, false
		}
		mounted, ok := r.boolean()
		if !ok {
			return view, false
		}
		mounts, ok := r.intValue()
		if !ok {
			return view, false
		}
		quarantined, ok := r.boolean()
		if !ok {
			return view, false
		}
		return DeviceView{
			Device:      id,
			Generation:  generation,
			Inserted:    inserted,
			Mounted:     mounted,
			Mounts:      mounts,
			Quarantined: quarantined,
		}, true
	}
	state.lastInsert, ok = readDeviceView()
	if !ok {
		return nil, ErrSnapshot
	}
	state.lastScan.Device, ok = r.str()
	if !ok {
		return nil, ErrSnapshot
	}
	if state.lastScan.Generation, ok = r.uvarint(); !ok {
		return nil, ErrSnapshot
	}
	if state.lastScan.Findings, ok = r.intValue(); !ok {
		return nil, ErrSnapshot
	}
	if state.lastScan.Clean, ok = r.boolean(); !ok {
		return nil, ErrSnapshot
	}
	if state.lastScan.Scanned, ok = r.intValue(); !ok {
		return nil, ErrSnapshot
	}
	if state.lastScan.Revision, ok = r.uvarint(); !ok {
		return nil, ErrSnapshot
	}
	state.lastMount.Device, ok = r.str()
	if !ok {
		return nil, ErrSnapshot
	}
	if state.lastMount.Generation, ok = r.uvarint(); !ok {
		return nil, ErrSnapshot
	}
	state.lastMount.Ticket, ok = r.str()
	if !ok {
		return nil, ErrSnapshot
	}
	if state.lastMount.Mounts, ok = r.intValue(); !ok {
		return nil, ErrSnapshot
	}
	if state.lastMount.Scanned, ok = r.intValue(); !ok {
		return nil, ErrSnapshot
	}
	if state.lastMount.Revision, ok = r.uvarint(); !ok {
		return nil, ErrSnapshot
	}
	if state.lastSweep.Before, ok = r.intValue(); !ok {
		return nil, ErrSnapshot
	}
	if state.lastSweep.After, ok = r.intValue(); !ok {
		return nil, ErrSnapshot
	}
	if state.lastSweep.Kept, ok = r.intValue(); !ok {
		return nil, ErrSnapshot
	}
	if state.lastSweep.Removed, ok = r.intValue(); !ok {
		return nil, ErrSnapshot
	}
	if state.lastSweep.Scanned, ok = r.intValue(); !ok {
		return nil, ErrSnapshot
	}
	if state.lastSweep.Revision, ok = r.uvarint(); !ok {
		return nil, ErrSnapshot
	}

	if state.stats.Inserts, ok = r.int64Value(); !ok {
		return nil, ErrSnapshot
	}
	if state.stats.Removes, ok = r.int64Value(); !ok {
		return nil, ErrSnapshot
	}
	if state.stats.Scans, ok = r.int64Value(); !ok {
		return nil, ErrSnapshot
	}
	if state.stats.Mounts, ok = r.int64Value(); !ok {
		return nil, ErrSnapshot
	}
	if state.stats.Unmounts, ok = r.int64Value(); !ok {
		return nil, ErrSnapshot
	}
	if state.stats.Sweeps, ok = r.int64Value(); !ok {
		return nil, ErrSnapshot
	}
	if state.stats.Quarantines, ok = r.int64Value(); !ok {
		return nil, ErrSnapshot
	}
	if state.stats.Rejected, ok = r.int64Value(); !ok {
		return nil, ErrSnapshot
	}
	if state.stats.Restores, ok = r.int64Value(); !ok {
		return nil, ErrSnapshot
	}
	if state.stats.Scanned, ok = r.intValue(); !ok {
		return nil, ErrSnapshot
	}
	if r.remaining() != 0 {
		return nil, ErrSnapshot
	}

	for _, q := range state.quarantine {
		if !q.device.inserted || q.device.generation != q.generation {
			q.device.staleQueued = true
			state.pushStaleLocked(q)
		}
	}
	if err := validateMediaState(state); err != nil {
		return nil, ErrSnapshot
	}
	return state, nil
}

func validateMediaState(l *MediaLedger) error {
	if l.cfg.MaxDevices <= 0 || l.cfg.MaxQuarantine <= 0 || l.cfg.MaxConclusions <= 0 || l.cfg.MaxScan <= 0 {
		return ErrInvariant
	}
	if len(l.devices) > l.cfg.MaxDevices || len(l.conclusions) > l.cfg.MaxConclusions ||
		len(l.quarantine) > l.cfg.MaxQuarantine {
		return ErrInvariant
	}
	for id, row := range l.devices {
		if row == nil || row.device != id || row.generation == 0 || row.mounts < 0 || (row.mounted && !row.inserted) {
			return ErrInvariant
		}
	}
	for id, row := range l.conclusions {
		if row == nil || row.device == nil || row.device.device != id || row.generation == 0 ||
			row.findings < 0 || row.clean != (row.findings == 0) ||
			!row.device.inserted || row.device.generation != row.generation {
			return ErrInvariant
		}
	}
	for id, row := range l.quarantine {
		if row == nil || row.device == nil || row.device.device != id || row.generation == 0 || row.findings <= 0 ||
			row.slot < 0 || row.slot >= len(l.quarantineOrder) || l.quarantineOrder[row.slot] != row {
			return ErrInvariant
		}
	}
	for id, row := range l.tickets {
		if row == nil || row.device == nil || row.ticket != id || row.device.device == "" || row.generation == 0 || row.findings < 0 {
			return ErrInvariant
		}
	}
	if l.staleCount < 0 || l.staleCount > len(l.stale) || (len(l.stale) > 0 && l.staleHead >= len(l.stale)) {
		return ErrInvariant
	}
	return nil
}
