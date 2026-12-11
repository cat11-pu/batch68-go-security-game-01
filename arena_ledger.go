package task

// PinSegment pins one segment so compaction cannot drop it.
func (a *MeshIndexArena) PinSegment(generation uint64) (SegmentView, error) {
	return SegmentView{}, errNotImplemented
}

// UnpinSegment unpins one segment.
func (a *MeshIndexArena) UnpinSegment(generation uint64) (SegmentView, error) {
	return SegmentView{}, errNotImplemented
}

// Compact drops every retired unpinned segment.
func (a *MeshIndexArena) Compact() (int, error) {
	return 0, errNotImplemented
}

// ExportArena exports the segments, spans, budgets and counters.
func (a *MeshIndexArena) ExportArena() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadArena replaces the whole arena state with a ledger.
func (a *MeshIndexArena) LoadArena(data []byte) error {
	return errNotImplemented
}

// arenaLedger is the serialized form written by ExportArena.
type arenaLedger struct {
	Limits   ArenaLimits
	NextGen  uint64
	Active   uint64
	Open     uint64
	Segments []SegmentView
	Spans    []SpanView
	Spent    int64
	Stats    ArenaStats
}
