package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-infra-quorum-replica-write"
)

func testArbiterLimits() impl.ArbiterLimits {
	return impl.ArbiterLimits{
		MaxKeys:               8,
		MaxReplicas:           3,
		WriteQuorum:           2,
		VoteBudgetPerDecision: 6,
	}
}

func electTestLeader(t *testing.T, a *impl.WriteArbiter, term uint64) impl.Election {
	t.Helper()
	if _, err := a.Campaign("replica-0", term); err != nil {
		t.Fatalf("Campaign(replica-0, %d) failed: %v", term, err)
	}
	if _, err := a.CastVote(term, "replica-1", "replica-0"); err != nil {
		t.Fatalf("CastVote(replica-1) failed: %v", err)
	}
	if _, err := a.CastVote(term, "replica-2", "replica-0"); err != nil {
		t.Fatalf("CastVote(replica-2) failed: %v", err)
	}
	leader, ok := a.Leader()
	if !ok {
		t.Fatalf("Leader() = not elected after a majority of ballots in term %d", term)
	}
	return leader
}

func applyTestWrite(t *testing.T, a *impl.WriteArbiter, key string, value int64, term uint64) impl.Proposal {
	t.Helper()
	proposal, err := a.Propose(key, value, term)
	if err != nil {
		t.Fatalf("Propose(%q, %d, %d) failed: %v", key, value, term, err)
	}
	for _, replica := range []string{"replica-0", "replica-1"} {
		if _, err := a.Endorse(proposal.ProposalID, replica); err != nil {
			t.Fatalf("Endorse(%s) failed: %v", replica, err)
		}
	}
	applied, err := a.Decide(proposal.ProposalID)
	if err != nil {
		t.Fatalf("Decide(%s) failed: %v", proposal.ProposalID, err)
	}
	return applied
}

func TestApplyLimitsReplacesArbiterBounds(t *testing.T) {
	a := impl.NewWriteArbiter(testArbiterLimits())
	next := impl.ArbiterLimits{
		MaxKeys:               12,
		MaxReplicas:           4,
		WriteQuorum:           3,
		VoteBudgetPerDecision: 5,
	}
	if err := a.ApplyLimits(next); err != nil {
		t.Fatalf("ApplyLimits failed: %v", err)
	}
	if got := a.Limits(); got != next {
		t.Fatalf("Limits() = %+v, want %+v", got, next)
	}
}

func TestApplyLimitsRejectsInvalidBounds(t *testing.T) {
	a := impl.NewWriteArbiter(testArbiterLimits())
	cases := []impl.ArbiterLimits{
		{MaxKeys: 0, MaxReplicas: 3, WriteQuorum: 2, VoteBudgetPerDecision: 3},
		{MaxKeys: 4, MaxReplicas: 0, WriteQuorum: 1, VoteBudgetPerDecision: 2},
		{MaxKeys: 4, MaxReplicas: 3, WriteQuorum: 0, VoteBudgetPerDecision: 2},
		{MaxKeys: 4, MaxReplicas: 3, WriteQuorum: 4, VoteBudgetPerDecision: 6},
		{MaxKeys: 4, MaxReplicas: 3, WriteQuorum: 2, VoteBudgetPerDecision: 1},
	}
	for i, limits := range cases {
		if err := a.ApplyLimits(limits); !errors.Is(err, impl.ErrInvalidLimit) {
			t.Fatalf("case %d: ApplyLimits(%+v) error = %v, want ErrInvalidLimit", i, limits, err)
		}
	}
}

func TestFreshArbiterStartsAtFirstEpoch(t *testing.T) {
	a := impl.NewWriteArbiter(testArbiterLimits())
	if epoch := a.Epoch(); epoch != 1 {
		t.Fatalf("Epoch() = %d, want 1 for a fresh arbiter", epoch)
	}
	if count := a.ReplicaCount(); count != 3 {
		t.Fatalf("ReplicaCount() = %d, want 3", count)
	}
	if count := a.TrackedKeys(); count != 0 {
		t.Fatalf("TrackedKeys() = %d, want 0", count)
	}
	if count := a.ProposalCount(); count != 0 {
		t.Fatalf("ProposalCount() = %d, want 0", count)
	}
	if role, ok := a.RoleOf("replica-0"); !ok || role != impl.RoleFollower {
		t.Fatalf("RoleOf(replica-0) = %q/%v, want follower", role, ok)
	}
	if stats := a.Stats(); stats.Campaigns != 0 || stats.Applied != 0 || stats.Replicas != 3 {
		t.Fatalf("Stats() = %+v, want empty counters and three replicas", stats)
	}
}

