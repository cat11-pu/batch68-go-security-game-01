package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-world-event-schedule"
)

func testConfig() impl.Config {
	return impl.Config{
		MaxEvents:  8,
		MaxSignups: 40,
		MaxPlayers: 8,
		MaxScan:    64,
	}
}

func newSchedule(t *testing.T) *impl.Schedule {
	t.Helper()
	return impl.NewSchedule(testConfig())
}

func registerEvent(t *testing.T, schedule *impl.Schedule, spec impl.EventSpec) {
	t.Helper()
	if err := schedule.RegisterEvent(spec); err != nil {
		t.Fatalf("RegisterEvent(%+v): %v", spec, err)
	}
}

func registerCoreEvents(t *testing.T, schedule *impl.Schedule) {
	t.Helper()
	registerEvent(t, schedule, impl.EventSpec{ID: "siege", StartAt: 100, EndAt: 200, Capacity: 3, MinLevel: 5})
	registerEvent(t, schedule, impl.EventSpec{ID: "harvest", StartAt: 300, EndAt: 400, Capacity: 2, MinLevel: 1})
	registerEvent(t, schedule, impl.EventSpec{ID: "boss", StartAt: 500, EndAt: 600, Capacity: 4, MinLevel: 10})
}

func signup(t *testing.T, schedule *impl.Schedule, eventID, player string, level int32, at int64) impl.SignupView {
	t.Helper()
	view, err := schedule.Signup(eventID, player, level, at)
	if err != nil {
		t.Fatalf("Signup(%s, %s, %d, %d): %v", eventID, player, level, at, err)
	}
	return view
}

func openEvent(t *testing.T, schedule *impl.Schedule, eventID string, now int64) impl.OpenReport {
	t.Helper()
	report, err := schedule.Open(eventID, now)
	if err != nil {
		t.Fatalf("Open(%s, %d): %v", eventID, now, err)
	}
	return report
}

func TestNewScheduleAdvertisesEmptyState(t *testing.T) {
	schedule := newSchedule(t)
	if got := schedule.Config(); got != testConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testConfig())
	}
	if got := schedule.Events(); len(got) != 0 {
		t.Fatalf("Events() = %v, want no events", got)
	}
	if view, ok := schedule.EventOf("siege"); ok || view.EventID != "" {
		t.Fatalf("EventOf(siege) = %+v/%v, want an unknown event", view, ok)
	}
	if view, ok := schedule.SignupOf("siege", "alice"); ok || view.Player != "" {
		t.Fatalf("SignupOf(siege, alice) = %+v/%v, want no signup", view, ok)
	}
	if got := schedule.EventSignups("siege"); got != 0 {
		t.Fatalf("EventSignups(siege) = %d, want 0", got)
	}
	if got := schedule.SeatsLeft("siege"); got != 0 {
		t.Fatalf("SeatsLeft(siege) = %d, want 0", got)
	}
	if got := schedule.PlayerSignups("alice"); got != 0 {
		t.Fatalf("PlayerSignups(alice) = %d, want 0", got)
	}
	if got := schedule.PlayerEvents("alice"); len(got) != 0 {
		t.Fatalf("PlayerEvents(alice) = %v, want no event", got)
	}
	if view, ok := schedule.Earliest(); ok || view.EventID != "" {
		t.Fatalf("Earliest() = %+v/%v, want no pending event", view, ok)
	}
	if got := schedule.LastOpen(); got != (impl.OpenReport{}) {
		t.Fatalf("LastOpen() = %+v, want zero", got)
	}
	if got := schedule.LastCompaction(); got != (impl.CompactionReport{}) {
		t.Fatalf("LastCompaction() = %+v, want zero", got)
	}
	if got := schedule.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := schedule.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := schedule.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	registerEvent(t, schedule, impl.EventSpec{ID: "siege", StartAt: 100, EndAt: 200, Capacity: 3, MinLevel: 5})
	if events := schedule.Events(); len(events) != 1 || events[0] != "siege" {
		t.Fatalf("Events() = %v, want exactly siege", events)
	}
	view, ok := schedule.EventOf("siege")
	if !ok || view != (impl.EventView{EventID: "siege", StartAt: 100, EndAt: 200, Capacity: 3, Signed: 0, State: impl.StateScheduled, Revision: 0}) {
		t.Fatalf("EventOf(siege) = %+v/%v, want the scheduled event", view, ok)
	}
	if got := schedule.Summary(); got != (impl.Summary{Events: 1, Revision: 0}) {
		t.Fatalf("Summary() = %+v, want one event at revision 0", got)
	}
	if got := schedule.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want registering an event to leave the counters untouched", got)
	}
	if got := schedule.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want registering an event to leave the revision untouched", got)
	}
}

