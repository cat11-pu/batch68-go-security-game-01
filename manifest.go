package task

import (
	"encoding/json"
	"fmt"
)

const (
	manifestMagic   = "gsb-quorum-replica-write-manifest"
	manifestVersion = 1
)

type manifestFile struct {
	Magic      string                  `json:"magic"`
	Version    int                     `json:"version"`
	Limits     ArbiterLimits           `json:"limits"`
	Seq        uint64                  `json:"seq"`
	Epoch      uint64                  `json:"epoch"`
	TermHigh   uint64                  `json:"term_high"`
	LeaderTerm uint64                  `json:"leader_term"`
	LeaderID   string                  `json:"leader_id"`
	Roles      map[string]string       `json:"roles"`
	Terms      []termManifest          `json:"terms"`
	Proposals  []proposalManifest      `json:"proposals"`
	Keys       map[string]ArbiterValue `json:"keys"`
	Stats      ArbiterStats            `json:"stats"`
}

type termManifest struct {
	Term    uint64   `json:"term"`
	Winner  string   `json:"winner"`
	Fenced  bool     `json:"fenced"`
	Ballots []Ballot `json:"ballots"`
}

type proposalManifest struct {
	Proposal
	Ballots []Ballot `json:"ballots"`
}

// ExportArbiter exports roles, terms, ticket roots, proposals, applied values
// and counters as one validated, versioned byte manifest.
func (a *WriteArbiter) ExportArbiter() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	leaderTerm := a.leaderTerm
	leaderID := a.leaderID
	if _, _, active := a.activeLeaderForTermLocked(leaderTerm); !active {
		leaderTerm = 0
		leaderID = ""
	}

	manifest := manifestFile{
		Magic:      manifestMagic,
		Version:    manifestVersion,
		Limits:     a.limits,
		Seq:        a.seq,
		Epoch:      a.epoch,
		TermHigh:   a.termHigh,
		LeaderTerm: leaderTerm,
		LeaderID:   leaderID,
		Roles:      make(map[string]string, len(a.roles)),
		Keys:       make(map[string]ArbiterValue, len(a.keys)),
		Stats:      a.stats,
		Terms:      make([]termManifest, 0, len(a.terms)),
		Proposals:  make([]proposalManifest, 0, len(a.proposals)),
	}
	for replicaID, role := range a.roles {
		manifest.Roles[replicaID] = role
	}
	for key, value := range a.keys {
		manifest.Keys[key] = value
	}
	for _, term := range a.terms {
		ballots := make([]Ballot, len(term.ballots))
		copy(ballots, term.ballots)
		manifest.Terms = append(manifest.Terms, termManifest{
			Term:    term.term,
			Winner:  term.winner,
			Fenced:  term.fenced,
			Ballots: ballots,
		})
	}
	for _, record := range a.proposals {
		ballots := make([]Ballot, len(record.ballots))
		copy(ballots, record.ballots)
		manifest.Proposals = append(manifest.Proposals, proposalManifest{
			Proposal: record.proposal,
			Ballots:  ballots,
		})
	}

	data, err := json.Marshal(manifest)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadManifest, err)
	}
	return data, nil
}

