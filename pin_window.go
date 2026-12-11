package task

import (
	"encoding/json"
	"errors"
	"sort"
)

// IssuePin fixes one request to one host resolution, selecting the first
// address family in the tenant policy that the current resolution carries.
func (p *ResolutionPinner) IssuePin(requestID, tenant, host string) (PinTicket, error) {
	if requestID == "" || tenant == "" || host == "" {
		return PinTicket{}, ErrInvalidArgument
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if _, exists := p.pins[requestID]; exists {
		return PinTicket{}, ErrPinExists
	}
	tenantEntry, exists := p.tenants[tenant]
	if !exists {
		return PinTicket{}, ErrTenantUnknown
	}
	hostEntry, exists := p.hosts[host]
	if !exists {
		return PinTicket{}, ErrHostUnknown
	}

	selected, err := selectPinnedAddress(tenantEntry.view.Allowed, hostEntry.addresses)
	if err != nil {
		return PinTicket{}, err
	}
	if p.activePinCountLocked() >= p.cfg.MaxPins {
		return PinTicket{}, ErrPinCap
	}

	p.seq++
	ticket := PinTicket{
		RequestID:  requestID,
		Tenant:     tenant,
		Host:       host,
		Generation: hostEntry.view.Generation,
		Family:     selected.Family,
		Address:    selected.IP,
		State:      PinActive,
	}
	p.pins[requestID] = &pinEntry{
		view:            ticket,
		order:           p.seq,
		hostIncarnation: hostEntry.incarnation,
	}
	tenantEntry.view.Pins++
	p.stats.Issued++
	return ticket, nil
}

// RevokePin withdraws one active pin ticket.
func (p *ResolutionPinner) RevokePin(requestID string) (PinTicket, error) {
	if requestID == "" {
		return PinTicket{}, ErrInvalidArgument
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	pinEntry, exists := p.pins[requestID]
	if !exists {
		return PinTicket{}, ErrPinUnknown
	}

	switch pinEntry.view.State {
	case PinActive:
		pinEntry.view.State = PinRevoked
		if tenantEntry := p.tenants[pinEntry.view.Tenant]; tenantEntry != nil && tenantEntry.view.Pins > 0 {
			tenantEntry.view.Pins--
		}
		return pinEntry.view, nil
	case PinRevoked:
		return pinEntry.view, ErrPinRevoked
	case PinConsumed:
		return pinEntry.view, ErrPinConsumed
	case PinExpired:
		return pinEntry.view, ErrPinExpired
	default:
		return pinEntry.view, ErrPinUnknown
	}
}

// PinAt returns one pin ticket.
func (p *ResolutionPinner) PinAt(requestID string) (PinTicket, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	pinEntry, exists := p.pins[requestID]
	if !exists {
		return PinTicket{}, false
	}
	return pinEntry.view, true
}

// RedeemPin validates one ticket, atomically consumes it and returns the pinned
// address. The state transition and permit publication happen in the same
// critical section, so concurrent redemptions of one request produce exactly
// one permit.
func (p *ResolutionPinner) RedeemPin(requestID string) (FetchPermit, error) {
	if requestID == "" {
		return FetchPermit{}, ErrInvalidArgument
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	pinEntry, exists := p.pins[requestID]
	if !exists {
		p.stats.Rejections++
		return FetchPermit{}, ErrPinUnknown
	}

	switch pinEntry.view.State {
	case PinConsumed:
		p.stats.Rejections++
		return FetchPermit{}, ErrPinConsumed
	case PinRevoked:
		p.stats.Rejections++
		return FetchPermit{}, ErrPinRevoked
	case PinExpired:
		p.stats.Rejections++
		return FetchPermit{}, ErrPinExpired
	}

	if err := p.validateActivePinLocked(pinEntry); err != nil {
		p.stats.Rejections++
		if errors.Is(err, ErrFamilyDenied) {
			p.stats.Denied++
		}
		return FetchPermit{}, err
	}

	ticket := pinEntry.view
	permit := FetchPermit{
		RequestID:  ticket.RequestID,
		Tenant:     ticket.Tenant,
		Host:       ticket.Host,
		Generation: ticket.Generation,
		Family:     ticket.Family,
		Address:    ticket.Address,
		Pinned:     true,
	}
	pinEntry.view.State = PinConsumed
	pinEntry.permit = permit
	if tenantEntry := p.tenants[ticket.Tenant]; tenantEntry != nil && tenantEntry.view.Pins > 0 {
		tenantEntry.view.Pins--
	}
	p.permitSeq++
	p.stats.Redeemed++
	p.stats.Consumed++
	return permit, nil
}

// PermitAt returns the permit produced by one redeemed ticket.
func (p *ResolutionPinner) PermitAt(requestID string) (FetchPermit, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	pinEntry, exists := p.pins[requestID]
	if !exists || pinEntry.view.State != PinConsumed {
		return FetchPermit{}, false
	}
	return pinEntry.permit, true
}

// VerifyPin validates one ticket without consuming it.
func (p *ResolutionPinner) VerifyPin(requestID string) (PinTicket, error) {
	if requestID == "" {
		return PinTicket{}, ErrInvalidArgument
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	pinEntry, exists := p.pins[requestID]
	if !exists {
		return PinTicket{}, ErrPinUnknown
	}
	if pinEntry.view.State != PinActive {
		return pinEntry.view, pinStateError(pinEntry.view.State)
	}
	if err := p.validateActivePinLocked(pinEntry); err != nil {
		return PinTicket{}, err
	}
	return pinEntry.view, nil
}

// PinsOf lists every ticket issued to one tenant in request order.
func (p *ResolutionPinner) PinsOf(tenant string) []PinTicket {
	p.mu.Lock()
	defer p.mu.Unlock()

	type orderedPin struct {
		ticket PinTicket
		order  uint64
	}
	ordered := make([]orderedPin, 0)
	for _, pinEntry := range p.pins {
		if pinEntry.view.Tenant == tenant {
			ordered = append(ordered, orderedPin{ticket: pinEntry.view, order: pinEntry.order})
		}
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		return ordered[i].order < ordered[j].order
	})

	tickets := make([]PinTicket, 0, len(ordered))
	for _, item := range ordered {
		tickets = append(tickets, item.ticket)
	}
	return tickets
}

// PinCount reports how many tickets are still active.
func (p *ResolutionPinner) PinCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.activePinCountLocked()
}

// TenantCount reports how many tenants are registered.
func (p *ResolutionPinner) TenantCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.tenants)
}

