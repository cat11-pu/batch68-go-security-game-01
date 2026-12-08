package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch68-go-game-dev-05"
)

var fuseCfg = impl.FuseConfig{
	FuseFrames:      3,
	MaxBounces:      3,
	Speed:           2,
	DampingPercent:  50,
	StepCells:       8,
	BlastRadius:     6,
	MaxBlastTargets: 8,
	BlastDamage:     60,
	OwnerHP:         100,
}

func mustNewFuse(t *testing.T, cfg impl.FuseConfig) *impl.FuseCookProjectile {
	t.Helper()
	projectile, err := impl.NewFuseCookProjectile(cfg, "hero")
	if err != nil {
		t.Fatalf("NewFuseCookProjectile failed: %v", err)
	}
	return projectile
}

func mustArmFuse(t *testing.T, projectile *impl.FuseCookProjectile) {
	t.Helper()
	if _, err := projectile.Arm(); err != nil {
		t.Fatalf("Arm failed: %v", err)
	}
}

func mustThrowFuse(t *testing.T, projectile *impl.FuseCookProjectile, direction impl.Vec) {
	t.Helper()
	if _, err := projectile.Throw(direction); err != nil {
		t.Fatalf("Throw(%+v) failed: %v", direction, err)
	}
}

func mustAddFuseTarget(t *testing.T, projectile *impl.FuseCookProjectile, id string, at impl.Vec, hp int) {
	t.Helper()
	if err := projectile.AddTarget(id, at, hp); err != nil {
		t.Fatalf("AddTarget(%q) failed: %v", id, err)
	}
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	cases := []impl.FuseConfig{
		{FuseFrames: 0, Speed: 1, StepCells: 1, BlastRadius: 1, MaxBlastTargets: 1, BlastDamage: 1, OwnerHP: 1},
		{FuseFrames: 1, MaxBounces: -1, Speed: 1, StepCells: 1, BlastRadius: 1, MaxBlastTargets: 1, BlastDamage: 1, OwnerHP: 1},
		{FuseFrames: 1, Speed: 0, StepCells: 1, BlastRadius: 1, MaxBlastTargets: 1, BlastDamage: 1, OwnerHP: 1},
		{FuseFrames: 1, Speed: 1, StepCells: 1, DampingPercent: 91, BlastRadius: 1, MaxBlastTargets: 1, BlastDamage: 1, OwnerHP: 1},
		{FuseFrames: 1, Speed: 1, StepCells: 0, BlastRadius: 1, MaxBlastTargets: 1, BlastDamage: 1, OwnerHP: 1},
		{FuseFrames: 1, Speed: 9, StepCells: 8, BlastRadius: 1, MaxBlastTargets: 1, BlastDamage: 1, OwnerHP: 1},
		{FuseFrames: 1, Speed: 1, StepCells: 1, BlastRadius: 0, MaxBlastTargets: 1, BlastDamage: 1, OwnerHP: 1},
		{FuseFrames: 1, Speed: 1, StepCells: 1, BlastRadius: 1, MaxBlastTargets: 0, BlastDamage: 1, OwnerHP: 1},
		{FuseFrames: 1, Speed: 1, StepCells: 1, BlastRadius: 1, MaxBlastTargets: 1, BlastDamage: 0, OwnerHP: 1},
		{FuseFrames: 1, Speed: 1, StepCells: 1, BlastRadius: 1, MaxBlastTargets: 1, BlastDamage: 1, OwnerHP: 0},
	}
	for _, cfg := range cases {
		if _, err := impl.NewFuseCookProjectile(cfg, "hero"); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("config %+v error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
	if _, err := impl.NewFuseCookProjectile(fuseCfg, ""); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("empty owner error = %v, want ErrInvalidConfig", err)
	}
}

func TestArmStartsFuseAndRejectsDoubleArm(t *testing.T) {
	projectile := mustNewFuse(t, fuseCfg)
	state := projectile.State()
	if state.Phase != impl.PhaseIdle || state.FuseRemaining != 3 || state.Position != (impl.Vec{}) {
		t.Fatalf("initial state = %+v, want idle at the origin with a full fuse", state)
	}
	if projectile.Owner() != "hero" || projectile.OwnerHP() != 100 {
		t.Fatalf("owner = %q/%d, want hero/100", projectile.Owner(), projectile.OwnerHP())
	}
	armed, err := projectile.Arm()
	if err != nil {
		t.Fatalf("Arm failed: %v", err)
	}
	if armed.Phase != impl.PhaseArmed || armed.FuseRemaining != 3 || !armed.Held {
		t.Fatalf("armed state = %+v, want armed, held and full fuse", armed)
	}
	if _, err := projectile.Arm(); !errors.Is(err, impl.ErrAlreadyArmed) {
		t.Fatalf("second Arm error = %v, want ErrAlreadyArmed", err)
	}
	if projectile.Stats().Arms != 1 {
		t.Fatalf("arms = %d, want 1", projectile.Stats().Arms)
	}
}

func TestHoldCooksFuse(t *testing.T) {
	projectile := mustNewFuse(t, fuseCfg)
	mustArmFuse(t, projectile)
	state, err := projectile.Hold(1)
	if err != nil {
		t.Fatalf("Hold failed: %v", err)
	}
	if state.FuseRemaining != 2 || state.Phase != impl.PhaseArmed {
		t.Fatalf("state after one held frame = %+v, want fuse 2 and armed", state)
	}
	state, err = projectile.Hold(0)
	if err != nil || state.FuseRemaining != 2 {
		t.Fatalf("Hold(0) = %+v/%v, want no change", state, err)
	}
	if _, err := projectile.Hold(-1); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("negative hold error = %v, want ErrInvalidInput", err)
	}
}

