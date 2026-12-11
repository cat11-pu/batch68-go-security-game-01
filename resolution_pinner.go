package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
)

// Errors reported by the resolution pinner.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrTenantUnknown   = errors.New("tenant not registered")
	ErrTenantExists    = errors.New("tenant already registered")
	ErrTenantCap       = errors.New("tenant capacity exhausted")
	ErrFamilyUnknown   = errors.New("address family not supported")
	ErrFamilyDenied    = errors.New("address family not allowed for the tenant")
	ErrHostUnknown     = errors.New("host not resolved")
	ErrHostExists      = errors.New("host already resolved")
	ErrHostCap         = errors.New("host capacity exhausted")
	ErrAddressInvalid  = errors.New("address is malformed or mismatches its family")
	ErrAddressCap      = errors.New("address capacity exhausted")
	ErrPinUnknown      = errors.New("pin ticket not issued")
	ErrPinExists       = errors.New("pin ticket already issued")
	ErrPinCap          = errors.New("pin ticket capacity exhausted")
	ErrPinRevoked      = errors.New("pin ticket revoked")
	ErrPinConsumed     = errors.New("pin ticket already redeemed")
	ErrPinExpired      = errors.New("pin ticket outside the rebinding window")
	ErrPinStale        = errors.New("pin ticket refers to a dropped resolution")
	ErrBadPins         = errors.New("malformed pin journal")
)

// Address families and pin states kept by the pinner.
const (
	FamilyV4    = "v4"
	FamilyV6    = "v6"
	PinActive   = "active"
	PinConsumed = "consumed"
	PinRevoked  = "revoked"
	PinExpired  = "expired"
)

// ResolverBounds bounds one resolution pinner. MaxWindow is the number of host
// generations a pin may survive before it must be renewed.
type ResolverBounds struct {
	MaxTenants          int
	MaxHosts            int
	MaxAddressesPerHost int
	MaxPins             int
	MaxWindow           int
}

// TenantView is the externally visible state of one tenant. Allowed lists the
// address families the tenant may egress on, in preference order.
type TenantView struct {
	Tenant  string
	Allowed []string
	Pins    int
}

// ResolvedAddress is one address with its address family.
type ResolvedAddress struct {
	IP     string
	Family string
}

// ResolutionView is the externally visible state of one resolved host. Families
// counts the distinct address families in the current resolution.
type ResolutionView struct {
	Host       string
	Generation int
	Addresses  int
	Families   int
}

// PinTicket binds one request to one host resolution, one address family and
// one concrete address. The pinned address does not change when the host is
// resolved again.
type PinTicket struct {
	RequestID  string
	Tenant     string
	Host       string
	Generation int
	Family     string
	Address    string
	State      string
}

// FetchPermit is the outcome of one successful redemption. Pinned is always
// true because the permit carries the address fixed when the ticket was issued.
type FetchPermit struct {
	RequestID  string
	Tenant     string
	Host       string
	Generation int
	Family     string
	Address    string
	Pinned     bool
}

// PinStats counts the activity of one pinner.
type PinStats struct {
	Tenants    int
	Hosts      int
	Addresses  int
	Pins       int
	Issued     int
	Redeemed   int
	Expired    int
	Denied     int
	Consumed   int
	Rejections int
}

// tenantEntry is one registered tenant and its family policy.
type tenantEntry struct {
	view TenantView
}

// hostEntry is one active host resolution episode. incarnation identifies the
// episode across a drop and a later re-resolution.
type hostEntry struct {
	view        ResolutionView
	addresses   []ResolvedAddress
	incarnation uint64
}

// pinEntry is one issued pin ticket and, after redemption, its permit.
type pinEntry struct {
	view            PinTicket
	permit          FetchPermit
	order           uint64
	hostIncarnation uint64
}

// ResolutionPinner pins outbound requests to one concrete resolve result so a
// later DNS rebinding cannot move the connection to another address.
type ResolutionPinner struct {
	cfg       ResolverBounds
	mu        sync.Mutex
	seq       uint64
	hostSeq   uint64
	permitSeq uint64
	tenants   map[string]*tenantEntry
	hosts     map[string]*hostEntry
	hostGens  map[string]uint64
	pins      map[string]*pinEntry
	stats     PinStats
}

