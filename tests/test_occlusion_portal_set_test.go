package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-occlusion-portal-set"
)

func testPortalConfig() impl.Config {
	return impl.Config{
		MaxRooms:   6,
		MaxDoors:   8,
		MaxVisible: 16,
		MaxScan:    32,
	}
}

func newPortalSet(t *testing.T) *impl.PortalOcclusionSet {
	t.Helper()
	return impl.NewPortalOcclusionSet(testPortalConfig())
}

func addRoom(t *testing.T, portals *impl.PortalOcclusionSet, room string) impl.RoomView {
	t.Helper()
	view, err := portals.RegisterRoom(room)
	if err != nil {
		t.Fatalf("RegisterRoom(%s): %v", room, err)
	}
	return view
}

func addDoor(t *testing.T, portals *impl.PortalOcclusionSet, door, a, b string) impl.DoorView {
	t.Helper()
	view, err := portals.RegisterDoor(door, a, b)
	if err != nil {
		t.Fatalf("RegisterDoor(%s, %s, %s): %v", door, a, b, err)
	}
	return view
}

func openDoor(t *testing.T, portals *impl.PortalOcclusionSet, door string, generation uint64) impl.DoorView {
	t.Helper()
	view, err := portals.OpenDoor(door, generation)
	if err != nil {
		t.Fatalf("OpenDoor(%s, %d): %v", door, generation, err)
	}
	return view
}

func closeDoor(t *testing.T, portals *impl.PortalOcclusionSet, door string, generation uint64) impl.DoorView {
	t.Helper()
	view, err := portals.CloseDoor(door, generation)
	if err != nil {
		t.Fatalf("CloseDoor(%s, %d): %v", door, generation, err)
	}
	return view
}

func computeSet(t *testing.T, portals *impl.PortalOcclusionSet, camera, room string) impl.SetView {
	t.Helper()
	view, err := portals.ComputeSet(camera, room)
	if err != nil {
		t.Fatalf("ComputeSet(%s, %s): %v", camera, room, err)
	}
	return view
}

func commitSet(t *testing.T, portals *impl.PortalOcclusionSet, camera string, token uint64) impl.SetReport {
	t.Helper()
	report, err := portals.CommitSet(camera, token)
	if err != nil {
		t.Fatalf("CommitSet(%s, %d): %v", camera, token, err)
	}
	checkScanned(t, report.Scanned, portals.Config().MaxScan)
	return report
}

