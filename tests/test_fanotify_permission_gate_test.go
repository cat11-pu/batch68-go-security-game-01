package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-safety-sys-11"
)

func newPermissionGate(maxMarks, maxDepth, maxWait int) *impl.FanotifyPermissionGate {
	return impl.NewFanotifyPermissionGate(impl.PermissionConfig{
		MaxMarks:      maxMarks,
		MaxQueueDepth: maxDepth,
		MaxWaitTicks:  maxWait,
	})
}

func mustMount(t *testing.T, g *impl.FanotifyPermissionGate, mount string) {
	t.Helper()
	if err := g.CreateMount(mount); err != nil {
		t.Fatalf("CreateMount(%q) failed: %v", mount, err)
	}
}

func mustObject(t *testing.T, g *impl.FanotifyPermissionGate, mount, path string) impl.ObjectID {
	t.Helper()
	object, err := g.CreateObject(mount, path)
	if err != nil {
		t.Fatalf("CreateObject(%q, %q) failed: %v", mount, path, err)
	}
	return object
}

func mustMark(t *testing.T, g *impl.FanotifyPermissionGate, mount, path string, ops impl.OpMask) impl.MarkID {
	t.Helper()
	mark, err := g.AddMark(mount, path, ops)
	if err != nil {
		t.Fatalf("AddMark(%q, %q, %v) failed: %v", mount, path, ops, err)
	}
	return mark
}

func mustPublish(t *testing.T, g *impl.FanotifyPermissionGate, mount string) int {
	t.Helper()
	generation, err := g.PublishMarks(mount)
	if err != nil {
		t.Fatalf("PublishMarks(%q) failed: %v", mount, err)
	}
	return generation
}

func beginOpen(t *testing.T, g *impl.FanotifyPermissionGate, object impl.ObjectID, op impl.OpMask) impl.EventID {
	t.Helper()
	event, err := g.BeginOpen(object, impl.ProcInfo{PID: 4242, UID: 1000}, op)
	if err != nil {
		t.Fatalf("BeginOpen(%d, %v) failed: %v", object, op, err)
	}
	return event
}

func TestCreateMountAndObjectValidateInput(t *testing.T) {
	g := newPermissionGate(4, 4, 4)
	if err := g.CreateMount(""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty mount error = %v, want ErrInvalidRequest", err)
	}
	mustMount(t, g, "mnt-a")
	if err := g.CreateMount("mnt-a"); !errors.Is(err, impl.ErrMountExists) {
		t.Fatalf("duplicate mount error = %v, want ErrMountExists", err)
	}
	if _, err := g.CreateObject("mnt-ghost", "/data/a"); !errors.Is(err, impl.ErrMountNotFound) {
		t.Fatalf("unknown mount error = %v, want ErrMountNotFound", err)
	}
	if _, err := g.CreateObject("mnt-a", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty path error = %v, want ErrInvalidRequest", err)
	}
	mustObject(t, g, "mnt-a", "/data/a")
}

func TestCreateObjectRejectsDuplicatePath(t *testing.T) {
	g := newPermissionGate(4, 4, 4)
	mustMount(t, g, "mnt-a")
	object := mustObject(t, g, "mnt-a", "/data/a")
	if _, err := g.CreateObject("mnt-a", "/data/a"); !errors.Is(err, impl.ErrObjectExists) {
		t.Fatalf("duplicate object path error = %v, want ErrObjectExists", err)
	}
	info, err := g.LookupObject(object)
	if err != nil {
		t.Fatalf("LookupObject failed: %v", err)
	}
	if info.ID != object || info.Mount != "mnt-a" || info.Path != "/data/a" {
		t.Fatalf("object info = %+v, want handle of /data/a", info)
	}
}

func TestAddMarkValidatesInput(t *testing.T) {
	g := newPermissionGate(4, 4, 4)
	mustMount(t, g, "mnt-a")
	if _, err := g.AddMark("mnt-ghost", "/data", impl.OpRead); !errors.Is(err, impl.ErrMountNotFound) {
		t.Fatalf("unknown mount mark error = %v, want ErrMountNotFound", err)
	}
	if _, err := g.AddMark("mnt-a", "", impl.OpRead); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty mark path error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.AddMark("mnt-a", "/data", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero operation mark error = %v, want ErrInvalidRequest", err)
	}
	mustMark(t, g, "mnt-a", "/data", impl.OpRead)
	if _, err := g.AddMark("mnt-a", "/data", impl.OpRead); !errors.Is(err, impl.ErrMarkExists) {
		t.Fatalf("duplicate mark error = %v, want ErrMarkExists", err)
	}
	stats := g.Stats()
	if stats.Marks != 1 || stats.ActiveMarks != 0 {
		t.Fatalf("mark stats before publish = %+v, want one pending mark", stats)
	}
}

