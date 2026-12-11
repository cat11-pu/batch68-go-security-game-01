package task

import (
	"encoding/json"
	"sort"
)

// FreezeState exports accounts, audience grants, bindings, token epochs and the
// logical clock as an opaque byte string. The encoding is not part of the API
// contract.
func (b *TokenProjectionBroker) FreezeState() ([]byte, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()

	state := projectionState{
		Limits: b.limits,
		Seq:    b.seq,
		Clock:  b.clock,
	}

	accountNames := make([]string, 0, len(b.accounts))
	for name := range b.accounts {
		accountNames = append(accountNames, name)
	}
	sort.Strings(accountNames)
	for _, name := range accountNames {
		state.Accounts = append(state.Accounts, accountSnapshotLocked(b.accounts[name]))
	}

	audienceNames := make([]string, 0, len(b.audiences))
	for audience := range b.audiences {
		audienceNames = append(audienceNames, audience)
	}
	sort.Strings(audienceNames)
	for _, audience := range audienceNames {
		state.Audiences = append(state.Audiences, b.audiences[audience].view)
	}

	// Emit bindings in each account's projection order. This preserves the
	// public Bindings(account) order after restoration.
	for _, accountName := range accountNames {
		account := b.accounts[accountName]
		for _, bindingID := range account.bindings {
			if binding := b.bindings[bindingID]; binding != nil {
				state.Bindings = append(state.Bindings, bindingSnapshotLocked(binding))
			}
		}
	}

	// Emit tokens in each binding's mint order. The reconstructed expiry tick is
	// Clock + RemainingTTL, so thawing never restores the original full TTL.
	for _, bindingView := range state.Bindings {
		binding := b.bindings[bindingView.BindingID]
		if binding == nil {
			continue
		}
		for _, tokenID := range binding.tokenIDs {
			if token := b.tokens[tokenID]; token != nil {
				state.Tokens = append(state.Tokens, tokenSnapshotLocked(token, b.clock))
			}
		}
	}

	return marshalProjectionState(state)
}

// ThawState replaces the whole broker state with a frozen state after
// validating the complete payload. A malformed or inconsistent payload leaves
// the broker untouched.
func (b *TokenProjectionBroker) ThawState(data []byte) error {
	state, err := decodeProjectionState(data)
	if err != nil {
		return err
	}
	restored, err := buildProjectionBroker(state)
	if err != nil {
		return err
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	b.limits = restored.limits
	b.seq = restored.seq
	b.clock = restored.clock
	b.accounts = restored.accounts
	b.audiences = restored.audiences
	b.bindings = restored.bindings
	b.tokens = restored.tokens
	return nil
}

// projectionState is the internal form sealed inside the opaque frozen state.
// It carries every binding epoch and token remaining lifetime so a thawed
// broker resumes at the same accounting point.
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
