package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch69-go-game-loop-crossfade-seam"
)

func armTestSplice(t *testing.T, s *impl.SliceSpliceScheduler, id string, at int) impl.SpliceView {
	t.Helper()
	if _, err := s.SetStretch(id, 2000); err != nil {
		t.Fatalf("SetStretch(%q): %v", id, err)
	}
	if _, err := s.OpenWindow(id, 1000); err != nil {
		t.Fatalf("OpenWindow(%q): %v", id, err)
	}
	view, err := s.ScheduleSplice(id, at)
	if err != nil {
		t.Fatalf("ScheduleSplice(%q,%d): %v", id, at, err)
	}
	return view
}

func TestScheduleSpliceConsumesStretchBudget(t *testing.T) {
	s := impl.NewSliceSpliceScheduler(testStretchConfig())
	registerTestSlice(t, s, "vox", 1000, 9000)
	view := armTestSplice(t, s, "vox", 2000)
	if view.SliceID != "vox" || view.From != 2000 || view.To != 4000 {
		t.Fatalf("ScheduleSplice = %+v, want a splice from 2000 to 4000", view)
	}
	if view.StretchedFrames != 2000 || !view.Armed || view.SeamGeneration != 1 {
		t.Fatalf("ScheduleSplice = %+v, want 2000 stretched frames armed at seam 1", view)
	}
	if left := s.BudgetLeft(); left != 46000 {
		t.Fatalf("BudgetLeft() = %d, want 46000", left)
	}
	if stats := s.Stats(); stats.Schedules != 1 || stats.BudgetSpent != 2000 {
		t.Fatalf("Stats() = %+v, want one schedule spending 2000", stats)
	}
	if state, ok := s.SpliceState("vox"); !ok || state != view {
		t.Fatalf("SpliceState = %+v/%v, want the armed splice", state, ok)
	}
}

func TestAdvanceSpliceThenCommitAdvancesGeneration(t *testing.T) {
	s := impl.NewSliceSpliceScheduler(testStretchConfig())
	registerTestSlice(t, s, "vox", 1000, 9000)
	armTestSplice(t, s, "vox", 2000)
	advanced, err := s.AdvanceStretch("vox", 500)
	if err != nil {
		t.Fatalf("AdvanceStretch: %v", err)
	}
	if advanced.From != 2500 || advanced.To != 4000 || advanced.StretchedFrames != 1500 || !advanced.Armed {
		t.Fatalf("AdvanceStretch = %+v, want 1500 frames left from 2500", advanced)
	}
	if _, err := s.AdvanceStretch("vox", 2000); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("over advance error = %v, want ErrInvalidArgument", err)
	}
	committed, err := s.CommitSplice("vox")
	if err != nil {
		t.Fatalf("CommitSplice: %v", err)
	}
	if committed.Generation != 3 || committed.SeamGeneration != 1 {
		t.Fatalf("CommitSplice = %+v, want generation 3 at seam 1", committed)
	}
	if committed.WindowOpen || committed.OverlapFrames != 0 {
		t.Fatalf("CommitSplice = %+v, want the window closed", committed)
	}
	if _, err := s.CommitSplice("vox"); !errors.Is(err, impl.ErrSpliceNotArmed) {
		t.Fatalf("second CommitSplice error = %v, want ErrSpliceNotArmed", err)
	}
	if stats := s.Stats(); stats.Advances != 1 || stats.Commits != 1 {
		t.Fatalf("Stats() = %+v, want one advance and one commit", stats)
	}
}

