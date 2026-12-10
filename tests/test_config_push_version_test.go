package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-config-push-version"
)

func testPublisherConfig() impl.Config {
	return impl.Config{MaxSubscribers: 6, MaxContent: 32, MaxScan: 32}
}

func newPublisher(t *testing.T) *impl.ConfigPushVersion {
	t.Helper()
	return impl.NewConfigPushVersion(testPublisherConfig())
}

func publishVersion(t *testing.T, publisher *impl.ConfigPushVersion, content string) impl.PublishReceipt {
	t.Helper()
	before := publisher.Generation()
	receipt, err := publisher.Publish(content)
	if err != nil {
		t.Fatalf("Publish(%q): %v", content, err)
	}
	if receipt.Revision != before+1 || publisher.Generation() != receipt.Revision {
		t.Fatalf("Publish(%q) revision = %d, generation = %d, want %d", content, receipt.Revision, publisher.Generation(), before+1)
	}
	checkPublisherScan(t, receipt.Scanned, publisher.Config().MaxScan)
	return receipt
}

func subscribeName(t *testing.T, publisher *impl.ConfigPushVersion, name string) impl.SubscriberView {
	t.Helper()
	before := publisher.Generation()
	view, err := publisher.Subscribe(name)
	if err != nil {
		t.Fatalf("Subscribe(%s): %v", name, err)
	}
	if view.Revision != before+1 || publisher.Generation() != view.Revision {
		t.Fatalf("Subscribe(%s) revision = %d, generation = %d, want %d", name, view.Revision, publisher.Generation(), before+1)
	}
	return view
}

func subscribeAtVersion(t *testing.T, publisher *impl.ConfigPushVersion, name string, version int) impl.SubscriberView {
	t.Helper()
	before := publisher.Generation()
	view, err := publisher.SubscribeAt(name, version)
	if err != nil {
		t.Fatalf("SubscribeAt(%s, %d): %v", name, version, err)
	}
	if view.Revision != before+1 || publisher.Generation() != view.Revision {
		t.Fatalf("SubscribeAt(%s, %d) revision = %d, generation = %d, want %d", name, version, view.Revision, publisher.Generation(), before+1)
	}
	return view
}

func setRetention(t *testing.T, publisher *impl.ConfigPushVersion, limit int) impl.RetentionView {
	t.Helper()
	before := publisher.Generation()
	view, err := publisher.SetRetention(limit)
	if err != nil {
		t.Fatalf("SetRetention(%d): %v", limit, err)
	}
	if view.Revision != before+1 || publisher.Generation() != view.Revision {
		t.Fatalf("SetRetention(%d) revision = %d, generation = %d, want %d", limit, view.Revision, publisher.Generation(), before+1)
	}
	return view
}

func pruneVersions(t *testing.T, publisher *impl.ConfigPushVersion) impl.PruneReport {
	t.Helper()
	report, err := publisher.Prune()
	if err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if report.Revision != publisher.Generation() {
		t.Fatalf("Prune revision = %d, generation = %d", report.Revision, publisher.Generation())
	}
	checkPublisherScan(t, report.Scanned, publisher.Config().MaxScan)
	return report
}

func checkPublisherScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func wantNoPublisherErr(t *testing.T, err error, what string) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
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

func wantVersions(t *testing.T, publisher *impl.ConfigPushVersion, want []int) {
	t.Helper()
	views := publisher.Versions()
	if len(views) != len(want) {
		t.Fatalf("Versions() has %d entries, want %d", len(views), len(want))
	}
	for index, version := range want {
		if views[index].Version != version {
			t.Fatalf("Versions()[%d] = %d, want %d", index, views[index].Version, version)
		}
	}
}

