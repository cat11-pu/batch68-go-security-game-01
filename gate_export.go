package task

// FreezeLedger writes the gate as an opaque ledger payload.
func (g *AttemptGateLedger) FreezeLedger() ([]byte, error) {
	return nil, errNotImplemented
}

// ThawLedger replaces the whole gate state with one payload. A malformed
// payload is rejected without touching the current state.
func (g *AttemptGateLedger) ThawLedger(data []byte) error {
	return errNotImplemented
}
