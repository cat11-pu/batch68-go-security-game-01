package task

// GrantNext hands one lock to the oldest waiting ticket. The caller must
// present the lock epoch it observed when the ticket was queued.
func (l *AdmissionLedger) GrantNext(lockID string, epoch uint64) (Grant, error) {
	return Grant{}, errNotImplemented
}

// ReleaseLock releases one held lock and retires the holding ticket.
func (l *AdmissionLedger) ReleaseLock(lockID string) (LockView, error) {
	return LockView{}, errNotImplemented
}

// LockState returns the public view of one lock.
func (l *AdmissionLedger) LockState(lockID string) (LockView, bool) {
	return LockView{}, false
}

// QueueOf lists the tickets waiting on one lock in admission order.
func (l *AdmissionLedger) QueueOf(lockID string) []string {
	return nil
}

// HeldBy lists the locks currently held by one owner.
func (l *AdmissionLedger) HeldBy(owner string) []string {
	return nil
}

// RejectionCount reports how many admissions were refused.
func (l *AdmissionLedger) RejectionCount() int {
	return 0
}

// GrantCount reports how many lock handovers succeeded.
func (l *AdmissionLedger) GrantCount() int {
	return 0
}

// ExpiredCount reports how many tickets expired.
func (l *AdmissionLedger) ExpiredCount() int {
	return 0
}

// Stats reports the counters of the ledger.
func (l *AdmissionLedger) Stats() LedgerStats {
	return LedgerStats{}
}

// FreezeLedger exports tickets, wait edges, locks and counters as opaque
// bytes.
func (l *AdmissionLedger) FreezeLedger() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadLedger replaces the whole ledger state with frozen bytes.
func (l *AdmissionLedger) LoadLedger(data []byte) error {
	return errNotImplemented
}
