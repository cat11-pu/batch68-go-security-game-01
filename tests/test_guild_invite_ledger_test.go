package task

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-guild-invite-ledger"
)

func guildTestConfig() impl.Config {
	return impl.Config{
		InviteTTL:    5,
		MaxGuilds:    32,
		MaxInvites:   64,
		MaxMembers:   16,
		BucketSpan:   1,
		MaxBuckets:   64,
		CompactBatch: 4,
	}
}

func guildSeed(inviteID, guildID, playerID string) impl.InviteSeed {
	return impl.InviteSeed{InviteID: inviteID, GuildID: guildID, PlayerID: playerID}
}

func mustCreateGuildInvite(t *testing.T, ledger *impl.GuildInviteLedger, seed impl.InviteSeed) impl.InviteStamp {
	t.Helper()
	stamp, err := ledger.CreateInvite(seed)
	if err != nil {
		t.Fatalf("CreateInvite(%q) failed: %v", seed.InviteID, err)
	}
	return stamp
}

func mustAcceptGuildInvite(t *testing.T, ledger *impl.GuildInviteLedger, inviteID string) impl.AcceptResult {
	t.Helper()
	result, err := ledger.AcceptInvite(inviteID)
	if err != nil {
		t.Fatalf("AcceptInvite(%q) failed: %v", inviteID, err)
	}
	return result
}

func TestGuildConfigDefaultsAndInitialClock(t *testing.T) {
	ledger := impl.NewGuildInviteLedger(impl.Config{})
	want := impl.Config{
		InviteTTL:    impl.DefaultInviteTTL,
		MaxGuilds:    impl.DefaultMaxGuilds,
		MaxInvites:   impl.DefaultMaxInvites,
		MaxMembers:   impl.DefaultMaxMembers,
		BucketSpan:   impl.DefaultBucketSpan,
		MaxBuckets:   impl.DefaultMaxBuckets,
		CompactBatch: impl.DefaultCompactBatch,
	}
	if got := ledger.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if got := ledger.Clock(); got != 0 {
		t.Fatalf("Clock() = %d, want 0 for a fresh ledger", got)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1 for a fresh ledger", got)
	}
	if err := ledger.Configure(guildTestConfig()); err != nil {
		t.Fatalf("Configure() = %v, want nil", err)
	}
}

func TestGuildConfigureRejectsInvalidBounds(t *testing.T) {
	ledger := impl.NewGuildInviteLedger(guildTestConfig())
	bad := guildTestConfig()
	bad.InviteTTL = 0
	if err := ledger.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero ttl) = %v, want %v", err, impl.ErrBadConfig)
	}
	bad = guildTestConfig()
	bad.MaxMembers = impl.MaxMembersLimit + 1
	if err := ledger.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized roster) = %v, want %v", err, impl.ErrBadConfig)
	}
}

func TestGuildConstructorClipsOutsideBounds(t *testing.T) {
	ledger := impl.NewGuildInviteLedger(impl.Config{
		InviteTTL:    impl.MaxInviteTTLLimit + 1,
		MaxGuilds:    impl.MaxGuildsLimit + 1,
		MaxInvites:   impl.MaxInvitesLimit + 1,
		MaxMembers:   impl.MaxMembersLimit + 1,
		BucketSpan:   impl.MaxBucketSpanLimit + 1,
		MaxBuckets:   impl.MaxBucketsLimit + 1,
		CompactBatch: impl.MaxCompactBatch + 1,
	})
	want := impl.Config{
		InviteTTL:    impl.MaxInviteTTLLimit,
		MaxGuilds:    impl.MaxGuildsLimit,
		MaxInvites:   impl.MaxInvitesLimit,
		MaxMembers:   impl.MaxMembersLimit,
		BucketSpan:   impl.MaxBucketSpanLimit,
		MaxBuckets:   impl.MaxBucketsLimit,
		CompactBatch: impl.MaxCompactBatch,
	}
	if got := ledger.Config(); got != want {
		t.Fatalf("Config() = %+v, want clipped %+v", got, want)
	}
	stamp, err := ledger.CreateInvite(guildSeed("invite-1", "guild-1", "player-1"))
	if err != nil {
		t.Fatalf("CreateInvite() failed: %v", err)
	}
	wantStamp := impl.InviteStamp{
		InviteID:  "invite-1",
		GuildID:   "guild-1",
		PlayerID:  "player-1",
		CreatedAt: 0,
		ExpiresAt: impl.MaxInviteTTLLimit,
		Accepted:  false,
		Revoked:   false,
		Expired:   false,
		Sequence:  1,
	}
	if stamp != wantStamp {
		t.Fatalf("stamp = %+v, want %+v", stamp, wantStamp)
	}
}