func TestReconfigureTightensSignupBudget(t *testing.T) {
	cfg := testConfig()
	cfg.MaxSignups = 2
	schedule := impl.NewSchedule(cfg)
	registerCoreEvents(t, schedule)
	signup(t, schedule, "siege", "alice", 10, 90)
	signup(t, schedule, "siege", "bob", 10, 90)
	if _, err := schedule.Signup("siege", "carol", 10, 90); !errors.Is(err, impl.ErrSignupLimit) {
		t.Fatalf("Signup past the signup budget = %v, want ErrSignupLimit", err)
	}
	if got := schedule.Summary().Signups; got != 2 {
		t.Fatalf("Summary().Signups = %d, want the rejected seat to leave no row", got)
	}
	if err := schedule.Reconfigure(testConfig()); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	signup(t, schedule, "siege", "carol", 10, 90)
	if got := schedule.EventSignups("siege"); got != 3 {
		t.Fatalf("EventSignups(siege) = %d, want three signups after widening", got)
	}
	stats := schedule.Stats()
	if stats.Signed != 3 || stats.Signups != 3 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want three signups and one rejection", stats)
	}
	if got := schedule.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
}

func TestReconfigureTightensEventCapacity(t *testing.T) {
	cfg := testConfig()
	cfg.MaxEvents = 1
	schedule := impl.NewSchedule(cfg)
	registerEvent(t, schedule, impl.EventSpec{ID: "siege", StartAt: 100, EndAt: 200, Capacity: 3, MinLevel: 5})
	if err := schedule.RegisterEvent(impl.EventSpec{ID: "harvest", StartAt: 300, EndAt: 400, Capacity: 2, MinLevel: 1}); !errors.Is(err, impl.ErrEventLimit) {
		t.Fatalf("RegisterEvent past the event capacity = %v, want ErrEventLimit", err)
	}
	if err := schedule.Reconfigure(testConfig()); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	registerEvent(t, schedule, impl.EventSpec{ID: "harvest", StartAt: 300, EndAt: 400, Capacity: 2, MinLevel: 1})
	events := schedule.Events()
	if len(events) != 2 || events[0] != "harvest" || events[1] != "siege" {
		t.Fatalf("Events() = %v, want harvest and siege", events)
	}
	stats := schedule.Stats()
	if stats.Rejected != 1 || stats.Signed != 0 || stats.Signups != 0 {
		t.Fatalf("Stats() = %+v, want one rejection and no signup", stats)
	}
	if got := schedule.Summary().Events; got != 2 {
		t.Fatalf("Summary().Events = %d, want 2", got)
	}
	if got := schedule.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want declaring events to leave the revision untouched", got)
	}
}