func TestCookingToZeroExplodesInHand(t *testing.T) {
	projectile := mustNewFuse(t, fuseCfg)
	mustArmFuse(t, projectile)
	if _, err := projectile.Hold(3); err != nil {
		t.Fatalf("Hold failed: %v", err)
	}
	state := projectile.State()
	if state.Phase != impl.PhaseExploded || state.FuseRemaining != 0 {
		t.Fatalf("state = %+v, want an in-hand explosion", state)
	}
	if projectile.OwnerHP() != 40 {
		t.Fatalf("owner hp = %d, want 40 after its own blast", projectile.OwnerHP())
	}
	explosion, ok := projectile.LastExplosion()
	if !ok || !explosion.OwnerDamaged || explosion.At != (impl.Vec{}) {
		t.Fatalf("explosion = %+v/%v, want the owner hit at the origin", explosion, ok)
	}
	if projectile.Stats().CookingExplosions != 1 || projectile.Explosions() != 1 {
		t.Fatalf("stats = %+v explosions %d, want one cooking explosion", projectile.Stats(), projectile.Explosions())
	}
	if _, err := projectile.Advance(1); !errors.Is(err, impl.ErrProjectileInactive) {
		t.Fatalf("advance after explosion error = %v, want ErrProjectileInactive", err)
	}
}

func TestThrowRequiresArmedAndValidDirection(t *testing.T) {
	projectile := mustNewFuse(t, fuseCfg)
	if _, err := projectile.Throw(impl.Vec{X: 1, Y: 0}); !errors.Is(err, impl.ErrNotArmed) {
		t.Fatalf("throw before arm error = %v, want ErrNotArmed", err)
	}
	if err := projectile.Pickup(); !errors.Is(err, impl.ErrNotDud) {
		t.Fatalf("pickup before dud error = %v, want ErrNotDud", err)
	}
	mustArmFuse(t, projectile)
	if _, err := projectile.Throw(impl.Vec{X: 2, Y: 0}); !errors.Is(err, impl.ErrInvalidDirection) {
		t.Fatalf("oversized direction error = %v, want ErrInvalidDirection", err)
	}
	if _, err := projectile.Throw(impl.Vec{}); !errors.Is(err, impl.ErrInvalidDirection) {
		t.Fatalf("zero direction error = %v, want ErrInvalidDirection", err)
	}
	state, err := projectile.Throw(impl.Vec{X: 1, Y: 0})
	if err != nil {
		t.Fatalf("Throw failed: %v", err)
	}
	if state.Phase != impl.PhaseFlying || state.Held || state.Velocity != (impl.Vec{X: 2, Y: 0}) || state.FuseRemaining != 3 {
		t.Fatalf("thrown state = %+v, want flying with speed two and the fuse untouched", state)
	}
	if projectile.Stats().Throws != 1 {
		t.Fatalf("throws = %d, want 1", projectile.Stats().Throws)
	}
}

