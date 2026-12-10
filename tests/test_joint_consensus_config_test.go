package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-joint-consensus-config"
)

func testConfig() impl.Config {
	return impl.Config{
		MaxVoters:    8,
		MaxConfigs:   4,
		MaxProposals: 6,
		MaxScan:      32,
	}
}

func newLedger(t *testing.T) *impl.JointConfigVoteLedger {
	t.Helper()
	return impl.NewJointConfigVoteLedger(testConfig())
}

func mustVoter(t *testing.T, ledger *impl.JointConfigVoteLedger, voter string) impl.VoterView {
	t.Helper()
	view, err := ledger.RegisterVoter(voter)
	if err != nil {
		t.Fatalf("RegisterVoter(%s): %v", voter, err)
	}
	return view
}

func mustConfig(t *testing.T, ledger *impl.JointConfigVoteLedger, version uint64, leader string, voters []string) impl.ConfigView {
	t.Helper()
	view, err := ledger.DeclareConfig(version, leader, voters)
	if err != nil {
		t.Fatalf("DeclareConfig(%d, %s, %v): %v", version, leader, voters, err)
	}
	return view
}

func mustProposal(t *testing.T, ledger *impl.JointConfigVoteLedger, identifier, leader string, version uint64) impl.ProposalView {
	t.Helper()
	view, err := ledger.Propose(identifier, leader, version)
	if err != nil {
		t.Fatalf("Propose(%s, %s, %d): %v", identifier, leader, version, err)
	}
	return view
}

