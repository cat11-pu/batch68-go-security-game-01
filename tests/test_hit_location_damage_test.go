package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-game-dev-18"
)

var hitParts = []impl.PartSpec{
	{Name: "head", DamagePercent: 200, BleedPerStack: 2, InjuredThreshold: 30, DisabledThreshold: 60},
	{Name: "torso", DamagePercent: 100, BleedPerStack: 1, InjuredThreshold: 50, DisabledThreshold: 100},
	{Name: "leg", DamagePercent: 80, BleedPerStack: 1, InjuredThreshold: 40, DisabledThreshold: 100},
}

var hitPlates = []impl.ArmorPlate{
	{ID: "helm", Part: "head", CoverageStart: 0, CoverageEnd: 120, Durability: 100, MaxDurability: 100},
	{ID: "vest", Part: "torso", CoverageStart: 0, CoverageEnd: 180, Durability: 150, MaxDurability: 150},
	{ID: "shin", Part: "leg", CoverageStart: 180, CoverageEnd: 360, Durability: 40, MaxDurability: 40},
}

var hitCfg = impl.DamageConfig{MaxHealth: 120, MaxPartDamage: 300, MaxBleedStacks: 3}

func newBody(cfg impl.DamageConfig) *impl.HitLocationDamage {
	return impl.NewHitLocationDamage(hitParts, hitPlates, cfg)
}

func mustHitBody(t *testing.T, h *impl.HitLocationDamage, req impl.HitRequest) impl.HitResult {
	t.Helper()
	result, err := h.Hit(req)
	if err != nil {
		t.Fatalf("Hit(%+v) failed: %v", req, err)
	}
	return result
}

func mustPartStatus(t *testing.T, h *impl.HitLocationDamage, part string) impl.PartStatus {
	t.Helper()
	status, err := h.PartStatus(part)
	if err != nil {
		t.Fatalf("PartStatus(%q) failed: %v", part, err)
	}
	return status
}

func TestNewBodyStartsIntact(t *testing.T) {
	h := newBody(hitCfg)
	if got := h.Config(); got.MaxHealth != 120 || got.MaxPartDamage != 300 || got.MaxBleedStacks != 3 {
		t.Fatalf("Config() = %+v, want the configured bounds", got)
	}
	if len(h.Parts()) != 3 {
		t.Fatalf("Parts() = %+v, want three parts", h.Parts())
	}
	if plates := h.ArmorPlates("head"); len(plates) != 1 || plates[0].ID != "helm" || plates[0].Durability != 100 {
		t.Fatalf("ArmorPlates(head) = %+v, want the helm plate", plates)
	}
	status := mustPartStatus(t, h, "head")
	if status.Damage != 0 || status.State != impl.StateIntact || status.BleedStacks != 0 {
		t.Fatalf("initial head status = %+v, want intact with no damage", status)
	}
	if h.Health() != 120 || h.Dead() {
		t.Fatalf("initial health/dead = %d/%v, want 120/false", h.Health(), h.Dead())
	}
}

func TestCoveredHitSpendsArmorFirst(t *testing.T) {
	h := newBody(hitCfg)
	result := mustHitBody(t, h, impl.HitRequest{HitID: "h1", Part: "head", ImpactAngle: 60, Damage: 30})
	if result.PlateID != "helm" || result.ArmorDamage != 30 || result.ThroughDamage != 0 {
		t.Fatalf("result = %+v, want the helm to absorb all 30 damage", result)
	}
	if result.PartDamage != 0 || result.TotalDamage != 0 {
		t.Fatalf("part damage = %d/%d, want no wound under intact armor", result.PartDamage, result.TotalDamage)
	}
	plates := h.ArmorPlates("head")
	if plates[0].Durability != 70 {
		t.Fatalf("helm durability = %d, want 70", plates[0].Durability)
	}
	if status := mustPartStatus(t, h, "head"); status.Damage != 0 || status.State != impl.StateIntact {
		t.Fatalf("head status = %+v, want intact", status)
	}
}

