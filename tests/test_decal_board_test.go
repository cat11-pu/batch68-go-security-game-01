package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch69-go-game-decal-projection-slot"
)

func testBoardLimits() impl.BoardLimits {
	return impl.BoardLimits{
		MaxSurfaces:     4,
		MaxSlots:        4,
		MaxCells:        64,
		MaxPending:      8,
		MaxScanPerQueue: 16,
	}
}

func mustMount(t *testing.T, b *impl.DecalBoard, id string, slots int) impl.SurfaceView {
	t.Helper()
	view, err := b.MountSurface(id, slots)
	if err != nil {
		t.Fatalf("MountSurface(%q, %d) failed: %v", id, slots, err)
	}
	return view
}

func mustQueue(t *testing.T, b *impl.DecalBoard, surface, decal string, cells, ttl int) impl.DecalView {
	t.Helper()
	view, err := b.QueueDecal(surface, decal, cells, ttl)
	if err != nil {
		t.Fatalf("QueueDecal(%q, %q, %d, %d) failed: %v", surface, decal, cells, ttl, err)
	}
	return view
}

func TestRebindAdoptsBoardLimits(t *testing.T) {
	b := impl.NewDecalBoard(testBoardLimits())
	if got := b.Limits(); got != testBoardLimits() {
		t.Fatalf("Limits() = %+v, want %+v", got, testBoardLimits())
	}
	if used := b.CellsInUse(); used != 0 {
		t.Fatalf("CellsInUse() = %d, want 0", used)
	}
	if free := b.CellsFree(); free != 64 {
		t.Fatalf("CellsFree() = %d, want 64", free)
	}
	want := impl.BoardLimits{
		MaxSurfaces:     8,
		MaxSlots:        8,
		MaxCells:        128,
		MaxPending:      16,
		MaxScanPerQueue: 32,
	}
	if err := b.Rebind(want); err != nil {
		t.Fatalf("Rebind failed: %v", err)
	}
	if got := b.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	if free := b.CellsFree(); free != 128 {
		t.Fatalf("CellsFree() = %d, want 128", free)
	}
	if counters := b.Counters(); counters.Live != 0 {
		t.Fatalf("Counters() = %+v, want an empty board", counters)
	}
}

func TestMountSurfaceReportsSlots(t *testing.T) {
	b := impl.NewDecalBoard(testBoardLimits())
	view := mustMount(t, b, "wall", 4)
	if view.ID != "wall" || view.Slots != 4 || view.Live != 0 || view.Cells != 0 {
		t.Fatalf("MountSurface = %+v, want an empty four-slot surface", view)
	}
	stored, ok := b.SurfaceInfo("wall")
	if !ok || stored != view {
		t.Fatalf("SurfaceInfo = %+v/%v, want the mounted surface", stored, ok)
	}
	if surfaces := b.ListSurfaces(); len(surfaces) != 1 || surfaces[0].ID != "wall" {
		t.Fatalf("ListSurfaces() = %+v, want only wall", surfaces)
	}
	if _, err := b.MountSurface("wall", 2); !errors.Is(err, impl.ErrSurfaceExists) {
		t.Fatalf("duplicate MountSurface = %v, want ErrSurfaceExists", err)
	}
	if _, err := b.MountSurface("", 2); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("MountSurface with an empty id = %v, want ErrInvalidArgument", err)
	}
	if _, err := b.MountSurface("floor", 9); !errors.Is(err, impl.ErrSlotRange) {
		t.Fatalf("MountSurface over the slot limit = %v, want ErrSlotRange", err)
	}
	if counters := b.Counters(); counters.Mounts != 1 {
		t.Fatalf("Counters() = %+v, want one mount", counters)
	}
}

