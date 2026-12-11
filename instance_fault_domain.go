package task

import (
	"bytes"
	"container/heap"
	"encoding/binary"
	"encoding/gob"
	"errors"
	"fmt"
	"hash/crc32"
	"sort"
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

const indexedScanned = 1

const (
	snapshotMagic   = "PLACEMENT-LEDGER-SNAPSHOT-V1\n"
	snapshotVersion = 1
)

var snapshotCRC = crc32.MakeTable(crc32.Castagnoli)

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

// placementRow is one placement record. Expired records remain until an
// explicit release, rebuild or drain; Resolve and Renew enforce the deadline.
type placementRow struct {
	instance    string
	host        string
	domain      string
	generation  uint64
	tick        uint64
	expireAt    uint64
	deadlineSeq uint64
}

type deadlineEntry struct {
	deadline uint64
	instance string
	seq      uint64
}

type deadlineHeap []deadlineEntry

func (h deadlineHeap) Len() int { return len(h) }

func (h deadlineHeap) Less(i, j int) bool {
	if h[i].deadline != h[j].deadline {
		return h[i].deadline < h[j].deadline
	}
	if h[i].instance != h[j].instance {
		return h[i].instance < h[j].instance
	}
	return h[i].seq < h[j].seq
}

func (h deadlineHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }

func (h *deadlineHeap) Push(value any) {
	*h = append(*h, value.(deadlineEntry))
}

func (h *deadlineHeap) Pop() any {
	old := *h
	n := len(old)
	entry := old[n-1]
	*h = old[:n-1]
	return entry
}

type snapshotDomain struct {
	Domain     string
	Generation uint64
}

type snapshotHost struct {
	Host     string
	Domain   string
	Slots    int32
	Used     int32
	Draining bool
}

type snapshotPlacement struct {
	Instance   string
	Host       string
	Domain     string
	Generation uint64
	Tick       uint64
	ExpireAt   uint64
}

type snapshotDoc struct {
	Version     int
	Config      Config
	Now         uint64
	Revision    uint64
	Stats       Stats
	Domains     []snapshotDomain
	Hosts       []snapshotHost
	Placements  []snapshotPlacement
	LastPlace   PlaceReceipt
	LastRebuild RebuildReport
	LastDrain   DrainReport
}

// PlacementLedger arbitrates the fault domain table and the placement index.
type PlacementLedger struct {
	cfg Config

	mu              sync.Mutex
	now             uint64
	revision        uint64
	domains         map[string]*domainRow
	hosts           map[string]*hostRow
	placements      map[string]*placementRow
	byHost          map[string]map[string]struct{}
	byDomain        map[string]map[string]struct{}
	deadlineHeap    deadlineHeap
	nextDeadlineSeq uint64
	liveCount       int
	lastPlace       PlaceReceipt
	lastRebuild     RebuildReport
	lastDrain       DrainReport
	stats           Stats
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

func validConfig(cfg Config) bool {
	return cfg.MaxDomains > 0 &&
		cfg.MaxHosts > 0 &&
		cfg.MaxInstances > 0 &&
		cfg.LeaseTicks > 0 &&
		cfg.MaxScan > 0
}

func sortedMapKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func sortedSetIDs(values map[string]struct{}) []string {
	return sortedMapKeys(values)
}

func (l *PlacementLedger) bumpRevisionLocked() {
	l.revision++
	l.stats.Revision = l.revision
}

func (l *PlacementLedger) isLiveLocked(placement *placementRow) bool {
	domain := l.domains[placement.domain]
	return domain != nil &&
		placement.generation == domain.generation &&
		l.now < placement.expireAt
}

func (l *PlacementLedger) pushDeadlineLocked(placement *placementRow) {
	l.nextDeadlineSeq++
	placement.deadlineSeq = l.nextDeadlineSeq
	heap.Push(&l.deadlineHeap, deadlineEntry{
		deadline: placement.expireAt,
		instance: placement.instance,
		seq:      placement.deadlineSeq,
	})
}

func (l *PlacementLedger) domainViewLocked(domain *domainRow) DomainView {
	instances := 0
	for instance := range l.byDomain[domain.domain] {
		if placement := l.placements[instance]; placement != nil && l.isLiveLocked(placement) {
			instances++
		}
	}
	return DomainView{
		Domain:     domain.domain,
		Hosts:      len(domain.hosts),
		Instances:  instances,
		Generation: domain.generation,
	}
}

func (l *PlacementLedger) hostViewLocked(host *hostRow) HostView {
	generation := uint64(0)
	if domain := l.domains[host.domain]; domain != nil {
		generation = domain.generation
	}
	return HostView{
		Host:       host.host,
		Domain:     host.domain,
		Slots:      host.slots,
		Used:       host.used,
		Draining:   host.draining,
		Generation: generation,
	}
}

func (l *PlacementLedger) liveIDsLocked(members map[string]struct{}) []string {
	ids := make([]string, 0, len(members))
	for instance := range members {
		placement := l.placements[instance]
		if placement != nil && l.isLiveLocked(placement) {
			ids = append(ids, instance)
		}
	}
	sort.Strings(ids)
	return ids
}

// Config returns the bounds the ledger was built with.
func (l *PlacementLedger) Config() Config {
	return l.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive; the domain, host and placement caps must not fall below the entries
// already held. Live placements keep their slot, generation and deadline.
func (l *PlacementLedger) Configure(cfg Config) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !validConfig(cfg) ||
		cfg.MaxDomains < len(l.domains) ||
		cfg.MaxHosts < len(l.hosts) ||
		cfg.MaxInstances < len(l.placements) {
		l.stats.Rejected++
		return ErrConfig
	}

	l.cfg = cfg
	return nil
}

// Generation reports the current revision.
func (l *PlacementLedger) Generation() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.revision
}

// Now reports the current tick.
func (l *PlacementLedger) Now() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.now
}

