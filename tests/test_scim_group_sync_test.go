package task

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-scim-group-sync"
)

func syncGroupConfig(maxGroups, maxPerGroup, maxLinks int) impl.Config {
	return impl.Config{
		MaxGroups:            maxGroups,
		MaxPerGroup:          maxPerGroup,
		MaxMemberLinks:       maxLinks,
		RetentionGenerations: 2,
		SweepBudget:          16,
	}
}

func syncMember(i int) string {
	return fmt.Sprintf("member-%02d", i)
}

func mustRegisterSyncGroup(t *testing.T, index *impl.GroupSyncIndex, groupID, displayName string, at int64) impl.GroupRecord {
	t.Helper()
	record, err := index.RegisterGroup(groupID, displayName, at)
	if err != nil {
		t.Fatalf("RegisterGroup(%q, %q, %d) failed: %v", groupID, displayName, at, err)
	}
	return record
}

func mustSyncGroupMembers(t *testing.T, index *impl.GroupSyncIndex, groupID string, version uint32, members []string, at int64) impl.SyncResult {
	t.Helper()
	result, err := index.SyncGroup(groupID, version, members, at)
	if err != nil {
		t.Fatalf("SyncGroup(%q, %d, %v, %d) failed: %v", groupID, version, members, at, err)
	}
	return result
}

func memberIDs(records []impl.MemberRecord) []string {
	out := make([]string, 0, len(records))
	for _, record := range records {
		out = append(out, record.MemberID)
	}
	return out
}