func TestCampaignElectsLeaderByMajority(t *testing.T) {
	a := impl.NewWriteArbiter(testArbiterLimits())
	candidate, err := a.Campaign("replica-0", 1)
	if err != nil {
		t.Fatalf("Campaign failed: %v", err)
	}
	if candidate.Term != 1 || candidate.CandidateID != "replica-0" ||
		candidate.Role != impl.RoleCandidate || candidate.Votes != 1 {
		t.Fatalf("campaign = %+v, want the candidate with its own ballot in term 1", candidate)
	}
	if _, ok := a.Leader(); ok {
		t.Fatal("Leader() = elected before a majority of replicas voted")
	}
	if _, err := a.CastVote(1, "replica-1", "replica-0"); err != nil {
		t.Fatalf("CastVote(replica-1) failed: %v", err)
	}
	if _, ok := a.Leader(); ok {
		t.Fatal("Leader() = elected with only two of three replicas")
	}
	if _, err := a.CastVote(1, "replica-2", "replica-0"); err != nil {
		t.Fatalf("CastVote(replica-2) failed: %v", err)
	}
	leader, ok := a.Leader()
	if !ok || !leader.Won || leader.Term != 1 || leader.CandidateID != "replica-0" || leader.Votes != 3 {
		t.Fatalf("Leader() = %+v/%v, want replica-0 winning term 1 with three votes", leader, ok)
	}
	if role, ok := a.RoleOf("replica-0"); !ok || role != impl.RoleLeader {
		t.Fatalf("RoleOf(replica-0) = %q/%v, want leader", role, ok)
	}
}

func TestProposeRecordsDraftedWrite(t *testing.T) {
	a := impl.NewWriteArbiter(testArbiterLimits())
	electTestLeader(t, a, 1)
	proposal, err := a.Propose("key-a", 10, 1)
	if err != nil {
		t.Fatalf("Propose failed: %v", err)
	}
	if proposal.Key != "key-a" || proposal.Value != 10 || proposal.Term != 1 ||
		proposal.Endorsements != 0 || proposal.Phase != impl.ProposalDrafted {
		t.Fatalf("proposal = %+v, want a drafted first proposal", proposal)
	}
	stored, ok := a.ProposalOf(proposal.ProposalID)
	if !ok || stored.Phase != impl.ProposalDrafted || stored.Endorsements != 0 {
		t.Fatalf("stored proposal = %+v/%v, want the drafted proposal", stored, ok)
	}
	if count := a.ProposalCount(); count != 1 {
		t.Fatalf("ProposalCount() = %d, want 1", count)
	}
	if stats := a.Stats(); stats.Proposals != 1 || stats.Applied != 0 {
		t.Fatalf("stats = %+v, want one opened proposal and no applied write", stats)
	}
}

func TestEndorseAdvancesToArbitrating(t *testing.T) {
	a := impl.NewWriteArbiter(testArbiterLimits())
	electTestLeader(t, a, 1)
	proposal, err := a.Propose("key-b", 20, 1)
	if err != nil {
		t.Fatalf("Propose failed: %v", err)
	}
	first, err := a.Endorse(proposal.ProposalID, "replica-0")
	if err != nil {
		t.Fatalf("Endorse(replica-0) failed: %v", err)
	}
	if first.Endorsements != 1 || first.Phase != impl.ProposalDrafted {
		t.Fatalf("proposal = %+v, want one endorsement and a drafted phase", first)
	}
	second, err := a.Endorse(proposal.ProposalID, "replica-1")
	if err != nil {
		t.Fatalf("Endorse(replica-1) failed: %v", err)
	}
	if second.Endorsements != 2 || second.Phase != impl.ProposalArbitrating {
		t.Fatalf("proposal = %+v, want two endorsements and an arbitrating phase", second)
	}
	if ballots := a.BallotsOf(proposal.ProposalID); len(ballots) != 2 {
		t.Fatalf("BallotsOf(%s) = %+v, want two ballots", proposal.ProposalID, ballots)
	}
	if stats := a.Stats(); stats.Endorsements != 2 {
		t.Fatalf("stats = %+v, want two endorsements", stats)
	}
}