// LoadArbiter validates the complete payload and replaces the whole arbiter
// state only after every relationship and counter has been checked.
func (a *WriteArbiter) LoadArbiter(data []byte) error {
	loaded, err := decodeManifest(data)
	if err != nil {
		return err
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.limits = loaded.limits
	a.seq = loaded.seq
	a.epoch = loaded.epoch
	a.termHigh = loaded.termHigh
	a.leaderTerm = loaded.leaderTerm
	a.leaderID = loaded.leaderID
	a.roles = loaded.roles
	a.canonical = loaded.canonical
	a.terms = loaded.terms
	a.proposals = loaded.proposals
	a.keys = loaded.keys
	a.keyRefs = loaded.keyRefs
	a.stats = loaded.stats
	a.stats.Replicas = len(a.roles)
	a.stats.Keys = len(a.keyRefs)
	return nil
}

func decodeManifest(data []byte) (*WriteArbiter, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: empty manifest", ErrBadManifest)
	}
	var manifest manifestFile
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, fmt.Errorf("%w: invalid JSON: %v", ErrBadManifest, err)
	}
	if manifest.Magic != manifestMagic || manifest.Version != manifestVersion {
		return nil, fmt.Errorf("%w: unsupported manifest format", ErrBadManifest)
	}
	if !validArbiterLimits(manifest.Limits) {
		return nil, fmt.Errorf("%w: invalid limits", ErrBadManifest)
	}
	if manifest.Seq == 0 || manifest.Epoch == 0 || manifest.Stats.Applied < 0 ||
		manifest.Epoch != uint64(manifest.Stats.Applied)+1 {
		return nil, fmt.Errorf("%w: inconsistent sequence or epoch", ErrBadManifest)
	}
	if len(manifest.Roles) == 0 {
		return nil, fmt.Errorf("%w: missing replica roles", ErrBadManifest)
	}

	roles := make(map[string]string, len(manifest.Roles))
	canonical := make(map[string]string, len(manifest.Roles))
	for replicaID, role := range manifest.Roles {
		if replicaID == "" || !validReplicaRole(role) {
			return nil, fmt.Errorf("%w: invalid replica %q", ErrBadManifest, replicaID)
		}
		roles[replicaID] = role
		canonical[replicaID] = replicaID
	}

	terms := make(map[uint64]*termLedger, len(manifest.Terms))
	termHigh := uint64(0)
	for _, entry := range manifest.Terms {
		if entry.Term == 0 {
			return nil, fmt.Errorf("%w: zero term", ErrBadManifest)
		}
		if _, exists := terms[entry.Term]; exists {
			return nil, fmt.Errorf("%w: duplicate term %d", ErrBadManifest, entry.Term)
		}
		term := &termLedger{
			term:            entry.Term,
			ballots:         entry.Ballots,
			voterIndex:      make(map[string]int, len(entry.Ballots)),
			candidateCounts: make(map[string]int),
			fenced:          entry.Fenced,
		}
		seenVoters := make(map[string]struct{}, len(entry.Ballots))
		for index, ticket := range entry.Ballots {
			if ticket.Term != entry.Term || ticket.ReplicaID == "" || ticket.CandidateID == "" {
				return nil, fmt.Errorf("%w: malformed term ballot", ErrBadManifest)
			}
			if _, ok := roles[ticket.ReplicaID]; !ok {
				return nil, fmt.Errorf("%w: unknown ballot replica %q", ErrBadManifest, ticket.ReplicaID)
			}
			if _, ok := roles[ticket.CandidateID]; !ok {
				return nil, fmt.Errorf("%w: unknown candidate %q", ErrBadManifest, ticket.CandidateID)
			}
			if _, duplicate := seenVoters[ticket.ReplicaID]; duplicate {
				return nil, fmt.Errorf("%w: duplicate term ballot for %q", ErrBadManifest, ticket.ReplicaID)
			}
			seenVoters[ticket.ReplicaID] = struct{}{}
			term.voterIndex[ticket.ReplicaID] = index
			term.candidateCounts[ticket.CandidateID]++
		}
		if entry.Winner != "" {
			if _, ok := term.candidateCounts[entry.Winner]; !ok {
				return nil, fmt.Errorf("%w: winner %q has no ballot", ErrBadManifest, entry.Winner)
			}
			term.winner = entry.Winner
		}
		terms[entry.Term] = term
		if entry.Term > termHigh {
			termHigh = entry.Term
		}
	}
	if manifest.TermHigh != termHigh {
		return nil, fmt.Errorf("%w: term high-water mismatch", ErrBadManifest)
	}
	if manifest.LeaderTerm != 0 {
		term := terms[manifest.LeaderTerm]
		if term == nil || manifest.LeaderID == "" || term.winner != manifest.LeaderID {
			return nil, fmt.Errorf("%w: invalid leader pointer", ErrBadManifest)
		}
		if term.fenced || roles[term.winner] == RoleFenced {
			return nil, fmt.Errorf("%w: leader is fenced", ErrBadManifest)
		}
	} else if manifest.LeaderID != "" {
		return nil, fmt.Errorf("%w: leader id without term", ErrBadManifest)
	}

	proposals := make(map[string]proposalRecord, len(manifest.Proposals))
	keyRefs := make(map[string]int, len(manifest.Keys))
	seenProposalIDs := make(map[string]struct{}, len(manifest.Proposals))
	appliedCount := 0
	discardedCount := 0
	endorsementCount := 0
	latestKeyEpoch := make(map[string]uint64)
	latestKeyTerm := make(map[string]uint64)
	for _, entry := range manifest.Proposals {
		proposal := entry.Proposal
		if proposal.ProposalID == "" {
			return nil, fmt.Errorf("%w: empty proposal id", ErrBadManifest)
		}
		if _, exists := seenProposalIDs[proposal.ProposalID]; exists {
			return nil, fmt.Errorf("%w: duplicate proposal %s", ErrBadManifest, proposal.ProposalID)
		}
		seenProposalIDs[proposal.ProposalID] = struct{}{}
		switch proposal.Phase {
		case ProposalDrafted, ProposalArbitrating, ProposalApplied, ProposalDiscarded:
		default:
			return nil, fmt.Errorf("%w: invalid proposal phase %q", ErrBadManifest, proposal.Phase)
		}
		if proposal.Key == "" {
			return nil, fmt.Errorf("%w: proposal %s has empty key", ErrBadManifest, proposal.ProposalID)
		}
		term := terms[proposal.Term]
		if term == nil {
			return nil, fmt.Errorf("%w: proposal %s references missing term %d", ErrBadManifest, proposal.ProposalID, proposal.Term)
		}
		if proposal.Endorsements != len(entry.Ballots) {
			return nil, fmt.Errorf("%w: proposal %s endorsement count mismatch", ErrBadManifest, proposal.ProposalID)
		}
		if len(entry.Ballots) > manifest.Limits.VoteBudgetPerDecision {
			return nil, fmt.Errorf("%w: proposal %s exceeds ticket budget", ErrBadManifest, proposal.ProposalID)
		}

		seenEndorsers := make(map[string]struct{}, len(entry.Ballots))
		for _, ticket := range entry.Ballots {
			if ticket.Term != proposal.Term || ticket.ReplicaID == "" {
				return nil, fmt.Errorf("%w: malformed proposal ticket", ErrBadManifest)
			}
			if _, ok := roles[ticket.ReplicaID]; !ok {
				return nil, fmt.Errorf("%w: unknown endorsement replica %q", ErrBadManifest, ticket.ReplicaID)
			}
			if _, duplicate := seenEndorsers[ticket.ReplicaID]; duplicate {
				return nil, fmt.Errorf("%w: duplicate proposal ticket from %q", ErrBadManifest, ticket.ReplicaID)
			}
			seenEndorsers[ticket.ReplicaID] = struct{}{}
			if term.winner != "" && ticket.CandidateID != "" && ticket.CandidateID != term.winner {
				return nil, fmt.Errorf("%w: proposal ticket candidate mismatch", ErrBadManifest)
			}
		}

		proposals[proposal.ProposalID] = proposalRecord{proposal: proposal, ballots: entry.Ballots}
		if proposal.Phase != ProposalDiscarded {
			keyRefs[proposal.Key]++
		}
		switch proposal.Phase {
		case ProposalApplied:
			appliedCount++
			if proposal.Epoch == 0 {
				return nil, fmt.Errorf("%w: applied proposal %s has zero epoch", ErrBadManifest, proposal.ProposalID)
			}
			if proposal.Epoch >= latestKeyEpoch[proposal.Key] {
				latestKeyEpoch[proposal.Key] = proposal.Epoch
				latestKeyTerm[proposal.Key] = proposal.Term
			}
			value, ok := manifest.Keys[proposal.Key]
			if !ok || value.Key != proposal.Key || value.Epoch < proposal.Epoch {
				return nil, fmt.Errorf("%w: applied proposal %s lacks matching key value", ErrBadManifest, proposal.ProposalID)
			}
		case ProposalDiscarded:
			discardedCount++
		}
		endorsementCount += len(entry.Ballots)
	}

	if manifest.Stats.Proposals != len(manifest.Proposals) {
		return nil, fmt.Errorf("%w: proposal counter mismatch", ErrBadManifest)
	}
	if manifest.Stats.Applied != appliedCount {
		return nil, fmt.Errorf("%w: applied counter mismatch", ErrBadManifest)
	}
	if manifest.Stats.Discarded != discardedCount {
		return nil, fmt.Errorf("%w: discarded counter mismatch", ErrBadManifest)
	}
	if manifest.Stats.Endorsements != endorsementCount {
		return nil, fmt.Errorf("%w: endorsement counter mismatch", ErrBadManifest)
	}
	for key, value := range manifest.Keys {
		if key == "" || value.Key != key || value.Epoch == 0 || value.Term == 0 {
			return nil, fmt.Errorf("%w: invalid key value %q", ErrBadManifest, key)
		}
		latestEpoch, hasApplied := latestKeyEpoch[key]
		if !hasApplied || value.Epoch != latestEpoch || value.Term != latestKeyTerm[key] {
			return nil, fmt.Errorf("%w: key %s value does not match its latest applied proposal", ErrBadManifest, key)
		}
	}

	loaded := &WriteArbiter{
		limits:     manifest.Limits,
		seq:        manifest.Seq,
		epoch:      manifest.Epoch,
		termHigh:   manifest.TermHigh,
		leaderTerm: manifest.LeaderTerm,
		leaderID:   manifest.LeaderID,
		roles:      roles,
		canonical:  canonical,
		terms:      terms,
		proposals:  proposals,
		keys:       manifest.Keys,
		keyRefs:    keyRefs,
		stats:      manifest.Stats,
	}
	loaded.stats.Replicas = len(roles)
	loaded.stats.Keys = len(keyRefs)
	return loaded, nil
}