// Advance moves the logical clock to a later tick. The new tick must be
// strictly greater than the current one; placements whose lease deadline has
// been reached are reported as expired and stop resolving.
func (l *PlacementLedger) Advance(tick uint64) (AdvanceReport, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	previous := l.now
	if tick <= previous {
		l.stats.Rejected++
		return AdvanceReport{}, ErrArgument
	}

	l.now = tick
	expired := 0
	scanned := 0

	for l.deadlineHeap.Len() > 0 {
		scanned++
		entry := l.deadlineHeap[0]
		if entry.deadline > tick {
			break
		}
		heap.Pop(&l.deadlineHeap)

		placement := l.placements[entry.instance]
		if placement == nil ||
			placement.deadlineSeq != entry.seq ||
			placement.expireAt != entry.deadline {
			continue
		}
		domain := l.domains[placement.domain]
		if domain == nil || placement.generation != domain.generation {
			continue
		}

		expired++
		l.liveCount--
	}

	if scanned == 0 {
		scanned = indexedScanned
	}

	l.bumpRevisionLocked()
	l.stats.Scanned = scanned

	return AdvanceReport{
		Tick:     tick,
		Previous: previous,
		Live:     l.liveCount,
		Expired:  expired,
		Scanned:  scanned,
	}, nil
}

// RegisterDomain declares one fault domain. The identifier must be non-empty and
// unique and the domain table must have room. A new domain starts at generation
// 1.
func (l *PlacementLedger) RegisterDomain(domain string) (DomainView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if domain == "" {
		l.stats.Rejected++
		return DomainView{}, ErrArgument
	}
	if _, exists := l.domains[domain]; exists {
		l.stats.Rejected++
		return DomainView{}, ErrDuplicateDomain
	}
	if len(l.domains) >= l.cfg.MaxDomains {
		l.stats.Rejected++
		return DomainView{}, ErrDomainLimit
	}

	row := &domainRow{
		domain:     domain,
		hosts:      make(map[string]struct{}),
		generation: 1,
	}
	l.domains[domain] = row
	l.bumpRevisionLocked()
	l.stats.Domains++

	return l.domainViewLocked(row), nil
}

// Domain reports one fault domain.
func (l *PlacementLedger) Domain(domain string) (DomainView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	row, ok := l.domains[domain]
	if !ok {
		return DomainView{}, false
	}
	return l.domainViewLocked(row), true
}

// DomainGeneration reports the current generation of one fault domain.
func (l *PlacementLedger) DomainGeneration(domain string) uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()

	if row, ok := l.domains[domain]; ok {
		return row.generation
	}
	return 0
}

// Domains lists the registered fault domains in ascending identifier order.
func (l *PlacementLedger) Domains() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return sortedMapKeys(l.domains)
}

