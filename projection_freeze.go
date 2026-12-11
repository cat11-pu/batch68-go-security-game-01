package task

import "encoding/json"

// FreezeState exports accounts, audience grants, bindings, token epochs and the
// logical clock as an opaque byte string. The encoding is not part of the API
// contract.
func (b *TokenProjectionBroker) FreezeState() ([]byte, error) {
	return nil, errNotImplemented
}

// ThawState replaces the whole broker state with a frozen state after
// validating the complete payload. A malformed payload leaves the broker
// untouched.
func (b *TokenProjectionBroker) ThawState(data []byte) error {
	return errNotImplemented
}

// projectionState is the internal form sealed inside the opaque frozen state.
// It carries every binding epoch and token expiry so a thawed broker resumes at
// the same accounting point.
type projectionState struct {
	Limits    ProjectionLimits
	Seq       uint64
	Clock     int
	Accounts  []AccountView
	Audiences []AudienceGrantView
	Bindings  []BindingView
	Tokens    []TokenView
}

// marshalProjectionState encodes the payload that FreezeState seals into its
// opaque envelope.
func marshalProjectionState(state projectionState) ([]byte, error) {
	return json.Marshal(state)
}
