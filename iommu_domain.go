package task

import (
	"errors"
	"sort"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the IOMMU domain table.
var (
	ErrConfig            = errors.New("invalid iommu config")
	ErrArgument          = errors.New("invalid iommu argument")
	ErrUnknownDomain     = errors.New("unknown iommu domain")
	ErrDuplicateDomain   = errors.New("iommu domain already active")
	ErrDomainReleased    = errors.New("iommu domain was released")
	ErrDomainLimit       = errors.New("iommu domain table full")
	ErrStaleGeneration   = errors.New("stale domain generation")
	ErrUnknownDevice     = errors.New("unknown iommu device")
	ErrDeviceAttached    = errors.New("device already attached")
	ErrDeviceNotAttached = errors.New("device is not attached to the domain")
	ErrGroupLimit        = errors.New("device group full")
	ErrDeviceLimit       = errors.New("device table full")
	ErrMappingLimit      = errors.New("mapping table full")
	ErrDuplicateMapping  = errors.New("iova already mapped")
	ErrUnknownMapping    = errors.New("iova is not mapped")
	ErrDuplicatePASID    = errors.New("pasid already assigned")
	ErrUnknownTicket     = errors.New("unknown attach ticket")
	ErrDuplicateTicket   = errors.New("device already has a pending attach")
	ErrTicketClosed      = errors.New("attach ticket already closed")
	ErrSnapshot          = errors.New("malformed iommu snapshot")
	ErrInvariant         = errors.New("iommu table invariant violated")
)

// Config bounds one IOMMU domain table.
type Config struct {
	MaxDomains           int // active domains at once
	MaxDevices           int // attached devices at once
	MaxDevicesPerGroup   int // devices one group may hold
	MaxMappingsPerDomain int // dma mappings one domain may hold
	MaxScan              int // entries one operation may inspect
}

// DomainView reports one active domain.
type DomainView struct {
	Domain     string
	State      string
	Generation uint64
	Devices    int
	Mappings   int
	PASIDs     int
}

// DeviceView reports one attached device.
type DeviceView struct {
	Device           string
	Group            string
	Domain           string
	PASID            int32
	DomainGeneration uint64
}

// MappingView reports one dma mapping.
type MappingView struct {
	Domain           string
	IOVA             uint64
	Size             uint64
	Prot             int32
	DomainGeneration uint64
}

// AttachTicket is one open attach ceremony.
type AttachTicket struct {
	Ticket           string
	Domain           string
	Device           string
	Group            string
	DomainGeneration uint64
}

// AttachReport describes one confirmed attach.
type AttachReport struct {
	Domain           string
	Device           string
	Group            string
	DomainGeneration uint64
	Devices          int
	Mappings         int
	Invalidations    int
	Scanned          int
	Ledger           uint64
}

// DetachReport describes one accepted detach.
type DetachReport struct {
	Domain        string
	Device        string
	Group         string
	Detached      bool
	Devices       int
	Invalidations int
	Scanned       int
	Ledger        uint64
}

// ReleaseReport describes one released domain.
type ReleaseReport struct {
	Domain     string
	Released   bool
	Generation uint64
	Devices    int
	Mappings   int
	PASIDs     int
	Queued     int
	Scanned    int
	Ledger     uint64
}

// InvalidateReport describes one accepted invalidation.
type InvalidateReport struct {
	Domain     string
	Generation uint64
	Queued     int
	Pending    int
	Scanned    int
	Ledger     uint64
}

// DrainReport describes one invalidation drain.
type DrainReport struct {
	Drained int
	Pending int
	Ledger  uint64
}

// Summary reports the shape of the table.
type Summary struct {
	Domains         int
	Devices         int
	Groups          int
	Mappings        int
	PASIDs          int
	Invalidations   int
	PendingAttaches int
	Revision        uint64
}

// Stats counts the activity of one domain table.
type Stats struct {
	Created       int64
	Released      int64
	Attached      int64
	Detached      int64
	Tickets       int64
	Aborts        int64
	Mapped        int64
	Unmapped      int64
	PASIDAssigned int64
	Invalidated   int64
	Drained       int64
	Rejected      int64
	Restores      int64
	Scanned       int
	Domains       int
	Devices       int
	Groups        int
	Mappings      int
	PASIDsHeld    int
	Queue         int
	Revision      uint64
}

// mappingRow is one dma mapping of one domain.
type mappingRow struct {
	iova      uint64
	size      uint64
	prot      int32
	domainGen uint64
}

// domainRow keeps one active domain with its devices, mappings and pasids.
type domainRow struct {
	domain     string
	generation uint64
	devices    map[string]struct{}
	mappings   map[uint64]*mappingRow
	pasids     map[int32]string
}

// deviceRow keeps one attached device.
type deviceRow struct {
	device    string
	group     string
	domain    string
	pasid     int32
	domainGen uint64
}

// attachRow is one attach ceremony.
type attachRow struct {
	ticket     string
	domain     string
	device     string
	group      string
	generation uint64
	open       bool
}

// invalidationRow is one queued invalidation.
type invalidationRow struct {
	domain     string
	generation uint64
}

// IOMMUDomainTable arbitrates the domain table and the device-group table. The
// domain side keeps active domains with their device, mapping and pasid sets;
// the device side keeps attached devices and the device-group reverse listing.
// Both sides share one domain cap, one device cap, one mapping cap, one ledger
// revision and one set of counters.
type IOMMUDomainTable struct {
	cfg Config

	mu          sync.Mutex
	ledger      uint64
	domains     map[string]*domainRow
	released    map[string]uint64
	devices     map[string]*deviceRow
	groups      map[string]map[string]struct{}
	tickets     map[string]*attachRow
	pending     map[string]string
	queue       []invalidationRow
	nextTicket  uint64
	lastAttach  AttachReport
	lastRelease ReleaseReport
	stats       Stats
}

// NewIOMMUDomainTable builds an empty table with the given bounds.
func NewIOMMUDomainTable(cfg Config) *IOMMUDomainTable {
	return &IOMMUDomainTable{
		cfg:      cfg,
		domains:  make(map[string]*domainRow),
		released: make(map[string]uint64),
		devices:  make(map[string]*deviceRow),
		groups:   make(map[string]map[string]struct{}),
		tickets:  make(map[string]*attachRow),
		pending:  make(map[string]string),
	}
}

// Config returns the bounds the table was built with.
func (t *IOMMUDomainTable) Config() Config {
	return t.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and must not fall below the domains, devices, groups or mappings the
// table already holds. A rejected configuration leaves the previous bounds
// untouched.
func (t *IOMMUDomainTable) Configure(cfg Config) error {
	return errNotImplemented
}

// Generation reports the current revision of the whole table.
func (t *IOMMUDomainTable) Generation() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.ledger
}

// DomainCount reports how many domains are active.
func (t *IOMMUDomainTable) DomainCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.domains)
}

