package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-packet-fragment-reassembly"
)

func testReassemblyConfig() impl.Config {
	return impl.Config{
		MaxMessages:  6,
		MaxFragments: 4,
		MaxPending:   4,
		MaxDelivered: 6,
		MaxScan:      32,
	}
}

func newReassembly(t *testing.T) *impl.FragmentReassembly {
	t.Helper()
	return impl.NewFragmentReassembly(testReassemblyConfig())
}

func beginMessage(t *testing.T, table *impl.FragmentReassembly, message string, count int) impl.MessageView {
	t.Helper()
	view, err := table.Begin(message, count)
	if err != nil {
		t.Fatalf("Begin(%s, %d): %v", message, count, err)
	}
	return view
}

func pushFragment(t *testing.T, table *impl.FragmentReassembly, message string, index int) impl.PushReceipt {
	t.Helper()
	receipt, err := table.Push(message, index)
	if err != nil {
		t.Fatalf("Push(%s, %d): %v", message, index, err)
	}
	checkReassemblyScan(t, receipt.Scanned, table.Config().MaxScan)
	return receipt
}

func beginDelivery(t *testing.T, table *impl.FragmentReassembly, message string) impl.DeliveryPlan {
	t.Helper()
	plan, err := table.BeginDeliver(message)
	if err != nil {
		t.Fatalf("BeginDeliver(%s): %v", message, err)
	}
	checkReassemblyScan(t, plan.Scanned, table.Config().MaxScan)
	return plan
}

func commitDelivery(t *testing.T, table *impl.FragmentReassembly, id, generation uint64) impl.DeliveryReceipt {
	t.Helper()
	receipt, err := table.CommitDeliver(id, generation)
	if err != nil {
		t.Fatalf("CommitDeliver(%d, %d): %v", id, generation, err)
	}
	checkReassemblyScan(t, receipt.Scanned, table.Config().MaxScan)
	return receipt
}

func abortDelivery(t *testing.T, table *impl.FragmentReassembly, id uint64) impl.DeliveryReceipt {
	t.Helper()
	receipt, err := table.AbortDeliver(id)
	if err != nil {
		t.Fatalf("AbortDeliver(%d): %v", id, err)
	}
	checkReassemblyScan(t, receipt.Scanned, table.Config().MaxScan)
	return receipt
}

func expireMessage(t *testing.T, table *impl.FragmentReassembly, message string) impl.ExpireReport {
	t.Helper()
	report, err := table.Expire(message)
	if err != nil {
		t.Fatalf("Expire(%s): %v", message, err)
	}
	checkReassemblyScan(t, report.Scanned, table.Config().MaxScan)
	return report
}

func checkReassemblyScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d fragments, want between 1 and %d", scanned, max)
	}
}

func wantInts(t *testing.T, what string, got, want []int) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewReassemblyReportsEmptyState(t *testing.T) {
	table := impl.NewFragmentReassembly(testReassemblyConfig())
	if got := table.Config(); got != testReassemblyConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testReassemblyConfig())
	}
	if got := table.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := table.MessageCount(); got != 0 {
		t.Fatalf("MessageCount() = %d, want 0", got)
	}
	if got := table.Messages(); len(got) != 0 {
		t.Fatalf("Messages() = %v, want none", got)
	}
	if got := table.BufferedFragments(); got != 0 {
		t.Fatalf("BufferedFragments() = %d, want 0", got)
	}
	if got := table.PendingDeliveries(); len(got) != 0 {
		t.Fatalf("PendingDeliveries() = %+v, want none", got)
	}
	if got := table.DeliveredCount(); got != 0 {
		t.Fatalf("DeliveredCount() = %d, want 0", got)
	}
	if got := table.DeliveredMessages(); len(got) != 0 {
		t.Fatalf("DeliveredMessages() = %v, want none", got)
	}
	if view, ok := table.Message("msg-1"); ok || view.Message != "" {
		t.Fatalf("Message(msg-1) = %+v/%v, want none", view, ok)
	}
	if view, ok := table.Delivered("msg-1"); ok || view.Message != "" {
		t.Fatalf("Delivered(msg-1) = %+v/%v, want none", view, ok)
	}
	if got := table.Fragments("msg-1"); len(got) != 0 {
		t.Fatalf("Fragments(msg-1) = %v, want none", got)
	}
	if got := table.Missing("msg-1"); len(got) != 0 {
		t.Fatalf("Missing(msg-1) = %v, want none", got)
	}
	if got := table.FragmentCount("msg-1"); got != 0 {
		t.Fatalf("FragmentCount(msg-1) = %d, want 0", got)
	}
	if got := table.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := table.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := table.LastMessage(); got != (impl.MessageView{}) {
		t.Fatalf("LastMessage() = %+v, want zero", got)
	}
	if got := table.LastPush(); got != (impl.PushReceipt{}) {
		t.Fatalf("LastPush() = %+v, want zero", got)
	}
	if got := table.LastDelivery(); got != (impl.DeliveryReceipt{}) {
		t.Fatalf("LastDelivery() = %+v, want zero", got)
	}
	if got := table.LastExpire(); got != (impl.ExpireReport{}) {
		t.Fatalf("LastExpire() = %+v, want zero", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate() on an empty table: %v", err)
	}
}

