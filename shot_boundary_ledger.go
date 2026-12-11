package task

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"sync"
)

// Errors reported by the shot boundary ledger.
var (
	ErrInvalidArgument     = errors.New("invalid argument")
	ErrStreamExists        = errors.New("stream already open")
	ErrStreamMissing       = errors.New("stream not open")
	ErrStreamCap           = errors.New("stream capacity exhausted")
	ErrEpochStale          = errors.New("stale decode epoch")
	ErrFrameBehind         = errors.New("frame does not advance the stream")
	ErrBoundaryCap         = errors.New("boundary capacity exhausted")
	ErrBoundaryMissing     = errors.New("boundary not found")
	ErrBoundaryNotAdjacent = errors.New("keyframe outside the shot range")
	ErrShotSealed          = errors.New("current shot is sealed")
	ErrRevokeExpired       = errors.New("revoke grace window expired")
	ErrBadTimeline         = errors.New("malformed timeline payload")
)

// Boundary states.
const (
	BoundaryCandidate = "candidate"
	BoundaryConfirmed = "confirmed"
	BoundaryAnchored  = "anchored"
	BoundaryRevoked   = "revoked"
	BoundaryMerged    = "merged"
)

const (
	maxPPM           = 1_000_000
	maxCompareBudget = 256
	timelineChecksum = "sha256"
)

// CutLimits bounds one shot boundary ledger. MaxStreams is the number of open
// streams, MaxBoundaries the per-stream boundary count, EvidenceFrames the
// sliding evidence window, DefaultLowPPM and DefaultHighPPM the two hysteresis
// planes, DefaultRevokeGrace the revocation grace in frames and
// MaxComparePerObserve the evidence rows one observation may inspect.
type CutLimits struct {
	MaxStreams           int
	MaxBoundaries        int
	EvidenceFrames       int
	DefaultLowPPM        int
	DefaultHighPPM       int
	DefaultRevokeGrace   int
	MaxComparePerObserve int
}

// StreamView is the externally visible state of one video stream.
type StreamView struct {
	StreamID    string
	Epoch       uint64
	AnchorFrame int64
	Observed    int64
	Boundaries  int
	LowPPM      int
	HighPPM     int
	RevokeGrace int
	Sealed      bool
}

// BoundaryView is one confirmed or anchored scene boundary.
type BoundaryView struct {
	StreamID  string
	Index     int
	Frame     int64
	LumaPPM   int
	ChromaPPM int
	Votes     int
	State     string
	Epoch     uint64
}

// ObserveView is the outcome of one frame observation.
type ObserveView struct {
	StreamID  string
	Frame     int64
	LumaPPM   int
	ChromaPPM int
	Candidate bool
	Confirmed bool
	Boundary  int
	Votes     int
	Compared  int
}

// RangeView is one shot range between two boundaries.
type RangeView struct {
	StreamID   string
	Index      int
	StartFrame int64
	EndFrame   int64
	Closed     bool
}

// CutLedgerStats counts the activity of one shot boundary ledger.
type CutLedgerStats struct {
	Streams    int
	Opens      int64
	Closes     int64
	Observes   int64
	Candidates int64
	Confirms   int64
	Anchors    int64
	Revokes    int64
	Merges     int64
	Seals      int64
	Rejected   int64
	Compares   int64
}

// evidenceRow keeps one observed frame difference inside the sliding window.
type evidenceRow struct {
	Frame     int64  `json:"frame"`
	LumaPPM   int    `json:"lumaPPM"`
	ChromaPPM int    `json:"chromaPPM"`
	Epoch     uint64 `json:"epoch"`
	Candidate bool   `json:"candidate"`
}

// boundaryRecord keeps the live view and the original confirmation position
// used by the revocation window.
type boundaryRecord struct {
	view        BoundaryView
	originFrame int64
}

// streamEntry keeps one stream, its evidence window and its shot boundaries.
type streamEntry struct {
	view              StreamView
	lastFrame         int64
	evidence          []evidenceRow
	evidenceCap       int
	evHead            int
	evLen             int
	pendingCandidates int
	boundaries        []*boundaryRecord
	history           []*boundaryRecord
}

