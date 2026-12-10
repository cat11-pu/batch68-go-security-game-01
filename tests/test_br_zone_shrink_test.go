package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-br-zone-shrink"
)

func testZoneConfig() impl.Config {
	return impl.Config{
		MaxPhases:  4,
		MaxPlayers: 6,
		MaxScan:    16,
	}
}

func newZone(t *testing.T) *impl.BattleRoyaleZone {
	t.Helper()
	return impl.NewBattleRoyaleZone(testZoneConfig())
}

func declarePhase(t *testing.T, zone *impl.BattleRoyaleZone, spec impl.PhaseSpec) {
	t.Helper()
	if err := zone.DeclarePhase(spec); err != nil {
		t.Fatalf("DeclarePhase(%+v): %v", spec, err)
	}
}

func startPhase(t *testing.T, zone *impl.BattleRoyaleZone, index int32) impl.PhaseReport {
	t.Helper()
	report, err := zone.StartPhase(index)
	if err != nil {
		t.Fatalf("StartPhase(%d): %v", index, err)
	}
	return report
}

func setCircle(t *testing.T, zone *impl.BattleRoyaleZone, x, y, radius int64) impl.CircleView {
	t.Helper()
	view, err := zone.SetCircle(x, y, radius)
	if err != nil {
		t.Fatalf("SetCircle(%d, %d, %d): %v", x, y, radius, err)
	}
	return view
}

func joinPlayer(t *testing.T, zone *impl.BattleRoyaleZone, player string, hp int64) impl.PlayerView {
	t.Helper()
	view, err := zone.JoinPlayer(player, hp)
	if err != nil {
		t.Fatalf("JoinPlayer(%s, %d): %v", player, hp, err)
	}
	return view
}

func locatePlayer(t *testing.T, zone *impl.BattleRoyaleZone, player string, x, y int64, phase int32) impl.LocateView {
	t.Helper()
	view, err := zone.Locate(player, x, y, phase)
	if err != nil {
		t.Fatalf("Locate(%s, %d, %d, %d): %v", player, x, y, phase, err)
	}
	return view
}

func damagePlayer(t *testing.T, zone *impl.BattleRoyaleZone, player string, phase int32) impl.DamageReport {
	t.Helper()
	report, err := zone.Damage(player, phase)
	if err != nil {
		t.Fatalf("Damage(%s, %d): %v", player, phase, err)
	}
	checkZoneScan(t, report.Scanned, zone.Config().MaxScan)
	return report
}

func checkZoneScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 0 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 0 and %d", scanned, max)
	}
}

func wantZoneStrings(t *testing.T, what string, got, want []string) {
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

func TestNewZoneReportsEmptyState(t *testing.T) {
	zone := impl.NewBattleRoyaleZone(testZoneConfig())
	if got := zone.Config(); got != testZoneConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testZoneConfig())
	}
	if got := zone.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := zone.CurrentPhase(); got != 0 {
		t.Fatalf("CurrentPhase() = %d, want 0", got)
	}
	if got := zone.Phases(); len(got) != 0 {
		t.Fatalf("Phases() = %v, want none", got)
	}
	if got := zone.PhaseCount(); got != 0 {
		t.Fatalf("PhaseCount() = %d, want 0", got)
	}
	if view, ok := zone.Phase(1); ok || view.Index != 0 {
		t.Fatalf("Phase(1) = %+v/%v, want no phase", view, ok)
	}
	if view, ok := zone.Circle(); ok || view.Radius != 0 {
		t.Fatalf("Circle() = %+v/%v, want no circle", view, ok)
	}
	if got := zone.Players(); len(got) != 0 {
		t.Fatalf("Players() = %v, want none", got)
	}
	if got := zone.PlayerCount(); got != 0 {
		t.Fatalf("PlayerCount() = %d, want 0", got)
	}
	if view, ok := zone.Player("p-1"); ok || view.Player != "" {
		t.Fatalf("Player(p-1) = %+v/%v, want an unknown player", view, ok)
	}
	if got := zone.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := zone.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := zone.LastPhase(); got != (impl.PhaseReport{}) {
		t.Fatalf("LastPhase() = %+v, want zero", got)
	}
	if got := zone.LastCircle(); got != (impl.CircleView{}) {
		t.Fatalf("LastCircle() = %+v, want zero", got)
	}
	if got := zone.LastLocate(); got != (impl.LocateView{}) {
		t.Fatalf("LastLocate() = %+v, want zero", got)
	}
	if got := zone.LastDamage(); got != (impl.DamageReport{}) {
		t.Fatalf("LastDamage() = %+v, want zero", got)
	}
	if err := zone.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	zone := newZone(t)
	declarePhase(t, zone, impl.PhaseSpec{Index: 1, Radius: 800, OutsideDamage: 10})
	joinPlayer(t, zone, "p-1", 100)
	tightPhases := testZoneConfig()
	tightPhases.MaxPhases = 0
	if err := zone.Configure(tightPhases); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no phase capacity = %v, want ErrConfig", err)
	}
	tightPlayers := testZoneConfig()
	tightPlayers.MaxPlayers = 0
	if err := zone.Configure(tightPlayers); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no player capacity = %v, want ErrConfig", err)
	}
	wide := impl.Config{MaxPhases: 6, MaxPlayers: 8, MaxScan: 24}
	if err := zone.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := zone.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if err := zone.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	if got := zone.Config(); got != wide {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, wide)
	}
	stats := zone.Stats()
	if stats.Declares != 1 || stats.Joins != 1 || stats.Rejected != 3 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want one declaration, one join and three rejections", stats)
	}
	if got := zone.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want declaration to leave it at 0", got)
	}
}

