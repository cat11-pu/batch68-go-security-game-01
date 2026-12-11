package task

import (
	"encoding/json"
	"errors"
	"sort"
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

// ballotKey identifies the single ballot cast by one voter on one proposal.
type ballotKey struct {
	proposal string
	voter    string
}

// proposalRow is one opened proposal with its per-set tally.
type proposalRow struct {
	version    uint64
	revision   uint64
	oldVotes   uint32
	newVotes   uint32
	totalVotes uint32
	committed  bool
}

// JointConfigVoteLedger arbitrates the configuration index and the proposal
// ledger.
type JointConfigVoteLedger struct {
	cfg Config

	mu             sync.Mutex
	revision       uint64
	voters         map[string]*VoterView
	configs        map[uint64]*configRow
	current        uint64
	configCount    int
	proposals      map[string]*proposalRow
	ballots        map[ballotKey]byte
	openCount      int
	committedCount int
	stats          Stats
	lastPropose    ProposalView
	lastVote       VoteReceipt
	lastCommit     CommitReceipt
}

// NewJointConfigVoteLedger builds an empty vote ledger with the given bounds.
func NewJointConfigVoteLedger(cfg Config) *JointConfigVoteLedger {
	return &JointConfigVoteLedger{
		cfg:       cfg,
		voters:    make(map[string]*VoterView),
		configs:   make(map[uint64]*configRow),
		proposals: make(map[string]*proposalRow),
		ballots:   make(map[ballotKey]byte),
	}
}

func validConfig(cfg Config) bool {
	return cfg.MaxVoters > 0 && cfg.MaxConfigs > 0 && cfg.MaxProposals > 0 && cfg.MaxScan > 0
}

func (l *JointConfigVoteLedger) rejectLocked(err error) error {
	l.stats.Rejected++
	return err
}

func (l *JointConfigVoteLedger) advanceRevisionLocked() uint64 {
	l.revision++
	l.stats.Revision = l.revision
	return l.revision
}

func sortedStringSet(set map[string]struct{}) []string {
	result := make([]string, 0, len(set))
	for member := range set {
		result = append(result, member)
	}
	sort.Strings(result)
	return result
}

func unionStringSets(oldSet, newSet map[string]struct{}) []string {
	union := make(map[string]struct{}, len(oldSet)+len(newSet))
	for member := range oldSet {
		union[member] = struct{}{}
	}
	for member := range newSet {
		union[member] = struct{}{}
	}
	return sortedStringSet(union)
}

func cloneStringSet(set map[string]struct{}) map[string]struct{} {
	result := make(map[string]struct{}, len(set))
	for member := range set {
		result[member] = struct{}{}
	}
	return result
}

func sameStringSet(left, right map[string]struct{}) bool {
	if len(left) != len(right) {
		return false
	}
	for member := range left {
		if _, ok := right[member]; !ok {
			return false
		}
	}
	return true
}

func normalizeMemberList(members []string) (map[string]struct{}, error) {
	if len(members) == 0 {
		return nil, ErrArgument
	}
	result := make(map[string]struct{}, len(members))
	for _, member := range members {
		if member == "" {
			return nil, ErrArgument
		}
		if _, exists := result[member]; exists {
			return nil, ErrArgument
		}
		result[member] = struct{}{}
	}
	return result, nil
}

func configView(row *configRow) ConfigView {
	return ConfigView{
		Version:    row.version,
		Leader:     row.leader,
		Members:    unionStringSets(row.oldSet, row.newSet),
		OldMembers: sortedStringSet(row.oldSet),
		NewMembers: sortedStringSet(row.newSet),
		Joint:      row.joint,
		Revision:   row.revision,
	}
}

func (l *JointConfigVoteLedger) proposalView(identifier string, row *proposalRow) ProposalView {
	leader := ""
	if config, ok := l.configs[row.version]; ok {
		leader = config.leader
	}
	return ProposalView{
		Identifier: identifier,
		Leader:     leader,
		Version:    row.version,
		Votes:      int(row.totalVotes),
		OldVotes:   int(row.oldVotes),
		NewVotes:   int(row.newVotes),
		Committed:  row.committed,
		Revision:   row.revision,
	}
}

// Config returns the bounds the ledger was built with.
func (l *JointConfigVoteLedger) Config() Config {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

// Configure replaces the bounds used by later operations.
func (l *JointConfigVoteLedger) Configure(cfg Config) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !validConfig(cfg) {
		return l.rejectLocked(ErrConfig)
	}
	l.cfg = cfg
	return nil
}

// Revision reports the current revision.
func (l *JointConfigVoteLedger) Revision() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.revision
}

