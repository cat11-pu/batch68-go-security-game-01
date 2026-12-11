package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-tournament-bracket"
)

func testBracketConfig() impl.Config {
	return impl.Config{
		MaxPlayers: 8,
		MaxRounds:  4,
		MaxScan:    16,
	}
}

func newBracket(t *testing.T) *impl.TournamentBracket {
	t.Helper()
	return impl.NewTournamentBracket(testBracketConfig())
}

func seedPlayers(t *testing.T, bracket *impl.TournamentBracket, players ...string) impl.SeedReport {
	t.Helper()
	report, err := bracket.Seed(players...)
	if err != nil {
		t.Fatalf("Seed(%v): %v", players, err)
	}
	checkBracketScan(t, report.Scanned, bracket.Config().MaxScan)
	return report
}

func advanceRound(t *testing.T, bracket *impl.TournamentBracket, round string) impl.RoundReport {
	t.Helper()
	report, err := bracket.Advance(round)
	if err != nil {
		t.Fatalf("Advance(%s): %v", round, err)
	}
	checkBracketScan(t, report.Scanned, bracket.Config().MaxScan)
	return report
}

func withdrawPlayer(t *testing.T, bracket *impl.TournamentBracket, player string) impl.WithdrawReport {
	t.Helper()
	report, err := bracket.Withdraw(player)
	if err != nil {
		t.Fatalf("Withdraw(%s): %v", player, err)
	}
	checkBracketScan(t, report.Scanned, bracket.Config().MaxScan)
	return report
}

func checkBracketScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d slots, want between 1 and %d", scanned, max)
	}
}

func wantBracketStrings(t *testing.T, what string, got, want []string) {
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

func wantSlots(t *testing.T, what string, got, want []impl.SlotView) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %+v, want %+v", what, got, want)
	}
}

