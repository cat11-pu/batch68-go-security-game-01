package task

// LeasesOf lists every active lease token that keeps one block alive.
func (a *BlobArena) LeasesOf(blobID string) []LeaseView {
	return nil
}

// BlobOf returns the public view of one block.
func (a *BlobArena) BlobOf(blobID string) (BlobView, bool) {
	return BlobView{}, false
}

// BlobCount reports how many blocks are sealed or retiring.
func (a *BlobArena) BlobCount() int {
	return 0
}

// LiveBytes reports the bytes held by sealed and retiring blocks.
func (a *BlobArena) LiveBytes() int64 {
	return 0
}

// RetiringBlobs lists the blocks waiting for a sweep.
func (a *BlobArena) RetiringBlobs() []string {
	return nil
}

// MarkRetiring moves a sealed block with no active lease into the retiring
// state at the supplied clock reading.
func (a *BlobArena) MarkRetiring(blobID string, now int64) (BlobView, error) {
	return BlobView{}, errNotImplemented
}

// SweepRetired drops every retiring block that has reached the grace age and
// reports how many blocks were taken.
func (a *BlobArena) SweepRetired(now int64) (int, error) {
	return 0, errNotImplemented
}

// Validate checks that tickets, blocks, leases and counters agree.
func (a *BlobArena) Validate() error {
	return errNotImplemented
}
