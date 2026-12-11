package task

import (
	"encoding/binary"
	"errors"
	"hash"
	"hash/fnv"
	"sort"
	"sync"
)

// Errors reported by the response envelope gate.
var (
	ErrInvalidArgument     = errors.New("invalid argument")
	ErrEnvelopeExists      = errors.New("envelope already reserved")
	ErrEnvelopeMissing     = errors.New("envelope not found")
	ErrEnvelopeCap         = errors.New("envelope capacity exhausted")
	ErrEnvelopeBytesCap    = errors.New("envelope byte budget exhausted")
	ErrSegmentCap          = errors.New("segment count budget exhausted")
	ErrSegmentBytesCap     = errors.New("segment byte budget exhausted")
	ErrBufferCap           = errors.New("shared buffer budget exhausted")
	ErrSegmentDuplicate    = errors.New("segment sequence already used")
	ErrSegmentOrder        = errors.New("segment sequence is out of order")
	ErrEnvelopeSealed      = errors.New("envelope is already sealed")
	ErrEnvelopePublished   = errors.New("envelope is already published")
	ErrEnvelopeDrained     = errors.New("envelope is already drained")
	ErrEnvelopeQuarantined = errors.New("envelope is quarantined")
	ErrNotSealed           = errors.New("envelope is not sealed")
	ErrNotPublished        = errors.New("envelope is not published")
	ErrManifestMismatch    = errors.New("manifest does not match the received segments")
	ErrPeerGone            = errors.New("downstream peer is gone")
	ErrDrainComplete       = errors.New("all segments have been acknowledged")
	ErrAckOrder            = errors.New("segment acknowledgement is out of order")
	ErrEnvelopeActive      = errors.New("envelope is still active")
	ErrEnvelopeReleased    = errors.New("envelope has been released")
	ErrBadExport           = errors.New("malformed buffer export")
)

// Envelope states kept by the gate.
const (
	EnvelopeAssembling  = "assembling"
	EnvelopeSealed      = "sealed"
	EnvelopePublished   = "published"
	EnvelopeDrained     = "drained"
	EnvelopeQuarantined = "quarantined"
	EnvelopeReleased    = "released"
)

// Segment states kept by the gate.
const (
	SegmentBuffered = "buffered"
	SegmentAcked    = "acked"
)

// BufferLimits bounds one response envelope gate.
type BufferLimits struct {
	MaxEnvelopes           int
	MaxBufferedBytes       int64
	MaxEnvelopeBytes       int64
	MaxSegmentsPerEnvelope int
	MaxSegmentBytes        int64
}

// EnvelopeView is the externally visible state of one response envelope.
type EnvelopeView struct {
	ID               string
	State            string
	DeclaredSegments int
	DeclaredBytes    int64
	Segments         int
	BodyBytes        int64
	Acked            int
	PeerGone         bool
	Sequence         uint64
}

// SegmentView is the externally visible state of one response segment.
type SegmentView struct {
	EnvelopeID string
	Seq        int
	Bytes      int64
	Checksum   int64
	Acked      bool
}

// ManifestView is the sealed shape of one response envelope.
type ManifestView struct {
	EnvelopeID string
	Segments   int
	Bytes      int64
	Checksum   int64
	Sequence   uint64
}

// PublishView is the outcome of publishing one response envelope.
type PublishView struct {
	EnvelopeID string
	Segments   int
	Bytes      int64
	Checksum   int64
	Cursor     int
	Sequence   uint64
}

// CursorView is the delivery position of one published envelope.
type CursorView struct {
	EnvelopeID     string
	Acked          int
	Next           int
	RemainingBytes int64
}

// BufferStats counts the activity of one gate.
type BufferStats struct {
	Envelopes      int
	Assembling     int
	Sealed         int
	Published      int
	Drained        int
	Quarantined    int
	Released       int
	Segments       int
	BodyBytes      int64
	ForwardedBytes int64
	BufferedBytes  int64
	Rejected       int
}

// ResponseEnvelopeGate assembles upstream response segments into envelopes,
// seals their declared shape and publishes them once for downstream delivery.
type ResponseEnvelopeGate struct {
	limits    BufferLimits
	mu        sync.Mutex
	seq       uint64
	envelopes map[string]*envelopeEntry
	released  map[string]struct{}
	stats     BufferStats
}

