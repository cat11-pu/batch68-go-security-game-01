package task

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-chat-rate-window"
)

func testWindowConfig() impl.WindowConfig {
	return impl.WindowConfig{
		WindowTicks: 4,
		Burst:       3,
		MaxUsers:    8,
		MaxScan:     64,
	}
}

func newWindow(t *testing.T) *impl.ChatWindow {
	t.Helper()
	return impl.NewChatWindow(testWindowConfig())
}

func mustSend(t *testing.T, w *impl.ChatWindow, user, channel, text string) impl.SendResult {
	t.Helper()
	result, err := w.Send(user, channel, text)
	if err != nil {
		t.Fatalf("Send(%s, %s, %q): %v", user, channel, text, err)
	}
	return result
}

func TestNewChatWindowReportsEmptyIndex(t *testing.T) {
	w := newWindow(t)
	if got := w.Config(); got != testWindowConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testWindowConfig())
	}
	if got := w.Now(); got != 0 {
		t.Fatalf("Now() = %d, want the initial tick", got)
	}
	if got := w.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want no writes yet", got)
	}
	if got := w.UserCount(); got != 0 {
		t.Fatalf("UserCount() = %d, want no users", got)
	}
	if got := w.ChannelCount(); got != 0 {
		t.Fatalf("ChannelCount() = %d, want no channels", got)
	}
	if _, ok := w.Window("alice"); ok {
		t.Fatal("Window reported a user that never sent")
	}
	if got := w.Remaining("alice"); got != 0 {
		t.Fatalf("Remaining(alice) = %d, want no quota for an unknown user", got)
	}
	if _, ok := w.Entry("alice"); ok {
		t.Fatal("Entry reported a user that never sent")
	}
	if got := w.ChannelUsers("world"); len(got) != 0 {
		t.Fatalf("ChannelUsers(world) = %v, want an empty index", got)
	}
	if got := w.LastSweep(); got != (impl.SweepReport{}) {
		t.Fatalf("LastSweep() = %+v, want no sweep yet", got)
	}
	if got := w.Stats(); got != (impl.WindowStats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := w.Summary(); got != (impl.WindowSummary{}) {
		t.Fatalf("Summary() = %+v, want an empty summary", got)
	}
	result := mustSend(t, w, "alice", "world", "hello")
	if !result.Accepted || result.Used != 1 || result.Remaining != 2 || result.Revision != 1 {
		t.Fatalf("Send result = %+v, want one message accepted at revision 1", result)
	}
	if got := w.UserCount(); got != 1 {
		t.Fatalf("UserCount() = %d, want one sender", got)
	}
}

func TestReconfigureTightensUserCapacity(t *testing.T) {
	w := newWindow(t)
	tight := impl.WindowConfig{WindowTicks: 4, Burst: 3, MaxUsers: 2, MaxScan: 64}
	if err := w.Reconfigure(tight); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	if got := w.Config(); got != tight {
		t.Fatalf("Config() = %+v, want %+v", got, tight)
	}
	mustSend(t, w, "alice", "world", "one")
	mustSend(t, w, "bob", "world", "two")
	if _, err := w.Send("carol", "world", "three"); !errors.Is(err, impl.ErrUserIndexFull) {
		t.Fatalf("Send past the tightened user capacity = %v, want ErrUserIndexFull", err)
	}
	stats := w.Stats()
	if stats.Accepted != 2 || stats.Rejected != 1 || stats.Users != 2 {
		t.Fatalf("Stats() = %+v, want two accepted and one rejected sender", stats)
	}
	if got := w.UserCount(); got != 2 {
		t.Fatalf("UserCount() = %d, want two senders", got)
	}
}