func TestSignupIssuesSeatAndIndex(t *testing.T) {
	schedule := newSchedule(t)
	registerCoreEvents(t, schedule)
	first := signup(t, schedule, "siege", "alice", 10, 90)
	if first != (impl.SignupView{EventID: "siege", Player: "alice", Level: 10, Seat: 1, SignedAt: 90, Revision: 1}) {
		t.Fatalf("Signup(siege, alice) = %+v, want the first seat", first)
	}
	second := signup(t, schedule, "siege", "bob", 12, 90)
	if second.Seat != 2 || second.Revision != 2 || second.Level != 12 {
		t.Fatalf("Signup(siege, bob) = %+v, want the second seat at revision 2", second)
	}
	if view, ok := schedule.SignupOf("siege", "alice"); !ok || view != first {
		t.Fatalf("SignupOf(siege, alice) = %+v/%v, want the first seat", view, ok)
	}
	if got := schedule.EventSignups("siege"); got != 2 {
		t.Fatalf("EventSignups(siege) = %d, want 2", got)
	}
	if got := schedule.SeatsLeft("siege"); got != 1 {
		t.Fatalf("SeatsLeft(siege) = %d, want 1", got)
	}
	if got := schedule.PlayerSignups("alice"); got != 1 {
		t.Fatalf("PlayerSignups(alice) = %d, want 1", got)
	}
	if events := schedule.PlayerEvents("alice"); len(events) != 1 || events[0] != "siege" {
		t.Fatalf("PlayerEvents(alice) = %v, want exactly siege", events)
	}
	view, ok := schedule.EventOf("siege")
	if !ok || view != (impl.EventView{EventID: "siege", StartAt: 100, EndAt: 200, Capacity: 3, Signed: 2, State: impl.StateScheduled, Revision: 2}) {
		t.Fatalf("EventOf(siege) = %+v/%v, want two seats taken", view, ok)
	}
	if got := schedule.Summary(); got != (impl.Summary{Events: 3, Signups: 2, Open: 0, Players: 2, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want two signups on three events", got)
	}
	stats := schedule.Stats()
	if stats.Signed != 2 || stats.Signups != 2 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want two signups", stats)
	}
	if got := schedule.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
}

func TestSignupHonoursCapacityAndLevel(t *testing.T) {
	schedule := newSchedule(t)
	registerCoreEvents(t, schedule)
	signup(t, schedule, "siege", "alice", 10, 90)
	signup(t, schedule, "siege", "bob", 10, 90)
	signup(t, schedule, "siege", "carol", 10, 90)
	if _, err := schedule.Signup("siege", "dave", 10, 90); !errors.Is(err, impl.ErrEventFull) {
		t.Fatalf("Signup past the capacity = %v, want ErrEventFull", err)
	}
	if _, err := schedule.Signup("siege", "eve", 3, 90); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("Signup below the level floor = %v, want ErrInvalidArgument", err)
	}
	withdrawn, err := schedule.Withdraw("siege", "bob")
	if err != nil {
		t.Fatalf("Withdraw(siege, bob): %v", err)
	}
	if withdrawn.Player != "bob" || withdrawn.Seat != 2 || withdrawn.Revision != 4 {
		t.Fatalf("Withdraw(siege, bob) = %+v, want bob's seat released at revision 4", withdrawn)
	}
	replacement := signup(t, schedule, "siege", "dave", 10, 95)
	if replacement.Seat != 4 || replacement.Revision != 5 {
		t.Fatalf("Signup(siege, dave) = %+v, want the fourth seat at revision 5", replacement)
	}
	if got := schedule.SeatsLeft("siege"); got != 0 {
		t.Fatalf("SeatsLeft(siege) = %d, want 0", got)
	}
	stats := schedule.Stats()
	if stats.Signed != 4 || stats.Withdrawn != 1 || stats.Rejected != 2 || stats.Signups != 3 {
		t.Fatalf("Stats() = %+v, want four signups, one withdrawal and two rejections", stats)
	}
}

func TestOpenTransitionsScheduledEvent(t *testing.T) {
	schedule := newSchedule(t)
	registerCoreEvents(t, schedule)
	signup(t, schedule, "siege", "alice", 10, 90)
	signup(t, schedule, "siege", "bob", 10, 90)
	if _, err := schedule.Open("siege", 50); !errors.Is(err, impl.ErrEventNotReady) {
		t.Fatalf("Open before the window = %v, want ErrEventNotReady", err)
	}
	report := openEvent(t, schedule, "siege", 100)
	if report.EventID != "siege" || report.Now != 100 || report.Signed != 2 || report.Seats != 3 || report.Revision != 3 {
		t.Fatalf("Open(siege, 100) = %+v, want the event opened at revision 3", report)
	}
	if report.Scanned <= 0 || report.Scanned > testConfig().MaxScan {
		t.Fatalf("Open scanned %d entries, want between 1 and %d", report.Scanned, testConfig().MaxScan)
	}
	if got := schedule.LastOpen(); got != report {
		t.Fatalf("LastOpen() = %+v, want the reported pass", got)
	}
	if view, ok := schedule.EventOf("siege"); !ok || view.State != impl.StateOpen || view.Revision != 3 {
		t.Fatalf("EventOf(siege) = %+v/%v, want an open event", view, ok)
	}
	if _, err := schedule.Open("siege", 100); !errors.Is(err, impl.ErrEventOpen) {
		t.Fatalf("repeated Open = %v, want ErrEventOpen", err)
	}
	if _, err := schedule.Open("ghost", 100); !errors.Is(err, impl.ErrUnknownEvent) {
		t.Fatalf("Open on an unknown event = %v, want ErrUnknownEvent", err)
	}
	if _, err := schedule.Open("harvest", 450); !errors.Is(err, impl.ErrEventExpired) {
		t.Fatalf("Open after the window = %v, want ErrEventExpired", err)
	}
	stats := schedule.Stats()
	if stats.Opened != 1 || stats.Rejected != 4 || stats.Signed != 2 {
		t.Fatalf("Stats() = %+v, want one opening and four rejections", stats)
	}
}