// envelopeEntry is one envelope and the state that is not part of its public
// view.
type envelopeEntry struct {
	view      EnvelopeView
	segments  []segmentEntry
	checksum  int64
	cursor    int
	heldBytes int64
	sealed    bool
}

// segmentEntry is the compact ledger descriptor for one segment. The payload is
// summarized at append time; delivery exposes descriptors and cursors.
type segmentEntry struct {
	seq      int
	bytes    int64
	checksum int64
	acked    bool
}

// NewResponseEnvelopeGate builds an empty gate with the given bounds.
func NewResponseEnvelopeGate(limits BufferLimits) *ResponseEnvelopeGate {
	hint := limits.MaxEnvelopes
	if hint < 0 {
		hint = 0
	}
	return &ResponseEnvelopeGate{
		limits:    limits,
		seq:       1,
		envelopes: make(map[string]*envelopeEntry, hint),
		released:  make(map[string]struct{}),
	}
}

// lookupEnvelopeLocked resolves a live envelope or the terminal tombstone left
// by ReleaseEnvelope. The caller must hold g.mu.
func (g *ResponseEnvelopeGate) lookupEnvelopeLocked(id string) (*envelopeEntry, error) {
	if entry, ok := g.envelopes[id]; ok {
		return entry, nil
	}
	if _, ok := g.released[id]; ok {
		return nil, ErrEnvelopeReleased
	}
	return nil, ErrEnvelopeMissing
}

// ApplyBounds replaces the bounds of the gate.
func (g *ResponseEnvelopeGate) ApplyBounds(limits BufferLimits) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validBufferLimits(limits) {
		g.stats.Rejected++
		return ErrInvalidArgument
	}
	g.limits = limits
	return nil
}

// Bounds returns the bounds the gate was built with.
func (g *ResponseEnvelopeGate) Bounds() BufferLimits {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.limits
}

// Sequence reports the next logical sequence number.
func (g *ResponseEnvelopeGate) Sequence() uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.seq
}

// ReserveEnvelope opens one response envelope with its declared shape.
func (g *ResponseEnvelopeGate) ReserveEnvelope(id string, declaredSegments int, declaredBytes int64) (EnvelopeView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if id == "" || declaredSegments < 0 || declaredBytes < 0 {
		g.stats.Rejected++
		return EnvelopeView{}, ErrInvalidArgument
	}
	if _, exists := g.envelopes[id]; exists {
		g.stats.Rejected++
		return EnvelopeView{}, ErrEnvelopeExists
	}
	if _, released := g.released[id]; released {
		g.stats.Rejected++
		return EnvelopeView{}, ErrEnvelopeReleased
	}
	if len(g.envelopes) >= g.limits.MaxEnvelopes {
		g.stats.Rejected++
		return EnvelopeView{}, ErrEnvelopeCap
	}
	if declaredSegments > g.limits.MaxSegmentsPerEnvelope {
		g.stats.Rejected++
		return EnvelopeView{}, ErrSegmentCap
	}
	if declaredBytes > g.limits.MaxEnvelopeBytes {
		g.stats.Rejected++
		return EnvelopeView{}, ErrEnvelopeBytesCap
	}

	sequence := g.seq
	g.seq++
	entry := &envelopeEntry{
		view: EnvelopeView{
			ID:               id,
			State:            EnvelopeAssembling,
			DeclaredSegments: declaredSegments,
			DeclaredBytes:    declaredBytes,
			Sequence:         sequence,
		},
	}
	g.envelopes[id] = entry
	g.stats.Envelopes++
	g.stats.Assembling++
	return entry.view, nil
}

