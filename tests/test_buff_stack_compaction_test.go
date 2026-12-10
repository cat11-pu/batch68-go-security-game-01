package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-buff-stack-compaction"
)

func testBuffConfig() impl.BuffConfig {
	return impl.BuffConfig{
		MaxPlayers:     8,
		MaxBuffKinds:   8,
		MaxPlayerBuffs: 6,
		MaxScan:        64,
	}
}

func newRegistry(t *testing.T) *impl.BuffRegistry {
	t.Helper()
	return impl.NewBuffRegistry(testBuffConfig())
}

func registerBuff(t *testing.T, registry *impl.BuffRegistry, id string, maxStacks int32, duration int64) {
	t.Helper()
	if err := registry.RegisterBuff(impl.BuffSpec{ID: id, MaxStacks: maxStacks, Duration: duration}); err != nil {
		t.Fatalf("RegisterBuff(%s): %v", id, err)
	}
}

func registerCoreBuffs(t *testing.T, registry *impl.BuffRegistry) {
	t.Helper()
	registerBuff(t, registry, "haste", 5, 10)
	registerBuff(t, registry, "shield", 3, 20)
	registerBuff(t, registry, "regen", 8, 30)
}

func applyBuff(t *testing.T, registry *impl.BuffRegistry, player, buff string, stacks int32, at int64) impl.BuffView {
	t.Helper()
	view, err := registry.Apply(player, buff, stacks, at)
	if err != nil {
		t.Fatalf("Apply(%s, %s, %d, %d): %v", player, buff, stacks, at, err)
	}
	return view
}

func TestNewRegistryAdvertisesEmptyState(t *testing.T) {
	registry := newRegistry(t)
	if got := registry.Config(); got != testBuffConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testBuffConfig())
	}
	if buffs, ok := registry.PlayerBuffs("alice"); ok || len(buffs) != 0 {
		t.Fatalf("PlayerBuffs(alice) = %v/%v, want an unknown player with no buffs", buffs, ok)
	}
	if _, ok := registry.BuffState("alice", "haste"); ok {
		t.Fatal("BuffState reported a buff that was never applied")
	}
	if stacks, ok := registry.StackCount("alice", "haste"); ok || stacks != 0 {
		t.Fatalf("StackCount(alice, haste) = %d/%v, want no stacks", stacks, ok)
	}
	if got := registry.ActiveCount("alice"); got != 0 {
		t.Fatalf("ActiveCount(alice) = %d, want 0", got)
	}
	if _, ok := registry.EarliestExpiry(); ok {
		t.Fatal("EarliestExpiry reported an entry in an empty index")
	}
	if got := registry.IndexSize(); got != 0 {
		t.Fatalf("IndexSize() = %d, want an empty index", got)
	}
	if got := registry.RegistrySummary(); got != (impl.RegistrySummary{}) {
		t.Fatalf("RegistrySummary() = %+v, want zero shape", got)
	}
	if got := registry.Stats(); got != (impl.BuffStats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := registry.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if kinds := registry.BuffKinds(); len(kinds) != 0 {
		t.Fatalf("BuffKinds() = %v, want no kinds", kinds)
	}
	if players := registry.Players(); len(players) != 0 {
		t.Fatalf("Players() = %v, want no players", players)
	}
	registerBuff(t, registry, "haste", 5, 10)
	if kinds := registry.BuffKinds(); len(kinds) != 1 || kinds[0] != "haste" {
		t.Fatalf("BuffKinds() = %v, want exactly haste", kinds)
	}
	stats := registry.Stats()
	if stats.Active != 0 || stats.Events != 0 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want declaring a kind to leave the counters untouched", stats)
	}
	if registry.Generation() != 0 {
		t.Fatalf("Generation() = %d, want declaring a kind to leave the revision untouched", registry.Generation())
	}
}

