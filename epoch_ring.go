package task

// RotateEpoch starts a new active key epoch. The previous active epoch moves to
// retiring and stops accepting new records, while its handles stay usable until
// the epoch is retired.
func (l *SealedFieldLedger) RotateEpoch() (EpochView, error) {
	return EpochView{}, errNotImplemented
}

// RetireEpoch retires one key epoch. An epoch that is still current or still
// holds live handles cannot be retired.
func (l *SealedFieldLedger) RetireEpoch(epoch uint64) error {
	return errNotImplemented
}

// CurrentEpoch reports the active key epoch.
func (l *SealedFieldLedger) CurrentEpoch() uint64 {
	return 0
}

// EpochAt returns the public view of one key epoch.
func (l *SealedFieldLedger) EpochAt(epoch uint64) (EpochView, bool) {
	return EpochView{}, false
}

// RebindHandle re-seals the record behind one handle under the current key
// epoch and moves the handle with it. The handle lease keeps its deadline.
func (l *SealedFieldLedger) RebindHandle(handle string) (Handle, error) {
	return Handle{}, errNotImplemented
}
