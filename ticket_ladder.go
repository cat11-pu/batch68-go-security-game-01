package task

import "strconv"

// OpenTicket issues one single-use login ticket to a principal through a
// source. A principal may hold at most one open ticket, must not be
// quarantined or locked, must be past any throttle hold, and must still have
// attempt budget. The check and insertion are one critical section, so two
// concurrent requests for the same principal cannot both occupy a ticket or
// spend budget.
func (g *AttemptGateLedger) OpenTicket(principalID, sourceID string) (Ticket, error) {
	if principalID == "" || sourceID == "" {
		return Ticket{}, ErrInvalidArgument
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	principal, ok := g.principals[principalID]
	if !ok {
		g.stats.Rejected++
		return Ticket{}, ErrPrincipalUnknown
	}
	source, ok := g.sources[sourceID]
	if !ok {
		g.stats.Rejected++
		return Ticket{}, ErrSourceUnknown
	}

	g.refreshPrincipalLocked(principal)

	if principal.view.State == PrincipalQuarantined {
		g.stats.Rejected++
		return Ticket{}, ErrPrincipalQuarantined
	}
	if source.view.State == SourceSuspended {
		g.stats.Rejected++
		return Ticket{}, ErrSourceSuspended
	}
	if principal.view.Rung == RungLocked && principal.view.LockedUntil > g.now {
		g.stats.Rejected++
		return Ticket{}, ErrPrincipalLocked
	}
	if principal.view.Rung == RungThrottle && principal.view.HoldUntil > g.now {
		g.stats.Rejected++
		return Ticket{}, ErrThrottleHold
	}

	if principal.currentTicketID != "" {
		current, exists := g.tickets[principal.currentTicketID]
		if exists && current.ticket.State == TicketOpen && current.ticket.LeaseUntil <= g.now {
			g.expireTicketLocked(principal.currentTicketID)
		} else if !exists || current.ticket.State != TicketOpen {
			principal.currentTicketID = ""
			principal.view.Open = 0
		}
	}
	if principal.currentTicketID != "" {
		g.stats.Rejected++
		return Ticket{}, ErrTicketOpen
	}

	if principal.view.Budget <= 0 {
		g.stats.BudgetDenied++
		g.stats.Rejected++
		return Ticket{}, ErrBudgetExhausted
	}
	if g.openTickets >= g.policy.MaxOpenTickets {
		g.stats.Rejected++
		return Ticket{}, ErrTicketCap
	}

	g.seq++
	principal.view.Budget--
	ticket := Ticket{
		ID:         newTicketID(g.seq),
		Principal:  principalID,
		Source:     sourceID,
		Gen:        principal.view.StrikeGen,
		State:      TicketOpen,
		OpenedAt:   g.now,
		LeaseUntil: g.now + g.policy.LeaseTicks,
	}

	g.tickets[ticket.ID] = &ticketEntry{ticket: ticket}
	principal.currentTicketID = ticket.ID
	principal.view.Open = 1
	principal.ticketIDs = append(principal.ticketIDs, ticket.ID)
	source.openTicketIDs[ticket.ID] = struct{}{}
	source.view.Opened++
	g.openTickets++

	return ticket, nil
}

// SettleTicket settles one login ticket as a success or a failure and advances
// the principal's strike ladder. Generation, lease, principal gate and source
// state are all checked against the same principal account before the ticket
// is consumed.
func (g *AttemptGateLedger) SettleTicket(ticketID string, success bool) (SettleOutcome, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.tickets[ticketID]
	if !ok {
		g.stats.Rejected++
		return SettleOutcome{}, ErrTicketUnknown
	}
	ticket := record.ticket

	principal, ok := g.principals[ticket.Principal]
	if !ok {
		g.stats.Rejected++
		return SettleOutcome{}, ErrPrincipalUnknown
	}
	source, ok := g.sources[ticket.Source]
	if !ok {
		g.stats.Rejected++
		return SettleOutcome{}, ErrSourceUnknown
	}

	g.refreshPrincipalLocked(principal)

	if record.settled || ticket.State == TicketSettled {
		g.stats.Rejected++
		return SettleOutcome{}, ErrTicketSettled
	}
	if ticket.State == TicketExpired {
		g.stats.Rejected++
		return SettleOutcome{}, ErrTicketExpired
	}
	if principal.view.State == PrincipalQuarantined {
		g.stats.Rejected++
		return SettleOutcome{}, ErrPrincipalQuarantined
	}
	if source.view.State == SourceSuspended {
		g.stats.Rejected++
		return SettleOutcome{}, ErrSourceSuspended
	}
	if ticket.Gen != principal.view.StrikeGen {
		g.stats.Rejected++
		return SettleOutcome{}, ErrTicketStale
	}
	if ticket.LeaseUntil <= g.now {
		g.expireTicketLocked(ticketID)
		g.stats.Rejected++
		return SettleOutcome{}, ErrTicketExpired
	}
	if ticket.State != TicketOpen || principal.currentTicketID != ticketID {
		g.stats.Rejected++
		return SettleOutcome{}, ErrTicketVoided
	}
	if principal.view.Rung == RungLocked && principal.view.LockedUntil > g.now {
		g.stats.Rejected++
		return SettleOutcome{}, ErrPrincipalLocked
	}
	if principal.view.Rung == RungThrottle && principal.view.HoldUntil > g.now {
		g.stats.Rejected++
		return SettleOutcome{}, ErrThrottleHold
	}

	record.settled = true
	record.ticket.State = TicketSettled
	g.releaseTicketIndexesLocked(record)
	g.stats.Settled++

	if success {
		g.stats.Succeeded++
		principal.view.Rung = RungNormal
		principal.view.Strikes = 0
		principal.view.HoldUntil = 0
		principal.view.LockedUntil = 0
		return SettleOutcome{
			TicketID:  ticketID,
			Principal: ticket.Principal,
			Rung:      RungNormal,
			Strikes:   0,
			Reason:    TicketSettled,
		}, nil
	}

	g.stats.Failed++
	strikes := principal.view.Strikes + 1
	principal.view.Strikes = strikes

	rung := RungNormal
	waitTicks := 0
	holdUntil := 0
	lockedUntil := 0

	switch {
	case strikes >= g.policy.FailureLimit:
		rung = RungLocked
		waitTicks = g.policy.LockoutTicks
		lockedUntil = g.now + g.policy.LockoutTicks
		g.stats.Locked++
	case strikes >= g.policy.ThrottleAfter:
		rung = RungThrottle
		waitTicks = g.policy.HoldTicks
		holdUntil = g.now + g.policy.HoldTicks
		g.stats.Throttled++
	case strikes >= g.policy.ChallengeAfter:
		rung = RungChallenge
		g.stats.Challenged++
	}

	principal.view.Rung = rung
	principal.view.HoldUntil = holdUntil
	principal.view.LockedUntil = lockedUntil

	return SettleOutcome{
		TicketID:    ticketID,
		Principal:   ticket.Principal,
		Rung:        rung,
		Strikes:     strikes,
		WaitTicks:   waitTicks,
		LockedUntil: lockedUntil,
		Reason:      TicketSettled,
	}, nil
}

// TicketAt returns the public view of one login ticket.
func (g *AttemptGateLedger) TicketAt(ticketID string) (Ticket, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	record, ok := g.tickets[ticketID]
	if !ok {
		return Ticket{}, false
	}
	return record.ticket, true
}

// TicketsOf lists the tickets of one principal in issue order.
func (g *AttemptGateLedger) TicketsOf(principal string) []Ticket {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.principals[principal]
	if !ok {
		return nil
	}
	tickets := make([]Ticket, 0, len(entry.ticketIDs))
	for _, ticketID := range entry.ticketIDs {
		if record, ok := g.tickets[ticketID]; ok {
			tickets = append(tickets, record.ticket)
		}
	}
	return tickets
}

// RungOf reports the current ladder rung of one principal.
func (g *AttemptGateLedger) RungOf(principal string) (string, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.principals[principal]
	if !ok {
		return "", false
	}
	g.refreshPrincipalLocked(entry)
	return entry.view.Rung, true
}

// QuarantinePrincipal isolates one principal and voids its open ticket.
// Ladder progress, strike count and budget anchor remain on the same account.
func (g *AttemptGateLedger) QuarantinePrincipal(principal string) (PrincipalView, error) {
	if principal == "" {
		return PrincipalView{}, ErrInvalidArgument
	}
	g.mu.Lock()
	defer g.mu.Unlock()

	entry, ok := g.principals[principal]
	if !ok {
		g.stats.Rejected++
		return PrincipalView{}, ErrPrincipalUnknown
	}

	entry.view.State = PrincipalQuarantined
	g.voidOpenTicketLocked(entry.currentTicketID)
	return entry.view, nil
}

// ReleasePrincipal reactivates one quarantined principal under a new strike
// generation. The generation bump invalidates every previous ticket; the ladder
// and budget anchor are not reset.
func (g *AttemptGateLedger) ReleasePrincipal(principal string) (PrincipalView, error) {
	if principal == "" {
		return PrincipalView{}, ErrInvalidArgument
	}
	g.mu.Lock()
	defer g.mu.Unlock()

	entry, ok := g.principals[principal]
	if !ok {
		g.stats.Rejected++
		return PrincipalView{}, ErrPrincipalUnknown
	}
	if entry.view.State == PrincipalActive {
		return entry.view, nil
	}

	entry.view.State = PrincipalActive
	entry.view.StrikeGen++
	g.voidOpenTicketLocked(entry.currentTicketID)
	g.refreshPrincipalLocked(entry)
	return entry.view, nil
}

// SuspendSource blocks one attempt source and immediately voids its live
// tickets.
func (g *AttemptGateLedger) SuspendSource(source string) (SourceView, error) {
	if source == "" {
		return SourceView{}, ErrInvalidArgument
	}
	g.mu.Lock()
	defer g.mu.Unlock()

	entry, ok := g.sources[source]
	if !ok {
		g.stats.Rejected++
		return SourceView{}, ErrSourceUnknown
	}
	if entry.view.State == SourceSuspended {
		return entry.view, nil
	}

	entry.view.State = SourceSuspended
	ticketIDs := make([]string, 0, len(entry.openTicketIDs))
	for ticketID := range entry.openTicketIDs {
		ticketIDs = append(ticketIDs, ticketID)
	}
	for _, ticketID := range ticketIDs {
		g.voidOpenTicketLocked(ticketID)
	}
	return entry.view, nil
}

// ReleaseSource reactivates one suspended source. Previously voided tickets
// remain invalid and must be replaced by newly issued tickets.
func (g *AttemptGateLedger) ReleaseSource(source string) (SourceView, error) {
	if source == "" {
		return SourceView{}, ErrInvalidArgument
	}
	g.mu.Lock()
	defer g.mu.Unlock()

	entry, ok := g.sources[source]
	if !ok {
		g.stats.Rejected++
		return SourceView{}, ErrSourceUnknown
	}
	entry.view.State = SourceActive
	return entry.view, nil
}

func newTicketID(sequence uint64) string {
	var buffer [24]byte
	digits := strconv.AppendUint(buffer[:0], sequence, 10)
	return "ticket-" + string(digits)
}

// releaseTicketIndexesLocked removes a ticket from the principal's current
// slot and the source's live index. The caller must hold g.mu.
func (g *AttemptGateLedger) releaseTicketIndexesLocked(record *ticketEntry) {
	ticket := record.ticket
	g.openTickets--

	if principal, ok := g.principals[ticket.Principal]; ok &&
		principal.currentTicketID == ticket.ID {
		principal.currentTicketID = ""
		principal.view.Open = 0
	}
	if source, ok := g.sources[ticket.Source]; ok {
		delete(source.openTicketIDs, ticket.ID)
	}
}

// expireTicketLocked marks one live ticket expired and releases its indexes.
func (g *AttemptGateLedger) expireTicketLocked(ticketID string) {
	record, ok := g.tickets[ticketID]
	if !ok || record.ticket.State != TicketOpen {
		return
	}
	record.ticket.State = TicketExpired
	g.releaseTicketIndexesLocked(record)
	g.stats.Expired++
}

// voidOpenTicketLocked marks one live ticket voided and releases its indexes.
func (g *AttemptGateLedger) voidOpenTicketLocked(ticketID string) {
	if ticketID == "" {
		return
	}
	record, ok := g.tickets[ticketID]
	if !ok || record.ticket.State != TicketOpen {
		return
	}
	record.ticket.State = TicketVoided
	g.releaseTicketIndexesLocked(record)
}
