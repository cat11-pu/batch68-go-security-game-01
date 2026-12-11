package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch69-go-game-dynamic-resolution-scale"
)

func TestProposeRejectsDisarmedCamera(t *testing.T) {
	l := impl.NewResolutionLadder(testLadderLimits())
	openTestCamera(t, l, "main", 1920, 1080)
	if _, err := l.SetBudget("main", 16667); err != nil {
		t.Fatalf("SetBudget: %v", err)
	}
	addTestTier(t, l, "main", 750000)
	if _, err := l.Propose("main", 25000); !errors.Is(err, impl.ErrCameraDisarmed) {
		t.Fatalf("Propose on a disarmed camera = %v, want ErrCameraDisarmed", err)
	}
	armTestCamera(t, l, "main")
	if _, err := l.DisarmCamera("main"); err != nil {
		t.Fatalf("DisarmCamera: %v", err)
	}
	if _, err := l.Propose("main", 25000); !errors.Is(err, impl.ErrCameraDisarmed) {
		t.Fatalf("Propose after disarm = %v, want ErrCameraDisarmed", err)
	}
	if stats := l.Stats(); stats.Proposals != 0 || stats.Arms != 1 || stats.Disarms != 1 {
		t.Fatalf("Stats() = %+v, want one arm and one disarm without proposals", stats)
	}
}

func TestSettleRejectsStaleProposal(t *testing.T) {
	l := impl.NewResolutionLadder(testLadderLimits())
	openTestCamera(t, l, "main", 1920, 1080)
	if _, err := l.SetBudget("main", 16667); err != nil {
		t.Fatalf("SetBudget: %v", err)
	}
	addTestTier(t, l, "main", 750000)
	armTestCamera(t, l, "main")
	first, err := l.Propose("main", 25000)
	if err != nil {
		t.Fatalf("first Propose: %v", err)
	}
	second, err := l.Propose("main", 25000)
	if err != nil {
		t.Fatalf("second Propose: %v", err)
	}
	if first.Ticket != 1 || second.Ticket != 2 {
		t.Fatalf("proposal tickets = %d,%d, want 1,2", first.Ticket, second.Ticket)
	}
	if _, err := l.Settle("main", 1, 1); !errors.Is(err, impl.ErrStaleProposal) {
		t.Fatalf("Settle with the replaced ticket = %v, want ErrStaleProposal", err)
	}
	if _, err := l.Settle("main", 2, 1); err != nil {
		t.Fatalf("Settle with the current ticket: %v", err)
	}
	stored, ok := l.CameraInfo("main")
	if !ok || stored.ScalePPM != 750000 || stored.Frame != 1 {
		t.Fatalf("CameraInfo = %+v/%v, want the second proposal settled at frame 1", stored, ok)
	}
	if stats := l.Stats(); stats.Settles != 1 {
		t.Fatalf("Stats() = %+v, want one settle", stats)
	}
}

func TestSettleEnforcesDwellBudget(t *testing.T) {
	l := impl.NewResolutionLadder(testLadderLimits())
	openTestCamera(t, l, "main", 1920, 1080)
	if _, err := l.SetBudget("main", 16667); err != nil {
		t.Fatalf("SetBudget: %v", err)
	}
	addTestTier(t, l, "main", 750000)
	addTestTier(t, l, "main", 500000)
	if _, err := l.SetDwell("main", 5); err != nil {
		t.Fatalf("SetDwell: %v", err)
	}
	armTestCamera(t, l, "main")
	if _, err := l.Propose("main", 25000); err != nil {
		t.Fatalf("first Propose: %v", err)
	}
	if _, err := l.Settle("main", 1, 4); err != nil {
		t.Fatalf("first Settle: %v", err)
	}
	proposal, err := l.Propose("main", 25000)
	if err != nil {
		t.Fatalf("second Propose: %v", err)
	}
	if proposal.ToPPM != 500000 {
		t.Fatalf("second Propose = %+v, want the next lower tier 500000", proposal)
	}
	if _, err := l.Settle("main", proposal.Ticket, 6); !errors.Is(err, impl.ErrDwellPending) {
		t.Fatalf("Settle before the dwell budget = %v, want ErrDwellPending", err)
	}
	if view, ok := l.CameraInfo("main"); !ok || view.ScalePPM != 750000 {
		t.Fatalf("CameraInfo = %+v/%v, want the first scale preserved", view, ok)
	}
	settled, err := l.Settle("main", proposal.Ticket, 9)
	if err != nil {
		t.Fatalf("Settle after the dwell budget: %v", err)
	}
	if settled.ScalePPM != 500000 || settled.Frame != 9 || settled.Width != 960 || settled.Height != 540 {
		t.Fatalf("Settle = %+v, want 960x540 settled at frame 9", settled)
	}
	if stats := l.Stats(); stats.Settles != 2 {
		t.Fatalf("Stats() = %+v, want two settles", stats)
	}
}

