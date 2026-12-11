package task

import (
	"errors"
	"fmt"
	"strconv"
	"sync"
)

// errNotImplemented marks operations that are not supplied by this build.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the quorum write arbiter.
var (
	ErrInvalidLimit   = errors.New("invalid arbiter limit")
	ErrTermStale      = errors.New("term is stale or regressed")
	ErrDuplicateVote  = errors.New("replica already voted in this term")
	ErrUnknownReplica = errors.New("replica is not part of the arbiter")
	ErrReplicaFenced  = errors.New("replica is fenced")
	ErrLeaderFenced   = errors.New("leader term is fenced")
	ErrQuorumShort    = errors.New("arbitration quorum is short")
	ErrVoteBudget     = errors.New("vote budget exhausted for the decision")
	ErrProposalGone   = errors.New("proposal not found")
	ErrProposalPhase  = errors.New("proposal is not in the expected phase")
	ErrKeyQuota       = errors.New("key quota exhausted")
	ErrKeyMissing     = errors.New("key has no applied write")
	ErrBadManifest    = errors.New("malformed arbiter manifest")
	ErrEpochStale     = errors.New("key epoch is stale or regressed")
	ErrNoLeader       = errors.New("term has no elected leader")
	ErrInvalidRole    = errors.New("invalid replica role")
)

// Proposal phases kept by the arbiter.
const (
	ProposalDrafted     = "drafted"
	ProposalArbitrating = "arbitrating"
	ProposalApplied     = "applied"
	ProposalDiscarded   = "discarded"
)

// Replica roles kept by the arbiter.
const (
	RoleFollower  = "follower"
	RoleCandidate = "candidate"
	RoleLeader    = "leader"
	RoleFenced    = "fenced"
)

// ArbiterLimits bounds one quorum write arbiter. MaxKeys caps the number of
// keys with a live proposal, MaxReplicas the replica set, WriteQuorum the
// number of endorsements needed to apply a write, and VoteBudgetPerDecision
// the number of ticket roots one proposal decision may inspect.
type ArbiterLimits struct {
	MaxKeys               int
	MaxReplicas           int
	WriteQuorum           int
	VoteBudgetPerDecision int
}

// Election is the visible result of one campaign or vote round.
type Election struct {
	Term        uint64
	CandidateID string
	Votes       int
	Role        string
	Won         bool
	Ballots     int
}

// Ballot is one arbitration vote or endorsement ticket root.
type Ballot struct {
	Term        uint64
	ReplicaID   string
	CandidateID string
}

// Proposal is one write proposed under a leader term.
type Proposal struct {
	ProposalID   string
	Key          string
	Value        int64
	Term         uint64
	Phase        string
	Endorsements int
	Epoch        uint64
}

// ArbiterValue is one applied key value together with the term and per-key
// epoch that produced it.
type ArbiterValue struct {
	Key   string
	Value int64
	Term  uint64
	Epoch uint64
}

// ArbiterStats counts the activity of one arbiter.
type ArbiterStats struct {
	Campaigns      int
	Elections      int
	Proposals      int
	Applied        int
	Discarded      int
	Endorsements   int
	DuplicateVotes int
	QuorumShort    int
	Fenced         int
	Keys           int
	Replicas       int
	Rejected       int
	Compares       int64
}

type termLedger struct {
	term            uint64
	ballots         []Ballot
	voterIndex      map[string]int
	candidateCounts map[string]int
	winner          string
	fenced          bool
}

type proposalRecord struct {
	proposal Proposal
	ballots  []Ballot
}

// WriteArbiter keeps election terms, ticket roots, proposals and settled key
// values in one locked ledger.
type WriteArbiter struct {
	limits     ArbiterLimits
	mu         sync.Mutex
	seq        uint64
	epoch      uint64
	termHigh   uint64
	leaderTerm uint64
	leaderID   string

	roles     map[string]string
	canonical map[string]string
	terms     map[uint64]*termLedger
	proposals map[string]proposalRecord
	keys      map[string]ArbiterValue
	keyRefs   map[string]int
	stats     ArbiterStats
}

// NewWriteArbiter builds an empty arbiter with one follower slot per
// configured replica.
func NewWriteArbiter(limits ArbiterLimits) *WriteArbiter {
	keyHint := limits.MaxKeys
	if keyHint < 1 {
		keyHint = 1
	}
	a := &WriteArbiter{
		limits:    limits,
		seq:       1,
		epoch:     1,
		roles:     make(map[string]string),
		canonical: make(map[string]string),
		terms:     make(map[uint64]*termLedger),
		proposals: make(map[string]proposalRecord, keyHint),
		keys:      make(map[string]ArbiterValue, keyHint),
		keyRefs:   make(map[string]int, keyHint),
	}
	for i := 0; i < limits.MaxReplicas; i++ {
		name := arbiterReplicaName(i)
		a.roles[name] = RoleFollower
		a.canonical[name] = name
	}
	a.stats.Replicas = len(a.roles)
	return a
}

