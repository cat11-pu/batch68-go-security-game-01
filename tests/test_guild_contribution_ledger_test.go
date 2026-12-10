package task

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-guild-contribution-ledger"
)

func contributionTestConfig() impl.Config {
	return impl.Config{
		MaxGuilds:      8,
		MaxMembers:     32,
		MaxSettlements: 64,
		CompactBatch:   4,
	}
}

func mustRegisterGuild(t *testing.T, ledger *impl.GuildContributionLedger, guildID string) impl.GuildStamp {
	t.Helper()
	stamp, err := ledger.RegisterGuild(guildID)
	if err != nil {
		t.Fatalf("RegisterGuild(%q) failed: %v", guildID, err)
	}
	return stamp
}

func mustJoinGuild(t *testing.T, ledger *impl.GuildContributionLedger, guildID, playerID string) impl.JoinResult {
	t.Helper()
	result, err := ledger.JoinGuild(guildID, playerID)
	if err != nil {
		t.Fatalf("JoinGuild(%q, %q) failed: %v", guildID, playerID, err)
	}
	return result
}

func mustSettle(t *testing.T, ledger *impl.GuildContributionLedger, contributionID, guildID, playerID string, amount int64) impl.SettlementStamp {
	t.Helper()
	stamp, err := ledger.SettleContribution(impl.ContributionSeed{
		ContributionID: contributionID,
		GuildID:        guildID,
		PlayerID:       playerID,
		Amount:         amount,
	})
	if err != nil {
		t.Fatalf("SettleContribution(%q) failed: %v", contributionID, err)
	}
	return stamp
}

func TestContributionConfigDefaultsAndInitialState(t *testing.T) {
	ledger := impl.NewGuildContributionLedger(impl.Config{})
	want := impl.Config{
		MaxGuilds:      impl.DefaultMaxGuilds,
		MaxMembers:     impl.DefaultMaxMembers,
		MaxSettlements: impl.DefaultMaxSettlements,
		CompactBatch:   impl.DefaultCompactBatch,
	}
	if got := ledger.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1 for a fresh ledger", got)
	}
	if got := ledger.Capacity(); got != impl.DefaultMaxGuilds {
		t.Fatalf("Capacity() = %d, want %d", got, impl.DefaultMaxGuilds)
	}
	if err := ledger.Configure(contributionTestConfig()); err != nil {
		t.Fatalf("Configure() = %v, want nil", err)
	}
}

func TestContributionConfigureRejectsOutOfBounds(t *testing.T) {
	ledger := impl.NewGuildContributionLedger(contributionTestConfig())
	bad := contributionTestConfig()
	bad.MaxGuilds = 0
	if err := ledger.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero guilds) = %v, want %v", err, impl.ErrBadConfig)
	}
	bad = contributionTestConfig()
	bad.MaxSettlements = impl.MaxSettlementsLimit + 1
	if err := ledger.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized settlements) = %v, want %v", err, impl.ErrBadConfig)
	}
	bad = contributionTestConfig()
	bad.CompactBatch = impl.MaxCompactBatch + 1
	if err := ledger.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized batch) = %v, want %v", err, impl.ErrBadConfig)
	}
}

func TestContributionConstructorClipsBounds(t *testing.T) {
	ledger := impl.NewGuildContributionLedger(impl.Config{
		MaxGuilds:      impl.MaxGuildsLimit + 1,
		MaxMembers:     impl.MaxMembersLimit + 1,
		MaxSettlements: impl.MaxSettlementsLimit + 1,
		CompactBatch:   impl.MaxCompactBatch + 1,
	})
	want := impl.Config{
		MaxGuilds:      impl.MaxGuildsLimit,
		MaxMembers:     impl.MaxMembersLimit,
		MaxSettlements: impl.MaxSettlementsLimit,
		CompactBatch:   impl.MaxCompactBatch,
	}
	if got := ledger.Config(); got != want {
		t.Fatalf("Config() = %+v, want clipped %+v", got, want)
	}
	stamp, err := ledger.RegisterGuild("guild-1")
	if err != nil {
		t.Fatalf("RegisterGuild() failed: %v", err)
	}
	wantStamp := impl.GuildStamp{GuildID: "guild-1"}
	if stamp != wantStamp {
		t.Fatalf("RegisterGuild() = %+v, want %+v", stamp, wantStamp)
	}
}