func TestReconfigureWidensUserCapacity(t *testing.T) {
	narrow := impl.WindowConfig{WindowTicks: 4, Burst: 3, MaxUsers: 2, MaxScan: 64}
	w := impl.NewChatWindow(narrow)
	mustSend(t, w, "alice", "world", "one")
	mustSend(t, w, "bob", "world", "two")
	if _, err := w.Send("carol", "world", "three"); !errors.Is(err, impl.ErrUserIndexFull) {
		t.Fatalf("Send past the narrow user capacity = %v, want ErrUserIndexFull", err)
	}
	wider := narrow
	wider.MaxUsers = 4
	if err := w.Reconfigure(wider); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	if got := w.Config(); got != wider {
		t.Fatalf("Config() = %+v, want %+v", got, wider)
	}
	result := mustSend(t, w, "carol", "world", "three")
	if !result.Accepted || result.Used != 1 || result.Remaining != 2 || result.Revision != 1 {
		t.Fatalf("Send result after widening = %+v, want a fresh quota window", result)
	}
	if got := w.UserCount(); got != 3 {
		t.Fatalf("UserCount() = %d, want three senders", got)
	}
	if got := w.ChannelUsers("world"); !reflect.DeepEqual(got, []string{"alice", "bob", "carol"}) {
		t.Fatalf("ChannelUsers(world) = %v, want the three senders in order", got)
	}
	stats := w.Stats()
	if stats.Accepted != 3 || stats.Rejected != 1 || stats.Users != 3 || stats.Generation != 3 {
		t.Fatalf("Stats() = %+v, want three accepted and one rejection at revision 3", stats)
	}
}

func TestSendConsumesWindowQuota(t *testing.T) {
	w := newWindow(t)
	result := mustSend(t, w, "alice", "world", "hello")
	if result.User != "alice" || result.Channel != "world" || !result.Accepted {
		t.Fatalf("Send result = %+v, want an accepted message from alice on world", result)
	}
	if result.Used != 1 || result.Remaining != 2 || result.RetryTicks != 0 || result.Revision != 1 {
		t.Fatalf("Send result = %+v, want 1 used and 2 remaining at revision 1", result)
	}
	view, ok := w.Window("alice")
	if !ok {
		t.Fatal("Window(alice) is missing after a send")
	}
	if view.User != "alice" || view.Channel != "world" || view.Used != 1 || view.Limit != 3 || view.Remaining != 2 || view.Revision != 1 {
		t.Fatalf("Window(alice) = %+v, want 1 of 3 used at revision 1", view)
	}
	if got := w.Remaining("alice"); got != 2 {
		t.Fatalf("Remaining(alice) = %d, want 2", got)
	}
	entry, ok := w.Entry("alice")
	if !ok || entry.User != "alice" || entry.Channel != "world" || entry.Messages != 1 {
		t.Fatalf("Entry(alice) = %+v/%v, want one message indexed on world", entry, ok)
	}
	if got := w.ChannelUsers("world"); !reflect.DeepEqual(got, []string{"alice"}) {
		t.Fatalf("ChannelUsers(world) = %v, want [alice]", got)
	}
	if got := w.UserCount(); got != 1 {
		t.Fatalf("UserCount() = %d, want one sender", got)
	}
	if got := w.ChannelCount(); got != 1 {
		t.Fatalf("ChannelCount() = %d, want one channel", got)
	}
	stats := w.Stats()
	if stats.Accepted != 1 || stats.Throttled != 0 || stats.Rejected != 0 || stats.Users != 1 || stats.Scanned > testWindowConfig().MaxScan {
		t.Fatalf("Stats() = %+v, want one accepted send within the scan budget", stats)
	}
	summary := w.Summary()
	if summary.Users != 1 || summary.Channels != 1 || summary.Ticks != 0 || summary.Generation != 1 {
		t.Fatalf("Summary() = %+v, want one user on one channel at revision 1", summary)
	}
	if got := w.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1 after one accepted send", got)
	}
}