func TestQueueDecalHoldsCellCredit(t *testing.T) {
	b := impl.NewDecalBoard(testBoardLimits())
	mustMount(t, b, "wall", 4)
	first := mustQueue(t, b, "wall", "bullet-a", 3, 5)
	if first.Surface != "wall" || first.Decal != "bullet-a" || first.Cells != 3 {
		t.Fatalf("QueueDecal = %+v, want three cells on wall", first)
	}
	if first.State != impl.DecalQueued || first.Slot != -1 {
		t.Fatalf("QueueDecal = %+v, want an unbound queued decal", first)
	}
	if first.QueuedTick != 0 || first.Expires != 5 {
		t.Fatalf("QueueDecal = %+v, want tick 0 expiring at 5", first)
	}
	second := mustQueue(t, b, "wall", "bullet-b", 2, 5)
	if second.Expires != 5 {
		t.Fatalf("second QueueDecal = %+v, want expiry 5", second)
	}
	if used := b.CellsInUse(); used != 5 {
		t.Fatalf("CellsInUse() = %d, want 5", used)
	}
	if free := b.CellsFree(); free != 59 {
		t.Fatalf("CellsFree() = %d, want 59", free)
	}
	view, ok := b.SurfaceInfo("wall")
	if !ok || view.Live != 2 || view.Cells != 5 {
		t.Fatalf("SurfaceInfo = %+v/%v, want two decals holding five cells", view, ok)
	}
	if used, free := b.SlotUsage("wall"); used != 0 || free != 4 {
		t.Fatalf("SlotUsage(wall) = %d/%d, want 0/4 before binding", used, free)
	}
	if counters := b.Counters(); counters.Queues != 2 {
		t.Fatalf("Counters() = %+v, want two queues", counters)
	}
}

func TestBindSlotLeasesSlot(t *testing.T) {
	b := impl.NewDecalBoard(testBoardLimits())
	mustMount(t, b, "wall", 4)
	mustQueue(t, b, "wall", "bullet-a", 1, 5)
	mustQueue(t, b, "wall", "bullet-b", 1, 5)
	bound, err := b.BindSlot("wall", "bullet-a", 2)
	if err != nil {
		t.Fatalf("BindSlot failed: %v", err)
	}
	if bound.State != impl.DecalBound || bound.Slot != 2 {
		t.Fatalf("BindSlot = %+v, want the decal bound to slot 2", bound)
	}
	if used, free := b.SlotUsage("wall"); used != 1 || free != 3 {
		t.Fatalf("SlotUsage(wall) = %d/%d, want 1/3", used, free)
	}
	if _, err := b.BindSlot("wall", "bullet-b", 2); !errors.Is(err, impl.ErrSlotLeased) {
		t.Fatalf("BindSlot onto a leased slot = %v, want ErrSlotLeased", err)
	}
	if _, err := b.BindSlot("wall", "bullet-b", 3); err != nil {
		t.Fatalf("BindSlot(bullet-b, 3) failed: %v", err)
	}
	if counters := b.Counters(); counters.Binds != 2 {
		t.Fatalf("Counters() = %+v, want two binds", counters)
	}
}

func TestProjectCommitsBoundDecals(t *testing.T) {
	b := impl.NewDecalBoard(testBoardLimits())
	mustMount(t, b, "wall", 4)
	mustQueue(t, b, "wall", "bullet-a", 1, 5)
	mustQueue(t, b, "wall", "bullet-b", 1, 5)
	if _, err := b.BindSlot("wall", "bullet-a", 0); err != nil {
		t.Fatalf("BindSlot(a) failed: %v", err)
	}
	if _, err := b.BindSlot("wall", "bullet-b", 1); err != nil {
		t.Fatalf("BindSlot(b) failed: %v", err)
	}
	projected, err := b.Project("wall")
	if err != nil {
		t.Fatalf("Project failed: %v", err)
	}
	if projected != 2 {
		t.Fatalf("Project = %d, want 2", projected)
	}
	for _, name := range []string{"bullet-a", "bullet-b"} {
		view, ok := b.DecalInfo("wall", name)
		if !ok || view.State != impl.DecalProjected {
			t.Fatalf("DecalInfo(%q) = %+v/%v, want projected", name, view, ok)
		}
	}
	if again, err := b.Project("wall"); err != nil || again != 0 {
		t.Fatalf("second Project = %d/%v, want 0/nil", again, err)
	}
	if _, err := b.Project("nope"); !errors.Is(err, impl.ErrSurfaceMissing) {
		t.Fatalf("Project on a missing surface = %v, want ErrSurfaceMissing", err)
	}
	if counters := b.Counters(); counters.Projects != 2 {
		t.Fatalf("Counters() = %+v, want two projected decals", counters)
	}
}

