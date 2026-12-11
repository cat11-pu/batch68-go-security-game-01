package task

import "fmt"

// Campaign nominates one replica for a term and records its own ballot. The
// candidate becomes leader only after the ledger's election majority is met.
func (a *WriteArbiter) Campaign(replicaID string, term uint64) (Election, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	canonicalID := a.canonicalReplicaIDLocked(replicaID)
	if canonicalID == "" {
		a.stats.Rejected++
		return Election{}, fmt.Errorf("%w: %q", ErrUnknownReplica, replicaID)
	}
	if term == 0 || term < a.termHigh {
		a.stats.Rejected++
		return Election{}, fmt.Errorf("%w: campaign term %d is below high-water term %d", ErrTermStale, term, a.termHigh)
	}
	if a.roles[canonicalID] == RoleFenced {
		a.stats.Fenced++
		a.stats.Rejected++
		return Election{}, fmt.Errorf("%w: replica %s", ErrReplicaFenced, canonicalID)
	}

	t := a.termLedgerLocked(term)
	if t.fenced {
		a.stats.Rejected++
		return Election{}, fmt.Errorf("%w: term %d", ErrLeaderFenced, term)
	}
	if _, exists := t.voterIndex[canonicalID]; exists {
		a.stats.DuplicateVotes++
		a.stats.Rejected++
		return Election{}, fmt.Errorf("%w: replica %s already voted in term %d", ErrDuplicateVote, canonicalID, term)
	}

	a.roles[canonicalID] = RoleCandidate
	ballot := Ballot{Term: term, ReplicaID: canonicalID, CandidateID: canonicalID}
	t.voterIndex[canonicalID] = len(t.ballots)
	t.ballots = append(t.ballots, ballot)
	t.candidateCounts[canonicalID]++
	if term > a.termHigh {
		a.termHigh = term
	}
	a.stats.Campaigns++
	a.reconcileElectionLocked(t)
	return a.electionViewLocked(t, canonicalID), nil
}

// CastVote records one replica ballot for a candidate in a term. A replica may
// vote at most once per term regardless of how many candidates ask for it.
func (a *WriteArbiter) CastVote(term uint64, replicaID, candidateID string) (Election, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	voterID := a.canonicalReplicaIDLocked(replicaID)
	candidateCanonical := a.canonicalReplicaIDLocked(candidateID)
	if voterID == "" || candidateCanonical == "" {
		a.stats.Rejected++
		return Election{}, fmt.Errorf("%w: voter=%q candidate=%q", ErrUnknownReplica, replicaID, candidateID)
	}
	if term == 0 || term < a.termHigh {
		a.stats.Rejected++
		return Election{}, fmt.Errorf("%w: vote term %d is below high-water term %d", ErrTermStale, term, a.termHigh)
	}
	if a.roles[voterID] == RoleFenced || a.roles[candidateCanonical] == RoleFenced {
		a.stats.Fenced++
		a.stats.Rejected++
		return Election{}, fmt.Errorf("%w: fenced replica cannot vote", ErrReplicaFenced)
	}

	t := a.termLedgerLocked(term)
	if t.fenced {
		a.stats.Rejected++
		return Election{}, fmt.Errorf("%w: term %d", ErrLeaderFenced, term)
	}
	if _, exists := t.voterIndex[voterID]; exists {
		a.stats.DuplicateVotes++
		a.stats.Rejected++
		return Election{}, fmt.Errorf("%w: replica %s already voted in term %d", ErrDuplicateVote, voterID, term)
	}

	ballot := Ballot{Term: term, ReplicaID: voterID, CandidateID: candidateCanonical}
	t.voterIndex[voterID] = len(t.ballots)
	t.ballots = append(t.ballots, ballot)
	t.candidateCounts[candidateCanonical]++
	if term > a.termHigh {
		a.termHigh = term
	}
	a.reconcileElectionLocked(t)
	return a.electionViewLocked(t, candidateCanonical), nil
}

