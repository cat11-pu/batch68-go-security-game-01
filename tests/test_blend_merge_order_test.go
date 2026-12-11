package task

import (
	"errors"
	"math"
	"sync"
	"testing"

	impl "gsb/batch69-go-game-transparent-depth-order"
)

func TestMergeGroupsCombinesOverlappingSpans(t *testing.T) {
	b := impl.NewBlendGroupBoard(testBlendLimits())
	openTestFrame(t, b, 1)
	submitTestGroup(t, b, "spray", 0.2, 1.2, 0.5, 4)
	submitTestGroup(t, b, "foam", 1.0, 2.0, 0.25, 4)
	merged, err := b.MergeGroups("spray", "foam", 1)
	if err != nil {
		t.Fatalf("MergeGroups: %v", err)
	}
	if merged.From != "spray" || merged.Into != "foam" || merged.Frame != 1 {
		t.Fatalf("MergeGroups = %+v, want spray folded into foam in frame 1", merged)
	}
	if math.Abs(merged.Near-0.2) > 1e-9 || math.Abs(merged.Far-2.0) > 1e-9 {
		t.Fatalf("merge span = %+v, want 0.2..2.0", merged)
	}
	if math.Abs(merged.Alpha-0.625) > 1e-9 || merged.Members != 2 || merged.Chain != 2 {
		t.Fatalf("merge result = %+v, want alpha 0.625 with two members", merged)
	}
	stored, ok := b.GroupInfo("foam")
	if !ok || stored.Chain != 2 || stored.State != impl.GroupOpen {
		t.Fatalf("GroupInfo(foam) = %+v/%v, want a root group with chain 2", stored, ok)
	}
	folded, ok := b.GroupInfo("spray")
	if !ok || folded.State != impl.GroupMerged {
		t.Fatalf("GroupInfo(spray) = %+v/%v, want the folded group", folded, ok)
	}
	if count := b.MergeCount(); count != 1 {
		t.Fatalf("MergeCount = %d, want 1", count)
	}
}

func TestMergeGroupsRejectsDisjointAndStaleFrame(t *testing.T) {
	b := impl.NewBlendGroupBoard(testBlendLimits())
	openTestFrame(t, b, 1)
	submitTestGroup(t, b, "near", 0.1, 0.5, 0.5, 2)
	submitTestGroup(t, b, "far", 2.0, 3.0, 0.5, 2)
	if _, err := b.MergeGroups("near", "far", 1); !errors.Is(err, impl.ErrSpanDisjoint) {
		t.Fatalf("MergeGroups on disjoint spans = %v, want ErrSpanDisjoint", err)
	}
	if _, err := b.MergeGroups("near", "far", 2); !errors.Is(err, impl.ErrStaleFrame) {
		t.Fatalf("MergeGroups against frame 2 = %v, want ErrStaleFrame", err)
	}
	if _, err := b.MergeGroups("ghost", "far", 1); !errors.Is(err, impl.ErrGroupMissing) {
		t.Fatalf("MergeGroups with an unknown group = %v, want ErrGroupMissing", err)
	}
	if stats := b.Stats(); stats.Merges != 0 {
		t.Fatalf("Stats() = %+v, want no accepted merge", stats)
	}
}

func TestUnmergeLastRestoresMembers(t *testing.T) {
	b := impl.NewBlendGroupBoard(testBlendLimits())
	openTestFrame(t, b, 1)
	submitTestGroup(t, b, "spray", 0.2, 1.2, 0.5, 4)
	submitTestGroup(t, b, "foam", 1.0, 2.0, 0.25, 4)
	if _, err := b.MergeGroups("spray", "foam", 1); err != nil {
		t.Fatalf("MergeGroups: %v", err)
	}
	undone, err := b.UnmergeLast(1)
	if err != nil {
		t.Fatalf("UnmergeLast: %v", err)
	}
	if undone.From != "spray" || undone.Into != "foam" || undone.Members != 1 || undone.Chain != 1 {
		t.Fatalf("UnmergeLast = %+v, want the single-member fold undone", undone)
	}
	restored, ok := b.GroupInfo("spray")
	if !ok || restored.State != impl.GroupOpen || math.Abs(restored.Near-0.2) > 1e-9 || math.Abs(restored.Alpha-0.5) > 1e-9 {
		t.Fatalf("GroupInfo(spray) = %+v/%v, want the original span and opacity", restored, ok)
	}
	if _, err := b.UnmergeLast(1); !errors.Is(err, impl.ErrNoMerge) {
		t.Fatalf("UnmergeLast with no fold = %v, want ErrNoMerge", err)
	}
	if stats := b.Stats(); stats.Unmerges != 1 {
		t.Fatalf("Stats() = %+v, want one unmerge", stats)
	}
}

