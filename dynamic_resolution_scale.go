package task

import (
	"errors"
	"sort"
	"sync"
)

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
	limits       LadderLimits
	mu           sync.Mutex
	seq          uint64
	cameras      map[string]*cameraEntry
	stats        LadderStats
	lastCompares int64
}

// cameraEntry keeps the pending proposal and dwell state of one camera.
type cameraEntry struct {
	view            CameraView
	budgetMicros    int
	dwellFrames     int
	ticketSeq       uint64
	pendingTicket   uint64
	pendingPPM      int
	lastSettleFrame uint64
	settled         bool
	ordered         []int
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
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.limits
}

func validLadderLimits(limits LadderLimits) bool {
	return limits.MaxCameras > 0 &&
		limits.MinScalePPM > 0 &&
		limits.MaxScalePPM >= limits.MinScalePPM &&
		limits.MaxTiers > 0 &&
		limits.MaxComparePerProposal > 0
}

// ApplyLimits replaces the bounds of the ladder.
func (l *ResolutionLadder) ApplyLimits(limits LadderLimits) error {
	if !validLadderLimits(limits) {
		return ErrInvalidArgument
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.limits = limits
	return nil
}

func scaleDimensions(nativeWidth, nativeHeight, scalePPM int) (int, int) {
	return nativeWidth * scalePPM / nativeScalePPM,
		nativeHeight * scalePPM / nativeScalePPM
}

func sortedCameraIDs(cameras map[string]*cameraEntry) []string {
	ids := make([]string, 0, len(cameras))
	for id := range cameras {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func containsScale(tiers []int, scalePPM int) bool {
	index := sort.SearchInts(tiers, scalePPM)
	return index < len(tiers) && tiers[index] == scalePPM
}

// OpenCamera opens one camera at its native dimensions.
func (l *ResolutionLadder) OpenCamera(id string, width, height int) (CameraView, error) {
	if id == "" || width <= 0 || height <= 0 {
		return CameraView{}, ErrInvalidArgument
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if _, exists := l.cameras[id]; exists {
		return CameraView{}, ErrCameraExists
	}
	if l.limits.MaxCameras > 0 && len(l.cameras) >= l.limits.MaxCameras {
		return CameraView{}, ErrCameraCap
	}

	view := CameraView{
		CameraID:     id,
		Generation:   1,
		NativeWidth:  width,
		NativeHeight: height,
		ScalePPM:     nativeScalePPM,
		Width:        width,
		Height:       height,
		Tiers:        0,
		DwellFrames:  0,
	}
	camera := &cameraEntry{
		view:         view,
		budgetMicros: defaultBudgetMicros,
		dwellFrames:  0,
		ordered:      make([]int, 0),
	}
	l.cameras[id] = camera
	l.stats.Cameras = len(l.cameras)
	l.stats.Opens++
	return view, nil
}

// CloseCamera drops one camera, its tiers and its pending proposal.
func (l *ResolutionLadder) CloseCamera(id string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if _, ok := l.cameras[id]; !ok {
		return ErrCameraMissing
	}
	delete(l.cameras, id)
	l.stats.Cameras = len(l.cameras)
	l.stats.Closes++
	return nil
}

// CameraInfo returns the public view of one camera.
func (l *ResolutionLadder) CameraInfo(id string) (CameraView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	camera, ok := l.cameras[id]
	if !ok {
		return CameraView{}, false
	}
	return camera.view, true
}

// ListCameras returns every camera in identifier order.
func (l *ResolutionLadder) ListCameras() []CameraView {
	l.mu.Lock()
	defer l.mu.Unlock()

	ids := sortedCameraIDs(l.cameras)
	views := make([]CameraView, 0, len(ids))
	for _, id := range ids {
		views = append(views, l.cameras[id].view)
	}
	return views
}