// RegisterHost declares one host inside an existing fault domain. The host must
// be non-empty and unique, the domain must exist and the slot count must be
// positive.
func (l *PlacementLedger) RegisterHost(spec HostSpec) (HostView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if spec.Host == "" || spec.Domain == "" || spec.Slots <= 0 {
		l.stats.Rejected++
		return HostView{}, ErrArgument
	}
	domain := l.domains[spec.Domain]
	if domain == nil {
		l.stats.Rejected++
		return HostView{}, ErrUnknownDomain
	}
	if _, exists := l.hosts[spec.Host]; exists {
		l.stats.Rejected++
		return HostView{}, ErrDuplicateHost
	}
	if len(l.hosts) >= l.cfg.MaxHosts {
		l.stats.Rejected++
		return HostView{}, ErrHostLimit
	}

	row := &hostRow{
		host:   spec.Host,
		domain: spec.Domain,
		slots:  spec.Slots,
	}
	l.hosts[spec.Host] = row
	domain.hosts[spec.Host] = struct{}{}
	l.bumpRevisionLocked()
	l.stats.Hosts++

	return l.hostViewLocked(row), nil
}

// Host reports one host.
func (l *PlacementLedger) Host(host string) (HostView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	row, ok := l.hosts[host]
	if !ok {
		return HostView{}, false
	}
	return l.hostViewLocked(row), true
}

// Hosts lists the registered hosts in ascending identifier order.
func (l *PlacementLedger) Hosts() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return sortedMapKeys(l.hosts)
}

// HostsIn lists, in ascending identifier order, the hosts of one fault domain.
func (l *PlacementLedger) HostsIn(domain string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()

	row := l.domains[domain]
	if row == nil {
		return nil
	}
	return sortedSetIDs(row.hosts)
}

// Place puts one instance on one host and returns a lease that captures the
// current generation of the host's fault domain and the tick at which the lease
// stops being valid.
func (l *PlacementLedger) Place(instance, host string) (PlaceReceipt, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if instance == "" || host == "" {
		l.stats.Rejected++
		return PlaceReceipt{}, ErrArgument
	}
	if _, exists := l.placements[instance]; exists {
		l.stats.Rejected++
		return PlaceReceipt{}, ErrDuplicateInstance
	}

	hostRow := l.hosts[host]
	if hostRow == nil {
		l.stats.Rejected++
		return PlaceReceipt{}, ErrUnknownHost
	}
	if hostRow.draining {
		l.stats.Rejected++
		return PlaceReceipt{}, ErrHostDraining
	}
	if hostRow.used >= hostRow.slots {
		l.stats.Rejected++
		return PlaceReceipt{}, ErrHostFull
	}
	if len(l.placements) >= l.cfg.MaxInstances {
		l.stats.Rejected++
		return PlaceReceipt{}, ErrInstanceLimit
	}

	domain := l.domains[hostRow.domain]
	if domain == nil {
		l.stats.Rejected++
		return PlaceReceipt{}, ErrUnknownDomain
	}
	if l.cfg.LeaseTicks > ^uint64(0)-l.now {
		l.stats.Rejected++
		return PlaceReceipt{}, ErrArgument
	}

	expireAt := l.now + l.cfg.LeaseTicks
	placement := &placementRow{
		instance:   instance,
		host:       host,
		domain:     hostRow.domain,
		generation: domain.generation,
		tick:       l.now,
		expireAt:   expireAt,
	}

	l.placements[instance] = placement
	if l.byHost[host] == nil {
		l.byHost[host] = make(map[string]struct{})
	}
	l.byHost[host][instance] = struct{}{}
	if l.byDomain[hostRow.domain] == nil {
		l.byDomain[hostRow.domain] = make(map[string]struct{})
	}
	l.byDomain[hostRow.domain][instance] = struct{}{}

	hostRow.used++
	l.liveCount++
	l.pushDeadlineLocked(placement)
	l.bumpRevisionLocked()
	l.stats.Places++
	l.stats.Scanned = indexedScanned

	receipt := PlaceReceipt{
		Lease: PlacementLease{
			Instance:   instance,
			Host:       host,
			Domain:     hostRow.domain,
			Generation: domain.generation,
			ExpireAt:   expireAt,
		},
		Used:    hostRow.used,
		Slots:   hostRow.slots,
		Scanned: indexedScanned,
	}
	l.lastPlace = receipt
	return receipt, nil
}

