package task

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
)

const deskVersion = 1

// RaiseAlert opens one drift alert ticket for a segment. Each segment, kind
// and anchor generation may hold only one open ticket.
func (d *AuditAnchorDesk) RaiseAlert(kind string, segmentID uint64, evidence []byte) (AlertView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	view, err := d.raiseAlertLocked(kind, segmentID, evidence)
	if err != nil {
		d.stats.Rejected++
		return AlertView{}, err
	}
	return view, nil
}

// AcknowledgeAlert moves one open alert ticket to acknowledged and records the
// operator.
func (d *AuditAnchorDesk) AcknowledgeAlert(alertID uint64, operator string) (AlertView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	alert, ok := d.byAlert[alertID]
	if !ok {
		d.stats.Rejected++
		return AlertView{}, ErrAlertMissing
	}
	if operator == "" {
		d.stats.Rejected++
		return AlertView{}, ErrInvalidArgument
	}
	if alert.view.State != AlertOpen {
		d.stats.Rejected++
		return AlertView{}, ErrAlertState
	}
	alert.view.State = AlertAcknowledged
	alert.view.Operator = operator
	d.stats.Acknowledged++
	return alert.view, nil
}

// CloseAlert closes one acknowledged alert ticket with its evidence digest.
func (d *AuditAnchorDesk) CloseAlert(alertID uint64, evidenceDigest string) (AlertView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	alert, ok := d.byAlert[alertID]
	if !ok {
		d.stats.Rejected++
		return AlertView{}, ErrAlertMissing
	}
	if evidenceDigest == "" {
		d.stats.Rejected++
		return AlertView{}, ErrInvalidArgument
	}
	if alert.view.State != AlertAcknowledged {
		d.stats.Rejected++
		return AlertView{}, ErrAlertState
	}
	alert.view.State = AlertClosed
	alert.view.EvidenceDigest = evidenceDigest
	delete(d.openAlertKey, alertKey(alert.view))
	d.stats.Closed++
	return alert.view, nil
}

// AlertInfo reports the public view of one alert ticket.
func (d *AuditAnchorDesk) AlertInfo(alertID uint64) (AlertView, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	alert, ok := d.byAlert[alertID]
	if !ok {
		return AlertView{}, false
	}
	return alert.view, true
}

// ListAlerts reports every alert ticket in alert order.
func (d *AuditAnchorDesk) ListAlerts() []AlertView {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]AlertView, len(d.alerts))
	for i, alert := range d.alerts {
		out[i] = alert.view
	}
	return out
}

// OpenAlertCount reports how many alert tickets are still open.
func (d *AuditAnchorDesk) OpenAlertCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	count := 0
	for _, alert := range d.alerts {
		if alert.view.State == AlertOpen {
			count++
		}
	}
	return count
}

// ExportDesk serializes segments, entries, anchors, alert tickets and counters
// as one opaque payload.
func (d *AuditAnchorDesk) ExportDesk() ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	state := deskState{
		Version:       deskVersion,
		Config:        d.cfg,
		AnchorGen:     d.anchorGen,
		PayloadBudget: d.payloadBudget,
		PayloadBytes:  d.payloadBytes,
		NextSeq:       d.nextSeq,
		Segments:      make([]segmentState, len(d.segments)),
		Entries:       make([]EntryView, len(d.entries)),
		PayloadHashes: make([]string, len(d.entries)),
		Anchors:       make([]AnchorView, len(d.anchors)),
		Alerts:        make([]AlertView, len(d.alerts)),
		Stats:         d.stats,
	}
	for i, segment := range d.segments {
		state.Segments[i] = segmentState{View: segment.view, RootDigest: segment.rootDigest}
	}
	for i, entry := range d.entries {
		state.Entries[i] = entry.view
		state.PayloadHashes[i] = digestHex(entry.payloadHash)
	}
	for i, anchor := range d.anchors {
		state.Anchors[i] = anchor.view
	}
	for i, alert := range d.alerts {
		state.Alerts[i] = alert.view
	}
	return marshalDeskState(state)
}

