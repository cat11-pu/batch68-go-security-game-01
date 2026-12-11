package task

// Establish moves one opened session into the established state. The session
// must hold an accepted key epoch before it can accept signed requests.
func (w *ReplayWindowLedger) Establish(peer string) (SessionView, error) {
	return SessionView{}, errNotImplemented
}

// Drain moves one established session into draining so that in-flight readers
// can finish while no new request is accepted.
func (w *ReplayWindowLedger) Drain(peer string) (SessionView, error) {
	return SessionView{}, errNotImplemented
}

// OfferEpoch adds one key epoch to a peer session in the offered state. Epoch
// numbers must move forward and stay inside the per-session capacity.
func (w *ReplayWindowLedger) OfferEpoch(peer string, epoch uint64) (EpochView, error) {
	return EpochView{}, errNotImplemented
}

// AcceptEpoch promotes one offered epoch to accepted and retires the epoch that
// was accepted before it.
func (w *ReplayWindowLedger) AcceptEpoch(peer string, epoch uint64) (EpochView, error) {
	return EpochView{}, errNotImplemented
}

// RetireEpoch retires one accepted epoch so that its signatures stop verifying.
func (w *ReplayWindowLedger) RetireEpoch(peer string, epoch uint64) (EpochView, error) {
	return EpochView{}, errNotImplemented
}

// EpochOf reports the currently accepted key epoch of one peer session.
func (w *ReplayWindowLedger) EpochOf(peer string) (EpochView, bool) {
	return EpochView{}, false
}

// HighestSeq reports the highest sequence number accepted by one session, or
// zero before the first acceptance.
func (w *ReplayWindowLedger) HighestSeq(peer string) int64 {
	return 0
}

// WindowStart reports the lowest sequence number still covered by the window of
// one session.
func (w *ReplayWindowLedger) WindowStart(peer string) int64 {
	return 0
}

// Sign produces the opaque signature of one request bound to the accepted key
// epoch of a peer session.
func (w *ReplayWindowLedger) Sign(peer string, epoch uint64, seq int64, timestampMillis int64) (string, error) {
	return "", errNotImplemented
}