func TestNewGroupSyncIndexNormalizesConfig(t *testing.T) {
	index := impl.NewGroupSyncIndex(impl.Config{})
	want := impl.Config{
		MaxGroups:            50000,
		MaxPerGroup:          4096,
		MaxMemberLinks:       200000,
		RetentionGenerations: 2,
		SweepBudget:          256,
	}
	if got := index.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if got := index.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1 for a fresh index", got)
	}
	if got := index.GroupCount(); got != 0 {
		t.Fatalf("GroupCount() = %d, want 0", got)
	}
	if got := index.MemberLinkCount(); got != 0 {
		t.Fatalf("MemberLinkCount() = %d, want 0", got)
	}
	if got := index.Sequence(); got != 0 {
		t.Fatalf("Sequence() = %d, want 0", got)
	}
	wantSummary := impl.IndexSummary{Groups: 0, Members: 0, Links: 0, Active: 0, Deactivated: 0, Generation: 1}
	if got := index.IndexSummary(); got != wantSummary {
		t.Fatalf("IndexSummary() = %+v, want %+v", got, wantSummary)
	}
	if err := index.Configure(impl.Config{MaxGroups: 32, MaxPerGroup: 4, MaxMemberLinks: 16, RetentionGenerations: 1, SweepBudget: 4}); err != nil {
		t.Fatalf("Configure(valid) = %v, want nil", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	index := impl.NewGroupSyncIndex(syncGroupConfig(32, 4, 16))
	base := index.Config()
	invalid := []impl.Config{
		{MaxGroups: 0, MaxPerGroup: 4, MaxMemberLinks: 16, RetentionGenerations: 1, SweepBudget: 4},
		{MaxGroups: 200001, MaxPerGroup: 4, MaxMemberLinks: 16, RetentionGenerations: 1, SweepBudget: 4},
		{MaxGroups: 32, MaxPerGroup: 0, MaxMemberLinks: 16, RetentionGenerations: 1, SweepBudget: 4},
		{MaxGroups: 32, MaxPerGroup: 70000, MaxMemberLinks: 16, RetentionGenerations: 1, SweepBudget: 4},
		{MaxGroups: 32, MaxPerGroup: 32, MaxMemberLinks: 16, RetentionGenerations: 1, SweepBudget: 4},
		{MaxGroups: 32, MaxPerGroup: 4, MaxMemberLinks: 0, RetentionGenerations: 1, SweepBudget: 4},
		{MaxGroups: 32, MaxPerGroup: 4, MaxMemberLinks: 16, RetentionGenerations: 0, SweepBudget: 4},
		{MaxGroups: 32, MaxPerGroup: 4, MaxMemberLinks: 16, RetentionGenerations: 1, SweepBudget: 0},
	}
	for i, cfg := range invalid {
		if err := index.Configure(cfg); !errors.Is(err, impl.ErrBadConfig) {
			t.Fatalf("Configure(invalid %d) = %v, want ErrBadConfig", i, err)
		}
		if got := index.Config(); got != base {
			t.Fatalf("Config() after invalid %d = %+v, want %+v", i, got, base)
		}
	}
	if got := index.Generation(); got != 1 {
		t.Fatalf("Generation() after rejected bounds = %d, want 1", got)
	}
	if got := index.RotateGeneration(); got != 2 {
		t.Fatalf("RotateGeneration() = %d, want 2", got)
	}
}

func TestConfigureRejectsLimitsBelowUsage(t *testing.T) {
	index := impl.NewGroupSyncIndex(syncGroupConfig(8, 8, 16))
	mustRegisterSyncGroup(t, index, "group-1", "Team One", 1)
	mustRegisterSyncGroup(t, index, "group-2", "Team Two", 2)
	mustSyncGroupMembers(t, index, "group-1", 1, []string{syncMember(1), syncMember(2)}, 3)

	if err := index.Configure(impl.Config{MaxGroups: 1, MaxPerGroup: 8, MaxMemberLinks: 16, RetentionGenerations: 1, SweepBudget: 4}); !errors.Is(err, impl.ErrBudgetBelowUsage) {
		t.Fatalf("Configure(group ceiling below usage) = %v, want ErrBudgetBelowUsage", err)
	}
	if err := index.Configure(impl.Config{MaxGroups: 8, MaxPerGroup: 1, MaxMemberLinks: 1, RetentionGenerations: 1, SweepBudget: 4}); !errors.Is(err, impl.ErrBudgetBelowUsage) {
		t.Fatalf("Configure(link ceiling below usage) = %v, want ErrBudgetBelowUsage", err)
	}
	if got := index.GroupCount(); got != 2 {
		t.Fatalf("GroupCount() after rejected bounds = %d, want 2", got)
	}
	if got := index.MemberLinkCount(); got != 2 {
		t.Fatalf("MemberLinkCount() after rejected bounds = %d, want 2", got)
	}
	if got := index.Config(); got != (impl.Config{MaxGroups: 8, MaxPerGroup: 8, MaxMemberLinks: 16, RetentionGenerations: 2, SweepBudget: 16}) {
		t.Fatalf("Config() after rejected bounds = %+v, want the original bounds", got)
	}
}

func TestRegisterGroupAssignsIdentity(t *testing.T) {
	index := impl.NewGroupSyncIndex(syncGroupConfig(16, 4, 32))
	first := mustRegisterSyncGroup(t, index, "group-1", "Team One", 10)
	wantFirst := impl.GroupRecord{
		GroupID:     "group-1",
		DisplayName: "Team One",
		State:       impl.GroupActive,
		Version:     1,
		Members:     0,
		Sequence:    1,
		CreatedAt:   10,
		SyncedAt:    0,
	}
	if first != wantFirst {
		t.Fatalf("first registration = %+v, want %+v", first, wantFirst)
	}
	second := mustRegisterSyncGroup(t, index, "group-2", "Team Two", 11)
	if second.Sequence != 2 || second.CreatedAt != 11 || second.Version != 1 {
		t.Fatalf("second registration = %+v, want sequence 2 at 11", second)
	}
	stored, ok := index.Group("group-1")
	if !ok || stored != wantFirst {
		t.Fatalf("Group(group-1) = %+v/%v, want %+v", stored, ok, wantFirst)
	}
	groups := index.Groups()
	if len(groups) != 2 || groups[0].GroupID != "group-1" || groups[1].GroupID != "group-2" {
		t.Fatalf("Groups() = %+v, want both groups in registration order", groups)
	}
	recent := index.RecentGroups(1)
	if len(recent) != 1 || recent[0].GroupID != "group-2" {
		t.Fatalf("RecentGroups(1) = %+v, want group-2", recent)
	}
	if got := index.GroupCount(); got != 2 {
		t.Fatalf("GroupCount() = %d, want 2", got)
	}
	if got := index.Sequence(); got != 2 {
		t.Fatalf("Sequence() = %d, want 2", got)
	}
	wantSummary := impl.IndexSummary{Groups: 2, Members: 0, Links: 0, Active: 2, Deactivated: 0, Generation: 1}
	if got := index.IndexSummary(); got != wantSummary {
		t.Fatalf("IndexSummary() = %+v, want %+v", got, wantSummary)
	}
	if stats := index.Stats(); stats.Registered != 2 || stats.Groups != 2 || stats.Sequence != 2 {
		t.Fatalf("Stats() = %+v, want two registrations", stats)
	}
}

func TestSyncGroupReplacesMembership(t *testing.T) {
	index := impl.NewGroupSyncIndex(syncGroupConfig(16, 8, 32))
	mustRegisterSyncGroup(t, index, "group-1", "Team One", 5)
	first := mustSyncGroupMembers(t, index, "group-1", 1, []string{syncMember(1), syncMember(2), syncMember(3)}, 20)
	wantFirst := impl.SyncResult{GroupID: "group-1", Version: 2, Added: 3, Removed: 0, Unchanged: 0, Members: 3, Sequence: 2}
	if first != wantFirst {
		t.Fatalf("first sync = %+v, want %+v", first, wantFirst)
	}
	group, ok := index.Group("group-1")
	if !ok || group.Version != 2 || group.Members != 3 || group.SyncedAt != 20 {
		t.Fatalf("Group(group-1) = %+v/%v, want version 2 with three members synced at 20", group, ok)
	}
	records := index.GroupMembers("group-1")
	if got := memberIDs(records); len(got) != 3 || got[0] != syncMember(1) || got[1] != syncMember(2) || got[2] != syncMember(3) {
		t.Fatalf("GroupMembers(group-1) = %v, want three sorted member links", got)
	}
	for _, record := range records {
		if record.GroupID != "group-1" || record.Version != 2 || record.AddedAt != 20 {
			t.Fatalf("member link = %+v, want group-1 at version 2 added at 20", record)
		}
	}
	if got := index.MemberGroups(syncMember(2)); len(got) != 1 || got[0] != "group-1" {
		t.Fatalf("MemberGroups(member-02) = %v, want [group-1]", got)
	}
	wantSummary := impl.IndexSummary{Groups: 1, Members: 3, Links: 3, Active: 1, Deactivated: 0, Generation: 1}
	if got := index.IndexSummary(); got != wantSummary {
		t.Fatalf("IndexSummary() = %+v, want %+v", got, wantSummary)
	}

	second := mustSyncGroupMembers(t, index, "group-1", 2, []string{syncMember(2), syncMember(3), syncMember(4)}, 30)
	wantSecond := impl.SyncResult{GroupID: "group-1", Version: 3, Added: 1, Removed: 1, Unchanged: 2, Members: 3, Sequence: 3}
	if second != wantSecond {
		t.Fatalf("second sync = %+v, want %+v", second, wantSecond)
	}
	if got := memberIDs(index.GroupMembers("group-1")); len(got) != 3 || got[0] != syncMember(2) || got[1] != syncMember(3) || got[2] != syncMember(4) {
		t.Fatalf("GroupMembers(group-1) after second sync = %v, want member-02, member-03, member-04", got)
	}
	if got := index.MemberGroups(syncMember(1)); len(got) != 0 {
		t.Fatalf("MemberGroups(member-01) after removal = %v, want empty", got)
	}
	stats := index.Stats()
	if stats.Synced != 2 || stats.Added != 4 || stats.Removed != 1 || stats.Links != 3 {
		t.Fatalf("Stats() = %+v, want two syncs, four adds, one removal and three links", stats)
	}
}

func TestAddAndRemoveMemberUpdatesIndex(t *testing.T) {
	index := impl.NewGroupSyncIndex(syncGroupConfig(16, 4, 32))
	mustRegisterSyncGroup(t, index, "group-1", "Team One", 7)
	link, err := index.AddMember("group-1", syncMember(1), 9)
	if err != nil {
		t.Fatalf("AddMember(group-1, member-01): %v", err)
	}
	wantLink := impl.MemberRecord{GroupID: "group-1", MemberID: syncMember(1), Version: 2, AddedAt: 9}
	if link != wantLink {
		t.Fatalf("AddMember() = %+v, want %+v", link, wantLink)
	}
	group, ok := index.Group("group-1")
	if !ok || group.Version != 2 || group.Members != 1 {
		t.Fatalf("Group(group-1) = %+v/%v, want version 2 with one member", group, ok)
	}
	if _, err := index.AddMember("group-1", syncMember(1), 10); !errors.Is(err, impl.ErrMemberExists) {
		t.Fatalf("duplicate AddMember() = %v, want ErrMemberExists", err)
	}
	if _, err := index.AddMember("group-1", syncMember(2), 11); err != nil {
		t.Fatalf("AddMember(group-1, member-02): %v", err)
	}
	if err := index.RemoveMember("group-1", syncMember(1)); err != nil {
		t.Fatalf("RemoveMember(group-1, member-01): %v", err)
	}
	group, ok = index.Group("group-1")
	if !ok || group.Version != 4 || group.Members != 1 {
		t.Fatalf("Group(group-1) after removal = %+v/%v, want version 4 with one member", group, ok)
	}
	if got := index.MemberGroups(syncMember(1)); len(got) != 0 {
		t.Fatalf("MemberGroups(member-01) = %v, want empty", got)
	}
	if got := memberIDs(index.GroupMembers("group-1")); len(got) != 1 || got[0] != syncMember(2) {
		t.Fatalf("GroupMembers(group-1) = %v, want only member-02", got)
	}
	if err := index.RemoveMember("group-1", syncMember(1)); !errors.Is(err, impl.ErrMemberMissing) {
		t.Fatalf("repeated RemoveMember() = %v, want ErrMemberMissing", err)
	}
	stats := index.Stats()
	if stats.Added != 2 || stats.Removed != 1 || stats.Rejected != 2 || stats.Links != 1 || stats.Sequence != 4 {
		t.Fatalf("Stats() = %+v, want two adds, one removal, two rejections and sequence 4", stats)
	}
}

func TestDeactivateGroupBlocksSync(t *testing.T) {
	index := impl.NewGroupSyncIndex(syncGroupConfig(16, 4, 32))
	mustRegisterSyncGroup(t, index, "group-1", "Team One", 1)
	if _, err := index.AddMember("group-1", syncMember(1), 10); err != nil {
		t.Fatalf("AddMember(): %v", err)
	}
	deactivated, err := index.DeactivateGroup("group-1", 20)
	if err != nil {
		t.Fatalf("DeactivateGroup(): %v", err)
	}
	if deactivated.State != impl.GroupDeactivated || deactivated.Version != 3 {
		t.Fatalf("DeactivateGroup() = %+v, want a deactivated group at version 3", deactivated)
	}
	if _, err := index.SyncGroup("group-1", 3, nil, 21); !errors.Is(err, impl.ErrGroupInactive) {
		t.Fatalf("SyncGroup(deactivated) = %v, want ErrGroupInactive", err)
	}
	if _, err := index.AddMember("group-1", syncMember(2), 22); !errors.Is(err, impl.ErrGroupInactive) {
		t.Fatalf("AddMember(deactivated) = %v, want ErrGroupInactive", err)
	}
	reactivated, err := index.ReactivateGroup("group-1", 30)
	if err != nil {
		t.Fatalf("ReactivateGroup(): %v", err)
	}
	if reactivated.State != impl.GroupActive || reactivated.Version != 4 {
		t.Fatalf("ReactivateGroup() = %+v, want an active group at version 4", reactivated)
	}
	synced := mustSyncGroupMembers(t, index, "group-1", 4, nil, 40)
	if synced.Version != 5 || synced.Removed != 1 || synced.Members != 0 || synced.Sequence != 3 {
		t.Fatalf("SyncGroup(after reactivation) = %+v, want version 5 with one removal", synced)
	}
	stats := index.Stats()
	if stats.Deactivated != 1 || stats.Reactivated != 1 || stats.Synced != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want one deactivation, one reactivation and two rejections", stats)
	}
}