func TestPenetrationReachesPartAfterArmor(t *testing.T) {
	h := newBody(hitCfg)
	result := mustHitBody(t, h, impl.HitRequest{HitID: "h1", Part: "head", ImpactAngle: 60, Damage: 50, Penetration: 20})
	if result.ArmorDamage != 30 || result.ThroughDamage != 20 || result.PartDamage != 40 {
		t.Fatalf("result = %+v, want 30 absorbed, 20 through and a doubled 40 wound", result)
	}
	if result.TotalDamage != 40 || result.State != impl.StateInjured {
		t.Fatalf("total/state = %d/%v, want 40 and injured", result.TotalDamage, result.State)
	}
	if plates := h.ArmorPlates("head"); plates[0].Durability != 70 {
		t.Fatalf("helm durability = %d, want 70", plates[0].Durability)
	}
}

func TestUncoveredAngleUsesBareMultiplier(t *testing.T) {
	h := newBody(hitCfg)
	result := mustHitBody(t, h, impl.HitRequest{HitID: "h1", Part: "leg", ImpactAngle: 90, Damage: 30})
	if result.PlateID != "" || result.ArmorDamage != 0 {
		t.Fatalf("result = %+v, want no plate on the uncovered angle", result)
	}
	if result.PartDamage != 24 || result.TotalDamage != 24 {
		t.Fatalf("part damage = %d/%d, want 30 times 80 percent", result.PartDamage, result.TotalDamage)
	}
}

func TestBrokenPlateStopsCovering(t *testing.T) {
	h := newBody(hitCfg)
	first := mustHitBody(t, h, impl.HitRequest{HitID: "h1", Part: "leg", ImpactAngle: 270, Damage: 50})
	if first.ArmorDamage != 40 || first.ThroughDamage != 10 || first.PartDamage != 8 {
		t.Fatalf("first hit = %+v, want the shin broken after absorbing 40", first)
	}
	plates := h.ArmorPlates("leg")
	if plates[0].Durability != 0 {
		t.Fatalf("shin durability = %d, want 0", plates[0].Durability)
	}
	second := mustHitBody(t, h, impl.HitRequest{HitID: "h2", Part: "leg", ImpactAngle: 270, Damage: 50})
	if second.PlateID != "" || second.ArmorDamage != 0 {
		t.Fatalf("second hit = %+v, want no coverage from the broken plate", second)
	}
	if second.PartDamage != 40 {
		t.Fatalf("second part damage = %d, want 40", second.PartDamage)
	}
}

func TestPatchRestoresCoverageWithinLimit(t *testing.T) {
	h := newBody(hitCfg)
	mustHitBody(t, h, impl.HitRequest{HitID: "h1", Part: "leg", ImpactAngle: 270, Damage: 50})
	if err := h.PatchPlate("shin", 41); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("patch above max durability error = %v, want ErrInvalidRequest", err)
	}
	if err := h.PatchPlate("shin", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero patch error = %v, want ErrInvalidRequest", err)
	}
	if err := h.PatchPlate("missing", 10); !errors.Is(err, impl.ErrPlateNotFound) {
		t.Fatalf("unknown plate patch error = %v, want ErrPlateNotFound", err)
	}
	if err := h.PatchPlate("shin", 25); err != nil {
		t.Fatalf("PatchPlate(shin, 25) failed: %v", err)
	}
	result := mustHitBody(t, h, impl.HitRequest{HitID: "h2", Part: "leg", ImpactAngle: 270, Damage: 10})
	if result.PlateID != "shin" || result.ArmorDamage != 10 || result.PartDamage != 0 {
		t.Fatalf("hit after patch = %+v, want the patched plate to absorb 10", result)
	}
	plates := h.ArmorPlates("leg")
	if plates[0].Durability != 15 {
		t.Fatalf("shin durability after patch and hit = %d, want 15", plates[0].Durability)
	}
}

func TestAccumulatedDamageEntersInjured(t *testing.T) {
	h := newBody(hitCfg)
	result := mustHitBody(t, h, impl.HitRequest{HitID: "h1", Part: "leg", ImpactAngle: 90, Damage: 50})
	if result.PartDamage != 40 || result.TotalDamage != 40 || result.State != impl.StateInjured {
		t.Fatalf("result = %+v, want 40 total damage and the injured state", result)
	}
	status := mustPartStatus(t, h, "leg")
	if status.State != impl.StateInjured || status.Damage != 40 {
		t.Fatalf("leg status = %+v, want injured with 40 damage", status)
	}
}