func TestContributionRegisterGuildAndBatch(t *testing.T) {
	ledger := impl.NewGuildContributionLedger(contributionTestConfig())
	first := mustRegisterGuild(t, ledger, "guild-1")
	wantFirst := impl.GuildStamp{GuildID: "guild-1"}
	if first != wantFirst {
		t.Fatalf("RegisterGuild(guild-1) = %+v, want %+v", first, wantFirst)
	}
	mustRegisterGuild(t, ledger, "guild-2")
	batch, err := ledger.RegisterGuildBatch([]string{"guild-3", "guild-4"})
	if err != nil {
		t.Fatalf("RegisterGuildBatch() failed: %v", err)
	}
	if batch.Created != 2 {
		t.Fatalf("RegisterGuildBatch() = %+v, want two guilds", batch)
	}
	if got := ledger.GuildCount(); got != 4 {
		t.Fatalf("GuildCount() = %d, want 4", got)
	}
	duplicate, err := ledger.RegisterGuildBatch([]string{"guild-5", "guild-5"})
	if !errors.Is(err, impl.ErrDuplicateInBatch) {
		t.Fatalf("RegisterGuildBatch(duplicate) = %v, want %v", err, impl.ErrDuplicateInBatch)
	}
	if duplicate.Created != 0 {
		t.Fatalf("RegisterGuildBatch(duplicate) = %+v, want nothing created", duplicate)
	}
	if _, err := ledger.GuildReport("guild-5"); !errors.Is(err, impl.ErrGuildUnknown) {
		t.Fatalf("GuildReport(guild-5) = %v, want %v", err, impl.ErrGuildUnknown)
	}
	repeated, err := ledger.RegisterGuildBatch([]string{"guild-1", "guild-6"})
	if !errors.Is(err, impl.ErrGuildExists) {
		t.Fatalf("RegisterGuildBatch(repeated) = %v, want %v", err, impl.ErrGuildExists)
	}
	if repeated.Created != 0 {
		t.Fatalf("RegisterGuildBatch(repeated) = %+v, want nothing created", repeated)
	}
	if _, err := ledger.GuildReport("guild-6"); !errors.Is(err, impl.ErrGuildUnknown) {
		t.Fatalf("GuildReport(guild-6) = %v, want %v", err, impl.ErrGuildUnknown)
	}
	stats := ledger.Stats()
	if stats.GuildsAdded != 4 || stats.Guilds != 4 || stats.GuildRejects != 2 {
		t.Fatalf("stats = %+v, want four guilds and two rejected batches", stats)
	}
}

func TestContributionJoinMembersInOrder(t *testing.T) {
	ledger := impl.NewGuildContributionLedger(contributionTestConfig())
	mustRegisterGuild(t, ledger, "guild-1")
	mustRegisterGuild(t, ledger, "guild-2")

	first := mustJoinGuild(t, ledger, "guild-1", "player-1")
	wantFirst := impl.JoinResult{GuildID: "guild-1", PlayerID: "player-1", Members: 1, Sequence: 1, Generation: 1}
	if first != wantFirst {
		t.Fatalf("JoinGuild(player-1) = %+v, want %+v", first, wantFirst)
	}
	second := mustJoinGuild(t, ledger, "guild-1", "player-2")
	if second.Members != 2 || second.Sequence != 2 {
		t.Fatalf("JoinGuild(player-2) = %+v, want the second roster row", second)
	}
	batch, err := ledger.JoinGuildBatch([]impl.MembershipSeed{
		{GuildID: "guild-1", PlayerID: "player-3"},
		{GuildID: "guild-2", PlayerID: "player-4"},
	})
	if err != nil {
		t.Fatalf("JoinGuildBatch() failed: %v", err)
	}
	if batch.Joined != 2 || batch.Generation != 1 {
		t.Fatalf("JoinGuildBatch() = %+v, want two memberships", batch)
	}
	members, err := ledger.MembersOf("guild-1", 10)
	if err != nil {
		t.Fatalf("MembersOf(guild-1) failed: %v", err)
	}
	wantMembers := []impl.MemberStamp{
		{GuildID: "guild-1", PlayerID: "player-1", Sequence: 1},
		{GuildID: "guild-1", PlayerID: "player-2", Sequence: 2},
		{GuildID: "guild-1", PlayerID: "player-3", Sequence: 3},
	}
	if !reflect.DeepEqual(members, wantMembers) {
		t.Fatalf("MembersOf(guild-1) = %+v, want %+v", members, wantMembers)
	}
	row, err := ledger.PlayerGuild("player-2")
	if err != nil {
		t.Fatalf("PlayerGuild(player-2) failed: %v", err)
	}
	if row.PlayerID != "player-2" || row.GuildID != "guild-1" || row.Sequence != 2 {
		t.Fatalf("PlayerGuild(player-2) = %+v, want the guild-1 row", row)
	}
	report, err := ledger.GuildReport("guild-1")
	if err != nil {
		t.Fatalf("GuildReport(guild-1) failed: %v", err)
	}
	wantReport := impl.GuildStamp{GuildID: "guild-1", Members: 3}
	if report != wantReport {
		t.Fatalf("GuildReport(guild-1) = %+v, want %+v", report, wantReport)
	}
	if stats := ledger.Stats(); stats.MembersJoined != 4 || stats.Members != 4 {
		t.Fatalf("stats = %+v, want four memberships", stats)
	}
}

