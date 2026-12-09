package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch68-go-game-ability-charge-regen"
)

func testRegenConfig() impl.RegenConfig {
	return impl.RegenConfig{
		MaxAbilities:  3,
		DefaultMax:    2,
		DefaultRefill: 30 * time.Second,
		MaxRefill:     5 * time.Minute,
	}
}

func regenSpec(player, ability string, maxCharges, start int, refill time.Duration) impl.AbilitySpec {
	return impl.AbilitySpec{
		Player:       player,
		Ability:      ability,
		MaxCharges:   maxCharges,
		Refill:       refill,
		StartCharges: start,
	}
}

func registerAbility(t *testing.T, c *impl.ChargeRegen, spec impl.AbilitySpec) {
	t.Helper()
	if err := c.RegisterAbility(spec); err != nil {
		t.Fatalf("RegisterAbility(%+v): %v", spec, err)
	}
}

func poolSeconds(seconds int64) time.Time {
	return time.Unix(seconds, 0)
}

func TestRegenPoolAdoptsConfiguredBounds(t *testing.T) {
	c := impl.NewChargeRegen(testRegenConfig())
	want := impl.RegenConfig{
		MaxAbilities:  6,
		DefaultMax:    3,
		DefaultRefill: 45 * time.Second,
		MaxRefill:     time.Minute,
	}
	if err := c.Configure(want); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	if got := c.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if stats := c.Stats(); stats.Active != 0 || stats.Rounds != 0 || stats.Traversals != 0 {
		t.Fatalf("Stats() = %+v, want a clean pool", stats)
	}
}

func TestAbilityRegistrationReportsStartingCharges(t *testing.T) {
	c := impl.NewChargeRegen(testRegenConfig())
	registerAbility(t, c, regenSpec("p1", "dash", 3, 2, 30*time.Second))

	view, ok := c.ChargeState("p1", "dash")
	if !ok {
		t.Fatal("ChargeState did not find the registered ability")
	}
	if view.Player != "p1" || view.Ability != "dash" {
		t.Fatalf("ChargeState identity = %+v, want p1/dash", view)
	}
	if view.Charges != 2 || view.MaxCharges != 3 || view.Refill != 30*time.Second {
		t.Fatalf("ChargeState = %+v, want 2 of 3 charges with a 30s refill", view)
	}
	if view.Full {
		t.Fatalf("ChargeState = %+v, want a partially charged ability", view)
	}
	if view.NextIn != 30*time.Second {
		t.Fatalf("ChargeState next charge in %v, want 30s", view.NextIn)
	}
	if _, ok := c.ChargeState("p1", "blink"); ok {
		t.Fatal("ChargeState reported an ability that was never registered")
	}
}

func TestRefillTuningChangesReportedCadence(t *testing.T) {
	c := impl.NewChargeRegen(testRegenConfig())
	registerAbility(t, c, regenSpec("p1", "dash", 2, 0, 30*time.Second))

	if err := c.TuneRefill("p1", "dash", 10*time.Second); err != nil {
		t.Fatalf("TuneRefill: %v", err)
	}
	view, ok := c.ChargeState("p1", "dash")
	if !ok || view.Refill != 10*time.Second {
		t.Fatalf("ChargeState = %+v, want the tuned 10s cadence", view)
	}

	if err := c.TuneRefill("p1", "dash", 10*time.Minute); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("TuneRefill above the configured maximum = %v, want ErrInvalidArgument", err)
	}
	view, ok = c.ChargeState("p1", "dash")
	if !ok || view.Refill != 10*time.Second {
		t.Fatalf("ChargeState = %+v, want the rejected tuning to leave 10s in place", view)
	}
}

func TestSpendChargeTakesExactlyOne(t *testing.T) {
	c := impl.NewChargeRegen(testRegenConfig())
	registerAbility(t, c, regenSpec("p1", "dash", 3, 3, 30*time.Second))

	got, err := c.SpendCharge("p1", "dash")
	if err != nil {
		t.Fatalf("SpendCharge: %v", err)
	}
	if got != 2 {
		t.Fatalf("SpendCharge remaining = %d, want 2", got)
	}
	got, err = c.SpendCharge("p1", "dash")
	if err != nil {
		t.Fatalf("SpendCharge: %v", err)
	}
	if got != 1 {
		t.Fatalf("SpendCharge remaining = %d, want 1", got)
	}
	view, ok := c.ChargeState("p1", "dash")
	if !ok || view.Charges != 1 || view.Full {
		t.Fatalf("ChargeState = %+v, want one charge left", view)
	}
	if stats := c.Stats(); stats.Spent != 2 {
		t.Fatalf("Stats().Spent = %d, want 2", stats.Spent)
	}
}