// Resolve reports one placement as long as it is live: it must exist, still
// belong to the current generation of its fault domain and still be inside its
// lease window.
func (l *PlacementLedger) Resolve(instance string) (PlacementView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	placement := l.placements[instance]
	if placement == nil || !l.isLiveLocked(placement) {
		return PlacementView{}, false
	}
	host := l.hosts[placement.host]
	if host == nil || host.domain != placement.domain {
		return PlacementView{}, false
	}

	return PlacementView{
		Instance:   placement.instance,
		Host:       placement.host,
		Domain:     placement.domain,
		Generation: placement.generation,
		Tick:       placement.tick,
		ExpireAt:   placement.expireAt,
	}, true
}

// removePlacementLocked deletes one placement from every ownership structure
// and releases its host slot. The caller must hold l.mu.
func (l *PlacementLedger) removePlacementLocked(instance string) *placementRow {
	placement := l.placements[instance]
	if placement == nil {
		return nil
	}

	if host := l.hosts[placement.host]; host != nil && host.used > 0 {
		host.used--
	}
	if members := l.byHost[placement.host]; members != nil {
		delete(members, instance)
		if len(members) == 0 {
			delete(l.byHost, placement.host)
		}
	}
	if members := l.byDomain[placement.domain]; members != nil {
		delete(members, instance)
		if len(members) == 0 {
			delete(l.byDomain, placement.domain)
		}
	}
	if l.isLiveLocked(placement) {
		l.liveCount--
	}

	delete(l.placements, instance)
	return placement
}

// Release drops one placement and frees its slot.
func (l *PlacementLedger) Release(instance string) (ReleaseReceipt, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if instance == "" {
		l.stats.Rejected++
		return ReleaseReceipt{}, ErrArgument
	}
	placement := l.placements[instance]
	if placement == nil {
		l.stats.Rejected++
		return ReleaseReceipt{}, ErrUnknownPlacement
	}

	host := placement.host
	l.removePlacementLocked(instance)
	l.bumpRevisionLocked()
	l.stats.Releases++
	l.stats.Scanned = indexedScanned

	used := int32(0)
	resident := 0
	if hostRow := l.hosts[host]; hostRow != nil {
		used = hostRow.used
	}
	if members := l.byHost[host]; members != nil {
		resident = len(members)
	}

	return ReleaseReceipt{
		Instance: instance,
		Host:     host,
		Used:     used,
		Resident: resident,
		Scanned:  indexedScanned,
	}, nil
}

// Renew extends one live placement by the configured lease window from the
// current tick. The placement must still be inside its lease window and must
// still belong to the current generation of its fault domain.
func (l *PlacementLedger) Renew(instance string) (RenewReceipt, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if instance == "" {
		l.stats.Rejected++
		return RenewReceipt{}, ErrArgument
	}
	placement := l.placements[instance]
	if placement == nil {
		l.stats.Rejected++
		return RenewReceipt{}, ErrUnknownPlacement
	}
	domain := l.domains[placement.domain]
	if domain == nil || placement.generation != domain.generation {
		l.stats.Rejected++
		return RenewReceipt{}, ErrStalePlacement
	}
	if l.now >= placement.expireAt {
		l.stats.Rejected++
		return RenewReceipt{}, ErrLeaseExpired
	}
	if l.cfg.LeaseTicks > ^uint64(0)-l.now {
		l.stats.Rejected++
		return RenewReceipt{}, ErrArgument
	}

	placement.expireAt = l.now + l.cfg.LeaseTicks
	l.pushDeadlineLocked(placement)
	l.bumpRevisionLocked()
	l.stats.Renewals++
	l.stats.Scanned = indexedScanned

	return RenewReceipt{
		Lease: PlacementLease{
			Instance:   placement.instance,
			Host:       placement.host,
			Domain:     placement.domain,
			Generation: placement.generation,
			ExpireAt:   placement.expireAt,
		},
		Scanned: indexedScanned,
	}, nil
}

// Instances lists, in ascending identifier order, the live placements of one
// host.
func (l *PlacementLedger) Instances(host string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.hosts[host] == nil {
		return nil
	}
	return l.liveIDsLocked(l.byHost[host])
}

// InstancesIn lists, in ascending identifier order, the live placements of one
// fault domain.
func (l *PlacementLedger) InstancesIn(domain string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.domains[domain] == nil {
		return nil
	}
	return l.liveIDsLocked(l.byDomain[domain])
}

