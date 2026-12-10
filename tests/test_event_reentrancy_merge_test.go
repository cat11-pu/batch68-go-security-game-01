package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-event-reentrancy-merge"
)

func testBusConfig() impl.Config {
	return impl.Config{
		MaxSubscriptions: 4,
		MaxPending:       3,
		MaxDeliveries:    8,
		MaxDepth:         2,
		MaxScan:          16,
	}
}

func newBus(t *testing.T) *impl.EventMergeBus {
	t.Helper()
	return impl.NewEventMergeBus(testBusConfig())
}

func subscribeTopic(t *testing.T, bus *impl.EventMergeBus, zone, topic string) impl.SubscriptionView {
	t.Helper()
	view, err := bus.Subscribe(zone, topic)
	if err != nil {
		t.Fatalf("Subscribe(%s, %s): %v", zone, topic, err)
	}
	return view
}

func publishEvent(t *testing.T, bus *impl.EventMergeBus, zone, topic string, value int64) impl.PublishReceipt {
	t.Helper()
	receipt, err := bus.Publish(zone, topic, value)
	if err != nil {
		t.Fatalf("Publish(%s, %s, %d): %v", zone, topic, value, err)
	}
	checkBusScan(t, receipt.Scanned, bus.Config().MaxScan)
	return receipt
}

func closeFrame(t *testing.T, bus *impl.EventMergeBus) impl.FrameReport {
	t.Helper()
	report, err := bus.EndFrame()
	if err != nil {
		t.Fatalf("EndFrame: %v", err)
	}
	if report.Delivered > 0 {
		checkBusScan(t, report.Scanned, bus.Config().MaxScan)
	}
	return report
}

func checkBusScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantBusStrings(t *testing.T, what string, got, want []string) {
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

func wantPending(t *testing.T, what string, got, want []impl.PendingView) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %+v, want %+v", what, got, want)
	}
}

func wantEntries(t *testing.T, what string, got, want []impl.DeliveryEntry) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %+v, want %+v", what, got, want)
	}
}

