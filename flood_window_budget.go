package task

// AdvanceEpoch moves the flood epoch strictly forward and drops every queued
// or in-flight update of the previous epoch.
func (d *FloodWindowTable) AdvanceEpoch() (uint64, error) {
	return 0, errNotImplemented
}

// Stats reports the counters of the flood window table.
func (d *FloodWindowTable) Stats() FloodStats {
	return FloodStats{}
}

// ValidateAdjacency checks that every flood slot belongs to an existing
// neighbor and that the acknowledgement ledger agrees with the in-flight
// window.
func (d *FloodWindowTable) ValidateAdjacency() error {
	return errNotImplemented
}

// ExportAdjacency exports neighbors, slots, the epoch and counters as an
// opaque archive.
func (d *FloodWindowTable) ExportAdjacency() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadAdjacency replaces the whole table state with an archive.
func (d *FloodWindowTable) LoadAdjacency(data []byte) error {
	return errNotImplemented
}
