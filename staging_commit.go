package task

const maxInt64 = int64(^uint64(0) >> 1)

// ApplyLimits replaces the bounds of the arena. Invalid bounds leave the
// previous limits untouched.
func (a *BlobArena) ApplyLimits(limits BlobLimits) error {
	if limits.MaxBlobs <= 0 || limits.MaxStaged <= 0 || limits.MaxLeasesPerBlob <= 0 ||
		limits.MaxBlobBytes <= 0 || limits.Grace <= 0 {
		a.mu.Lock()
		a.stats.Rejected++
		a.mu.Unlock()
		return ErrInvalidArgument
	}
	a.mu.Lock()
	a.cfg = limits
	a.mu.Unlock()
	return nil
}

// Limits reports the bounds the arena currently uses.
func (a *BlobArena) Limits() BlobLimits {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// StageBlob opens a staging ticket for one namespace key. A key with an open
// ticket cannot be staged twice, while the digest itself is resolved on commit.
func (a *BlobArena) StageBlob(namespace, key, digest string, size int64) (TicketView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if namespace == "" || key == "" || digest == "" || size < 0 {
		return TicketView{}, a.rejectLocked(ErrInvalidArgument)
	}
	keyRef := namespaceKey{namespace: namespace, key: key}
	if _, busy := a.openKeys[keyRef]; busy {
		return TicketView{}, a.rejectLocked(ErrKeyBusy)
	}
	if size > a.cfg.MaxBlobBytes {
		return TicketView{}, a.rejectLocked(ErrBlobTooLarge)
	}
	if a.stats.Staged >= a.cfg.MaxStaged {
		return TicketView{}, a.rejectLocked(ErrStagingCap)
	}

	n := a.nextTicket
	a.nextTicket++
	id := ticketID(n)
	entry := &ticketEntry{
		namespace:  namespace,
		key:        key,
		digest:     digest,
		bytes:      size,
		generation: n,
		state:      ticketStateOpen,
	}
	a.tickets[id] = entry
	a.openKeys[keyRef] = id
	a.stats.Staged++
	return entry.view(), nil
}

// CommitStaging seals the staged digest into a block, reusing a block with the
// same digest and attaching a root lease for the namespace key.
func (a *BlobArena) CommitStaging(ticketID string) (BlobView, LeaseView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	entry := a.tickets[ticketID]
	if entry == nil {
		return BlobView{}, LeaseView{}, a.rejectLocked(ErrTicketNotFound)
	}
	if entry.state != ticketStateOpen {
		return BlobView{}, LeaseView{}, a.rejectLocked(ErrTicketClosed)
	}

	if blobID, ok := a.blobByDigest[entry.digest]; ok {
		blob := a.blobs[blobID]
		if blob == nil {
			return BlobView{}, LeaseView{}, a.rejectLocked(ErrStateConflict)
		}
		if blob.bytes != entry.bytes {
			return BlobView{}, LeaseView{}, a.rejectLocked(ErrDigestSizeConflict)
		}
		if blob.state != blobStateSealed {
			return BlobView{}, LeaseView{}, a.rejectLocked(ErrStateConflict)
		}
		lease, err := a.attachLeaseLocked(blob, entry.namespace+"/"+entry.key, 0, 0, true)
		if err != nil {
			return BlobView{}, LeaseView{}, a.rejectLocked(err)
		}
		a.finishTicketLocked(entry, ticketStateCommitted)
		a.stats.Commits++
		a.stats.DedupHits++
		return blob.view(), lease.view(), nil
	}

	if entry.bytes > a.cfg.MaxBlobBytes {
		return BlobView{}, LeaseView{}, a.rejectLocked(ErrBlobTooLarge)
	}
	if a.stats.Sealed+a.stats.Retiring >= a.cfg.MaxBlobs {
		return BlobView{}, LeaseView{}, a.rejectLocked(ErrBlobCap)
	}

	n := a.nextBlob
	a.nextBlob++
	id := blobID(n)
	blob := &blobEntry{
		digest:     entry.digest,
		bytes:      entry.bytes,
		generation: n,
		state:      blobStateSealed,
	}
	a.blobs[id] = blob
	a.blobByDigest[blob.digest] = id
	a.stats.Blobs++
	a.stats.Sealed++
	a.stats.LiveBytes += blob.bytes

	lease, err := a.attachLeaseLocked(blob, entry.namespace+"/"+entry.key, 0, 0, true)
	if err != nil {
		delete(a.blobByDigest, blob.digest)
		delete(a.blobs, id)
		a.stats.Blobs--
		a.stats.Sealed--
		a.stats.LiveBytes -= blob.bytes
		return BlobView{}, LeaseView{}, a.rejectLocked(err)
	}
	a.finishTicketLocked(entry, ticketStateCommitted)
	a.stats.Commits++
	return blob.view(), lease.view(), nil
}

// AbortStaging discards one open staging ticket without creating a block.
func (a *BlobArena) AbortStaging(ticketID string) (TicketView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	entry := a.tickets[ticketID]
	if entry == nil {
		return TicketView{}, a.rejectLocked(ErrTicketNotFound)
	}
	if entry.state != ticketStateOpen {
		return TicketView{}, a.rejectLocked(ErrTicketClosed)
	}
	a.finishTicketLocked(entry, ticketStateAborted)
	return entry.view(), nil
}

// StagingOf returns the public view of one staging ticket.
func (a *BlobArena) StagingOf(ticketID string) (TicketView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	entry := a.tickets[ticketID]
	if entry == nil {
		return TicketView{}, false
	}
	return entry.view(), true
}

// AttachLease adds one lease token to a sealed block. The token expires after
// ttl at the supplied clock reading.
func (a *BlobArena) AttachLease(blobID, owner string, ttl int64, now int64) (LeaseView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if blobID == "" || ttl <= 0 {
		return LeaseView{}, a.rejectLocked(ErrInvalidArgument)
	}
	now = a.logicalNowLocked(now)
	if now > maxInt64-ttl {
		return LeaseView{}, a.rejectLocked(ErrInvalidArgument)
	}
	blob := a.blobs[blobID]
	if blob == nil {
		return LeaseView{}, a.rejectLocked(ErrBlobNotFound)
	}
	lease, err := a.attachLeaseLocked(blob, owner, ttl, now, false)
	if err != nil {
		return LeaseView{}, a.rejectLocked(err)
	}
	return lease.view(), nil
}

// RenewLease extends an active lease that has not reached its expiry.
func (a *BlobArena) RenewLease(leaseID string, ttl int64, now int64) (LeaseView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if ttl <= 0 {
		return LeaseView{}, a.rejectLocked(ErrInvalidArgument)
	}
	lease := a.leases[leaseID]
	if lease == nil {
		return LeaseView{}, a.rejectLocked(ErrLeaseNotFound)
	}
	now = a.logicalNowLocked(now)
	if now > maxInt64-ttl {
		return LeaseView{}, a.rejectLocked(ErrInvalidArgument)
	}
	switch lease.state {
	case leaseStateReleased:
		return LeaseView{}, a.rejectLocked(ErrLeaseClosed)
	case leaseStateExpired:
		return LeaseView{}, a.rejectLocked(ErrLeaseExpired)
	}
	if !lease.isRoot && now >= lease.expiresAt {
		a.expireLeaseLocked(lease)
		return LeaseView{}, a.rejectLocked(ErrLeaseExpired)
	}
	if !lease.isRoot {
		lease.expiresAt = now + ttl
	}
	a.stats.Renewals++
	return lease.view(), nil
}

// DetachLease releases one lease token. Releasing the last lease leaves the
// block sealed with zero leases until an operator marks it retiring.
func (a *BlobArena) DetachLease(leaseID string, now int64) (BlobView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	lease := a.leases[leaseID]
	if lease == nil {
		return BlobView{}, a.rejectLocked(ErrLeaseNotFound)
	}
	now = a.logicalNowLocked(now)
	switch lease.state {
	case leaseStateReleased:
		return BlobView{}, a.rejectLocked(ErrLeaseClosed)
	case leaseStateExpired:
		return BlobView{}, a.rejectLocked(ErrLeaseExpired)
	}
	if !lease.isRoot && now >= lease.expiresAt {
		a.expireLeaseLocked(lease)
		return BlobView{}, a.rejectLocked(ErrLeaseExpired)
	}
	blob := lease.blob
	lease.state = leaseStateReleased
	a.unlinkLeaseLocked(lease)
	a.stats.Releases++
	return blob.view(), nil
}

// LeaseOf returns the public view of one lease token.
func (a *BlobArena) LeaseOf(leaseID string) (LeaseView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	lease := a.leases[leaseID]
	if lease == nil {
		return LeaseView{}, false
	}
	a.expireLeaseAtWatermarkLocked(lease)
	return lease.view(), true
}

func (a *BlobArena) rejectLocked(err error) error {
	a.stats.Rejected++
	return err
}

func (a *BlobArena) finishTicketLocked(entry *ticketEntry, state ticketState) {
	delete(a.openKeys, namespaceKey{namespace: entry.namespace, key: entry.key})
	entry.state = state
	a.stats.Staged--
}

func (a *BlobArena) attachLeaseLocked(blob *blobEntry, owner string, ttl, now int64, root bool) (*leaseEntry, error) {
	if blob.state != blobStateSealed {
		return nil, ErrBlobNotSealed
	}
	if root {
		a.expireLeasesLocked(blob, a.watermark)
	} else {
		a.expireLeasesLocked(blob, now)
	}
	if blob.active >= a.cfg.MaxLeasesPerBlob {
		return nil, ErrLeaseCap
	}

	n := a.nextLease
	a.nextLease++
	expiresAt := int64(0)
	if !root {
		expiresAt = now + ttl
	}
	lease := &leaseEntry{
		blob:      blob,
		owner:     owner,
		expiresAt: expiresAt,
		state:     leaseStateActive,
		order:     n,
		isRoot:    root,
	}
	a.leases[leaseID(n)] = lease
	lease.linked = true
	if blob.tail == nil {
		blob.head = lease
		blob.tail = lease
	} else {
		lease.prev = blob.tail
		blob.tail.next = lease
		blob.tail = lease
	}
	blob.active++
	if root {
		blob.roots++
	}
	a.stats.Leases++
	return lease, nil
}

func (a *BlobArena) logicalNowLocked(now int64) int64 {
	if now < a.watermark {
		return a.watermark
	}
	return now
}

func (a *BlobArena) expireLeasesLocked(blob *blobEntry, now int64) {
	for lease := blob.head; lease != nil; {
		next := lease.next
		if !lease.isRoot && now >= lease.expiresAt {
			a.expireLeaseLocked(lease)
		}
		lease = next
	}
}

func (a *BlobArena) expireLeaseAtWatermarkLocked(lease *leaseEntry) {
	if lease.state == leaseStateActive && !lease.isRoot && lease.expiresAt <= a.watermark {
		a.expireLeaseLocked(lease)
	}
}

func (a *BlobArena) expireLeaseLocked(lease *leaseEntry) {
	lease.state = leaseStateExpired
	a.unlinkLeaseLocked(lease)
}

func (a *BlobArena) unlinkLeaseLocked(lease *leaseEntry) {
	blob := lease.blob
	if lease.prev == nil {
		blob.head = lease.next
	} else {
		lease.prev.next = lease.next
	}
	if lease.next == nil {
		blob.tail = lease.prev
	} else {
		lease.next.prev = lease.prev
	}
	lease.prev = nil
	lease.next = nil
	lease.linked = false
	if blob.active > 0 {
		blob.active--
	}
	if lease.isRoot && blob.roots > 0 {
		blob.roots--
	}
	if a.stats.Leases > 0 {
		a.stats.Leases--
	}
}
