package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-world-boss-loot-split"
)

func testLootConfig() impl.LootConfig {
	return impl.LootConfig{
		MaxBosses:       4,
		MaxParticipants: 61,
		MaxLootPerBoss:  8,
		MaxContribution: 100,
		MaxLootUnits:    100,
		BatchBudget:     4,
	}
}

func newLootSplit(t *testing.T) *impl.WorldBossLootSplit {
	t.Helper()
	return impl.NewWorldBossLootSplit(testLootConfig())
}

func registerBoss(t *testing.T, ledger *impl.WorldBossLootSplit, bossID string) impl.Boss {
	t.Helper()
	boss, err := ledger.RegisterBoss(impl.BossRequest{BossID: bossID})
	if err != nil {
		t.Fatalf("RegisterBoss(%s): %v", bossID, err)
	}
	return boss
}

func addContribution(t *testing.T, ledger *impl.WorldBossLootSplit, bossID, playerID string, amount int) impl.ContributionRecord {
	t.Helper()
	record, err := ledger.AddContribution(bossID, playerID, amount)
	if err != nil {
		t.Fatalf("AddContribution(%s, %s, %d): %v", bossID, playerID, amount, err)
	}
	return record
}

func addLoot(t *testing.T, ledger *impl.WorldBossLootSplit, bossID, lootID string, units int) impl.LootRecord {
	t.Helper()
	loot, err := ledger.AddLoot(bossID, lootID, units)
	if err != nil {
		t.Fatalf("AddLoot(%s, %s, %d): %v", bossID, lootID, units, err)
	}
	return loot
}

func allocateLoot(t *testing.T, ledger *impl.WorldBossLootSplit, bossID, lootID string) impl.Allocation {
	t.Helper()
	allocation, err := ledger.AllocateLoot(bossID, lootID)
	if err != nil {
		t.Fatalf("AllocateLoot(%s, %s): %v", bossID, lootID, err)
	}
	return allocation
}

func runSplitBatch(t *testing.T, ledger *impl.WorldBossLootSplit, bossID string) impl.SplitReport {
	t.Helper()
	report, err := ledger.AllocateBatch(bossID)
	if err != nil {
		t.Fatalf("AllocateBatch(%s): %v", bossID, err)
	}
	return report
}

func TestNewLootSplitReportsEmptyState(t *testing.T) {
	ledger := newLootSplit(t)
	if got := ledger.Config(); got != testLootConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testLootConfig())
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	if got := ledger.BossCount(); got != 0 {
		t.Fatalf("BossCount() = %d, want 0", got)
	}
	if got := ledger.Bosses(3); len(got) != 0 {
		t.Fatalf("Bosses(3) = %+v, want no boss", got)
	}
	if _, ok := ledger.Boss("boss-1"); ok {
		t.Fatal("Boss(boss-1) reported a boss that was never registered")
	}
	if got := ledger.Ranking("boss-1", 5); len(got) != 0 {
		t.Fatalf("Ranking(boss-1, 5) = %+v, want no standing", got)
	}
	if _, ok := ledger.Rank("boss-1", "p1"); ok {
		t.Fatal("Rank reported a standing for an unknown boss")
	}
	if _, ok := ledger.Contribution("boss-1", "p1"); ok {
		t.Fatal("Contribution reported a record for an unknown boss")
	}
	if got := ledger.ParticipantCount("boss-1"); got != 0 {
		t.Fatalf("ParticipantCount(boss-1) = %d, want 0", got)
	}
	if got := ledger.TotalContribution("boss-1"); got != 0 {
		t.Fatalf("TotalContribution(boss-1) = %d, want 0", got)
	}
	if got := ledger.LootCount("boss-1"); got != 0 {
		t.Fatalf("LootCount(boss-1) = %d, want 0", got)
	}
	if got := ledger.Loots("boss-1", 3); len(got) != 0 {
		t.Fatalf("Loots(boss-1, 3) = %+v, want no loot", got)
	}
	if _, ok := ledger.Loot("loot-1"); ok {
		t.Fatal("Loot(loot-1) reported loot that was never registered")
	}
	if _, ok := ledger.Allocation("loot-1"); ok {
		t.Fatal("Allocation(loot-1) reported a split that never happened")
	}
	if _, ok := ledger.Share("loot-1", "p1"); ok {
		t.Fatal("Share reported a share of loot that was never split")
	}
	if got := ledger.AwardsTotal("boss-1"); got != 0 {
		t.Fatalf("AwardsTotal(boss-1) = %d, want 0", got)
	}
	stats := ledger.Stats()
	if stats.Bosses != 0 || stats.Participants != 0 || stats.Contribution != 0 || stats.Loot != 0 {
		t.Fatalf("Stats() = %+v, want an empty ledger", stats)
	}
	if stats.Awards != 0 || stats.AwardUnits != 0 || stats.Splits != 0 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want zero counters", stats)
	}
	if stats.Generation != 1 {
		t.Fatalf("Stats().Generation = %d, want 1", stats.Generation)
	}
	boss := registerBoss(t, ledger, "boss-1")
	want := impl.Boss{BossID: "boss-1", Participants: 0, TotalContribution: 0, Loot: 0, Awards: 0, Sequence: 1, Generation: 1}
	if boss != want {
		t.Fatalf("RegisterBoss(boss-1) = %+v, want %+v", boss, want)
	}
}

