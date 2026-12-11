package task

// SubmitContract records one contract revision in the slot's revision ring
// after validating capacity, tag uniqueness and the slot's compatibility mode.
// A retained revision starts staged and never serves before Promote.
func (g *CompatGate) SubmitContract(topic string, revision int, fields []Field) (ContractView, error) {
	return ContractView{}, errNotImplemented
}

// CheckAdmission compares a candidate field set with the serving revision of
// one slot. The revision number labels the report only; nothing is stored, and
// Compared never exceeds the configured tag budget.
func (g *CompatGate) CheckAdmission(topic string, revision int, fields []Field) (AdmissionReport, error) {
	return AdmissionReport{}, errNotImplemented
}

// Promote moves one retained revision into the serving position of its slot and
// pushes the previous serving revision into draining.
func (g *CompatGate) Promote(topic string, revision int) (ContractView, error) {
	return ContractView{}, errNotImplemented
}

// Drain moves one serving revision into draining without promoting a
// replacement, so in-flight readers can still resolve it.
func (g *CompatGate) Drain(topic string, revision int) (ContractView, error) {
	return ContractView{}, errNotImplemented
}

// EvictOldest removes the oldest retained revision that is not serving. A
// serving oldest revision is rejected and stays in the ring.
func (g *CompatGate) EvictOldest(topic string) (ContractView, error) {
	return ContractView{}, errNotImplemented
}

// ContractAt reports the public view of one retained revision.
func (g *CompatGate) ContractAt(topic string, revision int) (ContractView, bool) {
	return ContractView{}, false
}

// Contracts lists every retained revision of one slot in ring order, oldest
// first.
func (g *CompatGate) Contracts(topic string) []ContractView {
	return nil
}

// ServingRevision reports the revision currently serving one slot, or zero
// when the slot serves nothing.
func (g *CompatGate) ServingRevision(topic string) int {
	return 0
}

// IsAdmitted reports whether one retained revision passed the mode check of its
// slot.
func (g *CompatGate) IsAdmitted(topic string, revision int) bool {
	return false
}

// Retained reports how many revisions the ring of one slot still holds.
func (g *CompatGate) Retained(topic string) int {
	return 0
}