func TestMemberIndexAgreesAcrossGroups(t *testing.T) {
	index := impl.NewGroupSyncIndex(syncGroupConfig(16, 8, 64))
	mustRegisterSyncGroup(t, index, "group-1", "Team One", 1)
	mustRegisterSyncGroup(t, index, "group-2", "Team Two", 2)
	mustRegisterSyncGroup(t, index, "group-3", "Team Three", 3)
	mustSyncGroupMembers(t, index, "group-1", 1, []string{"member-a", "member-b"}, 4)
	mustSyncGroupMembers(t, index, "group-2", 1, []string{"member-b", "member-c"}, 5)
	mustSyncGroupMembers(t, index, "group-3", 1, []string{"member-a", "member-c"}, 6)

	for _, groupID := range []string{"group-1", "group-2", "group-3"} {
		if got := len(index.GroupMembers(groupID)); got != 2 {
			t.Fatalf("GroupMembers(%s) length = %d, want 2", groupID, got)
		}
	}
	if got := index.MemberGroups("member-a"); len(got) != 2 || got[0] != "group-1" || got[1] != "group-3" {
		t.Fatalf("MemberGroups(member-a) = %v, want [group-1 group-3]", got)
	}
	if got := index.MemberGroups("member-b"); len(got) != 2 || got[0] != "group-1" || got[1] != "group-2" {
		t.Fatalf("MemberGroups(member-b) = %v, want [group-1 group-2]", got)
	}
	if got := index.MemberGroups("member-c"); len(got) != 2 || got[0] != "group-2" || got[1] != "group-3" {
		t.Fatalf("MemberGroups(member-c) = %v, want [group-2 group-3]", got)
	}
	wantSummary := impl.IndexSummary{Groups: 3, Members: 3, Links: 6, Active: 3, Deactivated: 0, Generation: 1}
	if got := index.IndexSummary(); got != wantSummary {
		t.Fatalf("IndexSummary() = %+v, want %+v", got, wantSummary)
	}
	stats := index.Stats()
	if stats.Synced != 3 || stats.Added != 6 || stats.Removed != 0 || stats.Sequence != 6 {
		t.Fatalf("Stats() = %+v, want three syncs, six adds and sequence 6", stats)
	}
}

