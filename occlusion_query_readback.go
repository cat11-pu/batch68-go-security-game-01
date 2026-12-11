package task

import (
	"encoding/json"
	"errors"
	"sync"
)

// Errors reported by the visibility fence ledger.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrObjectBound     = errors.New("object already bound")
	ErrObjectUnbound   = errors.New("object not bound")
	ErrObjectCap       = errors.New("object capacity exhausted")
	ErrObjectStale     = errors.New("object generation is stale")
	ErrFrameRegressed  = errors.New("frame number must advance")
	ErrFrameOpen       = errors.New("a frame is still open")
	ErrFrameSealed     = errors.New("frame is sealed")
	ErrFrameUnknown    = errors.New("frame not open or retained")
	ErrFrameUnsealed   = errors.New("frame is not sealed")
	ErrFrameCap        = errors.New("frame capacity exhausted")
	ErrFenceLag        = errors.New("frame fell outside the fence lag")
	ErrProbeExists     = errors.New("probe already armed")
	ErrProbeMissing    = errors.New("probe not armed")
	ErrProbeResolved   = errors.New("probe already resolved")
	ErrProbeCap        = errors.New("frame probe capacity exhausted")
	ErrBadLedger       = errors.New("malformed visibility ledger")
)

// Probe states kept by the fence ledger.
const (
	ProbeArmed     = "armed"
	ProbeResolved  = "resolved"
	ProbeCommitted = "committed"
	ProbeDropped   = "dropped"
)

// Frame states kept by the fence ledger.
const (
	FrameOpen      = "open"
	FrameSealed    = "sealed"
	FrameCommitted = "committed"
	FrameExpired   = "expired"
)

// FenceLimits bounds one occlusion fence ledger. MaxFenceLag is the number of
// frames a sealed frame may wait before its bin falls outside the readback
// window, and MaxCommitScan is the number of probes one commit may inspect.
type FenceLimits struct {
	MaxObjects        int
	MaxProbesPerFrame int
	MaxFrames         int
	MaxFenceLag       uint64
	MaxCommitScan     int
}

// ObjectView is the externally visible state of one culled object.
type ObjectView struct {
	Object     string
	Generation uint64
	Visible    bool
	Probes     int
	Applied    uint64
}

// ProbeView is one occlusion probe and the frame bin that owns it.
type ProbeView struct {
	ProbeID    string
	Object     string
	Frame      uint64
	Generation uint64
	State      string
	Visible    bool
	Applied    bool
}

// FrameView is the externally visible state of one frame bin.
type FrameView struct {
	Frame    uint64
	State    string
	Probes   int
	Resolved int
}

// CommitResult is the outcome of one frame-bin commit.
type CommitResult struct {
	Frame   uint64
	Applied int
	Dropped int
	Visible int
	Hidden  int
	Scanned int
}

// VisibilityStats counts the activity of one fence ledger.
type VisibilityStats struct {
	Objects   int
	Bound     int64
	Unbound   int64
	Frames    int
	Opened    int64
	Armed     int64
	Resolved  int64
	Sealed    int64
	Committed int64
	Dropped   int64
	Rejected  int64
	Stale     int64
	Visible   int64
	Hidden    int64
	Pending   int
	Scans     int64
}

// objectRow keeps one culled object and its visibility generation.
type objectRow struct {
	view ObjectView
}

// probeRow keeps one occlusion probe and its owning frame bin.
type probeRow struct {
	view ProbeView
}

// frameRow keeps one frame bin, its probe order and its seal sequence.
type frameRow struct {
	view      FrameView
	order     []string
	sealedSeq uint64
}

// OcclusionFenceLedger tracks occlusion probes through frame bins, seals and
// fence-lagged commits before writing object visibility.
type OcclusionFenceLedger struct {
	cfg FenceLimits

	mu        sync.Mutex
	frame     uint64
	frameOpen bool
	sealedSeq uint64
	objects   map[string]*objectRow
	frames    map[uint64]*frameRow
	probes    map[string]*probeRow
	stats     VisibilityStats
}

