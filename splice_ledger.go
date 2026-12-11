package task

import (
	"bytes"
	"encoding/json"
	"sort"
)

// sortStrings orders ids in place; the helper keeps ListSlices free of a
// direct sort import in the schedule file.
func sortStrings(values []string) {
	sort.Strings(values)
}

// Stats reports the counters of the scheduler.
func (s *SliceSpliceScheduler) Stats() SpliceStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats
}

// Scans reports how many slice records the last commit inspected.
func (s *SliceSpliceScheduler) Scans() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.scans
}

// ledgerSlice is the persisted form of one slice, including the armed splice
// and its window margin that the public view cannot carry.
type ledgerSlice struct {
	View    SliceView
	Pending SpliceView
	Budget  int64
}

// spliceLedger is the serialized form written by ExportLedger.
type spliceLedger struct {
	Limits StretchConfig
	Seq    uint64
	Slices []ledgerSlice
	Spent  int64
	Stats  SpliceStats
}

// ExportLedger exports the slices, windows, budgets, pending splices and
// counters so another scheduler can resume from the same books.
func (s *SliceSpliceScheduler) ExportLedger() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make([]string, 0, len(s.slices))
	for id := range s.slices {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	record := spliceLedger{
		Limits: s.limits,
		Seq:    s.seq,
		Slices: make([]ledgerSlice, 0, len(ids)),
		Spent:  s.spent,
		Stats:  s.stats,
	}
	for _, id := range ids {
		entry := s.slices[id]
		record.Slices = append(record.Slices, ledgerSlice{
			View:    entry.view,
			Pending: entry.pending,
			Budget:  entry.budget,
		})
	}
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	if err := encoder.Encode(record); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

// LoadLedger replaces the whole scheduler state with a ledger. The payload is
// decoded and fully validated before any live state is touched, so a malformed
// ledger leaves the existing scheduler untouched.
func (s *SliceSpliceScheduler) LoadLedger(data []byte) error {
	var record spliceLedger
	if err := json.Unmarshal(data, &record); err != nil {
		return ErrBadLedger
	}
	if err := validateLedger(record); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	slices := make(map[string]*spliceEntry, len(record.Slices))
	for _, stored := range record.Slices {
		slices[stored.View.SliceID] = &spliceEntry{
			view:    stored.View,
			pending: stored.Pending,
			budget:  stored.Budget,
		}
	}
	s.limits = record.Limits
	s.seq = record.Seq
	s.slices = slices
	s.spent = record.Spent
	s.stats = record.Stats
	s.scans = 0
	return nil
}

// validateLedger checks every field a ledger carries. It is deliberately
// strict so a restored scheduler always works from one consistent set of
// span, ratio, window margin, seam generation and budget books.
func validateLedger(record spliceLedger) error {
	if !validStretchConfig(record.Limits) {
		return ErrBadLedger
	}
	if record.Seq == 0 {
		return ErrBadLedger
	}
	if record.Spent < 0 || record.Spent > record.Limits.StretchBudget {
		return ErrBadLedger
	}
	if record.Stats.Slices < 0 || record.Stats.Registers < 0 || record.Stats.Drops < 0 ||
		record.Stats.Stretches < 0 || record.Stats.Windows < 0 || record.Stats.Schedules < 0 ||
		record.Stats.Advances < 0 || record.Stats.Commits < 0 || record.Stats.Aborts < 0 ||
		record.Stats.BudgetSpent < 0 || record.Stats.Rejected < 0 || record.Stats.Scans < 0 {
		return ErrBadLedger
	}
	if record.Stats.Slices != len(record.Slices) {
		return ErrBadLedger
	}
	if len(record.Slices) > record.Limits.MaxSlices {
		return ErrBadLedger
	}
	seen := make(map[string]struct{}, len(record.Slices))
	var spent int64
	for _, stored := range record.Slices {
		view := stored.View
		if view.SliceID == "" {
			return ErrBadLedger
		}
		if _, dup := seen[view.SliceID]; dup {
			return ErrBadLedger
		}
		seen[view.SliceID] = struct{}{}
		if view.Generation == 0 || view.Generation >= record.Seq {
			return ErrBadLedger
		}
		if view.SourceStart < 0 || view.SourceEnd <= view.SourceStart ||
			view.SourceEnd-view.SourceStart > record.Limits.MaxSourceFrames {
			return ErrBadLedger
		}
		if view.StretchPermille < record.Limits.MinStretchPermille ||
			view.StretchPermille > record.Limits.MaxStretchPermille {
			return ErrBadLedger
		}
		if view.OverlapFrames < 0 || view.OverlapFrames > record.Limits.MaxOverlapFrames ||
			view.OverlapFrames > view.SourceEnd-view.SourceStart {
			return ErrBadLedger
		}
		if view.WindowOpen != (view.OverlapFrames > 0) {
			return ErrBadLedger
		}
		if view.SeamGeneration > view.Generation {
			return ErrBadLedger
		}
		if stored.Budget < 0 {
			return ErrBadLedger
		}
		pending := stored.Pending
		if pending.Armed {
			if !view.WindowOpen || pending.SliceID != view.SliceID ||
				pending.SeamGeneration != view.SeamGeneration+1 ||
				pending.From < view.SourceStart || pending.From >= view.SourceEnd ||
				pending.To <= pending.From || pending.StretchedFrames < 0 ||
				stored.Budget <= 0 {
				return ErrBadLedger
			}
			wantCost := spliceCost(view.OverlapFrames, view.StretchPermille)
			if int64(pending.StretchedFrames) > wantCost || stored.Budget != wantCost {
				return ErrBadLedger
			}
			spent += stored.Budget
		} else {
			empty := SpliceView{}
			if pending != empty || stored.Budget != 0 {
				return ErrBadLedger
			}
		}
	}
	if spent != record.Spent || record.Stats.BudgetSpent != record.Spent {
		return ErrBadLedger
	}
	return nil
}