func TestGuildCreateInviteAssignsExpiry(t *testing.T) {
	ledger := impl.NewGuildInviteLedger(guildTestConfig())
	stamp := mustCreateGuildInvite(t, ledger, guildSeed("invite-1", "guild-1", "player-1"))
	want := impl.InviteStamp{
		InviteID:  "invite-1",
		GuildID:   "guild-1",
		PlayerID:  "player-1",
		CreatedAt: 0,
		ExpiresAt: 5,
		Accepted:  false,
		Revoked:   false,
		Expired:   false,
		Sequence:  1,
	}
	if stamp != want {
		t.Fatalf("CreateInvite() = %+v, want %+v", stamp, want)
	}
	status, err := ledger.Status("invite-1")
	if err != nil {
		t.Fatalf("Status() failed: %v", err)
	}
	if status != want {
		t.Fatalf("Status() = %+v, want %+v", status, want)
	}
	remaining, err := ledger.Remaining("invite-1")
	if err != nil || remaining != 5 {
		t.Fatalf("Remaining() = %d/%v, want 5", remaining, err)
	}
	report, err := ledger.GuildReport("guild-1")
	if err != nil {
		t.Fatalf("GuildReport() failed: %v", err)
	}
	wantReport := impl.GuildStamp{GuildID: "guild-1", Members: 0, Pending: 1, Accepted: 0, Revoked: 0, Expired: 0}
	if report != wantReport {
		t.Fatalf("GuildReport() = %+v, want %+v", report, wantReport)
	}
	stats := ledger.Stats()
	if stats.Created != 1 || stats.Pending != 1 || stats.Guilds != 1 || stats.Members != 0 {
		t.Fatalf("stats = %+v, want one pending invite in one guild", stats)
	}
}

func TestGuildCreateInviteBatchAddsInOrder(t *testing.T) {
	ledger := impl.NewGuildInviteLedger(guildTestConfig())
	batch, err := ledger.CreateInviteBatch([]impl.InviteSeed{
		guildSeed("invite-1", "guild-1", "player-1"),
		guildSeed("invite-2", "guild-1", "player-2"),
		guildSeed("invite-3", "guild-2", "player-3"),
	})
	if err != nil {
		t.Fatalf("CreateInviteBatch() failed: %v", err)
	}
	if batch.Created != 3 {
		t.Fatalf("CreateInviteBatch() = %+v, want three invites", batch)
	}
	pending, err := ledger.PendingForGuild("guild-1", 10)
	if err != nil {
		t.Fatalf("PendingForGuild() failed: %v", err)
	}
	want := []impl.InviteStamp{
		{InviteID: "invite-1", GuildID: "guild-1", PlayerID: "player-1", CreatedAt: 0, ExpiresAt: 5, Sequence: 1},
		{InviteID: "invite-2", GuildID: "guild-1", PlayerID: "player-2", CreatedAt: 0, ExpiresAt: 5, Sequence: 2},
	}
	if !reflect.DeepEqual(pending, want) {
		t.Fatalf("PendingForGuild() = %+v, want %+v", pending, want)
	}
	player, err := ledger.PendingForPlayer("player-1", 10)
	if err != nil {
		t.Fatalf("PendingForPlayer() failed: %v", err)
	}
	if len(player) != 1 || player[0].InviteID != "invite-1" {
		t.Fatalf("PendingForPlayer() = %+v, want invite-1", player)
	}
	duplicate, err := ledger.CreateInviteBatch([]impl.InviteSeed{
		guildSeed("invite-4", "guild-2", "player-4"),
		guildSeed("invite-4", "guild-2", "player-4"),
	})
	if !errors.Is(err, impl.ErrDuplicateInBatch) {
		t.Fatalf("CreateInviteBatch(duplicate) = %v, want %v", err, impl.ErrDuplicateInBatch)
	}
	if duplicate.Created != 0 {
		t.Fatalf("CreateInviteBatch(duplicate) = %+v, want nothing created", duplicate)
	}
	if _, err := ledger.Status("invite-4"); !errors.Is(err, impl.ErrInviteUnknown) {
		t.Fatalf("Status(invite-4) = %v, want %v", err, impl.ErrInviteUnknown)
	}
	repeated, err := ledger.CreateInviteBatch([]impl.InviteSeed{
		guildSeed("invite-1", "guild-1", "player-1"),
		guildSeed("invite-5", "guild-2", "player-5"),
	})
	if !errors.Is(err, impl.ErrInviteExists) {
		t.Fatalf("CreateInviteBatch(repeated) = %v, want %v", err, impl.ErrInviteExists)
	}
	if repeated.Created != 0 {
		t.Fatalf("CreateInviteBatch(repeated) = %+v, want nothing created", repeated)
	}
	if stats := ledger.Stats(); stats.Created != 3 || stats.Pending != 3 {
		t.Fatalf("stats = %+v, want the rejected batches to leave three invites", stats)
	}
}