// RegisterVoter registers one voter.
func (l *JointConfigVoteLedger) RegisterVoter(voter string) (VoterView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if voter == "" {
		return VoterView{}, l.rejectLocked(ErrArgument)
	}
	if _, exists := l.voters[voter]; exists {
		return VoterView{}, l.rejectLocked(ErrVoterExists)
	}
	if len(l.voters) >= l.cfg.MaxVoters {
		return VoterView{}, l.rejectLocked(ErrVoterLimit)
	}

	revision := l.advanceRevisionLocked()
	view := VoterView{Voter: voter, Revision: revision}
	l.voters[voter] = &view
	l.stats.Registered++
	l.stats.Voters = len(l.voters)
	return view, nil
}

// Voter reports one registered voter.
func (l *JointConfigVoteLedger) Voter(voter string) (VoterView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	view, ok := l.voters[voter]
	if !ok {
		return VoterView{}, false
	}
	return *view, true
}

// Voters lists every registered voter in ascending order.
func (l *JointConfigVoteLedger) Voters() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	names := make(map[string]struct{}, len(l.voters))
	for name := range l.voters {
		names[name] = struct{}{}
	}
	return sortedStringSet(names)
}

// VoterCount reports how many voters are registered.
func (l *JointConfigVoteLedger) VoterCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.voters)
}

// DeclareConfig declares one non-joint configuration version.
func (l *JointConfigVoteLedger) DeclareConfig(version uint64, leader string, voters []string) (ConfigView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if leader == "" {
		return ConfigView{}, l.rejectLocked(ErrArgument)
	}
	memberSet, err := normalizeMemberList(voters)
	if err != nil {
		return ConfigView{}, l.rejectLocked(err)
	}
	if version <= l.current {
		return ConfigView{}, l.rejectLocked(ErrConfigVersion)
	}
	if l.configCount >= l.cfg.MaxConfigs {
		return ConfigView{}, l.rejectLocked(ErrConfigLimit)
	}
	for member := range memberSet {
		if _, ok := l.voters[member]; !ok {
			return ConfigView{}, l.rejectLocked(ErrVoterNotFound)
		}
	}
	if _, ok := memberSet[leader]; !ok {
		return ConfigView{}, l.rejectLocked(ErrNotMember)
	}

	revision := l.advanceRevisionLocked()
	row := &configRow{
		version:  version,
		leader:   leader,
		oldSet:   memberSet,
		newSet:   memberSet,
		joint:    false,
		revision: revision,
	}
	l.configs[version] = row
	l.current = version
	l.configCount++
	l.stats.Configs++
	return configView(row), nil
}

