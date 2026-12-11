package task

// Verify checks one signed request against the session state, the accepted key
// epoch, the timestamp skew and the sliding sequence window, and consumes its
// sequence position once. The signature is checked last.
func (w *ReplayWindowLedger) Verify(peer string, epoch uint64, seq int64, timestampMillis int64, signature string) (AcceptanceView, error) {
	return AcceptanceView{}, errNotImplemented
}

// VerifySigned checks one signed request value.
func (w *ReplayWindowLedger) VerifySigned(req SignedRequest) (AcceptanceView, error) {
	return AcceptanceView{}, errNotImplemented
}

// Seen reports whether one sequence position is currently marked inside the
// window of one session.
func (w *ReplayWindowLedger) Seen(peer string, seq int64) bool {
	return false
}

// AcceptCount reports how many requests one session has accepted.
func (w *ReplayWindowLedger) AcceptCount(peer string) int {
	return 0
}

// ReplayCount reports how many requests one session rejected as replays.
func (w *ReplayWindowLedger) ReplayCount(peer string) int {
	return 0
}

// CompareWords reports how many sequence bitmap words the last verification of
// one session inspected.
func (w *ReplayWindowLedger) CompareWords(peer string) int {
	return 0
}
