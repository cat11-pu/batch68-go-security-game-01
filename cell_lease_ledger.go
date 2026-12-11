package task

import (
	"encoding/json"
	"fmt"
)

const decalLedgerVersion = 1

// SlotUsage reports the leased slots and the free slots of one surface.
func (b *DecalBoard) SlotUsage(surface string) (int, int) {
	b.mu.Lock()
	defer b.mu.Unlock()

	row, exists := b.surfaces[surface]
	if !exists {
		return 0, 0
	}
	used := 0
	for _, lease := range row.slots {
		if lease != nil {
			used++
		}
	}
	return used, row.view.Slots - used
}

// CellsInUse reports the cell credit held by every live decal.
func (b *DecalBoard) CellsInUse() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cellsUsedLocked()
}

// CellsFree reports the cell credit still available on the board.
func (b *DecalBoard) CellsFree() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.limits.MaxCells - b.cellsUsedLocked()
}

// FreezeBoard serializes the board state for later loading.
func (b *DecalBoard) FreezeBoard() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	ledger := boardLedger{
		Version: decalLedgerVersion,
		Limits:  b.limits,
		Tick:    b.tick,
	}
	ledger.Counters = b.counters
	ledger.Counters.Live = 0
	ledger.Counters.CellsUsed = 0

	for _, surfaceID := range sortedSurfaceIDs(b.surfaces) {
		row := b.surfaces[surfaceID]
		ledger.Surfaces = append(ledger.Surfaces, row.view)
		ledger.Counters.Live += len(row.decals)
		ledger.Counters.CellsUsed += row.view.Cells

		for _, name := range sortedDecalNames(row) {
			ledger.Decals = append(ledger.Decals, row.decals[name].view)
		}
	}

	data, err := json.Marshal(ledger)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadBoard, err)
	}
	return data, nil
}

// ThawBoard replaces the whole board state with a ledger atomically.
func (b *DecalBoard) ThawBoard(data []byte) error {
	ledger, rows, err := decodeBoardLedger(data)
	if err != nil {
		return err
	}

	live := 0
	cellsUsed := 0
	for _, row := range rows {
		live += len(row.decals)
		cellsUsed += row.view.Cells
	}

	b.mu.Lock()
	b.limits = ledger.Limits
	b.tick = ledger.Tick
	b.surfaces = rows
	b.counters = ledger.Counters
	b.counters.Live = live
	b.counters.CellsUsed = cellsUsed
	b.mu.Unlock()
	return nil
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

func decodeBoardLedger(data []byte) (boardLedger, map[string]*surfaceRow, error) {
	var ledger boardLedger
	if len(data) == 0 {
		return ledger, nil, fmt.Errorf("%w: empty ledger", ErrBadBoard)
	}
	if err := json.Unmarshal(data, &ledger); err != nil {
		return ledger, nil, fmt.Errorf("%w: %v", ErrBadBoard, err)
	}
	if ledger.Version != decalLedgerVersion {
		return ledger, nil, fmt.Errorf("%w: unsupported version %d", ErrBadBoard, ledger.Version)
	}
	if !validBoardLimits(ledger.Limits) {
		return ledger, nil, fmt.Errorf("%w: invalid limits", ErrBadBoard)
	}
	if len(ledger.Surfaces) > ledger.Limits.MaxSurfaces {
		return ledger, nil, fmt.Errorf("%w: too many surfaces", ErrBadBoard)
	}

	rows := make(map[string]*surfaceRow, len(ledger.Surfaces))
	for _, surface := range ledger.Surfaces {
		if surface.ID == "" || surface.Slots <= 0 || surface.Slots > ledger.Limits.MaxSlots {
			return ledger, nil, fmt.Errorf("%w: invalid surface %q", ErrBadBoard, surface.ID)
		}
		if _, exists := rows[surface.ID]; exists {
			return ledger, nil, fmt.Errorf("%w: duplicate surface %q", ErrBadBoard, surface.ID)
		}
		rows[surface.ID] = &surfaceRow{
			view: SurfaceView{
				ID:    surface.ID,
				Slots: surface.Slots,
			},
			decals: make(map[string]*decalRecord),
			slots:  make([]*decalRecord, surface.Slots),
		}
	}

	totalCells := 0
	for _, decal := range ledger.Decals {
		row := rows[decal.Surface]
		if row == nil {
			return ledger, nil, fmt.Errorf("%w: decal references missing surface %q", ErrBadBoard, decal.Surface)
		}
		if decal.Decal == "" || decal.Cells <= 0 {
			return ledger, nil, fmt.Errorf("%w: invalid decal identity or cells", ErrBadBoard)
		}
		if _, exists := row.decals[decal.Decal]; exists {
			return ledger, nil, fmt.Errorf("%w: duplicate decal %q", ErrBadBoard, decal.Decal)
		}
		if decal.QueuedTick > ledger.Tick ||
			decal.Expires < decal.QueuedTick ||
			decal.Expires < ledger.Tick {
			return ledger, nil, fmt.Errorf("%w: invalid decal timeline", ErrBadBoard)
		}
		if decal.Slot < -1 || decal.Slot >= row.view.Slots {
			return ledger, nil, fmt.Errorf("%w: decal slot outside surface", ErrBadBoard)
		}

		switch decal.State {
		case DecalQueued:
			if decal.Slot != -1 {
				return ledger, nil, fmt.Errorf("%w: queued decal has a slot", ErrBadBoard)
			}
		case DecalBound, DecalProjected:
			if decal.Slot < 0 {
				return ledger, nil, fmt.Errorf("%w: bound decal has no slot", ErrBadBoard)
			}
		default:
			return ledger, nil, fmt.Errorf("%w: invalid decal state %q", ErrBadBoard, decal.State)
		}

		record := &decalRecord{view: decal}
		row.decals[decal.Decal] = record
		row.view.Live++
		row.view.Cells += decal.Cells
		totalCells += decal.Cells

		if decal.Slot >= 0 {
			if row.slots[decal.Slot] != nil {
				return ledger, nil, fmt.Errorf("%w: slot %d leased twice", ErrBadBoard, decal.Slot)
			}
			row.slots[decal.Slot] = record
		}
	}

	if totalCells > ledger.Limits.MaxCells {
		return ledger, nil, fmt.Errorf("%w: cell budget exceeded", ErrBadBoard)
	}
	for _, surface := range ledger.Surfaces {
		row := rows[surface.ID]
		if surface.Live != row.view.Live || surface.Cells != row.view.Cells {
			return ledger, nil, fmt.Errorf("%w: surface ledger mismatch for %q", ErrBadBoard, surface.ID)
		}
		if row.view.Live > ledger.Limits.MaxPending {
			return ledger, nil, fmt.Errorf("%w: pending limit exceeded", ErrBadBoard)
		}
	}

	return ledger, rows, nil
}