// ShotLedger accumulates dual-plane frame evidence and confirms scene cuts
// with hysteresis, keyframe anchoring and revocation.
type ShotLedger struct {
	cfg     CutLimits
	mu      sync.Mutex
	streams map[string]*streamEntry
	stats   CutLedgerStats
}

// NewShotLedger builds an empty ledger with the given bounds.
func NewShotLedger(cfg CutLimits) *ShotLedger {
	return &ShotLedger{
		cfg:     cfg,
		streams: make(map[string]*streamEntry),
	}
}

func validateCutLimits(cfg CutLimits) error {
	if cfg.MaxStreams <= 0 || cfg.MaxBoundaries <= 0 || cfg.EvidenceFrames <= 0 {
		return ErrInvalidArgument
	}
	if cfg.DefaultLowPPM <= 0 || cfg.DefaultHighPPM <= 0 {
		return ErrInvalidArgument
	}
	if cfg.DefaultLowPPM > maxPPM || cfg.DefaultHighPPM > maxPPM || cfg.DefaultLowPPM > cfg.DefaultHighPPM {
		return ErrInvalidArgument
	}
	if cfg.DefaultRevokeGrace < 0 || cfg.MaxComparePerObserve <= 0 {
		return ErrInvalidArgument
	}
	return nil
}

func planeVotes(lumaPPM, chromaPPM, lowPPM int) int {
	votes := 0
	if lumaPPM >= lowPPM {
		votes++
	}
	if chromaPPM >= lowPPM {
		votes++
	}
	return votes
}

func (s *streamEntry) reindexBoundariesLocked() {
	for index, record := range s.boundaries {
		record.view.Index = index
	}
	s.view.Boundaries = len(s.boundaries)
}

func (s *streamEntry) candidateBaseFrameLocked() int64 {
	if count := len(s.boundaries); count > 0 {
		return s.boundaries[count-1].view.Frame
	}
	return s.view.AnchorFrame
}

// appendEvidenceLocked stores one row in a fixed-capacity ring. The only row
// read while maintaining the candidate ticket count is the row being evicted;
// observation therefore does not rescan the complete evidence history.
func (s *streamEntry) appendEvidenceLocked(row evidenceRow) {
	if s.evidenceCap <= 0 {
		s.evidenceCap = len(s.evidence)
	}
	if len(s.evidence) != s.evidenceCap {
		s.evidence = make([]evidenceRow, s.evidenceCap)
	}

	if s.evLen < s.evidenceCap {
		position := (s.evHead + s.evLen) % s.evidenceCap
		s.evidence[position] = row
		s.evLen++
		return
	}

	evicted := s.evidence[s.evHead]
	if evicted.Candidate && evicted.Epoch == s.view.Epoch && evicted.Frame > s.candidateBaseFrameLocked() {
		if s.pendingCandidates > 0 {
			s.pendingCandidates--
		}
	}
	s.evidence[s.evHead] = row
	s.evHead = (s.evHead + 1) % s.evidenceCap
}

func (s *streamEntry) evidenceSnapshotLocked() []evidenceRow {
	rows := make([]evidenceRow, 0, s.evLen)
	for offset := 0; offset < s.evLen; offset++ {
		position := (s.evHead + offset) % s.evidenceCap
		rows = append(rows, s.evidence[position])
	}
	return rows
}

func (s *streamEntry) recomputePendingCandidatesLocked() {
	baseFrame := s.candidateBaseFrameLocked()
	pending := 0
	for offset := 0; offset < s.evLen; offset++ {
		position := (s.evHead + offset) % s.evidenceCap
		row := s.evidence[position]
		if row.Epoch == s.view.Epoch && row.Candidate && row.Frame > baseFrame {
			pending++
		}
	}
	s.pendingCandidates = pending
}

func (s *streamEntry) recalculateCandidateFlagsLocked() {
	for offset := 0; offset < s.evLen; offset++ {
		position := (s.evHead + offset) % s.evidenceCap
		row := &s.evidence[position]
		row.Candidate = planeVotes(row.LumaPPM, row.ChromaPPM, s.view.LowPPM) == 2
	}
	s.recomputePendingCandidatesLocked()
}