func TestSyncGroupRejectsStaleVersion(t *testing.T) {
	index := impl.NewGroupSyncIndex(syncGroupConfig(16, 4, 32))
	mustRegisterSyncGroup(t, index, "group-1", "Team One", 1)
	mustSyncGroupMembers(t, index, "group-1", 1, []string{syncMember(1), syncMember(2)}, 2)
	if _, err := index.SyncGroup("group-1", 1, []string{syncMember(3)}, 3); !errors.Is(err, impl.ErrStaleVersion) {
		t.Fatalf("SyncGroup(stale version) = %v, want ErrStaleVersion", err)
	}
	group, ok := index.Group("group-1")
	if !ok || group.Version != 2 || group.Members != 2 {
		t.Fatalf("Group(group-1) = %+v/%v, want version 2 with two members", group, ok)
	}
	if got := memberIDs(index.GroupMembers("group-1")); len(got) != 2 || got[0] != syncMember(1) || got[1] != syncMember(2) {
		t.Fatalf("GroupMembers(group-1) = %v, want the first snapshot", got)
	}
	stats := index.Stats()
	if stats.Synced != 1 || stats.Rejected != 1 || stats.Sequence != 2 {
		t.Fatalf("Stats() = %+v, want one sync, one rejection and sequence 2", stats)
	}
}

