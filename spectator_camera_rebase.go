package task

import (
	"errors"
	"sync"
)

// ErrNotImplemented marks every operation whose behaviour still has to be
// supplied.
var ErrNotImplemented = errors.New("not implemented")

// Mode is one spectator camera mode.
type Mode string

// The camera modes the ledger supports.
const (
	ModeFollow   Mode = "follow"
	ModeFree     Mode = "free"
	ModeDirector Mode = "director"
)

// Errors reported by the spectator camera ledger.
var (
	ErrConfig           = errors.New("invalid camera config")
	ErrArgument         = errors.New("invalid camera argument")
	ErrUnknownCamera    = errors.New("unknown camera")
	ErrDuplicateCamera  = errors.New("camera already joined")
	ErrCameraLimit      = errors.New("camera table full")
	ErrUnknownTarget    = errors.New("unknown follow target")
	ErrDuplicateTarget  = errors.New("follow target already registered")
	ErrTargetLimit      = errors.New("follow target table full")
	ErrFollowerLimit    = errors.New("follow ring is full")
	ErrAlreadyFollowing = errors.New("camera already follows a target")
	ErrNotFollowing     = errors.New("camera does not follow a target")
	ErrStaleTarget      = errors.New("target generation does not match")
	ErrInvalidMode      = errors.New("unknown camera mode")
	ErrSwitchBusy       = errors.New("another mode switch is still open")
	ErrNoSwitch         = errors.New("no mode switch is open")
	ErrSwitchMismatch   = errors.New("open mode switch belongs to another camera")
	ErrSnapshot         = errors.New("malformed camera snapshot")
	ErrInvariant        = errors.New("camera ledger invariant violated")
)

// Config bounds one spectator camera ledger.
type Config struct {
	MaxCameras   int // cameras the ledger may track
	MaxTargets   int // follow targets the ledger may track
	MaxFollowers int // cameras one follow ring may hold
	MaxScan      int // entries one operation may inspect
}

// TargetView reports one follow target and its authoritative pose.
type TargetView struct {
	Target     string
	X          int64
	Y          int64
	Z          int64
	Generation uint64
	Revision   uint64
}

// CameraView reports one spectator camera.
type CameraView struct {
	Camera           string
	Mode             Mode
	Target           string
	Slot             int
	TargetGeneration uint64
	Revision         uint64
}

// FollowReceipt is the outcome of one accepted follow request.
type FollowReceipt struct {
	Camera     string
	Target     string
	Slot       int
	Mode       Mode
	Generation uint64
	Scanned    int
	Revision   uint64
}

// SwitchView describes one open two-phase mode switch.
type SwitchView struct {
	Camera           string
	Mode             Mode
	Target           string
	TargetGeneration uint64
	Scanned          int
	Revision         uint64
}

// SwitchReport is the outcome of one closed mode switch.
type SwitchReport struct {
	Camera    string
	Mode      Mode
	Previous  Mode
	Target    string
	Slot      int
	Committed bool
	Voided    bool
	Aborted   bool
	Scanned   int
	Revision  uint64
}

// ReleaseReport is the outcome of one accepted release.
type ReleaseReport struct {
	Camera    string
	Target    string
	Slot      int
	Removed   int
	Followers int
	Scanned   int
	Revision  uint64
}

// PoseView reports one camera's computed pose.
type PoseView struct {
	Camera           string
	Mode             Mode
	X                int64
	Y                int64
	Z                int64
	Target           string
	Slot             int
	TargetGeneration uint64
	Revision         uint64
}

// Summary reports the shape of the ledger.
type Summary struct {
	Cameras   int
	Targets   int
	Following int
	Free      int
	Director  int
	Revision  uint64
}

// Stats counts the activity of one ledger.
type Stats struct {
	Cameras     int64
	Targets     int64
	Teleports   int64
	Follows     int64
	Releases    int64
	Switches    int64
	Commits     int64
	Voided      int64
	Aborts      int64
	Rejected    int64
	Restores    int64
	CameraCount int
	TargetCount int
	Scanned     int
	Revision    uint64
}

