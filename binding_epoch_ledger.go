package task

// ProjectBinding projects one admitted service account onto a node binding at
// epoch one. One account may hold at most one binding per node.
func (b *TokenProjectionBroker) ProjectBinding(account, node string) (BindingView, error) {
	return BindingView{}, errNotImplemented
}

// Binding returns the public view of one node binding.
func (b *TokenProjectionBroker) Binding(bindingID string) (BindingView, bool) {
	return BindingView{}, false
}

// Bindings lists every binding of one account in binding order.
func (b *TokenProjectionBroker) Bindings(account string) []BindingView {
	return nil
}

// RebindNode advances one binding to its next epoch. Tokens minted under older
// epochs become stale and are no longer redeemable.
func (b *TokenProjectionBroker) RebindNode(bindingID string) (BindingView, error) {
	return BindingView{}, errNotImplemented
}

// ReleaseBinding releases one binding and invalidates the tokens minted under
// it.
func (b *TokenProjectionBroker) ReleaseBinding(bindingID string) (BindingView, error) {
	return BindingView{}, errNotImplemented
}

// MintToken mints one token for an audience under the binding's current epoch.
// Only one live token may exist per binding, audience and epoch.
func (b *TokenProjectionBroker) MintToken(bindingID, audience string) (TokenView, error) {
	return TokenView{}, errNotImplemented
}

// RedeemToken redeems one token for an audience. The token must belong to the
// binding's current epoch, the audience must still be granted and the account
// must still be admitted.
func (b *TokenProjectionBroker) RedeemToken(tokenID, audience string) (TokenClaim, error) {
	return TokenClaim{}, errNotImplemented
}

// TokenOf returns the public view of one token.
func (b *TokenProjectionBroker) TokenOf(tokenID string) (TokenView, bool) {
	return TokenView{}, false
}

// TokensOf lists the tokens of one binding in mint order.
func (b *TokenProjectionBroker) TokensOf(bindingID string) []TokenView {
	return nil
}

// RevokeToken revokes one minted token.
func (b *TokenProjectionBroker) RevokeToken(tokenID string) (TokenView, error) {
	return TokenView{}, errNotImplemented
}

// AdvanceClock moves the logical clock forward and expires due tokens. It
// returns how many tokens expired during this advance.
func (b *TokenProjectionBroker) AdvanceClock(ticks int) (int, error) {
	return 0, errNotImplemented
}

// BindingCount reports how many bindings are projected.
func (b *TokenProjectionBroker) BindingCount() int {
	return 0
}

// TokenCount reports how many tokens are held.
func (b *TokenProjectionBroker) TokenCount() int {
	return 0
}