func TestReconfigureTightensPlayerBuffSlots(t *testing.T) {
	cfg := testBuffConfig()
	cfg.MaxPlayerBuffs = 2
	registry := impl.NewBuffRegistry(cfg)
	registerCoreBuffs(t, registry)
	applyBuff(t, registry, "alice", "haste", 1, 100)
	applyBuff(t, registry, "alice", "shield", 1, 100)
	if _, err := registry.Apply("alice", "regen", 1, 100); !errors.Is(err, impl.ErrSlotLimit) {
		t.Fatalf("Apply past the player's slots = %v, want ErrSlotLimit", err)
	}
	if got := registry.ActiveCount("alice"); got != 2 {
		t.Fatalf("ActiveCount(alice) = %d, want the rejected buff to leave no row", got)
	}
	if err := registry.Reconfigure(testBuffConfig()); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	if got := registry.Config(); got != testBuffConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testBuffConfig())
	}
	applyBuff(t, registry, "alice", "regen", 1, 100)
	if got := registry.ActiveCount("alice"); got != 3 {
		t.Fatalf("ActiveCount(alice) = %d, want three buffs after widening", got)
	}
	stats := registry.Stats()
	if stats.Applied != 3 || stats.Active != 3 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want three applied stacks and one rejection", stats)
	}
}

func TestReconfigureWidensBuffKindCapacity(t *testing.T) {
	cfg := testBuffConfig()
	cfg.MaxBuffKinds = 1
	registry := impl.NewBuffRegistry(cfg)
	registerBuff(t, registry, "haste", 5, 10)
	if err := registry.RegisterBuff(impl.BuffSpec{ID: "shield", MaxStacks: 3, Duration: 20}); !errors.Is(err, impl.ErrKindLimit) {
		t.Fatalf("RegisterBuff past the kind capacity = %v, want ErrKindLimit", err)
	}
	wider := testBuffConfig()
	if err := registry.Reconfigure(wider); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	if got := registry.Config(); got != wider {
		t.Fatalf("Config() = %+v, want %+v", got, wider)
	}
	registerBuff(t, registry, "shield", 3, 20)
	kinds := registry.BuffKinds()
	if len(kinds) != 2 || kinds[0] != "haste" || kinds[1] != "shield" {
		t.Fatalf("BuffKinds() = %v, want haste and shield", kinds)
	}
	stats := registry.Stats()
	if stats.Rejected != 1 || stats.Active != 0 || stats.Events != 0 {
		t.Fatalf("Stats() = %+v, want one rejection and no runtime rows", stats)
	}
	if registry.Generation() != 0 {
		t.Fatalf("Generation() = %d, want declaring kinds to leave the revision untouched", registry.Generation())
	}
}

func TestApplyAddsStacksAndSetsExpiry(t *testing.T) {
	registry := newRegistry(t)
	registerCoreBuffs(t, registry)
	first := applyBuff(t, registry, "alice", "haste", 2, 100)
	if first.Player != "alice" || first.Buff != "haste" || first.Stacks != 2 || first.MaxStacks != 5 || first.ExpiresAt != 110 || first.Revision != 1 {
		t.Fatalf("Apply(alice, haste, 2, 100) = %+v, want two of five stacks expiring at 110", first)
	}
	second := applyBuff(t, registry, "alice", "haste", 2, 105)
	if second.Stacks != 4 || second.MaxStacks != 5 || second.ExpiresAt != 115 || second.Revision != 2 {
		t.Fatalf("Apply(alice, haste, 2, 105) = %+v, want four stacks expiring at 115", second)
	}
	third := applyBuff(t, registry, "alice", "haste", 5, 120)
	if third.Stacks != 5 || third.ExpiresAt != 130 || third.Revision != 3 {
		t.Fatalf("Apply(alice, haste, 5, 120) = %+v, want the stacks clamped at five", third)
	}
	buffs, ok := registry.PlayerBuffs("alice")
	if !ok || len(buffs) != 1 || buffs[0] != third {
		t.Fatalf("PlayerBuffs(alice) = %+v/%v, want the single haste row", buffs, ok)
	}
	if got := registry.ActiveCount("alice"); got != 1 {
		t.Fatalf("ActiveCount(alice) = %d, want 1", got)
	}
	if stacks, ok := registry.StackCount("alice", "haste"); !ok || stacks != 5 {
		t.Fatalf("StackCount(alice, haste) = %d/%v, want five stacks", stacks, ok)
	}
	expiry, ok := registry.EarliestExpiry()
	if !ok || expiry.Player != "alice" || expiry.Buff != "haste" || expiry.ExpiresAt != 130 {
		t.Fatalf("EarliestExpiry() = %+v/%v, want alice/haste at 130", expiry, ok)
	}
	if got := registry.IndexSize(); got != 1 {
		t.Fatalf("IndexSize() = %d, want one timing entry", got)
	}
	stats := registry.Stats()
	if stats.Applied != 5 || stats.Active != 1 || stats.Players != 1 || stats.IndexEntries != 1 || stats.Events != 3 {
		t.Fatalf("Stats() = %+v, want five applied levels across three writes", stats)
	}
	if registry.Generation() != 3 {
		t.Fatalf("Generation() = %d, want 3 after three writes", registry.Generation())
	}
}