// AppendSegment appends the next body segment to one assembling envelope.
func (g *ResponseEnvelopeGate) AppendSegment(id string, seq int, payload []byte) (SegmentView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	entry, err := g.lookupEnvelopeLocked(id)
	if err != nil {
		g.stats.Rejected++
		return SegmentView{}, err
	}

	switch entry.view.State {
	case EnvelopeAssembling:
	case EnvelopeSealed:
		g.stats.Rejected++
		return SegmentView{}, ErrEnvelopeSealed
	case EnvelopePublished:
		g.stats.Rejected++
		return SegmentView{}, ErrEnvelopePublished
	case EnvelopeDrained:
		g.stats.Rejected++
		return SegmentView{}, ErrEnvelopeDrained
	case EnvelopeQuarantined:
		g.stats.Rejected++
		return SegmentView{}, ErrEnvelopeQuarantined
	default:
		g.stats.Rejected++
		return SegmentView{}, ErrEnvelopeActive
	}

	nextSeq := len(entry.segments) + 1
	if seq != nextSeq {
		g.stats.Rejected++
		if seq >= 1 && seq <= len(entry.segments) {
			return SegmentView{}, ErrSegmentDuplicate
		}
		return SegmentView{}, ErrSegmentOrder
	}

	segmentBytes := int64(len(payload))
	if g.stats.BufferedBytes+segmentBytes > g.limits.MaxBufferedBytes {
		g.stats.Rejected++
		return SegmentView{}, ErrBufferCap
	}
	if entry.view.BodyBytes+segmentBytes > g.limits.MaxEnvelopeBytes {
		g.stats.Rejected++
		return SegmentView{}, ErrEnvelopeBytesCap
	}
	if len(entry.segments) >= g.limits.MaxSegmentsPerEnvelope {
		g.stats.Rejected++
		return SegmentView{}, ErrSegmentCap
	}
	if segmentBytes > g.limits.MaxSegmentBytes {
		g.stats.Rejected++
		return SegmentView{}, ErrSegmentBytesCap
	}

	segment := segmentEntry{
		seq:      seq,
		bytes:    segmentBytes,
		checksum: segmentChecksum(seq, payload),
	}
	entry.segments = append(entry.segments, segment)
	entry.view.Segments = len(entry.segments)
	entry.view.BodyBytes += segmentBytes
	entry.heldBytes += segmentBytes

	g.stats.Segments++
	g.stats.BodyBytes += segmentBytes
	g.stats.BufferedBytes += segmentBytes
	return segment.view(entry.view.ID), nil
}

// SealManifest freezes the assembled shape and verifies it against the
// declared segment count and byte total.
func (g *ResponseEnvelopeGate) SealManifest(id string) (ManifestView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	entry, err := g.lookupEnvelopeLocked(id)
	if err != nil {
		g.stats.Rejected++
		return ManifestView{}, err
	}
	if entry.view.State != EnvelopeAssembling {
		g.stats.Rejected++
		return ManifestView{}, g.stateErrorLocked(entry.view.State)
	}
	if entry.view.Segments != entry.view.DeclaredSegments ||
		entry.view.BodyBytes != entry.view.DeclaredBytes ||
		len(entry.segments) != entry.view.DeclaredSegments {
		g.stats.Rejected++
		return ManifestView{}, ErrManifestMismatch
	}
	if err := entry.checkSequenceLocked(); err != nil {
		g.stats.Rejected++
		return ManifestView{}, err
	}

	entry.checksum = manifestChecksum(entry.view.ID, entry.segments)
	entry.sealed = true
	entry.view.State = EnvelopeSealed
	g.stats.Sealed++
	return entry.manifestView(), nil
}

// PublishEnvelope makes one sealed envelope visible to the downstream cursor.
func (g *ResponseEnvelopeGate) PublishEnvelope(id string) (PublishView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	entry, err := g.lookupEnvelopeLocked(id)
	if err != nil {
		g.stats.Rejected++
		return PublishView{}, err
	}

	switch entry.view.State {
	case EnvelopeSealed:
		if err := entry.checkPublishAccountLocked(); err != nil {
			g.stats.Rejected++
			return PublishView{}, err
		}
		entry.view.State = EnvelopePublished
		g.stats.Published++
		return PublishView{
			EnvelopeID: entry.view.ID,
			Segments:   entry.view.Segments,
			Bytes:      entry.view.BodyBytes,
			Checksum:   entry.checksum,
			Cursor:     entry.cursor,
			Sequence:   entry.view.Sequence,
		}, nil
	case EnvelopeAssembling:
		g.stats.Rejected++
		return PublishView{}, ErrNotSealed
	case EnvelopePublished:
		g.stats.Rejected++
		return PublishView{}, ErrEnvelopePublished
	case EnvelopeDrained:
		g.stats.Rejected++
		return PublishView{}, ErrEnvelopeDrained
	case EnvelopeQuarantined:
		g.stats.Rejected++
		return PublishView{}, ErrEnvelopeQuarantined
	default:
		g.stats.Rejected++
		return PublishView{}, ErrEnvelopeActive
	}
}

