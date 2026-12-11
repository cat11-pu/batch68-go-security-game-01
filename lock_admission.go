package task

// IssueTicket records one open admission ticket for an owner.
func (l *AdmissionLedger) IssueTicket(owner string) (Ticket, error) {
	return Ticket{}, errNotImplemented
}

// CloseTicket removes one terminal ticket from the ledger.
func (l *AdmissionLedger) CloseTicket(ticketID string) (Ticket, error) {
	return Ticket{}, errNotImplemented
}

// ArmWait admits one wait edge from a ticket to a lock. An edge that would
// close a wait cycle is refused without changing the graph.
func (l *AdmissionLedger) ArmWait(ticketID, lockID string) (WaitEdge, error) {
	return WaitEdge{}, errNotImplemented
}

// CancelWait withdraws the wait edge of one ticket.
func (l *AdmissionLedger) CancelWait(ticketID string) (Ticket, error) {
	return Ticket{}, errNotImplemented
}

// ExpireTicket retires one ticket, clears its wait edge and advances the
// epoch of every lock it was queued on.
func (l *AdmissionLedger) ExpireTicket(ticketID string) (Ticket, error) {
	return Ticket{}, errNotImplemented
}

// TicketState returns the public view of one ticket.
func (l *AdmissionLedger) TicketState(ticketID string) (Ticket, bool) {
	return Ticket{}, false
}

// EdgeOf returns the wait edge of one ticket.
func (l *AdmissionLedger) EdgeOf(ticketID string) (WaitEdge, bool) {
	return WaitEdge{}, false
}

// WaitDepth reports the number of tickets on the wait chain starting at one
// ticket.
func (l *AdmissionLedger) WaitDepth(ticketID string) int {
	return 0
}
