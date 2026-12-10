package task

import (
	"errors"
	"sort"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the NVMe-oF ownership-handover ledger.
var (
	ErrConfig              = errors.New("invalid nvmeof config")
	ErrArgument            = errors.New("invalid nvmeof argument")
	ErrUnknownController   = errors.New("unknown nvmeof controller")
	ErrDuplicateController = errors.New("nvmeof controller already registered")
	ErrControllerLimit     = errors.New("controller table full")
	ErrControllerState     = errors.New("controller is not in the required state")
	ErrUnknownNamespace    = errors.New("unknown nvmeof namespace")
	ErrDuplicateNamespace  = errors.New("nvmeof namespace already registered")
	ErrNamespaceLimit      = errors.New("namespace table full")
	ErrUnknownUpgrade      = errors.New("unknown upgrade ticket")
	ErrDuplicateUpgrade    = errors.New("controller already has an open upgrade")
	ErrUpgradeLimit        = errors.New("upgrade table full")
	ErrUpgradeClosed       = errors.New("upgrade ticket already closed")
	ErrNoUpgrade           = errors.New("controller has no open upgrade")
	ErrUpgradeMismatch     = errors.New("open upgrade does not connect the two controllers")
	ErrNamespacesPending   = errors.New("source controller still owns namespaces")
	ErrUnknownTransfer     = errors.New("unknown transfer ticket")
	ErrDuplicateTransfer   = errors.New("namespace already has an open transfer")
	ErrTransferLimit       = errors.New("transfer table full")
	ErrTransferClosed      = errors.New("transfer ticket already closed")
	ErrOwnershipGen        = errors.New("ownership generation is not the next one")
	ErrOwnershipStale      = errors.New("ownership generation does not match the namespace")
	ErrUnknownIO           = errors.New("unknown in-flight io")
	ErrDuplicateIO         = errors.New("io identifier already in the queue")
	ErrInflightLimit       = errors.New("namespace io queue full")
	ErrIOClosed            = errors.New("io already completed")
	ErrSnapshot            = errors.New("malformed nvmeof snapshot")
	ErrInvariant           = errors.New("nvmeof ledger invariant violated")
)

// Config bounds one NVMe-oF ownership-handover ledger. Every bound must be
// positive.
type Config struct {
	MaxControllers             int // controllers that may be registered at once
	MaxNamespacesPerController int // namespaces one controller may own
	MaxInflightPerNamespace    int // io rows one namespace may hold at once
	MaxPendingTransfers        int // open transfers the ledger may hold
	MaxScan                    int // entries one operation may inspect
}

// ControllerView reports one controller.
type ControllerView struct {
	Controller string
	State      string
	Namespaces int
}

// NamespaceView reports one namespace.
type NamespaceView struct {
	Namespace    string
	Owner        string
	OwnershipGen uint64
	Inflight     int
	Completed    int
}

// IOView reports one io row of a namespace queue.
type IOView struct {
	IO        string
	Namespace string
	OwnerGen  uint64
	State     string
}

// UpgradeTicket is one open controller upgrade.
type UpgradeTicket struct {
	Ticket string
	Source string
	Target string
	Open   bool
}

// UpgradeReport describes one committed upgrade.
type UpgradeReport struct {
	Ticket    string
	Source    string
	Target    string
	Remaining int
	Scanned   int
	Revision  uint64
}

// RollbackReport describes one rolled-back upgrade.
type RollbackReport struct {
	Ticket    string
	Source    string
	Target    string
	Transfers int
	Scanned   int
	Revision  uint64
}

// TransferTicket is one open namespace handover.
type TransferTicket struct {
	Ticket       string
	Namespace    string
	From         string
	To           string
	OwnershipGen uint64
	Open         bool
}

// TransferReceipt describes one committed handover.
type TransferReceipt struct {
	Namespace    string
	From         string
	To           string
	OwnershipGen uint64
	Drained      int
	Scanned      int
	Revision     uint64
}

// IOTicket is one admitted in-flight io.
type IOTicket struct {
	IO        string
	Namespace string
	OwnerGen  uint64
}

// IOReport describes one completed io.
type IOReport struct {
	IO        string
	Namespace string
	OwnerGen  uint64
	Inflight  int
	Scanned   int
	Revision  uint64
}

// CompactReport describes one queue compaction.
type CompactReport struct {
	Namespace string
	Dropped   int
	Inflight  int
	Scanned   int
	Revision  uint64
}

// Summary reports the shape of the ledger.
type Summary struct {
	Controllers   int
	Namespaces    int
	Inflight      int
	Completed     int
	OpenUpgrades  int
	OpenTransfers int
	Revision      uint64
}

// Stats counts the activity of one ledger.
type Stats struct {
	Controllers     int64
	Namespaces      int64
	Upgrades        int64
	Rollbacks       int64
	Transfers       int64
	Admitted        int64
	Completed       int64
	Compacted       int64
	Rejected        int64
	Restores        int64
	Scanned         int
	ControllersHeld int
	NamespacesHeld  int
	InflightHeld    int
	Revision        uint64
}

// controllerRow keeps one controller and its owned namespaces.
type controllerRow struct {
	controller string
	state      string
	namespaces map[string]struct{}
}

// ioRow keeps one io row of a namespace queue.
type ioRow struct {
	io        string
	namespace string
	ownerGen  uint64
	state     string
	order     uint64
}

// namespaceRow keeps one namespace, its owner and its io queue.
type namespaceRow struct {
	namespace    string
	owner        string
	ownershipGen uint64
	rows         map[string]*ioRow
}

// upgradeRow is one controller upgrade.
type upgradeRow struct {
	ticket string
	source string
	target string
	open   bool
}

// transferRow is one namespace handover.
type transferRow struct {
	ticket       string
	namespace    string
	from         string
	to           string
	ownershipGen uint64
	open         bool
}

// NVMeOFHandoverLedger arbitrates the controller table and the namespace
// ownership table. The controller side keeps the state of every controller and
// the open upgrades; the namespace side keeps the owner, the ownership
// generation and the io queue of every namespace and the open transfers. Both
// sides share one controller cap, one namespace cap, one queue cap, one transfer
// cap, one ledger revision and one set of counters.
type NVMeOFHandoverLedger struct {
	cfg Config

	mu               sync.Mutex
	revision         uint64
	controllers      map[string]*controllerRow
	namespaces       map[string]*namespaceRow
	upgrades         map[string]*upgradeRow
	transfers        map[string]*transferRow
	pendingUpgrades  map[string]string
	pendingTransfers map[string]string
	nextUpgrade      uint64
	nextTransfer     uint64
	nextOrder        uint64
	lastTransfer     TransferReceipt
	lastIO           IOReport
	stats            Stats
}

// NewNVMeOFHandoverLedger builds an empty ledger with the given bounds.
func NewNVMeOFHandoverLedger(cfg Config) *NVMeOFHandoverLedger {
	return &NVMeOFHandoverLedger{
		cfg:              cfg,
		controllers:      make(map[string]*controllerRow),
		namespaces:       make(map[string]*namespaceRow),
		upgrades:         make(map[string]*upgradeRow),
		transfers:        make(map[string]*transferRow),
		pendingUpgrades:  make(map[string]string),
		pendingTransfers: make(map[string]string),
	}
}

// Config returns the bounds the ledger was built with.
func (l *NVMeOFHandoverLedger) Config() Config {
	return l.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and must not fall below the controllers, namespaces or io rows the
// ledger already holds. A rejected configuration leaves the previous bounds
// untouched.
func (l *NVMeOFHandoverLedger) Configure(cfg Config) error {
	return errNotImplemented
}

// Generation reports the current revision of the whole ledger.
func (l *NVMeOFHandoverLedger) Generation() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.revision
}

// ControllerCount reports how many controllers are registered.
func (l *NVMeOFHandoverLedger) ControllerCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.controllers)
}