func TestGuildAcceptInviteAddsMember(t *testing.T) {
	ledger := impl.NewGuildInviteLedger(guildTestConfig())
	mustCreateGuildInvite(t, ledger, guildSeed("invite-1", "guild-1", "player-1"))

	result := mustAcceptGuildInvite(t, ledger, "invite-1")
	want := impl.AcceptResult{
		InviteID:   "invite-1",
		GuildID:    "guild-1",
		PlayerID:   "player-1",
		Members:    1,
		Clock:      0,
		Order:      1,
		Generation: 1,
	}
	if result != want {
		t.Fatalf("AcceptInvite() = %+v, want %+v", result, want)
	}
	status, err := ledger.Status("invite-1")
	if err != nil {
		t.Fatalf("Status() failed: %v", err)
	}
	if !status.Accepted || status.Revoked || status.Expired {
		t.Fatalf("status = %+v, want an accepted invite", status)
	}
	if remaining, err := ledger.Remaining("invite-1"); err != nil || remaining != 0 {
		t.Fatalf("Remaining(accepted) = %d/%v, want 0", remaining, err)
	}
	member, err := ledger.GuildOfPlayer("guild-1", "player-1")
	if err != nil {
		t.Fatalf("GuildOfPlayer() failed: %v", err)
	}
	wantMember := impl.MemberStamp{GuildID: "guild-1", PlayerID: "player-1", InviteID: "invite-1", JoinedAt: 0, Sequence: 1}
	if member != wantMember {
		t.Fatalf("GuildOfPlayer() = %+v, want %+v", member, wantMember)
	}
	members, err := ledger.MembersOf("guild-1", 10)
	if err != nil {
		t.Fatalf("MembersOf() failed: %v", err)
	}
	if !reflect.DeepEqual(members, []impl.MemberStamp{wantMember}) {
		t.Fatalf("MembersOf() = %+v, want %+v", members, []impl.MemberStamp{wantMember})
	}
	report, err := ledger.GuildReport("guild-1")
	if err != nil {
		t.Fatalf("GuildReport() failed: %v", err)
	}
	wantReport := impl.GuildStamp{GuildID: "guild-1", Members: 1, Pending: 0, Accepted: 1, Revoked: 0, Expired: 0}
	if report != wantReport {
		t.Fatalf("GuildReport() = %+v, want %+v", report, wantReport)
	}
	stats := ledger.Stats()
	if stats.Accepted != 1 || stats.Pending != 0 || stats.Members != 1 {
		t.Fatalf("stats = %+v, want one accepted invite", stats)
	}
}