func TestSyncGroupValidatesMembers(t *testing.T) {
	index := impl.NewGroupSyncIndex(syncGroupConfig(16, 2, 8))
	mustRegisterSyncGroup(t, index, "group-1", "Team One", 1)
	mustRegisterSyncGroup(t, index, "group-2", "Team Two", 2)

	if _, err := index.SyncGroup("group-1", 1, []string{syncMember(1), syncMember(2), syncMember(3)}, 3); !errors.Is(err, impl.ErrGroupLimit) {
		t.Fatalf("SyncGroup(over group size) = %v, want ErrGroupLimit", err)
	}
	if _, err := index.SyncGroup("group-1", 1, []string{syncMember(1), syncMember(1)}, 4); !errors.Is(err, impl.ErrDuplicateMember) {
		t.Fatalf("SyncGroup(duplicate member) = %v, want ErrDuplicateMember", err)
	}
	if _, err := index.SyncGroup("group-1", 1, []string{syncMember(1), "bad member"}, 5); !errors.Is(err, impl.ErrInvalidMemberID) {
		t.Fatalf("SyncGroup(invalid member) = %v, want ErrInvalidMemberID", err)
	}
	if _, err := index.SyncGroup("group-9", 1, []string{syncMember(1)}, 6); !errors.Is(err, impl.ErrGroupUnknown) {
		t.Fatalf("SyncGroup(unknown group) = %v, want ErrGroupUnknown", err)
	}
	if _, err := index.SyncGroup("group-1", 9, []string{syncMember(1)}, 7); !errors.Is(err, impl.ErrStaleVersion) {
		t.Fatalf("SyncGroup(stale version) = %v, want ErrStaleVersion", err)
	}
	group, ok := index.Group("group-1")
	if !ok || group.Version != 1 || group.Members != 0 {
		t.Fatalf("Group(group-1) = %+v/%v, want an untouched version 1 group", group, ok)
	}
	if got := index.MemberLinkCount(); got != 0 {
		t.Fatalf("MemberLinkCount() = %d, want 0", got)
	}
	stats := index.Stats()
	if stats.Synced != 0 || stats.Rejected != 5 {
		t.Fatalf("Stats() = %+v, want five rejections", stats)
	}
}