// BeginJointConfig declares one joint configuration version.
func (l *JointConfigVoteLedger) BeginJointConfig(version uint64, leader string, newVoters []string) (ConfigView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if leader == "" {
		return ConfigView{}, l.rejectLocked(ErrArgument)
	}
	newSet, err := normalizeMemberList(newVoters)
	if err != nil {
		return ConfigView{}, l.rejectLocked(err)
	}
	current, ok := l.configs[l.current]
	if !ok {
		return ConfigView{}, l.rejectLocked(ErrNoConfig)
	}
	if current.joint {
		return ConfigView{}, l.rejectLocked(ErrJointOpen)
	}
	if version <= l.current {
		return ConfigView{}, l.rejectLocked(ErrConfigVersion)
	}
	if l.configCount >= l.cfg.MaxConfigs {
		return ConfigView{}, l.rejectLocked(ErrConfigLimit)
	}
	for member := range newSet {
		if _, ok := l.voters[member]; !ok {
			return ConfigView{}, l.rejectLocked(ErrVoterNotFound)
		}
	}
	_, leaderInOld := current.oldSet[leader]
	_, leaderInNew := newSet[leader]
	if !leaderInOld && !leaderInNew {
		return ConfigView{}, l.rejectLocked(ErrNotMember)
	}

	revision := l.advanceRevisionLocked()
	row := &configRow{
		version:  version,
		leader:   leader,
		oldSet:   cloneStringSet(current.oldSet),
		newSet:   newSet,
		joint:    true,
		revision: revision,
	}
	l.configs[version] = row
	l.current = version
	l.configCount++
	l.stats.Configs++
	return configView(row), nil
}

// CompleteJointConfig collapses the current joint configuration onto its new
// member set. The version does not change.
func (l *JointConfigVoteLedger) CompleteJointConfig() (ConfigView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	current, ok := l.configs[l.current]
	if !ok {
		return ConfigView{}, l.rejectLocked(ErrNoConfig)
	}
	if !current.joint {
		return ConfigView{}, l.rejectLocked(ErrConfig)
	}

	collapsed := cloneStringSet(current.newSet)
	current.oldSet = collapsed
	current.newSet = collapsed
	current.joint = false
	current.revision = l.advanceRevisionLocked()
	return configView(current), nil
}

// ConfigVersion reports the current configuration version.
func (l *JointConfigVoteLedger) ConfigVersion() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.current
}

// CurrentConfig reports the current configuration version.
func (l *JointConfigVoteLedger) CurrentConfig() (ConfigView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.configs[l.current]
	if !ok {
		return ConfigView{}, false
	}
	return configView(row), true
}

// ConfigAt reports one declared configuration version.
func (l *JointConfigVoteLedger) ConfigAt(version uint64) (ConfigView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.configs[version]
	if !ok {
		return ConfigView{}, false
	}
	return configView(row), true
}

// Joint reports whether the current configuration is joint.
func (l *JointConfigVoteLedger) Joint() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.configs[l.current]
	return ok && row.joint
}

// Members lists the current member set in ascending order.
func (l *JointConfigVoteLedger) Members() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.configs[l.current]
	if !ok {
		return []string{}
	}
	return unionStringSets(row.oldSet, row.newSet)
}

// OldMembers lists the outgoing member set of the current configuration.
func (l *JointConfigVoteLedger) OldMembers() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.configs[l.current]
	if !ok {
		return []string{}
	}
	return sortedStringSet(row.oldSet)
}

// NewMembers lists the incoming member set of the current configuration.
func (l *JointConfigVoteLedger) NewMembers() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.configs[l.current]
	if !ok {
		return []string{}
	}
	return sortedStringSet(row.newSet)
}

// Leader reports the leader of the current configuration.
func (l *JointConfigVoteLedger) Leader() (string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.configs[l.current]
	if !ok {
		return "", false
	}
	return row.leader, true
}

