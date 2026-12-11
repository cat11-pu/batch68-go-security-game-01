package task

// ApplyLimits replaces the bounds of the arena. Invalid bounds leave the
// previous limits untouched.
func (a *BlobArena) ApplyLimits(limits BlobLimits) error {
	return errNotImplemented
}

// Limits reports the bounds the arena currently uses.
func (a *BlobArena) Limits() BlobLimits {
	return BlobLimits{}
}

// StageBlob opens a staging ticket for one namespace key. A key with an open
// ticket cannot be staged twice, while the digest itself is resolved on commit.
func (a *BlobArena) StageBlob(namespace, key, digest string, size int64) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// CommitStaging seals the staged digest into a block, reusing a block with the
// same digest and attaching a root lease for the namespace key.
func (a *BlobArena) CommitStaging(ticketID string) (BlobView, LeaseView, error) {
	return BlobView{}, LeaseView{}, errNotImplemented
}

// AbortStaging discards one open staging ticket without creating a block.
func (a *BlobArena) AbortStaging(ticketID string) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// StagingOf returns the public view of one staging ticket.
func (a *BlobArena) StagingOf(ticketID string) (TicketView, bool) {
	return TicketView{}, false
}

// AttachLease adds one lease token to a sealed block. The token expires after
// ttl at the supplied clock reading.
func (a *BlobArena) AttachLease(blobID, owner string, ttl int64, now int64) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// RenewLease extends an active lease that has not reached its expiry.
func (a *BlobArena) RenewLease(leaseID string, ttl int64, now int64) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// DetachLease releases one lease token. Releasing the last lease leaves the
// block sealed with zero leases until an operator marks it retiring.
func (a *BlobArena) DetachLease(leaseID string, now int64) (BlobView, error) {
	return BlobView{}, errNotImplemented
}

// LeaseOf returns the public view of one lease token.
func (a *BlobArena) LeaseOf(leaseID string) (LeaseView, bool) {
	return LeaseView{}, false
}