// RebuildDomain advances the generation of one fault domain and drops every
// placement that captured the older generation, releasing its slot. Hosts stay
// registered under the new generation.
func (l *PlacementLedger) RebuildDomain(domain string) (RebuildReport, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if domain == "" {
		l.stats.Rejected++
		return RebuildReport{}, ErrArgument
	}
	domainRow := l.domains[domain]
	if domainRow == nil {
		l.stats.Rejected++
		return RebuildReport{}, ErrUnknownDomain
	}
	if domainRow.generation == ^uint64(0) {
		l.stats.Rejected++
		return RebuildReport{}, ErrInvariant
	}

	ids := sortedSetIDs(l.byDomain[domain])
	dropped := make([]string, 0, len(ids))
	for _, instance := range ids {
		if l.removePlacementLocked(instance) != nil {
			dropped = append(dropped, instance)
		}
	}

	domainRow.generation++
	l.bumpRevisionLocked()
	l.stats.Rebuilds++

	scanned := len(dropped)
	if scanned == 0 {
		scanned = indexedScanned
	}
	l.stats.Scanned = scanned

	report := RebuildReport{
		Domain:     domain,
		Generation: domainRow.generation,
		Hosts:      len(domainRow.hosts),
		Dropped:    dropped,
		Scanned:    scanned,
	}
	l.lastRebuild = report
	return report, nil
}

// Drain marks one host as draining and drops every placement it carries,
// releasing the slots. A draining host accepts no new placement until it is
// undrained.
func (l *PlacementLedger) Drain(host string) (DrainReport, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if host == "" {
		l.stats.Rejected++
		return DrainReport{}, ErrArgument
	}
	hostRow := l.hosts[host]
	if hostRow == nil {
		l.stats.Rejected++
		return DrainReport{}, ErrUnknownHost
	}
	if hostRow.draining {
		l.stats.Rejected++
		return DrainReport{}, ErrHostDraining
	}

	ids := sortedSetIDs(l.byHost[host])
	released := make([]string, 0, len(ids))
	for _, instance := range ids {
		if l.removePlacementLocked(instance) != nil {
			released = append(released, instance)
		}
	}
	hostRow.draining = true

	l.bumpRevisionLocked()
	l.stats.Drains++

	scanned := len(released)
	if scanned == 0 {
		scanned = indexedScanned
	}
	l.stats.Scanned = scanned

	report := DrainReport{
		Host:     host,
		Released: released,
		Used:     hostRow.used,
		Draining: true,
		Scanned:  scanned,
	}
	l.lastDrain = report
	return report, nil
}

// Undrain clears the draining mark of one host.
func (l *PlacementLedger) Undrain(host string) (HostView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if host == "" {
		l.stats.Rejected++
		return HostView{}, ErrArgument
	}
	hostRow := l.hosts[host]
	if hostRow == nil {
		l.stats.Rejected++
		return HostView{}, ErrUnknownHost
	}
	if !hostRow.draining {
		l.stats.Rejected++
		return HostView{}, ErrNotDraining
	}

	hostRow.draining = false
	l.bumpRevisionLocked()
	return l.hostViewLocked(hostRow), nil
}