func TestScheduleSpliceRejectsOutsideSpanAndClosedWindow(t *testing.T) {
	s := impl.NewSliceSpliceScheduler(testStretchConfig())
	registerTestSlice(t, s, "vox", 1000, 9000)
	if _, err := s.ScheduleSplice("vox", 3000); !errors.Is(err, impl.ErrSpliceNotArmed) {
		t.Fatalf("ScheduleSplice with a closed window error = %v, want ErrSpliceNotArmed", err)
	}
	if _, err := s.SetStretch("vox", 1500); err != nil {
		t.Fatalf("SetStretch: %v", err)
	}
	if _, err := s.OpenWindow("vox", 800); err != nil {
		t.Fatalf("OpenWindow: %v", err)
	}
	if _, err := s.ScheduleSplice("vox", 0); !errors.Is(err, impl.ErrSpliceOutsideSpan) {
		t.Fatalf("ScheduleSplice before the span error = %v, want ErrSpliceOutsideSpan", err)
	}
	if _, err := s.ScheduleSplice("vox", 9000); !errors.Is(err, impl.ErrSpliceOutsideSpan) {
		t.Fatalf("ScheduleSplice at the span end error = %v, want ErrSpliceOutsideSpan", err)
	}
	if stats := s.Stats(); stats.Schedules != 0 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want no schedules and three rejections", stats)
	}
}

func TestAbortSpliceKeepsWindowAndSeamGeneration(t *testing.T) {
	s := impl.NewSliceSpliceScheduler(testStretchConfig())
	registerTestSlice(t, s, "vox", 1000, 9000)
	armTestSplice(t, s, "vox", 2000)
	view, err := s.AbortSplice("vox")
	if err != nil {
		t.Fatalf("AbortSplice: %v", err)
	}
	if view.SeamGeneration != 0 || !view.WindowOpen || view.OverlapFrames != 1000 {
		t.Fatalf("AbortSplice = %+v, want the window kept at seam 0", view)
	}
	if state, ok := s.SpliceState("vox"); ok || state.Armed {
		t.Fatalf("SpliceState = %+v/%v, want no armed splice", state, ok)
	}
	if _, err := s.CommitSplice("vox"); !errors.Is(err, impl.ErrSpliceNotArmed) {
		t.Fatalf("CommitSplice after abort error = %v, want ErrSpliceNotArmed", err)
	}
	if stats := s.Stats(); stats.Aborts != 1 || stats.Commits != 0 {
		t.Fatalf("Stats() = %+v, want one abort and no commit", stats)
	}
}

func TestStretchBudgetExhaustionRejectsSchedule(t *testing.T) {
	cfg := testStretchConfig()
	cfg.StretchBudget = 1500
	s := impl.NewSliceSpliceScheduler(cfg)
	registerTestSlice(t, s, "vox", 0, 8000)
	if _, err := s.SetStretch("vox", 2000); err != nil {
		t.Fatalf("SetStretch: %v", err)
	}
	if _, err := s.OpenWindow("vox", 1000); err != nil {
		t.Fatalf("OpenWindow: %v", err)
	}
	if _, err := s.ScheduleSplice("vox", 1000); !errors.Is(err, impl.ErrStretchBudget) {
		t.Fatalf("ScheduleSplice beyond the budget error = %v, want ErrStretchBudget", err)
	}
	if left := s.BudgetLeft(); left != 1500 {
		t.Fatalf("BudgetLeft() = %d, want the untouched 1500", left)
	}
	if _, err := s.OpenWindow("vox", 500); err != nil {
		t.Fatalf("OpenWindow: %v", err)
	}
	if _, err := s.ScheduleSplice("vox", 1000); err != nil {
		t.Fatalf("ScheduleSplice within the budget: %v", err)
	}
	if left := s.BudgetLeft(); left != 500 {
		t.Fatalf("BudgetLeft() = %d, want 500", left)
	}
	if _, err := s.AbortSplice("vox"); err != nil {
		t.Fatalf("AbortSplice: %v", err)
	}
	if _, err := s.ScheduleSplice("vox", 1000); !errors.Is(err, impl.ErrStretchBudget) {
		t.Fatalf("second ScheduleSplice beyond the budget error = %v, want ErrStretchBudget", err)
	}
}