// Propose opens one proposal under the current configuration version.
func (l *JointConfigVoteLedger) Propose(identifier, leader string, version uint64) (ProposalView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if identifier == "" {
		return ProposalView{}, l.rejectLocked(ErrArgument)
	}
	current, ok := l.configs[l.current]
	if !ok {
		return ProposalView{}, l.rejectLocked(ErrNoConfig)
	}
	if version != l.current {
		return ProposalView{}, l.rejectLocked(ErrStaleConfig)
	}
	if leader != current.leader {
		return ProposalView{}, l.rejectLocked(ErrNotLeader)
	}
	if _, exists := l.proposals[identifier]; exists {
		return ProposalView{}, l.rejectLocked(ErrProposalExists)
	}
	if l.openCount >= l.cfg.MaxProposals {
		return ProposalView{}, l.rejectLocked(ErrProposalLimit)
	}

	revision := l.advanceRevisionLocked()
	row := &proposalRow{version: version, revision: revision}
	l.proposals[identifier] = row
	l.openCount++
	l.stats.Proposals++
	l.stats.Open = l.openCount

	view := l.proposalView(identifier, row)
	l.lastPropose = view
	return view, nil
}

// CastVote records one vote on an open proposal.
func (l *JointConfigVoteLedger) CastVote(identifier, voter string) (VoteReceipt, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if identifier == "" || voter == "" {
		return VoteReceipt{}, l.rejectLocked(ErrArgument)
	}

	scanned := 0
	proposal, ok := l.proposals[identifier]
	scanned++
	if !ok {
		return VoteReceipt{}, l.rejectLocked(ErrProposalNotFound)
	}
	if proposal.committed {
		return VoteReceipt{}, l.rejectLocked(ErrAlreadyCommitted)
	}

	voterView, ok := l.voters[voter]
	scanned++
	if !ok {
		return VoteReceipt{}, l.rejectLocked(ErrVoterNotFound)
	}
	ballotKey := ballotKey{proposal: identifier, voter: voter}
	if _, exists := l.ballots[ballotKey]; exists {
		scanned++
		return VoteReceipt{}, l.rejectLocked(ErrDuplicateVote)
	}

	config, ok := l.configs[proposal.version]
	scanned++
	if !ok {
		return VoteReceipt{}, l.rejectLocked(ErrInvariant)
	}
	_, inOldSet := config.oldSet[voter]
	scanned++
	_, inNewSet := config.newSet[voter]
	scanned++
	if !inOldSet && !inNewSet {
		return VoteReceipt{}, l.rejectLocked(ErrNotMember)
	}

	flags := byte(0)
	if inOldSet {
		flags |= 1
		proposal.oldVotes++
	}
	if inNewSet {
		flags |= 2
		proposal.newVotes++
	}
	l.ballots[ballotKey] = flags
	proposal.totalVotes++
	voterView.Votes++
	l.stats.Votes++

	revision := l.advanceRevisionLocked()
	proposal.revision = revision
	receipt := VoteReceipt{
		Proposal: identifier,
		Voter:    voter,
		Version:  proposal.version,
		Votes:    int(proposal.totalVotes),
		OldVotes: int(proposal.oldVotes),
		NewVotes: int(proposal.newVotes),
		Scanned:  scanned,
		Revision: revision,
	}
	l.lastVote = receipt
	return receipt, nil
}

// CommitProposal commits one open proposal once both member sets have quorum.
func (l *JointConfigVoteLedger) CommitProposal(identifier string, version uint64) (CommitReceipt, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if identifier == "" {
		return CommitReceipt{}, l.rejectLocked(ErrArgument)
	}

	scanned := 0
	proposal, ok := l.proposals[identifier]
	scanned++
	if !ok {
		return CommitReceipt{}, l.rejectLocked(ErrProposalNotFound)
	}
	if version != l.current || proposal.version != version {
		return CommitReceipt{}, l.rejectLocked(ErrStaleConfig)
	}

	config, ok := l.configs[version]
	scanned++
	if !ok {
		return CommitReceipt{}, l.rejectLocked(ErrInvariant)
	}
	if proposal.committed {
		return CommitReceipt{}, l.rejectLocked(ErrAlreadyCommitted)
	}

	oldQuorum := uint32(len(config.oldSet)/2 + 1)
	newQuorum := uint32(len(config.newSet)/2 + 1)
	if proposal.oldVotes < oldQuorum || proposal.newVotes < newQuorum {
		return CommitReceipt{}, l.rejectLocked(ErrNoQuorum)
	}

	proposal.committed = true
	l.openCount--
	l.committedCount++
	l.stats.Commits++
	l.stats.Open = l.openCount
	l.stats.Committed = l.committedCount

	revision := l.advanceRevisionLocked()
	proposal.revision = revision
	receipt := CommitReceipt{
		Proposal:  identifier,
		Version:   version,
		Votes:     int(proposal.totalVotes),
		OldVotes:  int(proposal.oldVotes),
		NewVotes:  int(proposal.newVotes),
		Committed: true,
		Scanned:   scanned,
		Revision:  revision,
	}
	l.lastCommit = receipt
	return receipt, nil
}

