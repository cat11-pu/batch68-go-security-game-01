package task

import "encoding/json"

// ChargeFrame charges one decompressed frame of a connection against its
// prepaid credit and the shared plaintext pool. The frame must match the
// current epoch, fit the per-frame plaintext cap and keep the windowed ratio
// inside the limit once the warmup wire volume has been reached.
func (l *InflateCreditLedger) ChargeFrame(connID string, epoch uint64, wireBytes, plainBytes int64) (FrameReceipt, error) {
	return FrameReceipt{}, errNotImplemented
}

// ConnOf returns the public view of one connection.
func (l *InflateCreditLedger) ConnOf(connID string) (ConnView, bool) {
	return ConnView{}, false
}

// ConnIDs lists every connection known to the gate in identifier order.
func (l *InflateCreditLedger) ConnIDs() []string {
	return nil
}

// ActiveConnections reports how many connections are streaming or suspended.
func (l *InflateCreditLedger) ActiveConnections() int {
	return 0
}

// RemainingQuota reports how much plaintext credit is still unreserved.
func (l *InflateCreditLedger) RemainingQuota() int64 {
	return 0
}

// ReservedOf reports the unspent prepaid credit of one connection.
func (l *InflateCreditLedger) ReservedOf(connID string) int64 {
	return 0
}

// PlainOf reports the plaintext bytes charged to one connection across all
// epochs.
func (l *InflateCreditLedger) PlainOf(connID string) int64 {
	return 0
}

// WireOf reports the wire bytes consumed by one connection across all epochs.
func (l *InflateCreditLedger) WireOf(connID string) int64 {
	return 0
}

// EpochOf reports the current epoch of one connection.
func (l *InflateCreditLedger) EpochOf(connID string) uint64 {
	return 0
}

// FrameCount reports how many frames one connection accepted under its current
// epoch.
func (l *InflateCreditLedger) FrameCount(connID string) int {
	return 0
}

// FrameAt returns one frame receipt of the current epoch.
func (l *InflateCreditLedger) FrameAt(connID string, frameNo int) (FrameReceipt, bool) {
	return FrameReceipt{}, false
}

// FrameLedgerOf lists the frame receipts of the current epoch in ordinal
// order.
func (l *InflateCreditLedger) FrameLedgerOf(connID string) []FrameReceipt {
	return nil
}

// ReasonOf reports why one connection was aborted.
func (l *InflateCreditLedger) ReasonOf(connID string) string {
	return ""
}

// Stats reports the counters of the gate.
func (l *InflateCreditLedger) Stats() ChargeStats {
	return ChargeStats{}
}

// ExportLedger seals connections, epochs, reservations, frame receipts and
// counters into an opaque payload.
func (l *InflateCreditLedger) ExportLedger() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadLedger replaces the whole gate with a payload after validating it. A
// malformed payload leaves the gate untouched.
func (l *InflateCreditLedger) LoadLedger(data []byte) error {
	return errNotImplemented
}

// ledgerSnapshot is the internal form sealed inside the opaque payload. It
// carries epochs, reservations, frame receipts and counters so a resumed gate
// continues at the same accounting point.
type ledgerSnapshot struct {
	Limits    BudgetLimits
	Epoch     uint64
	Remaining int64
	Conns     []connSnapshot
	Stats     ChargeStats
}

// connSnapshot is the serialized state of one connection.
type connSnapshot struct {
	View        ConnView
	WindowWire  int64
	WindowPlain int64
	Frames      []FrameReceipt
}

// marshalLedgerSnapshot encodes the payload that ExportLedger seals.
func marshalLedgerSnapshot(snap ledgerSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}