// Domains lists the active domains in ascending identifier order.
func (t *IOMMUDomainTable) Domains() []DomainView {
	t.mu.Lock()
	defer t.mu.Unlock()
	ids := make([]string, 0, len(t.domains))
	for id := range t.domains {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	views := make([]DomainView, 0, len(ids))
	for _, id := range ids {
		views = append(views, t.domainView(t.domains[id]))
	}
	return views
}

// Domain reports one active domain. Generation is the domain instance
// generation.
func (t *IOMMUDomainTable) Domain(domainID string) (DomainView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	row, ok := t.domains[domainID]
	if !ok {
		return DomainView{}, false
	}
	return t.domainView(row), true
}

// Device reports one attached device.
func (t *IOMMUDomainTable) Device(deviceID string) (DeviceView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	row, ok := t.devices[deviceID]
	if !ok {
		return DeviceView{}, false
	}
	return t.deviceView(row), true
}

// Devices lists, in ascending identifier order, the devices attached to one
// domain.
func (t *IOMMUDomainTable) Devices(domainID string) []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	row, ok := t.domains[domainID]
	if !ok {
		return nil
	}
	return sortedSet(row.devices)
}

// DeviceCount reports how many devices are attached to one domain.
func (t *IOMMUDomainTable) DeviceCount(domainID string) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	row, ok := t.domains[domainID]
	if !ok {
		return 0
	}
	return len(row.devices)
}

// GroupDevices lists, in ascending identifier order, the devices the group
// reverse listing attributes to one group.
func (t *IOMMUDomainTable) GroupDevices(groupID string) []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return sortedSet(t.groups[groupID])
}

// GroupDeviceCount reports how many devices the group reverse listing
// attributes to one group.
func (t *IOMMUDomainTable) GroupDeviceCount(groupID string) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.groups[groupID])
}