func TestWithdrawFreesSeat(t *testing.T) {
	schedule := newSchedule(t)
	registerCoreEvents(t, schedule)
	signup(t, schedule, "siege", "alice", 10, 90)
	signup(t, schedule, "siege", "bob", 10, 90)
	withdrawn, err := schedule.Withdraw("siege", "alice")
	if err != nil {
		t.Fatalf("Withdraw(siege, alice): %v", err)
	}
	if withdrawn != (impl.SignupView{EventID: "siege", Player: "alice", Level: 10, Seat: 1, SignedAt: 90, Revision: 3}) {
		t.Fatalf("Withdraw(siege, alice) = %+v, want the released seat at revision 3", withdrawn)
	}
	if got := schedule.EventSignups("siege"); got != 1 {
		t.Fatalf("EventSignups(siege) = %d, want 1", got)
	}
	if got := schedule.SeatsLeft("siege"); got != 2 {
		t.Fatalf("SeatsLeft(siege) = %d, want 2", got)
	}
	if got := schedule.PlayerEvents("alice"); len(got) != 0 {
		t.Fatalf("PlayerEvents(alice) = %v, want no event", got)
	}
	if _, ok := schedule.SignupOf("siege", "alice"); ok {
		t.Fatal("a withdrawn player still holds a seat")
	}
	if _, err := schedule.Withdraw("siege", "alice"); !errors.Is(err, impl.ErrNoSignup) {
		t.Fatalf("repeated Withdraw = %v, want ErrNoSignup", err)
	}
	openEvent(t, schedule, "siege", 100)
	if _, err := schedule.Close("siege", 150); err != nil {
		t.Fatalf("Close(siege, 150): %v", err)
	}
	if _, err := schedule.Withdraw("siege", "bob"); !errors.Is(err, impl.ErrEventClosed) {
		t.Fatalf("Withdraw after the event closed = %v, want ErrEventClosed", err)
	}
	stats := schedule.Stats()
	if stats.Signed != 2 || stats.Withdrawn != 1 || stats.Opened != 1 || stats.Closed != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want one withdrawal and two rejections", stats)
	}
	if got := schedule.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
}

func TestCloseEndsOpenEvent(t *testing.T) {
	schedule := newSchedule(t)
	registerCoreEvents(t, schedule)
	signup(t, schedule, "siege", "alice", 10, 90)
	openEvent(t, schedule, "siege", 100)
	closed, err := schedule.Close("siege", 150)
	if err != nil {
		t.Fatalf("Close(siege, 150): %v", err)
	}
	if closed != (impl.EventView{EventID: "siege", StartAt: 100, EndAt: 200, Capacity: 3, Signed: 1, State: impl.StateClosed, Revision: 3}) {
		t.Fatalf("Close(siege, 150) = %+v, want the closed event at revision 3", closed)
	}
	if _, err := schedule.Close("siege", 160); !errors.Is(err, impl.ErrEventNotOpen) {
		t.Fatalf("repeated Close = %v, want ErrEventNotOpen", err)
	}
	if _, err := schedule.Signup("siege", "bob", 10, 160); !errors.Is(err, impl.ErrEventClosed) {
		t.Fatalf("Signup after the event closed = %v, want ErrEventClosed", err)
	}
	if _, err := schedule.Open("siege", 160); !errors.Is(err, impl.ErrEventClosed) {
		t.Fatalf("Open after the event closed = %v, want ErrEventClosed", err)
	}
	stats := schedule.Stats()
	if stats.Signed != 1 || stats.Opened != 1 || stats.Closed != 1 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want one closing and three rejections", stats)
	}
	if got := schedule.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
}

