package task

import (
	"fmt"
	"sort"
)

func (b *RangeLeaseBroker) newLeaseIDLocked() string {
	id := fmt.Sprintf("lease-%06d", b.nextLeaseID)
	b.nextLeaseID++
	return id
}

func (b *RangeLeaseBroker) ensureStoreLocked(storeID string) *storeIndex {
	index := b.stores[storeID]
	if index == nil {
		index = &storeIndex{}
		b.stores[storeID] = index
	}
	return index
}

func (b *RangeLeaseBroker) ensureHolderLocked(holderID, state string) *HolderView {
	holder := b.holders[holderID]
	if holder == nil {
		holder = &HolderView{HolderID: holderID, State: state}
		b.holders[holderID] = holder
	}
	return holder
}

func insertSegmentLocked(index *storeIndex, entry *leaseEntry) {
	position := sort.Search(len(index.segments), func(i int) bool {
		current := index.segments[i].view
		if current.Start != entry.view.Start {
			return current.Start > entry.view.Start
		}
		return current.LeaseID > entry.view.LeaseID
	})
	index.segments = append(index.segments, entry)
	for i := len(index.segments) - 1; i > position; i-- {
		index.segments[i] = index.segments[i-1]
	}
	index.segments[position] = entry
	insertRunLocked(index, entry.view.Start, entry.view.End)
}

func removeSegmentLocked(index *storeIndex, entry *leaseEntry) {
	position := sort.Search(len(index.segments), func(i int) bool {
		return index.segments[i].view.Start >= entry.view.Start
	})
	for position < len(index.segments) && index.segments[position] != entry {
		position++
	}
	found := position < len(index.segments)
	if found {
		copy(index.segments[position:], index.segments[position+1:])
		index.segments = index.segments[:len(index.segments)-1]
	}
	if found {
		removeRunForSegmentLocked(index, entry.view.Start, entry.view.End)
	}
}

func (b *RangeLeaseBroker) releaseReservationLocked(entry *leaseEntry) {
	if index := b.stores[entry.view.StoreID]; index != nil {
		removeSegmentLocked(index, entry)
	}
	b.reservingCount--
	if holder := b.holders[entry.view.Holder]; holder != nil {
		holder.Holds--
		holder.Bytes -= entry.view.End - entry.view.Start
		if holder.Holds < 0 {
			holder.Holds = 0
		}
		if holder.Bytes < 0 {
			holder.Bytes = 0
		}
	}
}

func (b *RangeLeaseBroker) expireEntryLocked(entry *leaseEntry) bool {
	if !isReservingPhase(entry.view.Phase) {
		return false
	}
	b.changePhaseLocked(entry, LeaseExpired)
	b.releaseReservationLocked(entry)
	b.stats.Expired++
	return true
}

func (b *RangeLeaseBroker) revokeEntryLocked(entry *leaseEntry) bool {
	if !isReservingPhase(entry.view.Phase) {
		return false
	}
	b.changePhaseLocked(entry, LeaseRevoked)
	b.releaseReservationLocked(entry)
	b.stats.Revocations++
	return true
}

func searchStartLE(segments []*leaseEntry, key int64) (int, int) {
	low, high := 0, len(segments)
	compared := 0
	for low < high {
		mid := (low + high) / 2
		compared++
		if segments[mid].view.Start <= key {
			low = mid + 1
		} else {
			high = mid
		}
	}
	return low - 1, compared
}

func findOverlapLocked(index *storeIndex, start, end int64) (bool, int) {
	position, compared := searchStartLE(index.segments, start)
	if position >= 0 {
		compared++
		if index.segments[position].view.End > start {
			return true, compared
		}
	}
	next := position + 1
	if next < len(index.segments) {
		compared++
		if index.segments[next].view.Start < end {
			return true, compared
		}
	}
	return false, compared
}

func findCoveringLocked(index *storeIndex, offset int64) (*leaseEntry, int) {
	position, compared := searchStartLE(index.segments, offset)
	if position < 0 {
		return nil, compared
	}
	compared++
	candidate := index.segments[position]
	if candidate.view.End > offset {
		return candidate, compared
	}
	return nil, compared
}

