package task

// Campaign nominates one replica for a term. The candidate does not win until
// a majority of replicas cast a ballot for it in that term.
func (a *WriteArbiter) Campaign(replicaID string, term uint64) (Election, error) {
	return Election{}, errNotImplemented
}

// CastVote records one replica ballot for a candidate in a term. A replica may
// vote at most once per term regardless of how many candidates ask for it.
func (a *WriteArbiter) CastVote(term uint64, replicaID, candidateID string) (Election, error) {
	return Election{}, errNotImplemented
}

// Leader reports the replica that currently holds the highest winning term.
func (a *WriteArbiter) Leader() (Election, bool) {
	return Election{}, false
}

// FenceLeader retires the leader of one term after its lease elapsed. Every
// proposal tied to that term becomes unusable.
func (a *WriteArbiter) FenceLeader(term uint64) error {
	return errNotImplemented
}

// RoleOf reports the role of one replica.
func (a *WriteArbiter) RoleOf(replicaID string) (string, bool) {
	return "", false
}

// Propose opens one write proposal under a leader term.
func (a *WriteArbiter) Propose(key string, value int64, term uint64) (Proposal, error) {
	return Proposal{}, errNotImplemented
}

// Endorse records one replica endorsement for a proposal.
func (a *WriteArbiter) Endorse(proposalID, replicaID string) (Proposal, error) {
	return Proposal{}, errNotImplemented
}

// Decide applies a proposal once its endorsements reach the write quorum.
func (a *WriteArbiter) Decide(proposalID string) (Proposal, error) {
	return Proposal{}, errNotImplemented
}

// Withdraw discards a proposal that has not been applied.
func (a *WriteArbiter) Withdraw(proposalID string) (Proposal, error) {
	return Proposal{}, errNotImplemented
}

// ProposalOf returns one proposal.
func (a *WriteArbiter) ProposalOf(proposalID string) (Proposal, bool) {
	return Proposal{}, false
}

// BallotsOf lists the ballots recorded for one proposal.
func (a *WriteArbiter) BallotsOf(proposalID string) []Ballot {
	return nil
}

// Consume returns the applied value of one key.
func (a *WriteArbiter) Consume(key string) (ArbiterValue, error) {
	return ArbiterValue{}, errNotImplemented
}

// ValueOf returns the applied value of one key.
func (a *WriteArbiter) ValueOf(key string) (ArbiterValue, bool) {
	return ArbiterValue{}, false
}

// AppliedEpoch reports the applied-write epoch recorded for one key.
func (a *WriteArbiter) AppliedEpoch(key string) uint64 {
	return 0
}

// SetRole changes the role of one replica.
func (a *WriteArbiter) SetRole(replicaID, role string) error {
	return errNotImplemented
}

// Stats reports the counters of the arbiter.
func (a *WriteArbiter) Stats() ArbiterStats {
	return ArbiterStats{}
}

// ExportArbiter exports roles, terms, ballots, proposals, applied values and
// counters as an opaque byte string.
func (a *WriteArbiter) ExportArbiter() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadArbiter replaces the whole arbiter state with an exported manifest after
// validating the complete payload.
func (a *WriteArbiter) LoadArbiter(data []byte) error {
	return errNotImplemented
}
