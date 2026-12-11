package task

// SlotUsage reports the leased slots and the free slots of one surface.
func (b *DecalBoard) SlotUsage(surface string) (int, int) {
	return 0, 0
}

// CellsInUse reports the cell credit held by every live decal.
func (b *DecalBoard) CellsInUse() int {
	return 0
}

// CellsFree reports the cell credit still available on the board.
func (b *DecalBoard) CellsFree() int {
	return 0
}

// FreezeBoard serializes the board state for later loading.
func (b *DecalBoard) FreezeBoard() ([]byte, error) {
	return nil, errNotImplemented
}

// ThawBoard replaces the whole board state with a ledger atomically.
func (b *DecalBoard) ThawBoard(data []byte) error {
	return errNotImplemented
}

// boardLedger is the serialized form written by FreezeBoard.
type boardLedger struct {
	Version  int
	Limits   BoardLimits
	Tick     uint64
	Surfaces []SurfaceView
	Decals   []DecalView
	Counters BoardCounters
}
