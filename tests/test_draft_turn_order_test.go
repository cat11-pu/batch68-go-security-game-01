package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-draft-turn-order"
)

func testDraftConfig() impl.Config {
	return impl.Config{
		MaxTeams:  6,
		MaxHeroes: 8,
		MaxSteps:  4,
		MaxDrafts: 4,
		MaxRounds: 3,
		MaxScan:   16,
	}
}

func newDraft(t *testing.T) *impl.DraftTurnOrder {
	t.Helper()
	return impl.NewDraftTurnOrder(testDraftConfig())
}

func registerTeam(t *testing.T, ledger *impl.DraftTurnOrder, team string) impl.TeamView {
	t.Helper()
	view, err := ledger.RegisterTeam(team)
	if err != nil {
		t.Fatalf("RegisterTeam(%s): %v", team, err)
	}
	return view
}

func registerHero(t *testing.T, ledger *impl.DraftTurnOrder, hero string) impl.HeroView {
	t.Helper()
	view, err := ledger.RegisterHero(hero)
	if err != nil {
		t.Fatalf("RegisterHero(%s): %v", hero, err)
	}
	return view
}

func declareStep(t *testing.T, ledger *impl.DraftTurnOrder, kind impl.StepKind, team string) {
	t.Helper()
	if err := ledger.DeclareStep(kind, team); err != nil {
		t.Fatalf("DeclareStep(%s, %s): %v", kind, team, err)
	}
}

func startDraft(t *testing.T, ledger *impl.DraftTurnOrder, match string) impl.DraftView {
	t.Helper()
	view, err := ledger.StartDraft(match)
	if err != nil {
		t.Fatalf("StartDraft(%s): %v", match, err)
	}
	return view
}

func banHero(t *testing.T, ledger *impl.DraftTurnOrder, match, team, hero string, generation uint64) impl.SubmitReceipt {
	t.Helper()
	receipt, err := ledger.Ban(match, team, hero, generation)
	if err != nil {
		t.Fatalf("Ban(%s, %s, %s, %d): %v", match, team, hero, generation, err)
	}
	return receipt
}

func pickHero(t *testing.T, ledger *impl.DraftTurnOrder, match, team, hero string, generation uint64) impl.SubmitReceipt {
	t.Helper()
	receipt, err := ledger.Pick(match, team, hero, generation)
	if err != nil {
		t.Fatalf("Pick(%s, %s, %s, %d): %v", match, team, hero, generation, err)
	}
	return receipt
}

func advanceDraftRound(t *testing.T, ledger *impl.DraftTurnOrder, match string, generation uint64) impl.RoundReport {
	t.Helper()
	report, err := ledger.AdvanceRound(match, generation)
	if err != nil {
		t.Fatalf("AdvanceRound(%s, %d): %v", match, generation, err)
	}
	return report
}

func checkDraftScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 0 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 0 and %d", scanned, max)
	}
}