func TestGuildAcceptInviteBatchAllOrNothing(t *testing.T) {
	ledger := impl.NewGuildInviteLedger(guildTestConfig())
	mustCreateGuildInvite(t, ledger, guildSeed("invite-1", "guild-1", "player-1"))
	mustCreateGuildInvite(t, ledger, guildSeed("invite-2", "guild-1", "player-2"))
	mustCreateGuildInvite(t, ledger, guildSeed("invite-3", "guild-2", "player-3"))

	batch, err := ledger.AcceptInviteBatch([]string{"invite-1", "invite-2", "invite-3"})
	if err != nil {
		t.Fatalf("AcceptInviteBatch() failed: %v", err)
	}
	if batch.Accepted != 3 || batch.Generation != 1 {
		t.Fatalf("AcceptInviteBatch() = %+v, want three acceptances", batch)
	}
	report, err := ledger.GuildReport("guild-1")
	if err != nil {
		t.Fatalf("GuildReport(guild-1) failed: %v", err)
	}
	if report.Members != 2 || report.Pending != 0 {
		t.Fatalf("GuildReport(guild-1) = %+v, want two members", report)
	}
	report, err = ledger.GuildReport("guild-2")
	if err != nil {
		t.Fatalf("GuildReport(guild-2) failed: %v", err)
	}
	if report.Members != 1 || report.Pending != 0 {
		t.Fatalf("GuildReport(guild-2) = %+v, want one member", report)
	}

	mustCreateGuildInvite(t, ledger, guildSeed("invite-4", "guild-2", "player-4"))
	mustCreateGuildInvite(t, ledger, guildSeed("invite-5", "guild-2", "player-5"))
	mustAcceptGuildInvite(t, ledger, "invite-4")
	rejected, err := ledger.AcceptInviteBatch([]string{"invite-4", "invite-5"})
	if !errors.Is(err, impl.ErrInviteAccepted) {
		t.Fatalf("AcceptInviteBatch(repeated) = %v, want %v", err, impl.ErrInviteAccepted)
	}
	if rejected.Accepted != 0 {
		t.Fatalf("AcceptInviteBatch(repeated) = %+v, want nothing accepted", rejected)
	}
	status, err := ledger.Status("invite-5")
	if err != nil {
		t.Fatalf("Status(invite-5) failed: %v", err)
	}
	if status.Accepted || status.Revoked || status.Expired {
		t.Fatalf("status = %+v, want invite-5 still pending", status)
	}
	if stats := ledger.Stats(); stats.Accepted != 4 || stats.Members != 4 {
		t.Fatalf("stats = %+v, want four acceptances and four members", stats)
	}
}

func TestGuildAdvanceExpiresDueInvites(t *testing.T) {
	ledger := impl.NewGuildInviteLedger(guildTestConfig())
	mustCreateGuildInvite(t, ledger, guildSeed("invite-1", "guild-1", "player-1"))
	mustCreateGuildInvite(t, ledger, guildSeed("invite-2", "guild-1", "player-2"))

	upcoming, err := ledger.UpcomingExpiries(10)
	if err != nil {
		t.Fatalf("UpcomingExpiries() failed: %v", err)
	}
	wantUpcoming := []impl.DueInvite{
		{InviteID: "invite-1", GuildID: "guild-1", PlayerID: "player-1", ExpiresAt: 5, Sequence: 1},
		{InviteID: "invite-2", GuildID: "guild-1", PlayerID: "player-2", ExpiresAt: 5, Sequence: 2},
	}
	if !reflect.DeepEqual(upcoming, wantUpcoming) {
		t.Fatalf("UpcomingExpiries() = %+v, want %+v", upcoming, wantUpcoming)
	}
	next, err := ledger.NextExpiry()
	if err != nil {
		t.Fatalf("NextExpiry() failed: %v", err)
	}
	if next.InviteID != "invite-1" || next.ExpiresAt != 5 {
		t.Fatalf("NextExpiry() = %+v, want invite-1 at tick 5", next)
	}
	early, err := ledger.Advance(2)
	if err != nil {
		t.Fatalf("Advance(2) failed: %v", err)
	}
	if early.Clock != 2 || early.Expired != 0 || early.Buckets != 0 {
		t.Fatalf("Advance(2) = %+v, want no expiry", early)
	}
	due, err := ledger.Advance(5)
	if err != nil {
		t.Fatalf("Advance(5) failed: %v", err)
	}
	if due.Clock != 5 || due.Expired != 2 || due.Buckets != 1 {
		t.Fatalf("Advance(5) = %+v, want two expired invites from one bucket", due)
	}
	status, err := ledger.Status("invite-1")
	if err != nil {
		t.Fatalf("Status(invite-1) failed: %v", err)
	}
	if !status.Expired || status.Accepted || status.Revoked {
		t.Fatalf("status = %+v, want an expired invite", status)
	}
	if remaining, err := ledger.Remaining("invite-1"); err != nil || remaining != 0 {
		t.Fatalf("Remaining(expired) = %d/%v, want 0", remaining, err)
	}
	if count := ledger.PendingCount(); count != 0 {
		t.Fatalf("PendingCount() = %d, want 0", count)
	}
	if _, err := ledger.NextExpiry(); !errors.Is(err, impl.ErrNoExpiry) {
		t.Fatalf("NextExpiry() = %v, want %v", err, impl.ErrNoExpiry)
	}
	if stats := ledger.Stats(); stats.Expired != 2 || stats.Pending != 0 {
		t.Fatalf("stats = %+v, want two expiries", stats)
	}
}