func TestConfigureReplacesBounds(t *testing.T) {
	ledger := newLootSplit(t)
	tight := impl.LootConfig{MaxBosses: 2, MaxParticipants: 3, MaxLootPerBoss: 2, MaxContribution: 20, MaxLootUnits: 30, BatchBudget: 2}
	if err := ledger.Configure(tight); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	if got := ledger.Config(); got != tight {
		t.Fatalf("Config() = %+v, want %+v", got, tight)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2 after reconfiguration", got)
	}
	registerBoss(t, ledger, "boss-1")
	registerBoss(t, ledger, "boss-2")
	if _, err := ledger.RegisterBoss(impl.BossRequest{BossID: "boss-3"}); !errors.Is(err, impl.ErrBossLimit) {
		t.Fatalf("RegisterBoss past the configured bosses = %v, want ErrBossLimit", err)
	}
	addContribution(t, ledger, "boss-1", "p1", 20)
	addContribution(t, ledger, "boss-1", "p2", 1)
	addContribution(t, ledger, "boss-1", "p3", 1)
	if _, err := ledger.AddContribution("boss-1", "p4", 1); !errors.Is(err, impl.ErrParticipantLimit) {
		t.Fatalf("AddContribution past the participant capacity = %v, want ErrParticipantLimit", err)
	}
	if _, err := ledger.AddContribution("boss-1", "p1", 1); !errors.Is(err, impl.ErrContributionCap) {
		t.Fatalf("AddContribution past the contribution cap = %v, want ErrContributionCap", err)
	}
	addLoot(t, ledger, "boss-1", "loot-1", 30)
	addLoot(t, ledger, "boss-1", "loot-2", 30)
	if _, err := ledger.AddLoot("boss-1", "loot-3", 10); !errors.Is(err, impl.ErrLootLimit) {
		t.Fatalf("AddLoot past the configured loot = %v, want ErrLootLimit", err)
	}
	boss, ok := ledger.Boss("boss-1")
	if !ok || boss.Participants != 3 || boss.TotalContribution != 22 || boss.Loot != 2 {
		t.Fatalf("Boss(boss-1) = %+v/%v, want three participants and two loot records", boss, ok)
	}
	stats := ledger.Stats()
	if stats.Bosses != 2 || stats.Participants != 3 || stats.Contribution != 22 || stats.Loot != 2 {
		t.Fatalf("Stats() = %+v, want two bosses and three participants", stats)
	}
	if stats.Rejected != 4 || stats.Generation != 2 {
		t.Fatalf("Stats() = %+v, want four rejections at generation 2", stats)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	ledger := newLootSplit(t)
	base := ledger.Config()
	invalid := []impl.LootConfig{
		{MaxBosses: 0, MaxParticipants: 61, MaxLootPerBoss: 8, MaxContribution: 100, MaxLootUnits: 100, BatchBudget: 4},
		{MaxBosses: 4, MaxParticipants: 0, MaxLootPerBoss: 8, MaxContribution: 100, MaxLootUnits: 100, BatchBudget: 4},
		{MaxBosses: 4, MaxParticipants: 61, MaxLootPerBoss: 0, MaxContribution: 100, MaxLootUnits: 100, BatchBudget: 4},
		{MaxBosses: 4, MaxParticipants: 61, MaxLootPerBoss: 8, MaxContribution: 0, MaxLootUnits: 100, BatchBudget: 4},
		{MaxBosses: 4, MaxParticipants: 61, MaxLootPerBoss: 8, MaxContribution: 100, MaxLootUnits: 0, BatchBudget: 4},
		{MaxBosses: 4, MaxParticipants: 61, MaxLootPerBoss: 8, MaxContribution: 100, MaxLootUnits: 100, BatchBudget: 0},
	}
	for i, cfg := range invalid {
		if err := ledger.Configure(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("Configure(invalid %d) = %v, want ErrInvalidArgument", i, err)
		}
		if got := ledger.Config(); got != base {
			t.Fatalf("Config() after invalid %d = %+v, want the original bounds", i, got)
		}
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() after rejected bounds = %d, want 1", got)
	}
	if got := ledger.Stats().Generation; got != 1 {
		t.Fatalf("Stats().Generation after rejected bounds = %d, want 1", got)
	}
}

func TestRegisterBossCreatesRecord(t *testing.T) {
	ledger := newLootSplit(t)
	first := registerBoss(t, ledger, "boss-1")
	want := impl.Boss{BossID: "boss-1", Participants: 0, TotalContribution: 0, Loot: 0, Awards: 0, Sequence: 1, Generation: 1}
	if first != want {
		t.Fatalf("RegisterBoss(boss-1) = %+v, want %+v", first, want)
	}
	second := registerBoss(t, ledger, "boss-2")
	if second.Sequence != 2 {
		t.Fatalf("RegisterBoss(boss-2) = %+v, want sequence 2", second)
	}
	stored, ok := ledger.Boss("boss-2")
	if !ok || stored != second {
		t.Fatalf("Boss(boss-2) = %+v/%v, want the registered boss", stored, ok)
	}
	if _, ok := ledger.Boss("boss-9"); ok {
		t.Fatal("Boss(boss-9) reported a boss that was never registered")
	}
	if got := ledger.BossCount(); got != 2 {
		t.Fatalf("BossCount() = %d, want 2", got)
	}
	limited := ledger.Bosses(1)
	if len(limited) != 1 || limited[0].BossID != "boss-1" {
		t.Fatalf("Bosses(1) = %+v, want only boss-1", limited)
	}
	if got := ledger.Bosses(0); len(got) != 0 {
		t.Fatalf("Bosses(0) = %+v, want no boss", got)
	}
	if _, err := ledger.RegisterBoss(impl.BossRequest{BossID: "boss-1"}); !errors.Is(err, impl.ErrBossExists) {
		t.Fatalf("duplicate RegisterBoss = %v, want ErrBossExists", err)
	}
	if _, err := ledger.RegisterBoss(impl.BossRequest{BossID: ""}); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("RegisterBoss with an empty identifier = %v, want ErrInvalidArgument", err)
	}
	stats := ledger.Stats()
	if stats.Bosses != 2 || stats.Rejected != 2 || stats.Generation != 1 {
		t.Fatalf("Stats() = %+v, want two bosses and two rejections", stats)
	}
}