func wantDraftStrings(t *testing.T, what string, got, want []string) {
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

func draftBase(t *testing.T) *impl.DraftTurnOrder {
	t.Helper()
	ledger := newDraft(t)
	registerTeam(t, ledger, "t-a")
	registerTeam(t, ledger, "t-b")
	for i := 1; i <= 4; i++ {
		registerHero(t, ledger, fmt.Sprintf("h-%d", i))
	}
	declareStep(t, ledger, impl.KindBan, "t-a")
	declareStep(t, ledger, impl.KindBan, "t-b")
	declareStep(t, ledger, impl.KindPick, "t-a")
	declareStep(t, ledger, impl.KindPick, "t-b")
	return ledger
}

func TestNewDraftReportsEmptyState(t *testing.T) {
	ledger := impl.NewDraftTurnOrder(testDraftConfig())
	if got := ledger.Config(); got != testDraftConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testDraftConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.TeamCount(); got != 0 {
		t.Fatalf("TeamCount() = %d, want 0", got)
	}
	if got := ledger.Teams(); len(got) != 0 {
		t.Fatalf("Teams() = %v, want none", got)
	}
	if view, ok := ledger.Team("t-a"); ok || view.Team != "" {
		t.Fatalf("Team(t-a) = %+v/%v, want an unknown team", view, ok)
	}
	if got := ledger.HeroCount(); got != 0 {
		t.Fatalf("HeroCount() = %d, want 0", got)
	}
	if got := ledger.Heroes(); len(got) != 0 {
		t.Fatalf("Heroes() = %v, want none", got)
	}
	if view, ok := ledger.Hero("h-1"); ok || view.Hero != "" {
		t.Fatalf("Hero(h-1) = %+v/%v, want an unknown hero", view, ok)
	}
	if got := ledger.StepCount(); got != 0 {
		t.Fatalf("StepCount() = %d, want 0", got)
	}
	if got := ledger.Steps(); len(got) != 0 {
		t.Fatalf("Steps() = %v, want none", got)
	}
	if got := ledger.DraftCount(); got != 0 {
		t.Fatalf("DraftCount() = %d, want 0", got)
	}
	if got := ledger.Drafts(); len(got) != 0 {
		t.Fatalf("Drafts() = %v, want none", got)
	}
	if view, ok := ledger.Draft("match-1"); ok || view.Match != "" {
		t.Fatalf("Draft(match-1) = %+v/%v, want no draft", view, ok)
	}
	if view, ok := ledger.CurrentTurn("match-1"); ok || view.Match != "" {
		t.Fatalf("CurrentTurn(match-1) = %+v/%v, want no turn", view, ok)
	}
	if got := ledger.Available("match-1", "t-a"); len(got) != 0 {
		t.Fatalf("Available() = %v, want none", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastStart(); got != (impl.DraftView{}) {
		t.Fatalf("LastStart() = %+v, want zero", got)
	}
	if got := ledger.LastSubmit(); got != (impl.SubmitReceipt{}) {
		t.Fatalf("LastSubmit() = %+v, want zero", got)
	}
	if got := ledger.LastRound(); got != (impl.RoundReport{}) {
		t.Fatalf("LastRound() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newDraft(t)
	registerTeam(t, ledger, "t-a")
	registerTeam(t, ledger, "t-b")
	registerHero(t, ledger, "h-1")
	registerHero(t, ledger, "h-2")
	registerHero(t, ledger, "h-3")
	declareStep(t, ledger, impl.KindBan, "t-a")
	declareStep(t, ledger, impl.KindPick, "t-a")
	tightTeams := testDraftConfig()
	tightTeams.MaxTeams = 1
	if err := ledger.Configure(tightTeams); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the registered teams = %v, want ErrConfig", err)
	}
	tightHeroes := testDraftConfig()
	tightHeroes.MaxHeroes = 2
	if err := ledger.Configure(tightHeroes); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the registered heroes = %v, want ErrConfig", err)
	}
	tightSteps := testDraftConfig()
	tightSteps.MaxSteps = 1
	if err := ledger.Configure(tightSteps); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the declared steps = %v, want ErrConfig", err)
	}
	wide := impl.Config{MaxTeams: 8, MaxHeroes: 10, MaxSteps: 6, MaxDrafts: 6, MaxRounds: 4, MaxScan: 24}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if err := ledger.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, wide)
	}
	stats := ledger.Stats()
	if stats.Teams != 2 || stats.Heroes != 3 || stats.Steps != 2 || stats.Rejected != 4 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want seven accepted registrations and four rejections", stats)
	}
	if got := ledger.Generation(); got != 7 {
		t.Fatalf("Generation() = %d, want 7", got)
	}
}