func TestContributionSettleUpdatesTotals(t *testing.T) {
	ledger := impl.NewGuildContributionLedger(contributionTestConfig())
	mustRegisterGuild(t, ledger, "guild-1")
	mustJoinGuild(t, ledger, "guild-1", "player-1")
	mustJoinGuild(t, ledger, "guild-1", "player-2")

	first := mustSettle(t, ledger, "contrib-1", "guild-1", "player-1", 10)
	wantFirst := impl.SettlementStamp{
		ContributionID: "contrib-1",
		GuildID:        "guild-1",
		PlayerID:       "player-1",
		Amount:         10,
		Total:          10,
		Sequence:       1,
		Generation:     1,
	}
	if first != wantFirst {
		t.Fatalf("SettleContribution(contrib-1) = %+v, want %+v", first, wantFirst)
	}
	second := mustSettle(t, ledger, "contrib-2", "guild-1", "player-2", 25)
	if second.Total != 25 || second.Sequence != 2 {
		t.Fatalf("SettleContribution(contrib-2) = %+v, want the second line", second)
	}
	row, err := ledger.ContributionOf("guild-1", "player-1")
	if err != nil {
		t.Fatalf("ContributionOf(player-1) failed: %v", err)
	}
	wantRow := impl.MemberStamp{GuildID: "guild-1", PlayerID: "player-1", Total: 10, Settlements: 1, Sequence: 1}
	if row != wantRow {
		t.Fatalf("ContributionOf(player-1) = %+v, want %+v", row, wantRow)
	}
	report, err := ledger.GuildReport("guild-1")
	if err != nil {
		t.Fatalf("GuildReport(guild-1) failed: %v", err)
	}
	wantReport := impl.GuildStamp{GuildID: "guild-1", Members: 2, Settlements: 2, Total: 35}
	if report != wantReport {
		t.Fatalf("GuildReport(guild-1) = %+v, want %+v", report, wantReport)
	}
	line, err := ledger.SettlementOf("contrib-1")
	if err != nil {
		t.Fatalf("SettlementOf(contrib-1) failed: %v", err)
	}
	if line != wantFirst {
		t.Fatalf("SettlementOf(contrib-1) = %+v, want %+v", line, wantFirst)
	}
	top, err := ledger.TopContributors("guild-1", 10)
	if err != nil {
		t.Fatalf("TopContributors() failed: %v", err)
	}
	wantTop := []impl.TopEntry{
		{GuildID: "guild-1", PlayerID: "player-2", Total: 25, Rank: 1},
		{GuildID: "guild-1", PlayerID: "player-1", Total: 10, Rank: 2},
	}
	if !reflect.DeepEqual(top, wantTop) {
		t.Fatalf("TopContributors() = %+v, want %+v", top, wantTop)
	}
	if stats := ledger.Stats(); stats.Settled != 2 || stats.Settlements != 2 {
		t.Fatalf("stats = %+v, want two settlements", stats)
	}
}