func TestResolveOrderSortsFarToNear(t *testing.T) {
	b := impl.NewBlendGroupBoard(testBlendLimits())
	openTestFrame(t, b, 1)
	submitTestGroup(t, b, "spray", 0.5, 1.5, 0.5, 2)
	submitTestGroup(t, b, "window", 1.0, 2.5, 0.5, 2)
	submitTestGroup(t, b, "mist", 0.2, 0.9, 0.5, 2)
	order, err := b.ResolveOrder()
	if err != nil {
		t.Fatalf("ResolveOrder: %v", err)
	}
	want := []string{"window", "spray", "mist"}
	if order.Count != 3 || order.Frozen {
		t.Fatalf("ResolveOrder = %+v, want three unfrozen entries", order)
	}
	if len(order.Order) != len(want) {
		t.Fatalf("order = %v, want %v", order.Order, want)
	}
	for i, id := range want {
		if order.Order[i] != id {
			t.Fatalf("order = %v, want %v", order.Order, want)
		}
		if pos, ok := b.OrderOf(id); !ok || pos != i {
			t.Fatalf("OrderOf(%q) = %d/%v, want %d", id, pos, ok, i)
		}
	}
	if stats := b.Stats(); stats.Resolves != 1 {
		t.Fatalf("Stats() = %+v, want one resolve", stats)
	}
}

func TestFreezeFrameSealsOrderAndRejectsLateSubmit(t *testing.T) {
	b := impl.NewBlendGroupBoard(testBlendLimits())
	openTestFrame(t, b, 1)
	submitTestGroup(t, b, "spray", 0.5, 1.5, 0.5, 2)
	if _, err := b.ResolveOrder(); err != nil {
		t.Fatalf("ResolveOrder: %v", err)
	}
	frozen, err := b.FreezeFrame()
	if err != nil {
		t.Fatalf("FreezeFrame: %v", err)
	}
	if frozen.State != impl.FrameFrozen || frozen.Frame != 1 || frozen.Ordered != 1 {
		t.Fatalf("FreezeFrame = %+v, want a frozen frame with one ordered group", frozen)
	}
	if _, err := b.SubmitGroup("late", 0.1, 0.4, 0.5, 1); !errors.Is(err, impl.ErrFrameFrozen) {
		t.Fatalf("SubmitGroup into a frozen frame = %v, want ErrFrameFrozen", err)
	}
	if _, err := b.AdjustSpan("spray", 0.4, 1.4, 1); !errors.Is(err, impl.ErrFrameFrozen) {
		t.Fatalf("AdjustSpan in a frozen frame = %v, want ErrFrameFrozen", err)
	}
	if _, err := b.FreezeFrame(); !errors.Is(err, impl.ErrFrameFrozen) {
		t.Fatalf("second FreezeFrame = %v, want ErrFrameFrozen", err)
	}
	if stats := b.Stats(); stats.Freezes != 1 {
		t.Fatalf("Stats() = %+v, want one freeze", stats)
	}
}

func TestGroupCapacityRejectsNewGroup(t *testing.T) {
	cfg := testBlendLimits()
	cfg.MaxGroups = 2
	b := impl.NewBlendGroupBoard(cfg)
	openTestFrame(t, b, 1)
	submitTestGroup(t, b, "a", 0.1, 0.5, 0.5, 1)
	submitTestGroup(t, b, "b", 0.6, 1.0, 0.5, 1)
	if _, err := b.SubmitGroup("c", 1.1, 1.5, 0.5, 1); !errors.Is(err, impl.ErrGroupCap) {
		t.Fatalf("SubmitGroup beyond the group cap = %v, want ErrGroupCap", err)
	}
	if count := b.GroupCount(); count != 2 {
		t.Fatalf("GroupCount = %d, want 2", count)
	}
	if _, ok := b.GroupInfo("c"); ok {
		t.Fatalf("GroupInfo reported a group that must have been rejected")
	}
	if used, _ := b.FragmentUsage(); used != 2 {
		t.Fatalf("FragmentUsage used = %d, want 2", used)
	}
}