func TestAdvanceMovesAndBurnsFuse(t *testing.T) {
	projectile := mustNewFuse(t, fuseCfg)
	mustArmFuse(t, projectile)
	mustThrowFuse(t, projectile, impl.Vec{X: 1, Y: 0})
	events, err := projectile.Advance(1)
	if err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1", len(events))
	}
	state := projectile.State()
	if state.Position != (impl.Vec{X: 2, Y: 0}) || state.FuseRemaining != 2 || state.Phase != impl.PhaseFlying {
		t.Fatalf("state after one frame = %+v, want position 2, fuse 2 and flying", state)
	}
	if _, err := projectile.Advance(1); err != nil {
		t.Fatalf("second Advance failed: %v", err)
	}
	state = projectile.State()
	if state.Position != (impl.Vec{X: 4, Y: 0}) || state.FuseRemaining != 1 {
		t.Fatalf("state after two frames = %+v, want position 4 and fuse 1", state)
	}
}

func TestBounceReflectsAndDamps(t *testing.T) {
	projectile := mustNewFuse(t, fuseCfg)
	if err := projectile.SetSurface(impl.Vec{X: 2, Y: 0}, impl.SurfaceWall); err != nil {
		t.Fatalf("SetSurface failed: %v", err)
	}
	mustArmFuse(t, projectile)
	mustThrowFuse(t, projectile, impl.Vec{X: 1, Y: 0})
	events, err := projectile.Advance(1)
	if err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	if len(events) != 1 || !events[0].Bounced || events[0].Surface != impl.SurfaceWall {
		t.Fatalf("events = %+v, want one wall bounce", events)
	}
	state := projectile.State()
	if state.Position != (impl.Vec{X: 1, Y: 0}) {
		t.Fatalf("position = %+v, want the last open cell before the wall", state.Position)
	}
	if state.Velocity != (impl.Vec{X: -1, Y: 0}) {
		t.Fatalf("velocity = %+v, want a damped reflection", state.Velocity)
	}
	if state.Bounces != 1 || state.Phase != impl.PhaseFlying {
		t.Fatalf("state = %+v, want one bounce and still flying", state)
	}
	if state.FuseRemaining != 2 {
		t.Fatalf("fuse = %d, want 2", state.FuseRemaining)
	}
}

func TestBounceLimitSlidesWithoutRebound(t *testing.T) {
	cfg := fuseCfg
	cfg.FuseFrames = 10
	cfg.MaxBounces = 2
	cfg.DampingPercent = 0
	cfg.Speed = 1
	projectile := mustNewFuse(t, cfg)
	if err := projectile.SetSurface(impl.Vec{X: 1, Y: 0}, impl.SurfaceWall); err != nil {
		t.Fatalf("SetSurface failed: %v", err)
	}
	if err := projectile.SetSurface(impl.Vec{X: -1, Y: 0}, impl.SurfaceWall); err != nil {
		t.Fatalf("SetSurface failed: %v", err)
	}
	mustArmFuse(t, projectile)
	mustThrowFuse(t, projectile, impl.Vec{X: 1, Y: 0})
	if _, err := projectile.Advance(1); err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	if state := projectile.State(); state.Bounces != 1 || state.Velocity != (impl.Vec{X: -1, Y: 0}) {
		t.Fatalf("after first bounce = %+v, want velocity -1", state)
	}
	if _, err := projectile.Advance(1); err != nil {
		t.Fatalf("second Advance failed: %v", err)
	}
	state := projectile.State()
	if state.Bounces != 2 || state.Phase != impl.PhaseSliding {
		t.Fatalf("after second bounce = %+v, want the sliding phase", state)
	}
	if _, err := projectile.Advance(1); err != nil {
		t.Fatalf("third Advance failed: %v", err)
	}
	state = projectile.State()
	if state.Bounces != 2 || state.Phase != impl.PhaseSliding || state.Position != (impl.Vec{}) {
		t.Fatalf("sliding state = %+v, want no extra bounce at the wall", state)
	}
	if state.Velocity != (impl.Vec{}) {
		t.Fatalf("sliding velocity = %+v, want zero after the wall", state.Velocity)
	}
}