// NewOcclusionFenceLedger builds an empty ledger with the given bounds.
func NewOcclusionFenceLedger(cfg FenceLimits) *OcclusionFenceLedger {
	return &OcclusionFenceLedger{
		cfg:     cfg,
		objects: make(map[string]*objectRow),
		frames:  make(map[uint64]*frameRow),
		probes:  make(map[string]*probeRow),
	}
}

func validFenceLimits(cfg FenceLimits) bool {
	return cfg.MaxObjects > 0 &&
		cfg.MaxProbesPerFrame > 0 &&
		cfg.MaxFrames > 0 &&
		cfg.MaxFenceLag > 0 &&
		cfg.MaxCommitScan > 0
}

func probeStatePending(state string) bool {
	return state == ProbeArmed || state == ProbeResolved
}

// rejectLocked accounts for one rejected operation. The caller must hold o.mu.
func (o *OcclusionFenceLedger) rejectLocked(err error) error {
	o.stats.Rejected++
	return err
}

// refreshFrameViewLocked recomputes the derived probe and resolved counters of
// one bin from its arm order. The caller must hold o.mu.
func (o *OcclusionFenceLedger) refreshFrameViewLocked(fr *frameRow) FrameView {
	probes := 0
	resolved := 0
	for _, probeID := range fr.order {
		probe := o.probes[probeID]
		if probe == nil {
			continue
		}
		probes++
		if probe.view.State == ProbeResolved {
			resolved++
		}
	}
	fr.view.Probes = probes
	fr.view.Resolved = resolved
	return fr.view
}

// releaseFrameProbesLocked detaches every probe record still referenced by a
// bin, returning the number of records released. Applied probes stay accounted
// through the committed visible/hidden counters; discarded probes count once.
// The caller must hold o.mu.
func (o *OcclusionFenceLedger) releaseFrameProbesLocked(fr *frameRow) int {
	released := 0
	for _, probeID := range fr.order {
		probe := o.probes[probeID]
		if probe == nil {
			continue
		}
		released++
		// Only probes that were still unsettled are discarded here; probes
		// already in committed/dropped state were accounted at transition.
		if probeStatePending(probe.view.State) {
			o.stats.Dropped++
			o.stats.Pending--
		}
		if object := o.objects[probe.view.Object]; object != nil && object.view.Probes > 0 {
			object.view.Probes--
		}
		delete(o.probes, probeID)
	}
	fr.order = nil
	return released
}

// expireFrameLocked marks a sealed bin as expired and releases its probes while
// retaining the frame row as a tombstone so FrameInfo still reports it.
// The caller must hold o.mu.
func (o *OcclusionFenceLedger) expireFrameLocked(fr *frameRow) {
	fr.view.State = FrameExpired
	o.releaseFrameProbesLocked(fr)
	o.refreshFrameViewLocked(fr)
}

// ApplyLimits replaces the fence bounds without discarding retained frames.
func (o *OcclusionFenceLedger) ApplyLimits(cfg FenceLimits) error {
	if !validFenceLimits(cfg) {
		return ErrInvalidArgument
	}
	o.mu.Lock()
	o.cfg = cfg
	o.mu.Unlock()
	return nil
}

// Limits returns the bounds the ledger was built with.
func (o *OcclusionFenceLedger) Limits() FenceLimits {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.cfg
}

// BindObject records one culled object at generation one.
func (o *OcclusionFenceLedger) BindObject(object string) (ObjectView, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	if object == "" {
		return ObjectView{}, o.rejectLocked(ErrInvalidArgument)
	}
	if _, exists := o.objects[object]; exists {
		return ObjectView{}, o.rejectLocked(ErrObjectBound)
	}
	if len(o.objects) >= o.cfg.MaxObjects {
		return ObjectView{}, o.rejectLocked(ErrObjectCap)
	}

	row := &objectRow{view: ObjectView{Object: object, Generation: 1}}
	o.objects[object] = row
	o.stats.Bound++
	o.stats.Objects = len(o.objects)
	return row.view, nil
}