func TestRegisterEventRejectsDegenerateSpecs(t *testing.T) {
	schedule := newSchedule(t)
	specs := []impl.EventSpec{
		{ID: "", StartAt: 100, EndAt: 200, Capacity: 3, MinLevel: 0},
		{ID: "inverted", StartAt: 200, EndAt: 100, Capacity: 3, MinLevel: 0},
		{ID: "no-capacity", StartAt: 100, EndAt: 200, Capacity: 0, MinLevel: 0},
		{ID: "negative-level", StartAt: 100, EndAt: 200, Capacity: 3, MinLevel: -1},
	}
	for _, spec := range specs {
		if err := schedule.RegisterEvent(spec); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("RegisterEvent(%+v) = %v, want ErrInvalidArgument", spec, err)
		}
	}
	registerEvent(t, schedule, impl.EventSpec{ID: "siege", StartAt: 100, EndAt: 200, Capacity: 3, MinLevel: 5})
	if err := schedule.RegisterEvent(impl.EventSpec{ID: "siege", StartAt: 100, EndAt: 200, Capacity: 3, MinLevel: 5}); !errors.Is(err, impl.ErrEventExists) {
		t.Fatalf("repeated RegisterEvent = %v, want ErrEventExists", err)
	}
	if events := schedule.Events(); len(events) != 1 || events[0] != "siege" {
		t.Fatalf("Events() = %v, want exactly siege", events)
	}
	stats := schedule.Stats()
	if stats.Rejected != 5 || stats.Signed != 0 || stats.Signups != 0 {
		t.Fatalf("Stats() = %+v, want five rejections", stats)
	}
	if got := schedule.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
}

func TestSignupRejectsMalformedInput(t *testing.T) {
	schedule := newSchedule(t)
	registerCoreEvents(t, schedule)
	cases := []struct {
		eventID string
		player  string
		level   int32
		want    error
	}{
		{"", "alice", 10, impl.ErrInvalidArgument},
		{"siege", "", 10, impl.ErrInvalidArgument},
		{"ghost", "alice", 10, impl.ErrUnknownEvent},
		{"siege", "alice", 3, impl.ErrInvalidArgument},
	}
	for _, c := range cases {
		if _, err := schedule.Signup(c.eventID, c.player, c.level, 90); !errors.Is(err, c.want) {
			t.Fatalf("Signup(%q, %q, %d) = %v, want %v", c.eventID, c.player, c.level, err, c.want)
		}
	}
	signup(t, schedule, "siege", "alice", 10, 90)
	if _, err := schedule.Signup("siege", "alice", 10, 90); !errors.Is(err, impl.ErrDuplicateSignup) {
		t.Fatalf("repeated Signup = %v, want ErrDuplicateSignup", err)
	}
	stats := schedule.Stats()
	if stats.Signed != 1 || stats.Signups != 1 || stats.Rejected != 5 {
		t.Fatalf("Stats() = %+v, want one signup and five rejections", stats)
	}
	if got := schedule.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
}

func TestSignupHonoursPlayerBudget(t *testing.T) {
	cfg := testConfig()
	cfg.MaxPlayers = 2
	schedule := impl.NewSchedule(cfg)
	registerCoreEvents(t, schedule)
	signup(t, schedule, "siege", "alice", 10, 90)
	signup(t, schedule, "harvest", "bob", 10, 290)
	if _, err := schedule.Signup("boss", "carol", 10, 490); !errors.Is(err, impl.ErrPlayerLimit) {
		t.Fatalf("Signup past the player budget = %v, want ErrPlayerLimit", err)
	}
	if got := schedule.EventSignups("boss"); got != 0 {
		t.Fatalf("EventSignups(boss) = %d, want the rejected signup to leave no seat", got)
	}
	if got := schedule.Summary(); got != (impl.Summary{Events: 3, Signups: 2, Open: 0, Players: 2, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want two players", got)
	}
	stats := schedule.Stats()
	if stats.Signed != 2 || stats.Signups != 2 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want two signups and one rejection", stats)
	}
	if got := schedule.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
}

