package task

import (
	"bytes"
	"encoding/json"
	"sort"
)

// Stats reports the counters of the board.
func (b *FoldBoard) Stats() FoldStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stats
}

// Compares reports how many tap records the last render compared.
func (b *FoldBoard) Compares() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lastCompares
}

// foldLedger is the serialized form sealed inside the opaque ledger envelope.
type foldLedger struct {
	Limits  MatrixLimits
	Seq     uint64
	Presets []presetLedger
	Stats   FoldStats
}

// presetLedger is the serialized state of one preset.
type presetLedger struct {
	View      PresetView
	Taps      []TapView
	Trims     map[int]int
	Clamps    map[int]int
	Inherited []TapView
}

// marshalFoldLedger encodes the payload the ledger envelope carries.
func marshalFoldLedger(ledger foldLedger) ([]byte, error) {
	return json.Marshal(ledger)
}

// ExportLedger exports the presets, taps, trims, clamps and counters as an
// opaque byte string. The encoding is not part of the API contract.
func (b *FoldBoard) ExportLedger() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	ledger := foldLedger{
		Limits:  b.limits,
		Seq:     b.seq,
		Presets: make([]presetLedger, 0, len(b.presets)),
		Stats:   b.stats,
	}
	ids := make([]string, 0, len(b.presets))
	for id := range b.presets {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		entry := b.presets[id]
		record := presetLedger{
			View:      entry.snapshotView(),
			Trims:     copyIntMap(entry.trims),
			Clamps:    copyIntMap(entry.clamps),
			Taps:      make([]TapView, 0, len(entry.order)),
			Inherited: make([]TapView, 0, len(entry.inherited)),
		}
		for _, key := range entry.order {
			record.Taps = append(record.Taps, *entry.taps[key])
		}
		for _, key := range entry.order {
			if entry.inherited[key] {
				record.Inherited = append(record.Inherited, *entry.taps[key])
			}
		}
		ledger.Presets = append(ledger.Presets, record)
	}
	return marshalFoldLedger(ledger)
}

// LoadLedger replaces the whole board state with a ledger after validating the
// complete payload. A malformed payload leaves the board untouched.
func (b *FoldBoard) LoadLedger(data []byte) error {
	if len(data) == 0 {
		return ErrBadLedger
	}
	var ledger foldLedger
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&ledger); err != nil {
		return ErrBadLedger
	}
	if decoder.More() {
		return ErrBadLedger
	}

	presets, seq, stats, err := buildBoardFromLedger(ledger)
	if err != nil {
		return err
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.limits = ledger.Limits
	b.presets = presets
	b.seq = seq
	b.stats = stats
	b.lastCompares = 0
	return nil
}

// buildBoardFromLedger validates every record before constructing the new
// preset map so a rejected payload never partially mutates the board.
func buildBoardFromLedger(ledger foldLedger) (map[string]*presetEntry, uint64, FoldStats, error) {
	if !validLimits(ledger.Limits) {
		return nil, 0, FoldStats{}, ErrBadLedger
	}
	if len(ledger.Presets) > ledger.Limits.MaxPresets {
		return nil, 0, FoldStats{}, ErrBadLedger
	}
	presets := make(map[string]*presetEntry, len(ledger.Presets))
	var stageCount int64
	for _, record := range ledger.Presets {
		entry, err := buildPresetEntry(ledger.Limits, record)
		if err != nil {
			return nil, 0, FoldStats{}, err
		}
		if _, exists := presets[record.View.PresetID]; exists {
			return nil, 0, FoldStats{}, ErrBadLedger
		}
		presets[record.View.PresetID] = entry
		stageCount += int64(len(record.Taps))
	}
	stats := ledger.Stats
	stats.Presets = len(presets)
	if stats.Stages < stageCount {
		stats.Stages = stageCount
	}
	return presets, ledger.Seq, stats, nil
}

// buildPresetEntry reconstructs one preset and cross-checks the public view
// against the tap ledger so no stale trim or generation can ride along.
func buildPresetEntry(limits MatrixLimits, record presetLedger) (*presetEntry, error) {
	view := record.View
	if view.PresetID == "" ||
		view.SourceChannels <= 0 || view.TargetChannels <= 0 ||
		view.SourceChannels > limits.MaxChannels ||
		view.TargetChannels > limits.MaxChannels ||
		view.Generation == 0 ||
		view.MasterGainPPM < 0 {
		return nil, ErrBadLedger
	}
	if len(record.Taps) > limits.MaxTaps {
		return nil, ErrBadLedger
	}

	entry := &presetEntry{
		view:      view,
		taps:      make(map[[2]int]*TapView, len(record.Taps)),
		order:     make([][2]int, 0, len(record.Taps)),
		trims:     make(map[int]int, len(record.Trims)),
		clamps:    make(map[int]int, len(record.Clamps)),
		inherited: make(map[[2]int]bool),
	}
	inheritedKeys := make(map[[2]int]bool, len(record.Inherited))
	for _, tap := range record.Inherited {
		inheritedKeys[tapKey(tap.SourceChannel, tap.TargetChannel)] = true
	}

	for _, tap := range record.Taps {
		if tap.PresetID != view.PresetID {
			return nil, ErrBadLedger
		}
		if tap.SourceChannel < 0 || tap.SourceChannel >= view.SourceChannels ||
			tap.TargetChannel < 0 || tap.TargetChannel >= view.TargetChannels {
			return nil, ErrBadLedger
		}
		if tap.Generation == 0 || tap.Generation > view.Generation {
			return nil, ErrBadLedger
		}
		key := tapKey(tap.SourceChannel, tap.TargetChannel)
		if _, exists := entry.taps[key]; exists {
			return nil, ErrBadLedger
		}
		tapCopy := tap
		tapCopy.Inherited = inheritedKeys[key]
		if tap.Inherited != tapCopy.Inherited {
			return nil, ErrBadLedger
		}
		entry.taps[key] = &tapCopy
		entry.order = append(entry.order, key)
		if tapCopy.Inherited {
			entry.inherited[key] = true
			if tapCopy.Generation >= view.Generation {
				return nil, ErrBadLedger
			}
		} else if tapCopy.Generation != view.Generation {
			return nil, ErrBadLedger
		}
	}
	if len(inheritedKeys) != len(entry.inherited) {
		return nil, ErrBadLedger
	}

	for target, clamp := range record.Clamps {
		if target < 0 || target >= view.TargetChannels || clamp < 0 {
			return nil, ErrBadLedger
		}
		entry.clamps[target] = clamp
	}
	for target, trim := range record.Trims {
		if target < 0 || target >= view.TargetChannels {
			return nil, ErrBadLedger
		}
		entry.trims[target] = trim
	}

	rebuilt := entry.snapshotView()
	if rebuilt.Taps != view.Taps ||
		rebuilt.Inherited != view.Inherited ||
		rebuilt.TrimTargets != view.TrimTargets ||
		rebuilt.Sealed != view.Sealed ||
		rebuilt.Generation != view.Generation ||
		rebuilt.MasterGainPPM != view.MasterGainPPM ||
		rebuilt.SourceChannels != view.SourceChannels ||
		rebuilt.TargetChannels != view.TargetChannels {
		return nil, ErrBadLedger
	}
	return entry, nil
}

func copyIntMap(source map[int]int) map[int]int {
	if len(source) == 0 {
		return map[int]int{}
	}
	target := make(map[int]int, len(source))
	for key, value := range source {
		target[key] = value
	}
	return target
}
