package task

// QueueUpdate enqueues one link state update for one full neighbor.
func (d *FloodWindowTable) QueueUpdate(neighborID, lsaKey string, seq int64, now int64) (FloodSlot, error) {
	return FloodSlot{}, errNotImplemented
}

// SendWindow moves up to budget queued updates into the in-flight window.
func (d *FloodWindowTable) SendWindow(now int64, budget int) ([]FloodSlot, error) {
	return nil, errNotImplemented
}

// Acknowledge acknowledges one in-flight update for one neighbor.
func (d *FloodWindowTable) Acknowledge(neighborID, lsaKey string, seq int64) (FloodSlot, error) {
	return FloodSlot{}, errNotImplemented
}

// PendingAcks reports how many updates of one neighbor wait for
// acknowledgement.
func (d *FloodWindowTable) PendingAcks(neighborID string) int {
	return 0
}

// SlotOf returns one flood slot by advertisement key.
func (d *FloodWindowTable) SlotOf(lsaKey string) (FloodSlot, bool) {
	return FloodSlot{}, false
}

// Retransmit resends in-flight updates older than the retransmit interval.
func (d *FloodWindowTable) Retransmit(now int64, budget int) ([]FloodSlot, error) {
	return nil, errNotImplemented
}

// Expire takes down neighbors whose dead interval passed and drops their
// updates.
func (d *FloodWindowTable) Expire(now int64) ([]NeighborView, error) {
	return nil, errNotImplemented
}