func (s *streamEntry) resizeEvidenceLocked(capacity int) {
	rows := s.evidenceSnapshotLocked()
	if len(rows) > capacity {
		rows = rows[len(rows)-capacity:]
	}
	s.evidence = make([]evidenceRow, capacity)
	copy(s.evidence, rows)
	s.evidenceCap = capacity
	s.evHead = 0
	s.evLen = len(rows)
	s.recomputePendingCandidatesLocked()
}

func (s *streamEntry) addBoundaryLocked(streamID string, frame int64, lumaPPM, chromaPPM, votes int, epoch uint64) *boundaryRecord {
	view := BoundaryView{
		StreamID:  streamID,
		Index:     len(s.boundaries),
		Frame:     frame,
		LumaPPM:   lumaPPM,
		ChromaPPM: chromaPPM,
		Votes:     votes,
		State:     BoundaryConfirmed,
		Epoch:     epoch,
	}
	record := &boundaryRecord{view: view, originFrame: frame}
	s.boundaries = append(s.boundaries, record)
	s.history = append(s.history, record)
	s.reindexBoundariesLocked()
	s.pendingCandidates = 0
	return record
}

func (s *streamEntry) findLiveBoundaryByFrameLocked(frame int64) (*boundaryRecord, int) {
	for index, record := range s.boundaries {
		if record.view.Frame == frame {
			return record, index
		}
	}
	return nil, -1
}

func shotRangeLocked(stream *streamEntry, index int) (RangeView, bool) {
	boundaryCount := len(stream.boundaries)
	if index < 0 || index > boundaryCount {
		return RangeView{}, false
	}

	if index < boundaryCount {
		startFrame := stream.view.AnchorFrame
		if index > 0 {
			startFrame = stream.boundaries[index-1].view.Frame
		}
		return RangeView{
			StreamID:   stream.view.StreamID,
			Index:      index,
			StartFrame: startFrame,
			EndFrame:   stream.boundaries[index].view.Frame,
			Closed:     true,
		}, true
	}

	startFrame := stream.view.AnchorFrame
	if boundaryCount > 0 {
		startFrame = stream.boundaries[boundaryCount-1].view.Frame
	}
	return RangeView{
		StreamID:   stream.view.StreamID,
		Index:      index,
		StartFrame: startFrame,
		EndFrame:   stream.lastFrame,
		Closed:     false,
	}, true
}