// Controllers lists the registered controllers in ascending identifier order.
func (l *NVMeOFHandoverLedger) Controllers() []ControllerView {
	l.mu.Lock()
	defer l.mu.Unlock()
	ids := make([]string, 0, len(l.controllers))
	for id := range l.controllers {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	views := make([]ControllerView, 0, len(ids))
	for _, id := range ids {
		views = append(views, controllerView(l.controllers[id]))
	}
	return views
}

// Controller reports one registered controller.
func (l *NVMeOFHandoverLedger) Controller(controller string) (ControllerView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.controllers[controller]
	if !ok {
		return ControllerView{}, false
	}
	return controllerView(row), true
}

// NamespaceCount reports how many namespaces one controller owns.
func (l *NVMeOFHandoverLedger) NamespaceCount(controller string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.controllers[controller]
	if !ok {
		return 0
	}
	return len(row.namespaces)
}

// Namespaces lists the namespaces owned by one controller in ascending
// identifier order.
func (l *NVMeOFHandoverLedger) Namespaces(controller string) []NamespaceView {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.controllers[controller]
	if !ok {
		return nil
	}
	ids := make([]string, 0, len(row.namespaces))
	for id := range row.namespaces {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	views := make([]NamespaceView, 0, len(ids))
	for _, id := range ids {
		views = append(views, namespaceView(l.namespaces[id]))
	}
	return views
}

// Namespace reports one registered namespace.
func (l *NVMeOFHandoverLedger) Namespace(namespace string) (NamespaceView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.namespaces[namespace]
	if !ok {
		return NamespaceView{}, false
	}
	return namespaceView(row), true
}

// IOCount reports how many io rows one namespace queue holds.
func (l *NVMeOFHandoverLedger) IOCount(namespace string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.namespaces[namespace]
	if !ok {
		return 0
	}
	return len(row.rows)
}

// IOs lists the io rows of one namespace queue in admission order.
func (l *NVMeOFHandoverLedger) IOs(namespace string) []IOView {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.namespaces[namespace]
	if !ok {
		return nil
	}
	return l.ioViews(row, "")
}

// Inflight lists the in-flight io rows of one namespace queue in admission
// order.
func (l *NVMeOFHandoverLedger) Inflight(namespace string) []IOView {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.namespaces[namespace]
	if !ok {
		return nil
	}
	return l.ioViews(row, "inflight")
}

// IO reports one io row by identifier.
func (l *NVMeOFHandoverLedger) IO(io string) (IOView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, row := range l.namespaces {
		if ioRow, ok := row.rows[io]; ok {
			return ioView(ioRow), true
		}
	}
	return IOView{}, false
}

// UpgradeCount reports how many upgrade tickets the ledger holds.
func (l *NVMeOFHandoverLedger) UpgradeCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.upgrades)
}

