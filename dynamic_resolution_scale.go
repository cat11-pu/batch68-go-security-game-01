package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the resolution ladder.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrCameraExists    = errors.New("camera already open")
	ErrCameraMissing   = errors.New("camera not open")
	ErrTierDuplicate   = errors.New("resolution tier already present")
	ErrTierRange       = errors.New("resolution tier outside the configured range")
	ErrTierMissing     = errors.New("resolution tier not present")
	ErrTierCap         = errors.New("tier capacity exhausted")
	ErrCameraCap       = errors.New("camera capacity exhausted")
	ErrCameraDisarmed  = errors.New("camera is not armed")
	ErrStaleProposal   = errors.New("proposal ticket is stale")
	ErrStaleFrame      = errors.New("frame does not advance the camera")
	ErrDwellPending    = errors.New("dwell frame budget not reached")
	ErrBadState        = errors.New("malformed frozen state")
)

// nativeScalePPM is the scale of an untouched camera.
const nativeScalePPM = 1000000

// defaultBudgetMicros is the frame time budget a freshly opened camera starts
// with.
const defaultBudgetMicros = 16667

// LadderLimits bounds one resolution ladder. MinScalePPM and MaxScalePPM cap
// the registered tiers, MaxTiers caps the ladder of one camera and
// MaxComparePerProposal the number of tier records one proposal may inspect.
type LadderLimits struct {
	MaxCameras            int
	MinScalePPM           int
	MaxScalePPM           int
	MaxTiers              int
	MaxComparePerProposal int
}

// CameraView is the externally visible state of one camera. Generation
// advances on reset.
type CameraView struct {
	CameraID     string
	Generation   uint64
	NativeWidth  int
	NativeHeight int
	ScalePPM     int
	Width        int
	Height       int
	Armed        bool
	Tiers        int
	DwellFrames  int
	Frame        uint64
}

// TierView is one registered resolution tier. Ordinal is the position of the
// tier in the ascending ladder.
type TierView struct {
	CameraID string
	ScalePPM int
	Ordinal  int
	Width    int
	Height   int
}

// ProposalView is one pending tier proposal.
type ProposalView struct {
	CameraID string
	Ticket   uint64
	FromPPM  int
	ToPPM    int
	Frame    uint64
	DeltaPPM int
}

// SettleView is the outcome of one settled proposal.
type SettleView struct {
	CameraID string
	Ticket   uint64
	Frame    uint64
	ScalePPM int
	Width    int
	Height   int
}

// LadderStats counts the activity of one ladder.
type LadderStats struct {
	Cameras   int
	Opens     int64
	Closes    int64
	Adds      int64
	Removes   int64
	Arms      int64
	Disarms   int64
	Proposals int64
	Settles   int64
	Resets    int64
	Rejected  int64
	Compares  int64
}

// ResolutionLadder governs the resolution tiers of every camera.
type ResolutionLadder struct {
	limits  LadderLimits
	mu      sync.Mutex
	seq     uint64
	cameras map[string]*cameraEntry
	stats   LadderStats
}

// cameraEntry keeps the pending proposal and dwell state of one camera.
type cameraEntry struct {
	view        CameraView
	budgetMS    int
	dwellFrames int
	tierSeq     uint64
	pending     uint64
	pendingPPM  int
	lastSettle  uint64
	settled     bool
	tiers       map[int]int
	ordered     []int
}

// NewResolutionLadder builds an empty ladder with the given limits.
func NewResolutionLadder(limits LadderLimits) *ResolutionLadder {
	return &ResolutionLadder{
		limits:  limits,
		cameras: make(map[string]*cameraEntry),
	}
}

// Config returns the limits the ladder was built with.
func (l *ResolutionLadder) Config() LadderLimits {
	return l.limits
}

// ApplyLimits replaces the bounds of the ladder.
func (l *ResolutionLadder) ApplyLimits(limits LadderLimits) error {
	return errNotImplemented
}

// OpenCamera opens one camera at its native dimensions.
func (l *ResolutionLadder) OpenCamera(id string, width, height int) (CameraView, error) {
	return CameraView{}, errNotImplemented
}

// CloseCamera drops one camera, its tiers and its pending proposal.
func (l *ResolutionLadder) CloseCamera(id string) error {
	return errNotImplemented
}

// CameraInfo returns the public view of one camera.
func (l *ResolutionLadder) CameraInfo(id string) (CameraView, bool) {
	return CameraView{}, false
}

// ListCameras returns every camera in identifier order.
func (l *ResolutionLadder) ListCameras() []CameraView {
	return nil
}
