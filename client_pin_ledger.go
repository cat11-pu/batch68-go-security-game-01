package task

// VerifyOffer checks one client offer against the host's current primary key or
// the staged candidate of an open overlap window. A client with a pin for the
// host must present the pinned fingerprint and no older generation.
func (l *HostKeyRotationLedger) VerifyOffer(client, host, fingerprint string, generation int) (Verification, error) {
	return Verification{}, errNotImplemented
}

// PinClient records or replaces one client side host key pin.
func (l *HostKeyRotationLedger) PinClient(client, host, fingerprint string, generation int) (ClientPin, error) {
	return ClientPin{}, errNotImplemented
}

// PinOf returns the pin one client holds for one host.
func (l *HostKeyRotationLedger) PinOf(client, host string) (ClientPin, bool) {
	return ClientPin{}, false
}

// ForgetClient removes every pin held by one client and returns how many pins
// were removed.
func (l *HostKeyRotationLedger) ForgetClient(client string) (int, error) {
	return 0, errNotImplemented
}