// Proposal reports one proposal.
func (l *JointConfigVoteLedger) Proposal(identifier string) (ProposalView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.proposals[identifier]
	if !ok {
		return ProposalView{}, false
	}
	return l.proposalView(identifier, row), true
}

// Proposals lists every proposal in ascending identifier order.
func (l *JointConfigVoteLedger) Proposals() []ProposalView {
	l.mu.Lock()
	defer l.mu.Unlock()
	identifiers := make([]string, 0, len(l.proposals))
	for identifier := range l.proposals {
		identifiers = append(identifiers, identifier)
	}
	sort.Strings(identifiers)

	result := make([]ProposalView, 0, len(identifiers))
	for _, identifier := range identifiers {
		result = append(result, l.proposalView(identifier, l.proposals[identifier]))
	}
	return result
}

// ProposalCount reports how many proposals are open.
func (l *JointConfigVoteLedger) ProposalCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.openCount
}

// Summary reports the shape of the vote ledger.
func (l *JointConfigVoteLedger) Summary() Summary {
	l.mu.Lock()
	defer l.mu.Unlock()
	joint := false
	if current, ok := l.configs[l.current]; ok {
		joint = current.joint
	}
	return Summary{
		Voters:    len(l.voters),
		Configs:   l.configCount,
		Open:      l.openCount,
		Committed: l.committedCount,
		Joint:     joint,
		Revision:  l.revision,
	}
}

// Stats reports the counters of the ledger.
func (l *JointConfigVoteLedger) Stats() Stats {
	l.mu.Lock()
	defer l.mu.Unlock()
	stats := l.stats
	stats.Revision = l.revision
	return stats
}

// LastProposal reports the most recent opened proposal.
func (l *JointConfigVoteLedger) LastProposal() ProposalView {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastPropose
}

// LastVote reports the most recent accepted vote.
func (l *JointConfigVoteLedger) LastVote() VoteReceipt {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastVote
}

// LastCommit reports the most recent accepted commit.
func (l *JointConfigVoteLedger) LastCommit() CommitReceipt {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastCommit
}

const snapshotMagic = "gsb-batch68-go-infra-joint-consensus-config-v1"
const snapshotFormat = 1

type configSnapshot struct {
	Version    uint64   `json:"version"`
	Leader     string   `json:"leader"`
	Joint      bool     `json:"joint"`
	Revision   uint64   `json:"revision"`
	OldMembers []string `json:"old_members"`
	NewMembers []string `json:"new_members"`
}

type proposalSnapshot struct {
	Identifier string `json:"identifier"`
	Version    uint64 `json:"version"`
	Revision   uint64 `json:"revision"`
	OldVotes   int    `json:"old_votes"`
	NewVotes   int    `json:"new_votes"`
	TotalVotes int    `json:"total_votes"`
	Committed  bool   `json:"committed"`
}

type ballotSnapshot struct {
	Proposal string `json:"proposal"`
	Voter    string `json:"voter"`
	Flags    uint8  `json:"flags"`
}

