package task

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
)

const leaseManifestVersion = 1

type leaseManifest struct {
	Version        int          `json:"version"`
	NextGeneration uint64       `json:"next_generation"`
	NextLeaseID    uint64       `json:"next_lease_id"`
	Stats          LeaseStats   `json:"stats"`
	Holders        []HolderView `json:"holders"`
	Leases         []LeaseView  `json:"leases"`
}

// ExportLeases exports leases, holder state, generations and counters as an
// opaque JSON byte string.
func (b *RangeLeaseBroker) ExportLeases() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	manifest := leaseManifest{
		Version:        leaseManifestVersion,
		NextGeneration: b.nextGeneration,
		NextLeaseID:    b.nextLeaseID,
		Stats:          b.stats,
		Holders:        make([]HolderView, 0, len(b.holders)),
		Leases:         make([]LeaseView, 0, len(b.leases)),
	}
	for _, holder := range b.holders {
		manifest.Holders = append(manifest.Holders, *holder)
	}
	for _, entry := range b.leases {
		manifest.Leases = append(manifest.Leases, entry.view)
	}
	sort.Slice(manifest.Holders, func(i, j int) bool {
		return manifest.Holders[i].HolderID < manifest.Holders[j].HolderID
	})
	sort.Slice(manifest.Leases, func(i, j int) bool {
		return manifest.Leases[i].LeaseID < manifest.Leases[j].LeaseID
	})

	data, err := json.Marshal(manifest)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadManifest, err)
	}
	return data, nil
}

// LoadLeases replaces the whole broker state with an exported manifest after
// validating the complete payload.
func (b *RangeLeaseBroker) LoadLeases(data []byte) error {
	payload := bytes.TrimSpace(data)
	if len(payload) == 0 || bytes.Equal(payload, []byte("null")) {
		return fmt.Errorf("%w: empty manifest", ErrBadManifest)
	}

	var manifest leaseManifest
	if err := json.Unmarshal(payload, &manifest); err != nil {
		return fmt.Errorf("%w: %v", ErrBadManifest, err)
	}
	if err := validateManifest(&manifest); err != nil {
		return fmt.Errorf("%w: %v", ErrBadManifest, err)
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	loaded := NewRangeLeaseBroker(b.limits)
	loaded.nextGeneration = manifest.NextGeneration
	loaded.nextLeaseID = manifest.NextLeaseID
	loaded.stats = manifest.Stats
	loaded.holders = make(map[string]*HolderView, len(manifest.Holders))
	for _, holderView := range manifest.Holders {
		holder := holderView
		loaded.holders[holder.HolderID] = &holder
	}

	loaded.leases = make(map[string]*leaseEntry, len(manifest.Leases))
	for _, view := range manifest.Leases {
		if _, exists := loaded.leases[view.LeaseID]; exists {
			return fmt.Errorf("%w: duplicate lease %q", ErrBadManifest, view.LeaseID)
		}
		entry := &leaseEntry{view: view}
		loaded.leases[view.LeaseID] = entry
		index := loaded.ensureStoreLocked(view.StoreID)
		index.records = append(index.records, entry)
		if isReservingPhase(view.Phase) {
			index.segments = append(index.segments, entry)
			loaded.reservingCount++
		}
		switch view.Phase {
		case LeaseOffered:
			loaded.pendingCount++
		case LeaseActive:
			loaded.activeCount++
		}
	}
	for _, index := range loaded.stores {
		sort.Slice(index.segments, func(i, j int) bool {
			left := index.segments[i].view
			right := index.segments[j].view
			if left.Start != right.Start {
				return left.Start < right.Start
			}
			return left.LeaseID < right.LeaseID
		})
		rebuildRunsLocked(index)
	}

	for _, holder := range loaded.holders {
		holder.Holds = 0
		holder.Bytes = 0
	}
	for _, entry := range loaded.leases {
		if !isReservingPhase(entry.view.Phase) {
			continue
		}
		holder := loaded.holders[entry.view.Holder]
		holder.Holds++
		holder.Bytes += entry.view.End - entry.view.Start
	}

	if err := loaded.validateLocked(); err != nil {
		return fmt.Errorf("%w: %v", ErrBadManifest, err)
	}

	b.nextGeneration = loaded.nextGeneration
	b.nextLeaseID = loaded.nextLeaseID
	b.reservingCount = loaded.reservingCount
	b.activeCount = loaded.activeCount
	b.pendingCount = loaded.pendingCount
	b.leases = loaded.leases
	b.stores = loaded.stores
	b.holders = loaded.holders
	b.stats = loaded.stats
	b.stats.Active = loaded.activeCount
	return nil
}

func validateManifest(manifest *leaseManifest) error {
	if manifest.Version != leaseManifestVersion {
		return fmt.Errorf("unsupported manifest version %d", manifest.Version)
	}
	if manifest.NextGeneration == 0 || manifest.NextLeaseID == 0 {
		return fmt.Errorf("manifest sequence counters must be positive")
	}

	holderIDs := make(map[string]struct{}, len(manifest.Holders))
	holderStates := make(map[string]string, len(manifest.Holders))
	for _, holder := range manifest.Holders {
		if holder.HolderID == "" {
			return fmt.Errorf("manifest contains a holder without an id")
		}
		if !validHolderState(holder.State) {
			return fmt.Errorf("holder %q has invalid state %q", holder.HolderID, holder.State)
		}
		if _, exists := holderIDs[holder.HolderID]; exists {
			return fmt.Errorf("duplicate holder %q", holder.HolderID)
		}
		holderIDs[holder.HolderID] = struct{}{}
		holderStates[holder.HolderID] = holder.State
	}

	leaseIDs := make(map[string]struct{}, len(manifest.Leases))
	for _, lease := range manifest.Leases {
		if lease.LeaseID == "" || lease.StoreID == "" || lease.Holder == "" {
			return fmt.Errorf("manifest lease has an empty identity field")
		}
		if _, exists := leaseIDs[lease.LeaseID]; exists {
			return fmt.Errorf("duplicate lease %q", lease.LeaseID)
		}
		leaseIDs[lease.LeaseID] = struct{}{}
		if !validRange(lease.Start, lease.End) {
			return fmt.Errorf("lease %q has invalid range [%d,%d)", lease.LeaseID, lease.Start, lease.End)
		}
		if !validPhase(lease.Phase) {
			return fmt.Errorf("lease %q has unknown phase %q", lease.LeaseID, lease.Phase)
		}
		if lease.Generation == 0 || lease.Generation >= manifest.NextGeneration {
			return fmt.Errorf("lease %q generation %d is outside the manifest sequence", lease.LeaseID, lease.Generation)
		}
		if isReservingPhase(lease.Phase) {
			state, ok := holderStates[lease.Holder]
			if !ok {
				return fmt.Errorf("lease %q references missing holder %q", lease.LeaseID, lease.Holder)
			}
			if state == HolderRetired {
				return fmt.Errorf("retired holder %q retains lease %q", lease.Holder, lease.LeaseID)
			}
		}
	}
	return nil
}