// UnbindObject removes one object and drops its still-armed probes. Resolved
// but uncommitted probes remain as reconciliation records and are rejected at
// commit because the object no longer exists.
func (o *OcclusionFenceLedger) UnbindObject(object string) error {
	o.mu.Lock()
	defer o.mu.Unlock()

	if _, exists := o.objects[object]; !exists {
		return o.rejectLocked(ErrObjectUnbound)
	}

	for _, probe := range o.probes {
		if probe.view.Object != object || probe.view.State != ProbeArmed {
			continue
		}
		probe.view.State = ProbeDropped
		o.stats.Pending--
		o.stats.Dropped++
	}

	delete(o.objects, object)
	o.stats.Unbound++
	o.stats.Objects = len(o.objects)
	return nil
}

// Object returns the public view of one bound object.
func (o *OcclusionFenceLedger) Object(object string) (ObjectView, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()

	row, ok := o.objects[object]
	if !ok {
		return ObjectView{}, false
	}
	return row.view, true
}

// OpenFrame opens one frame bin. The frame number must advance and no earlier
// bin may still be open.
func (o *OcclusionFenceLedger) OpenFrame(frame uint64) (FrameView, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	if frame <= o.frame {
		return FrameView{}, o.rejectLocked(ErrFrameRegressed)
	}
	if o.frameOpen {
		return FrameView{}, o.rejectLocked(ErrFrameOpen)
	}
	if len(o.frames) >= o.cfg.MaxFrames {
		return FrameView{}, o.rejectLocked(ErrFrameCap)
	}

	fr := &frameRow{view: FrameView{Frame: frame, State: FrameOpen}}
	o.frames[frame] = fr
	o.frame = frame
	o.frameOpen = true
	o.stats.Opened++
	o.stats.Frames = len(o.frames)
	return o.refreshFrameViewLocked(fr), nil
}

// CurrentFrame reports the latest opened frame. The returned flag is true once
// a frame cursor exists, even when that latest bin has already been sealed.
func (o *OcclusionFenceLedger) CurrentFrame() (uint64, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()

	if o.frame == 0 {
		return 0, false
	}
	return o.frame, true
}

// ArmProbe arms one occlusion probe for a bound object under the current frame
// bin and object generation.
func (o *OcclusionFenceLedger) ArmProbe(probeID, object string, generation uint64) (ProbeView, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	if probeID == "" || object == "" {
		return ProbeView{}, o.rejectLocked(ErrInvalidArgument)
	}
	if _, exists := o.probes[probeID]; exists {
		return ProbeView{}, o.rejectLocked(ErrProbeExists)
	}
	if !o.frameOpen {
		return ProbeView{}, o.rejectLocked(ErrFrameUnknown)
	}
	fr := o.frames[o.frame]
	if fr == nil || fr.view.State != FrameOpen {
		return ProbeView{}, o.rejectLocked(ErrFrameUnknown)
	}
	objectRow, ok := o.objects[object]
	if !ok {
		return ProbeView{}, o.rejectLocked(ErrObjectUnbound)
	}
	if generation != objectRow.view.Generation {
		o.stats.Stale++
		return ProbeView{}, o.rejectLocked(ErrObjectStale)
	}
	if len(fr.order) >= o.cfg.MaxProbesPerFrame {
		return ProbeView{}, o.rejectLocked(ErrProbeCap)
	}

	view := ProbeView{
		ProbeID:    probeID,
		Object:     object,
		Frame:      o.frame,
		Generation: generation,
		State:      ProbeArmed,
	}
	o.probes[probeID] = &probeRow{view: view}
	fr.order = append(fr.order, probeID)
	objectRow.view.Probes++
	o.stats.Armed++
	o.stats.Pending++
	return view, nil
}

