package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-spectator-camera-rebase"
)

func testCameraConfig() impl.Config {
	return impl.Config{
		MaxCameras:   6,
		MaxTargets:   6,
		MaxFollowers: 4,
		MaxScan:      16,
	}
}

func newCameras(t *testing.T) *impl.SpectatorCameraRebase {
	t.Helper()
	return impl.NewSpectatorCameraRebase(testCameraConfig())
}

func registerTarget(t *testing.T, ledger *impl.SpectatorCameraRebase, target string, x, y, z int64) impl.TargetView {
	t.Helper()
	view, err := ledger.RegisterTarget(target, x, y, z)
	if err != nil {
		t.Fatalf("RegisterTarget(%s): %v", target, err)
	}
	return view
}

func joinCamera(t *testing.T, ledger *impl.SpectatorCameraRebase, camera string) impl.CameraView {
	t.Helper()
	view, err := ledger.JoinCamera(camera)
	if err != nil {
		t.Fatalf("JoinCamera(%s): %v", camera, err)
	}
	return view
}

func followTarget(t *testing.T, ledger *impl.SpectatorCameraRebase, camera, target string, generation uint64) impl.FollowReceipt {
	t.Helper()
	receipt, err := ledger.Follow(camera, target, generation)
	if err != nil {
		t.Fatalf("Follow(%s, %s, %d): %v", camera, target, generation, err)
	}
	return receipt
}

func releaseCamera(t *testing.T, ledger *impl.SpectatorCameraRebase, camera string) impl.ReleaseReport {
	t.Helper()
	report, err := ledger.Release(camera)
	if err != nil {
		t.Fatalf("Release(%s): %v", camera, err)
	}
	return report
}

func beginCameraSwitch(t *testing.T, ledger *impl.SpectatorCameraRebase, camera string, mode impl.Mode, generation uint64) impl.SwitchView {
	t.Helper()
	view, err := ledger.BeginSwitch(camera, mode, generation)
	if err != nil {
		t.Fatalf("BeginSwitch(%s, %s, %d): %v", camera, mode, generation, err)
	}
	return view
}

func commitCameraSwitch(t *testing.T, ledger *impl.SpectatorCameraRebase, camera string) impl.SwitchReport {
	t.Helper()
	report, err := ledger.CommitSwitch(camera)
	if err != nil {
		t.Fatalf("CommitSwitch(%s): %v", camera, err)
	}
	return report
}

func cameraPose(t *testing.T, ledger *impl.SpectatorCameraRebase, camera string) impl.PoseView {
	t.Helper()
	view, err := ledger.Pose(camera)
	if err != nil {
		t.Fatalf("Pose(%s): %v", camera, err)
	}
	return view
}

func checkCameraScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 0 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 0 and %d", scanned, max)
	}
}