// Mapping reports one dma mapping of one domain.
func (t *IOMMUDomainTable) Mapping(domainID string, iova uint64) (MappingView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	row, ok := t.domains[domainID]
	if !ok {
		return MappingView{}, false
	}
	mapping, ok := row.mappings[iova]
	if !ok {
		return MappingView{}, false
	}
	return t.mappingView(domainID, mapping), true
}

// Mappings lists the dma mappings of one domain ordered by iova.
func (t *IOMMUDomainTable) Mappings(domainID string) []MappingView {
	t.mu.Lock()
	defer t.mu.Unlock()
	row, ok := t.domains[domainID]
	if !ok {
		return nil
	}
	addresses := make([]uint64, 0, len(row.mappings))
	for iova := range row.mappings {
		addresses = append(addresses, iova)
	}
	sort.Slice(addresses, func(i, j int) bool { return addresses[i] < addresses[j] })
	views := make([]MappingView, 0, len(addresses))
	for _, iova := range addresses {
		views = append(views, t.mappingView(domainID, row.mappings[iova]))
	}
	return views
}

// InvalidationCount reports how many invalidations are queued.
func (t *IOMMUDomainTable) InvalidationCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.queue)
}

// PendingAttach reports the open attach ticket for one domain and device.
func (t *IOMMUDomainTable) PendingAttach(domainID, deviceID string) (AttachTicket, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	ticketID, ok := t.pending[attachKey(domainID, deviceID)]
	if !ok {
		return AttachTicket{}, false
	}
	row, ok := t.tickets[ticketID]
	if !ok || !row.open {
		return AttachTicket{}, false
	}
	return AttachTicket{
		Ticket:           row.ticket,
		Domain:           row.domain,
		Device:           row.device,
		Group:            row.group,
		DomainGeneration: row.generation,
	}, true
}

// CreateDomain activates one domain. The identifier must be non-empty, must not
// name an active domain and the domain table must still have room. An
// identifier that was released earlier may be activated again and takes the
// next generation. The view's Generation is the new domain generation.
func (t *IOMMUDomainTable) CreateDomain(domainID string) (DomainView, error) {
	return DomainView{}, errNotImplemented
}

// ReleaseDomain releases one active domain. The expected generation must equal
// the domain generation the caller observed; an older generation is rejected
// with ErrStaleGeneration. An accepted release detaches every device, drops the
// mappings and pasids, queues one invalidation per dropped device and mapping
// and retires the domain generation. The report's Generation is the released
// generation.
func (t *IOMMUDomainTable) ReleaseDomain(domainID string, expected uint64) (ReleaseReport, error) {
	return ReleaseReport{}, errNotImplemented
}

// BeginAttach opens one attach ceremony for one device on one active domain.
// The ticket records the domain generation and the group at the moment it is
// opened. One device may carry at most one open ticket. Opening a ticket does
// not reserve capacity; the group and device caps are checked when the ticket
// is confirmed.
func (t *IOMMUDomainTable) BeginAttach(domainID, deviceID, groupID string) (AttachTicket, error) {
	return AttachTicket{}, errNotImplemented
}

// ConfirmAttach completes one attach ceremony. The ticket must still be open,
// the domain must still be active and the domain generation must still equal
// the generation captured when the ticket was opened; a domain that was
// released or re-activated in between is rejected with ErrDomainReleased or
// ErrStaleGeneration. An accepted confirmation binds the device to the domain,
// adds it to the group reverse listing and must still fit the group and device
// caps. The report's DomainGeneration is the generation the device was bound
// against.
func (t *IOMMUDomainTable) ConfirmAttach(ticketID string) (AttachReport, error) {
	return AttachReport{}, errNotImplemented
}

// AbortAttach closes one open attach ticket without touching the domain.
func (t *IOMMUDomainTable) AbortAttach(ticketID string) error {
	return errNotImplemented
}

// DetachDevice detaches one device. The expected generation must equal the
// domain generation recorded when the device was attached. An accepted detach
// removes the device from the domain and from the group reverse listing and
// queues one invalidation.
func (t *IOMMUDomainTable) DetachDevice(deviceID string, expected uint64) (DetachReport, error) {
	return DetachReport{}, errNotImplemented
}

// MapRange installs one dma mapping in one active domain. The expected
// generation must equal the domain generation. The iova, the size and the
// protection must be positive, the iova must not already be mapped and the
// mapping table must still have room. The mapping's DomainGeneration is the
// generation it was installed against.
func (t *IOMMUDomainTable) MapRange(domainID string, iova, size uint64, prot int32, expected uint64) (MappingView, error) {
	return MappingView{}, errNotImplemented
}

