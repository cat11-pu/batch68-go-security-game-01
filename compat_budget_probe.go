package task

// FieldTags reports the wire tags of one retained revision in ascending order.
func (g *CompatGate) FieldTags(topic string, revision int) ([]int, error) {
	return nil, errNotImplemented
}

// TagCount reports how many wire tags one retained revision carries.
func (g *CompatGate) TagCount(topic string, revision int) int {
	return 0
}

// Fingerprint reports the stable field fingerprint of one retained revision.
func (g *CompatGate) Fingerprint(topic string, revision int) string {
	return ""
}

// PendingDrains reports how many revisions of one slot are still draining.
func (g *CompatGate) PendingDrains(topic string) int {
	return 0
}

// Sealed reports whether one contract slot is frozen.
func (g *CompatGate) Sealed(topic string) bool {
	return false
}

// AdmissionBudget reports how many field tag comparisons one admission may
// inspect under the current bounds.
func (g *CompatGate) AdmissionBudget() int {
	return 0
}

// CompareCount reports how many field tag comparisons the gate performed.
func (g *CompatGate) CompareCount() int64 {
	return 0
}
