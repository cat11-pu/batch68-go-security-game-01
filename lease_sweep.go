package task

import (
	"container/heap"
	"fmt"
	"sort"
)

// LeasesOf lists every active lease token that keeps one block alive.
func (a *BlobArena) LeasesOf(blobID string) []LeaseView {
	a.mu.Lock()
	defer a.mu.Unlock()

	blob := a.blobs[blobID]
	if blob == nil {
		return nil
	}
	a.expireLeasesLocked(blob, a.watermark)
	list := make([]LeaseView, 0, blob.active)
	for lease := blob.head; lease != nil; lease = lease.next {
		list = append(list, lease.view())
	}
	return list
}

// BlobOf returns the public view of one block.
func (a *BlobArena) BlobOf(blobID string) (BlobView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	blob := a.blobs[blobID]
	if blob == nil {
		return BlobView{}, false
	}
	return blob.view(), true
}

// BlobCount reports how many blocks are sealed or retiring.
func (a *BlobArena) BlobCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats.Sealed + a.stats.Retiring
}

// LiveBytes reports the bytes held by sealed and retiring blocks.
func (a *BlobArena) LiveBytes() int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats.LiveBytes
}

// RetiringBlobs lists the blocks waiting for a sweep.
func (a *BlobArena) RetiringBlobs() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	ids := make([]string, 0, len(a.retiring))
	for id := range a.retiring {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// MarkRetiring moves a sealed block with no active lease into the retiring
// state at the supplied clock reading.
func (a *BlobArena) MarkRetiring(blobID string, now int64) (BlobView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if blobID == "" {
		return BlobView{}, a.rejectLocked(ErrInvalidArgument)
	}
	blob := a.blobs[blobID]
	if blob == nil {
		return BlobView{}, a.rejectLocked(ErrBlobNotFound)
	}
	now = a.logicalNowLocked(now)
	if blob.state != blobStateSealed {
		return BlobView{}, a.rejectLocked(ErrStateConflict)
	}
	a.expireLeasesLocked(blob, now)
	if blob.active != 0 {
		return BlobView{}, a.rejectLocked(ErrStateConflict)
	}

	blob.state = blobStateRetiring
	blob.retiringAt = now
	a.retiring[blobID] = blob
	heap.Push(&a.retireQueue, blob)
	a.stats.Sealed--
	a.stats.Retiring++
	return blob.view(), nil
}

// SweepRetired drops every retiring block that has reached the grace age and
// reports how many blocks were taken.
func (a *BlobArena) SweepRetired(now int64) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if now > a.watermark {
		a.watermark = now
	}
	taken := 0
	for a.retireQueue.Len() > 0 {
		blob := a.retireQueue[0]
		if !graceElapsed(now, blob.retiringAt, a.cfg.Grace) {
			break
		}
		heap.Pop(&a.retireQueue)
		id := blob.id()
		delete(a.retiring, id)
		blob.state = blobStateSwept
		a.stats.Retiring--
		a.stats.Swept++
		a.stats.Blobs--
		a.stats.LiveBytes -= blob.bytes
		a.stats.Sweeps++
		taken++
	}
	return taken, nil
}