// PullSegment returns the next unacknowledged segment of one published
// envelope without advancing the cursor.
func (g *ResponseEnvelopeGate) PullSegment(id string) (SegmentView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	entry, err := g.lookupEnvelopeLocked(id)
	if err != nil {
		g.stats.Rejected++
		return SegmentView{}, err
	}
	switch entry.view.State {
	case EnvelopePublished:
	case EnvelopeDrained:
		g.stats.Rejected++
		return SegmentView{}, ErrDrainComplete
	case EnvelopeQuarantined:
		g.stats.Rejected++
		return SegmentView{}, ErrEnvelopeQuarantined
	case EnvelopeAssembling, EnvelopeSealed:
		g.stats.Rejected++
		return SegmentView{}, ErrNotPublished
	default:
		g.stats.Rejected++
		return SegmentView{}, ErrEnvelopeActive
	}

	if entry.view.PeerGone {
		g.stats.Rejected++
		return SegmentView{}, ErrPeerGone
	}
	if entry.cursor >= len(entry.segments) {
		g.stats.Rejected++
		return SegmentView{}, ErrDrainComplete
	}
	return entry.segments[entry.cursor].view(entry.view.ID), nil
}

// AckSegment acknowledges one segment and advances the delivery cursor.
func (g *ResponseEnvelopeGate) AckSegment(id string, seq int) (CursorView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	entry, err := g.lookupEnvelopeLocked(id)
	if err != nil {
		g.stats.Rejected++
		return CursorView{}, err
	}
	switch entry.view.State {
	case EnvelopePublished:
	case EnvelopeDrained:
		g.stats.Rejected++
		return CursorView{}, ErrEnvelopeDrained
	case EnvelopeQuarantined:
		g.stats.Rejected++
		return CursorView{}, ErrEnvelopeQuarantined
	case EnvelopeAssembling, EnvelopeSealed:
		g.stats.Rejected++
		return CursorView{}, ErrNotPublished
	default:
		g.stats.Rejected++
		return CursorView{}, ErrEnvelopeActive
	}

	if entry.view.PeerGone {
		g.stats.Rejected++
		return CursorView{}, ErrPeerGone
	}
	if seq != entry.cursor+1 {
		g.stats.Rejected++
		return CursorView{}, ErrAckOrder
	}

	segment := &entry.segments[entry.cursor]
	segment.acked = true
	entry.cursor++
	entry.view.Acked = entry.cursor
	entry.heldBytes -= segment.bytes
	g.stats.BufferedBytes -= segment.bytes
	g.stats.ForwardedBytes += segment.bytes

	if entry.cursor == len(entry.segments) {
		entry.view.State = EnvelopeDrained
		g.stats.Drained++
	}
	return entry.cursorView(), nil
}

// DetachPeer marks the downstream peer of one envelope as gone. An
// unpublished envelope is quarantined immediately; a published envelope stops
// delivery but remains available for an explicit release.
func (g *ResponseEnvelopeGate) DetachPeer(id string) (EnvelopeView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	entry, err := g.lookupEnvelopeLocked(id)
	if err != nil {
		g.stats.Rejected++
		return EnvelopeView{}, err
	}

	switch entry.view.State {
	case EnvelopeAssembling, EnvelopeSealed:
		g.quarantineLocked(entry)
	case EnvelopePublished, EnvelopeDrained:
		entry.view.PeerGone = true
	case EnvelopeQuarantined:
		// A repeated disconnect is idempotent and must not release twice.
	default:
		g.stats.Rejected++
		return EnvelopeView{}, ErrEnvelopeActive
	}
	return entry.view, nil
}

