package task

import "encoding/json"

// ExportLedger serializes the lanes, windows, modes and counters as an opaque
// byte string. The encoding is not part of the API contract.
func (c *FrameCadence) ExportLedger() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadLedger replaces the whole ledger with an exported payload after
// validating all of it. A malformed payload leaves the ledger untouched.
func (c *FrameCadence) LoadLedger(data []byte) error {
	return errNotImplemented
}

// cadenceLedgerState is the serialized form sealed inside an export payload.
type cadenceLedgerState struct {
	Config CadenceConfig
	Lanes  []cadenceLaneState
	Stats  CadenceStats
}

// cadenceLaneState is the serialized state of one display lane.
type cadenceLaneState struct {
	View    LaneView
	Windows []WindowView
}

// marshalCadenceLedger encodes the payload that ExportLedger seals.
func marshalCadenceLedger(state cadenceLedgerState) ([]byte, error) {
	return json.Marshal(state)
}