func TestGuildAcceptRejectsBadStates(t *testing.T) {
	ledger := impl.NewGuildInviteLedger(guildTestConfig())
	mustCreateGuildInvite(t, ledger, guildSeed("invite-1", "guild-1", "player-1"))
	mustCreateGuildInvite(t, ledger, guildSeed("invite-2", "guild-1", "player-2"))
	mustCreateGuildInvite(t, ledger, guildSeed("invite-3", "guild-1", "player-3"))
	if _, err := ledger.RevokeInvite("invite-2"); err != nil {
		t.Fatalf("RevokeInvite() failed: %v", err)
	}
	mustAcceptGuildInvite(t, ledger, "invite-1")

	if _, err := ledger.AcceptInvite("invite-1"); !errors.Is(err, impl.ErrInviteAccepted) {
		t.Fatalf("AcceptInvite(repeated) = %v, want %v", err, impl.ErrInviteAccepted)
	}
	if _, err := ledger.AcceptInvite("invite-2"); !errors.Is(err, impl.ErrInviteRevoked) {
		t.Fatalf("AcceptInvite(revoked) = %v, want %v", err, impl.ErrInviteRevoked)
	}
	if _, err := ledger.Advance(5); err != nil {
		t.Fatalf("Advance(5) failed: %v", err)
	}
	if _, err := ledger.AcceptInvite("invite-3"); !errors.Is(err, impl.ErrInviteExpired) {
		t.Fatalf("AcceptInvite(expired) = %v, want %v", err, impl.ErrInviteExpired)
	}
	if _, err := ledger.AcceptInvite("invite-9"); !errors.Is(err, impl.ErrInviteUnknown) {
		t.Fatalf("AcceptInvite(unknown) = %v, want %v", err, impl.ErrInviteUnknown)
	}
	stats := ledger.Stats()
	if stats.Accepted != 1 || stats.AcceptRejects != 4 || stats.Revoked != 1 || stats.Expired != 1 {
		t.Fatalf("stats = %+v, want one acceptance and four rejects", stats)
	}
}

func TestGuildCreateRejectsDuplicateAndInvalid(t *testing.T) {
	ledger := impl.NewGuildInviteLedger(guildTestConfig())
	mustCreateGuildInvite(t, ledger, guildSeed("invite-1", "guild-1", "player-1"))

	if _, err := ledger.CreateInvite(guildSeed("invite-1", "guild-1", "player-1")); !errors.Is(err, impl.ErrInviteExists) {
		t.Fatalf("CreateInvite(duplicate) = %v, want %v", err, impl.ErrInviteExists)
	}
	if _, err := ledger.CreateInvite(guildSeed("invite-2", "", "player-2")); !errors.Is(err, impl.ErrInvalidGuild) {
		t.Fatalf("CreateInvite(empty guild) = %v, want %v", err, impl.ErrInvalidGuild)
	}
	if _, err := ledger.CreateInvite(guildSeed("invite-2", "guild-1", "BAD PLAYER")); !errors.Is(err, impl.ErrInvalidPlayer) {
		t.Fatalf("CreateInvite(bad player) = %v, want %v", err, impl.ErrInvalidPlayer)
	}
	if _, err := ledger.CreateInvite(guildSeed("bad id!", "guild-1", "player-2")); !errors.Is(err, impl.ErrInvalidInvite) {
		t.Fatalf("CreateInvite(bad invite) = %v, want %v", err, impl.ErrInvalidInvite)
	}
	if _, err := ledger.CreateInviteBatch(nil); !errors.Is(err, impl.ErrEmptyBatch) {
		t.Fatalf("CreateInviteBatch(empty) = %v, want %v", err, impl.ErrEmptyBatch)
	}
	stats := ledger.Stats()
	if stats.Created != 1 || stats.CreateRejects != 5 || stats.Pending != 1 {
		t.Fatalf("stats = %+v, want one invite and five rejects", stats)
	}
}