func TestRegisterBossRejectsInvalidRequest(t *testing.T) {
	cfg := testLootConfig()
	cfg.MaxBosses = 2
	ledger := impl.NewWorldBossLootSplit(cfg)
	if _, err := ledger.RegisterBoss(impl.BossRequest{BossID: ""}); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("RegisterBoss with an empty identifier = %v, want ErrInvalidArgument", err)
	}
	registerBoss(t, ledger, "boss-1")
	registerBoss(t, ledger, "boss-2")
	if _, err := ledger.RegisterBoss(impl.BossRequest{BossID: "boss-3"}); !errors.Is(err, impl.ErrBossLimit) {
		t.Fatalf("RegisterBoss past the boss capacity = %v, want ErrBossLimit", err)
	}
	if _, err := ledger.RegisterBoss(impl.BossRequest{BossID: "boss-1"}); !errors.Is(err, impl.ErrBossExists) {
		t.Fatalf("duplicate RegisterBoss = %v, want ErrBossExists", err)
	}
	stats := ledger.Stats()
	if stats.Bosses != 2 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want two bosses and three rejections", stats)
	}
}

func TestContributionAccumulates(t *testing.T) {
	ledger := newLootSplit(t)
	registerBoss(t, ledger, "boss-1")
	first := addContribution(t, ledger, "boss-1", "p1", 30)
	want := impl.ContributionRecord{BossID: "boss-1", PlayerID: "p1", Amount: 30, Entries: 1, Position: 1, Sequence: 2, Generation: 1}
	if first != want {
		t.Fatalf("AddContribution(boss-1, p1, 30) = %+v, want %+v", first, want)
	}
	second := addContribution(t, ledger, "boss-1", "p1", 20)
	if second.Amount != 50 || second.Entries != 2 || second.Position != 1 || second.Sequence != 2 {
		t.Fatalf("AddContribution(boss-1, p1, 20) = %+v, want fifty over two entries at position 1", second)
	}
	third := addContribution(t, ledger, "boss-1", "p2", 40)
	if third.Amount != 40 || third.Entries != 1 || third.Position != 2 || third.Sequence != 3 {
		t.Fatalf("AddContribution(boss-1, p2, 40) = %+v, want position 2 at sequence 3", third)
	}
	stored, ok := ledger.Contribution("boss-1", "p1")
	if !ok || stored != second {
		t.Fatalf("Contribution(boss-1, p1) = %+v/%v, want the accumulated record", stored, ok)
	}
	if _, ok := ledger.Contribution("boss-1", "ghost"); ok {
		t.Fatal("Contribution reported a player that never joined")
	}
	boss, ok := ledger.Boss("boss-1")
	if !ok || boss.Participants != 2 || boss.TotalContribution != 90 || boss.Loot != 0 {
		t.Fatalf("Boss(boss-1) = %+v/%v, want two participants worth ninety contribution", boss, ok)
	}
	if got := ledger.ParticipantCount("boss-1"); got != 2 {
		t.Fatalf("ParticipantCount(boss-1) = %d, want 2", got)
	}
	if got := ledger.TotalContribution("boss-1"); got != 90 {
		t.Fatalf("TotalContribution(boss-1) = %d, want 90", got)
	}
	if _, err := ledger.AddContribution("boss-1", "p1", 51); !errors.Is(err, impl.ErrContributionCap) {
		t.Fatalf("AddContribution past the cap = %v, want ErrContributionCap", err)
	}
	final := addContribution(t, ledger, "boss-1", "p1", 50)
	if final.Amount != 100 || final.Entries != 3 {
		t.Fatalf("AddContribution up to the cap = %+v, want one hundred over three entries", final)
	}
	if got := ledger.TotalContribution("boss-1"); got != 140 {
		t.Fatalf("TotalContribution(boss-1) = %d, want 140", got)
	}
	ranking := ledger.Ranking("boss-1", 5)
	if len(ranking) != 2 || ranking[0].PlayerID != "p1" || ranking[0].Position != 1 || ranking[1].PlayerID != "p2" {
		t.Fatalf("Ranking(boss-1, 5) = %+v, want p1 before p2", ranking)
	}
	stats := ledger.Stats()
	if stats.Bosses != 1 || stats.Participants != 2 || stats.Contribution != 140 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want two participants worth one hundred forty contribution", stats)
	}
}