func TestFadeReleasesCells(t *testing.T) {
	b := impl.NewDecalBoard(testBoardLimits())
	mustMount(t, b, "wall", 4)
	mustQueue(t, b, "wall", "bullet-a", 3, 5)
	if _, err := b.BindSlot("wall", "bullet-a", 0); err != nil {
		t.Fatalf("BindSlot failed: %v", err)
	}
	if _, err := b.Project("wall"); err != nil {
		t.Fatalf("Project failed: %v", err)
	}
	faded, err := b.Fade("wall", "bullet-a")
	if err != nil {
		t.Fatalf("Fade failed: %v", err)
	}
	if faded.State != impl.DecalFaded || faded.Cells != 3 || faded.Slot != 0 {
		t.Fatalf("Fade = %+v, want the faded decal with its three cells", faded)
	}
	if _, ok := b.DecalInfo("wall", "bullet-a"); ok {
		t.Fatal("faded decal is still reported")
	}
	if views := b.ListSurface("wall"); len(views) != 0 {
		t.Fatalf("ListSurface = %+v, want no live decals", views)
	}
	if used := b.CellsInUse(); used != 0 {
		t.Fatalf("CellsInUse() = %d, want 0", used)
	}
	if used, free := b.SlotUsage("wall"); used != 0 || free != 4 {
		t.Fatalf("SlotUsage(wall) = %d/%d, want 0/4", used, free)
	}
	if counters := b.Counters(); counters.Fades != 1 {
		t.Fatalf("Counters() = %+v, want one fade", counters)
	}
}

func TestAdvanceTickExpiresDecals(t *testing.T) {
	b := impl.NewDecalBoard(testBoardLimits())
	mustMount(t, b, "wall", 4)
	mustQueue(t, b, "wall", "bullet-a", 2, 2)
	mustQueue(t, b, "wall", "bullet-b", 3, 4)
	if expired, err := b.AdvanceTick(1); err != nil || expired != 0 {
		t.Fatalf("AdvanceTick(1) = %d/%v, want 0/nil", expired, err)
	}
	if used := b.CellsInUse(); used != 5 {
		t.Fatalf("CellsInUse() = %d, want 5", used)
	}
	if expired, err := b.AdvanceTick(2); err != nil || expired != 1 {
		t.Fatalf("AdvanceTick(2) = %d/%v, want 1/nil", expired, err)
	}
	if _, ok := b.DecalInfo("wall", "bullet-a"); ok {
		t.Fatal("expired decal is still reported")
	}
	if view, ok := b.DecalInfo("wall", "bullet-b"); !ok || view.Expires != 4 {
		t.Fatalf("DecalInfo(bullet-b) = %+v/%v, want expiry 4", view, ok)
	}
	if used := b.CellsInUse(); used != 3 {
		t.Fatalf("CellsInUse() = %d, want 3", used)
	}
	if expired, err := b.AdvanceTick(4); err != nil || expired != 1 {
		t.Fatalf("AdvanceTick(4) = %d/%v, want 1/nil", expired, err)
	}
	if used := b.CellsInUse(); used != 0 {
		t.Fatalf("CellsInUse() = %d, want 0", used)
	}
	if _, err := b.AdvanceTick(3); !errors.Is(err, impl.ErrTickWentBack) {
		t.Fatalf("AdvanceTick backwards = %v, want ErrTickWentBack", err)
	}
	next := mustQueue(t, b, "wall", "bullet-c", 1, 0)
	if next.QueuedTick != 4 || next.Expires != 4 {
		t.Fatalf("QueueDecal after backward tick = %+v, want tick 4", next)
	}
	if counters := b.Counters(); counters.Expires != 2 {
		t.Fatalf("Counters() = %+v, want two expiries", counters)
	}
}

func TestMoveDecalRebindsSlot(t *testing.T) {
	b := impl.NewDecalBoard(testBoardLimits())
	mustMount(t, b, "wall", 4)
	mustQueue(t, b, "wall", "bullet-a", 1, 5)
	mustQueue(t, b, "wall", "bullet-b", 1, 5)
	if _, err := b.BindSlot("wall", "bullet-a", 0); err != nil {
		t.Fatalf("BindSlot(a) failed: %v", err)
	}
	if _, err := b.BindSlot("wall", "bullet-b", 1); err != nil {
		t.Fatalf("BindSlot(b) failed: %v", err)
	}
	moved, err := b.MoveDecal("wall", "bullet-a", 3)
	if err != nil {
		t.Fatalf("MoveDecal failed: %v", err)
	}
	if moved.Slot != 3 || moved.State != impl.DecalBound {
		t.Fatalf("MoveDecal = %+v, want slot 3 and bound", moved)
	}
	if used, free := b.SlotUsage("wall"); used != 2 || free != 2 {
		t.Fatalf("SlotUsage(wall) = %d/%d, want 2/2", used, free)
	}
	if _, err := b.MoveDecal("wall", "bullet-a", 1); !errors.Is(err, impl.ErrSlotLeased) {
		t.Fatalf("MoveDecal onto a leased slot = %v, want ErrSlotLeased", err)
	}
	if _, err := b.Project("wall"); err != nil {
		t.Fatalf("Project failed: %v", err)
	}
	moved, err = b.MoveDecal("wall", "bullet-a", 2)
	if err != nil {
		t.Fatalf("MoveDecal after project failed: %v", err)
	}
	if moved.Slot != 2 || moved.State != impl.DecalProjected {
		t.Fatalf("MoveDecal after project = %+v, want slot 2 and projected", moved)
	}
	if counters := b.Counters(); counters.Moves != 2 {
		t.Fatalf("Counters() = %+v, want two moves", counters)
	}
}

