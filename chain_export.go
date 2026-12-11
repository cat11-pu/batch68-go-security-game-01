package task

import "encoding/json"

// ExportChain serializes the armed tracks, loop passes, voice assignments and
// counters as an opaque byte string. The encoding is not part of the API
// contract.
func (c *TriggerChain) ExportChain() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadChain replaces the whole chain with an exported payload after validating
// all of it. A malformed payload leaves the chain untouched.
func (c *TriggerChain) LoadChain(data []byte) error {
	return errNotImplemented
}

// chainState is the serialized form sealed inside an export payload.
type chainState struct {
	Config ChainConfig
	Tracks []trackState
	Stats  ChainStats
}

// trackState is the serialized state of one armed track.
type trackState struct {
	View     TrackView
	Sample   int64
	Triggers []TriggerView
}

// marshalChainState encodes the payload that ExportChain seals.
func marshalChainState(state chainState) ([]byte, error) {
	return json.Marshal(state)
}
