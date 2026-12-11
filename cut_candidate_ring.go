package task

// OpenCut advances the camera cut and drops every candidate ticket published
// under an earlier cut. The new cut is returned together with the number of
// dropped tickets.
func (r *LightCandidateRing) OpenCut() (CutView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	dropped := r.stats.Outstanding
	for _, entry := range r.lights {
		if entry.outstanding != 0 {
			entry.clearTickets()
		}
	}
	r.rings = make(map[int]*candidateBucket)
	r.cut++
	r.stats.Cuts++
	r.stats.Dropped += int64(dropped)
	r.stats.Outstanding = 0
	return CutView{Cut: r.cut, Dropped: dropped}, nil
}

// CurrentCut reports the camera cut currently open.
func (r *LightCandidateRing) CurrentCut() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cut
}

// Publish queues one candidate ticket for a light in one cluster ring of the
// current cut. A cut must be open, the cluster must be in range, the light must
// be enrolled, the same light must not already hold a ticket for the same
// cluster and cut, and the ring must have spare depth.
func (r *LightCandidateRing) Publish(clusterID int, lightID string) (CandidateView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.cut == 0 {
		r.stats.Rejected++
		return CandidateView{}, ErrNoCut
	}
	if !r.validCluster(clusterID) {
		r.stats.Rejected++
		return CandidateView{}, ErrClusterMissing
	}
	entry, ok := r.lights[lightID]
	if !ok {
		r.stats.Rejected++
		return CandidateView{}, ErrLightMissing
	}
	if entry.hasTicket(clusterID) {
		r.stats.Rejected++
		return CandidateView{}, ErrTicketExists
	}

	bucket := r.rings[clusterID]
	if bucket == nil {
		if r.cfg.RingDepth <= 0 {
			r.stats.Rejected++
			return CandidateView{}, ErrRingFull
		}
		bucket = &candidateBucket{cut: r.cut}
		r.rings[clusterID] = bucket
	}
	if bucket.size >= r.cfg.RingDepth {
		r.stats.Rejected++
		return CandidateView{}, ErrRingFull
	}

	r.seq++
	candidate := CandidateView{
		ClusterID: clusterID,
		LightID:   entry.view.LightID,
		Cut:       r.cut,
		Ticket:    r.seq,
		Priority:  entry.view.Priority,
	}
	if !bucket.push(candidate, r.cfg.RingDepth) {
		r.seq--
		r.stats.Rejected++
		return CandidateView{}, ErrRingFull
	}

	entry.addTicket(clusterID, candidate.Ticket)
	entry.view.Publishes++
	r.stats.Publishes++
	r.stats.Issued++
	r.stats.Outstanding++
	return candidate, nil
}

// Drain removes up to limit candidates from the head of one cluster ring. The
// cut must be the current cut and limit must not exceed MaxScanPerDrain; a
// rejected drain leaves the ring untouched.
func (r *LightCandidateRing) Drain(clusterID int, cut uint64, limit int) (DrainView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if cut != r.cut {
		r.stats.Stale++
		r.stats.Rejected++
		return DrainView{}, ErrStaleCut
	}
	if !r.validCluster(clusterID) {
		r.stats.Rejected++
		return DrainView{}, ErrClusterMissing
	}
	if limit <= 0 {
		r.stats.Rejected++
		return DrainView{}, ErrInvalidArgument
	}
	if limit > r.cfg.MaxScanPerDrain {
		r.stats.Rejected++
		return DrainView{}, ErrScanBudget
	}

	bucket := r.rings[clusterID]
	if bucket == nil {
		r.lastScanned = 0
		r.stats.Drains++
		return DrainView{ClusterID: clusterID, Cut: cut}, nil
	}

	toDrain := limit
	if bucket.size < toDrain {
		toDrain = bucket.size
	}
	for i := 0; i < toDrain; i++ {
		candidate := bucket.pop()
		if entry, ok := r.lights[candidate.LightID]; ok {
			entry.removeTicket(candidate.ClusterID, candidate.Ticket)
		}
		r.stats.Outstanding--
	}

	r.lastScanned = int64(toDrain)
	r.stats.Scanned += int64(toDrain)
	r.stats.Drains++
	return DrainView{
		ClusterID: clusterID,
		Cut:       cut,
		Drained:   toDrain,
		Remaining: bucket.size,
		Scanned:   toDrain,
	}, nil
}

// Peek reports the head candidate of one cluster ring without removing it.
func (r *LightCandidateRing) Peek(clusterID int) (CandidateView, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.validCluster(clusterID) {
		return CandidateView{}, false
	}
	bucket := r.rings[clusterID]
	if bucket == nil || bucket.size == 0 {
		return CandidateView{}, false
	}
	return bucket.at(0), true
}

// DropCandidate removes one candidate ticket from a cluster ring.
func (r *LightCandidateRing) DropCandidate(clusterID int, ticket uint64) (CandidateView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !r.validCluster(clusterID) {
		r.stats.Rejected++
		return CandidateView{}, ErrClusterMissing
	}
	bucket := r.rings[clusterID]
	if bucket == nil {
		r.stats.Rejected++
		return CandidateView{}, ErrTicketMissing
	}
	index := bucket.index(ticket)
	if index < 0 {
		r.stats.Rejected++
		return CandidateView{}, ErrTicketMissing
	}

	candidate := bucket.at(index)
	entry, ok := r.lights[candidate.LightID]
	if !ok || !entry.removeTicket(candidate.ClusterID, candidate.Ticket) {
		r.stats.Rejected++
		return CandidateView{}, ErrBadLedger
	}
	bucket.removeAt(index)
	r.stats.Outstanding--
	return candidate, nil
}

// Candidates reports the queued candidates of one cluster ring in FIFO order.
func (r *LightCandidateRing) Candidates(clusterID int) []CandidateView {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.validCluster(clusterID) {
		return nil
	}
	bucket := r.rings[clusterID]
	if bucket == nil {
		return nil
	}
	return bucket.candidates()
}

// Outstanding reports how many candidate tickets one light still holds.
func (r *LightCandidateRing) Outstanding(id string) (int, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.lights[id]
	if !ok {
		return 0, false
	}
	return entry.outstanding, true
}

// ClusterDepth reports the queued depth and the depth capacity of one cluster
// ring.
func (r *LightCandidateRing) ClusterDepth(clusterID int) (int, int, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.validCluster(clusterID) {
		return 0, 0, false
	}
	depth := 0
	if bucket := r.rings[clusterID]; bucket != nil {
		depth = bucket.size
	}
	return depth, r.cfg.RingDepth, true
}

// TicketTotal reports how many candidate tickets the ring has issued.
func (r *LightCandidateRing) TicketTotal() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return int64(r.seq)
}