func TestUnmountSurfaceReleasesAll(t *testing.T) {
	b := impl.NewDecalBoard(testBoardLimits())
	mustMount(t, b, "wall", 4)
	mustQueue(t, b, "wall", "bullet-a", 2, 5)
	mustQueue(t, b, "wall", "bullet-b", 3, 5)
	if _, err := b.BindSlot("wall", "bullet-a", 0); err != nil {
		t.Fatalf("BindSlot failed: %v", err)
	}
	if _, err := b.Project("wall"); err != nil {
		t.Fatalf("Project failed: %v", err)
	}
	removed, err := b.UnmountSurface("wall")
	if err != nil {
		t.Fatalf("UnmountSurface failed: %v", err)
	}
	if removed != 2 {
		t.Fatalf("UnmountSurface = %d, want 2", removed)
	}
	if used := b.CellsInUse(); used != 0 {
		t.Fatalf("CellsInUse() = %d, want 0", used)
	}
	if surfaces := b.ListSurfaces(); len(surfaces) != 0 {
		t.Fatalf("ListSurfaces() = %+v, want none", surfaces)
	}
	if _, ok := b.SurfaceInfo("wall"); ok {
		t.Fatal("unmounted surface is still reported")
	}
	if used, free := b.SlotUsage("wall"); used != 0 || free != 0 {
		t.Fatalf("SlotUsage(wall) = %d/%d, want 0/0", used, free)
	}
	if _, err := b.UnmountSurface("wall"); !errors.Is(err, impl.ErrSurfaceMissing) {
		t.Fatalf("second UnmountSurface = %v, want ErrSurfaceMissing", err)
	}
	if counters := b.Counters(); counters.Unmounts != 1 {
		t.Fatalf("Counters() = %+v, want one unmount", counters)
	}
}

func TestQueueRejectsDuplicateAndCap(t *testing.T) {
	limits := testBoardLimits()
	limits.MaxPending = 2
	b := impl.NewDecalBoard(limits)
	mustMount(t, b, "wall", 4)
	mustQueue(t, b, "wall", "bullet-a", 1, 1)
	mustQueue(t, b, "wall", "bullet-b", 1, 1)
	if _, err := b.QueueDecal("wall", "bullet-c", 1, 1); !errors.Is(err, impl.ErrQueueFull) {
		t.Fatalf("QueueDecal over the queue cap = %v, want ErrQueueFull", err)
	}
	if _, err := b.QueueDecal("wall", "bullet-a", 1, 1); !errors.Is(err, impl.ErrDecalExists) {
		t.Fatalf("duplicate QueueDecal = %v, want ErrDecalExists", err)
	}
	if _, err := b.QueueDecal("wall", "bullet-c", 0, 1); !errors.Is(err, impl.ErrCellCount) {
		t.Fatalf("QueueDecal with zero cells = %v, want ErrCellCount", err)
	}
	if _, err := b.QueueDecal("wall", "bullet-c", 5, 1); !errors.Is(err, impl.ErrCellCount) {
		t.Fatalf("QueueDecal over the cell limit = %v, want ErrCellCount", err)
	}
	if _, err := b.QueueDecal("wall", "bullet-c", 1, -1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("QueueDecal with a negative ttl = %v, want ErrInvalidArgument", err)
	}
	if used := b.CellsInUse(); used != 2 {
		t.Fatalf("CellsInUse() = %d, want 2", used)
	}
	if counters := b.Counters(); counters.Live != 2 {
		t.Fatalf("Counters() = %+v, want two live decals", counters)
	}
}