func TestGroupAndLinkCapsRejectExtraMembers(t *testing.T) {
	index := impl.NewGroupSyncIndex(impl.Config{
		MaxGroups:            2,
		MaxPerGroup:          2,
		MaxMemberLinks:       3,
		RetentionGenerations: 2,
		SweepBudget:          4,
	})
	mustRegisterSyncGroup(t, index, "group-1", "Team One", 1)
	mustRegisterSyncGroup(t, index, "group-2", "Team Two", 2)
	if _, err := index.RegisterGroup("group-3", "Team Three", 3); !errors.Is(err, impl.ErrGroupLimit) {
		t.Fatalf("RegisterGroup(over group cap) = %v, want ErrGroupLimit", err)
	}
	if _, err := index.AddMember("group-1", syncMember(1), 4); err != nil {
		t.Fatalf("AddMember(group-1, member-01): %v", err)
	}
	if _, err := index.AddMember("group-1", syncMember(2), 5); err != nil {
		t.Fatalf("AddMember(group-1, member-02): %v", err)
	}
	if _, err := index.AddMember("group-1", syncMember(3), 6); !errors.Is(err, impl.ErrGroupLimit) {
		t.Fatalf("AddMember(over group cap) = %v, want ErrGroupLimit", err)
	}
	if _, err := index.AddMember("group-2", syncMember(3), 7); err != nil {
		t.Fatalf("AddMember(group-2, member-03): %v", err)
	}
	if _, err := index.AddMember("group-2", syncMember(4), 8); !errors.Is(err, impl.ErrLinkBudget) {
		t.Fatalf("AddMember(over link budget) = %v, want ErrLinkBudget", err)
	}
	if got := index.GroupCount(); got != 2 {
		t.Fatalf("GroupCount() = %d, want 2", got)
	}
	if got := index.MemberLinkCount(); got != 3 {
		t.Fatalf("MemberLinkCount() = %d, want 3", got)
	}
	stats := index.Stats()
	if stats.Added != 3 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want three adds and three rejections", stats)
	}
}

func TestSweepReclaimsDeactivatedGroupsWithinBudget(t *testing.T) {
	index := impl.NewGroupSyncIndex(impl.Config{
		MaxGroups:            100,
		MaxPerGroup:          4,
		MaxMemberLinks:       200,
		RetentionGenerations: 2,
		SweepBudget:          16,
	})
	const groups = 40
	for i := 0; i < groups; i++ {
		groupID := fmt.Sprintf("group-%02d", i)
		mustRegisterSyncGroup(t, index, groupID, fmt.Sprintf("Team %02d", i), int64(i+1))
		if _, err := index.AddMember(groupID, syncMember(i), int64(100+i)); err != nil {
			t.Fatalf("AddMember(%s): %v", groupID, err)
		}
		if _, err := index.DeactivateGroup(groupID, int64(200+i)); err != nil {
			t.Fatalf("DeactivateGroup(%s): %v", groupID, err)
		}
	}
	if got := index.RotateGeneration(); got != 2 {
		t.Fatalf("RotateGeneration() = %d, want 2", got)
	}
	if got := index.RotateGeneration(); got != 3 {
		t.Fatalf("RotateGeneration() = %d, want 3", got)
	}
	reclaimed := 0
	rounds := 0
	var last impl.SweepReport
	for reclaimed < groups && rounds < 10 {
		report, err := index.Sweep()
		if err != nil {
			t.Fatalf("Sweep round %d: %v", rounds, err)
		}
		if report.Examined < 0 || report.Examined > 16 {
			t.Fatalf("Sweep round %d examined %d groups, want at most 16", rounds, report.Examined)
		}
		if report.BudgetLeft != 16-report.Examined {
			t.Fatalf("Sweep round %d left %d of the budget, want %d", rounds, report.BudgetLeft, 16-report.Examined)
		}
		if report.Retained != index.GroupCount() {
			t.Fatalf("Sweep round %d retained %d groups, want %d", rounds, report.Retained, index.GroupCount())
		}
		if report.Generation != 3 {
			t.Fatalf("Sweep round %d generation = %d, want 3", rounds, report.Generation)
		}
		reclaimed += report.Reclaimed
		last = report
		rounds++
	}
	if reclaimed != groups {
		t.Fatalf("sweep reclaimed %d groups, want %d", reclaimed, groups)
	}
	if rounds < 3 {
		t.Fatalf("%d groups were reclaimed in %d passes, want at least 3 bounded passes", groups, rounds)
	}
	if got := index.GroupCount(); got != 0 {
		t.Fatalf("GroupCount() = %d, want every deactivated group reclaimed", got)
	}
	if got := index.MemberLinkCount(); got != 0 {
		t.Fatalf("MemberLinkCount() = %d, want every member link reclaimed", got)
	}
	if got := index.LastSweep(); got != last {
		t.Fatalf("LastSweep() = %+v, want %+v", got, last)
	}
	stats := index.Stats()
	if stats.Reclaimed != groups || stats.ReclaimedLinks != groups || stats.Swept != uint64(rounds) {
		t.Fatalf("Stats() = %+v, want %d reclaimed groups and %d reclaimed links over %d sweeps", stats, groups, groups, rounds)
	}
}

