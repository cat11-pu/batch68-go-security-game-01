package task

import "encoding/json"

// RaiseAlert opens one drift alert ticket for a segment. Each segment, kind
// and anchor generation may hold only one open ticket.
func (d *AuditAnchorDesk) RaiseAlert(kind string, segmentID uint64, evidence []byte) (AlertView, error) {
	return AlertView{}, errNotImplemented
}

// AcknowledgeAlert moves one open alert ticket to acknowledged and records the
// operator.
func (d *AuditAnchorDesk) AcknowledgeAlert(alertID uint64, operator string) (AlertView, error) {
	return AlertView{}, errNotImplemented
}

// CloseAlert closes one acknowledged alert ticket with its evidence digest.
func (d *AuditAnchorDesk) CloseAlert(alertID uint64, evidenceDigest string) (AlertView, error) {
	return AlertView{}, errNotImplemented
}

// AlertInfo reports the public view of one alert ticket.
func (d *AuditAnchorDesk) AlertInfo(alertID uint64) (AlertView, bool) {
	return AlertView{}, false
}

// ListAlerts reports every alert ticket in alert order.
func (d *AuditAnchorDesk) ListAlerts() []AlertView {
	return nil
}

// OpenAlertCount reports how many alert tickets are still open.
func (d *AuditAnchorDesk) OpenAlertCount() int {
	return 0
}

// ExportDesk serializes segments, entries, anchors, alert tickets and counters
// as one opaque payload.
func (d *AuditAnchorDesk) ExportDesk() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadDesk validates an exported payload as a whole and replaces the desk
// state with it. A malformed payload leaves the desk untouched.
func (d *AuditAnchorDesk) LoadDesk(data []byte) error {
	return errNotImplemented
}

// deskState is the serialized form sealed inside an export payload.
type deskState struct {
	Config        DeskLimits
	AnchorGen     uint64
	PayloadBudget int
	PayloadBytes  int64
	NextSeq       uint64
	Segments      []segmentState
	Entries       []EntryView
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
	return json.Marshal(state)
}
