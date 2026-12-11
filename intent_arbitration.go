package task

// FileIntent files one deletion request for a version. The request receives the
// next arbitration sequence and cannot mature before its grace window closes.
func (r *RetentionArbiter) FileIntent(objectID, versionID, requester string) (Intent, error) {
	return Intent{}, errNotImplemented
}

// Arbitrate grants one filed deletion intent after its grace window. Only the
// oldest pending intent of an object may be granted.
func (r *RetentionArbiter) Arbitrate(intentID string) (Intent, error) {
	return Intent{}, errNotImplemented
}

// CommitIntent writes the delete marker once the retention guard of the version
// has expired and the intent was granted.
func (r *RetentionArbiter) CommitIntent(intentID string) (Intent, error) {
	return Intent{}, errNotImplemented
}

// DismissIntent closes one filed or granted intent without deleting the
// version and releases its pending slot.
func (r *RetentionArbiter) DismissIntent(intentID, reason string) (Intent, error) {
	return Intent{}, errNotImplemented
}

// IntentOf returns one deletion intent.
func (r *RetentionArbiter) IntentOf(intentID string) (Intent, bool) {
	return Intent{}, false
}

// IntentsOf lists the pending deletion intents of one object in sequence
// order.
func (r *RetentionArbiter) IntentsOf(objectID string) []Intent {
	return nil
}

// PendingIntents reports how many deletion intents are filed or granted.
func (r *RetentionArbiter) PendingIntents() int {
	return 0
}

// HeadIntent returns the oldest pending deletion intent of one object.
func (r *RetentionArbiter) HeadIntent(objectID string) (Intent, bool) {
	return Intent{}, false
}

// Tick advances the arbiter clock and expires every retention guard whose
// deadline is at or before the new clock. It returns the number of guards that
// expired.
func (r *RetentionArbiter) Tick(now int64) (int, error) {
	return 0, errNotImplemented
}

// ExportTimeline exports versions, retention generations, intents and counters
// as an opaque byte string.
func (r *RetentionArbiter) ExportTimeline() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadTimeline replaces the whole arbiter state with an exported timeline
// after validating it completely. A malformed payload leaves the state
// untouched.
func (r *RetentionArbiter) LoadTimeline(data []byte) error {
	return errNotImplemented
}
