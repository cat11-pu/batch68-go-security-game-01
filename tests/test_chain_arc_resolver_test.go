package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch68-go-game-dev-04"
)

var chainCfg = impl.ChainConfig{
	Radius:         10,
	MaxHops:        5,
	MaxTargets:     3,
	BaseDamage:     100,
	DecayPercent:   50,
	MinHopDamage:   10,
	MaxTotalDamage: 1000,
}

func mustNewChain(t *testing.T, cfg impl.ChainConfig) *impl.ChainArcResolver {
	t.Helper()
	resolver, err := impl.NewChainArcResolver(cfg)
	if err != nil {
		t.Fatalf("NewChainArcResolver failed: %v", err)
	}
	return resolver
}

func mustRegisterChain(t *testing.T, resolver *impl.ChainArcResolver, id string, x int, y int, hp int) {
	t.Helper()
	if err := resolver.RegisterEntity(impl.Entity{ID: id, X: x, Y: y, HP: hp}); err != nil {
		t.Fatalf("RegisterEntity(%q) failed: %v", id, err)
	}
}

func mustCastChain(t *testing.T, resolver *impl.ChainArcResolver, castID string, casterID string, targetID string) impl.ChainRecord {
	t.Helper()
	record, err := resolver.Cast(impl.CastRequest{CastID: castID, CasterID: casterID, TargetID: targetID})
	if err != nil {
		t.Fatalf("Cast(%q, %q, %q) failed: %v", castID, casterID, targetID, err)
	}
	return record
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	cases := []impl.ChainConfig{
		{Radius: 0, MaxHops: 1, MaxTargets: 1, BaseDamage: 1, DecayPercent: 10, MinHopDamage: 1, MaxTotalDamage: 1},
		{Radius: 1, MaxHops: 0, MaxTargets: 1, BaseDamage: 1, DecayPercent: 10, MinHopDamage: 1, MaxTotalDamage: 1},
		{Radius: 1, MaxHops: 1, MaxTargets: 0, BaseDamage: 1, DecayPercent: 10, MinHopDamage: 1, MaxTotalDamage: 1},
		{Radius: 1, MaxHops: 1, MaxTargets: 1, BaseDamage: 0, DecayPercent: 10, MinHopDamage: 1, MaxTotalDamage: 1},
		{Radius: 1, MaxHops: 1, MaxTargets: 1, BaseDamage: 10, DecayPercent: 91, MinHopDamage: 1, MaxTotalDamage: 10},
		{Radius: 1, MaxHops: 1, MaxTargets: 1, BaseDamage: 10, DecayPercent: 10, MinHopDamage: 0, MaxTotalDamage: 10},
		{Radius: 1, MaxHops: 1, MaxTargets: 1, BaseDamage: 10, DecayPercent: 10, MinHopDamage: 11, MaxTotalDamage: 10},
		{Radius: 1, MaxHops: 1, MaxTargets: 1, BaseDamage: 10, DecayPercent: 10, MinHopDamage: 1, MaxTotalDamage: 9},
	}
	for _, cfg := range cases {
		if _, err := impl.NewChainArcResolver(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("config %+v error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
}

func TestRegisterAndKillEntity(t *testing.T) {
	resolver := mustNewChain(t, chainCfg)
	mustRegisterChain(t, resolver, "a", 0, 0, 1000)
	if err := resolver.RegisterEntity(impl.Entity{ID: "a", X: 1, Y: 1, HP: 10}); !errors.Is(err, impl.ErrDuplicateEntity) {
		t.Fatalf("duplicate entity error = %v, want ErrDuplicateEntity", err)
	}
	if err := resolver.RegisterEntity(impl.Entity{ID: "", X: 1, Y: 1, HP: 10}); !errors.Is(err, impl.ErrInvalidEntity) {
		t.Fatalf("empty entity error = %v, want ErrInvalidEntity", err)
	}
	if err := resolver.RegisterEntity(impl.Entity{ID: "z", X: 1, Y: 1, HP: 0}); !errors.Is(err, impl.ErrInvalidEntity) {
		t.Fatalf("zero hp entity error = %v, want ErrInvalidEntity", err)
	}
	if err := resolver.KillEntity("missing"); !errors.Is(err, impl.ErrUnknownEntity) {
		t.Fatalf("unknown kill error = %v, want ErrUnknownEntity", err)
	}
	if err := resolver.KillEntity("a"); err != nil {
		t.Fatalf("KillEntity failed: %v", err)
	}
	entity, ok := resolver.Entity("a")
	if !ok || entity.Alive || entity.HP != 0 {
		t.Fatalf("entity after kill = %+v/%v, want dead with zero hp", entity, ok)
	}
	if err := resolver.KillEntity("a"); err != nil {
		t.Fatalf("second kill failed: %v", err)
	}
	if err := resolver.BlockSight("a", "missing"); !errors.Is(err, impl.ErrUnknownEntity) {
		t.Fatalf("unknown sight error = %v, want ErrUnknownEntity", err)
	}
	if err := resolver.BlockSight("a", "a"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("self sight error = %v, want ErrInvalidRequest", err)
	}
}

func TestBeginLocksFirstHop(t *testing.T) {
	resolver := mustNewChain(t, chainCfg)
	mustRegisterChain(t, resolver, "a", 0, 0, 1000)
	mustRegisterChain(t, resolver, "b", 3, 0, 500)
	record, err := resolver.Begin(impl.CastRequest{CastID: "cast-1", CasterID: "a", TargetID: "b"})
	if err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	if len(record.Hops) != 1 {
		t.Fatalf("hops = %d, want 1", len(record.Hops))
	}
	first := record.Hops[0]
	if first.FromID != "a" || first.ToID != "b" || first.Damage != 100 || first.Distance != 3 {
		t.Fatalf("first hop = %+v, want a to b with 100 damage at distance 3", first)
	}
	if !reflect.DeepEqual(record.Visited, []string{"a", "b"}) || record.TotalDamage != 100 || record.Terminated {
		t.Fatalf("record = %+v, want visited a/b, total 100 and open", record)
	}
	entity, _ := resolver.Entity("b")
	if entity.HP != 400 {
		t.Fatalf("target hp = %d, want 400", entity.HP)
	}
	stored, ok := resolver.Record("cast-1")
	if !ok || stored.TotalDamage != 100 {
		t.Fatalf("Record = %+v/%v, want the opened cast", stored, ok)
	}
	if total, ok := resolver.TotalDamage("cast-1"); !ok || total != 100 {
		t.Fatalf("TotalDamage = %d/%v, want 100", total, ok)
	}
}

func TestBeginRejectsOutOfRange(t *testing.T) {
	resolver := mustNewChain(t, chainCfg)
	mustRegisterChain(t, resolver, "a", 0, 0, 1000)
	mustRegisterChain(t, resolver, "far", 11, 0, 100)
	if _, err := resolver.Begin(impl.CastRequest{CastID: "cast-1", CasterID: "a", TargetID: "far"}); !errors.Is(err, impl.ErrTargetOutOfRange) {
		t.Fatalf("range error = %v, want ErrTargetOutOfRange", err)
	}
	if _, err := resolver.Begin(impl.CastRequest{CastID: "cast-2", CasterID: "a", TargetID: "missing"}); !errors.Is(err, impl.ErrUnknownEntity) {
		t.Fatalf("unknown target error = %v, want ErrUnknownEntity", err)
	}
	if _, err := resolver.Begin(impl.CastRequest{CastID: "", CasterID: "a", TargetID: "far"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty cast error = %v, want ErrInvalidRequest", err)
	}
	if _, err := resolver.Begin(impl.CastRequest{CastID: "cast-3", CasterID: "a", TargetID: "a"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("self target error = %v, want ErrInvalidRequest", err)
	}
}

func TestCastPicksNearestEachHop(t *testing.T) {
	resolver := mustNewChain(t, chainCfg)
	mustRegisterChain(t, resolver, "a", 0, 0, 1000)
	mustRegisterChain(t, resolver, "b", 3, 0, 500)
	mustRegisterChain(t, resolver, "c", 4, 0, 500)
	mustRegisterChain(t, resolver, "d", 8, 0, 500)
	record := mustCastChain(t, resolver, "cast-1", "a", "b")
	if len(record.Hops) != 3 {
		t.Fatalf("hops = %d, want 3", len(record.Hops))
	}
	got := []string{record.Hops[0].ToID, record.Hops[1].ToID, record.Hops[2].ToID}
	if !reflect.DeepEqual(got, []string{"b", "c", "d"}) {
		t.Fatalf("hop targets = %v, want b, c, d", got)
	}
	damages := []int{record.Hops[0].Damage, record.Hops[1].Damage, record.Hops[2].Damage}
	if !reflect.DeepEqual(damages, []int{100, 50, 25}) {
		t.Fatalf("hop damages = %v, want 100, 50, 25", damages)
	}
	if record.TotalDamage != 175 || !record.Terminated || record.Reason != "no-target" {
		t.Fatalf("record = %+v, want total 175 terminated with no-target", record)
	}
}

func TestCastBreaksDistanceTiesByID(t *testing.T) {
	resolver := mustNewChain(t, chainCfg)
	mustRegisterChain(t, resolver, "a", 0, 0, 1000)
	mustRegisterChain(t, resolver, "b", 3, 0, 500)
	mustRegisterChain(t, resolver, "c", 3, 4, 500)
	mustRegisterChain(t, resolver, "d", 7, 0, 500)
	record := mustCastChain(t, resolver, "cast-1", "a", "b")
	if len(record.Hops) < 2 {
		t.Fatalf("hops = %d, want at least 2", len(record.Hops))
	}
	if record.Hops[1].ToID != "c" {
		t.Fatalf("tie winner = %q, want c by identifier order", record.Hops[1].ToID)
	}
}

func TestDamageDecaysToFloor(t *testing.T) {
	cfg := chainCfg
	cfg.DecayPercent = 60
	cfg.MaxHops = 6
	cfg.MaxTargets = 6
	resolver := mustNewChain(t, cfg)
	mustRegisterChain(t, resolver, "a", 0, 0, 100000)
	for index := 0; index < 5; index++ {
		mustRegisterChain(t, resolver, []string{"t1", "t2", "t3", "t4", "t5"}[index], index+1, 0, 10000)
	}
	record := mustCastChain(t, resolver, "cast-1", "a", "t1")
	damages := make([]int, 0, len(record.Hops))
	for _, hop := range record.Hops {
		damages = append(damages, hop.Damage)
	}
	if !reflect.DeepEqual(damages, []int{100, 40, 16, 10, 10}) {
		t.Fatalf("damages = %v, want the decayed sequence floored at ten", damages)
	}
}

func TestTotalDamageCapTruncatesHop(t *testing.T) {
	cfg := chainCfg
	cfg.MaxTotalDamage = 120
	resolver := mustNewChain(t, cfg)
	mustRegisterChain(t, resolver, "a", 0, 0, 1000)
	mustRegisterChain(t, resolver, "b", 1, 0, 1000)
	mustRegisterChain(t, resolver, "c", 2, 0, 1000)
	record := mustCastChain(t, resolver, "cast-1", "a", "b")
	if len(record.Hops) != 2 {
		t.Fatalf("hops = %d, want 2", len(record.Hops))
	}
	if record.Hops[1].Damage != 20 || record.TotalDamage != 120 {
		t.Fatalf("second damage/total = %d/%d, want 20/120", record.Hops[1].Damage, record.TotalDamage)
	}
	if !record.Terminated || record.Reason != "damage-cap" {
		t.Fatalf("record = %+v, want a damage cap stop", record)
	}
}

func TestMaxHopsTerminates(t *testing.T) {
	cfg := chainCfg
	cfg.MaxHops = 2
	resolver := mustNewChain(t, cfg)
	mustRegisterChain(t, resolver, "a", 0, 0, 1000)
	mustRegisterChain(t, resolver, "b", 1, 0, 1000)
	mustRegisterChain(t, resolver, "c", 2, 0, 1000)
	record := mustCastChain(t, resolver, "cast-1", "a", "b")
	if len(record.Hops) != 2 || record.TotalDamage != 150 {
		t.Fatalf("hops/total = %d/%d, want 2/150", len(record.Hops), record.TotalDamage)
	}
	if !record.Terminated || record.Reason != "hop-limit" {
		t.Fatalf("record = %+v, want a hop limit stop", record)
	}
}

func TestNoTargetTerminates(t *testing.T) {
	resolver := mustNewChain(t, chainCfg)
	mustRegisterChain(t, resolver, "a", 0, 0, 1000)
	mustRegisterChain(t, resolver, "b", 1, 0, 1000)
	record := mustCastChain(t, resolver, "cast-1", "a", "b")
	if len(record.Hops) != 1 || !record.Terminated || record.Reason != "no-target" {
		t.Fatalf("record = %+v, want one hop and a no-target stop", record)
	}
	if resolver.Stats().NoTargetStops != 1 {
		t.Fatalf("no-target stops = %d, want 1", resolver.Stats().NoTargetStops)
	}
}

func TestBlockedSightRejectsBegin(t *testing.T) {
	resolver := mustNewChain(t, chainCfg)
	mustRegisterChain(t, resolver, "a", 0, 0, 1000)
	mustRegisterChain(t, resolver, "b", 1, 0, 1000)
	if err := resolver.BlockSight("a", "b"); err != nil {
		t.Fatalf("BlockSight failed: %v", err)
	}
	if _, err := resolver.Begin(impl.CastRequest{CastID: "cast-1", CasterID: "a", TargetID: "b"}); !errors.Is(err, impl.ErrNoLineOfSight) {
		t.Fatalf("blocked begin error = %v, want ErrNoLineOfSight", err)
	}
	if err := resolver.ClearSight("a", "b"); err != nil {
		t.Fatalf("ClearSight failed: %v", err)
	}
	if _, err := resolver.Begin(impl.CastRequest{CastID: "cast-2", CasterID: "a", TargetID: "b"}); err != nil {
		t.Fatalf("begin after clearing sight failed: %v", err)
	}
}

func TestSightSnapshotFrozenAtBegin(t *testing.T) {
	resolver := mustNewChain(t, chainCfg)
	mustRegisterChain(t, resolver, "a", 0, 0, 1000)
	mustRegisterChain(t, resolver, "b", 1, 0, 1000)
	mustRegisterChain(t, resolver, "c", 2, 0, 1000)
	if _, err := resolver.Begin(impl.CastRequest{CastID: "cast-1", CasterID: "a", TargetID: "b"}); err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	if err := resolver.BlockSight("b", "c"); err != nil {
		t.Fatalf("BlockSight failed: %v", err)
	}
	record, err := resolver.Next("cast-1")
	if err != nil {
		t.Fatalf("Next failed: %v", err)
	}
	if len(record.Hops) != 2 || record.Hops[1].ToID != "c" {
		t.Fatalf("record after later block = %+v, want c hit from the cast-time snapshot", record)
	}
}

func TestDeadMainTargetContinuesFromPosition(t *testing.T) {
	resolver := mustNewChain(t, chainCfg)
	mustRegisterChain(t, resolver, "a", 0, 0, 1000)
	mustRegisterChain(t, resolver, "b", 3, 0, 50)
	mustRegisterChain(t, resolver, "c", 4, 0, 1000)
	if _, err := resolver.Begin(impl.CastRequest{CastID: "cast-1", CasterID: "a", TargetID: "b"}); err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	entity, _ := resolver.Entity("b")
	if entity.Alive {
		t.Fatal("main target survived a lethal first hop")
	}
	record, err := resolver.Next("cast-1")
	if err != nil {
		t.Fatalf("Next failed: %v", err)
	}
	if len(record.Hops) != 2 || record.Hops[1].FromID != "b" || record.Hops[1].ToID != "c" {
		t.Fatalf("second hop = %+v, want the chain to continue from the dead target position", record.Hops)
	}
}

func TestRepeatCastIsIdempotent(t *testing.T) {
	resolver := mustNewChain(t, chainCfg)
	mustRegisterChain(t, resolver, "a", 0, 0, 1000)
	mustRegisterChain(t, resolver, "b", 1, 0, 1000)
	mustRegisterChain(t, resolver, "c", 2, 0, 1000)
	request := impl.CastRequest{CastID: "cast-1", CasterID: "a", TargetID: "b"}
	first := mustCastChain(t, resolver, request.CastID, request.CasterID, request.TargetID)
	entityBefore, _ := resolver.Entity("c")
	second, err := resolver.Cast(request)
	if err != nil {
		t.Fatalf("repeat Cast failed: %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("repeat record = %+v, want %+v", second, first)
	}
	entityAfter, _ := resolver.Entity("c")
	if entityBefore.HP != entityAfter.HP {
		t.Fatalf("repeat cast changed hp from %d to %d", entityBefore.HP, entityAfter.HP)
	}
	if resolver.Stats().RepeatSubmissions != 1 {
		t.Fatalf("repeat submissions = %d, want 1", resolver.Stats().RepeatSubmissions)
	}
}

func TestSnapshotRestoreAndMalformed(t *testing.T) {
	resolver := mustNewChain(t, chainCfg)
	mustRegisterChain(t, resolver, "a", 0, 0, 1000)
	mustRegisterChain(t, resolver, "b", 1, 0, 1000)
	mustRegisterChain(t, resolver, "c", 2, 0, 1000)
	mustRegisterChain(t, resolver, "d", 3, 0, 1000)
	if _, err := resolver.Begin(impl.CastRequest{CastID: "cast-1", CasterID: "a", TargetID: "b"}); err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	if _, err := resolver.Next("cast-1"); err != nil {
		t.Fatalf("Next failed: %v", err)
	}
	data, err := resolver.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want data", len(data), err)
	}
	restored := mustNewChain(t, chainCfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	originalRecord, _ := resolver.Record("cast-1")
	restoredRecord, ok := restored.Record("cast-1")
	if !ok || !reflect.DeepEqual(originalRecord, restoredRecord) {
		t.Fatalf("restored record = %+v, want %+v", restoredRecord, originalRecord)
	}
	for _, id := range []string{"a", "b", "c", "d"} {
		originalEntity, _ := resolver.Entity(id)
		restoredEntity, _ := restored.Entity(id)
		if originalEntity.HP != restoredEntity.HP {
			t.Fatalf("entity %s hp = %d, want %d", id, restoredEntity.HP, originalEntity.HP)
		}
	}
	originalNext, err := resolver.Next("cast-1")
	if err != nil {
		t.Fatalf("original Next failed: %v", err)
	}
	restoredNext, err := restored.Next("cast-1")
	if err != nil {
		t.Fatalf("restored Next failed: %v", err)
	}
	if !reflect.DeepEqual(originalNext, restoredNext) {
		t.Fatalf("continued record = %+v, want %+v", restoredNext, originalNext)
	}
	for _, bad := range [][]byte{nil, []byte("{"), []byte(`{"Config":{"Radius":0}}`)} {
		if err := restored.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", string(bad), err)
		}
	}
	storedAfter, ok := restored.Record("cast-1")
	if !ok || storedAfter.TotalDamage != restoredNext.TotalDamage {
		t.Fatal("a rejected restore changed the cast record")
	}
}
