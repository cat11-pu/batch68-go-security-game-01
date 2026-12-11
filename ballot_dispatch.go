package task

// Harvest scans one shard's readiness bitmap up to the per-round word budget
// and issues one ballot for the ready sockets.
func (p *ReadyDispatchPlane) Harvest(shardID int) (Ballot, error) {
	return Ballot{}, errNotImplemented
}

// Claim converts one issued ballot into dispatches and marks it claimed. A
// ballot can be claimed at most once.
func (p *ReadyDispatchPlane) Claim(ballotID string) ([]Dispatch, error) {
	return nil, errNotImplemented
}

// Discard retires one issued ballot without dispatching it.
func (p *ReadyDispatchPlane) Discard(ballotID string) (Ballot, error) {
	return Ballot{}, errNotImplemented
}

// BallotState returns the public view of one ballot.
func (p *ReadyDispatchPlane) BallotState(ballotID string) (Ballot, bool) {
	return Ballot{}, false
}

// DispatchCount reports how many ready items were dispatched.
func (p *ReadyDispatchPlane) DispatchCount() int {
	return 0
}

// MergeCount reports how many repeated readiness signals were merged.
func (p *ReadyDispatchPlane) MergeCount() int {
	return 0
}

// RejectCount reports how many operations were refused.
func (p *ReadyDispatchPlane) RejectCount() int {
	return 0
}

// FreezeDispatch exports sockets, pending bits, ballots and counters as
// opaque bytes.
func (p *ReadyDispatchPlane) FreezeDispatch() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadDispatch replaces the whole plane state with frozen bytes.
func (p *ReadyDispatchPlane) LoadDispatch(data []byte) error {
	return errNotImplemented
}