func validateSnapshotDoc(doc *snapshotDoc) error {
	if doc.Version != snapshotVersion || !validConfig(doc.Config) || doc.Now < 1 {
		return fmt.Errorf("%w: invalid snapshot header", ErrSnapshot)
	}
	if len(doc.Domains) > doc.Config.MaxDomains ||
		len(doc.Hosts) > doc.Config.MaxHosts ||
		len(doc.Placements) > doc.Config.MaxInstances {
		return fmt.Errorf("%w: table cap exceeded", ErrSnapshot)
	}

	generations := make(map[string]uint64, len(doc.Domains))
	for _, domain := range doc.Domains {
		if domain.Domain == "" || domain.Generation == 0 {
			return fmt.Errorf("%w: invalid domain row", ErrSnapshot)
		}
		if _, exists := generations[domain.Domain]; exists {
			return fmt.Errorf("%w: duplicate domain", ErrSnapshot)
		}
		generations[domain.Domain] = domain.Generation
	}

	hosts := make(map[string]snapshotHost, len(doc.Hosts))
	for _, host := range doc.Hosts {
		if host.Host == "" || host.Domain == "" || host.Slots <= 0 || host.Used < 0 || host.Used > host.Slots {
			return fmt.Errorf("%w: invalid host row", ErrSnapshot)
		}
		if _, exists := generations[host.Domain]; !exists {
			return fmt.Errorf("%w: host references unknown domain", ErrSnapshot)
		}
		if _, exists := hosts[host.Host]; exists {
			return fmt.Errorf("%w: duplicate host", ErrSnapshot)
		}
		hosts[host.Host] = host
	}

	placements := make(map[string]struct{}, len(doc.Placements))
	usedByHost := make(map[string]int32, len(doc.Hosts))
	for _, placement := range doc.Placements {
		if placement.Instance == "" || placement.Host == "" || placement.Domain == "" ||
			placement.Generation == 0 || placement.Tick == 0 || placement.ExpireAt <= placement.Tick {
			return fmt.Errorf("%w: invalid placement row", ErrSnapshot)
		}
		host, exists := hosts[placement.Host]
		if !exists || host.Domain != placement.Domain {
			return fmt.Errorf("%w: placement references unknown host", ErrSnapshot)
		}
		if placement.Generation != generations[placement.Domain] {
			return fmt.Errorf("%w: placement generation mismatch", ErrSnapshot)
		}
		if placement.Tick > doc.Now {
			return fmt.Errorf("%w: placement tick after clock", ErrSnapshot)
		}
		if _, exists := placements[placement.Instance]; exists {
			return fmt.Errorf("%w: duplicate placement", ErrSnapshot)
		}
		placements[placement.Instance] = struct{}{}
		usedByHost[placement.Host]++
	}

	for hostName, host := range hosts {
		if usedByHost[hostName] != host.Used {
			return fmt.Errorf("%w: host slot count mismatch", ErrSnapshot)
		}
	}
	return nil
}

func decodeSnapshot(data []byte) (*snapshotDoc, error) {
	if len(data) < len(snapshotMagic)+4 || string(data[:len(snapshotMagic)]) != snapshotMagic {
		return nil, ErrSnapshot
	}

	checksumStart := len(snapshotMagic)
	checksumEnd := len(data) - 4
	storedChecksum := binary.BigEndian.Uint32(data[checksumEnd:])
	actualChecksum := crc32.Checksum(data[checksumStart:checksumEnd], snapshotCRC)
	if storedChecksum != actualChecksum {
		return nil, ErrSnapshot
	}

	var doc snapshotDoc
	decoder := gob.NewDecoder(bytes.NewReader(data[checksumStart:checksumEnd]))
	if err := decoder.Decode(&doc); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSnapshot, err)
	}
	if err := validateSnapshotDoc(&doc); err != nil {
		return nil, err
	}
	return &doc, nil
}

func ledgerFromSnapshot(doc *snapshotDoc) *PlacementLedger {
	ledger := &PlacementLedger{
		cfg:          doc.Config,
		now:          doc.Now,
		revision:     doc.Revision,
		domains:      make(map[string]*domainRow, len(doc.Domains)),
		hosts:        make(map[string]*hostRow, len(doc.Hosts)),
		placements:   make(map[string]*placementRow, len(doc.Placements)),
		byHost:       make(map[string]map[string]struct{}),
		byDomain:     make(map[string]map[string]struct{}),
		deadlineHeap: make(deadlineHeap, 0, len(doc.Placements)),
		lastPlace:    doc.LastPlace,
		lastRebuild:  doc.LastRebuild,
		lastDrain:    doc.LastDrain,
		stats:        doc.Stats,
	}

	for _, domain := range doc.Domains {
		ledger.domains[domain.Domain] = &domainRow{
			domain:     domain.Domain,
			hosts:      make(map[string]struct{}),
			generation: domain.Generation,
		}
	}
	for _, host := range doc.Hosts {
		ledger.hosts[host.Host] = &hostRow{
			host:     host.Host,
			domain:   host.Domain,
			slots:    host.Slots,
			used:     host.Used,
			draining: host.Draining,
		}
		if domain := ledger.domains[host.Domain]; domain != nil {
			domain.hosts[host.Host] = struct{}{}
		}
	}
	for _, placement := range doc.Placements {
		row := &placementRow{
			instance:   placement.Instance,
			host:       placement.Host,
			domain:     placement.Domain,
			generation: placement.Generation,
			tick:       placement.Tick,
			expireAt:   placement.ExpireAt,
		}
		ledger.placements[row.instance] = row
		if ledger.byHost[row.host] == nil {
			ledger.byHost[row.host] = make(map[string]struct{})
		}
		ledger.byHost[row.host][row.instance] = struct{}{}
		if ledger.byDomain[row.domain] == nil {
			ledger.byDomain[row.domain] = make(map[string]struct{})
		}
		ledger.byDomain[row.domain][row.instance] = struct{}{}

		if ledger.isLiveLocked(row) {
			ledger.nextDeadlineSeq++
			row.deadlineSeq = ledger.nextDeadlineSeq
			ledger.deadlineHeap = append(ledger.deadlineHeap, deadlineEntry{
				deadline: row.expireAt,
				instance: row.instance,
				seq:      row.deadlineSeq,
			})
			ledger.liveCount++
		}
	}
	heap.Init(&ledger.deadlineHeap)

	ledger.stats.Revision = ledger.revision
	ledger.stats.Instances = len(ledger.placements)
	return ledger
}