// Leader reports the replica that currently holds the active winning term.
func (a *WriteArbiter) Leader() (Election, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	t, leaderID, ok := a.activeLeaderForTermLocked(a.leaderTerm)
	if !ok {
		return Election{}, false
	}
	view := a.electionViewLocked(t, leaderID)
	view.Role = RoleLeader
	view.Won = true
	return view, true
}

// FenceLeader retires the leader of one term after its lease elapsed. Every
// proposal tied to that term becomes unusable.
func (a *WriteArbiter) FenceLeader(term uint64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	t := a.terms[term]
	if t == nil {
		return nil
	}
	if !t.fenced {
		t.fenced = true
		if t.winner != "" && a.roles[t.winner] != RoleFenced {
			a.roles[t.winner] = RoleFenced
			a.stats.Fenced++
		}
	}
	if a.leaderTerm == term {
		a.leaderTerm = 0
		a.leaderID = ""
	}
	return nil
}

// RoleOf reports the role of one replica.
func (a *WriteArbiter) RoleOf(replicaID string) (string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	canonicalID := a.canonicalReplicaIDLocked(replicaID)
	if canonicalID == "" {
		return "", false
	}
	return a.roles[canonicalID], true
}

// Propose opens one write proposal under the active leader term and reserves
// the next per-key settlement epoch.
func (a *WriteArbiter) Propose(key string, value int64, term uint64) (Proposal, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !validArbiterLimits(a.limits) {
		a.stats.Rejected++
		return Proposal{}, fmt.Errorf("%w: current limits are invalid", ErrInvalidLimit)
	}
	if _, _, ok := a.activeLeaderForTermLocked(term); !ok {
		a.stats.Rejected++
		return Proposal{}, a.termRejectionLocked(term)
	}
	if _, tracked := a.keyRefs[key]; !tracked && len(a.keyRefs) >= a.limits.MaxKeys {
		a.stats.Rejected++
		return Proposal{}, fmt.Errorf("%w: max %d keys", ErrKeyQuota, a.limits.MaxKeys)
	}

	nextKeyEpoch := uint64(1)
	if current, exists := a.keys[key]; exists {
		nextKeyEpoch = current.Epoch + 1
	}
	proposalID := fmt.Sprintf("proposal-%06d", a.seq)
	a.seq++
	proposal := Proposal{
		ProposalID:   proposalID,
		Key:          key,
		Value:        value,
		Term:         term,
		Phase:        ProposalDrafted,
		Endorsements: 0,
		Epoch:        nextKeyEpoch,
	}
	a.proposals[proposalID] = proposalRecord{proposal: proposal}
	a.keyRefs[key]++
	a.stats.Proposals++
	a.stats.Keys = len(a.keyRefs)
	return proposal, nil
}

// Endorse records one unique replica endorsement for a proposal.
func (a *WriteArbiter) Endorse(proposalID, replicaID string) (Proposal, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	record, ok := a.proposals[proposalID]
	if !ok {
		a.stats.Rejected++
		return Proposal{}, fmt.Errorf("%w: %s", ErrProposalGone, proposalID)
	}
	proposal := record.proposal
	if proposal.Phase == ProposalApplied || proposal.Phase == ProposalDiscarded {
		a.stats.Rejected++
		return Proposal{}, fmt.Errorf("%w: proposal %s is %s", ErrProposalPhase, proposalID, proposal.Phase)
	}

	voterID := a.canonicalReplicaIDLocked(replicaID)
	if voterID == "" {
		a.stats.Rejected++
		return Proposal{}, fmt.Errorf("%w: %q", ErrUnknownReplica, replicaID)
	}
	if a.roles[voterID] == RoleFenced {
		a.stats.Fenced++
		a.stats.Rejected++
		return Proposal{}, fmt.Errorf("%w: replica %s", ErrReplicaFenced, voterID)
	}
	if _, _, active := a.activeLeaderForTermLocked(proposal.Term); !active {
		a.stats.Rejected++
		return Proposal{}, a.termRejectionLocked(proposal.Term)
	}

	for _, ticket := range record.ballots {
		if ticket.ReplicaID == voterID {
			a.stats.DuplicateVotes++
			a.stats.Rejected++
			return Proposal{}, fmt.Errorf("%w: replica %s already endorsed proposal %s", ErrDuplicateVote, voterID, proposalID)
		}
	}
	if len(record.ballots) >= a.limits.VoteBudgetPerDecision {
		a.stats.Rejected++
		return Proposal{}, fmt.Errorf("%w: proposal %s has %d tickets", ErrVoteBudget, proposalID, len(record.ballots))
	}

	candidateID := ""
	if term := a.terms[proposal.Term]; term != nil {
		candidateID = term.winner
	}
	record.ballots = append(record.ballots, Ballot{
		Term:        proposal.Term,
		ReplicaID:   voterID,
		CandidateID: candidateID,
	})
	proposal.Endorsements = len(record.ballots)
	if proposal.Phase == ProposalDrafted && proposal.Endorsements >= a.limits.WriteQuorum {
		proposal.Phase = ProposalArbitrating
	}
	record.proposal = proposal
	a.proposals[proposalID] = record
	a.stats.Endorsements++
	return proposal, nil
}