func TestMarkBudgetRejectsFurtherMarks(t *testing.T) {
	g := newPermissionGate(1, 4, 4)
	mustMount(t, g, "mnt-a")
	mustMark(t, g, "mnt-a", "/data", impl.OpRead)
	if _, err := g.AddMark("mnt-a", "/other", impl.OpRead); !errors.Is(err, impl.ErrMarkBudget) {
		t.Fatalf("mark over budget error = %v, want ErrMarkBudget", err)
	}
}

func TestMarkBecomesActiveOnPublish(t *testing.T) {
	g := newPermissionGate(4, 4, 4)
	mustMount(t, g, "mnt-a")
	object := mustObject(t, g, "mnt-a", "/data/a")
	mustMark(t, g, "mnt-a", "/data", impl.OpRead)
	before := beginOpen(t, g, object, impl.OpRead)
	verdict, err := g.Await(before)
	if err != nil || verdict != impl.VerdictAllowed {
		t.Fatalf("open before publish = %v/%v, want allowed without an event", verdict, err)
	}
	if stats := g.Stats(); stats.Pending != 0 {
		t.Fatalf("pending before publish = %d, want 0", stats.Pending)
	}
	if generation := mustPublish(t, g, "mnt-a"); generation != 1 {
		t.Fatalf("published generation = %d, want 1", generation)
	}
	event := beginOpen(t, g, object, impl.OpRead)
	if _, err := g.Await(event); !errors.Is(err, impl.ErrStillPending) {
		t.Fatalf("await on matched open error = %v, want ErrStillPending", err)
	}
	if stats := g.Stats(); stats.ActiveMarks != 1 || stats.Pending != 1 {
		t.Fatalf("stats after matched open = %+v, want one active mark and one pending event", stats)
	}
}

func TestMarkOperationMustOverlap(t *testing.T) {
	g := newPermissionGate(4, 4, 4)
	mustMount(t, g, "mnt-a")
	object := mustObject(t, g, "mnt-a", "/data/a")
	mustMark(t, g, "mnt-a", "/data", impl.OpWrite)
	mustPublish(t, g, "mnt-a")
	readEvent := beginOpen(t, g, object, impl.OpRead)
	if verdict, err := g.Await(readEvent); err != nil || verdict != impl.VerdictAllowed {
		t.Fatalf("read open against write mark = %v/%v, want allowed", verdict, err)
	}
	writeEvent := beginOpen(t, g, object, impl.OpWrite)
	if _, err := g.Await(writeEvent); !errors.Is(err, impl.ErrStillPending) {
		t.Fatalf("write open against write mark error = %v, want pending", err)
	}
}

func TestMarkPathPrefixBoundary(t *testing.T) {
	g := newPermissionGate(4, 4, 4)
	mustMount(t, g, "mnt-a")
	inside := mustObject(t, g, "mnt-a", "/data/x")
	outside := mustObject(t, g, "mnt-a", "/database/x")
	mustMark(t, g, "mnt-a", "/data", impl.OpRead)
	mustPublish(t, g, "mnt-a")
	event := beginOpen(t, g, inside, impl.OpRead)
	if _, err := g.Await(event); !errors.Is(err, impl.ErrStillPending) {
		t.Fatalf("inside open error = %v, want pending", err)
	}
	allowed := beginOpen(t, g, outside, impl.OpRead)
	if verdict, err := g.Await(allowed); err != nil || verdict != impl.VerdictAllowed {
		t.Fatalf("outside open = %v/%v, want allowed", verdict, err)
	}
}

func TestQueueDepthFailsClosed(t *testing.T) {
	g := newPermissionGate(4, 1, 8)
	mustMount(t, g, "mnt-a")
	first := mustObject(t, g, "mnt-a", "/d/a")
	second := mustObject(t, g, "mnt-a", "/d/b")
	mustMark(t, g, "mnt-a", "/d", impl.OpRead)
	mustPublish(t, g, "mnt-a")
	beginOpen(t, g, first, impl.OpRead)
	if _, err := g.BeginOpen(second, impl.ProcInfo{PID: 4242, UID: 1000}, impl.OpRead); !errors.Is(err, impl.ErrQueueFull) {
		t.Fatalf("full queue open error = %v, want ErrQueueFull", err)
	}
	stats := g.Stats()
	if stats.Pending != 1 || stats.Overflow != 1 {
		t.Fatalf("stats after overflow = %+v, want one pending and one overflow", stats)
	}
}

