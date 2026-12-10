package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-access-review-campaign"
)

func testReviewConfig() impl.Config {
	return impl.Config{
		MaxRoles:     4,
		MaxSubjects:  6,
		MaxGrants:    12,
		MaxCampaigns: 3,
		MaxItems:     12,
		MaxReviewers: 3,
		MaxScan:      32,
	}
}

func newReviewLedger(t *testing.T) *impl.AccessReviewCampaign {
	t.Helper()
	return impl.NewAccessReviewCampaign(testReviewConfig())
}

func mustRole(t *testing.T, ledger *impl.AccessReviewCampaign, role string, rank int32) impl.RoleView {
	t.Helper()
	view, err := ledger.RegisterRole(role, rank)
	if err != nil {
		t.Fatalf("RegisterRole(%s, %d): %v", role, rank, err)
	}
	return view
}

func mustGrant(t *testing.T, ledger *impl.AccessReviewCampaign, subject, role string) impl.GrantReceipt {
	t.Helper()
	receipt, err := ledger.GrantRole(subject, role)
	if err != nil {
		t.Fatalf("GrantRole(%s, %s): %v", subject, role, err)
	}
	checkScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func mustRevoke(t *testing.T, ledger *impl.AccessReviewCampaign, subject, role string) impl.GrantReceipt {
	t.Helper()
	receipt, err := ledger.RevokeRole(subject, role)
	if err != nil {
		t.Fatalf("RevokeRole(%s, %s): %v", subject, role, err)
	}
	checkScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func mustStart(t *testing.T, ledger *impl.AccessReviewCampaign, id, name string, reviewers []string) impl.CampaignView {
	t.Helper()
	view, err := ledger.StartCampaign(id, name, reviewers)
	if err != nil {
		t.Fatalf("StartCampaign(%s): %v", id, err)
	}
	return view
}

func mustAssign(t *testing.T, ledger *impl.AccessReviewCampaign, campaign, subject, role, reviewer string) impl.ItemView {
	t.Helper()
	view, err := ledger.AssignReviewer(campaign, subject, role, reviewer)
	if err != nil {
		t.Fatalf("AssignReviewer(%s, %s, %s, %s): %v", campaign, subject, role, reviewer, err)
	}
	return view
}

func mustDecide(t *testing.T, ledger *impl.AccessReviewCampaign, campaign, subject, role, decision string) impl.DecisionReceipt {
	t.Helper()
	receipt, err := ledger.Decide(campaign, subject, role, decision)
	if err != nil {
		t.Fatalf("Decide(%s, %s, %s, %s): %v", campaign, subject, role, decision, err)
	}
	checkScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func checkScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func wantStrings(t *testing.T, what string, got, want []string) {
	t.Helper()
	if want == nil {
		if len(got) != 0 {
			t.Fatalf("%s = %v, want none", what, got)
		}
		return
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewLedgerReportsEmptyState(t *testing.T) {
	ledger := impl.NewAccessReviewCampaign(testReviewConfig())
	if got := ledger.Config(); got != testReviewConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testReviewConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.RoleCount(); got != 0 {
		t.Fatalf("RoleCount() = %d, want 0", got)
	}
	if got := ledger.Roles(); len(got) != 0 {
		t.Fatalf("Roles() = %v, want none", got)
	}
	if view, ok := ledger.Role("reader"); ok || view.Role != "" {
		t.Fatalf("Role(reader) = %+v/%v, want no role", view, ok)
	}
	if got := ledger.GrantCount(); got != 0 {
		t.Fatalf("GrantCount() = %d, want 0", got)
	}
	if got := ledger.SubjectCount(); got != 0 {
		t.Fatalf("SubjectCount() = %d, want 0", got)
	}
	if got := ledger.EffectiveRoles("alice"); len(got) != 0 {
		t.Fatalf("EffectiveRoles(alice) = %v, want none", got)
	}
	if ledger.HasRole("alice", "reader") {
		t.Fatalf("HasRole(alice, reader) = true, want false")
	}
	if got := ledger.RoleMembers("reader"); len(got) != 0 {
		t.Fatalf("RoleMembers(reader) = %v, want none", got)
	}
	if got := ledger.CampaignCount(); got != 0 {
		t.Fatalf("CampaignCount() = %d, want 0", got)
	}
	if got := ledger.Campaigns(); len(got) != 0 {
		t.Fatalf("Campaigns() = %v, want none", got)
	}
	if view, ok := ledger.Campaign("q4"); ok || view.ID != "" {
		t.Fatalf("Campaign(q4) = %+v/%v, want no campaign", view, ok)
	}
	if got := ledger.PendingItems("q4"); got != 0 {
		t.Fatalf("PendingItems(q4) = %d, want 0", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastDecision(); got != (impl.DecisionReceipt{}) {
		t.Fatalf("LastDecision() = %+v, want zero", got)
	}
	if got := ledger.LastFinalize(); got != (impl.FinalizeReport{}) {
		t.Fatalf("LastFinalize() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newReviewLedger(t)
	mustRole(t, ledger, "reader", 1)
	mustGrant(t, ledger, "alice", "reader")
	original := ledger.Config()
	tightRoles := original
	tightRoles.MaxRoles = 0
	if err := ledger.Configure(tightRoles); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero role bound = %v, want ErrConfig", err)
	}
	tightSubjects := original
	tightSubjects.MaxSubjects = 0
	if err := ledger.Configure(tightSubjects); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero subject bound = %v, want ErrConfig", err)
	}
	tightScan := original
	tightScan.MaxScan = 0
	if err := ledger.Configure(tightScan); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero scan bound = %v, want ErrConfig", err)
	}
	if err := ledger.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	belowRoles := original
	belowRoles.MaxRoles = 0
	if err := ledger.Configure(belowRoles); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the role count = %v, want ErrConfig", err)
	}
	wider := impl.Config{
		MaxRoles:     6,
		MaxSubjects:  8,
		MaxGrants:    20,
		MaxCampaigns: 4,
		MaxItems:     20,
		MaxReviewers: 4,
		MaxScan:      40,
	}
	if err := ledger.Configure(wider); err != nil {
		t.Fatalf("Configure(%+v): %v", wider, err)
	}
	if got := ledger.Config(); got != wider {
		t.Fatalf("Config() = %+v, want %+v", got, wider)
	}
	mustRole(t, ledger, "writer", 2)
	mustGrant(t, ledger, "bob", "writer")
	if got := ledger.GrantCount(); got != 2 {
		t.Fatalf("GrantCount() = %d, want 2", got)
	}
	stats := ledger.Stats()
	if stats.RolesRegistered != 2 || stats.Grants != 2 || stats.Rejected != 5 {
		t.Fatalf("Stats() = %+v, want two roles, two grants and five rejections", stats)
	}
	if got := ledger.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterRoleOrdersByRank(t *testing.T) {
	ledger := newReviewLedger(t)
	writer := mustRole(t, ledger, "writer", 2)
	if writer != (impl.RoleView{Role: "writer", Rank: 2, Members: 0, Revision: 1}) {
		t.Fatalf("RegisterRole(writer) = %+v, want rank 2 at revision 1", writer)
	}
	mustRole(t, ledger, "reader", 1)
	mustRole(t, ledger, "admin", 0)
	want := []impl.RoleView{
		{Role: "admin", Rank: 0, Members: 0, Revision: 3},
		{Role: "reader", Rank: 1, Members: 0, Revision: 2},
		{Role: "writer", Rank: 2, Members: 0, Revision: 1},
	}
	if got := ledger.Roles(); !slices.Equal(got, want) {
		t.Fatalf("Roles() = %+v, want %+v", got, want)
	}
	if got := ledger.RoleCount(); got != 3 {
		t.Fatalf("RoleCount() = %d, want 3", got)
	}
	if view, ok := ledger.Role("reader"); !ok || view.Role != "reader" || view.Rank != 1 {
		t.Fatalf("Role(reader) = %+v/%v, want rank 1", view, ok)
	}
	if _, err := ledger.RegisterRole("reader", 3); !errors.Is(err, impl.ErrDuplicateRole) {
		t.Fatalf("repeated RegisterRole = %v, want ErrDuplicateRole", err)
	}
	if _, err := ledger.RegisterRole("", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterRole with an empty name = %v, want ErrArgument", err)
	}
	if _, err := ledger.RegisterRole("auditor", -1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterRole with a negative rank = %v, want ErrArgument", err)
	}
	small := impl.NewAccessReviewCampaign(impl.Config{
		MaxRoles:     2,
		MaxSubjects:  4,
		MaxGrants:    6,
		MaxCampaigns: 2,
		MaxItems:     6,
		MaxReviewers: 2,
		MaxScan:      16,
	})
	if _, err := small.RegisterRole("a", 1); err != nil {
		t.Fatalf("RegisterRole(a): %v", err)
	}
	if _, err := small.RegisterRole("b", 2); err != nil {
		t.Fatalf("RegisterRole(b): %v", err)
	}
	if _, err := small.RegisterRole("c", 3); !errors.Is(err, impl.ErrRoleLimit) {
		t.Fatalf("RegisterRole past the capacity = %v, want ErrRoleLimit", err)
	}
	stats := ledger.Stats()
	if stats.RolesRegistered != 3 || stats.Rejected != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three roles and three rejections", stats)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestGrantAndRevokeUpdateEffectiveView(t *testing.T) {
	ledger := newReviewLedger(t)
	mustRole(t, ledger, "reader", 1)
	mustRole(t, ledger, "writer", 2)
	first := mustGrant(t, ledger, "alice", "reader")
	if first != (impl.GrantReceipt{
		Subject: "alice", Role: "reader", Active: true, Grants: 1, Members: 1, Scanned: first.Scanned, Revision: 3,
	}) {
		t.Fatalf("GrantRole(alice, reader) = %+v, want the first grant at revision 3", first)
	}
	mustGrant(t, ledger, "alice", "writer")
	mustGrant(t, ledger, "bob", "reader")
	if got := ledger.EffectiveRoles("alice"); !slices.Equal(got, []string{"reader", "writer"}) {
		t.Fatalf("EffectiveRoles(alice) = %v, want reader and writer", got)
	}
	if !ledger.HasRole("alice", "writer") {
		t.Fatalf("HasRole(alice, writer) = false, want true")
	}
	wantStrings(t, "RoleMembers(reader)", ledger.RoleMembers("reader"), []string{"alice", "bob"})
	if view, ok := ledger.Role("reader"); !ok || view.Members != 2 {
		t.Fatalf("Role(reader) = %+v/%v, want two members", view, ok)
	}
	revoked := mustRevoke(t, ledger, "alice", "writer")
	if revoked != (impl.GrantReceipt{
		Subject: "alice", Role: "writer", Active: false, Grants: 2, Members: 0, Scanned: revoked.Scanned, Revision: 6,
	}) {
		t.Fatalf("RevokeRole(alice, writer) = %+v, want the grant withdrawn at revision 6", revoked)
	}
	if got := ledger.EffectiveRoles("alice"); !slices.Equal(got, []string{"reader"}) {
		t.Fatalf("EffectiveRoles(alice) after the revoke = %v, want reader", got)
	}
	if _, err := ledger.RevokeRole("alice", "writer"); !errors.Is(err, impl.ErrNoGrant) {
		t.Fatalf("repeated RevokeRole = %v, want ErrNoGrant", err)
	}
	if got := ledger.EffectiveRoles("ghost"); len(got) != 0 {
		t.Fatalf("EffectiveRoles(ghost) = %v, want none", got)
	}
	if got := ledger.GrantCount(); got != 2 {
		t.Fatalf("GrantCount() = %d, want 2", got)
	}
	if got := ledger.SubjectCount(); got != 2 {
		t.Fatalf("SubjectCount() = %d, want 2", got)
	}
	stats := ledger.Stats()
	if stats.Grants != 3 || stats.Revokes != 1 || stats.Rejected != 1 || stats.ActiveGrants != 2 || stats.Subjects != 2 {
		t.Fatalf("Stats() = %+v, want three grants, one revoke and two active grants", stats)
	}
	if got := ledger.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestStartCampaignListsGrantItems(t *testing.T) {
	ledger := newReviewLedger(t)
	mustRole(t, ledger, "reader", 1)
	mustRole(t, ledger, "writer", 2)
	mustGrant(t, ledger, "alice", "reader")
	mustGrant(t, ledger, "alice", "writer")
	mustGrant(t, ledger, "bob", "reader")
	view := mustStart(t, ledger, "2026Q4", "Q4 access review", []string{"r1", "r2"})
	if view != (impl.CampaignView{
		ID: "2026Q4", Name: "Q4 access review", State: "open", Items: 3, Pending: 3, Reviewers: 2, Revision: 6,
	}) {
		t.Fatalf("StartCampaign = %+v, want three pending items at revision 6", view)
	}
	wantStrings(t, "Campaigns()", ledger.Campaigns(), []string{"2026Q4"})
	want := []impl.ItemView{
		{Campaign: "2026Q4", Subject: "alice", Role: "reader", State: "pending", Revision: 6},
		{Campaign: "2026Q4", Subject: "alice", Role: "writer", State: "pending", Revision: 6},
		{Campaign: "2026Q4", Subject: "bob", Role: "reader", State: "pending", Revision: 6},
	}
	if got := ledger.Items("2026Q4"); !slices.Equal(got, want) {
		t.Fatalf("Items(2026Q4) = %+v, want %+v", got, want)
	}
	if got := ledger.PendingItems("2026Q4"); got != 3 {
		t.Fatalf("PendingItems(2026Q4) = %d, want 3", got)
	}
	if _, err := ledger.StartCampaign("2026Q4", "again", []string{"r1"}); !errors.Is(err, impl.ErrDuplicateCampaign) {
		t.Fatalf("repeated StartCampaign = %v, want ErrDuplicateCampaign", err)
	}
	if _, err := ledger.StartCampaign("", "nameless", []string{"r1"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("StartCampaign with an empty identifier = %v, want ErrArgument", err)
	}
	stats := ledger.Stats()
	if stats.Campaigns != 1 || stats.Items != 3 || stats.Rejected != 2 || stats.OpenCampaigns != 1 || stats.PendingItems != 3 {
		t.Fatalf("Stats() = %+v, want one campaign with three pending items", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAssignReviewerFillsQueue(t *testing.T) {
	ledger := newReviewLedger(t)
	mustRole(t, ledger, "reader", 1)
	mustGrant(t, ledger, "alice", "reader")
	mustGrant(t, ledger, "bob", "reader")
	mustStart(t, ledger, "q4", "Q4", []string{"r1", "r2"})
	assigned := mustAssign(t, ledger, "q4", "alice", "reader", "r1")
	if assigned != (impl.ItemView{
		Campaign: "q4", Subject: "alice", Role: "reader", State: "pending", Reviewer: "r1", Revision: 5,
	}) {
		t.Fatalf("AssignReviewer(alice) = %+v, want reviewer r1 at revision 5", assigned)
	}
	queue := ledger.ReviewerQueue("r1")
	if len(queue) != 1 || queue[0].Subject != "alice" || queue[0].Reviewer != "r1" {
		t.Fatalf("ReviewerQueue(r1) = %+v, want the alice item", queue)
	}
	if load, ok := ledger.ReviewerLoad("r1"); !ok || load != (impl.ReviewerLoad{
		Reviewer: "r1", Assigned: 1, Pending: 1, Decided: 0, Revision: 5,
	}) {
		t.Fatalf("ReviewerLoad(r1) = %+v/%v, want one pending item", load, ok)
	}
	mustAssign(t, ledger, "q4", "bob", "reader", "r2")
	if got := ledger.ReviewerQueue("r2"); len(got) != 1 || got[0].Subject != "bob" {
		t.Fatalf("ReviewerQueue(r2) = %+v, want the bob item", got)
	}
	if _, err := ledger.AssignReviewer("q4", "alice", "reader", "r2"); !errors.Is(err, impl.ErrItemAssigned) {
		t.Fatalf("repeated assignment = %v, want ErrItemAssigned", err)
	}
	if _, err := ledger.AssignReviewer("q4", "carol", "reader", "r1"); !errors.Is(err, impl.ErrItemNotFound) {
		t.Fatalf("assignment of an unknown item = %v, want ErrItemNotFound", err)
	}
	if _, err := ledger.AssignReviewer("q4", "alice", "reader", "ghost"); !errors.Is(err, impl.ErrItemAssigned) && !errors.Is(err, impl.ErrUnknownReviewer) {
		t.Fatalf("assignment to an unknown reviewer = %v, want ErrUnknownReviewer", err)
	}
	if got := ledger.PendingItems("q4"); got != 2 {
		t.Fatalf("PendingItems(q4) = %d, want 2", got)
	}
	stats := ledger.Stats()
	if stats.Decisions != 0 || stats.Rejected != 3 || stats.PendingItems != 2 {
		t.Fatalf("Stats() = %+v, want three rejections and no decisions", stats)
	}
	if got := ledger.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDecideCertifyKeepsGrantOnFinalize(t *testing.T) {
	ledger := newReviewLedger(t)
	mustRole(t, ledger, "reader", 1)
	mustRole(t, ledger, "writer", 2)
	mustGrant(t, ledger, "alice", "reader")
	mustGrant(t, ledger, "bob", "writer")
	mustStart(t, ledger, "q4", "Q4", []string{"r1", "r2"})
	mustAssign(t, ledger, "q4", "alice", "reader", "r1")
	mustAssign(t, ledger, "q4", "bob", "writer", "r2")
	first := mustDecide(t, ledger, "q4", "alice", "reader", "certify")
	if first.State != "certified" || first.Pending != 1 || first.Certified != 1 || first.Revoked != 0 {
		t.Fatalf("Decide(alice, certify) = %+v, want one certification with one item pending", first)
	}
	second := mustDecide(t, ledger, "q4", "bob", "writer", "certify")
	if second.State != "certified" || second.Pending != 0 || second.Certified != 2 {
		t.Fatalf("Decide(bob, certify) = %+v, want both items certified", second)
	}
	if got := ledger.PendingItems("q4"); got != 0 {
		t.Fatalf("PendingItems(q4) = %d, want 0", got)
	}
	report, err := ledger.FinalizeCampaign("q4")
	if err != nil {
		t.Fatalf("FinalizeCampaign(q4): %v", err)
	}
	checkScan(t, report.Scanned, ledger.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.FinalizeReport{
		Campaign: "q4", State: "finalized", Items: 2, Certified: 2, Revoked: 0, Expired: 0, Pending: 0, GrantsRevoked: 0, Revision: 10,
	}) {
		t.Fatalf("FinalizeCampaign(q4) = %+v, want two certifications at revision 10", report)
	}
	if view, ok := ledger.Campaign("q4"); !ok || view.State != "finalized" || view.Certified != 2 {
		t.Fatalf("Campaign(q4) = %+v/%v, want a finalized campaign", view, ok)
	}
	wantStrings(t, "EffectiveRoles(alice)", ledger.EffectiveRoles("alice"), []string{"reader"})
	wantStrings(t, "EffectiveRoles(bob)", ledger.EffectiveRoles("bob"), []string{"writer"})
	wantStrings(t, "RoleMembers(reader)", ledger.RoleMembers("reader"), []string{"alice"})
	if _, err := ledger.FinalizeCampaign("q4"); !errors.Is(err, impl.ErrCampaignFinalized) {
		t.Fatalf("repeated finalization = %v, want ErrCampaignFinalized", err)
	}
	stats := ledger.Stats()
	if stats.Decisions != 2 || stats.Certifies != 2 || stats.Finalizes != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want two certifications and one finalization", stats)
	}
	if got := ledger.Generation(); got != 10 {
		t.Fatalf("Generation() = %d, want 10", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestExpireCampaignMarksPendingItems(t *testing.T) {
	ledger := newReviewLedger(t)
	mustRole(t, ledger, "reader", 1)
	mustGrant(t, ledger, "alice", "reader")
	mustGrant(t, ledger, "bob", "reader")
	mustGrant(t, ledger, "carol", "reader")
	mustStart(t, ledger, "q4", "Q4", []string{"r1", "r2", "r3"})
	mustAssign(t, ledger, "q4", "alice", "reader", "r1")
	mustAssign(t, ledger, "q4", "bob", "reader", "r2")
	mustAssign(t, ledger, "q4", "carol", "reader", "r3")
	mustDecide(t, ledger, "q4", "alice", "reader", "certify")
	report, err := ledger.ExpireCampaign("q4")
	if err != nil {
		t.Fatalf("ExpireCampaign(q4): %v", err)
	}
	checkScan(t, report.Scanned, ledger.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.ExpireReport{
		Campaign: "q4", Expired: 2, Pending: 0, Certified: 1, Revoked: 0, Revision: 10,
	}) {
		t.Fatalf("ExpireCampaign(q4) = %+v, want two expired items at revision 10", report)
	}
	if view, ok := ledger.Item("q4", "bob", "reader"); !ok || view.State != "expired" {
		t.Fatalf("Item(bob) = %+v/%v, want the item expired", view, ok)
	}
	if view, ok := ledger.Item("q4", "carol", "reader"); !ok || view.State != "expired" {
		t.Fatalf("Item(carol) = %+v/%v, want the item expired", view, ok)
	}
	if view, ok := ledger.Item("q4", "alice", "reader"); !ok || view.State != "certified" {
		t.Fatalf("Item(alice) = %+v/%v, want the item certified", view, ok)
	}
	if view, ok := ledger.Campaign("q4"); !ok || view.Expired != 2 || view.Pending != 0 || view.Certified != 1 {
		t.Fatalf("Campaign(q4) = %+v/%v, want two expired items", view, ok)
	}
	again, err := ledger.ExpireCampaign("q4")
	if err != nil {
		t.Fatalf("repeated ExpireCampaign(q4): %v", err)
	}
	again.Scanned = 0
	if again.Expired != 0 || again.Pending != 0 {
		t.Fatalf("repeated ExpireCampaign(q4) = %+v, want no further expiries", again)
	}
	stats := ledger.Stats()
	if stats.Expires != 2 {
		t.Fatalf("Stats() = %+v, want two expiry passes", stats)
	}
	if got := ledger.Generation(); got != 11 {
		t.Fatalf("Generation() = %d, want 11", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectUnknownCampaignAndItem(t *testing.T) {
	ledger := newReviewLedger(t)
	mustRole(t, ledger, "reader", 1)
	mustGrant(t, ledger, "alice", "reader")
	mustStart(t, ledger, "q4", "Q4", []string{"r1"})
	before := ledger.Generation()
	if _, err := ledger.AssignReviewer("nope", "alice", "reader", "r1"); !errors.Is(err, impl.ErrUnknownCampaign) {
		t.Fatalf("assignment in an unknown campaign = %v, want ErrUnknownCampaign", err)
	}
	if _, err := ledger.Decide("nope", "alice", "reader", "certify"); !errors.Is(err, impl.ErrUnknownCampaign) {
		t.Fatalf("decision in an unknown campaign = %v, want ErrUnknownCampaign", err)
	}
	if _, err := ledger.ExpireCampaign("nope"); !errors.Is(err, impl.ErrUnknownCampaign) {
		t.Fatalf("expiry of an unknown campaign = %v, want ErrUnknownCampaign", err)
	}
	if _, err := ledger.FinalizeCampaign("nope"); !errors.Is(err, impl.ErrUnknownCampaign) {
		t.Fatalf("finalization of an unknown campaign = %v, want ErrUnknownCampaign", err)
	}
	if _, err := ledger.AssignReviewer("q4", "bob", "reader", "r1"); !errors.Is(err, impl.ErrItemNotFound) {
		t.Fatalf("assignment of an absent item = %v, want ErrItemNotFound", err)
	}
	if view, ok := ledger.Item("q4", "bob", "reader"); ok || view.State != "" {
		t.Fatalf("Item(bob) = %+v/%v, want no item", view, ok)
	}
	if got := ledger.Items("nope"); len(got) != 0 {
		t.Fatalf("Items(nope) = %+v, want none", got)
	}
	if got := ledger.PendingItems("nope"); got != 0 {
		t.Fatalf("PendingItems(nope) = %d, want 0", got)
	}
	if got := ledger.Generation(); got != before {
		t.Fatalf("Generation() = %d after rejected calls, want %d", got, before)
	}
	if got := ledger.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectDuplicateDecisionAndFinalize(t *testing.T) {
	ledger := newReviewLedger(t)
	mustRole(t, ledger, "reader", 1)
	mustGrant(t, ledger, "alice", "reader")
	mustGrant(t, ledger, "bob", "reader")
	mustStart(t, ledger, "q4", "Q4", []string{"r1", "r2"})
	mustAssign(t, ledger, "q4", "alice", "reader", "r1")
	mustAssign(t, ledger, "q4", "bob", "reader", "r2")
	mustDecide(t, ledger, "q4", "alice", "reader", "certify")
	if _, err := ledger.Decide("q4", "alice", "reader", "certify"); !errors.Is(err, impl.ErrItemDecided) {
		t.Fatalf("repeated decision = %v, want ErrItemDecided", err)
	}
	if _, err := ledger.Decide("q4", "alice", "reader", "revoke"); !errors.Is(err, impl.ErrItemDecided) {
		t.Fatalf("decision after certification = %v, want ErrItemDecided", err)
	}
	report, err := ledger.FinalizeCampaign("q4")
	if err != nil {
		t.Fatalf("FinalizeCampaign(q4): %v", err)
	}
	if report.State != "finalized" || report.Certified != 1 {
		t.Fatalf("FinalizeCampaign(q4) = %+v, want one certification carried into the final state", report)
	}
	if _, err := ledger.Decide("q4", "bob", "reader", "certify"); !errors.Is(err, impl.ErrCampaignFinalized) {
		t.Fatalf("decision after finalization = %v, want ErrCampaignFinalized", err)
	}
	if _, err := ledger.FinalizeCampaign("q4"); !errors.Is(err, impl.ErrCampaignFinalized) {
		t.Fatalf("repeated finalization = %v, want ErrCampaignFinalized", err)
	}
	if got := ledger.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadArgumentsAndUnknownSubjects(t *testing.T) {
	ledger := newReviewLedger(t)
	if _, err := ledger.RegisterRole("", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterRole with an empty name = %v, want ErrArgument", err)
	}
	if _, err := ledger.GrantRole("", "reader"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("GrantRole with an empty subject = %v, want ErrArgument", err)
	}
	mustRole(t, ledger, "reader", 1)
	if _, err := ledger.GrantRole("alice", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("GrantRole with an empty role = %v, want ErrArgument", err)
	}
	if _, err := ledger.GrantRole("alice", "ghost"); !errors.Is(err, impl.ErrUnknownRole) {
		t.Fatalf("GrantRole for an unknown role = %v, want ErrUnknownRole", err)
	}
	if _, err := ledger.RevokeRole("alice", "reader"); !errors.Is(err, impl.ErrNoGrant) {
		t.Fatalf("RevokeRole without a grant = %v, want ErrNoGrant", err)
	}
	if _, err := ledger.RevokeRole("ghost", "reader"); !errors.Is(err, impl.ErrUnknownSubject) {
		t.Fatalf("RevokeRole for an unknown subject = %v, want ErrUnknownSubject", err)
	}
	mustGrant(t, ledger, "alice", "reader")
	if _, err := ledger.StartCampaign("", "nameless", []string{"r1"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("StartCampaign with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.StartCampaign("q4", "no reviewers", nil); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("StartCampaign without reviewers = %v, want ErrArgument", err)
	}
	if _, err := ledger.StartCampaign("q4", "duplicate reviewers", []string{"r1", "r1"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("StartCampaign with a duplicate reviewer = %v, want ErrArgument", err)
	}
	if _, err := ledger.StartCampaign("q4", "too many reviewers", []string{"r1", "r2", "r3", "r4"}); !errors.Is(err, impl.ErrReviewerLimit) {
		t.Fatalf("StartCampaign past the reviewer capacity = %v, want ErrReviewerLimit", err)
	}
	stats := ledger.Stats()
	if stats.Rejected != 10 || stats.Campaigns != 0 {
		t.Fatalf("Stats() = %+v, want ten rejections and no campaign", stats)
	}
	if got := ledger.GrantCount(); got != 1 {
		t.Fatalf("GrantCount() = %d, want the accepted grant unchanged", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRoleSubjectAndGrantQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxRoles:     2,
		MaxSubjects:  3,
		MaxGrants:    3,
		MaxCampaigns: 2,
		MaxItems:     5,
		MaxReviewers: 3,
		MaxScan:      32,
	}
	ledger := impl.NewAccessReviewCampaign(cfg)
	mustRole(t, ledger, "r1", 1)
	mustRole(t, ledger, "r2", 2)
	if _, err := ledger.RegisterRole("r3", 3); !errors.Is(err, impl.ErrRoleLimit) {
		t.Fatalf("RegisterRole past the role capacity = %v, want ErrRoleLimit", err)
	}
	mustGrant(t, ledger, "s1", "r1")
	mustGrant(t, ledger, "s2", "r1")
	mustGrant(t, ledger, "s3", "r1")
	if _, err := ledger.GrantRole("s4", "r1"); !errors.Is(err, impl.ErrSubjectLimit) {
		t.Fatalf("GrantRole past the subject capacity = %v, want ErrSubjectLimit", err)
	}
	if _, err := ledger.GrantRole("s1", "r2"); !errors.Is(err, impl.ErrGrantLimit) {
		t.Fatalf("GrantRole past the grant capacity = %v, want ErrGrantLimit", err)
	}
	wider := cfg
	wider.MaxSubjects = 4
	wider.MaxGrants = 6
	if err := ledger.Configure(wider); err != nil {
		t.Fatalf("Configure(%+v): %v", wider, err)
	}
	mustGrant(t, ledger, "s4", "r1")
	mustGrant(t, ledger, "s1", "r2")
	if got := ledger.GrantCount(); got != 5 {
		t.Fatalf("GrantCount() = %d, want 5", got)
	}
	if got := ledger.SubjectCount(); got != 4 {
		t.Fatalf("SubjectCount() = %d, want 4", got)
	}
	stats := ledger.Stats()
	if stats.Rejected != 3 || stats.ActiveGrants != 5 || stats.Subjects != 4 {
		t.Fatalf("Stats() = %+v, want three rejections and five active grants", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCampaignItemBudgetAndReviewerBound(t *testing.T) {
	cfg := impl.Config{
		MaxRoles:     2,
		MaxSubjects:  6,
		MaxGrants:    8,
		MaxCampaigns: 2,
		MaxItems:     3,
		MaxReviewers: 2,
		MaxScan:      32,
	}
	ledger := impl.NewAccessReviewCampaign(cfg)
	mustRole(t, ledger, "reader", 1)
	mustGrant(t, ledger, "alice", "reader")
	mustGrant(t, ledger, "bob", "reader")
	mustGrant(t, ledger, "carol", "reader")
	mustGrant(t, ledger, "dave", "reader")
	if _, err := ledger.StartCampaign("q1", "too wide", []string{"r1"}); !errors.Is(err, impl.ErrItemLimit) {
		t.Fatalf("StartCampaign past the item budget = %v, want ErrItemLimit", err)
	}
	if got := ledger.CampaignCount(); got != 0 {
		t.Fatalf("CampaignCount() = %d, want no campaign after a rejected start", got)
	}
	mustRevoke(t, ledger, "dave", "reader")
	first := mustStart(t, ledger, "q1", "first", []string{"r1"})
	if first.Items != 3 || first.Pending != 3 {
		t.Fatalf("StartCampaign(q1) = %+v, want three pending items", first)
	}
	if _, err := ledger.StartCampaign("q1b", "too many reviewers", []string{"r1", "r2", "r3"}); !errors.Is(err, impl.ErrReviewerLimit) {
		t.Fatalf("StartCampaign past the reviewer bound = %v, want ErrReviewerLimit", err)
	}
	second := mustStart(t, ledger, "q2", "second", []string{"r1", "r2"})
	if second.Items != 3 {
		t.Fatalf("StartCampaign(q2) = %+v, want three items", second)
	}
	if _, err := ledger.StartCampaign("q3", "third", []string{"r1"}); !errors.Is(err, impl.ErrCampaignLimit) {
		t.Fatalf("StartCampaign past the campaign capacity = %v, want ErrCampaignLimit", err)
	}
	wantStrings(t, "Campaigns()", ledger.Campaigns(), []string{"q1", "q2"})
	if got := ledger.PendingItems("q2"); got != 3 {
		t.Fatalf("PendingItems(q2) = %d, want 3", got)
	}
	stats := ledger.Stats()
	if stats.Campaigns != 2 || stats.Items != 6 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want two campaigns over six items and three rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsCampaign(t *testing.T) {
	source := newReviewLedger(t)
	mustRole(t, source, "reader", 1)
	mustRole(t, source, "writer", 2)
	mustGrant(t, source, "alice", "reader")
	mustGrant(t, source, "alice", "writer")
	mustGrant(t, source, "bob", "reader")
	mustStart(t, source, "q4", "Q4", []string{"r1", "r2"})
	mustAssign(t, source, "q4", "alice", "reader", "r1")
	mustAssign(t, source, "q4", "bob", "reader", "r2")
	mustDecide(t, source, "q4", "alice", "reader", "certify")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewAccessReviewCampaign(impl.Config{
		MaxRoles:     8,
		MaxSubjects:  10,
		MaxGrants:    20,
		MaxCampaigns: 4,
		MaxItems:     20,
		MaxReviewers: 4,
		MaxScan:      40,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testReviewConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testReviewConfig())
	}
	if got := fresh.Generation(); got != source.Generation() {
		t.Fatalf("Generation() after restore = %d, want %d", got, source.Generation())
	}
	if view, ok := fresh.Campaign("q4"); !ok || view.State != "open" || view.Items != 3 || view.Pending != 2 || view.Certified != 1 {
		t.Fatalf("Campaign(q4) after restore = %+v/%v, want the open campaign", view, ok)
	}
	wantStrings(t, "EffectiveRoles(alice)", fresh.EffectiveRoles("alice"), []string{"reader", "writer"})
	wantStrings(t, "RoleMembers(reader)", fresh.RoleMembers("reader"), []string{"alice", "bob"})
	if view, ok := fresh.Item("q4", "alice", "reader"); !ok || view.State != "certified" || view.Reviewer != "r1" {
		t.Fatalf("Item(alice) after restore = %+v/%v, want the certified item", view, ok)
	}
	receipt := mustDecide(t, fresh, "q4", "bob", "reader", "certify")
	if receipt.Certified != 2 || receipt.Pending != 0 {
		t.Fatalf("Decide(bob) after restore = %+v, want the last pending item certified", receipt)
	}
	report, err := fresh.FinalizeCampaign("q4")
	if err != nil {
		t.Fatalf("FinalizeCampaign(q4) after restore: %v", err)
	}
	if report.State != "finalized" || report.Certified != 2 {
		t.Fatalf("FinalizeCampaign(q4) after restore = %+v, want two certifications", report)
	}
	wantStrings(t, "EffectiveRoles(bob)", fresh.EffectiveRoles("bob"), []string{"reader"})
	for i, payload := range [][]byte{nil, []byte("not-a-review-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := fresh.Campaign("q4"); !ok || view.State != "finalized" || view.Certified != 2 {
			t.Fatalf("Campaign(q4) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConcurrentAssignmentsOnDistinctItems(t *testing.T) {
	cfg := testReviewConfig()
	cfg.MaxReviewers = 6
	ledger := impl.NewAccessReviewCampaign(cfg)
	mustRole(t, ledger, "reader", 1)
	subjects := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	for _, subject := range subjects {
		mustGrant(t, ledger, subject, "reader")
	}
	mustStart(t, ledger, "q4", "Q4", []string{"r0", "r1", "r2", "r3", "r4", "r5"})
	var wg sync.WaitGroup
	failures := make(chan error, len(subjects))
	for i, subject := range subjects {
		wg.Add(1)
		go func(subject string, reviewer string) {
			defer wg.Done()
			if _, err := ledger.AssignReviewer("q4", subject, "reader", reviewer); err != nil {
				failures <- err
			}
		}(subject, []string{"r0", "r1", "r2", "r3", "r4", "r5"}[i])
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("AssignReviewer: %v", err)
	}
	for i, subject := range subjects {
		reviewer := []string{"r0", "r1", "r2", "r3", "r4", "r5"}[i]
		view, ok := ledger.Item("q4", subject, "reader")
		if !ok || view.Reviewer != reviewer || view.State != "pending" {
			t.Fatalf("Item(%s) = %+v/%v, want reviewer %s", subject, view, ok, reviewer)
		}
		if queue := ledger.ReviewerQueue(reviewer); len(queue) != 1 || queue[0].Subject != subject {
			t.Fatalf("ReviewerQueue(%s) = %+v, want the %s item", reviewer, queue, subject)
		}
	}
	if got := ledger.PendingItems("q4"); got != 6 {
		t.Fatalf("PendingItems(q4) = %d, want 6", got)
	}
	stats := ledger.Stats()
	if stats.Rejected != 0 || stats.PendingItems != 6 {
		t.Fatalf("Stats() = %+v, want no rejections over six pending items", stats)
	}
	if got := ledger.Generation(); got != 14 {
		t.Fatalf("Generation() = %d, want 14", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
