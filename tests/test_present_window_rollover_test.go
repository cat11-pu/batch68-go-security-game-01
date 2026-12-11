package task

import (
	"errors"
	"testing"

	impl "gsb/batch69-go-game-present-pacing-queue"
)

func testCadenceConfig() impl.CadenceConfig {
	return impl.CadenceConfig{
		MaxLanes:           6,
		WindowsPerLane:     12,
		MaxHoldVsyncs:      3,
		MaxComparePerVsync: 192,
	}
}

func openTestLane(t *testing.T, c *impl.FrameCadence, id string, slots int) impl.LaneView {
	t.Helper()
	view, err := c.OpenLane(id, slots)
	if err != nil {
		t.Fatalf("OpenLane(%q,%d) failed: %v", id, slots, err)
	}
	return view
}

func submitTestFrame(t *testing.T, c *impl.FrameCadence, id string, frame uint64, targetVsync, nowMicros int64, mode uint64) impl.WindowView {
	t.Helper()
	view, err := c.SubmitFrame(id, frame, targetVsync, nowMicros, mode)
	if err != nil {
		t.Fatalf("SubmitFrame(%q,%d,%d,%d,%d) failed: %v", id, frame, targetVsync, nowMicros, mode, err)
	}
	return view
}

func TestApplyLimitsAdoptsCadenceBounds(t *testing.T) {
	c := impl.NewFrameCadence(testCadenceConfig())
	want := impl.CadenceConfig{
		MaxLanes:           8,
		WindowsPerLane:     16,
		MaxHoldVsyncs:      4,
		MaxComparePerVsync: 256,
	}
	if err := c.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits failed: %v", err)
	}
	if got := c.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	bad := want
	bad.WindowsPerLane = 0
	if err := c.ApplyLimits(bad); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyLimits with zero windows = %v, want ErrInvalidArgument", err)
	}
	if got := c.Limits(); got != want {
		t.Fatalf("Limits() after a rejected ApplyLimits = %+v, want the previous bounds %+v", got, want)
	}
	if stats := c.Stats(); stats.Lanes != 0 || stats.Presents != 0 || stats.Advances != 0 {
		t.Fatalf("Stats() = %+v, want an empty ledger", stats)
	}
}

func TestOpenLaneReportsFirstWindow(t *testing.T) {
	c := impl.NewFrameCadence(testCadenceConfig())
	lane := openTestLane(t, c, "display-a", 4)
	if lane.LaneID != "display-a" || lane.Mode != 1 || lane.Slots != 4 {
		t.Fatalf("OpenLane = %+v, want display-a at mode one with four slots", lane)
	}
	if lane.Windows != 0 || lane.Filled != 0 || lane.Vsync != 0 || lane.Presented != 0 || lane.Repeated != 0 {
		t.Fatalf("OpenLane = %+v, want no windows and a zero vsync watermark", lane)
	}
	if lane.HoldBudget != testCadenceConfig().MaxHoldVsyncs {
		t.Fatalf("OpenLane hold budget = %d, want %d", lane.HoldBudget, testCadenceConfig().MaxHoldVsyncs)
	}
	stored, ok := c.LaneInfo("display-a")
	if !ok || stored != lane {
		t.Fatalf("LaneInfo = %+v/%v, want the opened lane", stored, ok)
	}
	list := c.ListLanes()
	if len(list) != 1 || list[0] != lane {
		t.Fatalf("ListLanes() = %+v, want the opened lane", list)
	}
	if pending := c.PendingWindows("display-a"); pending != 0 {
		t.Fatalf("PendingWindows() = %d, want 0", pending)
	}
}

func TestOpenLaneRejectsDuplicateAndBadSlots(t *testing.T) {
	c := impl.NewFrameCadence(testCadenceConfig())
	if _, err := c.OpenLane("", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("OpenLane with an empty id and zero slots = %v, want ErrInvalidArgument", err)
	}
	openTestLane(t, c, "display-a", 4)
	if _, err := c.OpenLane("display-a", 4); !errors.Is(err, impl.ErrLaneExists) {
		t.Fatalf("duplicate OpenLane = %v, want ErrLaneExists", err)
	}
	if _, err := c.OpenLane("display-b", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("OpenLane with zero slots = %v, want ErrInvalidArgument", err)
	}
	if _, err := c.OpenLane("display-b", testCadenceConfig().WindowsPerLane+1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("OpenLane above the window bound = %v, want ErrInvalidArgument", err)
	}
	if list := c.ListLanes(); len(list) != 1 {
		t.Fatalf("ListLanes() = %+v, want only the original lane", list)
	}
}