func TestSendThrottlesBeyondBurst(t *testing.T) {
	w := newWindow(t)
	mustSend(t, w, "alice", "world", "one")
	mustSend(t, w, "alice", "world", "two")
	mustSend(t, w, "alice", "world", "three")
	result, err := w.Send("alice", "world", "four")
	if !errors.Is(err, impl.ErrThrottled) {
		t.Fatalf("Send beyond the burst = %v, want ErrThrottled", err)
	}
	if result.Accepted || result.Used != 3 || result.Remaining != 0 || result.RetryTicks != 4 || result.Revision != 3 {
		t.Fatalf("throttled result = %+v, want no acceptance and four ticks to wait", result)
	}
	view, ok := w.Window("alice")
	if !ok || view.Used != 3 || view.Remaining != 0 || view.Revision != 3 {
		t.Fatalf("Window(alice) = %+v/%v, want the consumed quota unchanged", view, ok)
	}
	stats := w.Stats()
	if stats.Accepted != 3 || stats.Throttled != 1 || stats.Rejected != 0 || stats.Generation != 3 {
		t.Fatalf("Stats() = %+v, want three accepted and one throttled", stats)
	}
	other := mustSend(t, w, "bob", "world", "hello")
	if !other.Accepted || other.Used != 1 || other.Remaining != 2 || other.Revision != 1 {
		t.Fatalf("Send result for bob = %+v, want an independent quota window", other)
	}
	if got := w.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4 after the accepted send from bob", got)
	}
}

func TestRefundRestoresConsumedQuota(t *testing.T) {
	w := newWindow(t)
	mustSend(t, w, "alice", "world", "one")
	mustSend(t, w, "alice", "world", "two")
	view, err := w.Refund("alice", 1)
	if err != nil {
		t.Fatalf("Refund: %v", err)
	}
	if view.User != "alice" || view.Channel != "world" || view.Used != 1 || view.Limit != 3 || view.Remaining != 2 || view.Revision != 3 {
		t.Fatalf("Refund view = %+v, want 1 used and 2 remaining at revision 3", view)
	}
	entry, ok := w.Entry("alice")
	if !ok || entry.Messages != 2 {
		t.Fatalf("Entry(alice) = %+v/%v, want the two accepted messages recorded", entry, ok)
	}
	stats := w.Stats()
	if stats.Accepted != 2 || stats.Refunded != 1 || stats.Rejected != 0 || stats.Generation != 3 {
		t.Fatalf("Stats() = %+v, want two accepted and one refund", stats)
	}
	again := mustSend(t, w, "alice", "world", "three")
	if !again.Accepted || again.Used != 2 || again.Remaining != 1 || again.Revision != 4 {
		t.Fatalf("Send after refund = %+v, want the refunded slot reused at revision 4", again)
	}
}

func TestAdvanceRollsQuotaBackAfterWindow(t *testing.T) {
	w := newWindow(t)
	mustSend(t, w, "alice", "world", "one")
	mustSend(t, w, "alice", "world", "two")
	mustSend(t, w, "alice", "world", "three")
	report, err := w.Advance(3)
	if err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if report.Tick != 3 || report.Generation != 4 || report.Before != 1 || report.After != 1 || report.Dropped != 0 {
		t.Fatalf("Advance(3) = %+v, want the clock at 3 with the window kept", report)
	}
	if got := w.Now(); got != 3 {
		t.Fatalf("Now() = %d, want 3", got)
	}
	view, ok := w.Window("alice")
	if !ok || view.Used != 3 || view.Remaining != 0 || view.Revision != 3 {
		t.Fatalf("Window(alice) at tick 3 = %+v/%v, want the quota still inside the window", view, ok)
	}
	if _, err := w.Send("alice", "world", "four"); !errors.Is(err, impl.ErrThrottled) {
		t.Fatalf("Send at tick 3 = %v, want ErrThrottled", err)
	}
	report, err = w.Advance(1)
	if err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if report.Tick != 4 || report.Generation != 5 || report.Before != 1 || report.After != 1 || report.Dropped != 0 {
		t.Fatalf("Advance(1) = %+v, want the clock at 4 with the window kept", report)
	}
	view, ok = w.Window("alice")
	if !ok || view.Used != 0 || view.Remaining != 3 || view.Revision != 4 {
		t.Fatalf("Window(alice) at tick 4 = %+v/%v, want the quota rolled off", view, ok)
	}
	result := mustSend(t, w, "alice", "world", "five")
	if !result.Accepted || result.Used != 1 || result.Remaining != 2 || result.Revision != 5 {
		t.Fatalf("Send after rollover = %+v, want a fresh quota consumed at revision 5", result)
	}
	report, err = w.Advance(0)
	if err != nil {
		t.Fatalf("Advance(0): %v", err)
	}
	if report.Tick != 4 || report.Generation != 6 || report.Before != 1 || report.After != 1 || report.Dropped != 0 {
		t.Fatalf("Advance(0) = %+v, want an unchanged clock at revision 6", report)
	}
	if _, err := w.Advance(-1); !errors.Is(err, impl.ErrChatRequest) {
		t.Fatalf("Advance(-1) = %v, want ErrChatRequest", err)
	}
}