func TestRespondAllowResolvesOnlyOnce(t *testing.T) {
	g := newPermissionGate(4, 4, 4)
	mustMount(t, g, "mnt-a")
	object := mustObject(t, g, "mnt-a", "/d/a")
	mustMark(t, g, "mnt-a", "/d", impl.OpRead)
	mustPublish(t, g, "mnt-a")
	event := beginOpen(t, g, object, impl.OpRead)
	if err := g.Respond(event, true); err != nil {
		t.Fatalf("Respond allow failed: %v", err)
	}
	verdict, err := g.Await(event)
	if err != nil || verdict != impl.VerdictAllowed {
		t.Fatalf("verdict after allow = %v/%v, want allowed", verdict, err)
	}
	info, err := g.LookupEvent(event)
	if err != nil || info.Verdict != impl.VerdictAllowed {
		t.Fatalf("event after allow = %+v/%v, want allowed", info, err)
	}
	if err := g.Respond(event, false); !errors.Is(err, impl.ErrEventResolved) {
		t.Fatalf("second response error = %v, want ErrEventResolved", err)
	}
	stats := g.Stats()
	if stats.Pending != 0 || stats.Allowed != 1 {
		t.Fatalf("stats after allow = %+v, want zero pending and one allowed", stats)
	}
}

func TestRespondDenyResolvesEvent(t *testing.T) {
	g := newPermissionGate(4, 4, 4)
	mustMount(t, g, "mnt-a")
	object := mustObject(t, g, "mnt-a", "/d/a")
	mustMark(t, g, "mnt-a", "/d", impl.OpRead)
	mustPublish(t, g, "mnt-a")
	event := beginOpen(t, g, object, impl.OpRead)
	if err := g.Respond(event, false); err != nil {
		t.Fatalf("Respond deny failed: %v", err)
	}
	verdict, err := g.Await(event)
	if err != nil || verdict != impl.VerdictDenied {
		t.Fatalf("verdict after deny = %v/%v, want denied", verdict, err)
	}
	if stats := g.Stats(); stats.Denied != 1 || stats.Pending != 0 {
		t.Fatalf("stats after deny = %+v, want one denied event", stats)
	}
}

func TestDeadlineExpiryDeniesPendingEvent(t *testing.T) {
	g := newPermissionGate(4, 4, 2)
	mustMount(t, g, "mnt-a")
	object := mustObject(t, g, "mnt-a", "/d/a")
	mustMark(t, g, "mnt-a", "/d", impl.OpRead)
	mustPublish(t, g, "mnt-a")
	event := beginOpen(t, g, object, impl.OpRead)
	expired, err := g.AdvanceClock(1)
	if err != nil || expired != 0 {
		t.Fatalf("first clock advance = %d/%v, want no expiry", expired, err)
	}
	if _, err := g.Await(event); !errors.Is(err, impl.ErrStillPending) {
		t.Fatalf("event expired early: %v", err)
	}
	expired, err = g.AdvanceClock(1)
	if err != nil || expired != 1 {
		t.Fatalf("second clock advance = %d/%v, want one expiry", expired, err)
	}
	verdict, err := g.Await(event)
	if err != nil || verdict != impl.VerdictDenied {
		t.Fatalf("verdict after deadline = %v/%v, want denied", verdict, err)
	}
	if err := g.Respond(event, true); !errors.Is(err, impl.ErrEventResolved) {
		t.Fatalf("response after expiry error = %v, want ErrEventResolved", err)
	}
	if stats := g.Stats(); stats.Expired != 1 || stats.Pending != 0 {
		t.Fatalf("stats after expiry = %+v, want one expired event", stats)
	}
}