type snapshotPayload struct {
	Magic          string             `json:"magic"`
	Format         int                `json:"format"`
	Config         Config             `json:"config"`
	Revision       uint64             `json:"revision"`
	Current        uint64             `json:"current"`
	ConfigCount    int                `json:"config_count"`
	OpenCount      int                `json:"open_count"`
	CommittedCount int                `json:"committed_count"`
	Stats          Stats              `json:"stats"`
	Voters         []VoterView        `json:"voters"`
	Configs        []configSnapshot   `json:"configs"`
	Proposals      []proposalSnapshot `json:"proposals"`
	Ballots        []ballotSnapshot   `json:"ballots"`
	LastProposal   ProposalView       `json:"last_proposal"`
	LastVote       VoteReceipt        `json:"last_vote"`
	LastCommit     CommitReceipt      `json:"last_commit"`
}

// Snapshot exports the ledger as opaque bytes.
func (l *JointConfigVoteLedger) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	payload := snapshotPayload{
		Magic:          snapshotMagic,
		Format:         snapshotFormat,
		Config:         l.cfg,
		Revision:       l.revision,
		Current:        l.current,
		ConfigCount:    l.configCount,
		OpenCount:      l.openCount,
		CommittedCount: l.committedCount,
		Stats:          l.stats,
		Voters:         make([]VoterView, 0, len(l.voters)),
		Configs:        make([]configSnapshot, 0, len(l.configs)),
		Proposals:      make([]proposalSnapshot, 0, len(l.proposals)),
		Ballots:        make([]ballotSnapshot, 0, len(l.ballots)),
		LastProposal:   l.lastPropose,
		LastVote:       l.lastVote,
		LastCommit:     l.lastCommit,
	}

	for _, voter := range l.voters {
		payload.Voters = append(payload.Voters, *voter)
	}
	sort.Slice(payload.Voters, func(i, j int) bool {
		return payload.Voters[i].Voter < payload.Voters[j].Voter
	})

	versions := make([]uint64, 0, len(l.configs))
	for version := range l.configs {
		versions = append(versions, version)
	}
	sort.Slice(versions, func(i, j int) bool { return versions[i] < versions[j] })
	for _, version := range versions {
		row := l.configs[version]
		payload.Configs = append(payload.Configs, configSnapshot{
			Version:    row.version,
			Leader:     row.leader,
			Joint:      row.joint,
			Revision:   row.revision,
			OldMembers: sortedStringSet(row.oldSet),
			NewMembers: sortedStringSet(row.newSet),
		})
	}

	identifiers := make([]string, 0, len(l.proposals))
	for identifier := range l.proposals {
		identifiers = append(identifiers, identifier)
	}
	sort.Strings(identifiers)
	for _, identifier := range identifiers {
		row := l.proposals[identifier]
		item := proposalSnapshot{
			Identifier: identifier,
			Version:    row.version,
			Revision:   row.revision,
			OldVotes:   int(row.oldVotes),
			NewVotes:   int(row.newVotes),
			TotalVotes: int(row.totalVotes),
			Committed:  row.committed,
		}
		payload.Proposals = append(payload.Proposals, item)
	}

	ballotKeys := make([]ballotKey, 0, len(l.ballots))
	for key := range l.ballots {
		ballotKeys = append(ballotKeys, key)
	}
	sort.Slice(ballotKeys, func(i, j int) bool {
		if ballotKeys[i].proposal != ballotKeys[j].proposal {
			return ballotKeys[i].proposal < ballotKeys[j].proposal
		}
		return ballotKeys[i].voter < ballotKeys[j].voter
	})
	for _, key := range ballotKeys {
		payload.Ballots = append(payload.Ballots, ballotSnapshot{
			Proposal: key.proposal,
			Voter:    key.voter,
			Flags:    l.ballots[key],
		})
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

func snapshotStringSet(items []string) (map[string]struct{}, error) {
	if len(items) == 0 {
		return nil, ErrSnapshot
	}
	result := make(map[string]struct{}, len(items))
	for _, item := range items {
		if item == "" {
			return nil, ErrSnapshot
		}
		if _, exists := result[item]; exists {
			return nil, ErrSnapshot
		}
		result[item] = struct{}{}
	}
	return result, nil
}

func validateLedgerState(
	cfg Config,
	revision uint64,
	voters map[string]*VoterView,
	configs map[uint64]*configRow,
	current uint64,
	configCount int,
	proposals map[string]*proposalRow,
	openCount int,
	committedCount int,
	ballots map[ballotKey]byte,
) error {
	if !validConfig(cfg) || configCount != len(configs) {
		return ErrInvariant
	}
	if current != 0 {
		currentRow, ok := configs[current]
		if !ok || currentRow.version != current {
			return ErrInvariant
		}
		var highest uint64
		for version := range configs {
			if version > highest {
				highest = version
			}
		}
		if current != highest {
			return ErrInvariant
		}
	} else if len(configs) != 0 {
		return ErrInvariant
	}

	for version, row := range configs {
		if row == nil || row.version != version || row.leader == "" ||
			len(row.oldSet) == 0 || len(row.newSet) == 0 || row.revision > revision {
			return ErrInvariant
		}
		if _, ok := row.oldSet[row.leader]; !ok {
			if _, ok := row.newSet[row.leader]; !ok {
				return ErrInvariant
			}
		}
		if !row.joint && !sameStringSet(row.oldSet, row.newSet) {
			return ErrInvariant
		}
		for member := range row.oldSet {
			if member == "" || voters[member] == nil {
				return ErrInvariant
			}
		}
		for member := range row.newSet {
			if member == "" || voters[member] == nil {
				return ErrInvariant
			}
		}
	}

	oldTallies := make(map[string]int, len(proposals))
	newTallies := make(map[string]int, len(proposals))
	totalTallies := make(map[string]int, len(proposals))
	ballotCounts := make(map[string]int, len(voters))
	for key, flags := range ballots {
		if _, ok := proposals[key.proposal]; !ok || key.voter == "" || voters[key.voter] == nil ||
			flags == 0 || flags > 3 {
			return ErrInvariant
		}
		if flags&1 != 0 {
			oldTallies[key.proposal]++
		}
		if flags&2 != 0 {
			newTallies[key.proposal]++
		}
		totalTallies[key.proposal]++
		ballotCounts[key.voter]++
	}

	open := 0
	committed := 0
	for identifier, row := range proposals {
		if row == nil || identifier == "" || row.version == 0 || row.revision > revision {
			return ErrInvariant
		}
		if _, ok := configs[row.version]; !ok {
			return ErrInvariant
		}
		if int(row.oldVotes) != oldTallies[identifier] ||
			int(row.newVotes) != newTallies[identifier] ||
			int(row.totalVotes) != totalTallies[identifier] {
			return ErrInvariant
		}
		if row.committed {
			committed++
		} else {
			open++
		}
	}
	if open != openCount || committed != committedCount {
		return ErrInvariant
	}

	for name, view := range voters {
		if view == nil || view.Voter != name || view.Revision == 0 || view.Revision > revision {
			return ErrInvariant
		}
		if view.Votes != ballotCounts[name] {
			return ErrInvariant
		}
	}
	return nil
}

// Restore replaces the whole ledger with one exported earlier. A malformed
// payload is rejected before any live state is changed.
func (l *JointConfigVoteLedger) Restore(data []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrSnapshot
	}
	if payload.Magic != snapshotMagic || payload.Format != snapshotFormat ||
		!validConfig(payload.Config) || payload.Revision != payload.Stats.Revision {
		return ErrSnapshot
	}

	voters := make(map[string]*VoterView, len(payload.Voters))
	for _, view := range payload.Voters {
		if view.Voter == "" {
			return ErrSnapshot
		}
		if _, exists := voters[view.Voter]; exists {
			return ErrSnapshot
		}
		viewCopy := view
		voters[view.Voter] = &viewCopy
	}

	configs := make(map[uint64]*configRow, len(payload.Configs))
	for _, item := range payload.Configs {
		if item.Version == 0 || item.Leader == "" || item.Revision > payload.Revision {
			return ErrSnapshot
		}
		oldSet, err := snapshotStringSet(item.OldMembers)
		if err != nil {
			return ErrSnapshot
		}
		newSet, err := snapshotStringSet(item.NewMembers)
		if err != nil {
			return ErrSnapshot
		}
		if _, exists := configs[item.Version]; exists {
			return ErrSnapshot
		}
		configs[item.Version] = &configRow{
			version:  item.Version,
			leader:   item.Leader,
			oldSet:   oldSet,
			newSet:   newSet,
			joint:    item.Joint,
			revision: item.Revision,
		}
	}

	proposals := make(map[string]*proposalRow, len(payload.Proposals))
	openCount := 0
	committedCount := 0
	for _, item := range payload.Proposals {
		if item.Identifier == "" || item.Version == 0 || item.Revision > payload.Revision ||
			item.OldVotes < 0 || item.NewVotes < 0 || item.TotalVotes < 0 {
			return ErrSnapshot
		}
		if _, exists := proposals[item.Identifier]; exists {
			return ErrSnapshot
		}
		if _, ok := configs[item.Version]; !ok {
			return ErrSnapshot
		}
		if item.Committed {
			committedCount++
		} else {
			openCount++
		}
		proposals[item.Identifier] = &proposalRow{
			version:    item.Version,
			revision:   item.Revision,
			oldVotes:   uint32(item.OldVotes),
			newVotes:   uint32(item.NewVotes),
			totalVotes: uint32(item.TotalVotes),
			committed:  item.Committed,
		}
	}

	ballots := make(map[ballotKey]byte, len(payload.Ballots))
	for _, item := range payload.Ballots {
		if item.Proposal == "" || item.Voter == "" || item.Flags == 0 || item.Flags > 3 {
			return ErrSnapshot
		}
		key := ballotKey{proposal: item.Proposal, voter: item.Voter}
		if _, exists := ballots[key]; exists {
			return ErrSnapshot
		}
		ballots[key] = item.Flags
	}
	ballotTotal := len(ballots)

	if payload.ConfigCount != len(configs) || payload.OpenCount != openCount ||
		payload.CommittedCount != committedCount {
		return ErrSnapshot
	}
	stats := payload.Stats
	if stats.Registered != int64(len(voters)) ||
		stats.Configs != int64(len(configs)) ||
		stats.Proposals != int64(len(proposals)) ||
		stats.Votes != int64(ballotTotal) ||
		stats.Commits != int64(committedCount) ||
		stats.Voters != len(voters) ||
		stats.Open != openCount ||
		stats.Committed != committedCount ||
		stats.Revision != payload.Revision {
		return ErrSnapshot
	}

	if err := validateLedgerState(
		payload.Config, payload.Revision, voters, configs, payload.Current,
		len(configs), proposals, openCount, committedCount,
		ballots,
	); err != nil {
		return ErrSnapshot
	}

	l.cfg = payload.Config
	l.revision = payload.Revision
	l.voters = voters
	l.configs = configs
	l.current = payload.Current
	l.configCount = len(configs)
	l.proposals = proposals
	l.ballots = ballots
	l.openCount = openCount
	l.committedCount = committedCount
	l.stats = stats
	l.stats.Restores++
	l.stats.Revision = payload.Revision
	l.lastPropose = payload.LastProposal
	l.lastVote = payload.LastVote
	l.lastCommit = payload.LastCommit
	return nil
}

// Validate checks the internal consistency of the ledger.
func (l *JointConfigVoteLedger) Validate() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return validateLedgerState(
		l.cfg, l.revision, l.voters, l.configs, l.current,
		l.configCount, l.proposals, l.openCount, l.committedCount,
		l.ballots,
	)
}