func TestRankingOrdersByContribution(t *testing.T) {
	ledger := newLootSplit(t)
	registerBoss(t, ledger, "boss-1")
	addContribution(t, ledger, "boss-1", "p1", 30)
	addContribution(t, ledger, "boss-1", "p2", 50)
	addContribution(t, ledger, "boss-1", "p3", 50)
	addContribution(t, ledger, "boss-1", "p4", 30)
	ranking := ledger.Ranking("boss-1", 10)
	if len(ranking) != 4 {
		t.Fatalf("Ranking(boss-1, 10) has %d standings, want 4", len(ranking))
	}
	want := []struct {
		player   string
		position int
		amount   int
	}{
		{"p2", 1, 50},
		{"p3", 2, 50},
		{"p1", 3, 30},
		{"p4", 4, 30},
	}
	for i, entry := range want {
		if ranking[i].PlayerID != entry.player || ranking[i].Position != entry.position || ranking[i].Contribution != entry.amount {
			t.Fatalf("Ranking[%d] = %+v, want %s at position %d with %d contribution", i, ranking[i], entry.player, entry.position, entry.amount)
		}
	}
	top := ledger.Ranking("boss-1", 2)
	if len(top) != 2 || top[0].PlayerID != "p2" || top[1].PlayerID != "p3" {
		t.Fatalf("Ranking(boss-1, 2) = %+v, want the two leaders", top)
	}
	if got := ledger.Ranking("boss-1", 0); len(got) != 0 {
		t.Fatalf("Ranking(boss-1, 0) = %+v, want no standing", got)
	}
	if got := ledger.Ranking("boss-9", 5); len(got) != 0 {
		t.Fatalf("Ranking(boss-9, 5) = %+v, want no standing", got)
	}
	standing, ok := ledger.Rank("boss-1", "p4")
	wantStanding := impl.Standing{BossID: "boss-1", PlayerID: "p4", Position: 4, Contribution: 30, JoinPosition: 4, Generation: 1}
	if !ok || standing != wantStanding {
		t.Fatalf("Rank(boss-1, p4) = %+v/%v, want %+v", standing, ok, wantStanding)
	}
	if _, ok := ledger.Rank("boss-1", "ghost"); ok {
		t.Fatal("Rank reported a standing for a player that never joined")
	}
	boss, _ := ledger.Boss("boss-1")
	if boss.TotalContribution != 160 || boss.Participants != 4 {
		t.Fatalf("Boss(boss-1) = %+v, want four participants worth one hundred sixty contribution", boss)
	}
}

func TestContributionRejectsInvalidInput(t *testing.T) {
	cfg := testLootConfig()
	cfg.MaxParticipants = 2
	ledger := impl.NewWorldBossLootSplit(cfg)
	registerBoss(t, ledger, "boss-1")
	invalid := []struct {
		bossID   string
		playerID string
		amount   int
		want     error
	}{
		{"", "p1", 1, impl.ErrInvalidArgument},
		{"boss-1", "", 1, impl.ErrInvalidArgument},
		{"boss-1", "p1", 0, impl.ErrInvalidArgument},
		{"boss-1", "p1", -1, impl.ErrInvalidArgument},
		{"boss-9", "p1", 1, impl.ErrBossMissing},
	}
	for i, entry := range invalid {
		if _, err := ledger.AddContribution(entry.bossID, entry.playerID, entry.amount); !errors.Is(err, entry.want) {
			t.Fatalf("AddContribution(invalid %d) = %v, want %v", i, err, entry.want)
		}
	}
	addContribution(t, ledger, "boss-1", "p1", 50)
	addContribution(t, ledger, "boss-1", "p2", 50)
	if _, err := ledger.AddContribution("boss-1", "p3", 1); !errors.Is(err, impl.ErrParticipantLimit) {
		t.Fatalf("AddContribution past the participant capacity = %v, want ErrParticipantLimit", err)
	}
	if _, err := ledger.AddContribution("boss-1", "p1", 51); !errors.Is(err, impl.ErrContributionCap) {
		t.Fatalf("AddContribution past the contribution cap = %v, want ErrContributionCap", err)
	}
	stats := ledger.Stats()
	if stats.Participants != 2 || stats.Contribution != 100 || stats.Rejected != 7 {
		t.Fatalf("Stats() = %+v, want two participants, one hundred contribution and seven rejections", stats)
	}
}

