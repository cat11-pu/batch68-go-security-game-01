package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-turn-action-queue"
)

func testTurnConfig() impl.Config {
	return impl.Config{
		MaxActors:  6,
		MaxActions: 3,
		MaxSpeed:   200,
		MaxDelay:   2,
		MaxScan:    16,
	}
}

func newTurnQueue(t *testing.T) *impl.TurnActionQueue {
	t.Helper()
	return impl.NewTurnActionQueue(testTurnConfig())
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func joinActor(t *testing.T, queue *impl.TurnActionQueue, actor string, speed int32) impl.ActorView {
	t.Helper()
	view, err := queue.Join(actor, speed)
	if err != nil {
		t.Fatalf("Join(%s, %d): %v", actor, speed, err)
	}
	return view
}

func insertAction(t *testing.T, queue *impl.TurnActionQueue, actor, kind string) impl.InsertReceipt {
	t.Helper()
	receipt, err := queue.Insert(actor, kind)
	if err != nil {
		t.Fatalf("Insert(%s, %s): %v", actor, kind, err)
	}
	checkScanned(t, receipt.Scanned, queue.Config().MaxScan)
	return receipt
}

func delayActor(t *testing.T, queue *impl.TurnActionQueue, actor string, rounds int32) impl.DelayReport {
	t.Helper()
	report, err := queue.Delay(actor, rounds)
	if err != nil {
		t.Fatalf("Delay(%s, %d): %v", actor, rounds, err)
	}
	checkScanned(t, report.Scanned, queue.Config().MaxScan)
	return report
}

func settleRound(t *testing.T, queue *impl.TurnActionQueue) impl.SettleReport {
	t.Helper()
	report, err := queue.SettleRound()
	if err != nil {
		t.Fatalf("SettleRound(): %v", err)
	}
	checkScanned(t, report.Scanned, queue.Config().MaxScan)
	return report
}

func commitInsert(t *testing.T, queue *impl.TurnActionQueue, ticket impl.Ticket) impl.InsertReceipt {
	t.Helper()
	receipt, err := queue.CommitInsert(ticket)
	if err != nil {
		t.Fatalf("CommitInsert(%+v): %v", ticket, err)
	}
	checkScanned(t, receipt.Scanned, queue.Config().MaxScan)
	return receipt
}

func wantStrings(t *testing.T, what string, got, want []string) {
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

func TestNewQueueReportsEmptyRound(t *testing.T) {
	queue := impl.NewTurnActionQueue(testTurnConfig())
	if got := queue.Config(); got != testTurnConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testTurnConfig())
	}
	if got := queue.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := queue.CurrentRound(); got != 1 {
		t.Fatalf("CurrentRound() = %d, want 1", got)
	}
	if got := queue.ActorCount(); got != 0 {
		t.Fatalf("ActorCount() = %d, want 0", got)
	}
	wantStrings(t, "Actors()", queue.Actors(), nil)
	if view, ok := queue.Actor("hero"); ok || view.Actor != "" {
		t.Fatalf("Actor(hero) = %+v/%v, want no actor", view, ok)
	}
	wantStrings(t, "Actions()", queue.Actions(), nil)
	if view, ok := queue.Action("hero:guard"); ok || view.Action != "" {
		t.Fatalf("Action(hero:guard) = %+v/%v, want no action", view, ok)
	}
	wantStrings(t, "Order()", queue.Order(), nil)
	if actor, ok := queue.NextActor(); ok || actor != "" {
		t.Fatalf("NextActor() = %q/%v, want nobody", actor, ok)
	}
	if got := queue.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := queue.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := queue.LastInsert(); got != (impl.InsertReceipt{}) {
		t.Fatalf("LastInsert() = %+v, want zero", got)
	}
	if got := queue.LastDelay(); got != (impl.DelayReport{}) {
		t.Fatalf("LastDelay() = %+v, want zero", got)
	}
	if got := queue.LastSettle(); got != (impl.SettleReport{}) {
		t.Fatalf("LastSettle() = %+v, want zero", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate() on an empty queue: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	queue := newTurnQueue(t)
	joinActor(t, queue, "hero", 120)
	if err := queue.Configure(impl.Config{MaxActors: 0, MaxActions: 3, MaxSpeed: 200, MaxDelay: 2, MaxScan: 16}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero actor cap = %v, want ErrConfig", err)
	}
	if got := queue.Config(); got != testTurnConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	wide := impl.Config{
		MaxActors:  8,
		MaxActions: 4,
		MaxSpeed:   240,
		MaxDelay:   3,
		MaxScan:    24,
	}
	if err := queue.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := queue.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if got := joinActor(t, queue, "mage", 205); got.Speed != 205 || got.Revision != 2 {
		t.Fatalf("Join(mage, 205) = %+v, want the wider speed ceiling accepted", got)
	}
	if err := queue.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	if err := queue.Configure(impl.Config{
		MaxActors:  8,
		MaxActions: 4,
		MaxSpeed:   240,
		MaxDelay:   -1,
		MaxScan:    24,
	}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative delay = %v, want ErrConfig", err)
	}
	if got := queue.Config(); got != wide {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, wide)
	}
	stats := queue.Stats()
	if stats.Joins != 2 || stats.Rejects != 3 || stats.Actors != 2 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want two joins and three rejections", stats)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestJoinActorTable(t *testing.T) {
	cfg := testTurnConfig()
	cfg.MaxActors = 3
	queue := impl.NewTurnActionQueue(cfg)
	if got := joinActor(t, queue, "hero", 120); got != (impl.ActorView{Actor: "hero", Speed: 120, Pending: 0, DelayedUntil: 0, Revision: 1}) {
		t.Fatalf("Join(hero) = %+v, want the first actor at revision 1", got)
	}
	if _, err := queue.Join("hero", 120); !errors.Is(err, impl.ErrDuplicateActor) {
		t.Fatalf("repeated Join = %v, want ErrDuplicateActor", err)
	}
	if _, err := queue.Join("", 120); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Join with an empty name = %v, want ErrArgument", err)
	}
	if _, err := queue.Join("mage", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Join with a zero speed = %v, want ErrArgument", err)
	}
	if _, err := queue.Join("mage", 201); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Join above the speed ceiling = %v, want ErrArgument", err)
	}
	joinActor(t, queue, "mage", 105)
	joinActor(t, queue, "rogue", 90)
	if _, err := queue.Join("extra", 80); !errors.Is(err, impl.ErrActorLimit) {
		t.Fatalf("Join past the actor capacity = %v, want ErrActorLimit", err)
	}
	if got := queue.ActorCount(); got != 3 {
		t.Fatalf("ActorCount() = %d, want 3", got)
	}
	wantStrings(t, "Actors()", queue.Actors(), []string{"hero", "mage", "rogue"})
	if view, ok := queue.Actor("hero"); !ok || view != (impl.ActorView{Actor: "hero", Speed: 120, Pending: 0, DelayedUntil: 0, Revision: 1}) {
		t.Fatalf("Actor(hero) = %+v/%v, want the joined actor", view, ok)
	}
	if got := queue.Stats().Rejects; got != 5 {
		t.Fatalf("Stats().Rejects = %d, want 5", got)
	}
	if got := queue.Summary(); got != (impl.Summary{Actors: 3, Actions: 0, Round: 1, Delayed: 0, Settled: 0, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want three idle actors", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestInsertOrdersBySpeed(t *testing.T) {
	queue := newTurnQueue(t)
	joinActor(t, queue, "hero", 120)
	joinActor(t, queue, "mage", 105)
	first := insertAction(t, queue, "hero", "guard")
	if first != (impl.InsertReceipt{Action: "hero:guard", Actor: "hero", Kind: "guard", Round: 1, Pending: 1, Scanned: first.Scanned, Revision: 3}) {
		t.Fatalf("Insert(hero, guard) = %+v, want the first action at revision 3", first)
	}
	second := insertAction(t, queue, "mage", "bolt")
	if second.Action != "mage:bolt" || second.Pending != 1 || second.Revision != 4 {
		t.Fatalf("Insert(mage, bolt) = %+v, want the second action at revision 4", second)
	}
	wantStrings(t, "Order()", queue.Order(), []string{"hero", "mage"})
	actor, ok := queue.NextActor()
	if !ok || actor != "hero" {
		t.Fatalf("NextActor() = %q/%v, want the fastest actor", actor, ok)
	}
	if view, ok := queue.Action("hero:guard"); !ok || view != (impl.ActionView{Action: "hero:guard", Actor: "hero", Kind: "guard", Round: 1, Settled: false}) {
		t.Fatalf("Action(hero:guard) = %+v/%v, want the queued action", view, ok)
	}
	wantStrings(t, "Actions()", queue.Actions(), []string{"hero:guard", "mage:bolt"})
	if view, ok := queue.Actor("hero"); !ok || view.Pending != 1 {
		t.Fatalf("Actor(hero) = %+v/%v, want one pending action", view, ok)
	}
	stats := queue.Stats()
	if stats.Inserts != 2 || stats.Actions != 2 || stats.Round != 1 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want two queued actions", stats)
	}
	if got := queue.LastInsert(); got.Kind != "bolt" || got.Revision != 4 {
		t.Fatalf("LastInsert() = %+v, want the newest action", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDelayMovesActorToLaterRound(t *testing.T) {
	queue := newTurnQueue(t)
	joinActor(t, queue, "hero", 120)
	joinActor(t, queue, "mage", 105)
	insertAction(t, queue, "hero", "guard")
	insertAction(t, queue, "mage", "bolt")
	report := delayActor(t, queue, "mage", 1)
	if report != (impl.DelayReport{Actor: "mage", Round: 1, Until: 2, Pending: 1, Scanned: report.Scanned, Revision: 5}) {
		t.Fatalf("Delay(mage, 1) = %+v, want the action moved to round 2", report)
	}
	wantStrings(t, "Order() after the delay", queue.Order(), []string{"hero"})
	settled := settleRound(t, queue)
	if settled != (impl.SettleReport{Round: 1, Next: 2, Actions: 1, Actors: 1, NextActor: "mage", Scanned: settled.Scanned, Revision: 6}) {
		t.Fatalf("SettleRound() = %+v, want only the hero action settled", settled)
	}
	if view, ok := queue.Action("hero:guard"); ok || view.Action != "" {
		t.Fatalf("Action(hero:guard) after the settlement = %+v/%v, want it gone", view, ok)
	}
	if view, ok := queue.Action("mage:bolt"); !ok || view.Round != 2 {
		t.Fatalf("Action(mage:bolt) = %+v/%v, want it kept for round 2", view, ok)
	}
	wantStrings(t, "Order() in round 2", queue.Order(), []string{"mage"})
	actor, ok := queue.NextActor()
	if !ok || actor != "mage" {
		t.Fatalf("NextActor() in round 2 = %q/%v, want the delayed actor", actor, ok)
	}
	if got := queue.CurrentRound(); got != 2 {
		t.Fatalf("CurrentRound() = %d, want 2", got)
	}
	stats := queue.Stats()
	if stats.Inserts != 2 || stats.Delays != 1 || stats.Settles != 1 || stats.SettledActions != 1 || stats.Round != 2 {
		t.Fatalf("Stats() = %+v, want the delay and settlement counters", stats)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTwoPhaseInsertCommitAndAbort(t *testing.T) {
	queue := newTurnQueue(t)
	joinActor(t, queue, "hero", 120)
	ticket, err := queue.BeginInsert("hero", "guard")
	if err != nil {
		t.Fatalf("BeginInsert(hero, guard): %v", err)
	}
	checkScanned(t, ticket.Scanned, testTurnConfig().MaxScan)
	if ticket.Generation != 1 || ticket.Actor != "hero" || ticket.Kind != "guard" {
		t.Fatalf("BeginInsert(hero, guard) = %+v, want a reservation at revision 1", ticket)
	}
	if got := queue.Generation(); got != 1 {
		t.Fatalf("Generation() after the reservation = %d, want 1", got)
	}
	receipt := commitInsert(t, queue, ticket)
	if receipt != (impl.InsertReceipt{Action: "hero:guard", Actor: "hero", Kind: "guard", Round: 1, Pending: 1, Scanned: receipt.Scanned, Revision: 2}) {
		t.Fatalf("CommitInsert(guard) = %+v, want the action queued at revision 2", receipt)
	}
	second, err := queue.BeginInsert("hero", "bolt")
	if err != nil {
		t.Fatalf("BeginInsert(hero, bolt): %v", err)
	}
	if second.Generation != 2 {
		t.Fatalf("BeginInsert(bolt).Generation = %d, want 2", second.Generation)
	}
	if err := queue.AbortInsert(second); err != nil {
		t.Fatalf("AbortInsert: %v", err)
	}
	if view, ok := queue.Action("hero:bolt"); ok || view.Action != "" {
		t.Fatalf("Action(hero:bolt) after the abort = %+v/%v, want it absent", view, ok)
	}
	third, err := queue.BeginInsert("hero", "bolt")
	if err != nil {
		t.Fatalf("BeginInsert(bolt) again: %v", err)
	}
	if got := commitInsert(t, queue, third); got.Pending != 2 || got.Revision != 3 {
		t.Fatalf("CommitInsert(bolt) = %+v, want two actions at revision 3", got)
	}
	stats := queue.Stats()
	if stats.Inserts != 2 || stats.Rejects != 0 || stats.Actions != 2 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want two queued actions", stats)
	}
	if got := queue.LastInsert(); got.Kind != "bolt" || got.Revision != 3 {
		t.Fatalf("LastInsert() = %+v, want the committed bolt", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSettleRoundAdvancesAndClears(t *testing.T) {
	queue := newTurnQueue(t)
	joinActor(t, queue, "hero", 120)
	joinActor(t, queue, "mage", 105)
	insertAction(t, queue, "hero", "guard")
	insertAction(t, queue, "mage", "bolt")
	settled := settleRound(t, queue)
	if settled != (impl.SettleReport{Round: 1, Next: 2, Actions: 2, Actors: 2, NextActor: "", Scanned: settled.Scanned, Revision: 5}) {
		t.Fatalf("SettleRound() = %+v, want both actions settled at revision 5", settled)
	}
	wantStrings(t, "Actions() after the settlement", queue.Actions(), nil)
	wantStrings(t, "Order() after the settlement", queue.Order(), nil)
	if actor, ok := queue.NextActor(); ok || actor != "" {
		t.Fatalf("NextActor() after the settlement = %q/%v, want nobody", actor, ok)
	}
	if view, ok := queue.Actor("hero"); !ok || view.Pending != 0 {
		t.Fatalf("Actor(hero) after the settlement = %+v/%v, want an empty queue", view, ok)
	}
	if got := insertAction(t, queue, "hero", "guard"); got.Round != 2 || got.Revision != 6 {
		t.Fatalf("Insert(hero, guard) in round 2 = %+v, want the identifier reused", got)
	}
	wantStrings(t, "Order() in round 2", queue.Order(), []string{"hero"})
	stats := queue.Stats()
	if stats.Settles != 1 || stats.SettledActions != 2 || stats.Inserts != 3 || stats.Round != 2 || stats.Actions != 1 {
		t.Fatalf("Stats() = %+v, want one settlement over two actions", stats)
	}
	if got := queue.LastSettle(); got.Actions != 2 || got.Next != 2 {
		t.Fatalf("LastSettle() = %+v, want the round just settled", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectTurnArguments(t *testing.T) {
	queue := newTurnQueue(t)
	if _, err := queue.Join("", 120); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Join with an empty name = %v, want ErrArgument", err)
	}
	joinActor(t, queue, "hero", 120)
	if _, err := queue.Join("hero", 120); !errors.Is(err, impl.ErrDuplicateActor) {
		t.Fatalf("repeated Join = %v, want ErrDuplicateActor", err)
	}
	if _, err := queue.Insert("ghost", "guard"); !errors.Is(err, impl.ErrUnknownActor) {
		t.Fatalf("Insert for an unknown actor = %v, want ErrUnknownActor", err)
	}
	if _, err := queue.Insert("hero", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Insert with an empty kind = %v, want ErrArgument", err)
	}
	insertAction(t, queue, "hero", "guard")
	if _, err := queue.Insert("hero", "guard"); !errors.Is(err, impl.ErrActionExists) {
		t.Fatalf("repeated Insert = %v, want ErrActionExists", err)
	}
	if _, err := queue.Delay("hero", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Delay by zero rounds = %v, want ErrArgument", err)
	}
	if _, err := queue.Delay("hero", 3); !errors.Is(err, impl.ErrDelayLimit) {
		t.Fatalf("Delay past the delay ceiling = %v, want ErrDelayLimit", err)
	}
	if _, err := queue.Delay("mage", 1); !errors.Is(err, impl.ErrUnknownActor) {
		t.Fatalf("Delay for an unknown actor = %v, want ErrUnknownActor", err)
	}
	joinActor(t, queue, "rogue", 90)
	if _, err := queue.Delay("rogue", 1); !errors.Is(err, impl.ErrNoAction) {
		t.Fatalf("Delay without a queued action = %v, want ErrNoAction", err)
	}
	stats := queue.Stats()
	if stats.Joins != 2 || stats.Inserts != 1 || stats.Rejects != 9 || stats.Actions != 1 {
		t.Fatalf("Stats() = %+v, want nine rejections", stats)
	}
	if got := queue.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want rejected calls to leave it at 3", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestActionQuotaAndRepeatedKind(t *testing.T) {
	queue := newTurnQueue(t)
	joinActor(t, queue, "hero", 120)
	insertAction(t, queue, "hero", "a")
	insertAction(t, queue, "hero", "b")
	insertAction(t, queue, "hero", "c")
	if _, err := queue.Insert("hero", "d"); !errors.Is(err, impl.ErrActionLimit) {
		t.Fatalf("Insert past the action quota = %v, want ErrActionLimit", err)
	}
	if _, err := queue.Insert("hero", "a"); !errors.Is(err, impl.ErrActionExists) {
		t.Fatalf("Insert of a queued kind = %v, want ErrActionExists", err)
	}
	settled := settleRound(t, queue)
	if settled.Actions != 3 || settled.Revision != 5 {
		t.Fatalf("SettleRound() = %+v, want three actions settled at revision 5", settled)
	}
	if got := insertAction(t, queue, "hero", "a"); got.Round != 2 || got.Revision != 6 {
		t.Fatalf("Insert after the settlement = %+v, want the kind queued again", got)
	}
	stats := queue.Stats()
	if stats.Inserts != 4 || stats.Settles != 1 || stats.SettledActions != 3 || stats.Rejects != 2 {
		t.Fatalf("Stats() = %+v, want four insertions and two rejections", stats)
	}
	if view, ok := queue.Action("hero:a"); !ok || view.Round != 2 {
		t.Fatalf("Action(hero:a) = %+v/%v, want it queued for round 2", view, ok)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectInsertTicketMisuse(t *testing.T) {
	queue := newTurnQueue(t)
	joinActor(t, queue, "hero", 120)
	ticket, err := queue.BeginInsert("hero", "guard")
	if err != nil {
		t.Fatalf("BeginInsert(hero, guard): %v", err)
	}
	if _, err := queue.BeginInsert("hero", "bolt"); !errors.Is(err, impl.ErrPending) {
		t.Fatalf("second BeginInsert = %v, want ErrPending", err)
	}
	if _, err := queue.CommitInsert(impl.Ticket{}); !errors.Is(err, impl.ErrTicket) {
		t.Fatalf("CommitInsert of a zero ticket = %v, want ErrTicket", err)
	}
	if err := queue.AbortInsert(ticket); err != nil {
		t.Fatalf("AbortInsert: %v", err)
	}
	if _, err := queue.CommitInsert(ticket); !errors.Is(err, impl.ErrTicket) {
		t.Fatalf("CommitInsert after the abort = %v, want ErrTicket", err)
	}
	opened, err := queue.BeginInsert("hero", "guard")
	if err != nil {
		t.Fatalf("BeginInsert(guard) again: %v", err)
	}
	if got := commitInsert(t, queue, opened); got.Revision != 2 {
		t.Fatalf("CommitInsert = %+v, want revision 2", got)
	}
	if _, err := queue.CommitInsert(opened); !errors.Is(err, impl.ErrTicket) {
		t.Fatalf("repeated CommitInsert = %v, want ErrTicket", err)
	}
	if err := queue.AbortInsert(opened); !errors.Is(err, impl.ErrTicket) {
		t.Fatalf("AbortInsert after the commit = %v, want ErrTicket", err)
	}
	stats := queue.Stats()
	if stats.Inserts != 1 || stats.Rejects != 5 || stats.Actions != 1 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want one insertion and five rejections", stats)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestActionQuotaAndScanBudget(t *testing.T) {
	queue := newTurnQueue(t)
	joinActor(t, queue, "a", 120)
	joinActor(t, queue, "b", 110)
	joinActor(t, queue, "c", 100)
	for _, actor := range []string{"a", "b", "c"} {
		for _, kind := range []string{"x", "y", "z"} {
			insertAction(t, queue, actor, kind)
		}
	}
	wantStrings(t, "Order() before the settlement", queue.Order(), []string{"a", "b", "c"})
	settled := settleRound(t, queue)
	if settled.Actions != 9 || settled.Actors != 3 {
		t.Fatalf("SettleRound() = %+v, want nine actions over three actors", settled)
	}
	stats := queue.Stats()
	if stats.Inserts != 9 || stats.SettledActions != 9 || stats.Settles != 1 || stats.Actions != 0 {
		t.Fatalf("Stats() = %+v, want nine queued and nine settled actions", stats)
	}
	if stats.Comparisons < 1 || stats.Comparisons > int64(10*testTurnConfig().MaxScan) {
		t.Fatalf("Stats().Comparisons = %d, want the operations inside the scan budget", stats.Comparisons)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestQueueCountersReconcile(t *testing.T) {
	queue := newTurnQueue(t)
	joinActor(t, queue, "hero", 120)
	joinActor(t, queue, "mage", 105)
	joinActor(t, queue, "rogue", 90)
	insertAction(t, queue, "hero", "a")
	insertAction(t, queue, "hero", "b")
	insertAction(t, queue, "mage", "c")
	insertAction(t, queue, "rogue", "d")
	delayActor(t, queue, "rogue", 1)
	settled := settleRound(t, queue)
	if settled.Actions != 3 || settled.Next != 2 || settled.NextActor != "rogue" {
		t.Fatalf("SettleRound() = %+v, want three settled and the rogue acting next", settled)
	}
	var pending int32
	for _, name := range queue.Actors() {
		view, ok := queue.Actor(name)
		if !ok {
			t.Fatalf("Actor(%s) is missing from the table", name)
		}
		pending += view.Pending
	}
	if pending != queue.Stats().Actions {
		t.Fatalf("sum of pending actions = %d, want %d", pending, queue.Stats().Actions)
	}
	if got := queue.Summary(); got != (impl.Summary{Actors: 3, Actions: 1, Round: 2, Delayed: 0, Settled: 3, Revision: 9}) {
		t.Fatalf("Summary() = %+v, want one action kept for round 2", got)
	}
	stats := queue.Stats()
	if stats.Inserts != 4 || stats.Delays != 1 || stats.Settles != 1 || stats.SettledActions != 3 || stats.Actions != 1 {
		t.Fatalf("Stats() = %+v, want the queue counters", stats)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsQueue(t *testing.T) {
	source := newTurnQueue(t)
	joinActor(t, source, "hero", 120)
	joinActor(t, source, "mage", 105)
	insertAction(t, source, "hero", "guard")
	insertAction(t, source, "mage", "bolt")
	delayActor(t, source, "mage", 1)
	settleRound(t, source)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewTurnActionQueue(impl.Config{
		MaxActors:  8,
		MaxActions: 4,
		MaxSpeed:   240,
		MaxDelay:   3,
		MaxScan:    24,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testTurnConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 6 {
		t.Fatalf("Generation() after restore = %d, want 6", got)
	}
	if got := fresh.CurrentRound(); got != 2 {
		t.Fatalf("CurrentRound() after restore = %d, want 2", got)
	}
	if got := fresh.ActorCount(); got != 2 {
		t.Fatalf("ActorCount() after restore = %d, want 2", got)
	}
	if view, ok := fresh.Actor("hero"); !ok || view.Pending != 0 {
		t.Fatalf("Actor(hero) after restore = %+v/%v, want an empty queue", view, ok)
	}
	if view, ok := fresh.Actor("mage"); !ok || view.Pending != 1 || view.DelayedUntil != 2 {
		t.Fatalf("Actor(mage) after restore = %+v/%v, want one delayed action", view, ok)
	}
	if view, ok := fresh.Action("mage:bolt"); !ok || view.Round != 2 {
		t.Fatalf("Action(mage:bolt) after restore = %+v/%v, want round 2", view, ok)
	}
	wantStrings(t, "Order() after restore", fresh.Order(), []string{"mage"})
	stats := fresh.Stats()
	if stats.Settles != 1 || stats.Restores != 1 || stats.SettledActions != 1 || stats.Round != 2 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	if got := insertAction(t, fresh, "hero", "guard"); got.Round != 2 || got.Revision != 7 {
		t.Fatalf("Insert after restore = %+v, want round 2 at revision 7", got)
	}
	settled := settleRound(t, fresh)
	if settled.Actions != 2 || settled.Next != 3 || settled.Revision != 8 {
		t.Fatalf("SettleRound() after restore = %+v, want both round-two actions settled", settled)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSnapshots(t *testing.T) {
	source := newTurnQueue(t)
	joinActor(t, source, "hero", 120)
	insertAction(t, source, "hero", "guard")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newTurnQueue(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-turn-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.CurrentRound(); got != 1 {
			t.Fatalf("CurrentRound() after rejected payload %d = %d, want 1", i, got)
		}
		if got := fresh.Generation(); got != 2 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 2", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	settled := settleRound(t, fresh)
	if settled.Actions != 1 || settled.Next != 2 || settled.Revision != 3 {
		t.Fatalf("SettleRound() after rejected payloads = %+v, want the queued action settled", settled)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelInsertsOnDistinctActors(t *testing.T) {
	cfg := impl.Config{MaxActors: 8, MaxActions: 4, MaxSpeed: 240, MaxDelay: 2, MaxScan: 64}
	queue := impl.NewTurnActionQueue(cfg)
	names := []string{"a0", "a1", "a2", "a3", "a4", "a5"}
	for index, name := range names {
		joinActor(t, queue, name, int32(120-index*5))
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(names))
	for _, name := range names {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			if _, err := queue.Insert(name, "act"); err != nil {
				failures <- err
			}
		}(name)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Insert: %v", err)
	}
	wantStrings(t, "Order()", queue.Order(), names)
	actor, ok := queue.NextActor()
	if !ok || actor != "a0" {
		t.Fatalf("NextActor() = %q/%v, want the fastest actor", actor, ok)
	}
	stats := queue.Stats()
	if stats.Inserts != int64(len(names)) || stats.Rejects != 0 || stats.Actions != int32(len(names)) || stats.Revision != 12 {
		t.Fatalf("Stats() = %+v, want one action per actor", stats)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