// Decide verifies the proposal's bounded ticket set and applies it exactly
// once when the current term, per-key epoch and write quorum all agree.
func (a *WriteArbiter) Decide(proposalID string) (Proposal, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	record, ok := a.proposals[proposalID]
	if !ok {
		a.stats.Rejected++
		return Proposal{}, fmt.Errorf("%w: %s", ErrProposalGone, proposalID)
	}
	proposal := record.proposal
	if proposal.Phase != ProposalDrafted && proposal.Phase != ProposalArbitrating {
		a.stats.Rejected++
		return Proposal{}, fmt.Errorf("%w: proposal %s is %s", ErrProposalPhase, proposalID, proposal.Phase)
	}
	if _, _, active := a.activeLeaderForTermLocked(proposal.Term); !active {
		a.stats.Rejected++
		return Proposal{}, a.termRejectionLocked(proposal.Term)
	}

	expectedEpoch := uint64(1)
	if current, exists := a.keys[proposal.Key]; exists {
		expectedEpoch = current.Epoch + 1
	}
	if proposal.Epoch != expectedEpoch {
		a.stats.Rejected++
		return Proposal{}, fmt.Errorf("%w: key %s proposal epoch %d, expected %d", ErrEpochStale, proposal.Key, proposal.Epoch, expectedEpoch)
	}

	budget := a.limits.VoteBudgetPerDecision
	if budget <= 0 {
		budget = len(record.ballots)
	}
	if len(record.ballots) > budget {
		a.stats.Rejected++
		return Proposal{}, fmt.Errorf("%w: proposal %s has %d tickets, budget %d", ErrVoteBudget, proposalID, len(record.ballots), budget)
	}

	seenVoters := make(map[string]struct{}, len(record.ballots))
	term := a.terms[proposal.Term]
	for _, ticket := range record.ballots {
		a.stats.Compares++
		if ticket.Term != proposal.Term {
			a.stats.Rejected++
			return Proposal{}, fmt.Errorf("%w: ticket term %d does not match proposal term %d", ErrTermStale, ticket.Term, proposal.Term)
		}
		if _, exists := a.roles[ticket.ReplicaID]; !exists {
			a.stats.Rejected++
			return Proposal{}, fmt.Errorf("%w: ticket replica %s", ErrUnknownReplica, ticket.ReplicaID)
		}
		if _, duplicate := seenVoters[ticket.ReplicaID]; duplicate {
			a.stats.DuplicateVotes++
			a.stats.Rejected++
			return Proposal{}, fmt.Errorf("%w: ticket from %s is counted twice", ErrDuplicateVote, ticket.ReplicaID)
		}
		seenVoters[ticket.ReplicaID] = struct{}{}
		if term != nil && term.winner != "" && ticket.CandidateID != "" && ticket.CandidateID != term.winner {
			a.stats.Rejected++
			return Proposal{}, fmt.Errorf("%w: ticket candidate %s does not match leader %s", ErrTermStale, ticket.CandidateID, term.winner)
		}
	}

	if len(record.ballots) < a.limits.WriteQuorum {
		a.stats.QuorumShort++
		a.stats.Rejected++
		return Proposal{}, fmt.Errorf("%w: proposal %s has %d endorsements, need %d", ErrQuorumShort, proposalID, len(record.ballots), a.limits.WriteQuorum)
	}

	settled := ArbiterValue{
		Key:   proposal.Key,
		Value: proposal.Value,
		Term:  proposal.Term,
		Epoch: proposal.Epoch,
	}
	a.keys[proposal.Key] = settled
	proposal.Phase = ProposalApplied
	proposal.Endorsements = len(record.ballots)
	record.proposal = proposal
	a.proposals[proposalID] = record
	a.epoch++
	a.stats.Applied++
	a.stats.Keys = len(a.keyRefs)
	return proposal, nil
}