func TestSendRejectsBlankFields(t *testing.T) {
	w := newWindow(t)
	cases := []struct {
		user    string
		channel string
		text    string
	}{
		{"", "world", "hello"},
		{"alice", "", "hello"},
		{"alice", "world", ""},
		{"alice", "world", "   "},
	}
	for _, c := range cases {
		if _, err := w.Send(c.user, c.channel, c.text); !errors.Is(err, impl.ErrChatRequest) {
			t.Fatalf("Send(%q, %q, %q) = %v, want ErrChatRequest", c.user, c.channel, c.text, err)
		}
	}
	stats := w.Stats()
	if stats.Accepted != 0 || stats.Rejected != 4 || stats.Users != 0 || stats.Generation != 0 {
		t.Fatalf("Stats() = %+v, want four rejections and no state", stats)
	}
	if got := w.UserCount(); got != 0 {
		t.Fatalf("UserCount() = %d, want no user created by a rejected send", got)
	}
	if got := w.ChannelCount(); got != 0 {
		t.Fatalf("ChannelCount() = %d, want no channel created by a rejected send", got)
	}
}

func TestRefundRejectsUnknownUserAndOverdraw(t *testing.T) {
	w := newWindow(t)
	if _, err := w.Refund("ghost", 1); !errors.Is(err, impl.ErrNoSuchUser) {
		t.Fatalf("Refund for an unknown user = %v, want ErrNoSuchUser", err)
	}
	mustSend(t, w, "alice", "world", "one")
	mustSend(t, w, "alice", "world", "two")
	if _, err := w.Refund("alice", 3); !errors.Is(err, impl.ErrRefundTooLarge) {
		t.Fatalf("Refund above the consumed quota = %v, want ErrRefundTooLarge", err)
	}
	if _, err := w.Refund("alice", -1); !errors.Is(err, impl.ErrChatRequest) {
		t.Fatalf("Refund of a negative count = %v, want ErrChatRequest", err)
	}
	if _, err := w.Refund("alice", 0); !errors.Is(err, impl.ErrChatRequest) {
		t.Fatalf("Refund of zero = %v, want ErrChatRequest", err)
	}
	view, ok := w.Window("alice")
	if !ok || view.Used != 2 || view.Remaining != 1 || view.Revision != 2 {
		t.Fatalf("Window(alice) after rejected refunds = %+v/%v, want the consumed quota unchanged", view, ok)
	}
	stats := w.Stats()
	if stats.Accepted != 2 || stats.Refunded != 0 || stats.Rejected != 4 || stats.Generation != 2 {
		t.Fatalf("Stats() = %+v, want four rejected refunds and no quota returned", stats)
	}
}

