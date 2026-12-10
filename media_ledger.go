package task

import (
	"errors"
	"sort"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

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
}

// conclusionRow keeps the latest scan conclusion of one device.
type conclusionRow struct {
	device     string
	generation uint64
	findings   int
	clean      bool
	consumed   bool
}

// quarantineRow keeps one quarantined scan.
type quarantineRow struct {
	device     string
	generation uint64
	findings   int
}

// ticketRow keeps one prepared mount.
type ticketRow struct {
	ticket     string
	device     string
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
	lastInsert  DeviceView
	lastScan    ScanReceipt
	lastMount   MountReport
	lastSweep   SweepReport
	stats       Stats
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
	return l.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and must not fall below the devices, conclusions or quarantined scans
// the ledger already holds. A rejected configuration leaves the previous bounds
// untouched.
func (l *MediaLedger) Configure(cfg Config) error {
	return errNotImplemented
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
// non-empty, the generation must be positive, a currently inserted device may
// not be inserted again, a reinserted device must advance its generation and the
// device table must still have room.
func (l *MediaLedger) InsertDevice(device string, generation uint64) (DeviceView, error) {
	return DeviceView{}, errNotImplemented
}

// RemoveDevice removes one inserted device. The expected generation must match
// the current generation and the device must not be mounted. The generation is
// kept so a later insertion must advance past it.
func (l *MediaLedger) RemoveDevice(device string, expected uint64) (DeviceView, error) {
	return DeviceView{}, errNotImplemented
}

// ScanDevice records one scan conclusion for the current generation. The device
// must be inserted and the expected generation must match; a scan with findings
// quarantines the device, a clean scan releases a previous quarantine.
func (l *MediaLedger) ScanDevice(device string, findings int, expected uint64) (ScanReceipt, error) {
	return ScanReceipt{}, errNotImplemented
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
	return MountTicket{}, errNotImplemented
}

// CommitMount completes one prepared mount. The ticket must still be open, the
// device must still be inserted at the ticket generation and the clean
// conclusion of that generation must still exist and be unconsumed. A committed
// mount consumes the conclusion, so the device must be rescanned before it can
// be mounted again.
func (l *MediaLedger) CommitMount(ticket string) (MountReport, error) {
	return MountReport{}, errNotImplemented
}

// AbortMount closes one open mount ticket without mounting the device.
func (l *MediaLedger) AbortMount(ticket string) error {
	return errNotImplemented
}

// MountDevice prepares and commits one mount in a single call.
func (l *MediaLedger) MountDevice(device string, expected uint64) (MountReport, error) {
	return MountReport{}, errNotImplemented
}

// UnmountDevice unmounts one mounted device. The expected generation must match
// the current generation. The consumed scan conclusion stays consumed.
func (l *MediaLedger) UnmountDevice(device string, expected uint64) (DeviceView, error) {
	return DeviceView{}, errNotImplemented
}

// SweepQuarantine compacts scan conclusions and quarantine rows that belong to a
// removed device or to an older generation. The report counts the quarantine
// rows held before and after the pass.
func (l *MediaLedger) SweepQuarantine() (SweepReport, error) {
	return SweepReport{}, errNotImplemented
}

// Snapshot exports the whole ledger as opaque bytes.
func (l *MediaLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger with one exported earlier. Bounds, revision,
// devices, conclusions, quarantine rows and tickets are restored together; a
// malformed payload is rejected atomically.
func (l *MediaLedger) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the ledger.
func (l *MediaLedger) Validate() error {
	return errNotImplemented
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
		Device:     row.device,
		Generation: row.generation,
		Findings:   row.findings,
		Clean:      row.clean,
		Consumed:   row.consumed,
	}
}

func quarantineView(row *quarantineRow) QuarantineView {
	return QuarantineView{Device: row.device, Generation: row.generation, Findings: row.findings}
}