func TestRefreshExtendsTimerWithoutStacks(t *testing.T) {
	registry := newRegistry(t)
	registerCoreBuffs(t, registry)
	applied := applyBuff(t, registry, "alice", "haste", 3, 100)
	if applied.Stacks != 3 || applied.ExpiresAt != 110 || applied.Revision != 1 {
		t.Fatalf("Apply(alice, haste, 3, 100) = %+v, want three stacks expiring at 110", applied)
	}
	refreshed, err := registry.Refresh("alice", "haste", 120)
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if refreshed.Stacks != 3 || refreshed.ExpiresAt != 130 || refreshed.Revision != 2 {
		t.Fatalf("Refresh(alice, haste, 120) = %+v, want three stacks expiring at 130", refreshed)
	}
	if stacks, ok := registry.StackCount("alice", "haste"); !ok || stacks != 3 {
		t.Fatalf("StackCount(alice, haste) = %d/%v, want the refresh to keep three stacks", stacks, ok)
	}
	report, err := registry.Advance(129)
	if err != nil {
		t.Fatalf("Advance(129): %v", err)
	}
	if report.Now != 129 || report.Expired != 0 || report.Remaining != 1 || report.Generation != 2 {
		t.Fatalf("Advance(129) = %+v, want nothing expired", report)
	}
	report, err = registry.Advance(130)
	if err != nil {
		t.Fatalf("Advance(130): %v", err)
	}
	if report.Expired != 1 || report.Remaining != 0 || report.Generation != 3 {
		t.Fatalf("Advance(130) = %+v, want the refreshed buff expired exactly at 130", report)
	}
	if _, ok := registry.BuffState("alice", "haste"); ok {
		t.Fatal("an expired buff is still visible")
	}
	if _, ok := registry.EarliestExpiry(); ok {
		t.Fatal("an expired buff is still indexed")
	}
	stats := registry.Stats()
	if stats.Applied != 3 || stats.Refreshed != 1 || stats.Expired != 1 || stats.Active != 0 || stats.IndexEntries != 0 {
		t.Fatalf("Stats() = %+v, want one expiry and an empty index", stats)
	}
	if registry.Generation() != 3 {
		t.Fatalf("Generation() = %d, want 3 after apply, refresh and expiry", registry.Generation())
	}
}