func TestAddLootCreatesPendingLoot(t *testing.T) {
	ledger := newLootSplit(t)
	registerBoss(t, ledger, "boss-1")
	first := addLoot(t, ledger, "boss-1", "loot-1", 30)
	want := impl.LootRecord{LootID: "loot-1", BossID: "boss-1", Units: 30, State: impl.LootPending, Sequence: 2, Generation: 1}
	if first != want {
		t.Fatalf("AddLoot(boss-1, loot-1, 30) = %+v, want %+v", first, want)
	}
	second := addLoot(t, ledger, "boss-1", "loot-2", 40)
	if second.Sequence != 3 || second.Units != 40 || second.State != impl.LootPending {
		t.Fatalf("AddLoot(boss-1, loot-2, 40) = %+v, want sequence 3", second)
	}
	stored, ok := ledger.Loot("loot-1")
	if !ok || stored != first {
		t.Fatalf("Loot(loot-1) = %+v/%v, want the pending loot", stored, ok)
	}
	if got := ledger.LootCount("boss-1"); got != 2 {
		t.Fatalf("LootCount(boss-1) = %d, want 2", got)
	}
	limited := ledger.Loots("boss-1", 1)
	if len(limited) != 1 || limited[0].LootID != "loot-1" {
		t.Fatalf("Loots(boss-1, 1) = %+v, want only loot-1", limited)
	}
	if got := ledger.Loots("boss-1", 0); len(got) != 0 {
		t.Fatalf("Loots(boss-1, 0) = %+v, want no loot", got)
	}
	if _, err := ledger.AddLoot("boss-1", "loot-1", 10); !errors.Is(err, impl.ErrLootExists) {
		t.Fatalf("duplicate AddLoot = %v, want ErrLootExists", err)
	}
	invalid := []struct {
		bossID string
		lootID string
		units  int
		want   error
	}{
		{"boss-1", "", 10, impl.ErrInvalidArgument},
		{"boss-1", "loot-3", 0, impl.ErrInvalidArgument},
		{"boss-1", "loot-3", -1, impl.ErrInvalidArgument},
		{"boss-1", "loot-3", 101, impl.ErrInvalidArgument},
		{"boss-9", "loot-3", 10, impl.ErrBossMissing},
	}
	for i, entry := range invalid {
		if _, err := ledger.AddLoot(entry.bossID, entry.lootID, entry.units); !errors.Is(err, entry.want) {
			t.Fatalf("AddLoot(invalid %d) = %v, want %v", i, err, entry.want)
		}
	}
	stats := ledger.Stats()
	if stats.Loot != 2 || stats.Rejected != 6 {
		t.Fatalf("Stats() = %+v, want two loot records and six rejections", stats)
	}
}