func TestGuildAdvanceRejectsClockRegression(t *testing.T) {
	ledger := impl.NewGuildInviteLedger(guildTestConfig())
	mustCreateGuildInvite(t, ledger, guildSeed("invite-1", "guild-1", "player-1"))
	if _, err := ledger.Advance(5); err != nil {
		t.Fatalf("Advance(5) failed: %v", err)
	}
	if _, err := ledger.Advance(3); !errors.Is(err, impl.ErrClockRegression) {
		t.Fatalf("Advance(3) = %v, want %v", err, impl.ErrClockRegression)
	}
	if got := ledger.Clock(); got != 5 {
		t.Fatalf("Clock() = %d, want the rejected advance to keep tick 5", got)
	}
	if stats := ledger.Stats(); stats.Expired != 1 || stats.Clock != 5 {
		t.Fatalf("stats = %+v, want one accepted advance", stats)
	}
}

func TestGuildCapacityRejectsAndRetireFrees(t *testing.T) {
	cfg := guildTestConfig()
	cfg.MaxGuilds = 3
	ledger := impl.NewGuildInviteLedger(cfg)
	mustCreateGuildInvite(t, ledger, guildSeed("invite-1", "guild-1", "player-1"))
	mustCreateGuildInvite(t, ledger, guildSeed("invite-2", "guild-2", "player-2"))
	mustCreateGuildInvite(t, ledger, guildSeed("invite-3", "guild-3", "player-3"))

	if _, err := ledger.CreateInvite(guildSeed("invite-4", "guild-4", "player-4")); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("CreateInvite(over capacity) = %v, want %v", err, impl.ErrCapacity)
	}
	stamp, err := ledger.RetireGuild("guild-1")
	if err != nil {
		t.Fatalf("RetireGuild() failed: %v", err)
	}
	want := impl.GuildStamp{GuildID: "guild-1", Members: 0, Pending: 1, Accepted: 0, Revoked: 0, Expired: 0}
	if stamp != want {
		t.Fatalf("RetireGuild() = %+v, want %+v", stamp, want)
	}
	fourth := mustCreateGuildInvite(t, ledger, guildSeed("invite-4", "guild-4", "player-4"))
	if fourth.Sequence != 4 || fourth.ExpiresAt != 5 {
		t.Fatalf("fourth invite = %+v, want sequence four", fourth)
	}
	if got := ledger.Capacity(); got != 3 {
		t.Fatalf("Capacity() = %d, want 3", got)
	}
	if count := ledger.GuildCount(); count != 3 {
		t.Fatalf("GuildCount() = %d, want 3", count)
	}
	if stats := ledger.Stats(); stats.Retires != 1 || stats.Guilds != 3 {
		t.Fatalf("stats = %+v, want one retirement and three guilds", stats)
	}
}

func TestGuildMemberLimitRejectsAccept(t *testing.T) {
	cfg := guildTestConfig()
	cfg.MaxMembers = 2
	ledger := impl.NewGuildInviteLedger(cfg)
	mustCreateGuildInvite(t, ledger, guildSeed("invite-1", "guild-1", "player-1"))
	mustCreateGuildInvite(t, ledger, guildSeed("invite-2", "guild-1", "player-2"))
	mustCreateGuildInvite(t, ledger, guildSeed("invite-3", "guild-1", "player-3"))
	mustAcceptGuildInvite(t, ledger, "invite-1")
	mustAcceptGuildInvite(t, ledger, "invite-2")

	if _, err := ledger.AcceptInvite("invite-3"); !errors.Is(err, impl.ErrGuildFull) {
		t.Fatalf("AcceptInvite(full guild) = %v, want %v", err, impl.ErrGuildFull)
	}
	status, err := ledger.Status("invite-3")
	if err != nil {
		t.Fatalf("Status() failed: %v", err)
	}
	if status.Accepted || status.Revoked || status.Expired {
		t.Fatalf("status = %+v, want the rejected invite still pending", status)
	}
	report, err := ledger.GuildReport("guild-1")
	if err != nil {
		t.Fatalf("GuildReport() failed: %v", err)
	}
	want := impl.GuildStamp{GuildID: "guild-1", Members: 2, Pending: 1, Accepted: 2, Revoked: 0, Expired: 0}
	if report != want {
		t.Fatalf("GuildReport() = %+v, want %+v", report, want)
	}
	if stats := ledger.Stats(); stats.AcceptRejects != 1 || stats.Members != 2 {
		t.Fatalf("stats = %+v, want one rejected acceptance", stats)
	}
}

