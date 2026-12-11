package task

// RolledBackTxns reports how many transactions reached the rolled-back state.
func (m *MetadataJournal) RolledBackTxns() int {
	return 0
}

// EntryCount reports how many journal entries the journal tracks.
func (m *MetadataJournal) EntryCount() int {
	return 0
}

// BatchOf returns one replay batch.
func (m *MetadataJournal) BatchOf(batchID string) (ReplayBatch, bool) {
	return ReplayBatch{}, false
}

// AdvanceEpoch moves the metadata epoch strictly forward and returns the new
// value.
func (m *MetadataJournal) AdvanceEpoch(next uint64) (uint64, error) {
	return 0, errNotImplemented
}

// Checkpoint archives every durable entry up to throughSeq and returns the new
// checkpoint position.
func (m *MetadataJournal) Checkpoint(throughSeq uint64) (uint64, error) {
	return 0, errNotImplemented
}

// ReplayFrom applies a bounded batch of durable entries after afterSeq.
func (m *MetadataJournal) ReplayFrom(afterSeq uint64, limit int) (ReplayBatch, error) {
	return ReplayBatch{}, errNotImplemented
}

// ValidateJournal checks that every committed transaction agrees with its
// durable entries, the checkpoint and the durable values.
func (m *MetadataJournal) ValidateJournal() error {
	return errNotImplemented
}