func TestNewBusReportsEmptyState(t *testing.T) {
	bus := impl.NewEventMergeBus(testBusConfig())
	if got := bus.Config(); got != testBusConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testBusConfig())
	}
	if got := bus.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := bus.Frame(); got != 1 {
		t.Fatalf("Frame() = %d, want 1", got)
	}
	if got := bus.SubscriptionCount(); got != 0 {
		t.Fatalf("SubscriptionCount() = %d, want 0", got)
	}
	wantBusStrings(t, "Zones()", bus.Zones(), nil)
	wantBusStrings(t, "Subscribers(zone-1)", bus.Subscribers("zone-1"), nil)
	if bus.Subscribed("zone-1", "loot") {
		t.Fatalf("Subscribed(zone-1, loot) = true, want false")
	}
	wantPending(t, "Pending()", bus.Pending(), nil)
	if got := bus.PendingCount(); got != 0 {
		t.Fatalf("PendingCount() = %d, want 0", got)
	}
	if got := bus.Depth(); got != 0 {
		t.Fatalf("Depth() = %d, want 0", got)
	}
	if view, ok := bus.OpenDelivery(); ok || view.Zone != "" {
		t.Fatalf("OpenDelivery() = %+v/%v, want no delivery", view, ok)
	}
	wantEntries(t, "Deliveries(1)", bus.Deliveries(1), nil)
	if got := bus.DeliveryCount(1); got != 0 {
		t.Fatalf("DeliveryCount(1) = %d, want 0", got)
	}
	if got := bus.DeliveryLogCount(); got != 0 {
		t.Fatalf("DeliveryLogCount() = %d, want 0", got)
	}
	if got := bus.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := bus.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := bus.LastPublish(); got != (impl.PublishReceipt{}) {
		t.Fatalf("LastPublish() = %+v, want zero", got)
	}
	if got := bus.LastDelivery(); got != (impl.DeliveryReceipt{}) {
		t.Fatalf("LastDelivery() = %+v, want zero", got)
	}
	if got := bus.LastFrame(); got != (impl.FrameReport{}) {
		t.Fatalf("LastFrame() = %+v, want zero", got)
	}
	if _, err := bus.Publish("zone-1", "loot", 1); !errors.Is(err, impl.ErrNotSubscribed) {
		t.Fatalf("Publish to an unsubscribed topic = %v, want ErrNotSubscribed", err)
	}
	if err := bus.Validate(); err != nil {
		t.Fatalf("Validate() on an empty bus: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	bus := newBus(t)
	subscribeTopic(t, bus, "zone-1", "loot")
	subscribeTopic(t, bus, "zone-1", "score")
	tight := testBusConfig()
	tight.MaxSubscriptions = 1
	if err := bus.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the subscription count = %v, want ErrConfig", err)
	}
	if err := bus.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	if err := bus.Configure(impl.Config{
		MaxSubscriptions: 4,
		MaxPending:       3,
		MaxDeliveries:    8,
		MaxDepth:         -1,
		MaxScan:          16,
	}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative depth = %v, want ErrConfig", err)
	}
	if got := bus.Config(); got != testBusConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	wide := impl.Config{MaxSubscriptions: 6, MaxPending: 5, MaxDeliveries: 10, MaxDepth: 3, MaxScan: 24}
	if err := bus.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := bus.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	subscribeTopic(t, bus, "zone-2", "loot")
	stats := bus.Stats()
	if stats.Subscribed != 3 || stats.Rejected != 3 || stats.Subscriptions != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three subscriptions and three rejections", stats)
	}
	if got := bus.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := bus.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSubscribeAndUnsubscribe(t *testing.T) {
	bus := newBus(t)
	first := subscribeTopic(t, bus, "zone-1", "loot")
	if first != (impl.SubscriptionView{Zone: "zone-1", Topic: "loot", Revision: 1}) {
		t.Fatalf("Subscribe(zone-1, loot) = %+v, want the first subscription", first)
	}
	if _, err := bus.Subscribe("zone-1", "loot"); !errors.Is(err, impl.ErrDuplicateSubscription) {
		t.Fatalf("repeated Subscribe = %v, want ErrDuplicateSubscription", err)
	}
	if _, err := bus.Subscribe("", "loot"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Subscribe with an empty zone = %v, want ErrArgument", err)
	}
	if _, err := bus.Subscribe("zone-1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Subscribe with an empty topic = %v, want ErrArgument", err)
	}
	subscribeTopic(t, bus, "zone-1", "score")
	subscribeTopic(t, bus, "zone-2", "loot")
	wantBusStrings(t, "Zones()", bus.Zones(), []string{"zone-1", "zone-2"})
	wantBusStrings(t, "Subscribers(zone-1)", bus.Subscribers("zone-1"), []string{"loot", "score"})
	wantBusStrings(t, "Subscribers(zone-2)", bus.Subscribers("zone-2"), []string{"loot"})
	wantBusStrings(t, "Subscribers(zone-9)", bus.Subscribers("zone-9"), nil)
	if !bus.Subscribed("zone-1", "score") {
		t.Fatalf("Subscribed(zone-1, score) = false, want true")
	}
	if got := bus.SubscriptionCount(); got != 3 {
		t.Fatalf("SubscriptionCount() = %d, want 3", got)
	}
	if err := bus.Unsubscribe("zone-1", "score"); err != nil {
		t.Fatalf("Unsubscribe(zone-1, score): %v", err)
	}
	if bus.Subscribed("zone-1", "score") {
		t.Fatalf("Subscribed(zone-1, score) after unsubscribe = true, want false")
	}
	wantBusStrings(t, "Subscribers(zone-1)", bus.Subscribers("zone-1"), []string{"loot"})
	if err := bus.Unsubscribe("zone-1", "score"); !errors.Is(err, impl.ErrUnknownSubscription) {
		t.Fatalf("repeated Unsubscribe = %v, want ErrUnknownSubscription", err)
	}
	if err := bus.Unsubscribe("zone-9", "loot"); !errors.Is(err, impl.ErrUnknownSubscription) {
		t.Fatalf("Unsubscribe of an unknown zone = %v, want ErrUnknownSubscription", err)
	}
	stats := bus.Stats()
	if stats.Subscribed != 3 || stats.Unsubscribed != 1 || stats.Rejected != 5 || stats.Subscriptions != 2 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want three subscriptions, one removal and five rejections", stats)
	}
	if err := bus.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPublishMergesWithinFrame(t *testing.T) {
	bus := newBus(t)
	subscribeTopic(t, bus, "zone-1", "loot")
	first := publishEvent(t, bus, "zone-1", "loot", 1)
	first.Scanned = 0
	if first != (impl.PublishReceipt{Zone: "zone-1", Topic: "loot", Value: 1, Count: 1, Frame: 1, Revision: 2}) {
		t.Fatalf("first Publish = %+v, want one pending event at revision 2", first)
	}
	second := publishEvent(t, bus, "zone-1", "loot", 2)
	second.Scanned = 0
	if second != (impl.PublishReceipt{Zone: "zone-1", Topic: "loot", Value: 2, Count: 2, Frame: 1, Revision: 3}) {
		t.Fatalf("second Publish = %+v, want the same row merged at revision 3", second)
	}
	wantPending(t, "Pending()", bus.Pending(), []impl.PendingView{
		{Zone: "zone-1", Topic: "loot", Value: 2, Count: 2, Seq: 1},
	})
	if got := bus.LastPublish(); got != (impl.PublishReceipt{Zone: "zone-1", Topic: "loot", Value: 2, Count: 2, Frame: 1, Scanned: 1, Revision: 3}) {
		t.Fatalf("LastPublish() = %+v, want the second publish", got)
	}
	report := closeFrame(t, bus)
	report.Scanned = 0
	if report != (impl.FrameReport{Frame: 1, Next: 2, Delivered: 1, Entries: 0, Revision: 4}) {
		t.Fatalf("EndFrame() = %+v, want one merged delivery at revision 4", report)
	}
	if got := bus.LastFrame(); got != (impl.FrameReport{Frame: 1, Next: 2, Delivered: 1, Entries: 0, Scanned: 1, Revision: 4}) {
		t.Fatalf("LastFrame() = %+v, want the closed frame", got)
	}
	wantEntries(t, "Deliveries(1)", bus.Deliveries(1), []impl.DeliveryEntry{
		{Frame: 1, Zone: "zone-1", Topic: "loot", Value: 2, Count: 2, Seq: 1},
	})
	if got := bus.DeliveryCount(1); got != 1 {
		t.Fatalf("DeliveryCount(1) = %d, want 1", got)
	}
	if got := bus.DeliveryLogCount(); got != 1 {
		t.Fatalf("DeliveryLogCount() = %d, want 1", got)
	}
	if got := bus.Frame(); got != 2 {
		t.Fatalf("Frame() = %d, want 2", got)
	}
	if got := bus.PendingCount(); got != 0 {
		t.Fatalf("PendingCount() = %d, want the merge index cleared", got)
	}
	stats := bus.Stats()
	if stats.Subscribed != 1 || stats.Published != 2 || stats.Suppressed != 0 || stats.Deliveries != 1 || stats.Frames != 1 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want one merged delivery over two publishes", stats)
	}
	if got := bus.Summary(); got != (impl.Summary{Subscriptions: 1, Pending: 0, Frame: 2, Deliveries: 1, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want one delivered entry", got)
	}
	if err := bus.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEndFrameDeliversEachTopicOnce(t *testing.T) {
	bus := newBus(t)
	subscribeTopic(t, bus, "zone-1", "loot")
	subscribeTopic(t, bus, "zone-1", "score")
	publishEvent(t, bus, "zone-1", "loot", 5)
	publishEvent(t, bus, "zone-1", "loot", 6)
	publishEvent(t, bus, "zone-1", "score", 7)
	publishEvent(t, bus, "zone-1", "score", 8)
	wantPending(t, "Pending()", bus.Pending(), []impl.PendingView{
		{Zone: "zone-1", Topic: "loot", Value: 6, Count: 2, Seq: 1},
		{Zone: "zone-1", Topic: "score", Value: 8, Count: 2, Seq: 3},
	})
	report := closeFrame(t, bus)
	report.Scanned = 0
	if report != (impl.FrameReport{Frame: 1, Next: 2, Delivered: 2, Entries: 0, Revision: 7}) {
		t.Fatalf("EndFrame() = %+v, want one delivery per topic at revision 7", report)
	}
	wantEntries(t, "Deliveries(1)", bus.Deliveries(1), []impl.DeliveryEntry{
		{Frame: 1, Zone: "zone-1", Topic: "loot", Value: 6, Count: 2, Seq: 1},
		{Frame: 1, Zone: "zone-1", Topic: "score", Value: 8, Count: 2, Seq: 3},
	})
	stats := bus.Stats()
	if stats.Published != 4 || stats.Deliveries != 2 || stats.Frames != 1 || stats.PendingCount != 0 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want four publishes folded into two deliveries", stats)
	}
	if got := bus.Summary(); got != (impl.Summary{Subscriptions: 2, Pending: 0, Frame: 2, Deliveries: 2, Revision: 7}) {
		t.Fatalf("Summary() = %+v, want two delivered entries", got)
	}
	if err := bus.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTwoPhaseDeliveryCommitsAndAborts(t *testing.T) {
	bus := newBus(t)
	subscribeTopic(t, bus, "zone-1", "loot")
	publishEvent(t, bus, "zone-1", "loot", 5)
	view, err := bus.BeginDelivery("zone-1", "loot")
	if err != nil {
		t.Fatalf("BeginDelivery(zone-1, loot): %v", err)
	}
	checkBusScan(t, view.Scanned, bus.Config().MaxScan)
	view.Scanned = 0
	if view != (impl.DeliveryView{Zone: "zone-1", Topic: "loot", Frame: 1, Value: 5, Count: 1, Depth: 1, Revision: 3}) {
		t.Fatalf("BeginDelivery = %+v, want the captured row at revision 3", view)
	}
	if got, ok := bus.OpenDelivery(); !ok || got != view {
		t.Fatalf("OpenDelivery() = %+v/%v, want the open window", got, ok)
	}
	if got := bus.Depth(); got != 1 {
		t.Fatalf("Depth() = %d, want 1", got)
	}
	report, err := bus.CommitDelivery("zone-1", "loot")
	if err != nil {
		t.Fatalf("CommitDelivery(zone-1, loot): %v", err)
	}
	report.Scanned = 0
	if report != (impl.DeliveryReceipt{Zone: "zone-1", Topic: "loot", Frame: 1, Value: 5, Count: 1, Delivered: true, Revision: 4}) {
		t.Fatalf("CommitDelivery = %+v, want the row delivered at revision 4", report)
	}
	if got, ok := bus.OpenDelivery(); ok || got.Zone != "" {
		t.Fatalf("OpenDelivery() after commit = %+v/%v, want no window", got, ok)
	}
	if got := bus.PendingCount(); got != 0 {
		t.Fatalf("PendingCount() after commit = %d, want the row consumed", got)
	}
	wantEntries(t, "Deliveries(1)", bus.Deliveries(1), []impl.DeliveryEntry{
		{Frame: 1, Zone: "zone-1", Topic: "loot", Value: 5, Count: 1, Seq: 1},
	})
	publishEvent(t, bus, "zone-1", "loot", 9)
	second, err := bus.BeginDelivery("zone-1", "loot")
	if err != nil {
		t.Fatalf("BeginDelivery after the commit: %v", err)
	}
	if second.Value != 9 || second.Count != 1 || second.Revision != 6 {
		t.Fatalf("second BeginDelivery = %+v, want the fresh row at revision 6", second)
	}
	aborted, err := bus.AbortDelivery("zone-1", "loot")
	if err != nil {
		t.Fatalf("AbortDelivery(zone-1, loot): %v", err)
	}
	aborted.Scanned = 0
	if aborted != (impl.DeliveryReceipt{Zone: "zone-1", Topic: "loot", Frame: 1, Value: 9, Count: 1, Aborted: true, Revision: 7}) {
		t.Fatalf("AbortDelivery = %+v, want the window aborted at revision 7", aborted)
	}
	if got := bus.PendingCount(); got != 1 {
		t.Fatalf("PendingCount() after the abort = %d, want the row kept", got)
	}
	closeFrame(t, bus)
	wantEntries(t, "Deliveries(1)", bus.Deliveries(1), []impl.DeliveryEntry{
		{Frame: 1, Zone: "zone-1", Topic: "loot", Value: 5, Count: 1, Seq: 1},
		{Frame: 1, Zone: "zone-1", Topic: "loot", Value: 9, Count: 1, Seq: 2},
	})
	stats := bus.Stats()
	if stats.Begins != 2 || stats.Commits != 1 || stats.Aborts != 1 || stats.Deliveries != 2 || stats.Frames != 1 || stats.Revision != 8 {
		t.Fatalf("Stats() = %+v, want one committed and one aborted delivery", stats)
	}
	if err := bus.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSuppressedPublishStaysInFrame(t *testing.T) {
	bus := newBus(t)
	subscribeTopic(t, bus, "zone-1", "loot")
	publishEvent(t, bus, "zone-1", "loot", 1)
	if _, err := bus.BeginDelivery("zone-1", "loot"); err != nil {
		t.Fatalf("BeginDelivery(zone-1, loot): %v", err)
	}
	suppressed := publishEvent(t, bus, "zone-1", "loot", 2)
	if !suppressed.Suppressed {
		t.Fatalf("Publish during a delivery = %+v, want it suppressed", suppressed)
	}
	if suppressed.Frame != 1 || suppressed.Value != 2 || suppressed.Revision != 4 {
		t.Fatalf("suppressed Publish = %+v, want the current frame at revision 4", suppressed)
	}
	if got := bus.Depth(); got != 1 {
		t.Fatalf("Depth() after the suppressed publish = %d, want 1", got)
	}
	if got, ok := bus.OpenDelivery(); !ok || got.Topic != "loot" {
		t.Fatalf("OpenDelivery() = %+v/%v, want the window still open", got, ok)
	}
	report, err := bus.CommitDelivery("zone-1", "loot")
	if err != nil {
		t.Fatalf("CommitDelivery(zone-1, loot): %v", err)
	}
	if !report.Delivered || report.Voided || report.Frame != 1 || report.Zone != "zone-1" || report.Topic != "loot" || report.Revision != 5 {
		t.Fatalf("CommitDelivery = %+v, want one delivered window at revision 5", report)
	}
	if got := bus.PendingCount(); got != 0 {
		t.Fatalf("PendingCount() after commit = %d, want the merged row consumed", got)
	}
	stats := bus.Stats()
	if stats.Published != 2 || stats.Suppressed != 1 || stats.Deliveries != 1 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want one suppressed publish folded into the delivery", stats)
	}
	if err := bus.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSubscriptionsAndPublishes(t *testing.T) {
	bus := newBus(t)
	if _, err := bus.Subscribe("", "loot"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Subscribe with an empty zone = %v, want ErrArgument", err)
	}
	if _, err := bus.Subscribe("zone-1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Subscribe with an empty topic = %v, want ErrArgument", err)
	}
	subscribeTopic(t, bus, "zone-1", "loot")
	if _, err := bus.Subscribe("zone-1", "loot"); !errors.Is(err, impl.ErrDuplicateSubscription) {
		t.Fatalf("repeated Subscribe = %v, want ErrDuplicateSubscription", err)
	}
	if err := bus.Unsubscribe("zone-9", "loot"); !errors.Is(err, impl.ErrUnknownSubscription) {
		t.Fatalf("Unsubscribe of an unknown zone = %v, want ErrUnknownSubscription", err)
	}
	if _, err := bus.Publish("zone-1", "score", 1); !errors.Is(err, impl.ErrNotSubscribed) {
		t.Fatalf("Publish to an unsubscribed topic = %v, want ErrNotSubscribed", err)
	}
	if _, err := bus.Publish("", "loot", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Publish with an empty zone = %v, want ErrArgument", err)
	}
	stats := bus.Stats()
	if stats.Subscribed != 1 || stats.Published != 0 || stats.Rejected != 6 || stats.PendingCount != 0 || stats.Revision != 1 {
		t.Fatalf("Stats() = %+v, want one subscription and six rejections", stats)
	}
	if got := bus.PendingCount(); got != 0 {
		t.Fatalf("PendingCount() = %d, want rejected publishes to leave it empty", got)
	}
	if err := bus.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedDeliveries(t *testing.T) {
	bus := newBus(t)
	subscribeTopic(t, bus, "zone-1", "loot")
	if _, err := bus.BeginDelivery("zone-1", "loot"); !errors.Is(err, impl.ErrNoPending) {
		t.Fatalf("BeginDelivery without a pending row = %v, want ErrNoPending", err)
	}
	if _, err := bus.CommitDelivery("zone-1", "loot"); !errors.Is(err, impl.ErrNoDelivery) {
		t.Fatalf("CommitDelivery without an open window = %v, want ErrNoDelivery", err)
	}
	if _, err := bus.AbortDelivery("zone-1", "loot"); !errors.Is(err, impl.ErrNoDelivery) {
		t.Fatalf("AbortDelivery without an open window = %v, want ErrNoDelivery", err)
	}
	publishEvent(t, bus, "zone-1", "loot", 1)
	if _, err := bus.BeginDelivery("zone-1", "loot"); err != nil {
		t.Fatalf("BeginDelivery(zone-1, loot): %v", err)
	}
	if _, err := bus.CommitDelivery("zone-1", "score"); !errors.Is(err, impl.ErrNoDelivery) {
		t.Fatalf("CommitDelivery for a different topic = %v, want ErrNoDelivery", err)
	}
	if _, err := bus.AbortDelivery("zone-1", "loot"); err != nil {
		t.Fatalf("AbortDelivery(zone-1, loot): %v", err)
	}
	stats := bus.Stats()
	if stats.Begins != 1 || stats.Aborts != 1 || stats.Rejected != 4 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want one aborted window and four rejections", stats)
	}
	depthBus := impl.NewEventMergeBus(impl.Config{MaxSubscriptions: 2, MaxPending: 2, MaxDeliveries: 4, MaxDepth: 1, MaxScan: 8})
	subscribeTopic(t, depthBus, "zone-a", "loot")
	subscribeTopic(t, depthBus, "zone-b", "loot")
	publishEvent(t, depthBus, "zone-a", "loot", 1)
	publishEvent(t, depthBus, "zone-b", "loot", 2)
	if _, err := depthBus.BeginDelivery("zone-a", "loot"); err != nil {
		t.Fatalf("BeginDelivery(zone-a, loot): %v", err)
	}
	if _, err := depthBus.BeginDelivery("zone-b", "loot"); !errors.Is(err, impl.ErrReentrancyLimit) {
		t.Fatalf("nested BeginDelivery past the depth cap = %v, want ErrReentrancyLimit", err)
	}
	if _, err := depthBus.EndFrame(); !errors.Is(err, impl.ErrDeliveryOpen) {
		t.Fatalf("EndFrame with an open window = %v, want ErrDeliveryOpen", err)
	}
	if _, err := depthBus.AbortDelivery("zone-a", "loot"); err != nil {
		t.Fatalf("AbortDelivery(zone-a, loot): %v", err)
	}
	depthStats := depthBus.Stats()
	if depthStats.Begins != 1 || depthStats.Aborts != 1 || depthStats.Rejected != 2 || depthStats.Revision != 6 {
		t.Fatalf("depth bus Stats() = %+v, want one window and two rejections", depthStats)
	}
	if err := bus.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
	if err := depthBus.Validate(); err != nil {
		t.Fatalf("depth bus Validate(): %v", err)
	}
}

func TestRejectedWritesKeepFrameAndIndex(t *testing.T) {
	bus := newBus(t)
	subscribeTopic(t, bus, "zone-1", "loot")
	publishEvent(t, bus, "zone-1", "loot", 1)
	publishEvent(t, bus, "zone-1", "loot", 2)
	if _, err := bus.Publish("zone-1", "score", 3); !errors.Is(err, impl.ErrNotSubscribed) {
		t.Fatalf("Publish to an unsubscribed topic = %v, want ErrNotSubscribed", err)
	}
	if _, err := bus.Subscribe("zone-1", "loot"); !errors.Is(err, impl.ErrDuplicateSubscription) {
		t.Fatalf("repeated Subscribe = %v, want ErrDuplicateSubscription", err)
	}
	if err := bus.Unsubscribe("zone-2", "loot"); !errors.Is(err, impl.ErrUnknownSubscription) {
		t.Fatalf("Unsubscribe of an unknown zone = %v, want ErrUnknownSubscription", err)
	}
	if _, err := bus.BeginDelivery("zone-1", "score"); !errors.Is(err, impl.ErrNoPending) {
		t.Fatalf("BeginDelivery without a pending row = %v, want ErrNoPending", err)
	}
	wantPending(t, "Pending()", bus.Pending(), []impl.PendingView{
		{Zone: "zone-1", Topic: "loot", Value: 2, Count: 2, Seq: 1},
	})
	if got := bus.Frame(); got != 1 {
		t.Fatalf("Frame() = %d, want rejected writes to leave it at 1", got)
	}
	stats := bus.Stats()
	if stats.Rejected != 4 || stats.Published != 2 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want four rejections over two accepted publishes", stats)
	}
	report := closeFrame(t, bus)
	if report.Delivered != 1 {
		t.Fatalf("EndFrame() = %+v, want the kept row delivered", report)
	}
	wantEntries(t, "Deliveries(1)", bus.Deliveries(1), []impl.DeliveryEntry{
		{Frame: 1, Zone: "zone-1", Topic: "loot", Value: 2, Count: 2, Seq: 1},
	})
	if err := bus.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSubscriptionQuotaAndPendingLimit(t *testing.T) {
	cfg := impl.Config{MaxSubscriptions: 3, MaxPending: 2, MaxDeliveries: 4, MaxDepth: 2, MaxScan: 8}
	bus := impl.NewEventMergeBus(cfg)
	subscribeTopic(t, bus, "zone-a", "loot")
	subscribeTopic(t, bus, "zone-a", "score")
	subscribeTopic(t, bus, "zone-a", "flag")
	if _, err := bus.Subscribe("zone-a", "chat"); !errors.Is(err, impl.ErrSubscriptionLimit) {
		t.Fatalf("Subscribe past the subscription cap = %v, want ErrSubscriptionLimit", err)
	}
	publishEvent(t, bus, "zone-a", "loot", 1)
	publishEvent(t, bus, "zone-a", "score", 2)
	if _, err := bus.Publish("zone-a", "flag", 3); !errors.Is(err, impl.ErrPendingLimit) {
		t.Fatalf("Publish past the pending cap = %v, want ErrPendingLimit", err)
	}
	publishEvent(t, bus, "zone-a", "loot", 4)
	publishEvent(t, bus, "zone-a", "score", 5)
	report := closeFrame(t, bus)
	if report.Delivered != 2 {
		t.Fatalf("EndFrame() = %+v, want the two within-budget topics delivered", report)
	}
	stats := bus.Stats()
	if stats.Subscribed != 3 || stats.Published != 4 || stats.Deliveries != 2 || stats.Rejected != 2 || stats.PendingCount != 0 || stats.Revision != 8 {
		t.Fatalf("Stats() = %+v, want four publishes folded into two deliveries and two rejections", stats)
	}
	if got := bus.Summary(); got != (impl.Summary{Subscriptions: 3, Pending: 0, Frame: 2, Deliveries: 2, Revision: 8}) {
		t.Fatalf("Summary() = %+v, want two delivered entries", got)
	}
	if err := bus.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanBudgetOnPublishAndFrame(t *testing.T) {
	cfg := impl.Config{MaxSubscriptions: 4, MaxPending: 4, MaxDeliveries: 8, MaxDepth: 2, MaxScan: 4}
	bus := impl.NewEventMergeBus(cfg)
	subscribeTopic(t, bus, "zone-1", "loot")
	first := publishEvent(t, bus, "zone-1", "loot", 1)
	if first.Scanned != 1 {
		t.Fatalf("Publish inspected %d entries, want 1", first.Scanned)
	}
	view, err := bus.BeginDelivery("zone-1", "loot")
	if err != nil {
		t.Fatalf("BeginDelivery(zone-1, loot): %v", err)
	}
	if view.Scanned != 1 {
		t.Fatalf("BeginDelivery inspected %d entries, want 1", view.Scanned)
	}
	commit, err := bus.CommitDelivery("zone-1", "loot")
	if err != nil {
		t.Fatalf("CommitDelivery(zone-1, loot): %v", err)
	}
	if commit.Scanned != 1 {
		t.Fatalf("CommitDelivery inspected %d entries, want 1", commit.Scanned)
	}
	publishEvent(t, bus, "zone-1", "loot", 2)
	publishEvent(t, bus, "zone-1", "loot", 3)
	report := closeFrame(t, bus)
	if report.Scanned != 1 || report.Delivered != 1 {
		t.Fatalf("EndFrame() = %+v, want one merged row inspected", report)
	}
	if got := bus.Stats().Scanned; got != report.Scanned {
		t.Fatalf("Stats().Scanned = %d, want the frame close's %d", got, report.Scanned)
	}
	compacted, err := bus.Compact()
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	checkBusScan(t, compacted.Scanned, cfg.MaxScan)
	compacted.Scanned = 0
	if compacted != (impl.CompactReport{Frame: 2, Before: 2, After: 0, Dropped: 2, Revision: 8}) {
		t.Fatalf("Compact() = %+v, want the closed frame's entry dropped at revision 8", compacted)
	}
	if got := bus.DeliveryLogCount(); got != 0 {
		t.Fatalf("DeliveryLogCount() = %d, want the compaction to clear the log", got)
	}
	wantEntries(t, "Deliveries(1)", bus.Deliveries(1), nil)
	if err := bus.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	source := newBus(t)
	subscribeTopic(t, source, "zone-1", "loot")
	publishEvent(t, source, "zone-1", "loot", 5)
	publishEvent(t, source, "zone-1", "loot", 6)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewEventMergeBus(impl.Config{MaxSubscriptions: 8, MaxPending: 6, MaxDeliveries: 12, MaxDepth: 4, MaxScan: 32})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testBusConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Frame(); got != 1 {
		t.Fatalf("Frame() after restore = %d, want 1", got)
	}
	if got := fresh.Generation(); got != 3 {
		t.Fatalf("Generation() after restore = %d, want 3", got)
	}
	if got := fresh.SubscriptionCount(); got != 1 {
		t.Fatalf("SubscriptionCount() after restore = %d, want 1", got)
	}
	wantPending(t, "Pending() after restore", fresh.Pending(), []impl.PendingView{
		{Zone: "zone-1", Topic: "loot", Value: 6, Count: 2, Seq: 1},
	})
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	report := closeFrame(t, fresh)
	report.Scanned = 0
	if report != (impl.FrameReport{Frame: 1, Next: 2, Delivered: 1, Entries: 0, Revision: 4}) {
		t.Fatalf("EndFrame() after restore = %+v, want the restored row delivered", report)
	}
	wantEntries(t, "Deliveries(1) after restore", fresh.Deliveries(1), []impl.DeliveryEntry{
		{Frame: 1, Zone: "zone-1", Topic: "loot", Value: 6, Count: 2, Seq: 1},
	})
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRejectsMalformedPayloads(t *testing.T) {
	source := newBus(t)
	subscribeTopic(t, source, "zone-1", "loot")
	publishEvent(t, source, "zone-1", "loot", 5)
	publishEvent(t, source, "zone-1", "loot", 6)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newBus(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-bus-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		wantPending(t, "Pending() after a rejected payload", fresh.Pending(), []impl.PendingView{
			{Zone: "zone-1", Topic: "loot", Value: 6, Count: 2, Seq: 1},
		})
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := fresh.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 3", got)
	}
	report := closeFrame(t, fresh)
	if report.Delivered != 1 {
		t.Fatalf("EndFrame() = %+v, want the kept row delivered", report)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelPublishesOnDistinctKeys(t *testing.T) {
	cfg := impl.Config{MaxSubscriptions: 6, MaxPending: 6, MaxDeliveries: 8, MaxDepth: 2, MaxScan: 8}
	bus := impl.NewEventMergeBus(cfg)
	const workers = 4
	for i := 0; i < workers; i++ {
		subscribeTopic(t, bus, fmt.Sprintf("zone-%d", i), "loot")
	}
	var wg sync.WaitGroup
	failures := make(chan error, workers*2)
	for i := 0; i < workers; i++ {
		for round := 0; round < 2; round++ {
			wg.Add(1)
			go func(index, round int) {
				defer wg.Done()
				if _, err := bus.Publish(fmt.Sprintf("zone-%d", index), "loot", int64(index*10+round)); err != nil {
					failures <- err
				}
			}(i, round)
		}
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel Publish: %v", err)
	}
	pending := bus.Pending()
	if len(pending) != workers {
		t.Fatalf("Pending() = %+v, want %d merged rows", pending, workers)
	}
	for i := 0; i < workers; i++ {
		row := pending[i]
		if row.Zone != fmt.Sprintf("zone-%d", i) || row.Topic != "loot" || row.Count != 2 || row.Seq != uint64(2*i+1) {
			t.Fatalf("Pending()[%d] = %+v, want the merged zone-%d row", i, row, i)
		}
	}
	report := closeFrame(t, bus)
	if report.Delivered != workers {
		t.Fatalf("EndFrame() = %+v, want one delivery per zone", report)
	}
	entries := bus.Deliveries(1)
	if len(entries) != workers {
		t.Fatalf("Deliveries(1) = %+v, want %d entries", entries, workers)
	}
	for i := 0; i < workers; i++ {
		if entries[i].Count != 2 || entries[i].Zone != fmt.Sprintf("zone-%d", i) {
			t.Fatalf("Deliveries(1)[%d] = %+v, want the merged zone-%d row", i, entries[i], i)
		}
	}
	stats := bus.Stats()
	if stats.Published != 8 || stats.Deliveries != 4 || stats.Frames != 1 || stats.PendingCount != 0 || stats.Revision != 13 {
		t.Fatalf("Stats() = %+v, want eight parallel publishes folded into four deliveries", stats)
	}
	if err := bus.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