func TestWaterTurnsDudAndFreezesFuse(t *testing.T) {
	projectile := mustNewFuse(t, fuseCfg)
	if err := projectile.SetSurface(impl.Vec{X: 1, Y: 0}, impl.SurfaceWater); err != nil {
		t.Fatalf("SetSurface failed: %v", err)
	}
	mustArmFuse(t, projectile)
	mustThrowFuse(t, projectile, impl.Vec{X: 1, Y: 0})
	events, err := projectile.Advance(1)
	if err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	if len(events) != 1 || !events[0].BecameDud {
		t.Fatalf("events = %+v, want a dud event", events)
	}
	state := projectile.State()
	if state.Phase != impl.PhaseDud || state.Position != (impl.Vec{X: 1, Y: 0}) || state.FuseRemaining != 2 {
		t.Fatalf("dud state = %+v, want a retained dud with the fuse frozen at 2", state)
	}
	if events, err := projectile.Advance(10); err != nil || len(events) != 0 {
		t.Fatalf("Advance on a dud = %+v/%v, want no events and no error", events, err)
	}
	if projectile.State().FuseRemaining != 2 || projectile.Explosions() != 0 {
		t.Fatalf("dud kept counting down or exploded: %+v", projectile.State())
	}
	if projectile.Stats().Duds != 1 {
		t.Fatalf("duds = %d, want 1", projectile.Stats().Duds)
	}
}

func TestPickupDudAndRejectsNonDud(t *testing.T) {
	projectile := mustNewFuse(t, fuseCfg)
	if err := projectile.SetSurface(impl.Vec{X: 1, Y: 0}, impl.SurfaceWater); err != nil {
		t.Fatalf("SetSurface failed: %v", err)
	}
	mustArmFuse(t, projectile)
	mustThrowFuse(t, projectile, impl.Vec{X: 1, Y: 0})
	if _, err := projectile.Advance(1); err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	if err := projectile.Pickup(); err != nil {
		t.Fatalf("Pickup failed: %v", err)
	}
	state := projectile.State()
	if !state.Held || state.Phase != impl.PhaseDud {
		t.Fatalf("state after pickup = %+v, want a held dud", state)
	}
	if err := projectile.Pickup(); err != nil {
		t.Fatalf("second Pickup failed: %v", err)
	}
	if _, err := projectile.Throw(impl.Vec{X: 1, Y: 0}); !errors.Is(err, impl.ErrNotArmed) {
		t.Fatalf("throw after dud pickup error = %v, want ErrNotArmed", err)
	}
	if projectile.Stats().Pickups != 2 {
		t.Fatalf("pickups = %d, want 2", projectile.Stats().Pickups)
	}
}

func TestExplosionDamageBands(t *testing.T) {
	projectile := mustNewFuse(t, fuseCfg)
	mustAddFuseTarget(t, projectile, "near", impl.Vec{X: 1, Y: 0}, 100)
	mustAddFuseTarget(t, projectile, "mid", impl.Vec{X: 3, Y: 0}, 100)
	mustAddFuseTarget(t, projectile, "edge", impl.Vec{X: 5, Y: 0}, 100)
	mustArmFuse(t, projectile)
	if _, err := projectile.Hold(3); err != nil {
		t.Fatalf("Hold failed: %v", err)
	}
	explosion, ok := projectile.LastExplosion()
	if !ok || !explosion.OwnerDamaged {
		t.Fatalf("explosion = %+v/%v, want the owner damaged", explosion, ok)
	}
	wantDamage := map[string]int{"hero": 60, "near": 60, "mid": 30, "edge": 20}
	for _, hit := range explosion.Hits {
		if wantDamage[hit.ID] != hit.Damage {
			t.Fatalf("hit %s damage = %d, want %d", hit.ID, hit.Damage, wantDamage[hit.ID])
		}
	}
	if len(explosion.Hits) != 4 {
		t.Fatalf("hits = %d, want owner plus three targets", len(explosion.Hits))
	}
	for id, wantHP := range map[string]int{"near": 40, "mid": 70, "edge": 80} {
		hp, ok := projectile.TargetHP(id)
		if !ok || hp != wantHP {
			t.Fatalf("target %s hp = %d/%v, want %d", id, hp, ok, wantHP)
		}
	}
}

func TestExplosionRespectsOcclusion(t *testing.T) {
	projectile := mustNewFuse(t, fuseCfg)
	if err := projectile.SetSurface(impl.Vec{X: 1, Y: 0}, impl.SurfaceWall); err != nil {
		t.Fatalf("SetSurface failed: %v", err)
	}
	mustAddFuseTarget(t, projectile, "behind", impl.Vec{X: 2, Y: 0}, 100)
	mustAddFuseTarget(t, projectile, "side", impl.Vec{X: 0, Y: 2}, 100)
	mustArmFuse(t, projectile)
	if _, err := projectile.Hold(3); err != nil {
		t.Fatalf("Hold failed: %v", err)
	}
	explosion, _ := projectile.LastExplosion()
	for _, hit := range explosion.Hits {
		if hit.ID == "behind" {
			t.Fatalf("occluded target was hit: %+v", explosion.Hits)
		}
	}
	if hp, _ := projectile.TargetHP("behind"); hp != 100 {
		t.Fatalf("behind hp = %d, want 100", hp)
	}
	if hp, _ := projectile.TargetHP("side"); hp != 40 {
		t.Fatalf("side hp = %d, want 40 after a full-band hit", hp)
	}
}