func TestResetClearsQuotaAndKeepsEntry(t *testing.T) {
	w := newWindow(t)
	if err := w.Reset("ghost"); !errors.Is(err, impl.ErrNoSuchUser) {
		t.Fatalf("Reset for an unknown user = %v, want ErrNoSuchUser", err)
	}
	mustSend(t, w, "alice", "world", "one")
	mustSend(t, w, "alice", "world", "two")
	if err := w.Reset("alice"); err != nil {
		t.Fatalf("Reset: %v", err)
	}
	view, ok := w.Window("alice")
	if !ok || view.Used != 0 || view.Remaining != 3 || view.Channel != "world" || view.Revision != 3 {
		t.Fatalf("Window(alice) after reset = %+v/%v, want an empty window at revision 3", view, ok)
	}
	entry, ok := w.Entry("alice")
	if !ok || entry.Channel != "world" || entry.Messages != 2 {
		t.Fatalf("Entry(alice) after reset = %+v/%v, want the sender still indexed", entry, ok)
	}
	if got := w.ChannelUsers("world"); !reflect.DeepEqual(got, []string{"alice"}) {
		t.Fatalf("ChannelUsers(world) after reset = %v, want [alice]", got)
	}
	result := mustSend(t, w, "alice", "world", "three")
	if !result.Accepted || result.Used != 1 || result.Remaining != 2 || result.Revision != 4 {
		t.Fatalf("Send after reset = %+v, want a fresh quota consumed at revision 4", result)
	}
	if err := w.Reset("alice"); err != nil {
		t.Fatalf("second Reset: %v", err)
	}
	view, ok = w.Window("alice")
	if !ok || view.Used != 0 || view.Remaining != 3 || view.Revision != 5 {
		t.Fatalf("Window(alice) after the second reset = %+v/%v, want an empty window at revision 5", view, ok)
	}
	stats := w.Stats()
	if stats.Resets != 2 || stats.Accepted != 3 || stats.Rejected != 1 || stats.Generation != 5 {
		t.Fatalf("Stats() = %+v, want two resets and three accepted sends", stats)
	}
}

func TestUserCapacityRefusesNewSenders(t *testing.T) {
	cfg := testWindowConfig()
	cfg.MaxUsers = 3
	w := impl.NewChatWindow(cfg)
	mustSend(t, w, "alice", "world", "one")
	mustSend(t, w, "bob", "world", "two")
	mustSend(t, w, "carol", "world", "three")
	if _, err := w.Send("dave", "world", "four"); !errors.Is(err, impl.ErrUserIndexFull) {
		t.Fatalf("Send past the configured user capacity = %v, want ErrUserIndexFull", err)
	}
	if got := w.UserCount(); got != 3 {
		t.Fatalf("UserCount() = %d, want the capacity unchanged at 3", got)
	}
	if err := w.Reset("alice"); err != nil {
		t.Fatalf("Reset: %v", err)
	}
	if _, err := w.Send("dave", "world", "five"); !errors.Is(err, impl.ErrUserIndexFull) {
		t.Fatalf("Send after a reset = %v, want the reset to keep the index slot", err)
	}
	report, err := w.Advance(5)
	if err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if report.Tick != 5 || report.Before != 3 || report.After != 3 {
		t.Fatalf("Advance(5) = %+v, want three idle windows before the sweep", report)
	}
	report, err = w.Sweep()
	if err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if report.Before != 3 || report.After != 0 || report.Dropped != 3 || report.Tick != 5 {
		t.Fatalf("Sweep() = %+v, want three idle windows dropped", report)
	}
	if got := w.UserCount(); got != 0 {
		t.Fatalf("UserCount() after sweep = %d, want no idle users", got)
	}
	result := mustSend(t, w, "dave", "world", "six")
	if !result.Accepted || result.Used != 1 || result.Remaining != 2 || result.Revision != 1 {
		t.Fatalf("Send after the sweep = %+v, want the freed slot to be reusable", result)
	}
	stats := w.Stats()
	if stats.Accepted != 4 || stats.Rejected != 2 || stats.Resets != 1 || stats.Expired != 3 || stats.Users != 1 {
		t.Fatalf("Stats() = %+v, want three expired windows and one live sender", stats)
	}
}

