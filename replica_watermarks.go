package task

// RegisterReplica adds one replica at generation one with watermark zero.
func (r *ReplicaManifestReconciler) RegisterReplica(replicaID, region string) (Replica, error) {
	return Replica{}, errNotImplemented
}

// AdvanceWatermark moves one replica watermark strictly forward and advances
// its generation. A repeated or smaller watermark is stale.
func (r *ReplicaManifestReconciler) AdvanceWatermark(replicaID string, watermark uint64) (Replica, error) {
	return Replica{}, errNotImplemented
}

// RetireReplica retires one replica. A retired replica rejects watermark
// advances, publications and collections.
func (r *ReplicaManifestReconciler) RetireReplica(replicaID string) (Replica, error) {
	return Replica{}, errNotImplemented
}

// ReplicaOf returns the public view of one replica.
func (r *ReplicaManifestReconciler) ReplicaOf(replicaID string) (Replica, bool) {
	return Replica{}, false
}

// PublishEntry records one object version for one replica. The entry epoch
// must not be ahead of the replica watermark, an equal vector is a duplicate
// and a republished vector must strictly dominate the stored one.
func (r *ReplicaManifestReconciler) PublishEntry(replicaID, objectID, digest string, size int64, vector VersionVector) (ManifestEntry, error) {
	return ManifestEntry{}, errNotImplemented
}

// EntryOf returns one replica's manifest entry for one object.
func (r *ReplicaManifestReconciler) EntryOf(replicaID, objectID string) (ManifestEntry, bool) {
	return ManifestEntry{}, false
}

// EntriesOf lists one replica's manifest entries in publication order.
func (r *ReplicaManifestReconciler) EntriesOf(replicaID string) []ManifestEntry {
	return nil
}