func TestSubmitFrameFillsWindow(t *testing.T) {
	c := impl.NewFrameCadence(testCadenceConfig())
	openTestLane(t, c, "display-a", 4)
	view := submitTestFrame(t, c, "display-a", 100, 16, 1000, 1)
	want := impl.WindowView{
		LaneID:      "display-a",
		Index:       0,
		TargetVsync: 16,
		Frame:       100,
		State:       impl.WindowFilled,
		Holds:       0,
		Mode:        1,
		SubmittedAt: 1000,
		PresentedAt: 0,
	}
	if view != want {
		t.Fatalf("SubmitFrame = %+v, want %+v", view, want)
	}
	stored, ok := c.WindowAt("display-a", 0)
	if !ok || stored != want {
		t.Fatalf("WindowAt = %+v/%v, want the submitted window", stored, ok)
	}
	if pending := c.PendingWindows("display-a"); pending != 1 {
		t.Fatalf("PendingWindows() = %d, want 1", pending)
	}
	lane, ok := c.LaneInfo("display-a")
	if !ok || lane.Windows != 1 || lane.Filled != 1 {
		t.Fatalf("LaneInfo = %+v/%v, want one filled window", lane, ok)
	}
	slot, ok := c.FrameSlot("display-a", 100)
	if !ok || slot != want {
		t.Fatalf("FrameSlot = %+v/%v, want the submitted frame", slot, ok)
	}
}