func TestDecideAppliesWriteAndEpoch(t *testing.T) {
	a := impl.NewWriteArbiter(testArbiterLimits())
	electTestLeader(t, a, 1)
	applied := applyTestWrite(t, a, "key-c", 30, 1)
	if applied.Phase != impl.ProposalApplied || applied.Endorsements != 2 || applied.Epoch != 1 {
		t.Fatalf("applied = %+v, want an applied first-epoch proposal", applied)
	}
	if epoch := a.Epoch(); epoch != 2 {
		t.Fatalf("Epoch() = %d, want 2 after one applied write", epoch)
	}
	value, err := a.Consume("key-c")
	if err != nil {
		t.Fatalf("Consume failed: %v", err)
	}
	if value.Key != "key-c" || value.Value != 30 || value.Term != 1 || value.Epoch != 1 {
		t.Fatalf("value = %+v, want the applied first write", value)
	}
	stored, ok := a.ValueOf("key-c")
	if !ok || stored.Value != 30 || stored.Epoch != 1 {
		t.Fatalf("ValueOf = %+v/%v, want the applied value", stored, ok)
	}
	if got := a.AppliedEpoch("key-c"); got != 1 {
		t.Fatalf("AppliedEpoch = %d, want 1", got)
	}
	if count := a.TrackedKeys(); count != 1 {
		t.Fatalf("TrackedKeys() = %d, want 1", count)
	}
	if stats := a.Stats(); stats.Applied != 1 || stats.Keys != 1 {
		t.Fatalf("stats = %+v, want one applied key", stats)
	}
}

func TestWithdrawDiscardsProposal(t *testing.T) {
	a := impl.NewWriteArbiter(testArbiterLimits())
	electTestLeader(t, a, 1)
	proposal, err := a.Propose("key-d", 40, 1)
	if err != nil {
		t.Fatalf("Propose failed: %v", err)
	}
	discarded, err := a.Withdraw(proposal.ProposalID)
	if err != nil {
		t.Fatalf("Withdraw failed: %v", err)
	}
	if discarded.Phase != impl.ProposalDiscarded {
		t.Fatalf("proposal = %+v, want the discarded phase", discarded)
	}
	if _, err := a.Decide(proposal.ProposalID); !errors.Is(err, impl.ErrProposalPhase) {
		t.Fatalf("Decide on a discarded proposal error = %v, want ErrProposalPhase", err)
	}
	if _, err := a.Consume("key-d"); !errors.Is(err, impl.ErrKeyMissing) {
		t.Fatalf("Consume of a withdrawn key error = %v, want ErrKeyMissing", err)
	}
	if count := a.TrackedKeys(); count != 0 {
		t.Fatalf("TrackedKeys() = %d, want 0 after withdraw", count)
	}
	if stats := a.Stats(); stats.Discarded != 1 || stats.Applied != 0 {
		t.Fatalf("stats = %+v, want one discarded proposal", stats)
	}
}

func TestCampaignRejectsStaleTerm(t *testing.T) {
	a := impl.NewWriteArbiter(testArbiterLimits())
	electTestLeader(t, a, 3)
	if _, err := a.Campaign("replica-1", 2); !errors.Is(err, impl.ErrTermStale) {
		t.Fatalf("Campaign with a regressed term error = %v, want ErrTermStale", err)
	}
	leader, ok := a.Leader()
	if !ok || leader.Term != 3 || leader.CandidateID != "replica-0" {
		t.Fatalf("Leader() = %+v/%v, want the term-3 leader unchanged", leader, ok)
	}
	if stats := a.Stats(); stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one rejected campaign", stats)
	}
}

func TestCastVoteRejectsDuplicateTerm(t *testing.T) {
	a := impl.NewWriteArbiter(testArbiterLimits())
	electTestLeader(t, a, 2)
	if _, err := a.CastVote(2, "replica-1", "replica-0"); !errors.Is(err, impl.ErrDuplicateVote) {
		t.Fatalf("second ballot by replica-1 error = %v, want ErrDuplicateVote", err)
	}
	if _, err := a.CastVote(2, "replica-2", "replica-1"); !errors.Is(err, impl.ErrDuplicateVote) {
		t.Fatalf("second ballot by replica-2 error = %v, want ErrDuplicateVote", err)
	}
	leader, ok := a.Leader()
	if !ok || leader.CandidateID != "replica-0" || leader.Votes != 3 {
		t.Fatalf("Leader() = %+v/%v, want the original leader with three ballots", leader, ok)
	}
	if stats := a.Stats(); stats.DuplicateVotes != 2 {
		t.Fatalf("stats = %+v, want two duplicate ballots", stats)
	}
}