// QuarantineEnvelope drops one unpublished envelope and releases its buffered
// bytes.
func (g *ResponseEnvelopeGate) QuarantineEnvelope(id string) (EnvelopeView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	entry, err := g.lookupEnvelopeLocked(id)
	if err != nil {
		g.stats.Rejected++
		return EnvelopeView{}, err
	}
	switch entry.view.State {
	case EnvelopeAssembling, EnvelopeSealed:
		g.quarantineLocked(entry)
		return entry.view, nil
	case EnvelopeQuarantined:
		return entry.view, nil
	case EnvelopePublished:
		g.stats.Rejected++
		return EnvelopeView{}, ErrEnvelopePublished
	case EnvelopeDrained:
		g.stats.Rejected++
		return EnvelopeView{}, ErrEnvelopeDrained
	default:
		g.stats.Rejected++
		return EnvelopeView{}, ErrEnvelopeActive
	}
}

// ReleaseEnvelope removes one drained or quarantined envelope from the table.
// A published envelope may also be released after its peer has detached.
func (g *ResponseEnvelopeGate) ReleaseEnvelope(id string) (EnvelopeView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	entry, err := g.lookupEnvelopeLocked(id)
	if err != nil {
		g.stats.Rejected++
		return EnvelopeView{}, err
	}

	switch entry.view.State {
	case EnvelopeQuarantined, EnvelopeDrained:
	case EnvelopePublished:
		if !entry.view.PeerGone {
			g.stats.Rejected++
			return EnvelopeView{}, ErrEnvelopeActive
		}
	case EnvelopeAssembling, EnvelopeSealed:
		g.stats.Rejected++
		return EnvelopeView{}, ErrEnvelopeActive
	default:
		g.stats.Rejected++
		return EnvelopeView{}, ErrEnvelopeActive
	}

	releasedView := entry.view
	releasedView.State = EnvelopeReleased
	if entry.heldBytes != 0 {
		g.stats.BufferedBytes -= entry.heldBytes
		entry.heldBytes = 0
	}
	g.stats.Released++
	delete(g.envelopes, id)
	g.released[id] = struct{}{}
	return releasedView, nil
}

// EnvelopeOf reports the public view of one envelope.
func (g *ResponseEnvelopeGate) EnvelopeOf(id string) (EnvelopeView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.envelopes[id]
	if !ok {
		return EnvelopeView{}, false
	}
	return entry.view, true
}

// SegmentOf reports one segment of an envelope.
func (g *ResponseEnvelopeGate) SegmentOf(id string, seq int) (SegmentView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.envelopes[id]
	if !ok || seq < 1 || seq > len(entry.segments) {
		return SegmentView{}, false
	}
	return entry.segments[seq-1].view(entry.view.ID), true
}

// SegmentsOf lists every buffered or acknowledged segment of one envelope.
func (g *ResponseEnvelopeGate) SegmentsOf(id string) []SegmentView {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.envelopes[id]
	if !ok {
		return nil
	}
	views := make([]SegmentView, 0, len(entry.segments))
	for _, segment := range entry.segments {
		views = append(views, segment.view(entry.view.ID))
	}
	return views
}

// ManifestOf reports the sealed manifest of one envelope.
func (g *ResponseEnvelopeGate) ManifestOf(id string) (ManifestView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.envelopes[id]
	if !ok || !entry.sealed {
		return ManifestView{}, false
	}
	return entry.manifestView(), true
}

// CursorOf reports the delivery cursor of one published envelope.
func (g *ResponseEnvelopeGate) CursorOf(id string) (CursorView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.envelopes[id]
	if !ok || (entry.view.State != EnvelopePublished && entry.view.State != EnvelopeDrained) {
		return CursorView{}, false
	}
	return entry.cursorView(), true
}

// DeclaredSegments reports the segment count declared at reservation.
func (g *ResponseEnvelopeGate) DeclaredSegments(id string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.envelopes[id]
	if !ok {
		return 0
	}
	return entry.view.DeclaredSegments
}

// DeclaredBytes reports the byte total declared at reservation.
func (g *ResponseEnvelopeGate) DeclaredBytes(id string) int64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.envelopes[id]
	if !ok {
		return 0
	}
	return entry.view.DeclaredBytes
}

// DigestOf reports the sealed checksum of one envelope.
func (g *ResponseEnvelopeGate) DigestOf(id string) (int64, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.envelopes[id]
	if !ok || !entry.sealed {
		return 0, false
	}
	return entry.checksum, true
}

