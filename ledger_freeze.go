package task

import "encoding/json"

// FreezeLedger exports hosts, generations, key states, windows and client pins
// as an opaque byte string. The encoding is not part of the API contract.
func (l *HostKeyRotationLedger) FreezeLedger() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadLedger replaces the whole ledger state with a frozen state after
// validating the complete payload. A malformed payload leaves the ledger
// untouched.
func (l *HostKeyRotationLedger) LoadLedger(data []byte) error {
	return errNotImplemented
}

// rotationState is the internal form sealed inside the opaque frozen ledger. It
// carries host generations, window states, pins and key order so a loaded
// ledger verifies offers at the same generation.
type rotationState struct {
	Limits  RotationLimits
	Seq     uint64
	Hosts   []HostView
	Keys    []KeyView
	Windows []WindowView
	Pins    []ClientPin
}

// marshalRotationState encodes the payload that FreezeLedger seals into its
// opaque envelope.
func marshalRotationState(state rotationState) ([]byte, error) {
	return json.Marshal(state)
}