func TestEndorseRejectsFencedReplica(t *testing.T) {
	a := impl.NewWriteArbiter(testArbiterLimits())
	electTestLeader(t, a, 1)
	if err := a.SetRole("replica-2", impl.RoleFenced); err != nil {
		t.Fatalf("SetRole failed: %v", err)
	}
	proposal, err := a.Propose("key-e", 50, 1)
	if err != nil {
		t.Fatalf("Propose failed: %v", err)
	}
	if _, err := a.Endorse(proposal.ProposalID, "replica-2"); !errors.Is(err, impl.ErrReplicaFenced) {
		t.Fatalf("endorsement from a fenced replica error = %v, want ErrReplicaFenced", err)
	}
	stored, ok := a.ProposalOf(proposal.ProposalID)
	if !ok || stored.Endorsements != 0 || stored.Phase != impl.ProposalDrafted {
		t.Fatalf("proposal = %+v/%v, want no endorsements", stored, ok)
	}
}

func TestDecideRejectsQuorumShort(t *testing.T) {
	a := impl.NewWriteArbiter(testArbiterLimits())
	electTestLeader(t, a, 1)
	proposal, err := a.Propose("key-f", 60, 1)
	if err != nil {
		t.Fatalf("Propose failed: %v", err)
	}
	if _, err := a.Endorse(proposal.ProposalID, "replica-0"); err != nil {
		t.Fatalf("Endorse failed: %v", err)
	}
	if _, err := a.Decide(proposal.ProposalID); !errors.Is(err, impl.ErrQuorumShort) {
		t.Fatalf("decide without a write quorum error = %v, want ErrQuorumShort", err)
	}
	stored, ok := a.ProposalOf(proposal.ProposalID)
	if !ok || stored.Phase == impl.ProposalApplied || stored.Endorsements != 1 {
		t.Fatalf("proposal = %+v/%v, want the arbitrating proposal unchanged", stored, ok)
	}
	if epoch := a.Epoch(); epoch != 1 {
		t.Fatalf("Epoch() = %d, want 1 after the rejected decision", epoch)
	}
	if stats := a.Stats(); stats.QuorumShort != 1 || stats.Applied != 0 {
		t.Fatalf("stats = %+v, want one short quorum and no applied write", stats)
	}
}

func TestProposeRejectsFencedLeader(t *testing.T) {
	a := impl.NewWriteArbiter(testArbiterLimits())
	electTestLeader(t, a, 1)
	if err := a.FenceLeader(1); err != nil {
		t.Fatalf("FenceLeader failed: %v", err)
	}
	if _, err := a.Propose("key-g", 70, 1); !errors.Is(err, impl.ErrLeaderFenced) {
		t.Fatalf("proposal under a fenced leader error = %v, want ErrLeaderFenced", err)
	}
	if count := a.ProposalCount(); count != 0 {
		t.Fatalf("ProposalCount() = %d, want 0 after the fenced proposal", count)
	}
}

func TestProposeRejectsKeyQuota(t *testing.T) {
	limits := testArbiterLimits()
	limits.MaxKeys = 1
	a := impl.NewWriteArbiter(limits)
	electTestLeader(t, a, 1)
	applyTestWrite(t, a, "key-h", 80, 1)
	if _, err := a.Propose("key-i", 90, 1); !errors.Is(err, impl.ErrKeyQuota) {
		t.Fatalf("proposal over the key quota error = %v, want ErrKeyQuota", err)
	}
	if count := a.TrackedKeys(); count != 1 {
		t.Fatalf("TrackedKeys() = %d, want 1 after the rejected proposal", count)
	}
}

func TestEndorseRejectsVoteBudget(t *testing.T) {
	limits := impl.ArbiterLimits{
		MaxKeys:               8,
		MaxReplicas:           4,
		WriteQuorum:           2,
		VoteBudgetPerDecision: 2,
	}
	a := impl.NewWriteArbiter(limits)
	electTestLeader(t, a, 1)
	proposal, err := a.Propose("key-j", 100, 1)
	if err != nil {
		t.Fatalf("Propose failed: %v", err)
	}
	for _, replica := range []string{"replica-0", "replica-1"} {
		if _, err := a.Endorse(proposal.ProposalID, replica); err != nil {
			t.Fatalf("Endorse(%s) failed: %v", replica, err)
		}
	}
	if _, err := a.Endorse(proposal.ProposalID, "replica-2"); !errors.Is(err, impl.ErrVoteBudget) {
		t.Fatalf("endorsement over the vote budget error = %v, want ErrVoteBudget", err)
	}
	if ballots := a.BallotsOf(proposal.ProposalID); len(ballots) != 2 {
		t.Fatalf("BallotsOf(%s) = %+v, want exactly two ballots", proposal.ProposalID, ballots)
	}
	stored, ok := a.ProposalOf(proposal.ProposalID)
	if !ok || stored.Endorsements != 2 {
		t.Fatalf("proposal = %+v/%v, want two endorsements", stored, ok)
	}
}

