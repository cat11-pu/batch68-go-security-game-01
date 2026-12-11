package task

import "errors"

// ErrInvalidOffer reports an offer with missing identity or coordinates.
var ErrInvalidOffer = errors.New("invalid lease offer")

// Offer reserves one storage byte range for a holder. The range must be free
// of other offered or active leases on the same store, within the configured
// span, and the holder must not be retired.
func (b *RangeLeaseBroker) Offer(offer LeaseOffer, now int64) (LeaseView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !validLeaseLimits(b.limits) {
		return LeaseView{}, ErrInvalidLimit
	}
	if offer.StoreID == "" || offer.Holder == "" {
		return LeaseView{}, ErrInvalidOffer
	}
	if !validRange(offer.Start, offer.End) {
		return LeaseView{}, ErrInvalidRange
	}
	span := offer.End - offer.Start
	if span > b.limits.MaxSpanBytes {
		b.stats.Rejected++
		return LeaseView{}, ErrSpanExceeded
	}

	holder := b.holders[offer.Holder]
	if holder != nil && holder.State == HolderRetired {
		b.stats.Rejected++
		return LeaseView{}, ErrHolderRetired
	}
	if b.reservingCount >= b.limits.MaxLeases {
		b.stats.Rejected++
		return LeaseView{}, ErrLeaseQuota
	}
	if holder != nil && holder.Holds >= b.limits.MaxHoldsPerHolder {
		b.stats.Rejected++
		return LeaseView{}, ErrHoldQuota
	}

	index := b.ensureStoreLocked(offer.StoreID)
	overlap, compared := findOverlapLocked(index, offer.Start, offer.End)
	b.stats.Compared += int64(compared)
	if overlap {
		b.stats.Overlaps++
		b.stats.Rejected++
		return LeaseView{}, ErrRangeOverlap
	}

	leaseID := b.newLeaseIDLocked()
	generation := b.nextGeneration
	b.nextGeneration++
	entry := &leaseEntry{
		view: LeaseView{
			LeaseID:    leaseID,
			StoreID:    offer.StoreID,
			Holder:     offer.Holder,
			Start:      offer.Start,
			End:        offer.End,
			Phase:      LeaseOffered,
			Generation: generation,
			ExpiresAt:  now + b.limits.LeaseTTL,
		},
	}

	b.leases[leaseID] = entry
	index.records = append(index.records, entry)
	insertSegmentLocked(index, entry)
	b.reservingCount++
	b.pendingCount++

	holder = b.ensureHolderLocked(offer.Holder, HolderCandidate)
	holder.Holds++
	holder.Bytes += span
	b.stats.Offers++

	return entry.view, nil
}

// Activate turns an offered lease into an active one and stamps its expiry.
func (b *RangeLeaseBroker) Activate(leaseID string, now int64) (LeaseView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	entry, ok := b.leases[leaseID]
	if !ok {
		return LeaseView{}, ErrLeaseMissing
	}

	switch entry.view.Phase {
	case LeaseOffered:
		if now >= entry.view.ExpiresAt {
			b.expireEntryLocked(entry)
			return entry.view, ErrLeaseExpired
		}
		b.changePhaseLocked(entry, LeaseActive)
		entry.view.ExpiresAt = now + b.limits.LeaseTTL
		b.ensureHolderLocked(entry.view.Holder, HolderHolder).State = HolderHolder
		b.stats.Activations++
		return entry.view, nil
	case LeaseExpired:
		return entry.view, ErrLeaseExpired
	default:
		return entry.view, ErrLeasePhase
	}
}

// Renew extends the expiry of one active lease without changing its generation.
func (b *RangeLeaseBroker) Renew(leaseID string, now int64) (LeaseView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	entry, ok := b.leases[leaseID]
	if !ok {
		return LeaseView{}, ErrLeaseMissing
	}
	if entry.view.Phase != LeaseActive {
		if entry.view.Phase == LeaseExpired {
			return entry.view, ErrLeaseExpired
		}
		return entry.view, ErrLeasePhase
	}
	if now >= entry.view.ExpiresAt {
		b.expireEntryLocked(entry)
		return entry.view, ErrLeaseExpired
	}
	entry.view.ExpiresAt = now + b.limits.LeaseTTL
	b.stats.Renewals++
	return entry.view, nil
}

