package task

// RotateEpoch starts a new active key epoch. The previous active epoch moves to
// retiring and stops accepting new records, while its handles stay usable until
// the epoch is retired.
func (l *SealedFieldLedger) RotateEpoch() (EpochView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if len(l.epochs) >= l.limits.MaxEpochs {
		l.stats.Rejects++
		return EpochView{}, ErrEpochCap
	}

	previous := l.current
	oldEpoch, ok := l.epochs[previous]
	if !ok || oldEpoch.view.State != EpochActive {
		l.stats.Rejects++
		return EpochView{}, ErrEpochUnknown
	}
	oldEpoch.view.State = EpochRetiring

	next := previous + 1
	epoch := &epochEntry{
		view:    EpochView{Epoch: next, State: EpochActive},
		records: make(map[fieldKey]bool),
		handles: make(map[string]bool),
	}
	l.epochs[next] = epoch
	l.current = next
	l.stats.Rotations++
	return epoch.view, nil
}

// RetireEpoch retires one key epoch. An epoch that is still current or still
// holds live handles cannot be retired.
func (l *SealedFieldLedger) RetireEpoch(epoch uint64) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	target, ok := l.epochs[epoch]
	if !ok {
		l.stats.Rejects++
		return ErrEpochUnknown
	}
	switch target.view.State {
	case EpochActive:
		l.stats.Rejects++
		return ErrEpochCurrent
	case EpochRetired:
		l.stats.Rejects++
		return ErrEpochRetired
	}
	if len(target.handles) > 0 {
		l.stats.Rejects++
		return ErrEpochHeld
	}
	target.view.State = EpochRetired
	l.stats.Retirements++
	return nil
}

// CurrentEpoch reports the active key epoch.
func (l *SealedFieldLedger) CurrentEpoch() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.current
}

// EpochAt returns the public view of one key epoch.
func (l *SealedFieldLedger) EpochAt(epoch uint64) (EpochView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	target, ok := l.epochs[epoch]
	if !ok {
		return EpochView{}, false
	}
	return target.view, true
}

// RebindHandle re-seals the record behind one handle under the current key
// epoch and moves the handle with it. The handle lease keeps its deadline.
func (l *SealedFieldLedger) RebindHandle(handleID string) (Handle, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	stored, ok := l.handles[handleID]
	if !ok {
		l.stats.Rejects++
		return Handle{}, ErrHandleUnknown
	}
	handle := &stored.handle
	if handle.State == HandleShredded {
		l.stats.Rejects++
		return Handle{}, ErrHandleRetired
	}

	if boundEpoch, ok := l.epochs[handle.Epoch]; ok && boundEpoch.view.State == EpochRetired {
		l.stats.Rejects++
		return Handle{}, ErrEpochRetired
	}

	currentEpoch, ok := l.epochs[l.current]
	if !ok || currentEpoch.view.State != EpochActive {
		l.stats.Rejects++
		return Handle{}, ErrEpochUnknown
	}

	if handle.Epoch == l.current {
		return *handle, nil
	}

	subject := l.subjects[handle.Subject]
	if subject == nil {
		l.stats.Rejects++
		return Handle{}, ErrSubjectUnknown
	}
	record := subject.records[handle.Field]
	if record == nil {
		l.stats.Rejects++
		return Handle{}, ErrFieldMissing
	}

	// Move the handle's own binding out of its old epoch index.
	if oldEpoch, ok := l.epochs[handle.Epoch]; ok {
		delete(oldEpoch.handles, handle.ID)
		oldEpoch.view.Handles = len(oldEpoch.handles)
	}

	// Move the shared record to the current epoch as well. The record may
	// already sit on an intermediate epoch when another handle was rebound
	// earlier, so migrate from whatever epoch currently indexes it.
	if record.record.Epoch != l.current {
		if recordedEpoch, ok := l.epochs[record.record.Epoch]; ok {
			delete(recordedEpoch.records, fieldKey{subject: handle.Subject, field: handle.Field})
			recordedEpoch.view.Records = len(recordedEpoch.records)
		}
		record.record.Epoch = l.current
		currentEpoch.records[fieldKey{subject: handle.Subject, field: handle.Field}] = true
		currentEpoch.view.Records = len(currentEpoch.records)
	}

	handle.Epoch = l.current
	currentEpoch.handles[handle.ID] = true
	currentEpoch.view.Handles = len(currentEpoch.handles)
	l.stats.Rebinds++
	return *handle, nil
}
