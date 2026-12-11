package task

// OpenTicket issues one single-use login ticket to a principal through a
// source. A principal may hold at most one open ticket, must not be
// quarantined or locked, must be past any throttle hold, and must still have
// attempt budget.
func (g *AttemptGateLedger) OpenTicket(principal, source string) (Ticket, error) {
	return Ticket{}, errNotImplemented
}

// SettleTicket settles one login ticket as a success or a failure and advances
// the principal's strike ladder. A ticket from an older strike generation, an
// expired lease or an already settled ticket is rejected.
func (g *AttemptGateLedger) SettleTicket(ticket string, success bool) (SettleOutcome, error) {
	return SettleOutcome{}, errNotImplemented
}

// TicketAt returns the public view of one login ticket.
func (g *AttemptGateLedger) TicketAt(ticket string) (Ticket, bool) {
	return Ticket{}, false
}

// TicketsOf lists the tickets of one principal in issue order.
func (g *AttemptGateLedger) TicketsOf(principal string) []Ticket {
	return nil
}

// RungOf reports the current ladder rung of one principal.
func (g *AttemptGateLedger) RungOf(principal string) (string, bool) {
	return "", false
}

// QuarantinePrincipal isolates one principal and voids its open ticket.
func (g *AttemptGateLedger) QuarantinePrincipal(principal string) (PrincipalView, error) {
	return PrincipalView{}, errNotImplemented
}

// ReleasePrincipal reactivates one quarantined principal under a new strike
// generation, voiding any ticket from the previous generation.
func (g *AttemptGateLedger) ReleasePrincipal(principal string) (PrincipalView, error) {
	return PrincipalView{}, errNotImplemented
}

// SuspendSource blocks one attempt source.
func (g *AttemptGateLedger) SuspendSource(source string) (SourceView, error) {
	return SourceView{}, errNotImplemented
}

// ReleaseSource reactivates one suspended source.
func (g *AttemptGateLedger) ReleaseSource(source string) (SourceView, error) {
	return SourceView{}, errNotImplemented
}