func TestExplosionTargetCap(t *testing.T) {
	cfg := fuseCfg
	cfg.MaxBlastTargets = 2
	projectile := mustNewFuse(t, cfg)
	mustAddFuseTarget(t, projectile, "d1", impl.Vec{X: 1, Y: 0}, 100)
	mustAddFuseTarget(t, projectile, "d2", impl.Vec{X: 2, Y: 0}, 100)
	mustAddFuseTarget(t, projectile, "d3", impl.Vec{X: 3, Y: 0}, 100)
	mustArmFuse(t, projectile)
	if _, err := projectile.Hold(3); err != nil {
		t.Fatalf("Hold failed: %v", err)
	}
	explosion, _ := projectile.LastExplosion()
	if len(explosion.Hits) != 2 {
		t.Fatalf("hits = %d, want the cap of two", len(explosion.Hits))
	}
	if explosion.Hits[0].ID != "hero" || explosion.Hits[1].ID != "d1" {
		t.Fatalf("hits = %+v, want the owner and the nearest target", explosion.Hits)
	}
	if hp, _ := projectile.TargetHP("d2"); hp != 100 {
		t.Fatalf("d2 hp = %d, want 100 outside the blast set", hp)
	}
}

func TestSnapshotRestorePreservesFuseAndBounces(t *testing.T) {
	projectile := mustNewFuse(t, fuseCfg)
	if err := projectile.SetSurface(impl.Vec{X: 2, Y: 0}, impl.SurfaceWall); err != nil {
		t.Fatalf("SetSurface failed: %v", err)
	}
	mustAddFuseTarget(t, projectile, "t1", impl.Vec{X: 5, Y: 0}, 100)
	mustArmFuse(t, projectile)
	mustThrowFuse(t, projectile, impl.Vec{X: 1, Y: 0})
	if _, err := projectile.Advance(1); err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	data, err := projectile.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want data", len(data), err)
	}
	restored := mustNewFuse(t, fuseCfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !reflect.DeepEqual(restored.State(), projectile.State()) {
		t.Fatalf("restored state = %+v, want %+v", restored.State(), projectile.State())
	}
	if hp, ok := restored.TargetHP("t1"); !ok || hp != 100 {
		t.Fatalf("restored target hp = %d/%v, want 100", hp, ok)
	}
	originalEvents, err := projectile.Advance(1)
	if err != nil {
		t.Fatalf("original Advance failed: %v", err)
	}
	restoredEvents, err := restored.Advance(1)
	if err != nil {
		t.Fatalf("restored Advance failed: %v", err)
	}
	if !reflect.DeepEqual(originalEvents, restoredEvents) {
		t.Fatalf("events = %+v/%+v, want identical frames", originalEvents, restoredEvents)
	}
	if restored.State().FuseRemaining != 1 || restored.State().Bounces != 1 {
		t.Fatalf("restored state after advance = %+v, want fuse 1 and one bounce", restored.State())
	}
}

func TestMalformedRestoreAndInactiveAdvance(t *testing.T) {
	projectile := mustNewFuse(t, fuseCfg)
	if _, err := projectile.Advance(1); !errors.Is(err, impl.ErrNotArmed) {
		t.Fatalf("advance before arm error = %v, want ErrNotArmed", err)
	}
	mustArmFuse(t, projectile)
	if _, err := projectile.Hold(3); err != nil {
		t.Fatalf("Hold failed: %v", err)
	}
	before := projectile.State()
	for _, bad := range [][]byte{nil, []byte("{"), []byte(`{"Config":{"FuseFrames":0}}`)} {
		if err := projectile.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", string(bad), err)
		}
	}
	if !reflect.DeepEqual(projectile.State(), before) || projectile.OwnerHP() != 40 {
		t.Fatal("a rejected restore changed the projectile state")
	}
	if _, err := projectile.Advance(1); !errors.Is(err, impl.ErrProjectileInactive) {
		t.Fatalf("advance after explosion error = %v, want ErrProjectileInactive", err)
	}
}