func TestNewBracketReportsEmptyState(t *testing.T) {
	bracket := impl.NewTournamentBracket(testBracketConfig())
	if got := bracket.Config(); got != testBracketConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testBracketConfig())
	}
	if got := bracket.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := bracket.Epoch(); got != 0 {
		t.Fatalf("Epoch() = %d, want 0", got)
	}
	if bracket.Seeded() {
		t.Fatalf("Seeded() = true, want false")
	}
	if got := bracket.PlayerCount(); got != 0 {
		t.Fatalf("PlayerCount() = %d, want 0", got)
	}
	wantBracketStrings(t, "Players()", bracket.Players(), nil)
	wantBracketStrings(t, "Rounds()", bracket.Rounds(), nil)
	if got := bracket.RoundCount(); got != 0 {
		t.Fatalf("RoundCount() = %d, want 0", got)
	}
	if got := bracket.CurrentRound(); got != "" {
		t.Fatalf("CurrentRound() = %q, want an empty round", got)
	}
	wantSlots(t, "Slots(r1)", bracket.Slots("r1"), nil)
	if view, ok := bracket.Player("a1"); ok || view.Player != "" {
		t.Fatalf("Player(a1) = %+v/%v, want no player", view, ok)
	}
	if view, ok := bracket.SlotOf("a1"); ok || view.Player != "" {
		t.Fatalf("SlotOf(a1) = %+v/%v, want no slot", view, ok)
	}
	if view, ok := bracket.MatchAt("r1", 1); ok || view.Player != "" {
		t.Fatalf("MatchAt(r1, 1) = %+v/%v, want no match", view, ok)
	}
	if got, ok := bracket.Champion(); ok || got != "" {
		t.Fatalf("Champion() = %q/%v, want no champion", got, ok)
	}
	if view, ok := bracket.OpenRound(); ok || view.Round != "" {
		t.Fatalf("OpenRound() = %+v/%v, want no round", view, ok)
	}
	if got := bracket.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := bracket.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := bracket.LastSeed(); got != (impl.SeedReport{}) {
		t.Fatalf("LastSeed() = %+v, want zero", got)
	}
	if got := bracket.LastAdvance(); got != (impl.RoundReport{}) {
		t.Fatalf("LastAdvance() = %+v, want zero", got)
	}
	if got := bracket.LastWithdraw(); got != (impl.WithdrawReport{}) {
		t.Fatalf("LastWithdraw() = %+v, want zero", got)
	}
	if got := bracket.LastCompact(); got != (impl.CompactReport{}) {
		t.Fatalf("LastCompact() = %+v, want zero", got)
	}
	if _, err := bracket.Advance("r1"); !errors.Is(err, impl.ErrNotSeeded) {
		t.Fatalf("Advance on an unseeded bracket = %v, want ErrNotSeeded", err)
	}
	if err := bracket.Validate(); err != nil {
		t.Fatalf("Validate() on an empty bracket: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	bracket := newBracket(t)
	seedPlayers(t, bracket, "a1", "a2", "a3", "a4")
	tight := testBracketConfig()
	tight.MaxPlayers = 3
	if err := bracket.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the seeded player count = %v, want ErrConfig", err)
	}
	if err := bracket.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	if err := bracket.Configure(impl.Config{MaxPlayers: 8, MaxRounds: 4, MaxScan: -1}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative scan budget = %v, want ErrConfig", err)
	}
	if got := bracket.Config(); got != testBracketConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	wide := impl.Config{MaxPlayers: 10, MaxRounds: 4, MaxScan: 24}
	if err := bracket.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := bracket.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	second := impl.NewTournamentBracket(wide)
	seedPlayers(t, second, "b1", "b2", "b3", "b4", "b5", "b6")
	stats := bracket.Stats()
	if stats.Seeded != 1 || stats.Rejected != 3 || stats.Players != 4 || stats.Revision != 1 {
		t.Fatalf("Stats() = %+v, want one seeding and three rejections", stats)
	}
	if got := second.PlayerCount(); got != 6 {
		t.Fatalf("PlayerCount() on the wider bracket = %d, want 6", got)
	}
	if got := bracket.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	if err := bracket.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSeedBuildsRoundsAndSlots(t *testing.T) {
	bracket := newBracket(t)
	report := seedPlayers(t, bracket, "a1", "a2", "a3", "a4")
	if report != (impl.SeedReport{Players: 4, Rounds: 2, Byes: 0, Scanned: 4, Revision: 1}) {
		t.Fatalf("Seed = %+v, want four players over two rounds at revision 1", report)
	}
	if got := bracket.LastSeed(); got != report {
		t.Fatalf("LastSeed() = %+v, want %+v", got, report)
	}
	if !bracket.Seeded() {
		t.Fatalf("Seeded() = false, want true")
	}
	if got := bracket.PlayerCount(); got != 4 {
		t.Fatalf("PlayerCount() = %d, want 4", got)
	}
	if got := bracket.RoundCount(); got != 2 {
		t.Fatalf("RoundCount() = %d, want 2", got)
	}
	if got := bracket.CurrentRound(); got != "r1" {
		t.Fatalf("CurrentRound() = %q, want r1", got)
	}
	wantBracketStrings(t, "Players()", bracket.Players(), []string{"a1", "a2", "a3", "a4"})
	wantBracketStrings(t, "Rounds()", bracket.Rounds(), []string{"r1", "r2"})
	if view, ok := bracket.Player("a1"); !ok || view != (impl.PlayerView{Player: "a1", Seed: 1, Revision: 1}) {
		t.Fatalf("Player(a1) = %+v/%v, want the first seed", view, ok)
	}
	wantSlots(t, "Slots(r1)", bracket.Slots("r1"), []impl.SlotView{
		{Round: "r1", Slot: 1, Player: "a1", Opponent: "a2"},
		{Round: "r1", Slot: 2, Player: "a3", Opponent: "a4"},
	})
	wantSlots(t, "Slots(r2)", bracket.Slots("r2"), []impl.SlotView{
		{Round: "r2", Slot: 1},
	})
	if view, ok := bracket.SlotOf("a3"); !ok || view != (impl.SlotView{Round: "r1", Slot: 2, Player: "a3", Opponent: "a4"}) {
		t.Fatalf("SlotOf(a3) = %+v/%v, want the second slot", view, ok)
	}
	if view, ok := bracket.MatchAt("r1", 2); !ok || view.Player != "a3" || view.Opponent != "a4" {
		t.Fatalf("MatchAt(r1, 2) = %+v/%v, want the second slot", view, ok)
	}
	if view, ok := bracket.MatchAt("r1", 3); ok || view.Player != "" {
		t.Fatalf("MatchAt(r1, 3) = %+v/%v, want no slot", view, ok)
	}
	if _, err := bracket.Seed("b1", "b2"); !errors.Is(err, impl.ErrAlreadySeeded) {
		t.Fatalf("repeated Seed = %v, want ErrAlreadySeeded", err)
	}
	stats := bracket.Stats()
	if stats.Seeded != 1 || stats.Players != 4 || stats.Rounds != 2 || stats.Matches != 3 || stats.Rejected != 1 || stats.Revision != 1 {
		t.Fatalf("Stats() = %+v, want one seeding over three slots", stats)
	}
	if got := bracket.Summary(); got != (impl.Summary{Players: 4, Rounds: 2, Round: "r1", Matches: 3, Byes: 0, Revision: 1}) {
		t.Fatalf("Summary() = %+v, want four players over three slots", got)
	}
	if err := bracket.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAdvanceFillsNextRoundAndChampion(t *testing.T) {
	bracket := newBracket(t)
	seedPlayers(t, bracket, "a1", "a2", "a3", "a4")
	first := advanceRound(t, bracket, "r1")
	if first != (impl.RoundReport{Round: "r1", Next: "r2", Advanced: 2, Committed: true, Scanned: 2, Revision: 2}) {
		t.Fatalf("Advance(r1) = %+v, want two winners at revision 2", first)
	}
	if got := bracket.LastAdvance(); got != first {
		t.Fatalf("LastAdvance() = %+v, want %+v", got, first)
	}
	if view, ok := bracket.Player("a2"); !ok || !view.Eliminated {
		t.Fatalf("Player(a2) = %+v/%v, want it eliminated", view, ok)
	}
	if view, ok := bracket.Player("a4"); !ok || !view.Eliminated {
		t.Fatalf("Player(a4) = %+v/%v, want it eliminated", view, ok)
	}
	wantSlots(t, "Slots(r2)", bracket.Slots("r2"), []impl.SlotView{
		{Round: "r2", Slot: 1, Player: "a1", Opponent: "a3"},
	})
	if view, ok := bracket.SlotOf("a1"); !ok || view != (impl.SlotView{Round: "r2", Slot: 1, Player: "a1", Opponent: "a3"}) {
		t.Fatalf("SlotOf(a1) = %+v/%v, want the final slot", view, ok)
	}
	if _, err := bracket.Advance("r1"); !errors.Is(err, impl.ErrRoundClosed) {
		t.Fatalf("Advance of the closed round = %v, want ErrRoundClosed", err)
	}
	if _, err := bracket.Advance("r3"); !errors.Is(err, impl.ErrRoundMismatch) {
		t.Fatalf("Advance of an unknown round = %v, want ErrRoundMismatch", err)
	}
	final := advanceRound(t, bracket, "r2")
	if final != (impl.RoundReport{Round: "r2", Advanced: 1, Champion: "a1", Committed: true, Scanned: 1, Revision: 3}) {
		t.Fatalf("Advance(r2) = %+v, want the champion at revision 3", final)
	}
	if got, ok := bracket.Champion(); !ok || got != "a1" {
		t.Fatalf("Champion() = %q/%v, want a1", got, ok)
	}
	if view, ok := bracket.Player("a3"); !ok || !view.Eliminated {
		t.Fatalf("Player(a3) = %+v/%v, want the runner-up eliminated", view, ok)
	}
	if view, ok := bracket.Player("a1"); !ok || view.Eliminated {
		t.Fatalf("Player(a1) = %+v/%v, want the champion still active", view, ok)
	}
	if _, err := bracket.Advance("r2"); !errors.Is(err, impl.ErrTournamentOver) {
		t.Fatalf("Advance after the final = %v, want ErrTournamentOver", err)
	}
	stats := bracket.Stats()
	if stats.Advances != 2 || stats.Rejected != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want two advances and three rejections", stats)
	}
	if got := bracket.Summary(); got != (impl.Summary{Players: 4, Rounds: 2, Round: "r2", Matches: 3, Byes: 0, Champion: "a1", Revision: 3}) {
		t.Fatalf("Summary() = %+v, want the champion", got)
	}
	if err := bracket.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSeedWithByeAdvancesDirectly(t *testing.T) {
	bracket := newBracket(t)
	report := seedPlayers(t, bracket, "a1", "a2", "a3")
	if report != (impl.SeedReport{Players: 3, Rounds: 2, Byes: 1, Scanned: 3, Revision: 1}) {
		t.Fatalf("Seed with a bye = %+v, want one bye at revision 1", report)
	}
	wantSlots(t, "Slots(r1)", bracket.Slots("r1"), []impl.SlotView{
		{Round: "r1", Slot: 1, Player: "a1", Opponent: "a2"},
		{Round: "r1", Slot: 2, Player: "a3", Winner: "a3", Bye: true, Played: true},
	})
	first := advanceRound(t, bracket, "r1")
	if first != (impl.RoundReport{Round: "r1", Next: "r2", Advanced: 2, Committed: true, Scanned: 2, Revision: 2}) {
		t.Fatalf("Advance(r1) = %+v, want the bye carried into the final", first)
	}
	wantSlots(t, "Slots(r2)", bracket.Slots("r2"), []impl.SlotView{
		{Round: "r2", Slot: 1, Player: "a1", Opponent: "a3"},
	})
	final := advanceRound(t, bracket, "r2")
	if final.Champion != "a1" || final.Advanced != 1 || final.Revision != 3 {
		t.Fatalf("Advance(r2) = %+v, want a1 as the champion", final)
	}
	stats := bracket.Stats()
	if stats.Advances != 2 || stats.Players != 3 || stats.Rounds != 2 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want the three-player bracket advanced twice", stats)
	}
	if err := bracket.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTwoPhaseRoundCommitsAndAborts(t *testing.T) {
	bracket := newBracket(t)
	seedPlayers(t, bracket, "a1", "a2", "a3", "a4")
	view, err := bracket.BeginRound("r1")
	if err != nil {
		t.Fatalf("BeginRound(r1): %v", err)
	}
	checkBracketScan(t, view.Scanned, bracket.Config().MaxScan)
	if view != (impl.RoundView{Round: "r1", Index: 1, Matches: 2, Pending: 2, Epoch: 1, Scanned: 2, Revision: 2}) {
		t.Fatalf("BeginRound(r1) = %+v, want the captured round at revision 2", view)
	}
	if got, ok := bracket.OpenRound(); !ok || got != view {
		t.Fatalf("OpenRound() = %+v/%v, want the open round", got, ok)
	}
	committed, err := bracket.CommitRound("r1")
	if err != nil {
		t.Fatalf("CommitRound(r1): %v", err)
	}
	checkBracketScan(t, committed.Scanned, bracket.Config().MaxScan)
	committed.Scanned = 0
	if committed != (impl.RoundReport{Round: "r1", Next: "r2", Advanced: 2, Committed: true, Revision: 3}) {
		t.Fatalf("CommitRound(r1) = %+v, want the round advanced at revision 3", committed)
	}
	if got, ok := bracket.OpenRound(); ok || got.Round != "" {
		t.Fatalf("OpenRound() after commit = %+v/%v, want no round", got, ok)
	}
	if got := bracket.CurrentRound(); got != "r2" {
		t.Fatalf("CurrentRound() = %q, want r2", got)
	}
	second, err := bracket.BeginRound("r2")
	if err != nil {
		t.Fatalf("BeginRound(r2): %v", err)
	}
	if second != (impl.RoundView{Round: "r2", Index: 2, Matches: 1, Pending: 1, Epoch: 2, Scanned: 1, Revision: 4}) {
		t.Fatalf("BeginRound(r2) = %+v, want the final at revision 4", second)
	}
	aborted, err := bracket.AbortRound("r2")
	if err != nil {
		t.Fatalf("AbortRound(r2): %v", err)
	}
	checkBracketScan(t, aborted.Scanned, bracket.Config().MaxScan)
	aborted.Scanned = 0
	if aborted != (impl.RoundReport{Round: "r2", Aborted: true, Revision: 5}) {
		t.Fatalf("AbortRound(r2) = %+v, want the round aborted at revision 5", aborted)
	}
	if got := bracket.CurrentRound(); got != "r2" {
		t.Fatalf("CurrentRound() after the abort = %q, want r2", got)
	}
	final := advanceRound(t, bracket, "r2")
	if final.Champion != "a1" || final.Revision != 6 {
		t.Fatalf("Advance(r2) = %+v, want the champion at revision 6", final)
	}
	stats := bracket.Stats()
	if stats.Begins != 2 || stats.Commits != 1 || stats.Aborts != 1 || stats.Advances != 1 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want one committed and one aborted round", stats)
	}
	if err := bracket.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReorderAndWithdrawWalkover(t *testing.T) {
	bracket := newBracket(t)
	seedPlayers(t, bracket, "a1", "a2", "a3", "a4")
	report, err := bracket.Reorder("r1", "a3", "a4", "a1", "a2")
	if err != nil {
		t.Fatalf("Reorder(r1): %v", err)
	}
	checkBracketScan(t, report.Scanned, bracket.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.ReorderReport{Round: "r1", Matches: 2, Revision: 2}) {
		t.Fatalf("Reorder(r1) = %+v, want the round rebuilt at revision 2", report)
	}
	wantSlots(t, "Slots(r1) after the reorder", bracket.Slots("r1"), []impl.SlotView{
		{Round: "r1", Slot: 1, Player: "a3", Opponent: "a4"},
		{Round: "r1", Slot: 2, Player: "a1", Opponent: "a2"},
	})
	withdraw := withdrawPlayer(t, bracket, "a1")
	withdraw.Scanned = 0
	if withdraw != (impl.WithdrawReport{Player: "a1", Round: "r1", Walkover: 1, Revision: 3}) {
		t.Fatalf("Withdraw(a1) = %+v, want the walkover at revision 3", withdraw)
	}
	lastWithdraw := bracket.LastWithdraw()
	lastWithdraw.Scanned = 0
	if lastWithdraw != withdraw {
		t.Fatalf("LastWithdraw() = %+v, want %+v", lastWithdraw, withdraw)
	}
	wantSlots(t, "Slots(r1) after the withdrawal", bracket.Slots("r1"), []impl.SlotView{
		{Round: "r1", Slot: 1, Player: "a3", Opponent: "a4"},
		{Round: "r1", Slot: 2, Player: "a1", Opponent: "a2", Winner: "a2", Walkover: true, Played: true},
	})
	if view, ok := bracket.Player("a1"); !ok || !view.Withdrawn {
		t.Fatalf("Player(a1) = %+v/%v, want it withdrawn", view, ok)
	}
	if view, ok := bracket.SlotOf("a1"); ok || view.Player != "" {
		t.Fatalf("SlotOf(a1) = %+v/%v, want no slot for a withdrawn player", view, ok)
	}
	if _, err := bracket.Withdraw("a1"); !errors.Is(err, impl.ErrDuplicateWithdraw) {
		t.Fatalf("repeated Withdraw = %v, want ErrDuplicateWithdraw", err)
	}
	if _, err := bracket.Withdraw("a2"); !errors.Is(err, impl.ErrAlreadyAdvanced) {
		t.Fatalf("Withdraw of a decided match winner = %v, want ErrAlreadyAdvanced", err)
	}
	stats := bracket.Stats()
	if stats.Reorders != 1 || stats.Withdraws != 1 || stats.Rejected != 2 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want one reorder and one withdrawal", stats)
	}
	if err := bracket.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSeedAndRound(t *testing.T) {
	bracket := newBracket(t)
	if _, err := bracket.Advance("r1"); !errors.Is(err, impl.ErrNotSeeded) {
		t.Fatalf("Advance on an unseeded bracket = %v, want ErrNotSeeded", err)
	}
	if _, err := bracket.BeginRound("r1"); !errors.Is(err, impl.ErrNotSeeded) {
		t.Fatalf("BeginRound on an unseeded bracket = %v, want ErrNotSeeded", err)
	}
	if _, err := bracket.Withdraw("a1"); !errors.Is(err, impl.ErrNotSeeded) {
		t.Fatalf("Withdraw on an unseeded bracket = %v, want ErrNotSeeded", err)
	}
	if _, err := bracket.Reorder("r1", "a1", "a2"); !errors.Is(err, impl.ErrNotSeeded) {
		t.Fatalf("Reorder on an unseeded bracket = %v, want ErrNotSeeded", err)
	}
	if _, err := bracket.Compact(); !errors.Is(err, impl.ErrNotSeeded) {
		t.Fatalf("Compact on an unseeded bracket = %v, want ErrNotSeeded", err)
	}
	if _, err := bracket.Seed("a1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Seed with a single player = %v, want ErrArgument", err)
	}
	if _, err := bracket.Seed("a1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Seed with an empty player = %v, want ErrArgument", err)
	}
	if _, err := bracket.Seed("a1", "a1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Seed with a repeated player = %v, want ErrArgument", err)
	}
	if _, err := bracket.Seed("a1", "a2", "a3", "a4", "a5", "a6", "a7", "a8", "a9"); !errors.Is(err, impl.ErrPlayerLimit) {
		t.Fatalf("Seed past the player cap = %v, want ErrPlayerLimit", err)
	}
	seedPlayers(t, bracket, "a1", "a2", "a3", "a4")
	if _, err := bracket.Seed("b1", "b2"); !errors.Is(err, impl.ErrAlreadySeeded) {
		t.Fatalf("repeated Seed = %v, want ErrAlreadySeeded", err)
	}
	if _, err := bracket.Advance(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Advance with an empty round = %v, want ErrArgument", err)
	}
	if _, err := bracket.Advance("r9"); !errors.Is(err, impl.ErrRoundMismatch) {
		t.Fatalf("Advance of an unknown round = %v, want ErrRoundMismatch", err)
	}
	if _, err := bracket.Advance("r2"); !errors.Is(err, impl.ErrRoundMismatch) {
		t.Fatalf("Advance of a future round = %v, want ErrRoundMismatch", err)
	}
	stats := bracket.Stats()
	if stats.Seeded != 1 || stats.Rejected != 13 || stats.Players != 4 || stats.Revision != 1 {
		t.Fatalf("Stats() = %+v, want one seeding and thirteen rejections", stats)
	}
	if err := bracket.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedWithdrawAndReorder(t *testing.T) {
	bracket := newBracket(t)
	seedPlayers(t, bracket, "a1", "a2", "a3", "a4")
	if _, err := bracket.Withdraw(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Withdraw with an empty player = %v, want ErrArgument", err)
	}
	if _, err := bracket.Withdraw("ghost"); !errors.Is(err, impl.ErrUnknownPlayer) {
		t.Fatalf("Withdraw of an unknown player = %v, want ErrUnknownPlayer", err)
	}
	if _, err := bracket.Reorder("r1", "a1", "a2"); !errors.Is(err, impl.ErrRoundShape) {
		t.Fatalf("Reorder with a partial order = %v, want ErrRoundShape", err)
	}
	if _, err := bracket.Reorder("r1", "a1", "a2", "a2", "a3"); !errors.Is(err, impl.ErrRoundShape) {
		t.Fatalf("Reorder with a repeated player = %v, want ErrRoundShape", err)
	}
	if _, err := bracket.Reorder("r2", "a1", "a2", "a3", "a4"); !errors.Is(err, impl.ErrRoundMismatch) {
		t.Fatalf("Reorder of a future round = %v, want ErrRoundMismatch", err)
	}
	if _, err := bracket.Reorder("", "a1", "a2", "a3", "a4"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Reorder with an empty round = %v, want ErrArgument", err)
	}
	withdrawPlayer(t, bracket, "a1")
	if _, err := bracket.Withdraw("a2"); !errors.Is(err, impl.ErrAlreadyAdvanced) {
		t.Fatalf("Withdraw of a decided match winner = %v, want ErrAlreadyAdvanced", err)
	}
	if _, err := bracket.Withdraw("a1"); !errors.Is(err, impl.ErrDuplicateWithdraw) {
		t.Fatalf("repeated Withdraw = %v, want ErrDuplicateWithdraw", err)
	}
	stats := bracket.Stats()
	if stats.Withdraws != 1 || stats.Rejected != 8 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want one withdrawal and eight rejections", stats)
	}
	if err := bracket.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectedWritesKeepBracket(t *testing.T) {
	bracket := newBracket(t)
	seedPlayers(t, bracket, "a1", "a2", "a3", "a4")
	if _, err := bracket.Advance("r2"); !errors.Is(err, impl.ErrRoundMismatch) {
		t.Fatalf("Advance of a future round = %v, want ErrRoundMismatch", err)
	}
	if _, err := bracket.Withdraw("ghost"); !errors.Is(err, impl.ErrUnknownPlayer) {
		t.Fatalf("Withdraw of an unknown player = %v, want ErrUnknownPlayer", err)
	}
	if _, err := bracket.Reorder("r1", "a1", "a2"); !errors.Is(err, impl.ErrRoundShape) {
		t.Fatalf("Reorder with a partial order = %v, want ErrRoundShape", err)
	}
	if _, err := bracket.Seed("b1", "b2"); !errors.Is(err, impl.ErrAlreadySeeded) {
		t.Fatalf("repeated Seed = %v, want ErrAlreadySeeded", err)
	}
	wantSlots(t, "Slots(r1)", bracket.Slots("r1"), []impl.SlotView{
		{Round: "r1", Slot: 1, Player: "a1", Opponent: "a2"},
		{Round: "r1", Slot: 2, Player: "a3", Opponent: "a4"},
	})
	if got := bracket.CurrentRound(); got != "r1" {
		t.Fatalf("CurrentRound() = %q, want rejected writes to leave it at r1", got)
	}
	if got := bracket.Epoch(); got != 1 {
		t.Fatalf("Epoch() = %d, want rejected writes to leave it at 1", got)
	}
	stats := bracket.Stats()
	if stats.Rejected != 4 || stats.Advances != 0 || stats.Withdraws != 0 || stats.Revision != 1 {
		t.Fatalf("Stats() = %+v, want four rejections over the intact bracket", stats)
	}
	if err := bracket.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPlayerQuotaAndSeedScan(t *testing.T) {
	cfg := impl.Config{MaxPlayers: 4, MaxRounds: 4, MaxScan: 8}
	bracket := impl.NewTournamentBracket(cfg)
	report := seedPlayers(t, bracket, "a1", "a2", "a3", "a4")
	if report.Players != 4 || report.Scanned != 4 {
		t.Fatalf("Seed = %+v, want four players inspected", report)
	}
	other := impl.NewTournamentBracket(cfg)
	if _, err := other.Seed("b1", "b2", "b3", "b4", "b5"); !errors.Is(err, impl.ErrPlayerLimit) {
		t.Fatalf("Seed past the player cap = %v, want ErrPlayerLimit", err)
	}
	stats := bracket.Stats()
	if stats.Seeded != 1 || stats.Players != 4 || stats.Rounds != 2 || stats.Rejected != 0 || stats.Revision != 1 {
		t.Fatalf("Stats() = %+v, want one seeding at the player cap", stats)
	}
	if err := bracket.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCompactAndRoundScanBudget(t *testing.T) {
	bracket := newBracket(t)
	report := seedPlayers(t, bracket, "a1", "a2", "a3", "a4", "a5")
	if report != (impl.SeedReport{Players: 5, Rounds: 3, Byes: 1, Scanned: 5, Revision: 1}) {
		t.Fatalf("Seed = %+v, want five players over three rounds at revision 1", report)
	}
	compacted, err := bracket.Compact()
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	checkBracketScan(t, compacted.Scanned, bracket.Config().MaxScan)
	compacted.Scanned = 0
	if compacted != (impl.CompactReport{Round: "r1", Before: 4, After: 3, Dropped: 1, Revision: 2}) {
		t.Fatalf("Compact() = %+v, want the empty slot dropped at revision 2", compacted)
	}
	if got := bracket.LastCompact(); got != (impl.CompactReport{Round: "r1", Before: 4, After: 3, Dropped: 1, Scanned: 4, Revision: 2}) {
		t.Fatalf("LastCompact() = %+v, want the accepted compaction", got)
	}
	first := advanceRound(t, bracket, "r1")
	if first.Advanced != 3 || first.Byes != 1 || first.Scanned != 3 || first.Revision != 3 {
		t.Fatalf("Advance(r1) = %+v, want three winners and one bye at revision 3", first)
	}
	second := advanceRound(t, bracket, "r2")
	if second.Advanced != 2 || second.Byes != 0 || second.Revision != 4 {
		t.Fatalf("Advance(r2) = %+v, want two winners at revision 4", second)
	}
	final := advanceRound(t, bracket, "r3")
	if final.Champion != "a1" || final.Revision != 5 {
		t.Fatalf("Advance(r3) = %+v, want a1 as the champion at revision 5", final)
	}
	stats := bracket.Stats()
	if stats.Compacts != 1 || stats.Advances != 3 || stats.Rejected != 0 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want one compaction and three advances", stats)
	}
	if err := bracket.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	source := newBracket(t)
	seedPlayers(t, source, "a1", "a2", "a3", "a4")
	advanceRound(t, source, "r1")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewTournamentBracket(impl.Config{MaxPlayers: 12, MaxRounds: 4, MaxScan: 32})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testBracketConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 2 {
		t.Fatalf("Generation() after restore = %d, want 2", got)
	}
	if got := fresh.Epoch(); got != 2 {
		t.Fatalf("Epoch() after restore = %d, want 2", got)
	}
	if !fresh.Seeded() {
		t.Fatalf("Seeded() after restore = false, want true")
	}
	if got := fresh.CurrentRound(); got != "r2" {
		t.Fatalf("CurrentRound() after restore = %q, want r2", got)
	}
	if got := fresh.PlayerCount(); got != 4 {
		t.Fatalf("PlayerCount() after restore = %d, want 4", got)
	}
	wantSlots(t, "Slots(r2) after restore", fresh.Slots("r2"), []impl.SlotView{
		{Round: "r2", Slot: 1, Player: "a1", Opponent: "a3"},
	})
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	final := advanceRound(t, fresh, "r2")
	if final.Champion != "a1" || final.Revision != 3 {
		t.Fatalf("Advance(r2) after restore = %+v, want the champion at revision 3", final)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRejectsMalformedPayloads(t *testing.T) {
	source := newBracket(t)
	seedPlayers(t, source, "a1", "a2", "a3", "a4")
	advanceRound(t, source, "r1")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newBracket(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-bracket-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.CurrentRound(); got != "r2" {
			t.Fatalf("CurrentRound() after rejected payload %d = %q, want r2", i, got)
		}
		if got := fresh.PlayerCount(); got != 4 {
			t.Fatalf("PlayerCount() after rejected payload %d = %d, want 4", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := fresh.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 2", got)
	}
	final := advanceRound(t, fresh, "r2")
	if final.Champion != "a1" {
		t.Fatalf("Advance(r2) after the rejected payloads = %+v, want the champion", final)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelWithdrawsOnDistinctPlayers(t *testing.T) {
	cfg := impl.Config{MaxPlayers: 8, MaxRounds: 4, MaxScan: 8}
	bracket := impl.NewTournamentBracket(cfg)
	players := []string{"a1", "a2", "a3", "a4", "a5", "a6", "a7", "a8"}
	seedPlayers(t, bracket, players...)
	targets := []string{"a1", "a3", "a5", "a7"}
	var wg sync.WaitGroup
	failures := make(chan error, len(targets))
	for _, player := range targets {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			if _, err := bracket.Withdraw(name); err != nil {
				failures <- err
			}
		}(player)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel Withdraw: %v", err)
	}
	for _, player := range targets {
		view, ok := bracket.Player(player)
		if !ok || !view.Withdrawn {
			t.Fatalf("Player(%s) = %+v/%v, want it withdrawn", player, view, ok)
		}
	}
	wantSlots(t, "Slots(r1)", bracket.Slots("r1"), []impl.SlotView{
		{Round: "r1", Slot: 1, Player: "a1", Opponent: "a2", Winner: "a2", Walkover: true, Played: true},
		{Round: "r1", Slot: 2, Player: "a3", Opponent: "a4", Winner: "a4", Walkover: true, Played: true},
		{Round: "r1", Slot: 3, Player: "a5", Opponent: "a6", Winner: "a6", Walkover: true, Played: true},
		{Round: "r1", Slot: 4, Player: "a7", Opponent: "a8", Winner: "a8", Walkover: true, Played: true},
	})
	stats := bracket.Stats()
	if stats.Withdraws != 4 || stats.Players != 8 || stats.Rejected != 0 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want four parallel withdrawals at revision 5", stats)
	}
	if got := bracket.Epoch(); got != 5 {
		t.Fatalf("Epoch() = %d, want 5", got)
	}
	if err := bracket.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