func TestSweepDropsIdleWindowsWithinScanBudget(t *testing.T) {
	cfg := impl.WindowConfig{WindowTicks: 4, Burst: 2, MaxUsers: 100, MaxScan: 64}
	w := impl.NewChatWindow(cfg)
	for i := 0; i < 61; i++ {
		user := fmt.Sprintf("user-%02d", i)
		mustSend(t, w, user, "world", "hello")
		if scan := w.Stats().Scanned; scan > cfg.MaxScan {
			t.Fatalf("send %d examined %d index entries, want at most %d", i, scan, cfg.MaxScan)
		}
	}
	if got := w.UserCount(); got != 61 {
		t.Fatalf("UserCount() = %d, want 61 indexed users", got)
	}
	report, err := w.Advance(5)
	if err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if report.Tick != 5 || report.Before != 61 || report.After != 61 || report.Dropped != 0 {
		t.Fatalf("Advance(5) = %+v, want the idle windows still indexed", report)
	}
	if scan := w.Stats().Scanned; scan > cfg.MaxScan {
		t.Fatalf("advance examined %d index entries, want at most %d", scan, cfg.MaxScan)
	}
	report, err = w.Sweep()
	if err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if report.Tick != 5 || report.Before != 61 || report.After != 0 || report.Dropped != 61 || report.Generation != 63 {
		t.Fatalf("Sweep() = %+v, want 61 idle windows dropped at revision 63", report)
	}
	if scan := w.Stats().Scanned; scan > cfg.MaxScan {
		t.Fatalf("sweep examined %d index entries, want at most %d", scan, cfg.MaxScan)
	}
	stats := w.Stats()
	if stats.Users != 0 || stats.Sweeps != 1 || stats.Expired != 61 || stats.Scanned > cfg.MaxScan {
		t.Fatalf("Stats() = %+v, want one sweep that expired 61 windows", stats)
	}
	if got := w.ChannelUsers("world"); len(got) != 0 {
		t.Fatalf("ChannelUsers(world) = %v, want an empty index", got)
	}
	if got := w.ChannelCount(); got != 0 {
		t.Fatalf("ChannelCount() = %d, want no channels after the sweep", got)
	}
	if got := w.Generation(); got != 63 {
		t.Fatalf("Generation() = %d, want 63 after the sweep", got)
	}
	result := mustSend(t, w, "user-61", "world", "hello")
	if !result.Accepted || result.Revision != 1 {
		t.Fatalf("Send after the sweep = %+v, want a fresh window", result)
	}
	if got := w.Generation(); got != 64 {
		t.Fatalf("Generation() = %d, want 64 after the fresh send", got)
	}
}

func TestCheckpointRoundTripKeepsQuotaState(t *testing.T) {
	w := newWindow(t)
	mustSend(t, w, "alice", "world", "one")
	mustSend(t, w, "alice", "world", "two")
	mustSend(t, w, "bob", "world", "three")
	mustSend(t, w, "carol", "guild", "four")
	if _, err := w.Advance(1); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewChatWindow(testWindowConfig())
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Now(); got != 1 {
		t.Fatalf("Now() after restore = %d, want the checkpointed tick", got)
	}
	if got := fresh.Generation(); got != 5 {
		t.Fatalf("Generation() after restore = %d, want the checkpointed revision", got)
	}
	view, ok := fresh.Window("alice")
	if !ok || view.Used != 2 || view.Remaining != 1 || view.Channel != "world" || view.Revision != 2 {
		t.Fatalf("Window(alice) after restore = %+v/%v, want the checkpointed quota", view, ok)
	}
	bob, ok := fresh.Window("bob")
	if !ok || bob.Used != 1 || bob.Remaining != 2 {
		t.Fatalf("Window(bob) after restore = %+v/%v, want the checkpointed quota", bob, ok)
	}
	if got := fresh.ChannelUsers("world"); !reflect.DeepEqual(got, []string{"alice", "bob"}) {
		t.Fatalf("ChannelUsers(world) after restore = %v, want [alice bob]", got)
	}
	if got := fresh.ChannelUsers("guild"); !reflect.DeepEqual(got, []string{"carol"}) {
		t.Fatalf("ChannelUsers(guild) after restore = %v, want [carol]", got)
	}
	if got := fresh.UserCount(); got != 3 {
		t.Fatalf("UserCount() after restore = %d, want three senders", got)
	}
	if got := fresh.ChannelCount(); got != 2 {
		t.Fatalf("ChannelCount() after restore = %d, want two channels", got)
	}
	stats := fresh.Stats()
	if stats.Accepted != 4 || stats.Users != 3 || stats.Restores != 1 || stats.Generation != 5 {
		t.Fatalf("Stats() after restore = %+v, want four accepted sends and one restore", stats)
	}
	result := mustSend(t, fresh, "alice", "world", "five")
	if !result.Accepted || result.Used != 3 || result.Remaining != 0 || result.Revision != 3 {
		t.Fatalf("Send after restore = %+v, want the restored quota to keep working", result)
	}
	if got := fresh.Generation(); got != 6 {
		t.Fatalf("Generation() after the restored send = %d, want 6", got)
	}
}

