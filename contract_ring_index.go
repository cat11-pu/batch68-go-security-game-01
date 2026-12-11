package task

import "fmt"

// SubmitContract records one contract revision in the slot's revision ring
// after validating capacity, tag uniqueness and the slot's compatibility mode.
// A retained revision starts staged and never serves before Promote.
func (g *CompatGate) SubmitContract(topic string, revision int, fields []Field) (view ContractView, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	defer func() {
		if err != nil {
			g.stats.Rejected++
		}
	}()

	if !validGateLimits(g.cfg) {
		return ContractView{}, fmt.Errorf("%w: gate limits are invalid", ErrInvalidArgument)
	}
	slot, ok := g.slots[topic]
	if !ok {
		return ContractView{}, ErrSlotMissing
	}
	if slot.frozen {
		return ContractView{}, ErrSlotFrozen
	}
	if revision <= 0 {
		return ContractView{}, fmt.Errorf("%w: revision must be positive", ErrInvalidArgument)
	}
	if _, exists := slot.contracts[revision]; exists {
		return ContractView{}, ErrRevisionExists
	}

	records, err := normalizeFields(g.names, fields, g.cfg.MaxFields)
	if err != nil {
		return ContractView{}, err
	}
	if len(slot.order) >= g.cfg.MaxContractsPerSlot {
		return ContractView{}, ErrRingFull
	}

	var serving *contractEntry
	if slot.serving != 0 {
		serving = slot.contracts[slot.serving]
	}
	report := evaluateAdmission(slot.mode, topic, revision, serving, records)
	g.stats.Compares += int64(report.Compared)
	if !report.Admitted {
		return ContractView{}, fmt.Errorf("%w: %s revision %d violates %s mode", ErrModeViolation, topic, revision, slot.mode)
	}

	contract := &contractEntry{
		revision: revision,
		state:    ContractStaged,
		fields:   records,
	}
	slot.contracts[revision] = contract
	slot.order = append(slot.order, revision)
	g.stats.Admitted++
	return contract.view(topic), nil
}

// CheckAdmission compares a candidate field set with the serving revision of
// one slot. The revision number labels the report only; nothing is stored, and
// Compared never exceeds the configured tag budget.
func (g *CompatGate) CheckAdmission(topic string, revision int, fields []Field) (AdmissionReport, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validGateLimits(g.cfg) {
		return AdmissionReport{}, fmt.Errorf("%w: gate limits are invalid", ErrInvalidArgument)
	}
	slot, ok := g.slots[topic]
	if !ok {
		return AdmissionReport{Topic: topic, Revision: revision}, ErrSlotMissing
	}
	records, err := normalizeFields(nil, fields, g.cfg.MaxFields)
	if err != nil {
		return AdmissionReport{Topic: topic, Revision: revision}, err
	}

	var serving *contractEntry
	if slot.serving != 0 {
		serving = slot.contracts[slot.serving]
	}
	report := evaluateAdmission(slot.mode, topic, revision, serving, records)
	g.stats.Compares += int64(report.Compared)
	if !report.Admitted {
		return report, fmt.Errorf("%w: %s revision %d violates %s mode", ErrModeViolation, topic, revision, slot.mode)
	}
	return report, nil
}

// Promote moves one retained revision into the serving position of its slot
// and pushes the previous serving revision into draining.
func (g *CompatGate) Promote(topic string, revision int) (ContractView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	slot, ok := g.slots[topic]
	if !ok {
		return ContractView{}, ErrSlotMissing
	}
	if slot.frozen {
		return ContractView{}, ErrSlotFrozen
	}
	contract, ok := slot.contracts[revision]
	if !ok {
		return ContractView{}, ErrRevisionMissing
	}

	switch contract.state {
	case ContractServing:
		slot.serving = revision
		return contract.view(topic), nil
	case ContractDraining:
		return ContractView{}, fmt.Errorf("%w: draining revision %d cannot be promoted", ErrInvalidArgument, revision)
	case ContractStaged:
	default:
		return ContractView{}, fmt.Errorf("%w: revision %d is in state %q", ErrInvalidArgument, revision, contract.state)
	}

	if slot.serving != 0 {
		previous := slot.contracts[slot.serving]
		if previous != nil && previous.state == ContractServing {
			previous.state = ContractDraining
			slot.draining++
		}
	}

	contract.state = ContractServing
	slot.serving = revision
	return contract.view(topic), nil
}