// Upgrade reports one upgrade ticket.
func (l *NVMeOFHandoverLedger) Upgrade(ticket string) (UpgradeTicket, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.upgrades[ticket]
	if !ok {
		return UpgradeTicket{}, false
	}
	return UpgradeTicket{Ticket: row.ticket, Source: row.source, Target: row.target, Open: row.open}, true
}

// TransferPending reports the open transfer of one namespace.
func (l *NVMeOFHandoverLedger) TransferPending(namespace string) (TransferTicket, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	ticketID, ok := l.pendingTransfers[namespace]
	if !ok {
		return TransferTicket{}, false
	}
	row, ok := l.transfers[ticketID]
	if !ok || !row.open {
		return TransferTicket{}, false
	}
	return TransferTicket{
		Ticket:       row.ticket,
		Namespace:    row.namespace,
		From:         row.from,
		To:           row.to,
		OwnershipGen: row.ownershipGen,
		Open:         true,
	}, true
}

// AddController registers one controller. The identifier must be non-empty,
// must be unique and the controller table must still have room. A new
// controller starts active with no namespaces.
func (l *NVMeOFHandoverLedger) AddController(controller string) (ControllerView, error) {
	return ControllerView{}, errNotImplemented
}

// AddNamespace registers one namespace under one active controller. The
// identifier must be non-empty and unique, the controller must exist and be
// active, and the controller's namespace capacity must still have room. A new
// namespace starts at ownership generation one with an empty io queue.
func (l *NVMeOFHandoverLedger) AddNamespace(namespace string, controller string) (NamespaceView, error) {
	return NamespaceView{}, errNotImplemented
}

// BeginUpgrade opens one controller upgrade. Both controllers must exist, must
// differ, both must be active and neither may already take part in an open
// upgrade. An accepted begin marks the source as upgrading and records the
// ticket.
func (l *NVMeOFHandoverLedger) BeginUpgrade(source string, target string) (UpgradeTicket, error) {
	return UpgradeTicket{}, errNotImplemented
}

// CommitUpgrade completes one controller upgrade. The ticket must still be open,
// the source must still be upgrading and must no longer own any namespace. An
// accepted commit retires the source and leaves the target active.
func (l *NVMeOFHandoverLedger) CommitUpgrade(ticket string) (UpgradeReport, error) {
	return UpgradeReport{}, errNotImplemented
}

// RollbackUpgrade cancels the open upgrade of one source controller. The source
// must have an open upgrade; an accepted rollback closes the upgrade, closes
// every open transfer of the source and leaves the source active.
func (l *NVMeOFHandoverLedger) RollbackUpgrade(source string) (RollbackReport, error) {
	return RollbackReport{}, errNotImplemented
}

// BeginTransfer opens one namespace handover. The namespace must exist, the
// target controller must exist and be active, the source controller must have an
// open upgrade that targets the same controller, the requested ownership
// generation must be exactly one step above the current one, and the namespace
// must not already have an open transfer.
func (l *NVMeOFHandoverLedger) BeginTransfer(namespace string, to string, ownershipGen uint64) (TransferTicket, error) {
	return TransferTicket{}, errNotImplemented
}