func TestAllocateLootSplitsUnits(t *testing.T) {
	ledger := newLootSplit(t)
	registerBoss(t, ledger, "boss-1")
	addContribution(t, ledger, "boss-1", "p1", 10)
	addContribution(t, ledger, "boss-1", "p2", 10)
	addContribution(t, ledger, "boss-1", "p3", 10)
	addLoot(t, ledger, "boss-1", "loot-1", 10)
	allocation := allocateLoot(t, ledger, "boss-1", "loot-1")
	want := impl.Allocation{BossID: "boss-1", LootID: "loot-1", Units: 10, Participants: 3, Base: 3, Extra: 1, Sequence: 6, Generation: 1}
	if allocation != want {
		t.Fatalf("AllocateLoot(boss-1, loot-1) = %+v, want %+v", allocation, want)
	}
	stored, ok := ledger.Allocation("loot-1")
	if !ok || stored != allocation {
		t.Fatalf("Allocation(loot-1) = %+v/%v, want the split summary", stored, ok)
	}
	shares := []struct {
		player string
		units  int
		join   int
	}{
		{"p1", 4, 1},
		{"p2", 3, 2},
		{"p3", 3, 3},
	}
	for _, entry := range shares {
		share, ok := ledger.Share("loot-1", entry.player)
		wantShare := impl.Share{BossID: "boss-1", LootID: "loot-1", PlayerID: entry.player, Units: entry.units, JoinPosition: entry.join, Generation: 1}
		if !ok || share != wantShare {
			t.Fatalf("Share(loot-1, %s) = %+v/%v, want %+v", entry.player, share, ok, wantShare)
		}
	}
	loot, _ := ledger.Loot("loot-1")
	if loot.State != impl.LootAwarded {
		t.Fatalf("Loot(loot-1) = %+v, want the loot awarded", loot)
	}
	boss, _ := ledger.Boss("boss-1")
	if boss.Loot != 1 || boss.Awards != 1 || boss.Participants != 3 || boss.TotalContribution != 30 {
		t.Fatalf("Boss(boss-1) = %+v, want one award over three participants", boss)
	}
	if got := ledger.AwardsTotal("boss-1"); got != 10 {
		t.Fatalf("AwardsTotal(boss-1) = %d, want 10", got)
	}
	if _, err := ledger.AllocateLoot("boss-1", "loot-1"); !errors.Is(err, impl.ErrLootAwarded) {
		t.Fatalf("repeated AllocateLoot = %v, want ErrLootAwarded", err)
	}
	addContribution(t, ledger, "boss-1", "p4", 1)
	if _, ok := ledger.Share("loot-1", "p4"); ok {
		t.Fatal("Share reported a share for a player that joined after the split")
	}
	stats := ledger.Stats()
	if stats.Awards != 1 || stats.AwardUnits != 10 || stats.Splits != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one split worth ten units and one rejection", stats)
	}
}

func TestAllocateLootRejectsInvalidLoot(t *testing.T) {
	ledger := newLootSplit(t)
	registerBoss(t, ledger, "boss-1")
	registerBoss(t, ledger, "boss-2")
	addLoot(t, ledger, "boss-1", "loot-1", 10)
	if _, err := ledger.AllocateLoot("boss-1", "loot-1"); !errors.Is(err, impl.ErrNoParticipants) {
		t.Fatalf("AllocateLoot without participants = %v, want ErrNoParticipants", err)
	}
	addContribution(t, ledger, "boss-1", "p1", 10)
	invalid := []struct {
		bossID string
		lootID string
		want   error
	}{
		{"", "loot-1", impl.ErrInvalidArgument},
		{"boss-1", "", impl.ErrInvalidArgument},
		{"boss-1", "ghost", impl.ErrLootMissing},
		{"boss-2", "loot-1", impl.ErrLootMissing},
		{"boss-9", "loot-1", impl.ErrBossMissing},
	}
	for i, entry := range invalid {
		if _, err := ledger.AllocateLoot(entry.bossID, entry.lootID); !errors.Is(err, entry.want) {
			t.Fatalf("AllocateLoot(invalid %d) = %v, want %v", i, err, entry.want)
		}
	}
	allocateLoot(t, ledger, "boss-1", "loot-1")
	if _, err := ledger.AllocateLoot("boss-1", "loot-1"); !errors.Is(err, impl.ErrLootAwarded) {
		t.Fatalf("repeated AllocateLoot = %v, want ErrLootAwarded", err)
	}
	addLoot(t, ledger, "boss-1", "loot-2", 10)
	if _, ok := ledger.Share("loot-2", "p1"); ok {
		t.Fatal("Share reported a share of loot that was never split")
	}
	stats := ledger.Stats()
	if stats.Splits != 1 || stats.Rejected != 7 {
		t.Fatalf("Stats() = %+v, want one split and seven rejections", stats)
	}
}

func TestSplitRemainderFollowsJoinOrder(t *testing.T) {
	ledger := newLootSplit(t)
	registerBoss(t, ledger, "boss-1")
	for i := 1; i <= 5; i++ {
		addContribution(t, ledger, "boss-1", fmt.Sprintf("p%d", i), 10)
	}
	addLoot(t, ledger, "boss-1", "loot-1", 7)
	addLoot(t, ledger, "boss-1", "loot-2", 2)
	first := allocateLoot(t, ledger, "boss-1", "loot-1")
	if first.Participants != 5 || first.Base != 1 || first.Extra != 2 || first.Units != 7 {
		t.Fatalf("AllocateLoot(loot-1) = %+v, want base 1 and two extra units", first)
	}
	wantFirst := []int{2, 2, 1, 1, 1}
	for i, units := range wantFirst {
		share, ok := ledger.Share("loot-1", fmt.Sprintf("p%d", i+1))
		if !ok || share.Units != units || share.JoinPosition != i+1 {
			t.Fatalf("Share(loot-1, p%d) = %+v/%v, want %d units", i+1, share, ok, units)
		}
	}
	second := allocateLoot(t, ledger, "boss-1", "loot-2")
	if second.Participants != 5 || second.Base != 0 || second.Extra != 2 || second.Units != 2 {
		t.Fatalf("AllocateLoot(loot-2) = %+v, want base 0 and two extra units", second)
	}
	wantSecond := []int{1, 1, 0, 0, 0}
	for i, units := range wantSecond {
		share, ok := ledger.Share("loot-2", fmt.Sprintf("p%d", i+1))
		if !ok || share.Units != units {
			t.Fatalf("Share(loot-2, p%d) = %+v/%v, want %d units", i+1, share, ok, units)
		}
	}
	if got := ledger.AwardsTotal("boss-1"); got != 9 {
		t.Fatalf("AwardsTotal(boss-1) = %d, want 9", got)
	}
	stats := ledger.Stats()
	if stats.Awards != 2 || stats.AwardUnits != 9 || stats.Splits != 2 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want two splits worth nine units", stats)
	}
}