func TestContributionSettleBatchAllOrNothing(t *testing.T) {
	ledger := impl.NewGuildContributionLedger(contributionTestConfig())
	mustRegisterGuild(t, ledger, "guild-1")
	mustRegisterGuild(t, ledger, "guild-2")
	mustJoinGuild(t, ledger, "guild-1", "player-1")
	mustJoinGuild(t, ledger, "guild-1", "player-2")
	mustJoinGuild(t, ledger, "guild-2", "player-3")

	batch, err := ledger.SettleContributionBatch([]impl.ContributionSeed{
		{ContributionID: "contrib-1", GuildID: "guild-1", PlayerID: "player-1", Amount: 10},
		{ContributionID: "contrib-2", GuildID: "guild-1", PlayerID: "player-2", Amount: 20},
		{ContributionID: "contrib-3", GuildID: "guild-2", PlayerID: "player-3", Amount: 30},
	})
	if err != nil {
		t.Fatalf("SettleContributionBatch() failed: %v", err)
	}
	if batch.Settled != 3 || batch.Generation != 1 {
		t.Fatalf("SettleContributionBatch() = %+v, want three settlements", batch)
	}
	report, err := ledger.GuildReport("guild-1")
	if err != nil {
		t.Fatalf("GuildReport(guild-1) failed: %v", err)
	}
	wantReport := impl.GuildStamp{GuildID: "guild-1", Members: 2, Settlements: 2, Total: 30}
	if report != wantReport {
		t.Fatalf("GuildReport(guild-1) = %+v, want %+v", report, wantReport)
	}
	duplicate, err := ledger.SettleContributionBatch([]impl.ContributionSeed{
		{ContributionID: "contrib-4", GuildID: "guild-1", PlayerID: "player-1", Amount: 5},
		{ContributionID: "contrib-4", GuildID: "guild-1", PlayerID: "player-1", Amount: 5},
	})
	if !errors.Is(err, impl.ErrDuplicateInBatch) {
		t.Fatalf("SettleContributionBatch(duplicate) = %v, want %v", err, impl.ErrDuplicateInBatch)
	}
	if duplicate.Settled != 0 {
		t.Fatalf("SettleContributionBatch(duplicate) = %+v, want nothing settled", duplicate)
	}
	if _, err := ledger.SettlementOf("contrib-4"); !errors.Is(err, impl.ErrContributionUnknown) {
		t.Fatalf("SettlementOf(contrib-4) = %v, want %v", err, impl.ErrContributionUnknown)
	}
	unknown, err := ledger.SettleContributionBatch([]impl.ContributionSeed{
		{ContributionID: "contrib-5", GuildID: "guild-2", PlayerID: "player-1", Amount: 5},
	})
	if !errors.Is(err, impl.ErrMemberUnknown) {
		t.Fatalf("SettleContributionBatch(non-member) = %v, want %v", err, impl.ErrMemberUnknown)
	}
	if unknown.Settled != 0 {
		t.Fatalf("SettleContributionBatch(non-member) = %+v, want nothing settled", unknown)
	}
	if stats := ledger.Stats(); stats.Settled != 3 || stats.SettleRejects != 2 {
		t.Fatalf("stats = %+v, want three settlements and two rejected batches", stats)
	}
}