// ResolveProbe records the visibility result of one armed probe. The result is
// kept in the bin and is not written back until the bin is sealed and
// committed.
func (o *OcclusionFenceLedger) ResolveProbe(probeID string, visible bool) (ProbeView, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	probe, ok := o.probes[probeID]
	if !ok {
		return ProbeView{}, o.rejectLocked(ErrProbeMissing)
	}
	fr := o.frames[probe.view.Frame]
	if fr == nil || fr.view.State != FrameOpen {
		return ProbeView{}, o.rejectLocked(ErrFrameSealed)
	}
	if probe.view.State != ProbeArmed {
		return ProbeView{}, o.rejectLocked(ErrProbeResolved)
	}

	probe.view.State = ProbeResolved
	probe.view.Visible = visible
	o.stats.Resolved++
	return probe.view, nil
}

// DropProbe releases one still-armed probe from its bin. The record is retained
// in the dropped terminal state so the probe ledger stays reconcilable.
func (o *OcclusionFenceLedger) DropProbe(probeID string) (ProbeView, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	probe, ok := o.probes[probeID]
	if !ok {
		return ProbeView{}, o.rejectLocked(ErrProbeMissing)
	}
	fr := o.frames[probe.view.Frame]
	if fr == nil || fr.view.State != FrameOpen {
		return ProbeView{}, o.rejectLocked(ErrFrameSealed)
	}
	if probe.view.State != ProbeArmed {
		return ProbeView{}, o.rejectLocked(ErrProbeResolved)
	}

	probe.view.State = ProbeDropped
	o.stats.Pending--
	o.stats.Dropped++
	return probe.view, nil
}

// SealFrame closes one open frame bin and stamps its seal sequence.
func (o *OcclusionFenceLedger) SealFrame(frame uint64) (FrameView, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	fr, ok := o.frames[frame]
	if !ok {
		return FrameView{}, o.rejectLocked(ErrFrameUnknown)
	}
	if fr.view.State != FrameOpen {
		return FrameView{}, o.rejectLocked(ErrFrameSealed)
	}

	o.sealedSeq++
	fr.sealedSeq = o.sealedSeq
	fr.view.State = FrameSealed
	if frame == o.frame {
		o.frameOpen = false
	}
	o.stats.Sealed++
	return o.refreshFrameViewLocked(fr), nil
}

// CommitBins applies every resolved probe of one sealed frame bin to object
// visibility in probe order and reports the outcome. Only resolved probes whose
// object is still bound at the same generation may write visibility; every
// other probe reaches a dropped terminal state. The call only touches the
// named bin, so committing one window never rescans or re-applies other frames.
func (o *OcclusionFenceLedger) CommitBins(frame uint64) (CommitResult, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	fr, ok := o.frames[frame]
	if !ok {
		return CommitResult{}, o.rejectLocked(ErrFrameUnknown)
	}
	if fr.view.State == FrameOpen {
		return CommitResult{}, o.rejectLocked(ErrFrameUnsealed)
	}
	if o.frame-frame > o.cfg.MaxFenceLag {
		o.expireFrameLocked(fr)
		o.stats.Rejected++
		return CommitResult{}, ErrFenceLag
	}
	if fr.view.State == FrameCommitted || fr.view.State == FrameExpired {
		return CommitResult{}, o.rejectLocked(ErrFrameSealed)
	}

	result := CommitResult{Frame: frame}
	for _, probeID := range fr.order {
		probe := o.probes[probeID]
		if probe == nil {
			continue
		}
		result.Scanned++
		o.stats.Scans++

		view := &probe.view
		switch view.State {
		case ProbeCommitted, ProbeDropped:
			// Already settled before the commit (for example an explicit drop).
			continue
		case ProbeArmed:
			// An unresolved probe is counted as dropped at commit time.
			view.State = ProbeDropped
			o.stats.Pending--
			o.stats.Dropped++
			result.Dropped++
		case ProbeResolved:
			objectRow := o.objects[view.Object]
			if objectRow != nil && objectRow.view.Generation == view.Generation {
				objectRow.view.Visible = view.Visible
				objectRow.view.Applied++

				view.State = ProbeCommitted
				view.Applied = true
				o.stats.Pending--
				result.Applied++
				if view.Visible {
					result.Visible++
					o.stats.Visible++
				} else {
					result.Hidden++
					o.stats.Hidden++
				}
			} else {
				// The object was unbound or rebound to a newer generation: the
				// old result must never touch the current visibility model.
				view.State = ProbeDropped
				view.Applied = false
				o.stats.Pending--
				o.stats.Dropped++
				result.Dropped++
				if objectRow != nil {
					o.stats.Stale++
				}
			}
		}
	}

	fr.view.State = FrameCommitted
	o.stats.Committed++
	o.refreshFrameViewLocked(fr)
	return result, nil
}

