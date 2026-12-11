package task

// ArmRetention establishes the first retention generation of one version. The
// deadline must lie in the future and inside MaxRetentionSeconds.
func (r *RetentionArbiter) ArmRetention(objectID, versionID string, until int64) (Guard, error) {
	return Guard{}, errNotImplemented
}

// AdvanceRetention moves the retention deadline of one version strictly
// forward and advances its generation.
func (r *RetentionArbiter) AdvanceRetention(objectID, versionID string, until int64) (Guard, error) {
	return Guard{}, errNotImplemented
}

// DropRetention removes the retention guard of one version. A pending deletion
// intent blocks the drop.
func (r *RetentionArbiter) DropRetention(objectID, versionID string) (Guard, error) {
	return Guard{}, errNotImplemented
}

// GuardOf returns the retention guard of one version, including an expired
// guard that still has to be seen by the next arbitration.
func (r *RetentionArbiter) GuardOf(objectID, versionID string) (Guard, bool) {
	return Guard{}, false
}

// GuardsOf lists the retention guards of every version of one object.
func (r *RetentionArbiter) GuardsOf(objectID string) []Guard {
	return nil
}

// RetentionGeneration reports the current retention generation of one version.
func (r *RetentionArbiter) RetentionGeneration(objectID, versionID string) uint64 {
	return 0
}

// CanDelete reports whether a version may currently receive a delete marker.
func (r *RetentionArbiter) CanDelete(objectID, versionID string) bool {
	return false
}

// ArmedCount reports how many retention guards are still armed.
func (r *RetentionArbiter) ArmedCount() int {
	return 0
}
