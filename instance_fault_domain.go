package task

import (
	"errors"
	"sync"
)

// ErrNotImplemented marks every operation whose behaviour still has to be
// supplied.
var ErrNotImplemented = errors.New("not implemented")

// Errors reported by the placement ledger.
var (
	ErrConfig            = errors.New("invalid placement config")
	ErrArgument          = errors.New("invalid placement argument")
	ErrUnknownDomain     = errors.New("unknown fault domain")
	ErrDuplicateDomain   = errors.New("fault domain already registered")
	ErrDomainLimit       = errors.New("fault domain table full")
	ErrUnknownHost       = errors.New("unknown host")
	ErrDuplicateHost     = errors.New("host already registered")
	ErrHostLimit         = errors.New("host table full")
	ErrHostDraining      = errors.New("host is draining")
	ErrNotDraining       = errors.New("host is not draining")
	ErrHostFull          = errors.New("host has no free slot")
	ErrUnknownPlacement  = errors.New("unknown placement")
	ErrDuplicateInstance = errors.New("instance is already placed")
	ErrInstanceLimit     = errors.New("placement table full")
	ErrStalePlacement    = errors.New("placement belongs to an older domain generation")
	ErrLeaseExpired      = errors.New("placement lease has expired")
	ErrSnapshot          = errors.New("malformed placement snapshot")
	ErrInvariant         = errors.New("placement ledger invariant violated")
)

// Config bounds one placement ledger.
type Config struct {
	MaxDomains   int    // fault domains that may be registered
	MaxHosts     int    // hosts that may be registered
	MaxInstances int    // live placements the ledger may hold
	LeaseTicks   uint64 // ticks a placement lease stays valid
	MaxScan      int    // index entries one operation may inspect
}

// HostSpec declares one host inside a fault domain.
type HostSpec struct {
	Host   string
	Domain string
	Slots  int32
}

// DomainView reports one fault domain and its rebuild generation.
type DomainView struct {
	Domain     string
	Hosts      int
	Instances  int
	Generation uint64
}

// HostView reports one host and its slot usage.
type HostView struct {
	Host       string
	Domain     string
	Slots      int32
	Used       int32
	Draining   bool
	Generation uint64 // generation of the fault domain the host sits in
}

// PlacementLease is the lease handed out by one accepted placement.
type PlacementLease struct {
	Instance   string
	Host       string
	Domain     string
	Generation uint64 // fault domain generation captured by the placement
	ExpireAt   uint64 // tick the lease stops being valid
}

// PlacementView reports one live placement.
type PlacementView struct {
	Instance   string
	Host       string
	Domain     string
	Generation uint64
	Tick       uint64
	ExpireAt   uint64
}

// PlaceReceipt is the outcome of one accepted placement.
type PlaceReceipt struct {
	Lease   PlacementLease
	Used    int32
	Slots   int32
	Scanned int
}

// ReleaseReceipt is the outcome of one accepted release.
type ReleaseReceipt struct {
	Instance string
	Host     string
	Used     int32
	Resident int
	Scanned  int
}

// RenewReceipt is the outcome of one accepted lease renewal.
type RenewReceipt struct {
	Lease   PlacementLease
	Scanned int
}

// RebuildReport is the outcome of one accepted fault domain rebuild.
type RebuildReport struct {
	Domain     string
	Generation uint64
	Hosts      int
	Dropped    []string
	Scanned    int
}

// DrainReport is the outcome of one accepted drain.
type DrainReport struct {
	Host     string
	Released []string
	Used     int32
	Draining bool
	Scanned  int
}

// AdvanceReport is the outcome of one accepted clock advance.
type AdvanceReport struct {
	Tick     uint64
	Previous uint64
	Live     int
	Expired  int
	Scanned  int
}

// Summary reports the shape of the ledger.
type Summary struct {
	Domains   int
	Hosts     int
	Instances int
	Draining  int
	Slots     int32
	Used      int32
	Revision  uint64
}