func TestDeclarePhasesIndexesTiers(t *testing.T) {
	zone := newZone(t)
	declarePhase(t, zone, impl.PhaseSpec{Index: 1, Radius: 800, OutsideDamage: 10})
	declarePhase(t, zone, impl.PhaseSpec{Index: 3, Radius: 150, OutsideDamage: 40})
	if err := zone.DeclarePhase(impl.PhaseSpec{Index: 2, Radius: 400, OutsideDamage: 20}); !errors.Is(err, impl.ErrPhaseOrder) {
		t.Fatalf("DeclarePhase out of order = %v, want ErrPhaseOrder", err)
	}
	declarePhase(t, zone, impl.PhaseSpec{Index: 4, Radius: 100, OutsideDamage: 5})
	want := []impl.PhaseView{
		{Index: 1, Radius: 800, OutsideDamage: 10, Revision: 1},
		{Index: 3, Radius: 150, OutsideDamage: 40, Revision: 2},
		{Index: 4, Radius: 100, OutsideDamage: 5, Revision: 3},
	}
	if got := zone.Phases(); !slices.Equal(got, want) {
		t.Fatalf("Phases() = %+v, want %+v", got, want)
	}
	if view, ok := zone.Phase(3); !ok || view != want[1] {
		t.Fatalf("Phase(3) = %+v/%v, want the three phase", view, ok)
	}
	if view, ok := zone.Phase(2); ok || view.Index != 0 {
		t.Fatalf("Phase(2) = %+v/%v, want no phase", view, ok)
	}
	if got := zone.PhaseCount(); got != 3 {
		t.Fatalf("PhaseCount() = %d, want 3", got)
	}
	if err := zone.DeclarePhase(impl.PhaseSpec{Index: 1, Radius: 800, OutsideDamage: 10}); !errors.Is(err, impl.ErrDuplicatePhase) {
		t.Fatalf("repeated DeclarePhase = %v, want ErrDuplicatePhase", err)
	}
	if err := zone.DeclarePhase(impl.PhaseSpec{Index: 0, Radius: 100, OutsideDamage: 5}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DeclarePhase with index zero = %v, want ErrArgument", err)
	}
	if err := zone.DeclarePhase(impl.PhaseSpec{Index: 5, Radius: 0, OutsideDamage: 5}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DeclarePhase with zero radius = %v, want ErrArgument", err)
	}
	if err := zone.DeclarePhase(impl.PhaseSpec{Index: 6, Radius: 100, OutsideDamage: -1}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DeclarePhase with negative damage = %v, want ErrArgument", err)
	}
	stats := zone.Stats()
	if stats.Declares != 3 || stats.Rejected != 5 || stats.PhaseCount != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three declarations and five rejections", stats)
	}
	if err := zone.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestStartPhaseAndSetCircle(t *testing.T) {
	zone := newZone(t)
	declarePhase(t, zone, impl.PhaseSpec{Index: 1, Radius: 800, OutsideDamage: 10})
	report := startPhase(t, zone, 1)
	checkZoneScan(t, report.Scanned, zone.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.PhaseReport{Phase: 1, Previous: 0, Radius: 800, Players: 0, Version: 1, Revision: 2}) {
		t.Fatalf("StartPhase(1) = %+v, want the first phase at revision 2", report)
	}
	if view, ok := zone.Circle(); !ok || view != (impl.CircleView{X: 0, Y: 0, Radius: 800, Phase: 1, Version: 1, Revision: 2}) {
		t.Fatalf("Circle() = %+v/%v, want the declared circle", view, ok)
	}
	moved := setCircle(t, zone, 10, 20, 800)
	if moved != (impl.CircleView{X: 10, Y: 20, Radius: 800, Phase: 1, Version: 2, Revision: 3}) {
		t.Fatalf("SetCircle(10, 20, 800) = %+v, want version two at revision 3", moved)
	}
	if _, err := zone.StartPhase(2); !errors.Is(err, impl.ErrUnknownPhase) {
		t.Fatalf("StartPhase of an undeclared phase = %v, want ErrUnknownPhase", err)
	}
	if _, err := zone.StartPhase(1); !errors.Is(err, impl.ErrPhaseOrder) {
		t.Fatalf("repeated StartPhase = %v, want ErrPhaseOrder", err)
	}
	if _, err := zone.SetCircle(0, 0, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SetCircle with zero radius = %v, want ErrArgument", err)
	}
	if got := zone.CurrentPhase(); got != 1 {
		t.Fatalf("CurrentPhase() = %d, want 1", got)
	}
	if got := zone.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	stats := zone.Stats()
	if stats.Starts != 1 || stats.Circles != 1 || stats.Rejected != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want one start, one circle and three rejections", stats)
	}
	if err := zone.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestJoinPlayersIndexPositions(t *testing.T) {
	zone := newZone(t)
	first := joinPlayer(t, zone, "p-1", 100)
	if first != (impl.PlayerView{Player: "p-1", HP: 100, Revision: 1}) {
		t.Fatalf("JoinPlayer(p-1) = %+v, want the first player at revision 1", first)
	}
	joinPlayer(t, zone, "p-2", 80)
	if view, ok := zone.Player("p-1"); !ok || view != first {
		t.Fatalf("Player(p-1) = %+v/%v, want the joined player", view, ok)
	}
	wantZoneStrings(t, "Players()", zone.Players(), []string{"p-1", "p-2"})
	if got := zone.PlayerCount(); got != 2 {
		t.Fatalf("PlayerCount() = %d, want 2", got)
	}
	if _, err := zone.JoinPlayer("p-1", 100); !errors.Is(err, impl.ErrDuplicatePlayer) {
		t.Fatalf("repeated JoinPlayer = %v, want ErrDuplicatePlayer", err)
	}
	if _, err := zone.JoinPlayer("", 100); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("JoinPlayer with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := zone.JoinPlayer("p-3", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("JoinPlayer with zero hit points = %v, want ErrArgument", err)
	}
	stats := zone.Stats()
	if stats.Joins != 2 || stats.Rejected != 3 || stats.PlayerCount != 2 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want two joins and three rejections", stats)
	}
	if err := zone.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestLocatePlayerInsideAndOutside(t *testing.T) {
	zone := newZone(t)
	declarePhase(t, zone, impl.PhaseSpec{Index: 1, Radius: 800, OutsideDamage: 10})
	startPhase(t, zone, 1)
	joinPlayer(t, zone, "p-1", 100)
	inside := locatePlayer(t, zone, "p-1", 350, 350, 1)
	if inside != (impl.LocateView{Player: "p-1", X: 350, Y: 350, Phase: 1, Inside: true, Version: 1, Revision: 4}) {
		t.Fatalf("Locate(p-1, 350, 350, 1) = %+v, want inside the first circle", inside)
	}
	if ok, err := zone.Inside("p-1"); err != nil || !ok {
		t.Fatalf("Inside(p-1) = %v/%v, want inside", ok, err)
	}
	outside := locatePlayer(t, zone, "p-1", 900, 0, 1)
	if outside != (impl.LocateView{Player: "p-1", X: 900, Y: 0, Phase: 1, Inside: false, Version: 1, Revision: 5}) {
		t.Fatalf("Locate(p-1, 900, 0, 1) = %+v, want outside the first circle", outside)
	}
	if ok, err := zone.Inside("p-1"); err != nil || ok {
		t.Fatalf("Inside(p-1) = %v/%v, want outside", ok, err)
	}
	if view, ok := zone.Player("p-1"); !ok || view.X != 900 || view.Y != 0 || view.Revision != 5 {
		t.Fatalf("Player(p-1) = %+v/%v, want the reported position", view, ok)
	}
	stats := zone.Stats()
	if stats.Locates != 2 || stats.Rejected != 0 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want two position reports", stats)
	}
	if got := zone.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want the position reports to leave it at 1", got)
	}
	if err := zone.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDamageSettlesOnePlayer(t *testing.T) {
	zone := newZone(t)
	declarePhase(t, zone, impl.PhaseSpec{Index: 1, Radius: 800, OutsideDamage: 10})
	startPhase(t, zone, 1)
	joinPlayer(t, zone, "p-1", 100)
	locatePlayer(t, zone, "p-1", 900, 0, 1)
	first := damagePlayer(t, zone, "p-1", 1)
	first.Scanned = 0
	if first != (impl.DamageReport{Player: "p-1", Phase: 1, Version: 1, Inside: false, Amount: 10, HP: 90, Revision: 5}) {
		t.Fatalf("Damage(p-1, 1) = %+v, want ten damage at revision 5", first)
	}
	second := damagePlayer(t, zone, "p-1", 1)
	if second.Amount != 10 || second.HP != 80 || second.Revision != 6 {
		t.Fatalf("Damage(p-1, 1) again = %+v, want the second tick at revision 6", second)
	}
	if view, ok := zone.Player("p-1"); !ok || view != (impl.PlayerView{Player: "p-1", X: 900, Y: 0, HP: 80, Damage: 20, Revision: 6}) {
		t.Fatalf("Player(p-1) = %+v/%v, want the damage settled", view, ok)
	}
	if got := zone.Summary(); got != (impl.Summary{Phases: 1, Players: 1, Outside: 1, Damage: 20, Version: 1, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want one outside player", got)
	}
	if got := zone.LastDamage(); got != second {
		t.Fatalf("LastDamage() = %+v, want %+v", got, second)
	}
	stats := zone.Stats()
	if stats.Damages != 2 || stats.Scanned != 1 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want two settlements", stats)
	}
	if err := zone.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestStartNextPhaseKeepsRoster(t *testing.T) {
	zone := newZone(t)
	declarePhase(t, zone, impl.PhaseSpec{Index: 1, Radius: 800, OutsideDamage: 10})
	declarePhase(t, zone, impl.PhaseSpec{Index: 2, Radius: 400, OutsideDamage: 20})
	declarePhase(t, zone, impl.PhaseSpec{Index: 3, Radius: 150, OutsideDamage: 40})
	startPhase(t, zone, 1)
	joinPlayer(t, zone, "p-1", 100)
	joinPlayer(t, zone, "p-2", 100)
	locatePlayer(t, zone, "p-1", 350, 350, 1)
	report := startPhase(t, zone, 2)
	checkZoneScan(t, report.Scanned, zone.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.PhaseReport{Phase: 2, Previous: 1, Radius: 400, Players: 2, Version: 2, Revision: 8}) {
		t.Fatalf("StartPhase(2) = %+v, want the second phase at revision 8", report)
	}
	if view, ok := zone.Circle(); !ok || view != (impl.CircleView{X: 0, Y: 0, Radius: 400, Phase: 2, Version: 2, Revision: 8}) {
		t.Fatalf("Circle() = %+v/%v, want the second phase geometry", view, ok)
	}
	if got := zone.CurrentPhase(); got != 2 {
		t.Fatalf("CurrentPhase() = %d, want 2", got)
	}
	wantZoneStrings(t, "Players()", zone.Players(), []string{"p-1", "p-2"})
	if view, ok := zone.Player("p-1"); !ok || view.X != 350 || view.Y != 350 || view.Revision != 7 {
		t.Fatalf("Player(p-1) = %+v/%v, want the position kept across the phase", view, ok)
	}
	phases := zone.Phases()
	if len(phases) != 3 || !phases[0].Started || !phases[0].Ended || !phases[1].Started || phases[1].Ended {
		t.Fatalf("Phases() = %+v, want the first phase ended and the second running", phases)
	}
	if _, err := zone.StartPhase(4); !errors.Is(err, impl.ErrPhaseOrder) {
		t.Fatalf("StartPhase skipping a phase = %v, want ErrPhaseOrder", err)
	}
	if _, err := zone.StartPhase(2); !errors.Is(err, impl.ErrPhaseOrder) {
		t.Fatalf("repeated StartPhase = %v, want ErrPhaseOrder", err)
	}
	stats := zone.Stats()
	if stats.Starts != 2 || stats.Rejected != 2 || stats.Revision != 8 {
		t.Fatalf("Stats() = %+v, want two starts and two rejections", stats)
	}
	if err := zone.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedPhases(t *testing.T) {
	zone := newZone(t)
	if err := zone.DeclarePhase(impl.PhaseSpec{Index: 0, Radius: 100, OutsideDamage: 5}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DeclarePhase with index zero = %v, want ErrArgument", err)
	}
	if err := zone.DeclarePhase(impl.PhaseSpec{Index: 1, Radius: 0, OutsideDamage: 5}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DeclarePhase with zero radius = %v, want ErrArgument", err)
	}
	if err := zone.DeclarePhase(impl.PhaseSpec{Index: 1, Radius: 100, OutsideDamage: -1}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DeclarePhase with negative damage = %v, want ErrArgument", err)
	}
	declarePhase(t, zone, impl.PhaseSpec{Index: 1, Radius: 100, OutsideDamage: 10})
	if err := zone.DeclarePhase(impl.PhaseSpec{Index: 1, Radius: 200, OutsideDamage: 20}); !errors.Is(err, impl.ErrDuplicatePhase) {
		t.Fatalf("repeated DeclarePhase = %v, want ErrDuplicatePhase", err)
	}
	declarePhase(t, zone, impl.PhaseSpec{Index: 3, Radius: 50, OutsideDamage: 5})
	if err := zone.DeclarePhase(impl.PhaseSpec{Index: 2, Radius: 60, OutsideDamage: 5}); !errors.Is(err, impl.ErrPhaseOrder) {
		t.Fatalf("DeclarePhase out of order = %v, want ErrPhaseOrder", err)
	}
	if _, err := zone.StartPhase(2); !errors.Is(err, impl.ErrPhaseOrder) {
		t.Fatalf("StartPhase before the first phase = %v, want ErrPhaseOrder", err)
	}
	startPhase(t, zone, 1)
	if _, err := zone.StartPhase(1); !errors.Is(err, impl.ErrPhaseOrder) {
		t.Fatalf("repeated StartPhase = %v, want ErrPhaseOrder", err)
	}
	if _, err := zone.StartPhase(3); !errors.Is(err, impl.ErrPhaseOrder) {
		t.Fatalf("StartPhase skipping a phase = %v, want ErrPhaseOrder", err)
	}
	if _, err := zone.StartPhase(2); !errors.Is(err, impl.ErrUnknownPhase) {
		t.Fatalf("StartPhase of an undeclared phase = %v, want ErrUnknownPhase", err)
	}
	if _, err := zone.SetCircle(0, 0, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SetCircle with zero radius = %v, want ErrArgument", err)
	}
	stats := zone.Stats()
	if stats.Declares != 2 || stats.Starts != 1 || stats.Rejected != 10 || stats.PhaseCount != 2 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want ten rejections over two phases", stats)
	}
	if got := zone.CurrentPhase(); got != 1 {
		t.Fatalf("CurrentPhase() = %d, want 1", got)
	}
	if err := zone.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedPlayersAndLocates(t *testing.T) {
	zone := newZone(t)
	declarePhase(t, zone, impl.PhaseSpec{Index: 1, Radius: 800, OutsideDamage: 10})
	startPhase(t, zone, 1)
	if _, err := zone.JoinPlayer("", 100); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("JoinPlayer with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := zone.JoinPlayer("p-1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("JoinPlayer with zero hit points = %v, want ErrArgument", err)
	}
	joinPlayer(t, zone, "p-1", 100)
	if _, err := zone.JoinPlayer("p-1", 100); !errors.Is(err, impl.ErrDuplicatePlayer) {
		t.Fatalf("repeated JoinPlayer = %v, want ErrDuplicatePlayer", err)
	}
	if _, err := zone.Locate("", 0, 0, 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Locate with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := zone.Locate("ghost", 0, 0, 1); !errors.Is(err, impl.ErrUnknownPlayer) {
		t.Fatalf("Locate for an unknown player = %v, want ErrUnknownPlayer", err)
	}
	if _, err := zone.Locate("p-1", 0, 0, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Locate with phase zero = %v, want ErrArgument", err)
	}
	stats := zone.Stats()
	if stats.Joins != 1 || stats.Locates != 0 || stats.Rejected != 6 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want one join and seven rejections", stats)
	}
	if err := zone.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectDamageBeforePhase(t *testing.T) {
	zone := newZone(t)
	joinPlayer(t, zone, "p-1", 100)
	if _, err := zone.Damage("p-1", 1); !errors.Is(err, impl.ErrNoPhase) {
		t.Fatalf("Damage before any phase = %v, want ErrNoPhase", err)
	}
	if _, err := zone.Inside("p-1"); !errors.Is(err, impl.ErrNoPhase) {
		t.Fatalf("Inside before any phase = %v, want ErrNoPhase", err)
	}
	declarePhase(t, zone, impl.PhaseSpec{Index: 1, Radius: 800, OutsideDamage: 10})
	joinPlayer(t, zone, "p-2", 100)
	if _, err := zone.Damage("p-2", 1); !errors.Is(err, impl.ErrNoPhase) {
		t.Fatalf("Damage before the phase started = %v, want ErrNoPhase", err)
	}
	startPhase(t, zone, 1)
	if _, err := zone.Damage("p-2", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Damage with phase zero = %v, want ErrArgument", err)
	}
	report := damagePlayer(t, zone, "p-2", 1)
	if report.Amount != 0 || !report.Inside || report.HP != 100 || report.Revision != 5 {
		t.Fatalf("Damage(p-2, 1) = %+v, want no damage for a player inside the circle", report)
	}
	if ok, err := zone.Inside("p-2"); err != nil || !ok {
		t.Fatalf("Inside(p-2) = %v/%v, want inside", ok, err)
	}
	stats := zone.Stats()
	if stats.Damages != 1 || stats.Rejected != 4 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want one accepted settlement and four rejections", stats)
	}
	if err := zone.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPhaseAndPlayerQuotas(t *testing.T) {
	cfg := impl.Config{MaxPhases: 2, MaxPlayers: 3, MaxScan: 16}
	zone := impl.NewBattleRoyaleZone(cfg)
	declarePhase(t, zone, impl.PhaseSpec{Index: 1, Radius: 800, OutsideDamage: 10})
	declarePhase(t, zone, impl.PhaseSpec{Index: 2, Radius: 400, OutsideDamage: 20})
	if err := zone.DeclarePhase(impl.PhaseSpec{Index: 3, Radius: 150, OutsideDamage: 40}); !errors.Is(err, impl.ErrPhaseLimit) {
		t.Fatalf("DeclarePhase past the phase capacity = %v, want ErrPhaseLimit", err)
	}
	joinPlayer(t, zone, "p-0", 100)
	joinPlayer(t, zone, "p-1", 100)
	joinPlayer(t, zone, "p-2", 100)
	if _, err := zone.JoinPlayer("p-3", 100); !errors.Is(err, impl.ErrPlayerLimit) {
		t.Fatalf("JoinPlayer past the player capacity = %v, want ErrPlayerLimit", err)
	}
	stats := zone.Stats()
	if stats.Declares != 2 || stats.Joins != 3 || stats.Rejected != 2 || stats.PhaseCount != 2 || stats.PlayerCount != 3 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want two phases, three players and two rejections", stats)
	}
	if err := zone.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDamageScanBudget(t *testing.T) {
	zone := newZone(t)
	declarePhase(t, zone, impl.PhaseSpec{Index: 1, Radius: 800, OutsideDamage: 10})
	startPhase(t, zone, 1)
	joinPlayer(t, zone, "p-1", 100)
	joinPlayer(t, zone, "p-2", 100)
	locatePlayer(t, zone, "p-2", 900, 0, 1)
	report := damagePlayer(t, zone, "p-2", 1)
	if got := zone.LastDamage(); got != report {
		t.Fatalf("LastDamage() = %+v, want %+v", got, report)
	}
	if got := zone.Stats().Scanned; got != report.Scanned {
		t.Fatalf("Stats().Scanned = %d, want the last settlement's %d", got, report.Scanned)
	}
	if got := zone.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	if err := zone.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	zone := newZone(t)
	declarePhase(t, zone, impl.PhaseSpec{Index: 1, Radius: 800, OutsideDamage: 10})
	declarePhase(t, zone, impl.PhaseSpec{Index: 2, Radius: 400, OutsideDamage: 20})
	startPhase(t, zone, 1)
	joinPlayer(t, zone, "p-1", 100)
	joinPlayer(t, zone, "p-2", 50)
	locatePlayer(t, zone, "p-1", 350, 350, 1)
	locatePlayer(t, zone, "p-2", 900, 0, 1)
	damagePlayer(t, zone, "p-2", 1)
	data, err := zone.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewBattleRoyaleZone(impl.Config{MaxPhases: 8, MaxPlayers: 8, MaxScan: 32})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testZoneConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.CurrentPhase(); got != 1 {
		t.Fatalf("CurrentPhase() after restore = %d, want 1", got)
	}
	if got := fresh.Generation(); got != 1 {
		t.Fatalf("Generation() after restore = %d, want 1", got)
	}
	if view, ok := fresh.Circle(); !ok || view != (impl.CircleView{X: 0, Y: 0, Radius: 800, Phase: 1, Version: 1, Revision: 3}) {
		t.Fatalf("Circle() after restore = %+v/%v, want the first phase geometry", view, ok)
	}
	if got := fresh.PhaseCount(); got != 2 {
		t.Fatalf("PhaseCount() after restore = %d, want 2", got)
	}
	wantZoneStrings(t, "Players() after restore", fresh.Players(), []string{"p-1", "p-2"})
	if view, ok := fresh.Player("p-2"); !ok || view != (impl.PlayerView{Player: "p-2", X: 900, Y: 0, HP: 40, Damage: 10, Revision: 8}) {
		t.Fatalf("Player(p-2) after restore = %+v/%v, want the settled damage", view, ok)
	}
	if ok, err := fresh.Inside("p-1"); err != nil || !ok {
		t.Fatalf("Inside(p-1) after restore = %v/%v, want inside", ok, err)
	}
	if ok, err := fresh.Inside("p-2"); err != nil || ok {
		t.Fatalf("Inside(p-2) after restore = %v/%v, want outside", ok, err)
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Damages != 1 || stats.Locates != 2 || stats.Revision != 8 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	startPhase(t, fresh, 2)
	setCircle(t, fresh, 0, 0, 400)
	out := locatePlayer(t, fresh, "p-1", 350, 350, 2)
	if out.Inside || out.Version != 3 || out.Revision != 11 {
		t.Fatalf("Locate(p-1, 350, 350, 2) = %+v, want outside the shrunk circle at revision 11", out)
	}
	last := damagePlayer(t, fresh, "p-1", 2)
	if last.Amount != 20 || last.HP != 80 || last.Revision != 12 {
		t.Fatalf("Damage(p-1, 2) = %+v, want twenty damage at revision 12", last)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-zone-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.CurrentPhase(); got != 2 {
			t.Fatalf("CurrentPhase() after rejected payload %d = %d, want 2", i, got)
		}
		if view, ok := fresh.Player("p-1"); !ok || view.HP != 80 {
			t.Fatalf("Player(p-1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := fresh.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelLocatesOnDistinctPlayers(t *testing.T) {
	zone := newZone(t)
	declarePhase(t, zone, impl.PhaseSpec{Index: 1, Radius: 800, OutsideDamage: 10})
	startPhase(t, zone, 1)
	for i := 0; i < 4; i++ {
		joinPlayer(t, zone, fmt.Sprintf("p-%d", i), 100)
	}
	points := [][2]int64{{100, 100}, {900, 0}, {-100, 100}, {0, -900}}
	var wg sync.WaitGroup
	failures := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			point := points[index]
			if _, err := zone.Locate(fmt.Sprintf("p-%d", index), point[0], point[1], 1); err != nil {
				failures <- err
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Locate: %v", err)
	}
	for i := 0; i < 4; i++ {
		point := points[i]
		view, ok := zone.Player(fmt.Sprintf("p-%d", i))
		if !ok || view.X != point[0] || view.Y != point[1] {
			t.Fatalf("Player(p-%d) = %+v/%v, want the reported position", i, view, ok)
		}
	}
	stats := zone.Stats()
	if stats.Locates != 4 || stats.Rejected != 0 || stats.Revision != 10 {
		t.Fatalf("Stats() = %+v, want four parallel position reports", stats)
	}
	if err := zone.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