func (l *ShotLedger) sortedStreamIDsLocked() []string {
	ids := make([]string, 0, len(l.streams))
	for id := range l.streams {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func streamViewLocked(stream *streamEntry) StreamView {
	view := stream.view
	view.Boundaries = len(stream.boundaries)
	return view
}

// ApplyLimits replaces the bounds without discarding open streams.
func (l *ShotLedger) ApplyLimits(cfg CutLimits) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if err := validateCutLimits(cfg); err != nil {
		l.stats.Rejected++
		return err
	}

	l.cfg = cfg
	for _, stream := range l.streams {
		stream.resizeEvidenceLocked(cfg.EvidenceFrames)
	}
	return nil
}

// Limits returns the bounds the ledger was built with.
func (l *ShotLedger) Limits() CutLimits {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

// OpenStream opens one video stream at the given anchor frame with decode
// epoch one.
func (l *ShotLedger) OpenStream(id string, anchorFrame int64) (StreamView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if id == "" || anchorFrame < 0 {
		l.stats.Rejected++
		return StreamView{}, ErrInvalidArgument
	}
	if _, exists := l.streams[id]; exists {
		l.stats.Rejected++
		return StreamView{}, ErrStreamExists
	}
	if err := validateCutLimits(l.cfg); err != nil {
		l.stats.Rejected++
		return StreamView{}, err
	}
	if len(l.streams) >= l.cfg.MaxStreams {
		l.stats.Rejected++
		return StreamView{}, ErrStreamCap
	}

	view := StreamView{
		StreamID:    id,
		Epoch:       1,
		AnchorFrame: anchorFrame,
		Observed:    0,
		Boundaries:  0,
		LowPPM:      l.cfg.DefaultLowPPM,
		HighPPM:     l.cfg.DefaultHighPPM,
		RevokeGrace: l.cfg.DefaultRevokeGrace,
		Sealed:      false,
	}
	capacity := l.cfg.EvidenceFrames
	stream := &streamEntry{
		view:        view,
		lastFrame:   anchorFrame,
		evidence:    make([]evidenceRow, capacity),
		evidenceCap: capacity,
	}
	l.streams[id] = stream
	l.stats.Opens++
	l.stats.Streams = len(l.streams)
	return view, nil
}

// CloseStream drops one stream together with its evidence and boundaries.
func (l *ShotLedger) CloseStream(id string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if _, exists := l.streams[id]; !exists {
		return ErrStreamMissing
	}
	delete(l.streams, id)
	l.stats.Closes++
	l.stats.Streams = len(l.streams)
	return nil
}

// StreamInfo reports the public view of one stream.
func (l *ShotLedger) StreamInfo(id string) (StreamView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	stream, exists := l.streams[id]
	if !exists {
		return StreamView{}, false
	}
	return streamViewLocked(stream), true
}

// ListStreams reports every open stream ordered by identifier.
func (l *ShotLedger) ListStreams() []StreamView {
	l.mu.Lock()
	defer l.mu.Unlock()

	views := make([]StreamView, 0, len(l.streams))
	for _, id := range l.sortedStreamIDsLocked() {
		views = append(views, streamViewLocked(l.streams[id]))
	}
	return views
}

// ObserveFrame records one frame difference in the evidence window. A cut is
// confirmed when both planes clear the high threshold, or when two candidate
// observations accumulate since the last boundary.
func (l *ShotLedger) ObserveFrame(id string, frame int64, lumaPPM, chromaPPM int, epoch uint64) (ObserveView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	stream, exists := l.streams[id]
	if !exists {
		return ObserveView{}, ErrStreamMissing
	}
	if stream.view.Sealed {
		l.stats.Rejected++
		return ObserveView{}, ErrShotSealed
	}
	if epoch != stream.view.Epoch {
		l.stats.Rejected++
		return ObserveView{}, ErrEpochStale
	}
	if frame <= stream.lastFrame {
		l.stats.Rejected++
		return ObserveView{}, ErrFrameBehind
	}
	if lumaPPM < 0 || chromaPPM < 0 {
		l.stats.Rejected++
		return ObserveView{}, ErrInvalidArgument
	}

	votes := planeVotes(lumaPPM, chromaPPM, stream.view.LowPPM)
	candidate := votes == 2
	highPlane := lumaPPM >= stream.view.HighPPM || chromaPPM >= stream.view.HighPPM
	nextPending := stream.pendingCandidates
	if candidate {
		nextPending++
	}
	wouldConfirm := candidate && (highPlane || nextPending >= 2)
	if wouldConfirm && len(stream.boundaries) >= l.cfg.MaxBoundaries {
		l.stats.Rejected++
		return ObserveView{}, ErrBoundaryCap
	}

	row := evidenceRow{
		Frame:     frame,
		LumaPPM:   lumaPPM,
		ChromaPPM: chromaPPM,
		Epoch:     epoch,
		Candidate: candidate,
	}
	stream.appendEvidenceLocked(row)
	stream.view.Observed++
	stream.lastFrame = frame

	l.stats.Observes++
	l.stats.Compares++
	if candidate {
		l.stats.Candidates++
		stream.pendingCandidates++
	}

	result := ObserveView{
		StreamID:  id,
		Frame:     frame,
		LumaPPM:   lumaPPM,
		ChromaPPM: chromaPPM,
		Candidate: candidate,
		Boundary:  -1,
		Votes:     votes,
		Compared:  1,
	}

	if !candidate || (!highPlane && stream.pendingCandidates < 2) {
		return result, nil
	}

	record := stream.addBoundaryLocked(id, frame, lumaPPM, chromaPPM, votes, epoch)
	l.stats.Confirms++
	result.Confirmed = true
	result.Boundary = record.view.Index
	result.Votes = record.view.Votes
	return result, nil
}

// AnchorKeyframe moves one confirmed boundary onto a keyframe inside its shot
// range.
func (l *ShotLedger) AnchorKeyframe(id string, frame, keyframe int64) (BoundaryView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	stream, exists := l.streams[id]
	if !exists {
		return BoundaryView{}, ErrStreamMissing
	}
	if stream.view.Sealed {
		l.stats.Rejected++
		return BoundaryView{}, ErrShotSealed
	}

	record, index := stream.findLiveBoundaryByFrameLocked(frame)
	if record == nil {
		l.stats.Rejected++
		return BoundaryView{}, ErrBoundaryMissing
	}

	rangeEnd := stream.lastFrame
	if index+1 < len(stream.boundaries) {
		rangeEnd = stream.boundaries[index+1].view.Frame
	}
	if keyframe < record.view.Frame || keyframe > rangeEnd ||
		(index+1 < len(stream.boundaries) && keyframe >= rangeEnd) {
		l.stats.Rejected++
		return BoundaryView{}, ErrBoundaryNotAdjacent
	}

	record.view.Frame = keyframe
	record.view.State = BoundaryAnchored
	stream.reindexBoundariesLocked()
	stream.recomputePendingCandidatesLocked()
	l.stats.Anchors++
	return record.view, nil
}

// ConfirmCut records an explicit cut at one frame.
func (l *ShotLedger) ConfirmCut(id string, frame int64) (BoundaryView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	stream, exists := l.streams[id]
	if !exists {
		return BoundaryView{}, ErrStreamMissing
	}
	if stream.view.Sealed {
		l.stats.Rejected++
		return BoundaryView{}, ErrShotSealed
	}
	if frame < 0 || frame <= stream.lastFrame {
		l.stats.Rejected++
		return BoundaryView{}, ErrFrameBehind
	}
	if len(stream.boundaries) >= l.cfg.MaxBoundaries {
		l.stats.Rejected++
		return BoundaryView{}, ErrBoundaryCap
	}

	record := stream.addBoundaryLocked(id, frame, 0, 0, 0, stream.view.Epoch)
	stream.lastFrame = frame
	l.stats.Confirms++
	return record.view, nil
}

// RevokeCut retracts one boundary inside its revocation grace window.
func (l *ShotLedger) RevokeCut(id string, frame int64) (BoundaryView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	stream, exists := l.streams[id]
	if !exists {
		return BoundaryView{}, ErrStreamMissing
	}
	if stream.view.Sealed {
		l.stats.Rejected++
		return BoundaryView{}, ErrShotSealed
	}

	record, index := stream.findLiveBoundaryByFrameLocked(frame)
	if record == nil {
		l.stats.Rejected++
		return BoundaryView{}, ErrBoundaryMissing
	}

	elapsedFrames := stream.lastFrame - record.originFrame
	if elapsedFrames < 0 || elapsedFrames > int64(stream.view.RevokeGrace) {
		l.stats.Rejected++
		return BoundaryView{}, ErrRevokeExpired
	}

	record.view.State = BoundaryRevoked
	stream.boundaries = append(stream.boundaries[:index], stream.boundaries[index+1:]...)
	stream.reindexBoundariesLocked()
	stream.recomputePendingCandidatesLocked()
	l.stats.Revokes++
	return record.view, nil
}

// MergeShots folds one boundary into its neighbours and reports the stream.
func (l *ShotLedger) MergeShots(id string, index int) (StreamView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	stream, exists := l.streams[id]
	if !exists {
		return StreamView{}, ErrStreamMissing
	}
	if stream.view.Sealed {
		l.stats.Rejected++
		return StreamView{}, ErrShotSealed
	}
	if index < 0 || index >= len(stream.boundaries) {
		l.stats.Rejected++
		return StreamView{}, ErrBoundaryMissing
	}

	record := stream.boundaries[index]
	record.view.State = BoundaryMerged
	stream.boundaries = append(stream.boundaries[:index], stream.boundaries[index+1:]...)
	stream.reindexBoundariesLocked()
	stream.recomputePendingCandidatesLocked()
	l.stats.Merges++
	return streamViewLocked(stream), nil
}

// SealShot freezes one stream so later observations and cuts are rejected.
func (l *ShotLedger) SealShot(id string) (StreamView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	stream, exists := l.streams[id]
	if !exists {
		return StreamView{}, ErrStreamMissing
	}
	if !stream.view.Sealed {
		stream.view.Sealed = true
		l.stats.Seals++
	}
	return streamViewLocked(stream), nil
}

// BoundaryAt reports one live boundary of one stream.
func (l *ShotLedger) BoundaryAt(id string, index int) (BoundaryView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	stream, exists := l.streams[id]
	if !exists || index < 0 || index >= len(stream.boundaries) {
		return BoundaryView{}, false
	}
	view := stream.boundaries[index].view
	view.Index = index
	return view, true
}

// Boundaries reports every live boundary of one stream in frame order.
func (l *ShotLedger) Boundaries(id string) ([]BoundaryView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	stream, exists := l.streams[id]
	if !exists {
		return nil, ErrStreamMissing
	}
	boundaries := make([]BoundaryView, 0, len(stream.boundaries))
	for index, record := range stream.boundaries {
		view := record.view
		view.Index = index
		boundaries = append(boundaries, view)
	}
	return boundaries, nil
}

// BoundaryHistory reports every boundary record, including revoked and merged
// records, in creation order. It is the durable audit trail for a timeline.
func (l *ShotLedger) BoundaryHistory(id string) ([]BoundaryView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	stream, exists := l.streams[id]
	if !exists {
		return nil, ErrStreamMissing
	}
	history := make([]BoundaryView, 0, len(stream.history))
	for _, record := range stream.history {
		history = append(history, record.view)
	}
	return history, nil
}

// RevokedBoundaries reports the retained revocation traces of one stream.
func (l *ShotLedger) RevokedBoundaries(id string) ([]BoundaryView, error) {
	history, err := l.BoundaryHistory(id)
	if err != nil {
		return nil, err
	}
	revoked := make([]BoundaryView, 0)
	for _, boundary := range history {
		if boundary.State == BoundaryRevoked {
			revoked = append(revoked, boundary)
		}
	}
	return revoked, nil
}

// CurrentShot reports the open shot of one stream.
func (l *ShotLedger) CurrentShot(id string) (RangeView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	stream, exists := l.streams[id]
	if !exists {
		return RangeView{}, false
	}
	return shotRangeLocked(stream, len(stream.boundaries))
}

// ShotRange reports one shot range of one stream.
func (l *ShotLedger) ShotRange(id string, index int) (RangeView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	stream, exists := l.streams[id]
	if !exists {
		return RangeView{}, false
	}
	return shotRangeLocked(stream, index)
}

// SetHysteresis sets the low and high frame-difference planes of one stream in
// parts per million.
func (l *ShotLedger) SetHysteresis(id string, lowPPM, highPPM int) (StreamView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	stream, exists := l.streams[id]
	if !exists {
		return StreamView{}, ErrStreamMissing
	}
	if lowPPM <= 0 || highPPM <= 0 || lowPPM > maxPPM || highPPM > maxPPM || lowPPM > highPPM {
		l.stats.Rejected++
		return StreamView{}, ErrInvalidArgument
	}

	stream.view.LowPPM = lowPPM
	stream.view.HighPPM = highPPM
	stream.recalculateCandidateFlagsLocked()
	return streamViewLocked(stream), nil
}

// Hysteresis reports the two frame-difference planes of one stream.
func (l *ShotLedger) Hysteresis(id string) (int, int, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	stream, exists := l.streams[id]
	if !exists {
		return 0, 0, false
	}
	return stream.view.LowPPM, stream.view.HighPPM, true
}

// SetRevokeGrace changes the revocation grace of one stream in frames.
func (l *ShotLedger) SetRevokeGrace(id string, frames int) (StreamView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	stream, exists := l.streams[id]
	if !exists {
		return StreamView{}, ErrStreamMissing
	}
	if frames < 0 {
		l.stats.Rejected++
		return StreamView{}, ErrInvalidArgument
	}
	stream.view.RevokeGrace = frames
	return streamViewLocked(stream), nil
}

// RebindGeneration moves one stream to a new decode epoch and clears the
// evidence window accumulated under the old epoch.
func (l *ShotLedger) RebindGeneration(id string, epoch uint64) (StreamView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	stream, exists := l.streams[id]
	if !exists {
		return StreamView{}, ErrStreamMissing
	}
	if epoch <= stream.view.Epoch {
		l.stats.Rejected++
		return StreamView{}, ErrEpochStale
	}

	stream.view.Epoch = epoch
	stream.evidence = make([]evidenceRow, stream.evidenceCap)
	stream.evHead = 0
	stream.evLen = 0
	stream.pendingCandidates = 0
	return streamViewLocked(stream), nil
}

// ObservedFrames reports how many frame differences one stream has recorded.
func (l *ShotLedger) ObservedFrames(id string) int64 {
	l.mu.Lock()
	defer l.mu.Unlock()

	stream, exists := l.streams[id]
	if !exists {
		return 0
	}
	return stream.view.Observed
}

// Stats reports the counters of the ledger.
func (l *ShotLedger) Stats() CutLedgerStats {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.stats
}

func (l *ShotLedger) snapshotStateLocked() timelineState {
	streams := make([]streamState, 0, len(l.streams))
	for _, id := range l.sortedStreamIDsLocked() {
		stream := l.streams[id]
		view := streamViewLocked(stream)
		boundaries := make([]BoundaryView, 0, len(stream.history))
		for _, record := range stream.history {
			boundaries = append(boundaries, record.view)
		}
		streams = append(streams, streamState{
			View:       view,
			LastFrame:  stream.lastFrame,
			Evidence:   stream.evidenceSnapshotLocked(),
			Boundaries: boundaries,
		})
	}
	stats := l.stats
	stats.Streams = len(streams)
	return timelineState{
		Checksum: "",
		Config:   l.cfg,
		Streams:  streams,
		Stats:    stats,
	}
}

// ExportTimeline serializes the streams, evidence windows, boundaries and
// counters as an opaque byte string.
func (l *ShotLedger) ExportTimeline() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	state := l.snapshotStateLocked()
	canonical, err := marshalTimelineState(state)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(canonical)
	state.Checksum = timelineChecksum + ":" + hex.EncodeToString(digest[:])
	return marshalTimelineState(state)
}

func decodeTimelinePayload(data []byte) (timelineState, error) {
	var state timelineState
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&state); err != nil {
		return timelineState{}, err
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return timelineState{}, errors.New("timeline payload has trailing data")
	}
	return state, nil
}