func TestEventIndexStaysWithinScanBudget(t *testing.T) {
	schedule := newSchedule(t)
	events := []string{"e0", "e1", "e2", "e3", "e4", "e5", "e6", "e7"}
	for i, id := range events {
		registerEvent(t, schedule, impl.EventSpec{ID: id, StartAt: int64(100 + 10*i), EndAt: int64(200 + 10*i), Capacity: 8, MinLevel: 0})
	}
	players := []string{"p0", "p1", "p2", "p3", "p4", "p5", "p6", "p7"}
	for i := range events {
		for j := 0; j < 5; j++ {
			signup(t, schedule, events[i], players[(i+j)%len(players)], 10, 90)
		}
	}
	if got := schedule.Summary().Signups; got != 40 {
		t.Fatalf("Summary().Signups = %d, want 40", got)
	}
	earliest, ok := schedule.Earliest()
	if !ok || earliest.EventID != "e0" || earliest.StartAt != 100 {
		t.Fatalf("Earliest() = %+v/%v, want e0", earliest, ok)
	}
	if got := schedule.SeatsLeft("e0"); got != 3 {
		t.Fatalf("SeatsLeft(e0) = %d, want 3", got)
	}
	for _, player := range players {
		if got := schedule.PlayerSignups(player); got != 5 {
			t.Fatalf("PlayerSignups(%s) = %d, want 5", player, got)
		}
	}
	stats := schedule.Stats()
	if stats.Signed != 40 || stats.Signups != 40 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want 40 signups", stats)
	}
	if stats.Scanned <= 0 || stats.Scanned > testConfig().MaxScan {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", stats.Scanned, testConfig().MaxScan)
	}
	if got := schedule.Generation(); got != 40 {
		t.Fatalf("Generation() = %d, want 40", got)
	}
}

func TestReapDropsExpiredEvents(t *testing.T) {
	schedule := newSchedule(t)
	registerCoreEvents(t, schedule)
	signup(t, schedule, "siege", "alice", 10, 90)
	signup(t, schedule, "siege", "bob", 10, 90)
	openEvent(t, schedule, "siege", 100)
	report, err := schedule.Reap(250)
	if err != nil {
		t.Fatalf("Reap(250): %v", err)
	}
	if report != (impl.ReapReport{Now: 250, Closed: 1, Removed: 1, Signups: 2, Remaining: 0, Revision: 5}) {
		t.Fatalf("Reap(250) = %+v, want the expired event closed and removed at revision 5", report)
	}
	if got := schedule.Events(); len(got) != 0 {
		t.Fatalf("Events() = %v, want the reaped event gone", got)
	}
	if _, ok := schedule.SignupOf("siege", "alice"); ok {
		t.Fatal("a reaped event still holds a signup")
	}
	if got := schedule.PlayerSignups("alice"); got != 0 {
		t.Fatalf("PlayerSignups(alice) = %d, want 0", got)
	}
	report, err = schedule.Reap(250)
	if err != nil {
		t.Fatalf("Reap(250) again: %v", err)
	}
	if report != (impl.ReapReport{Now: 250, Remaining: 0, Revision: 5}) {
		t.Fatalf("Reap(250) again = %+v, want a repeated timestamp to change nothing", report)
	}
	if _, err := schedule.Reap(100); !errors.Is(err, impl.ErrClockBackwards) {
		t.Fatalf("Reap before the current clock = %v, want ErrClockBackwards", err)
	}
	stats := schedule.Stats()
	if stats.Signed != 2 || stats.Opened != 1 || stats.Closed != 1 || stats.Reaped != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one closed and one removed event", stats)
	}
	if got := schedule.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
}

