package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch69-go-game-present-pacing-queue"
)

func TestSubmitFrameRejectsClosedWindow(t *testing.T) {
	c := impl.NewFrameCadence(testCadenceConfig())
	openTestLane(t, c, "display-a", 4)
	submitTestFrame(t, c, "display-a", 100, 16, 1000, 1)
	if _, err := c.AdvanceVsync("display-a", 16); err != nil {
		t.Fatalf("AdvanceVsync failed: %v", err)
	}
	if _, err := c.SubmitFrame("display-a", 200, 16, 2000, 1); !errors.Is(err, impl.ErrWindowClosed) {
		t.Fatalf("SubmitFrame into a closed window = %v, want ErrWindowClosed", err)
	}
	stored, ok := c.WindowAt("display-a", 0)
	if !ok || stored.Frame != 100 || stored.State != impl.WindowPresented {
		t.Fatalf("WindowAt = %+v/%v, want the presented frame 100 untouched", stored, ok)
	}
}

func TestSubmitFrameRejectsOccupiedSlot(t *testing.T) {
	c := impl.NewFrameCadence(testCadenceConfig())
	openTestLane(t, c, "display-a", 4)
	submitTestFrame(t, c, "display-a", 100, 16, 1000, 1)
	if _, err := c.SubmitFrame("display-a", 200, 16, 1500, 1); !errors.Is(err, impl.ErrSlotOccupied) {
		t.Fatalf("second SubmitFrame at one vsync = %v, want ErrSlotOccupied", err)
	}
	stored, ok := c.WindowAt("display-a", 0)
	if !ok || stored.Frame != 100 || stored.SubmittedAt != 1000 {
		t.Fatalf("WindowAt = %+v/%v, want the first submission intact", stored, ok)
	}
	if pending := c.PendingWindows("display-a"); pending != 1 {
		t.Fatalf("PendingWindows() = %d, want 1", pending)
	}
}

func TestRebindDisplayVoidsPendingWindows(t *testing.T) {
	c := impl.NewFrameCadence(testCadenceConfig())
	openTestLane(t, c, "display-a", 4)
	submitTestFrame(t, c, "display-a", 100, 16, 1000, 1)
	submitTestFrame(t, c, "display-a", 200, 32, 2000, 1)
	lane, err := c.RebindDisplay("display-a", 2, 4)
	if err != nil {
		t.Fatalf("RebindDisplay failed: %v", err)
	}
	if lane.Mode != 2 || lane.Slots != 4 || lane.Windows != 2 {
		t.Fatalf("RebindDisplay = %+v, want mode two with the two windows kept as history", lane)
	}
	if pending := c.PendingWindows("display-a"); pending != 0 {
		t.Fatalf("PendingWindows() = %d, want 0 after the rebind", pending)
	}
	for index := 0; index < 2; index++ {
		window, ok := c.WindowAt("display-a", index)
		if !ok || window.State != impl.WindowVoided {
			t.Fatalf("WindowAt(%d) = %+v/%v, want a voided window", index, window, ok)
		}
	}
	if _, err := c.SubmitFrame("display-a", 300, 48, 3000, 1); !errors.Is(err, impl.ErrModeStale) {
		t.Fatalf("SubmitFrame under the old mode = %v, want ErrModeStale", err)
	}
	if _, err := c.SubmitFrame("display-a", 300, 48, 3000, 2); err != nil {
		t.Fatalf("SubmitFrame under the new mode failed: %v", err)
	}
	if stats := c.Stats(); stats.Voids != 2 {
		t.Fatalf("Stats() = %+v, want two voided windows", stats)
	}
}

func TestLaneCapacityRejectsOpen(t *testing.T) {
	cfg := testCadenceConfig()
	cfg.MaxLanes = 2
	c := impl.NewFrameCadence(cfg)
	openTestLane(t, c, "display-a", 2)
	openTestLane(t, c, "display-b", 2)
	if _, err := c.OpenLane("display-c", 2); !errors.Is(err, impl.ErrLaneCap) {
		t.Fatalf("OpenLane over the lane cap = %v, want ErrLaneCap", err)
	}
	if list := c.ListLanes(); len(list) != 2 {
		t.Fatalf("ListLanes() = %+v, want two lanes", list)
	}
	if stats := c.Stats(); stats.Lanes != 2 {
		t.Fatalf("Stats() = %+v, want two lanes", stats)
	}
}