func TestContributionTopContributorsOrder(t *testing.T) {
	ledger := impl.NewGuildContributionLedger(contributionTestConfig())
	mustRegisterGuild(t, ledger, "guild-1")
	mustJoinGuild(t, ledger, "guild-1", "player-1")
	mustJoinGuild(t, ledger, "guild-1", "player-2")
	mustJoinGuild(t, ledger, "guild-1", "player-3")
	mustSettle(t, ledger, "contrib-1", "guild-1", "player-1", 30)
	mustSettle(t, ledger, "contrib-2", "guild-1", "player-2", 50)
	mustSettle(t, ledger, "contrib-3", "guild-1", "player-3", 50)

	top, err := ledger.TopContributors("guild-1", 10)
	if err != nil {
		t.Fatalf("TopContributors() failed: %v", err)
	}
	wantTop := []impl.TopEntry{
		{GuildID: "guild-1", PlayerID: "player-2", Total: 50, Rank: 1},
		{GuildID: "guild-1", PlayerID: "player-3", Total: 50, Rank: 2},
		{GuildID: "guild-1", PlayerID: "player-1", Total: 30, Rank: 3},
	}
	if !reflect.DeepEqual(top, wantTop) {
		t.Fatalf("TopContributors() = %+v, want %+v", top, wantTop)
	}
	short, err := ledger.TopContributors("guild-1", 2)
	if err != nil {
		t.Fatalf("TopContributors(2) failed: %v", err)
	}
	if !reflect.DeepEqual(short, wantTop[:2]) {
		t.Fatalf("TopContributors(2) = %+v, want %+v", short, wantTop[:2])
	}
	empty, err := ledger.TopContributors("guild-1", 0)
	if err != nil {
		t.Fatalf("TopContributors(0) failed: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("TopContributors(0) = %+v, want an empty list", empty)
	}
}

func TestContributionSettleRejectsInvalidAndUnknown(t *testing.T) {
	ledger := impl.NewGuildContributionLedger(contributionTestConfig())
	mustRegisterGuild(t, ledger, "guild-1")
	mustJoinGuild(t, ledger, "guild-1", "player-1")
	mustSettle(t, ledger, "contrib-1", "guild-1", "player-1", 10)

	if _, err := ledger.SettleContribution(impl.ContributionSeed{ContributionID: "bad id!", GuildID: "guild-1", PlayerID: "player-1", Amount: 5}); !errors.Is(err, impl.ErrInvalidContribution) {
		t.Fatalf("SettleContribution(bad id) = %v, want %v", err, impl.ErrInvalidContribution)
	}
	if _, err := ledger.SettleContribution(impl.ContributionSeed{ContributionID: "contrib-2", GuildID: "guild-1", PlayerID: "player-1", Amount: 0}); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("SettleContribution(zero amount) = %v, want %v", err, impl.ErrInvalidAmount)
	}
	if _, err := ledger.SettleContribution(impl.ContributionSeed{ContributionID: "contrib-2", GuildID: "guild-9", PlayerID: "player-1", Amount: 5}); !errors.Is(err, impl.ErrGuildUnknown) {
		t.Fatalf("SettleContribution(unknown guild) = %v, want %v", err, impl.ErrGuildUnknown)
	}
	if _, err := ledger.SettleContribution(impl.ContributionSeed{ContributionID: "contrib-2", GuildID: "guild-1", PlayerID: "player-9", Amount: 5}); !errors.Is(err, impl.ErrMemberUnknown) {
		t.Fatalf("SettleContribution(non-member) = %v, want %v", err, impl.ErrMemberUnknown)
	}
	if _, err := ledger.SettleContribution(impl.ContributionSeed{ContributionID: "contrib-1", GuildID: "guild-1", PlayerID: "player-1", Amount: 5}); !errors.Is(err, impl.ErrContributionExists) {
		t.Fatalf("SettleContribution(duplicate) = %v, want %v", err, impl.ErrContributionExists)
	}
	stats := ledger.Stats()
	if stats.Settled != 1 || stats.SettleRejects != 5 || stats.Settlements != 1 {
		t.Fatalf("stats = %+v, want one settlement and five rejects", stats)
	}
}

