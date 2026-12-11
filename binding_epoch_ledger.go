package task

// ProjectBinding projects one admitted service account onto a node binding at
// epoch one. One account may hold at most one binding per node.
func (b *TokenProjectionBroker) ProjectBinding(account, node string) (BindingView, error) {
	if account == "" || node == "" {
		return BindingView{}, ErrInvalidArgument
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	accountEntry, ok := b.accounts[account]
	if !ok {
		return BindingView{}, ErrAccountUnknown
	}
	switch accountEntry.view.State {
	case AccountSuspended:
		return BindingView{}, ErrAccountSuspended
	case AccountClosed:
		return BindingView{}, ErrAccountClosed
	}

	for _, bindingID := range accountEntry.bindings {
		existing := b.bindings[bindingID]
		if existing != nil && existing.view.Node == node {
			return BindingView{}, ErrBindingExists
		}
	}
	if len(accountEntry.bindings) >= b.limits.MaxBindingsPerAccount {
		return BindingView{}, ErrBindingCap
	}

	bindingID := b.nextID("binding")
	entry := &bindingEntry{view: BindingView{
		BindingID: bindingID,
		Account:   account,
		Node:      node,
		Epoch:     1,
		State:     BindingProjected,
	}}
	b.bindings[bindingID] = entry
	accountEntry.bindings = append(accountEntry.bindings, bindingID)
	accountEntry.view.Bindings = len(accountEntry.bindings)

	return bindingSnapshotLocked(entry), nil
}

// Binding returns the public view of one node binding. Bindings belonging to a
// closed account are no longer publicly visible, although their records remain
// available to the redemption chain.
func (b *TokenProjectionBroker) Binding(bindingID string) (BindingView, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()

	entry, ok := b.bindings[bindingID]
	if !ok {
		return BindingView{}, false
	}
	accountEntry, ok := b.accounts[entry.view.Account]
	if !ok || accountEntry.view.State == AccountClosed {
		return BindingView{}, false
	}
	return bindingSnapshotLocked(entry), true
}

// Bindings lists every binding of one account in binding order.
func (b *TokenProjectionBroker) Bindings(account string) []BindingView {
	b.mu.RLock()
	defer b.mu.RUnlock()

	accountEntry, ok := b.accounts[account]
	if !ok || accountEntry.view.State == AccountClosed || len(accountEntry.bindings) == 0 {
		return nil
	}

	bindings := make([]BindingView, 0, len(accountEntry.bindings))
	for _, bindingID := range accountEntry.bindings {
		if entry := b.bindings[bindingID]; entry != nil {
			bindings = append(bindings, bindingSnapshotLocked(entry))
		}
	}
	return bindings
}

// RebindNode advances one binding to its next epoch. Tokens minted under older
// epochs become stale and are no longer redeemable.
func (b *TokenProjectionBroker) RebindNode(bindingID string) (BindingView, error) {
	if bindingID == "" {
		return BindingView{}, ErrInvalidArgument
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	entry, ok := b.bindings[bindingID]
	if !ok {
		return BindingView{}, ErrBindingUnknown
	}
	accountEntry, ok := b.accounts[entry.view.Account]
	if !ok {
		return BindingView{}, ErrAccountUnknown
	}
	switch accountEntry.view.State {
	case AccountSuspended:
		return BindingView{}, ErrAccountSuspended
	case AccountClosed:
		return BindingView{}, ErrAccountClosed
	}
	if entry.view.State == BindingReleased {
		return BindingView{}, ErrBindingReleased
	}

	oldEpoch := entry.view.Epoch
	entry.view.Epoch = oldEpoch + 1
	entry.view.State = BindingRotated

	for _, tokenID := range entry.tokenIDs {
		token := b.tokens[tokenID]
		if token != nil && token.view.Epoch == oldEpoch && token.view.State == TokenMinted {
			token.view.State = TokenStale
		}
	}

	return bindingSnapshotLocked(entry), nil
}

// ReleaseBinding releases one binding and invalidates the tokens minted under
// it.
func (b *TokenProjectionBroker) ReleaseBinding(bindingID string) (BindingView, error) {
	if bindingID == "" {
		return BindingView{}, ErrInvalidArgument
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	entry, ok := b.bindings[bindingID]
	if !ok {
		return BindingView{}, ErrBindingUnknown
	}
	if entry.view.State == BindingReleased {
		return BindingView{}, ErrBindingReleased
	}

	entry.view.State = BindingReleased
	for _, tokenID := range entry.tokenIDs {
		token := b.tokens[tokenID]
		if token != nil && token.view.State == TokenMinted {
			token.view.State = TokenStale
		}
	}

	return bindingSnapshotLocked(entry), nil
}

// MintToken mints one token for an audience under the binding's current epoch.
// Only one live token may exist per binding, audience and epoch. All checks and
// the minted-record check and insert happen under one write lock, so concurrent
// requests cannot create two active tokens.
func (b *TokenProjectionBroker) MintToken(bindingID, audience string) (TokenView, error) {
	if bindingID == "" || audience == "" {
		return TokenView{}, ErrInvalidArgument
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	binding, ok := b.bindings[bindingID]
	if !ok {
		return TokenView{}, ErrBindingUnknown
	}
	accountEntry, ok := b.accounts[binding.view.Account]
	if !ok {
		return TokenView{}, ErrAccountUnknown
	}
	switch accountEntry.view.State {
	case AccountSuspended:
		return TokenView{}, ErrAccountSuspended
	case AccountClosed:
		return TokenView{}, ErrAccountClosed
	}
	if binding.view.State == BindingReleased {
		return TokenView{}, ErrBindingReleased
	}

	grant, ok := b.audiences[audience]
	if !ok {
		return TokenView{}, ErrAudienceUnknown
	}
	if grant.view.State == AudienceWithdrawn {
		return TokenView{}, ErrAudienceWithdrawn
	}

	epoch := binding.view.Epoch
	liveTokens := 0
	for _, tokenID := range binding.tokenIDs {
		if token := b.tokens[tokenID]; token != nil && tokenIsActiveLocked(token, b.clock, binding) {
			liveTokens++
			if token.view.Audience == audience && token.view.Epoch == epoch {
				return TokenView{}, ErrTokenExists
			}
		}
	}
	if liveTokens >= b.limits.MaxTokensPerBinding {
		return TokenView{}, ErrTokenCap
	}

	tokenID := b.nextID("token")
	ttl := grant.view.MaxTTL
	token := &tokenEntry{
		view: TokenView{
			TokenID:      tokenID,
			Account:      binding.view.Account,
			Audience:     audience,
			BindingID:    bindingID,
			Epoch:        epoch,
			State:        TokenMinted,
			RemainingTTL: ttl,
		},
		expires: b.clock + ttl,
	}

	b.tokens[tokenID] = token
	binding.tokenIDs = append(binding.tokenIDs, tokenID)
	binding.view.Tokens = len(binding.tokenIDs)
	grant.view.Tokens++
	accountEntry.view.Tokens++

	return tokenSnapshotLocked(token, b.clock), nil
}

// RedeemToken redeems one token for an audience. The direct token, binding,
// account and audience lookups keep the validation chain O(1) and bounded.
func (b *TokenProjectionBroker) RedeemToken(tokenID, audience string) (TokenClaim, error) {
	if tokenID == "" || audience == "" {
		return TokenClaim{}, ErrInvalidArgument
	}

	b.mu.RLock()
	defer b.mu.RUnlock()

	token, ok := b.tokens[tokenID]
	if !ok {
		return TokenClaim{}, ErrTokenUnknown
	}
	tokenView := token.view
	if tokenView.Audience != audience {
		return TokenClaim{}, ErrAudienceMismatch
	}

	binding, ok := b.bindings[tokenView.BindingID]
	if !ok {
		return TokenClaim{}, ErrBindingUnknown
	}
	accountEntry, ok := b.accounts[binding.view.Account]
	if !ok {
		return TokenClaim{}, ErrAccountUnknown
	}
	switch accountEntry.view.State {
	case AccountSuspended:
		return TokenClaim{}, ErrAccountSuspended
	case AccountClosed:
		return TokenClaim{}, ErrAccountClosed
	}

	grant, ok := b.audiences[tokenView.Audience]
	if !ok {
		return TokenClaim{}, ErrAudienceUnknown
	}
	if grant.view.State == AudienceWithdrawn {
		return TokenClaim{}, ErrAudienceWithdrawn
	}

	if binding.view.State == BindingReleased {
		return TokenClaim{}, ErrBindingReleased
	}
	if tokenView.Epoch != binding.view.Epoch {
		return TokenClaim{}, ErrEpochMismatch
	}

	switch tokenView.State {
	case TokenRevoked:
		return TokenClaim{}, ErrTokenRevoked
	case TokenStale:
		return TokenClaim{}, ErrEpochMismatch
	case TokenExpired:
		return TokenClaim{}, ErrTokenExpired
	}
	if token.expires <= b.clock {
		return TokenClaim{}, ErrTokenExpired
	}

	return TokenClaim{
		TokenID:   tokenID,
		Account:   tokenView.Account,
		Namespace: accountEntry.view.Namespace,
		Audience:  tokenView.Audience,
		BindingID: tokenView.BindingID,
		Epoch:     tokenView.Epoch,
		Valid:     true,
	}, nil
}

// TokenOf returns the public view of one token.
func (b *TokenProjectionBroker) TokenOf(tokenID string) (TokenView, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()

	token, ok := b.tokens[tokenID]
	if !ok {
		return TokenView{}, false
	}
	return tokenSnapshotLocked(token, b.clock), true
}

// TokensOf lists the tokens of one binding in mint order.
func (b *TokenProjectionBroker) TokensOf(bindingID string) []TokenView {
	b.mu.RLock()
	defer b.mu.RUnlock()

	binding, ok := b.bindings[bindingID]
	if !ok || len(binding.tokenIDs) == 0 {
		return nil
	}

	tokens := make([]TokenView, 0, len(binding.tokenIDs))
	for _, tokenID := range binding.tokenIDs {
		if token := b.tokens[tokenID]; token != nil {
			tokens = append(tokens, tokenSnapshotLocked(token, b.clock))
		}
	}
	return tokens
}

// RevokeToken revokes one minted token.
func (b *TokenProjectionBroker) RevokeToken(tokenID string) (TokenView, error) {
	if tokenID == "" {
		return TokenView{}, ErrInvalidArgument
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	token, ok := b.tokens[tokenID]
	if !ok {
		return TokenView{}, ErrTokenUnknown
	}
	if token.view.State == TokenRevoked {
		return TokenView{}, ErrTokenRevoked
	}

	token.view.State = TokenRevoked
	return tokenSnapshotLocked(token, b.clock), nil
}

// AdvanceClock moves the logical clock forward and expires due tokens. It
// returns how many minted tokens expired during this advance.
func (b *TokenProjectionBroker) AdvanceClock(ticks int) (int, error) {
	if ticks < 0 {
		return 0, ErrInvalidArgument
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	b.clock += ticks
	expired := 0
	for _, token := range b.tokens {
		if token.view.State == TokenMinted && token.expires <= b.clock {
			token.view.State = TokenExpired
			expired++
		}
	}
	return expired, nil
}

// BindingCount reports how many binding records are held.
func (b *TokenProjectionBroker) BindingCount() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.bindings)
}

// TokenCount reports how many token records are held.
func (b *TokenProjectionBroker) TokenCount() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.tokens)
}