func validateTimelineState(state *timelineState) error {
	if err := validateCutLimits(state.Config); err != nil {
		return err
	}
	if len(state.Streams) > state.Config.MaxStreams {
		return ErrBadTimeline
	}
	if state.Stats.Streams != len(state.Streams) {
		return ErrBadTimeline
	}
	if state.Stats.Opens < 0 || state.Stats.Closes < 0 || state.Stats.Observes < 0 ||
		state.Stats.Candidates < 0 || state.Stats.Confirms < 0 || state.Stats.Anchors < 0 ||
		state.Stats.Revokes < 0 || state.Stats.Merges < 0 || state.Stats.Seals < 0 ||
		state.Stats.Rejected < 0 || state.Stats.Compares < 0 {
		return ErrBadTimeline
	}

	seenStreams := make(map[string]struct{}, len(state.Streams))
	for _, saved := range state.Streams {
		view := saved.View
		if view.StreamID == "" {
			return ErrBadTimeline
		}
		if _, duplicate := seenStreams[view.StreamID]; duplicate {
			return ErrBadTimeline
		}
		seenStreams[view.StreamID] = struct{}{}

		if view.LowPPM <= 0 || view.HighPPM <= 0 || view.LowPPM > view.HighPPM || view.HighPPM > maxPPM {
			return ErrBadTimeline
		}
		if view.RevokeGrace < 0 || view.Observed < 0 || view.Boundaries < 0 ||
			saved.LastFrame < view.AnchorFrame {
			return ErrBadTimeline
		}
		if len(saved.Evidence) > state.Config.EvidenceFrames {
			return ErrBadTimeline
		}
		for _, row := range saved.Evidence {
			if row.Frame <= view.AnchorFrame || row.Epoch != view.Epoch ||
				row.LumaPPM < 0 || row.ChromaPPM < 0 {
				return ErrBadTimeline
			}
		}

		liveCount := 0
		liveFrames := make(map[int64]struct{})
		for _, boundary := range saved.Boundaries {
			if boundary.StreamID != view.StreamID || boundary.Epoch == 0 ||
				boundary.Epoch > view.Epoch || boundary.Frame < view.AnchorFrame ||
				boundary.Index < 0 || boundary.LumaPPM < 0 || boundary.ChromaPPM < 0 ||
				boundary.Votes < 0 {
				return ErrBadTimeline
			}
			switch boundary.State {
			case BoundaryConfirmed, BoundaryAnchored:
				liveCount++
				if _, duplicate := liveFrames[boundary.Frame]; duplicate {
					return ErrBadTimeline
				}
				liveFrames[boundary.Frame] = struct{}{}
			case BoundaryRevoked, BoundaryMerged:
			default:
				return ErrBadTimeline
			}
		}
		if view.Boundaries != liveCount || liveCount > state.Config.MaxBoundaries {
			return ErrBadTimeline
		}
	}
	return nil
}