// UnmapRange drops one dma mapping. The expected generation must equal the
// domain generation and the iova must currently be mapped.
func (t *IOMMUDomainTable) UnmapRange(domainID string, iova uint64, expected uint64) (MappingView, error) {
	return MappingView{}, errNotImplemented
}

// AssignPASID binds one pasid to one device of one active domain. The expected
// generation must equal the domain generation, the device must be attached to
// the domain and the pasid must be positive and unused in the domain.
func (t *IOMMUDomainTable) AssignPASID(domainID, deviceID string, pasid int32, expected uint64) (DeviceView, error) {
	return DeviceView{}, errNotImplemented
}

// InvalidateDomain queues one domain-wide invalidation. The expected generation
// must equal the domain generation; the report's Generation is the validated
// generation.
func (t *IOMMUDomainTable) InvalidateDomain(domainID string, expected uint64) (InvalidateReport, error) {
	return InvalidateReport{}, errNotImplemented
}

// DrainInvalidations removes up to limit queued invalidations from the front of
// the queue.
func (t *IOMMUDomainTable) DrainInvalidations(limit int) (DrainReport, error) {
	return DrainReport{}, errNotImplemented
}

// Snapshot exports the whole table as opaque bytes.
func (t *IOMMUDomainTable) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole table with one exported earlier. Bounds, ledger
// revision, domains, devices, groups, mappings, pasids, tickets, queue and
// counters are restored together; a malformed payload is rejected without
// changing the current table.
func (t *IOMMUDomainTable) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the table.
func (t *IOMMUDomainTable) Validate() error {
	return errNotImplemented
}

// Summary reports the shape of the table. Invalidations counts the queued
// invalidation entries and PendingAttaches the open attach tickets.
func (t *IOMMUDomainTable) Summary() Summary {
	t.mu.Lock()
	defer t.mu.Unlock()
	summary := Summary{
		Domains:         len(t.domains),
		Devices:         len(t.devices),
		Groups:          len(t.groups),
		Invalidations:   len(t.queue),
		PendingAttaches: len(t.pending),
		Revision:        t.ledger,
	}
	for _, row := range t.domains {
		summary.Mappings += len(row.mappings)
		summary.PASIDs += len(row.pasids)
	}
	return summary
}

// Stats reports the counters of the table.
func (t *IOMMUDomainTable) Stats() Stats {
	t.mu.Lock()
	defer t.mu.Unlock()
	stats := t.stats
	stats.Domains = len(t.domains)
	stats.Devices = len(t.devices)
	stats.Groups = len(t.groups)
	stats.Mappings = 0
	stats.PASIDsHeld = 0
	for _, row := range t.domains {
		stats.Mappings += len(row.mappings)
		stats.PASIDsHeld += len(row.pasids)
	}
	stats.Queue = len(t.queue)
	stats.Revision = t.ledger
	return stats
}

// LastAttach reports the most recent confirmed attach.
func (t *IOMMUDomainTable) LastAttach() AttachReport {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lastAttach
}

// LastRelease reports the most recent released domain.
func (t *IOMMUDomainTable) LastRelease() ReleaseReport {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lastRelease
}

func (t *IOMMUDomainTable) domainView(row *domainRow) DomainView {
	return DomainView{
		Domain:     row.domain,
		State:      "active",
		Generation: row.generation,
		Devices:    len(row.devices),
		Mappings:   len(row.mappings),
		PASIDs:     len(row.pasids),
	}
}

func (t *IOMMUDomainTable) deviceView(row *deviceRow) DeviceView {
	return DeviceView{
		Device:           row.device,
		Group:            row.group,
		Domain:           row.domain,
		PASID:            row.pasid,
		DomainGeneration: row.domainGen,
	}
}

func (t *IOMMUDomainTable) mappingView(domainID string, row *mappingRow) MappingView {
	return MappingView{
		Domain:           domainID,
		IOVA:             row.iova,
		Size:             row.size,
		Prot:             row.prot,
		DomainGeneration: row.domainGen,
	}
}

func attachKey(domainID, deviceID string) string {
	return domainID + "\x00" + deviceID
}

func sortedSet(set map[string]struct{}) []string {
	if len(set) == 0 {
		return nil
	}
	out := make([]string, 0, len(set))
	for item := range set {
		out = append(out, item)
	}
	sort.Strings(out)
	return out
}