func TestWindowCapacityRejectsSubmit(t *testing.T) {
	cfg := testCadenceConfig()
	cfg.WindowsPerLane = 2
	c := impl.NewFrameCadence(cfg)
	openTestLane(t, c, "display-a", 2)
	submitTestFrame(t, c, "display-a", 100, 16, 1000, 1)
	submitTestFrame(t, c, "display-a", 200, 32, 2000, 1)
	if _, err := c.SubmitFrame("display-a", 300, 48, 3000, 1); !errors.Is(err, impl.ErrWindowCap) {
		t.Fatalf("SubmitFrame over the window cap = %v, want ErrWindowCap", err)
	}
	if pending := c.PendingWindows("display-a"); pending != 2 {
		t.Fatalf("PendingWindows() = %d, want 2", pending)
	}
	if _, ok := c.FrameSlot("display-a", 300); ok {
		t.Fatal("FrameSlot reports a frame that must have been rejected")
	}
}

func TestHoldBudgetRejectsExcess(t *testing.T) {
	cfg := testCadenceConfig()
	cfg.MaxHoldVsyncs = 2
	c := impl.NewFrameCadence(cfg)
	openTestLane(t, c, "display-a", 4)
	submitTestFrame(t, c, "display-a", 100, 16, 1000, 1)
	if _, err := c.HoldWindow("display-a", 0, 1); err != nil {
		t.Fatalf("first HoldWindow failed: %v", err)
	}
	if _, err := c.HoldWindow("display-a", 0, 1); err != nil {
		t.Fatalf("second HoldWindow failed: %v", err)
	}
	if _, err := c.HoldWindow("display-a", 0, 1); !errors.Is(err, impl.ErrHoldBudget) {
		t.Fatalf("third HoldWindow = %v, want ErrHoldBudget", err)
	}
	window, ok := c.WindowAt("display-a", 0)
	if !ok || window.TargetVsync != 18 || window.Holds != 2 {
		t.Fatalf("WindowAt = %+v/%v, want the two accepted holds intact", window, ok)
	}
	if _, err := c.SetHoldBudget("display-a", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("SetHoldBudget(0) = %v, want ErrInvalidArgument", err)
	}
	if _, err := c.SetHoldBudget("display-a", cfg.MaxHoldVsyncs+1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("SetHoldBudget above the bound = %v, want ErrInvalidArgument", err)
	}
}