// ValidateEnvelope checks that segments, manifest and cursor describe the same
// envelope.
func (g *ResponseEnvelopeGate) ValidateEnvelope(id string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, err := g.lookupEnvelopeLocked(id)
	if err != nil {
		return err
	}
	return validateEntryLocked(id, entry)
}

// BufferedBytes reports how many body bytes are held but not acknowledged.
func (g *ResponseEnvelopeGate) BufferedBytes() int64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats.BufferedBytes
}

// ActiveEnvelopes reports how many envelopes remain in the table.
func (g *ResponseEnvelopeGate) ActiveEnvelopes() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.envelopes)
}

// EnvelopeIDs lists every envelope known to the gate.
func (g *ResponseEnvelopeGate) EnvelopeIDs() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	ids := make([]string, 0, len(g.envelopes))
	for id := range g.envelopes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Stats reports the counters of the gate.
func (g *ResponseEnvelopeGate) Stats() BufferStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}

func (g *ResponseEnvelopeGate) quarantineLocked(entry *envelopeEntry) {
	g.stats.BufferedBytes -= entry.heldBytes
	entry.heldBytes = 0
	entry.view.State = EnvelopeQuarantined
	entry.view.PeerGone = true
	g.stats.Quarantined++
}

func (g *ResponseEnvelopeGate) stateErrorLocked(state string) error {
	switch state {
	case EnvelopeSealed:
		return ErrEnvelopeSealed
	case EnvelopePublished:
		return ErrEnvelopePublished
	case EnvelopeDrained:
		return ErrEnvelopeDrained
	case EnvelopeQuarantined:
		return ErrEnvelopeQuarantined
	case EnvelopeReleased:
		return ErrEnvelopeReleased
	default:
		return ErrInvalidArgument
	}
}

func (e *envelopeEntry) manifestView() ManifestView {
	return ManifestView{
		EnvelopeID: e.view.ID,
		Segments:   e.view.Segments,
		Bytes:      e.view.BodyBytes,
		Checksum:   e.checksum,
		Sequence:   e.view.Sequence,
	}
}

func (e *envelopeEntry) cursorView() CursorView {
	remainingBytes := int64(0)
	for i := e.cursor; i < len(e.segments); i++ {
		remainingBytes += e.segments[i].bytes
	}
	return CursorView{
		EnvelopeID:     e.view.ID,
		Acked:          e.cursor,
		Next:           e.cursor + 1,
		RemainingBytes: remainingBytes,
	}
}

func (s segmentEntry) view(envelopeID string) SegmentView {
	return SegmentView{
		EnvelopeID: envelopeID,
		Seq:        s.seq,
		Bytes:      s.bytes,
		Checksum:   s.checksum,
		Acked:      s.acked,
	}
}

func (e *envelopeEntry) checkSequenceLocked() error {
	if len(e.segments) != e.view.Segments {
		return ErrManifestMismatch
	}
	var totalBytes int64
	for index, segment := range e.segments {
		if segment.seq != index+1 || segment.bytes < 0 || segment.checksum == 0 {
			return ErrManifestMismatch
		}
		totalBytes += segment.bytes
	}
	if totalBytes != e.view.BodyBytes {
		return ErrManifestMismatch
	}
	return nil
}

// checkPublishAccountLocked is intentionally O(1): sealing already performed
// the complete segment-by-segment closure, and publishing must not rescan the
// whole descriptor list.
func (e *envelopeEntry) checkPublishAccountLocked() error {
	if !e.sealed || e.view.State != EnvelopeSealed || e.view.PeerGone {
		return ErrManifestMismatch
	}
	if e.cursor != 0 || e.view.Acked != 0 {
		return ErrManifestMismatch
	}
	if len(e.segments) != e.view.Segments || e.view.Segments != e.view.DeclaredSegments {
		return ErrManifestMismatch
	}
	if e.view.BodyBytes != e.view.DeclaredBytes || e.heldBytes != e.view.BodyBytes {
		return ErrManifestMismatch
	}
	if e.checksum == 0 {
		return ErrManifestMismatch
	}
	return nil
}

