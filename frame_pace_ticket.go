package task

import "encoding/json"

// OpenFrame opens one frame window and issues a fresh ticket.
func (c *ChainPacer) OpenFrame() (FrameTicket, error) {
	return FrameTicket{}, errNotImplemented
}

// Admit admits one effect into an open frame window in slot order. Required
// effects that do not fit the remaining budget are rejected; optional ones are
// skipped and reported as such.
func (c *ChainPacer) Admit(ticket uint64, effectID string) (AdmitView, error) {
	return AdmitView{}, errNotImplemented
}

// CloseFrame settles one open frame window and returns its receipt.
func (c *ChainPacer) CloseFrame(ticket uint64) (FrameReceipt, error) {
	return FrameReceipt{}, errNotImplemented
}

// FrameInfo returns the receipt or the open account of one frame ticket.
func (c *ChainPacer) FrameInfo(ticket uint64) (FrameReceipt, bool) {
	return FrameReceipt{}, false
}

// LastFrame reports the most recently closed frame receipt.
func (c *ChainPacer) LastFrame() (FrameReceipt, bool) {
	return FrameReceipt{}, false
}

// FrameCount reports how many frame windows have been closed.
func (c *ChainPacer) FrameCount() int {
	return 0
}

// Remaining reports the remaining frame budget of one open ticket.
func (c *ChainPacer) Remaining(ticket uint64) (int, bool) {
	return 0, false
}

// Stats reports the counters of the pacer.
func (c *ChainPacer) Stats() PaceStats {
	return PaceStats{}
}

// Compares reports how many slot records the last admit compared.
func (c *ChainPacer) Compares() int64 {
	return 0
}

// FreezeLedger exports the effects, open frame accounts, receipts and counters
// as an opaque byte string.
func (c *ChainPacer) FreezeLedger() ([]byte, error) {
	return nil, errNotImplemented
}

// ThawLedger replaces the whole pacer state with a frozen payload after
// validating it completely. A malformed payload leaves the pacer untouched.
func (c *ChainPacer) ThawLedger(data []byte) error {
	return errNotImplemented
}

// ResetChain clears every effect and every frame account.
func (c *ChainPacer) ResetChain() error {
	return errNotImplemented
}

// paceLedger is the serialized form sealed inside the opaque frozen payload.
type paceLedger struct {
	Limits  PaceLimits
	Seq     uint64
	Effects []EffectInfo
	Frames  []frameLedger
	Last    FrameReceipt
	Closed  int
	Stats   PaceStats
}

// frameLedger is the serialized account of one frame window.
type frameLedger struct {
	Ticket   uint64
	Used     int
	Admitted int
	Skipped  int
	LastSlot int
	Seen     []string
	Open     bool
}

// marshalPaceLedger encodes the payload the frozen envelope carries.
func marshalPaceLedger(ledger paceLedger) ([]byte, error) {
	return json.Marshal(ledger)
}