func TestAllocateBatchStaysWithinBudget(t *testing.T) {
	cfg := testLootConfig()
	cfg.MaxBosses = 2
	cfg.MaxParticipants = 10
	cfg.MaxLootPerBoss = 6
	cfg.BatchBudget = 2
	ledger := impl.NewWorldBossLootSplit(cfg)
	registerBoss(t, ledger, "boss-1")
	registerBoss(t, ledger, "boss-2")
	for i := 1; i <= 5; i++ {
		addContribution(t, ledger, "boss-1", fmt.Sprintf("p%d", i), 10)
	}
	for i := 0; i < 6; i++ {
		addLoot(t, ledger, "boss-1", fmt.Sprintf("loot-%d", i), 5)
	}
	empty := runSplitBatch(t, ledger, "boss-2")
	wantEmpty := impl.SplitReport{Examined: 0, Awarded: 0, Retained: 0, Units: 0, BudgetLeft: 2, Generation: 1}
	if empty != wantEmpty {
		t.Fatalf("AllocateBatch(boss-2) = %+v, want %+v", empty, wantEmpty)
	}
	for round := 0; round < 3; round++ {
		report := runSplitBatch(t, ledger, "boss-1")
		want := impl.SplitReport{Examined: 2, Awarded: 2, Retained: 0, Units: 10, BudgetLeft: 0, Generation: 1}
		if report != want {
			t.Fatalf("AllocateBatch(boss-1) round %d = %+v, want %+v", round+1, report, want)
		}
	}
	last := runSplitBatch(t, ledger, "boss-1")
	if last != (impl.SplitReport{Examined: 2, Awarded: 0, Retained: 2, Units: 0, BudgetLeft: 0, Generation: 1}) {
		t.Fatalf("AllocateBatch(boss-1) after every loot was split = %+v, want two retained", last)
	}
	for i := 0; i < 6; i++ {
		loot, ok := ledger.Loot(fmt.Sprintf("loot-%d", i))
		if !ok || loot.State != impl.LootAwarded {
			t.Fatalf("Loot(loot-%d) = %+v/%v, want awarded loot", i, loot, ok)
		}
	}
	if got := ledger.AwardsTotal("boss-1"); got != 30 {
		t.Fatalf("AwardsTotal(boss-1) = %d, want 30", got)
	}
	stats := ledger.Stats()
	if stats.Awards != 6 || stats.AwardUnits != 30 || stats.Splits != 6 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want six splits worth thirty units", stats)
	}
	boss, _ := ledger.Boss("boss-1")
	if boss.Loot != 6 || boss.Awards != 6 {
		t.Fatalf("Boss(boss-1) = %+v, want six loot records and six awards", boss)
	}
}