// Validate checks that tickets, blocks, leases and counters agree.
func (a *BlobArena) Validate() error {
	a.mu.Lock()
	defer a.mu.Unlock()

	openCount := 0
	for id, entry := range a.tickets {
		if entry == nil {
			return validateErr("nil ticket %q", id)
		}
		view := entry.view()
		if view.TicketID != id || view.Namespace == "" || view.Key == "" || view.Digest == "" || view.Bytes < 0 {
			return validateErr("malformed ticket %q", id)
		}
		if view.Generation == 0 {
			return validateErr("ticket %q has no generation", id)
		}
		key := namespaceKey{namespace: view.Namespace, key: view.Key}
		switch view.State {
		case TicketOpen:
			openCount++
			if owner, ok := a.openKeys[key]; !ok || owner != id {
				return validateErr("open ticket %q has no key owner", id)
			}
		case TicketCommitted, TicketAborted:
			if _, ok := a.openKeys[key]; ok {
				return validateErr("settled ticket %q still owns its key", id)
			}
			if view.State == TicketCommitted {
				blobID, ok := a.blobByDigest[view.Digest]
				if !ok {
					return validateErr("committed ticket %q has no block", id)
				}
				blob := a.blobs[blobID]
				if blob == nil || blob.bytes != view.Bytes {
					return validateErr("committed ticket %q disagrees with its block", id)
				}
			}
		default:
			return validateErr("ticket %q has state %q", id, view.State)
		}
	}
	if openCount != len(a.openKeys) || openCount != a.stats.Staged {
		return validateErr("open ticket count %d, keys %d, stats %d", openCount, len(a.openKeys), a.stats.Staged)
	}

	liveBlobs, sealed, retiring, swept := 0, 0, 0, 0
	var liveBytes int64
	for id, blob := range a.blobs {
		if blob == nil {
			return validateErr("nil blob %q", id)
		}
		view := blob.view()
		if view.BlobID != id || view.Digest == "" || view.Bytes < 0 || view.Generation == 0 || view.Leases < 0 {
			return validateErr("malformed blob %q", id)
		}
		if indexed, ok := a.blobByDigest[view.Digest]; !ok || indexed != id {
			return validateErr("blob %q is not the digest owner", id)
		}
		switch blob.state {
		case blobStateSealed:
			sealed++
			liveBlobs++
			liveBytes += view.Bytes
		case blobStateRetiring:
			retiring++
			liveBlobs++
			liveBytes += view.Bytes
			if owner, ok := a.retiring[id]; !ok || owner != blob {
				return validateErr("retiring blob %q has no retire index", id)
			}
		case blobStateSwept:
			swept++
			if _, ok := a.retiring[id]; ok {
				return validateErr("swept blob %q is still retiring", id)
			}
		default:
			return validateErr("blob %q has state %q", id, view.State)
		}
		if blob.state != blobStateRetiring {
			if _, ok := a.retiring[id]; ok {
				return validateErr("blob %q has a stale retire index", id)
			}
		}

		count := 0
		rootCount := 0
		var prev *leaseEntry
		for lease := blob.head; lease != nil; lease = lease.next {
			count++
			if count > len(a.leases) {
				return validateErr("blob %q has a lease cycle", id)
			}
			if lease.blob != blob || lease.prev != prev || !lease.linked || lease.state != leaseStateActive ||
				lease.blob.id() != id || lease.blob.generation != view.Generation {
				return validateErr("blob %q has a malformed active lease", id)
			}
			if lease.isRoot {
				rootCount++
			}
			prev = lease
		}
		if blob.tail != prev || count != blob.active || rootCount != blob.roots {
			return validateErr("blob %q active lease count %d/%d, roots %d, tail ok=%v, view %d",
				id, count, blob.active, rootCount, blob.tail == prev, blob.roots)
		}
		if blob.state != blobStateSealed && count != 0 {
			return validateErr("non-sealed blob %q still has active leases", id)
		}
	}
	if len(a.blobs) != len(a.blobByDigest) || len(a.retiring) != retiring {
		return validateErr("blob indexes disagree: blobs=%d digests=%d retiring=%d", len(a.blobs), len(a.blobByDigest), len(a.retiring))
	}
	if len(a.retireQueue) != retiring {
		return validateErr("retire queue has %d entries, want %d", len(a.retireQueue), retiring)
	}
	for i, blob := range a.retireQueue {
		if blob == nil || blob.state != blobStateRetiring || a.retiring[blob.id()] != blob {
			return validateErr("retire queue entry %d is not a retiring blob", i)
		}
		if i > 0 {
			parent := (i - 1) / 2
			if a.retireQueue.Less(i, parent) {
				return validateErr("retire queue is not a min-heap")
			}
		}
	}

	activeLeases := 0
	for id, lease := range a.leases {
		if lease == nil {
			return validateErr("nil lease %q", id)
		}
		view := lease.view()
		blob := a.blobs[view.BlobID]
		if view.LeaseID != id || view.BlobID == "" || blob == nil || lease.blob != blob || view.Generation != blob.generation {
			return validateErr("malformed lease %q", id)
		}
		switch lease.state {
		case leaseStateActive:
			activeLeases++
			if !lease.linked || blob.state != blobStateSealed {
				return validateErr("active lease %q is not linked to a sealed blob", id)
			}
		case leaseStateExpired, leaseStateReleased:
			if lease.linked {
				return validateErr("settled lease %q is still linked", id)
			}
		default:
			return validateErr("lease %q has state %q", id, view.State)
		}
	}

	want := a.stats
	if want.Blobs != liveBlobs || want.Sealed != sealed || want.Retiring != retiring || want.Swept != swept ||
		want.Staged != openCount || want.Leases != activeLeases || want.LiveBytes != liveBytes {
		return validateErr("stats disagree with ledger: have %+v, want blobs=%d sealed=%d retiring=%d swept=%d staged=%d leases=%d bytes=%d",
			want, liveBlobs, sealed, retiring, swept, openCount, activeLeases, liveBytes)
	}
	if want.Commits < 0 || want.DedupHits < 0 || want.Renewals < 0 || want.Releases < 0 || want.Sweeps < 0 || want.Rejected < 0 {
		return validateErr("negative counter in stats %+v", want)
	}
	if a.nextTicket == 0 || a.nextBlob == 0 || a.nextLease == 0 {
		return validateErr("generation counters wrapped")
	}
	return nil
}

func graceElapsed(now, retiringAt, grace int64) bool {
	if now < retiringAt {
		return false
	}
	return uint64(now)-uint64(retiringAt) >= uint64(grace)
}

func validateErr(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrStateConflict, fmt.Sprintf(format, args...))
}
