package task

// Offer reserves one storage byte range for a holder. The range must be free
// of other offered or active leases on the same store, within the configured
// span, and the holder must not be retired.
func (b *RangeLeaseBroker) Offer(offer LeaseOffer, now int64) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// Activate turns an offered lease into an active one and stamps its expiry.
func (b *RangeLeaseBroker) Activate(leaseID string, now int64) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// Renew extends the expiry of one active lease.
func (b *RangeLeaseBroker) Renew(leaseID string, now int64) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// Drain stops one active lease from serving new writes while keeping its
// range reserved until handoff, revoke or expiry.
func (b *RangeLeaseBroker) Drain(leaseID string, now int64) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// Revoke retires one lease and releases its range immediately.
func (b *RangeLeaseBroker) Revoke(leaseID string) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// Handoff moves one draining lease to another holder under a new generation.
func (b *RangeLeaseBroker) Handoff(leaseID, toHolder string, now int64) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// Expire retires every lease whose expiry elapsed at the given time and
// reports how many were dropped.
func (b *RangeLeaseBroker) Expire(now int64) (int, error) {
	return 0, errNotImplemented
}

// SetHolderState changes the administrative state of one holder.
func (b *RangeLeaseBroker) SetHolderState(holder, state string) error {
	return errNotImplemented
}
