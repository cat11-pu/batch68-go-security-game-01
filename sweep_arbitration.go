package task

// OpenSweep opens a new reconciliation sweep at the given epoch. Epochs must
// advance and no other sweep may still be collecting.
func (r *ReplicaManifestReconciler) OpenSweep(epoch uint64) (Sweep, error) {
	return Sweep{}, errNotImplemented
}

// CollectReplica freezes one replica's watermark into an open sweep. When the
// last replica is collected the sweep reaches quorum and stops accepting new
// collections.
func (r *ReplicaManifestReconciler) CollectReplica(sweepID, replicaID string) (Sweep, error) {
	return Sweep{}, errNotImplemented
}

// Adjudicate seals one sweep at quorum, decides a single dominant version per
// object and drafts conflict or missing repair tickets within the comparison
// and ticket budgets.
func (r *ReplicaManifestReconciler) Adjudicate(sweepID string) (Sweep, error) {
	return Sweep{}, errNotImplemented
}

// ArchiveSweep archives one adjudicated sweep so the next epoch can open.
func (r *ReplicaManifestReconciler) ArchiveSweep(sweepID string) (Sweep, error) {
	return Sweep{}, errNotImplemented
}

// RepairTicketOf returns one repair ticket.
func (r *ReplicaManifestReconciler) RepairTicketOf(ticketID string) (RepairTicket, bool) {
	return RepairTicket{}, false
}

// TicketsOf lists the repair tickets drafted by one sweep in sequence order.
func (r *ReplicaManifestReconciler) TicketsOf(sweepID string) []RepairTicket {
	return nil
}

// DispatchTicket moves one drafted repair ticket to its dispatched state.
func (r *ReplicaManifestReconciler) DispatchTicket(ticketID string) (RepairTicket, error) {
	return RepairTicket{}, errNotImplemented
}

// SweepOf returns one sweep.
func (r *ReplicaManifestReconciler) SweepOf(sweepID string) (Sweep, bool) {
	return Sweep{}, false
}

// ExportState exports replicas, watermarks, sweeps, tickets and counters as an
// opaque byte string.
func (r *ReplicaManifestReconciler) ExportState() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadState replaces the whole reconciler state with an exported state after
// validating it completely. A malformed payload leaves the state untouched.
func (r *ReplicaManifestReconciler) LoadState(data []byte) error {
	return errNotImplemented
}