func TestRefillRestoresAbilityToFull(t *testing.T) {
	c := impl.NewChargeRegen(testRegenConfig())
	registerAbility(t, c, regenSpec("p1", "dash", 3, 3, 30*time.Second))

	for i := 0; i < 2; i++ {
		if _, err := c.SpendCharge("p1", "dash"); err != nil {
			t.Fatalf("SpendCharge: %v", err)
		}
	}
	got, err := c.RefillCharges("p1", "dash")
	if err != nil {
		t.Fatalf("RefillCharges: %v", err)
	}
	if got != 3 {
		t.Fatalf("RefillCharges = %d, want 3", got)
	}
	view, ok := c.ChargeState("p1", "dash")
	if !ok || view.Charges != 3 || !view.Full || view.NextIn != 0 {
		t.Fatalf("ChargeState = %+v, want a full ability with no pending charge", view)
	}
	stats := c.Stats()
	if stats.Refilled != 1 || stats.Spent != 2 {
		t.Fatalf("Stats() = %+v, want one refill after two spends", stats)
	}
}

func TestAdvanceGrantsChargeAfterOneInterval(t *testing.T) {
	c := impl.NewChargeRegen(testRegenConfig())
	registerAbility(t, c, regenSpec("p1", "dash", 2, 0, 30*time.Second))

	got, err := c.AdvanceRegen(poolSeconds(29))
	if err != nil {
		t.Fatalf("AdvanceRegen: %v", err)
	}
	if got != 0 {
		t.Fatalf("AdvanceRegen before the interval returned %d, want 0", got)
	}
	view, ok := c.ChargeState("p1", "dash")
	if !ok || view.Charges != 0 || view.NextIn != time.Second {
		t.Fatalf("ChargeState = %+v, want zero charges and one second to go", view)
	}

	got, err = c.AdvanceRegen(poolSeconds(30))
	if err != nil {
		t.Fatalf("AdvanceRegen: %v", err)
	}
	if got != 1 {
		t.Fatalf("AdvanceRegen at the interval returned %d, want 1", got)
	}
	view, ok = c.ChargeState("p1", "dash")
	if !ok || view.Charges != 1 || view.NextIn != 30*time.Second {
		t.Fatalf("ChargeState = %+v, want one charge and 30s to the next", view)
	}
	stats := c.Stats()
	if stats.Rounds != 2 || stats.Regenerated != 1 {
		t.Fatalf("Stats() = %+v, want two rounds and one regenerated charge", stats)
	}
}

func TestAdvanceCarriesRemainderAcrossIntervals(t *testing.T) {
	c := impl.NewChargeRegen(testRegenConfig())
	registerAbility(t, c, regenSpec("p1", "dash", 4, 0, 30*time.Second))

	got, err := c.AdvanceRegen(poolSeconds(90))
	if err != nil {
		t.Fatalf("AdvanceRegen: %v", err)
	}
	if got != 3 {
		t.Fatalf("AdvanceRegen after three intervals returned %d, want 3", got)
	}
	got, err = c.AdvanceRegen(poolSeconds(105))
	if err != nil {
		t.Fatalf("AdvanceRegen: %v", err)
	}
	if got != 0 {
		t.Fatalf("AdvanceRegen after fifteen more seconds returned %d, want 0", got)
	}
	view, ok := c.ChargeState("p1", "dash")
	if !ok || view.Charges != 3 || view.NextIn != 15*time.Second {
		t.Fatalf("ChargeState = %+v, want three charges and 15s to the next", view)
	}
	got, err = c.AdvanceRegen(poolSeconds(135))
	if err != nil {
		t.Fatalf("AdvanceRegen: %v", err)
	}
	if got != 1 {
		t.Fatalf("AdvanceRegen at the carried interval returned %d, want 1", got)
	}
	view, ok = c.ChargeState("p1", "dash")
	if !ok || view.Charges != 4 || !view.Full || view.NextIn != 0 {
		t.Fatalf("ChargeState = %+v, want a full ability", view)
	}
	if stats := c.Stats(); stats.Regenerated != 4 {
		t.Fatalf("Stats().Regenerated = %d, want 4", stats.Regenerated)
	}
}

