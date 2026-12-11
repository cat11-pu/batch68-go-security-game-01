package task

import (
	"errors"
	"strconv"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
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
// keys with a proposal, MaxReplicas the replica set, WriteQuorum the number of
// endorsements needed to apply a write, and VoteBudgetPerDecision the number
// of ballot records one decision may inspect.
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

// Ballot is one arbitration vote recorded for a term.
type Ballot struct {
	Term        uint64
	ReplicaID   string
	CandidateID string
}

// Proposal is one write proposed under the current leader term.
type Proposal struct {
	ProposalID   string
	Key          string
	Value        int64
	Term         uint64
	Phase        string
	Endorsements int
	Epoch        uint64
}

// ArbiterValue is one applied key value together with the term and epoch that
// produced it.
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

// WriteArbiter is a middleware-side quorum replica writer. It elects one
// leader per term, collects arbitration votes for write proposals and applies
// a write only when enough replicas endorsed it under the current term.
type WriteArbiter struct {
	limits    ArbiterLimits
	mu        sync.Mutex
	seq       uint64
	roles     map[string]string
	votes     map[string]map[uint64]Ballot
	proposals map[string]*Proposal
	keys      map[string]*ArbiterValue
	stats     ArbiterStats
}

// NewWriteArbiter builds an empty arbiter with one follower slot per
// configured replica.
func NewWriteArbiter(limits ArbiterLimits) *WriteArbiter {
	a := &WriteArbiter{
		limits:    limits,
		seq:       1,
		roles:     make(map[string]string),
		votes:     make(map[string]map[uint64]Ballot),
		proposals: make(map[string]*Proposal),
		keys:      make(map[string]*ArbiterValue),
	}
	for i := 0; i < limits.MaxReplicas; i++ {
		a.roles[arbiterReplicaName(i)] = RoleFollower
	}
	return a
}

// ApplyLimits replaces the bounds of the arbiter after validating them.
func (a *WriteArbiter) ApplyLimits(limits ArbiterLimits) error {
	return errNotImplemented
}

// Limits returns the bounds the arbiter was built with.
func (a *WriteArbiter) Limits() ArbiterLimits {
	return ArbiterLimits{}
}

// Epoch reports the next applied-write epoch.
func (a *WriteArbiter) Epoch() uint64 {
	return 0
}

// TrackedKeys reports how many keys have a proposal.
func (a *WriteArbiter) TrackedKeys() int {
	return 0
}

// ReplicaCount reports how many replicas belong to the arbiter.
func (a *WriteArbiter) ReplicaCount() int {
	return 0
}

// ProposalCount reports how many proposals the arbiter opened.
func (a *WriteArbiter) ProposalCount() int {
	return 0
}

// arbiterReplicaName formats the identifier of one replica slot.
func arbiterReplicaName(i int) string {
	return "replica-" + strconv.Itoa(i)
}

// validArbiterLimits reports whether the bounds are usable.
func validArbiterLimits(limits ArbiterLimits) bool {
	return limits.MaxKeys > 0 && limits.MaxReplicas > 0 &&
		limits.WriteQuorum > 0 && limits.WriteQuorum <= limits.MaxReplicas &&
		limits.VoteBudgetPerDecision >= limits.WriteQuorum &&
		limits.VoteBudgetPerDecision <= limits.MaxReplicas
}