func TestDecalStateRejections(t *testing.T) {
	b := impl.NewDecalBoard(testBoardLimits())
	mustMount(t, b, "wall", 4)
	mustQueue(t, b, "wall", "bullet-a", 1, 5)
	if _, err := b.BindSlot("wall", "bullet-a", 0); err != nil {
		t.Fatalf("BindSlot failed: %v", err)
	}
	if _, err := b.BindSlot("wall", "bullet-a", 0); !errors.Is(err, impl.ErrDecalBound) {
		t.Fatalf("second BindSlot = %v, want ErrDecalBound", err)
	}
	if _, err := b.Fade("wall", "bullet-a"); !errors.Is(err, impl.ErrDecalNotProjected) {
		t.Fatalf("Fade of a bound decal = %v, want ErrDecalNotProjected", err)
	}
	if _, err := b.BindSlot("wall", "ghost", 0); !errors.Is(err, impl.ErrDecalMissing) {
		t.Fatalf("BindSlot for a missing decal = %v, want ErrDecalMissing", err)
	}
	if _, err := b.Fade("wall", "ghost"); !errors.Is(err, impl.ErrDecalMissing) {
		t.Fatalf("Fade of a missing decal = %v, want ErrDecalMissing", err)
	}
	if _, err := b.MoveDecal("wall", "ghost", 0); !errors.Is(err, impl.ErrDecalMissing) {
		t.Fatalf("MoveDecal of a missing decal = %v, want ErrDecalMissing", err)
	}
	mustQueue(t, b, "wall", "bullet-b", 1, 5)
	if _, err := b.MoveDecal("wall", "bullet-b", 1); !errors.Is(err, impl.ErrDecalUnbound) {
		t.Fatalf("MoveDecal of a queued decal = %v, want ErrDecalUnbound", err)
	}
	if _, err := b.BindSlot("wall", "bullet-b", 9); !errors.Is(err, impl.ErrSlotRange) {
		t.Fatalf("BindSlot outside the surface = %v, want ErrSlotRange", err)
	}
	if _, err := b.BindSlot("wall", "bullet-b", -1); !errors.Is(err, impl.ErrSlotRange) {
		t.Fatalf("BindSlot with a negative slot = %v, want ErrSlotRange", err)
	}
	stored, ok := b.DecalInfo("wall", "bullet-a")
	if !ok || stored.State != impl.DecalBound || stored.Slot != 0 {
		t.Fatalf("DecalInfo = %+v/%v, want the untouched bound decal", stored, ok)
	}
}

func TestProjectRejectsUnboundDecal(t *testing.T) {
	b := impl.NewDecalBoard(testBoardLimits())
	mustMount(t, b, "wall", 4)
	mustQueue(t, b, "wall", "bullet-a", 1, 5)
	mustQueue(t, b, "wall", "bullet-b", 1, 5)
	if _, err := b.BindSlot("wall", "bullet-a", 0); err != nil {
		t.Fatalf("BindSlot(a) failed: %v", err)
	}
	if _, err := b.Project("wall"); !errors.Is(err, impl.ErrDecalUnbound) {
		t.Fatalf("Project with an unbound decal = %v, want ErrDecalUnbound", err)
	}
	if view, ok := b.DecalInfo("wall", "bullet-a"); !ok || view.State != impl.DecalBound {
		t.Fatalf("DecalInfo(a) = %+v/%v, want the decal to stay bound", view, ok)
	}
	if view, ok := b.DecalInfo("wall", "bullet-b"); !ok || view.State != impl.DecalQueued {
		t.Fatalf("DecalInfo(b) = %+v/%v, want the decal to stay queued", view, ok)
	}
	if used, free := b.SlotUsage("wall"); used != 1 || free != 3 {
		t.Fatalf("SlotUsage(wall) = %d/%d, want 1/3", used, free)
	}
	if _, err := b.BindSlot("wall", "bullet-b", 1); err != nil {
		t.Fatalf("BindSlot(b) failed: %v", err)
	}
	if projected, err := b.Project("wall"); err != nil || projected != 2 {
		t.Fatalf("Project after binding = %d/%v, want 2/nil", projected, err)
	}
}