func TestSpendChargeRejectsEmptyPool(t *testing.T) {
	c := impl.NewChargeRegen(testRegenConfig())
	registerAbility(t, c, regenSpec("p1", "dash", 2, 0, 30*time.Second))

	got, err := c.SpendCharge("p1", "dash")
	if !errors.Is(err, impl.ErrChargesSpent) {
		t.Fatalf("SpendCharge on an empty pool = %v, want ErrChargesSpent", err)
	}
	if got != 0 {
		t.Fatalf("SpendCharge on an empty pool returned %d, want 0", got)
	}
	view, ok := c.ChargeState("p1", "dash")
	if !ok || view.Charges != 0 {
		t.Fatalf("ChargeState = %+v, want the empty pool unchanged", view)
	}
	stats := c.Stats()
	if stats.Spent != 0 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want zero spends and one rejection", stats)
	}
}

func TestSpendChargeRejectsUnknownAbility(t *testing.T) {
	c := impl.NewChargeRegen(testRegenConfig())

	if _, err := c.SpendCharge("ghost", "dash"); !errors.Is(err, impl.ErrAbilityMissing) {
		t.Fatalf("SpendCharge for an unknown ability = %v, want ErrAbilityMissing", err)
	}
	if view, ok := c.ChargeState("ghost", "dash"); ok {
		t.Fatalf("ChargeState = %+v, want no view for an unknown ability", view)
	}
	if stats := c.Stats(); stats.Spent != 0 {
		t.Fatalf("Stats().Spent = %d, want 0", stats.Spent)
	}
}

func TestRegistrationRejectsDuplicateAndRetiredSpend(t *testing.T) {
	c := impl.NewChargeRegen(testRegenConfig())
	spec := regenSpec("p1", "dash", 2, 2, 30*time.Second)
	registerAbility(t, c, spec)

	if err := c.RegisterAbility(spec); !errors.Is(err, impl.ErrAbilityExists) {
		t.Fatalf("duplicate RegisterAbility = %v, want ErrAbilityExists", err)
	}
	if err := c.RetireAbility("p1", "dash"); err != nil {
		t.Fatalf("RetireAbility: %v", err)
	}
	if _, err := c.SpendCharge("p1", "dash"); !errors.Is(err, impl.ErrAbilityMissing) {
		t.Fatalf("SpendCharge after retirement = %v, want ErrAbilityMissing", err)
	}
	if err := c.RetireAbility("p1", "dash"); !errors.Is(err, impl.ErrAbilityMissing) {
		t.Fatalf("repeated RetireAbility = %v, want ErrAbilityMissing", err)
	}
	stats := c.Stats()
	if stats.Active != 0 || stats.Retired != 1 {
		t.Fatalf("Stats() = %+v, want no active ability and one retirement", stats)
	}
}

func TestRegistryHoldsConfiguredNumberOfAbilities(t *testing.T) {
	c := impl.NewChargeRegen(testRegenConfig())
	for _, ability := range []string{"dash", "blink", "shield"} {
		registerAbility(t, c, regenSpec("p1", ability, 2, 2, 30*time.Second))
	}
	if err := c.RegisterAbility(regenSpec("p1", "ultimate", 2, 2, 30*time.Second)); !errors.Is(err, impl.ErrRegistryFull) {
		t.Fatalf("RegisterAbility past the registry limit = %v, want ErrRegistryFull", err)
	}
	stats := c.Stats()
	if stats.Active != 3 || stats.Registered != 3 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want three active abilities and one rejection", stats)
	}
}

