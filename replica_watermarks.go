package task

// RegisterReplica adds one replica at generation one with watermark zero.
// Registering an identifier whose previous record was retired starts a fresh
// incarnation: no watermark, generation or manifest from the old record leaks
// into the new one.
func (r *ReplicaManifestReconciler) RegisterReplica(replicaID, region string) (Replica, error) {
	if replicaID == "" {
		return Replica{}, ErrInvalidArgument
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	old, existed := r.replicas[replicaID]
	if existed && !old.replica.Retired {
		return Replica{}, ErrReplicaExists
	}

	active := 0
	for _, state := range r.replicas {
		if !state.replica.Retired {
			active++
		}
	}
	if active >= r.limits.MaxReplicas {
		return Replica{}, ErrReplicaCap
	}

	incarnation := r.nextIncarnation
	r.nextIncarnation++

	state := &replicaState{
		replica: Replica{
			ReplicaID:  replicaID,
			Region:     region,
			Watermark:  0,
			Entries:    0,
			Retired:    false,
			Generation: 1,
		},
		incarnation:    incarnation,
		entries:        make(map[string]*ManifestEntry),
		order:          make([]string, 0),
		entriesVersion: 1,
	}
	if existed {
		r.stats.Entries -= len(old.entries)
	}
	r.replicas[replicaID] = state
	r.stats.Replicas = len(r.replicas)
	r.manifestVersion++
	r.rebuildAggregateLocked()
	return state.replica, nil
}

// AdvanceWatermark moves one replica watermark strictly forward and advances
// its generation. A repeated or smaller watermark is stale.
func (r *ReplicaManifestReconciler) AdvanceWatermark(replicaID string, watermark uint64) (Replica, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	state, ok := r.replicas[replicaID]
	if !ok {
		return Replica{}, ErrReplicaNotFound
	}
	if state.replica.Retired {
		return Replica{}, ErrReplicaRetired
	}
	if watermark <= state.replica.Watermark {
		return Replica{}, ErrWatermarkStale
	}
	state.replica.Watermark = watermark
	state.replica.Generation++
	return state.replica, nil
}

// RetireReplica retires one replica. A retired replica rejects watermark
// advances, publications and collections.
func (r *ReplicaManifestReconciler) RetireReplica(replicaID string) (Replica, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	state, ok := r.replicas[replicaID]
	if !ok {
		return Replica{}, ErrReplicaNotFound
	}
	if state.replica.Retired {
		return Replica{}, ErrReplicaRetired
	}
	state.replica.Retired = true
	r.manifestVersion++
	r.rebuildAggregateLocked()
	return state.replica, nil
}

// ReplicaOf returns the public view of one replica.
func (r *ReplicaManifestReconciler) ReplicaOf(replicaID string) (Replica, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	state, ok := r.replicas[replicaID]
	if !ok {
		return Replica{}, false
	}
	return state.replica, true
}

// PublishEntry records one object version for one replica. The entry epoch
// must not be ahead of the replica watermark, an equal vector is a duplicate
// and a republished vector must strictly dominate the stored one.
func (r *ReplicaManifestReconciler) PublishEntry(replicaID, objectID, digest string, size int64, vector VersionVector) (ManifestEntry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	state, ok := r.replicas[replicaID]
	if !ok {
		return ManifestEntry{}, ErrReplicaNotFound
	}
	// A retired replica outranks every manifest check.
	if state.replica.Retired {
		return ManifestEntry{}, ErrReplicaRetired
	}
	if objectID == "" || digest == "" || size < 0 {
		return ManifestEntry{}, ErrInvalidArgument
	}
	// An entry ahead of the watermark outranks a duplicate.
	if vector.Epoch > state.replica.Watermark {
		return ManifestEntry{}, ErrEntryAhead
	}

	if stored, exists := state.entries[objectID]; exists {
		// An equal vector is a duplicate regardless of digest or size.
		if vector == stored.Vector {
			return ManifestEntry{}, ErrEntryExists
		}
		if !vectorDominates(vector, stored.Vector) {
			return ManifestEntry{}, ErrEntryRegression
		}
		entry := &ManifestEntry{
			ReplicaID:  replicaID,
			ObjectID:   objectID,
			Digest:     digest,
			Size:       size,
			Vector:     vector,
			Generation: state.replica.Generation,
		}
		state.entries[objectID] = entry
		state.entriesVersion++
		r.manifestVersion++
		r.updateObjectAggregateLocked(objectID)
		return *entry, nil
	}

	// Capacities are checked last.
	if len(state.entries) >= r.limits.MaxEntries {
		return ManifestEntry{}, ErrEntryCap
	}

	entry := &ManifestEntry{
		ReplicaID:  replicaID,
		ObjectID:   objectID,
		Digest:     digest,
		Size:       size,
		Vector:     vector,
		Generation: state.replica.Generation,
	}
	state.entries[objectID] = entry
	state.order = append(state.order, objectID)
	state.replica.Entries = len(state.entries)
	state.entriesVersion++
	r.stats.Entries++
	r.manifestVersion++
	r.updateObjectAggregateLocked(objectID)
	return *entry, nil
}

// EntryOf returns one replica's manifest entry for one object.
func (r *ReplicaManifestReconciler) EntryOf(replicaID, objectID string) (ManifestEntry, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	state, ok := r.replicas[replicaID]
	if !ok {
		return ManifestEntry{}, false
	}
	entry, ok := state.entries[objectID]
	if !ok {
		return ManifestEntry{}, false
	}
	return *entry, true
}

// EntriesOf lists one replica's manifest entries in publication order.
func (r *ReplicaManifestReconciler) EntriesOf(replicaID string) []ManifestEntry {
	r.mu.Lock()
	defer r.mu.Unlock()

	state, ok := r.replicas[replicaID]
	if !ok {
		return nil
	}
	entries := make([]ManifestEntry, 0, len(state.order))
	for _, objectID := range state.order {
		if entry, ok := state.entries[objectID]; ok {
			entries = append(entries, *entry)
		}
	}
	return entries
}