func TestResetClearsPendingProposal(t *testing.T) {
	l := impl.NewResolutionLadder(testLadderLimits())
	openTestCamera(t, l, "main", 1920, 1080)
	if _, err := l.SetBudget("main", 16667); err != nil {
		t.Fatalf("SetBudget: %v", err)
	}
	addTestTier(t, l, "main", 750000)
	armTestCamera(t, l, "main")
	if _, err := l.Propose("main", 25000); err != nil {
		t.Fatalf("Propose: %v", err)
	}
	reset, err := l.Reset("main")
	if err != nil {
		t.Fatalf("Reset: %v", err)
	}
	if reset.Generation != 2 || reset.ScalePPM != 1000000 || reset.Width != 1920 || reset.Height != 1080 {
		t.Fatalf("Reset = %+v, want the native tier at generation 2", reset)
	}
	if _, err := l.Settle("main", 1, 1); !errors.Is(err, impl.ErrStaleProposal) {
		t.Fatalf("Settle with the reset ticket = %v, want ErrStaleProposal", err)
	}
	if stats := l.Stats(); stats.Resets != 1 || stats.Settles != 0 {
		t.Fatalf("Stats() = %+v, want one reset without settles", stats)
	}
}

func TestFreezeStateRoundTrip(t *testing.T) {
	l := impl.NewResolutionLadder(testLadderLimits())
	openTestCamera(t, l, "main", 1920, 1080)
	if _, err := l.SetBudget("main", 12000); err != nil {
		t.Fatalf("SetBudget: %v", err)
	}
	if _, err := l.SetDwell("main", 4); err != nil {
		t.Fatalf("SetDwell: %v", err)
	}
	addTestTier(t, l, "main", 500000)
	addTestTier(t, l, "main", 750000)
	armTestCamera(t, l, "main")
	if _, err := l.Propose("main", 25000); err != nil {
		t.Fatalf("first Propose: %v", err)
	}
	if _, err := l.Settle("main", 1, 4); err != nil {
		t.Fatalf("first Settle: %v", err)
	}
	if _, err := l.Propose("main", 25000); err != nil {
		t.Fatalf("second Propose: %v", err)
	}
	data, err := l.FreezeState()
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	thawed := impl.NewResolutionLadder(testLadderLimits())
	if err := thawed.ThawState(data); err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	view, ok := thawed.CameraInfo("main")
	if !ok || view.ScalePPM != 750000 || view.Width != 1440 || view.Height != 810 {
		t.Fatalf("CameraInfo after thaw = %+v/%v, want the settled 1440x810 tier", view, ok)
	}
	if view.Armed != true || view.Tiers != 2 || view.DwellFrames != 4 || view.Frame != 4 || view.Generation != 1 {
		t.Fatalf("CameraInfo after thaw = %+v, want arm, tiers, dwell and frame restored", view)
	}
	if budget, ok := thawed.Budget("main"); !ok || budget != 12000 {
		t.Fatalf("Budget after thaw = %d/%v, want 12000", budget, ok)
	}
	if dwell, ok := thawed.Dwell("main"); !ok || dwell != 4 {
		t.Fatalf("Dwell after thaw = %d/%v, want 4", dwell, ok)
	}
	settled, err := thawed.Settle("main", 2, 8)
	if err != nil {
		t.Fatalf("Settle after thaw: %v", err)
	}
	if settled.ScalePPM != 500000 || settled.Width != 960 || settled.Height != 540 {
		t.Fatalf("Settle after thaw = %+v, want the pending 500000 tier applied", settled)
	}
}

func TestThawStateRejectsBadPayload(t *testing.T) {
	l := impl.NewResolutionLadder(testLadderLimits())
	openTestCamera(t, l, "main", 1920, 1080)
	addTestTier(t, l, "main", 750000)
	data, err := l.FreezeState()
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	bad := [][]byte{nil, {}, []byte("{"), data[:len(data)/2]}
	for i, payload := range bad {
		if err := l.ThawState(payload); !errors.Is(err, impl.ErrBadState) {
			t.Fatalf("ThawState(payload %d) = %v, want ErrBadState", i, err)
		}
		view, ok := l.CameraInfo("main")
		if !ok || view.ScalePPM != 1000000 || view.Tiers != 1 {
			t.Fatalf("CameraInfo after rejected payload %d = %+v/%v, want the untouched camera", i, view, ok)
		}
	}
}

func TestConcurrentCamerasProposeIndependently(t *testing.T) {
	limits := testLadderLimits()
	limits.MaxCameras = 8
	l := impl.NewResolutionLadder(limits)
	ids := []string{"c1", "c2", "c3", "c4"}
	for _, id := range ids {
		openTestCamera(t, l, id, 1920, 1080)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(ids))
	for i, id := range ids {
		wg.Add(1)
		go func(index int, camera string) {
			defer wg.Done()
			if _, err := l.SetBudget(camera, 16667); err != nil {
				errs[index] = err
				return
			}
			if _, err := l.AddTier(camera, 750000); err != nil {
				errs[index] = err
				return
			}
			if _, err := l.ArmCamera(camera); err != nil {
				errs[index] = err
				return
			}
			if _, err := l.Propose(camera, 25000); err != nil {
				errs[index] = err
				return
			}
			_, errs[index] = l.Settle(camera, 1, uint64(index+1))
		}(i, id)
	}
	wg.Wait()
	for i, id := range ids {
		if errs[i] != nil {
			t.Fatalf("camera %q failed: %v", id, errs[i])
		}
		view, ok := l.CameraInfo(id)
		if !ok || view.ScalePPM != 750000 || view.Frame != uint64(i+1) {
			t.Fatalf("CameraInfo(%q) = %+v/%v, want the settled tier and frame", id, view, ok)
		}
	}
	if stats := l.Stats(); stats.Cameras != 4 || stats.Settles != 4 {
		t.Fatalf("Stats() = %+v, want four cameras and four settles", stats)
	}
}