func mustVote(t *testing.T, ledger *impl.JointConfigVoteLedger, identifier, voter string) impl.VoteReceipt {
	t.Helper()
	receipt, err := ledger.CastVote(identifier, voter)
	if err != nil {
		t.Fatalf("CastVote(%s, %s): %v", identifier, voter, err)
	}
	checkScanned(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func sortedIDs(in []string) []string {
	out := slices.Clone(in)
	slices.Sort(out)
	return out
}

func wantIDs(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(sortedIDs(got), sortedIDs(want)) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func wantConfig(t *testing.T, what string, got, want impl.ConfigView) {
	t.Helper()
	if got.Version != want.Version || got.Leader != want.Leader || got.Joint != want.Joint || got.Revision != want.Revision {
		t.Fatalf("%s = %+v, want %+v", what, got, want)
	}
	if !slices.Equal(sortedIDs(got.Members), sortedIDs(want.Members)) {
		t.Fatalf("%s members = %v, want %v", what, got.Members, want.Members)
	}
	if !slices.Equal(sortedIDs(got.OldMembers), sortedIDs(want.OldMembers)) {
		t.Fatalf("%s old members = %v, want %v", what, got.OldMembers, want.OldMembers)
	}
	if !slices.Equal(sortedIDs(got.NewMembers), sortedIDs(want.NewMembers)) {
		t.Fatalf("%s new members = %v, want %v", what, got.NewMembers, want.NewMembers)
	}
}

func TestNewLedgerReportsEmptyState(t *testing.T) {
	ledger := impl.NewJointConfigVoteLedger(testConfig())
	if got := ledger.Config(); got != testConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testConfig())
	}
	if got := ledger.Revision(); got != 0 {
		t.Fatalf("Revision() = %d, want 0", got)
	}
	if got := ledger.ConfigVersion(); got != 0 {
		t.Fatalf("ConfigVersion() = %d, want 0", got)
	}
	if view, ok := ledger.CurrentConfig(); ok || view.Version != 0 {
		t.Fatalf("CurrentConfig() = %+v/%v, want no configuration", view, ok)
	}
	if view, ok := ledger.ConfigAt(1); ok || view.Version != 0 {
		t.Fatalf("ConfigAt(1) = %+v/%v, want no configuration", view, ok)
	}
	if got := ledger.Joint(); got {
		t.Fatalf("Joint() = %v, want false", got)
	}
	if got := ledger.Members(); len(got) != 0 {
		t.Fatalf("Members() = %v, want none", got)
	}
	if got := ledger.OldMembers(); len(got) != 0 {
		t.Fatalf("OldMembers() = %v, want none", got)
	}
	if got := ledger.NewMembers(); len(got) != 0 {
		t.Fatalf("NewMembers() = %v, want none", got)
	}
	if got, ok := ledger.Leader(); ok || got != "" {
		t.Fatalf("Leader() = %q/%v, want no leader", got, ok)
	}
	if got := ledger.VoterCount(); got != 0 {
		t.Fatalf("VoterCount() = %d, want 0", got)
	}
	if got := ledger.Voters(); len(got) != 0 {
		t.Fatalf("Voters() = %v, want none", got)
	}
	if view, ok := ledger.Voter("a"); ok || view.Voter != "" {
		t.Fatalf("Voter(a) = %+v/%v, want an unknown voter", view, ok)
	}
	if got := ledger.ProposalCount(); got != 0 {
		t.Fatalf("ProposalCount() = %d, want 0", got)
	}
	if got := ledger.Proposals(); len(got) != 0 {
		t.Fatalf("Proposals() = %v, want none", got)
	}
	if view, ok := ledger.Proposal("q1"); ok || view.Identifier != "" {
		t.Fatalf("Proposal(q1) = %+v/%v, want no proposal", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastProposal(); got != (impl.ProposalView{}) {
		t.Fatalf("LastProposal() = %+v, want zero", got)
	}
	if got := ledger.LastVote(); got != (impl.VoteReceipt{}) {
		t.Fatalf("LastVote() = %+v, want zero", got)
	}
	if got := ledger.LastCommit(); got != (impl.CommitReceipt{}) {
		t.Fatalf("LastCommit() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	ledger := newLedger(t)
	mustVoter(t, ledger, "a")
	mustVoter(t, ledger, "b")
	mustConfig(t, ledger, 1, "a", []string{"a", "b"})
	if got := ledger.Revision(); got != 3 {
		t.Fatalf("Revision() = %d, want 3", got)
	}
	rejections := 0
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MaxVoters = 0 },
		func(c *impl.Config) { c.MaxConfigs = 0 },
		func(c *impl.Config) { c.MaxProposals = 0 },
		func(c *impl.Config) { c.MaxScan = -1 },
	} {
		bad := testConfig()
		patch(&bad)
		if err := ledger.Configure(bad); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", bad, err)
		}
		rejections++
	}
	if got := ledger.Config(); got != testConfig() {
		t.Fatalf("Config() after rejected bounds = %+v, want the original", got)
	}
	if got := ledger.Revision(); got != 3 {
		t.Fatalf("Revision() after rejected bounds = %d, want 3", got)
	}
	if got := ledger.Stats().Rejected; got != int64(rejections) {
		t.Fatalf("Stats().Rejected = %d, want %d", got, rejections)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureAcceptsTighterAndWiderBounds(t *testing.T) {
	ledger := newLedger(t)
	tight := impl.Config{MaxVoters: 4, MaxConfigs: 2, MaxProposals: 4, MaxScan: 16}
	if err := ledger.Configure(tight); err != nil {
		t.Fatalf("Configure(%+v): %v", tight, err)
	}
	if got := ledger.Config(); got != tight {
		t.Fatalf("Config() = %+v, want %+v", got, tight)
	}
	if got := ledger.Revision(); got != 0 {
		t.Fatalf("Revision() after Configure = %d, want 0", got)
	}
	wide := impl.Config{MaxVoters: 12, MaxConfigs: 8, MaxProposals: 12, MaxScan: 48}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	mustVoter(t, ledger, "a")
	mustVoter(t, ledger, "b")
	mustVoter(t, ledger, "c")
	mustConfig(t, ledger, 1, "a", []string{"a", "b", "c"})
	if got := ledger.Revision(); got != 4 {
		t.Fatalf("Revision() = %d, want 4", got)
	}
	stats := ledger.Stats()
	if stats.Registered != 3 || stats.Configs != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want three voters and one configuration", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDeclareConfigIndexesMembers(t *testing.T) {
	ledger := newLedger(t)
	mustVoter(t, ledger, "a")
	mustVoter(t, ledger, "b")
	mustVoter(t, ledger, "c")
	want := impl.ConfigView{
		Version:    1,
		Leader:     "a",
		Members:    []string{"a", "b", "c"},
		OldMembers: []string{"a", "b", "c"},
		NewMembers: []string{"a", "b", "c"},
		Joint:      false,
		Revision:   4,
	}
	got := mustConfig(t, ledger, 1, "a", []string{"a", "b", "c"})
	wantConfig(t, "DeclareConfig(1, a, abc)", got, want)
	if got := ledger.ConfigVersion(); got != 1 {
		t.Fatalf("ConfigVersion() = %d, want 1", got)
	}
	if view, ok := ledger.CurrentConfig(); !ok {
		t.Fatalf("CurrentConfig() reported no configuration")
	} else {
		wantConfig(t, "CurrentConfig()", view, want)
	}
	if view, ok := ledger.ConfigAt(1); !ok {
		t.Fatalf("ConfigAt(1) reported no configuration")
	} else {
		wantConfig(t, "ConfigAt(1)", view, want)
	}
	if view, ok := ledger.ConfigAt(2); ok || view.Version != 0 {
		t.Fatalf("ConfigAt(2) = %+v/%v, want no configuration", view, ok)
	}
	if got := ledger.Joint(); got {
		t.Fatalf("Joint() = %v, want false", got)
	}
	wantIDs(t, "Members()", ledger.Members(), []string{"a", "b", "c"})
	wantIDs(t, "OldMembers()", ledger.OldMembers(), []string{"a", "b", "c"})
	wantIDs(t, "NewMembers()", ledger.NewMembers(), []string{"a", "b", "c"})
	if got, ok := ledger.Leader(); !ok || got != "a" {
		t.Fatalf("Leader() = %q/%v, want a", got, ok)
	}
	wantIDs(t, "Voters()", ledger.Voters(), []string{"a", "b", "c"})
	if got := ledger.VoterCount(); got != 3 {
		t.Fatalf("VoterCount() = %d, want 3", got)
	}
	if got, ok := ledger.Voter("a"); !ok || got != (impl.VoterView{Voter: "a", Votes: 0, Revision: 1}) {
		t.Fatalf("Voter(a) = %+v/%v, want the first registration", got, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{Voters: 3, Configs: 1, Open: 0, Committed: 0, Joint: false, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want three voters over one configuration", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{Registered: 3, Configs: 1, Voters: 3, Revision: 4}) {
		t.Fatalf("Stats() = %+v, want three registrations and one configuration", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestProposeVoteAndCommit(t *testing.T) {
	ledger := newLedger(t)
	mustVoter(t, ledger, "a")
	mustVoter(t, ledger, "b")
	mustVoter(t, ledger, "c")
	mustConfig(t, ledger, 1, "a", []string{"a", "b", "c"})
	view := mustProposal(t, ledger, "q1", "a", 1)
	wantView := impl.ProposalView{Identifier: "q1", Leader: "a", Version: 1, Votes: 0, OldVotes: 0, NewVotes: 0, Committed: false, Revision: 5}
	if view != wantView {
		t.Fatalf("Propose(q1, a, 1) = %+v, want %+v", view, wantView)
	}
	if got := ledger.ProposalCount(); got != 1 {
		t.Fatalf("ProposalCount() = %d, want 1", got)
	}
	if got := ledger.Proposals(); len(got) != 1 || got[0] != wantView {
		t.Fatalf("Proposals() = %+v, want the open proposal", got)
	}
	first := mustVote(t, ledger, "q1", "a")
	first.Scanned = 0
	if first != (impl.VoteReceipt{Proposal: "q1", Voter: "a", Version: 1, Votes: 1, OldVotes: 1, NewVotes: 1, Revision: 6}) {
		t.Fatalf("CastVote(q1, a) = %+v, want the first vote at revision 6", first)
	}
	second := mustVote(t, ledger, "q1", "b")
	second.Scanned = 0
	if second != (impl.VoteReceipt{Proposal: "q1", Voter: "b", Version: 1, Votes: 2, OldVotes: 2, NewVotes: 2, Revision: 7}) {
		t.Fatalf("CastVote(q1, b) = %+v, want the second vote at revision 7", second)
	}
	commit, err := ledger.CommitProposal("q1", 1)
	if err != nil {
		t.Fatalf("CommitProposal(q1, 1): %v", err)
	}
	checkScanned(t, commit.Scanned, testConfig().MaxScan)
	commit.Scanned = 0
	if commit != (impl.CommitReceipt{Proposal: "q1", Version: 1, Votes: 2, OldVotes: 2, NewVotes: 2, Committed: true, Revision: 8}) {
		t.Fatalf("CommitProposal(q1, 1) = %+v, want the commit at revision 8", commit)
	}
	if got, ok := ledger.Proposal("q1"); !ok || !got.Committed || got.Votes != 2 || got.Revision != 8 {
		t.Fatalf("Proposal(q1) = %+v/%v, want the committed tally", got, ok)
	}
	lastCommit := ledger.LastCommit()
	lastCommit.Scanned = 0
	if lastCommit != commit {
		t.Fatalf("LastCommit() = %+v, want %+v", lastCommit, commit)
	}
	lastVote := ledger.LastVote()
	lastVote.Scanned = 0
	if lastVote != second {
		t.Fatalf("LastVote() = %+v, want %+v", lastVote, second)
	}
	stats := ledger.Stats()
	if stats.Proposals != 1 || stats.Votes != 2 || stats.Commits != 1 || stats.Open != 0 || stats.Committed != 1 || stats.Revision != 8 {
		t.Fatalf("Stats() = %+v, want one committed proposal", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{Voters: 3, Configs: 1, Open: 0, Committed: 1, Joint: false, Revision: 8}) {
		t.Fatalf("Summary() = %+v, want one committed proposal", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestJointConfigRequiresBothSets(t *testing.T) {
	ledger := newLedger(t)
	for _, voter := range []string{"a", "b", "c", "d", "e"} {
		mustVoter(t, ledger, voter)
	}
	mustConfig(t, ledger, 1, "a", []string{"a", "b", "c"})
	joint, err := ledger.BeginJointConfig(2, "c", []string{"c", "d", "e"})
	if err != nil {
		t.Fatalf("BeginJointConfig(2, c, cde): %v", err)
	}
	wantJoint := impl.ConfigView{
		Version:    2,
		Leader:     "c",
		Members:    []string{"a", "b", "c", "d", "e"},
		OldMembers: []string{"a", "b", "c"},
		NewMembers: []string{"c", "d", "e"},
		Joint:      true,
		Revision:   7,
	}
	wantConfig(t, "BeginJointConfig(2, c, cde)", joint, wantJoint)
	if got := ledger.Joint(); !got {
		t.Fatalf("Joint() = %v, want true", got)
	}
	mustProposal(t, ledger, "q1", "c", 2)
	mustVote(t, ledger, "q1", "a")
	mustVote(t, ledger, "q1", "b")
	if _, err := ledger.CommitProposal("q1", 2); !errors.Is(err, impl.ErrNoQuorum) {
		t.Fatalf("CommitProposal without the new set = %v, want ErrNoQuorum", err)
	}
	if got := ledger.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	mustVote(t, ledger, "q1", "d")
	mustVote(t, ledger, "q1", "e")
	commit, err := ledger.CommitProposal("q1", 2)
	if err != nil {
		t.Fatalf("CommitProposal(q1, 2): %v", err)
	}
	commit.Scanned = 0
	if commit != (impl.CommitReceipt{Proposal: "q1", Version: 2, Votes: 4, OldVotes: 2, NewVotes: 2, Committed: true, Revision: 13}) {
		t.Fatalf("CommitProposal(q1, 2) = %+v, want both sets satisfied at revision 13", commit)
	}
	wantConfig(t, "CurrentConfig() while joint", mustCurrent(t, ledger), wantJoint)
	if got := ledger.Summary(); got != (impl.Summary{Voters: 5, Configs: 2, Open: 0, Committed: 1, Joint: true, Revision: 13}) {
		t.Fatalf("Summary() = %+v, want a joint configuration with one commit", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func mustCurrent(t *testing.T, ledger *impl.JointConfigVoteLedger) impl.ConfigView {
	t.Helper()
	view, ok := ledger.CurrentConfig()
	if !ok {
		t.Fatalf("CurrentConfig() reported no configuration")
	}
	return view
}

func TestCompleteJointConfigCollapses(t *testing.T) {
	ledger := newLedger(t)
	for _, voter := range []string{"a", "b", "c", "d", "e"} {
		mustVoter(t, ledger, voter)
	}
	mustConfig(t, ledger, 1, "a", []string{"a", "b", "c"})
	if _, err := ledger.BeginJointConfig(2, "c", []string{"c", "d", "e"}); err != nil {
		t.Fatalf("BeginJointConfig(2, c, cde): %v", err)
	}
	collapsed, err := ledger.CompleteJointConfig()
	if err != nil {
		t.Fatalf("CompleteJointConfig: %v", err)
	}
	wantCollapsed := impl.ConfigView{
		Version:    2,
		Leader:     "c",
		Members:    []string{"c", "d", "e"},
		OldMembers: []string{"c", "d", "e"},
		NewMembers: []string{"c", "d", "e"},
		Joint:      false,
		Revision:   8,
	}
	wantConfig(t, "CompleteJointConfig", collapsed, wantCollapsed)
	if got := ledger.Joint(); got {
		t.Fatalf("Joint() after the collapse = %v, want false", got)
	}
	if _, err := ledger.Propose("q1", "a", 2); !errors.Is(err, impl.ErrNotLeader) {
		t.Fatalf("Propose by the old leader after the collapse = %v, want ErrNotLeader", err)
	}
	mustProposal(t, ledger, "q1", "c", 2)
	mustVote(t, ledger, "q1", "c")
	mustVote(t, ledger, "q1", "d")
	if _, err := ledger.CommitProposal("q1", 2); err != nil {
		t.Fatalf("CommitProposal(q1, 2): %v", err)
	}
	if got := ledger.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Voters: 5, Configs: 2, Open: 0, Committed: 1, Joint: false, Revision: 12}) {
		t.Fatalf("Summary() = %+v, want the collapsed configuration", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectEmptyIdentifiersAndUnknownTargets(t *testing.T) {
	ledger := newLedger(t)
	if _, err := ledger.RegisterVoter(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterVoter with an empty voter = %v, want ErrArgument", err)
	}
	mustVoter(t, ledger, "a")
	if _, err := ledger.DeclareConfig(1, "ghost", []string{"a"}); !errors.Is(err, impl.ErrNotMember) {
		t.Fatalf("DeclareConfig with an unknown leader = %v, want ErrNotMember", err)
	}
	if _, err := ledger.DeclareConfig(1, "a", nil); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DeclareConfig without members = %v, want ErrArgument", err)
	}
	mustConfig(t, ledger, 1, "a", []string{"a"})
	if _, err := ledger.Propose("", "a", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Propose with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.Propose("q1", "ghost", 1); !errors.Is(err, impl.ErrNotLeader) {
		t.Fatalf("Propose by an unknown leader = %v, want ErrNotLeader", err)
	}
	if _, err := ledger.Propose("q1", "a", 9); !errors.Is(err, impl.ErrStaleConfig) {
		t.Fatalf("Propose under a future version = %v, want ErrStaleConfig", err)
	}
	if _, err := ledger.CastVote("q9", "a"); !errors.Is(err, impl.ErrProposalNotFound) {
		t.Fatalf("CastVote on a missing proposal = %v, want ErrProposalNotFound", err)
	}
	if _, err := ledger.CommitProposal("q9", 1); !errors.Is(err, impl.ErrProposalNotFound) {
		t.Fatalf("CommitProposal on a missing proposal = %v, want ErrProposalNotFound", err)
	}
	if got := ledger.Stats().Rejected; got != 8 {
		t.Fatalf("Stats().Rejected = %d, want 8", got)
	}
	if got := ledger.Revision(); got != 2 {
		t.Fatalf("Revision() = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectDuplicateVotesAndRepeatedCommit(t *testing.T) {
	ledger := newLedger(t)
	mustVoter(t, ledger, "a")
	mustVoter(t, ledger, "b")
	mustVoter(t, ledger, "c")
	mustConfig(t, ledger, 1, "a", []string{"a", "b", "c"})
	mustProposal(t, ledger, "q1", "a", 1)
	mustVote(t, ledger, "q1", "a")
	if _, err := ledger.CastVote("q1", "a"); !errors.Is(err, impl.ErrDuplicateVote) {
		t.Fatalf("CastVote twice = %v, want ErrDuplicateVote", err)
	}
	if _, err := ledger.CastVote("q1", "ghost"); !errors.Is(err, impl.ErrVoterNotFound) {
		t.Fatalf("CastVote by an unknown voter = %v, want ErrVoterNotFound", err)
	}
	if _, err := ledger.CommitProposal("q1", 1); !errors.Is(err, impl.ErrNoQuorum) {
		t.Fatalf("CommitProposal below the quorum = %v, want ErrNoQuorum", err)
	}
	mustVote(t, ledger, "q1", "b")
	if _, err := ledger.CommitProposal("q1", 1); err != nil {
		t.Fatalf("CommitProposal(q1, 1): %v", err)
	}
	if _, err := ledger.CommitProposal("q1", 1); !errors.Is(err, impl.ErrAlreadyCommitted) {
		t.Fatalf("repeated CommitProposal = %v, want ErrAlreadyCommitted", err)
	}
	if got := ledger.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if got := ledger.Revision(); got != 8 {
		t.Fatalf("Revision() = %d, want 8", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectDuplicateVoterAndConfigOrder(t *testing.T) {
	ledger := newLedger(t)
	mustVoter(t, ledger, "a")
	if _, err := ledger.RegisterVoter("a"); !errors.Is(err, impl.ErrVoterExists) {
		t.Fatalf("RegisterVoter twice = %v, want ErrVoterExists", err)
	}
	mustVoter(t, ledger, "b")
	mustConfig(t, ledger, 2, "a", []string{"a", "b"})
	if _, err := ledger.DeclareConfig(2, "a", []string{"a", "b"}); !errors.Is(err, impl.ErrConfigVersion) {
		t.Fatalf("DeclareConfig at the current version = %v, want ErrConfigVersion", err)
	}
	if _, err := ledger.DeclareConfig(1, "a", []string{"a", "b"}); !errors.Is(err, impl.ErrConfigVersion) {
		t.Fatalf("DeclareConfig backwards = %v, want ErrConfigVersion", err)
	}
	if _, err := ledger.BeginJointConfig(2, "a", []string{"b"}); !errors.Is(err, impl.ErrConfigVersion) {
		t.Fatalf("BeginJointConfig at the current version = %v, want ErrConfigVersion", err)
	}
	if got := ledger.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if got := ledger.Revision(); got != 3 {
		t.Fatalf("Revision() = %d, want 3", got)
	}
	if got := ledger.ConfigVersion(); got != 2 {
		t.Fatalf("ConfigVersion() = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestVoterQuotaRejectsExtraVoters(t *testing.T) {
	cfg := testConfig()
	cfg.MaxVoters = 3
	ledger := impl.NewJointConfigVoteLedger(cfg)
	for _, voter := range []string{"a", "b", "c"} {
		mustVoter(t, ledger, voter)
	}
	if _, err := ledger.RegisterVoter("d"); !errors.Is(err, impl.ErrVoterLimit) {
		t.Fatalf("RegisterVoter past the budget = %v, want ErrVoterLimit", err)
	}
	if got := ledger.VoterCount(); got != 3 {
		t.Fatalf("VoterCount() = %d, want 3", got)
	}
	if got := ledger.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigAndProposalQuotas(t *testing.T) {
	cfg := testConfig()
	cfg.MaxConfigs = 2
	cfg.MaxProposals = 2
	ledger := impl.NewJointConfigVoteLedger(cfg)
	mustVoter(t, ledger, "a")
	mustVoter(t, ledger, "b")
	mustVoter(t, ledger, "c")
	mustConfig(t, ledger, 1, "a", []string{"a", "b", "c"})
	mustConfig(t, ledger, 2, "a", []string{"a", "b", "c"})
	if _, err := ledger.DeclareConfig(3, "a", []string{"a", "b", "c"}); !errors.Is(err, impl.ErrConfigLimit) {
		t.Fatalf("DeclareConfig past the budget = %v, want ErrConfigLimit", err)
	}
	mustProposal(t, ledger, "q1", "a", 2)
	mustProposal(t, ledger, "q2", "a", 2)
	if _, err := ledger.Propose("q3", "a", 2); !errors.Is(err, impl.ErrProposalLimit) {
		t.Fatalf("Propose past the budget = %v, want ErrProposalLimit", err)
	}
	if got := ledger.ProposalCount(); got != 2 {
		t.Fatalf("ProposalCount() = %d, want 2", got)
	}
	if got := ledger.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsLedger(t *testing.T) {
	source := newLedger(t)
	mustVoter(t, source, "a")
	mustVoter(t, source, "b")
	mustVoter(t, source, "c")
	mustConfig(t, source, 1, "a", []string{"a", "b", "c"})
	mustProposal(t, source, "q1", "a", 1)
	mustVote(t, source, "q1", "a")
	mustVote(t, source, "q1", "b")
	if _, err := source.CommitProposal("q1", 1); err != nil {
		t.Fatalf("CommitProposal(q1, 1): %v", err)
	}
	mustProposal(t, source, "q2", "a", 1)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewJointConfigVoteLedger(impl.Config{
		MaxVoters:    12,
		MaxConfigs:   8,
		MaxProposals: 12,
		MaxScan:      48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Revision(); got != 9 {
		t.Fatalf("Revision() after restore = %d, want 9", got)
	}
	if got := fresh.ConfigVersion(); got != 1 {
		t.Fatalf("ConfigVersion() after restore = %d, want 1", got)
	}
	wantCurrent := impl.ConfigView{
		Version:    1,
		Leader:     "a",
		Members:    []string{"a", "b", "c"},
		OldMembers: []string{"a", "b", "c"},
		NewMembers: []string{"a", "b", "c"},
		Joint:      false,
		Revision:   4,
	}
	wantConfig(t, "CurrentConfig() after restore", mustCurrent(t, fresh), wantCurrent)
	wantIDs(t, "Voters() after restore", fresh.Voters(), []string{"a", "b", "c"})
	if got, ok := fresh.Voter("a"); !ok || got.Votes != 1 {
		t.Fatalf("Voter(a) after restore = %+v/%v, want one vote", got, ok)
	}
	if got, ok := fresh.Proposal("q1"); !ok || !got.Committed || got.Votes != 2 || got.Version != 1 {
		t.Fatalf("Proposal(q1) after restore = %+v/%v, want the committed tally", got, ok)
	}
	if got, ok := fresh.Proposal("q2"); !ok || got.Committed || got.Votes != 0 {
		t.Fatalf("Proposal(q2) after restore = %+v/%v, want the open proposal", got, ok)
	}
	if got := fresh.ProposalCount(); got != 1 {
		t.Fatalf("ProposalCount() after restore = %d, want 1 open proposal", got)
	}
	if got := fresh.Summary(); got != (impl.Summary{Voters: 3, Configs: 1, Open: 1, Committed: 1, Joint: false, Revision: 9}) {
		t.Fatalf("Summary() after restore = %+v, want the snapshot shape", got)
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Votes != 2 || stats.Commits != 1 || stats.Proposals != 2 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	mustVote(t, fresh, "q2", "a")
	mustVote(t, fresh, "q2", "b")
	if _, err := fresh.CommitProposal("q2", 1); err != nil {
		t.Fatalf("CommitProposal(q2, 1) after restore: %v", err)
	}
	if got, ok := fresh.Proposal("q2"); !ok || !got.Committed {
		t.Fatalf("Proposal(q2) after restore and commit = %+v/%v, want it committed", got, ok)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayloads(t *testing.T) {
	ledger := newLedger(t)
	mustVoter(t, ledger, "a")
	mustVoter(t, ledger, "b")
	mustConfig(t, ledger, 1, "a", []string{"a", "b"})
	mustProposal(t, ledger, "q1", "a", 1)
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-consensus-snapshot"), data[:len(data)/2]} {
		if err := ledger.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := ledger.Revision(); got != 4 {
			t.Fatalf("Revision() after rejected payload %d = %d, want 4", i, got)
		}
		if got, ok := ledger.Proposal("q1"); !ok || got.Committed || got.Votes != 0 {
			t.Fatalf("Proposal(q1) after rejected payload %d = %+v/%v, want it unchanged", i, got, ok)
		}
	}
	if got := ledger.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelVotesOnDistinctProposals(t *testing.T) {
	ledger := newLedger(t)
	mustVoter(t, ledger, "a")
	mustVoter(t, ledger, "b")
	mustVoter(t, ledger, "c")
	mustConfig(t, ledger, 1, "a", []string{"a", "b", "c"})
	identifiers := []string{"q0", "q1", "q2"}
	for _, identifier := range identifiers {
		mustProposal(t, ledger, identifier, "a", 1)
	}
	type job struct {
		proposal string
		voter    string
	}
	jobs := make([]job, 0, len(identifiers)*2)
	for _, identifier := range identifiers {
		jobs = append(jobs, job{proposal: identifier, voter: "a"}, job{proposal: identifier, voter: "b"})
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(jobs))
	for _, item := range jobs {
		wg.Add(1)
		go func(proposal, voter string) {
			defer wg.Done()
			if _, err := ledger.CastVote(proposal, voter); err != nil {
				failures <- err
			}
		}(item.proposal, item.voter)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("CastVote: %v", err)
	}
	if got := ledger.Stats().Votes; got != int64(len(jobs)) {
		t.Fatalf("Stats().Votes = %d, want %d", got, len(jobs))
	}
	if got := ledger.Revision(); got != 13 {
		t.Fatalf("Revision() after the parallel votes = %d, want 13", got)
	}
	for _, identifier := range identifiers {
		if _, err := ledger.CommitProposal(identifier, 1); err != nil {
			t.Fatalf("CommitProposal(%s, 1): %v", identifier, err)
		}
	}
	for _, identifier := range identifiers {
		if got, ok := ledger.Proposal(identifier); !ok || !got.Committed || got.Votes != 2 {
			t.Fatalf("Proposal(%s) = %+v/%v, want two votes committed", identifier, got, ok)
		}
	}
	if got := ledger.ProposalCount(); got != 0 {
		t.Fatalf("ProposalCount() = %d, want 0", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