func TestStaleGenerationResponseDenies(t *testing.T) {
	g := newPermissionGate(4, 4, 8)
	mustMount(t, g, "mnt-a")
	object := mustObject(t, g, "mnt-a", "/d/a")
	mustMark(t, g, "mnt-a", "/d", impl.OpRead)
	mustPublish(t, g, "mnt-a")
	event := beginOpen(t, g, object, impl.OpRead)
	if generation := mustPublish(t, g, "mnt-a"); generation != 2 {
		t.Fatalf("second published generation = %d, want 2", generation)
	}
	if err := g.Respond(event, true); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale generation response error = %v, want ErrStaleGeneration", err)
	}
	verdict, err := g.Await(event)
	if err != nil || verdict != impl.VerdictDenied {
		t.Fatalf("stale event verdict = %v/%v, want denied", verdict, err)
	}
	if stats := g.Stats(); stats.Denied != 1 {
		t.Fatalf("denied count after stale response = %d, want 1", stats.Denied)
	}
}

func TestCloseListenerFailsPendingEvents(t *testing.T) {
	g := newPermissionGate(4, 4, 8)
	mustMount(t, g, "mnt-a")
	object := mustObject(t, g, "mnt-a", "/d/a")
	mustMark(t, g, "mnt-a", "/d", impl.OpRead)
	mustPublish(t, g, "mnt-a")
	event := beginOpen(t, g, object, impl.OpRead)
	if err := g.CloseListener(); err != nil {
		t.Fatalf("CloseListener failed: %v", err)
	}
	verdict, err := g.Await(event)
	if err != nil || verdict != impl.VerdictDenied {
		t.Fatalf("verdict after listener close = %v/%v, want denied", verdict, err)
	}
	if err := g.Respond(event, true); !errors.Is(err, impl.ErrEventResolved) {
		t.Fatalf("response after listener close error = %v, want ErrEventResolved", err)
	}
	if _, err := g.BeginOpen(object, impl.ProcInfo{PID: 4242, UID: 1000}, impl.OpRead); !errors.Is(err, impl.ErrListenerClosed) {
		t.Fatalf("open after listener close error = %v, want ErrListenerClosed", err)
	}
	if stats := g.Stats(); stats.Closed != 1 || stats.Pending != 0 {
		t.Fatalf("stats after close = %+v, want one close and no pending events", stats)
	}
}

func TestRenameObjectKeepsHandleAndUniquePath(t *testing.T) {
	g := newPermissionGate(4, 4, 4)
	mustMount(t, g, "mnt-a")
	object := mustObject(t, g, "mnt-a", "/d/a")
	if err := g.RenameObject(object, "/d/b"); err != nil {
		t.Fatalf("RenameObject failed: %v", err)
	}
	info, err := g.LookupObject(object)
	if err != nil {
		t.Fatalf("LookupObject failed: %v", err)
	}
	if info.ID != object || info.Path != "/d/b" {
		t.Fatalf("object after rename = %+v, want handle %d at /d/b", info, object)
	}
	mustObject(t, g, "mnt-a", "/d/c")
	if err := g.RenameObject(object, "/d/c"); !errors.Is(err, impl.ErrObjectExists) {
		t.Fatalf("rename onto existing path error = %v, want ErrObjectExists", err)
	}
	if err := g.RenameObject(999, "/d/z"); !errors.Is(err, impl.ErrObjectNotFound) {
		t.Fatalf("rename unknown object error = %v, want ErrObjectNotFound", err)
	}
}

func TestSnapshotRestoreKeepsPendingEvent(t *testing.T) {
	g := newPermissionGate(4, 4, 2)
	mustMount(t, g, "mnt-a")
	object := mustObject(t, g, "mnt-a", "/d/a")
	mustMark(t, g, "mnt-a", "/d", impl.OpRead)
	mustPublish(t, g, "mnt-a")
	event := beginOpen(t, g, object, impl.OpRead)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPermissionGate(4, 4, 2)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	info, err := restored.LookupEvent(event)
	if err != nil {
		t.Fatalf("LookupEvent after restore failed: %v", err)
	}
	if info.Verdict != impl.VerdictPending || info.Path != "/d/a" || info.MarkGeneration != 1 {
		t.Fatalf("restored event = %+v, want pending event of generation 1", info)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	expired, err := restored.AdvanceClock(2)
	if err != nil || expired != 1 {
		t.Fatalf("clock advance after restore = %d/%v, want one expiry", expired, err)
	}
	verdict, err := restored.Await(event)
	if err != nil || verdict != impl.VerdictDenied {
		t.Fatalf("restored event verdict = %v/%v, want denied", verdict, err)
	}
	before := restored.Stats()
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if restored.Stats() != before {
		t.Fatalf("stats changed after rejected restore: %+v, want %+v", restored.Stats(), before)
	}
}