// ExpireFrames drops retained frame bins at or before the given frame together
// with their probes. It reports how many frame bins were removed.
func (o *OcclusionFenceLedger) ExpireFrames(upTo uint64) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	removed := 0
	for frame, fr := range o.frames {
		if frame > upTo {
			continue
		}
		o.releaseFrameProbesLocked(fr)
		delete(o.frames, frame)
		removed++
		if frame == o.frame && o.frameOpen {
			o.frameOpen = false
		}
	}
	o.stats.Frames = len(o.frames)
	return removed, nil
}

// Probe returns the public view of one probe.
func (o *OcclusionFenceLedger) Probe(probeID string) (ProbeView, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()

	probe, ok := o.probes[probeID]
	if !ok {
		return ProbeView{}, false
	}
	return probe.view, true
}

// FrameProbes returns the probes of one retained frame bin in arm order.
func (o *OcclusionFenceLedger) FrameProbes(frame uint64) ([]ProbeView, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	fr, ok := o.frames[frame]
	if !ok {
		return nil, o.rejectLocked(ErrFrameUnknown)
	}

	list := make([]ProbeView, 0, len(fr.order))
	for _, probeID := range fr.order {
		probe := o.probes[probeID]
		if probe == nil {
			continue
		}
		list = append(list, probe.view)
	}
	return list, nil
}

// FrameInfo returns the public view of one retained frame bin.
func (o *OcclusionFenceLedger) FrameInfo(frame uint64) (FrameView, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()

	fr, ok := o.frames[frame]
	if !ok {
		return FrameView{}, false
	}
	return o.refreshFrameViewLocked(fr), true
}

// ProbeCount reports how many probes are retained.
func (o *OcclusionFenceLedger) ProbeCount() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.probes)
}

// PendingProbes reports how many probes still await settlement by commit:
// armed probes without a result and resolved probes waiting for writeback.
func (o *OcclusionFenceLedger) PendingProbes() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.stats.Pending
}

// ObjectVisible reports the last committed visibility of one object. The ok
// flag is false until at least one probe result has been committed for it.
func (o *OcclusionFenceLedger) ObjectVisible(object string) (bool, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()

	row, ok := o.objects[object]
	if !ok || row.view.Applied == 0 {
		return false, false
	}
	return row.view.Visible, true
}

// RebindObject advances one object to a new generation. Probes armed under an
// older generation become stale and may never alter visibility.
func (o *OcclusionFenceLedger) RebindObject(object string, generation uint64) (ObjectView, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	row, ok := o.objects[object]
	if !ok {
		return ObjectView{}, o.rejectLocked(ErrObjectUnbound)
	}
	if generation == 0 {
		return ObjectView{}, o.rejectLocked(ErrInvalidArgument)
	}

	row.view.Generation = generation
	return row.view, nil
}

// VisibilityStats reports the counters of the fence ledger.
func (o *OcclusionFenceLedger) VisibilityStats() VisibilityStats {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.stats
}

// ClearFrames drops every retained frame bin and probe while keeping object
// visibility. It reports how many probes were released.
func (o *OcclusionFenceLedger) ClearFrames() (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	released := len(o.probes)
	for _, fr := range o.frames {
		o.releaseFrameProbesLocked(fr)
	}
	o.frames = make(map[uint64]*frameRow)
	o.probes = make(map[string]*probeRow)
	o.frameOpen = false
	o.stats.Frames = 0
	o.stats.Pending = 0
	return released, nil
}