func TestExportThenLoadPreservesArbitration(t *testing.T) {
	a := impl.NewWriteArbiter(testArbiterLimits())
	electTestLeader(t, a, 1)
	first := applyTestWrite(t, a, "key-k", 110, 1)
	applyTestWrite(t, a, "key-l", 120, 1)
	data, err := a.ExportArbiter()
	if err != nil {
		t.Fatalf("ExportArbiter failed: %v", err)
	}
	restored := impl.NewWriteArbiter(testArbiterLimits())
	if err := restored.LoadArbiter(data); err != nil {
		t.Fatalf("LoadArbiter failed: %v", err)
	}
	leader, ok := restored.Leader()
	if !ok || leader.Term != 1 || leader.CandidateID != "replica-0" {
		t.Fatalf("restored leader = %+v/%v, want the term-1 leader", leader, ok)
	}
	for key, want := range map[string]int64{"key-k": 110, "key-l": 120} {
		value, err := restored.Consume(key)
		if err != nil || value.Value != want || value.Epoch != 1 {
			t.Fatalf("restored %s = %+v/%v, want value %d at epoch 1", key, value, err, want)
		}
		if got := restored.AppliedEpoch(key); got != 1 {
			t.Fatalf("restored AppliedEpoch(%s) = %d, want 1", key, got)
		}
	}
	if ballots := restored.BallotsOf(first.ProposalID); len(ballots) != 2 {
		t.Fatalf("restored ballots = %+v, want the two ballots of the first proposal", ballots)
	}
	if epoch := restored.Epoch(); epoch != 3 {
		t.Fatalf("restored Epoch() = %d, want 3", epoch)
	}
	if stats := restored.Stats(); stats.Applied != 2 || stats.Proposals != 2 {
		t.Fatalf("restored stats = %+v, want two applied proposals", stats)
	}
}

func TestLoadArbiterRejectsMalformedManifest(t *testing.T) {
	a := impl.NewWriteArbiter(testArbiterLimits())
	cases := [][]byte{
		nil,
		[]byte("{"),
		[]byte(`{"epoch":7,"replicas":[`),
	}
	for i, data := range cases {
		if err := a.LoadArbiter(data); !errors.Is(err, impl.ErrBadManifest) {
			t.Fatalf("case %d: LoadArbiter error = %v, want ErrBadManifest", i, err)
		}
	}
	if count := a.TrackedKeys(); count != 0 {
		t.Fatalf("TrackedKeys() = %d, want the arbiter untouched by malformed manifests", count)
	}
}

func TestConcurrentDifferentKeysApplyAll(t *testing.T) {
	limits := testArbiterLimits()
	limits.MaxKeys = 16
	a := impl.NewWriteArbiter(limits)
	electTestLeader(t, a, 1)
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			key := fmt.Sprintf("key-%02d", i)
			proposal, err := a.Propose(key, int64(200+i), 1)
			if err != nil {
				errs[i] = err
				return
			}
			if _, err := a.Endorse(proposal.ProposalID, "replica-0"); err != nil {
				errs[i] = err
				return
			}
			if _, err := a.Endorse(proposal.ProposalID, "replica-1"); err != nil {
				errs[i] = err
				return
			}
			_, errs[i] = a.Decide(proposal.ProposalID)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("write %d failed: %v", i, err)
		}
	}
	if count := a.TrackedKeys(); count != workers {
		t.Fatalf("TrackedKeys() = %d, want %d after concurrent distinct keys", count, workers)
	}
	for i := 0; i < workers; i++ {
		key := fmt.Sprintf("key-%02d", i)
		value, ok := a.ValueOf(key)
		if !ok || value.Value != int64(200+i) {
			t.Fatalf("value of %s = %+v/%v, want the applied write", key, value, ok)
		}
	}
	if stats := a.Stats(); stats.Applied != workers {
		t.Fatalf("stats = %+v, want %d applied writes", stats, workers)
	}
}