// Drain moves one serving revision into draining without promoting a
// replacement, so in-flight readers can still resolve it.
func (g *CompatGate) Drain(topic string, revision int) (ContractView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	slot, ok := g.slots[topic]
	if !ok {
		return ContractView{}, ErrSlotMissing
	}
	if slot.frozen {
		return ContractView{}, ErrSlotFrozen
	}
	contract, ok := slot.contracts[revision]
	if !ok {
		return ContractView{}, ErrRevisionMissing
	}
	if slot.serving != revision || contract.state != ContractServing {
		return ContractView{}, fmt.Errorf("%w: revision %d", ErrNotServing, revision)
	}

	contract.state = ContractDraining
	slot.serving = 0
	slot.draining++
	return contract.view(topic), nil
}

// EvictOldest removes the oldest retained revision that is not serving. A
// serving oldest revision is rejected and stays in the ring.
func (g *CompatGate) EvictOldest(topic string) (ContractView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	slot, ok := g.slots[topic]
	if !ok {
		return ContractView{}, ErrSlotMissing
	}
	if slot.frozen {
		return ContractView{}, ErrSlotFrozen
	}
	if len(slot.order) == 0 {
		return ContractView{}, ErrRevisionMissing
	}

	oldestRevision := slot.order[0]
	oldest := slot.contracts[oldestRevision]
	if oldest == nil {
		removeContractLocked(slot, oldestRevision)
		return ContractView{}, ErrRevisionMissing
	}
	if oldest.state == ContractServing {
		return ContractView{}, ErrNotServing
	}

	view := oldest.view(topic)
	view.State = ContractEvicted
	removeContractLocked(slot, oldestRevision)
	g.stats.Evictions++
	return view, nil
}

// ContractAt reports the public view of one retained revision.
func (g *CompatGate) ContractAt(topic string, revision int) (ContractView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	slot, ok := g.slots[topic]
	if !ok {
		return ContractView{}, false
	}
	contract, ok := slot.contracts[revision]
	if !ok {
		return ContractView{}, false
	}
	return contract.view(topic), true
}

// Contracts lists every retained revision of one slot in ring order, oldest
// first.
func (g *CompatGate) Contracts(topic string) []ContractView {
	g.mu.Lock()
	defer g.mu.Unlock()
	slot, ok := g.slots[topic]
	if !ok {
		return nil
	}
	views := make([]ContractView, 0, len(slot.order))
	for _, revision := range slot.order {
		if contract, ok := slot.contracts[revision]; ok {
			views = append(views, contract.view(topic))
		}
	}
	return views
}

// ServingRevision reports the revision currently serving one slot, or zero
// when the slot serves nothing.
func (g *CompatGate) ServingRevision(topic string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	slot, ok := g.slots[topic]
	if !ok {
		return 0
	}
	return slot.serving
}

// IsAdmitted reports whether one retained revision passed the mode check of
// its slot.
func (g *CompatGate) IsAdmitted(topic string, revision int) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	slot, ok := g.slots[topic]
	if !ok {
		return false
	}
	_, ok = slot.contracts[revision]
	return ok
}

// Retained reports how many revisions the ring of one slot still holds.
func (g *CompatGate) Retained(topic string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	slot, ok := g.slots[topic]
	if !ok {
		return 0
	}
	return len(slot.contracts)
}

func removeContractLocked(slot *slotEntry, revision int) {
	for i, orderedRevision := range slot.order {
		if orderedRevision != revision {
			continue
		}
		slot.order = append(slot.order[:i], slot.order[i+1:]...)
		break
	}
	if contract := slot.contracts[revision]; contract != nil && contract.state == ContractDraining && slot.draining > 0 {
		slot.draining--
	}
	delete(slot.contracts, revision)
}