func TestRemoveStackDropsEmptyBuff(t *testing.T) {
	registry := newRegistry(t)
	registerCoreBuffs(t, registry)
	applyBuff(t, registry, "alice", "haste", 2, 100)
	applyBuff(t, registry, "alice", "shield", 3, 100)
	applyBuff(t, registry, "alice", "regen", 2, 100)
	partial, err := registry.RemoveStack("alice", "shield", 2)
	if err != nil {
		t.Fatalf("RemoveStack(alice, shield, 2): %v", err)
	}
	if partial.Stacks != 1 || partial.Buff != "shield" {
		t.Fatalf("RemoveStack(alice, shield, 2) = %+v, want one shield stack left", partial)
	}
	if empty, err := registry.RemoveStack("alice", "shield", 1); err != nil {
		t.Fatalf("RemoveStack(alice, shield, 1): %v", err)
	} else if empty.Stacks != 0 {
		t.Fatalf("RemoveStack(alice, shield, 1) = %+v, want the row emptied", empty)
	}
	if _, ok := registry.BuffState("alice", "shield"); ok {
		t.Fatal("a buff emptied by removal is still visible")
	}
	if got := registry.ActiveCount("alice"); got != 2 {
		t.Fatalf("ActiveCount(alice) = %d, want two buffs left", got)
	}
	if _, err := registry.RemoveStack("alice", "shield", 1); !errors.Is(err, impl.ErrInactiveBuff) {
		t.Fatalf("RemoveStack on an inactive buff = %v, want ErrInactiveBuff", err)
	}
	if _, err := registry.RemoveStack("alice", "haste", 5); !errors.Is(err, impl.ErrOverdraw) {
		t.Fatalf("RemoveStack above the current stacks = %v, want ErrOverdraw", err)
	}
	if stacks, ok := registry.StackCount("alice", "haste"); !ok || stacks != 2 {
		t.Fatalf("StackCount(alice, haste) = %d/%v, want the overdraw to leave two", stacks, ok)
	}
	stats := registry.Stats()
	if stats.Removed != 3 || stats.Rejected != 2 || stats.Active != 2 || stats.IndexEntries != 2 {
		t.Fatalf("Stats() = %+v, want three removed levels and two rejections", stats)
	}
}

func TestClearPlayerDropsEveryBuff(t *testing.T) {
	registry := newRegistry(t)
	registerCoreBuffs(t, registry)
	applyBuff(t, registry, "alice", "haste", 1, 100)
	applyBuff(t, registry, "alice", "shield", 1, 100)
	applyBuff(t, registry, "alice", "regen", 1, 100)
	applyBuff(t, registry, "bob", "haste", 2, 100)
	cleared, err := registry.ClearPlayer("alice")
	if err != nil {
		t.Fatalf("ClearPlayer(alice): %v", err)
	}
	if cleared != 3 {
		t.Fatalf("ClearPlayer(alice) = %d, want three buffs dropped", cleared)
	}
	if _, ok := registry.PlayerBuffs("alice"); ok {
		t.Fatal("a cleared player still reports buffs")
	}
	if got := registry.ActiveCount("alice"); got != 0 {
		t.Fatalf("ActiveCount(alice) = %d, want 0", got)
	}
	if players := registry.Players(); len(players) != 1 || players[0] != "bob" {
		t.Fatalf("Players() = %v, want only bob", players)
	}
	cleared, err = registry.ClearPlayer("ghost")
	if err != nil {
		t.Fatalf("ClearPlayer(ghost): %v", err)
	}
	if cleared != 0 {
		t.Fatalf("ClearPlayer(ghost) = %d, want 0", cleared)
	}
	stats := registry.Stats()
	if stats.Cleared != 3 || stats.Active != 1 || stats.Players != 1 || stats.IndexEntries != 1 {
		t.Fatalf("Stats() = %+v, want three cleared buffs and bob still active", stats)
	}
}

func TestApplyRejectsMalformedInput(t *testing.T) {
	registry := newRegistry(t)
	registerBuff(t, registry, "haste", 5, 10)
	cases := []struct {
		player string
		buff   string
		stacks int32
	}{
		{"", "haste", 1},
		{"alice", "", 1},
		{"alice", "haste", 0},
		{"alice", "haste", -2},
	}
	for _, c := range cases {
		if _, err := registry.Apply(c.player, c.buff, c.stacks, 100); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("Apply(%q, %q, %d) = %v, want ErrInvalidArgument", c.player, c.buff, c.stacks, err)
		}
	}
	if _, err := registry.Apply("alice", "ghost", 1, 100); !errors.Is(err, impl.ErrUnknownBuff) {
		t.Fatalf("Apply with an undeclared kind = %v, want ErrUnknownBuff", err)
	}
	stats := registry.Stats()
	if stats.Rejected != 5 || stats.Active != 0 || stats.Events != 0 {
		t.Fatalf("Stats() = %+v, want five rejections and no rows", stats)
	}
	if registry.Generation() != 0 {
		t.Fatalf("Generation() = %d, want rejected writes to leave the revision untouched", registry.Generation())
	}
}

