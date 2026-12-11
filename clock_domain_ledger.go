package task

// AnchorDomain resets the measured drift of one clock domain at a block and
// discards pending converter steps sourced from that domain.
func (b *RateBridge) AnchorDomain(id string, block int) (DomainView, error) {
	return DomainView{}, errNotImplemented
}

// AdvanceEpoch moves one clock domain to a newer epoch. Pending steps that
// were produced under the old epoch no longer commit.
func (b *RateBridge) AdvanceEpoch(id string, epoch uint64) (DomainView, error) {
	return DomainView{}, errNotImplemented
}

// Stats reports the counters of the bridge.
func (b *RateBridge) Stats() BridgeStats {
	return BridgeStats{}
}

// PendingSteps reports how many converters hold a step that has not settled.
func (b *RateBridge) PendingSteps() int {
	return 0
}

// FreezeRatioBook serializes the domains, converters, drifts, pending steps,
// epochs and counters as an opaque byte string.
func (b *RateBridge) FreezeRatioBook() ([]byte, error) {
	return nil, errNotImplemented
}

// ThawRatioBook replaces the whole bridge with a frozen book after validating
// it. A malformed book leaves the bridge untouched.
func (b *RateBridge) ThawRatioBook(data []byte) error {
	return errNotImplemented
}

// Reset returns the bridge to an empty state with the current bounds.
func (b *RateBridge) Reset() error {
	return errNotImplemented
}