func TestAdvanceTraversesEachAbilityOnce(t *testing.T) {
	cfg := testRegenConfig()
	cfg.MaxAbilities = 8
	c := impl.NewChargeRegen(cfg)
	for _, ability := range []string{"a", "b", "c", "d"} {
		registerAbility(t, c, regenSpec("p1", ability, 2, 0, 30*time.Second))
	}

	if _, err := c.AdvanceRegen(poolSeconds(30)); err != nil {
		t.Fatalf("AdvanceRegen: %v", err)
	}
	stats := c.Stats()
	if stats.Traversals != 4 || stats.Rounds != 1 || stats.Regenerated != 4 {
		t.Fatalf("Stats() = %+v, want one round over four abilities", stats)
	}

	if _, err := c.AdvanceRegen(poolSeconds(60)); err != nil {
		t.Fatalf("AdvanceRegen: %v", err)
	}
	stats = c.Stats()
	if stats.Traversals != 8 || stats.Rounds != 2 || stats.Regenerated != 8 {
		t.Fatalf("Stats() = %+v, want two rounds over four abilities", stats)
	}
}

func TestCheckpointKeepsChargeView(t *testing.T) {
	c := impl.NewChargeRegen(testRegenConfig())
	registerAbility(t, c, regenSpec("p1", "dash", 3, 3, 30*time.Second))
	if _, err := c.SpendCharge("p1", "dash"); err != nil {
		t.Fatalf("SpendCharge: %v", err)
	}

	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := impl.NewChargeRegen(testRegenConfig())
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}

	view, ok := fresh.ChargeState("p1", "dash")
	if !ok || view.Charges != 2 || view.MaxCharges != 3 || view.Refill != 30*time.Second || view.Full {
		t.Fatalf("ChargeState after restore = %+v, want two of three charges", view)
	}
	stats := fresh.Stats()
	if stats.Active != 1 || stats.Spent != 1 || stats.Registered != 1 {
		t.Fatalf("Stats() after restore = %+v, want one active ability and one spend", stats)
	}

	got, err := fresh.SpendCharge("p1", "dash")
	if err != nil {
		t.Fatalf("SpendCharge after restore: %v", err)
	}
	if got != 1 {
		t.Fatalf("SpendCharge after restore = %d, want 1", got)
	}
}

func TestCheckpointRejectsUnreadableCharge(t *testing.T) {
	c := impl.NewChargeRegen(testRegenConfig())
	registerAbility(t, c, regenSpec("p1", "dash", 3, 3, 30*time.Second))
	if _, err := c.SpendCharge("p1", "dash"); err != nil {
		t.Fatalf("SpendCharge: %v", err)
	}
	good, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(good) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a non-empty payload", len(good))
	}
	truncated := append([]byte(nil), good[:len(good)-1]...)

	payloads := [][]byte{
		nil,
		{},
		[]byte("{"),
		[]byte("not a snapshot"),
		truncated,
	}
	for i, payload := range payloads {
		if err := c.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrBadSnapshot", i, len(payload), err)
		}
		view, ok := c.ChargeState("p1", "dash")
		if !ok || view.Charges != 2 {
			t.Fatalf("ChargeState after rejected payload %d = %+v, want two charges unchanged", i, view)
		}
	}
}

func TestConcurrentSpendsOnSeparatePlayers(t *testing.T) {
	cfg := testRegenConfig()
	cfg.MaxAbilities = 8
	c := impl.NewChargeRegen(cfg)
	players := []string{"p1", "p2", "p3", "p4"}
	for _, player := range players {
		registerAbility(t, c, regenSpec(player, "dash", 3, 3, 30*time.Second))
	}

	failures := make([]error, len(players))
	var wg sync.WaitGroup
	for i := range players {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			for n := 0; n < 2; n++ {
				if _, err := c.SpendCharge(players[index], "dash"); err != nil {
					failures[index] = err
					return
				}
			}
		}(i)
	}
	wg.Wait()

	for i, player := range players {
		if failures[i] != nil {
			t.Fatalf("SpendCharge(%q): %v", player, failures[i])
		}
		view, ok := c.ChargeState(player, "dash")
		if !ok || view.Charges != 1 {
			t.Fatalf("ChargeState(%q) = %+v, want one charge left", player, view)
		}
	}
	if stats := c.Stats(); stats.Spent != 8 {
		t.Fatalf("Stats().Spent = %d, want 8", stats.Spent)
	}
}