func querySet(t *testing.T, portals *impl.PortalOcclusionSet, camera string) impl.SetSummary {
	t.Helper()
	summary, err := portals.QuerySet(camera)
	if err != nil {
		t.Fatalf("QuerySet(%s): %v", camera, err)
	}
	checkScanned(t, summary.Scanned, portals.Config().MaxScan)
	return summary
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func wantStrings(t *testing.T, what string, got, want []string) {
	t.Helper()
	if want == nil {
		if len(got) != 0 {
			t.Fatalf("%s = %v, want none", what, got)
		}
		return
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewPortalSetReportsEmptyState(t *testing.T) {
	portals := impl.NewPortalOcclusionSet(testPortalConfig())
	if got := portals.Config(); got != testPortalConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testPortalConfig())
	}
	if got := portals.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := portals.Rooms(); len(got) != 0 {
		t.Fatalf("Rooms() = %v, want none", got)
	}
	if got := portals.RoomCount(); got != 0 {
		t.Fatalf("RoomCount() = %d, want 0", got)
	}
	if view, ok := portals.Room("hall"); ok || view.Room != "" {
		t.Fatalf("Room(hall) = %+v/%v, want an unknown room", view, ok)
	}
	if got := portals.Doors(); len(got) != 0 {
		t.Fatalf("Doors() = %v, want none", got)
	}
	if got := portals.DoorCount(); got != 0 {
		t.Fatalf("DoorCount() = %d, want 0", got)
	}
	if view, ok := portals.Door("d-1"); ok || view.Door != "" {
		t.Fatalf("Door(d-1) = %+v/%v, want an unknown door", view, ok)
	}
	if view, ok := portals.OpenSet("cam-1"); ok || view.Camera != "" {
		t.Fatalf("OpenSet(cam-1) = %+v/%v, want no set", view, ok)
	}
	if view, ok := portals.SetOf("cam-1"); ok || view.Camera != "" {
		t.Fatalf("SetOf(cam-1) = %+v/%v, want no set", view, ok)
	}
	if got := portals.VisibleRooms("cam-1"); len(got) != 0 {
		t.Fatalf("VisibleRooms(cam-1) = %v, want none", got)
	}
	if got := portals.PublishedSets(); len(got) != 0 {
		t.Fatalf("PublishedSets() = %v, want none", got)
	}
	if got := portals.SetCount(); got != 0 {
		t.Fatalf("SetCount() = %d, want 0", got)
	}
	if got := portals.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := portals.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := portals.LastDoor(); got != (impl.DoorView{}) {
		t.Fatalf("LastDoor() = %+v, want zero", got)
	}
	if got := portals.LastSet(); got != (impl.SetReport{}) {
		t.Fatalf("LastSet() = %+v, want zero", got)
	}
	if err := portals.Validate(); err != nil {
		t.Fatalf("Validate() on an empty portal set: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	portals := newPortalSet(t)
	addRoom(t, portals, "hall")
	addRoom(t, portals, "side")
	addDoor(t, portals, "d-1", "hall", "side")
	tight := testPortalConfig()
	tight.MaxRooms = 1
	if err := portals.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the registered rooms = %v, want ErrConfig", err)
	}
	if got := portals.Config(); got != testPortalConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	wide := impl.Config{MaxRooms: 8, MaxDoors: 10, MaxVisible: 24, MaxScan: 40}
	if err := portals.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := portals.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if err := portals.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := wide
	negative.MaxVisible = -1
	if err := portals.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative visible cap = %v, want ErrConfig", err)
	}
	if err := portals.Configure(testPortalConfig()); err != nil {
		t.Fatalf("Configure back to the test bounds: %v", err)
	}
	if got := portals.Stats(); got.Rejected != 3 || got.Rooms != 2 || got.Doors != 1 || got.Revision != 0 {
		t.Fatalf("Stats() = %+v, want two rooms, one door and three rejections", got)
	}
	if got := portals.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want declarations and configures to leave it at 0", got)
	}
	if err := portals.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterRoomsAndDoors(t *testing.T) {
	portals := newPortalSet(t)
	addRoom(t, portals, "hall")
	addRoom(t, portals, "side")
	addRoom(t, portals, "vault")
	addDoor(t, portals, "d-1", "hall", "side")
	addDoor(t, portals, "d-2", "side", "vault")
	if got := portals.RoomCount(); got != 3 {
		t.Fatalf("RoomCount() = %d, want 3", got)
	}
	wantStrings(t, "Rooms()", portals.Rooms(), []string{"hall", "side", "vault"})
	if view, ok := portals.Room("side"); !ok || view != (impl.RoomView{Room: "side", Doors: 2}) {
		t.Fatalf("Room(side) = %+v/%v, want two incident doors", view, ok)
	}
	if got := portals.DoorCount(); got != 2 {
		t.Fatalf("DoorCount() = %d, want 2", got)
	}
	wantStrings(t, "Doors()", portals.Doors(), []string{"d-1", "d-2"})
	if view, ok := portals.Door("d-1"); !ok || view != (impl.DoorView{
		Door: "d-1", A: "hall", B: "side", Open: false, Generation: 0, Revision: 0,
	}) {
		t.Fatalf("Door(d-1) = %+v/%v, want a closed door", view, ok)
	}
	if _, err := portals.RegisterRoom(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterRoom with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := portals.RegisterRoom("hall"); !errors.Is(err, impl.ErrDuplicateRoom) {
		t.Fatalf("repeated RegisterRoom = %v, want ErrDuplicateRoom", err)
	}
	if _, err := portals.RegisterDoor("d-9", "hall", "ghost"); !errors.Is(err, impl.ErrUnknownRoom) {
		t.Fatalf("RegisterDoor with an unknown room = %v, want ErrUnknownRoom", err)
	}
	if _, err := portals.RegisterDoor("d-9", "hall", "hall"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterDoor with both ends in one room = %v, want ErrArgument", err)
	}
	if _, err := portals.RegisterDoor("d-1", "hall", "vault"); !errors.Is(err, impl.ErrDuplicateDoor) {
		t.Fatalf("repeated RegisterDoor = %v, want ErrDuplicateDoor", err)
	}
	if got := portals.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	small := impl.NewPortalOcclusionSet(impl.Config{MaxRooms: 2, MaxDoors: 2, MaxVisible: 4, MaxScan: 16})
	addRoom(t, small, "a")
	addRoom(t, small, "b")
	addDoor(t, small, "x1", "a", "b")
	addDoor(t, small, "x2", "a", "b")
	if _, err := small.RegisterDoor("x3", "a", "b"); !errors.Is(err, impl.ErrDoorLimit) {
		t.Fatalf("RegisterDoor past the door cap = %v, want ErrDoorLimit", err)
	}
	if err := portals.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestOpenDoorPublishesVisibleSet(t *testing.T) {
	portals := newPortalSet(t)
	addRoom(t, portals, "hall")
	addRoom(t, portals, "side")
	addDoor(t, portals, "d-1", "hall", "side")
	if view := openDoor(t, portals, "d-1", 0); view != (impl.DoorView{
		Door: "d-1", A: "hall", B: "side", Open: true, Generation: 1, Revision: 1,
	}) {
		t.Fatalf("OpenDoor(d-1, 0) = %+v, want an open door at generation 1", view)
	}
	if got := portals.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	if view := computeSet(t, portals, "cam-1", "hall"); view != (impl.SetView{
		Camera: "cam-1", Room: "hall", Set: 1, Generation: 1, Rooms: 2, Open: true, Revision: 2,
	}) {
		t.Fatalf("ComputeSet(cam-1, hall) = %+v, want two visible rooms", view)
	}
	if view, ok := portals.OpenSet("cam-1"); !ok || view.Set != 1 || !view.Open {
		t.Fatalf("OpenSet(cam-1) = %+v/%v, want the started set", view, ok)
	}
	report := commitSet(t, portals, "cam-1", 1)
	report.Scanned = 0
	if report != (impl.SetReport{
		Camera: "cam-1", Set: 1, Generation: 1, Published: true, Rooms: 2, Revision: 3,
	}) {
		t.Fatalf("CommitSet(cam-1, 1) = %+v, want a published two-room set", report)
	}
	if summary, ok := portals.SetOf("cam-1"); !ok || summary != (impl.SetSummary{
		Camera: "cam-1", Room: "hall", Set: 1, Generation: 1, Rooms: 2, Revision: 3,
	}) {
		t.Fatalf("SetOf(cam-1) = %+v/%v, want the published set", summary, ok)
	}
	wantStrings(t, "VisibleRooms(cam-1)", portals.VisibleRooms("cam-1"), []string{"hall", "side"})
	wantStrings(t, "PublishedSets()", portals.PublishedSets(), []string{"cam-1"})
	if got := portals.SetCount(); got != 1 {
		t.Fatalf("SetCount() = %d, want 1", got)
	}
	query := querySet(t, portals, "cam-1")
	query.Scanned = 0
	if query != (impl.SetSummary{
		Camera: "cam-1", Room: "hall", Set: 1, Generation: 1, Rooms: 2, Revision: 3,
	}) {
		t.Fatalf("QuerySet(cam-1) = %+v, want the current set without a recompute", query)
	}
	if got := portals.Summary(); got != (impl.Summary{
		Rooms: 2, Doors: 1, OpenDoors: 1, Cameras: 1, Published: 1, Visible: 2, Revision: 3,
	}) {
		t.Fatalf("Summary() = %+v, want one published two-room set", got)
	}
	if got := portals.Stats().Commits; got != 1 {
		t.Fatalf("Stats().Commits = %d, want 1", got)
	}
	if err := portals.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestClosedDoorKeepsRoomsApart(t *testing.T) {
	portals := newPortalSet(t)
	addRoom(t, portals, "hall")
	addRoom(t, portals, "side")
	addDoor(t, portals, "d-1", "hall", "side")
	view := computeSet(t, portals, "cam-1", "hall")
	if view.Rooms != 1 || view.Generation != 0 {
		t.Fatalf("ComputeSet(cam-1, hall) = %+v, want one visible room", view)
	}
	report := commitSet(t, portals, "cam-1", view.Set)
	if report.Rooms != 1 || !report.Published {
		t.Fatalf("CommitSet(cam-1) = %+v, want one published room", report)
	}
	wantStrings(t, "VisibleRooms(cam-1)", portals.VisibleRooms("cam-1"), []string{"hall"})
	if got := portals.Summary().Visible; got != 1 {
		t.Fatalf("Summary().Visible = %d, want 1", got)
	}
	if err := portals.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTwoCamerasSharePortalGraph(t *testing.T) {
	portals := newPortalSet(t)
	addRoom(t, portals, "r-1")
	addRoom(t, portals, "r-2")
	addRoom(t, portals, "r-3")
	addDoor(t, portals, "d-1", "r-1", "r-2")
	addDoor(t, portals, "d-2", "r-2", "r-3")
	openDoor(t, portals, "d-1", 0)
	openDoor(t, portals, "d-2", 1)
	first := computeSet(t, portals, "cam-1", "r-1")
	if first.Rooms != 3 || first.Generation != 2 {
		t.Fatalf("ComputeSet(cam-1) = %+v, want three rooms at generation 2", first)
	}
	commitSet(t, portals, "cam-1", first.Set)
	second := computeSet(t, portals, "cam-2", "r-2")
	if second.Rooms != 3 || second.Set == first.Set {
		t.Fatalf("ComputeSet(cam-2) = %+v, want a fresh three-room set", second)
	}
	commitSet(t, portals, "cam-2", second.Set)
	wantStrings(t, "PublishedSets()", portals.PublishedSets(), []string{"cam-1", "cam-2"})
	if got := portals.SetCount(); got != 2 {
		t.Fatalf("SetCount() = %d, want 2", got)
	}
	if got := portals.Summary(); got != (impl.Summary{
		Rooms: 3, Doors: 2, OpenDoors: 2, Cameras: 2, Published: 2, Visible: 6, Revision: 6,
	}) {
		t.Fatalf("Summary() = %+v, want two published three-room sets", got)
	}
	if err := portals.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAbortSetKeepsPublishedSet(t *testing.T) {
	portals := newPortalSet(t)
	addRoom(t, portals, "hall")
	addRoom(t, portals, "side")
	addDoor(t, portals, "d-1", "hall", "side")
	first := computeSet(t, portals, "cam-1", "hall")
	commitSet(t, portals, "cam-1", first.Set)
	second := computeSet(t, portals, "cam-1", "side")
	report, err := portals.AbortSet("cam-1", second.Set)
	if err != nil {
		t.Fatalf("AbortSet(cam-1, %d): %v", second.Set, err)
	}
	report.Scanned = 0
	if report != (impl.SetReport{
		Camera: "cam-1", Set: second.Set, Generation: 0, Rooms: 1, Revision: 4,
	}) {
		t.Fatalf("AbortSet(cam-1) = %+v, want the started set dropped", report)
	}
	if summary, ok := portals.SetOf("cam-1"); !ok || summary.Set != first.Set || summary.Room != "hall" {
		t.Fatalf("SetOf(cam-1) after the abort = %+v/%v, want the first set kept", summary, ok)
	}
	if _, ok := portals.OpenSet("cam-1"); ok {
		t.Fatalf("OpenSet(cam-1) after the abort still reports a set")
	}
	if got := portals.Summary(); got != (impl.Summary{
		Rooms: 2, Doors: 1, Cameras: 1, Published: 1, Visible: 2, Revision: 4,
	}) {
		t.Fatalf("Summary() = %+v, want the published set kept", got)
	}
	if got := portals.Stats().Aborts; got != 1 {
		t.Fatalf("Stats().Aborts = %d, want 1", got)
	}
	if err := portals.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCloseDoorThenComputeAgain(t *testing.T) {
	portals := newPortalSet(t)
	addRoom(t, portals, "hall")
	addRoom(t, portals, "side")
	addDoor(t, portals, "d-1", "hall", "side")
	openDoor(t, portals, "d-1", 0)
	first := computeSet(t, portals, "cam-1", "hall")
	commitSet(t, portals, "cam-1", first.Set)
	if view := closeDoor(t, portals, "d-1", 1); !view.Open || view.Generation != 2 {
		t.Fatalf("CloseDoor(d-1, 1) = %+v, want a closed door at generation 2", view)
	}
	second := computeSet(t, portals, "cam-1", "hall")
	if second.Rooms != 1 || second.Generation != 2 {
		t.Fatalf("ComputeSet(cam-1) after the close = %+v, want one room at generation 2", second)
	}
	report := commitSet(t, portals, "cam-1", second.Set)
	if report.Rooms != 1 || !report.Published || report.Generation != 2 {
		t.Fatalf("CommitSet(cam-1) = %+v, want the one-room set republished", report)
	}
	wantStrings(t, "VisibleRooms(cam-1)", portals.VisibleRooms("cam-1"), []string{"hall"})
	if got := portals.Summary().Revision; got != 6 {
		t.Fatalf("Summary().Revision = %d, want 6", got)
	}
	if err := portals.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedRoomsAndDoors(t *testing.T) {
	portals := newPortalSet(t)
	portals.RegisterRoom("hall")
	addRoom(t, portals, "side")
	addDoor(t, portals, "d-1", "hall", "side")
	if _, err := portals.RegisterRoom("hall"); !errors.Is(err, impl.ErrDuplicateRoom) {
		t.Fatalf("repeated RegisterRoom = %v, want ErrDuplicateRoom", err)
	}
	if _, err := portals.RegisterDoor("d-2", "hall", "ghost"); !errors.Is(err, impl.ErrUnknownRoom) {
		t.Fatalf("RegisterDoor with an unknown room = %v, want ErrUnknownRoom", err)
	}
	if _, err := portals.RegisterDoor("d-2", "side", "side"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterDoor with both ends in one room = %v, want ErrArgument", err)
	}
	if _, err := portals.RegisterDoor("d-1", "hall", "side"); !errors.Is(err, impl.ErrDuplicateDoor) {
		t.Fatalf("repeated RegisterDoor = %v, want ErrDuplicateDoor", err)
	}
	if got := portals.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if got := portals.RoomCount(); got != 2 {
		t.Fatalf("RoomCount() = %d, want 2", got)
	}
	if got := portals.DoorCount(); got != 1 {
		t.Fatalf("DoorCount() = %d, want 1", got)
	}
	if err := portals.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSets(t *testing.T) {
	portals := newPortalSet(t)
	addRoom(t, portals, "r-1")
	addRoom(t, portals, "r-2")
	addDoor(t, portals, "d-1", "r-1", "r-2")
	if _, err := portals.ComputeSet("", "r-1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ComputeSet with an empty camera = %v, want ErrArgument", err)
	}
	if _, err := portals.ComputeSet("cam-1", "ghost"); !errors.Is(err, impl.ErrUnknownRoom) {
		t.Fatalf("ComputeSet from an unknown room = %v, want ErrUnknownRoom", err)
	}
	view := computeSet(t, portals, "cam-1", "r-1")
	if _, err := portals.ComputeSet("cam-1", "r-1"); !errors.Is(err, impl.ErrSetOpen) {
		t.Fatalf("ComputeSet while a set is open = %v, want ErrSetOpen", err)
	}
	if _, err := portals.CommitSet("cam-1", view.Set+1); !errors.Is(err, impl.ErrStaleToken) {
		t.Fatalf("CommitSet with a wrong token = %v, want ErrStaleToken", err)
	}
	commitSet(t, portals, "cam-1", view.Set)
	if _, err := portals.CommitSet("cam-1", view.Set); !errors.Is(err, impl.ErrNoSet) {
		t.Fatalf("CommitSet after the set closed = %v, want ErrNoSet", err)
	}
	if _, err := portals.QuerySet("ghost"); !errors.Is(err, impl.ErrUnknownCamera) {
		t.Fatalf("QuerySet for an unknown camera = %v, want ErrUnknownCamera", err)
	}
	if _, err := portals.AbortSet("cam-1", view.Set); !errors.Is(err, impl.ErrNoSet) {
		t.Fatalf("AbortSet after the set closed = %v, want ErrNoSet", err)
	}
	if _, err := portals.AbortSet("ghost", 1); !errors.Is(err, impl.ErrNoSet) {
		t.Fatalf("AbortSet for an unknown camera = %v, want ErrNoSet", err)
	}
	if err := portals.DropSet("ghost"); !errors.Is(err, impl.ErrUnknownCamera) {
		t.Fatalf("DropSet for an unknown camera = %v, want ErrUnknownCamera", err)
	}
	if got := portals.Stats().Rejected; got != 9 {
		t.Fatalf("Stats().Rejected = %d, want 9", got)
	}
	if got := portals.SetCount(); got != 1 {
		t.Fatalf("SetCount() = %d, want the accepted set kept", got)
	}
	if err := portals.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedDoorChanges(t *testing.T) {
	portals := newPortalSet(t)
	addRoom(t, portals, "r-1")
	addRoom(t, portals, "r-2")
	addDoor(t, portals, "d-1", "r-1", "r-2")
	if _, err := portals.OpenDoor("ghost", 0); !errors.Is(err, impl.ErrUnknownDoor) {
		t.Fatalf("OpenDoor for an unknown door = %v, want ErrUnknownDoor", err)
	}
	if _, err := portals.CloseDoor("d-1", 0); !errors.Is(err, impl.ErrDoorClosed) {
		t.Fatalf("CloseDoor on a closed door = %v, want ErrDoorClosed", err)
	}
	openDoor(t, portals, "d-1", 0)
	if _, err := portals.OpenDoor("d-1", 1); !errors.Is(err, impl.ErrDoorOpen) {
		t.Fatalf("OpenDoor on an open door = %v, want ErrDoorOpen", err)
	}
	closeDoor(t, portals, "d-1", 1)
	if got := portals.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if got := portals.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want two accepted changes", got)
	}
	if view, ok := portals.Door("d-1"); !ok || view.Open || view.Generation != 2 {
		t.Fatalf("Door(d-1) = %+v/%v, want it closed at generation 2", view, ok)
	}
	if err := portals.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRoomDoorAndVisibleQuotas(t *testing.T) {
	portals := impl.NewPortalOcclusionSet(impl.Config{
		MaxRooms:   3,
		MaxDoors:   2,
		MaxVisible: 2,
		MaxScan:    16,
	})
	addRoom(t, portals, "r-1")
	addRoom(t, portals, "r-2")
	addRoom(t, portals, "r-3")
	if _, err := portals.RegisterRoom("r-4"); !errors.Is(err, impl.ErrRoomLimit) {
		t.Fatalf("RegisterRoom past the room cap = %v, want ErrRoomLimit", err)
	}
	addDoor(t, portals, "d-1", "r-1", "r-2")
	addDoor(t, portals, "d-2", "r-2", "r-3")
	if _, err := portals.RegisterDoor("d-3", "r-1", "r-3"); !errors.Is(err, impl.ErrDoorLimit) {
		t.Fatalf("RegisterDoor past the door cap = %v, want ErrDoorLimit", err)
	}
	openDoor(t, portals, "d-1", 0)
	openDoor(t, portals, "d-2", 1)
	if _, err := portals.ComputeSet("cam-1", "r-1"); !errors.Is(err, impl.ErrVisibleLimit) {
		t.Fatalf("ComputeSet above the visible cap = %v, want ErrVisibleLimit", err)
	}
	if _, ok := portals.OpenSet("cam-1"); ok {
		t.Fatalf("OpenSet(cam-1) reports a set after the visible-cap rejection")
	}
	if got := portals.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	closeDoor(t, portals, "d-2", 2)
	view := computeSet(t, portals, "cam-1", "r-1")
	if view.Rooms != 2 {
		t.Fatalf("ComputeSet(cam-1) after the close = %+v, want two visible rooms", view)
	}
	if err := portals.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTraversalAndScanBudget(t *testing.T) {
	portals := newPortalSet(t)
	addRoom(t, portals, "r-1")
	addRoom(t, portals, "r-2")
	addDoor(t, portals, "d-1", "r-1", "r-2")
	openDoor(t, portals, "d-1", 0)
	view := computeSet(t, portals, "cam-1", "r-1")
	if view.Rooms > testPortalConfig().MaxVisible {
		t.Fatalf("ComputeSet reported %d rooms, want at most %d", view.Rooms, testPortalConfig().MaxVisible)
	}
	report := commitSet(t, portals, "cam-1", view.Set)
	if report.Rooms != 2 {
		t.Fatalf("CommitSet(cam-1) = %+v, want two rooms", report)
	}
	query := querySet(t, portals, "cam-1")
	if query.Recomputed {
		t.Fatalf("QuerySet(cam-1) recomputed without a door change")
	}
	if query.Rooms != 2 || query.Generation != 1 {
		t.Fatalf("QuerySet(cam-1) = %+v, want the two-room published set", query)
	}
	stats := portals.Stats()
	if stats.Scanned < 1 || stats.Scanned > testPortalConfig().MaxScan {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", stats.Scanned, testPortalConfig().MaxScan)
	}
	if stats.Visible != 2 {
		t.Fatalf("Stats().Visible = %d, want 2", stats.Visible)
	}
	if err := portals.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	source := newPortalSet(t)
	addRoom(t, source, "hall")
	addRoom(t, source, "side")
	addRoom(t, source, "vault")
	addDoor(t, source, "d-1", "hall", "side")
	addDoor(t, source, "d-2", "side", "vault")
	openDoor(t, source, "d-1", 0)
	openDoor(t, source, "d-2", 1)
	view := computeSet(t, source, "cam-1", "hall")
	commitSet(t, source, "cam-1", view.Set)
	wantSummary := source.Summary()
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewPortalOcclusionSet(impl.Config{MaxRooms: 10, MaxDoors: 10, MaxVisible: 24, MaxScan: 50})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testPortalConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testPortalConfig())
	}
	if got := fresh.Generation(); got != 2 {
		t.Fatalf("Generation() after restore = %d, want 2", got)
	}
	if got := fresh.RoomCount(); got != 3 {
		t.Fatalf("RoomCount() after restore = %d, want 3", got)
	}
	if got := fresh.DoorCount(); got != 2 {
		t.Fatalf("DoorCount() after restore = %d, want 2", got)
	}
	if view, ok := fresh.Door("d-1"); !ok || !view.Open {
		t.Fatalf("Door(d-1) after restore = %+v/%v, want it open", view, ok)
	}
	if summary, ok := fresh.SetOf("cam-1"); !ok || summary.Generation != 2 || summary.Rooms != 3 {
		t.Fatalf("SetOf(cam-1) after restore = %+v/%v, want the three-room set", summary, ok)
	}
	wantStrings(t, "VisibleRooms(cam-1) after restore", fresh.VisibleRooms("cam-1"), []string{"hall", "side", "vault"})
	if got := fresh.Summary(); got != wantSummary {
		t.Fatalf("Summary() after restore = %+v, want %+v", got, wantSummary)
	}
	query := querySet(t, fresh, "cam-1")
	if query.Recomputed || query.Rooms != 3 || query.Generation != 2 {
		t.Fatalf("QuerySet(cam-1) after restore = %+v, want the snapshot set", query)
	}
	closeDoor(t, fresh, "d-1", 2)
	second := computeSet(t, fresh, "cam-1", "hall")
	if second.Rooms != 1 {
		t.Fatalf("ComputeSet(cam-1) after the close = %+v, want one visible room", second)
	}
	commitSet(t, fresh, "cam-1", second.Set)
	if got := fresh.Generation(); got != 3 {
		t.Fatalf("Generation() after the close = %d, want 3", got)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-portal-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		wantStrings(t, "VisibleRooms(cam-1) after a rejected payload", fresh.VisibleRooms("cam-1"), []string{"hall"})
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := fresh.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 3", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelComputesOnDistinctCameras(t *testing.T) {
	portals := newPortalSet(t)
	for i := 0; i < 6; i++ {
		addRoom(t, portals, "r-"+string(rune('0'+i)))
	}
	for i := 0; i < 5; i++ {
		addDoor(t, portals, "d-"+string(rune('0'+i)),
			"r-"+string(rune('0'+i)), "r-"+string(rune('1'+i)))
	}
	for i := 0; i < 5; i++ {
		openDoor(t, portals, "d-"+string(rune('0'+i)), uint64(i))
	}
	var wg sync.WaitGroup
	failures := make(chan error, 6)
	tokens := make([]uint64, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			camera := "cam-" + string(rune('0'+index))
			view, err := portals.ComputeSet(camera, "r-0")
			if err != nil {
				failures <- err
				return
			}
			tokens[index] = view.Set
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("ComputeSet: %v", err)
	}
	var commitWG sync.WaitGroup
	commitFailures := make(chan error, 6)
	for i := 0; i < 6; i++ {
		commitWG.Add(1)
		go func(index int) {
			defer commitWG.Done()
			camera := "cam-" + string(rune('0'+index))
			if _, err := portals.CommitSet(camera, tokens[index]); err != nil {
				commitFailures <- err
			}
		}(i)
	}
	commitWG.Wait()
	close(commitFailures)
	for err := range commitFailures {
		t.Fatalf("CommitSet: %v", err)
	}
	if got := portals.SetCount(); got != 6 {
		t.Fatalf("SetCount() = %d, want 6", got)
	}
	if got := portals.Stats().Commits; got != 6 {
		t.Fatalf("Stats().Commits = %d, want 6", got)
	}
	if got := portals.Summary().Visible; got != 36 {
		t.Fatalf("Summary().Visible = %d, want 36", got)
	}
	if err := portals.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