func wantCameraStrings(t *testing.T, what string, got, want []string) {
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

func TestNewCameraLedgerReportsEmptyState(t *testing.T) {
	ledger := impl.NewSpectatorCameraRebase(testCameraConfig())
	if got := ledger.Config(); got != testCameraConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testCameraConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.CameraCount(); got != 0 {
		t.Fatalf("CameraCount() = %d, want 0", got)
	}
	if got := ledger.Cameras(); len(got) != 0 {
		t.Fatalf("Cameras() = %v, want none", got)
	}
	if view, ok := ledger.Camera("cam-1"); ok || view.Camera != "" {
		t.Fatalf("Camera(cam-1) = %+v/%v, want an unknown camera", view, ok)
	}
	if got := ledger.TargetCount(); got != 0 {
		t.Fatalf("TargetCount() = %d, want 0", got)
	}
	if got := ledger.Targets(); len(got) != 0 {
		t.Fatalf("Targets() = %v, want none", got)
	}
	if view, ok := ledger.Target("hero-1"); ok || view.Target != "" {
		t.Fatalf("Target(hero-1) = %+v/%v, want an unknown target", view, ok)
	}
	if got := ledger.Followers("hero-1"); len(got) != 0 {
		t.Fatalf("Followers(hero-1) = %v, want none", got)
	}
	if view, ok := ledger.OpenSwitch(); ok || view.Camera != "" {
		t.Fatalf("OpenSwitch() = %+v/%v, want no switch", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastFollow(); got != (impl.FollowReceipt{}) {
		t.Fatalf("LastFollow() = %+v, want zero", got)
	}
	if got := ledger.LastRelease(); got != (impl.ReleaseReport{}) {
		t.Fatalf("LastRelease() = %+v, want zero", got)
	}
	if got := ledger.LastSwitch(); got != (impl.SwitchReport{}) {
		t.Fatalf("LastSwitch() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newCameras(t)
	registerTarget(t, ledger, "hero-1", 0, 0, 0)
	registerTarget(t, ledger, "hero-2", 0, 0, 0)
	joinCamera(t, ledger, "cam-1")
	joinCamera(t, ledger, "cam-2")
	joinCamera(t, ledger, "cam-3")
	tightCameras := testCameraConfig()
	tightCameras.MaxCameras = 2
	if err := ledger.Configure(tightCameras); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the joined cameras = %v, want ErrConfig", err)
	}
	tightTargets := testCameraConfig()
	tightTargets.MaxTargets = 1
	if err := ledger.Configure(tightTargets); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the registered targets = %v, want ErrConfig", err)
	}
	noRing := testCameraConfig()
	noRing.MaxFollowers = 0
	if err := ledger.Configure(noRing); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no follower slot = %v, want ErrConfig", err)
	}
	wide := impl.Config{MaxCameras: 8, MaxTargets: 8, MaxFollowers: 6, MaxScan: 24}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if err := ledger.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, wide)
	}
	stats := ledger.Stats()
	if stats.Targets != 2 || stats.Cameras != 3 || stats.Rejected != 4 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want two targets, three cameras and four rejections", stats)
	}
	if got := ledger.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
}