// Snapshot exports the ledger as opaque bytes.
func (l *PlacementLedger) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.stats.Revision = l.revision
	l.stats.Instances = len(l.placements)

	doc := snapshotDoc{
		Version:     snapshotVersion,
		Config:      l.cfg,
		Now:         l.now,
		Revision:    l.revision,
		Stats:       l.stats,
		LastPlace:   l.lastPlace,
		LastRebuild: l.lastRebuild,
		LastDrain:   l.lastDrain,
	}
	for _, domain := range l.domains {
		doc.Domains = append(doc.Domains, snapshotDomain{
			Domain:     domain.domain,
			Generation: domain.generation,
		})
	}
	for _, host := range l.hosts {
		doc.Hosts = append(doc.Hosts, snapshotHost{
			Host:     host.host,
			Domain:   host.domain,
			Slots:    host.slots,
			Used:     host.used,
			Draining: host.draining,
		})
	}
	for _, placement := range l.placements {
		doc.Placements = append(doc.Placements, snapshotPlacement{
			Instance:   placement.instance,
			Host:       placement.host,
			Domain:     placement.domain,
			Generation: placement.generation,
			Tick:       placement.tick,
			ExpireAt:   placement.expireAt,
		})
	}

	var buffer bytes.Buffer
	buffer.WriteString(snapshotMagic)
	if err := gob.NewEncoder(&buffer).Encode(&doc); err != nil {
		return nil, err
	}

	body := buffer.Bytes()[len(snapshotMagic):]
	checksum := crc32.Checksum(body, snapshotCRC)
	var checksumBytes [4]byte
	binary.BigEndian.PutUint32(checksumBytes[:], checksum)
	buffer.Write(checksumBytes[:])

	return append([]byte(nil), buffer.Bytes()...), nil
}

// Restore replaces the whole ledger with one exported earlier. The bounds, the
// clock, the revision, the domains with their generations, the hosts with their
// slots and drain marks and the placements with their captured generation and
// deadline are restored together; a malformed payload is rejected atomically.
func (l *PlacementLedger) Restore(data []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	doc, err := decodeSnapshot(data)
	if err != nil {
		l.stats.Rejected++
		return err
	}

	candidate := ledgerFromSnapshot(doc)
	l.cfg = candidate.cfg
	l.now = candidate.now
	l.revision = candidate.revision
	l.domains = candidate.domains
	l.hosts = candidate.hosts
	l.placements = candidate.placements
	l.byHost = candidate.byHost
	l.byDomain = candidate.byDomain
	l.deadlineHeap = candidate.deadlineHeap
	l.nextDeadlineSeq = candidate.nextDeadlineSeq
	l.liveCount = candidate.liveCount
	l.lastPlace = candidate.lastPlace
	l.lastRebuild = candidate.lastRebuild
	l.lastDrain = candidate.lastDrain
	l.stats = candidate.stats
	l.stats.Restores++
	l.stats.Revision = l.revision
	l.stats.Instances = len(l.placements)
	return nil
}