// HostCount reports how many hosts are currently resolved.
func (p *ResolutionPinner) HostCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.hosts)
}

// ExportPins exports tenants, hosts, generations, tickets, permits and counters
// as an opaque byte string.
func (p *ResolutionPinner) ExportPins() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	stats := p.statsSnapshotLocked()
	activeByTenant := make(map[string]int)
	for _, pinEntry := range p.pins {
		if pinEntry.view.State == PinActive {
			activeByTenant[pinEntry.view.Tenant]++
		}
	}

	tenants := make([]TenantView, 0, len(p.tenants))
	for _, tenantEntry := range p.tenants {
		view := tenantViewLocked(tenantEntry.view)
		view.Pins = activeByTenant[view.Tenant]
		tenants = append(tenants, view)
	}
	sort.Slice(tenants, func(i, j int) bool { return tenants[i].Tenant < tenants[j].Tenant })

	hosts := make([]hostSnapshot, 0, len(p.hosts))
	for _, hostEntry := range p.hosts {
		hosts = append(hosts, hostSnapshot{
			View:        hostEntry.view,
			Addresses:   cloneAddressSlice(hostEntry.addresses),
			Incarnation: hostEntry.incarnation,
		})
	}
	sort.Slice(hosts, func(i, j int) bool { return hosts[i].View.Host < hosts[j].View.Host })

	pins := make([]pinSnapshot, 0, len(p.pins))
	for _, pinEntry := range p.pins {
		pins = append(pins, pinSnapshot{
			View:            pinEntry.view,
			Permit:          pinEntry.permit,
			Order:           pinEntry.order,
			HostIncarnation: pinEntry.hostIncarnation,
		})
	}
	sort.Slice(pins, func(i, j int) bool { return pins[i].Order < pins[j].Order })

	hostGens := make(map[string]uint64, len(p.hostGens))
	for host, generation := range p.hostGens {
		hostGens[host] = generation
	}

	journal := pinJournal{
		Bounds:    p.cfg,
		Seq:       p.seq,
		HostSeq:   p.hostSeq,
		PermitSeq: p.permitSeq,
		Tenants:   tenants,
		Hosts:     hosts,
		Pins:      pins,
		HostGens:  hostGens,
		Stats:     stats,
	}
	return marshalPinJournal(journal)
}