// targetRow is one authoritative follow target.
type targetRow struct {
	target   string
	x        int64
	y        int64
	z        int64
	gen      uint64
	revision uint64
}

// cameraRow is one spectator camera and its attachment.
type cameraRow struct {
	camera    string
	mode      Mode
	target    string
	slot      int
	freeX     int64
	freeY     int64
	freeZ     int64
	targetGen uint64
	revision  uint64
}

// switchRow is one open two-phase mode switch.
type switchRow struct {
	camera    string
	mode      Mode
	target    string
	targetGen uint64
	scanned   int
	revision  uint64
}

// SpectatorCameraRebase arbitrates the camera table, the follow targets and
// the per-target follower rings. Cameras keep a mode, an attachment and a
// frozen free-look pose; targets keep an authoritative pose and a generation
// that advances on every teleport; rings keep the follower order and therefore
// the slot numbers. All three share one camera cap, one target cap, one ring
// cap and one revision. Every accepted write advances the revision by one and
// stamps the affected rows; read-only queries do not.
type SpectatorCameraRebase struct {
	cfg Config

	mu          sync.Mutex
	revision    uint64
	cameras     map[string]*cameraRow
	targets     map[string]*targetRow
	rings       map[string][]string
	open        *switchRow
	lastFollow  FollowReceipt
	lastRelease ReleaseReport
	lastSwitch  SwitchReport
	stats       Stats
}

// NewSpectatorCameraRebase builds a usable, empty ledger with the given bounds.
// The ledger starts at revision zero with no cameras and no targets.
func NewSpectatorCameraRebase(cfg Config) *SpectatorCameraRebase {
	return &SpectatorCameraRebase{
		cfg:     cfg,
		cameras: make(map[string]*cameraRow),
		targets: make(map[string]*targetRow),
		rings:   make(map[string][]string),
	}
}

// Config returns the bounds the ledger was built with.
func (s *SpectatorCameraRebase) Config() Config {
	return s.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and the camera and target caps may not fall below what is already
// registered. An accepted configure leaves the revision untouched.
func (s *SpectatorCameraRebase) Configure(cfg Config) error {
	return ErrNotImplemented
}

// Generation reports the current revision.
func (s *SpectatorCameraRebase) Generation() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return 0
}

// RegisterTarget registers one authoritative follow target. A fresh target
// starts at generation one.
func (s *SpectatorCameraRebase) RegisterTarget(target string, x int64, y int64, z int64) (TargetView, error) {
	return TargetView{}, ErrNotImplemented
}

// Target reports one registered follow target.
func (s *SpectatorCameraRebase) Target(target string) (TargetView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return TargetView{}, false
}

// Targets lists the follow targets in ascending identifier order.
func (s *SpectatorCameraRebase) Targets() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return nil
}

// TargetCount reports how many follow targets are registered.
func (s *SpectatorCameraRebase) TargetCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return 0
}

// Teleport moves one follow target and advances its generation. Cameras that
// follow it see the new pose on their next pose query.
func (s *SpectatorCameraRebase) Teleport(target string, x int64, y int64, z int64) (TargetView, error) {
	return TargetView{}, ErrNotImplemented
}

// RemoveTarget removes one follow target. Every camera that followed it is
// released into free mode at the pose it last showed.
func (s *SpectatorCameraRebase) RemoveTarget(target string) error {
	return ErrNotImplemented
}

// JoinCamera registers one spectator camera in free mode at the origin.
func (s *SpectatorCameraRebase) JoinCamera(camera string) (CameraView, error) {
	return CameraView{}, ErrNotImplemented
}

// Camera reports one joined camera.
func (s *SpectatorCameraRebase) Camera(camera string) (CameraView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return CameraView{}, false
}

