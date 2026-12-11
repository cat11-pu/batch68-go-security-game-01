package task

// CatchUpReport describes one bounded catch-up over the change log.
type CatchUpReport struct {
	Applied  int
	Skipped  int
	Indexed  int
	Position uint64
	Window   int
}

// RewindReport describes one rollback and replay to a checkpoint.
type RewindReport struct {
	Rewound  int
	Replayed int
	Position uint64
}

// CatchUp applies the next bounded window of change records to the index.
func (x *IndexTailer) CatchUp(records int) (CatchUpReport, error) {
	return CatchUpReport{}, errNotImplemented
}

// Checkpoint captures the current position and generation of the tailer.
func (x *IndexTailer) Checkpoint() (TailerCheckpoint, error) {
	return TailerCheckpoint{}, errNotImplemented
}

// Rewind rolls the index back to one checkpoint and replays the log prefix.
func (x *IndexTailer) Rewind(checkpoint TailerCheckpoint) (RewindReport, error) {
	return RewindReport{}, errNotImplemented
}

// RepairDivergence rebuilds one key from the applied log prefix.
func (x *IndexTailer) RepairDivergence(key string) (IndexRecord, error) {
	return IndexRecord{}, errNotImplemented
}
