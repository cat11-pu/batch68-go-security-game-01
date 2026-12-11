package task

import "fmt"

// FileIntent files one deletion request for a version. The request receives the
// next global arbitration sequence and cannot mature before its grace window
// closes. The whole check-and-append critical section holds the arbiter lock,
// so concurrent submissions for one version receive exactly one acceptance.
func (r *RetentionArbiter) FileIntent(objectID, versionID, requester string) (Intent, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	state, ok := r.versionStateLocked(objectID, versionID)
	if !ok {
		return Intent{}, r.rejectLocked(ErrVersionNotFound)
	}
	if state.version.Deleted {
		return Intent{}, r.rejectLocked(ErrVersionDeleted)
	}
	if state.pendingID != "" {
		if existing := r.intents[state.pendingID]; existing != nil &&
			(existing.State == IntentFiled || existing.State == IntentGranted) {
			return Intent{}, r.rejectLocked(ErrIntentExists)
		}
		state.pendingID = ""
	}
	if r.pendingTotal >= r.bounds.MaxPending {
		return Intent{}, r.rejectLocked(ErrIntentCap)
	}

	sequence := r.seq
	intentID := fmt.Sprintf("intent-%012d", sequence)
	r.seq++
	intent := &Intent{
		IntentID:  intentID,
		ObjectID:  objectID,
		VersionID: versionID,
		Requester: requester,
		Sequence:  sequence,
		State:     IntentFiled,
		FiledAt:   r.clock,
		NotBefore: r.clock + r.bounds.MaxGraceSeconds,
	}
	r.intents[intentID] = intent
	state.pendingID = intentID

	object := r.objects[objectID]
	if object == nil {
		object = &objectIndex{}
		r.objects[objectID] = object
	}
	object.queue = append(object.queue, intentID)
	r.pendingTotal++
	return *intent, nil
}

// Arbitrate grants one filed deletion intent after its grace window. Only the
// head of the object's sequence-ordered active queue may be granted.
func (r *RetentionArbiter) Arbitrate(intentID string) (Intent, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	intent, ok := r.intents[intentID]
	if !ok {
		return Intent{}, r.rejectLocked(ErrIntentNotFound)
	}
	if intent.State != IntentFiled {
		return Intent{}, r.rejectLocked(ErrIntentState)
	}

	object := r.objects[intent.ObjectID]
	if object == nil || len(object.queue) == 0 || object.queue[0] != intentID {
		return Intent{}, r.rejectLocked(ErrIntentOrder)
	}
	if r.clock < intent.NotBefore {
		return Intent{}, r.rejectLocked(ErrGraceOpen)
	}

	intent.State = IntentGranted
	if state, exists := r.versionStateLocked(intent.ObjectID, intent.VersionID); exists && state.guard != nil {
		intent.guardGen = state.guard.Generation
	} else {
		intent.guardGen = 0
	}
	r.grantedTotal++
	return *intent, nil
}

// CommitIntent writes the delete marker once the exact grant generation is
// still current and its retention deadline has reached the inclusive clock
// boundary. A later retention generation invalidates the grant even if the new
// deadline has also expired.
func (r *RetentionArbiter) CommitIntent(intentID string) (Intent, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	intent, ok := r.intents[intentID]
	if !ok {
		return Intent{}, r.rejectLocked(ErrIntentNotFound)
	}
	if intent.State != IntentGranted {
		return Intent{}, r.rejectLocked(ErrIntentState)
	}

	state, exists := r.versionStateLocked(intent.ObjectID, intent.VersionID)
	if !exists {
		return Intent{}, r.rejectLocked(ErrVersionNotFound)
	}

	currentGeneration := uint64(0)
	if state.guard != nil {
		currentGeneration = state.guard.Generation
	}
	if intent.guardGen != currentGeneration {
		return Intent{}, r.rejectLocked(ErrIntentState)
	}
	if state.guard != nil && state.guard.Until > r.clock {
		return Intent{}, r.rejectLocked(ErrRetentionActive)
	}

	intent.State = IntentCommitted
	state.version.Deleted = true
	state.version.Marker = intent.Sequence
	if state.guard != nil {
		if state.guard.Armed {
			r.armedTotal--
		}
		state.guard = nil
	}
	state.pendingID = ""
	r.removeQueueIDLocked(intent.ObjectID, intent.IntentID)
	r.pendingTotal--
	r.grantedTotal--
	r.stats.Committed++
	return *intent, nil
}

// DismissIntent closes one filed or granted intent without deleting the
// version and releases its pending slot.
func (r *RetentionArbiter) DismissIntent(intentID, reason string) (Intent, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	intent, ok := r.intents[intentID]
	if !ok {
		return Intent{}, r.rejectLocked(ErrIntentNotFound)
	}
	if intent.State != IntentFiled && intent.State != IntentGranted {
		return Intent{}, r.rejectLocked(ErrIntentState)
	}
	wasGranted := intent.State == IntentGranted

	intent.State = IntentDismissed
	intent.Reason = reason
	if state, exists := r.versionStateLocked(intent.ObjectID, intent.VersionID); exists && state.pendingID == intentID {
		state.pendingID = ""
	}
	r.removeQueueIDLocked(intent.ObjectID, intentID)
	r.pendingTotal--
	if wasGranted {
		r.grantedTotal--
	}
	r.stats.Dismissed++
	return *intent, nil
}

// IntentOf returns one deletion intent.
func (r *RetentionArbiter) IntentOf(intentID string) (Intent, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	intent, ok := r.intents[intentID]
	if !ok {
		return Intent{}, false
	}
	return *intent, true
}

// IntentsOf lists the pending deletion intents of one object in sequence
// order.
func (r *RetentionArbiter) IntentsOf(objectID string) []Intent {
	r.mu.Lock()
	defer r.mu.Unlock()
	object := r.objects[objectID]
	if object == nil {
		return []Intent{}
	}
	intents := make([]Intent, 0, len(object.queue))
	for _, intentID := range object.queue {
		if intent := r.intents[intentID]; intent != nil {
			intents = append(intents, *intent)
		}
	}
	return intents
}

// PendingIntents reports how many deletion intents are filed or granted.
func (r *RetentionArbiter) PendingIntents() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.pendingTotal
}

// HeadIntent returns the oldest pending deletion intent of one object.
func (r *RetentionArbiter) HeadIntent(objectID string) (Intent, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	object := r.objects[objectID]
	if object == nil || len(object.queue) == 0 {
		return Intent{}, false
	}
	intent := r.intents[object.queue[0]]
	if intent == nil {
		return Intent{}, false
	}
	return *intent, true
}

// Tick advances the arbiter clock and expires every retention guard whose
// deadline is at or before the new clock. It returns the number of guards that
// changed from armed to expired during this call.
func (r *RetentionArbiter) Tick(now int64) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if now < r.clock {
		return 0, r.rejectLocked(ErrClockBackward)
	}
	r.clock = now

	expired := 0
	for _, state := range r.versions {
		guard := state.guard
		if guard == nil || !guard.Armed || guard.Until > now {
			continue
		}
		guard.Armed = false
		guard.Expired = true
		r.armedTotal--
		r.stats.Expired++
		expired++
	}
	return expired, nil
}

func (r *RetentionArbiter) removeQueueIDLocked(objectID, intentID string) {
	object := r.objects[objectID]
	if object == nil {
		return
	}
	for index, queuedID := range object.queue {
		if queuedID != intentID {
			continue
		}
		object.queue = append(object.queue[:index], object.queue[index+1:]...)
		return
	}
}