// Cameras lists the joined cameras in ascending identifier order.
func (s *SpectatorCameraRebase) Cameras() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return nil
}

// CameraCount reports how many cameras are joined.
func (s *SpectatorCameraRebase) CameraCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return 0
}

// Follow attaches one camera to a target and puts it in follow mode. The
// supplied target generation must equal the target's current generation; the
// camera joins the target's follower ring at the next slot.
func (s *SpectatorCameraRebase) Follow(camera string, target string, generation uint64) (FollowReceipt, error) {
	return FollowReceipt{}, ErrNotImplemented
}

// Followers lists the cameras following one target in slot order.
func (s *SpectatorCameraRebase) Followers(target string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return nil
}

// Release detaches one camera from its target, renumbers the followers behind
// it so the ring keeps dense slots, and leaves the camera in free mode at the
// pose it last showed.
func (s *SpectatorCameraRebase) Release(camera string) (ReleaseReport, error) {
	return ReleaseReport{}, ErrNotImplemented
}

// BeginSwitch opens a two-phase mode switch for one following camera and
// captures the target generation it resolves against.
func (s *SpectatorCameraRebase) BeginSwitch(camera string, mode Mode, generation uint64) (SwitchView, error) {
	return SwitchView{}, ErrNotImplemented
}

// CommitSwitch closes the open switch. The target generation is rechecked in
// the same critical section as the write-back: a target that has moved since
// the switch opened voids the whole switch and leaves the mode untouched.
func (s *SpectatorCameraRebase) CommitSwitch(camera string) (SwitchReport, error) {
	return SwitchReport{}, ErrNotImplemented
}

// AbortSwitch closes the open switch without changing the mode.
func (s *SpectatorCameraRebase) AbortSwitch(camera string) (SwitchReport, error) {
	return SwitchReport{}, ErrNotImplemented
}

// OpenSwitch reports the mode switch that is currently open.
func (s *SpectatorCameraRebase) OpenSwitch() (SwitchView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return SwitchView{}, false
}

// Pose computes one camera's pose. A follow camera resolves the target's
// current pose every time; a director camera uses the overhead frame; a free
// camera returns its frozen pose.
func (s *SpectatorCameraRebase) Pose(camera string) (PoseView, error) {
	return PoseView{}, ErrNotImplemented
}

// Summary reports the shape of the ledger.
func (s *SpectatorCameraRebase) Summary() Summary {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Summary{}
}

// Stats reports the counters of the ledger.
func (s *SpectatorCameraRebase) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Stats{}
}

// LastFollow reports the most recent accepted follow request.
func (s *SpectatorCameraRebase) LastFollow() FollowReceipt {
	s.mu.Lock()
	defer s.mu.Unlock()
	return FollowReceipt{}
}

// LastRelease reports the most recent accepted release.
func (s *SpectatorCameraRebase) LastRelease() ReleaseReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	return ReleaseReport{}
}

// LastSwitch reports the most recent closed mode switch.
func (s *SpectatorCameraRebase) LastSwitch() SwitchReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	return SwitchReport{}
}

// Validate checks the internal consistency of the ledger: follower rings must
// be dense and match the camera slots, attached cameras must reference a live
// target and the counters must agree with the tables.
func (s *SpectatorCameraRebase) Validate() error {
	return ErrNotImplemented
}

// Snapshot exports the camera table, the follower rings and any open switch as
// opaque bytes. The follow targets are authoritative simulation state and are
// not rolled back by a snapshot.
func (s *SpectatorCameraRebase) Snapshot() ([]byte, error) {
	return nil, ErrNotImplemented
}

// Restore replaces the camera table, the follower rings and any open switch
// with one exported earlier. Every attached camera is rebased onto the live
// target's current pose and generation; a snapshot that references a target
// missing from the live state is rejected atomically.
func (s *SpectatorCameraRebase) Restore(data []byte) error {
	return ErrNotImplemented
}
