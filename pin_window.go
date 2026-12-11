package task

// IssuePin fixes one request to one host resolution, selecting the first
// address family in the tenant policy that the current resolution carries.
func (p *ResolutionPinner) IssuePin(requestID, tenant, host string) (PinTicket, error) {
	return PinTicket{}, errNotImplemented
}

// RevokePin withdraws one active pin ticket.
func (p *ResolutionPinner) RevokePin(requestID string) (PinTicket, error) {
	return PinTicket{}, errNotImplemented
}

// PinAt returns one pin ticket.
func (p *ResolutionPinner) PinAt(requestID string) (PinTicket, bool) {
	return PinTicket{}, false
}

// RedeemPin validates one ticket, consumes it and returns the pinned address.
func (p *ResolutionPinner) RedeemPin(requestID string) (FetchPermit, error) {
	return FetchPermit{}, errNotImplemented
}

// PermitAt returns the permit produced by one redeemed ticket.
func (p *ResolutionPinner) PermitAt(requestID string) (FetchPermit, bool) {
	return FetchPermit{}, false
}

// VerifyPin validates one ticket without consuming it.
func (p *ResolutionPinner) VerifyPin(requestID string) (PinTicket, error) {
	return PinTicket{}, errNotImplemented
}

// PinsOf lists every ticket issued to one tenant in request order.
func (p *ResolutionPinner) PinsOf(tenant string) []PinTicket {
	return nil
}

// PinCount reports how many tickets are still active.
func (p *ResolutionPinner) PinCount() int {
	return 0
}

// TenantCount reports how many tenants are registered.
func (p *ResolutionPinner) TenantCount() int {
	return 0
}

// HostCount reports how many hosts are currently resolved.
func (p *ResolutionPinner) HostCount() int {
	return 0
}

// ExportPins exports tenants, hosts, generations, tickets, permits and counters
// as an opaque byte string.
func (p *ResolutionPinner) ExportPins() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadPins replaces the whole pinner state with a journal after validating the
// complete payload. A malformed payload leaves the state untouched.
func (p *ResolutionPinner) LoadPins(data []byte) error {
	return errNotImplemented
}