// Stats counts the activity of one ledger.
type Stats struct {
	Domains   int64
	Hosts     int64
	Places    int64
	Releases  int64
	Renewals  int64
	Rebuilds  int64
	Drains    int64
	Rejected  int64
	Restores  int64
	Instances int
	Scanned   int // entries inspected by the most recent accepted operation
	Revision  uint64
}

// domainRow is one fault domain with its rebuild generation.
type domainRow struct {
	domain     string
	hosts      map[string]struct{}
	generation uint64
	revision   uint64
}

// hostRow is one host with its slot ledger and placement index.
type hostRow struct {
	host     string
	domain   string
	slots    int32
	used     int32
	draining bool
	revision uint64
}

// placementRow is one live placement.
type placementRow struct {
	instance   string
	host       string
	domain     string
	generation uint64
	tick       uint64
	expireAt   uint64
}

// PlacementLedger arbitrates the fault domain table and the placement index.
// The domain side keeps every registered domain with its hosts and rebuild
// generation; the placement side keeps every live placement with the generation
// it captured and the tick its lease expires, plus one placement index per host
// and per domain. Both sides share one domain cap, one host cap, one placement
// cap, one lease window, one generation per domain and one revision.
type PlacementLedger struct {
	cfg Config

	mu          sync.Mutex
	now         uint64
	revision    uint64
	domains     map[string]*domainRow
	hosts       map[string]*hostRow
	placements  map[string]*placementRow
	byHost      map[string]map[string]struct{}
	byDomain    map[string]map[string]struct{}
	lastPlace   PlaceReceipt
	lastRebuild RebuildReport
	lastDrain   DrainReport
	stats       Stats
}

// NewPlacementLedger builds a usable, empty ledger with the given bounds. The
// ledger starts at tick 1 with revision 0.
func NewPlacementLedger(cfg Config) *PlacementLedger {
	return &PlacementLedger{
		cfg:        cfg,
		now:        1,
		domains:    make(map[string]*domainRow),
		hosts:      make(map[string]*hostRow),
		placements: make(map[string]*placementRow),
		byHost:     make(map[string]map[string]struct{}),
		byDomain:   make(map[string]map[string]struct{}),
	}
}

// Config returns the bounds the ledger was built with.
func (l *PlacementLedger) Config() Config {
	return l.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive; the domain, host and placement caps must not fall below the entries
// already held. Live placements keep their slot, generation and deadline.
func (l *PlacementLedger) Configure(cfg Config) error {
	return ErrNotImplemented
}

// Generation reports the current revision.
func (l *PlacementLedger) Generation() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return 0
}

// Now reports the current tick.
func (l *PlacementLedger) Now() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return 0
}

// Advance moves the logical clock to a later tick. The new tick must be
// strictly greater than the current one; placements whose lease deadline has
// been reached are reported as expired and stop resolving.
func (l *PlacementLedger) Advance(tick uint64) (AdvanceReport, error) {
	return AdvanceReport{}, ErrNotImplemented
}

// RegisterDomain declares one fault domain. The identifier must be non-empty and
// unique and the domain table must have room. A new domain starts at generation
// 1.
func (l *PlacementLedger) RegisterDomain(domain string) (DomainView, error) {
	return DomainView{}, ErrNotImplemented
}

// Domain reports one fault domain.
func (l *PlacementLedger) Domain(domain string) (DomainView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return DomainView{}, false
}

// DomainGeneration reports the current generation of one fault domain.
func (l *PlacementLedger) DomainGeneration(domain string) uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return 0
}

// Domains lists the registered fault domains in ascending identifier order.
func (l *PlacementLedger) Domains() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return nil
}

// RegisterHost declares one host inside an existing fault domain. The host must
// be non-empty and unique, the domain must exist and the slot count must be
// positive.
func (l *PlacementLedger) RegisterHost(spec HostSpec) (HostView, error) {
	return HostView{}, ErrNotImplemented
}

// Host reports one host.
func (l *PlacementLedger) Host(host string) (HostView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return HostView{}, false
}