func TestDisabledLimbDoesNotKill(t *testing.T) {
	h := newBody(hitCfg)
	result := mustHitBody(t, h, impl.HitRequest{HitID: "h1", Part: "leg", ImpactAngle: 90, Damage: 150})
	if result.PartDamage != 120 || result.State != impl.StateDisabled {
		t.Fatalf("result = %+v, want 120 wound and the disabled state", result)
	}
	if h.Dead() || h.Health() != 120 {
		t.Fatalf("health/dead after a disabled limb = %d/%v, want 120/false", h.Health(), h.Dead())
	}
	if stats := h.Stats(); stats.DisabledEvents != 1 {
		t.Fatalf("disabled events = %d, want 1", stats.DisabledEvents)
	}
}

func TestHealRestoresPartStateNotArmor(t *testing.T) {
	h := newBody(hitCfg)
	mustHitBody(t, h, impl.HitRequest{HitID: "h1", Part: "leg", ImpactAngle: 90, Damage: 150})
	status, err := h.Heal("leg", 30)
	if err != nil {
		t.Fatalf("Heal(leg, 30) failed: %v", err)
	}
	if status.Damage != 90 || status.State != impl.StateInjured {
		t.Fatalf("status after first heal = %+v, want injured with 90 damage", status)
	}
	status, err = h.Heal("leg", 60)
	if err != nil {
		t.Fatalf("Heal(leg, 60) failed: %v", err)
	}
	if status.Damage != 30 || status.State != impl.StateIntact {
		t.Fatalf("status after second heal = %+v, want intact with 30 damage", status)
	}
	if plates := h.ArmorPlates("leg"); plates[0].Durability != 40 {
		t.Fatalf("shin durability after healing = %d, want it untouched at 40", plates[0].Durability)
	}
}

func TestBleedStacksAreCappedAndTick(t *testing.T) {
	h := newBody(hitCfg)
	angles := []int{180, 200, 220}
	for index, angle := range angles {
		mustHitBody(t, h, impl.HitRequest{HitID: "h" + string(rune('1'+index)), Part: "head", ImpactAngle: angle, Damage: 10})
	}
	status := mustPartStatus(t, h, "head")
	if status.BleedStacks != 3 {
		t.Fatalf("bleed stacks = %d, want the three-stack cap", status.BleedStacks)
	}
	result, err := h.Tick(10)
	if err != nil {
		t.Fatalf("Tick(10) failed: %v", err)
	}
	if result.BleedDamage != 60 || result.Health != 60 || result.Dead {
		t.Fatalf("tick result = %+v, want 60 bleed damage and 60 health", result)
	}
	if stats := h.Stats(); stats.BleedDamage != 60 {
		t.Fatalf("bleed damage stat = %d, want 60", stats.BleedDamage)
	}
}

func TestBleedingCanKill(t *testing.T) {
	cfg := hitCfg
	cfg.MaxHealth = 10
	h := newBody(cfg)
	mustHitBody(t, h, impl.HitRequest{HitID: "h1", Part: "leg", ImpactAngle: 90, Damage: 20})
	result, err := h.Tick(10)
	if err != nil {
		t.Fatalf("Tick(10) failed: %v", err)
	}
	if result.BleedDamage != 10 || result.Health != 0 || !result.Dead {
		t.Fatalf("tick result = %+v, want 10 bleed damage and death", result)
	}
	if !h.Dead() || h.Health() != 0 {
		t.Fatalf("health/dead = %d/%v, want 0/true", h.Health(), h.Dead())
	}
	if _, err := h.Tick(1); !errors.Is(err, impl.ErrDead) {
		t.Fatalf("tick after death error = %v, want ErrDead", err)
	}
}

func TestDuplicateHitIsRejectedAtomically(t *testing.T) {
	h := newBody(hitCfg)
	first := mustHitBody(t, h, impl.HitRequest{HitID: "h1", Part: "head", ImpactAngle: 60, Damage: 30})
	if first.ArmorDamage != 30 {
		t.Fatalf("first hit = %+v, want 30 absorbed", first)
	}
	if _, err := h.Hit(impl.HitRequest{HitID: "h1", Part: "head", ImpactAngle: 60, Damage: 30}); !errors.Is(err, impl.ErrDuplicateHit) {
		t.Fatalf("duplicate hit error = %v, want ErrDuplicateHit", err)
	}
	if plates := h.ArmorPlates("head"); plates[0].Durability != 70 {
		t.Fatalf("helm durability after duplicate = %d, want 70", plates[0].Durability)
	}
	if status := mustPartStatus(t, h, "head"); status.Damage != 0 {
		t.Fatalf("head damage after duplicate = %d, want 0", status.Damage)
	}
}