// ApplyLimits replaces the bounds of the arbiter after validating them.
func (a *WriteArbiter) ApplyLimits(limits ArbiterLimits) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !validArbiterLimits(limits) {
		a.stats.Rejected++
		return fmt.Errorf("%w: positive key and replica limits, a valid write quorum and a vote budget at least the quorum are required", ErrInvalidLimit)
	}
	a.limits = limits
	for i := 0; i < limits.MaxReplicas; i++ {
		name := arbiterReplicaName(i)
		if _, exists := a.roles[name]; !exists {
			a.roles[name] = RoleFollower
			a.canonical[name] = name
		}
	}
	a.stats.Replicas = len(a.roles)
	return nil
}

// Limits returns the bounds the arbiter is using.
func (a *WriteArbiter) Limits() ArbiterLimits {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.limits
}

// Epoch reports the next global applied-write sequence.
func (a *WriteArbiter) Epoch() uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.epoch
}

// TrackedKeys reports how many distinct keys currently have a live proposal.
func (a *WriteArbiter) TrackedKeys() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.keyRefs)
}

// ReplicaCount reports how many replicas belong to the arbiter.
func (a *WriteArbiter) ReplicaCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.roles)
}

// ProposalCount reports how many proposals the arbiter opened.
func (a *WriteArbiter) ProposalCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.proposals)
}

// Stats reports counters of the arbiter.
func (a *WriteArbiter) Stats() ArbiterStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats
}

// arbiterReplicaName formats the identifier of one replica slot.
func arbiterReplicaName(i int) string {
	return "replica-" + strconv.Itoa(i)
}

// validArbiterLimits reports whether the bounds are usable.
func validArbiterLimits(limits ArbiterLimits) bool {
	return limits.MaxKeys > 0 &&
		limits.MaxReplicas > 0 &&
		limits.WriteQuorum > 0 &&
		limits.WriteQuorum <= limits.MaxReplicas &&
		limits.VoteBudgetPerDecision >= limits.WriteQuorum
}

func validReplicaRole(role string) bool {
	switch role {
	case RoleFollower, RoleCandidate, RoleLeader, RoleFenced:
		return true
	default:
		return false
	}
}

func (a *WriteArbiter) canonicalReplicaIDLocked(id string) string {
	if id == "" {
		return ""
	}
	if canonical, ok := a.canonical[id]; ok {
		return canonical
	}
	if _, ok := a.roles[id]; ok {
		a.canonical[id] = id
		return id
	}
	return ""
}

// electionQuorumLocked returns the conservative majority used by this ledger.
// For an odd replica set it avoids a one-vote ambiguity by requiring one more
// ballot; for an even set it is the ordinary strict majority.
func (a *WriteArbiter) electionQuorumLocked() int {
	replicaCount := len(a.roles)
	if replicaCount <= 0 {
		return 1
	}
	return (replicaCount+1)/2 + 1
}

func (a *WriteArbiter) termLedgerLocked(term uint64) *termLedger {
	t := a.terms[term]
	if t == nil {
		t = &termLedger{
			term:            term,
			voterIndex:      make(map[string]int),
			candidateCounts: make(map[string]int),
		}
		a.terms[term] = t
	}
	return t
}

func (a *WriteArbiter) electionViewLocked(t *termLedger, candidateID string) Election {
	if t == nil {
		return Election{}
	}
	role := a.roles[candidateID]
	won := t.winner == candidateID
	if won && a.leaderTerm == t.term && !t.fenced && a.roles[t.winner] != RoleFenced {
		role = RoleLeader
	}
	return Election{
		Term:        t.term,
		CandidateID: candidateID,
		Votes:       t.candidateCounts[candidateID],
		Role:        role,
		Won:         won,
		Ballots:     len(t.ballots),
	}
}

func (a *WriteArbiter) reconcileElectionLocked(t *termLedger) {
	if t == nil || t.winner != "" {
		return
	}
	required := a.electionQuorumLocked()
	for candidateID, votes := range t.candidateCounts {
		if votes < required {
			continue
		}
		t.winner = candidateID
		if a.roles[candidateID] != RoleFenced {
			a.roles[candidateID] = RoleLeader
		}
		if t.term >= a.leaderTerm {
			a.leaderTerm = t.term
			a.leaderID = candidateID
		}
		a.stats.Elections++
		return
	}
}

func (a *WriteArbiter) activeLeaderForTermLocked(term uint64) (*termLedger, string, bool) {
	if a.leaderTerm != term {
		return nil, "", false
	}
	t := a.terms[term]
	if t == nil || t.winner == "" || t.fenced {
		return nil, "", false
	}
	leaderID := t.winner
	if a.roles[leaderID] == RoleFenced {
		return t, leaderID, false
	}
	return t, leaderID, true
}

func (a *WriteArbiter) termRejectionLocked(term uint64) error {
	t := a.terms[term]
	if t != nil && (t.fenced || (t.winner != "" && a.roles[t.winner] == RoleFenced)) {
		return fmt.Errorf("%w: leader term %d is fenced", ErrLeaderFenced, term)
	}
	if term == 0 || term < a.termHigh || a.leaderTerm != term {
		return fmt.Errorf("%w: term %d is not the current winning term", ErrTermStale, term)
	}
	return fmt.Errorf("%w: term %d has not elected a leader", ErrNoLeader, term)
}