func TestSnapshotRestoresSplit(t *testing.T) {
	cfg := testLootConfig()
	cfg.MaxParticipants = 20
	cfg.MaxLootPerBoss = 4
	ledger := impl.NewWorldBossLootSplit(cfg)
	registerBoss(t, ledger, "boss-1")
	addContribution(t, ledger, "boss-1", "p1", 60)
	addContribution(t, ledger, "boss-1", "p2", 40)
	addLoot(t, ledger, "boss-1", "loot-1", 9)
	addLoot(t, ledger, "boss-1", "loot-2", 6)
	allocateLoot(t, ledger, "boss-1", "loot-1")
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	fresh := impl.NewWorldBossLootSplit(impl.LootConfig{MaxBosses: 1, MaxParticipants: 1, MaxLootPerBoss: 1, MaxContribution: 1, MaxLootUnits: 1, BatchBudget: 1})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != cfg {
		t.Fatalf("Config() after restore = %+v, want the checkpointed bounds", got)
	}
	if got := fresh.Generation(); got != 1 {
		t.Fatalf("Generation() after restore = %d, want 1", got)
	}
	if got := fresh.BossCount(); got != 1 {
		t.Fatalf("BossCount() after restore = %d, want 1", got)
	}
	boss, ok := fresh.Boss("boss-1")
	if !ok || boss.Participants != 2 || boss.TotalContribution != 100 || boss.Loot != 2 || boss.Awards != 1 {
		t.Fatalf("Boss(boss-1) after restore = %+v/%v, want two participants and two loot records", boss, ok)
	}
	ranking := fresh.Ranking("boss-1", 5)
	if len(ranking) != 2 || ranking[0].PlayerID != "p1" || ranking[1].PlayerID != "p2" {
		t.Fatalf("Ranking(boss-1, 5) after restore = %+v, want p1 then p2", ranking)
	}
	firstLoot, ok := fresh.Loot("loot-1")
	if !ok || firstLoot.State != impl.LootAwarded || firstLoot.Units != 9 {
		t.Fatalf("Loot(loot-1) after restore = %+v/%v, want the awarded loot", firstLoot, ok)
	}
	secondLoot, ok := fresh.Loot("loot-2")
	if !ok || secondLoot.State != impl.LootPending || secondLoot.Units != 6 {
		t.Fatalf("Loot(loot-2) after restore = %+v/%v, want pending loot", secondLoot, ok)
	}
	allocation, ok := fresh.Allocation("loot-1")
	if !ok || allocation.Participants != 2 || allocation.Base != 4 || allocation.Extra != 1 || allocation.Units != 9 {
		t.Fatalf("Allocation(loot-1) after restore = %+v/%v, want the checkpointed split", allocation, ok)
	}
	firstShare, ok := fresh.Share("loot-1", "p1")
	if !ok || firstShare.Units != 5 {
		t.Fatalf("Share(loot-1, p1) after restore = %+v/%v, want 5 units", firstShare, ok)
	}
	secondShare, ok := fresh.Share("loot-1", "p2")
	if !ok || secondShare.Units != 4 {
		t.Fatalf("Share(loot-1, p2) after restore = %+v/%v, want 4 units", secondShare, ok)
	}
	if got := fresh.AwardsTotal("boss-1"); got != 9 {
		t.Fatalf("AwardsTotal(boss-1) after restore = %d, want 9", got)
	}
	stats := fresh.Stats()
	if stats.Bosses != 1 || stats.Participants != 2 || stats.Contribution != 100 || stats.Loot != 2 {
		t.Fatalf("Stats() after restore = %+v, want one boss with two loot records", stats)
	}
	if stats.Awards != 1 || stats.AwardUnits != 9 || stats.Splits != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() after restore = %+v, want one split worth nine units", stats)
	}
	continued := allocateLoot(t, fresh, "boss-1", "loot-2")
	if continued.Base != 3 || continued.Extra != 0 || continued.Units != 6 {
		t.Fatalf("AllocateLoot(loot-2) after restore = %+v, want two shares of three units", continued)
	}
	if got := fresh.AwardsTotal("boss-1"); got != 15 {
		t.Fatalf("AwardsTotal(boss-1) after continuing = %d, want 15", got)
	}
}

func TestParallelAllocationsForSeparateLoot(t *testing.T) {
	cfg := testLootConfig()
	cfg.MaxLootPerBoss = 8
	ledger := impl.NewWorldBossLootSplit(cfg)
	registerBoss(t, ledger, "boss-1")
	for i := 1; i <= 4; i++ {
		addContribution(t, ledger, "boss-1", fmt.Sprintf("p%d", i), 10)
	}
	const drops = 6
	for i := 0; i < drops; i++ {
		addLoot(t, ledger, "boss-1", fmt.Sprintf("loot-%d", i), 8)
	}
	var wg sync.WaitGroup
	allocations := make(chan impl.Allocation, drops)
	failures := make(chan error, drops)
	for i := 0; i < drops; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			allocation, err := ledger.AllocateLoot("boss-1", fmt.Sprintf("loot-%d", index))
			if err != nil {
				failures <- err
				return
			}
			allocations <- allocation
		}(i)
	}
	wg.Wait()
	close(allocations)
	close(failures)
	for err := range failures {
		t.Fatalf("parallel AllocateLoot: %v", err)
	}
	seen := make(map[string]bool)
	for allocation := range allocations {
		if allocation.Units != 8 || allocation.Participants != 4 || allocation.Base != 2 || allocation.Extra != 0 {
			t.Fatalf("parallel allocation = %+v, want two units for each of four participants", allocation)
		}
		if seen[allocation.LootID] {
			t.Fatalf("duplicate allocation for loot %s", allocation.LootID)
		}
		seen[allocation.LootID] = true
	}
	if len(seen) != drops {
		t.Fatalf("collected %d allocations, want %d", len(seen), drops)
	}
	if got := ledger.AwardsTotal("boss-1"); got != drops*8 {
		t.Fatalf("AwardsTotal(boss-1) = %d, want %d", got, drops*8)
	}
	stats := ledger.Stats()
	if stats.Awards != drops || stats.AwardUnits != drops*8 || stats.Splits != drops {
		t.Fatalf("Stats() = %+v, want %d splits worth %d units", stats, drops, drops*8)
	}
	if stats.Rejected != 0 {
		t.Fatalf("Stats().Rejected = %d, want 0", stats.Rejected)
	}
}