// Withdraw discards a proposal that has not been applied.
func (a *WriteArbiter) Withdraw(proposalID string) (Proposal, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	record, ok := a.proposals[proposalID]
	if !ok {
		a.stats.Rejected++
		return Proposal{}, fmt.Errorf("%w: %s", ErrProposalGone, proposalID)
	}
	proposal := record.proposal
	if proposal.Phase == ProposalApplied || proposal.Phase == ProposalDiscarded {
		a.stats.Rejected++
		return Proposal{}, fmt.Errorf("%w: proposal %s is %s", ErrProposalPhase, proposalID, proposal.Phase)
	}

	proposal.Phase = ProposalDiscarded
	record.proposal = proposal
	a.proposals[proposalID] = record
	a.keyRefs[proposal.Key]--
	if a.keyRefs[proposal.Key] <= 0 {
		delete(a.keyRefs, proposal.Key)
	}
	a.stats.Discarded++
	a.stats.Keys = len(a.keyRefs)
	return proposal, nil
}

// ProposalOf returns one proposal copy.
func (a *WriteArbiter) ProposalOf(proposalID string) (Proposal, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	record, ok := a.proposals[proposalID]
	if !ok {
		return Proposal{}, false
	}
	return record.proposal, true
}

// BallotsOf returns a copy of the ticket roots recorded for one proposal.
func (a *WriteArbiter) BallotsOf(proposalID string) []Ballot {
	a.mu.Lock()
	defer a.mu.Unlock()
	record, ok := a.proposals[proposalID]
	if !ok || len(record.ballots) == 0 {
		return nil
	}
	ballots := make([]Ballot, len(record.ballots))
	copy(ballots, record.ballots)
	return ballots
}

// Consume returns the applied value of one key without removing it.
func (a *WriteArbiter) Consume(key string) (ArbiterValue, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	value, ok := a.keys[key]
	if !ok {
		return ArbiterValue{}, fmt.Errorf("%w: %s", ErrKeyMissing, key)
	}
	return value, nil
}

// ValueOf returns the applied value of one key.
func (a *WriteArbiter) ValueOf(key string) (ArbiterValue, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	value, ok := a.keys[key]
	return value, ok
}

// AppliedEpoch reports the per-key epoch of the latest applied write.
func (a *WriteArbiter) AppliedEpoch(key string) uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.keys[key].Epoch
}

// SetRole changes the role of one replica.
func (a *WriteArbiter) SetRole(replicaID, role string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	canonicalID := a.canonicalReplicaIDLocked(replicaID)
	if canonicalID == "" {
		a.stats.Rejected++
		return fmt.Errorf("%w: %q", ErrUnknownReplica, replicaID)
	}
	if !validReplicaRole(role) {
		a.stats.Rejected++
		return fmt.Errorf("%w: %q", ErrInvalidRole, role)
	}
	a.roles[canonicalID] = role
	if role == RoleFenced {
		a.stats.Fenced++
	}
	return nil
}