func TestContributionJoinRejectsDuplicatesAndCrossGuild(t *testing.T) {
	ledger := impl.NewGuildContributionLedger(contributionTestConfig())
	mustRegisterGuild(t, ledger, "guild-1")
	mustRegisterGuild(t, ledger, "guild-2")
	mustJoinGuild(t, ledger, "guild-1", "player-1")

	if _, err := ledger.JoinGuild("guild-9", "player-2"); !errors.Is(err, impl.ErrGuildUnknown) {
		t.Fatalf("JoinGuild(unknown guild) = %v, want %v", err, impl.ErrGuildUnknown)
	}
	if _, err := ledger.JoinGuild("guild-1", "Bad Player"); !errors.Is(err, impl.ErrInvalidPlayer) {
		t.Fatalf("JoinGuild(bad player) = %v, want %v", err, impl.ErrInvalidPlayer)
	}
	if _, err := ledger.JoinGuild("guild-1", "player-1"); !errors.Is(err, impl.ErrAlreadyMember) {
		t.Fatalf("JoinGuild(duplicate) = %v, want %v", err, impl.ErrAlreadyMember)
	}
	if _, err := ledger.JoinGuild("guild-2", "player-1"); !errors.Is(err, impl.ErrPlayerInGuild) {
		t.Fatalf("JoinGuild(cross guild) = %v, want %v", err, impl.ErrPlayerInGuild)
	}
	if _, err := ledger.JoinGuildBatch(nil); !errors.Is(err, impl.ErrEmptyBatch) {
		t.Fatalf("JoinGuildBatch(empty) = %v, want %v", err, impl.ErrEmptyBatch)
	}
	duplicate, err := ledger.JoinGuildBatch([]impl.MembershipSeed{
		{GuildID: "guild-1", PlayerID: "player-2"},
		{GuildID: "guild-1", PlayerID: "player-2"},
	})
	if !errors.Is(err, impl.ErrDuplicateInBatch) {
		t.Fatalf("JoinGuildBatch(duplicate) = %v, want %v", err, impl.ErrDuplicateInBatch)
	}
	if duplicate.Joined != 0 {
		t.Fatalf("JoinGuildBatch(duplicate) = %+v, want nothing joined", duplicate)
	}
	stats := ledger.Stats()
	if stats.MembersJoined != 1 || stats.MemberRejects != 6 || stats.Members != 1 {
		t.Fatalf("stats = %+v, want one member and six rejects", stats)
	}
}

func TestContributionRevertAndUnknownRecords(t *testing.T) {
	ledger := impl.NewGuildContributionLedger(contributionTestConfig())
	mustRegisterGuild(t, ledger, "guild-1")
	mustJoinGuild(t, ledger, "guild-1", "player-1")
	mustSettle(t, ledger, "contrib-1", "guild-1", "player-1", 10)
	mustSettle(t, ledger, "contrib-2", "guild-1", "player-1", 20)

	reverted, err := ledger.RevertContribution("contrib-1")
	if err != nil {
		t.Fatalf("RevertContribution(contrib-1) failed: %v", err)
	}
	if !reverted.Reverted || reverted.Amount != 10 {
		t.Fatalf("RevertContribution(contrib-1) = %+v, want a reverted line", reverted)
	}
	row, err := ledger.ContributionOf("guild-1", "player-1")
	if err != nil {
		t.Fatalf("ContributionOf(player-1) failed: %v", err)
	}
	wantRow := impl.MemberStamp{GuildID: "guild-1", PlayerID: "player-1", Total: 20, Settlements: 1, Sequence: 1}
	if row != wantRow {
		t.Fatalf("ContributionOf(player-1) = %+v, want %+v", row, wantRow)
	}
	report, err := ledger.GuildReport("guild-1")
	if err != nil {
		t.Fatalf("GuildReport(guild-1) failed: %v", err)
	}
	wantReport := impl.GuildStamp{GuildID: "guild-1", Members: 1, Settlements: 1, Total: 20}
	if report != wantReport {
		t.Fatalf("GuildReport(guild-1) = %+v, want %+v", report, wantReport)
	}
	if _, err := ledger.RevertContribution("contrib-1"); !errors.Is(err, impl.ErrAlreadyReverted) {
		t.Fatalf("RevertContribution(again) = %v, want %v", err, impl.ErrAlreadyReverted)
	}
	if _, err := ledger.RevertContribution("contrib-9"); !errors.Is(err, impl.ErrContributionUnknown) {
		t.Fatalf("RevertContribution(unknown) = %v, want %v", err, impl.ErrContributionUnknown)
	}
	recent, err := ledger.RecentSettlements("guild-1", 10)
	if err != nil {
		t.Fatalf("RecentSettlements() failed: %v", err)
	}
	if len(recent) != 2 || recent[0].ContributionID != "contrib-2" || recent[1].ContributionID != "contrib-1" {
		t.Fatalf("RecentSettlements() = %+v, want contrib-2 then contrib-1", recent)
	}
	if !recent[1].Reverted {
		t.Fatalf("RecentSettlements()[1] = %+v, want the reverted line kept for audit", recent[1])
	}
	stats := ledger.Stats()
	if stats.Reverted != 1 || stats.RevertRejects != 2 || stats.Settlements != 2 {
		t.Fatalf("stats = %+v, want one reversal and two rejects", stats)
	}
}