// FrameCount reports how many frame bins are retained.
func (o *OcclusionFenceLedger) FrameCount() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.frames)
}

// visibilityFreeze is the internal form sealed inside the opaque visibility
// envelope. It carries the seal sequence and counters so a thawed ledger
// resumes at the same accounting point.
type visibilityFreeze struct {
	Limits    FenceLimits
	Frame     uint64
	FrameOpen bool
	SealedSeq uint64
	Objects   []ObjectView
	Frames    []frameFreeze
	Probes    []ProbeView
	Stats     VisibilityStats
}

// frameFreeze is the serialized state of one frame bin.
type frameFreeze struct {
	View      FrameView
	Order     []string
	SealedSeq uint64
}

// marshalVisibilityFreeze encodes the payload that FreezeVisibility seals into
// its opaque envelope.
func marshalVisibilityFreeze(snap visibilityFreeze) ([]byte, error) {
	return json.Marshal(snap)
}

// FreezeVisibility exports objects, frame bins, probe states, seal sequences,
// generations and counters as opaque bytes.
func (o *OcclusionFenceLedger) FreezeVisibility() ([]byte, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	snap := visibilityFreeze{
		Limits:    o.cfg,
		Frame:     o.frame,
		FrameOpen: o.frameOpen,
		SealedSeq: o.sealedSeq,
		Objects:   make([]ObjectView, 0, len(o.objects)),
		Frames:    make([]frameFreeze, 0, len(o.frames)),
		Probes:    make([]ProbeView, 0, len(o.probes)),
		Stats:     o.stats,
	}
	for _, objectRow := range o.objects {
		snap.Objects = append(snap.Objects, objectRow.view)
	}
	for _, fr := range o.frames {
		view := o.refreshFrameViewLocked(fr)
		order := make([]string, len(fr.order))
		copy(order, fr.order)
		snap.Frames = append(snap.Frames, frameFreeze{
			View:      view,
			Order:     order,
			SealedSeq: fr.sealedSeq,
		})
	}
	for _, probe := range o.probes {
		snap.Probes = append(snap.Probes, probe.view)
	}

	return marshalVisibilityFreeze(snap)
}

