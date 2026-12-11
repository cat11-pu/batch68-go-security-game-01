package task

// MergeAdjacent folds one maximal contiguous chain of active or draining
// leases belonging to one holder on one store into a single active lease.
func (b *RangeLeaseBroker) MergeAdjacent(storeID, holder string) (LeaseView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	index := b.stores[storeID]
	if index == nil {
		return LeaseView{}, ErrLeasePhase
	}

	candidates := make([]*leaseEntry, 0)
	for _, entry := range index.segments {
		view := entry.view
		if view.Holder == holder && (view.Phase == LeaseActive || view.Phase == LeaseDraining) {
			candidates = append(candidates, entry)
		}
	}
	if len(candidates) < 2 {
		return LeaseView{}, ErrLeasePhase
	}

	groups := make([][]*leaseEntry, 0)
	current := []*leaseEntry{candidates[0]}
	for _, entry := range candidates[1:] {
		previous := current[len(current)-1].view
		if entry.view.Start == previous.End {
			current = append(current, entry)
			continue
		}
		groups = append(groups, current)
		current = []*leaseEntry{entry}
	}
	groups = append(groups, current)

	var group []*leaseEntry
	for _, candidateGroup := range groups {
		if len(candidateGroup) >= 2 {
			group = candidateGroup
			break
		}
	}
	if group == nil {
		return LeaseView{}, ErrLeasePhase
	}

	start := group[0].view.Start
	end := group[len(group)-1].view.End
	expiresAt := group[0].view.ExpiresAt
	for _, entry := range group[1:] {
		if entry.view.ExpiresAt < expiresAt {
			expiresAt = entry.view.ExpiresAt
		}
	}

	for _, source := range group {
		b.releaseReservationLocked(source)
	}

	mergedID := b.newLeaseIDLocked()
	generation := b.nextGeneration
	b.nextGeneration++
	merged := &leaseEntry{
		view: LeaseView{
			LeaseID:    mergedID,
			StoreID:    storeID,
			Holder:     holder,
			Start:      start,
			End:        end,
			Phase:      LeaseActive,
			Generation: generation,
			ExpiresAt:  expiresAt,
		},
	}

	b.leases[mergedID] = merged
	index.records = append(index.records, merged)
	insertSegmentLocked(index, merged)
	b.reservingCount++
	b.activeCount++

	holderView := b.ensureHolderLocked(holder, HolderHolder)
	holderView.State = HolderHolder
	holderView.Holds++
	holderView.Bytes += end - start

	for _, source := range group {
		b.changePhaseLocked(source, LeaseMerged)
		source.supersededBy = mergedID
	}

	b.stats.Merges++
	return merged.view, nil
}

// Covering returns the lease whose range contains one offset.
func (b *RangeLeaseBroker) Covering(storeID string, offset int64) (LeaseView, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	index := b.stores[storeID]
	if index == nil {
		return LeaseView{}, false
	}
	entry, compared := findCoveringLocked(index, offset)
	b.stats.Compared += int64(compared)
	if entry == nil {
		return LeaseView{}, false
	}
	return entry.view, true
}

// IsCovered reports whether one store range is fully covered by reserved
// lease ranges. Maximal adjacent runs make the range decision O(log n).
func (b *RangeLeaseBroker) IsCovered(storeID string, start, end int64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !validRange(start, end) {
		return false
	}
	index := b.stores[storeID]
	if index == nil {
		return false
	}
	position, compared := searchRunStartLE(index.runs, start)
	b.stats.Compared += int64(compared)
	if position < 0 {
		return false
	}
	b.stats.Compared++
	run := index.runs[position]
	return run.start <= start && run.end >= end
}

// CoveringHolder reports the holder whose range contains one offset.
func (b *RangeLeaseBroker) CoveringHolder(storeID string, offset int64) (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	index := b.stores[storeID]
	if index == nil {
		return "", false
	}
	entry, compared := findCoveringLocked(index, offset)
	b.stats.Compared += int64(compared)
	if entry == nil {
		return "", false
	}
	return entry.view.Holder, true
}