func TestConfigureWidensReassemblyBudget(t *testing.T) {
	table := newReassembly(t)
	wide := impl.Config{
		MaxMessages:  10,
		MaxFragments: 5,
		MaxPending:   6,
		MaxDelivered: 8,
		MaxScan:      40,
	}
	if err := table.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := table.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if got := table.Generation(); got != 0 {
		t.Fatalf("Generation() after a configure = %d, want 0", got)
	}
	view := beginMessage(t, table, "msg-a", 3)
	if view != (impl.MessageView{Message: "msg-a", Count: 3, Missing: 3, Generation: 1, Revision: 1}) {
		t.Fatalf("Begin(msg-a, 3) = %+v, want an empty three-fragment message", view)
	}
	receipt := pushFragment(t, table, "msg-a", 1)
	if receipt.Message != "msg-a" || receipt.Index != 1 || receipt.Fragments != 1 || receipt.Missing != 2 || receipt.Generation != 1 || receipt.Revision != 2 {
		t.Fatalf("Push(msg-a, 1) = %+v, want the first fragment at revision 2", receipt)
	}
	if got := table.Summary(); got != (impl.Summary{Messages: 1, Fragments: 1, Missing: 2, Buffered: 1, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want one buffered fragment", got)
	}
	stats := table.Stats()
	if stats.Begins != 1 || stats.Pushes != 1 || stats.Messages != 1 || stats.Fragments != 1 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want one registration over one fragment", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	table := newReassembly(t)
	beginMessage(t, table, "m1", 2)
	pushFragment(t, table, "m1", 1)
	zeroMessages := testReassemblyConfig()
	zeroMessages.MaxMessages = 0
	if err := table.Configure(zeroMessages); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure without a message budget = %v, want ErrConfig", err)
	}
	zeroFragments := testReassemblyConfig()
	zeroFragments.MaxFragments = 0
	if err := table.Configure(zeroFragments); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure without a fragment budget = %v, want ErrConfig", err)
	}
	zeroPending := testReassemblyConfig()
	zeroPending.MaxPending = 0
	if err := table.Configure(zeroPending); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure without a plan budget = %v, want ErrConfig", err)
	}
	zeroDelivered := testReassemblyConfig()
	zeroDelivered.MaxDelivered = 0
	if err := table.Configure(zeroDelivered); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure without a delivered budget = %v, want ErrConfig", err)
	}
	negativeScan := testReassemblyConfig()
	negativeScan.MaxScan = -1
	if err := table.Configure(negativeScan); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative scan budget = %v, want ErrConfig", err)
	}
	if err := table.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	if got := table.Config(); got != testReassemblyConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, testReassemblyConfig())
	}
	if got := table.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want rejected configures to leave it at 1", got)
	}
	if got := table.Summary(); got != (impl.Summary{Messages: 1, Fragments: 1, Missing: 1, Buffered: 1, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want the held fragment unchanged", got)
	}
	if got := table.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPushAndCommitDeliverMessage(t *testing.T) {
	table := newReassembly(t)
	view := beginMessage(t, table, "msg-1", 3)
	if view != (impl.MessageView{Message: "msg-1", Count: 3, Missing: 3, Generation: 1, Revision: 1}) {
		t.Fatalf("Begin(msg-1, 3) = %+v, want an empty message", view)
	}
	for _, index := range []int{1, 3, 2} {
		pushFragment(t, table, "msg-1", index)
	}
	wantInts(t, "Fragments(msg-1)", table.Fragments("msg-1"), []int{1, 2, 3})
	wantInts(t, "Missing(msg-1)", table.Missing("msg-1"), nil)
	if got := table.FragmentCount("msg-1"); got != 3 {
		t.Fatalf("FragmentCount(msg-1) = %d, want 3", got)
	}
	plan := beginDelivery(t, table, "msg-1")
	if plan.ID != 1 || plan.Message != "msg-1" || plan.Count != 3 || plan.Bytes != 24 || plan.Generation != 1 {
		t.Fatalf("BeginDeliver(msg-1) = %+v, want a three-fragment plan at generation 1", plan)
	}
	if got := table.PendingDeliveries(); !slices.Equal(got, []impl.DeliveryPlan{plan}) {
		t.Fatalf("PendingDeliveries() = %+v, want the staged plan", got)
	}
	receipt := commitDelivery(t, table, 1, 1)
	if receipt.ID != 1 || receipt.Message != "msg-1" || receipt.Count != 3 || receipt.Bytes != 24 || receipt.Delivered != 1 || receipt.Generation != 1 || receipt.Revision != 6 {
		t.Fatalf("CommitDeliver(1, 1) = %+v, want the message delivered at revision 6", receipt)
	}
	if view, ok := table.Message("msg-1"); ok || view.Message != "" {
		t.Fatalf("Message(msg-1) after delivery = %+v/%v, want the buffer gone", view, ok)
	}
	if view, ok := table.Delivered("msg-1"); !ok || view != (impl.DeliveryView{Message: "msg-1", Count: 3, Bytes: 24, Generation: 1, Revision: 6}) {
		t.Fatalf("Delivered(msg-1) = %+v/%v, want the delivered record", view, ok)
	}
	if got := table.DeliveredMessages(); !slices.Equal(got, []string{"msg-1"}) {
		t.Fatalf("DeliveredMessages() = %v, want msg-1", got)
	}
	if got := table.Summary(); got != (impl.Summary{Delivered: 1, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want one delivered message", got)
	}
	stats := table.Stats()
	if stats.Begins != 1 || stats.Pushes != 3 || stats.Plans != 1 || stats.Commits != 1 || stats.Delivered != 1 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want one message over three fragments", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestExpireDropsIncompleteMessage(t *testing.T) {
	table := newReassembly(t)
	beginMessage(t, table, "msg-2", 3)
	pushFragment(t, table, "msg-2", 1)
	report := expireMessage(t, table, "msg-2")
	if report.Message != "msg-2" || report.Count != 3 || report.Fragments != 1 || report.Generation != 2 || report.Revision != 3 {
		t.Fatalf("Expire(msg-2) = %+v, want the incomplete message cleaned at revision 3", report)
	}
	if view, ok := table.Message("msg-2"); ok || view.Message != "" {
		t.Fatalf("Message(msg-2) after the cleanup = %+v/%v, want it gone", view, ok)
	}
	if got := table.MessageCount(); got != 0 {
		t.Fatalf("MessageCount() = %d, want 0", got)
	}
	if got := table.DeliveredCount(); got != 0 {
		t.Fatalf("DeliveredCount() = %d, want 0", got)
	}
	next := beginMessage(t, table, "msg-3", 2)
	if next != (impl.MessageView{Message: "msg-3", Count: 2, Missing: 2, Generation: 3, Revision: 4}) {
		t.Fatalf("Begin(msg-3, 2) = %+v, want a fresh message at generation 3", next)
	}
	if got := table.LastExpire(); got != report {
		t.Fatalf("LastExpire() = %+v, want %+v", got, report)
	}
	if got := table.Stats().Expires; got != 1 {
		t.Fatalf("Stats().Expires = %d, want 1", got)
	}
}

func TestAbortDeliveryKeepsMessage(t *testing.T) {
	table := newReassembly(t)
	beginMessage(t, table, "msg-1", 2)
	pushFragment(t, table, "msg-1", 1)
	pushFragment(t, table, "msg-1", 2)
	first := beginDelivery(t, table, "msg-1")
	aborted := abortDelivery(t, table, first.ID)
	if aborted.ID != 1 || aborted.Message != "msg-1" || aborted.Count != 2 || aborted.Bytes != 16 || aborted.Delivered != 0 || aborted.Generation != 1 || aborted.Revision != 5 {
		t.Fatalf("AbortDeliver(1) = %+v, want the plan dropped at revision 5", aborted)
	}
	if got := table.PendingDeliveries(); len(got) != 0 {
		t.Fatalf("PendingDeliveries() = %+v, want none", got)
	}
	if view, ok := table.Message("msg-1"); !ok || view.Fragments != 2 || view.Missing != 0 {
		t.Fatalf("Message(msg-1) after the abort = %+v/%v, want the complete buffer kept", view, ok)
	}
	second := beginDelivery(t, table, "msg-1")
	if second.ID != 2 || second.Message != "msg-1" || second.Generation != 1 {
		t.Fatalf("BeginDeliver(msg-1) again = %+v, want a second plan", second)
	}
	receipt := commitDelivery(t, table, second.ID, second.Generation)
	if receipt.ID != 2 || receipt.Delivered != 1 || receipt.Revision != 7 {
		t.Fatalf("CommitDeliver(2, 1) = %+v, want the retry delivered at revision 7", receipt)
	}
	if got := table.Summary(); got != (impl.Summary{Delivered: 1, Revision: 7}) {
		t.Fatalf("Summary() = %+v, want one delivered message", got)
	}
	if got := table.Stats().Aborts; got != 1 {
		t.Fatalf("Stats().Aborts = %d, want 1", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDeliveryWaitsForOutOfOrderFragments(t *testing.T) {
	table := newReassembly(t)
	beginMessage(t, table, "msg-1", 3)
	pushFragment(t, table, "msg-1", 3)
	pushFragment(t, table, "msg-1", 1)
	wantInts(t, "Missing(msg-1)", table.Missing("msg-1"), []int{2})
	if _, err := table.BeginDeliver("msg-1"); !errors.Is(err, impl.ErrIncomplete) {
		t.Fatalf("BeginDeliver with a gap = %v, want ErrIncomplete", err)
	}
	pushFragment(t, table, "msg-1", 2)
	plan := beginDelivery(t, table, "msg-1")
	receipt := commitDelivery(t, table, plan.ID, plan.Generation)
	if receipt.Message != "msg-1" || receipt.Count != 3 || receipt.Bytes != 24 || receipt.Delivered != 1 || receipt.Revision != 6 {
		t.Fatalf("CommitDeliver = %+v, want the out-of-order message delivered at revision 6", receipt)
	}
	if got := table.Summary(); got != (impl.Summary{Delivered: 1, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want one delivered message", got)
	}
	if got := table.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedRegistrations(t *testing.T) {
	table := newReassembly(t)
	if _, err := table.Begin("", 2); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Begin with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := table.Begin("m1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Begin without fragments = %v, want ErrArgument", err)
	}
	if _, err := table.Begin("m1", 5); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Begin past the fragment cap = %v, want ErrArgument", err)
	}
	beginMessage(t, table, "m1", 2)
	if _, err := table.Begin("m1", 2); !errors.Is(err, impl.ErrDuplicateMessage) {
		t.Fatalf("repeated Begin = %v, want ErrDuplicateMessage", err)
	}
	if _, err := table.Push("m1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Push with index zero = %v, want ErrArgument", err)
	}
	if _, err := table.Push("m1", 3); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Push past the fragment count = %v, want ErrArgument", err)
	}
	pushFragment(t, table, "m1", 1)
	if _, err := table.Push("m1", 1); !errors.Is(err, impl.ErrDuplicateFragment) {
		t.Fatalf("repeated Push = %v, want ErrDuplicateFragment", err)
	}
	if _, err := table.Push("ghost", 1); !errors.Is(err, impl.ErrUnknownMessage) {
		t.Fatalf("Push for an unknown message = %v, want ErrUnknownMessage", err)
	}
	if _, err := table.Expire("ghost"); !errors.Is(err, impl.ErrUnknownMessage) {
		t.Fatalf("Expire for an unknown message = %v, want ErrUnknownMessage", err)
	}
	if _, err := table.CommitDeliver(99, 0); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("CommitDeliver for an unknown plan = %v, want ErrUnknownPlan", err)
	}
	if got := table.Summary(); got != (impl.Summary{Messages: 1, Fragments: 1, Missing: 1, Buffered: 1, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want the held fragment unchanged", got)
	}
	if got := table.Stats().Rejected; got != 10 {
		t.Fatalf("Stats().Rejected = %d, want 10", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectDeliveryInWrongState(t *testing.T) {
	table := newReassembly(t)
	beginMessage(t, table, "m1", 3)
	pushFragment(t, table, "m1", 1)
	if _, err := table.BeginDeliver("m1"); !errors.Is(err, impl.ErrIncomplete) {
		t.Fatalf("BeginDeliver with a gap = %v, want ErrIncomplete", err)
	}
	if _, err := table.BeginDeliver("ghost"); !errors.Is(err, impl.ErrUnknownMessage) {
		t.Fatalf("BeginDeliver for an unknown message = %v, want ErrUnknownMessage", err)
	}
	pushFragment(t, table, "m1", 2)
	pushFragment(t, table, "m1", 3)
	plan := beginDelivery(t, table, "m1")
	if _, err := table.BeginDeliver("m1"); !errors.Is(err, impl.ErrPlanActive) {
		t.Fatalf("second BeginDeliver = %v, want ErrPlanActive", err)
	}
	if _, err := table.CommitDeliver(plan.ID, 2); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("CommitDeliver under a wrong generation = %v, want ErrStaleGeneration", err)
	}
	if _, err := table.CommitDeliver(99, 1); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("CommitDeliver for an unknown plan = %v, want ErrUnknownPlan", err)
	}
	commitDelivery(t, table, plan.ID, plan.Generation)
	if _, err := table.CommitDeliver(plan.ID, plan.Generation); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("repeated CommitDeliver = %v, want ErrUnknownPlan", err)
	}
	if _, err := table.Expire("m1"); !errors.Is(err, impl.ErrAlreadyDelivered) {
		t.Fatalf("Expire of a delivered message = %v, want ErrAlreadyDelivered", err)
	}
	if got := table.Summary(); got != (impl.Summary{Delivered: 1, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want the delivered message unchanged", got)
	}
	if got := table.Stats().Rejected; got != 7 {
		t.Fatalf("Stats().Rejected = %d, want 7", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestMessageAndPlanQuota(t *testing.T) {
	cfg := impl.Config{
		MaxMessages:  2,
		MaxFragments: 2,
		MaxPending:   1,
		MaxDelivered: 3,
		MaxScan:      16,
	}
	table := impl.NewFragmentReassembly(cfg)
	beginMessage(t, table, "m1", 2)
	beginMessage(t, table, "m2", 2)
	pushFragment(t, table, "m1", 1)
	pushFragment(t, table, "m1", 2)
	pushFragment(t, table, "m2", 1)
	pushFragment(t, table, "m2", 2)
	if _, err := table.Begin("m3", 2); !errors.Is(err, impl.ErrMessageLimit) {
		t.Fatalf("Begin past the message cap = %v, want ErrMessageLimit", err)
	}
	first := beginDelivery(t, table, "m1")
	if _, err := table.BeginDeliver("m2"); !errors.Is(err, impl.ErrPlanLimit) {
		t.Fatalf("BeginDeliver past the plan cap = %v, want ErrPlanLimit", err)
	}
	commitDelivery(t, table, first.ID, first.Generation)
	beginMessage(t, table, "m3", 2)
	second := beginDelivery(t, table, "m2")
	commitDelivery(t, table, second.ID, second.Generation)
	if got := table.Summary(); got != (impl.Summary{Messages: 1, Missing: 2, Delivered: 2, Revision: 11}) {
		t.Fatalf("Summary() = %+v, want one live message over two delivered", got)
	}
	if got := table.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestFragmentBudgetAndScanBudget(t *testing.T) {
	cfg := impl.Config{
		MaxMessages:  4,
		MaxFragments: 3,
		MaxPending:   3,
		MaxDelivered: 4,
		MaxScan:      8,
	}
	table := impl.NewFragmentReassembly(cfg)
	beginMessage(t, table, "m1", 3)
	if _, err := table.Begin("m2", 4); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Begin past the fragment cap = %v, want ErrArgument", err)
	}
	first := pushFragment(t, table, "m1", 1)
	second := pushFragment(t, table, "m1", 2)
	if first.Scanned < 1 || second.Scanned < 1 {
		t.Fatalf("Push scanned %d and %d, want a positive budget", first.Scanned, second.Scanned)
	}
	if _, err := table.BeginDeliver("m1"); !errors.Is(err, impl.ErrIncomplete) {
		t.Fatalf("BeginDeliver with a gap = %v, want ErrIncomplete", err)
	}
	pushFragment(t, table, "m1", 3)
	plan := beginDelivery(t, table, "m1")
	receipt := commitDelivery(t, table, plan.ID, plan.Generation)
	if receipt.Scanned < 1 || receipt.Scanned > cfg.MaxScan {
		t.Fatalf("CommitDeliver scanned %d fragments, want within %d", receipt.Scanned, cfg.MaxScan)
	}
	beginMessage(t, table, "m3", 1)
	pushFragment(t, table, "m3", 1)
	report := expireMessage(t, table, "m3")
	if report.Scanned < 1 || report.Scanned > cfg.MaxScan {
		t.Fatalf("Expire scanned %d fragments, want within %d", report.Scanned, cfg.MaxScan)
	}
	if got := table.Summary(); got != (impl.Summary{Delivered: 1, Revision: 9}) {
		t.Fatalf("Summary() = %+v, want one delivered message", got)
	}
	if got := table.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
}

func TestSnapshotRoundTripKeepsReassembly(t *testing.T) {
	source := newReassembly(t)
	beginMessage(t, source, "m1", 2)
	pushFragment(t, source, "m1", 1)
	pushFragment(t, source, "m1", 2)
	plan := beginDelivery(t, source, "m1")
	commitDelivery(t, source, plan.ID, plan.Generation)
	beginMessage(t, source, "m2", 3)
	pushFragment(t, source, "m2", 1)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewFragmentReassembly(impl.Config{
		MaxMessages:  10,
		MaxFragments: 5,
		MaxPending:   6,
		MaxDelivered: 8,
		MaxScan:      40,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testReassemblyConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 2 {
		t.Fatalf("Generation() after restore = %d, want 2", got)
	}
	if view, ok := fresh.Delivered("m1"); !ok || view != (impl.DeliveryView{Message: "m1", Count: 2, Bytes: 16, Generation: 1, Revision: 5}) {
		t.Fatalf("Delivered(m1) after restore = %+v/%v, want the delivered record", view, ok)
	}
	if view, ok := fresh.Message("m2"); !ok || view != (impl.MessageView{Message: "m2", Count: 3, Fragments: 1, Missing: 2, Generation: 2, Revision: 7}) {
		t.Fatalf("Message(m2) after restore = %+v/%v, want the partial buffer", view, ok)
	}
	if got := fresh.Summary(); got != (impl.Summary{Messages: 1, Fragments: 1, Missing: 2, Delivered: 1, Buffered: 1, Revision: 7}) {
		t.Fatalf("Summary() after restore = %+v, want one partial and one delivered message", got)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	pushFragment(t, fresh, "m2", 2)
	pushFragment(t, fresh, "m2", 3)
	second := beginDelivery(t, fresh, "m2")
	commitDelivery(t, fresh, second.ID, second.Generation)
	if got := fresh.Summary(); got != (impl.Summary{Delivered: 2, Revision: 11}) {
		t.Fatalf("Summary() after the restored delivery = %+v, want two delivered messages", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayloads(t *testing.T) {
	source := newReassembly(t)
	beginMessage(t, source, "m1", 2)
	pushFragment(t, source, "m1", 1)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newReassembly(t)
	beginMessage(t, fresh, "x", 2)
	pushFragment(t, fresh, "x", 1)
	for i, payload := range [][]byte{nil, []byte("not-a-reassembly-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.Generation(); got != 1 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 1", i, got)
		}
		if got := fresh.Summary(); got != (impl.Summary{Messages: 1, Fragments: 1, Missing: 1, Buffered: 1, Revision: 2}) {
			t.Fatalf("Summary() after rejected payload %d = %+v, want the held message unchanged", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelPushesOnDistinctMessages(t *testing.T) {
	table := newReassembly(t)
	messages := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	var wg sync.WaitGroup
	failures := make(chan error, len(messages))
	for _, message := range messages {
		wg.Add(1)
		go func(message string) {
			defer wg.Done()
			if _, err := table.Begin(message, 3); err != nil {
				failures <- err
				return
			}
			for index := 1; index <= 3; index++ {
				if _, err := table.Push(message, index); err != nil {
					failures <- err
					return
				}
			}
		}(message)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("reassembly: %v", err)
	}
	for _, message := range messages {
		view, ok := table.Message(message)
		if !ok || view.Fragments != 3 || view.Missing != 0 {
			t.Fatalf("Message(%s) = %+v/%v, want a complete buffer", message, view, ok)
		}
	}
	if got := table.Summary(); got != (impl.Summary{Messages: 6, Fragments: 18, Buffered: 18, Revision: 24}) {
		t.Fatalf("Summary() = %+v, want six complete messages", got)
	}
	stats := table.Stats()
	if stats.Begins != 6 || stats.Pushes != 18 || stats.Rejected != 0 || stats.Revision != 24 {
		t.Fatalf("Stats() = %+v, want six registrations over eighteen fragments", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectDeliveredAndExpiredMessages(t *testing.T) {
	table := newReassembly(t)
	beginMessage(t, table, "m1", 1)
	pushFragment(t, table, "m1", 1)
	plan := beginDelivery(t, table, "m1")
	commitDelivery(t, table, plan.ID, plan.Generation)
	if _, err := table.Expire("m1"); !errors.Is(err, impl.ErrAlreadyDelivered) {
		t.Fatalf("Expire of a delivered message = %v, want ErrAlreadyDelivered", err)
	}
	beginMessage(t, table, "m2", 2)
	pushFragment(t, table, "m2", 1)
	report := expireMessage(t, table, "m2")
	if report.Generation != 3 || report.Revision != 7 {
		t.Fatalf("Expire(m2) = %+v, want generation 3 at revision 7", report)
	}
	if _, err := table.Push("m2", 2); !errors.Is(err, impl.ErrUnknownMessage) {
		t.Fatalf("Push after the cleanup = %v, want ErrUnknownMessage", err)
	}
	beginMessage(t, table, "m3", 2)
	pushFragment(t, table, "m3", 1)
	pushFragment(t, table, "m3", 2)
	third := beginDelivery(t, table, "m3")
	commitDelivery(t, table, third.ID, third.Generation)
	if got := table.Summary(); got != (impl.Summary{Delivered: 2, Revision: 12}) {
		t.Fatalf("Summary() = %+v, want two delivered messages", got)
	}
	if got := table.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
}