func TestRegisterTeamsAndHeroes(t *testing.T) {
	ledger := newDraft(t)
	first := registerTeam(t, ledger, "t-a")
	if first != (impl.TeamView{Team: "t-a", Revision: 1}) {
		t.Fatalf("RegisterTeam(t-a) = %+v, want the first team at revision 1", first)
	}
	registerTeam(t, ledger, "t-b")
	hero := registerHero(t, ledger, "h-1")
	if hero != (impl.HeroView{Hero: "h-1", Revision: 3}) {
		t.Fatalf("RegisterHero(h-1) = %+v, want the first hero at revision 3", hero)
	}
	registerHero(t, ledger, "h-2")
	if view, ok := ledger.Team("t-a"); !ok || view != first {
		t.Fatalf("Team(t-a) = %+v/%v, want the registered team", view, ok)
	}
	wantDraftStrings(t, "Teams()", ledger.Teams(), []string{"t-a", "t-b"})
	if got := ledger.TeamCount(); got != 2 {
		t.Fatalf("TeamCount() = %d, want 2", got)
	}
	if view, ok := ledger.Hero("h-1"); !ok || view != hero {
		t.Fatalf("Hero(h-1) = %+v/%v, want the registered hero", view, ok)
	}
	wantDraftStrings(t, "Heroes()", ledger.Heroes(), []string{"h-1", "h-2"})
	if got := ledger.HeroCount(); got != 2 {
		t.Fatalf("HeroCount() = %d, want 2", got)
	}
	if _, err := ledger.RegisterTeam("t-a"); !errors.Is(err, impl.ErrDuplicateTeam) {
		t.Fatalf("repeated RegisterTeam = %v, want ErrDuplicateTeam", err)
	}
	if _, err := ledger.RegisterTeam(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterTeam with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.RegisterHero("h-1"); !errors.Is(err, impl.ErrDuplicateHero) {
		t.Fatalf("repeated RegisterHero = %v, want ErrDuplicateHero", err)
	}
	if _, err := ledger.RegisterHero(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterHero with an empty identifier = %v, want ErrArgument", err)
	}
	stats := ledger.Stats()
	if stats.Teams != 2 || stats.Heroes != 2 || stats.Rejected != 4 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want four registrations and four rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDeclareStepsIndexesTurns(t *testing.T) {
	ledger := newDraft(t)
	registerTeam(t, ledger, "t-a")
	registerTeam(t, ledger, "t-b")
	for i := 1; i <= 4; i++ {
		registerHero(t, ledger, fmt.Sprintf("h-%d", i))
	}
	declareStep(t, ledger, impl.KindBan, "t-a")
	declareStep(t, ledger, impl.KindBan, "t-b")
	declareStep(t, ledger, impl.KindPick, "t-a")
	declareStep(t, ledger, impl.KindPick, "t-b")
	want := []impl.StepView{
		{Position: 1, Kind: impl.KindBan, Team: "t-a", Revision: 7},
		{Position: 2, Kind: impl.KindBan, Team: "t-b", Revision: 8},
		{Position: 3, Kind: impl.KindPick, Team: "t-a", Revision: 9},
		{Position: 4, Kind: impl.KindPick, Team: "t-b", Revision: 10},
	}
	if got := ledger.Steps(); !slices.Equal(got, want) {
		t.Fatalf("Steps() = %+v, want %+v", got, want)
	}
	if got := ledger.StepCount(); got != 4 {
		t.Fatalf("StepCount() = %d, want 4", got)
	}
	if err := ledger.DeclareStep(impl.StepKind("trade"), "t-a"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DeclareStep with an unknown kind = %v, want ErrArgument", err)
	}
	if err := ledger.DeclareStep(impl.KindBan, ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DeclareStep with an empty team = %v, want ErrArgument", err)
	}
	if err := ledger.DeclareStep(impl.KindBan, "t-c"); !errors.Is(err, impl.ErrUnknownTeam) {
		t.Fatalf("DeclareStep for an unknown team = %v, want ErrUnknownTeam", err)
	}
	stats := ledger.Stats()
	if stats.Teams != 2 || stats.Heroes != 4 || stats.Steps != 4 || stats.Rejected != 3 || stats.Revision != 10 {
		t.Fatalf("Stats() = %+v, want four steps and three rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestStartDraftRevealsTurn(t *testing.T) {
	ledger := draftBase(t)
	view := startDraft(t, ledger, "match-1")
	if view != (impl.DraftView{Match: "match-1", Round: 1, Step: 0, Steps: 4, Generation: 1, Active: true, Revision: 11}) {
		t.Fatalf("StartDraft(match-1) = %+v, want a fresh draft at revision 11", view)
	}
	if got, ok := ledger.Draft("match-1"); !ok || got != view {
		t.Fatalf("Draft(match-1) = %+v/%v, want the started draft", got, ok)
	}
	wantDraftStrings(t, "Drafts()", ledger.Drafts(), []string{"match-1"})
	if got := ledger.DraftCount(); got != 1 {
		t.Fatalf("DraftCount() = %d, want 1", got)
	}
	turn, ok := ledger.CurrentTurn("match-1")
	if !ok || turn != (impl.TurnView{Match: "match-1", Round: 1, Step: 1, Kind: impl.KindBan, Team: "t-a", Generation: 1, Revision: 11}) {
		t.Fatalf("CurrentTurn(match-1) = %+v/%v, want the first ban", turn, ok)
	}
	if view, ok := ledger.CurrentTurn("match-2"); ok || view.Match != "" {
		t.Fatalf("CurrentTurn(match-2) = %+v/%v, want no turn", view, ok)
	}
	if _, err := ledger.StartDraft(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("StartDraft with an empty match = %v, want ErrArgument", err)
	}
	if _, err := ledger.StartDraft("match-1"); !errors.Is(err, impl.ErrDuplicateDraft) {
		t.Fatalf("repeated StartDraft = %v, want ErrDuplicateDraft", err)
	}
	stats := ledger.Stats()
	if stats.Drafts != 1 || stats.Rejected != 2 || stats.Revision != 11 {
		t.Fatalf("Stats() = %+v, want one draft and two rejections", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{Teams: 2, Heroes: 4, Steps: 4, Drafts: 1, Active: 1, Revision: 11}) {
		t.Fatalf("Summary() = %+v, want one active draft", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBanAndPickFillRound(t *testing.T) {
	ledger := draftBase(t)
	startDraft(t, ledger, "match-1")
	first := banHero(t, ledger, "match-1", "t-a", "h-1", 1)
	checkDraftScan(t, first.Scanned, ledger.Config().MaxScan)
	first.Scanned = 0
	if first != (impl.SubmitReceipt{Match: "match-1", Round: 1, Step: 1, Kind: impl.KindBan, Team: "t-a", Hero: "h-1", Generation: 1, Taken: 1, Revision: 12}) {
		t.Fatalf("Ban(h-1) = %+v, want the first slot at revision 12", first)
	}
	turn, ok := ledger.CurrentTurn("match-1")
	if !ok || turn.Step != 2 || turn.Team != "t-b" || turn.Kind != impl.KindBan {
		t.Fatalf("CurrentTurn(match-1) = %+v/%v, want the second ban", turn, ok)
	}
	banHero(t, ledger, "match-1", "t-b", "h-2", 1)
	pickHero(t, ledger, "match-1", "t-a", "h-3", 1)
	last := pickHero(t, ledger, "match-1", "t-b", "h-4", 1)
	if last.Step != 4 || last.Taken != 4 || last.Revision != 15 {
		t.Fatalf("Pick(h-4) = %+v, want the last slot at revision 15", last)
	}
	if view, ok := ledger.CurrentTurn("match-1"); ok || view.Match != "" {
		t.Fatalf("CurrentTurn() after the round = %+v/%v, want no turn", view, ok)
	}
	if view, ok := ledger.Draft("match-1"); !ok || view.Step != 4 || !view.Active || view.Revision != 15 {
		t.Fatalf("Draft(match-1) = %+v/%v, want a complete round still running", view, ok)
	}
	wantDraftStrings(t, "Banned()", ledger.Banned("match-1"), []string{"h-1", "h-2"})
	wantDraftStrings(t, "Picked(t-a)", ledger.Picked("match-1", "t-a"), []string{"h-3"})
	wantDraftStrings(t, "Picked(t-b)", ledger.Picked("match-1", "t-b"), []string{"h-4"})
	wantDraftStrings(t, "Taken()", ledger.Taken("match-1"), []string{"h-1", "h-2", "h-3", "h-4"})
	if view, ok := ledger.Team("t-a"); !ok || view != (impl.TeamView{Team: "t-a", Bans: 1, Picks: 1, Revision: 14}) {
		t.Fatalf("Team(t-a) = %+v/%v, want one ban and one pick", view, ok)
	}
	if view, ok := ledger.Hero("h-3"); !ok || view != (impl.HeroView{Hero: "h-3", Picks: 1, Revision: 14}) {
		t.Fatalf("Hero(h-3) = %+v/%v, want one pick", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{Teams: 2, Heroes: 4, Steps: 4, Drafts: 1, Active: 1, Bans: 2, Picks: 2, Revision: 15}) {
		t.Fatalf("Summary() = %+v, want a full round", got)
	}
	stats := ledger.Stats()
	if stats.Bans != 2 || stats.Picks != 2 || stats.BansTaken != 2 || stats.PicksTaken != 2 || stats.Revision != 15 {
		t.Fatalf("Stats() = %+v, want two bans and two picks", stats)
	}
	if got := ledger.LastSubmit(); got != last {
		t.Fatalf("LastSubmit() = %+v, want the last pick", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAvailableExcludesTaken(t *testing.T) {
	ledger := draftBase(t)
	startDraft(t, ledger, "match-1")
	banHero(t, ledger, "match-1", "t-a", "h-1", 1)
	banHero(t, ledger, "match-1", "t-b", "h-2", 1)
	wantDraftStrings(t, "Available(t-a)", ledger.Available("match-1", "t-a"), []string{"h-3", "h-4"})
	pickHero(t, ledger, "match-1", "t-a", "h-3", 1)
	wantDraftStrings(t, "Available(t-a) after the pick", ledger.Available("match-1", "t-a"), []string{"h-4"})
	if got := ledger.Available("ghost", "t-a"); len(got) != 0 {
		t.Fatalf("Available(ghost) = %v, want none", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAdvanceRoundStartsNextRound(t *testing.T) {
	ledger := draftBase(t)
	startDraft(t, ledger, "match-1")
	banHero(t, ledger, "match-1", "t-a", "h-1", 1)
	banHero(t, ledger, "match-1", "t-b", "h-2", 1)
	pickHero(t, ledger, "match-1", "t-a", "h-3", 1)
	pickHero(t, ledger, "match-1", "t-b", "h-4", 1)
	report := advanceDraftRound(t, ledger, "match-1", 1)
	checkDraftScan(t, report.Scanned, ledger.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.RoundReport{Match: "match-1", Round: 2, Previous: 1, Generation: 2, Steps: 4, Taken: 4, Revision: 16}) {
		t.Fatalf("AdvanceRound(match-1, 1) = %+v, want the second round at revision 16", report)
	}
	if view, ok := ledger.Draft("match-1"); !ok || view.Round != 2 || view.Generation != 2 || !view.Active {
		t.Fatalf("Draft(match-1) = %+v/%v, want the second round running", view, ok)
	}
	if got := ledger.LastRound(); got != report {
		t.Fatalf("LastRound() = %+v, want %+v", got, report)
	}
	if _, err := ledger.AdvanceRound("match-1", 2); !errors.Is(err, impl.ErrRoundIncomplete) {
		t.Fatalf("AdvanceRound before the round is complete = %v, want ErrRoundIncomplete", err)
	}
	if _, err := ledger.AdvanceRound("ghost", 2); !errors.Is(err, impl.ErrUnknownDraft) {
		t.Fatalf("AdvanceRound for an unknown draft = %v, want ErrUnknownDraft", err)
	}
	if _, err := ledger.AdvanceRound("match-1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AdvanceRound with generation zero = %v, want ErrArgument", err)
	}
	stats := ledger.Stats()
	if stats.Advances != 1 || stats.Rejected != 3 || stats.Revision != 16 {
		t.Fatalf("Stats() = %+v, want one advance and three rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedRegistrations(t *testing.T) {
	ledger := newDraft(t)
	if _, err := ledger.RegisterTeam(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterTeam with an empty identifier = %v, want ErrArgument", err)
	}
	registerTeam(t, ledger, "t-a")
	if _, err := ledger.RegisterTeam("t-a"); !errors.Is(err, impl.ErrDuplicateTeam) {
		t.Fatalf("repeated RegisterTeam = %v, want ErrDuplicateTeam", err)
	}
	if _, err := ledger.RegisterHero(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterHero with an empty identifier = %v, want ErrArgument", err)
	}
	registerHero(t, ledger, "h-1")
	if _, err := ledger.RegisterHero("h-1"); !errors.Is(err, impl.ErrDuplicateHero) {
		t.Fatalf("repeated RegisterHero = %v, want ErrDuplicateHero", err)
	}
	if err := ledger.DeclareStep(impl.StepKind("trade"), "t-a"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DeclareStep with an unknown kind = %v, want ErrArgument", err)
	}
	if err := ledger.DeclareStep(impl.KindBan, ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DeclareStep with an empty team = %v, want ErrArgument", err)
	}
	if err := ledger.DeclareStep(impl.KindBan, "ghost"); !errors.Is(err, impl.ErrUnknownTeam) {
		t.Fatalf("DeclareStep for an unknown team = %v, want ErrUnknownTeam", err)
	}
	stats := ledger.Stats()
	if stats.Teams != 1 || stats.Heroes != 1 || stats.Steps != 0 || stats.Rejected != 7 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want one team, one hero and seven rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSubmissions(t *testing.T) {
	ledger := draftBase(t)
	startDraft(t, ledger, "match-1")
	if _, err := ledger.Ban("", "t-a", "h-1", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Ban with an empty match = %v, want ErrArgument", err)
	}
	if _, err := ledger.Ban("ghost", "t-a", "h-1", 1); !errors.Is(err, impl.ErrUnknownDraft) {
		t.Fatalf("Ban for an unknown draft = %v, want ErrUnknownDraft", err)
	}
	if _, err := ledger.Ban("match-1", "", "h-1", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Ban with an empty team = %v, want ErrArgument", err)
	}
	if _, err := ledger.Ban("match-1", "t-a", "", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Ban with an empty hero = %v, want ErrArgument", err)
	}
	if _, err := ledger.Ban("match-1", "t-a", "h-1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Ban with generation zero = %v, want ErrArgument", err)
	}
	if _, err := ledger.Pick("match-1", "t-a", "h-1", 1); !errors.Is(err, impl.ErrWrongKind) {
		t.Fatalf("Pick on a ban slot = %v, want ErrWrongKind", err)
	}
	if _, err := ledger.Ban("match-1", "t-b", "h-1", 1); !errors.Is(err, impl.ErrWrongTeam) {
		t.Fatalf("Ban by the team off the clock = %v, want ErrWrongTeam", err)
	}
	if _, err := ledger.Ban("match-1", "t-a", "h-9", 1); !errors.Is(err, impl.ErrUnknownHero) {
		t.Fatalf("Ban of an unknown hero = %v, want ErrUnknownHero", err)
	}
	first := banHero(t, ledger, "match-1", "t-a", "h-1", 1)
	if first.Step != 1 || first.Revision != 12 {
		t.Fatalf("Ban(h-1) = %+v, want the first slot at revision 12", first)
	}
	if _, err := ledger.Ban("match-1", "t-b", "h-1", 1); !errors.Is(err, impl.ErrHeroTaken) {
		t.Fatalf("Ban of an already taken hero = %v, want ErrHeroTaken", err)
	}
	second := banHero(t, ledger, "match-1", "t-b", "h-2", 1)
	if second.Step != 2 || second.Revision != 13 {
		t.Fatalf("Ban(h-2) = %+v, want the second slot at revision 13", second)
	}
	stats := ledger.Stats()
	if stats.Bans != 2 || stats.Rejected != 9 || stats.Revision != 13 {
		t.Fatalf("Stats() = %+v, want two bans and nine rejections", stats)
	}
	if view, ok := ledger.Hero("h-1"); !ok || view.Bans != 1 {
		t.Fatalf("Hero(h-1) = %+v/%v, want one ban", view, ok)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectAdvanceAndDraftMisuse(t *testing.T) {
	ledger := newDraft(t)
	registerTeam(t, ledger, "t-a")
	registerTeam(t, ledger, "t-b")
	for i := 1; i <= 4; i++ {
		registerHero(t, ledger, fmt.Sprintf("h-%d", i))
	}
	if _, err := ledger.StartDraft("match-1"); !errors.Is(err, impl.ErrNoSteps) {
		t.Fatalf("StartDraft before any step = %v, want ErrNoSteps", err)
	}
	declareStep(t, ledger, impl.KindBan, "t-a")
	declareStep(t, ledger, impl.KindBan, "t-b")
	declareStep(t, ledger, impl.KindPick, "t-a")
	declareStep(t, ledger, impl.KindPick, "t-b")
	startDraft(t, ledger, "match-1")
	if _, err := ledger.StartDraft("match-1"); !errors.Is(err, impl.ErrDuplicateDraft) {
		t.Fatalf("repeated StartDraft = %v, want ErrDuplicateDraft", err)
	}
	if _, err := ledger.StartDraft(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("StartDraft with an empty match = %v, want ErrArgument", err)
	}
	if _, err := ledger.AdvanceRound("match-1", 1); !errors.Is(err, impl.ErrRoundIncomplete) {
		t.Fatalf("AdvanceRound before the round is complete = %v, want ErrRoundIncomplete", err)
	}
	if _, err := ledger.AdvanceRound("match-1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AdvanceRound with generation zero = %v, want ErrArgument", err)
	}
	if _, err := ledger.AdvanceRound("ghost", 1); !errors.Is(err, impl.ErrUnknownDraft) {
		t.Fatalf("AdvanceRound for an unknown draft = %v, want ErrUnknownDraft", err)
	}
	if _, err := ledger.AdvanceRound("", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AdvanceRound with an empty match = %v, want ErrArgument", err)
	}
	stats := ledger.Stats()
	if stats.Rejected != 7 || stats.Steps != 4 || stats.Drafts != 1 || stats.Revision != 11 {
		t.Fatalf("Stats() = %+v, want seven rejections over one draft", stats)
	}
	if turn, ok := ledger.CurrentTurn("match-1"); !ok || turn.Step != 1 || turn.Team != "t-a" {
		t.Fatalf("CurrentTurn(match-1) = %+v/%v, want the first slot", turn, ok)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTeamHeroAndStepQuotas(t *testing.T) {
	cfg := impl.Config{MaxTeams: 2, MaxHeroes: 2, MaxSteps: 2, MaxDrafts: 1, MaxRounds: 1, MaxScan: 16}
	ledger := impl.NewDraftTurnOrder(cfg)
	registerTeam(t, ledger, "t-a")
	registerTeam(t, ledger, "t-b")
	if _, err := ledger.RegisterTeam("t-c"); !errors.Is(err, impl.ErrTeamLimit) {
		t.Fatalf("RegisterTeam past the team capacity = %v, want ErrTeamLimit", err)
	}
	registerHero(t, ledger, "h-1")
	registerHero(t, ledger, "h-2")
	if _, err := ledger.RegisterHero("h-3"); !errors.Is(err, impl.ErrHeroLimit) {
		t.Fatalf("RegisterHero past the hero capacity = %v, want ErrHeroLimit", err)
	}
	declareStep(t, ledger, impl.KindBan, "t-a")
	declareStep(t, ledger, impl.KindPick, "t-a")
	if err := ledger.DeclareStep(impl.KindBan, "t-a"); !errors.Is(err, impl.ErrStepLimit) {
		t.Fatalf("DeclareStep past the step capacity = %v, want ErrStepLimit", err)
	}
	startDraft(t, ledger, "match-1")
	if _, err := ledger.StartDraft("match-2"); !errors.Is(err, impl.ErrDraftLimit) {
		t.Fatalf("StartDraft past the draft capacity = %v, want ErrDraftLimit", err)
	}
	banHero(t, ledger, "match-1", "t-a", "h-1", 1)
	pickHero(t, ledger, "match-1", "t-a", "h-2", 1)
	if _, err := ledger.AdvanceRound("match-1", 1); !errors.Is(err, impl.ErrDraftComplete) {
		t.Fatalf("AdvanceRound after the last round = %v, want ErrDraftComplete", err)
	}
	stats := ledger.Stats()
	if stats.Teams != 2 || stats.Heroes != 2 || stats.Steps != 2 || stats.Drafts != 1 || stats.Bans != 1 || stats.Picks != 1 || stats.Rejected != 5 || stats.Revision != 9 {
		t.Fatalf("Stats() = %+v, want a finished one-round draft", stats)
	}
	if view, ok := ledger.Draft("match-1"); !ok || view.Active || view.Round != 1 || view.Step != 2 {
		t.Fatalf("Draft(match-1) = %+v/%v, want the finished draft", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{Teams: 2, Heroes: 2, Steps: 2, Drafts: 1, Complete: 1, Bans: 1, Picks: 1, Revision: 9}) {
		t.Fatalf("Summary() = %+v, want one finished draft", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSubmitScanBudget(t *testing.T) {
	ledger := draftBase(t)
	startDraft(t, ledger, "match-1")
	first := banHero(t, ledger, "match-1", "t-a", "h-1", 1)
	checkDraftScan(t, first.Scanned, ledger.Config().MaxScan)
	second := banHero(t, ledger, "match-1", "t-b", "h-2", 1)
	checkDraftScan(t, second.Scanned, ledger.Config().MaxScan)
	third := pickHero(t, ledger, "match-1", "t-a", "h-3", 1)
	checkDraftScan(t, third.Scanned, ledger.Config().MaxScan)
	fourth := pickHero(t, ledger, "match-1", "t-b", "h-4", 1)
	checkDraftScan(t, fourth.Scanned, ledger.Config().MaxScan)
	report := advanceDraftRound(t, ledger, "match-1", 1)
	checkDraftScan(t, report.Scanned, ledger.Config().MaxScan)
	if got := ledger.Stats().Scanned; got != report.Scanned {
		t.Fatalf("Stats().Scanned = %d, want the last operation's %d", got, report.Scanned)
	}
	if got := ledger.Generation(); got != 16 {
		t.Fatalf("Generation() = %d, want 16", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	ledger := draftBase(t)
	startDraft(t, ledger, "match-1")
	banHero(t, ledger, "match-1", "t-a", "h-1", 1)
	banHero(t, ledger, "match-1", "t-b", "h-2", 1)
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewDraftTurnOrder(impl.Config{MaxTeams: 8, MaxHeroes: 10, MaxSteps: 6, MaxDrafts: 6, MaxRounds: 4, MaxScan: 24})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testDraftConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if view, ok := fresh.Draft("match-1"); !ok || view != (impl.DraftView{Match: "match-1", Round: 1, Step: 2, Steps: 4, Generation: 1, Active: true, Revision: 13}) {
		t.Fatalf("Draft(match-1) after restore = %+v/%v, want the mid-round draft", view, ok)
	}
	turn, ok := fresh.CurrentTurn("match-1")
	if !ok || turn != (impl.TurnView{Match: "match-1", Round: 1, Step: 3, Kind: impl.KindPick, Team: "t-a", Generation: 1, Revision: 13}) {
		t.Fatalf("CurrentTurn(match-1) after restore = %+v/%v, want the third slot", turn, ok)
	}
	wantDraftStrings(t, "Banned() after restore", fresh.Banned("match-1"), []string{"h-1", "h-2"})
	wantDraftStrings(t, "Taken() after restore", fresh.Taken("match-1"), []string{"h-1", "h-2"})
	wantDraftStrings(t, "Available(t-a) after restore", fresh.Available("match-1", "t-a"), []string{"h-3", "h-4"})
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Bans != 2 || stats.Revision != 13 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	pickHero(t, fresh, "match-1", "t-a", "h-3", 1)
	last := pickHero(t, fresh, "match-1", "t-b", "h-4", 1)
	if last.Step != 4 || last.Revision != 15 {
		t.Fatalf("Pick(h-4) after restore = %+v, want the round completed at revision 15", last)
	}
	report := advanceDraftRound(t, fresh, "match-1", 1)
	if report.Round != 2 || report.Previous != 1 || report.Generation != 2 || report.Revision != 16 {
		t.Fatalf("AdvanceRound(match-1, 1) = %+v, want the second round at revision 16", report)
	}
	if view, ok := fresh.Draft("match-1"); !ok || view.Round != 2 || view.Generation != 2 || !view.Active {
		t.Fatalf("Draft(match-1) = %+v/%v, want the second round running", view, ok)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-draft-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := fresh.Draft("match-1"); !ok || view.Round != 2 || view.Generation != 2 {
			t.Fatalf("Draft(match-1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := fresh.Generation(); got != 16 {
		t.Fatalf("Generation() = %d, want 16", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelBansOnDistinctMatches(t *testing.T) {
	ledger := draftBase(t)
	for i := 0; i < 4; i++ {
		startDraft(t, ledger, fmt.Sprintf("match-%d", i))
	}
	var wg sync.WaitGroup
	failures := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			match := fmt.Sprintf("match-%d", index)
			hero := fmt.Sprintf("h-%d", index+1)
			if _, err := ledger.Ban(match, "t-a", hero, 1); err != nil {
				failures <- err
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Ban: %v", err)
	}
	for i := 0; i < 4; i++ {
		view, ok := ledger.Draft(fmt.Sprintf("match-%d", i))
		if !ok || view.Step != 1 || !view.Active {
			t.Fatalf("Draft(match-%d) = %+v/%v, want one accepted ban", i, view, ok)
		}
	}
	stats := ledger.Stats()
	if stats.Drafts != 4 || stats.Bans != 4 || stats.Rejected != 0 || stats.Revision != 18 {
		t.Fatalf("Stats() = %+v, want four parallel bans on distinct drafts", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