func validateEntryLocked(expectedID string, e *envelopeEntry) error {
	if e.view.ID != expectedID || e.view.State == "" {
		return ErrManifestMismatch
	}
	if len(e.segments) != e.view.Segments || e.cursor < 0 || e.cursor > len(e.segments) {
		return ErrManifestMismatch
	}
	if e.view.Acked != e.cursor {
		return ErrManifestMismatch
	}

	var totalBytes int64
	var unackedBytes int64
	for index, segment := range e.segments {
		if segment.seq != index+1 || segment.bytes < 0 || segment.checksum == 0 {
			return ErrManifestMismatch
		}
		if index < e.cursor {
			if !segment.acked {
				return ErrManifestMismatch
			}
		} else {
			if segment.acked {
				return ErrManifestMismatch
			}
			unackedBytes += segment.bytes
		}
		totalBytes += segment.bytes
	}
	if totalBytes != e.view.BodyBytes {
		return ErrManifestMismatch
	}

	switch e.view.State {
	case EnvelopeAssembling:
		if e.sealed || e.cursor != 0 || e.view.PeerGone || e.heldBytes != totalBytes {
			return ErrManifestMismatch
		}
	case EnvelopeSealed:
		if !e.sealed || e.cursor != 0 || e.view.PeerGone ||
			e.heldBytes != totalBytes ||
			e.view.DeclaredSegments != e.view.Segments ||
			e.view.DeclaredBytes != e.view.BodyBytes ||
			e.checksum != manifestChecksum(e.view.ID, e.segments) {
			return ErrManifestMismatch
		}
	case EnvelopePublished:
		if !e.sealed || e.cursor == len(e.segments) ||
			e.heldBytes != unackedBytes ||
			e.view.DeclaredSegments != e.view.Segments ||
			e.view.DeclaredBytes != e.view.BodyBytes ||
			e.checksum != manifestChecksum(e.view.ID, e.segments) {
			return ErrManifestMismatch
		}
	case EnvelopeDrained:
		if !e.sealed || e.cursor != len(e.segments) || e.heldBytes != 0 || unackedBytes != 0 ||
			e.view.DeclaredSegments != e.view.Segments ||
			e.view.DeclaredBytes != e.view.BodyBytes ||
			e.checksum != manifestChecksum(e.view.ID, e.segments) {
			return ErrManifestMismatch
		}
	case EnvelopeQuarantined:
		if e.cursor != 0 || e.view.Acked != 0 || e.heldBytes != 0 || !e.view.PeerGone {
			return ErrManifestMismatch
		}
		if e.sealed && (e.view.DeclaredSegments != e.view.Segments ||
			e.view.DeclaredBytes != e.view.BodyBytes ||
			e.checksum != manifestChecksum(e.view.ID, e.segments)) {
			return ErrManifestMismatch
		}
	default:
		return ErrManifestMismatch
	}
	return nil
}

func positiveChecksum(value uint64) int64 {
	masked := int64(value & uint64(^uint64(0)>>1))
	if masked == 0 {
		return 1
	}
	return masked
}

func writeUint64Checksum(h hash.Hash64, value uint64) {
	var buffer [8]byte
	binary.LittleEndian.PutUint64(buffer[:], value)
	_, _ = h.Write(buffer[:])
}

func segmentChecksum(seq int, payload []byte) int64 {
	h := fnv.New64a()
	writeUint64Checksum(h, uint64(len(payload)))
	writeUint64Checksum(h, uint64(seq))
	_, _ = h.Write(payload)
	return positiveChecksum(h.Sum64())
}

func manifestChecksum(id string, segments []segmentEntry) int64 {
	h := fnv.New64a()
	writeUint64Checksum(h, uint64(len(id)))
	_, _ = h.Write([]byte(id))
	writeUint64Checksum(h, uint64(len(segments)))
	for _, segment := range segments {
		writeUint64Checksum(h, uint64(segment.seq))
		writeUint64Checksum(h, uint64(segment.bytes))
		writeUint64Checksum(h, uint64(segment.checksum))
	}
	return positiveChecksum(h.Sum64())
}

// validBufferLimits reports whether the bounds are usable.
func validBufferLimits(limits BufferLimits) bool {
	return limits.MaxEnvelopes > 0 && limits.MaxBufferedBytes > 0 &&
		limits.MaxEnvelopeBytes > 0 && limits.MaxSegmentsPerEnvelope > 0 &&
		limits.MaxSegmentBytes > 0
}