func rebuildRunsLocked(index *storeIndex) {
	index.runs = runsFromSegments(index.segments)
}

func runsFromSegments(segments []*leaseEntry) []coverageRun {
	runs := make([]coverageRun, 0)
	for _, entry := range segments {
		start := entry.view.Start
		end := entry.view.End
		if count := len(runs); count > 0 && start <= runs[count-1].end {
			if end > runs[count-1].end {
				runs[count-1].end = end
			}
		} else {
			runs = append(runs, coverageRun{start: start, end: end})
		}
	}
	return runs
}

func runsEqual(actual, expected []coverageRun) bool {
	if len(actual) != len(expected) {
		return false
	}
	for i := range actual {
		if actual[i] != expected[i] {
			return false
		}
	}
	return true
}

func insertRunLocked(index *storeIndex, start, end int64) {
	runs := index.runs
	position := sort.Search(len(runs), func(i int) bool {
		return runs[i].start >= start
	})

	left := -1
	if position > 0 && runs[position-1].end >= start {
		left = position - 1
	}
	right := -1
	if position < len(runs) && runs[position].start <= end {
		right = position
	}

	switch {
	case left >= 0 && right >= 0:
		if end > runs[left].end {
			runs[left].end = end
		}
		if runs[right].end > runs[left].end {
			runs[left].end = runs[right].end
		}
		copy(runs[right:], runs[right+1:])
		runs = runs[:len(runs)-1]
	case left >= 0:
		if end > runs[left].end {
			runs[left].end = end
		}
	case right >= 0:
		runs[right].start = start
		if end > runs[right].end {
			runs[right].end = end
		}
	default:
		runs = append(runs, coverageRun{})
		copy(runs[position+1:], runs[position:])
		runs[position] = coverageRun{start: start, end: end}
	}
	index.runs = runs
}

func removeRunForSegmentLocked(index *storeIndex, start, end int64) {
	runs := index.runs
	position, _ := searchRunStartLE(runs, start)
	if position < 0 || runs[position].end <= start || runs[position].start > start {
		rebuildRunsLocked(index)
		return
	}
	run := runs[position]
	switch {
	case run.start == start && run.end == end:
		copy(runs[position:], runs[position+1:])
		runs = runs[:len(runs)-1]
	case run.start == start:
		runs[position] = coverageRun{start: end, end: run.end}
	case run.end == end:
		runs[position] = coverageRun{start: run.start, end: start}
	default:
		runs = append(runs, coverageRun{})
		copy(runs[position+2:], runs[position+1:])
		runs[position] = coverageRun{start: run.start, end: start}
		runs[position+1] = coverageRun{start: end, end: run.end}
	}
	index.runs = runs
}

func searchRunStartLE(runs []coverageRun, key int64) (int, int) {
	low, high := 0, len(runs)
	compared := 0
	for low < high {
		mid := (low + high) / 2
		compared++
		if runs[mid].start <= key {
			low = mid + 1
		} else {
			high = mid
		}
	}
	return low - 1, compared
}

// LeaseOf returns the public view of one range lease.
func (b *RangeLeaseBroker) LeaseOf(leaseID string) (LeaseView, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	entry, ok := b.leases[leaseID]
	if !ok {
		return LeaseView{}, false
	}
	return entry.view, true
}

// LeasesOf lists every lease recorded for one store.
func (b *RangeLeaseBroker) LeasesOf(storeID string) []LeaseView {
	b.mu.Lock()
	defer b.mu.Unlock()
	index := b.stores[storeID]
	if index == nil {
		return []LeaseView{}
	}
	views := make([]LeaseView, 0, len(index.records))
	for _, entry := range index.records {
		views = append(views, entry.view)
	}
	return views
}

// LeasesOfHolder lists every lease held by one holder.
func (b *RangeLeaseBroker) LeasesOfHolder(holder string) []LeaseView {
	b.mu.Lock()
	defer b.mu.Unlock()
	views := make([]LeaseView, 0)
	for _, entry := range b.leases {
		if entry.view.Holder == holder {
			views = append(views, entry.view)
		}
	}
	sort.Slice(views, func(i, j int) bool {
		if views[i].Start != views[j].Start {
			return views[i].Start < views[j].Start
		}
		return views[i].LeaseID < views[j].LeaseID
	})
	return views
}