// NewResolutionPinner builds an empty pinner with the given bounds.
func NewResolutionPinner(bounds ResolverBounds) *ResolutionPinner {
	return &ResolutionPinner{
		cfg:      bounds,
		tenants:  make(map[string]*tenantEntry),
		hosts:    make(map[string]*hostEntry),
		hostGens: make(map[string]uint64),
		pins:     make(map[string]*pinEntry),
	}
}

// SetResolverBounds replaces the bounds of the pinner.
func (p *ResolutionPinner) SetResolverBounds(bounds ResolverBounds) error {
	if !validResolverBounds(bounds) {
		return ErrInvalidArgument
	}
	p.mu.Lock()
	p.cfg = bounds
	p.mu.Unlock()
	return nil
}

// ResolverBounds returns the bounds the pinner was built with.
func (p *ResolutionPinner) ResolverBounds() ResolverBounds {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg
}

// RegisterTenant adds one tenant with an ordered address family policy.
func (p *ResolutionPinner) RegisterTenant(tenant string, allowed []string) (TenantView, error) {
	if tenant == "" {
		return TenantView{}, ErrInvalidArgument
	}
	if err := validateFamilyPolicy(allowed); err != nil {
		return TenantView{}, err
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if _, exists := p.tenants[tenant]; exists {
		return TenantView{}, ErrTenantExists
	}
	if len(p.tenants) >= p.cfg.MaxTenants {
		return TenantView{}, ErrTenantCap
	}

	entry := &tenantEntry{view: TenantView{
		Tenant:  tenant,
		Allowed: cloneStringSlice(allowed),
	}}
	p.tenants[tenant] = entry
	return tenantViewLocked(entry.view), nil
}

// UpdateFamilyPolicy replaces the address family policy of one tenant.
func (p *ResolutionPinner) UpdateFamilyPolicy(tenant string, allowed []string) (TenantView, error) {
	if tenant == "" {
		return TenantView{}, ErrInvalidArgument
	}
	if err := validateFamilyPolicy(allowed); err != nil {
		return TenantView{}, err
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	tenantEntry, exists := p.tenants[tenant]
	if !exists {
		return TenantView{}, ErrTenantUnknown
	}
	tenantEntry.view.Allowed = cloneStringSlice(allowed)
	return tenantViewLocked(tenantEntry.view), nil
}

// TenantAt returns the public view of one tenant.
func (p *ResolutionPinner) TenantAt(tenant string) (TenantView, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, exists := p.tenants[tenant]
	if !exists {
		return TenantView{}, false
	}
	return tenantViewLocked(entry.view), true
}

// ResolveHost records the first resolution of one host at generation one.
func (p *ResolutionPinner) ResolveHost(host string, addresses []ResolvedAddress) (ResolutionView, error) {
	if host == "" {
		return ResolutionView{}, ErrInvalidArgument
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	cleaned, err := normalizeResolvedAddresses(addresses, p.cfg.MaxAddressesPerHost)
	if err != nil {
		return ResolutionView{}, err
	}
	if _, exists := p.hosts[host]; exists {
		return ResolutionView{}, ErrHostExists
	}
	if len(p.hosts) >= p.cfg.MaxHosts {
		return ResolutionView{}, ErrHostCap
	}

	generation := int(p.hostGens[host]) + 1
	p.hostGens[host] = uint64(generation)
	p.hostSeq++
	view := ResolutionView{
		Host:       host,
		Generation: generation,
		Addresses:  len(cleaned),
		Families:   countAddressFamilies(cleaned),
	}
	p.hosts[host] = &hostEntry{
		view:        view,
		addresses:   cleaned,
		incarnation: p.hostSeq,
	}
	return view, nil
}

// RefreshHost records a new resolution of one host and advances its generation.
func (p *ResolutionPinner) RefreshHost(host string, addresses []ResolvedAddress) (ResolutionView, error) {
	if host == "" {
		return ResolutionView{}, ErrInvalidArgument
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	cleaned, err := normalizeResolvedAddresses(addresses, p.cfg.MaxAddressesPerHost)
	if err != nil {
		return ResolutionView{}, err
	}
	hostEntry, exists := p.hosts[host]
	if !exists {
		return ResolutionView{}, ErrHostUnknown
	}

	generation := hostEntry.view.Generation + 1
	p.hostGens[host] = uint64(generation)
	hostEntry.view.Generation = generation
	hostEntry.view.Addresses = len(cleaned)
	hostEntry.view.Families = countAddressFamilies(cleaned)
	hostEntry.addresses = cleaned
	p.sweepExpiredPinsLocked(hostEntry)
	return hostEntry.view, nil
}

// DropHost removes one resolved host. Pins issued before the drop become stale.
func (p *ResolutionPinner) DropHost(host string) error {
	if host == "" {
		return ErrInvalidArgument
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if _, exists := p.hosts[host]; !exists {
		return ErrHostUnknown
	}
	delete(p.hosts, host)
	return nil
}

// HostAt returns the public view of one resolved host.
func (p *ResolutionPinner) HostAt(host string) (ResolutionView, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, exists := p.hosts[host]
	if !exists {
		return ResolutionView{}, false
	}
	return entry.view, true
}

// AddressesOf lists the addresses of the current resolution of one host.
func (p *ResolutionPinner) AddressesOf(host string) ([]ResolvedAddress, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, exists := p.hosts[host]
	if !exists {
		return nil, ErrHostUnknown
	}
	return cloneAddressSlice(entry.addresses), nil
}

// CurrentGeneration reports the current resolution generation of one host.
func (p *ResolutionPinner) CurrentGeneration(host string) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, exists := p.hosts[host]
	if !exists {
		return 0, ErrHostUnknown
	}
	return entry.view.Generation, nil
}

// Stats reports the counters of the pinner.
func (p *ResolutionPinner) Stats() PinStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.statsSnapshotLocked()
}

// Sequence reports the next logical sequence number.
func (p *ResolutionPinner) Sequence() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.seq
}

// pinJournal is the internal form sealed inside the opaque pin envelope. It
// carries host generations and incarnations, tenant family policies, tickets,
// permits and counters so a restored pinner resumes at the same point.
type pinJournal struct {
	Bounds    ResolverBounds
	Seq       uint64
	HostSeq   uint64
	PermitSeq uint64
	Tenants   []TenantView
	Hosts     []hostSnapshot
	Pins      []pinSnapshot
	HostGens  map[string]uint64
	Stats     PinStats
}

// hostSnapshot is the serialized state of one host.
type hostSnapshot struct {
	View        ResolutionView
	Addresses   []ResolvedAddress
	Incarnation uint64
}

// pinSnapshot is the serialized state of one pin and its permit.
type pinSnapshot struct {
	View            PinTicket
	Permit          FetchPermit
	Order           uint64
	HostIncarnation uint64
}

// marshalPinJournal encodes the payload that ExportPins seals into its opaque
// envelope.
func marshalPinJournal(journal pinJournal) ([]byte, error) {
	return json.Marshal(journal)
}

func (p *ResolutionPinner) statsSnapshotLocked() PinStats {
	stats := p.stats
	stats.Tenants = len(p.tenants)
	stats.Hosts = len(p.hosts)
	stats.Addresses = p.addressCountLocked()
	stats.Pins = p.activePinCountLocked()
	return stats
}

func (p *ResolutionPinner) addressCountLocked() int {
	total := 0
	for _, hostEntry := range p.hosts {
		total += len(hostEntry.addresses)
	}
	return total
}

func (p *ResolutionPinner) activePinCountLocked() int {
	total := 0
	for _, pinEntry := range p.pins {
		if pinEntry.view.State == PinActive {
			total++
		}
	}
	return total
}

func (p *ResolutionPinner) sweepExpiredPinsLocked(host *hostEntry) {
	for _, pinEntry := range p.pins {
		ticket := pinEntry.view
		if ticket.Host != host.view.Host || ticket.State != PinActive {
			continue
		}
		if host.view.Generation-ticket.Generation > p.cfg.MaxWindow {
			p.expirePinLocked(pinEntry)
		}
	}
}

func (p *ResolutionPinner) expirePinLocked(pinEntry *pinEntry) {
	pinEntry.view.State = PinExpired
	if tenantEntry := p.tenants[pinEntry.view.Tenant]; tenantEntry != nil && tenantEntry.view.Pins > 0 {
		tenantEntry.view.Pins--
	}
	p.stats.Expired++
}

func tenantViewLocked(view TenantView) TenantView {
	return TenantView{
		Tenant:  view.Tenant,
		Allowed: cloneStringSlice(view.Allowed),
		Pins:    view.Pins,
	}
}

func validateFamilyPolicy(allowed []string) error {
	if len(allowed) == 0 {
		return ErrInvalidArgument
	}
	for _, family := range allowed {
		if !validFamily(family) {
			return ErrFamilyUnknown
		}
	}
	return nil
}

func normalizeResolvedAddresses(addresses []ResolvedAddress, maxAddresses int) ([]ResolvedAddress, error) {
	if len(addresses) == 0 {
		return nil, ErrInvalidArgument
	}
	if len(addresses) > maxAddresses {
		return nil, ErrAddressCap
	}

	cleaned := make([]ResolvedAddress, 0, len(addresses))
	seen := make(map[string]struct{}, len(addresses))
	for _, address := range addresses {
		parsed := net.ParseIP(address.IP)
		if parsed == nil {
			return nil, ErrAddressInvalid
		}
		if !validFamily(address.Family) {
			return nil, ErrFamilyUnknown
		}
		if addressFamily(address.IP) != address.Family {
			return nil, ErrAddressInvalid
		}
		identity := parsed.String()
		if _, exists := seen[identity]; exists {
			return nil, ErrInvalidArgument
		}
		seen[identity] = struct{}{}
		cleaned = append(cleaned, ResolvedAddress{IP: address.IP, Family: address.Family})
	}
	return cleaned, nil
}

func countAddressFamilies(addresses []ResolvedAddress) int {
	families := make(map[string]struct{}, 2)
	for _, address := range addresses {
		families[address.Family] = struct{}{}
	}
	return len(families)
}

func familyAllowed(allowed []string, family string) bool {
	for _, current := range allowed {
		if current == family {
			return true
		}
	}
	return false
}

func cloneStringSlice(values []string) []string {
	if len(values) == 0 {
		return []string{}
	}
	return append([]string(nil), values...)
}

func cloneAddressSlice(values []ResolvedAddress) []ResolvedAddress {
	if len(values) == 0 {
		return []ResolvedAddress{}
	}
	return append([]ResolvedAddress(nil), values...)
}

func badJournal(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrBadPins, fmt.Sprintf(format, args...))
}

func validatePinJournal(journal *pinJournal) error {
	if journal == nil || !validResolverBounds(journal.Bounds) {
		return badJournal("invalid resolver bounds")
	}

	tenants := make(map[string]struct{}, len(journal.Tenants))
	for _, tenant := range journal.Tenants {
		if tenant.Tenant == "" || len(tenant.Allowed) == 0 {
			return badJournal("invalid tenant policy")
		}
		for _, family := range tenant.Allowed {
			if !validFamily(family) {
				return badJournal("unsupported tenant family %q", family)
			}
		}
		if _, exists := tenants[tenant.Tenant]; exists {
			return badJournal("duplicate tenant %q", tenant.Tenant)
		}
		tenants[tenant.Tenant] = struct{}{}
	}
	if len(journal.Tenants) > journal.Bounds.MaxTenants {
		return badJournal("tenant count exceeds bounds")
	}

	hosts := make(map[string]hostSnapshot, len(journal.Hosts))
	for _, snapshot := range journal.Hosts {
		view := snapshot.View
		if view.Host == "" || view.Generation <= 0 || snapshot.Incarnation == 0 {
			return badJournal("invalid host snapshot")
		}
		addresses, err := normalizeResolvedAddresses(snapshot.Addresses, journal.Bounds.MaxAddressesPerHost)
		if err != nil {
			return badJournal("host %q has invalid addresses: %v", view.Host, err)
		}
		if view.Addresses != len(addresses) || view.Families != countAddressFamilies(addresses) {
			return badJournal("host %q view does not match addresses", view.Host)
		}
		generation, exists := journal.HostGens[view.Host]
		if !exists || int(generation) != view.Generation {
			return badJournal("host %q generation ledger mismatch", view.Host)
		}
		if snapshot.Incarnation > journal.HostSeq {
			return badJournal("host incarnation exceeds sequence")
		}
		if _, exists := hosts[view.Host]; exists {
			return badJournal("duplicate host %q", view.Host)
		}
		hosts[view.Host] = snapshot
	}
	for host, generation := range journal.HostGens {
		if host == "" || generation == 0 {
			return badJournal("invalid host generation ledger entry")
		}
	}

	pins := make(map[string]struct{}, len(journal.Pins))
	activePins := 0
	consumedPins := 0
	var maxPinOrder uint64
	for _, snapshot := range journal.Pins {
		ticket := snapshot.View
		if ticket.RequestID == "" || ticket.Tenant == "" || ticket.Host == "" ||
			ticket.Generation <= 0 || ticket.Address == "" {
			return badJournal("invalid pin ticket")
		}
		if !validFamily(ticket.Family) || addressFamily(ticket.Address) != ticket.Family {
			return badJournal("pin %q has an invalid pinned family or address", ticket.RequestID)
		}
		if _, exists := tenants[ticket.Tenant]; !exists {
			return badJournal("pin %q references unknown tenant", ticket.RequestID)
		}
		if _, exists := pins[ticket.RequestID]; exists {
			return badJournal("duplicate pin %q", ticket.RequestID)
		}
		pins[ticket.RequestID] = struct{}{}
		if snapshot.Order == 0 || snapshot.HostIncarnation == 0 {
			return badJournal("pin %q lacks ordering or resolution incarnation", ticket.RequestID)
		}
		if snapshot.Order > maxPinOrder {
			maxPinOrder = snapshot.Order
		}
		if host, exists := hosts[ticket.Host]; exists && ticket.Generation > host.View.Generation {
			return badJournal("pin %q is newer than its host generation", ticket.RequestID)
		}
		if generation, exists := journal.HostGens[ticket.Host]; exists && uint64(ticket.Generation) > generation {
			return badJournal("pin %q is newer than the generation ledger", ticket.RequestID)
		}

		switch ticket.State {
		case PinActive:
			activePins++
		case PinConsumed:
			consumedPins++
			wantPermit := FetchPermit{
				RequestID:  ticket.RequestID,
				Tenant:     ticket.Tenant,
				Host:       ticket.Host,
				Generation: ticket.Generation,
				Family:     ticket.Family,
				Address:    ticket.Address,
				Pinned:     true,
			}
			if snapshot.Permit != wantPermit {
				return badJournal("consumed pin %q has an inconsistent permit", ticket.RequestID)
			}
		case PinRevoked, PinExpired:
			if snapshot.Permit != (FetchPermit{}) {
				return badJournal("terminal pin %q unexpectedly carries a permit", ticket.RequestID)
			}
		default:
			return badJournal("pin %q has unknown state %q", ticket.RequestID, ticket.State)
		}
	}
	if activePins > journal.Bounds.MaxPins {
		return badJournal("active pin count exceeds bounds")
	}
	if journal.Seq < maxPinOrder || journal.PermitSeq < uint64(consumedPins) {
		return badJournal("sequence counters are behind journal contents")
	}
	return nil
}

// validResolverBounds reports whether the bounds are usable.
func validResolverBounds(bounds ResolverBounds) bool {
	return bounds.MaxTenants > 0 &&
		bounds.MaxHosts > 0 &&
		bounds.MaxAddressesPerHost > 0 &&
		bounds.MaxPins > 0 &&
		bounds.MaxWindow > 0
}

// validFamily reports whether the text names an address family.
func validFamily(family string) bool {
	return family == FamilyV4 || family == FamilyV6
}

// addressFamily reports the family of one parsed IP address, or an empty string
// when the address is malformed.
func addressFamily(ip string) string {
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return ""
	}
	if parsed.To4() != nil {
		return FamilyV4
	}
	return FamilyV6
}