func TestNewPublisherReportsEmptyState(t *testing.T) {
	publisher := impl.NewConfigPushVersion(testPublisherConfig())
	if got := publisher.Config(); got != testPublisherConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testPublisherConfig())
	}
	if got := publisher.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := publisher.Retention(); got != 8 {
		t.Fatalf("Retention() = %d, want the default of 8", got)
	}
	if view, ok := publisher.Current(); ok || view.Version != 0 {
		t.Fatalf("Current() = %+v/%v, want no version", view, ok)
	}
	if view, ok := publisher.Version(1); ok || view.Version != 0 {
		t.Fatalf("Version(1) = %+v/%v, want no version", view, ok)
	}
	if got := publisher.Versions(); len(got) != 0 {
		t.Fatalf("Versions() = %v, want none", got)
	}
	if got := publisher.VersionCount(); got != 0 {
		t.Fatalf("VersionCount() = %d, want 0", got)
	}
	if view, ok := publisher.Subscriber("alice"); ok || view.Name != "" {
		t.Fatalf("Subscriber(alice) = %+v/%v, want an unknown subscriber", view, ok)
	}
	if got := publisher.Subscribers(); len(got) != 0 {
		t.Fatalf("Subscribers() = %v, want none", got)
	}
	if got := publisher.SubscriberCount(); got != 0 {
		t.Fatalf("SubscriberCount() = %d, want 0", got)
	}
	if got := publisher.SubscribersAt(1); len(got) != 0 {
		t.Fatalf("SubscribersAt(1) = %v, want none", got)
	}
	if got := publisher.Summary(); got != (impl.Summary{Limit: 8}) {
		t.Fatalf("Summary() = %+v, want an empty publisher with the default limit", got)
	}
	stats := publisher.Stats()
	if stats.Published != 0 || stats.Pruned != 0 || stats.Subscribed != 0 || stats.Versions != 0 ||
		stats.Subscribers != 0 || stats.Revision != 0 {
		t.Fatalf("Stats() = %+v, want zero counters", stats)
	}
	if got := publisher.LastPublish(); got != (impl.PublishReceipt{}) {
		t.Fatalf("LastPublish() = %+v, want zero", got)
	}
	if got := publisher.LastRetention(); got != (impl.RetentionView{}) {
		t.Fatalf("LastRetention() = %+v, want zero", got)
	}
	if got := publisher.LastPrune(); got != (impl.PruneReport{}) {
		t.Fatalf("LastPrune() = %+v, want zero", got)
	}
	if got := publisher.LastSubscribe(); got != (impl.SubscriberView{}) {
		t.Fatalf("LastSubscribe() = %+v, want zero", got)
	}
	if err := publisher.Validate(); err != nil {
		t.Fatalf("Validate() on an empty publisher: %v", err)
	}
}

