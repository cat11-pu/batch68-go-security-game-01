package task

import "encoding/json"

// Stats reports the counters of the board.
func (b *FoldBoard) Stats() FoldStats {
	return FoldStats{}
}

// Compares reports how many tap records the last render compared.
func (b *FoldBoard) Compares() int64 {
	return 0
}

// ExportLedger exports the presets, taps, trims, clamps and counters as an
// opaque byte string. The encoding is not part of the API contract.
func (b *FoldBoard) ExportLedger() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadLedger replaces the whole board state with a ledger after validating the
// complete payload. A malformed payload leaves the board untouched.
func (b *FoldBoard) LoadLedger(data []byte) error {
	return errNotImplemented
}

// foldLedger is the serialized form sealed inside the opaque ledger envelope.
type foldLedger struct {
	Limits  MatrixLimits
	Seq     uint64
	Presets []presetLedger
	Stats   FoldStats
}

// presetLedger is the serialized state of one preset.
type presetLedger struct {
	View      PresetView
	Taps      []TapView
	Trims     map[int]int
	Clamps    map[int]int
	Inherited []TapView
}

// marshalFoldLedger encodes the payload the ledger envelope carries.
func marshalFoldLedger(ledger foldLedger) ([]byte, error) {
	return json.Marshal(ledger)
}