// validateVisibilityFreeze checks a decoded envelope before it is allowed to
// replace the live ledger. Every cross-reference and state transition must be
// internally consistent.
func validateVisibilityFreeze(snap *visibilityFreeze) error {
	if !validFenceLimits(snap.Limits) {
		return ErrBadLedger
	}

	objects := make(map[string]struct{}, len(snap.Objects))
	for _, view := range snap.Objects {
		if view.Object == "" || view.Generation == 0 {
			return ErrBadLedger
		}
		if _, dup := objects[view.Object]; dup {
			return ErrBadLedger
		}
		objects[view.Object] = struct{}{}
	}

	frames := make(map[uint64]frameFreeze, len(snap.Frames))
	sealSeqs := make(map[uint64]struct{}, len(snap.Frames))
	var maxSealSeq uint64
	for _, ff := range snap.Frames {
		frameNumber := ff.View.Frame
		if frameNumber == 0 {
			return ErrBadLedger
		}
		if _, dup := frames[frameNumber]; dup {
			return ErrBadLedger
		}
		switch ff.View.State {
		case FrameOpen:
			if ff.SealedSeq != 0 {
				return ErrBadLedger
			}
		case FrameSealed, FrameCommitted, FrameExpired:
			if ff.SealedSeq == 0 || ff.SealedSeq > snap.SealedSeq {
				return ErrBadLedger
			}
			if _, dup := sealSeqs[ff.SealedSeq]; dup {
				return ErrBadLedger
			}
			sealSeqs[ff.SealedSeq] = struct{}{}
			if ff.SealedSeq > maxSealSeq {
				maxSealSeq = ff.SealedSeq
			}
		default:
			return ErrBadLedger
		}
		frames[frameNumber] = ff
	}
	if snap.SealedSeq < maxSealSeq {
		return ErrBadLedger
	}
	if snap.FrameOpen {
		current, ok := frames[snap.Frame]
		if !ok || current.View.State != FrameOpen {
			return ErrBadLedger
		}
	}

	probes := make(map[string]ProbeView, len(snap.Probes))
	membersByFrame := make(map[uint64][]string)
	for _, view := range snap.Probes {
		if view.ProbeID == "" || view.Generation == 0 {
			return ErrBadLedger
		}
		if _, dup := probes[view.ProbeID]; dup {
			return ErrBadLedger
		}
		if _, ok := objects[view.Object]; !ok {
			return ErrBadLedger
		}
		if _, ok := frames[view.Frame]; !ok {
			return ErrBadLedger
		}
		switch view.State {
		case ProbeArmed, ProbeResolved, ProbeCommitted, ProbeDropped:
		default:
			return ErrBadLedger
		}
		if view.Applied != (view.State == ProbeCommitted) {
			return ErrBadLedger
		}
		probes[view.ProbeID] = view
		membersByFrame[view.Frame] = append(membersByFrame[view.Frame], view.ProbeID)
	}

	for frameNumber, ff := range frames {
		ordered := make(map[string]struct{}, len(ff.Order))
		for _, probeID := range ff.Order {
			view, ok := probes[probeID]
			if !ok {
				return ErrBadLedger
			}
			if view.Frame != frameNumber {
				return ErrBadLedger
			}
			if _, dup := ordered[probeID]; dup {
				return ErrBadLedger
			}
			ordered[probeID] = struct{}{}
		}
		members := membersByFrame[frameNumber]
		if len(members) != len(ff.Order) {
			return ErrBadLedger
		}
		for _, probeID := range members {
			if _, ok := ordered[probeID]; !ok {
				return ErrBadLedger
			}
		}
	}

	stats := snap.Stats
	if stats.Bound < 0 || stats.Unbound < 0 || stats.Opened < 0 ||
		stats.Armed < 0 || stats.Resolved < 0 || stats.Sealed < 0 ||
		stats.Committed < 0 || stats.Dropped < 0 || stats.Rejected < 0 ||
		stats.Stale < 0 || stats.Visible < 0 || stats.Hidden < 0 ||
		stats.Scans < 0 || stats.Objects < 0 || stats.Frames < 0 || stats.Pending < 0 {
		return ErrBadLedger
	}
	return nil
}

// ThawVisibility replaces the whole ledger state with an exported payload after
// validating it completely. A malformed payload leaves the ledger untouched.
func (o *OcclusionFenceLedger) ThawVisibility(data []byte) error {
	var snap visibilityFreeze
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadLedger
	}
	if err := validateVisibilityFreeze(&snap); err != nil {
		return err
	}

	objects := make(map[string]*objectRow, len(snap.Objects))
	for i := range snap.Objects {
		view := snap.Objects[i]
		objects[view.Object] = &objectRow{view: view}
	}

	frames := make(map[uint64]*frameRow, len(snap.Frames))
	for i := range snap.Frames {
		frozen := snap.Frames[i]
		order := make([]string, len(frozen.Order))
		copy(order, frozen.Order)
		frames[frozen.View.Frame] = &frameRow{
			view:      frozen.View,
			order:     order,
			sealedSeq: frozen.SealedSeq,
		}
	}

	probes := make(map[string]*probeRow, len(snap.Probes))
	for i := range snap.Probes {
		view := snap.Probes[i]
		probes[view.ProbeID] = &probeRow{view: view}
	}

	o.mu.Lock()
	defer o.mu.Unlock()

	o.cfg = snap.Limits
	o.frame = snap.Frame
	o.frameOpen = snap.FrameOpen
	o.sealedSeq = snap.SealedSeq
	o.objects = objects
	o.frames = frames
	o.probes = probes
	o.stats = snap.Stats

	o.stats.Objects = len(objects)
	o.stats.Frames = len(frames)
	pending := 0
	for _, probe := range probes {
		if probeStatePending(probe.view.State) {
			pending++
		}
	}
	o.stats.Pending = pending
	return nil
}