// Hosts lists the registered hosts in ascending identifier order.
func (l *PlacementLedger) Hosts() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return nil
}

// HostsIn lists, in ascending identifier order, the hosts of one fault domain.
func (l *PlacementLedger) HostsIn(domain string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return nil
}

// Place puts one instance on one host and returns a lease that captures the
// current generation of the host's fault domain and the tick at which the lease
// stops being valid. The instance must not already be placed, the host must
// exist, must not be draining and must have a free slot, and the placement table
// must have room.
func (l *PlacementLedger) Place(instance, host string) (PlaceReceipt, error) {
	return PlaceReceipt{}, ErrNotImplemented
}

// Resolve reports one placement as long as it is live: it must exist, still
// belong to the current generation of its fault domain and still be inside its
// lease window.
func (l *PlacementLedger) Resolve(instance string) (PlacementView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return PlacementView{}, false
}

// Release drops one placement and frees its slot.
func (l *PlacementLedger) Release(instance string) (ReleaseReceipt, error) {
	return ReleaseReceipt{}, ErrNotImplemented
}

// Renew extends one live placement by the configured lease window from the
// current tick. The placement must still be inside its lease window and must
// still belong to the current generation of its fault domain.
func (l *PlacementLedger) Renew(instance string) (RenewReceipt, error) {
	return RenewReceipt{}, ErrNotImplemented
}

// Instances lists, in ascending identifier order, the live placements of one
// host.
func (l *PlacementLedger) Instances(host string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return nil
}

// InstancesIn lists, in ascending identifier order, the live placements of one
// fault domain.
func (l *PlacementLedger) InstancesIn(domain string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return nil
}

// RebuildDomain advances the generation of one fault domain and drops every
// placement that captured the older generation, releasing its slot. Hosts stay
// registered under the new generation.
func (l *PlacementLedger) RebuildDomain(domain string) (RebuildReport, error) {
	return RebuildReport{}, ErrNotImplemented
}

// Drain marks one host as draining and drops every placement it carries,
// releasing the slots. A draining host accepts no new placement until it is
// undrained.
func (l *PlacementLedger) Drain(host string) (DrainReport, error) {
	return DrainReport{}, ErrNotImplemented
}

// Undrain clears the draining mark of one host.
func (l *PlacementLedger) Undrain(host string) (HostView, error) {
	return HostView{}, ErrNotImplemented
}

// Snapshot exports the ledger as opaque bytes.
func (l *PlacementLedger) Snapshot() ([]byte, error) {
	return nil, ErrNotImplemented
}

// Restore replaces the whole ledger with one exported earlier. The bounds, the
// clock, the revision, the domains with their generations, the hosts with their
// slots and drain marks and the placements with their captured generation and
// deadline are restored together; a malformed payload is rejected atomically.
func (l *PlacementLedger) Restore(data []byte) error {
	return ErrNotImplemented
}

// Validate checks the internal consistency of the ledger.
func (l *PlacementLedger) Validate() error {
	return ErrNotImplemented
}

// Summary reports the shape of the ledger.
func (l *PlacementLedger) Summary() Summary {
	l.mu.Lock()
	defer l.mu.Unlock()
	return Summary{}
}

// Stats reports the counters of the ledger.
func (l *PlacementLedger) Stats() Stats {
	l.mu.Lock()
	defer l.mu.Unlock()
	return Stats{}
}

// LastPlace reports the most recent accepted placement.
func (l *PlacementLedger) LastPlace() PlaceReceipt {
	l.mu.Lock()
	defer l.mu.Unlock()
	return PlaceReceipt{}
}

// LastRebuild reports the most recent accepted fault domain rebuild.
func (l *PlacementLedger) LastRebuild() RebuildReport {
	l.mu.Lock()
	defer l.mu.Unlock()
	return RebuildReport{}
}

// LastDrain reports the most recent accepted drain.
func (l *PlacementLedger) LastDrain() DrainReport {
	l.mu.Lock()
	defer l.mu.Unlock()
	return DrainReport{}
}