// CommitTransfer completes one namespace handover. The ticket must still be open,
// the namespace must still be owned by the source under the previous generation
// and the source upgrade must still be open with the same target. An accepted
// commit drains every in-flight io of the namespace, moves ownership to the
// target and advances the ownership generation.
func (l *NVMeOFHandoverLedger) CommitTransfer(ticket string) (TransferReceipt, error) {
	return TransferReceipt{}, errNotImplemented
}

// AbortTransfer closes one open transfer without moving ownership.
func (l *NVMeOFHandoverLedger) AbortTransfer(ticket string) error {
	return errNotImplemented
}

// BeginIO admits one in-flight io on one namespace. The io identifier must be
// non-empty and must not already be in the queue, the namespace must exist, the
// requested ownership generation must equal the namespace's current generation
// and the queue must still have room. A new io row starts in flight.
func (l *NVMeOFHandoverLedger) BeginIO(namespace string, io string, ownerGen uint64) (IOTicket, error) {
	return IOTicket{}, errNotImplemented
}

// CompleteIO completes one in-flight io. The io must still be in flight and the
// requested ownership generation must equal the generation recorded at
// admission. An accepted completion moves the row to completed.
func (l *NVMeOFHandoverLedger) CompleteIO(io string, ownerGen uint64) (IOReport, error) {
	return IOReport{}, errNotImplemented
}

// CompactInflight compacts the io queue of one namespace. The newest keep
// completed rows stay in the queue, older completed rows are dropped and in-flight
// rows are never dropped. A pass that drops nothing leaves the revision
// untouched.
func (l *NVMeOFHandoverLedger) CompactInflight(namespace string, keep int) (CompactReport, error) {
	return CompactReport{}, errNotImplemented
}

// Snapshot exports the whole ledger as opaque bytes.
func (l *NVMeOFHandoverLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger with one exported earlier. Bounds, revision,
// controllers, namespaces, ownership generations, io queues, open upgrades and
// open transfers are restored together; a malformed payload is rejected without
// changing the current ledger.
func (l *NVMeOFHandoverLedger) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the ledger.
func (l *NVMeOFHandoverLedger) Validate() error {
	return errNotImplemented
}

// Summary reports the shape of the ledger.
func (l *NVMeOFHandoverLedger) Summary() Summary {
	l.mu.Lock()
	defer l.mu.Unlock()
	summary := Summary{
		Controllers:   len(l.controllers),
		Namespaces:    len(l.namespaces),
		OpenUpgrades:  len(l.pendingUpgrades),
		OpenTransfers: len(l.pendingTransfers),
		Revision:      l.revision,
	}
	for _, row := range l.namespaces {
		for _, io := range row.rows {
			if io.state == "inflight" {
				summary.Inflight++
			} else {
				summary.Completed++
			}
		}
	}
	return summary
}

// Stats reports the counters of the ledger.
func (l *NVMeOFHandoverLedger) Stats() Stats {
	l.mu.Lock()
	defer l.mu.Unlock()
	stats := l.stats
	stats.ControllersHeld = len(l.controllers)
	stats.NamespacesHeld = len(l.namespaces)
	stats.InflightHeld = 0
	for _, row := range l.namespaces {
		for _, io := range row.rows {
			if io.state == "inflight" {
				stats.InflightHeld++
			}
		}
	}
	stats.Revision = l.revision
	return stats
}

// LastTransfer reports the most recent accepted handover.
func (l *NVMeOFHandoverLedger) LastTransfer() TransferReceipt {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastTransfer
}

// LastIO reports the most recent accepted io completion.
func (l *NVMeOFHandoverLedger) LastIO() IOReport {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastIO
}

func controllerView(row *controllerRow) ControllerView {
	return ControllerView{Controller: row.controller, State: row.state, Namespaces: len(row.namespaces)}
}

func namespaceView(row *namespaceRow) NamespaceView {
	view := NamespaceView{Namespace: row.namespace, Owner: row.owner, OwnershipGen: row.ownershipGen}
	for _, io := range row.rows {
		if io.state == "inflight" {
			view.Inflight++
		} else {
			view.Completed++
		}
	}
	return view
}

func ioView(row *ioRow) IOView {
	return IOView{IO: row.io, Namespace: row.namespace, OwnerGen: row.ownerGen, State: row.state}
}

func (l *NVMeOFHandoverLedger) ioViews(row *namespaceRow, state string) []IOView {
	rows := make([]*ioRow, 0, len(row.rows))
	for _, io := range row.rows {
		if state == "" || io.state == state {
			rows = append(rows, io)
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].order < rows[j].order })
	views := make([]IOView, 0, len(rows))
	for _, io := range rows {
		views = append(views, ioView(io))
	}
	return views
}