func TestPeekAndLookupsRejectUnknown(t *testing.T) {
	index := impl.NewGroupSyncIndex(syncGroupConfig(16, 4, 32))
	registered := mustRegisterSyncGroup(t, index, "group-1", "Team One", 1)
	peeked, err := index.PeekGroup("group-1")
	if err != nil {
		t.Fatalf("PeekGroup(group-1): %v", err)
	}
	if peeked != registered {
		t.Fatalf("PeekGroup(group-1) = %+v, want %+v", peeked, registered)
	}
	if _, err := index.PeekGroup(""); !errors.Is(err, impl.ErrInvalidGroupID) {
		t.Fatalf("PeekGroup(empty) = %v, want ErrInvalidGroupID", err)
	}
	if _, err := index.PeekGroup("group-9"); !errors.Is(err, impl.ErrGroupUnknown) {
		t.Fatalf("PeekGroup(unknown) = %v, want ErrGroupUnknown", err)
	}
	if _, ok := index.Group("group-9"); ok {
		t.Fatal("Group reported a group that was never registered")
	}
	if got := index.GroupMembers("group-9"); len(got) != 0 {
		t.Fatalf("GroupMembers(unknown) = %+v, want an empty list", got)
	}
	if got := index.MemberGroups("member-9"); len(got) != 0 {
		t.Fatalf("MemberGroups(unknown) = %+v, want an empty list", got)
	}
	if got := index.RecentGroups(0); len(got) != 0 {
		t.Fatalf("RecentGroups(0) = %+v, want an empty list", got)
	}
	if got := len(index.Groups()); got != 1 {
		t.Fatalf("Groups() length = %d, want 1", got)
	}
	if _, err := index.RegisterGroup("", "Team", 2); !errors.Is(err, impl.ErrInvalidGroupID) {
		t.Fatalf("RegisterGroup(empty identifier) = %v, want ErrInvalidGroupID", err)
	}
	if _, err := index.RegisterGroup("group-2", strings.Repeat("n", impl.MaxDisplayNameBytes+1), 3); !errors.Is(err, impl.ErrInvalidName) {
		t.Fatalf("RegisterGroup(oversized name) = %v, want ErrInvalidName", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	index := impl.NewGroupSyncIndex(syncGroupConfig(16, 4, 32))
	mustRegisterSyncGroup(t, index, "group-1", "Team One", 1)
	mustRegisterSyncGroup(t, index, "group-2", "Team Two", 2)
	mustSyncGroupMembers(t, index, "group-1", 1, []string{syncMember(1), syncMember(2)}, 3)
	if _, err := index.AddMember("group-2", syncMember(3), 4); err != nil {
		t.Fatalf("AddMember(group-2, member-03): %v", err)
	}
	data, err := index.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot(): %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	fresh := impl.NewGroupSyncIndex(impl.Config{MaxGroups: 2, MaxPerGroup: 1, MaxMemberLinks: 4, RetentionGenerations: 1, SweepBudget: 1})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore(): %v", err)
	}
	if got := fresh.Config(); got != (impl.Config{MaxGroups: 16, MaxPerGroup: 4, MaxMemberLinks: 32, RetentionGenerations: 2, SweepBudget: 16}) {
		t.Fatalf("Config() after restore = %+v, want the checkpointed bounds", got)
	}
	if got := fresh.Generation(); got != 1 {
		t.Fatalf("Generation() after restore = %d, want 1", got)
	}
	if got := fresh.GroupCount(); got != 2 {
		t.Fatalf("GroupCount() after restore = %d, want 2", got)
	}
	if got := fresh.Sequence(); got != 4 {
		t.Fatalf("Sequence() after restore = %d, want 4", got)
	}
	first, ok := fresh.Group("group-1")
	if !ok || first.Version != 2 || first.Members != 2 {
		t.Fatalf("Group(group-1) after restore = %+v/%v, want version 2 with two members", first, ok)
	}
	if got := memberIDs(fresh.GroupMembers("group-1")); len(got) != 2 || got[0] != syncMember(1) || got[1] != syncMember(2) {
		t.Fatalf("GroupMembers(group-1) after restore = %v, want the checkpointed links", got)
	}
	if got := fresh.MemberGroups(syncMember(3)); len(got) != 1 || got[0] != "group-2" {
		t.Fatalf("MemberGroups(member-03) after restore = %v, want [group-2]", got)
	}
	resynced := mustSyncGroupMembers(t, fresh, "group-1", 2, []string{syncMember(2), syncMember(3)}, 50)
	wantResync := impl.SyncResult{GroupID: "group-1", Version: 3, Added: 1, Removed: 1, Unchanged: 1, Members: 2, Sequence: 5}
	if resynced != wantResync {
		t.Fatalf("sync after restore = %+v, want %+v", resynced, wantResync)
	}
	stats := fresh.Stats()
	if stats.Synced != 2 || stats.Added != 4 || stats.Removed != 1 || stats.Groups != 2 {
		t.Fatalf("Stats() after restore = %+v, want the counters to continue", stats)
	}

	if err := fresh.Restore([]byte("broken payload")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want ErrBadSnapshot", err)
	}
	if err := fresh.Restore(data[:len(data)/2]); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(truncated) = %v, want ErrBadSnapshot", err)
	}
	if got := fresh.GroupCount(); got != 2 {
		t.Fatalf("GroupCount() after rejected restores = %d, want 2", got)
	}
	if got := fresh.MemberLinkCount(); got != 3 {
		t.Fatalf("MemberLinkCount() after rejected restores = %d, want 3", got)
	}
}