func TestAdvanceVsyncPresentsFilledWindows(t *testing.T) {
	c := impl.NewFrameCadence(testCadenceConfig())
	openTestLane(t, c, "display-a", 4)
	submitTestFrame(t, c, "display-a", 100, 16, 1000, 1)
	submitTestFrame(t, c, "display-a", 200, 32, 2000, 1)
	results, err := c.AdvanceVsync("display-a", 32)
	if err != nil {
		t.Fatalf("AdvanceVsync failed: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("AdvanceVsync returned %d results, want 2", len(results))
	}
	if results[0].Frame != 100 || results[0].State != impl.WindowPresented || results[0].PresentedAt != 32 {
		t.Fatalf("first result = %+v, want frame 100 presented at vsync 32", results[0])
	}
	if results[1].Frame != 200 || results[1].State != impl.WindowPresented || results[1].PresentedAt != 32 {
		t.Fatalf("second result = %+v, want frame 200 presented at vsync 32", results[1])
	}
	lane, ok := c.LaneInfo("display-a")
	if !ok || lane.Vsync != 32 || lane.Presented != 2 || lane.Repeated != 0 {
		t.Fatalf("LaneInfo = %+v/%v, want two presents at vsync 32", lane, ok)
	}
	if pending := c.PendingWindows("display-a"); pending != 0 {
		t.Fatalf("PendingWindows() = %d, want 0", pending)
	}
}

func TestAdvanceVsyncRepeatsMissedWindow(t *testing.T) {
	c := impl.NewFrameCadence(testCadenceConfig())
	openTestLane(t, c, "display-a", 4)
	submitTestFrame(t, c, "display-a", 100, 16, 1000, 1)
	if _, err := c.AdvanceVsync("display-a", 16); err != nil {
		t.Fatalf("first AdvanceVsync failed: %v", err)
	}
	results, err := c.AdvanceVsync("display-a", 32)
	if err != nil {
		t.Fatalf("second AdvanceVsync failed: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("AdvanceVsync returned %d results, want one repeat", len(results))
	}
	repeat := results[0]
	if repeat.TargetVsync != 32 || repeat.Frame != 100 || repeat.State != impl.WindowRepeated || repeat.Holds != 1 {
		t.Fatalf("repeat = %+v, want frame 100 repeated at vsync 32", repeat)
	}
	if repeat.PresentedAt != 32 {
		t.Fatalf("repeat presented at %d, want vsync 32", repeat.PresentedAt)
	}
	lane, ok := c.LaneInfo("display-a")
	if !ok || lane.Repeated != 1 || lane.Vsync != 32 {
		t.Fatalf("LaneInfo = %+v/%v, want one repeat at vsync 32", lane, ok)
	}
}

func TestHoldWindowExtendsTargetVsync(t *testing.T) {
	c := impl.NewFrameCadence(testCadenceConfig())
	openTestLane(t, c, "display-a", 4)
	submitTestFrame(t, c, "display-a", 100, 16, 1000, 1)
	held, err := c.HoldWindow("display-a", 0, 2)
	if err != nil {
		t.Fatalf("HoldWindow failed: %v", err)
	}
	if held.TargetVsync != 18 || held.Holds != 2 || held.Frame != 100 || held.State != impl.WindowFilled {
		t.Fatalf("HoldWindow = %+v, want frame 100 held to vsync 18", held)
	}
	stored, ok := c.WindowAt("display-a", 0)
	if !ok || stored != held {
		t.Fatalf("WindowAt = %+v/%v, want the held window", stored, ok)
	}
	if _, err := c.HoldWindow("display-a", 0, 2); !errors.Is(err, impl.ErrHoldBudget) {
		t.Fatalf("HoldWindow beyond the budget = %v, want ErrHoldBudget", err)
	}
	after, ok := c.WindowAt("display-a", 0)
	if !ok || after.TargetVsync != 18 || after.Holds != 2 {
		t.Fatalf("WindowAt after a rejected hold = %+v/%v, want the previous hold intact", after, ok)
	}
}

func TestMoveWindowReordersTargetVsync(t *testing.T) {
	c := impl.NewFrameCadence(testCadenceConfig())
	openTestLane(t, c, "display-a", 4)
	submitTestFrame(t, c, "display-a", 100, 16, 1000, 1)
	submitTestFrame(t, c, "display-a", 200, 32, 2000, 1)
	moved, err := c.MoveWindow("display-a", 1, 48)
	if err != nil {
		t.Fatalf("MoveWindow failed: %v", err)
	}
	if moved.Frame != 200 || moved.TargetVsync != 48 || moved.Index != 1 {
		t.Fatalf("MoveWindow = %+v, want frame 200 moved to vsync 48", moved)
	}
	if _, err := c.MoveWindow("display-a", 0, 48); !errors.Is(err, impl.ErrSlotOccupied) {
		t.Fatalf("MoveWindow onto an occupied slot = %v, want ErrSlotOccupied", err)
	}
	first, ok := c.WindowAt("display-a", 0)
	if !ok || first.Frame != 100 || first.TargetVsync != 16 {
		t.Fatalf("WindowAt(0) = %+v/%v, want the untouched frame 100", first, ok)
	}
}

func TestAdvanceVsyncRejectsBackwardTarget(t *testing.T) {
	c := impl.NewFrameCadence(testCadenceConfig())
	openTestLane(t, c, "display-a", 4)
	if _, err := c.AdvanceVsync("display-a", 0); !errors.Is(err, impl.ErrVsyncBehind) {
		t.Fatalf("AdvanceVsync at the current watermark = %v, want ErrVsyncBehind", err)
	}
	submitTestFrame(t, c, "display-a", 100, 16, 1000, 1)
	if _, err := c.AdvanceVsync("display-a", 16); err != nil {
		t.Fatalf("forward AdvanceVsync failed: %v", err)
	}
	if _, err := c.AdvanceVsync("display-a", 16); !errors.Is(err, impl.ErrVsyncBehind) {
		t.Fatalf("repeated AdvanceVsync = %v, want ErrVsyncBehind", err)
	}
	lane, ok := c.LaneInfo("display-a")
	if !ok || lane.Vsync != 16 {
		t.Fatalf("LaneInfo = %+v/%v, want the vsync watermark to stay at 16", lane, ok)
	}
}
