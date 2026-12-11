package task

// OpenConnection negotiates the first supported content encoding of a request
// body and reserves its initial plaintext credit. The connection starts
// streaming under a fresh epoch.
func (l *InflateCreditLedger) OpenConnection(connID string, encodings []string) (ConnView, error) {
	return ConnView{}, errNotImplemented
}

// ReserveCredit grows the prepaid plaintext credit of one connection from the
// shared pool.
func (l *InflateCreditLedger) ReserveCredit(connID string, extra int64) (ConnView, error) {
	return ConnView{}, errNotImplemented
}

// ReleaseCredit returns unused prepaid credit of one connection to the shared
// pool. Releasing more than the reservation is refused.
func (l *InflateCreditLedger) ReleaseCredit(connID string, amount int64) (ConnView, error) {
	return ConnView{}, errNotImplemented
}

// Renegotiate swaps the content encoding of one connection and rotates its
// epoch. The frame window restarts while the cumulative byte totals and the
// reservation are kept.
func (l *InflateCreditLedger) Renegotiate(connID, encoding string) (ConnView, error) {
	return ConnView{}, errNotImplemented
}

// CloseConnection drains one connection and returns its unused credit to the
// shared pool.
func (l *InflateCreditLedger) CloseConnection(connID string) (ConnView, error) {
	return ConnView{}, errNotImplemented
}

// AbortConnection discards one connection, records the reason and returns its
// unused credit to the shared pool.
func (l *InflateCreditLedger) AbortConnection(connID, reason string) (ConnView, error) {
	return ConnView{}, errNotImplemented
}
