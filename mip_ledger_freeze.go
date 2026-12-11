package task

import "encoding/json"

// VacateTexture drops every staged and resident band of one texture while
// keeping its binding and generation. It reports how many bands were released.
func (m *MipResidencyLedger) VacateTexture(id string) (int, error) {
	return 0, errNotImplemented
}

// LedgerStats reports the counters of the residency ledger.
func (m *MipResidencyLedger) LedgerStats() LedgerStats {
	return LedgerStats{}
}

// FreezeLedger exports textures, view leases, staged and resident bands,
// generation counters and byte accounting as opaque bytes.
func (m *MipResidencyLedger) FreezeLedger() ([]byte, error) {
	return nil, errNotImplemented
}

// ThawLedger replaces the whole ledger state with an exported payload after
// validating it completely. A malformed payload leaves the ledger untouched.
func (m *MipResidencyLedger) ThawLedger(data []byte) error {
	return errNotImplemented
}

// residencyFreeze is the internal form sealed inside the opaque ledger
// envelope. It carries the view epoch, every texture row and the counters so a
// thawed ledger resumes at the same accounting point.
type residencyFreeze struct {
	Limits StreamLimits
	Epoch  uint64
	Rows   []textureFreeze
	Stats  LedgerStats
}

// textureFreeze is the serialized state of one texture row.
type textureFreeze struct {
	View     TextureView
	Lease    uint64
	Staged   []BandView
	Resident []BandView
}

// marshalResidencyFreeze encodes the payload that FreezeLedger seals into its
// opaque envelope.
func marshalResidencyFreeze(snap residencyFreeze) ([]byte, error) {
	return json.Marshal(snap)
}