func TestCheckpointRoundTripKeepsSchedule(t *testing.T) {
	schedule := newSchedule(t)
	registerCoreEvents(t, schedule)
	signup(t, schedule, "siege", "alice", 10, 90)
	signup(t, schedule, "siege", "bob", 11, 90)
	signup(t, schedule, "harvest", "carol", 10, 290)
	openEvent(t, schedule, "siege", 100)
	data, err := schedule.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewSchedule(impl.Config{MaxEvents: 4, MaxSignups: 12, MaxPlayers: 4, MaxScan: 16})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got.MaxEvents != 4 || got.MaxScan != 16 || got.MaxSignups != 12 {
		t.Fatalf("Config() after restore = %+v, want the target's own bounds", got)
	}
	view, ok := fresh.EventOf("siege")
	if !ok || view != (impl.EventView{EventID: "siege", StartAt: 100, EndAt: 200, Capacity: 3, Signed: 2, State: impl.StateOpen, Revision: 4}) {
		t.Fatalf("EventOf(siege) after restore = %+v/%v, want the open event", view, ok)
	}
	signed, ok := fresh.SignupOf("siege", "bob")
	if !ok || signed != (impl.SignupView{EventID: "siege", Player: "bob", Level: 11, Seat: 2, SignedAt: 90, Revision: 2}) {
		t.Fatalf("SignupOf(siege, bob) after restore = %+v/%v, want the second seat", signed, ok)
	}
	if got := fresh.SeatsLeft("siege"); got != 1 {
		t.Fatalf("SeatsLeft(siege) after restore = %d, want 1", got)
	}
	if got := fresh.Generation(); got != 4 {
		t.Fatalf("Generation() after restore = %d, want 4", got)
	}
	replacement := signup(t, fresh, "siege", "dave", 10, 95)
	if replacement.Seat != 3 || replacement.Revision != 5 {
		t.Fatalf("Signup(siege, dave) after restore = %+v, want the third seat at revision 5", replacement)
	}
	if _, err := fresh.Withdraw("siege", "bob"); err != nil {
		t.Fatalf("Withdraw(siege, bob) after restore: %v", err)
	}
	opened := openEvent(t, fresh, "harvest", 300)
	if opened.Signed != 1 || opened.Seats != 2 || opened.Revision != 7 {
		t.Fatalf("Open(harvest, 300) after restore = %+v, want one signup at revision 7", opened)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-schedule-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrScheduleSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrScheduleSnapshot", i, len(payload), err)
		}
		if view, ok := fresh.EventOf("siege"); !ok || view.State != impl.StateOpen || view.Signed != 2 {
			t.Fatalf("EventOf(siege) after rejected payload %d = %+v/%v, want the event unchanged", i, view, ok)
		}
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Signed != 4 || stats.Withdrawn != 1 || stats.Opened != 2 {
		t.Fatalf("Stats() after restore = %+v, want the source counters continued", stats)
	}
}

func TestParallelSignupsOnDistinctPlayers(t *testing.T) {
	schedule := newSchedule(t)
	registerEvent(t, schedule, impl.EventSpec{ID: "siege", StartAt: 100, EndAt: 200, Capacity: 8, MinLevel: 5})
	players := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	var wg sync.WaitGroup
	failures := make(chan error, len(players))
	seats := make([]int, len(players))
	for i, player := range players {
		wg.Add(1)
		go func(index int, name string) {
			defer wg.Done()
			view, err := schedule.Signup("siege", name, 10, 90)
			if err != nil {
				failures <- err
				return
			}
			seats[index] = view.Seat
		}(i, player)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel signup: %v", err)
	}
	seen := make(map[int]bool, len(seats))
	for i, seat := range seats {
		if seat < 1 || seat > len(players) || seen[seat] {
			t.Fatalf("seat %d of player %s = %d, want a unique seat between 1 and %d", i, players[i], seat, len(players))
		}
		seen[seat] = true
	}
	if got := schedule.EventSignups("siege"); got != 6 {
		t.Fatalf("EventSignups(siege) = %d, want 6", got)
	}
	if got := schedule.SeatsLeft("siege"); got != 2 {
		t.Fatalf("SeatsLeft(siege) = %d, want 2", got)
	}
	for _, player := range players {
		if view, ok := schedule.SignupOf("siege", player); !ok || view.EventID != "siege" {
			t.Fatalf("SignupOf(siege, %s) = %+v/%v, want a seat", player, view, ok)
		}
	}
	stats := schedule.Stats()
	if stats.Signed != 6 || stats.Signups != 6 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want six signups", stats)
	}
	if got := schedule.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
}