func TestExportLedgerRestoresCadence(t *testing.T) {
	c := impl.NewFrameCadence(testCadenceConfig())
	openTestLane(t, c, "display-a", 4)
	submitTestFrame(t, c, "display-a", 100, 16, 1000, 1)
	if _, err := c.AdvanceVsync("display-a", 16); err != nil {
		t.Fatalf("AdvanceVsync failed: %v", err)
	}
	submitTestFrame(t, c, "display-a", 200, 32, 2000, 1)
	if _, err := c.SetHoldBudget("display-a", 2); err != nil {
		t.Fatalf("SetHoldBudget failed: %v", err)
	}
	data, err := c.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportLedger returned an empty payload")
	}
	target := impl.NewFrameCadence(impl.CadenceConfig{MaxLanes: 1, WindowsPerLane: 1, MaxHoldVsyncs: 1, MaxComparePerVsync: 8})
	if err := target.LoadLedger(data); err != nil {
		t.Fatalf("LoadLedger failed: %v", err)
	}
	if got := target.Limits(); got != testCadenceConfig() {
		t.Fatalf("Limits() after load = %+v, want %+v", got, testCadenceConfig())
	}
	lane, ok := target.LaneInfo("display-a")
	if !ok || lane.Mode != 1 || lane.Slots != 4 || lane.Vsync != 16 || lane.HoldBudget != 2 || lane.Windows != 2 {
		t.Fatalf("LaneInfo after load = %+v/%v, want the exported lane at vsync 16", lane, ok)
	}
	if pending := target.PendingWindows("display-a"); pending != 1 {
		t.Fatalf("PendingWindows() after load = %d, want 1", pending)
	}
	presented, ok := target.WindowAt("display-a", 0)
	if !ok || presented.Frame != 100 || presented.State != impl.WindowPresented || presented.PresentedAt != 16 {
		t.Fatalf("WindowAt(0) after load = %+v/%v, want frame 100 presented at vsync 16", presented, ok)
	}
	pendingWindow, ok := target.WindowAt("display-a", 1)
	if !ok || pendingWindow.Frame != 200 || pendingWindow.TargetVsync != 32 || pendingWindow.State != impl.WindowFilled {
		t.Fatalf("WindowAt(1) after load = %+v/%v, want frame 200 still filled", pendingWindow, ok)
	}
	if _, err := target.AdvanceVsync("display-a", 32); err != nil {
		t.Fatalf("AdvanceVsync after load failed: %v", err)
	}
	if stats := target.Stats(); stats.Presents != 2 || stats.Submits != 2 {
		t.Fatalf("Stats() after load = %+v, want two presents and two submits", stats)
	}
}

func TestLoadLedgerRejectsMalformedPayload(t *testing.T) {
	c := impl.NewFrameCadence(testCadenceConfig())
	openTestLane(t, c, "display-a", 4)
	submitTestFrame(t, c, "display-a", 100, 16, 1000, 1)
	data, err := c.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger failed: %v", err)
	}
	corrupt := append([]byte(nil), data...)
	corrupt[len(corrupt)/2] ^= 0xff
	target := impl.NewFrameCadence(testCadenceConfig())
	bad := [][]byte{
		nil,
		{},
		[]byte("not-a-cadence-ledger"),
		data[:len(data)/2],
		corrupt,
		append([]byte{0}, data...),
	}
	for i, payload := range bad {
		if err := target.LoadLedger(payload); !errors.Is(err, impl.ErrBadLedger) {
			t.Fatalf("LoadLedger(payload %d) = %v, want ErrBadLedger", i, err)
		}
		if list := target.ListLanes(); len(list) != 0 {
			t.Fatalf("rejected payload %d left lanes behind: %+v", i, list)
		}
		if stats := target.Stats(); stats.Lanes != 0 || stats.Submits != 0 {
			t.Fatalf("rejected payload %d changed the stats: %+v", i, stats)
		}
	}
}

func TestConcurrentSubmitsOnSeparateLanes(t *testing.T) {
	cfg := testCadenceConfig()
	cfg.MaxLanes = 8
	c := impl.NewFrameCadence(cfg)
	lanes := []string{"display-a", "display-b", "display-c", "display-d"}
	for _, lane := range lanes {
		openTestLane(t, c, lane, 4)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(lanes))
	for i, lane := range lanes {
		wg.Add(1)
		go func(index int, id string) {
			defer wg.Done()
			_, errs[index] = c.SubmitFrame(id, uint64(100+index), 16, 1000, 1)
		}(i, lane)
	}
	wg.Wait()
	for i, lane := range lanes {
		if errs[i] != nil {
			t.Fatalf("SubmitFrame(%q) failed: %v", lane, errs[i])
		}
		window, ok := c.WindowAt(lane, 0)
		if !ok || window.Frame != uint64(100+i) {
			t.Fatalf("WindowAt(%q,0) = %+v/%v, want frame %d", lane, window, ok, 100+i)
		}
		if pending := c.PendingWindows(lane); pending != 1 {
			t.Fatalf("PendingWindows(%q) = %d, want 1", lane, pending)
		}
	}
	if stats := c.Stats(); stats.Submits != int64(len(lanes)) {
		t.Fatalf("Stats() = %+v, want %d submits", stats, len(lanes))
	}
}
