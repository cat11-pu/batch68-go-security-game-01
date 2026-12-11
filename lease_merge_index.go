package task

// LeaseOf returns the public view of one range lease.
func (b *RangeLeaseBroker) LeaseOf(leaseID string) (LeaseView, bool) {
	return LeaseView{}, false
}

// LeasesOf lists every lease recorded for one store.
func (b *RangeLeaseBroker) LeasesOf(storeID string) []LeaseView {
	return nil
}

// LeasesOfHolder lists every lease held by one holder.
func (b *RangeLeaseBroker) LeasesOfHolder(holder string) []LeaseView {
	return nil
}

// MergeAdjacent folds the contiguous active leases of one holder on one store
// into a single lease under a new generation.
func (b *RangeLeaseBroker) MergeAdjacent(storeID, holder string) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// Covering returns the lease whose range contains one offset.
func (b *RangeLeaseBroker) Covering(storeID string, offset int64) (LeaseView, bool) {
	return LeaseView{}, false
}

// IsCovered reports whether one store range is fully covered by active lease
// ranges.
func (b *RangeLeaseBroker) IsCovered(storeID string, start, end int64) bool {
	return false
}

// CoveringHolder reports the holder whose range contains one offset.
func (b *RangeLeaseBroker) CoveringHolder(storeID string, offset int64) (string, bool) {
	return "", false
}

// StoreIDs lists every store known to the broker.
func (b *RangeLeaseBroker) StoreIDs() []string {
	return nil
}

// PendingOffers reports how many leases are still offered and not activated.
func (b *RangeLeaseBroker) PendingOffers() int {
	return 0
}

// Validate checks that the lease table, store index and holder accounting
// agree.
func (b *RangeLeaseBroker) Validate() error {
	return errNotImplemented
}

// Stats reports the counters of the broker.
func (b *RangeLeaseBroker) Stats() LeaseStats {
	return LeaseStats{}
}

// ExportLeases exports leases, holder state, generations and counters as an
// opaque byte string.
func (b *RangeLeaseBroker) ExportLeases() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadLeases replaces the whole broker state with an exported manifest after
// validating the complete payload.
func (b *RangeLeaseBroker) LoadLeases(data []byte) error {
	return errNotImplemented
}
