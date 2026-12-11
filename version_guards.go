package task

// ArmRetention establishes the first retention generation of one version. The
// deadline must lie in the future and inside MaxRetentionSeconds.
func (r *RetentionArbiter) ArmRetention(objectID, versionID string, until int64) (Guard, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	state, ok := r.versionStateLocked(objectID, versionID)
	if !ok {
		return Guard{}, r.rejectLocked(ErrVersionNotFound)
	}
	if until <= r.clock {
		return Guard{}, r.rejectLocked(ErrInvalidArgument)
	}
	if until-r.clock > r.bounds.MaxRetentionSeconds {
		return Guard{}, r.rejectLocked(ErrInvalidArgument)
	}
	if state.version.Deleted {
		return Guard{}, r.rejectLocked(ErrVersionDeleted)
	}
	if state.guard != nil {
		return Guard{}, r.rejectLocked(ErrInvalidArgument)
	}

	guard := &Guard{
		ObjectID:   objectID,
		VersionID:  versionID,
		Until:      until,
		Generation: 1,
		Armed:      true,
	}
	state.guard = guard
	r.armedTotal++
	return *guard, nil
}

// AdvanceRetention moves the retention deadline of one version strictly
// forward and advances its generation. A grant bound to an earlier generation
// can never commit against the new guard.
func (r *RetentionArbiter) AdvanceRetention(objectID, versionID string, until int64) (Guard, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	state, ok := r.versionStateLocked(objectID, versionID)
	if !ok {
		return Guard{}, r.rejectLocked(ErrVersionNotFound)
	}
	if state.version.Deleted {
		return Guard{}, r.rejectLocked(ErrVersionDeleted)
	}
	if state.guard == nil {
		return Guard{}, r.rejectLocked(ErrGuardMissing)
	}
	if until <= state.guard.Until {
		return Guard{}, r.rejectLocked(ErrRetentionRewind)
	}

	previous := state.guard
	guard := &Guard{
		ObjectID:   objectID,
		VersionID:  versionID,
		Until:      until,
		Generation: previous.Generation + 1,
		Armed:      true,
	}
	state.guard = guard
	if !previous.Armed {
		r.armedTotal++
	}
	return *guard, nil
}

// DropRetention removes the retention guard of one version. A pending deletion
// intent blocks the drop.
func (r *RetentionArbiter) DropRetention(objectID, versionID string) (Guard, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	state, ok := r.versionStateLocked(objectID, versionID)
	if !ok {
		return Guard{}, r.rejectLocked(ErrVersionNotFound)
	}
	if state.guard == nil {
		return Guard{}, r.rejectLocked(ErrGuardMissing)
	}
	if state.pendingID != "" {
		if intent := r.intents[state.pendingID]; intent != nil &&
			(intent.State == IntentFiled || intent.State == IntentGranted) {
			return Guard{}, r.rejectLocked(ErrIntentPending)
		}
		state.pendingID = ""
	}

	dropped := *state.guard
	if state.guard.Armed {
		r.armedTotal--
	}
	state.guard = nil
	return dropped, nil
}

// GuardOf returns the retention guard of one version, including an expired
// guard that is still retained for audit and generation fencing.
func (r *RetentionArbiter) GuardOf(objectID, versionID string) (Guard, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	state, ok := r.versionStateLocked(objectID, versionID)
	if !ok || state.guard == nil {
		return Guard{}, false
	}
	return *state.guard, true
}

// GuardsOf lists the retention guards of every version of one object in
// registration order.
func (r *RetentionArbiter) GuardsOf(objectID string) []Guard {
	r.mu.Lock()
	defer r.mu.Unlock()
	object := r.objects[objectID]
	if object == nil {
		return []Guard{}
	}
	guards := make([]Guard, 0, len(object.versions))
	for _, versionID := range object.versions {
		state := r.versions[versionKey{ObjectID: objectID, VersionID: versionID}]
		if state != nil && state.guard != nil {
			guards = append(guards, *state.guard)
		}
	}
	return guards
}

// RetentionGeneration reports the current retention generation of one version.
// A version without a guard reports zero.
func (r *RetentionArbiter) RetentionGeneration(objectID, versionID string) uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	state, ok := r.versionStateLocked(objectID, versionID)
	if !ok || state.guard == nil {
		return 0
	}
	return state.guard.Generation
}

// CanDelete reports whether a version may currently receive a delete marker.
// The deadline is inclusive: a deadline equal to the logical clock is due.
func (r *RetentionArbiter) CanDelete(objectID, versionID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	state, ok := r.versionStateLocked(objectID, versionID)
	if !ok || state.guard == nil {
		return ok
	}
	return state.guard.Until <= r.clock
}

// ArmedCount reports how many retention guards are still armed.
func (r *RetentionArbiter) ArmedCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.armedTotal
}