// Validate checks the internal consistency of the ledger.
func (l *PlacementLedger) Validate() error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !validConfig(l.cfg) {
		return fmt.Errorf("%w: invalid config", ErrInvariant)
	}
	if l.now < 1 || l.revision != l.stats.Revision {
		return fmt.Errorf("%w: clock or revision mismatch", ErrInvariant)
	}
	if len(l.domains) > l.cfg.MaxDomains ||
		len(l.hosts) > l.cfg.MaxHosts ||
		len(l.placements) > l.cfg.MaxInstances {
		return fmt.Errorf("%w: table cap exceeded", ErrInvariant)
	}

	for domainName, domain := range l.domains {
		if domain.domain != domainName || domain.generation == 0 || domain.hosts == nil {
			return fmt.Errorf("%w: invalid domain row", ErrInvariant)
		}
		for hostName := range domain.hosts {
			host := l.hosts[hostName]
			if host == nil || host.domain != domainName {
				return fmt.Errorf("%w: domain host membership mismatch", ErrInvariant)
			}
		}
	}

	for hostName, host := range l.hosts {
		if host.host != hostName || host.slots <= 0 || host.used < 0 || host.used > host.slots {
			return fmt.Errorf("%w: invalid host row", ErrInvariant)
		}
		domain := l.domains[host.domain]
		if domain == nil {
			return fmt.Errorf("%w: host domain missing", ErrInvariant)
		}
		if _, ok := domain.hosts[hostName]; !ok {
			return fmt.Errorf("%w: host missing from domain index", ErrInvariant)
		}

		members := l.byHost[hostName]
		if int(host.used) != len(members) {
			return fmt.Errorf("%w: host used count and index differ", ErrInvariant)
		}
		for instance := range members {
			placement := l.placements[instance]
			if placement == nil || placement.host != hostName || placement.domain != host.domain {
				return fmt.Errorf("%w: host index points to invalid placement", ErrInvariant)
			}
		}
	}

	liveCount := 0
	for instance, placement := range l.placements {
		if placement.instance != instance || placement.tick == 0 || placement.expireAt <= placement.tick {
			return fmt.Errorf("%w: invalid placement row", ErrInvariant)
		}
		host := l.hosts[placement.host]
		if host == nil || host.domain != placement.domain {
			return fmt.Errorf("%w: placement host missing", ErrInvariant)
		}
		domain := l.domains[placement.domain]
		if domain == nil || placement.generation != domain.generation {
			return fmt.Errorf("%w: placement generation mismatch", ErrInvariant)
		}
		hostMembers := l.byHost[placement.host]
		domainMembers := l.byDomain[placement.domain]
		if hostMembers == nil || domainMembers == nil {
			return fmt.Errorf("%w: placement ownership index missing", ErrInvariant)
		}
		_, inHostIndex := hostMembers[instance]
		_, inDomainIndex := domainMembers[instance]
		if !inHostIndex || !inDomainIndex {
			return fmt.Errorf("%w: placement absent from ownership index", ErrInvariant)
		}
		if l.isLiveLocked(placement) {
			liveCount++
		}
	}
	if liveCount != l.liveCount {
		return fmt.Errorf("%w: live count mismatch", ErrInvariant)
	}

	for hostName, members := range l.byHost {
		host := l.hosts[hostName]
		if host == nil || len(members) != int(host.used) {
			return fmt.Errorf("%w: by-host index mismatch", ErrInvariant)
		}
	}
	for domainName, members := range l.byDomain {
		domain := l.domains[domainName]
		if domain == nil {
			return fmt.Errorf("%w: by-domain index missing domain", ErrInvariant)
		}
		for instance := range members {
			placement := l.placements[instance]
			if placement == nil || placement.domain != domainName {
				return fmt.Errorf("%w: by-domain index points to invalid placement", ErrInvariant)
			}
		}
	}
	return nil
}

// Summary reports the shape of the ledger.
func (l *PlacementLedger) Summary() Summary {
	l.mu.Lock()
	defer l.mu.Unlock()

	var slots, used int64
	draining := 0
	for _, host := range l.hosts {
		slots += int64(host.slots)
		used += int64(host.used)
		if host.draining {
			draining++
		}
	}
	return Summary{
		Domains:   len(l.domains),
		Hosts:     len(l.hosts),
		Instances: len(l.placements),
		Draining:  draining,
		Slots:     int32(slots),
		Used:      int32(used),
		Revision:  l.revision,
	}
}

// Stats reports the counters of the ledger.
func (l *PlacementLedger) Stats() Stats {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.stats.Instances = len(l.placements)
	l.stats.Revision = l.revision
	return l.stats
}

// LastPlace reports the most recent accepted placement.
func (l *PlacementLedger) LastPlace() PlaceReceipt {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastPlace
}

// LastRebuild reports the most recent accepted fault domain rebuild.
func (l *PlacementLedger) LastRebuild() RebuildReport {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastRebuild
}

// LastDrain reports the most recent accepted drain.
func (l *PlacementLedger) LastDrain() DrainReport {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastDrain
}
