package task

// RebindDevice advances the device generation of one account, retires every
// outstanding lease of the previous generation and raises the floor of each
// open chain.
func (l *RotationLedger) RebindDevice(account, device string) (int, error) {
	return 0, errNotImplemented
}

// OpenChain opens one refresh chain for an account on its current device and
// issues the first lease.
func (l *RotationLedger) OpenChain(account, device string) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// Rotate consumes one lease, issues its successor and advances the chain
// epoch and floor.
func (l *RotationLedger) Rotate(leaseID, device, proof string) (Rotation, error) {
	return Rotation{}, errNotImplemented
}

// SealChain seals one rotation chain and retires its outstanding leases.
func (l *RotationLedger) SealChain(chain string) error {
	return errNotImplemented
}

// QuarantineChain quarantines one rotation chain after a replay.
func (l *RotationLedger) QuarantineChain(chain, reason string) error {
	return errNotImplemented
}

// Chain returns the public view of one rotation chain.
func (l *RotationLedger) Chain(chain string) (ChainView, bool) {
	return ChainView{}, false
}

// ChainsOf lists the chains of one account in ascending order.
func (l *RotationLedger) ChainsOf(account string) ([]ChainView, error) {
	return nil, errNotImplemented
}

// Lease returns the public view of one refresh lease.
func (l *RotationLedger) Lease(leaseID string) (LeaseView, bool) {
	return LeaseView{}, false
}

// LeasesOf lists the leases of one chain by ascending epoch.
func (l *RotationLedger) LeasesOf(chain string) ([]LeaseView, error) {
	return nil, errNotImplemented
}

// Epoch reports the current epoch of one chain.
func (l *RotationLedger) Epoch(chain string) (int, error) {
	return 0, errNotImplemented
}

// Floor reports the lowest lease epoch one chain still accepts.
func (l *RotationLedger) Floor(chain string) (int, error) {
	return 0, errNotImplemented
}

// Outstanding reports how many leases of one chain are still issued.
func (l *RotationLedger) Outstanding(chain string) (int, error) {
	return 0, errNotImplemented
}