func TestInvalidHitsAreRejected(t *testing.T) {
	h := newBody(hitCfg)
	cases := []struct {
		req   impl.HitRequest
		cause error
	}{
		{impl.HitRequest{HitID: "", Part: "head", ImpactAngle: 60, Damage: 10}, impl.ErrInvalidRequest},
		{impl.HitRequest{HitID: "h1", Part: "tail", ImpactAngle: 60, Damage: 10}, impl.ErrUnknownPart},
		{impl.HitRequest{HitID: "h2", Part: "head", ImpactAngle: 60, Damage: 0}, impl.ErrInvalidRequest},
		{impl.HitRequest{HitID: "h3", Part: "head", ImpactAngle: 60, Damage: 10, Penetration: -1}, impl.ErrInvalidRequest},
		{impl.HitRequest{HitID: "h4", Part: "head", ImpactAngle: 400, Damage: 10}, impl.ErrInvalidRequest},
	}
	for _, testCase := range cases {
		if _, err := h.Hit(testCase.req); !errors.Is(err, testCase.cause) {
			t.Fatalf("Hit(%+v) error = %v, want %v", testCase.req, err, testCase.cause)
		}
	}
	if stats := h.Stats(); stats.Rejected != len(cases) || stats.Hits != 0 {
		t.Fatalf("stats after rejected hits = %+v, want no accepted hits", stats)
	}
	if h.Health() != 120 {
		t.Fatalf("health after rejected hits = %d, want 120", h.Health())
	}
}

func TestSnapshotRestoreKeepsWoundsAndArmor(t *testing.T) {
	h := newBody(hitCfg)
	mustHitBody(t, h, impl.HitRequest{HitID: "h1", Part: "head", ImpactAngle: 60, Damage: 50, Penetration: 20})
	mustHitBody(t, h, impl.HitRequest{HitID: "h2", Part: "leg", ImpactAngle: 90, Damage: 150})
	if err := h.PatchPlate("shin", 20); err != nil {
		t.Fatalf("PatchPlate failed: %v", err)
	}
	data, err := h.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want data", len(data), err)
	}
	restored := newBody(hitCfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Health() != h.Health() || restored.Dead() != h.Dead() {
		t.Fatalf("restored health/dead = %d/%v, want %d/%v", restored.Health(), restored.Dead(), h.Health(), h.Dead())
	}
	head := mustPartStatus(t, restored, "head")
	if head.Damage != 40 || head.BleedStacks != 1 {
		t.Fatalf("restored head = %+v, want 40 damage and one bleed stack", head)
	}
	leg := mustPartStatus(t, restored, "leg")
	if leg.Damage != 120 || leg.State != impl.StateDisabled {
		t.Fatalf("restored leg = %+v, want the disabled state kept", leg)
	}
	plates := restored.ArmorPlates("head")
	if plates[0].Durability != 70 {
		t.Fatalf("restored helm durability = %d, want 70", plates[0].Durability)
	}
	next := mustHitBody(t, restored, impl.HitRequest{HitID: "h3", Part: "head", ImpactAngle: 60, Damage: 50, Penetration: 40})
	if next.TotalDamage != 120 || next.State != impl.StateDisabled {
		t.Fatalf("hit after restore = %+v, want accumulated damage on top of the snapshot", next)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	h := newBody(hitCfg)
	mustHitBody(t, h, impl.HitRequest{HitID: "h1", Part: "leg", ImpactAngle: 90, Damage: 150})
	if err := h.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := h.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := h.Restore([]byte(`{"version":99}`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("wrong version restore error = %v, want ErrBadSnapshot", err)
	}
	status := mustPartStatus(t, h, "leg")
	if status.Damage != 120 || status.State != impl.StateDisabled {
		t.Fatalf("leg status after bad restores = %+v, want the disabled wound kept", status)
	}
	if _, err := h.Heal("leg", 30); err != nil {
		t.Fatalf("Heal after bad restores failed: %v", err)
	}
}
