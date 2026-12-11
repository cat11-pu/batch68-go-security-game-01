package task

// PurgeStale removes candidate tickets whose cut is older than the current cut
// and reports how many were dropped. It is a no-op before the first cut.
func (r *LightCandidateRing) PurgeStale() int {
	return 0
}

// Stats reports the counters of the ring.
func (r *LightCandidateRing) Stats() RingStats {
	return r.stats
}

// Scans reports how many candidate records the last drain inspected.
func (r *LightCandidateRing) Scans() int64 {
	return 0
}

// ExportRing exports the lights, cluster rings, cut, ticket sequence and
// counters as an opaque byte string. The encoding is not part of the API
// contract.
func (r *LightCandidateRing) ExportRing() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadRing replaces the whole ring state with an exported byte string after
// validating the complete payload. A malformed payload leaves the ring
// untouched.
func (r *LightCandidateRing) LoadRing(data []byte) error {
	return errNotImplemented
}