func TestRegisterCamerasAndTargets(t *testing.T) {
	ledger := newCameras(t)
	target := registerTarget(t, ledger, "hero-1", 5, 4, -2)
	if target != (impl.TargetView{Target: "hero-1", X: 5, Y: 4, Z: -2, Generation: 1, Revision: 1}) {
		t.Fatalf("RegisterTarget(hero-1) = %+v, want the first target at revision 1", target)
	}
	registerTarget(t, ledger, "hero-2", 0, 0, 0)
	camera := joinCamera(t, ledger, "cam-1")
	if camera != (impl.CameraView{Camera: "cam-1", Mode: impl.ModeFree, Revision: 3}) {
		t.Fatalf("JoinCamera(cam-1) = %+v, want a free camera at revision 3", camera)
	}
	joinCamera(t, ledger, "cam-2")
	if view, ok := ledger.Target("hero-1"); !ok || view != target {
		t.Fatalf("Target(hero-1) = %+v/%v, want the registered target", view, ok)
	}
	wantCameraStrings(t, "Targets()", ledger.Targets(), []string{"hero-1", "hero-2"})
	if got := ledger.TargetCount(); got != 2 {
		t.Fatalf("TargetCount() = %d, want 2", got)
	}
	if view, ok := ledger.Camera("cam-1"); !ok || view != camera {
		t.Fatalf("Camera(cam-1) = %+v/%v, want the joined camera", view, ok)
	}
	wantCameraStrings(t, "Cameras()", ledger.Cameras(), []string{"cam-1", "cam-2"})
	if got := ledger.CameraCount(); got != 2 {
		t.Fatalf("CameraCount() = %d, want 2", got)
	}
	if _, err := ledger.RegisterTarget("hero-1", 0, 0, 0); !errors.Is(err, impl.ErrDuplicateTarget) {
		t.Fatalf("repeated RegisterTarget = %v, want ErrDuplicateTarget", err)
	}
	if _, err := ledger.RegisterTarget("", 0, 0, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterTarget with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.JoinCamera("cam-1"); !errors.Is(err, impl.ErrDuplicateCamera) {
		t.Fatalf("repeated JoinCamera = %v, want ErrDuplicateCamera", err)
	}
	if _, err := ledger.JoinCamera(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("JoinCamera with an empty identifier = %v, want ErrArgument", err)
	}
	stats := ledger.Stats()
	if stats.Targets != 2 || stats.Cameras != 2 || stats.Rejected != 4 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want four registrations and four rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestFollowAndPose(t *testing.T) {
	ledger := newCameras(t)
	registerTarget(t, ledger, "hero-1", 10, 4, -2)
	joinCamera(t, ledger, "cam-1")
	receipt := followTarget(t, ledger, "cam-1", "hero-1", 1)
	checkCameraScan(t, receipt.Scanned, ledger.Config().MaxScan)
	receipt.Scanned = 0
	if receipt != (impl.FollowReceipt{Camera: "cam-1", Target: "hero-1", Slot: 1, Mode: impl.ModeFollow, Generation: 1, Revision: 3}) {
		t.Fatalf("Follow(cam-1, hero-1, 1) = %+v, want the first slot at revision 3", receipt)
	}
	if view, ok := ledger.Camera("cam-1"); !ok || view != (impl.CameraView{Camera: "cam-1", Mode: impl.ModeFollow, Target: "hero-1", Slot: 1, TargetGeneration: 1, Revision: 3}) {
		t.Fatalf("Camera(cam-1) = %+v/%v, want the followed camera", view, ok)
	}
	wantCameraStrings(t, "Followers(hero-1)", ledger.Followers("hero-1"), []string{"cam-1"})
	pose := cameraPose(t, ledger, "cam-1")
	if pose != (impl.PoseView{Camera: "cam-1", Mode: impl.ModeFollow, X: 10, Y: 6, Z: 4, Target: "hero-1", Slot: 1, TargetGeneration: 1, Revision: 3}) {
		t.Fatalf("Pose(cam-1) = %+v, want the follow offset pose", pose)
	}
	stats := ledger.Stats()
	if stats.Follows != 1 || stats.Scanned != 1 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want one follow", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{Cameras: 1, Targets: 1, Following: 1, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want one following camera", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTeleportMovesFollowPose(t *testing.T) {
	ledger := newCameras(t)
	registerTarget(t, ledger, "hero-1", 0, 0, 0)
	joinCamera(t, ledger, "cam-1")
	followTarget(t, ledger, "cam-1", "hero-1", 1)
	moved := teleportCameraTarget(t, ledger, "hero-1", 40, 2, 12)
	if moved != (impl.TargetView{Target: "hero-1", X: 40, Y: 2, Z: 12, Generation: 2, Revision: 4}) {
		t.Fatalf("Teleport(hero-1) = %+v, want generation two at revision 4", moved)
	}
	pose := cameraPose(t, ledger, "cam-1")
	if pose != (impl.PoseView{Camera: "cam-1", Mode: impl.ModeFollow, X: 40, Y: 4, Z: 18, Target: "hero-1", Slot: 1, TargetGeneration: 2, Revision: 3}) {
		t.Fatalf("Pose(cam-1) = %+v, want the new target pose", pose)
	}
	if _, err := ledger.Follow("cam-1", "hero-1", 2); !errors.Is(err, impl.ErrAlreadyFollowing) {
		t.Fatalf("Follow on an attached camera = %v, want ErrAlreadyFollowing", err)
	}
	stats := ledger.Stats()
	if stats.Teleports != 1 || stats.Rejected != 1 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want one teleport and one rejection", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func teleportCameraTarget(t *testing.T, ledger *impl.SpectatorCameraRebase, target string, x, y, z int64) impl.TargetView {
	t.Helper()
	view, err := ledger.Teleport(target, x, y, z)
	if err != nil {
		t.Fatalf("Teleport(%s): %v", target, err)
	}
	return view
}

func TestSwitchFreezesThenDirectorRebases(t *testing.T) {
	ledger := newCameras(t)
	registerTarget(t, ledger, "hero-1", 0, 0, 0)
	joinCamera(t, ledger, "cam-1")
	followTarget(t, ledger, "cam-1", "hero-1", 1)
	view := beginCameraSwitch(t, ledger, "cam-1", impl.ModeFree, 1)
	checkCameraScan(t, view.Scanned, ledger.Config().MaxScan)
	view.Scanned = 0
	if view != (impl.SwitchView{Camera: "cam-1", Mode: impl.ModeFree, Target: "hero-1", TargetGeneration: 1, Revision: 4}) {
		t.Fatalf("BeginSwitch(cam-1, free) = %+v, want the switch opened at revision 4", view)
	}
	if got, ok := ledger.OpenSwitch(); !ok || got != view {
		t.Fatalf("OpenSwitch() = %+v/%v, want the open switch", got, ok)
	}
	report := commitCameraSwitch(t, ledger, "cam-1")
	checkCameraScan(t, report.Scanned, ledger.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.SwitchReport{Camera: "cam-1", Mode: impl.ModeFree, Previous: impl.ModeFollow, Target: "hero-1", Slot: 1, Committed: true, Revision: 5}) {
		t.Fatalf("CommitSwitch(cam-1) = %+v, want the switch committed at revision 5", report)
	}
	if got, ok := ledger.Camera("cam-1"); !ok || got.Mode != impl.ModeFree {
		t.Fatalf("Camera(cam-1) = %+v/%v, want free mode", got, ok)
	}
	frozen := cameraPose(t, ledger, "cam-1")
	if frozen.X != 0 || frozen.Y != 2 || frozen.Z != 6 || frozen.Mode != impl.ModeFree {
		t.Fatalf("Pose(cam-1) = %+v, want the frozen follow pose", frozen)
	}
	teleportCameraTarget(t, ledger, "hero-1", 10, 0, 0)
	still := cameraPose(t, ledger, "cam-1")
	if still.X != 0 || still.Y != 2 || still.Z != 6 {
		t.Fatalf("Pose(cam-1) after a teleport in free mode = %+v, want the pose still frozen", still)
	}
	beginCameraSwitch(t, ledger, "cam-1", impl.ModeDirector, 2)
	director := commitCameraSwitch(t, ledger, "cam-1")
	if !director.Committed || director.Previous != impl.ModeFree || director.Mode != impl.ModeDirector {
		t.Fatalf("CommitSwitch(cam-1, director) = %+v, want the director mode", director)
	}
	overhead := cameraPose(t, ledger, "cam-1")
	if overhead.X != 10 || overhead.Y != 20 || overhead.Z != 0 || overhead.TargetGeneration != 2 {
		t.Fatalf("Pose(cam-1) = %+v, want the overhead pose over the current target", overhead)
	}
	stats := ledger.Stats()
	if stats.Switches != 2 || stats.Commits != 2 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want two committed switches", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReleaseLastFollowerKeepsSlots(t *testing.T) {
	ledger := newCameras(t)
	registerTarget(t, ledger, "hero-1", 0, 0, 0)
	joinCamera(t, ledger, "cam-1")
	joinCamera(t, ledger, "cam-2")
	followTarget(t, ledger, "cam-1", "hero-1", 1)
	followTarget(t, ledger, "cam-2", "hero-1", 1)
	report := releaseCamera(t, ledger, "cam-2")
	checkCameraScan(t, report.Scanned, ledger.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.ReleaseReport{Camera: "cam-2", Target: "hero-1", Slot: 2, Removed: 1, Followers: 1, Revision: 6}) {
		t.Fatalf("Release(cam-2) = %+v, want the second slot released at revision 6", report)
	}
	wantCameraStrings(t, "Followers(hero-1)", ledger.Followers("hero-1"), []string{"cam-1"})
	if view, ok := ledger.Camera("cam-1"); !ok || view.Slot != 1 {
		t.Fatalf("Camera(cam-1) = %+v/%v, want the first slot kept", view, ok)
	}
	if view, ok := ledger.Camera("cam-2"); !ok || view.Mode != impl.ModeFree || view.Target != "" || view.Slot != 0 {
		t.Fatalf("Camera(cam-2) = %+v/%v, want the camera released into free mode", view, ok)
	}
	pose := cameraPose(t, ledger, "cam-2")
	if pose.Mode != impl.ModeFree || pose.X != 0 || pose.Y != 2 || pose.Z != 6 {
		t.Fatalf("Pose(cam-2) = %+v, want the last follow pose frozen", pose)
	}
	if got := ledger.LastRelease(); got != report {
		t.Fatalf("LastRelease() = %+v, want %+v", got, report)
	}
	stats := ledger.Stats()
	if stats.Releases != 1 || stats.Follows != 2 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want one release over two follows", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestThreeFollowersOccupyDenseSlots(t *testing.T) {
	ledger := newCameras(t)
	registerTarget(t, ledger, "hero-1", 0, 0, 0)
	for i := 1; i <= 3; i++ {
		joinCamera(t, ledger, fmt.Sprintf("cam-%d", i))
		followTarget(t, ledger, fmt.Sprintf("cam-%d", i), "hero-1", 1)
	}
	wantCameraStrings(t, "Followers(hero-1)", ledger.Followers("hero-1"), []string{"cam-1", "cam-2", "cam-3"})
	for i := 1; i <= 3; i++ {
		view, ok := ledger.Camera(fmt.Sprintf("cam-%d", i))
		if !ok || view.Slot != i {
			t.Fatalf("Camera(cam-%d) = %+v/%v, want slot %d", i, view, ok, i)
		}
	}
	if got := ledger.Summary().Following; got != 3 {
		t.Fatalf("Summary().Following = %d, want 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedRegistrationsAndFollows(t *testing.T) {
	ledger := newCameras(t)
	if _, err := ledger.RegisterTarget("", 0, 0, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterTarget with an empty identifier = %v, want ErrArgument", err)
	}
	registerTarget(t, ledger, "hero-1", 0, 0, 0)
	if _, err := ledger.RegisterTarget("hero-1", 0, 0, 0); !errors.Is(err, impl.ErrDuplicateTarget) {
		t.Fatalf("repeated RegisterTarget = %v, want ErrDuplicateTarget", err)
	}
	if _, err := ledger.JoinCamera(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("JoinCamera with an empty identifier = %v, want ErrArgument", err)
	}
	joinCamera(t, ledger, "cam-1")
	if _, err := ledger.JoinCamera("cam-1"); !errors.Is(err, impl.ErrDuplicateCamera) {
		t.Fatalf("repeated JoinCamera = %v, want ErrDuplicateCamera", err)
	}
	if _, err := ledger.Follow("", "hero-1", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Follow with an empty camera = %v, want ErrArgument", err)
	}
	if _, err := ledger.Follow("cam-1", "", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Follow with an empty target = %v, want ErrArgument", err)
	}
	if _, err := ledger.Follow("ghost", "hero-1", 1); !errors.Is(err, impl.ErrUnknownCamera) {
		t.Fatalf("Follow from an unknown camera = %v, want ErrUnknownCamera", err)
	}
	if _, err := ledger.Follow("cam-1", "ghost", 1); !errors.Is(err, impl.ErrUnknownTarget) {
		t.Fatalf("Follow of an unknown target = %v, want ErrUnknownTarget", err)
	}
	if _, err := ledger.Follow("cam-1", "hero-1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Follow with generation zero = %v, want ErrArgument", err)
	}
	followTarget(t, ledger, "cam-1", "hero-1", 1)
	if _, err := ledger.Follow("cam-1", "hero-1", 1); !errors.Is(err, impl.ErrAlreadyFollowing) {
		t.Fatalf("Follow on an attached camera = %v, want ErrAlreadyFollowing", err)
	}
	teleportCameraTarget(t, ledger, "hero-1", 5, 0, 0)
	joinCamera(t, ledger, "cam-2")
	if _, err := ledger.Follow("cam-2", "hero-1", 1); !errors.Is(err, impl.ErrStaleTarget) {
		t.Fatalf("Follow with an old target generation = %v, want ErrStaleTarget", err)
	}
	followTarget(t, ledger, "cam-2", "hero-1", 2)
	stats := ledger.Stats()
	if stats.Rejected != 11 || stats.Revision != 6 || stats.Follows != 2 {
		t.Fatalf("Stats() = %+v, want two follows and eleven rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSwitches(t *testing.T) {
	ledger := newCameras(t)
	registerTarget(t, ledger, "hero-1", 0, 0, 0)
	joinCamera(t, ledger, "cam-1")
	followTarget(t, ledger, "cam-1", "hero-1", 1)
	if _, err := ledger.BeginSwitch("ghost", impl.ModeFree, 1); !errors.Is(err, impl.ErrUnknownCamera) {
		t.Fatalf("BeginSwitch for an unknown camera = %v, want ErrUnknownCamera", err)
	}
	if _, err := ledger.BeginSwitch("cam-1", impl.Mode("pan"), 1); !errors.Is(err, impl.ErrInvalidMode) {
		t.Fatalf("BeginSwitch with an unknown mode = %v, want ErrInvalidMode", err)
	}
	if _, err := ledger.BeginSwitch("cam-1", impl.ModeFree, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginSwitch with generation zero = %v, want ErrArgument", err)
	}
	if _, err := ledger.BeginSwitch("cam-1", impl.ModeFree, 2); !errors.Is(err, impl.ErrStaleTarget) {
		t.Fatalf("BeginSwitch with an old target generation = %v, want ErrStaleTarget", err)
	}
	beginCameraSwitch(t, ledger, "cam-1", impl.ModeFree, 1)
	if _, err := ledger.BeginSwitch("cam-1", impl.ModeDirector, 1); !errors.Is(err, impl.ErrSwitchBusy) {
		t.Fatalf("second BeginSwitch while one is open = %v, want ErrSwitchBusy", err)
	}
	if _, err := ledger.CommitSwitch("ghost"); !errors.Is(err, impl.ErrUnknownCamera) {
		t.Fatalf("CommitSwitch for an unknown camera = %v, want ErrUnknownCamera", err)
	}
	commitCameraSwitch(t, ledger, "cam-1")
	if _, err := ledger.CommitSwitch("cam-1"); !errors.Is(err, impl.ErrNoSwitch) {
		t.Fatalf("CommitSwitch without an open switch = %v, want ErrNoSwitch", err)
	}
	if _, err := ledger.AbortSwitch("cam-1"); !errors.Is(err, impl.ErrNoSwitch) {
		t.Fatalf("AbortSwitch without an open switch = %v, want ErrNoSwitch", err)
	}
	beginCameraSwitch(t, ledger, "cam-1", impl.ModeDirector, 1)
	if _, err := ledger.AbortSwitch("ghost"); !errors.Is(err, impl.ErrUnknownCamera) {
		t.Fatalf("AbortSwitch for an unknown camera = %v, want ErrUnknownCamera", err)
	}
	if _, err := ledger.AbortSwitch("cam-1"); err != nil {
		t.Fatalf("AbortSwitch(cam-1): %v", err)
	}
	stats := ledger.Stats()
	if stats.Switches != 2 || stats.Commits != 1 || stats.Aborts != 1 || stats.Rejected != 9 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want two opened switches and nine rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectReleasePoseAndRemoval(t *testing.T) {
	ledger := newCameras(t)
	registerTarget(t, ledger, "hero-1", 0, 0, 0)
	joinCamera(t, ledger, "cam-1")
	pose := cameraPose(t, ledger, "cam-1")
	if pose != (impl.PoseView{Camera: "cam-1", Mode: impl.ModeFree, Revision: 2}) {
		t.Fatalf("Pose(cam-1) = %+v, want the free pose at the origin", pose)
	}
	if _, err := ledger.Release("cam-1"); !errors.Is(err, impl.ErrNotFollowing) {
		t.Fatalf("Release of a free camera = %v, want ErrNotFollowing", err)
	}
	if _, err := ledger.Release("ghost"); !errors.Is(err, impl.ErrUnknownCamera) {
		t.Fatalf("Release of an unknown camera = %v, want ErrUnknownCamera", err)
	}
	if _, err := ledger.Pose("ghost"); !errors.Is(err, impl.ErrUnknownCamera) {
		t.Fatalf("Pose of an unknown camera = %v, want ErrUnknownCamera", err)
	}
	if err := ledger.RemoveTarget("ghost"); !errors.Is(err, impl.ErrUnknownTarget) {
		t.Fatalf("RemoveTarget of an unknown target = %v, want ErrUnknownTarget", err)
	}
	followTarget(t, ledger, "cam-1", "hero-1", 1)
	releaseCamera(t, ledger, "cam-1")
	if _, err := ledger.Release("cam-1"); !errors.Is(err, impl.ErrNotFollowing) {
		t.Fatalf("repeated Release = %v, want ErrNotFollowing", err)
	}
	if err := ledger.RemoveTarget("hero-1"); err != nil {
		t.Fatalf("RemoveTarget(hero-1): %v", err)
	}
	if view, ok := ledger.Target("hero-1"); ok || view.Target != "" {
		t.Fatalf("Target(hero-1) = %+v/%v, want the target removed", view, ok)
	}
	stats := ledger.Stats()
	if stats.Rejected != 5 || stats.Releases != 1 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want one release and five rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCameraTargetAndFollowerQuotas(t *testing.T) {
	cfg := impl.Config{MaxCameras: 2, MaxTargets: 2, MaxFollowers: 1, MaxScan: 16}
	ledger := impl.NewSpectatorCameraRebase(cfg)
	registerTarget(t, ledger, "hero-1", 0, 0, 0)
	registerTarget(t, ledger, "hero-2", 0, 0, 0)
	if _, err := ledger.RegisterTarget("hero-3", 0, 0, 0); !errors.Is(err, impl.ErrTargetLimit) {
		t.Fatalf("RegisterTarget past the target capacity = %v, want ErrTargetLimit", err)
	}
	joinCamera(t, ledger, "cam-1")
	joinCamera(t, ledger, "cam-2")
	if _, err := ledger.JoinCamera("cam-3"); !errors.Is(err, impl.ErrCameraLimit) {
		t.Fatalf("JoinCamera past the camera capacity = %v, want ErrCameraLimit", err)
	}
	followTarget(t, ledger, "cam-1", "hero-1", 1)
	if _, err := ledger.Follow("cam-2", "hero-1", 1); !errors.Is(err, impl.ErrFollowerLimit) {
		t.Fatalf("Follow past the follower capacity = %v, want ErrFollowerLimit", err)
	}
	followTarget(t, ledger, "cam-2", "hero-2", 1)
	stats := ledger.Stats()
	if stats.Rejected != 3 || stats.Cameras != 2 || stats.Targets != 2 || stats.Follows != 2 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want two follows under the quotas", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{Cameras: 2, Targets: 2, Following: 2, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want two following cameras", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSwitchScanBudget(t *testing.T) {
	ledger := newCameras(t)
	registerTarget(t, ledger, "hero-1", 0, 0, 0)
	joinCamera(t, ledger, "cam-1")
	receipt := followTarget(t, ledger, "cam-1", "hero-1", 1)
	checkCameraScan(t, receipt.Scanned, ledger.Config().MaxScan)
	view := beginCameraSwitch(t, ledger, "cam-1", impl.ModeFree, 1)
	checkCameraScan(t, view.Scanned, ledger.Config().MaxScan)
	report := commitCameraSwitch(t, ledger, "cam-1")
	checkCameraScan(t, report.Scanned, ledger.Config().MaxScan)
	released := releaseCamera(t, ledger, "cam-1")
	checkCameraScan(t, released.Scanned, ledger.Config().MaxScan)
	if got := ledger.Stats().Scanned; got != released.Scanned {
		t.Fatalf("Stats().Scanned = %d, want the last operation's %d", got, released.Scanned)
	}
	if got := ledger.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	ledger := newCameras(t)
	registerTarget(t, ledger, "hero-1", 10, 4, -2)
	joinCamera(t, ledger, "cam-1")
	joinCamera(t, ledger, "cam-2")
	followTarget(t, ledger, "cam-1", "hero-1", 1)
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewSpectatorCameraRebase(impl.Config{MaxCameras: 8, MaxTargets: 8, MaxFollowers: 6, MaxScan: 24})
	registerTarget(t, fresh, "hero-1", 10, 4, -2)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testCameraConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 4 {
		t.Fatalf("Generation() after restore = %d, want 4", got)
	}
	if view, ok := fresh.Camera("cam-1"); !ok || view != (impl.CameraView{Camera: "cam-1", Mode: impl.ModeFollow, Target: "hero-1", Slot: 1, TargetGeneration: 1, Revision: 4}) {
		t.Fatalf("Camera(cam-1) after restore = %+v/%v, want the followed camera", view, ok)
	}
	if view, ok := fresh.Camera("cam-2"); !ok || view != (impl.CameraView{Camera: "cam-2", Mode: impl.ModeFree, Revision: 3}) {
		t.Fatalf("Camera(cam-2) after restore = %+v/%v, want the free camera", view, ok)
	}
	wantCameraStrings(t, "Followers(hero-1) after restore", fresh.Followers("hero-1"), []string{"cam-1"})
	pose := cameraPose(t, fresh, "cam-1")
	if pose != (impl.PoseView{Camera: "cam-1", Mode: impl.ModeFollow, X: 10, Y: 6, Z: 4, Target: "hero-1", Slot: 1, TargetGeneration: 1, Revision: 4}) {
		t.Fatalf("Pose(cam-1) after restore = %+v, want the follow pose", pose)
	}
	free := cameraPose(t, fresh, "cam-2")
	if free != (impl.PoseView{Camera: "cam-2", Mode: impl.ModeFree, Revision: 3}) {
		t.Fatalf("Pose(cam-2) after restore = %+v, want the free pose", free)
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Follows != 1 || stats.Revision != 4 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	beginCameraSwitch(t, fresh, "cam-1", impl.ModeFree, 1)
	commitCameraSwitch(t, fresh, "cam-1")
	released := releaseCamera(t, fresh, "cam-1")
	if released.Slot != 1 || released.Target != "hero-1" || released.Revision != 7 {
		t.Fatalf("Release(cam-1) after restore = %+v, want the first slot released at revision 7", released)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-camera-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := fresh.Camera("cam-1"); !ok || view.Mode != impl.ModeFree || view.Target != "" {
			t.Fatalf("Camera(cam-1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := fresh.Generation(); got != 7 {
		t.Fatalf("Generation() = %d, want 7", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelFollowsOnDistinctKeys(t *testing.T) {
	ledger := newCameras(t)
	for i := 0; i < 4; i++ {
		registerTarget(t, ledger, fmt.Sprintf("hero-%d", i), int64(i*10), 0, 0)
		joinCamera(t, ledger, fmt.Sprintf("cam-%d", i))
	}
	var wg sync.WaitGroup
	failures := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			if _, err := ledger.Follow(fmt.Sprintf("cam-%d", index), fmt.Sprintf("hero-%d", index), 1); err != nil {
				failures <- err
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Follow: %v", err)
	}
	for i := 0; i < 4; i++ {
		camera, ok := ledger.Camera(fmt.Sprintf("cam-%d", i))
		if !ok || camera.Slot != 1 || camera.Mode != impl.ModeFollow {
			t.Fatalf("Camera(cam-%d) = %+v/%v, want the first slot in follow mode", i, camera, ok)
		}
		wantCameraStrings(t, fmt.Sprintf("Followers(hero-%d)", i), ledger.Followers(fmt.Sprintf("hero-%d", i)), []string{fmt.Sprintf("cam-%d", i)})
	}
	stats := ledger.Stats()
	if stats.Follows != 4 || stats.Rejected != 0 || stats.Revision != 12 {
		t.Fatalf("Stats() = %+v, want four parallel follows", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