// LoadPins replaces the whole pinner state with a journal after validating the
// complete payload. A malformed payload leaves the state untouched.
func (p *ResolutionPinner) LoadPins(data []byte) error {
	if len(data) == 0 {
		return ErrBadPins
	}

	var journal pinJournal
	if err := json.Unmarshal(data, &journal); err != nil {
		return badJournal("decode pin journal: %v", err)
	}
	if err := validatePinJournal(&journal); err != nil {
		return err
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	tenants := make(map[string]*tenantEntry, len(journal.Tenants))
	for _, view := range journal.Tenants {
		tenants[view.Tenant] = &tenantEntry{view: TenantView{
			Tenant:  view.Tenant,
			Allowed: cloneStringSlice(view.Allowed),
		}}
	}

	hosts := make(map[string]*hostEntry, len(journal.Hosts))
	for _, snapshot := range journal.Hosts {
		hosts[snapshot.View.Host] = &hostEntry{
			view:        snapshot.View,
			addresses:   cloneAddressSlice(snapshot.Addresses),
			incarnation: snapshot.Incarnation,
		}
	}

	hostGens := make(map[string]uint64, len(journal.HostGens))
	for host, generation := range journal.HostGens {
		hostGens[host] = generation
	}

	pins := make(map[string]*pinEntry, len(journal.Pins))
	activeByTenant := make(map[string]int)
	for _, snapshot := range journal.Pins {
		pins[snapshot.View.RequestID] = &pinEntry{
			view:            snapshot.View,
			permit:          snapshot.Permit,
			order:           snapshot.Order,
			hostIncarnation: snapshot.HostIncarnation,
		}
		if snapshot.View.State == PinActive {
			activeByTenant[snapshot.View.Tenant]++
		}
	}
	for tenant, count := range activeByTenant {
		if tenantEntry := tenants[tenant]; tenantEntry != nil {
			tenantEntry.view.Pins = count
		}
	}

	p.cfg = journal.Bounds
	p.seq = journal.Seq
	p.hostSeq = journal.HostSeq
	p.permitSeq = journal.PermitSeq
	p.tenants = tenants
	p.hosts = hosts
	p.hostGens = hostGens
	p.pins = pins
	p.stats = journal.Stats
	return nil
}

func selectPinnedAddress(policy []string, addresses []ResolvedAddress) (ResolvedAddress, error) {
	firstByFamily := make(map[string]ResolvedAddress, 2)
	for _, address := range addresses {
		if _, exists := firstByFamily[address.Family]; !exists {
			firstByFamily[address.Family] = address
		}
	}
	for _, family := range policy {
		if address, exists := firstByFamily[family]; exists {
			return address, nil
		}
	}
	return ResolvedAddress{}, ErrFamilyDenied
}

func (p *ResolutionPinner) validateActivePinLocked(pinEntry *pinEntry) error {
	ticket := pinEntry.view
	tenantEntry, exists := p.tenants[ticket.Tenant]
	if !exists {
		return ErrTenantUnknown
	}
	hostEntry, exists := p.hosts[ticket.Host]
	if !exists || hostEntry.incarnation != pinEntry.hostIncarnation {
		return ErrPinStale
	}

	if hostEntry.view.Generation < ticket.Generation ||
		hostEntry.view.Generation-ticket.Generation > p.cfg.MaxWindow {
		p.expirePinLocked(pinEntry)
		return ErrPinExpired
	}
	if !familyAllowed(tenantEntry.view.Allowed, ticket.Family) {
		return ErrFamilyDenied
	}
	return nil
}

func pinStateError(state string) error {
	switch state {
	case PinRevoked:
		return ErrPinRevoked
	case PinConsumed:
		return ErrPinConsumed
	case PinExpired:
		return ErrPinExpired
	default:
		return ErrPinUnknown
	}
}
