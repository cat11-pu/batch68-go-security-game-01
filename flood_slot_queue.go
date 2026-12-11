package task

import "fmt"

// QueueUpdate enqueues one link state update for one full neighbor.
func (d *FloodWindowTable) QueueUpdate(neighborID, lsaKey string, seq int64, now int64) (FloodSlot, error) {
	if lsaKey == "" {
		return FloodSlot{}, ErrInvalidArgument
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	entry, ok := d.neighbors[neighborID]
	if !ok {
		return FloodSlot{}, ErrNeighborNotFound
	}
	if entry.view.State != NeighborLoading && entry.view.State != NeighborFull {
		return FloodSlot{}, ErrNoAdjacency
	}
	if old, ok := d.slots[lsaKey]; ok {
		if old.State == SlotQueued || old.State == SlotInFlight {
			d.stats.Rejected++
			return FloodSlot{}, ErrSlotExists
		}
		d.trackSlotState(old.State, "")
		delete(d.slots, lsaKey)
		d.stats.Slots--
	}
	if d.stats.Queued+d.stats.InFlight >= d.cfg.MaxSlots {
		d.stats.Rejected++
		return FloodSlot{}, ErrSlotCap
	}
	if entry.pending >= d.cfg.MaxAcks {
		d.stats.Rejected++
		return FloodSlot{}, ErrAckCap
	}
	d.seq++
	slot := &FloodSlot{
		SlotID:      fmt.Sprintf("slot-%d", d.seq),
		NeighborID:  neighborID,
		Seq:         seq,
		InterfaceID: entry.view.InterfaceID,
		State:       SlotQueued,
		Epoch:       d.epoch,
	}
	d.slots[lsaKey] = slot
	d.order = append(d.order, lsaKey)
	entry.pending++
	d.stats.Slots++
	d.stats.Queued++
	return *slot, nil
}

// SendWindow moves up to budget queued updates into the in-flight window.
func (d *FloodWindowTable) SendWindow(now int64, budget int) ([]FloodSlot, error) {
	if budget < 1 || budget > d.cfg.MaxWindow {
		return nil, ErrInvalidArgument
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	sent := make([]FloodSlot, 0, budget)
	compares := 0
	for len(sent) < budget && d.head < len(d.order) && compares < d.cfg.MaxComparePerSend {
		key := d.order[d.head]
		d.head++
		compares++
		slot, ok := d.slots[key]
		if !ok || slot.State != SlotQueued || slot.Epoch != d.epoch {
			continue
		}
		slot.State = SlotInFlight
		slot.SentAt = now
		slot.Attempts++
		if entry, ok := d.neighbors[slot.NeighborID]; ok {
			entry.acks[key] = true
		}
		d.trackSlotState(SlotQueued, SlotInFlight)
		d.stats.Sent++
		sent = append(sent, *slot)
	}
	d.stats.Compares += int64(compares)
	d.compactOrder()
	return sent, nil
}

// compactOrder drops the consumed prefix of the dispatch queue once it
// dominates the backing array. Callers must hold the mutex.
func (d *FloodWindowTable) compactOrder() {
	if d.head == 0 {
		return
	}
	if d.head >= len(d.order) {
		d.order = d.order[:0]
		d.head = 0
		return
	}
	if d.head >= 1024 && d.head*2 >= len(d.order) {
		d.order = append(d.order[:0], d.order[d.head:]...)
		d.head = 0
	}
}

// Acknowledge acknowledges one in-flight update for one neighbor.
func (d *FloodWindowTable) Acknowledge(neighborID, lsaKey string, seq int64) (FloodSlot, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	entry, ok := d.neighbors[neighborID]
	if !ok {
		return FloodSlot{}, ErrNeighborNotFound
	}
	slot, ok := d.slots[lsaKey]
	if !ok || slot.NeighborID != neighborID {
		return FloodSlot{}, ErrSlotNotFound
	}
	if slot.Epoch != d.epoch {
		d.stats.Rejected++
		return FloodSlot{}, ErrStaleEpoch
	}
	if seq < slot.Seq {
		d.stats.Rejected++
		return FloodSlot{}, ErrStaleSequence
	}
	if slot.State != SlotInFlight {
		return FloodSlot{}, ErrSlotNotInFlight
	}
	slot.State = SlotAcked
	delete(entry.acks, lsaKey)
	entry.pending--
	d.trackSlotState(SlotInFlight, SlotAcked)
	return *slot, nil
}

// PendingAcks reports how many updates of one neighbor wait for
// acknowledgement.
func (d *FloodWindowTable) PendingAcks(neighborID string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	entry, ok := d.neighbors[neighborID]
	if !ok {
		return 0
	}
	return len(entry.acks)
}

// SlotOf returns one flood slot by advertisement key.
func (d *FloodWindowTable) SlotOf(lsaKey string) (FloodSlot, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	slot, ok := d.slots[lsaKey]
	if !ok {
		return FloodSlot{}, false
	}
	return *slot, true
}

// Retransmit resends in-flight updates older than the retransmit interval.
func (d *FloodWindowTable) Retransmit(now int64, budget int) ([]FloodSlot, error) {
	if budget < 1 || budget > d.cfg.MaxWindow {
		return nil, ErrInvalidArgument
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	resent := make([]FloodSlot, 0, budget)
	for _, slot := range d.slots {
		if len(resent) >= budget {
			break
		}
		if slot.State != SlotInFlight || slot.Epoch != d.epoch {
			continue
		}
		if now-slot.SentAt < d.cfg.RetransmitInterval {
			continue
		}
		slot.SentAt = now
		slot.Attempts++
		d.stats.Retransmits++
		resent = append(resent, *slot)
	}
	return resent, nil
}

// Expire takes down neighbors whose dead interval passed and drops their
// updates.
func (d *FloodWindowTable) Expire(now int64) ([]NeighborView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var expired []NeighborView
	down := make(map[string]bool)
	for _, entry := range d.neighbors {
		if entry.view.State == NeighborDown {
			continue
		}
		if now-entry.view.LastSeen < d.cfg.DeadInterval {
			continue
		}
		d.trackNeighborState(entry.view.State, NeighborDown)
		entry.view.State = NeighborDown
		d.stats.Expired++
		down[entry.view.NeighborID] = true
		expired = append(expired, entry.view)
	}
	for _, slot := range d.slots {
		if !down[slot.NeighborID] {
			continue
		}
		if slot.State == SlotQueued || slot.State == SlotInFlight {
			d.trackSlotState(slot.State, SlotDropped)
			slot.State = SlotDropped
		}
	}
	for id := range down {
		entry := d.neighbors[id]
		entry.acks = make(map[string]bool)
		entry.pending = 0
	}
	return expired, nil
}
