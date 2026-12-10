package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the joint configuration vote ledger.
var (
	ErrConfig           = errors.New("invalid consensus config")
	ErrArgument         = errors.New("invalid consensus argument")
	ErrVoterExists      = errors.New("voter already registered")
	ErrVoterNotFound    = errors.New("unknown voter")
	ErrVoterLimit       = errors.New("voter budget exhausted")
	ErrConfigVersion    = errors.New("config version must move forward")
	ErrConfigLimit      = errors.New("config budget exhausted")
	ErrNoConfig         = errors.New("no configuration declared")
	ErrJointOpen        = errors.New("joint configuration already open")
	ErrNotMember        = errors.New("voter is not part of the configuration")
	ErrNotLeader        = errors.New("voter is not the leader of that configuration")
	ErrStaleConfig      = errors.New("stale configuration version")
	ErrProposalExists   = errors.New("proposal already opened")
	ErrProposalNotFound = errors.New("unknown proposal")
	ErrProposalLimit    = errors.New("proposal budget exhausted")
	ErrDuplicateVote    = errors.New("voter already voted on that proposal")
	ErrNoQuorum         = errors.New("proposal has no quorum")
	ErrAlreadyCommitted = errors.New("proposal already committed")
	ErrSnapshot         = errors.New("malformed consensus snapshot")
	ErrInvariant        = errors.New("consensus ledger invariant violated")
)

// Config bounds one joint configuration vote ledger.
type Config struct {
	MaxVoters    int // voters that may be registered at once
	MaxConfigs   int // configuration versions the ledger may hold
	MaxProposals int // proposals that may stay open at once
	MaxScan      int // entries one operation may inspect
}

// VoterView reports one registered voter.
type VoterView struct {
	Voter    string
	Votes    int
	Revision uint64
}

// ConfigView reports one declared configuration version. A joint version
// carries both the outgoing and the incoming member set.
type ConfigView struct {
	Version    uint64
	Leader     string
	Members    []string
	OldMembers []string
	NewMembers []string
	Joint      bool
	Revision   uint64
}

// ProposalView reports one proposal and its tally.
type ProposalView struct {
	Identifier string
	Leader     string
	Version    uint64
	Votes      int
	OldVotes   int
	NewVotes   int
	Committed  bool
	Revision   uint64
}

// VoteReceipt is the outcome of one accepted vote.
type VoteReceipt struct {
	Proposal string
	Voter    string
	Version  uint64
	Votes    int
	OldVotes int
	NewVotes int
	Scanned  int
	Revision uint64
}

// CommitReceipt is the outcome of one accepted commit.
type CommitReceipt struct {
	Proposal  string
	Version   uint64
	Votes     int
	OldVotes  int
	NewVotes  int
	Committed bool
	Scanned   int
	Revision  uint64
}

// Summary reports the shape of the vote ledger.
type Summary struct {
	Voters    int
	Configs   int
	Open      int
	Committed int
	Joint     bool
	Revision  uint64
}

// Stats counts the activity of one vote ledger.
type Stats struct {
	Registered int64
	Configs    int64
	Proposals  int64
	Votes      int64
	Commits    int64
	Rejected   int64
	Restores   int64
	Voters     int
	Open       int
	Committed  int
	Revision   uint64
}

// configRow is one declared configuration version.
type configRow struct {
	version  uint64
	leader   string
	oldSet   map[string]struct{}
	newSet   map[string]struct{}
	joint    bool
	revision uint64
}

// proposalRow is one opened proposal with its per-set tally.
type proposalRow struct {
	identifier string
	leader     string
	version    uint64
	oldVotes   map[string]struct{}
	newVotes   map[string]struct{}
	committed  bool
	revision   uint64
}

// JointConfigVoteLedger arbitrates the configuration index and the proposal
// ledger. The configuration index keeps the declared versions with their old
// and new member sets and the leader of each version; the proposal ledger keeps
// the open and committed proposals with their per-set vote tallies. Both
// subsystems share one voter budget, one configuration budget, one proposal
// budget, one revision and one set of counters.
type JointConfigVoteLedger struct {
	cfg Config

	mu          sync.Mutex
	revision    uint64
	voters      map[string]*VoterView
	configs     map[uint64]*configRow
	current     uint64
	configCount int
	proposals   map[string]*proposalRow
	stats       Stats
	lastPropose ProposalView
	lastVote    VoteReceipt
	lastCommit  CommitReceipt
}

// NewJointConfigVoteLedger builds an empty vote ledger with the given bounds.
// The ledger starts at revision zero with no configuration declared.
func NewJointConfigVoteLedger(cfg Config) *JointConfigVoteLedger {
	return &JointConfigVoteLedger{
		cfg:       cfg,
		voters:    make(map[string]*VoterView),
		configs:   make(map[uint64]*configRow),
		proposals: make(map[string]*proposalRow),
	}
}

// Config returns the bounds the ledger was built with.
func (l *JointConfigVoteLedger) Config() Config {
	return l.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive. A bound may be tightened below the current usage; existing voters,
// configurations and proposals are kept.
func (l *JointConfigVoteLedger) Configure(cfg Config) error {
	return errNotImplemented
}

// Revision reports the current revision.
func (l *JointConfigVoteLedger) Revision() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return 0
}