func TestGuildSnapshotRestoreKeepsInvites(t *testing.T) {
	ledger := impl.NewGuildInviteLedger(guildTestConfig())
	mustCreateGuildInvite(t, ledger, guildSeed("invite-1", "guild-1", "player-1"))
	mustAcceptGuildInvite(t, ledger, "invite-1")
	mustCreateGuildInvite(t, ledger, guildSeed("invite-2", "guild-1", "player-2"))

	snapshot, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}
	mustCreateGuildInvite(t, ledger, guildSeed("invite-3", "guild-2", "player-3"))
	if _, err := ledger.Advance(5); err != nil {
		t.Fatalf("Advance(5) failed: %v", err)
	}

	if err := ledger.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if got := ledger.Clock(); got != 0 {
		t.Fatalf("Clock() after restore = %d, want 0", got)
	}
	if count := ledger.PendingCount(); count != 1 {
		t.Fatalf("PendingCount() after restore = %d, want 1", count)
	}
	status, err := ledger.Status("invite-1")
	if err != nil {
		t.Fatalf("Status(invite-1) failed: %v", err)
	}
	if !status.Accepted || status.Expired {
		t.Fatalf("status = %+v, want invite-1 accepted", status)
	}
	if _, err := ledger.Status("invite-3"); !errors.Is(err, impl.ErrInviteUnknown) {
		t.Fatalf("Status(invite-3) after restore = %v, want unknown", err)
	}
	member, err := ledger.GuildOfPlayer("guild-1", "player-1")
	if err != nil {
		t.Fatalf("GuildOfPlayer() failed: %v", err)
	}
	if member.InviteID != "invite-1" || member.JoinedAt != 0 {
		t.Fatalf("member = %+v, want the restored roster row", member)
	}
	if remaining, err := ledger.Remaining("invite-2"); err != nil || remaining != 5 {
		t.Fatalf("Remaining(invite-2) = %d/%v, want 5", remaining, err)
	}
	again := mustAcceptGuildInvite(t, ledger, "invite-2")
	if again.Members != 2 || again.Order != 2 {
		t.Fatalf("accept after restore = %+v, want the restored ledger to continue", again)
	}
	stats := ledger.Stats()
	if stats.Restores != 1 || stats.Accepted != 2 || stats.Members != 2 {
		t.Fatalf("stats = %+v, want one restore and continued acceptances", stats)
	}
	if err := ledger.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if got := ledger.Clock(); got != 0 {
		t.Fatalf("Clock() after broken restore = %d, want the previous state kept", got)
	}
}

func TestGuildConcurrentDistinctAccepts(t *testing.T) {
	cfg := guildTestConfig()
	cfg.MaxInvites = 100
	cfg.MaxMembers = 100
	ledger := impl.NewGuildInviteLedger(cfg)

	const workers = 32
	for i := 0; i < workers; i++ {
		mustCreateGuildInvite(t, ledger, guildSeed(
			fmt.Sprintf("invite-%02d", i),
			"guild-1",
			fmt.Sprintf("player-%02d", i),
		))
	}

	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := ledger.AcceptInvite(fmt.Sprintf("invite-%02d", i)); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent distinct accept failed: %v", err)
	}

	stats := ledger.Stats()
	if stats.Accepted != workers || stats.Pending != 0 || stats.Members != workers {
		t.Fatalf("stats = %+v, want %d independent acceptances", stats, workers)
	}
	report, err := ledger.GuildReport("guild-1")
	if err != nil {
		t.Fatalf("GuildReport() failed: %v", err)
	}
	if report.Members != workers || report.Pending != 0 {
		t.Fatalf("GuildReport() = %+v, want %d members", report, workers)
	}
	for i := 0; i < workers; i++ {
		member, err := ledger.GuildOfPlayer("guild-1", fmt.Sprintf("player-%02d", i))
		if err != nil {
			t.Fatalf("GuildOfPlayer(player-%02d) failed: %v", i, err)
		}
		if member.InviteID != fmt.Sprintf("invite-%02d", i) || member.JoinedAt != 0 {
			t.Fatalf("member = %+v, want its own invite", member)
		}
	}
}