func TestRegisterBuffRejectsDegenerateSpecs(t *testing.T) {
	registry := newRegistry(t)
	specs := []impl.BuffSpec{
		{ID: "", MaxStacks: 5, Duration: 10},
		{ID: "haste", MaxStacks: 0, Duration: 10},
		{ID: "haste", MaxStacks: -1, Duration: 10},
		{ID: "haste", MaxStacks: 5, Duration: 0},
	}
	for _, spec := range specs {
		if err := registry.RegisterBuff(spec); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("RegisterBuff(%+v) = %v, want ErrInvalidArgument", spec, err)
		}
	}
	registerBuff(t, registry, "haste", 5, 10)
	if err := registry.RegisterBuff(impl.BuffSpec{ID: "haste", MaxStacks: 4, Duration: 20}); !errors.Is(err, impl.ErrDuplicateBuff) {
		t.Fatalf("repeated RegisterBuff = %v, want ErrDuplicateBuff", err)
	}
	if kinds := registry.BuffKinds(); len(kinds) != 1 || kinds[0] != "haste" {
		t.Fatalf("BuffKinds() = %v, want exactly haste", kinds)
	}
	stats := registry.Stats()
	if stats.Rejected != 5 || stats.Active != 0 || stats.Events != 0 {
		t.Fatalf("Stats() = %+v, want five rejections", stats)
	}
}

func TestAdvanceRejectsBackwardsClock(t *testing.T) {
	registry := newRegistry(t)
	registerCoreBuffs(t, registry)
	applyBuff(t, registry, "alice", "haste", 2, 100)
	if _, err := registry.Advance(99); !errors.Is(err, impl.ErrClockBackwards) {
		t.Fatalf("Advance(99) = %v, want ErrClockBackwards", err)
	}
	report, err := registry.Advance(100)
	if err != nil {
		t.Fatalf("Advance(100): %v", err)
	}
	if report.Expired != 0 || report.Remaining != 1 || report.Generation != 1 {
		t.Fatalf("Advance(100) = %+v, want nothing expired before the deadline", report)
	}
	report, err = registry.Advance(110)
	if err != nil {
		t.Fatalf("Advance(110): %v", err)
	}
	if report.Expired != 1 || report.Remaining != 0 || report.Generation != 2 {
		t.Fatalf("Advance(110) = %+v, want the buff expired at its deadline", report)
	}
	report, err = registry.Advance(110)
	if err != nil {
		t.Fatalf("Advance(110) again: %v", err)
	}
	if report.Expired != 0 || report.Generation != 2 {
		t.Fatalf("Advance(110) again = %+v, want a repeated timestamp to expire nothing", report)
	}
	stats := registry.Stats()
	if stats.Expired != 1 || stats.Rejected != 1 || stats.Active != 0 {
		t.Fatalf("Stats() = %+v, want one expiry and one rejection", stats)
	}
}

func TestPlayerSlotsStopAtConfiguredCapacity(t *testing.T) {
	cfg := testBuffConfig()
	cfg.MaxPlayerBuffs = 3
	registry := impl.NewBuffRegistry(cfg)
	registerBuff(t, registry, "haste", 5, 10)
	registerBuff(t, registry, "shield", 3, 20)
	registerBuff(t, registry, "regen", 8, 30)
	registerBuff(t, registry, "ward", 4, 40)
	applyBuff(t, registry, "alice", "haste", 1, 100)
	applyBuff(t, registry, "alice", "shield", 1, 100)
	applyBuff(t, registry, "alice", "regen", 1, 100)
	if _, err := registry.Apply("alice", "ward", 1, 100); !errors.Is(err, impl.ErrSlotLimit) {
		t.Fatalf("Apply past the configured slots = %v, want ErrSlotLimit", err)
	}
	if got := registry.ActiveCount("alice"); got != 3 {
		t.Fatalf("ActiveCount(alice) = %d, want the rejected buff to leave no row", got)
	}
	if _, err := registry.RemoveStack("alice", "haste", 1); err != nil {
		t.Fatalf("RemoveStack(alice, haste, 1): %v", err)
	}
	applyBuff(t, registry, "alice", "ward", 1, 100)
	if got := registry.ActiveCount("alice"); got != 3 {
		t.Fatalf("ActiveCount(alice) = %d, want the freed slot reused", got)
	}
	stats := registry.Stats()
	if stats.Rejected != 1 || stats.Applied != 4 || stats.Removed != 1 || stats.Active != 3 {
		t.Fatalf("Stats() = %+v, want four applied levels and one freed slot", stats)
	}
}