func TestContributionGuildCapacityAndRetireFrees(t *testing.T) {
	cfg := contributionTestConfig()
	cfg.MaxGuilds = 2
	ledger := impl.NewGuildContributionLedger(cfg)
	mustRegisterGuild(t, ledger, "guild-1")
	mustRegisterGuild(t, ledger, "guild-2")

	if _, err := ledger.RegisterGuild("guild-3"); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("RegisterGuild(over capacity) = %v, want %v", err, impl.ErrCapacity)
	}
	if _, err := ledger.RetireGuild("guild-1"); err != nil {
		t.Fatalf("RetireGuild(guild-1) failed: %v", err)
	}
	third := mustRegisterGuild(t, ledger, "guild-3")
	if third.GuildID != "guild-3" {
		t.Fatalf("RegisterGuild(guild-3) = %+v, want the freed guild slot", third)
	}
	if got := ledger.GuildCount(); got != 2 {
		t.Fatalf("GuildCount() = %d, want 2", got)
	}
	if got := ledger.Capacity(); got != 2 {
		t.Fatalf("Capacity() = %d, want 2", got)
	}
	if _, err := ledger.RetireGuild("guild-1"); !errors.Is(err, impl.ErrGuildUnknown) {
		t.Fatalf("RetireGuild(retired again) = %v, want %v", err, impl.ErrGuildUnknown)
	}
	stats := ledger.Stats()
	if stats.Retires != 1 || stats.GuildRejects != 1 || stats.Guilds != 2 {
		t.Fatalf("stats = %+v, want one retirement and two live guilds", stats)
	}
}

func TestContributionMemberCapacityAndRetireFrees(t *testing.T) {
	cfg := contributionTestConfig()
	cfg.MaxMembers = 3
	ledger := impl.NewGuildContributionLedger(cfg)
	mustRegisterGuild(t, ledger, "guild-1")
	mustRegisterGuild(t, ledger, "guild-2")
	mustJoinGuild(t, ledger, "guild-1", "player-1")
	mustJoinGuild(t, ledger, "guild-1", "player-2")
	mustJoinGuild(t, ledger, "guild-1", "player-3")

	if _, err := ledger.JoinGuild("guild-1", "player-4"); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("JoinGuild(over capacity) = %v, want %v", err, impl.ErrCapacity)
	}
	if _, err := ledger.RetireGuild("guild-1"); err != nil {
		t.Fatalf("RetireGuild(guild-1) failed: %v", err)
	}
	if got := ledger.MemberCount(); got != 0 {
		t.Fatalf("MemberCount() after retire = %d, want 0", got)
	}
	fourth := mustJoinGuild(t, ledger, "guild-2", "player-4")
	if fourth.PlayerID != "player-4" || fourth.Sequence != 4 {
		t.Fatalf("JoinGuild(player-4) = %+v, want the freed member slot", fourth)
	}
	stats := ledger.Stats()
	if stats.Members != 1 || stats.MemberRejects != 1 || stats.MembersJoined != 4 {
		t.Fatalf("stats = %+v, want one member and one rejected join", stats)
	}
}