func TestQueueRejectsCellBudget(t *testing.T) {
	limits := testBoardLimits()
	limits.MaxCells = 10
	limits.MaxSlots = 8
	b := impl.NewDecalBoard(limits)
	mustMount(t, b, "wall", 8)
	mustQueue(t, b, "wall", "bullet-a", 6, 5)
	if _, err := b.QueueDecal("wall", "bullet-b", 5, 5); !errors.Is(err, impl.ErrCellBudget) {
		t.Fatalf("QueueDecal over the cell budget = %v, want ErrCellBudget", err)
	}
	mustQueue(t, b, "wall", "bullet-b", 4, 5)
	if used := b.CellsInUse(); used != 10 {
		t.Fatalf("CellsInUse() = %d, want 10", used)
	}
	if free := b.CellsFree(); free != 0 {
		t.Fatalf("CellsFree() = %d, want 0", free)
	}
	if counters := b.Counters(); counters.Rejected != 1 {
		t.Fatalf("Counters() = %+v, want one rejection", counters)
	}
}

func TestRebindRejectsShrinkBelowUse(t *testing.T) {
	b := impl.NewDecalBoard(testBoardLimits())
	mustMount(t, b, "wall", 4)
	mustQueue(t, b, "wall", "bullet-a", 6, 5)
	small := testBoardLimits()
	small.MaxCells = 4
	if err := b.Rebind(small); !errors.Is(err, impl.ErrCellBudget) {
		t.Fatalf("Rebind below the cell use = %v, want ErrCellBudget", err)
	}
	if got := b.Limits().MaxCells; got != 64 {
		t.Fatalf("Limits().MaxCells = %d, want 64", got)
	}
	if free := b.CellsFree(); free != 58 {
		t.Fatalf("CellsFree() = %d, want 58", free)
	}
	grown := testBoardLimits()
	grown.MaxCells = 128
	if err := b.Rebind(grown); err != nil {
		t.Fatalf("Rebind with a larger cell budget failed: %v", err)
	}
	if free := b.CellsFree(); free != 122 {
		t.Fatalf("CellsFree() = %d, want 122", free)
	}
	broken := testBoardLimits()
	broken.MaxSlots = 0
	if err := b.Rebind(broken); !errors.Is(err, impl.ErrInvalidLimits) {
		t.Fatalf("Rebind with empty limits = %v, want ErrInvalidLimits", err)
	}
	if got := b.Limits().MaxSlots; got != 4 {
		t.Fatalf("Limits().MaxSlots = %d, want 4", got)
	}
}