func TestCompactionFoldsEndedEventsWithinScanBudget(t *testing.T) {
	cfg := testBuffConfig()
	registry := impl.NewBuffRegistry(cfg)
	ids := []string{"s0", "s1", "s2", "s3", "s4", "s5"}
	for _, id := range ids {
		registerBuff(t, registry, id, 5, 10)
	}
	players := []string{"p0", "p1", "p2", "p3", "p4"}
	for _, player := range players {
		for _, id := range ids {
			applyBuff(t, registry, player, id, 1, 1)
			if scan := registry.Stats().Scanned; scan > cfg.MaxScan {
				t.Fatalf("Apply(%s, %s) examined %d entries, want at most %d", player, id, scan, cfg.MaxScan)
			}
		}
	}
	for _, player := range players[:4] {
		for _, id := range ids {
			if _, err := registry.RemoveStack(player, id, 1); err != nil {
				t.Fatalf("RemoveStack(%s, %s): %v", player, id, err)
			}
			if scan := registry.Stats().Scanned; scan > cfg.MaxScan {
				t.Fatalf("RemoveStack(%s, %s) examined %d entries, want at most %d", player, id, scan, cfg.MaxScan)
			}
		}
	}
	summary := registry.RegistrySummary()
	if summary.Events != 54 || summary.Players != 1 || summary.Buffs != 6 || summary.IndexEntries != 6 || summary.Generation != 54 {
		t.Fatalf("RegistrySummary() = %+v, want 54 events and six live buffs", summary)
	}
	report, err := registry.Compact()
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	if report.Before != 54 || report.After != 1 || report.Dropped != 53 {
		t.Fatalf("Compact() = %+v, want 54 folded into one live baseline", report)
	}
	if report.Generation != registry.Generation() || registry.Generation() != 55 {
		t.Fatalf("compaction revision = %d, registry generation = %d, want 55", report.Generation, registry.Generation())
	}
	stats := registry.Stats()
	if stats.Events != 1 || stats.Compactions != 1 || stats.Compacted != 53 || stats.Scanned > cfg.MaxScan {
		t.Fatalf("Stats() = %+v, want one compaction that folded 53 events", stats)
	}
	after := registry.RegistrySummary()
	if after.Events != 1 || after.IndexEntries != 6 || after.Segments != 1 {
		t.Fatalf("RegistrySummary() = %+v, want one merged segment", after)
	}
	view := applyBuff(t, registry, "p4", "s0", 1, 2)
	if view.Stacks != 2 || view.ExpiresAt != 12 || view.Revision != 56 {
		t.Fatalf("Apply(p4, s0, 1, 2) after compaction = %+v, want two stacks at revision 56", view)
	}
	if got := registry.ActiveCount("p4"); got != 6 {
		t.Fatalf("ActiveCount(p4) = %d, want six buffs", got)
	}
	if _, ok := registry.PlayerBuffs("p0"); ok {
		t.Fatal("a player with no live buff survived compaction")
	}
}