func TestRestoreRejectsDamagedCheckpoint(t *testing.T) {
	w := newWindow(t)
	mustSend(t, w, "alice", "world", "one")
	mustSend(t, w, "alice", "world", "two")
	mustSend(t, w, "bob", "world", "three")
	good, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	payloads := [][]byte{
		nil,
		[]byte("not-a-chat-checkpoint"),
		good[:len(good)/2],
		good[:len(good)-1],
	}
	for i, payload := range payloads {
		if err := w.Restore(payload); !errors.Is(err, impl.ErrDamagedCheckpoint) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrDamagedCheckpoint", i, len(payload), err)
		}
		view, ok := w.Window("alice")
		if !ok || view.Used != 2 || view.Remaining != 1 || view.Revision != 2 {
			t.Fatalf("Window(alice) after rejected payload %d = %+v/%v, want the live quota intact", i, view, ok)
		}
	}
	if got := w.UserCount(); got != 2 {
		t.Fatalf("UserCount() after rejected payloads = %d, want two senders", got)
	}
	stats := w.Stats()
	if stats.Accepted != 3 || stats.Restores != 0 || stats.Generation != 3 {
		t.Fatalf("Stats() after rejected payloads = %+v, want no successful restore", stats)
	}
	result := mustSend(t, w, "alice", "world", "four")
	if !result.Accepted || result.Used != 3 || result.Remaining != 0 || result.Revision != 3 {
		t.Fatalf("Send after rejected payloads = %+v, want the window still usable", result)
	}
	if got := w.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4 after the accepted send", got)
	}
}

func TestConcurrentSendsFromDistinctUsers(t *testing.T) {
	cfg := testWindowConfig()
	w := impl.NewChatWindow(cfg)
	users := []string{"u0", "u1", "u2", "u3", "u4", "u5", "u6", "u7"}
	var wg sync.WaitGroup
	failures := make(chan error, len(users))
	for _, user := range users {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			if _, err := w.Send(name, "world", "hello"); err != nil {
				failures <- err
			}
		}(user)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Send: %v", err)
	}
	for _, user := range users {
		view, ok := w.Window(user)
		if !ok || view.Used != 1 || view.Remaining != 2 || view.Revision != 1 {
			t.Fatalf("Window(%s) = %+v/%v, want one consumed message", user, view, ok)
		}
	}
	stats := w.Stats()
	if stats.Accepted != 8 || stats.Throttled != 0 || stats.Rejected != 0 || stats.Users != 8 {
		t.Fatalf("Stats() = %+v, want eight accepted sends from distinct users", stats)
	}
	if stats.Scanned > cfg.MaxScan {
		t.Fatalf("Stats().Scanned = %d, want at most %d", stats.Scanned, cfg.MaxScan)
	}
	if got := w.UserCount(); got != 8 {
		t.Fatalf("UserCount() = %d, want eight senders", got)
	}
	if got := w.ChannelUsers("world"); len(got) != 8 {
		t.Fatalf("ChannelUsers(world) = %v, want eight senders", got)
	}
	if got := w.Generation(); got != 8 {
		t.Fatalf("Generation() = %d, want 8 after eight accepted sends", got)
	}
}