// LoadDesk validates an exported payload as a whole and replaces the desk
// state with it. A malformed payload leaves the desk untouched.
func (d *AuditAnchorDesk) LoadDesk(data []byte) error {
	state, err := unmarshalDeskState(data)
	if err != nil {
		return ErrBadDesk
	}
	restored, err := deskFromState(state)
	if err != nil {
		return ErrBadDesk
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	d.cfg = restored.cfg
	d.anchorGen = restored.anchorGen
	d.payloadBudget = restored.payloadBudget
	d.payloadBytes = restored.payloadBytes
	d.nextSeq = restored.nextSeq
	d.segments = restored.segments
	d.bySegment = restored.bySegment
	d.entries = restored.entries
	d.bySeq = restored.bySeq
	d.anchors = restored.anchors
	d.byAnchor = restored.byAnchor
	d.current = restored.current
	d.alerts = restored.alerts
	d.byAlert = restored.byAlert
	d.openAlertKey = restored.openAlertKey
	d.stats = restored.stats
	return nil
}

// deskState is the serialized form sealed inside an export payload.
type deskState struct {
	Version       int
	Config        DeskLimits
	AnchorGen     uint64
	PayloadBudget int
	PayloadBytes  int64
	NextSeq       uint64
	Segments      []segmentState
	Entries       []EntryView
	PayloadHashes []string
	Anchors       []AnchorView
	Alerts        []AlertView
	Stats         DeskStats
}

// segmentState is the serialized state of one audit segment.
type segmentState struct {
	View       SegmentView
	RootDigest string
}

// marshalDeskState encodes the payload that ExportDesk seals.
func marshalDeskState(state deskState) ([]byte, error) {
	raw, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(raw)
	return json.Marshal(deskEnvelope{
		Version: deskVersion,
		State:   json.RawMessage(raw),
		Digest:  digestHex(sum),
	})
}

type deskEnvelope struct {
	Version int             `json:"version"`
	State   json.RawMessage `json:"state"`
	Digest  string          `json:"digest"`
}

func unmarshalDeskState(data []byte) (deskState, error) {
	var state deskState
	if len(data) == 0 {
		return state, ErrBadDesk
	}
	var envelope deskEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return state, ErrBadDesk
	}
	if envelope.Version != deskVersion || len(envelope.State) == 0 {
		return state, ErrBadDesk
	}
	sum := sha256.Sum256(envelope.State)
	if envelope.Digest != digestHex(sum) {
		return state, ErrBadDesk
	}
	if err := json.Unmarshal(envelope.State, &state); err != nil || state.Version != deskVersion {
		return state, ErrBadDesk
	}
	return state, nil
}

func (d *AuditAnchorDesk) raiseAlertLocked(kind string, segmentID uint64, evidence []byte) (AlertView, error) {
	if !validAlertKind(kind) {
		return AlertView{}, ErrAlertKind
	}
	segment, ok := d.bySegment[segmentID]
	if !ok {
		return AlertView{}, ErrSegmentMissing
	}
	if len(evidence) == 0 {
		return AlertView{}, ErrInvalidArgument
	}
	key := alertKeyFor(kind, segmentID, segment.view.Generation)
	if alertID, exists := d.openAlertKey[key]; exists {
		if alert, found := d.byAlert[alertID]; found && alert.view.State != AlertClosed {
			return AlertView{}, ErrAlertExists
		}
		delete(d.openAlertKey, key)
	}
	if len(d.alerts) >= d.cfg.MaxAlerts {
		return AlertView{}, ErrAlertCap
	}
	view := AlertView{
		AlertID:        uint64(len(d.alerts) + 1),
		Kind:           kind,
		SegmentID:      segmentID,
		AnchorGen:      segment.view.Generation,
		State:          AlertOpen,
		EvidenceDigest: alertEvidenceDigest(kind, segmentID, segment.view.Generation, evidence),
	}
	alert := &alertEntry{view: view}
	d.alerts = append(d.alerts, alert)
	d.byAlert[view.AlertID] = alert
	d.openAlertKey[key] = view.AlertID
	d.stats.Alerts = len(d.alerts)
	return view, nil
}