// Drain stops one active lease from serving new writes while keeping its
// range reserved until handoff, revoke or expiry.
func (b *RangeLeaseBroker) Drain(leaseID string, now int64) (LeaseView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	entry, ok := b.leases[leaseID]
	if !ok {
		return LeaseView{}, ErrLeaseMissing
	}
	if entry.view.Phase != LeaseActive {
		if entry.view.Phase == LeaseExpired {
			return entry.view, ErrLeaseExpired
		}
		return entry.view, ErrLeasePhase
	}
	if now >= entry.view.ExpiresAt {
		b.expireEntryLocked(entry)
		return entry.view, ErrLeaseExpired
	}
	b.changePhaseLocked(entry, LeaseDraining)
	b.stats.Drains++
	return entry.view, nil
}

// Revoke retires one lease and releases its range immediately.
func (b *RangeLeaseBroker) Revoke(leaseID string) (LeaseView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	entry, ok := b.leases[leaseID]
	if !ok {
		return LeaseView{}, ErrLeaseMissing
	}
	if !b.revokeEntryLocked(entry) {
		return entry.view, ErrLeasePhase
	}
	return entry.view, nil
}

// Handoff moves one draining lease to another holder under a new generation.
func (b *RangeLeaseBroker) Handoff(leaseID, toHolder string, now int64) (LeaseView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	entry, ok := b.leases[leaseID]
	if !ok {
		return LeaseView{}, ErrLeaseMissing
	}
	if entry.view.Phase != LeaseDraining {
		if entry.view.Phase == LeaseExpired {
			return entry.view, ErrLeaseExpired
		}
		return entry.view, ErrLeasePhase
	}
	if now >= entry.view.ExpiresAt {
		b.expireEntryLocked(entry)
		return entry.view, ErrLeaseExpired
	}
	if toHolder == "" {
		return LeaseView{}, ErrInvalidOffer
	}

	previousHolder := entry.view.Holder
	target := b.holders[toHolder]
	if target != nil && target.State == HolderRetired {
		b.stats.Rejected++
		return entry.view, ErrHolderRetired
	}
	if toHolder != previousHolder && target != nil && target.Holds >= b.limits.MaxHoldsPerHolder {
		b.stats.Rejected++
		return entry.view, ErrHoldQuota
	}

	span := entry.view.End - entry.view.Start
	if toHolder != previousHolder {
		if previous := b.holders[previousHolder]; previous != nil {
			previous.Holds--
			previous.Bytes -= span
			if previous.Holds < 0 {
				previous.Holds = 0
			}
			if previous.Bytes < 0 {
				previous.Bytes = 0
			}
		}
		target = b.ensureHolderLocked(toHolder, HolderHolder)
		target.Holds++
		target.Bytes += span
	}
	target = b.ensureHolderLocked(toHolder, HolderHolder)
	target.State = HolderHolder

	entry.view.Holder = toHolder
	entry.view.Generation = b.nextGeneration
	b.nextGeneration++
	b.changePhaseLocked(entry, LeaseActive)
	entry.view.ExpiresAt = now + b.limits.LeaseTTL
	b.stats.Handoffs++

	return entry.view, nil
}

// Expire retires every lease whose expiry elapsed at the given time and
// reports how many were dropped.
func (b *RangeLeaseBroker) Expire(now int64) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	dropped := 0
	for _, entry := range b.leases {
		if isReservingPhase(entry.view.Phase) && now >= entry.view.ExpiresAt {
			if b.expireEntryLocked(entry) {
				dropped++
			}
		}
	}
	return dropped, nil
}

// SetHolderState changes the administrative state of one holder. Retiring a
// holder releases every range still reserved by that holder.
func (b *RangeLeaseBroker) SetHolderState(holder, state string) error {
	if holder == "" || !validHolderState(state) {
		return ErrInvalidHolderState
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	current := b.ensureHolderLocked(holder, state)
	if state == HolderRetired && current.State != HolderRetired {
		affected := make([]*leaseEntry, 0)
		for _, entry := range b.leases {
			if entry.view.Holder == holder && isReservingPhase(entry.view.Phase) {
				affected = append(affected, entry)
			}
		}
		for _, entry := range affected {
			b.revokeEntryLocked(entry)
		}
		current.Holds = 0
		current.Bytes = 0
	}
	current.State = state
	return nil
}