// StoreIDs lists every store known to the broker.
func (b *RangeLeaseBroker) StoreIDs() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	stores := make([]string, 0, len(b.stores))
	for storeID := range b.stores {
		stores = append(stores, storeID)
	}
	sort.Strings(stores)
	return stores
}

// PendingOffers reports how many leases are still offered and not activated.
func (b *RangeLeaseBroker) PendingOffers() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.pendingCount
}

// Stats reports the counters and current gauges of the broker.
func (b *RangeLeaseBroker) Stats() LeaseStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.snapshotStatsLocked()
}

func (b *RangeLeaseBroker) snapshotStatsLocked() LeaseStats {
	stats := b.stats
	stats.Leases = len(b.leases)
	stats.Holders = len(b.holders)
	stats.Active = b.activeCount
	return stats
}

func (b *RangeLeaseBroker) changePhaseLocked(entry *leaseEntry, phase string) {
	previous := entry.view.Phase
	if previous == phase {
		return
	}
	switch previous {
	case LeaseOffered:
		b.pendingCount--
	case LeaseActive:
		b.activeCount--
	}
	switch phase {
	case LeaseOffered:
		b.pendingCount++
	case LeaseActive:
		b.activeCount++
	}
	entry.view.Phase = phase
}

// Validate checks that the lease table, store index and holder accounting agree.
func (b *RangeLeaseBroker) Validate() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.validateLocked()
}

