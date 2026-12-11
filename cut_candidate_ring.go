package task

// OpenCut advances the camera cut and drops every candidate ticket published
// under an earlier cut. The new cut is returned together with the number of
// dropped tickets.
func (r *LightCandidateRing) OpenCut() (CutView, error) {
	return CutView{}, errNotImplemented
}

// CurrentCut reports the camera cut currently open.
func (r *LightCandidateRing) CurrentCut() uint64 {
	return 0
}

// Publish queues one candidate ticket for a light in one cluster ring of the
// current cut. A cut must be open, the cluster must be in range, the light must
// be enrolled, the same light must not already hold a ticket for the same
// cluster and cut, and the ring must have spare depth.
func (r *LightCandidateRing) Publish(clusterID int, lightID string) (CandidateView, error) {
	return CandidateView{}, errNotImplemented
}

// Drain removes up to limit candidates from the head of one cluster ring. The
// cut must be the current cut and limit must not exceed MaxScanPerDrain; a
// rejected drain leaves the ring untouched.
func (r *LightCandidateRing) Drain(clusterID int, cut uint64, limit int) (DrainView, error) {
	return DrainView{}, errNotImplemented
}

// Peek reports the head candidate of one cluster ring without removing it.
func (r *LightCandidateRing) Peek(clusterID int) (CandidateView, bool) {
	return CandidateView{}, false
}

// DropCandidate removes one candidate ticket from a cluster ring.
func (r *LightCandidateRing) DropCandidate(clusterID int, ticket uint64) (CandidateView, error) {
	return CandidateView{}, errNotImplemented
}

// Candidates reports the queued candidates of one cluster ring in FIFO order.
func (r *LightCandidateRing) Candidates(clusterID int) []CandidateView {
	return nil
}

// Outstanding reports how many candidate tickets one light still holds.
func (r *LightCandidateRing) Outstanding(id string) (int, bool) {
	return 0, false
}

// ClusterDepth reports the queued depth and the depth capacity of one cluster
// ring.
func (r *LightCandidateRing) ClusterDepth(clusterID int) (int, int, bool) {
	return 0, 0, false
}

// TicketTotal reports how many candidate tickets the ring has issued.
func (r *LightCandidateRing) TicketTotal() int64 {
	return 0
}