func TestCheckpointRoundTripKeepsBuffActive(t *testing.T) {
	registry := newRegistry(t)
	registerCoreBuffs(t, registry)
	applyBuff(t, registry, "alice", "haste", 3, 100)
	applyBuff(t, registry, "alice", "shield", 1, 100)
	applyBuff(t, registry, "bob", "haste", 2, 105)
	data, err := registry.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewBuffRegistry(impl.BuffConfig{MaxPlayers: 4, MaxBuffKinds: 4, MaxPlayerBuffs: 4, MaxScan: 16})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got.MaxPlayers != 4 || got.MaxScan != 16 {
		t.Fatalf("Config() after restore = %+v, want the target's own bounds", got)
	}
	haste, ok := fresh.BuffState("alice", "haste")
	if !ok || haste.Stacks != 3 || haste.MaxStacks != 5 || haste.ExpiresAt != 110 || haste.Revision != 1 {
		t.Fatalf("BuffState(alice, haste) after restore = %+v/%v, want three stacks expiring at 110", haste, ok)
	}
	shield, ok := fresh.BuffState("alice", "shield")
	if !ok || shield.Stacks != 1 || shield.ExpiresAt != 120 || shield.Revision != 2 {
		t.Fatalf("BuffState(alice, shield) after restore = %+v/%v, want one stack expiring at 120", shield, ok)
	}
	if got := fresh.Generation(); got != 3 {
		t.Fatalf("Generation() after restore = %d, want 3", got)
	}
	if got := fresh.IndexSize(); got != 3 {
		t.Fatalf("IndexSize() after restore = %d, want 3", got)
	}
	report, err := fresh.Advance(109)
	if err != nil {
		t.Fatalf("Advance(109): %v", err)
	}
	if report.Expired != 0 || report.Remaining != 3 {
		t.Fatalf("Advance(109) = %+v, want three buffs still running", report)
	}
	report, err = fresh.Advance(115)
	if err != nil {
		t.Fatalf("Advance(115): %v", err)
	}
	if report.Expired != 2 || report.Remaining != 1 || report.Generation != 4 {
		t.Fatalf("Advance(115) = %+v, want the two haste rows expired", report)
	}
	if _, ok := fresh.BuffState("bob", "haste"); ok {
		t.Fatal("bob's restored haste buff is still visible after expiry")
	}
	refreshed := applyBuff(t, fresh, "alice", "shield", 1, 116)
	if refreshed.Stacks != 2 || refreshed.ExpiresAt != 136 || refreshed.Revision != 5 {
		t.Fatalf("Apply(alice, shield, 1, 116) after restore = %+v, want two stacks expiring at 136", refreshed)
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Applied != 7 || stats.Expired != 2 || stats.Active != 1 || stats.Players != 1 {
		t.Fatalf("Stats() after restore = %+v, want seven applied levels and one live buff", stats)
	}
}

func TestCheckpointRejectsUnreadablePayload(t *testing.T) {
	registry := newRegistry(t)
	registerCoreBuffs(t, registry)
	applyBuff(t, registry, "alice", "haste", 2, 100)
	good, err := registry.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	payloads := [][]byte{
		nil,
		[]byte("not-a-buff-registry-snapshot"),
		good[:len(good)/2],
		good[:len(good)-1],
	}
	for i, payload := range payloads {
		if err := registry.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrBadSnapshot", i, len(payload), err)
		}
		if view, ok := registry.BuffState("alice", "haste"); !ok || view.Stacks != 2 || view.ExpiresAt != 110 {
			t.Fatalf("BuffState(alice, haste) after rejected payload %d = %+v/%v, want the live buff unchanged", i, view, ok)
		}
	}
	if got := registry.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want no successful restore", got)
	}
	view := applyBuff(t, registry, "alice", "haste", 1, 101)
	if view.Stacks != 3 || view.ExpiresAt != 111 || view.Revision != 2 {
		t.Fatalf("Apply after rejected payloads = %+v, want the registry still usable", view)
	}
}

func TestParallelAppliesOnDistinctPlayers(t *testing.T) {
	registry := newRegistry(t)
	registerBuff(t, registry, "haste", 5, 10)
	players := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	var wg sync.WaitGroup
	failures := make(chan error, len(players))
	for _, player := range players {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			if _, err := registry.Apply(name, "haste", 2, 100); err != nil {
				failures <- err
			}
		}(player)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Apply: %v", err)
	}
	for _, player := range players {
		if stacks, ok := registry.StackCount(player, "haste"); !ok || stacks != 2 {
			t.Fatalf("StackCount(%s, haste) = %d/%v, want two stacks", player, stacks, ok)
		}
	}
	stats := registry.Stats()
	if stats.Applied != 12 || stats.Active != 6 || stats.Players != 6 || stats.IndexEntries != 6 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want six players with two levels each", stats)
	}
	if registry.Generation() != 6 {
		t.Fatalf("Generation() = %d, want 6 after six applies", registry.Generation())
	}
}