func TestConfigureBounds(t *testing.T) {
	publisher := newPublisher(t)
	base := testPublisherConfig()
	for _, bad := range []impl.Config{
		{MaxSubscribers: 0, MaxContent: 32, MaxScan: 32},
		{MaxSubscribers: 6, MaxContent: 0, MaxScan: 32},
		{MaxSubscribers: 6, MaxContent: 32, MaxScan: 0},
		{MaxSubscribers: -1, MaxContent: 32, MaxScan: 32},
	} {
		if err := publisher.Configure(bad); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", bad, err)
		}
	}
	if got := publisher.Config(); got != base {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, base)
	}
	wide := impl.Config{MaxSubscribers: 9, MaxContent: 64, MaxScan: 40}
	before := publisher.Generation()
	wantNoPublisherErr(t, publisher.Configure(wide), "Configure(wide)")
	if publisher.Generation() != before+1 {
		t.Fatalf("Generation() after an accepted configure = %d, want %d", publisher.Generation(), before+1)
	}
	if got := publisher.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	publishVersion(t, publisher, "a")
	subscribeName(t, publisher, "alice")
	subscribeName(t, publisher, "bob")
	tight := impl.Config{MaxSubscribers: 1, MaxContent: 64, MaxScan: 40}
	if err := publisher.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the subscriber count = %v, want ErrConfig", err)
	}
	if got := publisher.Config(); got != wide {
		t.Fatalf("Config() after the rejected tightening = %+v, want %+v", got, wide)
	}
	if err := publisher.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRetentionShrinkKeepsHistoryUntilNextPublish(t *testing.T) {
	publisher := newPublisher(t)
	for _, content := range []string{"v1", "v2", "v3", "v4", "v5"} {
		publishVersion(t, publisher, content)
	}
	if got := publisher.Retention(); got != 8 {
		t.Fatalf("Retention() = %d, want the default of 8", got)
	}
	view := setRetention(t, publisher, 3)
	if view != (impl.RetentionView{Limit: 3, Retained: 5, Pending: 2, Revision: 6}) {
		t.Fatalf("SetRetention(3) = %+v, want five versions held with two pending", view)
	}
	if got := publisher.LastRetention(); got != view {
		t.Fatalf("LastRetention() = %+v, want %+v", got, view)
	}
	if got := publisher.VersionCount(); got != 5 {
		t.Fatalf("VersionCount() after the retention change = %d, want the history kept at 5", got)
	}
	if _, err := publisher.SetRetention(0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SetRetention(0) = %v, want ErrArgument", err)
	}
	receipt := publishVersion(t, publisher, "v6")
	if receipt != (impl.PublishReceipt{
		Version: 6, Content: "v6", Retained: 3, Pruned: 3, Scanned: receipt.Scanned, Revision: 7,
	}) {
		t.Fatalf("Publish(v6) = %+v, want the history trimmed to three at revision 7", receipt)
	}
	wantVersions(t, publisher, []int{4, 5, 6})
	if view, ok := publisher.Current(); !ok || view.Version != 6 || !view.Current {
		t.Fatalf("Current() = %+v/%v, want version 6", view, ok)
	}
	if view, ok := publisher.Version(1); ok || view.Version != 0 {
		t.Fatalf("Version(1) = %+v/%v, want the pruned version gone", view, ok)
	}
	if got := publisher.Summary(); got != (impl.Summary{Versions: 3, Current: 6, Limit: 3, Revision: 7}) {
		t.Fatalf("Summary() = %+v, want three retained versions", got)
	}
	stats := publisher.Stats()
	if stats.Published != 6 || stats.Pruned != 3 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want six publications and three pruned versions", stats)
	}
	if err := publisher.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPublishVersionsAndViews(t *testing.T) {
	publisher := newPublisher(t)
	first := publishVersion(t, publisher, "a")
	if first.Version != 1 || first.Retained != 1 || first.Pruned != 0 || first.Revision != 1 {
		t.Fatalf("Publish(a) = %+v, want version 1", first)
	}
	publishVersion(t, publisher, "b")
	third := publishVersion(t, publisher, "c")
	if third.Version != 3 || third.Retained != 3 || third.Revision != 3 {
		t.Fatalf("Publish(c) = %+v, want version 3 at revision 3", third)
	}
	if view, ok := publisher.Current(); !ok || view != (impl.VersionView{
		Version: 3, Content: "c", Current: true, Revision: 3,
	}) {
		t.Fatalf("Current() = %+v/%v, want version 3", view, ok)
	}
	if view, ok := publisher.Version(2); !ok || view != (impl.VersionView{
		Version: 2, Content: "b", Revision: 2,
	}) {
		t.Fatalf("Version(2) = %+v/%v, want version 2", view, ok)
	}
	want := []impl.VersionView{
		{Version: 1, Content: "a", Revision: 1},
		{Version: 2, Content: "b", Revision: 2},
		{Version: 3, Content: "c", Current: true, Revision: 3},
	}
	if got := publisher.Versions(); !slices.Equal(got, want) {
		t.Fatalf("Versions() = %+v, want %+v", got, want)
	}
	if view, ok := publisher.Version(0); ok || view.Version != 0 {
		t.Fatalf("Version(0) = %+v/%v, want no version", view, ok)
	}
	if view, ok := publisher.Version(4); ok || view.Version != 0 {
		t.Fatalf("Version(4) = %+v/%v, want no version", view, ok)
	}
	if got := publisher.VersionCount(); got != 3 {
		t.Fatalf("VersionCount() = %d, want 3", got)
	}
	if _, err := publisher.Publish(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Publish with empty content = %v, want ErrArgument", err)
	}
	long := "012345678901234567890123456789012345"
	if _, err := publisher.Publish(long); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Publish with oversized content = %v, want ErrArgument", err)
	}
	if got := publisher.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if err := publisher.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSubscribeFollowsCurrentVersion(t *testing.T) {
	publisher := newPublisher(t)
	publishVersion(t, publisher, "v1")
	alice := subscribeName(t, publisher, "alice")
	if alice != (impl.SubscriberView{Name: "alice", Effective: 1, Revision: 2}) {
		t.Fatalf("Subscribe(alice) = %+v, want the follower on version 1", alice)
	}
	if got := publisher.LastSubscribe(); got != alice {
		t.Fatalf("LastSubscribe() = %+v, want %+v", got, alice)
	}
	publishVersion(t, publisher, "v2")
	if view, ok := publisher.Subscriber("alice"); !ok || view != (impl.SubscriberView{
		Name: "alice", Effective: 2, Revision: 3,
	}) {
		t.Fatalf("Subscriber(alice) = %+v/%v, want the follower moved to version 2", view, ok)
	}
	subscribeName(t, publisher, "bob")
	wantStrings(t, "SubscribersAt(2)", publisher.SubscribersAt(2), []string{"alice", "bob"})
	if got := publisher.SubscribersAt(1); len(got) != 0 {
		t.Fatalf("SubscribersAt(1) = %v, want none", got)
	}
	publishVersion(t, publisher, "v3")
	if view, ok := publisher.Subscriber("alice"); !ok || view.Effective != 3 || view.Revision != 5 {
		t.Fatalf("Subscriber(alice) after the third publication = %+v/%v, want version 3", view, ok)
	}
	if view, ok := publisher.Version(3); !ok || view.Subscribers != 2 {
		t.Fatalf("Version(3) = %+v/%v, want two subscribers", view, ok)
	}
	wantStrings(t, "Subscribers()", publisher.Subscribers(), []string{"alice", "bob"})
	if got := publisher.SubscriberCount(); got != 2 {
		t.Fatalf("SubscriberCount() = %d, want 2", got)
	}
	if _, err := publisher.Subscribe("alice"); !errors.Is(err, impl.ErrDuplicateSubscriber) {
		t.Fatalf("repeated Subscribe = %v, want ErrDuplicateSubscriber", err)
	}
	if got := publisher.Stats().Subscribed; got != 2 {
		t.Fatalf("Stats().Subscribed = %d, want 2", got)
	}
	if err := publisher.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSubscribeAtPinsOneVersion(t *testing.T) {
	publisher := newPublisher(t)
	publishVersion(t, publisher, "v1")
	publishVersion(t, publisher, "v2")
	publishVersion(t, publisher, "v3")
	carol := subscribeAtVersion(t, publisher, "carol", 2)
	if carol != (impl.SubscriberView{Name: "carol", Pinned: 2, Effective: 2, Revision: 4}) {
		t.Fatalf("SubscribeAt(carol, 2) = %+v, want the version 2 pin", carol)
	}
	wantStrings(t, "SubscribersAt(2)", publisher.SubscribersAt(2), []string{"carol"})
	publishVersion(t, publisher, "v4")
	if view, ok := publisher.Subscriber("carol"); !ok || view != carol {
		t.Fatalf("Subscriber(carol) after a publication = %+v/%v, want the pin unchanged", view, ok)
	}
	if got := publisher.SubscribersAt(4); len(got) != 0 {
		t.Fatalf("SubscribersAt(4) = %v, want none", got)
	}
	subscribeAtVersion(t, publisher, "dave", 4)
	if _, err := publisher.SubscribeAt("eve", 9); !errors.Is(err, impl.ErrUnknownVersion) {
		t.Fatalf("SubscribeAt with an unknown version = %v, want ErrUnknownVersion", err)
	}
	if _, err := publisher.SubscribeAt("", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SubscribeAt with an empty name = %v, want ErrArgument", err)
	}
	if view, ok := publisher.Version(2); !ok || view.Subscribers != 1 {
		t.Fatalf("Version(2) = %+v/%v, want one pinned subscriber", view, ok)
	}
	if view, ok := publisher.Version(4); !ok || view.Subscribers != 1 {
		t.Fatalf("Version(4) = %+v/%v, want one pinned subscriber", view, ok)
	}
	if got := publisher.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if err := publisher.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPruneTrimsHistoryForFollowers(t *testing.T) {
	publisher := newPublisher(t)
	for _, content := range []string{"v1", "v2", "v3", "v4"} {
		publishVersion(t, publisher, content)
	}
	subscribeName(t, publisher, "alice")
	subscribeName(t, publisher, "bob")
	setRetention(t, publisher, 2)
	report := pruneVersions(t, publisher)
	if report != (impl.PruneReport{
		Limit: 2, Before: 4, After: 2, Pruned: 2, Moved: 0, Scanned: report.Scanned, Revision: 8,
	}) {
		t.Fatalf("Prune() = %+v, want two versions trimmed at revision 8", report)
	}
	wantVersions(t, publisher, []int{3, 4})
	if view, ok := publisher.Subscriber("alice"); !ok || view != (impl.SubscriberView{
		Name: "alice", Effective: 4, Revision: 8,
	}) {
		t.Fatalf("Subscriber(alice) = %+v/%v, want the follower on version 4", view, ok)
	}
	receipt := publishVersion(t, publisher, "v5")
	if receipt.Pruned != 1 || receipt.Retained != 2 || receipt.Moved != 0 {
		t.Fatalf("Publish(v5) = %+v, want one version trimmed", receipt)
	}
	wantVersions(t, publisher, []int{4, 5})
	if view, ok := publisher.Subscriber("bob"); !ok || view.Effective != 5 || view.Revision != 9 {
		t.Fatalf("Subscriber(bob) = %+v/%v, want the follower on version 5", view, ok)
	}
	stats := publisher.Stats()
	if stats.Published != 5 || stats.Pruned != 3 || stats.Repointed != 0 {
		t.Fatalf("Stats() = %+v, want five publications and three pruned versions", stats)
	}
	if got := publisher.Summary(); got != (impl.Summary{
		Versions: 2, Current: 5, Limit: 2, Subscribers: 2, Revision: 9,
	}) {
		t.Fatalf("Summary() = %+v, want two versions and two followers", got)
	}
	if err := publisher.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedPublications(t *testing.T) {
	publisher := newPublisher(t)
	if _, err := publisher.Publish(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Publish with empty content = %v, want ErrArgument", err)
	}
	long := "012345678901234567890123456789012345"
	if _, err := publisher.Publish(long); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Publish with oversized content = %v, want ErrArgument", err)
	}
	publishVersion(t, publisher, "ok")
	if _, err := publisher.SetRetention(0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SetRetention(0) = %v, want ErrArgument", err)
	}
	if _, err := publisher.SetRetention(-1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SetRetention(-1) = %v, want ErrArgument", err)
	}
	if got := publisher.VersionCount(); got != 1 {
		t.Fatalf("VersionCount() after rejected writes = %d, want 1", got)
	}
	if got := publisher.Generation(); got != 1 {
		t.Fatalf("Generation() after rejected writes = %d, want 1", got)
	}
	if got := publisher.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if err := publisher.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectSubscriptionsAndPrunedPins(t *testing.T) {
	publisher := newPublisher(t)
	publishVersion(t, publisher, "v1")
	publishVersion(t, publisher, "v2")
	if _, err := publisher.Subscribe(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Subscribe with an empty name = %v, want ErrArgument", err)
	}
	subscribeName(t, publisher, "alice")
	if _, err := publisher.Subscribe("alice"); !errors.Is(err, impl.ErrDuplicateSubscriber) {
		t.Fatalf("repeated Subscribe = %v, want ErrDuplicateSubscriber", err)
	}
	if _, err := publisher.SubscribeAt("bob", 9); !errors.Is(err, impl.ErrUnknownVersion) {
		t.Fatalf("SubscribeAt with an unknown version = %v, want ErrUnknownVersion", err)
	}
	setRetention(t, publisher, 1)
	publishVersion(t, publisher, "v3")
	if view, ok := publisher.Version(1); ok || view.Version != 0 {
		t.Fatalf("Version(1) after trimming = %+v/%v, want the version gone", view, ok)
	}
	if _, err := publisher.SubscribeAt("carol", 1); !errors.Is(err, impl.ErrUnknownVersion) {
		t.Fatalf("SubscribeAt with a pruned version = %v, want ErrUnknownVersion", err)
	}
	if got := publisher.SubscribersAt(1); len(got) != 0 {
		t.Fatalf("SubscribersAt(1) = %v, want none", got)
	}
	if view, ok := publisher.Subscriber("alice"); !ok || view.Effective != 3 {
		t.Fatalf("Subscriber(alice) = %+v/%v, want the follower on version 3", view, ok)
	}
	if got := publisher.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if got := publisher.Summary(); got != (impl.Summary{
		Versions: 1, Current: 3, Limit: 1, Subscribers: 1, Revision: 5,
	}) {
		t.Fatalf("Summary() = %+v, want one version and one subscriber", got)
	}
	if err := publisher.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRetentionPendingAndRepeatedPrune(t *testing.T) {
	publisher := newPublisher(t)
	for index := 0; index < 6; index++ {
		publishVersion(t, publisher, "cfg")
	}
	view := setRetention(t, publisher, 2)
	if view != (impl.RetentionView{Limit: 2, Retained: 6, Pending: 4, Revision: 7}) {
		t.Fatalf("SetRetention(2) = %+v, want four pending versions", view)
	}
	report := pruneVersions(t, publisher)
	if report.Pruned != 4 || report.After != 2 || report.Revision != 8 {
		t.Fatalf("Prune() = %+v, want four versions trimmed at revision 8", report)
	}
	again := pruneVersions(t, publisher)
	if again.Pruned != 0 || again.Revision != 8 {
		t.Fatalf("repeated Prune() = %+v, want no change and no revision bump", again)
	}
	if got := publisher.VersionCount(); got != 2 {
		t.Fatalf("VersionCount() = %d, want 2", got)
	}
	setRetention(t, publisher, 2)
	receipt := publishVersion(t, publisher, "new")
	if receipt.Pruned != 1 || receipt.Retained != 2 || receipt.Version != 7 || receipt.Revision != 10 {
		t.Fatalf("Publish(new) = %+v, want one version trimmed", receipt)
	}
	stats := publisher.Stats()
	if stats.Published != 7 || stats.Pruned != 5 {
		t.Fatalf("Stats() = %+v, want seven publications and five pruned versions", stats)
	}
	if got := publisher.Summary(); got != (impl.Summary{Versions: 2, Current: 7, Limit: 2, Revision: 10}) {
		t.Fatalf("Summary() = %+v, want the newest two versions", got)
	}
	if err := publisher.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSubscriberBudget(t *testing.T) {
	cfg := impl.Config{MaxSubscribers: 3, MaxContent: 32, MaxScan: 16}
	publisher := impl.NewConfigPushVersion(cfg)
	publishVersion(t, publisher, "v1")
	subscribeName(t, publisher, "a")
	subscribeName(t, publisher, "b")
	subscribeName(t, publisher, "c")
	if _, err := publisher.Subscribe("d"); !errors.Is(err, impl.ErrSubscriberLimit) {
		t.Fatalf("Subscribe past the subscriber budget = %v, want ErrSubscriberLimit", err)
	}
	if _, err := publisher.Subscribe("a"); !errors.Is(err, impl.ErrDuplicateSubscriber) {
		t.Fatalf("repeated Subscribe = %v, want ErrDuplicateSubscriber", err)
	}
	if got := publisher.SubscriberCount(); got != 3 {
		t.Fatalf("SubscriberCount() = %d, want 3", got)
	}
	if got := len(publisher.SubscribersAt(1)); got != 3 {
		t.Fatalf("SubscribersAt(1) has %d entries, want 3", got)
	}
	if got := publisher.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if got := publisher.Summary(); got != (impl.Summary{
		Versions: 1, Current: 1, Limit: 8, Subscribers: 3, Revision: 4,
	}) {
		t.Fatalf("Summary() = %+v, want one version and three subscribers", got)
	}
	if err := publisher.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRetainedHistoryNeverExceedsLimit(t *testing.T) {
	publisher := newPublisher(t)
	for index := 0; index < 5; index++ {
		publishVersion(t, publisher, "cfg")
	}
	if got := publisher.VersionCount(); got != 5 {
		t.Fatalf("VersionCount() = %d, want 5", got)
	}
	setRetention(t, publisher, 3)
	receipt := publishVersion(t, publisher, "six")
	if receipt.Retained != 3 || receipt.Pruned != 3 {
		t.Fatalf("Publish(six) = %+v, want the history trimmed to three", receipt)
	}
	wantVersions(t, publisher, []int{4, 5, 6})
	setRetention(t, publisher, 1)
	report := pruneVersions(t, publisher)
	if report.Pruned != 2 || report.After != 1 {
		t.Fatalf("Prune() = %+v, want the history trimmed to one", report)
	}
	if view, ok := publisher.Current(); !ok || view.Version != 6 {
		t.Fatalf("Current() = %+v/%v, want the newest version kept", view, ok)
	}
	if got := publisher.VersionCount(); got != 1 {
		t.Fatalf("VersionCount() = %d, want 1", got)
	}
	stats := publisher.Stats()
	if stats.Published != 6 || stats.Pruned != 5 || stats.Pruned < 0 {
		t.Fatalf("Stats() = %+v, want five pruned versions", stats)
	}
	if err := publisher.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsVersionsAndSubscribers(t *testing.T) {
	source := newPublisher(t)
	publishVersion(t, source, "v1")
	publishVersion(t, source, "v2")
	publishVersion(t, source, "v3")
	subscribeName(t, source, "alice")
	subscribeAtVersion(t, source, "bob", 2)
	setRetention(t, source, 3)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewConfigPushVersion(impl.Config{MaxSubscribers: 9, MaxContent: 64, MaxScan: 90})
	wantNoPublisherErr(t, fresh.Restore(data), "Restore")
	if got := fresh.Config(); got != testPublisherConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testPublisherConfig())
	}
	if got := fresh.Generation(); got != 6 {
		t.Fatalf("Generation() after restore = %d, want 6", got)
	}
	if got := fresh.Retention(); got != 3 {
		t.Fatalf("Retention() after restore = %d, want 3", got)
	}
	wantVersions(t, fresh, []int{1, 2, 3})
	if view, ok := fresh.Current(); !ok || view != (impl.VersionView{
		Version: 3, Content: "v3", Current: true, Subscribers: 1, Revision: 3,
	}) {
		t.Fatalf("Current() after restore = %+v/%v, want version 3", view, ok)
	}
	if view, ok := fresh.Subscriber("alice"); !ok || view != (impl.SubscriberView{
		Name: "alice", Effective: 3, Revision: 4,
	}) {
		t.Fatalf("Subscriber(alice) after restore = %+v/%v, want the follower", view, ok)
	}
	if view, ok := fresh.Subscriber("bob"); !ok || view != (impl.SubscriberView{
		Name: "bob", Pinned: 2, Effective: 2, Revision: 5,
	}) {
		t.Fatalf("Subscriber(bob) after restore = %+v/%v, want the version 2 pin", view, ok)
	}
	wantStrings(t, "SubscribersAt(2)", fresh.SubscribersAt(2), []string{"bob"})
	wantStrings(t, "SubscribersAt(3)", fresh.SubscribersAt(3), []string{"alice"})
	if got := fresh.Summary(); got != (impl.Summary{
		Versions: 3, Current: 3, Limit: 3, Subscribers: 2, Revision: 6,
	}) {
		t.Fatalf("Summary() after restore = %+v, want three versions over two subscribers", got)
	}
	stats := fresh.Stats()
	if stats.Published != 3 || stats.Subscribed != 2 || stats.Restores != 1 || stats.Versions != 3 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	receipt := publishVersion(t, fresh, "v4")
	if receipt.Version != 4 || receipt.Pruned != 1 || receipt.Retained != 3 || receipt.Revision != 7 {
		t.Fatalf("Publish after restore = %+v, want the oldest version trimmed at revision 7", receipt)
	}
	wantVersions(t, fresh, []int{2, 3, 4})
	if view, ok := fresh.Subscriber("alice"); !ok || view.Effective != 4 || view.Revision != 7 {
		t.Fatalf("Subscriber(alice) after the publication = %+v/%v, want version 4", view, ok)
	}
	if view, ok := fresh.Subscriber("bob"); !ok || view.Effective != 2 || view.Moved {
		t.Fatalf("Subscriber(bob) after the publication = %+v/%v, want the retained pin", view, ok)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsBadPayloadAtomically(t *testing.T) {
	source := newPublisher(t)
	publishVersion(t, source, "v1")
	publishVersion(t, source, "v2")
	subscribeName(t, source, "alice")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newPublisher(t)
	wantNoPublisherErr(t, fresh.Restore(data), "Restore")
	beforeSummary := fresh.Summary()
	beforeGeneration := fresh.Generation()
	beforeRetention := fresh.Retention()
	beforeVersions := fresh.Versions()
	beforeSubscriber, _ := fresh.Subscriber("alice")
	for _, payload := range [][]byte{nil, []byte("not-a-publisher-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore of a %d byte payload = %v, want ErrSnapshot", len(payload), err)
		}
		if got := fresh.Summary(); got != beforeSummary {
			t.Fatalf("Summary() after a rejected payload = %+v, want %+v", got, beforeSummary)
		}
		if got := fresh.Generation(); got != beforeGeneration {
			t.Fatalf("Generation() after a rejected payload = %d, want %d", got, beforeGeneration)
		}
		if got := fresh.Retention(); got != beforeRetention {
			t.Fatalf("Retention() after a rejected payload = %d, want %d", got, beforeRetention)
		}
		if got := fresh.Versions(); !slices.Equal(got, beforeVersions) {
			t.Fatalf("Versions() after a rejected payload = %+v, want %+v", got, beforeVersions)
		}
		if got, ok := fresh.Subscriber("alice"); !ok || got != beforeSubscriber {
			t.Fatalf("Subscriber(alice) after a rejected payload = %+v/%v, want %+v", got, ok, beforeSubscriber)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelSubscriptionsOnDistinctNames(t *testing.T) {
	publisher := newPublisher(t)
	publishVersion(t, publisher, "v1")
	names := []string{"s1", "s2", "s3", "s4", "s5", "s6"}
	var wg sync.WaitGroup
	views := make(chan impl.SubscriberView, len(names))
	failures := make(chan error, len(names))
	for _, name := range names {
		wg.Add(1)
		go func(subscriber string) {
			defer wg.Done()
			view, err := publisher.Subscribe(subscriber)
			if err != nil {
				failures <- err
				return
			}
			views <- view
		}(name)
	}
	wg.Wait()
	close(failures)
	close(views)
	for err := range failures {
		t.Fatalf("Subscribe: %v", err)
	}
	seen := make(map[string]struct{}, len(names))
	for view := range views {
		if _, ok := seen[view.Name]; ok {
			t.Fatalf("subscriber %s was registered twice", view.Name)
		}
		seen[view.Name] = struct{}{}
	}
	if len(seen) != len(names) {
		t.Fatalf("registered %d distinct subscribers, want %d", len(seen), len(names))
	}
	if got := publisher.SubscriberCount(); got != 6 {
		t.Fatalf("SubscriberCount() = %d, want 6", got)
	}
	if got := len(publisher.SubscribersAt(1)); got != 6 {
		t.Fatalf("SubscribersAt(1) has %d entries, want 6", got)
	}
	stats := publisher.Stats()
	if stats.Subscribed != 6 || stats.Rejected != 0 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want six subscriptions at revision 7", stats)
	}
	if got := publisher.Summary(); got != (impl.Summary{
		Versions: 1, Current: 1, Limit: 8, Subscribers: 6, Revision: 7,
	}) {
		t.Fatalf("Summary() = %+v, want six subscribers on the only version", got)
	}
	if err := publisher.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