func buildStreamsFromState(state *timelineState) map[string]*streamEntry {
	streams := make(map[string]*streamEntry, len(state.Streams))
	for _, saved := range state.Streams {
		view := saved.View
		capacity := state.Config.EvidenceFrames
		stream := &streamEntry{
			view:        view,
			lastFrame:   saved.LastFrame,
			evidence:    make([]evidenceRow, capacity),
			evidenceCap: capacity,
			evLen:       len(saved.Evidence),
		}
		copy(stream.evidence, saved.Evidence)

		for _, savedBoundary := range saved.Boundaries {
			boundary := savedBoundary
			record := &boundaryRecord{view: boundary, originFrame: boundary.Frame}
			stream.history = append(stream.history, record)
			if boundary.State == BoundaryConfirmed || boundary.State == BoundaryAnchored {
				stream.boundaries = append(stream.boundaries, record)
			}
		}
		sort.SliceStable(stream.boundaries, func(i, j int) bool {
			return stream.boundaries[i].view.Frame < stream.boundaries[j].view.Frame
		})
		stream.reindexBoundariesLocked()
		stream.recomputePendingCandidatesLocked()
		streams[view.StreamID] = stream
	}
	return streams
}

// LoadTimeline replaces the whole ledger with an exported payload after
// validating all of it. A malformed payload leaves the ledger untouched.
func (l *ShotLedger) LoadTimeline(data []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	state, err := decodeTimelinePayload(data)
	if err != nil {
		return ErrBadTimeline
	}
	if state.Checksum != "" {
		canonical := timelineState{
			Config:  state.Config,
			Streams: state.Streams,
			Stats:   state.Stats,
		}
		canonicalBytes, err := marshalTimelineState(canonical)
		if err != nil {
			return ErrBadTimeline
		}
		digest := sha256.Sum256(canonicalBytes)
		wantChecksum := timelineChecksum + ":" + hex.EncodeToString(digest[:])
		if subtle.ConstantTimeCompare([]byte(state.Checksum), []byte(wantChecksum)) != 1 {
			return ErrBadTimeline
		}
	}
	if err := validateTimelineState(&state); err != nil {
		return ErrBadTimeline
	}

	streams := buildStreamsFromState(&state)
	l.cfg = state.Config
	l.streams = streams
	l.stats = state.Stats
	l.stats.Streams = len(streams)
	return nil
}

// timelineState is the serialized form sealed inside an export payload.
type timelineState struct {
	Checksum string         `json:"checksum,omitempty"`
	Config   CutLimits      `json:"config"`
	Streams  []streamState  `json:"streams"`
	Stats    CutLedgerStats `json:"stats"`
}

// streamState is the serialized state of one video stream.
type streamState struct {
	View       StreamView     `json:"view"`
	LastFrame  int64          `json:"lastFrame"`
	Evidence   []evidenceRow  `json:"evidence"`
	Boundaries []BoundaryView `json:"boundaries"`
}

// marshalTimelineState encodes the payload that ExportTimeline seals.
func marshalTimelineState(state timelineState) ([]byte, error) {
	return json.Marshal(state)
}