func (b *RangeLeaseBroker) validateLocked() error {
	if !validLeaseLimits(b.limits) {
		return fmt.Errorf("invalid lease limits %+v", b.limits)
	}
	if b.nextGeneration == 0 || b.nextLeaseID == 0 {
		return fmt.Errorf("broker sequences must be positive")
	}

	leaseStores := make(map[string]map[string]struct{})
	for leaseID, entry := range b.leases {
		if entry == nil {
			return fmt.Errorf("lease %q has a nil record", leaseID)
		}
		view := entry.view
		if view.LeaseID != leaseID {
			return fmt.Errorf("lease map key %q does not match id %q", leaseID, view.LeaseID)
		}
		if view.StoreID == "" || view.Holder == "" {
			return fmt.Errorf("lease %q has empty store or holder", leaseID)
		}
		if !validRange(view.Start, view.End) {
			return fmt.Errorf("lease %q has invalid range [%d,%d)", leaseID, view.Start, view.End)
		}
		if !validPhase(view.Phase) {
			return fmt.Errorf("lease %q has unknown phase %q", leaseID, view.Phase)
		}
		if view.Generation == 0 || view.Generation >= b.nextGeneration {
			return fmt.Errorf("lease %q has stale or invalid generation %d", leaseID, view.Generation)
		}
		holder, ok := b.holders[view.Holder]
		if !ok || holder == nil {
			return fmt.Errorf("lease %q references missing holder %q", leaseID, view.Holder)
		}
		if !validHolderState(holder.State) {
			return fmt.Errorf("holder %q has invalid state %q", view.Holder, holder.State)
		}
		if holder.State == HolderRetired && isReservingPhase(view.Phase) {
			return fmt.Errorf("retired holder %q still retains lease %q", view.Holder, leaseID)
		}
		if leaseStores[view.StoreID] == nil {
			leaseStores[view.StoreID] = make(map[string]struct{})
		}
		leaseStores[view.StoreID][leaseID] = struct{}{}
	}

	reservingTotal := 0
	for storeID, index := range b.stores {
		if index == nil {
			return fmt.Errorf("store %q has a nil index", storeID)
		}
		recordIDs := make(map[string]struct{}, len(index.records))
		for _, entry := range index.records {
			if entry == nil {
				return fmt.Errorf("store %q has a nil lease record", storeID)
			}
			if entry.view.StoreID != storeID {
				return fmt.Errorf("lease %q is attached to store %q in index %q", entry.view.LeaseID, entry.view.StoreID, storeID)
			}
			if _, exists := recordIDs[entry.view.LeaseID]; exists {
				return fmt.Errorf("store %q lists lease %q twice", storeID, entry.view.LeaseID)
			}
			recordIDs[entry.view.LeaseID] = struct{}{}
			if b.leases[entry.view.LeaseID] != entry {
				return fmt.Errorf("store %q index does not own lease %q", storeID, entry.view.LeaseID)
			}
		}
		if len(recordIDs) != len(leaseStores[storeID]) {
			return fmt.Errorf("store %q record count %d does not match lease table %d", storeID, len(recordIDs), len(leaseStores[storeID]))
		}
		for leaseID := range leaseStores[storeID] {
			if _, ok := recordIDs[leaseID]; !ok {
				return fmt.Errorf("store %q missing record for lease %q", storeID, leaseID)
			}
		}

		segmentIDs := make(map[string]struct{}, len(index.segments))
		for position, entry := range index.segments {
			if entry == nil {
				return fmt.Errorf("store %q has a nil segment", storeID)
			}
			view := entry.view
			if !isReservingPhase(view.Phase) {
				return fmt.Errorf("terminal lease %q remains in coverage index", view.LeaseID)
			}
			if b.leases[view.LeaseID] != entry {
				return fmt.Errorf("segment %q is not the canonical lease record", view.LeaseID)
			}
			if _, exists := segmentIDs[view.LeaseID]; exists {
				return fmt.Errorf("lease %q appears twice in coverage index", view.LeaseID)
			}
			segmentIDs[view.LeaseID] = struct{}{}
			if position > 0 {
				previous := index.segments[position-1].view
				if view.Start < previous.Start || (view.Start == previous.Start && view.LeaseID < previous.LeaseID) {
					return fmt.Errorf("coverage segments for store %q are not sorted", storeID)
				}
				if view.Start < previous.End {
					return fmt.Errorf("leases %q and %q overlap on store %q", previous.LeaseID, view.LeaseID, storeID)
				}
			}
		}
		for _, entry := range index.records {
			if isReservingPhase(entry.view.Phase) {
				if _, ok := segmentIDs[entry.view.LeaseID]; !ok {
					return fmt.Errorf("reserving lease %q is missing from coverage index", entry.view.LeaseID)
				}
				reservingTotal++
			}
		}
		for leaseID := range segmentIDs {
			entry := b.leases[leaseID]
			if !isReservingPhase(entry.view.Phase) {
				return fmt.Errorf("coverage index contains non-reserving lease %q", leaseID)
			}
		}
		if !runsEqual(index.runs, runsFromSegments(index.segments)) {
			return fmt.Errorf("coverage runs for store %q do not match segments", storeID)
		}
	}
	for storeID := range leaseStores {
		if _, ok := b.stores[storeID]; !ok {
			return fmt.Errorf("store %q has lease records but no index", storeID)
		}
	}
	if reservingTotal != b.reservingCount {
		return fmt.Errorf("reserving count %d does not match index segments %d", b.reservingCount, reservingTotal)
	}

	expectedHolds := make(map[string]int, len(b.holders))
	expectedBytes := make(map[string]int64, len(b.holders))
	for _, entry := range b.leases {
		if isReservingPhase(entry.view.Phase) {
			expectedHolds[entry.view.Holder]++
			expectedBytes[entry.view.Holder] += entry.view.End - entry.view.Start
		}
	}

	for holderID, holder := range b.holders {
		if holder == nil || holder.HolderID != holderID {
			return fmt.Errorf("holder map key %q does not match view", holderID)
		}
		if holder.Holds != expectedHolds[holderID] || holder.Bytes != expectedBytes[holderID] {
			return fmt.Errorf("holder %q accounting Holds=%d Bytes=%d, want Holds=%d Bytes=%d", holderID, holder.Holds, holder.Bytes, expectedHolds[holderID], expectedBytes[holderID])
		}
	}
	return nil
}

func validPhase(phase string) bool {
	switch phase {
	case LeaseOffered, LeaseActive, LeaseDraining, LeaseMerged, LeaseRevoked, LeaseExpired:
		return true
	default:
		return false
	}
}