func TestConcurrentSyncsForDistinctGroups(t *testing.T) {
	index := impl.NewGroupSyncIndex(syncGroupConfig(64, 8, 128))
	const groups = 24
	for i := 0; i < groups; i++ {
		mustRegisterSyncGroup(t, index, fmt.Sprintf("group-%02d", i), fmt.Sprintf("Team %02d", i), int64(i+1))
	}
	var wg sync.WaitGroup
	failures := make(chan error, groups)
	for i := 0; i < groups; i++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			groupID := fmt.Sprintf("group-%02d", worker)
			members := []string{syncMember(worker * 2), syncMember(worker*2 + 1)}
			if _, err := index.SyncGroup(groupID, 1, members, int64(100+worker)); err != nil {
				failures <- fmt.Errorf("SyncGroup(%s): %w", groupID, err)
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("concurrent sync failed: %v", err)
	}
	if got := index.GroupCount(); got != groups {
		t.Fatalf("GroupCount() = %d, want %d", got, groups)
	}
	if got := index.MemberLinkCount(); got != groups*2 {
		t.Fatalf("MemberLinkCount() = %d, want %d", got, groups*2)
	}
	stats := index.Stats()
	if stats.Synced != groups || stats.Added != groups*2 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want %d syncs and %d adds", stats, groups, groups*2)
	}
	for i := 0; i < groups; i++ {
		groupID := fmt.Sprintf("group-%02d", i)
		group, ok := index.Group(groupID)
		if !ok || group.Version != 2 || group.Members != 2 {
			t.Fatalf("Group(%s) = %+v/%v, want version 2 with two members", groupID, group, ok)
		}
	}
}