func validAlertKind(kind string) bool {
	return kind == AlertDrift || kind == AlertRetention || kind == AlertGap
}

func alertKey(view AlertView) string {
	return alertKeyFor(view.Kind, view.SegmentID, view.AnchorGen)
}

func alertKeyFor(kind string, segmentID, anchorGen uint64) string {
	return fmt.Sprintf("%s\x00%d\x00%d", kind, segmentID, anchorGen)
}

func deskFromState(state deskState) (*AuditAnchorDesk, error) {
	if state.Version != deskVersion || !validLimits(state.Config) || state.PayloadBudget <= 0 {
		return nil, ErrBadDesk
	}
	if state.NextSeq == 0 || state.PayloadBytes < 0 {
		return nil, ErrBadDesk
	}
	if len(state.Segments) > state.Config.MaxSegments || len(state.Entries) > state.Config.MaxEntries {
		return nil, ErrBadDesk
	}
	if len(state.PayloadHashes) != len(state.Entries) {
		return nil, ErrBadDesk
	}
	if state.NextSeq != uint64(len(state.Entries)+1) || state.AnchorGen != uint64(len(state.Anchors)) {
		return nil, ErrBadDesk
	}
	if state.Stats.Segments != len(state.Segments) ||
		state.Stats.Entries != len(state.Entries) ||
		state.Stats.Anchors != len(state.Anchors) ||
		state.Stats.Alerts != len(state.Alerts) ||
		state.Stats.Appends != int64(len(state.Entries)) ||
		state.Stats.HeadSeq != uint64(len(state.Entries)) ||
		state.Stats.PayloadBytes != state.PayloadBytes ||
		state.Stats.Rejected < 0 || state.Stats.Drifts < 0 {
		return nil, ErrBadDesk
	}

	d := NewAuditAnchorDesk(state.Config)
	d.anchorGen = state.AnchorGen
	d.payloadBudget = state.PayloadBudget
	d.payloadBytes = state.PayloadBytes
	d.nextSeq = state.NextSeq
	d.stats = state.Stats

	declaredEntries := 0
	for i, segmentState := range state.Segments {
		view := segmentState.View
		if view.SegmentID != uint64(i+1) || view.Generation != uint64(i+1) {
			return nil, ErrBadDesk
		}
		if view.Entries < 0 || view.Entries > state.Config.MaxSegmentEntries {
			return nil, ErrBadDesk
		}
		switch view.State {
		case SegmentOpen:
			if i != len(state.Segments)-1 {
				return nil, ErrBadDesk
			}
		case SegmentSealed, SegmentAnchored:
			if view.Entries == 0 {
				return nil, ErrBadDesk
			}
		default:
			return nil, ErrBadDesk
		}
		if view.Entries == 0 {
			if view.FirstSeq != 0 || view.LastSeq != 0 || segmentState.RootDigest != "" {
				return nil, ErrBadDesk
			}
		} else if view.LastSeq < view.FirstSeq || view.LastSeq-view.FirstSeq+1 != uint64(view.Entries) {
			return nil, ErrBadDesk
		}
		declaredEntries += view.Entries
		segment := &segmentEntry{view: view, rootDigest: segmentState.RootDigest}
		d.segments = append(d.segments, segment)
		d.bySegment[view.SegmentID] = segment
	}
	if declaredEntries != len(state.Entries) {
		return nil, ErrBadDesk
	}

	var previousDigest [32]byte
	position := 0
	var payloadTotal int64
	for _, segment := range d.segments {
		expectedFirst := uint64(0)
		if segment.view.Entries > 0 {
			expectedFirst = uint64(position + 1)
		}
		root := segmentRootSeed(segment.view.SegmentID, segment.view.Generation)
		for i := 0; i < segment.view.Entries; i++ {
			view := state.Entries[position]
			if view.Seq != uint64(position+1) || view.Segment != segment.view.SegmentID || view.Generation != segment.view.Generation {
				return nil, ErrBadDesk
			}
			if view.Operator == "" || view.Verb == "" || view.PayloadBytes < 0 || view.PayloadBytes > state.Config.MaxPayloadBytes {
				return nil, ErrBadDesk
			}
			payloadHash, ok := parseDigest(state.PayloadHashes[position])
			if !ok {
				return nil, ErrBadDesk
			}
			digest, ok := parseDigest(view.Digest)
			if !ok {
				return nil, ErrBadDesk
			}
			if entryDigest(view, payloadHash, previousDigest) != digest {
				return nil, ErrBadDesk
			}
			entry := &entryEntry{view: view, payloadHash: payloadHash, digest: digest}
			d.entries = append(d.entries, entry)
			d.bySeq[view.Seq] = entry
			root = segmentRootStep(root, digest)
			previousDigest = digest
			payloadTotal += int64(view.PayloadBytes)
			position++
		}
		expectedLast := uint64(0)
		if segment.view.Entries > 0 {
			expectedLast = uint64(position)
		}
		if segment.view.FirstSeq != expectedFirst || segment.view.LastSeq != expectedLast {
			return nil, ErrBadDesk
		}
		rootDigest := ""
		if segment.view.Entries > 0 {
			rootDigest = digestHex(root)
		}
		if segment.rootDigest != rootDigest {
			return nil, ErrBadDesk
		}
		segment.root = root
	}
	if position != len(state.Entries) || payloadTotal != state.PayloadBytes {
		return nil, ErrBadDesk
	}

	previousRoot := ""
	for i, view := range state.Anchors {
		if view.Generation != uint64(i+1) {
			return nil, ErrBadDesk
		}
		segment, ok := d.bySegment[view.SegmentID]
		if !ok || segment.view.State != SegmentAnchored ||
			segment.view.Generation != view.Generation ||
			segment.view.Entries != view.Entries ||
			segment.view.LastSeq != view.LastSeq ||
			segment.rootDigest != view.RootDigest ||
			view.PreviousDigest != previousRoot {
			return nil, ErrBadDesk
		}
		anchor := &anchorEntry{view: view}
		d.anchors = append(d.anchors, anchor)
		d.byAnchor[view.Generation] = anchor
		previousRoot = view.RootDigest
	}
	for _, segment := range d.segments {
		_, anchored := d.byAnchor[segment.view.Generation]
		if (segment.view.State == SegmentAnchored) != anchored {
			return nil, ErrBadDesk
		}
	}

	acknowledged := 0
	closed := 0
	for i, view := range state.Alerts {
		if view.AlertID != uint64(i+1) || !validAlertKind(view.Kind) || view.EvidenceDigest == "" {
			return nil, ErrBadDesk
		}
		segment, ok := d.bySegment[view.SegmentID]
		if !ok || view.AnchorGen != segment.view.Generation {
			return nil, ErrBadDesk
		}
		switch view.State {
		case AlertOpen:
			if view.Operator != "" {
				return nil, ErrBadDesk
			}
		case AlertAcknowledged:
			if view.Operator == "" {
				return nil, ErrBadDesk
			}
			acknowledged++
		case AlertClosed:
			if view.Operator == "" {
				return nil, ErrBadDesk
			}
			acknowledged++
			closed++
		default:
			return nil, ErrBadDesk
		}
		if view.State != AlertClosed {
			key := alertKey(view)
			if _, duplicate := d.openAlertKey[key]; duplicate {
				return nil, ErrBadDesk
			}
			d.openAlertKey[key] = view.AlertID
		}
		alert := &alertEntry{view: view}
		d.alerts = append(d.alerts, alert)
		d.byAlert[view.AlertID] = alert
	}
	if len(d.alerts) > state.Config.MaxAlerts ||
		state.Stats.Acknowledged != int64(acknowledged) ||
		state.Stats.Closed != int64(closed) {
		return nil, ErrBadDesk
	}

	if len(d.segments) > 0 {
		d.current = d.segments[len(d.segments)-1]
	}
	return d, nil
}
