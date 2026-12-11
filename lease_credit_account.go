package task

// GrantLease reserves a run of pages immediately ahead of one reader cursor.
// The lease must fit the reader credit, the per-lease page limit and must not
// overlap another active lease of the same reader.
func (l *WindowResidencyLedger) GrantLease(readerID string, pages int) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// SettleLease turns a granted lease into resident pages. A lease that was
// expired by a direction change or a trim settles no pages.
func (l *WindowResidencyLedger) SettleLease(leaseID string) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// LeaseOf returns the public view of one lease.
func (l *WindowResidencyLedger) LeaseOf(leaseID string) (LeaseView, bool) {
	return LeaseView{}, false
}
