package task

// CollectCredential converts one confirmed session into a credential bound to
// the claiming subject. The collecting device must own the session, the poll
// interval must have elapsed, and the requested scope must stay inside the
// scope offered at pairing.
func (l *DevicePairingLedger) CollectCredential(session, device, scope string) (DeviceCredential, error) {
	return DeviceCredential{}, errNotImplemented
}

// RotateCredential advances one credential to its next generation.
func (l *DevicePairingLedger) RotateCredential(credential string) (DeviceCredential, error) {
	return DeviceCredential{}, errNotImplemented
}

// RevokeCredential revokes one credential.
func (l *DevicePairingLedger) RevokeCredential(credential string) (DeviceCredential, error) {
	return DeviceCredential{}, errNotImplemented
}

// Stats reports the counters of the ledger.
func (l *DevicePairingLedger) Stats() PairingStats {
	return PairingStats{}
}

// ExportSessions writes the ledger as an opaque payload.
func (l *DevicePairingLedger) ExportSessions() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadSessions replaces the whole ledger state with one payload. A malformed
// payload is rejected without touching the current state.
func (l *DevicePairingLedger) LoadSessions(data []byte) error {
	return errNotImplemented
}