func TestFreezeAndThawBoardRoundTrip(t *testing.T) {
	b := impl.NewDecalBoard(testBoardLimits())
	mustMount(t, b, "wall", 4)
	mustQueue(t, b, "wall", "bullet-a", 3, 5)
	if _, err := b.BindSlot("wall", "bullet-a", 1); err != nil {
		t.Fatalf("BindSlot(a) failed: %v", err)
	}
	if _, err := b.Project("wall"); err != nil {
		t.Fatalf("Project failed: %v", err)
	}
	if expired, err := b.AdvanceTick(2); err != nil || expired != 0 {
		t.Fatalf("AdvanceTick(2) = %d/%v, want 0/nil", expired, err)
	}
	mustMount(t, b, "floor", 4)
	mustQueue(t, b, "floor", "scorch", 2, 10)
	if _, err := b.BindSlot("floor", "scorch", 0); err != nil {
		t.Fatalf("BindSlot(scorch) failed: %v", err)
	}
	data, err := b.FreezeBoard()
	if err != nil {
		t.Fatalf("FreezeBoard failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("FreezeBoard returned an empty ledger")
	}
	loaded := impl.NewDecalBoard(testBoardLimits())
	if err := loaded.ThawBoard(data); err != nil {
		t.Fatalf("ThawBoard failed: %v", err)
	}
	if surfaces := loaded.ListSurfaces(); len(surfaces) != 2 {
		t.Fatalf("ListSurfaces() after thaw = %+v, want two surfaces", surfaces)
	}
	wall, ok := loaded.SurfaceInfo("wall")
	if !ok || wall.Slots != 4 || wall.Live != 1 || wall.Cells != 3 {
		t.Fatalf("SurfaceInfo(wall) after thaw = %+v/%v, want one three-cell decal", wall, ok)
	}
	first, ok := loaded.DecalInfo("wall", "bullet-a")
	if !ok || first.State != impl.DecalProjected || first.Slot != 1 || first.Expires != 5 || first.QueuedTick != 0 {
		t.Fatalf("DecalInfo(wall, bullet-a) after thaw = %+v/%v, want the projected decal", first, ok)
	}
	second, ok := loaded.DecalInfo("floor", "scorch")
	if !ok || second.State != impl.DecalBound || second.Slot != 0 || second.Expires != 10 {
		t.Fatalf("DecalInfo(floor, scorch) after thaw = %+v/%v, want the bound decal", second, ok)
	}
	if used := loaded.CellsInUse(); used != 5 {
		t.Fatalf("CellsInUse() after thaw = %d, want 5", used)
	}
	if expired, err := loaded.AdvanceTick(4); err != nil || expired != 0 {
		t.Fatalf("AdvanceTick(4) after thaw = %d/%v, want 0/nil", expired, err)
	}
	if expired, err := loaded.AdvanceTick(5); err != nil || expired != 1 {
		t.Fatalf("AdvanceTick(5) after thaw = %d/%v, want 1/nil", expired, err)
	}
	if used := loaded.CellsInUse(); used != 2 {
		t.Fatalf("CellsInUse() after expiry = %d, want 2", used)
	}
	if views := loaded.ListSurface("wall"); len(views) != 0 {
		t.Fatalf("ListSurface(wall) after expiry = %+v, want none", views)
	}
	next := mustQueue(t, loaded, "floor", "scorch-2", 1, 1)
	if next.QueuedTick != 5 || next.Expires != 6 {
		t.Fatalf("QueueDecal after thaw = %+v, want tick 5 expiring at 6", next)
	}
	if used := loaded.CellsInUse(); used != 3 {
		t.Fatalf("CellsInUse() after requeue = %d, want 3", used)
	}
	if counters := loaded.Counters(); counters.Live != 2 {
		t.Fatalf("Counters() after thaw = %+v, want two live decals", counters)
	}
}

func TestThawBoardRejectsMalformedPayload(t *testing.T) {
	b := impl.NewDecalBoard(testBoardLimits())
	mustMount(t, b, "wall", 4)
	mustQueue(t, b, "wall", "bullet-a", 3, 5)
	data, err := b.FreezeBoard()
	if err != nil {
		t.Fatalf("FreezeBoard failed: %v", err)
	}
	bad := [][]byte{nil, {}, []byte("{"), data[:len(data)/2]}
	for index, payload := range bad {
		if err := b.ThawBoard(payload); !errors.Is(err, impl.ErrBadBoard) {
			t.Fatalf("ThawBoard(payload %d) = %v, want ErrBadBoard", index, err)
		}
	}
	if surfaces := b.ListSurfaces(); len(surfaces) != 1 {
		t.Fatalf("ListSurfaces() after bad loads = %+v, want one surface", surfaces)
	}
	if view, ok := b.DecalInfo("wall", "bullet-a"); !ok || view.State != impl.DecalQueued || view.Expires != 5 {
		t.Fatalf("DecalInfo after bad loads = %+v/%v, want the untouched decal", view, ok)
	}
	if used := b.CellsInUse(); used != 3 {
		t.Fatalf("CellsInUse() after bad loads = %d, want 3", used)
	}
}

func TestConcurrentQueuesOnDistinctSurfaces(t *testing.T) {
	limits := testBoardLimits()
	limits.MaxSurfaces = 8
	b := impl.NewDecalBoard(limits)
	surfaces := []string{"s0", "s1", "s2", "s3"}
	for _, id := range surfaces {
		mustMount(t, b, id, 4)
	}
	errs := make([]error, len(surfaces))
	var wg sync.WaitGroup
	for i, id := range surfaces {
		wg.Add(1)
		go func(index int, surface string) {
			defer wg.Done()
			_, errs[index] = b.QueueDecal(surface, "hit", 1, 5)
		}(i, id)
	}
	wg.Wait()
	for i, id := range surfaces {
		if errs[i] != nil {
			t.Fatalf("QueueDecal(%q) failed: %v", id, errs[i])
		}
		view, ok := b.SurfaceInfo(id)
		if !ok || view.Live != 1 {
			t.Fatalf("SurfaceInfo(%q) = %+v/%v, want one live decal", id, view, ok)
		}
	}
	if used := b.CellsInUse(); used != 4 {
		t.Fatalf("CellsInUse() = %d, want 4", used)
	}
	if counters := b.Counters(); counters.Queues != int64(len(surfaces)) {
		t.Fatalf("Counters() = %+v, want %d queues", counters, len(surfaces))
	}
}