func TestSliceCapAndWindowCapKeepState(t *testing.T) {
	cfg := testStretchConfig()
	cfg.MaxSlices = 2
	s := impl.NewSliceSpliceScheduler(cfg)
	registerTestSlice(t, s, "a", 0, 1000)
	registerTestSlice(t, s, "b", 2000, 3000)
	if _, err := s.RegisterSlice("c", 4000, 5000); !errors.Is(err, impl.ErrSliceCap) {
		t.Fatalf("RegisterSlice at the cap error = %v, want ErrSliceCap", err)
	}
	if _, err := s.OpenWindow("a", 4001); !errors.Is(err, impl.ErrWindowTooLong) {
		t.Fatalf("OpenWindow beyond the cap error = %v, want ErrWindowTooLong", err)
	}
	after, ok := s.SliceInfo("a")
	if !ok || after.WindowOpen || after.OverlapFrames != 0 {
		t.Fatalf("SliceInfo = %+v/%v, want the rejected window to leave no trace", after, ok)
	}
	if stats := s.Stats(); stats.Slices != 2 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want two slices and two rejections", stats)
	}
}

func TestExportLedgerAndLoadLedgerResumeState(t *testing.T) {
	s := impl.NewSliceSpliceScheduler(testStretchConfig())
	registerTestSlice(t, s, "vox", 1000, 9000)
	armTestSplice(t, s, "vox", 2000)
	if _, err := s.AdvanceStretch("vox", 200); err != nil {
		t.Fatalf("AdvanceStretch: %v", err)
	}
	data, err := s.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportLedger returned an empty ledger")
	}
	restored := impl.NewSliceSpliceScheduler(testStretchConfig())
	if err := restored.LoadLedger(data); err != nil {
		t.Fatalf("LoadLedger: %v", err)
	}
	state, ok := restored.SpliceState("vox")
	if !ok || !state.Armed || state.From != 2200 || state.To != 4000 || state.StretchedFrames != 1800 {
		t.Fatalf("SpliceState after load = %+v/%v, want the armed splice resumed at 2200", state, ok)
	}
	if left := restored.BudgetLeft(); left != 46000 {
		t.Fatalf("BudgetLeft() = %d, want 46000", left)
	}
	view, ok := restored.SliceInfo("vox")
	if !ok || !view.WindowOpen || view.OverlapFrames != 1000 || view.StretchPermille != 2000 {
		t.Fatalf("SliceInfo after load = %+v/%v, want the open stretched window", view, ok)
	}
	if err := restored.LoadLedger([]byte("{")); !errors.Is(err, impl.ErrBadLedger) {
		t.Fatalf("LoadLedger on a bad payload error = %v, want ErrBadLedger", err)
	}
}

func TestConcurrentDifferentSlicesKeepIndependentSeams(t *testing.T) {
	s := impl.NewSliceSpliceScheduler(testStretchConfig())
	ids := []string{"alpha", "beta", "gamma", "delta"}
	var wg sync.WaitGroup
	errs := make(chan error, len(ids))
	for _, id := range ids {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if _, err := s.RegisterSlice(id, 0, 4000); err != nil {
				errs <- err
				return
			}
			if _, err := s.SetStretch(id, 1200); err != nil {
				errs <- err
				return
			}
			if _, err := s.OpenWindow(id, 600); err != nil {
				errs <- err
				return
			}
			if _, err := s.ScheduleSplice(id, 100); err != nil {
				errs <- err
				return
			}
			if _, err := s.CommitSplice(id); err != nil {
				errs <- err
				return
			}
		}(id)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent splice: %v", err)
	}
	list := s.ListSlices()
	if len(list) != len(ids) {
		t.Fatalf("ListSlices() = %+v, want %d slices", list, len(ids))
	}
	for _, view := range list {
		if view.Generation != 3 || view.SeamGeneration != 1 {
			t.Fatalf("slice %q = %+v, want generation 3 at seam 1", view.SliceID, view)
		}
	}
	if stats := s.Stats(); stats.Commits != int64(len(ids)) || stats.Slices != len(ids) {
		t.Fatalf("Stats() = %+v, want %d committed slices", stats, len(ids))
	}
}
