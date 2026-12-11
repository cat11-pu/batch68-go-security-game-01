package task

// FieldTags reports the wire tags of one retained revision in ascending order.
func (g *CompatGate) FieldTags(topic string, revision int) ([]int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	slot, ok := g.slots[topic]
	if !ok {
		return nil, ErrSlotMissing
	}
	contract, ok := slot.contracts[revision]
	if !ok {
		return nil, ErrRevisionMissing
	}
	tags := make([]int, len(contract.fields))
	for i, field := range contract.fields {
		tags[i] = field.tag
	}
	return tags, nil
}

// TagCount reports how many wire tags one retained revision carries.
func (g *CompatGate) TagCount(topic string, revision int) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	slot, ok := g.slots[topic]
	if !ok {
		return 0
	}
	contract, ok := slot.contracts[revision]
	if !ok {
		return 0
	}
	return len(contract.fields)
}

// Fingerprint reports the stable field fingerprint of one retained revision.
func (g *CompatGate) Fingerprint(topic string, revision int) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	slot, ok := g.slots[topic]
	if !ok {
		return ""
	}
	contract, ok := slot.contracts[revision]
	if !ok {
		return ""
	}
	return fingerprintFields(contract.fields)
}

// PendingDrains reports how many revisions of one slot are still draining.
func (g *CompatGate) PendingDrains(topic string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	slot, ok := g.slots[topic]
	if !ok {
		return 0
	}
	return slot.draining
}

// Sealed reports whether one contract slot is frozen.
func (g *CompatGate) Sealed(topic string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	slot, ok := g.slots[topic]
	if !ok {
		return false
	}
	return slot.frozen
}

// AdmissionBudget reports how many field tag comparisons one admission may
// inspect under the current bounds.
func (g *CompatGate) AdmissionBudget() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg.MaxTagCompares
}

// CompareCount reports how many field tag comparisons the gate performed.
func (g *CompatGate) CompareCount() int64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats.Compares
}
