package task

// OpenWindow opens one rotation overlap window for a host. The candidate key
// must already be offered and must not be the host's primary key. During the
// overlap both the current primary and the staged candidate are acceptable.
func (l *HostKeyRotationLedger) OpenWindow(host, fingerprint string, overlap int) (WindowView, error) {
	return WindowView{}, errNotImplemented
}

// WindowOf returns the public view of one rotation window.
func (l *HostKeyRotationLedger) WindowOf(windowID string) (WindowView, bool) {
	return WindowView{}, false
}

// WindowsOf lists the rotation windows of one host in open order.
func (l *HostKeyRotationLedger) WindowsOf(host string) []WindowView {
	return nil
}

// SealWindow promotes the staged candidate to primary, retires the previous
// primary and advances the host generation.
func (l *HostKeyRotationLedger) SealWindow(windowID string) (HostView, error) {
	return HostView{}, errNotImplemented
}

// CloseWindow closes one overlap window without promoting its candidate. The
// staged candidate is retired and the previous primary remains current.
func (l *HostKeyRotationLedger) CloseWindow(windowID string) (WindowView, error) {
	return WindowView{}, errNotImplemented
}

// RevokeKey revokes one host key. A revoked primary stops verifying offers
// until another key is promoted.
func (l *HostKeyRotationLedger) RevokeKey(host, fingerprint string) (KeyView, error) {
	return KeyView{}, errNotImplemented
}

// KeyCount reports how many keys one host holds.
func (l *HostKeyRotationLedger) KeyCount(host string) int {
	return 0
}

// WindowCount reports how many rotation windows are held.
func (l *HostKeyRotationLedger) WindowCount() int {
	return 0
}