func TestContributionSnapshotRestoreKeepsTotals(t *testing.T) {
	ledger := impl.NewGuildContributionLedger(contributionTestConfig())
	mustRegisterGuild(t, ledger, "guild-1")
	mustRegisterGuild(t, ledger, "guild-2")
	mustJoinGuild(t, ledger, "guild-1", "player-1")
	mustJoinGuild(t, ledger, "guild-1", "player-2")
	mustSettle(t, ledger, "contrib-1", "guild-1", "player-1", 10)
	mustSettle(t, ledger, "contrib-2", "guild-1", "player-2", 20)
	if _, err := ledger.RevertContribution("contrib-2"); err != nil {
		t.Fatalf("RevertContribution(contrib-2) failed: %v", err)
	}

	snapshot, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}
	mustJoinGuild(t, ledger, "guild-2", "player-3")
	mustSettle(t, ledger, "contrib-3", "guild-2", "player-3", 30)
	if _, err := ledger.RotateIndex(); err != nil {
		t.Fatalf("RotateIndex() failed: %v", err)
	}

	if err := ledger.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() after restore = %d, want 1", got)
	}
	if got := ledger.MemberCount(); got != 2 {
		t.Fatalf("MemberCount() after restore = %d, want 2", got)
	}
	if got := ledger.SettlementCount(); got != 2 {
		t.Fatalf("SettlementCount() after restore = %d, want 2", got)
	}
	report, err := ledger.GuildReport("guild-1")
	if err != nil {
		t.Fatalf("GuildReport(guild-1) failed: %v", err)
	}
	wantReport := impl.GuildStamp{GuildID: "guild-1", Members: 2, Settlements: 1, Total: 10}
	if report != wantReport {
		t.Fatalf("GuildReport(guild-1) = %+v, want %+v", report, wantReport)
	}
	line, err := ledger.SettlementOf("contrib-2")
	if err != nil {
		t.Fatalf("SettlementOf(contrib-2) failed: %v", err)
	}
	if !line.Reverted || line.Amount != 20 {
		t.Fatalf("SettlementOf(contrib-2) = %+v, want the reverted line restored", line)
	}
	if _, err := ledger.PlayerGuild("player-3"); !errors.Is(err, impl.ErrMemberUnknown) {
		t.Fatalf("PlayerGuild(player-3) after restore = %v, want %v", err, impl.ErrMemberUnknown)
	}
	recent, err := ledger.RecentSettlements("guild-1", 10)
	if err != nil {
		t.Fatalf("RecentSettlements() failed: %v", err)
	}
	if len(recent) != 2 || recent[0].ContributionID != "contrib-2" {
		t.Fatalf("RecentSettlements() = %+v, want the restored order", recent)
	}
	continued := mustSettle(t, ledger, "contrib-3", "guild-1", "player-1", 30)
	if continued.Sequence != 3 || continued.Total != 40 {
		t.Fatalf("SettleContribution(contrib-3) after restore = %+v, want the restored ledger to continue", continued)
	}
	if stats := ledger.Stats(); stats.Restores != 1 || stats.Settled != 3 {
		t.Fatalf("stats = %+v, want one restore and continued settlements", stats)
	}
	if err := ledger.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() after broken restore = %d, want the previous state kept", got)
	}
	if _, err := ledger.PlayerGuild("player-3"); !errors.Is(err, impl.ErrMemberUnknown) {
		t.Fatalf("PlayerGuild(player-3) after broken restore = %v, want %v", err, impl.ErrMemberUnknown)
	}
}

func TestContributionConcurrentDistinctSettles(t *testing.T) {
	cfg := contributionTestConfig()
	cfg.MaxMembers = 40
	cfg.MaxSettlements = 40
	ledger := impl.NewGuildContributionLedger(cfg)
	mustRegisterGuild(t, ledger, "guild-1")

	const workers = 32
	for i := 0; i < workers; i++ {
		mustJoinGuild(t, ledger, "guild-1", fmt.Sprintf("player-%02d", i))
	}
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := ledger.SettleContribution(impl.ContributionSeed{
				ContributionID: fmt.Sprintf("contrib-%02d", i),
				GuildID:        "guild-1",
				PlayerID:       fmt.Sprintf("player-%02d", i),
				Amount:         10,
			})
			if err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent distinct settlement failed: %v", err)
	}

	stats := ledger.Stats()
	if stats.Settled != workers || stats.Settlements != workers || stats.Members != workers {
		t.Fatalf("stats = %+v, want %d independent settlements", stats, workers)
	}
	report, err := ledger.GuildReport("guild-1")
	if err != nil {
		t.Fatalf("GuildReport(guild-1) failed: %v", err)
	}
	wantReport := impl.GuildStamp{GuildID: "guild-1", Members: workers, Settlements: workers, Total: workers * 10}
	if report != wantReport {
		t.Fatalf("GuildReport(guild-1) = %+v, want %+v", report, wantReport)
	}
	top, err := ledger.TopContributors("guild-1", workers)
	if err != nil {
		t.Fatalf("TopContributors() failed: %v", err)
	}
	if len(top) != workers {
		t.Fatalf("TopContributors() returned %d entries, want %d", len(top), workers)
	}
	if top[0].PlayerID != "player-00" || top[0].Rank != 1 || top[workers-1].PlayerID != "player-31" {
		t.Fatalf("TopContributors() = first %+v last %+v, want join-order tie break", top[0], top[workers-1])
	}
}