func TestExportBoardRestoresFrameMergesAndOrder(t *testing.T) {
	b := impl.NewBlendGroupBoard(testBlendLimits())
	openTestFrame(t, b, 1)
	submitTestGroup(t, b, "spray", 0.2, 1.2, 0.5, 4)
	submitTestGroup(t, b, "foam", 1.0, 2.0, 0.25, 4)
	if _, err := b.MergeGroups("spray", "foam", 1); err != nil {
		t.Fatalf("MergeGroups: %v", err)
	}
	if _, err := b.ResolveOrder(); err != nil {
		t.Fatalf("ResolveOrder: %v", err)
	}
	if _, err := b.FreezeFrame(); err != nil {
		t.Fatalf("FreezeFrame: %v", err)
	}
	before, ok := b.GroupInfo("foam")
	if !ok {
		t.Fatalf("GroupInfo reported no group before export")
	}
	data, err := b.ExportBoard()
	if err != nil {
		t.Fatalf("ExportBoard: %v", err)
	}
	restored := impl.NewBlendGroupBoard(testBlendLimits())
	if err := restored.LoadBoard(data); err != nil {
		t.Fatalf("LoadBoard: %v", err)
	}
	after, ok := restored.GroupInfo("foam")
	if !ok || after != before {
		t.Fatalf("GroupInfo after load = %+v/%v, want %+v", after, ok, before)
	}
	chain, err := restored.MergeChain("spray")
	if err != nil || len(chain) != 2 || chain[0] != "foam" || chain[1] != "spray" {
		t.Fatalf("MergeChain after load = %v/%v, want foam then spray", chain, err)
	}
	if info := restored.FrameInfo(); info.Frame != 1 || info.State != impl.FrameFrozen {
		t.Fatalf("FrameInfo after load = %+v, want the frozen frame 1", info)
	}
	next := openTestFrame(t, restored, 2)
	if next.Groups != 0 {
		t.Fatalf("OpenFrame(2) = %+v, want a frame without the previous groups", next)
	}
	if _, err := restored.AdjustSpan("foam", 0.1, 1.0, 1); !errors.Is(err, impl.ErrStaleFrame) {
		t.Fatalf("AdjustSpan against the loaded frame 1 = %v, want ErrStaleFrame", err)
	}
}

func TestLoadBoardRejectsMalformedPayload(t *testing.T) {
	b := impl.NewBlendGroupBoard(testBlendLimits())
	openTestFrame(t, b, 1)
	submitTestGroup(t, b, "water", 0.2, 1.0, 0.5, 4)
	payloads := [][]byte{nil, {}, []byte("{"), []byte("{}"), []byte("null")}
	for i, payload := range payloads {
		if err := b.LoadBoard(payload); !errors.Is(err, impl.ErrBadBoard) {
			t.Fatalf("LoadBoard(payload %d) = %v, want ErrBadBoard", i, err)
		}
		if count := b.GroupCount(); count != 1 {
			t.Fatalf("GroupCount after payload %d = %d, want the original group", i, count)
		}
	}
	if used, _ := b.FragmentUsage(); used != 4 {
		t.Fatalf("FragmentUsage used = %d, want the original 4", used)
	}
}

func TestConcurrentDistinctGroupsSubmitAndAdjust(t *testing.T) {
	cfg := testBlendLimits()
	cfg.MaxGroups = 8
	b := impl.NewBlendGroupBoard(cfg)
	openTestFrame(t, b, 1)
	ids := []string{"g1", "g2", "g3", "g4"}
	errs := make([]error, len(ids))
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func(index int, group string) {
			defer wg.Done()
			if _, err := b.SubmitGroup(group, 0.1, 1.0, 0.5, 4); err != nil {
				errs[index] = err
				return
			}
			if _, err := b.AdjustSpan(group, 0.2, 1.2, 1); err != nil {
				errs[index] = err
			}
		}(i, id)
	}
	wg.Wait()
	for i, id := range ids {
		if errs[i] != nil {
			t.Fatalf("group %q: %v", id, errs[i])
		}
		view, ok := b.GroupInfo(id)
		if !ok || view.Chain != 1 || math.Abs(view.Near-0.2) > 1e-9 {
			t.Fatalf("GroupInfo(%q) = %+v/%v, want the adjusted group", id, view, ok)
		}
	}
	if count := b.GroupCount(); count != 4 {
		t.Fatalf("GroupCount = %d, want 4", count)
	}
	if used, _ := b.FragmentUsage(); used != 16 {
		t.Fatalf("FragmentUsage used = %d, want 16", used)
	}
	if stats := b.Stats(); stats.Submits != 4 {
		t.Fatalf("Stats() = %+v, want four submissions", stats)
	}
}
