package task

// Stats reports the counters of the scheduler.
func (s *SliceSpliceScheduler) Stats() SpliceStats {
	return SpliceStats{}
}

// Scans reports how many slice records the last commit inspected.
func (s *SliceSpliceScheduler) Scans() int64 {
	return 0
}

// ExportLedger exports the slices, windows, budgets and counters.
func (s *SliceSpliceScheduler) ExportLedger() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadLedger replaces the whole scheduler state with a ledger.
func (s *SliceSpliceScheduler) LoadLedger(data []byte) error {
	return errNotImplemented
}

// spliceLedger is the serialized form written by ExportLedger.
type spliceLedger struct {
	Limits StretchConfig
	Seq    uint64
	Slices []SliceView
	Spent  int64
	Stats  SpliceStats
}