// RegisterVoter registers one voter.
func (l *JointConfigVoteLedger) RegisterVoter(voter string) (VoterView, error) {
	return VoterView{}, errNotImplemented
}

// Voter reports one registered voter.
func (l *JointConfigVoteLedger) Voter(voter string) (VoterView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return VoterView{}, false
}

// Voters lists every registered voter in ascending order.
func (l *JointConfigVoteLedger) Voters() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return nil
}

// VoterCount reports how many voters are registered.
func (l *JointConfigVoteLedger) VoterCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return 0
}

// DeclareConfig declares one non-joint configuration version. The version must
// move strictly forward, every member must already be registered, and the
// leader must be one of those members.
func (l *JointConfigVoteLedger) DeclareConfig(version uint64, leader string, voters []string) (ConfigView, error) {
	return ConfigView{}, errNotImplemented
}

// BeginJointConfig declares one joint configuration version. The old member set
// is the current member set, the new member set is given, and the leader must
// belong to one of the two sets. A joint configuration requires a majority in
// both sets before a proposal can commit.
func (l *JointConfigVoteLedger) BeginJointConfig(version uint64, leader string, newVoters []string) (ConfigView, error) {
	return ConfigView{}, errNotImplemented
}

// CompleteJointConfig collapses the current joint configuration onto its new
// member set. The version does not change.
func (l *JointConfigVoteLedger) CompleteJointConfig() (ConfigView, error) {
	return ConfigView{}, errNotImplemented
}

// ConfigVersion reports the current configuration version.
func (l *JointConfigVoteLedger) ConfigVersion() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return 0
}

// CurrentConfig reports the current configuration version.
func (l *JointConfigVoteLedger) CurrentConfig() (ConfigView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return ConfigView{}, false
}

// ConfigAt reports one declared configuration version.
func (l *JointConfigVoteLedger) ConfigAt(version uint64) (ConfigView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return ConfigView{}, false
}

// Joint reports whether the current configuration is joint.
func (l *JointConfigVoteLedger) Joint() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return false
}

// Members lists the current member set in ascending order. A joint
// configuration covers both the outgoing and the incoming members.
func (l *JointConfigVoteLedger) Members() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return nil
}

// OldMembers lists the outgoing member set of the current configuration in
// ascending order.
func (l *JointConfigVoteLedger) OldMembers() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return nil
}

// NewMembers lists the incoming member set of the current configuration in
// ascending order.
func (l *JointConfigVoteLedger) NewMembers() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return nil
}

// Leader reports the leader of the current configuration.
func (l *JointConfigVoteLedger) Leader() (string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return "", false
}

// Propose opens one proposal under the current configuration version. The
// leader must be the leader of exactly that version.
func (l *JointConfigVoteLedger) Propose(identifier, leader string, version uint64) (ProposalView, error) {
	return ProposalView{}, errNotImplemented
}

// CastVote records one vote on an open proposal. The voter must belong to the
// old or the new member set of the proposal's configuration version and may
// vote at most once.
func (l *JointConfigVoteLedger) CastVote(identifier, voter string) (VoteReceipt, error) {
	return VoteReceipt{}, errNotImplemented
}

// CommitProposal commits one open proposal once it holds a majority in the old
// member set and in the new member set. The given version must still be the
// current configuration version.
func (l *JointConfigVoteLedger) CommitProposal(identifier string, version uint64) (CommitReceipt, error) {
	return CommitReceipt{}, errNotImplemented
}

// Proposal reports one proposal.
func (l *JointConfigVoteLedger) Proposal(identifier string) (ProposalView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return ProposalView{}, false
}

// Proposals lists every proposal in ascending identifier order.
func (l *JointConfigVoteLedger) Proposals() []ProposalView {
	l.mu.Lock()
	defer l.mu.Unlock()
	return nil
}

// ProposalCount reports how many proposals are open.
func (l *JointConfigVoteLedger) ProposalCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return 0
}

// Snapshot exports the ledger as opaque bytes.
func (l *JointConfigVoteLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger with one exported earlier. The bounds,
// revision, voter table, every declared configuration version with its old and
// new member sets, the proposals with their tallies and the counters of the
// snapshot are restored together; a malformed payload is rejected atomically.
func (l *JointConfigVoteLedger) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the ledger.
func (l *JointConfigVoteLedger) Validate() error {
	return errNotImplemented
}

// Summary reports the shape of the ledger.
func (l *JointConfigVoteLedger) Summary() Summary {
	l.mu.Lock()
	defer l.mu.Unlock()
	return Summary{}
}

// Stats reports the counters of the ledger.
func (l *JointConfigVoteLedger) Stats() Stats {
	l.mu.Lock()
	defer l.mu.Unlock()
	return Stats{}
}

// LastProposal reports the most recent opened proposal.
func (l *JointConfigVoteLedger) LastProposal() ProposalView {
	l.mu.Lock()
	defer l.mu.Unlock()
	return ProposalView{}
}

// LastVote reports the most recent accepted vote.
func (l *JointConfigVoteLedger) LastVote() VoteReceipt {
	l.mu.Lock()
	defer l.mu.Unlock()
	return VoteReceipt{}
}

// LastCommit reports the most recent accepted commit.
func (l *JointConfigVoteLedger) LastCommit() CommitReceipt {
	l.mu.Lock()
	defer l.mu.Unlock()
	return CommitReceipt{}
}
