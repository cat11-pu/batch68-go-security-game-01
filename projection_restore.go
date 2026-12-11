package task

import (
	"bytes"
	"encoding/json"
	"io"
)

type activeTokenKey struct {
	BindingID string
	Audience  string
	Epoch     uint64
}

func decodeProjectionState(data []byte) (projectionState, error) {
	var state projectionState
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&state); err != nil {
		return projectionState{}, ErrBadProjection
	}

	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return projectionState{}, ErrBadProjection
	}
	return state, nil
}

func validAccountState(state string) bool {
	switch state {
	case AccountAdmitted, AccountSuspended, AccountClosed:
		return true
	default:
		return false
	}
}

func validAudienceState(state string) bool {
	return state == AudienceGranted || state == AudienceWithdrawn
}

func validBindingState(state string) bool {
	switch state {
	case BindingProjected, BindingRotated, BindingReleased:
		return true
	default:
		return false
	}
}

func validTokenState(state string) bool {
	switch state {
	case TokenMinted, TokenStale, TokenRevoked, TokenExpired:
		return true
	default:
		return false
	}
}

// buildProjectionBroker validates every cross-record reference and rebuilds the
// O(1) maps. It returns a standalone broker; the caller swaps it into the
// receiver only after all validation succeeds.
func buildProjectionBroker(state projectionState) (*TokenProjectionBroker, error) {
	if !validProjectionLimits(state.Limits) || state.Clock < 0 {
		return nil, ErrBadProjection
	}

	broker := NewTokenProjectionBroker(state.Limits)
	broker.seq = state.Seq
	broker.clock = state.Clock

	for _, view := range state.Accounts {
		if view.Name == "" || view.Namespace == "" || !validAccountState(view.State) {
			return nil, ErrBadProjection
		}
		if _, exists := broker.accounts[view.Name]; exists {
			return nil, ErrBadProjection
		}
		view.Bindings = 0
		view.Tokens = 0
		broker.accounts[view.Name] = &accountEntry{view: view}
	}

	for _, view := range state.Audiences {
		if view.Audience == "" || view.MaxTTL <= 0 || !validAudienceState(view.State) {
			return nil, ErrBadProjection
		}
		if _, exists := broker.audiences[view.Audience]; exists {
			return nil, ErrBadProjection
		}
		view.Tokens = 0
		broker.audiences[view.Audience] = &audienceEntry{view: view}
	}

	nodeBindings := make(map[nodeBindingKey]struct{}, len(state.Bindings))
	for _, view := range state.Bindings {
		if view.BindingID == "" || view.Account == "" || view.Node == "" || view.Epoch == 0 || !validBindingState(view.State) {
			return nil, ErrBadProjection
		}
		account, ok := broker.accounts[view.Account]
		if !ok {
			return nil, ErrBadProjection
		}
		if _, exists := broker.bindings[view.BindingID]; exists {
			return nil, ErrBadProjection
		}
		if view.State == BindingProjected && view.Epoch != 1 {
			return nil, ErrBadProjection
		}

		nodeKey := nodeBindingKey{Account: view.Account, Node: view.Node}
		if _, exists := nodeBindings[nodeKey]; exists {
			return nil, ErrBadProjection
		}
		nodeBindings[nodeKey] = struct{}{}

		entry := &bindingEntry{view: view}
		broker.bindings[view.BindingID] = entry
		account.bindings = append(account.bindings, view.BindingID)
	}

	for _, view := range state.Tokens {
		if view.TokenID == "" || view.Account == "" || view.Audience == "" || view.BindingID == "" ||
			view.Epoch == 0 || view.RemainingTTL < 0 || !validTokenState(view.State) {
			return nil, ErrBadProjection
		}
		if _, exists := broker.tokens[view.TokenID]; exists {
			return nil, ErrBadProjection
		}

		binding, ok := broker.bindings[view.BindingID]
		if !ok || view.Account != binding.view.Account || view.Epoch > binding.view.Epoch {
			return nil, ErrBadProjection
		}
		grant, ok := broker.audiences[view.Audience]
		if !ok {
			return nil, ErrBadProjection
		}

		expires := state.Clock + view.RemainingTTL
		token := &tokenEntry{view: view, expires: expires}
		broker.tokens[view.TokenID] = token
		binding.tokenIDs = append(binding.tokenIDs, view.TokenID)
		grant.view.Tokens++
	}

	for _, account := range broker.accounts {
		account.view.Bindings = len(account.bindings)
	}
	for _, binding := range broker.bindings {
		binding.view.Tokens = len(binding.tokenIDs)
	}
	for _, token := range broker.tokens {
		account := broker.accounts[token.view.Account]
		account.view.Tokens++
		token.view.RemainingTTL = token.expires - state.Clock
		if token.view.RemainingTTL < 0 {
			token.view.RemainingTTL = 0
		}
		if token.view.State == TokenMinted && token.expires <= state.Clock {
			token.view.State = TokenExpired
		}
	}

	activeKeys := make(map[activeTokenKey]struct{})
	for _, token := range broker.tokens {
		binding := broker.bindings[token.view.BindingID]
		if !tokenIsActiveLocked(token, broker.clock, binding) {
			continue
		}
		key := activeTokenKey{
			BindingID: token.view.BindingID,
			Audience:  token.view.Audience,
			Epoch:     token.view.Epoch,
		}
		if _, exists := activeKeys[key]; exists {
			return nil, ErrBadProjection
		}
		activeKeys[key] = struct{}{}
	}

	return broker, nil
}
